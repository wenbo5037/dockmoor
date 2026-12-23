package rpc

import (
	"bytes"
	"encoding/binary"
	"errors"
	"io"
	"strings"
	"sync"
	"testing"
	"time"

	"dockmoor/core/internal/serial"
	"dockmoor/core/internal/session"
)

type rpcSerialPort struct {
	mu       sync.Mutex
	writes   bytes.Buffer
	readCh   chan []byte
	readErr  chan error
	closed   chan struct{}
	closeOne sync.Once
}

func newRPCSerialPort() *rpcSerialPort {
	return &rpcSerialPort{
		readCh:  make(chan []byte, 8),
		readErr: make(chan error, 1),
		closed:  make(chan struct{}),
	}
}

func (p *rpcSerialPort) Read(b []byte) (int, error) {
	select {
	case <-p.closed:
		return 0, io.EOF
	case data := <-p.readCh:
		return copy(b, data), nil
	case err := <-p.readErr:
		return 0, err
	}
}

func (p *rpcSerialPort) Write(b []byte) (int, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.writes.Write(b)
}

func (p *rpcSerialPort) Close() error {
	p.closeOne.Do(func() { close(p.closed) })
	return nil
}

func (p *rpcSerialPort) written() string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.writes.String()
}

type rpcSerialBackend struct {
	mu      sync.Mutex
	ports   []string
	listErr error
	openErr error
	opens   []serial.Config
	last    *rpcSerialPort
}

func (f *rpcSerialBackend) ListPorts() ([]string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.listErr != nil {
		return nil, f.listErr
	}
	return append([]string(nil), f.ports...), nil
}

func (f *rpcSerialBackend) Open(cfg serial.Config) (serial.Port, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.opens = append(f.opens, cfg)
	if f.openErr != nil {
		return nil, f.openErr
	}
	p := newRPCSerialPort()
	f.last = p
	return p, nil
}

func (f *rpcSerialBackend) lastPort(t *testing.T) *rpcSerialPort {
	t.Helper()
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.last == nil {
		t.Fatal("no serial port opened")
	}
	return f.last
}

func (f *rpcSerialBackend) openConfigs() []serial.Config {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]serial.Config(nil), f.opens...)
}

func newSerialRPCServer(t *testing.T, backend *rpcSerialBackend) (*testServer, *Client, *session.Manager) {
	t.Helper()
	serialMgr, err := serial.NewManagerWithBackend(backend)
	if err != nil {
		t.Fatalf("serial.NewManagerWithBackend: %v", err)
	}
	mgr := session.NewManager("/bin/sh")
	mgr.SetSerialOpener(serialMgr)
	t.Cleanup(mgr.CloseAll)
	ts := startTestServerWith(t, func(srv *Server) {
		srv.sessions = mgr
		srv.serial = serialMgr
	})
	return ts, handshakeTestClient(t, ts.sock), mgr
}

func TestSerialListRPC(t *testing.T) {
	backend := &rpcSerialBackend{ports: []string{"/dev/cu.B", "/dev/cu.A", "/dev/cu.B"}}
	_, client, _ := newSerialRPCServer(t, backend)

	var list SerialListResult
	if err := client.Call(MethodSerialList, nil, &list); err != nil {
		t.Fatalf("serial.list: %v", err)
	}
	if len(list.Ports) != 2 || list.Ports[0].Name != "/dev/cu.A" || list.Ports[1].Name != "/dev/cu.B" {
		t.Fatalf("serial.list = %+v", list.Ports)
	}

	backend.mu.Lock()
	backend.listErr = errors.New("enumeration failed")
	backend.mu.Unlock()
	requireRPCError(t, client.Call(MethodSerialList, nil, nil), CodeSerialFailed)

	backend.mu.Lock()
	backend.listErr = nil
	backend.ports = nil
	backend.mu.Unlock()
	var empty SerialListResult
	if err := client.Call(MethodSerialList, nil, &empty); err != nil {
		t.Fatalf("serial.list empty: %v", err)
	}
	if empty.Ports == nil || len(empty.Ports) != 0 {
		t.Fatalf("empty serial.list = %+v, want non-nil empty slice", empty)
	}
}

func TestSerialSessionRPCReadWriteResizeClose(t *testing.T) {
	backend := &rpcSerialBackend{ports: []string{"/dev/cu.fake"}}
	ts, client, mgr := newSerialRPCServer(t, backend)

	invalid := []SessionCreateParams{
		{Kind: "serial"},
		{Kind: "serial", SerialPort: "/dev/cu.fake", BaudRate: -1},
		{Kind: "serial", SerialPort: "/dev/cu.fake", BaudRate: serial.MaxBaudRate + 1},
		{Kind: "serial", SerialPort: "/dev/cu.fake", DataBits: 9},
		{Kind: "serial", SerialPort: "/dev/cu.fake", Parity: "weird"},
		{Kind: "serial", SerialPort: "/dev/cu.fake", StopBits: "3"},
		{Kind: "serial", SerialPort: "/dev/cu.fake", FlowControl: "weird"},
		{Kind: "serial", SerialPort: "/dev/cu.fake", Cols: 1001},
	}
	for _, params := range invalid {
		requireRPCError(t, client.Call(MethodSessionCreate, params, nil), CodeInvalidParams)
	}
	if len(backend.openConfigs()) != 0 {
		t.Fatalf("invalid creation should not open backend: %+v", backend.openConfigs())
	}

	backend.mu.Lock()
	backend.openErr = errors.New("device busy")
	backend.mu.Unlock()
	err := client.Call(MethodSessionCreate, SessionCreateParams{Kind: "serial", SerialPort: "/dev/cu.fake"}, nil)
	requireRPCError(t, err, CodeSerialFailed)
	if !strings.Contains(err.Error(), "failed to open serial port") {
		t.Fatalf("open error message = %v", err)
	}
	backend.mu.Lock()
	backend.openErr = nil
	backend.mu.Unlock()

	var info session.Info
	err = client.Call(MethodSessionCreate, SessionCreateParams{
		Kind:        "serial",
		SerialPort:  "  /dev/cu.fake  ",
		BaudRate:    9600,
		DataBits:    7,
		Parity:      "EVEN",
		StopBits:    "2",
		FlowControl: "RTSCTS",
		Cols:        100,
		Rows:        30,
	}, &info)
	if err != nil {
		t.Fatalf("session.create serial: %v", err)
	}
	if info.ID == "" || info.Kind != session.KindSerial || info.State != session.StateRunning || info.PID != 0 || info.Cols != 100 || info.Rows != 30 {
		t.Fatalf("serial info = %+v", info)
	}
	opens := backend.openConfigs()
	if len(opens) != 2 {
		t.Fatalf("backend opens = %d, want 2 (failed + successful)", len(opens))
	}
	gotCfg := opens[len(opens)-1]
	if gotCfg.Port != "/dev/cu.fake" || gotCfg.BaudRate != 9600 || gotCfg.DataBits != 7 ||
		gotCfg.Parity != "even" || gotCfg.StopBits != "2" || gotCfg.FlowControl != "rtscts" {
		t.Fatalf("opened config = %+v", gotCfg)
	}
	fp := backend.lastPort(t)

	// 二进制终端流：Input 帧写入串口，串口输出转成 Data 帧。
	stream := dialStream(t, ts.sock)
	stream.writeFrame(t, FrameAttach, []byte(info.ID))
	stream.writeFrame(t, FrameInput, []byte("AT+HELLO\r"))
	deadline := time.Now().Add(2 * time.Second)
	for fp.written() != "AT+HELLO\r" && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	if got := fp.written(); got != "AT+HELLO\r" {
		t.Fatalf("serial write = %q", got)
	}
	fp.readCh <- []byte("OK\r\n")
	if payload := stream.readUntil(t, FrameData, 2*time.Second); string(payload) != "OK\r\n" {
		t.Fatalf("serial data frame = %q", payload)
	}

	// session.resize 对串口成功并更新记录的终端尺寸。
	var okRes OKResult
	if err := client.Call(MethodSessionResize, SessionResizeParams{SessionID: info.ID, Cols: 120, Rows: 40}, &okRes); err != nil {
		t.Fatalf("session.resize serial: %v", err)
	}
	if !okRes.OK {
		t.Fatal("session.resize not acknowledged")
	}
	var gotInfo session.Info
	if err := client.Call(MethodSessionGet, SessionGetParams{SessionID: info.ID}, &gotInfo); err != nil {
		t.Fatalf("session.get: %v", err)
	}
	if gotInfo.Cols != 120 || gotInfo.Rows != 40 {
		t.Fatalf("resized info = %+v", gotInfo)
	}

	// session.close 关闭串口并发送退出码 0 的 Exit 帧。
	var okClose OKResult
	if err := client.Call(MethodSessionClose, SessionCloseParams{SessionID: info.ID}, &okClose); err != nil {
		t.Fatalf("session.close serial: %v", err)
	}
	if !okClose.OK {
		t.Fatal("session.close not acknowledged")
	}
	exitPayload := stream.readUntil(t, FrameExit, 2*time.Second)
	if len(exitPayload) != 4 || int32(binary.BigEndian.Uint32(exitPayload)) != 0 {
		t.Fatalf("exit payload = %x, want 0", exitPayload)
	}
	select {
	case <-fp.closed:
	default:
		t.Fatal("serial port not closed after session.close")
	}
	requireRPCError(t, client.Call(MethodSessionGet, SessionGetParams{SessionID: info.ID}, nil), CodeSessionNotFound)
	if mgr.Count() != 0 {
		t.Fatalf("session count = %d, want 0", mgr.Count())
	}
}

func TestSerialRPCDisconnectErrorAndReopen(t *testing.T) {
	backend := &rpcSerialBackend{ports: []string{"/dev/cu.fake"}}
	ts, client, mgr := newSerialRPCServer(t, backend)

	var first session.Info
	if err := client.Call(MethodSessionCreate, SessionCreateParams{Kind: "serial", SerialPort: "/dev/cu.fake"}, &first); err != nil {
		t.Fatalf("session.create first: %v", err)
	}
	stream := dialStream(t, ts.sock)
	stream.writeFrame(t, FrameAttach, []byte(first.ID))
	fp := backend.lastPort(t)

	// 模拟设备拔出：二进制流先收到 Error 帧提示原因，再收到 Exit(-1)。
	fp.readErr <- errors.New("device unplugged")
	var gotErr string
	var gotExit int32
	deadline := time.Now().Add(2 * time.Second)
	for gotErr == "" || gotExit == 0 {
		remaining := time.Until(deadline)
		if remaining <= 0 {
			t.Fatalf("timeout waiting for disconnect frames; err=%q exit=%d", gotErr, gotExit)
		}
		typ, payload := stream.readFrame(t, remaining)
		switch typ {
		case FrameError:
			gotErr = string(payload)
		case FrameExit:
			if len(payload) != 4 {
				t.Fatalf("exit payload = %x", payload)
			}
			gotExit = int32(binary.BigEndian.Uint32(payload))
		}
	}
	if !strings.Contains(gotErr, "/dev/cu.fake") || !strings.Contains(gotErr, "device unplugged") {
		t.Fatalf("disconnect Error frame = %q", gotErr)
	}
	if gotExit != -1 {
		t.Fatalf("disconnect Exit frame = %d, want -1", gotExit)
	}

	// 会话处于 failed 并保留脱敏原因；session.close 清理后可以用同一端口重新打开新会话。
	var failed session.Info
	if err := client.Call(MethodSessionGet, SessionGetParams{SessionID: first.ID}, &failed); err != nil {
		t.Fatalf("session.get failed serial: %v", err)
	}
	if failed.State != session.StateFailed || !strings.Contains(failed.Error, "device unplugged") {
		t.Fatalf("failed serial info = %+v", failed)
	}
	var okClose OKResult
	if err := client.Call(MethodSessionClose, SessionCloseParams{SessionID: first.ID}, &okClose); err != nil {
		t.Fatalf("session.close disconnected serial: %v", err)
	}
	if !okClose.OK {
		t.Fatal("session.close disconnected serial not acknowledged")
	}
	if mgr.Count() != 0 {
		t.Fatalf("session count after closing disconnected serial = %d, want 0", mgr.Count())
	}

	var second session.Info
	if err := client.Call(MethodSessionCreate, SessionCreateParams{Kind: "serial", SerialPort: "/dev/cu.fake"}, &second); err != nil {
		t.Fatalf("session.create reopen: %v", err)
	}
	defer func() { _ = client.CloseSession(second.ID) }()
	if second.ID == first.ID || second.State != session.StateRunning || second.PID != 0 {
		t.Fatalf("reopened serial info = %+v (first %s)", second, first.ID)
	}
	stream2 := dialStream(t, ts.sock)
	stream2.writeFrame(t, FrameAttach, []byte(second.ID))
	fp2 := backend.lastPort(t)
	stream2.writeFrame(t, FrameInput, []byte("AT"))
	deadline = time.Now().Add(2 * time.Second)
	for fp2.written() != "AT" && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	if got := fp2.written(); got != "AT" {
		t.Fatalf("reopened serial write = %q", got)
	}
	fp2.readCh <- []byte("READY\r\n")
	if payload := stream2.readUntil(t, FrameData, 2*time.Second); string(payload) != "READY\r\n" {
		t.Fatalf("reopened serial data frame = %q", payload)
	}
}

func TestSerialRPCDefaultConfigAndUnavailable(t *testing.T) {
	// 默认参数：cols/rows 80x24，baud 115200，8N1，无流控。
	backend := &rpcSerialBackend{}
	_, client, _ := newSerialRPCServer(t, backend)
	var info session.Info
	if err := client.Call(MethodSessionCreate, SessionCreateParams{Kind: "serial", SerialPort: "/dev/cu.default"}, &info); err != nil {
		t.Fatalf("session.create serial defaults: %v", err)
	}
	defer func() { _ = client.CloseSession(info.ID) }()
	if info.Cols != session.DefaultCols || info.Rows != session.DefaultRows {
		t.Fatalf("default size = %dx%d", info.Cols, info.Rows)
	}
	opens := backend.openConfigs()
	if len(opens) != 1 {
		t.Fatalf("backend opens = %d", len(opens))
	}
	cfg := opens[0]
	if cfg.BaudRate != serial.DefaultBaudRate || cfg.DataBits != serial.DefaultDataBits ||
		cfg.Parity != serial.DefaultParity || cfg.StopBits != serial.DefaultStopBits ||
		cfg.FlowControl != serial.DefaultFlowControl {
		t.Fatalf("default serial config = %+v", cfg)
	}

	// 服务端未注入串口管理器时 serial.list / kind=serial 返回不可用。
	ts := startTestServerWith(t, withSessions(t, "/bin/sh"))
	client2 := handshakeTestClient(t, ts.sock)
	requireRPCError(t, client2.Call(MethodSerialList, nil, nil), CodeSerialFailed)
	requireRPCError(t, client2.Call(MethodSessionCreate, SessionCreateParams{Kind: "serial", SerialPort: "/dev/cu.fake"}, nil), CodeSerialFailed)
}
