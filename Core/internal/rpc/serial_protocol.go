package rpc

// SerialPortInfo 是 serial.list 返回的单个串口条目。
type SerialPortInfo struct {
	Name string `json:"name"`
}

// SerialListResult 是 serial.list 响应结果；无端口时 Ports 为空数组。
type SerialListResult struct {
	Ports []SerialPortInfo `json:"ports"`
}
