//go:build darwin || linux

package rdp

import (
	"encoding/binary"
	"os"
	"testing"
)

func TestOpenFrameRingReadWrite(t *testing.T) {
	spec := newFakeRingSpec(t)
	writeFakeRingFile(t, spec, 0o600)

	ring, err := OpenFrameRing(spec)
	if err != nil {
		t.Fatalf("OpenFrameRing: %v", err)
	}
	defer func() {
		if err := ring.Close(); err != nil {
			t.Errorf("Close: %v", err)
		}
	}()

	if got := ring.Spec(); got != spec {
		t.Fatalf("Spec() = %+v, want %+v", got, spec)
	}
	for i := 0; i < spec.Slots; i++ {
		meta, err := ring.SlotMeta(i)
		if err != nil {
			t.Fatalf("SlotMeta(%d): %v", i, err)
		}
		if meta.State != SlotStateFree || meta.Sequence != 0 {
			t.Fatalf("slot %d initial meta = %+v, want free/zero", i, meta)
		}
	}

	want := SlotMeta{
		State:       SlotStateReady,
		Flags:       1,
		Sequence:    42,
		DirtyX:      5,
		DirtyY:      6,
		DirtyWidth:  32,
		DirtyHeight: 16,
		TimestampNs: 123456789,
		Reserved0:   7,
	}
	if err := ring.SetSlotMeta(2, want); err != nil {
		t.Fatalf("SetSlotMeta: %v", err)
	}
	got, err := ring.SlotMeta(2)
	if err != nil {
		t.Fatalf("SlotMeta(2): %v", err)
	}
	if got != want {
		t.Fatalf("SlotMeta(2) = %+v, want %+v", got, want)
	}

	data, err := ring.SlotData(1)
	if err != nil {
		t.Fatalf("SlotData(1): %v", err)
	}
	if uint64(len(data)) != spec.SlotBytes {
		t.Fatalf("SlotData(1) len = %d, want %d", len(data), spec.SlotBytes)
	}
	copy(data[:4], []byte{0x11, 0x22, 0x33, 0x44})
	dataAgain, err := ring.SlotData(1)
	if err != nil {
		t.Fatalf("SlotData(1) again: %v", err)
	}
	if dataAgain[0] != 0x11 || dataAgain[3] != 0x44 {
		t.Fatalf("slot data write not visible: %x", dataAgain[:4])
	}
	if _, err := ring.SlotData(-1); err == nil {
		t.Fatal("SlotData(-1) succeeded, want error")
	}
	if _, err := ring.SlotData(spec.Slots); err == nil {
		t.Fatal("SlotData(slots) succeeded, want error")
	}
	if _, err := ring.SlotMeta(spec.Slots); err == nil {
		t.Fatal("SlotMeta(slots) succeeded, want error")
	}

	if err := ring.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if err := ring.Close(); err != nil {
		t.Fatalf("second Close: %v", err)
	}
	if _, err := ring.SlotMeta(0); err == nil {
		t.Fatal("SlotMeta after Close succeeded, want error")
	}
	if _, err := ring.SlotData(0); err == nil {
		t.Fatal("SlotData after Close succeeded, want error")
	}
}

func TestOpenFrameRingRejectsBadFiles(t *testing.T) {
	t.Run("permissions", func(t *testing.T) {
		spec := newFakeRingSpec(t)
		writeFakeRingFile(t, spec, 0o644)
		if _, err := OpenFrameRing(spec); err == nil {
			t.Fatal("OpenFrameRing accepted 0644 file, want error")
		}
	})

	t.Run("bad-magic", func(t *testing.T) {
		spec := newFakeRingSpec(t)
		writeFakeRingFile(t, spec, 0o600)
		mutateRingFile(t, spec.Path, 0, func(b []byte) {
			binary.LittleEndian.PutUint32(b, 0xDEADBEEF)
		})
		if _, err := OpenFrameRing(spec); err == nil {
			t.Fatal("OpenFrameRing accepted bad magic, want error")
		}
	})

	t.Run("wrong-slot-count", func(t *testing.T) {
		spec := newFakeRingSpec(t)
		writeFakeRingFile(t, spec, 0o600)
		mutateRingFile(t, spec.Path, 12, func(b []byte) {
			binary.LittleEndian.PutUint32(b, uint32(spec.Slots-1))
		})
		if _, err := OpenFrameRing(spec); err == nil {
			t.Fatal("OpenFrameRing accepted wrong slot count, want error")
		}
	})

	t.Run("truncated", func(t *testing.T) {
		spec := newFakeRingSpec(t)
		writeFakeRingFile(t, spec, 0o600)
		if err := os.Truncate(spec.Path, int64(spec.TotalBytes-1)); err != nil {
			t.Fatalf("Truncate: %v", err)
		}
		if _, err := OpenFrameRing(spec); err == nil {
			t.Fatal("OpenFrameRing accepted truncated file, want error")
		}
	})

	t.Run("symlink", func(t *testing.T) {
		spec := newFakeRingSpec(t)
		writeFakeRingFile(t, spec, 0o600)
		link := spec.Path + "-link"
		if err := os.Symlink(spec.Path, link); err != nil {
			t.Fatalf("Symlink: %v", err)
		}
		spec.Path = link
		if _, err := OpenFrameRing(spec); err == nil {
			t.Fatal("OpenFrameRing accepted symlink, want error")
		}
	})
}

func TestOpenFrameRingRejectsInvalidSpec(t *testing.T) {
	spec := newFakeRingSpec(t)
	spec.Path = ""
	if _, err := OpenFrameRing(spec); err == nil {
		t.Fatal("OpenFrameRing accepted empty path, want error")
	}
}

func mutateRingFile(t *testing.T, path string, offset int64, mutate func([]byte)) {
	t.Helper()
	f, err := os.OpenFile(path, os.O_RDWR, 0)
	if err != nil {
		t.Fatalf("open ring for mutation: %v", err)
	}
	defer f.Close()
	buf := make([]byte, 4)
	if _, err := f.ReadAt(buf, offset); err != nil {
		t.Fatalf("ReadAt: %v", err)
	}
	mutate(buf)
	if _, err := f.WriteAt(buf, offset); err != nil {
		t.Fatalf("WriteAt: %v", err)
	}
}
