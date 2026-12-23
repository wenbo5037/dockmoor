//go:build darwin || linux

package vnc

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
)

func TestStartHelperRejectsBadInputs(t *testing.T) {
	t.Run("relative-path", func(t *testing.T) {
		if _, err := StartHelper("DockmoorRDPHelper", HelperOptions{}); err == nil {
			t.Fatal("StartHelper accepted relative helper path")
		}
	})

	t.Run("missing-helper", func(t *testing.T) {
		if _, err := StartHelper(filepath.Join(t.TempDir(), "missing"), HelperOptions{}); err == nil {
			t.Fatal("StartHelper accepted missing helper")
		}
	})

	t.Run("non-executable-helper", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "not-exec")
		if err := os.WriteFile(path, []byte("#!/bin/sh\n"), 0o600); err != nil {
			t.Fatalf("WriteFile: %v", err)
		}
		if _, err := StartHelper(path, HelperOptions{}); err == nil {
			t.Fatal("StartHelper accepted non-executable helper")
		}
	})

	t.Run("ring-dir-not-directory", func(t *testing.T) {
		dir := t.TempDir()
		file := filepath.Join(dir, "file")
		if err := os.WriteFile(file, []byte("x"), 0o600); err != nil {
			t.Fatalf("WriteFile: %v", err)
		}
		if _, err := StartHelper("/bin/echo", HelperOptions{RingDir: file}); err == nil {
			t.Fatal("StartHelper accepted non-directory ring dir")
		}
	})

	t.Run("invalid-frame-size", func(t *testing.T) {
		if _, err := StartHelper("/bin/echo", HelperOptions{Width: MaxWidth + 1}); err == nil {
			t.Fatal("StartHelper accepted oversized width")
		}
	})

	t.Run("missing-ring-dir", func(t *testing.T) {
		if _, err := StartHelper("/bin/echo", HelperOptions{RingDir: filepath.Join(t.TempDir(), "missing")}); err == nil {
			t.Fatal("StartHelper accepted missing ring dir")
		}
	})
}

func TestStartHelperRejectsBadPassword(t *testing.T) {
	t.Run("too-long", func(t *testing.T) {
		if _, err := StartHelper("/bin/echo", HelperOptions{Password: make([]byte, maxSecretBytes+1)}); err == nil {
			t.Fatal("StartHelper accepted oversized password")
		}
	})

	t.Run("nul-byte", func(t *testing.T) {
		if _, err := StartHelper("/bin/echo", HelperOptions{Password: []byte("a\x00b")}); err == nil {
			t.Fatal("StartHelper accepted NUL in password")
		}
	})
}

func TestHelperStartupErrorIsReported(t *testing.T) {
	script := filepath.Join(t.TempDir(), "fake-helper")
	content := "#!/bin/sh\n" +
		"printf '%s\\n' '{\"type\":\"error\",\"protocol\":1,\"ok\":false,\"code\":\"boom\",\"error\":\"fake failure\"}'\n" +
		"exit 1\n"
	if err := os.WriteFile(script, []byte(content), 0o700); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}
	_, err := StartHelper(script, HelperOptions{RingDir: t.TempDir(), Width: 320, Height: 200, Slots: 3})
	if err == nil {
		t.Fatal("StartHelper succeeded with failing helper, want error")
	}
	if !strings.Contains(err.Error(), "boom") || !strings.Contains(err.Error(), "fake failure") {
		t.Fatalf("error = %v, want startup code/message", err)
	}
}

func TestHelperHandshakeWithBuiltHelper(t *testing.T) {
	helperPath := os.Getenv("DOCKMOOR_VNC_HELPER")
	if helperPath == "" {
		t.Skip("DOCKMOOR_VNC_HELPER not set; build Helpers/VNCHelper and set path to run handshake test")
	}
	if _, err := os.Stat(helperPath); err != nil {
		t.Fatalf("DOCKMOOR_VNC_HELPER=%q: %v", helperPath, err)
	}

	ringDir := t.TempDir()
	proc, err := StartHelper(helperPath, HelperOptions{
		RingDir:  ringDir,
		Width:    320,
		Height:   200,
		Slots:    3,
		Password: []byte("vnc-test-secret"),
	})
	if err != nil {
		t.Fatalf("StartHelper: %v", err)
	}

	hello := proc.Hello()
	if hello.Protocol != ProtocolVersion {
		t.Fatalf("hello.Protocol = %d, want %d", hello.Protocol, ProtocolVersion)
	}
	if hello.HelperVersion == "" || hello.LibVNCClientVersion == "" {
		t.Fatalf("hello missing versions: %+v", hello)
	}
	if hello.PID == 0 || hello.PID != proc.PID() {
		t.Fatalf("hello.PID = %d, proc.PID() = %d", hello.PID, proc.PID())
	}
	if hello.Ring.Slots != 3 || hello.Ring.Width != 320 || hello.Ring.Height != 200 ||
		hello.Ring.Stride != 320*4 || hello.Ring.Format != RingFormatNameBGRA8888 {
		t.Fatalf("unexpected hello ring: %+v", hello.Ring)
	}
	if !filepath.IsAbs(hello.Ring.Path) || filepath.Dir(hello.Ring.Path) != ringDir {
		t.Fatalf("ring path %q not in ring dir %q", hello.Ring.Path, ringDir)
	}
	if _, err := os.Stat(hello.Ring.Path); !os.IsNotExist(err) {
		t.Fatalf("ring path still exists after handshake: %v", err)
	}

	ring := proc.Ring()
	if ring == nil {
		t.Fatal("proc.Ring() = nil")
	}
	if got := ring.Spec(); got != hello.Ring {
		t.Fatalf("ring.Spec() = %+v, want %+v", got, hello.Ring)
	}
	for i := 0; i < hello.Ring.Slots; i++ {
		meta, err := ring.SlotMeta(i)
		if err != nil {
			t.Fatalf("SlotMeta(%d): %v", i, err)
		}
		if meta.State != SlotStateFree || meta.Sequence != 0 {
			t.Fatalf("slot %d meta = %+v, want free/zero", i, meta)
		}
	}
	slotData, err := ring.SlotData(0)
	if err != nil {
		t.Fatalf("SlotData(0): %v", err)
	}
	if uint64(len(slotData)) != hello.Ring.SlotBytes {
		t.Fatalf("slot data len = %d, want %d", len(slotData), hello.Ring.SlotBytes)
	}
	copy(slotData[:4], []byte{0xAA, 0xBB, 0xCC, 0xDD})
	if err := ring.SetSlotMeta(0, SlotMeta{
		State:       SlotStateReady,
		Sequence:    1,
		DirtyX:      1,
		DirtyY:      2,
		DirtyWidth:  16,
		DirtyHeight: 8,
		TimestampNs: 99,
	}); err != nil {
		t.Fatalf("SetSlotMeta: %v", err)
	}
	meta, err := ring.SlotMeta(0)
	if err != nil {
		t.Fatalf("SlotMeta(0) after set: %v", err)
	}
	if meta.State != SlotStateReady || meta.Sequence != 1 || meta.DirtyWidth != 16 {
		t.Fatalf("slot 0 meta after set = %+v", meta)
	}

	if err := proc.Ping(); err != nil {
		t.Fatalf("Ping: %v", err)
	}
	if err := proc.Ping(); err != nil {
		t.Fatalf("second Ping: %v", err)
	}

	pid := proc.PID()
	if err := proc.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if err := proc.Close(); err != nil {
		t.Fatalf("second Close: %v", err)
	}
	if proc.Ring() != nil {
		t.Fatal("proc.Ring() after Close is not nil")
	}
	entries, err := os.ReadDir(ringDir)
	if err != nil {
		t.Fatalf("ReadDir ring dir: %v", err)
	}
	if len(entries) != 0 {
		t.Fatalf("ring dir has leftover entries: %v", entries)
	}
	if err := syscall.Kill(pid, 0); !errors.Is(err, syscall.ESRCH) {
		t.Fatalf("helper pid %d still alive after Close: kill(0) err = %v", pid, err)
	}
}
