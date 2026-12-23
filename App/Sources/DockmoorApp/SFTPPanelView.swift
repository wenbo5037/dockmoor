import AppKit
import DockmoorRPC
import DockmoorUI
import SwiftUI

/// 右侧 SFTP 面板：连接状态、路径导航、远端目录浏览与文件/文件夹上传下载（D1–D5）。
struct SFTPPanelView: View {
    @Environment(SFTPController.self) private var sftp
    @Environment(TerminalSessionController.self) private var terminal
    @Environment(RightPanelState.self) private var panel
    @Environment(WorkspaceLayout.self) private var layout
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
            SFTPConnectSheet(draft: draft)
        }
    }

    private var draftBinding: Binding<SFTPConnectDraft?> {
        Binding(
            get: { sftp.draft },
            set: { newValue in
                if newValue == nil {
                    sftp.cancelDraft()
                }
            }
        )
    }

    private var activeHost: RPCHost? {
        terminal.selectedTab?.activePane?.host
    }

    // MARK: - 头部

    private var header: some View {
        VStack(spacing: 0) {
            titleRow
            if sftp.session != nil {
                Rectangle()
                    .fill(theme.panelBorder.color.opacity(0.35))
                    .frame(height: LayoutMetrics.structureLineWidth)
                actionToolbar
            }
        }
        .background(theme.titleBarBackground.color.opacity(0.45))
    }

    private var titleRow: some View {
        HStack(spacing: LayoutMetrics.spacingXS) {
            Text(verbatim: "文件")
                .font(.system(size: LayoutMetrics.fontSizeGroupTitle, weight: .medium))
                .foregroundStyle(theme.textPrimary.color)
                .lineLimit(1)

            if let session = sftp.session {
                Text(verbatim: session.mode == "mux" ? "ControlMaster" : "独立 ssh")
                    .font(.system(size: 11, weight: .medium, design: .monospaced))
                    .foregroundStyle(theme.textSecondary.color)
                    .padding(.horizontal, 6)
                    .frame(height: 20)
                    .background(theme.badgeBackground.color, in: Capsule())
                    .help(session.mode == "mux" ? "复用已有 SSH ControlMaster" : "独立 ssh 进程 · PID \(session.pid)")
            }

            Spacer(minLength: 0)

            if sftp.session != nil {
                Button {
                    Task { @MainActor in
                        await sftp.disconnect()
                    }
                } label: {
                    HStack(spacing: 4) {
                        Image(systemName: "xmark")
                            .font(.system(size: 10, weight: .semibold))
                        Text(verbatim: "断开")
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
                .help("断开 SFTP 连接")
                .accessibilityLabel("断开 SFTP 连接")
            } else {
                Button {
                    openDraft()
                } label: {
                    HStack(spacing: 4) {
                        Image(systemName: "folder.badge.plus")
                            .font(.system(size: 11, weight: .semibold))
                        Text(verbatim: "连接")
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
                .help("连接 SFTP")
                .accessibilityLabel("连接 SFTP")
            }
        }
        .padding(.horizontal, LayoutMetrics.panelInset)
        .frame(height: 38)
    }

    /// 面板宽度低于默认值时折叠次要操作到“…”菜单，避免窄面板挤压。
    private var isCompactToolbar: Bool {
        layout.rightPanelWidth < LayoutMetrics.rightPanelDefaultWidth
    }

    @ViewBuilder
    private var actionToolbar: some View {
        if isCompactToolbar {
            HStack(spacing: 2) {
                newFolderButton
                Menu {
                    Button {
                        promptCreateFolder()
                    } label: {
                        Label("新建文件夹…", systemImage: "folder.badge.plus")
                    }
                    .disabled(!sftp.isConnected || sftp.isMutating)
                    Divider()
                    Button {
                        chooseUploadFile()
                    } label: {
                        Label("上传文件…", systemImage: "doc")
                    }
                    .disabled(!sftp.isConnected || sftp.isMutating)
                    Button {
                        chooseUploadDirectory()
                    } label: {
                        Label("上传文件夹…", systemImage: "folder")
                    }
                    .disabled(!sftp.isConnected || sftp.isMutating)
                    Divider()
                    Button {
                        refreshAction()
                    } label: {
                        Label("刷新目录", systemImage: "arrow.clockwise")
                    }
                    .disabled(sftp.isLoading)
                    Divider()
                    Button {
                        sftp.resumeEnabled.toggle()
                    } label: {
                        Label(
                            sftp.resumeEnabled ? "关闭断点续传" : "开启断点续传",
                            systemImage: "arrow.triangle.2.circlepath"
                        )
                    }
                } label: {
                    Image(systemName: "ellipsis.circle")
                        .font(.system(size: LayoutMetrics.fontSizeSecondary, weight: .medium))
                        .foregroundStyle(theme.textSecondary.color)
                        .frame(width: LayoutMetrics.minHitTarget, height: LayoutMetrics.minHitTarget)
                        .contentShape(Rectangle())
                }
                .menuStyle(.borderlessButton)
                .menuIndicator(.hidden)
                .fixedSize()
                .help("更多文件操作")
                .accessibilityLabel("更多文件操作")
                Spacer(minLength: 0)
            }
            .padding(.horizontal, LayoutMetrics.panelInset)
            .frame(height: 34)
        } else {
            HStack(spacing: 4) {
                resumeButton
                newFolderButton
                uploadMenu
                refreshButton
                Spacer(minLength: 0)
            }
            .padding(.horizontal, LayoutMetrics.panelInset)
            .frame(height: 34)
        }
    }

    private var resumeButton: some View {
        Button {
            sftp.resumeEnabled.toggle()
        } label: {
            HStack(spacing: 3) {
                Image(systemName: "arrow.triangle.2.circlepath")
                    .font(.system(size: 10, weight: .semibold))
                Text(verbatim: "续传")
                    .font(.system(size: 10, weight: .medium))
            }
            .foregroundStyle(sftp.resumeEnabled ? theme.focusBorder.color : theme.textSecondary.color)
            .padding(.horizontal, 6)
            .frame(height: 20)
            .background(theme.badgeBackground.color, in: Capsule())
            .overlay(
                Capsule()
                    .strokeBorder(
                        sftp.resumeEnabled
                            ? theme.focusBorder.color.opacity(0.7)
                            : theme.panelBorder.color.opacity(0.45),
                        lineWidth: LayoutMetrics.borderWidth
                    )
            )
            .contentShape(Capsule())
        }
        .buttonStyle(.plain)
        .help(sftp.resumeEnabled ? "断点续传已开启：单文件取消或失败后保留临时文件，重试时继续传输" : "开启单文件断点续传")
        .accessibilityLabel("断点续传")
        .accessibilityValue(sftp.resumeEnabled ? "已开启" : "已关闭")
    }

    private var newFolderButton: some View {
        Button {
            promptCreateFolder()
        } label: {
            Image(systemName: "folder.badge.plus")
                .font(.system(size: LayoutMetrics.fontSizeSecondary, weight: .medium))
                .foregroundStyle(theme.textSecondary.color)
                .frame(width: LayoutMetrics.minHitTarget, height: LayoutMetrics.minHitTarget)
                .contentShape(Rectangle())
        }
        .buttonStyle(.plain)
        .disabled(!sftp.isConnected || sftp.isMutating)
        .help("在当前目录新建文件夹")
        .accessibilityLabel("新建文件夹")
    }

    private var uploadMenu: some View {
        Menu {
            Button {
                chooseUploadFile()
            } label: {
                Label("上传文件…", systemImage: "doc")
            }
            Button {
                chooseUploadDirectory()
            } label: {
                Label("上传文件夹…", systemImage: "folder")
            }
        } label: {
            Image(systemName: "arrow.up.circle")
                .font(.system(size: LayoutMetrics.fontSizeSecondary, weight: .medium))
                .foregroundStyle(theme.textSecondary.color)
                .frame(width: LayoutMetrics.minHitTarget, height: LayoutMetrics.minHitTarget)
                .contentShape(Rectangle())
        }
        .menuStyle(.borderlessButton)
        .menuIndicator(.hidden)
        .fixedSize()
        .disabled(!sftp.isConnected || sftp.isMutating)
        .help("上传本地文件或文件夹到当前目录")
        .accessibilityLabel("上传")
    }

    private var refreshButton: some View {
        Button {
            refreshAction()
        } label: {
            if sftp.isLoading {
                ProgressView()
                    .controlSize(.mini)
                    .frame(width: LayoutMetrics.minHitTarget, height: LayoutMetrics.minHitTarget)
            } else {
                Image(systemName: "arrow.clockwise")
                    .font(.system(size: LayoutMetrics.fontSizeSecondary, weight: .medium))
                    .foregroundStyle(theme.textSecondary.color)
                    .frame(width: LayoutMetrics.minHitTarget, height: LayoutMetrics.minHitTarget)
                    .contentShape(Rectangle())
            }
        }
        .buttonStyle(.plain)
        .disabled(sftp.isLoading)
        .help("刷新当前目录")
        .accessibilityLabel("刷新当前目录")
    }

    private func refreshAction() {
        Task { @MainActor in
            await sftp.refresh()
        }
    }

    private func openDraft() {
        panel.sftpSection = .directory
        let prefill = activeHost.map {
            SFTPPrefill(target: $0.hostname, user: $0.username, port: $0.port, hostID: $0.id)
        }
        sftp.beginDraft(prefill: prefill)
    }

    private func chooseDownloadDestination(for entry: RPCSFTPEntry) {
        let panel = NSSavePanel()
        panel.title = "保存远端文件"
        panel.prompt = "下载"
        panel.nameFieldStringValue = entry.name
        panel.canCreateDirectories = true
        if let downloads = FileManager.default.urls(for: .downloadsDirectory, in: .userDomainMask).first {
            panel.directoryURL = downloads
        }
        guard panel.runModal() == .OK, let url = panel.url else { return }
        Task { @MainActor in
            await sftp.startDownload(entry: entry, localPath: url.path, overwrite: true)
        }
    }

    private func chooseDownloadDirectoryDestination(for entry: RPCSFTPEntry) {
        let panel = NSOpenPanel()
        panel.title = "选择下载位置"
        panel.message = "将在所选文件夹中保存“\(entry.name)”及其全部内容。"
        panel.prompt = "下载到此文件夹"
        panel.canChooseFiles = false
        panel.canChooseDirectories = true
        panel.allowsMultipleSelection = false
        panel.canCreateDirectories = true
        if let downloads = FileManager.default.urls(for: .downloadsDirectory, in: .userDomainMask).first {
            panel.directoryURL = downloads
        }
        guard panel.runModal() == .OK, let parentURL = panel.url else { return }
        let targetURL = parentURL.appendingPathComponent(entry.name, isDirectory: true)
        var overwrite = false
        var isDir: ObjCBool = false
        if FileManager.default.fileExists(atPath: targetURL.path, isDirectory: &isDir) {
            if isDir.boolValue {
                let alert = NSAlert()
                alert.alertStyle = .warning
                alert.messageText = "合并到已存在的文件夹？"
                alert.informativeText = "目标文件夹“\(entry.name)”已存在，继续将覆盖其中同名文件，其余内容保留。"
                alert.addButton(withTitle: "覆盖并继续")
                alert.addButton(withTitle: "取消")
                guard alert.runModal() == .alertFirstButtonReturn else { return }
                overwrite = true
            } else {
                let alert = NSAlert()
                alert.alertStyle = .warning
                alert.messageText = "目标位置已存在同名文件"
                alert.informativeText = "无法将文件夹“\(entry.name)”下载为已存在的文件，请更换保存位置或先处理该文件。"
                alert.addButton(withTitle: "好")
                alert.runModal()
                return
            }
        }
        Task { @MainActor in
            await sftp.startDownloadDirectory(entry: entry, localPath: targetURL.path, overwrite: overwrite)
        }
    }

    private func chooseUploadDirectory() {
        guard sftp.session != nil else { return }
        let panel = NSOpenPanel()
        panel.title = "选择要上传的文件夹"
        panel.prompt = "上传"
        panel.canChooseFiles = false
        panel.canChooseDirectories = true
        panel.allowsMultipleSelection = false
        guard panel.runModal() == .OK, let url = panel.url else { return }
        let name = url.lastPathComponent
        guard !name.isEmpty else { return }
        let remoteDir = sftp.currentPath
        let remotePath = remoteDir == "/" ? "/" + name : remoteDir + "/" + name
        var overwrite = false
        if let existing = sftp.listing?.entries.first(where: { $0.name == name }) {
            if existing.isDir && !existing.isSymlink {
                let alert = NSAlert()
                alert.alertStyle = .warning
                alert.messageText = "合并到已存在的远端文件夹？"
                alert.informativeText = "远端目录已存在“\(name)”，继续上传会覆盖其中同名文件，其余内容保留。"
                alert.addButton(withTitle: "覆盖并继续")
                alert.addButton(withTitle: "取消")
                guard alert.runModal() == .alertFirstButtonReturn else { return }
                overwrite = true
            } else {
                let alert = NSAlert()
                alert.alertStyle = .warning
                alert.messageText = "无法上传文件夹"
                alert.informativeText = "远端已存在同名文件或符号链接“\(name)”，请先重命名或删除后再上传文件夹。"
                alert.addButton(withTitle: "好")
                alert.runModal()
                return
            }
        }
        Task { @MainActor in
            await sftp.startUploadDirectory(localPath: url.path, remotePath: remotePath, overwrite: overwrite)
        }
    }

    private func chooseUploadFile() {
        guard sftp.session != nil else { return }
        let panel = NSOpenPanel()
        panel.title = "选择要上传的文件"
        panel.prompt = "上传"
        panel.canChooseFiles = true
        panel.canChooseDirectories = false
        panel.allowsMultipleSelection = false
        guard panel.runModal() == .OK, let url = panel.url else { return }
        let name = url.lastPathComponent
        guard !name.isEmpty else { return }
        let remoteDir = sftp.currentPath
        let remotePath = remoteDir == "/" ? "/" + name : remoteDir + "/" + name
        let exists = sftp.listing?.entries.contains(where: { $0.name == name }) ?? false
        if exists {
            let alert = NSAlert()
            alert.alertStyle = .warning
            alert.messageText = "覆盖远端同名文件？"
            alert.informativeText = "远端目录已存在“\(name)”，继续上传会替换该文件。"
            alert.addButton(withTitle: "覆盖")
            alert.addButton(withTitle: "取消")
            guard alert.runModal() == .alertFirstButtonReturn else { return }
        }
        let targetRemote = remotePath
        let overwrite = exists
        Task { @MainActor in
            await sftp.startUpload(localPath: url.path, remotePath: targetRemote, overwrite: overwrite)
        }
    }

    // MARK: - 文件操作（D3）

    private func promptName(
        title: String,
        message: String,
        confirmTitle: String,
        initial: String,
        placeholder: String
    ) -> String? {
        let alert = NSAlert()
        alert.alertStyle = .informational
        alert.messageText = title
        alert.informativeText = message
        alert.addButton(withTitle: confirmTitle)
        alert.addButton(withTitle: "取消")
        let field = NSTextField(frame: NSRect(x: 0, y: 0, width: 240, height: 24))
        field.placeholderString = placeholder
        field.stringValue = initial
        alert.accessoryView = field
        alert.window.initialFirstResponder = field
        guard alert.runModal() == .alertFirstButtonReturn else { return nil }
        return field.stringValue
    }

    private func showInvalidNameAlert(_ reason: String) {
        let alert = NSAlert()
        alert.alertStyle = .warning
        alert.messageText = "名称无效"
        alert.informativeText = reason
        alert.addButton(withTitle: "好")
        alert.runModal()
    }

    private func promptCreateFolder() {
        guard sftp.session != nil else { return }
        guard let name = promptName(
            title: "新建文件夹",
            message: "将在当前目录“\(sftp.currentPath)”下创建。",
            confirmTitle: "创建",
            initial: "",
            placeholder: "文件夹名称"
        ) else { return }
        if let reason = SFTPNameValidator.validate(name) {
            showInvalidNameAlert(reason)
            return
        }
        Task { @MainActor in
            await sftp.createDirectory(name: name)
        }
    }

    private func promptRename(_ entry: RPCSFTPEntry) {
        guard let name = promptName(
            title: "重命名",
            message: "将“\(entry.name)”重命名为：",
            confirmTitle: "重命名",
            initial: entry.name,
            placeholder: "新名称"
        ) else { return }
        if let reason = SFTPNameValidator.validate(name) {
            showInvalidNameAlert(reason)
            return
        }
        if name == entry.name { return }
        Task { @MainActor in
            await sftp.rename(entry: entry, newName: name)
        }
    }

    private func confirmRemove(_ entry: RPCSFTPEntry) {
        let alert = NSAlert()
        alert.alertStyle = .warning
        alert.messageText = "删除“\(entry.name)”？"
        if entry.isSymlink {
            alert.informativeText = "将删除该符号链接本身，不会删除它指向的目标。"
        } else if entry.isDir {
            alert.informativeText = "将递归删除该目录及其中的全部内容，此操作无法撤销。"
        } else {
            alert.informativeText = "此操作无法撤销。"
        }
        alert.addButton(withTitle: "删除")
        alert.addButton(withTitle: "取消")
        guard alert.runModal() == .alertFirstButtonReturn else { return }
        Task { @MainActor in
            await sftp.remove(entry: entry)
        }
    }

    // MARK: - 内容

    @ViewBuilder
    private var content: some View {
        if let session = sftp.session {
            sessionContent(session)
        } else {
            emptyState
        }
    }

    private func sessionContent(_ session: RPCSFTPInfo) -> some View {
        VStack(spacing: 0) {
            connectionSummary(session)
            sectionTabs
            Rectangle()
                .fill(theme.panelBorder.color.opacity(0.45))
                .frame(height: LayoutMetrics.structureLineWidth)

            switch panel.sftpSection {
            case .directory:
                directoryContent
            case .transfers:
                transferQueueContent
            case .history:
                transferHistoryContent
            }
        }
    }

    private var sectionTabs: some View {
        HStack(spacing: 0) {
            ForEach(SFTPPanelSection.allCases) { section in
                let selected = panel.sftpSection == section
                Button {
                    panel.sftpSection = section
                } label: {
                    HStack(spacing: 4) {
                        Image(systemName: section.systemImage)
                            .font(.system(size: 10, weight: .medium))
                        Text(verbatim: section.title)
                            .font(.system(size: LayoutMetrics.fontSizeSecondary, weight: selected ? .semibold : .regular))
                        if let count = sectionCount(section), count > 0 {
                            Text(verbatim: "\(count)")
                                .font(.system(size: 10, weight: .medium, design: .monospaced))
                                .padding(.horizontal, 4)
                                .frame(height: 15)
                                .background(theme.badgeBackground.color, in: Capsule())
                        }
                    }
                    .foregroundStyle(selected ? theme.focusBorder.color : theme.textSecondary.color)
                    .frame(maxWidth: .infinity)
                    .frame(height: 30)
                    .overlay(alignment: .bottom) {
                        if selected {
                            Rectangle()
                                .fill(theme.focusBorder.color)
                                .frame(height: 2)
                        }
                    }
                    .contentShape(Rectangle())
                }
                .buttonStyle(.plain)
                .help("查看 SFTP \(section.title)")
                .accessibilityLabel(section.title)
                .accessibilityAddTraits(selected ? [.isSelected] : [])
            }
        }
        .padding(.horizontal, 6)
        .background(theme.panelBackground.color)
    }

    private func sectionCount(_ section: SFTPPanelSection) -> Int? {
        switch section {
        case .directory:
            return sftp.listing?.entries.count
        case .transfers:
            return sftp.transfers.filter { !$0.restored }.count
        case .history:
            return sftp.transfers.filter(\.restored).count
        }
    }

    private var directoryContent: some View {
        VStack(spacing: 0) {
            pathBar
            ScrollView {
                VStack(alignment: .leading, spacing: LayoutMetrics.spacingXS) {
                    if let error = sftp.errorMessage {
                        errorBanner(error)
                    }

                    if let listing = sftp.listing {
                        if listing.entries.isEmpty {
                            emptyDirectoryState
                        } else {
                            LazyVStack(spacing: 0) {
                                ForEach(listing.entries) { entry in
                                    SFTPEntryRowView(
                                        entry: entry,
                                        onOpen: {
                                            Task { @MainActor in
                                                await sftp.enter(entry)
                                            }
                                        },
                                        onDownload: {
                                            chooseDownloadDestination(for: entry)
                                        },
                                        onDownloadDirectory: {
                                            chooseDownloadDirectoryDestination(for: entry)
                                        },
                                        onRename: {
                                            promptRename(entry)
                                        },
                                        onRemove: {
                                            confirmRemove(entry)
                                        }
                                    )
                                }
                            }

                            if listing.truncated {
                                Text(verbatim: "目录条目超过 2000 个，仅显示前 2000 项。")
                                    .font(.system(size: 11))
                                    .foregroundStyle(theme.warning.color)
                                    .fixedSize(horizontal: false, vertical: true)
                                    .padding(.top, 4)
                            }
                        }
                    } else if sftp.isLoading {
                        HStack(spacing: LayoutMetrics.spacingXS) {
                            ProgressView()
                                .controlSize(.small)
                            Text(verbatim: "正在读取目录…")
                                .font(.system(size: LayoutMetrics.fontSizeSecondary))
                                .foregroundStyle(theme.textSecondary.color)
                        }
                        .padding(.top, LayoutMetrics.spacingM)
                        .frame(maxWidth: .infinity, alignment: .center)
                    }
                }
                .padding(LayoutMetrics.panelInset)
                .frame(maxWidth: .infinity, alignment: .leading)
            }
            .frame(maxWidth: .infinity, maxHeight: .infinity, alignment: .top)
        }
    }

    private var transferQueueContent: some View {
        let current = sftp.transfers.filter { !$0.restored }
        return ScrollView {
            VStack(alignment: .leading, spacing: LayoutMetrics.spacingXS) {
                if let error = sftp.errorMessage {
                    errorBanner(error)
                }
                if current.isEmpty {
                    sectionEmptyState(
                        systemImage: "arrow.up.arrow.down.circle",
                        title: "暂无传输任务",
                        detail: "上传或下载文件后，当前会话的传输队列会显示在这里。"
                    )
                } else {
                    ForEach(current) { transfer in
                        SFTPTransferRowView(transfer: transfer)
                    }
                }
            }
            .padding(LayoutMetrics.panelInset)
            .frame(maxWidth: .infinity, alignment: .leading)
        }
        .frame(maxWidth: .infinity, maxHeight: .infinity, alignment: .top)
    }

    private var transferHistoryContent: some View {
        let history = sftp.transfers.filter(\.restored)
        return ScrollView {
            VStack(alignment: .leading, spacing: LayoutMetrics.spacingXS) {
                if let error = sftp.errorMessage {
                    errorBanner(error)
                }
                if history.isEmpty {
                    sectionEmptyState(
                        systemImage: "clock.arrow.circlepath",
                        title: "暂无历史传输",
                        detail: "上次会话中断的传输记录会在重新连接后显示在这里，可按需重试。"
                    )
                } else {
                    ForEach(history) { transfer in
                        SFTPTransferRowView(transfer: transfer)
                    }
                }
            }
            .padding(LayoutMetrics.panelInset)
            .frame(maxWidth: .infinity, alignment: .leading)
        }
        .frame(maxWidth: .infinity, maxHeight: .infinity, alignment: .top)
    }

    private func sectionEmptyState(systemImage: String, title: String, detail: String) -> some View {
        VStack(spacing: 6) {
            Image(systemName: systemImage)
                .font(.system(size: 24, weight: .light))
                .foregroundStyle(theme.textSecondary.color.opacity(0.75))
            Text(verbatim: title)
                .font(.system(size: LayoutMetrics.fontSizeBody, weight: .medium))
                .foregroundStyle(theme.textPrimary.color)
            Text(verbatim: detail)
                .font(.system(size: LayoutMetrics.fontSizeSecondary))
                .foregroundStyle(theme.textSecondary.color)
                .multilineTextAlignment(.center)
                .fixedSize(horizontal: false, vertical: true)
        }
        .frame(maxWidth: .infinity)
        .padding(.top, LayoutMetrics.spacingL)
    }

    private func connectionSummary(_ session: RPCSFTPInfo) -> some View {
        HStack(spacing: 6) {
            Image(systemName: "server.rack")
                .font(.system(size: 11))
                .foregroundStyle(theme.focusBorder.color)
            Text(verbatim: session.target)
                .font(.system(size: LayoutMetrics.fontSizeSecondary))
                .foregroundStyle(theme.textSecondary.color)
                .lineLimit(1)
            Spacer(minLength: 0)
        }
        .padding(.horizontal, LayoutMetrics.panelInset)
        .frame(height: 28)
        .background(theme.panelBackground.color)
    }

    private var pathBar: some View {
        HStack(spacing: 6) {
            Button {
                Task { @MainActor in
                    await sftp.goUp()
                }
            } label: {
                Image(systemName: "chevron.up")
                    .font(.system(size: 11, weight: .semibold))
                    .foregroundStyle(sftp.canGoUp ? theme.textSecondary.color : theme.textDisabled.color)
                    .frame(width: LayoutMetrics.minHitTarget, height: LayoutMetrics.minHitTarget)
                    .contentShape(Rectangle())
            }
            .buttonStyle(.plain)
            .disabled(!sftp.canGoUp || sftp.isLoading)
            .help("返回上级目录")
            .accessibilityLabel("返回上级目录")

            Text(verbatim: sftp.currentPath)
                .font(.system(size: LayoutMetrics.fontSizeSecondary, design: .monospaced))
                .foregroundStyle(theme.textPrimary.color)
                .lineLimit(1)
                .truncationMode(.middle)
                .textSelection(.enabled)
                .padding(.horizontal, LayoutMetrics.spacingXS)
                .frame(maxWidth: .infinity, minHeight: LayoutMetrics.minHitTarget, alignment: .leading)
                .background(
                    theme.inputBackground.color,
                    in: RoundedRectangle(cornerRadius: LayoutMetrics.cornerRadius)
                )
                .overlay(
                    RoundedRectangle(cornerRadius: LayoutMetrics.cornerRadius)
                        .strokeBorder(theme.inputBorder.color, lineWidth: LayoutMetrics.borderWidth)
                )
                .help(sftp.currentPath)
        }
        .padding(.horizontal, LayoutMetrics.panelInset)
        .padding(.bottom, 4)
        .background(theme.panelBackground.color)
    }

    private var emptyState: some View {
        VStack(spacing: LayoutMetrics.spacingXS) {
            Image(systemName: "folder.circle")
                .font(.system(size: 30, weight: .light))
                .foregroundStyle(theme.focusBorder.color.opacity(0.85))
                .padding(.top, LayoutMetrics.spacingL)
            Text(verbatim: "未连接 SFTP")
                .font(.system(size: LayoutMetrics.fontSizeBody, weight: .medium))
                .foregroundStyle(theme.textPrimary.color)
            Text(verbatim: "浏览远端主机目录并上传/下载文件。优先复用已有 SSH ControlMaster；无可用主连接时启动独立 ssh 进程。")
                .font(.system(size: LayoutMetrics.fontSizeSecondary))
                .foregroundStyle(theme.textSecondary.color)
                .multilineTextAlignment(.center)
                .fixedSize(horizontal: false, vertical: true)
            if let host = activeHost {
                Text(verbatim: "当前 SSH：\(host.username.isEmpty ? host.hostname : host.username + "@" + host.hostname):\(host.port)")
                    .font(.system(size: 11, design: .monospaced))
                    .foregroundStyle(theme.textSecondary.color.opacity(0.9))
                    .lineLimit(2)
                    .multilineTextAlignment(.center)
                    .padding(.top, 2)
            }
            Button {
                openDraft()
            } label: {
                HStack(spacing: 5) {
                    Image(systemName: "folder.badge.plus")
                        .font(.system(size: 11, weight: .semibold))
                    Text(verbatim: "连接 SFTP…")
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
            .help("连接 SFTP")

            Text(verbatim: "仅支持密钥 / ssh-agent 认证；首次连接某主机前需先通过 SSH 会话完成主机指纹确认。")
                .font(.system(size: 11))
                .foregroundStyle(theme.textSecondary.color.opacity(0.85))
                .multilineTextAlignment(.center)
                .fixedSize(horizontal: false, vertical: true)
                .padding(.top, 4)
        }
        .padding(.horizontal, LayoutMetrics.panelInset)
        .padding(.bottom, LayoutMetrics.spacingM)
        .frame(maxWidth: .infinity, maxHeight: .infinity, alignment: .top)
    }

    private var emptyDirectoryState: some View {
        VStack(spacing: 6) {
            Image(systemName: "folder")
                .font(.system(size: 22, weight: .light))
                .foregroundStyle(theme.textSecondary.color.opacity(0.75))
            Text(verbatim: "此目录为空")
                .font(.system(size: LayoutMetrics.fontSizeSecondary))
                .foregroundStyle(theme.textSecondary.color)
        }
        .frame(maxWidth: .infinity)
        .padding(.top, LayoutMetrics.spacingL)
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

/// 单条远端目录项：目录点击进入，文件可下载，行尾菜单支持目录下载、重命名与删除。
private struct SFTPEntryRowView: View {
    let entry: RPCSFTPEntry
    let onOpen: () -> Void
    let onDownload: () -> Void
    let onDownloadDirectory: () -> Void
    let onRename: () -> Void
    let onRemove: () -> Void

    @Environment(\.theme) private var theme

    private var iconName: String {
        if entry.isDir {
            return "folder.fill"
        }
        if entry.isSymlink {
            return "link"
        }
        return "doc.text"
    }

    private var iconColor: ThemeColor {
        if entry.isDir {
            return theme.focusBorder
        }
        if entry.isSymlink {
            return theme.warning
        }
        return theme.textSecondary
    }

    private var detailText: String {
        var parts: [String] = []
        if !entry.isDir {
            parts.append(formatSFTPBytes(entry.size))
        }
        if entry.isSymlink {
            parts.append("链接")
        }
        if entry.modified > 0 {
            parts.append(Date(timeIntervalSince1970: TimeInterval(entry.modified)).formatted(date: .numeric, time: .shortened))
        }
        return parts.joined(separator: " · ")
    }

    var body: some View {
        HStack(spacing: 2) {
            if entry.isDir {
                Button(action: onOpen) {
                    leadingContent
                }
                .buttonStyle(.plain)
                .help("进入目录 \(entry.path)")
            } else {
                leadingContent
                    .help("\(entry.path)\n\(detailText)")
            }

            if !entry.isDir {
                Button(action: onDownload) {
                    Image(systemName: "arrow.down.circle")
                        .font(.system(size: 13, weight: .medium))
                        .foregroundStyle(theme.focusBorder.color)
                        .frame(width: 24, height: 28)
                        .contentShape(Rectangle())
                }
                .buttonStyle(.plain)
                .help("下载 \(entry.name)")
                .accessibilityLabel("下载 \(entry.name)")
            }

            Menu {
                if entry.isDir && !entry.isSymlink {
                    Button {
                        onDownloadDirectory()
                    } label: {
                        Text(verbatim: "下载文件夹…")
                    }
                    Divider()
                }
                Button {
                    onRename()
                } label: {
                    Text(verbatim: "重命名…")
                }
                Divider()
                Button(role: .destructive) {
                    onRemove()
                } label: {
                    Text(verbatim: "删除…")
                }
            } label: {
                Image(systemName: "ellipsis")
                    .font(.system(size: 11, weight: .semibold))
                    .foregroundStyle(theme.textSecondary.color)
                    .frame(width: 24, height: 28)
                    .contentShape(Rectangle())
            }
            .menuStyle(.borderlessButton)
            .menuIndicator(.hidden)
            .fixedSize()
            .help("更多操作")
            .accessibilityLabel("更多操作 \(entry.name)")
        }
        .padding(.horizontal, 6)
        .frame(height: 34)
        .frame(maxWidth: .infinity, alignment: .leading)
        .background(theme.inputBackground.color.opacity(0.35))
        .clipShape(RoundedRectangle(cornerRadius: 4))
    }

    private var leadingContent: some View {
        HStack(spacing: 6) {
            Image(systemName: iconName)
                .font(.system(size: 12))
                .foregroundStyle(iconColor.color)
                .frame(width: 16)
            Text(verbatim: entry.name)
                .font(.system(size: LayoutMetrics.fontSizeSecondary))
                .foregroundStyle(theme.textPrimary.color)
                .lineLimit(1)
                .truncationMode(.middle)
            Spacer(minLength: 4)
            if entry.isDir {
                Image(systemName: "chevron.right")
                    .font(.system(size: 9, weight: .medium))
                    .foregroundStyle(theme.textDisabled.color)
            } else {
                Text(verbatim: formatSFTPBytes(entry.size))
                    .font(.system(size: 11, design: .monospaced))
                    .foregroundStyle(theme.textSecondary.color.opacity(0.9))
                    .lineLimit(1)
            }
        }
        .frame(maxWidth: .infinity, alignment: .leading)
        .contentShape(Rectangle())
    }
}

private struct SFTPTransferRowView: View {
    let transfer: RPCSFTPTransferInfo

    @Environment(SFTPController.self) private var sftp
    @Environment(\.theme) private var theme

    private var isRunning: Bool { transfer.state == "running" }
    private var isQueued: Bool { transfer.state == "queued" }
    private var isActive: Bool { isRunning || isQueued }
    private var canRetry: Bool {
        if transfer.restored {
            return transfer.interrupted
                && transfer.state == "failed"
                && !transfer.target.isEmpty
                && sftp.session?.target == transfer.target
        }
        return transfer.state == "failed" || transfer.state == "cancelled"
    }
    private var isUpload: Bool { transfer.direction == "upload" }

    private var progressTotal: Double {
        Double(max(transfer.totalBytes, 1))
    }

    private var progressValue: Double {
        guard transfer.totalBytes > 0 else { return 0 }
        return Double(min(max(transfer.bytesTransferred, 0), transfer.totalBytes))
    }

    private var stateText: String {
        let base: String
        switch transfer.state {
        case "queued": base = "排队中"
        case "running": base = "传输中"
        case "completed": base = "已完成"
        case "failed": base = "失败"
        case "cancelled": base = "已取消"
        default: base = transfer.state
        }
        return transfer.restored ? "\(base) · 历史" : base
    }

    private var stateColor: ThemeColor {
        switch transfer.state {
        case "completed": return theme.success
        case "failed": return theme.error
        case "running", "queued": return theme.focusBorder
        default: return theme.textSecondary
        }
    }

    private var bytesText: String {
        if transfer.totalBytes > 0 {
            return "\(formatSFTPBytes(transfer.bytesTransferred)) / \(formatSFTPBytes(transfer.totalBytes))"
        }
        return formatSFTPBytes(transfer.bytesTransferred)
    }

    var body: some View {
        VStack(alignment: .leading, spacing: 3) {
            HStack(spacing: 5) {
                Image(systemName: isUpload ? "arrow.up.circle.fill" : "arrow.down.circle.fill")
                    .font(.system(size: 11))
                    .foregroundStyle(isUpload ? theme.warning.color : theme.focusBorder.color)
                Text(verbatim: transfer.name)
                    .font(.system(size: LayoutMetrics.fontSizeSecondary))
                    .foregroundStyle(theme.textPrimary.color)
                    .lineLimit(1)
                    .truncationMode(.middle)
                Spacer(minLength: 2)
                if isActive {
                    Button {
                        Task { @MainActor in
                            await sftp.cancelTransfer(id: transfer.id)
                        }
                    } label: {
                        Image(systemName: "xmark.circle")
                            .font(.system(size: 12))
                            .foregroundStyle(theme.textSecondary.color)
                            .frame(width: 24, height: 24)
                            .contentShape(Rectangle())
                    }
                    .buttonStyle(.plain)
                    .help(isQueued ? "取消排队任务" : "取消传输")
                    .accessibilityLabel("取消\(isQueued ? "排队任务" : "传输") \(transfer.name)")
                } else {
                    if canRetry {
                        Button {
                            Task { @MainActor in
                                await sftp.retryTransfer(id: transfer.id)
                            }
                        } label: {
                            Image(systemName: "arrow.clockwise")
                                .font(.system(size: 11, weight: .medium))
                                .foregroundStyle(theme.focusBorder.color)
                                .frame(width: 24, height: 24)
                                .contentShape(Rectangle())
                        }
                        .buttonStyle(.plain)
                        .help(transfer.restored ? "重试历史中断任务（将在当前会话中继续传输）" : "重试传输")
                        .accessibilityLabel("重试传输 \(transfer.name)")
                    }
                    Button {
                        Task { @MainActor in
                            await sftp.dismissTransfer(id: transfer.id)
                        }
                    } label: {
                        Image(systemName: "xmark")
                            .font(.system(size: 10, weight: .medium))
                            .foregroundStyle(theme.textDisabled.color)
                            .frame(width: 24, height: 24)
                            .contentShape(Rectangle())
                    }
                    .buttonStyle(.plain)
                    .help("移除传输记录")
                    .accessibilityLabel("移除传输记录 \(transfer.name)")
                }
            }

            if isRunning {
                if transfer.totalBytes > 0 {
                    ProgressView(value: progressValue, total: progressTotal)
                        .progressViewStyle(.linear)
                        .tint(theme.focusBorder.color)
                        .controlSize(.mini)
                } else {
                    ProgressView()
                        .progressViewStyle(.linear)
                        .controlSize(.mini)
                }
            }

            HStack(spacing: 4) {
                Text(verbatim: stateText)
                    .font(.system(size: 10, weight: .medium))
                    .foregroundStyle(stateColor.color)
                Text(verbatim: bytesText)
                    .font(.system(size: 10, design: .monospaced))
                    .foregroundStyle(theme.textSecondary.color.opacity(0.9))
                    .lineLimit(1)
                Spacer(minLength: 0)
            }

            if let error = transfer.error, !error.isEmpty {
                Text(verbatim: error)
                    .font(.system(size: 10))
                    .foregroundStyle(theme.error.color)
                    .fixedSize(horizontal: false, vertical: true)
            }
        }
        .padding(6)
        .frame(maxWidth: .infinity, alignment: .leading)
        .background(theme.inputBackground.color.opacity(0.5))
        .clipShape(RoundedRectangle(cornerRadius: LayoutMetrics.cornerRadius))
        .help(isUpload ? "上传到 \(transfer.remotePath)" : "下载到 \(transfer.localPath)")
    }
}

private func formatSFTPBytes(_ bytes: Int64) -> String {
    if bytes < 1024 {
        return "\(bytes) B"
    }
    let units = ["KB", "MB", "GB", "TB"]
    var value = Double(bytes)
    var index = -1
    while value >= 1024 && index < units.count - 1 {
        value /= 1024
        index += 1
    }
    if index < 0 {
        index = 0
    }
    return String(format: "%.1f %@", value, units[index])
}

/// SFTP 连接表单（Sheet）。
struct SFTPConnectSheet: View {
    let draft: SFTPConnectDraft

    @Environment(SFTPController.self) private var sftp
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
        .frame(width: 520, height: 460)
        .background(theme.windowBackground.color)
        .overlay {
            if let prompt = draft.hostKeyPrompt {
                HostKeyPromptView(prompt: prompt) { accept in
                    Task { @MainActor in
                        await sftp.respondHostKey(accept: accept)
                    }
                }
            }
        }
        .preferredColorScheme(.dark)
    }

    private var header: some View {
        HStack(spacing: LayoutMetrics.spacingXS) {
            Image(systemName: "folder.badge.plus")
                .font(.system(size: LayoutMetrics.fontSizeGroupTitle))
                .foregroundStyle(theme.focusBorder.color)
            Text(verbatim: "连接 SFTP")
                .font(.system(size: LayoutMetrics.fontSizeGroupTitle, weight: .semibold))
                .foregroundStyle(theme.textPrimary.color)
            Spacer(minLength: 0)
            Button {
                sftp.cancelDraft()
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
                .sftpFieldBackground(theme: theme)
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
                    .sftpFieldBackground(theme: theme)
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
                    .sftpFieldBackground(theme: theme)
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
                .sftpFieldBackground(theme: theme)
                .accessibilityLabel("SSH config 路径")
            }
        }
    }

    private var noteCard: some View {
        HStack(alignment: .top, spacing: LayoutMetrics.spacingXS) {
            Image(systemName: "lock.shield")
                .font(.system(size: LayoutMetrics.fontSizeSecondary))
                .foregroundStyle(theme.focusBorder.color)
            Text(verbatim: "SFTP 会话由系统 ssh 子进程（-s sftp）承载，协议由内核 pkg/sftp 处理。优先复用已有 SSH ControlMaster；无可用主连接时启动独立 ssh 进程。仅支持密钥 / ssh-agent 认证；首次连接会先弹出主机指纹确认浮层，接受后写入 known_hosts，拒绝或密钥变更则中止连接。")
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

    private var footer: some View {
        HStack(spacing: LayoutMetrics.spacingS) {
            Spacer(minLength: 0)

            Button {
                sftp.cancelDraft()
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
                    await sftp.submitDraft()
                }
            } label: {
                Text(verbatim: draft.isSaving ? "连接中…" : "连接")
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
    func sftpFieldBackground(theme: Theme) -> some View {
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