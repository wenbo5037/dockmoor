import DockmoorRPC
import Foundation

/// 异步主机密钥预检失败的展示错误。
struct HostKeyCheckFailure: LocalizedError {
    let message: String

    init(_ message: String) {
        self.message = message
    }

    var errorDescription: String? { message }
}

/// 主机密钥预检文案与错误码映射。
enum HostKeyCheckText {
    static func failureMessage(status: RPCHostKeyCheckResult) -> String {
        let detail = status.error?.trimmingCharacters(in: .whitespacesAndNewlines) ?? ""
        switch status.state {
        case "rejected":
            return "已拒绝该主机密钥，连接已中止。"
        case "changed":
            return "远端主机密钥与 known_hosts 记录不一致，已拒绝连接。请先核实主机身份。\n内核信息：\(detail)"
        default:
            if detail.contains("timed out") || detail.contains("timeout") {
                return "等待主机指纹确认超时，连接已中止。\n内核信息：\(detail)"
            }
            return "主机密钥校验失败，连接已中止。\n内核信息：\(detail)"
        }
    }

    /// 针对 RPC 错误码的补充中文提示；返回 nil 表示沿用通用错误格式化。
    static func rpcMessage(code: Int, raw: String) -> String? {
        switch code {
        case -32032:
            return "首次连接需要确认主机指纹，请重试并在确认浮层中选择是否信任。"
        case -32033:
            return "已拒绝该主机密钥，连接已中止。"
        case -32034:
            return "远端主机密钥与 known_hosts 记录不一致，已拒绝连接。请先核实主机身份。\n内核信息：\(raw)"
        case -32035:
            return "主机密钥校验失败，连接已中止。\n内核信息：\(raw)"
        case -32036:
            return "主机密钥校验任务不存在或已过期，请重试。"
        default:
            return nil
        }
    }
}

/// 为非会话的阻塞式 RPC（sftp.open / forward.create）执行异步主机密钥预检：
/// 启动后台任务 → 轮询任务状态与待确认请求 → 将确认请求交给表单浮层 → 预检通过后返回。
@MainActor
func ensureHostKeyConfirmed(
    core: CoreService,
    target: String,
    user: String?,
    port: Int?,
    configPath: String?,
    operation: String,
    isActive: @escaping @MainActor () -> Bool,
    onPrompt: @escaping @MainActor (RPCPendingHostKey?) -> Void
) async throws {
    let initial = try await core.beginHostKeyCheck(
        target: target,
        user: user,
        port: port,
        configPath: configPath,
        operation: operation
    )
    if initial.state == "verified" {
        onPrompt(nil)
        return
    }
    if initial.isTerminal {
        onPrompt(nil)
        throw HostKeyCheckFailure(HostKeyCheckText.failureMessage(status: initial))
    }

    var lastPromptId: String?
    while true {
        try Task.checkCancellation()
        guard isActive() else { throw CancellationError() }

        let status = try await core.hostKeyCheckStatus(jobID: initial.jobId)
        if status.state == "verified" {
            onPrompt(nil)
            return
        }
        if status.isTerminal {
            onPrompt(nil)
            throw HostKeyCheckFailure(HostKeyCheckText.failureMessage(status: status))
        }

        if let requests = try? await core.pendingHostKeys(sessionID: "") {
            let prompt = requests.first(where: { $0.jobId == initial.jobId })
            let promptId = prompt?.requestId
            if promptId != lastPromptId {
                lastPromptId = promptId
                onPrompt(prompt)
            }
        }
        try await Task.sleep(for: .milliseconds(100))
    }
}
