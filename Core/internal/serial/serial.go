// Package serial 封装 Go 内核的串口访问（go.bug.st/serial）。
//
// 负责端口枚举、配置校验与归一化、打开/关闭、读写与流控配置，
// 并通过 PortPTY 适配为会话层可复用的 pty.PTY 流。
package serial

import (
	"errors"
	"fmt"
	"io"
	"sort"
	"strings"

	goserial "go.bug.st/serial"

	"dockmoor/core/internal/pty"
)

const (
	// DefaultBaudRate 是未指定波特率时的默认值。
	DefaultBaudRate = 115200
	// DefaultDataBits 是未指定数据位时的默认值。
	DefaultDataBits = 8
	// DefaultParity 是未指定校验位时的默认值。
	DefaultParity = "none"
	// DefaultStopBits 是未指定停止位时的默认值。
	DefaultStopBits = "1"
	// DefaultFlowControl 是未指定流控时的默认值。
	DefaultFlowControl = "none"

	// MinBaudRate / MaxBaudRate 限制波特率范围（具体设备支持范围由系统驱动决定）。
	MinBaudRate = 1
	MaxBaudRate = 4_000_000
	// MaxPortNameBytes 限制端口名长度，避免异常输入。
	MaxPortNameBytes = 256
)

// 串口层错误。
var (
	ErrInvalidConfig          = errors.New("serial: invalid config")
	ErrUnavailable            = errors.New("serial: unavailable")
	ErrOpenFailed             = errors.New("serial: open failed")
	ErrUnsupportedFlowControl = errors.New("serial: unsupported flow control")
)

// Config 是打开串口时使用的完整参数（零值字段由 NormalizeConfig 补齐默认值）。
type Config struct {
	Port        string `json:"port"`
	BaudRate    int    `json:"baudRate,omitempty"`
	DataBits    int    `json:"dataBits,omitempty"`
	Parity      string `json:"parity,omitempty"`
	StopBits    string `json:"stopBits,omitempty"`
	FlowControl string `json:"flowControl,omitempty"`
}

// NormalizeConfig 补齐默认值并校验串口参数。
func NormalizeConfig(cfg Config) (Config, error) {
	port := strings.TrimSpace(cfg.Port)
	if port == "" {
		return Config{}, fmt.Errorf("%w: port is required", ErrInvalidConfig)
	}
	if len(port) > MaxPortNameBytes {
		return Config{}, fmt.Errorf("%w: port name too long", ErrInvalidConfig)
	}
	for _, r := range port {
		if r < 0x20 || r == 0x7f {
			return Config{}, fmt.Errorf("%w: port name contains control character", ErrInvalidConfig)
		}
	}

	baud := cfg.BaudRate
	if baud == 0 {
		baud = DefaultBaudRate
	}
	if baud < MinBaudRate || baud > MaxBaudRate {
		return Config{}, fmt.Errorf("%w: baudRate %d out of range", ErrInvalidConfig, baud)
	}

	dataBits := cfg.DataBits
	if dataBits == 0 {
		dataBits = DefaultDataBits
	}
	switch dataBits {
	case 5, 6, 7, 8:
	default:
		return Config{}, fmt.Errorf("%w: dataBits must be 5, 6, 7 or 8", ErrInvalidConfig)
	}

	parity := strings.ToLower(strings.TrimSpace(cfg.Parity))
	if parity == "" {
		parity = DefaultParity
	}
	switch parity {
	case "none", "odd", "even", "mark", "space":
	default:
		return Config{}, fmt.Errorf("%w: parity must be none, odd, even, mark or space", ErrInvalidConfig)
	}

	stopBits := strings.ToLower(strings.TrimSpace(cfg.StopBits))
	if stopBits == "" {
		stopBits = DefaultStopBits
	}
	switch stopBits {
	case "1", "1.5", "2":
	default:
		return Config{}, fmt.Errorf("%w: stopBits must be 1, 1.5 or 2", ErrInvalidConfig)
	}

	flow := strings.ToLower(strings.TrimSpace(cfg.FlowControl))
	if flow == "" {
		flow = DefaultFlowControl
	}
	switch flow {
	case "none", "rtscts", "xonxoff":
	default:
		return Config{}, fmt.Errorf("%w: flowControl must be none, rtscts or xonxoff", ErrInvalidConfig)
	}

	return Config{
		Port:        port,
		BaudRate:    baud,
		DataBits:    dataBits,
		Parity:      parity,
		StopBits:    stopBits,
		FlowControl: flow,
	}, nil
}

// Port 是串口读写流的最小抽象，便于单元测试注入假设备。
type Port interface {
	io.ReadWriteCloser
}

// Backend 抽象系统串口枚举与打开，测试可替换为内存实现。
type Backend interface {
	ListPorts() ([]string, error)
	Open(cfg Config) (Port, error)
}

// Manager 提供串口枚举与打开能力；打开后的数据流交给 session.Manager 作为 KindSerial 会话。
type Manager struct {
	backend Backend
}

// NewManager 创建使用系统 go.bug.st/serial 后端的串口管理器。
func NewManager() *Manager {
	return &Manager{backend: systemBackend{}}
}

// NewManagerWithBackend 创建使用自定义后端的串口管理器（测试用）。
func NewManagerWithBackend(backend Backend) (*Manager, error) {
	if backend == nil {
		return nil, errors.New("serial: nil backend")
	}
	return &Manager{backend: backend}, nil
}

// ListPorts 返回排序去重后的系统串口名称列表；无端口时返回空切片。
func (m *Manager) ListPorts() ([]string, error) {
	if m == nil || m.backend == nil {
		return nil, ErrUnavailable
	}
	ports, err := m.backend.ListPorts()
	if err != nil {
		return nil, fmt.Errorf("%w: enumerate ports: %v", ErrUnavailable, err)
	}
	seen := make(map[string]struct{}, len(ports))
	out := make([]string, 0, len(ports))
	for _, name := range ports {
		name = strings.TrimSpace(name)
		if name == "" {
			continue
		}
		if _, ok := seen[name]; ok {
			continue
		}
		seen[name] = struct{}{}
		out = append(out, name)
	}
	sort.Strings(out)
	return out, nil
}

// Open 校验配置后打开串口并返回实现 pty.PTY 的读写流。
func (m *Manager) Open(cfg Config) (pty.PTY, error) {
	if m == nil || m.backend == nil {
		return nil, ErrUnavailable
	}
	normalized, err := NormalizeConfig(cfg)
	if err != nil {
		return nil, err
	}
	port, err := m.backend.Open(normalized)
	if err != nil {
		if errors.Is(err, ErrUnsupportedFlowControl) {
			return nil, err
		}
		return nil, fmt.Errorf("%w: %s: %v", ErrOpenFailed, normalized.Port, err)
	}
	return newPortPTY(normalized.Port, port), nil
}

// systemBackend 基于 go.bug.st/serial 的系统实现。
type systemBackend struct{}

func (systemBackend) ListPorts() ([]string, error) {
	return goserial.GetPortsList()
}

func (systemBackend) Open(cfg Config) (Port, error) {
	port, err := goserial.Open(cfg.Port, toSerialMode(cfg))
	if err != nil {
		return nil, err
	}
	if err := applyFlowControl(cfg.Port, cfg.FlowControl); err != nil {
		_ = port.Close()
		return nil, err
	}
	return port, nil
}

func toSerialMode(cfg Config) *goserial.Mode {
	mode := &goserial.Mode{
		BaudRate: cfg.BaudRate,
		DataBits: cfg.DataBits,
	}
	switch cfg.Parity {
	case "odd":
		mode.Parity = goserial.OddParity
	case "even":
		mode.Parity = goserial.EvenParity
	case "mark":
		mode.Parity = goserial.MarkParity
	case "space":
		mode.Parity = goserial.SpaceParity
	default:
		mode.Parity = goserial.NoParity
	}
	switch cfg.StopBits {
	case "1.5":
		mode.StopBits = goserial.OnePointFiveStopBits
	case "2":
		mode.StopBits = goserial.TwoStopBits
	default:
		mode.StopBits = goserial.OneStopBit
	}
	return mode
}
