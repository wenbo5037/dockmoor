//go:build !windows

package platform

import "io/fs"

// isExecutable 在类 Unix 平台上要求是普通文件且带有任一执行位。
func isExecutable(mode fs.FileMode) bool {
	return mode.IsRegular() && mode.Perm()&0o111 != 0
}
