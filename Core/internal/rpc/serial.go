package rpc

// handleSerialList 枚举系统串口；仅返回端口名，不打开设备。
func (s *Server) handleSerialList(req Request) *Response {
	if s.serial == nil {
		return errorResponse(req.ID, CodeSerialFailed, "serial is not available")
	}
	names, err := s.serial.ListPorts()
	if err != nil {
		return errorResponse(req.ID, CodeSerialFailed, "failed to list serial ports: "+err.Error())
	}
	ports := make([]SerialPortInfo, 0, len(names))
	for _, name := range names {
		ports = append(ports, SerialPortInfo{Name: name})
	}
	return resultResponse(req.ID, SerialListResult{Ports: ports})
}
