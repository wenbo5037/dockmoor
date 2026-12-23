package rdp

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"
)

const (
	// DefaultPort 是 RDP 默认端口。
	DefaultPort = 3389
	// DefaultConnectTimeout 未显式指定 context 截止时间时使用的连接超时。
	DefaultConnectTimeout = 30 * time.Second
	maxSecretBytes        = 1024
	maxConnectHostBytes   = 255
	maxConnectUserBytes   = 256
)

// 这些 SelectedProtocol 值与 MS-RDPBCGR 一致。允许 NLA（HYBRID/HYBRID_EX）与 TLS（SSL），
// 永远拒绝旧式 RDP Security（0）以及非预期的协议值。
const (
	ProtocolRDP    = 0
	ProtocolTLS    = 1
	ProtocolNLA    = 2
	ProtocolRDSTLS = 4
	ProtocolNLAEx  = 8
)

// ConnectConfig 描述一次 RDP 连接目标与凭据中的用户名部分；密码不在此结构中。
type ConnectConfig struct {
	Host     string
	Port     int
	Username string
	Domain   string
}

// Normalize 填充默认端口并返回规范化副本。
func (c ConnectConfig) Normalize() ConnectConfig {
	if c.Port == 0 {
		c.Port = DefaultPort
	}
	return c
}

// Validate 校验连接参数；错误信息不包含密码。
func (c ConnectConfig) Validate() error {
	n := c.Normalize()
	if n.Host == "" || len(n.Host) > maxConnectHostBytes {
		return fmt.Errorf("rdp: host must be 1..%d bytes", maxConnectHostBytes)
	}
	if !validConnectField(n.Host, true) {
		return errors.New("rdp: host contains unsupported characters")
	}
	if n.Port < 1 || n.Port > 65535 {
		return fmt.Errorf("rdp: port %d is out of range", n.Port)
	}
	if n.Username == "" || len(n.Username) > maxConnectUserBytes {
		return fmt.Errorf("rdp: username must be 1..%d bytes", maxConnectUserBytes)
	}
	if !validConnectField(n.Username, false) {
		return errors.New("rdp: username contains unsupported characters")
	}
	if len(n.Domain) > maxConnectUserBytes || !validConnectField(n.Domain, false) {
		return errors.New("rdp: domain contains unsupported characters or is too long")
	}
	return nil
}

func validConnectField(value string, allowColon bool) bool {
	for i := 0; i < len(value); i++ {
		b := value[i]
		if b < 0x21 || b > 0x7e || b == '"' || b == '\\' {
			return false
		}
		if !allowColon && b == ':' {
			return false
		}
		if allowColon {
			switch {
			case b >= 'a' && b <= 'z', b >= 'A' && b <= 'Z', b >= '0' && b <= '9':
			case b == '.', b == '-', b == '_', b == ':':
			default:
				return false
			}
		} else {
			switch {
			case b >= 'a' && b <= 'z', b >= 'A' && b <= 'Z', b >= '0' && b <= '9':
			case b == '.', b == '-', b == '_', b == '@', b == '+':
			default:
				return false
			}
		}
	}
	return true
}

// CertificateInfo 是 helper 上报的服务器证书信息，用于 UI 确认。
type CertificateInfo struct {
	RequestID      uint64
	Host           string
	Port           int
	CommonName     string
	Subject        string
	Issuer         string
	Fingerprint    string
	Flags          uint32
	Changed        bool
	HostMismatch   bool
	Legacy         bool
	OldSubject     string
	OldIssuer      string
	OldFingerprint string
}

// CertificateVerifier 必须由调用方提供；返回 true 仅对本次会话接受证书，返回 false 拒绝。
// 返回错误时连接会被中止并由调用方关闭 helper。实现可以阻塞等待 UI 用户确认。
type CertificateVerifier func(ctx context.Context, info CertificateInfo) (bool, error)

// ConnectResult 是成功连接后 helper 上报的结果信息。
type ConnectResult struct {
	Host       string
	Port       int
	Protocol   int
	Security   string
	Width      int
	Height     int
	ColorDepth int
}

// ConnectError 是 helper 返回的结构化连接失败信息，不包含密码。
type ConnectError struct {
	Code              string
	Message           string
	LastError         uint32
	LastErrorName     string
	LastErrorString   string
	LastErrorCategory string
}

func (e *ConnectError) Error() string {
	if e == nil {
		return "rdp: connect failed"
	}
	parts := []string{"rdp: " + e.Code}
	if e.Message != "" {
		parts = append(parts, e.Message)
	}
	if e.LastErrorName != "" {
		parts = append(parts, e.LastErrorName)
	}
	return strings.Join(parts, ": ")
}

// IsCertificateRejected 判断错误是否为用户拒绝服务器证书。
func IsCertificateRejected(err error) bool {
	var ce *ConnectError
	return errors.As(err, &ce) && ce.Code == "certificate_rejected"
}

// IsInsecureSecurityRejected 判断错误是否因服务器只提供旧式 RDP Security 而被拒绝。
func IsInsecureSecurityRejected(err error) bool {
	var ce *ConnectError
	return errors.As(err, &ce) &&
		(ce.Code == "insecure_security_rejected" || ce.Code == "security_negotiation_failed")
}

type connectCommand struct {
	Cmd      string `json:"cmd"`
	ID       int    `json:"id"`
	Host     string `json:"host"`
	Port     int    `json:"port"`
	Username string `json:"username"`
	Domain   string `json:"domain"`
}

type certDecisionCommand struct {
	Cmd       string `json:"cmd"`
	ID        int    `json:"id"`
	RequestID uint64 `json:"requestId"`
	Accept    bool   `json:"accept"`
}

type helperCertificateEvent struct {
	RequestID      uint64 `json:"requestId"`
	Host           string `json:"host"`
	Port           int    `json:"port"`
	CommonName     string `json:"commonName"`
	Subject        string `json:"subject"`
	Issuer         string `json:"issuer"`
	Fingerprint    string `json:"fingerprint"`
	Flags          uint32 `json:"flags"`
	Changed        bool   `json:"changed"`
	HostMismatch   bool   `json:"hostMismatch"`
	Legacy         bool   `json:"legacy"`
	OldSubject     string `json:"oldSubject"`
	OldIssuer      string `json:"oldIssuer"`
	OldFingerprint string `json:"oldFingerprint"`
}

type helperConnectedEvent struct {
	Host         string `json:"host"`
	Port         int    `json:"port"`
	Protocol     int    `json:"protocol"`
	ProtocolName string `json:"protocolName"`
	Width        int    `json:"width"`
	Height       int    `json:"height"`
	ColorDepth   int    `json:"colorDepth"`
}

type helperConnectFailedEvent struct {
	Code              string `json:"code"`
	Error             string `json:"error"`
	LastError         uint32 `json:"lastError"`
	LastErrorName     string `json:"lastErrorName"`
	LastErrorString   string `json:"lastErrorString"`
	LastErrorCategory string `json:"lastErrorCategory"`
}

type helperEventEnvelope struct {
	Type  string `json:"type"`
	ID    int    `json:"id"`
	Code  string `json:"code"`
	Error string `json:"error"`
}

// Connect 发起 RDP 连接并等待服务器证书确认与连接结果。
// helper 只支持一次连接尝试；失败后调用方应 Close 并重新 StartHelper。
func (p *HelperProcess) Connect(ctx context.Context, cfg ConnectConfig, verify CertificateVerifier) (ConnectResult, error) {
	cfg = cfg.Normalize()
	if err := cfg.Validate(); err != nil {
		return ConnectResult{}, err
	}
	if verify == nil {
		return ConnectResult{}, errors.New("rdp: certificate verifier is required")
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
		return ConnectResult{}, errors.New("rdp: helper is not running")
	}
	if p.connectUsed {
		return ConnectResult{}, errors.New("rdp: helper only supports one connection attempt")
	}
	if _, err := p.commandLocked("ping", false); err != nil {
		p.broken = true
		return ConnectResult{}, fmt.Errorf("rdp: helper not ready for connect: %w", err)
	}

	p.nextID++
	cmd := connectCommand{
		Cmd:      "connect",
		ID:       p.nextID,
		Host:     cfg.Host,
		Port:     cfg.Port,
		Username: cfg.Username,
		Domain:   cfg.Domain,
	}
	if err := p.writeCommandValueLocked(cmd); err != nil {
		p.broken = true
		return ConnectResult{}, err
	}
	p.connectUsed = true

	line, err := p.waitConnectLineLocked(ctx, deadline)
	if err != nil {
		p.broken = true
		return ConnectResult{}, err
	}
	var ack helperEventEnvelope
	if err := json.Unmarshal(line, &ack); err != nil {
		p.broken = true
		return ConnectResult{}, fmt.Errorf("rdp: decode helper connect ack: %w", err)
	}
	if ack.Type != "accepted" || ack.ID != cmd.ID {
		p.broken = true
		if ack.Type == "error" {
			return ConnectResult{}, &ConnectError{Code: ack.Code, Message: ack.Error}
		}
		return ConnectResult{}, fmt.Errorf("rdp: helper connect reply type %q, want accepted", ack.Type)
	}

	for {
		line, err := p.waitConnectLineLocked(ctx, deadline)
		if err != nil {
			p.broken = true
			return ConnectResult{}, err
		}
		var env helperEventEnvelope
		if err := json.Unmarshal(line, &env); err != nil {
			p.broken = true
			return ConnectResult{}, fmt.Errorf("rdp: decode helper connect event: %w", err)
		}
		switch env.Type {
		case "certificate":
			var ev helperCertificateEvent
			if err := json.Unmarshal(line, &ev); err != nil {
				p.broken = true
				return ConnectResult{}, fmt.Errorf("rdp: decode helper certificate event: %w", err)
			}
			info := CertificateInfo{
				RequestID:      ev.RequestID,
				Host:           ev.Host,
				Port:           ev.Port,
				CommonName:     ev.CommonName,
				Subject:        ev.Subject,
				Issuer:         ev.Issuer,
				Fingerprint:    ev.Fingerprint,
				Flags:          ev.Flags,
				Changed:        ev.Changed,
				HostMismatch:   ev.HostMismatch,
				Legacy:         ev.Legacy,
				OldSubject:     ev.OldSubject,
				OldIssuer:      ev.OldIssuer,
				OldFingerprint: ev.OldFingerprint,
			}
			if info.RequestID == 0 || strings.TrimSpace(info.Fingerprint) == "" {
				p.broken = true
				return ConnectResult{}, errors.New("rdp: helper sent incomplete certificate event")
			}
			if info.Host != cfg.Host || info.Port != cfg.Port {
				_ = p.sendCertDecisionLocked(info.RequestID, false)
				p.broken = true
				return ConnectResult{}, fmt.Errorf("rdp: certificate host %s:%d does not match target %s:%d",
					info.Host, info.Port, cfg.Host, cfg.Port)
			}
			accept, verifyErr := verify(ctx, info)
			if ctx.Err() != nil {
				_ = p.sendCertDecisionLocked(info.RequestID, false)
				p.broken = true
				return ConnectResult{}, ctx.Err()
			}
			if verifyErr != nil {
				_ = p.sendCertDecisionLocked(info.RequestID, false)
				p.broken = true
				return ConnectResult{}, fmt.Errorf("rdp: certificate confirmation failed: %w", verifyErr)
			}
			if err := p.sendCertDecisionLocked(info.RequestID, accept); err != nil {
				p.broken = true
				return ConnectResult{}, err
			}
		case "connected":
			var ev helperConnectedEvent
			if err := json.Unmarshal(line, &ev); err != nil {
				p.broken = true
				return ConnectResult{}, fmt.Errorf("rdp: decode helper connected event: %w", err)
			}
			result := ConnectResult{
				Host:       ev.Host,
				Port:       ev.Port,
				Protocol:   ev.Protocol,
				Security:   ev.ProtocolName,
				Width:      ev.Width,
				Height:     ev.Height,
				ColorDepth: ev.ColorDepth,
			}
			if result.Host != cfg.Host || result.Port != cfg.Port {
				p.broken = true
				return ConnectResult{}, errors.New("rdp: helper connected to an unexpected target")
			}
			if !allowedConnectedProtocol(result.Protocol) || result.Security != "nla+tls" && result.Security != "tls" {
				p.broken = true
				return ConnectResult{}, fmt.Errorf("rdp: helper rejected unsafe security result protocol=%d security=%q",
					result.Protocol, result.Security)
			}
			return result, nil
		case "connect_failed":
			var ev helperConnectFailedEvent
			if err := json.Unmarshal(line, &ev); err != nil {
				return ConnectResult{}, fmt.Errorf("rdp: decode helper connect failure: %w", err)
			}
			if ev.Code == "" {
				ev.Code = "connect_failed"
			}
			if ev.Error == "" {
				ev.Error = "RDP connection failed"
			}
			return ConnectResult{}, &ConnectError{
				Code:              ev.Code,
				Message:           ev.Error,
				LastError:         ev.LastError,
				LastErrorName:     ev.LastErrorName,
				LastErrorString:   ev.LastErrorString,
				LastErrorCategory: ev.LastErrorCategory,
			}
		case "error":
			return ConnectResult{}, &ConnectError{Code: env.Code, Message: env.Error}
		default:
			p.broken = true
			return ConnectResult{}, fmt.Errorf("rdp: unexpected helper event type %q during connect", env.Type)
		}
	}
}

func allowedConnectedProtocol(protocol int) bool {
	return protocol == ProtocolTLS || protocol == ProtocolNLA || protocol == ProtocolNLAEx
}

func (p *HelperProcess) sendCertDecisionLocked(requestID uint64, accept bool) error {
	p.nextID++
	return p.writeCommandValueLocked(certDecisionCommand{
		Cmd:       "cert_decision",
		ID:        p.nextID,
		RequestID: requestID,
		Accept:    accept,
	})
}

func (p *HelperProcess) waitConnectLineLocked(ctx context.Context, deadline time.Time) ([]byte, error) {
	remaining := time.Until(deadline)
	if remaining <= 0 {
		return nil, context.DeadlineExceeded
	}
	return p.readLineLockedCtx(ctx, remaining)
}

func writeSecretFrame(w io.Writer, secret []byte) error {
	if len(secret) > maxSecretBytes {
		return fmt.Errorf("secret exceeds %d bytes", maxSecretBytes)
	}
	frame := make([]byte, 2+len(secret))
	binary.BigEndian.PutUint16(frame[:2], uint16(len(secret)))
	copy(frame[2:], secret)
	defer func() {
		for i := range frame {
			frame[i] = 0
		}
	}()
	_, err := w.Write(frame)
	return err
}
