//go:build darwin || linux

package vnc

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

type testVNCServer struct {
	cmd        *exec.Cmd
	port       int
	eventsPath string
	dir        string
	stopOnce   sync.Once
}

func (s *testVNCServer) stop() {
	s.stopOnce.Do(func() {
		if s.cmd != nil && s.cmd.Process != nil {
			_ = s.cmd.Process.Kill()
			_ = s.cmd.Wait()
		}
	})
}

func (s *testVNCServer) events() string {
	data, err := os.ReadFile(s.eventsPath)
	if err != nil {
		return ""
	}
	return string(data)
}

func startTestVNCServer(t *testing.T, width, height int, password string) *testVNCServer {
	t.Helper()
	serverPath := os.Getenv("DOCKMOOR_VNC_TEST_SERVER")
	if serverPath == "" {
		t.Skip("DOCKMOOR_VNC_TEST_SERVER not set; run via Scripts/validate-vnc-h2.sh")
	}
	if _, err := os.Stat(serverPath); err != nil {
		t.Fatalf("DOCKMOOR_VNC_TEST_SERVER=%q: %v", serverPath, err)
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
	s := &testVNCServer{cmd: cmd, port: port, eventsPath: eventsPath, dir: dir}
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

func startTestVNCHelper(t *testing.T, password []byte, width, height int) *HelperProcess {
	t.Helper()
	helperPath := os.Getenv("DOCKMOOR_VNC_HELPER")
	if helperPath == "" {
		t.Skip("DOCKMOOR_VNC_HELPER not set; run via Scripts/validate-vnc-h2.sh")
	}
	proc, err := StartHelper(helperPath, HelperOptions{
		RingDir:  t.TempDir(),
		Width:    width,
		Height:   height,
		Slots:    3,
		Password: password,
	})
	if err != nil {
		t.Fatalf("StartHelper: %v", err)
	}
	t.Cleanup(func() {
		if err := proc.Close(); err != nil {
			t.Errorf("Close helper: %v", err)
		}
	})
	return proc
}

func pixelAt(update FrameUpdate, x, y int) []byte {
	relX := x - update.X
	relY := y - update.Y
	if relX < 0 || relY < 0 || relX >= update.Width || relY >= update.Height {
		return nil
	}
	off := relY*update.Width*4 + relX*4
	return update.Pixels[off : off+4]
}

func waitEvents(t *testing.T, server *testVNCServer, want []string) {
	t.Helper()
	deadline := time.Now().Add(4 * time.Second)
	for {
		events := server.events()
		missing := ""
		for _, line := range want {
			if !strings.Contains(events, line) {
				missing = line
				break
			}
		}
		if missing == "" {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("events file missing %q; got:\n%s", missing, events)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func TestVNCConnectAuthFramesAndInput(t *testing.T) {
	server := startTestVNCServer(t, 320, 200, "testpass")
	proc := startTestVNCHelper(t, []byte("testpass"), 320, 200)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	result, err := proc.Connect(ctx, ConnectConfig{Host: LoopbackHost, Port: server.port})
	if err != nil {
		t.Fatalf("Connect: %v", err)
	}
	if result.Width != 320 || result.Height != 200 || result.Security != "vnc-auth" {
		t.Fatalf("Connect result = %+v", result)
	}
	if !strings.Contains(result.ServerName, "Dockmoor") {
		t.Fatalf("ServerName = %q, want Dockmoor test server", result.ServerName)
	}

	first, err := proc.WaitFrame(ctx, 0)
	if err != nil {
		t.Fatalf("WaitFrame(first): %v", err)
	}
	if !first.FullFrame || first.Sequence == 0 || first.FrameWidth != 320 || first.FrameHeight != 200 ||
		first.X != 0 || first.Y != 0 || first.Width != 320 || first.Height != 200 ||
		len(first.Pixels) != 320*200*4 || first.TimestampNs == 0 {
		t.Fatalf("first frame = seq=%d full=%v geom=%dx%d rect=(%d,%d %dx%d) bytes=%d ts=%d",
			first.Sequence, first.FullFrame, first.FrameWidth, first.FrameHeight,
			first.X, first.Y, first.Width, first.Height, len(first.Pixels), first.TimestampNs)
	}
	// 服务器基础图案：RGB=(x&0xff, y&0xff, 64)，客户端 BGRA8888 内存顺序为 B,G,R,A。
	// 避开左上角（LibVNCClient 软光标绘制区域）。
	if p := pixelAt(first, 40, 50); p == nil || p[0] != 64 || p[1] != 50 || p[2] != 40 {
		t.Fatalf("pixel(40,50) = %v, want BGRA [64 50 40 _]", p)
	}
	if p := pixelAt(first, 37, 21); p == nil || p[0] != 64 || p[1] != 21 || p[2] != 37 {
		t.Fatalf("pixel(37,21) = %v, want BGRA [64 21 37 _]", p)
	}

	// 等待服务器周期性切换 (80,60)=红色/绿色，验证后续脏矩形更新。
	sawToggle := false
	lastSeq := first.Sequence
	updateCtx, updateCancel := context.WithTimeout(ctx, 5*time.Second)
	for i := 0; i < 60; i++ {
		update, err := proc.WaitFrame(updateCtx, lastSeq)
		if err != nil {
			updateCancel()
			t.Fatalf("WaitFrame(next %d): %v", i, err)
		}
		if update.Sequence <= lastSeq {
			updateCancel()
			t.Fatalf("non-increasing sequence %d after %d", update.Sequence, lastSeq)
		}
		lastSeq = update.Sequence
		if p := pixelAt(update, 80, 60); len(p) == 4 {
			if (p[0] == 0 && p[1] == 0 && p[2] == 255) || (p[0] == 0 && p[1] == 255 && p[2] == 0) {
				sawToggle = true
				break
			}
		}
	}
	updateCancel()
	if !sawToggle {
		t.Fatal("did not observe toggled (80,60) pixel in subsequent VNC frame updates")
	}

	// 输入转发：按键按下/抬起与指针按下/抬起。
	if err := proc.SendKey(KeyEvent{Keysym: 0x61, Down: true}); err != nil {
		t.Fatalf("SendKey down: %v", err)
	}
	if err := proc.SendKey(KeyEvent{Keysym: 0x61, Down: false}); err != nil {
		t.Fatalf("SendKey up: %v", err)
	}
	if err := proc.SendPointer(PointerEvent{X: 50, Y: 40, ButtonMask: 1}); err != nil {
		t.Fatalf("SendPointer down: %v", err)
	}
	if err := proc.SendPointer(PointerEvent{X: 50, Y: 40, ButtonMask: 0}); err != nil {
		t.Fatalf("SendPointer up: %v", err)
	}
	waitEvents(t, server, []string{
		"key down 97",
		"key up 97",
		"pointer 1 50 40",
		"pointer 0 50 40",
	})

	// 服务器被杀后，helper 检测到运行期断线，WaitFrame 应返回 disconnected。
	server.stop()
	disconnectCtx, disconnectCancel := context.WithTimeout(ctx, 5*time.Second)
	defer disconnectCancel()
	var lostErr error
	for i := 0; i < 40; i++ {
		update, err := proc.WaitFrame(disconnectCtx, lastSeq)
		if err == nil {
			// 仍可能取到断线前队列中的帧；继续消费。
			lastSeq = update.Sequence
			continue
		}
		var ce *ConnectError
		if errors.As(err, &ce) && ce.Code == "disconnected" {
			lostErr = err
			break
		}
		if errors.Is(err, context.DeadlineExceeded) {
			break
		}
		lostErr = err
		break
	}
	if lostErr == nil {
		t.Fatal("WaitFrame did not report disconnected after test VNC server stopped")
	}
	if !IsConnectionLost(lostErr) {
		t.Fatalf("disconnect error = %v, want ConnectError disconnected", lostErr)
	}
}

func TestVNCConnectFailures(t *testing.T) {
	t.Run("wrong-password", func(t *testing.T) {
		server := startTestVNCServer(t, 320, 200, "testpass")
		proc := startTestVNCHelper(t, []byte("wrongpw"), 320, 200)
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_, err := proc.Connect(ctx, ConnectConfig{Host: LoopbackHost, Port: server.port})
		if err == nil {
			t.Fatal("Connect succeeded with wrong password")
		}
		var ce *ConnectError
		if !errors.As(err, &ce) || ce.Code != "authentication_failed" {
			t.Fatalf("error = %v, want ConnectError authentication_failed", err)
		}
		if strings.Contains(err.Error(), "wrongpw") || strings.Contains(err.Error(), "testpass") {
			t.Fatalf("error leaks password: %v", err)
		}
	})

	t.Run("password-required", func(t *testing.T) {
		server := startTestVNCServer(t, 320, 200, "testpass")
		proc := startTestVNCHelper(t, nil, 320, 200)
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_, err := proc.Connect(ctx, ConnectConfig{Host: LoopbackHost, Port: server.port})
		if !IsPasswordRequired(err) {
			t.Fatalf("error = %v, want password_required", err)
		}
	})

	t.Run("resolution-mismatch", func(t *testing.T) {
		server := startTestVNCServer(t, 640, 480, "")
		proc := startTestVNCHelper(t, nil, 320, 200)
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_, err := proc.Connect(ctx, ConnectConfig{Host: LoopbackHost, Port: server.port})
		if !IsResolutionMismatch(err) {
			t.Fatalf("error = %v, want resolution_mismatch", err)
		}
	})

	t.Run("no-auth", func(t *testing.T) {
		server := startTestVNCServer(t, 320, 200, "")
		proc := startTestVNCHelper(t, nil, 320, 200)
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		result, err := proc.Connect(ctx, ConnectConfig{Host: LoopbackHost, Port: server.port})
		if err != nil {
			t.Fatalf("Connect: %v", err)
		}
		if result.Security != "none" || result.Width != 320 || result.Height != 200 {
			t.Fatalf("Connect result = %+v", result)
		}
	})

	t.Run("unreachable", func(t *testing.T) {
		ln, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatalf("Listen: %v", err)
		}
		port := ln.Addr().(*net.TCPAddr).Port
		_ = ln.Close()
		proc := startTestVNCHelper(t, []byte("x"), 320, 200)
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_, err = proc.Connect(ctx, ConnectConfig{Host: LoopbackHost, Port: port})
		var ce *ConnectError
		if !errors.As(err, &ce) || ce.Code != "connection_failed" {
			t.Fatalf("error = %v, want ConnectError connection_failed", err)
		}
	})
}

func TestHelperRejectsNonLoopbackTarget(t *testing.T) {
	helperPath := os.Getenv("DOCKMOOR_VNC_HELPER")
	if helperPath == "" {
		t.Skip("DOCKMOOR_VNC_HELPER not set; run via Scripts/validate-vnc-h2.sh")
	}
	proc, err := StartHelper(helperPath, HelperOptions{RingDir: t.TempDir(), Width: 320, Height: 200})
	if err != nil {
		t.Fatalf("StartHelper: %v", err)
	}
	defer func() {
		if err := proc.Close(); err != nil {
			t.Errorf("Close: %v", err)
		}
	}()
	proc.mu.Lock()
	proc.nextID++
	cmd := connectCommand{Cmd: "connect", ID: proc.nextID, Host: "192.168.1.10", Port: 5901}
	data, err := json.Marshal(cmd)
	if err != nil {
		proc.mu.Unlock()
		t.Fatalf("marshal connect: %v", err)
	}
	_, err = proc.sendJSONLocked(cmd.ID, data, "connected", helperCommandTimeout)
	proc.mu.Unlock()
	if !isHelperErrorCode(err, "invalid_target") {
		t.Fatalf("helper non-loopback connect error = %v, want invalid_target", err)
	}
	if err := proc.Ping(); err != nil {
		t.Fatalf("Ping after rejected target: %v", err)
	}
}

func TestConnectConfigValidate(t *testing.T) {
	valid := ConnectConfig{Host: LoopbackHost}
	if n := valid.Normalize(); n.Port != DefaultPort {
		t.Fatalf("Normalize port = %d, want %d", n.Port, DefaultPort)
	}
	if err := valid.Validate(); err != nil {
		t.Fatalf("valid config rejected: %v", err)
	}
	for _, cfg := range []ConnectConfig{
		{Host: ""},
		{Host: "localhost"},
		{Host: "::1"},
		{Host: "192.168.1.5"},
		{Host: LoopbackHost, Port: -1},
		{Host: LoopbackHost, Port: 65536},
	} {
		if err := cfg.Validate(); err == nil {
			t.Fatalf("invalid config accepted: %+v", cfg)
		}
	}
}

func TestKeyAndPointerValidation(t *testing.T) {
	if err := (KeyEvent{Keysym: 0x61, Down: true}).Validate(); err != nil {
		t.Fatalf("valid key rejected: %v", err)
	}
	if err := (KeyEvent{Keysym: 0}).Validate(); err == nil {
		t.Fatal("zero keysym accepted")
	}
	if err := (PointerEvent{X: 10, Y: 20, ButtonMask: 0x1f}).Validate(100, 80); err != nil {
		t.Fatalf("valid pointer rejected: %v", err)
	}
	for _, ev := range []PointerEvent{
		{X: -1, Y: 0},
		{X: 100, Y: 0},
		{X: 0, Y: 80},
		{X: 1, Y: 1, ButtonMask: 0x20},
	} {
		if err := ev.Validate(100, 80); err == nil {
			t.Fatalf("invalid pointer accepted: %+v", ev)
		}
	}
}
