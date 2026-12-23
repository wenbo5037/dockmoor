// Package session 管理内核会话的生命周期与状态机。
//
// 当前包含本地 PTY shell 会话（KindLocal）、系统 ssh 子进程会话（KindSSH）、
// 串口会话（KindSerial）、Telnet 会话（KindTelnet）、RDP 会话（KindRDP）与 VNC 会话（KindVNC）。
// 会话输出不直接写 socket，而是交给 Sink（由 rpc 的二进制帧流连接实现），
// 这样会话层不需要感知传输细节。
package session

import (
	"context"
	"errors"
	"fmt"
	"os"
	"sort"
	"strings"
	"sync"
	"time"

	"dockmoor/core/internal/pty"
	"dockmoor/core/internal/rdp"
	"dockmoor/core/internal/serial"
	"dockmoor/core/internal/ssh"
	"dockmoor/core/internal/telnet"
	"dockmoor/core/internal/vnc"
)

const (
	// 默认终端尺寸。
	DefaultCols uint16 = 80
	DefaultRows uint16 = 24
	// 允许的终端尺寸上限，防止畸形尺寸打爆内核/终端模拟器。
	MaxCols uint16 = 1000
	MaxRows uint16 = 1000

	// readBufferSize 是单次读取 PTY 的最大字节数（32 KiB）。
	readBufferSize = 32 * 1024
	// outputQueueCap 是有界输出队列容量（块数）：队列满时读取循环阻塞，
	// 形成从 socket 写端到 PTY 的端到端背压。单会话最多缓冲约 2 MiB。
	outputQueueCap = 64
	// maxCoalesceBytes 是发送前合并输出的目标大小。
	maxCoalesceBytes = 32 * 1024
	// coalesceDelay 是合并输出的最大等待时间，兼顾吞吐与回显延迟。
	coalesceDelay = 8 * time.Millisecond

	// DefaultHostKeyTimeout 是等待 UI 确认主机密钥的默认上限。
	DefaultHostKeyTimeout = 2 * time.Minute

	// hostKeyJobTTL 是异步主机密钥预检任务结果在内存中的保留时长。
	hostKeyJobTTL = 5 * time.Minute
	// maxHostKeyJobs 是内存中保留的预检任务上限，防止异常调用无限堆积。
	maxHostKeyJobs = 64
)

// Kind 是会话类型。
type Kind string

// KindLocal 是本机 PTY shell 会话。
const KindLocal Kind = "local"

// KindSSH 是系统 ssh 子进程远程终端会话。
const KindSSH Kind = "ssh"

// KindSerial 是串口会话（复用终端流二进制帧读写串口）。
const KindSerial Kind = "serial"

// KindTelnet 是明文 Telnet 会话（仅显式启用后可创建；输出/输入复用终端流帧）。
const KindTelnet Kind = "telnet"

// KindRDP 是 RDP 会话（独立 helper 进程，画面/输入走专用二进制流帧）。
const KindRDP Kind = "rdp"

// KindVNC 是 VNC 会话（固定经 SSH 本地端口转发，独立 helper，画面/输入走专用二进制流帧）。
const KindVNC Kind = "vnc"

// State 是会话生命周期状态。
type State string

const (
	// StateConnecting 表示 SSH 会话已登记，正在校验主机密钥/等待确认/启动 ssh。
	StateConnecting State = "connecting"
	// StateRunning 表示子进程已启动并绑定 PTY。
	StateRunning State = "running"
	// StateExited 表示子进程已退出或会话被主动关闭。
	StateExited State = "exited"
	// StateFailed 表示 SSH 会话建立失败（密钥变更、用户拒绝、确认超时、启动失败等）。
	StateFailed State = "failed"
)

// Sink 接收会话输出，由 rpc 的二进制帧流连接实现。
// 实现必须并发安全，且应是可比较的指针类型（Detach 用它做身份比较）。
// Sink 方法同步返回：返回错误表示连接不可用，会话会解除绑定。
type Sink interface {
	SendData(p []byte) error
	SendExit(code int) error
	SendError(message string) error
}

// Info 是会话的只读描述。
// State 为 connecting 时 PID 为 0；失败时 Error 为脱敏后的原因。
type Info struct {
	ID     string `json:"sessionId"`
	Kind   Kind   `json:"kind"`
	State  State  `json:"state"`
	PID    int    `json:"pid"`
	Cols   uint16 `json:"cols"`
	Rows   uint16 `json:"rows"`
	Error  string `json:"error,omitempty"`
	Width  int    `json:"width,omitempty"`
	Height int    `json:"height,omitempty"`
}

// PendingRDPCertificate 是等待 UI 确认的 RDP 服务器证书请求（含所属会话）。
type PendingRDPCertificate struct {
	SessionID string `json:"sessionId"`
	rdp.PendingCertificate
}

// PendingHostKey 是等待 UI 确认的主机密钥指纹请求。
// Operation 标识触发本次确认的功能（ssh / vnc / sftp / forward）；
// SessionID 用于会话级过滤，JobID 用于非会话预检任务匹配。
type PendingHostKey struct {
	RequestID   string `json:"requestId"`
	SessionID   string `json:"sessionId"`
	Target      string `json:"target"`
	Host        string `json:"host"`
	KeyType     string `json:"keyType"`
	Fingerprint string `json:"fingerprint"`
	Prompt      string `json:"prompt"`
	Operation   string `json:"operation,omitempty"`
	JobID       string `json:"jobId,omitempty"`
}

// HostKeyCheckInfo 是异步主机密钥预检任务的状态快照。
// State 取值：checking / verified / rejected / changed / failed。
type HostKeyCheckInfo struct {
	JobID string `json:"jobId"`
	State string `json:"state"`
	Error string `json:"error,omitempty"`
}

const (
	HostKeyStateChecking = "checking"
	HostKeyStateVerified = "verified"
	HostKeyStateRejected = "rejected"
	HostKeyStateChanged  = "changed"
	HostKeyStateFailed   = "failed"
)

// ErrHostKeyCheckNotFound 表示指定 ID 的异步主机密钥预检任务不存在或已过期。
var ErrHostKeyCheckNotFound = errors.New("session: host key check not found")

// ErrInvalidHostKeyOperation 表示异步主机密钥预检的 operation 标识不合法。
var ErrInvalidHostKeyOperation = errors.New("session: invalid host key operation")

type hostKeyOwner struct {
	sessionID string
	operation string
	jobID     string
}

type hostKeyWaiter struct {
	PendingHostKey
	seq      uint64
	decision chan bool
}

type hostKeyJob struct {
	info    HostKeyCheckInfo
	cancel  context.CancelFunc
	created time.Time
	seq     uint64
}

// 会话层错误。
var (
	ErrNotFound               = errors.New("session: not found")
	ErrInvalidSize            = errors.New("session: invalid terminal size")
	ErrUnsupportedKind        = errors.New("session: unsupported kind")
	ErrSSHUnavailable         = errors.New("session: ssh is not available")
	ErrSerialUnavailable      = errors.New("session: serial is not available")
	ErrTelnetUnavailable      = errors.New("session: telnet is not available")
	ErrRDPUnavailable         = errors.New("session: rdp is not available")
	ErrVNCUnavailable         = errors.New("session: vnc is not available")
	ErrNotRunning             = errors.New("session: not running")
	ErrHostKeyRequestNotFound = errors.New("session: host key request not found")
	ErrHostKeyTimeout         = errors.New("session: host key confirmation timed out")
)

// Session 是一个终端会话；SSH 会话先处于 connecting，再转为 running 或 failed。
type Session struct {
	id   string
	kind Kind

	// rdpSess 非空时表示这是一个 RDP 会话，其生命周期/画面/输入由 internal/rdp.Session 管理。
	rdpSess *rdp.Session
	// vncSess 非空时表示这是一个 VNC 会话，其生命周期/SSH 隧道/画面/输入由 internal/vnc.Session 管理。
	vncSess *vnc.Session

	lifeMu    sync.Mutex
	term      pty.PTY
	state     State
	failure   string
	exitCode  int
	cols      uint16
	rows      uint16
	cancel    context.CancelFunc
	termCh    chan struct{}
	termOnce  sync.Once
	exitCh    chan struct{} // 子进程退出或会话失败/关闭后关闭
	pumpDone  chan struct{} // 输出泵完成 Error/Exit 发送后关闭
	done      chan struct{} // 主动关闭时关闭
	closeOnce sync.Once

	outCh chan []byte

	// onFinish 在子进程退出并关闭 PTY 后、exitCh 关闭前调用（例如释放
	// ControlMaster 租约并清理 mux socket）。仅在启动 SSH 会话时设置一次。
	onFinish func()

	sinkMu sync.Mutex
	sink   Sink
}

// newLocal 启动一个本地登录 shell 会话。
func newLocal(id, shellPath string, cols, rows uint16) (*Session, error) {
	home, _ := os.UserHomeDir()
	term, err := pty.Start(pty.Options{
		Path: shellPath,
		Args: []string{"-l"},
		Env:  localEnv(shellPath),
		Dir:  home,
		Size: pty.Size{Cols: cols, Rows: rows},
	})
	if err != nil {
		return nil, fmt.Errorf("session: start local shell: %w", err)
	}
	return newPTYSession(id, KindLocal, term, cols, rows), nil
}

func newSessionBase(id string, kind Kind, cols, rows uint16, state State, cancel context.CancelFunc) *Session {
	return &Session{
		id:       id,
		kind:     kind,
		state:    state,
		cols:     cols,
		rows:     rows,
		cancel:   cancel,
		termCh:   make(chan struct{}),
		exitCh:   make(chan struct{}),
		pumpDone: make(chan struct{}),
		done:     make(chan struct{}),
		outCh:    make(chan []byte, outputQueueCap),
	}
}

// newPTYSession 为一个已启动的 PTY 子进程创建会话并启动输出泵/等待循环。
func newPTYSession(id string, kind Kind, term pty.PTY, cols, rows uint16) *Session {
	s := newSessionBase(id, kind, cols, rows, StateRunning, nil)
	s.term = term
	s.termOnce.Do(func() { close(s.termCh) })
	go s.readLoop(term)
	go s.pumpLoop()
	go s.waitLoop(term)
	return s
}

// newPendingSSHSession 创建等待主机密钥确认/启动 ssh 的 connecting 会话。
func newPendingSSHSession(id string, cols, rows uint16, cancel context.CancelFunc) *Session {
	return newPendingSession(id, KindSSH, cols, rows, cancel)
}

// newPendingTelnetSession 创建正在建立 TCP 连接的 Telnet connecting 会话。
func newPendingTelnetSession(id string, cols, rows uint16, cancel context.CancelFunc) *Session {
	return newPendingSession(id, KindTelnet, cols, rows, cancel)
}

func newPendingSession(id string, kind Kind, cols, rows uint16, cancel context.CancelFunc) *Session {
	s := newSessionBase(id, kind, cols, rows, StateConnecting, cancel)
	go s.pumpLoop()
	return s
}

// localEnv 继承当前环境变量，并覆盖 TERM/COLORTERM/SHELL。
func localEnv(shellPath string) []string {
	current := os.Environ()
	env := make([]string, 0, len(current)+3)
	for _, kv := range current {
		name, _, _ := strings.Cut(kv, "=")
		switch name {
		case "TERM", "COLORTERM", "SHELL":
			continue
		}
		env = append(env, kv)
	}
	env = append(env,
		"TERM=xterm-256color",
		"COLORTERM=truecolor",
		"SHELL="+shellPath,
	)
	return env
}

// waitLoop 等待子进程退出并释放 PTY 主端（子进程退出后从端关闭，读取循环随之结束）。
func (s *Session) waitLoop(term pty.PTY) {
	code, _ := term.Wait()
	// 串口等非进程 PTY 可通过 FailureReason 提供断开/I/O 失败原因：
	// 此时会话标记为 failed 并由输出泵在 Exit 之前发送 Error 帧。
	failure := ""
	if reporter, ok := term.(interface{ FailureReason() string }); ok {
		failure = reporter.FailureReason()
	}
	s.lifeMu.Lock()
	s.exitCode = code
	if failure != "" {
		s.failure = failure
		if s.state == StateRunning {
			s.state = StateFailed
		}
	} else if s.state == StateRunning {
		s.state = StateExited
	}
	onFinish := s.onFinish
	s.lifeMu.Unlock()
	_ = term.Close()
	// 在关闭 exitCh 之前完成清理（如 ControlMaster socket），使退出帧
	// 发出时资源已经释放，不留下“进程已退出但 socket 仍在”的窗口。
	if onFinish != nil {
		onFinish()
	}
	close(s.exitCh)
}

func (s *Session) setOnFinish(fn func()) {
	s.lifeMu.Lock()
	s.onFinish = fn
	s.lifeMu.Unlock()
}

// readLoop 持续读取 PTY 输出并写入有界队列；队列满时阻塞形成背压。
func (s *Session) readLoop(term pty.PTY) {
	defer close(s.outCh)
	buf := make([]byte, readBufferSize)
	for {
		n, err := term.Read(buf)
		if n > 0 {
			chunk := make([]byte, n)
			copy(chunk, buf[:n])
			select {
			case s.outCh <- chunk:
			case <-s.done:
				return
			}
		}
		if err != nil {
			return
		}
	}
}

// pumpLoop 把输出队列合并成较大的 Data 块发给 Sink，并在结束/失败/退出后发送 Error+Exit 帧。
func (s *Session) pumpLoop() {
	var buf []byte
	var timer *time.Timer
	var timerC <-chan time.Time

	stopTimer := func() {
		if timer != nil {
			if !timer.Stop() {
				select {
				case <-timer.C:
				default:
				}
			}
			timer = nil
			timerC = nil
		}
	}
	flush := func() {
		if len(buf) == 0 {
			return
		}
		s.sendData(buf)
		buf = buf[:0]
	}
	// complete 在持有 sinkMu 时向当前 sink 发送 Error/Exit 并关闭 pumpDone，
	// 与 Attach 的“设置 sink / 检查 pumpDone”互斥，避免晚挂载丢失终止帧。
	complete := func() {
		<-s.exitCh
		s.lifeMu.Lock()
		code := s.exitCode
		failure := s.failure
		s.lifeMu.Unlock()
		s.sinkMu.Lock()
		if sink := s.sink; sink != nil {
			if failure != "" {
				_ = sink.SendError(failure)
			}
			_ = sink.SendExit(code)
		}
		close(s.pumpDone)
		s.sinkMu.Unlock()
	}

	for {
		select {
		case chunk, ok := <-s.outCh:
			if !ok {
				flush()
				stopTimer()
				complete()
				return
			}
			buf = append(buf, chunk...)
			if len(buf) >= maxCoalesceBytes {
				flush()
				stopTimer()
			} else if timer == nil {
				timer = time.NewTimer(coalesceDelay)
				timerC = timer.C
			}
		case <-timerC:
			flush()
			timer = nil
			timerC = nil
		case <-s.done:
			flush()
			stopTimer()
			complete()
			return
		}
	}
}

func (s *Session) currentSink() Sink {
	s.sinkMu.Lock()
	defer s.sinkMu.Unlock()
	return s.sink
}

func (s *Session) detachSink(sink Sink) {
	s.sinkMu.Lock()
	if s.sink == sink {
		s.sink = nil
	}
	s.sinkMu.Unlock()
}

func (s *Session) sendData(p []byte) {
	sink := s.currentSink()
	if sink == nil {
		return
	}
	if err := sink.SendData(p); err != nil {
		s.detachSink(sink)
	}
}

// ID 返回会话 ID。
func (s *Session) ID() string { return s.id }

// Kind 返回会话类型。
func (s *Session) Kind() Kind { return s.kind }

// RDP 返回会话的 RDP 运行时；非 RDP 会话返回 nil。
func (s *Session) RDP() *rdp.Session {
	return s.rdpSess
}

// VNC 返回会话的 VNC 运行时；非 VNC 会话返回 nil。
func (s *Session) VNC() *vnc.Session {
	return s.vncSess
}

// Info 返回会话当前描述（包含状态、最新尺寸与失败原因）。
func (s *Session) Info() Info {
	if s.kind == KindRDP {
		base := Info{ID: s.id, Kind: s.kind, State: StateConnecting}
		if s.rdpSess == nil {
			return base
		}
		ri := s.rdpSess.Info()
		base.State = State(ri.State)
		base.PID = ri.PID
		base.Width = ri.Width
		base.Height = ri.Height
		base.Error = ri.Error
		return base
	}
	if s.kind == KindVNC {
		base := Info{ID: s.id, Kind: s.kind, State: StateConnecting}
		if s.vncSess == nil {
			return base
		}
		vi := s.vncSess.Info()
		base.State = State(vi.State)
		base.PID = vi.PID
		base.Width = vi.Width
		base.Height = vi.Height
		base.Error = vi.Error
		return base
	}
	s.lifeMu.Lock()
	defer s.lifeMu.Unlock()
	info := Info{
		ID:    s.id,
		Kind:  s.kind,
		State: s.state,
		Cols:  s.cols,
		Rows:  s.rows,
		Error: s.failure,
	}
	if s.term != nil {
		info.PID = s.term.Pid()
	}
	return info
}

// Size 返回会话当前记录的终端尺寸（供 SSH 启动时读取）。
func (s *Session) Size() (cols, rows uint16) {
	s.lifeMu.Lock()
	defer s.lifeMu.Unlock()
	return s.cols, s.rows
}

// Attach 绑定输出接收者。若会话已经结束，会立即补发 Error（如有）与 Exit 帧。
// 重复 Attach 会替换旧的 Sink（同一会话同一时间只保留一个活跃流）。
func (s *Session) Attach(sink Sink) {
	if sink == nil {
		return
	}
	var lateFailure string
	var lateCode int
	late := false
	s.sinkMu.Lock()
	s.sink = sink
	select {
	case <-s.pumpDone:
		s.lifeMu.Lock()
		lateFailure = s.failure
		lateCode = s.exitCode
		s.lifeMu.Unlock()
		late = true
	default:
	}
	s.sinkMu.Unlock()
	if late {
		if lateFailure != "" {
			_ = sink.SendError(lateFailure)
		}
		_ = sink.SendExit(lateCode)
	}
}

// Detach 解除 sink 绑定；只有当前绑定的 sink 才会被清除。
func (s *Session) Detach(sink Sink) {
	if sink == nil {
		return
	}
	s.detachSink(sink)
}

// WriteInput 把键盘输入写入 PTY。会话处于 connecting 时等待其变为 running 或失败。
func (s *Session) WriteInput(p []byte) error {
	if len(p) == 0 {
		return nil
	}
	s.lifeMu.Lock()
	term := s.term
	state := s.state
	failure := s.failure
	s.lifeMu.Unlock()
	if term == nil && state == StateConnecting {
		select {
		case <-s.termCh:
		case <-s.done:
			return ErrNotRunning
		}
		s.lifeMu.Lock()
		term = s.term
		state = s.state
		failure = s.failure
		s.lifeMu.Unlock()
	}
	if term == nil {
		if failure != "" {
			return fmt.Errorf("%w: %s", ErrNotRunning, failure)
		}
		return fmt.Errorf("%w: %s", ErrNotRunning, state)
	}
	if _, err := term.Write(p); err != nil {
		return fmt.Errorf("session: write input: %w", err)
	}
	return nil
}

// Resize 调整终端尺寸并通知前台进程组；connecting 阶段仅记录尺寸，启动时使用。
func (s *Session) Resize(cols, rows uint16) error {
	if cols == 0 || rows == 0 || cols > MaxCols || rows > MaxRows {
		return fmt.Errorf("%w: %dx%d", ErrInvalidSize, cols, rows)
	}
	s.lifeMu.Lock()
	defer s.lifeMu.Unlock()
	s.cols = cols
	s.rows = rows
	if s.term == nil {
		return nil
	}
	if err := s.term.Resize(pty.Size{Cols: cols, Rows: rows}); err != nil {
		return fmt.Errorf("session: resize: %w", err)
	}
	return nil
}

// fail 把 connecting 会话转为 failed，记录失败原因并唤醒输出泵发送 Error+Exit。
func (s *Session) fail(err error) {
	msg := "session failed"
	if err != nil {
		msg = err.Error()
	}
	s.lifeMu.Lock()
	if s.state != StateConnecting {
		s.lifeMu.Unlock()
		return
	}
	s.state = StateFailed
	s.failure = msg
	s.exitCode = -1
	s.termOnce.Do(func() { close(s.termCh) })
	close(s.exitCh)
	close(s.outCh)
	s.lifeMu.Unlock()
}

// attachTerm 把启动成功的 SSH PTY 绑定到 connecting 会话并转为 running。
// 若会话已关闭或已失败，立即终止并关闭该 PTY。
func (s *Session) attachTerm(term pty.PTY) bool {
	s.lifeMu.Lock()
	select {
	case <-s.done:
		s.lifeMu.Unlock()
		_ = term.Kill()
		_ = term.Close()
		return false
	default:
	}
	if s.state != StateConnecting {
		s.lifeMu.Unlock()
		_ = term.Kill()
		_ = term.Close()
		return false
	}
	size := pty.Size{Cols: s.cols, Rows: s.rows}
	s.term = term
	s.state = StateRunning
	s.termOnce.Do(func() { close(s.termCh) })
	s.lifeMu.Unlock()
	_ = term.Resize(size)
	go s.readLoop(term)
	go s.waitLoop(term)
	return true
}

// Close 结束会话进程/取消 connecting 中的 SSH 建立流程并解除输出泵。可重复调用。
func (s *Session) Close() error {
	if s.kind == KindRDP || s.kind == KindVNC {
		s.closeOnce.Do(func() {
			close(s.done)
			if s.kind == KindRDP && s.rdpSess != nil {
				_ = s.rdpSess.Close()
			}
			if s.kind == KindVNC && s.vncSess != nil {
				_ = s.vncSess.Close()
			}
		})
		return nil
	}
	s.closeOnce.Do(func() {
		var term pty.PTY
		s.lifeMu.Lock()
		close(s.done)
		if s.cancel != nil {
			s.cancel()
		}
		term = s.term
		if term == nil && s.state == StateConnecting {
			s.state = StateExited
			s.exitCode = -1
			s.termOnce.Do(func() { close(s.termCh) })
			close(s.exitCh)
			close(s.outCh)
		}
		s.lifeMu.Unlock()
		if term != nil {
			_ = term.Kill()
		}
	})
	return nil
}

// SerialOpener 打开串口并返回可供会话层读写的 PTY 适配流。
// 由 internal/serial.Manager 实现；测试可注入假实现。
type SerialOpener interface {
	Open(cfg serial.Config) (pty.PTY, error)
}

// TelnetOpener 建立 Telnet 连接并返回可供会话层读写的 PTY 适配流。
// 由 internal/telnet.Manager 实现；测试可注入假实现。
type TelnetOpener interface {
	Open(ctx context.Context, cfg telnet.Config, size pty.Size) (pty.PTY, error)
}

// Manager 管理内核中的所有会话。
type Manager struct {
	shellPath   string
	sshResolver *ssh.Resolver
	// control 非空时，SSH 会话通过 ControlMaster 复用同一目标的连接；
	// 为空时（如 Windows 降级或单元测试）每个会话使用独立普通连接。
	control *ssh.ControlManager
	// serialOpener 非空时支持 CreateSerial；在 Serve 前通过 SetSerialOpener 注入。
	serialOpener SerialOpener
	// telnetOpener 非空时支持 CreateTelnet；在 Serve 前通过 SetTelnetOpener 注入。
	// 是否允许创建由 RPC 层显式启用开关（默认关闭）控制。
	telnetOpener TelnetOpener
	// rdpHelperPath 非空时支持 CreateRDP；在 Serve 前通过 SetRDPHelper 注入。
	// helper 只在创建 RDP 会话时启动（懒启动）。
	rdpHelperPath string
	// vncHelperPath 与 vncTunnelOpener 同时非空时支持 CreateVNC；在 Serve 前由 daemon 注入。
	// VNC 会话必须经 SSH 隧道，helper 只连接 127.0.0.1 本地转发端口。
	vncHelperPath   string
	vncTunnelOpener vnc.TunnelOpener

	mu       sync.Mutex
	nextID   uint64
	sessions map[string]*Session

	hostKeyMu       sync.Mutex
	hostKeySeq      uint64
	hostKeyJobSeq   uint64
	pendingHostKeys map[string]*hostKeyWaiter
	hostKeyJobs     map[string]*hostKeyJob
	hostKeyTimeout  time.Duration
}

// NewManager 创建会话管理器；shellPath 是本地终端使用的 shell 绝对路径。
func NewManager(shellPath string) *Manager {
	return NewManagerWithSSH(shellPath, nil)
}

// NewManagerWithSSH 创建会话管理器并注入 SSH 解析/启动器。
// sshResolver 为 nil 时 CreateSSH 返回 ErrSSHUnavailable。
func NewManagerWithSSH(shellPath string, sshResolver *ssh.Resolver) *Manager {
	return NewManagerWithSSHAndControl(shellPath, sshResolver, nil)
}

// NewManagerWithSSHAndControl 创建会话管理器并注入 SSH 解析器与
// ControlMaster 管理器。control 为 nil 时退化为每个会话独立普通连接
// （Windows 等不支持 ControlMaster 的平台使用该模式）。
func NewManagerWithSSHAndControl(shellPath string, sshResolver *ssh.Resolver, control *ssh.ControlManager) *Manager {
	return &Manager{
		shellPath:       shellPath,
		sshResolver:     sshResolver,
		control:         control,
		sessions:        make(map[string]*Session),
		pendingHostKeys: make(map[string]*hostKeyWaiter),
		hostKeyJobs:     make(map[string]*hostKeyJob),
	}
}

// CreateLocal 创建一个本地 PTY shell 会话并登记到管理器。
func (m *Manager) CreateLocal(cols, rows uint16) (Info, error) {
	if cols == 0 || rows == 0 || cols > MaxCols || rows > MaxRows {
		return Info{}, fmt.Errorf("%w: %dx%d", ErrInvalidSize, cols, rows)
	}
	if m.shellPath == "" {
		return Info{}, errors.New("session: shell path is not configured")
	}

	m.mu.Lock()
	m.nextID++
	id := fmt.Sprintf("s%d", m.nextID)
	m.mu.Unlock()

	sess, err := newLocal(id, m.shellPath, cols, rows)
	if err != nil {
		return Info{}, err
	}

	m.mu.Lock()
	m.sessions[id] = sess
	m.mu.Unlock()
	return sess.Info(), nil
}

// SetRDPHelper 注入 RDP helper 的绝对路径（启动阶段调用，供 CreateRDP 使用）。
func (m *Manager) SetRDPHelper(helperPath string) {
	m.mu.Lock()
	m.rdpHelperPath = helperPath
	m.mu.Unlock()
}

// CreateRDP 登记一个 RDP 会话并在后台懒启动独立 helper 进程；立即返回 connecting 状态。
// 连接、证书确认与失败原因通过 PendingRDPCertificates/DecideRDPCertificate、session.get 与流错误帧交付。
// secret 只用于启动 helper 的私有管道，不进入 argv/env/文件/日志/RPC。
func (m *Manager) CreateRDP(cfg rdp.ConnectConfig, secret string) (Info, error) {
	return m.CreateRDPWithSize(cfg, secret, 0, 0)
}

// CreateRDPWithSize 以指定分辨率档位（0,0 表示默认 1080p；支持 1920x1080 / 3840x2160）创建 RDP 会话。
func (m *Manager) CreateRDPWithSize(cfg rdp.ConnectConfig, secret string, width, height int) (Info, error) {
	resolution, err := rdp.NormalizeResolution(width, height)
	if err != nil {
		return Info{}, err
	}
	m.mu.Lock()
	helperPath := m.rdpHelperPath
	m.mu.Unlock()
	if helperPath == "" {
		return Info{}, ErrRDPUnavailable
	}
	id := m.nextSessionID()
	rs, err := rdp.NewSession(id, rdp.SessionOptions{
		HelperPath: helperPath,
		Connect:    cfg,
		Password:   []byte(secret),
		Width:      resolution.Width,
		Height:     resolution.Height,
	})
	if err != nil {
		return Info{}, err
	}
	sess := newSessionBase(id, KindRDP, 0, 0, StateConnecting, nil)
	sess.rdpSess = rs
	m.mu.Lock()
	m.sessions[id] = sess
	m.mu.Unlock()
	return sess.Info(), nil
}

// SetVNCHelper 注入 VNC helper 的绝对路径（启动阶段调用，供 CreateVNC 使用）。
func (m *Manager) SetVNCHelper(helperPath string) {
	m.mu.Lock()
	m.vncHelperPath = helperPath
	m.mu.Unlock()
}

// SetVNCTunnelOpener 注入 VNC SSH 隧道建立器（启动阶段调用，供 CreateVNC 使用）。
// 未注入时 CreateVNC 返回 ErrVNCUnavailable，绝不退化为直连远端 VNC 主机。
func (m *Manager) SetVNCTunnelOpener(opener vnc.TunnelOpener) {
	m.mu.Lock()
	m.vncTunnelOpener = opener
	m.mu.Unlock()
}

// CreateVNC 登记一个 VNC 会话并在后台建立 SSH 隧道、懒启动独立 helper 进程；立即返回 connecting 状态。
// sshReq 描述隧道所在的 SSH 主机；remoteHost/remotePort 是 SSH 主机侧可达的 VNC 目标。
// secret 只用于启动 helper 的私有管道，不进入 argv/env/文件/日志/RPC；无 SSH 隧道密码。
func (m *Manager) CreateVNC(sshReq ssh.ResolveRequest, remoteHost string, remotePort int, secret string, width, height int) (Info, error) {
	return m.CreateVNCWithSecrets(sshReq, remoteHost, remotePort, secret, "", width, height)
}

// CreateVNCWithSecrets 与 CreateVNC 相同，但可分别传入 VNC 密码与 SSH 隧道密码：
// vncSecret 只交给 VNC helper，tunnelSecret 只交给 SSH 隧道（用途隔离）。
func (m *Manager) CreateVNCWithSecrets(sshReq ssh.ResolveRequest, remoteHost string, remotePort int, vncSecret, tunnelSecret string, width, height int) (Info, error) {
	m.mu.Lock()
	helperPath := m.vncHelperPath
	opener := m.vncTunnelOpener
	m.mu.Unlock()
	if helperPath == "" || opener == nil {
		return Info{}, ErrVNCUnavailable
	}
	id := m.nextSessionID()
	vs, err := vnc.NewSession(id, vnc.SessionOptions{
		HelperPath:      helperPath,
		SSHRequest:      sshReq,
		RemoteHost:      remoteHost,
		RemotePort:      remotePort,
		Password:        []byte(vncSecret),
		TunnelSecret:    tunnelSecret,
		Width:           width,
		Height:          height,
		TunnelOpener:    opener,
		HostKeyPrompter: m.prompterFor(hostKeyOwner{sessionID: id, operation: "vnc"}),
	})
	if err != nil {
		return Info{}, err
	}
	sess := newSessionBase(id, KindVNC, 0, 0, StateConnecting, nil)
	sess.vncSess = vs
	m.mu.Lock()
	m.sessions[id] = sess
	m.mu.Unlock()
	return sess.Info(), nil
}

// PendingRDPCertificates 返回所有等待 UI 确认的 RDP 服务器证书请求（按会话 ID 排序）。
func (m *Manager) PendingRDPCertificates() []PendingRDPCertificate {
	m.mu.Lock()
	sessions := make([]*Session, 0)
	for _, sess := range m.sessions {
		if sess.kind == KindRDP && sess.rdpSess != nil {
			sessions = append(sessions, sess)
		}
	}
	m.mu.Unlock()
	sort.Slice(sessions, func(i, j int) bool { return sessions[i].id < sessions[j].id })
	result := make([]PendingRDPCertificate, 0)
	for _, sess := range sessions {
		if pending, ok := sess.rdpSess.PendingCertificate(); ok {
			result = append(result, PendingRDPCertificate{SessionID: sess.id, PendingCertificate: pending})
		}
	}
	return result
}

// DecideRDPCertificate 提交 UI 对某个 RDP 会话证书请求的决定。
func (m *Manager) DecideRDPCertificate(sessionID string, requestID uint64, accept bool) error {
	sess, ok := m.Get(sessionID)
	if !ok {
		return ErrNotFound
	}
	if sess.rdpSess == nil {
		return ErrUnsupportedKind
	}
	return sess.rdpSess.DecideCertificate(requestID, accept)
}

// SetRDPFocused 更新某个 RDP 会话的前台聚焦状态（后台降帧由 rdp.Session 执行）。
func (m *Manager) SetRDPFocused(sessionID string, focused bool) error {
	sess, ok := m.Get(sessionID)
	if !ok {
		return ErrNotFound
	}
	if sess.rdpSess == nil {
		return ErrUnsupportedKind
	}
	sess.rdpSess.SetFocused(focused)
	return nil
}

func (m *Manager) nextSessionID() string {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.nextID++
	return fmt.Sprintf("s%d", m.nextID)
}

// SetSerialOpener 注入串口打开器（启动阶段调用，供 CreateSerial 使用）。
func (m *Manager) SetSerialOpener(opener SerialOpener) {
	m.mu.Lock()
	m.serialOpener = opener
	m.mu.Unlock()
}

// CreateSerial 打开串口并登记为 running 会话；串口输出/输入通过现有二进制终端流读写。
func (m *Manager) CreateSerial(cfg serial.Config, cols, rows uint16) (Info, error) {
	if cols == 0 || rows == 0 || cols > MaxCols || rows > MaxRows {
		return Info{}, fmt.Errorf("%w: %dx%d", ErrInvalidSize, cols, rows)
	}
	m.mu.Lock()
	opener := m.serialOpener
	m.mu.Unlock()
	if opener == nil {
		return Info{}, ErrSerialUnavailable
	}
	normalized, err := serial.NormalizeConfig(cfg)
	if err != nil {
		return Info{}, err
	}
	term, err := opener.Open(normalized)
	if err != nil {
		return Info{}, err
	}
	m.mu.Lock()
	m.nextID++
	id := fmt.Sprintf("s%d", m.nextID)
	sess := newPTYSession(id, KindSerial, term, cols, rows)
	m.sessions[id] = sess
	m.mu.Unlock()
	return sess.Info(), nil
}

// SetTelnetOpener 注入 Telnet 连接器（启动阶段调用，供 CreateTelnet 使用）。
func (m *Manager) SetTelnetOpener(opener TelnetOpener) {
	m.mu.Lock()
	m.telnetOpener = opener
	m.mu.Unlock()
}

// CreateTelnet 登记一个 Telnet 会话并立即返回 connecting 状态。
// 配置与尺寸同步校验；TCP 连接与选项协商在后台进行，成功后转为 running，
// 失败转为 failed（原因经 session.get 与流 Error/Exit(-1) 交付）。
func (m *Manager) CreateTelnet(cfg telnet.Config, cols, rows uint16) (Info, error) {
	if cols == 0 || rows == 0 || cols > MaxCols || rows > MaxRows {
		return Info{}, fmt.Errorf("%w: %dx%d", ErrInvalidSize, cols, rows)
	}
	normalized, err := telnet.NormalizeConfig(cfg)
	if err != nil {
		return Info{}, err
	}
	m.mu.Lock()
	opener := m.telnetOpener
	m.mu.Unlock()
	if opener == nil {
		return Info{}, ErrTelnetUnavailable
	}

	m.mu.Lock()
	m.nextID++
	id := fmt.Sprintf("s%d", m.nextID)
	m.mu.Unlock()

	ctx, cancel := context.WithCancel(context.Background())
	sess := newPendingTelnetSession(id, cols, rows, cancel)

	m.mu.Lock()
	m.sessions[id] = sess
	m.mu.Unlock()

	go func() {
		term, err := opener.Open(ctx, normalized, pty.Size{Cols: cols, Rows: rows})
		if err != nil {
			sess.fail(err)
			return
		}
		_ = sess.attachTerm(term)
	}()
	return sess.Info(), nil
}

// CreateSSH 登记一个系统 ssh 会话并立即返回 connecting 状态。
// 主机密钥校验、首次连接确认（若需要）与实际 ssh 启动在后台进行；
// 失败原因通过 PendingHostKeys/DecideHostKey、session.get 与流 Error 帧交付。
// secret 非空时通过继承 FD + askpass 辅助程序传递，绝不进入 argv/env/日志。
func (m *Manager) CreateSSH(req ssh.ResolveRequest, secret string, cols, rows uint16) (Info, error) {
	if cols == 0 || rows == 0 || cols > MaxCols || rows > MaxRows {
		return Info{}, fmt.Errorf("%w: %dx%d", ErrInvalidSize, cols, rows)
	}
	if m.sshResolver == nil {
		return Info{}, ErrSSHUnavailable
	}
	// 同步校验请求/密码/askpass 可用性，让参数错误直接通过 RPC 返回。
	if err := m.sshResolver.ValidateSession(req, secret); err != nil {
		return Info{}, err
	}

	m.mu.Lock()
	m.nextID++
	id := fmt.Sprintf("s%d", m.nextID)
	m.mu.Unlock()

	ctx, cancel := context.WithCancel(context.Background())
	sess := newPendingSSHSession(id, cols, rows, cancel)

	m.mu.Lock()
	m.sessions[id] = sess
	m.mu.Unlock()

	go m.setupSSH(ctx, sess, req, secret)
	return sess.Info(), nil
}

// setupSSH 在后台完成主机密钥校验、确认等待与实际 ssh 会话启动。
//
// 接入 ControlMaster 时：
//   - 第一条会话成为主连接（ssh -M -S <socket>），先经过 C4 主机密钥校验，
//     校验失败/取消时立即释放槽位并唤醒等待者；
//   - 后续会话等待主连接 socket 就绪后作为从连接启动（ssh -S <socket>
//     -o ControlMaster=no），复用已校验的主连接，不再重复探测主机密钥；
//   - 主会话退出后通过 onFinish 释放租约并删除 mux socket。
func (m *Manager) setupSSH(ctx context.Context, sess *Session, req ssh.ResolveRequest, secret string) {
	prompter := m.prompterFor(hostKeyOwner{sessionID: sess.ID(), operation: "ssh"})

	if m.control == nil {
		if err := m.sshResolver.VerifyHostKey(ctx, req, prompter); err != nil {
			sess.fail(err)
			return
		}
		cols, rows := sess.Size()
		term, err := m.sshResolver.StartSession(req, secret, pty.Size{Cols: cols, Rows: rows})
		if err != nil {
			sess.fail(err)
			return
		}
		_ = sess.attachTerm(term)
		return
	}

	lease, err := m.control.Acquire(ctx, req)
	if err != nil {
		sess.fail(err)
		return
	}
	if lease.IsMaster() {
		if err := m.sshResolver.VerifyHostKey(ctx, req, prompter); err != nil {
			lease.Fail(err)
			sess.fail(err)
			return
		}
	}
	cols, rows := sess.Size()
	term, err := m.sshResolver.StartSessionWithOptions(req, secret, pty.Size{Cols: cols, Rows: rows}, lease.SessionOptions())
	if err != nil {
		lease.Fail(err)
		sess.fail(err)
		return
	}
	sess.setOnFinish(lease.Release)
	if !sess.attachTerm(term) {
		lease.Release()
		return
	}
	lease.Started()
}

// prompterFor 构造绑定到某个会话/异步预检任务的主机密钥确认回调。
func (m *Manager) prompterFor(owner hostKeyOwner) ssh.HostKeyPrompter {
	return ssh.HostKeyPrompterFunc(func(promptCtx context.Context, prompt ssh.HostKeyPrompt) (bool, error) {
		return m.promptHostKey(promptCtx, owner, prompt)
	})
}

func (m *Manager) effectiveHostKeyTimeout() time.Duration {
	if m.hostKeyTimeout > 0 {
		return m.hostKeyTimeout
	}
	return DefaultHostKeyTimeout
}

// BeginHostKeyCheck 启动一个异步主机密钥预检任务并立即返回任务 ID。
// 首次连接提示会进入 PendingHostKeys，由 UI 通过 DecideHostKey 决定；
// 已存在于 known_hosts 的目标在后台探测完成后状态变为 verified。
func (m *Manager) BeginHostKeyCheck(req ssh.ResolveRequest, operation string) (HostKeyCheckInfo, error) {
	if m == nil || m.sshResolver == nil {
		return HostKeyCheckInfo{}, ErrSSHUnavailable
	}
	if operation == "" || len(operation) > 32 || strings.ContainsAny(operation, " \t\r\n") {
		return HostKeyCheckInfo{}, ErrInvalidHostKeyOperation
	}
	if _, _, err := m.sshResolver.ConfigForRequest(req); err != nil {
		return HostKeyCheckInfo{}, err
	}

	m.hostKeyMu.Lock()
	m.pruneHostKeyJobsLocked(time.Now())
	m.hostKeyJobSeq++
	jobID := fmt.Sprintf("hkj%d", m.hostKeyJobSeq)
	ctx, cancel := context.WithTimeout(context.Background(), m.effectiveHostKeyTimeout())
	job := &hostKeyJob{
		info:    HostKeyCheckInfo{JobID: jobID, State: HostKeyStateChecking},
		cancel:  cancel,
		created: time.Now(),
		seq:     m.hostKeyJobSeq,
	}
	if m.hostKeyJobs == nil {
		m.hostKeyJobs = make(map[string]*hostKeyJob)
	}
	m.hostKeyJobs[jobID] = job
	info := job.info
	m.hostKeyMu.Unlock()

	go func() {
		err := m.sshResolver.VerifyHostKey(ctx, req, m.prompterFor(hostKeyOwner{operation: operation, jobID: jobID}))
		state := HostKeyStateVerified
		message := ""
		if err != nil {
			switch {
			case errors.Is(err, ssh.ErrHostKeyRejected):
				state = HostKeyStateRejected
			case errors.Is(err, ssh.ErrHostKeyChanged):
				state = HostKeyStateChanged
			default:
				state = HostKeyStateFailed
			}
			message = err.Error()
		}
		m.hostKeyMu.Lock()
		if current, ok := m.hostKeyJobs[jobID]; ok && current == job {
			current.info.State = state
			current.info.Error = message
		}
		m.hostKeyMu.Unlock()
		cancel()
	}()
	return info, nil
}

// HostKeyCheckStatus 返回异步主机密钥预检任务的当前状态。
func (m *Manager) HostKeyCheckStatus(jobID string) (HostKeyCheckInfo, error) {
	if m == nil {
		return HostKeyCheckInfo{}, ErrHostKeyCheckNotFound
	}
	m.hostKeyMu.Lock()
	defer m.hostKeyMu.Unlock()
	m.pruneHostKeyJobsLocked(time.Now())
	job, ok := m.hostKeyJobs[jobID]
	if !ok {
		return HostKeyCheckInfo{}, ErrHostKeyCheckNotFound
	}
	return job.info, nil
}

func (m *Manager) pruneHostKeyJobsLocked(now time.Time) {
	for id, job := range m.hostKeyJobs {
		if job == nil || now.Sub(job.created) > hostKeyJobTTL {
			if job != nil && job.cancel != nil && job.info.State == HostKeyStateChecking {
				job.cancel()
			}
			delete(m.hostKeyJobs, id)
		}
	}
	for len(m.hostKeyJobs) > maxHostKeyJobs {
		var oldestID string
		var oldestSeq uint64
		for id, job := range m.hostKeyJobs {
			if oldestID == "" || job.seq < oldestSeq {
				oldestID, oldestSeq = id, job.seq
			}
		}
		if oldestID == "" {
			break
		}
		if job := m.hostKeyJobs[oldestID]; job != nil && job.cancel != nil && job.info.State == HostKeyStateChecking {
			job.cancel()
		}
		delete(m.hostKeyJobs, oldestID)
	}
}

// promptHostKey 登记一个待 UI 确认的主机密钥请求并等待决定、取消或超时。
func (m *Manager) promptHostKey(ctx context.Context, owner hostKeyOwner, prompt ssh.HostKeyPrompt) (bool, error) {
	m.hostKeyMu.Lock()
	m.hostKeySeq++
	requestID := fmt.Sprintf("hk%d", m.hostKeySeq)
	waiter := &hostKeyWaiter{
		PendingHostKey: PendingHostKey{
			RequestID:   requestID,
			SessionID:   owner.sessionID,
			Target:      prompt.Target,
			Host:        prompt.Host,
			KeyType:     prompt.KeyType,
			Fingerprint: prompt.Fingerprint,
			Prompt:      prompt.Prompt,
			Operation:   owner.operation,
			JobID:       owner.jobID,
		},
		seq:      m.hostKeySeq,
		decision: make(chan bool, 1),
	}
	m.pendingHostKeys[requestID] = waiter
	timeout := m.effectiveHostKeyTimeout()
	m.hostKeyMu.Unlock()

	defer func() {
		m.hostKeyMu.Lock()
		if current, ok := m.pendingHostKeys[requestID]; ok && current == waiter {
			delete(m.pendingHostKeys, requestID)
		}
		m.hostKeyMu.Unlock()
	}()

	timer := time.NewTimer(timeout)
	defer timer.Stop()

	select {
	case accept := <-waiter.decision:
		return accept, nil
	case <-ctx.Done():
		return false, ctx.Err()
	case <-timer.C:
		return false, ErrHostKeyTimeout
	}
}

// PendingHostKeys 返回当前所有等待 UI 确认的主机密钥请求（按创建顺序）。
func (m *Manager) PendingHostKeys() []PendingHostKey {
	m.hostKeyMu.Lock()
	defer m.hostKeyMu.Unlock()
	waiters := make([]*hostKeyWaiter, 0, len(m.pendingHostKeys))
	for _, waiter := range m.pendingHostKeys {
		waiters = append(waiters, waiter)
	}
	sort.Slice(waiters, func(i, j int) bool { return waiters[i].seq < waiters[j].seq })
	result := make([]PendingHostKey, 0, len(waiters))
	for _, waiter := range waiters {
		result = append(result, waiter.PendingHostKey)
	}
	return result
}

// DecideHostKey 提交 UI 对某个主机密钥请求的决定；未知/已过期请求返回 ErrHostKeyRequestNotFound。
func (m *Manager) DecideHostKey(requestID string, accept bool) error {
	m.hostKeyMu.Lock()
	waiter, ok := m.pendingHostKeys[requestID]
	if ok {
		delete(m.pendingHostKeys, requestID)
	}
	m.hostKeyMu.Unlock()
	if !ok {
		return ErrHostKeyRequestNotFound
	}
	waiter.decision <- accept
	return nil
}

func (m *Manager) clearPendingForSession(sessionID string) {
	m.hostKeyMu.Lock()
	for requestID, waiter := range m.pendingHostKeys {
		if waiter.SessionID == sessionID {
			delete(m.pendingHostKeys, requestID)
		}
	}
	m.hostKeyMu.Unlock()
}

func (m *Manager) clearPendingHostKeys() {
	m.hostKeyMu.Lock()
	for _, job := range m.hostKeyJobs {
		if job != nil && job.cancel != nil {
			job.cancel()
		}
	}
	m.hostKeyJobs = make(map[string]*hostKeyJob)
	m.pendingHostKeys = make(map[string]*hostKeyWaiter)
	m.hostKeyMu.Unlock()
}

// Get 返回指定会话。
func (m *Manager) Get(id string) (*Session, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	sess, ok := m.sessions[id]
	return sess, ok
}

// Close 结束并移除指定会话，同时清除该会话待确认的主机密钥请求。
func (m *Manager) Close(id string) error {
	m.mu.Lock()
	sess, ok := m.sessions[id]
	if ok {
		delete(m.sessions, id)
	}
	m.mu.Unlock()
	if !ok {
		return ErrNotFound
	}
	m.clearPendingForSession(id)
	return sess.Close()
}

// closeAllExitTimeout 是 CloseAll 等待 PTY/SSH/串口/Telnet 会话退出并完成清理的总时限。
// 正常情况下 SIGKILL 后进程立即退出；超时只用于避免异常子进程拖住守护进程退出。
const closeAllExitTimeout = 2 * time.Second

// waitExitUntil 等待会话的 waitLoop 关闭 exitCh；RDP/VNC 由各自 Session.Close
// 清理 helper/隧道资源，不经过 PTY waitLoop。
func (s *Session) waitExitUntil(deadline time.Time) {
	if s.kind == KindRDP || s.kind == KindVNC {
		return
	}
	remaining := time.Until(deadline)
	if remaining <= 0 {
		return
	}
	timer := time.NewTimer(remaining)
	defer timer.Stop()
	select {
	case <-s.exitCh:
	case <-timer.C:
	}
}

// CloseAll 结束所有会话并清空管理器与待确认主机密钥请求。
// 先向全部会话发送终止/取消，再在总时限内等待进程退出与 onFinish 清理完成，
// 使 daemon 退出时不会留下尚未回收的子进程或 ControlMaster 租约清理竞态。
func (m *Manager) CloseAll() {
	m.clearPendingHostKeys()
	m.mu.Lock()
	sessions := make([]*Session, 0, len(m.sessions))
	for id, sess := range m.sessions {
		sessions = append(sessions, sess)
		delete(m.sessions, id)
	}
	m.mu.Unlock()
	for _, sess := range sessions {
		_ = sess.Close()
	}
	deadline := time.Now().Add(closeAllExitTimeout)
	for _, sess := range sessions {
		sess.waitExitUntil(deadline)
	}
}

// Count 返回当前登记的会话数。
func (m *Manager) Count() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return len(m.sessions)
}
