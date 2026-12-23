package rpc

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"net"
	"sync"
	"time"

	"dockmoor/core/internal/session"
)

// frameWriteTimeout 是单帧写超时：客户端长时间不读时解除阻塞，避免内核 goroutine 永久挂起。
const frameWriteTimeout = 5 * time.Second

// frameWriter 串行化对一条流连接的帧写入（输出泵与流连接读循环都会写）。
type frameWriter struct {
	conn net.Conn
	mu   sync.Mutex
}

func (w *frameWriter) WriteFrame(typ FrameType, payload []byte) error {
	frame, err := EncodeFrame(typ, payload)
	if err != nil {
		return err
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	_ = w.conn.SetWriteDeadline(time.Now().Add(frameWriteTimeout))
	if _, err := w.conn.Write(frame); err != nil {
		return fmt.Errorf("rpc: write %s frame: %w", typ, err)
	}
	return nil
}

// frameSink 把 session.Sink 调用翻译为二进制帧。
type frameSink struct {
	fw *frameWriter
}

func (s *frameSink) SendData(p []byte) error {
	return s.fw.WriteFrame(FrameData, p)
}

func (s *frameSink) SendExit(code int) error {
	return s.fw.WriteFrame(FrameExit, encodeExitPayload(code))
}

func (s *frameSink) SendError(message string) error {
	return s.fw.WriteFrame(FrameError, []byte(message))
}

// serveStreamConn 处理一条终端流连接：首帧必须是 Attach，之后双向转发 Input/Resize 与 Data/Exit/Error。
func (s *Server) serveStreamConn(conn net.Conn, reader *bufio.Reader) {
	fw := &frameWriter{conn: conn}
	drop := func(reason string) {
		_ = fw.WriteFrame(FrameError, []byte(reason))
	}

	// 首帧 Attach 必须在 firstMessageTimeout 内到达；之后清除读截止时间，
	// 允许终端/画面流在无输入时正常空闲。
	_ = conn.SetReadDeadline(time.Now().Add(s.firstMessageDeadline()))
	typ, payload, err := ReadFrame(reader)
	if err != nil {
		if !errors.Is(err, io.EOF) && !s.isClosed() {
			s.logger.Printf("rpc: stream: read attach frame: %v", err)
		}
		return
	}
	_ = conn.SetReadDeadline(time.Time{})
	if typ != FrameAttach {
		drop(fmt.Sprintf("stream must start with attach frame, got %s", typ))
		return
	}
	if s.sessions == nil {
		drop("sessions are not available")
		return
	}
	sess, ok := s.sessions.Get(string(payload))
	if !ok {
		drop("unknown session")
		return
	}
	if sess.Kind() == session.KindRDP {
		s.serveRDPStreamConn(fw, reader, sess)
		return
	}
	if sess.Kind() == session.KindVNC {
		s.serveVNCStreamConn(fw, reader, sess)
		return
	}

	sink := &frameSink{fw: fw}
	sess.Attach(sink)
	defer sess.Detach(sink)

	for {
		typ, payload, err := ReadFrame(reader)
		if err != nil {
			if !errors.Is(err, io.EOF) && !s.isClosed() {
				s.logger.Printf("rpc: stream: read frame: %v", err)
			}
			return
		}
		switch typ {
		case FrameInput:
			if err := sess.WriteInput(payload); err != nil {
				drop("write input: " + err.Error())
				return
			}
		case FrameResize:
			cols, rows, err := decodeResizePayload(payload)
			if err != nil {
				drop(err.Error())
				continue
			}
			if err := sess.Resize(cols, rows); err != nil {
				drop(err.Error())
			}
		case FrameAttach:
			drop("duplicate attach frame")
		default:
			drop(fmt.Sprintf("unsupported frame type %s from client", typ))
		}
	}
}

var _ session.Sink = (*frameSink)(nil)
