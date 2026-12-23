import DockmoorRPC
import DockmoorUI
import SwiftUI

/// Telnet 明文风险确认面板（Sheet）：每次发起 Telnet 连接都必须勾选确认；
/// 首次确认会调用 telnet.setEnabled(enabled=true, confirmInsecure=true)，仅对本次内核运行期生效。
struct TelnetConnectSheet: View {
    @Environment(CoreService.self) private var core
    @Environment(TerminalSessionController.self) private var terminal
    @Environment(\.theme) private var theme

    private var draft: TelnetConnectDraft {
        terminal.telnetDraft
    }

    var body: some View {
        VStack(spacing: 0) {
            header

            Rectangle()
                .fill(theme.panelBorder.color.opacity(0.55))
                .frame(height: LayoutMetrics.structureLineWidth)

            ScrollView {
                VStack(alignment: .leading, spacing: LayoutMetrics.spacingM) {
                    warningCard
                    targetSection
                    statusSection
                    confirmSection
                }
                .padding(LayoutMetrics.spacingM)
            }

            if let error = draft.errorMessage {
                errorBanner(error)
                    .padding(.horizontal, LayoutMetrics.spacingM)
                    .padding(.bottom, LayoutMetrics.spacingXS)
            }

            Rectangle()
                .fill(theme.panelBorder.color.opacity(0.55))
                .frame(height: LayoutMetrics.structureLineWidth)

            footer
        }
        .frame(width: 540, height: 470)
        .background(theme.windowBackground.color)
        .preferredColorScheme(.dark)
        .interactiveDismissDisabled(draft.isSubmitting)
    }

    private var header: some View {
        HStack(spacing: LayoutMetrics.spacingXS) {
            Image(systemName: "exclamationmark.triangle.fill")
                .font(.system(size: LayoutMetrics.fontSizeGroupTitle))
                .foregroundStyle(theme.warning.color)
            Text(verbatim: "通过 Telnet 连接（不安全明文）")
                .font(.system(size: LayoutMetrics.fontSizeGroupTitle, weight: .semibold))
                .foregroundStyle(theme.textPrimary.color)
            Spacer(minLength: 0)
            Button {
                terminal.dismissTelnetSheet()
            } label: {
                Image(systemName: "xmark")
                    .font(.system(size: LayoutMetrics.fontSizeSecondary, weight: .medium))
                    .foregroundStyle(theme.textSecondary.color)
                    .frame(width: LayoutMetrics.minHitTarget, height: LayoutMetrics.minHitTarget)
                    .contentShape(Rectangle())
            }
            .buttonStyle(.plain)
            .disabled(draft.isSubmitting)
            .help("关闭")
        }
        .padding(.horizontal, LayoutMetrics.spacingM)
        .frame(height: 44)
        .background(theme.titleBarBackground.color)
    }

    private var warningCard: some View {
        HStack(alignment: .top, spacing: LayoutMetrics.spacingS) {
            Image(systemName: "lock.open.trianglebadge.exclamationmark")
                .font(.system(size: LayoutMetrics.fontSizeBody))
                .foregroundStyle(theme.warning.color)
            VStack(alignment: .leading, spacing: LayoutMetrics.spacingXS) {
                Text(verbatim: "Telnet 不提供传输加密，也不校验服务器身份")
                    .font(.system(size: LayoutMetrics.fontSizeBody, weight: .semibold))
                    .foregroundStyle(theme.textPrimary.color)
                Text(verbatim: "账号、密码、命令与全部终端输出都会以明文在网络上传输，可能被同网络中的设备窃听或篡改。仅在可信隔离网络或设备调试时使用；常规远程登录请改用 SSH。")
                    .font(.system(size: LayoutMetrics.fontSizeSecondary))
                    .foregroundStyle(theme.textSecondary.color)
                    .fixedSize(horizontal: false, vertical: true)
            }
        }
        .padding(LayoutMetrics.spacingS)
        .frame(maxWidth: .infinity, alignment: .leading)
        .background(
            theme.warning.color.opacity(0.12),
            in: RoundedRectangle(cornerRadius: LayoutMetrics.cornerRadius)
        )
        .overlay(
            RoundedRectangle(cornerRadius: LayoutMetrics.cornerRadius)
                .strokeBorder(theme.warning.color.opacity(0.45), lineWidth: LayoutMetrics.borderWidth)
        )
    }

    private var targetSection: some View {
        VStack(alignment: .leading, spacing: LayoutMetrics.spacingS) {
            Text(verbatim: "连接目标")
                .font(.system(size: LayoutMetrics.fontSizeBody, weight: .semibold))
                .foregroundStyle(theme.textSecondary.color)

            HStack(spacing: LayoutMetrics.spacingS) {
                infoRow("主机", value: draft.title.isEmpty ? draft.trimmedTarget : draft.title)
                infoRow("目标", value: draft.endpointText)
            }

            if let validation = draft.validationMessage {
                Text(verbatim: validation)
                    .font(.system(size: LayoutMetrics.fontSizeSecondary))
                    .foregroundStyle(theme.error.color)
                    .fixedSize(horizontal: false, vertical: true)
            }

            Text(verbatim: "主机默认 SSH 端口 22 会改用 Telnet 默认端口 23；自定义端口原样沿用。本次会话不会读取或保存 Telnet 密码，如需登录请在终端内手动输入。")
                .font(.system(size: LayoutMetrics.fontSizeSecondary))
                .foregroundStyle(theme.textDisabled.color)
                .fixedSize(horizontal: false, vertical: true)
        }
    }

    private var statusSection: some View {
        HStack(alignment: .top, spacing: LayoutMetrics.spacingXS) {
            if draft.isChecking {
                ProgressView()
                    .controlSize(.small)
            } else {
                Image(systemName: draft.enabledForRun ? "checkmark.shield" : "shield.slash")
                    .font(.system(size: LayoutMetrics.fontSizeSecondary))
                    .foregroundStyle(draft.enabledForRun ? theme.success.color : theme.warning.color)
            }
            Text(verbatim: draft.statusText)
                .font(.system(size: LayoutMetrics.fontSizeSecondary))
                .foregroundStyle(theme.textSecondary.color)
                .fixedSize(horizontal: false, vertical: true)
        }
    }

    private var confirmSection: some View {
        Toggle(
            isOn: Binding(
                get: { draft.confirmed },
                set: { newValue in
                    draft.confirmed = newValue
                    draft.errorMessage = nil
                }
            )
        ) {
            Text(verbatim: "我已知晓明文风险，确认使用 Telnet 明文协议连接该目标")
                .font(.system(size: LayoutMetrics.fontSizeBody, weight: .medium))
                .foregroundStyle(theme.textPrimary.color)
                .fixedSize(horizontal: false, vertical: true)
        }
        .toggleStyle(.checkbox)
        .disabled(draft.isChecking || draft.isSubmitting)
    }

    private var footer: some View {
        HStack(spacing: LayoutMetrics.spacingS) {
            Text(verbatim: "Telnet 开关仅本次内核运行有效，不写入磁盘，重启 App 后自动恢复关闭。")
                .font(.system(size: LayoutMetrics.fontSizeSecondary))
                .foregroundStyle(theme.textDisabled.color)
                .lineLimit(2)
            Spacer(minLength: 0)
            Button {
                terminal.dismissTelnetSheet()
            } label: {
                Text(verbatim: "取消")
                    .font(.system(size: LayoutMetrics.fontSizeSecondary))
                    .foregroundStyle(theme.buttonForeground.color)
                    .padding(.horizontal, LayoutMetrics.spacingM)
                    .frame(height: LayoutMetrics.controlHeight)
                    .background(
                        theme.inputBackground.color,
                        in: RoundedRectangle(cornerRadius: LayoutMetrics.cornerRadius)
                    )
                    .overlay(
                        RoundedRectangle(cornerRadius: LayoutMetrics.cornerRadius)
                            .strokeBorder(theme.inputBorder.color, lineWidth: LayoutMetrics.borderWidth)
                    )
            }
            .buttonStyle(.plain)
            .disabled(draft.isSubmitting)

            Button {
                Task { @MainActor in
                    await terminal.confirmTelnetConnection(core: core)
                }
            } label: {
                HStack(spacing: LayoutMetrics.spacingXS) {
                    if draft.isSubmitting {
                        ProgressView()
                            .controlSize(.small)
                    }
                    Text(verbatim: draft.enabledForRun ? "继续连接 Telnet" : "启用 Telnet 并连接")
                }
                .font(.system(size: LayoutMetrics.fontSizeSecondary, weight: .medium))
                .foregroundStyle(theme.buttonForeground.color)
                .padding(.horizontal, LayoutMetrics.spacingM)
                .frame(height: LayoutMetrics.controlHeight)
                .background(
                    theme.buttonBackground.color,
                    in: RoundedRectangle(cornerRadius: LayoutMetrics.cornerRadius)
                )
                .overlay(
                    RoundedRectangle(cornerRadius: LayoutMetrics.cornerRadius)
                        .strokeBorder(theme.focusBorder.color.opacity(0.8), lineWidth: LayoutMetrics.borderWidth)
                )
                .opacity(draft.canSubmit && core.isConnected ? 1 : 0.45)
            }
            .buttonStyle(.plain)
            .disabled(!draft.canSubmit || !core.isConnected)
            .keyboardShortcut(.defaultAction)
        }
        .padding(.horizontal, LayoutMetrics.spacingM)
        .frame(height: 60)
        .background(theme.panelBackground.color)
    }

    private func infoRow(_ title: String, value: String) -> some View {
        VStack(alignment: .leading, spacing: 4) {
            Text(verbatim: title)
                .font(.system(size: LayoutMetrics.fontSizeSecondary))
                .foregroundStyle(theme.textDisabled.color)
            Text(verbatim: value)
                .font(.system(size: LayoutMetrics.fontSizeBody, design: .monospaced))
                .foregroundStyle(theme.textPrimary.color)
                .lineLimit(1)
                .truncationMode(.middle)
                .padding(.horizontal, LayoutMetrics.spacingS)
                .frame(height: LayoutMetrics.controlHeight)
                .frame(maxWidth: .infinity, alignment: .leading)
                .background(
                    theme.inputBackground.color,
                    in: RoundedRectangle(cornerRadius: LayoutMetrics.cornerRadius)
                )
                .overlay(
                    RoundedRectangle(cornerRadius: LayoutMetrics.cornerRadius)
                        .strokeBorder(theme.inputBorder.color, lineWidth: LayoutMetrics.borderWidth)
                )
        }
        .frame(maxWidth: .infinity, alignment: .leading)
    }

    private func errorBanner(_ error: String) -> some View {
        HStack(alignment: .top, spacing: LayoutMetrics.spacingXS) {
            Image(systemName: "exclamationmark.triangle.fill")
                .font(.system(size: LayoutMetrics.fontSizeSecondary))
                .foregroundStyle(theme.error.color)
            Text(verbatim: error)
                .font(.system(size: LayoutMetrics.fontSizeSecondary))
                .foregroundStyle(theme.error.color)
                .fixedSize(horizontal: false, vertical: true)
            Spacer(minLength: 0)
        }
        .padding(LayoutMetrics.spacingXS)
        .frame(maxWidth: .infinity, alignment: .leading)
        .background(
            theme.error.color.opacity(0.12),
            in: RoundedRectangle(cornerRadius: LayoutMetrics.cornerRadius)
        )
    }
}
