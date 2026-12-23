//go:build darwin

package platform

// sshBinaryPath 是 macOS 系统自带的 OpenSSH 客户端绝对路径。
const sshBinaryPath = "/usr/bin/ssh"

// securityBinaryPath 是 macOS 系统自带的钥匙串命令行工具绝对路径。
const securityBinaryPath = "/usr/bin/security"

// shellBinaryPath 是 macOS 默认登录 shell 的绝对路径（与 Terminal.app 默认一致）。
const shellBinaryPath = "/bin/zsh"

func (systemPlatform) Name() string {
	return "darwin"
}

// SSHPath 返回系统 OpenSSH 客户端 /usr/bin/ssh 的绝对路径。
func (systemPlatform) SSHPath() (string, error) {
	return resolveExecutable(sshBinaryPath)
}

// SecurityPath 返回 macOS 系统钥匙串工具 /usr/bin/security 的绝对路径。
func (systemPlatform) SecurityPath() (string, error) {
	return resolveExecutable(securityBinaryPath)
}

// ShellPath 返回 macOS 默认登录 shell /bin/zsh 的绝对路径。
func (systemPlatform) ShellPath() (string, error) {
	return resolveExecutable(shellBinaryPath)
}
