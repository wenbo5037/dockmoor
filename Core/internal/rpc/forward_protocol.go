package rpc

import "dockmoor/core/internal/forward"

// ForwardCreateParams 是 forward.create 请求参数。
// 连接参数 target/user/port/configPath 与 ssh.resolve / session.create(kind:ssh) 一致；
// 转发参数 listenHost 省略默认 127.0.0.1，destHost/destPort 仅 local/remote 使用。
type ForwardCreateParams struct {
	Kind       string `json:"kind"`
	Target     string `json:"target"`
	User       string `json:"user,omitempty"`
	Port       int    `json:"port,omitempty"`
	ConfigPath string `json:"configPath,omitempty"`
	// HostID 可选：指定时由内核从系统钥匙串读取该主机保存的密码，通过 fd 3 askpass
	// 注入独立 ssh 进程（复用 ControlMaster 时忽略）。密码不经过 RPC。
	HostID     int64  `json:"hostId,omitempty"`
	ListenHost string `json:"listenHost,omitempty"`
	ListenPort int    `json:"listenPort"`
	DestHost   string `json:"destHost,omitempty"`
	DestPort   int    `json:"destPort,omitempty"`
}

// ForwardListResult 是 forward.list 响应结果。
type ForwardListResult struct {
	Forwardings []forward.Info `json:"forwardings"`
}

// ForwardCancelParams 是 forward.cancel 请求参数。
type ForwardCancelParams struct {
	ID string `json:"id"`
}
