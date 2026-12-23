import Foundation

/// 终端流二进制帧类型（与 Go 内核 `internal/rpc/frame.go` 对齐）。
public enum TerminalFrameType: UInt8, Sendable {
    /// 内核 → UI：PTY 输出。
    case data = 0x01
    /// UI → 内核：键盘输入。
    case input = 0x02
    /// UI → 内核：终端尺寸（payload：cols u16 BE + rows u16 BE）。
    case resize = 0x03
    /// 内核 → UI：进程退出（payload：exit code int32 BE，-1 表示被信号终止）。
    case exit = 0x04
    /// 内核 → UI：错误消息（UTF-8）。
    case error = 0x05
    /// UI → 内核：绑定会话（payload：session id UTF-8）。
    case attach = 0x06
    /// 内核 → UI：RDP 画面更新元数据（固定 52 字节，大端）。
    case rdpBegin = 0x10
    /// 内核 → UI：RDP 画面像素分片（≤256 KiB，紧凑 BGRA8888）。
    case rdpChunk = 0x11
    /// UI → 内核：RDP 键盘/鼠标输入（固定 8 字节，大端）。
    case rdpInput = 0x12
    /// 内核 → UI：VNC 画面更新元数据（固定 52 字节，大端，布局与 RDP Begin 一致）。
    case vncBegin = 0x20
    /// 内核 → UI：VNC 画面像素分片（≤256 KiB，紧凑 BGRA8888）。
    case vncChunk = 0x21
    /// UI → 内核：VNC 键盘（keysym）/鼠标输入（固定 8 字节，大端）。
    case vncInput = 0x22
}

/// 二进制帧编解码：
///
///     +--------+--------+----------------+----------------+
///     | magic  | type   | flags (u16)    | length (u32)   |
///     +--------+--------+----------------+----------------+
///     | payload (length 字节，上限 maxPayload)            |
///     +----------------------------------------------------+
///
/// 所有多字节字段均为大端序；flags 目前固定为 0。
public enum TerminalFrameCodec {
    public static let magic: UInt8 = 0x00
    public static let headerSize = 8
    public static let maxPayload = 256 * 1024

    public enum CodecError: Error, Sendable, Equatable, LocalizedError {
        case payloadTooLarge(Int)
        case invalidMagic(UInt8)
        case unknownFrameType(UInt8)

        public var errorDescription: String? {
            switch self {
            case .payloadTooLarge(let size):
                return "终端帧负载过大：\(size) 字节"
            case .invalidMagic(let byte):
                return "终端帧 magic 无效：0x\(String(byte, radix: 16))"
            case .unknownFrameType(let raw):
                return "未知的终端帧类型：0x\(String(raw, radix: 16))"
            }
        }
    }

    /// 编码一个完整帧。
    public static func encode(type: TerminalFrameType, payload: Data = Data()) throws -> Data {
        guard payload.count <= maxPayload else {
            throw CodecError.payloadTooLarge(payload.count)
        }
        var frame = Data(capacity: headerSize + payload.count)
        frame.append(magic)
        frame.append(type.rawValue)
        frame.append(0)
        frame.append(0)
        let length = UInt32(payload.count)
        frame.append(UInt8((length >> 24) & 0xFF))
        frame.append(UInt8((length >> 16) & 0xFF))
        frame.append(UInt8((length >> 8) & 0xFF))
        frame.append(UInt8(length & 0xFF))
        frame.append(payload)
        return frame
    }

    /// 从 socket 阻塞读取一个完整帧（仅允许在单一读线程调用；模块内部使用）。
    static func read(from socket: UnixSocket) throws -> (type: TerminalFrameType, payload: Data) {
        let header = try socket.readExact(headerSize)
        let bytes = [UInt8](header)
        guard bytes[0] == magic else {
            throw CodecError.invalidMagic(bytes[0])
        }
        guard let type = TerminalFrameType(rawValue: bytes[1]) else {
            throw CodecError.unknownFrameType(bytes[1])
        }
        let length = (UInt32(bytes[4]) << 24)
            | (UInt32(bytes[5]) << 16)
            | (UInt32(bytes[6]) << 8)
            | UInt32(bytes[7])
        guard Int(length) <= maxPayload else {
            throw CodecError.payloadTooLarge(Int(length))
        }
        let payload = length == 0 ? Data() : try socket.readExact(Int(length))
        return (type, payload)
    }

    /// 编码 Resize 负载（4 字节大端）。
    public static func encodeResize(cols: UInt16, rows: UInt16) -> Data {
        var payload = Data(capacity: 4)
        payload.append(UInt8((cols >> 8) & 0xFF))
        payload.append(UInt8(cols & 0xFF))
        payload.append(UInt8((rows >> 8) & 0xFF))
        payload.append(UInt8(rows & 0xFF))
        return payload
    }

    /// 解码 Exit 负载；长度不为 4 时返回 -1。
    public static func decodeExitCode(_ payload: Data) -> Int32 {
        let bytes = [UInt8](payload)
        guard bytes.count == 4 else { return -1 }
        let raw = (UInt32(bytes[0]) << 24)
            | (UInt32(bytes[1]) << 16)
            | (UInt32(bytes[2]) << 8)
            | UInt32(bytes[3])
        return Int32(bitPattern: raw)
    }
}