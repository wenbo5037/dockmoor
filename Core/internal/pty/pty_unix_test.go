//go:build !windows

package pty

import (
	"errors"
	"io"
	"strings"
	"testing"
	"time"
)

func startReader(r io.Reader) <-chan []byte {
	ch := make(chan []byte, 64)
	go func() {
		defer close(ch)
		buf := make([]byte, 4096)
		for {
			n, err := r.Read(buf)
			if n > 0 {
				chunk := make([]byte, n)
				copy(chunk, buf[:n])
				ch <- chunk
			}
			if err != nil {
				return
			}
		}
	}()
	return ch
}

func collectUntil(t *testing.T, ch <-chan []byte, want string, timeout time.Duration) string {
	t.Helper()
	var b strings.Builder
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	for {
		select {
		case chunk, ok := <-ch:
			if !ok {
				t.Fatalf("output closed before %q; got %q", want, b.String())
			}
			b.Write(chunk)
			if strings.Contains(b.String(), want) {
				return b.String()
			}
		case <-timer.C:
			t.Fatalf("timeout waiting for %q; got %q", want, b.String())
		}
	}
}

func TestStartOutputAndExitCode(t *testing.T) {
	p, err := Start(Options{
		Path: "/bin/sh",
		Args: []string{"-c", "printf dockmoor-pty-ok"},
		Size: Size{Cols: 80, Rows: 24},
	})
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	defer p.Close()

	if p.Pid() <= 0 {
		t.Fatalf("Pid() = %d, want > 0", p.Pid())
	}
	ch := startReader(p)
	collectUntil(t, ch, "dockmoor-pty-ok", 5*time.Second)

	code, waitErr := p.Wait()
	if waitErr != nil {
		t.Fatalf("Wait: %v", waitErr)
	}
	if code != 0 {
		t.Fatalf("exit code = %d, want 0", code)
	}
}

func TestInputAndResize(t *testing.T) {
	p, err := Start(Options{
		Path: "/bin/sh",
		Args: []string{"-i"},
		Size: Size{Cols: 80, Rows: 24},
	})
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	defer p.Close()

	ch := startReader(p)
	if _, err := p.Write([]byte("printf 'PTY_RESIZE_%s\\n' OK\n")); err != nil {
		t.Fatalf("Write: %v", err)
	}
	collectUntil(t, ch, "PTY_RESIZE_OK", 5*time.Second)

	if err := p.Resize(Size{Cols: 120, Rows: 40}); err != nil {
		t.Fatalf("Resize: %v", err)
	}
	if err := p.Resize(Size{}); !errors.Is(err, ErrInvalidOptions) {
		t.Fatalf("Resize(zero) error = %v, want ErrInvalidOptions", err)
	}

	// 调整尺寸后交互仍然可用。
	if _, err := p.Write([]byte("printf 'PTY_AFTER_%s\\n' RESIZE\n")); err != nil {
		t.Fatalf("Write after resize: %v", err)
	}
	collectUntil(t, ch, "PTY_AFTER_RESIZE", 5*time.Second)
}

func TestInvalidOptions(t *testing.T) {
	if _, err := Start(Options{Path: "sh", Size: Size{Cols: 80, Rows: 24}}); !errors.Is(err, ErrInvalidOptions) {
		t.Fatalf("relative path error = %v, want ErrInvalidOptions", err)
	}
	if _, err := Start(Options{Path: "/bin/sh", Size: Size{}}); !errors.Is(err, ErrInvalidOptions) {
		t.Fatalf("zero size error = %v, want ErrInvalidOptions", err)
	}
}

func TestKillReportsSignalExit(t *testing.T) {
	p, err := Start(Options{
		Path: "/bin/sh",
		Args: []string{"-i"},
		Size: Size{Cols: 80, Rows: 24},
	})
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	defer p.Close()

	if err := p.Kill(); err != nil {
		t.Fatalf("Kill: %v", err)
	}
	code, waitErr := p.Wait()
	if waitErr == nil {
		t.Fatalf("Wait error = nil, want exit error after kill")
	}
	if code != -1 {
		t.Fatalf("exit code = %d, want -1 for signal termination", code)
	}
}
