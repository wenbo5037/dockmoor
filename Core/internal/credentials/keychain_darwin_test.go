//go:build darwin

package credentials

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func writeFakeSecurity(t *testing.T, body string) (scriptPath, logDir string) {
	t.Helper()
	dir := t.TempDir()
	logDir = filepath.Join(dir, "log")
	if err := os.MkdirAll(logDir, 0o700); err != nil {
		t.Fatalf("mkdir log: %v", err)
	}
	scriptPath = filepath.Join(dir, "fake-security")
	script := "#!/bin/sh\nLOG_DIR=" + shellQuote(logDir) + "\n" + body
	if err := os.WriteFile(scriptPath, []byte(script), 0o700); err != nil {
		t.Fatalf("write fake security: %v", err)
	}
	return scriptPath, logDir
}

func shellQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

const fakeSecurityBody = `
printf '%s\n' "$*" >> "$LOG_DIR/argv.log"
env > "$LOG_DIR/env.log"
mode="$1"
shift
acct=""
want=0
while [ "$#" -gt 0 ]; do
  case "$1" in
    -a) acct="$2"; shift 2 ;;
    -s) shift 2 ;;
    -w) want=1; shift ;;
    -U) shift ;;
    *) exit 64 ;;
  esac
done
state="$LOG_DIR/state-${acct}.secret"
case "$mode" in
  add-generic-password)
    IFS= read -r line1 || exit 90
    IFS= read -r line2 || exit 91
    if [ "$line1" != "$line2" ]; then
      printf 'passwords do not match\n' >&2
      exit 92
    fi
    printf '%s' "$line1" > "$state"
    chmod 600 "$state"
    printf 'password data for new item: retype password for new item: ' >&2
    exit 0
    ;;
  find-generic-password)
    if [ ! -f "$state" ]; then
      printf 'security: SecKeychainSearchCopyNext: The specified item could not be found in the keychain.\n' >&2
      exit 44
    fi
    if [ "$want" = "1" ]; then
      cat "$state"
      printf '\n'
    else
      printf 'keychain: "fake"\nclass: "genp"\nattributes:\n    "acct"<blob>="%s"\n' "$acct"
    fi
    exit 0
    ;;
  delete-generic-password)
    if [ -f "$state" ]; then
      rm -f "$state"
      printf 'password has been deleted.\n'
      exit 0
    fi
    printf 'security: SecKeychainSearchCopyNext: The specified item could not be found in the keychain.\n' >&2
    exit 44
    ;;
esac
exit 65
`

func TestKeychainStoreLifecycleWithFakeSecurity(t *testing.T) {
	scriptPath, logDir := writeFakeSecurity(t, fakeSecurityBody)
	store, err := NewKeychainStoreWithService(scriptPath, "com.wenbo.dockmoor.test")
	if err != nil {
		t.Fatalf("NewKeychainStoreWithService: %v", err)
	}
	ctx := context.Background()
	account := HostAccount(7)
	secret := "hunter2 with spaces"

	if err := store.Set(ctx, account, secret); err != nil {
		t.Fatalf("Set: %v", err)
	}
	argvLog, err := os.ReadFile(filepath.Join(logDir, "argv.log"))
	if err != nil {
		t.Fatalf("read argv log: %v", err)
	}
	envLog, err := os.ReadFile(filepath.Join(logDir, "env.log"))
	if err != nil {
		t.Fatalf("read env log: %v", err)
	}
	if strings.Contains(string(argvLog), secret) {
		t.Fatalf("secret leaked into argv: %s", argvLog)
	}
	if strings.Contains(string(envLog), secret) {
		t.Fatalf("secret leaked into env")
	}
	for _, want := range []string{"add-generic-password -a host:7 -s com.wenbo.dockmoor.test -U -w"} {
		if !strings.Contains(string(argvLog), want) {
			t.Fatalf("argv log missing %q:\n%s", want, argvLog)
		}
	}
	if has, err := store.Has(ctx, account); err != nil || !has {
		t.Fatalf("Has after Set = (%v, %v)", has, err)
	}
	got, err := store.Get(ctx, account)
	if err != nil || got != secret {
		t.Fatalf("Get after Set = (%q, %v)", got, err)
	}
	// 覆盖更新
	if err := store.Set(ctx, account, "new-secret-2"); err != nil {
		t.Fatalf("Set overwrite: %v", err)
	}
	if got, err := store.Get(ctx, account); err != nil || got != "new-secret-2" {
		t.Fatalf("Get after overwrite = (%q, %v)", got, err)
	}
	if err := store.Delete(ctx, account); err != nil {
		t.Fatalf("Delete: %v", err)
	}
	if has, err := store.Has(ctx, account); err != nil || has {
		t.Fatalf("Has after Delete = (%v, %v)", has, err)
	}
	if _, err := store.Get(ctx, account); !errors.Is(err, ErrNotFound) {
		t.Fatalf("Get after Delete = %v, want ErrNotFound", err)
	}
	if err := store.Delete(ctx, account); err != nil {
		t.Fatalf("Delete idempotent: %v", err)
	}
	// 读取的其他查询不含密码：find 不带 -w 时丢弃 stdout。
	argvLog, _ = os.ReadFile(filepath.Join(logDir, "argv.log"))
	if !strings.Contains(string(argvLog), "find-generic-password -a host:7 -s com.wenbo.dockmoor.test\n") {
		t.Fatalf("Has should call find without -w:\n%s", argvLog)
	}
}

func TestKeychainStoreValidationBeforeCommand(t *testing.T) {
	scriptPath, logDir := writeFakeSecurity(t, fakeSecurityBody)
	store, err := NewKeychainStoreWithService(scriptPath, "svc")
	if err != nil {
		t.Fatalf("NewKeychainStoreWithService: %v", err)
	}
	ctx := context.Background()
	if err := store.Set(ctx, "bad account", "secret"); !errors.Is(err, ErrInvalidAccount) {
		t.Fatalf("Set invalid account = %v", err)
	}
	for _, secret := range []string{"", "line1\nline2", "nul\x00byte", strings.Repeat("x", MaxSecretBytes+1)} {
		if err := store.Set(ctx, "host:1", secret); !errors.Is(err, ErrInvalidSecret) {
			t.Fatalf("Set invalid secret len=%d = %v", len(secret), err)
		}
	}
	if _, err := store.Get(ctx, "-bad"); !errors.Is(err, ErrInvalidAccount) {
		t.Fatalf("Get invalid account = %v", err)
	}
	if _, err := store.Has(ctx, "host/1"); !errors.Is(err, ErrInvalidAccount) {
		t.Fatalf("Has invalid account = %v", err)
	}
	if err := store.Delete(ctx, ""); !errors.Is(err, ErrInvalidAccount) {
		t.Fatalf("Delete invalid account = %v", err)
	}
	if _, err := os.Stat(filepath.Join(logDir, "argv.log")); !os.IsNotExist(err) {
		t.Fatalf("validation failure should not execute security command, stat err=%v", err)
	}
}

func TestKeychainStoreErrorsRedactSecret(t *testing.T) {
	// fake security 读取第一行密码后故意把密码写入 stderr 并失败。
	body := `
printf '%s\n' "$*" >> "$LOG_DIR/argv.log"
IFS= read -r line1 || true
printf 'password=%s\n' "$line1" >&2
exit 1
`
	scriptPath, _ := writeFakeSecurity(t, body)
	store, err := NewKeychainStoreWithService(scriptPath, "svc")
	if err != nil {
		t.Fatalf("NewKeychainStoreWithService: %v", err)
	}
	secret := "redact-me-123"
	err = store.Set(context.Background(), "host:1", secret)
	if err == nil {
		t.Fatal("Set should fail when security exits 1")
	}
	if !errors.Is(err, ErrUnavailable) {
		t.Fatalf("Set error = %v, want ErrUnavailable", err)
	}
	if strings.Contains(err.Error(), secret) {
		t.Fatalf("Set error leaked secret: %v", err)
	}
}

func TestKeychainStoreErrorsClearSecretStdout(t *testing.T) {
	// fake security 把读到的密码写到 stdout 后失败，run 必须清零 stdout 缓冲且错误不携带明文。
	body := `
printf '%s\n' "$*" >> "$LOG_DIR/argv.log"
IFS= read -r line1 || true
printf 'password=%s\n' "$line1"
printf 'failed\n' >&2
exit 1
`
	scriptPath, _ := writeFakeSecurity(t, body)
	store, err := NewKeychainStoreWithService(scriptPath, "svc")
	if err != nil {
		t.Fatalf("NewKeychainStoreWithService: %v", err)
	}
	secret := "stdout-redact-456"
	_, err = store.Get(context.Background(), "host:1")
	if err == nil {
		t.Fatal("Get should fail when security exits 1")
	}
	if strings.Contains(err.Error(), secret) {
		t.Fatalf("Get error leaked secret: %v", err)
	}
}

func TestLimitedBufferClear(t *testing.T) {
	b := &limitedBuffer{limit: 64}
	_, _ = b.Write([]byte("secret-bytes"))
	backing := b.bytes()[:cap(b.bytes())]
	b.clear()
	for i, v := range backing {
		if v != 0 {
			t.Fatalf("buffer byte %d = %d after clear, want 0", i, v)
		}
	}
	if b.bytes() != nil && len(b.bytes()) != 0 {
		t.Fatalf("clear should reset length, got %d", len(b.bytes()))
	}
}

func TestKeychainStoreTimeout(t *testing.T) {
	body := `
IFS= read -r line1 || true
sleep 2
exit 0
`
	scriptPath, _ := writeFakeSecurity(t, body)
	store, err := NewKeychainStoreWithService(scriptPath, "svc")
	if err != nil {
		t.Fatalf("NewKeychainStoreWithService: %v", err)
	}
	store.timeout = 60 * time.Millisecond
	start := time.Now()
	err = store.Set(context.Background(), "host:1", "timeout-secret")
	if !errors.Is(err, ErrUnavailable) {
		t.Fatalf("Set timeout error = %v, want ErrUnavailable", err)
	}
	if strings.Contains(err.Error(), "timeout-secret") {
		t.Fatalf("timeout error leaked secret: %v", err)
	}
	if elapsed := time.Since(start); elapsed > 2*time.Second {
		t.Fatalf("timeout took too long: %v", elapsed)
	}
}

func TestKeychainStoreRealSystem(t *testing.T) {
	if os.Getenv("DOCKMOOR_KEYCHAIN_REAL") != "1" {
		t.Skip("set DOCKMOOR_KEYCHAIN_REAL=1 to run real macOS Keychain integration test")
	}
	securityPath := "/usr/bin/security"
	if _, err := os.Stat(securityPath); err != nil {
		t.Skipf("security tool unavailable: %v", err)
	}
	service := fmt.Sprintf("com.wenbo.dockmoor.credentials.test.%d", os.Getpid())
	account := fmt.Sprintf("host:test-%d", os.Getpid())
	store, err := NewKeychainStoreWithService(securityPath, service)
	if err != nil {
		t.Fatalf("NewKeychainStoreWithService: %v", err)
	}
	ctx := context.Background()
	// 清理遗留项，确保测试从干净状态开始。
	_ = store.Delete(ctx, account)
	defer func() { _ = store.Delete(ctx, account) }()

	if has, err := store.Has(ctx, account); err != nil || has {
		t.Fatalf("Has before Set = (%v, %v)", has, err)
	}
	secret := "real-keychain-" + fmt.Sprint(os.Getpid())
	if err := store.Set(ctx, account, secret); err != nil {
		t.Fatalf("Set real keychain: %v", err)
	}
	if has, err := store.Has(ctx, account); err != nil || !has {
		t.Fatalf("Has after Set = (%v, %v)", has, err)
	}
	got, err := store.Get(ctx, account)
	if err != nil || got != secret {
		t.Fatalf("Get after Set = (%q, %v)", got, err)
	}
	// 通过真实 security 工具检查条目不把明文放在通用属性里。
	out, err := exec.Command(securityPath, "find-generic-password", "-a", account, "-s", service).CombinedOutput()
	if err != nil {
		t.Fatalf("security metadata query: %v\n%s", err, out)
	}
	if strings.Contains(string(out), secret) {
		t.Fatalf("metadata output leaked secret:\n%s", out)
	}
	if err := store.Delete(ctx, account); err != nil {
		t.Fatalf("Delete real keychain: %v", err)
	}
	if _, err := store.Get(ctx, account); !errors.Is(err, ErrNotFound) {
		t.Fatalf("Get after Delete = %v, want ErrNotFound", err)
	}
}
