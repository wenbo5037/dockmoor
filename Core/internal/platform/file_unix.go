//go:build !windows

package platform

import (
	"errors"
	"fmt"
	"os"

	"golang.org/x/sys/unix"
)

// writePrivateFileNoFollow 用 O_NOFOLLOW 打开（必要时创建）私有文件，
// 通过同一个 fd 完成 fstat 类型校验与 fchmod 0600，避免检查与改权限之间
// 路径被替换为符号链接或 FIFO。O_NONBLOCK 防止竞争窗口内被替换为 FIFO 时阻塞。
func writePrivateFileNoFollow(path string) error {
	flags := unix.O_CREAT | unix.O_WRONLY | unix.O_NOFOLLOW | unix.O_CLOEXEC | unix.O_NONBLOCK
	fd, err := unix.Open(path, flags, uint32(FilePerm))
	if err != nil {
		if errors.Is(err, unix.ELOOP) {
			return fmt.Errorf("platform: %s is a symbolic link, refusing private file", path)
		}
		return fmt.Errorf("platform: open private file %s: %w", path, err)
	}
	closeFD := true
	defer func() {
		if closeFD {
			_ = unix.Close(fd)
		}
	}()

	var st unix.Stat_t
	if err := unix.Fstat(fd, &st); err != nil {
		return fmt.Errorf("platform: stat private file %s: %w", path, err)
	}
	if uint32(st.Mode)&uint32(unix.S_IFMT) != uint32(unix.S_IFREG) {
		return fmt.Errorf("platform: %s is not a regular file", path)
	}
	if err := unix.Fchmod(fd, uint32(FilePerm)); err != nil {
		return fmt.Errorf("platform: chmod private file %s: %w", path, err)
	}
	if err := unix.Close(fd); err != nil {
		closeFD = false
		return fmt.Errorf("platform: close private file %s: %w", path, err)
	}
	closeFD = false
	return nil
}

// chmodPrivateDirNoFollow 用 O_NOFOLLOW|O_DIRECTORY 打开目录，
// 经同一个 fd 校验目录类型并 fchmod 0700，避免 Lstat 与 chmod 之间被替换为符号链接。
func chmodPrivateDirNoFollow(dir string) error {
	flags := unix.O_RDONLY | unix.O_DIRECTORY | unix.O_NOFOLLOW | unix.O_CLOEXEC
	fd, err := unix.Open(dir, flags, 0)
	if err != nil {
		if errors.Is(err, unix.ELOOP) {
			return fmt.Errorf("platform: %s is a symbolic link, refusing private directory", dir)
		}
		return fmt.Errorf("platform: open private directory %s: %w", dir, err)
	}
	defer func() { _ = unix.Close(fd) }()

	var st unix.Stat_t
	if err := unix.Fstat(fd, &st); err != nil {
		return fmt.Errorf("platform: stat private directory %s: %w", dir, err)
	}
	if uint32(st.Mode)&uint32(unix.S_IFMT) != uint32(unix.S_IFDIR) {
		return fmt.Errorf("platform: %s is not a directory", dir)
	}
	if err := unix.Fchmod(fd, uint32(DirPerm)); err != nil {
		return fmt.Errorf("platform: chmod directory %s: %w", dir, err)
	}
	return nil
}

// OpenPrivateFileNoFollow 以 O_NOFOLLOW 打开一个普通私有文件，供 SFTP 等模块
// 在打开后继续读写同一个 fd，避免路径在检查后被替换为符号链接。
// flag 使用 os.O_* 常量；写打开时会把权限收紧到 perm，只读打开不修改源文件权限。
func OpenPrivateFileNoFollow(path string, flag int, perm os.FileMode) (*os.File, error) {
	if path == "" {
		return nil, errors.New("platform: empty file path")
	}
	file, err := os.OpenFile(path, flag|unix.O_NOFOLLOW, perm)
	if err != nil {
		if errors.Is(err, unix.ELOOP) {
			return nil, fmt.Errorf("platform: %s is a symbolic link, refusing private file", path)
		}
		return nil, fmt.Errorf("platform: open private file %s: %w", path, err)
	}
	var st unix.Stat_t
	if err := unix.Fstat(int(file.Fd()), &st); err != nil {
		_ = file.Close()
		return nil, fmt.Errorf("platform: stat private file %s: %w", path, err)
	}
	if uint32(st.Mode)&uint32(unix.S_IFMT) != uint32(unix.S_IFREG) {
		_ = file.Close()
		return nil, fmt.Errorf("platform: %s is not a regular file", path)
	}
	if flag&(os.O_WRONLY|os.O_RDWR) != 0 {
		if err := file.Chmod(perm); err != nil {
			_ = file.Close()
			return nil, fmt.Errorf("platform: chmod private file %s: %w", path, err)
		}
	}
	return file, nil
}
