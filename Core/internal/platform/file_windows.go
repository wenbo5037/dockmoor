//go:build windows

package platform

import (
	"errors"
	"fmt"
	"os"
)

// writePrivateFileNoFollow 在 Windows 上回退为按路径打开后收紧权限；
// Windows 的符号链接/重解析点语义与 Unix 不同，最终路径检查由 checkPrivateFileTarget 完成。
func writePrivateFileNoFollow(path string) error {
	file, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY, FilePerm)
	if err != nil {
		return fmt.Errorf("platform: open private file %s: %w", path, err)
	}
	if err := file.Close(); err != nil {
		return fmt.Errorf("platform: close private file %s: %w", path, err)
	}
	if err := checkPrivateFileTarget(path); err != nil {
		return err
	}
	if err := os.Chmod(path, FilePerm); err != nil {
		return fmt.Errorf("platform: chmod file %s: %w", path, err)
	}
	return nil
}

func chmodPrivateDirNoFollow(dir string) error {
	if err := os.Chmod(dir, DirPerm); err != nil {
		return fmt.Errorf("platform: chmod directory %s: %w", dir, err)
	}
	return nil
}

// OpenPrivateFileNoFollow 在 Windows 上按路径打开并校验普通文件后写打开收紧权限；
// Windows 暂未使用等价于 Unix O_NOFOLLOW 的 reparse point 句柄加固。
func OpenPrivateFileNoFollow(path string, flag int, perm os.FileMode) (*os.File, error) {
	if path == "" {
		return nil, errors.New("platform: empty file path")
	}
	file, err := os.OpenFile(path, flag, perm)
	if err != nil {
		return nil, fmt.Errorf("platform: open private file %s: %w", path, err)
	}
	info, err := file.Stat()
	if err != nil {
		_ = file.Close()
		return nil, fmt.Errorf("platform: stat private file %s: %w", path, err)
	}
	if !info.Mode().IsRegular() {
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
