import DockmoorRPC
import DockmoorUI
import SwiftUI

/// 新增 / 编辑主机表单（Sheet）。
///
/// 编辑连接元数据与可选的按用途隔离凭据；密码只单向写入 macOS Keychain，编辑时绝不回显。
struct HostEditorSheet: View {
    let draft: HostEditorDraft

    @Environment(CoreService.self) private var core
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
                    basicSection
                    protocolSection
                    credentialSection
                    groupSection
                    tagsSection
                    notesSection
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
        .frame(width: 560, height: 690)
        .background(theme.windowBackground.color)
        .preferredColorScheme(.dark)
        .onAppear {
            Task { @MainActor in
                await hosts.loadCredentialStatus(draft: draft, core: core)
            }
        }
    }

    // MARK: - 头部

    private var header: some View {
        HStack(spacing: LayoutMetrics.spacingXS) {
            Image(systemName: draft.isEditing ? "pencil" : "plus.circle")
                .font(.system(size: LayoutMetrics.fontSizeGroupTitle))
                .foregroundStyle(theme.focusBorder.color)
            Text(verbatim: draft.title)
                .font(.system(size: LayoutMetrics.fontSizeGroupTitle, weight: .semibold))
                .foregroundStyle(theme.textPrimary.color)
            Spacer(minLength: 0)
            Button {
                hosts.cancelEditor()
            } label: {
                Image(systemName: "xmark")
                    .font(.system(size: LayoutMetrics.fontSizeSecondary, weight: .medium))
                    .foregroundStyle(theme.textSecondary.color)
                    .frame(width: LayoutMetrics.minHitTarget, height: LayoutMetrics.minHitTarget)
                    .contentShape(Rectangle())
            }
            .buttonStyle(.plain)
            .disabled(draft.isSaving)
            .help("关闭")
        }
        .padding(.horizontal, LayoutMetrics.spacingM)
        .frame(height: 44)
        .background(theme.titleBarBackground.color)
    }

    // MARK: - 基本字段

    private var basicSection: some View {
        VStack(alignment: .leading, spacing: LayoutMetrics.spacingS) {
            sectionTitle("连接信息")

            field("名称", required: true) {
                TextField(
                    "",
                    text: Binding(get: { draft.name }, set: { draft.name = $0 }),
                    prompt: Text(verbatim: "例如：生产 Web 服务器").foregroundStyle(theme.textDisabled.color)
                )
                .textFieldStyle(.plain)
                .font(.system(size: LayoutMetrics.fontSizeBody))
                .foregroundStyle(theme.textPrimary.color)
                .hostFieldBackground(theme: theme)
            }

            HStack(alignment: .top, spacing: LayoutMetrics.spacingS) {
                field("主机名 / IP", required: true) {
                    TextField(
                        "",
                        text: Binding(get: { draft.hostname }, set: { draft.hostname = $0 }),
                        prompt: Text(verbatim: "example.com 或 192.168.1.10").foregroundStyle(theme.textDisabled.color)
                    )
                    .textFieldStyle(.plain)
                    .font(.system(size: LayoutMetrics.fontSizeBody))
                    .foregroundStyle(theme.textPrimary.color)
                    .hostFieldBackground(theme: theme)
                }
                field("端口", required: true) {
                    TextField(
                        "",
                        text: Binding(get: { draft.portText }, set: { draft.portText = $0 }),
                        prompt: Text(verbatim: "22").foregroundStyle(theme.textDisabled.color)
                    )
                    .textFieldStyle(.plain)
                    .font(.system(size: LayoutMetrics.fontSizeBody))
                    .foregroundStyle(theme.textPrimary.color)
                    .hostFieldBackground(theme: theme)
                }
                .frame(width: 110)
            }

            field("用户名", required: false) {
                TextField(
                    "",
                    text: Binding(get: { draft.username }, set: { draft.username = $0 }),
                    prompt: Text(verbatim: "留空则使用 ssh config / 当前用户").foregroundStyle(theme.textDisabled.color)
                )
                .textFieldStyle(.plain)
                .font(.system(size: LayoutMetrics.fontSizeBody))
                .foregroundStyle(theme.textPrimary.color)
                .hostFieldBackground(theme: theme)
            }

            Text(verbatim: "仅保存连接元数据；密码与私钥口令不会写入主机库。")
                .font(.system(size: LayoutMetrics.fontSizeSecondary))
                .foregroundStyle(theme.textDisabled.color)
        }
    }

    // MARK: - 多协议配置（RDP / VNC）

    private var protocolSection: some View {
        VStack(alignment: .leading, spacing: LayoutMetrics.spacingS) {
            sectionTitle("协议配置（RDP / VNC）")

            HStack(alignment: .top, spacing: LayoutMetrics.spacingS) {
                field("RDP 端口", required: false) {
                    TextField(
                        "",
                        text: Binding(get: { draft.rdpPortText }, set: { draft.rdpPortText = $0 }),
                        prompt: Text(verbatim: "3389").foregroundStyle(theme.textDisabled.color)
                    )
                    .textFieldStyle(.plain)
                    .font(.system(size: LayoutMetrics.fontSizeBody))
                    .foregroundStyle(theme.textPrimary.color)
                    .hostFieldBackground(theme: theme)
                }
                .frame(width: 110)
                field("RDP 用户名", required: false) {
                    TextField(
                        "",
                        text: Binding(get: { draft.rdpUsername }, set: { draft.rdpUsername = $0 }),
                        prompt: Text(verbatim: "留空沿用 SSH 用户名").foregroundStyle(theme.textDisabled.color)
                    )
                    .textFieldStyle(.plain)
                    .font(.system(size: LayoutMetrics.fontSizeBody))
                    .foregroundStyle(theme.textPrimary.color)
                    .hostFieldBackground(theme: theme)
                }
            }

            field("RDP 域", required: false) {
                TextField(
                    "",
                    text: Binding(get: { draft.rdpDomain }, set: { draft.rdpDomain = $0 }),
                    prompt: Text(verbatim: "可选，例如 CORP").foregroundStyle(theme.textDisabled.color)
                )
                .textFieldStyle(.plain)
                .font(.system(size: LayoutMetrics.fontSizeBody))
                .foregroundStyle(theme.textPrimary.color)
                .hostFieldBackground(theme: theme)
            }

            HStack(alignment: .top, spacing: LayoutMetrics.spacingS) {
                field("VNC 远端主机", required: true) {
                    TextField(
                        "",
                        text: Binding(get: { draft.vncRemoteHost }, set: { draft.vncRemoteHost = $0 }),
                        prompt: Text(verbatim: "127.0.0.1").foregroundStyle(theme.textDisabled.color)
                    )
                    .textFieldStyle(.plain)
                    .font(.system(size: LayoutMetrics.fontSizeBody))
                    .foregroundStyle(theme.textPrimary.color)
                    .hostFieldBackground(theme: theme)
                }
                field("VNC 远端端口", required: true) {
                    TextField(
                        "",
                        text: Binding(get: { draft.vncRemotePortText }, set: { draft.vncRemotePortText = $0 }),
                        prompt: Text(verbatim: "5900").foregroundStyle(theme.textDisabled.color)
                    )
                    .textFieldStyle(.plain)
                    .font(.system(size: LayoutMetrics.fontSizeBody))
                    .foregroundStyle(theme.textPrimary.color)
                    .hostFieldBackground(theme: theme)
                }
                .frame(width: 110)
            }

            Toggle(
                isOn: Binding(get: { draft.favorite }, set: { draft.favorite = $0 })
            ) {
                Text(verbatim: "收藏主机（列表中可标记/优先排序）")
                    .font(.system(size: LayoutMetrics.fontSizeSecondary))
                    .foregroundStyle(theme.textSecondary.color)
            }
            .toggleStyle(.checkbox)
            .frame(maxWidth: .infinity, alignment: .leading)

            Text(verbatim: "SSH 端口/用户名用于终端、SFTP、端口转发与 VNC 的 SSH 隧道；VNC 远端目标为 SSH 主机侧可达地址。密码仍在下方按 SSH / RDP / VNC 用途分别保存。")
                .font(.system(size: LayoutMetrics.fontSizeSecondary))
                .foregroundStyle(theme.textDisabled.color)
        }
    }

    // MARK: - SSH 密码（Keychain）

    private var credentialSection: some View {
        VStack(alignment: .leading, spacing: LayoutMetrics.spacingS) {
            sectionTitle("系统凭据（按用途隔离）")

            Picker(
                "",
                selection: Binding(
                    get: { draft.credentialPurpose },
                    set: { newValue in
                        Task { @MainActor in
                            await hosts.switchCredentialPurpose(draft: draft, to: newValue, core: core)
                        }
                    }
                )
            ) {
                ForEach(CredentialPurpose.allCases) { purpose in
                    Text(verbatim: purpose.title).tag(purpose)
                }
            }
            .pickerStyle(.segmented)
            .labelsHidden()

            Text(verbatim: draft.credentialPurpose.detail)
                .font(.system(size: LayoutMetrics.fontSizeSecondary))
                .foregroundStyle(theme.textDisabled.color)

            if draft.isEditing {
                HStack(spacing: LayoutMetrics.spacingXS) {
                    Image(systemName: draft.hasStoredPassword ? "key.fill" : "key")
                        .font(.system(size: LayoutMetrics.fontSizeSecondary))
                        .foregroundStyle(draft.hasStoredPassword ? theme.focusBorder.color : theme.textDisabled.color)
                    Text(verbatim: draft.isLoadingCredential
                         ? "正在检查 Keychain…"
                         : draft.hasStoredPassword
                         ? (draft.credentialLegacyFallback
                            ? "沿用旧版通用密码（建议重新保存为 \(draft.credentialPurpose.title) 凭据）"
                            : "已保存到 macOS Keychain（不回显）")
                         : "尚未保存密码")
                        .font(.system(size: LayoutMetrics.fontSizeSecondary))
                        .foregroundStyle(draft.hasStoredPassword ? theme.textSecondary.color : theme.textDisabled.color)
                    Spacer(minLength: 0)
                    if draft.hasStoredPassword && !draft.isLoadingCredential {
                        Button {
                            draft.clearStoredPassword.toggle()
                            if draft.clearStoredPassword {
                                draft.password = ""
                            }
                        } label: {
                            Text(verbatim: draft.clearStoredPassword ? "撤销清除" : "清除已保存密码")
                                .font(.system(size: LayoutMetrics.fontSizeSecondary))
                                .foregroundStyle(draft.clearStoredPassword ? theme.focusBorder.color : theme.error.color)
                                .padding(.horizontal, LayoutMetrics.spacingS)
                                .frame(height: LayoutMetrics.controlHeight)
                                .background(
                                    theme.buttonBackground.color,
                                    in: RoundedRectangle(cornerRadius: LayoutMetrics.cornerRadius)
                                )
                        }
                        .buttonStyle(.plain)
                        .disabled(draft.isSaving)
                    }
                }
            }

            SecureField(
                "",
                text: Binding(
                    get: { draft.password },
                    set: { newValue in
                        if !newValue.isEmpty {
                            draft.clearStoredPassword = false
                        }
                        draft.password = newValue
                    }
                ),
                prompt: Text(verbatim: draft.hasStoredPassword
                             ? "输入新 \(draft.credentialPurpose.title) 密码以替换，留空保持不变"
                             : "可选：保存 \(draft.credentialPurpose.title) 密码")
                    .foregroundStyle(theme.textDisabled.color)
            )
            .textFieldStyle(.plain)
            .font(.system(size: LayoutMetrics.fontSizeBody))
            .foregroundStyle(theme.textPrimary.color)
            .hostFieldBackground(theme: theme)

            if let credentialLoadError = draft.credentialLoadError {
                Text(verbatim: credentialLoadError)
                    .font(.system(size: LayoutMetrics.fontSizeSecondary))
                    .foregroundStyle(theme.error.color)
            }

            Text(verbatim: "SSH / RDP / VNC 分别使用独立的 Keychain 凭据账户，互不共用；VNC 会话的 SSH 隧道使用 SSH 凭据。密码仅单向写入 macOS Keychain，不保存到主机库、JSON 或日志；SSH 经 fd 3 askpass 管道使用，RDP/VNC 由内核读取后注入独立 helper，界面不会读回或显示已保存密码。")
                .font(.system(size: LayoutMetrics.fontSizeSecondary))
                .foregroundStyle(theme.textDisabled.color)
        }
    }

    // MARK: - 分组

    private var selectedGroupName: String {
        if let groupID = draft.groupID,
           let group = hosts.groups.first(where: { $0.id == groupID })
        {
            return group.name
        }
        return "未分组"
    }

    private var groupSection: some View {
        VStack(alignment: .leading, spacing: LayoutMetrics.spacingS) {
            sectionTitle("分组")
            HStack(spacing: LayoutMetrics.spacingXS) {
                Menu {
                    Button {
                        draft.groupID = nil
                    } label: {
                        menuLabel("未分组", checked: draft.groupID == nil)
                    }
                    if !hosts.groups.isEmpty {
                        Divider()
                    }
                    ForEach(hosts.groups) { group in
                        Button {
                            draft.groupID = group.id
                        } label: {
                            menuLabel(group.name, checked: draft.groupID == group.id)
                        }
                    }
                } label: {
                    HStack(spacing: LayoutMetrics.spacingXS) {
                        Image(systemName: "folder")
                            .font(.system(size: LayoutMetrics.fontSizeSecondary))
                        Text(verbatim: selectedGroupName)
                            .font(.system(size: LayoutMetrics.fontSizeBody))
                            .lineLimit(1)
                        Spacer(minLength: 0)
                        Image(systemName: "chevron.down")
                            .font(.system(size: 10, weight: .medium))
                            .foregroundStyle(theme.textSecondary.color)
                    }
                    .foregroundStyle(theme.textPrimary.color)
                    .hostFieldBackground(theme: theme)
                }
                .menuStyle(.borderlessButton)
                .menuIndicator(.hidden)

                Button {
                    draft.showNewGroupField.toggle()
                    if !draft.showNewGroupField {
                        draft.newGroupName = ""
                    }
                } label: {
                    Text(verbatim: draft.showNewGroupField ? "取消新建" : "新建分组")
                        .font(.system(size: LayoutMetrics.fontSizeSecondary))
                        .foregroundStyle(theme.buttonForeground.color)
                        .padding(.horizontal, LayoutMetrics.spacingS)
                        .frame(height: LayoutMetrics.controlHeight)
                        .background(
                            theme.buttonBackground.color,
                            in: RoundedRectangle(cornerRadius: LayoutMetrics.cornerRadius)
                        )
                }
                .buttonStyle(.plain)
            }

            if draft.showNewGroupField {
                HStack(spacing: LayoutMetrics.spacingXS) {
                    TextField(
                        "",
                        text: Binding(get: { draft.newGroupName }, set: { draft.newGroupName = $0 }),
                        prompt: Text(verbatim: "新分组名称").foregroundStyle(theme.textDisabled.color)
                    )
                    .textFieldStyle(.plain)
                    .font(.system(size: LayoutMetrics.fontSizeBody))
                    .foregroundStyle(theme.textPrimary.color)
                    .hostFieldBackground(theme: theme)

                    Button {
                        Task { @MainActor in
                            await hosts.createGroupForEditor(core: core)
                        }
                    } label: {
                        Text(verbatim: draft.isCreatingGroup ? "创建中…" : "创建")
                            .font(.system(size: LayoutMetrics.fontSizeSecondary))
                            .foregroundStyle(theme.buttonForeground.color)
                            .padding(.horizontal, LayoutMetrics.spacingS)
                            .frame(height: LayoutMetrics.controlHeight)
                            .background(
                                theme.buttonBackground.color,
                                in: RoundedRectangle(cornerRadius: LayoutMetrics.cornerRadius)
                            )
                    }
                    .buttonStyle(.plain)
                    .disabled(
                        draft.isCreatingGroup
                            || draft.newGroupName.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty
                    )
                }
            }
        }
    }

    private func menuLabel(_ title: String, checked: Bool) -> some View {
        HStack {
            Text(verbatim: title)
            if checked {
                Image(systemName: "checkmark")
            }
        }
    }

    // MARK: - 标签

    private var allTagNames: [String] {
        var result = hosts.tags.map(\.name)
        var seen = Set(result.map { $0.lowercased() })
        for name in draft.selectedTags where seen.insert(name.lowercased()).inserted {
            result.append(name)
        }
        return result
    }

    private var tagsSection: some View {
        VStack(alignment: .leading, spacing: LayoutMetrics.spacingS) {
            HStack(spacing: LayoutMetrics.spacingXS) {
                sectionTitle("标签")
                Spacer(minLength: 0)
                Text(verbatim: "已选 \(draft.resolvedTags().count) 个")
                    .font(.system(size: LayoutMetrics.fontSizeSecondary))
                    .foregroundStyle(theme.textDisabled.color)
            }

            if allTagNames.isEmpty {
                Text(verbatim: "暂无标签；在下方输入名称，保存主机时会自动创建。")
                    .font(.system(size: LayoutMetrics.fontSizeSecondary))
                    .foregroundStyle(theme.textDisabled.color)
            } else {
                LazyVGrid(
                    columns: [GridItem(.adaptive(minimum: 76), spacing: LayoutMetrics.spacingXS, alignment: .leading)],
                    alignment: .leading,
                    spacing: LayoutMetrics.spacingXS
                ) {
                    ForEach(allTagNames, id: \.self) { name in
                        let selected = draft.selectedTags.contains {
                            $0.lowercased() == name.lowercased()
                        }
                        Button {
                            draft.toggleTag(name)
                        } label: {
                            HStack(spacing: 4) {
                                Image(systemName: selected ? "checkmark" : "tag")
                                    .font(.system(size: 10, weight: .medium))
                                Text(verbatim: name)
                                    .font(.system(size: LayoutMetrics.fontSizeSecondary))
                                    .lineLimit(1)
                            }
                            .foregroundStyle(
                                selected ? theme.tabActiveForeground.color : theme.textSecondary.color
                            )
                            .padding(.horizontal, LayoutMetrics.spacingXS)
                            .frame(maxWidth: .infinity, minHeight: LayoutMetrics.minHitTarget)
                            .background(
                                selected ? theme.tabActiveBackground.color : theme.inputBackground.color,
                                in: RoundedRectangle(cornerRadius: LayoutMetrics.cornerRadius)
                            )
                            .overlay(
                                RoundedRectangle(cornerRadius: LayoutMetrics.cornerRadius)
                                    .strokeBorder(
                                        selected ? theme.focusBorder.color : theme.inputBorder.color,
                                        lineWidth: LayoutMetrics.borderWidth
                                    )
                            )
                        }
                        .buttonStyle(.plain)
                    }
                }
            }

            TextField(
                "",
                text: Binding(get: { draft.tagInput }, set: { draft.tagInput = $0 }),
                prompt: Text(verbatim: "新标签，多个用逗号或空格分隔").foregroundStyle(theme.textDisabled.color)
            )
            .textFieldStyle(.plain)
            .font(.system(size: LayoutMetrics.fontSizeBody))
            .foregroundStyle(theme.textPrimary.color)
            .hostFieldBackground(theme: theme)
        }
    }

    // MARK: - 备注

    private var notesSection: some View {
        VStack(alignment: .leading, spacing: LayoutMetrics.spacingS) {
            sectionTitle("备注")
            TextField(
                "",
                text: Binding(get: { draft.notes }, set: { draft.notes = $0 }),
                prompt: Text(verbatim: "可选备注，仅保存在本机主机库").foregroundStyle(theme.textDisabled.color),
                axis: .vertical
            )
            .textFieldStyle(.plain)
            .font(.system(size: LayoutMetrics.fontSizeBody))
            .foregroundStyle(theme.textPrimary.color)
            .lineLimit(3...6)
            .hostFieldBackground(theme: theme)
        }
    }

    // MARK: - 底部

    private var footer: some View {
        HStack(spacing: LayoutMetrics.spacingS) {
            if draft.isEditing {
                Button {
                    hosts.deleteEditingHost(core: core)
                } label: {
                    Text(verbatim: "删除主机")
                        .font(.system(size: LayoutMetrics.fontSizeSecondary))
                        .foregroundStyle(theme.error.color)
                        .padding(.horizontal, LayoutMetrics.spacingS)
                        .frame(height: LayoutMetrics.controlHeight)
                        .background(
                            theme.error.color.opacity(0.12),
                            in: RoundedRectangle(cornerRadius: LayoutMetrics.cornerRadius)
                        )
                        .overlay(
                            RoundedRectangle(cornerRadius: LayoutMetrics.cornerRadius)
                                .strokeBorder(theme.error.color.opacity(0.55), lineWidth: LayoutMetrics.borderWidth)
                        )
                }
                .buttonStyle(.plain)
                .disabled(draft.isSaving)
            }

            Spacer(minLength: 0)

            Button {
                hosts.cancelEditor()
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
            .disabled(draft.isSaving)
            .keyboardShortcut(.cancelAction)

            Button {
                Task { @MainActor in
                    await hosts.saveEditor(core: core)
                }
            } label: {
                Text(verbatim: draft.isSaving ? "保存中…" : "保存")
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

    // MARK: - 小组件

    private func sectionTitle(_ title: String) -> some View {
        Text(verbatim: title)
            .font(.system(size: LayoutMetrics.fontSizeBody, weight: .semibold))
            .foregroundStyle(theme.textSecondary.color)
    }

    private func field<Content: View>(
        _ title: String,
        required: Bool,
        @ViewBuilder content: () -> Content
    ) -> some View {
        VStack(alignment: .leading, spacing: 4) {
            HStack(spacing: 2) {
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
    func hostFieldBackground(theme: Theme, minHeight: CGFloat = LayoutMetrics.controlHeight) -> some View {
        self
            .padding(.horizontal, LayoutMetrics.spacingXS)
            .padding(.vertical, 6)
            .frame(minHeight: minHeight, alignment: .leading)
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