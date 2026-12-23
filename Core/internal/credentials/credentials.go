// Package credentials 提供 Dockmoor 的敏感凭据存储抽象。
//
// 凭据只允许保存在系统凭据库（macOS Keychain）中：不写入 SQLite、JSON 文件或日志，
// 读取到的明文密码只交给内核的 SSH askpass 管道使用，不通过 RPC 回传 UI。
package credentials

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
)

const (
	// ServiceName 是 Dockmoor 在 macOS Keychain 中使用的通用密码 service 名。
	ServiceName = "com.wenbo.dockmoor.credentials"

	// MaxSecretBytes 是单条密码允许的最大字节数（与 SSH askpass 上限一致）。
	MaxSecretBytes = 4096

	maxAccountBytes = 128
)

var (
	// ErrNotFound 表示给定账户没有保存凭据。
	ErrNotFound = errors.New("credentials: not found")
	// ErrUnavailable 表示当前平台或系统钥匙串不可用。
	ErrUnavailable = errors.New("credentials: unavailable")
	// ErrInvalidAccount 表示账户标识非法。
	ErrInvalidAccount = errors.New("credentials: invalid account")
	// ErrInvalidSecret 表示密码为空、过长或包含换行/NUL。
	ErrInvalidSecret = errors.New("credentials: invalid secret")
)

// SecretStore 是系统凭据存储抽象；实现必须保证明文不落盘到普通文件。
type SecretStore interface {
	// Set 保存或覆盖 account 对应的密码。
	Set(ctx context.Context, account, secret string) error
	// Get 读取 account 对应的密码；不存在时返回 ErrNotFound。
	Get(ctx context.Context, account string) (string, error)
	// Has 判断 account 是否已有凭据，但不需要读出明文。
	Has(ctx context.Context, account string) (bool, error)
	// Delete 删除 account 对应的凭据；不存在视为成功。
	Delete(ctx context.Context, account string) error
}

// HostAccount 返回主机凭据使用的稳定账户标识：host:<id>。
func HostAccount(hostID int64) string {
	return "host:" + strconv.FormatInt(hostID, 10)
}

// ValidateAccount 校验账户标识：1–128 字节，仅允许字母数字及 . _ - :，且不能以 - 开头。
func ValidateAccount(account string) error {
	if len(account) == 0 || len(account) > maxAccountBytes || account[0] == '-' {
		return ErrInvalidAccount
	}
	for i := 0; i < len(account); i++ {
		c := account[i]
		switch {
		case c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z', c >= '0' && c <= '9':
		case c == '.', c == '_', c == '-', c == ':':
		default:
			return ErrInvalidAccount
		}
	}
	return nil
}

// ValidateSecret 校验密码：非空、≤4096 字节、不含 CR/LF/NUL，且首尾不允许为空字节。
// 只返回固定错误，不包含密码内容。
func ValidateSecret(secret string) error {
	if secret == "" || len(secret) > MaxSecretBytes {
		return ErrInvalidSecret
	}
	for i := 0; i < len(secret); i++ {
		switch secret[i] {
		case 0, '\r', '\n':
			return ErrInvalidSecret
		}
	}
	return nil
}

// UnavailableStore 用于不支持系统钥匙串的平台：所有操作都返回 ErrUnavailable。
type UnavailableStore struct{}

func (UnavailableStore) Set(context.Context, string, string) error {
	return ErrUnavailable
}

func (UnavailableStore) Get(context.Context, string) (string, error) {
	return "", ErrUnavailable
}

func (UnavailableStore) Has(context.Context, string) (bool, error) {
	return false, ErrUnavailable
}

func (UnavailableStore) Delete(context.Context, string) error {
	return ErrUnavailable
}

func validateForStore(account, secret string) error {
	if err := ValidateAccount(account); err != nil {
		return err
	}
	if err := ValidateSecret(secret); err != nil {
		return err
	}
	return nil
}

func ensureNoSecret(text, secret string) string {
	if secret == "" {
		return text
	}
	return strings.ReplaceAll(text, secret, "[REDACTED]")
}

func errorf(format string, args ...any) error {
	return fmt.Errorf(format, args...)
}
