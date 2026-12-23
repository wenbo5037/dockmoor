package ssh

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"dockmoor/core/internal/pty"
)

type ptyCapture struct {
	term pty.PTY
	mu   sync.Mutex
	buf  bytes.Buffer
	done chan struct{}
}

func startPTYCapture(term pty.PTY) *ptyCapture {
	c := &ptyCapture{term: term, done: make(chan struct{})}
	go func() {
		defer close(c.done)
		tmp := make([]byte, 4096)
		for {
			n, err := term.Read(tmp)
			if n > 0 {
				c.mu.Lock()
				_, _ = c.buf.Write(tmp[:n])
				c.mu.Unlock()
			}
			if err != nil {
				return
			}
		}
	}()
	return c
}

func (c *ptyCapture) String() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.buf.String()
}

func (c *ptyCapture) waitFor(t *testing.T, want string, timeout time.Duration) string {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for {
		got := c.String()
		if strings.Contains(got, want) {
			return got
		}
		if time.Now().After(deadline) {
			t.Fatalf("timeout waiting for %q; got:\n%s", want, got)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestSessionEnvWhitelist(t *testing.T) {
	home := t.TempDir()
	authSock := filepath.Join(t.TempDir(), "agent.sock")
	tmpDir := filepath.Join(t.TempDir(), "tmp")
	t.Setenv("HOME", home)
	t.Setenv("USER", "dockmoor-user")
	t.Setenv("LOGNAME", "dockmoor-login")
	t.Setenv("SHELL", "/bin/zsh")
	t.Setenv("TMPDIR", tmpDir)
	t.Setenv("SSH_AUTH_SOCK", authSock)
	t.Setenv("LANG", "zh_CN.UTF-8")
	t.Setenv("LC_ALL", "zh_CN.UTF-8")
	t.Setenv("TERM", "dumb")
	t.Setenv("COLORTERM", "")
	t.Setenv("PATH", "/evil/bin")
	// 以下变量都不得传给 ssh 子进程。
	t.Setenv("SSH_ASKPASS", "/evil/askpass")
	t.Setenv("SSH_ASKPASS_REQUIRE", "never")
	t.Setenv("DISPLAY", ":99")
	t.Setenv("DOCKMOOR_TEST_LEAK", "leak-value")
	t.Setenv("LD_PRELOAD", "/tmp/evil.dylib")
	t.Setenv("DYLD_INSERT_LIBRARIES", "/tmp/evil.dylib")
	t.Setenv("SSH_ORIGINAL_COMMAND", "id")

	env := sshSessionEnv(false, "")
	envMap := make(map[string]string, len(env))
	for _, kv := range env {
		name, value, ok := strings.Cut(kv, "=")
		if !ok {
			t.Fatalf("malformed env entry %q", kv)
		}
		if _, dup := envMap[name]; dup {
			t.Fatalf("duplicate env key %s", name)
		}
		envMap[name] = value
	}
	required := map[string]string{
		"HOME":          home,
		"USER":          "dockmoor-user",
		"LOGNAME":       "dockmoor-login",
		"SHELL":         "/bin/zsh",
		"TMPDIR":        tmpDir,
		"SSH_AUTH_SOCK": authSock,
		"LANG":          "zh_CN.UTF-8",
		"LC_ALL":        "zh_CN.UTF-8",
		"PATH":          "/usr/bin:/bin:/usr/sbin:/sbin",
		"TERM":          "xterm-256color",
		"COLORTERM":     "truecolor",
	}
	for key, want := range required {
		if got := envMap[key]; got != want {
			t.Fatalf("env[%s] = %q, want %q", key, got, want)
		}
	}
	for _, forbidden := range []string{
		"SSH_ASKPASS", "SSH_ASKPASS_REQUIRE", "DISPLAY", "DOCKMOOR_TEST_LEAK",
		"LD_PRELOAD", "DYLD_INSERT_LIBRARIES", "SSH_ORIGINAL_COMMAND",
	} {
		if value, ok := envMap[forbidden]; ok {
			t.Fatalf("forbidden env %s leaked with value %q", forbidden, value)
		}
	}

	// 启用 askpass 时只额外加入固定变量，仍不泄露任何父进程敏感变量。
	askEnv := sshSessionEnv(true, "/opt/Dockmoor.app/Contents/Helpers/dockmoor-askpass")
	askMap := make(map[string]string, len(askEnv))
	for _, kv := range askEnv {
		name, value, _ := strings.Cut(kv, "=")
		askMap[name] = value
	}
	if askMap["SSH_ASKPASS"] != "/opt/Dockmoor.app/Contents/Helpers/dockmoor-askpass" || askMap["SSH_ASKPASS_REQUIRE"] != "force" {
		t.Fatalf("askpass env = %q / %q", askMap["SSH_ASKPASS"], askMap["SSH_ASKPASS_REQUIRE"])
	}
	if _, ok := askMap["DOCKMOOR_TEST_LEAK"]; ok {
		t.Fatal("askpass env leaked DOCKMOOR_TEST_LEAK")
	}

	// 相对路径的 TMPDIR / SSH_AUTH_SOCK 与控制字符值被丢弃。
	t.Setenv("TMPDIR", "relative/tmp")
	t.Setenv("SSH_AUTH_SOCK", "relative.sock")
	t.Setenv("LANG", "bad\nlocale")
	env = sshSessionEnv(false, "")
	for _, kv := range env {
		name, value, _ := strings.Cut(kv, "=")
		if (name == "TMPDIR" && value == "relative/tmp") ||
			(name == "SSH_AUTH_SOCK" && value == "relative.sock") ||
			(name == "LANG" && strings.Contains(value, "\n")) {
			t.Fatalf("unsafe env entry kept: %q", kv)
		}
	}
}

func TestNewResolverWithAskpassValidation(t *testing.T) {
	if _, err := NewResolverWithAskpass("/usr/bin/ssh", "/tmp/config", "relative-askpass"); !errors.Is(err, ErrAskpassUnavailable) {
		t.Fatalf("relative askpass error = %v, want ErrAskpassUnavailable", err)
	}
	resolver, err := NewResolverWithAskpass("/usr/bin/ssh", "/tmp/config", "")
	if err != nil || resolver.askpassPath != "" {
		t.Fatalf("empty askpass resolver = (%+v, %v)", resolver, err)
	}
	resolver, err = NewResolverWithAskpass("/usr/bin/ssh", "/tmp/config", "/tmp/dockmoor-askpass")
	if err != nil || resolver.askpassPath != "/tmp/dockmoor-askpass" {
		t.Fatalf("askpass resolver = (%+v, %v)", resolver, err)
	}
}

func TestStartSessionValidation(t *testing.T) {
	dir := t.TempDir()
	sshPath := writeFakeSSH(t, dir, "fake-ssh", "#!/bin/sh\nexit 0\n")
	configPath := writeTestConfig(t, dir, "config", "Host *\n  User fallback\n")
	askpass := writeFakeSSH(t, dir, "fake-askpass", "#!/bin/sh\nexit 0\n")
	resolver, err := NewResolver(sshPath, configPath)
	if err != nil {
		t.Fatalf("NewResolver: %v", err)
	}
	withAskpass, err := NewResolverWithAskpass(sshPath, configPath, askpass)
	if err != nil {
		t.Fatalf("NewResolverWithAskpass: %v", err)
	}
	missingAskpass, err := NewResolverWithAskpass(sshPath, configPath, filepath.Join(dir, "missing-askpass"))
	if err != nil {
		t.Fatalf("NewResolverWithAskpass(missing): %v", err)
	}
	nonExec := filepath.Join(dir, "plain")
	if err := os.WriteFile(nonExec, []byte("#!/bin/sh\n"), 0o600); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}
	nonExecResolver, _ := NewResolverWithAskpass(sshPath, configPath, nonExec)

	size := pty.Size{Cols: 80, Rows: 24}
	var nilResolver *Resolver
	if _, err := nilResolver.StartSession(ResolveRequest{Target: "host"}, "", size); err == nil {
		t.Fatal("nil resolver StartSession returned nil error")
	}
	cases := []struct {
		name     string
		resolver *Resolver
		req      ResolveRequest
		secret   string
		want     error
	}{
		{"invalid target", resolver, ResolveRequest{Target: "-oProxyCommand=id"}, "", ErrInvalidTarget},
		{"invalid user", resolver, ResolveRequest{Target: "host", User: "bad user"}, "", ErrInvalidUser},
		{"invalid port", resolver, ResolveRequest{Target: "host", Port: 70000}, "", ErrInvalidPort},
		{"invalid config", resolver, ResolveRequest{Target: "host", ConfigPath: "relative.conf"}, "", ErrInvalidConfigPath},
		{"missing explicit config", resolver, ResolveRequest{Target: "host", ConfigPath: filepath.Join(dir, "missing.conf")}, "", ErrConfigNotFound},
		{"secret without askpass", resolver, ResolveRequest{Target: "host"}, "secret", ErrAskpassUnavailable},
		{"secret with missing askpass", missingAskpass, ResolveRequest{Target: "host"}, "secret", ErrAskpassUnavailable},
		{"secret with nonexec askpass", nonExecResolver, ResolveRequest{Target: "host"}, "secret", ErrAskpassUnavailable},
		{"secret with newline", withAskpass, ResolveRequest{Target: "host"}, "line1\nline2", ErrInvalidSecret},
		{"secret with CR", withAskpass, ResolveRequest{Target: "host"}, "pass\r", ErrInvalidSecret},
		{"secret with NUL", withAskpass, ResolveRequest{Target: "host"}, "pass\x00word", ErrInvalidSecret},
		{"secret too long", withAskpass, ResolveRequest{Target: "host"}, strings.Repeat("s", MaxAskpassSecretBytes+1), ErrInvalidSecret},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := tc.resolver.StartSession(tc.req, tc.secret, size); !errors.Is(err, tc.want) {
				t.Fatalf("StartSession() error = %v, want %v", err, tc.want)
			}
		})
	}
}

func TestStartSessionArgsAndCleanEnvironment(t *testing.T) {
	dir := t.TempDir()
	home := t.TempDir()
	authSock := filepath.Join(t.TempDir(), "agent.sock")
	configPath := writeTestConfig(t, dir, "config", "Host *\n  User fallback\n")
	script := `#!/bin/sh
printf 'ARGS:'; for a in "$@"; do printf '[%s]' "$a"; done; printf '\n'
printf 'STDOUT_MARKER\n'
printf 'STDERR_MARKER\n' >&2
printf 'ENV_HOME=%s\n' "$HOME"
printf 'ENV_TERM=%s\n' "$TERM"
printf 'ENV_COLORTERM=%s\n' "$COLORTERM"
printf 'ENV_PATH=%s\n' "$PATH"
printf 'ENV_ASKPASS=%s\n' "${SSH_ASKPASS-unset}"
printf 'ENV_ASKPASS_REQUIRE=%s\n' "${SSH_ASKPASS_REQUIRE-unset}"
printf 'ENV_LEAK=%s\n' "${DOCKMOOR_TEST_LEAK-unset}"
printf 'ENV_DISPLAY=%s\n' "${DISPLAY-unset}"
printf 'ENV_LD_PRELOAD=%s\n' "${LD_PRELOAD-unset}"
printf 'ENV_DYLD=%s\n' "${DYLD_INSERT_LIBRARIES-unset}"
printf 'ENV_ORIG=%s\n' "${SSH_ORIGINAL_COMMAND-unset}"
printf 'ENV_SSH_AUTH_SOCK=%s\n' "${SSH_AUTH_SOCK-unset}"
printf 'SIZE=%s\n' "$(stty size)"
IFS= read -r line
printf 'INPUT=%s\n' "$line"
exit 7
`
	sshPath := writeFakeSSH(t, dir, "fake-ssh", script)
	t.Setenv("HOME", home)
	t.Setenv("TERM", "dumb")
	t.Setenv("COLORTERM", "")
	t.Setenv("PATH", "/evil/bin")
	t.Setenv("SSH_ASKPASS", "/evil/askpass")
	t.Setenv("SSH_ASKPASS_REQUIRE", "never")
	t.Setenv("DOCKMOOR_TEST_LEAK", "leak-value")
	t.Setenv("DISPLAY", ":99")
	t.Setenv("LD_PRELOAD", "/tmp/evil.dylib")
	t.Setenv("DYLD_INSERT_LIBRARIES", "/tmp/evil.dylib")
	t.Setenv("SSH_ORIGINAL_COMMAND", "id")
	t.Setenv("SSH_AUTH_SOCK", authSock)

	resolver, err := NewResolver(sshPath, configPath)
	if err != nil {
		t.Fatalf("NewResolver: %v", err)
	}
	req := ResolveRequest{Target: "host.example", User: "alice", Port: 2222}
	term, err := resolver.StartSession(req, "", pty.Size{Cols: 100, Rows: 30})
	if err != nil {
		t.Fatalf("StartSession: %v", err)
	}
	capture := startPTYCapture(term)
	defer func() { _ = term.Close() }()

	out := capture.waitFor(t, "SIZE=30 100", 5*time.Second)
	wantArgs := "ARGS:[-tt][-F][" + configPath + "][-l][alice][-p][2222][-o][StrictHostKeyChecking=yes][--][host.example]"
	if !strings.Contains(out, wantArgs) {
		t.Fatalf("output missing args %q:\n%s", wantArgs, out)
	}
	required := []string{
		"STDOUT_MARKER",
		"STDERR_MARKER",
		"ENV_HOME=" + home,
		"ENV_TERM=xterm-256color",
		"ENV_COLORTERM=truecolor",
		"ENV_PATH=/usr/bin:/bin:/usr/sbin:/sbin",
		"ENV_ASKPASS=unset",
		"ENV_ASKPASS_REQUIRE=unset",
		"ENV_LEAK=unset",
		"ENV_DISPLAY=unset",
		"ENV_LD_PRELOAD=unset",
		"ENV_DYLD=unset",
		"ENV_ORIG=unset",
		"ENV_SSH_AUTH_SOCK=" + authSock,
	}
	for _, marker := range required {
		if !strings.Contains(out, marker) {
			t.Fatalf("output missing %q:\n%s", marker, out)
		}
	}
	if strings.Contains(out, "leak-value") || strings.Contains(out, "/evil/") {
		t.Fatalf("unsafe parent environment leaked into ssh session:\n%s", out)
	}

	if _, err := term.Write([]byte("go\n")); err != nil {
		t.Fatalf("write input: %v", err)
	}
	capture.waitFor(t, "INPUT=go", 5*time.Second)
	if code, _ := term.Wait(); code != 7 {
		t.Fatalf("Wait() exit code = %d, want 7", code)
	}
}

func TestStartSessionAskpassViaInheritedFD(t *testing.T) {
	dir := t.TempDir()
	configPath := writeTestConfig(t, dir, "config", "Host *\n  User fallback\n")
	// 辅助程序只从继承的 fd 3 读取一行凭据，模拟真实 dockmoor-askpass 的行为。
	askpassPath := writeFakeSSH(t, dir, "fake-askpass", `#!/bin/sh
IFS= read -r line <&3 || exit 1
printf '%s\n' "$line"
`)
	script := `#!/bin/sh
printf 'ARGS:'; for a in "$@"; do printf '[%s]' "$a"; done; printf '\n'
printf 'ASKPASS=%s\n' "${SSH_ASKPASS-unset}"
printf 'ASKPASS_REQUIRE=%s\n' "${SSH_ASKPASS_REQUIRE-unset}"
answer=$("$SSH_ASKPASS" "Password for host.example:")
status=$?
printf 'ASKPASS_STATUS=%s\n' "$status"
printf 'ASKPASS_ANSWER=%s\n' "$answer"
env | grep -q 'c3-test-secret' && echo 'SECRET_IN_ENV=yes' || echo 'SECRET_IN_ENV=no'
exit 0
`
	sshPath := writeFakeSSH(t, dir, "fake-ssh", script)
	t.Setenv("SSH_ASKPASS", "/evil/askpass")
	t.Setenv("SSH_ASKPASS_REQUIRE", "never")
	t.Setenv("DOCKMOOR_TEST_LEAK", "leak-value")

	resolver, err := NewResolverWithAskpass(sshPath, configPath, askpassPath)
	if err != nil {
		t.Fatalf("NewResolverWithAskpass: %v", err)
	}
	req := ResolveRequest{Target: "host.example", User: "deploy", Port: 2200}
	term, err := resolver.StartSession(req, "c3-test-secret", pty.Size{Cols: 80, Rows: 24})
	if err != nil {
		t.Fatalf("StartSession: %v", err)
	}
	capture := startPTYCapture(term)
	out := capture.waitFor(t, "SECRET_IN_ENV=no", 5*time.Second)
	if code, err := term.Wait(); err != nil || code != 0 {
		t.Fatalf("Wait() = (%d, %v), want (0, nil)", code, err)
	}
	_ = term.Close()

	required := []string{
		"ASKPASS=" + askpassPath,
		"ASKPASS_REQUIRE=force",
		"ASKPASS_STATUS=0",
		"SECRET_IN_ENV=no",
	}
	for _, marker := range required {
		if !strings.Contains(out, marker) {
			t.Fatalf("output missing %q:\n%s", marker, out)
		}
	}
	for _, line := range strings.Split(out, "\n") {
		if strings.HasPrefix(line, "ARGS:") && strings.Contains(line, "c3-test-secret") {
			t.Fatalf("secret leaked into argv: %s", line)
		}
	}
	if strings.Contains(out, "leak-value") {
		t.Fatalf("parent env leak reached session:\n%s", out)
	}
}

func TestStartSessionDefaultConfigMissingOmitsDashF(t *testing.T) {
	dir := t.TempDir()
	script := writeFakeSSH(t, dir, "fake-ssh", `#!/bin/sh
if [ "$#" -ne 5 ] || [ "$1" != "-tt" ] || [ "$2" != "-o" ] || [ "$3" != "StrictHostKeyChecking=yes" ] || [ "$4" != "--" ] || [ "$5" != "host.example" ]; then
  echo "unexpected args: $*" >&2
  exit 91
fi
echo FAKE_SSH_OK
exit 0
`)
	resolver, err := NewResolver(script, filepath.Join(dir, "missing-config"))
	if err != nil {
		t.Fatalf("NewResolver: %v", err)
	}
	term, err := resolver.StartSession(ResolveRequest{Target: "host.example"}, "", pty.Size{Cols: 80, Rows: 24})
	if err != nil {
		t.Fatalf("StartSession: %v", err)
	}
	capture := startPTYCapture(term)
	out := capture.waitFor(t, "FAKE_SSH_OK", 5*time.Second)
	if code, err := term.Wait(); err != nil || code != 0 {
		t.Fatalf("Wait() = (%d, %v), want (0, nil), out=%s", code, err, out)
	}
	_ = term.Close()
}

func TestPrepareAskpassEnvironmentAndFD3(t *testing.T) {
	dir := t.TempDir()
	sshPath := filepath.Join(dir, "ssh")
	askpass := filepath.Join(dir, "askpass")
	if err := os.WriteFile(askpass, []byte("#!/bin/sh\nexit 0\n"), 0o700); err != nil {
		t.Fatalf("write askpass: %v", err)
	}
	configPath := filepath.Join(dir, "no-config")
	resolver, err := NewResolverWithAskpass(sshPath, configPath, askpass)
	if err != nil {
		t.Fatalf("NewResolverWithAskpass: %v", err)
	}

	env, extra, cleanup, err := resolver.PrepareAskpass("")
	if err != nil {
		t.Fatalf("PrepareAskpass(empty): %v", err)
	}
	if cleanup != nil {
		cleanup()
	}
	if len(extra) != 0 {
		t.Fatalf("extra files for empty secret = %d, want 0", len(extra))
	}
	for _, kv := range env {
		if strings.HasPrefix(kv, "SSH_ASKPASS=") || strings.HasPrefix(kv, "SSH_ASKPASS_REQUIRE=") {
			t.Fatalf("empty secret env unexpectedly has askpass: %q", kv)
		}
	}

	secret := "askpass-fd3-secret"
	env, extra, cleanup, err = resolver.PrepareAskpass(secret)
	if err != nil {
		t.Fatalf("PrepareAskpass(secret): %v", err)
	}
	if cleanup == nil || len(extra) != 1 {
		t.Fatalf("PrepareAskpass(secret) extra=%d cleanup=%v", len(extra), cleanup != nil)
	}
	envMap := make(map[string]string, len(env))
	for _, kv := range env {
		name, value, _ := strings.Cut(kv, "=")
		envMap[name] = value
	}
	if envMap["SSH_ASKPASS"] != askpass || envMap["SSH_ASKPASS_REQUIRE"] != "force" {
		t.Fatalf("askpass env = %q / %q", envMap["SSH_ASKPASS"], envMap["SSH_ASKPASS_REQUIRE"])
	}
	if strings.Contains(strings.Join(env, "\n"), secret) {
		t.Fatalf("secret leaked into env: %q", env)
	}
	buf := make([]byte, 64)
	n, readErr := extra[0].Read(buf)
	cleanup()
	if readErr != nil && n == 0 {
		t.Fatalf("read fd3 pipe: %v", readErr)
	}
	if got := strings.TrimSuffix(string(buf[:n]), "\n"); got != secret {
		t.Fatalf("fd3 secret = %q, want %q", got, secret)
	}

	if _, _, _, err := resolver.PrepareAskpass("bad\nsecret"); !errors.Is(err, ErrInvalidSecret) {
		t.Fatalf("PrepareAskpass(newline) error = %v, want ErrInvalidSecret", err)
	}
	noAskpass, _ := NewResolver(sshPath, configPath)
	if _, _, _, err := noAskpass.PrepareAskpass(secret); !errors.Is(err, ErrAskpassUnavailable) {
		t.Fatalf("PrepareAskpass(no askpass) error = %v, want ErrAskpassUnavailable", err)
	}
}
