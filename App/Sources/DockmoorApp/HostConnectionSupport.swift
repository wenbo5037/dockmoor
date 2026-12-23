import DockmoorRPC
import DockmoorUI
import Observation
import SwiftUI

/// 主机统一连接动作：从侧栏、主页与菜单栏打开同一套协议入口。
enum HostConnectionAction: String, CaseIterable, Identifiable {
    case ssh
    case sftp
    case rdp
    case vnc
    case telnet
    case portForward

    var id: String { rawValue }

    var title: String {
        switch self {
        case .ssh: return "SSH 终端"
        case .sftp: return "SFTP 文件"
        case .rdp: return "RDP 远程桌面"
        case .vnc: return "VNC 远程桌面"
        case .telnet: return "Telnet 终端（明文）"
        case .portForward: return "端口转发"
        }
    }

    var systemImage: String {
        switch self {
        case .ssh: return "terminal"
        case .sftp: return "folder"
        case .rdp: return "rectangle.on.rectangle"
        case .vnc: return "display"
        case .telnet: return "network"
        case .portForward: return "arrow.left.arrow.right"
        }
    }

    func detail(for host: RPCHost) -> String {
        switch self {
        case .ssh:
            return "打开交互式终端，使用 SSH 配置与凭据"
        case .sftp:
            return "浏览远端目录并上传或下载文件"
        case .rdp:
            return "连接 Windows 桌面（端口 \(host.rdpPort)）"
        case .vnc:
            return "经 SSH 隧道连接 VNC（\(host.vncRemoteHost):\(host.vncRemotePort)）"
        case .telnet:
            return "不加密、不校验服务器身份，会先显示明文风险确认"
        case .portForward:
            return "以此主机创建本地、远程或 SOCKS 动态转发"
        }
    }
}

/// 统一连接选择器状态：先关闭选择表单，再在 `onDismiss` 中执行动作，避免与 VNC/Telnet/SFTP 表单叠加冲突。
@MainActor
@Observable
final class HostConnectionPickerState {
    var host: RPCHost?
    private var pendingHost: RPCHost?
    private var pendingAction: HostConnectionAction?

    func present(for host: RPCHost) {
        self.host = host
    }

    func cancel() {
        host = nil
    }

    func choose(_ action: HostConnectionAction) {
        guard let host else { return }
        pendingHost = host
        pendingAction = action
        self.host = nil
    }

    func takePending() -> (host: RPCHost, action: HostConnectionAction)? {
        guard let host = pendingHost, let action = pendingAction else { return nil }
        pendingHost = nil
        pendingAction = nil
        return (host, action)
    }
}

/// 主机连接动作的统一执行入口。
@MainActor
enum HostConnectionLauncher {
    static func launch(
        _ action: HostConnectionAction,
        host: RPCHost,
        core: CoreService,
        terminal: TerminalSessionController,
        layout: WorkspaceLayout,
        rightPanel: RightPanelState,
        sftp: SFTPController,
        forwards: PortForwardController
    ) {
        guard core.isConnected else { return }
        switch action {
        case .ssh:
            _ = terminal.openSSH(host: host, core: core)
        case .sftp:
            layout.isRightPanelVisible = true
            rightPanel.mode = .files
            rightPanel.sftpSection = .directory
            sftp.beginDraft(
                prefill: SFTPPrefill(
                    target: host.hostname,
                    user: host.username,
                    port: host.port,
                    hostID: host.id
                )
            )
        case .rdp:
            _ = terminal.openRDP(host: host, core: core)
        case .vnc:
            terminal.prepareVNCSheet(host: host, core: core)
        case .telnet:
            terminal.prepareTelnetSheet(host: host, core: core)
        case .portForward:
            layout.isRightPanelVisible = true
            rightPanel.mode = .forwards
            forwards.beginDraft(
                prefill: PortForwardPrefill(
                    target: host.hostname,
                    user: host.username,
                    port: host.port,
                    hostID: host.id
                )
            )
        }
    }
}

/// 主机行/起始页共用的紧凑协议徽标（SSH / SFTP / RDP / VNC）。
struct HostProtocolBadgesView: View {
    let host: RPCHost
    let theme: Theme

    var body: some View {
        HStack(spacing: 3) {
            badge("SSH", color: theme.focusBorder)
            badge("SFTP", color: theme.textSecondary)
            badge("RDP", color: theme.textSecondary)
            badge("VNC", color: theme.textSecondary)
        }
        .help("主机可用协议：SSH、SFTP、RDP、VNC；\(host.hostname) 的 RDP 端口 \(host.rdpPort)，VNC 远端目标 \(host.vncRemoteHost):\(host.vncRemotePort)")
    }

    private func badge(_ title: String, color: ThemeColor) -> some View {
        Text(verbatim: title)
            .font(.system(size: 8.5, weight: .semibold, design: .monospaced))
            .foregroundStyle(color.color)
            .padding(.horizontal, 4)
            .frame(height: 14)
            .background(
                theme.badgeBackground.color.opacity(0.72),
                in: Capsule()
            )
    }
}

/// 统一“连接到主机”选择器：协议动作按使用场景分组，避免散落在主机省略号菜单里。
struct HostConnectionPickerSheet: View {
    let host: RPCHost
    let onChoose: (HostConnectionAction) -> Void
    let onCancel: () -> Void

    @Environment(CoreService.self) private var core
    @Environment(\.theme) private var theme

    private let groups: [(title: String, actions: [HostConnectionAction])] = [
        ("终端与文件", [.ssh, .sftp]),
        ("远程桌面", [.rdp, .vnc]),
        ("其他", [.telnet, .portForward]),
    ]

    var body: some View {
        VStack(spacing: 0) {
            header

            Rectangle()
                .fill(theme.panelBorder.color.opacity(0.55))
                .frame(height: LayoutMetrics.structureLineWidth)

            ScrollView {
                VStack(alignment: .leading, spacing: LayoutMetrics.spacingM) {
                    hostCard
                    ForEach(Array(groups.enumerated()), id: \.offset) { _, group in
                        VStack(alignment: .leading, spacing: LayoutMetrics.spacingXS) {
                            Text(verbatim: group.title)
                                .font(.system(size: LayoutMetrics.fontSizeSecondary, weight: .semibold))
                                .foregroundStyle(theme.textSecondary.color)
                            VStack(spacing: 6) {
                                ForEach(group.actions) { action in
                                    actionRow(action)
                                }
                            }
                        }
                    }
                }
                .padding(LayoutMetrics.spacingM)
            }

            Rectangle()
                .fill(theme.panelBorder.color.opacity(0.55))
                .frame(height: LayoutMetrics.structureLineWidth)

            footer
        }
        .frame(width: 520, height: 610)
        .background(theme.windowBackground.color)
        .preferredColorScheme(.dark)
    }

    private var header: some View {
        HStack(spacing: LayoutMetrics.spacingS) {
            Image(systemName: "point.3.connected.trianglepath.dotted")
                .font(.system(size: 15, weight: .medium))
                .foregroundStyle(theme.focusBorder.color)
                .frame(width: 30, height: 30)
                .background(
                    theme.focusBorder.color.opacity(0.12),
                    in: RoundedRectangle(cornerRadius: 8)
                )
            VStack(alignment: .leading, spacing: 2) {
                Text(verbatim: "连接到 \(host.name)")
                    .font(.system(size: LayoutMetrics.fontSizeGroupTitle, weight: .semibold))
                    .foregroundStyle(theme.textPrimary.color)
                    .lineLimit(1)
                Text(verbatim: hostSummary)
                    .font(.system(size: LayoutMetrics.fontSizeSecondary))
                    .foregroundStyle(theme.textSecondary.color)
                    .lineLimit(1)
            }
            Spacer(minLength: 0)
            Button(action: onCancel) {
                Image(systemName: "xmark")
                    .font(.system(size: LayoutMetrics.fontSizeSecondary, weight: .medium))
                    .foregroundStyle(theme.textSecondary.color)
                    .frame(width: LayoutMetrics.minHitTarget, height: LayoutMetrics.minHitTarget)
                    .contentShape(Rectangle())
            }
            .buttonStyle(.plain)
            .help("关闭")
        }
        .padding(.horizontal, LayoutMetrics.spacingM)
        .frame(height: 52)
        .background(theme.titleBarBackground.color)
    }

    private var hostCard: some View {
        HStack(spacing: LayoutMetrics.spacingS) {
            Image(systemName: "server.rack")
                .font(.system(size: 14, weight: .medium))
                .foregroundStyle(theme.focusBorder.color)
                .frame(width: 32, height: 32)
                .background(
                    theme.activityBarBackground.color,
                    in: RoundedRectangle(cornerRadius: 8)
                )
            VStack(alignment: .leading, spacing: 4) {
                HStack(spacing: 6) {
                    Text(verbatim: host.name)
                        .font(.system(size: LayoutMetrics.fontSizeBody, weight: .semibold))
                        .foregroundStyle(theme.textPrimary.color)
                        .lineLimit(1)
                    if host.favorite {
                        Image(systemName: "star.fill")
                            .font(.system(size: 10))
                            .foregroundStyle(theme.focusBorder.color)
                    }
                }
                HostProtocolBadgesView(host: host, theme: theme)
            }
            Spacer(minLength: 0)
            VStack(alignment: .trailing, spacing: 3) {
                Text(verbatim: "SSH \(host.port)")
                    .font(.system(size: 11, design: .monospaced))
                    .foregroundStyle(theme.textSecondary.color)
                if !host.tags.isEmpty {
                    Text(verbatim: "#" + host.tags.prefix(2).joined(separator: " #"))
                        .font(.system(size: 10))
                        .foregroundStyle(theme.textDisabled.color)
                        .lineLimit(1)
                }
            }
        }
        .padding(LayoutMetrics.spacingS)
        .background(
            theme.panelBackground.color,
            in: RoundedRectangle(cornerRadius: LayoutMetrics.cornerRadius)
        )
        .overlay(
            RoundedRectangle(cornerRadius: LayoutMetrics.cornerRadius)
                .strokeBorder(theme.panelBorder.color.opacity(0.4), lineWidth: LayoutMetrics.borderWidth)
        )
    }

    private func actionRow(_ action: HostConnectionAction) -> some View {
        Button {
            onChoose(action)
        } label: {
            HStack(spacing: LayoutMetrics.spacingS) {
                Image(systemName: action.systemImage)
                    .font(.system(size: 14, weight: .medium))
                    .foregroundStyle(iconColor(action).color)
                    .frame(width: 32, height: 32)
                    .background(
                        iconColor(action).color.opacity(0.12),
                        in: RoundedRectangle(cornerRadius: 8)
                    )
                VStack(alignment: .leading, spacing: 3) {
                    HStack(spacing: 6) {
                        Text(verbatim: action.title)
                            .font(.system(size: LayoutMetrics.fontSizeBody, weight: .medium))
                            .foregroundStyle(theme.textPrimary.color)
                        if action == .telnet {
                            Text(verbatim: "明文")
                                .font(.system(size: 9, weight: .semibold))
                                .foregroundStyle(theme.warning.color)
                                .padding(.horizontal, 5)
                                .frame(height: 15)
                                .background(theme.warning.color.opacity(0.14), in: Capsule())
                        }
                    }
                    Text(verbatim: action.detail(for: host))
                        .font(.system(size: LayoutMetrics.fontSizeSecondary))
                        .foregroundStyle(theme.textSecondary.color)
                        .lineLimit(2)
                        .multilineTextAlignment(.leading)
                }
                Spacer(minLength: 0)
                Image(systemName: "chevron.right")
                    .font(.system(size: 10, weight: .semibold))
                    .foregroundStyle(theme.textDisabled.color)
            }
            .padding(.horizontal, LayoutMetrics.spacingS)
            .frame(maxWidth: .infinity, minHeight: 50, alignment: .leading)
            .background(
                theme.panelBackground.color,
                in: RoundedRectangle(cornerRadius: LayoutMetrics.cornerRadius)
            )
            .overlay(
                RoundedRectangle(cornerRadius: LayoutMetrics.cornerRadius)
                    .strokeBorder(theme.panelBorder.color.opacity(0.32), lineWidth: LayoutMetrics.borderWidth)
            )
            .contentShape(Rectangle())
        }
        .buttonStyle(WorkspaceButtonStyle())
        .disabled(!core.isConnected)
    }

    private var footer: some View {
        HStack(spacing: LayoutMetrics.spacingS) {
            Text(verbatim: "双击主机默认使用 SSH；选择后将关闭本窗口并打开对应会话或表单。")
                .font(.system(size: LayoutMetrics.fontSizeSecondary))
                .foregroundStyle(theme.textSecondary.color)
                .lineLimit(2)
            Spacer(minLength: 0)
            Button(action: onCancel) {
                WorkspaceButtonLabel(
                    title: "取消",
                    kind: .secondary,
                    theme: theme
                )
            }
            .buttonStyle(WorkspaceButtonStyle())
        }
        .padding(.horizontal, LayoutMetrics.spacingM)
        .frame(height: 52)
        .background(theme.titleBarBackground.color.opacity(0.45))
    }

    private var hostSummary: String {
        let address = host.port == 22 ? host.hostname : "\(host.hostname):\(host.port)"
        return host.username.isEmpty ? address : "\(host.username)@\(address)"
    }

    private func iconColor(_ action: HostConnectionAction) -> ThemeColor {
        switch action {
        case .telnet: return theme.warning
        case .portForward: return theme.textSecondary
        default: return theme.focusBorder
        }
    }
}
