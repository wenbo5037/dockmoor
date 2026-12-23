package rpc

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net"
	"testing"
	"time"
)

type testAddr string

func (a testAddr) Network() string { return "test" }
func (a testAddr) String() string  { return string(a) }

// recordingConn 记录写回调期间的写截止时间与调用结束后的截止时间。
type recordingConn struct {
	lastDeadline        time.Time
	deadlineDuringWrite time.Time
	wrote               []byte
	writeErr            error
}

func (c *recordingConn) Read([]byte) (int, error) { return 0, io.EOF }
func (c *recordingConn) Write(p []byte) (int, error) {
	c.deadlineDuringWrite = c.lastDeadline
	c.wrote = append(c.wrote, p...)
	if c.writeErr != nil {
		return 0, c.writeErr
	}
	return len(p), nil
}
func (c *recordingConn) Close() error                       { return nil }
func (c *recordingConn) LocalAddr() net.Addr                { return testAddr("local") }
func (c *recordingConn) RemoteAddr() net.Addr               { return testAddr("remote") }
func (c *recordingConn) SetDeadline(time.Time) error        { return nil }
func (c *recordingConn) SetReadDeadline(time.Time) error    { return nil }
func (c *recordingConn) SetWriteDeadline(t time.Time) error { c.lastDeadline = t; return nil }

func TestWriteControlResponseSetsAndClearsDeadline(t *testing.T) {
	conn := &recordingConn{}
	before := time.Now()
	resp := resultResponse(json.RawMessage("1"), map[string]string{"ok": "yes"})
	if err := writeControlResponse(conn, resp); err != nil {
		t.Fatalf("writeControlResponse: %v", err)
	}
	if conn.deadlineDuringWrite.IsZero() {
		t.Fatal("write happened without a write deadline")
	}
	if conn.deadlineDuringWrite.Before(before) || conn.deadlineDuringWrite.After(time.Now().Add(controlWriteTimeout+time.Second)) {
		t.Fatalf("unexpected write deadline: %v", conn.deadlineDuringWrite)
	}
	if !conn.lastDeadline.IsZero() {
		t.Fatalf("write deadline not cleared after response: %v", conn.lastDeadline)
	}
	if !bytes.Contains(conn.wrote, []byte(`"result"`)) {
		t.Fatalf("response not written: %q", conn.wrote)
	}
}

func TestWriteControlResponseClearsDeadlineOnError(t *testing.T) {
	conn := &recordingConn{writeErr: errors.New("blocked")}
	err := writeControlResponse(conn, resultResponse(json.RawMessage("1"), map[string]string{"ok": "no"}))
	if err == nil {
		t.Fatal("expected write error")
	}
	if conn.deadlineDuringWrite.IsZero() {
		t.Fatal("write error path did not set deadline before writing")
	}
	if !conn.lastDeadline.IsZero() {
		t.Fatalf("write deadline not cleared after error: %v", conn.lastDeadline)
	}
}

func TestTrackConnEnforcesLimit(t *testing.T) {
	s := &Server{
		closed:         make(chan struct{}),
		conns:          make(map[net.Conn]struct{}),
		logger:         log.New(io.Discard, "", 0),
		maxConnections: 2,
	}
	c1, p1 := net.Pipe()
	defer p1.Close()
	c2, p2 := net.Pipe()
	defer p2.Close()
	c3, p3 := net.Pipe()
	defer p3.Close()
	defer c1.Close()
	defer c2.Close()
	defer c3.Close()

	if !s.trackConn(c1) || !s.trackConn(c2) {
		t.Fatal("first two connections should be tracked")
	}
	if s.trackConn(c3) {
		t.Fatal("third connection should be rejected at limit 2")
	}
	s.untrackConn(c1)
	if !s.trackConn(c3) {
		t.Fatal("connection should be accepted after another connection leaves")
	}
}

func TestNewServerSetsDefaultConnectionLimit(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("Listen: %v", err)
	}
	defer ln.Close()
	srv, err := NewServer(Config{Listener: ln, Logger: log.New(io.Discard, "", 0)})
	if err != nil {
		t.Fatalf("NewServer: %v", err)
	}
	if srv.maxConnections != defaultMaxConnections {
		t.Fatalf("maxConnections = %d, want %d", srv.maxConnections, defaultMaxConnections)
	}
}

func TestServerRejectsConnectionsOverLimit(t *testing.T) {
	ts := startTestServerWith(t, func(s *Server) { s.maxConnections = 2 })
	first, err := Dial(ts.sock)
	if err != nil {
		t.Fatalf("Dial first: %v", err)
	}
	defer first.Close()
	if _, err := first.Handshake("t", "0.1.0"); err != nil {
		t.Fatalf("Handshake first: %v", err)
	}
	second, err := Dial(ts.sock)
	if err != nil {
		t.Fatalf("Dial second: %v", err)
	}
	defer second.Close()
	if _, err := second.Handshake("t", "0.1.0"); err != nil {
		t.Fatalf("Handshake second: %v", err)
	}
	third, err := Dial(ts.sock)
	if err != nil {
		// 达到上限后服务端关闭新连接；Dial 本身在 backlog 内可能先成功再失败。
		return
	}
	defer third.Close()
	if _, err := third.Ping(); err == nil {
		t.Fatal("third connection unexpectedly served a request")
	}
}

func TestControlConnectionFirstMessageTimeout(t *testing.T) {
	ts := startTestServerWith(t, func(s *Server) { s.firstMessageTimeout = 150 * time.Millisecond })
	conn, err := net.Dial("unix", ts.sock)
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	defer conn.Close()
	// 只发送 '{'，不发送完整 JSON 行：服务端应在首消息超时后关闭连接。
	if _, err := conn.Write([]byte("{")); err != nil {
		t.Fatalf("write partial request: %v", err)
	}
	_ = conn.SetReadDeadline(time.Now().Add(2 * time.Second))
	buf := make([]byte, 256)
	for {
		_, err = conn.Read(buf)
		if err != nil {
			break
		}
	}
	if netErr, ok := err.(net.Error); ok && netErr.Timeout() {
		t.Fatal("connection stayed open past first-message timeout")
	}
}

func TestStreamConnectionFirstMessageTimeout(t *testing.T) {
	ts := startTestServerWith(t, func(s *Server) { s.firstMessageTimeout = 150 * time.Millisecond })
	conn, err := net.Dial("unix", ts.sock)
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	defer conn.Close()
	// 只发送流魔数 0x00，不发送完整 8 字节帧头。
	if _, err := conn.Write([]byte{FrameMagic}); err != nil {
		t.Fatalf("write partial frame header: %v", err)
	}
	_ = conn.SetReadDeadline(time.Now().Add(2 * time.Second))
	buf := make([]byte, 256)
	for {
		_, err = conn.Read(buf)
		if err != nil {
			break
		}
	}
	if netErr, ok := err.(net.Error); ok && netErr.Timeout() {
		t.Fatal("stream connection stayed open past first-message timeout")
	}
}

func TestHandshakedConnectionSurvivesFirstMessageTimeout(t *testing.T) {
	ts := startTestServerWith(t, func(s *Server) { s.firstMessageTimeout = 100 * time.Millisecond })
	client, err := Dial(ts.sock)
	if err != nil {
		t.Fatalf("Dial: %v", err)
	}
	defer client.Close()
	if _, err := client.Handshake("t", "0.1.0"); err != nil {
		t.Fatalf("Handshake: %v", err)
	}
	// 首条消息完成后允许持久控制连接空闲超过 firstMessageTimeout。
	time.Sleep(250 * time.Millisecond)
	ping, err := client.Ping()
	if err != nil {
		t.Fatalf("Ping after idle: %v", err)
	}
	if !ping.Pong {
		t.Fatal("Ping after idle returned pong=false")
	}
}
