import Foundation

/// 主题 JSON 文档校验错误（面向设置页展示中文原因）。
public enum ThemeDocumentError: Error, LocalizedError, Equatable, Sendable {
    case invalidJSON(String)
    case unsupportedSchemaVersion(Int)
    case invalidName(String)
    case reservedName(String)
    case missingColor(String)
    case missingANSIColor(String)
    case invalidColor(token: String, value: String)

    public var errorDescription: String? {
        switch self {
        case .invalidJSON(let reason):
            return "主题文件不是合法的 JSON：\(reason)"
        case .unsupportedSchemaVersion(let version):
            return "不支持的主题文档版本：\(version)（当前只支持版本 \(ThemeDocument.currentSchemaVersion)）"
        case .invalidName(let reason):
            return "主题名称无效：\(reason)"
        case .reservedName(let name):
            return "主题名称“\(name)”与内置主题冲突，请修改 name 后再导入"
        case .missingColor(let token):
            return "主题文件缺少颜色字段 colors.\(token)"
        case .missingANSIColor(let token):
            return "主题文件缺少 ANSI 颜色字段 ansi.\(token)"
        case .invalidColor(let token, let value):
            return "颜色字段 \(token) 的值“\(value)”无效，应为 #rrggbb 或 #rrggbbaa"
        }
    }
}

/// 可导入 / 导出的主题 JSON 文档（schemaVersion 1）。
///
/// 结构：
/// ```json
/// {
///   "schemaVersion": 1,
///   "name": "My Theme",
///   "colors": { "windowBackground": "#1a2232", ... },
///   "ansi": { "black": "#6b718c", ... }
/// }
/// ```
/// 41 个界面/终端色与 ANSI 16 色都必填；核心色板只通过完整 JSON 文档切换或导入，
/// UI 不提供逐色修改。导出时 alpha 不透明的颜色为 `#rrggbb`，带 alpha 的颜色为 `#rrggbbaa`。
public struct ThemeDocument: Codable, Equatable, Sendable {
    public static let currentSchemaVersion = 1

    public var schemaVersion: Int
    public var name: String
    public var colors: [String: String]
    public var ansi: [String: String]

    /// 41 个界面 / 终端颜色 token 名（与 `Theme` 属性一一对应）。
    public static let colorTokenNames: [String] = [
        "windowBackground",
        "titleBarBackground",
        "titleBarForeground",
        "sidebarBackground",
        "sidebarForeground",
        "sidebarBorder",
        "activityBarBackground",
        "activityBarForeground",
        "activityBarActiveBorder",
        "panelBackground",
        "panelBorder",
        "panelGroupBorder",
        "statusBarBackground",
        "statusBarForeground",
        "statusBarBorder",
        "lineHighlight",
        "overlayBackground",
        "textPrimary",
        "textSecondary",
        "textSecondaryAlt",
        "textDisabled",
        "focusBorder",
        "selectionBackground",
        "listSelectionBackground",
        "listSelectionForeground",
        "listHoverBackground",
        "buttonBackground",
        "buttonForeground",
        "buttonHoverBackground",
        "inputBackground",
        "inputBorder",
        "badgeBackground",
        "tabActiveBackground",
        "tabActiveForeground",
        "tabActiveTopBorder",
        "tabInactiveBackground",
        "tabInactiveForeground",
        "error",
        "warning",
        "terminalBackground",
        "terminalForeground",
    ]

    /// ANSI 16 色字段名（与 `ANSIPalette` 属性一一对应）。
    public static let ansiTokenNames: [String] = [
        "black",
        "red",
        "green",
        "yellow",
        "blue",
        "magenta",
        "cyan",
        "white",
        "brightBlack",
        "brightRed",
        "brightGreen",
        "brightYellow",
        "brightBlue",
        "brightMagenta",
        "brightCyan",
        "brightWhite",
    ]

    /// 从运行时主题生成可读 JSON 文档。
    public init(theme: Theme) {
        self.schemaVersion = Self.currentSchemaVersion
        self.name = theme.name
        self.colors = [
            "windowBackground": theme.windowBackground.hexStringWithAlpha,
            "titleBarBackground": theme.titleBarBackground.hexStringWithAlpha,
            "titleBarForeground": theme.titleBarForeground.hexStringWithAlpha,
            "sidebarBackground": theme.sidebarBackground.hexStringWithAlpha,
            "sidebarForeground": theme.sidebarForeground.hexStringWithAlpha,
            "sidebarBorder": theme.sidebarBorder.hexStringWithAlpha,
            "activityBarBackground": theme.activityBarBackground.hexStringWithAlpha,
            "activityBarForeground": theme.activityBarForeground.hexStringWithAlpha,
            "activityBarActiveBorder": theme.activityBarActiveBorder.hexStringWithAlpha,
            "panelBackground": theme.panelBackground.hexStringWithAlpha,
            "panelBorder": theme.panelBorder.hexStringWithAlpha,
            "panelGroupBorder": theme.panelGroupBorder.hexStringWithAlpha,
            "statusBarBackground": theme.statusBarBackground.hexStringWithAlpha,
            "statusBarForeground": theme.statusBarForeground.hexStringWithAlpha,
            "statusBarBorder": theme.statusBarBorder.hexStringWithAlpha,
            "lineHighlight": theme.lineHighlight.hexStringWithAlpha,
            "overlayBackground": theme.overlayBackground.hexStringWithAlpha,
            "textPrimary": theme.textPrimary.hexStringWithAlpha,
            "textSecondary": theme.textSecondary.hexStringWithAlpha,
            "textSecondaryAlt": theme.textSecondaryAlt.hexStringWithAlpha,
            "textDisabled": theme.textDisabled.hexStringWithAlpha,
            "focusBorder": theme.focusBorder.hexStringWithAlpha,
            "selectionBackground": theme.selectionBackground.hexStringWithAlpha,
            "listSelectionBackground": theme.listSelectionBackground.hexStringWithAlpha,
            "listSelectionForeground": theme.listSelectionForeground.hexStringWithAlpha,
            "listHoverBackground": theme.listHoverBackground.hexStringWithAlpha,
            "buttonBackground": theme.buttonBackground.hexStringWithAlpha,
            "buttonForeground": theme.buttonForeground.hexStringWithAlpha,
            "buttonHoverBackground": theme.buttonHoverBackground.hexStringWithAlpha,
            "inputBackground": theme.inputBackground.hexStringWithAlpha,
            "inputBorder": theme.inputBorder.hexStringWithAlpha,
            "badgeBackground": theme.badgeBackground.hexStringWithAlpha,
            "tabActiveBackground": theme.tabActiveBackground.hexStringWithAlpha,
            "tabActiveForeground": theme.tabActiveForeground.hexStringWithAlpha,
            "tabActiveTopBorder": theme.tabActiveTopBorder.hexStringWithAlpha,
            "tabInactiveBackground": theme.tabInactiveBackground.hexStringWithAlpha,
            "tabInactiveForeground": theme.tabInactiveForeground.hexStringWithAlpha,
            "error": theme.error.hexStringWithAlpha,
            "warning": theme.warning.hexStringWithAlpha,
            "terminalBackground": theme.terminalBackground.hexStringWithAlpha,
            "terminalForeground": theme.terminalForeground.hexStringWithAlpha,
        ]
        let palette = theme.ansi
        self.ansi = [
            "black": palette.black.hexStringWithAlpha,
            "red": palette.red.hexStringWithAlpha,
            "green": palette.green.hexStringWithAlpha,
            "yellow": palette.yellow.hexStringWithAlpha,
            "blue": palette.blue.hexStringWithAlpha,
            "magenta": palette.magenta.hexStringWithAlpha,
            "cyan": palette.cyan.hexStringWithAlpha,
            "white": palette.white.hexStringWithAlpha,
            "brightBlack": palette.brightBlack.hexStringWithAlpha,
            "brightRed": palette.brightRed.hexStringWithAlpha,
            "brightGreen": palette.brightGreen.hexStringWithAlpha,
            "brightYellow": palette.brightYellow.hexStringWithAlpha,
            "brightBlue": palette.brightBlue.hexStringWithAlpha,
            "brightMagenta": palette.brightMagenta.hexStringWithAlpha,
            "brightCyan": palette.brightCyan.hexStringWithAlpha,
            "brightWhite": palette.brightWhite.hexStringWithAlpha,
        ]
    }

    /// 从 JSON 数据解码（只做结构解码，完整校验在 `toTheme()` 中进行）。
    public init(data: Data) throws {
        do {
            self = try JSONDecoder().decode(ThemeDocument.self, from: data)
        } catch {
            throw ThemeDocumentError.invalidJSON(error.localizedDescription)
        }
    }

    /// 校验文档并生成运行时主题。
    public func toTheme() throws -> Theme {
        guard schemaVersion == Self.currentSchemaVersion else {
            throw ThemeDocumentError.unsupportedSchemaVersion(schemaVersion)
        }
        let validatedName = try Self.validateName(name)

        func color(_ token: String) throws -> ThemeColor {
            guard let raw = colors[token] else {
                throw ThemeDocumentError.missingColor(token)
            }
            guard let value = ThemeColor(hexString: raw) else {
                throw ThemeDocumentError.invalidColor(token: "colors.\(token)", value: raw)
            }
            return value
        }

        func ansiColor(_ token: String) throws -> ThemeColor {
            guard let raw = ansi[token] else {
                throw ThemeDocumentError.missingANSIColor(token)
            }
            guard let value = ThemeColor(hexString: raw) else {
                throw ThemeDocumentError.invalidColor(token: "ansi.\(token)", value: raw)
            }
            return value
        }

        let palette = ANSIPalette(
            black: try ansiColor("black"),
            red: try ansiColor("red"),
            green: try ansiColor("green"),
            yellow: try ansiColor("yellow"),
            blue: try ansiColor("blue"),
            magenta: try ansiColor("magenta"),
            cyan: try ansiColor("cyan"),
            white: try ansiColor("white"),
            brightBlack: try ansiColor("brightBlack"),
            brightRed: try ansiColor("brightRed"),
            brightGreen: try ansiColor("brightGreen"),
            brightYellow: try ansiColor("brightYellow"),
            brightBlue: try ansiColor("brightBlue"),
            brightMagenta: try ansiColor("brightMagenta"),
            brightCyan: try ansiColor("brightCyan"),
            brightWhite: try ansiColor("brightWhite")
        )

        return Theme(
            name: validatedName,
            windowBackground: try color("windowBackground"),
            titleBarBackground: try color("titleBarBackground"),
            titleBarForeground: try color("titleBarForeground"),
            sidebarBackground: try color("sidebarBackground"),
            sidebarForeground: try color("sidebarForeground"),
            sidebarBorder: try color("sidebarBorder"),
            activityBarBackground: try color("activityBarBackground"),
            activityBarForeground: try color("activityBarForeground"),
            activityBarActiveBorder: try color("activityBarActiveBorder"),
            panelBackground: try color("panelBackground"),
            panelBorder: try color("panelBorder"),
            panelGroupBorder: try color("panelGroupBorder"),
            statusBarBackground: try color("statusBarBackground"),
            statusBarForeground: try color("statusBarForeground"),
            statusBarBorder: try color("statusBarBorder"),
            lineHighlight: try color("lineHighlight"),
            overlayBackground: try color("overlayBackground"),
            textPrimary: try color("textPrimary"),
            textSecondary: try color("textSecondary"),
            textSecondaryAlt: try color("textSecondaryAlt"),
            textDisabled: try color("textDisabled"),
            focusBorder: try color("focusBorder"),
            selectionBackground: try color("selectionBackground"),
            listSelectionBackground: try color("listSelectionBackground"),
            listSelectionForeground: try color("listSelectionForeground"),
            listHoverBackground: try color("listHoverBackground"),
            buttonBackground: try color("buttonBackground"),
            buttonForeground: try color("buttonForeground"),
            buttonHoverBackground: try color("buttonHoverBackground"),
            inputBackground: try color("inputBackground"),
            inputBorder: try color("inputBorder"),
            badgeBackground: try color("badgeBackground"),
            tabActiveBackground: try color("tabActiveBackground"),
            tabActiveForeground: try color("tabActiveForeground"),
            tabActiveTopBorder: try color("tabActiveTopBorder"),
            tabInactiveBackground: try color("tabInactiveBackground"),
            tabInactiveForeground: try color("tabInactiveForeground"),
            error: try color("error"),
            warning: try color("warning"),
            terminalBackground: try color("terminalBackground"),
            terminalForeground: try color("terminalForeground"),
            ansi: palette
        )
    }

    /// 编码为格式化 JSON（末尾带换行），用于导出文件与 themes.json。
    public func encodedJSON() throws -> Data {
        let encoder = JSONEncoder()
        encoder.outputFormatting = [.prettyPrinted, .sortedKeys, .withoutEscapingSlashes]
        var data = try encoder.encode(self)
        data.append(0x0A)
        return data
    }

    /// 规范化并校验主题名：去首尾空白、非空、不超过 64 字符、不含路径分隔符/控制字符、不与内置主题重名。
    public static func validateName(_ rawName: String) throws -> String {
        let name = rawName.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !name.isEmpty else {
            throw ThemeDocumentError.invalidName("名称不能为空")
        }
        guard name.count <= 64 else {
            throw ThemeDocumentError.invalidName("名称不能超过 64 个字符")
        }
        let forbidden = CharacterSet(charactersIn: "/\\:")
            .union(.controlCharacters)
            .union(.newlines)
        guard name.rangeOfCharacter(from: forbidden) == nil else {
            throw ThemeDocumentError.invalidName("名称不能包含 /、\\、: 或控制字符")
        }
        if name.compare(Theme.aurora.name, options: [.caseInsensitive]) == .orderedSame {
            throw ThemeDocumentError.reservedName(name)
        }
        return name
    }
}