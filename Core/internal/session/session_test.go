//go:build !windows

package session

import (
	"bytes"
	"errors"
	"sync"
	"testing"
	"time"
)

// testSink 收集会话输出与退出事件，可选的 gate 用来模拟阻塞的传输端。
type testSink struct {
	mu      sync.Mutex
	data    bytes.Buffer
	exitCh  chan int
	errCh   chan string
	gate    chan struct{}
	entered chan struct{}
}

func newTestSink() *testSink {
	return &testSink{
		exitCh: make(chan int, 1),
		errCh:  make(chan string, 4),
	}
}

func (s *testSink) SendData(p []byte) error {
	if s.entered != nil {
		select {
		case s.entered <- struct{}{}:
		default:
		}
	}
	if s.gate != nil {
		<-s.gate
	}
	s.mu.Lock()
	s.data.Write(p)
	s.mu.Unlock()
	return nil
}

func (s *testSink) SendExit(code int) error {
	select {
	case s.exitCh <- code:
	default:
	}
	return nil
}

func (s *testSink) SendError(message string) error {
	select {
	case s.errCh <- message:
	default:
	}
	return nil
}

func (s *testSink) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.data.String()
}

func (s *testSink) waitData(t *testing.T, want string, timeout time.Duration) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for {
		if bytes.Contains([]byte(s.String()), []byte(want)) {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("timeout waiting for %q; got %q", want, s.String())
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func (s *testSink) waitExit(t *testing.T, timeout time.Duration) int {
	t.Helper()
	select {
	case code := <-s.exitCh:
		return code
	case <-time.After(timeout):
		t.Fatalf("timeout waiting for exit frame; got %q", s.String())
		return 0
	}
}

func TestLocalSessionEchoResizeAndExit(t *testing.T) {
	mgr := NewManager("/bin/sh")
	defer mgr.CloseAll()

	info, err := mgr.CreateLocal(DefaultCols, DefaultRows)
	if err != nil {
		t.Fatalf("CreateLocal: %v", err)
	}
	if info.Kind != KindLocal || info.PID <= 0 {
		t.Fatalf("unexpected info: %+v", info)
	}
	if info.Cols != DefaultCols || info.Rows != DefaultRows {
		t.Fatalf("initial size = %dx%d, want %dx%d", info.Cols, info.Rows, DefaultCols, DefaultRows)
	}
	if mgr.Count() != 1 {
		t.Fatalf("Count() = %d, want 1", mgr.Count())
	}

	sess, ok := mgr.Get(info.ID)
	if !ok {
		t.Fatalf("Get(%q) not found", info.ID)
	}
	sink := newTestSink()
	sess.Attach(sink)
	defer sess.Detach(sink)

	if err := sess.WriteInput([]byte("printf '\\nSESSION_%s\\n' ECHO_OK\n")); err != nil {
		t.Fatalf("WriteInput: %v", err)
	}
	sink.waitData(t, "SESSION_ECHO_OK", 5*time.Second)

	if err := sess.Resize(100, 30); err != nil {
		t.Fatalf("Resize: %v", err)
	}
	if got := sess.Info(); got.Cols != 100 || got.Rows != 30 {
		t.Fatalf("after resize info = %dx%d, want 100x30", got.Cols, got.Rows)
	}
	if err := sess.Resize(0, 30); !errors.Is(err, ErrInvalidSize) {
		t.Fatalf("Resize(0,30) error = %v, want ErrInvalidSize", err)
	}
	if err := sess.Resize(MaxCols+1, 30); !errors.Is(err, ErrInvalidSize) {
		t.Fatalf("Resize(too wide) error = %v, want ErrInvalidSize", err)
	}

	if err := sess.WriteInput([]byte("exit 7\n")); err != nil {
		t.Fatalf("WriteInput(exit): %v", err)
	}
	if code := sink.waitExit(t, 5*time.Second); code != 7 {
		t.Fatalf("exit code = %d, want 7", code)
	}

	if err := mgr.Close(info.ID); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if _, ok := mgr.Get(info.ID); ok {
		t.Fatalf("session still registered after Close")
	}
	if err := mgr.Close(info.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("second Close error = %v, want ErrNotFound", err)
	}
}

func TestAttachAfterExitSendsExitFrame(t *testing.T) {
	mgr := NewManager("/usr/bin/true")
	defer mgr.CloseAll()

	info, err := mgr.CreateLocal(80, 24)
	if err != nil {
		t.Fatalf("CreateLocal: %v", err)
	}
	sess, ok := mgr.Get(info.ID)
	if !ok {
		t.Fatalf("Get(%q) not found", info.ID)
	}

	// 等进程与输出泵彻底结束，再 Attach，验证补发 Exit 帧。
	select {
	case <-sess.pumpDone:
	case <-time.After(5 * time.Second):
		t.Fatal("timeout waiting for pumpDone")
	}

	sink := newTestSink()
	sess.Attach(sink)
	if code := sink.waitExit(t, 2*time.Second); code != 0 {
		t.Fatalf("exit code = %d, want 0", code)
	}
}

func TestCloseKillsRunningSession(t *testing.T) {
	mgr := NewManager("/bin/sh")

	info, err := mgr.CreateLocal(80, 24)
	if err != nil {
		t.Fatalf("CreateLocal: %v", err)
	}
	sess, _ := mgr.Get(info.ID)
	sink := newTestSink()
	sess.Attach(sink)

	if err := mgr.Close(info.ID); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if code := sink.waitExit(t, 5*time.Second); code != -1 {
		t.Fatalf("exit code = %d, want -1 (killed by signal)", code)
	}
	if mgr.Count() != 0 {
		t.Fatalf("Count() = %d, want 0", mgr.Count())
	}
}

func TestBackpressureBoundedAndCloseDoesNotBlock(t *testing.T) {
	mgr := NewManager("/usr/bin/yes")

	info, err := mgr.CreateLocal(80, 24)
	if err != nil {
		t.Fatalf("CreateLocal: %v", err)
	}
	sess, _ := mgr.Get(info.ID)

	gate := make(chan struct{})
	sink := newTestSink()
	sink.gate = gate
	sink.entered = make(chan struct{}, 1)
	sess.Attach(sink)

	// 等输出泵进入第一次（阻塞的）SendData。
	select {
	case <-sink.entered:
	case <-time.After(5 * time.Second):
		t.Fatal("terminal produced no output")
	}

	// 队列应被填满且不再增长（读取循环被背压阻塞）。
	deadline := time.Now().Add(3 * time.Second)
	for len(sess.outCh) < cap(sess.outCh) {
		if time.Now().After(deadline) {
			t.Fatalf("output queue len = %d, want cap %d", len(sess.outCh), cap(sess.outCh))
		}
		time.Sleep(10 * time.Millisecond)
	}
	time.Sleep(100 * time.Millisecond)
	if got := len(sess.outCh); got != cap(sess.outCh) {
		t.Fatalf("output queue len = %d, want bounded at %d", got, cap(sess.outCh))
	}

	// 即使 Sink 阻塞，Close 也必须立即返回，不能等待输出泵。
	start := time.Now()
	if err := mgr.Close(info.ID); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if elapsed := time.Since(start); elapsed > time.Second {
		t.Fatalf("Close blocked for %v", elapsed)
	}

	// 放开阻塞后，会话最终把缓冲输出冲掉并发送 Exit 帧。
	close(gate)
	if code := sink.waitExit(t, 5*time.Second); code != -1 {
		t.Fatalf("exit code = %d, want -1", code)
	}
}

func TestManagerUnknownAndInvalidSize(t *testing.T) {
	mgr := NewManager("/bin/sh")
	defer mgr.CloseAll()

	if _, ok := mgr.Get("missing"); ok {
		t.Fatal("Get(missing) = true, want false")
	}
	if err := mgr.Close("missing"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("Close(missing) error = %v, want ErrNotFound", err)
	}
	if _, err := mgr.CreateLocal(0, 24); !errors.Is(err, ErrInvalidSize) {
		t.Fatalf("CreateLocal(0,24) error = %v, want ErrInvalidSize", err)
	}
	if _, err := mgr.CreateLocal(80, MaxRows+1); !errors.Is(err, ErrInvalidSize) {
		t.Fatalf("CreateLocal(80,too tall) error = %v, want ErrInvalidSize", err)
	}

	empty := NewManager("")
	if _, err := empty.CreateLocal(80, 24); err == nil {
		t.Fatal("CreateLocal with empty shell path succeeded, want error")
	}
}

func TestCloseAll(t *testing.T) {
	mgr := NewManager("/bin/sh")

	info1, err := mgr.CreateLocal(80, 24)
	if err != nil {
		t.Fatalf("CreateLocal #1: %v", err)
	}
	info2, err := mgr.CreateLocal(80, 24)
	if err != nil {
		t.Fatalf("CreateLocal #2: %v", err)
	}
	sess1, _ := mgr.Get(info1.ID)
	sess2, _ := mgr.Get(info2.ID)
	if mgr.Count() != 2 {
		t.Fatalf("Count() = %d, want 2", mgr.Count())
	}
	mgr.CloseAll()
	if mgr.Count() != 0 {
		t.Fatalf("Count() after CloseAll = %d, want 0", mgr.Count())
	}
	// CloseAll 返回前应已等待 waitLoop 回收 PTY 子进程并关闭 exitCh。
	for i, sess := range []*Session{sess1, sess2} {
		select {
		case <-sess.exitCh:
		default:
			t.Fatalf("session #%d exitCh not closed when CloseAll returned", i+1)
		}
	}
}
