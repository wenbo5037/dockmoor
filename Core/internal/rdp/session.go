package rdp

import (
	"context"
	"errors"
	"fmt"
	"os"
	"sync"
	"time"
)

// SessionState 是 RDP 会话的生命周期状态。
type SessionState string

const (
	SessionConnecting SessionState = "connecting"
	SessionRunning    SessionState = "running"
	SessionExited     SessionState = "exited"
	SessionFailed     SessionState = "failed"
)

// DefaultCertificateTimeout 是等待 UI 确认 RDP 服务器证书的默认时限。
const DefaultCertificateTimeout = 2 * time.Minute

// backgroundFrameInterval 是 RDP 会话失焦/后台时两帧之间的最小间隔（约 4 fps）。
// 前台聚焦时不额外等待；后台等待期间共享内存帧环会累积并合并脏矩形，不会丢失最终画面。
const backgroundFrameInterval = 250 * time.Millisecond

// ErrCertificateRequestNotFound 表示证书确认请求不存在或已过期。
var ErrCertificateRequestNotFound = errors.New("rdp: certificate request not found")

// SessionSink 接收 RDP 会话输出（由 rpc 的二进制流连接实现）。
// 实现必须并发安全，且应是可比较的指针类型（Detach 用身份比较）。
type SessionSink interface {
	SendFrame(update FrameUpdate) error
	SendError(message string) error
	SendExit(code int)
}

// PendingCertificate 是等待 UI 确认的 RDP 服务器证书请求。
type PendingCertificate struct {
	RequestID      uint64 `json:"requestId"`
	Host           string `json:"host"`
	Port           int    `json:"port"`
	CommonName     string `json:"commonName"`
	Subject        string `json:"subject"`
	Issuer         string `json:"issuer"`
	Fingerprint    string `json:"fingerprint"`
	Flags          uint32 `json:"flags"`
	Changed        bool   `json:"changed"`
	HostMismatch   bool   `json:"hostMismatch"`
	Legacy         bool   `json:"legacy"`
	OldSubject     string `json:"oldSubject"`
	OldIssuer      string `json:"oldIssuer"`
	OldFingerprint string `json:"oldFingerprint"`
}

// SessionInfo 是 RDP 会话的只读状态快照。
type SessionInfo struct {
	State    SessionState
	Error    string
	PID      int
	Width    int
	Height   int
	Protocol string
	Security string
}

// SessionOptions 描述一个 RDP 会话；Password 只用于启动 helper 的私有管道，
// 启动后立即在内存中清零，不进入 argv、环境变量、文件、日志或控制 JSON。
type SessionOptions struct {
	HelperPath         string
	Connect            ConnectConfig
	Password           []byte
	Width              int
	Height             int
	CertificateTimeout time.Duration
}

type certWaiter struct {
	info     CertificateInfo
	decision chan bool
}

// Session 管理单个 RDP 会话：按需启动 helper、处理证书确认、转发帧更新与输入事件。
// 未创建 RDP 会话时不会启动任何 helper 进程。
type Session struct {
	id         string
	helperPath string
	cfg        ConnectConfig
	password   []byte
	width      int
	height     int
	certWait   time.Duration

	ctx    context.Context
	cancel context.CancelFunc

	mu      sync.Mutex
	state   SessionState
	failure string
	helper  *HelperProcess
	pid     int
	result  ConnectResult
	pending *certWaiter
	sink    SessionSink
	closed  bool

	// focused 表示该 RDP 窗格当前是否处于前台聚焦状态（默认 true）。
	// 后台时 frameLoop 在发送帧后暂停 backgroundFrameInterval 再读下一帧以降低推送/绘制频率。
	focused      bool
	focusChanged chan struct{}

	sinkChanged chan struct{}
	closeOnce   sync.Once
}

// NewSession 校验参数并创建一个 RDP 会话，随后在后台启动 helper 并连接。
// 校验只覆盖本地参数与 helper 可执行性；连接失败通过会话状态与流错误帧上报。
func NewSession(id string, opts SessionOptions) (*Session, error) {
	if id == "" {
		return nil, errors.New("rdp: session id is required")
	}
	cfg := opts.Connect.Normalize()
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	if err := validateHelperPath(opts.HelperPath); err != nil {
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
	ctx, cancel := context.WithCancel(context.Background())
	s := &Session{
		id:           id,
		helperPath:   opts.HelperPath,
		cfg:          cfg,
		password:     password,
		width:        width,
		height:       height,
		certWait:     opts.CertificateTimeout,
		ctx:          ctx,
		cancel:       cancel,
		state:        SessionConnecting,
		focused:      true,
		focusChanged: make(chan struct{}, 1),
		sinkChanged:  make(chan struct{}, 1),
	}
	if s.certWait <= 0 {
		s.certWait = DefaultCertificateTimeout
	}
	go s.run()
	return s, nil
}

func (s *Session) run() {
	password := s.password
	s.password = nil
	defer func() {
		for i := range password {
			password[i] = 0
		}
	}()

	ringDir, err := os.MkdirTemp("", "dockmoor-rdp-ring-")
	if err != nil {
		s.fail(fmt.Errorf("rdp: create frame ring dir: %w", err))
		return
	}
	defer os.RemoveAll(ringDir)

	helper, err := StartHelper(s.helperPath, HelperOptions{
		RingDir:  ringDir,
		Width:    s.width,
		Height:   s.height,
		Slots:    DefaultSlots,
		Password: password,
	})
	if err != nil {
		s.fail(err)
		return
	}

	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		_ = helper.Close()
		return
	}
	s.helper = helper
	s.pid = helper.PID()
	s.mu.Unlock()

	result, err := helper.Connect(s.ctx, s.cfg, s.verifyCertificate)
	if err != nil {
		_ = helper.Close()
		s.mu.Lock()
		if s.helper == helper {
			s.helper = nil
		}
		closed := s.closed
		s.mu.Unlock()
		if !closed {
			s.fail(err)
		}
		return
	}

	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		_ = helper.Close()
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

// verifyCertificate 把 helper 证书事件交给 UI 确认；等待决定、会话取消或超时。
func (s *Session) verifyCertificate(ctx context.Context, info CertificateInfo) (bool, error) {
	if info.RequestID == 0 {
		return false, errors.New("rdp: invalid certificate request id")
	}
	waiter := &certWaiter{info: info, decision: make(chan bool, 1)}
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return false, errors.New("rdp: session is closed")
	}
	s.pending = waiter
	var exited <-chan struct{}
	if s.helper != nil {
		exited = s.helper.Exited()
	}
	s.mu.Unlock()

	defer func() {
		s.mu.Lock()
		if s.pending == waiter {
			s.pending = nil
		}
		s.mu.Unlock()
	}()

	timer := time.NewTimer(s.certWait)
	defer timer.Stop()
	select {
	case accept := <-waiter.decision:
		return accept, nil
	case <-ctx.Done():
		return false, ctx.Err()
	case <-exited:
		return false, ErrHelperExited
	case <-timer.C:
		return false, errors.New("rdp: certificate confirmation timed out")
	}
}

// PendingCertificate 返回当前等待确认的证书请求。
func (s *Session) PendingCertificate() (PendingCertificate, bool) {
	s.mu.Lock()
	waiter := s.pending
	s.mu.Unlock()
	if waiter == nil {
		return PendingCertificate{}, false
	}
	info := waiter.info
	return PendingCertificate{
		RequestID:      info.RequestID,
		Host:           info.Host,
		Port:           info.Port,
		CommonName:     info.CommonName,
		Subject:        info.Subject,
		Issuer:         info.Issuer,
		Fingerprint:    info.Fingerprint,
		Flags:          info.Flags,
		Changed:        info.Changed,
		HostMismatch:   info.HostMismatch,
		Legacy:         info.Legacy,
		OldSubject:     info.OldSubject,
		OldIssuer:      info.OldIssuer,
		OldFingerprint: info.OldFingerprint,
	}, true
}

// DecideCertificate 提交 UI 对证书请求的决定；未知/过期请求返回 ErrCertificateRequestNotFound。
func (s *Session) DecideCertificate(requestID uint64, accept bool) error {
	s.mu.Lock()
	waiter := s.pending
	if waiter == nil || requestID == 0 || waiter.info.RequestID != requestID {
		s.mu.Unlock()
		return ErrCertificateRequestNotFound
	}
	s.pending = nil
	s.mu.Unlock()
	select {
	case waiter.decision <- accept:
	default:
	}
	return nil
}

// SetFocused 更新 UI 聚焦状态：失焦时 frameLoop 降帧到约 4 fps，聚焦时立即恢复正常推送节奏。
func (s *Session) SetFocused(focused bool) {
	s.mu.Lock()
	if s.focused == focused {
		s.mu.Unlock()
		return
	}
	s.focused = focused
	s.mu.Unlock()
	if focused {
		select {
		case s.focusChanged <- struct{}{}:
		default:
		}
	} else {
		// 清除之前残留的聚焦信号，保证下一次后台等待不会被旧信号提前唤醒。
		select {
		case <-s.focusChanged:
		default:
		}
	}
}

// Focused 返回当前聚焦状态（用于测试与状态检查）。
func (s *Session) Focused() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.focused
}

// waitAfterFrame 在后台状态下对帧间隔进行节流；聚焦或关闭时返回。
func (s *Session) waitAfterFrame() {
	s.mu.Lock()
	focused := s.focused
	s.mu.Unlock()
	if focused {
		return
	}
	timer := time.NewTimer(backgroundFrameInterval)
	defer timer.Stop()
	select {
	case <-s.ctx.Done():
	case <-s.focusChanged:
	case <-timer.C:
	}
}

// Info 返回当前会话状态快照。
func (s *Session) Info() SessionInfo {
	s.mu.Lock()
	info := SessionInfo{
		State:    s.state,
		Error:    s.failure,
		Width:    s.width,
		Height:   s.height,
		Protocol: protocolName(s.result.Protocol),
		Security: s.result.Security,
	}
	info.PID = s.pid
	s.mu.Unlock()
	return info
}

func protocolName(protocol int) string {
	switch protocol {
	case ProtocolTLS:
		return "tls"
	case ProtocolNLA:
		return "nla+tls"
	case ProtocolNLAEx:
		return "nla+tls"
	default:
		return ""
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
			failure = "RDP session failed"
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
			s.mu.Lock()
			closed := s.closed
			s.mu.Unlock()
			if closed {
				return
			}
			_ = helper.Close()
			message := "rdp: helper process exited unexpectedly"
			if !errors.Is(err, ErrHelperExited) && !errors.Is(err, ErrFrameRingClosed) {
				message = "rdp: frame stream failed: " + err.Error()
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
		s.waitAfterFrame()
	}
}

func (s *Session) fail(err error) {
	message := "RDP session failed"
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
	s.pending = nil
	sink := s.sink
	s.mu.Unlock()
	if sink != nil {
		_ = sink.SendError(message)
		sink.SendExit(-1)
	}
}

// Close 取消连接、关闭 helper 并释放帧环/配置目录；可重复调用。
func (s *Session) Close() error {
	s.closeOnce.Do(func() {
		s.mu.Lock()
		s.closed = true
		prevState := s.state
		if s.state == SessionConnecting || s.state == SessionRunning {
			s.state = SessionExited
		}
		helper := s.helper
		s.helper = nil
		pending := s.pending
		s.pending = nil
		sink := s.sink
		s.sink = nil
		s.mu.Unlock()

		s.cancel()
		if pending != nil {
			select {
			case pending.decision <- false:
			default:
			}
		}
		if helper != nil {
			_ = helper.Close()
		}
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
			return nil, fmt.Errorf("rdp: session is not connected: %s", s.failure)
		}
		return nil, fmt.Errorf("rdp: session is not connected (%s)", s.state)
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

// SendUnicodeKey 转发一次 Unicode 键盘事件。
func (s *Session) SendUnicodeKey(ev UnicodeKeyEvent) error {
	helper, err := s.inputHelper()
	if err != nil {
		return err
	}
	return helper.SendUnicodeKey(ev)
}

// SendMouse 转发一次鼠标事件。
func (s *Session) SendMouse(ev MouseEvent) error {
	helper, err := s.inputHelper()
	if err != nil {
		return err
	}
	return helper.SendMouse(ev)
}
