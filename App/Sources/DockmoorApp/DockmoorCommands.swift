import SwiftUI

/// 菜单栏命令与快捷键：把主窗口的主操作从零散按钮提升为可发现的全局动作。
struct DockmoorCommands: Commands {
    let app: AppDelegate

    var body: some Commands {
        CommandGroup(replacing: .newItem) {
            Button("新建主机…") {
                Task { @MainActor in
                    guard app.core.isConnected else { return }
                    app.hosts.beginCreateHost()
                }
            }
            .keyboardShortcut("n", modifiers: .command)

            Button("新建本地终端") {
                Task { @MainActor in
                    guard app.core.isConnected else { return }
                    _ = app.terminal.openLocalTab(core: app.core)
                }
            }
            .keyboardShortcut("t", modifiers: .command)

            Button("打开串口会话…") {
                Task { @MainActor in
                    guard app.core.isConnected else { return }
                    app.terminal.openSerialSheet(core: app.core)
                }
            }
            .keyboardShortcut("t", modifiers: [.command, .shift])
        }

        CommandMenu("连接") {
            Button("连接所选主机（SSH）") {
                Task { @MainActor in
                    guard app.core.isConnected, let host = app.hosts.selectedHost else { return }
                    _ = app.terminal.openSSH(host: host, core: app.core)
                }
            }
            .keyboardShortcut(.return, modifiers: .command)

            Divider()

            Button("打开 SFTP 面板") {
                Task { @MainActor in
                    app.layout.isRightPanelVisible = true
                    app.rightPanel.mode = .files
                }
            }
            .keyboardShortcut("f", modifiers: [.command, .shift])

            Button("打开端口转发面板") {
                Task { @MainActor in
                    app.layout.isRightPanelVisible = true
                    app.rightPanel.mode = .forwards
                }
            }

            Button("新增端口转发…") {
                Task { @MainActor in
                    app.layout.isRightPanelVisible = true
                    app.rightPanel.mode = .forwards
                    app.forwards.beginDraft()
                }
            }
        }

        CommandGroup(after: .sidebar) {
            Button(app.layout.isRightPanelVisible ? "隐藏右侧面板" : "显示右侧面板") {
                Task { @MainActor in
                    app.layout.toggleRightPanel()
                }
            }
            .keyboardShortcut("b", modifiers: [.command, .shift])

            Divider()

            Button("刷新主机列表") {
                Task { @MainActor in
                    await app.hosts.reload(core: app.core)
                }
            }
            .keyboardShortcut("r", modifiers: .command)
        }
    }
}
