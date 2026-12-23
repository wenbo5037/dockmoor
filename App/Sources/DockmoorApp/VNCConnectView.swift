import DockmoorRPC
import DockmoorUI
import SwiftUI

/// VNC 连接面板（Sheet）：强制经 SSH 隧道连接，远端 VNC 目标与画面尺寸可调；
/// 密码只从 Keychain 读取并由内核注入 helper，界面不读取、不保存、不回显。
struct VNCConnectSheet: View {
    @Environment(CoreService.self) private var core
    @Environment(TerminalSessionController.self) private var terminal
    @Environment(\.theme) private var theme

    private var draft: VNCConnectDraft {
        terminal.vncDraft
    }

    var body: some View {
        VStack(spacing: 0) {
            header

            Rectangle()
                .fill(theme.panelBorder.color.opacity(0.55))
                .frame(height: LayoutMetrics.structureLineWidth)

            ScrollView {
                VStack(alignment: .leading, spacing: LayoutMetrics.spacingM) {
                    securityCard
                    tunnelSection
                    remoteSection
                    resolutionSection
                    credentialSection
                    if let validation = draft.validationMessage {
                        validationBanner(validation)
                    }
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
        .frame(width: 580, height: 610)
        .background(theme.windowBackground.color)
        .preferredColorScheme(.dark)
        .interactiveDismissDisabled(draft.isSubmitting)
    }

    private var header: some View {
        HStack(spacing: LayoutMetrics.spacingXS) {
            Image(systemName: "display")
                .font(.system(size: LayoutMetrics.fontSizeGroupTitle))
                .foregroundStyle(theme.focusBorder.color)
            Text(verbatim: "通过 VNC 连接（强制 SSH 隧道）")
                .font(.system(size: LayoutMetrics.fontSizeGroupTitle, weight: .semibold))
                .foregroundStyle(theme.textPrimary.color)
            Spacer(minLength: 0)
            Button {
                terminal.dismissVNCSheet()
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

    private var securityCard: some View {
        HStack(alignment: .top, spacing: LayoutMetrics.spacingS) {
            Image(systemName: "lock.shield.fill")
                .font(.system(size: LayoutMetrics.fontSizeBody))
                .foregroundStyle(theme.focusBorder.color)
            VStack(alignment: .leading, spacing: LayoutMetrics.spacingXS) {
                Text(verbatim: "VNC 流量强制经 SSH 隧道转发")
                    .font(.system(size: LayoutMetrics.fontSizeBody, weight: .semibold))
                    .foregroundStyle(theme.textPrimary.color)
                Text(verbatim: "独立 VNC helper 只连接 127.0.0.1 本地转发端口，不直连远端 VNC 地址。SSH 主机密钥按 known_hosts 严格校验；首次连接会在窗格内弹出指纹确认，接受后写入 known_hosts。")
                    .font(.system(size: LayoutMetrics.fontSizeSecondary))
                    .foregroundStyle(theme.textSecondary.color)
                    .fixedSize(horizontal: false, vertical: true)
            }
        }
        .padding(LayoutMetrics.spacingS)
        .frame(maxWidth: .infinity, alignment: .leading)
        .background(
            theme.focusBorder.color.opacity(0.10),
            in: RoundedRectangle(cornerRadius: LayoutMetrics.cornerRadius)
        )
        .overlay(
            RoundedRectangle(cornerRadius: LayoutMetrics.cornerRadius)
                .strokeBorder(theme.focusBorder.color.opacity(0.45), lineWidth: LayoutMetrics.borderWidth)
        )
    }

    private var tunnelSection: some View {
        VStack(alignment: .leading, spacing: LayoutMetrics.spacingS) {
            sectionTitle("SSH 隧道主机")
            HStack(spacing: LayoutMetrics.spacingS) {
                infoRow("主机", value: draft.title.isEmpty ? draft.trimmedSSHTarget : draft.title)
                infoRow("SSH 目标", value: draft.tunnelText)
            }
            Text(verbatim: "SSH 主机、用户与端口来自主机库条目；如需修改请在主机编辑中调整。")
                .font(.system(size: LayoutMetrics.fontSizeSecondary))
                .foregroundStyle(theme.textDisabled.color)
                .fixedSize(horizontal: false, vertical: true)
        }
    }

    private var remoteSection: some View {
        VStack(alignment: .leading, spacing: LayoutMetrics.spacingS) {
            sectionTitle("远端 VNC 目标（SSH 主机侧可达）")
            HStack(alignment: .bottom, spacing: LayoutMetrics.spacingS) {
                field("VNC 主机") {
                    TextField(
                        "",
                        text: Binding(
                            get: { draft.remoteHost },
                            set: { newValue in
                                draft.remoteHost = newValue
                                draft.errorMessage = nil
                            }
                        ),
                        prompt: Text(verbatim: "例如：127.0.0.1").foregroundStyle(theme.textDisabled.color)
                    )
                    .textFieldStyle(.plain)
                    .font(.system(size: LayoutMetrics.fontSizeBody, design: .monospaced))
                    .foregroundStyle(theme.textPrimary.color)
                    .vncFieldBackground(theme: theme)
                }
                field("端口", width: 112) {
                    TextField(
                        "",
                        text: Binding(
                            get: { draft.remotePortText },
                            set: { newValue in
                                draft.remotePortText = newValue
                                draft.errorMessage = nil
                            }
                        ),
                        prompt: Text(verbatim: "5900").foregroundStyle(theme.textDisabled.color)
                    )
                    .textFieldStyle(.plain)
                    .font(.system(size: LayoutMetrics.fontSizeBody, design: .monospaced))
                    .foregroundStyle(theme.textPrimary.color)
                    .vncFieldBackground(theme: theme)
                }
            }
            Text(verbatim: "默认连接 SSH 主机自身的 127.0.0.1:5900；如需转发到 SSH 主机可达的其他 VNC 主机，可改为对应地址与端口。")
                .font(.system(size: LayoutMetrics.fontSizeSecondary))
                .foregroundStyle(theme.textDisabled.color)
                .fixedSize(horizontal: false, vertical: true)
        }
    }

    private var resolutionSection: some View {
        VStack(alignment: .leading, spacing: LayoutMetrics.spacingS) {
            sectionTitle("期望画面尺寸")
            HStack(alignment: .bottom, spacing: LayoutMetrics.spacingS) {
                field("宽度（px）") {
                    TextField(
                        "",
                        text: Binding(
                            get: { draft.widthText },
                            set: { newValue in
                                draft.widthText = newValue
                                draft.errorMessage = nil
                            }
                        ),
                        prompt: Text(verbatim: "1920").foregroundStyle(theme.textDisabled.color)
                    )
                    .textFieldStyle(.plain)
                    .font(.system(size: LayoutMetrics.fontSizeBody, design: .monospaced))
                    .foregroundStyle(theme.textPrimary.color)
                    .vncFieldBackground(theme: theme)
                }
                field("高度（px）") {
                    TextField(
                        "",
                        text: Binding(
                            get: { draft.heightText },
                            set: { newValue in
                                draft.heightText = newValue
                                draft.errorMessage = nil
                            }
                        ),
                        prompt: Text(verbatim: "1080").foregroundStyle(theme.textDisabled.color)
                    )
                    .textFieldStyle(.plain)
                    .font(.system(size: LayoutMetrics.fontSizeBody, design: .monospaced))
                    .foregroundStyle(theme.textPrimary.color)
                    .vncFieldBackground(theme: theme)
                }
                VStack(alignment: .leading, spacing: 4) {
                    Text(verbatim: "当前")
                        .font(.system(size: LayoutMetrics.fontSizeSecondary))
                        .foregroundStyle(theme.textDisabled.color)
                    Text(verbatim: draft.resolutionText)
                        .font(.system(size: LayoutMetrics.fontSizeBody, design: .monospaced))
                        .foregroundStyle(theme.textPrimary.color)
                        .frame(height: LayoutMetrics.controlHeight)
                }
                .frame(width: 120, alignment: .leading)
            }
            Text(verbatim: "必须与远端 VNC framebuffer 完全一致，否则会以 resolution_mismatch 失败。最大 7680×4320，并受三缓冲帧环 512 MiB 上限约束。")
                .font(.system(size: LayoutMetrics.fontSizeSecondary))
                .foregroundStyle(theme.textDisabled.color)
                .fixedSize(horizontal: false, vertical: true)
        }
    }

    private var credentialSection: some View {
        VStack(alignment: .leading, spacing: LayoutMetrics.spacingXS) {
            sectionTitle("VNC 认证")
            HStack(alignment: .top, spacing: LayoutMetrics.spacingXS) {
                if draft.isCheckingCredential {
                    ProgressView()
                        .controlSize(.small)
                } else {
                    Image(systemName: draft.credentialConfigured ? "key.fill" : "key")
                        .font(.system(size: LayoutMetrics.fontSizeSecondary))
                        .foregroundStyle(draft.credentialConfigured ? theme.focusBorder.color : theme.textDisabled.color)
                }
                Text(verbatim: draft.credentialStatusText)
                    .font(.system(size: LayoutMetrics.fontSizeSecondary))
                    .foregroundStyle(theme.textSecondary.color)
                    .fixedSize(horizontal: false, vertical: true)
            }
            Text(verbatim: "仅支持无密码或 VNCAuth 认证；VNC 密码使用“VNC”用途凭据，SSH 隧道使用“SSH”用途凭据。密码由 Go 内核从 macOS Keychain 读取后注入独立进程，不进入 RPC、argv、环境变量、文件或日志。")
                .font(.system(size: LayoutMetrics.fontSizeSecondary))
                .foregroundStyle(theme.textDisabled.color)
                .fixedSize(horizontal: false, vertical: true)
        }
    }

    private var footer: some View {
        HStack(spacing: LayoutMetrics.spacingS) {
            Text(verbatim: "VNC 固定经 SSH 隧道；关闭标签会同时停止 helper、SSH 转发并清理临时帧环。")
                .font(.system(size: LayoutMetrics.fontSizeSecondary))
                .foregroundStyle(theme.textDisabled.color)
                .lineLimit(2)
            Spacer(minLength: 0)
            Button {
                terminal.dismissVNCSheet()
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
                terminal.confirmVNCConnection(core: core)
            } label: {
                HStack(spacing: LayoutMetrics.spacingXS) {
                    if draft.isSubmitting {
                        ProgressView()
                            .controlSize(.small)
                    }
                    Text(verbatim: "通过 SSH 隧道连接")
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

    private func sectionTitle(_ title: String) -> some View {
        Text(verbatim: title)
            .font(.system(size: LayoutMetrics.fontSizeBody, weight: .semibold))
            .foregroundStyle(theme.textSecondary.color)
    }

    private func field<Content: View>(
        _ title: String,
        width: CGFloat? = nil,
        @ViewBuilder content: () -> Content
    ) -> some View {
        VStack(alignment: .leading, spacing: 4) {
            Text(verbatim: title)
                .font(.system(size: LayoutMetrics.fontSizeSecondary))
                .foregroundStyle(theme.textDisabled.color)
            content()
        }
        .frame(minWidth: 0, maxWidth: width == nil ? .infinity : width, alignment: .leading)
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

    private func validationBanner(_ message: String) -> some View {
        HStack(alignment: .top, spacing: LayoutMetrics.spacingXS) {
            Image(systemName: "exclamationmark.triangle.fill")
                .font(.system(size: LayoutMetrics.fontSizeSecondary))
                .foregroundStyle(theme.warning.color)
            Text(verbatim: message)
                .font(.system(size: LayoutMetrics.fontSizeSecondary))
                .foregroundStyle(theme.warning.color)
                .fixedSize(horizontal: false, vertical: true)
            Spacer(minLength: 0)
        }
        .padding(LayoutMetrics.spacingXS)
        .frame(maxWidth: .infinity, alignment: .leading)
        .background(
            theme.warning.color.opacity(0.10),
            in: RoundedRectangle(cornerRadius: LayoutMetrics.cornerRadius)
        )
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

private extension View {
    func vncFieldBackground(theme: Theme) -> some View {
        self
            .padding(.horizontal, LayoutMetrics.spacingS)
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
}
