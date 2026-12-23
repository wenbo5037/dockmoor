//go:build windows

package pty

import "errors"

// ErrUnsupported 表示当前平台尚未实现 PTY（Windows 将在后续阶段接入 ConPTY）。
var ErrUnsupported = errors.New("pty: not implemented on windows")

// Start 在 Windows 上暂不可用。
func Start(opts Options) (PTY, error) {
	if err := validateOptions(opts); err != nil {
		return nil, err
	}
	return nil, ErrUnsupported
}
