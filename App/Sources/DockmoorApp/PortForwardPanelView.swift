import DockmoorRPC
import DockmoorUI
import SwiftUI

/// 右侧端口转发面板：状态列表 + 新增 / 取消操作。
struct PortForwardPanelView: View {
    @Environment(PortForwardController.self) private var forwards
    @Environment(TerminalSessionController.self) private var terminal
    @Environment(\.theme) private var theme

    var body: some View {
        VStack(spacing: 0) {
            header
            Rectangle()
                .fill(theme.panelBorder.color.opacity(0.55))
                .frame(height: LayoutMetrics.structureLineWidth)
            content
        }
        .background(theme.panelBackground.color)
        .sheet(item: draftBinding) { draft in
            PortForwardEditorSheet(draft: draft)
        }
    }

    private var draftBinding: Binding<PortForwardDraft?> {
        Binding(
            get: { forwards.draft },
            set: { newValue in
                if newValue == nil {
                    forwards.cancelDraft()
                }
            }
        )
    }

    // MARK: - 头部

    private var header: some View {
        VStack(spacing: 0) {
            titleRow
            Rectangle()
                .fill(theme.panelBorder.color.opacity(0.35))
                .frame(height: LayoutMetrics.structureLineWidth)
            actionToolbar
        }
        .background(theme.titleBarBackground.color.opacity(0.45))
    }

    private var titleRow: some View {
        HStack(spacing: LayoutMetrics.spacingXS) {
            Text(verbatim: "端口转发")
                .font(.system(size: LayoutMetrics.fontSizeGroupTitle, weight: .medium))
                .foregroundStyle(theme.textPrimary.color)
                .lineLimit(1)

            if !forwards.forwardings.isEmpty {
                Text(verbatim: "\(forwards.activeCount)/\(forwards.forwardings.count)")
                    .font(.system(size: 11, weight: .medium, design: .monospaced))
                    .foregroundStyle(theme.textSecondary.color)
                    .padding(.horizontal, 6)
                    .frame(height: 20)
                    .background(
                        theme.badgeBackground.color,
                        in: Capsule()
                    )
                    .help("运行中 / 全部转发")
            }

            Spacer(minLength: 0)

            Button {
                openDraft()
            } label: {
                HStack(spacing: 4) {
                    Image(systemName: "plus")
                        .font(.system(size: 11, weight: .semibold))
                    Text(verbatim: "新增")
                        .font(.system(size: LayoutMetrics.fontSizeSecondary, weight: .medium))
                }
                .foregroundStyle(theme.buttonForeground.color)
                .padding(.horizontal, LayoutMetrics.spacingXS)
                .frame(height: LayoutMetrics.minHitTarget)
                .background(
                    theme.buttonBackground.color,
                    in: RoundedRectangle(cornerRadius: LayoutMetrics.cornerRadius)
                )
                .overlay(
                    RoundedRectangle(cornerRadius: LayoutMetrics.cornerRadius)
                        .strokeBorder(theme.panelBorder.color.opacity(0.7), lineWidth: LayoutMetrics.borderWidth)
                )
            }
            .buttonStyle(.plain)
            .help("新增端口转发")
            .accessibilityLabel("新增端口转发")
        }
        .padding(.horizontal, LayoutMetrics.panelInset)
        .frame(height: 38)
    }

    private var actionToolbar: some View {
        HStack(spacing: 6) {
            Button {
                Task { @MainActor in
                    await forwards.refresh()
                }
            } label: {
                HStack(spacing: 4) {
                    Image(systemName: "arrow.clockwise")
                        .font(.system(size: 11, weight: .medium))
                    Text(verbatim: "刷新状态")
                        .font(.system(size: 11, weight: .medium))
                }
                .foregroundStyle(forwards.isLoading ? theme.textDisabled.color : theme.textSecondary.color)
                .padding(.horizontal, 6)
                .frame(height: 24)
                .background(theme.badgeBackground.color.opacity(0.65), in: Capsule())
                .contentShape(Capsule())
            }
            .buttonStyle(.plain)
            .disabled(forwards.isLoading)
            .help("刷新端口转发状态")
            .accessibilityLabel("刷新端口转发状态")

            Spacer(minLength: 0)

            if !forwards.forwardings.isEmpty {
                Text(verbatim: "SSH 端口转发")
                    .font(.system(size: 10))
                    .foregroundStyle(theme.textSecondary.color.opacity(0.85))
                    .lineLimit(1)
            }
        }
        .padding(.horizontal, LayoutMetrics.panelInset)
        .frame(height: 34)
    }

    private func openDraft() {
        let host = terminal.selectedTab?.activePane?.host
        let prefill = host.map {
            PortForwardPrefill(target: $0.hostname, user: $0.username, port: $0.port, hostID: $0.id)
        }
        forwards.beginDraft(prefill: prefill)
    }

    // MARK: - 内容

    private var content: some View {
        ScrollView {
            VStack(alignment: .leading, spacing: LayoutMetrics.spacingS) {
                if let error = forwards.errorMessage {
                    errorBanner(error)
                }

                if forwards.forwardings.isEmpty {
                    emptyState
                } else {
                    ForEach(forwards.forwardings) { info in
                        ForwardRowView(
                            info: info,
                            isCanceling: forwards.cancelingIDs.contains(info.id),
                            onCancel: {
                                Task { @MainActor in
                                    await forwards.cancelForward(id: info.id)
                                }
                            }
                        )
                    }

                    Text(verbatim: "优先复用已有 SSH 主连接（ControlMaster）；没有可用主连接或复用失败时启动独立 ssh 进程。首次独立连接前需完成主机指纹确认。")
                        .font(.system(size: 11))
                        .foregroundStyle(theme.textSecondary.color.opacity(0.9))
                        .fixedSize(horizontal: false, vertical: true)
                        .padding(.top, 2)
                }
            }
            .padding(LayoutMetrics.panelInset)
            .frame(maxWidth: .infinity, alignment: .leading)
        }
        .frame(maxWidth: .infinity, maxHeight: .infinity, alignment: .top)
    }

    private var emptyState: some View {
        VStack(spacing: LayoutMetrics.spacingXS) {
            Image(systemName: "arrow.left.arrow.right.circle")
                .font(.system(size: 30, weight: .light))
                .foregroundStyle(theme.focusBorder.color.opacity(0.85))
                .padding(.top, LayoutMetrics.spacingL)
            Text(verbatim: "暂无端口转发")
                .font(.system(size: LayoutMetrics.fontSizeBody, weight: .medium))
                .foregroundStyle(theme.textPrimary.color)
            Text(verbatim: "支持本地转发（-L）、远程转发（-R）与 SOCKS 动态代理（-D）。")
                .font(.system(size: LayoutMetrics.fontSizeSecondary))
                .foregroundStyle(theme.textSecondary.color)
                .multilineTextAlignment(.center)
                .fixedSize(horizontal: false, vertical: true)
            Button {
                openDraft()
            } label: {
                HStack(spacing: 5) {
                    Image(systemName: "plus")
                        .font(.system(size: 11, weight: .semibold))
                    Text(verbatim: "新增转发…")
                        .font(.system(size: LayoutMetrics.fontSizeSecondary, weight: .medium))
                }
                .foregroundStyle(theme.listSelectionForeground.color)
                .padding(.horizontal, LayoutMetrics.spacingS)
                .frame(height: LayoutMetrics.minHitTarget)
                .background(
                    theme.badgeBackground.color,
                    in: RoundedRectangle(cornerRadius: LayoutMetrics.cornerRadius)
                )
                .overlay(
                    RoundedRectangle(cornerRadius: LayoutMetrics.cornerRadius)
                        .strokeBorder(theme.focusBorder.color.opacity(0.55), lineWidth: LayoutMetrics.borderWidth)
                )
            }
            .buttonStyle(.plain)
            .padding(.top, LayoutMetrics.spacingXS)
            .help("新增端口转发")
        }
        .frame(maxWidth: .infinity)
        .padding(.bottom, LayoutMetrics.spacingM)
    }

    private func errorBanner(_ message: String) -> some View {
        HStack(alignment: .top, spacing: 6) {
            Image(systemName: "exclamationmark.triangle.fill")
                .font(.system(size: 11))
                .foregroundStyle(theme.error.color)
            Text(verbatim: message)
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

/// 单条端口转发卡片：类型、状态、端点摘要、执行模式与取消 / 移除按钮。
private struct ForwardRowView: View {
    let info: RPCForwardInfo
    let isCanceling: Bool
    let onCancel: () -> Void

    @Environment(\.theme) private var theme

    private var kind: PortForwardKind {
        PortForwardKind(rawValue: info.kind) ?? .local
    }

    private var isActive: Bool {
        info.state == "active"
    }

    private var stateText: String {
        switch info.state {
        case "active": return "运行中"
        case "failed": return "已停止"
        default: return info.state
        }
    }

    private var modeText: String {
        switch info.mode {
        case "mux":
            return "复用 ControlMaster"
        case "process":
            if info.pid > 0 {
                return "独立 ssh 进程 · PID \(info.pid)"
            }
            return "独立 ssh 进程"
        default:
            return info.mode
        }
    }

    private var endpointSummary: String {
        let listen = Self.endpoint(host: info.listenHost, port: info.listenPort)
        switch kind {
        case .local:
            let dest = Self.endpoint(host: info.destHost ?? "", port: info.destPort ?? 0)
            return "\(listen) → \(dest)"
        case .remote:
            let dest = Self.endpoint(host: info.destHost ?? "", port: info.destPort ?? 0)
            return "远端 \(listen) → \(dest)"
        case .dynamic:
            return "SOCKS \(listen)"
        }
    }

    private static func endpoint(host: String, port: Int) -> String {
        if host.contains(":") && !host.hasPrefix("[") {
            return "[\(host)]:\(port)"
        }
        return "\(host):\(port)"
    }

    var body: some View {
        VStack(alignment: .leading, spacing: 6) {
            HStack(spacing: 6) {
                Text(verbatim: kind.badge)
                    .font(.system(size: 11, weight: .semibold))
                    .foregroundStyle(theme.focusBorder.color)
                    .padding(.horizontal, 6)
                    .frame(height: 20)
                    .background(
                        theme.badgeBackground.color,
                        in: RoundedRectangle(cornerRadius: 4)
                    )

                HStack(spacing: 4) {
                    Circle()
                        .fill((isActive ? theme.success : theme.error).color)
                        .frame(width: 6, height: 6)
                    Text(verbatim: stateText)
                        .font(.system(size: 11))
                        .foregroundStyle(isActive ? theme.textSecondary.color : theme.error.color)
                }

                Spacer(minLength: 0)

                Button(action: onCancel) {
                    Text(verbatim: isCanceling ? "处理中…" : (isActive ? "取消" : "移除"))
                        .font(.system(size: 11, weight: .medium))
                        .foregroundStyle(isCanceling ? theme.textDisabled.color : theme.buttonForeground.color)
                        .padding(.horizontal, 8)
                        .frame(minHeight: LayoutMetrics.minHitTarget)
                        .background(
                            theme.buttonBackground.color,
                            in: RoundedRectangle(cornerRadius: 5)
                        )
                        .overlay(
                            RoundedRectangle(cornerRadius: 5)
                                .strokeBorder(theme.panelBorder.color.opacity(0.7), lineWidth: LayoutMetrics.borderWidth)
                        )
                }
                .buttonStyle(.plain)
                .disabled(isCanceling)
                .help(isActive ? "取消该端口转发" : "移除该失败条目")
            }

            Text(verbatim: endpointSummary)
                .font(.system(size: LayoutMetrics.fontSizeSecondary, weight: .medium, design: .monospaced))
                .foregroundStyle(theme.textPrimary.color)
                .fixedSize(horizontal: false, vertical: true)

            Text(verbatim: "SSH 目标：\(info.target)")
                .font(.system(size: LayoutMetrics.fontSizeSecondary))
                .foregroundStyle(theme.textSecondary.color)
                .lineLimit(2)

            Text(verbatim: modeText)
                .font(.system(size: 11))
                .foregroundStyle(theme.textSecondary.color.opacity(0.9))

            if let error = info.error, !error.isEmpty {
                Text(verbatim: error)
                    .font(.system(size: 11))
                    .foregroundStyle(theme.error.color)
                    .fixedSize(horizontal: false, vertical: true)
                    .padding(.top, 1)
            }
        }
        .padding(10)
        .frame(maxWidth: .infinity, alignment: .leading)
        .background(
            theme.inputBackground.color.opacity(0.75),
            in: RoundedRectangle(cornerRadius: LayoutMetrics.cornerRadius)
        )
        .overlay(
            RoundedRectangle(cornerRadius: LayoutMetrics.cornerRadius)
                .strokeBorder(
                    isActive ? theme.panelBorder.color.opacity(0.65) : theme.error.color.opacity(0.45),
                    lineWidth: LayoutMetrics.borderWidth
                )
        )
    }
}

/// 新增端口转发表单（Sheet）。
struct PortForwardEditorSheet: View {
    let draft: PortForwardDraft

    @Environment(PortForwardController.self) private var forwards
    @Environment(HostListController.self) private var hosts
    @Environment(\.theme) private var theme

    var body: some View {
        VStack(spacing: 0) {
            header
            Rectangle()
                .fill(theme.panelBorder.color.opacity(0.55))
                .frame(height: LayoutMetrics.structureLineWidth)

            ScrollView {
                VStack(alignment: .leading, spacing: LayoutMetrics.spacingM) {
                    connectionSection
                    forwardSection
                    noteCard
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
        .frame(width: 560, height: 620)
        .background(theme.windowBackground.color)
        .overlay {
            if let prompt = draft.hostKeyPrompt {
                HostKeyPromptView(prompt: prompt) { accept in
                    Task { @MainActor in
                        await forwards.respondHostKey(accept: accept)
                    }
                }
            }
        }
        .preferredColorScheme(.dark)
    }

    // MARK: - 头部

    private var header: some View {
        HStack(spacing: LayoutMetrics.spacingXS) {
            Image(systemName: "arrow.left.arrow.right")
                .font(.system(size: LayoutMetrics.fontSizeGroupTitle))
                .foregroundStyle(theme.focusBorder.color)
            Text(verbatim: "新增端口转发")
                .font(.system(size: LayoutMetrics.fontSizeGroupTitle, weight: .semibold))
                .foregroundStyle(theme.textPrimary.color)
            Spacer(minLength: 0)
            Button {
                forwards.cancelDraft()
            } label: {
                Image(systemName: "xmark")
                    .font(.system(size: LayoutMetrics.fontSizeSecondary, weight: .medium))
                    .foregroundStyle(theme.textSecondary.color)
                    .frame(width: LayoutMetrics.minHitTarget, height: LayoutMetrics.minHitTarget)
                    .contentShape(Rectangle())
            }
            .buttonStyle(.plain)
            .disabled(draft.isSaving && draft.hostKeyPrompt == nil)
            .help("关闭")
            .accessibilityLabel("关闭")
        }
        .padding(.horizontal, LayoutMetrics.spacingM)
        .frame(height: 44)
        .background(theme.titleBarBackground.color)
    }

    // MARK: - SSH 连接

    private var connectionSection: some View {
        VStack(alignment: .leading, spacing: LayoutMetrics.spacingS) {
            HStack(spacing: LayoutMetrics.spacingS) {
                sectionTitle("SSH 连接")
                Spacer(minLength: 0)
                if !hosts.hosts.isEmpty {
                    Menu {
                        ForEach(hosts.hosts) { host in
                            Button {
                                draft.apply(host: host)
                            } label: {
                                Text(verbatim: "\(host.name) · \(host.username)@\(host.hostname):\(host.port)")
                            }
                        }
                    } label: {
                        HStack(spacing: 4) {
                            Image(systemName: "server.rack")
                                .font(.system(size: 11))
                            Text(verbatim: "从主机库填入")
                                .font(.system(size: LayoutMetrics.fontSizeSecondary))
                            Image(systemName: "chevron.down")
                                .font(.system(size: 9, weight: .medium))
                        }
                        .foregroundStyle(theme.textSecondary.color)
                        .padding(.horizontal, 6)
                        .frame(minHeight: LayoutMetrics.minHitTarget)
                    }
                    .menuStyle(.borderlessButton)
                    .menuIndicator(.hidden)
                    .fixedSize()
                    .help("从主机库填入连接信息")
                }
            }

            field("目标", required: true) {
                TextField(
                    "",
                    text: Binding(get: { draft.target }, set: { draft.target = $0 }),
                    prompt: Text(verbatim: "主机名、IP 或 ssh config 别名")
                        .foregroundStyle(theme.textDisabled.color)
                )
                .textFieldStyle(.plain)
                .font(.system(size: LayoutMetrics.fontSizeBody))
                .foregroundStyle(theme.textPrimary.color)
                .portForwardFieldBackground(theme: theme)
                .accessibilityLabel("目标")
            }

            HStack(alignment: .top, spacing: LayoutMetrics.spacingS) {
                field("用户名（可选）") {
                    TextField(
                        "",
                        text: Binding(get: { draft.username }, set: { draft.username = $0 }),
                        prompt: Text(verbatim: "留空使用 ssh config 或当前用户")
                            .foregroundStyle(theme.textDisabled.color)
                    )
                    .textFieldStyle(.plain)
                    .font(.system(size: LayoutMetrics.fontSizeBody))
                    .foregroundStyle(theme.textPrimary.color)
                    .portForwardFieldBackground(theme: theme)
                    .accessibilityLabel("用户名")
                }
                field("SSH 端口（可选）") {
                    TextField(
                        "",
                        text: Binding(get: { draft.portText }, set: { draft.portText = $0 }),
                        prompt: Text(verbatim: "22")
                            .foregroundStyle(theme.textDisabled.color)
                    )
                    .textFieldStyle(.plain)
                    .font(.system(size: LayoutMetrics.fontSizeBody))
                    .foregroundStyle(theme.textPrimary.color)
                    .portForwardFieldBackground(theme: theme)
                    .accessibilityLabel("SSH 端口")
                }
                .frame(width: 150)
            }

            field("SSH config 路径（可选）") {
                TextField(
                    "",
                    text: Binding(get: { draft.configPath }, set: { draft.configPath = $0 }),
                    prompt: Text(verbatim: "留空使用默认 ~/.ssh/config；需绝对路径")
                        .foregroundStyle(theme.textDisabled.color)
                )
                .textFieldStyle(.plain)
                .font(.system(size: LayoutMetrics.fontSizeBody))
                .foregroundStyle(theme.textPrimary.color)
                .portForwardFieldBackground(theme: theme)
                .accessibilityLabel("SSH config 路径")
            }
        }
    }

    // MARK: - 转发设置

    private var forwardSection: some View {
        VStack(alignment: .leading, spacing: LayoutMetrics.spacingS) {
            sectionTitle("转发设置")

            Picker(
                "",
                selection: Binding(get: { draft.kind }, set: { draft.kind = $0 })
            ) {
                ForEach(PortForwardKind.allCases) { option in
                    Text(verbatim: option.badge).tag(option)
                }
            }
            .pickerStyle(.segmented)
            .labelsHidden()
            .accessibilityLabel("转发类型")

            Text(verbatim: draft.kind.summary)
                .font(.system(size: LayoutMetrics.fontSizeSecondary))
                .foregroundStyle(theme.textSecondary.color)
                .fixedSize(horizontal: false, vertical: true)

            HStack(alignment: .top, spacing: LayoutMetrics.spacingS) {
                field("监听地址", required: true) {
                    TextField(
                        "",
                        text: Binding(get: { draft.listenHost }, set: { draft.listenHost = $0 }),
                        prompt: Text(verbatim: "127.0.0.1")
                            .foregroundStyle(theme.textDisabled.color)
                    )
                    .textFieldStyle(.plain)
                    .font(.system(size: LayoutMetrics.fontSizeBody))
                    .foregroundStyle(theme.textPrimary.color)
                    .portForwardFieldBackground(theme: theme)
                    .accessibilityLabel("监听地址")
                }
                field("监听端口", required: true) {
                    TextField(
                        "",
                        text: Binding(get: { draft.listenPortText }, set: { draft.listenPortText = $0 }),
                        prompt: Text(verbatim: "例如 8080")
                            .foregroundStyle(theme.textDisabled.color)
                    )
                    .textFieldStyle(.plain)
                    .font(.system(size: LayoutMetrics.fontSizeBody))
                    .foregroundStyle(theme.textPrimary.color)
                    .portForwardFieldBackground(theme: theme)
                    .accessibilityLabel("监听端口")
                }
                .frame(width: 150)
            }

            if draft.kind.destinationRequired {
                HStack(alignment: .top, spacing: LayoutMetrics.spacingS) {
                    field("目标主机", required: true) {
                        TextField(
                            "",
                            text: Binding(get: { draft.destHost }, set: { draft.destHost = $0 }),
                            prompt: Text(verbatim: "例如 127.0.0.1 或 db.internal")
                                .foregroundStyle(theme.textDisabled.color)
                        )
                        .textFieldStyle(.plain)
                        .font(.system(size: LayoutMetrics.fontSizeBody))
                        .foregroundStyle(theme.textPrimary.color)
                        .portForwardFieldBackground(theme: theme)
                        .accessibilityLabel("目标主机")
                    }
                    field("目标端口", required: true) {
                        TextField(
                            "",
                            text: Binding(get: { draft.destPortText }, set: { draft.destPortText = $0 }),
                            prompt: Text(verbatim: "例如 80")
                                .foregroundStyle(theme.textDisabled.color)
                        )
                        .textFieldStyle(.plain)
                        .font(.system(size: LayoutMetrics.fontSizeBody))
                        .foregroundStyle(theme.textPrimary.color)
                        .portForwardFieldBackground(theme: theme)
                        .accessibilityLabel("目标端口")
                    }
                    .frame(width: 150)
                }
            }
        }
    }

    private var noteCard: some View {
        HStack(alignment: .top, spacing: LayoutMetrics.spacingXS) {
            Image(systemName: "lock.shield")
                .font(.system(size: LayoutMetrics.fontSizeSecondary))
                .foregroundStyle(theme.focusBorder.color)
            Text(verbatim: "优先在已有 SSH ControlMaster 上使用 ssh -O forward；没有可用主连接或申请失败时，自动启动独立 ssh -N 进程。首次连接会先弹出主机指纹确认浮层，接受后写入 known_hosts，拒绝或密钥变更则中止创建。监听地址仅接受 IPv4 / IPv6 字面量，默认 127.0.0.1。")
                .font(.system(size: LayoutMetrics.fontSizeSecondary))
                .foregroundStyle(theme.textSecondary.color)
                .fixedSize(horizontal: false, vertical: true)
            Spacer(minLength: 0)
        }
        .padding(LayoutMetrics.spacingS)
        .background(
            theme.inputBackground.color.opacity(0.6),
            in: RoundedRectangle(cornerRadius: LayoutMetrics.cornerRadius)
        )
        .overlay(
            RoundedRectangle(cornerRadius: LayoutMetrics.cornerRadius)
                .strokeBorder(theme.panelBorder.color.opacity(0.45), lineWidth: LayoutMetrics.borderWidth)
        )
    }

    // MARK: - 底栏

    private var footer: some View {
        HStack(spacing: LayoutMetrics.spacingS) {
            Spacer(minLength: 0)

            Button {
                forwards.cancelDraft()
            } label: {
                Text(verbatim: "取消")
                    .font(.system(size: LayoutMetrics.fontSizeSecondary))
                    .foregroundStyle(theme.buttonForeground.color)
                    .padding(.horizontal, LayoutMetrics.spacingM)
                    .frame(height: LayoutMetrics.controlHeight)
                    .background(
                        theme.buttonBackground.color,
                        in: RoundedRectangle(cornerRadius: LayoutMetrics.cornerRadius)
                    )
            }
            .buttonStyle(.plain)
            .disabled(draft.isSaving && draft.hostKeyPrompt == nil)
            .keyboardShortcut(.cancelAction)

            Button {
                Task { @MainActor in
                    await forwards.submitDraft()
                }
            } label: {
                Text(verbatim: draft.isSaving ? "创建中…" : "创建")
                    .font(.system(size: LayoutMetrics.fontSizeSecondary, weight: .medium))
                    .foregroundStyle(theme.listSelectionForeground.color)
                    .padding(.horizontal, LayoutMetrics.spacingM)
                    .frame(height: LayoutMetrics.controlHeight)
                    .background(
                        theme.badgeBackground.color,
                        in: RoundedRectangle(cornerRadius: LayoutMetrics.cornerRadius)
                    )
                    .overlay(
                        RoundedRectangle(cornerRadius: LayoutMetrics.cornerRadius)
                            .strokeBorder(theme.focusBorder.color.opacity(0.55), lineWidth: LayoutMetrics.borderWidth)
                    )
            }
            .buttonStyle(.plain)
            .disabled(draft.isSaving)
            .keyboardShortcut(.defaultAction)
        }
        .padding(.horizontal, LayoutMetrics.spacingM)
        .frame(height: 56)
        .background(theme.panelBackground.color)
    }

    // MARK: - 通用组件

    private func sectionTitle(_ title: String) -> some View {
        Text(verbatim: title)
            .font(.system(size: LayoutMetrics.fontSizeSecondary, weight: .semibold))
            .foregroundStyle(theme.textPrimary.color)
    }

    private func field<Content: View>(
        _ title: String,
        required: Bool = false,
        @ViewBuilder content: () -> Content
    ) -> some View {
        VStack(alignment: .leading, spacing: 4) {
            HStack(spacing: 3) {
                Text(verbatim: title)
                    .font(.system(size: LayoutMetrics.fontSizeSecondary))
                    .foregroundStyle(theme.textSecondary.color)
                if required {
                    Text(verbatim: "*")
                        .font(.system(size: LayoutMetrics.fontSizeSecondary))
                        .foregroundStyle(theme.error.color)
                }
            }
            content()
        }
        .frame(maxWidth: .infinity, alignment: .leading)
    }

    private func errorBanner(_ message: String) -> some View {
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
        .padding(LayoutMetrics.spacingXS)
        .background(
            theme.error.color.opacity(0.12),
            in: RoundedRectangle(cornerRadius: LayoutMetrics.cornerRadius)
        )
    }
}

private extension View {
    func portForwardFieldBackground(theme: Theme) -> some View {
        self
            .padding(.horizontal, LayoutMetrics.spacingXS)
            .padding(.vertical, 6)
            .frame(minHeight: LayoutMetrics.controlHeight, alignment: .leading)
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