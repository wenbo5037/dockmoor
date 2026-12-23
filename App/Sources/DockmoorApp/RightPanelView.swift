import DockmoorUI
import Observation
import SwiftUI

/// 右侧面板的页签：端口转发 / 文件（SFTP）。
enum RightPanelMode: String, CaseIterable, Identifiable {
    case forwards
    case files

    var id: String { rawValue }

    var title: String {
        switch self {
        case .forwards: return "端口转发"
        case .files: return "文件"
        }
    }

    var systemImage: String {
        switch self {
        case .forwards: return "arrow.left.arrow.right"
        case .files: return "folder"
        }
    }
}

/// SFTP 面板内的内容分区：目录 / 传输队列 / 历史。
enum SFTPPanelSection: String, CaseIterable, Identifiable {
    case directory
    case transfers
    case history

    var id: String { rawValue }

    var title: String {
        switch self {
        case .directory: return "目录"
        case .transfers: return "传输"
        case .history: return "历史"
        }
    }

    var systemImage: String {
        switch self {
        case .directory: return "folder"
        case .transfers: return "arrow.up.arrow.down"
        case .history: return "clock.arrow.circlepath"
        }
    }
}

/// 右侧面板页签状态（纯 UI 状态，不持久化）。
@MainActor
@Observable
final class RightPanelState {
    var mode: RightPanelMode = .forwards
    var sftpSection: SFTPPanelSection = .directory
}

/// 右侧面板容器：顶部页签切换端口转发与 SFTP 文件浏览。
struct RightPanelView: View {
    @Environment(RightPanelState.self) private var panel
    @Environment(\.theme) private var theme

    var body: some View {
        HStack(spacing: 0) {
            Rectangle()
                .fill(theme.panelBorder.color)
                .frame(width: LayoutMetrics.structureLineWidth)

            VStack(spacing: 0) {
                modeBar
                Rectangle()
                    .fill(theme.panelBorder.color.opacity(0.55))
                    .frame(height: LayoutMetrics.structureLineWidth)

                switch panel.mode {
                case .forwards:
                    PortForwardPanelView()
                case .files:
                    SFTPPanelView()
                }
            }
        }
        .background(theme.panelBackground.color)
    }

    private var modeBar: some View {
        HStack(spacing: 0) {
            ForEach(RightPanelMode.allCases) { mode in
                let selected = panel.mode == mode
                Button {
                    panel.mode = mode
                } label: {
                    HStack(spacing: 5) {
                        Image(systemName: mode.systemImage)
                            .font(.system(size: 11, weight: .medium))
                        Text(verbatim: mode.title)
                            .font(.system(size: LayoutMetrics.fontSizeSecondary, weight: selected ? .semibold : .regular))
                            .lineLimit(1)
                    }
                    .foregroundStyle(selected ? theme.titleBarForeground.color : theme.textSecondary.color)
                    .frame(maxWidth: .infinity)
                    .frame(height: 32)
                    .background(theme.tabActiveBackground.color.opacity(selected ? 1 : 0))
                    .overlay(alignment: .bottom) {
                        if selected {
                            Rectangle()
                                .fill(theme.tabActiveTopBorder.color)
                                .frame(height: 2)
                        }
                    }
                    .contentShape(Rectangle())
                }
                .buttonStyle(.plain)
                .help(mode == .forwards ? "管理 SSH 端口转发" : "浏览 SFTP 远端目录")
                .accessibilityLabel(mode.title)
                .accessibilityAddTraits(selected ? [.isSelected] : [])
            }
        }
        .frame(height: 32)
        .background(theme.tabInactiveBackground.color.opacity(0.7))
    }
}