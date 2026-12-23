import Darwin
import DockmoorFrames
import Foundation
import Testing
@testable import DockmoorRPC

@Suite("RDP 协议与二进制流")
struct RDPStreamTests {
    private func makeBeginPayload(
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

    @Test("Begin 元数据解码与严格校验")
    func decodeBegin() throws {
        let payload = makeBeginPayload(
            sequence: 42,
            timestampNs: 123456789,
            frameWidth: 1920,
            frameHeight: 1080,
            stride: 7680,
            x: 10,
            y: 20,
            width: 300,
            height: 200,
            totalBytes: 300 * 200 * 4,
            fullFrame: false
        )
        let header = try RDPFrameCodec.decodeBegin(payload)
        #expect(header.sequence == 42)
        #expect(header.timestampNs == 123456789)
        #expect(header.frameWidth == 1920)
        #expect(header.frameHeight == 1080)
        #expect(header.stride == 7680)
        #expect(header.x == 10)
        #expect(header.y == 20)
        #expect(header.width == 300)
        #expect(header.height == 200)
        #expect(header.totalBytes == 240_000)
        #expect(!header.fullFrame)

        #expect(throws: (any Error).self) {
            try RDPFrameCodec.decodeBegin(Data(payload.dropLast()))
        }
        var badReserved = [UInt8](payload)
        badReserved[49] = 1
        #expect(throws: (any Error).self) {
            try RDPFrameCodec.decodeBegin(Data(badReserved))
        }
        let badTotal = makeBeginPayload(
            sequence: 1, timestampNs: 0, frameWidth: 16, frameHeight: 16, stride: 64,
            x: 0, y: 0, width: 16, height: 16, totalBytes: 10, fullFrame: true
        )
        #expect(throws: (any Error).self) {
            try RDPFrameCodec.decodeBegin(badTotal)
        }
        let oversized = makeBeginPayload(
            sequence: 1, timestampNs: 0, frameWidth: 8000, frameHeight: 1080, stride: 32000,
            x: 0, y: 0, width: 8000, height: 1080, totalBytes: 8000 * 1080 * 4, fullFrame: true
        )
        #expect(throws: (any Error).self) {
            try RDPFrameCodec.decodeBegin(oversized)
        }
    }

    @Test("分辨率档位仅 1080p 与 4K 两档，4K Begin 元数据可解码")
    func resolutionsAnd4KBegin() throws {
        #expect(RDPResolution.allCases == [.hd, .uhd4K])
        #expect(RDPResolution.hd.width == 1920 && RDPResolution.hd.height == 1080)
        #expect(RDPResolution.uhd4K.width == 3840 && RDPResolution.uhd4K.height == 2160)
        #expect(RDPResolution.hd.toggled == .uhd4K)
        #expect(RDPResolution.uhd4K.toggled == .hd)
        #expect(RDPResolution.hd.label == "1080p" && RDPResolution.uhd4K.label == "4K")

        let payload = makeBeginPayload(
            sequence: 1, timestampNs: 99, frameWidth: 3840, frameHeight: 2160,
            stride: 3840 * 4, x: 0, y: 0, width: 3840, height: 2160,
            totalBytes: 3840 * 2160 * 4, fullFrame: true
        )
        let header = try RDPFrameCodec.decodeBegin(payload)
        #expect(header.frameWidth == 3840 && header.frameHeight == 2160)
        #expect(header.totalBytes == 33_177_600)
        #expect(header.fullFrame && header.totalBytes <= RDPFrameCodec.maxFrameBytes)
    }

    @Test("键鼠输入编码为固定 8 字节大端负载")
    func encodeInput() {
        let key = RDPFrameCodec.encodeInput(.key(scancode: 0x1E, extended: true, down: true))
        #expect(key == Data([1, 0x1E, 3, 0, 0, 0, 0, 0]))
        let keyUp = RDPFrameCodec.encodeInput(.key(scancode: 0x1E, extended: false, down: false))
        #expect(keyUp == Data([1, 0x1E, 0, 0, 0, 0, 0, 0]))

        let unicode = RDPFrameCodec.encodeInput(.unicode(codepoint: 0x4E2D, down: true))
        #expect(unicode == Data([2, 1, 0, 0, 0x4E, 0x2D, 0, 0]))

        let move = RDPFrameCodec.encodeInput(.mouse(action: .move, x: 0x1234, y: 0x00FF, wheelDelta: 0))
        #expect(move == Data([3, 1, 0, 0, 0x12, 0x34, 0x00, 0xFF]))
        let wheel = RDPFrameCodec.encodeInput(.mouse(action: .wheel, x: 100, y: 200, wheelDelta: -3))
        #expect(wheel == Data([3, 8, 0xFD, 0, 0x00, 0x64, 0x00, 0xC8]))
        let rightDown = RDPFrameCodec.encodeInput(.mouse(action: .rightDown, x: 1, y: 2, wheelDelta: 0))
        #expect(rightDown == Data([3, 4, 0, 0, 0, 1, 0, 2]))

        #expect(RDPFrameCodec.encodeInput(.key(scancode: 0, extended: false, down: true)) == nil)
        #expect(RDPFrameCodec.encodeInput(.unicode(codepoint: 0xD800, down: true)) == nil)
        #expect(RDPFrameCodec.encodeInput(.unicode(codepoint: 0, down: true)) == nil)
        #expect(RDPFrameCodec.encodeInput(.mouse(action: .move, x: -1, y: 0, wheelDelta: 0)) == nil)
        #expect(RDPFrameCodec.encodeInput(.mouse(action: .move, x: 0, y: 0, wheelDelta: 1)) == nil)
        #expect(RDPFrameCodec.encodeInput(.mouse(action: .wheel, x: 0, y: 0, wheelDelta: 0)) == nil)
        #expect(RDPFrameCodec.encodeInput(.mouse(action: .wheel, x: 0, y: 0, wheelDelta: 5)) == nil)
    }

    @Test("待确认证书 JSON 解码并映射为展示模型")
    func pendingCertificateDecoding() throws {
        let json = """
        {"sessionId":"s7","requestId":18446744073709551615,"host":"10.0.0.5","port":3389,"commonName":"win","fingerprint":"A9:03","changed":true,"legacy":false}
        """
        let pending = try JSONDecoder().decode(RPCPendingRDPCertificate.self, from: Data(json.utf8))
        #expect(pending.sessionId == "s7")
        #expect(pending.requestId == UInt64.max)
        #expect(pending.host == "10.0.0.5")
        #expect(pending.prompt.requestId == UInt64.max)
        #expect(pending.prompt.target == "10.0.0.5:3389")
        #expect(pending.prompt.changed)
        #expect(pending.prompt.commonName == "win")
        #expect(pending.prompt.issuer == "")
    }

    @Test("RPCSessionInfo 兼容 width/height 缺省字段")
    func sessionInfoDimensions() throws {
        let old = """
        {"sessionId":"s1","kind":"rdp","state":"running","pid":123,"cols":0,"rows":0}
        """
        let decodedOld = try JSONDecoder().decode(RPCSessionInfo.self, from: Data(old.utf8))
        #expect(decodedOld.width == nil)
        #expect(decodedOld.height == nil)
        let new = """
        {"sessionId":"s1","kind":"rdp","state":"running","pid":123,"cols":0,"rows":0,"width":1920,"height":1080}
        """
        let decodedNew = try JSONDecoder().decode(RPCSessionInfo.self, from: Data(new.utf8))
        #expect(decodedNew.width == 1920)
        #expect(decodedNew.height == 1080)
    }

    @Test("RDPStream 重组 Begin+分片、转发输入并上报退出")
    func streamReassembly() async throws {
        let path = "/tmp/dockmoor-rdp-stream-test-\(UUID().uuidString).sock"
        let server = try FakeUnixServer(path: path)
        let events = EventBox()
        let serverInputs = EventBox()

        server.acceptAndRun { fd in
            // 读取 attach 帧并校验 session id。
            guard let attach = readFrame(fd) else { return }
            serverInputs.record("attach:\(attach.type):\(String(data: attach.payload, encoding: .utf8) ?? "")")
            // 发 Begin + 两个 Chunk（4x2 画面共 32 字节）。
            var pixels = [UInt8]()
            for i in 0..<32 { pixels.append(UInt8((i * 7) & 0xFF)) }
            let begin = makeBeginPayload(
                sequence: 9, timestampNs: 77, frameWidth: 4, frameHeight: 2,
                stride: 16, x: 0, y: 0, width: 4, height: 2, totalBytes: 32, fullFrame: true
            )
            writeFrame(fd, 0x10, begin)
            writeFrame(fd, 0x11, Data(pixels[0..<20]))
            writeFrame(fd, 0x11, Data(pixels[20..<32]))

            // 读取客户端发来的输入帧。
            if let input = readFrame(fd) {
                serverInputs.record("input:\(input.type):\([UInt8](input.payload).map { String(format: "%02X", $0) }.joined())")
            }
            // 发送退出帧（code 0）。
            var exitCode = [UInt8](repeating: 0, count: 4)
            exitCode[0] = 0; exitCode[1] = 0; exitCode[2] = 0; exitCode[3] = 0
            writeFrame(fd, 0x04, Data(exitCode))
        }

        let queue = DispatchQueue(label: "dockmoor.test.rdp.events")
        let stream = try RDPStream(socketPath: path, sessionID: "sess-rdp-1", eventQueue: queue) { event in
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
        #expect(update.frameWidth == 4)
        #expect(update.frameHeight == 2)
        #expect(update.stride == 16)
        #expect(update.sequence == 9)
        #expect(update.timestampNs == 77)
        #expect(update.fullFrame)
        #expect(update.pixels.count == 32)
        #expect([UInt8](update.pixels) == (0..<32).map { UInt8(($0 * 7) & 0xFF) })

        stream.send(.key(scancode: 0x1E, extended: false, down: true))
        var gotExit = false
        for _ in 0..<100 {
            if events.values().contains("exit:0") {
                gotExit = true
                break
            }
            try await Task.sleep(for: .milliseconds(20))
        }
        #expect(gotExit)
        let recorded = serverInputs.values()
        #expect(recorded.contains("attach:6:sess-rdp-1"))
        #expect(recorded.contains("input:18:011E010000000000"))
        stream.close()
        server.stop()
    }
}

private final class EventBox: @unchecked Sendable {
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

private final class FakeUnixServer: @unchecked Sendable {
    let path: String
    private let listenFD: Int32
    private let queue = DispatchQueue(label: "dockmoor.test.rdp.server")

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

private func readExact(_ fd: Int32, _ count: Int) -> Data? {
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

private func readFrame(_ fd: Int32) -> (type: UInt8, payload: Data)? {
    guard let header = readExact(fd, 8), let bytes = [UInt8]?(Array(header)), bytes.count == 8 else {
        return nil
    }
    let length = Int(UInt32(bytes[4]) << 24 | UInt32(bytes[5]) << 16 | UInt32(bytes[6]) << 8 | UInt32(bytes[7]))
    let payload: Data
    if length == 0 {
        payload = Data()
    } else {
        guard let p = readExact(fd, length) else { return nil }
        payload = p
    }
    return (UInt8(bytes[1]), payload)
}

private func writeFrame(_ fd: Int32, _ type: UInt8, _ payload: Data) {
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
