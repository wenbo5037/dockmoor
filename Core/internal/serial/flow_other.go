//go:build !darwin && !linux

package serial

import "fmt"

// applyFlowControl 在非 Unix 平台暂不支持硬件/软件流控配置。
func applyFlowControl(_ string, flow string) error {
	if flow == "none" {
		return nil
	}
	return fmt.Errorf("%w: %q", ErrUnsupportedFlowControl, flow)
}
