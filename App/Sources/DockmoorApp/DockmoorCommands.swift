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

        CommandMenu("标签页") {
            Button("上一个标签页") {
                Task { @MainActor in app.terminal.selectPreviousTab() }
            }
            .keyboardShortcut("[", modifiers: [.command, .shift])
            .disabled(app.terminal.tabs.count < 2)

            Button("下一个标签页") {
                Task { @MainActor in app.terminal.selectNextTab() }
            }
            .keyboardShortcut("]", modifiers: [.command, .shift])
            .disabled(app.terminal.tabs.count < 2)

            Divider()

            Button("标签页 1") { Task { @MainActor in app.terminal.selectTab(at: 0) } }
                .keyboardShortcut("1", modifiers: .command)
                .disabled(app.terminal.tabs.count < 1)
            Button("标签页 2") { Task { @MainActor in app.terminal.selectTab(at: 1) } }
                .keyboardShortcut("2", modifiers: .command)
                .disabled(app.terminal.tabs.count < 2)
            Button("标签页 3") { Task { @MainActor in app.terminal.selectTab(at: 2) } }
                .keyboardShortcut("3", modifiers: .command)
                .disabled(app.terminal.tabs.count < 3)
            Button("标签页 4") { Task { @MainActor in app.terminal.selectTab(at: 3) } }
                .keyboardShortcut("4", modifiers: .command)
                .disabled(app.terminal.tabs.count < 4)
            Button("标签页 5") { Task { @MainActor in app.terminal.selectTab(at: 4) } }
                .keyboardShortcut("5", modifiers: .command)
                .disabled(app.terminal.tabs.count < 5)
            Button("标签页 6") { Task { @MainActor in app.terminal.selectTab(at: 5) } }
                .keyboardShortcut("6", modifiers: .command)
                .disabled(app.terminal.tabs.count < 6)
            Button("标签页 7") { Task { @MainActor in app.terminal.selectTab(at: 6) } }
                .keyboardShortcut("7", modifiers: .command)
                .disabled(app.terminal.tabs.count < 7)
            Button("标签页 8") { Task { @MainActor in app.terminal.selectTab(at: 7) } }
                .keyboardShortcut("8", modifiers: .command)
                .disabled(app.terminal.tabs.count < 8)
            Button("标签页 9") { Task { @MainActor in app.terminal.selectTab(at: 8) } }
                .keyboardShortcut("9", modifiers: .command)
                .disabled(app.terminal.tabs.count < 9)

            Divider()

            Button("左右分屏") {
                Task { @MainActor in
                    guard app.core.isConnected else { return }
                    _ = app.terminal.splitActivePane(axis: .horizontal, core: app.core)
                }
            }
            .keyboardShortcut("d", modifiers: .command)
            .disabled(!app.core.isConnected || !app.terminal.canSplitActivePane)

            Button("上下分屏") {
                Task { @MainActor in
                    guard app.core.isConnected else { return }
                    _ = app.terminal.splitActivePane(axis: .vertical, core: app.core)
                }
            }
            .keyboardShortcut("d", modifiers: [.command, .shift])
            .disabled(!app.core.isConnected || !app.terminal.canSplitActivePane)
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
