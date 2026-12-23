package telnet

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net"
	"strings"
	"testing"
	"time"

	"dockmoor/core/internal/pty"
)

func TestNormalizeConfig(t *testing.T) {
	cfg, err := NormalizeConfig(Config{Host: "  example.com  "})
	if err != nil || cfg.Host != "example.com" || cfg.Port != DefaultPort {
		t.Fatalf("NormalizeConfig default = %+v, %v", cfg, err)
	}
	cfg, err = NormalizeConfig(Config{Host: "[::1]", Port: 2323})
	if err != nil || cfg.Host != "::1" || cfg.Port != 2323 || cfg.Address() != "[::1]:2323" {
		t.Fatalf("NormalizeConfig ipv6 = %+v addr=%q, %v", cfg, cfg.Address(), err)
	}
	cfg, err = NormalizeConfig(Config{Host: "127.0.0.1", Port: 23})
	if err != nil || cfg.Address() != "127.0.0.1:23" {
		t.Fatalf("NormalizeConfig ipv4 = %+v, %v", cfg, err)
	}

	bad := []Config{
		{Host: ""},
		{Host: "   "},
		{Host: "has space"},
		{Host: "bad\nhost"},
		{Host: "-leading"},
		{Host: "a/b"},
		{Host: "user@host"},
		{Host: strings.Repeat("a", MaxHostBytes+1)},
		{Host: "example.com", Port: -1},
		{Host: "example.com", Port: MaxPort + 1},
	}
	for _, cfg := range bad {
		if _, err := NormalizeConfig(cfg); !errors.Is(err, ErrInvalidConfig) {
			t.Fatalf("NormalizeConfig(%+v) error = %v, want ErrInvalidConfig", cfg, err)
		}
	}
}

func tcpPair(t *testing.T) (client, server net.Conn) {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	defer ln.Close()
	accepted := make(chan net.Conn, 1)
	acceptErr := make(chan error, 1)
	go func() {
		conn, err := ln.Accept()
		if err != nil {
			acceptErr <- err
			return
		}
		accepted <- conn
	}()
	client, err = net.Dial("tcp", ln.Addr().String())
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	select {
	case server = <-accepted:
	case err := <-acceptErr:
		client.Close()
		t.Fatalf("accept: %v", err)
	case <-time.After(2 * time.Second):
		client.Close()
		t.Fatal("accept timeout")
	}
	t.Cleanup(func() {
		_ = client.Close()
		_ = server.Close()
	})
	return client, server
}

func negotiationBlock() []byte {
	block := []byte{
		cmdIAC, cmdWILL, optEcho,
		cmdIAC, cmdWILL, optSGA,
		cmdIAC, cmdWILL, 99,
		cmdIAC, cmdDO, optNAWS,
		cmdIAC, cmdDO, optTTYPE,
		cmdIAC, cmdDO, 99,
		cmdIAC, cmdSB, optTTYPE, ttypeSend, cmdIAC, cmdSE,
		'h', 'i', cmdIAC, cmdIAC, '!', '\r', '\n',
	}
	return block
}

func TestNegotiationDataWriteAndResize(t *testing.T) {
	client, server := tcpPair(t)
	p := newConnPTY(client, pty.Size{Cols: 120, Rows: 30})

	serverErr := make(chan error, 1)
	go func() {
		_ = server.SetDeadline(time.Now().Add(4 * time.Second))
		block := negotiationBlock()
		// 跨 TCP 读边界拆分 IAC 序列，验证解析状态保持。
		if _, err := server.Write(block[:1]); err != nil {
			serverErr <- err
			return
		}
		if _, err := server.Write(block[1:]); err != nil {
			serverErr <- err
			return
		}
		expected := bytes.Join([][]byte{
			{cmdIAC, cmdDO, optEcho},
			{cmdIAC, cmdDO, optSGA},
			{cmdIAC, cmdDONT, 99},
			{cmdIAC, cmdWILL, optNAWS},
			{cmdIAC, cmdSB, optNAWS, 0, 120, 0, 30, cmdIAC, cmdSE},
			{cmdIAC, cmdWILL, optTTYPE},
			{cmdIAC, cmdWONT, 99},
			append(append([]byte{cmdIAC, cmdSB, optTTYPE, ttypeIs}, []byte(DefaultTerminalType)...), cmdIAC, cmdSE),
		}, nil)
		got := make([]byte, len(expected))
		if _, err := io.ReadFull(server, got); err != nil {
			serverErr <- err
			return
		}
		if !bytes.Equal(got, expected) {
			serverErr <- errors.New("negotiation response mismatch: " + string(got))
			return
		}

		// Write 必须把字面 0xFF 转义成 IAC IAC。
		input := make([]byte, 4)
		if _, err := io.ReadFull(server, input); err != nil {
			serverErr <- err
			return
		}
		if !bytes.Equal(input, []byte{'a', cmdIAC, cmdIAC, 'b'}) {
			serverErr <- errors.New("escaped input mismatch: " + string(input))
			return
		}

		// Resize 在 NAWS 协商成功后发送窗口大小子协商。
		naws := make([]byte, 9)
		if _, err := io.ReadFull(server, naws); err != nil {
			serverErr <- err
			return
		}
		wantNAWS := []byte{cmdIAC, cmdSB, optNAWS, 0, 80, 0, 24, cmdIAC, cmdSE}
		if !bytes.Equal(naws, wantNAWS) {
			serverErr <- errors.New("resize NAWS mismatch: " + string(naws))
			return
		}
		serverErr <- nil
	}()

	var decoded bytes.Buffer
	readDone := make(chan error, 1)
	go func() {
		buf := make([]byte, 64)
		deadline := time.Now().Add(4 * time.Second)
		for decoded.Len() < len("hi\xff!\r\n") && time.Now().Before(deadline) {
			n, err := p.Read(buf)
			if n > 0 {
				decoded.Write(buf[:n])
			}
			if err != nil {
				readDone <- err
				return
			}
		}
		readDone <- nil
	}()

	if err := <-readDone; err != nil {
		t.Fatalf("Read: %v", err)
	}
	if got, want := decoded.String(), "hi\xff!\r\n"; got != want {
		t.Fatalf("decoded data = %q, want %q", got, want)
	}
	if n, err := p.Write([]byte{'a', 0xFF, 'b'}); err != nil || n != 3 {
		t.Fatalf("Write = (%d,%v), want (3,nil)", n, err)
	}
	if err := p.Resize(pty.Size{Cols: 80, Rows: 24}); err != nil {
		t.Fatalf("Resize: %v", err)
	}
	if err := <-serverErr; err != nil {
		t.Fatalf("server side: %v", err)
	}
	if err := p.Resize(pty.Size{}); err == nil {
		t.Fatal("Resize zero size should fail")
	}
	if p.Pid() != 0 {
		t.Fatalf("Pid = %d, want 0", p.Pid())
	}
	_ = p.Close()
	code, err := p.Wait()
	if err != nil || code != 0 {
		t.Fatalf("Wait after Close = (%d,%v), want (0,nil)", code, err)
	}
}

func TestSubnegotiationLimitAndUnknownCommands(t *testing.T) {
	client, server := tcpPair(t)
	p := newConnPTY(client, pty.Size{Cols: 80, Rows: 24})

	go func() {
		defer server.Close()
		// 单字节命令、超长/未知子协商、非法 IAC 后跟普通字节，随后是正常数据。
		payload := []byte{cmdIAC, cmdNOP, cmdIAC, cmdAYT, cmdIAC, cmdSB, 44}
		payload = append(payload, bytes.Repeat([]byte{'x'}, maxSubnegotiationBytes+16)...)
		payload = append(payload, cmdIAC, cmdSE)
		payload = append(payload, cmdIAC, cmdSB, optTTYPE, ttypeSend, cmdIAC, cmdSE)
		payload = append(payload, []byte("OK")...)
		_, _ = server.Write(payload)
		// 读取 TTYPE 回复，避免对端关闭前未消费。
		buf := make([]byte, 64)
		_ = server.SetReadDeadline(time.Now().Add(time.Second))
		_, _ = server.Read(buf)
	}()

	buf := make([]byte, 16)
	var got []byte
	deadline := time.Now().Add(3 * time.Second)
	for len(got) < 2 && time.Now().Before(deadline) {
		n, err := p.Read(buf)
		got = append(got, buf[:n]...)
		if err != nil {
			t.Fatalf("Read: %v", err)
		}
	}
	if string(got) != "OK" {
		t.Fatalf("decoded = %q, want OK", got)
	}
	// 远端正常关闭：Read 得到 EOF，Wait 返回 0 且无失败原因。
	if _, err := p.Read(buf); !errors.Is(err, io.EOF) {
		t.Fatalf("Read after remote close = %v, want io.EOF", err)
	}
	code, err := p.Wait()
	if err != nil || code != 0 {
		t.Fatalf("Wait = (%d,%v), want (0,nil)", code, err)
	}
	if reason := p.FailureReason(); reason != "" {
		t.Fatalf("FailureReason = %q, want empty", reason)
	}
}

func TestRemoteResetReportsFailure(t *testing.T) {
	client, server := tcpPair(t)
	p := newConnPTY(client, pty.Size{Cols: 80, Rows: 24})
	if tc, ok := server.(*net.TCPConn); ok {
		_ = tc.SetLinger(0)
	}
	_ = server.Close()
	_ = client.SetReadDeadline(time.Now().Add(2 * time.Second))
	buf := make([]byte, 8)
	if _, err := p.Read(buf); err == nil {
		t.Fatal("Read after RST should fail")
	}
	code, err := p.Wait()
	if err != nil || code != -1 {
		t.Fatalf("Wait after RST = (%d,%v), want (-1,nil)", code, err)
	}
	if reason := p.FailureReason(); !strings.Contains(reason, "telnet connection error") {
		t.Fatalf("FailureReason = %q, want connection error", reason)
	}
}

func TestManagerOpenAndConnectFailure(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	port := ln.Addr().(*net.TCPAddr).Port
	go func() {
		conn, err := ln.Accept()
		if err != nil {
			return
		}
		defer conn.Close()
		_, _ = conn.Write([]byte("welcome\r\n"))
		time.Sleep(100 * time.Millisecond)
	}()
	opened, err := NewManagerWithTimeout(2*time.Second).Open(context.Background(), Config{Host: "127.0.0.1", Port: port}, pty.Size{})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	buf := make([]byte, 32)
	_ = opened.(*connPTY).conn.SetReadDeadline(time.Now().Add(2 * time.Second))
	n, err := opened.Read(buf)
	if err != nil {
		t.Fatalf("Read: %v", err)
	}
	if got := string(buf[:n]); got != "welcome\r\n" {
		t.Fatalf("Read = %q", got)
	}
	_ = opened.Close()
	_ = ln.Close()

	// 已释放的本地端口应快速连接失败。
	_, err = NewManagerWithTimeout(500*time.Millisecond).Open(context.Background(), Config{Host: "127.0.0.1", Port: port}, pty.Size{Cols: 80, Rows: 24})
	if err == nil || !strings.Contains(err.Error(), "telnet: connect") {
		t.Fatalf("Open closed port error = %v", err)
	}
	if _, err := NewManager().Open(context.Background(), Config{Host: ""}, pty.Size{Cols: 80, Rows: 24}); !errors.Is(err, ErrInvalidConfig) {
		t.Fatalf("Open invalid config error = %v, want ErrInvalidConfig", err)
	}
}
