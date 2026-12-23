package rdp

import (
	"context"
	"errors"
	"os"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

func TestConnectConfigValidate(t *testing.T) {
	valid := ConnectConfig{Host: "127.0.0.1", Username: "test", Domain: "TESTDOM"}
	if err := valid.Validate(); err != nil {
		t.Fatalf("valid config rejected: %v", err)
	}
	if got := valid.Normalize(); got.Port != DefaultPort {
		t.Fatalf("Normalize port = %d, want %d", got.Port, DefaultPort)
	}
	cases := []struct {
		name string
		cfg  ConnectConfig
	}{
		{"empty-host", ConnectConfig{Username: "u"}},
		{"host-space", ConnectConfig{Host: "127.0.0.1 /x", Username: "u"}},
		{"host-quote", ConnectConfig{Host: `host"x`, Username: "u"}},
		{"host-slash", ConnectConfig{Host: "host/x", Username: "u"}},
		{"bad-port-negative", ConnectConfig{Host: "h", Port: -1, Username: "u"}},
		{"bad-port-high", ConnectConfig{Host: "h", Port: 70000, Username: "u"}},
		{"empty-user", ConnectConfig{Host: "h"}},
		{"user-colon", ConnectConfig{Host: "h", Username: "a:b"}},
		{"user-quote", ConnectConfig{Host: "h", Username: `a"b`}},
		{"domain-space", ConnectConfig{Host: "h", Username: "u", Domain: "a b"}},
		{"domain-too-long", ConnectConfig{Host: "h", Username: "u", Domain: strings.Repeat("a", maxConnectUserBytes+1)}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if err := tc.cfg.Validate(); err == nil {
				t.Fatalf("Validate(%+v) = nil, want error", tc.cfg)
			}
		})
	}
	if err := (ConnectConfig{Host: "rdp.example.com", Port: 3390, Username: `TESTDOM\test`, Domain: "TESTDOM"}).Validate(); err == nil {
		t.Fatal("Validate accepted backslash username")
	}
}

func TestConnectRequiresVerifier(t *testing.T) {
	p := &HelperProcess{}
	if _, err := p.Connect(context.Background(), ConnectConfig{Host: "127.0.0.1", Username: "u"}, nil); err == nil {
		t.Fatal("Connect accepted nil certificate verifier")
	}
}

func TestStartHelperRejectsOversizedPassword(t *testing.T) {
	_, err := StartHelper("/bin/echo", HelperOptions{Password: make([]byte, maxSecretBytes+1)})
	if err == nil || !strings.Contains(err.Error(), "password exceeds") {
		t.Fatalf("StartHelper oversized password err = %v", err)
	}
}

// TestConnectLocalServer 针对本地 RDP 服务做真实连接验证，由 Scripts/validate-rdp-connect.sh 驱动。
func TestConnectLocalServer(t *testing.T) {
	helperPath := os.Getenv("DOCKMOOR_RDP_HELPER")
	if helperPath == "" {
		t.Skip("DOCKMOOR_RDP_HELPER not set; run via Scripts/validate-rdp-connect.sh")
	}
	port, err := strconv.Atoi(os.Getenv("DOCKMOOR_RDP_TEST_PORT"))
	if err != nil || port < 1 || port > 65535 {
		t.Fatalf("DOCKMOOR_RDP_TEST_PORT invalid: %q", os.Getenv("DOCKMOOR_RDP_TEST_PORT"))
	}
	mode := os.Getenv("DOCKMOOR_RDP_TEST_MODE")
	username := os.Getenv("DOCKMOOR_RDP_TEST_USERNAME")
	domain := os.Getenv("DOCKMOOR_RDP_TEST_DOMAIN")
	password := []byte(os.Getenv("DOCKMOOR_RDP_TEST_PASSWORD"))
	if username == "" {
		username = "test"
	}
	host := "127.0.0.1"

	ringDir := t.TempDir()
	proc, err := StartHelper(helperPath, HelperOptions{
		RingDir:  ringDir,
		Width:    1920,
		Height:   1080,
		Slots:    3,
		Password: password,
	})
	if err != nil {
		t.Fatalf("StartHelper: %v", err)
	}
	pid := proc.PID()
	hello := proc.Hello()
	if hello.HelperVersion == "" || hello.FreeRDPVersion == "" {
		t.Fatalf("helper hello missing versions: %+v", hello)
	}

	cfg := ConnectConfig{Host: host, Port: port, Username: username, Domain: domain}
	connectTimeout := 20 * time.Second
	if mode == "cancel-cert" {
		connectTimeout = 700 * time.Millisecond
	}
	ctx, cancel := context.WithTimeout(context.Background(), connectTimeout)
	defer cancel()
	var certInfo CertificateInfo
	certCalls := 0
	verify := func(vctx context.Context, info CertificateInfo) (bool, error) {
		certCalls++
		certInfo = info
		switch mode {
		case "reject":
			return false, nil
		case "cancel-cert":
			<-vctx.Done()
			return false, vctx.Err()
		case "tls", "nla", "wrong-password", "unreachable":
			return true, nil
		default:
			t.Fatalf("unexpected certificate prompt in mode %q", mode)
			return false, nil
		}
	}

	result, connectErr := proc.Connect(ctx, cfg, verify)
	closeErr := proc.Close()
	if closeErr != nil {
		t.Fatalf("Close: %v", closeErr)
	}
	if err := syscall.Kill(pid, 0); !errors.Is(err, syscall.ESRCH) {
		t.Fatalf("helper pid %d still alive after Close: %v", pid, err)
	}
	entries, err := os.ReadDir(ringDir)
	if err != nil || len(entries) != 0 {
		t.Fatalf("ring dir leftovers: entries=%v err=%v", entries, err)
	}

	switch mode {
	case "nla":
		if connectErr != nil {
			t.Fatalf("Connect(nla): %v", connectErr)
		}
		if result.Host != host || result.Port != port || result.Protocol != ProtocolNLA || result.Security != "nla+tls" {
			t.Fatalf("Connect(nla) result = %+v", result)
		}
		if result.Width != 1920 || result.Height != 1080 || result.ColorDepth != 32 {
			t.Fatalf("Connect(nla) geometry = %dx%d/%d", result.Width, result.Height, result.ColorDepth)
		}
		if certCalls != 1 || !strings.Contains(certInfo.Fingerprint, ":") || certInfo.Host != host || certInfo.Port != port {
			t.Fatalf("certificate info = %+v calls=%d", certInfo, certCalls)
		}
	case "tls":
		if connectErr != nil {
			t.Fatalf("Connect(tls): %v", connectErr)
		}
		if result.Protocol != ProtocolTLS || result.Security != "tls" {
			t.Fatalf("Connect(tls) result = %+v", result)
		}
		if certCalls != 1 || certInfo.Fingerprint == "" {
			t.Fatalf("certificate info = %+v calls=%d", certInfo, certCalls)
		}
	case "reject":
		if connectErr == nil || !IsCertificateRejected(connectErr) {
			t.Fatalf("Connect(reject) err = %v, want IsCertificateRejected", connectErr)
		}
		var ce *ConnectError
		if !errors.As(connectErr, &ce) || ce.Code != "certificate_rejected" || !strings.Contains(ce.Message, "rejected") {
			t.Fatalf("Connect(reject) error = %#v", connectErr)
		}
		if certCalls != 1 || certInfo.Fingerprint == "" {
			t.Fatalf("certificate info = %+v calls=%d", certInfo, certCalls)
		}
	case "wrong-password":
		var ce *ConnectError
		if connectErr == nil || !errors.As(connectErr, &ce) {
			t.Fatalf("Connect(wrong-password) err = %v, want ConnectError", connectErr)
		}
		if ce.Code != "authentication_failed" || !strings.Contains(strings.ToLower(ce.Message), "logon failed") {
			t.Fatalf("Connect(wrong-password) ConnectError = %#v", ce)
		}
		if certCalls != 1 {
			t.Fatalf("certificate calls = %d, want 1", certCalls)
		}
	case "rdp-only":
		if connectErr == nil || !IsInsecureSecurityRejected(connectErr) {
			t.Fatalf("Connect(rdp-only) err = %v, want IsInsecureSecurityRejected", connectErr)
		}
		var ce *ConnectError
		if !errors.As(connectErr, &ce) || ce.Code != "security_negotiation_failed" ||
			!strings.Contains(ce.Message, "legacy RDP Security") {
			t.Fatalf("Connect(rdp-only) ConnectError = %#v", ce)
		}
		if certCalls != 0 {
			t.Fatalf("rdp-only server prompted for certificate %d times, want 0", certCalls)
		}
	case "unreachable":
		var ce *ConnectError
		if connectErr == nil || !errors.As(connectErr, &ce) {
			t.Fatalf("Connect(unreachable) err = %v, want ConnectError", connectErr)
		}
		if ce.Code == "" || ce.Message == "" || ce.Code == "certificate_rejected" {
			t.Fatalf("Connect(unreachable) ConnectError = %#v", ce)
		}
		if certCalls != 0 {
			t.Fatalf("unreachable server prompted for certificate %d times, want 0", certCalls)
		}
	case "cancel-cert":
		if connectErr == nil || !errors.Is(connectErr, context.DeadlineExceeded) {
			t.Fatalf("Connect(cancel-cert) err = %v, want context deadline exceeded", connectErr)
		}
		if certCalls != 1 {
			t.Fatalf("certificate calls = %d, want 1", certCalls)
		}
	default:
		t.Fatalf("unknown DOCKMOOR_RDP_TEST_MODE %q", mode)
	}
}
