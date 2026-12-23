package rpc

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"dockmoor/core/internal/forward"
	"dockmoor/core/internal/session"
	"dockmoor/core/internal/sftp"
	"dockmoor/core/internal/ssh"
)

func TestSSHHostKeyCheckRPCPreflightAndEnforcement(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("host key preflight RPC test uses a POSIX fake ssh script")
	}
	dir := t.TempDir()
	configPath := filepath.Join(dir, "config")
	if err := os.WriteFile(configPath, []byte("Host *\n  User fallback\n"), 0o600); err != nil {
		t.Fatalf("write config: %v", err)
	}
	sshPath := filepath.Join(dir, "fake-ssh")
	script := `#!/bin/sh
is_probe=0
for a in "$@"; do
  if [ "$a" = "PreferredAuthentications=none" ]; then is_probe=1; fi
done
if [ "$is_probe" = "1" ]; then
  printf "The authenticity of host 'host.example' can't be established.\r\n"
  printf 'ED25519 key fingerprint is: SHA256:yiTQcuMGDvPf9q8eXzU1PE8akALkGlIrisumlTq/Uag\r\n'
  printf 'Are you sure you want to continue connecting (yes/no/[fingerprint])? '
  IFS= read -r answer
  if [ "$answer" = "yes" ]; then
    printf 'Permission denied (publickey).\r\n' >&2
  else
    printf 'Host key verification failed.\r\n' >&2
  fi
  exit 255
fi
case "$*" in
  *" sftp")
    printf 'Permission denied (publickey).\r\n' >&2
    exit 255
    ;;
esac
trap 'exit 0' TERM
while true; do sleep 1; done
`
	if err := os.WriteFile(sshPath, []byte(script), 0o700); err != nil {
		t.Fatalf("write fake ssh: %v", err)
	}
	resolver, err := ssh.NewResolver(sshPath, configPath)
	if err != nil {
		t.Fatalf("NewResolver: %v", err)
	}
	sessions := session.NewManagerWithSSH("/bin/sh", resolver)
	t.Cleanup(sessions.CloseAll)
	forwards := forward.NewManager(resolver, nil)
	t.Cleanup(forwards.Close)
	sftpManager := sftp.NewManager(resolver, nil)
	t.Cleanup(sftpManager.Close)
	ts := startTestServerWith(t, func(srv *Server) {
		srv.sshResolver = resolver
		srv.sessions = sessions
		srv.forwards = forwards
		srv.sftp = sftpManager
	})
	client := handshakeTestClient(t, ts.sock)

	// 参数与错误码。
	requireRPCError(t, client.Call(MethodSSHHostKeyCheck, SSHHostKeyCheckParams{
		Target: "host.example", ConfigPath: configPath, Operation: "bad",
	}, nil), CodeInvalidParams)
	requireRPCError(t, client.Call(MethodSSHHostKeyCheck, SSHHostKeyCheckParams{
		Target: "", ConfigPath: configPath, Operation: "sftp",
	}, nil), CodeInvalidParams)
	requireRPCError(t, client.Call(MethodSSHHostKeyCheck, SSHHostKeyCheckParams{
		Target: "host.example", ConfigPath: filepath.Join(dir, "missing.conf"), Operation: "sftp",
	}, nil), CodeSSHConfigNotFound)
	requireRPCError(t, client.Call(MethodSSHHostKeyCheckStatus, map[string]any{"jobId": 42}, nil), CodeInvalidParams)
	requireRPCError(t, client.Call(MethodSSHHostKeyCheckStatus, SSHHostKeyCheckStatusParams{}, nil), CodeInvalidParams)
	requireRPCError(t, client.Call(MethodSSHHostKeyCheckStatus, SSHHostKeyCheckStatusParams{JobID: "hkj-404"}, nil), CodeHostKeyCheckNotFound)

	// 未预检直接调用 sftp.open / forward.create：遇到首次连接提示立即返回专用错误码，不阻塞控制连接。
	requireRPCError(t, client.Call(MethodSFTPOpen, SFTPOpenParams{
		Target: "host.example", ConfigPath: configPath,
	}, nil), CodeHostKeyConfirmationRequired)
	requireRPCError(t, client.Call(MethodForwardCreate, ForwardCreateParams{
		Kind: "local", Target: "host.example", ConfigPath: configPath,
		ListenHost: "127.0.0.1", ListenPort: 18081, DestHost: "dest.internal", DestPort: 80,
	}, nil), CodeHostKeyConfirmationRequired)

	// 拒绝预检：作业状态变为 rejected，且不会写入信任缓存。
	var rejected SSHHostKeyCheckResult
	if err := client.Call(MethodSSHHostKeyCheck, SSHHostKeyCheckParams{
		Target: "host.example", ConfigPath: configPath, Operation: "forward",
	}, &rejected); err != nil {
		t.Fatalf("ssh.hostKeyCheck(reject): %v", err)
	}
	if rejected.JobID == "" || rejected.State != session.HostKeyStateChecking {
		t.Fatalf("reject job initial = %+v", rejected)
	}
	pending := waitRPCPendingHostKey(t, client, rejected.JobID, 5*time.Second)
	if pending.SessionID != "" || pending.Operation != "forward" || pending.JobID != rejected.JobID ||
		pending.Fingerprint == "" || pending.Host == "" || pending.Prompt == "" {
		t.Fatalf("pending = %+v", pending)
	}
	var ok OKResult
	if err := client.Call(MethodSessionHostKeyDecision, SessionHostKeyDecisionParams{
		RequestID: pending.RequestID, Accept: boolPtr(false),
	}, &ok); err != nil || !ok.OK {
		t.Fatalf("session.hostKeyDecision(false) = (%+v, %v)", ok, err)
	}
	status := waitRPCJobState(t, client, rejected.JobID, session.HostKeyStateRejected, 5*time.Second)
	if !strings.Contains(status.Error, "host key was not accepted") {
		t.Fatalf("rejected status error = %q", status.Error)
	}
	requireRPCError(t, client.Call(MethodForwardCreate, ForwardCreateParams{
		Kind: "local", Target: "host.example", ConfigPath: configPath,
		ListenHost: "127.0.0.1", ListenPort: 18081, DestHost: "dest.internal", DestPort: 80,
	}, nil), CodeHostKeyConfirmationRequired)

	// 接受预检：作业变为 verified，随后 forward.create 命中缓存成功。
	var approved SSHHostKeyCheckResult
	if err := client.Call(MethodSSHHostKeyCheck, SSHHostKeyCheckParams{
		Target: "host.example", ConfigPath: configPath, Operation: "forward",
	}, &approved); err != nil {
		t.Fatalf("ssh.hostKeyCheck(approve): %v", err)
	}
	pending = waitRPCPendingHostKey(t, client, approved.JobID, 5*time.Second)
	if err := client.Call(MethodSessionHostKeyDecision, SessionHostKeyDecisionParams{
		RequestID: pending.RequestID, Accept: boolPtr(true),
	}, &ok); err != nil || !ok.OK {
		t.Fatalf("session.hostKeyDecision(true) = (%+v, %v)", ok, err)
	}
	status = waitRPCJobState(t, client, approved.JobID, session.HostKeyStateVerified, 5*time.Second)
	if status.Error != "" {
		t.Fatalf("verified status error = %q", status.Error)
	}

	var created forward.Info
	if err := client.Call(MethodForwardCreate, ForwardCreateParams{
		Kind: "local", Target: "host.example", ConfigPath: configPath,
		ListenHost: "127.0.0.1", ListenPort: 18082, DestHost: "dest.internal", DestPort: 80,
	}, &created); err != nil {
		t.Fatalf("forward.create after approval: %v", err)
	}
	if created.ID == "" || created.State != forward.StateActive || created.Mode != forward.ModeProcess {
		t.Fatalf("created forward = %+v", created)
	}
	if err := client.Call(MethodForwardCancel, ForwardCancelParams{ID: created.ID}, &ok); err != nil || !ok.OK {
		t.Fatalf("forward.cancel = (%+v, %v)", ok, err)
	}

	// 预检缓存同样允许后续 SFTP 打开（fake ssh 无真实 sftp 子进程，但应越过主机密钥预检阶段）。
	// 用不存在的 ssh 子命令验证：错误应为 SFTP 失败而不是 host key confirmation required。
	err = client.Call(MethodSFTPOpen, SFTPOpenParams{Target: "host.example", ConfigPath: configPath}, nil)
	if err == nil {
		t.Fatal("sftp.open unexpectedly succeeded with loop-only fake ssh")
	}
	if rpcErr, isRPC := err.(*RPCError); !isRPC || rpcErr.Code == CodeHostKeyConfirmationRequired {
		t.Fatalf("sftp.open after approval error = %v, must not be host key confirmation required", err)
	}
}

func waitRPCPendingHostKey(t *testing.T, client *Client, jobID string, timeout time.Duration) session.PendingHostKey {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for {
		var result SessionHostKeyPendingResult
		if err := client.Call(MethodSessionHostKeyPending, nil, &result); err != nil {
			t.Fatalf("session.hostKeyPending: %v", err)
		}
		for _, item := range result.Requests {
			if item.JobID == jobID {
				return item
			}
		}
		if time.Now().After(deadline) {
			t.Fatalf("timeout waiting for pending host key job %q; requests=%+v", jobID, result.Requests)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func waitRPCJobState(t *testing.T, client *Client, jobID, want string, timeout time.Duration) SSHHostKeyCheckResult {
	t.Helper()
	deadline := time.Now().Add(timeout)
	var last SSHHostKeyCheckResult
	for {
		if err := client.Call(MethodSSHHostKeyCheckStatus, SSHHostKeyCheckStatusParams{JobID: jobID}, &last); err != nil {
			t.Fatalf("ssh.hostKeyCheckStatus(%s): %v", jobID, err)
		}
		if last.State == want {
			return last
		}
		if last.State != session.HostKeyStateChecking {
			t.Fatalf("job %s state = %q (%s), want %q", jobID, last.State, last.Error, want)
		}
		if time.Now().After(deadline) {
			t.Fatalf("timeout waiting for job %s state %q; last=%+v", jobID, want, last)
		}
		time.Sleep(20 * time.Millisecond)
	}
}
