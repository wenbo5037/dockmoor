import Darwin
import Foundation
import Observation

/// VNC 会话的打开目标：SSH 隧道主机 + SSH 主机侧可达的 VNC 目标 + 期望画面尺寸。
public struct VNCConnectTarget: Equatable, Sendable {
    public let hostID: Int64
    public let title: String
    public let sshTarget: String
    public let sshUser: String
    public let sshPort: Int
    public let remoteHost: String
    public let remotePort: Int
    public let width: Int
    public let height: Int

    public init(
        hostID: Int64,
        title: String,
        sshTarget: String,
        sshUser: String,
        sshPort: Int,
        remoteHost: String,
        remotePort: Int,
        width: Int,
        height: Int
    ) {
        self.hostID = hostID
        self.title = title
        self.sshTarget = sshTarget
        self.sshUser = sshUser
        self.sshPort = sshPort
        self.remoteHost = remoteHost
        self.remotePort = remotePort
        self.width = width
        self.height = height
    }
}

/// VNC 连接表单状态（由 TerminalSessionController 持有，避免使用 @State 宏）。
@MainActor
@Observable
public final class VNCConnectDraft {
    public init() {}

    public var host: RPCHost?
    public var title = ""
    public var sshTarget = ""
    public var sshUser = ""
    public var sshPort = 22

    public var remoteHost = VNCConnectDraft.defaultRemoteHost
    public var remotePortText = String(VNCConnectDraft.defaultRemotePort)
    public var widthText = String(VNCConnectDraft.defaultWidth)
    public var heightText = String(VNCConnectDraft.defaultHeight)

    public var credentialConfigured = false
    public var isCheckingCredential = false
    public var credentialError: String?

    public var isSubmitting = false
    public var errorMessage: String?

    public static let defaultSshPort = 22
    public static let defaultRemoteHost = "127.0.0.1"
    public static let defaultRemotePort = 5900
    public static let defaultWidth = 1920
    public static let defaultHeight = 1080
    public static let maxWidth = 7680
    public static let maxHeight = 4320
    /// 与 Go 内核 VNC 默认三缓冲帧环上限一致：4096 + 3 * width * height * 4 ≤ 512 MiB。
    public static let maxRingBytes: UInt64 = 512 * 1024 * 1024
    public static let ringHeaderBytes: UInt64 = 4096
    public static let ringSlots: UInt64 = 3

    public var trimmedSSHTarget: String {
        sshTarget.trimmingCharacters(in: .whitespacesAndNewlines)
    }

    public var trimmedSSHUser: String {
        sshUser.trimmingCharacters(in: .whitespacesAndNewlines)
    }

    public var trimmedRemoteHost: String {
        remoteHost.trimmingCharacters(in: .whitespacesAndNewlines)
    }

    public var parsedRemotePort: Int? {
        Self.parseInteger(remotePortText, range: 1...65535)
    }

    public var parsedWidth: Int? {
        Self.parseInteger(widthText, range: 1...Self.maxWidth)
    }

    public var parsedHeight: Int? {
        Self.parseInteger(heightText, range: 1...Self.maxHeight)
    }

    public var tunnelText: String {
        let hostPart = trimmedSSHUser.isEmpty
            ? trimmedSSHTarget
            : "\(trimmedSSHUser)@\(trimmedSSHTarget)"
        return "\(hostPart):\(sshPort)"
    }

    public var endpointText: String {
        let host = trimmedRemoteHost
        let displayHost = host.contains(":") ? "[\(host)]" : host
        return "\(displayHost):\(parsedRemotePort.map(String.init) ?? remotePortText)"
    }

    public var resolutionText: String {
        guard let width = parsedWidth, let height = parsedHeight else {
            return "无效尺寸"
        }
        return "\(width)×\(height)"
    }

    public var sshTargetValidationError: String? {
        Self.validateTarget(trimmedSSHTarget, label: "SSH 目标主机")
    }

    public var sshPortValidationError: String? {
        (1...65535).contains(sshPort) ? nil : "SSH 端口需为 1–65535 的整数。"
    }

    public var remoteHostValidationError: String? {
        let value = trimmedRemoteHost
        if value.isEmpty {
            return "远端 VNC 主机不能为空。"
        }
        if value.utf8.count > 253 {
            return "远端 VNC 主机过长（最多 253 字节）。"
        }
        if value.hasPrefix("-") {
            return "远端 VNC 主机不能以 - 开头。"
        }
        if Self.isIPLiteral(value) {
            return nil
        }
        for scalar in value.unicodeScalars {
            if scalar.value > 0x7F {
                return "远端 VNC 主机需为 ASCII 主机名或 IP 地址。"
            }
            let isASCIIAlphaNumeric = (scalar.value >= 0x30 && scalar.value <= 0x39)
                || (scalar.value >= 0x41 && scalar.value <= 0x5A)
                || (scalar.value >= 0x61 && scalar.value <= 0x7A)
            if isASCIIAlphaNumeric || scalar == "." || scalar == "-" || scalar == "_" {
                continue
            }
            return "远端 VNC 主机包含无效字符。"
        }
        return nil
    }

    public var remotePortValidationError: String? {
        parsedRemotePort == nil ? "远端 VNC 端口需为 1–65535 的整数。" : nil
    }

    public var widthValidationError: String? {
        parsedWidth == nil ? "画面宽度需为 1–\(Self.maxWidth) 的整数。" : nil
    }

    public var heightValidationError: String? {
        parsedHeight == nil ? "画面高度需为 1–\(Self.maxHeight) 的整数。" : nil
    }

    public var ringBudgetValidationError: String? {
        guard let width = parsedWidth, let height = parsedHeight else { return nil }
        let slotBytes = UInt64(width) * UInt64(height) * 4
        let total = Self.ringHeaderBytes + Self.ringSlots * slotBytes
        if total > Self.maxRingBytes {
            return "画面尺寸过大：\(width)×\(height) 超出 VNC 三缓冲帧环上限（512 MiB）。"
        }
        return nil
    }

    public var validationMessage: String? {
        sshTargetValidationError
            ?? sshPortValidationError
            ?? remoteHostValidationError
            ?? remotePortValidationError
            ?? widthValidationError
            ?? heightValidationError
            ?? ringBudgetValidationError
    }

    public var canSubmit: Bool {
        host != nil && validationMessage == nil && !isCheckingCredential && !isSubmitting
    }

    public var credentialStatusText: String {
        if isCheckingCredential {
            return "正在检查该主机在 macOS Keychain 中是否保存密码…"
        }
        if let credentialError {
            return "无法读取 Keychain 凭据状态：\(credentialError)（仍可尝试无密码连接）"
        }
        if credentialConfigured {
            return "已保存该主机的 Keychain 密码；连接时会作为 VNC 密码经 fd 3 注入独立 helper，不经过 RPC、argv、环境变量、文件或日志。"
        }
        return "该主机未保存密码；连接时将尝试无密码 VNC 认证，若远端要求 VNCAuth 请先在主机编辑中保存密码。"
    }

    public func configure(host: RPCHost) {
        self.host = host
        let trimmedName = host.name.trimmingCharacters(in: .whitespacesAndNewlines)
        title = trimmedName.isEmpty ? host.hostname : trimmedName
        sshTarget = host.hostname
        sshUser = host.username.trimmingCharacters(in: .whitespacesAndNewlines)
        sshPort = host.port > 0 ? host.port : Self.defaultSshPort
        let savedRemoteHost = host.vncRemoteHost.trimmingCharacters(in: .whitespacesAndNewlines)
        remoteHost = savedRemoteHost.isEmpty ? Self.defaultRemoteHost : savedRemoteHost
        remotePortText = String(host.vncRemotePort > 0 ? host.vncRemotePort : Self.defaultRemotePort)
        widthText = String(Self.defaultWidth)
        heightText = String(Self.defaultHeight)
        credentialConfigured = false
        isCheckingCredential = false
        credentialError = nil
        isSubmitting = false
        errorMessage = nil
    }

    public func reset() {
        host = nil
        title = ""
        sshTarget = ""
        sshUser = ""
        sshPort = Self.defaultSshPort
        remoteHost = Self.defaultRemoteHost
        remotePortText = String(Self.defaultRemotePort)
        widthText = String(Self.defaultWidth)
        heightText = String(Self.defaultHeight)
        credentialConfigured = false
        isCheckingCredential = false
        credentialError = nil
        isSubmitting = false
        errorMessage = nil
    }

    public func makeTarget() -> VNCConnectTarget? {
        guard let host,
              validationMessage == nil,
              let remotePort = parsedRemotePort,
              let width = parsedWidth,
              let height = parsedHeight
        else {
            return nil
        }
        return VNCConnectTarget(
            hostID: host.id,
            title: title,
            sshTarget: trimmedSSHTarget,
            sshUser: trimmedSSHUser,
            sshPort: sshPort,
            remoteHost: trimmedRemoteHost,
            remotePort: remotePort,
            width: width,
            height: height
        )
    }

    /// 从 host 记录构造默认目标（测试与快速打开用）。
    public static func defaultTarget(for host: RPCHost) -> VNCConnectTarget {
        let draft = VNCConnectDraft()
        draft.configure(host: host)
        return draft.makeTarget()!
    }

    private static func parseInteger(_ text: String, range: ClosedRange<Int>) -> Int? {
        let trimmed = text.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !trimmed.isEmpty, trimmed.allSatisfy({ $0.isASCII && $0.isNumber }),
              let value = Int(trimmed), range.contains(value)
        else {
            return nil
        }
        return value
    }

    private static func validateTarget(_ value: String, label: String) -> String? {
        if value.isEmpty {
            return "\(label)不能为空。"
        }
        if value.utf8.count > 255 {
            return "\(label)过长（最多 255 字节）。"
        }
        if value.hasPrefix("-") {
            return "\(label)不能以 - 开头。"
        }
        for scalar in value.unicodeScalars {
            if scalar.value <= 0x20 || scalar.value == 0x7F
                || scalar == "/" || scalar == "\\" || scalar == "@"
            {
                return "\(label)包含无效字符。"
            }
        }
        return nil
    }

    private static func isIPLiteral(_ value: String) -> Bool {
        var addr4 = in_addr()
        if inet_pton(AF_INET, value, &addr4) == 1 {
            return true
        }
        var addr6 = in6_addr()
        return inet_pton(AF_INET6, value, &addr6) == 1
    }
}

/// VNC 失败提示映射（保留内核原始信息，便于排查）。
public enum VNCFailureMessages {
    public static func startFailure(_ error: Error) -> String {
        if let rpc = error as? RPCError {
            switch rpc.code {
            case -32100:
                if rpc.message.localizedCaseInsensitiveContains("not available") {
                    return "VNC 不可用：未找到 DockmoorVNCHelper 或 SSH 隧道组件，请重新构建应用。\n内核信息：\(rpc.message)"
                }
                return "无法启动 VNC 会话：\(rpc.message)"
            case -32602:
                return "VNC 连接参数无效：请检查 SSH 目标、远端 VNC 地址、端口与画面尺寸。\n内核信息：\(rpc.message)"
            case -32060:
                return "无法读取该主机的 Keychain 密码。\n内核信息：\(rpc.message)"
            default:
                break
            }
        }
        return "无法创建 VNC 会话：\(error.localizedDescription)"
    }

    public static func failureMessage(_ raw: String) -> String {
        let message = raw.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !message.isEmpty else {
            return "VNC 会话失败。"
        }
        if message.contains("password_required") {
            return "远端 VNC 要求密码，但该主机尚未在 Keychain 保存密码。请先在主机编辑中保存密码，再重新连接。\n内核信息：\(message)"
        }
        if message.contains("authentication_failed") {
            return "VNC 认证失败：请检查该主机在 Keychain 中保存的 VNC 密码。\n内核信息：\(message)"
        }
        if message.contains("unsupported_security") {
            return "不支持该 VNC 服务器的安全类型（仅支持无密码或 VNCAuth）。\n内核信息：\(message)"
        }
        if message.contains("resolution_mismatch") {
            return "VNC 画面尺寸不匹配：请按远端桌面实际分辨率填写宽度和高度后重试。\n内核信息：\(message)"
        }
        if message.contains("connect_timeout") {
            return "VNC 连接超时：请检查 SSH 隧道与远端 VNC 地址。\n内核信息：\(message)"
        }
        if message.contains("host key was not accepted") {
            return "已拒绝该 SSH 主机密钥，VNC 隧道已中止。"
        }
        if message.contains("REMOTE HOST IDENTIFICATION HAS CHANGED") || message.contains("host key has changed") {
            return "远端 SSH 主机密钥与 known_hosts 记录不一致，已拒绝建立 VNC 隧道。请先核实主机身份。\n内核信息：\(message)"
        }
        if message.contains("host key verification canceled") || message.contains("host key confirmation") {
            return "SSH 主机密钥确认未完成或已超时，VNC 隧道已中止。\n内核信息：\(message)"
        }
        if message.contains("open SSH tunnel") || message.contains("ssh:") {
            return "SSH 隧道建立失败：请确认 SSH 主机可达、known_hosts 已信任该主机且允许本地端口转发。\n内核信息：\(message)"
        }
        if message.contains("connection lost") {
            return "VNC 连接已断开：远端 VNC 服务或 SSH 隧道已结束。\n内核信息：\(message)"
        }
        if message.contains("connection_failed") || message.contains("connection refused") {
            return "无法建立 VNC 连接：请确认 SSH 隧道已连通且远端 VNC 服务正在监听。\n内核信息：\(message)"
        }
        if message.contains("VNC is not available") {
            return "VNC 不可用：未找到 DockmoorVNCHelper，请重新构建应用。\n内核信息：\(message)"
        }
        return "VNC 连接失败：\(message)"
    }
}
