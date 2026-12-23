import Foundation
import Testing
@testable import DockmoorRPC

@Suite("RDP 证书确认模型")
struct RDPCertificatePromptTests {
    private func makePrompt(
        fingerprint: String = "a9:03:f0:52:20:4b:40:0c:b7:89:43:80:f0:b4:d3:7e:3b:b8:e4:c8:ba:4e:41:1c:9f:c2:60:ad:e2:75:d4:6f",
        changed: Bool = false,
        hostMismatch: Bool = false,
        legacy: Bool = false,
        oldFingerprint: String = ""
    ) -> RDPCertificatePrompt {
        RDPCertificatePrompt(
            requestId: 7,
            host: "192.168.1.20",
            port: 3389,
            commonName: "win.local",
            subject: "CN = win.local",
            issuer: "CN = win.local",
            fingerprint: fingerprint,
            flags: hostMismatch ? 0x80 : 0,
            changed: changed,
            hostMismatch: hostMismatch,
            legacy: legacy,
            oldSubject: changed ? "CN = old.local" : "",
            oldIssuer: changed ? "CN = old.local" : "",
            oldFingerprint: oldFingerprint
        )
    }

    @Test("指纹规范化为大写冒号分隔，并支持 64 位无冒号输入")
    func fingerprintFormatting() {
        let colon = makePrompt()
        #expect(colon.formattedFingerprint.hasPrefix("A9:03:F0:52"))
        #expect(colon.formattedFingerprint.split(separator: ":").count == 32)
        let compact = makePrompt(fingerprint: String(repeating: "ab", count: 32))
        #expect(compact.formattedFingerprint.hasPrefix("AB:AB:AB"))
        #expect(compact.formattedFingerprint.split(separator: ":").count == 32)
        #expect(RDPCertificatePrompt.formatFingerprint("  ") == "")
        #expect(RDPCertificatePrompt.formatFingerprint("aa:BB:cc") == "AA:BB:CC")
    }

    @Test("首次确认与风险文案")
    func presentationText() {
        let normal = makePrompt()
        #expect(normal.id == 7)
        #expect(normal.target == "192.168.1.20:3389")
        #expect(normal.title == "确认 RDP 服务器证书")
        #expect(normal.acceptTitle == "接受并连接")
        #expect(normal.riskNotes.isEmpty)
        #expect(!normal.hasRiskFlag)
        #expect(normal.persistenceNote.contains("known_hosts"))

        let risky = makePrompt(
            changed: true,
            hostMismatch: true,
            legacy: true,
            oldFingerprint: "11:22:33"
        )
        #expect(risky.title == "RDP 服务器证书已变化")
        #expect(risky.acceptTitle == "接受新证书并连接")
        #expect(risky.hasRiskFlag)
        #expect(risky.riskNotes.count == 3)
        #expect(risky.formattedOldFingerprint == "11:22:33")
        #expect(risky.riskNotes[0].contains("证书"))
        #expect(risky.riskNotes[1].contains("不匹配"))
        #expect(risky.riskNotes[2].contains("弱证书算法"))
    }

    @Test("JSON 解码兼容缺省字段")
    func tolerantDecoding() throws {
        let json = """
        {"requestId": 12, "host": "rdp.example.com", "port": 3390, "fingerprint": "AA:BB", "changed": true}
        """
        let decoded = try JSONDecoder().decode(RDPCertificatePrompt.self, from: Data(json.utf8))
        #expect(decoded.requestId == 12)
        #expect(decoded.host == "rdp.example.com")
        #expect(decoded.port == 3390)
        #expect(decoded.changed)
        #expect(decoded.commonName == "")
        #expect(decoded.hostMismatch == false)
        #expect(decoded.flags == 0)
    }
}
