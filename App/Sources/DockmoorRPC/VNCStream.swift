import Dispatch
import DockmoorFrames
import Foundation

/// VNC 画面 Begin 元数据（固定 52 字节，大端，与 Go `internal/rpc/vnc_frame.go` 对齐）。
public struct VNCFrameBegin: Sendable, Equatable {
    public let sequence: UInt64
    public let timestampNs: UInt64
    public let frameWidth: Int
    public let frameHeight: Int
    public let stride: Int
    public let x: Int
    public let y: Int
    public let width: Int
    public let height: Int
    public let totalBytes: Int
    public let fullFrame: Bool

    public init(
        sequence: UInt64,
        timestampNs: UInt64,
        frameWidth: Int,
        frameHeight: Int,
        stride: Int,
        x: Int,
        y: Int,
        width: Int,
        height: Int,
        fullFrame: Bool
    ) {
        self.sequence = sequence
        self.timestampNs = timestampNs
        self.frameWidth = frameWidth
        self.frameHeight = frameHeight
        self.stride = stride
        self.x = x
        self.y = y
        self.width = width
        self.height = height
        self.totalBytes = width * height * 4
        self.fullFrame = fullFrame
    }
}

/// VNC 流二进制帧编解码（元数据 + 输入事件）。
public enum VNCFrameCodec {
    public static let beginPayloadSize = 52
    public static let inputPayloadSize = 8
    public static let maxFrameWidth = 7680
    public static let maxFrameHeight = 4320
    public static let maxFrameBytes = maxFrameWidth * maxFrameHeight * 4
    public static let maxButtonMask: UInt8 = 0x1F

    public enum CodecError: Error, Sendable, Equatable, LocalizedError {
        case malformed(String)
        case unsupported(String)

        public var errorDescription: String? {
            switch self {
            case .malformed(let reason): return "VNC 帧格式错误：\(reason)"
            case .unsupported(let reason): return "不支持的 VNC 帧：\(reason)"
            }
        }
    }

    /// 解码并校验 Begin 负载（52 字节大端，布局与 RDP Begin 一致）。
    public static func decodeBegin(_ payload: Data) throws -> VNCFrameBegin {
        let b = [UInt8](payload)
        guard b.count == beginPayloadSize else {
            throw CodecError.malformed("begin 负载长度应为 \(beginPayloadSize)，实际 \(b.count)")
        }
        guard b[49] == 0, b[50] == 0, b[51] == 0 else {
            throw CodecError.malformed("begin 保留字节必须为 0")
        }
        let header = VNCFrameBegin(
            sequence: readU64(b, 0),
            timestampNs: readU64(b, 8),
            frameWidth: Int(readU32(b, 16)),
            frameHeight: Int(readU32(b, 20)),
            stride: Int(readU32(b, 24)),
            x: Int(readU32(b, 28)),
            y: Int(readU32(b, 32)),
            width: Int(readU32(b, 36)),
            height: Int(readU32(b, 40)),
            fullFrame: b[48] != 0
        )
        let totalBytes = Int(readU32(b, 44))
        guard header.frameWidth > 0, header.frameHeight > 0,
              header.frameWidth <= maxFrameWidth, header.frameHeight <= maxFrameHeight
        else {
            throw CodecError.unsupported("画面尺寸 \(header.frameWidth)x\(header.frameHeight)")
        }
        guard header.stride >= header.frameWidth * 4 else {
            throw CodecError.malformed("stride \(header.stride) 小于行字节数 \(header.frameWidth * 4)")
        }
        guard header.x >= 0, header.y >= 0, header.width > 0, header.height > 0,
              header.x <= header.frameWidth - header.width,
              header.y <= header.frameHeight - header.height
        else {
            throw CodecError.malformed("脏矩形越界")
        }
        guard header.totalBytes > 0, header.totalBytes <= maxFrameBytes,
              totalBytes == header.totalBytes
        else {
            throw CodecError.malformed("totalBytes \(totalBytes) 与期望 \(header.totalBytes) 不符")
        }
        return header
    }

    /// 把 VNC 输入事件编码为固定 8 字节 `FrameVNCInput` 负载；非法事件返回 nil。
    ///
    /// - key: `[1, down(0/1), 0, 0, keysym u32 BE]`（keysym 非 0）
    /// - pointer: `[2, buttonMask(低 5 位), 0, 0, x u16 BE, y u16 BE]`
    public static func encodeInput(_ event: VNCInputEvent) -> Data? {
        var payload = [UInt8](repeating: 0, count: inputPayloadSize)
        switch event {
        case .key(let keysym, let down):
            guard keysym != 0 else { return nil }
            payload[0] = 1
            payload[1] = down ? 1 : 0
            payload[4] = UInt8((keysym >> 24) & 0xFF)
            payload[5] = UInt8((keysym >> 16) & 0xFF)
            payload[6] = UInt8((keysym >> 8) & 0xFF)
            payload[7] = UInt8(keysym & 0xFF)
        case .pointer(let mask, let x, let y):
            guard mask & ~maxButtonMask == 0 else { return nil }
            guard x >= 0, y >= 0, x <= 0xFFFF, y <= 0xFFFF else { return nil }
            payload[0] = 2
            payload[1] = mask
            payload[4] = UInt8((x >> 8) & 0xFF)
            payload[5] = UInt8(x & 0xFF)
            payload[6] = UInt8((y >> 8) & 0xFF)
            payload[7] = UInt8(y & 0xFF)
        }
        return Data(payload)
    }

    private static func readU32(_ bytes: [UInt8], _ offset: Int) -> UInt32 {
        (UInt32(bytes[offset]) << 24)
            | (UInt32(bytes[offset + 1]) << 16)
            | (UInt32(bytes[offset + 2]) << 8)
            | UInt32(bytes[offset + 3])
    }

    private static func readU64(_ bytes: [UInt8], _ offset: Int) -> UInt64 {
        (UInt64(readU32(bytes, offset)) << 32) | UInt64(readU32(bytes, offset + 4))
    }
}

/// VNC 画面流事件（由 `VNCStream` 在事件队列回调）。
public enum VNCStreamEvent: Sendable {
    case frame(RemoteFrameUpdate)
    case exit(code: Int32)
    case error(String)
    case closed
}

/// VNC 二进制帧流客户端：一条连接绑定一个 VNC 会话（首帧 Attach）。
///
/// 读线程把连续的 `vncBegin + vncChunk…` 重组为完整 `RemoteFrameUpdate`；
/// 写线程把键鼠事件编码为固定 8 字节 `vncInput` 帧串行发送。
/// 内存与负载严格受 `VNCFrameCodec` 上限约束，不经过 JSON/base64。
public final class VNCStream: @unchecked Sendable {
    private let socket: UnixSocket
    private let eventQueue: DispatchQueue
    private let onEvent: @Sendable (VNCStreamEvent) -> Void
    private let ioQueue = DispatchQueue(
        label: "com.wenbo.dockmoor.vnc-stream.read",
        qos: .userInitiated
    )
    private let writeQueue = DispatchQueue(
        label: "com.wenbo.dockmoor.vnc-stream.write",
        qos: .userInitiated
    )
    private let writeLock = NSLock()
    private let stateLock = NSLock()
    private var closed = false

    public init(
        socketPath: String,
        sessionID: String,
        eventQueue: DispatchQueue = .main,
        onEvent: @escaping @Sendable (VNCStreamEvent) -> Void
    ) throws {
        let socket = try UnixSocket(path: socketPath, timeout: nil)
        let attach = try TerminalFrameCodec.encode(type: .attach, payload: Data(sessionID.utf8))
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

    /// 发送 VNC 键鼠输入（异步入写队列；非法或无法编码的事件被忽略）。
    public func send(_ event: VNCInputEvent) {
        guard let payload = VNCFrameCodec.encodeInput(event) else { return }
        writeFrame(type: .vncInput, payload: payload)
    }

    public func close() {
        stateLock.lock()
        if closed {
            stateLock.unlock()
            return
        }
        closed = true
        stateLock.unlock()
        socket.shutdown()
        writeLock.lock()
        socket.close()
        writeLock.unlock()
    }

    private func isClosed() -> Bool {
        stateLock.lock()
        defer { stateLock.unlock() }
        return closed
    }

    private func writeFrame(type: TerminalFrameType, payload: Data) {
        guard let frame = try? TerminalFrameCodec.encode(type: type, payload: payload) else { return }
        writeQueue.async { [self] in
            writeLock.lock()
            defer { writeLock.unlock() }
            guard !isClosed() else { return }
            try? socket.writeAll(frame)
        }
    }

    private func readLoop() {
        var pending: VNCFrameBegin?
        var buffer = Data()
        while true {
            let frame: (type: TerminalFrameType, payload: Data)
            do {
                frame = try TerminalFrameCodec.read(from: socket)
            } catch {
                let intentionallyClosed = isClosed()
                socket.close()
                if intentionallyClosed { return }
                emit(.closed)
                return
            }
            switch frame.type {
            case .vncBegin:
                do {
                    pending = try VNCFrameCodec.decodeBegin(frame.payload)
                    buffer.removeAll(keepingCapacity: false)
                } catch {
                    pending = nil
                    buffer.removeAll(keepingCapacity: false)
                    emit(.error("VNC 帧开始信息无效：\(error.localizedDescription)"))
                }
            case .vncChunk:
                guard let header = pending else {
                    emit(.error("收到 VNC 像素分片但缺少帧开始信息"))
                    continue
                }
                if buffer.count + frame.payload.count > header.totalBytes {
                    pending = nil
                    buffer.removeAll(keepingCapacity: false)
                    emit(.error("VNC 帧像素数据超过声明的总长度"))
                    continue
                }
                buffer.append(frame.payload)
                if buffer.count == header.totalBytes {
                    let update = RemoteFrameUpdate(
                        frameWidth: header.frameWidth,
                        frameHeight: header.frameHeight,
                        stride: header.stride,
                        sequence: header.sequence,
                        x: header.x,
                        y: header.y,
                        width: header.width,
                        height: header.height,
                        fullFrame: header.fullFrame,
                        timestampNs: header.timestampNs,
                        pixels: buffer
                    )
                    pending = nil
                    buffer = Data()
                    emit(.frame(update))
                }
            case .error:
                let message = String(data: frame.payload, encoding: .utf8) ?? "unknown kernel error"
                emit(.error(message))
            case .exit:
                emit(.exit(code: TerminalFrameCodec.decodeExitCode(frame.payload)))
            default:
                emit(.error("unexpected frame type 0x\(String(frame.type.rawValue, radix: 16))"))
            }
        }
    }

    private func emit(_ event: VNCStreamEvent) {
        let handler = onEvent
        let queue = eventQueue
        queue.async { handler(event) }
    }
}
