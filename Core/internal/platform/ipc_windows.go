//go:build windows

package platform

import (
	"errors"
	"net"
)

// ListenIPC 在 Windows 上暂未实现（后续阶段通过接口换成 Named Pipe）。
func ListenIPC(string) (net.Listener, error) {
	return nil, errors.New("platform: unix domain socket IPC is not supported on windows yet")
}

// PeerUID 在 Windows 上暂未实现（后续阶段通过 Named Pipe ACL 限制当前用户）。
func PeerUID(net.Conn) (uint32, error) {
	return 0, errors.New("platform: peer uid is not supported on windows yet")
}
