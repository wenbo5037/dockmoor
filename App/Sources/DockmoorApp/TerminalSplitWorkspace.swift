import AppKit
import DockmoorFrames
import DockmoorRPC
import DockmoorTerminal
import DockmoorUI
import SwiftUI

/// 分屏树计算出的窗格矩形与分隔线矩形（等分，不保存比例）。
private struct TerminalSplitLayoutResult {
    struct PaneFrame: Identifiable {
        let id: UUID
        let rect: CGRect
    }

    struct DividerFrame: Identifiable {
        let id: UUID
        let rect: CGRect
    }

    let panes: [PaneFrame]
    let dividers: [DividerFrame]

    func frame(for paneID: UUID) -> CGRect? {
        panes.first(where: { $0.id == paneID })?.rect
    }
}

private enum TerminalSplitLayoutCalculator {
    static func compute(
        node: TerminalSplitNode,
        size: CGSize,
        lineWidth: CGFloat
    ) -> TerminalSplitLayoutResult {
        var panes: [TerminalSplitLayoutResult.PaneFrame] = []
        var dividers: [TerminalSplitLayoutResult.DividerFrame] = []

        func visit(_ node: TerminalSplitNode, _ rect: CGRect) {
            switch node {
            case .pane(let id):
                panes.append(.init(id: id, rect: rect))
            case .split(let id, let axis, let first, let second):
                switch axis {
                case .horizontal:
                    let available = max(0, rect.width - lineWidth)
                    let half = available / 2
                    let firstRect = CGRect(x: rect.minX, y: rect.minY, width: half, height: rect.height)
                    let lineRect = CGRect(x: rect.minX + half, y: rect.minY, width: lineWidth, height: rect.height)
                    let secondRect = CGRect(
                        x: lineRect.maxX,
                        y: rect.minY,
                        width: available - half,
                        height: rect.height
                    )
                    dividers.append(.init(id: id, rect: lineRect))
                    visit(first, firstRect)
                    visit(second, secondRect)
                case .vertical:
                    let available = max(0, rect.height - lineWidth)
                    let half = available / 2
                    let firstRect = CGRect(x: rect.minX, y: rect.minY, width: rect.width, height: half)
                    let lineRect = CGRect(x: rect.minX, y: rect.minY + half, width: rect.width, height: lineWidth)
                    let secondRect = CGRect(
                        x: rect.minX,
                        y: lineRect.maxY,
                        width: rect.width,
                        height: available - half
                    )
                    dividers.append(.init(id: id, rect: lineRect))
                    visit(first, firstRect)
                    visit(second, secondRect)
                }
            }
        }

        visit(node, CGRect(origin: .zero, size: size))
        return TerminalSplitLayoutResult(panes: panes, dividers: dividers)
    }
}

/// 一个标签页的内容：把所有窗格放在同一个扁平 ZStack 中，按分屏树计算的位置和大小布局。
///
/// 使用扁平的 `ForEach(tab.panes)` 而不是递归嵌套视图，保证分屏树变化（把一个窗格再拆分、
/// 关闭某个窗格）时其他窗格的 SwiftUI 身份与底层 SwiftTerm NSView 都不被重建，
/// 终端历史与画面不会丢失。
struct TerminalTabContentView: View {
    let tab: TerminalTab
    let isActiveTab: Bool
    let configuration: TerminalViewConfiguration
    let onClosePane: (TerminalPane) -> Void
    let onCloseTab: () -> Void

    @Environment(\.theme) private var theme

    var body: some View {
        // 在 body 中先读取可观察属性，确保分屏树、窗格集合与活动窗格变化都能触发刷新。
        let panes = tab.panes
        let splitNode = tab.layout
        let activePaneID = tab.activePaneID
        let showPaneFocus = panes.count > 1

        GeometryReader { proxy in
            let layout = TerminalSplitLayoutCalculator.compute(
                node: splitNode,
                size: proxy.size,
                lineWidth: LayoutMetrics.structureLineWidth
            )
            ZStack(alignment: .topLeading) {
                ForEach(panes) { pane in
                    if let rect = layout.frame(for: pane.id) {
                        TerminalPaneContainerView(
                            tab: tab,
                            pane: pane,
                            isActiveTab: isActiveTab,
                            isFocused: showPaneFocus && activePaneID == pane.id,
                            showFocusBorder: showPaneFocus,
                            configuration: configuration,
                            onClosePane: { onClosePane(pane) },
                            onCloseTab: onCloseTab
                        )
                        .frame(width: rect.width, height: rect.height)
                        .offset(x: rect.minX, y: rect.minY)
                    }
                }

                ForEach(layout.dividers) { divider in
                    Rectangle()
                        .fill(theme.panelBorder.color.opacity(0.55))
                        .frame(width: divider.rect.width, height: divider.rect.height)
                        .offset(x: divider.rect.minX, y: divider.rect.minY)
                        .allowsHitTesting(false)
                }
            }
            .frame(width: proxy.size.width, height: proxy.size.height, alignment: .topLeading)
        }
    }
}

/// 单个终端窗格：终端渲染 + 该窗格自己的状态/主机指纹确认浮层 + 焦点边框。
private struct TerminalPaneContainerView: View {
    let tab: TerminalTab
    let pane: TerminalPane
    let isActiveTab: Bool
    let isFocused: Bool
    let showFocusBorder: Bool
    let configuration: TerminalViewConfiguration
    let onClosePane: () -> Void
    let onCloseTab: () -> Void

    @Environment(CoreService.self) private var core
    @Environment(SettingsStore.self) private var settings
    @Environment(\.theme) private var theme

    var body: some View {
        ZStack {
            if pane.kind.isVNC {
                DockmoorVNCFrameView(surface: pane.frameSurface)
                    .frame(maxWidth: .infinity, maxHeight: .infinity)
            } else if pane.kind.isRDP {
                DockmoorFrameView(surface: pane.frameSurface)
                    .frame(maxWidth: .infinity, maxHeight: .infinity)
            } else {
                TerminalEmulatorView(
                    surface: pane.surface,
                    theme: theme,
                    configuration: configuration,
                    renderingActive: isActiveTab
                )
                .padding(CGFloat(settings.settings.appearance.terminalPadding))
            }

            paneOverlay
        }
        .frame(maxWidth: .infinity, maxHeight: .infinity)
        .background(theme.windowBackground.color)
        .overlay {
            if showFocusBorder {
                Rectangle()
                    .strokeBorder(
                        isFocused
                            ? theme.focusBorder.color
                            : theme.panelBorder.color.opacity(0.55),
                        lineWidth: LayoutMetrics.borderWidth
                    )
                    .allowsHitTesting(false)
            }
        }
        .overlay(alignment: .topTrailing) {
            if pane.kind.isVNC, case .connected = pane.state {
                HStack(spacing: 4) {
                    Image(systemName: "lock.fill")
                    Text(verbatim: "VNC · SSH 隧道")
                }
                .font(.system(size: LayoutMetrics.fontSizeSecondary, weight: .medium))
                .foregroundStyle(theme.success.color)
                .padding(.horizontal, LayoutMetrics.spacingXS)
                .frame(height: 22)
                .background(
                    theme.overlayBackground.color.opacity(0.92),
                    in: RoundedRectangle(cornerRadius: LayoutMetrics.cornerRadius)
                )
                .overlay(
                    RoundedRectangle(cornerRadius: LayoutMetrics.cornerRadius)
                        .strokeBorder(theme.success.color.opacity(0.45), lineWidth: LayoutMetrics.borderWidth)
                )
                .padding(LayoutMetrics.spacingXS)
                .allowsHitTesting(false)
                .help("当前 VNC 流量经 SSH 隧道转发，helper 只连接 127.0.0.1 本地端口")
            } else if pane.kind.isTelnet, case .connected = pane.state {
                HStack(spacing: 4) {
                    Image(systemName: "lock.open")
                    Text(verbatim: "Telnet · 明文")
                }
                .font(.system(size: LayoutMetrics.fontSizeSecondary, weight: .medium))
                .foregroundStyle(theme.warning.color)
                .padding(.horizontal, LayoutMetrics.spacingXS)
                .frame(height: 22)
                .background(
                    theme.overlayBackground.color.opacity(0.92),
                    in: RoundedRectangle(cornerRadius: LayoutMetrics.cornerRadius)
                )
                .overlay(
                    RoundedRectangle(cornerRadius: LayoutMetrics.cornerRadius)
                        .strokeBorder(theme.warning.color.opacity(0.45), lineWidth: LayoutMetrics.borderWidth)
                )
                .padding(LayoutMetrics.spacingXS)
                .allowsHitTesting(false)
                .help("当前 Telnet 会话为明文连接，不提供加密与服务器身份校验")
            }
        }
    }

    @ViewBuilder
    private var paneOverlay: some View {
        switch pane.state {
        case .starting:
            if let config = serialConfig {
                stateOverlayCard(
                    title: "正在打开串口 \(config.port)…",
                    detail: serialParamsSummary(config),
                    tint: theme.warning
                )
            } else {
                stateOverlayCard(
                    title: "正在准备本地终端…",
                    detail: nil,
                    tint: theme.warning
                )
            }
        case .connecting:
            if pane.kind.isVNC {
                if let prompt = pane.hostKeyPrompt {
                    HostKeyPromptView(prompt: prompt) { accept in
                        Task { @MainActor in
                            await pane.respondHostKey(accept: accept)
                        }
                    }
                } else {
                    stateOverlayCard(
                        title: "正在通过 SSH 隧道连接 \(pane.title)…",
                        detail: "建立 SSH 本地转发，等待远端 VNC 认证与首帧画面",
                        tint: theme.warning
                    )
                }
            } else if pane.kind.isRDP {
                if let prompt = pane.rdpCertificatePrompt {
                    RDPCertificatePromptView(prompt: prompt) { accept in
                        Task { @MainActor in
                            await pane.respondRDPCertificate(accept: accept)
                        }
                    }
                } else {
                    stateOverlayCard(
                        title: "正在连接 \(pane.title)…",
                        detail: "正在确认服务器证书并建立 RDP（NLA + TLS）会话",
                        tint: theme.warning
                    )
                }
            } else if pane.kind.isTelnet {
                stateOverlayCard(
                    title: "正在连接 \(pane.title)…",
                    detail: "正在建立 Telnet 明文连接（无传输加密、不校验服务器身份）",
                    tint: theme.warning
                )
            } else if let prompt = pane.hostKeyPrompt {
                HostKeyPromptView(prompt: prompt) { accept in
                    Task { @MainActor in
                        await pane.respondHostKey(accept: accept)
                    }
                }
            } else {
                stateOverlayCard(
                    title: "正在连接 \(pane.title)…",
                    detail: "正在预检主机密钥并建立 SSH 会话",
                    tint: theme.warning
                )
            }
        case .failed(let message):
            let isSerial = serialConfig != nil
            let isRDP = pane.kind.isRDP
            let isTelnet = pane.kind.isTelnet
            let isVNC = pane.kind.isVNC
            let retryTitle: String? = (isRDP || isTelnet || isVNC)
                ? "重新连接"
                : (isSerial ? "重新打开" : nil)
            let retryAction: (() -> Void)? = isVNC
                ? {
                    Task { @MainActor in
                        await pane.restartVNC(core: core)
                    }
                }
                : (isRDP
                    ? {
                        Task { @MainActor in
                            await pane.restartRDP(core: core)
                        }
                    }
                    : (isTelnet
                        ? {
                            Task { @MainActor in
                                await pane.restartTelnet(core: core)
                            }
                        }
                        : (isSerial
                            ? {
                                Task { @MainActor in
                                    await pane.reopenSerial(core: core)
                                }
                            }
                            : nil)))
            let title: String = isVNC
                ? (pane.vncConnectedOnce ? "VNC 连接已断开" : "VNC 连接失败")
                : (isRDP
                    ? (pane.rdpConnectedOnce ? "RDP 连接已断开" : "RDP 连接失败")
                    : (isTelnet
                        ? (pane.telnetConnectedOnce ? "Telnet 连接已断开" : "Telnet 连接失败")
                        : (isSerial
                            ? (pane.serialConnectedOnce ? "串口已断开" : "串口打开失败")
                            : "连接失败")))
            let retryHelp: String? = isVNC
                ? "重新通过 SSH 隧道连接该 VNC 会话（只影响当前标签）"
                : (isRDP
                    ? "重新连接该 RDP 会话（只影响当前标签）"
                    : (isTelnet
                        ? "重新连接该 Telnet 会话（只影响当前标签；明文协议）"
                        : nil))
            failedOverlay(
                title: title,
                message: message,
                closeTitle: tab.panes.count > 1 ? "关闭窗格" : "关闭标签",
                retryTitle: retryTitle,
                retryHelp: retryHelp,
                onRetry: retryAction,
                onClose: tab.panes.count > 1 ? onClosePane : onCloseTab
            )
        case .idle, .connected, .exited:
            EmptyView()
        }
    }

    private func stateOverlayCard(title: String, detail: String?, tint: ThemeColor) -> some View {
        ZStack {
            theme.windowBackground.color.opacity(0.72)
                .frame(maxWidth: .infinity, maxHeight: .infinity)

            VStack(spacing: LayoutMetrics.spacingS) {
                HStack(spacing: LayoutMetrics.spacingXS) {
                    Circle()
                        .fill(tint.color)
                        .frame(width: 8, height: 8)
                    Text(verbatim: title)
                        .font(.system(size: LayoutMetrics.fontSizeGroupTitle, weight: .medium))
                        .foregroundStyle(theme.textPrimary.color)
                        .multilineTextAlignment(.center)
                }
                if let detail {
                    Text(verbatim: detail)
                        .font(.system(size: LayoutMetrics.fontSizeSecondary))
                        .foregroundStyle(theme.textSecondary.color)
                        .multilineTextAlignment(.center)
                }
            }
            .padding(LayoutMetrics.spacingL)
            .background(
                theme.overlayBackground.color,
                in: RoundedRectangle(cornerRadius: LayoutMetrics.cornerRadius)
            )
            .overlay(
                RoundedRectangle(cornerRadius: LayoutMetrics.cornerRadius)
                    .strokeBorder(theme.panelBorder.color, lineWidth: LayoutMetrics.borderWidth)
            )
            .padding(LayoutMetrics.spacingL)
        }
    }

    private var serialConfig: SerialSessionConfig? {
        if case .serial(let config) = pane.kind {
            return config
        }
        return nil
    }

    private func serialParamsSummary(_ config: SerialSessionConfig) -> String {
        let parity: String
        switch config.parity {
        case "none": parity = "N"
        case "odd": parity = "O"
        case "even": parity = "E"
        case "mark": parity = "M"
        case "space": parity = "S"
        default: parity = config.parity.uppercased()
        }
        let base = "\(config.baudRate) \(config.dataBits)\(parity)\(config.stopBits)"
        switch config.flowControl {
        case "none": return base + " · 无流控"
        case "rtscts": return base + " · RTS/CTS 流控"
        case "xonxoff": return base + " · XON/XOFF 流控"
        default: return base + " · \(config.flowControl)"
        }
    }

    private func failedOverlay(
        title: String,
        message: String,
        closeTitle: String,
        retryTitle: String? = nil,
        retryHelp: String? = nil,
        onRetry: (() -> Void)? = nil,
        onClose: @escaping () -> Void
    ) -> some View {
        ZStack {
            theme.windowBackground.color.opacity(0.78)
                .frame(maxWidth: .infinity, maxHeight: .infinity)

            VStack(spacing: LayoutMetrics.spacingS) {
                HStack(spacing: LayoutMetrics.spacingXS) {
                    Image(systemName: "exclamationmark.triangle.fill")
                        .font(.system(size: LayoutMetrics.fontSizeGroupTitle))
                        .foregroundStyle(theme.error.color)
                    Text(verbatim: title)
                        .font(.system(size: LayoutMetrics.fontSizeGroupTitle, weight: .semibold))
                        .foregroundStyle(theme.error.color)
                }
                Text(verbatim: message)
                    .font(.system(size: LayoutMetrics.fontSizeBody))
                    .foregroundStyle(theme.textPrimary.color)
                    .multilineTextAlignment(.center)
                    .textSelection(.enabled)
                    .fixedSize(horizontal: false, vertical: true)
                HStack(spacing: LayoutMetrics.spacingS) {
                    Spacer(minLength: 0)
                    Button(action: onClose) {
                        Text(verbatim: closeTitle)
                            .font(.system(size: LayoutMetrics.fontSizeSecondary))
                            .foregroundStyle(theme.buttonForeground.color)
                            .padding(.horizontal, LayoutMetrics.spacingS)
                            .frame(height: LayoutMetrics.toolbarButtonHeight)
                            .background(
                                theme.buttonBackground.color,
                                in: RoundedRectangle(cornerRadius: LayoutMetrics.cornerRadius)
                            )
                    }
                    .buttonStyle(.plain)

                    if let retryTitle, let onRetry {
                        Button(action: onRetry) {
                            Text(verbatim: retryTitle)
                                .font(.system(size: LayoutMetrics.fontSizeSecondary, weight: .medium))
                                .foregroundStyle(theme.buttonForeground.color)
                                .padding(.horizontal, LayoutMetrics.spacingS)
                                .frame(height: LayoutMetrics.toolbarButtonHeight)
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
                        .help(retryHelp ?? "重新打开该串口会话")
                    }
                }
            }
            .padding(LayoutMetrics.spacingL)
            .frame(maxWidth: 560)
            .background(
                theme.overlayBackground.color,
                in: RoundedRectangle(cornerRadius: LayoutMetrics.cornerRadius)
            )
            .overlay(
                RoundedRectangle(cornerRadius: LayoutMetrics.cornerRadius)
                    .strokeBorder(theme.error.color.opacity(0.65), lineWidth: LayoutMetrics.borderWidth)
            )
            .padding(LayoutMetrics.spacingL)
        }
    }
}

/// 首次连接主机时的指纹确认浮层：用户必须明确接受或拒绝，接受后由系统 ssh 写入 known_hosts。
struct HostKeyPromptView: View {
    let prompt: RPCPendingHostKey
    let onDecision: (Bool) -> Void

    @Environment(\.theme) private var theme

    var body: some View {
        ZStack {
            theme.windowBackground.color.opacity(0.82)
                .frame(maxWidth: .infinity, maxHeight: .infinity)

            VStack(alignment: .leading, spacing: LayoutMetrics.spacingM) {
                HStack(spacing: LayoutMetrics.spacingXS) {
                    Image(systemName: "key.horizontal.fill")
                        .font(.system(size: LayoutMetrics.fontSizeGroupTitle))
                        .foregroundStyle(theme.focusBorder.color)
                    Text(verbatim: "确认主机指纹")
                        .font(.system(size: LayoutMetrics.fontSizeGroupTitle, weight: .semibold))
                        .foregroundStyle(theme.textPrimary.color)
                }

                Text(verbatim: "首次连接 \(prompt.target)（\(prompt.host)）。请核对以下密钥类型与指纹：")
                    .font(.system(size: LayoutMetrics.fontSizeBody))
                    .foregroundStyle(theme.textSecondary.color)
                    .fixedSize(horizontal: false, vertical: true)

                VStack(alignment: .leading, spacing: LayoutMetrics.spacingXS) {
                    detailRow(label: "密钥类型", value: prompt.keyType, monospaced: false)
                    detailRow(label: "指纹", value: prompt.fingerprint, monospaced: true)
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

                Text(verbatim: "接受后会写入 known_hosts；拒绝则不保存并中止连接。如指纹与预期不符，请选择拒绝。")
                    .font(.system(size: LayoutMetrics.fontSizeSecondary))
                    .foregroundStyle(theme.textSecondary.color)
                    .fixedSize(horizontal: false, vertical: true)

                HStack(spacing: LayoutMetrics.spacingS) {
                    Spacer(minLength: 0)
                    Button {
                        onDecision(false)
                    } label: {
                        Text(verbatim: "拒绝")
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
                                    .strokeBorder(theme.error.color.opacity(0.65), lineWidth: LayoutMetrics.borderWidth)
                            )
                    }
                    .buttonStyle(.plain)

                    Button {
                        onDecision(true)
                    } label: {
                        Text(verbatim: "接受并连接")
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
                    }
                    .buttonStyle(.plain)
                }
            }
            .padding(LayoutMetrics.spacingL)
            .frame(maxWidth: 580)
            .background(
                theme.overlayBackground.color,
                in: RoundedRectangle(cornerRadius: LayoutMetrics.cornerRadius)
            )
            .overlay(
                RoundedRectangle(cornerRadius: LayoutMetrics.cornerRadius)
                    .strokeBorder(theme.focusBorder.color.opacity(0.8), lineWidth: LayoutMetrics.borderWidth)
            )
            .padding(LayoutMetrics.spacingL)
        }
    }

    private func detailRow(label: String, value: String, monospaced: Bool) -> some View {
        HStack(alignment: .firstTextBaseline, spacing: LayoutMetrics.spacingS) {
            Text(verbatim: label)
                .font(.system(size: LayoutMetrics.fontSizeSecondary))
                .foregroundStyle(theme.textSecondary.color)
                .frame(width: 56, alignment: .leading)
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