//go:build windows

package forward

import (
	"fmt"
	"os/exec"
	"time"
)

func configureCommand(cmd *exec.Cmd) {}

func stopCommand(cmd *exec.Cmd, done <-chan struct{}, timeout time.Duration) error {
	if cmd == nil || cmd.Process == nil {
		return nil
	}
	select {
	case <-done:
		return nil
	default:
	}
	_ = cmd.Process.Kill()
	if waitDone(done, timeout) {
		return nil
	}
	return fmt.Errorf("forward: ssh process %d did not exit after Kill", cmd.Process.Pid)
}
