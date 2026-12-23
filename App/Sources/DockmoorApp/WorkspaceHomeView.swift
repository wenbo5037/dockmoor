import DockmoorRPC
import DockmoorUI
import SwiftUI

/// 无打开会话时的工作台起始页：统一承接新建主机、本地终端、串口、SFTP/转发面板与快捷主机。
struct WorkspaceHomeView: View {
    @Environment(CoreService.self) private var core
    @Environment(HostListController.self) private var hosts
    @Environment(TerminalSessionController.self) private var terminal
    @Environment(RightPanelState.self) private var panel
    @Environment(WorkspaceLayout.self) private var layout
    @Environment(\.theme) private var theme
    @Environment(\.openSettings) private var openSettings

    private let actionColumns = [
        GridItem(.adaptive(minimum: 176), spacing: LayoutMetrics.spacingS)
    ]

    var body: some View {
        ScrollView {
            VStack(alignment: .leading, spacing: LayoutMetrics.spacingL) {
                hero
                quickActions
                hostSection
            }
            .padding(.horizontal, 28)
            .padding(.vertical, LayoutMetrics.spacingL)
            .frame(maxWidth: 860, alignment: .leading)
            .frame(maxWidth: .infinity)
        }
        .background(theme.windowBackground.color)
    }

    // MARK: - 头部

    private var hero: some View {
        HStack(alignment: .center, spacing: LayoutMetrics.spacingM) {
            Image(systemName: "server.rack")
                .font(.system(size: 22, weight: .medium))
                .foregroundStyle(theme.focusBorder.color)
                .frame(width: 48, height: 48)
                .background(
                    theme.focusBorder.color.opacity(0.12),
                    in: RoundedRectangle(cornerRadius: 12)
                )
                .overlay(
                    RoundedRectangle(cornerRadius: 12)
                        .strokeBorder(theme.focusBorder.color.opacity(0.35), lineWidth: LayoutMetrics.borderWidth)
                )

            VStack(alignment: .leading, spacing: 5) {
                Text(verbatim: "开始使用 Dockmoor")
                    .font(.system(size: 22, weight: .semibold))
                    .foregroundStyle(theme.textPrimary.color)
                Text(verbatim: "从主机库选择目标，或新建主机、打开本地终端与串口会话。")
                    .font(.system(size: LayoutMetrics.fontSizeBody))
                    .foregroundStyle(theme.textSecondary.color)
                    .fixedSize(horizontal: false, vertical: true)
            }
        }
    }

    // MARK: - 快速开始

    private var quickActions: some View {
        VStack(alignment: .leading, spacing: LayoutMetrics.spacingS) {
            sectionTitle("快速开始")

            LazyVGrid(columns: actionColumns, alignment: .leading, spacing: LayoutMetrics.spacingS) {
                homeAction(
                    title: "新建主机",
                    detail: "保存 SSH / RDP / VNC 配置与凭据",
                    systemImage: "plus.rectangle.on.folder",
                    accent: theme.focusBorder,
                    help: "新建一台主机（⌘N）"
                ) {
                    hosts.beginCreateHost()
                }

                homeAction(
                    title: "本地终端",
                    detail: "打开本机 shell 会话",
                    systemImage: "terminal",
                    accent: theme.focusBorder,
                    help: "新建本地终端（⌘T）"
                ) {
                    _ = terminal.openLocalTab(core: core)
                }

                homeAction(
                    title: "串口会话",
                    detail: "连接串口设备并选择串口参数",
                    systemImage: "cable.connector",
                    accent: theme.focusBorder,
                    help: "打开串口会话（⌘⇧T）"
                ) {
                    terminal.openSerialSheet(core: core)
                }

                homeAction(
                    title: "SFTP 文件",
                    detail: "浏览远端目录并上传或下载文件",
                    systemImage: "folder",
                    accent: theme.panelBorder,
                    help: "显示右侧文件面板"
                ) {
                    showRightPanel(.files)
                }

                homeAction(
                    title: "端口转发",
                    detail: "管理本地、远程与动态 SOCKS 转发",
                    systemImage: "arrow.left.arrow.right",
                    accent: theme.panelBorder,
                    help: "显示右侧端口转发面板"
                ) {
                    showRightPanel(.forwards)
                }

                homeAction(
                    title: "偏好设置",
                    detail: "调整外观、终端字体与滚动缓冲",
                    systemImage: "slider.horizontal.3",
                    accent: theme.panelBorder,
                    help: "打开 Dockmoor 设置（⌘,）"
                ) {
                    openSettings()
                }
            }
        }
    }

    private func sectionTitle(_ text: String) -> some View {
        Text(verbatim: text)
            .font(.system(size: LayoutMetrics.fontSizeSecondary, weight: .semibold))
            .foregroundStyle(theme.textSecondary.color)
    }

    private func homeAction(
        title: String,
        detail: String,
        systemImage: String,
        accent: ThemeColor,
        help: String,
        action: @escaping () -> Void
    ) -> some View {
        Button(action: action) {
            VStack(alignment: .leading, spacing: LayoutMetrics.spacingXS) {
                HStack(spacing: LayoutMetrics.spacingXS) {
                    Image(systemName: systemImage)
                        .font(.system(size: 14, weight: .medium))
                        .foregroundStyle(accent.color)
                        .frame(width: 28, height: 28)
                        .background(
                            accent.color.opacity(0.12),
                            in: RoundedRectangle(cornerRadius: 7)
                        )
                    Spacer(minLength: 0)
                    Image(systemName: "arrow.up.right")
                        .font(.system(size: 10, weight: .semibold))
                        .foregroundStyle(theme.textDisabled.color)
                }
                Text(verbatim: title)
                    .font(.system(size: LayoutMetrics.fontSizeBody, weight: .semibold))
                    .foregroundStyle(theme.textPrimary.color)
                Text(verbatim: detail)
                    .font(.system(size: LayoutMetrics.fontSizeSecondary))
                    .foregroundStyle(theme.textSecondary.color)
                    .lineLimit(2)
                    .multilineTextAlignment(.leading)
                    .fixedSize(horizontal: false, vertical: true)
            }
            .padding(LayoutMetrics.spacingS)
            .frame(maxWidth: .infinity, minHeight: 104, alignment: .topLeading)
            .background(
                theme.panelBackground.color,
                in: RoundedRectangle(cornerRadius: LayoutMetrics.cornerRadius)
            )
            .overlay(
                RoundedRectangle(cornerRadius: LayoutMetrics.cornerRadius)
                    .strokeBorder(theme.panelBorder.color.opacity(0.45), lineWidth: LayoutMetrics.borderWidth)
            )
            .contentShape(Rectangle())
        }
        .buttonStyle(WorkspaceButtonStyle())
        .disabled(!core.isConnected)
        .help(help)
    }

    // MARK: - 主机快捷入口

    @ViewBuilder
    private var hostSection: some View {
        VStack(alignment: .leading, spacing: LayoutMetrics.spacingS) {
            HStack {
                sectionTitle("主机快捷入口")
                Spacer(minLength: 0)
                if !hosts.hosts.isEmpty {
                    Text(verbatim: "主机库 \(hosts.hosts.count) 台")
                        .font(.system(size: 11))
                        .foregroundStyle(theme.textDisabled.color)
                }
            }

            if let error = hosts.errorMessage, hosts.hosts.isEmpty {
                emptyCard(
                    title: "主机列表加载失败",
                    detail: error,
                    actionTitle: "重试"
                ) {
                    Task { @MainActor in
                        await hosts.reload(core: core)
                    }
                }
            } else if hosts.hosts.isEmpty {
                emptyCard(
                    title: "主机库为空",
                    detail: "新增一台主机后，可在这里一键发起 SSH 连接，或在左侧按协议连接。",
                    actionTitle: "新建主机…"
                ) {
                    hosts.beginCreateHost()
                }
            } else {
                VStack(spacing: 6) {
                    ForEach(suggestedHosts) { host in
                        quickHostRow(host)
                    }
                }
            }
        }
    }

    /// 收藏 → 最近使用 → 其余主机的顺序，去重后最多展示 4 台。
    private var suggestedHosts: [RPCHost] {
        var result: [RPCHost] = []
        var seen = Set<Int64>()
        func append(_ list: [RPCHost]) {
            for host in list where !seen.contains(host.id) {
                seen.insert(host.id)
                result.append(host)
                if result.count >= 4 { return }
            }
        }
        append(hosts.hosts.filter(\.favorite))
        append(
            hosts.hosts
                .filter { !$0.lastUsedAt.isEmpty }
                .sorted { $0.lastUsedAt > $1.lastUsedAt }
        )
        append(hosts.hosts)
        return result
    }

    private func quickHostRow(_ host: RPCHost) -> some View {
        Button {
            hosts.select(host)
            _ = terminal.openSSH(host: host, core: core)
        } label: {
            HStack(spacing: LayoutMetrics.spacingS) {
                Image(systemName: "server.rack")
                    .font(.system(size: 13, weight: .medium))
                    .foregroundStyle(theme.focusBorder.color)
                    .frame(width: 30, height: 30)
                    .background(
                        theme.activityBarBackground.color,
                        in: RoundedRectangle(cornerRadius: 7)
                    )
                VStack(alignment: .leading, spacing: 3) {
                    HStack(spacing: 6) {
                        Text(verbatim: host.name)
                            .font(.system(size: LayoutMetrics.fontSizeBody, weight: .medium))
                            .foregroundStyle(theme.textPrimary.color)
                            .lineLimit(1)
                        if host.favorite {
                            Image(systemName: "star.fill")
                                .font(.system(size: 9))
                                .foregroundStyle(theme.focusBorder.color)
                        }
                    }
                    Text(verbatim: hostSummary(host))
                        .font(.system(size: LayoutMetrics.fontSizeSecondary))
                        .foregroundStyle(theme.textSecondary.color)
                        .lineLimit(1)
                }
                Spacer(minLength: 0)
                Text(verbatim: "SSH")
                    .font(.system(size: 10, weight: .semibold, design: .monospaced))
                    .foregroundStyle(theme.textSecondary.color)
                    .padding(.horizontal, 6)
                    .frame(height: 20)
                    .background(theme.badgeBackground.color, in: Capsule())
                Image(systemName: "chevron.right")
                    .font(.system(size: 10, weight: .semibold))
                    .foregroundStyle(theme.textDisabled.color)
            }
            .padding(.horizontal, LayoutMetrics.spacingS)
            .frame(minHeight: 48)
            .background(
                theme.panelBackground.color,
                in: RoundedRectangle(cornerRadius: LayoutMetrics.cornerRadius)
            )
            .overlay(
                RoundedRectangle(cornerRadius: LayoutMetrics.cornerRadius)
                    .strokeBorder(theme.panelBorder.color.opacity(0.35), lineWidth: LayoutMetrics.borderWidth)
            )
            .contentShape(Rectangle())
        }
        .buttonStyle(WorkspaceButtonStyle())
        .help("通过 SSH 连接 \(host.name)")
    }

    private func hostSummary(_ host: RPCHost) -> String {
        let portSuffix = host.port == 22 ? "" : ":\(host.port)"
        let address = host.hostname + portSuffix
        if host.username.isEmpty {
            return address
        }
        return "\(host.username)@\(address)"
    }

    private func emptyCard(
        title: String,
        detail: String,
        actionTitle: String,
        action: @escaping () -> Void
    ) -> some View {
        HStack(alignment: .center, spacing: LayoutMetrics.spacingM) {
            VStack(alignment: .leading, spacing: 5) {
                Text(verbatim: title)
                    .font(.system(size: LayoutMetrics.fontSizeBody, weight: .semibold))
                    .foregroundStyle(theme.textPrimary.color)
                Text(verbatim: detail)
                    .font(.system(size: LayoutMetrics.fontSizeSecondary))
                    .foregroundStyle(theme.textSecondary.color)
                    .fixedSize(horizontal: false, vertical: true)
            }
            Spacer(minLength: 0)
            Button(action: action) {
                WorkspaceButtonLabel(
                    title: actionTitle,
                    systemImage: "plus",
                    kind: .primary,
                    theme: theme
                )
            }
            .buttonStyle(WorkspaceButtonStyle())
            .disabled(!core.isConnected)
        }
        .padding(LayoutMetrics.spacingM)
        .background(
            theme.panelBackground.color,
            in: RoundedRectangle(cornerRadius: LayoutMetrics.cornerRadius)
        )
        .overlay(
            RoundedRectangle(cornerRadius: LayoutMetrics.cornerRadius)
                .strokeBorder(theme.panelBorder.color.opacity(0.35), lineWidth: LayoutMetrics.borderWidth)
        )
    }

    private func showRightPanel(_ mode: RightPanelMode) {
        panel.mode = mode
        layout.isRightPanelVisible = true
    }
}
