import DockmoorRPC
import Foundation
import Observation

/// 建立 SFTP 连接时的预填信息（来自当前选中的 SSH 终端窗格）。
struct SFTPPrefill: Equatable {
    var target: String
    var user: String
    var port: Int
    var hostID: Int64? = nil
}

/// 连接 SFTP 的表单状态（Sheet 绑定）。
@MainActor
@Observable
final class SFTPConnectDraft: Identifiable {
    let id = UUID()

    var target: String { didSet { clearHostIDIfChanged(oldValue, target) } }
    var username: String { didSet { clearHostIDIfChanged(oldValue, username) } }
    var portText: String { didSet { clearHostIDIfChanged(oldValue, portText) } }
    var configPath: String = ""
    var hostID: Int64?
    var errorMessage: String?
    var isSaving: Bool = false
    var hostKeyPrompt: RPCPendingHostKey?
    var hostKeyDecisionInFlight: String?

    init(prefill: SFTPPrefill? = nil) {
        self.target = prefill?.target ?? ""
        self.username = prefill?.user ?? ""
        self.hostID = prefill?.hostID
        if let port = prefill?.port, port > 0 {
            self.portText = String(port)
        } else {
            self.portText = ""
        }
    }

    private func clearHostIDIfChanged(_ old: String, _ new: String) {
        if old != new { hostID = nil }
    }

    func apply(host: RPCHost) {
        target = host.hostname
        username = host.username
        portText = String(host.port)
        hostID = host.id
    }

    func validated() throws -> ValidatedSFTPRequest {
        let trimmedTarget = target.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !trimmedTarget.isEmpty else {
            throw SFTPValidationError("连接目标不能为空（主机名、IP 或 ssh config 别名）。")
        }
        let trimmedUser = username.trimmingCharacters(in: .whitespacesAndNewlines)
        let sshPort: Int?
        let trimmedPort = portText.trimmingCharacters(in: .whitespacesAndNewlines)
        if trimmedPort.isEmpty {
            sshPort = nil
        } else {
            guard let value = Int(trimmedPort), (1...65535).contains(value) else {
                throw SFTPValidationError("SSH 端口需为 1–65535 的整数（或留空使用默认配置）。")
            }
            sshPort = value
        }
        let trimmedConfig = configPath.trimmingCharacters(in: .whitespacesAndNewlines)
        if !trimmedConfig.isEmpty && !trimmedConfig.hasPrefix("/") {
            throw SFTPValidationError("SSH config 路径需为绝对路径（或留空使用默认配置）。")
        }
        return ValidatedSFTPRequest(
            target: trimmedTarget,
            user: trimmedUser.isEmpty ? nil : trimmedUser,
            port: sshPort,
            configPath: trimmedConfig.isEmpty ? nil : trimmedConfig,
            hostID: hostID
        )
    }
}

struct ValidatedSFTPRequest {
    let target: String
    let user: String?
    let port: Int?
    let configPath: String?
    let hostID: Int64?
}

struct SFTPValidationError: LocalizedError {
    let message: String

    init(_ message: String) {
        self.message = message
    }

    var errorDescription: String? { message }
}

/// SFTP 面板状态：管理当前会话、目录列表、路径导航与连接表单。
/// 同一时刻仅保留一条 SFTP 会话；内核中的 ssh 子进程由 close 或 App 退出清理。
@MainActor
@Observable
final class SFTPController {
    private(set) var session: RPCSFTPInfo?
    private(set) var listing: RPCSFTPListing?
    private(set) var errorMessage: String?
    private(set) var isLoading: Bool = false
    private(set) var transfers: [RPCSFTPTransferInfo] = []
    private(set) var isMutating: Bool = false
    /// 单文件上传/下载是否启用断点续传；开启后取消或失败会保留临时文件，重试沿用原任务设置。
    var resumeEnabled: Bool = false
    var draft: SFTPConnectDraft?

    private weak var core: CoreService?
    private var loadGeneration = 0
    private var transferPollingTask: Task<Void, Never>?

    var isConnected: Bool {
        session != nil
    }

    var currentPath: String {
        listing?.path ?? session?.home ?? "/"
    }

    var canGoUp: Bool {
        guard let parent = listing?.parent else { return false }
        return !parent.isEmpty
    }

    /// 活跃传输数（排队中 + 传输中）。
    var runningTransferCount: Int {
        transfers.filter { SFTPTransferState.isActive($0.state) }.count
    }

    /// 由 App 启动流程绑定内核（不主动建立连接）。
    func startIfNeeded(core: CoreService) async {
        self.core = core
    }

    /// App 退出时关闭 SFTP 会话（应早于内核关闭）。
    func shutdown() async {
        loadGeneration += 1
        stopTransferPolling()
        let id = session?.id
        let core = self.core
        session = nil
        listing = nil
        transfers = []
        isMutating = false
        errorMessage = nil
        isLoading = false
        draft = nil
        if let id, let core {
            try? await core.closeSFTP(id: id)
        }
    }

    func beginDraft(prefill: SFTPPrefill? = nil) {
        errorMessage = nil
        draft = SFTPConnectDraft(prefill: prefill)
    }

    func cancelDraft() {
        guard let draft else { return }
        // 普通保存/连接请求进行中保持禁用取消；只允许在等待主机指纹确认时中止。
        if draft.isSaving && draft.hostKeyPrompt == nil { return }
        let prompt = draft.hostKeyPrompt
        let core = self.core
        self.draft = nil
        if let prompt, let core {
            Task { try? await core.decideHostKey(requestID: prompt.requestId, accept: false) }
        }
    }

    /// 提交主机指纹确认结果（表单浮层）。
    func respondHostKey(accept: Bool) async {
        guard let draft, let prompt = draft.hostKeyPrompt,
              draft.hostKeyDecisionInFlight == nil, let core else { return }
        draft.hostKeyDecisionInFlight = prompt.requestId
        defer {
            if draft.hostKeyDecisionInFlight == prompt.requestId {
                draft.hostKeyDecisionInFlight = nil
            }
        }
        do {
            try await core.decideHostKey(requestID: prompt.requestId, accept: accept)
            if draft.hostKeyPrompt?.requestId == prompt.requestId {
                draft.hostKeyPrompt = nil
            }
        } catch {
            if draft.hostKeyPrompt?.requestId == prompt.requestId {
                draft.hostKeyPrompt = nil
            }
            draft.errorMessage = SFTPErrorText.describe(error)
        }
    }

    func submitDraft() async {
        guard let draft, let core else { return }
        draft.errorMessage = nil
        let request: ValidatedSFTPRequest
        do {
            request = try draft.validated()
        } catch {
            draft.errorMessage = SFTPErrorText.describe(error)
            return
        }
        draft.isSaving = true
        defer {
            if self.draft === draft { draft.isSaving = false }
        }

        let oldID = session?.id
        do {
            try await ensureHostKeyConfirmed(
                core: core,
                target: request.target,
                user: request.user,
                port: request.port,
                configPath: request.configPath,
                operation: "sftp",
                isActive: { [weak self, weak draft] in
                    guard let self, let draft else { return false }
                    return self.draft === draft
                },
                onPrompt: { [weak draft] prompt in
                    draft?.hostKeyPrompt = prompt
                }
            )
            guard self.draft === draft else { throw CancellationError() }
            let info = try await core.openSFTP(
                target: request.target,
                user: request.user,
                port: request.port,
                configPath: request.configPath,
                autoRetry: true,
                hostId: request.hostID
            )
            do {
                let initial = try await core.listSFTP(id: info.id, path: "")
                loadGeneration += 1
                stopTransferPolling()
                session = info
                listing = initial
                transfers = []
                isMutating = false
                errorMessage = nil
                isLoading = false
                self.draft = nil
                if let oldID, oldID != info.id {
                    try? await core.closeSFTP(id: oldID)
                }
                await refreshTransfers()
                startTransferPolling()
            } catch {
                try? await core.closeSFTP(id: info.id)
                throw error
            }
        } catch is CancellationError {
            return
        } catch {
            guard self.draft === draft else { return }
            draft.hostKeyPrompt = nil
            draft.errorMessage = SFTPErrorText.describe(error)
        }
    }

    func refresh() async {
        await load(path: currentPath)
    }

    func goUp() async {
        guard let parent = listing?.parent, !parent.isEmpty else { return }
        await load(path: parent)
    }

    func enter(_ entry: RPCSFTPEntry) async {
        guard entry.isDir else { return }
        await load(path: entry.path)
    }

    func disconnect() async {
        loadGeneration += 1
        stopTransferPolling()
        let id = session?.id
        let core = self.core
        session = nil
        listing = nil
        transfers = []
        isMutating = false
        errorMessage = nil
        isLoading = false
        guard let id, let core else { return }
        do {
            try await core.closeSFTP(id: id)
        } catch {
            errorMessage = SFTPErrorText.describe(error)
        }
    }

    // MARK: - 文件操作（D3）

    /// 在当前目录下创建文件夹。
    func createDirectory(name: String) async {
        guard let core, let active = session else { return }
        if let message = SFTPNameValidator.validate(name) {
            errorMessage = message
            return
        }
        guard !isMutating else { return }
        isMutating = true
        errorMessage = nil
        defer { isMutating = false }
        do {
            try await core.mkdirSFTP(id: active.id, path: remoteChildPath(name))
            guard session?.id == active.id else { return }
            await load(path: currentPath)
        } catch {
            errorMessage = SFTPErrorText.describe(error)
        }
    }

    /// 重命名当前目录下的条目。
    func rename(entry: RPCSFTPEntry, newName: String) async {
        guard let core, let active = session else { return }
        if let message = SFTPNameValidator.validate(newName) {
            errorMessage = message
            return
        }
        if newName == entry.name { return }
        guard !isMutating else { return }
        isMutating = true
        errorMessage = nil
        defer { isMutating = false }
        do {
            try await core.renameSFTP(
                id: active.id,
                oldPath: entry.path,
                newPath: remoteChildPath(newName)
            )
            guard session?.id == active.id else { return }
            await load(path: currentPath)
        } catch {
            errorMessage = SFTPErrorText.describe(error)
        }
    }

    /// 删除当前目录下的条目；真实目录递归删除，符号链接只删除链接本身。
    func remove(entry: RPCSFTPEntry) async {
        guard let core, let active = session else { return }
        guard !isMutating else { return }
        isMutating = true
        errorMessage = nil
        defer { isMutating = false }
        let recursive = entry.isDir && !entry.isSymlink
        do {
            try await core.removeSFTP(id: active.id, path: entry.path, recursive: recursive)
            guard session?.id == active.id else { return }
            await load(path: currentPath)
        } catch {
            errorMessage = SFTPErrorText.describe(error)
        }
    }

    private func remoteChildPath(_ name: String) -> String {
        let base = currentPath.isEmpty ? "/" : currentPath
        return base == "/" ? "/" + name : base + "/" + name
    }

    // MARK: - 传输（D2）

    func startDownload(entry: RPCSFTPEntry, localPath: String, overwrite: Bool) async {
        guard let core, let active = session else { return }
        errorMessage = nil
        do {
            let transfer = try await core.downloadSFTP(
                id: active.id,
                remotePath: entry.path,
                localPath: localPath,
                overwrite: overwrite,
                resume: resumeEnabled
            )
            upsertTransfer(transfer)
            startTransferPolling()
        } catch {
            errorMessage = SFTPErrorText.describe(error)
        }
    }

    func startUpload(localPath: String, remotePath: String, overwrite: Bool) async {
        guard let core, let active = session else { return }
        errorMessage = nil
        do {
            let transfer = try await core.uploadSFTP(
                id: active.id,
                localPath: localPath,
                remotePath: remotePath,
                overwrite: overwrite,
                resume: resumeEnabled
            )
            upsertTransfer(transfer)
            startTransferPolling()
        } catch {
            errorMessage = SFTPErrorText.describe(error)
        }
    }

    /// 递归下载远端目录（内核为目录内文件创建一组下载任务）。
    func startDownloadDirectory(entry: RPCSFTPEntry, localPath: String, overwrite: Bool) async {
        guard let core, let active = session else { return }
        errorMessage = nil
        do {
            let created = try await core.downloadSFTPDirectory(
                id: active.id,
                remotePath: entry.path,
                localPath: localPath,
                overwrite: overwrite
            )
            guard session?.id == active.id else { return }
            for transfer in created {
                upsertTransfer(transfer)
            }
            startTransferPolling()
        } catch {
            errorMessage = SFTPErrorText.describe(error)
        }
    }

    /// 递归上传本地目录（内核先创建远端目录，再为目录内文件创建一组上传任务）。
    func startUploadDirectory(localPath: String, remotePath: String, overwrite: Bool) async {
        guard let core, let active = session else { return }
        errorMessage = nil
        do {
            let created = try await core.uploadSFTPDirectory(
                id: active.id,
                localPath: localPath,
                remotePath: remotePath,
                overwrite: overwrite
            )
            guard session?.id == active.id else { return }
            for transfer in created {
                upsertTransfer(transfer)
            }
            startTransferPolling()
            await load(path: currentPath)
        } catch {
            errorMessage = SFTPErrorText.describe(error)
        }
    }

    func cancelTransfer(id: String) async {
        guard let core else { return }
        do {
            try await core.cancelSFTPTransfer(transferID: id)
            await refreshTransfers()
        } catch {
            errorMessage = SFTPErrorText.describe(error)
        }
    }

    func dismissTransfer(id: String) async {
        guard let core else { return }
        do {
            try await core.dismissSFTPTransfer(transferID: id)
            transfers.removeAll { $0.id == id }
        } catch {
            errorMessage = SFTPErrorText.describe(error)
        }
    }

    /// 重试失败或已取消的传输；内核会按原参数创建新任务并返回新任务信息。
    func retryTransfer(id: String) async {
        guard let core else { return }
        errorMessage = nil
        do {
            let transfer = try await core.retrySFTPTransfer(transferID: id, sessionID: session?.id)
            upsertTransfer(transfer)
            startTransferPolling()
        } catch {
            errorMessage = SFTPErrorText.describe(error)
        }
    }

    func refreshTransfers() async {
        guard let core, let active = session else { return }
        let hadActive = transfers.contains { SFTPTransferState.isActive($0.state) }
        do {
            let latest = try await core.listSFTPTransfers(id: active.id)
            guard session?.id == active.id else { return }
            transfers = latest
            if hadActive && !latest.contains(where: { SFTPTransferState.isActive($0.state) }) {
                await load(path: currentPath)
            }
        } catch {
            guard session?.id == active.id else { return }
            if errorMessage == nil {
                errorMessage = SFTPErrorText.describe(error)
            }
        }
    }

    private func upsertTransfer(_ transfer: RPCSFTPTransferInfo) {
        if let index = transfers.firstIndex(where: { $0.id == transfer.id }) {
            transfers[index] = transfer
        } else {
            transfers.append(transfer)
        }
    }

    private func startTransferPolling() {
        guard transferPollingTask == nil, session != nil,
              transfers.contains(where: { SFTPTransferState.isActive($0.state) }) else { return }
        transferPollingTask = Task { [weak self] in
            while !Task.isCancelled {
                guard let self else { return }
                await self.refreshTransfers()
                let active = self.transfers.contains { SFTPTransferState.isActive($0.state) }
                if !active {
                    self.transferPollingTask = nil
                    return
                }
                try? await Task.sleep(for: .milliseconds(100))
            }
        }
    }

    private func stopTransferPolling() {
        transferPollingTask?.cancel()
        transferPollingTask = nil
    }

    private func load(path: String) async {
        guard let core, let active = session else { return }
        loadGeneration += 1
        let generation = loadGeneration
        isLoading = true
        do {
            let result = try await core.listSFTP(id: active.id, path: path)
            guard generation == loadGeneration, session?.id == active.id else { return }
            listing = result
            errorMessage = nil
            isLoading = false
        } catch {
            guard generation == loadGeneration, session?.id == active.id else { return }
            errorMessage = SFTPErrorText.describe(error)
            isLoading = false
        }
    }
}

/// SFTP 传输状态判断：排队中与传输中都属于活跃任务。
enum SFTPTransferState {
    static func isActive(_ state: String) -> Bool {
        state == "queued" || state == "running"
    }
}

/// 把内核/校验错误转换成适合界面展示的中文提示。
enum SFTPErrorText {
    static func describe(_ error: Error) -> String {
        if let validation = error as? SFTPValidationError {
            return validation.message
        }
        if let rpc = error as? RPCError {
            if let hostKeyMessage = HostKeyCheckText.rpcMessage(code: rpc.code, raw: clean(rpc.message)) {
                return hostKeyMessage
            }
            switch rpc.code {
            case -32020:
                return "指定的 SSH config 文件不存在，请检查路径。"
            case -32050:
                return "SFTP 会话已不存在，请重新连接。"
            case -32052:
                return "传输任务已不存在。"
            case -32053:
                return "目标文件已存在，请确认是否允许覆盖。"
            case -32054:
                return "传输任务仍在进行中，请先取消或等待完成。"
            case -32602:
                return "参数不合法：\(clean(rpc.message))"
            default:
                return clean(rpc.message)
            }
        }
        return error.localizedDescription
    }

    private static func clean(_ message: String) -> String {
        let prefixes = ["sftp: ", "ssh: "]
        var result = message
        for prefix in prefixes where result.hasPrefix(prefix) {
            result.removeFirst(prefix.count)
        }
        return result
    }
}

/// 远端新建/重命名时的单段名称校验（路径由内核再次校验）。
enum SFTPNameValidator {
    static func validate(_ name: String) -> String? {
        if name.isEmpty {
            return "名称不能为空。"
        }
        if name == "." || name == ".." {
            return "名称不能是 . 或 ..。"
        }
        if name.contains("/") {
            return "名称不能包含斜杠 /。"
        }
        if name.unicodeScalars.contains(where: { $0.value == 0 || CharacterSet.controlCharacters.contains($0) }) {
            return "名称不能包含控制字符。"
        }
        if name.utf8.count > 255 {
            return "名称过长（最多 255 字节）。"
        }
        return nil
    }
}
