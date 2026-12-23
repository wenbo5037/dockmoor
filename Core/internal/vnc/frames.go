package vnc

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"time"
)

// ErrFrameRingClosed 表示 helper 已关闭或帧环尚未就绪。
var ErrFrameRingClosed = errors.New("vnc: frame ring is closed")

// ErrHelperExited 表示 helper 进程已退出（崩溃或外部终止）。
var ErrHelperExited = errors.New("vnc: helper process exited")

// FrameUpdate 是 core 从共享内存帧环读取到的一次画面更新。
//
// Pixels 是按行紧凑排列的 BGRA8888 像素，仅包含脏矩形 [X, X+Width) × [Y, Y+Height)。
// 当 FullFrame 为 true（首帧、丢帧缺口或元数据异常回退）时，脏矩形为整个画面。
// Go 内核只复制脏矩形像素，不复制整帧；调用方可以把 Pixels 直接交给 DockmoorFrames 或做压缩转发。
type FrameUpdate struct {
	FrameWidth  int
	FrameHeight int
	Stride      int
	Sequence    uint64
	X           int
	Y           int
	Width       int
	Height      int
	FullFrame   bool
	TimestampNs uint64
	Pixels      []byte
}

// ReadPendingFrame 读取帧环中所有 Ready 槽位并合并为一次更新。
// lastSequence 是上一次成功返回的 Sequence（首帧传 0）。
// 多个连续槽位会合并脏矩形并从最新槽位复制对应区域；若序号不连续（消费慢导致丢帧），
// 则回退为整帧复制，保证调用方拿到完整正确的一帧。读取完成后把 Ready 槽位原子归还为 Free。
func (r *FrameRing) ReadPendingFrame(lastSequence uint64) (FrameUpdate, bool, error) {
	if r == nil {
		return FrameUpdate{}, false, ErrFrameRingClosed
	}
	spec := r.spec
	type pendingSlot struct {
		index int
		meta  SlotMeta
	}
	ready := make([]pendingSlot, 0, spec.Slots)
	for i := 0; i < spec.Slots; i++ {
		meta, err := r.SlotMeta(i)
		if err != nil {
			return FrameUpdate{}, false, err
		}
		if meta.State != SlotStateReady {
			continue
		}
		if lastSequence > 0 && meta.Sequence <= lastSequence {
			_, _ = r.CompareSwapSlotState(i, SlotStateReady, SlotStateFree)
			continue
		}
		ready = append(ready, pendingSlot{index: i, meta: meta})
	}
	if len(ready) == 0 {
		return FrameUpdate{}, false, nil
	}
	sort.Slice(ready, func(i, j int) bool {
		if ready[i].meta.Sequence == ready[j].meta.Sequence {
			return ready[i].index < ready[j].index
		}
		return ready[i].meta.Sequence < ready[j].meta.Sequence
	})

	releaseReady := func() {
		for _, slot := range ready {
			_, _ = r.CompareSwapSlotState(slot.index, SlotStateReady, SlotStateFree)
		}
	}

	newest := ready[len(ready)-1]
	if newest.meta.Sequence == 0 {
		releaseReady()
		return FrameUpdate{}, false, errors.New("vnc: frame slot has zero sequence")
	}
	full := lastSequence == 0 || ready[0].meta.Sequence != lastSequence+1
	for i := 1; i < len(ready); i++ {
		if ready[i].meta.Sequence != ready[i-1].meta.Sequence+1 {
			full = true
			break
		}
	}
	x, y, w, h := 0, 0, spec.Width, spec.Height
	if !full {
		for i, slot := range ready {
			m := slot.meta
			rectX, rectY := int(m.DirtyX), int(m.DirtyY)
			rectW, rectH := int(m.DirtyWidth), int(m.DirtyHeight)
			if !validDirtyRect(spec, rectX, rectY, rectW, rectH) {
				full = true
				break
			}
			if i == 0 {
				x, y, w, h = rectX, rectY, rectW, rectH
			} else {
				x, y, w, h = unionRect(x, y, w, h, rectX, rectY, rectW, rectH, spec)
			}
		}
	}
	if full {
		x, y, w, h = 0, 0, spec.Width, spec.Height
	}

	slotData, err := r.SlotData(newest.index)
	if err != nil {
		releaseReady()
		return FrameUpdate{}, false, err
	}
	rowBytes := w * 4
	outLen := rowBytes * h
	if rowBytes <= 0 || h <= 0 || outLen/rowBytes != h {
		releaseReady()
		return FrameUpdate{}, false, fmt.Errorf("vnc: invalid frame rect %dx%d", w, h)
	}
	pixels := make([]byte, outLen)
	if x == 0 && y == 0 && w == spec.Width && h == spec.Height && spec.Stride == rowBytes {
		copy(pixels, slotData[:outLen])
	} else {
		for row := 0; row < h; row++ {
			srcStart := (y+row)*spec.Stride + x*4
			dstStart := row * rowBytes
			copy(pixels[dstStart:dstStart+rowBytes], slotData[srcStart:srcStart+rowBytes])
		}
	}

	update := FrameUpdate{
		FrameWidth:  spec.Width,
		FrameHeight: spec.Height,
		Stride:      spec.Stride,
		Sequence:    newest.meta.Sequence,
		X:           x,
		Y:           y,
		Width:       w,
		Height:      h,
		FullFrame:   full,
		TimestampNs: newest.meta.TimestampNs,
		Pixels:      pixels,
	}
	releaseReady()
	return update, true, nil
}

func validDirtyRect(spec RingSpec, x, y, w, h int) bool {
	return x >= 0 && y >= 0 && w > 0 && h > 0 && x <= spec.Width-w && y <= spec.Height-h
}

func unionRect(ax, ay, aw, ah, bx, by, bw, bh int, spec RingSpec) (int, int, int, int) {
	left := ax
	if bx < left {
		left = bx
	}
	top := ay
	if by < top {
		top = by
	}
	right := ax + aw
	if bx+bw > right {
		right = bx + bw
	}
	bottom := ay + ah
	if by+bh > bottom {
		bottom = by + bh
	}
	if left < 0 {
		left = 0
	}
	if top < 0 {
		top = 0
	}
	if right > spec.Width {
		right = spec.Width
	}
	if bottom > spec.Height {
		bottom = spec.Height
	}
	return left, top, right - left, bottom - top
}

// WaitFrame 轮询共享内存帧环直到有新的画面更新、ctx 结束、helper 退出或 VNC 连接断开。
// 帧环通知不走 JSON；控制通道只用于低频 ping（检测运行期断线）与输入回复。
func (p *HelperProcess) WaitFrame(ctx context.Context, lastSequence uint64) (FrameUpdate, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	ticker := time.NewTicker(2 * time.Millisecond)
	defer ticker.Stop()
	statusTicker := time.NewTicker(200 * time.Millisecond)
	defer statusTicker.Stop()
	for {
		if err := ctx.Err(); err != nil {
			return FrameUpdate{}, err
		}
		// 持 ringMu 读锁读取帧环，确保 Close 不会在复制脏矩形期间 munmap。
		p.ringMu.RLock()
		p.mu.Lock()
		ring := p.ring
		closed := p.closed
		exited := p.exited
		p.mu.Unlock()
		if closed || ring == nil {
			p.ringMu.RUnlock()
			return FrameUpdate{}, ErrFrameRingClosed
		}
		update, ok, err := ring.ReadPendingFrame(lastSequence)
		p.ringMu.RUnlock()
		if err != nil {
			return FrameUpdate{}, err
		}
		if ok {
			return update, nil
		}
		select {
		case <-ctx.Done():
			return FrameUpdate{}, ctx.Err()
		case <-exited:
			return FrameUpdate{}, ErrHelperExited
		case <-statusTicker.C:
			if err := p.Ping(); err != nil {
				select {
				case <-p.Exited():
					return FrameUpdate{}, ErrHelperExited
				default:
				}
				if isHelperErrorCode(err, "disconnected") || isHelperErrorCode(err, "not_connected") {
					return FrameUpdate{}, &ConnectError{Code: "disconnected", Message: helperErrorMessage(err)}
				}
				return FrameUpdate{}, err
			}
		case <-ticker.C:
		}
	}
}
