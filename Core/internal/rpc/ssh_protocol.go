package rpc

import "dockmoor/core/internal/session"

// SSHConfigPathParams 是 ssh.configPath 请求参数。
// configPath 省略时查询默认 ~/.ssh/config；显式传入时必须为绝对路径。
type SSHConfigPathParams struct {
	ConfigPath string `json:"configPath,omitempty"`
}

// SSHConfigPathResult 是 ssh.configPath 响应结果（只读检查，不创建/修改文件）。
type SSHConfigPathResult struct {
	Path   string `json:"path"`
	Exists bool   `json:"exists"`
}

// SSHResolveParams 是 ssh.resolve 请求参数。
// user / port 省略或为 0 时沿用 ssh config 中的生效值。
type SSHResolveParams struct {
	Target     string `json:"target"`
	User       string `json:"user,omitempty"`
	Port       int    `json:"port,omitempty"`
	ConfigPath string `json:"configPath,omitempty"`
}

// SSHResolveResult 是 ssh.resolve 响应结果：目标最终生效的连接参数。
type SSHResolveResult struct {
	Target       string `json:"target"`
	Hostname     string `json:"hostname"`
	User         string `json:"user"`
	Port         int    `json:"port"`
	ProxyJump    string `json:"proxyJump"`
	ProxyCommand string `json:"proxyCommand"`
}

// SSHHostKeyCheckParams 是 ssh.hostKeyCheck 请求参数。
// operation 标识发起预检的功能（当前支持 sftp / forward），会写入待确认请求供 UI 匹配。
type SSHHostKeyCheckParams struct {
	Target     string `json:"target"`
	User       string `json:"user,omitempty"`
	Port       int    `json:"port,omitempty"`
	ConfigPath string `json:"configPath,omitempty"`
	Operation  string `json:"operation"`
}

// SSHHostKeyCheckResult 是 ssh.hostKeyCheck / ssh.hostKeyCheckStatus 响应结果。
type SSHHostKeyCheckResult = session.HostKeyCheckInfo

// SSHHostKeyCheckStatusParams 是 ssh.hostKeyCheckStatus 请求参数。
type SSHHostKeyCheckStatusParams struct {
	JobID string `json:"jobId"`
}
