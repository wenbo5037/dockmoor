import AppKit
import DockmoorRPC
import DockmoorUI
import SwiftUI

/// 分组与标签管理（Sheet）：新建、重命名、删除。
/// 删除分组只将组内主机变为未分组；删除标签只移除标签关联，均不删除主机。
struct GroupTagManagerSheet: View {
    @Environment(CoreService.self) private var core
    @Environment(HostListController.self) private var hosts
    @Environment(\.theme) private var theme

    var body: some View {
        VStack(spacing: 0) {
            header

            Rectangle()
                .fill(theme.panelBorder.color.opacity(0.55))
                .frame(height: LayoutMetrics.structureLineWidth)

            if let error = hosts.managementError {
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
                .background(
                    theme.error.color.opacity(0.12),
                    in: RoundedRectangle(cornerRadius: LayoutMetrics.cornerRadius)
                )
                .padding(.horizontal, LayoutMetrics.spacingM)
                .padding(.top, LayoutMetrics.spacingS)
            }

            HStack(spacing: 0) {
                groupColumn
                Rectangle()
                    .fill(theme.panelBorder.color.opacity(0.55))
                    .frame(width: LayoutMetrics.structureLineWidth)
                tagColumn
            }
            .frame(maxWidth: .infinity, maxHeight: .infinity)

            Rectangle()
                .fill(theme.panelBorder.color.opacity(0.55))
                .frame(height: LayoutMetrics.structureLineWidth)

            HStack {
                Text(verbatim: "删除分组后，组内主机保留为“未分组”；删除标签只移除主机上的标签关联。")
                    .font(.system(size: LayoutMetrics.fontSizeSecondary))
                    .foregroundStyle(theme.textDisabled.color)
                Spacer(minLength: 0)
                Button {
                    hosts.closeGroupTagManager()
                } label: {
                    Text(verbatim: "完成")
                        .font(.system(size: LayoutMetrics.fontSizeSecondary, weight: .medium))
                        .foregroundStyle(theme.listSelectionForeground.color)
                        .padding(.horizontal, LayoutMetrics.spacingM)
                        .frame(height: LayoutMetrics.controlHeight)
                        .background(
                            theme.badgeBackground.color,
                            in: RoundedRectangle(cornerRadius: LayoutMetrics.cornerRadius)
                        )
                }
                .buttonStyle(.plain)
                .keyboardShortcut(.defaultAction)
            }
            .padding(.horizontal, LayoutMetrics.spacingM)
            .frame(height: 52)
            .background(theme.panelBackground.color)
        }
        .frame(width: 680, height: 520)
        .background(theme.windowBackground.color)
        .preferredColorScheme(.dark)
        .task {
            await hosts.reloadAll(core: core)
        }
    }

    // MARK: - 头部

    private var header: some View {
        HStack(spacing: LayoutMetrics.spacingXS) {
            Image(systemName: "slider.horizontal.3")
                .font(.system(size: LayoutMetrics.fontSizeGroupTitle))
                .foregroundStyle(theme.focusBorder.color)
            Text(verbatim: "分组与标签")
                .font(.system(size: LayoutMetrics.fontSizeGroupTitle, weight: .semibold))
                .foregroundStyle(theme.textPrimary.color)
            Spacer(minLength: 0)
            if hosts.managementBusy {
                Text(verbatim: "处理中…")
                    .font(.system(size: LayoutMetrics.fontSizeSecondary))
                    .foregroundStyle(theme.textSecondary.color)
            }
            Button {
                hosts.closeGroupTagManager()
            } label: {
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
        .frame(height: 44)
        .background(theme.titleBarBackground.color)
    }

    // MARK: - 分组列

    private var groupColumn: some View {
        VStack(alignment: .leading, spacing: LayoutMetrics.spacingS) {
            columnHeader(title: "分组", count: hosts.groups.count)

            if hosts.groups.isEmpty {
                columnEmpty("暂无分组；在下方输入名称创建。")
            } else {
                ScrollView {
                    LazyVStack(spacing: 0) {
                        ForEach(hosts.groups) { group in
                            managerRow(
                                title: group.name,
                                detail: "\(group.hostCount) 台主机",
                                onRename: {
                                    promptRename(
                                        title: "重命名分组",
                                        currentName: group.name
                                    ) { newName in
                                        Task { @MainActor in
                                            await hosts.renameGroup(group, to: newName, core: core)
                                        }
                                    }
                                },
                                onDelete: {
                                    confirmDeleteGroup(group)
                                }
                            )
                        }
                    }
                }
            }

            HStack(spacing: LayoutMetrics.spacingXS) {
                TextField(
                    "",
                    text: Binding(get: { hosts.newGroupName }, set: { hosts.newGroupName = $0 }),
                    prompt: Text(verbatim: "新分组名称").foregroundStyle(theme.textDisabled.color)
                )
                .textFieldStyle(.plain)
                .font(.system(size: LayoutMetrics.fontSizeBody))
                .foregroundStyle(theme.textPrimary.color)
                .managerFieldBackground(theme: theme)

                Button {
                    Task { @MainActor in
                        await hosts.createGroupFromManager(core: core)
                    }
                } label: {
                    Text(verbatim: "添加")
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
                    hosts.managementBusy
                        || hosts.newGroupName.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty
                )
            }
        }
        .padding(LayoutMetrics.spacingM)
        .frame(maxWidth: .infinity, maxHeight: .infinity, alignment: .topLeading)
    }

    // MARK: - 标签列

    private var tagColumn: some View {
        VStack(alignment: .leading, spacing: LayoutMetrics.spacingS) {
            columnHeader(title: "标签", count: hosts.tags.count)

            if hosts.tags.isEmpty {
                columnEmpty("暂无标签；可在主机编辑中或下方创建。")
            } else {
                ScrollView {
                    LazyVStack(spacing: 0) {
                        ForEach(hosts.tags) { tag in
                            managerRow(
                                title: tag.name,
                                detail: "\(tag.hostCount) 台主机",
                                onRename: {
                                    promptRename(
                                        title: "重命名标签",
                                        currentName: tag.name
                                    ) { newName in
                                        Task { @MainActor in
                                            await hosts.renameTag(tag, to: newName, core: core)
                                        }
                                    }
                                },
                                onDelete: {
                                    confirmDeleteTag(tag)
                                }
                            )
                        }
                    }
                }
            }

            HStack(spacing: LayoutMetrics.spacingXS) {
                TextField(
                    "",
                    text: Binding(get: { hosts.newTagName }, set: { hosts.newTagName = $0 }),
                    prompt: Text(verbatim: "新标签名称").foregroundStyle(theme.textDisabled.color)
                )
                .textFieldStyle(.plain)
                .font(.system(size: LayoutMetrics.fontSizeBody))
                .foregroundStyle(theme.textPrimary.color)
                .managerFieldBackground(theme: theme)

                Button {
                    Task { @MainActor in
                        await hosts.createTagFromManager(core: core)
                    }
                } label: {
                    Text(verbatim: "添加")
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
                    hosts.managementBusy
                        || hosts.newTagName.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty
                )
            }
        }
        .padding(LayoutMetrics.spacingM)
        .frame(maxWidth: .infinity, maxHeight: .infinity, alignment: .topLeading)
    }

    // MARK: - 行与列组件

    private func columnHeader(title: String, count: Int) -> some View {
        HStack(spacing: LayoutMetrics.spacingXS) {
            Text(verbatim: title)
                .font(.system(size: LayoutMetrics.fontSizeBody, weight: .semibold))
                .foregroundStyle(theme.textPrimary.color)
            Text(verbatim: "\(count)")
                .font(.system(size: LayoutMetrics.fontSizeSecondary))
                .foregroundStyle(theme.textSecondary.color)
            Spacer(minLength: 0)
        }
        .frame(height: LayoutMetrics.minHitTarget)
    }

    private func columnEmpty(_ text: String) -> some View {
        Text(verbatim: text)
            .font(.system(size: LayoutMetrics.fontSizeSecondary))
            .foregroundStyle(theme.textDisabled.color)
            .fixedSize(horizontal: false, vertical: true)
            .frame(maxWidth: .infinity, maxHeight: .infinity, alignment: .topLeading)
    }

    private func managerRow(
        title: String,
        detail: String,
        onRename: @escaping () -> Void,
        onDelete: @escaping () -> Void
    ) -> some View {
        HStack(spacing: LayoutMetrics.spacingXS) {
            VStack(alignment: .leading, spacing: 2) {
                Text(verbatim: title)
                    .font(.system(size: LayoutMetrics.fontSizeBody))
                    .foregroundStyle(theme.textPrimary.color)
                    .lineLimit(1)
                Text(verbatim: detail)
                    .font(.system(size: LayoutMetrics.fontSizeSecondary))
                    .foregroundStyle(theme.textSecondary.color)
                    .lineLimit(1)
            }
            Spacer(minLength: 0)
            Button(action: onRename) {
                Image(systemName: "pencil")
                    .font(.system(size: LayoutMetrics.fontSizeSecondary))
                    .foregroundStyle(theme.textSecondary.color)
                    .frame(width: LayoutMetrics.minHitTarget, height: LayoutMetrics.minHitTarget)
                    .contentShape(Rectangle())
            }
            .buttonStyle(.plain)
            .disabled(hosts.managementBusy)
            .help("重命名")

            Button(action: onDelete) {
                Image(systemName: "trash")
                    .font(.system(size: LayoutMetrics.fontSizeSecondary))
                    .foregroundStyle(theme.error.color)
                    .frame(width: LayoutMetrics.minHitTarget, height: LayoutMetrics.minHitTarget)
                    .contentShape(Rectangle())
            }
            .buttonStyle(.plain)
            .disabled(hosts.managementBusy)
            .help("删除")
        }
        .padding(.vertical, 4)
        .padding(.leading, LayoutMetrics.spacingXS)
        .frame(minHeight: 40)
        .background(
            theme.inputBackground.color.opacity(0.55),
            in: RoundedRectangle(cornerRadius: LayoutMetrics.cornerRadius)
        )
        .padding(.bottom, LayoutMetrics.spacingXS)
    }

    // MARK: - 确认与输入弹窗

    private func promptRename(
        title: String,
        currentName: String,
        onConfirm: @escaping (String) -> Void
    ) {
        let alert = NSAlert()
        alert.alertStyle = .informational
        alert.messageText = title
        alert.informativeText = "请输入新的名称。"
        let field = NSTextField(frame: NSRect(x: 0, y: 0, width: 260, height: 24))
        field.stringValue = currentName
        field.placeholderString = "名称"
        alert.accessoryView = field
        alert.addButton(withTitle: "保存")
        alert.addButton(withTitle: "取消")
        alert.window.initialFirstResponder = field
        guard alert.runModal() == .alertFirstButtonReturn else { return }
        let trimmed = field.stringValue.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !trimmed.isEmpty, trimmed != currentName else { return }
        onConfirm(trimmed)
    }

    private func confirmDeleteGroup(_ group: RPCGroup) {
        let alert = NSAlert()
        alert.alertStyle = .warning
        alert.messageText = "删除分组“\(group.name)”？"
        alert.informativeText = group.hostCount > 0
            ? "组内 \(group.hostCount) 台主机不会被删除，将变为“未分组”。"
            : "该分组为空，删除后无法恢复。"
        alert.addButton(withTitle: "删除")
        alert.addButton(withTitle: "取消")
        guard alert.runModal() == .alertFirstButtonReturn else { return }
        Task { @MainActor in
            await hosts.deleteGroup(group, core: core)
        }
    }

    private func confirmDeleteTag(_ tag: RPCTag) {
        let alert = NSAlert()
        alert.alertStyle = .warning
        alert.messageText = "删除标签“\(tag.name)”？"
        alert.informativeText = tag.hostCount > 0
            ? "标签会从 \(tag.hostCount) 台主机上移除，主机本身不会被删除。"
            : "该标签未关联任何主机，删除后无法恢复。"
        alert.addButton(withTitle: "删除")
        alert.addButton(withTitle: "取消")
        guard alert.runModal() == .alertFirstButtonReturn else { return }
        Task { @MainActor in
            await hosts.deleteTag(tag, core: core)
        }
    }
}

private extension View {
    func managerFieldBackground(theme: Theme) -> some View {
        self
            .padding(.horizontal, LayoutMetrics.spacingXS)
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