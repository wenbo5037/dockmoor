//go:build !windows

package pty

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"

	"github.com/creack/pty"
)

type unixPTY struct {
	ptmx *os.File
	cmd  *exec.Cmd

	exitCode int
	waitErr  error
	waitDone chan struct{}
}

// Start 在伪终端中启动子进程（会话首进程、控制终端由 creack/pty 设置）。
func Start(opts Options) (PTY, error) {
	if err := validateOptions(opts); err != nil {
		return nil, err
	}
	cmd := exec.Command(opts.Path, opts.Args...)
	cmd.Env = append([]string(nil), opts.Env...)
	cmd.Dir = opts.Dir
	if len(opts.ExtraFiles) > 0 {
		cmd.ExtraFiles = append([]*os.File(nil), opts.ExtraFiles...)
	}

	ptmx, err := pty.StartWithSize(cmd, &pty.Winsize{
		Rows: opts.Size.Rows,
		Cols: opts.Size.Cols,
	})
	if err != nil {
		return nil, fmt.Errorf("pty: start %s: %w", filepath.Base(opts.Path), err)
	}

	p := &unixPTY{
		ptmx:     ptmx,
		cmd:      cmd,
		waitDone: make(chan struct{}),
	}
	go p.wait()
	return p, nil
}

func (p *unixPTY) wait() {
	p.waitErr = p.cmd.Wait()
	if p.cmd.ProcessState != nil {
		p.exitCode = p.cmd.ProcessState.ExitCode()
	} else {
		p.exitCode = -1
	}
	close(p.waitDone)
}

func (p *unixPTY) Read(b []byte) (int, error) {
	return p.ptmx.Read(b)
}

func (p *unixPTY) Write(b []byte) (int, error) {
	return p.ptmx.Write(b)
}

func (p *unixPTY) Resize(size Size) error {
	if !size.Valid() {
		return fmt.Errorf("%w: invalid terminal size %dx%d", ErrInvalidOptions, size.Cols, size.Rows)
	}
	if err := pty.Setsize(p.ptmx, &pty.Winsize{Rows: size.Rows, Cols: size.Cols}); err != nil {
		return fmt.Errorf("pty: resize: %w", err)
	}
	return nil
}

func (p *unixPTY) Close() error {
	return p.ptmx.Close()
}

func (p *unixPTY) Pid() int {
	if p.cmd.Process == nil {
		return 0
	}
	return p.cmd.Process.Pid
}

func (p *unixPTY) Kill() error {
	if p.cmd.Process == nil {
		return nil
	}
	return p.cmd.Process.Kill()
}

func (p *unixPTY) Wait() (int, error) {
	<-p.waitDone
	return p.exitCode, p.waitErr
}
