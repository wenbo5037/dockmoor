import AppKit
import DockmoorRPC
import DockmoorTerminal
import DockmoorUI
import SwiftUI

/// Dockmoor（泊坞）· 远程连接工作台。
///
/// 阶段 C6：主窗口按设置即时应用主题与终端配置；左侧从 Go 内核主机库加载主机列表，
/// 双击主机在独立标签中发起 SSH 会话（预检、主机指纹确认、ControlMaster 复用均由内核完成）。
///
/// 注意：当前环境只有 Command Line Tools，Swift 工具链缺少 SwiftUIMacros 插件，
/// `@State` 等 SwiftUI 宏不可用；应用级状态由常驻的 AppDelegate 持有。
@main
struct DockmoorApp: App {
    @NSApplicationDelegateAdaptor(AppDelegate.self) private var appDelegate

    var body: some Scene {
        WindowGroup("Dockmoor") {
            WorkspaceRootView()
                .environment(appDelegate.core)
                .environment(appDelegate.hosts)
                .environment(appDelegate.terminal)
                .environment(appDelegate.forwards)
                .environment(appDelegate.sftp)
                .environment(appDelegate.rightPanel)
                .environment(appDelegate.settings)
                .environment(appDelegate.themeCatalog)
                .environment(appDelegate.settingsUI)
                .environment(appDelegate.layout)
                .environment(appDelegate.chrome)
                .environment(appDelegate.connectionPicker)
                .task { @MainActor in
                    await appDelegate.core.startIfNeeded()
                    if appDelegate.core.isConnected {
                        await appDelegate.hosts.loadIfNeeded(core: appDelegate.core)
                        await appDelegate.terminal.startIfNeeded(core: appDelegate.core)
                        await appDelegate.forwards.startIfNeeded(core: appDelegate.core)
                        await appDelegate.sftp.startIfNeeded(core: appDelegate.core)
                    }
                }
        }
        .defaultSize(
            width: LayoutMetrics.windowDefaultWidth,
            height: LayoutMetrics.windowDefaultHeight
        )
        .commands {
            DockmoorCommands(app: appDelegate)
        }

        Settings {
            SettingsRootView()
                .environment(appDelegate.settings)
                .environment(appDelegate.themeCatalog)
                .environment(appDelegate.settingsUI)
        }
    }
}

/// 主窗口根视图：把设置里选择的主题（内置或自定义）注入整个 SwiftUI 视图树。
private struct WorkspaceRootView: View {
    @Environment(SettingsStore.self) private var settings
    @Environment(ThemeCatalog.self) private var catalog

    var body: some View {
        DockmoorWorkspaceView()
            .theme(catalog.theme(named: settings.settings.appearance.themeName))
    }
}

private struct DockmoorWorkspaceView: View {
    @Environment(CoreService.self) private var core
    @Environment(HostListController.self) private var hosts
    @Environment(TerminalSessionController.self) private var terminal
    @Environment(PortForwardController.self) private var forwards
    @Environment(SFTPController.self) private var sftp
    @Environment(RightPanelState.self) private var rightPanel
    @Environment(SettingsStore.self) private var settings
    @Environment(WorkspaceLayout.self) private var layout
    @Environment(WorkspaceChromeState.self) private var chrome
    @Environment(HostConnectionPickerState.self) private var connectionPicker
    @Environment(\.theme) private var theme
    @Environment(\.openSettings) private var openSettings

    var body: some View {
        ZStack {
            theme.windowBackground.color
                .ignoresSafeArea()

            VStack(spacing: 0) {
                toolbar
                Rectangle()
                    .fill(theme.panelBorder.color.opacity(0.55))
                    .frame(height: LayoutMetrics.structureLineWidth)
                workspaceBody
                Rectangle()
                    .fill(theme.statusBarBorder.color)
                    .frame(height: LayoutMetrics.structureLineWidth)
                statusBar
            }
        }
        .frame(
            minWidth: LayoutMetrics.windowMinWidth,
            minHeight: LayoutMetrics.windowMinContentHeight
        )
        .preferredColorScheme(.dark)
        .sheet(isPresented: serialSheetBinding) {
            SerialSessionSheet()
                .environment(core)
                .environment(terminal)
                .theme(theme)
        }
        .sheet(isPresented: telnetSheetBinding) {
            TelnetConnectSheet()
                .environment(core)
                .environment(terminal)
                .theme(theme)
        }
        .sheet(isPresented: vncSheetBinding) {
            VNCConnectSheet()
                .environment(core)
                .environment(terminal)
                .theme(theme)
        }
        .sheet(item: connectionPickerBinding, onDismiss: launchPendingConnection) { host in
            HostConnectionPickerSheet(
                host: host,
                onChoose: { action in
                    connectionPicker.choose(action)
                },
                onCancel: {
                    connectionPicker.cancel()
                }
            )
            .environment(core)
            .theme(theme)
        }
        .onChange(of: settings.settings.appearance.sidebarWidth) { _, newWidth in
            layout.setSidebarWidth(CGFloat(newWidth))
        }
        .onChange(of: settings.settings.appearance.rightPanelWidth) { _, newWidth in
            layout.setRightPanelWidth(CGFloat(newWidth))
        }
    }

    private var connectionPickerBinding: Binding<RPCHost?> {
        Binding(
            get: { connectionPicker.host },
            set: { newValue in
                if newValue == nil {
                    connectionPicker.cancel()
                } else {
                    connectionPicker.host = newValue
                }
            }
        )
    }

    private func launchPendingConnection() {
        guard let pending = connectionPicker.takePending() else { return }
        HostConnectionLauncher.launch(
            pending.action,
            host: pending.host,
            core: core,
            terminal: terminal,
            layout: layout,
            rightPanel: rightPanel,
            sftp: sftp,
            forwards: forwards
        )
    }

    // MARK: - 顶部工具栏（高 44）

    private var toolbar: some View {
        HStack(spacing: LayoutMetrics.spacingS) {
            Text(verbatim: "Dockmoor")
                .font(.system(size: 16, weight: .semibold))
                .foregroundStyle(theme.titleBarForeground.color)
            Rectangle()
                .fill(theme.sidebarBorder.color.opacity(0.6))
                .frame(
                    width: LayoutMetrics.structureLineWidth,
                    height: LayoutMetrics.spacingM
                )
            Text(verbatim: "远程连接工作台")
                .font(.system(size: LayoutMetrics.fontSizeSecondary))
                .foregroundStyle(theme.textSecondary.color)
                .lineLimit(1)

            Rectangle()
                .fill(theme.sidebarBorder.color.opacity(0.35))
                .frame(
                    width: LayoutMetrics.structureLineWidth,
                    height: LayoutMetrics.spacingM
                )

            newConnectionMenu

            Spacer(minLength: LayoutMetrics.spacingM)

            Button {
                layout.toggleRightPanel()
            } label: {
                WorkspaceButtonLabel(
                    title: layout.isRightPanelVisible ? "隐藏面板" : "显示面板",
                    systemImage: "sidebar.right",
                    kind: .secondary,
                    theme: theme
                )
            }
            .buttonStyle(WorkspaceButtonStyle())
            .help(layout.isRightPanelVisible ? "隐藏右侧面板（⌘⇧B）" : "显示右侧面板（⌘⇧B）")

            Button {
                openSettings()
            } label: {
                WorkspaceButtonLabel(
                    title: "设置",
                    systemImage: "gearshape",
                    kind: .secondary,
                    theme: theme
                )
            }
            .buttonStyle(WorkspaceButtonStyle())
            .help("打开 Dockmoor 设置（⌘,）")
        }
        .padding(.horizontal, LayoutMetrics.spacingM)
        .frame(height: LayoutMetrics.toolbarHeight)
        .background(theme.titleBarBackground.color)
    }

    private var newConnectionMenu: some View {
        Button {
            chrome.isNewConnectionMenuPresented.toggle()
        } label: {
            WorkspaceButtonLabel(
                title: "新建连接",
                systemImage: "plus",
                kind: .primary,
                theme: theme
            )
        }
        .buttonStyle(WorkspaceButtonStyle())
        .disabled(!core.isConnected)
        .help("新建主机、本地终端或串口会话")
        .popover(isPresented: newConnectionMenuBinding, arrowEdge: .bottom) {
            newConnectionPopover
                .theme(theme)
        }
    }

    private var newConnectionMenuBinding: Binding<Bool> {
        Binding(
            get: { chrome.isNewConnectionMenuPresented },
            set: { chrome.isNewConnectionMenuPresented = $0 }
        )
    }

    private var newConnectionPopover: some View {
        VStack(alignment: .leading, spacing: 4) {
            popoverRow(
                title: "新建主机…",
                systemImage: "plus.rectangle.on.folder",
                shortcut: "⌘N"
            ) {
                chrome.isNewConnectionMenuPresented = false
                hosts.beginCreateHost()
            }

            popoverRow(
                title: "新建本地终端",
                systemImage: "terminal",
                shortcut: "⌘T"
            ) {
                chrome.isNewConnectionMenuPresented = false
                _ = terminal.openLocalTab(core: core)
            }

            popoverRow(
                title: "打开串口会话…",
                systemImage: "cable.connector",
                shortcut: "⌘⇧T"
            ) {
                chrome.isNewConnectionMenuPresented = false
                terminal.openSerialSheet(core: core)
            }
        }
        .padding(8)
        .frame(width: 244, alignment: .leading)
        .background(theme.overlayBackground.color)
    }

    private func popoverRow(
        title: String,
        systemImage: String,
        shortcut: String,
        action: @escaping () -> Void
    ) -> some View {
        Button(action: action) {
            HStack(spacing: LayoutMetrics.spacingXS) {
                Image(systemName: systemImage)
                    .font(.system(size: 12, weight: .medium))
                    .foregroundStyle(theme.textSecondary.color)
                    .frame(width: 18)
                Text(verbatim: title)
                    .font(.system(size: LayoutMetrics.fontSizeBody))
                    .foregroundStyle(theme.textPrimary.color)
                Spacer(minLength: LayoutMetrics.spacingS)
                Text(verbatim: shortcut)
                    .font(.system(size: 11, design: .monospaced))
                    .foregroundStyle(theme.textDisabled.color)
            }
            .padding(.horizontal, LayoutMetrics.spacingXS)
            .frame(height: 30)
            .contentShape(Rectangle())
        }
        .buttonStyle(ChromeMenuItemButtonStyle(theme: theme))
    }

    // MARK: - 主体：侧边栏 | 主列 | 右侧面板

    private var workspaceBody: some View {
        HStack(spacing: 0) {
            HostSidebarView()
                .frame(width: layout.sidebarWidth)

            MainColumnView()
                .frame(maxWidth: .infinity, maxHeight: .infinity)

            if layout.isRightPanelVisible {
                RightPanelView()
                    .frame(width: layout.rightPanelWidth)
            }
        }
        .frame(maxWidth: .infinity, maxHeight: .infinity)
        .overlay(alignment: .topLeading) {
            // 9px 命中区、居中绘制 1px 结构线，正好压在侧边栏右边界上。
            StructureResizeHandle(
                color: theme.sidebarBorder,
                onDrag: { deltaX in
                    layout.resizeSidebar(by: deltaX)
                },
                onEnd: {
                    settings.updateAppearance { appearance in
                        appearance.sidebarWidth = Double(layout.sidebarWidth)
                    }
                }
            )
            .frame(width: LayoutMetrics.resizeHandleHitWidth)
            .frame(maxHeight: .infinity)
            .offset(x: layout.sidebarWidth - LayoutMetrics.resizeHandleHitWidth / 2)
        }
        .overlay(alignment: .topTrailing) {
            if layout.isRightPanelVisible {
                // 右侧面板分隔条：向左拖动增大面板宽度，向右拖动收窄。
                StructureResizeHandle(
                    color: theme.panelBorder,
                    onDrag: { deltaX in
                        layout.resizeRightPanel(by: deltaX)
                    },
                    onEnd: {
                        settings.updateAppearance { appearance in
                            appearance.rightPanelWidth = Double(layout.rightPanelWidth)
                        }
                    }
                )
                .frame(width: LayoutMetrics.resizeHandleHitWidth)
                .frame(maxHeight: .infinity)
                .offset(x: -layout.rightPanelWidth + LayoutMetrics.resizeHandleHitWidth / 2)
            }
        }
    }

    // MARK: - 状态栏（高 24）

    private var statusBar: some View {
        HStack(spacing: LayoutMetrics.spacingS) {
            statusItem(
                text: coreStatusText,
                color: coreStatusColor,
                help: coreStatusDetail
            )
            Spacer(minLength: LayoutMetrics.spacingM)
            if let text = sftpStatusText {
                statusItem(text: text, color: theme.success, help: "SFTP 会话状态")
            }
            if let text = forwardStatusText {
                statusItem(text: text, color: forwardStatusColor, help: "端口转发状态")
            }
            if let text = terminalStatusText {
                statusItem(
                    text: text,
                    color: terminalStatusColor,
                    help: terminalStatusDetail ?? text
                )
            }
        }
        .padding(.horizontal, LayoutMetrics.spacingS)
        .frame(height: LayoutMetrics.statusBarHeight)
        .background(theme.statusBarBackground.color)
    }

    private func statusItem(
        text: String,
        color: ThemeColor,
        help: String
    ) -> some View {
        HStack(spacing: LayoutMetrics.spacingXS) {
            Circle()
                .fill(color.color)
                .frame(width: 7, height: 7)
            Text(verbatim: text)
                .font(.system(size: LayoutMetrics.fontSizeSecondary))
                .foregroundStyle(theme.statusBarForeground.color)
                .lineLimit(1)
        }
        .help(help)
    }

    // MARK: - 状态文字

    private var coreStatusText: String {
        switch core.state {
        case .idle, .launching:
            return "正在启动内核…"
        case .waitingForSocket:
            return "等待内核就绪…"
        case .handshaking:
            return "正在与内核握手…"
        case .connected:
            return "内核已连接"
        case .failed:
            return "内核不可用"
        case .stopping:
            return "正在关闭内核…"
        }
    }

    private var coreStatusDetail: String {
        switch core.state {
        case .connected(let info):
            let suffix = info.attachedToExisting ? "（已有实例）" : ""
            return "dockmoord \(info.coreVersion) · \(info.platform) · PID \(info.pid)\(suffix) · 主题 \(theme.name)"
        case .failed(let message):
            return "内核不可用：\(message)"
        default:
            return coreStatusText
        }
    }

    private var coreStatusColor: ThemeColor {
        switch core.state {
        case .idle, .launching, .waitingForSocket, .handshaking, .stopping:
            return theme.warning
        case .connected:
            return theme.success
        case .failed:
            return theme.error
        }
    }

    private var sftpStatusText: String? {
        guard let session = sftp.session else { return nil }
        var text: String
        if let listing = sftp.listing {
            text = "SFTP \(session.target) · \(listing.entries.count) 项"
        } else {
            text = "SFTP \(session.target)"
        }
        if sftp.runningTransferCount > 0 {
            text += " · 传输中 \(sftp.runningTransferCount)"
        }
        return text
    }

    private var forwardStatusText: String? {
        guard !forwards.forwardings.isEmpty else { return nil }
        if forwards.failedCount > 0 {
            return "转发 \(forwards.activeCount) 运行 · \(forwards.failedCount) 已停止"
        }
        return "转发 \(forwards.activeCount) 运行"
    }

    private var forwardStatusColor: ThemeColor {
        if forwards.failedCount > 0 {
            return theme.warning
        }
        return forwards.activeCount > 0 ? theme.success : theme.textSecondary
    }

    /// 串口会话面板的展示绑定（无 @State 宏，由 TerminalSessionController 持有状态）。
    private var serialSheetBinding: Binding<Bool> {
        Binding(
            get: { terminal.isSerialSheetPresented },
            set: { newValue in
                if !newValue {
                    terminal.dismissSerialSheet()
                }
            }
        )
    }

    /// Telnet 明文风险确认面板的展示绑定（无 @State 宏，由 TerminalSessionController 持有状态）。
    private var telnetSheetBinding: Binding<Bool> {
        Binding(
            get: { terminal.isTelnetSheetPresented },
            set: { newValue in
                if !newValue {
                    terminal.dismissTelnetSheet()
                }
            }
        )
    }

    /// VNC 连接面板的展示绑定（无 @State 宏，由 TerminalSessionController 持有状态）。
    private var vncSheetBinding: Binding<Bool> {
        Binding(
            get: { terminal.isVNCSheetPresented },
            set: { newValue in
                if !newValue {
                    terminal.dismissVNCSheet()
                }
            }
        )
    }

    /// 状态栏只显示当前会话的一句话摘要；sessionId / PID / 完整错误放进 tooltip。
    private var terminalStatusText: String? {
        guard let tab = terminal.selectedTab else { return nil }
        let prefix = tab.title
        switch tab.state {
        case .idle:
            return nil
        case .starting:
            return tab.kind.isSerial ? "\(prefix) · 正在打开串口" : "\(prefix) · 正在启动"
        case .connecting:
            if tab.kind.isRDP {
                return "\(prefix) · 正在连接 RDP"
            }
            if tab.kind.isTelnet {
                return "\(prefix) · 正在连接 Telnet（明文）"
            }
            if tab.kind.isVNC {
                return "\(prefix) · 正在连接 VNC"
            }
            return "\(prefix) · 正在连接"
        case .connected:
            if tab.kind.isSerial {
                return "\(prefix) · 串口已打开"
            }
            if tab.kind.isRDP {
                let resolution = tab.activePane?.rdpResolution.label ?? RDPResolution.hd.label
                return "\(prefix) · RDP 已连接（\(resolution)）"
            }
            if tab.kind.isTelnet {
                return "\(prefix) · Telnet 已连接（明文）"
            }
            if tab.kind.isVNC {
                return "\(prefix) · VNC 已连接（SSH 隧道）"
            }
            return "\(prefix) · 已连接"
        case .exited(let code):
            if tab.kind.isSerial {
                return "\(prefix) · 串口已关闭（\(code)）"
            }
            if tab.kind.isRDP {
                return "\(prefix) · RDP 已结束（\(code)）"
            }
            if tab.kind.isTelnet {
                return "\(prefix) · Telnet 已结束（\(code)）"
            }
            if tab.kind.isVNC {
                return "\(prefix) · VNC 已结束（\(code)）"
            }
            return "\(prefix) · 已退出（\(code)）"
        case .failed:
            if tab.kind.isSerial {
                return "\(prefix) · 串口打开失败"
            }
            return "\(prefix) · 连接失败"
        }
    }

    private var terminalStatusDetail: String? {
        guard let tab = terminal.selectedTab else { return nil }
        let prefix = tab.title
        let isSerial = tab.kind.isSerial
        let isRDP = tab.kind.isRDP
        let isTelnet = tab.kind.isTelnet
        let isVNC = tab.kind.isVNC
        switch tab.state {
        case .idle:
            return nil
        case .starting:
            return isSerial ? "\(prefix) · 正在打开串口…" : "\(prefix) · 正在启动…"
        case .connecting:
            if isRDP {
                return "\(prefix) · 正在连接 RDP…"
            }
            if isTelnet {
                return "\(prefix) · 正在连接 Telnet（明文）…"
            }
            if isVNC {
                return "\(prefix) · 正在通过 SSH 隧道连接 VNC…"
            }
            return "\(prefix) · 正在连接…"
        case .connected(let sessionID, let pid):
            if isSerial {
                return "\(prefix) · 串口已打开 · \(sessionID)"
            }
            if isRDP {
                let resolution = tab.activePane?.rdpResolution.label ?? RDPResolution.hd.label
                return "\(prefix) · RDP 已连接（\(resolution)）· \(sessionID) · PID \(pid)"
            }
            if isTelnet {
                return "\(prefix) · Telnet 已连接（明文）· \(sessionID)"
            }
            if isVNC {
                return "\(prefix) · VNC 已连接（SSH 隧道）· \(sessionID) · PID \(pid)"
            }
            return "\(prefix) · 已连接 · \(sessionID) · PID \(pid)"
        case .exited(let code):
            return "\(prefix) · 会话已结束（退出码 \(code)）"
        case .failed(let message):
            return "\(prefix) · 连接失败：\(message)"
        }
    }

    private var terminalStatusColor: ThemeColor {
        guard let tab = terminal.selectedTab else { return theme.textSecondary }
        switch tab.state {
        case .idle:
            return theme.textSecondary
        case .starting, .connecting:
            return theme.warning
        case .connected:
            return tab.kind.isTelnet ? theme.warning : theme.success
        case .exited:
            return theme.warning
        case .failed:
            return theme.error
        }
    }
}