package security

import (
	"bytes"
	"errors"
	"log"
	"strings"
	"testing"
)

func TestRedactTable(t *testing.T) {
	tests := []struct {
		name string
		in   string
		want string
	}{
		{
			name: "空字符串",
			in:   "",
			want: "",
		},
		{
			name: "普通日志不改动",
			in:   "connected to alice@example.com:22 via proxy jump bastion",
			want: "connected to alice@example.com:22 via proxy jump bastion",
		},
		{
			name: "用户名与主机信息不改动",
			in:   "user=alice host=10.0.0.5 port=22",
			want: "user=alice host=10.0.0.5 port=22",
		},
		{
			name: "key=value 密码",
			in:   "login password=hunter2 ok",
			want: "login password=[REDACTED] ok",
		},
		{
			name: "冒号分隔密码",
			in:   "passwd: s3cr3t!",
			want: "passwd: [REDACTED]",
		},
		{
			name: "passphrase 单引号",
			in:   "passphrase='correct horse battery staple'",
			want: "passphrase=[REDACTED]",
		},
		{
			name: "token 等号带空格",
			in:   "token = abc123def",
			want: "token = [REDACTED]",
		},
		{
			name: "JSON 密码字段",
			in:   `{"user":"alice","password":"s3cr3t","port":22}`,
			want: `{"user":"alice","password":[REDACTED],"port":22}`,
		},
		{
			name: "JSON 含转义引号的密码",
			in:   `{"password":"a\"b","next":1}`,
			want: `{"password":[REDACTED],"next":1}`,
		},
		{
			name: "api_key 字段",
			in:   "api_key=AKIA123456",
			want: "api_key=[REDACTED]",
		},
		{
			name: "access_token 字段",
			in:   "access_token=ya29.abcdef",
			want: "access_token=[REDACTED]",
		},
		{
			name: "Authorization Bearer",
			in:   "Authorization: Bearer eyJhbGciOiJIUzI1NiJ9.payload.sig",
			want: "Authorization: [REDACTED]",
		},
		{
			name: "Authorization Basic",
			in:   "authorization: Basic dXNlcjpwYXNz",
			want: "authorization: [REDACTED]",
		},
		{
			name: "独立 Bearer token",
			in:   "header Bearer abcdef1234567890 end",
			want: "header Bearer [REDACTED] end",
		},
		{
			name: "普通单词 bear 不误伤",
			in:   "the bear walked by",
			want: "the bear walked by",
		},
		{
			name: "URL 中的 user:password",
			in:   "ssh://alice:hunter2@example.com:22/path",
			want: "ssh://[REDACTED]@example.com:22/path",
		},
		{
			name: "URL 无密码不误伤",
			in:   "https://example.com/path?x=1",
			want: "https://example.com/path?x=1",
		},
		{
			name: "完整 PEM 私钥块",
			in:   "key:\n-----BEGIN OPENSSH PRIVATE KEY-----\nb3BlbnNzaC1rZXk=\nAAAA\n-----END OPENSSH PRIVATE KEY-----\ndone",
			want: "key:\n[REDACTED]\ndone",
		},
		{
			name: "RSA 私钥块",
			in:   "-----BEGIN RSA PRIVATE KEY-----\nMIIEow\n-----END RSA PRIVATE KEY-----",
			want: "[REDACTED]",
		},
		{
			name: "残缺未闭合私钥块",
			in:   "oops -----BEGIN PRIVATE KEY-----\nMIIEow\nmore",
			want: "oops [REDACTED]",
		},
		{
			name: "多个敏感字段同行",
			in:   "password=one token=two",
			want: "password=[REDACTED] token=[REDACTED]",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := Redact(tc.in)
			if got != tc.want {
				t.Fatalf("Redact(%q) = %q, want %q", tc.in, got, tc.want)
			}
			if again := Redact(got); again != got {
				t.Fatalf("Redact is not idempotent: first %q, second %q", got, again)
			}
		})
	}
}

func TestRedactNeverLeaksSecrets(t *testing.T) {
	secrets := []string{
		"hunter2",
		"s3cr3t!",
		"correct horse battery staple",
		"abc123def",
		"AKIA123456",
		"ya29.abcdef",
		"eyJhbGciOiJIUzI1NiJ9.payload.sig",
		"dXNlcjpwYXNz",
		"abcdef1234567890",
		"b3BlbnNzaC1rZXk=",
		"MIIEow",
	}
	input := strings.Join([]string{
		"password=hunter2",
		"passwd: s3cr3t!",
		"passphrase='correct horse battery staple'",
		"token = abc123def",
		`{"password":"x","api_key":"AKIA123456"}`,
		"access_token=ya29.abcdef",
		"Authorization: Bearer eyJhbGciOiJIUzI1NiJ9.payload.sig",
		"authorization: Basic dXNlcjpwYXNz",
		"Bearer abcdef1234567890",
		"ssh://alice:hunter2@example.com",
		"-----BEGIN OPENSSH PRIVATE KEY-----\nb3BlbnNzaC1rZXk=\n-----END OPENSSH PRIVATE KEY-----",
		"-----BEGIN PRIVATE KEY-----\nMIIEow\n",
	}, "\n")

	got := Redact(input)
	for _, secret := range secrets {
		if strings.Contains(got, secret) {
			t.Fatalf("Redact output still contains secret %q:\n%s", secret, got)
		}
	}
}

func TestWriterRedactsAndReportsFullLength(t *testing.T) {
	var buf bytes.Buffer
	w := NewWriter(&buf)

	input := []byte("password=hunter2 token=abc123\n")
	n, err := w.Write(input)
	if err != nil {
		t.Fatalf("Write() error: %v", err)
	}
	if n != len(input) {
		t.Fatalf("Write() = %d, want %d", n, len(input))
	}
	if got, want := buf.String(), "password=[REDACTED] token=[REDACTED]\n"; got != want {
		t.Fatalf("buffer = %q, want %q", got, want)
	}
}

func TestWriterPropagatesUnderlyingError(t *testing.T) {
	wantErr := errors.New("disk full")
	w := NewWriter(errWriter{err: wantErr})
	if _, err := w.Write([]byte("password=x")); !errors.Is(err, wantErr) {
		t.Fatalf("Write() error = %v, want %v", err, wantErr)
	}
}

func TestWriterConcurrentWrites(t *testing.T) {
	var buf bytes.Buffer
	w := NewWriter(&buf)

	const workers = 8
	const perWorker = 50
	done := make(chan struct{}, workers)
	for i := 0; i < workers; i++ {
		go func() {
			defer func() { done <- struct{}{} }()
			for j := 0; j < perWorker; j++ {
				if _, err := w.Write([]byte("password=secret-value\n")); err != nil {
					t.Errorf("Write() error: %v", err)
					return
				}
			}
		}()
	}
	for i := 0; i < workers; i++ {
		<-done
	}

	out := buf.String()
	if strings.Contains(out, "secret-value") {
		t.Fatal("concurrent output leaked secret value")
	}
	if got, want := strings.Count(out, "password=[REDACTED]\n"), workers*perWorker; got != want {
		t.Fatalf("redacted lines = %d, want %d", got, want)
	}
}

func TestNewLoggerRedactsWithPrefix(t *testing.T) {
	var buf bytes.Buffer
	logger := NewLogger(&buf)
	logger.SetFlags(0)

	logger.Print("ssh login password=hunter2 ok")

	out := buf.String()
	if !strings.HasPrefix(out, LogPrefix) {
		t.Fatalf("log output = %q, want prefix %q", out, LogPrefix)
	}
	if !strings.Contains(out, "password=[REDACTED]") {
		t.Fatalf("log output = %q, want redacted password", out)
	}
	if strings.Contains(out, "hunter2") {
		t.Fatalf("log output leaked password: %q", out)
	}
}

func TestLogPrefix(t *testing.T) {
	if LogPrefix != "Dockmoor " {
		t.Fatalf("LogPrefix = %q, want %q", LogPrefix, "Dockmoor ")
	}
	var _ *log.Logger = NewLogger(&bytes.Buffer{})
}

type errWriter struct {
	err error
}

func (w errWriter) Write([]byte) (int, error) {
	return 0, w.err
}
