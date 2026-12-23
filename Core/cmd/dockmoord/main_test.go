package main

import (
	"bytes"
	"testing"
)

func TestRunVersionFlag(t *testing.T) {
	var stdout, stderr bytes.Buffer
	code := run([]string{"-version"}, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("run(-version) = %d, want 0 (stderr: %s)", code, stderr.String())
	}
	want := programName + " " + version + "\n"
	if got := stdout.String(); got != want {
		t.Fatalf("stdout = %q, want %q", got, want)
	}
	if stderr.Len() != 0 {
		t.Fatalf("stderr = %q, want empty", stderr.String())
	}
}

func TestRunUnknownFlag(t *testing.T) {
	var stdout, stderr bytes.Buffer
	code := run([]string{"-no-such-flag"}, &stdout, &stderr)
	if code != 2 {
		t.Fatalf("run(-no-such-flag) = %d, want 2", code)
	}
	if stdout.Len() != 0 {
		t.Fatalf("stdout = %q, want empty", stdout.String())
	}
}

func TestRunUnexpectedArgument(t *testing.T) {
	var stdout, stderr bytes.Buffer
	code := run([]string{"extra"}, &stdout, &stderr)
	if code != 2 {
		t.Fatalf("run(extra) = %d, want 2", code)
	}
	if !bytes.Contains(stderr.Bytes(), []byte("unexpected argument")) {
		t.Fatalf("stderr = %q, want unexpected argument message", stderr.String())
	}
}
