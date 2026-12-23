package ssh

import (
	"bytes"
	"errors"
	"io"
	"os"
	"strings"
	"testing"
)

type failingReader struct{}

func (failingReader) Read([]byte) (int, error) { return 0, errors.New("read boom") }

type failingWriter struct{}

func (failingWriter) Write([]byte) (int, error) { return 0, errors.New("write boom") }

func TestReadAskpassSecret(t *testing.T) {
	// 一次只消费一行，后续凭据留给下一次 askpass 调用。
	src := bytes.NewBufferString("hunter2\nsecond\nthird")
	first, err := ReadAskpassSecret(src)
	if err != nil || string(first) != "hunter2" {
		t.Fatalf("first = (%q, %v), want hunter2", first, err)
	}
	if got := src.String(); got != "second\nthird" {
		t.Fatalf("remaining input = %q, want %q", got, "second\nthird")
	}
	second, err := ReadAskpassSecret(src)
	if err != nil || string(second) != "second" {
		t.Fatalf("second = (%q, %v), want second", second, err)
	}
	third, err := ReadAskpassSecret(src)
	if err != nil || string(third) != "third" {
		t.Fatalf("third = (%q, %v), want third", third, err)
	}

	crlf, err := ReadAskpassSecret(strings.NewReader("pass-with-cr\r\nrest"))
	if err != nil || string(crlf) != "pass-with-cr" {
		t.Fatalf("CRLF secret = (%q, %v)", crlf, err)
	}

	exact := strings.Repeat("x", MaxAskpassSecretBytes)
	if got, err := ReadAskpassSecret(strings.NewReader(exact + "\n")); err != nil || string(got) != exact {
		t.Fatalf("max-length secret error = %v, len=%d", err, len(got))
	}

	badInputs := map[string]io.Reader{
		"nil":           nil,
		"empty":         strings.NewReader(""),
		"empty line":    strings.NewReader("\n"),
		"only CRLF":     strings.NewReader("\r\n"),
		"oversized":     strings.NewReader(strings.Repeat("y", MaxAskpassSecretBytes+1) + "\n"),
		"reader failed": failingReader{},
	}
	for name, reader := range badInputs {
		if got, err := ReadAskpassSecret(reader); !errors.Is(err, ErrAskpassSecret) {
			t.Fatalf("%s: got (%q, %v), want ErrAskpassSecret", name, got, err)
		}
	}
}

func TestAskpassMainWritesOneLinePerCall(t *testing.T) {
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatalf("os.Pipe: %v", err)
	}
	defer r.Close()
	if _, err := w.WriteString("first-secret\nsecond-secret\n"); err != nil {
		t.Fatalf("WriteString: %v", err)
	}
	if err := w.Close(); err != nil {
		t.Fatalf("Close write: %v", err)
	}

	var out1 bytes.Buffer
	if code := AskpassMain(&out1, r); code != 0 {
		t.Fatalf("AskpassMain(first) code = %d, want 0", code)
	}
	if out1.String() != "first-secret\n" {
		t.Fatalf("AskpassMain(first) stdout = %q", out1.String())
	}

	var out2 bytes.Buffer
	if code := AskpassMain(&out2, r); code != 0 {
		t.Fatalf("AskpassMain(second) code = %d, want 0", code)
	}
	if out2.String() != "second-secret\n" {
		t.Fatalf("AskpassMain(second) stdout = %q", out2.String())
	}

	var out3 bytes.Buffer
	if code := AskpassMain(&out3, r); code != 1 || out3.Len() != 0 {
		t.Fatalf("AskpassMain(EOF) = code %d out %q, want 1 / empty", code, out3.String())
	}
}

func TestAskpassMainFailureCases(t *testing.T) {
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatalf("os.Pipe: %v", err)
	}
	if err := w.Close(); err != nil {
		t.Fatalf("Close write: %v", err)
	}
	defer r.Close()

	var out bytes.Buffer
	if code := AskpassMain(&out, r); code != 1 || out.Len() != 0 {
		t.Fatalf("empty pipe = code %d out %q, want 1 / empty", code, out.String())
	}
	if code := AskpassMain(&out, nil); code != 1 {
		t.Fatalf("nil fd code = %d, want 1", code)
	}
	if code := AskpassMain(nil, r); code != 1 {
		t.Fatalf("nil stdout code = %d, want 1", code)
	}

	r2, w2, err := os.Pipe()
	if err != nil {
		t.Fatalf("os.Pipe: %v", err)
	}
	defer r2.Close()
	if _, err := w2.WriteString("secret\n"); err != nil {
		t.Fatalf("WriteString: %v", err)
	}
	_ = w2.Close()
	if code := AskpassMain(failingWriter{}, r2); code != 1 {
		t.Fatalf("failing writer code = %d, want 1", code)
	}
}
