//go:build !windows

package session

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"dockmoor/core/internal/ssh"
)

func writeExecutable(t *testing.T, path, content string) string {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), 0o700); err != nil {
		t.Fatalf("WriteFile(%s): %v", path, err)
	}
	return path
}

func writeSSHConfig(t *testing.T, path string) string {
	t.Helper()
	if err := os.WriteFile(path, []byte("Host *\n  User fallback\n"), 0o600); err != nil {
		t.Fatalf("WriteFile(%s): %v", path, err)
	}
	return path
}

func waitInfoState(t *testing.T, sess *Session, want State, timeout time.Duration) Info {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for {
		info := sess.Info()
		if info.State == want {
			return info
		}
		if info.State == StateFailed && want != StateFailed {
			t.Fatalf("session failed while waiting for %q: %+v", want, info)
		}
		if time.Now().After(deadline) {
			t.Fatalf("timeout waiting for session state %q; last=%+v", want, info)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func waitPendingHostKey(t *testing.T, mgr *Manager, sessionID string, timeout time.Duration) PendingHostKey {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for {
		for _, req := range mgr.PendingHostKeys() {
			if req.SessionID == sessionID {
				return req
			}
		}
		if time.Now().After(deadline) {
			t.Fatalf("timeout waiting for pending host key for session %q; pending=%+v", sessionID, mgr.PendingHostKeys())
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func waitPendingEmpty(t *testing.T, mgr *Manager, timeout time.Duration) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for {
		if len(mgr.PendingHostKeys()) == 0 {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("timeout waiting for pending host keys to clear; pending=%+v", mgr.PendingHostKeys())
		}
		time.Sleep(10 * time.Millisecond)
	}
}

const knownProbeBranch = `
is_probe=0
for a in "$@"; do
  if [ "$a" = "PreferredAuthentications=none" ]; then is_probe=1; fi
done
if [ "$is_probe" = "1" ]; then
  printf "debug1: Host 'host.example' is known and matches the ED25519 host key.\r\n"
  printf 'Permission denied (publickey).\r\n' >&2
  exit 255
fi
`

func TestSSHSessionStreamsOutputInputAndExit(t *testing.T) {
	dir := t.TempDir()
	configPath := writeSSHConfig(t, filepath.Join(dir, "config"))
	script := `#!/bin/sh
` + knownProbeBranch + `
printf 'ARGS:'; for a in "$@"; do printf '[%s]' "$a"; done; printf '\n'
printf 'STDOUT_MARKER\n'
printf 'STDERR_MARKER\n' >&2
printf 'ENV_TERM=%s\n' "$TERM"
printf 'ENV_COLORTERM=%s\n' "$COLORTERM"
printf 'ENV_PATH=%s\n' "$PATH"
printf 'ENV_ASKPASS=%s\n' "${SSH_ASKPASS-unset}"
printf 'SIZE=%s\n' "$(stty size)"
IFS= read -r line
printf 'GOT:%s\n' "$line"
exit 7
`
	sshPath := writeExecutable(t, filepath.Join(dir, "fake-ssh"), script)
	t.Setenv("DOCKMOOR_TEST_LEAK", "leak-value")
	t.Setenv("DISPLAY", ":99")
	t.Setenv("SSH_ASKPASS", "/evil/askpass")
	t.Setenv("PATH", "/evil/bin")

	resolver, err := ssh.NewResolver(sshPath, configPath)
	if err != nil {
		t.Fatalf("NewResolver: %v", err)
	}
	mgr := NewManagerWithSSH("/bin/sh", resolver)
	defer mgr.CloseAll()

	info, err := mgr.CreateSSH(ssh.ResolveRequest{Target: "host.example", User: "deploy", Port: 2222}, "", 100, 30)
	if err != nil {
		t.Fatalf("CreateSSH: %v", err)
	}
	if info.Kind != KindSSH || info.State != StateConnecting || info.PID != 0 || info.Cols != 100 || info.Rows != 30 {
		t.Fatalf("unexpected initial info: %+v", info)
	}
	if mgr.Count() != 1 {
		t.Fatalf("Count() = %d, want 1", mgr.Count())
	}
	sess, ok := mgr.Get(info.ID)
	if !ok {
		t.Fatalf("Get(%q) not found", info.ID)
	}
	sink := newTestSink()
	sess.Attach(sink)

	running := waitInfoState(t, sess, StateRunning, 5*time.Second)
	if running.PID <= 0 {
		t.Fatalf("running info PID = %d, want > 0", running.PID)
	}

	wantArgs := "ARGS:[-tt][-F][" + configPath + "][-l][deploy][-p][2222][-o][StrictHostKeyChecking=yes][--][host.example]"
	deadline := time.Now().Add(5 * time.Second)
	for !strings.Contains(sink.String(), "SIZE=30 100") {
		if time.Now().After(deadline) {
			t.Fatalf("timeout waiting for ssh output; got:\n%s", sink.String())
		}
		time.Sleep(10 * time.Millisecond)
	}
	out := sink.String()
	required := []string{
		wantArgs,
		"STDOUT_MARKER",
		"STDERR_MARKER",
		"ENV_TERM=xterm-256color",
		"ENV_COLORTERM=truecolor",
		"ENV_PATH=/usr/bin:/bin:/usr/sbin:/sbin",
		"ENV_ASKPASS=unset",
		"SIZE=30 100",
	}
	for _, marker := range required {
		if !strings.Contains(out, marker) {
			t.Fatalf("output missing %q:\n%s", marker, out)
		}
	}
	if strings.Contains(out, "leak-value") || strings.Contains(out, "/evil/") {
		t.Fatalf("unsafe parent environment leaked:\n%s", out)
	}

	if err := sess.WriteInput([]byte("hello\n")); err != nil {
		t.Fatalf("WriteInput: %v", err)
	}
	sink.waitData(t, "GOT:hello", 5*time.Second)
	if code := sink.waitExit(t, 5*time.Second); code != 7 {
		t.Fatalf("exit code = %d, want 7", code)
	}
	if err := mgr.Close(info.ID); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if mgr.Count() != 0 {
		t.Fatalf("Count() = %d, want 0", mgr.Count())
	}
}

func TestSSHSessionWithSecretUsesAskpassFD(t *testing.T) {
	dir := t.TempDir()
	configPath := writeSSHConfig(t, filepath.Join(dir, "config"))
	askpassPath := writeExecutable(t, filepath.Join(dir, "fake-askpass"), `#!/bin/sh
IFS= read -r line <&3 || exit 1
printf '%s\n' "$line"
`)
	script := `#!/bin/sh
` + knownProbeBranch + `
printf 'ARGS:'; for a in "$@"; do printf '[%s]' "$a"; done; printf '\n'
printf 'ASKPASS_REQUIRE=%s\n' "$SSH_ASKPASS_REQUIRE"
answer=$("$SSH_ASKPASS" "Password:")
printf 'ASKPASS_STATUS=%s\n' "$?"
printf 'ASKPASS_ANSWER=%s\n' "$answer"
env | grep -q 'session-secret' && echo 'SECRET_IN_ENV=yes' || echo 'SECRET_IN_ENV=no'
exit 0
`
	// 预检分支必须不带 askpass/密码；若泄漏直接让探测失败。
	script = strings.Replace(script, `is_probe=1; fi`, `is_probe=1; [ -n "${SSH_ASKPASS+x}" ] && { echo 'probe leaked SSH_ASKPASS' >&2; exit 99; }; fi`, 1)
	sshPath := writeExecutable(t, filepath.Join(dir, "fake-ssh"), script)
	t.Setenv("DOCKMOOR_TEST_LEAK", "leak-value")

	resolver, err := ssh.NewResolverWithAskpass(sshPath, configPath, askpassPath)
	if err != nil {
		t.Fatalf("NewResolverWithAskpass: %v", err)
	}
	mgr := NewManagerWithSSH("/bin/sh", resolver)
	defer mgr.CloseAll()

	info, err := mgr.CreateSSH(ssh.ResolveRequest{Target: "host.example"}, "session-secret", 80, 24)
	if err != nil {
		t.Fatalf("CreateSSH: %v", err)
	}
	sess, _ := mgr.Get(info.ID)
	sink := newTestSink()
	sess.Attach(sink)
	sink.waitData(t, "ASKPASS_ANSWER=session-secret", 5*time.Second)
	if code := sink.waitExit(t, 5*time.Second); code != 0 {
		t.Fatalf("exit code = %d, want 0; info=%+v", code, sess.Info())
	}
	out := sink.String()
	for _, marker := range []string{"ASKPASS_REQUIRE=force", "ASKPASS_STATUS=0", "SECRET_IN_ENV=no"} {
		if !strings.Contains(out, marker) {
			t.Fatalf("output missing %q:\n%s", marker, out)
		}
	}
	for _, line := range strings.Split(out, "\n") {
		if strings.HasPrefix(line, "ARGS:") && strings.Contains(line, "session-secret") {
			t.Fatalf("secret leaked into argv: %s", line)
		}
	}
}

func TestSSHHostKeyAcceptStartsSession(t *testing.T) {
	dir := t.TempDir()
	configPath := writeSSHConfig(t, filepath.Join(dir, "config"))
	started := filepath.Join(dir, "session-started")
	script := `#!/bin/sh
is_probe=0
for a in "$@"; do
  if [ "$a" = "PreferredAuthentications=none" ]; then is_probe=1; fi
done
if [ "$is_probe" = "1" ]; then
  printf "The authenticity of host 'host.example ([127.0.0.1]:2222)' can't be established.\r\n"
  printf 'ED25519 key fingerprint is: SHA256:yiTQcuMGDvPf9q8eXzU1PE8akALkGlIrisumlTq/Uag\r\n'
  printf 'Are you sure you want to continue connecting (yes/no/[fingerprint])? '
  IFS= read -r answer
  if [ "$answer" = "yes" ]; then
    printf 'Warning: Permanently added host.example (ED25519) to the list of known hosts.\r\n'
    printf 'Permission denied (publickey).\r\n' >&2
  else
    printf 'Host key verification failed.\r\n' >&2
  fi
  exit 255
fi
printf 'started\n' > ` + started + `
printf 'SESSION_OK\n'
IFS= read -r line
printf 'SESSION_INPUT=%s\n' "$line"
exit 0
`
	sshPath := writeExecutable(t, filepath.Join(dir, "fake-ssh"), script)
	resolver, err := ssh.NewResolver(sshPath, configPath)
	if err != nil {
		t.Fatalf("NewResolver: %v", err)
	}
	mgr := NewManagerWithSSH("/bin/sh", resolver)
	defer mgr.CloseAll()

	info, err := mgr.CreateSSH(ssh.ResolveRequest{Target: "host.example"}, "", 80, 24)
	if err != nil {
		t.Fatalf("CreateSSH: %v", err)
	}
	if info.State != StateConnecting || info.PID != 0 {
		t.Fatalf("initial info = %+v", info)
	}
	sess, _ := mgr.Get(info.ID)
	sink := newTestSink()
	sess.Attach(sink)

	pending := waitPendingHostKey(t, mgr, info.ID, 5*time.Second)
	if pending.RequestID == "" || pending.Target != "host.example" ||
		pending.Host != "host.example ([127.0.0.1]:2222)" ||
		pending.KeyType != "ED25519" ||
		pending.Fingerprint != "SHA256:yiTQcuMGDvPf9q8eXzU1PE8akALkGlIrisumlTq/Uag" ||
		!strings.Contains(pending.Prompt, "Are you sure you want to continue connecting") {
		t.Fatalf("unexpected pending request: %+v", pending)
	}
	if got := sess.Info(); got.State != StateConnecting || got.PID != 0 {
		t.Fatalf("info while pending = %+v", got)
	}
	if err := mgr.DecideHostKey(pending.RequestID, true); err != nil {
		t.Fatalf("DecideHostKey(accept): %v", err)
	}
	if err := mgr.DecideHostKey(pending.RequestID, true); !errors.Is(err, ErrHostKeyRequestNotFound) {
		t.Fatalf("second DecideHostKey error = %v, want ErrHostKeyRequestNotFound", err)
	}
	waitPendingEmpty(t, mgr, 2*time.Second)
	running := waitInfoState(t, sess, StateRunning, 5*time.Second)
	if running.PID <= 0 {
		t.Fatalf("running info = %+v", running)
	}
	sink.waitData(t, "SESSION_OK", 5*time.Second)
	if err := sess.WriteInput([]byte("accepted\n")); err != nil {
		t.Fatalf("WriteInput: %v", err)
	}
	sink.waitData(t, "SESSION_INPUT=accepted", 5*time.Second)
	if code := sink.waitExit(t, 5*time.Second); code != 0 {
		t.Fatalf("exit code = %d, want 0", code)
	}
	if data, err := os.ReadFile(started); err != nil || strings.TrimSpace(string(data)) != "started" {
		t.Fatalf("actual session start marker = (%q, %v)", data, err)
	}
}

func hostKeyScript(dir, mode string) string {
	started := filepath.Join(dir, "session-started")
	prelude := `#!/bin/sh
is_probe=0
for a in "$@"; do
  if [ "$a" = "PreferredAuthentications=none" ]; then is_probe=1; fi
done
if [ "$is_probe" = "1" ]; then
`
	suffix := `fi
printf 'started\n' > ` + started + `
printf 'SESSION_SHOULD_NOT_START\n'
exit 0
`
	switch mode {
	case "approve":
		return prelude + `  printf "The authenticity of host 'host.example' can't be established.\r\n"
  printf 'ED25519 key fingerprint is: SHA256:yiTQcuMGDvPf9q8eXzU1PE8akALkGlIrisumlTq/Uag\r\n'
  printf 'Are you sure you want to continue connecting (yes/no/[fingerprint])? '
  IFS= read -r answer
  if [ "$answer" = "yes" ]; then
    printf 'Permission denied (publickey).\r\n' >&2
  else
    printf 'Host key verification failed.\r\n' >&2
  fi
  exit 255
` + suffix
	case "reject":
		return prelude + `  printf "The authenticity of host 'host.example' can't be established.\r\n"
  printf 'ED25519 key fingerprint is: SHA256:yiTQcuMGDvPf9q8eXzU1PE8akALkGlIrisumlTq/Uag\r\n'
  printf 'Are you sure you want to continue connecting (yes/no/[fingerprint])? '
  IFS= read -r answer
  printf 'Host key verification failed.\r\n' >&2
  exit 255
` + suffix
	case "changed":
		return prelude + `  printf '@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@\r\n'
  printf '@    WARNING: REMOTE HOST IDENTIFICATION HAS CHANGED!     @\r\n'
  printf 'Host key for [127.0.0.1]:22222 has changed and you have requested strict checking.\r\n'
  printf 'Host key verification failed.\r\n' >&2
  exit 255
` + suffix
	case "timeout":
		return prelude + `  printf "The authenticity of host 'host.example' can't be established.\r\n"
  printf 'ED25519 key fingerprint is: SHA256:yiTQcuMGDvPf9q8eXzU1PE8akALkGlIrisumlTq/Uag\r\n'
  printf 'Are you sure you want to continue connecting (yes/no/[fingerprint])? '
  IFS= read -r answer
  printf 'Host key verification failed.\r\n' >&2
  exit 255
` + suffix
	}
	return "#!/bin/sh\nexit 1\n"
}

func TestSSHHostKeyRejectAndChangedFailures(t *testing.T) {
	cases := []struct {
		name        string
		mode        string
		wantErrSub  string
		wantPending bool
	}{
		{name: "reject", mode: "reject", wantErrSub: "host key was not accepted", wantPending: true},
		{name: "changed", mode: "changed", wantErrSub: "REMOTE HOST IDENTIFICATION HAS CHANGED", wantPending: false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			configPath := writeSSHConfig(t, filepath.Join(dir, "config"))
			sshPath := writeExecutable(t, filepath.Join(dir, "fake-ssh"), hostKeyScript(dir, tc.mode))
			resolver, err := ssh.NewResolver(sshPath, configPath)
			if err != nil {
				t.Fatalf("NewResolver: %v", err)
			}
			mgr := NewManagerWithSSH("/bin/sh", resolver)
			defer mgr.CloseAll()

			info, err := mgr.CreateSSH(ssh.ResolveRequest{Target: "host.example"}, "", 80, 24)
			if err != nil {
				t.Fatalf("CreateSSH: %v", err)
			}
			sess, _ := mgr.Get(info.ID)
			sink := newTestSink()
			sess.Attach(sink)

			if tc.wantPending {
				pending := waitPendingHostKey(t, mgr, info.ID, 5*time.Second)
				if err := mgr.DecideHostKey(pending.RequestID, false); err != nil {
					t.Fatalf("DecideHostKey(reject): %v", err)
				}
			}

			failed := waitInfoState(t, sess, StateFailed, 5*time.Second)
			if !strings.Contains(failed.Error, tc.wantErrSub) {
				t.Fatalf("failed error = %q, want substring %q", failed.Error, tc.wantErrSub)
			}
			if failed.PID != 0 {
				t.Fatalf("failed info PID = %d, want 0", failed.PID)
			}
			waitPendingEmpty(t, mgr, 2*time.Second)

			select {
			case errMsg := <-sink.errCh:
				if !strings.Contains(errMsg, tc.wantErrSub) {
					t.Fatalf("stream error frame = %q, want substring %q", errMsg, tc.wantErrSub)
				}
			case <-time.After(3 * time.Second):
				t.Fatalf("timeout waiting for stream Error frame; info=%+v", sess.Info())
			}
			if code := sink.waitExit(t, 3*time.Second); code != -1 {
				t.Fatalf("exit code = %d, want -1", code)
			}
			if _, err := os.Stat(filepath.Join(dir, "session-started")); !os.IsNotExist(err) {
				t.Fatalf("actual ssh session must not start; stat err=%v", err)
			}
		})
	}
}

func TestSSHHostKeyLateAttachGetsErrorAndExit(t *testing.T) {
	dir := t.TempDir()
	configPath := writeSSHConfig(t, filepath.Join(dir, "config"))
	sshPath := writeExecutable(t, filepath.Join(dir, "fake-ssh"), hostKeyScript(dir, "changed"))
	resolver, err := ssh.NewResolver(sshPath, configPath)
	if err != nil {
		t.Fatalf("NewResolver: %v", err)
	}
	mgr := NewManagerWithSSH("/bin/sh", resolver)
	defer mgr.CloseAll()
	info, err := mgr.CreateSSH(ssh.ResolveRequest{Target: "host.example"}, "", 80, 24)
	if err != nil {
		t.Fatalf("CreateSSH: %v", err)
	}
	sess, _ := mgr.Get(info.ID)
	waitInfoState(t, sess, StateFailed, 5*time.Second)

	// 晚挂载（未在失败前 Attach）：必须补发 Error + Exit(-1)。
	sink := newTestSink()
	sess.Attach(sink)
	select {
	case errMsg := <-sink.errCh:
		if !strings.Contains(errMsg, "REMOTE HOST IDENTIFICATION HAS CHANGED") {
			t.Fatalf("late Error frame = %q", errMsg)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("timeout waiting for late Error frame")
	}
	if code := sink.waitExit(t, 3*time.Second); code != -1 {
		t.Fatalf("late exit code = %d, want -1", code)
	}
}

func TestSSHHostKeyTimeoutAndCloseWhilePending(t *testing.T) {
	t.Run("timeout", func(t *testing.T) {
		dir := t.TempDir()
		configPath := writeSSHConfig(t, filepath.Join(dir, "config"))
		sshPath := writeExecutable(t, filepath.Join(dir, "fake-ssh"), hostKeyScript(dir, "timeout"))
		resolver, err := ssh.NewResolver(sshPath, configPath)
		if err != nil {
			t.Fatalf("NewResolver: %v", err)
		}
		mgr := NewManagerWithSSH("/bin/sh", resolver)
		mgr.hostKeyTimeout = 150 * time.Millisecond
		defer mgr.CloseAll()
		info, err := mgr.CreateSSH(ssh.ResolveRequest{Target: "host.example"}, "", 80, 24)
		if err != nil {
			t.Fatalf("CreateSSH: %v", err)
		}
		sess, _ := mgr.Get(info.ID)
		waitPendingHostKey(t, mgr, info.ID, 3*time.Second)
		failed := waitInfoState(t, sess, StateFailed, 5*time.Second)
		if !strings.Contains(failed.Error, "timed out") {
			t.Fatalf("timeout error = %q, want contains timed out", failed.Error)
		}
		waitPendingEmpty(t, mgr, 2*time.Second)
		if _, err := os.Stat(filepath.Join(dir, "session-started")); !os.IsNotExist(err) {
			t.Fatalf("actual ssh session must not start after timeout; stat err=%v", err)
		}
	})

	t.Run("close while pending", func(t *testing.T) {
		dir := t.TempDir()
		configPath := writeSSHConfig(t, filepath.Join(dir, "config"))
		sshPath := writeExecutable(t, filepath.Join(dir, "fake-ssh"), hostKeyScript(dir, "timeout"))
		resolver, err := ssh.NewResolver(sshPath, configPath)
		if err != nil {
			t.Fatalf("NewResolver: %v", err)
		}
		mgr := NewManagerWithSSH("/bin/sh", resolver)
		defer mgr.CloseAll()
		info, err := mgr.CreateSSH(ssh.ResolveRequest{Target: "host.example"}, "", 80, 24)
		if err != nil {
			t.Fatalf("CreateSSH: %v", err)
		}
		waitPendingHostKey(t, mgr, info.ID, 3*time.Second)
		if err := mgr.Close(info.ID); err != nil {
			t.Fatalf("Close: %v", err)
		}
		if got := mgr.PendingHostKeys(); len(got) != 0 {
			t.Fatalf("PendingHostKeys after Close = %+v, want empty", got)
		}
		time.Sleep(150 * time.Millisecond)
		if _, err := os.Stat(filepath.Join(dir, "session-started")); !os.IsNotExist(err) {
			t.Fatalf("actual ssh session must not start after Close; stat err=%v", err)
		}
	})
}

func TestCreateSSHValidationAndUnavailable(t *testing.T) {
	dir := t.TempDir()
	configPath := writeSSHConfig(t, filepath.Join(dir, "config"))
	askpassPath := writeExecutable(t, filepath.Join(dir, "fake-askpass"), "#!/bin/sh\nexit 0\n")
	sshPath := writeExecutable(t, filepath.Join(dir, "fake-ssh"), "#!/bin/sh\nexit 0\n")
	noAskpass, err := ssh.NewResolver(sshPath, configPath)
	if err != nil {
		t.Fatalf("NewResolver: %v", err)
	}
	withAskpass, err := ssh.NewResolverWithAskpass(sshPath, configPath, askpassPath)
	if err != nil {
		t.Fatalf("NewResolverWithAskpass: %v", err)
	}

	plain := NewManager("/bin/sh")
	if _, err := plain.CreateSSH(ssh.ResolveRequest{Target: "host"}, "", 80, 24); !errors.Is(err, ErrSSHUnavailable) {
		t.Fatalf("CreateSSH without resolver error = %v, want ErrSSHUnavailable", err)
	}

	mgr := NewManagerWithSSH("/bin/sh", withAskpass)
	defer mgr.CloseAll()
	cases := []struct {
		name   string
		req    ssh.ResolveRequest
		secret string
		cols   uint16
		rows   uint16
		want   error
	}{
		{"zero cols", ssh.ResolveRequest{Target: "host"}, "", 0, 24, ErrInvalidSize},
		{"too tall", ssh.ResolveRequest{Target: "host"}, "", 80, MaxRows + 1, ErrInvalidSize},
		{"invalid target", ssh.ResolveRequest{Target: "-oProxyCommand=id"}, "", 80, 24, ssh.ErrInvalidTarget},
		{"missing config", ssh.ResolveRequest{Target: "host", ConfigPath: filepath.Join(dir, "missing.conf")}, "", 80, 24, ssh.ErrConfigNotFound},
		{"invalid secret", ssh.ResolveRequest{Target: "host"}, "bad\nsecret", 80, 24, ssh.ErrInvalidSecret},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := mgr.CreateSSH(tc.req, tc.secret, tc.cols, tc.rows); !errors.Is(err, tc.want) {
				t.Fatalf("CreateSSH() error = %v, want %v", err, tc.want)
			}
		})
	}
	if mgr.Count() != 0 {
		t.Fatalf("failed CreateSSH left %d sessions registered", mgr.Count())
	}

	noAskMgr := NewManagerWithSSH("/bin/sh", noAskpass)
	defer noAskMgr.CloseAll()
	if _, err := noAskMgr.CreateSSH(ssh.ResolveRequest{Target: "host"}, "secret", 80, 24); !errors.Is(err, ssh.ErrAskpassUnavailable) {
		t.Fatalf("CreateSSH secret without askpass error = %v, want ErrAskpassUnavailable", err)
	}
}

func TestSSHSessionsReuseControlMasterAndCleanup(t *testing.T) {
	if _, err := os.Stat("/usr/bin/python3"); err != nil {
		t.Skip("/usr/bin/python3 not available for fake mux socket helper")
	}
	dir, err := os.MkdirTemp("/tmp", "dmsess-")
	if err != nil {
		t.Fatalf("MkdirTemp: %v", err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })

	configPath := writeSSHConfig(t, filepath.Join(dir, "config"))
	pyPath := filepath.Join(dir, "fake_mux.py")
	pyScript := `import os, socket, sys
args = sys.argv[1:]
control = ""
path = ""
for i, a in enumerate(args):
    if a.startswith("ControlMaster="):
        control = a.split("=", 1)[1]
    if a == "-S" and i + 1 < len(args):
        path = args[i + 1]
print("ARGS:" + "".join("[" + a + "]" for a in args), flush=True)
if control == "yes":
    try:
        os.unlink(path)
    except FileNotFoundError:
        pass
    s = socket.socket(socket.AF_UNIX, socket.SOCK_STREAM)
    s.bind(path)
    os.chmod(path, 0o777)
    s.listen(8)
    print("ROLE=master", flush=True)
elif control == "no":
    print("ROLE=slave", flush=True)
else:
    print("ROLE=direct", flush=True)
while True:
    line = sys.stdin.readline()
    if not line:
        break
    line = line.rstrip("\n")
    print("GOT:" + line, flush=True)
    if line == "exit":
        sys.exit(0)
`
	if err := os.WriteFile(pyPath, []byte(pyScript), 0o600); err != nil {
		t.Fatalf("WriteFile python helper: %v", err)
	}
	script := `#!/bin/sh
` + knownProbeBranch + `
exec /usr/bin/python3 "` + pyPath + `" "$@"
`
	sshPath := writeExecutable(t, filepath.Join(dir, "fake-ssh"), script)
	resolver, err := ssh.NewResolver(sshPath, configPath)
	if err != nil {
		t.Fatalf("NewResolver: %v", err)
	}
	controlDir := filepath.Join(dir, "control")
	control, err := ssh.NewControlManager(resolver, controlDir)
	if err != nil {
		t.Fatalf("NewControlManager: %v", err)
	}
	defer func() { _ = control.Close() }()
	mgr := NewManagerWithSSHAndControl("/bin/sh", resolver, control)
	defer mgr.CloseAll()

	req := ssh.ResolveRequest{Target: "host.example", User: "deploy", Port: 2222}
	sockPath, err := control.SocketPath(req)
	if err != nil {
		t.Fatalf("SocketPath: %v", err)
	}
	waitSocketMode := func(want os.FileMode) {
		t.Helper()
		deadline := time.Now().Add(5 * time.Second)
		for {
			info, err := os.Lstat(sockPath)
			if err == nil && info.Mode()&os.ModeSocket != 0 && info.Mode().Perm() == want {
				return
			}
			if time.Now().After(deadline) {
				t.Fatalf("timeout waiting for socket %s mode %04o; last info=%v err=%v", sockPath, want, info, err)
			}
			time.Sleep(10 * time.Millisecond)
		}
	}

	// 第一条会话：主连接。
	info1, err := mgr.CreateSSH(req, "", 100, 30)
	if err != nil {
		t.Fatalf("CreateSSH #1: %v", err)
	}
	sess1, _ := mgr.Get(info1.ID)
	sink1 := newTestSink()
	sess1.Attach(sink1)
	waitInfoState(t, sess1, StateRunning, 5*time.Second)
	sink1.waitData(t, "ROLE=master", 5*time.Second)
	waitSocketMode(0o600)
	if info, _ := os.Stat(controlDir); info.Mode().Perm() != 0o700 {
		t.Fatalf("control dir mode = %04o, want 0700", info.Mode().Perm())
	}
	for _, marker := range []string{
		"[-o][RequestTTY=force]",
		"[-M][-S][" + sockPath + "]",
		"[-o][ControlMaster=yes]",
		"[-o][ControlPersist=no]",
	} {
		if !strings.Contains(sink1.String(), marker) {
			t.Fatalf("master session missing %q:\n%s", marker, sink1.String())
		}
	}
	if strings.Contains(sink1.String(), "[-tt]") {
		t.Fatalf("master session must not use -tt:\n%s", sink1.String())
	}

	// 第二条会话：复用同一 socket 的从连接。
	info2, err := mgr.CreateSSH(req, "", 90, 25)
	if err != nil {
		t.Fatalf("CreateSSH #2: %v", err)
	}
	sess2, _ := mgr.Get(info2.ID)
	sink2 := newTestSink()
	sess2.Attach(sink2)
	waitInfoState(t, sess2, StateRunning, 5*time.Second)
	sink2.waitData(t, "ROLE=slave", 5*time.Second)
	for _, marker := range []string{
		"[-o][RequestTTY=force]",
		"[-S][" + sockPath + "]",
		"[-o][ControlMaster=no]",
		"[-o][ControlPersist=no]",
	} {
		if !strings.Contains(sink2.String(), marker) {
			t.Fatalf("slave session missing %q:\n%s", marker, sink2.String())
		}
	}
	if strings.Contains(sink2.String(), "[-M]") || strings.Contains(sink2.String(), "[-tt]") {
		t.Fatalf("slave session args incorrect:\n%s", sink2.String())
	}

	// 关闭从会话不影响主连接和 socket。
	if err := sess2.WriteInput([]byte("exit\n")); err != nil {
		t.Fatalf("write slave exit: %v", err)
	}
	sink2.waitExit(t, 5*time.Second)
	if _, err := os.Lstat(sockPath); err != nil {
		t.Fatalf("socket disappeared after slave exit: %v", err)
	}
	if got := sess1.Info().State; got != StateRunning {
		t.Fatalf("master state after slave exit = %q, want running", got)
	}

	// 关闭主会话：退出帧发出前 socket 已清理。
	if err := sess1.WriteInput([]byte("exit\n")); err != nil {
		t.Fatalf("write master exit: %v", err)
	}
	sink1.waitExit(t, 5*time.Second)
	if _, err := os.Lstat(sockPath); !os.IsNotExist(err) {
		t.Fatalf("socket still exists after master exit: err=%v", err)
	}

	// 断开后重新连接应重新成为主连接。
	info3, err := mgr.CreateSSH(req, "", 80, 24)
	if err != nil {
		t.Fatalf("CreateSSH #3: %v", err)
	}
	sess3, _ := mgr.Get(info3.ID)
	sink3 := newTestSink()
	sess3.Attach(sink3)
	waitInfoState(t, sess3, StateRunning, 5*time.Second)
	sink3.waitData(t, "ROLE=master", 5*time.Second)
	if err := sess3.WriteInput([]byte("exit\n")); err != nil {
		t.Fatalf("write third exit: %v", err)
	}
	sink3.waitExit(t, 5*time.Second)
	if _, err := os.Lstat(sockPath); !os.IsNotExist(err) {
		t.Fatalf("socket still exists after third session exit: err=%v", err)
	}
}

func waitPendingJob(t *testing.T, mgr *Manager, jobID string, timeout time.Duration) PendingHostKey {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for {
		for _, req := range mgr.PendingHostKeys() {
			if req.JobID == jobID {
				return req
			}
		}
		if time.Now().After(deadline) {
			t.Fatalf("timeout waiting for pending host key for job %q; pending=%+v", jobID, mgr.PendingHostKeys())
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func waitHostKeyJobState(t *testing.T, mgr *Manager, jobID, want string, timeout time.Duration) HostKeyCheckInfo {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for {
		info, err := mgr.HostKeyCheckStatus(jobID)
		if err != nil {
			t.Fatalf("HostKeyCheckStatus(%s): %v", jobID, err)
		}
		if info.State == want {
			return info
		}
		if info.State != HostKeyStateChecking {
			t.Fatalf("host key job %s ended in %q (%s), want %q", jobID, info.State, info.Error, want)
		}
		if time.Now().After(deadline) {
			t.Fatalf("timeout waiting for host key job %s state %q; last=%+v", jobID, want, info)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestAsyncHostKeyCheckApproveRejectChangedAndValidation(t *testing.T) {
	newManager := func(t *testing.T, mode string) (*Manager, string) {
		t.Helper()
		dir := t.TempDir()
		configPath := writeSSHConfig(t, filepath.Join(dir, "config"))
		sshPath := writeExecutable(t, filepath.Join(dir, "fake-ssh"), hostKeyScript(dir, mode))
		resolver, err := ssh.NewResolver(sshPath, configPath)
		if err != nil {
			t.Fatalf("NewResolver: %v", err)
		}
		return NewManagerWithSSH("/bin/sh", resolver), configPath
	}

	t.Run("approve", func(t *testing.T) {
		mgr, configPath := newManager(t, "approve")
		defer mgr.CloseAll()
		info, err := mgr.BeginHostKeyCheck(ssh.ResolveRequest{Target: "host.example", ConfigPath: configPath}, "sftp")
		if err != nil {
			t.Fatalf("BeginHostKeyCheck: %v", err)
		}
		if info.JobID == "" || info.State != HostKeyStateChecking {
			t.Fatalf("initial info = %+v", info)
		}
		pending := waitPendingJob(t, mgr, info.JobID, 5*time.Second)
		if pending.SessionID != "" || pending.Operation != "sftp" || pending.JobID != info.JobID ||
			pending.Fingerprint == "" || pending.Host == "" {
			t.Fatalf("pending = %+v", pending)
		}
		if err := mgr.DecideHostKey(pending.RequestID, true); err != nil {
			t.Fatalf("DecideHostKey: %v", err)
		}
		info = waitHostKeyJobState(t, mgr, info.JobID, HostKeyStateVerified, 5*time.Second)
		if info.Error != "" {
			t.Fatalf("verified info error = %q", info.Error)
		}
		waitPendingEmpty(t, mgr, 2*time.Second)
		if _, err := os.Stat(filepath.Join(filepath.Dir(configPath), "session-started")); !os.IsNotExist(err) {
			t.Fatalf("probe must not start actual ssh session; stat err=%v", err)
		}
	})

	t.Run("reject", func(t *testing.T) {
		mgr, configPath := newManager(t, "reject")
		defer mgr.CloseAll()
		info, err := mgr.BeginHostKeyCheck(ssh.ResolveRequest{Target: "host.example", ConfigPath: configPath}, "forward")
		if err != nil {
			t.Fatalf("BeginHostKeyCheck: %v", err)
		}
		pending := waitPendingJob(t, mgr, info.JobID, 5*time.Second)
		if pending.Operation != "forward" {
			t.Fatalf("pending operation = %q, want forward", pending.Operation)
		}
		if err := mgr.DecideHostKey(pending.RequestID, false); err != nil {
			t.Fatalf("DecideHostKey: %v", err)
		}
		info = waitHostKeyJobState(t, mgr, info.JobID, HostKeyStateRejected, 5*time.Second)
		if !strings.Contains(info.Error, "host key was not accepted") {
			t.Fatalf("rejected error = %q", info.Error)
		}
		waitPendingEmpty(t, mgr, 2*time.Second)
	})

	t.Run("changed", func(t *testing.T) {
		mgr, configPath := newManager(t, "changed")
		defer mgr.CloseAll()
		info, err := mgr.BeginHostKeyCheck(ssh.ResolveRequest{Target: "host.example", ConfigPath: configPath}, "sftp")
		if err != nil {
			t.Fatalf("BeginHostKeyCheck: %v", err)
		}
		info = waitHostKeyJobState(t, mgr, info.JobID, HostKeyStateChanged, 5*time.Second)
		if !strings.Contains(info.Error, "REMOTE HOST IDENTIFICATION HAS CHANGED") {
			t.Fatalf("changed error = %q", info.Error)
		}
	})

	t.Run("validation", func(t *testing.T) {
		mgr, configPath := newManager(t, "approve")
		defer mgr.CloseAll()
		if _, err := mgr.BeginHostKeyCheck(ssh.ResolveRequest{Target: "host.example", ConfigPath: configPath}, ""); !errors.Is(err, ErrInvalidHostKeyOperation) {
			t.Fatalf("empty operation error = %v", err)
		}
		if _, err := mgr.BeginHostKeyCheck(ssh.ResolveRequest{Target: "host.example", ConfigPath: configPath}, "bad op"); !errors.Is(err, ErrInvalidHostKeyOperation) {
			t.Fatalf("bad operation error = %v", err)
		}
		if _, err := mgr.BeginHostKeyCheck(ssh.ResolveRequest{Target: "host.example", ConfigPath: filepath.Join(t.TempDir(), "missing")}, "sftp"); !errors.Is(err, ssh.ErrConfigNotFound) {
			t.Fatalf("missing config error = %v", err)
		}
		if _, err := mgr.HostKeyCheckStatus("missing-job"); !errors.Is(err, ErrHostKeyCheckNotFound) {
			t.Fatalf("missing job error = %v", err)
		}
	})

	t.Run("close while pending", func(t *testing.T) {
		mgr, configPath := newManager(t, "approve")
		info, err := mgr.BeginHostKeyCheck(ssh.ResolveRequest{Target: "host.example", ConfigPath: configPath}, "sftp")
		if err != nil {
			t.Fatalf("BeginHostKeyCheck: %v", err)
		}
		waitPendingJob(t, mgr, info.JobID, 5*time.Second)
		mgr.CloseAll()
		if _, err := mgr.HostKeyCheckStatus(info.JobID); !errors.Is(err, ErrHostKeyCheckNotFound) {
			t.Fatalf("status after CloseAll = %v, want ErrHostKeyCheckNotFound", err)
		}
		if got := mgr.PendingHostKeys(); len(got) != 0 {
			t.Fatalf("pending after CloseAll = %+v", got)
		}
	})
}
