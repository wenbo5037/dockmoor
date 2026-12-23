import Darwin
import DockmoorFrames
import Foundation
import Testing
@testable import DockmoorRPC

@MainActor
@Suite("VNC 连接模型、帧编解码与二进制流")
struct VNCConnectTests {
    private func makeHost(
        id: Int64 = 9,
        port: Int = 2222,
        name: String = "实验机",
        hostname: String = "gw.lab",
        username: String = "alice"
    ) throws -> RPCHost {
        let json = """
        {"id": \(id), "name": "\(name)", "hostname": "\(hostname)", "port": \(port), "username": "\(username)"}
        """
        return try JSONDecoder().decode(RPCHost.self, from: Data(json.utf8))
    }

    private nonisolated func makeBeginPayload(
        sequence: UInt64,
        timestampNs: UInt64,
        frameWidth: UInt32,
        frameHeight: UInt32,
        stride: UInt32,
        x: UInt32,
        y: UInt32,
        width: UInt32,
        height: UInt32,
        totalBytes: UInt32,
        fullFrame: Bool
    ) -> Data {
        var b = [UInt8](repeating: 0, count: 52)
        func putU32(_ value: UInt32, _ offset: Int) {
            b[offset] = UInt8((value >> 24) & 0xFF)
            b[offset + 1] = UInt8((value >> 16) & 0xFF)
            b[offset + 2] = UInt8((value >> 8) & 0xFF)
            b[offset + 3] = UInt8(value & 0xFF)
        }
        putU32(UInt32(sequence >> 32), 0)
        putU32(UInt32(sequence & 0xFFFF_FFFF), 4)
        putU32(UInt32(timestampNs >> 32), 8)
        putU32(UInt32(timestampNs & 0xFFFF_FFFF), 12)
        putU32(frameWidth, 16)
        putU32(frameHeight, 20)
        putU32(stride, 24)
        putU32(x, 28)
        putU32(y, 32)
        putU32(width, 36)
        putU32(height, 40)
        putU32(totalBytes, 44)
        b[48] = fullFrame ? 1 : 0
        return Data(b)
    }

    @Test("VNC Begin 元数据解码与严格校验")
    func decodeBegin() throws {
        let payload = makeBeginPayload(
            sequence: 7,
            timestampNs: 987654,
            frameWidth: 320,
            frameHeight: 200,
            stride: 1280,
            x: 4,
            y: 6,
            width: 20,
            height: 20,
            totalBytes: 20 * 20 * 4,
            fullFrame: false
        )
        let header = try VNCFrameCodec.decodeBegin(payload)
        #expect(header.sequence == 7)
        #expect(header.timestampNs == 987654)
        #expect(header.frameWidth == 320 && header.frameHeight == 200)
        #expect(header.stride == 1280)
        #expect(header.x == 4 && header.y == 6)
        #expect(header.width == 20 && header.height == 20)
        #expect(header.totalBytes == 1600)
        #expect(!header.fullFrame)

        #expect(throws: (any Error).self) { try VNCFrameCodec.decodeBegin(Data(payload.dropLast())) }
        var badReserved = [UInt8](payload)
        badReserved[51] = 1
        #expect(throws: (any Error).self) { try VNCFrameCodec.decodeBegin(Data(badReserved)) }
        let badStride = makeBeginPayload(
            sequence: 1, timestampNs: 0, frameWidth: 16, frameHeight: 16, stride: 60,
            x: 0, y: 0, width: 16, height: 16, totalBytes: 1024, fullFrame: true
        )
        #expect(throws: (any Error).self) { try VNCFrameCodec.decodeBegin(badStride) }
        let badTotal = makeBeginPayload(
            sequence: 1, timestampNs: 0, frameWidth: 16, frameHeight: 16, stride: 64,
            x: 0, y: 0, width: 16, height: 16, totalBytes: 10, fullFrame: true
        )
        #expect(throws: (any Error).self) { try VNCFrameCodec.decodeBegin(badTotal) }
        let outOfBounds = makeBeginPayload(
            sequence: 1, timestampNs: 0, frameWidth: 16, frameHeight: 16, stride: 64,
            x: 10, y: 0, width: 8, height: 8, totalBytes: 256, fullFrame: false
        )
        #expect(throws: (any Error).self) { try VNCFrameCodec.decodeBegin(outOfBounds) }
        let oversized = makeBeginPayload(
            sequence: 1, timestampNs: 0, frameWidth: 8000, frameHeight: 1080, stride: 32000,
            x: 0, y: 0, width: 8000, height: 1080, totalBytes: 8000 * 1080 * 4, fullFrame: true
        )
        #expect(throws: (any Error).self) { try VNCFrameCodec.decodeBegin(oversized) }
    }

    @Test("VNC 键鼠输入编码为固定 8 字节大端负载")
    func encodeInput() {
        #expect(VNCFrameCodec.encodeInput(.key(keysym: 0xFF0D, down: true))
            == Data([1, 1, 0, 0, 0x00, 0x00, 0xFF, 0x0D]))
        #expect(VNCFrameCodec.encodeInput(.key(keysym: 0x61, down: false))
            == Data([1, 0, 0, 0, 0x00, 0x00, 0x00, 0x61]))
        #expect(VNCFrameCodec.encodeInput(.key(keysym: 0x0100_4E2D, down: true))
            == Data([1, 1, 0, 0, 0x01, 0x00, 0x4E, 0x2D]))

        #expect(VNCFrameCodec.encodeInput(.pointer(buttonMask: 0x05, x: 0x1234, y: 0xABCD))
            == Data([2, 0x05, 0, 0, 0x12, 0x34, 0xAB, 0xCD]))
        #expect(VNCFrameCodec.encodeInput(.pointer(buttonMask: 0x1F, x: 0, y: 0xFFFF))
            == Data([2, 0x1F, 0, 0, 0x00, 0x00, 0xFF, 0xFF]))

        #expect(VNCFrameCodec.encodeInput(.key(keysym: 0, down: true)) == nil)
        #expect(VNCFrameCodec.encodeInput(.pointer(buttonMask: 0x20, x: 0, y: 0)) == nil)
        #expect(VNCFrameCodec.encodeInput(.pointer(buttonMask: 0, x: -1, y: 0)) == nil)
        #expect(VNCFrameCodec.encodeInput(.pointer(buttonMask: 0, x: 0, y: 65536)) == nil)
    }

    @Test("连接草稿：默认值、字段映射、校验与重置")
    func draftConfigureAndValidation() throws {
        let draft = VNCConnectDraft()
        let host = try makeHost()
        draft.configure(host: host)
        #expect(draft.title == "实验机")
        #expect(draft.sshTarget == "gw.lab")
        #expect(draft.sshUser == "alice")
        #expect(draft.sshPort == 2222)
        #expect(draft.remoteHost == "127.0.0.1")
        #expect(draft.remotePortText == "5900")
        #expect(draft.widthText == "1920" && draft.heightText == "1080")
        #expect(draft.tunnelText == "alice@gw.lab:2222")
        #expect(draft.endpointText == "127.0.0.1:5900")
        #expect(draft.resolutionText == "1920×1080")
        #expect(draft.validationMessage == nil)
        #expect(draft.canSubmit)
        #expect(draft.credentialStatusText.contains("未保存"))

        draft.isCheckingCredential = true
        #expect(!draft.canSubmit)
        #expect(draft.credentialStatusText.contains("正在检查"))
        draft.isCheckingCredential = false
        draft.credentialConfigured = true
        #expect(draft.credentialStatusText.contains("Keychain"))
        #expect(!draft.credentialStatusText.contains("fd 3"))
        #expect(!draft.credentialStatusText.contains("helper"))
        draft.credentialConfigured = false
        draft.credentialError = "denied"
        #expect(draft.credentialStatusText.contains("denied"))
        draft.credentialError = nil

        draft.remoteHost = " 10.0.0.8 "
        draft.remotePortText = "5901"
        draft.widthText = "320"
        draft.heightText = "200"
        let target = try #require(draft.makeTarget())
        #expect(target.hostID == 9)
        #expect(target.title == "实验机")
        #expect(target.sshTarget == "gw.lab")
        #expect(target.sshUser == "alice")
        #expect(target.sshPort == 2222)
        #expect(target.remoteHost == "10.0.0.8")
        #expect(target.remotePort == 5901)
        #expect(target.width == 320 && target.height == 200)
        #expect(draft.endpointText == "10.0.0.8:5901")

        // IPv6 字面量通过校验并带方括号展示。
        draft.remoteHost = "::1"
        #expect(draft.remoteHostValidationError == nil)
        #expect(draft.endpointText == "[::1]:5901")

        // 非法输入逐项拒绝。
        draft.remoteHost = "   "
        #expect(draft.remoteHostValidationError != nil)
        draft.remoteHost = "-bad"
        #expect(draft.remoteHostValidationError != nil)
        draft.remoteHost = "bad host"
        #expect(draft.remoteHostValidationError != nil)
        draft.remoteHost = "主机.local"
        #expect(draft.remoteHostValidationError != nil)
        draft.remoteHost = "10.0.0.8"
        #expect(draft.remoteHostValidationError == nil)

        for badPort in ["", "0", "65536", "abc", "5900x"] {
            draft.remotePortText = badPort
            #expect(draft.remotePortValidationError != nil, "应拒绝端口：\(badPort)")
            #expect(!draft.canSubmit)
        }
        draft.remotePortText = "65535"
        #expect(draft.remotePortValidationError == nil)

        for badWidth in ["0", "7681", "-1", "12.5", ""] {
            draft.widthText = badWidth
            #expect(draft.widthValidationError != nil, "应拒绝宽度：\(badWidth)")
        }
        draft.widthText = "7680"
        draft.heightText = "4320"
        #expect(draft.widthValidationError == nil && draft.heightValidationError == nil)
        #expect(draft.ringBudgetValidationError == nil)
        draft.heightText = "4321"
        #expect(draft.heightValidationError != nil)
        draft.widthText = "320"
        draft.heightText = "200"

        draft.sshTarget = "-oProxyCommand=x"
        #expect(draft.sshTargetValidationError != nil)
        draft.sshTarget = "bad host"
        #expect(draft.sshTargetValidationError != nil)
        draft.sshTarget = "gw.lab"
        #expect(draft.sshTargetValidationError == nil)
        draft.sshPort = 0
        #expect(draft.sshPortValidationError != nil)
        draft.sshPort = 65536
        #expect(draft.sshPortValidationError != nil)
        draft.sshPort = 22
        #expect(draft.sshPortValidationError == nil)

        draft.sshUser = ""
        #expect(draft.tunnelText == "gw.lab:22")
        #expect(draft.makeTarget()?.sshUser == "")
        #expect(VNCConnectDraft.defaultTarget(for: host) == VNCConnectTarget(
            hostID: 9, title: "实验机", sshTarget: "gw.lab", sshUser: "alice", sshPort: 2222,
            remoteHost: "127.0.0.1", remotePort: 5900, width: 1920, height: 1080
        ))

        draft.reset()
        #expect(draft.host == nil)
        #expect(draft.sshTarget.isEmpty)
        #expect(draft.remoteHost == "127.0.0.1")
        #expect(draft.remotePortText == "5900")
        #expect(draft.widthText == "1920" && draft.heightText == "1080")
        #expect(!draft.canSubmit)
        #expect(draft.makeTarget() == nil)
    }

    @Test("主机多协议配置解码与 VNC 默认远端目标")
    func hostProtocolProfileAndVNCConfigure() throws {
        let json = """
        {"id": 12, "name": "多协议", "hostname": "gw.lab", "port": 2222, "username": "alice",
         "rdpPort": 13389, "rdpUsername": "administrator", "rdpDomain": "CORP",
         "vncRemoteHost": "10.0.0.8", "vncRemotePort": 5901, "favorite": true, "lastUsedAt": "2026-12-23T00:00:00Z"}
        """
        let host = try JSONDecoder().decode(RPCHost.self, from: Data(json.utf8))
        #expect(host.rdpPort == 13389)
        #expect(host.rdpUsername == "administrator")
        #expect(host.rdpDomain == "CORP")
        #expect(host.vncRemoteHost == "10.0.0.8")
        #expect(host.vncRemotePort == 5901)
        #expect(host.favorite)
        #expect(host.lastUsedAt == "2026-12-23T00:00:00Z")

        let draft = VNCConnectDraft()
        draft.configure(host: host)
        #expect(draft.sshTarget == "gw.lab")
        #expect(draft.sshPort == 2222)
        #expect(draft.remoteHost == "10.0.0.8")
        #expect(draft.remotePortText == "5901")
        #expect(draft.makeTarget()?.remoteHost == "10.0.0.8")
        #expect(draft.makeTarget()?.remotePort == 5901)

        let legacyJSON = """
        {"id": 13, "name": "旧记录", "hostname": "old.lab", "port": 22, "username": "bob"}
        """
        let legacy = try JSONDecoder().decode(RPCHost.self, from: Data(legacyJSON.utf8))
        #expect(legacy.rdpPort == 3389)
        #expect(legacy.rdpUsername.isEmpty && legacy.rdpDomain.isEmpty)
        #expect(legacy.vncRemoteHost == "127.0.0.1")
        #expect(legacy.vncRemotePort == 5900)
        #expect(!legacy.favorite && legacy.lastUsedAt.isEmpty)
    }

    @Test("主机密钥预检结果与待确认请求解码兼容旧内核")
    func hostKeyPreflightDecoding() throws {
        let checkJSON = """
        {"jobId": "hkj7", "state": "verified"}
        """
        let verified = try JSONDecoder().decode(RPCHostKeyCheckResult.self, from: Data(checkJSON.utf8))
        #expect(verified.jobId == "hkj7")
        #expect(verified.state == "verified" && verified.error == nil && verified.isTerminal)

        let checkingJSON = """
        {"jobId": "hkj8", "state": "checking", "error": ""}
        """
        let checking = try JSONDecoder().decode(RPCHostKeyCheckResult.self, from: Data(checkingJSON.utf8))
        #expect(checking.state == "checking" && !checking.isTerminal)

        let pendingJSON = """
        {"requests": [
          {"requestId": "hk1", "sessionId": "", "target": "gw.lab", "host": "gw.lab",
           "keyType": "ED25519", "fingerprint": "SHA256:abc", "prompt": "confirm?",
           "operation": "sftp", "jobId": "hkj7"}
        ]}
        """
        let pending = try JSONDecoder().decode(RPCHostKeyPendingResult.self, from: Data(pendingJSON.utf8))
        #expect(pending.requests.count == 1)
        #expect(pending.requests[0].operation == "sftp")
        #expect(pending.requests[0].jobId == "hkj7")
        #expect(pending.requests[0].sessionId.isEmpty)

        let legacyJSON = """
        {"requests": [
          {"requestId": "hk2", "sessionId": "s1", "target": "gw.lab", "host": "gw.lab",
           "keyType": "ED25519", "fingerprint": "SHA256:def", "prompt": "confirm?"}
        ]}
        """
        let legacy = try JSONDecoder().decode(RPCHostKeyPendingResult.self, from: Data(legacyJSON.utf8))
        #expect(legacy.requests.count == 1)
        #expect(legacy.requests[0].operation == nil && legacy.requests[0].jobId == nil)
    }

    @Test("失败提示映射保留内核错误码与原始原因")
    func failureMessages() {
        #expect(VNCFailureMessages.startFailure(RPCError(code: -32100, message: "VNC is not available")).contains("VNC 不可用"))
        #expect(VNCFailureMessages.startFailure(RPCError(code: -32100, message: "boom")).contains("boom"))
        #expect(VNCFailureMessages.startFailure(RPCError(code: -32602, message: "bad target")).contains("参数无效"))
        #expect(VNCFailureMessages.startFailure(RPCError(code: -32060, message: "denied")).contains("Keychain"))

        #expect(VNCFailureMessages.failureMessage("   ") == "VNC 会话失败。")
        #expect(VNCFailureMessages.failureMessage("password_required: need pass").contains("要求密码"))
        #expect(VNCFailureMessages.failureMessage("authentication_failed").contains("认证失败"))
        #expect(VNCFailureMessages.failureMessage("unsupported_security: 2").contains("安全类型"))
        #expect(VNCFailureMessages.failureMessage("resolution_mismatch: 320x200 vs 640x480").contains("画面尺寸不匹配"))
        #expect(VNCFailureMessages.failureMessage("connect_timeout").contains("连接超时"))
        #expect(VNCFailureMessages.failureMessage("vnc: open SSH tunnel: exit status 255").contains("SSH 隧道建立失败"))
        #expect(VNCFailureMessages.failureMessage("vnc: open SSH tunnel: ssh: host key was not accepted: host gw.lab").contains("已拒绝该 SSH 主机密钥"))
        #expect(VNCFailureMessages.failureMessage("vnc: open SSH tunnel: ssh: host key has changed for \"gw.lab\"").contains("主机密钥与 known_hosts 记录不一致"))
        #expect(VNCFailureMessages.failureMessage("vnc: open SSH tunnel: ssh: host key verification canceled").contains("主机密钥确认未完成"))
        #expect(VNCFailureMessages.failureMessage("vnc: connection lost").contains("连接已断开"))
        #expect(VNCFailureMessages.failureMessage("connection_failed: refused").contains("无法建立 VNC 连接"))
        #expect(VNCFailureMessages.failureMessage("VNC is not available").contains("VNC 不可用"))
        let unknown = VNCFailureMessages.failureMessage("something odd")
        #expect(unknown.contains("VNC 连接失败") && unknown.contains("something odd"))
    }

    @Test("VNCStream 重组 Begin+分片、转发键鼠输入并上报退出")
    func streamReassembly() async throws {
        let path = "/tmp/dockmoor-vnc-stream-test-\(UUID().uuidString).sock"
        let server = try VNCFakeUnixServer(path: path)
        let events = VNCEventBox()
        let serverInputs = VNCEventBox()

        server.acceptAndRun { fd in
            guard let attach = vncReadFrame(fd) else { return }
            serverInputs.record("attach:\(attach.type):\(String(data: attach.payload, encoding: .utf8) ?? "")")
            var pixels = [UInt8]()
            for i in 0..<32 { pixels.append(UInt8((i * 5) & 0xFF)) }
            let begin = makeBeginPayload(
                sequence: 11, timestampNs: 88, frameWidth: 4, frameHeight: 2,
                stride: 16, x: 0, y: 0, width: 4, height: 2, totalBytes: 32, fullFrame: true
            )
            vncWriteFrame(fd, 0x20, begin)
            vncWriteFrame(fd, 0x21, Data(pixels[0..<12]))
            vncWriteFrame(fd, 0x21, Data(pixels[12..<32]))

            for _ in 0..<2 {
                if let input = vncReadFrame(fd) {
                    serverInputs.record("input:\(input.type):\([UInt8](input.payload).map { String(format: "%02X", $0) }.joined())")
                }
            }
            var exitCode = [UInt8](repeating: 0, count: 4)
            exitCode[3] = 1
            vncWriteFrame(fd, 0x04, Data(exitCode))
        }

        let queue = DispatchQueue(label: "dockmoor.test.vnc.events")
        let stream = try VNCStream(socketPath: path, sessionID: "sess-vnc-1", eventQueue: queue) { event in
            switch event {
            case .frame(let update):
                events.recordFrame(update)
            case .exit(let code):
                events.record("exit:\(code)")
            case .error(let message):
                events.record("error:\(message)")
            case .closed:
                events.record("closed")
            }
        }

        var frame: RemoteFrameUpdate?
        for _ in 0..<100 {
            frame = events.firstFrame()
            if frame != nil { break }
            try await Task.sleep(for: .milliseconds(20))
        }
        let update = try #require(frame)
        #expect(update.frameWidth == 4 && update.frameHeight == 2 && update.stride == 16)
        #expect(update.sequence == 11 && update.timestampNs == 88)
        #expect(update.fullFrame)
        #expect(update.pixels.count == 32)
        #expect([UInt8](update.pixels) == (0..<32).map { UInt8(($0 * 5) & 0xFF) })

        stream.send(.key(keysym: 0x61, down: true))
        stream.send(.pointer(buttonMask: 0x05, x: 100, y: 200))
        var gotExit = false
        for _ in 0..<100 {
            if events.values().contains("exit:1") {
                gotExit = true
                break
            }
            try await Task.sleep(for: .milliseconds(20))
        }
        #expect(gotExit)
        let recorded = serverInputs.values()
        #expect(recorded.contains("attach:6:sess-vnc-1"))
        #expect(recorded.contains("input:34:0101000000000061"))
        #expect(recorded.contains("input:34:02050000006400C8"))
        stream.close()
        server.stop()
    }
}

private final class VNCEventBox: @unchecked Sendable {
    private let lock = NSLock()
    private var items: [String] = []
    private var frame: RemoteFrameUpdate?

    func record(_ value: String) {
        lock.lock(); items.append(value); lock.unlock()
    }

    func recordFrame(_ update: RemoteFrameUpdate) {
        lock.lock(); frame = update; lock.unlock()
    }

    func values() -> [String] {
        lock.lock(); defer { lock.unlock() }; return items
    }

    func firstFrame() -> RemoteFrameUpdate? {
        lock.lock(); defer { lock.unlock() }; return frame
    }
}

private final class VNCFakeUnixServer: @unchecked Sendable {
    let path: String
    private let listenFD: Int32
    private let queue = DispatchQueue(label: "dockmoor.test.vnc.server")

    init(path: String) throws {
        self.path = path
        unlink(path)
        let fd = Darwin.socket(AF_UNIX, SOCK_STREAM, 0)
        guard fd >= 0 else { throw NSError(domain: "test", code: Int(errno)) }
        var addr = sockaddr_un()
        addr.sun_family = sa_family_t(AF_UNIX)
        addr.sun_len = UInt8(MemoryLayout<sockaddr_un>.size)
        let bytes = Array(path.utf8)
        guard bytes.count <= MemoryLayout.size(ofValue: addr.sun_path) - 1 else {
            Darwin.close(fd)
            throw NSError(domain: "test", code: Int(ENAMETOOLONG))
        }
        withUnsafeMutableBytes(of: &addr.sun_path) { raw in
            for (i, b) in bytes.enumerated() { raw[i] = b }
        }
        let bindResult = withUnsafePointer(to: &addr) { ptr in
            ptr.withMemoryRebound(to: sockaddr.self, capacity: 1) {
                Darwin.bind(fd, $0, socklen_t(MemoryLayout<sockaddr_un>.size))
            }
        }
        guard bindResult == 0, Darwin.listen(fd, 1) == 0 else {
            Darwin.close(fd)
            throw NSError(domain: "test", code: Int(errno))
        }
        self.listenFD = fd
    }

    func acceptAndRun(_ body: @escaping @Sendable (Int32) -> Void) {
        queue.async { [listenFD] in
            let client = Darwin.accept(listenFD, nil, nil)
            guard client >= 0 else { return }
            body(client)
            Darwin.shutdown(client, SHUT_RDWR)
            Darwin.close(client)
        }
    }

    func stop() {
        Darwin.shutdown(listenFD, SHUT_RDWR)
        Darwin.close(listenFD)
        unlink(path)
    }
}

private func vncReadExact(_ fd: Int32, _ count: Int) -> Data? {
    var out = Data(count: count)
    var got = 0
    while got < count {
        let n = out.withUnsafeMutableBytes { raw -> Int in
            guard let base = raw.baseAddress else { return -1 }
            return Darwin.read(fd, base + got, count - got)
        }
        if n <= 0 { return nil }
        got += n
    }
    return out
}

private func vncReadFrame(_ fd: Int32) -> (type: UInt8, payload: Data)? {
    guard let header = vncReadExact(fd, 8) else { return nil }
    let bytes = [UInt8](header)
    let length = Int(UInt32(bytes[4]) << 24 | UInt32(bytes[5]) << 16 | UInt32(bytes[6]) << 8 | UInt32(bytes[7]))
    let payload: Data
    if length == 0 {
        payload = Data()
    } else {
        guard let p = vncReadExact(fd, length) else { return nil }
        payload = p
    }
    return (UInt8(bytes[1]), payload)
}

private func vncWriteFrame(_ fd: Int32, _ type: UInt8, _ payload: Data) {
    let length = UInt32(payload.count)
    var frame = Data()
    frame.append(0x00)
    frame.append(type)
    frame.append(0x00)
    frame.append(0x00)
    frame.append(UInt8((length >> 24) & 0xFF))
    frame.append(UInt8((length >> 16) & 0xFF))
    frame.append(UInt8((length >> 8) & 0xFF))
    frame.append(UInt8(length & 0xFF))
    frame.append(payload)
    frame.withUnsafeBytes { raw in
        guard let base = raw.baseAddress else { return }
        var sent = 0
        while sent < frame.count {
            let n = Darwin.write(fd, base + sent, frame.count - sent)
            if n <= 0 { return }
            sent += n
        }
    }
}
