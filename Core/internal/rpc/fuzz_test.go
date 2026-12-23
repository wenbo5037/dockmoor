package rpc

import (
	"bytes"
	"testing"
)

func FuzzReadFrame(f *testing.F) {
	f.Add([]byte{})
	f.Add([]byte{FrameMagic, byte(FrameAttach)})
	valid, err := EncodeFrame(FrameInput, []byte("hello"))
	if err != nil {
		f.Fatalf("EncodeFrame: %v", err)
	}
	f.Add(valid)
	f.Add([]byte{0x01, 0x02, 0x03, 0x04, 0x05, 0x06, 0x07, 0x08})
	f.Add([]byte{FrameMagic, byte(FrameData), 0, 0, 0x7f, 0xff, 0xff, 0xff})

	f.Fuzz(func(t *testing.T, data []byte) {
		// 限制单次输入规模，避免 fuzz 引擎以超大输入拖慢测试；协议本身有 256 KiB 上限。
		if len(data) > MaxFramePayload+16 {
			return
		}
		typ, payload, err := ReadFrame(bytes.NewReader(data))
		if err == nil {
			if len(payload) > MaxFramePayload {
				t.Fatalf("ReadFrame returned payload %d > max %d", len(payload), MaxFramePayload)
			}
			if len(data) < FrameHeaderSize+len(payload) {
				t.Fatalf("ReadFrame succeeded with truncated input: data=%d payload=%d", len(data), len(payload))
			}
			_ = typ
		}
	})
}

func FuzzParseControlRequest(f *testing.F) {
	f.Add([]byte(`{"jsonrpc":"2.0","id":1,"method":"ping"}`))
	f.Add([]byte(`{"jsonrpc":"2.0","method":"handshake","params":{"protocolVersion":1}}`))
	f.Add([]byte(`{"jsonrpc":"2.0","id":null,"method":"host.list","params":{}}`))
	f.Add([]byte(`[]`))
	f.Add([]byte(`{"jsonrpc":"2.0","id":1,"method":""}`))
	f.Add([]byte(`{`))

	f.Fuzz(func(t *testing.T, data []byte) {
		if len(data) > MaxControlMessageBytes+64 {
			return
		}
		req, resp := parseControlRequest(data)
		if resp == nil {
			if req.JSONRPC != "2.0" || req.Method == "" {
				t.Fatalf("accepted invalid request envelope: %+v", req)
			}
			return
		}
		if resp.JSONRPC != "2.0" || resp.Error == nil {
			t.Fatalf("invalid error response for rejected request: %+v", resp)
		}
		if resp.Error.Code != CodeParseError && resp.Error.Code != CodeInvalidRequest {
			t.Fatalf("unexpected error code %d", resp.Error.Code)
		}
	})
}

func FuzzDecodeVNCBegin(f *testing.F) {
	f.Add(make([]byte, VNCBeginPayloadSize))
	seed := make([]byte, VNCBeginPayloadSize)
	seed[0] = 1
	seed[16] = 0
	seed[17] = 0
	seed[18] = 0
	seed[19] = 80
	seed[20] = 0
	seed[21] = 0
	seed[22] = 0
	seed[23] = 60
	seed[24] = 0
	seed[25] = 0
	seed[26] = 1
	seed[27] = 64
	seed[36] = 0
	seed[37] = 0
	seed[38] = 0
	seed[39] = 80
	seed[41] = 60
	seed[44] = 0
	seed[45] = 0
	seed[46] = 0x4b
	seed[47] = 0x00
	seed[48] = 1
	f.Add(seed)
	f.Add(make([]byte, VNCBeginPayloadSize+4))

	f.Fuzz(func(t *testing.T, payload []byte) {
		if len(payload) > 256 {
			return
		}
		h, err := decodeVNCBegin(payload)
		if err != nil {
			return
		}
		if h.FrameWidth <= 0 || h.FrameWidth > MaxVNCFrameWidth || h.FrameHeight <= 0 || h.FrameHeight > MaxVNCFrameHeight {
			t.Fatalf("decoded out-of-range frame size %dx%d", h.FrameWidth, h.FrameHeight)
		}
		if h.Width <= 0 || h.Height <= 0 || h.X < 0 || h.Y < 0 {
			t.Fatalf("decoded invalid dirty rect: %+v", h)
		}
		if h.X+h.Width > h.FrameWidth || h.Y+h.Height > h.FrameHeight {
			t.Fatalf("decoded dirty rect outside frame: %+v", h)
		}
		if h.TotalBytes != h.Width*h.Height*4 || h.TotalBytes > MaxVNCFrameBytes {
			t.Fatalf("decoded invalid total bytes: %+v", h)
		}
	})
}

func FuzzDecodeRDPBegin(f *testing.F) {
	f.Add(make([]byte, RDPBeginPayloadSize))
	seed := make([]byte, RDPBeginPayloadSize)
	seed[19] = 80
	seed[23] = 60
	seed[26] = 1
	seed[27] = 64
	seed[39] = 80
	seed[43] = 60
	seed[46] = 0x4b
	seed[47] = 0x00
	seed[48] = 1
	f.Add(seed)
	f.Add(make([]byte, RDPBeginPayloadSize+4))

	f.Fuzz(func(t *testing.T, payload []byte) {
		if len(payload) > 256 {
			return
		}
		h, err := decodeRDPBegin(payload)
		if err != nil {
			return
		}
		if h.FrameWidth <= 0 || h.FrameWidth > MaxRDPFrameWidth || h.FrameHeight <= 0 || h.FrameHeight > MaxRDPFrameHeight {
			t.Fatalf("decoded out-of-range frame size %dx%d", h.FrameWidth, h.FrameHeight)
		}
		if h.Width <= 0 || h.Height <= 0 || h.X < 0 || h.Y < 0 {
			t.Fatalf("decoded invalid dirty rect: %+v", h)
		}
		if h.X+h.Width > h.FrameWidth || h.Y+h.Height > h.FrameHeight {
			t.Fatalf("decoded dirty rect outside frame: %+v", h)
		}
		if h.TotalBytes != h.Width*h.Height*4 || h.TotalBytes > MaxRDPFrameBytes {
			t.Fatalf("decoded invalid total bytes: %+v", h)
		}
	})
}

func FuzzDecodeVNCInput(f *testing.F) {
	f.Add([]byte{0, 0, 0, 0, 0, 0, 0, 0})
	f.Add([]byte{vncInputKey, 1, 0, 0, 0xff, 0x0d, 0, 0})
	f.Add([]byte{vncInputPointer, 0x1f, 0, 0, 0x07, 0x7f, 0x04, 0x37})
	f.Add([]byte{99, 0, 0, 0, 0, 0, 0, 0})
	f.Add([]byte{1, 0, 0})

	f.Fuzz(func(t *testing.T, payload []byte) {
		if len(payload) > 256 {
			return
		}
		ev, err := decodeVNCInput(payload)
		if err != nil {
			return
		}
		if len(payload) != VNCInputPayloadSize {
			t.Fatalf("decodeVNCInput accepted payload length %d", len(payload))
		}
		switch ev.kind {
		case vncInputKey:
			if ev.key.Keysym == 0 && ev.key.Down {
				// 允许按键 keysym 为 0 与否由上层校验；这里仅确保结构合法。
			}
		case vncInputPointer:
			if ev.pointer.X < 0 || ev.pointer.X > 0xFFFF || ev.pointer.Y < 0 || ev.pointer.Y > 0xFFFF {
				t.Fatalf("decodeVNCInput accepted out-of-range pointer: %+v", ev.pointer)
			}
		default:
			t.Fatalf("decodeVNCInput accepted unknown kind %d", ev.kind)
		}
	})
}

func FuzzDecodeRDPInput(f *testing.F) {
	f.Add([]byte{0, 0, 0, 0, 0, 0, 0, 0})
	f.Add([]byte{rdpInputKey, 0x1c, 1, 0, 0, 0, 0, 0})
	f.Add([]byte{rdpInputUnicode, 1, 0, 0, 0x00, 0x41, 0, 0})
	f.Add([]byte{rdpInputMouse, rdpMouseLeftDown, 0, 0, 0x01, 0x00, 0x02, 0x00})
	f.Add([]byte{99, 0, 0, 0, 0, 0, 0, 0})
	f.Add([]byte{1, 0})

	f.Fuzz(func(t *testing.T, payload []byte) {
		if len(payload) > 256 {
			return
		}
		ev, err := decodeRDPInput(payload)
		if err != nil {
			return
		}
		if len(payload) != RDPInputPayloadSize {
			t.Fatalf("decodeRDPInput accepted payload length %d", len(payload))
		}
		switch ev.kind {
		case rdpInputKey:
			if ev.key.Scancode == 0 && ev.key.Extended {
				// 无额外约束；仅确保结构被接受。
			}
		case rdpInputUnicode:
		case rdpInputMouse:
			if ev.mouse.X < 0 || ev.mouse.X > 0xFFFF || ev.mouse.Y < 0 || ev.mouse.Y > 0xFFFF {
				t.Fatalf("decodeRDPInput accepted out-of-range mouse: %+v", ev.mouse)
			}
		default:
			t.Fatalf("decodeRDPInput accepted unknown kind %d", ev.kind)
		}
	})
}
