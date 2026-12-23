import AppKit
import DockmoorRPC
import Foundation
import Observation

/// 侧栏分组筛选。
enum HostFilter: Equatable {
    case all
    case favorites
    case recent
    case ungrouped
    case group(Int64)

    /// 传给 host.list 的 groupId；全部 / 未分组不向内核传分组过滤。
    var requestGroupID: Int64? {
        if case .group(let id) = self {
            return id
        }
        return nil
    }
}

/// 主机列表排序字段（与 Go 内核 host.list 白名单一致）。
enum HostSortField: String, CaseIterable, Identifiable {
    case name
    case hostname
    case username
    case favorite
    case lastUsedAt
    case updatedAt

    var id: String { rawValue }

    var title: String {
        switch self {
        case .name: return "名称"
        case .hostname: return "主机名"
        case .username: return "用户名"
        case .favorite: return "收藏"
        case .lastUsedAt: return "最近使用"
        case .updatedAt: return "最近更新"
        }
    }
}

enum HostSortDirection: String {
    case asc
    case desc

    var title: String {
        switch self {
        case .asc: return "升序"
        case .desc: return "降序"
        }
    }

    var symbol: String {
        switch self {
        case .asc: return "arrow.up"
        case .desc: return "arrow.down"
        }
    }
}

/// 侧栏懒加载列表的一个分组块。
struct HostSection: Identifiable {
    let id: String
    let title: String?
    let hosts: [RPCHost]
}

/// 主机凭据用途：与 Go 内核 credentials.HostPurpose 一致，彼此使用独立 Keychain 账户。
enum CredentialPurpose: String, CaseIterable, Identifiable {
    case ssh
    case rdp
    case vnc

    var id: String { rawValue }

    var title: String {
        switch self {
        case .ssh: return "SSH"
        case .rdp: return "RDP"
        case .vnc: return "VNC"
        }
    }

    var detail: String {
        switch self {
        case .ssh: return "终端、SFTP、端口转发与 VNC 的 SSH 隧道"
        case .rdp: return "远程桌面（RDP）登录密码"
        case .vnc: return "VNC 认证密码（不用于 SSH 隧道）"
        }
    }
}

/// 新增 / 编辑主机草稿（独立可观察对象，避免依赖 @State / @Binding 宏）。
@MainActor
@Observable
final class HostEditorDraft: Identifiable {
    let id = UUID()
    var hostID: Int64?

    var name: String
    var hostname: String
    var portText: String
    var username: String
    var rdpPortText: String
    var rdpUsername: String
    var rdpDomain: String
    var vncRemoteHost: String
    var vncRemotePortText: String
    var favorite: Bool
    var groupID: Int64?
    var selectedTags: [String]
    var tagInput: String
    var notes: String
    /// 编辑表单中是否展开 RDP / VNC 高级协议配置（默认收起）。
    var showsProtocolOptions = false

    /// 当前管理的凭据用途；每个用途使用独立的 Keychain 账户。
    var credentialPurpose: CredentialPurpose = .ssh
    /// 只写不读的密码：编辑已有主机时留空表示保持当前用途的 Keychain 凭据。
    var password = ""
    var clearStoredPassword = false
    var hasStoredPassword = false
    var credentialLegacyFallback = false
    var isLoadingCredential = false
    var credentialLoadError: String?

    var errorMessage: String?
    var isSaving = false
    var showNewGroupField = false
    var newGroupName = ""
    var isCreatingGroup = false

    init(host: RPCHost?) {
        self.hostID = host?.id
        self.name = host?.name ?? ""
        self.hostname = host?.hostname ?? ""
        self.portText = host.map { String($0.port) } ?? "22"
        self.username = host?.username ?? ""
        self.rdpPortText = host.map { String($0.rdpPort) } ?? "3389"
        self.rdpUsername = host?.rdpUsername ?? ""
        self.rdpDomain = host?.rdpDomain ?? ""
        self.vncRemoteHost = host?.vncRemoteHost ?? "127.0.0.1"
        self.vncRemotePortText = host.map { String($0.vncRemotePort) } ?? "5900"
        self.favorite = host?.favorite ?? false
        self.groupID = host?.groupId
        self.selectedTags = host?.tags ?? []
        self.tagInput = ""
        self.notes = host?.notes ?? ""
    }

    var isEditing: Bool { hostID != nil }

    var title: String { isEditing ? "编辑主机" : "新增主机" }

    /// 合并已选标签与输入框里的新标签（按不区分大小写去重）。
    func resolvedTags() -> [String] {
        var result: [String] = []
        var seen = Set<String>()
        let tokens = selectedTags + Self.splitTagInput(tagInput)
        for raw in tokens {
            let name = raw.trimmingCharacters(in: .whitespacesAndNewlines)
            guard !name.isEmpty else { continue }
            let key = name.lowercased()
            if seen.insert(key).inserted {
                result.append(name)
            }
        }
        return result
    }

    func toggleTag(_ name: String) {
        if let index = selectedTags.firstIndex(where: { $0.lowercased() == name.lowercased() }) {
            selectedTags.remove(at: index)
        } else {
            selectedTags.append(name)
        }
    }

    static func splitTagInput(_ text: String) -> [String] {
        text.split { character in
            character == "," || character == "，" || character == ";" || character == "；"
                || character == "\n" || character == "\t" || character == " "
        }
        .map(String.init)
    }
}

/// 左侧主机列表的数据状态：通过 Go 内核完成主机、分组、标签的读取与增删改。
///
/// 搜索输入按 150ms 防抖后调用 host.list；列表本身由 SwiftUI LazyVStack 懒加载。
@MainActor
@Observable
final class HostListController {
    /// 当前搜索 / 分组筛选条件下的主机列表（侧栏使用）。
    private(set) var hosts: [RPCHost] = []
    /// 不受侧栏筛选影响的主机库快照（工作台起始页快捷入口使用）。
    private(set) var libraryHosts: [RPCHost] = []
    private(set) var groups: [RPCGroup] = []
    private(set) var tags: [RPCTag] = []
    private(set) var isLoading = false
    private(set) var errorMessage: String?
    private(set) var hasLoaded = false
    var selectedHostID: Int64?

    private(set) var searchText = ""
    private(set) var filter: HostFilter = .all
    private(set) var sortField: HostSortField = .name
    private(set) var sortDirection: HostSortDirection = .asc

    /// 正在展示的新增 / 编辑主机草稿。
    var editorDraft: HostEditorDraft?
    /// 分组与标签管理窗口是否打开。
    var isManagingGroupsTags = false
    /// 管理窗口的输入与错误状态。
    var newGroupName = ""
    var newTagName = ""
    var managementError: String?
    var managementBusy = false

    private var searchTask: Task<Void, Never>?
    private var hostLoadGeneration = 0

    // MARK: - 加载

    /// 内核就绪后首次加载；重复调用无副作用。
    func loadIfNeeded(core: CoreService) async {
        guard !hasLoaded, !isLoading else { return }
        await reloadAll(core: core)
    }

    /// 重新读取分组、标签与当前筛选条件下的主机列表。
    func reload(core: CoreService) async {
        await reloadAll(core: core)
    }

    func reloadAll(core: CoreService) async {
        guard core.isConnected else {
            errorMessage = "内核尚未连接，无法读取主机列表"
            hasLoaded = false
            return
        }
        do {
            groups = try await core.listGroups()
            tags = try await core.listTags()
        } catch {
            errorMessage = Self.friendlyMessage(error)
            if hosts.isEmpty {
                hasLoaded = false
            }
        }
        await refreshHosts(core: core)
    }

    private func refreshHosts(core: CoreService) async {
        guard core.isConnected else {
            errorMessage = "内核尚未连接，无法读取主机列表"
            hasLoaded = false
            return
        }
        hostLoadGeneration += 1
        let generation = hostLoadGeneration
        isLoading = true
        defer {
            if generation == hostLoadGeneration {
                isLoading = false
            }
        }

        do {
            let query = searchText.trimmingCharacters(in: .whitespacesAndNewlines)
            var loaded = try await core.listHosts(
                search: query,
                groupID: filter.requestGroupID,
                sortBy: sortField.rawValue,
                sortDir: sortDirection.rawValue
            )
            guard generation == hostLoadGeneration else { return }
            if filter == .ungrouped {
                loaded = loaded.filter { $0.groupId == nil }
            } else if filter == .favorites {
                loaded = loaded.filter(\.favorite)
            } else if filter == .recent {
                loaded = loaded.filter { !$0.lastUsedAt.isEmpty }
            }
            if query.isEmpty, filter == .all {
                libraryHosts = loaded
            } else {
                let library = try await core.listHosts(
                    search: "",
                    groupID: nil,
                    sortBy: HostSortField.name.rawValue,
                    sortDir: HostSortDirection.asc.rawValue
                )
                guard generation == hostLoadGeneration else { return }
                libraryHosts = library
            }
            hosts = loaded
            errorMessage = nil
            hasLoaded = true
            if let selected = selectedHostID,
               !loaded.contains(where: { $0.id == selected })
            {
                selectedHostID = nil
            }
        } catch {
            guard generation == hostLoadGeneration else { return }
            errorMessage = Self.friendlyMessage(error)
            if hosts.isEmpty {
                hasLoaded = false
            }
        }
    }

    // MARK: - 搜索（150ms 防抖）、筛选与排序

    /// 输入搜索词；停止输入 150ms 后才向内核发起 host.list。
    func setSearchText(_ text: String, core: CoreService) {
        searchText = text
        searchTask?.cancel()
        searchTask = Task { @MainActor [weak self] in
            try? await Task.sleep(for: .milliseconds(150))
            guard let self, !Task.isCancelled else { return }
            await self.refreshHosts(core: core)
        }
    }

    func clearSearch(core: CoreService) {
        setSearchText("", core: core)
    }

    func selectFilter(_ newFilter: HostFilter, core: CoreService) {
        guard filter != newFilter else { return }
        filter = newFilter
        reloadHostsNow(core: core)
    }

    func selectSortField(_ field: HostSortField, core: CoreService) {
        guard sortField != field else { return }
        sortField = field
        reloadHostsNow(core: core)
    }

    func toggleSortDirection(core: CoreService) {
        sortDirection = sortDirection == .asc ? .desc : .asc
        reloadHostsNow(core: core)
    }

    private func reloadHostsNow(core: CoreService) {
        searchTask?.cancel()
        searchTask = nil
        Task { @MainActor [weak self] in
            await self?.refreshHosts(core: core)
        }
    }

    func select(_ host: RPCHost) {
        selectedHostID = host.id
    }

    var selectedHost: RPCHost? {
        guard let id = selectedHostID else { return nil }
        return hosts.first(where: { $0.id == id })
    }

    // MARK: - 分组展示

    /// 当前筛选结果按分组切块：
    /// - 全部主机：按分组展示，最后是未分组；
    /// - 指定分组 / 未分组：单个块（保留组标题）。
    var sections: [HostSection] {
        switch filter {
        case .favorites:
            return hosts.isEmpty
                ? []
                : [HostSection(id: "favorites", title: "收藏", hosts: hosts)]
        case .recent:
            let sorted = hosts.sorted { $0.lastUsedAt > $1.lastUsedAt }
            return sorted.isEmpty
                ? []
                : [HostSection(id: "recent", title: "最近使用", hosts: sorted)]
        case .group(let groupID):
            let title = groups.first(where: { $0.id == groupID })?.name
            return hosts.isEmpty
                ? []
                : [HostSection(id: "group-\(groupID)", title: title, hosts: hosts)]
        case .ungrouped:
            return hosts.isEmpty
                ? []
                : [HostSection(id: "ungrouped", title: "未分组", hosts: hosts)]
        case .all:
            var result: [HostSection] = []
            var knownGroupIDs = Set<Int64>()
            for group in groups {
                knownGroupIDs.insert(group.id)
                let members = hosts.filter { $0.groupId == group.id }
                if !members.isEmpty {
                    result.append(
                        HostSection(id: "group-\(group.id)", title: group.name, hosts: members)
                    )
                }
            }
            let ungrouped = hosts.filter { host in
                guard let gid = host.groupId else { return true }
                return !knownGroupIDs.contains(gid)
            }
            if !ungrouped.isEmpty {
                result.append(HostSection(id: "ungrouped", title: "未分组", hosts: ungrouped))
            }
            return result
        }
    }

    var currentFilterTitle: String {
        switch filter {
        case .all:
            return "全部主机"
        case .favorites:
            return "收藏"
        case .recent:
            return "最近使用"
        case .ungrouped:
            return "未分组"
        case .group(let id):
            return groups.first(where: { $0.id == id })?.name ?? "分组"
        }
    }

    var isSearchActive: Bool {
        !searchText.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty
    }

    // MARK: - 新增 / 编辑主机

    func beginCreateHost() {
        selectedHostID = nil
        editorDraft = HostEditorDraft(host: nil)
    }

    func beginEditHost(_ host: RPCHost) {
        selectedHostID = host.id
        editorDraft = HostEditorDraft(host: host)
    }

    func cancelEditor() {
        editorDraft = nil
    }

    /// 编辑已有主机时查询当前用途是否已保存密码（只返回状态，不回读密码）。
    func loadCredentialStatus(draft: HostEditorDraft, core: CoreService) async {
        guard let hostID = draft.hostID else { return }
        let purpose = draft.credentialPurpose
        draft.isLoadingCredential = true
        draft.credentialLoadError = nil
        do {
            let status = try await core.credentialStatus(hostID: hostID, purpose: purpose.rawValue)
            guard draft.hostID == hostID, draft.credentialPurpose == purpose else { return }
            draft.hasStoredPassword = status.configured
            draft.credentialLegacyFallback = status.legacy ?? false
            draft.isLoadingCredential = false
        } catch {
            guard draft.hostID == hostID, draft.credentialPurpose == purpose else { return }
            draft.hasStoredPassword = false
            draft.credentialLegacyFallback = false
            draft.isLoadingCredential = false
            draft.credentialLoadError = "无法读取 Keychain 凭据状态"
        }
    }

    /// 切换凭据用途：清空未保存的输入与上一用途的状态，再查询新用途的 Keychain 状态。
    func switchCredentialPurpose(draft: HostEditorDraft, to purpose: CredentialPurpose, core: CoreService) async {
        guard draft.credentialPurpose != purpose else { return }
        draft.credentialPurpose = purpose
        draft.password = ""
        draft.clearStoredPassword = false
        draft.hasStoredPassword = false
        draft.credentialLegacyFallback = false
        draft.credentialLoadError = nil
        draft.isLoadingCredential = false
        await loadCredentialStatus(draft: draft, core: core)
    }

    func saveEditor(core: CoreService) async {
        guard let draft = editorDraft else { return }
        draft.errorMessage = nil

        let name = draft.name.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !name.isEmpty else {
            draft.errorMessage = "请输入主机名称"
            return
        }
        let hostname = draft.hostname.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !hostname.isEmpty else {
            draft.errorMessage = "请输入主机名或 IP 地址"
            return
        }
        guard !hostname.contains(where: { $0.isWhitespace }) else {
            draft.errorMessage = "主机名不能包含空白字符"
            return
        }
        let portText = draft.portText.trimmingCharacters(in: .whitespacesAndNewlines)
        guard let port = Int(portText), (1...65535).contains(port) else {
            draft.errorMessage = "端口必须为 1–65535 的整数"
            return
        }
        let username = draft.username.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !username.contains(where: { $0.isWhitespace }) else {
            draft.errorMessage = "用户名不能包含空白字符"
            return
        }
        let rdpPortText = draft.rdpPortText.trimmingCharacters(in: .whitespacesAndNewlines)
        guard let rdpPort = Int(rdpPortText), (1...65535).contains(rdpPort) else {
            draft.errorMessage = "RDP 端口必须为 1–65535 的整数"
            return
        }
        let rdpUsername = draft.rdpUsername.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !rdpUsername.contains(where: { $0.isWhitespace }) else {
            draft.errorMessage = "RDP 用户名不能包含空白字符"
            return
        }
        let rdpDomain = draft.rdpDomain.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !rdpDomain.contains(where: { $0.isWhitespace }) else {
            draft.errorMessage = "RDP 域不能包含空白字符"
            return
        }
        let vncRemoteHost = draft.vncRemoteHost.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !vncRemoteHost.isEmpty else {
            draft.errorMessage = "VNC 远端主机不能为空"
            return
        }
        guard vncRemoteHost.utf8.count <= 255,
              !vncRemoteHost.hasPrefix("-"),
              !vncRemoteHost.contains(where: { $0.isWhitespace || $0.isControlCharacter }),
              !vncRemoteHost.contains("/"), !vncRemoteHost.contains("\\"), !vncRemoteHost.contains("@")
        else {
            draft.errorMessage = "VNC 远端主机格式无效（不能以 - 开头，不能含空白或 / \\ @）"
            return
        }
        let vncRemotePortText = draft.vncRemotePortText.trimmingCharacters(in: .whitespacesAndNewlines)
        guard let vncRemotePort = Int(vncRemotePortText), (1...65535).contains(vncRemotePort) else {
            draft.errorMessage = "VNC 远端端口必须为 1–65535 的整数"
            return
        }
        let tags = draft.resolvedTags()
        let notes = draft.notes.trimmingCharacters(in: .whitespacesAndNewlines)

        draft.isSaving = true
        defer { draft.isSaving = false }

        do {
            let saved: RPCHost
            if let hostID = draft.hostID {
                saved = try await core.updateHost(
                    id: hostID,
                    name: name,
                    hostname: hostname,
                    port: port,
                    username: username,
                    rdpPort: rdpPort,
                    rdpUsername: rdpUsername,
                    rdpDomain: rdpDomain,
                    vncRemoteHost: vncRemoteHost,
                    vncRemotePort: vncRemotePort,
                    favorite: draft.favorite,
                    groupID: draft.groupID,
                    tags: tags,
                    notes: notes
                )
            } else {
                saved = try await core.createHost(
                    name: name,
                    hostname: hostname,
                    port: port,
                    username: username,
                    rdpPort: rdpPort,
                    rdpUsername: rdpUsername,
                    rdpDomain: rdpDomain,
                    vncRemoteHost: vncRemoteHost,
                    vncRemotePort: vncRemotePort,
                    favorite: draft.favorite,
                    groupID: draft.groupID,
                    tags: tags,
                    notes: notes
                )
            }
            draft.hostID = saved.id
            let purpose = draft.credentialPurpose.rawValue
            if draft.clearStoredPassword {
                _ = try await core.deleteCredential(hostID: saved.id, purpose: purpose)
                draft.clearStoredPassword = false
                draft.hasStoredPassword = false
                draft.credentialLegacyFallback = false
            }
            if !draft.password.isEmpty {
                _ = try await core.setCredential(hostID: saved.id, password: draft.password, purpose: purpose)
                draft.password = ""
                draft.hasStoredPassword = true
                draft.credentialLegacyFallback = false
            }
            editorDraft = nil
            selectedHostID = saved.id
            await reloadAll(core: core)
        } catch {
            draft.errorMessage = Self.friendlyMessage(error)
        }
    }

    /// 在编辑草稿中内联新建分组并立即选中。
    func createGroupForEditor(core: CoreService) async {
        guard let draft = editorDraft else { return }
        let name = draft.newGroupName.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !name.isEmpty else {
            draft.errorMessage = "请输入分组名称"
            return
        }
        draft.errorMessage = nil
        draft.isCreatingGroup = true
        defer { draft.isCreatingGroup = false }
        do {
            let created = try await core.createGroup(name: name)
            groups = try await core.listGroups()
            tags = try await core.listTags()
            draft.groupID = created.id
            draft.newGroupName = ""
            draft.showNewGroupField = false
        } catch {
            draft.errorMessage = Self.friendlyMessage(error)
        }
    }

    // MARK: - 删除主机

    /// 行菜单 / 右键菜单的删除入口：先确认，再调用 host.delete。
    func confirmDeleteHost(_ host: RPCHost, core: CoreService) {
        let alert = NSAlert()
        alert.alertStyle = .warning
        alert.messageText = "删除主机？"
        let address = host.username.isEmpty
            ? host.hostname
            : "\(host.username)@\(host.hostname)"
        alert.informativeText = "将永久删除“\(host.name)”（\(address)）。已打开的会话不受影响，但之后无法再从列表连接。"
        alert.addButton(withTitle: "删除")
        alert.addButton(withTitle: "取消")
        guard alert.runModal() == .alertFirstButtonReturn else { return }
        Task { @MainActor [weak self] in
            guard let self else { return }
            do {
                try await core.deleteHost(host.id)
                if self.selectedHostID == host.id {
                    self.selectedHostID = nil
                }
                await self.reloadAll(core: core)
            } catch {
                Self.presentOperationError(title: "删除主机失败", message: Self.friendlyMessage(error))
            }
        }
    }

    /// 编辑窗口中的删除入口：确认后删除并关闭编辑窗口。
    func deleteEditingHost(core: CoreService) {
        guard let draft = editorDraft, let hostID = draft.hostID else { return }
        let alert = NSAlert()
        alert.alertStyle = .warning
        alert.messageText = "删除主机？"
        alert.informativeText = "将永久删除“\(draft.name.isEmpty ? "该主机" : draft.name)”。已打开的会话不受影响。"
        alert.addButton(withTitle: "删除")
        alert.addButton(withTitle: "取消")
        guard alert.runModal() == .alertFirstButtonReturn else { return }
        draft.errorMessage = nil
        draft.isSaving = true
        Task { @MainActor [weak self] in
            guard let self else { return }
            defer { draft.isSaving = false }
            do {
                try await core.deleteHost(hostID)
                if self.selectedHostID == hostID {
                    self.selectedHostID = nil
                }
                self.editorDraft = nil
                await self.reloadAll(core: core)
            } catch {
                draft.errorMessage = Self.friendlyMessage(error)
            }
        }
    }

    // MARK: - 分组与标签管理

    func openGroupTagManager() {
        managementError = nil
        newGroupName = ""
        newTagName = ""
        isManagingGroupsTags = true
    }

    func closeGroupTagManager() {
        isManagingGroupsTags = false
        managementError = nil
    }

    func createGroupFromManager(core: CoreService) async {
        let name = newGroupName.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !name.isEmpty else {
            managementError = "请输入分组名称"
            return
        }
        managementError = nil
        managementBusy = true
        defer { managementBusy = false }
        do {
            _ = try await core.createGroup(name: name)
            newGroupName = ""
            await reloadAll(core: core)
        } catch {
            managementError = Self.friendlyMessage(error)
        }
    }

    func renameGroup(_ group: RPCGroup, to rawName: String, core: CoreService) async {
        let name = rawName.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !name.isEmpty else {
            managementError = "分组名称不能为空"
            return
        }
        managementError = nil
        managementBusy = true
        defer { managementBusy = false }
        do {
            _ = try await core.updateGroup(id: group.id, name: name)
            await reloadAll(core: core)
        } catch {
            managementError = Self.friendlyMessage(error)
        }
    }

    func deleteGroup(_ group: RPCGroup, core: CoreService) async {
        managementError = nil
        managementBusy = true
        defer { managementBusy = false }
        do {
            try await core.deleteGroup(id: group.id)
            if filter == .group(group.id) {
                filter = .all
            }
            await reloadAll(core: core)
        } catch {
            managementError = Self.friendlyMessage(error)
        }
    }

    func createTagFromManager(core: CoreService) async {
        let name = newTagName.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !name.isEmpty else {
            managementError = "请输入标签名称"
            return
        }
        managementError = nil
        managementBusy = true
        defer { managementBusy = false }
        do {
            _ = try await core.createTag(name: name)
            newTagName = ""
            await reloadAll(core: core)
        } catch {
            managementError = Self.friendlyMessage(error)
        }
    }

    func renameTag(_ tag: RPCTag, to rawName: String, core: CoreService) async {
        let name = rawName.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !name.isEmpty else {
            managementError = "标签名称不能为空"
            return
        }
        managementError = nil
        managementBusy = true
        defer { managementBusy = false }
        do {
            _ = try await core.updateTag(id: tag.id, name: name)
            await reloadAll(core: core)
        } catch {
            managementError = Self.friendlyMessage(error)
        }
    }

    func deleteTag(_ tag: RPCTag, core: CoreService) async {
        managementError = nil
        managementBusy = true
        defer { managementBusy = false }
        do {
            try await core.deleteTag(id: tag.id)
            await reloadAll(core: core)
        } catch {
            managementError = Self.friendlyMessage(error)
        }
    }

    // MARK: - 错误文案

    private static func friendlyMessage(_ error: Error) -> String {
        if let rpc = error as? RPCError {
            switch rpc.code {
            case -32010:
                return "主机不存在（可能已被删除）"
            case -32011:
                return "分组不存在（可能已被删除）"
            case -32012:
                return "标签不存在（可能已被删除）"
            case -32013:
                return "分组名称已存在"
            case -32014:
                return "标签名称已存在"
            case -32602:
                let detail = rpc.message
                    .replacingOccurrences(of: "storage: invalid input: ", with: "")
                return "输入内容无效：\(detail)"
            default:
                return rpc.localizedDescription
            }
        }
        if let clientError = error as? RPCClientError {
            return clientError.localizedDescription
        }
        return error.localizedDescription
    }

    private static func presentOperationError(title: String, message: String) {
        let alert = NSAlert()
        alert.alertStyle = .critical
        alert.messageText = title
        alert.informativeText = message
        alert.addButton(withTitle: "好")
        alert.runModal()
    }
}

private extension Character {
    var isControlCharacter: Bool {
        guard let scalar = unicodeScalars.first, unicodeScalars.count == 1 else { return false }
        return scalar.value < 0x20 || scalar.value == 0x7F
    }
}
