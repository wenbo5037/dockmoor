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
	// ErrInvalidPurpose 表示主机凭据用途不是 ssh / rdp / vnc。
	ErrInvalidPurpose = errors.New("credentials: invalid purpose")
)

// HostPurpose 标识主机凭据的用途；不同用途使用彼此隔离的 Keychain 账户。
type HostPurpose string

const (
	// PurposeSSH 用于交互式 SSH 会话、SFTP、端口转发和 VNC 的 SSH 隧道。
	PurposeSSH HostPurpose = "ssh"
	// PurposeRDP 用于 RDP 会话。
	PurposeRDP HostPurpose = "rdp"
	// PurposeVNC 用于 VNC 会话的 VNCAuth 密码（不用于 SSH 隧道）。
	PurposeVNC HostPurpose = "vnc"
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

// HostAccount 返回早期版本使用的通用主机凭据账户标识：host:<id>。
// 新代码应按用途使用 HostAccountFor；HostAccount 仅用于兼容旧版已保存密码。
func HostAccount(hostID int64) string {
	return "host:" + strconv.FormatInt(hostID, 10)
}

// ParseHostPurpose 校验凭据用途；空字符串默认为 ssh，未知值返回 ErrInvalidPurpose。
func ParseHostPurpose(raw string) (HostPurpose, error) {
	switch HostPurpose(raw) {
	case "", PurposeSSH:
		return PurposeSSH, nil
	case PurposeRDP:
		return PurposeRDP, nil
	case PurposeVNC:
		return PurposeVNC, nil
	default:
		return "", ErrInvalidPurpose
	}
}

// HostAccountFor 返回主机某用途的独立凭据账户标识：host:<id>:<purpose>。
func HostAccountFor(hostID int64, purpose HostPurpose) string {
	return HostAccount(hostID) + ":" + string(purpose)
}

// HostAccounts 返回某主机可能存在的全部 Keychain 账户（三个用途 + 旧版通用账户），
// 供删除主机时完整清理。
func HostAccounts(hostID int64) []string {
	return []string{
		HostAccountFor(hostID, PurposeSSH),
		HostAccountFor(hostID, PurposeRDP),
		HostAccountFor(hostID, PurposeVNC),
		HostAccount(hostID),
	}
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
