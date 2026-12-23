import Darwin
import Foundation
import Observation

/// 本地 JSON 设置存储（`~/Library/Application Support/Dockmoor/settings.json`）。
///
/// 约定：
/// - 首次启动（文件不存在）使用默认值并写入 JSON；
/// - 每次修改都会先夹取范围，再原子写入（临时文件 0600 + rename），目录 0700、文件 0600；
/// - 文件损坏或无法解析时回退默认值并记录 `lastError`，不覆盖原文件，直到下一次显式保存。
@MainActor
@Observable
public final class SettingsStore {
    /// 当前生效的设置（已规范化）。
    public private(set) var settings: DockmoorSettings
    /// 本地 JSON 文件路径。
    public let fileURL: URL
    /// 最近一次读取/保存失败信息；成功时为 nil。
    public private(set) var lastError: String?

    public init(fileURL: URL) {
        self.fileURL = fileURL
        self.settings = .default
        self.lastError = nil

        if FileManager.default.fileExists(atPath: fileURL.path) {
            reload()
        } else {
            // 首次启动：落盘默认设置，同时建立 0700/0600 权限。
            save()
        }
    }

    /// 从磁盘重新加载；文件不存在时回到默认值。
    public func reload() {
        guard FileManager.default.fileExists(atPath: fileURL.path) else {
            settings = .default
            lastError = nil
            return
        }
        do {
            let data = try Data(contentsOf: fileURL)
            let decoded = try Self.makeDecoder().decode(DockmoorSettings.self, from: data)
            settings = decoded.normalized()
            lastError = nil
        } catch {
            settings = .default
            lastError = "读取设置失败：\(error.localizedDescription)"
        }
    }

    /// 规范化并原子写入本地 JSON；返回是否成功。
    @discardableResult
    public func save() -> Bool {
        let normalized = settings.normalized()
        if normalized != settings {
            settings = normalized
        }
        do {
            var data = try Self.makeEncoder().encode(normalized)
            data.append(0x0A)
            try Self.writePrivate(data, to: fileURL)
            lastError = nil
            return true
        } catch {
            lastError = "保存设置失败：\(error.localizedDescription)"
            return false
        }
    }

    /// 修改外观设置：立即规范化、更新内存状态并持久化。
    public func updateAppearance(_ transform: (inout AppearanceSettings) -> Void) {
        var updated = settings
        transform(&updated.appearance)
        updated.appearance = updated.appearance.normalized()
        settings = updated
        save()
    }

    /// 修改终端设置：立即规范化、更新内存状态并持久化。
    public func updateTerminal(_ transform: (inout TerminalSettings) -> Void) {
        var updated = settings
        transform(&updated.terminal)
        updated.terminal = updated.terminal.normalized()
        settings = updated
        save()
    }

    /// 恢复默认设置：重置为 `DockmoorSettings.default`（外观 + 终端），立即生效并原子写入。
    ///
    /// 不删除已导入的自定义主题文件 `themes.json`；主题名恢复为内置 `Dockmoor Aurora`。
    public func resetToDefaults() {
        settings = .default
        save()
    }

    // MARK: - 编解码

    private static func makeEncoder() -> JSONEncoder {
        let encoder = JSONEncoder()
        encoder.outputFormatting = [.prettyPrinted, .sortedKeys, .withoutEscapingSlashes]
        return encoder
    }

    private static func makeDecoder() -> JSONDecoder {
        JSONDecoder()
    }

    // MARK: - 受控写入

    /// 写入临时文件（0600）后 rename 覆盖目标，保证目录 0700、文件 0600 且不会读到半截 JSON。
    private static func writePrivate(_ data: Data, to fileURL: URL) throws {
        try PrivateFileWriter.write(data, to: fileURL)
    }
}