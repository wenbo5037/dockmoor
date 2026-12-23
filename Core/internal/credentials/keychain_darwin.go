//go:build darwin

package credentials

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
	"time"

	"dockmoor/core/internal/security"
)

const (
	defaultCommandTimeout = 10 * time.Second
	maxCommandStdout      = 64 * 1024
	maxCommandStderr      = 8 * 1024
	securityNotFoundCode  = 44
)

// KeychainStore 是通过 macOS 系统 /usr/bin/security 访问通用密码项的 SecretStore。
//
// 安全约束：密码只通过 stdin 以两次提示输入（add-generic-password ... -U -w）传递，
// 不出现在 argv 或环境变量中；读取结果直接限制长度并在错误信息中脱敏。
type KeychainStore struct {
	securityPath string
	service      string
	timeout      time.Duration
}

// newPlatformStore 创建 macOS Keychain 存储；securityPath 必须为绝对可执行路径。
func newPlatformStore(securityPath string) (SecretStore, error) {
	return NewKeychainStore(securityPath)
}

// NewKeychainStore 创建 macOS Keychain 凭据存储。
func NewKeychainStore(securityPath string) (*KeychainStore, error) {
	return NewKeychainStoreWithService(securityPath, ServiceName)
}

// NewKeychainStoreWithService 与 NewKeychainStore 相同，但允许指定 service（测试隔离用）。
func NewKeychainStoreWithService(securityPath, service string) (*KeychainStore, error) {
	if securityPath == "" || !strings.HasPrefix(securityPath, "/") {
		return nil, fmt.Errorf("%w: security path must be absolute", ErrUnavailable)
	}
	info, err := os.Stat(securityPath)
	if err != nil || info.IsDir() || info.Mode()&0o111 == 0 {
		return nil, fmt.Errorf("%w: security tool unavailable", ErrUnavailable)
	}
	if service == "" {
		return nil, fmt.Errorf("%w: empty keychain service", ErrInvalidAccount)
	}
	return &KeychainStore{securityPath: securityPath, service: service, timeout: defaultCommandTimeout}, nil
}

func (s *KeychainStore) Set(ctx context.Context, account, secret string) error {
	if err := validateForStore(account, secret); err != nil {
		return err
	}
	// add-generic-password 的 -w 必须在最后一个参数且不带值，才会从 stdin 读取两次密码。
	// 两次输入都是密码本身；密码不出现在 argv/env。
	// 用可清零的字节缓冲拼装 stdin，避免额外保留不可变的 secret+"\n"+secret 字符串副本。
	stdin := make([]byte, 0, len(secret)*2+2)
	stdin = append(stdin, secret...)
	stdin = append(stdin, '\n')
	stdin = append(stdin, secret...)
	stdin = append(stdin, '\n')
	defer clearBytes(stdin)
	_, _, _, err := s.run(ctx, stdin, "add-generic-password", "-a", account, "-s", s.service, "-U", "-w")
	if err != nil {
		return fmt.Errorf("%w: keychain set failed: %s", ErrUnavailable, ensureNoSecret(err.Error(), secret))
	}
	return nil
}

func (s *KeychainStore) Get(ctx context.Context, account string) (string, error) {
	if err := ValidateAccount(account); err != nil {
		return "", err
	}
	stdout, _, code, err := s.run(ctx, nil, "find-generic-password", "-a", account, "-s", s.service, "-w")
	if err != nil {
		return "", fmt.Errorf("%w: keychain get failed: %s", ErrUnavailable, security.Redact(err.Error()))
	}
	if isNotFound(code) {
		return "", ErrNotFound
	}
	secretBytes := bytes.TrimSuffix(stdout, []byte{'\n'})
	secret := string(secretBytes)
	// 清除原始缓冲区中的明文副本。
	for i := range stdout {
		stdout[i] = 0
	}
	for i := range secretBytes {
		secretBytes[i] = 0
	}
	if err := ValidateSecret(secret); err != nil {
		return "", fmt.Errorf("%w: keychain item has invalid secret", ErrInvalidSecret)
	}
	return secret, nil
}

func (s *KeychainStore) Has(ctx context.Context, account string) (bool, error) {
	if err := ValidateAccount(account); err != nil {
		return false, err
	}
	// 不带 -w / -g，只检查条目是否存在，stdout 丢弃元数据。
	_, _, code, err := s.run(ctx, nil, "find-generic-password", "-a", account, "-s", s.service)
	if err != nil {
		return false, fmt.Errorf("%w: keychain has failed: %s", ErrUnavailable, security.Redact(err.Error()))
	}
	if isNotFound(code) {
		return false, nil
	}
	return true, nil
}

func (s *KeychainStore) Delete(ctx context.Context, account string) error {
	if err := ValidateAccount(account); err != nil {
		return err
	}
	_, _, code, err := s.run(ctx, nil, "delete-generic-password", "-a", account, "-s", s.service)
	if err != nil {
		return fmt.Errorf("%w: keychain delete failed: %s", ErrUnavailable, security.Redact(err.Error()))
	}
	if isNotFound(code) {
		return nil
	}
	return nil
}

func isNotFound(code int) bool {
	return code == securityNotFoundCode || code == -25300
}

// run 执行 security 子命令并返回 stdout、stderr（已截断）、退出码与错误。
// 当命令退出码非 0 时，err 仍为 nil，由调用方根据 code 判断 ErrNotFound。
func (s *KeychainStore) run(ctx context.Context, stdin []byte, args ...string) ([]byte, []byte, int, error) {
	timeout := s.timeout
	if timeout <= 0 {
		timeout = defaultCommandTimeout
	}
	runCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	cmd := exec.CommandContext(runCtx, s.securityPath, args...)
	cmd.Env = s.commandEnv()
	if len(stdin) > 0 {
		cmd.Stdin = bytes.NewReader(stdin)
	}
	stdout := &limitedBuffer{limit: maxCommandStdout}
	stderr := &limitedBuffer{limit: maxCommandStderr}
	cmd.Stdout = stdout
	cmd.Stderr = stderr
	runErr := cmd.Run()
	code := 0
	if runErr != nil {
		var exitErr *exec.ExitError
		if errors.As(runErr, &exitErr) {
			code = exitErr.ExitCode()
		} else {
			stdout.clear()
			if runCtx.Err() != nil {
				return nil, stderr.bytes(), -1, fmt.Errorf("%w: security command timed out", ErrUnavailable)
			}
			return nil, stderr.bytes(), -1, fmt.Errorf("%w: security command failed", ErrUnavailable)
		}
	}
	if stdout.overflow || stderr.overflow {
		stdout.clear()
		return nil, stderr.bytes(), code, fmt.Errorf("%w: security output too large", ErrUnavailable)
	}
	if code != 0 && !isNotFound(code) {
		msg := strings.TrimSpace(string(stderr.bytes()))
		if msg == "" {
			msg = fmt.Sprintf("exit code %d", code)
		}
		stdout.clear()
		return nil, stderr.bytes(), code, errorf("security %s: %s", args[0], security.Redact(msg))
	}
	return stdout.bytes(), stderr.bytes(), code, nil
}

func (s *KeychainStore) commandEnv() []string {
	env := []string{"PATH=/usr/bin:/bin", "LC_ALL=C"}
	for _, key := range []string{"HOME", "USER", "LOGNAME"} {
		if value := os.Getenv(key); value != "" {
			env = append(env, key+"="+value)
		}
	}
	return env
}

type limitedBuffer struct {
	buf      bytes.Buffer
	limit    int
	overflow bool
}

func (b *limitedBuffer) Write(p []byte) (int, error) {
	remaining := b.limit - b.buf.Len()
	if remaining > 0 {
		if len(p) > remaining {
			_, _ = b.buf.Write(p[:remaining])
			b.overflow = true
		} else {
			_, _ = b.buf.Write(p)
		}
	} else if len(p) > 0 {
		b.overflow = true
	}
	return len(p), nil
}

func (b *limitedBuffer) bytes() []byte {
	return b.buf.Bytes()
}

// clear 清零缓冲中的已写内容并重置，避免密码类输出残留在堆内存。
func (b *limitedBuffer) clear() {
	clearBytes(b.buf.Bytes())
	b.buf.Reset()
}

func clearBytes(b []byte) {
	for i := range b {
		b[i] = 0
	}
}

var _ io.Writer = (*limitedBuffer)(nil)
