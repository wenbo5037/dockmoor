package rpc

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"dockmoor/core/internal/session"
	"dockmoor/core/internal/ssh"
)

const rpcKnownProbeBranch = `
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

func startSSHSessionTestServer(t *testing.T, fakeSSHScript, askpassScript string) (*testServer, string, string) {
	t.Helper()
	dir := t.TempDir()
	configPath := filepath.Join(dir, "config")
	if err := os.WriteFile(configPath, []byte("Host *\n  User fallback\n"), 0o600); err != nil {
		t.Fatalf("WriteFile(config): %v", err)
	}
	sshPath := filepath.Join(dir, "fake-ssh")
	if err := os.WriteFile(sshPath, []byte(fakeSSHScript), 0o700); err != nil {
		t.Fatalf("WriteFile(fake ssh): %v", err)
	}
	askpassPath := ""
	if askpassScript != "" {
		askpassPath = filepath.Join(dir, "fake-askpass")
		if err := os.WriteFile(askpassPath, []byte(askpassScript), 0o700); err != nil {
			t.Fatalf("WriteFile(fake askpass): %v", err)
		}
	}
	resolver, err := ssh.NewResolverWithAskpass(sshPath, configPath, askpassPath)
	if err != nil {
		t.Fatalf("ssh.NewResolverWithAskpass: %v", err)
	}
	mgr := session.NewManagerWithSSH("/bin/sh", resolver)
	t.Cleanup(mgr.CloseAll)
	ts := startTestServerWith(t, func(srv *Server) {
		srv.sshResolver = resolver
		srv.sessions = mgr
	})
	return ts, configPath, askpassPath
}

func handshakeTestClient(t *testing.T, sock string) *Client {
	t.Helper()
	client, err := Dial(sock)
	if err != nil {
		t.Fatalf("Dial: %v", err)
	}
	t.Cleanup(func() { _ = client.Close() })
	if _, err := client.Handshake("ssh-session-rpc-test", "0.1.0"); err != nil {
		t.Fatalf("Handshake: %v", err)
	}
	return client
}

func rpcWaitSessionState(t *testing.T, client *Client, sessionID string, want session.State, timeout time.Duration) session.Info {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for {
		info, err := client.GetSession(sessionID)
		if err != nil {
			t.Fatalf("GetSession(%q): %v", sessionID, err)
		}
		if info.State == want {
			return *info
		}
		if info.State == session.StateFailed && want != session.StateFailed {
			t.Fatalf("session failed while waiting for %q: %+v", want, *info)
		}
		if time.Now().After(deadline) {
			t.Fatalf("timeout waiting for session %q state %q; last=%+v", sessionID, want, *info)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func rpcWaitPending(t *testing.T, client *Client, sessionID string, timeout time.Duration) session.PendingHostKey {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for {
		pending, err := client.PendingHostKeys(sessionID)
		if err != nil {
			t.Fatalf("PendingHostKeys: %v", err)
		}
		if len(pending) > 0 {
			return pending[0]
		}
		if time.Now().After(deadline) {
			t.Fatalf("timeout waiting for pending host key; session=%q", sessionID)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func rpcWaitPendingEmpty(t *testing.T, client *Client, timeout time.Duration) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for {
		pending, err := client.PendingHostKeys("")
		if err != nil {
			t.Fatalf("PendingHostKeys: %v", err)
		}
		if len(pending) == 0 {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("timeout waiting for pending host keys to clear: %+v", pending)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestSSHSessionRPCAndBinaryStream(t *testing.T) {
	script := `#!/bin/sh
` + rpcKnownProbeBranch + `
printf 'ARGS:'; for a in "$@"; do printf '[%s]' "$a"; done; printf '\n'
printf 'OUT_READY\n'
printf 'ERR_MARKER\n' >&2
printf 'SIZE=%s\n' "$(stty size)"
IFS= read -r line
printf 'INPUT=%s\n' "$line"
exit 5
`
	ts, configPath, _ := startSSHSessionTestServer(t, script, "")
	client := handshakeTestClient(t, ts.sock)

	info, err := client.CreateSession(SessionCreateParams{
		Kind:   "ssh",
		Cols:   100,
		Rows:   30,
		Target: "alias.example",
		User:   "alice",
		Port:   2222,
	})
	if err != nil {
		t.Fatalf("CreateSession(ssh): %v", err)
	}
	if info.Kind != session.KindSSH || info.State != session.StateConnecting || info.PID != 0 || info.Cols != 100 || info.Rows != 30 {
		t.Fatalf("unexpected initial ssh session info: %+v", *info)
	}
	t.Cleanup(func() { _ = client.CloseSession(info.ID) })

	stream := dialStream(t, ts.sock)
	stream.writeFrame(t, FrameAttach, []byte(info.ID))

	running := rpcWaitSessionState(t, client, info.ID, session.StateRunning, 5*time.Second)
	if running.PID <= 0 {
		t.Fatalf("running ssh info = %+v, want PID > 0", running)
	}

	var output bytes.Buffer
	deadline := time.Now().Add(5 * time.Second)
	for !strings.Contains(output.String(), "SIZE=30 100") {
		remaining := time.Until(deadline)
		if remaining <= 0 {
			t.Fatalf("timeout waiting for ssh output; got:\n%s", output.String())
		}
		typ, payload := stream.readFrame(t, remaining)
		switch typ {
		case FrameData:
			output.Write(payload)
		case FrameError:
			t.Fatalf("error frame: %s", payload)
		default:
			t.Fatalf("unexpected frame %s while waiting for ssh output", typ)
		}
	}
	wantArgs := "ARGS:[-tt][-F][" + configPath + "][-l][alice][-p][2222][-o][StrictHostKeyChecking=yes][--][alias.example]"
	for _, marker := range []string{wantArgs, "OUT_READY", "ERR_MARKER", "SIZE=30 100"} {
		if !strings.Contains(output.String(), marker) {
			t.Fatalf("ssh stream output missing %q:\n%s", marker, output.String())
		}
	}

	// Resize 帧调整本地 PTY 尺寸，会话状态同步更新。
	stream.writeFrame(t, FrameResize, encodeResizePayload(120, 40))
	sess, ok := ts.srv.sessions.Get(info.ID)
	if !ok {
		t.Fatalf("session %q not registered", info.ID)
	}
	resizeDeadline := time.Now().Add(3 * time.Second)
	for {
		if got := sess.Info(); got.Cols == 120 && got.Rows == 40 {
			break
		}
		if time.Now().After(resizeDeadline) {
			t.Fatalf("ssh resize not applied, info=%+v", sess.Info())
		}
		time.Sleep(10 * time.Millisecond)
	}
	if got, err := client.GetSession(info.ID); err != nil || got.Cols != 120 || got.Rows != 40 {
		t.Fatalf("session.get after resize = (%+v, %v)", got, err)
	}

	// Input 帧写入 ssh 的 PTY；ssh 退出后收到 Exit 帧与真实退出码。
	stream.writeFrame(t, FrameInput, []byte("stream-rpc\n"))
	var echoed bytes.Buffer
	for !strings.Contains(echoed.String(), "INPUT=stream-rpc") {
		typ, payload := stream.readFrame(t, 5*time.Second)
		switch typ {
		case FrameData:
			echoed.Write(payload)
		case FrameError:
			t.Fatalf("error frame: %s", payload)
		default:
			t.Fatalf("unexpected frame %s while waiting for ssh input echo", typ)
		}
	}
	exitPayload := stream.readUntil(t, FrameExit, 5*time.Second)
	if code, err := decodeExitPayload(exitPayload); err != nil || code != 5 {
		t.Fatalf("ssh exit code = (%d, %v), want (5, nil)", code, err)
	}
}

func TestSSHSessionRPCDefaultSizeAndAskpassPathSetting(t *testing.T) {
	script := `#!/bin/sh
` + rpcKnownProbeBranch + `
printf 'SIZE=%s\n' "$(stty size)"
exit 0
`
	ts, _, askpassPath := startSSHSessionTestServer(t, script, "#!/bin/sh\nexit 0\n")
	if askpassPath == "" {
		t.Fatal("test askpass helper not created")
	}
	client := handshakeTestClient(t, ts.sock)
	info, err := client.CreateSession(SessionCreateParams{
		Kind:   "ssh",
		Target: "host.example",
	})
	if err != nil {
		t.Fatalf("CreateSession(default size): %v", err)
	}
	defer func() { _ = client.CloseSession(info.ID) }()
	if info.Kind != session.KindSSH || info.State != session.StateConnecting || info.Cols != session.DefaultCols || info.Rows != session.DefaultRows {
		t.Fatalf("default ssh session info = %+v", *info)
	}
	stream := dialStream(t, ts.sock)
	stream.writeFrame(t, FrameAttach, []byte(info.ID))
	payload := stream.readUntil(t, FrameData, 5*time.Second)
	if !strings.Contains(string(payload), "SIZE=24 80") {
		t.Fatalf("default ssh PTY size output = %q, want SIZE=24 80", payload)
	}
	if exitPayload := stream.readUntil(t, FrameExit, 5*time.Second); func() int {
		code, _ := decodeExitPayload(exitPayload)
		return code
	}() != 0 {
		t.Fatalf("default ssh exit payload = %x, want code 0", exitPayload)
	}
}

func TestSSHSessionRPCValidationErrors(t *testing.T) {
	ts, _, _ := startSSHSessionTestServer(t, "#!/bin/sh\nexit 0\n", "")
	client := handshakeTestClient(t, ts.sock)
	missing := filepath.Join(t.TempDir(), "missing.conf")

	requireRPCError(t, func() error {
		_, err := client.CreateSession(SessionCreateParams{Kind: "ssh"})
		return err
	}(), CodeInvalidParams)
	requireRPCError(t, func() error {
		_, err := client.CreateSession(SessionCreateParams{Kind: "ssh", Target: "-oProxyCommand=id"})
		return err
	}(), CodeInvalidParams)
	requireRPCError(t, func() error {
		_, err := client.CreateSession(SessionCreateParams{Kind: "ssh", Target: "host", User: "bad user"})
		return err
	}(), CodeInvalidParams)
	requireRPCError(t, func() error {
		_, err := client.CreateSession(SessionCreateParams{Kind: "ssh", Target: "host", Port: 70000})
		return err
	}(), CodeInvalidParams)
	requireRPCError(t, func() error {
		_, err := client.CreateSession(SessionCreateParams{Kind: "ssh", Target: "host", ConfigPath: "relative.conf"})
		return err
	}(), CodeInvalidParams)
	requireRPCError(t, func() error {
		_, err := client.CreateSession(SessionCreateParams{Kind: "ssh", Target: "host", ConfigPath: missing})
		return err
	}(), CodeSSHConfigNotFound)
	requireRPCError(t, func() error {
		_, err := client.CreateSession(SessionCreateParams{Kind: "ssh", Target: "host", Cols: session.MaxCols + 1})
		return err
	}(), CodeInvalidParams)

	if ts.srv.sessions.Count() != 0 {
		t.Fatalf("failed ssh session.create left %d sessions", ts.srv.sessions.Count())
	}

	var info session.Info
	requireRPCError(t, client.Call(MethodSessionGet, map[string]any{}, &info), CodeInvalidParams)
	requireRPCError(t, client.Call(MethodSessionGet, map[string]any{"sessionId": "s999"}, &info), CodeSessionNotFound)
	requireRPCError(t, client.Call(MethodSessionHostKeyDecision, map[string]any{"accept": true}, &OKResult{}), CodeInvalidParams)
	requireRPCError(t, client.Call(MethodSessionHostKeyDecision, map[string]any{"requestId": "hk1"}, &OKResult{}), CodeInvalidParams)
	requireRPCError(t, client.Call(MethodSessionHostKeyDecision, map[string]any{"requestId": "hk1", "accept": true}, &OKResult{}), CodeHostKeyRequestNotFound)
}

func hostKeyRPCProbeScript(mode, startedPath string) string {
	prelude := `#!/bin/sh
is_probe=0
for a in "$@"; do
  if [ "$a" = "PreferredAuthentications=none" ]; then is_probe=1; fi
done
if [ "$is_probe" = "1" ]; then
`
	suffix := `fi
printf 'started\n' > ` + startedPath + `
printf 'SESSION_OK\n'
IFS= read -r line
printf 'SESSION_INPUT=%s\n' "$line"
exit 0
`
	switch mode {
	case "prompt":
		return prelude + `  printf "The authenticity of host 'host.example ([127.0.0.1]:2222)' can't be established.\r\n"
  printf 'ED25519 key fingerprint is: SHA256:yiTQcuMGDvPf9q8eXzU1PE8akALkGlIrisumlTq/Uag\r\n'
  printf 'This key is not known by any other names.\r\n'
  printf 'Are you sure you want to continue connecting (yes/no/[fingerprint])? '
  IFS= read -r answer
  if [ "$answer" = "yes" ]; then
    printf 'Warning: Permanently added host.example (ED25519) to the list of known hosts.\r\n'
    printf 'Permission denied (publickey).\r\n' >&2
  else
    printf 'Host key verification failed.\r\n' >&2
  fi
  exit 255
` + suffix
	case "changed":
		return prelude + `  printf '@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@\r\n'
  printf '@    WARNING: REMOTE HOST IDENTIFICATION HAS CHANGED!     @\r\n'
  printf 'The fingerprint for the ED25519 key sent by the remote host is\r\n'
  printf 'SHA256:yiTQcuMGDvPf9q8eXzU1PE8akALkGlIrisumlTq/Uag.\r\n'
  printf 'Host key for [127.0.0.1]:22222 has changed and you have requested strict checking.\r\n'
  printf 'Host key verification failed.\r\n' >&2
  exit 255
` + suffix
	}
	return "#!/bin/sh\nexit 1\n"
}

func readStreamUntilExit(t *testing.T, stream *streamConn, timeout time.Duration) (code int, data string, errText string) {
	t.Helper()
	var output bytes.Buffer
	var errs bytes.Buffer
	deadline := time.Now().Add(timeout)
	for {
		remaining := time.Until(deadline)
		if remaining <= 0 {
			t.Fatalf("timeout waiting for Exit frame; data=%q errors=%q", output.String(), errs.String())
		}
		typ, payload := stream.readFrame(t, remaining)
		switch typ {
		case FrameData:
			output.Write(payload)
		case FrameError:
			errs.Write(payload)
			errs.WriteByte('\n')
		case FrameExit:
			c, err := decodeExitPayload(payload)
			if err != nil {
				t.Fatalf("decodeExitPayload: %v", err)
			}
			return c, output.String(), errs.String()
		default:
			t.Fatalf("unexpected frame %s while waiting for Exit", typ)
		}
	}
}

func TestSessionHostKeyRPCFlow(t *testing.T) {
	t.Run("first connection accepted", func(t *testing.T) {
		dir := t.TempDir()
		started := filepath.Join(dir, "session-started")
		ts, _, _ := startSSHSessionTestServer(t, hostKeyRPCProbeScript("prompt", started), "")
		client := handshakeTestClient(t, ts.sock)

		info, err := client.CreateSession(SessionCreateParams{
			Kind:   "ssh",
			Target: "host.example",
			User:   "alice",
			Port:   2222,
		})
		if err != nil {
			t.Fatalf("CreateSession: %v", err)
		}
		t.Cleanup(func() { _ = client.CloseSession(info.ID) })
		if info.State != session.StateConnecting || info.PID != 0 {
			t.Fatalf("initial info = %+v", *info)
		}
		stream := dialStream(t, ts.sock)
		stream.writeFrame(t, FrameAttach, []byte(info.ID))

		// 过滤参数：错误的 sessionId 返回空列表且 JSON 为 []。
		var filtered SessionHostKeyPendingResult
		if err := client.Call(MethodSessionHostKeyPending, SessionHostKeyPendingParams{SessionID: "s999"}, &filtered); err != nil {
			t.Fatalf("hostKeyPending(filter): %v", err)
		}
		if filtered.Requests == nil || len(filtered.Requests) != 0 {
			t.Fatalf("filtered pending = %+v, want non-nil empty", filtered)
		}

		pending := rpcWaitPending(t, client, info.ID, 5*time.Second)
		if pending.RequestID == "" || pending.SessionID != info.ID || pending.Target != "host.example" ||
			pending.Host != "host.example ([127.0.0.1]:2222)" || pending.KeyType != "ED25519" ||
			pending.Fingerprint != "SHA256:yiTQcuMGDvPf9q8eXzU1PE8akALkGlIrisumlTq/Uag" ||
			!strings.Contains(pending.Prompt, "Are you sure you want to continue connecting") {
			t.Fatalf("unexpected pending host key: %+v", pending)
		}
		if got := rpcWaitSessionState(t, client, info.ID, session.StateConnecting, time.Second); got.PID != 0 {
			t.Fatalf("connecting info = %+v", got)
		}

		// 参数校验：缺 requestId / 缺 accept 为 -32602；未知 requestId 为 -32030。
		requireRPCError(t, client.Call(MethodSessionHostKeyDecision, map[string]any{}, &OKResult{}), CodeInvalidParams)
		requireRPCError(t, client.Call(MethodSessionHostKeyDecision, map[string]any{"requestId": pending.RequestID}, &OKResult{}), CodeInvalidParams)
		requireRPCError(t, client.Call(MethodSessionHostKeyDecision, map[string]any{"requestId": "missing", "accept": true}, &OKResult{}), CodeHostKeyRequestNotFound)

		if err := client.DecideHostKey(pending.RequestID, true); err != nil {
			t.Fatalf("DecideHostKey(accept): %v", err)
		}
		requireRPCError(t, client.DecideHostKey(pending.RequestID, true), CodeHostKeyRequestNotFound)
		rpcWaitPendingEmpty(t, client, 2*time.Second)

		running := rpcWaitSessionState(t, client, info.ID, session.StateRunning, 5*time.Second)
		if running.PID <= 0 || running.Error != "" {
			t.Fatalf("running info = %+v", running)
		}
		stream.writeFrame(t, FrameInput, []byte("accepted\n"))
		code, output, errText := readStreamUntilExit(t, stream, 5*time.Second)
		if code != 0 || errText != "" {
			t.Fatalf("accepted stream exit=%d errors=%q output=%q", code, errText, output)
		}
		if !strings.Contains(output, "SESSION_OK") || !strings.Contains(output, "SESSION_INPUT=accepted") {
			t.Fatalf("accepted stream output = %q, want SESSION_OK and input echo", output)
		}
		if data, err := os.ReadFile(started); err != nil || strings.TrimSpace(string(data)) != "started" {
			t.Fatalf("actual ssh session marker = (%q, %v)", data, err)
		}
	})

	for _, tc := range []struct {
		name       string
		mode       string
		accept     bool
		wantErrSub string
		wantPrompt bool
	}{
		{name: "first connection rejected", mode: "prompt", accept: false, wantErrSub: "host key was not accepted", wantPrompt: true},
		{name: "changed key hard rejected", mode: "changed", wantErrSub: "REMOTE HOST IDENTIFICATION HAS CHANGED", wantPrompt: false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			started := filepath.Join(dir, "session-started")
			ts, _, _ := startSSHSessionTestServer(t, hostKeyRPCProbeScript(tc.mode, started), "")
			client := handshakeTestClient(t, ts.sock)

			info, err := client.CreateSession(SessionCreateParams{Kind: "ssh", Target: "host.example"})
			if err != nil {
				t.Fatalf("CreateSession: %v", err)
			}
			t.Cleanup(func() { _ = client.CloseSession(info.ID) })
			if info.State != session.StateConnecting || info.PID != 0 {
				t.Fatalf("initial info = %+v", *info)
			}
			stream := dialStream(t, ts.sock)
			stream.writeFrame(t, FrameAttach, []byte(info.ID))

			if tc.wantPrompt {
				pending := rpcWaitPending(t, client, info.ID, 5*time.Second)
				if err := client.DecideHostKey(pending.RequestID, tc.accept); err != nil {
					t.Fatalf("DecideHostKey: %v", err)
				}
			}

			failed := rpcWaitSessionState(t, client, info.ID, session.StateFailed, 5*time.Second)
			if !strings.Contains(failed.Error, tc.wantErrSub) {
				t.Fatalf("failed session error = %q, want substring %q", failed.Error, tc.wantErrSub)
			}
			if failed.PID != 0 {
				t.Fatalf("failed info = %+v, want PID 0", failed)
			}
			rpcWaitPendingEmpty(t, client, 2*time.Second)

			code, output, errText := readStreamUntilExit(t, stream, 5*time.Second)
			if code != -1 {
				t.Fatalf("failed stream exit code = %d, want -1", code)
			}
			if !strings.Contains(errText, tc.wantErrSub) {
				t.Fatalf("stream error frame = %q, want substring %q", errText, tc.wantErrSub)
			}
			if strings.Contains(output, "SESSION_OK") {
				t.Fatalf("failed session delivered actual ssh output: %q", output)
			}
			if _, err := os.Stat(started); !os.IsNotExist(err) {
				t.Fatalf("actual ssh session must not start; stat err=%v", err)
			}
		})
	}
}

func TestSSHSessionRPCIgnoresCredentialParams(t *testing.T) {
	// 即使客户端在参数里附带未定义的 password 字段，也不会进入 ssh 的 argv/env 或输出。
	script := `#!/bin/sh
` + rpcKnownProbeBranch + `
printf 'ARGS:'; for a in "$@"; do printf '[%s]' "$a"; done; printf '\n'
printf 'ENV_ASKPASS=%s\n' "${SSH_ASKPASS-unset}"
env | grep -q 'hunter2' && echo 'SECRET_IN_ENV=yes' || echo 'SECRET_IN_ENV=no'
exit 0
`
	ts, _, _ := startSSHSessionTestServer(t, script, "")
	client := handshakeTestClient(t, ts.sock)
	var info session.Info
	if err := client.Call(MethodSessionCreate, map[string]any{
		"kind":     "ssh",
		"target":   "host.example",
		"password": "hunter2",
	}, &info); err != nil {
		t.Fatalf("CreateSession with extra password field: %v", err)
	}
	defer func() { _ = client.CloseSession(info.ID) }()
	if info.State != session.StateConnecting {
		t.Fatalf("initial info = %+v", info)
	}

	stream := dialStream(t, ts.sock)
	stream.writeFrame(t, FrameAttach, []byte(info.ID))
	code, output, errText := readStreamUntilExit(t, stream, 5*time.Second)
	if code != 0 || errText != "" {
		t.Fatalf("exit=(%d, %q) output=%q", code, errText, output)
	}
	if strings.Contains(output, "hunter2") {
		t.Fatalf("credential leaked into ssh argv/env/output:\n%s", output)
	}
	for _, marker := range []string{"ARGS:[-tt]", "[-o][StrictHostKeyChecking=yes]", "ENV_ASKPASS=unset", "SECRET_IN_ENV=no"} {
		if !strings.Contains(output, marker) {
			t.Fatalf("output missing %q:\n%s", marker, output)
		}
	}
}

func TestSSHSessionRPCStartFailureSanitized(t *testing.T) {
	dir := t.TempDir()
	configPath := filepath.Join(dir, "config")
	if err := os.WriteFile(configPath, []byte("Host *\n  User fallback\n"), 0o600); err != nil {
		t.Fatalf("WriteFile(config): %v", err)
	}
	// 可执行位存在但内容是坏格式：execve 因 ENOEXEC 失败（参数数组直接 exec，无 shell 回退）。
	badSSH := filepath.Join(dir, "bad-ssh")
	if err := os.WriteFile(badSSH, []byte{0x00, 0x01, 0x02, 0x03}, 0o700); err != nil {
		t.Fatalf("WriteFile(bad ssh): %v", err)
	}
	resolver, err := ssh.NewResolver(badSSH, configPath)
	if err != nil {
		t.Fatalf("ssh.NewResolver: %v", err)
	}
	mgr := session.NewManagerWithSSH("/bin/sh", resolver)
	t.Cleanup(mgr.CloseAll)
	ts := startTestServerWith(t, func(srv *Server) {
		srv.sshResolver = resolver
		srv.sessions = mgr
	})
	client := handshakeTestClient(t, ts.sock)
	var info session.Info
	callErr := client.Call(MethodSessionCreate, map[string]any{
		"kind":     "ssh",
		"target":   "host.example",
		"password": "hunter2",
	}, &info)
	if callErr != nil {
		t.Fatalf("CreateSession should register connecting session, got %v", callErr)
	}
	if info.State != session.StateConnecting || info.PID != 0 {
		t.Fatalf("initial info = %+v", info)
	}
	failed := rpcWaitSessionState(t, client, info.ID, session.StateFailed, 5*time.Second)
	if !strings.Contains(failed.Error, "host key probe") {
		t.Fatalf("failure error = %q, want probe start failure", failed.Error)
	}
	if strings.Contains(failed.Error, "hunter2") {
		t.Fatalf("failure error echoed credential: %q", failed.Error)
	}
	if mgr.Count() != 1 {
		t.Fatalf("async SSH session count = %d, want 1", mgr.Count())
	}
}
