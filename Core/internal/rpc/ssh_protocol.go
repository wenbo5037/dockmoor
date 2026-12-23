package rpc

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
