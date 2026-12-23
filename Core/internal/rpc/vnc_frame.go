package rpc

import (
	"bufio"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"sync"

	"dockmoor/core/internal/session"
	"dockmoor/core/internal/vnc"
)

// VNC 画面与输入流帧约定：
//   - 内核 → UI：先发 FrameVNCBegin（固定 52 字节元数据，布局与 RDP 一致，含 totalBytes），
//     紧接着发送若干 FrameVNCChunk，拼接后的总字节数必须等于 totalBytes；
//     像素为紧凑排列的 BGRA8888 脏矩形（宽 * 高 * 4 字节）。
//   - UI → 内核：FrameVNCInput（固定 8 字节），见下方编码说明。
//
// 大画面不走 JSON/base64；每条帧仍受 MaxFramePayload（256 KiB）上限约束。
const (
	// VNCBeginPayloadSize 是 FrameVNCBegin 的固定负载长度。
	VNCBeginPayloadSize = 52
	// VNCInputPayloadSize 是 FrameVNCInput 的固定负载长度。
	VNCInputPayloadSize = 8

	// VNC 输入事件类型（payload[0]）。
	vncInputKey     byte = 1
	vncInputPointer byte = 2

	// VNC 帧缓冲尺寸上限与 Go/helper 帧环一致。
	MaxVNCFrameWidth  = 7680
	MaxVNCFrameHeight = 4320
	// MaxVNCFrameBytes 是单次帧更新的最大像素字节数（7680x4320x4，约 126.6 MiB）。
	MaxVNCFrameBytes = MaxVNCFrameWidth * MaxVNCFrameHeight * 4
)

var (
	// ErrVNCFrameMalformed 表示 VNC 流帧负载不合法。
	ErrVNCFrameMalformed = errors.New("rpc: malformed VNC stream frame")
	// ErrVNCFrameUnsupported 表示 FrameVNCBegin 的字段超出保留范围（例如尺寸过大）。
	ErrVNCFrameUnsupported = errors.New("rpc: unsupported VNC stream frame")
)

// vncFrameHeader 是 FrameVNCBegin 的解析结果。
type vncFrameHeader struct {
	Sequence    uint64
	TimestampNs uint64
	FrameWidth  int
	FrameHeight int
	Stride      int
	X           int
	Y           int
	Width       int
	Height      int
	TotalBytes  int
	FullFrame   bool
}

func encodeVNCBegin(update vnc.FrameUpdate) []byte {
	buf := make([]byte, VNCBeginPayloadSize)
	binary.BigEndian.PutUint64(buf[0:8], update.Sequence)
	binary.BigEndian.PutUint64(buf[8:16], update.TimestampNs)
	binary.BigEndian.PutUint32(buf[16:20], uint32(update.FrameWidth))
	binary.BigEndian.PutUint32(buf[20:24], uint32(update.FrameHeight))
	binary.BigEndian.PutUint32(buf[24:28], uint32(update.Stride))
	binary.BigEndian.PutUint32(buf[28:32], uint32(update.X))
	binary.BigEndian.PutUint32(buf[32:36], uint32(update.Y))
	binary.BigEndian.PutUint32(buf[36:40], uint32(update.Width))
	binary.BigEndian.PutUint32(buf[40:44], uint32(update.Height))
	binary.BigEndian.PutUint32(buf[44:48], uint32(len(update.Pixels)))
	if update.FullFrame {
		buf[48] = 1
	}
	return buf
}

func decodeVNCBegin(payload []byte) (vncFrameHeader, error) {
	if len(payload) != VNCBeginPayloadSize {
		return vncFrameHeader{}, fmt.Errorf("%w: begin payload must be %d bytes, got %d", ErrVNCFrameMalformed, VNCBeginPayloadSize, len(payload))
	}
	if payload[49] != 0 || payload[50] != 0 || payload[51] != 0 {
		return vncFrameHeader{}, fmt.Errorf("%w: reserved bytes must be zero", ErrVNCFrameMalformed)
	}
	h := vncFrameHeader{
		Sequence:    binary.BigEndian.Uint64(payload[0:8]),
		TimestampNs: binary.BigEndian.Uint64(payload[8:16]),
		FrameWidth:  int(binary.BigEndian.Uint32(payload[16:20])),
		FrameHeight: int(binary.BigEndian.Uint32(payload[20:24])),
		Stride:      int(binary.BigEndian.Uint32(payload[24:28])),
		X:           int(binary.BigEndian.Uint32(payload[28:32])),
		Y:           int(binary.BigEndian.Uint32(payload[32:36])),
		Width:       int(binary.BigEndian.Uint32(payload[36:40])),
		Height:      int(binary.BigEndian.Uint32(payload[40:44])),
		TotalBytes:  int(binary.BigEndian.Uint32(payload[44:48])),
		FullFrame:   payload[48] != 0,
	}
	if err := validateVNCHeader(h); err != nil {
		return vncFrameHeader{}, err
	}
	return h, nil
}

func validateVNCHeader(h vncFrameHeader) error {
	if h.FrameWidth <= 0 || h.FrameHeight <= 0 || h.FrameWidth > MaxVNCFrameWidth || h.FrameHeight > MaxVNCFrameHeight {
		return fmt.Errorf("%w: frame size %dx%d", ErrVNCFrameUnsupported, h.FrameWidth, h.FrameHeight)
	}
	if h.Stride < h.FrameWidth*4 {
		return fmt.Errorf("%w: stride %d smaller than row bytes %d", ErrVNCFrameMalformed, h.Stride, h.FrameWidth*4)
	}
	if h.X < 0 || h.Y < 0 || h.Width <= 0 || h.Height <= 0 || h.X > h.FrameWidth-h.Width || h.Y > h.FrameHeight-h.Height {
		return fmt.Errorf("%w: dirty rect (%d,%d %dx%d) outside %dx%d", ErrVNCFrameMalformed, h.X, h.Y, h.Width, h.Height, h.FrameWidth, h.FrameHeight)
	}
	expected := int64(h.Width) * int64(h.Height) * 4
	if expected <= 0 || expected > MaxVNCFrameBytes || h.TotalBytes != int(expected) {
		return fmt.Errorf("%w: total bytes %d, want %d", ErrVNCFrameMalformed, h.TotalBytes, expected)
	}
	return nil
}

func validateVNCFrameUpdate(update vnc.FrameUpdate) error {
	h := vncFrameHeader{
		Sequence:    update.Sequence,
		TimestampNs: update.TimestampNs,
		FrameWidth:  update.FrameWidth,
		FrameHeight: update.FrameHeight,
		Stride:      update.Stride,
		X:           update.X,
		Y:           update.Y,
		Width:       update.Width,
		Height:      update.Height,
		TotalBytes:  len(update.Pixels),
		FullFrame:   update.FullFrame,
	}
	return validateVNCHeader(h)
}

func encodeVNCInputKey(ev vnc.KeyEvent) ([]byte, error) {
	if err := ev.Validate(); err != nil {
		return nil, err
	}
	payload := make([]byte, VNCInputPayloadSize)
	payload[0] = vncInputKey
	if ev.Down {
		payload[1] = 1
	}
	binary.BigEndian.PutUint32(payload[4:8], ev.Keysym)
	return payload, nil
}

func encodeVNCInputPointer(ev vnc.PointerEvent) ([]byte, error) {
	if ev.X < 0 || ev.Y < 0 || ev.X > 0xFFFF || ev.Y > 0xFFFF {
		return nil, fmt.Errorf("rpc: pointer coordinate (%d,%d) out of range", ev.X, ev.Y)
	}
	if ev.ButtonMask&^vnc.MaxButtonMask != 0 {
		return nil, fmt.Errorf("rpc: pointer button mask 0x%02x exceeds allowed bits", ev.ButtonMask)
	}
	payload := make([]byte, VNCInputPayloadSize)
	payload[0] = vncInputPointer
	payload[1] = ev.ButtonMask
	binary.BigEndian.PutUint16(payload[4:6], uint16(ev.X))
	binary.BigEndian.PutUint16(payload[6:8], uint16(ev.Y))
	return payload, nil
}

// dispatchVNCInput 解析一条 FrameVNCInput 并转发给 VNC 会话。
// payload 布局（固定 8 字节，大端）：
//
//	key:     [1, down(0/1), 0, 0, keysym u32]
//	pointer: [2, buttonMask(低 5 位), 0, 0, x u16, y u16]
type vncInputEvent struct {
	kind    byte
	key     vnc.KeyEvent
	pointer vnc.PointerEvent
}

func decodeVNCInput(payload []byte) (vncInputEvent, error) {
	if len(payload) != VNCInputPayloadSize {
		return vncInputEvent{}, fmt.Errorf("%w: input payload must be %d bytes, got %d", ErrVNCFrameMalformed, VNCInputPayloadSize, len(payload))
	}
	switch payload[0] {
	case vncInputKey:
		if payload[1] > 1 || payload[2] != 0 || payload[3] != 0 {
			return vncInputEvent{}, fmt.Errorf("%w: key input reserved bytes must be zero", ErrVNCFrameMalformed)
		}
		return vncInputEvent{
			kind: vncInputKey,
			key: vnc.KeyEvent{
				Keysym: binary.BigEndian.Uint32(payload[4:8]),
				Down:   payload[1] == 1,
			},
		}, nil
	case vncInputPointer:
		if payload[2] != 0 || payload[3] != 0 {
			return vncInputEvent{}, fmt.Errorf("%w: pointer input reserved bytes must be zero", ErrVNCFrameMalformed)
		}
		return vncInputEvent{
			kind: vncInputPointer,
			pointer: vnc.PointerEvent{
				X:          int(binary.BigEndian.Uint16(payload[4:6])),
				Y:          int(binary.BigEndian.Uint16(payload[6:8])),
				ButtonMask: payload[1],
			},
		}, nil
	default:
		return vncInputEvent{}, fmt.Errorf("%w: unknown input event type %d", ErrVNCFrameMalformed, payload[0])
	}
}

func dispatchVNCInput(sess *vnc.Session, payload []byte) error {
	if sess == nil {
		return errors.New("rpc: VNC session is not available")
	}
	ev, err := decodeVNCInput(payload)
	if err != nil {
		return err
	}
	switch ev.kind {
	case vncInputKey:
		return sess.SendKey(ev.key)
	case vncInputPointer:
		return sess.SendPointer(ev.pointer)
	default:
		return fmt.Errorf("%w: unknown input event type %d", ErrVNCFrameMalformed, ev.kind)
	}
}

// vncFrameSink 把 vnc.SessionSink 翻译为二进制流帧。
// 一次 SendFrame 的 Begin + 全部 Chunk 在同一把锁内连续写出，避免多帧交错。
type vncFrameSink struct {
	fw *frameWriter
	mu sync.Mutex
}

func (s *vncFrameSink) SendFrame(update vnc.FrameUpdate) error {
	if err := validateVNCFrameUpdate(update); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.fw.WriteFrame(FrameVNCBegin, encodeVNCBegin(update)); err != nil {
		return err
	}
	for offset := 0; offset < len(update.Pixels); {
		end := offset + MaxFramePayload
		if end > len(update.Pixels) {
			end = len(update.Pixels)
		}
		if err := s.fw.WriteFrame(FrameVNCChunk, update.Pixels[offset:end]); err != nil {
			return err
		}
		offset = end
	}
	return nil
}

func (s *vncFrameSink) SendError(message string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.fw.WriteFrame(FrameError, []byte(message))
}

func (s *vncFrameSink) SendExit(code int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	_ = s.fw.WriteFrame(FrameExit, encodeExitPayload(code))
}

var _ vnc.SessionSink = (*vncFrameSink)(nil)

// serveVNCStreamConn 处理一条 VNC 会话流连接：
// 接收 UI → 内核的 FrameVNCInput，并由会话把画面通过 vncFrameSink 写给该连接。
func (s *Server) serveVNCStreamConn(fw *frameWriter, reader *bufio.Reader, sess *session.Session) {
	drop := func(reason string) {
		_ = fw.WriteFrame(FrameError, []byte(reason))
	}
	vs := sess.VNC()
	if vs == nil {
		drop("VNC session is not available")
		return
	}
	sink := &vncFrameSink{fw: fw}
	vs.Attach(sink)
	defer vs.Detach(sink)

	for {
		typ, payload, err := ReadFrame(reader)
		if err != nil {
			if !errors.Is(err, io.EOF) && !s.isClosed() {
				s.logger.Printf("rpc: vnc stream: read frame: %v", err)
			}
			return
		}
		switch typ {
		case FrameVNCInput:
			if err := dispatchVNCInput(vs, payload); err != nil {
				drop("vnc input: " + err.Error())
				return
			}
		case FrameAttach:
			drop("duplicate attach frame")
		default:
			drop(fmt.Sprintf("unsupported frame type %s from client on VNC stream", typ))
			return
		}
	}
}
