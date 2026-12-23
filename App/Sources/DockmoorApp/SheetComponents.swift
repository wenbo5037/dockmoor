import DockmoorUI
import SwiftUI

/// 表单 / Sheet 按钮层级：主操作、次操作、危险操作与轻量文字操作。
enum SheetButtonKind {
    case primary
    case secondary
    case destructive
    case quiet
}

/// 统一 Sheet 按钮外观：主操作使用强调色实底，次操作使用面板按钮色，危险操作使用错误色描边。
struct SheetButtonLabel: View {
    let title: String
    let kind: SheetButtonKind
    let theme: Theme
    var systemImage: String? = nil
    var height: CGFloat = LayoutMetrics.controlHeight

    @Environment(\.isEnabled) private var isEnabled

    private var foreground: Color {
        if !isEnabled { return theme.textDisabled.color }
        switch kind {
        case .primary: return theme.windowBackground.color
        case .secondary, .quiet: return theme.buttonForeground.color
        case .destructive: return theme.error.color
        }
    }

    private var background: Color {
        if !isEnabled { return theme.buttonBackground.color }
        switch kind {
        case .primary: return theme.focusBorder.color
        case .secondary: return theme.buttonBackground.color
        case .destructive: return theme.error.color.opacity(0.12)
        case .quiet: return Color.clear
        }
    }

    private var border: Color {
        if !isEnabled { return theme.inputBorder.color }
        switch kind {
        case .primary, .quiet: return Color.clear
        case .secondary: return theme.inputBorder.color
        case .destructive: return theme.error.color.opacity(0.55)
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
        .foregroundStyle(foreground)
        .padding(.horizontal, kind == .quiet ? LayoutMetrics.spacingS : LayoutMetrics.spacingM)
        .frame(height: height)
        .background(background, in: RoundedRectangle(cornerRadius: LayoutMetrics.cornerRadius))
        .overlay(
            RoundedRectangle(cornerRadius: LayoutMetrics.cornerRadius)
                .strokeBorder(border, lineWidth: LayoutMetrics.borderWidth)
        )
        .contentShape(Rectangle())
    }
}

/// 统一表单错误横幅：固定在滚动区与底栏之间，不被内容滚动裁切。
struct FormErrorBanner: View {
    let message: String
    let theme: Theme

    var body: some View {
        HStack(alignment: .top, spacing: LayoutMetrics.spacingXS) {
            Image(systemName: "exclamationmark.triangle.fill")
                .font(.system(size: LayoutMetrics.fontSizeSecondary))
                .foregroundStyle(theme.error.color)
            Text(verbatim: message)
                .font(.system(size: LayoutMetrics.fontSizeSecondary))
                .foregroundStyle(theme.error.color)
                .fixedSize(horizontal: false, vertical: true)
            Spacer(minLength: 0)
        }
        .padding(.horizontal, LayoutMetrics.spacingS)
        .padding(.vertical, LayoutMetrics.spacingXS)
        .frame(maxWidth: .infinity, alignment: .leading)
        .background(
            theme.error.color.opacity(0.12),
            in: RoundedRectangle(cornerRadius: LayoutMetrics.cornerRadius)
        )
    }
}

/// 表单内可折叠“技术说明”：默认收起，避免实现细节压过表单主任务。
struct FormTechnicalNote: View {
    let text: String
    let theme: Theme

    var body: some View {
        DisclosureGroup {
            Text(verbatim: text)
                .font(.system(size: LayoutMetrics.fontSizeSecondary))
                .foregroundStyle(theme.textSecondary.color)
                .fixedSize(horizontal: false, vertical: true)
                .frame(maxWidth: .infinity, alignment: .leading)
                .padding(.top, LayoutMetrics.spacingXS)
        } label: {
            HStack(spacing: LayoutMetrics.spacingXS) {
                Image(systemName: "info.circle")
                    .font(.system(size: LayoutMetrics.fontSizeSecondary))
                Text(verbatim: "技术说明")
                    .font(.system(size: LayoutMetrics.fontSizeSecondary, weight: .medium))
            }
            .foregroundStyle(theme.textSecondary.color)
        }
        .tint(theme.textSecondary.color)
        .padding(.horizontal, LayoutMetrics.spacingS)
        .padding(.vertical, LayoutMetrics.spacingXS)
        .background(
            theme.inputBackground.color.opacity(0.55),
            in: RoundedRectangle(cornerRadius: LayoutMetrics.cornerRadius)
        )
        .overlay(
            RoundedRectangle(cornerRadius: LayoutMetrics.cornerRadius)
                .strokeBorder(theme.panelBorder.color.opacity(0.45), lineWidth: LayoutMetrics.borderWidth)
        )
    }
}

/// 统一 Sheet 外壳：固定标题栏、可滚动内容（含底部安全留白）、固定错误区、细分隔线与固定底栏。
struct DockmoorSheet<Content: View, Footer: View>: View {
    let title: String
    let systemImage: String
    let width: CGFloat
    let height: CGFloat
    let errorMessage: String?
    let closeDisabled: Bool
    let onClose: () -> Void
    private let content: () -> Content
    private let footer: () -> Footer

    @Environment(\.theme) private var theme

    init(
        title: String,
        systemImage: String,
        width: CGFloat,
        height: CGFloat,
        errorMessage: String?,
        closeDisabled: Bool = false,
        onClose: @escaping () -> Void,
        @ViewBuilder content: @escaping () -> Content,
        @ViewBuilder footer: @escaping () -> Footer
    ) {
        self.title = title
        self.systemImage = systemImage
        self.width = width
        self.height = height
        self.errorMessage = errorMessage
        self.closeDisabled = closeDisabled
        self.onClose = onClose
        self.content = content
        self.footer = footer
    }

    var body: some View {
        VStack(spacing: 0) {
            HStack(spacing: LayoutMetrics.spacingXS) {
                Image(systemName: systemImage)
                    .font(.system(size: LayoutMetrics.fontSizeGroupTitle))
                    .foregroundStyle(theme.focusBorder.color)
                Text(verbatim: title)
                    .font(.system(size: LayoutMetrics.fontSizeGroupTitle, weight: .semibold))
                    .foregroundStyle(theme.textPrimary.color)
                    .lineLimit(1)
                Spacer(minLength: 0)
                Button(action: onClose) {
                    Image(systemName: "xmark")
                        .font(.system(size: LayoutMetrics.fontSizeSecondary, weight: .medium))
                        .foregroundStyle(theme.textSecondary.color)
                        .frame(width: LayoutMetrics.minHitTarget, height: LayoutMetrics.minHitTarget)
                        .contentShape(Rectangle())
                }
                .buttonStyle(.plain)
                .disabled(closeDisabled)
                .help("关闭")
                .accessibilityLabel("关闭")
            }
            .padding(.horizontal, LayoutMetrics.spacingM)
            .frame(height: 44)
            .background(theme.titleBarBackground.color)

            sheetDivider

            ScrollView(.vertical) {
                VStack(alignment: .leading, spacing: LayoutMetrics.spacingM) {
                    content()
                }
                .padding(.horizontal, LayoutMetrics.spacingM)
                .padding(.top, LayoutMetrics.spacingM)
                .padding(.bottom, LayoutMetrics.spacingL)
                .frame(maxWidth: .infinity, alignment: .leading)
            }

            if let errorMessage, !errorMessage.isEmpty {
                FormErrorBanner(message: errorMessage, theme: theme)
                    .padding(.horizontal, LayoutMetrics.spacingM)
                    .padding(.bottom, LayoutMetrics.spacingXS)
            }

            sheetDivider

            footer()
                .padding(.horizontal, LayoutMetrics.spacingM)
                .frame(height: 56)
                .background(theme.panelBackground.color)
        }
        .frame(width: width, height: height)
        .background(theme.windowBackground.color)
        .preferredColorScheme(.dark)
    }

    private var sheetDivider: some View {
        Rectangle()
            .fill(theme.panelBorder.color.opacity(0.55))
            .frame(height: LayoutMetrics.structureLineWidth)
    }
}
