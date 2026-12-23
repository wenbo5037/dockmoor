import Dispatch
import Foundation

/// 终端流事件（由 `TerminalStream` 在指定事件队列上回调）。
public enum TerminalEvent: Sendable {
    case data(Data)
    case exit(code: Int32)
    case error(String)
    case closed
}

/// 终端二进制帧流客户端：一条连接绑定一个会话（首帧发送 Attach）。
///
/// 线程模型：
///   - 专用读队列阻塞读取帧并回调事件；
///   - 专用写队列串行发送 Input/Resize 帧，调用方线程不会被 socket 写阻塞；
///   - `close()` 可从任意线程调用，会 shutdown socket 唤醒读队列。
public final class TerminalStream: @unchecked Sendable {
    private let socket: UnixSocket
    private let eventQueue: DispatchQueue
    private let onEvent: @Sendable (TerminalEvent) -> Void
    private let ioQueue = DispatchQueue(
        label: "com.wenbo.dockmoor.terminal-stream.read",
        qos: .userInitiated
    )
    private let writeQueue = DispatchQueue(
        label: "com.wenbo.dockmoor.terminal-stream.write",
        qos: .userInitiated
    )
    private let writeLock = NSLock()
    private let stateLock = NSLock()
    private var closed = false

    /// 连接内核流 socket 并发送 Attach 帧；失败时抛出错误且不保留连接。
    public init(
        socketPath: String,
        sessionID: String,
        eventQueue: DispatchQueue = .main,
        onEvent: @escaping @Sendable (TerminalEvent) -> Void
    ) throws {
        let socket = try UnixSocket(path: socketPath, timeout: nil)
        let attach = try TerminalFrameCodec.encode(
            type: .attach,
            payload: Data(sessionID.utf8)
        )
        do {
            try socket.writeAll(attach)
        } catch {
            socket.close()
            throw error
        }
        self.socket = socket
        self.eventQueue = eventQueue
        self.onEvent = onEvent
        ioQueue.async { [self] in
            readLoop()
        }
    }

    deinit {
        close()
    }

    /// 发送键盘输入帧（异步串行写入）。
    public func sendInput(_ data: Data) {
        guard !data.isEmpty else { return }
        writeFrame(type: .input, payload: data)
    }

    /// 发送窗口尺寸帧（异步串行写入）。
    public func sendResize(cols: UInt16, rows: UInt16) {
        writeFrame(type: .resize, payload: TerminalFrameCodec.encodeResize(cols: cols, rows: rows))
    }

    /// 关闭流：唤醒阻塞读并释放 fd；不会发送 Exit 帧，可重复调用。
    public func close() {
        stateLock.lock()
        if closed {
            stateLock.unlock()
            return
        }
        closed = true
        stateLock.unlock()

        // 先 shutdown 唤醒阻塞中的读/写系统调用（阻塞写会在写线程释放 writeLock 后失败返回），
        // 再在写锁保护下释放 fd，避免关闭正在被 send 使用的描述符。
        socket.shutdown()
        writeLock.lock()
        socket.close()
        writeLock.unlock()
    }

    // MARK: - Private

    private func isClosed() -> Bool {
        stateLock.lock()
        defer { stateLock.unlock() }
        return closed
    }

    private func writeFrame(type: TerminalFrameType, payload: Data) {
        guard let frame = try? TerminalFrameCodec.encode(type: type, payload: payload) else {
            return
        }
        writeQueue.async { [self] in
            writeLock.lock()
            defer { writeLock.unlock() }
            guard !isClosed() else { return }
            try? socket.writeAll(frame)
        }
    }

    private func readLoop() {
        while true {
            let frame: (type: TerminalFrameType, payload: Data)
            do {
                frame = try TerminalFrameCodec.read(from: socket)
            } catch {
                let intentionallyClosed = isClosed()
                socket.close()
                if intentionallyClosed {
                    return
                }
                emit(.closed)
                return
            }

            switch frame.type {
            case .data:
                emit(.data(frame.payload))
            case .exit:
                emit(.exit(code: TerminalFrameCodec.decodeExitCode(frame.payload)))
            case .error:
                let message = String(data: frame.payload, encoding: .utf8) ?? "unknown kernel error"
                emit(.error(message))
            default:
                emit(.error("unexpected frame type 0x\(String(frame.type.rawValue, radix: 16))"))
            }
        }
    }

    private func emit(_ event: TerminalEvent) {
        let handler = onEvent
        let queue = eventQueue
        queue.async {
            handler(event)
        }
    }
}