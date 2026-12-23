//go:build darwin

package platform

import (
	"fmt"

	"golang.org/x/sys/unix"
)

// peerUIDFromFD 通过 LOCAL_PEERCRED 读取对端 xucred 中的有效 UID。
func peerUIDFromFD(fd uintptr) (uint32, error) {
	cred, err := unix.GetsockoptXucred(int(fd), unix.SOL_LOCAL, unix.LOCAL_PEERCRED)
	if err != nil {
		return 0, fmt.Errorf("platform: get peer xucred: %w", err)
	}
	return cred.Uid, nil
}
