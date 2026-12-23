// Package sftp 管理基于系统 OpenSSH 与 pkg/sftp 的 SFTP 会话。
//
// 每次 Open 启动一个系统 ssh 子进程（参数数组，不经过 shell），通过
// stdin/stdout 管道把它作为 SFTP 协议传输层交给 pkg/sftp：
//   - 若目标已有就绪的 ControlMaster（同一 target/user/port/configPath），
//     子进程通过 `-S <mux socket>` 复用主连接；
//   - 否则启动独立 ssh 进程，强制 StrictHostKeyChecking=yes 与 BatchMode=yes，
//     不等待交互输入、不自动接受未知主机密钥。
//
// 密码与口令不进入参数、环境变量或日志；独立 ssh 进程在调用方通过 Keychain
// 提供 hostId 凭据时使用继承 fd 3 的 askpass 注入，未提供凭据时仅使用密钥 /
// ssh-agent 或复用已认证的 ControlMaster。首次连接某主机仍必须先通过 SSH
// 会话完成主机指纹确认（或已存在于 known_hosts），实际连接始终强制
// StrictHostKeyChecking=yes。管理器只负责 SFTP 会话与目录读取，不进行任何本地文件写入。
package sftp

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	pkgsftp "github.com/pkg/sftp"

	"dockmoor/core/internal/security"
	"dockmoor/core/internal/ssh"
)

const (
	maxStderrBytes      = 8 << 10
	maxErrorDetailBytes = 512
	maxPathBytes        = 4096
	maxEntryNameBytes   = 1024
	maxEntries          = 2000
	defaultOpTimeout    = 15 * time.Second
	processStopTimeout  = 2 * time.Second
)

// 状态常量。
const (
	StateConnected = "connected"
	StateFailed    = "failed"
)

// 执行模式常量。
const (
	ModeMux     = "mux"
	ModeProcess = "process"
)

// SFTP 管理器错误。
var (
	// ErrInvalidPath 表示远程路径不合法（为空、非绝对路径、过长或含控制字符）。
	ErrInvalidPath = errors.New("SFTP 路径无效")
	// ErrNotFound 表示指定 ID 的 SFTP 会话不存在。
	ErrNotFound = errors.New("SFTP 会话不存在")
	// ErrClosed 表示管理器已关闭，拒绝新的 SFTP 会话。
	ErrClosed = errors.New("SFTP 管理器已关闭")
	// ErrUnavailable 表示未配置 SSH 解析器，无法建立 SFTP 会话。
	ErrUnavailable = errors.New("SFTP 不可用")
	// ErrOpenFailed 表示建立 SFTP 连接失败（进程启动、握手、认证或主机密钥校验失败等）。
	ErrOpenFailed = errors.New("SFTP 连接失败")
	// ErrOperationFailed 表示目录读取等 SFTP 操作失败。
	ErrOperationFailed = errors.New("SFTP 操作失败")
	// ErrFailed 表示会话对应的 ssh 进程已退出，会话不可再用。
	ErrFailed = errors.New("SFTP 会话已断开")
)

// Info 是一个 SFTP 会话的只读状态（RPC 返回，不包含凭据）。
type Info struct {
	ID        string `json:"id"`
	Target    string `json:"target"`
	State     string `json:"state"`
	Mode      string `json:"mode"`
	PID       int    `json:"pid"`
	Home      string `json:"home,omitempty"`
	Error     string `json:"error,omitempty"`
	CreatedAt int64  `json:"createdAt"`
}

// Entry 是远端目录中的一个条目。
type Entry struct {
	Name      string `json:"name"`
	Path      string `json:"path"`
	IsDir     bool   `json:"isDir"`
	IsSymlink bool   `json:"isSymlink"`
	Size      int64  `json:"size"`
	Mode      string `json:"mode"`
	Modified  int64  `json:"modified"`
}

// Listing 是一次目录读取结果。
type Listing struct {
	Path      string  `json:"path"`
	Parent    string  `json:"parent"`
	Entries   []Entry `json:"entries"`
	Truncated bool    `json:"truncated,omitempty"`
}

// muxController 抽象 ControlManager 中 SFTP 需要的能力，便于单元测试注入替身。
type muxController interface {
	ActiveSocket(req ssh.ResolveRequest) (string, bool, error)
	SocketAlive(path string) bool
}

type session struct {
	info    Info
	req     ssh.ResolveRequest
	cmd     *exec.Cmd
	stdin   io.WriteCloser
	stdout  io.ReadCloser
	client  *pkgsftp.Client
	stderr  *syncBuffer
	done    chan struct{}
	closing bool
}

// Manager 管理内核生命周期内的全部 SFTP 会话。可被多个 goroutine 并发调用。
type Manager struct {
	resolver *ssh.Resolver
	mux      muxController

	opTimeout   time.Duration
	stopTimeout time.Duration

	mu             sync.Mutex
	closed         bool
	nextID         uint64
	sessions       map[string]*session
	order          []string
	nextTransferID uint64
	transfers      map[string]*transfer
	transferOrder  []string
	transferStore  TransferStore
	autoRetried    map[string]bool
}

// NewManager 创建 SFTP 管理器。control 为 nil（如 Windows 不支持 ControlMaster）
// 时所有 SFTP 会话都使用独立 ssh 进程模式。
func NewManager(resolver *ssh.Resolver, control *ssh.ControlManager) *Manager {
	m := &Manager{
		resolver:    resolver,
		opTimeout:   defaultOpTimeout,
		stopTimeout: processStopTimeout,
		sessions:    make(map[string]*session),
		transfers:   make(map[string]*transfer),
	}
	if control != nil {
		m.mux = control
	}
	return m
}

// OpenOptions 控制 SFTP 会话建立后的附加行为。
type OpenOptions struct {
	// AutoRetry 为 true 时，新会话建立后会自动重试同一目标主机下被内核重启中断的历史传输。
	AutoRetry bool
	// Secret 是调用方从系统凭据库读取的主机密码；仅用于独立 ssh 进程的 fd 3 askpass 注入，
	// 不进入 argv、环境变量、日志或会话状态。ControlMaster 复用模式忽略该字段。
	Secret string
	// HostKeyPrompter 非空时，独立 ssh 进程启动前通过 Resolver.VerifyHostKey 校验主机密钥；
	// ControlMaster 复用模式跳过（主连接已完成校验）。
	HostKeyPrompter ssh.HostKeyPrompter
}

// Open 建立一条 SFTP 会话并返回会话信息。成功后 Home 为远端初始工作目录。
func (m *Manager) Open(ctx context.Context, req ssh.ResolveRequest) (Info, error) {
	return m.OpenWithOptions(ctx, req, OpenOptions{})
}

// OpenWithOptions 与 Open 相同，可按需在本会话建立后自动重试匹配目标的中断历史传输。
func (m *Manager) OpenWithOptions(ctx context.Context, req ssh.ResolveRequest, options OpenOptions) (Info, error) {
	if m == nil || m.resolver == nil {
		return Info{}, ErrUnavailable
	}
	if ctx == nil {
		ctx = context.Background()
	}
	configPath, configExists, err := m.resolver.ConfigForRequest(req)
	if err != nil {
		return Info{}, err
	}

	m.mu.Lock()
	closed := m.closed
	m.mu.Unlock()
	if closed {
		return Info{}, ErrClosed
	}

	mode := ModeProcess
	var args []string
	if m.mux != nil {
		if socketPath, active, activeErr := m.mux.ActiveSocket(req); activeErr == nil && active {
			mode = ModeMux
			args = muxArgs(socketPath, req.Target)
		}
	}
	useAskpass := mode == ModeProcess && options.Secret != ""
	var env []string
	var extraFiles []*os.File
	cleanup := func() {}
	defer func() { cleanup() }()
	if useAskpass {
		env, extraFiles, cleanup, err = m.resolver.PrepareAskpass(options.Secret)
		if err != nil {
			return Info{}, err
		}
	} else {
		env = m.resolver.NonInteractiveEnvironment()
	}
	if mode == ModeProcess {
		if options.HostKeyPrompter != nil {
			if err := m.resolver.VerifyHostKey(ctx, req, options.HostKeyPrompter); err != nil {
				return Info{}, err
			}
		}
		args = standaloneArgs(configPath, configExists, req, useAskpass)
	}

	cmd := exec.Command(m.resolver.BinaryPath(), args...)
	configureCommand(cmd)
	cmd.Env = env
	if len(extraFiles) > 0 {
		cmd.ExtraFiles = extraFiles
	}
	stderr := &syncBuffer{limit: maxStderrBytes}
	cmd.Stderr = stderr

	inRead, inWrite, err := os.Pipe()
	if err != nil {
		return Info{}, fmt.Errorf("%w：%s", ErrOpenFailed, cleanError(err.Error()))
	}
	outRead, outWrite, err := os.Pipe()
	if err != nil {
		_ = inRead.Close()
		_ = inWrite.Close()
		return Info{}, fmt.Errorf("%w：%s", ErrOpenFailed, cleanError(err.Error()))
	}
	cmd.Stdin = inRead
	cmd.Stdout = outWrite
	if err := cmd.Start(); err != nil {
		_ = inRead.Close()
		_ = inWrite.Close()
		_ = outRead.Close()
		_ = outWrite.Close()
		return Info{}, fmt.Errorf("%w：%s", ErrOpenFailed, cleanError(err.Error()))
	}
	// 子进程已继承 stdin 读端与 stdout 写端，父进程只保留另一端。
	_ = inRead.Close()
	_ = outWrite.Close()
	// askpass fd 3 读端已被子进程继承，立即关闭父进程副本。
	cleanup()
	cleanup = func() {}

	done := make(chan struct{})
	var waitErr error
	go func() {
		waitErr = cmd.Wait()
		close(done)
	}()

	opCtx, cancel := m.operationContext(ctx)
	defer cancel()

	type connectResult struct {
		client *pkgsftp.Client
		home   string
		err    error
	}
	resultCh := make(chan connectResult, 1)
	go func() {
		client, pipeErr := pkgsftp.NewClientPipe(outRead, inWrite)
		if pipeErr != nil {
			resultCh <- connectResult{err: pipeErr}
			return
		}
		home, wdErr := client.Getwd()
		if wdErr != nil {
			resultCh <- connectResult{client: client, err: wdErr}
			return
		}
		resultCh <- connectResult{client: client, home: home}
	}()

	var result connectResult
	select {
	case result = <-resultCh:
	case <-opCtx.Done():
		_ = stopCommand(cmd, done, m.effectiveStopTimeout())
		_ = outRead.Close()
		_ = inWrite.Close()
		if errors.Is(opCtx.Err(), context.DeadlineExceeded) {
			return Info{}, fmt.Errorf("%w：连接超时（%s）", ErrOpenFailed, m.effectiveOpTimeout())
		}
		return Info{}, fmt.Errorf("%w：已取消", ErrOpenFailed)
	}

	if result.err != nil {
		_ = stopCommand(cmd, done, m.effectiveStopTimeout())
		_ = outRead.Close()
		if result.client != nil {
			_ = result.client.Close()
		} else {
			_ = inWrite.Close()
		}
		detail := lastNonEmptyLine(stderr.String())
		if detail == "" {
			detail = result.err.Error()
		}
		if errors.Is(result.err, io.EOF) || errors.Is(result.err, io.ErrUnexpectedEOF) {
			if detail == "" || detail == result.err.Error() {
				detail = "连接被对端关闭"
			}
		}
		return Info{}, fmt.Errorf("%w：%s", ErrOpenFailed, cleanError(detail))
	}

	home, err := cleanHomePath(result.home)
	if err != nil {
		_ = stopCommand(cmd, done, m.effectiveStopTimeout())
		_ = outRead.Close()
		_ = result.client.Close()
		return Info{}, fmt.Errorf("%w：远端返回了无效的初始目录（%s）", ErrOpenFailed, cleanError(result.home))
	}

	s := &session{
		info: Info{
			Target:    req.Target,
			State:     StateConnected,
			Mode:      mode,
			PID:       cmd.Process.Pid,
			Home:      home,
			CreatedAt: time.Now().UnixMilli(),
		},
		req:    req,
		cmd:    cmd,
		stdin:  inWrite,
		stdout: outRead,
		client: result.client,
		stderr: stderr,
		done:   done,
	}

	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		s.closing = true
		m.cleanupSession(s)
		return Info{}, ErrClosed
	}
	m.nextID++
	s.info.ID = fmt.Sprintf("sftp-%d", m.nextID)
	m.sessions[s.info.ID] = s
	m.order = append(m.order, s.info.ID)
	info := s.info
	m.mu.Unlock()

	go m.monitorProcess(s, func() error { return waitErr })
	if options.AutoRetry {
		m.autoRetryRestoredForSession(info.ID, info.Target)
	}
	return info, nil
}

// Get 返回指定会话的当前状态。
func (m *Manager) Get(id string) (Info, bool) {
	if m == nil {
		return Info{}, false
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	s := m.sessions[id]
	if s == nil {
		return Info{}, false
	}
	return s.info, true
}

// List 读取指定会话的远端目录。rawPath 为空时使用会话初始工作目录（Home）。
// 返回的条目按「目录优先、名称不区分大小写升序」排序，最多返回 maxEntries 条。
func (m *Manager) List(ctx context.Context, id, rawPath string) (Listing, error) {
	if m == nil || m.resolver == nil {
		return Listing{}, ErrUnavailable
	}
	if ctx == nil {
		ctx = context.Background()
	}

	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return Listing{}, ErrClosed
	}
	s := m.sessions[id]
	if s == nil {
		m.mu.Unlock()
		return Listing{}, ErrNotFound
	}
	state := s.info.State
	failure := s.info.Error
	home := s.info.Home
	client := s.client
	m.mu.Unlock()

	if state != StateConnected || client == nil {
		if failure == "" {
			failure = "会话已结束"
		}
		return Listing{}, fmt.Errorf("%w：%s", ErrFailed, failure)
	}

	targetPath := rawPath
	if targetPath == "" {
		targetPath = home
	}
	cleanPath, err := validateRemotePath(targetPath)
	if err != nil {
		return Listing{}, err
	}

	opCtx, cancel := m.operationContext(ctx)
	defer cancel()
	infos, err := client.ReadDirContext(opCtx, cleanPath)
	if err != nil {
		detail := cleanError(err.Error())
		switch {
		case errors.Is(opCtx.Err(), context.DeadlineExceeded):
			detail = fmt.Sprintf("读取目录超时（%s）", m.effectiveOpTimeout())
		case errors.Is(err, io.EOF), errors.Is(err, io.ErrUnexpectedEOF):
			detail = "连接已断开"
		}
		if detail == "" {
			detail = "未知错误"
		}
		return Listing{}, fmt.Errorf("%w：%s", ErrOperationFailed, detail)
	}

	entries := make([]Entry, 0, len(infos))
	for _, fi := range infos {
		if fi == nil {
			continue
		}
		name := fi.Name()
		if name == "" || name == "." || name == ".." ||
			strings.ContainsAny(name, "/\x00") ||
			!utf8.ValidString(name) || hasControlCharacter(name) ||
			len(name) > maxEntryNameBytes {
			continue
		}
		modified := int64(0)
		if mod := fi.ModTime(); !mod.IsZero() {
			modified = mod.Unix()
		}
		entries = append(entries, Entry{
			Name:      name,
			Path:      path.Join(cleanPath, name),
			IsDir:     fi.IsDir(),
			IsSymlink: fi.Mode()&os.ModeSymlink != 0,
			Size:      fi.Size(),
			Mode:      fi.Mode().String(),
			Modified:  modified,
		})
	}
	sort.SliceStable(entries, func(i, j int) bool {
		if entries[i].IsDir != entries[j].IsDir {
			return entries[i].IsDir
		}
		li := strings.ToLower(entries[i].Name)
		lj := strings.ToLower(entries[j].Name)
		if li != lj {
			return li < lj
		}
		return entries[i].Name < entries[j].Name
	})
	truncated := false
	if len(entries) > maxEntries {
		entries = entries[:maxEntries]
		truncated = true
	}

	parent := ""
	if cleanPath != "/" {
		parent = path.Dir(cleanPath)
	}
	return Listing{
		Path:      cleanPath,
		Parent:    parent,
		Entries:   entries,
		Truncated: truncated,
	}, nil
}

// CloseSession 结束并移除一条 SFTP 会话。已断开的会话也可用 CloseSession 清理。
func (m *Manager) CloseSession(id string) error {
	if m == nil {
		return ErrNotFound
	}
	m.mu.Lock()
	s := m.sessions[id]
	if s == nil {
		m.mu.Unlock()
		return ErrNotFound
	}
	delete(m.sessions, id)
	m.removeOrderLocked(id)
	s.closing = true
	jobs := m.collectSessionTransfersLocked(id)
	m.mu.Unlock()

	// 先等待传输任务在仍可用的连接上完成取消清理（例如删除远端临时文件），
	// 再终止 ssh 进程强制解除可能阻塞的 I/O。
	waitForTransfers(jobs, transferCancelGrace)
	m.cleanupSession(s)
	waitForTransfers(jobs, transferWaitTime)
	return nil
}

// CloseAll 关闭管理器：拒绝新会话，并终止全部 SFTP 会话。
// 可重复调用；应在 ControlMaster 与会话管理器关闭之前调用。
func (m *Manager) Close() {
	if m == nil {
		return
	}
	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return
	}
	m.closed = true
	sessions := make([]*session, 0, len(m.order))
	for _, id := range m.order {
		if s := m.sessions[id]; s != nil {
			sessions = append(sessions, s)
			s.closing = true
		}
	}
	m.sessions = make(map[string]*session)
	m.order = nil
	jobs := m.collectAllTransfersLocked()
	m.mu.Unlock()

	waitForTransfers(jobs, transferCancelGrace)
	var wg sync.WaitGroup
	for _, s := range sessions {
		wg.Add(1)
		go func(s *session) {
			defer wg.Done()
			m.cleanupSession(s)
		}(s)
	}
	wg.Wait()
	waitForTransfers(jobs, transferWaitTime)
}

func (m *Manager) cleanupSession(s *session) {
	if s == nil {
		return
	}
	if s.cmd != nil {
		_ = stopCommand(s.cmd, s.done, m.effectiveStopTimeout())
	}
	if s.stdout != nil {
		_ = s.stdout.Close()
	}
	if s.client != nil {
		_ = s.client.Close()
	} else if s.stdin != nil {
		_ = s.stdin.Close()
	}
}

func (m *Manager) monitorProcess(s *session, waitErr func() error) {
	<-s.done
	err := waitErr()
	detail := lastNonEmptyLine(s.stderr.String())
	detail = truncateBytes(security.Redact(detail), maxErrorDetailBytes)

	m.mu.Lock()
	defer m.mu.Unlock()
	if s.closing {
		return
	}
	if current, ok := m.sessions[s.info.ID]; !ok || current != s {
		return
	}
	s.info.PID = 0
	s.info.State = StateFailed
	s.info.Error = formatProcessExit(err, detail)
}

func formatProcessExit(err error, detail string) string {
	code := 0
	if err != nil {
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) {
			code = exitErr.ExitCode()
		} else {
			if detail == "" {
				detail = err.Error()
			}
			return "SFTP ssh 进程已退出：" + detail
		}
	}
	if detail == "" {
		detail = "无错误输出"
	}
	return fmt.Sprintf("SFTP ssh 进程已退出（退出码 %d）：%s", code, detail)
}

func (m *Manager) removeOrderLocked(id string) {
	for i, current := range m.order {
		if current == id {
			m.order = append(m.order[:i], m.order[i+1:]...)
			return
		}
	}
}

func (m *Manager) operationContext(parent context.Context) (context.Context, context.CancelFunc) {
	return context.WithTimeout(parent, m.effectiveOpTimeout())
}

func (m *Manager) effectiveOpTimeout() time.Duration {
	if m.opTimeout > 0 {
		return m.opTimeout
	}
	return defaultOpTimeout
}

func (m *Manager) effectiveStopTimeout() time.Duration {
	if m.stopTimeout > 0 {
		return m.stopTimeout
	}
	return processStopTimeout
}

// standaloneArgs 构造独立 SFTP 子进程的参数数组：
// 强制 StrictHostKeyChecking=yes（不自动接受未知主机密钥，变化的主机密钥直接拒绝）、
// BatchMode=yes（不等待交互输入），并禁用用户配置中的 ControlMaster/ControlPath，
// 确保该进程完全独立。末尾 `-s -- <target> sftp` 请求远端 SFTP 子系统。
func standaloneArgs(configPath string, configExists bool, req ssh.ResolveRequest, useAskpass bool) []string {
	args := []string{"-o", "StrictHostKeyChecking=yes"}
	if useAskpass {
		// BatchMode=yes 会禁用密码/口令提示，导致 SSH_ASKPASS 被忽略。
		args = append(args, "-o", "BatchMode=no", "-o", "NumberOfPasswordPrompts=1")
	} else {
		args = append(args, "-o", "BatchMode=yes")
	}
	args = append(args,
		"-o", "ControlMaster=no",
		"-o", "ControlPath=none",
		"-o", "ControlPersist=no",
	)
	if configExists {
		args = append(args, "-F", configPath)
	}
	if req.User != "" {
		args = append(args, "-l", req.User)
	}
	if req.Port > 0 {
		args = append(args, "-p", strconv.Itoa(req.Port))
	}
	args = append(args, "-s", "--", req.Target, "sftp")
	return args
}

// muxArgs 构造复用 ControlMaster 的 SFTP 客户端参数数组。
// -F /dev/null 避免解析用户 ssh_config；-S 指定明确 mux socket。
func muxArgs(socketPath, target string) []string {
	return []string{
		"-F", os.DevNull,
		"-S", socketPath,
		"-o", "ControlMaster=no",
		"-o", "ControlPersist=no",
		"-o", "StrictHostKeyChecking=yes",
		"-o", "BatchMode=yes",
		"-s", "--", target, "sftp",
	}
}

func validateRemotePath(raw string) (string, error) {
	if raw == "" {
		return "", fmt.Errorf("%w：路径为空", ErrInvalidPath)
	}
	if len(raw) > maxPathBytes {
		return "", fmt.Errorf("%w：路径超过 %d 字节", ErrInvalidPath, maxPathBytes)
	}
	if !utf8.ValidString(raw) {
		return "", fmt.Errorf("%w：路径不是有效 UTF-8", ErrInvalidPath)
	}
	if hasControlCharacter(raw) {
		return "", fmt.Errorf("%w：路径包含控制字符", ErrInvalidPath)
	}
	if raw[0] != '/' {
		return "", fmt.Errorf("%w：必须为绝对路径", ErrInvalidPath)
	}
	return path.Clean(raw), nil
}

func cleanHomePath(home string) (string, error) {
	if home == "" {
		return "/", nil
	}
	return validateRemotePath(home)
}

func hasControlCharacter(s string) bool {
	for _, r := range s {
		if unicode.IsControl(r) {
			return true
		}
	}
	return false
}

func cleanError(s string) string {
	return truncateBytes(strings.TrimSpace(security.Redact(s)), maxErrorDetailBytes)
}

type syncBuffer struct {
	mu    sync.Mutex
	buf   strings.Builder
	limit int
}

func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.limit <= 0 || b.buf.Len() < b.limit {
		room := len(p)
		if b.limit > 0 && b.buf.Len()+room > b.limit {
			room = b.limit - b.buf.Len()
		}
		if room > 0 {
			_, _ = b.buf.Write(p[:room])
		}
	}
	return len(p), nil
}

func (b *syncBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

func lastNonEmptyLine(s string) string {
	lines := strings.Split(s, "\n")
	for i := len(lines) - 1; i >= 0; i-- {
		if line := strings.TrimSpace(lines[i]); line != "" {
			return line
		}
	}
	return ""
}

func truncateBytes(s string, limit int) string {
	if limit <= 0 || len(s) <= limit {
		return s
	}
	cut := limit
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return s[:cut]
}

func waitDone(done <-chan struct{}, timeout time.Duration) bool {
	select {
	case <-done:
		return true
	default:
	}
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	select {
	case <-done:
		return true
	case <-timer.C:
		return false
	}
}
