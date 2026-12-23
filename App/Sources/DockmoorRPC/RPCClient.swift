import Foundation

/// 连接 dockmoord 的本地 JSON-RPC 客户端（actor 串行化请求/响应）。
public actor RPCClient {
    private let socket: UnixSocket
    private var nextID = 1

    /// 连接 Unix domain socket；失败时抛出 `RPCClientError`。
    public init(socketPath: String, timeout: TimeInterval = 3.0) throws {
        self.socket = try UnixSocket(path: socketPath, timeout: timeout)
    }

    /// 关闭连接；可从任意上下文调用。
    public nonisolated func close() {
        socket.close()
    }

    /// 版本握手。内核协议版本不一致时抛出 `RPCError`。
    public func handshake(client: String, clientVersion: String) throws -> RPCHandshakeResult {
        let params = try JSONEncoder().encode(
            RPCHandshakeParams(client: client, clientVersion: clientVersion)
        )
        return try call(method: "handshake", paramsData: params, as: RPCHandshakeResult.self)
    }

    /// 存活探测。
    public func ping() throws -> RPCPingResult {
        try call(method: "ping", paramsData: nil, as: RPCPingResult.self)
    }

    /// 创建本地 PTY shell 会话。
    public func createLocalSession(cols: UInt16, rows: UInt16) throws -> RPCSessionInfo {
        struct Params: Encodable {
            let kind: String
            let cols: UInt16
            let rows: UInt16
        }
        let params = try JSONEncoder().encode(Params(kind: "local", cols: cols, rows: rows))
        return try call(method: "session.create", paramsData: params, as: RPCSessionInfo.self)
    }

    /// 创建 SSH 会话（只传目标与连接参数，ssh 命令由 Go 内核组装）。
    public func createSSHSession(
        target: String,
        user: String?,
        port: Int?,
        configPath: String?,
        cols: UInt16,
        rows: UInt16,
        hostID: Int64? = nil
    ) throws -> RPCSessionInfo {
        struct Params: Encodable {
            let cols: UInt16
            let rows: UInt16
            let target: String
            let user: String?
            let port: Int?
            let configPath: String?
            let hostId: Int64?

            enum CodingKeys: String, CodingKey {
                case kind, cols, rows, target, user, port, configPath, hostId
            }

            func encode(to encoder: Encoder) throws {
                var container = encoder.container(keyedBy: CodingKeys.self)
                try container.encode("ssh", forKey: .kind)
                try container.encode(cols, forKey: .cols)
                try container.encode(rows, forKey: .rows)
                try container.encode(target, forKey: .target)
                if let user, !user.isEmpty {
                    try container.encode(user, forKey: .user)
                }
                if let port, port > 0 {
                    try container.encode(port, forKey: .port)
                }
                if let configPath, !configPath.isEmpty {
                    try container.encode(configPath, forKey: .configPath)
                }
                if let hostId, hostId > 0 {
                    try container.encode(hostId, forKey: .hostId)
                }
            }
        }
        let params = try JSONEncoder().encode(
            Params(
                cols: cols,
                rows: rows,
                target: target,
                user: user,
                port: port,
                configPath: configPath,
                hostId: hostID
            )
        )
        return try call(method: "session.create", paramsData: params, as: RPCSessionInfo.self)
    }

    /// 创建 RDP 会话（凭据由 Go 内核从 Keychain 读取；UI 只传连接参数）。
    public func createRDPSession(
        target: String,
        user: String?,
        port: Int?,
        domain: String?,
        hostID: Int64? = nil,
        resolution: RDPResolution = .hd
    ) throws -> RPCSessionInfo {
        struct Params: Encodable {
            let target: String
            let user: String?
            let port: Int?
            let domain: String?
            let hostId: Int64?
            let width: Int?
            let height: Int?

            enum CodingKeys: String, CodingKey {
                case kind, target, user, port, domain, hostId, width, height
            }

            func encode(to encoder: Encoder) throws {
                var container = encoder.container(keyedBy: CodingKeys.self)
                try container.encode("rdp", forKey: .kind)
                try container.encode(target, forKey: .target)
                if let user, !user.isEmpty {
                    try container.encode(user, forKey: .user)
                }
                if let port, port > 0 {
                    try container.encode(port, forKey: .port)
                }
                if let domain, !domain.isEmpty {
                    try container.encode(domain, forKey: .domain)
                }
                if let hostId, hostId > 0 {
                    try container.encode(hostId, forKey: .hostId)
                }
                if let width, let height {
                    try container.encode(width, forKey: .width)
                    try container.encode(height, forKey: .height)
                }
            }
        }
        let explicitSize = resolution == .hd ? nil : (resolution.width, resolution.height)
        let params = try JSONEncoder().encode(
            Params(
                target: target,
                user: user,
                port: port,
                domain: domain,
                hostId: hostID,
                width: explicitSize?.0,
                height: explicitSize?.1
            )
        )
        return try call(method: "session.create", paramsData: params, as: RPCSessionInfo.self)
    }

    /// 创建 VNC 会话：强制经 SSH 隧道连接；凭据由 Go 内核按 hostID 从 Keychain 读取并注入 helper。
    public func createVNCSession(
        target: String,
        user: String?,
        port: Int?,
        remoteHost: String,
        remotePort: Int,
        hostID: Int64? = nil,
        width: Int,
        height: Int
    ) throws -> RPCSessionInfo {
        struct Params: Encodable {
            let target: String
            let user: String?
            let port: Int?
            let hostId: Int64?
            let remoteHost: String
            let remotePort: Int
            let width: Int
            let height: Int

            enum CodingKeys: String, CodingKey {
                case kind, target, user, port, hostId, remoteHost, remotePort, width, height
            }

            func encode(to encoder: Encoder) throws {
                var container = encoder.container(keyedBy: CodingKeys.self)
                try container.encode("vnc", forKey: .kind)
                try container.encode(target, forKey: .target)
                if let user, !user.isEmpty {
                    try container.encode(user, forKey: .user)
                }
                if let port, port > 0 {
                    try container.encode(port, forKey: .port)
                }
                if let hostId, hostId > 0 {
                    try container.encode(hostId, forKey: .hostId)
                }
                try container.encode(remoteHost, forKey: .remoteHost)
                try container.encode(remotePort, forKey: .remotePort)
                try container.encode(width, forKey: .width)
                try container.encode(height, forKey: .height)
            }
        }
        let params = try JSONEncoder().encode(
            Params(
                target: target,
                user: user,
                port: port,
                hostId: hostID,
                remoteHost: remoteHost,
                remotePort: remotePort,
                width: width,
                height: height
            )
        )
        return try call(method: "session.create", paramsData: params, as: RPCSessionInfo.self)
    }

    /// 查询等待确认的 RDP 服务器证书；sessionID 非空时只返回该会话的请求。
    public func pendingRDPCertificates(sessionID: String = "") throws -> [RPCPendingRDPCertificate] {
        struct Params: Encodable {
            let sessionId: String

            enum CodingKeys: String, CodingKey {
                case sessionId
            }

            func encode(to encoder: Encoder) throws {
                var container = encoder.container(keyedBy: CodingKeys.self)
                if !sessionId.isEmpty {
                    try container.encode(sessionId, forKey: .sessionId)
                }
            }
        }
        let params = try JSONEncoder().encode(Params(sessionId: sessionID))
        let result = try call(
            method: "session.rdpCertPending",
            paramsData: params,
            as: RPCRDPCertPendingResult.self
        )
        return result.requests
    }

    /// 提交 RDP 服务器证书确认结果（只对本次连接生效，不持久化）。
    public func decideRDPCertificate(
        sessionID: String,
        requestID: UInt64,
        accept: Bool
    ) throws {
        struct Params: Encodable {
            let sessionId: String
            let requestId: UInt64
            let accept: Bool
        }
        let params = try JSONEncoder().encode(
            Params(sessionId: sessionID, requestId: requestID, accept: accept)
        )
        let result = try call(
            method: "session.rdpCertDecision",
            paramsData: params,
            as: RPCOKResult.self
        )
        guard result.ok else {
            throw RPCClientError.invalidResponse("session.rdpCertDecision was not acknowledged")
        }
    }

    /// 通知内核当前 RDP 窗格是否处于前台聚焦状态（后台时内核侧降帧）。
    public func setRDPFocus(sessionID: String, focused: Bool) throws {
        struct Params: Encodable {
            let sessionId: String
            let focused: Bool
        }
        let params = try JSONEncoder().encode(Params(sessionId: sessionID, focused: focused))
        let result = try call(
            method: "session.rdpFocus",
            paramsData: params,
            as: RPCOKResult.self
        )
        guard result.ok else {
            throw RPCClientError.invalidResponse("session.rdpFocus was not acknowledged")
        }
    }

    /// 枚举系统串口（只返回端口名，不打开设备）。
    public func listSerialPorts() throws -> [RPCSerialPort] {
        let result = try call(method: "serial.list", paramsData: nil, as: RPCSerialListResult.self)
        return result.ports
    }

    /// 打开串口会话（串口读写复用终端二进制帧通道）。
    public func createSerialSession(
        port: String,
        baudRate: Int,
        dataBits: Int,
        parity: String,
        stopBits: String,
        flowControl: String,
        cols: UInt16,
        rows: UInt16
    ) throws -> RPCSessionInfo {
        struct Params: Encodable {
            let kind: String
            let cols: UInt16
            let rows: UInt16
            let serialPort: String
            let baudRate: Int
            let dataBits: Int
            let parity: String
            let stopBits: String
            let flowControl: String
        }
        let params = try JSONEncoder().encode(
            Params(
                kind: "serial",
                cols: cols,
                rows: rows,
                serialPort: port,
                baudRate: baudRate,
                dataBits: dataBits,
                parity: parity,
                stopBits: stopBits,
                flowControl: flowControl
            )
        )
        return try call(method: "session.create", paramsData: params, as: RPCSessionInfo.self)
    }

    /// 查询本次 daemon 运行期是否已显式启用 Telnet（默认关闭，不持久化）。
    public func telnetStatus() throws -> RPCTelnetStatus {
        try call(method: "telnet.status", paramsData: nil, as: RPCTelnetStatus.self)
    }

    /// 显式开启或关闭 Telnet；开启必须 confirmInsecure=true（明文协议风险确认）。
    public func setTelnetEnabled(_ enabled: Bool, confirmInsecure: Bool = false) throws -> RPCTelnetStatus {
        struct Params: Encodable {
            let enabled: Bool
            let confirmInsecure: Bool
        }
        let params = try JSONEncoder().encode(
            Params(enabled: enabled, confirmInsecure: confirmInsecure)
        )
        return try call(method: "telnet.setEnabled", paramsData: params, as: RPCTelnetStatus.self)
    }

    /// 创建 Telnet 会话（明文协议，须先显式启用；只传目标、端口与终端尺寸）。
    public func createTelnetSession(
        target: String,
        port: Int,
        cols: UInt16,
        rows: UInt16
    ) throws -> RPCSessionInfo {
        struct Params: Encodable {
            let kind: String
            let cols: UInt16
            let rows: UInt16
            let target: String
            let port: Int?

            enum CodingKeys: String, CodingKey {
                case kind, cols, rows, target, port
            }

            func encode(to encoder: Encoder) throws {
                var container = encoder.container(keyedBy: CodingKeys.self)
                try container.encode("telnet", forKey: .kind)
                try container.encode(cols, forKey: .cols)
                try container.encode(rows, forKey: .rows)
                try container.encode(target, forKey: .target)
                if let port, port > 0 {
                    try container.encode(port, forKey: .port)
                }
            }
        }
        let params = try JSONEncoder().encode(
            Params(kind: "telnet", cols: cols, rows: rows, target: target, port: port)
        )
        return try call(method: "session.create", paramsData: params, as: RPCSessionInfo.self)
    }

    /// 查询主机在指定用途（ssh / rdp / vnc）下是否保存了 Keychain 密码（不返回密码）。
    public func credentialStatus(hostID: Int64, purpose: String) throws -> RPCCredentialStatus {
        struct Params: Encodable {
            let hostId: Int64
            let purpose: String
        }
        let params = try JSONEncoder().encode(Params(hostId: hostID, purpose: purpose))
        return try call(method: "credential.status", paramsData: params, as: RPCCredentialStatus.self)
    }

    /// 单向把主机指定用途的密码写入 macOS Keychain；响应只返回状态，不回显密码。
    public func setCredential(hostID: Int64, password: String, purpose: String) throws -> RPCCredentialStatus {
        struct Params: Encodable {
            let hostId: Int64
            let purpose: String
            let password: String
        }
        let params = try JSONEncoder().encode(Params(hostId: hostID, purpose: purpose, password: password))
        return try call(method: "credential.set", paramsData: params, as: RPCCredentialStatus.self)
    }

    /// 删除主机指定用途在 macOS Keychain 中的密码（不存在也视为成功）。
    public func deleteCredential(hostID: Int64, purpose: String) throws -> RPCCredentialStatus {
        struct Params: Encodable {
            let hostId: Int64
            let purpose: String
        }
        let params = try JSONEncoder().encode(Params(hostId: hostID, purpose: purpose))
        return try call(method: "credential.delete", paramsData: params, as: RPCCredentialStatus.self)
    }

    /// 查询会话状态（connecting / running / exited / failed）。
    public func getSession(sessionID: String) throws -> RPCSessionInfo {
        struct Params: Encodable {
            let sessionId: String
        }
        let params = try JSONEncoder().encode(Params(sessionId: sessionID))
        return try call(method: "session.get", paramsData: params, as: RPCSessionInfo.self)
    }

    /// 查询等待 UI 确认的主机密钥请求；sessionID 非空时只返回该会话的请求。
    public func pendingHostKeys(sessionID: String = "") throws -> [RPCPendingHostKey] {
        struct Params: Encodable {
            let sessionId: String

            enum CodingKeys: String, CodingKey {
                case sessionId
            }

            func encode(to encoder: Encoder) throws {
                var container = encoder.container(keyedBy: CodingKeys.self)
                if !sessionId.isEmpty {
                    try container.encode(sessionId, forKey: .sessionId)
                }
            }
        }
        let params = try JSONEncoder().encode(Params(sessionId: sessionID))
        let result = try call(
            method: "session.hostKeyPending",
            paramsData: params,
            as: RPCHostKeyPendingResult.self
        )
        return result.requests
    }

    /// 提交主机密钥确认结果（接受或拒绝）。
    public func decideHostKey(requestID: String, accept: Bool) throws {
        struct Params: Encodable {
            let requestId: String
            let accept: Bool
        }
        let params = try JSONEncoder().encode(Params(requestId: requestID, accept: accept))
        let result = try call(
            method: "session.hostKeyDecision",
            paramsData: params,
            as: RPCOKResult.self
        )
        guard result.ok else {
            throw RPCClientError.invalidResponse("session.hostKeyDecision was not acknowledged")
        }
    }

    /// 启动异步主机密钥预检任务（sftp.open / forward.create 前先确认首次主机密钥）。
    public func beginHostKeyCheck(
        target: String,
        user: String?,
        port: Int?,
        configPath: String?,
        operation: String
    ) throws -> RPCHostKeyCheckResult {
        struct Params: Encodable {
            let target: String
            let user: String?
            let port: Int?
            let configPath: String?
            let operation: String
        }
        let params = try JSONEncoder().encode(Params(
            target: target,
            user: user,
            port: port,
            configPath: configPath,
            operation: operation
        ))
        return try call(method: "ssh.hostKeyCheck", paramsData: params, as: RPCHostKeyCheckResult.self)
    }

    /// 查询异步主机密钥预检任务状态。
    public func hostKeyCheckStatus(jobID: String) throws -> RPCHostKeyCheckResult {
        struct Params: Encodable {
            let jobId: String
        }
        let params = try JSONEncoder().encode(Params(jobId: jobID))
        return try call(method: "ssh.hostKeyCheckStatus", paramsData: params, as: RPCHostKeyCheckResult.self)
    }

    /// 读取主机分组列表。
    public func listGroups() throws -> [RPCGroup] {
        let result = try call(method: "group.list", paramsData: nil, as: RPCGroupListResult.self)
        return result.groups
    }

    /// 新建分组。
    public func createGroup(name: String) throws -> RPCGroup {
        struct Params: Encodable { let name: String }
        let params = try JSONEncoder().encode(Params(name: name))
        return try call(method: "group.create", paramsData: params, as: RPCGroup.self)
    }

    /// 重命名分组。
    public func updateGroup(id: Int64, name: String) throws -> RPCGroup {
        struct Params: Encodable { let id: Int64; let name: String }
        let params = try JSONEncoder().encode(Params(id: id, name: name))
        return try call(method: "group.update", paramsData: params, as: RPCGroup.self)
    }

    /// 删除分组（组内主机保留并变为未分组）。
    public func deleteGroup(id: Int64) throws {
        struct Params: Encodable { let id: Int64 }
        let params = try JSONEncoder().encode(Params(id: id))
        let result = try call(method: "group.delete", paramsData: params, as: RPCOKResult.self)
        guard result.ok else {
            throw RPCClientError.invalidResponse("group.delete was not acknowledged")
        }
    }

    /// 读取标签列表。
    public func listTags() throws -> [RPCTag] {
        let result = try call(method: "tag.list", paramsData: nil, as: RPCTagListResult.self)
        return result.tags
    }

    /// 新建标签。
    public func createTag(name: String) throws -> RPCTag {
        struct Params: Encodable { let name: String }
        let params = try JSONEncoder().encode(Params(name: name))
        return try call(method: "tag.create", paramsData: params, as: RPCTag.self)
    }

    /// 重命名标签。
    public func updateTag(id: Int64, name: String) throws -> RPCTag {
        struct Params: Encodable { let id: Int64; let name: String }
        let params = try JSONEncoder().encode(Params(id: id, name: name))
        return try call(method: "tag.update", paramsData: params, as: RPCTag.self)
    }

    /// 删除标签（主机保留，仅移除标签关联）。
    public func deleteTag(id: Int64) throws {
        struct Params: Encodable { let id: Int64 }
        let params = try JSONEncoder().encode(Params(id: id))
        let result = try call(method: "tag.delete", paramsData: params, as: RPCOKResult.self)
        guard result.ok else {
            throw RPCClientError.invalidResponse("tag.delete was not acknowledged")
        }
    }

    /// 读取单台主机。
    public func getHost(id: Int64) throws -> RPCHost {
        struct Params: Encodable { let id: Int64 }
        let params = try JSONEncoder().encode(Params(id: id))
        return try call(method: "host.get", paramsData: params, as: RPCHost.self)
    }

    /// 主机写入载荷；未设置的可选字段不发送，更新时即清空对应字段。
    private struct HostPayload: Encodable {
        let name: String
        let hostname: String
        let port: Int
        let username: String?
        let rdpPort: Int
        let rdpUsername: String?
        let rdpDomain: String?
        let vncRemoteHost: String?
        let vncRemotePort: Int
        let favorite: Bool
        let groupId: Int64?
        let tags: [String]
        let notes: String?

        enum CodingKeys: String, CodingKey {
            case name, hostname, port, username
            case rdpPort, rdpUsername, rdpDomain
            case vncRemoteHost, vncRemotePort
            case favorite, groupId, tags, notes
        }

        func encode(to encoder: Encoder) throws {
            var container = encoder.container(keyedBy: CodingKeys.self)
            try container.encode(name, forKey: .name)
            try container.encode(hostname, forKey: .hostname)
            try container.encode(port, forKey: .port)
            if let username, !username.isEmpty {
                try container.encode(username, forKey: .username)
            }
            try container.encode(rdpPort, forKey: .rdpPort)
            if let rdpUsername, !rdpUsername.isEmpty {
                try container.encode(rdpUsername, forKey: .rdpUsername)
            }
            if let rdpDomain, !rdpDomain.isEmpty {
                try container.encode(rdpDomain, forKey: .rdpDomain)
            }
            if let vncRemoteHost, !vncRemoteHost.isEmpty {
                try container.encode(vncRemoteHost, forKey: .vncRemoteHost)
            }
            try container.encode(vncRemotePort, forKey: .vncRemotePort)
            try container.encode(favorite, forKey: .favorite)
            if let groupId {
                try container.encode(groupId, forKey: .groupId)
            }
            try container.encode(tags, forKey: .tags)
            if let notes, !notes.isEmpty {
                try container.encode(notes, forKey: .notes)
            }
        }
    }

    /// 新建主机（不含任何凭据字段）。
    public func createHost(
        name: String,
        hostname: String,
        port: Int,
        username: String,
        rdpPort: Int = 3389,
        rdpUsername: String = "",
        rdpDomain: String = "",
        vncRemoteHost: String = "127.0.0.1",
        vncRemotePort: Int = 5900,
        favorite: Bool = false,
        groupID: Int64?,
        tags: [String],
        notes: String
    ) throws -> RPCHost {
        let params = try JSONEncoder().encode(
            HostPayload(
                name: name,
                hostname: hostname,
                port: port,
                username: username,
                rdpPort: rdpPort,
                rdpUsername: rdpUsername,
                rdpDomain: rdpDomain,
                vncRemoteHost: vncRemoteHost,
                vncRemotePort: vncRemotePort,
                favorite: favorite,
                groupId: groupID,
                tags: tags,
                notes: notes
            )
        )
        return try call(method: "host.create", paramsData: params, as: RPCHost.self)
    }

    /// 更新主机（整体替换元数据；不含任何凭据字段）。
    public func updateHost(
        id: Int64,
        name: String,
        hostname: String,
        port: Int,
        username: String,
        rdpPort: Int = 3389,
        rdpUsername: String = "",
        rdpDomain: String = "",
        vncRemoteHost: String = "127.0.0.1",
        vncRemotePort: Int = 5900,
        favorite: Bool = false,
        groupID: Int64?,
        tags: [String],
        notes: String
    ) throws -> RPCHost {
        struct Params: Encodable {
            let id: Int64
            let name: String
            let hostname: String
            let port: Int
            let username: String?
            let rdpPort: Int
            let rdpUsername: String?
            let rdpDomain: String?
            let vncRemoteHost: String?
            let vncRemotePort: Int
            let favorite: Bool
            let groupId: Int64?
            let tags: [String]
            let notes: String?

            enum CodingKeys: String, CodingKey {
                case id, name, hostname, port, username
                case rdpPort, rdpUsername, rdpDomain
                case vncRemoteHost, vncRemotePort
                case favorite, groupId, tags, notes
            }

            func encode(to encoder: Encoder) throws {
                var container = encoder.container(keyedBy: CodingKeys.self)
                try container.encode(id, forKey: .id)
                try container.encode(name, forKey: .name)
                try container.encode(hostname, forKey: .hostname)
                try container.encode(port, forKey: .port)
                if let username, !username.isEmpty {
                    try container.encode(username, forKey: .username)
                }
                try container.encode(rdpPort, forKey: .rdpPort)
                if let rdpUsername, !rdpUsername.isEmpty {
                    try container.encode(rdpUsername, forKey: .rdpUsername)
                }
                if let rdpDomain, !rdpDomain.isEmpty {
                    try container.encode(rdpDomain, forKey: .rdpDomain)
                }
                if let vncRemoteHost, !vncRemoteHost.isEmpty {
                    try container.encode(vncRemoteHost, forKey: .vncRemoteHost)
                }
                try container.encode(vncRemotePort, forKey: .vncRemotePort)
                try container.encode(favorite, forKey: .favorite)
                if let groupId {
                    try container.encode(groupId, forKey: .groupId)
                }
                try container.encode(tags, forKey: .tags)
                if let notes, !notes.isEmpty {
                    try container.encode(notes, forKey: .notes)
                }
            }
        }
        let params = try JSONEncoder().encode(
            Params(
                id: id,
                name: name,
                hostname: hostname,
                port: port,
                username: username,
                rdpPort: rdpPort,
                rdpUsername: rdpUsername,
                rdpDomain: rdpDomain,
                vncRemoteHost: vncRemoteHost,
                vncRemotePort: vncRemotePort,
                favorite: favorite,
                groupId: groupID,
                tags: tags,
                notes: notes
            )
        )
        return try call(method: "host.update", paramsData: params, as: RPCHost.self)
    }

    /// 删除主机。
    public func deleteHost(id: Int64) throws {
        struct Params: Encodable { let id: Int64 }
        let params = try JSONEncoder().encode(Params(id: id))
        let result = try call(method: "host.delete", paramsData: params, as: RPCOKResult.self)
        guard result.ok else {
            throw RPCClientError.invalidResponse("host.delete was not acknowledged")
        }
    }

    /// 记录主机最近一次发起连接的时间（不改变主机配置）。
    public func markHostUsed(id: Int64) throws -> RPCHost {
        struct Params: Encodable { let id: Int64 }
        let params = try JSONEncoder().encode(Params(id: id))
        return try call(method: "host.markUsed", paramsData: params, as: RPCHost.self)
    }

    /// 读取主机库列表（可选搜索、分组与排序）。
    public func listHosts(
        search: String? = nil,
        groupID: Int64? = nil,
        sortBy: String? = "name",
        sortDir: String? = "asc"
    ) throws -> [RPCHost] {
        struct Params: Encodable {
            let search: String?
            let groupID: Int64?
            let sortBy: String?
            let sortDir: String?

            enum CodingKeys: String, CodingKey {
                case search, groupID = "groupId", sortBy, sortDir
            }

            func encode(to encoder: Encoder) throws {
                var container = encoder.container(keyedBy: CodingKeys.self)
                if let search, !search.isEmpty {
                    try container.encode(search, forKey: .search)
                }
                if let groupID {
                    try container.encode(groupID, forKey: .groupID)
                }
                if let sortBy, !sortBy.isEmpty {
                    try container.encode(sortBy, forKey: .sortBy)
                }
                if let sortDir, !sortDir.isEmpty {
                    try container.encode(sortDir, forKey: .sortDir)
                }
            }
        }
        let params = try JSONEncoder().encode(
            Params(search: search, groupID: groupID, sortBy: sortBy, sortDir: sortDir)
        )
        let result = try call(method: "host.list", paramsData: params, as: RPCHostListResult.self)
        return result.hosts
    }

    /// 调整会话的终端尺寸。
    public func resizeSession(sessionID: String, cols: UInt16, rows: UInt16) throws {
        struct Params: Encodable {
            let sessionId: String
            let cols: UInt16
            let rows: UInt16
        }
        let params = try JSONEncoder().encode(
            Params(sessionId: sessionID, cols: cols, rows: rows)
        )
        let result = try call(method: "session.resize", paramsData: params, as: RPCOKResult.self)
        guard result.ok else {
            throw RPCClientError.invalidResponse("session.resize was not acknowledged")
        }
    }

    /// 结束并移除会话。
    public func closeSession(sessionID: String) throws {
        struct Params: Encodable {
            let sessionId: String
        }
        let params = try JSONEncoder().encode(Params(sessionId: sessionID))
        let result = try call(method: "session.close", paramsData: params, as: RPCOKResult.self)
        guard result.ok else {
            throw RPCClientError.invalidResponse("session.close was not acknowledged")
        }
    }

    // MARK: - Port forwarding (C9)

    /// 创建一条 SSH 端口转发（-L/-R/-D），内核优先复用 ControlMaster 并回退独立进程。
    public func createForward(
        kind: String,
        target: String,
        user: String?,
        port: Int?,
        configPath: String?,
        listenHost: String?,
        listenPort: Int,
        destHost: String?,
        destPort: Int?,
        hostId: Int64? = nil
    ) throws -> RPCForwardInfo {
        struct Params: Encodable {
            let kind: String
            let target: String
            let user: String?
            let port: Int?
            let configPath: String?
            let hostId: Int64?
            let listenHost: String?
            let listenPort: Int
            let destHost: String?
            let destPort: Int?
        }
        let params = try JSONEncoder().encode(
            Params(
                kind: kind,
                target: target,
                user: user,
                port: port,
                configPath: configPath,
                hostId: hostId,
                listenHost: listenHost,
                listenPort: listenPort,
                destHost: destHost,
                destPort: destPort
            )
        )
        return try call(method: "forward.create", paramsData: params, as: RPCForwardInfo.self)
    }

    /// 列出全部端口转发及其当前状态。
    public func listForwards() throws -> [RPCForwardInfo] {
        let result = try call(method: "forward.list", paramsData: nil, as: RPCForwardListResult.self)
        return result.forwardings
    }

    /// 取消一条活动转发，或移除一条已失败/已停止的转发条目。
    public func cancelForward(id: String) throws {
        struct Params: Encodable {
            let id: String
        }
        let params = try JSONEncoder().encode(Params(id: id))
        let result = try call(method: "forward.cancel", paramsData: params, as: RPCOKResult.self)
        guard result.ok else {
            throw RPCClientError.invalidResponse("forward.cancel was not acknowledged")
        }
    }

    // MARK: - SFTP (D1)

    /// 建立 SFTP 会话（内核优先复用 ControlMaster，失败回退独立 ssh 进程）。
    public func openSFTP(
        target: String,
        user: String?,
        port: Int?,
        configPath: String?,
        autoRetry: Bool = false,
        hostId: Int64? = nil
    ) throws -> RPCSFTPInfo {
        struct Params: Encodable {
            let target: String
            let user: String?
            let port: Int?
            let configPath: String?
            let autoRetry: Bool
            let hostId: Int64?

            enum CodingKeys: String, CodingKey {
                case target, user, port, configPath, autoRetry, hostId
            }

            func encode(to encoder: Encoder) throws {
                var container = encoder.container(keyedBy: CodingKeys.self)
                try container.encode(target, forKey: .target)
                if let user, !user.isEmpty {
                    try container.encode(user, forKey: .user)
                }
                if let port, port > 0 {
                    try container.encode(port, forKey: .port)
                }
                if let configPath, !configPath.isEmpty {
                    try container.encode(configPath, forKey: .configPath)
                }
                if autoRetry {
                    try container.encode(true, forKey: .autoRetry)
                }
                if let hostId, hostId > 0 {
                    try container.encode(hostId, forKey: .hostId)
                }
            }
        }
        let params = try JSONEncoder().encode(
            Params(target: target, user: user, port: port, configPath: configPath, autoRetry: autoRetry, hostId: hostId)
        )
        return try call(method: "sftp.open", paramsData: params, as: RPCSFTPInfo.self)
    }

    /// 读取 SFTP 会话的远端目录；path 为空时使用会话初始工作目录。
    public func listSFTP(id: String, path: String?) throws -> RPCSFTPListing {
        struct Params: Encodable {
            let id: String
            let path: String?

            enum CodingKeys: String, CodingKey {
                case id, path
            }

            func encode(to encoder: Encoder) throws {
                var container = encoder.container(keyedBy: CodingKeys.self)
                try container.encode(id, forKey: .id)
                if let path, !path.isEmpty {
                    try container.encode(path, forKey: .path)
                }
            }
        }
        let params = try JSONEncoder().encode(Params(id: id, path: path))
        return try call(method: "sftp.list", paramsData: params, as: RPCSFTPListing.self)
    }

    /// 关闭一条 SFTP 会话。
    public func closeSFTP(id: String) throws {
        struct Params: Encodable {
            let id: String
        }
        let params = try JSONEncoder().encode(Params(id: id))
        let result = try call(method: "sftp.close", paramsData: params, as: RPCOKResult.self)
        guard result.ok else {
            throw RPCClientError.invalidResponse("sftp.close was not acknowledged")
        }
    }

    // MARK: - SFTP 文件操作 (D3)

    /// 在当前 SFTP 会话创建单个远端目录。
    public func mkdirSFTP(id: String, path: String) throws {
        struct Params: Encodable {
            let id: String
            let path: String
        }
        let params = try JSONEncoder().encode(Params(id: id, path: path))
        let result = try call(method: "sftp.mkdir", paramsData: params, as: RPCOKResult.self)
        guard result.ok else {
            throw RPCClientError.invalidResponse("sftp.mkdir was not acknowledged")
        }
    }

    /// 重命名远端文件或目录（目标存在时内核拒绝覆盖）。
    public func renameSFTP(id: String, oldPath: String, newPath: String) throws {
        struct Params: Encodable {
            let id: String
            let oldPath: String
            let newPath: String
        }
        let params = try JSONEncoder().encode(Params(id: id, oldPath: oldPath, newPath: newPath))
        let result = try call(method: "sftp.rename", paramsData: params, as: RPCOKResult.self)
        guard result.ok else {
            throw RPCClientError.invalidResponse("sftp.rename was not acknowledged")
        }
    }

    /// 删除远端文件、符号链接或目录；recursive 为 true 时递归删除目录内容。
    public func removeSFTP(id: String, path: String, recursive: Bool) throws {
        struct Params: Encodable {
            let id: String
            let path: String
            let recursive: Bool

            enum CodingKeys: String, CodingKey {
                case id, path, recursive
            }

            func encode(to encoder: Encoder) throws {
                var container = encoder.container(keyedBy: CodingKeys.self)
                try container.encode(id, forKey: .id)
                try container.encode(path, forKey: .path)
                if recursive {
                    try container.encode(true, forKey: .recursive)
                }
            }
        }
        let params = try JSONEncoder().encode(Params(id: id, path: path, recursive: recursive))
        let result = try call(method: "sftp.remove", paramsData: params, as: RPCOKResult.self)
        guard result.ok else {
            throw RPCClientError.invalidResponse("sftp.remove was not acknowledged")
        }
    }

    // MARK: - SFTP 传输 (D2)

    /// 启动下载：把远端 remotePath 保存到本地 localPath。
    public func downloadSFTP(
        id: String,
        remotePath: String,
        localPath: String,
        overwrite: Bool,
        resume: Bool = false
    ) throws -> RPCSFTPTransferInfo {
        struct Params: Encodable {
            let id: String
            let remotePath: String
            let localPath: String
            let overwrite: Bool
            let resume: Bool

            enum CodingKeys: String, CodingKey {
                case id, remotePath, localPath, overwrite, resume
            }

            func encode(to encoder: Encoder) throws {
                var container = encoder.container(keyedBy: CodingKeys.self)
                try container.encode(id, forKey: .id)
                try container.encode(remotePath, forKey: .remotePath)
                try container.encode(localPath, forKey: .localPath)
                if overwrite {
                    try container.encode(true, forKey: .overwrite)
                }
                if resume {
                    try container.encode(true, forKey: .resume)
                }
            }
        }
        let params = try JSONEncoder().encode(
            Params(id: id, remotePath: remotePath, localPath: localPath, overwrite: overwrite, resume: resume)
        )
        return try call(method: "sftp.download", paramsData: params, as: RPCSFTPTransferInfo.self)
    }

    /// 启动上传：把本地 localPath 保存到远端 remotePath。
    public func uploadSFTP(
        id: String,
        localPath: String,
        remotePath: String,
        overwrite: Bool,
        resume: Bool = false
    ) throws -> RPCSFTPTransferInfo {
        struct Params: Encodable {
            let id: String
            let localPath: String
            let remotePath: String
            let overwrite: Bool
            let resume: Bool

            enum CodingKeys: String, CodingKey {
                case id, localPath, remotePath, overwrite, resume
            }

            func encode(to encoder: Encoder) throws {
                var container = encoder.container(keyedBy: CodingKeys.self)
                try container.encode(id, forKey: .id)
                try container.encode(localPath, forKey: .localPath)
                try container.encode(remotePath, forKey: .remotePath)
                if overwrite {
                    try container.encode(true, forKey: .overwrite)
                }
                if resume {
                    try container.encode(true, forKey: .resume)
                }
            }
        }
        let params = try JSONEncoder().encode(
            Params(id: id, localPath: localPath, remotePath: remotePath, overwrite: overwrite, resume: resume)
        )
        return try call(method: "sftp.upload", paramsData: params, as: RPCSFTPTransferInfo.self)
    }

    /// 递归下载远端目录：内核为目录内每个文件创建一个下载任务并返回任务列表。
    public func downloadSFTPDirectory(
        id: String,
        remotePath: String,
        localPath: String,
        overwrite: Bool
    ) throws -> [RPCSFTPTransferInfo] {
        struct Params: Encodable {
            let id: String
            let remotePath: String
            let localPath: String
            let overwrite: Bool

            enum CodingKeys: String, CodingKey {
                case id, remotePath, localPath, overwrite
            }

            func encode(to encoder: Encoder) throws {
                var container = encoder.container(keyedBy: CodingKeys.self)
                try container.encode(id, forKey: .id)
                try container.encode(remotePath, forKey: .remotePath)
                try container.encode(localPath, forKey: .localPath)
                if overwrite {
                    try container.encode(true, forKey: .overwrite)
                }
            }
        }
        let params = try JSONEncoder().encode(
            Params(id: id, remotePath: remotePath, localPath: localPath, overwrite: overwrite)
        )
        let result = try call(method: "sftp.downloadDir", paramsData: params, as: RPCSFTPTransferList.self)
        return result.transfers
    }

    /// 递归上传本地目录：内核创建远端目录并为其中每个文件创建一个上传任务。
    public func uploadSFTPDirectory(
        id: String,
        localPath: String,
        remotePath: String,
        overwrite: Bool
    ) throws -> [RPCSFTPTransferInfo] {
        struct Params: Encodable {
            let id: String
            let localPath: String
            let remotePath: String
            let overwrite: Bool

            enum CodingKeys: String, CodingKey {
                case id, localPath, remotePath, overwrite
            }

            func encode(to encoder: Encoder) throws {
                var container = encoder.container(keyedBy: CodingKeys.self)
                try container.encode(id, forKey: .id)
                try container.encode(localPath, forKey: .localPath)
                try container.encode(remotePath, forKey: .remotePath)
                if overwrite {
                    try container.encode(true, forKey: .overwrite)
                }
            }
        }
        let params = try JSONEncoder().encode(
            Params(id: id, localPath: localPath, remotePath: remotePath, overwrite: overwrite)
        )
        let result = try call(method: "sftp.uploadDir", paramsData: params, as: RPCSFTPTransferList.self)
        return result.transfers
    }

    /// 读取传输任务列表；id 非空时只读取该 SFTP 会话的任务。
    public func listSFTPTransfers(id: String?) throws -> [RPCSFTPTransferInfo] {
        struct Params: Encodable {
            let id: String?

            enum CodingKeys: String, CodingKey {
                case id
            }

            func encode(to encoder: Encoder) throws {
                var container = encoder.container(keyedBy: CodingKeys.self)
                if let id, !id.isEmpty {
                    try container.encode(id, forKey: .id)
                }
            }
        }
        let params = try JSONEncoder().encode(Params(id: id))
        let result = try call(method: "sftp.transfers", paramsData: params, as: RPCSFTPTransferList.self)
        return result.transfers
    }

    /// 请求取消一条传输任务（已结束任务按幂等处理）。
    public func cancelSFTPTransfer(transferID: String) throws {
        struct Params: Encodable {
            let transferId: String
        }
        let params = try JSONEncoder().encode(Params(transferId: transferID))
        let result = try call(method: "sftp.transferCancel", paramsData: params, as: RPCOKResult.self)
        guard result.ok else {
            throw RPCClientError.invalidResponse("sftp.transferCancel was not acknowledged")
        }
    }

    /// 移除一条已结束的传输任务。
    public func dismissSFTPTransfer(transferID: String) throws {
        struct Params: Encodable {
            let transferId: String
        }
        let params = try JSONEncoder().encode(Params(transferId: transferID))
        let result = try call(method: "sftp.transferDismiss", paramsData: params, as: RPCOKResult.self)
        guard result.ok else {
            throw RPCClientError.invalidResponse("sftp.transferDismiss was not acknowledged")
        }
    }

    /// 为失败或已取消的传输任务按原参数创建一个新的传输任务。
    public func retrySFTPTransfer(transferID: String, sessionID: String? = nil) throws -> RPCSFTPTransferInfo {
        struct Params: Encodable {
            let transferId: String
            let sessionId: String?

            enum CodingKeys: String, CodingKey {
                case transferId, sessionId
            }

            func encode(to encoder: Encoder) throws {
                var container = encoder.container(keyedBy: CodingKeys.self)
                try container.encode(transferId, forKey: .transferId)
                if let sessionId, !sessionId.isEmpty {
                    try container.encode(sessionId, forKey: .sessionId)
                }
            }
        }
        let params = try JSONEncoder().encode(Params(transferId: transferID, sessionId: sessionID))
        return try call(method: "sftp.transferRetry", paramsData: params, as: RPCSFTPTransferInfo.self)
    }

    /// 请求内核正常退出。
    public func shutdown() throws {
        let result = try call(method: "shutdown", paramsData: nil, as: RPCShutdownResult.self)
        guard result.ok else {
            throw RPCClientError.invalidResponse("shutdown was not acknowledged")
        }
    }

    private func call<T: Decodable & Sendable>(
        method: String,
        paramsData: Data?,
        as type: T.Type
    ) throws -> T {
        let id = nextID
        nextID += 1

        var payload: [String: Any] = [
            "jsonrpc": "2.0",
            "id": id,
            "method": method,
        ]
        if let paramsData {
            payload["params"] = try JSONSerialization.jsonObject(with: paramsData, options: [])
        }
        let body = try JSONSerialization.data(withJSONObject: payload, options: [.sortedKeys])
        var line = body
        line.append(0x0A)

        try socket.writeAll(line)
        let responseLine = try socket.readLine(maxBytes: RPCProtocol.maxMessageBytes)

        let envelope: ResponseEnvelope<T>
        do {
            envelope = try JSONDecoder().decode(ResponseEnvelope<T>.self, from: responseLine)
        } catch {
            throw RPCClientError.invalidResponse("无法解析响应：\(error.localizedDescription)")
        }
        if let rpcError = envelope.error {
            throw rpcError
        }
        guard let result = envelope.result else {
            throw RPCClientError.invalidResponse("响应缺少 result")
        }
        return result
    }
}

private struct ResponseEnvelope<T: Decodable & Sendable>: Decodable, Sendable {
    let jsonrpc: String?
    let id: Int?
    let result: T?
    let error: RPCError?
}