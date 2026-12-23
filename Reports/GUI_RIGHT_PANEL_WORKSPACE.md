# J4 GUI 右侧面板与 SFTP / 端口转发工作区报告

## 目标

按阶段 J 的 J4 计划，把右侧面板从固定 280px、单行堆叠的工程面板改为可调宽、可持久化的工作区：右侧面板宽度默认 340、范围 300–520，并同步设置页；端口转发与 SFTP 头部拆成“标题行（状态 + 主操作）+ 次级工具栏”；SFTP 会话内容划分为“目录 / 传输 / 历史”三个分区，窄宽度下自动折叠次要操作。不修改 Go 内核、RPC 协议与安全机制。

## 完成内容

### 1. 右侧面板可拖动调宽并持久化

- `LayoutMetrics` 调整右侧面板基线：默认 340、最小 300、最大 520。
- `WorkspaceLayout.rightPanelWidth` 从只读 `let` 改为可观察 `var`，新增 `resizeRightPanel(by:)`（向左拖动增宽、向右拖动收窄）与 `setRightPanelWidth(_:)`，初始化与设置同步都执行 300–520 夹取。
- `DockmoorApp` 在右侧面板左边界叠加 `StructureResizeHandle`（9px 命中区、居中 1px 结构线），拖动结束写入 `settings.updateAppearance { $0.rightPanelWidth = ... }`；同时监听 `appearance.rightPanelWidth` 反向更新 `WorkspaceLayout`。
- `AppearanceSettings` 新增 `rightPanelWidth` 字段（默认 340、范围 300–520），补齐 `CodingKeys`、宽容解码、规范化夹取与 `SettingsLimits`；旧 settings.json 缺少该字段时自动回退默认值。
- `SettingsView` 外观 → 布局新增“右侧面板宽度”滑块，与拖动分隔条双向同步并持久化；`AppDelegate` 启动时用持久化值初始化布局。

### 2. 右侧面板头部重排

- `RightPanelView` 保留端口转发 / 文件页签；新增 `SFTPPanelSection` 与 `RightPanelState.sftpSection` 纯 UI 状态，连接 SFTP 时重置到“目录”。
- **端口转发面板**：头部拆为标题行（`端口转发` + `活动/总数` 徽标 + 主操作“新增”）与次级工具栏（`刷新状态` 胶囊按钮 + 记录提示）；不再把刷新与新增挤在同一行。
- **SFTP 面板**：头部拆为标题行（`文件` + `ControlMaster` / `独立 ssh` 状态徽标 + 主操作“连接”或“断开”）与次级工具栏：
  - 常规宽度（≥ 340）：`续传` 胶囊开关、新建文件夹、上传菜单（文件 / 文件夹）、刷新目录。
  - 窄宽度（< 340，覆盖 300–336 区间）：保留新建文件夹，将上传文件 / 上传文件夹 / 刷新目录 / 断点续传折叠进 `…` 菜单，避免窄面板下头部按钮拥挤。
- 连接摘要行去掉与标题徽标重复的模式文案，只保留目标主机；路径栏与统计信息归入“目录”分区。

### 3. SFTP 目录 / 传输队列 / 历史分区

- 会话内容顶部新增三分区页签：
  - `目录`：显示条目数量徽标、路径栏、错误横幅、远端目录列表、空目录与加载态。
  - `传输`：显示当前会话的传输队列（`restored == false`），无任务时给出“暂无传输任务”空状态。
  - `历史`：显示上次会话恢复的中断 / 失败记录（`restored == true`），无记录时给出“暂无历史传输”空状态，并保留既有重试 / 移除操作。
- 页签使用选中下划线、选中强调色与数量徽标；原先把传输列表堆叠在目录顶部的做法已移除。
- `HostConnectionLauncher` 选择 SFTP 时除切换右侧面板为文件页外，同时把 SFTP 分区重置为“目录”。

### 4. 测试补充

- `SettingsTests` 补齐 `rightPanelWidth` 的默认值、编码往返、缺失字段回退、上下界夹取、非有限值回退、磁盘越界值规范化与持久化断言。
- 新增 `WorkspaceLayoutTests`（2 项）：默认宽度与构造夹取；右侧面板拖动方向、双向边界夹取与 `setRightPanelWidth` 同步。

## 真实验证

隔离环境：临时 `HOME` 与 `CFFIXED_USER_HOME` 指向 `/tmp/dockmoor-j4-*`，启动最新 `build/Dockmoor.app` 与隔离 `dockmoord`；另起仅监听 `127.0.0.1:22222` 的临时 OpenSSH 测试服务与独立测试私钥，用于真实 SFTP 会话走查。验证结束后终止测试 App、内核与 sshd，清理临时目录。

| 验证项 | 结果 |
| --- | --- |
| 默认宽度 | 主窗口右侧面板默认 340pt，端口转发标题行与“刷新状态”次级工具栏分层清晰 |
| 设置同步与持久化 | 设置滑块从 340 调到 420 后主窗口即时增宽（起始页卡片由三列重排为两列），`settings.json` 写入 `rightPanelWidth=420`；杀掉 App 与内核后以同一临时 HOME 重启，右侧面板仍为 420pt |
| 下限夹取 | 设置滑块连续递减到 300 后不再变化，主窗口按 300pt 显示 |
| 宽 / 窄头部切换 | 300pt 下 SFTP 会话显示紧凑工具栏（新建文件夹 + `…` 菜单）；调回 340pt 后显示常规工具栏（续传 / 新建文件夹 / 上传 / 刷新） |
| SFTP 分区 | 连接本地测试 sshd 后成功进入 SFTP 会话：标题行显示“文件 / 独立 ssh / 断开”，摘要行显示 `127.0.0.1`；“目录 95”显示路径 `/Users/wenbo` 与目录列表；“传输”“历史”分别显示对应空状态文案 |
| SFTP 连接表单入口 | 头部“连接”与空状态“连接 SFTP…”均可打开预填表单；连接后标题行显示“断开”主操作 |
| 面板宽度拖动 | 受自动化工具限制，`omni_device_use` 的坐标拖动在本机持续返回 `DRAG_DESTINATION_OCCLUDED`，未能录制真实指针拖动；已由 `WorkspaceLayoutTests` 覆盖拖动增量方向与边界夹取，分隔条复用侧边栏同款 `StructureResizeHandle`，设置滑块—布局—落盘—重启链路已端到端验证 |

### 验证环境注意

- 系统 OpenSSH 在解析 `known_hosts` 时使用账号家目录；本地 loopback SFTP 首次确认把临时测试主机 `[127.0.0.1]:22222` 写入了真实 `~/.ssh/known_hosts`。测试后已精确移除该测试条目；未触碰真实 `hosts.db`。后续 GUI 自动化连接测试应通过临时 SSH 配置显式指定独立 `UserKnownHostsFile`。

## 质量门

- `cd App && swift build`：通过。
- `cd App && swift test`：通过，50 tests / 9 suites（DockmoorUITests 41 / 7 + DockmoorFramesTests 9 / 2）。
- `./Scripts/build-mac.sh`：通过，`build/Dockmoor.app` 0.1.0 (1) arm64 重新打包签名；内核、RDP helper、VNC helper 自检通过。
- 未修改 Go 内核、RPC 协议、Keychain 与主机数据库 schema。

## 已知限制与后续

- 右侧面板宽度已持久化到 `settings.json`，但不记忆“右侧面板隐藏/显示”状态；如需记忆可并入设置项。
- “历史”分区目前展示内核恢复的 `restored` 传输记录；当前会话已完成的普通传输仍留在“传输”分区，后续若需要跨会话完整历史需在控制器侧扩展数据模型。
- SFTP 空状态与连接表单中的旧认证说明仍是过期文案（J5 处理）；表单固定高度、底部裁切与统一状态组件也在 J5 处理。
- 下一步推进 J5：统一 Sheet 模板与表单高度、状态组件、凭据区域与过期文案清理；随后 J6 做视觉收口、快捷键补齐与完整 GUI 回归。
