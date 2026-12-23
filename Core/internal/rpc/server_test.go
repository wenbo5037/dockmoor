package rpc

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net"
	"os"
	"path/filepath"
	"testing"
	"time"

	"dockmoor/core/internal/platform"
)

type testServer struct {
	srv     *Server
	sock    string
	stopped chan struct{}
	err     error
}

func startTestServer(t *testing.T) *testServer {
	t.Helper()
	return startTestServerWith(t, func(*Server) {})
}

func startTestServerWith(t *testing.T, configure func(*Server)) *testServer {
	t.Helper()
	// /tmp 下的短目录，避免超过 Unix socket 路径上限。
	dir, err := os.MkdirTemp("/tmp", "dockmoor-rpc-")
	if err != nil {
		t.Fatalf("MkdirTemp: %v", err)
	}
	t.Cleanup(func() {
		_ = os.RemoveAll(dir)
	})
	sock := filepath.Join(dir, SocketFileName)
	ln, err := platform.ListenIPC(sock)
	if err != nil {
		t.Fatalf("ListenIPC: %v", err)
	}
	srv, err := NewServer(Config{
		Listener:    ln,
		Logger:      log.New(io.Discard, "", 0),
		CoreVersion: "test-1.0",
	})
	if err != nil {
		ln.Close()
		t.Fatalf("NewServer: %v", err)
	}
	configure(srv)

	ts := &testServer{srv: srv, sock: sock, stopped: make(chan struct{})}
	go func() {
		ts.err = srv.Serve()
		close(ts.stopped)
	}()
	t.Cleanup(func() {
		_ = srv.Close()
		select {
		case <-ts.stopped:
		case <-time.After(3 * time.Second):
			t.Errorf("server did not stop in time")
		}
	})
	return ts
}

func (ts *testServer) waitStopped(t *testing.T) error {
	t.Helper()
	select {
	case <-ts.stopped:
		return ts.err
	case <-time.After(3 * time.Second):
		t.Fatal("server did not stop in time")
		return nil
	}
}

func requireRPCError(t *testing.T, err error, wantCode int) {
	t.Helper()
	if err == nil {
		t.Fatalf("expected RPC error code %d, got nil", wantCode)
	}
	var rpcErr *RPCError
	if !errors.As(err, &rpcErr) {
		t.Fatalf("expected *RPCError code %d, got %T: %v", wantCode, err, err)
	}
	if rpcErr.Code != wantCode {
		t.Fatalf("RPC error code = %d (%s), want %d", rpcErr.Code, rpcErr.Message, wantCode)
	}
}

func TestHandshakePingShutdown(t *testing.T) {
	ts := startTestServer(t)

	client, err := Dial(ts.sock)
	if err != nil {
		t.Fatalf("Dial: %v", err)
	}
	defer client.Close()

	// 握手前 ping 必须被拒绝。
	_, err = client.Ping()
	requireRPCError(t, err, CodeHandshakeRequired)

	hs, err := client.Handshake("dockmoord-test", "0.1.0")
	if err != nil {
		t.Fatalf("Handshake: %v", err)
	}
	if hs.ProtocolVersion != ProtocolVersion {
		t.Fatalf("ProtocolVersion = %d, want %d", hs.ProtocolVersion, ProtocolVersion)
	}
	if hs.CoreVersion != "test-1.0" {
		t.Fatalf("CoreVersion = %q, want %q", hs.CoreVersion, "test-1.0")
	}
	if hs.Platform != platform.System().Name() {
		t.Fatalf("Platform = %q, want %q", hs.Platform, platform.System().Name())
	}
	if hs.PID != os.Getpid() {
		t.Fatalf("PID = %d, want %d", hs.PID, os.Getpid())
	}

	ping, err := client.Ping()
	if err != nil {
		t.Fatalf("Ping: %v", err)
	}
	if !ping.Pong || ping.CoreVersion != "test-1.0" || ping.UptimeMs < 0 {
		t.Fatalf("unexpected ping result: %+v", ping)
	}

	if err := client.Shutdown(); err != nil {
		t.Fatalf("Shutdown: %v", err)
	}
	if err := ts.waitStopped(t); err != nil {
		t.Fatalf("Serve() returned error after shutdown: %v", err)
	}
	if _, err := Dial(ts.sock); err == nil {
		t.Fatal("Dial after shutdown succeeded, want error")
	}
}

func TestHandshakeUnsupportedVersion(t *testing.T) {
	ts := startTestServer(t)
	client, err := Dial(ts.sock)
	if err != nil {
		t.Fatalf("Dial: %v", err)
	}
	defer client.Close()

	var res HandshakeResult
	err = client.Call(MethodHandshake, HandshakeParams{ProtocolVersion: 999, Client: "t"}, &res)
	requireRPCError(t, err, CodeUnsupportedVersion)

	// 版本不匹配的握手不能使连接进入已握手状态。
	_, err = client.Ping()
	requireRPCError(t, err, CodeHandshakeRequired)

	if _, err := client.Handshake("t", "0.1.0"); err != nil {
		t.Fatalf("Handshake with correct version: %v", err)
	}
	if _, err := client.Ping(); err != nil {
		t.Fatalf("Ping after handshake: %v", err)
	}
}

func TestUnknownMethodAfterHandshake(t *testing.T) {
	ts := startTestServer(t)
	client, err := Dial(ts.sock)
	if err != nil {
		t.Fatalf("Dial: %v", err)
	}
	defer client.Close()

	if _, err := client.Handshake("t", "0.1.0"); err != nil {
		t.Fatalf("Handshake: %v", err)
	}
	err = client.Call("no.such.method", nil, nil)
	requireRPCError(t, err, CodeMethodNotFound)
}

func TestMalformedRequestsDoNotKillConnection(t *testing.T) {
	ts := startTestServer(t)
	conn, err := net.Dial("unix", ts.sock)
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(5 * time.Second))

	exchange := func(req string) Response {
		t.Helper()
		if _, err := conn.Write([]byte(req + "\n")); err != nil {
			t.Fatalf("write %q: %v", req, err)
		}
		var buf bytes.Buffer
		tmp := make([]byte, 1)
		for {
			n, readErr := conn.Read(tmp)
			if n > 0 {
				buf.Write(tmp[:n])
				if tmp[0] == '\n' {
					break
				}
			}
			if readErr != nil {
				t.Fatalf("read response for %q: %v", req, readErr)
			}
		}
		var resp Response
		if err := json.Unmarshal(bytes.TrimSpace(buf.Bytes()), &resp); err != nil {
			t.Fatalf("decode response %q: %v", buf.String(), err)
		}
		return resp
	}

	cases := []struct {
		name     string
		req      string
		wantCode int
	}{
		{"非 JSON", "not-json", CodeParseError},
		{"非对象", "[]", CodeInvalidRequest},
		{"缺 method", `{"jsonrpc":"2.0","id":7}`, CodeInvalidRequest},
		{"错误 jsonrpc 版本", `{"jsonrpc":"1.0","id":8,"method":"ping"}`, CodeInvalidRequest},
		{"握手前调用 ping", `{"jsonrpc":"2.0","id":9,"method":"ping"}`, CodeHandshakeRequired},
	}
	for _, tc := range cases {
		resp := exchange(tc.req)
		if resp.Error == nil {
			t.Fatalf("%s: expected error %d, got result %+v", tc.name, tc.wantCode, resp.Result)
		}
		if resp.Error.Code != tc.wantCode {
			t.Fatalf("%s: error code = %d, want %d", tc.name, resp.Error.Code, tc.wantCode)
		}
		if resp.JSONRPC != "2.0" {
			t.Fatalf("%s: jsonrpc = %q, want 2.0", tc.name, resp.JSONRPC)
		}
	}

	// 连接在多次错误后仍然可用。
	resp := exchange(`{"jsonrpc":"2.0","id":10,"method":"handshake","params":{"protocolVersion":1,"client":"raw"}}`)
	if resp.Error != nil {
		t.Fatalf("handshake after malformed requests failed: %v", resp.Error)
	}
	resp = exchange(`{"jsonrpc":"2.0","id":11,"method":"ping"}`)
	if resp.Error != nil {
		t.Fatalf("ping after handshake failed: %v", resp.Error)
	}
}

func TestNotificationGetsNoResponse(t *testing.T) {
	ts := startTestServer(t)
	conn, err := net.Dial("unix", ts.sock)
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	defer conn.Close()

	// 无 id 的 ping 是通知：服务端不应回复任何内容。
	if _, err := conn.Write([]byte(`{"jsonrpc":"2.0","method":"ping"}` + "\n")); err != nil {
		t.Fatalf("write: %v", err)
	}
	_ = conn.SetReadDeadline(time.Now().Add(200 * time.Millisecond))
	buf := make([]byte, 64)
	if n, err := conn.Read(buf); err == nil {
		t.Fatalf("notification got response: %q", buf[:n])
	}
}

func TestRejectsForeignUID(t *testing.T) {
	ts := startTestServerWith(t, func(s *Server) {
		s.allowedUID = uint32(os.Getuid()) + 1
	})

	conn, err := net.Dial("unix", ts.sock)
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(2 * time.Second))

	if _, err := conn.Write([]byte(`{"jsonrpc":"2.0","id":1,"method":"handshake","params":{"protocolVersion":1}}` + "\n")); err != nil {
		// 服务端可能在握手请求写出前就已关闭连接（EPIPE），这同样说明异 UID 被拒绝。
		return
	}
	buf := make([]byte, 128)
	if n, err := conn.Read(buf); err == nil {
		t.Fatalf("connection from disallowed uid got response: %q", buf[:n])
	}
}

func TestOversizedMessageIsRejected(t *testing.T) {
	ts := startTestServerWith(t, func(s *Server) {
		s.maxLineBytes = 256
	})

	conn, err := net.Dial("unix", ts.sock)
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(2 * time.Second))

	big := append(bytes.Repeat([]byte("a"), 1024), '\n')
	if _, err := conn.Write(big); err != nil {
		t.Fatalf("write oversized: %v", err)
	}
	buf := make([]byte, 512)
	n, err := conn.Read(buf)
	if err == nil {
		var resp Response
		if jsonErr := json.Unmarshal(bytes.TrimSpace(buf[:n]), &resp); jsonErr != nil {
			t.Fatalf("decode response %q: %v", buf[:n], jsonErr)
		}
		if resp.Error == nil || resp.Error.Code != CodeMessageTooLarge {
			t.Fatalf("expected CodeMessageTooLarge, got %+v", resp.Error)
		}
	}
	// 无论读到错误响应还是连接被关闭，后续读取都必须失败（连接不再可用）。
	if _, err := conn.Read(buf); err == nil {
		t.Fatal("connection still readable after oversized message")
	}
}
