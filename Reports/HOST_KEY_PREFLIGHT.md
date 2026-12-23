# I15 / D45：SFTP、端口转发与 VNC 隧道首次主机密钥异步确认

## 背景

I14 之前，SSH 终端会话（`session.create(kind:"ssh")`）已有完整的首次连接主机密钥确认流程，但
`sftp.open`、`forward.create` 与 VNC 的强制 SSH 隧道仍依赖 OpenSSH `StrictHostKeyChecking=yes`：
未知主机只返回笼统失败，用户必须先手动建立一个 SSH 终端标签并信任该主机，才能使用 SFTP、端口转发或 VNC。
这与“统一认证管线、首次连接由 UI 确认指纹”的目标不一致。

I15 的目标是让三类非终端入口也走同一套 `Resolver.VerifyHostKey` 预检与指纹确认，同时不阻塞控制连接。

## 核心设计

### 1. 异步主机密钥预检任务（`internal/session`）

`session.Manager` 新增：

- `PendingHostKey` 增加可选字段 `operation`（`ssh` / `vnc` / `sftp` / `forward`）与 `jobId`；
  会话级确认继续使用 `sessionId` 过滤，非会话预检通过 `jobId` 精确匹配。
- `BeginHostKeyCheck(req, operation)`：同步校验参数与 SSH config 后，立即返回
  `{jobId, state:"checking"}`，后台 goroutine 调用 `Resolver.VerifyHostKey`。
- `HostKeyCheckStatus(jobId)`：返回 `{jobId, state, error?}`，状态为
  `checking` / `verified` / `rejected` / `changed` / `failed`。
- 任务结果默认保留 5 分钟、最多 64 个；`CloseAll` 取消全部后台预检并清理待确认请求。
- `prompterFor(owner)` 统一构造主机密钥确认回调：SSH 会话绑定 `sessionId` + `ssh`，VNC 会话绑定
  `sessionId` + `vnc`，预检任务绑定 `jobId` + `operation`。

### 2. JSON-RPC（`internal/rpc`）

新增方法：

- `ssh.hostKeyCheck {target, user?, port?, configPath?, operation}` →
  `{jobId, state, error?}`；`operation` 仅接受 `sftp` / `forward`。
- `ssh.hostKeyCheckStatus {jobId}` → `{jobId, state, error?}`。

新增错误码：

- `-32032` 主机密钥需要确认但调用方未先完成预检（`CodeHostKeyConfirmationRequired`）。
- `-32033` 用户拒绝主机密钥。
- `-32034` 主机密钥与 known_hosts 不一致（硬拒绝，不提示）。
- `-32035` 主机密钥校验失败（探测失败、提示解析失败等）。
- `-32036` 预检任务不存在或已过期。

`session.hostKeyPending` 响应新增 `operation` 与 `jobId`（旧客户端忽略即可）；
`session.hostKeyDecision` 继续负责接受/拒绝。

### 3. 阻塞式 RPC 的防阻塞策略

`sftp.open` 与 `forward.create` 是同步返回结果的阻塞式 RPC，而 Swift 的 `RPCClient` 为 actor 串行调用。
若在 RPC 处理函数内等待最多 2 分钟的用户确认，会阻塞整个控制连接。

因此：

- `sftp.OpenOptions` / `forward.CreateOptions` 新增可选 `HostKeyPrompter`。
- RPC 层为 `sftp.open` / `forward.create` 注入“非交互预检确认器”：若 known_hosts 已信任或预检缓存命中，
  直接通过；若遇到首次连接提示，立即返回 `ErrHostKeyConfirmationRequired`（`-32032`），不阻塞控制连接。
- 客户端先调用 `ssh.hostKeyCheck` 启动后台任务 → 轮询 `ssh.hostKeyCheckStatus` 与 `session.hostKeyPending`
  → 在表单浮层确认指纹 → 状态变为 `verified` 后调用 `sftp.open` / `forward.create`，此时命中预检缓存。
- ControlMaster 复用模式（SFTP `mode:"mux"`、端口转发 mux 分支）跳过二次预检，因为主连接已完成校验。

### 4. VNC 强制 SSH 隧道

- `vnc.SessionOptions` 新增 `HostKeyPrompter`；`session.Manager.CreateVNCWithSecrets` 注入
  会话级 prompter（`sessionId` + `operation:"vnc"`）。
- 新增可选接口 `vnc.HostKeyAwareTunnelOpener`，`SSHTunnelOpener.OpenWithSecretAndPrompter` 把
  prompter 透传给 `forward.CreateWithOptions`，在建立独立 SSH 隧道前执行 `VerifyHostKey`。
- VNC 会话创建仍立即返回 `connecting`，隧道确认在后台进行；UI 在 VNC 窗格 `connecting` 覆盖层显示
  同一 `HostKeyPromptView`。接受后写入 known_hosts 并继续建立隧道/首帧；拒绝、变更或超时使会话失败并显示中文原因。
- 兼容旧测试替身：若 opener 未实现 `HostKeyAwareTunnelOpener`，保留旧 `Open` / `OpenWithSecret` 路径。

### 5. Swift 接入

- `RPCPendingHostKey` 新增可选 `operation` / `jobId`（宽容解码旧内核）；新增 `RPCHostKeyCheckResult`。
- `RPCClient` / `CoreService` 新增 `beginHostKeyCheck`、`hostKeyCheckStatus`。
- 新增 `HostKeyCheckSupport.swift`：`ensureHostKeyConfirmed` 统一执行“启动任务 → 轮询状态/待确认请求 → 表单浮层”，
  `HostKeyCheckText` 统一错误码与任务状态文案。
- `SFTPConnectDraft` / `PortForwardDraft` 增加 `hostKeyPrompt` 与决策防重入；两个连接表单用
  `HostKeyPromptView` 覆盖层确认指纹，等待确认时可取消/关闭并自动拒绝该请求；预检通过后继续原有打开/创建流程。
- `TerminalSessionController` 的 VNC 状态轮询在 `connecting` 阶段调用 `refreshPendingHostKey`，
  `TerminalSplitWorkspace` 在 VNC 窗格内显示 `HostKeyPromptView`；`VNCFailureMessages` 增加拒绝/变更/超时映射。
- 更新 SFTP、端口转发与 VNC 表单安全说明文案。

## 安全性质

- 不自动接受未知主机密钥；接受必须经 UI 对指纹显式确认，拒绝/变更/超时都不会启动实际 SFTP / 转发 / VNC 隧道。
- 主机密钥变更始终硬拒绝（`ErrHostKeyChanged`），不进入确认流程。
- 预检连接仍然只使用无认证探测（`PreferredAuthentications=none`，最小环境，不含 askpass/SSH_AUTH_SOCK）。
- `hostKeyJob` 只保存 jobId/状态/脱敏错误，不保存目标之外的敏感信息；密码、私钥不进入 RPC 或任务状态。
- 预检通过后实际 SFTP/转发/VNC 隧道仍以 `StrictHostKeyChecking=yes` 启动，保留二次校验（TOCTOU 防护）。
- `CloseAll` 取消全部预检任务并清理待确认请求，无常驻 goroutine 泄漏。

## 测试与验证

新增/更新测试：

- `Core/internal/session/ssh_session_test.go`：
  `TestAsyncHostKeyCheckApproveRejectChangedAndValidation`
  （接受后 `verified`、拒绝 `rejected`、变更硬拒绝 `changed`、非法 operation/config 校验、未知 job、
  `CloseAll` 取消并清空 pending）。
- `Core/internal/session/vnc_hostkey_test.go`：
  `TestCreateVNCWithSecretsRoutesHostKeyPromptToSession`（VNC 会话级 pending 的 `operation:"vnc"`、
  拒绝后会话 `failed` 且错误保留 `host key was not accepted`）。
- `Core/internal/rpc/hostkey_test.go`：
  `TestSSHHostKeyCheckRPCPreflightAndEnforcement`（参数与错误码、未预检直接 `sftp.open`/`forward.create`
  返回 `-32032`、拒绝预检后仍拒绝、接受预检后转发创建成功并命中缓存、随后 SFTP 越过预检阶段）。
- `Core/internal/vnc/session_test.go`：
  `TestVNCSessionPassesHostKeyPrompterToAwareTunnelOpener`（aware opener 收到非空 prompter）。
- `App/Tests/DockmoorUITests/VNCConnectTests.swift`：
  `hostKeyPreflightDecoding`（`RPCHostKeyCheckResult` / `RPCPendingHostKey` 新旧 JSON 解码）与 VNC 主机密钥失败文案断言。
- 既有 RPC SFTP/forward fake ssh 脚本补充已知主机探测分支，以验证已知主机静默通过路径。

验证结果：

- `gofmt -l Core` 无输出；`go vet ./...`；`go test -count=1 ./...` 全部包通过。
- `go test -race ./internal/ssh ./internal/session ./internal/sftp ./internal/forward ./internal/vnc ./internal/rpc` 通过。
- `./Scripts/validate-security-audit.sh`：10 项静态约束 + 安全关键包单测/竞态通过。
- `./Scripts/validate-core-fullstack-soak.sh`：6 轮通过（SSH 中位 203ms、SFTP 116ms、转发 57ms；
  fd 15 全程不变；RSS 12.3→19.5 MiB，+7.2 MiB；无残留进程；真实 hosts.db/known_hosts 未修改）。
- `./Scripts/validate-vnc-h3.sh` 通过（真实 sshd + LibVNCServer + 临时 HOME dockmoord 端到端）。
- `./Scripts/build-mac.sh` 通过（`build/Dockmoor.app` 0.1.0 (1) arm64，helper 自检通过）。
- `cd App && swift build` 通过；`cd App && swift test` 通过：
  DockmoorUITests 39 tests / 6 suites + DockmoorFramesTests 9 tests / 2 suites = **48 tests / 8 suites**。

## 当前限制

- SFTP / 端口转发的首次主机密钥确认依赖 Swift 客户端先调用 `ssh.hostKeyCheck`；直接调用阻塞式 `sftp.open` / `forward.create`
  的第三方 RPC 客户端会遇到 `-32032`，需按其 `operation` 完成 `ssh.hostKeyCheck` + `session.hostKeyDecision` 后重试。
- 预检任务结果在内存中保留 5 分钟（最多 64 个），daemon 重启后不保留（known_hosts 中已信任的密钥不受影响）。
- 尚未做 Swift UI 图形化点击级人工验收；首次主机密钥确认的表单浮层与 VNC 窗格浮层通过编译、单元测试与模型测试验证，
  未进行真实鼠标点击端到端测试。
- 其余既有缺口保持：RDP domain/用户名尚未在真实外部 Windows 主机验证；VNC 无滚轮/剪贴板；串口/转发预设与 SFTP 偏好未纳入数据模型。
