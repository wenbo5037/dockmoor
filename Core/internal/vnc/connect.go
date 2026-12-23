package vnc

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
)

const (
	// DefaultPort 是 VNC 默认端口（本机 SSH 隧道转发端口由调用方显式指定）。
	DefaultPort = 5900
	// DefaultConnectTimeout 未显式指定 context 截止时间时使用的连接超时。
	DefaultConnectTimeout = 20 * time.Second
	// LoopbackHost 是 VNC helper 唯一允许连接的目标地址。
	LoopbackHost = "127.0.0.1"
)

// ConnectConfig 描述一次 VNC 连接目标。安全约束：Host 必须是 127.0.0.1，
// 即经 SSH 本地端口转发后的 loopback 端口，helper 不会连接任何远端主机。
type ConnectConfig struct {
	Host string
	Port int
}

// Normalize 填充默认端口并返回规范化副本。
func (c ConnectConfig) Normalize() ConnectConfig {
	if c.Port == 0 {
		c.Port = DefaultPort
	}
	return c
}

// Validate 校验连接目标；错误信息不回显敏感内容。
func (c ConnectConfig) Validate() error {
	n := c.Normalize()
	if n.Host != LoopbackHost {
		return fmt.Errorf("vnc: host must be %s (local SSH forwarded port), got %q", LoopbackHost, n.Host)
	}
	if n.Port < 1 || n.Port > 65535 {
		return fmt.Errorf("vnc: port %d is out of range", n.Port)
	}
	return nil
}

// ConnectResult 是成功连接后 helper 上报的结果信息。
type ConnectResult struct {
	Width      int
	Height     int
	Security   string // "vnc-auth" 或 "none"
	ServerName string
}

// ConnectError 是 VNC 连接/断线失败的结构化信息，不包含密码。
type ConnectError struct {
	Code    string
	Message string
}

func (e *ConnectError) Error() string {
	if e == nil {
		return "vnc: connect failed"
	}
	if e.Message == "" {
		return "vnc: " + e.Code
	}
	return "vnc: " + e.Code + ": " + e.Message
}

func asConnectError(err error) *ConnectError {
	var ce *ConnectError
	if errors.As(err, &ce) {
		return ce
	}
	var he *helperError
	if errors.As(err, &he) {
		return &ConnectError{Code: he.Code, Message: he.Message}
	}
	return nil
}

// IsAuthenticationFailed 判断错误是否为 VNC 密码认证失败。
func IsAuthenticationFailed(err error) bool {
	var ce *ConnectError
	return errors.As(err, &ce) && ce.Code == "authentication_failed"
}

// IsPasswordRequired 判断错误是否为服务器要求密码但未提供密码。
func IsPasswordRequired(err error) bool {
	var ce *ConnectError
	return errors.As(err, &ce) && ce.Code == "password_required"
}

// IsConnectionLost 判断错误是否为已建立连接后的运行期断线。
func IsConnectionLost(err error) bool {
	var ce *ConnectError
	return errors.As(err, &ce) && ce.Code == "disconnected"
}

// IsResolutionMismatch 判断错误是否为服务器分辨率与 helper 帧环不一致。
func IsResolutionMismatch(err error) bool {
	var ce *ConnectError
	return errors.As(err, &ce) && ce.Code == "resolution_mismatch"
}

type connectCommand struct {
	Cmd  string `json:"cmd"`
	ID   int    `json:"id"`
	Host string `json:"host"`
	Port int    `json:"port"`
}

// Connect 发起 VNC 连接并等待认证与初始帧请求结果。
// 安全约束：只允许 127.0.0.1；密码来自 StartHelper 的 fd 3 secret 通道，不在此结构中。
// helper 每次启动只支持一次连接尝试；失败或断线后调用方应 Close 并重新 StartHelper。
func (p *HelperProcess) Connect(ctx context.Context, cfg ConnectConfig) (ConnectResult, error) {
	cfg = cfg.Normalize()
	if err := cfg.Validate(); err != nil {
		return ConnectResult{}, err
	}
	if ctx == nil {
		ctx = context.Background()
	}
	var cancel context.CancelFunc
	if _, ok := ctx.Deadline(); !ok {
		ctx, cancel = context.WithTimeout(ctx, DefaultConnectTimeout)
		defer cancel()
	}
	deadline, _ := ctx.Deadline()

	p.mu.Lock()
	defer p.mu.Unlock()
	if p.closed || p.broken {
		return ConnectResult{}, errors.New("vnc: helper is not running")
	}
	if p.connectUsed {
		return ConnectResult{}, errors.New("vnc: helper only supports one connection attempt")
	}
	// 先确认控制通道仍响应，再发出唯一的 connect 命令。
	if _, err := p.commandLocked("ping"); err != nil {
		p.broken = true
		return ConnectResult{}, fmt.Errorf("vnc: helper not ready for connect: %w", err)
	}
	p.connectUsed = true

	p.nextID++
	cmd := connectCommand{
		Cmd:  "connect",
		ID:   p.nextID,
		Host: cfg.Host,
		Port: cfg.Port,
	}
	data, err := json.Marshal(cmd)
	if err != nil {
		p.broken = true
		return ConnectResult{}, fmt.Errorf("vnc: encode helper connect: %w", err)
	}
	timeout := time.Until(deadline)
	if timeout <= 0 {
		p.broken = true
		if ctx.Err() != nil {
			return ConnectResult{}, ctx.Err()
		}
		return ConnectResult{}, context.DeadlineExceeded
	}
	reply, err := p.sendJSONLocked(cmd.ID, data, "connected", timeout)
	if err != nil {
		if ce := asConnectError(err); ce != nil {
			return ConnectResult{}, ce
		}
		if ctxErr := ctx.Err(); ctxErr != nil {
			p.broken = true
			return ConnectResult{}, ctxErr
		}
		p.broken = true
		return ConnectResult{}, err
	}
	if reply.Width <= 0 || reply.Height <= 0 {
		p.broken = true
		return ConnectResult{}, errors.New("vnc: helper connected reply missing framebuffer size")
	}
	if reply.Security != "vnc-auth" && reply.Security != "none" {
		p.broken = true
		return ConnectResult{}, fmt.Errorf("vnc: helper connected with unsupported security %q", reply.Security)
	}
	if ring := p.ring; ring != nil {
		spec := ring.Spec()
		if reply.Width != spec.Width || reply.Height != spec.Height {
			p.broken = true
			return ConnectResult{}, fmt.Errorf("vnc: helper connected framebuffer %dx%d, want ring %dx%d",
				reply.Width, reply.Height, spec.Width, spec.Height)
		}
	}
	return ConnectResult{
		Width:      reply.Width,
		Height:     reply.Height,
		Security:   reply.Security,
		ServerName: strings.TrimSpace(reply.ServerName),
	}, nil
}
