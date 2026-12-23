import Foundation
import Testing
@testable import DockmoorRPC

@MainActor
@Suite("Telnet 明文确认模型与失败提示")
struct TelnetConnectTests {
    private func makeHost(port: Int = 22, name: String = "核心路由", hostname: String = "router.local") throws -> RPCHost {
        let json = """
        {"id": 9, "name": "\(name)", "hostname": "\(hostname)", "port": \(port)}
        """
        return try JSONDecoder().decode(RPCHost.self, from: Data(json.utf8))
    }

    @Test("端口映射：SSH 默认 22/未设置 0 改用 23，自定义端口原样沿用")
    func portMapping() {
        #expect(TelnetConnectDraft.port(forHostPort: 0) == 23)
        #expect(TelnetConnectDraft.port(forHostPort: 22) == 23)
        #expect(TelnetConnectDraft.port(forHostPort: 2323) == 2323)
        #expect(TelnetConnectDraft.port(forHostPort: 23) == 23)
        #expect(TelnetConnectDraft.defaultPort == 23)
    }

    @Test("确认表单：默认不可提交，必须勾选且通过本地校验")
    func draftConfigureAndSubmit() throws {
        let draft = TelnetConnectDraft()
        draft.configure(host: try makeHost(port: 22))
        #expect(draft.title == "核心路由")
        #expect(draft.target == "router.local")
        #expect(draft.port == 23)
        #expect(draft.endpointText == "router.local")
        #expect(!draft.confirmed)
        #expect(!draft.canSubmit)
        #expect(draft.validationMessage == nil)
        #expect(draft.statusText.contains("关闭"))

        draft.confirmed = true
        #expect(draft.canSubmit)
        draft.isChecking = true
        #expect(!draft.canSubmit)
        draft.isChecking = false
        draft.isSubmitting = true
        #expect(!draft.canSubmit)
        draft.isSubmitting = false
        #expect(draft.canSubmit)

        draft.target = "  router.local  "
        let target = draft.makeTarget()
        #expect(target == TelnetConnectTarget(hostID: 9, title: "核心路由", target: "router.local", port: 23))

        draft.target = "router.local"
        draft.port = 2323
        #expect(draft.endpointText == "router.local:2323")

        draft.reset()
        #expect(draft.host == nil)
        #expect(draft.target.isEmpty)
        #expect(draft.port == 23)
        #expect(!draft.confirmed)
        #expect(draft.makeTarget() == nil)
    }

    @Test("目标与端口本地校验拒绝非法输入")
    func validation() throws {
        let draft = TelnetConnectDraft()
        draft.configure(host: try makeHost())
        draft.confirmed = true

        draft.target = "   "
        #expect(draft.targetValidationError != nil)
        #expect(!draft.canSubmit)

        draft.target = String(repeating: "a", count: 254)
        #expect(draft.targetValidationError != nil)

        draft.target = "-oProxyCommand=x"
        #expect(draft.targetValidationError != nil)

        for bad in ["a b", "a/b", "a\\b", "user@host", "a\tb", "a\u{7F}b"] {
            draft.target = bad
            #expect(draft.targetValidationError != nil, "应拒绝：\(bad)")
        }

        draft.target = "router.local"
        #expect(draft.targetValidationError == nil)
        draft.port = 0
        #expect(draft.portValidationError != nil)
        #expect(!draft.canSubmit)
        draft.port = 65536
        #expect(draft.portValidationError != nil)
        draft.port = 65535
        #expect(draft.portValidationError == nil)
        #expect(draft.canSubmit)
    }

    @Test("失败提示映射保留内核错误码与原因文本")
    func failureMessages() {
        #expect(TelnetFailureMessages.startFailure(RPCError(code: -32090, message: "telnet disabled")).contains("重新确认"))
        #expect(TelnetFailureMessages.startFailure(RPCError(code: -32091, message: "no opener")).contains("未启用 Telnet 支持"))
        #expect(TelnetFailureMessages.startFailure(RPCError(code: -32602, message: "bad target")).contains("连接参数无效"))
        #expect(TelnetFailureMessages.enableFailure(RPCError(code: -32602, message: "confirm required")).contains("明文协议风险"))
        #expect(TelnetFailureMessages.enableFailure(RPCError(code: -32603, message: "boom")).contains("boom"))

        #expect(TelnetFailureMessages.failureMessage("   ") == "Telnet 连接失败。")
        #expect(TelnetFailureMessages.failureMessage("telnet: connect: connection refused").contains("无法连接 Telnet 主机"))
        #expect(TelnetFailureMessages.failureMessage("telnet connection error: reset").contains("Telnet 连接中断"))
        let other = TelnetFailureMessages.failureMessage("socket closed")
        #expect(other.contains("Telnet 连接失败"))
        #expect(other.contains("socket closed"))
    }

    @Test("Telnet 状态 JSON 解码")
    func statusDecoding() throws {
        let on = try JSONDecoder().decode(RPCTelnetStatus.self, from: Data(#"{"enabled":true}"#.utf8))
        #expect(on == RPCTelnetStatus(enabled: true))
        let off = try JSONDecoder().decode(RPCTelnetStatus.self, from: Data(#"{"enabled":false}"#.utf8))
        #expect(off == RPCTelnetStatus(enabled: false))
        #expect(throws: (any Error).self) {
            try JSONDecoder().decode(RPCTelnetStatus.self, from: Data(#"{}"#.utf8))
        }
    }
}
