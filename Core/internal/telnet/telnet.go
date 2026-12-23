// Package telnet 提供 Go 内核的 Telnet 客户端连接与终端流适配。
//
// Telnet 是明文协议（无传输加密、无服务器身份校验），因此内核与 RPC 层默认关闭，
// 必须由用户显式确认启用（telnet.setEnabled）后才能创建会话。本包仅实现客户端
// 选项协商的最小安全集合：
//   - 本地（客户端）支持 BINARY(0)、TTYPE(24)、NAWS(31)
//   - 远端（服务器）支持 BINARY(0)、ECHO(1)、SGA(3)
//   - 其余选项一律拒绝（WONT/DONT），不执行任何外部程序或文件传输
//   - 子协商内容有上限（4 KiB），未知/超限内容忽略
//
// 连接被适配为 pty.PTY，供 internal/session 复用现有终端流、有界输出队列与
// 退出/失败帧语义；连接的 IAC 解析在 Read 路径透明完成，Write 对字面 0xFF
// 做 IAC IAC 转义。
package telnet

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"strconv"
	"strings"
	"sync"
	"time"

	"dockmoor/core/internal/pty"
)

const (
	// DefaultPort 是未指定端口时的 Telnet 默认端口。
	DefaultPort = 23
	// MinPort / MaxPort 是允许的 TCP 端口范围。
	MinPort = 1
	MaxPort = 65535
	// MaxHostBytes 限制主机名/IP 输入长度。
	MaxHostBytes = 253
	// DefaultConnectTimeout 是 TCP 连接与协商的最长建立时间。
	DefaultConnectTimeout = 10 * time.Second
	// DefaultTerminalType 是回应 TTYPE SEND 的终端类型。
	DefaultTerminalType = "xterm-256color"
	// maxSubnegotiationBytes 限制单次 Telnet 子协商缓冲，避免恶意服务器占用内存。
	maxSubnegotiationBytes = 4096
)

// ErrInvalidConfig 表示 Telnet 目标或端口非法。
var ErrInvalidConfig = errors.New("telnet: invalid config")

// Config 是打开 Telnet 连接所需的参数。
type Config struct {
	Host string `json:"host"`
	Port int    `json:"port,omitempty"`
}

// NormalizeConfig 清理空白、补齐默认端口并校验主机/端口。
func NormalizeConfig(cfg Config) (Config, error) {
	host := strings.TrimSpace(cfg.Host)
	if len(host) >= 2 && host[0] == '[' && host[len(host)-1] == ']' {
		host = host[1 : len(host)-1]
	}
	if host == "" {
		return Config{}, fmt.Errorf("%w: host is required", ErrInvalidConfig)
	}
	if len(host) > MaxHostBytes {
		return Config{}, fmt.Errorf("%w: host too long", ErrInvalidConfig)
	}
	if strings.HasPrefix(host, "-") {
		return Config{}, fmt.Errorf("%w: host must not start with '-'", ErrInvalidConfig)
	}
	for i := 0; i < len(host); i++ {
		c := host[i]
		if c <= 0x20 || c == 0x7f || c == '/' || c == '\\' || c == '@' {
			return Config{}, fmt.Errorf("%w: host contains invalid character", ErrInvalidConfig)
		}
	}
	port := cfg.Port
	if port == 0 {
		port = DefaultPort
	}
	if port < MinPort || port > MaxPort {
		return Config{}, fmt.Errorf("%w: port %d out of range", ErrInvalidConfig, port)
	}
	return Config{Host: host, Port: port}, nil
}

// Address 返回 host:port 形式的拨号地址（IPv6 自动加方括号）。
func (c Config) Address() string {
	return net.JoinHostPort(c.Host, strconv.Itoa(c.Port))
}

// Manager 负责按配置建立 TCP 连接并返回 Telnet 终端流。
type Manager struct {
	timeout time.Duration
}

// NewManager 创建使用默认连接超时的 Telnet 管理器。
func NewManager() *Manager {
	return &Manager{timeout: DefaultConnectTimeout}
}

// NewManagerWithTimeout 创建指定连接超时的管理器（测试用；timeout<=0 时使用默认值）。
func NewManagerWithTimeout(timeout time.Duration) *Manager {
	if timeout <= 0 {
		timeout = DefaultConnectTimeout
	}
	return &Manager{timeout: timeout}
}

// Open 建立 TCP 连接并返回实现 pty.PTY 的 Telnet 流。
func (m *Manager) Open(ctx context.Context, cfg Config, size pty.Size) (pty.PTY, error) {
	normalized, err := NormalizeConfig(cfg)
	if err != nil {
		return nil, err
	}
	if !size.Valid() {
		size = pty.Size{Cols: 80, Rows: 24}
	}
	if ctx == nil {
		ctx = context.Background()
	}
	timeout := DefaultConnectTimeout
	if m != nil && m.timeout > 0 {
		timeout = m.timeout
	}
	dialer := &net.Dialer{Timeout: timeout, KeepAlive: 30 * time.Second}
	conn, err := dialer.DialContext(ctx, "tcp", normalized.Address())
	if err != nil {
		return nil, fmt.Errorf("telnet: connect %s: %w", normalized.Address(), err)
	}
	return newConnPTY(conn, size), nil
}

// Telnet 命令字与选项号（RFC 854/856/857/858/1073/1091）。
const (
	cmdSE   byte = 240
	cmdNOP  byte = 241
	cmdDM   byte = 242
	cmdBRK  byte = 243
	cmdIP   byte = 244
	cmdAO   byte = 245
	cmdAYT  byte = 246
	cmdEC   byte = 247
	cmdEL   byte = 248
	cmdGA   byte = 249
	cmdSB   byte = 250
	cmdWILL byte = 251
	cmdWONT byte = 252
	cmdDO   byte = 253
	cmdDONT byte = 254
	cmdIAC  byte = 255

	optBinary byte = 0
	optEcho   byte = 1
	optSGA    byte = 3
	optTTYPE  byte = 24
	optNAWS   byte = 31

	ttypeIs   byte = 0
	ttypeSend byte = 1
)

type parserState uint8

const (
	stateData parserState = iota
	stateIAC
	stateOption
	stateSubneg
	stateSubnegIAC
)

// connPTY 把 Telnet TCP 连接适配为 pty.PTY。
type connPTY struct {
	conn net.Conn

	writeMu sync.Mutex
	optMu   sync.Mutex

	localEnabled  map[byte]bool
	localRefused  map[byte]bool
	remoteEnabled map[byte]bool
	remoteRefused map[byte]bool
	cols          uint16
	rows          uint16

	scratch [4096]byte
	readBuf []byte

	state           parserState
	pendingCmd      byte
	subneg          []byte
	subnegTruncated bool

	mu        sync.Mutex
	closed    bool
	finished  bool
	exitCode  int
	failure   string
	done      chan struct{}
	closeOnce sync.Once
	doneOnce  sync.Once
}

func newConnPTY(conn net.Conn, size pty.Size) *connPTY {
	return &connPTY{
		conn:          conn,
		localEnabled:  make(map[byte]bool),
		localRefused:  make(map[byte]bool),
		remoteEnabled: make(map[byte]bool),
		remoteRefused: make(map[byte]bool),
		cols:          size.Cols,
		rows:          size.Rows,
		done:          make(chan struct{}),
	}
}

func supportedLocal(opt byte) bool {
	return opt == optBinary || opt == optTTYPE || opt == optNAWS
}

func supportedRemote(opt byte) bool {
	return opt == optBinary || opt == optEcho || opt == optSGA
}

// Read 解析并剥离 Telnet 协商序列，返回普通终端数据。
// 字面 0xFF 以 IAC IAC 传输，解析后还原为单个 0xFF。
func (c *connPTY) Read(p []byte) (int, error) {
	if len(p) == 0 {
		return 0, nil
	}
	for {
		if len(c.readBuf) > 0 {
			n := copy(p, c.readBuf)
			c.readBuf = c.readBuf[n:]
			return n, nil
		}
		n, err := c.conn.Read(c.scratch[:])
		if n > 0 {
			c.consume(c.scratch[:n])
			if len(c.readBuf) > 0 {
				copied := copy(p, c.readBuf)
				c.readBuf = c.readBuf[copied:]
				return copied, nil
			}
			if err == nil {
				continue
			}
		}
		if err != nil {
			if errors.Is(err, io.EOF) {
				c.finishRemoteEOF()
			} else {
				c.finishIOError(err)
			}
			return 0, err
		}
	}
}

func (c *connPTY) consume(data []byte) {
	for _, b := range data {
		switch c.state {
		case stateData:
			if b == cmdIAC {
				c.state = stateIAC
			} else {
				c.readBuf = append(c.readBuf, b)
			}
		case stateIAC:
			switch b {
			case cmdIAC:
				c.readBuf = append(c.readBuf, cmdIAC)
				c.state = stateData
			case cmdWILL, cmdWONT, cmdDO, cmdDONT:
				c.pendingCmd = b
				c.state = stateOption
			case cmdSB:
				c.subneg = c.subneg[:0]
				c.subnegTruncated = false
				c.state = stateSubneg
			default:
				// 单字节命令（NOP/DM/BRK/IP/AO/AYT/EC/EL/GA）与游离 SE 均忽略。
				c.state = stateData
			}
		case stateOption:
			c.handleNegotiation(c.pendingCmd, b)
			c.state = stateData
		case stateSubneg:
			if b == cmdIAC {
				c.state = stateSubnegIAC
			} else if len(c.subneg) < maxSubnegotiationBytes {
				c.subneg = append(c.subneg, b)
			} else {
				c.subnegTruncated = true
			}
		case stateSubnegIAC:
			if b == cmdIAC {
				if len(c.subneg) < maxSubnegotiationBytes {
					c.subneg = append(c.subneg, cmdIAC)
				} else {
					c.subnegTruncated = true
				}
				c.state = stateSubneg
			} else if b == cmdSE {
				c.handleSubnegotiation(c.subneg, c.subnegTruncated)
				c.subneg = c.subneg[:0]
				c.subnegTruncated = false
				c.state = stateData
			} else {
				// 子协商中的非法命令字节：忽略并继续等待 SE。
				c.state = stateSubneg
			}
		}
	}
}

func (c *connPTY) handleNegotiation(cmd, opt byte) {
	switch cmd {
	case cmdWILL:
		if supportedRemote(opt) {
			c.optMu.Lock()
			enabled := c.remoteEnabled[opt]
			if !enabled {
				c.remoteEnabled[opt] = true
				delete(c.remoteRefused, opt)
			}
			c.optMu.Unlock()
			if !enabled {
				_ = c.sendNegotiation(cmdDO, opt)
			}
			return
		}
		c.optMu.Lock()
		refused := c.remoteRefused[opt]
		if !refused {
			c.remoteRefused[opt] = true
		}
		c.optMu.Unlock()
		if !refused {
			_ = c.sendNegotiation(cmdDONT, opt)
		}
	case cmdWONT:
		c.optMu.Lock()
		delete(c.remoteEnabled, opt)
		c.optMu.Unlock()
	case cmdDO:
		if supportedLocal(opt) {
			c.optMu.Lock()
			enabled := c.localEnabled[opt]
			if !enabled {
				c.localEnabled[opt] = true
				delete(c.localRefused, opt)
			}
			c.optMu.Unlock()
			if !enabled {
				_ = c.sendNegotiation(cmdWILL, opt)
				if opt == optNAWS {
					_ = c.sendNAWS()
				}
			}
			return
		}
		c.optMu.Lock()
		refused := c.localRefused[opt]
		if !refused {
			c.localRefused[opt] = true
		}
		c.optMu.Unlock()
		if !refused {
			_ = c.sendNegotiation(cmdWONT, opt)
		}
	case cmdDONT:
		c.optMu.Lock()
		enabled := c.localEnabled[opt]
		if enabled {
			delete(c.localEnabled, opt)
		}
		c.optMu.Unlock()
		if enabled {
			_ = c.sendNegotiation(cmdWONT, opt)
		}
	}
}

func (c *connPTY) handleSubnegotiation(data []byte, truncated bool) {
	if truncated || len(data) < 2 {
		return
	}
	if data[0] == optTTYPE && data[1] == ttypeSend {
		reply := make([]byte, 0, 6+len(DefaultTerminalType))
		reply = append(reply, cmdIAC, cmdSB, optTTYPE, ttypeIs)
		reply = append(reply, DefaultTerminalType...)
		reply = append(reply, cmdIAC, cmdSE)
		_ = c.writeRaw(reply)
	}
}

func (c *connPTY) sendNegotiation(cmd, opt byte) error {
	return c.writeRaw([]byte{cmdIAC, cmd, opt})
}

func (c *connPTY) sendNAWS() error {
	c.optMu.Lock()
	enabled := c.localEnabled[optNAWS]
	cols, rows := c.cols, c.rows
	c.optMu.Unlock()
	if !enabled {
		return nil
	}
	return c.writeRaw([]byte{
		cmdIAC, cmdSB, optNAWS,
		byte(cols >> 8), byte(cols),
		byte(rows >> 8), byte(rows),
		cmdIAC, cmdSE,
	})
}

func (c *connPTY) writeRaw(p []byte) error {
	c.mu.Lock()
	closed := c.closed
	c.mu.Unlock()
	if closed {
		return io.ErrClosedPipe
	}
	c.writeMu.Lock()
	defer c.writeMu.Unlock()
	if _, err := c.conn.Write(p); err != nil {
		_ = c.conn.Close()
		c.finishIOError(err)
		return err
	}
	return nil
}

// Write 把终端输入编码为 Telnet 数据：字面 0xFF 转义为 IAC IAC。
func (c *connPTY) Write(p []byte) (int, error) {
	if len(p) == 0 {
		return 0, nil
	}
	escaped := make([]byte, 0, len(p)+4)
	for _, b := range p {
		if b == cmdIAC {
			escaped = append(escaped, cmdIAC, cmdIAC)
		} else {
			escaped = append(escaped, b)
		}
	}
	if err := c.writeRaw(escaped); err != nil {
		return 0, err
	}
	return len(p), nil
}

// Resize 记录终端尺寸并在服务器接受 NAWS 时发送窗口大小子协商。
func (c *connPTY) Resize(size pty.Size) error {
	if !size.Valid() {
		return fmt.Errorf("telnet: invalid size %dx%d", size.Cols, size.Rows)
	}
	c.optMu.Lock()
	c.cols = size.Cols
	c.rows = size.Rows
	c.optMu.Unlock()
	return c.sendNAWS()
}

// Pid 返回 0：Telnet 不是本地子进程。
func (c *connPTY) Pid() int { return 0 }

// Kill 关闭连接。
func (c *connPTY) Kill() error { return c.Close() }

// Close 关闭 TCP 连接并唤醒等待中的 Read/Wait；可重复调用。
func (c *connPTY) Close() error {
	c.closeOnce.Do(func() {
		c.mu.Lock()
		c.closed = true
		c.mu.Unlock()
		_ = c.conn.Close()
		c.finish(0, "")
	})
	return nil
}

// Wait 阻塞直到远端正常关闭、连接出错或本地关闭。
// 远端正常 EOF/本地关闭返回 0；网络错误返回 -1（可通过 FailureReason 读取原因）。
func (c *connPTY) Wait() (int, error) {
	<-c.done
	c.mu.Lock()
	code := c.exitCode
	c.mu.Unlock()
	return code, nil
}

// FailureReason 返回连接错误原因（正常关闭时为空）。
func (c *connPTY) FailureReason() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.failure
}

func (c *connPTY) finishRemoteEOF() {
	c.mu.Lock()
	closed := c.closed
	c.mu.Unlock()
	if closed {
		c.finish(0, "")
		return
	}
	c.finish(0, "")
}

func (c *connPTY) finishIOError(err error) {
	c.mu.Lock()
	closed := c.closed
	c.mu.Unlock()
	if closed {
		c.finish(0, "")
		return
	}
	c.finish(-1, fmt.Sprintf("telnet connection error: %v", err))
}

func (c *connPTY) finish(code int, failure string) {
	c.mu.Lock()
	if !c.finished {
		c.finished = true
		c.exitCode = code
		c.failure = failure
	}
	c.mu.Unlock()
	c.doneOnce.Do(func() { close(c.done) })
}
