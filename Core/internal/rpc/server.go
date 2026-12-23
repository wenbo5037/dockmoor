package rpc

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"os"
	"sync"
	"time"

	"dockmoor/core/internal/credentials"
	"dockmoor/core/internal/forward"
	"dockmoor/core/internal/platform"
	"dockmoor/core/internal/rdp"
	"dockmoor/core/internal/serial"
	"dockmoor/core/internal/session"
	sftppkg "dockmoor/core/internal/sftp"
	"dockmoor/core/internal/ssh"
	"dockmoor/core/internal/storage"
	"dockmoor/core/internal/telnet"
)

// connModeProbeTimeout 是 accept 后等待客户端发送首字节的时限，
// 用于区分控制连接（'{' 开头）与终端流连接（FrameMagic 开头）。
const connModeProbeTimeout = 5 * time.Second

// controlWriteTimeout 是控制连接单条 JSON-RPC 响应的写超时。
// 对端长时间不读时及时断开，避免多个大响应把服务端 goroutine 永久阻塞。
const controlWriteTimeout = 5 * time.Second

// defaultMaxConnections 是 IPC 服务端同时跟踪的连接上限（控制连接 + 流连接）。
// 正常使用远低于该值；上限用于防止异常客户端耗尽 fd 与 goroutine。
const defaultMaxConnections = 128

// defaultFirstMessageTimeout 是连接建立后等待首个完整控制请求或首个流帧的时限。
// 握手/Attach 完成后即清除该截止时间，后续长连接可以正常空闲。
const defaultFirstMessageTimeout = 10 * time.Second

// Config 是 Server 的构造参数。
type Config struct {
	// Listener 由 platform.ListenIPC 创建；Server 接管其生命周期（Close 时关闭）。
	Listener net.Listener
	// Logger 用于记录运行日志；为空时丢弃日志。
	Logger *log.Logger
	// CoreVersion 是 dockmoord 版本号，出现在握手与 ping 结果中。
	CoreVersion string
	// Sessions 是会话管理器；为 nil 时 session.* 方法与终端流均返回错误。
	Sessions *session.Manager
	// Hosts 是主机库；为 nil 时 group.* / tag.* / host.* 方法返回错误。
	Hosts *storage.Store
	// SSHResolver 解析系统 ssh -G 生效配置；为 nil 时 ssh.* 方法返回错误。
	SSHResolver *ssh.Resolver
	// Forwards 是端口转发管理器；为 nil 时 forward.* 方法返回错误。
	Forwards *forward.Manager
	// SFTP 是 SFTP 会话管理器；为 nil 时 sftp.* 方法返回错误。
	SFTP *sftppkg.Manager
	// Credentials 是系统凭据存储（macOS Keychain）；为 nil 时 credential.* 返回不可用。
	Credentials credentials.SecretStore
	// Serial 是串口管理器；为 nil 时 serial.list 与 kind=serial 会话返回不可用。
	Serial *serial.Manager
}

// Server 是基于行分隔 JSON-RPC 2.0 的本地 IPC 服务端。
//
// 安全约束：
//   - 只接受与当前进程相同 UID 的对端连接（platform.PeerUID 校验），否则立即断开；
//   - 握手成功前只允许 handshake 方法；
//   - 单条控制消息超过 MaxControlMessageBytes 时返回错误并断开连接。
type Server struct {
	ln           net.Listener
	logger       *log.Logger
	coreVersion  string
	platformName string
	sessions     *session.Manager
	hosts        *storage.Store
	sshResolver  *ssh.Resolver
	forwards     *forward.Manager
	sftp         *sftppkg.Manager
	credentials  credentials.SecretStore
	serial       *serial.Manager
	allowedUID   uint32
	startedAt    time.Time

	// Telnet 是明文协议：默认关闭，仅通过 telnet.setEnabled(confirmInsecure=true)
	// 显式开启（不持久化，daemon 重启后恢复关闭）。
	telnetMu      sync.Mutex
	telnetEnabled bool

	maxLineBytes        int
	maxConnections      int
	firstMessageTimeout time.Duration

	closed    chan struct{}
	closeOnce sync.Once

	mu    sync.Mutex
	conns map[net.Conn]struct{}
}

// NewServer 创建服务端，调用方随后必须调用 Serve。
func NewServer(cfg Config) (*Server, error) {
	if cfg.Listener == nil {
		return nil, errors.New("rpc: nil listener")
	}
	logger := cfg.Logger
	if logger == nil {
		logger = log.New(io.Discard, "", 0)
	}
	coreVersion := cfg.CoreVersion
	if coreVersion == "" {
		coreVersion = "unknown"
	}
	return &Server{
		ln:                  cfg.Listener,
		logger:              logger,
		coreVersion:         coreVersion,
		platformName:        platform.System().Name(),
		sessions:            cfg.Sessions,
		hosts:               cfg.Hosts,
		sshResolver:         cfg.SSHResolver,
		forwards:            cfg.Forwards,
		sftp:                cfg.SFTP,
		credentials:         cfg.Credentials,
		serial:              cfg.Serial,
		allowedUID:          uint32(os.Getuid()),
		startedAt:           time.Now(),
		maxLineBytes:        MaxControlMessageBytes,
		maxConnections:      defaultMaxConnections,
		firstMessageTimeout: defaultFirstMessageTimeout,
		closed:              make(chan struct{}),
		conns:               make(map[net.Conn]struct{}),
	}, nil
}

// Serve 接受连接并阻塞，直到服务端关闭。正常关闭时返回 nil。
func (s *Server) Serve() error {
	defer s.Close()
	for {
		conn, err := s.ln.Accept()
		if err != nil {
			if s.isClosed() {
				return nil
			}
			var netErr net.Error
			if errors.As(err, &netErr) && netErr.Timeout() {
				continue
			}
			return fmt.Errorf("rpc: accept: %w", err)
		}
		if !s.authorize(conn) {
			_ = conn.Close()
			continue
		}
		if !s.trackConn(conn) {
			_ = conn.Close()
			continue
		}
		go func() {
			defer func() {
				s.untrackConn(conn)
				_ = conn.Close()
			}()
			reader := bufio.NewReaderSize(conn, 4096)
			_ = conn.SetReadDeadline(time.Now().Add(connModeProbeTimeout))
			first, err := reader.Peek(1)
			if err != nil {
				return
			}
			_ = conn.SetReadDeadline(time.Time{})
			if first[0] == FrameMagic {
				s.serveStreamConn(conn, reader)
				return
			}
			s.serveConn(conn, reader)
		}()
	}
}

// Close 关闭监听与所有活动连接，可重复调用。
func (s *Server) Close() error {
	s.closeOnce.Do(func() {
		close(s.closed)
		_ = s.ln.Close()

		s.mu.Lock()
		conns := make([]net.Conn, 0, len(s.conns))
		for c := range s.conns {
			conns = append(conns, c)
		}
		s.conns = make(map[net.Conn]struct{})
		s.mu.Unlock()

		for _, c := range conns {
			_ = c.Close()
		}
	})
	return nil
}

func (s *Server) firstMessageDeadline() time.Duration {
	timeout := s.firstMessageTimeout
	if timeout <= 0 {
		timeout = defaultFirstMessageTimeout
	}
	return timeout
}

func (s *Server) isClosed() bool {
	select {
	case <-s.closed:
		return true
	default:
		return false
	}
}

func (s *Server) authorize(conn net.Conn) bool {
	uid, err := platform.PeerUID(conn)
	if err != nil {
		s.logger.Printf("rpc: reject connection: peer uid unavailable: %v", err)
		return false
	}
	if uid != s.allowedUID {
		s.logger.Printf("rpc: reject connection from uid %d (allowed %d)", uid, s.allowedUID)
		return false
	}
	return true
}

func (s *Server) trackConn(conn net.Conn) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.isClosed() {
		return false
	}
	limit := s.maxConnections
	if limit <= 0 {
		limit = defaultMaxConnections
	}
	if len(s.conns) >= limit {
		s.logger.Printf("rpc: reject connection: connection limit %d reached", limit)
		return false
	}
	s.conns[conn] = struct{}{}
	return true
}

func (s *Server) untrackConn(conn net.Conn) {
	s.mu.Lock()
	delete(s.conns, conn)
	s.mu.Unlock()
}

type connState struct {
	handshaked bool
}

func (s *Server) serveConn(conn net.Conn, reader io.Reader) {
	maxLine := s.maxLineBytes
	if maxLine <= 0 {
		maxLine = MaxControlMessageBytes
	}
	initialBuf := 64 * 1024
	if initialBuf > maxLine {
		initialBuf = maxLine
	}
	scanner := bufio.NewScanner(reader)
	scanner.Buffer(make([]byte, 0, initialBuf), maxLine)

	// 首个非空请求必须在 firstMessageTimeout 内完成；收到后清除截止时间，
	// 允许已握手的持久控制连接长时间空闲。
	_ = conn.SetReadDeadline(time.Now().Add(s.firstMessageDeadline()))
	firstMessage := true
	state := &connState{}
	for scanner.Scan() {
		line := bytes.TrimSpace(scanner.Bytes())
		if len(line) == 0 {
			continue
		}
		if firstMessage {
			firstMessage = false
			_ = conn.SetReadDeadline(time.Time{})
		}
		resp, shutdown := s.handleLine(line, state)
		if resp != nil {
			if err := writeControlResponse(conn, resp); err != nil {
				if !s.isClosed() {
					s.logger.Printf("rpc: write response: %v", err)
				}
				return
			}
		}
		if shutdown {
			s.logger.Print("rpc: shutdown requested by client")
			_ = s.Close()
			return
		}
	}
	if err := scanner.Err(); err != nil {
		if errors.Is(err, bufio.ErrTooLong) {
			_ = writeControlResponse(conn, errorResponse(nil, CodeMessageTooLarge, "control message exceeds maximum size"))
		} else if !s.isClosed() {
			s.logger.Printf("rpc: read: %v", err)
		}
	}
}

// parseControlRequest 解析并校验一行 JSON-RPC 2.0 请求信封。
// 返回非 nil 的 Response 表示请求不合法，应直接回送错误响应。
func parseControlRequest(line []byte) (Request, *Response) {
	if !json.Valid(line) {
		return Request{}, errorResponse(nil, CodeParseError, "parse error: invalid JSON")
	}
	if len(line) == 0 || line[0] != '{' {
		return Request{}, errorResponse(nil, CodeInvalidRequest, "request must be a JSON object")
	}

	var req Request
	if err := json.Unmarshal(line, &req); err != nil {
		return Request{}, errorResponse(nil, CodeInvalidRequest, "invalid request: "+err.Error())
	}
	if req.JSONRPC != "2.0" || req.Method == "" {
		return Request{}, errorResponse(req.ID, CodeInvalidRequest, "invalid JSON-RPC 2.0 request")
	}
	return req, nil
}

func (s *Server) handleLine(line []byte, state *connState) (*Response, bool) {
	req, parseResp := parseControlRequest(line)
	if parseResp != nil {
		return parseResp, false
	}

	isNotification := len(req.ID) == 0
	respond := func(resp *Response) *Response {
		if isNotification {
			return nil
		}
		return resp
	}

	switch req.Method {
	case MethodHandshake:
		var params HandshakeParams
		if len(req.Params) > 0 && string(req.Params) != "null" {
			if err := json.Unmarshal(req.Params, &params); err != nil {
				return respond(errorResponse(req.ID, CodeInvalidParams, "invalid handshake params")), false
			}
		}
		if params.ProtocolVersion != ProtocolVersion {
			msg := fmt.Sprintf("unsupported protocol version %d (want %d)", params.ProtocolVersion, ProtocolVersion)
			return respond(errorResponse(req.ID, CodeUnsupportedVersion, msg)), false
		}
		state.handshaked = true
		return respond(resultResponse(req.ID, HandshakeResult{
			ProtocolVersion: ProtocolVersion,
			CoreVersion:     s.coreVersion,
			Platform:        s.platformName,
			PID:             os.Getpid(),
		})), false
	}

	if !state.handshaked {
		return respond(errorResponse(req.ID, CodeHandshakeRequired, "handshake required before "+req.Method)), false
	}

	switch req.Method {
	case MethodPing:
		return respond(resultResponse(req.ID, PingResult{
			Pong:        true,
			CoreVersion: s.coreVersion,
			UptimeMs:    time.Since(s.startedAt).Milliseconds(),
		})), false
	case MethodShutdown:
		return respond(resultResponse(req.ID, ShutdownResult{OK: true})), true
	case MethodSessionCreate:
		return respond(s.handleSessionCreate(req)), false
	case MethodSessionGet:
		return respond(s.handleSessionGet(req)), false
	case MethodSessionResize:
		return respond(s.handleSessionResize(req)), false
	case MethodSessionClose:
		return respond(s.handleSessionClose(req)), false
	case MethodSessionHostKeyPending:
		return respond(s.handleSessionHostKeyPending(req)), false
	case MethodSessionHostKeyDecision:
		return respond(s.handleSessionHostKeyDecision(req)), false
	case MethodSessionRDPCertPending:
		return respond(s.handleSessionRDPCertPending(req)), false
	case MethodSessionRDPCertDecision:
		return respond(s.handleSessionRDPCertDecision(req)), false
	case MethodSessionRDPFocus:
		return respond(s.handleSessionRDPFocus(req)), false
	case MethodGroupList:
		return respond(s.handleGroupList(req)), false
	case MethodGroupCreate:
		return respond(s.handleGroupCreate(req)), false
	case MethodGroupUpdate:
		return respond(s.handleGroupUpdate(req)), false
	case MethodGroupDelete:
		return respond(s.handleGroupDelete(req)), false
	case MethodTagList:
		return respond(s.handleTagList(req)), false
	case MethodTagCreate:
		return respond(s.handleTagCreate(req)), false
	case MethodTagUpdate:
		return respond(s.handleTagUpdate(req)), false
	case MethodTagDelete:
		return respond(s.handleTagDelete(req)), false
	case MethodHostList:
		return respond(s.handleHostList(req)), false
	case MethodHostGet:
		return respond(s.handleHostGet(req)), false
	case MethodHostCreate:
		return respond(s.handleHostCreate(req)), false
	case MethodHostUpdate:
		return respond(s.handleHostUpdate(req)), false
	case MethodHostDelete:
		return respond(s.handleHostDelete(req)), false
	case MethodHostMarkUsed:
		return respond(s.handleHostMarkUsed(req)), false
	case MethodCredentialStatus:
		return respond(s.handleCredentialStatus(req)), false
	case MethodCredentialSet:
		return respond(s.handleCredentialSet(req)), false
	case MethodCredentialDelete:
		return respond(s.handleCredentialDelete(req)), false
	case MethodSerialList:
		return respond(s.handleSerialList(req)), false
	case MethodTelnetStatus:
		return respond(s.handleTelnetStatus(req)), false
	case MethodTelnetSetEnabled:
		return respond(s.handleTelnetSetEnabled(req)), false
	case MethodSSHConfigPath:
		return respond(s.handleSSHConfigPath(req)), false
	case MethodSSHResolve:
		return respond(s.handleSSHResolve(req)), false
	case MethodSSHHostKeyCheck:
		return respond(s.handleSSHHostKeyCheck(req)), false
	case MethodSSHHostKeyCheckStatus:
		return respond(s.handleSSHHostKeyCheckStatus(req)), false
	case MethodForwardCreate:
		return respond(s.handleForwardCreate(req)), false
	case MethodForwardList:
		return respond(s.handleForwardList(req)), false
	case MethodForwardCancel:
		return respond(s.handleForwardCancel(req)), false
	case MethodSFTPOpen:
		return respond(s.handleSFTPOpen(req)), false
	case MethodSFTPList:
		return respond(s.handleSFTPList(req)), false
	case MethodSFTPClose:
		return respond(s.handleSFTPClose(req)), false
	case MethodSFTPDownload:
		return respond(s.handleSFTPDownload(req)), false
	case MethodSFTPUpload:
		return respond(s.handleSFTPUpload(req)), false
	case MethodSFTPDownloadDir:
		return respond(s.handleSFTPDownloadDir(req)), false
	case MethodSFTPUploadDir:
		return respond(s.handleSFTPUploadDir(req)), false
	case MethodSFTPTransfers:
		return respond(s.handleSFTPTransfers(req)), false
	case MethodSFTPTransferCancel:
		return respond(s.handleSFTPTransferCancel(req)), false
	case MethodSFTPTransferDismiss:
		return respond(s.handleSFTPTransferDismiss(req)), false
	case MethodSFTPTransferRetry:
		return respond(s.handleSFTPTransferRetry(req)), false
	case MethodSFTPMkdir:
		return respond(s.handleSFTPMkdir(req)), false
	case MethodSFTPRename:
		return respond(s.handleSFTPRename(req)), false
	case MethodSFTPRemove:
		return respond(s.handleSFTPRemove(req)), false
	default:
		return respond(errorResponse(req.ID, CodeMethodNotFound, "method not found: "+req.Method)), false
	}
}

// savedHostSecret 从系统凭据库读取 hostId 在指定用途下的密码。优先读取独立账户
// host:<id>:<purpose>；未保存时兼容回退旧版通用账户 host:<id>。未配置凭据存储或
// 未保存密码时返回空字符串且不报错；读取失败返回错误（调用方映射为
// CodeCredentialFailed），错误信息与响应均不包含密码。
func (s *Server) savedHostSecret(hostID int64, purpose credentials.HostPurpose) (string, error) {
	if hostID <= 0 || s.credentials == nil {
		return "", nil
	}
	ctx := context.Background()
	saved, err := s.credentials.Get(ctx, credentials.HostAccountFor(hostID, purpose))
	if err == nil {
		return saved, nil
	}
	if !errors.Is(err, credentials.ErrNotFound) {
		return "", err
	}
	legacy, legacyErr := s.credentials.Get(ctx, credentials.HostAccount(hostID))
	if legacyErr == nil {
		return legacy, nil
	}
	if !errors.Is(legacyErr, credentials.ErrNotFound) {
		return "", legacyErr
	}
	return "", nil
}

func (s *Server) handleSessionCreate(req Request) *Response {
	if s.sessions == nil {
		return errorResponse(req.ID, CodeInternalError, "sessions are not available")
	}
	var params SessionCreateParams
	if err := decodeParams(req.Params, &params); err != nil {
		return errorResponse(req.ID, CodeInvalidParams, "invalid session.create params")
	}
	if params.Kind == "" {
		params.Kind = string(session.KindLocal)
	}
	cols, rows := params.Cols, params.Rows
	if cols == 0 {
		cols = session.DefaultCols
	}
	if rows == 0 {
		rows = session.DefaultRows
	}

	var (
		info session.Info
		err  error
	)
	switch session.Kind(params.Kind) {
	case session.KindLocal:
		info, err = s.sessions.CreateLocal(cols, rows)
		if err != nil {
			if errors.Is(err, session.ErrInvalidSize) {
				return errorResponse(req.ID, CodeInvalidParams, err.Error())
			}
			return errorResponse(req.ID, CodeInternalError, err.Error())
		}
	case session.KindSSH:
		if params.HostID < 0 {
			return errorResponse(req.ID, CodeInvalidParams, "hostId must not be negative")
		}
		secret, credErr := s.savedHostSecret(params.HostID, credentials.PurposeSSH)
		if credErr != nil {
			return errorResponse(req.ID, CodeCredentialFailed, "failed to read saved credential")
		}
		info, err = s.sessions.CreateSSH(ssh.ResolveRequest{
			Target:     params.Target,
			User:       params.User,
			Port:       params.Port,
			ConfigPath: params.ConfigPath,
		}, secret, cols, rows)
		if err != nil {
			return s.sshSessionErrorResponse(req.ID, err)
		}
	case session.KindRDP:
		if params.HostID < 0 {
			return errorResponse(req.ID, CodeInvalidParams, "hostId must not be negative")
		}
		cfg := rdp.ConnectConfig{
			Host:     params.Target,
			Port:     params.Port,
			Username: params.User,
			Domain:   params.Domain,
		}.Normalize()
		if err := cfg.Validate(); err != nil {
			return errorResponse(req.ID, CodeInvalidParams, err.Error())
		}
		if _, resErr := rdp.NormalizeResolution(params.Width, params.Height); resErr != nil {
			return errorResponse(req.ID, CodeInvalidParams, resErr.Error())
		}
		secret, credErr := s.savedHostSecret(params.HostID, credentials.PurposeRDP)
		if credErr != nil {
			return errorResponse(req.ID, CodeCredentialFailed, "failed to read saved credential")
		}
		info, err = s.sessions.CreateRDPWithSize(cfg, secret, params.Width, params.Height)
		if err != nil {
			return s.rdpSessionErrorResponse(req.ID, err)
		}
	case session.KindVNC:
		if params.HostID < 0 {
			return errorResponse(req.ID, CodeInvalidParams, "hostId must not be negative")
		}
		vncSecret, credErr := s.savedHostSecret(params.HostID, credentials.PurposeVNC)
		if credErr != nil {
			return errorResponse(req.ID, CodeCredentialFailed, "failed to read saved credential")
		}
		// VNC 会话有两条独立认证：helper 使用 vnc 用途密码，SSH 隧道使用 ssh 用途密码。
		tunnelSecret, credErr := s.savedHostSecret(params.HostID, credentials.PurposeSSH)
		if credErr != nil {
			return errorResponse(req.ID, CodeCredentialFailed, "failed to read saved credential")
		}
		info, err = s.sessions.CreateVNCWithSecrets(ssh.ResolveRequest{
			Target:     params.Target,
			User:       params.User,
			Port:       params.Port,
			ConfigPath: params.ConfigPath,
		}, params.RemoteHost, params.RemotePort, vncSecret, tunnelSecret, params.Width, params.Height)
		if err != nil {
			if errors.Is(err, session.ErrVNCUnavailable) {
				return errorResponse(req.ID, CodeVNCFailed, "VNC is not available")
			}
			return errorResponse(req.ID, CodeInvalidParams, err.Error())
		}
	case session.KindSerial:
		if s.serial == nil {
			return errorResponse(req.ID, CodeSerialFailed, "serial is not available")
		}
		info, err = s.sessions.CreateSerial(serial.Config{
			Port:        params.SerialPort,
			BaudRate:    params.BaudRate,
			DataBits:    params.DataBits,
			Parity:      params.Parity,
			StopBits:    params.StopBits,
			FlowControl: params.FlowControl,
		}, cols, rows)
		if err != nil {
			return s.serialSessionErrorResponse(req.ID, err)
		}
	case session.KindTelnet:
		if !s.telnetEnabledState() {
			return errorResponse(req.ID, CodeTelnetDisabled, "Telnet is disabled; enable it explicitly first")
		}
		info, err = s.sessions.CreateTelnet(telnet.Config{
			Host: params.Target,
			Port: params.Port,
		}, cols, rows)
		if err != nil {
			return s.telnetSessionErrorResponse(req.ID, err)
		}
	default:
		return errorResponse(req.ID, CodeInvalidParams, "unsupported session kind: "+params.Kind)
	}
	return resultResponse(req.ID, info)
}

// rdpSessionErrorResponse 把 RDP 会话创建错误映射为 JSON-RPC 错误码。
func (s *Server) rdpSessionErrorResponse(id json.RawMessage, err error) *Response {
	switch {
	case errors.Is(err, session.ErrInvalidSize):
		return errorResponse(id, CodeInvalidParams, err.Error())
	case errors.Is(err, session.ErrRDPUnavailable):
		return errorResponse(id, CodeRDPFailed, "RDP is not available")
	default:
		return errorResponse(id, CodeRDPFailed, err.Error())
	}
}

// serialSessionErrorResponse 把串口配置/打开错误映射为 JSON-RPC 错误码。
func (s *Server) serialSessionErrorResponse(id json.RawMessage, err error) *Response {
	switch {
	case errors.Is(err, session.ErrInvalidSize),
		errors.Is(err, serial.ErrInvalidConfig),
		errors.Is(err, serial.ErrUnsupportedFlowControl):
		return errorResponse(id, CodeInvalidParams, err.Error())
	case errors.Is(err, session.ErrSerialUnavailable), errors.Is(err, serial.ErrUnavailable):
		return errorResponse(id, CodeSerialFailed, "serial is not available")
	default:
		return errorResponse(id, CodeSerialFailed, "failed to open serial port: "+err.Error())
	}
}

// telnetSessionErrorResponse 把 Telnet 配置/创建错误映射为 JSON-RPC 错误码。
func (s *Server) telnetSessionErrorResponse(id json.RawMessage, err error) *Response {
	switch {
	case errors.Is(err, session.ErrInvalidSize), errors.Is(err, telnet.ErrInvalidConfig):
		return errorResponse(id, CodeInvalidParams, err.Error())
	case errors.Is(err, session.ErrTelnetUnavailable):
		return errorResponse(id, CodeTelnetFailed, "Telnet is not available")
	default:
		return errorResponse(id, CodeTelnetFailed, err.Error())
	}
}

// sshSessionErrorResponse 把 SSH 会话创建错误映射为 JSON-RPC 错误码。
// 凭据不经过 RPC，所以不会在这里回显任何密码。
func (s *Server) sshSessionErrorResponse(id json.RawMessage, err error) *Response {
	switch {
	case errors.Is(err, session.ErrInvalidSize):
		return errorResponse(id, CodeInvalidParams, err.Error())
	case errors.Is(err, ssh.ErrInvalidTarget),
		errors.Is(err, ssh.ErrInvalidUser),
		errors.Is(err, ssh.ErrInvalidPort),
		errors.Is(err, ssh.ErrInvalidConfigPath),
		errors.Is(err, ssh.ErrConfigNotFound):
		return sshErrorResponse(id, err)
	case errors.Is(err, session.ErrSSHUnavailable), errors.Is(err, ssh.ErrAskpassUnavailable), errors.Is(err, ssh.ErrInvalidSecret):
		return errorResponse(id, CodeInternalError, err.Error())
	default:
		return errorResponse(id, CodeInternalError, err.Error())
	}
}

func (s *Server) handleSessionGet(req Request) *Response {
	if s.sessions == nil {
		return errorResponse(req.ID, CodeInternalError, "sessions are not available")
	}
	var params SessionGetParams
	if err := decodeParams(req.Params, &params); err != nil {
		return errorResponse(req.ID, CodeInvalidParams, "invalid session.get params")
	}
	if params.SessionID == "" {
		return errorResponse(req.ID, CodeInvalidParams, "sessionId is required")
	}
	sess, ok := s.sessions.Get(params.SessionID)
	if !ok {
		return errorResponse(req.ID, CodeSessionNotFound, "session not found: "+params.SessionID)
	}
	return resultResponse(req.ID, sess.Info())
}

func (s *Server) handleSessionHostKeyPending(req Request) *Response {
	if s.sessions == nil {
		return errorResponse(req.ID, CodeInternalError, "sessions are not available")
	}
	var params SessionHostKeyPendingParams
	if err := decodeParams(req.Params, &params); err != nil {
		return errorResponse(req.ID, CodeInvalidParams, "invalid session.hostKeyPending params")
	}
	pending := s.sessions.PendingHostKeys()
	requests := make([]session.PendingHostKey, 0, len(pending))
	for _, item := range pending {
		if params.SessionID != "" && item.SessionID != params.SessionID {
			continue
		}
		requests = append(requests, item)
	}
	return resultResponse(req.ID, SessionHostKeyPendingResult{Requests: requests})
}

func (s *Server) handleSessionHostKeyDecision(req Request) *Response {
	if s.sessions == nil {
		return errorResponse(req.ID, CodeInternalError, "sessions are not available")
	}
	var params SessionHostKeyDecisionParams
	if err := decodeParams(req.Params, &params); err != nil {
		return errorResponse(req.ID, CodeInvalidParams, "invalid session.hostKeyDecision params")
	}
	if params.RequestID == "" {
		return errorResponse(req.ID, CodeInvalidParams, "requestId is required")
	}
	if params.Accept == nil {
		return errorResponse(req.ID, CodeInvalidParams, "accept is required")
	}
	if err := s.sessions.DecideHostKey(params.RequestID, *params.Accept); err != nil {
		if errors.Is(err, session.ErrHostKeyRequestNotFound) {
			return errorResponse(req.ID, CodeHostKeyRequestNotFound, "host key request not found: "+params.RequestID)
		}
		return errorResponse(req.ID, CodeInternalError, err.Error())
	}
	return resultResponse(req.ID, OKResult{OK: true})
}

func (s *Server) handleSessionRDPCertPending(req Request) *Response {
	if s.sessions == nil {
		return errorResponse(req.ID, CodeInternalError, "sessions are not available")
	}
	var params SessionRDPCertPendingParams
	if err := decodeParams(req.Params, &params); err != nil {
		return errorResponse(req.ID, CodeInvalidParams, "invalid session.rdpCertPending params")
	}
	pending := s.sessions.PendingRDPCertificates()
	requests := make([]session.PendingRDPCertificate, 0, len(pending))
	for _, item := range pending {
		if params.SessionID != "" && item.SessionID != params.SessionID {
			continue
		}
		requests = append(requests, item)
	}
	return resultResponse(req.ID, SessionRDPCertPendingResult{Requests: requests})
}

func (s *Server) handleSessionRDPCertDecision(req Request) *Response {
	if s.sessions == nil {
		return errorResponse(req.ID, CodeInternalError, "sessions are not available")
	}
	var params SessionRDPCertDecisionParams
	if err := decodeParams(req.Params, &params); err != nil {
		return errorResponse(req.ID, CodeInvalidParams, "invalid session.rdpCertDecision params")
	}
	if params.SessionID == "" {
		return errorResponse(req.ID, CodeInvalidParams, "sessionId is required")
	}
	if params.RequestID == 0 {
		return errorResponse(req.ID, CodeInvalidParams, "requestId is required")
	}
	if params.Accept == nil {
		return errorResponse(req.ID, CodeInvalidParams, "accept is required")
	}
	if err := s.sessions.DecideRDPCertificate(params.SessionID, params.RequestID, *params.Accept); err != nil {
		switch {
		case errors.Is(err, session.ErrNotFound):
			return errorResponse(req.ID, CodeSessionNotFound, "session not found: "+params.SessionID)
		case errors.Is(err, rdp.ErrCertificateRequestNotFound):
			return errorResponse(req.ID, CodeRDPCertRequestNotFound, "RDP certificate request not found")
		case errors.Is(err, session.ErrUnsupportedKind):
			return errorResponse(req.ID, CodeInvalidParams, "session is not an RDP session")
		default:
			return errorResponse(req.ID, CodeInternalError, err.Error())
		}
	}
	return resultResponse(req.ID, OKResult{OK: true})
}

func (s *Server) handleSessionRDPFocus(req Request) *Response {
	if s.sessions == nil {
		return errorResponse(req.ID, CodeInternalError, "sessions are not available")
	}
	var params SessionRDPFocusParams
	if err := decodeParams(req.Params, &params); err != nil {
		return errorResponse(req.ID, CodeInvalidParams, "invalid session.rdpFocus params")
	}
	if params.SessionID == "" {
		return errorResponse(req.ID, CodeInvalidParams, "sessionId is required")
	}
	if params.Focused == nil {
		return errorResponse(req.ID, CodeInvalidParams, "focused is required")
	}
	if err := s.sessions.SetRDPFocused(params.SessionID, *params.Focused); err != nil {
		switch {
		case errors.Is(err, session.ErrNotFound):
			return errorResponse(req.ID, CodeSessionNotFound, "session not found: "+params.SessionID)
		case errors.Is(err, session.ErrUnsupportedKind):
			return errorResponse(req.ID, CodeInvalidParams, "session is not an RDP session")
		default:
			return errorResponse(req.ID, CodeInternalError, err.Error())
		}
	}
	return resultResponse(req.ID, OKResult{OK: true})
}

func (s *Server) handleSessionResize(req Request) *Response {
	if s.sessions == nil {
		return errorResponse(req.ID, CodeInternalError, "sessions are not available")
	}
	var params SessionResizeParams
	if err := decodeParams(req.Params, &params); err != nil {
		return errorResponse(req.ID, CodeInvalidParams, "invalid session.resize params")
	}
	if params.SessionID == "" {
		return errorResponse(req.ID, CodeInvalidParams, "sessionId is required")
	}
	sess, ok := s.sessions.Get(params.SessionID)
	if !ok {
		return errorResponse(req.ID, CodeSessionNotFound, "session not found: "+params.SessionID)
	}
	if err := sess.Resize(params.Cols, params.Rows); err != nil {
		if errors.Is(err, session.ErrInvalidSize) {
			return errorResponse(req.ID, CodeInvalidParams, err.Error())
		}
		return errorResponse(req.ID, CodeInternalError, err.Error())
	}
	return resultResponse(req.ID, OKResult{OK: true})
}

func (s *Server) handleSessionClose(req Request) *Response {
	if s.sessions == nil {
		return errorResponse(req.ID, CodeInternalError, "sessions are not available")
	}
	var params SessionCloseParams
	if err := decodeParams(req.Params, &params); err != nil {
		return errorResponse(req.ID, CodeInvalidParams, "invalid session.close params")
	}
	if params.SessionID == "" {
		return errorResponse(req.ID, CodeInvalidParams, "sessionId is required")
	}
	if err := s.sessions.Close(params.SessionID); err != nil {
		if errors.Is(err, session.ErrNotFound) {
			return errorResponse(req.ID, CodeSessionNotFound, "session not found: "+params.SessionID)
		}
		return errorResponse(req.ID, CodeInternalError, err.Error())
	}
	return resultResponse(req.ID, OKResult{OK: true})
}

// decodeParams 解码可选参数：空或 null 时保持零值。
func decodeParams(raw json.RawMessage, out any) error {
	if len(raw) == 0 || string(raw) == "null" {
		return nil
	}
	return json.Unmarshal(raw, out)
}

func resultResponse(id json.RawMessage, result any) *Response {
	if len(id) == 0 {
		id = json.RawMessage("null")
	}
	return &Response{JSONRPC: "2.0", ID: id, Result: result}
}

func errorResponse(id json.RawMessage, code int, message string) *Response {
	if len(id) == 0 {
		id = json.RawMessage("null")
	}
	return &Response{JSONRPC: "2.0", ID: id, Error: &RPCError{Code: code, Message: message}}
}

// writeControlResponse 为单条控制响应设置写超时，写完（含失败）后清除截止时间。
func writeControlResponse(conn net.Conn, resp *Response) error {
	_ = conn.SetWriteDeadline(time.Now().Add(controlWriteTimeout))
	defer func() { _ = conn.SetWriteDeadline(time.Time{}) }()
	return writeResponse(conn, resp)
}

func writeResponse(w io.Writer, resp *Response) error {
	data, err := json.Marshal(resp)
	if err != nil {
		return fmt.Errorf("rpc: marshal response: %w", err)
	}
	data = append(data, '\n')
	if _, err := w.Write(data); err != nil {
		return fmt.Errorf("rpc: write response: %w", err)
	}
	return nil
}
