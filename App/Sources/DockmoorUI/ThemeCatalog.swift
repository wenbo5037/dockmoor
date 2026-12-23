import Foundation
import Observation

/// 主题目录：内置 `Dockmoor Aurora` + 本地 `themes.json` 中的自定义主题。
///
/// - 自定义主题以 `[ThemeDocument]` 形式原子写入 `themes.json`（目录 0700、文件 0600）；
/// - 导入时完整解析并校验所有 token，拒绝与内置主题重名；同名自定义主题会被替换；
/// - 文件损坏时回退为空自定义列表并记录 `lastError`，不自动覆盖原文件。
@MainActor
@Observable
public final class ThemeCatalog {
    /// 自定义主题（按名称不区分大小写排序）。内置主题不在此列表。
    public private(set) var customThemes: [Theme]
    /// 自定义主题库文件路径（`~/Library/Application Support/Dockmoor/themes.json`）。
    public let fileURL: URL
    /// 最近一次读取/保存失败信息；成功时为 nil。
    public private(set) var lastError: String?

    public init(fileURL: URL) {
        self.fileURL = fileURL
        self.customThemes = []
        self.lastError = nil
        reload()
    }

    /// 所有可选主题：内置 Dockmoor Aurora 在前，随后是自定义主题。
    public var themes: [Theme] {
        [.aurora] + customThemes
    }

    /// 按名称取主题；找不到或为空时回退内置 Dockmoor Aurora。
    public func theme(named name: String) -> Theme {
        let trimmed = name.trimmingCharacters(in: .whitespacesAndNewlines)
        if trimmed.compare(Theme.aurora.name, options: [.caseInsensitive]) == .orderedSame {
            return .aurora
        }
        if let custom = customThemes.first(where: {
            $0.name.compare(trimmed, options: [.caseInsensitive]) == .orderedSame
        }) {
            return custom
        }
        return .aurora
    }

    /// 从设置里保存的主题名解析；找不到时回退内置主题。
    public func isBuiltinName(_ name: String) -> Bool {
        name.trimmingCharacters(in: .whitespacesAndNewlines)
            .compare(Theme.aurora.name, options: [.caseInsensitive]) == .orderedSame
    }

    /// 从 JSON 数据导入主题并立即保存到 `themes.json`；返回生成的主题。
    ///
    /// 与已有自定义主题同名（不区分大小写）时覆盖它；保存失败会回滚内存列表并抛出错误。
    @discardableResult
    public func importTheme(from data: Data) throws -> Theme {
        let document = try ThemeDocument(data: data)
        let theme = try document.toTheme()
        guard !isBuiltinName(theme.name) else {
            throw ThemeDocumentError.reservedName(theme.name)
        }

        let previous = customThemes
        var updated = customThemes.filter {
            $0.name.compare(theme.name, options: [.caseInsensitive]) != .orderedSame
        }
        updated.append(theme)
        updated.sort { $0.name.localizedCaseInsensitiveCompare($1.name) == .orderedAscending }
        customThemes = updated
        do {
            try save()
        } catch {
            customThemes = previous
            throw error
        }
        lastError = nil
        return theme
    }

    /// 把指定主题导出为格式化 JSON 文档。
    public func exportData(for theme: Theme) throws -> Data {
        try ThemeDocument(theme: theme).encodedJSON()
    }

    /// 删除自定义主题并保存（内置主题不可删除）。
    public func removeTheme(named name: String) throws {
        let previous = customThemes
        customThemes.removeAll {
            $0.name.compare(name, options: [.caseInsensitive]) == .orderedSame
        }
        guard customThemes.count != previous.count else { return }
        do {
            try save()
        } catch {
            customThemes = previous
            throw error
        }
    }

    // MARK: - 持久化

    private func reload() {
        guard FileManager.default.fileExists(atPath: fileURL.path) else {
            customThemes = []
            lastError = nil
            return
        }
        do {
            let data = try Data(contentsOf: fileURL)
            let documents = try JSONDecoder().decode([ThemeDocument].self, from: data)
            var loaded: [Theme] = []
            var skipped = 0
            for document in documents {
                do {
                    let theme = try document.toTheme()
                    guard !isBuiltinName(theme.name) else {
                        skipped += 1
                        continue
                    }
                    if !loaded.contains(where: {
                        $0.name.compare(theme.name, options: [.caseInsensitive]) == .orderedSame
                    }) {
                        loaded.append(theme)
                    }
                } catch {
                    skipped += 1
                }
            }
            loaded.sort { $0.name.localizedCaseInsensitiveCompare($1.name) == .orderedAscending }
            customThemes = loaded
            lastError = skipped > 0 ? "有 \(skipped) 个自定义主题未能加载，已跳过" : nil
        } catch {
            customThemes = []
            lastError = "读取自定义主题失败：\(error.localizedDescription)"
        }
    }

    private func save() throws {
        let documents = customThemes.map { ThemeDocument(theme: $0) }
        let encoder = JSONEncoder()
        encoder.outputFormatting = [.prettyPrinted, .sortedKeys, .withoutEscapingSlashes]
        var data = try encoder.encode(documents)
        data.append(0x0A)
        try PrivateFileWriter.write(data, to: fileURL)
    }
}