//go:build linux

package platform

import (
	"fmt"
	"os"
)

// sshBinaryPath 是 Linux 上系统 OpenSSH 客户端的默认绝对路径。
const sshBinaryPath = "/usr/bin/ssh"

// fallbackShellPaths 是 Linux 上本地终端 shell 的候选绝对路径。
var fallbackShellPaths = []string{"/bin/bash", "/bin/sh"}

func (systemPlatform) Name() string {
	return "linux"
}

// SSHPath 返回系统 OpenSSH 客户端 /usr/bin/ssh 的绝对路径。
func (systemPlatform) SSHPath() (string, error) {
	return resolveExecutable(sshBinaryPath)
}

// ShellPath 优先使用 $SHELL（当其是绝对路径且可执行时），
// 否则依次退回 /bin/bash、/bin/sh。
func (systemPlatform) ShellPath() (string, error) {
	var candidates []string
	if env := os.Getenv("SHELL"); env != "" {
		candidates = append(candidates, env)
	}
	candidates = append(candidates, fallbackShellPaths...)
	var lastErr error
	for _, candidate := range candidates {
		path, err := resolveExecutable(candidate)
		if err == nil {
			return path, nil
		}
		lastErr = err
	}
	return "", lastErr
}

// SecurityPath 在非 macOS 平台不可用。
func (systemPlatform) SecurityPath() (string, error) {
	return "", fmt.Errorf("platform: system keychain is not supported on linux")
}
