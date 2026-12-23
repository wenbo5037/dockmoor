//go:build linux

package platform

import (
	"fmt"

	"golang.org/x/sys/unix"
)

// peerUIDFromFD 通过 SO_PEERCRED 读取对端 ucred 中的有效 UID。
func peerUIDFromFD(fd uintptr) (uint32, error) {
	cred, err := unix.GetsockoptUcred(int(fd), unix.SOL_SOCKET, unix.SO_PEERCRED)
	if err != nil {
		return 0, fmt.Errorf("platform: get peer ucred: %w", err)
	}
	return cred.Uid, nil
}
