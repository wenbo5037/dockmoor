package rdp

import "testing"

func TestNormalizeResolution(t *testing.T) {
	for _, tc := range []struct {
		width, height int
		wantW, wantH  int
		wantLabel     string
	}{
		{0, 0, 1920, 1080, "1080p"},
		{1920, 1080, 1920, 1080, "1080p"},
		{3840, 2160, 3840, 2160, "4K"},
	} {
		got, err := NormalizeResolution(tc.width, tc.height)
		if err != nil {
			t.Fatalf("NormalizeResolution(%d,%d): %v", tc.width, tc.height, err)
		}
		if got.Width != tc.wantW || got.Height != tc.wantH || got.Label != tc.wantLabel {
			t.Fatalf("NormalizeResolution(%d,%d) = %+v", tc.width, tc.height, got)
		}
	}
	for _, tc := range [][2]int{{0, 1080}, {1920, 0}, {3840, 1080}, {1280, 720}, {7680, 4320}, {-1920, -1080}} {
		if _, err := NormalizeResolution(tc[0], tc[1]); err == nil {
			t.Fatalf("NormalizeResolution(%d,%d) succeeded, want error", tc[0], tc[1])
		}
	}
	if _, err := ComputeRingSpec("/probe", Resolution4KWidth, Resolution4KHeight, DefaultSlots); err != nil {
		t.Fatalf("4K ring spec invalid: %v", err)
	}
}
