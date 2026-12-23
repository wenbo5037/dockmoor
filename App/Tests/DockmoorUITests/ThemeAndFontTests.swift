import AppKit
import CoreText
import Foundation
import Testing
@testable import DockmoorUI

@Suite("主题 JSON、字体解析与滚动缓冲估算")
struct ThemeAndFontTests {
    private func makeTempDirectory() throws -> URL {
        let directory = FileManager.default.temporaryDirectory
            .appendingPathComponent("dockmoor-b4-\(UUID().uuidString)", isDirectory: true)
        try FileManager.default.createDirectory(at: directory, withIntermediateDirectories: true)
        return directory
    }

    private func permissions(of url: URL) throws -> Int {
        let attributes = try FileManager.default.attributesOfItem(atPath: url.path)
        return (attributes[.posixPermissions] as? NSNumber)?.intValue ?? -1
    }

    // MARK: - ThemeColor 十六进制解析

    @Test("ThemeColor 解析 #rrggbb 与 #rrggbbaa 并拒绝非法格式")
    func colorHexParsing() {
        #expect(ThemeColor(hexString: "#1a2232") == ThemeColor(hex: 0x1A2232))
        #expect(ThemeColor(hexString: "  #1A2232\n") == ThemeColor(hex: 0x1A2232))
        let translucent = ThemeColor(hexString: "#2e5f7aa6")
        #expect(translucent != nil)
        #expect(translucent?.red == 0x2E)
        #expect(translucent?.green == 0x5F)
        #expect(translucent?.blue == 0x7A)
        #expect(abs((translucent?.alpha ?? 0) - Double(0xA6) / 255.0) < 0.0001)

        #expect(ThemeColor(hexString: "1a2232") == nil)
        #expect(ThemeColor(hexString: "#12345") == nil)
        #expect(ThemeColor(hexString: "#1234567") == nil)
        #expect(ThemeColor(hexString: "#gggggg") == nil)
        #expect(ThemeColor(hexString: "") == nil)

        let opaque = ThemeColor(hex: 0x0A141E)
        #expect(opaque.hexStringWithAlpha == "#0a141e")
        #expect(ThemeColor(hexString: opaque.hexStringWithAlpha) == opaque)
        let alpha = ThemeColor(hex: 0x112233, alpha: 0xA6 / 255.0)
        #expect(alpha.hexStringWithAlpha == "#112233a6")
        #expect(ThemeColor(hexString: alpha.hexStringWithAlpha) == alpha)
    }

    // MARK: - ThemeDocument

    @Test("Dockmoor Aurora 主题文档编码再解码保持完全一致")
    func themeDocumentRoundTrip() throws {
        // 内置主题名保留给 Aurora，导出模板再导入前需要改名；这里改名后验证所有 token 无损往返。
        var original = ThemeDocument(theme: .aurora)
        original.name = "Aurora 往返测试"
        let data = try original.encodedJSON()
        let document = try ThemeDocument(data: data)
        let decoded = try document.toTheme()
        #expect(decoded.name == "Aurora 往返测试")
        #expect(decoded.windowBackground == Theme.aurora.windowBackground)
        #expect(decoded.terminalBackground == Theme.aurora.terminalBackground)
        #expect(decoded.selectionBackground == Theme.aurora.selectionBackground)
        #expect(decoded.focusBorder == Theme.aurora.focusBorder)
        #expect(decoded.ansi == Theme.aurora.ansi)
        #expect(decoded.terminalCursor == Theme.aurora.terminalCursor)
        #expect(decoded.success == Theme.aurora.success)
        #expect(ThemeDocument(theme: decoded) == original)
        #expect(document.colors.count == ThemeDocument.colorTokenNames.count)
        #expect(document.ansi.count == ThemeDocument.ansiTokenNames.count)
        #expect(document.colors["selectionBackground"] == "#2e5f7aa6")
        #expect(document.colors["windowBackground"] == "#1a2232")
    }

    @Test("主题文档校验：版本、重名、缺字段、非法颜色")
    func themeDocumentValidation() throws {
        var document = ThemeDocument(theme: .aurora)

        document.schemaVersion = 2
        #expect(throws: ThemeDocumentError.unsupportedSchemaVersion(2)) {
            _ = try document.toTheme()
        }

        document = ThemeDocument(theme: .aurora)
        document.name = "  dockmoor aurora  "
        #expect(throws: ThemeDocumentError.reservedName("dockmoor aurora")) {
            _ = try document.toTheme()
        }

        document = ThemeDocument(theme: .aurora)
        document.name = "   "
        do {
            _ = try document.toTheme()
            Issue.record("空主题名应被拒绝")
        } catch let error as ThemeDocumentError {
            guard case .invalidName = error else {
                Issue.record("应抛出 invalidName，实际为 \(error)")
                return
            }
        }

        document = ThemeDocument(theme: .aurora)
        document.name = "含/斜杠"
        do {
            _ = try document.toTheme()
            Issue.record("含路径分隔符的主题名应被拒绝")
        } catch let error as ThemeDocumentError {
            guard case .invalidName = error else {
                Issue.record("应抛出 invalidName，实际为 \(error)")
                return
            }
        }

        document = ThemeDocument(theme: .aurora)
        document.name = "缺字段主题"
        document.colors.removeValue(forKey: "windowBackground")
        #expect(throws: ThemeDocumentError.missingColor("windowBackground")) {
            _ = try document.toTheme()
        }

        document = ThemeDocument(theme: .aurora)
        document.name = "非法颜色主题"
        document.colors["focusBorder"] = "#12345"
        #expect(throws: ThemeDocumentError.invalidColor(token: "colors.focusBorder", value: "#12345")) {
            _ = try document.toTheme()
        }

        document = ThemeDocument(theme: .aurora)
        document.name = "缺少 ANSI"
        document.ansi.removeValue(forKey: "brightCyan")
        #expect(throws: ThemeDocumentError.missingANSIColor("brightCyan")) {
            _ = try document.toTheme()
        }

        do {
            _ = try ThemeDocument(data: Data("not json".utf8))
            Issue.record("非法 JSON 应被拒绝")
        } catch let error as ThemeDocumentError {
            guard case .invalidJSON = error else {
                Issue.record("应抛出 invalidJSON，实际为 \(error)")
                return
            }
        } catch {
            Issue.record("应抛出 ThemeDocumentError，实际为 \(error)")
        }
    }

    // MARK: - ThemeCatalog

    @Test("主题目录导入、导出、覆盖、持久化与权限")
    @MainActor
    func themeCatalogImportExport() throws {
        let directory = try makeTempDirectory()
        defer { try? FileManager.default.removeItem(at: directory) }
        let fileURL = directory.appendingPathComponent("themes.json", isDirectory: false)

        let catalog = ThemeCatalog(fileURL: fileURL)
        #expect(catalog.themes.count == 1)
        #expect(catalog.themes.first == .aurora)
        #expect(catalog.lastError == nil)

        var document = ThemeDocument(theme: .aurora)
        document.name = "雾蓝测试"
        document.colors["windowBackground"] = "#101820"
        document.colors["focusBorder"] = "#66ccff"
        document.ansi["green"] = "#88dd88"
        let importData = try document.encodedJSON()

        let imported = try catalog.importTheme(from: importData)
        #expect(imported.name == "雾蓝测试")
        #expect(imported.windowBackground == ThemeColor(hex: 0x101820))
        #expect(imported.focusBorder == ThemeColor(hex: 0x66CCFF))
        #expect(imported.terminalCursor == ThemeColor(hex: 0x66CCFF))
        #expect(imported.success == ThemeColor(hex: 0x88DD88))
        #expect(catalog.themes.count == 2)
        #expect(catalog.theme(named: "雾蓝测试").windowBackground == ThemeColor(hex: 0x101820))
        #expect(catalog.theme(named: "雾蓝测试").name == "雾蓝测试")
        #expect(catalog.theme(named: "不存在的主题") == .aurora)
        #expect(try permissions(of: directory) == 0o700)
        #expect(try permissions(of: fileURL) == 0o600)

        // 重新从磁盘加载。
        let reloaded = ThemeCatalog(fileURL: fileURL)
        #expect(reloaded.themes.count == 2)
        #expect(reloaded.theme(named: "雾蓝测试").focusBorder == ThemeColor(hex: 0x66CCFF))
        #expect(reloaded.theme(named: "雾蓝测试").ansi.green == ThemeColor(hex: 0x88DD88))

        // 导出后可再次解析为同一主题。
        let exported = try catalog.exportData(for: imported)
        let exportedTheme = try ThemeDocument(data: exported).toTheme()
        #expect(exportedTheme == imported)

        // 同名导入覆盖而不是追加。
        document.colors["windowBackground"] = "#0b1016"
        let replaced = try catalog.importTheme(from: try document.encodedJSON())
        #expect(replaced.windowBackground == ThemeColor(hex: 0x0B1016))
        #expect(catalog.themes.count == 2)
        #expect(catalog.theme(named: "雾蓝测试").windowBackground == ThemeColor(hex: 0x0B1016))

        // 非法或重名内置主题的导入失败且不改变现有列表。
        do {
            _ = try catalog.importTheme(from: Data("not json".utf8))
            Issue.record("非法 JSON 不应导入成功")
        } catch {
            #expect(catalog.themes.count == 2)
        }
        var reserved = document
        reserved.name = "Dockmoor Aurora"
        do {
            _ = try catalog.importTheme(from: try reserved.encodedJSON())
            Issue.record("与内置主题重名不应导入成功")
        } catch let error as ThemeDocumentError {
            guard case .reservedName = error else {
                Issue.record("应抛出 reservedName，实际为 \(error)")
                return
            }
            #expect(catalog.themes.count == 2)
        }

        // 删除自定义主题后只剩内置主题。
        try catalog.removeTheme(named: "雾蓝测试")
        #expect(catalog.themes.count == 1)

        // 损坏的 themes.json 回退为空自定义列表并记录错误，不自动覆盖。
        let brokenURL = directory.appendingPathComponent("broken-themes.json")
        let brokenData = Data("{".utf8)
        try brokenData.write(to: brokenURL)
        let brokenCatalog = ThemeCatalog(fileURL: brokenURL)
        #expect(brokenCatalog.themes == [.aurora])
        #expect(brokenCatalog.lastError != nil)
        #expect(try Data(contentsOf: brokenURL) == brokenData)
    }

    // MARK: - 字体解析

    @Test("字体解析：默认链、手输回退、字重与中文回退 cascade")
    @MainActor
    func fontResolverBehavior() throws {
        let defaultResolved = TerminalFontResolver.resolve(.default)
        #expect(defaultResolved.requestedFamily == "")
        #expect(!defaultResolved.usedFallback)
        #expect(defaultResolved.font.pointSize == 14)
        #expect(!defaultResolved.resolvedFamily.isEmpty)
        #expect(!defaultResolved.postScriptName.isEmpty)
        #expect(defaultResolved.resolvedChineseFallbackFamily == "PingFang SC"
            || !TerminalFontResolver.chineseFallbackFamilies.contains("PingFang SC"))
        #expect(!TerminalFontResolver.monospacedFamilies.isEmpty)
        #expect(!TerminalFontResolver.chineseFallbackFamilies.isEmpty)

        let manager = NSFontManager.shared
        if manager.availableFontFamilies.contains("Menlo") {
            #expect(TerminalFontResolver.monospacedFamilies.contains("Menlo"))
        }
        if manager.availableFontFamilies.contains("JetBrainsMono Nerd Font") {
            #expect(TerminalFontResolver.monospacedFamilies.first == "JetBrainsMono Nerd Font")
            #expect(defaultResolved.resolvedFamily == "JetBrainsMono Nerd Font")
        }

        // 手动输入不存在的字体族：回退到默认链并标记 usedFallback，字号与字重仍生效。
        var missing = AppearanceSettings()
        missing.terminalFontFamily = "Dockmoor Missing Font 12345"
        missing.terminalFontSize = 18
        missing.terminalFontWeight = .bold
        let fallbackResolved = TerminalFontResolver.resolve(missing)
        #expect(fallbackResolved.usedFallback)
        #expect(fallbackResolved.requestedFamily == "Dockmoor Missing Font 12345")
        #expect(fallbackResolved.font.pointSize == 18)
        #expect(fallbackResolved.resolvedFamily != "Dockmoor Missing Font 12345")
        if manager.availableFontFamilies.contains("JetBrainsMono Nerd Font") {
            #expect(fallbackResolved.resolvedFamily == "JetBrainsMono Nerd Font")
            #expect(fallbackResolved.postScriptName.contains("Bold"))
        }

        // 指定已安装等宽字体 Menlo，粗细生效。
        if manager.availableFontFamilies.contains("Menlo") {
            var menlo = AppearanceSettings()
            menlo.terminalFontFamily = "Menlo"
            menlo.terminalFontWeight = .bold
            let resolved = TerminalFontResolver.resolve(menlo)
            #expect(!resolved.usedFallback)
            #expect(resolved.resolvedFamily == "Menlo")
            #expect(resolved.font.fontName.contains("Bold"))
        }

        // 中文回退：指定 Songti SC 时，CoreText 对中文字符实际使用宋体 run。
        if manager.availableFontFamilies.contains("Songti SC") {
            var songti = AppearanceSettings()
            songti.terminalChineseFallbackFont = "Songti SC"
            let resolved = TerminalFontResolver.resolve(songti)
            #expect(resolved.resolvedChineseFallbackFamily == "Songti SC")
            let attributed = NSAttributedString(
                string: "A中文B",
                attributes: [.font: resolved.font]
            )
            let line = CTLineCreateWithAttributedString(attributed)
            let runs = (CTLineGetGlyphRuns(line) as? [CTRun]) ?? []
            let runFontNames: [String] = runs.compactMap { run in
                let attributes = CTRunGetAttributes(run) as NSDictionary
                return (attributes[kCTFontAttributeName] as? NSFont)?.fontName
            }
            #expect(runFontNames.contains(where: { $0.localizedCaseInsensitiveContains("Songti") }))
            #expect(runFontNames.contains(where: { !$0.localizedCaseInsensitiveContains("Songti") }))
        }
    }

    // MARK: - 滚动缓冲估算

    @Test("滚动缓冲内存估算与 1.5 GB 预算")
    func scrollbackEstimator() {
        #expect(ScrollbackMemoryEstimator.bytesPerSession(lines: 10_000) == 16_000_000)
        #expect(ScrollbackMemoryEstimator.totalBytes(lines: 10_000, sessions: 20) == 320_000_000)
        #expect(ScrollbackMemoryEstimator.formattedMiB(bytes: 16_000_000) == "15.3 MB")
        #expect(ScrollbackMemoryEstimator.formattedMiB(bytes: 320_000_000) == "305.2 MB")
        #expect(!ScrollbackMemoryEstimator.exceedsBudget(lines: 10_000))
        #expect(ScrollbackMemoryEstimator.exceedsBudget(lines: 100_000))
        #expect(ScrollbackMemoryEstimator.bytesPerSession(lines: -5) == 0)
    }
}