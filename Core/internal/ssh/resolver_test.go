package ssh

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"dockmoor/core/internal/platform"
)

func realSSHPath(t *testing.T) string {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("ssh -G integration tests are skipped on Windows")
	}
	path, err := platform.System().SSHPath()
	if err != nil {
		t.Skipf("system ssh unavailable: %v", err)
	}
	return path
}

func writeTestConfig(t *testing.T, dir, name, content string) string {
	t.Helper()
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatalf("WriteFile(%s): %v", path, err)
	}
	return path
}

func writeFakeSSH(t *testing.T, dir, name, script string) string {
	t.Helper()
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, []byte(script), 0o700); err != nil {
		t.Fatalf("WriteFile(%s): %v", path, err)
	}
	return path
}

func TestParseShowConfig(t *testing.T) {
	output := "host example\r\nuser  alice \nidentityfile ~/.ssh/id_a\nidentityfile\t~/.ssh/id_b\n\nport 2222\n"
	directives, err := ParseShowConfig(output)
	if err != nil {
		t.Fatalf("ParseShowConfig() error: %v", err)
	}
	if len(directives) != 5 {
		t.Fatalf("len(directives) = %d, want 5: %+v", len(directives), directives)
	}
	want := []Directive{
		{Key: "host", Value: "example"},
		{Key: "user", Value: "alice"},
		{Key: "identityfile", Value: "~/.ssh/id_a"},
		{Key: "identityfile", Value: "~/.ssh/id_b"},
		{Key: "port", Value: "2222"},
	}
	for i := range want {
		if directives[i] != want[i] {
			t.Fatalf("directives[%d] = %+v, want %+v", i, directives[i], want[i])
		}
	}

	malformed := []string{
		"",
		"   \n\t\n",
		"hostname\n",
		" hostname example.com\n",
		"Hostname example.com\n",
		"host-name! example.com\n",
	}
	for _, input := range malformed {
		if _, err := ParseShowConfig(input); !errors.Is(err, ErrResolveFailed) {
			t.Fatalf("ParseShowConfig(%q) error = %v, want ErrResolveFailed", input, err)
		}
	}
}

func TestParseEffectiveConfig(t *testing.T) {
	output := strings.Join([]string{
		"host web",
		"hostname web.example.com",
		"hostname ignored.example.com",
		"user deploy",
		"port 2222",
		"proxyjump ops@bastion.example.com:2201",
		"proxycommand ssh -W %h:%p gateway.example.com",
	}, "\n") + "\n"
	got, err := parseEffectiveConfig("web", output)
	if err != nil {
		t.Fatalf("parseEffectiveConfig() error: %v", err)
	}
	want := EffectiveConfig{
		Target:       "web",
		Hostname:     "web.example.com",
		User:         "deploy",
		Port:         2222,
		ProxyJump:    "ops@bastion.example.com:2201",
		ProxyCommand: "ssh -W %h:%p gateway.example.com",
	}
	if got != want {
		t.Fatalf("parseEffectiveConfig() = %+v, want %+v", got, want)
	}

	none, err := parseEffectiveConfig("none", "hostname none.example\nuser u\nport 22\nproxyjump none\nproxycommand NONE\n")
	if err != nil {
		t.Fatalf("parseEffectiveConfig(none) error: %v", err)
	}
	if none.ProxyJump != "" || none.ProxyCommand != "" {
		t.Fatalf("none proxies = %q / %q, want empty", none.ProxyJump, none.ProxyCommand)
	}

	invalid := map[string]string{
		"missing hostname":  "user u\nport 22\n",
		"missing user":      "hostname h\nport 22\n",
		"missing port":      "hostname h\nuser u\n",
		"empty hostname":    "hostname  \nuser u\nport 22\n",
		"bad port zero":     "hostname h\nuser u\nport 0\n",
		"bad port range":    "hostname h\nuser u\nport 70000\n",
		"bad port text":     "hostname h\nuser u\nport ssh\n",
		"hostname space":    "hostname bad host\nuser u\nport 22\n",
		"user space":        "hostname h\nuser bad user\nport 22\n",
		"proxy command tab": "hostname h\nuser u\nport 22\nproxycommand foo\tbar\n",
	}
	for name, input := range invalid {
		if _, err := parseEffectiveConfig("target", input); !errors.Is(err, ErrResolveFailed) {
			t.Fatalf("%s: error = %v, want ErrResolveFailed", name, err)
		}
	}
}

func TestNewResolverValidation(t *testing.T) {
	if _, err := NewResolver("ssh", "/tmp/config"); err == nil {
		t.Fatal("NewResolver(relative ssh) returned nil error")
	}
	if _, err := NewResolver("/usr/bin/ssh", "relative/config"); !errors.Is(err, ErrInvalidConfigPath) {
		t.Fatalf("NewResolver(relative config) error = %v, want ErrInvalidConfigPath", err)
	}
	if _, err := NewResolver("/usr/bin/ssh", ""); !errors.Is(err, ErrInvalidConfigPath) {
		t.Fatalf("NewResolver(empty config) error = %v, want ErrInvalidConfigPath", err)
	}
	resolver, err := NewResolver("/usr/bin/ssh", "/tmp/ssh-config")
	if err != nil {
		t.Fatalf("NewResolver(valid) error: %v", err)
	}
	if resolver.timeout != DefaultResolveTimeout {
		t.Fatalf("default timeout = %s, want %s", resolver.timeout, DefaultResolveTimeout)
	}

	var nilResolver *Resolver
	if _, err := nilResolver.InspectConfigPath(""); err == nil {
		t.Fatal("nil Resolver.InspectConfigPath returned nil error")
	}
	if _, err := nilResolver.Resolve(context.Background(), ResolveRequest{Target: "x"}); err == nil {
		t.Fatal("nil Resolver.Resolve returned nil error")
	}
}

func TestInspectConfigPath(t *testing.T) {
	dir := t.TempDir()
	defaultPath := filepath.Join(dir, "config")
	resolver, err := NewResolver("/usr/bin/ssh", defaultPath)
	if err != nil {
		t.Fatalf("NewResolver: %v", err)
	}

	info, err := resolver.InspectConfigPath("")
	if err != nil {
		t.Fatalf("InspectConfigPath(default missing): %v", err)
	}
	if info.Path != defaultPath || info.Exists {
		t.Fatalf("default missing info = %+v, want path=%q exists=false", info, defaultPath)
	}

	content := "Host web\n  HostName web.example.com\n"
	if err := os.WriteFile(defaultPath, []byte(content), 0o600); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}
	info, err = resolver.InspectConfigPath("")
	if err != nil {
		t.Fatalf("InspectConfigPath(default existing): %v", err)
	}
	if info.Path != defaultPath || !info.Exists {
		t.Fatalf("default existing info = %+v, want path=%q exists=true", info, defaultPath)
	}

	explicit := filepath.Join(dir, "custom.conf")
	info, err = resolver.InspectConfigPath(explicit)
	if err != nil || info.Path != explicit || info.Exists {
		t.Fatalf("explicit missing info = %+v err=%v", info, err)
	}
	if err := os.WriteFile(explicit, []byte(content), 0o600); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}
	info, err = resolver.InspectConfigPath(explicit)
	if err != nil || info.Path != explicit || !info.Exists {
		t.Fatalf("explicit existing info = %+v err=%v", info, err)
	}

	if _, err := resolver.InspectConfigPath("relative/config"); !errors.Is(err, ErrInvalidConfigPath) {
		t.Fatalf("relative path error = %v, want ErrInvalidConfigPath", err)
	}
	if _, err := resolver.InspectConfigPath(dir); !errors.Is(err, ErrInvalidConfigPath) {
		t.Fatalf("directory path error = %v, want ErrInvalidConfigPath", err)
	}
	after, err := os.ReadFile(defaultPath)
	if err != nil || string(after) != content {
		t.Fatalf("default config changed: %q err=%v", after, err)
	}
}

func TestResolveInputValidation(t *testing.T) {
	dir := t.TempDir()
	configPath := writeTestConfig(t, dir, "config", "Host *\n  User fallback\n")
	resolver, err := NewResolver("/usr/bin/ssh", configPath)
	if err != nil {
		t.Fatalf("NewResolver: %v", err)
	}

	cases := []struct {
		name string
		req  ResolveRequest
		want error
	}{
		{name: "empty target", req: ResolveRequest{Target: ""}, want: ErrInvalidTarget},
		{name: "option-like target", req: ResolveRequest{Target: "-oProxyCommand=id"}, want: ErrInvalidTarget},
		{name: "userinfo target", req: ResolveRequest{Target: "alice@host"}, want: ErrInvalidTarget},
		{name: "slash target", req: ResolveRequest{Target: "host/path"}, want: ErrInvalidTarget},
		{name: "space target", req: ResolveRequest{Target: "host name"}, want: ErrInvalidTarget},
		{name: "control target", req: ResolveRequest{Target: "host\x00name"}, want: ErrInvalidTarget},
		{name: "long target", req: ResolveRequest{Target: strings.Repeat("a", maxTargetBytes+1)}, want: ErrInvalidTarget},
		{name: "option-like user", req: ResolveRequest{Target: "host", User: "-root"}, want: ErrInvalidUser},
		{name: "space user", req: ResolveRequest{Target: "host", User: "bad user"}, want: ErrInvalidUser},
		{name: "long user", req: ResolveRequest{Target: "host", User: strings.Repeat("u", maxUserBytes+1)}, want: ErrInvalidUser},
		{name: "negative port", req: ResolveRequest{Target: "host", Port: -1}, want: ErrInvalidPort},
		{name: "large port", req: ResolveRequest{Target: "host", Port: 65536}, want: ErrInvalidPort},
		{name: "relative config", req: ResolveRequest{Target: "host", ConfigPath: "relative.conf"}, want: ErrInvalidConfigPath},
		{name: "directory config", req: ResolveRequest{Target: "host", ConfigPath: dir}, want: ErrInvalidConfigPath},
		{name: "missing explicit config", req: ResolveRequest{Target: "host", ConfigPath: filepath.Join(dir, "missing.conf")}, want: ErrConfigNotFound},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := resolver.Resolve(context.Background(), tc.req); !errors.Is(err, tc.want) {
				t.Fatalf("Resolve() error = %v, want %v", err, tc.want)
			}
		})
	}
}

func TestResolveRealSSHCommonConfigs(t *testing.T) {
	sshPath := realSSHPath(t)
	dir := t.TempDir()
	includePath := writeTestConfig(t, dir, "included.conf", strings.Join([]string{
		"Host included",
		"  HostName included.example.com",
		"  User incuser",
		"  Port 2205",
	}, "\n")+"\n")
	configPath := writeTestConfig(t, dir, "config", strings.Join([]string{
		"Include " + includePath,
		"",
		"Host web",
		"  HostName 192.0.2.10",
		"  User deploy",
		"  Port 2222",
		"  ProxyJump ops@bastion.example.com:2201",
		"",
		"Host cmd",
		"  HostName cmd.internal.example",
		"  ProxyCommand ssh -W %h:%p gateway.example.com",
		"",
		"Host nonejump",
		"  HostName nj.example.com",
		"  ProxyJump none",
		"  ProxyCommand /usr/bin/nc %h %p",
		"",
		"Host *.lab",
		"  HostName wildcard.lab.example.com",
		"  User labuser",
		"",
		"Host *",
		"  User fallback",
		"  Port 2022",
		"  ServerAliveInterval 45",
	}, "\n")+"\n")

	beforeBytes, err := os.ReadFile(configPath)
	if err != nil {
		t.Fatalf("ReadFile(config): %v", err)
	}
	beforeInfo, err := os.Stat(configPath)
	if err != nil {
		t.Fatalf("Stat(config): %v", err)
	}
	beforeMod := beforeInfo.ModTime()
	beforeEntries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("ReadDir: %v", err)
	}

	resolver, err := NewResolver(sshPath, configPath)
	if err != nil {
		t.Fatalf("NewResolver: %v", err)
	}

	cases := []struct {
		name string
		req  ResolveRequest
		want EffectiveConfig
	}{
		{
			name: "specific alias with proxyjump",
			req:  ResolveRequest{Target: "web"},
			want: EffectiveConfig{Target: "web", Hostname: "192.0.2.10", User: "deploy", Port: 2222, ProxyJump: "ops@bastion.example.com:2201"},
		},
		{
			name: "proxycommand host inherits wildcard defaults",
			req:  ResolveRequest{Target: "cmd"},
			want: EffectiveConfig{Target: "cmd", Hostname: "cmd.internal.example", User: "fallback", Port: 2022, ProxyCommand: "ssh -W %h:%p gateway.example.com"},
		},
		{
			name: "proxyjump none with proxycommand",
			req:  ResolveRequest{Target: "nonejump"},
			want: EffectiveConfig{Target: "nonejump", Hostname: "nj.example.com", User: "fallback", Port: 2022, ProxyCommand: "/usr/bin/nc %h %p"},
		},
		{
			name: "wildcard host block",
			req:  ResolveRequest{Target: "node.lab"},
			want: EffectiveConfig{Target: "node.lab", Hostname: "wildcard.lab.example.com", User: "labuser", Port: 2022},
		},
		{
			name: "plain destination with global defaults",
			req:  ResolveRequest{Target: "plain.example"},
			want: EffectiveConfig{Target: "plain.example", Hostname: "plain.example", User: "fallback", Port: 2022},
		},
		{
			name: "included config",
			req:  ResolveRequest{Target: "included"},
			want: EffectiveConfig{Target: "included", Hostname: "included.example.com", User: "incuser", Port: 2205},
		},
		{
			name: "cli user and port override config",
			req:  ResolveRequest{Target: "web", User: "alice", Port: 2200},
			want: EffectiveConfig{Target: "web", Hostname: "192.0.2.10", User: "alice", Port: 2200, ProxyJump: "ops@bastion.example.com:2201"},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := resolver.Resolve(context.Background(), tc.req)
			if err != nil {
				t.Fatalf("Resolve() error: %v", err)
			}
			if got != tc.want {
				t.Fatalf("Resolve() = %+v, want %+v", got, tc.want)
			}
		})
	}

	afterBytes, err := os.ReadFile(configPath)
	if err != nil {
		t.Fatalf("ReadFile(config after): %v", err)
	}
	afterInfo, err := os.Stat(configPath)
	if err != nil {
		t.Fatalf("Stat(config after): %v", err)
	}
	if string(afterBytes) != string(beforeBytes) || !afterInfo.ModTime().Equal(beforeMod) {
		t.Fatalf("ssh config was modified during resolution")
	}
	afterEntries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("ReadDir(after): %v", err)
	}
	if len(afterEntries) != len(beforeEntries) {
		t.Fatalf("directory entries changed: before=%d after=%d", len(beforeEntries), len(afterEntries))
	}
}

func TestResolverArgumentsAndMissingDefaultConfig(t *testing.T) {
	dir := t.TempDir()
	// 默认配置不存在：不传 -F，只调用 ssh -G -- target。
	script := writeFakeSSH(t, dir, "fake-ssh-no-config", `#!/bin/sh
if [ "$#" -ne 3 ] || [ "$1" != "-G" ] || [ "$2" != "--" ] || [ "$3" != "host.example" ]; then
  echo "unexpected args: $*" >&2
  exit 91
fi
printf 'user fakeuser\nhostname host.example\nport 22\n'
`)
	resolver, err := NewResolver(script, filepath.Join(dir, "missing-config"))
	if err != nil {
		t.Fatalf("NewResolver: %v", err)
	}
	got, err := resolver.Resolve(context.Background(), ResolveRequest{Target: "host.example"})
	if err != nil {
		t.Fatalf("Resolve(default missing) error: %v", err)
	}
	want := EffectiveConfig{Target: "host.example", Hostname: "host.example", User: "fakeuser", Port: 22}
	if got != want {
		t.Fatalf("Resolve(default missing) = %+v, want %+v", got, want)
	}

	// 显式配置存在：传 -F、-l、-p、--，且每个值保持为独立参数。
	configPath := writeTestConfig(t, dir, "explicit.conf", "Host *\n  User fallback\n")
	argScript := writeFakeSSH(t, dir, "fake-ssh-args", `#!/bin/sh
if [ "$#" -ne 9 ]; then
  echo "unexpected argc: $#" >&2
  exit 90
fi
if [ "$1" != "-G" ] || [ "$2" != "-F" ] || [ "$3" != "`+configPath+`" ] || [ "$4" != "-l" ] || [ "$5" != "alice" ] || [ "$6" != "-p" ] || [ "$7" != "2200" ] || [ "$8" != "--" ] || [ "$9" != "host.example" ]; then
  echo "unexpected args: $*" >&2
  exit 91
fi
printf 'user alice\nhostname host.example\nport 2200\n'
`)
	argResolver, err := NewResolver(argScript, configPath)
	if err != nil {
		t.Fatalf("NewResolver(arg script): %v", err)
	}
	got, err = argResolver.Resolve(context.Background(), ResolveRequest{
		Target: "host.example", User: "alice", Port: 2200, ConfigPath: configPath,
	})
	if err != nil {
		t.Fatalf("Resolve(explicit config) error: %v", err)
	}
	if got.User != "alice" || got.Hostname != "host.example" || got.Port != 2200 {
		t.Fatalf("Resolve(explicit config) = %+v", got)
	}
}

func TestResolverSSHFailureRedacted(t *testing.T) {
	dir := t.TempDir()
	script := writeFakeSSH(t, dir, "fake-ssh-fail", `#!/bin/sh
echo "Bad configuration option: bogus" >&2
echo "password=hunter2" >&2
exit 255
`)
	configPath := writeTestConfig(t, dir, "config", "Host *\n  User u\n")
	resolver, err := NewResolver(script, configPath)
	if err != nil {
		t.Fatalf("NewResolver: %v", err)
	}
	_, err = resolver.Resolve(context.Background(), ResolveRequest{Target: "host.example"})
	if !errors.Is(err, ErrResolveFailed) {
		t.Fatalf("error = %v, want ErrResolveFailed", err)
	}
	msg := err.Error()
	if strings.Contains(msg, "hunter2") {
		t.Fatalf("error leaked secret: %q", msg)
	}
	if !strings.Contains(msg, "[REDACTED]") {
		t.Fatalf("error should contain redaction marker, got %q", msg)
	}
	if !strings.Contains(msg, "password=") {
		t.Fatalf("error should include redacted stderr line, got %q", msg)
	}
}

func TestResolverTimeoutAndCancellation(t *testing.T) {
	dir := t.TempDir()
	configPath := writeTestConfig(t, dir, "config", "Host *\n  User u\n")
	slow := writeFakeSSH(t, dir, "fake-ssh-slow", "#!/bin/sh\nexec /bin/sleep 3\n")
	resolver, err := NewResolver(slow, configPath)
	if err != nil {
		t.Fatalf("NewResolver: %v", err)
	}
	resolver.timeout = 150 * time.Millisecond

	start := time.Now()
	_, err = resolver.Resolve(context.Background(), ResolveRequest{Target: "host.example"})
	elapsed := time.Since(start)
	if !errors.Is(err, ErrResolveFailed) || !strings.Contains(err.Error(), "timed out") {
		t.Fatalf("timeout error = %v, want ErrResolveFailed timeout", err)
	}
	if elapsed > 2*time.Second {
		t.Fatalf("timeout took too long: %s", elapsed)
	}

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err = resolver.Resolve(ctx, ResolveRequest{Target: "host.example"})
	if !errors.Is(err, ErrResolveFailed) || !strings.Contains(err.Error(), "cancelled") {
		t.Fatalf("cancel error = %v, want ErrResolveFailed cancelled", err)
	}
}

func TestResolverOutputLimit(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("shell-script fake ssh test is skipped on Windows")
	}
	dir := t.TempDir()
	configPath := writeTestConfig(t, dir, "config", "Host *\n  User u\n")
	noisy := writeFakeSSH(t, dir, "fake-ssh-noisy", "#!/bin/sh\ndd if=/dev/zero bs=1024 count=1100 2>/dev/null | tr '\\0' 'a'\n")
	resolver, err := NewResolver(noisy, configPath)
	if err != nil {
		t.Fatalf("NewResolver: %v", err)
	}
	_, err = resolver.Resolve(context.Background(), ResolveRequest{Target: "host.example"})
	if !errors.Is(err, ErrResolveFailed) || !strings.Contains(err.Error(), "exceeds") {
		t.Fatalf("oversize error = %v, want ErrResolveFailed exceeds", err)
	}
}

func TestLimitedBuffer(t *testing.T) {
	buf := &limitedBuffer{limit: 5}
	if n, err := buf.Write([]byte("abc")); n != 3 || err != nil {
		t.Fatalf("Write(abc) = %d, %v", n, err)
	}
	if n, err := buf.Write([]byte("defgh")); n != 5 || err != nil {
		t.Fatalf("Write(defgh) = %d, %v", n, err)
	}
	if n, err := buf.Write([]byte("ignored")); n != 7 || err != nil {
		t.Fatalf("Write(ignored) = %d, %v", n, err)
	}
	if !buf.overflow || buf.String() != "abcde" {
		t.Fatalf("buffer overflow=%v value=%q, want true/abcde", buf.overflow, buf.String())
	}
	if got := lastNonEmptyLine("a\n\n  \nb  \n"); got != "b" {
		t.Fatalf("lastNonEmptyLine = %q, want b", got)
	}
	if got := truncateBytes("你好世界", 4); got != "你" {
		t.Fatalf("truncateBytes = %q, want 你", got)
	}
}
