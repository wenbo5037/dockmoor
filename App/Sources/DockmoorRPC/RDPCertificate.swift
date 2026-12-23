import Foundation

/// helper 上报的 RDP 服务器证书信息（与 Go `internal/rdp.CertificateInfo` / helper 事件字段对齐）。
/// UI 只能通过 `RDPCertificatePromptView` 明确接受或拒绝；不接受时默认拒绝连接。
public struct RDPCertificatePrompt: Codable, Sendable, Equatable, Identifiable {
    public let requestId: UInt64
    public let host: String
    public let port: Int
    public let commonName: String
    public let subject: String
    public let issuer: String
    public let fingerprint: String
    public let flags: UInt32
    public let changed: Bool
    public let hostMismatch: Bool
    public let legacy: Bool
    public let oldSubject: String
    public let oldIssuer: String
    public let oldFingerprint: String

    public var id: UInt64 { requestId }

    public init(
        requestId: UInt64,
        host: String,
        port: Int,
        commonName: String = "",
        subject: String = "",
        issuer: String = "",
        fingerprint: String,
        flags: UInt32 = 0,
        changed: Bool = false,
        hostMismatch: Bool = false,
        legacy: Bool = false,
        oldSubject: String = "",
        oldIssuer: String = "",
        oldFingerprint: String = ""
    ) {
        self.requestId = requestId
        self.host = host
        self.port = port
        self.commonName = commonName
        self.subject = subject
        self.issuer = issuer
        self.fingerprint = fingerprint
        self.flags = flags
        self.changed = changed
        self.hostMismatch = hostMismatch
        self.legacy = legacy
        self.oldSubject = oldSubject
        self.oldIssuer = oldIssuer
        self.oldFingerprint = oldFingerprint
    }

    private enum CodingKeys: String, CodingKey {
        case requestId, host, port, commonName, subject, issuer, fingerprint, flags
        case changed, hostMismatch, legacy, oldSubject, oldIssuer, oldFingerprint
    }

    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        self.requestId = try c.decode(UInt64.self, forKey: .requestId)
        self.host = try c.decodeIfPresent(String.self, forKey: .host) ?? ""
        self.port = try c.decodeIfPresent(Int.self, forKey: .port) ?? 3389
        self.commonName = try c.decodeIfPresent(String.self, forKey: .commonName) ?? ""
        self.subject = try c.decodeIfPresent(String.self, forKey: .subject) ?? ""
        self.issuer = try c.decodeIfPresent(String.self, forKey: .issuer) ?? ""
        self.fingerprint = try c.decodeIfPresent(String.self, forKey: .fingerprint) ?? ""
        self.flags = try c.decodeIfPresent(UInt32.self, forKey: .flags) ?? 0
        self.changed = try c.decodeIfPresent(Bool.self, forKey: .changed) ?? false
        self.hostMismatch = try c.decodeIfPresent(Bool.self, forKey: .hostMismatch) ?? false
        self.legacy = try c.decodeIfPresent(Bool.self, forKey: .legacy) ?? false
        self.oldSubject = try c.decodeIfPresent(String.self, forKey: .oldSubject) ?? ""
        self.oldIssuer = try c.decodeIfPresent(String.self, forKey: .oldIssuer) ?? ""
        self.oldFingerprint = try c.decodeIfPresent(String.self, forKey: .oldFingerprint) ?? ""
    }

    /// 目标地址，例如 `192.168.1.10:3389`。
    public var target: String { "\(host):\(port)" }

    /// 标题：证书变化时使用更醒目的措辞。
    public var title: String {
        changed ? "RDP 服务器证书已变化" : "确认 RDP 服务器证书"
    }

    /// 确认按钮标题。
    public var acceptTitle: String {
        changed ? "接受新证书并连接" : "接受并连接"
    }

    /// 格式化后的 SHA-256 指纹（大写、冒号分隔；兼容无冒号 64 位十六进制）。
    public var formattedFingerprint: String {
        Self.formatFingerprint(fingerprint)
    }

    /// 旧证书指纹（变化证书时展示）。
    public var formattedOldFingerprint: String {
        Self.formatFingerprint(oldFingerprint)
    }

    /// 需要用户特别注意的风险提示；空数组代表无明显风险标志。
    public var riskNotes: [String] {
        var notes: [String] = []
        if changed {
            notes.append("服务器出示的证书与之前记录的不同。若并非服务器重装或证书轮换，请拒绝连接。")
        }
        if hostMismatch {
            notes.append("证书名称与连接的主机不匹配（常见于自签名证书或使用 IP 直连）。")
        }
        if legacy {
            notes.append("服务器使用旧式弱证书算法，安全性不足。")
        }
        return notes
    }

    public var hasRiskFlag: Bool { changed || hostMismatch || legacy }

    /// 只对本次会话接受，不写入 FreeRDP known_hosts；库内核不持久化已接受指纹。
    public var persistenceNote: String {
        "接受只对本次连接生效，不会写入 FreeRDP known_hosts；下次连接会再次要求确认。"
    }

    public var verificationNote: String {
        "Dockmoor 仅接受 NLA + TLS 或 TLS 加密连接，并禁止回退到旧式 RDP Security。如指纹与预期不符，请拒绝。"
    }

    /// 规范化指纹显示：按冒号分割、去空白、转大写；若为 64 位连续十六进制则每两字符插入冒号。
    public static func formatFingerprint(_ raw: String) -> String {
        let trimmed = raw.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !trimmed.isEmpty else { return "" }
        let compact = trimmed.filter { !$0.isWhitespace }
        let hex = compact.replacingOccurrences(of: ":", with: "")
        let isHex = !hex.isEmpty && hex.allSatisfy { $0.isHexDigit }
        if isHex && hex.count == 64 && !compact.contains(":") {
            let chars = Array(hex.uppercased())
            var pairs: [String] = []
            pairs.reserveCapacity(32)
            var i = 0
            while i < chars.count {
                pairs.append(String(chars[i..<(i + 2)]))
                i += 2
            }
            return pairs.joined(separator: ":")
        }
        let parts = compact.split(separator: ":", omittingEmptySubsequences: true).map { $0.uppercased() }
        if parts.count > 1 {
            return parts.joined(separator: ":")
        }
        return trimmed.uppercased()
    }
}
