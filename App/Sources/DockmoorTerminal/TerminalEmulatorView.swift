import AppKit
import DockmoorUI
import SwiftTerm
import SwiftUI

/// 终端渲染视图的宿主控制器（`DockmoorTerminal` 对外的唯一入口）。
///
/// 职责边界：
///   - 上层把内核输出通过 `feed(_:)` 喂给终端模拟器；
///   - 终端模拟器把键盘输入、窗口尺寸变化通过回调交给上层；
///   - 本层不感知任何协议、会话或进程细节。
///
/// 所有属性与回调都在主线程（MainActor）访问。
@MainActor
public final class TerminalSurface {
    /// 用户键盘输入（已按终端模式编码的字节）。
    public var onInput: ((Data) -> Void)?
    /// 终端列数/行数变化。
    public var onResize: ((UInt16, UInt16) -> Void)?
    /// 终端标题变化（转义序列设置）。
    public var onTitleChange: ((String) -> Void)?
    /// 终端视图成为第一响应者（用户点击或程序聚焦）时回调。
    public var onFocus: (() -> Void)?

    fileprivate weak var view: TerminalView?

    public init() {}

    /// 终端当前实际列数/行数（视图尚未创建时为 nil）。
    public var colsRows: (cols: UInt16, rows: UInt16)? {
        guard let view else { return nil }
        let terminal = view.getTerminal()
        return (UInt16(clamping: max(1, terminal.cols)), UInt16(clamping: max(1, terminal.rows)))
    }

    /// 把内核输出喂给终端模拟器；空数据忽略。
    public func feed(_ data: Data) {
        guard !data.isEmpty, let view else { return }
        let bytes = [UInt8](data)
        view.feed(byteArray: bytes[...])
    }

    /// 让终端视图获得键盘焦点。
    public func focus() {
        guard let view, let window = view.window else { return }
        window.makeFirstResponder(view)
    }
}

/// 阶段 B4：从设置模型映射出的终端渲染配置（全部可变项都能即时生效）。
public struct TerminalViewConfiguration {
    /// 已解析的字体（含字重、中文回退）。
    public let font: NSFont
    /// 终端背景不透明度（0.2–1.0，1.0 为不透明）。
    public let backgroundOpacity: Double
    /// 光标样式（块状 / 竖线 / 下划线）。
    public let cursorStyle: TerminalCursorStyle
    /// 光标是否闪烁。
    public let cursorBlinks: Bool
    /// 回滚行数（100–100000）。
    public let scrollbackLines: Int
    /// BEL 响铃时是否播放系统提示音。
    public let bellEnabled: Bool
    /// 复制后是否自动清除选区。
    public let copyClearsSelection: Bool
    /// 粘贴多行文本前是否弹出确认。
    public let confirmMultiLinePaste: Bool

    public init(
        font: NSFont,
        backgroundOpacity: Double = 1.0,
        cursorStyle: TerminalCursorStyle = .block,
        cursorBlinks: Bool = false,
        scrollbackLines: Int = SettingsLimits.scrollbackDefault,
        bellEnabled: Bool = true,
        copyClearsSelection: Bool = true,
        confirmMultiLinePaste: Bool = true
    ) {
        self.font = font
        self.backgroundOpacity = backgroundOpacity
        self.cursorStyle = cursorStyle
        self.cursorBlinks = cursorBlinks
        self.scrollbackLines = scrollbackLines
        self.bellEnabled = bellEnabled
        self.copyClearsSelection = copyClearsSelection
        self.confirmMultiLinePaste = confirmMultiLinePaste
    }

    public static func == (lhs: TerminalViewConfiguration, rhs: TerminalViewConfiguration) -> Bool {
        lhs.font.isEqual(rhs.font)
            && lhs.backgroundOpacity == rhs.backgroundOpacity
            && lhs.cursorStyle == rhs.cursorStyle
            && lhs.cursorBlinks == rhs.cursorBlinks
            && lhs.scrollbackLines == rhs.scrollbackLines
            && lhs.bellEnabled == rhs.bellEnabled
            && lhs.copyClearsSelection == rhs.copyClearsSelection
            && lhs.confirmMultiLinePaste == rhs.confirmMultiLinePaste
    }
}

/// Dockmoor 定制的 SwiftTerm `TerminalView` 子类：
///   - 剪贴板复制后按设置清除选区；
///   - 粘贴多行文本前按设置弹出 AppKit 确认框（不使用网页 / SwiftUI 弹窗）。
final class DockmoorTerminalView: TerminalView {
    var copyClearsSelection = true
    var confirmMultiLinePaste = true

    init(frame: CGRect, font: NSFont) {
        super.init(frame: frame, font: font)
    }

    required init?(coder: NSCoder) {
        super.init(coder: coder)
    }

    override func copy(_ sender: Any) {
        super.copy(sender)
        if copyClearsSelection {
            selectNone()
            needsDisplay = true
        }
    }

    override func paste(_ sender: Any) {
        if confirmMultiLinePaste,
           let text = NSPasteboard.general.string(forType: .string),
           !text.isEmpty
        {
            let normalized = text
                .replacingOccurrences(of: "\r\n", with: "\n")
                .replacingOccurrences(of: "\r", with: "\n")
            var parts = normalized.components(separatedBy: "\n")
            if normalized.hasSuffix("\n"), parts.count > 1 {
                parts.removeLast()
            }
            let lineCount = max(1, parts.count)
            if lineCount > 1 {
                let alert = NSAlert()
                alert.alertStyle = .warning
                alert.messageText = "粘贴多行内容？"
                alert.informativeText = "剪贴板包含 \(lineCount) 行文本，将全部粘贴到终端。"
                alert.addButton(withTitle: "粘贴")
                alert.addButton(withTitle: "取消")
                guard alert.runModal() == .alertFirstButtonReturn else {
                    return
                }
            }
        }
        super.paste(sender)
    }
}

/// SwiftTerm `TerminalView` 的 SwiftUI 封装。
///
/// 颜色全部来自 `DockmoorUI.Theme`：背景 / 前景 / 光标 / 选区使用对应 `.nsColor`，
/// ANSI 16 色通过 `installColors` 注入 SwiftTerm，与 SwiftUI 共用同一套 token。
/// 字体、光标、回滚、背景不透明度与终端行为均可在 `updateNSView` 中即时更新。
public struct TerminalEmulatorView: NSViewRepresentable {
    public let surface: TerminalSurface
    public let theme: Theme
    public let configuration: TerminalViewConfiguration
    /// 当前标签是否处于前台：后台标签暂停绘制但继续接收输出。
    public let renderingActive: Bool

    public init(
        surface: TerminalSurface,
        theme: Theme,
        configuration: TerminalViewConfiguration,
        renderingActive: Bool = true
    ) {
        self.surface = surface
        self.theme = theme
        self.configuration = configuration
        self.renderingActive = renderingActive
    }

    public func makeCoordinator() -> Coordinator {
        Coordinator(surface: surface, appliedTheme: theme)
    }

    public func makeNSView(context: Context) -> TerminalView {
        let coordinator = context.coordinator
        let view = DockmoorTerminalView(frame: .zero, font: configuration.font)
        view.terminalDelegate = coordinator
        view.copyClearsSelection = configuration.copyClearsSelection
        view.confirmMultiLinePaste = configuration.confirmMultiLinePaste
        coordinator.installClickMonitor(for: view)

        coordinator.surface = surface
        coordinator.appliedTheme = theme
        coordinator.appliedBackgroundOpacity = Self.clampOpacity(configuration.backgroundOpacity)
        coordinator.appliedFont = configuration.font
        coordinator.appliedScrollback = configuration.scrollbackLines
        coordinator.appliedCursorStyle = configuration.cursorStyle
        coordinator.appliedCursorBlinks = configuration.cursorBlinks
        coordinator.bellEnabled = configuration.bellEnabled

        applyTheme(to: view, opacity: coordinator.appliedBackgroundOpacity ?? 1.0)
        view.getTerminal().changeHistorySize(configuration.scrollbackLines)
        applyCursorStyle(
            to: view,
            style: configuration.cursorStyle,
            blinks: configuration.cursorBlinks
        )
        // 后台标签：隐藏 AppKit 视图以暂停绘制（输出仍 feed 进终端缓冲）。
        view.isHidden = !renderingActive
        surface.view = view
        return view
    }

    public func updateNSView(_ nsView: TerminalView, context: Context) {
        guard let view = nsView as? DockmoorTerminalView else { return }
        let coordinator = context.coordinator
        coordinator.surface = surface
        coordinator.installClickMonitor(for: view)
        surface.view = view

        // 后台标签暂停绘制但继续接收输出；切回前台时恢复显示并立即重绘最后状态。
        let hidden = !renderingActive
        if view.isHidden != hidden {
            view.isHidden = hidden
        }
        if !hidden {
            view.needsDisplay = true
        }

        let opacity = Self.clampOpacity(configuration.backgroundOpacity)
        if coordinator.appliedTheme != theme || coordinator.appliedBackgroundOpacity != opacity {
            coordinator.appliedTheme = theme
            coordinator.appliedBackgroundOpacity = opacity
            applyTheme(to: view, opacity: opacity)
        }

        if coordinator.appliedFont?.isEqual(configuration.font) != true {
            coordinator.appliedFont = configuration.font
            view.font = configuration.font
        }

        if coordinator.appliedScrollback != configuration.scrollbackLines {
            coordinator.appliedScrollback = configuration.scrollbackLines
            view.getTerminal().changeHistorySize(configuration.scrollbackLines)
        }

        if coordinator.appliedCursorStyle != configuration.cursorStyle
            || coordinator.appliedCursorBlinks != configuration.cursorBlinks
            || coordinator.appliedCursorStyle == nil
        {
            coordinator.appliedCursorStyle = configuration.cursorStyle
            coordinator.appliedCursorBlinks = configuration.cursorBlinks
            applyCursorStyle(
                to: view,
                style: configuration.cursorStyle,
                blinks: configuration.cursorBlinks
            )
        }

        view.copyClearsSelection = configuration.copyClearsSelection
        view.confirmMultiLinePaste = configuration.confirmMultiLinePaste
        coordinator.bellEnabled = configuration.bellEnabled
    }

    public static func dismantleNSView(_ nsView: TerminalView, coordinator: Coordinator) {
        coordinator.removeClickMonitor()
    }

    private static func clampOpacity(_ value: Double) -> Double {
        guard value.isFinite else { return 1.0 }
        return min(max(value, SettingsLimits.backgroundOpacity.lowerBound), SettingsLimits.backgroundOpacity.upperBound)
    }

    /// 把主题 token 与背景不透明度应用到 SwiftTerm 视图。
    private func applyTheme(to view: TerminalView, opacity: Double) {
        // 先设置背景/前景，再安装调色板：SwiftTerm 会基于两者重建 ANSI 256 色映射。
        let opaqueBackground = theme.terminalBackground.nsColor
        view.nativeBackgroundColor = opaqueBackground.withAlphaComponent(CGFloat(opacity))
        view.nativeForegroundColor = theme.terminalForeground.nsColor
        view.caretColor = theme.terminalCursor.nsColor
        view.caretTextColor = opaqueBackground
        view.selectedTextBackgroundColor = theme.selectionBackground.nsColor
        view.installColors(theme.ansi.colors.map { color in
            SwiftTerm.Color(
                red: color.red16,
                green: color.green16,
                blue: color.blue16
            )
        })
        // SwiftTerm 在 setupOptions() 里把 layer 背景设为 nativeBackgroundColor；
        // 清空图层背景后，单元格背景（带 alpha）才能与下层窗口底色合成出透明度效果。
        view.layer?.backgroundColor = NSColor.clear.cgColor
        view.needsDisplay = true
    }

    private func applyCursorStyle(
        to view: TerminalView,
        style: TerminalCursorStyle,
        blinks: Bool
    ) {
        view.getTerminal().setCursorStyle(Self.cursorStyle(style: style, blinks: blinks))
    }

    private static func cursorStyle(style: TerminalCursorStyle, blinks: Bool) -> SwiftTerm.CursorStyle {
        switch style {
        case .block:
            return blinks ? .blinkBlock : .steadyBlock
        case .bar:
            return blinks ? .blinkBar : .steadyBar
        case .underline:
            return blinks ? .blinkUnderline : .steadyUnderline
        }
    }

    /// SwiftTerm 委托实现：把 AppKit 回调转发到 `TerminalSurface`。
    ///
    /// SwiftTerm 1.11.2 以 Swift 5 模式编译，其 `TerminalViewDelegate` 方法没有
    /// 并发标注；SwiftTerm 的 UI 回调都在主线程触发，因此用 `assumeIsolated` 同步切回主执行器。
    @MainActor
    public final class Coordinator: NSObject, TerminalViewDelegate {
        var surface: TerminalSurface
        /// 最近一次已应用的完整主题；用于避免 `updateNSView` 重复安装调色板。
        var appliedTheme: Theme?
        var appliedBackgroundOpacity: Double?
        var appliedFont: NSFont?
        var appliedScrollback: Int?
        var appliedCursorStyle: TerminalCursorStyle?
        var appliedCursorBlinks: Bool?
        var bellEnabled = true

        private var clickMonitor: Any?
        private weak var terminalView: DockmoorTerminalView?

        init(surface: TerminalSurface, appliedTheme: Theme?) {
            self.surface = surface
            self.appliedTheme = appliedTheme
        }

        /// 监听本机鼠标左键事件：点击某个终端窗格时把它设为窗口第一响应者并通知上层聚焦。
        /// （SwiftTerm 的 TerminalView 方法不是 open，无法通过子类 override 捕获焦点。）
        @MainActor
        func installClickMonitor(for view: DockmoorTerminalView) {
            guard clickMonitor == nil, terminalView !== view else { return }
            terminalView = view
            clickMonitor = NSEvent.addLocalMonitorForEvents(matching: [.leftMouseDown]) { [weak self] event in
                MainActor.assumeIsolated {
                    self?.handleClick(event)
                }
                return event
            }
        }

        @MainActor
        func removeClickMonitor() {
            if let clickMonitor {
                NSEvent.removeMonitor(clickMonitor)
            }
            clickMonitor = nil
            terminalView = nil
        }

        @MainActor
        func handleClick(_ event: NSEvent) {
            guard let view = terminalView,
                  !view.isHidden,
                  let window = view.window,
                  event.window === window
            else {
                return
            }
            let point = view.convert(event.locationInWindow, from: nil)
            guard view.bounds.contains(point) else { return }
            if window.firstResponder !== view {
                window.makeFirstResponder(view)
            }
            surface.onFocus?()
        }

        nonisolated public func sizeChanged(
            source: TerminalView,
            newCols: Int,
            newRows: Int
        ) {
            let cols = UInt16(clamping: max(1, newCols))
            let rows = UInt16(clamping: max(1, newRows))
            MainActor.assumeIsolated {
                self.surface.onResize?(cols, rows)
            }
        }

        nonisolated public func setTerminalTitle(source: TerminalView, title: String) {
            MainActor.assumeIsolated {
                self.surface.onTitleChange?(title)
            }
        }

        nonisolated public func hostCurrentDirectoryUpdate(
            source: TerminalView,
            directory: String?
        ) {}

        nonisolated public func send(source: TerminalView, data: ArraySlice<UInt8>) {
            MainActor.assumeIsolated {
                self.surface.onInput?(Data(data))
            }
        }

        nonisolated public func scrolled(source: TerminalView, position: Double) {}

        nonisolated public func requestOpenLink(
            source: TerminalView,
            link: String,
            params: [String: String]
        ) {
            MainActor.assumeIsolated {
                guard let url = URL(string: link),
                      let scheme = url.scheme?.lowercased(),
                      scheme == "http" || scheme == "https"
                else {
                    return
                }
                NSWorkspace.shared.open(url)
            }
        }

        nonisolated public func bell(source: TerminalView) {
            MainActor.assumeIsolated {
                if self.bellEnabled {
                    NSSound.beep()
                }
            }
        }

        nonisolated public func clipboardCopy(source: TerminalView, content: Data) {
            MainActor.assumeIsolated {
                guard let text = String(data: content, encoding: .utf8) else { return }
                let pasteboard = NSPasteboard.general
                pasteboard.clearContents()
                pasteboard.setString(text, forType: .string)
            }
        }

        nonisolated public func iTermContent(source: TerminalView, content: ArraySlice<UInt8>) {}

        nonisolated public func rangeChanged(source: TerminalView, startY: Int, endY: Int) {}
    }
}