import AppKit
import Combine
import DockmoorRPC
import DockmoorTerminal
import DockmoorUI
import SwiftUI

/// 中间主列：标签栏（36）+ 标签内容（终端、连接状态与主机指纹确认）。
struct MainColumnView: View {
    @Environment(CoreService.self) private var core
    @Environment(TerminalSessionController.self) private var terminal
    @Environment(SettingsStore.self) private var settings
    @Environment(\.theme) private var theme
    @Environment(\.controlActiveState) private var controlActiveState

    /// 标签栏密度：仅调整标签左右内边距与标签间距，始终不低于排版基线最小间距。
    private var tabHorizontalPadding: CGFloat {
        switch settings.settings.appearance.tabBarDensity {
        case .compact: return LayoutMetrics.spacingXS
        case .standard: return LayoutMetrics.tabHorizontalPadding
        case .relaxed: return LayoutMetrics.spacingM
        }
    }

    private var tabSpacing: CGFloat {
        switch settings.settings.appearance.tabBarDensity {
        case .compact, .standard: return LayoutMetrics.tabSpacing
        case .relaxed: return LayoutMetrics.spacingXS
        }
    }

    private var activeTabID: UUID? {
        terminal.selectedTab?.id
    }

    var body: some View {
        VStack(spacing: 0) {
            tabBar
            Rectangle()
                .fill(theme.panelBorder.color.opacity(0.55))
                .frame(height: LayoutMetrics.structureLineWidth)
            content
        }
        .frame(maxWidth: .infinity, maxHeight: .infinity)
        .background(theme.windowBackground.color)
        .onChange(of: terminal.selectedTabID) { _, _ in
            focusSelectedTabSoon()
            terminal.refreshRDPFocus()
        }
        .onAppear {
            focusSelectedTabSoon()
            terminal.refreshRDPFocus()
        }
        .onReceive(NotificationCenter.default.publisher(for: NSApplication.didBecomeActiveNotification)) { _ in
            terminal.refreshRDPFocus()
        }
        .onReceive(NotificationCenter.default.publisher(for: NSApplication.didResignActiveNotification)) { _ in
            terminal.refreshRDPFocus()
        }
    }

    // MARK: - 标签栏

    private var tabBar: some View {
        HStack(spacing: LayoutMetrics.spacingXS) {
            ScrollView(.horizontal, showsIndicators: false) {
                HStack(spacing: tabSpacing) {
                    ForEach(terminal.tabs) { tab in
                        SessionTabItemView(
                            tab: tab,
                            selected: tab.id == activeTabID,
                            horizontalPadding: tabHorizontalPadding,
                            onSelect: {
                                terminal.selectTab(tab.id)
                            },
                            onClose: {
                                requestClose(tab)
                            }
                        )
                    }
                }
            }
            .frame(height: LayoutMetrics.tabBarHeight)

            Spacer(minLength: 0)

            HStack(spacing: LayoutMetrics.spacingXS) {
                if let tab = terminal.selectedTab,
                   let pane = tab.activePane,
                   pane.kind.isRDP
                {
                    rdpResolutionButton(pane: pane)
                }
                splitButton(
                    symbol: "rectangle.split.2x1",
                    help: "左右分屏（复制当前窗格）",
                    requiresSplittable: true
                ) {
                    splitActivePane(.horizontal)
                }
                splitButton(
                    symbol: "rectangle.split.1x2",
                    help: "上下分屏（复制当前窗格）",
                    requiresSplittable: true
                ) {
                    splitActivePane(.vertical)
                }
                if let tab = terminal.selectedTab,
                   let pane = tab.activePane,
                   tab.panes.count > 1
                {
                    splitButton(
                        symbol: "xmark",
                        help: "关闭当前窗格"
                    ) {
                        requestClosePane(pane, in: tab)
                    }
                }
            }

            Button {
                guard core.isConnected else { return }
                _ = terminal.openLocalTab(core: core)
            } label: {
                Image(systemName: "plus")
                    .font(.system(size: LayoutMetrics.fontSizeBody, weight: .medium))
                    .foregroundStyle(theme.tabInactiveForeground.color)
                    .frame(width: LayoutMetrics.minHitTarget, height: LayoutMetrics.minHitTarget)
            }
            .buttonStyle(.plain)
            .disabled(!core.isConnected)
            .help("新建本地终端")
        }
        .padding(.horizontal, LayoutMetrics.spacingXS)
        .frame(height: LayoutMetrics.tabBarHeight)
        .background(theme.tabInactiveBackground.color)
    }

    /// 聚焦的 RDP 标签上的分辨率切换按钮（1080p ↔ 4K）：窗口失焦或会话未连接时禁用。
    private func rdpResolutionButton(pane: TerminalPane) -> some View {
        let targetLabel = pane.rdpResolution == .hd ? "4K" : "1080p"
        let focused = controlActiveState == .key
        let help: String
        if pane.rdpResolution == .hd {
            help = "切换到 4K 分辨率（仅 RDP 标签聚焦时可用；会重新连接并重新确认服务器证书）"
        } else {
            help = "切回 1080p 默认分辨率（会重新连接并重新确认服务器证书）"
        }
        return Button {
            terminal.toggleActiveRDPResolution(core: core)
        } label: {
            HStack(spacing: LayoutMetrics.spacingXS) {
                Image(systemName: "display")
                Text(targetLabel)
            }
            .font(.system(size: LayoutMetrics.fontSizeSecondary, weight: .medium))
            .foregroundStyle(theme.tabInactiveForeground.color)
            .padding(.horizontal, LayoutMetrics.spacingXS)
            .frame(height: LayoutMetrics.minHitTarget)
            .contentShape(Rectangle())
        }
        .buttonStyle(.plain)
        .disabled(!core.isConnected || !focused || !pane.canSwitchRDPResolution)
        .help(help)
    }

    private func splitButton(
        symbol: String,
        help: String,
        requiresSplittable: Bool = false,
        action: @escaping () -> Void
    ) -> some View {
        Button(action: action) {
            Image(systemName: symbol)
                .font(.system(size: LayoutMetrics.fontSizeSecondary, weight: .medium))
                .foregroundStyle(theme.tabInactiveForeground.color)
                .frame(width: LayoutMetrics.minHitTarget, height: LayoutMetrics.minHitTarget)
                .contentShape(Rectangle())
        }
        .buttonStyle(.plain)
        .disabled(
            !core.isConnected
                || terminal.selectedTab == nil
                || (requiresSplittable && !terminal.canSplitActivePane)
        )
        .help(help)
    }

    private func splitActivePane(_ axis: TerminalSplitAxis) {
        guard core.isConnected else { return }
        _ = terminal.splitActivePane(axis: axis, core: core)
    }

    /// 关闭单个分屏窗格前确认：活动会话必须确认；已退出/失败窗格可直接关闭。
    private func requestClosePane(_ pane: TerminalPane, in tab: TerminalTab) {
        guard tab.panes.count > 1 else { return }
        if pane.isActive {
            let alert = NSAlert()
            alert.alertStyle = .warning
            alert.messageText = "关闭分屏窗格？"
            let kindText: String
            switch pane.kind {
            case .local:
                kindText = "本地终端会话"
            case .ssh:
                kindText = "SSH 会话"
            case .serial:
                kindText = "串口会话"
            case .rdp:
                kindText = "RDP 会话"
            case .telnet:
                kindText = "Telnet 会话（明文）"
            case .vnc:
                kindText = "VNC 会话（SSH 隧道）"
            }
            alert.informativeText = "“\(pane.title)”的\(kindText)仍在运行。关闭该窗格将终止该会话，其他分屏不受影响。"
            alert.addButton(withTitle: "关闭")
            alert.addButton(withTitle: "取消")
            guard alert.runModal() == .alertFirstButtonReturn else {
                return
            }
        }
        Task { @MainActor in
            await terminal.closePane(tabID: tab.id, paneID: pane.id)
        }
    }

    /// 关闭标签前确认：活动会话（启动/连接/运行中）必须确认；已退出或失败可直接关闭。
    private func requestClose(_ tab: TerminalTab) {
        if tab.isActive {
            let alert = NSAlert()
            alert.alertStyle = .warning
            alert.messageText = "关闭会话标签？"
            if tab.panes.count > 1 {
                let activeCount = tab.panes.filter(\.isActive).count
                alert.informativeText = "“\(tab.title)”包含 \(tab.panes.count) 个分屏窗格，其中 \(activeCount) 个仍在运行。关闭标签将终止这些会话。"
            } else {
                let kindText: String
                switch tab.kind {
                case .local:
                    kindText = "本地终端会话"
                case .ssh:
                    kindText = "SSH 会话"
                case .serial:
                    kindText = "串口会话"
                case .rdp:
                    kindText = "RDP 会话"
                case .telnet:
                    kindText = "Telnet 会话（明文）"
                case .vnc:
                    kindText = "VNC 会话（SSH 隧道）"
                }
                alert.informativeText = "“\(tab.title)”仍在运行。关闭标签将终止该\(kindText)。"
            }
            alert.addButton(withTitle: "关闭")
            alert.addButton(withTitle: "取消")
            guard alert.runModal() == .alertFirstButtonReturn else {
                return
            }
        }
        Task { @MainActor in
            await terminal.closeTab(tab.id)
        }
    }

    private func focusSelectedTabSoon() {
        Task { @MainActor in
            try? await Task.sleep(for: .milliseconds(80))
            guard let tab = terminal.selectedTab, let pane = tab.activePane else { return }
            tab.syncSizesFromSurfaces()
            pane.focusInput()
        }
    }

    // MARK: - 内容

    /// 从设置解析终端渲染配置：字体族/字号/粗细/中文回退 → 字体；
    /// 光标、闪烁、内边距、背景透明度、回滚行数、响铃与剪贴板行为即时生效。
    private var terminalConfiguration: TerminalViewConfiguration {
        let appearance = settings.settings.appearance
        let terminalSettings = settings.settings.terminal
        let resolved = TerminalFontResolver.resolve(appearance)
        return TerminalViewConfiguration(
            font: resolved.font,
            backgroundOpacity: appearance.backgroundOpacity,
            cursorStyle: appearance.terminalCursorStyle,
            cursorBlinks: appearance.terminalCursorBlinks,
            scrollbackLines: terminalSettings.scrollbackLines,
            bellEnabled: terminalSettings.bellEnabled,
            copyClearsSelection: terminalSettings.copyClearsSelection,
            confirmMultiLinePaste: terminalSettings.confirmMultiLinePaste
        )
    }

    @ViewBuilder
    private var content: some View {
        if core.isConnected {
            if terminal.hasTabs {
                ZStack {
                    // 每个标签保持独立的 SwiftTerm NSView；后台标签保留画面与缓冲、
                    // 暂停绘制（AppKit 视图隐藏且跳过 draw）但继续接收内核输出，
                    // 切回标签时立即重绘最后一帧状态。
                    ForEach(terminal.tabs) { tab in
                        TerminalTabContentView(
                            tab: tab,
                            isActiveTab: tab.id == activeTabID,
                            configuration: terminalConfiguration,
                            onClosePane: { pane in
                                requestClosePane(pane, in: tab)
                            },
                            onCloseTab: {
                                requestClose(tab)
                            }
                        )
                        .opacity(tab.id == activeTabID ? 1 : 0)
                        .allowsHitTesting(tab.id == activeTabID)
                        .accessibilityHidden(tab.id != activeTabID)
                    }
                }
                .frame(maxWidth: .infinity, maxHeight: .infinity)
                .background(theme.windowBackground.color)
            } else {
                emptyWorkspace
            }
        } else {
            VStack(spacing: LayoutMetrics.spacingS) {
                Text(verbatim: "Dockmoor")
                    .font(.system(size: 22, weight: .medium))
                    .foregroundStyle(theme.textPrimary.color)
                Text(verbatim: placeholderText)
                    .font(.system(size: LayoutMetrics.fontSizeSecondary))
                    .foregroundStyle(theme.textSecondary.color)
                    .multilineTextAlignment(.center)
            }
            .padding(LayoutMetrics.spacingL)
            .frame(maxWidth: .infinity, maxHeight: .infinity)
        }
    }

    private var emptyWorkspace: some View {
        VStack(spacing: LayoutMetrics.spacingS) {
            Text(verbatim: "没有打开的会话")
                .font(.system(size: LayoutMetrics.fontSizeGroupTitle, weight: .medium))
                .foregroundStyle(theme.textPrimary.color)
            Text(verbatim: "在左侧双击主机发起 SSH 连接，通过主机菜单选择 RDP / Telnet，或新建本地终端、打开串口会话。")
                .font(.system(size: LayoutMetrics.fontSizeSecondary))
                .foregroundStyle(theme.textSecondary.color)
                .multilineTextAlignment(.center)
            HStack(spacing: LayoutMetrics.spacingS) {
                Button {
                    _ = terminal.openLocalTab(core: core)
                } label: {
                    Text(verbatim: "新建本地终端")
                        .font(.system(size: LayoutMetrics.fontSizeSecondary))
                        .foregroundStyle(theme.buttonForeground.color)
                        .padding(.horizontal, LayoutMetrics.spacingS)
                        .frame(height: LayoutMetrics.controlHeight)
                        .background(
                            theme.buttonBackground.color,
                            in: RoundedRectangle(cornerRadius: LayoutMetrics.cornerRadius)
                        )
                }
                .buttonStyle(.plain)

                Button {
                    terminal.openSerialSheet(core: core)
                } label: {
                    Text(verbatim: "打开串口会话")
                        .font(.system(size: LayoutMetrics.fontSizeSecondary))
                        .foregroundStyle(theme.buttonForeground.color)
                        .padding(.horizontal, LayoutMetrics.spacingS)
                        .frame(height: LayoutMetrics.controlHeight)
                        .background(
                            theme.buttonBackground.color,
                            in: RoundedRectangle(cornerRadius: LayoutMetrics.cornerRadius)
                        )
                }
                .buttonStyle(.plain)
                .disabled(!core.isConnected)
                .opacity(core.isConnected ? 1 : 0.45)
            }
        }
        .padding(LayoutMetrics.spacingL)
        .frame(maxWidth: .infinity, maxHeight: .infinity)
    }

    private var placeholderText: String {
        switch core.state {
        case .failed(let message):
            return "内核不可用：\(message)"
        case .stopping:
            return "正在关闭内核…"
        default:
            return "正在准备本地终端…"
        }
    }
}

/// 标签项：状态圆点 + 标题 + 关闭按钮；活动标签使用活动背景与顶部 1px 活动边。
private struct SessionTabItemView: View {
    let tab: TerminalTab
    let selected: Bool
    let horizontalPadding: CGFloat
    let onSelect: () -> Void
    let onClose: () -> Void

    @Environment(\.theme) private var theme

    private var stateColor: ThemeColor {
        switch tab.state {
        case .idle:
            return theme.textDisabled
        case .starting, .connecting:
            return theme.warning
        case .connected:
            return theme.success
        case .exited:
            return theme.warning
        case .failed:
            return theme.error
        }
    }

    private var stateHelp: String {
        switch tab.state {
        case .idle:
            return "尚未启动"
        case .starting:
            return "正在启动"
        case .connecting:
            return "正在连接"
        case .connected:
            return "已连接"
        case .exited(let code):
            return "已退出（退出码 \(code)）"
        case .failed(let message):
            return "失败：\(message)"
        }
    }

    var body: some View {
        HStack(spacing: LayoutMetrics.spacingXS) {
            Circle()
                .fill(stateColor.color)
                .frame(width: 6, height: 6)
            Text(verbatim: tab.title)
                .font(.system(size: LayoutMetrics.fontSizeBody))
                .foregroundStyle(
                    (selected ? theme.tabActiveForeground : theme.tabInactiveForeground).color
                )
                .lineLimit(1)
            Button(action: onClose) {
                Image(systemName: "xmark")
                    .font(.system(size: 10, weight: .medium))
                    .foregroundStyle(theme.tabInactiveForeground.color)
                    .frame(width: LayoutMetrics.minHitTarget, height: LayoutMetrics.minHitTarget)
                    .contentShape(Rectangle())
            }
            .buttonStyle(.plain)
            .help("关闭标签")
        }
        .padding(.horizontal, horizontalPadding)
        .frame(height: LayoutMetrics.tabBarHeight)
        .background(selected ? theme.tabActiveBackground.color : Color.clear)
        .overlay(alignment: .top) {
            if selected {
                Rectangle()
                    .fill(theme.tabActiveTopBorder.color)
                    .frame(height: LayoutMetrics.structureLineWidth)
            }
        }
        .contentShape(Rectangle())
        .onTapGesture(perform: onSelect)
        .help("\(tab.title) · \(stateHelp)")
    }
}

