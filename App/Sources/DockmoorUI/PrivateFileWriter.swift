import Darwin
import Foundation

/// 应用私有文件的原子写入工具：目录 0700、文件 0600、写临时文件 + fsync + rename。
///
/// `settings.json` 与 `themes.json` 共用，保证不会读到半截 JSON，也不会放宽权限。
enum PrivateFileWriter {
    static func write(_ data: Data, to fileURL: URL) throws {
        let fileManager = FileManager.default
        let directory = fileURL.deletingLastPathComponent()
        try fileManager.createDirectory(
            at: directory,
            withIntermediateDirectories: true,
            attributes: [.posixPermissions: 0o700]
        )
        try fileManager.setAttributes([.posixPermissions: 0o700], ofItemAtPath: directory.path)

        let tempURL = directory.appendingPathComponent(
            ".\(fileURL.lastPathComponent).tmp-\(UUID().uuidString)"
        )
        let descriptor = open(tempURL.path, O_WRONLY | O_CREAT | O_EXCL, 0o600)
        guard descriptor >= 0 else {
            throw posixError(errno)
        }

        var failureCode: Int32?
        data.withUnsafeBytes { (buffer: UnsafeRawBufferPointer) in
            guard let baseAddress = buffer.baseAddress else { return }
            var offset = 0
            while offset < buffer.count {
                let written = Darwin.write(descriptor, baseAddress.advanced(by: offset), buffer.count - offset)
                if written < 0 {
                    if errno == EINTR {
                        continue
                    }
                    failureCode = errno
                    return
                }
                offset += written
            }
        }
        if failureCode == nil {
            _ = fsync(descriptor)
        }
        close(descriptor)

        if let failureCode {
            unlink(tempURL.path)
            throw posixError(failureCode)
        }
        _ = chmod(tempURL.path, 0o600)

        if rename(tempURL.path, fileURL.path) != 0 {
            let code = errno
            unlink(tempURL.path)
            throw posixError(code)
        }
    }

    private static func posixError(_ code: Int32) -> POSIXError {
        POSIXError(POSIXErrorCode(rawValue: code) ?? .EIO)
    }
}