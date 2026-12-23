import Foundation
import Observation

/// Telnet 会话的打开目标（由主机条目推导：SSH 默认端口 22 → Telnet 默认 23）。
public struct TelnetConnectTarget: Equatable, Sendable {
    public let hostID: Int64
    public let title: String
    public let target: String
    public let port: Int

    public init(hostID: Int64, title: String, target: String, port: Int) {
        self.hostID = hostID
        self.title = title
        self.target = target
        self.port = port
    }
}

/// Telnet 连接确认表单状态（由 TerminalSessionController 持有，避免使用 @State 宏）。
@MainActor
@Observable
public final class TelnetConnectDraft {
    public init() {}

    public var host: RPCHost?
    public var title = ""
    public var target = ""
    public var port = TelnetConnectDraft.defaultPort
    public var confirmed = false
    public var isChecking = false
    public var isSubmitting = false
    public var enabledForRun = false
    public var errorMessage: String?

    public static let defaultPort = 23

    /// 主机库端口为默认 SSH 22（或未设置 0）时改用 Telnet 默认 23，自定义端口原样沿用。
    public static func port(forHostPort hostPort: Int) -> Int {
        (hostPort == 0 || hostPort == 22) ? defaultPort : hostPort
    }

    public var trimmedTarget: String {
        target.trimmingCharacters(in: .whitespacesAndNewlines)
    }

    public var targetValidationError: String? {
        let value = trimmedTarget
        if value.isEmpty {
            return "目标主机不能为空。"
        }
        if value.utf8.count > 253 {
            return "目标主机过长（最多 253 字节）。"
        }
        if value.hasPrefix("-") {
            return "目标主机不能以 - 开头。"
        }
        for scalar in value.unicodeScalars {
            if scalar.value <= 0x20 || scalar.value == 0x7F
                || scalar == "/" || scalar == "\\" || scalar == "@"
            {
                return "目标主机包含无效字符。"
            }
        }
        return nil
    }

    public var portValidationError: String? {
        (1...65535).contains(port) ? nil : "Telnet 端口需为 1–65535 的整数。"
    }

    public var validationMessage: String? {
        targetValidationError ?? portValidationError
    }

    public var endpointText: String {
        port == 23 ? trimmedTarget : "\(trimmedTarget):\(port)"
    }

    public var canSubmit: Bool {
        host != nil && validationMessage == nil && confirmed && !isChecking && !isSubmitting
    }

    public var statusText: String {
        if isChecking {
            return "正在检查本次内核运行期的 Telnet 开关…"
        }
        if enabledForRun {
            return "Telnet 已在本次内核运行期启用（仅本次运行有效；重启应用后恢复关闭）"
        }
        return "Telnet 当前关闭；确认后仅对本次内核运行期启用（不持久化）"
    }

    public func configure(host: RPCHost) {
        self.host = host
        let trimmedName = host.name.trimmingCharacters(in: .whitespacesAndNewlines)
        title = trimmedName.isEmpty ? host.hostname : trimmedName
        target = host.hostname
        port = TelnetConnectDraft.port(forHostPort: host.port)
        confirmed = false
        isChecking = false
        isSubmitting = false
        enabledForRun = false
        errorMessage = nil
    }

    public func reset() {
        host = nil
        title = ""
        target = ""
        port = TelnetConnectDraft.defaultPort
        confirmed = false
        isChecking = false
        isSubmitting = false
        enabledForRun = false
        errorMessage = nil
    }

    public func makeTarget() -> TelnetConnectTarget? {
        guard let host, validationMessage == nil else { return nil }
        return TelnetConnectTarget(hostID: host.id, title: title, target: trimmedTarget, port: port)
    }
}

/// Telnet 失败提示映射（保留内核原始信息，便于排查）。
public enum TelnetFailureMessages {
    public static func startFailure(_ error: Error) -> String {
        if let rpc = error as? RPCError {
            switch rpc.code {
            case -32090:
                return "Telnet 当前已关闭：请在主机菜单重新确认并显式启用。\n内核信息：\(rpc.message)"
            case -32091:
                return "Telnet 不可用：当前内核未启用 Telnet 支持。\n内核信息：\(rpc.message)"
            case -32602:
                return "Telnet 连接参数无效：请检查目标主机与端口。\n内核信息：\(rpc.message)"
            default:
                break
            }
        }
        return "无法创建 Telnet 会话：\(error.localizedDescription)"
    }

    public static func enableFailure(_ error: Error) -> String {
        if let rpc = error as? RPCError {
            if rpc.code == -32602 {
                return "内核拒绝启用 Telnet：必须显式确认明文协议风险。\n内核信息：\(rpc.message)"
            }
            return "无法启用 Telnet：\(rpc.message)"
        }
        return "无法启用 Telnet：\(error.localizedDescription)"
    }

    public static func failureMessage(_ raw: String) -> String {
        let message = raw.trimmingCharacters(in: .whitespacesAndNewlines)
        if message.isEmpty {
            return "Telnet 连接失败。"
        }
        if message.contains("telnet: connect") || message.contains("connection refused") {
            return "无法连接 Telnet 主机：请检查地址、端口与网络，且远端已开启 Telnet 服务。\n内核信息：\(message)"
        }
        if message.contains("telnet connection error") {
            return "Telnet 连接中断：网络连接异常或远端已断开。\n内核信息：\(message)"
        }
        return "Telnet 连接失败：\(message)"
    }
}

