import AppKit
import DockmoorFrames
import DockmoorRPC
import DockmoorTerminal
import DockmoorUI
import Foundation
import Observation

/// 终端会话类型：本地 PTY 或来自主机库的 SSH 主机。
enum TerminalSessionKind: Equatable {
    case local
    case ssh(hostID: Int64, hostName: String, target: String)
    case serial(SerialSessionConfig)
    case rdp(hostID: Int64, hostName: String, target: String, port: Int)
    case telnet(hostID: Int64, hostName: String, target: String, port: Int)
    case vnc(VNCConnectTarget)

    var isSerial: Bool {
        if case .serial = self { return true }
        return false
    }

    var isRDP: Bool {
        if case .rdp = self { return true }
        return false
    }

    var isTelnet: Bool {
        if case .telnet = self { return true }
        return false
    }

    var isVNC: Bool {
        if case .vnc = self { return true }
        return false
    }
}

/// 单个终端会话对 UI 暴露的状态。
enum TerminalSessionState: Equatable {
    /// 刚创建、尚未开始启动。
    case idle
    /// 正在创建本地 PTY 会话。
    case starting
    /// SSH 会话已提交给内核，正在预检/等待主机指纹确认/认证。
    case connecting
    /// 会话已运行并绑定终端流。
    case connected(sessionID: String, pid: Int32)
    /// 会话已退出（本地 shell 或 SSH 退出）。
    case exited(code: Int32)
    /// 会话启动或运行失败，附带脱敏后的错误说明。
    case failed(String)

    /// 会话是否仍处于活动状态（关闭标签/窗格前需要用户确认）。
    var isActive: Bool {
        switch self {
        case .starting, .connecting, .connected:
            return true
        case .idle, .exited, .failed:
            return false
        }
    }
}

/// 分屏方向：左右（并排）或上下（堆叠）。
enum TerminalSplitAxis: String, Equatable {
    /// 左右分屏：两个窗格水平并排。
    case horizontal
    /// 上下分屏：两个窗格垂直堆叠。
    case vertical

    var title: String {
        switch self {
        case .horizontal: return "左右分屏"
        case .vertical: return "上下分屏"
        }
    }
}

/// 一个标签页内的分屏树：叶子是终端窗格，内部节点记录方向与两个子布局。
indirect enum TerminalSplitNode {
    case pane(UUID)
    case split(id: UUID, axis: TerminalSplitAxis, first: TerminalSplitNode, second: TerminalSplitNode)

    /// 当前布局包含的所有窗格 ID（按树的前序遍历顺序）。
    var paneIDs: [UUID] {
        switch self {
        case .pane(let id):
            return [id]
        case .split(_, _, let first, let second):
            return first.paneIDs + second.paneIDs
        }
    }

    func contains(_ paneID: UUID) -> Bool {
        switch self {
        case .pane(let id):
            return id == paneID
        case .split(_, _, let first, let second):
            return first.contains(paneID) || second.contains(paneID)
        }
    }

    /// 把叶子 `paneID` 替换为新的子树；找不到时原样返回。
    func replacingPane(_ paneID: UUID, with replacement: TerminalSplitNode) -> TerminalSplitNode {
        switch self {
        case .pane(let id):
            return id == paneID ? replacement : self
        case .split(let id, let axis, let first, let second):
            return .split(
                id: id,
                axis: axis,
                first: first.replacingPane(paneID, with: replacement),
                second: second.replacingPane(paneID, with: replacement)
            )
        }
    }

    /// 移除叶子 `paneID` 并折叠空出的父节点；目标是唯一根窗格时返回 nil。
    func removingPane(_ paneID: UUID) -> TerminalSplitNode? {
        switch self {
        case .pane(let id):
            return id == paneID ? nil : self
        case .split(let id, let axis, let first, let second):
            let newFirst = first.removingPane(paneID)
            let newSecond = second.removingPane(paneID)
            switch (newFirst, newSecond) {
            case (nil, nil):
                return nil
            case (nil, let remaining?):
                return remaining
            case (let remaining?, nil):
                return remaining
            case (let lhs?, let rhs?):
                return .split(id: id, axis: axis, first: lhs, second: rhs)
            }
        }
    }
}

/// 一个终端窗格：持有独立的终端表面、二进制帧流、会话状态与主机指纹确认请求。
///
/// 每个窗格会话互相隔离：单个窗格失败、退出或关闭不会影响同标签内其他窗格或后台标签。
@MainActor
@Observable
final class TerminalPane: Identifiable {
    let id = UUID()
    let kind: TerminalSessionKind
    /// SSH 窗格对应的主机信息，用于分屏时复制同一连接目标；本地窗格为 nil。
    let host: RPCHost?
    var title: String
    private(set) var state: TerminalSessionState = .idle
    private(set) var hostKeyPrompt: RPCPendingHostKey?
    private(set) var rdpCertificatePrompt: RDPCertificatePrompt?
    /// 当前 RDP 会话分辨率档位（默认 1080p；4K 仅在聚焦时通过显式操作切换）。
    private(set) var rdpResolution: RDPResolution = .hd
    /// 串口是否曾成功打开过（用于区分“打开失败”与“已断开”的浮层标题）。
    private(set) var serialConnectedOnce = false
    /// RDP 是否曾成功进入 running（用于区分“连接失败”与“连接已断开”的浮层标题）。
    private(set) var rdpConnectedOnce = false
    /// Telnet 是否曾成功进入 running（用于区分“连接失败”与“连接已断开”的浮层标题）。
    private(set) var telnetConnectedOnce = false
    /// VNC 是否曾成功进入 running（用于区分“连接失败”与“连接已断开”的浮层标题）。
    private(set) var vncConnectedOnce = false

    /// 该窗格独立的终端渲染宿主，切换标签不会串流。
    let surface = TerminalSurface()
    /// RDP 窗格独立的远程画面表面（BGRA 离屏缓冲 + 键鼠输入回调）。
    let frameSurface = FrameSurface()
    /// 终端/画面视图获得键盘焦点时回调（由所属标签更新当前活动窗格）。
    var onBecomeFocused: (() -> Void)?

    private weak var core: CoreService?
    private var stream: TerminalStream?
    private var rdpStream: RDPStream?
    private var vncStream: VNCStream?
    private var sessionID: String?
    private var pollTask: Task<Void, Never>?
    private var hostKeyRequestInFlight: String?
    private var rdpCertRequestInFlight: UInt64?
    /// RDP 窗格期望的焦点状态（由标签选中 + App 是否活跃决定）；默认 true。
    private var rdpDesiredFocused = true
    /// 已成功同步给内核的焦点状态；nil 表示新会话尚未同步。
    private var rdpFocusSent: Bool?
    private var rdpFocusTask: Task<Void, Never>?
    private var isClosed = false

    init(
        kind: TerminalSessionKind,
        title: String,
        host: RPCHost? = nil,
        initialState: TerminalSessionState = .idle
    ) {
        self.kind = kind
        self.title = title
        self.host = host
        self.state = initialState
        wireSurface()
        wireFrameSurface()
    }

    var isActive: Bool {
        state.isActive
    }

    /// 启动本地 PTY 会话。
    func startLocal(core: CoreService) async {
        guard !isClosed else { return }
        self.core = core
        state = .starting

        do {
            let info = try await core.createLocalSession(cols: 100, rows: 30)
            if isClosed {
                await core.closeSession(info.sessionId)
                return
            }
            sessionID = info.sessionId
            do {
                self.stream = try makeStream(sessionID: info.sessionId)
            } catch {
                await core.closeSession(info.sessionId)
                sessionID = nil
                throw error
            }
            state = .connected(sessionID: info.sessionId, pid: info.pid)
            syncSizeFromSurface()
        } catch {
            if !isClosed {
                state = .failed(error.localizedDescription)
            }
        }
    }

    /// 启动串口会话：向 Go 内核提交串口参数；串口输出/输入复用终端二进制帧通道。
    func startSerial(core: CoreService, config: SerialSessionConfig) async {
        guard !isClosed else { return }
        self.core = core
        state = .starting
        if serialConnectedOnce {
            surface.feed(Data("\r\n\u{1B}[2m[重新打开串口 \(config.port)…]\u{1B}[0m\r\n".utf8))
        }

        do {
            let info = try await core.createSerialSession(
                port: config.port,
                baudRate: config.baudRate,
                dataBits: config.dataBits,
                parity: config.parity,
                stopBits: config.stopBits,
                flowControl: config.flowControl,
                cols: 100,
                rows: 30
            )
            if isClosed {
                await core.closeSession(info.sessionId)
                return
            }
            sessionID = info.sessionId
            do {
                self.stream = try makeStream(sessionID: info.sessionId)
            } catch {
                await core.closeSession(info.sessionId)
                sessionID = nil
                throw error
            }
            serialConnectedOnce = true
            state = .connected(sessionID: info.sessionId, pid: info.pid)
            syncSizeFromSurface()
        } catch {
            if !isClosed {
                state = .failed(serialOpenFailureMessage(error, port: config.port))
            }
        }
    }

    /// 重新打开串口会话（设备重新插入或打开失败后重试）；复用当前 SwiftTerm 终端历史。
    func reopenSerial(core: CoreService) async {
        guard !isClosed, case .serial(let config) = kind else { return }
        pollTask?.cancel()
        pollTask = nil
        hostKeyPrompt = nil
        stream?.close()
        stream = nil
        if let oldSessionID = sessionID {
            sessionID = nil
            await core.closeSession(oldSessionID)
        }
        await startSerial(core: core, config: config)
    }

    /// 启动 Telnet 会话：只提交目标与端口；内核已完成默认关闭校验（UI 在确认面板
    /// 先显式启用），输出/输入复用终端二进制帧通道，明文协议不保存任何凭据。
    func startTelnet(core: CoreService, target: String, port: Int) async {
        guard !isClosed else { return }
        self.core = core
        state = .connecting
        hostKeyPrompt = nil
        if telnetConnectedOnce {
            surface.feed(Data("\r\n\u{1B}[2m[重新连接 Telnet \(target):\(port)…]\u{1B}[0m\r\n".utf8))
        }

        do {
            let info = try await core.createTelnetSession(
                target: target,
                port: port,
                cols: 100,
                rows: 30
            )
            if isClosed {
                await core.closeSession(info.sessionId)
                return
            }
            sessionID = info.sessionId
            do {
                self.stream = try makeStream(sessionID: info.sessionId)
            } catch {
                await core.closeSession(info.sessionId)
                sessionID = nil
                throw error
            }
            syncSizeFromSurface()
            startTelnetStatePolling(sessionID: info.sessionId, core: core)
        } catch {
            if !isClosed {
                hostKeyPrompt = nil
                state = .failed(TelnetFailureMessages.startFailure(error))
            }
        }
    }

    /// 单标签重新连接 Telnet：仅清理当前窗格旧流/旧会话并复用终端历史重新连接。
    func restartTelnet(core: CoreService) async {
        guard !isClosed,
              case .failed = state,
              case .telnet(_, _, let target, let port) = kind
        else {
            return
        }
        pollTask?.cancel()
        pollTask = nil
        hostKeyPrompt = nil
        stream?.close()
        stream = nil
        if let oldSessionID = sessionID {
            sessionID = nil
            await core.closeSession(oldSessionID)
        }
        await startTelnet(core: core, target: target, port: port)
    }

    /// 启动 SSH 会话：只向 Go 内核提交主机连接参数；预检、主机密钥确认与
    /// ControlMaster 复用全部由内核完成，UI 不拼接任何 ssh 命令。
    func startSSH(core: CoreService, host: RPCHost) async {
        guard !isClosed else { return }
        self.core = core
        Task { _ = try? await core.markHostUsed(host.id) }
        state = .connecting
        hostKeyPrompt = nil

        do {
            let info = try await core.createSSHSession(
                target: host.hostname,
                user: host.username.trimmingCharacters(in: .whitespacesAndNewlines),
                port: host.port,
                configPath: "",
                cols: 100,
                rows: 30,
                hostID: host.id
            )
            if isClosed {
                await core.closeSession(info.sessionId)
                return
            }
            sessionID = info.sessionId
            do {
                self.stream = try makeStream(sessionID: info.sessionId)
            } catch {
                await core.closeSession(info.sessionId)
                sessionID = nil
                throw error
            }
            syncSizeFromSurface()
            startSSHStatePolling(sessionID: info.sessionId, core: core)
        } catch {
            if !isClosed {
                hostKeyPrompt = nil
                state = .failed(error.localizedDescription)
            }
        }
    }

    /// 提交当前主机指纹请求的确认结果（接受 / 拒绝）。
    func respondHostKey(accept: Bool) async {
        guard let prompt = hostKeyPrompt,
              hostKeyRequestInFlight == nil,
              let core
        else {
            return
        }
        hostKeyRequestInFlight = prompt.requestId
        do {
            try await core.decideHostKey(requestID: prompt.requestId, accept: accept)
            if hostKeyPrompt?.requestId == prompt.requestId {
                hostKeyPrompt = nil
            }
            hostKeyRequestInFlight = nil
        } catch {
            hostKeyRequestInFlight = nil
            if hostKeyPrompt?.requestId == prompt.requestId {
                hostKeyPrompt = nil
            }
            if !isClosed {
                pollTask?.cancel()
                pollTask = nil
                state = .failed(error.localizedDescription)
            }
        }
    }

    /// 启动 RDP 会话：只提交连接参数，凭据由 Go 内核按 hostID 读取 Keychain；
    /// helper 生命周期、证书确认、NLA/TLS 握手与画面流全部由内核与独立 helper 完成。
    func startRDP(
        core: CoreService,
        host: RPCHost,
        port: Int,
        resolution: RDPResolution = .hd
    ) async {
        guard !isClosed else { return }
        self.core = core
        Task { _ = try? await core.markHostUsed(host.id) }
        rdpResolution = resolution
        state = .connecting
        rdpCertificatePrompt = nil
        rdpCertRequestInFlight = nil
        rdpFocusTask?.cancel()
        rdpFocusTask = nil
        rdpFocusSent = nil
        // 同一窗格重连时新会话帧序号从 1 重新开始：清空旧画面与序号，避免新帧被拒绝。
        frameSurface.reset()

        do {
            let rdpUser = host.rdpUsername.trimmingCharacters(in: .whitespacesAndNewlines)
            let fallbackUser = host.username.trimmingCharacters(in: .whitespacesAndNewlines)
            let info = try await core.createRDPSession(
                target: host.hostname,
                user: rdpUser.isEmpty ? fallbackUser : rdpUser,
                port: port,
                domain: host.rdpDomain.trimmingCharacters(in: .whitespacesAndNewlines),
                hostID: host.id,
                resolution: resolution
            )
            if isClosed {
                await core.closeSession(info.sessionId)
                return
            }
            sessionID = info.sessionId
            do {
                self.rdpStream = try makeRDPStream(sessionID: info.sessionId)
            } catch {
                await core.closeSession(info.sessionId)
                sessionID = nil
                throw error
            }
            startRDPStatePolling(sessionID: info.sessionId, core: core)
        } catch {
            if !isClosed {
                rdpCertificatePrompt = nil
                state = .failed(rdpStartFailureMessage(error))
            }
        }
    }

    /// 启动 VNC 会话：强制经 SSH 隧道；凭据由 Go 内核按 hostID 从 Keychain 读取并注入 helper。
    func startVNC(core: CoreService, target: VNCConnectTarget) async {
        guard !isClosed else { return }
        self.core = core
        Task { _ = try? await core.markHostUsed(target.hostID) }
        state = .connecting
        hostKeyPrompt = nil
        hostKeyRequestInFlight = nil
        // 同一窗格重连时新会话帧序号从 1 重新开始：清空旧画面与序号，避免新帧被拒绝。
        frameSurface.reset()

        do {
            let info = try await core.createVNCSession(
                target: target.sshTarget,
                user: target.sshUser,
                port: target.sshPort,
                remoteHost: target.remoteHost,
                remotePort: target.remotePort,
                hostID: target.hostID,
                width: target.width,
                height: target.height
            )
            if isClosed {
                await core.closeSession(info.sessionId)
                return
            }
            sessionID = info.sessionId
            do {
                self.vncStream = try makeVNCStream(sessionID: info.sessionId)
            } catch {
                await core.closeSession(info.sessionId)
                sessionID = nil
                throw error
            }
            startVNCStatePolling(sessionID: info.sessionId, core: core)
        } catch {
            if !isClosed {
                hostKeyPrompt = nil
                state = .failed(VNCFailureMessages.startFailure(error))
            }
        }
    }

    /// 单标签重连 VNC：清理当前窗格的旧流/旧会话并用同一 SSH 隧道目标与画面尺寸重新连接。
    func restartVNC(core: CoreService) async {
        guard !isClosed,
              case .failed = state,
              case .vnc(let target) = kind
        else {
            return
        }
        await teardownVNCSession(core: core)
        guard !isClosed else { return }
        await startVNC(core: core, target: target)
    }

    private func teardownVNCSession(core: CoreService) async {
        pollTask?.cancel()
        pollTask = nil
        hostKeyPrompt = nil
        hostKeyRequestInFlight = nil
        vncStream?.close()
        vncStream = nil
        if let oldSessionID = sessionID {
            sessionID = nil
            await core.closeSession(oldSessionID)
        }
    }

    /// 提交当前 RDP 服务器证书的确认结果（接受 / 拒绝，仅对本次连接生效）。
    func respondRDPCertificate(accept: Bool) async {
        guard let prompt = rdpCertificatePrompt,
              rdpCertRequestInFlight == nil,
              let sessionID,
              let core
        else {
            return
        }
        rdpCertRequestInFlight = prompt.requestId
        do {
            try await core.decideRDPCertificate(
                sessionID: sessionID,
                requestID: prompt.requestId,
                accept: accept
            )
            rdpCertRequestInFlight = nil
            if rdpCertificatePrompt?.requestId == prompt.requestId {
                rdpCertificatePrompt = nil
            }
        } catch {
            rdpCertRequestInFlight = nil
            if rdpCertificatePrompt?.requestId == prompt.requestId {
                rdpCertificatePrompt = nil
            }
            // -32031：请求已过期/已被处理（通常会话也已失败），交给状态轮询报告。
            if let rpc = error as? RPCError, rpc.code == -32031 {
                return
            }
            if !isClosed {
                pollTask?.cancel()
                pollTask = nil
                state = .failed(error.localizedDescription)
            }
        }
    }

    /// 当前窗格是否可切换 RDP 分辨率（仅在已连接的 RDP 会话上允许）。
    var canSwitchRDPResolution: Bool {
        guard kind.isRDP else { return false }
        if case .connected = state { return true }
        return false
    }

    /// 单标签重启 RDP：仅清理并重连当前窗格（不影响其他标签与窗格），复用同一画面视图与分辨率档位。
    func restartRDP(core: CoreService) async {
        guard !isClosed,
              case .failed = state,
              case .rdp(_, _, _, let port) = kind,
              let host
        else {
            return
        }
        await teardownRDPSession(core: core)
        guard !isClosed else { return }
        await startRDP(core: core, host: host, port: port, resolution: rdpResolution)
    }

    /// 切换当前 RDP 窗格的分辨率（1080p ↔ 4K）：关闭旧 helper 会话并重新连接当前标签，
    /// 新连接仍需重新确认服务器证书；其他标签/窗格不受影响。
    func switchRDPResolution(_ resolution: RDPResolution, core: CoreService) async {
        guard !isClosed,
              resolution != rdpResolution,
              kind.isRDP,
              case .connected = state,
              case .rdp(_, _, _, let port) = kind,
              let host
        else {
            return
        }
        state = .connecting
        await teardownRDPSession(core: core)
        guard !isClosed else { return }
        await startRDP(core: core, host: host, port: port, resolution: resolution)
    }

    private func teardownRDPSession(core: CoreService) async {
        pollTask?.cancel()
        pollTask = nil
        rdpCertificatePrompt = nil
        rdpCertRequestInFlight = nil
        rdpFocusTask?.cancel()
        rdpFocusTask = nil
        rdpFocusSent = nil
        rdpStream?.close()
        rdpStream = nil
        if let oldSessionID = sessionID {
            sessionID = nil
            await core.closeSession(oldSessionID)
        }
    }

    /// 更新该 RDP 窗格的期望焦点状态，并在会话 running 时同步给内核以启用/解除后台降帧。
    func setRDPFocusDesired(_ focused: Bool, core: CoreService) {
        rdpDesiredFocused = focused
        syncRDPFocus(core: core)
    }

    private func syncRDPFocus(core: CoreService) {
        guard !isClosed,
              kind.isRDP,
              let sessionID,
              case .connected = state
        else {
            return
        }
        let target = rdpDesiredFocused
        if rdpFocusSent == target {
            return
        }
        rdpFocusTask?.cancel()
        rdpFocusTask = Task { @MainActor [weak self] in
            do {
                try await core.setRDPFocus(sessionID: sessionID, focused: target)
            } catch {
                return
            }
            guard let self, !Task.isCancelled, !self.isClosed, self.sessionID == sessionID else { return }
            self.rdpFocusSent = target
            if self.rdpDesiredFocused != target {
                self.syncRDPFocus(core: core)
            }
        }
    }

    /// 把当前终端视图行列同步给内核（视图尚未创建时跳过）。
    func syncSizeFromSurface() {
        guard let stream, let size = surface.colsRows else { return }
        stream.sendResize(cols: size.cols, rows: size.rows)
    }

    /// 关闭会话：取消轮询、关闭终端流并请求内核结束进程/预检。
    func close() async {
        guard !isClosed else { return }
        isClosed = true
        pollTask?.cancel()
        pollTask = nil
        hostKeyPrompt = nil
        rdpCertificatePrompt = nil
        stream?.close()
        stream = nil
        rdpStream?.close()
        rdpStream = nil
        vncStream?.close()
        vncStream = nil
        rdpFocusTask?.cancel()
        rdpFocusTask = nil
        rdpFocusSent = nil
        surface.onInput = nil
        surface.onResize = nil
        surface.onTitleChange = nil
        surface.onFocus = nil
        frameSurface.onInput = nil
        frameSurface.onVNCInput = nil
        frameSurface.onFocus = nil
        onBecomeFocused = nil
        if let id = sessionID {
            sessionID = nil
            await core?.closeSession(id)
        }
    }

    // MARK: - Private

    private func makeStream(sessionID: String) throws -> TerminalStream {
        try TerminalStream(
            socketPath: CorePaths.socketPath,
            sessionID: sessionID,
            eventQueue: .main
        ) { [weak self] event in
            // 事件固定投递到主队列，因此可安全同步回到主执行器并保持数据顺序。
            MainActor.assumeIsolated {
                self?.handle(event)
            }
        }
    }

    private func makeRDPStream(sessionID: String) throws -> RDPStream {
        try RDPStream(
            socketPath: CorePaths.socketPath,
            sessionID: sessionID,
            eventQueue: .main
        ) { [weak self] event in
            MainActor.assumeIsolated {
                self?.handleRDP(event)
            }
        }
    }

    private func makeVNCStream(sessionID: String) throws -> VNCStream {
        try VNCStream(
            socketPath: CorePaths.socketPath,
            sessionID: sessionID,
            eventQueue: .main
        ) { [weak self] event in
            MainActor.assumeIsolated {
                self?.handleVNC(event)
            }
        }
    }

    private func wireFrameSurface() {
        frameSurface.onInput = { [weak self] event in
            self?.rdpStream?.send(event)
        }
        frameSurface.onVNCInput = { [weak self] event in
            self?.vncStream?.send(event)
        }
        frameSurface.onFocus = { [weak self] in
            self?.onBecomeFocused?()
        }
    }

    /// 让当前窗格对应的输入视图获得键盘焦点（RDP/VNC 为画面视图，其余为终端视图）。
    func focusInput() {
        if kind.isRDP || kind.isVNC {
            frameSurface.focus()
        } else {
            surface.focus()
        }
    }

    private func wireSurface() {
        surface.onInput = { [weak self] data in
            self?.stream?.sendInput(data)
        }
        surface.onResize = { [weak self] cols, rows in
            self?.stream?.sendResize(cols: cols, rows: rows)
        }
        surface.onTitleChange = nil
        surface.onFocus = { [weak self] in
            self?.onBecomeFocused?()
        }
    }

    /// 把串口打开失败映射为面向用户的中文提示，同时保留内核原始信息便于排查。
    private func serialOpenFailureMessage(_ error: Error, port: String) -> String {
        if let rpc = error as? RPCError {
            switch rpc.code {
            case -32070:
                return "无法打开串口 \(port)：请确认设备已插入、路径正确且未被其他程序占用。\n内核信息：\(rpc.message)"
            case -32602:
                return "串口参数无效或流控不受支持。\n内核信息：\(rpc.message)"
            default:
                break
            }
        }
        return "无法打开串口 \(port)：\(error.localizedDescription)"
    }

    private func startTelnetStatePolling(sessionID: String, core: CoreService) {
        pollTask?.cancel()
        pollTask = Task { [weak self] in
            await self?.watchTelnetSession(sessionID: sessionID, core: core)
        }
    }

    /// 轮询 session.get 获取 Telnet 连接状态：connecting → running / failed / exited。
    private func watchTelnetSession(sessionID: String, core: CoreService) async {
        while !Task.isCancelled && !isClosed && self.sessionID == sessionID {
            do {
                let info = try await core.getSession(sessionID)
                if isClosed || self.sessionID != sessionID {
                    return
                }
                switch info.state ?? "" {
                case "running":
                    pollTask = nil
                    if case .failed = state {
                        return
                    }
                    telnetConnectedOnce = true
                    state = .connected(sessionID: sessionID, pid: info.pid)
                    syncSizeFromSurface()
                    return
                case "failed":
                    pollTask = nil
                    let message = info.error?.trimmingCharacters(in: .whitespacesAndNewlines)
                    let display = (message?.isEmpty == false)
                        ? TelnetFailureMessages.failureMessage(message!)
                        : "Telnet 会话启动失败。"
                    if case .failed = state {
                        return
                    }
                    state = .failed(display)
                    return
                case "exited":
                    pollTask = nil
                    if case .failed = state {
                        return
                    }
                    if case .exited = state {
                        return
                    }
                    state = .exited(code: -1)
                    return
                default:
                    break
                }
            } catch {
                if !isClosed, self.sessionID == sessionID {
                    pollTask = nil
                    if case .failed = state {
                        return
                    }
                    state = .failed(TelnetFailureMessages.failureMessage(error.localizedDescription))
                }
                return
            }
            try? await Task.sleep(for: .milliseconds(100))
        }
    }

    private func startRDPStatePolling(sessionID: String, core: CoreService) {
        pollTask?.cancel()
        pollTask = Task { [weak self] in
            await self?.watchRDPSession(sessionID: sessionID, core: core)
        }
    }

    /// 轮询 session.get 获取 RDP 连接状态，并在 connecting 期间查询待确认服务器证书。
    private func watchRDPSession(sessionID: String, core: CoreService) async {
        while !Task.isCancelled && !isClosed && self.sessionID == sessionID {
            do {
                let info = try await core.getSession(sessionID)
                if isClosed || self.sessionID != sessionID {
                    return
                }
                switch info.state ?? "" {
                case "running":
                    rdpCertificatePrompt = nil
                    pollTask = nil
                    if case .failed = state {
                        return
                    }
                    rdpConnectedOnce = true
                    state = .connected(sessionID: sessionID, pid: info.pid)
                    syncRDPFocus(core: core)
                    return
                case "failed":
                    rdpCertificatePrompt = nil
                    pollTask = nil
                    let message = info.error?.trimmingCharacters(in: .whitespacesAndNewlines)
                    let display = (message?.isEmpty == false)
                        ? rdpFailureMessage(message!)
                        : "RDP 会话启动失败"
                    if case .failed = state {
                        return
                    }
                    state = .failed(display)
                    return
                case "exited":
                    rdpCertificatePrompt = nil
                    pollTask = nil
                    if case .failed = state {
                        return
                    }
                    state = .exited(code: -1)
                    return
                default:
                    await refreshPendingRDPCertificate(sessionID: sessionID, core: core)
                }
            } catch {
                if !isClosed, self.sessionID == sessionID {
                    pollTask = nil
                    rdpCertificatePrompt = nil
                    if case .failed = state {
                        return
                    }
                    state = .failed(error.localizedDescription)
                }
                return
            }
            try? await Task.sleep(for: .milliseconds(100))
        }
    }

    private func refreshPendingRDPCertificate(sessionID: String, core: CoreService) async {
        do {
            let requests = try await core.pendingRDPCertificates(sessionID: sessionID)
            guard !isClosed, self.sessionID == sessionID else { return }
            if let pending = requests.first(where: { $0.sessionId == sessionID }) {
                if rdpCertRequestInFlight != pending.requestId {
                    rdpCertificatePrompt = pending.prompt
                }
            } else if rdpCertRequestInFlight == nil {
                rdpCertificatePrompt = nil
            }
        } catch {
            // 状态轮询会在下一轮拿到会话错误；这里忽略偶发查询失败。
        }
    }

    private func handleRDP(_ event: RDPStreamEvent) {
        guard !isClosed else { return }
        switch event {
        case .frame(let update):
            frameSurface.apply(update)
        case .error(let message):
            pollTask?.cancel()
            pollTask = nil
            rdpCertificatePrompt = nil
            rdpFocusTask?.cancel()
            rdpFocusTask = nil
            rdpFocusSent = nil
            if case .failed = state {
                return
            }
            state = .failed(rdpFailureMessage(message))
        case .exit(let code):
            pollTask?.cancel()
            pollTask = nil
            rdpCertificatePrompt = nil
            rdpStream?.close()
            rdpStream = nil
            rdpFocusTask?.cancel()
            rdpFocusTask = nil
            rdpFocusSent = nil
            switch state {
            case .failed:
                break
            case .starting, .connecting:
                state = .failed("RDP 会话在连接完成前结束（退出码 \(code)）")
            default:
                state = .exited(code: code)
            }
        case .closed:
            pollTask?.cancel()
            pollTask = nil
            rdpCertificatePrompt = nil
            rdpFocusTask?.cancel()
            rdpFocusTask = nil
            rdpFocusSent = nil
            if case .exited = state { return }
            if case .failed = state { return }
            state = .failed("与内核的 RDP 画面流已断开")
        }
    }

    /// 把内核/helper 的脱敏错误映射为面向用户的中文提示，同时保留原始信息便于排查。
    private func rdpFailureMessage(_ raw: String) -> String {
        let message = raw.trimmingCharacters(in: .whitespacesAndNewlines)
        if message.contains("certificate_rejected") {
            return "已拒绝 RDP 服务器证书，连接已取消。"
        }
        if message.contains("ERRCONNECT_LOGON_FAILURE") || message.contains("ERRCONNECT_AUTHENTICATION_FAILED") {
            return "RDP 登录失败：请检查用户名、域以及该主机在 Keychain 中保存的密码。"
        }
        if message.contains("RDP is not available") {
            return "RDP 不可用：未找到 DockmoorRDPHelper，请重新构建应用。"
        }
        return message.isEmpty ? "RDP 会话失败" : message
    }

    private func rdpStartFailureMessage(_ error: Error) -> String {
        if let rpc = error as? RPCError {
            if rpc.code == -32080, rpc.message.contains("not available") {
                return "RDP 不可用：未找到 DockmoorRDPHelper，请重新构建应用。"
            }
        }
        return error.localizedDescription
    }

    private func startVNCStatePolling(sessionID: String, core: CoreService) {
        pollTask?.cancel()
        pollTask = Task { [weak self] in
            await self?.watchVNCSession(sessionID: sessionID, core: core)
        }
    }

    /// 轮询 session.get 获取 VNC 连接状态：connecting → running / failed / exited。
    private func watchVNCSession(sessionID: String, core: CoreService) async {
        while !Task.isCancelled && !isClosed && self.sessionID == sessionID {
            do {
                let info = try await core.getSession(sessionID)
                if isClosed || self.sessionID != sessionID {
                    return
                }
                switch info.state ?? "" {
                case "running":
                    hostKeyPrompt = nil
                    pollTask = nil
                    if case .failed = state {
                        return
                    }
                    vncConnectedOnce = true
                    state = .connected(sessionID: sessionID, pid: info.pid)
                    return
                case "failed":
                    hostKeyPrompt = nil
                    pollTask = nil
                    let message = info.error?.trimmingCharacters(in: .whitespacesAndNewlines)
                    let display = (message?.isEmpty == false)
                        ? VNCFailureMessages.failureMessage(message!)
                        : "VNC 会话启动失败"
                    if case .failed = state {
                        return
                    }
                    state = .failed(display)
                    return
                case "exited":
                    hostKeyPrompt = nil
                    pollTask = nil
                    if case .failed = state {
                        return
                    }
                    state = .exited(code: -1)
                    return
                default:
                    await refreshPendingHostKey(sessionID: sessionID, core: core)
                }
            } catch {
                if !isClosed, self.sessionID == sessionID {
                    pollTask = nil
                    hostKeyPrompt = nil
                    if case .failed = state {
                        return
                    }
                    state = .failed("无法查询 VNC 会话状态：\(error.localizedDescription)")
                }
                return
            }
            try? await Task.sleep(for: .milliseconds(100))
        }
    }

    private func handleVNC(_ event: VNCStreamEvent) {
        guard !isClosed else { return }
        switch event {
        case .frame(let update):
            frameSurface.apply(update)
        case .error(let message):
            pollTask?.cancel()
            pollTask = nil
            hostKeyPrompt = nil
            if case .failed = state {
                return
            }
            state = .failed(VNCFailureMessages.failureMessage(message))
        case .exit(let code):
            pollTask?.cancel()
            pollTask = nil
            hostKeyPrompt = nil
            vncStream?.close()
            vncStream = nil
            switch state {
            case .failed:
                break
            case .starting, .connecting:
                state = .failed("VNC 会话在连接完成前结束（退出码 \(code)）")
            default:
                state = .exited(code: code)
            }
        case .closed:
            pollTask?.cancel()
            pollTask = nil
            hostKeyPrompt = nil
            vncStream?.close()
            vncStream = nil
            if case .exited = state { return }
            if case .failed = state { return }
            state = .failed("与内核的 VNC 画面流已断开")
        }
    }

    private func startSSHStatePolling(sessionID: String, core: CoreService) {
        pollTask?.cancel()
        pollTask = Task { [weak self] in
            await self?.watchSSHSession(sessionID: sessionID, core: core)
        }
    }

    /// 轮询 session.get 获取 SSH 连接状态，并在 connecting 期间查询待确认主机密钥。
    private func watchSSHSession(sessionID: String, core: CoreService) async {
        while !Task.isCancelled && !isClosed && self.sessionID == sessionID {
            do {
                let info = try await core.getSession(sessionID)
                if isClosed || self.sessionID != sessionID {
                    return
                }
                switch info.state ?? "" {
                case "running":
                    hostKeyPrompt = nil
                    pollTask = nil
                    if case .failed = state {
                        return
                    }
                    state = .connected(sessionID: sessionID, pid: info.pid)
                    syncSizeFromSurface()
                    return
                case "failed":
                    hostKeyPrompt = nil
                    pollTask = nil
                    let message = info.error?.trimmingCharacters(in: .whitespacesAndNewlines)
                    let display = (message?.isEmpty == false) ? message! : "SSH 会话启动失败"
                    if case .failed = state {
                        return
                    }
                    state = .failed(display)
                    return
                case "exited":
                    hostKeyPrompt = nil
                    pollTask = nil
                    if case .exited = state {
                        return
                    }
                    if case .failed = state {
                        return
                    }
                    state = .exited(code: -1)
                    return
                default:
                    await refreshPendingHostKey(sessionID: sessionID, core: core)
                }
            } catch {
                if !isClosed, self.sessionID == sessionID {
                    pollTask = nil
                    hostKeyPrompt = nil
                    if case .failed = state {
                        return
                    }
                    state = .failed(error.localizedDescription)
                }
                return
            }
            try? await Task.sleep(for: .milliseconds(100))
        }
    }

    private func refreshPendingHostKey(sessionID: String, core: CoreService) async {
        do {
            let requests = try await core.pendingHostKeys(sessionID: sessionID)
            guard !isClosed, self.sessionID == sessionID else { return }
            if let prompt = requests.first(where: { $0.sessionId == sessionID }) {
                if hostKeyRequestInFlight != prompt.requestId {
                    hostKeyPrompt = prompt
                }
            } else if hostKeyRequestInFlight == nil {
                hostKeyPrompt = nil
            }
        } catch {
            // 状态轮询会在下一轮拿到会话错误；这里忽略偶发查询失败。
        }
    }

    private func handle(_ event: TerminalEvent) {
        guard !isClosed else { return }
        switch event {
        case .data(let data):
            surface.feed(data)
        case .error(let message):
            pollTask?.cancel()
            pollTask = nil
            hostKeyPrompt = nil
            let display: String
            if kind.isSerial {
                display = "串口连接中断：\(message)"
            } else if kind.isTelnet {
                display = TelnetFailureMessages.failureMessage(message)
            } else {
                display = message
            }
            // 失败原因同时写入终端缓冲并作为错误浮层展示，方便回看。
            let tag = kind.isSerial ? "串口" : (kind.isTelnet ? "Telnet" : "内核")
            surface.feed(Data("\r\n\u{1B}[31m[\(tag)] \(message)\u{1B}[0m\r\n".utf8))
            if case .failed = state {
                return
            }
            state = .failed(display)
        case .exit(let code):
            pollTask?.cancel()
            pollTask = nil
            hostKeyPrompt = nil
            stream?.close()
            stream = nil
            let endedSerialSessionID: String? = kind.isSerial ? sessionID : nil
            if kind.isSerial {
                sessionID = nil
            }
            switch state {
            case .failed:
                break
            case .starting, .connecting:
                if kind.isSerial {
                    state = .failed("串口会话在打开完成前结束（退出码 \(code)）")
                } else if kind.isTelnet {
                    state = .failed("Telnet 会话在连接完成前结束（退出码 \(code)）")
                } else {
                    state = .failed("SSH 会话在连接完成前结束（退出码 \(code)）")
                }
            default:
                state = .exited(code: code)
                let text: String
                if kind.isSerial {
                    text = "[串口会话已结束，退出码 \(code)]"
                } else if kind.isTelnet {
                    text = "[Telnet 会话已结束，退出码 \(code)]"
                } else {
                    text = "[进程已退出，退出码 \(code)]"
                }
                surface.feed(Data("\r\n\u{1B}[2m\(text)\u{1B}[0m\r\n".utf8))
            }
            // 串口断开后内核仍保留已结束的会话记录，这里自动清理，便于重新打开时重新登记。
            if let endedSerialSessionID, let core {
                Task { @MainActor in
                    await core.closeSession(endedSerialSessionID)
                }
            }
        case .closed:
            pollTask?.cancel()
            pollTask = nil
            hostKeyPrompt = nil
            if case .exited = state { return }
            if case .failed = state { return }
            state = .failed("与内核的终端流已断开")
        }
    }
}

/// 一个终端标签页：持有分屏树、窗格集合与当前活动窗格。
@MainActor
@Observable
final class TerminalTab: Identifiable {
    let id = UUID()
    var title: String
    private(set) var panes: [TerminalPane]
    private(set) var layout: TerminalSplitNode
    var activePaneID: UUID
    private var isClosed = false

    init(
        kind: TerminalSessionKind,
        title: String,
        host: RPCHost? = nil,
        initialState: TerminalSessionState = .idle
    ) {
        self.title = title
        let pane = TerminalPane(kind: kind, title: title, host: host, initialState: initialState)
        self.panes = [pane]
        self.layout = .pane(pane.id)
        self.activePaneID = pane.id
        bindFocus(for: pane)
    }

    /// 当前焦点窗格；找不到时回退到第一个窗格。
    var activePane: TerminalPane? {
        panes.first(where: { $0.id == activePaneID }) ?? panes.first
    }

    /// 标签状态取当前活动窗格状态（状态栏、标签圆点与浮层均跟随焦点）。
    var state: TerminalSessionState {
        activePane?.state ?? .idle
    }

    /// 当前活动窗格的会话类型（单窗格时即标签自身类型，用于关闭确认文案）。
    var kind: TerminalSessionKind {
        activePane?.kind ?? .local
    }

    /// 标签内是否仍有活动会话（关闭标签前需要确认）。
    var isActive: Bool {
        panes.contains(where: { $0.isActive })
    }

    func focusPane(_ paneID: UUID) {
        guard panes.contains(where: { $0.id == paneID }) else { return }
        activePaneID = paneID
    }

    /// 把所有窗格的当前终端尺寸同步给内核（切换标签或恢复显示后调用）。
    func syncSizesFromSurfaces() {
        for pane in panes {
            pane.syncSizeFromSurface()
        }
    }

    /// 把 `targetID` 窗格按指定方向拆出一个新窗格（新窗格位于右侧或下方）并设为焦点。
    @discardableResult
    func insertSplitPane(
        _ newPane: TerminalPane,
        splitting targetID: UUID,
        axis: TerminalSplitAxis
    ) -> Bool {
        guard panes.contains(where: { $0.id == targetID }), layout.contains(targetID) else {
            return false
        }
        panes.append(newPane)
        bindFocus(for: newPane)
        let split = TerminalSplitNode.split(
            id: UUID(),
            axis: axis,
            first: .pane(targetID),
            second: .pane(newPane.id)
        )
        layout = layout.replacingPane(targetID, with: split)
        activePaneID = newPane.id
        return true
    }

    /// 从标签移除一个分屏窗格并折叠布局；只剩最后一个窗格时返回 nil。
    func removePane(_ paneID: UUID) -> TerminalPane? {
        guard panes.count > 1,
              let index = panes.firstIndex(where: { $0.id == paneID })
        else {
            return nil
        }
        let pane = panes.remove(at: index)
        if let reduced = layout.removingPane(paneID) {
            layout = reduced
        }
        if activePaneID == paneID {
            activePaneID = layout.paneIDs.first ?? panes.first?.id ?? paneID
        }
        return pane
    }

    /// 关闭标签内全部窗格会话。
    func close() async {
        guard !isClosed else { return }
        isClosed = true
        let allPanes = panes
        for pane in allPanes {
            await pane.close()
        }
    }

    private func bindFocus(for pane: TerminalPane) {
        pane.onBecomeFocused = { [weak self, weak pane] in
            guard let self, let pane else { return }
            self.focusPane(pane.id)
        }
    }
}

/// 多标签终端会话管理器：首启打开本地终端，双击主机时新建 SSH 标签，
/// 并支持把当前标签的当前窗格复制拆分为左右/上下分屏。
@MainActor
@Observable
final class TerminalSessionController {
    private(set) var tabs: [TerminalTab] = []
    var selectedTabID: UUID?

    /// 串口会话面板状态与展示标记（E2）。
    let serialDraft = SerialSessionDraft()
    var isSerialSheetPresented = false
    /// Telnet 明文风险确认面板状态与展示标记（G2）。
    let telnetDraft = TelnetConnectDraft()
    var isTelnetSheetPresented = false
    /// VNC 连接面板状态与展示标记（H4）。
    let vncDraft = VNCConnectDraft()
    var isVNCSheetPresented = false

    private weak var core: CoreService?
    private var didInitialize = false

    /// 当前选中的标签；标签被关闭后自动回退到相邻标签。
    var selectedTab: TerminalTab? {
        if let id = selectedTabID, let tab = tabs.first(where: { $0.id == id }) {
            return tab
        }
        return tabs.first
    }

    var hasTabs: Bool {
        !tabs.isEmpty
    }

    /// 当前活动窗格是否允许分屏（串口会话不支持分屏，避免同一设备被重复打开）。
    var canSplitActivePane: Bool {
        guard let pane = selectedTab?.activePane else { return false }
        switch pane.kind {
        case .local, .ssh:
            return true
        case .serial, .rdp, .telnet, .vnc:
            return false
        }
    }

    /// 内核连接就绪后初始化控制器；不再自动打开本地终端，由工作台起始页或工具栏发起会话。
    func startIfNeeded(core: CoreService) async {
        guard !didInitialize else { return }
        didInitialize = true
        self.core = core
    }

    /// 新建本地终端标签并立即选中。
    @discardableResult
    func openLocalTab(core: CoreService) -> TerminalTab {
        self.core = core
        let tab = TerminalTab(kind: .local, title: "本地终端", initialState: .starting)
        tabs.append(tab)
        selectedTabID = tab.id
        refreshRDPFocus()
        if let pane = tab.panes.first {
            Task { @MainActor [weak pane] in
                await pane?.startLocal(core: core)
            }
        }
        return tab
    }

    /// 双击主机：在已连接的内核上创建 SSH 会话并在新标签中打开。
    @discardableResult
    func openSSH(host: RPCHost, core: CoreService) -> TerminalTab {
        self.core = core
        let trimmedName = host.name.trimmingCharacters(in: .whitespacesAndNewlines)
        let title = trimmedName.isEmpty ? host.hostname : trimmedName
        let tab = TerminalTab(
            kind: .ssh(hostID: host.id, hostName: title, target: host.hostname),
            title: title,
            host: host,
            initialState: .connecting
        )
        tabs.append(tab)
        selectedTabID = tab.id
        refreshRDPFocus()
        if let pane = tab.panes.first {
            Task { @MainActor [weak pane] in
                await pane?.startSSH(core: core, host: host)
            }
        }
        return tab
    }

    /// 从主机库发起 RDP 会话并在新标签中打开；使用主机保存的 RDP 端口/用户名/域配置。
    @discardableResult
    func openRDP(host: RPCHost, core: CoreService) -> TerminalTab {
        self.core = core
        let trimmedName = host.name.trimmingCharacters(in: .whitespacesAndNewlines)
        let title = trimmedName.isEmpty ? host.hostname : trimmedName
        let rdpPort = host.rdpPort > 0 ? host.rdpPort : 3389
        let tab = TerminalTab(
            kind: .rdp(hostID: host.id, hostName: title, target: host.hostname, port: rdpPort),
            title: title,
            host: host,
            initialState: .connecting
        )
        tabs.append(tab)
        selectedTabID = tab.id
        refreshRDPFocus()
        if let pane = tab.panes.first {
            Task { @MainActor [weak pane] in
                await pane?.startRDP(core: core, host: host, port: rdpPort)
            }
        }
        return tab
    }

    /// 打开 VNC 连接面板：强制经 SSH 隧道；检查该主机是否已保存 Keychain 密码（只读状态）。
    func prepareVNCSheet(host: RPCHost, core: CoreService) {
        guard core.isConnected else { return }
        self.core = core
        vncDraft.configure(host: host)
        isVNCSheetPresented = true
        vncDraft.isCheckingCredential = true
        let hostID = host.id
        Task { @MainActor [weak self] in
            guard let self else { return }
            do {
                let status = try await core.credentialStatus(hostID: hostID, purpose: CredentialPurpose.vnc.rawValue)
                guard self.isVNCSheetPresented, self.vncDraft.host?.id == hostID else { return }
                self.vncDraft.credentialConfigured = status.configured
                self.vncDraft.isCheckingCredential = false
            } catch {
                guard self.isVNCSheetPresented, self.vncDraft.host?.id == hostID else { return }
                self.vncDraft.credentialConfigured = false
                self.vncDraft.isCheckingCredential = false
                self.vncDraft.credentialError = error.localizedDescription
            }
        }
    }

    func dismissVNCSheet() {
        guard !vncDraft.isSubmitting else { return }
        isVNCSheetPresented = false
        vncDraft.reset()
    }

    /// 在用户确认远端 VNC 目标与画面尺寸后创建 VNC 标签并异步发起 SSH 隧道连接。
    func confirmVNCConnection(core: CoreService) {
        guard !vncDraft.isSubmitting,
              let host = vncDraft.host,
              let target = vncDraft.makeTarget()
        else {
            return
        }
        vncDraft.isSubmitting = true
        vncDraft.errorMessage = nil
        isVNCSheetPresented = false
        vncDraft.reset()
        _ = openVNC(host: host, target: target, core: core)
    }

    /// 创建 VNC 标签并异步发起强制 SSH 隧道连接。
    @discardableResult
    func openVNC(host: RPCHost, target: VNCConnectTarget, core: CoreService) -> TerminalTab {
        self.core = core
        let tab = TerminalTab(
            kind: .vnc(target),
            title: target.title,
            host: host,
            initialState: .connecting
        )
        tabs.append(tab)
        selectedTabID = tab.id
        refreshRDPFocus()
        if let pane = tab.panes.first {
            Task { @MainActor [weak pane] in
                await pane?.startVNC(core: core, target: target)
            }
        }
        return tab
    }

    /// 打开 Telnet 明文风险确认面板：先读取本次内核运行期的 Telnet 开关状态。
    func prepareTelnetSheet(host: RPCHost, core: CoreService) {
        guard core.isConnected else { return }
        self.core = core
        telnetDraft.configure(host: host)
        isTelnetSheetPresented = true
        telnetDraft.isChecking = true
        let hostID = host.id
        Task { @MainActor [weak self] in
            guard let self else { return }
            do {
                let status = try await core.telnetStatus()
                guard self.isTelnetSheetPresented, self.telnetDraft.host?.id == hostID else { return }
                self.telnetDraft.enabledForRun = status.enabled
                self.telnetDraft.isChecking = false
            } catch {
                guard self.isTelnetSheetPresented, self.telnetDraft.host?.id == hostID else { return }
                self.telnetDraft.enabledForRun = false
                self.telnetDraft.isChecking = false
                self.telnetDraft.errorMessage = "无法读取 Telnet 开关状态：\(error.localizedDescription)"
            }
        }
    }

    func dismissTelnetSheet() {
        guard !telnetDraft.isSubmitting else { return }
        isTelnetSheetPresented = false
        telnetDraft.reset()
    }

    /// 在用户勾选明文风险确认后显式启用 Telnet（仅本次 daemon 运行期）并打开新标签。
    func confirmTelnetConnection(core: CoreService) async {
        guard !telnetDraft.isSubmitting,
              let host = telnetDraft.host,
              let target = telnetDraft.makeTarget()
        else {
            return
        }
        telnetDraft.isSubmitting = true
        telnetDraft.errorMessage = nil
        do {
            let status = try await core.setTelnetEnabled(true, confirmInsecure: true)
            guard status.enabled else {
                telnetDraft.isSubmitting = false
                telnetDraft.errorMessage = "内核未确认启用 Telnet，连接已取消。"
                return
            }
            isTelnetSheetPresented = false
            telnetDraft.reset()
            _ = openTelnet(
                host: host,
                target: target.target,
                title: target.title,
                port: target.port,
                core: core
            )
        } catch {
            telnetDraft.isSubmitting = false
            telnetDraft.errorMessage = TelnetFailureMessages.enableFailure(error)
        }
    }

    /// 创建 Telnet 标签并异步发起明文连接（调用前必须已完成显式启用确认）。
    @discardableResult
    func openTelnet(
        host: RPCHost,
        target: String,
        title: String,
        port: Int,
        core: CoreService
    ) -> TerminalTab {
        self.core = core
        let tab = TerminalTab(
            kind: .telnet(hostID: host.id, hostName: title, target: target, port: port),
            title: title,
            host: host,
            initialState: .connecting
        )
        tabs.append(tab)
        selectedTabID = tab.id
        refreshRDPFocus()
        if let pane = tab.panes.first {
            Task { @MainActor [weak pane] in
                await pane?.startTelnet(core: core, target: target, port: port)
            }
        }
        return tab
    }

    /// 切换当前聚焦 RDP 标签的分辨率（1080p ↔ 4K）。
    /// 仅当 App 处于活跃状态且当前选中的 RDP 窗格已连接时允许；切换会重连该标签并重新确认证书。
    func toggleActiveRDPResolution(core: CoreService) {
        guard NSApplication.shared.isActive,
              let pane = selectedTab?.activePane,
              pane.kind.isRDP,
              pane.canSwitchRDPResolution
        else {
            return
        }
        let target = pane.rdpResolution.toggled
        Task { @MainActor in
            await pane.switchRDPResolution(target, core: core)
        }
    }

    /// 展示串口会话面板并刷新端口列表。
    func openSerialSheet(core: CoreService) {
        guard core.isConnected else { return }
        self.core = core
        serialDraft.errorMessage = nil
        isSerialSheetPresented = true
        Task { @MainActor in
            await refreshSerialPorts(core: core)
        }
    }

    func dismissSerialSheet() {
        isSerialSheetPresented = false
        serialDraft.errorMessage = nil
    }

    /// 通过内核 serial.list 刷新串口发现列表；失败时保留手工输入能力。
    func refreshSerialPorts(core: CoreService) async {
        guard !serialDraft.isLoadingPorts else { return }
        serialDraft.isLoadingPorts = true
        serialDraft.portsError = nil
        defer { serialDraft.isLoadingPorts = false }
        do {
            let ports = try await core.listSerialPorts()
            serialDraft.applyDiscoveredPorts(ports.map(\.name))
        } catch {
            serialDraft.portsError = "无法枚举串口：\(error.localizedDescription)"
        }
    }

    /// 按配置打开串口会话并在新标签中选中。
    @discardableResult
    func openSerialTab(config: SerialSessionConfig, core: CoreService) -> TerminalTab {
        self.core = core
        let tab = TerminalTab(
            kind: .serial(config),
            title: config.title,
            host: nil,
            initialState: .starting
        )
        tabs.append(tab)
        selectedTabID = tab.id
        refreshRDPFocus()
        if let pane = tab.panes.first {
            Task { @MainActor [weak pane] in
                await pane?.startSerial(core: core, config: config)
            }
        }
        return tab
    }

    /// 把当前选中标签的当前窗格按方向拆分：新窗格复制当前窗格的会话类型
    /// （本地终端 → 新的本地终端；SSH → 同一主机的独立 SSH 会话），并设为活动窗格。
    @discardableResult
    func splitActivePane(axis: TerminalSplitAxis, core: CoreService) -> TerminalPane? {
        guard core.isConnected,
              let tab = selectedTab,
              let source = tab.activePane
        else {
            return nil
        }

        switch source.kind {
        case .local:
            let newPane = TerminalPane(
                kind: .local,
                title: source.title,
                host: nil,
                initialState: .starting
            )
            guard tab.insertSplitPane(newPane, splitting: source.id, axis: axis) else { return nil }
            Task { @MainActor [weak newPane] in
                await newPane?.startLocal(core: core)
            }
            focusPaneSoon(newPane)
            return newPane
        case .ssh:
            guard let host = source.host else { return nil }
            let newPane = TerminalPane(
                kind: source.kind,
                title: source.title,
                host: host,
                initialState: .connecting
            )
            guard tab.insertSplitPane(newPane, splitting: source.id, axis: axis) else { return nil }
            Task { @MainActor [weak newPane] in
                await newPane?.startSSH(core: core, host: host)
            }
            focusPaneSoon(newPane)
            return newPane
        case .serial, .rdp, .telnet, .vnc:
            // 串口设备不支持分屏；RDP、Telnet 与 VNC 暂保持单窗格。
            return nil
        }
    }

    func selectTab(_ id: UUID) {
        guard tabs.contains(where: { $0.id == id }) else { return }
        selectedTabID = id
        refreshRDPFocus()
    }

    /// 当前标签在标签数组中的索引；未选择或标签已消失时返回 nil。
    private var currentTabIndex: Int? {
        guard let id = selectedTabID else { return nil }
        return tabs.firstIndex(where: { $0.id == id })
    }

    /// 按位置切换标签（菜单 ⌘1…⌘9）：越界索引会被忽略。
    func selectTab(at index: Int) {
        guard let clamped = TabCycler.clampedIndex(index, count: tabs.count) else { return }
        selectTab(tabs[clamped].id)
    }

    /// 切换到下一个标签（⌘⇧]），末尾回到第一个。
    func selectNextTab() {
        guard let index = TabCycler.nextIndex(current: currentTabIndex, count: tabs.count) else { return }
        selectTab(tabs[index].id)
    }

    /// 切换到上一个标签（⌘⇧[），开头回到最后一个。
    func selectPreviousTab() {
        guard let index = TabCycler.previousIndex(current: currentTabIndex, count: tabs.count) else { return }
        selectTab(tabs[index].id)
    }

    /// 根据当前选中标签与 App 活跃状态刷新所有 RDP 窗格的聚焦状态（后台标签/窗口失活降帧）。
    func refreshRDPFocus() {
        guard let core else { return }
        let appActive = NSApplication.shared.isActive
        let selectedID = selectedTabID
        for tab in tabs {
            let active = appActive && tab.id == selectedID
            for pane in tab.panes where pane.kind.isRDP {
                pane.setRDPFocusDesired(active, core: core)
            }
        }
    }

    /// 更新某标签内的活动窗格（由终端视图获得键盘焦点时触发）。
    func selectPane(tabID: UUID, paneID: UUID) {
        guard let tab = tabs.first(where: { $0.id == tabID }) else { return }
        tab.focusPane(paneID)
    }

    /// 关闭单个分屏窗格：保留同标签其他窗格；只剩一个窗格时等价于关闭标签。
    func closePane(tabID: UUID, paneID: UUID) async {
        guard let tab = tabs.first(where: { $0.id == tabID }) else { return }
        guard tab.panes.count > 1 else {
            await closeTab(tabID)
            return
        }
        guard let pane = tab.removePane(paneID) else { return }
        await pane.close()
        if selectedTabID == tabID, let active = tab.activePane {
            focusPaneSoon(active)
        }
    }

    /// 关闭标签：从标签栏移除并关闭该标签内全部窗格的终端流与内核会话。
    func closeTab(_ id: UUID) async {
        guard let index = tabs.firstIndex(where: { $0.id == id }) else { return }
        let tab = tabs.remove(at: index)
        if selectedTabID == id {
            if tabs.isEmpty {
                selectedTabID = nil
            } else {
                selectedTabID = tabs[min(index, tabs.count - 1)].id
            }
        }
        refreshRDPFocus()
        await tab.close()
    }

    /// 关闭 App 前关闭所有标签与会话。
    func shutdown() async {
        let allTabs = tabs
        tabs.removeAll()
        selectedTabID = nil
        for tab in allTabs {
            await tab.close()
        }
    }

    /// 视图挂载/布局完成后再同步尺寸并聚焦（避免在视图尚未创建时丢失焦点）。
    private func focusPaneSoon(_ pane: TerminalPane) {
        Task { @MainActor [weak pane] in
            try? await Task.sleep(for: .milliseconds(100))
            guard let pane else { return }
            pane.syncSizeFromSurface()
            pane.focusInput()
        }
    }
}