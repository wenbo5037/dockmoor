//go:build !windows

package platform

import (
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// shortTempDir 在 /tmp 下创建短路径临时目录，避免超过 Unix socket 路径上限。
func shortTempDir(t *testing.T) string {
	t.Helper()
	dir, err := os.MkdirTemp("/tmp", "dockmoor-test-")
	if err != nil {
		t.Fatalf("MkdirTemp: %v", err)
	}
	t.Cleanup(func() {
		_ = os.RemoveAll(dir)
	})
	return dir
}

func TestListenIPCCreatesPrivateSocket(t *testing.T) {
	path := filepath.Join(shortTempDir(t), "core.sock")
	ln, err := ListenIPC(path)
	if err != nil {
		t.Fatalf("ListenIPC() error: %v", err)
	}
	defer ln.Close()

	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("stat socket: %v", err)
	}
	if info.Mode()&os.ModeSocket == 0 {
		t.Fatalf("%s is not a socket (mode %v)", path, info.Mode())
	}
	if got := info.Mode().Perm(); got != FilePerm {
		t.Fatalf("socket permissions = %#o, want %#o", got, FilePerm)
	}
}

func TestListenIPCRejectsRelativePath(t *testing.T) {
	if _, err := ListenIPC("core.sock"); err == nil {
		t.Fatal("ListenIPC(relative) returned nil error, want error")
	}
}

func TestListenIPCRejectsTooLongPath(t *testing.T) {
	path := "/" + strings.Repeat("a", maxUnixSocketPath)
	if _, err := ListenIPC(path); err == nil {
		t.Fatal("ListenIPC(too long) returned nil error, want error")
	}
}

func TestListenIPCRejectsSecondListener(t *testing.T) {
	path := filepath.Join(shortTempDir(t), "core.sock")
	ln, err := ListenIPC(path)
	if err != nil {
		t.Fatalf("first ListenIPC() error: %v", err)
	}
	defer ln.Close()

	if ln2, err := ListenIPC(path); err == nil {
		ln2.Close()
		t.Fatal("second ListenIPC() on active socket returned nil error, want error")
	}
}

func TestListenIPCRemovesStaleSocket(t *testing.T) {
	path := filepath.Join(shortTempDir(t), "core.sock")

	stale, err := net.Listen("unix", path)
	if err != nil {
		t.Fatalf("net.Listen: %v", err)
	}
	stale.(*net.UnixListener).SetUnlinkOnClose(false)
	if err := stale.Close(); err != nil {
		t.Fatalf("close stale listener: %v", err)
	}
	if _, err := os.Lstat(path); err != nil {
		t.Fatalf("stale socket file should exist: %v", err)
	}

	ln, err := ListenIPC(path)
	if err != nil {
		t.Fatalf("ListenIPC() over stale socket error: %v", err)
	}
	defer ln.Close()
}

func TestListenIPCRejectsRegularFile(t *testing.T) {
	path := filepath.Join(shortTempDir(t), "core.sock")
	if err := os.WriteFile(path, []byte("user data"), 0o600); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}

	if ln, err := ListenIPC(path); err == nil {
		ln.Close()
		t.Fatal("ListenIPC() over regular file returned nil error, want error")
	}
	content, err := os.ReadFile(path)
	if err != nil || string(content) != "user data" {
		t.Fatalf("regular file was modified: content=%q err=%v", content, err)
	}
}

func TestPeerUIDMatchesCurrentUser(t *testing.T) {
	path := filepath.Join(shortTempDir(t), "core.sock")
	ln, err := ListenIPC(path)
	if err != nil {
		t.Fatalf("ListenIPC() error: %v", err)
	}
	defer ln.Close()

	accepted := make(chan net.Conn, 1)
	go func() {
		conn, acceptErr := ln.Accept()
		if acceptErr == nil {
			accepted <- conn
		}
	}()

	clientConn, err := net.Dial("unix", path)
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	defer clientConn.Close()

	serverConn := <-accepted
	defer serverConn.Close()

	uid, err := PeerUID(serverConn)
	if err != nil {
		t.Fatalf("PeerUID() error: %v", err)
	}
	if want := uint32(os.Getuid()); uid != want {
		t.Fatalf("PeerUID() = %d, want %d", uid, want)
	}
}

func TestPeerUIDRejectsNonUnixConn(t *testing.T) {
	a, b := net.Pipe()
	defer a.Close()
	defer b.Close()
	if _, err := PeerUID(a); err == nil {
		t.Fatal("PeerUID(net.Pipe) returned nil error, want error")
	}
}
