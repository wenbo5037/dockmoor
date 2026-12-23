import Darwin
import Foundation

/// 本地 Unix domain socket 的最小同步封装。
/// 控制连接由 `RPCClient` actor 串行化读写；终端流由 `TerminalStream` 的单一读队列读取。
/// `close()` / `shutdown()` 线程安全。
final class UnixSocket: @unchecked Sendable {
    private let lock = NSLock()
    private var fd: Int32
    private var pending = Data()

    /// 连接 Unix socket；`timeout` 为 nil 时不设置收发超时（终端流使用阻塞读）。
    init(path: String, timeout: TimeInterval?) throws {
        let pathBytes = Array(path.utf8)
        var addr = sockaddr_un()
        let maxPathBytes = MemoryLayout.size(ofValue: addr.sun_path) - 1 // 预留结尾 NUL
        guard !pathBytes.isEmpty, pathBytes.count <= maxPathBytes, !pathBytes.contains(0) else {
            throw RPCClientError.socketPathInvalid(path)
        }

        addr.sun_family = sa_family_t(AF_UNIX)
        addr.sun_len = UInt8(MemoryLayout<sockaddr_un>.size)
        withUnsafeMutableBytes(of: &addr.sun_path) { raw in
            for (index, byte) in pathBytes.enumerated() {
                raw[index] = byte
            }
        }

        let sock = Darwin.socket(AF_UNIX, SOCK_STREAM, 0)
        guard sock >= 0 else {
            throw RPCClientError.systemCall("socket", errno)
        }

        // 向已关闭连接写入时不要触发 SIGPIPE 杀掉 App。
        var noSigPipe: Int32 = 1
        _ = Darwin.setsockopt(
            sock,
            SOL_SOCKET,
            SO_NOSIGPIPE,
            &noSigPipe,
            socklen_t(MemoryLayout<Int32>.size)
        )

        // 收发超时，避免内核无响应时阻塞（nil 表示不设超时）。
        if let timeout {
            var tv = timeval()
            tv.tv_sec = Int(timeout)
            tv.tv_usec = Int32((timeout - Double(Int(timeout))) * 1_000_000)
            _ = Darwin.setsockopt(sock, SOL_SOCKET, SO_RCVTIMEO, &tv, socklen_t(MemoryLayout<timeval>.size))
            _ = Darwin.setsockopt(sock, SOL_SOCKET, SO_SNDTIMEO, &tv, socklen_t(MemoryLayout<timeval>.size))
        }

        let connectResult: Int32 = withUnsafePointer(to: &addr) { pointer in
            pointer.withMemoryRebound(to: sockaddr.self, capacity: 1) { sockaddrPointer in
                Darwin.connect(sock, sockaddrPointer, socklen_t(MemoryLayout<sockaddr_un>.size))
            }
        }
        guard connectResult == 0 else {
            let code = errno
            Darwin.close(sock)
            throw RPCClientError.systemCall("connect", code)
        }

        self.fd = sock
    }

    deinit {
        close()
    }

    func close() {
        lock.lock()
        defer { lock.unlock() }
        if fd >= 0 {
            Darwin.close(fd)
            fd = -1
        }
    }

    /// 关闭收发方向以唤醒阻塞中的 recv/send（不释放 fd，随后仍需 close）。
    func shutdown() {
        lock.lock()
        let sock = fd
        lock.unlock()
        if sock >= 0 {
            _ = Darwin.shutdown(sock, SHUT_RDWR)
        }
    }

    private func currentFD() throws -> Int32 {
        lock.lock()
        defer { lock.unlock() }
        guard fd >= 0 else {
            throw RPCClientError.notConnected
        }
        return fd
    }

    /// 写入全部字节；超时或对端关闭时抛出错误。
    func writeAll(_ data: Data) throws {
        let sock = try currentFD()
        try data.withUnsafeBytes { (raw: UnsafeRawBufferPointer) in
            guard let base = raw.bindMemory(to: UInt8.self).baseAddress else { return }
            var offset = 0
            while offset < raw.count {
                let written = Darwin.send(sock, base + offset, raw.count - offset, 0)
                if written > 0 {
                    offset += written
                } else if written < 0 && errno == EINTR {
                    continue
                } else if written < 0 && (errno == EAGAIN || errno == EWOULDBLOCK) {
                    throw RPCClientError.timeout
                } else {
                    throw RPCClientError.systemCall("send", errno)
                }
            }
        }
    }

    /// 精确读取 `count` 字节（先消费缓冲中剩余数据）。
    /// 仅允许单一线程调用（`RPCClient` actor 或 `TerminalStream` 的读队列）。
    func readExact(_ count: Int) throws -> Data {
        guard count >= 0 else {
            throw RPCClientError.invalidResponse("negative read length")
        }
        let sock = try currentFD()
        while pending.count < count {
            var chunk = [UInt8](repeating: 0, count: max(4096, count - pending.count))
            let received = chunk.withUnsafeMutableBytes { raw in
                Darwin.recv(sock, raw.baseAddress, raw.count, 0)
            }
            if received > 0 {
                pending.append(contentsOf: chunk[0..<received])
            } else if received == 0 {
                throw RPCClientError.connectionClosed
            } else if errno == EINTR {
                continue
            } else if errno == EAGAIN || errno == EWOULDBLOCK {
                throw RPCClientError.timeout
            } else {
                throw RPCClientError.systemCall("recv", errno)
            }
        }
        let result = Data(pending.prefix(count))
        pending = Data(pending.dropFirst(count))
        return result
    }

    /// 读取一整行（不含结尾换行）；超过 `maxBytes` 或连接关闭时抛出错误。
    func readLine(maxBytes: Int) throws -> Data {
        let sock = try currentFD()
        while true {
            if let newlineIndex = pending.firstIndex(of: 0x0A) {
                let line = pending.subdata(in: pending.startIndex..<newlineIndex)
                pending = Data(pending[pending.index(after: newlineIndex)...])
                return line
            }
            if pending.count > maxBytes {
                throw RPCClientError.messageTooLarge
            }

            var chunk = [UInt8](repeating: 0, count: 4096)
            let received = chunk.withUnsafeMutableBytes { raw in
                Darwin.recv(sock, raw.baseAddress, raw.count, 0)
            }
            if received > 0 {
                pending.append(contentsOf: chunk[0..<received])
            } else if received == 0 {
                throw RPCClientError.connectionClosed
            } else if errno == EINTR {
                continue
            } else if errno == EAGAIN || errno == EWOULDBLOCK {
                throw RPCClientError.timeout
            } else {
                throw RPCClientError.systemCall("recv", errno)
            }
        }
    }
}