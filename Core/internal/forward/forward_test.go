//go:build !windows

package forward

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"dockmoor/core/internal/ssh"
)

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

func (f *fakeMux) setAlive(alive bool) {
	f.mu.Lock()
	f.alive = alive
	f.mu.Unlock()
}

type fakeSSHEnv struct {
	binDir string
	log    string
}

// newFakeSSH 创建一个可配置的假 ssh 脚本：根据 -O forward / -O cancel 参数与
// 标记文件决定行为；独立进程（-N）默认保持运行直到被信号终止。
func newFakeSSH(t *testing.T) (*fakeSSHEnv, *ssh.Resolver) {
	t.Helper()
	dir := t.TempDir()
	bin := filepath.Join(dir, "fake-ssh")
	logPath := filepath.Join(dir, "args.log")
	script := fmt.Sprintf(`#!/bin/sh
printf '%%s\n' "$*" >> '%s'
case "$*" in
  *"-O forward"*)
    if [ -f '%s/mux_forward_fail' ]; then
      echo "mux forward refused" >&2
      exit 255
    fi
    exit 0
    ;;
  *"-O cancel"*)
    if [ -f '%s/mux_cancel_fail' ]; then
      echo "mux cancel refused" >&2
      exit 255
    fi
    exit 0
    ;;
esac
if [ -f '%s/standalone_fail' ]; then
  echo "bind: Address already in use" >&2
  exit 255
fi
trap 'exit 0' TERM
while true; do sleep 1; done
`, logPath, dir, dir, dir)
	if err := os.WriteFile(bin, []byte(script), 0o700); err != nil {
		t.Fatalf("write fake ssh: %v", err)
	}
	resolver, err := ssh.NewResolver(bin, filepath.Join(dir, "no-config"))
	if err != nil {
		t.Fatalf("NewResolver: %v", err)
	}
	return &fakeSSHEnv{binDir: dir, log: logPath}, resolver
}

func (f *fakeSSHEnv) touch(t *testing.T, name string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(f.binDir, name), []byte("1"), 0o600); err != nil {
		t.Fatalf("touch %s: %v", name, err)
	}
}

func (f *fakeSSHEnv) argsLog() string {
	data, err := os.ReadFile(f.log)
	if err != nil {
		return ""
	}
	return string(data)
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

func TestSpecValidationAndFormatting(t *testing.T) {
	valid := []struct {
		name      string
		spec      Spec
		wantHost  string
		wantFlag  string
		wantValue string
	}{
		{
			name:      "local defaults loopback",
			spec:      Spec{Kind: KindLocal, ListenPort: 8080, DestHost: "dest.internal", DestPort: 80},
			wantHost:  "127.0.0.1",
			wantFlag:  "-L",
			wantValue: "127.0.0.1:8080:dest.internal:80",
		},
		{
			name:      "remote ipv6 brackets",
			spec:      Spec{Kind: KindRemote, ListenHost: "::1", ListenPort: 9000, DestHost: "::1", DestPort: 22},
			wantHost:  "::1",
			wantFlag:  "-R",
			wantValue: "[::1]:9000:[::1]:22",
		},
		{
			name:      "dynamic socks",
			spec:      Spec{Kind: KindDynamic, ListenPort: 1080},
			wantHost:  "127.0.0.1",
			wantFlag:  "-D",
			wantValue: "127.0.0.1:1080",
		},
	}
	for _, tc := range valid {
		t.Run(tc.name, func(t *testing.T) {
			normalized, err := tc.spec.normalize()
			if err != nil {
				t.Fatalf("normalize(%+v): %v", tc.spec, err)
			}
			if normalized.ListenHost != tc.wantHost {
				t.Fatalf("listenHost = %q, want %q", normalized.ListenHost, tc.wantHost)
			}
			flag, value := normalized.flagAndValue()
			if flag != tc.wantFlag || value != tc.wantValue {
				t.Fatalf("flag/value = (%q, %q), want (%q, %q)", flag, value, tc.wantFlag, tc.wantValue)
			}
		})
	}

	invalid := []Spec{
		{Kind: "bogus", ListenPort: 8080},
		{Kind: KindLocal, ListenPort: 0, DestHost: "dest", DestPort: 80},
		{Kind: KindLocal, ListenPort: 8080, DestHost: "dest", DestPort: 70000},
		{Kind: KindLocal, ListenHost: "localhost", ListenPort: 8080, DestHost: "dest", DestPort: 80},
		{Kind: KindLocal, ListenHost: "127.0.0.1:8080", ListenPort: 8080, DestHost: "dest", DestPort: 80},
		{Kind: KindLocal, ListenPort: 8080, DestHost: "", DestPort: 80},
		{Kind: KindLocal, ListenPort: 8080, DestHost: "-oProxyCommand=id", DestPort: 80},
		{Kind: KindLocal, ListenPort: 8080, DestHost: "bad host", DestPort: 80},
		{Kind: KindLocal, ListenPort: 8080, DestHost: "bad/host", DestPort: 80},
		{Kind: KindRemote, ListenPort: 9000, DestHost: "dest", DestPort: 0},
		{Kind: KindDynamic, ListenPort: 1080, DestHost: "dest"},
		{Kind: KindDynamic, ListenPort: 1080, DestPort: 80},
	}
	for _, spec := range invalid {
		if _, err := spec.normalize(); !errors.Is(err, ErrInvalidSpec) {
			t.Fatalf("normalize(%+v) error = %v, want ErrInvalidSpec", spec, err)
		}
	}
}

func TestCreateRejectsInvalidRequestBeforeStarting(t *testing.T) {
	env, resolver := newFakeSSH(t)
	m := NewManager(resolver, nil)
	defer m.Close()

	if _, err := m.Create(context.Background(), ssh.ResolveRequest{Target: "host.example"}, Spec{Kind: KindLocal, ListenPort: 0, DestHost: "dest", DestPort: 80}); err == nil {
		t.Fatal("Create with invalid spec returned nil error")
	} else if !errors.Is(err, ErrInvalidSpec) {
		t.Fatalf("Create invalid spec error = %v, want ErrInvalidSpec", err)
	}
	if _, err := m.Create(context.Background(), ssh.ResolveRequest{}, Spec{Kind: KindDynamic, ListenPort: 1080}); !errors.Is(err, ssh.ErrInvalidTarget) {
		t.Fatalf("Create empty target error = %v, want ErrInvalidTarget", err)
	}
	if env.argsLog() != "" {
		t.Fatalf("invalid requests started ssh: %q", env.argsLog())
	}
}

func TestManagerPrefersControlMasterAndCancels(t *testing.T) {
	env, resolver := newFakeSSH(t)
	mux := &fakeMux{active: true, socket: "/tmp/fake-dockmoor.sock", alive: true}
	m := NewManager(resolver, nil)
	m.mux = mux
	defer m.Close()

	req := ssh.ResolveRequest{Target: "forward.example", User: "alice", Port: 2222}
	spec := Spec{Kind: KindLocal, ListenPort: 8080, DestHost: "dest.internal", DestPort: 80}
	info, err := m.Create(context.Background(), req, spec)
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if info.ID != "f1" || info.State != StateActive || info.Mode != ModeMux || info.PID != 0 {
		t.Fatalf("Create info = %+v", info)
	}
	if info.ListenHost != "127.0.0.1" || info.Target != "forward.example" || info.CreatedAt <= 0 {
		t.Fatalf("Create info fields = %+v", info)
	}
	if mux.lastReq != req {
		t.Fatalf("ActiveSocket req = %+v, want %+v", mux.lastReq, req)
	}

	log := env.argsLog()
	if !strings.Contains(log, "-S /tmp/fake-dockmoor.sock -O forward -L 127.0.0.1:8080:dest.internal:80 -- forward.example") {
		t.Fatalf("mux forward args log = %q", log)
	}
	if strings.Contains(log, "-N") {
		t.Fatalf("mux path unexpectedly started standalone process: %q", log)
	}

	list := m.List()
	if len(list) != 1 || list[0].State != StateActive || list[0].Mode != ModeMux {
		t.Fatalf("List = %+v", list)
	}
	if err := m.Cancel(context.Background(), info.ID); err != nil {
		t.Fatalf("Cancel: %v", err)
	}
	log = env.argsLog()
	if !strings.Contains(log, "-S /tmp/fake-dockmoor.sock -O cancel -L 127.0.0.1:8080:dest.internal:80 -- forward.example") {
		t.Fatalf("mux cancel args log = %q", log)
	}
	if got := m.List(); len(got) != 0 {
		t.Fatalf("List after cancel = %+v, want empty", got)
	}
	if err := m.Cancel(context.Background(), info.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("Cancel missing error = %v, want ErrNotFound", err)
	}
}

func TestManagerMuxDeadMasterMarksFailed(t *testing.T) {
	_, resolver := newFakeSSH(t)
	mux := &fakeMux{active: true, socket: "/tmp/fake-dockmoor.sock", alive: true}
	m := NewManager(resolver, nil)
	m.mux = mux
	defer m.Close()

	info, err := m.Create(context.Background(), ssh.ResolveRequest{Target: "host.example"}, Spec{Kind: KindDynamic, ListenPort: 1080})
	if err != nil || info.Mode != ModeMux {
		t.Fatalf("Create = (%+v, %v)", info, err)
	}
	mux.setAlive(false)
	list := m.List()
	if len(list) != 1 || list[0].State != StateFailed || !strings.Contains(list[0].Error, "ControlMaster 已结束") {
		t.Fatalf("List after master gone = %+v", list)
	}
	// 失败条目取消时直接移除，不再调用 ssh -O cancel。
	if err := m.Cancel(context.Background(), info.ID); err != nil {
		t.Fatalf("Cancel failed entry: %v", err)
	}
	if got := m.List(); len(got) != 0 {
		t.Fatalf("List after removing failed entry = %+v", got)
	}
}

func TestManagerMuxCancelFailureKeepsEntryWhenSocketAlive(t *testing.T) {
	env, resolver := newFakeSSH(t)
	mux := &fakeMux{active: true, socket: "/tmp/fake-dockmoor.sock", alive: true}
	m := NewManager(resolver, nil)
	m.mux = mux
	defer m.Close()

	info, err := m.Create(context.Background(), ssh.ResolveRequest{Target: "host.example"}, Spec{Kind: KindLocal, ListenPort: 8080, DestHost: "dest", DestPort: 80})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	env.touch(t, "mux_cancel_fail")
	if err := m.Cancel(context.Background(), info.ID); err == nil || !strings.Contains(err.Error(), "mux cancel refused") {
		t.Fatalf("Cancel error = %v, want mux cancel refused", err)
	}
	if got := m.List(); len(got) != 1 || got[0].State != StateActive {
		t.Fatalf("entry after failed cancel = %+v, want retained active", got)
	}

	// socket 已消失后再次取消应清理条目（转发实际已停止）。
	mux.setAlive(false)
	if err := m.Cancel(context.Background(), info.ID); err != nil {
		t.Fatalf("Cancel after socket gone: %v", err)
	}
	if got := m.List(); len(got) != 0 {
		t.Fatalf("List after cancel = %+v, want empty", got)
	}
}

func TestManagerFallsBackToIndependentProcessAndCancels(t *testing.T) {
	env, resolver := newFakeSSH(t)
	mux := &fakeMux{active: true, socket: "/tmp/fake-dockmoor.sock", alive: true}
	m := NewManager(resolver, nil)
	m.mux = mux
	defer m.Close()

	env.touch(t, "mux_forward_fail")
	req := ssh.ResolveRequest{Target: "forward.example", User: "alice", Port: 2222}
	spec := Spec{Kind: KindRemote, ListenHost: "127.0.0.1", ListenPort: 9000, DestHost: "localhost", DestPort: 22}
	info, err := m.Create(context.Background(), req, spec)
	if err != nil {
		t.Fatalf("Create fallback: %v", err)
	}
	if info.Mode != ModeProcess || info.State != StateActive || info.PID <= 0 {
		t.Fatalf("fallback info = %+v", info)
	}
	if !processAlive(info.PID) {
		t.Fatalf("fallback process %d is not alive", info.PID)
	}

	waitForCondition(t, 3*time.Second, "standalone args logged", func() bool {
		return strings.Contains(env.argsLog(), "-N")
	})
	log := env.argsLog()
	if !strings.Contains(log, "-O forward -R 127.0.0.1:9000:localhost:22") {
		t.Fatalf("missing mux attempt in args log: %q", log)
	}
	lines := strings.Split(strings.TrimSpace(log), "\n")
	standalone := lines[len(lines)-1]
	for _, want := range []string{
		"-N",
		"-o StrictHostKeyChecking=yes",
		"-o ExitOnForwardFailure=yes",
		"-o BatchMode=yes",
		"-o ControlMaster=no",
		"-o ControlPath=none",
		"-o ControlPersist=no",
		"-l alice",
		"-p 2222",
		"-R 127.0.0.1:9000:localhost:22",
		"-- forward.example",
	} {
		if !strings.Contains(standalone, want) {
			t.Fatalf("standalone args %q missing %q", standalone, want)
		}
	}
	if strings.Contains(standalone, "-S ") {
		t.Fatalf("standalone process unexpectedly uses control socket: %q", standalone)
	}

	if err := m.Cancel(context.Background(), info.ID); err != nil {
		t.Fatalf("Cancel process: %v", err)
	}
	if processAlive(info.PID) {
		t.Fatalf("fallback process %d still alive after Cancel", info.PID)
	}
	if got := m.List(); len(got) != 0 {
		t.Fatalf("List after Cancel = %+v, want empty", got)
	}
}

func TestManagerIndependentProcessExitMarksFailed(t *testing.T) {
	env, resolver := newFakeSSH(t)
	m := NewManager(resolver, nil)
	defer m.Close()
	env.touch(t, "standalone_fail")

	info, err := m.Create(context.Background(), ssh.ResolveRequest{Target: "host.example"}, Spec{Kind: KindDynamic, ListenPort: 1080})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if info.Mode != ModeProcess || info.State != StateActive {
		t.Fatalf("Create info = %+v", info)
	}
	waitForCondition(t, 3*time.Second, "process marked failed", func() bool {
		list := m.List()
		return len(list) == 1 && list[0].State == StateFailed
	})
	list := m.List()
	if list[0].PID != 0 || !strings.Contains(list[0].Error, "退出码 255") || !strings.Contains(list[0].Error, "Address already in use") {
		t.Fatalf("failed entry = %+v", list[0])
	}
	if processAlive(info.PID) {
		t.Fatalf("failed process %d still alive", info.PID)
	}
	if err := m.Cancel(context.Background(), info.ID); err != nil {
		t.Fatalf("Cancel failed process entry: %v", err)
	}
	if got := m.List(); len(got) != 0 {
		t.Fatalf("List after removing failed process = %+v", got)
	}
}

func TestManagerCreateErrorWhenBothPathsFail(t *testing.T) {
	env, resolver := newFakeSSH(t)
	mux := &fakeMux{active: true, socket: "/tmp/fake-dockmoor.sock", alive: true}
	m := NewManager(resolver, nil)
	m.mux = mux
	env.touch(t, "mux_forward_fail")

	// 指向不存在的 ssh 二进制，使 mux 命令与独立进程启动都失败。
	badResolver, err := ssh.NewResolver(filepath.Join(t.TempDir(), "missing-ssh"), filepath.Join(t.TempDir(), "no-config"))
	if err != nil {
		t.Fatalf("NewResolver: %v", err)
	}
	m.resolver = badResolver

	_, err = m.Create(context.Background(), ssh.ResolveRequest{Target: "host.example"}, Spec{Kind: KindLocal, ListenPort: 8080, DestHost: "dest", DestPort: 80})
	if err == nil {
		t.Fatal("Create with missing ssh binary returned nil error")
	}
	if !strings.Contains(err.Error(), "ControlMaster 转发失败") || !strings.Contains(err.Error(), "独立 ssh 进程启动失败") {
		t.Fatalf("Create error = %v", err)
	}
	if got := m.List(); len(got) != 0 {
		t.Fatalf("failed Create left entries: %+v", got)
	}
}

func TestManagerCloseCancelsAllAndRejectsNew(t *testing.T) {
	env, resolver := newFakeSSH(t)
	mux := &fakeMux{active: true, socket: "/tmp/fake-dockmoor.sock", alive: true}
	m := NewManager(resolver, nil)
	m.mux = mux

	muxInfo, err := m.Create(context.Background(), ssh.ResolveRequest{Target: "mux.example"}, Spec{Kind: KindDynamic, ListenPort: 1080})
	if err != nil || muxInfo.Mode != ModeMux {
		t.Fatalf("mux Create = (%+v, %v)", muxInfo, err)
	}
	env.touch(t, "mux_forward_fail")
	procInfo, err := m.Create(context.Background(), ssh.ResolveRequest{Target: "proc.example"}, Spec{Kind: KindLocal, ListenPort: 8080, DestHost: "dest", DestPort: 80})
	if err != nil || procInfo.Mode != ModeProcess {
		t.Fatalf("process Create = (%+v, %v)", procInfo, err)
	}

	m.Close()
	m.Close() // 幂等
	if processAlive(procInfo.PID) {
		t.Fatalf("process %d still alive after Close", procInfo.PID)
	}
	log := env.argsLog()
	if !strings.Contains(log, "-O cancel -D 127.0.0.1:1080 -- mux.example") {
		t.Fatalf("Close did not cancel mux forward: %q", log)
	}
	if got := m.List(); len(got) != 0 {
		t.Fatalf("List after Close = %+v, want empty", got)
	}
	if _, err := m.Create(context.Background(), ssh.ResolveRequest{Target: "after.example"}, Spec{Kind: KindDynamic, ListenPort: 1081}); !errors.Is(err, ErrClosed) {
		t.Fatalf("Create after Close error = %v, want ErrClosed", err)
	}
}

func TestManagerRejectsDuplicateActiveForward(t *testing.T) {
	env, resolver := newFakeSSH(t)
	mux := &fakeMux{active: true, socket: "/tmp/fake-dockmoor.sock", alive: true}
	m := NewManager(resolver, nil)
	m.mux = mux
	defer m.Close()

	req := ssh.ResolveRequest{Target: "forward.example", User: "alice", Port: 2222}
	spec := Spec{Kind: KindLocal, ListenPort: 8080, DestHost: "dest.internal", DestPort: 80}
	first, err := m.Create(context.Background(), req, spec)
	if err != nil {
		t.Fatalf("first Create: %v", err)
	}
	if _, err := m.Create(context.Background(), req, spec); !errors.Is(err, ErrDuplicate) {
		t.Fatalf("duplicate Create error = %v, want ErrDuplicate", err)
	}
	if got := m.List(); len(got) != 1 || got[0].ID != first.ID {
		t.Fatalf("List after duplicate = %+v", got)
	}
	if count := strings.Count(env.argsLog(), "-O forward"); count != 1 {
		t.Fatalf("ssh -O forward invoked %d times, want 1: %q", count, env.argsLog())
	}

	// 取消后可重新创建同规格转发（新 ID）。
	if err := m.Cancel(context.Background(), first.ID); err != nil {
		t.Fatalf("Cancel first: %v", err)
	}
	second, err := m.Create(context.Background(), req, spec)
	if err != nil {
		t.Fatalf("Create after cancel: %v", err)
	}
	if second.ID == first.ID || second.State != StateActive {
		t.Fatalf("second forward = %+v, want new active ID", second)
	}
}

func TestManagerIndependentProcessUsesSavedSecretAskpass(t *testing.T) {
	dir := t.TempDir()
	bin := filepath.Join(dir, "fake-ssh")
	askpass := filepath.Join(dir, "fake-askpass")
	if err := os.WriteFile(askpass, []byte("#!/bin/sh\nexit 0\n"), 0o700); err != nil {
		t.Fatalf("write fake askpass: %v", err)
	}
	argsLog := filepath.Join(dir, "args.log")
	envLog := filepath.Join(dir, "env.log")
	secretLog := filepath.Join(dir, "secret.log")
	script := fmt.Sprintf(`#!/bin/sh
printf '%%s\n' "$*" >> '%s'
env > '%s'
if [ -n "$SSH_ASKPASS" ]; then
  cat <&3 > '%s'
fi
trap 'exit 0' TERM
while true; do sleep 1; done
`, argsLog, envLog, secretLog)
	if err := os.WriteFile(bin, []byte(script), 0o700); err != nil {
		t.Fatalf("write fake ssh: %v", err)
	}
	resolver, err := ssh.NewResolverWithAskpass(bin, filepath.Join(dir, "no-config"), askpass)
	if err != nil {
		t.Fatalf("NewResolverWithAskpass: %v", err)
	}
	m := NewManager(resolver, nil)
	defer m.Close()
	secret := "forward-fd3-secret"
	info, err := m.CreateWithOptions(context.Background(), ssh.ResolveRequest{Target: "host.example"}, Spec{
		Kind:       KindLocal,
		ListenPort: 18080,
		DestHost:   "dest.internal",
		DestPort:   80,
	}, CreateOptions{Secret: secret})
	if err != nil {
		t.Fatalf("CreateWithOptions: %v", err)
	}
	if info.Mode != ModeProcess || info.State != StateActive {
		t.Fatalf("info = %+v, want active process", info)
	}
	defer func() { _ = m.Cancel(context.Background(), info.ID) }()

	waitForCondition(t, 5*time.Second, "fake ssh logs askpass secret", func() bool {
		data, err := os.ReadFile(secretLog)
		return err == nil && strings.TrimSpace(string(data)) == secret
	})
	args, _ := os.ReadFile(argsLog)
	argsText := string(args)
	for _, token := range []string{"-o BatchMode=no", "-o NumberOfPasswordPrompts=1", "-o StrictHostKeyChecking=yes"} {
		if !strings.Contains(argsText, token) {
			t.Fatalf("args %q missing %q", argsText, token)
		}
	}
	if strings.Contains(argsText, "BatchMode=yes") || strings.Contains(argsText, secret) {
		t.Fatalf("args contain BatchMode=yes or secret: %q", argsText)
	}
	envText, _ := os.ReadFile(envLog)
	if !strings.Contains(string(envText), "SSH_ASKPASS=") || !strings.Contains(string(envText), "SSH_ASKPASS_REQUIRE=force") {
		t.Fatalf("askpass env missing:\n%s", envText)
	}
	if strings.Contains(string(envText), secret) {
		t.Fatalf("secret leaked into env:\n%s", envText)
	}
}
