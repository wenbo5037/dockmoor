//go:build !windows

package session

import (
	"bytes"
	"errors"
	"io"
	"strings"
	"sync"
	"testing"
	"time"

	"dockmoor/core/internal/serial"
)

type sessionFakeSerialPort struct {
	mu       sync.Mutex
	writes   bytes.Buffer
	writeErr error
	readCh   chan []byte
	readErr  chan error
	closed   chan struct{}
	closeOne sync.Once
}

func newSessionFakeSerialPort() *sessionFakeSerialPort {
	return &sessionFakeSerialPort{
		readCh:  make(chan []byte, 8),
		readErr: make(chan error, 1),
		closed:  make(chan struct{}),
	}
}

func (f *sessionFakeSerialPort) Read(p []byte) (int, error) {
	select {
	case <-f.closed:
		return 0, io.EOF
	case data := <-f.readCh:
		return copy(p, data), nil
	case err := <-f.readErr:
		return 0, err
	}
}

func (f *sessionFakeSerialPort) Write(p []byte) (int, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.writeErr != nil {
		return 0, f.writeErr
	}
	return f.writes.Write(p)
}

func (f *sessionFakeSerialPort) Close() error {
	f.closeOne.Do(func() { close(f.closed) })
	return nil
}

func (f *sessionFakeSerialPort) written() string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.writes.String()
}

type sessionFakeSerialBackend struct {
	mu       sync.Mutex
	ports    []string
	openErr  error
	opens    []serial.Config
	last     *sessionFakeSerialPort
	closed   chan struct{}
	closeOne sync.Once
}

func (f *sessionFakeSerialBackend) ListPorts() ([]string, error) {
	return append([]string(nil), f.ports...), nil
}

func (f *sessionFakeSerialBackend) Open(cfg serial.Config) (serial.Port, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.opens = append(f.opens, cfg)
	if f.openErr != nil {
		return nil, f.openErr
	}
	fp := newSessionFakeSerialPort()
	f.last = fp
	return fp, nil
}

func (f *sessionFakeSerialBackend) lastPort(t *testing.T) *sessionFakeSerialPort {
	t.Helper()
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.last == nil {
		t.Fatal("no serial port opened")
	}
	return f.last
}

func TestCreateSerialSessionStreamsReadWriteResizeClose(t *testing.T) {
	backend := &sessionFakeSerialBackend{}
	serialMgr, err := serial.NewManagerWithBackend(backend)
	if err != nil {
		t.Fatalf("NewManagerWithBackend: %v", err)
	}
	mgr := NewManager("/bin/sh")
	mgr.SetSerialOpener(serialMgr)
	t.Cleanup(mgr.CloseAll)

	info, err := mgr.CreateSerial(serial.Config{Port: "  fake-port  "}, 100, 30)
	if err != nil {
		t.Fatalf("CreateSerial: %v", err)
	}
	if info.Kind != KindSerial || info.State != StateRunning || info.PID != 0 || info.Cols != 100 || info.Rows != 30 {
		t.Fatalf("serial info = %+v", info)
	}
	backend.mu.Lock()
	opens := append([]serial.Config(nil), backend.opens...)
	backend.mu.Unlock()
	if len(opens) != 1 || opens[0].Port != "fake-port" || opens[0].BaudRate != serial.DefaultBaudRate ||
		opens[0].DataBits != serial.DefaultDataBits || opens[0].Parity != serial.DefaultParity ||
		opens[0].StopBits != serial.DefaultStopBits || opens[0].FlowControl != serial.DefaultFlowControl {
		t.Fatalf("opened config = %+v", opens)
	}
	fp := backend.lastPort(t)

	sess, ok := mgr.Get(info.ID)
	if !ok {
		t.Fatalf("session %s not registered", info.ID)
	}
	sink := newTestSink()
	sess.Attach(sink)

	// 终端输入帧 → 串口写。
	if err := sess.WriteInput([]byte("AT+INFO\r")); err != nil {
		t.Fatalf("WriteInput: %v", err)
	}
	deadline := time.Now().Add(2 * time.Second)
	for fp.written() != "AT+INFO\r" && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	if got := fp.written(); got != "AT+INFO\r" {
		t.Fatalf("serial write = %q", got)
	}

	// 串口读 → 终端输出帧（Sink）。
	fp.readCh <- []byte("OK\r\n")
	sink.waitData(t, "OK\r\n", 2*time.Second)

	// resize 对串口为空操作，仅更新会话记录的尺寸。
	if err := sess.Resize(120, 40); err != nil {
		t.Fatalf("Resize: %v", err)
	}
	if got := sess.Info(); got.Cols != 120 || got.Rows != 40 {
		t.Fatalf("resized info = %+v", got)
	}

	// 关闭会话 → 串口关闭、会话状态 exited、退出码 0。
	if err := mgr.Close(info.ID); err != nil {
		t.Fatalf("Close: %v", err)
	}
	select {
	case code := <-sink.exitCh:
		if code != 0 {
			t.Fatalf("serial exit code = %d, want 0", code)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timeout waiting serial session exit")
	}
	select {
	case <-fp.closed:
	default:
		t.Fatal("serial port was not closed with session")
	}
	if got := sess.Info(); got.State != StateExited {
		t.Fatalf("state after close = %s, want exited", got.State)
	}
	if mgr.Count() != 0 {
		t.Fatalf("session count = %d, want 0", mgr.Count())
	}
}

func TestCreateSerialSessionIOErrorExits(t *testing.T) {
	backend := &sessionFakeSerialBackend{}
	serialMgr, _ := serial.NewManagerWithBackend(backend)
	mgr := NewManager("/bin/sh")
	mgr.SetSerialOpener(serialMgr)
	t.Cleanup(mgr.CloseAll)

	info, err := mgr.CreateSerial(serial.Config{Port: "fake-port"}, 80, 24)
	if err != nil {
		t.Fatalf("CreateSerial: %v", err)
	}
	fp := backend.lastPort(t)
	sess, _ := mgr.Get(info.ID)
	sink := newTestSink()
	sess.Attach(sink)

	fp.readErr <- errors.New("device unplugged")
	select {
	case code := <-sink.exitCh:
		if code != -1 {
			t.Fatalf("exit code after I/O error = %d, want -1", code)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timeout waiting I/O error session exit")
	}
	select {
	case msg := <-sink.errCh:
		if !strings.Contains(msg, "fake-port") || !strings.Contains(msg, "device unplugged") {
			t.Fatalf("disconnect error message = %q, want port and cause", msg)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("serial disconnect did not send an Error frame before Exit")
	}
	got := sess.Info()
	if got.State != StateFailed {
		t.Fatalf("state after I/O error = %s, want failed", got.State)
	}
	if !strings.Contains(got.Error, "fake-port") || !strings.Contains(got.Error, "device unplugged") {
		t.Fatalf("info error after I/O error = %q", got.Error)
	}
	if err := mgr.Close(info.ID); err != nil {
		t.Fatalf("Close after I/O error: %v", err)
	}
	if mgr.Count() != 0 {
		t.Fatalf("session count after disconnect cleanup = %d, want 0", mgr.Count())
	}
}

func TestCreateSerialSessionWriteErrorMarksFailed(t *testing.T) {
	backend := &sessionFakeSerialBackend{}
	serialMgr, _ := serial.NewManagerWithBackend(backend)
	mgr := NewManager("/bin/sh")
	mgr.SetSerialOpener(serialMgr)
	t.Cleanup(mgr.CloseAll)

	info, err := mgr.CreateSerial(serial.Config{Port: "fake-write-port"}, 80, 24)
	if err != nil {
		t.Fatalf("CreateSerial: %v", err)
	}
	fp := backend.lastPort(t)
	fp.mu.Lock()
	fp.writeErr = errors.New("write failed: device unplugged")
	fp.mu.Unlock()
	sess, _ := mgr.Get(info.ID)
	sink := newTestSink()
	sess.Attach(sink)

	if err := sess.WriteInput([]byte("AT")); err == nil {
		t.Fatal("WriteInput error = nil, want I/O error")
	}
	select {
	case code := <-sink.exitCh:
		if code != -1 {
			t.Fatalf("exit code after write error = %d, want -1", code)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timeout waiting write-error session exit")
	}
	select {
	case msg := <-sink.errCh:
		if !strings.Contains(msg, "fake-write-port") || !strings.Contains(msg, "write failed") {
			t.Fatalf("write disconnect error message = %q", msg)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("write disconnect did not send an Error frame")
	}
	if got := sess.Info(); got.State != StateFailed || !strings.Contains(got.Error, "write failed") {
		t.Fatalf("info after write error = %+v", got)
	}
}

func TestCreateSerialErrorsDoNotRegisterSession(t *testing.T) {
	backend := &sessionFakeSerialBackend{}
	serialMgr, _ := serial.NewManagerWithBackend(backend)
	mgr := NewManager("/bin/sh")
	t.Cleanup(mgr.CloseAll)

	if _, err := mgr.CreateSerial(serial.Config{Port: "fake"}, 80, 24); !errors.Is(err, ErrSerialUnavailable) {
		t.Fatalf("without opener error = %v, want ErrSerialUnavailable", err)
	}
	mgr.SetSerialOpener(serialMgr)

	if _, err := mgr.CreateSerial(serial.Config{Port: ""}, 80, 24); !errors.Is(err, serial.ErrInvalidConfig) {
		t.Fatalf("invalid config error = %v, want ErrInvalidConfig", err)
	}
	if _, err := mgr.CreateSerial(serial.Config{Port: "fake"}, 0, 24); !errors.Is(err, ErrInvalidSize) {
		t.Fatalf("invalid size error = %v, want ErrInvalidSize", err)
	}
	backend.openErr = errors.New("permission denied")
	if _, err := mgr.CreateSerial(serial.Config{Port: "fake"}, 80, 24); !errors.Is(err, serial.ErrOpenFailed) {
		t.Fatalf("open failure error = %v, want ErrOpenFailed", err)
	}
	if mgr.Count() != 0 {
		t.Fatalf("failed CreateSerial registered %d sessions", mgr.Count())
	}
}
