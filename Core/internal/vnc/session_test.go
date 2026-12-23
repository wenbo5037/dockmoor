//go:build darwin || linux

package vnc

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"dockmoor/core/internal/ssh"
)

func TestNewVNCSessionValidatesBeforeTunnel(t *testing.T) {
	dir := t.TempDir()
	dummy := filepath.Join(dir, "helper")
	if err := os.WriteFile(dummy, []byte("#!/bin/sh\nexit 0\n"), 0o700); err != nil {
		t.Fatalf("write dummy helper: %v", err)
	}
	opener := &fakeVNCTunnelOpener{port: 5900}
	validReq := ssh.ResolveRequest{Target: "lab", User: "alice", Port: 22}

	if _, err := NewSession("", SessionOptions{HelperPath: dummy, SSHRequest: validReq, TunnelOpener: opener}); err == nil || !strings.Contains(err.Error(), "session id") {
		t.Fatalf("empty id error = %v", err)
	}
	if _, err := NewSession("s1", SessionOptions{HelperPath: dummy, SSHRequest: validReq}); err == nil || !strings.Contains(err.Error(), "tunnel") {
		t.Fatalf("missing tunnel opener error = %v", err)
	}
	if _, err := NewSession("s1", SessionOptions{HelperPath: "relative/helper", SSHRequest: validReq, TunnelOpener: opener}); err == nil || !strings.Contains(err.Error(), "absolute") {
		t.Fatalf("relative helper error = %v", err)
	}
	if _, err := NewSession("s1", SessionOptions{HelperPath: filepath.Join(dir, "missing"), SSHRequest: validReq, TunnelOpener: opener}); err == nil {
		t.Fatal("missing helper should be rejected synchronously")
	}
	if _, err := NewSession("s1", SessionOptions{HelperPath: dummy, SSHRequest: ssh.ResolveRequest{}, TunnelOpener: opener}); err == nil || !strings.Contains(err.Error(), "SSH target") {
		t.Fatalf("missing SSH target error = %v", err)
	}
	if _, err := NewSession("s1", SessionOptions{HelperPath: dummy, SSHRequest: ssh.ResolveRequest{Target: "-oProxyCommand=x"}, TunnelOpener: opener}); err == nil {
		t.Fatal("dash-prefixed SSH target should be rejected")
	}
	if _, err := NewSession("s1", SessionOptions{HelperPath: dummy, SSHRequest: ssh.ResolveRequest{Target: "lab", Port: 70000}, TunnelOpener: opener}); err == nil {
		t.Fatal("invalid SSH port should be rejected")
	}
	if _, err := NewSession("s1", SessionOptions{HelperPath: dummy, SSHRequest: validReq, RemoteHost: "bad host", TunnelOpener: opener}); err == nil {
		t.Fatal("invalid remote host should be rejected")
	}
	if _, err := NewSession("s1", SessionOptions{HelperPath: dummy, SSHRequest: validReq, RemotePort: 70000, TunnelOpener: opener}); err == nil {
		t.Fatal("invalid remote port should be rejected")
	}
	if _, err := NewSession("s1", SessionOptions{HelperPath: dummy, SSHRequest: validReq, Width: 99999, Height: 1080, TunnelOpener: opener}); err == nil {
		t.Fatal("invalid framebuffer size should be rejected")
	}
}

func TestSSHTunnelOpenerRejectsInvalidInput(t *testing.T) {
	var nilOpener *SSHTunnelOpener
	if _, err := nilOpener.Open(context.Background(), ssh.ResolveRequest{Target: "lab"}, "", 0); err == nil {
		t.Fatal("nil opener should fail")
	}
	opener := &SSHTunnelOpener{}
	if _, err := opener.Open(context.Background(), ssh.ResolveRequest{Target: "lab"}, "", 0); err == nil {
		t.Fatal("opener without resolver should fail")
	}
}

func TestVNCSessionRejectsTunnelSecretWithoutSupport(t *testing.T) {
	dir := t.TempDir()
	dummy := filepath.Join(dir, "helper")
	if err := os.WriteFile(dummy, []byte("#!/bin/sh\nexit 0\n"), 0o700); err != nil {
		t.Fatalf("write dummy helper: %v", err)
	}
	opener := &fakeVNCTunnelOpener{port: 5900}
	sess, err := NewSession("vnc-secret-unsupported", SessionOptions{
		HelperPath:   dummy,
		SSHRequest:   ssh.ResolveRequest{Target: "lab"},
		RemoteHost:   "127.0.0.1",
		RemotePort:   5900,
		Password:     []byte("vncpass"),
		TunnelSecret: "ssh-tunnel-secret",
		TunnelOpener: opener,
	})
	if err != nil {
		t.Fatalf("NewSession: %v", err)
	}
	defer sess.Close()
	info := waitStateAtLeast(t, sess, SessionFailed, SessionRunning)
	if info.State != SessionFailed || !strings.Contains(info.Error, "does not support saved credentials") {
		t.Fatalf("session state = %+v, want failed unsupported secret", info)
	}
	if calls, _, _, _, _ := opener.snapshot(); calls != 0 {
		t.Fatalf("non-secret opener should not be called with tunnel secret, calls=%d", calls)
	}
}

type fakeVNCTunnelAwareOpener struct {
	*fakeVNCTunnelOpener
	mu       sync.Mutex
	aware    int
	prompter ssh.HostKeyPrompter
}

func (o *fakeVNCTunnelAwareOpener) OpenWithSecretAndPrompter(_ context.Context, _ ssh.ResolveRequest, _ string, _ int, _ string, prompter ssh.HostKeyPrompter) (Tunnel, error) {
	o.mu.Lock()
	o.aware++
	o.prompter = prompter
	o.mu.Unlock()
	return nil, errors.New("aware opener stop")
}

func (o *fakeVNCTunnelAwareOpener) awareSnapshot() (int, ssh.HostKeyPrompter) {
	o.mu.Lock()
	defer o.mu.Unlock()
	return o.aware, o.prompter
}

func TestVNCSessionPassesHostKeyPrompterToAwareTunnelOpener(t *testing.T) {
	dir := t.TempDir()
	dummy := filepath.Join(dir, "helper")
	if err := os.WriteFile(dummy, []byte("#!/bin/sh\nexit 0\n"), 0o700); err != nil {
		t.Fatalf("write dummy helper: %v", err)
	}
	opener := &fakeVNCTunnelAwareOpener{fakeVNCTunnelOpener: &fakeVNCTunnelOpener{port: 5900}}
	called := false
	prompter := ssh.HostKeyPrompterFunc(func(context.Context, ssh.HostKeyPrompt) (bool, error) {
		called = true
		return false, errors.New("prompt should not be called")
	})
	sess, err := NewSession("vnc-aware", SessionOptions{
		HelperPath:      dummy,
		SSHRequest:      ssh.ResolveRequest{Target: "lab"},
		RemoteHost:      "127.0.0.1",
		RemotePort:      5900,
		Width:           320,
		Height:          200,
		TunnelOpener:    opener,
		HostKeyPrompter: prompter,
	})
	if err != nil {
		t.Fatalf("NewSession: %v", err)
	}
	defer sess.Close()
	info := waitStateAtLeast(t, sess, SessionFailed, SessionRunning)
	if info.State != SessionFailed || !strings.Contains(info.Error, "aware opener stop") {
		t.Fatalf("session info = %+v, want aware opener failure", info)
	}
	aware, gotPrompter := opener.awareSnapshot()
	if aware != 1 || gotPrompter == nil {
		t.Fatalf("aware calls=%d prompter=%v, want one call with non-nil prompter", aware, gotPrompter)
	}
	if called {
		t.Fatal("host key prompter should not run before tunnel opener verifies host key")
	}
}

type fakeVNCTunnelSecretOpener struct {
	*fakeVNCTunnelOpener
	mu          sync.Mutex
	secret      string
	secretCalls int
}

func (o *fakeVNCTunnelSecretOpener) OpenWithSecret(ctx context.Context, sshReq ssh.ResolveRequest, remoteHost string, remotePort int, secret string) (Tunnel, error) {
	o.mu.Lock()
	o.secret = secret
	o.secretCalls++
	o.mu.Unlock()
	return o.fakeVNCTunnelOpener.Open(ctx, sshReq, remoteHost, remotePort)
}

func (o *fakeVNCTunnelSecretOpener) secretSnapshot() (string, int) {
	o.mu.Lock()
	defer o.mu.Unlock()
	return o.secret, o.secretCalls
}

func TestVNCSessionPassesTunnelSecretSeparately(t *testing.T) {
	helperPath := os.Getenv("DOCKMOOR_VNC_HELPER")
	if helperPath == "" {
		t.Skip("DOCKMOOR_VNC_HELPER not set; run via Scripts/validate-vnc-h2.sh or validate-vnc-h3.sh")
	}
	server := startTestVNCServer(t, 320, 200, "vncpass")
	opener := &fakeVNCTunnelSecretOpener{fakeVNCTunnelOpener: &fakeVNCTunnelOpener{port: server.port}}
	sess, err := NewSession("vnc-secret-separate", SessionOptions{
		HelperPath:   helperPath,
		SSHRequest:   ssh.ResolveRequest{Target: "lab"},
		RemoteHost:   "10.0.0.8",
		RemotePort:   5901,
		Password:     []byte("vncpass"),
		TunnelSecret: "ssh-tunnel-secret",
		Width:        320,
		Height:       200,
		TunnelOpener: opener,
	})
	if err != nil {
		t.Fatalf("NewSession: %v", err)
	}
	defer sess.Close()
	info := waitStateAtLeast(t, sess, SessionRunning, SessionFailed)
	if info.State != SessionRunning {
		t.Fatalf("session failed before running: %+v", info)
	}
	secret, calls := opener.secretSnapshot()
	if calls != 1 || secret != "ssh-tunnel-secret" {
		t.Fatalf("tunnel secret calls=%d secret=%q", calls, secret)
	}
	if info.Security != "vnc-auth" {
		t.Fatalf("VNC helper security = %q, want vnc-auth using separate VNC password", info.Security)
	}
}

func TestNormalizeRemoteTarget(t *testing.T) {
	host, port, err := normalizeRemoteTarget("", 0)
	if err != nil || host != LoopbackHost || port != DefaultPort {
		t.Fatalf("defaults = %q,%d err=%v", host, port, err)
	}
	if host, port, err = normalizeRemoteTarget("192.168.1.8", 5901); err != nil || host != "192.168.1.8" || port != 5901 {
		t.Fatalf("explicit = %q,%d err=%v", host, port, err)
	}
	if _, _, err = normalizeRemoteTarget("-bad", 5900); err == nil {
		t.Fatal("dash host should be rejected")
	}
}

type fakeVNCTunnel struct {
	port      int
	mu        sync.Mutex
	closed    int
	closeOnce sync.Once
}

func (t *fakeVNCTunnel) LocalPort() int { return t.port }
func (t *fakeVNCTunnel) Close() error {
	t.mu.Lock()
	t.closed++
	t.mu.Unlock()
	return nil
}
func (t *fakeVNCTunnel) closeCount() int {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.closed
}

type fakeVNCTunnelOpener struct {
	port int
	err  error

	mu          sync.Mutex
	calls       int
	sshReq      ssh.ResolveRequest
	remoteHost  string
	remotePort  int
	lastTunnel  *fakeVNCTunnel
	openStarted chan struct{}
}

func (o *fakeVNCTunnelOpener) Open(_ context.Context, sshReq ssh.ResolveRequest, remoteHost string, remotePort int) (Tunnel, error) {
	o.mu.Lock()
	o.calls++
	o.sshReq = sshReq
	o.remoteHost = remoteHost
	o.remotePort = remotePort
	o.mu.Unlock()
	if o.openStarted != nil {
		select {
		case o.openStarted <- struct{}{}:
		default:
		}
	}
	if o.err != nil {
		return nil, o.err
	}
	tun := &fakeVNCTunnel{port: o.port}
	o.mu.Lock()
	o.lastTunnel = tun
	o.mu.Unlock()
	return tun, nil
}

func (o *fakeVNCTunnelOpener) snapshot() (calls int, req ssh.ResolveRequest, host string, port int, tunnel *fakeVNCTunnel) {
	o.mu.Lock()
	defer o.mu.Unlock()
	return o.calls, o.sshReq, o.remoteHost, o.remotePort, o.lastTunnel
}

type testVNCSessionSink struct {
	mu      sync.Mutex
	updates []FrameUpdate
	errors  []string
	exits   []int
	notify  chan struct{}
}

func newTestVNCSessionSink() *testVNCSessionSink {
	return &testVNCSessionSink{notify: make(chan struct{}, 1)}
}

func (s *testVNCSessionSink) signal() {
	select {
	case s.notify <- struct{}{}:
	default:
	}
}

func (s *testVNCSessionSink) SendFrame(update FrameUpdate) error {
	s.mu.Lock()
	s.updates = append(s.updates, update)
	s.mu.Unlock()
	s.signal()
	return nil
}

func (s *testVNCSessionSink) SendError(message string) error {
	s.mu.Lock()
	s.errors = append(s.errors, message)
	s.mu.Unlock()
	s.signal()
	return nil
}

func (s *testVNCSessionSink) SendExit(code int) {
	s.mu.Lock()
	s.exits = append(s.exits, code)
	s.mu.Unlock()
	s.signal()
}

func (s *testVNCSessionSink) counts() (updates, errs, exits int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.updates), len(s.errors), len(s.exits)
}

func (s *testVNCSessionSink) updateAt(i int) FrameUpdate {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.updates[i]
}

func (s *testVNCSessionSink) exitCodes() []int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]int(nil), s.exits...)
}

func (s *testVNCSessionSink) errorMessages() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]string(nil), s.errors...)
}

func waitVNCSinkUpdates(t *testing.T, sink *testVNCSessionSink, want int, timeout time.Duration) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for {
		if n, _, _ := sink.counts(); n >= want {
			return
		}
		remaining := time.Until(deadline)
		if remaining <= 0 {
			t.Fatalf("timeout waiting for %d VNC frame updates", want)
		}
		select {
		case <-sink.notify:
		case <-time.After(remaining):
		}
	}
}

func waitVNCSinkFailure(t *testing.T, sink *testVNCSessionSink, timeout time.Duration) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for {
		_, errs, exits := sink.counts()
		if errs > 0 && exits > 0 {
			return
		}
		remaining := time.Until(deadline)
		if remaining <= 0 {
			t.Fatalf("timeout waiting for VNC stream error/exit; errs=%d exits=%d", errs, exits)
		}
		select {
		case <-sink.notify:
		case <-time.After(remaining):
		}
	}
}

func waitStateAtLeast(t *testing.T, sess *Session, states ...SessionState) SessionInfo {
	t.Helper()
	deadline := time.Now().Add(8 * time.Second)
	for {
		info := sess.Info()
		for _, want := range states {
			if info.State == want {
				return info
			}
		}
		if time.Now().After(deadline) {
			t.Fatalf("timeout waiting for VNC session state; last=%+v", info)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestVNCSessionFakeTunnelAuthFramesInputAndDisconnect(t *testing.T) {
	helperPath := os.Getenv("DOCKMOOR_VNC_HELPER")
	if helperPath == "" {
		t.Skip("DOCKMOOR_VNC_HELPER not set; run via Scripts/validate-vnc-h2.sh or validate-vnc-h3.sh")
	}
	server := startTestVNCServer(t, 320, 200, "testpass")
	opener := &fakeVNCTunnelOpener{port: server.port}
	sess, err := NewSession("vnc-h3", SessionOptions{
		HelperPath:   helperPath,
		SSHRequest:   ssh.ResolveRequest{Target: "lab", User: "alice", Port: 2222},
		RemoteHost:   "10.0.0.8",
		RemotePort:   5901,
		Password:     []byte("testpass"),
		Width:        320,
		Height:       200,
		TunnelOpener: opener,
	})
	if err != nil {
		t.Fatalf("NewSession: %v", err)
	}
	defer sess.Close()
	sink := newTestVNCSessionSink()
	sess.Attach(sink)

	running := waitStateAtLeast(t, sess, SessionRunning, SessionFailed)
	if running.State != SessionRunning {
		t.Fatalf("session failed before running: %+v", running)
	}
	calls, req, remoteHost, remotePort, tun := opener.snapshot()
	if calls != 1 || req.Target != "lab" || req.User != "alice" || req.Port != 2222 || remoteHost != "10.0.0.8" || remotePort != 5901 {
		t.Fatalf("unexpected tunnel call: calls=%d req=%+v remote=%s:%d", calls, req, remoteHost, remotePort)
	}
	if running.PID <= 0 || running.Width != 320 || running.Height != 200 || running.Security != "vnc-auth" {
		t.Fatalf("unexpected running info: %+v", running)
	}

	waitVNCSinkUpdates(t, sink, 1, 5*time.Second)
	first := sink.updateAt(0)
	if first.Sequence == 0 || !first.FullFrame || first.FrameWidth != 320 || first.FrameHeight != 200 ||
		len(first.Pixels) != 320*200*4 {
		t.Fatalf("unexpected first VNC frame: seq=%d full=%v %dx%d rect=%dx%d bytes=%d",
			first.Sequence, first.FullFrame, first.FrameWidth, first.FrameHeight, first.Width, first.Height, len(first.Pixels))
	}
	if p := pixelAt(first, 40, 50); p == nil || p[0] != 64 || p[1] != 50 || p[2] != 40 {
		t.Fatalf("pixel(40,50) = %v, want BGRA [64 50 40 _]", p)
	}

	if err := sess.SendKey(KeyEvent{Keysym: 'a', Down: true}); err != nil {
		t.Fatalf("SendKey down: %v", err)
	}
	if err := sess.SendPointer(PointerEvent{X: 50, Y: 40, ButtonMask: 1}); err != nil {
		t.Fatalf("SendPointer: %v", err)
	}
	if err := sess.SendKey(KeyEvent{Keysym: 'a', Down: false}); err != nil {
		t.Fatalf("SendKey up: %v", err)
	}
	deadline := time.Now().Add(3 * time.Second)
	for {
		events := server.events()
		if strings.Contains(events, "key down 97") && strings.Contains(events, "pointer 1 50 40") && strings.Contains(events, "key up 97") {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("server did not record input events: %q", events)
		}
		time.Sleep(20 * time.Millisecond)
	}

	// 等待周期脏块更新，确认会话持续转发增量帧。
	deadline = time.Now().Add(4 * time.Second)
	toggled := false
	for !toggled {
		n, _, _ := sink.counts()
		for i := 1; i < n; i++ {
			if p := pixelAt(sink.updateAt(i), 80, 60); len(p) == 4 {
				toggled = true
				break
			}
		}
		if toggled {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("did not observe toggled (80,60) pixel in VNC session frames")
		}
		time.Sleep(20 * time.Millisecond)
	}

	// 服务器退出后会话应进入 failed，并向流发送 Error + Exit(-1)，隧道关闭。
	server.stop()
	failed := waitStateAtLeast(t, sess, SessionFailed, SessionExited)
	if failed.State != SessionFailed || !strings.Contains(failed.Error, "connection lost") {
		t.Fatalf("failed info = %+v, want failed with connection lost", failed)
	}
	waitVNCSinkFailure(t, sink, 4*time.Second)
	errs := sink.errorMessages()
	exits := sink.exitCodes()
	if len(errs) == 0 || !strings.Contains(errs[len(errs)-1], "connection lost") {
		t.Fatalf("stream errors = %v", errs)
	}
	if len(exits) == 0 || exits[len(exits)-1] != -1 {
		t.Fatalf("stream exits = %v, want trailing -1", exits)
	}
	if tun == nil || tun.closeCount() == 0 {
		t.Fatalf("tunnel was not closed on disconnect: %+v", tun)
	}
	if err := sess.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if tun.closeCount() != 1 {
		t.Fatalf("tunnel close count = %d, want 1", tun.closeCount())
	}
}

func TestVNCSessionCloseAndTunnelFailure(t *testing.T) {
	helperPath := os.Getenv("DOCKMOOR_VNC_HELPER")
	if helperPath == "" {
		t.Skip("DOCKMOOR_VNC_HELPER not set; run via Scripts/validate-vnc-h2.sh or validate-vnc-h3.sh")
	}
	t.Run("close-running-session", func(t *testing.T) {
		server := startTestVNCServer(t, 320, 200, "")
		opener := &fakeVNCTunnelOpener{port: server.port}
		sess, err := NewSession("vnc-close", SessionOptions{
			HelperPath:   helperPath,
			SSHRequest:   ssh.ResolveRequest{Target: "lab"},
			Width:        320,
			Height:       200,
			TunnelOpener: opener,
		})
		if err != nil {
			t.Fatalf("NewSession: %v", err)
		}
		sink := newTestVNCSessionSink()
		sess.Attach(sink)
		if running := waitStateAtLeast(t, sess, SessionRunning, SessionFailed); running.State != SessionRunning {
			t.Fatalf("session failed: %+v", running)
		}
		if running := sess.Info(); running.Security != "none" {
			t.Fatalf("security = %q, want none", running.Security)
		}
		if err := sess.Close(); err != nil {
			t.Fatalf("Close: %v", err)
		}
		if info := sess.Info(); info.State != SessionExited {
			t.Fatalf("state after Close = %s, want exited", info.State)
		}
		_, _, exits := sink.counts()
		if exits == 0 || sink.exitCodes()[exits-1] != 0 {
			t.Fatalf("exit codes = %v, want trailing 0", sink.exitCodes())
		}
		_, _, _, _, tun := opener.snapshot()
		if tun == nil || tun.closeCount() != 1 {
			t.Fatalf("tunnel not closed exactly once: %+v", tun)
		}
	})

	t.Run("tunnel-open-failure", func(t *testing.T) {
		openErr := errors.New("vnc: SSH tunnel failed: permission denied (publickey)")
		opener := &fakeVNCTunnelOpener{err: openErr}
		sess, err := NewSession("vnc-tunnel-fail", SessionOptions{
			HelperPath:   helperPath,
			SSHRequest:   ssh.ResolveRequest{Target: "lab"},
			Width:        320,
			Height:       200,
			TunnelOpener: opener,
		})
		if err != nil {
			t.Fatalf("NewSession: %v", err)
		}
		defer sess.Close()
		sink := newTestVNCSessionSink()
		sess.Attach(sink)
		failed := waitStateAtLeast(t, sess, SessionFailed, SessionRunning)
		if failed.State != SessionFailed || !strings.Contains(failed.Error, "tunnel failed") {
			t.Fatalf("failed info = %+v", failed)
		}
		waitVNCSinkFailure(t, sink, 3*time.Second)
		if _, _, _, _, tun := opener.snapshot(); tun != nil {
			t.Fatalf("no tunnel should be stored on open failure: %+v", tun)
		}
		if info := sess.Info(); info.PID != 0 {
			t.Fatalf("helper pid = %d, want 0 (helper must not start without tunnel)", info.PID)
		}
	})
}
