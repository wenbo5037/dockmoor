package session

import (
	"bytes"
	"errors"
	"net"
	"strings"
	"sync"
	"testing"
	"time"

	"dockmoor/core/internal/telnet"
)

type telnetTestServer struct {
	ln       net.Listener
	port     int
	accepted chan net.Conn
	mu       sync.Mutex
	conn     net.Conn
	buf      bytes.Buffer
	readDone chan struct{}
}

func startTelnetTestServer(t *testing.T) *telnetTestServer {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	srv := &telnetTestServer{
		ln:       ln,
		port:     ln.Addr().(*net.TCPAddr).Port,
		accepted: make(chan net.Conn, 1),
		readDone: make(chan struct{}),
	}
	go func() {
		conn, err := ln.Accept()
		if err != nil {
			close(srv.readDone)
			return
		}
		srv.mu.Lock()
		srv.conn = conn
		srv.mu.Unlock()
		srv.accepted <- conn
		buf := make([]byte, 4096)
		for {
			n, err := conn.Read(buf)
			if n > 0 {
				srv.mu.Lock()
				srv.buf.Write(buf[:n])
				srv.mu.Unlock()
			}
			if err != nil {
				close(srv.readDone)
				return
			}
		}
	}()
	t.Cleanup(func() {
		_ = ln.Close()
		srv.mu.Lock()
		c := srv.conn
		srv.mu.Unlock()
		if c != nil {
			_ = c.Close()
		}
	})
	return srv
}

func (s *telnetTestServer) waitConn(t *testing.T) net.Conn {
	t.Helper()
	select {
	case c := <-s.accepted:
		return c
	case <-time.After(2 * time.Second):
		t.Fatal("timeout waiting for telnet client connection")
		return nil
	}
}

func (s *telnetTestServer) write(t *testing.T, p []byte) {
	t.Helper()
	c := s.waitConnOnce(t)
	if _, err := c.Write(p); err != nil {
		t.Fatalf("server write: %v", err)
	}
}

func (s *telnetTestServer) waitConnOnce(t *testing.T) net.Conn {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		s.mu.Lock()
		c := s.conn
		s.mu.Unlock()
		if c != nil {
			return c
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatal("telnet server conn not accepted")
	return nil
}

func (s *telnetTestServer) waitContains(t *testing.T, want []byte, timeout time.Duration) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for {
		s.mu.Lock()
		got := append([]byte(nil), s.buf.Bytes()...)
		s.mu.Unlock()
		if bytes.Contains(got, want) {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("timeout waiting for %x; got %x", want, got)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestCreateTelnetSessionStreamsNegotiationInputAndResize(t *testing.T) {
	srv := startTelnetTestServer(t)
	mgr := NewManager("/bin/sh")
	mgr.SetTelnetOpener(telnet.NewManager())
	t.Cleanup(mgr.CloseAll)

	info, err := mgr.CreateTelnet(telnet.Config{Host: " 127.0.0.1 ", Port: srv.port}, 100, 30)
	if err != nil {
		t.Fatalf("CreateTelnet: %v", err)
	}
	if info.Kind != KindTelnet || info.State != StateConnecting || info.PID != 0 || info.Cols != 100 || info.Rows != 30 {
		t.Fatalf("initial telnet info = %+v", info)
	}
	_ = srv.waitConn(t)
	sess, ok := mgr.Get(info.ID)
	if !ok {
		t.Fatalf("session %s not registered", info.ID)
	}
	sink := newTestSink()
	sess.Attach(sink)

	deadline := time.Now().Add(2 * time.Second)
	for sess.Info().State != StateRunning && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if got := sess.Info(); got.State != StateRunning || got.Kind != KindTelnet {
		t.Fatalf("telnet info after connect = %+v", got)
	}

	// 服务器发起协商 + 数据：ECHO/SGA 接受，未知选项拒绝，NAWS/TTYPE 接受。
	banner := []byte{
		255, 251, 1, // WILL ECHO
		255, 251, 3, // WILL SGA
		255, 251, 99, // WILL 99 -> DONT 99
		255, 253, 31, // DO NAWS
		255, 253, 24, // DO TTYPE
		255, 250, 24, 1, 255, 240, // SB TTYPE SEND
		'H', 'E', 'L', 'L', 'O', '\r', '\n',
	}
	srv.write(t, banner)
	sink.waitData(t, "HELLO\r\n", 2*time.Second)

	// 客户端应回应 DO ECHO/DO SGA/DONT 99/WILL NAWS(100x30)/WILL TTYPE/TTYPE IS。
	srv.waitContains(t, []byte{255, 253, 1, 255, 253, 3, 255, 254, 99}, 2*time.Second)
	srv.waitContains(t, []byte{255, 251, 31, 255, 250, 31, 0, 100, 0, 30, 255, 240}, 2*time.Second)
	srv.waitContains(t, append(append([]byte{255, 251, 24, 255, 250, 24, 0}, []byte(telnet.DefaultTerminalType)...), 255, 240), 2*time.Second)

	// 终端输入：字面 0xFF 必须转义为 IAC IAC。
	if err := sess.WriteInput([]byte{'a', 'b', 'c', 0xFF, '\r'}); err != nil {
		t.Fatalf("WriteInput: %v", err)
	}
	srv.waitContains(t, []byte{'a', 'b', 'c', 255, 255, '\r'}, 2*time.Second)

	// Resize：已协商 NAWS，应发送新的窗口尺寸。
	if err := sess.Resize(120, 40); err != nil {
		t.Fatalf("Resize: %v", err)
	}
	srv.waitContains(t, []byte{255, 250, 31, 0, 120, 0, 40, 255, 240}, 2*time.Second)

	// 服务器继续输出。
	srv.write(t, []byte("PONG\r\n"))
	sink.waitData(t, "PONG\r\n", 2*time.Second)

	// 关闭会话：TCP 连接关闭，Exit(0)，内核会话计数清零。
	if err := mgr.Close(info.ID); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if code := sink.waitExit(t, 2*time.Second); code != 0 {
		t.Fatalf("telnet exit code = %d, want 0", code)
	}
	select {
	case <-srv.readDone:
	case <-time.After(2 * time.Second):
		t.Fatal("server did not observe client disconnect")
	}
	if mgr.Count() != 0 {
		t.Fatalf("session count = %d, want 0", mgr.Count())
	}
	sess.Close()
}

func TestCreateTelnetSessionConnectFailureAndValidation(t *testing.T) {
	mgr := NewManager("/bin/sh")
	t.Cleanup(mgr.CloseAll)

	// 未注入 opener：返回 ErrTelnetUnavailable。
	if _, err := mgr.CreateTelnet(telnet.Config{Host: "127.0.0.1"}, 80, 24); !errors.Is(err, ErrTelnetUnavailable) {
		t.Fatalf("CreateTelnet without opener error = %v, want ErrTelnetUnavailable", err)
	}
	mgr.SetTelnetOpener(telnet.NewManager())

	if _, err := mgr.CreateTelnet(telnet.Config{Host: "bad host"}, 80, 24); !errors.Is(err, telnet.ErrInvalidConfig) {
		t.Fatalf("invalid target error = %v, want ErrInvalidConfig", err)
	}
	if _, err := mgr.CreateTelnet(telnet.Config{Host: "127.0.0.1", Port: 70000}, 80, 24); !errors.Is(err, telnet.ErrInvalidConfig) {
		t.Fatalf("invalid port error = %v, want ErrInvalidConfig", err)
	}
	if _, err := mgr.CreateTelnet(telnet.Config{Host: "127.0.0.1"}, 0, 24); !errors.Is(err, ErrInvalidSize) {
		t.Fatalf("invalid size error = %v, want ErrInvalidSize", err)
	}

	// 取得空闲端口后关闭监听，模拟连接被拒绝。
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	port := ln.Addr().(*net.TCPAddr).Port
	_ = ln.Close()

	info, err := mgr.CreateTelnet(telnet.Config{Host: "127.0.0.1", Port: port}, 80, 24)
	if err != nil {
		t.Fatalf("CreateTelnet closed port: %v", err)
	}
	if info.State != StateConnecting {
		t.Fatalf("closed port initial state = %s, want connecting", info.State)
	}
	sess, _ := mgr.Get(info.ID)
	sink := newTestSink()
	sess.Attach(sink)
	if code := sink.waitExit(t, 3*time.Second); code != -1 {
		t.Fatalf("connect failure exit code = %d, want -1", code)
	}
	select {
	case msg := <-sink.errCh:
		if !strings.Contains(msg, "telnet: connect") {
			t.Fatalf("connect failure error = %q", msg)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("connect failure did not send Error frame")
	}
	got := sess.Info()
	if got.State != StateFailed || !strings.Contains(got.Error, "telnet: connect") {
		t.Fatalf("failed telnet info = %+v", got)
	}
	if err := mgr.Close(info.ID); err != nil {
		t.Fatalf("Close failed telnet: %v", err)
	}
	if mgr.Count() != 0 {
		t.Fatalf("session count after failed close = %d, want 0", mgr.Count())
	}
}
