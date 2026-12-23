package rpc

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"net"
	"os"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"dockmoor/core/internal/credentials"
	"dockmoor/core/internal/rdp"
	"dockmoor/core/internal/session"
)

func TestRDPFrameBeginCodecAndValidation(t *testing.T) {
	update := rdp.FrameUpdate{
		FrameWidth: 8, FrameHeight: 6, Stride: 32,
		Sequence: 42, X: 1, Y: 2, Width: 3, Height: 2,
		FullFrame: false, TimestampNs: 123456789,
		Pixels: bytes.Repeat([]byte{0xAB}, 3*2*4),
	}
	payload := encodeRDPBegin(update)
	if len(payload) != RDPBeginPayloadSize {
		t.Fatalf("begin payload length = %d, want %d", len(payload), RDPBeginPayloadSize)
	}
	if _, err := decodeRDPBegin(payload[:RDPBeginPayloadSize-1]); !errors.Is(err, ErrRDPFrameMalformed) {
		t.Fatalf("short begin payload error = %v, want ErrRDPFrameMalformed", err)
	}
	header, err := decodeRDPBegin(payload)
	if err != nil {
		t.Fatalf("decodeRDPBegin: %v", err)
	}
	if header.Sequence != update.Sequence || header.TimestampNs != update.TimestampNs ||
		header.FrameWidth != 8 || header.FrameHeight != 6 || header.Stride != 32 ||
		header.X != 1 || header.Y != 2 || header.Width != 3 || header.Height != 2 ||
		header.TotalBytes != 24 || header.FullFrame {
		t.Fatalf("decoded header = %+v", header)
	}

	badCases := map[string]func([]byte){
		"reserved nonzero":   func(b []byte) { b[50] = 1 },
		"zero frame size":    func(b []byte) { b[16] = 0; b[17] = 0; b[18] = 0; b[19] = 0 },
		"oversized width":    func(b []byte) { b[16], b[17], b[18], b[19] = 0, 0, 0x1E, 0x01 }, // 7681
		"small stride":       func(b []byte) { b[27] = 16 },
		"rect outside frame": func(b []byte) { b[35] = 5 },
		"wrong total bytes":  func(b []byte) { b[47] = 23 },
	}
	for name, mutate := range badCases {
		casePayload := append([]byte(nil), payload...)
		mutate(casePayload)
		if _, err := decodeRDPBegin(casePayload); !errors.Is(err, ErrRDPFrameMalformed) && !errors.Is(err, ErrRDPFrameUnsupported) {
			t.Fatalf("%s: decode error = %v", name, err)
		}
	}

	if err := validateRDPFrameUpdate(update); err != nil {
		t.Fatalf("valid update rejected: %v", err)
	}
	badUpdate := update
	badUpdate.Pixels = update.Pixels[:len(update.Pixels)-1]
	if err := validateRDPFrameUpdate(badUpdate); err == nil {
		t.Fatal("short pixels should be rejected")
	}
	badUpdate = update
	badUpdate.X = 7
	if err := validateRDPFrameUpdate(badUpdate); err == nil {
		t.Fatal("out-of-bounds rect should be rejected")
	}
}

func TestRDPInputEncoding(t *testing.T) {
	key, err := encodeRDPInputKey(rdp.KeyEvent{Scancode: 0x1E, Down: true, Extended: true})
	if err != nil {
		t.Fatalf("encodeRDPInputKey: %v", err)
	}
	if !bytes.Equal(key, []byte{rdpInputKey, 0x1E, 3, 0, 0, 0, 0, 0}) {
		t.Fatalf("key payload = %v", key)
	}
	if _, err := encodeRDPInputKey(rdp.KeyEvent{Scancode: 0}); err == nil {
		t.Fatal("zero scancode should be rejected")
	}

	unicode, err := encodeRDPInputUnicode(rdp.UnicodeKeyEvent{Codepoint: 0x00E9, Down: true})
	if err != nil {
		t.Fatalf("encodeRDPInputUnicode: %v", err)
	}
	if !bytes.Equal(unicode, []byte{rdpInputUnicode, 1, 0, 0, 0x00, 0xE9, 0, 0}) {
		t.Fatalf("unicode payload = %v", unicode)
	}
	if _, err := encodeRDPInputUnicode(rdp.UnicodeKeyEvent{Codepoint: 0xD800, Down: true}); err == nil {
		t.Fatal("surrogate codepoint should be rejected")
	}

	mouse, err := encodeRDPInputMouse(rdp.MouseEvent{Action: rdp.MouseWheel, X: 0x1234, Y: 0x00FF, WheelDelta: -2})
	if err != nil {
		t.Fatalf("encodeRDPInputMouse: %v", err)
	}
	if !bytes.Equal(mouse, []byte{rdpInputMouse, rdpMouseWheel, 0xFE, 0, 0x12, 0x34, 0x00, 0xFF}) {
		t.Fatalf("mouse payload = %v", mouse)
	}
	badMouse := []rdp.MouseEvent{
		{Action: "bogus", X: 1, Y: 1},
		{Action: rdp.MouseMove, X: -1, Y: 1},
		{Action: rdp.MouseMove, X: 70000, Y: 1},
		{Action: rdp.MouseMove, X: 1, Y: 1, WheelDelta: 1},
		{Action: rdp.MouseWheel, X: 1, Y: 1, WheelDelta: 0},
		{Action: rdp.MouseWheel, X: 1, Y: 1, WheelDelta: 5},
	}
	for _, ev := range badMouse {
		if _, err := encodeRDPInputMouse(ev); err == nil {
			t.Fatalf("mouse event %+v should be rejected", ev)
		}
	}
	if err := dispatchRDPInput(nil, key); err == nil {
		t.Fatal("nil RDP session should fail input dispatch")
	}
}

func TestRDPFrameSinkChunking(t *testing.T) {
	serverConn, clientConn := net.Pipe()
	defer serverConn.Close()
	defer clientConn.Close()
	sink := &rdpFrameSink{fw: &frameWriter{conn: serverConn}}

	// 300x300 BGRA = 360,000 字节，超过单帧 256 KiB 上限，应拆为 2 个 Chunk。
	pixels := make([]byte, 300*300*4)
	for i := range pixels {
		pixels[i] = byte(i)
	}
	update := rdp.FrameUpdate{
		FrameWidth: 300, FrameHeight: 300, Stride: 1200,
		Sequence: 7, X: 0, Y: 0, Width: 300, Height: 300,
		FullFrame: true, TimestampNs: 99, Pixels: pixels,
	}
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		if err := sink.SendFrame(update); err != nil {
			t.Errorf("SendFrame: %v", err)
		}
	}()

	reader := bufio.NewReader(clientConn)
	typ, payload, err := ReadFrame(reader)
	if err != nil || typ != FrameRDPBegin {
		t.Fatalf("first frame = %s, err=%v", typ, err)
	}
	header, err := decodeRDPBegin(payload)
	if err != nil {
		t.Fatalf("decodeRDPBegin: %v", err)
	}
	if header.TotalBytes != len(pixels) || !header.FullFrame || header.Sequence != 7 {
		t.Fatalf("unexpected header: %+v", header)
	}
	var got []byte
	chunks := 0
	for len(got) < header.TotalBytes {
		typ, payload, err = ReadFrame(reader)
		if err != nil {
			t.Fatalf("read chunk: %v", err)
		}
		if typ != FrameRDPChunk {
			t.Fatalf("chunk frame type = %s, want %s", typ, FrameRDPChunk)
		}
		if len(payload) > MaxFramePayload {
			t.Fatalf("chunk length %d exceeds MaxFramePayload %d", len(payload), MaxFramePayload)
		}
		chunks++
		got = append(got, payload...)
	}
	wg.Wait()
	if chunks != 2 {
		t.Fatalf("chunk count = %d, want 2", chunks)
	}
	if !bytes.Equal(got, pixels) {
		t.Fatal("reassembled pixels differ from source")
	}

	if err := sink.SendFrame(rdp.FrameUpdate{FrameWidth: 10, FrameHeight: 10, Stride: 40, Width: 1, Height: 1, Pixels: []byte{1}}); err == nil {
		t.Fatal("invalid frame update should fail before writing")
	}
}

func TestRDPSessionCreateValidationNoHelper(t *testing.T) {
	ts := startTestServerWith(t, withSessions(t, "/bin/sh"))
	client := handshakeTestClient(t, ts.sock)

	var rpcErr *RPCError
	_, err := client.CreateSession(SessionCreateParams{Kind: "rdp", Target: "127.0.0.1", Port: 3389, User: "test"})
	if !errors.As(err, &rpcErr) || rpcErr.Code != CodeRDPFailed {
		t.Fatalf("rdp without helper error = %v, want code %d", err, CodeRDPFailed)
	}
	_, err = client.CreateSession(SessionCreateParams{Kind: "rdp", Target: "bad host", User: "test"})
	if !errors.As(err, &rpcErr) || rpcErr.Code != CodeInvalidParams {
		t.Fatalf("rdp invalid host error = %v, want invalid params", err)
	}
	_, err = client.CreateSession(SessionCreateParams{Kind: "rdp", Target: "127.0.0.1", User: "test", HostID: -1})
	if !errors.As(err, &rpcErr) || rpcErr.Code != CodeInvalidParams {
		t.Fatalf("rdp negative hostId error = %v, want invalid params", err)
	}
	for _, size := range [][2]int{{1000, 1000}, {1920, 2160}, {3840, 0}, {7680, 4320}} {
		_, err = client.CreateSession(SessionCreateParams{
			Kind: "rdp", Target: "127.0.0.1", User: "test", Width: size[0], Height: size[1],
		})
		if !errors.As(err, &rpcErr) || rpcErr.Code != CodeInvalidParams {
			t.Fatalf("rdp invalid resolution %dx%d error = %v, want invalid params", size[0], size[1], err)
		}
	}
	_, err = client.CreateSession(SessionCreateParams{
		Kind: "rdp", Target: "127.0.0.1", User: "test", Width: 3840, Height: 2160,
	})
	if !errors.As(err, &rpcErr) || rpcErr.Code != CodeRDPFailed {
		t.Fatalf("rdp 4K without helper error = %v, want code %d", err, CodeRDPFailed)
	}
	err = client.Call(MethodSessionRDPFocus, SessionRDPFocusParams{}, nil)
	if !errors.As(err, &rpcErr) || rpcErr.Code != CodeInvalidParams {
		t.Fatalf("empty rdpFocus error = %v, want invalid params", err)
	}
	err = client.Call(MethodSessionRDPFocus, SessionRDPFocusParams{SessionID: "s1"}, nil)
	if !errors.As(err, &rpcErr) || rpcErr.Code != CodeInvalidParams {
		t.Fatalf("missing focused rdpFocus error = %v, want invalid params", err)
	}
	err = client.Call(MethodSessionRDPFocus, SessionRDPFocusParams{SessionID: "missing", Focused: boolPtr(true)}, nil)
	if !errors.As(err, &rpcErr) || rpcErr.Code != CodeSessionNotFound {
		t.Fatalf("missing session rdpFocus error = %v, want session not found", err)
	}
	err = client.Call(MethodSessionRDPCertDecision, SessionRDPCertDecisionParams{}, nil)
	if !errors.As(err, &rpcErr) || rpcErr.Code != CodeInvalidParams {
		t.Fatalf("empty rdpCertDecision error = %v, want invalid params", err)
	}
	err = client.Call(MethodSessionRDPCertDecision, SessionRDPCertDecisionParams{SessionID: "s1", RequestID: 1}, nil)
	if !errors.As(err, &rpcErr) || rpcErr.Code != CodeInvalidParams {
		t.Fatalf("missing accept rdpCertDecision error = %v, want invalid params", err)
	}
	err = client.Call(MethodSessionRDPCertDecision, SessionRDPCertDecisionParams{SessionID: "missing", RequestID: 1, Accept: boolPtr(true)}, nil)
	if !errors.As(err, &rpcErr) || rpcErr.Code != CodeSessionNotFound {
		t.Fatalf("missing session rdpCertDecision error = %v, want session not found", err)
	}
	var pending SessionRDPCertPendingResult
	if err := client.Call(MethodSessionRDPCertPending, SessionRDPCertPendingParams{}, &pending); err != nil {
		t.Fatalf("rdpCertPending: %v", err)
	}
	if len(pending.Requests) != 0 {
		t.Fatalf("pending requests = %+v, want empty", pending.Requests)
	}
}

func boolPtr(v bool) *bool { return &v }

func rpcWaitRDPPending(t *testing.T, client *Client, sessionID string, timeout time.Duration) session.PendingRDPCertificate {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for {
		var result SessionRDPCertPendingResult
		if err := client.Call(MethodSessionRDPCertPending, SessionRDPCertPendingParams{SessionID: sessionID}, &result); err != nil {
			t.Fatalf("rdpCertPending: %v", err)
		}
		if len(result.Requests) > 0 {
			return result.Requests[0]
		}
		if time.Now().After(deadline) {
			t.Fatalf("timeout waiting for RDP certificate prompt; session=%q", sessionID)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func readRDPFrameUpdate(t *testing.T, stream *streamConn, timeout time.Duration) rdp.FrameUpdate {
	t.Helper()
	begin := stream.readUntil(t, FrameRDPBegin, timeout)
	header, err := decodeRDPBegin(begin)
	if err != nil {
		t.Fatalf("decodeRDPBegin: %v", err)
	}
	pixels := make([]byte, 0, header.TotalBytes)
	for len(pixels) < header.TotalBytes {
		typ, payload := stream.readFrame(t, timeout)
		if typ != FrameRDPChunk {
			t.Fatalf("expected RDP chunk, got %s (%d bytes)", typ, len(payload))
		}
		if len(payload) > MaxFramePayload {
			t.Fatalf("chunk too large: %d", len(payload))
		}
		pixels = append(pixels, payload...)
	}
	if len(pixels) != header.TotalBytes {
		t.Fatalf("reassembled bytes = %d, want %d", len(pixels), header.TotalBytes)
	}
	return rdp.FrameUpdate{
		FrameWidth: header.FrameWidth, FrameHeight: header.FrameHeight, Stride: header.Stride,
		Sequence: header.Sequence, X: header.X, Y: header.Y, Width: header.Width, Height: header.Height,
		FullFrame: header.FullFrame, TimestampNs: header.TimestampNs, Pixels: pixels,
	}
}

func TestRDPSessionRPCLocalServer(t *testing.T) {
	helperPath := os.Getenv("DOCKMOOR_RDP_HELPER")
	portText := os.Getenv("DOCKMOOR_RDP_TEST_PORT")
	if helperPath == "" || portText == "" {
		t.Skip("set DOCKMOOR_RDP_HELPER and DOCKMOOR_RDP_TEST_PORT (use Scripts/validate-rdp-session.sh)")
	}
	port, err := strconv.Atoi(portText)
	if err != nil {
		t.Fatalf("invalid DOCKMOOR_RDP_TEST_PORT: %v", err)
	}
	mgr := session.NewManager("/bin/sh")
	mgr.SetRDPHelper(helperPath)
	t.Cleanup(mgr.CloseAll)
	secrets := newFakeSecretStore()
	if err := secrets.Set(context.Background(), credentials.HostAccountFor(1, credentials.PurposeRDP), "secret"); err != nil {
		t.Fatalf("seed fake secret: %v", err)
	}
	ts := startTestServerWith(t, func(srv *Server) {
		srv.sessions = mgr
		srv.credentials = secrets
	})
	client := handshakeTestClient(t, ts.sock)

	// 1) 用户拒绝证书：会话进入 failed(certificate_rejected)。
	info, err := client.CreateSession(SessionCreateParams{
		Kind: "rdp", Target: "127.0.0.1", Port: port, User: "test", Domain: "TESTDOM", HostID: 1,
	})
	if err != nil {
		t.Fatalf("CreateSession(rdp): %v", err)
	}
	if info.Kind != session.KindRDP || info.State != session.StateConnecting || info.Width != 1920 || info.Height != 1080 {
		t.Fatalf("unexpected initial RDP info: %+v", *info)
	}
	t.Cleanup(func() { _ = client.CloseSession(info.ID) })
	pending := rpcWaitRDPPending(t, client, info.ID, 8*time.Second)
	if pending.SessionID != info.ID || pending.RequestID == 0 || pending.Fingerprint == "" ||
		pending.Host != "127.0.0.1" || pending.Port != port {
		t.Fatalf("unexpected pending certificate: %+v", pending)
	}
	// 错误 requestId 返回专用错误码。
	err = client.Call(MethodSessionRDPCertDecision, SessionRDPCertDecisionParams{
		SessionID: info.ID, RequestID: pending.RequestID + 1, Accept: boolPtr(true),
	}, nil)
	var rpcErr *RPCError
	if !errors.As(err, &rpcErr) || rpcErr.Code != CodeRDPCertRequestNotFound {
		t.Fatalf("wrong request id error = %v, want code %d", err, CodeRDPCertRequestNotFound)
	}
	if err := client.Call(MethodSessionRDPCertDecision, SessionRDPCertDecisionParams{
		SessionID: info.ID, RequestID: pending.RequestID, Accept: boolPtr(false),
	}, nil); err != nil {
		t.Fatalf("reject certificate: %v", err)
	}
	failed := rpcWaitSessionState(t, client, info.ID, session.StateFailed, 5*time.Second)
	if !strings.Contains(failed.Error, "certificate_rejected") {
		t.Fatalf("failed info error = %q, want certificate_rejected", failed.Error)
	}
	if err := client.CloseSession(info.ID); err != nil {
		t.Fatalf("close rejected session: %v", err)
	}

	// 2) 接受证书：创建流，接收首帧（Begin + 多个 Chunk）、转发键鼠输入、关闭时收到 Exit(0)。
	info, err = client.CreateSession(SessionCreateParams{
		Kind: "rdp", Target: "127.0.0.1", Port: port, User: "test", Domain: "TESTDOM", HostID: 1,
	})
	if err != nil {
		t.Fatalf("CreateSession(rdp accept): %v", err)
	}
	t.Cleanup(func() { _ = client.CloseSession(info.ID) })
	stream := dialStream(t, ts.sock)
	stream.writeFrame(t, FrameAttach, []byte(info.ID))

	pending = rpcWaitRDPPending(t, client, info.ID, 8*time.Second)
	if err := client.Call(MethodSessionRDPCertDecision, SessionRDPCertDecisionParams{
		SessionID: info.ID, RequestID: pending.RequestID, Accept: boolPtr(true),
	}, nil); err != nil {
		t.Fatalf("accept certificate: %v", err)
	}
	running := rpcWaitSessionState(t, client, info.ID, session.StateRunning, 8*time.Second)
	if running.PID <= 0 || running.Width != 1920 || running.Height != 1080 {
		t.Fatalf("unexpected running RDP info: %+v", running)
	}
	if err := client.Call(MethodSessionRDPFocus, SessionRDPFocusParams{
		SessionID: info.ID, Focused: boolPtr(false),
	}, nil); err != nil {
		t.Fatalf("rdpFocus false: %v", err)
	}
	if err := client.Call(MethodSessionRDPFocus, SessionRDPFocusParams{
		SessionID: info.ID, Focused: boolPtr(true),
	}, nil); err != nil {
		t.Fatalf("rdpFocus true: %v", err)
	}

	first := readRDPFrameUpdate(t, stream, 5*time.Second)
	if first.Sequence == 0 || !first.FullFrame || first.FrameWidth != 1920 || first.FrameHeight != 1080 ||
		first.X != 0 || first.Y != 0 || first.Width != 1920 || first.Height != 1080 ||
		len(first.Pixels) != 1920*1080*4 || first.TimestampNs == 0 {
		t.Fatalf("unexpected first RDP frame: seq=%d full=%v frame=%dx%d rect=(%d,%d %dx%d) bytes=%d",
			first.Sequence, first.FullFrame, first.FrameWidth, first.FrameHeight,
			first.X, first.Y, first.Width, first.Height, len(first.Pixels))
	}

	// 通过二进制流发送键鼠/Unicode/滚轮输入。
	keyDown, _ := encodeRDPInputKey(rdp.KeyEvent{Scancode: 0x1E, Down: true})
	keyUp, _ := encodeRDPInputKey(rdp.KeyEvent{Scancode: 0x1E, Down: false})
	unicodeDown, _ := encodeRDPInputUnicode(rdp.UnicodeKeyEvent{Codepoint: 0x00E9, Down: true})
	unicodeUp, _ := encodeRDPInputUnicode(rdp.UnicodeKeyEvent{Codepoint: 0x00E9, Down: false})
	mouseMove, _ := encodeRDPInputMouse(rdp.MouseEvent{Action: rdp.MouseMove, X: 200, Y: 150})
	mouseDown, _ := encodeRDPInputMouse(rdp.MouseEvent{Action: rdp.MouseLeftDown, X: 200, Y: 150})
	mouseUp, _ := encodeRDPInputMouse(rdp.MouseEvent{Action: rdp.MouseLeftUp, X: 200, Y: 150})
	mouseWheel, _ := encodeRDPInputMouse(rdp.MouseEvent{Action: rdp.MouseWheel, X: 200, Y: 150, WheelDelta: -1})
	for _, payload := range [][]byte{keyDown, keyUp, unicodeDown, unicodeUp, mouseMove, mouseDown, mouseUp, mouseWheel} {
		stream.writeFrame(t, FrameRDPInput, payload)
	}

	// 若 shadow 推送后续帧则尝试读取并校验；同时确认期间没有 FrameError。
	_ = stream.conn.SetReadDeadline(time.Now().Add(1500 * time.Millisecond))
	if typ, payload, readErr := ReadFrame(stream.reader); readErr == nil {
		switch typ {
		case FrameRDPBegin:
			header, decErr := decodeRDPBegin(payload)
			if decErr != nil {
				t.Fatalf("decode follow-up begin: %v", decErr)
			}
			pixels := 0
			for pixels < header.TotalBytes {
				chunkType, chunk, err := ReadFrame(stream.reader)
				if err != nil || chunkType != FrameRDPChunk {
					t.Fatalf("read follow-up chunk: type=%s err=%v", chunkType, err)
				}
				pixels += len(chunk)
			}
			if pixels != header.TotalBytes || header.Sequence <= first.Sequence {
				t.Fatalf("unexpected follow-up frame: seq=%d bytes=%d want bytes=%d", header.Sequence, pixels, header.TotalBytes)
			}
		case FrameError:
			t.Fatalf("unexpected error frame after input: %s", payload)
		default:
			t.Fatalf("unexpected frame %s after input", typ)
		}
	} else if !errors.Is(readErr, os.ErrDeadlineExceeded) {
		var netErr net.Error
		if !errors.As(readErr, &netErr) || !netErr.Timeout() {
			t.Fatalf("read after input: %v", readErr)
		}
	}

	// 关闭会话：流应收到 Exit(0)。
	if err := client.CloseSession(info.ID); err != nil {
		t.Fatalf("close accepted session: %v", err)
	}
	_ = stream.conn.SetReadDeadline(time.Now().Add(3 * time.Second))
	var gotExit bool
	for i := 0; i < 8; i++ {
		typ, payload, err := ReadFrame(stream.reader)
		if err != nil {
			break
		}
		if typ == FrameError {
			t.Fatalf("unexpected error frame while closing: %s", payload)
		}
		if typ == FrameExit {
			if code, decErr := decodeExitPayload(payload); decErr == nil && code == 0 {
				gotExit = true
				break
			}
		}
	}
	if !gotExit {
		t.Fatal("did not receive Exit(0) after closing RDP session")
	}

	// helper 进程退出，无残留。
	pid := running.PID
	deadline := time.Now().Add(3 * time.Second)
	for {
		if err := syscall.Kill(pid, 0); err == syscall.ESRCH {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("helper pid %d still exists after session close", pid)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func TestRDPFrameStartReservedAndChunkConstants(t *testing.T) {
	if FrameRDPBegin == FrameRDPChunk || FrameRDPInput == FrameAttach {
		t.Fatal("RDP frame types must be distinct from terminal stream frame types")
	}
	if MaxRDPFrameWidth < 3840 || MaxRDPFrameHeight < 2160 || MaxRDPFrameBytes <= MaxFramePayload {
		t.Fatal("RDP frame limits must cover 4K and exceed one stream frame payload")
	}
}
