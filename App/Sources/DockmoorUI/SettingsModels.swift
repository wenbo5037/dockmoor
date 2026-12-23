import Foundation

/// 设置页分类（顺序即设置窗口左栏顺序）。
///
/// 阶段 B3–B5 已落地「外观」「终端」两组可调设置模型与「固定项」只读页；
/// 「连接」「通用」「安全」分类在后续步骤补齐。
public enum SettingsCategory: String, CaseIterable, Codable, Sendable {
    case appearance
    case terminal
    case fixed
    case connection
    case general
    case security

    public var title: String {
        switch self {
        case .appearance: return "外观"
        case .terminal: return "终端"
        case .fixed: return "固定项"
        case .connection: return "连接"
        case .general: return "通用"
        case .security: return "安全"
        }
    }
}

/// 可调项的取值范围与默认值（与需求里的固定基线一致）。
public enum SettingsLimits {
    public static let fontSize: ClosedRange<Double> = 10...24
    public static let lineHeight: ClosedRange<Double> = 1.0...2.2
    public static let letterSpacing: ClosedRange<Double> = -0.5...1.0
    public static let terminalPadding: ClosedRange<Double> = 4...24
    /// 背景透明度（1 = 不透明）。
    public static let backgroundOpacity: ClosedRange<Double> = 0.2...1.0
    public static let sidebarWidth: ClosedRange<Double> = Double(LayoutMetrics.sidebarMinWidth)...Double(LayoutMetrics.sidebarMaxWidth)
    public static let rightPanelWidth: ClosedRange<Double> = Double(LayoutMetrics.rightPanelMinWidth)...Double(LayoutMetrics.rightPanelMaxWidth)

    public static let scrollbackLines: ClosedRange<Int> = 100...100_000
    public static let scrollbackDefault = 10_000
}

/// 全局滚动缓冲内存估算（供设置页提示与测试使用）。
///
/// SwiftTerm 的滚动缓冲存储在 UI 进程内；这里用保守的静态假设估算：
/// 每行按 100 列 × 16 字节/单元计算（不含历史行的额外对象开销），
/// 全局预算默认 1.5 GB（见需求“性能与内存验收”）。
public enum ScrollbackMemoryEstimator {
    /// 估算假设的列数。
    public static let assumedColumns = 100
    /// 估算假设的单元格字节数（字符 + 属性 + 指针的保守估计）。
    public static let bytesPerCell = 16
    /// 全局滚动缓冲内存预算：1.5 GiB。
    public static let globalBudgetBytes = Int(1.5 * 1024.0 * 1024.0 * 1024.0)
    /// 设置页用于估算全局预算的参考会话数（需求目标 10–20 个会话）。
    public static let referenceSessionCount = 20

    /// 单个会话的滚动缓冲估算字节数。
    public static func bytesPerSession(lines: Int) -> Int {
        max(0, lines) * assumedColumns * bytesPerCell
    }

    /// 指定会话数的全局滚动缓冲估算字节数。
    public static func totalBytes(lines: Int, sessions: Int) -> Int {
        bytesPerSession(lines: lines) * max(0, sessions)
    }

    /// 指定会话数下是否超过全局预算。
    public static func exceedsBudget(lines: Int, sessions: Int = referenceSessionCount) -> Bool {
        totalBytes(lines: lines, sessions: sessions) > globalBudgetBytes
    }

    /// 以 MiB 为单位的可读字符串（例如 “15.3 MB”）。
    public static func formattedMiB(bytes: Int) -> String {
        let mib = Double(max(0, bytes)) / (1024.0 * 1024.0)
        if mib >= 1024.0 {
            return String(format: "%.2f GB", mib / 1024.0)
        }
        return String(format: "%.1f MB", mib)
    }
}

/// 终端光标样式。
public enum TerminalCursorStyle: String, Codable, CaseIterable, Sendable {
    case block
    case bar
    case underline

    public var title: String {
        switch self {
        case .block: return "块状"
        case .bar: return "竖线"
        case .underline: return "下划线"
        }
    }
}

/// 终端字体粗细。
public enum TerminalFontWeight: String, Codable, CaseIterable, Sendable {
    case regular
    case medium
    case semibold
    case bold

    public var title: String {
        switch self {
        case .regular: return "常规"
        case .medium: return "中等"
        case .semibold: return "半粗"
        case .bold: return "粗体"
        }
    }
}

/// 标签栏密度（仍需遵守最小间距基线）。
public enum TabBarDensity: String, Codable, CaseIterable, Sendable {
    case compact
    case standard
    case relaxed

    public var title: String {
        switch self {
        case .compact: return "紧凑"
        case .standard: return "标准"
        case .relaxed: return "宽松"
        }
    }
}

/// 外观设置（可调项）。
public struct AppearanceSettings: Codable, Equatable, Sendable {
    /// 主题名称；当前只有 `Dockmoor Aurora`，核心色板固定不可逐色修改。
    public var themeName: String
    /// 终端字体族；空字符串表示按默认回退链自动选择已安装字体。
    public var terminalFontFamily: String
    /// 终端字号，范围 10–24，默认 14。
    public var terminalFontSize: Double
    /// 终端行高倍率，范围 1.0–2.2，默认 1.3。
    public var terminalLineHeight: Double
    /// 终端字距，范围 -0.5–1.0，默认 0.2。
    public var terminalLetterSpacing: Double
    /// 终端字体粗细，默认常规。
    public var terminalFontWeight: TerminalFontWeight
    /// 终端中文字体回退，默认 PingFang SC。
    public var terminalChineseFallbackFont: String
    /// 光标样式，默认块状。
    public var terminalCursorStyle: TerminalCursorStyle
    /// 光标是否闪烁，默认不闪烁。
    public var terminalCursorBlinks: Bool
    /// 终端容器内边距，范围 4–24，默认 12。
    public var terminalPadding: Double
    /// 背景透明度，范围 0.2–1.0，默认 1.0（不透明）。
    public var backgroundOpacity: Double
    /// 侧边栏宽度，范围 220–340，默认 260。
    public var sidebarWidth: Double
    /// 右侧面板宽度，范围 300–520，默认 340。
    public var rightPanelWidth: Double
    /// 标签栏密度，默认标准。
    public var tabBarDensity: TabBarDensity

    /// 终端字体默认回退链（按顺序选择第一个系统已安装的字体，最后回退系统等宽）。
    public static let defaultTerminalFontFallbackChain: [String] = [
        "JetBrainsMono Nerd Font",
        "JetBrainsMono Nerd Font Mono",
        "JetBrains Mono NL",
        "JetBrains Mono",
    ]

    public init(
        themeName: String = Theme.aurora.name,
        terminalFontFamily: String = "",
        terminalFontSize: Double = 14,
        terminalLineHeight: Double = 1.3,
        terminalLetterSpacing: Double = 0.2,
        terminalFontWeight: TerminalFontWeight = .regular,
        terminalChineseFallbackFont: String = "PingFang SC",
        terminalCursorStyle: TerminalCursorStyle = .block,
        terminalCursorBlinks: Bool = false,
        terminalPadding: Double = 12,
        backgroundOpacity: Double = 1.0,
        sidebarWidth: Double = Double(LayoutMetrics.sidebarDefaultWidth),
        rightPanelWidth: Double = Double(LayoutMetrics.rightPanelDefaultWidth),
        tabBarDensity: TabBarDensity = .standard
    ) {
        self.themeName = themeName
        self.terminalFontFamily = terminalFontFamily
        self.terminalFontSize = terminalFontSize
        self.terminalLineHeight = terminalLineHeight
        self.terminalLetterSpacing = terminalLetterSpacing
        self.terminalFontWeight = terminalFontWeight
        self.terminalChineseFallbackFont = terminalChineseFallbackFont
        self.terminalCursorStyle = terminalCursorStyle
        self.terminalCursorBlinks = terminalCursorBlinks
        self.terminalPadding = terminalPadding
        self.backgroundOpacity = backgroundOpacity
        self.sidebarWidth = sidebarWidth
        self.rightPanelWidth = rightPanelWidth
        self.tabBarDensity = tabBarDensity
    }

    public static let `default` = AppearanceSettings()

    private enum CodingKeys: String, CodingKey {
        case themeName
        case terminalFontFamily
        case terminalFontSize
        case terminalLineHeight
        case terminalLetterSpacing
        case terminalFontWeight
        case terminalChineseFallbackFont
        case terminalCursorStyle
        case terminalCursorBlinks
        case terminalPadding
        case backgroundOpacity
        case sidebarWidth
        case rightPanelWidth
        case tabBarDensity
    }

    /// 宽容解码：缺失字段使用默认值，未知枚举值回退默认值，避免手工编辑或升级 schema 时整份设置失效。
    public init(from decoder: Decoder) throws {
        let container = try decoder.container(keyedBy: CodingKeys.self)
        let defaults = AppearanceSettings()
        self.init(
            themeName: try container.decodeIfPresent(String.self, forKey: .themeName) ?? defaults.themeName,
            terminalFontFamily: try container.decodeIfPresent(String.self, forKey: .terminalFontFamily) ?? defaults.terminalFontFamily,
            terminalFontSize: try container.decodeIfPresent(Double.self, forKey: .terminalFontSize) ?? defaults.terminalFontSize,
            terminalLineHeight: try container.decodeIfPresent(Double.self, forKey: .terminalLineHeight) ?? defaults.terminalLineHeight,
            terminalLetterSpacing: try container.decodeIfPresent(Double.self, forKey: .terminalLetterSpacing) ?? defaults.terminalLetterSpacing,
            terminalFontWeight: try container.decodeIfPresent(String.self, forKey: .terminalFontWeight)
                .flatMap(TerminalFontWeight.init(rawValue:)) ?? defaults.terminalFontWeight,
            terminalChineseFallbackFont: try container.decodeIfPresent(String.self, forKey: .terminalChineseFallbackFont)
                ?? defaults.terminalChineseFallbackFont,
            terminalCursorStyle: try container.decodeIfPresent(String.self, forKey: .terminalCursorStyle)
                .flatMap(TerminalCursorStyle.init(rawValue:)) ?? defaults.terminalCursorStyle,
            terminalCursorBlinks: try container.decodeIfPresent(Bool.self, forKey: .terminalCursorBlinks)
                ?? defaults.terminalCursorBlinks,
            terminalPadding: try container.decodeIfPresent(Double.self, forKey: .terminalPadding) ?? defaults.terminalPadding,
            backgroundOpacity: try container.decodeIfPresent(Double.self, forKey: .backgroundOpacity) ?? defaults.backgroundOpacity,
            sidebarWidth: try container.decodeIfPresent(Double.self, forKey: .sidebarWidth) ?? defaults.sidebarWidth,
            rightPanelWidth: try container.decodeIfPresent(Double.self, forKey: .rightPanelWidth) ?? defaults.rightPanelWidth,
            tabBarDensity: try container.decodeIfPresent(String.self, forKey: .tabBarDensity)
                .flatMap(TabBarDensity.init(rawValue:)) ?? defaults.tabBarDensity
        )
    }

    /// 返回夹取过范围的值（落盘与加载后都会调用）。
    public func normalized() -> AppearanceSettings {
        var result = self
        let defaults = AppearanceSettings()
        if result.themeName.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty {
            result.themeName = defaults.themeName
        }
        result.terminalFontFamily = result.terminalFontFamily.trimmingCharacters(in: .whitespacesAndNewlines)
        if result.terminalChineseFallbackFont.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty {
            result.terminalChineseFallbackFont = defaults.terminalChineseFallbackFont
        }
        result.terminalFontSize = clampDouble(
            result.terminalFontSize,
            to: SettingsLimits.fontSize,
            fallback: defaults.terminalFontSize
        )
        result.terminalLineHeight = clampDouble(
            result.terminalLineHeight,
            to: SettingsLimits.lineHeight,
            fallback: defaults.terminalLineHeight
        )
        result.terminalLetterSpacing = clampDouble(
            result.terminalLetterSpacing,
            to: SettingsLimits.letterSpacing,
            fallback: defaults.terminalLetterSpacing
        )
        result.terminalPadding = clampDouble(
            result.terminalPadding,
            to: SettingsLimits.terminalPadding,
            fallback: defaults.terminalPadding
        )
        result.backgroundOpacity = clampDouble(
            result.backgroundOpacity,
            to: SettingsLimits.backgroundOpacity,
            fallback: defaults.backgroundOpacity
        )
        result.sidebarWidth = clampDouble(
            result.sidebarWidth,
            to: SettingsLimits.sidebarWidth,
            fallback: defaults.sidebarWidth
        )
        result.rightPanelWidth = clampDouble(
            result.rightPanelWidth,
            to: SettingsLimits.rightPanelWidth,
            fallback: defaults.rightPanelWidth
        )
        return result
    }
}

/// 终端行为设置（可调项）。
public struct TerminalSettings: Codable, Equatable, Sendable {
    /// 回滚行数，默认 10k，最大 100k。
    public var scrollbackLines: Int
    /// 终端响铃开关。
    public var bellEnabled: Bool
    /// 复制时自动清除选区。
    public var copyClearsSelection: Bool
    /// 粘贴多行内容前确认。
    public var confirmMultiLinePaste: Bool

    public init(
        scrollbackLines: Int = SettingsLimits.scrollbackDefault,
        bellEnabled: Bool = true,
        copyClearsSelection: Bool = true,
        confirmMultiLinePaste: Bool = true
    ) {
        self.scrollbackLines = scrollbackLines
        self.bellEnabled = bellEnabled
        self.copyClearsSelection = copyClearsSelection
        self.confirmMultiLinePaste = confirmMultiLinePaste
    }

    public static let `default` = TerminalSettings()

    private enum CodingKeys: String, CodingKey {
        case scrollbackLines
        case bellEnabled
        case copyClearsSelection
        case confirmMultiLinePaste
    }

    public init(from decoder: Decoder) throws {
        let container = try decoder.container(keyedBy: CodingKeys.self)
        let defaults = TerminalSettings()
        self.init(
            scrollbackLines: try container.decodeIfPresent(Int.self, forKey: .scrollbackLines) ?? defaults.scrollbackLines,
            bellEnabled: try container.decodeIfPresent(Bool.self, forKey: .bellEnabled) ?? defaults.bellEnabled,
            copyClearsSelection: try container.decodeIfPresent(Bool.self, forKey: .copyClearsSelection)
                ?? defaults.copyClearsSelection,
            confirmMultiLinePaste: try container.decodeIfPresent(Bool.self, forKey: .confirmMultiLinePaste)
                ?? defaults.confirmMultiLinePaste
        )
    }

    public func normalized() -> TerminalSettings {
        var result = self
        result.scrollbackLines = min(
            max(result.scrollbackLines, SettingsLimits.scrollbackLines.lowerBound),
            SettingsLimits.scrollbackLines.upperBound
        )
        return result
    }
}

/// 本地 `settings.json` 的根模型。
///
/// `schemaVersion` 用于后续追加字段/迁移；解码时缺失字段一律取默认值。
public struct DockmoorSettings: Codable, Equatable, Sendable {
    public static let currentSchemaVersion = 1

    public var schemaVersion: Int
    public var appearance: AppearanceSettings
    public var terminal: TerminalSettings

    public init(
        schemaVersion: Int = DockmoorSettings.currentSchemaVersion,
        appearance: AppearanceSettings = .default,
        terminal: TerminalSettings = .default
    ) {
        self.schemaVersion = schemaVersion
        self.appearance = appearance
        self.terminal = terminal
    }

    public static let `default` = DockmoorSettings()

    private enum CodingKeys: String, CodingKey {
        case schemaVersion
        case appearance
        case terminal
    }

    public init(from decoder: Decoder) throws {
        let container = try decoder.container(keyedBy: CodingKeys.self)
        let defaults = DockmoorSettings()
        self.init(
            schemaVersion: try container.decodeIfPresent(Int.self, forKey: .schemaVersion) ?? defaults.schemaVersion,
            appearance: try container.decodeIfPresent(AppearanceSettings.self, forKey: .appearance) ?? defaults.appearance,
            terminal: try container.decodeIfPresent(TerminalSettings.self, forKey: .terminal) ?? defaults.terminal
        )
    }

    public func normalized() -> DockmoorSettings {
        var result = self
        result.schemaVersion = DockmoorSettings.currentSchemaVersion
        result.appearance = result.appearance.normalized()
        result.terminal = result.terminal.normalized()
        return result
    }
}

private func clampDouble(_ value: Double, to range: ClosedRange<Double>, fallback: Double) -> Double {
    guard value.isFinite else { return fallback }
    return min(max(value, range.lowerBound), range.upperBound)
}