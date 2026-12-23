//go:build windows

package platform

import "fmt"

// sshBinaryPath 是 Windows 自带 OpenSSH 客户端的默认绝对路径。
const sshBinaryPath = `C:\Windows\System32\OpenSSH\ssh.exe`

// shellBinaryPath 是 Windows 默认命令解释器路径。
const shellBinaryPath = `C:\Windows\System32\cmd.exe`

func (systemPlatform) Name() string {
	return "windows"
}

// SSHPath 返回 Windows 自带 OpenSSH 客户端 ssh.exe 的绝对路径。
func (systemPlatform) SSHPath() (string, error) {
	return resolveExecutable(sshBinaryPath)
}

// ShellPath 返回 Windows 默认命令解释器的绝对路径。
func (systemPlatform) ShellPath() (string, error) {
	return resolveExecutable(shellBinaryPath)
}

// SecurityPath 在非 macOS 平台不可用。
func (systemPlatform) SecurityPath() (string, error) {
	return "", fmt.Errorf("platform: system keychain is not supported on windows")
}
