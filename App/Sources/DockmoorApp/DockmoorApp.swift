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
    @Environment(TerminalSessionController.self) private var terminal
    @Environment(PortForwardController.self) private var forwards
    @Environment(SFTPController.self) private var sftp
    @Environment(SettingsStore.self) private var settings
    @Environment(WorkspaceLayout.self) private var layout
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
        .onChange(of: settings.settings.appearance.sidebarWidth) { _, newWidth in
            layout.setSidebarWidth(CGFloat(newWidth))
        }
    }

    // MARK: - 顶部工具栏（高 44）

    private var toolbar: some View {
        HStack(spacing: LayoutMetrics.spacingS) {
            Text(verbatim: "Dockmoor")
                .font(.system(size: LayoutMetrics.fontSizeGroupTitle, weight: .semibold))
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

            Spacer(minLength: LayoutMetrics.spacingM)

            Button {
                terminal.openSerialSheet(core: core)
            } label: {
                Text(verbatim: "串口")
                    .font(.system(size: LayoutMetrics.fontSizeSecondary))
                    .foregroundStyle(theme.buttonForeground.color)
                    .padding(.horizontal, LayoutMetrics.spacingS)
                    .frame(height: LayoutMetrics.toolbarButtonHeight)
                    .background(
                        theme.buttonBackground.color,
                        in: RoundedRectangle(cornerRadius: LayoutMetrics.cornerRadius)
                    )
                    .opacity(core.isConnected ? 1 : 0.45)
            }
            .buttonStyle(.plain)
            .disabled(!core.isConnected)
            .help("打开串口会话…")

            Button {
                openSettings()
            } label: {
                Text(verbatim: "设置")
                    .font(.system(size: LayoutMetrics.fontSizeSecondary))
                    .foregroundStyle(theme.buttonForeground.color)
                    .padding(.horizontal, LayoutMetrics.spacingS)
                    .frame(height: LayoutMetrics.toolbarButtonHeight)
                    .background(
                        theme.buttonBackground.color,
                        in: RoundedRectangle(cornerRadius: LayoutMetrics.cornerRadius)
                    )
            }
            .buttonStyle(.plain)
            .help("打开 Dockmoor 设置")

            Button {
                layout.toggleRightPanel()
            } label: {
                Text(verbatim: layout.isRightPanelVisible ? "隐藏面板" : "显示面板")
                    .font(.system(size: LayoutMetrics.fontSizeSecondary))
                    .foregroundStyle(theme.buttonForeground.color)
                    .padding(.horizontal, LayoutMetrics.spacingS)
                    .frame(height: LayoutMetrics.toolbarButtonHeight)
                    .background(
                        theme.buttonBackground.color,
                        in: RoundedRectangle(cornerRadius: LayoutMetrics.cornerRadius)
                    )
            }
            .buttonStyle(.plain)
            .help("显示或隐藏右侧面板")
        }
        .padding(.horizontal, LayoutMetrics.spacingM)
        .frame(height: LayoutMetrics.toolbarHeight)
        .background(theme.titleBarBackground.color)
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
    }

    // MARK: - 状态栏（高 24）

    private var statusBar: some View {
        HStack(spacing: LayoutMetrics.spacingS) {
            statusItem(text: coreStatusText, color: coreStatusColor)
            Spacer(minLength: LayoutMetrics.spacingM)
            if let text = sftpStatusText {
                statusItem(text: text, color: theme.success)
            }
            if let text = forwardStatusText {
                statusItem(text: text, color: forwardStatusColor)
            }
            if let text = terminalStatusText {
                statusItem(text: text, color: terminalStatusColor)
            }
            Text(verbatim: theme.name)
                .font(.system(size: LayoutMetrics.fontSizeSecondary))
                .foregroundStyle(theme.statusBarForeground.color.opacity(0.85))
                .lineLimit(1)
        }
        .padding(.horizontal, LayoutMetrics.spacingS)
        .frame(height: LayoutMetrics.statusBarHeight)
        .background(theme.statusBarBackground.color)
    }

    private func statusItem(text: String, color: ThemeColor) -> some View {
        HStack(spacing: LayoutMetrics.spacingXS) {
            Circle()
                .fill(color.color)
                .frame(width: 7, height: 7)
            Text(verbatim: text)
                .font(.system(size: LayoutMetrics.fontSizeSecondary))
                .foregroundStyle(theme.statusBarForeground.color)
                .lineLimit(1)
        }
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
        case .connected(let info):
            let suffix = info.attachedToExisting ? "（已有实例）" : ""
            return "内核已连接 · dockmoord \(info.coreVersion) · \(info.platform) · PID \(info.pid)\(suffix)"
        case .failed(let message):
            return "内核不可用：\(message)"
        case .stopping:
            return "正在关闭内核…"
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

    private var terminalStatusText: String? {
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
            if isSerial {
                return "\(prefix) · 串口已关闭（退出码 \(code)）"
            }
            if isRDP {
                return "\(prefix) · RDP 会话已结束（退出码 \(code)）"
            }
            if isTelnet {
                return "\(prefix) · Telnet 会话已结束（退出码 \(code)）"
            }
            if isVNC {
                return "\(prefix) · VNC 会话已结束（退出码 \(code)）"
            }
            return "\(prefix) · 已退出（退出码 \(code)）"
        case .failed(let message):
            if isSerial {
                return "\(prefix) · 串口打开失败：\(message)"
            }
            if isRDP {
                return "\(prefix) · RDP 失败：\(message)"
            }
            if isTelnet {
                return "\(prefix) · Telnet 失败：\(message)"
            }
            if isVNC {
                return "\(prefix) · VNC 失败：\(message)"
            }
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