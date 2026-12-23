package vnc

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"dockmoor/core/internal/ssh"
)

// SessionState 是 VNC 会话的生命周期状态。
type SessionState string

const (
	SessionConnecting SessionState = "connecting"
	SessionRunning    SessionState = "running"
	SessionExited     SessionState = "exited"
	SessionFailed     SessionState = "failed"
)

// SessionSink 接收 VNC 会话输出（由 rpc 的二进制流连接实现）。
// 实现必须并发安全，且应是可比较的指针类型（Detach 用身份比较）。
type SessionSink interface {
	SendFrame(update FrameUpdate) error
	SendError(message string) error
	SendExit(code int)
}

// SessionInfo 是 VNC 会话的只读状态快照。
type SessionInfo struct {
	State      SessionState
	Error      string
	PID        int
	Width      int
	Height     int
	Security   string
	ServerName string
}

// SessionOptions 描述一个 VNC 会话。
// 安全约束：VNC 连接始终经 SSH 本地端口转发；SSHRequest/RemoteHost/RemotePort 描述隧道，
// helper 只会拿到 127.0.0.1 上的本地转发端口。Password 只用于启动 helper 的私有管道，
// 启动后立即在内存中清零，不进入 argv、环境变量、文件、日志或控制 JSON。
type SessionOptions struct {
	HelperPath string
	SSHRequest ssh.ResolveRequest
	RemoteHost string
	RemotePort int
	Password   []byte
	// TunnelSecret 是 SSH 隧道使用的密码（SSH 凭据用途），与 VNC Password 隔离；
	// 只传给支持 SecretTunnelOpener 的隧道实现，启动后清零。
	TunnelSecret string
	Width        int
	Height       int
	TunnelOpener TunnelOpener
	// HostKeyPrompter 非空且 TunnelOpener 支持 HostKeyAwareTunnelOpener 时，
	// 建立 SSH 隧道前会先校验主机密钥；首次连接提示交给内核/UI 确认。
	HostKeyPrompter ssh.HostKeyPrompter
}

type Session struct {
	id              string
	helperPath      string
	sshReq          ssh.ResolveRequest
	remoteHost      string
	remotePort      int
	password        []byte
	tunnelSecret    []byte
	width           int
	height          int
	tunnelOpener    TunnelOpener
	hostKeyPrompter ssh.HostKeyPrompter

	ctx    context.Context
	cancel context.CancelFunc

	mu      sync.Mutex
	state   SessionState
	failure string
	helper  *HelperProcess
	tunnel  Tunnel
	ringDir string
	pid     int
	result  ConnectResult
	sink    SessionSink
	closed  bool

	sinkChanged chan struct{}
	closeOnce   sync.Once
}

// NewSession 校验参数并创建一个 VNC 会话，随后在后台建立 SSH 隧道、启动 helper 并连接。
// 校验只覆盖本地参数与 helper 可执行性；隧道/连接失败通过会话状态与流错误帧上报。
func NewSession(id string, opts SessionOptions) (*Session, error) {
	if id == "" {
		return nil, errors.New("vnc: session id is required")
	}
	if err := validateHelperPath(opts.HelperPath); err != nil {
		return nil, err
	}
	if opts.TunnelOpener == nil {
		return nil, errors.New("vnc: SSH tunnel opener is required")
	}
	sshReq := opts.SSHRequest
	sshReq.Target = strings.TrimSpace(sshReq.Target)
	if err := validateSSHRequest(sshReq); err != nil {
		return nil, err
	}
	remoteHost, remotePort, err := normalizeRemoteTarget(opts.RemoteHost, opts.RemotePort)
	if err != nil {
		return nil, err
	}
	width, height := opts.Width, opts.Height
	if width == 0 {
		width = DefaultWidth
	}
	if height == 0 {
		height = DefaultHeight
	}
	if _, err := ComputeRingSpec("/probe", width, height, DefaultSlots); err != nil {
		return nil, err
	}
	password := append([]byte(nil), opts.Password...)
	tunnelSecret := append([]byte(nil), opts.TunnelSecret...)
	ctx, cancel := context.WithCancel(context.Background())
	s := &Session{
		id:              id,
		helperPath:      opts.HelperPath,
		sshReq:          sshReq,
		remoteHost:      remoteHost,
		remotePort:      remotePort,
		password:        password,
		tunnelSecret:    tunnelSecret,
		width:           width,
		height:          height,
		tunnelOpener:    opts.TunnelOpener,
		hostKeyPrompter: opts.HostKeyPrompter,
		ctx:             ctx,
		cancel:          cancel,
		state:           SessionConnecting,
		sinkChanged:     make(chan struct{}, 1),
	}
	go s.run()
	return s, nil
}

func validateSSHRequest(req ssh.ResolveRequest) error {
	if req.Target == "" {
		return errors.New("vnc: SSH target is required")
	}
	if len(req.Target) > 255 || strings.ContainsRune(req.Target, 0) {
		return errors.New("vnc: invalid SSH target")
	}
	for _, r := range req.Target {
		if r <= 0x20 || r == 0x7f {
			return errors.New("vnc: SSH target contains whitespace or control characters")
		}
	}
	if req.Target[0] == '-' {
		return errors.New("vnc: SSH target must not start with '-'")
	}
	if req.Port < 0 || req.Port > 65535 {
		return fmt.Errorf("vnc: SSH port %d is out of range", req.Port)
	}
	if strings.ContainsRune(req.User, 0) || strings.ContainsRune(req.ConfigPath, 0) {
		return errors.New("vnc: SSH request contains NUL byte")
	}
	if req.ConfigPath != "" && !filepath.IsAbs(req.ConfigPath) {
		return errors.New("vnc: SSH config path must be absolute")
	}
	return nil
}

func (s *Session) run() {
	password := s.password
	s.password = nil
	tunnelSecret := s.tunnelSecret
	s.tunnelSecret = nil
	defer func() {
		for i := range password {
			password[i] = 0
		}
		for i := range tunnelSecret {
			tunnelSecret[i] = 0
		}
	}()
	if s.ctx.Err() != nil {
		return
	}

	ringDir, err := os.MkdirTemp("", "dockmoor-vnc-ring-")
	if err != nil {
		s.fail(fmt.Errorf("vnc: create frame ring dir: %w", err))
		return
	}
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		_ = os.RemoveAll(ringDir)
		return
	}
	s.ringDir = ringDir
	s.mu.Unlock()

	var tunnel Tunnel
	if aware, ok := s.tunnelOpener.(HostKeyAwareTunnelOpener); ok {
		tunnel, err = aware.OpenWithSecretAndPrompter(s.ctx, s.sshReq, s.remoteHost, s.remotePort, string(tunnelSecret), s.hostKeyPrompter)
	} else if len(tunnelSecret) > 0 {
		secretOpener, ok := s.tunnelOpener.(SecretTunnelOpener)
		if !ok {
			if s.ctx.Err() == nil {
				s.fail(errors.New("vnc: SSH tunnel opener does not support saved credentials"))
			}
			return
		}
		tunnel, err = secretOpener.OpenWithSecret(s.ctx, s.sshReq, s.remoteHost, s.remotePort, string(tunnelSecret))
	} else {
		tunnel, err = s.tunnelOpener.Open(s.ctx, s.sshReq, s.remoteHost, s.remotePort)
	}
	if err != nil {
		if s.ctx.Err() == nil {
			s.fail(err)
		}
		return
	}
	if tunnel == nil {
		s.fail(errors.New("vnc: SSH tunnel opener returned nil tunnel"))
		return
	}
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		_ = tunnel.Close()
		s.removeRingDir()
		return
	}
	s.tunnel = tunnel
	s.mu.Unlock()

	helper, err := StartHelper(s.helperPath, HelperOptions{
		RingDir:  ringDir,
		Width:    s.width,
		Height:   s.height,
		Slots:    DefaultSlots,
		Password: password,
	})
	if err != nil {
		s.shutdownResources()
		if !s.isClosed() {
			s.fail(err)
		}
		return
	}

	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		_ = helper.Close()
		s.shutdownResources()
		return
	}
	s.helper = helper
	s.pid = helper.PID()
	s.mu.Unlock()

	result, err := helper.Connect(s.ctx, ConnectConfig{Host: LoopbackHost, Port: tunnel.LocalPort()})
	if err != nil {
		s.shutdownResources()
		if !s.isClosed() {
			s.fail(err)
		}
		return
	}

	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		s.shutdownResources()
		return
	}
	s.result = result
	s.width = result.Width
	s.height = result.Height
	s.state = SessionRunning
	s.mu.Unlock()

	go s.frameLoop(helper)
	s.notifySinkChanged()
}

func (s *Session) isClosed() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.closed
}

// shutdownResources 关闭 helper 与 SSH 隧道；可重复调用。
func (s *Session) shutdownResources() {
	s.mu.Lock()
	helper := s.helper
	tunnel := s.tunnel
	ringDir := s.ringDir
	s.helper = nil
	s.tunnel = nil
	s.ringDir = ""
	s.mu.Unlock()
	if helper != nil {
		_ = helper.Close()
	}
	if tunnel != nil {
		_ = tunnel.Close()
	}
	if ringDir != "" {
		_ = os.RemoveAll(ringDir)
	}
}

func (s *Session) removeRingDir() {
	s.mu.Lock()
	ringDir := s.ringDir
	s.ringDir = ""
	s.mu.Unlock()
	if ringDir != "" {
		_ = os.RemoveAll(ringDir)
	}
}

// Info 返回当前会话状态快照。
func (s *Session) Info() SessionInfo {
	s.mu.Lock()
	defer s.mu.Unlock()
	return SessionInfo{
		State:      s.state,
		Error:      s.failure,
		PID:        s.pid,
		Width:      s.width,
		Height:     s.height,
		Security:   s.result.Security,
		ServerName: s.result.ServerName,
	}
}

// Attach 绑定画面/状态接收流。同一会话同一时间只保留一个活跃流。
func (s *Session) Attach(sink SessionSink) {
	if sink == nil {
		return
	}
	s.mu.Lock()
	s.sink = sink
	state, failure := s.state, s.failure
	s.mu.Unlock()
	s.notifySinkChanged()
	switch state {
	case SessionFailed:
		if failure == "" {
			failure = "VNC session failed"
		}
		_ = sink.SendError(failure)
		sink.SendExit(-1)
	case SessionExited:
		sink.SendExit(0)
	}
}

// Detach 解除流绑定；只有当前绑定的 sink 才会被清除。
func (s *Session) Detach(sink SessionSink) {
	if sink == nil {
		return
	}
	s.mu.Lock()
	if s.sink == sink {
		s.sink = nil
	}
	s.mu.Unlock()
}

func (s *Session) notifySinkChanged() {
	select {
	case s.sinkChanged <- struct{}{}:
	default:
	}
}

func (s *Session) currentSink() SessionSink {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.sink
}

// frameLoop 在有流绑定时消费共享内存帧环，并把脏矩形更新交给流。
// 每次新流绑定都会从 sequence 0 开始，使首帧或丢帧后回退为完整帧。
func (s *Session) frameLoop(helper *HelperProcess) {
	var current SessionSink
	var lastSequence uint64
	for {
		if s.ctx.Err() != nil {
			return
		}
		sink := s.currentSink()
		if sink == nil {
			select {
			case <-s.ctx.Done():
				return
			case <-s.sinkChanged:
				continue
			}
		}
		if sink != current {
			current = sink
			lastSequence = 0
		}
		update, err := helper.WaitFrame(s.ctx, lastSequence)
		if err != nil {
			if s.ctx.Err() != nil {
				return
			}
			if s.isClosed() {
				return
			}
			s.shutdownResources()
			message := "vnc: frame stream failed: " + err.Error()
			var ce *ConnectError
			switch {
			case errors.As(err, &ce) && ce.Code == "disconnected":
				message = "vnc: connection lost"
				if ce.Message != "" {
					message = "vnc: connection lost: " + ce.Message
				}
			case errors.Is(err, ErrHelperExited):
				message = "vnc: helper process exited unexpectedly"
			case errors.Is(err, ErrFrameRingClosed):
				message = "vnc: frame ring is closed"
			}
			s.fail(errors.New(message))
			return
		}
		if s.currentSink() != sink {
			current = nil
			continue
		}
		if err := sink.SendFrame(update); err != nil {
			s.Detach(sink)
			current = nil
			continue
		}
		lastSequence = update.Sequence
	}
}

func (s *Session) fail(err error) {
	message := "VNC session failed"
	if err != nil {
		message = err.Error()
	}
	if len(message) > 1024 {
		message = message[:1024]
	}
	s.mu.Lock()
	if s.closed || s.state == SessionFailed || s.state == SessionExited {
		s.mu.Unlock()
		return
	}
	s.state = SessionFailed
	s.failure = message
	sink := s.sink
	s.mu.Unlock()
	if sink != nil {
		_ = sink.SendError(message)
		sink.SendExit(-1)
	}
}

// Close 取消隧道/连接、关闭 helper 并释放帧环/配置目录；可重复调用。
func (s *Session) Close() error {
	s.closeOnce.Do(func() {
		s.mu.Lock()
		s.closed = true
		prevState := s.state
		if s.state == SessionConnecting || s.state == SessionRunning {
			s.state = SessionExited
		}
		sink := s.sink
		s.sink = nil
		s.mu.Unlock()

		s.cancel()
		s.shutdownResources()
		if sink != nil && (prevState == SessionConnecting || prevState == SessionRunning) {
			sink.SendExit(0)
		}
	})
	return nil
}

func (s *Session) inputHelper() (*HelperProcess, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed || s.state != SessionRunning || s.helper == nil {
		if s.failure != "" {
			return nil, fmt.Errorf("vnc: session is not connected: %s", s.failure)
		}
		return nil, fmt.Errorf("vnc: session is not connected (%s)", s.state)
	}
	return s.helper, nil
}

// SendKey 转发一次键盘事件。
func (s *Session) SendKey(ev KeyEvent) error {
	helper, err := s.inputHelper()
	if err != nil {
		return err
	}
	return helper.SendKey(ev)
}

// SendPointer 转发一次指针移动/按键事件。
func (s *Session) SendPointer(ev PointerEvent) error {
	helper, err := s.inputHelper()
	if err != nil {
		return err
	}
	return helper.SendPointer(ev)
}

// WaitFrame 用于让测试/调用方确认会话结束状态；不参与生产流路径。
func (s *Session) WaitState(ctx context.Context, want SessionState) error {
	if ctx == nil {
		ctx = context.Background()
	}
	ticker := time.NewTicker(10 * time.Millisecond)
	defer ticker.Stop()
	for {
		if info := s.Info(); info.State == want {
			return nil
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-ticker.C:
		}
	}
}
