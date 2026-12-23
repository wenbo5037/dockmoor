//go:build linux

package serial

import (
	"fmt"

	"golang.org/x/sys/unix"
)

// applyFlowControl 在 Linux 上通过 termios 设置 RTS/CTS 或 XON/XOFF 流控。
func applyFlowControl(portPath, flow string) error {
	if flow == "none" {
		return nil
	}
	fd, err := unix.Open(portPath, unix.O_RDWR|unix.O_NOCTTY|unix.O_NONBLOCK, 0)
	if err != nil {
		return fmt.Errorf("serial: open %s for flow control: %w", portPath, err)
	}
	defer unix.Close(fd)

	termios, err := unix.IoctlGetTermios(fd, unix.TCGETS)
	if err != nil {
		return fmt.Errorf("serial: read termios: %w", err)
	}
	switch flow {
	case "rtscts":
		termios.Iflag &^= unix.IXON | unix.IXOFF
		termios.Cflag |= unix.CRTSCTS
	case "xonxoff":
		termios.Cflag &^= unix.CRTSCTS
		termios.Iflag |= unix.IXON | unix.IXOFF
	default:
		return fmt.Errorf("%w: %q", ErrInvalidConfig, flow)
	}
	if err := unix.IoctlSetTermios(fd, unix.TCSETS, termios); err != nil {
		return fmt.Errorf("serial: set termios flow control: %w", err)
	}
	return nil
}
