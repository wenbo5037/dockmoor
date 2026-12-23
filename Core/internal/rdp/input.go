package rdp

import (
	"errors"
	"fmt"
)

// KeyEvent 是一次 PC/AT Set 1 扫描码键盘事件。
type KeyEvent struct {
	Scancode uint8
	Extended bool
	Down     bool
}

// UnicodeKeyEvent 是一次 Unicode 键盘事件（用于输入法/特殊字符）。
type UnicodeKeyEvent struct {
	Codepoint uint16
	Down      bool
}

// MouseAction 是鼠标事件语义；helper 会映射为 RDP 指针标志。
type MouseAction string

const (
	MouseMove       MouseAction = "move"
	MouseLeftDown   MouseAction = "left_down"
	MouseLeftUp     MouseAction = "left_up"
	MouseRightDown  MouseAction = "right_down"
	MouseRightUp    MouseAction = "right_up"
	MouseMiddleDown MouseAction = "middle_down"
	MouseMiddleUp   MouseAction = "middle_up"
	MouseWheel      MouseAction = "wheel"
)

// MouseEvent 是一次鼠标事件；X/Y 使用远程桌面像素坐标（左上角原点）。
type MouseEvent struct {
	Action     MouseAction
	X          int
	Y          int
	WheelDelta int // 仅 MouseWheel 使用：正数向上、负数向下，范围 -4..4
}

type helperKeyCommand struct {
	Cmd      string `json:"cmd"`
	ID       int    `json:"id"`
	Scancode uint8  `json:"scancode"`
	Down     bool   `json:"down"`
	Extended bool   `json:"extended"`
}

type helperUnicodeCommand struct {
	Cmd       string `json:"cmd"`
	ID        int    `json:"id"`
	Codepoint uint16 `json:"codepoint"`
	Down      bool   `json:"down"`
}

type helperMouseCommand struct {
	Cmd        string `json:"cmd"`
	ID         int    `json:"id"`
	Action     string `json:"action"`
	X          int    `json:"x"`
	Y          int    `json:"y"`
	WheelDelta int    `json:"wheelDelta"`
}

// Validate 校验键盘事件（不访问 helper 进程）。
func (ev KeyEvent) Validate() error {
	if ev.Scancode == 0 {
		return errors.New("rdp: keyboard scancode must be 1..255")
	}
	return nil
}

// Validate 校验 Unicode 键盘事件（不访问 helper 进程）。
func (ev UnicodeKeyEvent) Validate() error {
	if ev.Codepoint == 0 || (ev.Codepoint >= 0xD800 && ev.Codepoint <= 0xDFFF) {
		return fmt.Errorf("rdp: invalid unicode codepoint U+%04X", ev.Codepoint)
	}
	return nil
}

// Validate 校验鼠标事件坐标与语义（不访问 helper 进程）。
func (ev MouseEvent) Validate(width, height int) error {
	if width <= 0 || height <= 0 {
		return errors.New("rdp: invalid framebuffer size")
	}
	if ev.X < 0 || ev.Y < 0 || ev.X >= width || ev.Y >= height {
		return fmt.Errorf("rdp: mouse coordinate (%d,%d) outside %dx%d", ev.X, ev.Y, width, height)
	}
	switch ev.Action {
	case MouseMove, MouseLeftDown, MouseLeftUp, MouseRightDown, MouseRightUp,
		MouseMiddleDown, MouseMiddleUp:
		if ev.WheelDelta != 0 {
			return errors.New("rdp: wheelDelta is only valid for wheel events")
		}
		return nil
	case MouseWheel:
		if ev.WheelDelta < -4 || ev.WheelDelta > 4 || ev.WheelDelta == 0 {
			return errors.New("rdp: mouse wheel delta must be -4..-1 or 1..4")
		}
		return nil
	default:
		return fmt.Errorf("rdp: unknown mouse action %q", ev.Action)
	}
}

func (p *HelperProcess) sendInputLocked(command any) error {
	if p.closed || p.broken {
		return errors.New("rdp: helper is not running")
	}
	p.nextID++
	id := p.nextID
	switch c := command.(type) {
	case helperKeyCommand:
		c.ID = id
		command = c
	case helperUnicodeCommand:
		c.ID = id
		command = c
	case helperMouseCommand:
		c.ID = id
		command = c
	default:
		return errors.New("rdp: unsupported input command")
	}
	if err := p.writeCommandValueLocked(command); err != nil {
		p.broken = true
		return err
	}
	if _, err := p.readReplyLocked(id, "input_ok", helperCommandTimeout); err != nil {
		return err
	}
	return nil
}

// SendKey 转发一次键盘按下/抬起事件到当前 RDP 会话。
func (p *HelperProcess) SendKey(ev KeyEvent) error {
	if err := ev.Validate(); err != nil {
		return err
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.sendInputLocked(helperKeyCommand{
		Cmd: "input_key", Scancode: ev.Scancode, Down: ev.Down, Extended: ev.Extended,
	})
}

// SendUnicodeKey 转发一次 Unicode 键盘按下/抬起事件。
func (p *HelperProcess) SendUnicodeKey(ev UnicodeKeyEvent) error {
	if err := ev.Validate(); err != nil {
		return err
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.sendInputLocked(helperUnicodeCommand{
		Cmd: "input_unicode", Codepoint: ev.Codepoint, Down: ev.Down,
	})
}

// SendMouse 转发一次鼠标移动、按键或滚轮事件到当前 RDP 会话。
func (p *HelperProcess) SendMouse(ev MouseEvent) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	width := p.hello.Ring.Width
	height := p.hello.Ring.Height
	if width <= 0 || height <= 0 {
		width, height = DefaultWidth, DefaultHeight
	}
	if err := ev.Validate(width, height); err != nil {
		return err
	}
	return p.sendInputLocked(helperMouseCommand{
		Cmd: "input_mouse", Action: string(ev.Action), X: ev.X, Y: ev.Y, WheelDelta: ev.WheelDelta,
	})
}
