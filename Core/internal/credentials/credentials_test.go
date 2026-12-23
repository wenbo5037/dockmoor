package credentials

import (
	"context"
	"errors"
	"strings"
	"testing"
)

func TestValidateAccount(t *testing.T) {
	valid := []string{"host:1", "host:9223372036854775807", "user.name_1-test:abc"}
	for _, account := range valid {
		if err := ValidateAccount(account); err != nil {
			t.Errorf("ValidateAccount(%q) = %v", account, err)
		}
	}
	invalid := []string{"", "-host:1", "host 1", "host/1", "host\n1", "host\x001", strings.Repeat("a", 129), "主机:1"}
	for _, account := range invalid {
		if err := ValidateAccount(account); !errors.Is(err, ErrInvalidAccount) {
			t.Errorf("ValidateAccount(%q) = %v, want ErrInvalidAccount", account, err)
		}
	}
	if got := HostAccount(42); got != "host:42" {
		t.Fatalf("HostAccount(42) = %q", got)
	}
	if got := HostAccountFor(42, PurposeSSH); got != "host:42:ssh" {
		t.Fatalf("HostAccountFor ssh = %q", got)
	}
	if got := HostAccountFor(42, PurposeRDP); got != "host:42:rdp" {
		t.Fatalf("HostAccountFor rdp = %q", got)
	}
	if got := HostAccountFor(42, PurposeVNC); got != "host:42:vnc" {
		t.Fatalf("HostAccountFor vnc = %q", got)
	}
	for _, account := range HostAccounts(42) {
		if err := ValidateAccount(account); err != nil {
			t.Errorf("HostAccounts account %q invalid: %v", account, err)
		}
	}
	if len(HostAccounts(42)) != 4 {
		t.Fatalf("HostAccounts len = %d, want 4", len(HostAccounts(42)))
	}
}

func TestParseHostPurpose(t *testing.T) {
	for raw, want := range map[string]HostPurpose{
		"": PurposeSSH, "ssh": PurposeSSH, "rdp": PurposeRDP, "vnc": PurposeVNC,
	} {
		got, err := ParseHostPurpose(raw)
		if err != nil || got != want {
			t.Errorf("ParseHostPurpose(%q) = (%q, %v), want %q", raw, got, err, want)
		}
	}
	for _, raw := range []string{"SSH", "telnet", " ssh", "vnc:1", "rdp "} {
		if _, err := ParseHostPurpose(raw); !errors.Is(err, ErrInvalidPurpose) {
			t.Errorf("ParseHostPurpose(%q) = %v, want ErrInvalidPurpose", raw, err)
		}
	}
}

func TestValidateSecret(t *testing.T) {
	if err := ValidateSecret("hunter2"); err != nil {
		t.Fatalf("valid secret rejected: %v", err)
	}
	if err := ValidateSecret("包含中文与空格 password"); err != nil {
		t.Fatalf("unicode secret rejected: %v", err)
	}
	invalid := []string{"", "\n", "a\rb", "a\nb", "a\x00b", strings.Repeat("x", MaxSecretBytes+1)}
	for _, secret := range invalid {
		if err := ValidateSecret(secret); !errors.Is(err, ErrInvalidSecret) {
			t.Errorf("ValidateSecret(len=%d) = %v, want ErrInvalidSecret", len(secret), err)
		}
	}
	// 错误信息不得包含密码内容。
	secret := "super-secret-value-NEWLINE\n"
	if err := ValidateSecret(secret); err == nil || strings.Contains(err.Error(), "super-secret") {
		t.Fatalf("invalid secret error leaked or missing: %v", err)
	}
}

func TestUnavailableStore(t *testing.T) {
	var store SecretStore = UnavailableStore{}
	ctx := context.Background()
	if err := store.Set(ctx, "host:1", "secret"); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("Set = %v", err)
	}
	if _, err := store.Get(ctx, "host:1"); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("Get = %v", err)
	}
	if _, err := store.Has(ctx, "host:1"); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("Has = %v", err)
	}
	if err := store.Delete(ctx, "host:1"); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("Delete = %v", err)
	}
}
