import AppKit
import DockmoorUI

/// 应用代理：常驻持有 CoreService、终端会话控制器与窗口布局状态；
/// 退出时先关终端会话再优雅关闭内核。
@MainActor
final class AppDelegate: NSObject, NSApplicationDelegate {
    /// 内核连接与生命周期管理（由 AppDelegate 持有，避免依赖 SwiftUI 的 @State）。
    let core = CoreService()
    /// 主机库列表状态（阶段 C6 起只读加载，双击连接）。
    let hosts = HostListController()
    /// 多标签终端会话与渲染桥接（本地终端 + SSH 会话）。
    let terminal = TerminalSessionController()
    /// SSH 端口转发列表与新增表单状态（C9）。
    let forwards = PortForwardController()
    /// SFTP 会话与目录浏览状态（D1）。
    let sftp = SFTPController()
    /// 右侧面板页签状态（端口转发 / 文件）。
    let rightPanel = RightPanelState()
    /// 本地 JSON 设置（外观与终端两组）。
    let settings: SettingsStore
    /// 主题目录：内置 Dockmoor Aurora + 本机 themes.json 中的自定义主题。
    let themeCatalog: ThemeCatalog
    /// 设置窗口的纯 UI 状态（当前分类、字体搜索、展开状态、提示信息）。
    let settingsUI: SettingsUIState
    /// 主窗口骨架布局状态（侧边栏宽度、右侧面板折叠）。
    let layout: WorkspaceLayout
    /// 主窗口顶部弹出菜单状态（新建连接）。
    let chrome = WorkspaceChromeState()
    /// 主机统一连接选择器状态。
    let connectionPicker = HostConnectionPickerState()
    private var terminationInProgress = false

    override init() {
        let store = SettingsStore(fileURL: CorePaths.settingsURL)
        self.settings = store
        self.themeCatalog = ThemeCatalog(fileURL: CorePaths.themesURL)
        self.settingsUI = SettingsUIState()
        self.layout = WorkspaceLayout(
            sidebarWidth: CGFloat(store.settings.appearance.sidebarWidth),
            rightPanelWidth: CGFloat(store.settings.appearance.rightPanelWidth)
        )
        super.init()
    }

    func applicationShouldTerminate(_ sender: NSApplication) -> NSApplication.TerminateReply {
        guard !terminationInProgress else {
            return .terminateNow
        }
        terminationInProgress = true
        let core = self.core
        let terminal = self.terminal
        let forwards = self.forwards
        let sftp = self.sftp
        Task { @MainActor [weak self] in
            forwards.shutdown()
            await sftp.shutdown()
            await terminal.shutdown()
            await core.shutdown()
            self?.terminationInProgress = false
            sender.reply(toApplicationShouldTerminate: true)
        }
        return .terminateLater
    }
}
