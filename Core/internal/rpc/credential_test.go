package rpc

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"dockmoor/core/internal/credentials"
	"dockmoor/core/internal/forward"
	"dockmoor/core/internal/security"
	"dockmoor/core/internal/session"
	sftppkg "dockmoor/core/internal/sftp"
	"dockmoor/core/internal/ssh"
	"dockmoor/core/internal/storage"
)

type fakeSecretStore struct {
	mu          sync.Mutex
	secrets     map[string]string
	setErr      error
	getErr      error
	hasErr      error
	deleteErr   error
	setCalls    int
	getCalls    int
	hasCalls    int
	deleteCalls int
	lastGet     string
}

func newFakeSecretStore() *fakeSecretStore {
	return &fakeSecretStore{secrets: make(map[string]string)}
}

func (f *fakeSecretStore) Set(_ context.Context, account, secret string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.setCalls++
	if f.setErr != nil {
		return f.setErr
	}
	f.secrets[account] = secret
	return nil
}

func (f *fakeSecretStore) Get(_ context.Context, account string) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.getCalls++
	f.lastGet = account
	if f.getErr != nil {
		return "", f.getErr
	}
	secret, ok := f.secrets[account]
	if !ok {
		return "", credentials.ErrNotFound
	}
	return secret, nil
}

func (f *fakeSecretStore) Has(_ context.Context, account string) (bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.hasCalls++
	if f.hasErr != nil {
		return false, f.hasErr
	}
	_, ok := f.secrets[account]
	return ok, nil
}

func (f *fakeSecretStore) Delete(_ context.Context, account string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.deleteCalls++
	if f.deleteErr != nil {
		return f.deleteErr
	}
	delete(f.secrets, account)
	return nil
}

func (f *fakeSecretStore) peek(account string) (string, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	secret, ok := f.secrets[account]
	return secret, ok
}

func TestCredentialRPCFlowNoPersistenceAndRedaction(t *testing.T) {
	dataDir := t.TempDir()
	dbPath := filepath.Join(dataDir, "hosts.db")
	store, err := storage.Open(dbPath)
	if err != nil {
		t.Fatalf("storage.Open: %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })
	fake := newFakeSecretStore()
	var logBuf bytes.Buffer
	ts := startTestServerWith(t, func(srv *Server) {
		srv.hosts = store
		srv.credentials = fake
		srv.logger = log.New(security.NewWriter(&logBuf), "", 0)
	})
	client := connectHostClient(t, ts)

	var host storage.Host
	if err := client.Call(MethodHostCreate, HostCreateParams{Name: "Web", Hostname: "web.example.com", Username: "deploy"}, &host); err != nil {
		t.Fatalf("host.create: %v", err)
	}
	account := credentials.HostAccountFor(host.ID, credentials.PurposeSSH)
	secret1 := "hunter2-凭据-初始"
	secret2 := "hunter2-replaced"

	var status CredentialStatusResult
	if err := client.Call(MethodCredentialStatus, CredentialStatusParams{HostID: host.ID}, &status); err != nil {
		t.Fatalf("credential.status before set: %v", err)
	}
	if status.Configured {
		t.Fatalf("status before set = %+v, want false", status)
	}

	var raw json.RawMessage
	if err := client.Call(MethodCredentialSet, CredentialSetParams{HostID: host.ID, Password: secret1}, &raw); err != nil {
		t.Fatalf("credential.set: %v", err)
	}
	if strings.Contains(string(raw), secret1) || strings.Contains(string(raw), "password") {
		t.Fatalf("credential.set response leaked secret: %s", raw)
	}
	var setResult CredentialStatusResult
	if err := json.Unmarshal(raw, &setResult); err != nil || !setResult.Configured {
		t.Fatalf("credential.set result = (%s, %v)", raw, err)
	}
	if got, ok := fake.peek(account); !ok || got != secret1 {
		t.Fatalf("fake store = (%q, %v), want secret1", got, ok)
	}
	if err := client.Call(MethodCredentialStatus, CredentialStatusParams{HostID: host.ID}, &status); err != nil || !status.Configured {
		t.Fatalf("credential.status after set = (%+v, %v)", status, err)
	}

	// 不存在 credential.get 方法：密码不回传 UI。
	requireRPCError(t, client.Call("credential.get", map[string]any{"hostId": host.ID}, &raw), CodeMethodNotFound)

	// 覆盖更新密码。
	if err := client.Call(MethodCredentialSet, CredentialSetParams{HostID: host.ID, Password: secret2}, &status); err != nil {
		t.Fatalf("credential.set overwrite: %v", err)
	}
	if got, _ := fake.peek(account); got != secret2 {
		t.Fatalf("fake store after overwrite = %q, want secret2", got)
	}

	// 参数与存储错误映射。
	requireRPCError(t, client.Call(MethodCredentialSet, CredentialSetParams{HostID: 0, Password: "x"}, nil), CodeInvalidParams)
	requireRPCError(t, client.Call(MethodCredentialSet, CredentialSetParams{HostID: -1, Password: "x"}, nil), CodeInvalidParams)
	requireRPCError(t, client.Call(MethodCredentialStatus, CredentialStatusParams{HostID: 0}, nil), CodeInvalidParams)
	requireRPCError(t, client.Call(MethodCredentialDelete, CredentialDeleteParams{HostID: 0}, nil), CodeInvalidParams)
	requireRPCError(t, client.Call(MethodCredentialSet, CredentialSetParams{HostID: 9999, Password: "x"}, nil), CodeHostNotFound)
	requireRPCError(t, client.Call(MethodCredentialStatus, CredentialStatusParams{HostID: 9999}, nil), CodeHostNotFound)
	requireRPCError(t, client.Call(MethodCredentialDelete, CredentialDeleteParams{HostID: 9999}, nil), CodeHostNotFound)
	for _, bad := range []string{"", "line1\nline2", "cr\rlf", "nul\x00byte", strings.Repeat("x", credentials.MaxSecretBytes+1)} {
		requireRPCError(t, client.Call(MethodCredentialSet, CredentialSetParams{HostID: host.ID, Password: bad}, nil), CodeInvalidParams)
	}
	if strings.Contains(logBuf.String(), secret2) {
		t.Fatalf("log leaked secret after validation errors: %s", logBuf.String())
	}

	fake.mu.Lock()
	fake.setErr = credentials.ErrUnavailable
	fake.mu.Unlock()
	requireRPCError(t, client.Call(MethodCredentialSet, CredentialSetParams{HostID: host.ID, Password: "another-secret"}, nil), CodeCredentialFailed)
	fake.mu.Lock()
	fake.setErr = nil
	fake.hasErr = credentials.ErrUnavailable
	fake.mu.Unlock()
	requireRPCError(t, client.Call(MethodCredentialStatus, CredentialStatusParams{HostID: host.ID}, nil), CodeCredentialFailed)
	fake.mu.Lock()
	fake.hasErr = nil
	fake.deleteErr = credentials.ErrUnavailable
	fake.mu.Unlock()
	requireRPCError(t, client.Call(MethodCredentialDelete, CredentialDeleteParams{HostID: host.ID}, nil), CodeCredentialFailed)
	fake.mu.Lock()
	fake.deleteErr = nil
	fake.mu.Unlock()

	// 删除凭据幂等，随后 status 为 false。
	if err := client.Call(MethodCredentialDelete, CredentialDeleteParams{HostID: host.ID}, &status); err != nil || status.Configured {
		t.Fatalf("credential.delete = (%+v, %v)", status, err)
	}
	if _, ok := fake.peek(account); ok {
		t.Fatal("credential still present after delete")
	}
	if err := client.Call(MethodCredentialDelete, CredentialDeleteParams{HostID: host.ID}, &status); err != nil || status.Configured {
		t.Fatalf("credential.delete again = (%+v, %v)", status, err)
	}

	// 删除主机时一并清理 Keychain 凭据。
	var second storage.Host
	if err := client.Call(MethodHostCreate, HostCreateParams{Name: "Second", Hostname: "second.example.com"}, &second); err != nil {
		t.Fatalf("host.create second: %v", err)
	}
	if err := client.Call(MethodCredentialSet, CredentialSetParams{HostID: second.ID, Password: "third-secret"}, &status); err != nil {
		t.Fatalf("credential.set second: %v", err)
	}
	secondAccounts := []string{
		credentials.HostAccountFor(second.ID, credentials.PurposeSSH),
		credentials.HostAccountFor(second.ID, credentials.PurposeRDP),
		credentials.HostAccountFor(second.ID, credentials.PurposeVNC),
		credentials.HostAccount(second.ID),
	}
	fake.mu.Lock()
	fake.secrets[secondAccounts[1]] = "second-rdp"
	fake.secrets[secondAccounts[2]] = "second-vnc"
	fake.secrets[secondAccounts[3]] = "second-legacy"
	fake.mu.Unlock()
	for _, account := range secondAccounts {
		if _, ok := fake.peek(account); !ok {
			t.Fatalf("second credential %q missing before host.delete", account)
		}
	}
	if err := client.Call(MethodHostDelete, HostDeleteParams{ID: second.ID}, nil); err != nil {
		t.Fatalf("host.delete second: %v", err)
	}
	for _, account := range secondAccounts {
		if _, ok := fake.peek(account); ok {
			t.Fatalf("host.delete did not remove credential %q", account)
		}
	}
	if err := client.Call(MethodCredentialStatus, CredentialStatusParams{HostID: second.ID}, nil); err == nil {
		t.Fatal("credential.status for deleted host should fail")
	}
	if strings.Contains(logBuf.String(), "third-secret") {
		t.Fatalf("log contains secret after host.delete: %s", logBuf.String())
	}

	// 密码不得出现在 hosts.db、任何数据文件或日志中。
	if err := store.Close(); err != nil {
		t.Fatalf("store.Close: %v", err)
	}
	err = filepath.WalkDir(dataDir, func(path string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil || d.IsDir() {
			return walkErr
		}
		data, readErr := os.ReadFile(path)
		if readErr != nil {
			return readErr
		}
		for _, secret := range []string{secret1, secret2, "third-secret"} {
			if bytes.Contains(data, []byte(secret)) {
				t.Errorf("file %s contains saved secret", path)
			}
		}
		if strings.HasSuffix(path, ".json") {
			t.Errorf("unexpected JSON persistence file: %s", path)
		}
		return nil
	})
	if err != nil {
		t.Fatalf("walk data dir: %v", err)
	}
	if strings.Contains(logBuf.String(), secret1) || strings.Contains(logBuf.String(), secret2) || strings.Contains(logBuf.String(), "third-secret") {
		t.Fatalf("log contains secret: %s", logBuf.String())
	}
}

func TestCredentialRPCUnavailableStore(t *testing.T) {
	ts := startTestServer(t)
	client := connectHostClient(t, ts)
	requireRPCError(t, client.Call(MethodCredentialStatus, CredentialStatusParams{HostID: 1}, nil), CodeCredentialFailed)
	requireRPCError(t, client.Call(MethodCredentialSet, CredentialSetParams{HostID: 1, Password: "x"}, nil), CodeCredentialFailed)
	requireRPCError(t, client.Call(MethodCredentialDelete, CredentialDeleteParams{HostID: 1}, nil), CodeCredentialFailed)
}

func TestSSHSessionRPCUsesSavedCredentialByHostID(t *testing.T) {
	dir := t.TempDir()
	configPath := filepath.Join(dir, "config")
	if err := os.WriteFile(configPath, []byte("Host *\n  User fallback\n"), 0o600); err != nil {
		t.Fatalf("WriteFile(config): %v", err)
	}
	askpassPath := filepath.Join(dir, "fake-askpass")
	askpassScript := "#!/bin/sh\nIFS= read -r line <&3 || exit 1\nprintf '%s\\n' \"$line\"\n"
	if err := os.WriteFile(askpassPath, []byte(askpassScript), 0o700); err != nil {
		t.Fatalf("WriteFile(askpass): %v", err)
	}
	sshScript := `#!/bin/sh
` + rpcKnownProbeBranch + `
printf 'ARGS:'; for a in "$@"; do printf '[%s]' "$a"; done; printf '\n'
printf 'ENV_ASKPASS=%s\n' "${SSH_ASKPASS-unset}"
env | grep -q 'saved-secret' && echo 'SECRET_IN_ENV=yes' || echo 'SECRET_IN_ENV=no'
if [ -n "$SSH_ASKPASS" ] && [ -x "$SSH_ASKPASS" ]; then
  got=$("$SSH_ASKPASS")
  printf 'ASKPASS=%s\n' "$got"
else
  printf 'ASKPASS=unset\n'
fi
exit 0
`
	sshPath := filepath.Join(dir, "fake-ssh")
	if err := os.WriteFile(sshPath, []byte(sshScript), 0o700); err != nil {
		t.Fatalf("WriteFile(ssh): %v", err)
	}
	resolver, err := ssh.NewResolverWithAskpass(sshPath, configPath, askpassPath)
	if err != nil {
		t.Fatalf("ssh.NewResolverWithAskpass: %v", err)
	}
	mgr := session.NewManagerWithSSH("/bin/sh", resolver)
	t.Cleanup(mgr.CloseAll)
	fake := newFakeSecretStore()
	fake.secrets[credentials.HostAccountFor(7, credentials.PurposeSSH)] = "saved-secret"
	ts := startTestServerWith(t, func(srv *Server) {
		srv.sshResolver = resolver
		srv.sessions = mgr
		srv.credentials = fake
	})
	client := handshakeTestClient(t, ts.sock)

	// RPC 只传 hostId，密码由内核从凭据存储读取并通过 askpass fd 注入。
	var info session.Info
	if err := client.Call(MethodSessionCreate, map[string]any{
		"kind":   "ssh",
		"target": "host.example",
		"hostId": 7,
	}, &info); err != nil {
		t.Fatalf("session.create with hostId: %v", err)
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
	for _, want := range []string{"ASKPASS=saved-secret", "SECRET_IN_ENV=no", "ENV_ASKPASS=" + askpassPath} {
		if !strings.Contains(output, want) {
			t.Fatalf("output missing %q:\n%s", want, output)
		}
	}
	if strings.Contains(output, "ARGS:[-tt][") && strings.Contains(output, "saved-secret") && !strings.Contains(output, "ASKPASS=saved-secret") {
		t.Fatalf("unexpected output:\n%s", output)
	}
	if strings.Contains(output, "[saved-secret]") {
		t.Fatalf("secret leaked into ssh argv:\n%s", output)
	}
	fake.mu.Lock()
	lastGet := fake.lastGet
	getCalls := fake.getCalls
	fake.mu.Unlock()
	if getCalls != 1 || lastGet != credentials.HostAccountFor(7, credentials.PurposeSSH) {
		t.Fatalf("credential Get calls=%d account=%q", getCalls, lastGet)
	}

	// 读取凭据失败时拒绝启动 SSH，错误不含密码。
	fake.mu.Lock()
	fake.getErr = credentials.ErrUnavailable
	fake.mu.Unlock()
	var failed session.Info
	err = client.Call(MethodSessionCreate, SessionCreateParams{Kind: "ssh", Target: "host.example", HostID: 7}, &failed)
	requireRPCError(t, err, CodeCredentialFailed)
	if strings.Contains(err.Error(), "saved-secret") {
		t.Fatalf("credential failure error leaked secret: %v", err)
	}
	if mgr.Count() != 1 {
		t.Fatalf("session count after failed credential read = %d, want 1", mgr.Count())
	}

	// 负 hostId 是参数错误。
	fake.mu.Lock()
	fake.getErr = nil
	fake.mu.Unlock()
	requireRPCError(t, client.Call(MethodSessionCreate, SessionCreateParams{Kind: "ssh", Target: "host.example", HostID: -1}, &failed), CodeInvalidParams)

	// 未保存密码时回落为不使用 askpass（由 ssh 在 PTY 中交互提示）。
	if err := client.Call(MethodSessionCreate, SessionCreateParams{Kind: "ssh", Target: "host.example", HostID: 99}, &info); err != nil {
		t.Fatalf("session.create without stored credential: %v", err)
	}
	defer func() { _ = client.CloseSession(info.ID) }()
	stream2 := dialStream(t, ts.sock)
	stream2.writeFrame(t, FrameAttach, []byte(info.ID))
	code2, output2, errText2 := readStreamUntilExit(t, stream2, 5*time.Second)
	if code2 != 0 || errText2 != "" {
		t.Fatalf("exit=(%d, %q) output=%q", code2, errText2, output2)
	}
	if !strings.Contains(output2, "ASKPASS=unset") || !strings.Contains(output2, "ENV_ASKPASS=unset") {
		t.Fatalf("missing credential should not configure askpass:\n%s", output2)
	}
}

func TestHostDeleteCredentialCleanupLogsWithoutSecret(t *testing.T) {
	store, err := storage.Open(filepath.Join(t.TempDir(), "hosts.db"))
	if err != nil {
		t.Fatalf("storage.Open: %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })
	host, err := store.CreateHost(storage.HostInput{Name: "H", Hostname: "h.example.com"})
	if err != nil {
		t.Fatalf("CreateHost: %v", err)
	}
	fake := newFakeSecretStore()
	fake.secrets[credentials.HostAccount(host.ID)] = "cleanup-secret"
	fake.deleteErr = errors.New("keychain temporarily unavailable")
	var logBuf bytes.Buffer
	ts := startTestServerWith(t, func(srv *Server) {
		srv.hosts = store
		srv.credentials = fake
		srv.logger = log.New(security.NewWriter(&logBuf), "", 0)
	})
	client := connectHostClient(t, ts)
	if err := client.Call(MethodHostDelete, HostDeleteParams{ID: host.ID}, nil); err != nil {
		t.Fatalf("host.delete: %v", err)
	}
	if !strings.Contains(logBuf.String(), "keychain temporarily unavailable") {
		t.Fatalf("expected cleanup warning in log: %s", logBuf.String())
	}
	if strings.Contains(logBuf.String(), "cleanup-secret") {
		t.Fatalf("log leaked secret: %s", logBuf.String())
	}
}

func TestSFTPAndForwardRPCUseSavedCredentialAskpass(t *testing.T) {
	dir := t.TempDir()
	argsLog := filepath.Join(dir, "args.log")
	envLog := filepath.Join(dir, "env.log")
	secretLog := filepath.Join(dir, "secret.log")
	askpass := filepath.Join(dir, "askpass")
	if err := os.WriteFile(askpass, []byte("#!/bin/sh\nexit 0\n"), 0o700); err != nil {
		t.Fatalf("write askpass: %v", err)
	}
	sshPath := filepath.Join(dir, "fake-ssh")
	script := fmt.Sprintf(`#!/bin/sh
`+rpcKnownProbeBranch+`
printf '%%s\n' "$*" >> '%s'
env > '%s'
if [ -n "$SSH_ASKPASS" ]; then
  cat <&3 > '%s'
fi
case "$*" in
  *" sftp")
    echo "Permission denied (publickey,password)." >&2
    exit 255
    ;;
esac
trap 'exit 0' TERM
while true; do sleep 1; done
`, argsLog, envLog, secretLog)
	if err := os.WriteFile(sshPath, []byte(script), 0o700); err != nil {
		t.Fatalf("write fake ssh: %v", err)
	}
	resolver, err := ssh.NewResolverWithAskpass(sshPath, filepath.Join(dir, "no-config"), askpass)
	if err != nil {
		t.Fatalf("NewResolverWithAskpass: %v", err)
	}
	forwardMgr := forward.NewManager(resolver, nil)
	t.Cleanup(forwardMgr.Close)
	sftpMgr := sftppkg.NewManager(resolver, nil)
	t.Cleanup(sftpMgr.Close)
	fake := newFakeSecretStore()
	fake.secrets[credentials.HostAccount(7)] = "rpc-saved-secret"
	ts := startTestServerWith(t, func(srv *Server) {
		srv.forwards = forwardMgr
		srv.sftp = sftpMgr
		srv.credentials = fake
	})
	client := handshakeTestClient(t, ts.sock)

	var fwd forward.Info
	if err := client.Call(MethodForwardCreate, map[string]any{
		"kind":       "local",
		"target":     "host.example",
		"listenHost": "127.0.0.1",
		"listenPort": 18080,
		"destHost":   "dest.internal",
		"destPort":   80,
		"hostId":     7,
	}, &fwd); err != nil {
		t.Fatalf("forward.create with hostId: %v", err)
	}
	if fwd.Mode != forward.ModeProcess || fwd.State != forward.StateActive {
		t.Fatalf("forward info = %+v, want active process", fwd)
	}
	waitForTestCondition(t, 5*time.Second, "forward askpass secret", func() bool {
		data, err := os.ReadFile(secretLog)
		return err == nil && strings.TrimSpace(string(data)) == "rpc-saved-secret"
	})
	argsData, _ := os.ReadFile(argsLog)
	argsText := string(argsData)
	if !strings.Contains(argsText, "-o BatchMode=no") || strings.Contains(argsText, "BatchMode=yes") || strings.Contains(argsText, "rpc-saved-secret") {
		t.Fatalf("forward args invalid: %q", argsText)
	}
	envData, _ := os.ReadFile(envLog)
	envText := string(envData)
	if !strings.Contains(envText, "SSH_ASKPASS=") || strings.Contains(envText, "rpc-saved-secret") {
		t.Fatalf("forward env invalid:\n%s", envText)
	}
	var raw json.RawMessage
	if err := client.Call(MethodForwardCancel, ForwardCancelParams{ID: fwd.ID}, &raw); err != nil {
		t.Fatalf("forward.cancel: %v", err)
	}

	var sftpOut json.RawMessage
	err = client.Call(MethodSFTPOpen, map[string]any{"target": "host.example", "hostId": 7}, &sftpOut)
	if err == nil {
		t.Fatal("sftp.open unexpectedly succeeded against failing fake ssh")
	}
	if strings.Contains(err.Error(), "rpc-saved-secret") {
		t.Fatalf("sftp.open error leaked secret: %v", err)
	}
	waitForTestCondition(t, 5*time.Second, "sftp askpass secret", func() bool {
		data, err := os.ReadFile(secretLog)
		return err == nil && strings.TrimSpace(string(data)) == "rpc-saved-secret"
	})
	argsData, _ = os.ReadFile(argsLog)
	argsText = string(argsData)
	if !strings.Contains(argsText, "-s -- host.example sftp") || !strings.Contains(argsText, "-o BatchMode=no") {
		t.Fatalf("sftp args invalid: %q", argsText)
	}
	if strings.Contains(argsText, "rpc-saved-secret") {
		t.Fatalf("sftp args leaked secret: %q", argsText)
	}

	// 凭据读取失败与负 hostId 的参数校验。
	fake.mu.Lock()
	fake.getErr = credentials.ErrUnavailable
	fake.mu.Unlock()
	requireRPCError(t, client.Call(MethodSFTPOpen, map[string]any{"target": "host.example", "hostId": 7}, &sftpOut), CodeCredentialFailed)
	var rawFwd json.RawMessage
	requireRPCError(t, client.Call(MethodForwardCreate, map[string]any{
		"kind": "dynamic", "target": "host.example", "listenPort": 18081, "hostId": 7,
	}, &rawFwd), CodeCredentialFailed)
	fake.mu.Lock()
	fake.getErr = nil
	fake.mu.Unlock()
	requireRPCError(t, client.Call(MethodSFTPOpen, map[string]any{"target": "host.example", "hostId": -1}, &sftpOut), CodeInvalidParams)
	requireRPCError(t, client.Call(MethodForwardCreate, map[string]any{
		"kind": "dynamic", "target": "host.example", "listenPort": 18081, "hostId": -1,
	}, &rawFwd), CodeInvalidParams)
}

func waitForTestCondition(t *testing.T, timeout time.Duration, description string, cond func() bool) {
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

func TestCredentialRPCPurposeIsolationAndLegacyFallback(t *testing.T) {
	store, err := storage.Open(filepath.Join(t.TempDir(), "hosts.db"))
	if err != nil {
		t.Fatalf("storage.Open: %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })
	host, err := store.CreateHost(storage.HostInput{Name: "Purposes", Hostname: "p.example.com"})
	if err != nil {
		t.Fatalf("CreateHost: %v", err)
	}
	fake := newFakeSecretStore()
	ts := startTestServerWith(t, func(srv *Server) {
		srv.hosts = store
		srv.credentials = fake
	})
	client := connectHostClient(t, ts)

	for purpose, secret := range map[string]string{
		"ssh": "ssh-secret", "rdp": "rdp-secret", "vnc": "vnc-secret",
	} {
		var status CredentialStatusResult
		if err := client.Call(MethodCredentialSet, CredentialSetParams{
			HostID: host.ID, Purpose: purpose, Password: secret,
		}, &status); err != nil {
			t.Fatalf("credential.set %s: %v", purpose, err)
		}
		if !status.Configured || status.Purpose != purpose || status.Legacy {
			t.Fatalf("credential.set %s result = %+v", purpose, status)
		}
	}
	for _, tc := range []struct {
		purpose string
		account string
		secret  string
	}{
		{"ssh", credentials.HostAccountFor(host.ID, credentials.PurposeSSH), "ssh-secret"},
		{"rdp", credentials.HostAccountFor(host.ID, credentials.PurposeRDP), "rdp-secret"},
		{"vnc", credentials.HostAccountFor(host.ID, credentials.PurposeVNC), "vnc-secret"},
	} {
		if got, ok := fake.peek(tc.account); !ok || got != tc.secret {
			t.Fatalf("account %q = (%q, %v), want %q", tc.account, got, ok, tc.secret)
		}
		var status CredentialStatusResult
		if err := client.Call(MethodCredentialStatus, CredentialStatusParams{HostID: host.ID, Purpose: tc.purpose}, &status); err != nil {
			t.Fatalf("credential.status %s: %v", tc.purpose, err)
		}
		if !status.Configured || status.Purpose != tc.purpose || status.Legacy {
			t.Fatalf("credential.status %s = %+v", tc.purpose, status)
		}
	}

	// 删除 VNC 只影响 vnc 用途，其他用途保持。
	var status CredentialStatusResult
	if err := client.Call(MethodCredentialDelete, CredentialDeleteParams{HostID: host.ID, Purpose: "vnc"}, &status); err != nil {
		t.Fatalf("credential.delete vnc: %v", err)
	}
	if status.Configured || status.Purpose != "vnc" {
		t.Fatalf("delete vnc result = %+v", status)
	}
	if _, ok := fake.peek(credentials.HostAccountFor(host.ID, credentials.PurposeSSH)); !ok {
		t.Fatal("deleting vnc removed ssh credential")
	}
	if _, ok := fake.peek(credentials.HostAccountFor(host.ID, credentials.PurposeRDP)); !ok {
		t.Fatal("deleting vnc removed rdp credential")
	}
	if err := client.Call(MethodCredentialStatus, CredentialStatusParams{HostID: host.ID, Purpose: "vnc"}, &status); err != nil || status.Configured || status.Legacy {
		t.Fatalf("status vnc after delete = (%+v, %v)", status, err)
	}

	// 旧版通用账户 host:<id> 仅在该用途无独立密码时回退。
	fake.mu.Lock()
	fake.secrets[credentials.HostAccount(host.ID)] = "legacy-secret"
	fake.mu.Unlock()
	if err := client.Call(MethodCredentialStatus, CredentialStatusParams{HostID: host.ID, Purpose: "vnc"}, &status); err != nil {
		t.Fatalf("status vnc legacy: %v", err)
	}
	if !status.Configured || !status.Legacy {
		t.Fatalf("status vnc legacy fallback = %+v", status)
	}
	if err := client.Call(MethodCredentialStatus, CredentialStatusParams{HostID: host.ID, Purpose: "ssh"}, &status); err != nil {
		t.Fatalf("status ssh: %v", err)
	}
	if !status.Configured || status.Legacy {
		t.Fatalf("status ssh should use specific credential, got %+v", status)
	}
	// 删除已有独立密码的用途不应动旧版通用账户；删除仅靠回退的用途会清除旧版账户。
	if err := client.Call(MethodCredentialDelete, CredentialDeleteParams{HostID: host.ID, Purpose: "rdp"}, &status); err != nil {
		t.Fatalf("delete rdp: %v", err)
	}
	if _, ok := fake.peek(credentials.HostAccount(host.ID)); !ok {
		t.Fatal("deleting rdp specific credential removed legacy fallback")
	}
	if err := client.Call(MethodCredentialDelete, CredentialDeleteParams{HostID: host.ID, Purpose: "vnc"}, &status); err != nil {
		t.Fatalf("delete vnc legacy: %v", err)
	}
	if _, ok := fake.peek(credentials.HostAccount(host.ID)); ok {
		t.Fatal("deleting vnc fallback left legacy credential behind")
	}
	// 默认用途（省略 purpose）等价于 ssh。
	if err := client.Call(MethodCredentialSet, CredentialSetParams{HostID: host.ID, Password: "default-ssh"}, &status); err != nil {
		t.Fatalf("credential.set default purpose: %v", err)
	}
	if got, _ := fake.peek(credentials.HostAccountFor(host.ID, credentials.PurposeSSH)); got != "default-ssh" {
		t.Fatalf("default purpose account = %q", got)
	}
	for _, bad := range []string{"telnet", "SSH", "ssh ", "admin"} {
		requireRPCError(t, client.Call(MethodCredentialStatus, CredentialStatusParams{HostID: host.ID, Purpose: bad}, nil), CodeInvalidParams)
		requireRPCError(t, client.Call(MethodCredentialSet, CredentialSetParams{HostID: host.ID, Purpose: bad, Password: "x"}, nil), CodeInvalidParams)
		requireRPCError(t, client.Call(MethodCredentialDelete, CredentialDeleteParams{HostID: host.ID, Purpose: bad}, nil), CodeInvalidParams)
	}
}
