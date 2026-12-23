import SwiftUI

/// 终端 ANSI 16 色。
///
/// 顺序与 SwiftTerm `installColors` / xterm 调色板一致：
/// 0–7 normal（black…white），8–15 bright（brightBlack…brightWhite）。
public struct ANSIPalette: Equatable, Sendable {
    public let black: ThemeColor
    public let red: ThemeColor
    public let green: ThemeColor
    public let yellow: ThemeColor
    public let blue: ThemeColor
    public let magenta: ThemeColor
    public let cyan: ThemeColor
    public let white: ThemeColor
    public let brightBlack: ThemeColor
    public let brightRed: ThemeColor
    public let brightGreen: ThemeColor
    public let brightYellow: ThemeColor
    public let brightBlue: ThemeColor
    public let brightMagenta: ThemeColor
    public let brightCyan: ThemeColor
    public let brightWhite: ThemeColor

    /// 16 色数组（0...15），直接传给 SwiftTerm `installColors(_:)`。
    public var colors: [ThemeColor] {
        [
            black, red, green, yellow, blue, magenta, cyan, white,
            brightBlack, brightRed, brightGreen, brightYellow,
            brightBlue, brightMagenta, brightCyan, brightWhite,
        ]
    }

    /// 按 ANSI 索引（0...15）取色。
    public subscript(index: Int) -> ThemeColor {
        colors[index]
    }

    /// Dockmoor Aurora 终端 ANSI 16 色（来自既定主题色板）。
    public static let aurora = ANSIPalette(
        black: ThemeColor(hex: 0x6B718C),
        red: ThemeColor(hex: 0xD78C93),
        green: ThemeColor(hex: 0x92CF8F),
        yellow: ThemeColor(hex: 0xD9B777),
        blue: ThemeColor(hex: 0x79A2E3),
        magenta: ThemeColor(hex: 0xA397E6),
        cyan: ThemeColor(hex: 0x68C8D7),
        white: ThemeColor(hex: 0xC2C7DC),
        brightBlack: ThemeColor(hex: 0x8E95B0),
        brightRed: ThemeColor(hex: 0xE0A0A5),
        brightGreen: ThemeColor(hex: 0x9FD49A),
        brightYellow: ThemeColor(hex: 0xE5C889),
        brightBlue: ThemeColor(hex: 0x8AABEA),
        brightMagenta: ThemeColor(hex: 0xB6A4EC),
        brightCyan: ThemeColor(hex: 0x84D4E0),
        brightWhite: ThemeColor(hex: 0xD6DBEE)
    )
}

/// Dockmoor 主题 token。
///
/// 所有主题色集中在这里定义：SwiftUI 界面通过 `theme.<token>.color` 取色，
/// SwiftTerm 通过 `theme.<token>.nsColor` 与 `theme.ansi.colors` 取色，
/// 其它 Swift 代码不得散落硬编码颜色。Go 内核不保存颜色主题。
///
/// 阶段 B1 只提供固定色板的 `Dockmoor Aurora`；后续步骤再加入主题切换与导入/导出。
public struct Theme: Equatable, Sendable {
    /// 主题内部名。
    public let name: String

    // MARK: 表面（Surfaces）

    /// 窗口 / 编辑器背景 #1a2232。
    public let windowBackground: ThemeColor
    /// 标题栏背景 #232d44。
    public let titleBarBackground: ThemeColor
    /// 标题栏前景 #d1d8e5。
    public let titleBarForeground: ThemeColor
    /// 侧边栏背景 #2c364c。
    public let sidebarBackground: ThemeColor
    /// 侧边栏前景 #c9d3e2。
    public let sidebarForeground: ThemeColor
    /// 侧边栏边框 #4f86b3。
    public let sidebarBorder: ThemeColor
    /// 活动栏背景 #232e47。
    public let activityBarBackground: ThemeColor
    /// 活动栏前景 #d8dfea。
    public let activityBarForeground: ThemeColor
    /// 活动栏活动边框 #7bd9ef。
    public let activityBarActiveBorder: ThemeColor
    /// 面板背景 #242d3f。
    public let panelBackground: ThemeColor
    /// 面板边框 #477f9a。
    public let panelBorder: ThemeColor
    /// 面板组边框 #477aa0。
    public let panelGroupBorder: ThemeColor
    /// 状态栏背景 #243150。
    public let statusBarBackground: ThemeColor
    /// 状态栏前景 #c4d2e6。
    public let statusBarForeground: ThemeColor
    /// 状态栏边框 / 主棱 #62d0e6。
    public let statusBarBorder: ThemeColor
    /// 行高亮 #222d44。
    public let lineHighlight: ThemeColor
    /// 下拉 / 浮层背景 #36435f。
    public let overlayBackground: ThemeColor

    // MARK: 文本（Text）

    /// 主文字 #cad0dd。
    public let textPrimary: ThemeColor
    /// 次级文字 #9da9bf。
    public let textSecondary: ThemeColor
    /// 次级文字（备选） #99a3b8。
    public let textSecondaryAlt: ThemeColor
    /// 禁用文字 #7a899b。
    public let textDisabled: ThemeColor

    // MARK: 交互（Interaction）

    /// 焦点边框 #7bd9ef。
    public let focusBorder: ThemeColor
    /// 选区 #2e5f7a，alpha 0xa6。
    public let selectionBackground: ThemeColor
    /// 选中 / 活动列表项背景 #3a4e74。
    public let listSelectionBackground: ThemeColor
    /// 选中 / 活动列表项前景 #eef5fb。
    public let listSelectionForeground: ThemeColor
    /// 列表悬停 #2f3b55。
    public let listHoverBackground: ThemeColor
    /// 按钮背景 #365a6e。
    public let buttonBackground: ThemeColor
    /// 按钮前景 #eef4fb。
    public let buttonForeground: ThemeColor
    /// 按钮悬停 #416b7d。
    public let buttonHoverBackground: ThemeColor
    /// 输入框背景 #232d43。
    public let inputBackground: ThemeColor
    /// 输入框边框 #4c6e99。
    public let inputBorder: ThemeColor
    /// 徽标 / 强调背景 #356a80。
    public let badgeBackground: ThemeColor

    // MARK: 标签页（Tabs）

    /// 活动标签背景 #245a70。
    public let tabActiveBackground: ThemeColor
    /// 活动标签前景 #d8f5fb。
    public let tabActiveForeground: ThemeColor
    /// 活动标签顶部边 #7bd9ef。
    public let tabActiveTopBorder: ThemeColor
    /// 非活动标签背景 #1e273a。
    public let tabInactiveBackground: ThemeColor
    /// 非活动标签前景 #9da9bf。
    public let tabInactiveForeground: ThemeColor

    // MARK: 语义（Semantic）

    /// 错误 #d78c93。
    public let error: ThemeColor
    /// 警告 #d9b777。
    public let warning: ThemeColor

    // MARK: 终端（Terminal）

    /// 终端背景 #1d2535。
    public let terminalBackground: ThemeColor
    /// 终端前景 #cad0dd。
    public let terminalForeground: ThemeColor
    /// 终端 ANSI 16 色。
    public let ansi: ANSIPalette

    /// 成功色：既定色板未单列成功色，沿用终端 ANSI Green（#92cf8f）。
    public var success: ThemeColor { ansi.green }

    /// 终端光标色：使用活动 / 焦点色（极光冰青 #7bd9ef）。
    public var terminalCursor: ThemeColor { focusBorder }

    /// Dockmoor Aurora（默认主题）。
    public static let aurora = Theme(name: "Dockmoor Aurora")

    /// 完整 token 构造器（供主题 JSON 导入与测试使用）。
    ///
    /// 所有 41 个界面/终端色与 ANSI 16 色都必须显式传入，避免自定义主题漏项时静默回退。
    public init(
        name: String,
        windowBackground: ThemeColor,
        titleBarBackground: ThemeColor,
        titleBarForeground: ThemeColor,
        sidebarBackground: ThemeColor,
        sidebarForeground: ThemeColor,
        sidebarBorder: ThemeColor,
        activityBarBackground: ThemeColor,
        activityBarForeground: ThemeColor,
        activityBarActiveBorder: ThemeColor,
        panelBackground: ThemeColor,
        panelBorder: ThemeColor,
        panelGroupBorder: ThemeColor,
        statusBarBackground: ThemeColor,
        statusBarForeground: ThemeColor,
        statusBarBorder: ThemeColor,
        lineHighlight: ThemeColor,
        overlayBackground: ThemeColor,
        textPrimary: ThemeColor,
        textSecondary: ThemeColor,
        textSecondaryAlt: ThemeColor,
        textDisabled: ThemeColor,
        focusBorder: ThemeColor,
        selectionBackground: ThemeColor,
        listSelectionBackground: ThemeColor,
        listSelectionForeground: ThemeColor,
        listHoverBackground: ThemeColor,
        buttonBackground: ThemeColor,
        buttonForeground: ThemeColor,
        buttonHoverBackground: ThemeColor,
        inputBackground: ThemeColor,
        inputBorder: ThemeColor,
        badgeBackground: ThemeColor,
        tabActiveBackground: ThemeColor,
        tabActiveForeground: ThemeColor,
        tabActiveTopBorder: ThemeColor,
        tabInactiveBackground: ThemeColor,
        tabInactiveForeground: ThemeColor,
        error: ThemeColor,
        warning: ThemeColor,
        terminalBackground: ThemeColor,
        terminalForeground: ThemeColor,
        ansi: ANSIPalette
    ) {
        self.name = name
        self.windowBackground = windowBackground
        self.titleBarBackground = titleBarBackground
        self.titleBarForeground = titleBarForeground
        self.sidebarBackground = sidebarBackground
        self.sidebarForeground = sidebarForeground
        self.sidebarBorder = sidebarBorder
        self.activityBarBackground = activityBarBackground
        self.activityBarForeground = activityBarForeground
        self.activityBarActiveBorder = activityBarActiveBorder
        self.panelBackground = panelBackground
        self.panelBorder = panelBorder
        self.panelGroupBorder = panelGroupBorder
        self.statusBarBackground = statusBarBackground
        self.statusBarForeground = statusBarForeground
        self.statusBarBorder = statusBarBorder
        self.lineHighlight = lineHighlight
        self.overlayBackground = overlayBackground
        self.textPrimary = textPrimary
        self.textSecondary = textSecondary
        self.textSecondaryAlt = textSecondaryAlt
        self.textDisabled = textDisabled
        self.focusBorder = focusBorder
        self.selectionBackground = selectionBackground
        self.listSelectionBackground = listSelectionBackground
        self.listSelectionForeground = listSelectionForeground
        self.listHoverBackground = listHoverBackground
        self.buttonBackground = buttonBackground
        self.buttonForeground = buttonForeground
        self.buttonHoverBackground = buttonHoverBackground
        self.inputBackground = inputBackground
        self.inputBorder = inputBorder
        self.badgeBackground = badgeBackground
        self.tabActiveBackground = tabActiveBackground
        self.tabActiveForeground = tabActiveForeground
        self.tabActiveTopBorder = tabActiveTopBorder
        self.tabInactiveBackground = tabInactiveBackground
        self.tabInactiveForeground = tabInactiveForeground
        self.error = error
        self.warning = warning
        self.terminalBackground = terminalBackground
        self.terminalForeground = terminalForeground
        self.ansi = ansi
    }

    private init(name: String) {
        self.name = name

        self.windowBackground = ThemeColor(hex: 0x1A2232)
        self.titleBarBackground = ThemeColor(hex: 0x232D44)
        self.titleBarForeground = ThemeColor(hex: 0xD1D8E5)
        self.sidebarBackground = ThemeColor(hex: 0x2C364C)
        self.sidebarForeground = ThemeColor(hex: 0xC9D3E2)
        self.sidebarBorder = ThemeColor(hex: 0x4F86B3)
        self.activityBarBackground = ThemeColor(hex: 0x232E47)
        self.activityBarForeground = ThemeColor(hex: 0xD8DFEA)
        self.activityBarActiveBorder = ThemeColor(hex: 0x7BD9EF)
        self.panelBackground = ThemeColor(hex: 0x242D3F)
        self.panelBorder = ThemeColor(hex: 0x477F9A)
        self.panelGroupBorder = ThemeColor(hex: 0x477AA0)
        self.statusBarBackground = ThemeColor(hex: 0x243150)
        self.statusBarForeground = ThemeColor(hex: 0xC4D2E6)
        self.statusBarBorder = ThemeColor(hex: 0x62D0E6)
        self.lineHighlight = ThemeColor(hex: 0x222D44)
        self.overlayBackground = ThemeColor(hex: 0x36435F)

        self.textPrimary = ThemeColor(hex: 0xCAD0DD)
        self.textSecondary = ThemeColor(hex: 0x9DA9BF)
        self.textSecondaryAlt = ThemeColor(hex: 0x99A3B8)
        self.textDisabled = ThemeColor(hex: 0x7A899B)

        self.focusBorder = ThemeColor(hex: 0x7BD9EF)
        self.selectionBackground = ThemeColor(hex: 0x2E5F7A, alpha: 0xA6 / 255.0)
        self.listSelectionBackground = ThemeColor(hex: 0x3A4E74)
        self.listSelectionForeground = ThemeColor(hex: 0xEEF5FB)
        self.listHoverBackground = ThemeColor(hex: 0x2F3B55)
        self.buttonBackground = ThemeColor(hex: 0x365A6E)
        self.buttonForeground = ThemeColor(hex: 0xEEF4FB)
        self.buttonHoverBackground = ThemeColor(hex: 0x416B7D)
        self.inputBackground = ThemeColor(hex: 0x232D43)
        self.inputBorder = ThemeColor(hex: 0x4C6E99)
        self.badgeBackground = ThemeColor(hex: 0x356A80)

        self.tabActiveBackground = ThemeColor(hex: 0x245A70)
        self.tabActiveForeground = ThemeColor(hex: 0xD8F5FB)
        self.tabActiveTopBorder = ThemeColor(hex: 0x7BD9EF)
        self.tabInactiveBackground = ThemeColor(hex: 0x1E273A)
        self.tabInactiveForeground = ThemeColor(hex: 0x9DA9BF)

        self.error = ThemeColor(hex: 0xD78C93)
        self.warning = ThemeColor(hex: 0xD9B777)

        self.terminalBackground = ThemeColor(hex: 0x1D2535)
        self.terminalForeground = ThemeColor(hex: 0xCAD0DD)
        self.ansi = .aurora
    }
}

// MARK: - SwiftUI 环境注入

private struct ThemeEnvironmentKey: EnvironmentKey {
    static let defaultValue: Theme = .aurora
}

public extension EnvironmentValues {
    /// 当前 Dockmoor 主题，默认 Dockmoor Aurora。
    var theme: Theme {
        get { self[ThemeEnvironmentKey.self] }
        set { self[ThemeEnvironmentKey.self] = newValue }
    }
}

public extension View {
    /// 向视图树注入主题。
    func theme(_ theme: Theme) -> some View {
        environment(\.theme, theme)
    }
}