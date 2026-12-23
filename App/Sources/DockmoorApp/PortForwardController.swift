import DockmoorRPC
import Foundation
import Observation

/// 端口转发类型（与 Go 内核 forward.Kind 对齐）。
enum PortForwardKind: String, CaseIterable, Identifiable {
    case local = "local"
    case remote = "remote"
    case dynamic = "dynamic"

    var id: String { rawValue }

    var title: String {
        switch self {
        case .local: return "本地"
        case .remote: return "远程"
        case .dynamic: return "动态"
        }
    }

    var badge: String {
        switch self {
        case .local: return "本地 -L"
        case .remote: return "远程 -R"
        case .dynamic: return "动态 -D"
        }
    }

    var summary: String {
        switch self {
        case .local:
            return "本地监听端口，经 SSH 主机转发到目标主机:端口。"
        case .remote:
            return "在远端（SSH 主机）监听端口，转发回本机可达的目标主机:端口。"
        case .dynamic:
            return "本地监听端口作为 SOCKS4/5 代理，由远端解析并连接目标。"
        }
    }

    var destinationRequired: Bool {
        self != .dynamic
    }
}

/// 新增转发时的连接预填信息（来自当前选中的 SSH 终端窗格）。
struct PortForwardPrefill: Equatable {
    var target: String
    var user: String
    var port: Int
    var hostID: Int64? = nil
}

/// 新增端口转发表单状态（Sheet 绑定）。
@MainActor
@Observable
final class PortForwardDraft: Identifiable {
    let id = UUID()

    var kind: PortForwardKind = .local
    var target: String { didSet { clearHostIDIfChanged(oldValue, target) } }
    var username: String { didSet { clearHostIDIfChanged(oldValue, username) } }
    var portText: String { didSet { clearHostIDIfChanged(oldValue, portText) } }
    var configPath: String = ""
    var hostID: Int64?
    var listenHost: String = "127.0.0.1"
    var listenPortText: String = ""
    var destHost: String = ""
    var destPortText: String = ""
    var errorMessage: String?
    var isSaving: Bool = false
    var hostKeyPrompt: RPCPendingHostKey?
    var hostKeyDecisionInFlight: String?

    init(prefill: PortForwardPrefill? = nil) {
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

    /// 校验并生成可提交给内核的参数；错误信息为面向用户的中文提示。
    func validated() throws -> ValidatedForwardRequest {
        let target = target.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !target.isEmpty else {
            throw PortForwardValidationError("连接目标不能为空（主机名、IP 或 ssh config 别名）。")
        }
        let trimmedUser = username.trimmingCharacters(in: .whitespacesAndNewlines)
        let sshPort = try parseOptionalPort(portText, field: "SSH 端口")
        let trimmedConfig = configPath.trimmingCharacters(in: .whitespacesAndNewlines)
        if !trimmedConfig.isEmpty && !trimmedConfig.hasPrefix("/") {
            throw PortForwardValidationError("SSH config 路径需为绝对路径（或留空使用默认配置）。")
        }
        let host = listenHost.trimmingCharacters(in: .whitespacesAndNewlines)
        let resolvedHost = host.isEmpty ? "127.0.0.1" : host
        let listenPort = try parseRequiredPort(listenPortText, field: "监听端口")

        var resolvedDestHost: String?
        var resolvedDestPort: Int?
        if kind.destinationRequired {
            let dest = destHost.trimmingCharacters(in: .whitespacesAndNewlines)
            guard !dest.isEmpty else {
                throw PortForwardValidationError("目标主机不能为空。")
            }
            resolvedDestHost = dest
            resolvedDestPort = try parseRequiredPort(destPortText, field: "目标端口")
        }

        return ValidatedForwardRequest(
            kind: kind.rawValue,
            target: target,
            user: trimmedUser.isEmpty ? nil : trimmedUser,
            port: sshPort,
            configPath: trimmedConfig.isEmpty ? nil : trimmedConfig,
            listenHost: resolvedHost,
            listenPort: listenPort,
            destHost: resolvedDestHost,
            destPort: resolvedDestPort,
            hostID: hostID
        )
    }

    private func parseRequiredPort(_ text: String, field: String) throws -> Int {
        let trimmed = text.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !trimmed.isEmpty else {
            throw PortForwardValidationError("\(field)不能为空。")
        }
        guard let value = Int(trimmed), (1...65535).contains(value) else {
            throw PortForwardValidationError("\(field)需为 1–65535 的整数。")
        }
        return value
    }

    private func parseOptionalPort(_ text: String, field: String) throws -> Int? {
        let trimmed = text.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !trimmed.isEmpty else { return nil }
        guard let value = Int(trimmed), (1...65535).contains(value) else {
            throw PortForwardValidationError("\(field)需为 1–65535 的整数（或留空使用默认配置）。")
        }
        return value
    }
}

struct ValidatedForwardRequest {
    let kind: String
    let target: String
    let user: String?
    let port: Int?
    let configPath: String?
    let listenHost: String
    let listenPort: Int
    let destHost: String?
    let destPort: Int?
    let hostID: Int64?
}

struct PortForwardValidationError: LocalizedError {
    let message: String

    init(_ message: String) {
        self.message = message
    }

    var errorDescription: String? { message }
}

/// 端口转发面板状态：周期刷新内核中的转发列表，管理新增表单与取消操作。
@MainActor
@Observable
final class PortForwardController {
    private(set) var forwardings: [RPCForwardInfo] = []
    private(set) var errorMessage: String?
    private(set) var isLoading: Bool = false
    private(set) var cancelingIDs: Set<String> = []
    var draft: PortForwardDraft?

    private weak var core: CoreService?
    private var pollTask: Task<Void, Never>?
    private var refreshInFlight = false

    var activeCount: Int {
        forwardings.filter { $0.state == "active" }.count
    }

    var failedCount: Int {
        forwardings.filter { $0.state == "failed" }.count
    }

    /// 由 App 启动流程调用：绑定内核并开始周期刷新（2 秒）。
    func startIfNeeded(core: CoreService) async {
        self.core = core
        if pollTask == nil {
            pollTask = Task { [weak self] in
                while !Task.isCancelled {
                    try? await Task.sleep(for: .seconds(2))
                    if Task.isCancelled { break }
                    await self?.refresh(silent: true)
                }
            }
        }
        await refresh(silent: true)
    }

    /// 停止轮询（App 退出时调用；实际转发由内核负责清理）。
    func shutdown() {
        pollTask?.cancel()
        pollTask = nil
        core = nil
        draft = nil
    }

    func refresh(silent: Bool = false) async {
        guard let core, core.isConnected else {
            forwardings = []
            return
        }
        guard !refreshInFlight else { return }
        refreshInFlight = true
        defer { refreshInFlight = false }
        if !silent {
            isLoading = true
        }
        defer {
            if !silent {
                isLoading = false
            }
        }
        do {
            let latest = try await core.listForwards()
            forwardings = latest
            if !silent {
                errorMessage = nil
            }
        } catch {
            if !silent {
                errorMessage = PortForwardErrorText.describe(error)
            }
        }
    }

    func beginDraft(prefill: PortForwardPrefill? = nil) {
        errorMessage = nil
        draft = PortForwardDraft(prefill: prefill)
    }

    func cancelDraft() {
        guard let draft else { return }
        // 普通创建请求进行中禁用取消；等待主机指纹确认时允许关闭并拒绝该请求。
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
            draft.errorMessage = PortForwardErrorText.describe(error)
        }
    }

    func submitDraft() async {
        guard let draft, let core else { return }
        draft.errorMessage = nil
        let request: ValidatedForwardRequest
        do {
            request = try draft.validated()
        } catch {
            draft.errorMessage = PortForwardErrorText.describe(error)
            return
        }
        draft.isSaving = true
        defer {
            if self.draft === draft { draft.isSaving = false }
        }
        do {
            try await ensureHostKeyConfirmed(
                core: core,
                target: request.target,
                user: request.user,
                port: request.port,
                configPath: request.configPath,
                operation: "forward",
                isActive: { [weak self, weak draft] in
                    guard let self, let draft else { return false }
                    return self.draft === draft
                },
                onPrompt: { [weak draft] prompt in
                    draft?.hostKeyPrompt = prompt
                }
            )
            guard self.draft === draft else { throw CancellationError() }
            _ = try await core.createForward(
                kind: request.kind,
                target: request.target,
                user: request.user,
                port: request.port,
                configPath: request.configPath,
                listenHost: request.listenHost,
                listenPort: request.listenPort,
                destHost: request.destHost,
                destPort: request.destPort,
                hostId: request.hostID
            )
            self.draft = nil
            errorMessage = nil
            await refresh(silent: true)
        } catch is CancellationError {
            return
        } catch {
            guard self.draft === draft else { return }
            draft.hostKeyPrompt = nil
            draft.errorMessage = PortForwardErrorText.describe(error)
        }
    }

    func cancelForward(id: String) async {
        guard let core, !cancelingIDs.contains(id) else { return }
        cancelingIDs.insert(id)
        defer { cancelingIDs.remove(id) }
        do {
            try await core.cancelForward(id: id)
            errorMessage = nil
            await refresh(silent: true)
        } catch {
            errorMessage = PortForwardErrorText.describe(error)
        }
    }
}

/// 把内核/校验错误转换成适合界面展示的中文提示。
enum PortForwardErrorText {
    static func describe(_ error: Error) -> String {
        if let validation = error as? PortForwardValidationError {
            return validation.message
        }
        if let rpc = error as? RPCError {
            if let hostKeyMessage = HostKeyCheckText.rpcMessage(code: rpc.code, raw: clean(rpc.message)) {
                return hostKeyMessage
            }
            switch rpc.code {
            case -32020:
                return "指定的 SSH config 文件不存在，请检查路径。"
            case -32040:
                return "该端口转发已不存在，列表已刷新。"
            case -32041:
                return "完全相同的端口转发已存在，请先取消原转发或更换监听端口。"
            case -32602:
                return "参数不合法：\(clean(rpc.message))"
            default:
                return clean(rpc.message)
            }
        }
        return error.localizedDescription
    }

    private static func clean(_ message: String) -> String {
        let prefixes = ["forward: ", "ssh: "]
        var result = message
        for prefix in prefixes where result.hasPrefix(prefix) {
            result.removeFirst(prefix.count)
        }
        return result
    }
}