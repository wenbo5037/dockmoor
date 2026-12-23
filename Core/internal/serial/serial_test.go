package serial

import (
	"bytes"
	"errors"
	"io"
	"strings"
	"sync"
	"testing"
	"time"

	goserial "go.bug.st/serial"

	"dockmoor/core/internal/pty"
)

func TestNormalizeConfigDefaultsAndValidation(t *testing.T) {
	cfg, err := NormalizeConfig(Config{Port: "  /dev/cu.usbserial-1  "})
	if err != nil {
		t.Fatalf("NormalizeConfig defaults: %v", err)
	}
	want := Config{
		Port:        "/dev/cu.usbserial-1",
		BaudRate:    DefaultBaudRate,
		DataBits:    DefaultDataBits,
		Parity:      DefaultParity,
		StopBits:    DefaultStopBits,
		FlowControl: DefaultFlowControl,
	}
	if cfg != want {
		t.Fatalf("defaults = %+v, want %+v", cfg, want)
	}

	cfg, err = NormalizeConfig(Config{
		Port:        "/dev/cu.fake",
		BaudRate:    9600,
		DataBits:    7,
		Parity:      " EVEN ",
		StopBits:    "2",
		FlowControl: "RTSCTS",
	})
	if err != nil {
		t.Fatalf("NormalizeConfig explicit: %v", err)
	}
	if cfg.BaudRate != 9600 || cfg.DataBits != 7 || cfg.Parity != "even" || cfg.StopBits != "2" || cfg.FlowControl != "rtscts" {
		t.Fatalf("explicit normalized = %+v", cfg)
	}

	invalid := []Config{
		{},
		{Port: "   "},
		{Port: string(bytes.Repeat([]byte("a"), MaxPortNameBytes+1))},
		{Port: "bad\x00port"},
		{Port: "dev", BaudRate: -1},
		{Port: "dev", BaudRate: MaxBaudRate + 1},
		{Port: "dev", DataBits: 4},
		{Port: "dev", DataBits: 9},
		{Port: "dev", Parity: "weird"},
		{Port: "dev", StopBits: "3"},
		{Port: "dev", FlowControl: "weird"},
	}
	for _, cfg := range invalid {
		if _, err := NormalizeConfig(cfg); !errors.Is(err, ErrInvalidConfig) {
			t.Errorf("NormalizeConfig(%+v) error = %v, want ErrInvalidConfig", cfg, err)
		}
	}
}

func TestToSerialModeMapping(t *testing.T) {
	base := Config{Port: "dev", BaudRate: 57600, DataBits: 6, Parity: "none", StopBits: "1"}
	cases := []struct {
		parity string
		want   goserial.Parity
	}{
		{"none", goserial.NoParity},
		{"odd", goserial.OddParity},
		{"even", goserial.EvenParity},
		{"mark", goserial.MarkParity},
		{"space", goserial.SpaceParity},
	}
	for _, tc := range cases {
		cfg := base
		cfg.Parity = tc.parity
		mode := toSerialMode(cfg)
		if mode.BaudRate != 57600 || mode.DataBits != 6 || mode.Parity != tc.want || mode.StopBits != goserial.OneStopBit {
			t.Errorf("parity %s mode = %+v", tc.parity, mode)
		}
	}
	stopCases := map[string]goserial.StopBits{
		"1":   goserial.OneStopBit,
		"1.5": goserial.OnePointFiveStopBits,
		"2":   goserial.TwoStopBits,
	}
	for stop, want := range stopCases {
		cfg := base
		cfg.StopBits = stop
		if mode := toSerialMode(cfg); mode.StopBits != want {
			t.Errorf("stopBits %s mode.StopBits = %v, want %v", stop, mode.StopBits, want)
		}
	}
}

type fakePort struct {
	mu       sync.Mutex
	writes   bytes.Buffer
	readCh   chan []byte
	readErr  chan error
	closed   chan struct{}
	closeOne sync.Once
	writeErr error
}

func newFakePort() *fakePort {
	return &fakePort{
		readCh:  make(chan []byte, 8),
		readErr: make(chan error, 1),
		closed:  make(chan struct{}),
	}
}

func (f *fakePort) Read(p []byte) (int, error) {
	select {
	case <-f.closed:
		return 0, io.EOF
	case data := <-f.readCh:
		return copy(p, data), nil
	case err := <-f.readErr:
		return 0, err
	}
}

func (f *fakePort) Write(p []byte) (int, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.writeErr != nil {
		return 0, f.writeErr
	}
	return f.writes.Write(p)
}

func (f *fakePort) Close() error {
	f.closeOne.Do(func() { close(f.closed) })
	return nil
}

func (f *fakePort) written() string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.writes.String()
}

type fakeBackend struct {
	ports    []string
	listErr  error
	openErr  error
	openFunc func(Config) (Port, error)
	mu       sync.Mutex
	opens    []Config
	last     *fakePort
}

func (f *fakeBackend) ListPorts() ([]string, error) {
	if f.listErr != nil {
		return nil, f.listErr
	}
	return append([]string(nil), f.ports...), nil
}

func (f *fakeBackend) Open(cfg Config) (Port, error) {
	f.mu.Lock()
	f.opens = append(f.opens, cfg)
	f.mu.Unlock()
	if f.openErr != nil {
		return nil, f.openErr
	}
	if f.openFunc != nil {
		return f.openFunc(cfg)
	}
	fp := newFakePort()
	f.mu.Lock()
	f.last = fp
	f.mu.Unlock()
	return fp, nil
}

func (f *fakeBackend) lastPort(t *testing.T) *fakePort {
	t.Helper()
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.last == nil {
		t.Fatal("no fake port was opened")
	}
	return f.last
}

func (f *fakeBackend) openConfigs() []Config {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]Config(nil), f.opens...)
}

func TestListPortsSortsDeduplicatesAndHandlesErrors(t *testing.T) {
	backend := &fakeBackend{ports: []string{"/dev/cu.B", "/dev/cu.A", " /dev/cu.B ", "", "/dev/cu.C"}}
	mgr, err := NewManagerWithBackend(backend)
	if err != nil {
		t.Fatalf("NewManagerWithBackend: %v", err)
	}
	ports, err := mgr.ListPorts()
	if err != nil {
		t.Fatalf("ListPorts: %v", err)
	}
	want := []string{"/dev/cu.A", "/dev/cu.B", "/dev/cu.C"}
	if len(ports) != len(want) {
		t.Fatalf("ports = %v, want %v", ports, want)
	}
	for i := range want {
		if ports[i] != want[i] {
			t.Fatalf("ports = %v, want %v", ports, want)
		}
	}

	backend.listErr = errors.New("enumeration failed")
	if _, err := mgr.ListPorts(); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("ListPorts error = %v, want ErrUnavailable", err)
	}
	var nilMgr *Manager
	if _, err := nilMgr.ListPorts(); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("nil manager ListPorts = %v, want ErrUnavailable", err)
	}
	if _, err := NewManagerWithBackend(nil); err == nil {
		t.Fatal("NewManagerWithBackend(nil) should fail")
	}
}

func TestManagerOpenNormalizesAndWrapsErrors(t *testing.T) {
	backend := &fakeBackend{}
	mgr, err := NewManagerWithBackend(backend)
	if err != nil {
		t.Fatalf("NewManagerWithBackend: %v", err)
	}
	term, err := mgr.Open(Config{Port: "/dev/cu.fake", BaudRate: 19200, FlowControl: "XONXOFF"})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	configs := backend.openConfigs()
	if len(configs) != 1 {
		t.Fatalf("backend opens = %d, want 1", len(configs))
	}
	got := configs[0]
	if got.BaudRate != 19200 || got.DataBits != 8 || got.Parity != "none" || got.StopBits != "1" || got.FlowControl != "xonxoff" {
		t.Fatalf("backend config = %+v", got)
	}
	if term.Pid() != 0 || term.Resize(pty.Size{Cols: 80, Rows: 24}) != nil {
		t.Fatal("serial PTY metadata/resize unexpected")
	}
	if err := term.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}

	if _, err := mgr.Open(Config{Port: ""}); !errors.Is(err, ErrInvalidConfig) {
		t.Fatalf("invalid Open error = %v, want ErrInvalidConfig", err)
	}
	if len(backend.openConfigs()) != 1 {
		t.Fatal("invalid config should not call backend.Open")
	}

	backend.openErr = errors.New("permission denied")
	if _, err := mgr.Open(Config{Port: "/dev/cu.fake"}); !errors.Is(err, ErrOpenFailed) {
		t.Fatalf("open error = %v, want ErrOpenFailed", err)
	}

	backend.openErr = ErrUnsupportedFlowControl
	if _, err := mgr.Open(Config{Port: "/dev/cu.fake", FlowControl: "rtscts"}); !errors.Is(err, ErrUnsupportedFlowControl) {
		t.Fatalf("unsupported flow error = %v, want ErrUnsupportedFlowControl", err)
	}
}

func TestPortPTYReadWriteWaitAndClose(t *testing.T) {
	backend := &fakeBackend{}
	mgr, _ := NewManagerWithBackend(backend)
	term, err := mgr.Open(Config{Port: "/dev/cu.fake"})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	fp := backend.lastPort(t)

	if _, err := term.Write([]byte("hello-serial")); err != nil {
		t.Fatalf("Write: %v", err)
	}
	if got := fp.written(); got != "hello-serial" {
		t.Fatalf("write = %q", got)
	}

	readCh := make(chan []byte, 1)
	go func() {
		buf := make([]byte, 32)
		n, err := term.Read(buf)
		if err == nil {
			readCh <- append([]byte(nil), buf[:n]...)
		}
	}()
	fp.readCh <- []byte("serial-input")
	select {
	case got := <-readCh:
		if string(got) != "serial-input" {
			t.Fatalf("read = %q", got)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timeout waiting fake serial read")
	}

	waitCh := make(chan int, 1)
	go func() {
		code, _ := term.Wait()
		waitCh <- code
	}()
	if err := term.Kill(); err != nil {
		t.Fatalf("Kill: %v", err)
	}
	if err := term.Close(); err != nil {
		t.Fatalf("second Close: %v", err)
	}
	select {
	case code := <-waitCh:
		if code != 0 {
			t.Fatalf("Wait code = %d, want 0 after normal close", code)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timeout waiting Wait after Close")
	}
}

func TestPortPTYIOErrorEndsSession(t *testing.T) {
	backend := &fakeBackend{}
	mgr, _ := NewManagerWithBackend(backend)
	term, err := mgr.Open(Config{Port: "/dev/cu.fake"})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	fp := backend.lastPort(t)
	readErrCh := make(chan error, 1)
	go func() {
		buf := make([]byte, 8)
		_, err := term.Read(buf)
		readErrCh <- err
	}()
	fp.readErr <- errors.New("device unplugged")
	select {
	case err := <-readErrCh:
		if err == nil {
			t.Fatal("expected read error")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timeout waiting read error")
	}
	code, _ := term.Wait()
	if code != -1 {
		t.Fatalf("Wait code after I/O error = %d, want -1", code)
	}
	reporter, ok := term.(interface{ FailureReason() string })
	if !ok {
		t.Fatal("portPTY does not expose FailureReason")
	}
	if reason := reporter.FailureReason(); reason == "" || !strings.Contains(reason, "/dev/cu.fake") || !strings.Contains(reason, "device unplugged") {
		t.Fatalf("FailureReason = %q, want port name and I/O cause", reason)
	}
	if err := term.Close(); err != nil {
		t.Fatalf("Close after I/O error: %v", err)
	}
}

func TestPortPTYWriteErrorEndsSession(t *testing.T) {
	backend := &fakeBackend{}
	mgr, _ := NewManagerWithBackend(backend)
	term, err := mgr.Open(Config{Port: "/dev/cu.fake"})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	fp := backend.lastPort(t)
	fp.writeErr = errors.New("write failed: device gone")
	if _, err := term.Write([]byte("AT")); err == nil {
		t.Fatal("expected write error")
	}
	code, _ := term.Wait()
	if code != -1 {
		t.Fatalf("Wait code after write error = %d, want -1", code)
	}
	reporter, ok := term.(interface{ FailureReason() string })
	if !ok {
		t.Fatal("portPTY does not expose FailureReason")
	}
	if reason := reporter.FailureReason(); !strings.Contains(reason, "/dev/cu.fake") || !strings.Contains(reason, "write failed") {
		t.Fatalf("FailureReason = %q, want write failure cause", reason)
	}
	if err := term.Close(); err != nil {
		t.Fatalf("Close after write error: %v", err)
	}
}

func TestSystemManagerListPortsAndOpenMissingPort(t *testing.T) {
	mgr := NewManager()
	ports, err := mgr.ListPorts()
	if err != nil {
		t.Fatalf("system ListPorts: %v", err)
	}
	for i := 1; i < len(ports); i++ {
		if ports[i] < ports[i-1] {
			t.Fatalf("system ports not sorted: %v", ports)
		}
	}
	if _, err := mgr.Open(Config{Port: "/dev/dockmoor-no-such-port-xyz"}); !errors.Is(err, ErrOpenFailed) {
		t.Fatalf("missing port open error = %v, want ErrOpenFailed", err)
	}
}
