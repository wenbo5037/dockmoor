package vnc

import (
	"encoding/json"
	"errors"
	"fmt"
)

// MaxButtonMask 是 VNC PointerEvent 允许的按键位掩码（低 5 位：左/中/右/滚轮上/滚轮下）。
const MaxButtonMask uint8 = 0x1f

// KeyEvent 是一次 VNC 键盘事件；Keysym 是 X11 keysym。
type KeyEvent struct {
	Keysym uint32
	Down   bool
}

// PointerEvent 是一次 VNC 指针事件；X/Y 使用远程 framebuffer 像素坐标，
// ButtonMask 低 5 位对应 X11 指针按键状态。
type PointerEvent struct {
	X          int
	Y          int
	ButtonMask uint8
}

// Validate 校验键盘事件。
func (ev KeyEvent) Validate() error {
	if ev.Keysym == 0 {
		return errors.New("vnc: keysym must be non-zero")
	}
	return nil
}

// Validate 校验指针事件坐标与按键掩码。
func (ev PointerEvent) Validate(width, height int) error {
	if width <= 0 || height <= 0 {
		return errors.New("vnc: invalid framebuffer size")
	}
	if ev.X < 0 || ev.Y < 0 || ev.X >= width || ev.Y >= height {
		return fmt.Errorf("vnc: pointer coordinate (%d,%d) outside %dx%d", ev.X, ev.Y, width, height)
	}
	if ev.ButtonMask & ^MaxButtonMask != 0 {
		return fmt.Errorf("vnc: button mask 0x%02x exceeds allowed bits 0x%02x", ev.ButtonMask, MaxButtonMask)
	}
	return nil
}

type keyCommand struct {
	Cmd    string `json:"cmd"`
	ID     int    `json:"id"`
	Keysym uint32 `json:"keysym"`
	Down   bool   `json:"down"`
}

type pointerCommand struct {
	Cmd        string `json:"cmd"`
	ID         int    `json:"id"`
	X          int    `json:"x"`
	Y          int    `json:"y"`
	ButtonMask int    `json:"buttonMask"`
}

// SendKey 转发一次 VNC 键盘按下或抬起事件。
func (p *HelperProcess) SendKey(ev KeyEvent) error {
	if err := ev.Validate(); err != nil {
		return err
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.closed || p.broken {
		return errors.New("vnc: helper is not running")
	}
	p.nextID++
	cmd := keyCommand{Cmd: "input_key", ID: p.nextID, Keysym: ev.Keysym, Down: ev.Down}
	data, err := json.Marshal(cmd)
	if err != nil {
		return fmt.Errorf("vnc: encode helper input_key: %w", err)
	}
	if _, err := p.sendJSONLocked(cmd.ID, data, "input_ok", helperCommandTimeout); err != nil {
		if _, isHelper := asHelperError(err); !isHelper {
			p.broken = true
		}
		return helperErrorToConnectError(err)
	}
	return nil
}

// SendPointer 转发一次 VNC 指针移动/按键事件。
func (p *HelperProcess) SendPointer(ev PointerEvent) error {
	p.mu.Lock()
	ring := p.ring
	p.mu.Unlock()
	if ring == nil {
		return ErrFrameRingClosed
	}
	spec := ring.Spec()
	if err := ev.Validate(spec.Width, spec.Height); err != nil {
		return err
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.closed || p.broken {
		return errors.New("vnc: helper is not running")
	}
	p.nextID++
	cmd := pointerCommand{
		Cmd:        "input_pointer",
		ID:         p.nextID,
		X:          ev.X,
		Y:          ev.Y,
		ButtonMask: int(ev.ButtonMask),
	}
	data, err := json.Marshal(cmd)
	if err != nil {
		return fmt.Errorf("vnc: encode helper input_pointer: %w", err)
	}
	if _, err := p.sendJSONLocked(cmd.ID, data, "input_ok", helperCommandTimeout); err != nil {
		if _, isHelper := asHelperError(err); !isHelper {
			p.broken = true
		}
		return helperErrorToConnectError(err)
	}
	return nil
}

func asHelperError(err error) (*helperError, bool) {
	var he *helperError
	ok := errors.As(err, &he)
	return he, ok
}

func helperErrorToConnectError(err error) error {
	if ce := asConnectError(err); ce != nil {
		return ce
	}
	return err
}
