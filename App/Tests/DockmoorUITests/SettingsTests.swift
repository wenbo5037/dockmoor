import Foundation
import Testing
@testable import DockmoorUI

@Suite("设置模型与本地 JSON 持久化")
struct SettingsTests {
    private func makeTempDirectory() throws -> URL {
        let directory = FileManager.default.temporaryDirectory
            .appendingPathComponent("dockmoor-settings-\(UUID().uuidString)", isDirectory: true)
        try FileManager.default.createDirectory(at: directory, withIntermediateDirectories: true)
        return directory
    }

    private func cleanup(_ url: URL) {
        try? FileManager.default.removeItem(at: url)
    }

    private func permissions(of url: URL) throws -> Int {
        let attributes = try FileManager.default.attributesOfItem(atPath: url.path)
        return (attributes[.posixPermissions] as? NSNumber)?.intValue ?? -1
    }

    @Test("默认值符合需求基线")
    func defaultsMatchBaseline() {
        let settings = DockmoorSettings.default
        #expect(settings.schemaVersion == 1)
        #expect(settings.appearance.themeName == "Dockmoor Aurora")
        #expect(settings.appearance.terminalFontFamily == "")
        #expect(settings.appearance.terminalFontSize == 14)
        #expect(settings.appearance.terminalLineHeight == 1.3)
        #expect(settings.appearance.terminalLetterSpacing == 0.2)
        #expect(settings.appearance.terminalFontWeight == .regular)
        #expect(settings.appearance.terminalChineseFallbackFont == "PingFang SC")
        #expect(settings.appearance.terminalCursorStyle == .block)
        #expect(!settings.appearance.terminalCursorBlinks)
        #expect(settings.appearance.terminalPadding == 12)
        #expect(settings.appearance.backgroundOpacity == 1.0)
        #expect(settings.appearance.sidebarWidth == 260)
        #expect(settings.appearance.rightPanelWidth == 340)
        #expect(SettingsLimits.rightPanelWidth == 300...520)
        #expect(settings.appearance.tabBarDensity == .standard)
        #expect(settings.terminal.scrollbackLines == 10_000)
        #expect(settings.terminal.bellEnabled)
        #expect(settings.terminal.copyClearsSelection)
        #expect(settings.terminal.confirmMultiLinePaste)
        #expect(SettingsCategory.allCases.map(\.title) == ["外观", "终端", "固定项", "连接", "通用", "安全"])
    }

    @Test("编码再解码保持一致")
    func codableRoundTrip() throws {
        let original = DockmoorSettings(
            appearance: AppearanceSettings(
                themeName: "Dockmoor Aurora",
                terminalFontFamily: "JetBrainsMono Nerd Font",
                terminalFontSize: 18,
                terminalLineHeight: 1.6,
                terminalLetterSpacing: 0.4,
                terminalFontWeight: .semibold,
                terminalChineseFallbackFont: "PingFang SC",
                terminalCursorStyle: .bar,
                terminalCursorBlinks: true,
                terminalPadding: 16,
                backgroundOpacity: 0.75,
                sidebarWidth: 300,
                rightPanelWidth: 420,
                tabBarDensity: .compact
            ),
            terminal: TerminalSettings(
                scrollbackLines: 50_000,
                bellEnabled: false,
                copyClearsSelection: false,
                confirmMultiLinePaste: false
            )
        )
        let data = try JSONEncoder().encode(original)
        let decoded = try JSONDecoder().decode(DockmoorSettings.self, from: data)
        #expect(decoded == original)
    }

    @Test("缺失字段与未知枚举回退默认值")
    func tolerantDecoding() throws {
        let json = """
        {
          "appearance": {
            "terminalFontSize": 16,
            "terminalCursorStyle": "beam",
            "tabBarDensity": "ultra"
          },
          "terminal": { "scrollbackLines": 20000 }
        }
        """
        let decoded = try JSONDecoder().decode(DockmoorSettings.self, from: Data(json.utf8))
        #expect(decoded.schemaVersion == 1)
        #expect(decoded.appearance.terminalFontSize == 16)
        #expect(decoded.appearance.themeName == "Dockmoor Aurora")
        #expect(decoded.appearance.terminalCursorStyle == .block)
        #expect(decoded.appearance.tabBarDensity == .standard)
        #expect(decoded.appearance.terminalPadding == 12)
        #expect(decoded.appearance.rightPanelWidth == 340)
        #expect(decoded.terminal.scrollbackLines == 20_000)
        #expect(decoded.terminal.bellEnabled)
        #expect(decoded.terminal.copyClearsSelection)
        #expect(decoded.terminal.confirmMultiLinePaste)
    }

    @Test("越界值与非有限浮点会被夹取或回退")
    func normalizationClampsValues() {
        var appearance = AppearanceSettings()
        appearance.terminalFontSize = 99
        appearance.terminalLineHeight = 0.1
        appearance.terminalLetterSpacing = 5
        appearance.terminalPadding = 100
        appearance.backgroundOpacity = 0
        appearance.sidebarWidth = 9999
        appearance.rightPanelWidth = 9999
        appearance.themeName = "   "
        appearance.terminalChineseFallbackFont = "  "
        let high = appearance.normalized()
        #expect(high.terminalFontSize == 24)
        #expect(high.terminalLineHeight == 1.0)
        #expect(high.terminalLetterSpacing == 1.0)
        #expect(high.terminalPadding == 24)
        #expect(high.backgroundOpacity == 0.2)
        #expect(high.sidebarWidth == 340)
        #expect(high.rightPanelWidth == 520)
        #expect(high.themeName == "Dockmoor Aurora")
        #expect(high.terminalChineseFallbackFont == "PingFang SC")

        var low = AppearanceSettings()
        low.terminalFontSize = 1
        low.terminalLineHeight = 9
        low.terminalLetterSpacing = -9
        low.terminalPadding = 0
        low.backgroundOpacity = 9
        low.sidebarWidth = 50
        low.rightPanelWidth = 50
        let lowNormalized = low.normalized()
        #expect(lowNormalized.terminalFontSize == 10)
        #expect(lowNormalized.terminalLineHeight == 2.2)
        #expect(lowNormalized.terminalLetterSpacing == -0.5)
        #expect(lowNormalized.terminalPadding == 4)
        #expect(lowNormalized.backgroundOpacity == 1.0)
        #expect(lowNormalized.sidebarWidth == 220)
        #expect(lowNormalized.rightPanelWidth == 300)

        var nonFinite = AppearanceSettings()
        nonFinite.terminalFontSize = .nan
        nonFinite.backgroundOpacity = .infinity
        nonFinite.rightPanelWidth = .nan
        let fallback = nonFinite.normalized()
        #expect(fallback.terminalFontSize == 14)
        #expect(fallback.backgroundOpacity == 1.0)
        #expect(fallback.rightPanelWidth == 340)

        #expect(TerminalSettings(scrollbackLines: 1).normalized().scrollbackLines == 100)
        #expect(TerminalSettings(scrollbackLines: 999_999).normalized().scrollbackLines == 100_000)
    }

    @Test("首次启动写入默认设置并设置 0700/0600 权限")
    @MainActor
    func firstLaunchCreatesFileWithDefaults() throws {
        let root = try makeTempDirectory()
        defer { cleanup(root) }
        let dataDirectory = root.appendingPathComponent("data", isDirectory: true)
        let fileURL = dataDirectory.appendingPathComponent("settings.json")

        let store = SettingsStore(fileURL: fileURL)
        #expect(store.lastError == nil)
        #expect(FileManager.default.fileExists(atPath: fileURL.path))

        let data = try Data(contentsOf: fileURL)
        let onDisk = try JSONDecoder().decode(DockmoorSettings.self, from: data)
        #expect(onDisk == DockmoorSettings.default)

        let fileMode = try permissions(of: fileURL)
        let directoryMode = try permissions(of: dataDirectory)
        #expect(fileMode == 0o600)
        #expect(directoryMode == 0o700)
    }

    @Test("修改外观与终端后立即落盘并可重新加载")
    @MainActor
    func updatesPersistAcrossStores() throws {
        let root = try makeTempDirectory()
        defer { cleanup(root) }
        let fileURL = root.appendingPathComponent("settings.json")

        let store = SettingsStore(fileURL: fileURL)
        store.updateAppearance { appearance in
            appearance.themeName = "Dockmoor Aurora"
            appearance.terminalFontFamily = "JetBrains Mono"
            appearance.terminalFontSize = 20
            appearance.terminalLineHeight = 1.5
            appearance.terminalLetterSpacing = 0.6
            appearance.terminalFontWeight = .bold
            appearance.terminalChineseFallbackFont = "Songti SC"
            appearance.terminalCursorStyle = .underline
            appearance.terminalCursorBlinks = true
            appearance.terminalPadding = 20
            appearance.backgroundOpacity = 0.8
            appearance.sidebarWidth = 320
            appearance.rightPanelWidth = 420
            appearance.tabBarDensity = .relaxed
        }
        store.updateTerminal { terminal in
            terminal.scrollbackLines = 80_000
            terminal.bellEnabled = false
            terminal.copyClearsSelection = false
            terminal.confirmMultiLinePaste = false
        }
        #expect(store.lastError == nil)
        let fileMode = try permissions(of: fileURL)
        #expect(fileMode == 0o600)

        let reloaded = SettingsStore(fileURL: fileURL)
        #expect(reloaded.lastError == nil)
        #expect(reloaded.settings == store.settings)
        #expect(reloaded.settings.appearance.terminalFontSize == 20)
        #expect(reloaded.settings.appearance.sidebarWidth == 320)
        #expect(reloaded.settings.appearance.rightPanelWidth == 420)
        #expect(reloaded.settings.appearance.terminalChineseFallbackFont == "Songti SC")
        #expect(reloaded.settings.appearance.terminalLetterSpacing == 0.6)
        #expect(reloaded.settings.appearance.terminalLineHeight == 1.5)
        #expect(reloaded.settings.appearance.terminalCursorStyle == .underline)
        #expect(reloaded.settings.terminal.scrollbackLines == 80_000)
        #expect(!reloaded.settings.terminal.bellEnabled)
        #expect(!reloaded.settings.terminal.confirmMultiLinePaste)
    }

    @Test("保存前夹取越界输入且不留下临时文件")
    @MainActor
    func savesClampedValues() throws {
        let root = try makeTempDirectory()
        defer { cleanup(root) }
        let fileURL = root.appendingPathComponent("settings.json")

        let store = SettingsStore(fileURL: fileURL)
        store.updateAppearance {
            $0.terminalFontSize = 999
            $0.sidebarWidth = 50
            $0.rightPanelWidth = 50
            $0.backgroundOpacity = -1
        }
        store.updateTerminal { $0.scrollbackLines = 1_000_000 }

        #expect(store.settings.appearance.terminalFontSize == 24)
        #expect(store.settings.appearance.sidebarWidth == 220)
        #expect(store.settings.appearance.rightPanelWidth == 300)
        #expect(store.settings.appearance.backgroundOpacity == 0.2)
        #expect(store.settings.terminal.scrollbackLines == 100_000)

        let data = try Data(contentsOf: fileURL)
        let onDisk = try JSONDecoder().decode(DockmoorSettings.self, from: data)
        #expect(onDisk.appearance.terminalFontSize == 24)
        #expect(onDisk.appearance.sidebarWidth == 220)
        #expect(onDisk.appearance.rightPanelWidth == 300)
        #expect(onDisk.terminal.scrollbackLines == 100_000)

        let names = try FileManager.default.contentsOfDirectory(atPath: root.path)
        #expect(names == ["settings.json"])
    }

    @Test("损坏 JSON 回退默认值且不覆盖原文件")
    @MainActor
    func corruptFileFallsBackWithoutOverwriting() throws {
        let root = try makeTempDirectory()
        defer { cleanup(root) }
        let fileURL = root.appendingPathComponent("settings.json")
        let corrupt = Data("{ not valid json".utf8)
        try corrupt.write(to: fileURL)

        let store = SettingsStore(fileURL: fileURL)
        #expect(store.settings == DockmoorSettings.default)
        #expect(store.lastError != nil)
        let untouched = try Data(contentsOf: fileURL)
        #expect(untouched == corrupt)

        store.updateAppearance { $0.terminalFontSize = 16 }
        #expect(store.lastError == nil)
        let saved = try Data(contentsOf: fileURL)
        let onDisk = try JSONDecoder().decode(DockmoorSettings.self, from: saved)
        #expect(onDisk.appearance.terminalFontSize == 16)
        let fileMode = try permissions(of: fileURL)
        #expect(fileMode == 0o600)
    }

    @Test("加载磁盘上的越界值会被规范化")
    @MainActor
    func loadNormalizesOutOfRangeValues() throws {
        let root = try makeTempDirectory()
        defer { cleanup(root) }
        let fileURL = root.appendingPathComponent("settings.json")
        let json = """
        {
          "schemaVersion": 1,
          "appearance": {
            "terminalFontSize": 100,
            "terminalLineHeight": 0.2,
            "terminalLetterSpacing": -9,
            "terminalPadding": 0,
            "backgroundOpacity": 5,
            "sidebarWidth": 1000,
            "rightPanelWidth": 1000
          },
          "terminal": { "scrollbackLines": 9999999 }
        }
        """
        try Data(json.utf8).write(to: fileURL)

        let store = SettingsStore(fileURL: fileURL)
        #expect(store.lastError == nil)
        #expect(store.settings.appearance.terminalFontSize == 24)
        #expect(store.settings.appearance.terminalLineHeight == 1.0)
        #expect(store.settings.appearance.terminalLetterSpacing == -0.5)
        #expect(store.settings.appearance.terminalPadding == 4)
        #expect(store.settings.appearance.backgroundOpacity == 1.0)
        #expect(store.settings.appearance.sidebarWidth == 340)
        #expect(store.settings.appearance.rightPanelWidth == 520)
        #expect(store.settings.terminal.scrollbackLines == 100_000)
        #expect(store.settings.terminal.bellEnabled)
        #expect(store.settings.appearance.themeName == "Dockmoor Aurora")
    }
    @Test("恢复默认设置会重写 settings.json 并立即持久化")
    @MainActor
    func resetRestoresDefaultsAndPersists() throws {
        let root = try makeTempDirectory()
        defer { cleanup(root) }
        let dataDirectory = root.appendingPathComponent("data", isDirectory: true)
        let fileURL = dataDirectory.appendingPathComponent("settings.json")

        let store = SettingsStore(fileURL: fileURL)
        store.updateAppearance { appearance in
            appearance.themeName = "临时主题"
            appearance.terminalFontFamily = "Menlo"
            appearance.terminalFontSize = 22
            appearance.terminalFontWeight = .bold
            appearance.terminalChineseFallbackFont = "Songti SC"
            appearance.terminalCursorStyle = .bar
            appearance.terminalCursorBlinks = true
            appearance.terminalPadding = 20
            appearance.backgroundOpacity = 0.5
            appearance.sidebarWidth = 320
            appearance.rightPanelWidth = 420
            appearance.tabBarDensity = .relaxed
        }
        store.updateTerminal { terminal in
            terminal.scrollbackLines = 50_000
            terminal.bellEnabled = false
            terminal.copyClearsSelection = false
            terminal.confirmMultiLinePaste = false
        }
        #expect(store.settings != DockmoorSettings.default)

        store.resetToDefaults()
        #expect(store.lastError == nil)
        #expect(store.settings == DockmoorSettings.default)

        let data = try Data(contentsOf: fileURL)
        #expect(try JSONDecoder().decode(DockmoorSettings.self, from: data) == DockmoorSettings.default)
        #expect(try permissions(of: fileURL) == 0o600)
        #expect(try permissions(of: dataDirectory) == 0o700)

        let reloaded = SettingsStore(fileURL: fileURL)
        #expect(reloaded.lastError == nil)
        #expect(reloaded.settings == DockmoorSettings.default)
        let names = try FileManager.default.contentsOfDirectory(atPath: dataDirectory.path)
        #expect(names == ["settings.json"])
    }

    @Test("损坏文件上执行恢复默认设置会覆盖并清除错误")
    @MainActor
    func resetOverwritesCorruptFileAndClearsError() throws {
        let root = try makeTempDirectory()
        defer { cleanup(root) }
        let fileURL = root.appendingPathComponent("settings.json")
        try Data("{ broken".utf8).write(to: fileURL)

        let store = SettingsStore(fileURL: fileURL)
        #expect(store.lastError != nil)
        store.resetToDefaults()
        #expect(store.lastError == nil)
        #expect(store.settings == DockmoorSettings.default)

        let data = try Data(contentsOf: fileURL)
        #expect(try JSONDecoder().decode(DockmoorSettings.self, from: data) == DockmoorSettings.default)
        #expect(try permissions(of: fileURL) == 0o600)
    }

    @Test("连续修改不同字段都会完整持久化到磁盘")
    @MainActor
    func sequentialUpdatesStayConsistentOnDisk() throws {
        let root = try makeTempDirectory()
        defer { cleanup(root) }
        let fileURL = root.appendingPathComponent("settings.json")
        let store = SettingsStore(fileURL: fileURL)

        store.updateAppearance { $0.terminalFontSize = 17 }
        store.updateTerminal { $0.bellEnabled = false }
        store.updateAppearance { $0.sidebarWidth = 288 }
        store.updateTerminal { $0.scrollbackLines = 25_000 }
        store.updateAppearance { $0.tabBarDensity = .compact }

        let reloaded = SettingsStore(fileURL: fileURL)
        #expect(reloaded.lastError == nil)
        #expect(reloaded.settings.appearance.terminalFontSize == 17)
        #expect(reloaded.settings.appearance.sidebarWidth == 288)
        #expect(reloaded.settings.appearance.tabBarDensity == .compact)
        #expect(!reloaded.settings.terminal.bellEnabled)
        #expect(reloaded.settings.terminal.scrollbackLines == 25_000)
        #expect(reloaded.settings.terminal.copyClearsSelection)
        #expect(reloaded.settings.terminal.confirmMultiLinePaste)
    }
}