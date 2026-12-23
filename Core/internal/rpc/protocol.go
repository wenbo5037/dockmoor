// Package rpc 实现 Dockmoor UI（App）与 Go 内核（dockmoord）之间的本地 IPC 协议。
//
// 控制消息：换行分隔的 JSON-RPC 2.0（每行一条 JSON 对象），单条消息有硬上限。
// 终端流等大流量数据：后续阶段使用带类型和长度的二进制帧，不走 JSON。
package rpc

import (
	"encoding/json"
	"fmt"

	"dockmoor/core/internal/session"
)

const (
	// ProtocolVersion 是控制协议的版本号，握手时双方必须一致。
	ProtocolVersion = 1

	// MaxControlMessageBytes 是单条控制消息（含换行）的硬上限：1 MiB。
	MaxControlMessageBytes = 1 << 20

	// SocketFileName 是 dockmoord 在 run 目录下监听的 socket 文件名。
	SocketFileName = "core.sock"
)

// JSON-RPC 2.0 标准错误码与 Dockmoor 扩展错误码。
const (
	CodeParseError                  = -32700
	CodeInvalidRequest              = -32600
	CodeMethodNotFound              = -32601
	CodeInvalidParams               = -32602
	CodeInternalError               = -32603
	CodeMessageTooLarge             = -32001
	CodeHandshakeRequired           = -32002
	CodeUnsupportedVersion          = -32003
	CodeSessionNotFound             = -32004
	CodeHostNotFound                = -32010
	CodeGroupNotFound               = -32011
	CodeTagNotFound                 = -32012
	CodeGroupExists                 = -32013
	CodeTagExists                   = -32014
	CodeSSHConfigNotFound           = -32020
	CodeSSHResolveFailed            = -32021
	CodeHostKeyRequestNotFound      = -32030
	CodeRDPCertRequestNotFound      = -32031
	CodeHostKeyConfirmationRequired = -32032
	CodeHostKeyRejected             = -32033
	CodeHostKeyChanged              = -32034
	CodeHostKeyVerificationFailed   = -32035
	CodeHostKeyCheckNotFound        = -32036
	CodeForwardNotFound             = -32040
	CodeForwardDuplicate            = -32041
	CodeSFTPNotFound                = -32050
	CodeSFTPFailed                  = -32051
	CodeSFTPTransferNotFound        = -32052
	CodeSFTPTargetExists            = -32053
	CodeSFTPTransferActive          = -32054
	CodeCredentialFailed            = -32060
	CodeSerialFailed                = -32070
	CodeRDPFailed                   = -32080
	CodeTelnetDisabled              = -32090
	CodeTelnetFailed                = -32091
	CodeVNCFailed                   = -32100
)

// 控制方法名。
const (
	MethodHandshake              = "handshake"
	MethodPing                   = "ping"
	MethodShutdown               = "shutdown"
	MethodSessionCreate          = "session.create"
	MethodSessionGet             = "session.get"
	MethodSessionResize          = "session.resize"
	MethodSessionClose           = "session.close"
	MethodSessionHostKeyPending  = "session.hostKeyPending"
	MethodSessionHostKeyDecision = "session.hostKeyDecision"
	MethodSessionRDPCertPending  = "session.rdpCertPending"
	MethodSessionRDPCertDecision = "session.rdpCertDecision"
	MethodSessionRDPFocus        = "session.rdpFocus"
	MethodGroupList              = "group.list"
	MethodGroupCreate            = "group.create"
	MethodGroupUpdate            = "group.update"
	MethodGroupDelete            = "group.delete"
	MethodTagList                = "tag.list"
	MethodTagCreate              = "tag.create"
	MethodTagUpdate              = "tag.update"
	MethodTagDelete              = "tag.delete"
	MethodHostList               = "host.list"
	MethodHostGet                = "host.get"
	MethodHostCreate             = "host.create"
	MethodHostUpdate             = "host.update"
	MethodHostDelete             = "host.delete"
	MethodHostMarkUsed           = "host.markUsed"
	MethodCredentialStatus       = "credential.status"
	MethodCredentialSet          = "credential.set"
	MethodCredentialDelete       = "credential.delete"
	MethodSerialList             = "serial.list"
	MethodTelnetStatus           = "telnet.status"
	MethodTelnetSetEnabled       = "telnet.setEnabled"
	MethodSSHConfigPath          = "ssh.configPath"
	MethodSSHResolve             = "ssh.resolve"
	MethodSSHHostKeyCheck        = "ssh.hostKeyCheck"
	MethodSSHHostKeyCheckStatus  = "ssh.hostKeyCheckStatus"
	MethodForwardCreate          = "forward.create"
	MethodForwardList            = "forward.list"
	MethodForwardCancel          = "forward.cancel"
	MethodSFTPOpen               = "sftp.open"
	MethodSFTPList               = "sftp.list"
	MethodSFTPClose              = "sftp.close"
	MethodSFTPDownload           = "sftp.download"
	MethodSFTPUpload             = "sftp.upload"
	MethodSFTPDownloadDir        = "sftp.downloadDir"
	MethodSFTPUploadDir          = "sftp.uploadDir"
	MethodSFTPTransfers          = "sftp.transfers"
	MethodSFTPTransferCancel     = "sftp.transferCancel"
	MethodSFTPTransferDismiss    = "sftp.transferDismiss"
	MethodSFTPTransferRetry      = "sftp.transferRetry"
	MethodSFTPMkdir              = "sftp.mkdir"
	MethodSFTPRename             = "sftp.rename"
	MethodSFTPRemove             = "sftp.remove"
)

// Request 是 JSON-RPC 2.0 请求对象。
type Request struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params,omitempty"`
}

// Response 是 JSON-RPC 2.0 响应对象（Result 与 Error 二选一）。
type Response struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Result  any             `json:"result,omitempty"`
	Error   *RPCError       `json:"error,omitempty"`
}

// RPCError 是 JSON-RPC 错误对象，同时实现 error 接口。
type RPCError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

func (e *RPCError) Error() string {
	return fmt.Sprintf("rpc error %d: %s", e.Code, e.Message)
}

// HandshakeParams 是 handshake 请求参数。
type HandshakeParams struct {
	ProtocolVersion int    `json:"protocolVersion"`
	Client          string `json:"client"`
	ClientVersion   string `json:"clientVersion"`
}

// HandshakeResult 是 handshake 响应结果。
type HandshakeResult struct {
	ProtocolVersion int    `json:"protocolVersion"`
	CoreVersion     string `json:"coreVersion"`
	Platform        string `json:"platform"`
	PID             int    `json:"pid"`
}

// PingResult 是 ping 响应结果。
type PingResult struct {
	Pong        bool   `json:"pong"`
	CoreVersion string `json:"coreVersion"`
	UptimeMs    int64  `json:"uptimeMs"`
}

// ShutdownResult 是 shutdown 响应结果。
type ShutdownResult struct {
	OK bool `json:"ok"`
}

// SessionCreateParams 是 session.create 请求参数。
// kind 省略时默认为 "local"（本地 PTY shell）；"ssh" 创建系统 ssh 子进程会话。
// cols/rows 为 0 时使用默认 80x24。
// ssh 会话使用 target（必填）/ user? / port? / configPath?，与 ssh.resolve 一致。
// hostId 可选：指定时由内核从系统钥匙串读取该主机保存的密码并通过 askpass 管道注入；
// 密码本身不经过 RPC。未保存密码或 hostId 省略时沿用 ssh 在 PTY 内交互提示。
// kind=vnc 时：target/user/port/configPath 描述 SSH 隧道主机；remoteHost（默认 127.0.0.1）/
// remotePort（默认 5900）是 SSH 主机侧可达的 VNC 目标；width/height（默认 1920x1080）必须
// 与 VNC 服务器 framebuffer 一致；hostId 保存的密码通过 helper fd 3 注入。
type SessionCreateParams struct {
	Kind       string `json:"kind,omitempty"`
	Cols       uint16 `json:"cols,omitempty"`
	Rows       uint16 `json:"rows,omitempty"`
	Target     string `json:"target,omitempty"`
	User       string `json:"user,omitempty"`
	Port       int    `json:"port,omitempty"`
	Domain     string `json:"domain,omitempty"`
	ConfigPath string `json:"configPath,omitempty"`
	HostID     int64  `json:"hostId,omitempty"`
	// kind=rdp 时的可选分辨率档位：仅接受 1920x1080（默认）或 3840x2160（4K）。
	// kind=vnc 时表示 helper 帧环与 VNC framebuffer 的像素尺寸。
	Width  int `json:"width,omitempty"`
	Height int `json:"height,omitempty"`
	// kind=vnc 时的远端 VNC 目标（经 SSH 隧道转发）；省略时分别为 127.0.0.1 与 5900。
	RemoteHost string `json:"remoteHost,omitempty"`
	RemotePort int    `json:"remotePort,omitempty"`

	// kind=serial 时使用的串口参数；SSH 的数值端口仍使用 Port。
	SerialPort  string `json:"serialPort,omitempty"`
	BaudRate    int    `json:"baudRate,omitempty"`
	DataBits    int    `json:"dataBits,omitempty"`
	Parity      string `json:"parity,omitempty"`
	StopBits    string `json:"stopBits,omitempty"`
	FlowControl string `json:"flowControl,omitempty"`
}

// SessionGetParams 是 session.get 请求参数。
type SessionGetParams struct {
	SessionID string `json:"sessionId"`
}

// SessionHostKeyPendingParams 是 session.hostKeyPending 请求参数；sessionId 可选，用于过滤。
type SessionHostKeyPendingParams struct {
	SessionID string `json:"sessionId,omitempty"`
}

// SessionHostKeyPendingResult 是 session.hostKeyPending 响应结果。
type SessionHostKeyPendingResult struct {
	Requests []session.PendingHostKey `json:"requests"`
}

// SessionHostKeyDecisionParams 是 session.hostKeyDecision 请求参数。
// accept 使用指针以区分“未提供”与 false，避免漏传参数被当作拒绝。
type SessionHostKeyDecisionParams struct {
	RequestID string `json:"requestId"`
	Accept    *bool  `json:"accept"`
}

// SessionRDPCertPendingParams 是 session.rdpCertPending 请求参数；sessionId 可选。
type SessionRDPCertPendingParams struct {
	SessionID string `json:"sessionId,omitempty"`
}

// SessionRDPCertPendingResult 是 session.rdpCertPending 响应结果。
type SessionRDPCertPendingResult struct {
	Requests []session.PendingRDPCertificate `json:"requests"`
}

// SessionRDPCertDecisionParams 是 session.rdpCertDecision 请求参数。
// accept 使用指针以区分“未提供”与 false。
type SessionRDPCertDecisionParams struct {
	SessionID string `json:"sessionId"`
	RequestID uint64 `json:"requestId"`
	Accept    *bool  `json:"accept"`
}

// SessionRDPFocusParams 是 session.rdpFocus 请求参数；focused 使用指针区分缺省与 false。
type SessionRDPFocusParams struct {
	SessionID string `json:"sessionId"`
	Focused   *bool  `json:"focused"`
}

// SessionResizeParams 是 session.resize 请求参数。
type SessionResizeParams struct {
	SessionID string `json:"sessionId"`
	Cols      uint16 `json:"cols"`
	Rows      uint16 `json:"rows"`
}

// SessionCloseParams 是 session.close 请求参数。
type SessionCloseParams struct {
	SessionID string `json:"sessionId"`
}

// OKResult 是只返回确认状态的通用结果（session.resize / session.close）。
type OKResult struct {
	OK bool `json:"ok"`
}
