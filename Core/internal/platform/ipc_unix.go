//go:build !windows

package platform

import (
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"time"
)

// maxUnixSocketPath 是 Unix domain socket 路径的安全上限：
// macOS sockaddr_un.sun_path 为 104 字节（含结尾 NUL），Linux 为 108 字节。
const maxUnixSocketPath = 103

// ListenIPC 在 path 上创建仅当前用户可访问的本地 Unix domain socket 监听（权限 0600）。
//
// 行为：
//   - path 必须是绝对路径，长度不超过 maxUnixSocketPath，父目录需由调用方提前用
//     EnsurePrivateDir 以 0700 准备好；
//   - 若已有进程正在 path 上监听，返回错误，不抢占；
//   - 若 path 上残留已失效的 socket 文件，删除后重新创建；
//   - 若 path 存在但不是 socket 文件，返回错误，不删除用户文件。
func ListenIPC(path string) (net.Listener, error) {
	if path == "" {
		return nil, errors.New("platform: empty ipc socket path")
	}
	if !filepath.IsAbs(path) {
		return nil, fmt.Errorf("platform: ipc socket path must be absolute: %q", path)
	}
	if len(path) > maxUnixSocketPath {
		return nil, fmt.Errorf("platform: ipc socket path too long (%d bytes, max %d): %q", len(path), maxUnixSocketPath, path)
	}

	// 已有活跃监听器：拒绝抢占。
	if conn, err := net.DialTimeout("unix", path, 200*time.Millisecond); err == nil {
		_ = conn.Close()
		return nil, fmt.Errorf("platform: ipc socket %s is already in use", path)
	}

	if info, err := os.Lstat(path); err == nil {
		if info.Mode()&os.ModeSocket == 0 {
			return nil, fmt.Errorf("platform: %s exists and is not a socket", path)
		}
		if err := os.Remove(path); err != nil {
			return nil, fmt.Errorf("platform: remove stale ipc socket %s: %w", path, err)
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return nil, fmt.Errorf("platform: stat ipc socket %s: %w", path, err)
	}

	ln, err := net.Listen("unix", path)
	if err != nil {
		return nil, fmt.Errorf("platform: listen ipc socket %s: %w", path, err)
	}
	if err := os.Chmod(path, FilePerm); err != nil {
		_ = ln.Close()
		_ = os.Remove(path)
		return nil, fmt.Errorf("platform: chmod ipc socket %s: %w", path, err)
	}
	return ln, nil
}

// PeerUID 返回已连接 Unix domain socket 对端的有效用户 ID（euid）。
// 对端不是 Unix socket 或系统调用失败时返回错误。
func PeerUID(conn net.Conn) (uint32, error) {
	unixConn, ok := conn.(*net.UnixConn)
	if !ok {
		return 0, fmt.Errorf("platform: peer uid requires unix socket, got %T", conn)
	}
	raw, err := unixConn.SyscallConn()
	if err != nil {
		return 0, fmt.Errorf("platform: peer uid syscall conn: %w", err)
	}
	var (
		uid     uint32
		sockErr error
	)
	if err := raw.Control(func(fd uintptr) {
		uid, sockErr = peerUIDFromFD(fd)
	}); err != nil {
		return 0, fmt.Errorf("platform: peer uid control: %w", err)
	}
	if sockErr != nil {
		return 0, sockErr
	}
	return uid, nil
}
