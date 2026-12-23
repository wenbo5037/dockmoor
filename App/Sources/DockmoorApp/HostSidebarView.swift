import AppKit
import DockmoorRPC
import DockmoorUI
import SwiftUI

/// 左侧主机管理栏：搜索（150ms 防抖）、分组筛选、排序、新增 / 编辑 / 删除主机，
/// 以及分组与标签管理。列表使用 ScrollView + LazyVStack 按分组懒加载，适配几百台主机。
struct HostSidebarView: View {
    @Environment(CoreService.self) private var core
    @Environment(HostListController.self) private var hosts
    @Environment(TerminalSessionController.self) private var terminal
    @Environment(SFTPController.self) private var sftp
    @Environment(PortForwardController.self) private var forwards
    @Environment(RightPanelState.self) private var rightPanel
    @Environment(WorkspaceLayout.self) private var layout
    @Environment(HostConnectionPickerState.self) private var connectionPicker
    @Environment(\.theme) private var theme

    var body: some View {
        VStack(alignment: .leading, spacing: 0) {
            searchField
                .padding(.horizontal, LayoutMetrics.spacingS)
                .padding(.top, LayoutMetrics.spacingS)

            quickFilterRow
                .padding(.horizontal, LayoutMetrics.spacingS)
                .padding(.top, LayoutMetrics.spacingXS)

            filterAndAddRow
                .padding(.horizontal, LayoutMetrics.spacingS)
                .padding(.top, LayoutMetrics.spacingXS)

            listHeaderRow
                .padding(.horizontal, LayoutMetrics.spacingS)
                .padding(.top, LayoutMetrics.spacingXS)
                .padding(.bottom, LayoutMetrics.spacingXS)

            content
        }
        .frame(maxWidth: .infinity, maxHeight: .infinity, alignment: .topLeading)
        .background(theme.sidebarBackground.color)
        .sheet(item: editorBinding) { draft in
            HostEditorSheet(draft: draft)
                .environment(hosts)
                .theme(theme)
        }
        .sheet(isPresented: managerBinding) {
            GroupTagManagerSheet()
                .environment(hosts)
                .theme(theme)
        }
    }

    // MARK: - 绑定

    private var searchBinding: Binding<String> {
        Binding(
            get: { hosts.searchText },
            set: { newValue in
                hosts.setSearchText(newValue, core: core)
            }
        )
    }

    private var editorBinding: Binding<HostEditorDraft?> {
        Binding(
            get: { hosts.editorDraft },
            set: { newValue in
                if newValue == nil {
                    hosts.cancelEditor()
                }
            }
        )
    }

    private var managerBinding: Binding<Bool> {
        Binding(
            get: { hosts.isManagingGroupsTags },
            set: { isPresented in
                if !isPresented {
                    hosts.closeGroupTagManager()
                }
            }
        )
    }

    // MARK: - 搜索框（高 32）

    private var searchField: some View {
        HStack(spacing: LayoutMetrics.spacingXS) {
            Image(systemName: "magnifyingglass")
                .font(.system(size: LayoutMetrics.fontSizeSecondary))
                .foregroundStyle(theme.textSecondary.color)

            TextField(
                "",
                text: searchBinding,
                prompt: Text(verbatim: "搜索主机…").foregroundStyle(theme.textDisabled.color)
            )
            .textFieldStyle(.plain)
            .font(.system(size: LayoutMetrics.fontSizeBody))
            .foregroundStyle(theme.textPrimary.color)

            if hosts.isSearchActive {
                Button {
                    hosts.clearSearch(core: core)
                } label: {
                    Image(systemName: "xmark.circle.fill")
                        .font(.system(size: LayoutMetrics.fontSizeSecondary))
                        .foregroundStyle(theme.textSecondary.color)
                        .frame(width: LayoutMetrics.minHitTarget, height: LayoutMetrics.minHitTarget)
                        .contentShape(Rectangle())
                }
                .buttonStyle(.plain)
                .help("清除搜索")
            }
        }
        .padding(.leading, LayoutMetrics.spacingXS)
        .padding(.trailing, hosts.isSearchActive ? 0 : LayoutMetrics.spacingXS)
        .frame(height: LayoutMetrics.searchFieldHeight)
        .background(
            theme.inputBackground.color,
            in: RoundedRectangle(cornerRadius: LayoutMetrics.cornerRadius)
        )
        .overlay(
            RoundedRectangle(cornerRadius: LayoutMetrics.cornerRadius)
                .strokeBorder(theme.inputBorder.color, lineWidth: LayoutMetrics.borderWidth)
        )
    }

    // MARK: - 快捷视图（全部 / 收藏 / 最近）

    private var quickFilterRow: some View {
        HStack(spacing: 6) {
            quickFilterButton(
                title: "全部",
                systemImage: "square.grid.2x2",
                active: hosts.filter != .favorites && hosts.filter != .recent
            ) {
                hosts.selectFilter(.all, core: core)
            }
            quickFilterButton(
                title: "收藏",
                systemImage: "star",
                active: hosts.filter == .favorites
            ) {
                hosts.selectFilter(.favorites, core: core)
            }
            quickFilterButton(
                title: "最近",
                systemImage: "clock",
                active: hosts.filter == .recent
            ) {
                hosts.selectFilter(.recent, core: core)
            }
            Spacer(minLength: 0)
        }
    }

    private func quickFilterButton(
        title: String,
        systemImage: String,
        active: Bool,
        action: @escaping () -> Void
    ) -> some View {
        Button(action: action) {
            HStack(spacing: 4) {
                Image(systemName: systemImage)
                    .font(.system(size: 10, weight: .semibold))
                Text(verbatim: title)
                    .font(.system(size: 11, weight: active ? .semibold : .medium))
                    .lineLimit(1)
            }
            .foregroundStyle(
                active ? theme.listSelectionForeground.color : theme.textSecondary.color
            )
            .padding(.horizontal, 8)
            .frame(height: 26)
            .background(
                active ? theme.listSelectionBackground.color : Color.clear,
                in: RoundedRectangle(cornerRadius: 6)
            )
            .overlay(
                RoundedRectangle(cornerRadius: 6)
                    .strokeBorder(
                        active ? theme.focusBorder.color.opacity(0.45) : theme.panelBorder.color.opacity(0.28),
                        lineWidth: LayoutMetrics.borderWidth
                    )
            )
            .contentShape(Rectangle())
        }
        .buttonStyle(.plain)
        .disabled(!core.isConnected)
        .help("查看\(title)主机")
    }

    // MARK: - 分组筛选 + 新增

    private var filterAndAddRow: some View {
        HStack(spacing: LayoutMetrics.spacingXS) {
            Menu {
                Button {
                    hosts.selectFilter(.all, core: core)
                } label: {
                    filterMenuLabel("全部主机", checked: hosts.filter == .all)
                }
                Button {
                    hosts.selectFilter(.ungrouped, core: core)
                } label: {
                    filterMenuLabel("未分组", checked: hosts.filter == .ungrouped)
                }
                Button {
                    hosts.selectFilter(.favorites, core: core)
                } label: {
                    filterMenuLabel("收藏", checked: hosts.filter == .favorites)
                }
                Button {
                    hosts.selectFilter(.recent, core: core)
                } label: {
                    filterMenuLabel("最近使用", checked: hosts.filter == .recent)
                }
                Divider()
                ForEach(hosts.groups) { group in
                    Button {
                        hosts.selectFilter(.group(group.id), core: core)
                    } label: {
                        filterMenuLabel(
                            "\(group.name)（\(group.hostCount)）",
                            checked: hosts.filter == .group(group.id)
                        )
                    }
                }
                if !hosts.groups.isEmpty {
                    Divider()
                }
                Button {
                    hosts.openGroupTagManager()
                } label: {
                    Label("管理分组与标签…", systemImage: "slider.horizontal.3")
                }
            } label: {
                HStack(spacing: LayoutMetrics.spacingXS) {
                    Image(systemName: "folder")
                        .font(.system(size: LayoutMetrics.fontSizeSecondary))
                    Text(verbatim: hosts.currentFilterTitle)
                        .font(.system(size: LayoutMetrics.fontSizeSecondary))
                        .lineLimit(1)
                        .truncationMode(.tail)
                    Spacer(minLength: 0)
                    Image(systemName: "chevron.down")
                        .font(.system(size: 10, weight: .medium))
                        .foregroundStyle(theme.textSecondary.color)
                }
                .foregroundStyle(theme.textPrimary.color)
                .padding(.horizontal, LayoutMetrics.spacingXS)
                .frame(maxWidth: .infinity, minHeight: LayoutMetrics.minHitTarget)
                .background(
                    theme.inputBackground.color,
                    in: RoundedRectangle(cornerRadius: LayoutMetrics.cornerRadius)
                )
                .overlay(
                    RoundedRectangle(cornerRadius: LayoutMetrics.cornerRadius)
                        .strokeBorder(theme.inputBorder.color, lineWidth: LayoutMetrics.borderWidth)
                )
            }
            .menuStyle(.borderlessButton)
            .menuIndicator(.hidden)
            .fixedSize(horizontal: false, vertical: true)
            .help("按分组筛选；可在菜单中管理分组与标签")

            Button {
                guard core.isConnected else { return }
                hosts.beginCreateHost()
            } label: {
                Image(systemName: "plus")
                    .font(.system(size: LayoutMetrics.fontSizeBody, weight: .medium))
                    .foregroundStyle(theme.buttonForeground.color)
                    .frame(width: LayoutMetrics.minHitTarget, height: LayoutMetrics.minHitTarget)
                    .background(
                        theme.buttonBackground.color,
                        in: RoundedRectangle(cornerRadius: LayoutMetrics.cornerRadius)
                    )
            }
            .buttonStyle(.plain)
            .disabled(!core.isConnected)
            .help("新增主机")
        }
    }

    private func filterMenuLabel(_ title: String, checked: Bool) -> some View {
        HStack {
            Text(verbatim: title)
            if checked {
                Image(systemName: "checkmark")
            }
        }
    }

    // MARK: - 列表头：数量 + 排序

    private var listHeaderRow: some View {
        HStack(spacing: LayoutMetrics.spacingXS) {
            Text(verbatim: hosts.currentFilterTitle)
                .font(.system(size: LayoutMetrics.fontSizeSecondary, weight: .semibold))
                .foregroundStyle(theme.textSecondary.color)
            Text(verbatim: "\(hosts.hosts.count)")
                .font(.system(size: LayoutMetrics.fontSizeSecondary))
                .foregroundStyle(theme.textSecondary.color)
            if hosts.isLoading && !hosts.hosts.isEmpty {
                Text(verbatim: "更新中…")
                    .font(.system(size: 11))
                    .foregroundStyle(theme.textDisabled.color)
            }
            Spacer(minLength: 0)

            Menu {
                ForEach(HostSortField.allCases) { field in
                    Button {
                        hosts.selectSortField(field, core: core)
                    } label: {
                        filterMenuLabel(field.title, checked: hosts.sortField == field)
                    }
                }
            } label: {
                HStack(spacing: 4) {
                    Text(verbatim: hosts.sortField.title)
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
            .help("排序字段")

            Button {
                hosts.toggleSortDirection(core: core)
            } label: {
                Image(systemName: hosts.sortDirection.symbol)
                    .font(.system(size: LayoutMetrics.fontSizeSecondary))
                    .foregroundStyle(theme.textSecondary.color)
                    .frame(width: LayoutMetrics.minHitTarget, height: LayoutMetrics.minHitTarget)
            }
            .buttonStyle(.plain)
            .help("当前：\(hosts.sortDirection.title)，点击切换")
        }
    }

    // MARK: - 列表内容

    @ViewBuilder
    private var content: some View {
        if !core.isConnected {
            sidebarNotice("等待内核连接…")
        } else if !hosts.hasLoaded && hosts.isLoading {
            sidebarNotice("正在读取主机列表…")
        } else if !hosts.hasLoaded && hosts.errorMessage == nil {
            sidebarNotice("正在读取主机列表…")
        } else if let error = hosts.errorMessage, hosts.hosts.isEmpty {
            loadErrorView(error)
        } else if hosts.hosts.isEmpty {
            emptyStateView
        } else {
            VStack(spacing: 0) {
                if let error = hosts.errorMessage {
                    errorBanner(error)
                        .padding(.horizontal, LayoutMetrics.spacingS)
                        .padding(.bottom, LayoutMetrics.spacingXS)
                }
                hostList
            }
        }
    }

    private var hostList: some View {
        ScrollView {
            LazyVStack(spacing: 0) {
                ForEach(hosts.sections) { section in
                    if let title = section.title {
                        HostSectionHeaderView(title: title, count: section.hosts.count)
                    }
                    ForEach(section.hosts) { host in
                        HostRowView(
                            host: host,
                            selected: hosts.selectedHostID == host.id,
                            canConnect: core.isConnected,
                            onSelect: {
                                hosts.select(host)
                            },
                            onConnect: {
                                launch(.ssh, host: host)
                            },
                            onChooseConnection: {
                                showConnectionPicker(for: host)
                            },
                            onAction: { action in
                                launch(action, host: host)
                            },
                            onEdit: {
                                hosts.beginEditHost(host)
                            },
                            onDelete: {
                                hosts.confirmDeleteHost(host, core: core)
                            }
                        )
                    }
                }
            }
            .padding(.bottom, LayoutMetrics.spacingS)
        }
    }

    private func launch(_ action: HostConnectionAction, host: RPCHost) {
        guard core.isConnected else { return }
        hosts.select(host)
        HostConnectionLauncher.launch(
            action,
            host: host,
            core: core,
            terminal: terminal,
            layout: layout,
            rightPanel: rightPanel,
            sftp: sftp,
            forwards: forwards
        )
    }

    private func showConnectionPicker(for host: RPCHost) {
        guard core.isConnected else { return }
        hosts.select(host)
        connectionPicker.present(for: host)
    }

    @ViewBuilder
    private var emptyStateView: some View {
        if hosts.isSearchActive {
            emptyNotice(
                title: "没有匹配的主机",
                detail: "未找到与“\(hosts.searchText.trimmingCharacters(in: .whitespacesAndNewlines))”匹配的名称、主机名、用户名、标签或备注。",
                actionTitle: "清除搜索"
            ) {
                hosts.clearSearch(core: core)
            }
        } else if hosts.filter == .favorites {
            emptyNotice(
                title: "暂无收藏主机",
                detail: "在新增或编辑主机时勾选“收藏主机”，收藏的主机会固定显示在这里。",
                actionTitle: "查看全部主机"
            ) {
                hosts.selectFilter(.all, core: core)
            }
        } else if hosts.filter == .recent {
            emptyNotice(
                title: "暂无最近使用记录",
                detail: "成功发起过连接的主机会按最近使用时间显示在这里。",
                actionTitle: "查看全部主机"
            ) {
                hosts.selectFilter(.all, core: core)
            }
        } else if hosts.filter != .all {
            emptyNotice(
                title: "该分组暂无主机",
                detail: "可以在新增或编辑主机时把主机分配到“\(hosts.currentFilterTitle)”。",
                actionTitle: "查看全部主机"
            ) {
                hosts.selectFilter(.all, core: core)
            }
        } else {
            emptyNotice(
                title: "主机库为空",
                detail: "新增一台主机后，双击即可发起 SSH 连接。",
                actionTitle: "新增主机"
            ) {
                hosts.beginCreateHost()
            }
        }
    }

    private func emptyNotice(
        title: String,
        detail: String,
        actionTitle: String,
        action: @escaping () -> Void
    ) -> some View {
        VStack(alignment: .leading, spacing: LayoutMetrics.spacingXS) {
            Text(verbatim: title)
                .font(.system(size: LayoutMetrics.fontSizeBody, weight: .medium))
                .foregroundStyle(theme.textPrimary.color)
            Text(verbatim: detail)
                .font(.system(size: LayoutMetrics.fontSizeSecondary))
                .foregroundStyle(theme.textSecondary.color)
                .fixedSize(horizontal: false, vertical: true)
            Button(action: action) {
                Text(verbatim: actionTitle)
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
        }
        .padding(.horizontal, LayoutMetrics.spacingS)
        .padding(.top, LayoutMetrics.spacingXS)
        .frame(maxWidth: .infinity, alignment: .leading)
    }

    private func loadErrorView(_ error: String) -> some View {
        VStack(alignment: .leading, spacing: LayoutMetrics.spacingS) {
            Text(verbatim: "主机列表加载失败")
                .font(.system(size: LayoutMetrics.fontSizeBody, weight: .medium))
                .foregroundStyle(theme.error.color)
            Text(verbatim: error)
                .font(.system(size: LayoutMetrics.fontSizeSecondary))
                .foregroundStyle(theme.textSecondary.color)
                .fixedSize(horizontal: false, vertical: true)
            Button {
                Task { @MainActor in
                    await hosts.reload(core: core)
                }
            } label: {
                Text(verbatim: "重试")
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
        }
        .padding(.horizontal, LayoutMetrics.spacingS)
        .padding(.top, LayoutMetrics.spacingXS)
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
            Button {
                Task { @MainActor in
                    await hosts.reload(core: core)
                }
            } label: {
                Text(verbatim: "重试")
                    .font(.system(size: LayoutMetrics.fontSizeSecondary))
                    .foregroundStyle(theme.buttonForeground.color)
            }
            .buttonStyle(.plain)
        }
        .padding(LayoutMetrics.spacingXS)
        .background(
            theme.error.color.opacity(0.12),
            in: RoundedRectangle(cornerRadius: LayoutMetrics.cornerRadius)
        )
    }

    private func sidebarNotice(_ text: String) -> some View {
        Text(verbatim: text)
            .font(.system(size: LayoutMetrics.fontSizeSecondary))
            .foregroundStyle(theme.textSecondary.color)
            .multilineTextAlignment(.leading)
            .fixedSize(horizontal: false, vertical: true)
            .padding(.horizontal, LayoutMetrics.spacingS)
            .padding(.top, LayoutMetrics.spacingXS)
            .frame(maxWidth: .infinity, alignment: .leading)
    }
}

/// 分组标题行：紧凑 24pt 高，显示组名与主机数量。
private struct HostSectionHeaderView: View {
    let title: String
    let count: Int

    @Environment(\.theme) private var theme

    var body: some View {
        HStack(spacing: LayoutMetrics.spacingXS) {
            Text(verbatim: title)
                .font(.system(size: 11, weight: .semibold))
                .foregroundStyle(theme.textSecondary.color)
                .lineLimit(1)
            Text(verbatim: "\(count)")
                .font(.system(size: 11))
                .foregroundStyle(theme.textDisabled.color)
            Spacer(minLength: 0)
        }
        .padding(.horizontal, LayoutMetrics.listItemHorizontalPadding)
        .frame(height: 24)
        .frame(maxWidth: .infinity, alignment: .leading)
        .background(theme.sidebarBackground.color.opacity(0.96))
    }
}

/// 主机列表行：名称/收藏/标签数 + 地址 + 协议徽标，右侧提供“选择连接方式…”与“更多”菜单。
private struct HostRowView: View {
    let host: RPCHost
    let selected: Bool
    let canConnect: Bool
    let onSelect: () -> Void
    let onConnect: () -> Void
    let onChooseConnection: () -> Void
    let onAction: (HostConnectionAction) -> Void
    let onEdit: () -> Void
    let onDelete: () -> Void

    @Environment(\.theme) private var theme

    private var primaryColor: ThemeColor {
        selected ? theme.listSelectionForeground : theme.sidebarForeground
    }

    private var secondaryColor: ThemeColor {
        selected ? theme.sidebarForeground : theme.textSecondary
    }

    private var secondaryText: String {
        let address = host.port == 22 ? host.hostname : "\(host.hostname):\(host.port)"
        if host.username.isEmpty {
            return address
        }
        return "\(host.username)@\(address)"
    }

    private var helpText: String {
        var parts = [secondaryText]
        parts.append("RDP：\(host.hostname):\(host.rdpPort)" + (host.rdpDomain.isEmpty ? "" : "（域 \(host.rdpDomain)）"))
        parts.append("VNC：\(host.vncRemoteHost):\(host.vncRemotePort)（经 SSH 隧道）")
        if host.favorite {
            parts.append("已收藏")
        }
        if !host.tags.isEmpty {
            parts.append("标签：" + host.tags.joined(separator: "、"))
        }
        if !host.notes.isEmpty {
            parts.append(host.notes)
        }
        return parts.joined(separator: "\n")
    }

    var body: some View {
        HStack(spacing: LayoutMetrics.spacingXS) {
            Image(systemName: "server.rack")
                .font(.system(size: LayoutMetrics.fontSizeSecondary))
                .foregroundStyle(primaryColor.color.opacity(0.9))
                .frame(width: 24, height: 24)
                .background(
                    theme.activityBarBackground.color,
                    in: RoundedRectangle(cornerRadius: 5)
                )
            VStack(alignment: .leading, spacing: 3) {
                HStack(spacing: 4) {
                    Text(verbatim: host.name)
                        .font(.system(size: LayoutMetrics.fontSizeBody, weight: .medium))
                        .foregroundStyle(primaryColor.color)
                        .lineLimit(1)
                    if host.favorite {
                        Image(systemName: "star.fill")
                            .font(.system(size: 9))
                            .foregroundStyle(theme.focusBorder.color)
                    }
                    if !host.tags.isEmpty {
                        HStack(spacing: 2) {
                            Image(systemName: "tag.fill")
                                .font(.system(size: 8))
                            Text(verbatim: "\(host.tags.count)")
                                .font(.system(size: 9, weight: .medium))
                        }
                        .foregroundStyle(secondaryColor.color)
                        .help("标签：" + host.tags.joined(separator: "、"))
                    }
                }
                Text(verbatim: secondaryText)
                    .font(.system(size: 11.5))
                    .foregroundStyle(secondaryColor.color)
                    .lineLimit(1)
                HostProtocolBadgesView(host: host, theme: theme)
            }
            Spacer(minLength: 0)
        }
        .padding(.leading, LayoutMetrics.listItemHorizontalPadding)
        .padding(.trailing, 60)
        .frame(height: LayoutMetrics.hostRowHeight)
        .background(selected ? theme.listSelectionBackground.color : Color.clear)
        .contentShape(Rectangle())
        .overlay(
            HostClickCatcher(
                onSingleClick: onSelect,
                onDoubleClick: onConnect
            )
        )
        .overlay(alignment: .trailing) {
            HStack(spacing: 0) {
                Button {
                    onChooseConnection()
                } label: {
                    Image(systemName: "arrow.up.right.circle")
                        .font(.system(size: 12, weight: .medium))
                        .foregroundStyle(secondaryColor.color)
                        .frame(width: 24, height: LayoutMetrics.minHitTarget)
                        .contentShape(Rectangle())
                }
                .buttonStyle(.plain)
                .disabled(!canConnect)
                .help("选择连接方式…")

                Menu {
                    hostMenuContent
                } label: {
                    Image(systemName: "ellipsis")
                        .font(.system(size: LayoutMetrics.fontSizeSecondary, weight: .medium))
                        .foregroundStyle(secondaryColor.color)
                        .frame(width: 26, height: LayoutMetrics.minHitTarget)
                        .contentShape(Rectangle())
                }
                .menuStyle(.borderlessButton)
                .menuIndicator(.hidden)
                .fixedSize()
                .help("主机操作")
            }
            .padding(.trailing, 4)
        }
        .contextMenu {
            hostMenuContent
        }
        .help(canConnect ? "双击通过 SSH 连接到 \(secondaryText)；点击连接按钮选择 SFTP / RDP / VNC / Telnet / 端口转发\n\(helpText)" : "内核未连接")
    }

    @ViewBuilder
    private var hostMenuContent: some View {
        Button {
            onConnect()
        } label: {
            Label("连接（SSH）", systemImage: "terminal")
        }
        .disabled(!canConnect)
        Button {
            onChooseConnection()
        } label: {
            Label("选择连接方式…", systemImage: "point.3.connected.trianglepath.dotted")
        }
        .disabled(!canConnect)
        Divider()
        Button {
            onAction(.sftp)
        } label: {
            Label("打开 SFTP…", systemImage: "folder")
        }
        .disabled(!canConnect)
        Button {
            onAction(.rdp)
        } label: {
            Label("通过 RDP 连接…", systemImage: "rectangle.on.rectangle")
        }
        .disabled(!canConnect)
        Button {
            onAction(.vnc)
        } label: {
            Label("通过 VNC 连接…（SSH 隧道）", systemImage: "display")
        }
        .disabled(!canConnect)
        Button {
            onAction(.telnet)
        } label: {
            Label("通过 Telnet 连接…（明文）", systemImage: "network")
        }
        .disabled(!canConnect)
        Button {
            onAction(.portForward)
        } label: {
            Label("新建端口转发…", systemImage: "arrow.left.arrow.right")
        }
        .disabled(!canConnect)
        Divider()
        Button {
            onEdit()
        } label: {
            Label("编辑…", systemImage: "pencil")
        }
        Divider()
        Button(role: .destructive) {
            onDelete()
        } label: {
            Label("删除…", systemImage: "trash")
        }
    }
}

/// 确定性地区分单击与双击的 AppKit 命中层（SwiftUI 同一视图叠加两种点击手势易互相吞掉）。
private struct HostClickCatcher: NSViewRepresentable {
    let onSingleClick: () -> Void
    let onDoubleClick: () -> Void

    func makeNSView(context: Context) -> HostClickView {
        let view = HostClickView()
        view.onSingleClick = onSingleClick
        view.onDoubleClick = onDoubleClick
        return view
    }

    func updateNSView(_ nsView: HostClickView, context: Context) {
        nsView.onSingleClick = onSingleClick
        nsView.onDoubleClick = onDoubleClick
    }
}

private final class HostClickView: NSView {
    var onSingleClick: (() -> Void)?
    var onDoubleClick: (() -> Void)?

    override var acceptsFirstResponder: Bool { false }

    override func acceptsFirstMouse(for event: NSEvent?) -> Bool {
        true
    }

    override func mouseDown(with event: NSEvent) {
        if event.clickCount >= 2 {
            onDoubleClick?()
        } else {
            onSingleClick?()
        }
    }
}
