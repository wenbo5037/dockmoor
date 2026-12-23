import DockmoorUI
import Observation
import SwiftUI

/// 主窗口控件层级：主操作（新建连接）、次操作（面板/设置）与轻量图标按钮。
enum WorkspaceButtonKind {
    case primary
    case secondary
    case ghost
}

/// 统一按钮外观（不含点击态）；主窗口工具栏、起始页与空状态共用。
struct WorkspaceButtonLabel: View {
    let title: String
    var systemImage: String? = nil
    let kind: WorkspaceButtonKind
    let theme: Theme
    var height: CGFloat = LayoutMetrics.toolbarButtonHeight

    @Environment(\.isEnabled) private var isEnabled

    private var foregroundColor: ThemeColor {
        switch kind {
        case .primary: return theme.windowBackground
        case .secondary: return theme.buttonForeground
        case .ghost: return theme.textSecondary
        }
    }

    private var backgroundColor: Color {
        switch kind {
        case .primary: return theme.focusBorder.color
        case .secondary: return theme.buttonBackground.color
        case .ghost: return Color.clear
        }
    }

    private var borderColor: Color {
        switch kind {
        case .primary: return Color.clear
        case .secondary: return theme.panelBorder.color.opacity(0.55)
        case .ghost: return theme.panelBorder.color.opacity(0.35)
        }
    }

    var body: some View {
        HStack(spacing: 6) {
            if let systemImage {
                Image(systemName: systemImage)
                    .font(.system(size: 11, weight: .semibold))
            }
            Text(verbatim: title)
                .lineLimit(1)
        }
        .font(.system(
            size: LayoutMetrics.fontSizeSecondary,
            weight: kind == .primary ? .semibold : .medium
        ))
        .foregroundStyle(foregroundColor.color)
        .padding(.horizontal, kind == .ghost ? LayoutMetrics.spacingXS : 10)
        .frame(height: height)
        .background(
            backgroundColor,
            in: RoundedRectangle(cornerRadius: LayoutMetrics.cornerRadius)
        )
        .overlay(
            RoundedRectangle(cornerRadius: LayoutMetrics.cornerRadius)
                .strokeBorder(borderColor, lineWidth: LayoutMetrics.borderWidth)
        )
        .contentShape(Rectangle())
        .opacity(isEnabled ? 1 : 0.42)
    }
}

/// 按钮按下反馈：轻微缩放 + 降透明度，避免每个按钮重复写动画逻辑。
struct WorkspaceButtonStyle: ButtonStyle {
    func makeBody(configuration: Configuration) -> some View {
        configuration.label
            .opacity(configuration.isPressed ? 0.78 : 1)
            .scaleEffect(configuration.isPressed ? 0.985 : 1)
    }
}

/// 主窗口顶部弹出菜单状态（新建连接），由 AppDelegate 持有，避免使用 @State 宏。
@MainActor
@Observable
final class WorkspaceChromeState {
    var isNewConnectionMenuPresented = false
}

/// 弹出菜单行的按下反馈（普通态不画背景，按下时使用列表悬停色）。
struct ChromeMenuItemButtonStyle: ButtonStyle {
    let theme: Theme

    func makeBody(configuration: Configuration) -> some View {
        configuration.label
            .background(
                configuration.isPressed ? theme.listHoverBackground.color : Color.clear,
                in: RoundedRectangle(cornerRadius: LayoutMetrics.cornerRadius)
            )
    }
}
