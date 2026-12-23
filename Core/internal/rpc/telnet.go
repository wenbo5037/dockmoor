package rpc

func (s *Server) telnetEnabledState() bool {
	s.telnetMu.Lock()
	defer s.telnetMu.Unlock()
	return s.telnetEnabled
}

// handleTelnetStatus 返回当前 daemon 运行期是否显式启用了 Telnet（默认关闭）。
func (s *Server) handleTelnetStatus(req Request) *Response {
	return resultResponse(req.ID, TelnetStatusResult{Enabled: s.telnetEnabledState()})
}

// handleTelnetSetEnabled 显式开启/关闭 Telnet。
// 开启必须携带 confirmInsecure=true；关闭始终允许且不中断已建立的会话。
func (s *Server) handleTelnetSetEnabled(req Request) *Response {
	var params TelnetSetEnabledParams
	if err := decodeParams(req.Params, &params); err != nil || params.Enabled == nil {
		return errorResponse(req.ID, CodeInvalidParams, "invalid telnet.setEnabled params: enabled is required")
	}
	enabled := *params.Enabled
	if enabled && !params.ConfirmInsecure {
		return errorResponse(req.ID, CodeInvalidParams, "confirmInsecure must be true to enable Telnet (plaintext protocol)")
	}
	s.telnetMu.Lock()
	s.telnetEnabled = enabled
	s.telnetMu.Unlock()
	return resultResponse(req.ID, TelnetStatusResult{Enabled: enabled})
}
