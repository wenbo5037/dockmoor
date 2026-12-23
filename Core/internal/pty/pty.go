// Package pty 提供伪终端（PTY）抽象。
//
// 业务代码（internal/session）只依赖本包导出的 PTY 接口；
// Unix 实现基于 github.com/creack/pty（pty_unix.go），
// Windows 侧在后续阶段以 ConPTY 实现同一接口（pty_windows.go）。
package pty

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
)

// Size 是终端窗口尺寸（字符列数与行数）。
type Size struct {
	Cols uint16
	Rows uint16
}

// Valid 报告尺寸是否在允许范围内。
func (s Size) Valid() bool {
	return s.Cols > 0 && s.Rows > 0
}

// Options 描述要启动的 PTY 子进程。
type Options struct {
	// Path 是可执行文件绝对路径（例如 /bin/zsh），不经过 shell 解析。
	Path string
	// Args 是参数数组。
	Args []string
	// Env 是完整环境变量列表（KEY=VALUE）。
	Env []string
	// Dir 是子进程工作目录；为空时继承当前进程工作目录。
	Dir string
	// ExtraFiles 是传给子进程的额外文件（Unix 上从 fd 3 开始编号）。
	// 仅 Unix 生效；用于 SSH askpass 等不经过 argv/env 传递凭据的场景。
	ExtraFiles []*os.File
	// Size 是初始终端尺寸。
	Size Size
}

// PTY 是一个已启动的伪终端会话。
type PTY interface {
	io.ReadWriteCloser
	// Resize 更新终端窗口尺寸（内核通过 TIOCSWINSZ 通知前台进程组）。
	Resize(size Size) error
	// Pid 返回子进程 PID。
	Pid() int
	// Kill 强制结束子进程。
	Kill() error
	// Wait 阻塞直到子进程退出，返回退出码；被信号终止时退出码为 -1。
	Wait() (exitCode int, err error)
}

// ErrInvalidOptions 表示启动参数不合法。
var ErrInvalidOptions = errors.New("pty: invalid options")

func validateOptions(opts Options) error {
	if opts.Path == "" || !filepath.IsAbs(opts.Path) {
		return fmt.Errorf("%w: executable path must be absolute: %q", ErrInvalidOptions, opts.Path)
	}
	if !opts.Size.Valid() {
		return fmt.Errorf("%w: invalid terminal size %dx%d", ErrInvalidOptions, opts.Size.Cols, opts.Size.Rows)
	}
	return nil
}
