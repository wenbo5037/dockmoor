//go:build !windows

package forward

import (
	"fmt"
	"os/exec"
	"syscall"
	"time"
)

// configureCommand 让独立 ssh 进程成为独立进程组组长，取消时向整个进程组
// 发送信号，确保 ProxyCommand 等子进程一并退出。
func configureCommand(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
}

// stopCommand 先向进程组发送 SIGTERM，等待退出；超时后发送 SIGKILL。
// done 由 waitProcess 在 cmd.Wait 返回后关闭，保证进程已被回收（无僵尸）。
func stopCommand(cmd *exec.Cmd, done <-chan struct{}, timeout time.Duration) error {
	if cmd == nil || cmd.Process == nil {
		return nil
	}
	select {
	case <-done:
		return nil
	default:
	}
	pid := cmd.Process.Pid
	_ = syscall.Kill(-pid, syscall.SIGTERM)
	if waitDone(done, timeout) {
		return nil
	}
	_ = syscall.Kill(-pid, syscall.SIGKILL)
	if waitDone(done, timeout) {
		return nil
	}
	return fmt.Errorf("forward: ssh process %d did not exit after SIGKILL", pid)
}
