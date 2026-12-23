//go:build !darwin && !linux

package vnc

import "fmt"

// FrameRing 在暂不支持共享内存映射的平台上保留占位实现，
// 保证 Go 内核可以交叉编译；VNC helper 本身仅随 macOS App 打包。
type FrameRing struct {
	spec   RingSpec
	closed bool
}

// OpenFrameRing 在非 Darwin/Linux 平台上返回不支持错误。
func OpenFrameRing(spec RingSpec) (*FrameRing, error) {
	if err := spec.Validate(); err != nil {
		return nil, err
	}
	return nil, fmt.Errorf("vnc: shared frame ring is not supported on this platform")
}

// Spec 返回帧环布局描述。
func (r *FrameRing) Spec() RingSpec { return r.spec }

// SlotMeta 在占位实现上始终返回未打开错误。
func (r *FrameRing) SlotMeta(i int) (SlotMeta, error) {
	return SlotMeta{}, fmt.Errorf("vnc: frame ring is not open")
}

// SetSlotMeta 在占位实现上始终返回未打开错误。
func (r *FrameRing) SetSlotMeta(i int, meta SlotMeta) error {
	return fmt.Errorf("vnc: frame ring is not open")
}

// SlotState 在占位实现上始终返回未打开错误。
func (r *FrameRing) SlotState(i int) (uint32, error) {
	return 0, fmt.Errorf("vnc: frame ring is not open")
}

// SetSlotState 在占位实现上始终返回未打开错误。
func (r *FrameRing) SetSlotState(i int, state uint32) error {
	return fmt.Errorf("vnc: frame ring is not open")
}

// CompareSwapSlotState 在占位实现上始终返回未打开错误。
func (r *FrameRing) CompareSwapSlotState(i int, old, new uint32) (bool, error) {
	return false, fmt.Errorf("vnc: frame ring is not open")
}

// SlotData 在占位实现上始终返回未打开错误。
func (r *FrameRing) SlotData(i int) ([]byte, error) {
	return nil, fmt.Errorf("vnc: frame ring is not open")
}

// Close 在占位实现上为空操作。
func (r *FrameRing) Close() error {
	r.closed = true
	return nil
}
