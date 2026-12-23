package rpc

import (
	"encoding/binary"
	"errors"
	"fmt"
	"io"
)

// 二进制帧协议（终端流连接专用）。
//
// 终端流使用独立的 Unix socket 连接，与 JSON-RPC 控制连接共用同一个
// core.sock 监听：控制连接首字节是 '{'，流连接首字节是 FrameMagic（0x00）。
//
// 帧格式（大端序）：
//
//	+--------+--------+----------------+----------------+
//	| magic  | type   | flags (u16)    | length (u32)   |
//	+--------+--------+----------------+----------------+
//	| payload (length 字节，上限 MaxFramePayload)        |
//	+----------------------------------------------------+
//
// flags 目前固定为 0，保留扩展。
const (
	// FrameMagic 是流连接的首字节，用于和 JSON 控制连接区分。
	FrameMagic byte = 0x00
	// FrameHeaderSize 是帧头固定长度：1 + 1 + 2 + 4。
	FrameHeaderSize = 8
	// MaxFramePayload 是单帧负载上限：256 KiB。
	MaxFramePayload = 256 * 1024
)

// FrameType 是二进制帧类型。
type FrameType byte

const (
	// FrameData：内核 → UI，PTY 输出（任意字节）。
	FrameData FrameType = 0x01
	// FrameInput：UI → 内核，键盘输入（任意字节）。
	FrameInput FrameType = 0x02
	// FrameResize：UI → 内核，终端尺寸（payload：cols u16 BE + rows u16 BE）。
	FrameResize FrameType = 0x03
	// FrameExit：内核 → UI，进程退出（payload：exit code int32 BE，-1 表示被信号终止）。
	FrameExit FrameType = 0x04
	// FrameError：内核 → UI，错误消息（UTF-8 文本）。
	FrameError FrameType = 0x05
	// FrameAttach：UI → 内核，流的首帧，绑定会话（payload：session id UTF-8）。
	FrameAttach FrameType = 0x06
	// FrameRDPBegin：内核 → UI，RDP 帧更新元数据（固定 52 字节，后跟若干 FrameRDPChunk）。
	FrameRDPBegin FrameType = 0x10
	// FrameRDPChunk：内核 → UI，RDP 像素分片（BGRA8888，紧凑脏矩形，单帧上限 MaxFramePayload）。
	FrameRDPChunk FrameType = 0x11
	// FrameRDPInput：UI → 内核，RDP 键鼠输入（固定 8 字节）。
	FrameRDPInput FrameType = 0x12
	// FrameVNCBegin：内核 → UI，VNC 帧更新元数据（固定 52 字节，后跟若干 FrameVNCChunk）。
	FrameVNCBegin FrameType = 0x20
	// FrameVNCChunk：内核 → UI，VNC 像素分片（BGRA8888，紧凑脏矩形，单帧上限 MaxFramePayload）。
	FrameVNCChunk FrameType = 0x21
	// FrameVNCInput：UI → 内核，VNC 键鼠输入（固定 8 字节）。
	FrameVNCInput FrameType = 0x22
)

func (t FrameType) String() string {
	switch t {
	case FrameData:
		return "data"
	case FrameInput:
		return "input"
	case FrameResize:
		return "resize"
	case FrameExit:
		return "exit"
	case FrameError:
		return "error"
	case FrameAttach:
		return "attach"
	case FrameRDPBegin:
		return "rdp_begin"
	case FrameRDPChunk:
		return "rdp_chunk"
	case FrameRDPInput:
		return "rdp_input"
	case FrameVNCBegin:
		return "vnc_begin"
	case FrameVNCChunk:
		return "vnc_chunk"
	case FrameVNCInput:
		return "vnc_input"
	default:
		return fmt.Sprintf("unknown(0x%02x)", byte(t))
	}
}

// 帧编解码错误。
var (
	ErrFrameMagic     = errors.New("rpc: invalid frame magic")
	ErrFrameTooLarge  = errors.New("rpc: frame payload exceeds maximum size")
	ErrFrameMalformed = errors.New("rpc: malformed frame payload")
)

// EncodeFrame 把类型与负载编码为一个完整帧。
func EncodeFrame(typ FrameType, payload []byte) ([]byte, error) {
	if len(payload) > MaxFramePayload {
		return nil, fmt.Errorf("%w: %d bytes", ErrFrameTooLarge, len(payload))
	}
	frame := make([]byte, FrameHeaderSize+len(payload))
	frame[0] = FrameMagic
	frame[1] = byte(typ)
	binary.BigEndian.PutUint16(frame[2:4], 0)
	binary.BigEndian.PutUint32(frame[4:8], uint32(len(payload)))
	copy(frame[FrameHeaderSize:], payload)
	return frame, nil
}

// ReadFrame 从 r 读取一个完整帧。
func ReadFrame(r io.Reader) (FrameType, []byte, error) {
	var header [FrameHeaderSize]byte
	if _, err := io.ReadFull(r, header[:]); err != nil {
		return 0, nil, err
	}
	if header[0] != FrameMagic {
		return 0, nil, fmt.Errorf("%w: 0x%02x", ErrFrameMagic, header[0])
	}
	typ := FrameType(header[1])
	length := binary.BigEndian.Uint32(header[4:8])
	if length > MaxFramePayload {
		return 0, nil, fmt.Errorf("%w: %d bytes", ErrFrameTooLarge, length)
	}
	payload := make([]byte, int(length))
	if _, err := io.ReadFull(r, payload); err != nil {
		return 0, nil, fmt.Errorf("rpc: read frame payload: %w", err)
	}
	return typ, payload, nil
}

// encodeResizePayload 编码终端尺寸：cols u16 BE + rows u16 BE。
func encodeResizePayload(cols, rows uint16) []byte {
	payload := make([]byte, 4)
	binary.BigEndian.PutUint16(payload[0:2], cols)
	binary.BigEndian.PutUint16(payload[2:4], rows)
	return payload
}

// decodeResizePayload 解码终端尺寸。
func decodeResizePayload(payload []byte) (cols, rows uint16, err error) {
	if len(payload) != 4 {
		return 0, 0, fmt.Errorf("%w: resize payload must be 4 bytes, got %d", ErrFrameMalformed, len(payload))
	}
	return binary.BigEndian.Uint16(payload[0:2]), binary.BigEndian.Uint16(payload[2:4]), nil
}

// encodeExitPayload 编码退出码：int32 BE。
func encodeExitPayload(code int) []byte {
	payload := make([]byte, 4)
	binary.BigEndian.PutUint32(payload[0:4], uint32(int32(code)))
	return payload
}

// decodeExitPayload 解码退出码。
func decodeExitPayload(payload []byte) (int, error) {
	if len(payload) != 4 {
		return 0, fmt.Errorf("%w: exit payload must be 4 bytes, got %d", ErrFrameMalformed, len(payload))
	}
	return int(int32(binary.BigEndian.Uint32(payload[0:4]))), nil
}
