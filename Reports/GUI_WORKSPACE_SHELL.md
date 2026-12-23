# J2：主窗口信息架构与导航收口

## 目标

把主窗口从“功能叠加的原型布局”收口成有明确主次层级的工作台：

1. 顶部工具栏提供唯一主操作“新建连接”，右侧面板开关与设置降为次操作；
2. 无打开会话时展示工作台起始页，而不是自动打开本地终端；
3. 状态栏只保留可扫描的一句话摘要，技术细节移入 tooltip；
4. 增加菜单栏命令与常用快捷键，补齐主操作的可发现性。

本轮只改 SwiftUI/AppKit 层，不修改 Go 内核、RPC 协议、安全机制与既有测试基线。

## 实现内容

### 1. 顶部工具栏

- 左侧保留品牌“Dockmoor · 远程连接工作台”，新增主操作 **新建连接**（极光青实心按钮），
  点击弹出统一下拉面板：
  - 新建主机…（⌘N）
  - 新建本地终端（⌘T）
  - 打开串口会话…（⌘⇧T）
- 弹出面板使用自绘 popover（`WorkspaceChromeState` + `WorkspaceButtonLabel` + `ChromeMenuItemButtonStyle`），
  不依赖系统菜单外观，保证与主题一致；快捷键在行尾显示。
- 移除顶部直接暴露的“串口”按钮，避免三个同等权重按钮并列。
- 右侧“隐藏面板/显示面板”与“设置”改为带图标的次操作按钮，tooltip 标注快捷键（⌘⇧B、⌘,）。

### 2. 工作台起始页

- `TerminalSessionController.startIfNeeded` 不再自动打开本地终端；主列无标签时显示 `WorkspaceHomeView`。
- 起始页由三部分组成：
  - **Hero**：产品入口文案与目标说明；
  - **快速开始**：自适应 3 列卡片（窄窗口自动 2 列）——新建主机、本地终端、串口会话、SFTP 文件、
    端口转发、偏好设置；
  - **主机快捷入口**：按“收藏 → 最近使用 → 其余主机”去重展示最多 4 台，点击选中并直接发起 SSH；
    空库/加载失败分别展示空状态卡片与重试/新建主机按钮。
- 左下侧栏空状态同步去掉“Go 内核”技术文案。

### 3. 状态栏精简

- 内核状态只显示“内核已连接 / 正在启动 / 等待就绪 / 不可用”等短句；
  `dockmoord 版本 · 平台 · PID · 主题` 移入 tooltip。
- 当前会话只显示“本地终端 · 已连接”“RDP 已连接（4K）”“VNC 已连接（SSH 隧道）”等摘要；
  sessionId、PID 与完整失败信息移入 tooltip。
- 移除状态栏右侧常驻的主题名，为会话/传输状态留出空间。

### 4. 菜单栏命令与快捷键

新增 `DockmoorCommands.swift`：

- 文件菜单（替换 `newItem`）：
  - 新建主机…：⌘N
  - 新建本地终端：⌘T
  - 打开串口会话…：⌘⇧T
- 新增 **连接** 菜单：
  - 连接所选主机（SSH）：⌘↩
  - 打开 SFTP 面板：⌘⇧F
  - 打开端口转发面板
  - 新增端口转发…
- 显示/视图菜单追加：
  - 隐藏/显示右侧面板：⌘⇧B
  - 刷新主机列表：⌘R

`HostListController` 新增 `selectedHost` 计算属性供命令判断当前选中主机。

### 5. 共用控件

新增 `WorkspaceChrome.swift`：

- `WorkspaceButtonKind` / `WorkspaceButtonLabel` / `WorkspaceButtonStyle`：主/次/轻量按钮的统一颜色、边框、高度与按压反馈；
- `WorkspaceChromeState`：由 AppDelegate 持有的“新建连接”弹出状态（不使用 @State/@Binding 宏）；
- `ChromeMenuItemButtonStyle`：弹出菜单行按压反馈。

## 改动文件

- 新增：`App/Sources/DockmoorApp/WorkspaceChrome.swift`、`WorkspaceHomeView.swift`、`DockmoorCommands.swift`
- 修改：`DockmoorApp.swift`、`AppDelegate.swift`、`HostListController.swift`、`TerminalSessionController.swift`、
  `WorkspaceSkeleton.swift`、`HostSidebarView.swift`
- 未改动：Go 内核、RPC 协议、安全脚本、数据模型

## 验证

- `cd App && swift build`：通过。
- `cd App && swift test`：通过，DockmoorUITests 39 tests / 6 suites + DockmoorFramesTests 9 tests / 2 suites
  （共 48 tests / 8 suites）。
- `./Scripts/build-mac.sh`：通过，`build/Dockmoor.app` 0.1.0（1）arm64，helper 自检通过。
- 隔离 HOME + `CFFIXED_USER_HOME` 真实 GUI 走查：
  - 启动后不再自动创建本地终端，显示工作台起始页（6 张快速开始卡片 + 主机库为空卡片）；
  - 顶部“新建连接”弹出菜单可展开并显示三项与快捷键；
  - 点击“新建本地终端”成功创建会话并切换主区域，状态栏显示精简后的“本地终端 · 已连接”；
  - 顶部“隐藏面板/显示面板”按钮与 ⌘⇧B 可切换右侧面板；
  - ⌘N 打开新增主机表单；⌘T 新建第二个本地终端标签；
  - 菜单栏出现“连接”菜单。
- 真实 hosts.db / known_hosts 未触碰；验证结束后已终止隔离进程并清理临时目录。

## 当前限制与下一步

- 侧栏主机行仍只有名称/星标/`user@host`，缺少协议徽标、收藏/最近分区与悬停快捷动作（J3）。
- 右侧面板仍固定 280px、不可拖动，SFTP/转发头部未重排（J4）。
- 主机编辑表单、SFTP/串口/VNC 表单与连接状态卡尚未统一（J5）；设置页占位文案与旧 SFTP 文案仍待 J5 清理。
- 菜单快捷键目前只覆盖主操作；标签切换、分屏等完整键盘体系与焦点顺序在 J6 收口。
