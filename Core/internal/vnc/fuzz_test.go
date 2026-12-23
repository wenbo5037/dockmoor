package vnc

import "testing"

func FuzzValidateRingHeader(f *testing.F) {
	spec, err := ComputeRingSpec("/tmp/fuzz-ring", 1, 1, 1)
	if err != nil {
		f.Fatalf("ComputeRingSpec: %v", err)
	}
	f.Add([]byte{})
	f.Add(make([]byte, RingHeaderSize))
	f.Add(make([]byte, 64))
	// 合法头部种子由 RingHeaderSize 缓冲区构造：先构造 4096+4 字节最小映射并写入 magic。
	base := make([]byte, spec.TotalBytes)
	base[0] = 'V'
	base[1] = 'M'
	base[2] = 'K'
	base[3] = 'D'
	f.Add(base[:64])

	f.Fuzz(func(t *testing.T, header []byte) {
		if len(header) > 128 {
			return
		}
		buf := make([]byte, spec.TotalBytes)
		copy(buf, header)
		if err := validateRingHeader(buf, spec); err != nil {
			return
		}
		// 通过校验时 header 必须匹配期望规格。
		h := decodeRingHeader(buf)
		if h.Magic != RingMagic || h.Version != uint32(spec.Version) || h.HeaderSize != RingHeaderSize {
			t.Fatalf("validateRingHeader accepted invalid header: %+v", h)
		}
		if h.Width != uint32(spec.Width) || h.Height != uint32(spec.Height) || h.Stride != uint32(spec.Stride) {
			t.Fatalf("validateRingHeader accepted mismatched geometry: %+v", h)
		}
		if h.SlotCount != uint32(spec.Slots) || h.SlotBytes != spec.SlotBytes || h.TotalBytes != spec.TotalBytes {
			t.Fatalf("validateRingHeader accepted mismatched ring sizes: %+v", h)
		}
		if h.MetaOffset != RingMetaOffset || h.DataOffset != RingDataOffset || h.Flags != 0 {
			t.Fatalf("validateRingHeader accepted bad offsets/flags: %+v", h)
		}
	})
}

func FuzzParseHelperHello(f *testing.F) {
	const pid = 4242
	f.Add([]byte(`{"type":"hello","protocol":1,"helperVersion":"0.2.0","libvncVersion":"0.9.15","pid":4242}`))
	f.Add([]byte(`{"type":"error","code":"bad_version","error":"unsupported"}`))
	f.Add([]byte(`{"type":"hello","protocol":2,"helperVersion":"0.2.0","libvncVersion":"0.9.15","pid":4242}`))
	f.Add([]byte(`{"type":"hello","protocol":1,"helperVersion":"","libvncVersion":"0.9.15","pid":4242}`))
	f.Add([]byte(`{`))

	f.Fuzz(func(t *testing.T, line []byte) {
		if len(line) > 4096 {
			return
		}
		hello, err := parseHelperHello(line, pid)
		if err == nil {
			if hello.Protocol != ProtocolVersion || hello.HelperVersion == "" || hello.LibVNCClientVersion == "" || hello.PID != pid {
				t.Fatalf("parseHelperHello accepted invalid hello: %+v", hello)
			}
		}
	})
}

func FuzzParseHelperReply(f *testing.F) {
	f.Add([]byte(`{"type":"pong","id":3,"ok":true}`))
	f.Add([]byte(`{"type":"error","id":3,"code":"failed","error":"boom"}`))
	f.Add([]byte(`{"type":"pong","id":4,"ok":true}`))
	f.Add([]byte(`{"type":"pong","id":3,"ok":false}`))
	f.Add([]byte(`[]`))

	f.Fuzz(func(t *testing.T, line []byte) {
		if len(line) > 4096 {
			return
		}
		reply, err := parseHelperReply(line, 3, "pong")
		if err == nil {
			if reply.Type != "pong" || reply.ID != 3 || !reply.OK {
				t.Fatalf("parseHelperReply accepted invalid reply: %+v", reply)
			}
			return
		}
		if _, ok := err.(*helperError); !ok {
			// 非结构化错误也应返回可读错误；此处只确保不 panic。
			_ = err.Error()
		}
	})
}
