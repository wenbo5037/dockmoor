import DockmoorRPC
import DockmoorUI
import SwiftUI

/// RDP 服务器证书指纹确认浮层。
///
/// 由 RDP 连接流程在收到服务器证书事件时展示；用户必须明确选择“接受”或“拒绝”，
/// 不会自动接受（变化证书同样需要确认）。只读展示证书信息，不处理连接或凭据。
struct RDPCertificatePromptView: View {
    let prompt: RDPCertificatePrompt
    let onDecision: (Bool) -> Void

    @Environment(\.theme) private var theme

    var body: some View {
        ZStack {
            theme.windowBackground.color.opacity(0.82)
                .frame(maxWidth: .infinity, maxHeight: .infinity)

            VStack(alignment: .leading, spacing: LayoutMetrics.spacingM) {
                header
                Text(verbatim: "即将连接到 \(prompt.target)，请核对服务器出示的证书与 SHA-256 指纹：")
                    .font(.system(size: LayoutMetrics.fontSizeBody))
                    .foregroundStyle(theme.textSecondary.color)
                    .fixedSize(horizontal: false, vertical: true)

                certificateDetails
                if prompt.hasRiskFlag {
                    riskNotes
                }

                Text(verbatim: prompt.persistenceNote)
                    .font(.system(size: LayoutMetrics.fontSizeSecondary))
                    .foregroundStyle(theme.textSecondary.color)
                    .fixedSize(horizontal: false, vertical: true)
                Text(verbatim: prompt.verificationNote)
                    .font(.system(size: LayoutMetrics.fontSizeSecondary))
                    .foregroundStyle(theme.textSecondary.color)
                    .fixedSize(horizontal: false, vertical: true)

                actions
            }
            .padding(LayoutMetrics.spacingL)
            .frame(maxWidth: 620)
            .background(
                theme.overlayBackground.color,
                in: RoundedRectangle(cornerRadius: LayoutMetrics.cornerRadius)
            )
            .overlay(
                RoundedRectangle(cornerRadius: LayoutMetrics.cornerRadius)
                    .strokeBorder(
                        prompt.hasRiskFlag
                            ? theme.warning.color.opacity(0.85)
                            : theme.focusBorder.color.opacity(0.8),
                        lineWidth: LayoutMetrics.borderWidth
                    )
            )
            .padding(LayoutMetrics.spacingL)
        }
    }

    private var header: some View {
        HStack(spacing: LayoutMetrics.spacingXS) {
            Image(systemName: prompt.hasRiskFlag ? "exclamationmark.shield.fill" : "lock.shield.fill")
                .font(.system(size: LayoutMetrics.fontSizeGroupTitle))
                .foregroundStyle(
                    prompt.hasRiskFlag ? theme.warning.color : theme.focusBorder.color
                )
            Text(verbatim: prompt.title)
                .font(.system(size: LayoutMetrics.fontSizeGroupTitle, weight: .semibold))
                .foregroundStyle(theme.textPrimary.color)
            Spacer(minLength: 0)
            Text(verbatim: prompt.changed ? "证书已变化" : "首次确认")
                .font(.system(size: LayoutMetrics.fontSizeSecondary, weight: .medium))
                .foregroundStyle(
                    prompt.changed ? theme.warning.color : theme.textSecondary.color
                )
                .padding(.horizontal, LayoutMetrics.spacingXS)
                .frame(height: LayoutMetrics.minHitTarget)
                .background(
                    theme.inputBackground.color,
                    in: RoundedRectangle(cornerRadius: LayoutMetrics.cornerRadius)
                )
                .overlay(
                    RoundedRectangle(cornerRadius: LayoutMetrics.cornerRadius)
                        .strokeBorder(
                            prompt.changed
                                ? theme.warning.color.opacity(0.65)
                                : theme.inputBorder.color,
                            lineWidth: LayoutMetrics.borderWidth
                        )
                )
        }
    }

    private var certificateDetails: some View {
        VStack(alignment: .leading, spacing: LayoutMetrics.spacingXS) {
            detailRow(label: "目标", value: prompt.target, monospaced: false)
            if !prompt.commonName.isEmpty {
                detailRow(label: "通用名", value: prompt.commonName, monospaced: false)
            }
            detailRow(label: "SHA-256", value: prompt.formattedFingerprint, monospaced: true)
            if !prompt.issuer.isEmpty {
                detailRow(label: "颁发者", value: prompt.issuer, monospaced: false)
            }
            if !prompt.subject.isEmpty {
                detailRow(label: "主题", value: prompt.subject, monospaced: false)
            }
            if prompt.changed && !prompt.formattedOldFingerprint.isEmpty {
                Rectangle()
                    .fill(theme.panelBorder.color.opacity(0.55))
                    .frame(height: LayoutMetrics.structureLineWidth)
                detailRow(label: "旧指纹", value: prompt.formattedOldFingerprint, monospaced: true)
                if !prompt.oldSubject.isEmpty {
                    detailRow(label: "旧主题", value: prompt.oldSubject, monospaced: false)
                }
                if !prompt.oldIssuer.isEmpty {
                    detailRow(label: "旧颁发者", value: prompt.oldIssuer, monospaced: false)
                }
            }
        }
        .padding(LayoutMetrics.spacingS)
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

    private var riskNotes: some View {
        VStack(alignment: .leading, spacing: LayoutMetrics.spacingXS) {
            ForEach(Array(prompt.riskNotes.enumerated()), id: \.offset) { _, note in
                HStack(alignment: .firstTextBaseline, spacing: LayoutMetrics.spacingXS) {
                    Image(systemName: "exclamationmark.triangle.fill")
                        .font(.system(size: LayoutMetrics.fontSizeSecondary))
                        .foregroundStyle(theme.warning.color)
                    Text(verbatim: note)
                        .font(.system(size: LayoutMetrics.fontSizeSecondary))
                        .foregroundStyle(theme.warning.color)
                        .fixedSize(horizontal: false, vertical: true)
                }
            }
        }
        .padding(LayoutMetrics.spacingS)
        .frame(maxWidth: .infinity, alignment: .leading)
        .background(
            theme.inputBackground.color,
            in: RoundedRectangle(cornerRadius: LayoutMetrics.cornerRadius)
        )
        .overlay(
            RoundedRectangle(cornerRadius: LayoutMetrics.cornerRadius)
                .strokeBorder(theme.warning.color.opacity(0.65), lineWidth: LayoutMetrics.borderWidth)
        )
    }

    private var actions: some View {
        HStack(spacing: LayoutMetrics.spacingS) {
            Spacer(minLength: 0)
            Button {
                onDecision(false)
            } label: {
                Text(verbatim: "拒绝")
                    .font(.system(size: LayoutMetrics.fontSizeSecondary))
                    .foregroundStyle(theme.buttonForeground.color)
                    .padding(.horizontal, LayoutMetrics.spacingM)
                    .frame(minWidth: 72, minHeight: LayoutMetrics.controlHeight)
                    .background(
                        theme.inputBackground.color,
                        in: RoundedRectangle(cornerRadius: LayoutMetrics.cornerRadius)
                    )
                    .overlay(
                        RoundedRectangle(cornerRadius: LayoutMetrics.cornerRadius)
                            .strokeBorder(theme.error.color.opacity(0.65), lineWidth: LayoutMetrics.borderWidth)
                    )
            }
            .buttonStyle(.plain)
            .accessibilityLabel(Text(verbatim: "拒绝服务器证书"))

            Button {
                onDecision(true)
            } label: {
                Text(verbatim: prompt.acceptTitle)
                    .font(.system(size: LayoutMetrics.fontSizeSecondary, weight: .medium))
                    .foregroundStyle(theme.buttonForeground.color)
                    .padding(.horizontal, LayoutMetrics.spacingM)
                    .frame(minWidth: 110, minHeight: LayoutMetrics.controlHeight)
                    .background(
                        theme.buttonBackground.color,
                        in: RoundedRectangle(cornerRadius: LayoutMetrics.cornerRadius)
                    )
                    .overlay(
                        RoundedRectangle(cornerRadius: LayoutMetrics.cornerRadius)
                            .strokeBorder(theme.focusBorder.color.opacity(0.8), lineWidth: LayoutMetrics.borderWidth)
                    )
            }
            .buttonStyle(.plain)
            .accessibilityLabel(Text(verbatim: prompt.acceptTitle))
        }
    }

    private func detailRow(label: String, value: String, monospaced: Bool) -> some View {
        HStack(alignment: .firstTextBaseline, spacing: LayoutMetrics.spacingS) {
            Text(verbatim: label)
                .font(.system(size: LayoutMetrics.fontSizeSecondary))
                .foregroundStyle(theme.textSecondary.color)
                .frame(width: 64, alignment: .leading)
            Text(verbatim: value)
                .font(
                    monospaced
                        ? .system(size: LayoutMetrics.fontSizeBody, design: .monospaced)
                        : .system(size: LayoutMetrics.fontSizeBody)
                )
                .foregroundStyle(theme.textPrimary.color)
                .textSelection(.enabled)
                .fixedSize(horizontal: false, vertical: true)
        }
    }
}
