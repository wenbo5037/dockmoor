//go:build darwin || linux

package rpc

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"dockmoor/core/internal/credentials"
	"dockmoor/core/internal/session"
	"dockmoor/core/internal/ssh"
	"dockmoor/core/internal/vnc"
)

func TestVNCFrameBeginCodecAndValidation(t *testing.T) {
	update := vnc.FrameUpdate{
		FrameWidth: 8, FrameHeight: 6, Stride: 32,
		Sequence: 42, X: 1, Y: 2, Width: 3, Height: 2,
		FullFrame: false, TimestampNs: 123456789,
		Pixels: bytes.Repeat([]byte{0xCD}, 3*2*4),
	}
	payload := encodeVNCBegin(update)
	if len(payload) != VNCBeginPayloadSize {
		t.Fatalf("begin payload length = %d, want %d", len(payload), VNCBeginPayloadSize)
	}
	if _, err := decodeVNCBegin(payload[:VNCBeginPayloadSize-1]); !errors.Is(err, ErrVNCFrameMalformed) {
		t.Fatalf("short begin payload error = %v, want ErrVNCFrameMalformed", err)
	}
	header, err := decodeVNCBegin(payload)
	if err != nil {
		t.Fatalf("decodeVNCBegin: %v", err)
	}
	if header.Sequence != update.Sequence || header.TimestampNs != update.TimestampNs ||
		header.FrameWidth != 8 || header.FrameHeight != 6 || header.Stride != 32 ||
		header.X != 1 || header.Y != 2 || header.Width != 3 || header.Height != 2 ||
		header.TotalBytes != 24 || header.FullFrame {
		t.Fatalf("decoded header = %+v", header)
	}

	badCases := map[string]func([]byte){
		"reserved nonzero":   func(b []byte) { b[50] = 1 },
		"zero frame size":    func(b []byte) { b[16], b[17], b[18], b[19] = 0, 0, 0, 0 },
		"oversized width":    func(b []byte) { b[16], b[17], b[18], b[19] = 0, 0, 0x1E, 0x01 },
		"small stride":       func(b []byte) { b[27] = 16 },
		"rect outside frame": func(b []byte) { b[35] = 5 },
		"wrong total bytes":  func(b []byte) { b[47] = 23 },
	}
	for name, mutate := range badCases {
		casePayload := append([]byte(nil), payload...)
		mutate(casePayload)
		if _, err := decodeVNCBegin(casePayload); !errors.Is(err, ErrVNCFrameMalformed) && !errors.Is(err, ErrVNCFrameUnsupported) {
			t.Fatalf("%s: decode error = %v", name, err)
		}
	}

	if err := validateVNCFrameUpdate(update); err != nil {
		t.Fatalf("valid update rejected: %v", err)
	}
	badUpdate := update
	badUpdate.Pixels = update.Pixels[:len(update.Pixels)-1]
	if err := validateVNCFrameUpdate(badUpdate); err == nil {
		t.Fatal("short pixels should be rejected")
	}
	badUpdate = update
	badUpdate.Y = 5
	if err := validateVNCFrameUpdate(badUpdate); err == nil {
		t.Fatal("out-of-bounds rect should be rejected")
	}
}

func TestVNCInputEncoding(t *testing.T) {
	key, err := encodeVNCInputKey(vnc.KeyEvent{Keysym: 0x0061, Down: true})
	if err != nil {
		t.Fatalf("encodeVNCInputKey: %v", err)
	}
	if !bytes.Equal(key, []byte{vncInputKey, 1, 0, 0, 0, 0, 0, 0x61}) {
		t.Fatalf("key payload = %v", key)
	}
	if _, err := encodeVNCInputKey(vnc.KeyEvent{Keysym: 0}); err == nil {
		t.Fatal("zero keysym should be rejected")
	}

	pointer, err := encodeVNCInputPointer(vnc.PointerEvent{X: 0x1234, Y: 0x00FF, ButtonMask: 0x05})
	if err != nil {
		t.Fatalf("encodeVNCInputPointer: %v", err)
	}
	if !bytes.Equal(pointer, []byte{vncInputPointer, 0x05, 0, 0, 0x12, 0x34, 0x00, 0xFF}) {
		t.Fatalf("pointer payload = %v", pointer)
	}
	badPointers := []vnc.PointerEvent{
		{X: -1, Y: 1},
		{X: 1, Y: 70000},
		{X: 1, Y: 1, ButtonMask: 0x20},
	}
	for _, ev := range badPointers {
		if _, err := encodeVNCInputPointer(ev); err == nil {
			t.Fatalf("pointer event %+v should be rejected", ev)
		}
	}
	if err := dispatchVNCInput(nil, key); err == nil {
		t.Fatal("nil VNC session should fail input dispatch")
	}
	if err := dispatchVNCInput(&vnc.Session{}, key[:7]); !errors.Is(err, ErrVNCFrameMalformed) {
		t.Fatalf("short input error = %v, want ErrVNCFrameMalformed", err)
	}
	badReserved := append([]byte(nil), key...)
	badReserved[2] = 1
	if err := dispatchVNCInput(&vnc.Session{}, badReserved); !errors.Is(err, ErrVNCFrameMalformed) {
		t.Fatalf("reserved byte error = %v, want ErrVNCFrameMalformed", err)
	}
	badType := append([]byte(nil), key...)
	badType[0] = 9
	if err := dispatchVNCInput(&vnc.Session{}, badType); !errors.Is(err, ErrVNCFrameMalformed) {
		t.Fatalf("unknown type error = %v, want ErrVNCFrameMalformed", err)
	}
}

func TestVNCFrameSinkChunking(t *testing.T) {
	serverConn, clientConn := net.Pipe()
	defer serverConn.Close()
	defer clientConn.Close()
	sink := &vncFrameSink{fw: &frameWriter{conn: serverConn}}

	pixels := make([]byte, 300*300*4)
	for i := range pixels {
		pixels[i] = byte(i)
	}
	update := vnc.FrameUpdate{
		FrameWidth: 300, FrameHeight: 300, Stride: 1200,
		Sequence: 9, X: 0, Y: 0, Width: 300, Height: 300,
		FullFrame: true, TimestampNs: 77, Pixels: pixels,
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
	if err != nil || typ != FrameVNCBegin {
		t.Fatalf("first frame = %s, err=%v", typ, err)
	}
	header, err := decodeVNCBegin(payload)
	if err != nil {
		t.Fatalf("decodeVNCBegin: %v", err)
	}
	if header.TotalBytes != len(pixels) || !header.FullFrame || header.Sequence != 9 {
		t.Fatalf("unexpected header: %+v", header)
	}
	var got []byte
	chunks := 0
	for len(got) < header.TotalBytes {
		typ, payload, err = ReadFrame(reader)
		if err != nil {
			t.Fatalf("read chunk: %v", err)
		}
		if typ != FrameVNCChunk {
			t.Fatalf("chunk frame type = %s, want %s", typ, FrameVNCChunk)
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
	if err := sink.SendFrame(vnc.FrameUpdate{FrameWidth: 10, FrameHeight: 10, Stride: 40, Width: 1, Height: 1, Pixels: []byte{1}}); err == nil {
		t.Fatal("invalid frame update should fail before writing")
	}
	if FrameVNCBegin == FrameVNCChunk || FrameVNCInput == FrameAttach || FrameVNCBegin == FrameRDPBegin {
		t.Fatal("VNC frame types must be distinct from terminal/RDP stream frame types")
	}
}

func TestVNCSessionCreateValidationNoHelper(t *testing.T) {
	ts := startTestServerWith(t, withSessions(t, "/bin/sh"))
	client := handshakeTestClient(t, ts.sock)
	var rpcErr *RPCError
	_, err := client.CreateSession(SessionCreateParams{Kind: "vnc", Target: "lab"})
	if !errors.As(err, &rpcErr) || rpcErr.Code != CodeVNCFailed {
		t.Fatalf("vnc without helper/opener error = %v, want code %d", err, CodeVNCFailed)
	}
}

type fakeRPCVNCTunnel struct {
	port   int
	mu     sync.Mutex
	closed int
}

func (t *fakeRPCVNCTunnel) LocalPort() int { return t.port }
func (t *fakeRPCVNCTunnel) Close() error {
	t.mu.Lock()
	t.closed++
	t.mu.Unlock()
	return nil
}
func (t *fakeRPCVNCTunnel) closeCount() int {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.closed
}

type fakeRPCVNCTunnelOpener struct {
	port   int
	mu     sync.Mutex
	req    ssh.ResolveRequest
	host   string
	portN  int
	secret string
	tun    *fakeRPCVNCTunnel
}

func (o *fakeRPCVNCTunnelOpener) Open(_ context.Context, sshReq ssh.ResolveRequest, remoteHost string, remotePort int) (vnc.Tunnel, error) {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.req = sshReq
	o.host = remoteHost
	o.portN = remotePort
	o.tun = &fakeRPCVNCTunnel{port: o.port}
	return o.tun, nil
}

func (o *fakeRPCVNCTunnelOpener) OpenWithSecret(_ context.Context, sshReq ssh.ResolveRequest, remoteHost string, remotePort int, secret string) (vnc.Tunnel, error) {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.req = sshReq
	o.host = remoteHost
	o.portN = remotePort
	o.secret = secret
	o.tun = &fakeRPCVNCTunnel{port: o.port}
	return o.tun, nil
}

type rpcTestVNCServer struct {
	cmd        *exec.Cmd
	port       int
	eventsPath string
	dir        string
	stopOnce   sync.Once
}

func (s *rpcTestVNCServer) stop() {
	s.stopOnce.Do(func() {
		if s.cmd != nil && s.cmd.Process != nil {
			_ = s.cmd.Process.Kill()
			_ = s.cmd.Wait()
		}
	})
}

func (s *rpcTestVNCServer) events() string {
	data, err := os.ReadFile(s.eventsPath)
	if err != nil {
		return ""
	}
	return string(data)
}

func startRPCTestVNCServer(t *testing.T, width, height int, password string) *rpcTestVNCServer {
	t.Helper()
	serverPath := os.Getenv("DOCKMOOR_VNC_TEST_SERVER")
	if serverPath == "" {
		t.Skip("DOCKMOOR_VNC_TEST_SERVER not set; run via Scripts/validate-vnc-h2.sh or validate-vnc-h3.sh")
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("Listen: %v", err)
	}
	port := ln.Addr().(*net.TCPAddr).Port
	_ = ln.Close()
	dir := t.TempDir()
	eventsPath := filepath.Join(dir, "events.log")
	readyPath := filepath.Join(dir, "ready")
	stderrPath := filepath.Join(dir, "server.stderr")
	args := []string{
		"--port", strconv.Itoa(port),
		"--width", strconv.Itoa(width),
		"--height", strconv.Itoa(height),
		"--events-file", eventsPath,
		"--ready-file", readyPath,
	}
	if password != "" {
		args = append(args, "--password", password)
	}
	stderrFile, err := os.Create(stderrPath)
	if err != nil {
		t.Fatalf("create server stderr: %v", err)
	}
	cmd := exec.Command(serverPath, args...)
	cmd.Stdout = stderrFile
	cmd.Stderr = stderrFile
	if err := cmd.Start(); err != nil {
		_ = stderrFile.Close()
		t.Fatalf("start test VNC server: %v", err)
	}
	s := &rpcTestVNCServer{cmd: cmd, port: port, eventsPath: eventsPath, dir: dir}
	t.Cleanup(s.stop)
	deadline := time.Now().Add(5 * time.Second)
	for {
		if _, err := os.Stat(readyPath); err == nil {
			break
		}
		if time.Now().After(deadline) {
			_ = stderrFile.Close()
			msg, _ := os.ReadFile(stderrPath)
			t.Fatalf("test VNC server did not become ready: %s", strings.TrimSpace(string(msg)))
		}
		time.Sleep(10 * time.Millisecond)
	}
	_ = stderrFile.Close()
	return s
}

func readVNCFrameUpdate(t *testing.T, stream *streamConn, timeout time.Duration) vnc.FrameUpdate {
	t.Helper()
	begin := stream.readUntil(t, FrameVNCBegin, timeout)
	header, err := decodeVNCBegin(begin)
	if err != nil {
		t.Fatalf("decodeVNCBegin: %v", err)
	}
	pixels := make([]byte, 0, header.TotalBytes)
	for len(pixels) < header.TotalBytes {
		typ, payload := stream.readFrame(t, timeout)
		if typ != FrameVNCChunk {
			t.Fatalf("expected VNC chunk, got %s (%d bytes)", typ, len(payload))
		}
		if len(payload) > MaxFramePayload {
			t.Fatalf("chunk too large: %d", len(payload))
		}
		pixels = append(pixels, payload...)
	}
	if len(pixels) != header.TotalBytes {
		t.Fatalf("reassembled bytes = %d, want %d", len(pixels), header.TotalBytes)
	}
	return vnc.FrameUpdate{
		FrameWidth: header.FrameWidth, FrameHeight: header.FrameHeight, Stride: header.Stride,
		Sequence: header.Sequence, X: header.X, Y: header.Y, Width: header.Width, Height: header.Height,
		FullFrame: header.FullFrame, TimestampNs: header.TimestampNs, Pixels: pixels,
	}
}

func TestVNCSessionRPCLocalServer(t *testing.T) {
	helperPath := os.Getenv("DOCKMOOR_VNC_HELPER")
	if helperPath == "" {
		t.Skip("DOCKMOOR_VNC_HELPER not set; run via Scripts/validate-vnc-h2.sh or validate-vnc-h3.sh")
	}
	server := startRPCTestVNCServer(t, 320, 200, "testpass")
	opener := &fakeRPCVNCTunnelOpener{port: server.port}
	mgr := session.NewManager("/bin/sh")
	mgr.SetVNCHelper(helperPath)
	mgr.SetVNCTunnelOpener(opener)
	t.Cleanup(mgr.CloseAll)
	secrets := newFakeSecretStore()
	if err := secrets.Set(context.Background(), credentials.HostAccountFor(1, credentials.PurposeVNC), "testpass"); err != nil {
		t.Fatalf("seed fake VNC secret: %v", err)
	}
	if err := secrets.Set(context.Background(), credentials.HostAccountFor(1, credentials.PurposeSSH), "tunnel-pass"); err != nil {
		t.Fatalf("seed fake SSH tunnel secret: %v", err)
	}
	ts := startTestServerWith(t, func(srv *Server) {
		srv.sessions = mgr
		srv.credentials = secrets
	})
	client := handshakeTestClient(t, ts.sock)

	// 同步参数校验：真实 helper/opener 已注入时非法参数应立即返回 invalid params。
	var rpcErr *RPCError
	for name, params := range map[string]SessionCreateParams{
		"missing target": {Kind: "vnc"},
		"bad host":       {Kind: "vnc", Target: "lab", RemoteHost: "bad host"},
		"bad port":       {Kind: "vnc", Target: "lab", RemotePort: 70000},
		"negative host":  {Kind: "vnc", Target: "lab", HostID: -1},
		"bad resolution": {Kind: "vnc", Target: "lab", Width: 99999, Height: 1080},
	} {
		_, err := client.CreateSession(params)
		if !errors.As(err, &rpcErr) || rpcErr.Code != CodeInvalidParams {
			t.Fatalf("%s: error = %v, want invalid params", name, err)
		}
	}

	info, err := client.CreateSession(SessionCreateParams{
		Kind: "vnc", Target: "lab", User: "alice", Port: 2222,
		RemoteHost: "10.0.0.8", RemotePort: 5901, HostID: 1,
		Width: 320, Height: 200,
	})
	if err != nil {
		t.Fatalf("CreateSession(vnc): %v", err)
	}
	if info.Kind != session.KindVNC || info.State != session.StateConnecting || info.Width != 320 || info.Height != 200 {
		t.Fatalf("unexpected initial VNC info: %+v", *info)
	}
	t.Cleanup(func() { _ = client.CloseSession(info.ID) })
	openDeadline := time.Now().Add(3 * time.Second)
	var gotReq ssh.ResolveRequest
	var gotHost string
	var gotPort int
	for {
		opener.mu.Lock()
		gotReq, gotHost, gotPort = opener.req, opener.host, opener.portN
		opener.mu.Unlock()
		if gotReq.Target != "" {
			break
		}
		if time.Now().After(openDeadline) {
			t.Fatalf("tunnel opener was not called for VNC session")
		}
		time.Sleep(10 * time.Millisecond)
	}
	if gotReq.Target != "lab" || gotReq.User != "alice" || gotReq.Port != 2222 || gotHost != "10.0.0.8" || gotPort != 5901 {
		t.Fatalf("unexpected tunnel request: %+v %s:%d", gotReq, gotHost, gotPort)
	}
	opener.mu.Lock()
	gotTunnelSecret := opener.secret
	opener.mu.Unlock()
	if gotTunnelSecret != "tunnel-pass" {
		t.Fatalf("VNC tunnel secret = %q, want SSH purpose credential", gotTunnelSecret)
	}
	if secrets.lastGetAccount() != credentials.HostAccountFor(1, credentials.PurposeSSH) {
		t.Fatalf("credential account not used: %q", secrets.lastGetAccount())
	}

	// 等待 running。
	deadline := time.Now().Add(8 * time.Second)
	var running *session.Info
	for {
		cur, err := client.GetSession(info.ID)
		if err != nil {
			t.Fatalf("GetSession: %v", err)
		}
		if cur.State == session.StateRunning {
			running = cur
			break
		}
		if cur.State == session.StateFailed {
			t.Fatalf("VNC session failed before running: %+v", *cur)
		}
		if time.Now().After(deadline) {
			t.Fatalf("timeout waiting for VNC session running: %+v", *cur)
		}
		time.Sleep(20 * time.Millisecond)
	}
	if running.PID <= 0 || running.Width != 320 || running.Height != 200 {
		t.Fatalf("unexpected running VNC info: %+v", *running)
	}

	stream := dialStream(t, ts.sock)
	stream.writeFrame(t, FrameAttach, []byte(info.ID))
	first := readVNCFrameUpdate(t, stream, 5*time.Second)
	if first.Sequence == 0 || !first.FullFrame || first.FrameWidth != 320 || first.FrameHeight != 200 ||
		len(first.Pixels) != 320*200*4 {
		t.Fatalf("unexpected first RPC VNC frame: seq=%d full=%v %dx%d bytes=%d",
			first.Sequence, first.FullFrame, first.FrameWidth, first.FrameHeight, len(first.Pixels))
	}
	if len(first.Pixels) >= (50*320+40)*4+3 {
		p := first.Pixels[(50*320+40)*4 : (50*320+40)*4+3]
		if p[0] != 64 || p[1] != 50 || p[2] != 40 {
			t.Fatalf("pixel(40,50) = %v, want BGRA [64 50 40]", p)
		}
	}

	// 键鼠输入：key 'a' 按下/抬起，pointer (50,40) 左键按下。
	keyDown := []byte{vncInputKey, 1, 0, 0, 0, 0, 0, 'a'}
	keyUp := []byte{vncInputKey, 0, 0, 0, 0, 0, 0, 'a'}
	pointer := []byte{vncInputPointer, 1, 0, 0, 0, 50, 0, 40}
	stream.writeFrame(t, FrameVNCInput, keyDown)
	stream.writeFrame(t, FrameVNCInput, pointer)
	stream.writeFrame(t, FrameVNCInput, keyUp)
	deadline = time.Now().Add(3 * time.Second)
	for {
		events := server.events()
		if strings.Contains(events, "key down 97") && strings.Contains(events, "pointer 1 50 40") && strings.Contains(events, "key up 97") {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("server did not record VNC input events: %q", events)
		}
		time.Sleep(20 * time.Millisecond)
	}

	// 流上应继续收到周期脏块更新（与首帧不同序号，脏矩形覆盖 (80,60)）。
	toggled := false
	for i := 0; i < 8 && !toggled; i++ {
		update := readVNCFrameUpdate(t, stream, 5*time.Second)
		if update.Sequence <= first.Sequence || len(update.Pixels) != update.Width*update.Height*4 {
			t.Fatalf("unexpected follow-up VNC frame: seq=%d rect=(%d,%d %dx%d) bytes=%d",
				update.Sequence, update.X, update.Y, update.Width, update.Height, len(update.Pixels))
		}
		if update.X <= 80 && update.Y <= 60 && update.X+update.Width > 80 && update.Y+update.Height > 60 {
			toggled = true
		}
	}
	if !toggled {
		t.Fatal("did not observe toggled VNC dirty rect")
	}

	// 关闭会话：流收到 Exit(0)，helper 与隧道均被清理。
	if err := client.CloseSession(info.ID); err != nil {
		t.Fatalf("CloseSession: %v", err)
	}
	gotExit := false
	_ = stream.conn.SetReadDeadline(time.Now().Add(3 * time.Second))
	for i := 0; i < 16; i++ {
		typ, payload, err := ReadFrame(stream.reader)
		if err != nil {
			break
		}
		if typ == FrameError {
			t.Fatalf("unexpected error frame while closing VNC: %s", payload)
		}
		if typ == FrameExit {
			if code, decErr := decodeExitPayload(payload); decErr == nil && code == 0 {
				gotExit = true
				break
			}
		}
	}
	if !gotExit {
		t.Fatal("did not receive Exit(0) after closing VNC session")
	}
	opener.mu.Lock()
	tun := opener.tun
	opener.mu.Unlock()
	if tun == nil || tun.closeCount() == 0 {
		t.Fatalf("VNC tunnel was not closed: %+v", tun)
	}
	pid := running.PID
	deadline = time.Now().Add(3 * time.Second)
	for {
		if err := syscall.Kill(pid, 0); err == syscall.ESRCH {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("VNC helper pid %d still exists after session close", pid)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// lastGetAccount 仅供测试读取凭据账户。
func (f *fakeSecretStore) lastGetAccount() string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.lastGet
}
