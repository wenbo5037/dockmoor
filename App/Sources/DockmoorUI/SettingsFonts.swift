import AppKit
import CoreText
import Foundation

/// 终端字体解析结果（供 SwiftTerm 渲染与设置页预览共用）。
public struct ResolvedTerminalFont {
    /// 带中文回退（CoreText cascade list）的最终字体。
    public let font: NSFont
    /// 用户请求的字体族（空字符串表示自动回退链）。
    public let requestedFamily: String
    /// 实际生效的字体族名。
    public let resolvedFamily: String
    /// 用户请求的字体族不存在，已回退到默认链中的某个字体。
    public let usedFallback: Bool
    /// 实际生效的中文字体回退族名。
    public let resolvedChineseFallbackFamily: String
    /// PostScript 名（调试 / 设置页提示用）。
    public let postScriptName: String

    public static func == (lhs: ResolvedTerminalFont, rhs: ResolvedTerminalFont) -> Bool {
        lhs.font.isEqual(rhs.font)
            && lhs.requestedFamily == rhs.requestedFamily
            && lhs.resolvedFamily == rhs.resolvedFamily
            && lhs.usedFallback == rhs.usedFallback
            && lhs.resolvedChineseFallbackFamily == rhs.resolvedChineseFallbackFamily
            && lhs.postScriptName == rhs.postScriptName
    }
}

/// 终端字体与中文字体回退解析。
///
/// - 终端字体：用户指定字体族 → JetBrainsMono Nerd Font → JetBrainsMono Nerd Font Mono
///   → JetBrains Mono NL → JetBrains Mono → 系统等宽字体；
/// - 中文字体回退：通过 CoreText `kCTFontCascadeListAttribute` 注入到最终 `NSFont`，
///   缺字时 CoreText 自动使用指定中文字体（默认 PingFang SC）；
/// - 只列出已安装的等宽 / Nerd Font 字体族，以及支持中文的字体族。
@MainActor
public enum TerminalFontResolver {
    /// 系统等宽字体在 UI 里的展示名。
    public static let systemMonospacedName = "系统等宽字体"

    /// 已安装的等宽 / Nerd Font 字体族（默认回退链优先，其余按名称排序）。
    public static let monospacedFamilies: [String] = {
        let installed = NSFontManager.shared.availableFontFamilies
        let installedSet = Set(installed)
        var result: [String] = []
        var seen = Set<String>()

        for family in AppearanceSettings.defaultTerminalFontFallbackChain where installedSet.contains(family) {
            if seen.insert(family.lowercased()).inserted {
                result.append(family)
            }
        }
        let rest = installed
            .filter { isMonospacedFamily($0) }
            .sorted { $0.localizedCaseInsensitiveCompare($1) == .orderedAscending }
        for family in rest where seen.insert(family.lowercased()).inserted {
            result.append(family)
        }
        return result
    }()

    /// 支持中文显示的已安装字体族（PingFang SC 在前，其余按名称排序）。
    public static let chineseFallbackFamilies: [String] = {
        let installed = NSFontManager.shared.availableFontFamilies
        let chinese = installed
            .filter { familySupportsChinese($0) }
            .sorted { $0.localizedCaseInsensitiveCompare($1) == .orderedAscending }
        var result: [String] = []
        if chinese.contains("PingFang SC") {
            result.append("PingFang SC")
        }
        for family in chinese where family != "PingFang SC" {
            result.append(family)
        }
        return result
    }()

    /// 解析设置中的外观配置为最终终端字体。
    public static func resolve(_ appearance: AppearanceSettings) -> ResolvedTerminalFont {
        let size = CGFloat(appearance.terminalFontSize)
        let weight = appearance.terminalFontWeight
        let requested = appearance.terminalFontFamily.trimmingCharacters(in: .whitespacesAndNewlines)

        var candidates: [String] = []
        if !requested.isEmpty {
            candidates.append(requested)
        }
        for family in AppearanceSettings.defaultTerminalFontFallbackChain
        where !candidates.contains(where: { $0.caseInsensitiveCompare(family) == .orderedSame }) {
            candidates.append(family)
        }

        var baseFont: NSFont?
        var resolvedFamily = ""
        var usedFallback = false
        for (index, family) in candidates.enumerated() {
            guard let font = NSFontManager.shared.font(
                withFamily: family,
                traits: [],
                weight: weightValue(for: weight),
                size: size
            ) else {
                continue
            }
            baseFont = font
            resolvedFamily = font.familyName ?? family
            usedFallback = !requested.isEmpty && index > 0
            break
        }
        if baseFont == nil {
            baseFont = NSFont.monospacedSystemFont(ofSize: size, weight: systemWeight(for: weight))
            resolvedFamily = baseFont?.familyName ?? systemMonospacedName
            usedFallback = !requested.isEmpty
        }
        let base = baseFont ?? NSFont.monospacedSystemFont(ofSize: size, weight: .regular)

        // 中文字体回退链：用户指定 → PingFang SC → Hiragino Sans GB → Songti SC。
        var chineseCandidates: [String] = []
        let requestedChinese = appearance.terminalChineseFallbackFont
            .trimmingCharacters(in: .whitespacesAndNewlines)
        if !requestedChinese.isEmpty {
            chineseCandidates.append(requestedChinese)
        }
        for fallback in ["PingFang SC", "Hiragino Sans GB", "Songti SC"]
        where !chineseCandidates.contains(where: { $0.caseInsensitiveCompare(fallback) == .orderedSame }) {
            chineseCandidates.append(fallback)
        }

        var finalFont = base
        var resolvedChinese = "系统默认"
        for family in chineseCandidates {
            guard let fallbackFont = NSFontManager.shared.font(
                withFamily: family,
                traits: [],
                weight: 5,
                size: size
            ) else {
                continue
            }
            resolvedChinese = fallbackFont.familyName ?? family
            let descriptor = base.fontDescriptor.addingAttributes([
                .cascadeList: [fallbackFont.fontDescriptor],
            ])
            let ctFont = CTFontCreateWithFontDescriptor(descriptor as CTFontDescriptor, size, nil)
            finalFont = ctFont as NSFont
            break
        }

        return ResolvedTerminalFont(
            font: finalFont,
            requestedFamily: requested,
            resolvedFamily: resolvedFamily,
            usedFallback: usedFallback,
            resolvedChineseFallbackFamily: resolvedChinese,
            postScriptName: finalFont.fontName
        )
    }

    /// 默认回退链中首个已安装的字体族（设置页提示用）。
    public static func defaultFamilyIfInstalled() -> String? {
        let installed = Set(NSFontManager.shared.availableFontFamilies)
        return AppearanceSettings.defaultTerminalFontFallbackChain.first { installed.contains($0) }
    }

    // MARK: - 私有辅助

    private static func weightValue(for weight: TerminalFontWeight) -> Int {
        switch weight {
        case .regular: return 5
        case .medium: return 6
        case .semibold: return 8
        case .bold: return 9
        }
    }

    private static func systemWeight(for weight: TerminalFontWeight) -> NSFont.Weight {
        switch weight {
        case .regular: return .regular
        case .medium: return .medium
        case .semibold: return .semibold
        case .bold: return .bold
        }
    }

    private static func isMonospacedFamily(_ family: String) -> Bool {
        let lower = family.lowercased()
        let hints = ["mono", "nerd font", "code", "console", "courier", "menlo", "fixed"]
        if hints.contains(where: { lower.contains($0) }) {
            return true
        }
        guard let font = NSFontManager.shared.font(withFamily: family, traits: [], weight: 5, size: 14) else {
            return false
        }
        if font.isFixedPitch {
            return true
        }
        let w = ("W" as NSString).size(withAttributes: [.font: font]).width
        let i = ("i" as NSString).size(withAttributes: [.font: font]).width
        return w > 0 && abs(w - i) < 0.01
    }

    private static func familySupportsChinese(_ family: String) -> Bool {
        guard let font = NSFontManager.shared.font(withFamily: family, traits: [], weight: 5, size: 14) else {
            return false
        }
        var characters: [UniChar] = [0x4E2D, 0x6587] // 中 文
        var glyphs = [CGGlyph](repeating: 0, count: characters.count)
        return CTFontGetGlyphsForCharacters(font as CTFont, &characters, &glyphs, characters.count)
            && glyphs.allSatisfy { $0 != 0 }
    }
}