# Dockmoor 主机数据模型升级：多协议配置持久化与收藏/最近使用（I14）

日期：2026-12-23  
范围：`Core/internal/storage`（schema v4 迁移）、`Core/internal/rpc`（host.* 协议扩展）、Swift RPC/主机编辑/连接入口；不改变技术栈与凭据存储方式。

## 1. 背景与目标

I13 已把 Keychain 密码按 SSH / RDP / VNC 用途隔离，但主机库仍只有一套 `hostname + port + username`，导致：

- RDP 端口只能沿用旧启发式（SSH 端口非 22 时借用 `port`），无法单独保存 RDP 端口、用户名与域（domain）；
- VNC 远端目标始终退回 `127.0.0.1:5900`，无法保存 SSH 主机侧实际可达的 VNC 地址；
- 收藏与最近使用无法持久化，列表排序只有名称/主机名/用户名/更新时间。

本轮目标（最小完整步骤）：

1. hosts.db 从 schema v3 迁移到 v4，新增 RDP/VNC 配置列与收藏/最近使用列，保留旧主机数据；
2. 存储层提供默认值、范围/字符校验与 `MarkHostUsed`；
3. JSON-RPC 扩展 `host.create` / `host.update` / `host.list`，新增 `host.markUsed`；
4. Swift 主机编辑表单可配置 RDP/VNC 参数与收藏；RDP / VNC / SSH 连接入口实际消费这些配置；
5. 不保存任何密码；凭据仍只存 macOS Keychain。

## 2. 实现

### 2.1 数据库 schema v4（`Core/internal/storage`）

迁移 `host_protocol_profiles` 为 `hosts` 表新增：

| 列 | 默认值 | 说明 |
| --- | --- | --- |
| `rdp_port` | `3389` | RDP 端口，CHECK 1–65535 |
| `rdp_username` | `''` | RDP 用户名；空表示沿用主机 SSH 用户名 |
| `rdp_domain` | `''` | RDP 登录域（domain） |
| `vnc_remote_host` | `'127.0.0.1'` | SSH 隧道主机侧可达的 VNC 目标主机 |
| `vnc_remote_port` | `5900` | VNC 目标端口，CHECK 1–65535 |
| `favorite` | `0` | 收藏标记，CHECK 0/1 |
| `last_used_at` | `''` | 最近一次发起连接的时间（UTC ISO8601） |

迁移同时执行 `UPDATE hosts SET rdp_port = CASE WHEN port <> 22 THEN port ELSE 3389 END`，保留旧版“SSH 端口非 22 时 RDP 沿用该端口”的历史行为。schema 版本升为 4，重复打开幂等，高于支持的版本仍拒绝打开。

- `storage.Host` / `HostInput` 增加 `rdpPort` / `rdpUsername` / `rdpDomain` / `vncRemoteHost` / `vncRemotePort` / `favorite` / `lastUsedAt`（`lastUsedAt` 仅输出，由 `MarkHostUsed` 管理）。
- 校验：RDP/VNC 端口 1–65535；RDP 用户名/域、VNC 远端主机禁止空白与控制字符；VNC 远端主机禁止以 `-` 开头（避免被当作 ssh 参数）；空值回落默认值。
- `Store.MarkHostUsed(id)` 只更新 `last_used_at`，不修改 `updated_at`；不存在返回 `ErrHostNotFound`，非法 ID 返回 `ErrInvalidInput`。
- `host.list` 排序白名单增加 `favorite` 与 `lastUsedAt`；列表/详情扫描均包含完整协议字段。

### 2.2 JSON-RPC（`Core/internal/rpc`）

- `host.create` / `host.update` 新增可选字段：`rdpPort`、`rdpUsername`、`rdpDomain`、`vncRemoteHost`、`vncRemotePort`、`favorite`；省略/零值按默认值落库。
- 新增 `host.markUsed {id}` → 更新并返回完整主机对象；主机不存在 `-32010`，非法 ID `-32602`。
- `host.list` 支持 `sortBy: favorite` 与 `sortBy: lastUsedAt`。
- 主机返回对象新增上述字段；仍不包含任何凭据字段。

### 2.3 Swift RPC 与主机编辑

- `RPCHost` 解码新增字段（旧内核 JSON 缺失时回落默认值：RDP 3389 / 空用户名与域 / VNC `127.0.0.1:5900` / 未收藏 / 空最近使用）。
- `RPCClient` / `CoreService` 的 `createHost` / `updateHost` 增加对应参数；新增 `markHostUsed(id)`。
- `HostEditorDraft` 增加 `rdpPortText` / `rdpUsername` / `rdpDomain` / `vncRemoteHost` / `vncRemotePortText` / `favorite`；`saveEditor` 校验 RDP/VNC 端口与 VNC 远端主机格式后随主机保存。
- `HostEditorView` 新增“协议配置（RDP / VNC）”区域：RDP 端口、RDP 用户名（留空沿用 SSH 用户名）、RDP 域、VNC 远端主机/端口、收藏复选框，并说明 SSH 字段用于终端/SFTP/端口转发/VNC 隧道。
- `HostSortField` 增加“收藏”“最近使用”；`HostRowView` 对收藏主机显示星标，悬停提示包含 RDP/VNC 配置摘要。

### 2.4 连接入口消费配置

- RDP：`openRDP` 使用 `host.rdpPort`（<=0 回落 3389）；`startRDP` 使用 `rdpUsername`（空则回落 `username`）并传递 `rdpDomain` 给 `session.create(kind:"rdp")`。
- VNC：`VNCConnectDraft.configure(host:)` 用 `host.vncRemoteHost` / `host.vncRemotePort` 作为默认远端目标，SSH 目标/用户/端口仍来自主机 SSH 字段。
- SSH / RDP / VNC 会话发起时异步调用 `host.markUsed` 记录最近使用时间（失败不影响连接）。

## 3. 安全性质

- 新字段全部是连接元数据，不包含密码、私钥或 token；`hosts.db` 仍 0600。
- VNC 远端主机在存储层与 Swift 表单双重禁止以 `-` 开头并禁止空白/控制字符，避免参数注入式值进入后续 ssh 参数；运行时仍由 `vnc` / `forward` 的现有校验与 `ssh -L` 参数数组兜底。
- `host.markUsed` 不接受调用方传入时间戳，只写服务端当前 UTC 时间。
- 密钥/密码链路与 I12/I13 保持一致，未引入新的凭据读取路径。

## 4. 测试与验证

新增/更新测试：

- `Core/internal/storage/storage_test.go`：
  - `TestHostProtocolProfilesDefaultsValidationAndUpdate`：默认值、自定义字段持久化、更新清零回落默认、非法端口/用户名/域/VNC 远端主机拒绝；
  - `TestMarkHostUsedFavoriteAndProtocolSort`：`MarkHostUsed` 写入与错误、按 `lastUsedAt` / `favorite` 排序、列表扫描字段完整；
  - `TestMigrationV3ToV4PreservesHostsAndRDPPort`：构造 v3 旧库（port 22 与 2222 两台主机）升级到 v4，验证版本、默认值与旧 RDP 端口回退保留。
- `Core/internal/rpc/hosts_test.go`：
  - 原 CRUD 测试覆盖 `host.update` 新字段持久化；
  - 新增 `TestHostProtocolProfilesMarkUsedSortAndValidationRPC`：创建默认/自定义主机、`host.markUsed`、收藏/最近使用排序、非法字段 `-32602`、不存在主机 `-32010`。
- `App/Tests/DockmoorUITests/VNCConnectTests.swift`：新增“主机多协议配置解码与 VNC 默认远端目标”，覆盖新字段解码、旧 JSON 默认值、`VNCConnectDraft.configure` 消费 `vncRemoteHost/Port`。

回归结果：

- `cd Core && gofmt -l .` 无输出，`go vet ./...`、`go test -count=1 ./...` 全部通过；
- `go test -race -count=1 ./internal/storage ./internal/rpc ./internal/session ./internal/vnc` 通过；
- `./Scripts/validate-security-audit.sh`：10 项静态安全约束与安全关键包回归通过；
- `./Scripts/validate-core-fullstack-soak.sh`：6 轮通过（SSH 中位 206ms，SFTP 116ms，转发 57ms；fd 14 不变；RSS 12.4→19.9 MiB，+7.4 MiB；无残留进程；真实 hosts.db/known_hosts 未修改）；
- `./Scripts/build-mac.sh` 构建/签名/helper 自检通过；
- `cd App && swift build`、`swift test` 通过（38 tests / 6 suites + 9 tests / 2 suites，共 47 tests / 8 suites）；
- `./Scripts/validate-vnc-h3.sh` 通过（真实 sshd + LibVNCServer + 临时 HOME dockmoord 端到端）。

## 5. 限制与后续

- RDP 域/用户名/端口仅持久化并传入 `session.create(kind:"rdp")`，尚未在真实外部 Windows 主机上验证 domain 登录；RDP 仍只有 1080p/4K 固定分辨率档位。
- VNC 仍只支持无密码/VNCAuth、raw 帧、键鼠（不含滚轮/剪贴板）；VNC 的 SSH 隧道目标仍复用主机 SSH 用户名/端口，未单独设置隧道用户名/端口。
- 串口默认参数、端口转发预设、SFTP 偏好等更多协议配置尚未纳入同一模型；RDP/VNC 的收藏/最近使用排序 UI 已接入，但“最近使用”需刷新列表或切换排序后看到最新值。
- `sftp.open` / `forward.create` / VNC 隧道仍无内联异步首次主机密钥确认。
- 未做 Swift UI 图形化点击级人工验收。
