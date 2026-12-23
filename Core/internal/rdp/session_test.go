package rdp

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"
)

func TestNewSessionValidatesBeforeStartingHelper(t *testing.T) {
	dir := t.TempDir()
	dummy := filepath.Join(dir, "helper")
	if err := os.WriteFile(dummy, []byte("#!/bin/sh\nexit 0\n"), 0o700); err != nil {
		t.Fatalf("write dummy helper: %v", err)
	}
	valid := ConnectConfig{Host: "127.0.0.1", Port: 3389, Username: "user"}

	if _, err := NewSession("", SessionOptions{HelperPath: dummy, Connect: valid}); err == nil || !strings.Contains(err.Error(), "session id") {
		t.Fatalf("empty id error = %v", err)
	}
	if _, err := NewSession("s1", SessionOptions{HelperPath: "relative/helper", Connect: valid}); err == nil || !strings.Contains(err.Error(), "absolute") {
		t.Fatalf("relative helper error = %v", err)
	}
	if _, err := NewSession("s1", SessionOptions{HelperPath: filepath.Join(dir, "missing"), Connect: valid}); err == nil {
		t.Fatal("missing helper should be rejected synchronously")
	}
	if _, err := NewSession("s1", SessionOptions{HelperPath: dummy, Connect: ConnectConfig{Host: "bad host", Username: "user"}}); err == nil {
		t.Fatal("invalid connect config should be rejected synchronously")
	}
	if _, err := NewSession("s1", SessionOptions{HelperPath: dummy, Connect: valid, Width: 99999, Height: 1080}); err == nil {
		t.Fatal("invalid framebuffer size should be rejected synchronously")
	}
}

func TestAllowedProtocolNames(t *testing.T) {
	cases := map[int]string{ProtocolTLS: "tls", ProtocolNLA: "nla+tls", ProtocolNLAEx: "nla+tls", ProtocolRDP: "", ProtocolRDSTLS: ""}
	for protocol, want := range cases {
		if got := protocolName(protocol); got != want {
			t.Fatalf("protocolName(%d) = %q, want %q", protocol, got, want)
		}
	}
}

type testRDPSessionSink struct {
	mu      sync.Mutex
	updates []FrameUpdate
	errors  []string
	exits   []int
	notify  chan struct{}
}

func newTestRDPSessionSink() *testRDPSessionSink {
	return &testRDPSessionSink{notify: make(chan struct{}, 1)}
}

func (s *testRDPSessionSink) signal() {
	select {
	case s.notify <- struct{}{}:
	default:
	}
}

func (s *testRDPSessionSink) SendFrame(update FrameUpdate) error {
	s.mu.Lock()
	s.updates = append(s.updates, update)
	s.mu.Unlock()
	s.signal()
	return nil
}

func (s *testRDPSessionSink) SendError(message string) error {
	s.mu.Lock()
	s.errors = append(s.errors, message)
	s.mu.Unlock()
	s.signal()
	return nil
}

func (s *testRDPSessionSink) SendExit(code int) {
	s.mu.Lock()
	s.exits = append(s.exits, code)
	s.mu.Unlock()
	s.signal()
}

func (s *testRDPSessionSink) counts() (updates, errors, exits int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.updates), len(s.errors), len(s.exits)
}

func (s *testRDPSessionSink) updateAt(i int) FrameUpdate {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.updates[i]
}

func (s *testRDPSessionSink) exitCodes() []int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]int(nil), s.exits...)
}

func waitSessionInfo(t *testing.T, sess *Session, want SessionState, timeout time.Duration) SessionInfo {
	t.Helper()
	deadline := time.Now().Add(timeout)
	var last SessionInfo
	for {
		last = sess.Info()
		if last.State == want {
			return last
		}
		if last.State == SessionFailed && want != SessionFailed {
			t.Fatalf("session failed while waiting for %s: %+v", want, last)
		}
		if time.Now().After(deadline) {
			t.Fatalf("timeout waiting for session state %s; last=%+v", want, last)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func waitPendingCertificate(t *testing.T, sess *Session, timeout time.Duration) PendingCertificate {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for {
		if pending, ok := sess.PendingCertificate(); ok {
			return pending
		}
		if info := sess.Info(); info.State == SessionFailed {
			t.Fatalf("session failed before certificate prompt: %+v", info)
		}
		if time.Now().After(deadline) {
			t.Fatalf("timeout waiting for RDP certificate prompt")
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func waitSinkUpdates(t *testing.T, sink *testRDPSessionSink, want int, timeout time.Duration) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for {
		if n, _, _ := sink.counts(); n >= want {
			return
		}
		remaining := time.Until(deadline)
		if remaining <= 0 {
			t.Fatalf("timeout waiting for %d frame updates", want)
		}
		select {
		case <-sink.notify:
		case <-time.After(remaining):
		}
	}
}

func waitSinkFailure(t *testing.T, sink *testRDPSessionSink, timeout time.Duration) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for {
		_, errs, _ := sink.counts()
		if errs > 0 {
			return
		}
		remaining := time.Until(deadline)
		if remaining <= 0 {
			t.Fatalf("timeout waiting for RDP stream error")
		}
		select {
		case <-sink.notify:
		case <-time.After(remaining):
		}
	}
}

func TestRDPSessionLocalServer(t *testing.T) {
	helperPath := os.Getenv("DOCKMOOR_RDP_HELPER")
	portText := os.Getenv("DOCKMOOR_RDP_TEST_PORT")
	if helperPath == "" || portText == "" {
		t.Skip("set DOCKMOOR_RDP_HELPER and DOCKMOOR_RDP_TEST_PORT (use Scripts/validate-rdp-session.sh)")
	}
	port, err := strconv.Atoi(portText)
	if err != nil {
		t.Fatalf("invalid DOCKMOOR_RDP_TEST_PORT: %v", err)
	}
	cfg := ConnectConfig{Host: "127.0.0.1", Port: port, Username: "test", Domain: "TESTDOM"}

	t.Run("reject-certificate", func(t *testing.T) {
		sess, err := NewSession("rdp-reject", SessionOptions{
			HelperPath: helperPath, Connect: cfg, Password: []byte("secret"), CertificateTimeout: 10 * time.Second,
		})
		if err != nil {
			t.Fatalf("NewSession: %v", err)
		}
		defer sess.Close()
		sink := newTestRDPSessionSink()
		sess.Attach(sink)

		pending := waitPendingCertificate(t, sess, 8*time.Second)
		if pending.Host != cfg.Host || pending.Port != cfg.Port || pending.Fingerprint == "" || pending.RequestID == 0 {
			t.Fatalf("unexpected pending certificate: %+v", pending)
		}
		if err := sess.DecideCertificate(pending.RequestID+1, true); err != ErrCertificateRequestNotFound {
			t.Fatalf("wrong request id decision error = %v, want ErrCertificateRequestNotFound", err)
		}
		if err := sess.DecideCertificate(pending.RequestID, false); err != nil {
			t.Fatalf("DecideCertificate(false): %v", err)
		}
		failed := waitSessionInfo(t, sess, SessionFailed, 5*time.Second)
		if !strings.Contains(failed.Error, "certificate_rejected") {
			t.Fatalf("failed error = %q, want certificate_rejected", failed.Error)
		}
		waitSinkFailure(t, sink, 3*time.Second)
		if exits := sink.exitCodes(); len(exits) == 0 || exits[len(exits)-1] != -1 {
			t.Fatalf("stream exit codes = %v, want trailing -1", exits)
		}
		if err := sess.Close(); err != nil {
			t.Fatalf("Close: %v", err)
		}
	})

	t.Run("accept-frames-input-and-crash", func(t *testing.T) {
		sess, err := NewSession("rdp-accept", SessionOptions{
			HelperPath: helperPath, Connect: cfg, Password: []byte("secret"), CertificateTimeout: 10 * time.Second,
		})
		if err != nil {
			t.Fatalf("NewSession: %v", err)
		}
		defer sess.Close()
		sink := newTestRDPSessionSink()
		sess.Attach(sink)

		pending := waitPendingCertificate(t, sess, 8*time.Second)
		if pending.Fingerprint == "" || pending.Host != cfg.Host {
			t.Fatalf("unexpected pending certificate: %+v", pending)
		}
		if err := sess.DecideCertificate(pending.RequestID, true); err != nil {
			t.Fatalf("DecideCertificate(true): %v", err)
		}
		running := waitSessionInfo(t, sess, SessionRunning, 8*time.Second)
		if running.PID <= 0 || running.Width != 1920 || running.Height != 1080 || running.Security != "nla+tls" {
			t.Fatalf("unexpected running info: %+v", running)
		}
		waitSinkUpdates(t, sink, 1, 5*time.Second)
		first := sink.updateAt(0)
		if first.Sequence == 0 || !first.FullFrame || first.FrameWidth != 1920 || first.FrameHeight != 1080 ||
			first.X != 0 || first.Y != 0 || first.Width != 1920 || first.Height != 1080 ||
			len(first.Pixels) != 1920*1080*4 || first.TimestampNs == 0 {
			t.Fatalf("unexpected first frame: seq=%d full=%v frame=%dx%d rect=(%d,%d %dx%d) bytes=%d ts=%d",
				first.Sequence, first.FullFrame, first.FrameWidth, first.FrameHeight,
				first.X, first.Y, first.Width, first.Height, len(first.Pixels), first.TimestampNs)
		}

		if err := sess.SendKey(KeyEvent{Scancode: 0x1E, Down: true}); err != nil {
			t.Fatalf("SendKey down: %v", err)
		}
		if err := sess.SendKey(KeyEvent{Scancode: 0x1E, Down: false}); err != nil {
			t.Fatalf("SendKey up: %v", err)
		}
		if err := sess.SendUnicodeKey(UnicodeKeyEvent{Codepoint: 0x00E9, Down: true}); err != nil {
			t.Fatalf("SendUnicodeKey down: %v", err)
		}
		if err := sess.SendUnicodeKey(UnicodeKeyEvent{Codepoint: 0x00E9, Down: false}); err != nil {
			t.Fatalf("SendUnicodeKey up: %v", err)
		}
		for _, ev := range []MouseEvent{
			{Action: MouseMove, X: 100, Y: 100},
			{Action: MouseLeftDown, X: 100, Y: 100},
			{Action: MouseLeftUp, X: 100, Y: 100},
			{Action: MouseWheel, X: 100, Y: 100, WheelDelta: 1},
		} {
			if err := sess.SendMouse(ev); err != nil {
				t.Fatalf("SendMouse(%s): %v", ev.Action, err)
			}
		}

		// 输入后 shadow 通常会推送下一帧；若收到则校验序号递增与脏矩形合法。
		deadline := time.Now().Add(2 * time.Second)
		var next FrameUpdate
		gotNext := false
		for time.Now().Before(deadline) && !gotNext {
			if n, _, _ := sink.counts(); n >= 2 {
				next = sink.updateAt(1)
				gotNext = true
				break
			}
			select {
			case <-sink.notify:
			case <-time.After(50 * time.Millisecond):
			}
		}
		if gotNext {
			if next.Sequence <= first.Sequence || next.FrameWidth != 1920 || next.FrameHeight != 1080 ||
				next.X < 0 || next.Y < 0 || next.Width <= 0 || next.Height <= 0 ||
				next.X+next.Width > next.FrameWidth || next.Y+next.Height > next.FrameHeight ||
				len(next.Pixels) != next.Width*next.Height*4 {
				t.Fatalf("unexpected next frame: seq=%d rect=(%d,%d %dx%d) bytes=%d",
					next.Sequence, next.X, next.Y, next.Width, next.Height, len(next.Pixels))
			}
			t.Logf("first frame seq=%d; next frame seq=%d rect=(%d,%d %dx%d) full=%v",
				first.Sequence, next.Sequence, next.X, next.Y, next.Width, next.Height, next.FullFrame)
		} else {
			t.Logf("first frame seq=%d; no follow-up frame within 2s", first.Sequence)
		}

		// 杀掉 helper，验证核心只把该会话标记为 failed 并向流发送 Error + Exit(-1)。
		pid := running.PID
		if err := syscall.Kill(pid, syscall.SIGKILL); err != nil {
			t.Fatalf("kill helper %d: %v", pid, err)
		}
		failed := waitSessionInfo(t, sess, SessionFailed, 5*time.Second)
		if !strings.Contains(failed.Error, "helper") {
			t.Fatalf("crashed session error = %q, want helper failure", failed.Error)
		}
		waitSinkFailure(t, sink, 3*time.Second)
		if exits := sink.exitCodes(); len(exits) == 0 || exits[len(exits)-1] != -1 {
			t.Fatalf("stream exit codes after crash = %v, want trailing -1", exits)
		}
		if err := sess.Close(); err != nil {
			t.Fatalf("Close: %v", err)
		}
		deadline = time.Now().Add(2 * time.Second)
		for {
			err := syscall.Kill(pid, 0)
			if err == syscall.ESRCH {
				break
			}
			if time.Now().After(deadline) {
				t.Fatalf("helper pid %d still exists after Close: %v", pid, err)
			}
			time.Sleep(20 * time.Millisecond)
		}
	})

	t.Run("accept-4k-resolution", func(t *testing.T) {
		sess, err := NewSession("rdp-4k", SessionOptions{
			HelperPath: helperPath, Connect: cfg, Password: []byte("secret"),
			Width: Resolution4KWidth, Height: Resolution4KHeight, CertificateTimeout: 10 * time.Second,
		})
		if err != nil {
			t.Fatalf("NewSession(4K): %v", err)
		}
		defer sess.Close()
		sink := newTestRDPSessionSink()
		sess.Attach(sink)
		pending := waitPendingCertificate(t, sess, 8*time.Second)
		if err := sess.DecideCertificate(pending.RequestID, true); err != nil {
			t.Fatalf("DecideCertificate(true): %v", err)
		}
		running := waitSessionInfo(t, sess, SessionRunning, 10*time.Second)
		if running.Width != Resolution4KWidth || running.Height != Resolution4KHeight || running.PID <= 0 {
			t.Fatalf("unexpected 4K running info: %+v", running)
		}
		waitSinkUpdates(t, sink, 1, 10*time.Second)
		first := sink.updateAt(0)
		if !first.FullFrame || first.FrameWidth != Resolution4KWidth || first.FrameHeight != Resolution4KHeight ||
			len(first.Pixels) != Resolution4KWidth*Resolution4KHeight*4 {
			t.Fatalf("unexpected 4K first frame: %dx%d full=%v bytes=%d",
				first.FrameWidth, first.FrameHeight, first.FullFrame, len(first.Pixels))
		}
		if err := sess.Close(); err != nil {
			t.Fatalf("Close(4K): %v", err)
		}
	})
}

func TestSessionFocusWait(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	s := &Session{ctx: ctx, cancel: cancel, focused: true, focusChanged: make(chan struct{}, 1)}

	// 聚焦：不等待。
	start := time.Now()
	s.waitAfterFrame()
	if elapsed := time.Since(start); elapsed > 50*time.Millisecond {
		t.Fatalf("focused waitAfterFrame took %v, want immediate", elapsed)
	}

	// 后台：至少等待一个节流间隔。
	s.SetFocused(false)
	if s.Focused() {
		t.Fatal("Focused() = true after SetFocused(false)")
	}
	start = time.Now()
	s.waitAfterFrame()
	elapsed := time.Since(start)
	if elapsed < backgroundFrameInterval-20*time.Millisecond || elapsed > backgroundFrameInterval+300*time.Millisecond {
		t.Fatalf("background waitAfterFrame took %v, want about %v", elapsed, backgroundFrameInterval)
	}

	// 后台等待期间重新聚焦：应立即唤醒而不是等满一个间隔。
	s.SetFocused(false)
	s.SetFocused(true)
	s.SetFocused(false)
	done := make(chan time.Duration, 1)
	go func() {
		start := time.Now()
		s.waitAfterFrame()
		done <- time.Since(start)
	}()
	time.Sleep(20 * time.Millisecond)
	s.SetFocused(true)
	select {
	case d := <-done:
		if d >= backgroundFrameInterval/2 {
			t.Fatalf("refocus wake took %v, want early wake", d)
		}
	case <-time.After(time.Second):
		t.Fatal("waitAfterFrame did not wake after refocus")
	}

	// 关闭上下文：后台等待应立即返回。
	s.SetFocused(false)
	done = make(chan time.Duration, 1)
	go func() {
		start := time.Now()
		s.waitAfterFrame()
		done <- time.Since(start)
	}()
	time.Sleep(20 * time.Millisecond)
	cancel()
	select {
	case d := <-done:
		if d >= backgroundFrameInterval/2 {
			t.Fatalf("cancel wake took %v, want early wake", d)
		}
	case <-time.After(time.Second):
		t.Fatal("waitAfterFrame did not wake after cancel")
	}
}

// helperRSSKB 读取 helper 进程常驻内存（macOS/Linux 的 ps -o rss= -p <pid>）。
func helperRSSKB(t *testing.T, pid int) int64 {
	t.Helper()
	var out []byte
	var err error
	for _, psPath := range []string{"/bin/ps", "ps"} {
		out, err = exec.Command(psPath, "-o", "rss=", "-p", strconv.Itoa(pid)).Output()
		if err == nil {
			break
		}
	}
	if err != nil {
		t.Fatalf("ps rss pid=%d: %v", pid, err)
	}
	text := strings.TrimSpace(string(out))
	if text == "" {
		t.Fatalf("ps rss pid=%d: empty output", pid)
	}
	fields := strings.Fields(text)
	value, err := strconv.ParseInt(fields[0], 10, 64)
	if err != nil {
		t.Fatalf("parse rss %q: %v", text, err)
	}
	return value
}

func waitPIDGone(t *testing.T, pid int, timeout time.Duration) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for {
		if err := syscall.Kill(pid, 0); err == syscall.ESRCH {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("pid %d still exists after %v", pid, timeout)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// TestRDPSessionMemoryReportLocalServer 在真实本地 NLA shadow 上采样 1080p 与 4K 会话的
// 首帧延迟、helper RSS 与 Go 进程堆占用，供 F5 验证报告使用。
func TestRDPSessionMemoryReportLocalServer(t *testing.T) {
	if os.Getenv("DOCKMOOR_RDP_MEMORY_REPORT") != "1" {
		t.Skip("set DOCKMOOR_RDP_MEMORY_REPORT=1 with DOCKMOOR_RDP_HELPER and DOCKMOOR_RDP_TEST_PORT")
	}
	helperPath := os.Getenv("DOCKMOOR_RDP_HELPER")
	portText := os.Getenv("DOCKMOOR_RDP_TEST_PORT")
	if helperPath == "" || portText == "" {
		t.Skip("set DOCKMOOR_RDP_HELPER and DOCKMOOR_RDP_TEST_PORT")
	}
	port, err := strconv.Atoi(portText)
	if err != nil {
		t.Fatalf("invalid DOCKMOOR_RDP_TEST_PORT: %v", err)
	}
	cfg := ConnectConfig{Host: "127.0.0.1", Port: port, Username: "test", Domain: "TESTDOM"}
	goos := runtime.GOOS

	measure := func(name string, width, height int, wantBytes int) {
		start := time.Now()
		sess, err := NewSession("rdp-memory-"+name, SessionOptions{
			HelperPath: helperPath, Connect: cfg, Password: []byte("secret"),
			Width: width, Height: height, CertificateTimeout: 10 * time.Second,
		})
		if err != nil {
			t.Fatalf("NewSession(%s): %v", name, err)
		}
		defer sess.Close()
		sink := newTestRDPSessionSink()
		sess.Attach(sink)
		pending := waitPendingCertificate(t, sess, 8*time.Second)
		if err := sess.DecideCertificate(pending.RequestID, true); err != nil {
			t.Fatalf("DecideCertificate(%s): %v", name, err)
		}
		running := waitSessionInfo(t, sess, SessionRunning, 15*time.Second)
		waitSinkUpdates(t, sink, 1, 15*time.Second)
		elapsed := time.Since(start)
		first := sink.updateAt(0)
		if len(first.Pixels) != wantBytes {
			t.Fatalf("%s first frame bytes = %d, want %d", name, len(first.Pixels), wantBytes)
		}
		var ms runtime.MemStats
		runtime.ReadMemStats(&ms)
		rss := helperRSSKB(t, running.PID)
		t.Logf("RDP_REPORT os=%s profile=%s resolution=%dx%d first_frame_bytes=%d first_frame_ms=%d helper_rss_kb=%d go_heap_alloc_mb=%.1f helper_pid=%d",
			goos, name, width, height, len(first.Pixels), elapsed.Milliseconds(), rss, float64(ms.HeapAlloc)/(1024*1024), running.PID)
		if err := sess.Close(); err != nil {
			t.Fatalf("Close(%s): %v", name, err)
		}
		waitPIDGone(t, running.PID, 3*time.Second)
	}

	measure("1080p", ResolutionHDWidth, ResolutionHDHeight, ResolutionHDWidth*ResolutionHDHeight*4)
	measure("4K", Resolution4KWidth, Resolution4KHeight, Resolution4KWidth*Resolution4KHeight*4)
}
