# Dockmoor 认证管线完善：按用途隔离 Keychain 凭据与 VNC 隧道独立认证（I13）

日期：2026-12-23  
范围：Go 内核 `credentials` / `rpc` / `session` / `vnc` / `forward` 接入与 Swift RPC/主机编辑表单；不修改 hosts.db schema，不改变 Keychain 存储后端与密码单向写入原则。

## 1. 背景与目标

I12 之前，一个主机只使用一个 Keychain 账户 `host:<id>`，SSH、RDP、VNC、SFTP、端口转发和 VNC 的 SSH 隧道共用同一份密码。这会导致：

- VNC 密码与 SSH 登录密码不同的主机无法同时使用；
- VNC 会话的 SSH 隧道无法安全复用 VNC 密码（I12 因此未把 hostId 传给隧道）；
- 用户无法为 RDP / VNC 单独设置或清除密码。

本轮目标（最小完整步骤）：

1. Keychain 账户按用途拆分为 `host:<id>:ssh`、`host:<id>:rdp`、`host:<id>:vnc`；
2. 保留旧版 `host:<id>` 只读兼容回退，避免升级后已有密码立刻失效；
3. SSH / SFTP / 端口转发 / VNC 隧道读取 `ssh` 用途；RDP 读取 `rdp` 用途；VNC helper 读取 `vnc` 用途；
4. VNC 会话同时读取 `vnc` 密码与独立 `ssh` 隧道密码，并在独立 ssh 进程回退时经 fd 3 askpass 注入；
5. Swift 主机编辑表单提供 SSH / RDP / VNC 用途切换与独立状态显示，密码仍单向写入、绝不回显。

## 2. 实现

### 2.1 凭据账户模型（`Core/internal/credentials`）

- 新增 `HostPurpose`（`ssh` / `rdp` / `vnc`）、`ParseHostPurpose`（空字符串默认 `ssh`，未知值返回 `ErrInvalidPurpose`）、`HostAccountFor(hostID, purpose)`（`host:<id>:<purpose>`）与 `HostAccounts(hostID)`（三个用途 + 旧版通用账户，供删除主机时完整清理）。
- `HostAccount(hostID)` 保留为旧版 `host:<id>`，仅用于兼容回退与旧数据清理；新写入一律落到用途独立账户。
- 校验规则不变：账户 1–128 字节、仅允许字母数字及 `. _ - :`；密码非空、≤4096 字节、不含 CR/LF/NUL；错误信息不包含密码。

### 2.2 JSON-RPC（`Core/internal/rpc`）

- `credential.status {hostId, purpose?}` → `{configured, purpose, legacy}`：
  - 先查 `host:<id>:<purpose>`；不存在再查 `host:<id>` 旧账户；
  - `legacy: true` 表示当前用途正在沿用旧版通用密码；无凭据时两者均为 false。
- `credential.set {hostId, purpose?, password}`：只写入 `host:<id>:<purpose>`；默认 `purpose` 为 `ssh`，兼容旧调用方。
- `credential.delete {hostId, purpose?}`：
  - 删除该用途独立账户；
  - 如果删除前该用途没有独立账户（仅靠旧版通用账户回退），同时删除旧版 `host:<id>`，确保清除后状态确实变为未配置；
  - 如果该用途已有独立账户，则不动旧版通用账户，避免误伤其他仍在回退的用途。
- 非法 `purpose`（如 `telnet`、`SSH`、带空格）返回 `-32602`；仍不存在 `credential.get`，响应与错误不包含密码。
- `host.delete` 成功后 best-effort 删除该主机的三个用途账户与旧版通用账户，失败仅记录不含密码的 warning。

### 2.3 内核按用途取密（`Core/internal/rpc/server.go`）

- `savedHostSecret(hostID, purpose)` 统一读取：优先用途独立账户，`ErrNotFound` 时回退 `host:<id>`；其他读取错误映射 `-32060`。
- `session.create(kind:"ssh")` → `ssh` 用途；
- `session.create(kind:"rdp")` → `rdp` 用途；
- `session.create(kind:"vnc")` → VNC helper 使用 `vnc` 用途密码，SSH 隧道使用 `ssh` 用途密码，分别传入 `CreateVNCWithSecrets`；
- `sftp.open hostId` / `forward.create hostId` → `ssh` 用途。

### 2.4 VNC 会话与隧道（`Core/internal/vnc`、`Core/internal/session`）

- `vnc.SessionOptions` 新增 `TunnelSecret`（与 `Password` 分离）；`Session.run` 启动后分别清零两个密码切片。
- 新增可选接口 `vnc.SecretTunnelOpener.OpenWithSecret(...)`：
  - 提供隧道密码且 opener 实现该接口时，用 `OpenWithSecret` 建立隧道；
  - 提供隧道密码但 opener 未实现该接口时，显式失败 `SSH tunnel opener does not support saved credentials`，不静默忽略凭据；
  - 无隧道密码仍调用原有 `Open`。
- `SSHTunnelOpener.OpenWithSecret` 通过 `forward.Manager.CreateWithOptions(..., forward.CreateOptions{Secret: secret})` 建立转发：优先复用 ControlMaster（忽略密码），回退独立 `ssh -L` 时经 fd 3 askpass 注入 SSH 密码。
- `session.Manager` 新增 `CreateVNCWithSecrets(sshReq, remoteHost, remotePort, vncSecret, tunnelSecret, width, height)`；`CreateVNC` 保留为无隧道密码的兼容包装。

### 2.5 Swift RPC 与主机编辑 UI

- `RPCCredentialStatus` 新增可选 `purpose` / `legacy`；`RPCClient` 与 `CoreService` 的 `credentialStatus` / `setCredential` / `deleteCredential` 增加 `purpose` 参数。
- 新增 `CredentialPurpose`（SSH / RDP / VNC）与用途说明；`HostEditorDraft` 保存当前用途、独立状态与 `credentialLegacyFallback`。
- `HostEditorView` 凭据区新增分段选择器：切换用途时清空未保存输入与旧状态，并重新查询该用途 Keychain 状态；沿用旧版通用密码时显示提示，建议重新保存为当前用途凭据。
- `saveEditor` 按当前用途调用 `setCredential` / `deleteCredential`；`prepareVNCSheet` 查询 `vnc` 用途状态；VNC 连接说明明确 VNC 密码与 SSH 隧道凭据相互隔离；主机编辑说明补充 SSH / RDP / VNC 独立账户与 VNC 隧道使用 SSH 凭据。
- Swift 仍不使用 `@State` / `@Binding` / `@Bindable`，新增 UI 仅 SwiftUI + AppKit。

## 3. 安全性质

- 密码仍只存 macOS Keychain（服务名 `com.wenbo.dockmoor.credentials`），不写 SQLite/JSON/日志；`credential.get` 不存在，RPC 不接收/回传密码。
- 三个用途账户彼此隔离，避免把 VNC 密码误用于 SSH，或把 RDP 密码误用于 VNC；VNC 会话的两个密码都只交给对应目标（helper fd 3 vs 隧道 askpass fd 3）。
- 旧版通用账户仅在用途独立账户不存在时只读回退；写入新密码立即覆盖该用途并脱离回退。
- VNC 隧道 opener 不支持密码时显式失败，避免“以为用了保存密码实际静默忽略”的安全/可用性歧义。
- 主机密钥仍强制 `StrictHostKeyChecking=yes`；ControlMaster 复用仍优先且不读取密码。

## 4. 测试与验证

新增/更新测试：

- `Core/internal/credentials/credentials_test.go`：`HostAccountFor` 三用途、`HostAccounts` 完整性与账户合法性、`ParseHostPurpose` 默认与非法值。
- `Core/internal/rpc/credential_test.go`：
  - 新增 `TestCredentialRPCPurposeIsolationAndLegacyFallback`：三用途独立写入/查询/删除、旧版通用账户回退与 `legacy` 标记、删除独立账户不动旧账户、删除仅回退用途清理旧账户、默认用途为 `ssh`、非法用途 `-32602`；
  - 更新 `TestCredentialRPCFlowNoPersistenceAndRedaction` 校验 `host:<id>:ssh` 写入与删除主机清理四个账户；
  - 更新 SSH 会话 hostId 测试使用 `ssh` 用途账户并校验 Get 次数/账户。
- `Core/internal/rpc/vnc_frame_test.go`：fake 隧道实现 `OpenWithSecret`，分别写入 `vnc` 与 `ssh` 用途密码，断言隧道收到 `ssh` 用途密码、VNC helper 使用 `vnc` 用途密码并认证成功。
- `Core/internal/rpc/rdp_frame_test.go`：RDP 凭据测试改用 `rdp` 用途账户。
- `Core/internal/vnc/session_test.go`：新增 `TestVNCSessionRejectsTunnelSecretWithoutSupport`（非 secret opener 显式失败）与 `TestVNCSessionPassesTunnelSecretSeparately`（真实 helper/LibVNCServer 下 VNC 密码与隧道密码分离）。
- `Scripts/validate-vnc-h3.sh`：Go 测试正则纳入上述两项 VNC 新测试。

回归结果：

- `cd Core && gofmt -l .` 无输出，`go vet ./...`、`go test -count=1 ./...` 全部通过；
- `go test -race -count=1 ./internal/credentials ./internal/rpc ./internal/vnc ./internal/session ./internal/sftp ./internal/forward` 通过；
- `./Scripts/validate-security-audit.sh`：10 项静态安全约束与安全关键包回归通过；
- `./Scripts/validate-core-fullstack-soak.sh`：6 轮真实 OpenSSH 全栈 soak 通过（SSH/SFTP/转发中位 201/114/55ms，fd 14 不变，RSS 12.3→19.6 MiB，+7.3 MiB，无残留进程，真实 hosts.db/known_hosts 未修改）；
- `./Scripts/build-mac.sh` 构建/签名/helper 自检通过；
- `cd App && swift build` 与 `swift test` 通过；
- `./Scripts/validate-vnc-h3.sh`：新增 VNC secret 测试与真实本机 sshd + LibVNCServer 测试服务器 + 临时 HOME dockmoord 端到端通过（强制 127.0.0.1 隧道、首帧/脏块、键鼠、关闭清理、无残留）。

## 5. 限制与后续

- 旧版 `host:<id>` 通用密码仍会在对应用途没有独立密码时被回退使用；用户需在主机编辑页分别保存 SSH / RDP / VNC 凭据才能完全脱离共享旧密码。删除仅靠旧密码回退的某一用途会同时删除旧版通用账户（会影响其他仍在回退的用途），这是为了让“清除”立即生效而做的取舍。
- 主机数据模型仍只有单一 hostname/port/username；RDP domain、VNC remote target、多协议独立端口/用户名/凭据账号（按账号而非仅按协议用途）尚未持久化，属于下一步主机数据模型升级。
- `sftp.open` / `forward.create` / VNC 隧道仍未提供内联异步首次主机密钥确认；首次连接某主机仍需先经 SSH 会话接受主机指纹或 known_hosts 已存在记录。
- VNC 会话的 SSH 隧道密码路径由 fake 隧道 + 真实 helper 测试与 VNC 会话单元测试覆盖；真实 sshd 端到端仍使用无认证 VNC 服务器，未额外触碰真实 macOS Keychain 做 UI 点击级验证。
- 未进行 Swift UI 图形化人工验收；凭据用途选择器仅经过编译、既有 Swift 测试与逻辑代码覆盖。
