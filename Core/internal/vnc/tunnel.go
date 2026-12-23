package vnc

import (
	"context"
	"errors"
	"fmt"
	"net"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"dockmoor/core/internal/forward"
	"dockmoor/core/internal/ssh"
)

const (
	// tunnelReadyTimeout 是等待 SSH 本地转发端口可用与远端通道建立的默认上限。
	tunnelReadyTimeout = 8 * time.Second
	maxRemoteHostBytes = 253
)

// Tunnel 是一条仅监听 127.0.0.1 的 SSH 本地端口转发。
// VNC helper 只允许连接该本地转发端口，绝不直接连接远端 VNC 主机。
type Tunnel interface {
	LocalPort() int
	Close() error
}

// TunnelOpener 建立一条 SSH 本地转发。生产实现使用系统 ssh（或已有 ControlMaster）；
// 单元测试可注入替身以验证 VNC 会话始终经过该接口并只把 127.0.0.1 端口交给 helper。
type TunnelOpener interface {
	Open(ctx context.Context, sshReq ssh.ResolveRequest, remoteHost string, remotePort int) (Tunnel, error)
}

// SecretTunnelOpener 是可选扩展：当 SSH 隧道需要已保存的 SSH 密码时使用。
// 生产实现 SSHTunnelOpener 支持该接口；未实现且提供密码时会显式失败，避免静默忽略凭据。
type SecretTunnelOpener interface {
	OpenWithSecret(ctx context.Context, sshReq ssh.ResolveRequest, remoteHost string, remotePort int, secret string) (Tunnel, error)
}

// HostKeyAwareTunnelOpener 是可选扩展：隧道建立前先通过 prompter 完成主机密钥校验
// （首次连接可由内核转发到 UI 确认）。生产实现 SSHTunnelOpener 支持该接口。
type HostKeyAwareTunnelOpener interface {
	OpenWithSecretAndPrompter(ctx context.Context, sshReq ssh.ResolveRequest, remoteHost string, remotePort int, secret string, prompter ssh.HostKeyPrompter) (Tunnel, error)
}

// SSHTunnelOpener 使用 internal/forward.Manager 为单个 VNC 会话建立独立本地转发。
// 每个隧道拥有自己的 Manager 实例，因此不会出现在面向用户的 forward.list 中，
// 也不会被用户误取消；会话关闭时一并撤销。
type SSHTunnelOpener struct {
	resolver *ssh.Resolver
	control  *ssh.ControlManager
}

// NewSSHTunnelOpener 创建 SSH 本地转发器；resolver 不能为空，control 可为 nil（降级为独立 ssh 进程）。
func NewSSHTunnelOpener(resolver *ssh.Resolver, control *ssh.ControlManager) (*SSHTunnelOpener, error) {
	if resolver == nil {
		return nil, errors.New("vnc: ssh resolver is required for VNC tunnel")
	}
	return &SSHTunnelOpener{resolver: resolver, control: control}, nil
}

// Open 为一次 VNC 会话建立 127.0.0.1:<free> -> remoteHost:remotePort 的 SSH 本地转发（无保存密码）。
func (o *SSHTunnelOpener) Open(ctx context.Context, sshReq ssh.ResolveRequest, remoteHost string, remotePort int) (Tunnel, error) {
	return o.OpenWithSecret(ctx, sshReq, remoteHost, remotePort, "")
}

// OpenWithSecret 在独立 SSH 进程回退时把已保存的 SSH 密码经 fd 3 askpass 注入；
// 复用到已有 ControlMaster 时密码会被 forward.Manager 忽略。
func (o *SSHTunnelOpener) OpenWithSecret(ctx context.Context, sshReq ssh.ResolveRequest, remoteHost string, remotePort int, secret string) (Tunnel, error) {
	return o.OpenWithSecretAndPrompter(ctx, sshReq, remoteHost, remotePort, secret, nil)
}

// OpenWithSecretAndPrompter 在建立独立 SSH 隧道前先执行主机密钥校验；
// prompter 为 nil 时仅依赖 StrictHostKeyChecking=yes（兼容旧调用方与测试）。
func (o *SSHTunnelOpener) OpenWithSecretAndPrompter(ctx context.Context, sshReq ssh.ResolveRequest, remoteHost string, remotePort int, secret string, prompter ssh.HostKeyPrompter) (Tunnel, error) {
	if o == nil || o.resolver == nil {
		return nil, errors.New("vnc: ssh resolver is not available")
	}
	if ctx == nil {
		ctx = context.Background()
	}
	sshReq.Target = strings.TrimSpace(sshReq.Target)
	if sshReq.Target == "" {
		return nil, errors.New("vnc: ssh target is required for tunnel")
	}
	host, port, err := normalizeRemoteTarget(remoteHost, remotePort)
	if err != nil {
		return nil, err
	}
	localPort, err := reserveLoopbackPort()
	if err != nil {
		return nil, err
	}

	mgr := forward.NewManager(o.resolver, o.control)
	info, err := mgr.CreateWithOptions(ctx, sshReq, forward.Spec{
		Kind:       forward.KindLocal,
		ListenHost: LoopbackHost,
		ListenPort: localPort,
		DestHost:   host,
		DestPort:   port,
	}, forward.CreateOptions{Secret: secret, HostKeyPrompter: prompter})
	if err != nil {
		mgr.Close()
		return nil, fmt.Errorf("vnc: open SSH tunnel: %w", err)
	}
	tun := &sshTunnel{mgr: mgr, id: info.ID, port: localPort}
	if err := tun.waitReady(ctx); err != nil {
		_ = tun.Close()
		return nil, err
	}
	return tun, nil
}

type sshTunnel struct {
	mgr    *forward.Manager
	id     string
	port   int
	once   sync.Once
	closeE error
}

func (t *sshTunnel) LocalPort() int { return t.port }

func (t *sshTunnel) Close() error {
	if t == nil {
		return nil
	}
	t.once.Do(func() {
		if t.mgr != nil {
			ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
			defer cancel()
			if err := t.mgr.Cancel(ctx, t.id); err != nil && !errors.Is(err, forward.ErrNotFound) {
				t.closeE = err
			}
			t.mgr.Close()
		}
	})
	return t.closeE
}

// waitReady 轮询本地转发端口与转发管理器状态：SSH 认证失败/进程退出会尽快返回错误，
// 端口可拨通后返回，确保 helper 启动时本地监听已就绪。
func (t *sshTunnel) waitReady(ctx context.Context) error {
	timeout := tunnelReadyTimeout
	if deadline, ok := ctx.Deadline(); ok {
		if remaining := time.Until(deadline); remaining > 0 && remaining < timeout {
			timeout = remaining
		}
	}
	waitCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	addr := net.JoinHostPort(LoopbackHost, strconv.Itoa(t.port))
	for {
		for _, info := range t.mgr.List() {
			if info.ID != t.id {
				continue
			}
			if info.State == forward.StateFailed {
				detail := strings.TrimSpace(info.Error)
				if detail == "" {
					detail = "SSH tunnel process exited"
				}
				return fmt.Errorf("vnc: SSH tunnel failed: %s", detail)
			}
		}
		conn, err := net.DialTimeout("tcp", addr, 150*time.Millisecond)
		if err == nil {
			_ = conn.Close()
			return nil
		}
		select {
		case <-waitCtx.Done():
			if ctx.Err() != nil {
				return fmt.Errorf("vnc: SSH tunnel cancelled: %w", ctx.Err())
			}
			return errors.New("vnc: SSH tunnel did not become ready in time")
		case <-time.After(25 * time.Millisecond):
		}
	}
}

// reserveLoopbackPort 预留一个 127.0.0.1 临时端口后立即释放，交给 ssh -L 绑定。
func reserveLoopbackPort() (int, error) {
	ln, err := net.Listen("tcp", LoopbackHost+":0")
	if err != nil {
		return 0, fmt.Errorf("vnc: reserve local tunnel port: %w", err)
	}
	port := ln.Addr().(*net.TCPAddr).Port
	if closeErr := ln.Close(); closeErr != nil {
		return 0, fmt.Errorf("vnc: close temporary tunnel listener: %w", closeErr)
	}
	if port < 1 || port > 65535 {
		return 0, errors.New("vnc: reserved local tunnel port is invalid")
	}
	return port, nil
}

// normalizeRemoteTarget 规范化 SSH 远端可达的 VNC 目标；remoteHost 为空时默认 SSH 主机自身。
func normalizeRemoteTarget(host string, port int) (string, int, error) {
	host = strings.TrimSpace(host)
	if host == "" {
		host = LoopbackHost
	}
	if port == 0 {
		port = DefaultPort
	}
	if err := validateRemoteHost(host); err != nil {
		return "", 0, err
	}
	if port < 1 || port > 65535 {
		return "", 0, fmt.Errorf("vnc: remote port %d is out of range", port)
	}
	return host, port, nil
}

func validateRemoteHost(host string) error {
	if host == "" {
		return errors.New("vnc: remote host is required")
	}
	if len(host) > maxRemoteHostBytes {
		return fmt.Errorf("vnc: remote host exceeds %d bytes", maxRemoteHostBytes)
	}
	if !utf8.ValidString(host) {
		return errors.New("vnc: remote host is not valid UTF-8")
	}
	if host[0] == '-' {
		return errors.New("vnc: remote host must not start with '-'")
	}
	if net.ParseIP(host) != nil {
		return nil
	}
	for _, r := range host {
		if r > unicode.MaxASCII {
			return errors.New("vnc: remote host must be an ASCII hostname or IP literal")
		}
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') ||
			r == '.' || r == '-' || r == '_' {
			continue
		}
		return errors.New("vnc: remote host contains forbidden characters")
	}
	return nil
}
