//go:build !windows

package ssh

import (
	"context"
	"errors"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"dockmoor/core/internal/pty"
)

// shortTempDir 使用 /tmp 下的短目录，避免 t.TempDir() 在 macOS 上生成
// 超过 Unix socket 104 字节上限的路径。
func shortTempDir(t *testing.T) string {
	t.Helper()
	dir, err := os.MkdirTemp("/tmp", "dmctl-")
	if err != nil {
		t.Fatalf("MkdirTemp: %v", err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	return dir
}

func newControlTestManager(t *testing.T, dir string) (*ControlManager, *Resolver) {
	t.Helper()
	resolver, err := NewResolver("/usr/bin/ssh", filepath.Join(t.TempDir(), "config"))
	if err != nil {
		t.Fatalf("NewResolver: %v", err)
	}
	m, err := NewControlManager(resolver, dir)
	if err != nil {
		t.Fatalf("NewControlManager(%q): %v", dir, err)
	}
	return m, resolver
}

func listenUnixRaw(t *testing.T, path string) *net.UnixListener {
	t.Helper()
	addr := &net.UnixAddr{Name: path, Net: "unix"}
	ln, err := net.ListenUnix("unix", addr)
	if err != nil {
		t.Fatalf("ListenUnix(%q): %v", path, err)
	}
	if err := os.Chmod(path, 0o777); err != nil {
		t.Fatalf("Chmod(%q): %v", path, err)
	}
	return ln
}

func createDeadUnixSocket(t *testing.T, path string) {
	t.Helper()
	addr := &net.UnixAddr{Name: path, Net: "unix"}
	ln, err := net.ListenUnix("unix", addr)
	if err != nil {
		t.Fatalf("ListenUnix(%q): %v", path, err)
	}
	ln.SetUnlinkOnClose(false)
	if err := ln.Close(); err != nil {
		t.Fatalf("close dead listener: %v", err)
	}
	if info, err := os.Lstat(path); err != nil || info.Mode()&os.ModeSocket == 0 {
		t.Fatalf("dead socket %q missing or not a socket: info=%v err=%v", path, info, err)
	}
}

func waitForLeaseReady(t *testing.T, lease *ControlLease) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if err := lease.WaitReady(ctx); err != nil {
		t.Fatalf("WaitReady: %v", err)
	}
}

func TestControlManagerSocketPathAndPrivateDir(t *testing.T) {
	base := shortTempDir(t)
	dir := filepath.Join(base, "Dockmoor", "control")
	m, _ := newControlTestManager(t, dir)
	defer func() { _ = m.Close() }()

	info, err := os.Stat(dir)
	if err != nil {
		t.Fatalf("stat control dir: %v", err)
	}
	if info.Mode().Perm() != 0o700 {
		t.Fatalf("control dir mode = %04o, want 0700", info.Mode().Perm())
	}

	req := ResolveRequest{Target: "host.example", User: "alice", Port: 2222}
	p1, err := m.SocketPath(req)
	if err != nil {
		t.Fatalf("SocketPath: %v", err)
	}
	p2, err := m.SocketPath(req)
	if err != nil || p1 != p2 {
		t.Fatalf("SocketPath not deterministic: %q vs %q (err=%v)", p1, p2, err)
	}
	if filepath.Dir(p1) != dir || !strings.HasPrefix(filepath.Base(p1), controlSocketPrefix) || !strings.HasSuffix(p1, ".sock") {
		t.Fatalf("unexpected socket path %q", p1)
	}
	if len(p1) > maxControlSocketPathBytes {
		t.Fatalf("socket path length = %d, max %d", len(p1), maxControlSocketPathBytes)
	}
	for _, secret := range []string{"host.example", "alice"} {
		if strings.Contains(filepath.Base(p1), secret) {
			t.Fatalf("socket basename %q leaks %q", filepath.Base(p1), secret)
		}
	}

	otherConfig := filepath.Join(base, "other-config")
	if err := os.WriteFile(otherConfig, []byte("Host *\n"), 0o600); err != nil {
		t.Fatalf("WriteFile other-config: %v", err)
	}
	variants := []ResolveRequest{
		{Target: "other.example", User: "alice", Port: 2222},
		{Target: "host.example", User: "bob", Port: 2222},
		{Target: "host.example", User: "alice", Port: 2223},
		{Target: "host.example", User: "alice", Port: 2222, ConfigPath: otherConfig},
	}
	seen := map[string]bool{p1: true}
	for _, variant := range variants {
		p, err := m.SocketPath(variant)
		if err != nil {
			t.Fatalf("SocketPath(%+v): %v", variant, err)
		}
		if seen[p] {
			t.Fatalf("SocketPath collision for %+v -> %q", variant, p)
		}
		seen[p] = true
	}

	if _, err := m.SocketPath(ResolveRequest{}); !errors.Is(err, ErrInvalidTarget) {
		t.Fatalf("SocketPath(empty target) error = %v, want ErrInvalidTarget", err)
	}
	if _, err := NewControlManager(nil, dir); err == nil {
		t.Fatal("NewControlManager(nil, dir) returned nil error")
	}
	resolver, _ := NewResolver("/usr/bin/ssh", filepath.Join(base, "config"))
	if _, err := NewControlManager(resolver, "relative/control"); err == nil {
		t.Fatal("NewControlManager(relative dir) returned nil error")
	}
}

func TestControlManagerReuseSocketPermsAndCleanup(t *testing.T) {
	dir := filepath.Join(shortTempDir(t), "control")
	m, _ := newControlTestManager(t, dir)
	defer func() { _ = m.Close() }()

	req := ResolveRequest{Target: "host.example", User: "alice", Port: 2222}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()

	master, err := m.Acquire(ctx, req)
	if err != nil {
		t.Fatalf("Acquire master: %v", err)
	}
	if !master.IsMaster() || master.Role() != ControlRoleMaster {
		t.Fatalf("first lease role = %q, want master", master.Role())
	}
	path := master.SocketPath()
	wantPath, _ := m.SocketPath(req)
	if path != wantPath {
		t.Fatalf("lease socket path = %q, want %q", path, wantPath)
	}
	if opts := master.SessionOptions(); opts.ControlMaster != "yes" || opts.ControlPath != path {
		t.Fatalf("master options = %+v", opts)
	}

	// 模拟 omp 主进程创建 mux socket：故意放宽为 0777，管理器应收紧到 0600。
	ln := listenUnixRaw(t, path)
	defer func() { _ = ln.Close() }()
	master.Started()
	waitForLeaseReady(t, master)

	info, err := os.Lstat(path)
	if err != nil {
		t.Fatalf("stat ready socket: %v", err)
	}
	if info.Mode()&os.ModeSocket == 0 {
		t.Fatalf("ready path mode = %v, want socket", info.Mode())
	}
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("ready socket mode = %04o, want 0600", info.Mode().Perm())
	}
	if dirInfo, _ := os.Stat(dir); dirInfo.Mode().Perm() != 0o700 {
		t.Fatalf("control dir mode = %04o, want 0700", dirInfo.Mode().Perm())
	}

	slave1, err := m.Acquire(ctx, req)
	if err != nil {
		t.Fatalf("Acquire slave1: %v", err)
	}
	slave2, err := m.Acquire(ctx, req)
	if err != nil {
		t.Fatalf("Acquire slave2: %v", err)
	}
	for i, slave := range []*ControlLease{slave1, slave2} {
		if slave.IsMaster() || slave.Role() != ControlRoleSlave {
			t.Fatalf("slave%d role = %q, want slave", i+1, slave.Role())
		}
		if slave.SocketPath() != path {
			t.Fatalf("slave%d socket = %q, want shared %q", i+1, slave.SocketPath(), path)
		}
		opts := slave.SessionOptions()
		if opts.ControlMaster != "no" || opts.ControlPath != path {
			t.Fatalf("slave%d options = %+v", i+1, opts)
		}
		if err := slave.WaitReady(ctx); err != nil {
			t.Fatalf("slave%d WaitReady: %v", i+1, err)
		}
	}

	// 从连接释放不影响主连接与 socket。
	slave1.Release()
	slave2.Release()
	if _, err := os.Lstat(path); err != nil {
		t.Fatalf("socket disappeared after slave release: %v", err)
	}

	// 主连接释放（模拟断开）必须删除 socket，且重复释放安全。
	master.Release()
	master.Release()
	if _, err := os.Lstat(path); !os.IsNotExist(err) {
		t.Fatalf("socket still exists after master release: err=%v", err)
	}

	// 断开后再次连接应重新成为主连接（而非复用已死亡槽位）。
	next, err := m.Acquire(ctx, req)
	if err != nil {
		t.Fatalf("Acquire after cleanup: %v", err)
	}
	if !next.IsMaster() || next.SocketPath() != path {
		t.Fatalf("next lease = (%q, %q), want master %q", next.Role(), next.SocketPath(), path)
	}
	next.Fail(errors.New("simulated start failure"))
	if _, err := os.Lstat(path); !os.IsNotExist(err) {
		t.Fatalf("socket exists after master Fail: err=%v", err)
	}
}

func TestControlManagerWaiterBecomesSlaveWhenReady(t *testing.T) {
	dir := filepath.Join(shortTempDir(t), "control")
	m, _ := newControlTestManager(t, dir)
	defer func() { _ = m.Close() }()
	req := ResolveRequest{Target: "wait.example", User: "alice", Port: 2222}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()

	master, err := m.Acquire(ctx, req)
	if err != nil {
		t.Fatalf("Acquire master: %v", err)
	}
	type result struct {
		lease *ControlLease
		err   error
	}
	resCh := make(chan result, 1)
	started := make(chan struct{})
	go func() {
		close(started)
		lease, err := m.Acquire(ctx, req)
		resCh <- result{lease: lease, err: err}
	}()
	<-started
	select {
	case res := <-resCh:
		t.Fatalf("waiter returned before master ready: %+v", res)
	case <-time.After(80 * time.Millisecond):
	}

	ln := listenUnixRaw(t, master.SocketPath())
	defer func() { _ = ln.Close() }()
	master.Started()
	waitForLeaseReady(t, master)

	res := <-resCh
	if res.err != nil || res.lease == nil {
		t.Fatalf("waiter Acquire = (%v, %v), want slave lease", res.lease, res.err)
	}
	if !res.lease.IsMaster() == false || res.lease.SocketPath() != master.SocketPath() {
		t.Fatalf("waiter lease = (%q, %q), want slave sharing %q", res.lease.Role(), res.lease.SocketPath(), master.SocketPath())
	}
	res.lease.Release()
	master.Release()
}

func TestControlManagerWaiterRetriesAsMasterOnFailure(t *testing.T) {
	dir := filepath.Join(shortTempDir(t), "control")
	m, _ := newControlTestManager(t, dir)
	defer func() { _ = m.Close() }()
	req := ResolveRequest{Target: "retry.example", User: "alice", Port: 2222}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()

	master, err := m.Acquire(ctx, req)
	if err != nil {
		t.Fatalf("Acquire master: %v", err)
	}
	type result struct {
		lease *ControlLease
		err   error
	}
	resCh := make(chan result, 1)
	started := make(chan struct{})
	go func() {
		close(started)
		lease, err := m.Acquire(ctx, req)
		resCh <- result{lease: lease, err: err}
	}()
	<-started
	select {
	case res := <-resCh:
		t.Fatalf("waiter returned before master failed: %+v", res)
	case <-time.After(60 * time.Millisecond):
	}

	master.Fail(errors.New("host key rejected"))
	res := <-resCh
	if res.err != nil || res.lease == nil {
		t.Fatalf("waiter Acquire after master failure = (%v, %v), want new master lease", res.lease, res.err)
	}
	if !res.lease.IsMaster() || res.lease.SocketPath() != master.SocketPath() {
		t.Fatalf("waiter lease = (%q, %q), want master %q", res.lease.Role(), res.lease.SocketPath(), master.SocketPath())
	}
	res.lease.Release()
}

func TestControlManagerCleansStaleSocketsOnly(t *testing.T) {
	dir := filepath.Join(shortTempDir(t), "control")
	m, resolver := newControlTestManager(t, dir)
	req := ResolveRequest{Target: "stale.example", User: "alice", Port: 2222}
	path, err := m.SocketPath(req)
	if err != nil {
		t.Fatalf("SocketPath: %v", err)
	}

	// 普通文件即使名字匹配 mux 前缀也绝不能删除。
	ordinary := filepath.Join(dir, "m-regular-file.sock")
	if err := os.WriteFile(ordinary, []byte("keep"), 0o600); err != nil {
		t.Fatalf("WriteFile ordinary: %v", err)
	}
	// 放宽目录权限，CleanupStaleSockets/NewControlManager 应重新收紧为 0700。
	if err := os.Chmod(dir, 0o755); err != nil {
		t.Fatalf("chmod dir: %v", err)
	}
	createDeadUnixSocket(t, path)
	if err := os.Chmod(path, 0o777); err != nil {
		t.Fatalf("chmod dead socket: %v", err)
	}

	removed, err := m.CleanupStaleSockets()
	if err != nil {
		t.Fatalf("CleanupStaleSockets: %v", err)
	}
	if removed != 1 {
		t.Fatalf("CleanupStaleSockets removed = %d, want 1", removed)
	}
	if _, err := os.Lstat(path); !os.IsNotExist(err) {
		t.Fatalf("stale socket still exists: err=%v", err)
	}
	if data, err := os.ReadFile(ordinary); err != nil || string(data) != "keep" {
		t.Fatalf("ordinary file was touched: data=%q err=%v", data, err)
	}
	if info, _ := os.Stat(dir); info.Mode().Perm() != 0o700 {
		t.Fatalf("control dir mode after cleanup = %04o, want 0700", info.Mode().Perm())
	}

	// 新管理器创建时也应清理上一次遗留的死 socket。
	_ = m.Close()
	createDeadUnixSocket(t, path)
	m2, err := NewControlManager(resolver, dir)
	if err != nil {
		t.Fatalf("NewControlManager with stale socket: %v", err)
	}
	defer func() { _ = m2.Close() }()
	if _, err := os.Lstat(path); !os.IsNotExist(err) {
		t.Fatalf("constructor did not remove stale socket: err=%v", err)
	}
	if _, err := os.Stat(ordinary); err != nil {
		t.Fatalf("constructor removed ordinary file: %v", err)
	}
}

func TestControlManagerAcquireRemovesStaleSocketBeforeMaster(t *testing.T) {
	dir := filepath.Join(shortTempDir(t), "control")
	m, _ := newControlTestManager(t, dir)
	defer func() { _ = m.Close() }()
	req := ResolveRequest{Target: "dead.example", User: "alice", Port: 2222}
	path, _ := m.SocketPath(req)
	createDeadUnixSocket(t, path)

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	lease, err := m.Acquire(ctx, req)
	if err != nil {
		t.Fatalf("Acquire with dead socket: %v", err)
	}
	if !lease.IsMaster() {
		t.Fatalf("lease role = %q, want master", lease.Role())
	}
	if _, err := os.Lstat(path); !os.IsNotExist(err) {
		t.Fatalf("dead socket not removed before master start: err=%v", err)
	}
	lease.Release()
}

func TestControlManagerCloseRejectsAcquireAndCleans(t *testing.T) {
	dir := filepath.Join(shortTempDir(t), "control")
	m, _ := newControlTestManager(t, dir)
	req := ResolveRequest{Target: "close.example", User: "alice", Port: 2222}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()

	master, err := m.Acquire(ctx, req)
	if err != nil {
		t.Fatalf("Acquire: %v", err)
	}
	ln := listenUnixRaw(t, master.SocketPath())
	defer func() { _ = ln.Close() }()
	master.Started()
	waitForLeaseReady(t, master)
	path := master.SocketPath()

	if err := m.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if _, err := os.Lstat(path); !os.IsNotExist(err) {
		t.Fatalf("socket still exists after Close: err=%v", err)
	}
	if _, err := m.Acquire(ctx, req); !errors.Is(err, ErrControlMasterClosed) {
		t.Fatalf("Acquire after Close error = %v, want ErrControlMasterClosed", err)
	}
	// 晚到的 Release 必须安全（幂等，不误删其他文件）。
	master.Release()
	if err := m.Close(); err != nil {
		t.Fatalf("second Close: %v", err)
	}
}

func TestStartSessionWithOptionsControlMasterArgs(t *testing.T) {
	dir := t.TempDir()
	configPath := writeTestConfig(t, dir, "config", "Host *\n  User fallback\n")
	script := `#!/bin/sh
printf 'ARGS:'; for a in "$@"; do printf '[%s]' "$a"; done; printf '\n'
exit 0
`
	sshPath := writeFakeSSH(t, dir, "fake-ssh", script)
	resolver, err := NewResolver(sshPath, configPath)
	if err != nil {
		t.Fatalf("NewResolver: %v", err)
	}
	req := ResolveRequest{Target: "host.example", User: "alice", Port: 2222}
	controlPath := filepath.Join(dir, "control dir", "mux-test.sock")

	tests := []struct {
		name string
		opts SessionOptions
		want string
	}{
		{
			name: "master",
			opts: SessionOptions{ControlPath: controlPath, ControlMaster: "yes"},
			want: "ARGS:[-o][RequestTTY=force][-F][" + configPath + "][-l][alice][-p][2222]" +
				"[-o][StrictHostKeyChecking=yes][-M][-S][" + controlPath + "]" +
				"[-o][ControlMaster=yes][-o][ControlPersist=no][--][host.example]",
		},
		{
			name: "slave",
			opts: SessionOptions{ControlPath: controlPath, ControlMaster: "no"},
			want: "ARGS:[-o][RequestTTY=force][-F][" + configPath + "][-l][alice][-p][2222]" +
				"[-o][StrictHostKeyChecking=yes][-S][" + controlPath + "]" +
				"[-o][ControlMaster=no][-o][ControlPersist=no][--][host.example]",
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			term, err := resolver.StartSessionWithOptions(req, "", pty.Size{Cols: 80, Rows: 24}, tc.opts)
			if err != nil {
				t.Fatalf("StartSessionWithOptions: %v", err)
			}
			capture := startPTYCapture(term)
			out := capture.waitFor(t, tc.want, 5*time.Second)
			if _, err := term.Wait(); err != nil {
				t.Fatalf("Wait: %v (out=%s)", err, out)
			}
			_ = term.Close()
			if strings.Contains(out, "[-tt]") {
				t.Fatalf("mux session must not use -tt (breaks OpenSSH mux master):\n%s", out)
			}
			if strings.Contains(out, "ControlPath=") {
				t.Fatalf("ControlPath option breaks paths with spaces; must use -S:\n%s", out)
			}
		})
	}

	invalid := []SessionOptions{
		{ControlPath: "relative.sock", ControlMaster: "yes"},
		{ControlPath: controlPath, ControlMaster: "auto"},
		{ControlPath: controlPath, ControlMaster: ""},
		{ControlMaster: "yes"},
		{ControlPath: "", ControlMaster: "no"},
	}
	for _, opts := range invalid {
		if _, err := resolver.StartSessionWithOptions(req, "", pty.Size{Cols: 80, Rows: 24}, opts); err == nil {
			t.Fatalf("StartSessionWithOptions(%+v) returned nil error, want validation error", opts)
		}
	}
}

func TestControlManagerActiveSocket(t *testing.T) {
	dir := filepath.Join(shortTempDir(t), "control")
	m, _ := newControlTestManager(t, dir)
	defer func() { _ = m.Close() }()
	req := ResolveRequest{Target: "forward.example", User: "alice", Port: 2222}

	path, active, err := m.ActiveSocket(req)
	if err != nil {
		t.Fatalf("ActiveSocket before master: %v", err)
	}
	if active {
		t.Fatal("ActiveSocket reported active before any master acquired")
	}
	wantPath, _ := m.SocketPath(req)
	if path != wantPath {
		t.Fatalf("ActiveSocket path = %q, want %q", path, wantPath)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	master, err := m.Acquire(ctx, req)
	if err != nil {
		t.Fatalf("Acquire: %v", err)
	}
	if _, active, err = m.ActiveSocket(req); err != nil || active {
		t.Fatalf("ActiveSocket before ready = (%v, %v), want false/nil", active, err)
	}

	ln := listenUnixRaw(t, master.SocketPath())
	master.Started()
	waitForLeaseReady(t, master)
	if gotPath, gotActive, err := m.ActiveSocket(req); err != nil || !gotActive || gotPath != master.SocketPath() {
		t.Fatalf("ActiveSocket when ready = (%q, %v, %v), want (%q, true, nil)", gotPath, gotActive, err, master.SocketPath())
	}
	if !m.SocketAlive(master.SocketPath()) {
		t.Fatal("SocketAlive = false for live mux socket")
	}

	// 主连接 socket 消失后不再报告活跃。
	_ = ln.Close()
	if m.SocketAlive(master.SocketPath()) {
		t.Fatal("SocketAlive = true after listener closed")
	}
	if _, active, err := m.ActiveSocket(req); err != nil || active {
		t.Fatalf("ActiveSocket after socket closed = (%v, %v), want false/nil", active, err)
	}
	master.Release()

	if m.SocketAlive(filepath.Join(dir, "missing.sock")) {
		t.Fatal("SocketAlive = true for missing path")
	}
}
