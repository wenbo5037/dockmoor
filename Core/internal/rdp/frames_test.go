package rdp

import (
	"context"
	"encoding/binary"
	"errors"
	"os"
	"strconv"
	"syscall"
	"testing"
	"time"
)

func TestInputValidation(t *testing.T) {
	if err := (KeyEvent{Scancode: 0x1E, Down: true}).Validate(); err != nil {
		t.Fatalf("valid key rejected: %v", err)
	}
	if err := (KeyEvent{Scancode: 0}).Validate(); err == nil {
		t.Fatal("zero scancode accepted")
	}
	if err := (UnicodeKeyEvent{Codepoint: 'A', Down: true}).Validate(); err != nil {
		t.Fatalf("valid unicode rejected: %v", err)
	}
	if err := (UnicodeKeyEvent{Codepoint: 0xD800, Down: true}).Validate(); err == nil {
		t.Fatal("surrogate codepoint accepted")
	}
	if err := (MouseEvent{Action: MouseLeftDown, X: 10, Y: 20}).Validate(100, 80); err != nil {
		t.Fatalf("valid mouse rejected: %v", err)
	}
	for _, ev := range []MouseEvent{
		{Action: MouseMove, X: -1, Y: 0},
		{Action: MouseMove, X: 100, Y: 0},
		{Action: MouseMove, X: 0, Y: 80},
		{Action: MouseWheel, X: 1, Y: 1, WheelDelta: 0},
		{Action: MouseWheel, X: 1, Y: 1, WheelDelta: 5},
		{Action: MouseLeftDown, X: 1, Y: 1, WheelDelta: 1},
		{Action: MouseAction("bad"), X: 1, Y: 1},
	} {
		if err := ev.Validate(100, 80); err == nil {
			t.Fatalf("invalid mouse accepted: %+v", ev)
		}
	}
}

func newTestFrameRing(t *testing.T, width, height, slots int) (*FrameRing, RingSpec) {
	t.Helper()
	spec, err := ComputeRingSpec("/tmp/dockmoor-rdp-test-ring", width, height, slots)
	if err != nil {
		t.Fatalf("ComputeRingSpec: %v", err)
	}
	data := make([]byte, int(spec.TotalBytes))
	return &FrameRing{spec: spec, data: data}, spec
}

func fillTestSlot(t *testing.T, ring *FrameRing, spec RingSpec, slot int, fill byte) []byte {
	t.Helper()
	pixels, err := ring.SlotData(slot)
	if err != nil {
		t.Fatalf("SlotData(%d): %v", slot, err)
	}
	for i := range pixels {
		pixels[i] = fill
	}
	return pixels
}

func TestReadPendingFrameMergesAndReleases(t *testing.T) {
	ring, spec := newTestFrameRing(t, 8, 6, 3)
	// 首帧：整帧回退。
	fillTestSlot(t, ring, spec, 0, 0x11)
	if err := ring.SetSlotMeta(0, SlotMeta{
		State: SlotStateReady, Sequence: 1, DirtyX: 1, DirtyY: 1, DirtyWidth: 2, DirtyHeight: 2,
		TimestampNs: 100,
	}); err != nil {
		t.Fatalf("SetSlotMeta: %v", err)
	}
	first, ok, err := ring.ReadPendingFrame(0)
	if err != nil || !ok {
		t.Fatalf("ReadPendingFrame(0) ok=%v err=%v", ok, err)
	}
	if !first.FullFrame || first.X != 0 || first.Y != 0 || first.Width != 8 || first.Height != 6 ||
		first.Sequence != 1 || len(first.Pixels) != 8*6*4 || first.Pixels[0] != 0x11 {
		t.Fatalf("first update = %+v", first)
	}
	if state, _ := ring.SlotState(0); state != SlotStateFree {
		t.Fatalf("slot 0 state after read = %d, want Free", state)
	}

	// 连续两帧：合并脏矩形，并从最新槽位复制。
	p0 := fillTestSlot(t, ring, spec, 0, 0x22)
	p1 := fillTestSlot(t, ring, spec, 1, 0x33)
	// 在最新槽位 (4,2)-(6,2) 放一个独特像素（BGRA）。
	off := (2*spec.Stride + 4*4)
	binary.LittleEndian.PutUint32(p1[off:off+4], 0x11223344)
	_ = p0
	if err := ring.SetSlotMeta(0, SlotMeta{
		State: SlotStateReady, Sequence: 2, DirtyX: 1, DirtyY: 1, DirtyWidth: 2, DirtyHeight: 2,
		TimestampNs: 200,
	}); err != nil {
		t.Fatalf("SetSlotMeta: %v", err)
	}
	if err := ring.SetSlotMeta(1, SlotMeta{
		State: SlotStateReady, Sequence: 3, DirtyX: 4, DirtyY: 2, DirtyWidth: 3, DirtyHeight: 1,
		TimestampNs: 300,
	}); err != nil {
		t.Fatalf("SetSlotMeta: %v", err)
	}
	merged, ok, err := ring.ReadPendingFrame(1)
	if err != nil || !ok {
		t.Fatalf("ReadPendingFrame(1) ok=%v err=%v", ok, err)
	}
	// union(1,1,2,2) 与 (4,2,3,1) = (1,1,6,2)
	if merged.FullFrame || merged.X != 1 || merged.Y != 1 || merged.Width != 6 || merged.Height != 2 ||
		merged.Sequence != 3 || len(merged.Pixels) != 6*2*4 {
		t.Fatalf("merged update = %+v", merged)
	}
	relX, relY := 4-1, 2-1
	relOff := relY*merged.Width*4 + relX*4
	if got := binary.LittleEndian.Uint32(merged.Pixels[relOff : relOff+4]); got != 0x11223344 {
		t.Fatalf("merged pixel = 0x%08x, want 0x11223344", got)
	}
	for i := 0; i < spec.Slots; i++ {
		if state, _ := ring.SlotState(i); state != SlotStateFree {
			t.Fatalf("slot %d state after read = %d, want Free", i, state)
		}
	}

	// 序号缺口：丢帧时回退整帧。
	fillTestSlot(t, ring, spec, 0, 0x44)
	fillTestSlot(t, ring, spec, 1, 0x55)
	if err := ring.SetSlotMeta(0, SlotMeta{
		State: SlotStateReady, Sequence: 4, DirtyX: 0, DirtyY: 0, DirtyWidth: 1, DirtyHeight: 1,
	}); err != nil {
		t.Fatalf("SetSlotMeta: %v", err)
	}
	if err := ring.SetSlotMeta(1, SlotMeta{
		State: SlotStateReady, Sequence: 6, DirtyX: 0, DirtyY: 0, DirtyWidth: 1, DirtyHeight: 1,
	}); err != nil {
		t.Fatalf("SetSlotMeta: %v", err)
	}
	gap, ok, err := ring.ReadPendingFrame(3)
	if err != nil || !ok {
		t.Fatalf("ReadPendingFrame(3) ok=%v err=%v", ok, err)
	}
	if !gap.FullFrame || gap.Sequence != 6 || gap.Width != 8 || gap.Height != 6 {
		t.Fatalf("gap update = %+v", gap)
	}
	if gap.Pixels[0] != 0x55 {
		t.Fatalf("gap full frame pixel = 0x%02x, want 0x55", gap.Pixels[0])
	}

	// 过期槽位不重复返回。
	if err := ring.SetSlotMeta(2, SlotMeta{
		State: SlotStateReady, Sequence: 6, DirtyX: 0, DirtyY: 0, DirtyWidth: 1, DirtyHeight: 1,
	}); err != nil {
		t.Fatalf("SetSlotMeta: %v", err)
	}
	if _, ok, err := ring.ReadPendingFrame(6); err != nil || ok {
		t.Fatalf("stale frame read ok=%v err=%v, want no frame", ok, err)
	}
	if state, _ := ring.SlotState(2); state != SlotStateFree {
		t.Fatalf("stale slot state = %d, want Free", state)
	}
}

// TestFramesAndInputLocalServer 由 Scripts/validate-rdp-frames.sh 驱动，连接本地 shadow server 验证真实画面与输入。
func TestFramesAndInputLocalServer(t *testing.T) {
	helperPath := os.Getenv("DOCKMOOR_RDP_HELPER")
	if helperPath == "" {
		t.Skip("DOCKMOOR_RDP_HELPER not set; run via Scripts/validate-rdp-frames.sh")
	}
	port, err := strconv.Atoi(os.Getenv("DOCKMOOR_RDP_TEST_PORT"))
	if err != nil || port < 1 || port > 65535 {
		t.Fatalf("DOCKMOOR_RDP_TEST_PORT invalid: %q", os.Getenv("DOCKMOOR_RDP_TEST_PORT"))
	}
	username := "test"
	domain := "TESTDOM"
	password := []byte("secret")

	ringDir := t.TempDir()
	proc, err := StartHelper(helperPath, HelperOptions{
		RingDir:  ringDir,
		Width:    1920,
		Height:   1080,
		Slots:    3,
		Password: password,
	})
	if err != nil {
		t.Fatalf("StartHelper: %v", err)
	}
	pid := proc.PID()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	result, err := proc.Connect(ctx, ConnectConfig{Host: "127.0.0.1", Port: port, Username: username, Domain: domain},
		func(context.Context, CertificateInfo) (bool, error) { return true, nil })
	if err != nil {
		_ = proc.Close()
		t.Fatalf("Connect: %v", err)
	}
	if result.Width != 1920 || result.Height != 1080 || result.ColorDepth != 32 {
		_ = proc.Close()
		t.Fatalf("Connect result = %+v", result)
	}

	// 首帧：即使尚未收到任何绘制更新，helper 也会发布一次完整离屏缓冲。
	frameCtx, frameCancel := context.WithTimeout(ctx, 12*time.Second)
	first, err := proc.WaitFrame(frameCtx, 0)
	frameCancel()
	if err != nil {
		_ = proc.Close()
		t.Fatalf("WaitFrame(first): %v", err)
	}
	if first.Sequence == 0 || first.FrameWidth != 1920 || first.FrameHeight != 1080 ||
		first.Width != 1920 || first.Height != 1080 || !first.FullFrame ||
		len(first.Pixels) != 1920*1080*4 || first.TimestampNs == 0 {
		_ = proc.Close()
		t.Fatalf("first frame = seq=%d geom=%dx%d rect=(%d,%d %dx%d) full=%v bytes=%d ts=%d",
			first.Sequence, first.FrameWidth, first.FrameHeight, first.X, first.Y,
			first.Width, first.Height, first.FullFrame, len(first.Pixels), first.TimestampNs)
	}
	nonZero := 0
	for _, b := range first.Pixels {
		if b != 0 {
			nonZero++
		}
	}
	t.Logf("first frame: seq=%d bytes=%d nonZeroBytes=%d", first.Sequence, len(first.Pixels), nonZero)

	// 输入转发：发送一次按键按下/抬起、鼠标移动/点击/滚轮与 Unicode。
	if err := proc.SendKey(KeyEvent{Scancode: 0x1E, Down: true}); err != nil {
		_ = proc.Close()
		t.Fatalf("SendKey down: %v", err)
	}
	if err := proc.SendKey(KeyEvent{Scancode: 0x1E, Down: false}); err != nil {
		_ = proc.Close()
		t.Fatalf("SendKey up: %v", err)
	}
	if err := proc.SendUnicodeKey(UnicodeKeyEvent{Codepoint: 'a', Down: true}); err != nil {
		_ = proc.Close()
		t.Fatalf("SendUnicodeKey: %v", err)
	}
	for _, ev := range []MouseEvent{
		{Action: MouseMove, X: 320, Y: 240},
		{Action: MouseLeftDown, X: 320, Y: 240},
		{Action: MouseLeftUp, X: 320, Y: 240},
		{Action: MouseWheel, X: 320, Y: 240, WheelDelta: -1},
	} {
		if err := proc.SendMouse(ev); err != nil {
			_ = proc.Close()
			t.Fatalf("SendMouse(%+v): %v", ev, err)
		}
	}

	// 尝试等待后续更新；shadow server 在静态桌面上可能暂时不推送，超时不算失败，
	// 但若收到则校验脏矩形与序号递增。
	nextCtx, nextCancel := context.WithTimeout(ctx, 3*time.Second)
	next, err := proc.WaitFrame(nextCtx, first.Sequence)
	nextCancel()
	if err == nil {
		if next.Sequence <= first.Sequence || next.FrameWidth != 1920 || next.FrameHeight != 1080 ||
			next.Width <= 0 || next.Height <= 0 || next.X < 0 || next.Y < 0 ||
			next.X+next.Width > 1920 || next.Y+next.Height > 1080 ||
			len(next.Pixels) != next.Width*next.Height*4 {
			_ = proc.Close()
			t.Fatalf("next frame invalid: %+v", next)
		}
		t.Logf("next frame: seq=%d rect=(%d,%d %dx%d) full=%v", next.Sequence, next.X, next.Y, next.Width, next.Height, next.FullFrame)
	} else {
		t.Logf("no additional frame within 3s (server may be static): %v", err)
	}

	if err := proc.Ping(); err != nil {
		_ = proc.Close()
		t.Fatalf("Ping after frames/input: %v", err)
	}
	if err := proc.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if err := syscall.Kill(pid, 0); !errors.Is(err, syscall.ESRCH) {
		t.Fatalf("helper pid %d still alive after Close: %v", pid, err)
	}
	entries, err := os.ReadDir(ringDir)
	if err != nil || len(entries) != 0 {
		t.Fatalf("ring dir leftovers: entries=%v err=%v", entries, err)
	}
}
