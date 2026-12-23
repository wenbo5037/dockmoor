import Foundation

/// 与 Go 内核 `internal/rpc/protocol.go` 对齐的协议常量与消息类型。
public enum RPCProtocol {
    /// 控制协议版本，握手时双方必须一致。
    public static let version = 1
    /// 单条控制消息（含换行）硬上限：1 MiB。
    public static let maxMessageBytes = 1 << 20
    /// run 目录下的 socket 文件名。
    public static let socketFileName = "core.sock"
}

/// handshake 请求参数。
public struct RPCHandshakeParams: Codable, Sendable, Equatable {
    public let protocolVersion: Int
    public let client: String
    public let clientVersion: String

    public init(
        protocolVersion: Int = RPCProtocol.version,
        client: String,
        clientVersion: String
    ) {
        self.protocolVersion = protocolVersion
        self.client = client
        self.clientVersion = clientVersion
    }
}

/// handshake 响应结果。
public struct RPCHandshakeResult: Codable, Sendable, Equatable {
    public let protocolVersion: Int
    public let coreVersion: String
    public let platform: String
    public let pid: Int32

    public init(protocolVersion: Int, coreVersion: String, platform: String, pid: Int32) {
        self.protocolVersion = protocolVersion
        self.coreVersion = coreVersion
        self.platform = platform
        self.pid = pid
    }
}

/// ping 响应结果。
public struct RPCPingResult: Codable, Sendable, Equatable {
    public let pong: Bool
    public let coreVersion: String
    public let uptimeMs: Int64

    public init(pong: Bool, coreVersion: String, uptimeMs: Int64) {
        self.pong = pong
        self.coreVersion = coreVersion
        self.uptimeMs = uptimeMs
    }
}

/// shutdown 响应结果。
public struct RPCShutdownResult: Codable, Sendable, Equatable {
    public let ok: Bool

    public init(ok: Bool) {
        self.ok = ok
    }
}

/// session.create / session.get 响应结果（与 Go 内核 session.Info 对齐）。
///
/// `state`：`connecting` / `running` / `exited` / `failed`；`error` 仅在失败时给出脱敏原因。
public struct RPCSessionInfo: Codable, Sendable, Equatable {
    public let sessionId: String
    public let kind: String
    public let state: String?
    public let pid: Int32
    public let cols: UInt16
    public let rows: UInt16
    public let width: Int?
    public let height: Int?
    public let error: String?

    public init(
        sessionId: String,
        kind: String,
        state: String? = nil,
        pid: Int32,
        cols: UInt16,
        rows: UInt16,
        width: Int? = nil,
        height: Int? = nil,
        error: String? = nil
    ) {
        self.sessionId = sessionId
        self.kind = kind
        self.state = state
        self.pid = pid
        self.cols = cols
        self.rows = rows
        self.width = width
        self.height = height
        self.error = error
    }
}

/// host.list 返回的一台主机（与 Go 内核 storage.Host 对齐；不含任何凭据）。
public struct RPCHost: Decodable, Sendable, Equatable, Identifiable {
    public let id: Int64
    public let name: String
    public let hostname: String
    public let port: Int
    public let username: String
    public let rdpPort: Int
    public let rdpUsername: String
    public let rdpDomain: String
    public let vncRemoteHost: String
    public let vncRemotePort: Int
    public let favorite: Bool
    public let lastUsedAt: String
    public let groupId: Int64?
    public let tags: [String]
    public let notes: String
    public let createdAt: String
    public let updatedAt: String

    private enum CodingKeys: String, CodingKey {
        case id, name, hostname, port, username
        case rdpPort, rdpUsername, rdpDomain
        case vncRemoteHost, vncRemotePort
        case favorite, lastUsedAt
        case groupId, tags, notes, createdAt, updatedAt
    }

    public init(from decoder: Decoder) throws {
        let container = try decoder.container(keyedBy: CodingKeys.self)
        self.id = try container.decode(Int64.self, forKey: .id)
        self.name = try container.decode(String.self, forKey: .name)
        self.hostname = try container.decode(String.self, forKey: .hostname)
        self.port = try container.decodeIfPresent(Int.self, forKey: .port) ?? 22
        self.username = try container.decodeIfPresent(String.self, forKey: .username) ?? ""
        self.rdpPort = try container.decodeIfPresent(Int.self, forKey: .rdpPort) ?? 3389
        self.rdpUsername = try container.decodeIfPresent(String.self, forKey: .rdpUsername) ?? ""
        self.rdpDomain = try container.decodeIfPresent(String.self, forKey: .rdpDomain) ?? ""
        self.vncRemoteHost = try container.decodeIfPresent(String.self, forKey: .vncRemoteHost) ?? "127.0.0.1"
        self.vncRemotePort = try container.decodeIfPresent(Int.self, forKey: .vncRemotePort) ?? 5900
        self.favorite = try container.decodeIfPresent(Bool.self, forKey: .favorite) ?? false
        self.lastUsedAt = try container.decodeIfPresent(String.self, forKey: .lastUsedAt) ?? ""
        self.groupId = try container.decodeIfPresent(Int64.self, forKey: .groupId)
        self.tags = try container.decodeIfPresent([String].self, forKey: .tags) ?? []
        self.notes = try container.decodeIfPresent(String.self, forKey: .notes) ?? ""
        self.createdAt = try container.decodeIfPresent(String.self, forKey: .createdAt) ?? ""
        self.updatedAt = try container.decodeIfPresent(String.self, forKey: .updatedAt) ?? ""
    }
}

/// 主机分组（与 Go 内核 storage.Group 对齐）。
public struct RPCGroup: Decodable, Sendable, Equatable, Identifiable {
    public let id: Int64
    public let name: String
    public let hostCount: Int
    public let createdAt: String
    public let updatedAt: String

    private enum CodingKeys: String, CodingKey {
        case id, name, hostCount, createdAt, updatedAt
    }

    public init(from decoder: Decoder) throws {
        let container = try decoder.container(keyedBy: CodingKeys.self)
        self.id = try container.decode(Int64.self, forKey: .id)
        self.name = try container.decode(String.self, forKey: .name)
        self.hostCount = try container.decodeIfPresent(Int.self, forKey: .hostCount) ?? 0
        self.createdAt = try container.decodeIfPresent(String.self, forKey: .createdAt) ?? ""
        self.updatedAt = try container.decodeIfPresent(String.self, forKey: .updatedAt) ?? ""
    }
}

/// group.list 响应结果。
public struct RPCGroupListResult: Decodable, Sendable, Equatable {
    public let groups: [RPCGroup]
}

/// 主机标签（与 Go 内核 storage.Tag 对齐）。
public struct RPCTag: Decodable, Sendable, Equatable, Identifiable {
    public let id: Int64
    public let name: String
    public let hostCount: Int
    public let createdAt: String

    private enum CodingKeys: String, CodingKey {
        case id, name, hostCount, createdAt
    }

    public init(from decoder: Decoder) throws {
        let container = try decoder.container(keyedBy: CodingKeys.self)
        self.id = try container.decode(Int64.self, forKey: .id)
        self.name = try container.decode(String.self, forKey: .name)
        self.hostCount = try container.decodeIfPresent(Int.self, forKey: .hostCount) ?? 0
        self.createdAt = try container.decodeIfPresent(String.self, forKey: .createdAt) ?? ""
    }
}

/// tag.list 响应结果。
public struct RPCTagListResult: Decodable, Sendable, Equatable {
    public let tags: [RPCTag]
}

/// host.list 响应结果。
public struct RPCHostListResult: Decodable, Sendable, Equatable {
    public let hosts: [RPCHost]
}

/// credential.status / credential.set / credential.delete 响应结果。
/// 只表示该主机在指定用途（ssh / rdp / vnc）下是否已配置系统钥匙串凭据，绝不包含密码本身。
/// legacy 为 true 表示当前用途未单独保存密码，正在沿用旧版通用 host:<id> 账户。
public struct RPCCredentialStatus: Decodable, Sendable, Equatable {
    public let configured: Bool
    public let purpose: String?
    public let legacy: Bool?
}

/// serial.list 返回的单个串口条目。
public struct RPCSerialPort: Decodable, Sendable, Equatable, Identifiable {
    public let name: String

    public var id: String { name }

    public init(name: String) {
        self.name = name
    }
}

/// serial.list 响应结果。
public struct RPCSerialListResult: Decodable, Sendable, Equatable {
    public let ports: [RPCSerialPort]

    public init(ports: [RPCSerialPort]) {
        self.ports = ports
    }
}

/// telnet.status / telnet.setEnabled 响应结果（仅表示本次 daemon 运行期开关）。
public struct RPCTelnetStatus: Decodable, Sendable, Equatable {
    public let enabled: Bool

    public init(enabled: Bool) {
        self.enabled = enabled
    }
}

/// 等待 UI 确认的主机密钥请求（与 Go 内核 session.PendingHostKey 对齐）。
public struct RPCPendingHostKey: Decodable, Sendable, Equatable, Identifiable {
    public let requestId: String
    public let sessionId: String
    public let target: String
    public let host: String
    public let keyType: String
    public let fingerprint: String
    public let prompt: String
    /// 触发确认的功能（ssh / vnc / sftp / forward）；旧内核可能缺省。
    public let operation: String?
    /// 非会话预检任务 ID（ssh.hostKeyCheck 返回）；会话级确认缺省。
    public let jobId: String?

    public var id: String { requestId }
}

/// session.hostKeyPending 响应结果。
public struct RPCHostKeyPendingResult: Decodable, Sendable, Equatable {
    public let requests: [RPCPendingHostKey]
}

/// ssh.hostKeyCheck / ssh.hostKeyCheckStatus 响应结果。
public struct RPCHostKeyCheckResult: Decodable, Sendable, Equatable {
    public let jobId: String
    /// checking / verified / rejected / changed / failed
    public let state: String
    public let error: String?

    public var isTerminal: Bool {
        state != "checking"
    }
}

/// 通用确认结果（session.resize / session.close）。
public struct RPCOKResult: Codable, Sendable, Equatable {
    public let ok: Bool

    public init(ok: Bool) {
        self.ok = ok
    }
}

/// 一条 SSH 端口转发状态（与 Go 内核 forward.Info 对齐）。
public struct RPCForwardInfo: Decodable, Sendable, Equatable, Identifiable {
    public let id: String
    /// "local"（-L）/ "remote"（-R）/ "dynamic"（-D）。
    public let kind: String
    public let listenHost: String
    public let listenPort: Int
    public let destHost: String?
    public let destPort: Int?
    public let target: String
    /// "active" / "failed"。
    public let state: String
    /// "mux" / "process"。
    public let mode: String
    public let pid: Int
    public let error: String?
    public let createdAt: Int64
}

/// forward.list 响应结果。
public struct RPCForwardListResult: Decodable, Sendable, Equatable {
    public let forwardings: [RPCForwardInfo]
}

/// 一条 SFTP 会话状态（与 Go 内核 sftp.Info 对齐）。
public struct RPCSFTPInfo: Decodable, Sendable, Equatable, Identifiable {
    public let id: String
    public let target: String
    /// "connected" / "failed"
    public let state: String
    /// "mux" / "process"
    public let mode: String
    public let pid: Int
    public let home: String?
    public let error: String?
    public let createdAt: Int64

    private enum CodingKeys: String, CodingKey {
        case id, target, state, mode, pid, home, error, createdAt
    }

    public init(from decoder: Decoder) throws {
        let container = try decoder.container(keyedBy: CodingKeys.self)
        self.id = try container.decode(String.self, forKey: .id)
        self.target = try container.decode(String.self, forKey: .target)
        self.state = try container.decodeIfPresent(String.self, forKey: .state) ?? ""
        self.mode = try container.decodeIfPresent(String.self, forKey: .mode) ?? ""
        self.pid = try container.decodeIfPresent(Int.self, forKey: .pid) ?? 0
        self.home = try container.decodeIfPresent(String.self, forKey: .home)
        self.error = try container.decodeIfPresent(String.self, forKey: .error)
        self.createdAt = try container.decodeIfPresent(Int64.self, forKey: .createdAt) ?? 0
    }
}

/// 远端目录中的一个条目（与 Go 内核 sftp.Entry 对齐）。
public struct RPCSFTPEntry: Decodable, Sendable, Equatable, Identifiable {
    public let name: String
    public let path: String
    public let isDir: Bool
    public let isSymlink: Bool
    public let size: Int64
    public let mode: String
    public let modified: Int64

    public var id: String { path }

    private enum CodingKeys: String, CodingKey {
        case name, path, isDir, isSymlink, size, mode, modified
    }

    public init(from decoder: Decoder) throws {
        let container = try decoder.container(keyedBy: CodingKeys.self)
        self.name = try container.decode(String.self, forKey: .name)
        self.path = try container.decode(String.self, forKey: .path)
        self.isDir = try container.decodeIfPresent(Bool.self, forKey: .isDir) ?? false
        self.isSymlink = try container.decodeIfPresent(Bool.self, forKey: .isSymlink) ?? false
        self.size = try container.decodeIfPresent(Int64.self, forKey: .size) ?? 0
        self.mode = try container.decodeIfPresent(String.self, forKey: .mode) ?? ""
        self.modified = try container.decodeIfPresent(Int64.self, forKey: .modified) ?? 0
    }
}

/// sftp.list 响应结果（与 Go 内核 sftp.Listing 对齐）。
public struct RPCSFTPListing: Decodable, Sendable, Equatable {
    public let path: String
    public let parent: String
    public let entries: [RPCSFTPEntry]
    public let truncated: Bool

    private enum CodingKeys: String, CodingKey {
        case path, parent, entries, truncated
    }

    public init(from decoder: Decoder) throws {
        let container = try decoder.container(keyedBy: CodingKeys.self)
        self.path = try container.decode(String.self, forKey: .path)
        self.parent = try container.decodeIfPresent(String.self, forKey: .parent) ?? ""
        self.entries = try container.decodeIfPresent([RPCSFTPEntry].self, forKey: .entries) ?? []
        self.truncated = try container.decodeIfPresent(Bool.self, forKey: .truncated) ?? false
    }
}

/// 一条 SFTP 上传/下载任务状态（与 Go 内核 sftp.TransferInfo 对齐）。
public struct RPCSFTPTransferInfo: Decodable, Sendable, Equatable, Identifiable {
    public let id: String
    public let sessionId: String
    /// "download" / "upload"
    public let direction: String
    public let name: String
    public let remotePath: String
    public let localPath: String
    /// "queued" / "running" / "completed" / "failed" / "cancelled"
    public let state: String
    public let bytesTransferred: Int64
    public let totalBytes: Int64
    public let error: String?
    public let createdAt: Int64
    public let finishedAt: Int64?
    /// 内核重启后从持久化历史恢复的记录。
    public let restored: Bool
    /// 内核退出时仍处于排队/运行状态、可在同主机当前会话中重试的历史中断任务。
    public let interrupted: Bool
    /// 任务是否启用断点续传；历史中断任务重试时会沿用该设置自动续传。
    public let resume: Bool
    /// 任务所属 SFTP 目标主机；历史任务重试时需与当前会话 target 一致。
    public let target: String

    private enum CodingKeys: String, CodingKey {
        case id, sessionId, direction, name, remotePath, localPath, state
        case bytesTransferred, totalBytes, error, createdAt, finishedAt, restored
        case interrupted, resume, target
    }

    public init(from decoder: Decoder) throws {
        let container = try decoder.container(keyedBy: CodingKeys.self)
        self.id = try container.decode(String.self, forKey: .id)
        self.sessionId = try container.decodeIfPresent(String.self, forKey: .sessionId) ?? ""
        self.direction = try container.decodeIfPresent(String.self, forKey: .direction) ?? ""
        self.name = try container.decodeIfPresent(String.self, forKey: .name) ?? ""
        self.remotePath = try container.decodeIfPresent(String.self, forKey: .remotePath) ?? ""
        self.localPath = try container.decodeIfPresent(String.self, forKey: .localPath) ?? ""
        self.state = try container.decodeIfPresent(String.self, forKey: .state) ?? ""
        self.bytesTransferred = try container.decodeIfPresent(Int64.self, forKey: .bytesTransferred) ?? 0
        self.totalBytes = try container.decodeIfPresent(Int64.self, forKey: .totalBytes) ?? 0
        self.error = try container.decodeIfPresent(String.self, forKey: .error)
        self.createdAt = try container.decodeIfPresent(Int64.self, forKey: .createdAt) ?? 0
        self.finishedAt = try container.decodeIfPresent(Int64.self, forKey: .finishedAt)
        self.restored = try container.decodeIfPresent(Bool.self, forKey: .restored) ?? false
        self.interrupted = try container.decodeIfPresent(Bool.self, forKey: .interrupted) ?? false
        self.resume = try container.decodeIfPresent(Bool.self, forKey: .resume) ?? false
        self.target = try container.decodeIfPresent(String.self, forKey: .target) ?? ""
    }
}

/// sftp.transfers 响应结果。
public struct RPCSFTPTransferList: Decodable, Sendable, Equatable {
    public let transfers: [RPCSFTPTransferInfo]

    private enum CodingKeys: String, CodingKey {
        case transfers
    }

    public init(from decoder: Decoder) throws {
        let container = try decoder.container(keyedBy: CodingKeys.self)
        self.transfers = try container.decodeIfPresent([RPCSFTPTransferInfo].self, forKey: .transfers) ?? []
    }
}

/// 内核返回的 JSON-RPC 错误对象。
public struct RPCError: Error, Codable, Sendable, Equatable, LocalizedError {
    public let code: Int
    public let message: String

    public init(code: Int, message: String) {
        self.code = code
        self.message = message
    }

    public var errorDescription: String? {
        "内核返回错误 \(code)：\(message)"
    }
}

/// 客户端本地错误（连接、超时、编解码等）。
public enum RPCClientError: Error, Sendable, Equatable, LocalizedError {
    case socketPathInvalid(String)
    case systemCall(String, Int32)
    case timeout
    case connectionClosed
    case notConnected
    case messageTooLarge
    case invalidResponse(String)
    case incompatibleProtocol(got: Int, expected: Int)

    public var errorDescription: String? {
        switch self {
        case .socketPathInvalid(let path):
            return "socket 路径无效：\(path)"
        case .systemCall(let name, let code):
            return "\(name) 失败：\(String(cString: strerror(code)))（errno \(code)）"
        case .timeout:
            return "内核响应超时"
        case .connectionClosed:
            return "内核连接已关闭"
        case .notConnected:
            return "尚未连接内核"
        case .messageTooLarge:
            return "内核消息超过大小上限"
        case .invalidResponse(let detail):
            return "内核响应无效：\(detail)"
        case .incompatibleProtocol(let got, let expected):
            return "协议版本不兼容：内核为 \(got)，客户端需要 \(expected)"
        }
    }
}