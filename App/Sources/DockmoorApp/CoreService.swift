import Darwin
import DockmoorRPC
import Foundation
import Observation

/// 内核握手与 ping 之后得到的状态信息。
struct CoreInfo: Equatable, Sendable {
    let coreVersion: String
    let platform: String
    let pid: Int32
    let uptimeMs: Int64
    let attachedToExisting: Bool
}

/// 内核连接状态机。
enum CoreConnectionState: Equatable {
    case idle
    case launching
    case waitingForSocket
    case handshaking
    case connected(CoreInfo)
    case failed(String)
    case stopping
}

/// 管理 dockmoord 的生命周期与 RPC 连接。
///
/// 约定：
///   - 优先附着已经运行的 dockmoord（不拥有其生命周期，退出时不关闭它）；
///   - 否则启动 App 内置的 Contents/MacOS/dockmoord，轮询 socket 就绪后握手 + ping；
///   - 退出时只对自己启动的 dockmoord 发送 shutdown，并等待退出，超时再 terminate / SIGKILL。
@MainActor
@Observable
final class CoreService {
    private(set) var state: CoreConnectionState = .idle

    private var client: RPCClient?
    private var process: Process?
    private var ownsProcess = false
    private var isStopping = false

    /// 内核控制连接是否已就绪（握手 + ping 成功）。
    var isConnected: Bool {
        if case .connected = state {
            return true
        }
        return false
    }

    /// 启动内核连接；重复调用无副作用。
    func startIfNeeded() async {
        guard state == .idle else { return }
        await start()
    }

    // MARK: - Port forwarding (C9)

    /// 创建端口转发（-L/-R/-D）。
    func createForward(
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
    ) async throws -> RPCForwardInfo {
        guard let client else {
            throw RPCClientError.notConnected
        }
        return try await client.createForward(
            kind: kind,
            target: target,
            user: user,
            port: port,
            configPath: configPath,
            listenHost: listenHost,
            listenPort: listenPort,
            destHost: destHost,
            destPort: destPort,
            hostId: hostId
        )
    }

    /// 读取端口转发列表与实时状态。
    func listForwards() async throws -> [RPCForwardInfo] {
        guard let client else {
            throw RPCClientError.notConnected
        }
        return try await client.listForwards()
    }

    /// 取消活动转发或移除失败条目。
    func cancelForward(id: String) async throws {
        guard let client else {
            throw RPCClientError.notConnected
        }
        try await client.cancelForward(id: id)
    }

    // MARK: - SFTP (D1)

    /// 建立 SFTP 会话。
    func openSFTP(
        target: String,
        user: String?,
        port: Int?,
        configPath: String?,
        autoRetry: Bool = false,
        hostId: Int64? = nil
    ) async throws -> RPCSFTPInfo {
        guard let client else {
            throw RPCClientError.notConnected
        }
        return try await client.openSFTP(
            target: target,
            user: user,
            port: port,
            configPath: configPath,
            autoRetry: autoRetry,
            hostId: hostId
        )
    }

    /// 读取 SFTP 会话的远端目录。
    func listSFTP(id: String, path: String? = nil) async throws -> RPCSFTPListing {
        guard let client else {
            throw RPCClientError.notConnected
        }
        return try await client.listSFTP(id: id, path: path)
    }

    /// 关闭 SFTP 会话。
    func closeSFTP(id: String) async throws {
        guard let client else {
            throw RPCClientError.notConnected
        }
        try await client.closeSFTP(id: id)
    }

    // MARK: - SFTP 文件操作 (D3)

    /// 创建远端目录。
    func mkdirSFTP(id: String, path: String) async throws {
        guard let client else {
            throw RPCClientError.notConnected
        }
        try await client.mkdirSFTP(id: id, path: path)
    }

    /// 重命名远端文件或目录。
    func renameSFTP(id: String, oldPath: String, newPath: String) async throws {
        guard let client else {
            throw RPCClientError.notConnected
        }
        try await client.renameSFTP(id: id, oldPath: oldPath, newPath: newPath)
    }

    /// 删除远端文件、符号链接或目录。
    func removeSFTP(id: String, path: String, recursive: Bool) async throws {
        guard let client else {
            throw RPCClientError.notConnected
        }
        try await client.removeSFTP(id: id, path: path, recursive: recursive)
    }

    // MARK: - SFTP 传输 (D2)

    /// 启动下载。
    func downloadSFTP(
        id: String,
        remotePath: String,
        localPath: String,
        overwrite: Bool,
        resume: Bool = false
    ) async throws -> RPCSFTPTransferInfo {
        guard let client else {
            throw RPCClientError.notConnected
        }
        return try await client.downloadSFTP(
            id: id,
            remotePath: remotePath,
            localPath: localPath,
            overwrite: overwrite,
            resume: resume
        )
    }

    /// 启动上传。
    func uploadSFTP(
        id: String,
        localPath: String,
        remotePath: String,
        overwrite: Bool,
        resume: Bool = false
    ) async throws -> RPCSFTPTransferInfo {
        guard let client else {
            throw RPCClientError.notConnected
        }
        return try await client.uploadSFTP(
            id: id,
            localPath: localPath,
            remotePath: remotePath,
            overwrite: overwrite,
            resume: resume
        )
    }

    /// 递归下载远端目录，返回为目录内文件创建的任务列表。
    func downloadSFTPDirectory(
        id: String,
        remotePath: String,
        localPath: String,
        overwrite: Bool
    ) async throws -> [RPCSFTPTransferInfo] {
        guard let client else {
            throw RPCClientError.notConnected
        }
        return try await client.downloadSFTPDirectory(
            id: id,
            remotePath: remotePath,
            localPath: localPath,
            overwrite: overwrite
        )
    }

    /// 递归上传本地目录，返回为目录内文件创建的任务列表。
    func uploadSFTPDirectory(
        id: String,
        localPath: String,
        remotePath: String,
        overwrite: Bool
    ) async throws -> [RPCSFTPTransferInfo] {
        guard let client else {
            throw RPCClientError.notConnected
        }
        return try await client.uploadSFTPDirectory(
            id: id,
            localPath: localPath,
            remotePath: remotePath,
            overwrite: overwrite
        )
    }

    /// 读取当前 SFTP 会话的传输列表。
    func listSFTPTransfers(id: String) async throws -> [RPCSFTPTransferInfo] {
        guard let client else {
            throw RPCClientError.notConnected
        }
        return try await client.listSFTPTransfers(id: id)
    }

    /// 取消传输任务。
    func cancelSFTPTransfer(transferID: String) async throws {
        guard let client else {
            throw RPCClientError.notConnected
        }
        try await client.cancelSFTPTransfer(transferID: transferID)
    }

    /// 移除已结束的传输任务。
    func dismissSFTPTransfer(transferID: String) async throws {
        guard let client else {
            throw RPCClientError.notConnected
        }
        try await client.dismissSFTPTransfer(transferID: transferID)
    }

    /// 重试失败或已取消的传输任务。
    func retrySFTPTransfer(transferID: String, sessionID: String? = nil) async throws -> RPCSFTPTransferInfo {
        guard let client else {
            throw RPCClientError.notConnected
        }
        return try await client.retrySFTPTransfer(transferID: transferID, sessionID: sessionID)
    }

    func shutdown() async {
        guard !isStopping else { return }
        isStopping = true
        state = .stopping

        if let client {
            if ownsProcess {
                try? await client.shutdown()
            }
            client.close()
            self.client = nil
        }

        if ownsProcess {
            await stopOwnedProcess()
        }
        ownsProcess = false
        state = .idle
    }

    // MARK: - Sessions

    /// 在已连接的内核上创建本地 PTY 会话。
    func createLocalSession(cols: UInt16, rows: UInt16) async throws -> RPCSessionInfo {
        guard let client else {
            throw RPCClientError.notConnected
        }
        return try await client.createLocalSession(cols: cols, rows: rows)
    }

    // MARK: - Serial (E1/E2)

    /// 枚举系统串口端口。
    func listSerialPorts() async throws -> [RPCSerialPort] {
        guard let client else {
            throw RPCClientError.notConnected
        }
        return try await client.listSerialPorts()
    }

    /// 打开串口会话；串口输出/输入由终端二进制流承载。
    func createSerialSession(
        port: String,
        baudRate: Int,
        dataBits: Int,
        parity: String,
        stopBits: String,
        flowControl: String,
        cols: UInt16,
        rows: UInt16
    ) async throws -> RPCSessionInfo {
        guard let client else {
            throw RPCClientError.notConnected
        }
        return try await client.createSerialSession(
            port: port,
            baudRate: baudRate,
            dataBits: dataBits,
            parity: parity,
            stopBits: stopBits,
            flowControl: flowControl,
            cols: cols,
            rows: rows
        )
    }

    // MARK: - Telnet (G1/G2)

    /// 查询本次 daemon 运行期是否已显式启用 Telnet（默认关闭）。
    func telnetStatus() async throws -> RPCTelnetStatus {
        guard let client else {
            throw RPCClientError.notConnected
        }
        return try await client.telnetStatus()
    }

    /// 显式开启/关闭 Telnet；开启必须传入 confirmInsecure=true。
    func setTelnetEnabled(_ enabled: Bool, confirmInsecure: Bool = false) async throws -> RPCTelnetStatus {
        guard let client else {
            throw RPCClientError.notConnected
        }
        return try await client.setTelnetEnabled(enabled, confirmInsecure: confirmInsecure)
    }

    /// 创建 Telnet 明文会话；输出/输入复用终端二进制流。
    func createTelnetSession(
        target: String,
        port: Int,
        cols: UInt16,
        rows: UInt16
    ) async throws -> RPCSessionInfo {
        guard let client else {
            throw RPCClientError.notConnected
        }
        return try await client.createTelnetSession(target: target, port: port, cols: cols, rows: rows)
    }

    /// 读取主机库列表（可选搜索、分组与排序）。
    func listHosts(
        search: String = "",
        groupID: Int64? = nil,
        sortBy: String = "name",
        sortDir: String = "asc"
    ) async throws -> [RPCHost] {
        guard let client else {
            throw RPCClientError.notConnected
        }
        return try await client.listHosts(
            search: search.isEmpty ? nil : search,
            groupID: groupID,
            sortBy: sortBy,
            sortDir: sortDir
        )
    }

    /// 读取单台主机。
    func getHost(_ id: Int64) async throws -> RPCHost {
        guard let client else {
            throw RPCClientError.notConnected
        }
        return try await client.getHost(id: id)
    }

    /// 新建主机。
    func createHost(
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
    ) async throws -> RPCHost {
        guard let client else {
            throw RPCClientError.notConnected
        }
        return try await client.createHost(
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
            groupID: groupID,
            tags: tags,
            notes: notes
        )
    }

    /// 更新主机。
    func updateHost(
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
    ) async throws -> RPCHost {
        guard let client else {
            throw RPCClientError.notConnected
        }
        return try await client.updateHost(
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
            groupID: groupID,
            tags: tags,
            notes: notes
        )
    }

    /// 删除主机。
    func deleteHost(_ id: Int64) async throws {
        guard let client else {
            throw RPCClientError.notConnected
        }
        try await client.deleteHost(id: id)
    }

    /// 记录主机最近一次发起连接的时间。
    func markHostUsed(_ id: Int64) async throws -> RPCHost {
        guard let client else {
            throw RPCClientError.notConnected
        }
        return try await client.markHostUsed(id: id)
    }

    /// 读取分组列表。
    func listGroups() async throws -> [RPCGroup] {
        guard let client else {
            throw RPCClientError.notConnected
        }
        return try await client.listGroups()
    }

    /// 新建分组。
    func createGroup(name: String) async throws -> RPCGroup {
        guard let client else {
            throw RPCClientError.notConnected
        }
        return try await client.createGroup(name: name)
    }

    /// 重命名分组。
    func updateGroup(id: Int64, name: String) async throws -> RPCGroup {
        guard let client else {
            throw RPCClientError.notConnected
        }
        return try await client.updateGroup(id: id, name: name)
    }

    /// 删除分组。
    func deleteGroup(id: Int64) async throws {
        guard let client else {
            throw RPCClientError.notConnected
        }
        try await client.deleteGroup(id: id)
    }

    /// 读取标签列表。
    func listTags() async throws -> [RPCTag] {
        guard let client else {
            throw RPCClientError.notConnected
        }
        return try await client.listTags()
    }

    /// 新建标签。
    func createTag(name: String) async throws -> RPCTag {
        guard let client else {
            throw RPCClientError.notConnected
        }
        return try await client.createTag(name: name)
    }

    /// 重命名标签。
    func updateTag(id: Int64, name: String) async throws -> RPCTag {
        guard let client else {
            throw RPCClientError.notConnected
        }
        return try await client.updateTag(id: id, name: name)
    }

    /// 删除标签。
    func deleteTag(id: Int64) async throws {
        guard let client else {
            throw RPCClientError.notConnected
        }
        try await client.deleteTag(id: id)
    }

    /// 创建 SSH 会话；只发送连接参数，ssh 子进程与复用由 Go 内核管理。
    func createSSHSession(
        target: String,
        user: String,
        port: Int,
        configPath: String,
        cols: UInt16,
        rows: UInt16,
        hostID: Int64? = nil
    ) async throws -> RPCSessionInfo {
        guard let client else {
            throw RPCClientError.notConnected
        }
        return try await client.createSSHSession(
            target: target,
            user: user.isEmpty ? nil : user,
            port: port > 0 ? port : nil,
            configPath: configPath.isEmpty ? nil : configPath,
            cols: cols,
            rows: rows,
            hostID: hostID
        )
    }

    /// 创建 RDP 会话；凭据由 Go 内核按 hostID 从 Keychain 读取，UI 不接触密码。
    func createRDPSession(
        target: String,
        user: String,
        port: Int,
        domain: String = "",
        hostID: Int64? = nil,
        resolution: RDPResolution = .hd
    ) async throws -> RPCSessionInfo {
        guard let client else {
            throw RPCClientError.notConnected
        }
        return try await client.createRDPSession(
            target: target,
            user: user.isEmpty ? nil : user,
            port: port > 0 ? port : nil,
            domain: domain.isEmpty ? nil : domain,
            hostID: hostID,
            resolution: resolution
        )
    }

    /// 创建 VNC 会话：强制经 SSH 隧道；凭据由 Go 内核按 hostID 读取并注入独立 helper。
    func createVNCSession(
        target: String,
        user: String,
        port: Int,
        remoteHost: String,
        remotePort: Int,
        hostID: Int64? = nil,
        width: Int,
        height: Int
    ) async throws -> RPCSessionInfo {
        guard let client else {
            throw RPCClientError.notConnected
        }
        return try await client.createVNCSession(
            target: target,
            user: user.isEmpty ? nil : user,
            port: port > 0 ? port : nil,
            remoteHost: remoteHost,
            remotePort: remotePort,
            hostID: hostID,
            width: width,
            height: height
        )
    }

    /// 查询某 RDP 会话等待确认的服务器证书。
    func pendingRDPCertificates(sessionID: String) async throws -> [RPCPendingRDPCertificate] {
        guard let client else {
            throw RPCClientError.notConnected
        }
        return try await client.pendingRDPCertificates(sessionID: sessionID)
    }

    /// 提交 RDP 服务器证书确认结果。
    func decideRDPCertificate(sessionID: String, requestID: UInt64, accept: Bool) async throws {
        guard let client else {
            throw RPCClientError.notConnected
        }
        try await client.decideRDPCertificate(
            sessionID: sessionID,
            requestID: requestID,
            accept: accept
        )
    }

    /// 通知内核 RDP 窗格的前台聚焦状态（后台标签/窗口失活时为 false，内核降帧到约 4 fps）。
    func setRDPFocus(sessionID: String, focused: Bool) async throws {
        guard let client else {
            throw RPCClientError.notConnected
        }
        try await client.setRDPFocus(sessionID: sessionID, focused: focused)
    }

    /// 查询主机在指定用途（ssh / rdp / vnc）下是否已保存密码（只读状态，不读取密码）。
    func credentialStatus(hostID: Int64, purpose: String) async throws -> RPCCredentialStatus {
        guard let client else {
            throw RPCClientError.notConnected
        }
        return try await client.credentialStatus(hostID: hostID, purpose: purpose)
    }

    /// 把主机指定用途的密码写入 macOS Keychain（单向写入，不回显）。
    func setCredential(hostID: Int64, password: String, purpose: String) async throws -> RPCCredentialStatus {
        guard let client else {
            throw RPCClientError.notConnected
        }
        return try await client.setCredential(hostID: hostID, password: password, purpose: purpose)
    }

    /// 删除主机指定用途在 macOS Keychain 中保存的密码。
    func deleteCredential(hostID: Int64, purpose: String) async throws -> RPCCredentialStatus {
        guard let client else {
            throw RPCClientError.notConnected
        }
        return try await client.deleteCredential(hostID: hostID, purpose: purpose)
    }

    /// 查询会话状态。
    func getSession(_ sessionID: String) async throws -> RPCSessionInfo {
        guard let client else {
            throw RPCClientError.notConnected
        }
        return try await client.getSession(sessionID: sessionID)
    }

    /// 查询某会话等待确认的主机密钥请求。
    func pendingHostKeys(sessionID: String) async throws -> [RPCPendingHostKey] {
        guard let client else {
            throw RPCClientError.notConnected
        }
        return try await client.pendingHostKeys(sessionID: sessionID)
    }

    /// 启动异步主机密钥预检任务（sftp / forward 这类阻塞式 RPC 前置步骤）。
    func beginHostKeyCheck(
        target: String,
        user: String?,
        port: Int?,
        configPath: String?,
        operation: String
    ) async throws -> RPCHostKeyCheckResult {
        guard let client else {
            throw RPCClientError.notConnected
        }
        return try await client.beginHostKeyCheck(
            target: target,
            user: user,
            port: port,
            configPath: configPath,
            operation: operation
        )
    }

    /// 查询异步主机密钥预检任务状态。
    func hostKeyCheckStatus(jobID: String) async throws -> RPCHostKeyCheckResult {
        guard let client else {
            throw RPCClientError.notConnected
        }
        return try await client.hostKeyCheckStatus(jobID: jobID)
    }

    /// 提交主机密钥确认结果。
    func decideHostKey(requestID: String, accept: Bool) async throws {
        guard let client else {
            throw RPCClientError.notConnected
        }
        try await client.decideHostKey(requestID: requestID, accept: accept)
    }

    /// 调整会话终端尺寸（尽力而为）。
    func resizeSession(_ sessionID: String, cols: UInt16, rows: UInt16) async {
        guard let client else { return }
        try? await client.resizeSession(sessionID: sessionID, cols: cols, rows: rows)
    }

    /// 结束并移除会话（尽力而为）。
    func closeSession(_ sessionID: String) async {
        guard let client else { return }
        try? await client.closeSession(sessionID: sessionID)
    }

    // MARK: - Start

    private func start() async {
        state = .launching

        if let info = await tryAttachToExisting() {
            state = .connected(info)
            return
        }

        guard let daemonURL = CorePaths.bundledDaemonURL else {
            state = .failed("未在 App 内找到 dockmoord（期望位于 Contents/MacOS/）")
            return
        }

        let proc = Process()
        proc.executableURL = daemonURL
        proc.arguments = []
        let outputPipe = Pipe()
        proc.standardOutput = outputPipe
        proc.standardError = outputPipe
        outputPipe.fileHandleForReading.readabilityHandler = { handle in
            let data = handle.availableData
            if data.isEmpty {
                handle.readabilityHandler = nil
                return
            }
            FileHandle.standardError.write(data)
        }

        do {
            try proc.run()
        } catch {
            state = .failed("启动 dockmoord 失败：\(error.localizedDescription)")
            return
        }
        process = proc
        ownsProcess = true

        state = .waitingForSocket
        let deadline = Date().addingTimeInterval(5.0)
        var lastError: String?

        while Date() < deadline {
            if isStopping { return }
            if !proc.isRunning {
                lastError = "dockmoord 提前退出（退出码 \(proc.terminationStatus)）"
                break
            }
            if let candidate = try? RPCClient(socketPath: CorePaths.socketPath) {
                state = .handshaking
                do {
                    let info = try await handshakeAndPing(candidate, attachedToExisting: false)
                    client = candidate
                    state = .connected(info)
                    return
                } catch {
                    candidate.close()
                    lastError = "握手失败：\(error.localizedDescription)"
                    state = .waitingForSocket
                }
            }
            try? await Task.sleep(for: .milliseconds(50))
        }

        await stopOwnedProcess()
        if !isStopping {
            state = .failed(lastError ?? "等待内核 socket 超时（5 秒）")
        }
    }

    private func tryAttachToExisting() async -> CoreInfo? {
        guard let candidate = try? RPCClient(socketPath: CorePaths.socketPath) else {
            return nil
        }
        do {
            let info = try await handshakeAndPing(candidate, attachedToExisting: true)
            client = candidate
            ownsProcess = false
            return info
        } catch {
            candidate.close()
            return nil
        }
    }

    private func handshakeAndPing(
        _ candidate: RPCClient,
        attachedToExisting: Bool
    ) async throws -> CoreInfo {
        let handshake = try await candidate.handshake(
            client: "DockmoorApp",
            clientVersion: CorePaths.appVersion
        )
        guard handshake.protocolVersion == RPCProtocol.version else {
            throw RPCClientError.incompatibleProtocol(
                got: handshake.protocolVersion,
                expected: RPCProtocol.version
            )
        }
        let ping = try await candidate.ping()
        return CoreInfo(
            coreVersion: handshake.coreVersion,
            platform: handshake.platform,
            pid: handshake.pid,
            uptimeMs: ping.uptimeMs,
            attachedToExisting: attachedToExisting
        )
    }

    // MARK: - Stop

    private func stopOwnedProcess() async {
        guard let proc = process else { return }

        // 先等待内核响应 shutdown 自行退出（最多 2 秒）。
        let gracefulDeadline = Date().addingTimeInterval(2.0)
        while proc.isRunning && Date() < gracefulDeadline {
            try? await Task.sleep(for: .milliseconds(50))
        }
        if proc.isRunning {
            proc.terminate()
            let terminateDeadline = Date().addingTimeInterval(1.0)
            while proc.isRunning && Date() < terminateDeadline {
                try? await Task.sleep(for: .milliseconds(50))
            }
        }
        if proc.isRunning {
            kill(proc.processIdentifier, SIGKILL)
        }
        process = nil
    }
}