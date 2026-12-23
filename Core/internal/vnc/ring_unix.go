//go:build darwin || linux

package vnc

import (
	"encoding/binary"
	"fmt"
	"os"
	"sync/atomic"
	"syscall"
	"unsafe"

	"golang.org/x/sys/unix"
)

// FrameRing 是 core 侧映射的共享内存帧环。
// 生命周期内保持对同一块 MAP_SHARED 内存的读写视图。
type FrameRing struct {
	spec   RingSpec
	data   []byte
	file   *os.File
	closed bool
}

// OpenFrameRing 校验并映射 helper 创建的共享内存帧环文件。
// 文件必须是当前用户所有、权限严格为 0600 的普通文件，且大小与头部完全匹配。
func OpenFrameRing(spec RingSpec) (*FrameRing, error) {
	if err := spec.Validate(); err != nil {
		return nil, err
	}

	info, err := os.Lstat(spec.Path)
	if err != nil {
		return nil, fmt.Errorf("vnc: stat frame ring %s: %w", spec.Path, err)
	}
	if !info.Mode().IsRegular() {
		return nil, fmt.Errorf("vnc: frame ring %s is not a regular file", spec.Path)
	}
	if perm := info.Mode().Perm(); perm != 0o600 {
		return nil, fmt.Errorf("vnc: frame ring %s permissions %04o, want 0600", spec.Path, perm)
	}
	if st, ok := info.Sys().(*syscall.Stat_t); !ok {
		return nil, fmt.Errorf("vnc: frame ring %s: unsupported stat type", spec.Path)
	} else if int(st.Uid) != os.Geteuid() {
		return nil, fmt.Errorf("vnc: frame ring %s owned by uid %d, want %d", spec.Path, st.Uid, os.Geteuid())
	}
	if size := info.Size(); size < 0 || uint64(size) != spec.TotalBytes {
		return nil, fmt.Errorf("vnc: frame ring size %d, want %d", size, spec.TotalBytes)
	}

	file, err := os.OpenFile(spec.Path, os.O_RDWR, 0)
	if err != nil {
		return nil, fmt.Errorf("vnc: open frame ring %s: %w", spec.Path, err)
	}
	// 打开的是路径，映射前再次确认打开后的 fd 仍指向同一普通文件且大小一致，
	// 避免路径在校验与打开之间被替换。
	fdInfo, err := file.Stat()
	if err != nil {
		_ = file.Close()
		return nil, fmt.Errorf("vnc: stat opened frame ring: %w", err)
	}
	if !fdInfo.Mode().IsRegular() || uint64(fdInfo.Size()) != spec.TotalBytes {
		_ = file.Close()
		return nil, fmt.Errorf("vnc: frame ring changed while opening")
	}
	if perm := fdInfo.Mode().Perm(); perm != 0o600 {
		_ = file.Close()
		return nil, fmt.Errorf("vnc: opened frame ring permissions %04o, want 0600", perm)
	}
	if st, ok := fdInfo.Sys().(*syscall.Stat_t); !ok || int(st.Uid) != os.Geteuid() {
		_ = file.Close()
		return nil, fmt.Errorf("vnc: opened frame ring owner mismatch")
	}

	data, err := unix.Mmap(int(file.Fd()), 0, int(spec.TotalBytes),
		unix.PROT_READ|unix.PROT_WRITE, unix.MAP_SHARED)
	if err != nil {
		_ = file.Close()
		return nil, fmt.Errorf("vnc: mmap frame ring: %w", err)
	}

	if err := validateRingHeader(data, spec); err != nil {
		_ = unix.Munmap(data)
		_ = file.Close()
		return nil, err
	}

	return &FrameRing{spec: spec, data: data, file: file}, nil
}

// Spec 返回帧环布局描述。
func (r *FrameRing) Spec() RingSpec {
	return r.spec
}

// SlotMeta 读取第 i 个槽位的元数据。
// state 使用 acquire 原子读；其余字段在 release 写入 state 之前完成，因而读到 Ready 后字段一致。
func (r *FrameRing) SlotMeta(i int) (SlotMeta, error) {
	offset, err := r.slotMetaOffset(i)
	if err != nil {
		return SlotMeta{}, err
	}
	b := r.data[offset : offset+RingSlotMetaSize]
	state := atomic.LoadUint32((*uint32)(unsafe.Pointer(&b[0])))
	return SlotMeta{
		State:       state,
		Flags:       binary.LittleEndian.Uint32(b[4:8]),
		Sequence:    binary.LittleEndian.Uint64(b[8:16]),
		DirtyX:      binary.LittleEndian.Uint32(b[16:20]),
		DirtyY:      binary.LittleEndian.Uint32(b[20:24]),
		DirtyWidth:  binary.LittleEndian.Uint32(b[24:28]),
		DirtyHeight: binary.LittleEndian.Uint32(b[28:32]),
		TimestampNs: binary.LittleEndian.Uint64(b[32:40]),
		Reserved0:   binary.LittleEndian.Uint64(b[40:48]),
	}, nil
}

// SetSlotMeta 写入第 i 个槽位的元数据，并最后以 release 语义发布 state。
// 与 helper 的 __atomic_store_n(..., __ATOMIC_RELEASE) 配对。
func (r *FrameRing) SetSlotMeta(i int, meta SlotMeta) error {
	offset, err := r.slotMetaOffset(i)
	if err != nil {
		return err
	}
	b := r.data[offset : offset+RingSlotMetaSize]
	binary.LittleEndian.PutUint32(b[4:8], meta.Flags)
	binary.LittleEndian.PutUint64(b[8:16], meta.Sequence)
	binary.LittleEndian.PutUint32(b[16:20], meta.DirtyX)
	binary.LittleEndian.PutUint32(b[20:24], meta.DirtyY)
	binary.LittleEndian.PutUint32(b[24:28], meta.DirtyWidth)
	binary.LittleEndian.PutUint32(b[28:32], meta.DirtyHeight)
	binary.LittleEndian.PutUint64(b[32:40], meta.TimestampNs)
	binary.LittleEndian.PutUint64(b[40:48], meta.Reserved0)
	atomic.StoreUint32((*uint32)(unsafe.Pointer(&b[0])), meta.State)
	return nil
}

// SlotState 以 acquire 语义读取槽位状态。
func (r *FrameRing) SlotState(i int) (uint32, error) {
	offset, err := r.slotMetaOffset(i)
	if err != nil {
		return 0, err
	}
	return atomic.LoadUint32((*uint32)(unsafe.Pointer(&r.data[offset]))), nil
}

// SetSlotState 以 release 语义写入槽位状态。
func (r *FrameRing) SetSlotState(i int, state uint32) error {
	offset, err := r.slotMetaOffset(i)
	if err != nil {
		return err
	}
	atomic.StoreUint32((*uint32)(unsafe.Pointer(&r.data[offset])), state)
	return nil
}

// CompareSwapSlotState 原子比较并交换槽位状态，用于消费者把 Ready 槽位归还为 Free。
func (r *FrameRing) CompareSwapSlotState(i int, old, new uint32) (bool, error) {
	offset, err := r.slotMetaOffset(i)
	if err != nil {
		return false, err
	}
	return atomic.CompareAndSwapUint32((*uint32)(unsafe.Pointer(&r.data[offset])), old, new), nil
}

// SlotData 返回第 i 个槽位的像素缓冲区（宽*高*4 字节，BGRA8888）。
func (r *FrameRing) SlotData(i int) ([]byte, error) {
	if r.closed {
		return nil, fmt.Errorf("vnc: frame ring is closed")
	}
	if i < 0 || i >= r.spec.Slots {
		return nil, fmt.Errorf("vnc: slot index %d out of range 0..%d", i, r.spec.Slots-1)
	}
	start := uint64(RingDataOffset) + uint64(i)*r.spec.SlotBytes
	end := start + r.spec.SlotBytes
	return r.data[start:end], nil
}

// Close 解除共享内存映射并关闭底层文件。可重复调用。
func (r *FrameRing) Close() error {
	if r == nil || r.closed {
		return nil
	}
	r.closed = true
	var firstErr error
	if r.data != nil {
		if err := unix.Munmap(r.data); err != nil {
			firstErr = fmt.Errorf("vnc: munmap frame ring: %w", err)
		}
		r.data = nil
	}
	if r.file != nil {
		if err := r.file.Close(); err != nil && firstErr == nil {
			firstErr = fmt.Errorf("vnc: close frame ring file: %w", err)
		}
		r.file = nil
	}
	return firstErr
}

func (r *FrameRing) slotMetaOffset(i int) (int, error) {
	if r.closed {
		return 0, fmt.Errorf("vnc: frame ring is closed")
	}
	if i < 0 || i >= r.spec.Slots {
		return 0, fmt.Errorf("vnc: slot index %d out of range 0..%d", i, r.spec.Slots-1)
	}
	return RingMetaOffset + i*RingSlotMetaSize, nil
}
