package ssh

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestParseHostKeyPrompt(t *testing.T) {
	raw := "debug1: some line\r\nThe authenticity of host '[127.0.0.1]:22222 ([127.0.0.1]:22222)' can't be established.\r\nED25519 key fingerprint is: SHA256:yiTQcuMGDvPf9q8eXzU1PE8akALkGlIrisumlTq/Uag\r\nThis key is not known by any other names.\r\nAre you sure you want to continue connecting (yes/no/[fingerprint])? "
	got, err := ParseHostKeyPrompt(raw)
	if err != nil {
		t.Fatalf("ParseHostKeyPrompt: %v", err)
	}
	if got.Host != "[127.0.0.1]:22222 ([127.0.0.1]:22222)" {
		t.Fatalf("Host = %q", got.Host)
	}
	if got.KeyType != "ED25519" || got.Fingerprint != "SHA256:yiTQcuMGDvPf9q8eXzU1PE8akALkGlIrisumlTq/Uag" {
		t.Fatalf("key = (%q, %q)", got.KeyType, got.Fingerprint)
	}
	if !strings.HasPrefix(got.Prompt, "The authenticity of host") {
		t.Fatalf("Prompt = %q, want trimmed to authenticity line", got.Prompt)
	}
	if strings.Contains(got.Prompt, "debug1") {
		t.Fatalf("Prompt leaked probe debug output: %q", got.Prompt)
	}

	// 无冒号变体 + RSA。
	rawNoColon := "The authenticity of host 'web.example.com' can't be established.\nRSA key fingerprint is SHA256:abcdefABCDEF0123456789abcdefABCDEF01234567\nAre you sure you want to continue connecting (yes/no/[fingerprint])?\n"
	got, err = ParseHostKeyPrompt(rawNoColon)
	if err != nil {
		t.Fatalf("ParseHostKeyPrompt(no colon): %v", err)
	}
	if got.Host != "web.example.com" || got.KeyType != "RSA" || got.Fingerprint != "SHA256:abcdefABCDEF0123456789abcdefABCDEF01234567" {
		t.Fatalf("parsed = %+v", got)
	}

	// MD5 指纹格式。
	md5Raw := "The authenticity of host 'h' can't be established.\nECDSA key fingerprint is MD5:aa:bb:cc:dd:ee:ff:00:11:22:33:44:55:66:77:88:99.\nAre you sure you want to continue connecting (yes/no/[fingerprint])?"
	if got, err := ParseHostKeyPrompt(md5Raw); err != nil || got.Fingerprint != "MD5:aa:bb:cc:dd:ee:ff:00:11:22:33:44:55:66:77:88:99" {
		t.Fatalf("MD5 parse = (%+v, %v)", got, err)
	}

	bad := []string{
		"",
		"Are you sure you want to continue connecting (yes/no/[fingerprint])?",
		"The authenticity of host 'h' can't be established.\nAre you sure you want to continue connecting (yes/no/[fingerprint])?",
		"The authenticity of host 'h' can't be established.\nED25519 key fingerprint is: SHA256:abc\nSomething else?",
	}
	for _, input := range bad {
		if _, err := ParseHostKeyPrompt(input); !errors.Is(err, ErrHostKeyPromptInvalid) {
			t.Fatalf("ParseHostKeyPrompt(%q) error = %v, want ErrHostKeyPromptInvalid", input, err)
		}
	}
}

func hostKeyTestResolver(t *testing.T, script string) (*Resolver, string) {
	t.Helper()
	dir := t.TempDir()
	configPath := writeTestConfig(t, dir, "config", "Host *\n  User fallback\n")
	sshPath := writeFakeSSH(t, dir, "fake-ssh", script)
	resolver, err := NewResolver(sshPath, configPath)
	if err != nil {
		t.Fatalf("NewResolver: %v", err)
	}
	return resolver, configPath
}

func TestVerifyHostKeyAccept(t *testing.T) {
	dir := t.TempDir()
	logPath := filepath.Join(dir, "probe.log")
	script := `#!/bin/sh
{
  printf 'ARGS:'; for a in "$@"; do printf '[%s]' "$a"; done; printf '\n'
  printf 'ENV_ASKPASS=%s\n' "${SSH_ASKPASS-unset}"
  printf 'ENV_DISPLAY=%s\n' "${DISPLAY-unset}"
  printf 'ENV_LC_ALL=%s\n' "${LC_ALL-unset}"
  printf 'ENV_SSH_AUTH_SOCK=%s\n' "${SSH_AUTH_SOCK-unset}"
} > ` + logPath + `
printf "The authenticity of host 'web.example.com ([127.0.0.1]:2222)' can't be established.\r\n"
printf 'ED25519 key fingerprint is: SHA256:yiTQcuMGDvPf9q8eXzU1PE8akALkGlIrisumlTq/Uag\r\n'
printf 'This key is not known by any other names.\r\n'
printf 'Are you sure you want to continue connecting (yes/no/[fingerprint])? '
IFS= read -r answer
printf 'ANSWER=%s\n' "$answer" >> ` + logPath + `
if [ "$answer" = "yes" ]; then
  printf 'Warning: Permanently added '\''web.example.com'\'' (ED25519) to the list of known hosts.\r\n'
  printf 'Permission denied (publickey).\r\n' >&2
else
  printf 'Host key verification failed.\r\n' >&2
fi
exit 255
`
	resolver, configPath := hostKeyTestResolver(t, script)
	t.Setenv("SSH_ASKPASS", "/evil/askpass")
	t.Setenv("DISPLAY", ":0")
	t.Setenv("LC_ALL", "zh_CN.UTF-8")
	t.Setenv("SSH_AUTH_SOCK", "/tmp/evil-agent.sock")

	var gotPrompt HostKeyPrompt
	calls := 0
	err := resolver.VerifyHostKey(context.Background(), ResolveRequest{Target: "web", User: "alice", Port: 2222}, HostKeyPrompterFunc(func(ctx context.Context, p HostKeyPrompt) (bool, error) {
		calls++
		gotPrompt = p
		return true, nil
	}))
	if err != nil {
		t.Fatalf("VerifyHostKey(accept): %v", err)
	}
	if calls != 1 {
		t.Fatalf("prompter calls = %d, want 1", calls)
	}
	if gotPrompt.Target != "web" || gotPrompt.Host != "web.example.com ([127.0.0.1]:2222)" ||
		gotPrompt.KeyType != "ED25519" || gotPrompt.Fingerprint != "SHA256:yiTQcuMGDvPf9q8eXzU1PE8akALkGlIrisumlTq/Uag" ||
		!strings.Contains(gotPrompt.Prompt, "Are you sure you want to continue connecting") {
		t.Fatalf("unexpected prompt: %+v", gotPrompt)
	}

	logData, err := os.ReadFile(logPath)
	if err != nil {
		t.Fatalf("ReadFile(log): %v", err)
	}
	logText := string(logData)
	wantArgs := "ARGS:[-v][-tt][-F][" + configPath + "][-l][alice][-p][2222]" +
		"[-o][StrictHostKeyChecking=ask][-o][BatchMode=no][-o][PreferredAuthentications=none]" +
		"[-o][PasswordAuthentication=no][-o][KbdInteractiveAuthentication=no][-o][PubkeyAuthentication=no]" +
		"[-o][GSSAPIAuthentication=no][-o][HostbasedAuthentication=no][-o][UpdateHostKeys=no][--][web]"
	if !strings.Contains(logText, wantArgs) {
		t.Fatalf("probe args mismatch:\n%s\nwant substring:\n%s", logText, wantArgs)
	}
	for _, want := range []string{
		"ENV_ASKPASS=unset",
		"ENV_DISPLAY=unset",
		"ENV_LC_ALL=C",
		"ENV_SSH_AUTH_SOCK=unset",
		"ANSWER=yes",
	} {
		if !strings.Contains(logText, want) {
			t.Fatalf("probe log missing %q:\n%s", want, logText)
		}
	}
}

func TestVerifyHostKeyReject(t *testing.T) {
	dir := t.TempDir()
	logPath := filepath.Join(dir, "probe.log")
	script := `#!/bin/sh
printf "The authenticity of host 'host.example' can't be established.\n"
printf 'ED25519 key fingerprint is: SHA256:abcdefABCDEF0123456789abcdefABCDEF01234567\n'
printf 'Are you sure you want to continue connecting (yes/no/[fingerprint])? '
IFS= read -r answer
printf 'ANSWER=%s\n' "$answer" > ` + logPath + `
printf 'Host key verification failed.\r\n' >&2
exit 255
`
	resolver, _ := hostKeyTestResolver(t, script)
	calls := 0
	err := resolver.VerifyHostKey(context.Background(), ResolveRequest{Target: "host.example"}, HostKeyPrompterFunc(func(ctx context.Context, p HostKeyPrompt) (bool, error) {
		calls++
		return false, nil
	}))
	if !errors.Is(err, ErrHostKeyRejected) {
		t.Fatalf("VerifyHostKey(reject) error = %v, want ErrHostKeyRejected", err)
	}
	if calls != 1 {
		t.Fatalf("prompter calls = %d, want 1", calls)
	}
	logData, err := os.ReadFile(logPath)
	if err != nil {
		t.Fatalf("ReadFile(log): %v", err)
	}
	if strings.TrimSpace(string(logData)) != "ANSWER=no" {
		t.Fatalf("probe answer = %q, want ANSWER=no", logData)
	}
}

func TestVerifyHostKeyChangedIsHardRejected(t *testing.T) {
	script := `#!/bin/sh
printf '@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@\r\n'
printf '@    WARNING: REMOTE HOST IDENTIFICATION HAS CHANGED!     @\r\n'
printf '@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@\r\n'
printf 'The fingerprint for the ED25519 key sent by the remote host is\r\n'
printf 'SHA256:yiTQcuMGDvPf9q8eXzU1PE8akALkGlIrisumlTq/Uag.\r\n'
printf 'Host key for '[127.0.0.1]:22222' has changed and you have requested strict checking.\r\n'
printf 'Host key verification failed.\r\n' >&2
exit 255
`
	resolver, _ := hostKeyTestResolver(t, script)
	calls := 0
	err := resolver.VerifyHostKey(context.Background(), ResolveRequest{Target: "host.example"}, HostKeyPrompterFunc(func(ctx context.Context, p HostKeyPrompt) (bool, error) {
		calls++
		return true, nil
	}))
	if !errors.Is(err, ErrHostKeyChanged) {
		t.Fatalf("VerifyHostKey(changed) error = %v, want ErrHostKeyChanged", err)
	}
	if calls != 0 {
		t.Fatalf("prompter calls = %d, want 0 (changed key must never prompt)", calls)
	}
	if !strings.Contains(err.Error(), "REMOTE HOST IDENTIFICATION HAS CHANGED") {
		t.Fatalf("error does not include changed-host warning: %v", err)
	}
}

func TestVerifyHostKeyKnownHost(t *testing.T) {
	script := `#!/bin/sh
printf "debug1: Host '[127.0.0.1]:22222' is known and matches the ED25519 host key.\r\n"
printf 'debug1: Found key in /tmp/known_hosts:1\r\n'
printf 'Permission denied (publickey).\r\n' >&2
exit 255
`
	resolver, _ := hostKeyTestResolver(t, script)
	calls := 0
	err := resolver.VerifyHostKey(context.Background(), ResolveRequest{Target: "host.example"}, HostKeyPrompterFunc(func(ctx context.Context, p HostKeyPrompt) (bool, error) {
		calls++
		return true, nil
	}))
	if err != nil {
		t.Fatalf("VerifyHostKey(known): %v", err)
	}
	if calls != 0 {
		t.Fatalf("prompter calls = %d, want 0 for known host", calls)
	}
}

func TestVerifyHostKeyInvalidPromptAndFailure(t *testing.T) {
	// 提示缺少指纹：拒绝继续且不询问 UI。
	script := `#!/bin/sh
printf "The authenticity of host 'bad.example' can't be established.\r\n"
printf 'Are you sure you want to continue connecting (yes/no/[fingerprint])? '
IFS= read -r answer
printf 'Host key verification failed.\r\n' >&2
exit 255
`
	resolver, _ := hostKeyTestResolver(t, script)
	calls := 0
	err := resolver.VerifyHostKey(context.Background(), ResolveRequest{Target: "bad.example"}, HostKeyPrompterFunc(func(ctx context.Context, p HostKeyPrompt) (bool, error) {
		calls++
		return true, nil
	}))
	if !errors.Is(err, ErrHostKeyPromptInvalid) {
		t.Fatalf("invalid prompt error = %v, want ErrHostKeyPromptInvalid", err)
	}
	if calls != 0 {
		t.Fatalf("prompter calls = %d, want 0", calls)
	}

	// 没有任何主机密钥成功标记的失败输出（例如连接被拒绝）必须报错，不能放行。
	connRefused := `#!/bin/sh
printf 'ssh: connect to host 127.0.0.1 port 1: Connection refused\r\n' >&2
exit 255
`
	resolver2, _ := hostKeyTestResolver(t, connRefused)
	err = resolver2.VerifyHostKey(context.Background(), ResolveRequest{Target: "host.example"}, HostKeyPrompterFunc(func(ctx context.Context, p HostKeyPrompt) (bool, error) {
		return true, nil
	}))
	if !errors.Is(err, ErrHostKeyVerification) {
		t.Fatalf("connection refused error = %v, want ErrHostKeyVerification", err)
	}
	if !strings.Contains(err.Error(), "Connection refused") {
		t.Fatalf("error missing probe excerpt: %v", err)
	}
}

func TestVerifyHostKeyCancelKillsProbe(t *testing.T) {
	dir := t.TempDir()
	promptSeen := filepath.Join(dir, "seen")
	script := `#!/bin/sh
printf "The authenticity of host 'cancel.example' can't be established.\n"
printf 'ED25519 key fingerprint is: SHA256:abcdefABCDEF0123456789abcdefABCDEF01234567\n'
printf 'Are you sure you want to continue connecting (yes/no/[fingerprint])? '
printf 'prompted\n' > ` + promptSeen + `
IFS= read -r answer
exit 255
`
	resolver, _ := hostKeyTestResolver(t, script)
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	start := time.Now()
	err := resolver.VerifyHostKey(ctx, ResolveRequest{Target: "cancel.example"}, HostKeyPrompterFunc(func(pctx context.Context, p HostKeyPrompt) (bool, error) {
		cancel() // 用户界面取消/会话关闭
		<-pctx.Done()
		return false, pctx.Err()
	}))
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("cancel error = %v, want context.Canceled", err)
	}
	if elapsed := time.Since(start); elapsed > 2*time.Second {
		t.Fatalf("cancellation took %v", elapsed)
	}
}

func TestVerifyHostKeyValidation(t *testing.T) {
	resolver, _ := hostKeyTestResolver(t, "#!/bin/sh\nexit 0\n")
	var nilResolver *Resolver
	if err := nilResolver.VerifyHostKey(context.Background(), ResolveRequest{Target: "h"}, HostKeyPrompterFunc(func(context.Context, HostKeyPrompt) (bool, error) { return true, nil })); err == nil {
		t.Fatal("nil resolver VerifyHostKey succeeded")
	}
	if err := resolver.VerifyHostKey(context.Background(), ResolveRequest{Target: "-oProxyCommand=id"}, HostKeyPrompterFunc(func(context.Context, HostKeyPrompt) (bool, error) { return true, nil })); !errors.Is(err, ErrInvalidTarget) {
		t.Fatalf("invalid target error = %v, want ErrInvalidTarget", err)
	}
	if err := resolver.VerifyHostKey(context.Background(), ResolveRequest{Target: "h"}, nil); err == nil {
		t.Fatal("nil prompter VerifyHostKey succeeded")
	}
}

func TestValidateSession(t *testing.T) {
	dir := t.TempDir()
	configPath := writeTestConfig(t, dir, "config", "Host *\n  User fallback\n")
	askpass := writeFakeSSH(t, dir, "askpass", "#!/bin/sh\nexit 0\n")
	sshPath := writeFakeSSH(t, dir, "ssh", "#!/bin/sh\nexit 0\n")
	resolver, _ := NewResolver(sshPath, configPath)
	withAskpass, _ := NewResolverWithAskpass(sshPath, configPath, askpass)

	if err := resolver.ValidateSession(ResolveRequest{Target: "host.example"}, ""); err != nil {
		t.Fatalf("ValidateSession valid: %v", err)
	}
	if err := resolver.ValidateSession(ResolveRequest{Target: "-bad"}, ""); !errors.Is(err, ErrInvalidTarget) {
		t.Fatalf("invalid target error = %v", err)
	}
	if err := resolver.ValidateSession(ResolveRequest{Target: "host"}, "secret"); !errors.Is(err, ErrAskpassUnavailable) {
		t.Fatalf("secret without askpass error = %v", err)
	}
	if err := withAskpass.ValidateSession(ResolveRequest{Target: "host"}, "bad\nsecret"); !errors.Is(err, ErrInvalidSecret) {
		t.Fatalf("invalid secret error = %v", err)
	}
	if err := withAskpass.ValidateSession(ResolveRequest{Target: "host"}, "secret"); err != nil {
		t.Fatalf("valid secret with askpass error = %v", err)
	}
}

func TestVerifyHostKeyRepeatedSkipsProbeAndExpires(t *testing.T) {
	dir := t.TempDir()
	countPath := filepath.Join(dir, "count")
	script := `#!/bin/sh
n=0
[ -f ` + countPath + ` ] && n=$(cat ` + countPath + `)
n=$((n + 1))
printf '%s' "$n" > ` + countPath + `
printf "debug1: Host 'known.example' is known and matches the ED25519 host key.\r\n"
printf 'Permission denied (publickey).\r\n' >&2
exit 255
`
	resolver, _ := hostKeyTestResolver(t, script)
	req := ResolveRequest{Target: "known.example", User: "alice", Port: 2222}
	prompter := HostKeyPrompterFunc(func(context.Context, HostKeyPrompt) (bool, error) {
		t.Fatal("prompter should not be called for known host")
		return false, nil
	})
	for i := 0; i < 3; i++ {
		if err := resolver.VerifyHostKey(context.Background(), req, prompter); err != nil {
			t.Fatalf("VerifyHostKey call %d: %v", i+1, err)
		}
	}
	data, err := os.ReadFile(countPath)
	if err != nil || strings.TrimSpace(string(data)) != "1" {
		t.Fatalf("probe count = %q err=%v, want 1 probe for repeated known host", data, err)
	}

	// 到期后应重新探测。
	resolver.hostKeyMu.Lock()
	for key := range resolver.hostKeyVerified {
		resolver.hostKeyVerified[key] = time.Now().Add(-hostKeyVerifiedTTL - time.Second)
	}
	resolver.hostKeyMu.Unlock()
	if err := resolver.VerifyHostKey(context.Background(), req, prompter); err != nil {
		t.Fatalf("VerifyHostKey after expiry: %v", err)
	}
	data, err = os.ReadFile(countPath)
	if err != nil || strings.TrimSpace(string(data)) != "2" {
		t.Fatalf("probe count after expiry = %q err=%v, want 2", data, err)
	}

	// 不同目标独立缓存。
	other := req
	other.Target = "other.example"
	if err := resolver.VerifyHostKey(context.Background(), other, prompter); err != nil {
		t.Fatalf("VerifyHostKey other target: %v", err)
	}
	data, err = os.ReadFile(countPath)
	if err != nil || strings.TrimSpace(string(data)) != "3" {
		t.Fatalf("probe count for different target = %q err=%v, want 3", data, err)
	}
}
