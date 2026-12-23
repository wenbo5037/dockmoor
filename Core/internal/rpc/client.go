package rpc

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"strconv"
	"sync"
	"time"

	"dockmoor/core/internal/session"
)

const defaultDialTimeout = 3 * time.Second

// Client 是 Go 侧最小 RPC 客户端，用于测试、调试 CLI 与内核自检。
// 同一个 Client 可并发调用，请求按调用顺序串行收发。
type Client struct {
	conn   net.Conn
	reader *bufio.Reader

	callMu sync.Mutex
	nextID uint64
}

// clientResponse 与 Response 结构相同，但 Result 保留为 RawMessage，避免二次编解码。
type clientResponse struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Result  json.RawMessage `json:"result"`
	Error   *RPCError       `json:"error"`
}

// Dial 连接 Unix domain socket 上的 dockmoord。
func Dial(socketPath string) (*Client, error) {
	conn, err := net.DialTimeout("unix", socketPath, defaultDialTimeout)
	if err != nil {
		return nil, fmt.Errorf("rpc: dial %s: %w", socketPath, err)
	}
	return NewClient(conn), nil
}

// NewClient 包装一个已建立的连接。
func NewClient(conn net.Conn) *Client {
	return &Client{conn: conn, reader: bufio.NewReader(conn)}
}

// Close 关闭底层连接。
func (c *Client) Close() error {
	return c.conn.Close()
}

// Call 发起一次 JSON-RPC 调用。result 非空时把响应 result 字段解码进去。
// 服务端返回 JSON-RPC 错误时，返回的错误可断言为 *RPCError。
func (c *Client) Call(method string, params any, result any) error {
	c.callMu.Lock()
	defer c.callMu.Unlock()

	id := c.nextID
	c.nextID++

	req := Request{
		JSONRPC: "2.0",
		ID:      json.RawMessage(strconv.FormatUint(id, 10)),
		Method:  method,
	}
	if params != nil {
		raw, err := json.Marshal(params)
		if err != nil {
			return fmt.Errorf("rpc: marshal params: %w", err)
		}
		req.Params = raw
	}
	data, err := json.Marshal(req)
	if err != nil {
		return fmt.Errorf("rpc: marshal request: %w", err)
	}
	data = append(data, '\n')
	if _, err := c.conn.Write(data); err != nil {
		return fmt.Errorf("rpc: write request: %w", err)
	}

	line, err := c.readLine()
	if err != nil {
		return fmt.Errorf("rpc: read response: %w", err)
	}

	var resp clientResponse
	if err := json.Unmarshal(line, &resp); err != nil {
		return fmt.Errorf("rpc: decode response: %w", err)
	}
	if resp.Error != nil {
		return resp.Error
	}
	if result != nil {
		if len(resp.Result) == 0 || string(resp.Result) == "null" {
			return errors.New("rpc: response missing result")
		}
		if err := json.Unmarshal(resp.Result, result); err != nil {
			return fmt.Errorf("rpc: decode result: %w", err)
		}
	}
	return nil
}

// readLine 读取一整行响应，并限制最大长度。
func (c *Client) readLine() ([]byte, error) {
	var buf []byte
	for {
		chunk, err := c.reader.ReadSlice('\n')
		buf = append(buf, chunk...)
		if len(buf) > MaxControlMessageBytes {
			return nil, errors.New("response exceeds maximum size")
		}
		if err == nil {
			return buf, nil
		}
		if errors.Is(err, bufio.ErrBufferFull) {
			continue
		}
		if errors.Is(err, io.EOF) && len(buf) > 0 {
			return nil, io.ErrUnexpectedEOF
		}
		return nil, err
	}
}

// Handshake 执行版本握手。
func (c *Client) Handshake(clientName, clientVersion string) (*HandshakeResult, error) {
	params := HandshakeParams{
		ProtocolVersion: ProtocolVersion,
		Client:          clientName,
		ClientVersion:   clientVersion,
	}
	var res HandshakeResult
	if err := c.Call(MethodHandshake, params, &res); err != nil {
		return nil, err
	}
	return &res, nil
}

// Ping 发送 ping，返回内核存活状态。
func (c *Client) Ping() (*PingResult, error) {
	var res PingResult
	if err := c.Call(MethodPing, nil, &res); err != nil {
		return nil, err
	}
	return &res, nil
}

// CreateLocalSession 创建本地 PTY shell 会话。
func (c *Client) CreateLocalSession(cols, rows uint16) (*session.Info, error) {
	return c.CreateSession(SessionCreateParams{
		Kind: string(session.KindLocal),
		Cols: cols,
		Rows: rows,
	})
}

// CreateSession 按参数创建会话。
func (c *Client) CreateSession(params SessionCreateParams) (*session.Info, error) {
	var info session.Info
	if err := c.Call(MethodSessionCreate, params, &info); err != nil {
		return nil, err
	}
	return &info, nil
}

// ResizeSession 调整会话的终端尺寸。
func (c *Client) ResizeSession(sessionID string, cols, rows uint16) error {
	var res OKResult
	if err := c.Call(MethodSessionResize, SessionResizeParams{
		SessionID: sessionID,
		Cols:      cols,
		Rows:      rows,
	}, &res); err != nil {
		return err
	}
	if !res.OK {
		return errors.New("rpc: session.resize was not acknowledged")
	}
	return nil
}

// CloseSession 结束并移除会话。
func (c *Client) CloseSession(sessionID string) error {
	var res OKResult
	if err := c.Call(MethodSessionClose, SessionCloseParams{SessionID: sessionID}, &res); err != nil {
		return err
	}
	if !res.OK {
		return errors.New("rpc: session.close was not acknowledged")
	}
	return nil
}

// GetSession 返回会话当前状态、PID、尺寸与失败原因。
func (c *Client) GetSession(sessionID string) (*session.Info, error) {
	var info session.Info
	if err := c.Call(MethodSessionGet, SessionGetParams{SessionID: sessionID}, &info); err != nil {
		return nil, err
	}
	return &info, nil
}

// PendingHostKeys 返回等待 UI 确认的主机密钥请求；sessionID 为空时返回全部。
func (c *Client) PendingHostKeys(sessionID string) ([]session.PendingHostKey, error) {
	var res SessionHostKeyPendingResult
	if err := c.Call(MethodSessionHostKeyPending, SessionHostKeyPendingParams{SessionID: sessionID}, &res); err != nil {
		return nil, err
	}
	if res.Requests == nil {
		res.Requests = []session.PendingHostKey{}
	}
	return res.Requests, nil
}

// DecideHostKey 提交 UI 对某个主机密钥请求的决定（accept/reject）。
func (c *Client) DecideHostKey(requestID string, accept bool) error {
	var res OKResult
	if err := c.Call(MethodSessionHostKeyDecision, SessionHostKeyDecisionParams{
		RequestID: requestID,
		Accept:    &accept,
	}, &res); err != nil {
		return err
	}
	if !res.OK {
		return errors.New("rpc: session.hostKeyDecision was not acknowledged")
	}
	return nil
}

// Shutdown 请求内核正常退出。
func (c *Client) Shutdown() error {
	var res ShutdownResult
	if err := c.Call(MethodShutdown, nil, &res); err != nil {
		return err
	}
	if !res.OK {
		return errors.New("rpc: shutdown was not acknowledged")
	}
	return nil
}
