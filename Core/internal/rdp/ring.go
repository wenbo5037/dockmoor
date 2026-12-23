// Package rdp 定义 Dockmoor 与独立 RDP helper 进程之间的控制协议，
// 以及二者共享的帧环（frame ring）内存布局。
//
// 包含 helper 控制协议、共享内存帧环（三缓冲 + 脏矩形）、RDP 连接与证书确认，
// 以及 F3 的离屏帧读取与键鼠输入转发。
package rdp

import (
	"encoding/binary"
	"fmt"
)

const (
	// ProtocolVersion 是 helper 控制通道协议版本。不兼容变更必须递增。
	ProtocolVersion = 1

	// HelperVersion 是当前 helper 的版本号。
	HelperVersion = "0.3.0"

	// RingVersion 是共享内存帧环布局版本。
	RingVersion = 1

	// RingMagic 是帧环头部魔数 "DKMR"（小端字节序 D K M R）。
	RingMagic uint32 = 0x444B4D52

	// RingHeaderSize 是帧环头部固定字节数。
	RingHeaderSize = 256

	// RingMetaOffset 是槽位元数据区在共享内存中的起始偏移。
	RingMetaOffset = 64

	// RingSlotMetaSize 是单个槽位元数据固定字节数。
	RingSlotMetaSize = 48

	// RingDataOffset 是像素数据区在共享内存中的起始偏移（页对齐）。
	RingDataOffset = 4096

	// RingFormatBGRA8888 表示 32 位 BGRA 像素（24 位色 RDP 会话常用的 4 字节布局）。
	RingFormatBGRA8888 uint32 = 1

	// RingFormatNameBGRA8888 是格式在 JSON 协议中的名称。
	RingFormatNameBGRA8888 = "bgra8888"

	// 默认尺寸与槽位数：1080p、24 位色、三缓冲。
	DefaultWidth  = 1920
	DefaultHeight = 1080
	DefaultSlots  = 3

	// 硬上限，防止异常参数导致超大共享内存分配。
	MaxWidth     = 7680
	MaxHeight    = 4320
	MaxSlots     = 4
	MaxRingBytes = 512 * 1024 * 1024

	// 槽位状态（F3：Free → Writing → Ready → Free，状态字使用原子读写）。
	SlotStateFree    uint32 = 0
	SlotStateWriting uint32 = 1
	SlotStateReady   uint32 = 2
)

// RingSpec 是 helper 在 hello 中上报、core 用来校验共享内存帧环的描述。
type RingSpec struct {
	Path       string `json:"path"`
	Version    int    `json:"version"`
	Slots      int    `json:"slots"`
	Width      int    `json:"width"`
	Height     int    `json:"height"`
	Stride     int    `json:"stride"`
	Format     string `json:"format"`
	SlotBytes  uint64 `json:"slotBytes"`
	TotalBytes uint64 `json:"totalBytes"`
}

// ComputeRingSpec 根据输入参数计算期望的帧环布局并校验范围。
func ComputeRingSpec(path string, width, height, slots int) (RingSpec, error) {
	if width <= 0 || width > MaxWidth {
		return RingSpec{}, fmt.Errorf("rdp: width %d out of range 1..%d", width, MaxWidth)
	}
	if height <= 0 || height > MaxHeight {
		return RingSpec{}, fmt.Errorf("rdp: height %d out of range 1..%d", height, MaxHeight)
	}
	if slots < 1 || slots > MaxSlots {
		return RingSpec{}, fmt.Errorf("rdp: slots %d out of range 1..%d", slots, MaxSlots)
	}

	stride := width * 4
	slotBytes := uint64(stride) * uint64(height)
	total := uint64(RingDataOffset) + uint64(slots)*slotBytes
	if total > MaxRingBytes {
		return RingSpec{}, fmt.Errorf("rdp: frame ring %d bytes exceeds limit %d", total, MaxRingBytes)
	}

	return RingSpec{
		Path:       path,
		Version:    RingVersion,
		Slots:      slots,
		Width:      width,
		Height:     height,
		Stride:     stride,
		Format:     RingFormatNameBGRA8888,
		SlotBytes:  slotBytes,
		TotalBytes: total,
	}, nil
}

// Validate 校验 RingSpec 自身一致且不越界，不访问文件系统。
func (s RingSpec) Validate() error {
	if s.Path == "" {
		return fmt.Errorf("rdp: frame ring path is empty")
	}
	if s.Version != RingVersion {
		return fmt.Errorf("rdp: unsupported frame ring version %d", s.Version)
	}
	if s.Format != RingFormatNameBGRA8888 {
		return fmt.Errorf("rdp: unsupported frame ring format %q", s.Format)
	}
	want, err := ComputeRingSpec(s.Path, s.Width, s.Height, s.Slots)
	if err != nil {
		return err
	}
	if s.Stride != want.Stride {
		return fmt.Errorf("rdp: frame ring stride %d, want %d", s.Stride, want.Stride)
	}
	if s.SlotBytes != want.SlotBytes {
		return fmt.Errorf("rdp: frame ring slot bytes %d, want %d", s.SlotBytes, want.SlotBytes)
	}
	if s.TotalBytes != want.TotalBytes {
		return fmt.Errorf("rdp: frame ring total bytes %d, want %d", s.TotalBytes, want.TotalBytes)
	}
	return nil
}

// SlotMeta 对应共享内存中的一个槽位描述符（48 字节，小端布局）。
type SlotMeta struct {
	State       uint32
	Flags       uint32
	Sequence    uint64
	DirtyX      uint32
	DirtyY      uint32
	DirtyWidth  uint32
	DirtyHeight uint32
	TimestampNs uint64
	Reserved0   uint64
}

// ringHeader 是解码后的共享内存头部。
type ringHeader struct {
	Magic      uint32
	Version    uint32
	HeaderSize uint32
	SlotCount  uint32
	Width      uint32
	Height     uint32
	Stride     uint32
	Format     uint32
	MetaOffset uint32
	DataOffset uint32
	SlotBytes  uint64
	TotalBytes uint64
	Flags      uint32
}

func decodeRingHeader(data []byte) ringHeader {
	return ringHeader{
		Magic:      binary.LittleEndian.Uint32(data[0:4]),
		Version:    binary.LittleEndian.Uint32(data[4:8]),
		HeaderSize: binary.LittleEndian.Uint32(data[8:12]),
		SlotCount:  binary.LittleEndian.Uint32(data[12:16]),
		Width:      binary.LittleEndian.Uint32(data[16:20]),
		Height:     binary.LittleEndian.Uint32(data[20:24]),
		Stride:     binary.LittleEndian.Uint32(data[24:28]),
		Format:     binary.LittleEndian.Uint32(data[28:32]),
		MetaOffset: binary.LittleEndian.Uint32(data[32:36]),
		DataOffset: binary.LittleEndian.Uint32(data[36:40]),
		SlotBytes:  binary.LittleEndian.Uint64(data[40:48]),
		TotalBytes: binary.LittleEndian.Uint64(data[48:56]),
		Flags:      binary.LittleEndian.Uint32(data[56:60]),
	}
}

func validateRingHeader(data []byte, spec RingSpec) error {
	if err := spec.Validate(); err != nil {
		return err
	}
	if uint64(len(data)) != spec.TotalBytes {
		return fmt.Errorf("rdp: frame ring mapped size %d, want %d", len(data), spec.TotalBytes)
	}
	if len(data) < RingHeaderSize {
		return fmt.Errorf("rdp: frame ring too small: %d bytes", len(data))
	}
	h := decodeRingHeader(data)
	if h.Magic != RingMagic {
		return fmt.Errorf("rdp: frame ring bad magic 0x%08x", h.Magic)
	}
	if h.Version != uint32(spec.Version) {
		return fmt.Errorf("rdp: frame ring header version %d, want %d", h.Version, spec.Version)
	}
	if h.HeaderSize != RingHeaderSize {
		return fmt.Errorf("rdp: frame ring header size %d, want %d", h.HeaderSize, RingHeaderSize)
	}
	if h.SlotCount != uint32(spec.Slots) {
		return fmt.Errorf("rdp: frame ring slot count %d, want %d", h.SlotCount, spec.Slots)
	}
	if h.Width != uint32(spec.Width) || h.Height != uint32(spec.Height) {
		return fmt.Errorf("rdp: frame ring size %dx%d, want %dx%d", h.Width, h.Height, spec.Width, spec.Height)
	}
	if h.Stride != uint32(spec.Stride) {
		return fmt.Errorf("rdp: frame ring header stride %d, want %d", h.Stride, spec.Stride)
	}
	if h.Format != RingFormatBGRA8888 {
		return fmt.Errorf("rdp: frame ring header format %d, want %d", h.Format, RingFormatBGRA8888)
	}
	if h.MetaOffset != RingMetaOffset {
		return fmt.Errorf("rdp: frame ring meta offset %d, want %d", h.MetaOffset, RingMetaOffset)
	}
	if h.DataOffset != RingDataOffset {
		return fmt.Errorf("rdp: frame ring data offset %d, want %d", h.DataOffset, RingDataOffset)
	}
	if h.SlotBytes != spec.SlotBytes {
		return fmt.Errorf("rdp: frame ring slot bytes %d, want %d", h.SlotBytes, spec.SlotBytes)
	}
	if h.TotalBytes != spec.TotalBytes {
		return fmt.Errorf("rdp: frame ring total bytes %d, want %d", h.TotalBytes, spec.TotalBytes)
	}
	if h.Flags != 0 {
		return fmt.Errorf("rdp: frame ring flags 0x%x, want 0", h.Flags)
	}
	if uint64(h.MetaOffset)+uint64(h.SlotCount)*RingSlotMetaSize > RingDataOffset {
		return fmt.Errorf("rdp: frame ring slot metadata overlaps pixel data")
	}
	return nil
}
