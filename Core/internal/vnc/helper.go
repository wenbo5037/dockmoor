package vnc

import (
	"bufio"
	"bytes"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	helperStartTimeout   = 5 * time.Second
	helperCommandTimeout = 3 * time.Second
	helperExitTimeout    = 2 * time.Second
	helperMaxLineBytes   = 64 * 1024
	helperStderrLimit    = 8 * 1024
	maxSecretBytes       = 1024
)

// HelperOptions 控制 helper 启动时的帧环参数与一次性 VNC 密码输入。
type HelperOptions struct {
	// RingDir 是 helper 创建共享内存帧环文件的目录；为空时使用 os.TempDir()。
	RingDir string
	// Width/Height 是帧环像素尺寸；为 0 时使用 1920x1080。
	Width  int
	Height int
	// Slots 是帧环槽位数；为 0 时使用 3。
	Slots int
	// Password 只通过启动时的私有管道 fd 3 传给 helper（带 2 字节长度前缀），
	// 不进入 argv、环境变量、文件、日志或控制 JSON（H1 先建立通道，H2 连接时使用）。
	Password []byte
}

// HelperInfo 是 helper 在 hello 中上报的身份与初始化信息。
type HelperInfo struct {
	Protocol            int      `json:"protocol"`
	HelperVersion       string   `json:"helperVersion"`
	LibVNCClientVersion string   `json:"libvncVersion"`
	PID                 int      `json:"pid"`
	Ring                RingSpec `json:"ring"`
}

type helperHello struct {
	Type string `json:"type"`
	HelperInfo
}

type helperCommand struct {
	Cmd      string `json:"cmd"`
	ID       int    `json:"id,omitempty"`
	Protocol int    `json:"protocol,omitempty"`
}

type helperReply struct {
	Type       string `json:"type"`
	ID         int    `json:"id"`
	Protocol   int    `json:"protocol"`
	OK         bool   `json:"ok"`
	Code       string `json:"code"`
	Error      string `json:"error"`
	Width      int    `json:"width"`
	Height     int    `json:"height"`
	Security   string `json:"security"`
	ServerName string `json:"serverName"`
}

// helperError 是 helper 控制通道返回的结构化错误。
type helperError struct {
	Code    string
	Message string
}

func (e *helperError) Error() string {
	if e == nil {
		return "vnc: helper error"
	}
	return fmt.Sprintf("vnc: helper error %s: %s", e.Code, e.Message)
}

func isHelperErrorCode(err error, code string) bool {
	var he *helperError
	return errors.As(err, &he) && he.Code == code
}

func helperErrorCode(err error) string {
	var he *helperError
	if errors.As(err, &he) {
		return he.Code
	}
	return ""
}

func helperErrorMessage(err error) string {
	var he *helperError
	if errors.As(err, &he) {
		return he.Message
	}
	if err == nil {
		return ""
	}
	return err.Error()
}

type readEvent struct {
	line []byte
	err  error
}

// HelperProcess 是已通过握手、正在运行的 VNC helper 进程。
// 控制通道使用逐行 JSON；大帧数据只通过共享内存帧环传递。
type HelperProcess struct {
	mu      sync.Mutex
	ringMu  sync.RWMutex // 保护 p.ring 指向的 mmap 在 WaitFrame 读取期间不被 Close 解除映射
	closeMu sync.Mutex   // 串行化 Close 的完整清理流程
	closed  bool
	broken  bool

	path        string
	cmd         *exec.Cmd
	stdin       io.WriteCloser
	stdout      io.ReadCloser
	stderr      *limitedBuffer
	lines       chan readEvent
	done        chan struct{}
	doneOnce    sync.Once
	exited      chan struct{}
	waitCh      chan error
	waited      bool
	waitErr     error
	ring        *FrameRing
	ringPath    string
	ringRemoved bool
	hello       HelperInfo
	nextID      int
	connectUsed bool
}

// StartHelper 以绝对路径启动 helper，完成 hello → init → ready 握手，
// 校验并映射共享内存帧环。失败时会清理子进程与内存映射。
func StartHelper(path string, opts HelperOptions) (*HelperProcess, error) {
	if err := validateHelperPath(path); err != nil {
		return nil, err
	}
	if len(opts.Password) > maxSecretBytes {
		return nil, fmt.Errorf("vnc: password exceeds %d bytes", maxSecretBytes)
	}
	if bytes.IndexByte(opts.Password, 0) >= 0 {
		return nil, errors.New("vnc: password must not contain NUL bytes")
	}

	width := opts.Width
	if width == 0 {
		width = DefaultWidth
	}
	height := opts.Height
	if height == 0 {
		height = DefaultHeight
	}
	slots := opts.Slots
	if slots == 0 {
		slots = DefaultSlots
	}
	if _, err := ComputeRingSpec("/probe", width, height, slots); err != nil {
		return nil, err
	}

	ringDir := opts.RingDir
	if ringDir == "" {
		ringDir = os.TempDir()
	}
	absRingDir, err := filepath.Abs(ringDir)
	if err != nil {
		return nil, fmt.Errorf("vnc: resolve ring dir: %w", err)
	}
	dirInfo, err := os.Stat(absRingDir)
	if err != nil {
		return nil, fmt.Errorf("vnc: stat ring dir %s: %w", absRingDir, err)
	}
	if !dirInfo.IsDir() {
		return nil, fmt.Errorf("vnc: ring dir %s is not a directory", absRingDir)
	}

	args := []string{
		"--ring-dir", absRingDir,
		"--width", strconv.Itoa(width),
		"--height", strconv.Itoa(height),
		"--slots", strconv.Itoa(slots),
	}

	cmd := exec.Command(path, args...)
	cmd.Env = helperEnvironment()
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return nil, fmt.Errorf("vnc: create helper stdin pipe: %w", err)
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		_ = stdin.Close()
		return nil, fmt.Errorf("vnc: create helper stdout pipe: %w", err)
	}
	secretR, secretW, err := os.Pipe()
	if err != nil {
		_ = stdin.Close()
		_ = stdout.Close()
		return nil, fmt.Errorf("vnc: create helper secret pipe: %w", err)
	}
	stderr := &limitedBuffer{limit: helperStderrLimit}
	cmd.Stderr = stderr
	cmd.ExtraFiles = []*os.File{secretR}

	if err := cmd.Start(); err != nil {
		_ = secretR.Close()
		_ = secretW.Close()
		_ = stdin.Close()
		_ = stdout.Close()
		return nil, fmt.Errorf("vnc: start helper %s: %w", path, err)
	}
	_ = secretR.Close()
	secretWriteErr := writeSecretFrame(secretW, opts.Password)
	_ = secretW.Close()

	p := &HelperProcess{
		path:   path,
		cmd:    cmd,
		stdin:  stdin,
		stdout: stdout,
		stderr: stderr,
		lines:  make(chan readEvent, 8),
		done:   make(chan struct{}),
		exited: make(chan struct{}),
		waitCh: make(chan error, 1),
	}
	go func() {
		p.waitCh <- cmd.Wait()
		close(p.exited)
	}()
	go readHelperLines(stdout, p.lines, p.done, helperMaxLineBytes)

	if err := p.handshakeLocked(absRingDir, width, height, slots); err != nil {
		p.abortLocked()
		return nil, err
	}
	if secretWriteErr != nil {
		p.abortLocked()
		return nil, fmt.Errorf("vnc: send password to helper: %w", secretWriteErr)
	}
	return p, nil
}

// Ping 发送控制 ping 并等待 pong，用于确认 helper 仍正常响应。
func (p *HelperProcess) Ping() error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.closed || p.broken {
		return errors.New("vnc: helper is not running")
	}
	if _, err := p.commandLocked("ping"); err != nil {
		// 运行期 VNC 断线时 helper 仍保持存活，返回 disconnected 错误；
		// 此时不要标记 broken，以便 Close 仍可优雅 shutdown 并清理帧环。
		if !isHelperErrorCode(err, "disconnected") && !isHelperErrorCode(err, "not_connected") &&
			!isHelperErrorCode(err, "authentication_failed") && !isHelperErrorCode(err, "password_required") &&
			!isHelperErrorCode(err, "connection_failed") && !isHelperErrorCode(err, "resolution_mismatch") &&
			!isHelperErrorCode(err, "unsupported_security") && !isHelperErrorCode(err, "protocol_failed") &&
			!isHelperErrorCode(err, "connect_timeout") && !isHelperErrorCode(err, "connect_cancelled") {
			p.broken = true
		}
		return err
	}
	return nil
}

// Hello 返回握手时 helper 上报的信息。
func (p *HelperProcess) Hello() HelperInfo {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.hello
}

// Ring 返回已映射的共享内存帧环。
func (p *HelperProcess) Ring() *FrameRing {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.ring
}

// Exited 返回在 helper 进程退出后关闭的通道（正常 shutdown 与崩溃都会关闭）。
func (p *HelperProcess) Exited() <-chan struct{} {
	return p.exited
}

// PID 返回 helper 进程 PID。
func (p *HelperProcess) PID() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.cmd == nil || p.cmd.Process == nil {
		return 0
	}
	return p.cmd.Process.Pid
}

// Close 发送 shutdown，等待 helper 退出并释放帧环与管道。
// 可重复调用；helper 无响应时会强制终止。
func (p *HelperProcess) Close() error {
	p.closeMu.Lock()
	defer p.closeMu.Unlock()

	p.mu.Lock()
	if p.closed {
		p.mu.Unlock()
		return nil
	}
	p.closed = true
	var firstErr error
	if !p.broken {
		if _, err := p.commandLocked("shutdown"); err != nil {
			firstErr = err
		}
	}
	if err := p.stopProcessLocked(true); err != nil && firstErr == nil {
		firstErr = err
	}
	ring := p.ring
	p.ring = nil
	removePath := ""
	if !p.ringRemoved && p.ringPath != "" {
		removePath = p.ringPath
		p.ringRemoved = true
	}
	p.mu.Unlock()

	// 不持有 p.mu 获取 ringMu：WaitFrame 的顺序是 ringMu.RLock 后短暂获取 p.mu，
	// 先释放 p.mu 可避免与并发 WaitFrame 形成锁顺序死锁。
	if ring != nil {
		p.ringMu.Lock()
		if err := ring.Close(); err != nil && firstErr == nil {
			firstErr = err
		}
		p.ringMu.Unlock()
	}
	if removePath != "" {
		if err := os.Remove(removePath); err != nil && !os.IsNotExist(err) && firstErr == nil {
			firstErr = fmt.Errorf("vnc: remove frame ring %s: %w", removePath, err)
		}
	}
	return firstErr
}

func (p *HelperProcess) handshakeLocked(absRingDir string, width, height, slots int) error {
	line, err := p.readLineLocked(helperStartTimeout)
	if err != nil {
		return fmt.Errorf("vnc: helper handshake failed: %w%s", err, p.stderrSuffix())
	}

	hello, err := parseHelperHello(line, p.cmd.Process.Pid)
	if err != nil {
		return err
	}

	spec := hello.Ring
	if err := spec.Validate(); err != nil {
		return err
	}
	if spec.Slots != slots || spec.Width != width || spec.Height != height {
		return fmt.Errorf("vnc: helper ring %dx%d/%d slots, want %dx%d/%d slots",
			spec.Width, spec.Height, spec.Slots, width, height, slots)
	}
	if !filepath.IsAbs(spec.Path) {
		return fmt.Errorf("vnc: helper ring path must be absolute: %q", spec.Path)
	}
	if dir := filepath.Dir(spec.Path); dir != absRingDir {
		return fmt.Errorf("vnc: helper ring path dir %s, want %s", dir, absRingDir)
	}
	if !strings.HasPrefix(filepath.Base(spec.Path), "dockmoor-vnc-ring-") {
		return fmt.Errorf("vnc: helper ring path has unexpected name %q", filepath.Base(spec.Path))
	}

	p.ringPath = spec.Path
	ring, err := OpenFrameRing(spec)
	if err != nil {
		return err
	}
	p.ring = ring

	// 映射成功后立即 unlink：共享内存由双方持有的 fd/映射保持，
	// 路径消失可避免异常退出时遗留命名文件。
	if err := os.Remove(spec.Path); err != nil {
		return fmt.Errorf("vnc: unlink frame ring: %w", err)
	}
	p.ringRemoved = true

	for i := 0; i < spec.Slots; i++ {
		meta, err := ring.SlotMeta(i)
		if err != nil {
			return err
		}
		if meta.State != SlotStateFree || meta.Sequence != 0 {
			return fmt.Errorf("vnc: frame ring slot %d not in initial free state: %+v", i, meta)
		}
	}

	reply, err := p.sendCommandLocked(helperCommand{Cmd: "init", Protocol: ProtocolVersion}, "ready", helperCommandTimeout)
	if err != nil {
		return err
	}
	if reply.Protocol != ProtocolVersion {
		return fmt.Errorf("vnc: helper ready protocol %d, want %d", reply.Protocol, ProtocolVersion)
	}

	p.hello = hello
	p.nextID = 1 // init 已使用 id=1
	return nil
}

// parseHelperHello 解析并校验 helper 首条 hello（或 error）消息，供握手与 fuzz 共用。
func parseHelperHello(line []byte, expectedPID int) (HelperInfo, error) {
	var raw struct {
		Type                string   `json:"type"`
		ID                  int      `json:"id"`
		OK                  bool     `json:"ok"`
		Protocol            int      `json:"protocol"`
		HelperVersion       string   `json:"helperVersion"`
		LibVNCClientVersion string   `json:"libvncVersion"`
		PID                 int      `json:"pid"`
		Ring                RingSpec `json:"ring"`
		Code                string   `json:"code"`
		Error               string   `json:"error"`
	}
	if err := json.Unmarshal(line, &raw); err != nil {
		return HelperInfo{}, fmt.Errorf("vnc: decode helper hello: %w", err)
	}
	if raw.Type == "error" {
		return HelperInfo{}, fmt.Errorf("vnc: helper startup error %s: %s", raw.Code, raw.Error)
	}
	if raw.Type != "hello" {
		return HelperInfo{}, fmt.Errorf("vnc: helper first message type %q, want hello", raw.Type)
	}
	hello := HelperInfo{
		Protocol:            raw.Protocol,
		HelperVersion:       raw.HelperVersion,
		LibVNCClientVersion: raw.LibVNCClientVersion,
		PID:                 raw.PID,
		Ring:                raw.Ring,
	}
	if hello.Protocol != ProtocolVersion {
		return HelperInfo{}, fmt.Errorf("vnc: helper protocol %d, want %d", hello.Protocol, ProtocolVersion)
	}
	if hello.HelperVersion == "" || hello.LibVNCClientVersion == "" {
		return HelperInfo{}, fmt.Errorf("vnc: helper hello missing version information")
	}
	if hello.PID != expectedPID {
		return HelperInfo{}, fmt.Errorf("vnc: helper reported pid %d, want %d", hello.PID, expectedPID)
	}
	return hello, nil
}

func (p *HelperProcess) commandLocked(cmd string) (helperReply, error) {
	expected := map[string]string{"ping": "pong", "shutdown": "bye"}[cmd]
	return p.sendCommandLocked(helperCommand{Cmd: cmd}, expected, helperCommandTimeout)
}

func (p *HelperProcess) sendCommandLocked(command helperCommand, expectedType string, timeout time.Duration) (helperReply, error) {
	p.nextID++
	command.ID = p.nextID
	data, err := json.Marshal(command)
	if err != nil {
		return helperReply{}, fmt.Errorf("vnc: encode helper command: %w", err)
	}
	return p.sendJSONLocked(command.ID, data, expectedType, timeout)
}

func (p *HelperProcess) sendJSONLocked(id int, data []byte, expectedType string, timeout time.Duration) (helperReply, error) {
	data = append(data, '\n')
	if _, err := p.stdin.Write(data); err != nil {
		return helperReply{}, fmt.Errorf("vnc: write helper command %q: %w%s", expectedType, err, p.stderrSuffix())
	}
	return p.readReplyLocked(id, expectedType, timeout)
}

func (p *HelperProcess) readReplyLocked(id int, expectedType string, timeout time.Duration) (helperReply, error) {
	line, err := p.readLineLocked(timeout)
	if err != nil {
		return helperReply{}, err
	}
	return parseHelperReply(line, id, expectedType)
}

// parseHelperReply 解析 helper 控制回复并校验类型/id/ok，供控制通道与 fuzz 共用。
func parseHelperReply(line []byte, id int, expectedType string) (helperReply, error) {
	var reply helperReply
	if err := json.Unmarshal(line, &reply); err != nil {
		return helperReply{}, fmt.Errorf("vnc: decode helper reply: %w", err)
	}
	if reply.Type == "error" {
		if reply.ID != 0 && reply.ID != id {
			return helperReply{}, fmt.Errorf("vnc: helper error id %d, want %d", reply.ID, id)
		}
		code := reply.Code
		if code == "" {
			code = "helper_error"
		}
		return helperReply{}, &helperError{Code: code, Message: reply.Error}
	}
	if reply.Type != expectedType {
		return helperReply{}, fmt.Errorf("vnc: helper reply type %q, want %q", reply.Type, expectedType)
	}
	if reply.ID != id {
		return helperReply{}, fmt.Errorf("vnc: helper reply id %d, want %d", reply.ID, id)
	}
	if !reply.OK {
		return helperReply{}, fmt.Errorf("vnc: helper reply %q was not ok", expectedType)
	}
	return reply, nil
}

func (p *HelperProcess) readLineLocked(timeout time.Duration) ([]byte, error) {
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	select {
	case ev, ok := <-p.lines:
		if !ok {
			return nil, fmt.Errorf("vnc: helper closed stdout%s", p.stderrSuffix())
		}
		if ev.err != nil {
			return nil, fmt.Errorf("vnc: read helper output: %w%s", ev.err, p.stderrSuffix())
		}
		if len(bytes.TrimSpace(ev.line)) == 0 {
			return nil, errors.New("vnc: helper sent empty line")
		}
		return ev.line, nil
	case <-timer.C:
		return nil, fmt.Errorf("vnc: helper response timeout after %s", timeout)
	}
}

func (p *HelperProcess) abortLocked() {
	if !p.closed {
		p.closed = true
	}
	if err := p.stopProcessLocked(false); err != nil && p.broken {
		_ = err
	}
	if p.ring != nil {
		_ = p.ring.Close()
		p.ring = nil
	}
	if !p.ringRemoved && p.ringPath != "" {
		_ = os.Remove(p.ringPath)
		p.ringRemoved = true
	}
}

// stopProcessLocked 关闭管道并回收 helper 进程。graceful 为 true 时
// 先等待 helper 自行退出（shutdown 之后）；否则直接终止。
func (p *HelperProcess) stopProcessLocked(graceful bool) error {
	p.doneOnce.Do(func() { close(p.done) })
	if p.stdin != nil {
		_ = p.stdin.Close()
		p.stdin = nil
	}
	if p.stdout != nil {
		_ = p.stdout.Close()
		p.stdout = nil
	}

	var firstErr error
	if graceful {
		if err := p.waitForExitLocked(helperExitTimeout); err == nil {
			if p.waitErr != nil {
				// 正常 shutdown 后 helper 应退出 0；非零作为错误上报。
				firstErr = fmt.Errorf("vnc: helper exited after shutdown: %w%s", p.waitErr, p.stderrSuffix())
			}
			return firstErr
		}
	}
	if p.cmd != nil && p.cmd.Process != nil && !p.waited {
		if err := p.cmd.Process.Kill(); err != nil && !errors.Is(err, os.ErrProcessDone) && firstErr == nil {
			firstErr = fmt.Errorf("vnc: kill helper: %w", err)
		}
	}
	if err := p.waitForExitLocked(helperExitTimeout); err != nil {
		if firstErr == nil {
			firstErr = fmt.Errorf("vnc: wait for helper exit: %w", err)
		}
	} else if p.waitErr != nil && !graceful {
		var exitErr *exec.ExitError
		if !errors.As(p.waitErr, &exitErr) && firstErr == nil {
			firstErr = fmt.Errorf("vnc: wait for helper: %w", p.waitErr)
		}
	}
	return firstErr
}

func (p *HelperProcess) waitForExitLocked(timeout time.Duration) error {
	if p.waited {
		return nil
	}
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	select {
	case p.waitErr = <-p.waitCh:
		p.waited = true
		return nil
	case <-timer.C:
		return fmt.Errorf("helper did not exit within %s", timeout)
	}
}

func (p *HelperProcess) stderrSuffix() string {
	if p.stderr == nil {
		return ""
	}
	text := strings.TrimSpace(p.stderr.String())
	if text == "" {
		return ""
	}
	return ": " + text
}

func readHelperLines(r io.Reader, out chan<- readEvent, done <-chan struct{}, maxLine int) {
	defer close(out)
	scanner := bufio.NewScanner(r)
	scanner.Buffer(make([]byte, 0, 4096), maxLine)
	for scanner.Scan() {
		line := append([]byte(nil), scanner.Bytes()...)
		select {
		case out <- readEvent{line: line}:
		case <-done:
			return
		}
	}
	if err := scanner.Err(); err != nil {
		select {
		case out <- readEvent{err: err}:
		case <-done:
		}
	}
}

func validateHelperPath(path string) error {
	if !filepath.IsAbs(path) {
		return fmt.Errorf("vnc: helper path must be absolute: %q", path)
	}
	info, err := os.Stat(path)
	if err != nil {
		return fmt.Errorf("vnc: stat helper %s: %w", path, err)
	}
	if !info.Mode().IsRegular() || info.Mode().Perm()&0o111 == 0 {
		return fmt.Errorf("vnc: helper %s is not an executable file", path)
	}
	return nil
}

// helperEnvironment 只透传 helper 运行所需的少量环境变量；
// 不继承 shell 的 PATH/代理/凭据类变量，且不通过 argv/env 传递任何密码。
func helperEnvironment() []string {
	env := []string{"LC_ALL=C"}
	for _, key := range []string{"HOME", "TMPDIR"} {
		if value := os.Getenv(key); value != "" {
			env = append(env, key+"="+value)
		}
	}
	return env
}

func writeSecretFrame(w io.Writer, secret []byte) error {
	if len(secret) > maxSecretBytes {
		return fmt.Errorf("secret exceeds %d bytes", maxSecretBytes)
	}
	frame := make([]byte, 2+len(secret))
	binary.BigEndian.PutUint16(frame[:2], uint16(len(secret)))
	copy(frame[2:], secret)
	defer func() {
		for i := range frame {
			frame[i] = 0
		}
	}()
	_, err := w.Write(frame)
	return err
}

type limitedBuffer struct {
	mu        sync.Mutex
	buf       bytes.Buffer
	limit     int
	truncated bool
}

func (b *limitedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	remaining := b.limit - b.buf.Len()
	if remaining > 0 {
		if len(p) > remaining {
			_, _ = b.buf.Write(p[:remaining])
			b.truncated = true
		} else {
			_, _ = b.buf.Write(p)
		}
	} else if len(p) > 0 {
		b.truncated = true
	}
	return len(p), nil
}

func (b *limitedBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	text := b.buf.String()
	if b.truncated {
		text += " [stderr truncated]"
	}
	return text
}
