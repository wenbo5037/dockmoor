// Package forward 管理 SSH 端口转发（-L 本地 / -R 远程 / -D 动态 SOCKS）。
//
// 策略：
//   - 若目标已有就绪的 ControlMaster（同一 target/user/port/configPath），优先通过
//     `ssh -O forward` 在该主连接上申请转发；取消时使用 `ssh -O cancel`。
//   - 没有可用 ControlMaster，或 `ssh -O forward` 失败时，退回启动独立的
//     `ssh -N` 子进程（不经过 shell、参数数组、最小环境变量）并监视其生命周期。
//
// 密码与口令绝不进入参数、环境变量或日志；独立进程在调用方通过 Keychain
// 提供 hostId 凭据时使用继承 fd 3 的 askpass 注入（BatchMode=no），未提供凭据时
// 仍使用 BatchMode=yes；两种模式均强制 StrictHostKeyChecking=yes，未知或变化的
// 主机密钥不会被自动接受，首次连接某主机需先通过 SSH 会话完成主机指纹确认。
package forward

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"dockmoor/core/internal/security"
	"dockmoor/core/internal/ssh"
)

const (
	maxStderrBytes       = 8 << 10
	maxErrorDetailBytes  = 512
	maxDestHostBytes     = 253
	muxCommandTimeout    = 2 * time.Second
	processStopTimeout   = 2 * time.Second
	defaultMuxSocketWait = 150 * time.Millisecond
)

// 端口转发错误。
var (
	// ErrInvalidSpec 表示转发规格不合法（类型、端口、监听地址或目标主机）。
	ErrInvalidSpec = errors.New("forward: invalid forwarding specification")
	// ErrNotFound 表示指定 ID 的转发不存在。
	ErrNotFound = errors.New("forward: forwarding not found")
	// ErrDuplicate 表示完全相同的转发目标与规格已有一条活动转发。
	// OpenSSH mux 对重复的 -O forward 请求会再次返回成功但不会建立第二个监听，
	// 因此在进入 ssh 之前由管理器直接拒绝，避免取消其中一条时误关共享监听。
	ErrDuplicate = errors.New("forward: identical forwarding already exists")
	// ErrClosed 表示管理器已关闭，拒绝新的转发。
	ErrClosed = errors.New("forward: manager is closed")
	// ErrUnavailable 表示未配置 SSH 解析器，无法执行端口转发。
	ErrUnavailable = errors.New("forward: ssh resolver is not available")
)

// Kind 是转发类型。
type Kind string

const (
	// KindLocal 对应 ssh -L：本地监听，经远端转发到目标。
	KindLocal Kind = "local"
	// KindRemote 对应 ssh -R：远端监听，转发到本机侧可达的目标。
	KindRemote Kind = "remote"
	// KindDynamic 对应 ssh -D：本地 SOCKS4/5 动态代理。
	KindDynamic Kind = "dynamic"
)

// 状态常量。
const (
	StateActive = "active"
	StateFailed = "failed"
)

// 执行模式常量。
const (
	ModeMux     = "mux"
	ModeProcess = "process"
)

// Spec 描述一条端口转发的监听端与目标端。
// ListenHost 为空时默认 127.0.0.1；DestHost/DestPort 仅 local/remote 使用。
type Spec struct {
	Kind       Kind   `json:"kind"`
	ListenHost string `json:"listenHost"`
	ListenPort int    `json:"listenPort"`
	DestHost   string `json:"destHost,omitempty"`
	DestPort   int    `json:"destPort,omitempty"`
}

// Info 是转发状态（RPC 返回，不包含凭据）。
type Info struct {
	ID         string `json:"id"`
	Kind       Kind   `json:"kind"`
	ListenHost string `json:"listenHost"`
	ListenPort int    `json:"listenPort"`
	DestHost   string `json:"destHost,omitempty"`
	DestPort   int    `json:"destPort,omitempty"`
	Target     string `json:"target"`
	State      string `json:"state"`
	Mode       string `json:"mode"`
	PID        int    `json:"pid"`
	Error      string `json:"error,omitempty"`
	CreatedAt  int64  `json:"createdAt"`
}

// muxController 抽象 ControlManager 中端口转发需要的能力，便于单元测试注入替身。
type muxController interface {
	ActiveSocket(req ssh.ResolveRequest) (string, bool, error)
	SocketAlive(path string) bool
}

// Manager 管理内核生命周期内的全部端口转发。可被多个 goroutine 并发调用。
type Manager struct {
	resolver *ssh.Resolver
	mux      muxController

	muxTimeout  time.Duration
	stopTimeout time.Duration

	// createMu 串行化 Create，保证重复转发检查与登记之间没有竞争窗口。
	createMu sync.Mutex

	mu      sync.Mutex
	closed  bool
	nextID  uint64
	entries map[string]*entry
	order   []string
}

type entry struct {
	info       Info
	req        ssh.ResolveRequest
	flag       string
	value      string
	socketPath string
	cmd        *exec.Cmd
	stderr     *syncBuffer
	done       chan struct{}
	canceled   bool
	canceling  bool
}

// NewManager 创建端口转发管理器。control 为 nil 时（如 Windows 降级）
// 所有转发都走独立进程模式。
func NewManager(resolver *ssh.Resolver, control *ssh.ControlManager) *Manager {
	m := &Manager{
		resolver:    resolver,
		muxTimeout:  muxCommandTimeout,
		stopTimeout: processStopTimeout,
		entries:     make(map[string]*entry),
	}
	if control != nil {
		m.mux = control
	}
	return m
}

// CreateOptions 控制独立端口转发进程的认证方式。
type CreateOptions struct {
	// Secret 是调用方从系统凭据库读取的主机密码；仅用于独立 ssh 进程的 fd 3
	// askpass 注入，不进入 argv、环境变量、日志或转发状态。复用 ControlMaster 时忽略。
	Secret string
	// HostKeyPrompter 非空时，在启动独立 ssh 进程前通过 Resolver.VerifyHostKey
	// 校验主机密钥（known_hosts 已信任则静默通过；首次连接由回调决定）。
	HostKeyPrompter ssh.HostKeyPrompter
}

// Create 创建端口转发并立即返回状态（active 或错误），不注入保存的主机密码。
func (m *Manager) Create(ctx context.Context, req ssh.ResolveRequest, spec Spec) (Info, error) {
	return m.CreateWithOptions(ctx, req, spec, CreateOptions{})
}

// CreateWithOptions 创建端口转发并立即返回状态（active 或错误）。
//   - 优先尝试已有 ControlMaster 的 `ssh -O forward`；
//   - 不可用或失败时启动独立 `ssh -N` 进程（可带 askpass 保存密码）；
//   - 两者都失败时返回错误，不登记条目。
func (m *Manager) CreateWithOptions(ctx context.Context, req ssh.ResolveRequest, spec Spec, options CreateOptions) (Info, error) {
	if m == nil || m.resolver == nil {
		return Info{}, ErrUnavailable
	}
	if ctx == nil {
		ctx = context.Background()
	}
	m.createMu.Lock()
	defer m.createMu.Unlock()
	normalized, err := spec.normalize()
	if err != nil {
		return Info{}, err
	}
	flag, value := normalized.flagAndValue()
	configPath, configExists, err := m.resolver.ConfigForRequest(req)
	if err != nil {
		return Info{}, err
	}

	m.mu.Lock()
	closed := m.closed
	duplicate := m.hasActiveDuplicateLocked(req, flag, value)
	m.mu.Unlock()
	if closed {
		return Info{}, ErrClosed
	}
	if duplicate {
		return Info{}, ErrDuplicate
	}

	var muxErr error
	if m.mux != nil {
		if socketPath, active, activeErr := m.mux.ActiveSocket(req); activeErr == nil && active {
			if err := m.runMuxCommand(ctx, socketPath, "forward", flag, value, req.Target); err == nil {
				e := &entry{
					info: Info{
						Kind:       normalized.Kind,
						ListenHost: normalized.ListenHost,
						ListenPort: normalized.ListenPort,
						DestHost:   normalized.DestHost,
						DestPort:   normalized.DestPort,
						Target:     req.Target,
						State:      StateActive,
						Mode:       ModeMux,
						CreatedAt:  time.Now().UnixMilli(),
					},
					req:        req,
					flag:       flag,
					value:      value,
					socketPath: socketPath,
				}
				if err := m.register(e); err != nil {
					// 与 Close 竞争：撤销刚申请的 mux 转发，避免遗留。
					_ = m.runMuxCommand(context.Background(), socketPath, "cancel", flag, value, req.Target)
					return Info{}, err
				}
				return e.info, nil
			} else {
				muxErr = err
			}
		}
	}

	if options.HostKeyPrompter != nil {
		if err := m.resolver.VerifyHostKey(ctx, req, options.HostKeyPrompter); err != nil {
			return Info{}, err
		}
	}

	useAskpass := options.Secret != ""
	env := m.resolver.NonInteractiveEnvironment()
	var extraFiles []*os.File
	if useAskpass {
		var cleanup func()
		authEnv, authFiles, authCleanup, authErr := m.resolver.PrepareAskpass(options.Secret)
		if authErr != nil {
			if muxErr != nil {
				return Info{}, fmt.Errorf("ControlMaster 转发失败：%v；独立 ssh 认证准备失败：%v", muxErr, authErr)
			}
			return Info{}, authErr
		}
		env, extraFiles, cleanup = authEnv, authFiles, authCleanup
		defer cleanup()
	}
	args := standaloneArgs(configPath, configExists, req, flag, value, useAskpass)
	cmd := exec.Command(m.resolver.BinaryPath(), args...)
	configureCommand(cmd)
	cmd.Env = env
	if len(extraFiles) > 0 {
		cmd.ExtraFiles = extraFiles
	}
	stderr := &syncBuffer{limit: maxStderrBytes}
	cmd.Stderr = stderr
	if err := cmd.Start(); err != nil {
		if muxErr != nil {
			return Info{}, fmt.Errorf("ControlMaster 转发失败：%v；独立 ssh 进程启动失败：%v", muxErr, err)
		}
		return Info{}, fmt.Errorf("forward: start independent ssh process: %w", err)
	}

	e := &entry{
		info: Info{
			Kind:       normalized.Kind,
			ListenHost: normalized.ListenHost,
			ListenPort: normalized.ListenPort,
			DestHost:   normalized.DestHost,
			DestPort:   normalized.DestPort,
			Target:     req.Target,
			State:      StateActive,
			Mode:       ModeProcess,
			PID:        cmd.Process.Pid,
			CreatedAt:  time.Now().UnixMilli(),
		},
		req:    req,
		flag:   flag,
		value:  value,
		cmd:    cmd,
		stderr: stderr,
		done:   make(chan struct{}),
	}
	if err := m.register(e); err != nil {
		_ = stopCommand(cmd, e.done, m.effectiveStopTimeout())
		return Info{}, err
	}
	go m.waitProcess(e)
	return e.info, nil
}

func (m *Manager) hasActiveDuplicateLocked(req ssh.ResolveRequest, flag, value string) bool {
	for _, id := range m.order {
		e := m.entries[id]
		if e == nil || e.info.State != StateActive {
			continue
		}
		if e.flag == flag && e.value == value && e.req == req {
			return true
		}
	}
	return false
}

func (m *Manager) register(e *entry) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closed {
		return ErrClosed
	}
	m.nextID++
	e.info.ID = fmt.Sprintf("f%d", m.nextID)
	m.entries[e.info.ID] = e
	m.order = append(m.order, e.info.ID)
	return nil
}

func (m *Manager) waitProcess(e *entry) {
	err := e.cmd.Wait()
	close(e.done)

	detail := lastNonEmptyLine(e.stderr.String())
	detail = truncateBytes(security.Redact(detail), maxErrorDetailBytes)

	m.mu.Lock()
	defer m.mu.Unlock()
	if e.canceled {
		return
	}
	if current, ok := m.entries[e.info.ID]; !ok || current != e {
		return
	}
	e.info.PID = 0
	e.info.State = StateFailed
	e.info.Error = formatProcessExit(err, detail)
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
			return "独立 ssh 转发进程已退出：" + detail
		}
	}
	if detail == "" {
		detail = "无错误输出"
	}
	return fmt.Sprintf("独立 ssh 转发进程已退出（退出码 %d）：%s", code, detail)
}

// List 返回全部转发状态（按创建顺序）。对 mux 模式会检查主连接 socket 是否仍存活，
// 若主连接已结束则把对应条目标记为 failed 并附带原因。
func (m *Manager) List() []Info {
	if m == nil {
		return []Info{}
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	result := make([]Info, 0, len(m.order))
	for _, id := range m.order {
		e := m.entries[id]
		if e == nil {
			continue
		}
		if e.info.State == StateActive && e.info.Mode == ModeMux {
			if m.mux == nil || !m.mux.SocketAlive(e.socketPath) {
				e.info.State = StateFailed
				e.info.Error = "ControlMaster 已结束，端口转发已停止"
			}
		}
		result = append(result, e.info)
	}
	return result
}

// Cancel 取消或移除一条转发：
//   - active 的 mux 转发发送 `ssh -O cancel`，失败且 socket 仍存活时返回错误并保留条目以便重试；
//   - active 的独立进程发送 SIGTERM，超时后 SIGKILL，并等待回收；
//   - 已失败条目直接移除。
func (m *Manager) Cancel(ctx context.Context, id string) error {
	if m == nil {
		return ErrNotFound
	}
	if ctx == nil {
		ctx = context.Background()
	}
	m.mu.Lock()
	e, ok := m.entries[id]
	if !ok {
		m.mu.Unlock()
		return ErrNotFound
	}
	if e.canceling {
		m.mu.Unlock()
		return ErrNotFound
	}
	if e.info.State == StateFailed {
		delete(m.entries, id)
		m.removeOrderLocked(id)
		m.mu.Unlock()
		return nil
	}
	e.canceling = true
	mode := e.info.Mode
	socketPath := e.socketPath
	flag, value := e.flag, e.value
	req := e.req
	cmd := e.cmd
	done := e.done
	if mode == ModeProcess {
		e.canceled = true
		delete(m.entries, id)
		m.removeOrderLocked(id)
		m.mu.Unlock()
		if cmd == nil || cmd.Process == nil {
			return nil
		}
		return stopCommand(cmd, done, m.effectiveStopTimeout())
	}
	m.mu.Unlock()

	var cancelErr error
	if m.mux != nil {
		cancelErr = m.runMuxCommand(ctx, socketPath, "cancel", flag, value, req.Target)
	}
	if cancelErr != nil && m.mux != nil && m.mux.SocketAlive(socketPath) {
		m.mu.Lock()
		e.canceling = false
		m.mu.Unlock()
		return cancelErr
	}

	m.mu.Lock()
	if current, ok := m.entries[id]; ok && current == e {
		delete(m.entries, id)
		m.removeOrderLocked(id)
	}
	m.mu.Unlock()
	return nil
}

func (m *Manager) removeOrderLocked(id string) {
	for i, current := range m.order {
		if current == id {
			m.order = append(m.order[:i], m.order[i+1:]...)
			return
		}
	}
}

// Close 关闭管理器：拒绝新转发，取消全部 mux 转发并终止独立进程。
// 可重复调用；调用方应在 ControlMaster 与会话关闭之前调用。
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
	entries := make([]*entry, 0, len(m.order))
	for _, id := range m.order {
		if e := m.entries[id]; e != nil {
			entries = append(entries, e)
			if e.info.Mode == ModeProcess {
				e.canceled = true
			}
		}
	}
	m.entries = make(map[string]*entry)
	m.order = nil
	m.mu.Unlock()

	var wg sync.WaitGroup
	for _, e := range entries {
		wg.Add(1)
		go func(e *entry) {
			defer wg.Done()
			switch e.info.Mode {
			case ModeMux:
				if m.mux != nil && e.info.State == StateActive {
					_ = m.runMuxCommand(context.Background(), e.socketPath, "cancel", e.flag, e.value, e.req.Target)
				}
			case ModeProcess:
				if e.info.State == StateActive && e.cmd != nil {
					_ = stopCommand(e.cmd, e.done, m.effectiveStopTimeout())
				}
			}
		}(e)
	}
	wg.Wait()
}

func (m *Manager) runMuxCommand(parent context.Context, socketPath, command, flag, value, target string) error {
	if parent == nil {
		parent = context.Background()
	}
	timeout := m.muxTimeout
	if timeout <= 0 {
		timeout = muxCommandTimeout
	}
	ctx, cancel := context.WithTimeout(parent, timeout)
	defer cancel()

	// -F /dev/null：不解析用户 ssh_config，-S 已给出明确 mux socket；
	// -O 仅与本地 mux 进程通信，不新建网络连接。
	args := []string{"-F", os.DevNull, "-S", socketPath, "-O", command, flag, value, "--", target}
	cmd := exec.CommandContext(ctx, m.resolver.BinaryPath(), args...)
	cmd.Env = m.resolver.NonInteractiveEnvironment()
	var stderr syncBuffer
	stderr.limit = maxStderrBytes
	cmd.Stderr = &stderr
	err := cmd.Run()
	if err == nil {
		return nil
	}
	detail := lastNonEmptyLine(stderr.String())
	if detail == "" {
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			detail = fmt.Sprintf("超时（%s）", timeout)
		} else {
			detail = err.Error()
		}
	}
	detail = truncateBytes(security.Redact(detail), maxErrorDetailBytes)
	return fmt.Errorf("ssh -O %s 失败：%s", command, detail)
}

func (m *Manager) effectiveMuxTimeout() time.Duration {
	if m.muxTimeout > 0 {
		return m.muxTimeout
	}
	return muxCommandTimeout
}

func (m *Manager) effectiveStopTimeout() time.Duration {
	if m.stopTimeout > 0 {
		return m.stopTimeout
	}
	return processStopTimeout
}

// standaloneArgs 构造独立端口转发进程的参数数组：
// 强制 StrictHostKeyChecking=yes（不自动接受未知主机密钥，变化的主机密钥直接拒绝）、
// BatchMode=yes（不等待交互输入）、ExitOnForwardFailure=yes（绑定失败即退出），
// 并禁用用户配置中的 ControlMaster/ControlPath，确保该进程完全独立。
func standaloneArgs(configPath string, configExists bool, req ssh.ResolveRequest, flag, value string, useAskpass bool) []string {
	args := []string{
		"-N",
		"-o", "StrictHostKeyChecking=yes",
		"-o", "ExitOnForwardFailure=yes",
	}
	if useAskpass {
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
	args = append(args, flag, value, "--", req.Target)
	return args
}

func (s Spec) normalize() (Spec, error) {
	s.Kind = Kind(strings.ToLower(strings.TrimSpace(string(s.Kind))))
	s.ListenHost = strings.TrimSpace(s.ListenHost)
	s.DestHost = strings.TrimSpace(s.DestHost)
	if s.ListenHost == "" {
		s.ListenHost = "127.0.0.1"
	}
	if net.ParseIP(s.ListenHost) == nil {
		return Spec{}, fmt.Errorf("%w: listenHost must be an IPv4 or IPv6 literal", ErrInvalidSpec)
	}
	if s.ListenPort < 1 || s.ListenPort > 65535 {
		return Spec{}, fmt.Errorf("%w: listenPort must be between 1 and 65535", ErrInvalidSpec)
	}
	switch s.Kind {
	case KindLocal, KindRemote:
		if err := validateDestHost(s.DestHost); err != nil {
			return Spec{}, err
		}
		if s.DestPort < 1 || s.DestPort > 65535 {
			return Spec{}, fmt.Errorf("%w: destPort must be between 1 and 65535", ErrInvalidSpec)
		}
	case KindDynamic:
		if s.DestHost != "" || s.DestPort != 0 {
			return Spec{}, fmt.Errorf("%w: dynamic forwarding must not specify destHost/destPort", ErrInvalidSpec)
		}
	default:
		return Spec{}, fmt.Errorf("%w: unsupported kind %q", ErrInvalidSpec, s.Kind)
	}
	return s, nil
}

func (s Spec) flagAndValue() (flag, value string) {
	listen := net.JoinHostPort(s.ListenHost, strconv.Itoa(s.ListenPort))
	switch s.Kind {
	case KindLocal:
		return "-L", listen + ":" + net.JoinHostPort(s.DestHost, strconv.Itoa(s.DestPort))
	case KindRemote:
		return "-R", listen + ":" + net.JoinHostPort(s.DestHost, strconv.Itoa(s.DestPort))
	default:
		return "-D", listen
	}
}

func validateDestHost(host string) error {
	if host == "" {
		return fmt.Errorf("%w: destHost is required", ErrInvalidSpec)
	}
	if len(host) > maxDestHostBytes {
		return fmt.Errorf("%w: destHost exceeds %d bytes", ErrInvalidSpec, maxDestHostBytes)
	}
	if !utf8.ValidString(host) {
		return fmt.Errorf("%w: destHost is not valid UTF-8", ErrInvalidSpec)
	}
	if host[0] == '-' {
		return fmt.Errorf("%w: destHost must not start with '-'", ErrInvalidSpec)
	}
	if net.ParseIP(host) != nil {
		return nil
	}
	for _, r := range host {
		if r > unicode.MaxASCII {
			return fmt.Errorf("%w: destHost must be an ASCII hostname or IP literal", ErrInvalidSpec)
		}
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '.' || r == '-' || r == '_' {
			continue
		}
		return fmt.Errorf("%w: destHost contains forbidden characters", ErrInvalidSpec)
	}
	if strings.Contains(host, "..") {
		return fmt.Errorf("%w: invalid destHost", ErrInvalidSpec)
	}
	return nil
}

type syncBuffer struct {
	mu    sync.Mutex
	buf   bytes.Buffer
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
