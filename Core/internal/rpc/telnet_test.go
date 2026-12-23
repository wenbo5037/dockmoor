package rpc

import (
	"bytes"
	"encoding/binary"
	"net"
	"strings"
	"sync"
	"testing"
	"time"

	"dockmoor/core/internal/session"
	"dockmoor/core/internal/telnet"
)

type rpcTelnetServer struct {
	ln       net.Listener
	port     int
	accepted chan net.Conn
	mu       sync.Mutex
	conn     net.Conn
	buf      bytes.Buffer
	readDone chan struct{}
}

func startRPCTelnetServer(t *testing.T) *rpcTelnetServer {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	srv := &rpcTelnetServer{
		ln:       ln,
		port:     ln.Addr().(*net.TCPAddr).Port,
		accepted: make(chan net.Conn, 4),
		readDone: make(chan struct{}, 1),
	}
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			srv.mu.Lock()
			srv.conn = conn
			srv.mu.Unlock()
			srv.accepted <- conn
			go func(c net.Conn) {
				buf := make([]byte, 4096)
				for {
					n, err := c.Read(buf)
					if n > 0 {
						srv.mu.Lock()
						srv.buf.Write(buf[:n])
						srv.mu.Unlock()
					}
					if err != nil {
						select {
						case srv.readDone <- struct{}{}:
						default:
						}
						return
					}
				}
			}(conn)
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

func (s *rpcTelnetServer) waitConn(t *testing.T) net.Conn {
	t.Helper()
	select {
	case c := <-s.accepted:
		return c
	case <-time.After(2 * time.Second):
		t.Fatal("timeout waiting for telnet connection")
		return nil
	}
}

func (s *rpcTelnetServer) waitContains(t *testing.T, want []byte, timeout time.Duration) {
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

func newTelnetRPCServer(t *testing.T) (*testServer, *Client, *session.Manager) {
	t.Helper()
	mgr := session.NewManager("/bin/sh")
	mgr.SetTelnetOpener(telnet.NewManager())
	t.Cleanup(mgr.CloseAll)
	ts := startTestServerWith(t, func(srv *Server) {
		srv.sessions = mgr
	})
	return ts, handshakeTestClient(t, ts.sock), mgr
}

func waitTelnetSessionState(t *testing.T, client *Client, id string, want session.State, timeout time.Duration) session.Info {
	t.Helper()
	deadline := time.Now().Add(timeout)
	var last session.Info
	for time.Now().Before(deadline) {
		if err := client.Call(MethodSessionGet, SessionGetParams{SessionID: id}, &last); err != nil {
			t.Fatalf("session.get: %v", err)
		}
		if last.State == want {
			return last
		}
		if last.State == session.StateFailed && want == session.StateRunning {
			t.Fatalf("telnet session failed while waiting for running: %+v", last)
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("timeout waiting for session %s state %s; last=%+v", id, want, last)
	return last
}

func TestTelnetDisabledByDefaultAndExplicitOptIn(t *testing.T) {
	srv := startRPCTelnetServer(t)
	ts, client, mgr := newTelnetRPCServer(t)

	var status TelnetStatusResult
	if err := client.Call(MethodTelnetStatus, nil, &status); err != nil {
		t.Fatalf("telnet.status: %v", err)
	}
	if status.Enabled {
		t.Fatal("Telnet must be disabled by default")
	}

	// 默认关闭：创建会话必须被拒绝且不应发起 TCP 连接。
	requireRPCError(t, client.Call(MethodSessionCreate, SessionCreateParams{
		Kind: "telnet", Target: "127.0.0.1", Port: srv.port,
	}, nil), CodeTelnetDisabled)
	select {
	case c := <-srv.accepted:
		_ = c.Close()
		t.Fatal("disabled Telnet must not dial remote host")
	case <-time.After(100 * time.Millisecond):
	}

	// 开启必须显式提供 enabled=true 与 confirmInsecure=true。
	requireRPCError(t, client.Call(MethodTelnetSetEnabled, map[string]any{}, nil), CodeInvalidParams)
	requireRPCError(t, client.Call(MethodTelnetSetEnabled, map[string]any{"enabled": true}, nil), CodeInvalidParams)
	requireRPCError(t, client.Call(MethodTelnetSetEnabled, map[string]any{"enabled": true, "confirmInsecure": false}, nil), CodeInvalidParams)
	if err := client.Call(MethodTelnetSetEnabled, map[string]any{"enabled": true, "confirmInsecure": true}, &status); err != nil {
		t.Fatalf("telnet.setEnabled true: %v", err)
	}
	if !status.Enabled {
		t.Fatal("telnet.setEnabled true did not report enabled")
	}
	status.Enabled = false
	if err := client.Call(MethodTelnetStatus, nil, &status); err != nil || !status.Enabled {
		t.Fatalf("telnet.status after enable = %+v, %v", status, err)
	}

	// 参数校验：非法目标/端口/尺寸返回 -32602，不走网络。
	for _, params := range []SessionCreateParams{
		{Kind: "telnet", Target: ""},
		{Kind: "telnet", Target: "bad host"},
		{Kind: "telnet", Target: "127.0.0.1", Port: 70000},
		{Kind: "telnet", Target: "127.0.0.1", Port: -1},
		{Kind: "telnet", Target: "127.0.0.1", Cols: 1001},
		{Kind: "telnet", Target: "127.0.0.1", Rows: 1001},
	} {
		requireRPCError(t, client.Call(MethodSessionCreate, params, nil), CodeInvalidParams)
	}

	var info session.Info
	if err := client.Call(MethodSessionCreate, SessionCreateParams{
		Kind: "telnet", Target: " 127.0.0.1 ", Port: srv.port, Cols: 100, Rows: 30,
	}, &info); err != nil {
		t.Fatalf("session.create telnet: %v", err)
	}
	if info.ID == "" || info.Kind != session.KindTelnet || info.Cols != 100 || info.Rows != 30 {
		t.Fatalf("telnet create info = %+v", info)
	}
	conn := srv.waitConn(t)
	running := waitTelnetSessionState(t, client, info.ID, session.StateRunning, 2*time.Second)
	if running.Kind != session.KindTelnet || running.PID != 0 {
		t.Fatalf("running telnet info = %+v", running)
	}

	stream := dialStream(t, ts.sock)
	stream.writeFrame(t, FrameAttach, []byte(info.ID))

	// 服务器协商 + 数据：输出应剥离 IAC 指令并交给终端流。
	banner := []byte{
		255, 251, 1, 255, 251, 3, 255, 251, 99,
		255, 253, 31, 255, 253, 24, 255, 250, 24, 1, 255, 240,
		'R', 'D', 'Y', '\r', '\n',
	}
	if _, err := conn.Write(banner); err != nil {
		t.Fatalf("server write banner: %v", err)
	}
	if payload := stream.readUntil(t, FrameData, 2*time.Second); string(payload) != "RDY\r\n" {
		t.Fatalf("telnet data frame = %q", payload)
	}
	srv.waitContains(t, []byte{255, 253, 1, 255, 253, 3, 255, 254, 99}, 2*time.Second)
	srv.waitContains(t, []byte{255, 251, 31, 255, 250, 31, 0, 100, 0, 30, 255, 240}, 2*time.Second)

	// 终端输入帧 → 远端 TCP；0xFF 被转义。
	stream.writeFrame(t, FrameInput, []byte{'o', 'k', 0xFF, '\r'})
	srv.waitContains(t, []byte{'o', 'k', 255, 255, '\r'}, 2*time.Second)

	// session.resize → NAWS 子协商。
	var okRes OKResult
	if err := client.Call(MethodSessionResize, SessionResizeParams{SessionID: info.ID, Cols: 120, Rows: 40}, &okRes); err != nil || !okRes.OK {
		t.Fatalf("session.resize telnet = (%+v,%v)", okRes, err)
	}
	srv.waitContains(t, []byte{255, 250, 31, 0, 120, 0, 40, 255, 240}, 2*time.Second)

	// 关闭显式开关：仅禁止新会话，已建立会话不受影响。
	if err := client.Call(MethodTelnetSetEnabled, map[string]any{"enabled": false}, &status); err != nil || status.Enabled {
		t.Fatalf("telnet.setEnabled false = (%+v,%v)", status, err)
	}
	requireRPCError(t, client.Call(MethodSessionCreate, SessionCreateParams{
		Kind: "telnet", Target: "127.0.0.1", Port: srv.port,
	}, nil), CodeTelnetDisabled)
	if got := waitTelnetSessionState(t, client, info.ID, session.StateRunning, time.Second); got.State != session.StateRunning {
		t.Fatalf("existing telnet session state after disable = %+v", got)
	}

	// 关闭会话 → Exit(0) 且内核会话计数清零。
	if err := client.Call(MethodSessionClose, SessionCloseParams{SessionID: info.ID}, &okRes); err != nil || !okRes.OK {
		t.Fatalf("session.close telnet = (%+v,%v)", okRes, err)
	}
	exitPayload := stream.readUntil(t, FrameExit, 2*time.Second)
	if len(exitPayload) != 4 || int32(binary.BigEndian.Uint32(exitPayload)) != 0 {
		t.Fatalf("telnet exit payload = %x, want 0", exitPayload)
	}
	select {
	case <-srv.readDone:
	case <-time.After(2 * time.Second):
		t.Fatal("server did not observe client disconnect")
	}
	requireRPCError(t, client.Call(MethodSessionGet, SessionGetParams{SessionID: info.ID}, nil), CodeSessionNotFound)
	if mgr.Count() != 0 {
		t.Fatalf("session count = %d, want 0", mgr.Count())
	}
}

func TestTelnetConnectFailureRPC(t *testing.T) {
	ts, client, mgr := newTelnetRPCServer(t)
	var status TelnetStatusResult
	if err := client.Call(MethodTelnetSetEnabled, map[string]any{"enabled": true, "confirmInsecure": true}, &status); err != nil {
		t.Fatalf("enable telnet: %v", err)
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	port := ln.Addr().(*net.TCPAddr).Port
	_ = ln.Close()

	var info session.Info
	if err := client.Call(MethodSessionCreate, SessionCreateParams{
		Kind: "telnet", Target: "127.0.0.1", Port: port,
	}, &info); err != nil {
		t.Fatalf("session.create closed port: %v", err)
	}
	stream := dialStream(t, ts.sock)
	stream.writeFrame(t, FrameAttach, []byte(info.ID))

	errPayload := stream.readUntil(t, FrameError, 3*time.Second)
	if !strings.Contains(string(errPayload), "telnet: connect") {
		t.Fatalf("connect failure error frame = %q", errPayload)
	}
	exitPayload := stream.readUntil(t, FrameExit, 2*time.Second)
	if len(exitPayload) != 4 || int32(binary.BigEndian.Uint32(exitPayload)) != -1 {
		t.Fatalf("connect failure exit payload = %x, want -1", exitPayload)
	}
	failed := waitTelnetSessionState(t, client, info.ID, session.StateFailed, 2*time.Second)
	if !strings.Contains(failed.Error, "telnet: connect") {
		t.Fatalf("failed telnet info error = %q", failed.Error)
	}
	if err := client.CloseSession(info.ID); err != nil {
		t.Fatalf("close failed telnet: %v", err)
	}
	if mgr.Count() != 0 {
		t.Fatalf("session count = %d, want 0", mgr.Count())
	}
}
