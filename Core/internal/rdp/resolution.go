package rdp

import "fmt"

// 允许的 RDP 分辨率档位：默认 1080p；4K 仅在用户于聚焦的 RDP 窗格显式切换时使用。
const (
	ResolutionHDWidth  = 1920
	ResolutionHDHeight = 1080
	Resolution4KWidth  = 3840
	Resolution4KHeight = 2160
	ResolutionHDLabel  = "1080p"
	Resolution4KLabel  = "4K"
)

// Resolution 表示校验后的 RDP 桌面分辨率。
type Resolution struct {
	Width  int
	Height int
	Label  string
}

// NormalizeResolution 将 (0,0) 归一化为默认 1080p，并只接受 1920x1080 与 3840x2160 两档。
func NormalizeResolution(width, height int) (Resolution, error) {
	if width == 0 && height == 0 {
		return Resolution{Width: ResolutionHDWidth, Height: ResolutionHDHeight, Label: ResolutionHDLabel}, nil
	}
	switch {
	case width == ResolutionHDWidth && height == ResolutionHDHeight:
		return Resolution{Width: ResolutionHDWidth, Height: ResolutionHDHeight, Label: ResolutionHDLabel}, nil
	case width == Resolution4KWidth && height == Resolution4KHeight:
		return Resolution{Width: Resolution4KWidth, Height: Resolution4KHeight, Label: Resolution4KLabel}, nil
	default:
		return Resolution{}, fmt.Errorf("rdp: unsupported resolution %dx%d (allowed: 1920x1080, 3840x2160)", width, height)
	}
}
