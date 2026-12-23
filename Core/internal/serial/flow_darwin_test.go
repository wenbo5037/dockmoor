//go:build darwin

package serial

import (
	"errors"
	"testing"

	creackpty "github.com/creack/pty"
	"golang.org/x/sys/unix"
)

func TestApplyFlowControlDarwinPTY(t *testing.T) {
	master, tty, err := creackpty.Open()
	if err != nil {
		t.Fatalf("pty.Open: %v", err)
	}
	defer master.Close()
	defer tty.Close()

	portPath := tty.Name()
	readTermios := func() *unix.Termios {
		t.Helper()
		tio, err := unix.IoctlGetTermios(int(tty.Fd()), unix.TIOCGETA)
		if err != nil {
			t.Fatalf("IoctlGetTermios: %v", err)
		}
		return tio
	}

	if err := applyFlowControl(portPath, "rtscts"); err != nil {
		t.Fatalf("apply rtscts: %v", err)
	}
	tio := readTermios()
	if tio.Cflag&unix.CRTSCTS == 0 {
		t.Fatalf("CRTSCTS not set after rtscts: Cflag=%#x", tio.Cflag)
	}
	if tio.Iflag&(unix.IXON|unix.IXOFF) != 0 {
		t.Fatalf("IXON/IXOFF still set after rtscts: Iflag=%#x", tio.Iflag)
	}

	if err := applyFlowControl(portPath, "xonxoff"); err != nil {
		t.Fatalf("apply xonxoff: %v", err)
	}
	tio = readTermios()
	if tio.Cflag&unix.CRTSCTS != 0 {
		t.Fatalf("CRTSCTS still set after xonxoff: Cflag=%#x", tio.Cflag)
	}
	if tio.Iflag&unix.IXON == 0 || tio.Iflag&unix.IXOFF == 0 {
		t.Fatalf("IXON/IXOFF not set after xonxoff: Iflag=%#x", tio.Iflag)
	}

	if err := applyFlowControl(portPath, "none"); err != nil {
		t.Fatalf("apply none: %v", err)
	}
	if err := applyFlowControl(portPath, "bad"); !errors.Is(err, ErrInvalidConfig) {
		t.Fatalf("apply bad error = %v, want ErrInvalidConfig", err)
	}
	if err := applyFlowControl("/dev/does-not-exist-dockmoor-flow", "rtscts"); err == nil {
		t.Fatal("apply on nonexistent path should fail")
	}
}
