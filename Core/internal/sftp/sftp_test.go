//go:build !windows

package sftp

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	pkgsftp "github.com/pkg/sftp"

	"dockmoor/core/internal/ssh"
)

// TestSFTPHelperProcess 由假 ssh 脚本拉起，作为 pkg/sftp 服务端通过
// stdin/stdout 提供本地临时目录的 SFTP 服务。使用 os.Exit 避免 go test
// 把 PASS 等文本写到协议流里。
func TestSFTPHelperProcess(t *testing.T) {
	if os.Getenv("DOCKMOOR_SFTP_HELPER") != "1" {
		return
	}
	root := os.Getenv("DOCKMOOR_SFTP_ROOT")
	rwc := &stdioReadWriteCloser{reader: os.Stdin, writer: os.Stdout}
	server, err := pkgsftp.NewServer(rwc, pkgsftp.WithServerWorkingDirectory(root))
	if err != nil {
		fmt.Fprintln(os.Stderr, "sftp helper:", err)
		os.Exit(1)
	}
	if err := server.Serve(); err != nil && !errors.Is(err, io.EOF) {
		fmt.Fprintln(os.Stderr, "sftp helper serve:", err)
		os.Exit(1)
	}
	os.Exit(0)
}

type stdioReadWriteCloser struct {
	reader io.Reader
	writer io.Writer
}

func (s *stdioReadWriteCloser) Read(p []byte) (int, error)  { return s.reader.Read(p) }
func (s *stdioReadWriteCloser) Write(p []byte) (int, error) { return s.writer.Write(p) }
func (s *stdioReadWriteCloser) Close() error                { return nil }

type fakeMux struct {
	mu      sync.Mutex
	active  bool
	socket  string
	alive   bool
	lastReq ssh.ResolveRequest
}

func (f *fakeMux) ActiveSocket(req ssh.ResolveRequest) (string, bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.lastReq = req
	return f.socket, f.active, nil
}

func (f *fakeMux) SocketAlive(path string) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return path == f.socket && f.alive
}

type sftpTestEnv struct {
	dir       string
	root      string
	scriptDir string
	argsLog   string
	envLog    string
	secretLog string
	resolver  *ssh.Resolver
}

func shellQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", "'\\''") + "'"
}

func newSFTPTestEnv(t *testing.T) *sftpTestEnv {
	t.Helper()
	base := t.TempDir()
	root := filepath.Join(base, "root")
	if err := os.MkdirAll(root, 0o700); err != nil {
		t.Fatalf("mkdir root: %v", err)
	}
	scriptDir := filepath.Join(base, "bin")
	if err := os.MkdirAll(scriptDir, 0o700); err != nil {
		t.Fatalf("mkdir bin: %v", err)
	}
	exe, err := os.Executable()
	if err != nil {
		t.Fatalf("os.Executable: %v", err)
	}
	logPath := filepath.Join(base, "args.log")
	envLogPath := filepath.Join(base, "env.log")
	secretLogPath := filepath.Join(base, "secret.log")
	askpassPath := filepath.Join(scriptDir, "fake-askpass")
	if err := os.WriteFile(askpassPath, []byte("#!/bin/sh\nexit 0\n"), 0o700); err != nil {
		t.Fatalf("write fake askpass: %v", err)
	}
	bin := filepath.Join(scriptDir, "fake-ssh")
	script := fmt.Sprintf(`#!/bin/sh
printf '%%s\n' "$*" >> %s
env > %s
if [ -n "$SSH_ASKPASS" ]; then
  cat <&3 > %s
fi
if [ -f %s ]; then
  echo 'Host key verification failed.' >&2
  exit 255
fi
DOCKMOOR_SFTP_HELPER=1 DOCKMOOR_SFTP_ROOT=%s exec %s -test.run='^TestSFTPHelperProcess$'
`, shellQuote(logPath), shellQuote(envLogPath), shellQuote(secretLogPath), shellQuote(filepath.Join(base, "fail_open")),
		shellQuote(root), shellQuote(exe))
	if err := os.WriteFile(bin, []byte(script), 0o700); err != nil {
		t.Fatalf("write fake ssh: %v", err)
	}
	resolver, err := ssh.NewResolverWithAskpass(bin, filepath.Join(base, "no-config"), askpassPath)
	if err != nil {
		t.Fatalf("NewResolverWithAskpass: %v", err)
	}
	return &sftpTestEnv{
		dir:       base,
		root:      root,
		scriptDir: scriptDir,
		argsLog:   logPath,
		envLog:    envLogPath,
		secretLog: secretLogPath,
		resolver:  resolver,
	}
}

func (e *sftpTestEnv) failOpen(t *testing.T) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(e.dir, "fail_open"), []byte("1"), 0o600); err != nil {
		t.Fatalf("touch fail_open: %v", err)
	}
}

func (e *sftpTestEnv) clearFailOpen(t *testing.T) {
	t.Helper()
	_ = os.Remove(filepath.Join(e.dir, "fail_open"))
}

func (e *sftpTestEnv) args() string {
	data, err := os.ReadFile(e.argsLog)
	if err != nil {
		return ""
	}
	return string(data)
}

func (e *sftpTestEnv) envText() string {
	data, err := os.ReadFile(e.envLog)
	if err != nil {
		return ""
	}
	return string(data)
}

func (e *sftpTestEnv) secretText() string {
	data, err := os.ReadFile(e.secretLog)
	if err != nil {
		return ""
	}
	return string(data)
}

func seedListingTree(t *testing.T, root string) {
	t.Helper()
	mustMkdir := func(rel string) {
		if err := os.MkdirAll(filepath.Join(root, rel), 0o700); err != nil {
			t.Fatalf("mkdir %s: %v", rel, err)
		}
	}
	mustWrite := func(rel, content string) {
		if err := os.WriteFile(filepath.Join(root, rel), []byte(content), 0o600); err != nil {
			t.Fatalf("write %s: %v", rel, err)
		}
	}
	mustMkdir("alpha")
	mustMkdir("Beta")
	mustWrite("alpha/inside.md", "hello")
	mustWrite("Alpha.txt", "a")
	mustWrite("zeta.txt", "12345")
	if err := os.Symlink("zeta.txt", filepath.Join(root, "link")); err != nil {
		t.Fatalf("symlink: %v", err)
	}
}

func waitForCondition(t *testing.T, timeout time.Duration, description string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(15 * time.Millisecond)
	}
	t.Fatalf("timeout waiting for %s", description)
}

func processAlive(pid int) bool {
	if pid <= 0 {
		return false
	}
	err := syscall.Kill(pid, 0)
	return err == nil || errors.Is(err, syscall.EPERM)
}

func TestSFTPArgs(t *testing.T) {
	req := ssh.ResolveRequest{Target: "host.example", User: "alice", Port: 2222}
	got := standaloneArgs("/tmp/cfg", true, req, false)
	want := []string{
		"-o", "StrictHostKeyChecking=yes",
		"-o", "BatchMode=yes",
		"-o", "ControlMaster=no",
		"-o", "ControlPath=none",
		"-o", "ControlPersist=no",
		"-F", "/tmp/cfg",
		"-l", "alice",
		"-p", "2222",
		"-s", "--", "host.example", "sftp",
	}
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Fatalf("standalone args = %v, want %v", got, want)
	}

	got = standaloneArgs("", false, ssh.ResolveRequest{Target: "host.example"}, false)
	if strings.Contains(strings.Join(got, " "), "-F ") ||
		strings.Contains(strings.Join(got, " "), "-l ") ||
		strings.Contains(strings.Join(got, " "), "-p ") {
		t.Fatalf("standalone args without optional fields = %v", got)
	}
	if got[len(got)-3] != "--" || got[len(got)-2] != "host.example" || got[len(got)-1] != "sftp" {
		t.Fatalf("standalone args tail = %v", got)
	}

	mux := muxArgs("/tmp/mux.sock", "host.example")
	joined := strings.Join(mux, " ")
	for _, token := range []string{"-F /dev/null", "-S /tmp/mux.sock", "-o ControlMaster=no", "-o ControlPersist=no", "-s -- host.example sftp"} {
		if !strings.Contains(joined, token) {
			t.Fatalf("mux args %q missing %q", joined, token)
		}
	}
}

func TestSFTPAskpassArgsAndSavedSecretInjection(t *testing.T) {
	req := ssh.ResolveRequest{Target: "host.example", User: "alice", Port: 2222}
	got := standaloneArgs("/tmp/cfg", true, req, true)
	joined := strings.Join(got, " ")
	for _, token := range []string{"-o BatchMode=no", "-o NumberOfPasswordPrompts=1", "-o StrictHostKeyChecking=yes"} {
		if !strings.Contains(joined, token) {
			t.Fatalf("askpass args %q missing %q", joined, token)
		}
	}
	if strings.Contains(joined, "BatchMode=yes") {
		t.Fatalf("askpass args must not contain BatchMode=yes: %q", joined)
	}

	env := newSFTPTestEnv(t)
	m := NewManager(env.resolver, nil)
	defer m.Close()
	secret := "sftp-fd3-secret"
	info, err := m.OpenWithOptions(context.Background(), ssh.ResolveRequest{Target: "host.example"}, OpenOptions{Secret: secret})
	if err != nil {
		t.Fatalf("OpenWithOptions with saved secret: %v", err)
	}
	defer func() { _ = m.CloseSession(info.ID) }()
	if info.Mode != ModeProcess {
		t.Fatalf("mode = %q, want process", info.Mode)
	}
	args := env.args()
	if !strings.Contains(args, "-o BatchMode=no") || !strings.Contains(args, "-o NumberOfPasswordPrompts=1") {
		t.Fatalf("fake ssh args missing askpass settings: %q", args)
	}
	if strings.Contains(args, secret) {
		t.Fatalf("secret leaked into ssh argv: %q", args)
	}
	envText := env.envText()
	if !strings.Contains(envText, "SSH_ASKPASS=") || !strings.Contains(envText, "SSH_ASKPASS_REQUIRE=force") {
		t.Fatalf("askpass env missing from ssh environment:\n%s", envText)
	}
	if strings.Contains(envText, secret) {
		t.Fatalf("secret leaked into ssh environment:\n%s", envText)
	}
	if got := strings.TrimSpace(env.secretText()); got != secret {
		t.Fatalf("fd 3 secret = %q, want %q", got, secret)
	}
}

func TestOpenListAndClose(t *testing.T) {
	env := newSFTPTestEnv(t)
	seedListingTree(t, env.root)
	m := NewManager(env.resolver, nil)
	defer m.Close()

	info, err := m.Open(context.Background(), ssh.ResolveRequest{
		Target: "host.example",
		User:   "alice",
		Port:   2222,
	})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	if info.ID != "sftp-1" || info.Target != "host.example" || info.State != StateConnected ||
		info.Mode != ModeProcess || info.PID <= 0 || info.CreatedAt <= 0 {
		t.Fatalf("Open info = %+v", info)
	}
	realRoot, _ := filepath.EvalSymlinks(env.root)
	realHome, _ := filepath.EvalSymlinks(info.Home)
	if realHome != realRoot {
		t.Fatalf("Home = %q (resolved %q), want root %q", info.Home, realHome, realRoot)
	}

	args := env.args()
	for _, token := range []string{"-o StrictHostKeyChecking=yes", "-o BatchMode=yes", "-o ControlMaster=no", "-o ControlPath=none", "-l alice", "-p 2222", "-s -- host.example sftp"} {
		if !strings.Contains(args, token) {
			t.Fatalf("ssh args = %q, missing %q", args, token)
		}
	}
	envText := env.envText()
	if !strings.Contains(envText, "PATH=/usr/bin:/bin:/usr/sbin:/sbin\n") {
		t.Fatalf("minimal env missing fixed PATH:\n%s", envText)
	}
	if strings.Contains(envText, "SSH_ASKPASS") || strings.Contains(envText, "DISPLAY=") {
		t.Fatalf("minimal env contains forbidden variables:\n%s", envText)
	}

	listing, err := m.List(context.Background(), info.ID, "")
	if err != nil {
		t.Fatalf("List home: %v", err)
	}
	wantParent := ""
	if listing.Path != "/" {
		wantParent = filepath.Dir(listing.Path)
	}
	if listing.Path != info.Home || listing.Parent != wantParent {
		t.Fatalf("listing path/parent = %+v (want parent %q)", listing, wantParent)
	}
	if listing.Truncated {
		t.Fatal("listing unexpectedly truncated")
	}
	var names []string
	for _, entry := range listing.Entries {
		names = append(names, entry.Name)
	}
	wantNames := []string{"alpha", "Beta", "Alpha.txt", "link", "zeta.txt"}
	if fmt.Sprint(names) != fmt.Sprint(wantNames) {
		t.Fatalf("entry names = %v, want %v", names, wantNames)
	}
	byName := make(map[string]Entry)
	for _, entry := range listing.Entries {
		byName[entry.Name] = entry
	}
	if !byName["alpha"].IsDir || byName["alpha"].Path != filepath.Join(listing.Path, "alpha") {
		t.Fatalf("alpha entry = %+v", byName["alpha"])
	}
	if byName["zeta.txt"].IsDir || byName["zeta.txt"].Size != 5 || byName["zeta.txt"].Mode == "" || byName["zeta.txt"].Modified <= 0 {
		t.Fatalf("zeta entry = %+v", byName["zeta.txt"])
	}
	if !byName["link"].IsSymlink || byName["link"].IsDir {
		t.Fatalf("symlink entry = %+v", byName["link"])
	}

	sub, err := m.List(context.Background(), info.ID, byName["alpha"].Path)
	if err != nil {
		t.Fatalf("List subdir: %v", err)
	}
	if sub.Path != filepath.Join(listing.Path, "alpha") || sub.Parent != listing.Path ||
		len(sub.Entries) != 1 || sub.Entries[0].Name != "inside.md" || sub.Entries[0].Path != filepath.Join(sub.Path, "inside.md") {
		t.Fatalf("sub listing = %+v", sub)
	}

	if _, err := m.List(context.Background(), info.ID, "relative/path"); !errors.Is(err, ErrInvalidPath) {
		t.Fatalf("relative path error = %v, want ErrInvalidPath", err)
	}
	if _, err := m.List(context.Background(), info.ID, "/definitely-not-existing-dockmoor"); !errors.Is(err, ErrOperationFailed) {
		t.Fatalf("missing path error = %v, want ErrOperationFailed", err)
	}

	pid := info.PID
	if err := m.CloseSession(info.ID); err != nil {
		t.Fatalf("CloseSession: %v", err)
	}
	waitForCondition(t, 2*time.Second, "ssh process exit", func() bool { return !processAlive(pid) })
	if _, err := m.List(context.Background(), info.ID, info.Home); !errors.Is(err, ErrNotFound) {
		t.Fatalf("List after close error = %v, want ErrNotFound", err)
	}
	if err := m.CloseSession(info.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("second CloseSession error = %v, want ErrNotFound", err)
	}
}

func TestOpenPrefersControlMaster(t *testing.T) {
	env := newSFTPTestEnv(t)
	seedListingTree(t, env.root)
	mux := &fakeMux{active: true, socket: "/tmp/dockmoor-fake-mux.sock", alive: true}
	m := NewManager(env.resolver, nil)
	m.mux = mux
	defer m.Close()

	info, err := m.Open(context.Background(), ssh.ResolveRequest{Target: "mux.example", User: "bob", Port: 2200})
	if err != nil {
		t.Fatalf("Open mux: %v", err)
	}
	if info.Mode != ModeMux || info.PID <= 0 {
		t.Fatalf("mux info = %+v", info)
	}
	args := env.args()
	for _, token := range []string{"-F /dev/null", "-S /tmp/dockmoor-fake-mux.sock", "-o ControlMaster=no", "-o ControlPersist=no", "-s -- mux.example sftp"} {
		if !strings.Contains(args, token) {
			t.Fatalf("mux ssh args = %q, missing %q", args, token)
		}
	}
	if strings.Contains(args, " -l ") || strings.Contains(args, " -p ") {
		t.Fatalf("mux ssh args unexpectedly include -l/-p: %q", args)
	}
	if mux.lastReq.Target != "mux.example" {
		t.Fatalf("ActiveSocket request = %+v", mux.lastReq)
	}
	if _, err := m.List(context.Background(), info.ID, ""); err != nil {
		t.Fatalf("List over mux mode: %v", err)
	}
}

func TestOpenFailureValidationAndClosed(t *testing.T) {
	env := newSFTPTestEnv(t)
	seedListingTree(t, env.root)
	m := NewManager(env.resolver, nil)

	if _, err := m.Open(context.Background(), ssh.ResolveRequest{}); !errors.Is(err, ssh.ErrInvalidTarget) {
		t.Fatalf("empty target error = %v, want ErrInvalidTarget", err)
	}
	if _, err := m.Open(context.Background(), ssh.ResolveRequest{Target: "host.example", ConfigPath: "/missing/config"}); !errors.Is(err, ssh.ErrConfigNotFound) {
		t.Fatalf("missing config error = %v, want ErrConfigNotFound", err)
	}
	if env.args() != "" {
		t.Fatalf("invalid requests started ssh: %q", env.args())
	}
	if _, err := m.List(context.Background(), "nope", ""); !errors.Is(err, ErrNotFound) {
		t.Fatalf("List unknown id error = %v, want ErrNotFound", err)
	}
	if err := m.CloseSession("nope"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("CloseSession unknown id error = %v, want ErrNotFound", err)
	}

	env.failOpen(t)
	_, err := m.Open(context.Background(), ssh.ResolveRequest{Target: "host.example"})
	if !errors.Is(err, ErrOpenFailed) || !strings.Contains(err.Error(), "Host key verification failed") {
		t.Fatalf("failed open error = %v", err)
	}
	if _, ok := m.Get("sftp-1"); ok {
		t.Fatal("failed open registered a session")
	}

	env.clearFailOpen(t)
	info, err := m.Open(context.Background(), ssh.ResolveRequest{Target: "host.example"})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	pid := info.PID
	m.Close()
	waitForCondition(t, 2*time.Second, "process exit after Close", func() bool { return !processAlive(pid) })
	if _, err := m.Open(context.Background(), ssh.ResolveRequest{Target: "host.example"}); !errors.Is(err, ErrClosed) {
		t.Fatalf("Open after Close error = %v, want ErrClosed", err)
	}
	if _, err := m.List(context.Background(), info.ID, ""); !errors.Is(err, ErrClosed) {
		t.Fatalf("List after Close error = %v, want ErrClosed", err)
	}
	m.Close() // 幂等
}

func TestProcessExitMarksSessionFailed(t *testing.T) {
	env := newSFTPTestEnv(t)
	seedListingTree(t, env.root)
	m := NewManager(env.resolver, nil)
	defer m.Close()

	info, err := m.Open(context.Background(), ssh.ResolveRequest{Target: "host.example"})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	if err := syscall.Kill(info.PID, syscall.SIGKILL); err != nil {
		t.Fatalf("kill fake ssh: %v", err)
	}
	waitForCondition(t, 3*time.Second, "failed session state", func() bool {
		current, ok := m.Get(info.ID)
		return ok && current.State == StateFailed && current.Error != ""
	})
	got, _ := m.Get(info.ID)
	if got.PID != 0 || !strings.Contains(got.Error, "SFTP ssh 进程已退出") {
		t.Fatalf("failed info = %+v", got)
	}
	if _, err := m.List(context.Background(), info.ID, ""); !errors.Is(err, ErrFailed) {
		t.Fatalf("List on failed session error = %v, want ErrFailed", err)
	}
	if err := m.CloseSession(info.ID); err != nil {
		t.Fatalf("CloseSession failed session: %v", err)
	}
	if _, ok := m.Get(info.ID); ok {
		t.Fatal("failed session still registered after CloseSession")
	}
}

func TestOpenTimeoutKillsProcess(t *testing.T) {
	base := t.TempDir()
	bin := filepath.Join(base, "slow-ssh")
	script := "#!/bin/sh\ntrap 'exit 0' TERM\nsleep 30\n"
	if err := os.WriteFile(bin, []byte(script), 0o700); err != nil {
		t.Fatalf("write slow ssh: %v", err)
	}
	resolver, err := ssh.NewResolver(bin, filepath.Join(base, "no-config"))
	if err != nil {
		t.Fatalf("NewResolver: %v", err)
	}
	m := NewManager(resolver, nil)
	m.opTimeout = 200 * time.Millisecond
	defer m.Close()

	start := time.Now()
	_, err = m.Open(context.Background(), ssh.ResolveRequest{Target: "slow.example"})
	if !errors.Is(err, ErrOpenFailed) || !strings.Contains(err.Error(), "超时") {
		t.Fatalf("timeout Open error = %v", err)
	}
	if elapsed := time.Since(start); elapsed > 3*time.Second {
		t.Fatalf("timeout Open took %v", elapsed)
	}
	if _, ok := m.Get("sftp-1"); ok {
		t.Fatal("timed out open registered a session")
	}
}

func TestListingTruncatesAtLimit(t *testing.T) {
	env := newSFTPTestEnv(t)
	for i := 0; i < maxEntries+5; i++ {
		name := fmt.Sprintf("f%04d.txt", i)
		if err := os.WriteFile(filepath.Join(env.root, name), []byte("x"), 0o600); err != nil {
			t.Fatalf("write %s: %v", name, err)
		}
	}
	m := NewManager(env.resolver, nil)
	defer m.Close()
	info, err := m.Open(context.Background(), ssh.ResolveRequest{Target: "host.example"})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	listing, err := m.List(context.Background(), info.ID, "")
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if !listing.Truncated || len(listing.Entries) != maxEntries {
		t.Fatalf("listing len=%d truncated=%v, want %d/true", len(listing.Entries), listing.Truncated, maxEntries)
	}
	if listing.Entries[0].Name != "f0000.txt" || listing.Entries[maxEntries-1].Name != "f1999.txt" {
		t.Fatalf("truncated listing boundaries = %q .. %q", listing.Entries[0].Name, listing.Entries[maxEntries-1].Name)
	}
}
