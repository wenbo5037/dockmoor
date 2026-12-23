package rpc

// TelnetStatusResult 是 telnet.status 响应结果。
type TelnetStatusResult struct {
	Enabled bool `json:"enabled"`
}

// TelnetSetEnabledParams 是 telnet.setEnabled 请求参数。
// Enabled 使用指针区分“未提供”与 false；启用时必须显式 confirmInsecure=true。
type TelnetSetEnabledParams struct {
	Enabled         *bool `json:"enabled"`
	ConfirmInsecure bool  `json:"confirmInsecure,omitempty"`
}
