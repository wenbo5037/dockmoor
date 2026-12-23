package serial

import (
	"fmt"
	"sync"

	"dockmoor/core/internal/pty"
)

// portPTY 把串口包装为 pty.PTY，供现有会话/二进制帧通道复用。
// 串口没有子进程与窗口尺寸：Pid 为 0，Resize 为空操作，Kill 等价于关闭端口。
type portPTY struct {
	name string
	port Port

	done      chan struct{}
	doneOnce  sync.Once
	closeOnce sync.Once

	mu            sync.Mutex
	closed        bool
	finished      bool
	exitCode      int
	failureReason string
}

func newPortPTY(name string, port Port) pty.PTY {
	return &portPTY{
		name: name,
		port: port,
		done: make(chan struct{}),
	}
}

func (p *portPTY) Read(b []byte) (int, error) {
	n, err := p.port.Read(b)
	if err != nil {
		p.finishIOError(err)
	}
	return n, err
}

func (p *portPTY) Write(b []byte) (int, error) {
	n, err := p.port.Write(b)
	if err != nil {
		p.finishIOError(err)
	}
	return n, err
}

// FailureReason 返回设备断开/I/O 失败的可读原因（正常关闭时为空）。
// 会话层通过可选接口读取它，在 Exit 帧之前发送 Error 帧提示用户。
func (p *portPTY) FailureReason() string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.failureReason
}

// Resize 对串口为空操作：保留会话层统一的终端尺寸接口。
func (p *portPTY) Resize(pty.Size) error { return nil }

// Pid 返回 0：串口不是进程。
func (p *portPTY) Pid() int { return 0 }

// Kill 关闭串口。
func (p *portPTY) Kill() error { return p.Close() }

// Close 关闭串口并唤醒等待中的 Read/Wait；可重复调用。
func (p *portPTY) Close() error {
	var err error
	p.closeOnce.Do(func() {
		p.mu.Lock()
		p.closed = true
		p.mu.Unlock()
		err = p.port.Close()
		p.finishClose()
	})
	return err
}

// Wait 阻塞直到串口被关闭或读写发生 I/O 错误（如设备拔出）。
// 正常关闭返回 0；先发生 I/O 错误时返回 -1。
func (p *portPTY) Wait() (int, error) {
	<-p.done
	p.mu.Lock()
	code := p.exitCode
	p.mu.Unlock()
	return code, nil
}

func (p *portPTY) finishClose() {
	p.mu.Lock()
	p.finished = true
	p.mu.Unlock()
	p.doneOnce.Do(func() { close(p.done) })
}

func (p *portPTY) finishIOError(err error) {
	p.mu.Lock()
	if !p.closed && !p.finished {
		p.finished = true
		p.exitCode = -1
		if p.name != "" {
			p.failureReason = fmt.Sprintf("serial port %s disconnected: %v", p.name, err)
		} else {
			p.failureReason = fmt.Sprintf("serial port disconnected: %v", err)
		}
	}
	p.mu.Unlock()
	p.doneOnce.Do(func() { close(p.done) })
}
