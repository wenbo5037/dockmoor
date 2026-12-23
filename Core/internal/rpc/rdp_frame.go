package rpc

import (
	"bufio"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"sync"

	"dockmoor/core/internal/rdp"
	"dockmoor/core/internal/session"
)

// RDP 画面与输入流帧约定：
//   - 内核 → UI：先发 FrameRDPBegin（固定 52 字节元数据，含 totalBytes），
//     紧接着发送若干 FrameRDPChunk，拼接后的总字节数必须等于 totalBytes；
//     像素为紧凑排列的 BGRA8888 脏矩形（宽 * 高 * 4 字节）。
//   - UI → 内核：FrameRDPInput（固定 8 字节），见下方编码说明。
//
// 大画面不走 JSON/base64；每条帧仍受 MaxFramePayload（256 KiB）上限约束。
const (
	// RDPBeginPayloadSize 是 FrameRDPBegin 的固定负载长度。
	RDPBeginPayloadSize = 52
	// RDPInputPayloadSize 是 FrameRDPInput 的固定负载长度。
	RDPInputPayloadSize = 8

	// RDP 输入事件类型（payload[0]）。
	rdpInputKey     byte = 1
	rdpInputUnicode byte = 2
	rdpInputMouse   byte = 3

	// 鼠标动作编码（payload[1]）。
	rdpMouseMove       byte = 1
	rdpMouseLeftDown   byte = 2
	rdpMouseLeftUp     byte = 3
	rdpMouseRightDown  byte = 4
	rdpMouseRightUp    byte = 5
	rdpMouseMiddleDown byte = 6
	rdpMouseMiddleUp   byte = 7
	rdpMouseWheel      byte = 8

	// RDP 帧缓冲尺寸上限与 Go/helper 帧环一致。
	MaxRDPFrameWidth  = 7680
	MaxRDPFrameHeight = 4320
	// MaxRDPFrameBytes 是单次帧更新的最大像素字节数（7680x4320x4，约 126.6 MiB）。
	MaxRDPFrameBytes = MaxRDPFrameWidth * MaxRDPFrameHeight * 4
)

var (
	// ErrRDPFrameMalformed 表示 RDP 流帧负载不合法。
	ErrRDPFrameMalformed = errors.New("rpc: malformed RDP stream frame")
	// ErrRDPFrameUnsupported 表示 FrameRDPBegin 的字段超出保留范围（例如尺寸过大）。
	ErrRDPFrameUnsupported = errors.New("rpc: unsupported RDP stream frame")
)

// rdpFrameHeader 是 FrameRDPBegin 的解析结果。
type rdpFrameHeader struct {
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

func encodeRDPBegin(update rdp.FrameUpdate) []byte {
	buf := make([]byte, RDPBeginPayloadSize)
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

func decodeRDPBegin(payload []byte) (rdpFrameHeader, error) {
	if len(payload) != RDPBeginPayloadSize {
		return rdpFrameHeader{}, fmt.Errorf("%w: begin payload must be %d bytes, got %d", ErrRDPFrameMalformed, RDPBeginPayloadSize, len(payload))
	}
	if payload[49] != 0 || payload[50] != 0 || payload[51] != 0 {
		return rdpFrameHeader{}, fmt.Errorf("%w: reserved bytes must be zero", ErrRDPFrameMalformed)
	}
	h := rdpFrameHeader{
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
	if err := validateRDPHeader(h); err != nil {
		return rdpFrameHeader{}, err
	}
	return h, nil
}

func validateRDPHeader(h rdpFrameHeader) error {
	if h.FrameWidth <= 0 || h.FrameHeight <= 0 || h.FrameWidth > MaxRDPFrameWidth || h.FrameHeight > MaxRDPFrameHeight {
		return fmt.Errorf("%w: frame size %dx%d", ErrRDPFrameUnsupported, h.FrameWidth, h.FrameHeight)
	}
	if h.Stride < h.FrameWidth*4 {
		return fmt.Errorf("%w: stride %d smaller than row bytes %d", ErrRDPFrameMalformed, h.Stride, h.FrameWidth*4)
	}
	if h.X < 0 || h.Y < 0 || h.Width <= 0 || h.Height <= 0 || h.X > h.FrameWidth-h.Width || h.Y > h.FrameHeight-h.Height {
		return fmt.Errorf("%w: dirty rect (%d,%d %dx%d) outside %dx%d", ErrRDPFrameMalformed, h.X, h.Y, h.Width, h.Height, h.FrameWidth, h.FrameHeight)
	}
	expected := int64(h.Width) * int64(h.Height) * 4
	if expected <= 0 || expected > MaxRDPFrameBytes || h.TotalBytes != int(expected) {
		return fmt.Errorf("%w: total bytes %d, want %d", ErrRDPFrameMalformed, h.TotalBytes, expected)
	}
	return nil
}

func validateRDPFrameUpdate(update rdp.FrameUpdate) error {
	h := rdpFrameHeader{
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
	if err := validateRDPHeader(h); err != nil {
		return err
	}
	return nil
}

func mouseActionCode(action rdp.MouseAction) (byte, error) {
	switch action {
	case rdp.MouseMove:
		return rdpMouseMove, nil
	case rdp.MouseLeftDown:
		return rdpMouseLeftDown, nil
	case rdp.MouseLeftUp:
		return rdpMouseLeftUp, nil
	case rdp.MouseRightDown:
		return rdpMouseRightDown, nil
	case rdp.MouseRightUp:
		return rdpMouseRightUp, nil
	case rdp.MouseMiddleDown:
		return rdpMouseMiddleDown, nil
	case rdp.MouseMiddleUp:
		return rdpMouseMiddleUp, nil
	case rdp.MouseWheel:
		return rdpMouseWheel, nil
	default:
		return 0, fmt.Errorf("%w: unknown mouse action %q", ErrRDPFrameMalformed, action)
	}
}

func encodeRDPInputKey(ev rdp.KeyEvent) ([]byte, error) {
	if err := ev.Validate(); err != nil {
		return nil, err
	}
	payload := make([]byte, RDPInputPayloadSize)
	payload[0] = rdpInputKey
	payload[1] = ev.Scancode
	if ev.Down {
		payload[2] |= 1
	}
	if ev.Extended {
		payload[2] |= 2
	}
	return payload, nil
}

func encodeRDPInputUnicode(ev rdp.UnicodeKeyEvent) ([]byte, error) {
	if err := ev.Validate(); err != nil {
		return nil, err
	}
	payload := make([]byte, RDPInputPayloadSize)
	payload[0] = rdpInputUnicode
	if ev.Down {
		payload[1] = 1
	}
	binary.BigEndian.PutUint16(payload[4:6], ev.Codepoint)
	return payload, nil
}

func encodeRDPInputMouse(ev rdp.MouseEvent) ([]byte, error) {
	code, err := mouseActionCode(ev.Action)
	if err != nil {
		return nil, err
	}
	if ev.X < 0 || ev.Y < 0 || ev.X > 0xFFFF || ev.Y > 0xFFFF {
		return nil, fmt.Errorf("rpc: mouse coordinate (%d,%d) out of range", ev.X, ev.Y)
	}
	if ev.Action == rdp.MouseWheel {
		if ev.WheelDelta < -4 || ev.WheelDelta > 4 || ev.WheelDelta == 0 {
			return nil, errors.New("rpc: mouse wheel delta must be -4..-1 or 1..4")
		}
	} else if ev.WheelDelta != 0 {
		return nil, errors.New("rpc: wheelDelta is only valid for wheel events")
	}
	payload := make([]byte, RDPInputPayloadSize)
	payload[0] = rdpInputMouse
	payload[1] = code
	payload[2] = byte(int8(ev.WheelDelta))
	binary.BigEndian.PutUint16(payload[4:6], uint16(ev.X))
	binary.BigEndian.PutUint16(payload[6:8], uint16(ev.Y))
	return payload, nil
}

// dispatchRDPInput 解析一条 FrameRDPInput 并转发给 RDP 会话。
// payload 布局（固定 8 字节，大端）：
//
//	key:     [1, scancode, flags(down=1, extended=2), 0, 0,0,0,0]
//	unicode: [2, down(0/1), 0, 0, codepoint u16, 0, 0]
//	mouse:   [3, action, wheelDelta i8, 0, x u16, y u16]
type rdpInputEvent struct {
	kind    byte
	key     rdp.KeyEvent
	unicode rdp.UnicodeKeyEvent
	mouse   rdp.MouseEvent
}

func decodeRDPInput(payload []byte) (rdpInputEvent, error) {
	if len(payload) != RDPInputPayloadSize {
		return rdpInputEvent{}, fmt.Errorf("%w: input payload must be %d bytes, got %d", ErrRDPFrameMalformed, RDPInputPayloadSize, len(payload))
	}
	switch payload[0] {
	case rdpInputKey:
		if payload[3] != 0 || payload[4] != 0 || payload[5] != 0 || payload[6] != 0 || payload[7] != 0 {
			return rdpInputEvent{}, fmt.Errorf("%w: key input reserved bytes must be zero", ErrRDPFrameMalformed)
		}
		return rdpInputEvent{
			kind: rdpInputKey,
			key: rdp.KeyEvent{
				Scancode: payload[1],
				Down:     payload[2]&1 != 0,
				Extended: payload[2]&2 != 0,
			},
		}, nil
	case rdpInputUnicode:
		if payload[1] > 1 || payload[2] != 0 || payload[3] != 0 || payload[6] != 0 || payload[7] != 0 {
			return rdpInputEvent{}, fmt.Errorf("%w: unicode input reserved bytes must be zero", ErrRDPFrameMalformed)
		}
		return rdpInputEvent{
			kind: rdpInputUnicode,
			unicode: rdp.UnicodeKeyEvent{
				Codepoint: binary.BigEndian.Uint16(payload[4:6]),
				Down:      payload[1] == 1,
			},
		}, nil
	case rdpInputMouse:
		if payload[3] != 0 {
			return rdpInputEvent{}, fmt.Errorf("%w: mouse input reserved byte must be zero", ErrRDPFrameMalformed)
		}
		action, err := mouseActionFromCode(payload[1])
		if err != nil {
			return rdpInputEvent{}, err
		}
		return rdpInputEvent{
			kind: rdpInputMouse,
			mouse: rdp.MouseEvent{
				Action:     action,
				X:          int(binary.BigEndian.Uint16(payload[4:6])),
				Y:          int(binary.BigEndian.Uint16(payload[6:8])),
				WheelDelta: int(int8(payload[2])),
			},
		}, nil
	default:
		return rdpInputEvent{}, fmt.Errorf("%w: unknown input event type %d", ErrRDPFrameMalformed, payload[0])
	}
}

func dispatchRDPInput(sess *rdp.Session, payload []byte) error {
	if sess == nil {
		return errors.New("rpc: RDP session is not available")
	}
	ev, err := decodeRDPInput(payload)
	if err != nil {
		return err
	}
	switch ev.kind {
	case rdpInputKey:
		return sess.SendKey(ev.key)
	case rdpInputUnicode:
		return sess.SendUnicodeKey(ev.unicode)
	case rdpInputMouse:
		return sess.SendMouse(ev.mouse)
	default:
		return fmt.Errorf("%w: unknown input event type %d", ErrRDPFrameMalformed, ev.kind)
	}
}

func mouseActionFromCode(code byte) (rdp.MouseAction, error) {
	switch code {
	case rdpMouseMove:
		return rdp.MouseMove, nil
	case rdpMouseLeftDown:
		return rdp.MouseLeftDown, nil
	case rdpMouseLeftUp:
		return rdp.MouseLeftUp, nil
	case rdpMouseRightDown:
		return rdp.MouseRightDown, nil
	case rdpMouseRightUp:
		return rdp.MouseRightUp, nil
	case rdpMouseMiddleDown:
		return rdp.MouseMiddleDown, nil
	case rdpMouseMiddleUp:
		return rdp.MouseMiddleUp, nil
	case rdpMouseWheel:
		return rdp.MouseWheel, nil
	default:
		return "", fmt.Errorf("%w: unknown mouse action code %d", ErrRDPFrameMalformed, code)
	}
}

// rdpFrameSink 把 rdp.SessionSink 翻译为二进制流帧。
// 一次 SendFrame 的 Begin + 全部 Chunk 在同一把锁内连续写出，避免多帧交错。
type rdpFrameSink struct {
	fw *frameWriter
	mu sync.Mutex
}

func (s *rdpFrameSink) SendFrame(update rdp.FrameUpdate) error {
	if err := validateRDPFrameUpdate(update); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.fw.WriteFrame(FrameRDPBegin, encodeRDPBegin(update)); err != nil {
		return err
	}
	for offset := 0; offset < len(update.Pixels); {
		end := offset + MaxFramePayload
		if end > len(update.Pixels) {
			end = len(update.Pixels)
		}
		if err := s.fw.WriteFrame(FrameRDPChunk, update.Pixels[offset:end]); err != nil {
			return err
		}
		offset = end
	}
	return nil
}

func (s *rdpFrameSink) SendError(message string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.fw.WriteFrame(FrameError, []byte(message))
}

func (s *rdpFrameSink) SendExit(code int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	_ = s.fw.WriteFrame(FrameExit, encodeExitPayload(code))
}

var _ rdp.SessionSink = (*rdpFrameSink)(nil)

// serveRDPStreamConn 在 Attach 已校验后处理一条 RDP 会话流连接：
// 接收 UI → 内核的 FrameRDPInput，并由会话把画面通过 rdpFrameSink 写给该连接。
func (s *Server) serveRDPStreamConn(fw *frameWriter, reader *bufio.Reader, sess *session.Session) {
	drop := func(reason string) {
		_ = fw.WriteFrame(FrameError, []byte(reason))
	}
	rs := sess.RDP()
	if rs == nil {
		drop("RDP session is not available")
		return
	}
	sink := &rdpFrameSink{fw: fw}
	rs.Attach(sink)
	defer rs.Detach(sink)

	for {
		typ, payload, err := ReadFrame(reader)
		if err != nil {
			if !errors.Is(err, io.EOF) && !s.isClosed() {
				s.logger.Printf("rpc: rdp stream: read frame: %v", err)
			}
			return
		}
		switch typ {
		case FrameRDPInput:
			if err := dispatchRDPInput(rs, payload); err != nil {
				drop("rdp input: " + err.Error())
				return
			}
		case FrameAttach:
			drop("duplicate attach frame")
		default:
			drop(fmt.Sprintf("unsupported frame type %s from client on RDP stream", typ))
			return
		}
	}
}
