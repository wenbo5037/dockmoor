//go:build windows

package platform

import "io/fs"

// isExecutable 在 Windows 上不依赖执行位，只要求是普通文件。
func isExecutable(mode fs.FileMode) bool {
	return mode.IsRegular()
}
