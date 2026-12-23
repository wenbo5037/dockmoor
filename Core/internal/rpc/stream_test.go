package rpc

import (
	"bufio"
	"bytes"
	"encoding/binary"
	"errors"
	"io"
	"net"
	"strings"
	"testing"
	"time"

	"dockmoor/core/internal/session"
)

func withSessions(t *testing.T, shell string) func(*Server) {
	t.Helper()
	return func(srv *Server) {
		mgr := session.NewManager(shell)
		t.Cleanup(mgr.CloseAll)
		srv.sessions = mgr
	}
}

func TestEncodeDecodeFrame(t *testing.T) {
	payloads := [][]byte{
		{},
		[]byte("hello"),
		{0x00, 0x01, 0x02, 0xFF, 0x00},
		bytes.Repeat([]byte{0xAB}, 4096),
	}
	for _, payload := range payloads {
		frame, err := EncodeFrame(FrameData, payload)
		if err != nil {
			t.Fatalf("EncodeFrame(%d bytes): %v", len(payload), err)
		}
		if len(frame) != FrameHeaderSize+len(payload) {
			t.Fatalf("frame length = %d, want %d", len(frame), FrameHeaderSize+len(payload))
		}
		if frame[0] != FrameMagic || FrameType(frame[1]) != FrameData {
			t.Fatalf("unexpected header: %x", frame[:4])
		}
		if got := binary.BigEndian.Uint32(frame[4:8]); int(got) != len(payload) {
			t.Fatalf("length field = %d, want %d", got, len(payload))
		}

		typ, got, err := ReadFrame(bytes.NewReader(frame))
		if err != nil {
			t.Fatalf("ReadFrame: %v", err)
		}
		if typ != FrameData || !bytes.Equal(got, payload) {
			t.Fatalf("roundtrip mismatch: type=%v payload=%x", typ, got)
		}
	}

	// 超过单帧上限。
	if _, err := EncodeFrame(FrameData, make([]byte, MaxFramePayload+1)); !errors.Is(err, ErrFrameTooLarge) {
		t.Fatalf("oversize encode error = %v, want ErrFrameTooLarge", err)
	}
	// 最大负载可以编码。
	if _, err := EncodeFrame(FrameData, make([]byte, MaxFramePayload)); err != nil {
		t.Fatalf("max payload encode: %v", err)
	}
}

func TestReadFrameRejectsInvalidInput(t *testing.T) {
	// 错误 magic。
	bad := make([]byte, FrameHeaderSize)
	bad[0] = '{'
	if _, _, err := ReadFrame(bytes.NewReader(bad)); !errors.Is(err, ErrFrameMagic) {
		t.Fatalf("bad magic error = %v, want ErrFrameMagic", err)
	}

	// 声明的长度超过上限：在分配负载前就拒绝。
	oversized := make([]byte, FrameHeaderSize)
	oversized[0] = FrameMagic
	oversized[1] = byte(FrameData)
	binary.BigEndian.PutUint32(oversized[4:8], MaxFramePayload+1)
	if _, _, err := ReadFrame(bytes.NewReader(oversized)); !errors.Is(err, ErrFrameTooLarge) {
		t.Fatalf("oversized frame error = %v, want ErrFrameTooLarge", err)
	}

	// 帧头或负载被截断。
	valid, _ := EncodeFrame(FrameData, []byte("abcdef"))
	if _, _, err := ReadFrame(bytes.NewReader(valid[:3])); !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Fatalf("truncated header error = %v, want ErrUnexpectedEOF", err)
	}
	if _, _, err := ReadFrame(bytes.NewReader(valid[:len(valid)-2])); !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Fatalf("truncated payload error = %v, want ErrUnexpectedEOF", err)
	}
}

func TestResizeAndExitPayloadCodec(t *testing.T) {
	payload := encodeResizePayload(120, 40)
	if len(payload) != 4 {
		t.Fatalf("resize payload length = %d, want 4", len(payload))
	}
	cols, rows, err := decodeResizePayload(payload)
	if err != nil || cols != 120 || rows != 40 {
		t.Fatalf("decodeResizePayload = (%d,%d,%v), want (120,40,nil)", cols, rows, err)
	}
	if _, _, err := decodeResizePayload(payload[:3]); !errors.Is(err, ErrFrameMalformed) {
		t.Fatalf("short resize payload error = %v, want ErrFrameMalformed", err)
	}

	for _, code := range []int{0, 7, -1, 255} {
		decoded, err := decodeExitPayload(encodeExitPayload(code))
		if err != nil || decoded != code {
			t.Fatalf("exit code roundtrip = (%d,%v), want (%d,nil)", decoded, err, code)
		}
	}
	if _, err := decodeExitPayload([]byte{1, 2}); !errors.Is(err, ErrFrameMalformed) {
		t.Fatalf("short exit payload error = %v, want ErrFrameMalformed", err)
	}
}

func TestSessionRPCRequiresHandshake(t *testing.T) {
	ts := startTestServerWith(t, withSessions(t, "/bin/sh"))
	client, err := Dial(ts.sock)
	if err != nil {
		t.Fatalf("Dial: %v", err)
	}
	defer client.Close()

	_, err = client.CreateLocalSession(80, 24)
	var rpcErr *RPCError
	if !errors.As(err, &rpcErr) || rpcErr.Code != CodeHandshakeRequired {
		t.Fatalf("session.create before handshake error = %v, want code %d", err, CodeHandshakeRequired)
	}
}

func TestSessionCreateResizeCloseRPC(t *testing.T) {
	ts := startTestServerWith(t, withSessions(t, "/bin/sh"))
	client, err := Dial(ts.sock)
	if err != nil {
		t.Fatalf("Dial: %v", err)
	}
	defer client.Close()
	if _, err := client.Handshake("test", "1.0"); err != nil {
		t.Fatalf("Handshake: %v", err)
	}

	// 0 尺寸使用默认值。
	info, err := client.CreateLocalSession(0, 0)
	if err != nil {
		t.Fatalf("CreateLocalSession: %v", err)
	}
	if info.ID == "" || info.Kind != session.KindLocal || info.PID <= 0 {
		t.Fatalf("unexpected session info: %+v", info)
	}
	if info.Cols != session.DefaultCols || info.Rows != session.DefaultRows {
		t.Fatalf("default size = %dx%d, want %dx%d", info.Cols, info.Rows, session.DefaultCols, session.DefaultRows)
	}

	var rpcErr *RPCError
	// 非法尺寸。
	if _, err := client.CreateLocalSession(session.MaxCols+1, 24); !errors.As(err, &rpcErr) || rpcErr.Code != CodeInvalidParams {
		t.Fatalf("oversized create error = %v, want invalid params", err)
	}
	// 不支持的会话类型。
	if _, err := client.CreateSession(SessionCreateParams{Kind: "bogus"}); !errors.As(err, &rpcErr) || rpcErr.Code != CodeInvalidParams {
		t.Fatalf("unsupported kind error = %v, want invalid params", err)
	}
	// 未注入 SSH 解析器时，ssh 会话返回内部错误。
	if _, err := client.CreateSession(SessionCreateParams{Kind: "ssh", Target: "host.example"}); !errors.As(err, &rpcErr) || rpcErr.Code != CodeInternalError {
		t.Fatalf("ssh without resolver error = %v, want internal error", err)
	}
	// 参数类型错误。
	if err := client.Call(MethodSessionCreate, map[string]any{"cols": "wide"}, nil); !errors.As(err, &rpcErr) || rpcErr.Code != CodeInvalidParams {
		t.Fatalf("bad params type error = %v, want invalid params", err)
	}

	// 调整尺寸。
	if err := client.ResizeSession(info.ID, 120, 40); err != nil {
		t.Fatalf("ResizeSession: %v", err)
	}
	sess, ok := ts.srv.sessions.Get(info.ID)
	if !ok {
		t.Fatalf("session %q not registered", info.ID)
	}
	if got := sess.Info(); got.Cols != 120 || got.Rows != 40 {
		t.Fatalf("size after resize = %dx%d, want 120x40", got.Cols, got.Rows)
	}
	if err := client.ResizeSession(info.ID, 0, 40); !errors.As(err, &rpcErr) || rpcErr.Code != CodeInvalidParams {
		t.Fatalf("resize invalid error = %v, want invalid params", err)
	}
	if err := client.ResizeSession("missing", 80, 24); !errors.As(err, &rpcErr) || rpcErr.Code != CodeSessionNotFound {
		t.Fatalf("resize missing error = %v, want session not found", err)
	}

	// 关闭会话，二次关闭返回 not found。
	if err := client.CloseSession(info.ID); err != nil {
		t.Fatalf("CloseSession: %v", err)
	}
	if err := client.CloseSession(info.ID); !errors.As(err, &rpcErr) || rpcErr.Code != CodeSessionNotFound {
		t.Fatalf("second close error = %v, want session not found", err)
	}
	if err := client.ResizeSession(info.ID, 80, 24); !errors.As(err, &rpcErr) || rpcErr.Code != CodeSessionNotFound {
		t.Fatalf("resize closed session error = %v, want session not found", err)
	}
}

func TestSessionMethodsUnavailableWithoutManager(t *testing.T) {
	ts := startTestServer(t) // 不注入会话管理器
	client, err := Dial(ts.sock)
	if err != nil {
		t.Fatalf("Dial: %v", err)
	}
	defer client.Close()
	if _, err := client.Handshake("test", "1.0"); err != nil {
		t.Fatalf("Handshake: %v", err)
	}
	_, err = client.CreateLocalSession(80, 24)
	var rpcErr *RPCError
	if !errors.As(err, &rpcErr) || rpcErr.Code != CodeInternalError {
		t.Fatalf("create without manager error = %v, want internal error", err)
	}
}

// streamConn 是测试用的终端流客户端封装。
type streamConn struct {
	conn   net.Conn
	reader *bufio.Reader
}

func dialStream(t *testing.T, sock string) *streamConn {
	t.Helper()
	conn, err := net.DialTimeout("unix", sock, 3*time.Second)
	if err != nil {
		t.Fatalf("dial stream: %v", err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	return &streamConn{conn: conn, reader: bufio.NewReader(conn)}
}

func (s *streamConn) writeFrame(t *testing.T, typ FrameType, payload []byte) {
	t.Helper()
	frame, err := EncodeFrame(typ, payload)
	if err != nil {
		t.Fatalf("EncodeFrame(%s): %v", typ, err)
	}
	_ = s.conn.SetWriteDeadline(time.Now().Add(3 * time.Second))
	if _, err := s.conn.Write(frame); err != nil {
		t.Fatalf("write %s frame: %v", typ, err)
	}
}

func (s *streamConn) readFrame(t *testing.T, timeout time.Duration) (FrameType, []byte) {
	t.Helper()
	_ = s.conn.SetReadDeadline(time.Now().Add(timeout))
	typ, payload, err := ReadFrame(s.reader)
	if err != nil {
		t.Fatalf("ReadFrame: %v", err)
	}
	return typ, payload
}

func (s *streamConn) readUntil(t *testing.T, want FrameType, timeout time.Duration) []byte {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for {
		remaining := time.Until(deadline)
		if remaining <= 0 {
			t.Fatalf("timeout waiting for %s frame", want)
		}
		typ, payload := s.readFrame(t, remaining)
		if typ == want {
			return payload
		}
		if typ == FrameError {
			t.Fatalf("unexpected error frame while waiting for %s: %s", want, payload)
		}
	}
}

func TestTerminalStreamInputOutputResizeExit(t *testing.T) {
	ts := startTestServerWith(t, withSessions(t, "/bin/sh"))
	client, err := Dial(ts.sock)
	if err != nil {
		t.Fatalf("Dial: %v", err)
	}
	defer client.Close()
	if _, err := client.Handshake("test", "1.0"); err != nil {
		t.Fatalf("Handshake: %v", err)
	}
	info, err := client.CreateLocalSession(80, 24)
	if err != nil {
		t.Fatalf("CreateLocalSession: %v", err)
	}
	defer func() { _ = client.CloseSession(info.ID) }()

	stream := dialStream(t, ts.sock)
	stream.writeFrame(t, FrameAttach, []byte(info.ID))

	// 键盘输入 → PTY → 输出帧。
	stream.writeFrame(t, FrameInput, []byte("printf '\\nSTREAM_%s\\n' OK\n"))
	var output bytes.Buffer
	for !strings.Contains(output.String(), "STREAM_OK") {
		typ, payload := stream.readFrame(t, 5*time.Second)
		switch typ {
		case FrameData:
			output.Write(payload)
		case FrameError:
			t.Fatalf("error frame: %s", payload)
		default:
			t.Fatalf("unexpected frame %s while waiting for output", typ)
		}
	}

	// Resize 帧更新会话尺寸。
	stream.writeFrame(t, FrameResize, encodeResizePayload(100, 30))
	sess, _ := ts.srv.sessions.Get(info.ID)
	deadline := time.Now().Add(3 * time.Second)
	for {
		if got := sess.Info(); got.Cols == 100 && got.Rows == 30 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("resize not applied, info=%+v", sess.Info())
		}
		time.Sleep(10 * time.Millisecond)
	}

	// 退出 shell → Exit 帧携带真实退出码。
	stream.writeFrame(t, FrameInput, []byte("exit 3\n"))
	payload := stream.readUntil(t, FrameExit, 5*time.Second)
	code, err := decodeExitPayload(payload)
	if err != nil || code != 3 {
		t.Fatalf("exit code = (%d,%v), want (3,nil)", code, err)
	}
}

func TestTerminalStreamProtocolErrors(t *testing.T) {
	ts := startTestServerWith(t, withSessions(t, "/bin/sh"))

	// 首帧不是 Attach。
	s1 := dialStream(t, ts.sock)
	s1.writeFrame(t, FrameInput, []byte("x"))
	if typ, payload := s1.readFrame(t, 3*time.Second); typ != FrameError || !strings.Contains(string(payload), "attach") {
		t.Fatalf("non-attach first frame reply = (%s, %q), want error about attach", typ, payload)
	}

	// Attach 不存在的会话。
	s2 := dialStream(t, ts.sock)
	s2.writeFrame(t, FrameAttach, []byte("missing"))
	if typ, payload := s2.readFrame(t, 3*time.Second); typ != FrameError || !strings.Contains(string(payload), "unknown session") {
		t.Fatalf("attach missing reply = (%s, %q), want unknown session error", typ, payload)
	}

	// 已附着会话收到畸形 Resize：返回 Error，但连接仍可用。
	client, err := Dial(ts.sock)
	if err != nil {
		t.Fatalf("Dial: %v", err)
	}
	defer client.Close()
	if _, err := client.Handshake("test", "1.0"); err != nil {
		t.Fatalf("Handshake: %v", err)
	}
	info, err := client.CreateLocalSession(80, 24)
	if err != nil {
		t.Fatalf("CreateLocalSession: %v", err)
	}
	defer func() { _ = client.CloseSession(info.ID) }()

	s3 := dialStream(t, ts.sock)
	s3.writeFrame(t, FrameAttach, []byte(info.ID))
	s3.writeFrame(t, FrameResize, []byte{1, 2})
	// 已附着的 shell 可能同时输出提示符，跳过 Data 帧等待 Error 帧。
	s3ErrDeadline := time.Now().Add(3 * time.Second)
	for {
		typ, payload := s3.readFrame(t, time.Until(s3ErrDeadline))
		if typ == FrameData {
			continue
		}
		if typ != FrameError || !strings.Contains(string(payload), "resize payload") {
			t.Fatalf("malformed resize reply = (%s, %q), want resize payload error", typ, payload)
		}
		break
	}
	// 连接未断开：后续合法 Resize 仍生效。
	s3.writeFrame(t, FrameResize, encodeResizePayload(90, 25))
	sess, _ := ts.srv.sessions.Get(info.ID)
	deadline := time.Now().Add(3 * time.Second)
	for {
		if got := sess.Info(); got.Cols == 90 && got.Rows == 25 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("resize after error not applied, info=%+v", sess.Info())
		}
		time.Sleep(10 * time.Millisecond)
	}
}
