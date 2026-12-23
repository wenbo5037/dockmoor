package rdp

import (
	"encoding/binary"
	"os"
	"path/filepath"
	"testing"
)

func TestComputeRingSpecDefaults(t *testing.T) {
	spec, err := ComputeRingSpec("/tmp/ring", DefaultWidth, DefaultHeight, DefaultSlots)
	if err != nil {
		t.Fatalf("ComputeRingSpec: %v", err)
	}
	if spec.Version != RingVersion || spec.Format != RingFormatNameBGRA8888 {
		t.Fatalf("unexpected version/format: %+v", spec)
	}
	if spec.Stride != 1920*4 {
		t.Fatalf("stride = %d, want %d", spec.Stride, 1920*4)
	}
	wantSlot := uint64(1920 * 1080 * 4)
	if spec.SlotBytes != wantSlot {
		t.Fatalf("slot bytes = %d, want %d", spec.SlotBytes, wantSlot)
	}
	wantTotal := uint64(RingDataOffset) + uint64(DefaultSlots)*wantSlot
	if spec.TotalBytes != wantTotal {
		t.Fatalf("total bytes = %d, want %d", spec.TotalBytes, wantTotal)
	}
	if err := spec.Validate(); err != nil {
		t.Fatalf("spec.Validate: %v", err)
	}
}

func TestComputeRingSpecRejectsOutOfRange(t *testing.T) {
	cases := []struct {
		name          string
		width, height int
		slots         int
	}{
		{"zero-width", 0, 1080, 3},
		{"negative-width", -1, 1080, 3},
		{"width-too-large", MaxWidth + 1, 1080, 3},
		{"zero-height", 1920, 0, 3},
		{"height-too-large", 1920, MaxHeight + 1, 3},
		{"zero-slots", 1920, 1080, 0},
		{"too-many-slots", 1920, 1080, MaxSlots + 1},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := ComputeRingSpec("/tmp/ring", tc.width, tc.height, tc.slots); err == nil {
				t.Fatalf("ComputeRingSpec(%d, %d, %d) succeeded, want error", tc.width, tc.height, tc.slots)
			}
		})
	}
}

func TestRingSpecValidateRejectsTampering(t *testing.T) {
	base, err := ComputeRingSpec("/tmp/ring", 320, 200, 3)
	if err != nil {
		t.Fatalf("ComputeRingSpec: %v", err)
	}
	mutations := []struct {
		name string
		edit func(*RingSpec)
	}{
		{"empty-path", func(s *RingSpec) { s.Path = "" }},
		{"bad-version", func(s *RingSpec) { s.Version = 2 }},
		{"bad-format", func(s *RingSpec) { s.Format = "rgba8888" }},
		{"bad-stride", func(s *RingSpec) { s.Stride++ }},
		{"bad-slot-bytes", func(s *RingSpec) { s.SlotBytes++ }},
		{"bad-total-bytes", func(s *RingSpec) { s.TotalBytes++ }},
	}
	for _, tc := range mutations {
		t.Run(tc.name, func(t *testing.T) {
			spec := base
			tc.edit(&spec)
			if err := spec.Validate(); err == nil {
				t.Fatalf("Validate() succeeded for tampered spec, want error")
			}
		})
	}
}

func writeFakeRingFile(t *testing.T, spec RingSpec, perm os.FileMode) string {
	t.Helper()
	data := make([]byte, spec.TotalBytes)
	binary.LittleEndian.PutUint32(data[0:4], RingMagic)
	binary.LittleEndian.PutUint32(data[4:8], RingVersion)
	binary.LittleEndian.PutUint32(data[8:12], RingHeaderSize)
	binary.LittleEndian.PutUint32(data[12:16], uint32(spec.Slots))
	binary.LittleEndian.PutUint32(data[16:20], uint32(spec.Width))
	binary.LittleEndian.PutUint32(data[20:24], uint32(spec.Height))
	binary.LittleEndian.PutUint32(data[24:28], uint32(spec.Stride))
	binary.LittleEndian.PutUint32(data[28:32], RingFormatBGRA8888)
	binary.LittleEndian.PutUint32(data[32:36], RingMetaOffset)
	binary.LittleEndian.PutUint32(data[36:40], RingDataOffset)
	binary.LittleEndian.PutUint64(data[40:48], spec.SlotBytes)
	binary.LittleEndian.PutUint64(data[48:56], spec.TotalBytes)
	if err := os.WriteFile(spec.Path, data, 0o600); err != nil {
		t.Fatalf("write fake ring: %v", err)
	}
	if err := os.Chmod(spec.Path, perm); err != nil {
		t.Fatalf("chmod fake ring: %v", err)
	}
	return spec.Path
}

func newFakeRingSpec(t *testing.T) RingSpec {
	t.Helper()
	path := filepath.Join(t.TempDir(), "dockmoor-rdp-ring-fake")
	spec, err := ComputeRingSpec(path, 64, 32, 3)
	if err != nil {
		t.Fatalf("ComputeRingSpec: %v", err)
	}
	return spec
}
