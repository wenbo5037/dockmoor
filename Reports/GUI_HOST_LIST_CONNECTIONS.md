# J3 GUI 主机列表与统一连接入口报告

## 目标

按阶段 J（GUI 收口）的 J3 计划，把左侧主机列表从“只有名称和地址”的毛坯行升级为可快速辨认协议与状态的工作列表，并把分散在双击、菜单和工具栏中的连接入口收敛到同一个选择器；不修改 Go 内核与 RPC 协议，连接行为沿用既有 SSH / SFTP / RDP / VNC / Telnet / 端口转发实现与 I15 主机密钥确认流程。

## 完成内容

### 1. 主机行信息密度与快捷操作

- `HostRowView` 改为三行结构：名称 + 收藏星标 + 标签数量、`user@host[:port]` 地址、协议徽标（SSH / SFTP / RDP / VNC）。标签名称完整内容放在 tooltip 中，RDP/VNC 的端口与远端目标也进入 tooltip，避免侧栏拥挤。
- `LayoutMetrics.hostRowHeight` 由 38 调整为 56，匹配三行内容与 `minHitTarget` 点击区域。
- 每行右侧新增两个固定操作：`arrow.up.right.circle` 直接打开“连接到主机”选择器，`ellipsis` 打开完整主机菜单；原有单击选中、双击 SSH 的 `HostClickCatcher` 行为保留，尾部按钮通过更晚的 overlay 位于命中层之上。
- 主机菜单补齐统一入口与原缺失项：连接（SSH）、选择连接方式…、打开 SFTP…、通过 RDP 连接…、通过 VNC 连接…（SSH 隧道）、通过 Telnet 连接…（明文）、新建端口转发…、编辑…、删除…。右键菜单复用同一份菜单内容。
- `WorkspaceHomeView` 的主机快捷入口改用 `HostProtocolBadgesView`，不再固定显示 SSH 一个胶囊。

### 2. 收藏 / 最近使用快捷筛选

- `HostFilter` 新增 `.favorites`、`.recent`；`refreshHosts` 按 `favorite` 与 `lastUsedAt` 过滤；`sections` 分别返回单个“收藏”或按 `lastUsedAt` 降序的“最近使用”分组。
- 侧栏搜索框下方新增快捷筛选条：“全部 / 收藏 / 最近”，选中态使用列表选中色与描边；分组下拉菜单同步加入“收藏 / 最近使用”，顶部列表标题与分组标题使用 `currentFilterTitle`。
- 空状态补齐：无收藏提示“暂无收藏主机”并引导到全部主机；无最近记录提示“暂无最近使用记录”并引导到全部主机。

### 3. 统一“连接到主机”选择器

- 新增 `HostConnectionAction`（SSH / SFTP / RDP / VNC / Telnet / 端口转发）、`HostConnectionLauncher`、`HostConnectionPickerState` 与 `HostConnectionPickerSheet`。
- 选择器展示主机卡片（名称、收藏星标、协议徽标、SSH 端口、最多两个标签）与六项动作，按“终端与文件 / 远程桌面 / 其他”分组；Telnet 项带“明文”警示胶囊，动作副标题显示对应端口或远端目标。
- 采用两段式生命周期：`HostConnectionPickerState.choose` 记录 pending 动作并清空 `host` 关闭选择器，随后由 `.sheet(item:onDismiss:)` 的 `onDismiss` 调用 `launchPendingConnection()`，再打开 VNC / Telnet / SFTP / 端口转发表单或直接启动 SSH / RDP，避免多个 Sheet 叠加冲突。
- SFTP / 端口转发动作自动显示并切换右侧面板（文件 / 端口转发），同时用既有 `SFTPPrefill` / `PortForwardPrefill` 填入目标、用户名、SSH 端口和 `hostID`，保留 I12/I13/I15 的凭据与主机密钥流程。

### 4. 验证中发现并修复的数据一致性问题

- 真实验证“最近”筛选为空时发现：工作台起始页直接读取侧栏筛选后的 `hosts`，会误报“主机库为空”。
- 在 `HostListController` 新增独立快照 `libraryHosts`（不受搜索 / 侧栏分组筛选影响），`WorkspaceHomeView` 的主机数量、空状态与快捷入口改读该快照；侧栏筛选切换时后台按名称升序补拉全量列表。复测在“收藏”和“最近”筛选下，起始页仍显示完整主机库与两台主机入口。

## 真实 GUI 验证

隔离环境：临时 `HOME` 与 `CFFIXED_USER_HOME` 同时指向 `/tmp/dockmoor-j3-*`，启动最新 `build/Dockmoor.app` 与隔离 `dockmoord`；未触碰真实 `~/Library/Application Support/Dockmoor/hosts.db` 与 `~/.ssh/known_hosts`。验证结束后终止测试 App 与内核并删除临时目录。

准备两台测试主机：

- PVE 宿主机：`root@192.168.1.57:22`，收藏，标签 homelab、pve；
- Ubuntu 开发机：`wenbo@192.168.1.64:22`，未收藏，标签 dev、ubuntu。

| 验证项 | 结果 |
| --- | --- |
| 主机行布局 | 两台主机均显示名称、地址、标签计数和 SSH / SFTP / RDP / VNC 徽标；收藏主机有星标，未收藏主机无星标 |
| 快捷筛选“全部” | 显示“未分组 2”，两台主机都在列表中；起始页显示“主机库 2 台”与两台快捷入口 |
| 快捷筛选“收藏” | 列表显示“收藏 1”，仅保留 PVE 宿主机；Ubuntu 开发机被过滤掉 |
| 快捷筛选“最近” | 无记录时显示“暂无最近使用记录”与“查看全部主机”；主机被使用后按最近使用分组显示；起始页仍保持完整主机库 2 台 |
| 统一连接选择器 | 从主机行箭头按钮打开；主机卡片显示协议徽标、SSH 22、两个标签；六个动作分组与 Telnet 明文警示均正确显示 |
| 选择器 → SFTP | 选择器关闭后打开“连接 SFTP”表单，目标 `192.168.1.57`、用户名 `root`、端口 `22` 已预填；右侧面板切到“文件” |
| 选择器 → 端口转发 | 打开“新增端口转发”表单，目标 / 用户名 / 端口预填；右侧面板切到“端口转发” |
| 选择器 → VNC | 打开强制 SSH 隧道 VNC 表单，显示隧道主机 `root@192.168.1.57:22` 与远端 VNC 目标 `127.0.0.1:5900` |
| 选择器 → Telnet | 打开明文风险确认表单，显示目标与“本次内核运行期启用”提示，未勾选确认时为禁用态 |
| 选择器 → RDP | 打开 RDP 标签并进入“正在连接 / 正在确认服务器证书”状态 |
| 主机菜单 / 右键菜单 | 菜单内容已补齐 SFTP、端口转发与“选择连接方式…”，与选择器共用同一 `HostConnectionAction` 执行路径（代码与编译验证） |

## 质量门

- `cd App && swift build`：通过。
- `cd App && swift test`：通过，48 tests / 8 suites（DockmoorUITests 39 / 6 + DockmoorFramesTests 9 / 2）。
- `./Scripts/build-mac.sh`：通过，生成并签名 `build/Dockmoor.app` 0.1.0 (1) arm64；内核、RDP helper、VNC helper 自检通过。
- 未修改 Go 内核、RPC 协议、Keychain 与主机数据库 schema。

## 已知限制与后续

- 主机菜单与右键菜单的宿主是 SwiftUI `Menu` / `contextMenu`，自动化点击会等待系统菜单跟踪循环；本轮以代码路径复用、编译和 AX 树确认菜单项配置，未做菜单项逐项点击录制。
- SFTP / 端口转发仍沿用右侧固定宽度面板与既有表单，面板可拖动调宽与表单统一组件留待 J4 / J5。
- “最近使用”依赖既有 `lastUsedAt` 字段（I14），本次未改变写入时机；SSH / RDP / VNC 等发起连接后由既有流程调用 `host.markUsed`。
- 下一步按阶段 J 计划推进 J4：右侧面板可拖动调宽，并收口 SFTP / 端口转发工作区；随后 J5 处理表单高度、状态组件与过期文案，J6 做视觉收口与完整 GUI 回归。
