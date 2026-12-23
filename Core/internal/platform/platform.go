// Package platform 收口所有与操作系统相关的差异：应用数据目录、运行时目录、
// 私有文件权限、系统 OpenSSH 路径等。
//
// 业务代码只能通过本包获取平台能力，不得在其它包散落 macOS-only 或
// Windows-only 的路径与 API，保证 Go 内核可以平移到 Windows / Linux。
package platform

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
)

const (
	// AppName 是应用名，也是应用数据目录名。
	AppName = "Dockmoor"

	// DirPerm 是应用数据目录、run 目录的固定权限：仅当前用户可读、写、进入。
	DirPerm os.FileMode = 0o700

	// FilePerm 是数据库、日志、IPC socket 等私有文件的固定权限：仅当前用户可读写。
	FilePerm os.FileMode = 0o600
)

// Platform 抽象平台差异。业务代码依赖该接口，测试可注入替身。
type Platform interface {
	// Name 返回 GOOS 风格平台名："darwin"、"linux"、"windows"。
	Name() string
	// AppSupportDir 返回应用数据目录（仅解析路径，不创建）。
	// 例如 macOS 为 ~/Library/Application Support/Dockmoor。
	AppSupportDir() (string, error)
	// RunDir 返回 IPC socket 所在目录：<AppSupportDir>/run（仅解析路径，不创建）。
	RunDir() (string, error)
	// ControlMasterDir 返回 ControlMaster mux socket 所在目录：
	// <AppSupportDir>/ctl（仅解析路径，不创建）。
	ControlMasterDir() (string, error)
	// DatabasePath 返回主机库 SQLite 文件路径：<AppSupportDir>/hosts.db（仅解析路径，不创建）。
	DatabasePath() (string, error)
	// SSHPath 返回系统 OpenSSH 客户端可执行文件的绝对路径，
	// 并校验该路径存在且为可执行文件。
	SSHPath() (string, error)
	// SecurityPath 返回系统钥匙串命令行工具（macOS /usr/bin/security）的绝对路径，
	// 并校验该路径存在且为可执行文件；不支持系统钥匙串的平台返回错误。
	SecurityPath() (string, error)
	// SSHConfigPath 返回用户 OpenSSH 配置文件的默认绝对路径
	// （Unix: ~/.ssh/config；Windows: %USERPROFILE%\.ssh\config）。
	// 仅解析路径，不创建、不读取、不修改该文件。
	SSHConfigPath() (string, error)
	// AskpassPath 返回随 App 打包的 askpass 辅助程序绝对路径，
	// 并校验其存在且可执行（App 包内位于 Contents/Helpers/dockmoor-askpass）。
	AskpassPath() (string, error)
	// RDPHelperPath 返回随 App 打包的 RDP helper 绝对路径，
	// 并校验其存在且可执行（App 包内位于 Contents/Helpers/DockmoorRDPHelper）。
	// RDP helper 是独立进程，主 App 与 Go 内核都不直接链接 FreeRDP。
	RDPHelperPath() (string, error)
	// VNCHelperPath 返回随 App 打包的 VNC helper 绝对路径，
	// 并校验其存在且可执行（App 包内位于 Contents/Helpers/DockmoorVNCHelper）。
	// VNC helper 是独立进程，主 App 与 Go 内核都不直接链接 LibVNCServer。
	VNCHelperPath() (string, error)
	// ShellPath 返回本地终端默认 shell 的绝对路径，
	// 并校验该路径存在且为可执行文件。
	ShellPath() (string, error)
}

// System 返回当前操作系统的 Platform 实现。
func System() Platform {
	return systemPlatform{}
}

type systemPlatform struct{}

// AppSupportDir 通过 os.UserConfigDir 解析各平台的用户配置根目录：
// macOS: ~/Library/Application Support，Linux: $XDG_CONFIG_HOME 或 ~/.config，
// Windows: %AppData%。在其下固定使用 Dockmoor 作为应用目录。
func (systemPlatform) AppSupportDir() (string, error) {
	base, err := os.UserConfigDir()
	if err != nil {
		return "", fmt.Errorf("platform: resolve user config dir: %w", err)
	}
	if !filepath.IsAbs(base) {
		return "", fmt.Errorf("platform: user config dir is not absolute: %q", base)
	}
	return filepath.Join(base, AppName), nil
}

func (p systemPlatform) RunDir() (string, error) {
	dir, err := p.AppSupportDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "run"), nil
}

// ControlMasterDirName 是 ControlMaster mux socket 子目录名。
// 使用短目录名 ctl，为 macOS Unix socket 104 字节路径上限留出余量。
const ControlMasterDirName = "ctl"

func (p systemPlatform) ControlMasterDir() (string, error) {
	dir, err := p.AppSupportDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, ControlMasterDirName), nil
}

// DatabaseFileName 是主机库 SQLite 文件名。
const DatabaseFileName = "hosts.db"

func (p systemPlatform) DatabasePath() (string, error) {
	dir, err := p.AppSupportDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, DatabaseFileName), nil
}

// SSHConfigPath 返回当前用户默认 ssh_config 路径：<home>/.ssh/config。
// 不创建 .ssh 目录，也不检查配置文件是否存在。
func (systemPlatform) SSHConfigPath() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("platform: resolve home dir: %w", err)
	}
	if !filepath.IsAbs(home) {
		return "", fmt.Errorf("platform: home dir is not absolute: %q", home)
	}
	return filepath.Join(home, ".ssh", "config"), nil
}

// AskpassHelperName 是随 App 打包的 askpass 辅助程序名。
const AskpassHelperName = "dockmoor-askpass"

// RDPHelperName 是随 App 打包的 RDP helper 可执行文件名。
const RDPHelperName = "DockmoorRDPHelper"

// RDPHelperPath 返回可执行文件同级目录的 ../Helpers/DockmoorRDPHelper。
func (systemPlatform) RDPHelperPath() (string, error) {
	exe, err := os.Executable()
	if err != nil {
		return "", fmt.Errorf("platform: resolve executable path: %w", err)
	}
	name := RDPHelperName
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	return resolveExecutable(helperPathFromExecutable(exe, name))
}

// VNCHELPERName 是随 App 打包的 VNC helper 可执行文件名。
const VNCHELPERName = "DockmoorVNCHelper"

// VNCHelperPath 返回可执行文件同级目录的 ../Helpers/DockmoorVNCHelper。
func (systemPlatform) VNCHelperPath() (string, error) {
	exe, err := os.Executable()
	if err != nil {
		return "", fmt.Errorf("platform: resolve executable path: %w", err)
	}
	name := VNCHELPERName
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	return resolveExecutable(helperPathFromExecutable(exe, name))
}

// AskpassPath 返回可执行文件同级目录的 ../Helpers/dockmoor-askpass。
func (systemPlatform) AskpassPath() (string, error) {
	exe, err := os.Executable()
	if err != nil {
		return "", fmt.Errorf("platform: resolve executable path: %w", err)
	}
	name := AskpassHelperName
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	return resolveExecutable(helperPathFromExecutable(exe, name))
}

// helperPathFromExecutable 根据主程序路径推导 Helpers 目录中的辅助程序路径。
func helperPathFromExecutable(executablePath, helperName string) string {
	dir := filepath.Dir(executablePath)
	return filepath.Clean(filepath.Join(dir, "..", "Helpers", helperName))
}

// EnsurePrivateDir 确保 dir 存在且权限为 0700。
// 对已存在但权限更宽的目录会收紧权限，不受进程 umask 影响。
// 若最终路径本身是符号链接则拒绝，不跟随链接修改目标目录权限。
func EnsurePrivateDir(dir string) error {
	if dir == "" {
		return errors.New("platform: empty directory path")
	}
	if err := os.MkdirAll(dir, DirPerm); err != nil {
		return fmt.Errorf("platform: create directory %s: %w", dir, err)
	}
	info, err := os.Lstat(dir)
	if err != nil {
		return fmt.Errorf("platform: stat directory %s: %w", dir, err)
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return fmt.Errorf("platform: %s is a symbolic link, refusing private directory", dir)
	}
	if !info.IsDir() {
		return fmt.Errorf("platform: %s is not a directory", dir)
	}
	if err := chmodPrivateDirNoFollow(dir); err != nil {
		return err
	}
	return nil
}

// EnsurePrivateFile 确保 path 存在且权限为 0600。
// 文件不存在时以 0600 创建；已存在时保留内容并把权限收紧到 0600。
// 若 path 是符号链接或非普通文件则拒绝，避免跟随链接修改目标文件权限。
// Unix 上实际打开与 fchmod 均基于同一个 O_NOFOLLOW 文件描述符，消除
// 检查后到 chmod 前路径被替换为符号链接的同 UID TOCTOU 窗口。
func EnsurePrivateFile(path string) error {
	if path == "" {
		return errors.New("platform: empty file path")
	}
	if err := checkPrivateFileTarget(path); err != nil {
		return err
	}
	return writePrivateFileNoFollow(path)
}

func checkPrivateFileTarget(path string) error {
	info, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("platform: stat private file %s: %w", path, err)
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return fmt.Errorf("platform: %s is a symbolic link, refusing private file", path)
	}
	if !info.Mode().IsRegular() {
		return fmt.Errorf("platform: %s is not a regular file", path)
	}
	return nil
}

// resolveExecutable 校验 path 是绝对路径且指向一个可执行文件。
func resolveExecutable(path string) (string, error) {
	if !filepath.IsAbs(path) {
		return "", fmt.Errorf("platform: executable path must be absolute: %q", path)
	}
	info, err := os.Stat(path)
	if err != nil {
		return "", fmt.Errorf("platform: executable %s: %w", path, err)
	}
	if info.IsDir() || !isExecutable(info.Mode()) {
		return "", fmt.Errorf("platform: %s is not an executable file", path)
	}
	return path, nil
}
