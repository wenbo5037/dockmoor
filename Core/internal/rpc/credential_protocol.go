package rpc

// CredentialStatusParams 是 credential.status 请求参数。
type CredentialStatusParams struct {
	HostID  int64  `json:"hostId"`
	Purpose string `json:"purpose,omitempty"`
}

// CredentialSetParams 是 credential.set 请求参数。
// password 只用于写入系统钥匙串，响应与日志都不会回显或保存它。
type CredentialSetParams struct {
	HostID   int64  `json:"hostId"`
	Purpose  string `json:"purpose,omitempty"`
	Password string `json:"password"`
}

// CredentialDeleteParams 是 credential.delete 请求参数。
type CredentialDeleteParams struct {
	HostID  int64  `json:"hostId"`
	Purpose string `json:"purpose,omitempty"`
}

// CredentialStatusResult 是 credential.* 响应结果（只返回是否已配置，不回传密码）。
type CredentialStatusResult struct {
	Configured bool   `json:"configured"`
	Purpose    string `json:"purpose"`
	Legacy     bool   `json:"legacy"`
}
