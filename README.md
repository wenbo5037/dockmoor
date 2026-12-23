# Dockmoor（泊坞）· 远程连接工作台

Dockmoor 是一个本地运行、原生（SwiftUI + AppKit）的 macOS 远程连接客户端。业务逻辑、会话管理、协议、存储与安全校验全部放在 Go 内核 `dockmoord` 中，SwiftUI 只负责展示与交互。Go 内核按跨平台边界设计，未来可在 Windows / Linux 上只替换 UI 与平台适配层。

- macOS App 名：`Dockmoor`
- Bundle ID：`com.wenbo.dockmoor`
- 应用数据目录：`~/Library/Application Support/Dockmoor`
- Go 内核：`dockmoord`
- 独立 Helper：`DockmoorRDPHelper`、`DockmoorVNCHelper`
- 默认主题：`Dockmoor Aurora`

## 当前状态

当前已完成 **阶段 A（工程底座）A1–A7**、**阶段 B 的 B1–B5**、**阶段 C 的 C1–C11**、**阶段 D 的 D1–D8（SFTP 会话、目录浏览、文件传输、文件操作、传输队列/重试、目录递归传输、传输历史持久化、单文件断点续传、历史中断自动/手动续传重试）**、**阶段 E 的 E1–E3（Go 内核串口接入、Swift UI 串口会话、拔插/断开/重开/错误提示与内存报告）**、**阶段 F 的 F1（RDP helper 最小可执行程序：FreeRDP 初始化、core 握手、共享内存帧环骨架、打包签名）**、**F2（RDP 连接：NLA+TLS/TLS 协商、证书指纹捕获与 UI 确认模型/视图、禁止旧式 RDP Security、清晰连接失败报错）**、**F3（RDP 离屏 framebuffer/脏矩形/共享内存三缓冲、真实 shadow server 首帧与脏矩形读取、键鼠/Unicode/滚轮输入转发、Swift `DockmoorFrames` 显示/缩放/输入映射模块）** 与 **F4（第一批 Go 内核 RDP 会话生命周期与懒启动、`KindRDP`/daemon RPC、证书确认/拒绝、core→UI 二进制帧流与输入帧、helper 崩溃检测与清理；第二批 Swift RPC/UI 接入：`RDPStream` 画面重组与输入编码、RDP 证书确认浮层、主机菜单新建 RDP 标签、`DockmoorFrameView` 实际画面渲染；第三批 RDP 单标签重启/重新连接：失败浮层“重新连接”按钮、旧流/旧会话清理与 `FrameSurface.reset()` 清空旧帧序号；第四批 RDP 聚焦状态与后台降帧：`session.rdpFocus`、内核 250ms 后台帧节流、标签切换/App 失活自动同步；第五批 RDP 4K 聚焦切换：`session.create` 分辨率档位校验（1920×1080 默认 / 3840×2160）、聚焦 RDP 标签工具栏 `4K ↔ 1080p` 切换（重连并重新确认证书））**、**F5（真实 RDP 服务全链路验收、1080p/4K 首帧与内存采样、验证报告与外部主机验收清单）**、**阶段 G 的 G1（Telnet 明文协议内核/RPC 接入：默认关闭、显式确认启用、IAC 选项协商、终端流输入输出、NAWS 与连接失败语义）**、**G2（Swift RPC/UI 接入 Telnet：明文风险确认 Sheet、每次连接显式勾选、运行期开关状态提示、主机菜单入口、Telnet 标签连接/失败重连/状态栏与窗格明文提示、禁止分屏）**、**G3（真实 GNU telnetd 端到端、PTY/NAWS、远端断开、串行/并发/连续输出/长连接稳定性、dockmoord 内存采样与真实验证报告）**、**阶段 H 的 H1（VNC helper 最小可执行程序：LibVNCClient 0.9.15 初始化、core 握手、DKMV 共享内存帧环骨架、fd 3 secret 通道、打包签名）**、**H2（VNC 真实连接/认证：仅 127.0.0.1、none/VNCAuth、首帧与脏矩形发布、键鼠输入、运行期断线检测、真实 LibVNCServer 测试服务器与集成验证）**、**H3（VNC 强制 SSH 隧道、Go 内核 VNC 会话生命周期、daemon RPC/二进制帧流与真实 sshd 端到端验证）**、**H4（Swift VNC RPC/UI 接入：VNC 二进制画面流与键鼠输入编码、连接表单/校验/失败提示、主机菜单 VNC 入口、强制 SSH 隧道提示、VNC 标签与画面/键鼠输入、单标签重连/断线提示/状态栏与关闭清理、禁止分屏）**、**H5（VNC 一键回归/内存采样与最终验证报告：`validate-vnc.sh`、H3 可选 RSS 采样、H1–H4 验收矩阵、限制与外部真实 VNC 主机人工验收清单，报告见 `Reports/VNC_VALIDATION.md`）**、**阶段 I 的 I1（Go 内核稳定性/安全基线审计与 IPC 加固：RPC 控制响应写超时、IPC 并发连接上限、Keychain 写入/错误路径密码缓冲清零、7 个回归测试与一键验证脚本，报告见 `Reports/SECURITY_STABILITY_AUDIT.md`）**、**I2（IPC 首消息超时、控制连接/本地 PTY 会话短时 soak、半开连接回收与 fd/RSS 资源曲线验证，脚本 `validate-core-soak.sh`，报告见 `Reports/SOAK_VALIDATION.md`）**、**I3（dockmoord 信号/RPC 退出清理：`CloseAll` 有界等待子进程退出、SIGTERM/SIGINT/RPC shutdown/SIGKILL 活跃会话与陈旧 socket 重启验证，脚本 `validate-core-lifecycle.sh`，报告见 `Reports/LIFECYCLE_VALIDATION.md`）**、**I4（安全审计：私有目录/文件拒绝符号链接加固、`EnsurePrivateDir`/`EnsurePrivateFile` 回归测试、8 项静态安全约束扫描与安全关键包单测/竞态验证，脚本 `validate-security-audit.sh`，报告见 `Reports/SECURITY_AUDIT.md`）**、**I5（解析器 Go fuzz harness：`parseControlRequest` 抽取、RPC 流帧/控制 JSON/VNC 与 RDP Begin 元数据/帧环头 6 个 fuzz 目标与 `validate-fuzz.sh` 短时门槛，报告见 `Reports/FUZZ_VALIDATION.md`）**、**I6（私有目录/文件同 UID TOCTOU 加固：Unix `O_NOFOLLOW` 打开、fd 级 `Fstat` 类型校验与 `Fchmod` 收紧权限、Windows 回退与 5 个回归测试、静态审计增至 9 项，报告见 `Reports/FILESYSTEM_HARDENING.md`）**、**I7（真实 OpenSSH 全栈 soak：SSH 交互 + SFTP 上传/下载 + 本地端口转发 + 控制连接混合循环，fd/RSS 采样、残留进程检查与真实 hosts.db/known_hosts 保护，脚本 `validate-core-fullstack-soak.sh`，报告见 `Reports/FULLSTACK_SOAK_VALIDATION.md`）**、**I8（SFTP 本地文件 O_NOFOLLOW 加固：平台 `OpenPrivateFileNoFollow`、下载临时文件/断点元数据/上传源文件统一接入、4 个回归测试与静态审计增至 10 项，报告见 `Reports/SFTP_LOCAL_HARDENING.md`）**、**I9（VNC/RDP helper 控制协议解析抽取为纯函数并新增 4 个 hello/reply fuzz 目标，`validate-fuzz.sh` 扩至 10 个目标，报告见 `Reports/HELPER_PROTOCOL_FUZZ.md`）**、**I10（VNC/RDP 输入帧解码抽取为 `decodeVNCInput`/`decodeRDPInput` 并新增 2 个 fuzz 目标，`validate-fuzz.sh` 扩至 12 个目标，报告见 `Reports/INPUT_FRAME_FUZZ.md`）**、**I11（更长全栈 soak：20 轮 × 1 MiB SFTP，定位并修复 OpenSSH 10.6 `PerSourcePenalties` 下主机密钥预检重复未认证连接问题，新增 Resolver 预检成功缓存与测试，报告见 `Reports/LONG_SOAK_VALIDATION.md`）**、**I12（SSH 认证管线统一：抽取 `Resolver.PrepareAskpass`，`sftp.open` / `forward.create` 支持 `hostId` 从 Keychain 读取密码并经 fd 3 askpass 注入独立 ssh 进程，Swift 表单透传且手动改目标自动清除 hostID，报告见 `Reports/SSH_AUTH_UNIFICATION.md`）**、**I13（按用途隔离 Keychain 凭据：`host:<id>:ssh|rdp|vnc` 独立账户 + 旧版 `host:<id>` 只读回退，VNC helper 与 SSH 隧道分别使用 vnc/ssh 凭据，Swift 主机编辑页按用途管理密码，报告见 `Reports/CREDENTIAL_PURPOSES.md`）**、**I14（主机数据模型多协议配置持久化：schema v4 新增 RDP 端口/用户名/域、VNC 远端 host/port、收藏与最近使用，`host.markUsed`、排序与 Swift 编辑/连接入口消费，报告见 `Reports/HOST_PROTOCOL_PROFILES.md`）**、**I15（SFTP / 端口转发 / VNC 隧道首次主机密钥异步确认：`ssh.hostKeyCheck` / `ssh.hostKeyCheckStatus` 后台预检任务与 `session.hostKeyPending` 统一指纹确认，阻塞式 `sftp.open` / `forward.create` 使用非交互确认器避免卡死控制连接，VNC 会话注入 session-scoped prompter 并在窗格内确认，Swift 表单/窗格浮层接入，报告见 `Reports/HOST_KEY_PREFLIGHT.md`）**：

当前进入 **阶段 J（GUI 收口）**：J1 已完成隔离环境真实 GUI 走查与缺口清单（`Reports/GUI_GAP_AUDIT.md`）；J2 已完成主窗口信息架构与导航收口（`Reports/GUI_WORKSPACE_SHELL.md`）：工具栏主操作“新建连接”弹出菜单、工作台起始页、精简状态栏与菜单栏快捷键；J3 已完成主机列表与统一连接入口（`Reports/GUI_HOST_LIST_CONNECTIONS.md`）：主机行三行信息与协议徽标、收藏/最近快捷筛选、统一“连接到主机”选择器、主机菜单补齐 SFTP/端口转发入口，并修复起始页主机库与侧栏筛选耦合问题；J4 已完成右侧面板与 SFTP/端口转发工作区（`Reports/GUI_RIGHT_PANEL_WORKSPACE.md`）：右侧面板可拖动调宽（300–520，默认 340）并持久化、端口转发/SFTP 头部拆分为标题行与次级工具栏、窄宽度折叠次要操作、SFTP 目录/传输/历史三分区；J5 已完成表单与状态组件统一（`Reports/GUI_FORMS_STATUS.md`）：`DockmoorSheet` 统一外壳与按钮层级、6 个主机/连接/串口表单接入、主机协议配置默认折叠、SFTP/VNC/设置页过期与内部术语清理、连接中取消/失败复制诊断/确认浮层统一；J6 已完成视觉收口与 GUI 回归（`Reports/GUI_VISUAL_REGRESSION.md`）：新增 `EmptyStateView`/`StatusBadge` 共用组件、统一按钮禁用态、清理端口转发残留术语、新增“标签页”菜单（⌘⇧[ / ⌘⇧] / ⌘1…9 / ⌘D 分屏）与 `TabCycler` 单测，并完成隔离环境主窗口点击走查。阶段 J（J1–J6）GUI 收口全部完成。

- A1：`Core/` Go module（`dockmoor/core`），`cmd/dockmoord` 入口
- A2：`App/` SwiftPM 工程与最小 SwiftUI 入口
- A3：`Scripts/build-mac.sh` 一键编译 Go 内核与 Swift App，组装 `build/Dockmoor.app` 并 ad-hoc 签名（Hardened Runtime）
- A4：`internal/platform`（应用数据目录、0700/0600 权限、SSH / shell 路径）、`internal/security`（日志前缀与脱敏）
- A5：Unix domain socket IPC（0700 目录 / 0600 socket、对端 UID 校验）、换行分隔 JSON-RPC 2.0（`handshake` / `ping` / `shutdown`）、`cmd/dockmoorctl` 调试 CLI
- A6：Swift App 启动或附着 `dockmoord`、握手 + ping、退出清理，窗口显示内核状态
- A7：本地 PTY 会话（`internal/pty`、`internal/session`）、终端二进制帧协议、`session.create` / `session.resize` / `session.close` RPC；Swift 侧 `TerminalStream` + `DockmoorTerminal`（SwiftTerm 1.11.2）渲染可用 zsh 终端；`Scripts/measure-memory.sh` 内存基线
- B1：新增 `DockmoorUI` 主题模块：集中定义 Dockmoor Aurora 核心色板与终端 ANSI 16 色（`ThemeColor` / `Theme` / `ANSIPalette`），SwiftUI（`@Environment(\.theme)`）与 SwiftTerm（背景/前景/光标/选区 + `installColors`）共用同一套 token，UI 代码不再硬编码颜色；光标默认块状不闪烁
- B2：主窗口骨架与排版基线：`LayoutMetrics` 集中定义 4pt 网格间距、窗口 1280×800（最小外框 1000×640）、侧边栏 260（可拖动 220–340，1px 结构线 + 9px 命中区）、主机列表占位行高 38 / 搜索框 32、顶部工具栏 44、标签栏 36（标签左右内边距 12、间距 4、关闭命中区 28）、终端容器内边距 12、右侧可折叠面板占位（280）、状态栏 24；`WorkspaceLayout` 持有布局状态
- B3：设置模型与本地 JSON 持久化：`DockmoorSettings`（`schemaVersion: 1`）含「外观」「终端」两组可调项模型（枚举、范围与默认值集中在 `SettingsLimits`），宽容解码缺失字段/未知枚举，加载与保存前统一夹取范围；`SettingsStore` 读写 `~/Library/Application Support/Dockmoor/settings.json`（目录 0700、文件 0600，临时文件 + rename 原子写入），首次启动写默认值、损坏 JSON 回退默认且不覆盖原文件；修改接口立即落盘；App 启动时读取设置并把侧边栏宽度应用到主窗口。新增 `DockmoorUITests`（9 个测试）
- B4：设置窗口（左侧分类、右侧表单；工具栏“设置”或 ⌘, 打开）与可调项控件接入实际行为：
  - 主题选择（内置 `Dockmoor Aurora` + 自定义主题）、主题 JSON 导入/导出（`ThemeDocument` schemaVersion 1，需完整提供 41 个颜色字段与 ANSI 16 色；拒绝与内置主题重名；自定义主题原子保存到 `themes.json`，目录 0700 / 文件 0600）；切换后主窗口、设置窗口与已打开终端即时换色
  - 终端字体族（自动回退链 `JetBrainsMono Nerd Font → JetBrainsMono Nerd Font Mono → JetBrains Mono NL → JetBrains Mono → 系统等宽字体`；列出现已安装等宽 / Nerd Font，可搜索、可手动输入；带真实字体预览）、字号 10–24、字体粗细、中文字体回退（CoreText cascade list 注入，默认 PingFang SC）
  - 光标样式（块状 / 竖线 / 下划线）与光标闪烁、终端内边距 4–24、背景透明度 20%–100%（与窗口底色合成）、侧边栏宽度 220–340（与拖动分隔条双向同步，拖动结束落盘）、标签栏密度（紧凑 / 标准 / 宽松）
  - 终端：scrollback 行数 100–100,000（默认 10,000，通过 `changeHistorySize` 即时生效）、全局滚动缓冲内存估算（单会话 / 20 会话 / 1.5 GB 预算，超预算以警告色提示）、终端响铃开关、复制后清除选区、粘贴多行前确认（AppKit `NSAlert`）
  - SwiftTerm 1.11.2 不支持的行高、字距、连字不放置无效控件，在设置页显示“当前库不支持 · 已隐藏”并说明原因
  - `DockmoorUITests` 扩充到 15 个测试（主题 JSON 往返/校验、主题目录导入导出与权限、字体解析与中文回退、滚动缓冲估算）
- B5：固定项只读展示、恢复默认设置与持久化测试补充：
  - 设置窗口新增「固定项」分类，只读展示、不放置任何可编辑控件：安全固定项（主机指纹、凭据与日志、本地 IPC / 文件权限、绝对路径参数数组、VNC 隧道 / RDP NLA+TLS、Telnet 默认关闭与禁用 WebView、Helper 进程隔离）、Dockmoor Aurora 核心色板（41 个界面 / 终端 token 与 ANSI 16 色的色块、名称与十六进制值）、排版与间距固定基线（4pt 网格、最小点击区 28×28、工具栏 44 / 标签栏 36 / 状态栏 24、字号层级、控件与棱线、窗口与列表基线）
  - 侧栏新增「恢复默认设置…」：AppKit 确认框（提示不会删除 `themes.json`），确认后外观与终端立即恢复默认值、主题回到 `Dockmoor Aurora`，并原子重写 `settings.json`（0600）；错误提示与成功提示同步显示
  - `SettingsStore.resetToDefaults()`：重置为 `DockmoorSettings.default` 并落盘；`DockmoorUITests` 扩充到 18 个测试（默认值恢复并重载、损坏文件上恢复默认清除错误、连续修改多字段持久化）
- C1：Go 内核 SQLite 主机库（`internal/storage`，`modernc.org/sqlite v1.64.0`，纯 Go 无 cgo）：
  - 数据库位于 `~/Library/Application Support/Dockmoor/hosts.db`：目录 0700、文件 0600；迁移记录在 `schema_migrations`（当前 schema v4；v2 新增 `sftp_transfers` 传输历史表，v3 为历史重试新增 `resume` / `interrupted` / `target` 列，v4 为 `hosts` 新增 `rdp_port`/`rdp_username`/`rdp_domain`/`vnc_remote_host`/`vnc_remote_port`/`favorite`/`last_used_at` 列并保留旧 RDP 端口回退规则），重复打开幂等，检测到更高版本 schema 时拒绝打开
  - 表：`host_groups`、`hosts`（name / hostname / port / username / rdp_port / rdp_username / rdp_domain / vnc_remote_host / vnc_remote_port / favorite / last_used_at / group_id / notes / created_at / updated_at）、`tags`、`host_tags`；外键开启：删除分组将主机 `group_id` 置空，删除标签/主机级联清理关联；表结构不含任何密码、口令或 token 字段
  - 主机 / 分组 / 标签 CRUD：创建/更新主机时按标签名自动创建并关联标签，更新整体替换标签；批量替换标签、统一去空格、去重、长度/控制字符/端口/分组存在性校验；查询返回主机标签列表
  - 搜索与排序：`host.list` 对名称、主机名、用户名、备注与标签名做子串搜索（转义 `%` / `_` / `\`，不区分 ASCII 大小写），支持按 `groupId` 过滤，支持 `name` / `hostname` / `username` / `favorite` / `lastUsedAt` / `createdAt` / `updatedAt` 与 `asc` / `desc` 排序（白名单映射，不拼接输入）
  - JSON-RPC 接口：`group.list/create/update/delete`、`tag.list/create/update/delete`、`host.list/get/create/update/delete/markUsed`；新增错误码 `-32010`–`-32014` 对应主机/分组/标签不存在与分组/标签重名；握手前仍拒绝所有业务方法
  - Go 测试：storage、rpc、platform 覆盖权限、迁移、schema 不含凭据字段、CRUD、搜索排序、并发写、RPC 全流程与错误映射；`go vet`、`go test`、`go test -race`、Linux/Windows 交叉编译全部通过
- C2：SSH config 路径读取与 `ssh -G` 生效配置解析（`internal/ssh`，只读，不建立网络连接）：
  - `internal/platform` 新增 `SSHConfigPath()`：返回当前用户默认 `~/.ssh/config`（Windows 为 `%USERPROFILE%\.ssh\config`）绝对路径，不创建目录、不修改文件
  - `ssh.NewResolver(sshPath, defaultConfigPath)`：`sshPath` 与默认配置路径必须是绝对路径；`InspectConfigPath(configPath?)` 只读 `stat` 检查默认或显式配置路径（不存在返回 `exists:false`；相对路径或非普通文件报错）
  - `Resolve(ctx, {target, user?, port?, configPath?})`：以绝对路径 `/usr/bin/ssh` + 参数数组调用 `ssh -G`（`-G [-F <config>] [-l <user>] [-p <port>] -- <target>`），禁止 shell 拼接；目标/用户名/端口/配置路径严格校验，拒绝 `-` 开头目标、空白/控制字符、相对路径与超长输入
  - 默认配置不存在时不传 `-F`（与 OpenSSH 默认行为一致）；显式配置不存在返回 `ErrConfigNotFound`；最小环境变量（`HOME`/`USER`/`LOGNAME`/固定 `PATH`/`LC_ALL=C`），不传递凭据；5 秒默认超时；标准输出上限 1 MiB、stderr 上限 8 KiB，错误信息经 `security.Redact` 脱敏
  - 解析 `ssh -G` 输出并返回生效的 `target`、`hostname`、`user`、`port`、`proxyJump`、`proxyCommand`（`none` 归一为空字符串）；支持别名、通配默认值、`Include`、`ProxyJump`、`ProxyCommand`、命令行 user/port 覆盖等常见配置
  - JSON-RPC：新增 `ssh.configPath {configPath?}` → `{path, exists}` 与 `ssh.resolve {target, user?, port?, configPath?}` → `{target, hostname, user, port, proxyJump, proxyCommand}`；新增错误码 `-32020`（显式 ssh config 不存在）、`-32021`（`ssh -G` 执行或解析失败），参数非法仍为 `-32602`
  - Go 测试：`internal/ssh` 覆盖输出解析、畸形输出、输入校验、路径检查、本机 OpenSSH 真实 `ssh -G` 常见配置（别名/通配/Include/ProxyJump/ProxyCommand/覆盖）、参数数组顺序、超时取消、输出上限、错误脱敏、配置未被修改；`internal/rpc` 覆盖 SSH RPC 全流程、握手前拒绝、无解析器、错误码映射与脱敏；`go vet`、`go test`、`go test -race`、Linux/Windows 交叉编译全部通过
- C3：Go 内核 SSH 会话启动与终端二进制帧接入：
  - `internal/ssh.StartSession(req, secret, size)`：通过绝对路径 `/usr/bin/ssh` + 参数数组启动 `ssh -tt [-F <config>] [-l <user>] [-p <port>] -- <target>`（C4 起追加 `-o StrictHostKeyChecking=yes` 作为主机密钥二次校验），不经过 shell；强制远端 PTY 并把 stdout/stderr 合并到同一本地 PTY；沿用 `ResolveRequest` 校验（目标/用户/端口/配置路径）与错误脱敏
  - 环境变量清理（白名单）：仅传 `HOME`、固定 `PATH=/usr/bin:/bin:/usr/sbin:/sbin`、`TERM=xterm-256color`、`COLORTERM=truecolor` 与经过校验的 `USER`/`LOGNAME`/`SHELL`/`TMPDIR`/`SSH_AUTH_SOCK`/`LANG`/`LC_ALL`/`LC_CTYPE`；不继承 `DISPLAY`、`LD_PRELOAD`、`DYLD_*`、`SSH_ORIGINAL_COMMAND` 或父进程的 `SSH_ASKPASS*`
  - 凭据注入（Askpass + 继承 FD）：`internal/ssh` 新增 `ReadAskpassSecret` / `AskpassMain`（一次只读一行、上限 4096 字节、清零临时缓冲），新增独立 Helper `Core/cmd/dockmoor-askpass`；`StartSession` 非空密码时创建 `os.Pipe()`，在启动 ssh 前写入密码并只把读端作为 fd 3（`ExtraFiles`）传入，设置 `SSH_ASKPASS=<Contents/Helpers/dockmoor-askpass>` 与 `SSH_ASKPASS_REQUIRE=force`；无密码时不设置 `SSH_ASKPASS`，由 ssh 在 PTY 内正常交互提示。密码不进入 argv、环境变量、文件、数据库、RPC 或日志；非法密码（空行/超长/含回车换行或 NUL）与缺失 askpass Helper 均明确报错
  - `internal/platform` 新增 `AskpassPath()`（由当前可执行文件定位 `Contents/Helpers/dockmoor-askpass` 并校验可执行）；`internal/pty.Options` 新增 `ExtraFiles`；`Scripts/build-mac.sh` 负责编译、打包并签名 `dockmoor-askpass`
  - `internal/session` 新增 `KindSSH`、`NewManagerWithSSH`、`CreateSSH`：SSH 会话与本地 PTY 共用有界输出队列、8 ms / 32 KiB 合并与 `Sink`，stdout/stderr 经已有二进制帧协议输出，输入/Resize/退出码走同一终端流
  - JSON-RPC：`session.create` 支持 `{kind:"ssh", cols?, rows?, target, user?, port?, configPath?}`（不包含 password 字段）；`dockmoord` 启动时定位 askpass Helper 并注入 `NewResolverWithAskpass` 与 `NewManagerWithSSH`，Helper 缺失时仅记录告警、保留交互式 SSH；错误映射：非法目标/用户/端口/配置与尺寸 `-32602`，显式 config 不存在 `-32020`，无解析器/Helper 不可用/内部启动失败 `-32603`
  - 测试与实机验证：`internal/ssh` 覆盖 askpass 单行读取/失败路径、环境白名单、StartSession 参数顺序与最小环境、fd 3 密码传递（密码不出现在 argv/env）、默认 config 缺失、错误分类；`internal/session` 覆盖 SSH 输出/输入/退出码与 askpass 会话；`internal/rpc` 覆盖 `session.create(kind:ssh)`、二进制帧 Data/Input/Resize/Exit、默认 80x24、参数校验与错误码、忽略未定义凭据字段；打包后实机启动 App 验证 `ssh.resolve` + 真实 `/usr/bin/ssh` 会话（连接拒绝输出与退出码 255 经帧返回）及 `dockmoor-askpass` 从 fd 3 读取单行密码（退出码 0；无参数退出 2）
- C4：主机指纹确认流程（`internal/ssh`、`internal/session`、`internal/rpc`）：
  - 主机密钥预检：`Resolver.VerifyHostKey(ctx, req, prompter)` 以绝对路径 ssh + 参数数组启动独立 PTY 预检连接（`-v -tt [-F config] [-l user] [-p port] -o StrictHostKeyChecking=ask -o BatchMode=no -o PreferredAuthentications=none -o PasswordAuthentication=no -o KbdInteractiveAuthentication=no -o PubkeyAuthentication=no -o GSSAPIAuthentication=no -o HostbasedAuthentication=no -o UpdateHostKeys=no -- target`）；强制 `ask` / `BatchMode=no` 覆盖用户配置的 `StrictHostKeyChecking no` / `BatchMode yes`，关闭全部认证方式、不执行远端命令；最小环境固定 `LC_ALL=C`/`LANG=C`，不含 `DISPLAY`/`SSH_ASKPASS`/`SSH_AUTH_SOCK`；输出上限 64 KiB，取消时 kill 并回收预检进程
  - 提示解析与确认：`ParseHostKeyPrompt` 从提示中解析主机、密钥类型与 `SHA256:`/`MD5:` 指纹（兼容 CRLF 与 fingerprint 冒号格式）；未知主机提示交给上层 `HostKeyPrompter`，接受时向 PTY 写 `yes` 并由系统 ssh 写入 known_hosts，拒绝时写 `no` 并返回 `ErrHostKeyRejected`；无法可靠解析提示返回 `ErrHostKeyPromptInvalid`，绝不放行
  - 变更硬拒绝：识别 `REMOTE HOST IDENTIFICATION HAS CHANGED` 等警告并返回 `ErrHostKeyChanged`（错误包含脱敏后的关键警告行与指纹，过滤 debug 输出），不询问 UI、不写 known_hosts、不启动实际会话；实际 `StartSession` 追加 `-o StrictHostKeyChecking=yes` 二次校验，防止预检与实际连接之间发生密钥替换
  - 异步 SSH 会话状态机：`session.create(kind:ssh)` 同步校验尺寸/请求/凭据/askpass 后立即返回 `state:"connecting"`、`pid:0`；后台完成预检/确认/启动后转为 `running` 并绑定 PTY，失败转为 `failed` 且 `error` 记录脱敏原因；`Info` 新增 `state`（`connecting`/`running`/`exited`/`failed`）与 `error`；connecting 阶段 Resize 只更新尺寸、WriteInput 等待或报错；失败/关闭向终端流发送 `error` 帧 + `exit(-1)` 帧，晚 attach 也会补发
  - 确认与轮询 RPC：新增 `session.hostKeyPending {sessionId?}` → `{requests:[{requestId, sessionId, target, host, keyType, fingerprint, prompt, operation?, jobId?}]}`、`session.hostKeyDecision {requestId, accept}` → `{ok}`（`accept` 必填布尔；未知/过期请求返回 `-32030`）、`session.get {sessionId}` → 会话 Info；等待确认默认 2 分钟超时；`session.close`/`CloseAll` 取消预检、回收进程并清除待确认请求；I15/D45 起 `operation` 标识 `ssh`/`vnc`/`sftp`/`forward`，非会话预检任务带 `jobId`
  - 跨入口异步预检（I15/D45）：`ssh.hostKeyCheck {target, user?, port?, configPath?, operation}` 启动后台 `VerifyHostKey` 任务并立即返回 `checking`（结果保留 5 分钟 / 最多 64 个，`CloseAll` 取消清理），`ssh.hostKeyCheckStatus {jobId}` 返回 `checking`/`verified`/`rejected`/`changed`/`failed`；`sftp.open` / `forward.create` 注入非交互确认器，未知主机立即返回 `-32032`（不阻塞串行控制连接），预检通过后命中缓存；VNC 强制 SSH 隧道通过会话级 prompter 在窗格内确认。详见 `Reports/HOST_KEY_PREFLIGHT.md`。
  - 测试与实机验证：fake ssh 覆盖提示解析、预检参数/环境、首次接受/拒绝/变更硬拒绝/已匹配主机/畸形提示/取消/超时/晚 attach；RPC 覆盖 pending/decision/get 参数校验与错误码、三种流程与流错误帧；打包 App 连接本机临时 sshd（客户端配置故意含 `StrictHostKeyChecking no` + `BatchMode yes`）验证：首次接受返回的系统指纹与 `ssh-keygen -lf` 一致、确认后写入 known_hosts、输入输出与退出码 7 经帧返回；二次连接已接受主机不再提示；拒绝不写 known_hosts 且流收到 `Error` + `Exit(-1)`；known_hosts key 变更无提示直接 `failed`、known_hosts 不变且不启动 ssh；`gofmt`、`go vet`、`go test`、`go test -race`、Linux/Windows 交叉编译全部通过

- C5：ControlMaster 会话复用（`internal/ssh`、`internal/session`、`internal/platform`、`cmd/dockmoord`）：
  - `internal/platform` 新增 `ControlMasterDir()` 与 `ControlMasterDirName = "ctl"`：复用 socket 目录位于 `~/Library/Application Support/Dockmoor/ctl`（0700，不暴露目标/用户名；Windows 不支持）
  - 会话启动参数：新增 `SessionOptions` / `StartSessionWithOptions`；启用复用后以 `ssh -o RequestTTY=force [-F config] [-l user] [-p port] -o StrictHostKeyChecking=yes [-M] -S <ControlPath> -o ControlMaster=yes|no -o ControlPersist=no -- target` 启动（不用 `-tt`；路径通过 `-S` 独立参数传递，兼容含空格路径并覆盖用户 config 中的 ControlPath/ControlMaster），无复用选项时保持原 `-tt` 参数
  - `internal/ssh/controlmaster.go` 新增 `ControlManager` / `ControlLease`：socket 路径为 `ctl/m-<SHA-256 前 8 字节>.sock`（不暴露目标/用户，校验 macOS Unix socket 路径长度上限及 OpenSSH 临时追加后缀余量）；同一解析后请求的并发会话共享同一个主连接：首个会话为 master（`ControlMaster=yes + -M`），其余为 slave（`ControlMaster=no`）并跳过主机密钥探测直接复用；主会话退出/失败时清理 socket 并唤醒等待者，等待中的会话在主连接就绪前失败会自动重试争取成为新 master
  - socket 安全与清理：`ctl/` 目录 0700、socket 0600（创建后主动收紧并校验 mode）；`CleanupStaleSockets()` 在管理器创建及启动 master 前清理遗留项：仅处理 `m-<hash>.sock` 及 OpenSSH 临时监听文件 `m-<hash>.sock.<random>` 且实际为 Unix socket 的条目，死 socket 直接删除，仍存活的遗留主进程通过 `ssh -F /dev/null -S <path> -O exit -- dockmoor-mux-placeholder` 结束，绝不删除普通文件
  - daemon 接入与降级：`dockmoord` 启动时创建 `ControlManager` 并注入会话管理器（`NewManagerWithSSHAndControl`）；`defer` 顺序保证先 `CloseAll()` 关闭全部会话再 `control.Close()`；Windows 返回 `ErrControlMasterUnsupported` 时仅告警并降级为普通 SSH 连接
  - 测试与实机验证：`internal/ssh` 新增 ControlManager 单测（路径/目录权限/socket 0600 收紧、master/slave 共用与引用计数、等待者成为 slave / 主连接失败后重试成为 master、死 socket 清理且不删普通文件、遗留活跃 master `-O exit`、Close 拒绝 Acquire、精确启动参数与非法选项）；`internal/session` 新增 fake ssh 复用与清理测试；`internal/platform` 覆盖 `ctl` 路径；实机打包 App 连接本机临时 sshd 验证：首个终端为 master、第二个终端为 slave 且 `SSH_CONNECTION` 四元组完全相同、`ps` 中 1 个 `-M` ssh 与 1 个 `ControlMaster=no` ssh、socket 0600 / 目录 0700、slave 退出不影响主连接、master 退出后 socket 消失并可重新建立 master；重启 App 验证死 socket 与遗留活 master 均被清理且新会话正常；`gofmt`、`go vet`、`go test`、`go test -race`、Linux/Windows 交叉编译全部通过

- C6：Swift UI SSH 连接流程（`App/Sources/DockmoorRPC`、`DockmoorApp`）：
  - RPC 扩展：`RPCClient` 新增 `host.list`、`session.create(kind:ssh)`、`session.get`、`session.hostKeyPending`、`session.hostKeyDecision`；新增 `RPCHost` / `RPCPendingHostKey` 等协议模型，`RPCSessionInfo` 增加 `state`（`connecting`/`running`/`exited`/`failed`）与 `error`；UI 只提交主机名/用户名/端口/配置路径，不拼接 ssh 命令、不传凭据
  - 主机列表（只读）：`HostListController` 在启动握手后加载 `host.list`（按名称升序），`HostSidebarView` 按 38pt 行高展示主机名与 `user@host:port`（支持错误提示与重试）；搜索/分组/标签/增删改在 C7 接入
  - 双击连接与新标签：`TerminalSessionController` 改为多标签管理（每个标签独立 `TerminalSurface` / `TerminalStream` / 会话状态）；双击主机调用 `openSSH` 新建 SSH 标签并设为 `connecting`，初始本地终端保留为独立标签，标签栏带状态圆点、关闭按钮与“新建本地终端”按钮；后台标签保留自己的终端画面与输出缓冲，切换标签不会串流
  - 状态与确认：后台轮询 `session.get` 与 `session.hostKeyPending`，在标签内显示 `connecting` 浮层、首次连接主机指纹确认浮层（密钥类型、主机、SHA256 指纹；“拒绝 / 接受并连接”调用 `session.hostKeyDecision`）、`connected` 后由 Go 内核返回的终端字节流驱动 SwiftTerm；失败时显示错误浮层（含内核脱敏错误文本与“关闭标签”）；底部状态栏同步显示选中标签的状态/会话/退出码/错误
  - 关闭确认：关闭活动会话（`starting`/`connecting`/`connected`）标签前弹出 AppKit `NSAlert` 确认，确认后关闭终端流并 `session.close` 终止内核会话；已退出/失败标签可直接关闭；App 退出时依次关闭全部标签
  - 测试与验证：`swift build`、`swift test`（18 个既有设置/主题测试通过）；打包 App 连接本机临时 sshd 验证：`host.list` 加载 2 台主机、初始本地终端连接正常；通过 `openSSH` 路径新建 SSH 标签并从 `connecting` 收到指纹提示（指纹与 `ssh-keygen -lf` 一致）、接受后 `connected` 且本地终端保持连接、关闭 SSH 标签后回到本地标签；错误端口主机进入 `failed` 并输出连接拒绝错误；已接受主机再次连接不再提示指纹；关闭后 `ctl/` 无残留 socket 且无残留 ssh 进程

- C7：主机管理界面（分组、标签、搜索防抖、排序、新增/编辑/删除；`App/Sources/DockmoorRPC`、`DockmoorApp`，Go 内核无需改动）：
  - RPC 模型与客户端：新增 `RPCGroup` / `RPCGroupListResult` / `RPCTag` / `RPCTagListResult`（宽容解码）；`RPCClient` 与 `CoreService` 封装 `group.list/create/update/delete`、`tag.list/create/update/delete`、`host.get/create/update/delete` 与扩展后的 `host.list(search, groupId, sortBy, sortDir)`；`host.update` 只发送非 nil 字段，空标签数组仍发送 `[]` 以清空关联；所有请求不包含凭据
  - 侧栏主机列表（`HostListController` / `HostSidebarView`）：搜索框输入 150ms 防抖后调用 `host.list`，带清除按钮，过期响应按加载代次丢弃；分组筛选菜单（全部主机 / 未分组 / 各分组含主机数 / 管理分组与标签…）；“全部主机”按分组分块展示（分组标题 24pt、行高 38pt、末尾“未分组”），`ScrollView + LazyVStack` 懒加载，几百台主机滚动流畅；排序支持名称 / 主机名 / 用户名 / 收藏 / 最近使用 / 最近更新与升/降序；行单击选中、双击沿用 C6 流程建立 SSH 连接，尾部省略号菜单与右键菜单提供连接 / 编辑… / 删除…；空态区分无匹配搜索（可清除搜索）、当前分组为空（可查看全部）、空主机库与错误重试
  - 新增 / 编辑主机 Sheet（`HostEditorView.swift`）：名称*、主机名/IP*、端口*（1–65535）、用户名、分组下拉与内联“新建分组”、已有标签 chip 点选/取消、自由标签输入（支持中英文逗号/分号/空白/换行分隔并按不区分大小写去重）、多行备注；本地必填与空白字符校验、保存中禁用按钮、RPC 错误码中文化（主机/分组/标签不存在、分组/标签重名、非法输入）；编辑模式支持删除主机，删除均经 `NSAlert` 确认
  - 分组与标签管理 Sheet（`GroupTagManagerView.swift`）：左右两列展示分组与标签及各自主机数，支持创建、`NSAlert` 输入重命名、`NSAlert` 确认删除；打开时重新加载最新计数；删除分组后主机保留并变为未分组，若当前筛选的正是被删分组则自动回到“全部主机”；删除标签只移除主机上的标签关联
  - 测试与实机验证：`swift build`、`swift test`（18 个既有测试通过）；打包 `build/Dockmoor.app` 实机 UI 自动化验证：空库新增主机与内联新建分组、校验错误提示、编辑预填与标签 chip 切换保存、行右键与编辑 Sheet 内删除、分组/未分组筛选、排序切换、标签/分组管理 Sheet 全套增删改、删除含 301 台主机的分组后主机全部变为未分组且筛选回退全部主机、重启 App 后数据与分组计数正确；303 台主机时（`生产` 302 + `未分组` 1）切换排序后列表刷新正常、滚动到底部懒加载正常，App RSS 约 181 MB、内核 RSS 约 16 MB；搜索输入到列表更新约 0.35 s（含 150ms 防抖与测试轮询开销）

- C8：标签页与左右 / 上下分屏（`App/Sources/DockmoorApp/TerminalSessionController.swift`、`TerminalSplitWorkspace.swift`、`WorkspaceSkeleton.swift`、`App/Sources/DockmoorTerminal/TerminalEmulatorView.swift`，Go 内核无需改动）：
  - 模型重构：原标签内单一会话拆为 `TerminalPane`（独立 `TerminalSurface` / `TerminalStream` / 状态 / 主机指纹确认 / 轮询与生命周期，记录创建时的 `RPCHost?` 供 SSH 分屏复制连接目标）；`TerminalTab` 持有 `panes: [TerminalPane]`、`layout: TerminalSplitNode`（`indirect enum`：`.pane(UUID)` / `.split(id:axis:first:second)`）与 `activePaneID`，`state` / `kind` / 圆点与状态栏自动跟随当前活动窗格
  - 分屏操作：标签栏新增 28×28 “左右分屏”（`rectangle.split.2x1`）、“上下分屏”（`rectangle.split.1x2`）与“关闭当前窗格”（`xmark`，仅多窗格时显示）按钮；分屏复制当前窗格会话目标——本地终端新开本地终端，SSH 会话新开同一主机的独立 SSH 会话（各自走完整主机指纹预检与 ControlMaster 复用），新窗格放在右侧 / 下方并设为焦点；关闭窗格仅移除并终止该窗格会话并自动折叠空父节点，标签只剩一个窗格时等价关闭标签
  - 扁平布局与窗格保留：`TerminalSplitLayoutCalculator` 等分计算每个窗格与 1px 分隔线的绝对矩形；`TerminalTabContentView` 使用 `GeometryReader + ZStack(alignment: .topLeading) + ForEach(tab.panes)` 绝对定位窗格，而不是递归嵌套视图，确保对已有窗格继续拆分或关闭窗格时，其余窗格的 SwiftUI 身份与底层 SwiftTerm NSView 不被重建，终端历史与画面完整保留（递归方案曾在实机复现“拆分已有窗格导致该窗格历史丢失”，因此改为扁平布局）
  - 窗格焦点：多窗格时各窗格 1px 边框区分焦点 / 非焦点（`theme.focusBorder` / `panelBorder` 55%），点击窗格经 `NSEvent` 本地鼠标监听将其设为第一响应者并更新 `activePaneID`；切换标签、拆分或关闭窗格后同步尺寸并聚焦当前窗格；后台 SSH 标签连接完成时不再抢占当前标签焦点
  - 后台标签暂停绘制、保持读取：`TerminalEmulatorView` 新增 `renderingActive` 参数，后台标签继续向 SwiftTerm `feed` 数据保持缓冲与状态更新，但底层 NSView `isHidden = true` 停止绘制（切回前台时置 `needsDisplay = true` 显示最后快照）；SwiftTerm 的 `draw` / `becomeFirstResponder` / `mouseDown` 非 `open` 无法子类重写，因此未采用子类方案
  - 失败隔离与关闭确认：每个窗格独立展示连接中 / 主机指纹确认 / 失败浮层；单窗格退出或失败仅影响自身，其他窗格与标签继续可输入运行；多窗格时失败浮层按钮为“关闭窗格”，单窗格仍为“关闭标签”；关闭仍在运行的单个窗格弹出“关闭分屏窗格？”确认，关闭多窗格标签时提示“标签包含 N 个分屏窗格，其中 M 个仍在运行”
  - 测试与实机验证：`swift build`、`swift test`（18 个既有测试通过）、`./Scripts/build-mac.sh` 打包通过；`gofmt -l .`、`go vet ./...`、`go test -count=1 ./...` 全部通过；打包 App 实机验证：左右分屏、对已有窗格上下分屏后左窗格 `LEFT_NODE` 与右窗格 `RIGHT_NODE` 历史均保留且新窗格为焦点、点击切换焦点与输入分流正确、关闭活动窗格出现确认且关闭后布局折叠回两列并保留其余窗格历史、关闭多窗格标签提示 2 个窗格中 1 个仍在运行、第二标签运行 `TAB2_OK` 后切回第一标签可见后台延时输出 `BG_SNAPSHOT_MARKER` 并可继续输入 `BACK_TAB1`、一个分屏 `exit` 后右侧分屏仍可执行 `echo STILL_ALIVE`、窗口缩至 1080×700 时两窗格仍正常等分并在 `clear` 后继续正常输出

- C9：SSH 端口转发（-L / -R / -D，Go 内核新增 `Core/internal/forward/`，RPC `forward.create` / `forward.list` / `forward.cancel`，Swift 右侧面板接入端口转发管理）：
  - 内核转发管理器 `forward.Manager`：`Spec` 支持 `local`（-L 本地监听 → 经远端访问目标）、`remote`（-R 远端监听 → 转发到本机侧可达目标）、`dynamic`（-D SOCKS4/5 代理）；监听地址仅接受 IPv4 / IPv6 字面量（默认 `127.0.0.1`），端口限 1–65535；目标主机校验拒绝空白、`-` 开头与非法字符；参数始终以数组传给系统 OpenSSH，不经过 shell
  - 优先复用 ControlMaster：`ssh.ControlManager.ActiveSocket` 检查已登记且 `masterReady` 的槽位与存活 Unix socket；活跃时执行 `ssh -F /dev/null -S <socket> -O forward -L/-R/-D <spec> -- <target>`，取消执行 `ssh -O cancel`；`forward.list` 时检查 socket 存活，主连接结束自动标记对应转发为 `failed`（`ControlMaster 已结束，端口转发已停止`）；若取消失败且 socket 仍存活则保留条目供重试
  - 重复转发保护：实测 OpenSSH mux 对完全相同的 `-O forward` 请求会再次返回成功但不会建立第二个监听，且取消其中一次会关闭共享监听；管理器在 `Create` 阶段串行检查并返回 `ErrDuplicate`（RPC `-32041`），避免重复条目与误取消
  - 独立进程回退：没有可用 ControlMaster 或 `ssh -O forward` 失败时启动独立 `ssh -N` 进程，强制 `StrictHostKeyChecking=yes`（不自动接受未知主机密钥、变化的主机密钥直接拒绝）、`ExitOnForwardFailure=yes`、`BatchMode=yes`、`ControlMaster=no` / `ControlPath=none` / `ControlPersist=no`，沿用请求的 `-F config`（如存在）、`-l user`、`-p port` 与最小环境变量白名单（保留 `SSH_AUTH_SOCK`，不传 `SSH_ASKPASS` / `DISPLAY` 等）；I12/D42 起 `forward.create hostId` 在独立进程回退时可经 fd 3 askpass 注入 Keychain 密码（`BatchMode=no` + `NumberOfPasswordPrompts=1`），无 hostId 时保持 `BatchMode=yes`；独立进程为独立进程组，拥有有界 stderr 缓冲并脱敏；退出时标记 `failed` 并记录退出码与错误摘要；取消时先发 `SIGTERM`，超时后 `SIGKILL` 并等待回收，无僵尸进程
  - 生命周期与清理：`forward.Manager.Close` 并发取消全部 mux 转发并终止所有独立进程；`dockmoord` 中 `defer forwards.Close()` 注册在 `sessions.CloseAll` 之后、`control.Close` 之前，保证退出时主连接仍可发送 `-O cancel`，再关闭会话与 ControlMaster；新增 RPC 错误码 `-32040`（转发不存在）与 `-32041`（重复转发）
  - Swift 管理界面：`DockmoorRPC` 新增 `RPCForwardInfo` / `forward.list` / `forward.create` / `forward.cancel`，`PortForwardController` 每 2 秒轮询状态、管理表单草稿与校验、取消/移除转发，并为新增表单从当前活动 SSH 窗格预填连接目标；右侧面板由占位替换为端口转发面板（`PortForwardPanelView.swift`）：头部显示运行中/总数、刷新与新增按钮，转发卡片显示类型徽标（本地 -L / 远程 -R / 动态 -D）、状态圆点、端点摘要、SSH 目标、执行模式（复用 ControlMaster / 独立 ssh 进程 · PID）与失败原因，支持取消/移除；新增 Sheet 支持目标/用户名/SSH 端口/SSH config 路径、分段选择转发类型、监听地址与端口、目标主机与端口，以及从主机库填入；状态栏显示“转发 N 运行 · M 已停止”
  - 测试与验证：`internal/forward` 单测覆盖规格校验与 IPv4/IPv6 参数格式、非法请求不启动 ssh、mux 优先与取消参数、重复拒绝、主连接消失标记失败、取消失败保留/重试、mux 失败回退独立进程参数与进程组取消、独立进程失败状态与错误摘要、双路径失败报错、Close 幂等清理并拒绝新请求；`internal/ssh` 新增 `ActiveSocket` / `SocketAlive` 单测；`internal/rpc` 新增 forward 握手前拒绝、无管理器错误、参数校验、错误码映射（含 `-32041`）、创建/列表/取消全流程测试；`gofmt -l .`、`go vet ./...`、`go test -count=1 ./...`、`go test -race -count=1 ./internal/...`、Linux/Windows 交叉编译通过；`swift build`、`swift test`（18 个既有测试通过）、`./Scripts/build-mac.sh` 打包通过
  - 真实 OpenSSH 集成验证（打包 App 的 `dockmoord` + 本机临时 sshd，临时 `-F` 客户端配置）：RPC 创建 SSH 主会话后，`local` / `dynamic` / `remote` 三种转发均以 `mode=mux` 创建并被实际流量验证（本地转发拿到 sshd banner、SOCKS 经 `curl --socks5-hostname` 拉到本机 HTTP 内容、远端 29090 监听拉到本机 HTTP 内容），取消后对应监听端口立即释放；重复同规格请求返回 `-32041` 且原条目保持唯一；关闭 SSH 会话使 ControlMaster 退出后新建转发自动回退为 `mode=process` 并可正常转发、取消后端口与 ssh 进程清理；端口被占用时独立进程退出并把状态更新为 `failed` 且带错误摘要，可移除；`dockmoord` 收到 SIGTERM 后同时关闭 active mux 转发与独立进程转发监听。UI 面板已随 App 编译打包；本轮实测时 macOS 桌面处于锁屏状态，界面点击自动化未能执行


- D1：SFTP 会话与远端目录浏览（Go 内核新增 `Core/internal/sftp/`，RPC `sftp.open` / `sftp.list` / `sftp.close`，Swift 右侧“文件”页签）：
  - 会话建立：`sftp.Manager.Open` 复用 `ssh.ResolveRequest` 校验；通过系统 OpenSSH 子进程（绝对路径 + 参数数组、无 shell、独立进程组）的 stdin/stdout 管道交给 `github.com/pkg/sftp v1.13.13`；有就绪 ControlMaster 时以 `ssh -F /dev/null -S <socket> ... -s -- <target> sftp` 复用主连接（`mode:"mux"`），否则启动独立 `ssh ... -s -- <target> sftp`（`mode:"process"`），强制 `StrictHostKeyChecking=yes`、`BatchMode=yes` 并禁用 `ControlMaster` / `ControlPath` / `ControlPersist`，沿用 `-F config`（如存在）、`-l user`、`-p port` 与最小环境变量白名单（保留 `SSH_AUTH_SOCK`，不传 askpass / `DISPLAY` 等）；D1 当时仅使用密钥 / ssh-agent 认证、不传递密码（I12/D42 起 `sftp.open hostId` 可经 fd 3 askpass 注入 Keychain 密码，未提供 hostId 时仍仅密钥/agent）；stderr 写入有界缓冲并脱敏；协议握手与 `Getwd` 默认 15 秒超时，超时或取消会终止进程并等待回收
  - 目录读取与安全：`List(ctx, id, path?)` 省略路径时使用远端初始工作目录（Home）；只接受绝对路径（有效 UTF-8、无控制字符、≤4096 字节），经 `path.Clean` 归一化；`ReadDirContext` 超时 15 秒；过滤非法条目名，按目录优先、名称不区分大小写升序排列，最多返回 2000 条并附带 `truncated`；条目字段包括 `name` / `path` / `isDir` / `isSymlink` / `size` / `mode` / `modified`（Unix 秒）；错误信息统一脱敏并截断
  - 状态与清理：ssh 子进程异步退出时将会话标记为 `state:"failed"` 并记录退出码与最后一行 stderr 摘要，后续 `sftp.list` 返回会话断开错误；`CloseSession` 向进程组发送 `SIGTERM`，2 秒未退出则 `SIGKILL` 并等待回收，同时关闭 SFTP client；`Manager.Close` 并发清理全部会话并拒绝新会话；`dockmoord` 中 `defer sftpSessions.Close()` 注册在 `forwards.Close()` 之后，退出顺序为 SFTP → 端口转发 → 终端会话 → ControlMaster
  - JSON-RPC：新增 `sftp.open {target, user?, port?, configPath?}` → `sftp.Info`、`sftp.list {id, path?}` → `{path, parent, entries, truncated?}`、`sftp.close {id}` → `{ok}`；新增错误码 `-32050`（SFTP 会话不存在）与 `-32051`（建立或读取失败）
  - Swift 界面：右侧面板升级为顶部页签容器 `RightPanelView`（端口转发 / 文件）；`SFTPController` 管理连接表单校验、连接/断开、目录导航、刷新与请求代次防串写；`SFTPPanelView` 展示连接模式（复用 ControlMaster / 独立 ssh 进程）、SSH 目标、路径栏（返回上级、路径可选中复制）、目录条目（目录点击进入、文件显示大小、符号链接标记，悬停显示路径/大小/修改时间）与错误提示；连接 Sheet 支持目标/用户名/SSH 端口/SSH config 路径、从主机库填入与从当前活动 SSH 窗格预填连接信息；状态栏显示“SFTP 目标 · N 项”；App 退出时先 `await sftp.shutdown()` 关闭 SFTP 会话
  - 测试与验证：`internal/sftp` 新增 7 个核心单测（另含 1 个 pkg/sftp 服务端 helper 进程）覆盖参数数组与最小环境（不含 `SSH_ASKPASS` / `DISPLAY`）、独立进程与 ControlMaster 复用、目录排序与条目元数据/符号链接、非法路径与缺失目录、2000 条截断、主机密钥校验失败、进程退出标记 failed、握手超时终止、关闭与 `Close` 幂等清理；`internal/rpc` 新增 SFTP 握手前拒绝、无管理器错误、参数校验、错误码映射及 open/list/close 全流程测试（含打开失败保留错误摘要）；`gofmt -l .` 无输出、`go vet ./...`、`go test -count=1 ./...`、`go test -race -count=1 ./internal/...`、Linux/Windows 交叉编译全部通过；`swift build`、`swift test`（18 个既有测试通过）、`./Scripts/build-mac.sh` 打包通过
  - 真实 OpenSSH 集成验证（本机临时 sshd 127.0.0.1:23457 + 临时 `-F` 客户端配置与 known_hosts + 临时内核 socket）：通过 RPC 创建 SSH 会话后 `sftp.open` 自动复用 ControlMaster（`mode:"mux"`），真实列出目录（目录/普通文件/符号链接的排序、大小、权限、修改时间符合预期）、进入子目录；相对路径返回 `-32602`、不存在目录返回 `-32051`、关闭后读取返回 `-32050`；关闭 SSH 会话后新建 SFTP 自动回退独立 ssh 进程（`mode:"process"`）并成功列目录，关闭后进程退出；缺失 config 返回 `-32020`；`shutdown` 后活动 SFTP ssh 进程已退出。UI 页签与连接 Sheet 已随 App 编译打包；本轮实测时 macOS 桌面处于锁屏状态，界面点击自动化未能执行

- D2：SFTP 文件下载/上传（Go 内核 `Core/internal/sftp/transfer.go`，RPC `sftp.download` / `sftp.upload` / `sftp.transfers` / `sftp.transferCancel` / `sftp.transferDismiss`，Swift 传输列表与进度 UI）：
  - 异步传输任务：`StartDownload` / `StartUpload` 先做参数与目标预检，创建任务后立即返回 `TransferInfo`，后台 goroutine 以 32 KiB 分块复制并在锁内更新 `bytesTransferred`；状态为 `running` / `completed` / `failed` / `cancelled`，`sftp.transfers` 支持按会话过滤并轮询进度；同一任务取消幂等，`DismissTransfer` 仅允许移除已结束任务（运行中返回 `-32054`）
  - 原子提交与清理：下载先写本地同目录临时文件 `.dockmoor-download-*.part`（0600），成功后 `overwrite=false` 用硬链接原子提交且不覆盖已有文件、`overwrite=true` 用 `rename` 替换；上传先写远端同目录随机临时文件 `.dockmoor-upload-<16hex>.part`（`O_WRONLY|O_CREATE|O_EXCL`），成功后 `overwrite=false` 先 `Lstat` 再 `Rename`，`overwrite=true` 优先 `PosixRename`、失败回退 `Remove` + `Rename`；取消、失败或会话关闭会自动清理临时文件，已有目标不被破坏
  - 校验与生命周期：本地路径必须为合法 UTF-8、无控制字符的绝对路径且非根目录；下载拒绝本地目录或符号链接，上传仅接受普通文件；远端目标目录或符号链接拒绝覆盖，`overwrite=false` 目标已存在返回 `-32053`；远端父目录必须存在且为目录；`CloseSession` 与 `Manager.Close` 先取消任务并等待最多 600 ms 让传输在连接仍可用时清理远端临时文件，再终止 ssh
  - JSON-RPC：新增 `sftp.download {id, remotePath, localPath, overwrite?}`、`sftp.upload {id, localPath, remotePath, overwrite?}` → `TransferInfo`，`sftp.transfers {id?}` → `{transfers:[...]}`，`sftp.transferCancel {transferId}` / `sftp.transferDismiss {transferId}` → `{ok}`；新增错误码 `-32052`（传输不存在）、`-32053`（目标已存在）、`-32054`（传输仍在进行）
  - Swift 界面：`SFTPController` 接入传输任务列表与轮询（有运行中任务时 300 ms 刷新，全部结束后停止轮询并刷新目录），支持启动下载/上传、取消、移除与 `-32052`~`-32054` 中文错误文案；`SFTPPanelView` 新增头部“上传”按钮（`NSOpenPanel` 选文件，远端同名时 `NSAlert` 确认覆盖）、文件行下载按钮（`NSSavePanel` 默认保存到“下载”目录，允许覆盖）、传输列表（方向图标、文件名、进度条、已传/总字节、状态、失败原因、取消/移除按钮）；状态栏显示“SFTP 目标 · N 项 · 传输中 N”
  - 测试与验证：`internal/sftp/transfer_test.go` 新增下载/上传全流程、失败保留已有本地文件、取消/dismiss/会话与管理器关闭清理测试；`internal/rpc/sftp_test.go` 新增传输 RPC 全流程与错误码测试；`gofmt -l .` 无输出、`go vet ./...`、`go test -count=1 ./...`、`go test -race -count=1 ./internal/...`、Linux/Windows 交叉编译全部通过；`swift build`、`swift test`（18 个既有测试通过）、`./Scripts/build-mac.sh` 打包通过
  - 真实 OpenSSH 集成验证（本机临时 sshd 127.0.0.1:23458 + 临时 HOME / `-F` 客户端配置与 known_hosts + 临时内核 socket，未触碰真实 `hosts.db` 与 `~/.ssh/known_hosts`）：通过 RPC 验证小文件下载（内容一致、本地 0600、无 `.part` 残留）与上传（内容一致、无远端 `.part` 残留）；`overwrite=false` 下载/上传已存在目标返回 `-32053` 且原文件不变，`overwrite=true` 成功替换；取消 256 MiB 稀疏文件上传后状态为 `cancelled`、远端临时文件清理且取消幂等，dismiss 后再 dismiss 返回 `-32052`；运行中上传时 `sftp.close` 取消任务并清理远端临时文件、任务列表清空，随后下载返回 `-32050`；`shutdown` 后守护进程正常退出。UI 按钮与传输列表已随 App 编译打包；本轮实测时 macOS 桌面处于锁屏状态，界面点击自动化未能执行

- D3：SFTP 文件操作（Go 内核 `Core/internal/sftp/operations.go`，RPC `sftp.mkdir` / `sftp.rename` / `sftp.remove`，Swift 行内操作菜单与弹窗）：
  - 路径与安全校验：写操作路径必须是有效 UTF-8、无控制字符、≤4096 字节的绝对路径，且显式拒绝 `.` / `..` 路径段与根目录，不做静默 Clean；重命名禁止覆盖已存在目标、禁止新旧路径相同、禁止把目录移动到自身内部；创建目录要求父目录存在且是目录；删除符号链接只移除链接本身，不跟随目标
  - 递归删除：目录必须为空才允许非递归删除；`recursive=true` 时逐项 `Lstat` 后递归删除，符号链接始终按链接删除，不跟随目标目录；限制深度 64、条目总数 10000，超限中止并报错
  - 错误归类：统一包装为 `ErrOperationFailed`（RPC `-32051`），对 SFTP 状态码与系统错误给出中文摘要（权限不足、文件或目录不存在、目标已存在、连接已断开、服务器拒绝操作等）；路径非法仍为 `-32602`
  - JSON-RPC：新增 `sftp.mkdir {id, path}`、`sftp.rename {id, oldPath, newPath}`、`sftp.remove {id, path, recursive?}` → `{ok}`；会话不存在仍为 `-32050`
  - Swift 界面：`SFTPController` 新增 `isMutating` 串行保护与新建目录/重命名/删除方法，操作成功后重新读取当前目录；`SFTPPanelView` 头部新增“新建文件夹”按钮（`NSAlert` + 文本框，名称即时空校验），目录项行尾新增“更多操作”菜单（重命名/删除）且文件行保留下载按钮；删除目录提示将递归删除全部内容，删除符号链接提示仅移除链接本身
  - 测试与验证：`internal/sftp/operations_test.go` 新增 mkdir/rename/remove 流程、路径穿越与根目录拒绝、目标存在拒绝覆盖、符号链接不跟随、权限不足与递归深度上限测试；`internal/rpc/sftp_test.go` 新增文件操作 RPC 全流程与错误码测试；`gofmt -l .` 无输出、`go vet ./...`、`go test -count=1 ./...`、`go test -race -count=1 ./internal/...`、Linux/Windows 交叉编译全部通过；`swift build`、`swift test`（18 个既有测试通过）、`./Scripts/build-mac.sh` 打包通过
  - 真实 OpenSSH 集成验证（本机临时 sshd 127.0.0.1:23459 + 临时 HOME / `-F` 客户端配置与 known_hosts + 临时内核 socket，未触碰真实 `hosts.db` 与 `~/.ssh/known_hosts`）：验证新建目录、重复创建与父目录缺失报错、文件与目录重命名、禁止移动到自身子目录、拒绝覆盖已有文件、文件/空目录/非空目录删除、递归删除含符号链接的目录且外部目标完好、单独删除符号链接保留目标文件、只读目录 `mkdir`/`remove` 返回权限不足、`/a/../b` 与根目录删除返回 `-32602`、未知会话 `-32050`、关闭后操作 `-32050`；`shutdown` 后守护进程正常退出。界面弹窗与菜单已随 App 编译打包；本轮实测时 macOS 桌面处于锁屏状态，界面点击自动化未能执行

- D4：SFTP 传输队列、并发上限与失败重试（Go 内核 `Core/internal/sftp/transfer.go`，RPC `sftp.transferRetry`，Swift 排队状态与重试按钮）：
  - 队列与并发：新增 `queued` 状态；每条 SFTP 管理器按任务创建顺序（`transferOrder`）FIFO 调度，最多同时运行 2 个传输，其余保持 `queued`；启动接口返回派发后的初始状态（有空闲槽位为 `running`，否则 `queued`）；任务结束（成功、失败、取消）都会释放槽位并继续派发后续任务，即使原任务所属会话已关闭
  - 取消与移除：`CancelTransfer` 可取消 `running` 或 `queued` 任务；排队中任务立即转为 `cancelled` 并写入 `finishedAt`（不创建远端临时文件，`done` 同步关闭），运行中任务仍由复制循环在安全点收尾并清理临时文件；`DismissTransfer` 对 `queued`/`running` 均返回 `-32054`；关闭会话或管理器会同时取消并清理运行中与排队中的任务
  - 重试：新增 `RetryTransfer(ctx, transferID)`，仅允许 `failed` / `cancelled` 任务按原方向、远端/本地路径与 `overwrite` 重新调用 `StartDownload` / `StartUpload` 生成新任务（保留原失败/取消记录）；`running` / `queued` 返回 `-32054`，`completed` 返回 `ErrOperationFailed`（`-32051`），不存在返回 `-32052`；已完成传输的进度在 80 ms 节流窗口外强制落盘最终字节数（约 12.5 Hz 更新）
  - JSON-RPC：新增 `sftp.transferRetry {transferId}` → `TransferInfo`；`sftp.transfers` 的 `state` 新增 `queued`；`sftp.transferCancel` 同样适用于排队任务，错误码沿用 `-32052` / `-32054` / `-32051` / `-32602`
  - Swift 界面：`RPCClient` / `CoreService` 新增 `retrySFTPTransfer`；`SFTPController` 以 `SFTPTransferState.isActive` 将 `queued` 与 `running` 都计为活跃任务，轮询间隔调整为 100 ms，全部活跃任务结束后刷新目录，并新增 `retryTransfer(id:)`；`SFTPPanelView` 传输行新增“排队中”状态、排队任务取消按钮与失败/取消后的重试按钮，状态栏“传输中 N”同时统计排队与运行中任务
  - 测试与验证：`internal/sftp/queue_test.go` 新增 `TestTransferQueueConcurrencyAndQueuedCancel`（两个 64 MiB 稀疏文件占满并发槽位、第三个小文件排队、排队任务不可 dismiss/retry、取消排队立即生效且无远端文件、重试取消任务生成新任务并在释放槽位后完成、无临时文件残留）与 `TestTransferRetryFailedDownload`（只读目录导致下载失败后重试成功覆盖目标、保留原失败记录、已完成/未知任务重试错误）；`internal/rpc/sftp_test.go` 新增 `TestSFTPTransferRetryAndQueueRPC` 并更新轮询 helper 识别 `queued`；`gofmt -l .` 无输出、`go vet ./...`、`go test -count=1 ./...`、`go test -race -count=1 ./internal/...`、Linux/Windows 交叉编译全部通过；`swift build`、`swift test`（18 个既有测试通过）、`./Scripts/build-mac.sh` 打包通过
  - 真实 OpenSSH 集成验证（本机临时 sshd 127.0.0.1:23460 + 临时 HOME / `-F` 客户端配置与临时 known_hosts + 临时内核 socket，未触碰真实 `hosts.db` 与 `~/.ssh/known_hosts`）：2 个 64 MiB 稀疏上传占满槽位时第 3 个小文件返回 `queued`，排队中 dismiss/retry 与运行中 retry 均返回 `-32054`；取消排队任务立即变为 `cancelled` 且不产生远端文件；重试该取消任务创建 `transfer-4` 并保持 `queued`，取消占槽任务后重试任务完成（14 字节、远端内容一致、无 `.dockmoor-upload-*.part` 残留），已完成任务重试返回 `-32051`；只读本地目录导致下载失败（原目标保持 `keep-me`），恢复权限后重试下载成功并替换为远端内容，原失败记录保留；缺失 `transferId` 返回 `-32602`，未知任务返回 `-32052`；`sftp.close` 后重复关闭返回 `-32050`，`shutdown` 后守护进程退出码 0。界面按钮与排队状态已随 App 编译打包；本轮实测时 macOS 桌面处于锁屏状态，界面点击自动化未能执行

- D5：SFTP 目录递归上传/下载（Go 内核 `Core/internal/sftp/recursive.go`，RPC `sftp.downloadDir` / `sftp.uploadDir`，Swift 文件夹上传与目录下载入口）：
  - 内核接口：`StartDirectoryDownload(ctx, sessionID, remotePath, localPath, overwrite)` 与 `StartDirectoryUpload(ctx, sessionID, localPath, remotePath, overwrite)` 先完整预检目录树，再把目录内每个普通文件作为独立传输任务批量入队（复用 D2 原子临时文件与 D4 队列/并发/取消/重试）；任务 `name` 为相对目录树路径（如 `docs/guide.txt`），空目录会创建对应远端/本地目录并返回空任务列表
  - 预检与限制：递归扫描限制深度 64、条目总数 10000；目录内出现符号链接或特殊文件（设备/管道等）时拒绝整个目录传输；远端/本地根目录 `/` 被拒绝；目标为已存在目录时允许合并（`overwrite=true` 覆盖同名文件），`overwrite=false` 时任一目标文件已存在会在创建目录或任务之前返回 `ErrTargetExists`（`-32053`），不产生部分任务；目录与目标路径存在同名文件/符号链接、本地目标父目录或远端目标父目录缺失等返回 `ErrOperationFailed`（`-32051`）
  - 批量注册：`transfer.go` 抽取 `registerTransfers`，在单个锁区间内创建一批任务并统一派发，返回各任务派发后的实际初始状态（最多 2 个 `running`，其余 `queued`）；`registerTransfer` 复用该实现
  - JSON-RPC：新增 `sftp.downloadDir {id, remotePath, localPath, overwrite?}` 与 `sftp.uploadDir {id, localPath, remotePath, overwrite?}` → `{transfers:[TransferInfo...]}`；错误码沿用 `-32050`（会话不存在）、`-32051`（扫描/目录冲突/符号链接等失败）、`-32053`（目标已存在）、`-32602`（参数缺失或路径非法）
  - Swift 界面：`RPCClient` / `CoreService` 新增 `downloadSFTPDirectory` / `uploadSFTPDirectory`；`SFTPController` 新增 `startDownloadDirectory` / `startUploadDirectory`，把返回的任务批量合并进传输列表并启动轮询，目录上传后立即刷新当前远端目录；`SFTPPanelView` 把上传按钮改为菜单（“上传文件…” / “上传文件夹…”），远端目录行“更多操作”菜单新增“下载文件夹…”并选择保存父目录，已存在同名文件夹时确认覆盖合并、存在同名文件时提示更换位置/先处理该文件；远端同名目录确认合并、同名文件或符号链接提示先处理
  - 测试与验证：`internal/sftp/recursive_test.go` 新增 `TestRecursiveDirectoryDownloadFlow` 与 `TestRecursiveDirectoryUploadFlow`（多层目录、空目录、覆盖/冲突、无部分任务、符号链接与特殊类型拒绝、根目录与父目录校验、层级上限、权限 0700/0600、无临时文件残留）；`internal/rpc/sftp_test.go` 新增 `TestSFTPDirectoryTransferRPCFlow`；`gofmt -l .` 无输出，`go vet ./...`、`go test -count=1 ./...`、`go test -race -count=1 ./internal/sftp ./internal/rpc`、Linux/Windows 交叉编译全部通过；`swift build`、`swift test`（18 tests / 2 suites）、`./Scripts/build-mac.sh` 打包通过
  - 真实 OpenSSH 集成验证（本机临时 sshd 127.0.0.1:23461 + 临时 HOME / `-F` 客户端配置与临时 known_hosts + 临时内核 socket，未触碰真实 `hosts.db` 与 `~/.ssh/known_hosts`）：本地 3 文件目录（含子目录与空目录）上传返回 2 个 `running` + 1 个 `queued`，全部完成后远端内容/目录一致且无临时文件；重复上传 `overwrite=false` 返回 `-32053`，`overwrite=true` 覆盖成功；目录下载 3 个任务完成、文件权限 0600、空目录存在，重复下载同样区分 `-32053` 与覆盖；空目录上传/下载返回空任务并创建目录；远端目录符号链接与本地目录符号链接均返回 `-32051` 且包含“符号链接”提示；远端同名文件目标返回 `-32051`，根目录路径返回 `-32602`，未知会话返回 `-32050`；`shutdown` 正常退出码 0，临时目录/进程已清理。界面菜单与弹窗已随 App 编译打包；实测时 macOS 桌面处于锁屏状态，界面点击自动化未能执行

- D6：SFTP 传输历史持久化与内核重启恢复（`Core/internal/storage/sftp_transfers.go`、schema 迁移 v2、`sftp.Manager.AttachTransferStore`、RPC `TransferInfo.restored`、Swift 历史状态展示）：
  - 存储层：`hosts.db` schema 升级到 v2（D8 进一步升至 v3，并新增 `resume`/`interrupted`/`target` 列），新增 `sftp_transfers` 表（`seq/id/session_id/direction/name/remote_path/local_path/state/bytes_transferred/total_bytes/error/created_at/finished_at/overwrite`），只保存路径与进度元数据、不含任何凭据；`Store.SaveSFTPTransfer` 按 id upsert 且保持首次写入的 `seq` 顺序，`ListSFTPTransfers` 按 `seq` 返回，`DeleteSFTPTransfer` 删除记录（记录不存在视为成功），并对空字段、未知方向/状态、负计数做校验；v1 数据库可自动迁移且保留既有主机数据
  - 内核恢复：`sftp.Manager.AttachTransferStore` 在内核启动时读取全部历史记录并标记 `Restored=true`；上次退出时仍处于 `queued` / `running` 的任务恢复为 `failed`，错误信息为“内核已重启，传输已中断，请重新发起”并写入 `finishedAt`；已完成/失败/取消记录保持原状态与字节数；`nextTransferID` 从已恢复记录的最大编号继续递增，避免新任务与历史 ID 冲突
  - 生命周期：注册/派发/完成/失败/排队取消时同步写入或更新持久化记录；`sftp.transferDismiss` 删除记录且重启后不再出现；`CloseSession` 删除该会话的实时任务记录，但跳过并保留历史记录（即使新会话复用了旧的 `sftp-1` 会话 ID）；`Manager.Close`（内核退出）保留实时任务原状态记录，供下次启动转为中断失败；持久化读写失败不会中断内存中的实际传输；`ListTransfers(sessionID)` 始终包含恢复的历史记录，便于新会话界面查看；历史记录 `RetryTransfer` 返回 `-32051`（“历史传输记录无法直接重试，请重新发起传输”；D8 已扩展为可重试中断历史）
  - JSON-RPC：`TransferInfo` 新增可选字段 `restored: true`（omitempty）；`sftp.transfers` 返回恢复的历史记录；`sftp.transferRetry` 对历史记录返回 `-32051`；`sftp.transferDismiss` 持久化删除
  - Swift 界面：`RPCSFTPTransferInfo` 解码新增 `restored`（缺省 false）；`SFTPPanelView` 对恢复记录在状态文本后追加“ · 历史”（如“失败 · 历史”），并隐藏历史记录的重试按钮，仍可移除记录；新会话建立后 `refreshTransfers` 自动展示历史与当前任务
  - 测试与验证：`internal/storage/sftp_transfers_test.go` 新增 CRUD/顺序/更新/重开持久化/校验/v1→v2 迁移测试；`internal/sftp/persistence_test.go` 新增 `TestTransferPersistenceRestoreAfterRestart`（完成、失败、两个运行中、一个排队中任务跨内核关闭恢复；历史重试拒绝；dismiss 持久化；新会话复用 `sftp-1` 时新任务为 `transfer-6`；关闭新会话保留历史）与 `TestTransferPersistenceFailureDoesNotBreakTransfers`（存储读写失败不影响传输）；`gofmt -l .` 无输出，`go vet ./...`、`go test -count=1 ./...`、`go test -race -count=1 ./internal/sftp ./internal/rpc ./internal/storage`、Linux/Windows 交叉编译全部通过；`swift build`、`swift test`（18 tests / 2 suites）、`./Scripts/build-mac.sh` 打包通过
  - 真实 OpenSSH 集成验证（本机临时 sshd 127.0.0.1:23462 + 临时 HOME / `-F` 客户端配置与临时 known_hosts + 临时 socket，连续启动/关闭 3 次 `dockmoord`，未触碰真实 `hosts.db` 与 `~/.ssh/known_hosts`）：首次运行产生 1 个完成、1 个失败、2 个 256 MiB 运行中与 1 个排队中任务后关闭内核，临时库 schema=2、hosts 表 0 行、5 条传输记录状态分别保持 completed/failed/running/running/queued，远端无临时文件；第二次启动恢复 5 条记录全部 `restored=true`，3 个中断任务变为失败并包含“内核已重启”、临时库中对应状态与 `finished_at` 已更新；历史任务重试返回 `-32051`；dismiss 一条后库中剩 4 条；新会话复用 `sftp-1` 能看到 4 条历史，新上传任务 ID 为 `transfer-6`，关闭该会话后库中仍保留 4 条历史且不包含实时任务记录；第三次启动仍恢复 4 条历史，再 dismiss 一条后关闭，最终库中 3 条；每次 `shutdown` 退出码均为 0，临时目录/进程已清理，真实应用数据目录权限仍为 0700/0600

- D7：SFTP 单文件断点续传（`Core/internal/sftp/resume.go`、`transfer.go`、RPC `resume` 选项与 Swift“续传”开关）：
  - 内核选项：新增 `TransferOptions{Overwrite, Resume}` 与 `StartDownloadWithOptions` / `StartUploadWithOptions`；原有 `StartDownload` / `StartUpload` 保持原签名（`Resume=false`）；`transferSpec` / `transfer` 记录 `resume`，`RetryTransfer` 按原任务的 `overwrite` 与 `resume` 重新创建任务（D7 时仍拒绝重试 D6 恢复的历史记录，D8 已扩展为可重试中断历史）
  - 下载续传：`Resume=true` 时使用确定性本地部分文件 `.dockmoor-download-<路径 SHA-256 前 8 字节>.part`（0600）与 sidecar `.part.meta`（JSON 保存 remotePath/remoteSize/remoteModTime，0600）；再次发起同目标下载或重试时校验远端身份与部分文件大小，匹配则从已有偏移继续读取，不匹配/元数据损坏则丢弃部分文件重新下载；完成后通过原有原子提交路径落位并删除 meta，取消或失败保留部分文件与 meta 供续传；`Resume=false` 保持原随机临时文件与取消/失败清理行为
  - 上传续传：`Resume=true` 时使用确定性远端临时文件 `.dockmoor-upload-<远程路径 SHA-256 前 8 字节>.part` 与 sidecar `.part.meta`（JSON 保存 remotePath/localSize/localModTime）；续传时先校验本地文件大小/修改时间与远端部分文件大小，匹配则以只写方式打开已有部分文件并 seek 到偏移继续写入，不匹配则清理两者重头上传；完成时走原有重命名提交路径并删除 meta，取消或失败保留部分文件与 meta；同时在续传结束时校验本地文件大小与修改时间未变化；`Resume=false` 保持原随机临时文件与清理行为
  - 跨内核重启：部分文件与 meta 使用确定性路径并保留在磁盘/远端；内核重启后 D6 历史任务不可直接重试，但对同一目标重新发起 `resume=true` 的单文件传输即可继续上次进度（已在真实 sshd 集成中验证；D8 进一步支持直接重试中断历史并自动续传）
  - JSON-RPC：`sftp.download` 与 `sftp.upload` 参数新增可选 `resume`（`omitempty`，缺省 false）；响应结构、错误码不变
  - Swift 界面：`RPCClient` / `CoreService` 的 `downloadSFTP` / `uploadSFTP` 新增 `resume` 参数（默认 false），`SFTPController` 新增 `resumeEnabled` 并在单文件下载/上传时传入；`SFTPPanelView` 连接后头部新增“续传”胶囊开关（默认关闭，使用主题 token 与无障碍标签），重试沿用原任务的内核 `resume` 设置
  - 范围与限制：断点续传仅作用于单文件上传/下载；目录递归上传/下载（D5）固定 `resume=false`，不生成断点文件；废弃的部分文件不会自动过期清理，可由用户手动删除；同一目标同时发起多个续传任务会争用同一个确定性临时文件路径，当前不做并发互斥；meta 仅包含路径、大小与时间戳，不含凭据
  - 测试与验证：`internal/sftp/resume_test.go` 新增 `TestDownloadResumeAfterCancelAndStalePartial` 与 `TestUploadResumeAfterCancelAndLocalChange`（取消后保留部分文件/meta、重试完成且通过 inode 证明复用原部分文件、内容 SHA-256 一致、完成后清理、远端/本地变化导致旧断点被丢弃、权限 0600）；`internal/rpc/sftp_test.go` 新增 `TestSFTPResumeOptionsRPC`；`gofmt -l .` 无输出，`go vet ./...`、`go test -count=1 ./...`、`go test -race -count=1 ./internal/sftp ./internal/rpc`、Linux/Windows 交叉编译全部通过；`swift build`、`swift test`（18 tests / 2 suites）、`./Scripts/build-mac.sh` 打包通过
  - 真实 OpenSSH 集成验证（本机临时 sshd 127.0.0.1:23463 + 临时 HOME / `-F` 客户端配置与临时 known_hosts + 临时内核 socket，未触碰真实 `hosts.db` 与 `~/.ssh/known_hosts`）：256 MiB 上传开启 `resume=true`，在已传输 32768 字节时取消，远端保留部分文件（327680 字节）与 meta、目标不存在；关闭并重启 `dockmoord` 后新会话看到 `restored=true` 历史，重新对同一目标发起 `resume=true` 上传完成 268435456 字节，远端目标 inode 与取消时的部分文件一致且 SHA-256 与本地一致，无临时文件/meta 残留；256 MiB 下载开启 `resume=true` 并在 32768 字节时取消，本地保留确定性部分文件与 meta，调用 `sftp.transferRetry` 完成全部字节，本地目标 inode 与部分文件一致且哈希与远端一致，无残留；`resume=false` 下载取消后无断点残留；小文件 `resume=true` 上传完成且无残留；两次 `shutdown` 退出码均为 0，临时目录/进程已清理，真实 `hosts.db` 仍为 schema v1 / hosts 0 行 / 0600，`~/.ssh/known_hosts` 未被修改。界面“续传”开关已随 App 编译打包；实测时 macOS 桌面处于锁屏状态，界面点击自动化未能执行

- D8：SFTP 历史传输重试与自动续传（schema v3、`sftp.Manager.RetryTransferInSession` / `OpenWithOptions{AutoRetry}`、RPC `autoRetry` / `sessionId`、Swift 历史重试按钮）：
  - 存储层：`hosts.db` schema 升至 v3，迁移 `sftp_transfer_retry_metadata` 为 `sftp_transfers` 增加 `resume` / `interrupted` / `target` 列（默认 `0` / `0` / `''`）；`SFTPTransferRecord` 新增 `Resume`、`Interrupted`、`Target`（`Target` 校验 ≤1024 字节）；v2 数据库自动迁移并保留既有历史记录，旧记录默认 `resume=false`、`interrupted=false`、`target=""`
  - 内核恢复：`TransferInfo` 新增可选 JSON 字段 `resume` / `interrupted` / `target`；实时任务在创建时记录所属会话 `target` 与 `resume`，持久化写入对应列；`AttachTransferStore` 将上次退出时 `queued`/`running` 的记录恢复为 `failed` + `interrupted=true`（写入“内核已重启，传输已中断，请重新发起”），已完成/失败/取消记录保持原状态与 `interrupted`；`persistJobLocked` 随任务状态一并保存三个字段
  - 手动重试：新增 `RetryTransferInSession(ctx, transferID, sessionID)`，原 `RetryTransfer(ctx, transferID)` 以空 `sessionID` 调用；实时任务保持原行为（指定会话与任务所属会话不一致返回 `ErrOperationFailed`）；历史记录仅当 `restored && state=failed && interrupted` 时可重试，已完成/已取消/普通历史失败继续返回 `ErrOperationFailed`；重试历史必须提供当前会话，会话不存在返回 `ErrNotFound`、未连接返回 `ErrFailed`，会话 `target` 必须与记录非空 `target` 严格一致（防止误重试到别的主机），成功后以当前会话按原方向/路径/`overwrite`/`resume` 创建新实时任务（`restored=false`、`interrupted=false`）
  - 自动重试：新增 `OpenOptions{AutoRetry}` 与 `OpenWithOptions(ctx, ResolveRequest, OpenOptions)`，原 `Open` 默认不自动重试；管理器维护进程内 `autoRetried` 集合，在会话注册解锁后对本进程未尝试过、`restored && interrupted && failed && target == 新会话 target` 的记录（目标非空，单会话最多 16 条）各创建一次重试任务，失败则静默保留原历史供手动重试；同进程再次打开同目标会话不会重复自动重试；旧迁移记录 `target=""` 不参与自动重试
  - JSON-RPC：`sftp.open` 新增可选 `autoRetry`；`sftp.transferRetry` 新增可选 `sessionId`；`TransferInfo` 响应新增可选 `resume`/`interrupted`/`target`；会话/任务不存在与重试拒绝沿用 `-32050` / `-32052` / `-32051`
  - Swift 界面：`RPCSFTPTransferInfo` 解码新增 `interrupted` / `resume` / `target`（缺省安全）；`RPCClient` / `CoreService` 的 `openSFTP` 新增 `autoRetry`（默认 false，true 时编码），`retrySFTPTransfer` 新增可选 `sessionID` 并编码为 `sessionId`；`SFTPController.submitDraft` 连接 SFTP 时传 `autoRetry: true`，`retryTransfer` 传当前 `session?.id`；`SFTPPanelView` 对实时任务保持失败/取消可重试，对历史任务仅在 `interrupted && state=="failed" && target` 非空且等于当前会话 `target` 时显示重试按钮，按钮提示“重试历史中断任务（将在当前会话中继续传输）”
  - 范围与限制：自动重试需要显式开启（RPC 缺省 `autoRetry=false`；Swift 连接 SFTP 时开启）；历史记录每次内核进程最多自动尝试一次，手动重试不设次数限制但必须由匹配目标且已连接的当前会话发起；历史记录被重试后原记录保持 `failed · 历史`，新任务使用新的 `transfer-N` ID；v2 迁移来的旧中断记录因缺少 `target` 不可自动或手动重试，需重新发起传输；自动重试单会话最多处理 16 条中断记录；断点续传范围与 D7 相同（仅单文件）
  - 测试与验证：`internal/storage/storage_test.go` 更新列集合断言，`sftp_transfers_test.go` 增加 `resume`/`interrupted`/`target` CRUD、`Target` 超长校验及 `TestMigrationFromV2PreservesTransfersAndAddsRetryMetadata`；`internal/sftp/persistence_test.go` 更新恢复记录断言（中断标记、目标、续传与旧接口重试拒绝）；新增 `internal/sftp/retry_test.go` 的 `TestInterruptedHistoryAutoRetryResumesUpload`（取消留下断点 → 重启标记中断 → 错目标/非中断历史/未知任务拒绝 → autoRetry 复用原断点 inode 续传完成、哈希一致、无残留 → 重复 Open 不重复自动重试 → 正确会话手动重试成功）与 `TestRetryTransferLiveSessionValidation`；`internal/rpc/sftp_test.go` 新增 `TestSFTPAutoRetryAndHistoryRetrySessionRPC`（seed 历史记录验证 `sftp.open autoRetry`、缺 `sessionId`/未知会话/错目标/非中断拒绝、正确会话手动重试、重复 autoRetry 不重复创建）；`gofmt -l .` 无输出，`go vet ./...`、`go test -count=1 ./...`、`go test -race -count=1 ./internal/sftp ./internal/rpc ./internal/storage`、Linux/Windows 交叉编译全部通过；`swift build`、`swift test`（18 tests / 2 suites）、`./Scripts/build-mac.sh` 打包通过
  - 真实 OpenSSH 集成验证（本机临时 sshd 127.0.0.1:23464 + 临时 HOME / `-F` 客户端配置与临时 known_hosts + 临时内核 socket，未触碰真实 `hosts.db` 与 `~/.ssh/known_hosts`）：512 MiB 稀疏文件 `resume=true` 上传在 32768 字节时取消（保留远端部分文件与 meta，目标不存在），再次发起同参数上传并在运行中 `shutdown` 内核；临时库 schema=3、hosts 0 行，两条记录分别保持 `cancelled` 与 `running`，`overwrite=1/resume=1/target=d8`。重启内核后恢复为 `transfer-1 cancelled` 与 `transfer-2 failed + interrupted`；缺 `sessionId` 重试返回 `-32051`、未知会话返回 `-32050`、打开错误目标 `d8other` 手动重试返回 `-32051`（主机不匹配）、重试非中断的 `transfer-1` 返回 `-32051` 且不创建任务；以 `d8` 打开并 `autoRetry=true` 自动生成 `transfer-3`，从原部分文件续传完成 536870912 字节，远端最终文件 inode 与取消时部分文件一致、SHA-256 与本地一致、无 `.part`/`.meta` 残留，原 `transfer-2` 历史保持 `failed + interrupted`；再次 `autoRetry=true` 打开同目标不重复生成任务；在正确会话手动重试 `transfer-2` 生成 `transfer-4` 并完成、哈希一致；临时库最终 4 条记录（cancelled/failed/completed/completed），两次 `shutdown` 退出码均为 0，临时目录/进程已清理，真实 `hosts.db` 仍为 schema v1 / hosts 0 行 / 0600，`~/.ssh/known_hosts` 未被修改。Swift 重试按钮与自动重试参数已随 App 编译打包；实测时 macOS 桌面处于锁屏状态，界面点击自动化未能执行

- D9（路线图 C10）：macOS Keychain SSH 密码保存与读取（密钥串单向写入、内核按 `hostId` 读取并经 askpass 注入、Swift 主机编辑页保存/清除入口）：
  - 平台与凭据抽象：`internal/platform` 新增 `SecurityPath()`（macOS 只允许系统 `/usr/bin/security` 绝对路径；Linux/Windows 返回不支持）；新增 `Core/internal/credentials` 包，定义只写不读 UI 的 `SecretStore` 接口（`Set` / `Get` / `Has` / `Delete`）、`UnavailableStore`、`HostAccount(hostID)`（`host:<id>`）、账号与密码校验（账号 1–128 字节且首字符不能为 `-`；密码非空、≤4096 字节、不含 CR/LF/NUL，错误不含密码）
  - macOS Keychain 实现：`KeychainStore` 使用 `/usr/bin/security` 参数数组，服务名 `com.wenbo.dockmoor.credentials`；写入 `add-generic-password -a <account> -s <service> -U -w` 且密码仅经 stdin 两次提交，绝不出现在 argv/env；读取 `find-generic-password -w`（stdout 上限 64 KiB、读取后清零缓冲，未找到映射 `ErrNotFound`）；`Has` 只判断条目是否存在并丢弃元数据；删除幂等（不存在视为成功）；10 秒超时、stdout/stderr 限长、错误经 `security.Redact` 脱敏且不回传密码；`dockmoord` 启动时接入 KeychainStore（不可用时记 warning，凭据方法返回错误）
  - JSON-RPC：新增 `credential.status {hostId}` / `credential.set {hostId, password}` / `credential.delete {hostId}`，响应仅为 `{configured}`，没有 `credential.get`；`credential.set` 在 RPC 层与存储层双重校验密码，`hostId` 不存在返回 `-32010`，参数非法 `-32602`，钥匙串不可用/读写失败统一映射 `-32060`（消息固定、不包含密码或原始 `security` 输出）；`session.create(kind:"ssh")` 新增可选 `hostId`，内核据此从 Keychain 读取密码并作为 askpass 密钥注入，RPC 与 UI 仍不传密码；读取凭据失败拒绝启动会话（`-32060`），未保存密码则回落为无 askpass 的交互式认证；负 `hostId` 为 `-32602`；`host.delete` 成功后 best-effort 删除对应 Keychain 凭据，失败仅记录不含密码的 warning
  - Swift 界面：`RPCCredentialStatus` 仅解码 `configured`；`RPCClient` / `CoreService` 新增 `credentialStatus` / `setCredential` / `deleteCredential`，`createSSHSession` 新增可选 `hostID`（仅 >0 时编码 `hostId`）；`TerminalSessionController` 连接 SSH 时只传 `host.id`；`HostEditorView` 新增“SSH 密码”区，使用 `SecureField`（无 `@State`，手动 `Binding(get:set:)`），编辑已有主机时只查询并显示“已保存/尚未保存”（绝不回显密码），支持输入新密码替换或一键标记清除（可撤销），保存主机后再执行单向写入/删除；新主机保存失败后保留已创建的 `hostID`，重试不会重复创建主机
  - 约束与边界：密码只存 macOS 登录钥匙串；不写入 SQLite、JSON 或日志，响应和错误不包含密码；仅支持 `host:<id>` 账号；`credential.delete` 幂等；Windows/Linux 上凭据存储不可用（对应 RPC 返回 `-32060`），非 macOS 交叉编译通过；daemon 若使用临时 `HOME` 无法访问用户真实登录钥匙串，因此真实 Keychain 以包级 gated 测试验证，RPC 端到端测试使用内存 `fakeSecretStore`
  - 测试与验证：`internal/platform`、`internal/credentials` 覆盖校验、不可用实现、假 `security` 脚本生命周期/覆盖/删除幂等/argv 与 env 不含密码/错误脱敏/超时以及真实系统 Keychain gated 测试（`DOCKMOOR_KEYCHAIN_REAL=1 go test -count=1 ./internal/credentials -run TestKeychainStoreRealSystem -v` 通过，测试使用独立临时 service/account 并在结束后清理）；`internal/rpc/credential_test.go` 覆盖单向写入、覆盖、删除幂等、无 `credential.get`、响应/数据目录/日志无密码且无 `.json` 持久化、错误码映射、`host.delete` 清理、`session.create(hostId)` 经 askpass fd 注入且 argv/env 无密码、读取失败拒绝启动、无凭据回落交互认证；`gofmt -l .` 无输出，`go vet ./...`、`go test -count=1 ./...`、`go test -race -count=1 ./internal/sftp ./internal/rpc ./internal/storage ./internal/credentials`、Linux/Windows 交叉编译全部通过；`swift build`、`swift test`（18 tests / 2 suites）、`./Scripts/build-mac.sh` 打包通过

- D10（路线图 C11）：SSH 阶段真实验证（`Scripts/validate-ssh.sh` + `Scripts/ssh_validation.py`）：
  - 验证方式：脚本在临时短路径 `/tmp/dvXXXXXX`（同时作为临时 `HOME`）下生成独立客户端/sshd 主机密钥与客户端配置，启动本机 `/usr/sbin/sshd -D`（仅监听 `127.0.0.1` 随机端口，`MaxSessions 100`、`MaxStartups 100:30:200`）和临时 `HOME` 下的 `dockmoord`，通过真实 Unix socket JSON-RPC + 二进制终端帧驱动，不触碰真实 `hosts.db`、`~/.ssh/known_hosts` 和真实 macOS Keychain；脚本结束校验真实 `hosts.db` 与 `~/.ssh/known_hosts` 的 SHA-256 未变化并清理临时目录与进程
  - 验证覆盖与实测结果（一次完整运行）：
    - 首次连接：未写入 known_hosts 时捕获主机指纹 `SHA256:fCu2…`，经 `session.hostKeyDecision accept=true` 后会话成功进入 `running`，执行 `echo FIRST_CONNECT_OK; exit` 退出码 0，系统 `ssh` 已把 `[127.0.0.1]:<port>` 的 ed25519 主机密钥写入临时 known_hosts
    - known_hosts 变化：把已知主机密钥替换为另一把 ed25519 主机密钥后新建会话，直接转为 `failed`，错误包含 `ssh: remote host key has changed` 与 `REMOTE HOST IDENTIFICATION HAS CHANGED`，期间没有产生任何待确认主机密钥请求，临时 known_hosts 字节内容未被修改
    - 20 个并发 SSH 会话（同一 ControlMaster 主连接复用）：20 个会话全部建立成功，各执行唯一 marker 命令并 `exit`，退出码全部为 0；批量从开始创建到全部 `running` 444ms，单会话 create→running p50 430ms / p95 441ms / max 441ms，输入→marker p50 23.8ms / p95 59.9ms / max 67.2ms；并发就绪时 `dockmoord` RSS 18.2MiB（基线 11.9MiB），20 个本地 `ssh` 子进程 RSS 合计 53.8MiB
    - 高输出背压：远端连续输出 16 MiB（`yes ... | head -c 16777216`）期间客户端 4 秒不读取流，`dockmoord` 在停顿期间 RSS 峰值 19.5MiB（基线 11.9MiB，增长 7.6MiB，低于脚本 128MiB 增长断言与 256MiB 总上限），流未被慢流写超时解除；随后完整读取 17,356,467 字节（16 MiB 数据加命令回显/提示符等 PTY 输出），全过程 `dockmoord` 峰值 RSS 21.3MiB
    - 断开重连：杀死首个会话的 `ssh` 子进程（`SIGKILL`）模拟连接断开，旧会话转为 `exited`，重新连接同一目标成功，create→running 54.5ms、输入→marker 9.5ms；结束时无残留临时 `ssh` 子进程，临时 `hosts.db` 为 schema v3 / hosts 0 行 / `0600`，`dockmoord` 收到 `shutdown` 后退出码 0
  - 说明与边界：验证为本机回环环境（非容器/非跨主机网络），20 个会话通过 ControlMaster 复用同一条主连接（同一 `sshd` 连接上的多个 mux channel）；延迟为单次本机采样，仅作阶段回归基线；尚未执行 UI 人工交互与 I4 安全审计（后续阶段 I）
  - 复现命令：`./Scripts/validate-ssh.sh`（`KEEP=1` 可保留临时目录排查）；脚本通过 `bash -n` 与 `python3 -m py_compile` 检查，本次运行退出码 0，真实 `hosts.db` 与 `~/.ssh/known_hosts` SHA-256 校验未变化

- D11（路线图 E1）：Go 内核串口接入（`go.bug.st/serial` v1.8.0）：
  - 依赖与包结构：`Core/go.mod` 新增直接依赖 `go.bug.st/serial v1.8.0`；新增 `Core/internal/serial`（`serial.go` / `port.go` / `flow_darwin.go` / `flow_linux.go` / `flow_other.go`）封装端口枚举、配置校验与归一化、打开/关闭、读写与流控；`session` 新增 `KindSerial`、`SerialOpener` 接口与 `CreateSerial`，`serial.Manager` 实现 `Open(Config) (pty.PTY, error)`，将串口包装为现有会话层可复用的 PTY 适配流
  - 参数与默认值：`serial.Config{Port, BaudRate, DataBits, Parity, StopBits, FlowControl}`；`Port` 必填（≤256 字节、禁止控制字符、去首尾空白）；`BaudRate` 默认 115200（允许 1–4,000,000，实际速率由系统驱动决定）；`DataBits` 默认 8（5/6/7/8）；`Parity` 默认 `none`（`none`/`odd`/`even`/`mark`/`space`）；`StopBits` 默认 `"1"`（`"1"`/`"1.5"`/`"2"`）；`FlowControl` 默认 `none`（`none`/`rtscts`/`xonxoff`）；未知值/越界返回 `serial.ErrInvalidConfig`
  - 枚举与读写：`go.bug.st/serial.GetPortsList()` 枚举后去空白、去重并排序，无端口返回空切片；`go.bug.st/serial.Open` 按 `serial.Mode` 打开并设置波特率/数据位/校验位/停止位；`portPTY` 适配只读/写/关闭（`Pid()==0`、`Resize` 为空操作并保留会话尺寸记录、`Kill` 等价于关闭端口、`Wait` 正常关闭返回 0、读写 I/O 错误先发生时返回 -1）
  - 流控实现：`go.bug.st/serial` 的 `Mode` 不含流控字段，因此在 Unix 上打开成功后额外用 `golang.org/x/sys/unix` 通过 termios 设置（Darwin `TIOCGETA/TIOCSETA`、Linux `TCGETS/TCSETS`）：`rtscts` 置 `CRTSCTS` 并清 `IXON/IXOFF`，`xonxoff` 置 `IXON|IXOFF` 并清 `CRTSCTS`；无法二次打开设置 termios 时关闭串口并报打开失败；非 Unix（含 Windows）仅支持 `none`，其他值返回 `serial.ErrUnsupportedFlowControl`
  - JSON-RPC：新增 `serial.list` → `{ports:[{name}]}`；`session.create` 支持 `{kind:"serial", serialPort, baudRate?, dataBits?, parity?, stopBits?, flowControl?, cols?, rows?}`（SSH 数值端口仍用 `port`，串口设备用 `serialPort` 避免冲突）→ 会话 `Info`（`kind:"serial"`、`state:"running"`、`pid:0`、默认 80x24）；串口输出/输入复用既有二进制终端流（`Data` 帧为串口读、`Input` 帧写串口、`Resize` 仅更新会话尺寸并成功返回、`session.close` 关闭串口并发出 `Exit(0)`，I/O 错误时退出码 -1）；错误码：参数/配置非法或流控不受支持 `-32602`，串口管理器未注入/打开失败 `-32070`（`CodeSerialFailed`）
  - `cmd/dockmoord` 启动时创建 `serialpkg.NewManager()`，同时注入 `session.Manager.SetSerialOpener` 与 `rpc.Config.Serial`
  - 测试与验证：`internal/serial` 覆盖默认值与全字段校验、parity/stopBits 模式映射、端口列表排序去重与错误、`Open` 归一化与错误包装、PTY 读写/Wait/Close/IO 错误、系统 `GetPortsList` 与不存在端口报错、macOS PTY 上真实 termios `rtscts`/`xonxoff` 标志断言（`TestApplyFlowControlDarwinPTY`）；`internal/session` 覆盖 `CreateSerial` 流读写/Resize/Close/IO 错误/参数错误不登记会话；`internal/rpc` 覆盖 `serial.list`、参数校验、打开失败、默认与显式配置透传、二进制帧读写、Resize、Close/Exit、服务端未注入串口管理器；`gofmt`、`go vet ./...`、`go test -count=1 ./...`、`go test -race -count=1 ./internal/serial ./internal/session ./internal/rpc`、Linux/Windows 交叉编译全部通过；`swift build`、`swift test`（18 tests / 2 suites）与 `./Scripts/build-mac.sh` + `codesign --verify --deep --strict` 通过
  - 限制：当前环境未连接真实 USB/串口硬件，读写与打开路径由假后端/假端口测试覆盖，流控在 macOS 真实 PTY 上验证 termios 标志；`go.bug.st/serial` 在 macOS 不提供 USB 元数据（未启用需要 cgo 的 enumerator）；串口拔插/断线错误提示与自动重开属于 E3，Swift 串口会话 UI 属于 E2

- D12（路线图 E2）：Swift UI 串口会话：
  - RPC / 服务层：`DockmoorRPC` 新增 `RPCSerialPort` / `RPCSerialListResult`，`RPCClient` 新增 `listSerialPorts()`（`serial.list`）与 `createSerialSession(port:baudRate:dataBits:parity:stopBits:flowControl:cols:rows:)`（`session.create kind:"serial"`，参数用 `serialPort` 与串口参数）；`CoreService` 增加对应异步封装。
  - 串口面板：新增 `App/Sources/DockmoorApp/SerialSessionView.swift`（`SerialSessionConfig`、`SerialSessionDraft`、`SerialSessionSheet`）。工具栏新增“串口”入口（内核未连接时禁用），空工作区新增“打开串口会话”按钮；面板展示 `serial.list` 发现的端口下拉与“刷新”，也允许手工输入设备路径（已发现端口为空时不崩溃并提示手动输入）；可设置波特率（1–4,000,000 整数，默认 115200）、数据位（5/6/7/8，默认 8）、校验位（none/odd/even/mark/space，默认 none）、停止位（1/1.5/2，默认 1）、流控（none/rtscts/xonxoff，默认 none）；输入校验（空路径/控制字符/非法波特率）在本地提示，枚举失败仅显示告警且不阻断手工打开。
  - 会话与终端复用：`TerminalSessionKind` 新增 `.serial(SerialSessionConfig)`；`TerminalPane.startSerial` 调用内核打开串口后复用 `TerminalStream`（首帧 attach，串口输出/键盘输入分别走 `Data`/`Input` 二进制帧，尺寸同步走 `Resize`），沿用 `TerminalSurface` / SwiftTerm 渲染与 `TerminalPaneContainerView` 浮层；打开中显示“正在打开串口 …”与参数摘要，失败显示“串口打开失败”浮层，关闭标签/窗格时通过 `session.close` 关闭串口；退出提示与状态栏区分串口会话；串口会话禁用左右/上下分屏（避免同一设备被重复打开），关闭确认文案为“串口会话”。
  - 状态管理：不使用 `@State`/`@Binding` 宏；`SerialSessionDraft` 与面板展示标记由 `@Observable` 的 `TerminalSessionController` 持有，Sheet 通过环境注入 `CoreService`、`TerminalSessionController` 与当前主题 token；所有颜色与尺寸来自 `DockmoorUI` token。
  - 验证：`cd App && swift build`、`cd App && swift test`（18 tests / 2 suites）、`./Scripts/build-mac.sh` 与 `codesign --verify --deep --strict build/Dockmoor.app` 全部通过；当前 `build/Dockmoor.app` 为 D12 产物。
  - 限制：当前环境无真实 USB/串口硬件，未做真实设备上的 UI 端到端交互；无设备时端口列表为空并可手工输入路径，打开不存在设备由内核返回 `-32070` 并走失败浮层；串口拔插/断开/重开/错误提示细化与内存报告属于 E3。

- D13（路线图 E3）：串口拔插/断开/重开/错误提示、无设备稳定性与内存报告：
  - 内核断开原因：`serial.portPTY` 记录首个读写 I/O 错误并通过 `FailureReason()` 暴露（如 `serial port /dev/ttys000 disconnected: ...`），正常主动关闭不产生失败原因；`session.waitLoop` 通过可选接口读取原因，将串口会话标记为 `failed` 并写入 `Error`，输出泵按 `Error` → `Exit(-1)` 顺序发送二进制帧；`session.get` 可查询 `state:"failed"` 与脱敏原因，`session.close` 可幂等清理已断开会话。
  - UI 断开与重开：`TerminalPane` 记录是否曾成功打开（区分“串口打开失败”与“串口已断开”），收到断开 Error 帧后写入终端缓冲并展示失败浮层，同时提供“重新打开”按钮；`reopenSerial` 关闭旧流并清理旧会话后按原串口参数重新 `session.create` 并复用同一 SwiftTerm 终端历史，重开成功后在终端追加提示；断开/退出后自动 `session.close` 清理内核会话记录，避免重开时残留；串口打开失败映射为中文提示（设备不存在/被占用/已拔出、参数或流控不支持，并附内核原始信息）。
  - 无设备/拔插：`serial.list` 空列表时面板不崩溃，保留手工输入设备路径与“刷新”重新枚举；打开不存在的设备返回 `-32070` 并显示失败浮层，可重试。
  - 串口阶段真实验证与内存报告：新增 `Scripts/validate-serial.sh` + `Scripts/serial_validation.py`，在临时 HOME 下启动当前源码构建的 `dockmoord`，用伪终端（pty）模拟串口设备，通过真实 Unix socket JSON-RPC 与二进制终端流验证：不存在设备返回 `-32070` 且内核存活；Input/Data 二进制帧双向收发；正常关闭 `Exit(0)`；关闭 pty 模拟拔出先收到 Error 帧再收到 `Exit(-1)` 且会话 `failed`；清理后用新设备重开成功；20 个并发串口会话、2 MiB 连续输出及关闭后 RSS 采样。本次实测（macOS arm64，`ps` RSS）：基线 11.9 MiB → 20 个并发串口会话 14.9 MiB → 2 MiB 连续输出峰值 19.0 MiB → 关闭全部会话后 19.0 MiB（Go 运行时保留堆，相对基线 +7.2 MiB，无持续增长）；真实 `hosts.db`/`~/.ssh/known_hosts` 未修改。
  - 测试与构建：Go 侧新增/更新 `internal/serial`（portPTY 读写 I/O 错误原因）、`internal/session`（读/写错误发送 Error+Exit(-1)、failed 状态、清理）、`internal/rpc`（断开帧顺序、failed 查询、关闭后重开）测试；`gofmt -l .` 无输出、`go vet ./...`、`go test -count=1 ./...`、`go test -race -count=1 ./internal/serial ./internal/session ./internal/rpc`、Linux/Windows 交叉编译全部通过；`cd App && swift build`（通过，仅 CLT 搜索路径链接器警告）、`swift test`（18 tests / 2 suites）、`./Scripts/build-mac.sh` 与 `codesign --verify --deep --strict build/Dockmoor.app` 全部通过。
  - 限制：当前环境无真实 USB/串口硬件，拔插/断开由 pty 模拟验证；真实硬件驱动对某些拔出事件的上报时机可能不同；UI 浮层“重新打开”交互未做自动化 UI 测试，但对应 RPC 清理与重开路径已由脚本实测；串口输出的 2 MiB 连续测试为读取端持续消费场景，极端不读取背压仍由会话层有界队列约束。

- D14（路线图 F1）：RDP helper 最小可执行程序、FreeRDP 初始化、core 握手、共享内存帧环骨架与打包：
  - `Helpers/RDPHelper/`（C11 + CMake）：新增 `main.c`、`frame_ring.c/.h`、`CMakeLists.txt` 与 `DockmoorRDPHelper.entitlements`，编译为独立可执行文件 `DockmoorRDPHelper`。通过 `pkg-config freerdp3` 链接固定版本 **FreeRDP 3.35.0**；`Scripts/build-mac.sh` 强制校验 `pkg-config --modversion freerdp3 == 3.35.0`，版本不匹配即失败。当前 Homebrew 安装：`freerdp 3.35.0`。
  - FreeRDP 初始化：`freerdp_new()` + `freerdp_context_new()` 并校验 `instance->context->settings` 非空；`hello` 中上报运行时 `freerdp_get_version_string()`（实测 `3.35.0`）、helper 版本 `0.1.0`、协议版本 `1` 与 PID。本步不建立任何网络连接、不读取凭据。
  - 控制协议（stdin/stdout 逐行 JSON，stderr 仅错误日志）：启动后 helper 输出 `{"type":"hello",...}`（含 ring 描述）→ core 发送 `{"cmd":"init","id":1,"protocol":1}` → helper 回复 `{"type":"ready","id":1,"ok":true,"protocol":1}`；随后支持 `ping`→`pong`、`shutdown`→`bye`；错误回复统一为 `{"type":"error","code":...,"error":...}`；单行上限 4 KiB，stdout 仅协议消息。helper 通过绝对路径启动，环境仅保留 `LC_ALL=C`、`HOME`、`TMPDIR`（不继承 `PATH` / 代理 / 凭据变量），不通过 argv/env 传递密码。
  - 共享内存帧环（版本 1，小端，`frame_ring.h` 与 Go `Core/internal/rdp/ring.go` 布局一致）：helper 在 `--ring-dir` 下用 `mkstemp` 创建 0600 文件（默认名 `dockmoor-rdp-ring-XXXXXX`），`ftruncate` + `mmap(MAP_SHARED)`；头部 256 字节（含魔数 `DKMR`、尺寸、stride、格式、槽位数、数据偏移、总大小），槽位元数据从偏移 64 开始每条 48 字节（状态 free/writing/ready、序号、脏矩形、时间戳），像素数据从偏移 4096 开始。默认 1920×1080、BGRA8888（24 位色按 4 字节存储）、3 槽位：stride 7680、单槽 8,294,400 字节、总大小 24,887,296 字节（约 23.7 MiB，稀疏映射，仅触碰头部/元数据页）。上限：宽 ≤ 7680、高 ≤ 4320、槽位 1–4、总大小 ≤ 512 MiB。
  - Go 侧 `internal/rdp`：`StartHelper` 校验 helper 路径必须是绝对可执行文件，启动后校验 `hello` 的协议/版本/PID/ring 参数与文件名前缀；`OpenFrameRing` 校验帧环文件属于当前用户、权限严格 0600、普通文件（拒绝符号链接）、大小与头部字段完全匹配，再 `mmap(MAP_SHARED)` 映射并校验槽位初始为 free；映射成功后立即 `unlink` 路径文件，避免异常退出残留命名文件。暴露 `Hello()`、`PID()`、`Ring()`、`SlotMeta` / `SetSlotMeta`、`SlotData`、`Ping()`、`Close()`；所有读取均有超时与行长度上限，stderr 捕获上限 8 KiB，关闭/失败会回收子进程、解除映射并清理路径。非 Darwin/Linux 平台提供占位实现以保持交叉编译。
  - `internal/platform` 新增 `RDPHelperPath()` 与 `RDPHelperName = "DockmoorRDPHelper"`，由当前可执行文件定位 `../Helpers/DockmoorRDPHelper` 并校验可执行；F1 尚未把 helper 接入 daemon 会话生命周期（不打开 RDP 时不启动 helper、不占内存，接入在后续 F2/F4）。
  - 构建与签名：`Scripts/build-mac.sh` 新增 CMake 编译到 `build/rdphelper`，复制到 `Contents/Helpers/DockmoorRDPHelper`，校验 arm64；对所有 Helpers 统一 ad-hoc 签名（Hardened Runtime），其中仅 `DockmoorRDPHelper` 使用 `disable-library-validation` entitlement（因链接 Homebrew FreeRDP 动态库，Team ID 与 ad-hoc 主程序不同；主 App 与 `dockmoord` 不包含该 entitlement、也不链接 FreeRDP）。签名后实际运行 `DockmoorRDPHelper --version` 与 `--self-test` 验证动态库加载、FreeRDP 初始化、320×200 帧环创建/读写/清理。
  - 验证脚本：新增 `Scripts/validate-rdp-helper.sh`，使用打包后的 `build/Dockmoor.app/Contents/Helpers/DockmoorRDPHelper` 运行 Go 真实握手测试。本次实测：`--version` 输出 `DockmoorRDPHelper 0.1.0 (protocol 1, FreeRDP 3.35.0)`；`--self-test` 输出 `self-test ok`；Go `TestHelperHandshakeWithBuiltHelper` 完成 hello→init→ready、帧环槽位元数据/像素区读写、两次 ping、shutdown 后进程退出且 `ringDir` 无残留、PID 已不存在；错误协议/不存在的 ring 目录返回清晰 error 并清理；验证结束后无残留 helper 进程。
  - 测试与构建：Go 新增 `internal/rdp` 单元/集成测试（布局计算与越界、header 篡改/权限/截断/符号链接拒绝、真实 helper 握手与清理、错误启动路径）并更新 `internal/platform` 路径测试；`gofmt -l .` 无输出、`go vet ./...`、`go test -count=1 ./...`、`go test -race -count=1 ./internal/rdp ./internal/platform`、Linux/Windows 交叉编译全部通过；`./Scripts/build-mac.sh`、`codesign --verify --deep --strict build/Dockmoor.app`、`./Scripts/validate-rdp-helper.sh` 全部通过。
  - 限制：F1 仅骨架，不含 RDP 连接/NLA+TLS/证书指纹/画面回调/输入转发/会话生命周期与 UI（F2–F5）；helper 动态链接 Homebrew 固定版本 FreeRDP 3.35.0 及其依赖（未复制进 `.app`，当前依赖本机 `/opt/homebrew/opt/freerdp` 等固定版本库；Homebrew 库按较新 macOS 构建，链接有 deployment target 警告）；仅 helper 带 `disable-library-validation` entitlement；daemon 尚未集成 helper，故无 RDP 会话时不会启动 helper 或占用内存。

- D15（路线图 F2）：RDP 连接、证书指纹确认与禁止旧式 RDP Security：
  - helper 升级为 `0.2.0`（协议仍为 1），`Helpers/RDPHelper/main.c` 新增连接命令与后台连接线程（pthread）：`connect` 接受 `host`/`port`/`username`/`domain`，回复 `accepted` 后在连接线程中调用 `freerdp_connect`；异步事件为 `certificate`、`connected`、`connect_failed`，`cert_decision` 用于回传用户确认结果（无回复，避免与控制流交错）；线程与 stdout 输出均加锁。helper 每次启动只允许一次连接尝试，失败/取消后由上层 `shutdown` 清理。
  - 安全设置固定：`NlaSecurity=TRUE`、`TlsSecurity=TRUE`（NLA 优先，仅 TLS 服务器也可连接，但绝不接受旧式 RDP Security）、`RdpSecurity=FALSE`、`UseRdpSecurityLayer=FALSE`、`NegotiateSecurityLayer=TRUE`；`IgnoreCertificate` / `AutoAcceptCertificate` / `AutoDenyCertificate` 均为 FALSE；`DeviceRedirection`、驱动器/打印机/串口/并口/剪贴板重定向、音频播放/采集与自动重连全部关闭；桌面默认 1920×1080、`ColorDepth=32`（24 位色按 4 字节存储）、`TcpConnectTimeout=10000ms`。连接成功后再校验 `SelectedProtocol` 仅允许 SSL(1)、HYBRID(2)、HYBRID_EX(8)，若为 RDP(0) 或 RDSTLS(4) 等则立即断开并报 `insecure_security_rejected` / `unsupported_security`。
  - 证书回调：同时设置 `VerifyCertificateEx` 与 `VerifyChangedCertificateEx`，把 `host/port/commonName/subject/issuer/fingerprint/flags/changed/hostMismatch/legacy/oldSubject/oldIssuer/oldFingerprint` 通过 `certificate` 事件交给上层；必须收到 `cert_decision` 才继续。接受时返回 `2`（仅本次会话，不写入 FreeRDP known_hosts），拒绝或取消返回 `0`；证书拒绝场景最终映射为 `connect_failed.code="certificate_rejected"`。启动时由 Go 内核创建 0700 临时目录并通过白名单环境 `XDG_CONFIG_HOME` 传入，helper 将其设为 `FreeRDP_HomePath`/`ConfigPath`，连接结束后空目录被清理，避免读写用户 FreeRDP 配置。
  - 密码通道：Go `HelperOptions.Password`（上限 1024 字节、禁止 NUL）通过 `os.Pipe()` 继承 fd 3 以“2 字节大端长度 + 原始字节”传给 helper，不进入 argv、环境变量、文件、日志或控制 JSON；helper 在配置 FreeRDP 后立即清零本地密码缓冲。`StartHelper` 仍使用绝对路径、白名单环境，并新增隔离配置目录清理；helper 关闭/失败会回收子进程、解除帧环映射、删除帧环路径与配置目录。
  - Go `internal/rdp` 新增 `connect.go`：`ConnectConfig`（Host/Port/Username/Domain，默认端口 3389，严格字符/长度/端口校验）、`CertificateInfo`、`CertificateVerifier`（必须提供，返回 true 仅本次会话接受、false 拒绝；可阻塞等待 UI）、`ConnectResult`、`ConnectError`（code/message/lastError/lastErrorName/lastErrorString/lastErrorCategory）；`HelperProcess.Connect(ctx, cfg, verifier)` 先 `ping` 再发 `connect`，事件循环处理证书确认、`connected`、`connect_failed` 与 context 超时/取消（默认 30 秒，调用方可传更长 deadline），失败或用户拒绝后 helper 状态明确；`IsCertificateRejected` 与 `IsInsecureSecurityRejected` 供上层映射。错误映射：认证类（Logon failed 等）→ `authentication_failed`，TLS 失败 → `tls_failed`，安全协商失败/仅旧式 RDP → `security_negotiation_failed` 且提示 NLA/TLS 必需，不可达/传输失败 → `connection_failed` 等。
  - Swift UI 证书确认：新增 `DockmoorRPC/RDPCertificate.swift`（`RDPCertificatePrompt` Codable 模型、指纹规范化大写冒号显示、风险文案、持久化/安全说明）与 `DockmoorApp/RDPCertificatePromptView.swift`（使用 Dockmoor Aurora token 的确认浮层：展示目标、通用名、SHA-256 指纹、颁发者/主题，证书变化时展示旧指纹与风险提示，明确“拒绝”与“接受并连接/接受新证书并连接”，不自动接受）。`DockmoorUITests` 新增 `RDPCertificatePromptTests`，测试数 21 / 3 suites；该视图已编译进 App，尚未接入 RPC/会话流程（F3/F4 接入）。
  - 真实验证：新增 `Scripts/validate-rdp-connect.sh`，用本机 `freerdp-shadow-cli` 的 macOS 后端（无需 X11/Xvfb）与 `winpr-hash` 生成临时 SAM，针对临时服务与 `build/Dockmoor.app/Contents/Helpers/DockmoorRDPHelper` 运行 `TestConnectLocalServer`。实测全部通过：NLA+TLS 连接成功（protocol=2、security=`nla+tls`、1920×1080/32、证书回调 1 次且指纹含冒号）；TLS-only 服务器连接成功（protocol=1、`tls`）；用户拒绝证书 → `certificate_rejected`；错误密码 → `authentication_failed`（Logon failed）；仅旧式 RDP Security 服务器 → `security_negotiation_failed` 且明确提示 legacy RDP 被禁用、未回退；不可达端口 → 清晰连接失败；证书确认期间取消 → context deadline exceeded 并清理；每个场景后 helper PID 退出、ringDir 无残留、无残留 shadow/helper 进程。`./Scripts/validate-rdp-helper.sh` 与 `codesign --verify --deep --strict build/Dockmoor.app` 同样通过。
  - 测试与构建：`gofmt -l .` 无输出、`go vet ./...`、`go test -count=1 ./...`、`go test -race -count=1 ./internal/rdp ./internal/platform`、Linux/Windows 交叉编译全部通过；`cd App && swift build`、`swift test`（21 tests / 3 suites）、`./Scripts/build-mac.sh` 全部通过；真实 `~/Library/Application Support/Dockmoor` 数据未修改。
  - 限制：F2 只完成连接、认证、安全协商与证书确认；helper 在 `connected` 后仅保持连接等待 shutdown，尚未运行 FreeRDP 事件循环/离屏 framebuffer/输入（F3），因此服务器持续推送画面时可能在 F2 阶段超时或断开；daemon 尚未集成 RDP 会话生命周期（F4），证书确认 UI 组件已编译并通过模型测试但尚未接入实际 RPC 会话流程；NLA 优先但未强制拒绝仅 TLS 的服务器（已拒绝一切旧式 RDP Security），若后续需要“仅 NLA”可在设置中收紧；未验证 `VerifyChangedCertificateEx` 的真实证书变化场景（FreeRDP 本机不持久化指纹，故按每次连接重新确认设计）；helper 仍动态链接 Homebrew FreeRDP 3.35.0 及依赖，构建带有 deployment target 警告。

- D16（路线图 F3）：RDP 离屏 framebuffer、脏矩形、共享内存三缓冲与 `DockmoorFrames` 画面/输入模块：
  - helper 升级为 `0.3.0`（协议仍为 1，`Helpers/RDPHelper/main.c`）：在 `freerdp_connect` 成功且协议校验通过后调用 `gdi_init(g_freerdp, PIXEL_FORMAT_BGRA32)` 创建离屏 framebuffer（过早初始化会触发 FreeRDP brush cache 断言，因此连接失败路径不分配 GDI），校验 `primary_buffer`、宽高、stride 与帧环槽位匹配；链式挂接 `rdpUpdate` 的 `EndPaint` / `BitmapUpdate` / `SurfaceBits` / `SurfaceFrameBits` / `SetBounds` 回调，`note_dirty_rect` 对负坐标与越界做裁剪并合并 union 脏区；`EndPaint` 后发布帧，无记录脏区时回退 GDI `invalid` 区域或整帧。连接成功后立即发布首帧整帧。
  - 帧环发布：`acquire_ring_slot` 用 `__atomic_compare_exchange_n` 将槽位从 free 抢为 writing，把 `gdi->primary_buffer` 全量复制到槽位（三缓冲保证任意槽位都是完整快照），写入 `sequence` / 脏矩形 / `timestamp_ns` 后 release 置为 ready；无空闲槽位时计数丢帧并累计脏区下次重试。FreeRDP 事件循环运行在连接线程：`freerdp_get_event_handles` + `WaitForMultipleObjects(..., 10ms)` + `freerdp_check_event_handles`，每轮检查取消请求；断开时在线程内 `freerdp_disconnect` 并清除 active；`stop_connect_worker` 仅在尚未 active 时 `freerdp_abort_connect_context`，join 后在锁内断开；`cleanup_all` 释放 context 前调用 `gdi_free`。桌面尺寸改用帧环宽高（默认 1920×1080），显式关闭 DesktopResize/DynamicResolutionUpdate/GFX/RemoteFX，开启 `BitmapCacheEnabled` 供 GDI 使用。
  - helper 输入协议（均要求已初始化且连接 active，与事件循环共享互斥锁并在发送前检查 `freerdp_shall_disconnect_context`，成功回复 `input_ok`）：`input_key {scancode 1..255, down, extended?}` 映射 `KBD_FLAGS_RELEASE` / `KBD_FLAGS_EXTENDED`；`input_unicode {codepoint 1..65535 且非代理区, down}`；`input_mouse {action, x, y, wheelDelta?}`，`action` 支持 `move` / `left_down` / `left_up` / `right_down` / `right_up` / `middle_down` / `middle_up` / `wheel`，校验坐标在帧环宽高内，滚轮 ±1..±4 映射为 ±120 rotation；失败返回 `input_failed` 或 `invalid_input_*`。
  - Go `internal/rdp`：`ring.go` 的 `HelperVersion` 更新为 `0.3.0`；`ring_unix.go` 槽位状态改用 `sync/atomic + unsafe` acquire/release 读写并新增 `SlotState` / `SetSlotState` / `CompareSwapSlotState`（`ring_other.go` 提供未打开平台桩）。新增 `frames.go`：`FrameUpdate`、`FrameRing.ReadPendingFrame(lastSequence)` 扫描全部 ready 槽位、丢弃/释放过期槽、按 sequence 排序，首帧、序号不连续、ready 槽间有缺口或脏矩形非法时回退整帧，否则合并所有 ready 脏矩形 union 并从最新槽位按行复制紧凑 BGRA 脏像素，完成后 CAS 释放全部 ready 槽；`HelperProcess.WaitFrame(ctx, lastSequence)` 以 2ms 轮询帧环并返回 `FrameUpdate` 或上下文错误。新增 `input.go`：`KeyEvent` / `UnicodeKeyEvent` / `MouseAction` / `MouseEvent` 校验与 `SendKey` / `SendUnicodeKey` / `SendMouse`（经控制通道等待 `input_ok`）。
  - Go 测试与真实验证：新增 `frames_test.go`（输入校验；内存帧环测试首帧整帧、连续两帧脏矩形合并与最新槽位像素、CAS 释放、序号缺口回退整帧、过期槽丢弃；真实 `TestFramesAndInputLocalServer` 连接本地 NLA shadow，断言首帧 1920×1080/FullFrame/8,294,400 字节/时间戳，发送键盘按下抬起、Unicode、鼠标移动/左右按下抬起/滚轮并等待后续帧校验脏矩形边界，最后 Ping/Close/进程退出/无残留）；`connect_test.go` 的 `TestConnectLocalServer` 帧环改为 1920×1080。新增 `Scripts/validate-rdp-frames.sh`：临时 SAM + 本地 `freerdp-shadow-cli /bind-address:127.0.0.1 /port:13392 /sec:nla -may-interact`（`-may-interact` 仅观察输入，避免注入真实桌面），相对 helper 路径自动转绝对路径，结束时清理 shadow、临时目录与残留 helper。打包 helper 实测：首帧 `seq=1 bytes=8294400 nonZeroBytes=8294400`，后续帧 `seq=2 rect=(0,0 1710x1080) full=false`，`TestFramesAndInputLocalServer` 通过。
  - Swift `DockmoorFrames` 模块（`App/Package.swift` 新增 target 与测试 target，`DockmoorApp` 依赖已加入但尚未 import 使用）：`FrameTypes.swift` 定义 `RemoteFrameUpdate` / `RemoteMouseAction` / `RemoteInputEvent` 与 `FrameGeometry`（aspect-fit 居中矩形、视图坐标到远程左上原点并处理 y 翻转与黑边夹紧）；`FrameKeyMapper.swift` 用 Carbon `kVK_*` 映射 PC/AT Set 1 扫描码（常用 ANSI 键、数字/标点、Tab/Space/Return/Delete/Escape、左右修饰键、方向/Home/End/PageUp/PageDown/ForwardDelete、F1–F12 与小键盘，扩展键标记 extended）；`FrameSurface.swift`（`@MainActor`）维护 BGRA8888 离屏缓冲，严格校验尺寸/stride/脏矩形/像素长度/溢出并拒绝重复或倒退序号，按行 `memcpy` 增量应用脏矩形，使用 `CGImageAlphaInfo.noneSkipFirst | byteOrder32Little` 生成并缓存 CGImage（忽略 RDP alpha），按 aspect-fit 绘制并用主题 token 填充黑边；`FrameCanvasView.swift` 提供 AppKit `FrameCanvasView`（第一响应者、`NSTrackingArea` 鼠标移动、左/右/中键与拖拽、滚轮、`keyDown/keyUp` 经键码映射转发、未映射可打印字符退化为 Unicode 成对发送、`flagsChanged` 修饰键状态表）与 SwiftUI `DockmoorFrameView: NSViewRepresentable`。新增 `DockmoorFramesTests/FrameSurfaceTests.swift`（6 tests / 1 suite：aspect-fit、坐标映射与 y 翻转、按键映射、脏矩形应用与非法更新拒绝、CGImage 缩放与 alpha=0 绘制、视图键盘/Unicode/修饰键转发）；加入既有 21 tests / 3 suites 后 `swift test` 共 **27 tests / 4 suites** 全部通过。
  - 构建与验证：`cmake --build build/rdphelper`、`DockmoorRDPHelper --version`（`0.3.0 (protocol 1, FreeRDP 3.35.0)`）与 `--self-test` 通过；`gofmt -l .` 无输出、`go vet ./...`、`go test -count=1 ./...`、`go test -race -count=1 ./internal/rdp ./internal/platform`、Linux/Windows 交叉编译全部通过；`cd App && swift build` 与 `swift test`（27 tests / 4 suites）通过；`./Scripts/build-mac.sh` 重新打包 `build/Dockmoor.app`（helper 0.3.0）并通过 `codesign --verify --deep --strict build/Dockmoor.app`；打包产物上重新运行 `./Scripts/validate-rdp-helper.sh`、`./Scripts/validate-rdp-connect.sh`（7 场景）与 `./Scripts/validate-rdp-frames.sh` 全部通过；验证未修改真实 `~/Library/Application Support/Dockmoor` 数据目录，结束无残留 shadow/helper 进程。
  - 限制：`DockmoorFrames` 与 Go `frames.go`/`input.go` 目前是已编译、已测试的可复用组件，尚未接入 `DockmoorRPC`、`CoreService`、daemon 或实际 RDP 会话标签（daemon 仍无 RDP `session.create`、证书确认 RPC、core→UI 二进制帧流或输入 RPC，计划在 F4 会话生命周期阶段接入）；helper 每帧仍全量复制 8 MB 到空闲槽位以保证三缓冲快照完整，Go 只复制脏矩形像素；F4 才实现懒启动/关闭清理/崩溃检测/单标签重启/4K/后台降帧；F2 限制仍在（NLA 优先但允许仅 TLS、拒绝一切旧式 RDP Security；证书每次连接都重新确认，当前不持久化指纹；helper 动态链接 Homebrew FreeRDP 3.35.0 并带 deployment target 链接警告）。

- D17（路线图 F4a）：Go 内核 RDP 会话生命周期、RPC 接入与二进制画面/输入流：
  - `Core/internal/rdp/session.go` 新增 `rdp.Session`：按需懒启动 helper（只在创建 RDP 会话时 `StartHelper`，daemon 启动只登记 helper 路径；临时 `dockmoor-rdp-ring-*` 0700 目录在 `run` 结束时删除，密码副本在启动后立即清零）；`StartHelper → Connect` 后台执行，证书回调通过 `verifyCertificate` 挂起等待 UI 决定（支持拒绝、取消、helper 退出唤醒与默认 2 分钟超时），`PendingCertificate`/`DecideCertificate` 暴露请求与决定；连接成功后进入 `running` 并启动 `frameLoop`，仅在流绑定时消费帧环（每次新流从 sequence 0 开始以强制首帧/回退整帧），通过 `SessionSink` 交付 `FrameUpdate`/错误/退出；`SendKey`/`SendUnicodeKey`/`SendMouse` 仅在 running 时转发；helper 进程退出通道（`HelperProcess.Exited` + `WaitFrame` 的 `ErrHelperExited`）使崩溃/被杀时只把该会话标记为 `failed` 并向流发送 `Error` + `Exit(-1)`；`Close` 取消等待、关闭 helper、清理临时目录/帧环，活动会话关闭时发送 `Exit(0)`；修复了 `Connect` 持 helper 锁等待证书时读取 `PID` 导致的锁反转（PID 在启动时快照到会话）。
  - `Core/internal/session/session.go`：新增 `KindRDP`、`Info.Width/Height`（RDP 会话返回 helper PID/分辨率/状态/错误）、`Session.RDP()`、`Manager.SetRDPHelper`、`CreateRDP`、`PendingRDPCertificates`、`DecideRDPCertificate`；`Info` 对 RDP 分支返回 `connecting/running/exited/failed`；`CloseAll/session.close` 关闭 helper 与清理；`Core/cmd/dockmoord/main.go` 启动时通过 `platform.RDPHelperPath()` 注入 helper 路径（不启动进程，未打包时仅告警并使 RDP 不可用）。
  - RPC（`protocol.go`/`server.go`）：`session.create {kind:"rdp", target, port?, user, domain?, hostId?}` 创建 `KindRDP` 会话并立即返回 `connecting`（默认 1920×1080；`hostId` 从 macOS Keychain 读取密码，RPC 不接收密码字段）；新增 `session.rdpFocus {sessionId, focused}`（前台/后台降帧状态）、`session.rdpCertPending {sessionId?}` → `{requests:[{sessionId, requestId, host, port, commonName, subject, issuer, fingerprint, flags, changed, hostMismatch, legacy, oldSubject, oldIssuer, oldFingerprint}]}` 与 `session.rdpCertDecision {sessionId, requestId, accept}`；错误码新增 `-32031`（RDP 证书请求不存在/过期）与 `-32080`（RDP 不可用/创建失败）。
  - 二进制流（`Core/internal/rpc/rdp_frame.go`、`frame.go`、`stream.go`）：`FrameAttach` 后按会话类型分流；RDP 流使用 `FrameRDPBegin(0x10)`（固定 52 字节 BE 元数据：sequence/timestamp/frame 宽高/stride/脏矩形 x,y,w,h/totalBytes/full） + 若干 `FrameRDPChunk(0x11)`（每条 ≤ 256 KiB，拼接为紧凑 BGRA8888 像素，仍受 7680×4320 与总字节上限校验）；UI→内核 `FrameRDPInput(0x12)`（固定 8 字节：key = `[1,scancode,flags(down|extended),0,0,0,0,0]`，unicode = `[2,down,0,0,codepoint u16 BE,0,0]`，mouse = `[3,action,wheel i8,0,x u16 BE,y u16 BE]`）；`rdpFrameSink.SendFrame` 在同一互斥锁内连续写出 Begin + 全部 Chunk，避免与错误/退出帧交错；非法输入发送 `FrameError` 并结束该流；流连接关闭只 Detach，不影响会话继续运行/后续重连。
  - 测试与真实验证：新增 `Core/internal/rdp/session_test.go`（参数同步校验；真实 `TestRDPSessionLocalServer`：拒绝证书→failed(certificate_rejected)+stream error/exit(-1)；接受证书→running+首帧 1920×1080 整帧（seq=1, 8,294,400 字节）+后续脏矩形（seq=2 rect=(0,0 1710x1080)）+键鼠/Unicode/滚轮输入；SIGKILL helper→failed+stream error/exit(-1)+PID 消失）；新增 `Core/internal/rpc/rdp_frame_test.go`（Begin 编解码/越界与保留字节校验、输入编码与范围校验、`rdpFrameSink` 360 KB 拆 2 Chunk 重组校验、无 helper/非法参数的创建与证书决策校验；真实 `TestRDPSessionRPCLocalServer` 通过 RPC+Unix 流完成 `session.create(kind=rdp)`→流 attach→证书拒绝/接受→Begin+Chunk 首帧重组→`FrameRDPInput` 输入→`session.close` 后 `Exit(0)` 与 helper 退出）；新增 `Scripts/validate-rdp-session.sh`（本地 NLA shadow 13393 `-may-interact`，相对 helper 路径转绝对路径，依次跑 `TestRDPSessionLocalServer` 与 `TestRDPSessionRPCLocalServer`，结束检查无残留 helper 进程与 `dockmoor-rdp-ring-*` 目录）。
  - 构建与验证：`gofmt -l .` 无输出、`go vet ./...`、`go test -count=1 ./...`、`go test -race -count=1 ./internal/rdp ./internal/platform ./internal/rpc`、Linux/Windows 交叉编译全部通过；`./Scripts/build-mac.sh` 重新打包并签名 `build/Dockmoor.app`（`codesign --verify --deep --strict` 通过）；打包产物上 `./Scripts/validate-rdp-helper.sh`、`./Scripts/validate-rdp-connect.sh`（7 场景）、`./Scripts/validate-rdp-frames.sh` 与新增 `./Scripts/validate-rdp-session.sh` 全部通过；验证未触碰真实 `~/Library/Application Support/Dockmoor`。
  - 限制（F4 尚未完成的部分）：Swift `DockmoorRPC`/`DockmoorApp` 尚未接入 RDP 会话创建、证书提示、`FrameRDPBegin/Chunk/Input` 解析与 `DockmoorFrames` 画面标签（`FrameRDP*` 与 `session.rdpCert*` 目前只有 Go 侧实现与测试）；helper 崩溃后会话仅进入 `failed` 并提示，单标签重启/自动重试与 UI 重连尚未实现；4K 聚焦切换与后台降帧尚未实现；重连/重新 attach 时没有会话级整帧缓存，若帧环为空需等待远端下一次绘制；证书每次连接仍需 UI 确认、不持久化指纹；helper 仍每帧全量复制约 8 MB 到空闲槽位。

- D18（路线图 F4b）：Swift RPC/UI 接入 RDP 会话与画面显示：
  - `DockmoorRPC`：`TerminalFrameType` 新增 `rdpBegin(0x10)` / `rdpChunk(0x11)` / `rdpInput(0x12)`；`RPCSessionInfo` 增加可选 `width` / `height`（兼容旧内核缺省字段）；新增 `RDPStream.swift`：`RPCPendingRDPCertificate`（含 `sessionId`、`requestId` 等，`prompt` 映射为展示模型）、`RDPFrameBegin` 与 `RDPFrameCodec`（Begin 52 字节大端解码并严格校验负载长度/保留字节/尺寸上限/stride/脏矩形/totalBytes；键鼠/Unicode 输入编码为固定 8 字节大端负载并拒绝非法 scancode、代理区、坐标与滚轮范围）、`RDPStream` 连接 Unix socket 发送 Attach 后由独立读队列把 `rdp_begin + 多个 rdp_chunk` 重组为完整 `RemoteFrameUpdate`（总字节上限 7680×4320×4，分片越界/非法 Begin 上报 error 不崩溃），写队列异步发送 `rdp_input`，`close()` 可重复/跨线程调用；`RPCClient` 与 `CoreService` 新增 `createRDPSession(target,user,port,domain,hostID)`、`pendingRDPCertificates(sessionID)`、`decideRDPCertificate(sessionID,requestID,accept)`；`App/Package.swift` 让 `DockmoorRPC` 依赖 `DockmoorFrames` 以复用 `RemoteFrameUpdate`/`RemoteInputEvent` 模型。
  - `DockmoorFrames`：`FrameSurface` 新增 `focus()`（让画面视图成为窗口第一响应者，用于切换标签/分屏后恢复键盘焦点）。
  - `DockmoorApp` 会话与画面接入：`TerminalSessionKind` 新增 `.rdp(hostID, hostName, target, port)`；`TerminalPane` 新增 `frameSurface`、`rdpStream`、`rdpCertificatePrompt`、`startRDP`、`respondRDPCertificate`、`watchRDPSession`（每 100ms `session.get`，connecting 期间查 `session.rdpCertPending` 并展示 `RDPCertificatePromptView`，决策只对本次连接生效）、`handleRDP`（帧→`FrameSurface.apply`，error/exit/closed 只影响该窗格，close 清理流、轮询与回调）；`TerminalSessionController.openRDP(host:core:)` 新建 RDP 标签（主机端口为默认 SSH 22 或 0 时使用 3389，其余自定义端口沿用）；RDP 窗格渲染 `DockmoorFrameView` 并叠加状态/证书/失败浮层，失败错误映射 `certificate_rejected`、登录失败、helper 不可用与内核原始信息；RDP 暂不支持分屏；关闭标签/窗格确认文案与底部状态栏同步区分 RDP；主机列表省略号菜单与右键菜单新增“通过 RDP 连接…”（双击仍为 SSH），`RDPCertificatePromptView` 正式接入 RDP 连接流程。
  - 测试与构建：新增 `App/Tests/DockmoorUITests/RDPStreamTests.swift`（5 tests：Begin 解码与严格校验、键鼠/Unicode/滚轮输入编码及非法输入拒绝、待确认证书 JSON 解码与展示映射、`RPCSessionInfo` `width/height` 缺省兼容、自建 Unix socket 假服务端验证 `RDPStream` Attach→Begin+2 Chunk 重组首帧（像素逐字节一致）→`rdp_input` 8 字节负载→Exit 上报）；`swift build` 通过；`swift test` 共 **32 tests / 5 suites** 全部通过；`./Scripts/build-mac.sh` 重新打包并 `codesign --verify --deep --strict build/Dockmoor.app` 通过。
  - 限制（F4 剩余）：helper 崩溃/SIGKILL 后仅进入 `failed` 并展示错误，单标签重启/自动重试与 UI 重连尚未实现；4K 聚焦切换（默认 1080p，仅聚焦时启用 4K）与后台标签降帧尚未实现；RDP 窗格暂不支持分屏；重连/重新 attach 无会话级整帧缓存，帧环为空时需等待远端下一次重绘；证书每次连接仍需 UI 确认、不持久化指纹；helper 仍每帧全量复制约 8 MB 到空闲槽位；Swift 侧尚未在本轮进行真实 shadow 服务的 UI 点击级自动化验证（Go RPC/流已由 D17 `validate-rdp-session.sh` 真实验证，Swift 侧通过协议/流单测与打包编译验证）。

- D19（路线图 F4c）：RDP 单标签重启/UI 重新连接：
  - `DockmoorFrames/FrameSurface.swift` 新增 `reset()`：清空像素缓冲、宽高/stride、`latestSequence`、缓存 `CGImage`、脏矩形记录与统计计数并通知画面视图重绘；解决同一窗格重连后新会话从 `seq=1` 重新开始却被旧序号判为倒退更新拒绝的问题（不复用旧帧状态）。
  - `TerminalPane` 新增 `rdpConnectedOnce` 与 `restartRDP(core:)`：仅允许处于 `failed` 状态的 RDP 窗格重启，取消轮询、清除证书提示与在途请求、关闭旧 `RDPStream`、`session.close` 移除旧内核会话后重新调用 `startRDP`（复用同一 `FrameSurface`/`DockmoorFrameView`，只影响当前标签/窗格，不影响其他标签）；`startRDP` 每次启动前调用 `frameSurface.reset()`，保证首次启动与重连都从干净画面状态开始。
  - `TerminalSplitWorkspace` 失败浮层：RDP 失败显示“重新连接”按钮（帮助文案“重新连接该 RDP 会话（只影响当前标签）”），标题按 `rdpConnectedOnce` 区分“RDP 连接失败”与“RDP 连接已断开”；串口原有“重新打开”行为保持不变。
  - 测试与构建：`DockmoorFramesTests` 新增 `surfaceReset` 测试（旧会话 `seq=9` 应用后 `reset()` 清空尺寸/序号/图像/计数，同尺寸新会话 `seq=1` 首帧必须重新接受）；`swift build` 通过；`swift test` 共 **33 tests / 5 suites**（DockmoorUITests 26 / 4 suites + DockmoorFramesTests 7 / 1 suite）全部通过；`./Scripts/build-mac.sh` 重新打包并 `codesign --verify --deep --strict build/Dockmoor.app` 通过。
  - 限制（F4 剩余）：当前为手动“重新连接”，尚未实现自动重试/退避；4K 聚焦切换（默认 1080p，仅聚焦时启用 4K）与后台标签降帧尚未实现；RDP 窗格暂不支持分屏；重连后需等待远端推送新帧（无会话级整帧缓存）；证书每次连接仍需 UI 确认、不持久化指纹；本轮未对真实 shadow 服务执行 UI 点击级自动化验证（重连依赖 Go `session.close` 清理旧会话并由 `validate-rdp-session.sh` 覆盖，Swift 侧重连路径通过编译与 `FrameSurface.reset` 单测验证）。

- D20（路线图 F4d）：RDP 聚焦状态与后台降帧：
  - Go `internal/rdp/session.go`：新增 `backgroundFrameInterval = 250ms`（后台约 4 fps）、`focused`（默认 true）与 `focusChanged` 唤醒通道；`SetFocused(bool)` / `Focused()`，重新聚焦或会话关闭时立即唤醒后台等待；`frameLoop` 在每次 `SendFrame` 成功后调用 `waitAfterFrame()`，仅失焦时等待一个间隔再读取下一帧，聚焦时不额外等待；后台等待期间共享内存帧环继续累积，`ReadPendingFrame` 会合并脏矩形，不丢最终画面。
  - Go `internal/session/session.go` / `internal/rpc`：新增 `Manager.SetRDPFocused(sessionID, focused)` 与 JSON-RPC 方法 `session.rdpFocus {sessionId, focused}` → `{ok:true}`；缺 `sessionId`/`focused` 返回 `-32602`，会话不存在返回 `-32004`，非 RDP 会话返回 `-32602`。
  - Swift `DockmoorRPC` / `CoreService`：新增 `setRDPFocus(sessionID:focused:)`；`TerminalPane` 记录期望/已同步的焦点状态 `rdpDesiredFocused` / `rdpFocusSent`，仅在 `connected` 时异步同步（失败/退出/关闭/重启取消并清空），后台标签切回后若状态变化自动补发；`TerminalSessionController.refreshRDPFocus()` 按“App 活跃且标签被选中”计算每个 RDP 窗格的焦点并下发，在新建本地/SSH/串口/RDP 标签、切换标签、关闭标签时调用；`MainColumnView` 在 `selectedTabID` 变化、`onAppear`、`NSApplication.didBecomeActive/didResignActive` 通知时刷新；`focusSelectedTabSoon` 改用 `pane.focusInput()`，切回 RDP 标签时把焦点交给 `DockmoorFrameView`。
  - 测试与真实验证：Go 新增 `TestSessionFocusWait`（聚焦立即返回、后台约 250ms、后台等待中重新聚焦立即唤醒、取消上下文立即唤醒）；RPC 测试补充 `session.rdpFocus` 参数/不存在会话校验，并在真实本地 NLA shadow 的 `TestRDPSessionRPCLocalServer` 中调用 `focused:false/true` 均成功；`gofmt -l .` 无输出、`go vet ./...`、`go test -count=1 ./...`、`go test -race -count=1 ./internal/rdp ./internal/platform ./internal/rpc`、Linux/Windows 交叉编译全部通过；`./Scripts/build-mac.sh` 与 `codesign --verify --deep --strict build/Dockmoor.app` 通过；`./Scripts/validate-rdp-session.sh build/Dockmoor.app/Contents/Helpers/DockmoorRDPHelper` 真实 shadow 验证通过；`cd App && swift build`、`swift test`（**33 tests / 5 suites**）通过。
  - 限制（F4 剩余）：4K 聚焦切换（默认 1080p，仅聚焦时启用 4K）尚未实现；自动重试/退避与 RDP 分屏尚未实现；后台降帧仅作用于 Go→UI 帧推送节奏（约 4 fps），UI 侧仍会接收并应用这些帧；未做真实 UI 点击级焦点切换自动化验证（焦点同步路径由 RPC 真实测试、Swift 编译与既有单测覆盖）。

- D21（路线图 F4e）：RDP 4K 分辨率与聚焦切换：
  - Go `internal/rdp/resolution.go` 新增分辨率白名单 `NormalizeResolution`：`(0,0)` 归一化为默认 `1920×1080`，仅接受 `1920×1080` 与 `3840×2160` 两档，其余返回明确错误；`Manager.CreateRDPWithSize` 按档位创建 `rdp.Session`（`CreateRDP` 保持默认 1080p 兼容）。
  - RPC `session.create(kind:"rdp")` 新增可选 `width`/`height`：仅允许 1920×1080（默认，可省略）或 3840×2160（4K），非法组合（如 1000×1000、1920×2160、3840×0、7680×4320）返回 `-32602`；4K 会话仍走 NLA + TLS、证书确认与独立 helper，无 helper 时返回 `-32080`；`session.get` 的 `width`/`height` 反映实际 4K 尺寸。
  - Swift `DockmoorRPC` 新增 `RDPResolution`（`.hd` 1920×1080 / `.uhd4K` 3840×2160，`label` 与 `toggled`），`RPCClient`/`CoreService.createRDPSession` 支持 `resolution`（仅 4K 时在 JSON 中显式传 `width`/`height`，1080p 沿用内核默认）。
  - `TerminalPane` 新增 `rdpResolution`、`canSwitchRDPResolution`、`switchRDPResolution(_:core:)`：仅已连接 RDP 窗格可切换；切换前进入 `connecting`，清理轮询/证书提示/焦点任务/旧流并 `session.close` 旧 helper 会话，复用同一 `FrameSurface`/`DockmoorFrameView` 以新分辨率重连，新连接仍需重新确认服务器证书；`restartRDP` 保留当前分辨率档位；`TerminalSessionController.toggleActiveRDPResolution(core:)` 仅当 App 活跃且当前选中 RDP 窗格已连接时允许切换。
  - `MainColumnView` 工具栏在选中 RDP 标签时显示分辨率按钮（当前 1080p 显示“4K”，当前 4K 显示“1080p”）：通过 `controlActiveState == .key` 限定仅窗口聚焦时可用，连接中/失败/失焦时禁用；帮助文案明确“会重新连接并重新确认服务器证书”；底部状态栏显示当前分辨率（如 `RDP 已连接（4K）`）。
  - 设计取舍：4K 仅能在聚焦的 RDP 窗格显式进入（默认始终 1080p），切换分辨率会新建 helper 连接并重新走证书确认，因此不在失焦瞬间自动重连降级（避免后台弹出证书提示与反复断线）；已进入 4K 的标签切到后台时沿用 D20 聚焦状态降帧（约 4 fps），重新聚焦不会自动改分辨率。
  - 测试与真实验证：Go 新增 `TestNormalizeResolution`（允许档位、非法/负值拒绝、4K 帧环规格）；RPC 测试补充非法分辨率 `-32602` 与 4K 无 helper `-32080`；真实本地 NLA shadow 新增子测试 `TestRDPSessionLocalServer/accept-4k-resolution`：4K 会话进入 running 后 `width=3840 height=2160`、首帧 `3840×2160` 整帧 `33,177,600` 字节并正常关闭；`swift test` 新增分辨率档位与 4K Begin 解码测试（共 **34 tests / 5 suites**：DockmoorUITests 27 / 4 suites + DockmoorFramesTests 7 / 1 suite）；`swift build`、`gofmt -l .`、`go vet ./...`、`go test -count=1 ./...`、`go test -race -count=1 ./internal/rdp ./internal/platform ./internal/rpc`、Linux/Windows 交叉编译、`./Scripts/build-mac.sh`、`codesign --verify --deep --strict build/Dockmoor.app`、`./Scripts/validate-rdp-session.sh` 全部通过。
  - 限制（F4 剩余可选增强）：RDP 分屏/自动重试（退避）与失焦自动降回 1080p 未实现；4K 会话首帧约 33 MB，helper 仍每帧全量复制，UI 仍按 256 KiB 分片接收；本轮未做真实 App 内点击工具栏切换 4K 的 UI 自动化验证（Go 真实 4K 会话、Swift 协议/分辨率单测与编译验证覆盖）。

- D22（路线图 F5）：真实 RDP 服务全链路验收与报告：
  - 新增 `Scripts/validate-rdp-f5.sh`：一键按顺序运行 F1–F4 四个真实 shadow 验证脚本（helper、连接/证书、帧/输入、会话/RPC/流/4K）、`go test -race -count=1 ./internal/rdp ./internal/rpc`，并在独立的本地 NLA+TLS shadow（默认端口 13395）上采样 1080p/4K 首帧延迟与内存；结束检查无残留 helper/shadow 进程与帧环目录。
  - Go 新增 `TestRDPSessionMemoryReportLocalServer`（需 `DOCKMOOR_RDP_MEMORY_REPORT=1` 与 helper/端口环境变量，普通 `go test` 跳过）：在真实 shadow 上分别建立 1080p 与 4K 会话，接受证书并校验首帧字节数（8,294,400 / 33,177,600），输出首帧耗时、helper RSS（`ps -o rss=`）、测试进程 `HeapAlloc` 与 helper PID，关闭后确认 PID 退出。本次实测（macOS 27.3 arm64，单次 loopback 采样）：1080p 首帧 86 ms、helper RSS 41,168 KB（约 40.2 MiB）、Go 堆 8.2 MB；4K 首帧 83 ms、helper RSS 95,712 KB（约 93.5 MiB）、Go 堆 31.9 MB（含测试进程持有首帧切片）。
  - 新增 `Reports/RDP_VALIDATION.md`：记录验证环境、服务端与隔离措施、F1–F4 验收矩阵、1080p/4K 采样数据、已知限制与外部真实 Windows/Windows Server RDP 主机的人工验收清单；明确本轮验证服务端为本机 FreeRDP `freerdp-shadow-cli` 3.35.0（真实 RDP 协议栈，NLA+TLS/TLS/旧式 RDP Security 均由 shadow 实现），未连接外部 Windows/云主机、未做真实 App 窗口点击自动化，RPC 真实验证使用进程内 fakeSecretStore 避免触碰真实 Keychain 与数据目录。
  - 构建与验证：`gofmt -l .` 无输出、`go vet ./...`、`go test -count=1 ./...`、`go test -race -count=1 ./internal/rdp ./internal/rpc ./internal/platform`、Linux/Windows 交叉编译全部通过；`cd App && swift build`、`swift test`（**34 tests / 5 suites**）通过；`./Scripts/build-mac.sh` 重新打包并签名，`codesign --verify --deep --strict build/Dockmoor.app` 通过；`./Scripts/validate-rdp-f5.sh` 全部步骤通过（F1–F4 四个脚本 + 竞态测试 + 1080p/4K 采样），结束无残留 `DockmoorRDPHelper` / `freerdp-shadow-cli` 进程与 `dockmoor-rdp-ring-*` 目录。
  - 限制：外部真实 Windows/Windows Server RDP 主机、真实广域网延迟/丢包、多显示器/DPI、真实 App 窗口点击级 UI 验证尚未执行；helper 仍动态链接 Homebrew FreeRDP 3.35.0（未复制 dylib 进 `.app`）；RDP 分屏、自动重试/退避、失焦自动降回 1080p 仍为 F4 可选增强；F5 结论不等同于外部生产主机兼容性认证，后续按报告第 6 节清单人工点验。

- D23（路线图 G1）：Go 内核与 RPC 接入 Telnet（默认关闭，显式确认启用）：
  - 新增 `Core/internal/telnet/telnet.go`：`NormalizeConfig`（裁剪空白、默认端口 23、端口 1–65535、主机 253 字节上限、禁止空白/控制字符/`/`/`\\`/`@`/前导 `-`、接受 `[IPv6]` 并规范化）；`Manager.Open(ctx, cfg, size)` 使用 `net.Dialer`（10s 连接超时、30s keepalive）建立真实 TCP 连接，并把连接适配为 `pty.PTY`（`connPTY`）。IAC 解析为跨 TCP 读边界的状态机：本地接受 BINARY(0)/TTYPE(24)/NAWS(31)（回复 WILL），远端接受 BINARY(0)/ECHO(1)/SGA(3)（回复 DO），其余选项 WONT/DONT 拒绝；支持 `SB TTYPE SEND → IS "xterm-256color"`、`Resize → SB NAWS`（通道尺寸变化）；子协商缓冲上限 4 KiB、超限/未知内容忽略；输出剥离 IAC 协商并把 `IAC IAC` 还原为字面 0xFF，输入把 0xFF 转义为 `IAC IAC`；`Read`/`Write`/`Resize`/`Close`/`Wait`/`FailureReason` 完整实现，远端正常 EOF 与本地关闭返回退出码 0，网络错误返回 -1 并记录原因，PID 恒为 0。
  - 会话层（`Core/internal/session/session.go`）：新增 `KindTelnet`、`ErrTelnetUnavailable`、`TelnetOpener` 接口、`Manager.SetTelnetOpener` 与 `CreateTelnet(cfg, cols, rows)`；同步校验尺寸与目标/端口，随后立即返回 `connecting`，后台建立 TCP 连接并转 `running`，失败转 `failed`（经 `session.get` 与流 `Error` → `Exit(-1)` 交付），复用既有有界输出队列/合并/终端二进制帧与关闭语义；关闭时取消进行中的连接并关闭 TCP。
  - RPC（`Core/internal/rpc/protocol.go`/`server.go`/`telnet.go`/`telnet_protocol.go`）：新增错误码 `-32090`（`CodeTelnetDisabled`，Telnet 未启用）与 `-32091`（`CodeTelnetFailed`，Telnet 不可用/创建失败）；新增 `telnet.status` → `{enabled}` 与 `telnet.setEnabled {enabled, confirmInsecure?}` → `{enabled}`。Telnet 在 daemon 运行期内**默认关闭且不持久化**（每次 daemon 启动恢复关闭）；开启必须同时提供 `enabled:true` 与 `confirmInsecure:true`，缺失/为 false 返回 `-32602`；关闭始终允许且不中断已建立会话，仅阻止新会话。`session.create {kind:"telnet", target, port?, cols?, rows?}` 默认端口 23，未启用直接返回 `-32090`（不发起 TCP 连接）；目标/端口/尺寸非法返回 `-32602`，未注入 Telnet 连接器返回 `-32091`；`dockmoord` 启动时注入 `telnet.NewManager()`（连接器存在但开关由 RPC 显式控制）。
  - 测试与验证：`internal/telnet` 覆盖配置归一化/非法输入、跨分片 IAC 协商与响应字节、子协商上限与未知命令、数据剥离与 0xFF 往返、TTYPE/NAWS、远端 EOF 与 RST 失败、`Manager.Open` 成功/连接拒绝；`internal/session` 覆盖真实本地 TCP 会话的 connecting→running、协商/输入/Resize NAWS/关闭 Exit(0)、连接拒绝 failed + Error/Exit(-1)、参数错误与未注入 opener；`internal/rpc` 覆盖默认关闭不拨号、显式启用确认校验、禁用只阻止新会话、参数校验、终端流二进制帧读写/输入转义/Resize/Exit、连接失败语义与握手前拒绝；同步更新旧「不支持类型」测试为 `bogus`。新增 `Scripts/validate-telnet.sh` + `Scripts/telnet_validation.py`：临时 HOME 下启动当前源码构建的 `dockmoord`，用本地 Python Telnet 模拟服务端经真实 Unix socket JSON-RPC 与二进制终端流跑通上述全部路径，并校验真实 `hosts.db`/`~/.ssh/known_hosts` 未修改。
  - 验证结果：`gofmt -l .` 无输出、`go vet ./...`、`go test -count=1 ./...`、`go test -race -count=1 ./internal/telnet ./internal/session ./internal/rpc`、Linux/Windows 交叉编译全部通过；`cd App && swift build`、`swift test`（34 tests / 5 suites，本轮未改 Swift）通过；`./Scripts/build-mac.sh` 与 `codesign --verify --deep --strict build/Dockmoor.app` 通过；`./Scripts/validate-telnet.sh` 全部通过（dockmoord 退出码 0，真实 hosts.db/known_hosts 未修改），结束后无残留 dockmoord。
  - 限制：本轮验证服务端为本机 Python 模拟 Telnet 服务端，尚未连接真实网络设备/Unix 主机上的 telnetd；Telnet 无传输加密与服务器身份校验，仅提供显式确认后的明文会话，不替代 SSH；仅实现最小选项协商（BINARY/ECHO/SGA/TTYPE/NAWS），未实现 LINEMODE/认证选项/加密选项/文件传输；尚未实现 Swift 侧启用警告与 Telnet 标签 UI（G2）及真实主机/内存/稳定性验证（G3），当前只能经 RPC 开启与使用。

- D24（路线图 G2）：Swift RPC/UI 接入 Telnet 与明文风险确认：
  - `DockmoorRPC`：`RPCProtocol.swift` 新增 `RPCTelnetStatus { enabled }`；`RPCClient.swift` 新增 `telnetStatus()`（`telnet.status`）、`setTelnetEnabled(_:confirmInsecure:)`（`telnet.setEnabled`，仅在 `confirmInsecure:true` 时显式确认）、`createTelnetSession(target:port:cols:rows:)`（`session.create` 固定 `kind:"telnet"`，`port<=0` 时省略以使用内核默认 23）；`CoreService.swift` 增加对应 async 包装并统一检查内核连接状态。
  - 新增 `App/Sources/DockmoorRPC/TelnetConnectModel.swift`（供 `DockmoorApp` 与测试共用）：`TelnetConnectTarget`；`TelnetConnectDraft`（主机默认 SSH 22 或未设置 0 映射为 Telnet 23，自定义端口沿用；目标本地校验：非空、≤253 字节、不以 `-` 开头、不含空白/控制字符/`/`/`\`/`@`；端口 1–65535；`canSubmit` 必须已有主机、通过校验、已勾选明文风险且不在检查/提交中；`configure`/`reset`/`makeTarget`）；`TelnetFailureMessages` 将内核错误码 `-32090`/`-32091`/`-32602` 与连接拒绝、连接中断映射为中文提示并保留内核原文。
  - `DockmoorApp` 会话接入：`TerminalSessionKind` 新增 `.telnet(hostID, hostName, target, port)` 与 `isTelnet`；`TerminalPane` 新增 `telnetConnectedOnce`、`startTelnet`、`restartTelnet`（仅 failed 的 Telnet 窗格，清理轮询/旧流/旧会话后复用同一终端历史重连）与 `watchTelnetSession`（每 100ms 轮询 `session.get`，`connecting → running/failed/exited`，失败/断开经 `TelnetFailureMessages` 展示）；流 `error`/`exit` 事件对 Telnet 使用独立文案与标签；Telnet 暂不支持分屏。
  - 明文风险确认 Sheet（`TelnetSessionView.swift`）：540×470 面板展示“Telnet 不提供传输加密，也不校验服务器身份”警告卡、目标主机与端口、本次内核运行期开关状态（`telnet.status` 异步读取并防陈旧覆盖）、必须手动勾选的确认项（手动 `Binding`，不使用 `@State`）、错误横幅与取消/确认按钮；确认按钮文案区分“启用 Telnet 并连接”/“继续连接 Telnet”，提交时幂等调用 `telnet.setEnabled(enabled:true, confirmInsecure:true)` 并在内核确认后新建标签；**每次发起 Telnet 连接都强制弹出并重新勾选**，开关仅本次 daemon 运行期有效、不持久化，不保存 Telnet 密码、不复用 SSH 密钥。
  - 界面入口与状态：主机列表省略号菜单与右键菜单在 RDP 后新增“通过 Telnet 连接…（明文）”（双击仍为 SSH）；`DockmoorApp.swift` 接入 `.sheet` 与 `telnetSheetBinding`，状态栏显示“正在连接 Telnet（明文）… / Telnet 已连接（明文）· sessionId”（连接中用 warning 色提示明文、不显示无意义的 PID 0）；已连接 Telnet 窗格右上角显示“Telnet · 明文”持久角标，连接中/失败浮层分别提示明文连接与“重新连接（仅影响当前标签；明文协议）”；关闭标签/窗格确认文案与空工作区提示同步区分 Telnet；RDP/SSH/串口既有流程保持不变。
  - 测试与构建：新增 `App/Tests/DockmoorUITests/TelnetConnectTests.swift`（5 tests：22/0→23 端口映射、表单默认不可提交/勾选与校验门槛/重置、非法目标与端口校验、错误码与断连失败映射、`RPCTelnetStatus` JSON 解码）；`swift build` 通过；`swift test` 共 **39 tests / 6 suites**（DockmoorUITests 32 / 5 suites + DockmoorFramesTests 7 / 1 suite）全部通过；`./Scripts/build-mac.sh` 重新打包并 `codesign --verify --deep --strict build/Dockmoor.app` 通过；`./Scripts/validate-telnet.sh` 回归通过（Go 内核/RPC 的默认关闭、显式启用、协商、输入输出、NAWS、失败语义仍正常，真实 `hosts.db`/`known_hosts` 未修改）。
  - 限制：本轮未做真实 App 窗口点击级 UI 自动化，也未连接真实网络设备/Unix 主机上的 telnetd（G2 由 Swift 编译/模型单测与 G1 的真实模拟服务端 RPC 验证共同覆盖）；Telnet 仍仅支持最小选项协商（BINARY/ECHO/SGA/TTYPE/NAWS），无 LINEMODE/认证/加密选项/文件传输；明文协议无传输加密与服务器身份校验，不等同于 SSH；真实主机、内存与稳定性验证（G3）尚未开始。

- D25（路线图 G3）：Telnet 真实主机、内存与稳定性验证：
  - 新增 `Scripts/validate-telnet-g3.sh` + `Scripts/telnet_stability.py`：在 `/tmp/dt3XXXXXX` 临时 HOME 下启动当前源码构建的 `dockmoord`，通过本机真实 GNU inetutils `gtelnetd` 2.8（`brew install inetutils` 提供，inetd 风格 `-h -E /bin/sh`，仅绑定 `127.0.0.1`，逐连接独立进程组）执行真实验证；脚本自动查找 `TELNETD`/Homebrew `gtelnetd`，结束时清理临时目录并校验真实 `hosts.db` / `~/.ssh/known_hosts` 的 SHA-256 未变化。
  - 真实协议链路：验证默认关闭→显式启用后连接真实 telnetd 的选项协商（TTYPE/NAWS/ECHO/SGA，未知选项按最小集拒绝）、shell 提示无原始 IAC 泄漏、`stty size` 初始 `30 100`、`session.resize(120×40)` 后 `40 120`、唯一标记命令执行、客户端关闭 `Exit(0)` 与会话移除；终止真实 telnetd 子进程组模拟远端断开 → `EOF → exited → Exit(0)`。
  - 稳定性与内存：20 轮串行新建/命令/关闭（含 5 轮远端断开、每 5 轮 `resize` + `stty size 35 110`）、8 路并发各 `2,097,152` 字节真实 shell 输出（逐字节计数一致，总计 16.0 MiB）、单会话 `8,388,608` 字节连续输出（约 18.6–18.7 MiB/s）、10 秒长连接 10 次心跳；50 ms 采样 `dockmoord` RSS：基线 12.1–12.2 MiB、峰值/最终 21.2–21.4 MiB、增长 9.1 MiB；结束后 0 残留 telnetd/shell 子进程与会话，关闭运行期开关后新会话返回 `-32090` 且不再拨号。
  - 新增 `Reports/TELNET_VALIDATION.md`：记录验证环境与服务端隔离、验收矩阵、两次连续运行的 RSS/延迟/吞吐采样、已知限制（本机真实 GNU telnetd 非外部设备、免登录认证、未做 GUI 点击与数小时 soak）及外部真实 Telnet 主机人工验收清单。
  - 验证结果：`./Scripts/validate-telnet-g3.sh` 两次连续运行全部通过；`./Scripts/validate-telnet.sh` 回归通过；`gofmt -l .` 无输出、`go vet ./...`、`go test -count=1 ./...`、`go test -race -count=1 ./internal/telnet ./internal/session ./internal/rpc`、Linux/Windows 交叉编译全部通过；`cd App && swift test`（39 tests / 6 suites）通过；本轮无生产代码改动，G2 打包产物 `build/Dockmoor.app`（`0.1.0 (1)`）与签名保持有效。
  - 限制：真实服务端为临时 HOME + 本机 loopback 上的 GNU telnetd 2.8（免认证 shell），未连接外部路由器/交换机/Unix 生产 telnetd、未验证登录认证与数小时 soak；G2 的 App 窗口点击自动化仍未做；Homebrew `inetutils` 只是验证工具，不随 App 分发；Telnet 明文安全约束与最小选项集保持不变。

- D26（路线图 H1）：VNC helper 最小可执行程序与共享内存帧环骨架：
  - 新增 `Helpers/VNCHelper/`（C11 + CMake + pkg-config `libvncclient`，固定要求 LibVNCServer/LibVNCClient `0.9.15`）：`main.c`（`--version` 输出 `DockmoorVNCHelper 0.1.0 (protocol 1, LibVNCServer 0.9.15)`；`--self-test` 用 `rfbGetClient(8,3,4)` 做无网络 LibVNCClient 初始化并校验帧环读写/清理）、`frame_ring.c/h`（独立 VNC 帧环：魔数 `DKMV = 0x444B4D56`、版本 1、默认 1920×1080/3 槽、上限 7680×4320/4 槽/512 MiB、BGRA8888、`0600` 临时文件 `dockmoor-vnc-ring-XXXXXX`、创建后双方映射即 unlink）与 `DockmoorVNCHelper.entitlements`（仅 VNC helper 关闭 Hardened Runtime 库校验，用于加载 Homebrew LibVNCServer 动态库）。
  - 控制通道：复用逐行 JSON 协议（protocol 1），启动后上报 `hello`（helperVersion、libvncVersion、pid、ring 规格），支持 `init → ready`、`ping → pong`、`shutdown → bye` 与未知命令报错；VNC 密码只通过启动时 fd 3 的 2 字节大端长度前缀原始字节通道传入（上限 1024、拒绝 NUL、退出清零），不进入 argv/env/文件/日志/控制 JSON；**H1 不包含 connect/认证/帧写入/输入转发，不做任何网络 I/O**。
  - 新增 `Core/internal/vnc`：`ring.go`（RingSpec 计算/校验、DKMV header 解码与完整边界校验）、`ring_unix.go` / `ring_other.go`（严格 0600/当前用户/普通文件校验与 mmap 映射；非 Darwin/Linux 保留占位以支持交叉编译）、`helper.go`（`StartHelper` 以绝对路径启动 helper、hello→init→ready 握手、map/unlink 帧环、初始 Free 槽检查、`Ping`/`Shutdown`/`Close` 幂等清理、stderr 限长与 secret 帧写入）；`Core/internal/platform` 新增 `VNCHELPERName`/`VNCHelperPath()` 路径解析（指向 `Contents/Helpers/DockmoorVNCHelper`）。
  - 构建与打包：`Scripts/build-mac.sh` 增加 VNC helper 构建段（校验 `pkg-config --modversion libvncclient == 0.9.15` → CMake → 复制到 `Contents/Helpers/DockmoorVNCHelper` → 独立 entitlement 签名 → `lipo` arm64 检查 → `--version`/`--self-test` 自检）；新增 `Scripts/validate-vnc-helper.sh`（校验版本/自检并在打包产物上运行 Go 真实握手/帧环/secret 通道测试，确认无残留 helper 进程）。
  - 测试与验证：新增 `Core/internal/vnc/ring_test.go`、`ring_unix_test.go`、`helper_unix_test.go`（RingSpec 越界与篡改、权限/魔数/槽数/截断/符号链接拒绝、真实 helper 握手与帧环元数据/像素读写、无密码/非法密码拒绝、shutdown 清理）；`gofmt -l .` 无输出、`go vet ./...`、`go test -count=1 ./...`、`go test -race -count=1 ./internal/vnc`、Linux/Windows 交叉编译全部通过；`./Scripts/build-mac.sh` 重新打包并 `codesign --verify --deep --strict build/Dockmoor.app` 通过；`./Scripts/validate-vnc-helper.sh` 与 `./Scripts/validate-rdp-helper.sh` 均通过；`cd App && swift test`（39 tests / 6 suites）通过；验证使用临时目录/无网络，不触碰真实 `~/Library/Application Support/Dockmoor`。
  - 限制：H1 仅为 helper 骨架与帧环/握手，尚未实现实际 VNC 服务器连接、RFB 版本/安全类型/认证、framebuffer 写入与输入转发、SSH 隧道强制校验、Go 内核 VNC 会话/RPC 与 Swift UI；`DockmoorVNCHelper` 动态链接 Homebrew `libvncserver 0.9.15`（GPL-2.0-or-later，未复制进 `.app`，并产生“dylib built for newer macOS 27.0”链接告警，当前本机 macOS 27.3 可正常构建运行，后续分发需评估部署目标与许可证）；未创建 VNC 最终验证报告。
- D27（路线图 H2）：VNC 真实连接/认证、帧发布、键鼠输入与运行期断线检测（仅 127.0.0.1）：
  - `Helpers/VNCHelper` 升级到 `0.2.0`：新增 `connect {host,port}`，helper 端强制 `host == "127.0.0.1"` 且端口 1–65535、每次启动只允许连接一次；通过 LibVNCClient `0.9.15` 完成 RFB 握手、安全类型协商（仅 `rfbSecTypeNone` 与 `rfbSecTypeVncAuth`）、服务器 framebuffer 尺寸与环尺寸一致性校验、BGRA8888 `raw` 编码、初始全屏更新请求与后续增量请求。
  - 画面：`frame_ring.c/h` 新增 `dkm_frame_ring_publish()`（FREE 槽位 CAS、整帧复制、脏矩形元数据、Release 发布、无空闲槽位返回 0 且不递增序号）；helper 合并 `GotFrameBufferUpdate` 脏矩形，在 `FinishedFrameBufferUpdate` 发布首帧/增量帧，发布后自动发送 `SendFramebufferUpdateRequest(..., TRUE)` 拉取下一帧。
  - 输入与断线：新增 `input_key {keysym,down}`、`input_pointer {x,y,buttonMask}`（队列上限 64，连接线程通过 `SendKeyEvent`/`SendPointerEvent` 发送并回传结果）；连接线程检测到服务器断线/退出时置 `FAILED` 并保存 `disconnected` 错误，运行期 `ping` 与输入请求返回保存的结构化错误，`shutdown` 停线程清理帧环与 secret；错误码区分 `password_required`、`authentication_failed`、`unsupported_security`、`connection_failed`、`protocol_failed`、`resolution_mismatch`、`framebuffer_failed`、`connect_timeout`、`connect_cancelled`、`invalid_target`；密码仍只经 fd 3 读取，不进入 argv/env/文件/日志/RPC 或错误消息。
  - 新增 Go `Core/internal/vnc` H2 API：`connect.go`（`DefaultPort=5900`、`LoopbackHost`、`ConnectConfig` 严格 loopback 校验、`ConnectResult`、`ConnectError` 分类与 `IsAuthenticationFailed`/`IsPasswordRequired`/`IsConnectionLost`/`IsResolutionMismatch`）、`frames.go`（`FrameUpdate`、`ReadPendingFrame` 合并/缺口回退、`WaitFrame` 每 200ms `Ping` 检测运行期断线并转为 `disconnected`）、`input.go`（`KeyEvent`/`PointerEvent` 校验与发送）；`helper.go` 扩展 `helperError`、`sendJSONLocked` 与 `Ping` 的已知连接错误分类。
  - 新增 `Scripts/vnc_test_server.c`（H2 自动化用真实 LibVNCServer 测试服务器，仅绑定 `127.0.0.1`，可选 VNCAuth；320×200 基础 BGRA 图案、周期性切换 `(80,60)` 起点 20×20 脏块、键鼠事件文件；使用 `rfbRunEventLoop(screen, 5000, TRUE)` 后台事件循环，避开本机 `rfbProcessEvents` 单线程手动循环不 accept 新连接的问题）与 `Scripts/validate-vnc-h2.sh`（编译测试服务器 → 运行 `go test -race` H2 集成/单元测试 → 检查无残留 helper/测试服务器进程）。
  - 新增 `Core/internal/vnc/vnc_integration_test.go`：密码正确连接、首帧 BGRA 像素、后续 20×20 脏块红/绿切换、键鼠事件文件校验、杀服务器后 `WaitFrame` 返回 `disconnected`；错误密码、缺少密码、分辨率不匹配、无认证、不可达端口的结构化错误；非 loopback 目标 `invalid_target` 且 helper 仍可 `Ping`；配置与键鼠参数校验。
  - 验证结果：`./Scripts/build-mac.sh` 重新打包并签名通过（`DockmoorVNCHelper 0.2.0 (protocol 1, LibVNCServer 0.9.15)`，自检通过）；`./Scripts/validate-vnc-h2.sh` 通过（含 `-race`）；`./Scripts/validate-vnc-helper.sh`、`./Scripts/validate-rdp-helper.sh` 回归通过；`gofmt -l .` 无输出、`go test -count=1 ./...`、`go test -race -count=1 ./internal/vnc`、Linux/Windows 交叉编译全部通过；`cd App && swift test`（39 tests / 6 suites）通过。
  - 限制：H2 验证使用本机 loopback 上的 LibVNCServer 测试服务器，尚未接入强制 SSH 隧道、Go 内核 VNC 会话/RPC/二进制帧流与 Swift VNC UI；未连接外部真实 VNC 主机；helper 仍动态链接 Homebrew `libvncserver 0.9.15`（GPL-2.0-or-later，未复制进 `.app`，保留“dylib built for newer macOS”链接告警）；未创建 VNC 最终验证报告。

- D28（路线图 H3）：VNC 强制 SSH 隧道、内核会话生命周期与 RPC/二进制帧流：
  - 隧道强制（`Core/internal/vnc/tunnel.go`）：新增 `Tunnel`/`TunnelOpener` 与 `SSHTunnelOpener`，基于 `internal/forward.Manager` 为每个 VNC 会话建立独立 `ssh -L 127.0.0.1:<临时端口>:<remoteHost>:<remotePort>` 本地转发；`reserveLoopbackPort` 预留端口，`waitReady` 轮询转发状态/SSH 失败原因与本地监听端口；`normalizeRemoteTarget` 校验远端 VNC 目标（默认 `127.0.0.1:5900`）。每条隧道使用独立 forward.Manager，不出现在面向用户的 `forward.list`，会话关闭时撤销；`CreateVNC` 未注入隧道器时返回 `ErrVNCUnavailable`，绝不退化为直连远端 VNC 主机。helper 只从 `Session.run` 获得 `127.0.0.1:<本地转发端口>`，`ConnectConfig` 继续强制 loopback。
  - VNC 会话（`Core/internal/vnc/session.go`）：新增 `Session`/`SessionOptions`/`SessionSink`/`SessionInfo`；启动顺序固定为“创建临时帧环目录 → 打开 SSH 隧道 → 启动独立 helper（fd 3 密码）→ connect 到 127.0.0.1 本地端口 → frameLoop”，失败/关闭时统一停止 helper、撤销隧道并删除临时帧环目录；`Info` 上报 connecting/running/exited/failed、PID、宽高、错误；`SendKey`/`SendPointer` 转发输入；流断开/服务器断线转为 failed 并向流发送 Error + Exit(-1)，`Close` 幂等清理并向流发送 Exit(0)。
  - 并发安全修正：`HelperProcess` 增加 `ringMu`/`closeMu`，使 `WaitFrame` 持读锁读取帧环期间 `Close` 不会提前 `munmap`；`Close` 完整清理串行化且不在持 `p.mu` 时等待 `ringMu`，消除 VNC 会话关闭路径上的数据竞争/死锁风险；临时帧环目录改为随会话关闭/失败清理，避免连接后提前删除目录。
  - 内核/RPC 接入（`Core/internal/session/session.go`、`Core/cmd/dockmoord/main.go`、`Core/internal/rpc/protocol.go`/`server.go`/`frame.go`/`stream.go`/`vnc_frame.go`）：新增 `KindVNC`、`ErrVNCUnavailable`、`Manager.SetVNCHelper` / `SetVNCTunnelOpener` / `CreateVNC`；daemon 启动时注入 `platform.VNCHelperPath()` 与 `vnc.NewSSHTunnelOpener(sshResolver, control)`。`session.create {kind:"vnc"}` 参数约定：`target/user/port/configPath` 描述 SSH 隧道主机，`remoteHost`（默认 127.0.0.1）/`remotePort`（默认 5900）描述 SSH 主机侧可达的 VNC 目标，`width`/`height`（默认 1920×1080）必须与 VNC framebuffer 一致，`hostId` 保存的密码经 helper fd 3 注入（不经过 RPC）。新增错误码 `CodeVNCFailed=-32100`；新增 VNC 二进制流帧 `FrameVNCBegin(0x20, 52 字节 BE 元数据)` + `FrameVNCChunk(0x21, ≤256 KiB 分片)`（紧凑 BGRA8888 脏矩形，7680×4320 上限）与 `FrameVNCInput(0x22, 8 字节)`：key=`[1, down, 0, 0, keysym u32 BE]`，pointer=`[2, buttonMask, 0, 0, x u16 BE, y u16 BE]`；`serveVNCStreamConn` 按会话类型分流、Attach 后持续写帧/转发输入。
  - 测试与真实验证：新增 `Core/internal/vnc/session_test.go`（配置/隧道参数同步校验、fake tunnel 记录请求并验证 remoteHost/remotePort、真实 helper + LibVNCServer 测试服务器完成密码认证/VNC 首帧 BGRA/周期脏块/键鼠事件/服务器退出断线/流 Error+Exit(-1)/隧道关闭、无认证会话关闭 Exit(0)、隧道打开失败不启动 helper）；新增 `Core/internal/rpc/vnc_frame_test.go`（Begin 编解码/越界与保留字节校验、VNC 输入编码与范围校验、`vncFrameSink` 360 KB 拆 2 Chunk、校验/无 helper 错误码；真实 `TestVNCSessionRPCLocalServer` 通过 hostId 从假凭据库取密码、`session.create(kind=vnc)` 经 fake tunnel + 真实 helper/测试 VNC 服务器收首帧 Begin+Chunk、发送 `FrameVNCInput` 校验服务器事件文件、收后续脏块、`session.close` 收到 Exit(0) 且 helper/隧道清理）。新增 `Scripts/validate-vnc-h3.sh` + `Scripts/vnc_validation.py`：临时 HOME + 临时 known_hosts + 本机 sshd + 真实 LibVNCServer 测试服务器 + `build/Dockmoor.app` 内 dockmoord，验证 `session.create(kind=vnc)` 建立真实 `ssh -L 127.0.0.1:<local>:127.0.0.1:<vnc>` 隧道、`forward.list` 不暴露内部隧道、首帧/脏块/键鼠/关闭 Exit(0)、helper 与 ssh 进程退出无残留，且真实 hosts.db/known_hosts 未修改。
  - 验证结果：`./Scripts/build-mac.sh` 通过；`./Scripts/validate-vnc-h3.sh` 通过（含 Go H3 测试 `-race`、真实 dockmoord+sshd+VNC 测试服务器端到端）；`./Scripts/validate-vnc-h2.sh`、`./Scripts/validate-vnc-helper.sh`、`./Scripts/validate-rdp-helper.sh`、`./Scripts/validate-rdp-session.sh` 回归通过；`gofmt -l .` 无输出、`go vet ./...`、`go test -count=1 ./...`、`go test -race -count=1 ./internal/vnc ./internal/rpc`、Linux/Windows 交叉编译全部通过；`cd App && swift test`（39 tests / 6 suites）通过。
  - 限制：H3 真实 daemon 验证使用无认证 VNC 测试服务器（避免触碰真实 macOS Keychain），密码认证路径由 Go fake-tunnel/fake-credential RPC 集成测试与 H2 helper 集成测试覆盖；尚未实现 Swift VNC UI（隧道提示、主机菜单、VNC 标签、画面显示/输入映射）、真实外部 VNC 主机验收与 VNC 最终验证报告；helper 动态链接 Homebrew `libvncserver 0.9.15` 的说明保持不变。


- D29（路线图 H4）：Swift VNC RPC/UI 接入（强制 SSH 隧道提示、画面与键鼠输入、单标签重连）：
  - Swift RPC/模型（`App/Sources/DockmoorRPC/`）：`TerminalFrame.swift` 新增 VNC 二进制帧类型 `vncBegin(0x20)` / `vncChunk(0x21)` / `vncInput(0x22)`；新增 `VNCStream.swift`（严格解码 52 字节 BE Begin 元数据、按 ≤256 KiB Chunk 重组紧凑 BGRA8888 脏矩形、拒绝越界/超限/长度不符帧；键鼠输入编码为固定 8 字节，key keysym 非 0、pointer 按钮掩码低 5 位且坐标 0–65535；单写队列串行发送，读线程只接受已知 VNC 帧，内存/负载均有硬上限）；新增 `VNCConnectModel.swift`（`VNCConnectTarget`、`@Observable VNCConnectDraft`：SSH 目标/端口、远端 VNC 主机（IPv4/IPv6/主机名校验）、端口、期望宽高与三缓冲 512 MiB 预算校验、Keychain 凭据状态只读提示、`VNCFailureMessages` 将 password_required/authentication_failed/unsupported_security/resolution_mismatch/connect_timeout/SSH 隧道失败/connection_lost 等映射为可操作中文提示并保留内核原始信息）；`RPCClient.swift` / `CoreService.swift` 新增 `createVNCSession`（`kind:"vnc"`，`target/user/port/remoteHost/remotePort/width/height/hostId`；密码仍由内核按 `hostId` 读取，不经 RPC）。
  - Swift 画面与输入（`App/Sources/DockmoorFrames/`）：新增 `VNCFrameInput.swift`（`VNCInputEvent` + `VNCKeyMapper`：打印字符优先使用系统布局字符，ASCII 直接作 keysym、非 ASCII 使用 `0x01000000 | Unicode`，控制键/方向键/功能键/修饰键/数字键盘使用固定 X11 keysym，控制组合键与抬起事件回退 US 键码表）与 `VNCFrameCanvasView.swift`（`VNCFrameCanvasView` 捕获键鼠与修饰键、维护按键 keysym 与指针按钮掩码 bit0 左键/bit1 中键/bit2 右键，`DockmoorVNCFrameView` 嵌入 SwiftUI）；`FrameSurface.swift` 增加 `onVNCInput` 回调、VNC 画面视图绑定与统一焦点入口。
  - Swift UI/会话接入（`App/Sources/DockmoorApp/`）：新增 `VNCConnectView.swift`（VNC 连接 Sheet：强制 SSH 隧道安全说明与 known_hosts 严格校验提示、SSH 隧道主机信息、远端 VNC 主机/端口、期望画面宽高（默认 1920×1080，提示必须与远端 framebuffer 一致）、Keychain 凭据状态只读提示、参数校验与错误展示）；`HostSidebarView.swift` 主机菜单/右键菜单新增“通过 VNC 连接…（SSH 隧道）”；`DockmoorApp.swift` 接入 VNC Sheet 与状态栏文案；`TerminalSessionController.swift` 新增 `.vnc(VNCConnectTarget)` 类型、`prepareVNCSheet` / `confirmVNCConnection` / `openVNC` / `startVNC` / `restartVNC`、VNC 流事件处理与 `session.get` 状态轮询、断线/退出/失败提示、关闭时清理旧流/会话、禁止分屏；`TerminalSplitWorkspace.swift` 渲染 VNC 画面、连接中/失败浮层与“重新连接”按钮、已连接显示“VNC · SSH 隧道”徽标；`WorkspaceSkeleton.swift` 关闭标签/窗格提示补充 VNC；`HostEditorView.swift` 将主机密码文案明确为 SSH / RDP / VNC 共用，并说明 RDP/VNC 密码由内核读取后注入 helper。
  - Go 修复：移除 `Core/internal/rpc/vnc_frame.go` 的 `vncFrameSink.SendExit` 重复 `FrameExit` 写入（此前一次退出会向流发送两帧 Exit），避免 Swift 流收到重复退出事件。
  - 测试：新增 `App/Tests/DockmoorFramesTests/VNCInputTests.swift`（打印字符/Unicode/控制组合键回退、控制键/方向键/功能键/修饰键/数字键盘 keysym）；新增 `App/Tests/DockmoorUITests/VNCConnectTests.swift`（VNC Begin 解码与保留字节/stride/总长度/越界/超限校验、键鼠输入 8 字节编码与非法范围拒绝、连接草稿默认值/字段映射/IPv6/非法输入/帧环预算/重置、失败提示映射、真实 Unix socket 假服务端下 `VNCStream` Attach + Begin/Chunk 重组 + 键鼠输入转发 + Exit 事件）。
  - 验证结果：`./Scripts/build-mac.sh` 通过（app 重新打包/签名，`DockmoorVNCHelper 0.2.0` 自检通过）；`cd App && swift test` 通过（DockmoorUITests 37 tests / 6 suites、DockmoorFramesTests 9 tests / 2 suites，合计 46 tests / 8 suites）；`gofmt -l Core` 无输出、`go vet ./...`、`go test -count=1 ./...`、`go test -race -count=1 ./internal/vnc ./internal/rpc`、Linux/Windows 交叉编译全部通过；`./Scripts/validate-vnc-h3.sh`、`validate-vnc-h2.sh`、`validate-vnc-helper.sh`、`validate-rdp-helper.sh`、`validate-rdp-session.sh`、`validate-telnet-g3.sh` 全部回归通过，结束无残留 helper/测试服务器/帧环目录。
  - 限制：尚未进行 VNC UI 的图形化人工/自动化交互验收与真实外部 VNC 主机验收，也未在真实 daemon 上通过 UI 验证 Keychain hostId 密码路径（该路径由 Go fake-credential RPC 测试、H2 helper 测试及 Swift 凭据状态模型覆盖）；VNC 输入帧暂不含滚轮事件；SSH 隧道依赖系统 `known_hosts` 严格校验，未在 UI 内提供首次主机密钥确认流程，首次连接前需先信任 SSH 主机；VNC 会话保持单窗格（禁止分屏）；VNC 最终验证报告尚未创建。

- D30（路线图 H5）：VNC 最终验证报告与一键回归脚本：
  - 新增 `Scripts/validate-vnc.sh`：一键串行运行 H1 helper 验证、H2 真实 LibVNCServer 连接/认证/帧/输入/断线、H3 真实 sshd + 强制 SSH 隧道 + dockmoord RPC/二进制帧流端到端、Go `./internal/vnc ./internal/rpc` 竞态测试、Swift App 全量测试，最后执行 `codesign --verify --deep --strict build/Dockmoor.app`、无残留 helper/`vnc_test_server`/`dockmoor-vnc-ring-*` 临时目录检查，以及真实 `hosts.db` / `~/.ssh/known_hosts` SHA-256 未修改检查。
  - `Scripts/vnc_validation.py` 新增可选 `DOCKMOOR_VNC_MEMORY_REPORT=1` 采样：在 H3 端到端阶段点输出 `dockmoord` 与 `DockmoorVNCHelper` 的 RSS（baseline / first_frame / dirty_frame / after_close），不改变默认验证行为。
  - 新增 `Reports/VNC_VALIDATION.md`（H5）：记录验证对象/环境/helper 版本、真实 sshd + LibVNCServer 服务端与临时 HOME 隔离措施、H1–H4 验收矩阵、Go/Swift 质量门、320×200 单会话两次 RSS 采样（daemon 基线约 12.0–12.3 MiB → 首帧/脏块约 14.2–14.4 MiB → 关闭后约 14.0–14.1 MiB；helper 约 3.0 MiB）、已知限制与外部真实 VNC 主机人工验收清单。
  - 验证结果：`DOCKMOOR_VNC_MEMORY_REPORT=1 ./Scripts/validate-vnc.sh` 通过（H1/H2/H3 全链路、Go `/internal/vnc` `/internal/rpc` 竞态、Swift App 46 tests / 8 suites、签名与清理/数据隔离检查）；另行 `DOCKMOOR_VNC_MEMORY_REPORT=1 ./Scripts/validate-vnc-h3.sh` 第二次采样通过；`gofmt -l Core` 无输出、`go vet ./...`、`go test -count=1 ./...`、`go test -race -count=1 ./internal/vnc ./internal/rpc`、Linux/Windows 交叉编译通过；`validate-vnc-h2.sh`、`validate-vnc-helper.sh`、`validate-rdp-helper.sh`、`validate-rdp-session.sh`、`validate-telnet-g3.sh` 回归通过。
  - 限制：H5 自动化端到端仍为本机 loopback 真实 sshd + LibVNCServer 测试服务器（320×200，无认证），未连接外部真实 VNC 主机；真实 daemon 的 VNCAuth/Keychain hostId 路径未直接 UI 端到端；未做 GUI 点击级自动化；RSS 仅为两次单会话短时点采样（非长时/大画面/并发基准）；外部真实 VNC 主机与 GUI 人工验收待执行，VNC 输入暂不含滚轮，SSH 首次主机密钥确认未整合，VNC 仍为单窗格。

- D31（阶段 I1）：Go 内核稳定性/安全基线审计与 IPC 加固（报告见 `Reports/SECURITY_STABILITY_AUDIT.md`）：
  - RPC 控制连接响应写超时：`Core/internal/rpc/server.go` 新增 `writeControlResponse`，写前设置 `controlWriteTimeout = 5s`，写完或失败后清除写截止时间；正常响应与 `CodeMessageTooLarge` 错误响应统一走该路径，避免对端不读取大响应时服务端 goroutine 永久阻塞。
  - IPC 并发连接上限：`Server` 新增 `defaultMaxConnections = 128`，`trackConn` 达到上限时记录日志并关闭新连接，连接退出后释放名额；握手、流连接与关闭清理语义不变。
  - Keychain 内存卫生：`Core/internal/credentials/keychain_darwin.go` 的 `Set` 改用可清零字节切片拼装 stdin 并 `defer clearBytes`，消除不可清零的 `secret + "\n" + secret + "\n"` 临时字符串；`run` 改为接收 `[]byte`，在失败、超时、输出溢出与非零退出路径通过 `limitedBuffer.clear()` 清零 stdout 缓冲。
  - 安全基线核验：复核 Unix socket 路径/0600/对端 UID/握手前限制/1 MiB 消息上限/5s 首字节超时、Keychain stdin 无 argv/env 泄漏、SSH askpass 与 RDP/VNC helper fd 3 secret、helper 最小环境与帧环 0600 所有权校验、VNC 强制 SSH 隧道及 `StrictHostKeyChecking=yes`、数据目录 0700/文件 0600；确认 Swift 仍仅用 SwiftUI + AppKit 且在无 SwiftUIMacros 的 CLT 工具链编译通过。
  - 新增测试：`Core/internal/rpc/server_hardening_test.go`（`TestWriteControlResponseSetsAndClearsDeadline`、`TestWriteControlResponseClearsDeadlineOnError`、`TestTrackConnEnforcesLimit`、`TestNewServerSetsDefaultConnectionLimit`、`TestServerRejectsConnectionsOverLimit`）；`Core/internal/credentials/keychain_darwin_test.go` 新增 `TestKeychainStoreErrorsClearSecretStdout`、`TestLimitedBufferClear`。
  - 新增 `Scripts/validate-core-hardening.sh`：串行执行 `gofmt` 检查、`go vet ./...`、`internal/rpc` / `internal/credentials` / `internal/platform` / `internal/security` 单测、`internal/rpc` 竞态测试、Linux/Windows `dockmoord` 交叉编译。
  - 验证结果：`./Scripts/validate-core-hardening.sh` 通过；`cd Core && go test -count=1 ./...` 全部通过；`./Scripts/build-mac.sh` 重新打包签名通过（helper 自检正常）；`cd App && swift test` 46 tests / 8 suites 通过；`./Scripts/validate-vnc-h3.sh` 真实 sshd + LibVNCServer 端到端回归通过。
  - 残余风险：IPC 同 UID 信任边界；Go 字符串/JSON 请求体/第三方库内部内存无法保证清零；`credential.set` 仍经 0600 Unix socket 的 JSON-RPC 传输；应用数据目录未额外拒绝父路径符号链接；长时/并发 soak、fd/goroutine/RSS 曲线与 I4 完整安全审计待后续阶段 I 项。

- D32（阶段 I2）：IPC 首消息超时与 Go 内核会话 soak / 资源回收验证（报告见 `Reports/SOAK_VALIDATION.md`）：
  - IPC 首消息超时：`Core/internal/rpc/server.go` 新增 `defaultFirstMessageTimeout = 10s`；控制连接首个非空 JSON-RPC 请求、流连接首帧 `FrameAttach` 必须在 10s 内到达，收到后清除读截止时间，已握手连接与已 Attach 流可正常长时间空闲。与 I1 的 128 连接上限配合，半开连接不会长期占用连接名额。
  - 新增测试（`Core/internal/rpc/server_hardening_test.go`）：`TestControlConnectionFirstMessageTimeout`（只发 `{` 不换行）、`TestStreamConnectionFirstMessageTimeout`（只发流魔数 `0x00`）、`TestHandshakedConnectionSurvivesFirstMessageTimeout`（握手后空闲超过首消息超时仍可 `ping`）。
  - 新增 `Scripts/soak_core.py` + `Scripts/validate-core-soak.sh`：临时 HOME 启动当前源码构建的 `dockmoord`，执行 200 次 8 线程控制连接握手/ping/关闭、30 轮串行本地 PTY 会话（创建/命令/关闭/Exit 帧）、8 路并发本地 PTY × 64 KiB 输出、4 条半开 IPC 连接（控制半行与流半帧）回收；`ps` 采样 RSS、`/usr/sbin/lsof` 采样 fd，结束时校验 daemon 退出码 0 与真实 `hosts.db` / `~/.ssh/known_hosts` 未修改。
  - 两次连续 soak 结果：Run1 基线 RSS 12.4 MiB / fd 14 → 控制连接后 18.0 / 14 → 串行 30 轮 18.2 / 14 → 并发 8×64 KiB 后 19.5 / 14 → 半开连接回收后 19.5 / 14 → 最终 19.5 / 14（峰值增长 7.2 MiB，fd 增长 0）；Run2 基线 12.3 / 14 → 17.9 / 14 → 18.1 / 14 → 19.4 / 14 → 19.5 / 14 → 19.5 / 14（峰值增长 7.2 MiB，fd 增长 0）；半开连接均在约 10.00s 首消息超时后关闭。
  - 延迟：串行创建 p50 2.5–2.6 ms、命令 p50 33.1–34.4 ms；并发 8×64 KiB 总耗时 0.14–0.18s；阈值 fd 增长 ≤8、RSS 峰值增长 ≤64 MiB 均通过。
  - 回归验证：`./Scripts/validate-core-soak.sh` 两次通过；`./Scripts/validate-core-hardening.sh` 通过；`cd Core && go test -count=1 ./...` 通过；`./Scripts/build-mac.sh` 重新打包签名通过；`cd App && swift test` 46 tests / 8 suites 通过；`./Scripts/validate-vnc-h3.sh` 真实 sshd + LibVNCServer 端到端回归通过。
  - 限制：默认负载为短时 soak（非数小时）；会话压测为本地 PTY，未覆盖 SSH/RDP/VNC/SFTP/端口转发的外部主机长时并发；未从外部采集 goroutine 数（以 fd、RSS、连接回收与关闭行为间接验证）；半开连接固定 10s 超时，首消息完成后允许无限空闲。

- D33（阶段 I3）：dockmoord 信号/RPC 退出、活跃会话回收与陈旧 socket 重启验证（报告见 `Reports/LIFECYCLE_VALIDATION.md`）：
  - `Manager.CloseAll` 等待子进程退出：`Core/internal/session/session.go` 新增 `closeAllExitTimeout = 2s` 与 `waitExitUntil`；先向全部会话发送终止/取消，再在总时限内等待 PTY/SSH/串口/Telnet 会话的 `exitCh` 关闭，确保 `waitLoop` 回收子进程且 `onFinish`（如 ControlMaster 租约清理）完成后才返回；RDP/VNC 仍由各自 `Session.Close()` 清理 helper/隧道资源。
  - 测试更新：`Core/internal/session/session_test.go` 的 `TestCloseAll` 在 `CloseAll` 返回后立即断言两个本地会话 `exitCh` 已关闭。
  - 新增 `Scripts/lifecycle_core.py` + `Scripts/validate-core-lifecycle.sh`：临时 HOME 启动真实 `dockmoord`，创建 3 个本地 PTY 会话运行前台 `sleep 300`、Attach 流并额外打开 2 条半开 IPC 连接；分别覆盖 SIGTERM、SIGINT、RPC `shutdown`、SIGKILL 四种退出场景，断言退出码（0 / 0 / 0 / -9）、跟踪的 shell 与 sleep 子进程 5s 内全部消失、日志标记正确；每种场景结束后在同一 HOME 重新启动 daemon 验证陈旧 socket 被清理且 `ping`/`shutdown` 正常。
  - 验证结果：`./Scripts/validate-core-lifecycle.sh` 连续 2 次全部通过；`./Scripts/validate-core-hardening.sh` 通过；`cd Core && go test -count=1 ./...` 全部通过；`./Scripts/build-mac.sh` 重新打包签名通过；`cd App && swift test` 46 tests / 8 suites 通过；`./Scripts/validate-vnc-h3.sh` 与 `./Scripts/validate-telnet-g3.sh` 真实端到端回归通过（telnet 场景 daemon 退出码 0）。
  - 限制：SIGKILL 后 daemon 无法执行清理，前台 shell/sleep 依赖内核关闭 PTY 主端与 SIGHUP 语义，自行 `setsid` 或忽略 SIGHUP 的后代可能残留；`CloseAll` 总等待上限 2s；本阶段退出场景聚焦本地 PTY + 半开 IPC，RDP/VNC helper 信号退出未并入该脚本。

- D34（阶段 I4）：Dockmoor 安全审计（报告见 `Reports/SECURITY_AUDIT.md`）：
  - 文件系统边界加固：`Core/internal/platform/platform.go` 的 `EnsurePrivateDir` 在 `MkdirAll` 后用 `os.Lstat` 拒绝最终路径为符号链接/非目录再 chmod 0700；`EnsurePrivateFile` 在打开前后两次 Lstat 拒绝符号链接/非普通文件再 chmod 0600，避免跟随链接修改目标权限。新增 `TestEnsurePrivateDirRejectsSymlink`、`TestEnsurePrivateFileRejectsSymlink`、`TestEnsurePrivateFileRejectsDirectory`。
  - 新增 `Scripts/audit-security.py`：静态扫描 8 项约束（Swift UI 禁用框架/宏、SwiftPM 仅 SwiftTerm、Go 生产代码无 `sh/bash/zsh -c`、`exec.Command` 附近无凭据变量、平台 0700/0600 常量、平台 Lstat 符号链接拒绝、Go 模块无禁用框架、helper C 无 `system/popen/exec*`）；扫描范围 50 个 Swift 源文件、87 个 Go 生产源文件、6 个 helper `.c/.h` 文件。
  - 新增 `Scripts/validate-security-audit.sh`：静态扫描 + `platform/rpc/credentials/security/ssh/forward/vnc/rdp/storage/sftp` 单测 + `platform/rpc/credentials/ssh/security` 竞态测试。
  - 安全控制审计覆盖 IPC 认证/帧解析、Keychain/askpass/helper 凭据注入与脱敏、进程执行边界、SSH/转发/SFTP 参数校验、文件权限与符号链接、VNC 强制 SSH 隧道、RDP 证书确认/禁用旧式安全、Telnet 默认关闭+显式确认、UI/依赖约束；残余风险记录同 UID 信任边界、Go/第三方库内存清零、Lstat 非原子 TOCTOU、第三方依赖、缺少 fuzz harness、SIGKILL 后代依赖 PTY/SIGHUP 与外部主机人工验收。
  - 验证结果：`./Scripts/validate-security-audit.sh` 通过；`./Scripts/validate-core-hardening.sh` 通过；`cd Core && go test -count=1 ./...` 全部通过；`./Scripts/validate-core-lifecycle.sh` 通过；`./Scripts/validate-vnc-h3.sh` 真实端到端回归通过；`./Scripts/build-mac.sh` 重新打包签名通过；`cd App && swift test` 46 tests / 8 suites 通过。

- D35（阶段 I5）：解析器 Go fuzz harness 与短时模糊测试门槛（报告见 `Reports/FUZZ_VALIDATION.md`）：
  - `Core/internal/rpc/server.go`：把 `handleLine` 开头的 JSON-RPC 2.0 信封校验抽取为纯函数 `parseControlRequest`，保留原有错误码、错误文案与 `id` 回传行为，供 fuzz 直接覆盖控制连接最外层不可信输入。
  - 新增 fuzz 目标：`Core/internal/rpc/fuzz_test.go` 的 `FuzzReadFrame`、`FuzzParseControlRequest`、`FuzzDecodeVNCBegin`、`FuzzDecodeRDPBegin`；`Core/internal/vnc/fuzz_test.go` 与 `Core/internal/rdp/fuzz_test.go` 各一个 `FuzzValidateRingHeader`。断言覆盖 256 KiB 帧载荷上限、JSON-RPC 信封必备字段与错误码、VNC/RDP 帧尺寸/脏矩形/总字节校验，以及帧环头 magic/版本/几何/偏移/flags 一致性。
  - 新增 `Scripts/validate-fuzz.sh`：`gofmt` + `go vet` 后以默认 `3s`/目标（可用 `DOCKMOOR_FUZZ_TIME` 调整）运行 6 个 fuzz 目标，最后跑 `internal/rpc`、`internal/vnc`、`internal/rdp` 种子语料回归。
  - 实测（默认 3s、8 workers）：6 个目标合计约 83.8 万次执行（`FuzzReadFrame` 71,356、`FuzzParseControlRequest` 70,448、`FuzzDecodeVNCBegin` 40,296、`FuzzDecodeRDPBegin` 32,400、VNC/RDP `FuzzValidateRingHeader` 275,386 / 347,772），全部 PASS，无 panic/越界/非法接受。
  - 验证结果：`./Scripts/validate-fuzz.sh` 通过；`./Scripts/validate-core-hardening.sh` 通过；`./Scripts/validate-security-audit.sh` 通过；`cd Core && go test -count=1 ./...` 全部通过；`cd Core && go test -race -count=1 ./internal/rpc ./internal/vnc ./internal/rdp` 通过；`./Scripts/build-mac.sh` 重新打包签名通过；`cd App && swift test` 46 tests / 8 suites 通过。
  - 限制：默认仅 3s 短时门槛，不等价于长时间 fuzz 或形式化证明；帧环 fuzz 只变异头部字节，不驱动 helper 映射文件与并发槽位状态机；RPC 流未模拟慢速/分片 reader（读超时由 I2 覆盖）。

- D36（阶段 I6）：私有目录/文件同 UID TOCTOU 加固（报告见 `Reports/FILESYSTEM_HARDENING.md`）：
  - `Core/internal/platform/platform.go`：`EnsurePrivateDir` 最终权限收紧改经 `chmodPrivateDirNoFollow`；`EnsurePrivateFile` 前置 `checkPrivateFileTarget` 后改经 `writePrivateFileNoFollow`，不再对路径直接 `os.Chmod`。
  - 新增 `Core/internal/platform/file_unix.go`（`!windows`）：私有文件以 `O_CREAT|O_WRONLY|O_NOFOLLOW|O_CLOEXEC|O_NONBLOCK` 打开，`ELOOP` 明确拒绝，同一 fd 上 `Fstat` 校验普通文件并 `Fchmod(0600)`；目录以 `O_RDONLY|O_DIRECTORY|O_NOFOLLOW|O_CLOEXEC` 打开，同一 fd 上 `Fstat` 校验目录并 `Fchmod(0700)`。新增 `file_windows.go` 保持原有路径级回退。
  - 新增 `Core/internal/platform/file_unix_test.go` 5 个测试：`O_NOFOLLOW` 拒绝文件/目录符号链接且目标权限不变、文件保留内容并收紧到 0600、目录被拒绝、目录收紧到 0700。
  - `Scripts/audit-security.py`：新增 Unix `O_NOFOLLOW`/`Fstat`/`Fchmod`/`O_NONBLOCK` 静态检查，静态约束由 8 项增至 9 项。
  - 验证结果：`go test ./internal/platform` 与竞态通过；`./Scripts/validate-security-audit.sh` 通过（9 项静态检查）；`./Scripts/validate-core-hardening.sh` 通过（含 Linux/Windows 交叉编译）；`cd Core && go test -count=1 ./...` 全部通过；`./Scripts/build-mac.sh` 打包签名与 helper 自检通过；`cd App && swift test` 46 tests / 8 suites 通过。
  - 限制：父目录链未做逐级 `openat` 遍历（系统路径可能含合法 `/var → /private/var` 类链接）；Windows 分支仍是路径级检查与 `os.Chmod`；不改变同 UID IPC 信任边界。

- D37（阶段 I7）：真实 OpenSSH 全栈 soak 验证（报告见 `Reports/FULLSTACK_SOAK_VALIDATION.md`）：
  - 新增 `Scripts/fullstack_soak.py`：每轮并行 4×8 次控制连接握手/ping/关闭，串行执行真实 SSH shell 会话（命令 marker + Exit(0)）、真实 SFTP 上传/下载（约 100 KiB，逐字节比对并远端删除）、本地端口转发（经转发访问本机 TCP banner 服务并取消）；采样 daemon RSS/fd 并检查阈值（fd ≤8、最终 RSS ≤64 MiB、峰值 ≤128 MiB），关闭后等待残留 ssh/sftp 进程退出。
  - 新增 `Scripts/validate-core-fullstack-soak.sh`：临时 HOME 启动本机 sshd（仅 127.0.0.1、预置 known_hosts 与 sftp subsystem）和当前源码构建的 `dockmoord`，结束后校验 daemon 退出码 0、真实 `hosts.db` 与 `~/.ssh/known_hosts` 哈希不变、无残留进程；轮数可用 `DOCKMOOR_FULLSTACK_ROUNDS` 调整（默认 6）。
  - 实测连续 2 次默认 6 轮：fd 始终 14（增长 0），RSS 基线 12.3/12.4 MiB → 关闭前 19.4/19.2 MiB（增长 7.2/6.9 MiB，峰值同值），中位耗时 SSH 366/360ms、SFTP 117/116ms、转发 59/57ms；daemon 退出码 0、无残留 ssh/sftp、真实 hosts.db/known_hosts 未修改。
  - 限制：SFTP 仅约 100 KiB 单文件、转发单连接、SSH 短命令；6 轮为短时门槛，未覆盖外部真实主机/广域网与小时级 soak，未采样 daemon goroutine 数。

- D38（阶段 I8）：SFTP 本地文件 O_NOFOLLOW 加固（报告见 `Reports/SFTP_LOCAL_HARDENING.md`）：
  - `Core/internal/platform` 新增 `OpenPrivateFileNoFollow(path, flag, perm)`：Unix 上 `os.OpenFile(..., flag|unix.O_NOFOLLOW)`，同一 fd `Fstat` 校验普通文件；写打开时 `file.Chmod(perm)` 收紧到 0600，只读打开不改源文件权限；Windows 回退为路径打开 + fd 校验。
  - `Core/internal/sftp/transfer.go` 与 `resume.go` 接入：下载续传 `.part` 匹配/新建、断点元数据读（fd `Stat` + `io.LimitReader` 4096+1）写（`O_TRUNC`）、上传源文件只读打开均改用 `platform.OpenPrivateFileNoFollow`。
  - 新增测试：`file_unix_test.go` 3 个（拒绝读写符号链接且目标权限不变、只读保持 0644、新建/写打开收紧 0600 并保留内容）；`resume_test.go` 的 `TestDownloadResumeMetaRejectsSymlink`（符号链接 `.meta` 不可读写、目标内容与权限不变）。
  - `Scripts/audit-security.py` 新增第 10 项静态检查，确认 SFTP 本地文件均走封装且无残留原始 `os.OpenFile(partPath/metaPath)`/`os.Open(localPath)`。
  - 验证结果：`go test ./internal/platform ./internal/sftp` 与相关竞态通过；`./Scripts/validate-security-audit.sh` 通过（10 项）；`./Scripts/validate-core-hardening.sh` 通过（含 Linux/Windows 交叉编译）；`go test -count=1 ./...` 全部通过；`validate-core-fullstack-soak.sh`（2 轮）真实 SFTP 传输通过；`build-mac.sh` 与 `swift test` 46 tests / 8 suites 通过。
  - 限制：父目录链未逐级 `openat`；Windows 分支为路径级打开 + fd 校验；远端 SFTP 服务端行为不在控制范围。

- D39（阶段 I9）：VNC/RDP helper 控制协议解析抽取与 fuzz 扩展（报告见 `Reports/HELPER_PROTOCOL_FUZZ.md`）：
  - `Core/internal/vnc/helper.go`、`Core/internal/rdp/helper.go`：将握手 hello 与命令回复解析校验抽取为纯函数 `parseHelperHello(line, expectedPID)` 与 `parseHelperReply(line, id, expectedType)`，保留原有错误文案、错误类型与校验顺序；`handshakeLocked`/`readReplyLocked` 改为调用。
  - `Core/internal/vnc/fuzz_test.go`、`Core/internal/rdp/fuzz_test.go`：各新增 `FuzzParseHelperHello`、`FuzzParseHelperReply`，断言协议版本、版本字段、PID、回复类型/id/ok；任意输入不 panic。
  - `Scripts/validate-fuzz.sh`：fuzz 目标从 6 个扩至 10 个（+ vnc/rdp helper hello/reply 4 个）。
  - 实测（默认 3s/目标）：10 个目标合计约 215.1 万次执行，全部 PASS；新增 helper 4 个目标合计约 123.1 万次（222/238/206/253 个 interesting），无 panic/非法接受。
  - 验证结果：`./Scripts/validate-fuzz.sh` 通过；`./Scripts/validate-security-audit.sh` 通过（10 项）；`cd Core && go test -count=1 ./...` 全部通过；`go test -race ./internal/vnc ./internal/rdp` 通过；`./Scripts/build-mac.sh` 与 `swift test`（46 tests / 8 suites）通过。
  - 限制：仍为 3s 短时门槛；helper stdout 行长度/超时/进程退出由原有测试覆盖，helper C 内部解析不在本次范围。

- D40（阶段 I10）：VNC/RDP 输入帧解码抽取与 fuzz 扩展（报告见 `Reports/INPUT_FRAME_FUZZ.md`）：
  - `Core/internal/rpc/vnc_frame.go`、`rdp_frame.go`：将 `dispatchVNCInput` / `dispatchRDPInput` 的 8 字节负载解析校验抽取为 `decodeVNCInput` / `decodeRDPInput`（保留长度、保留字节、未知事件类型、鼠标动作码等校验；nil 会话优先检查保持在 dispatch 中），dispatch 改为调用后分发。
  - `Core/internal/rpc/fuzz_test.go`：新增 `FuzzDecodeVNCInput`、`FuzzDecodeRDPInput` 两个目标，覆盖固定 8 字节、已知事件类型、指针/鼠标坐标范围与任意输入不 panic；首次 fuzz 捕获的 buttonMask 输入经核对属于上层 `SendPointer` 校验范围，已修正 fuzz 断言以保持原产品语义。
  - `Scripts/validate-fuzz.sh`：fuzz 目标从 10 个扩至 12 个。
  - 实测（默认 3s/目标）：12 个目标合计约 270.6 万次执行，全部 PASS；新增输入帧目标 6,795 / 7,623 次，无 panic/非法接受。
  - 验证结果：`./Scripts/validate-fuzz.sh` 通过；`./Scripts/validate-security-audit.sh` 通过（10 项）；`cd Core && go test -count=1 ./...` 全部通过；`go test -race ./internal/rpc` 通过；`./Scripts/build-mac.sh` 与 `swift test`（46 tests / 8 suites）通过。
  - 限制：仅覆盖 Go 侧输入帧解码，不含 Swift 编码与 helper 最终协议编码；短时门槛不等价长时间 fuzz。

- D41（阶段 I11）：更长全栈 soak（20 轮 × 1 MiB SFTP）与 OpenSSH 10.6 主机密钥预检惩罚修复（报告见 `Reports/LONG_SOAK_VALIDATION.md`）：
  - 扩展 `Scripts/fullstack_soak.py` 支持 `DOCKMOOR_FULLSTACK_SFTP_BYTES`（默认 100 KiB），20 轮 × 1 MiB SFTP 复现第 19/20 轮 SSH 会话创建失败；经 DEBUG2 sshd 日志定位为 `VerifyHostKey` 每次 `PreferredAuthentications=none` 预检与测试脚本 `ssh-keyscan` 触发 OpenSSH 10.6p1 `PerSourcePenalties` 源地址惩罚累积，约 18 轮后新连接被丢弃。
  - `Core/internal/ssh/resolver.go`、`hostkey.go`：`Resolver` 增加互斥保护的预检成功缓存（TTL 5 分钟，键含目标/用户/端口/配置路径与 mtime/size），`VerifyHostKey` 未过期命中时跳过重复未认证探测，仅在成功匹配或用户接受后写入；真实会话仍以 `StrictHostKeyChecking=yes` 二次硬校验，未知主机提示、指纹变更 `ErrHostKeyChanged`、拒绝与取消语义不变。
  - `Core/internal/ssh/hostkey_test.go`：新增 `TestVerifyHostKeyRepeatedSkipsProbeAndExpires`（重复调用仅探测 1 次、TTL 过期重探、不同目标独立）。
  - `Scripts/validate-core-fullstack-soak.sh`：`known_hosts` 改由本地生成的主机公钥直接构造，去掉 `ssh-keyscan`；就绪检查改用 `lsof` 监听端口，避免探测连接本身触发惩罚。
  - 实测：20 轮 × 1 MiB SFTP 通过，fd 14 全程不变，RSS 12.3 → 20.5 MiB（+8.2 MiB），SSH/SFTP/转发中位 201/115/56ms，daemon 退出码 0、无残留进程、真实 hosts.db/known_hosts 未修改；`go test ./...`、`go test -race ./internal/ssh ./internal/session`、`validate-security-audit.sh`、`validate-core-hardening.sh`、`build-mac.sh`、`swift test` 46 tests / 8 suites 全部通过。
  - 限制：本机回环短时扩展 soak，非小时级或外部主机/广域网 soak；缓存不跨 daemon 重启。

- D42（阶段 I12）：SSH 认证管线统一——SFTP / 独立端口转发支持保存密码（报告见 `Reports/SSH_AUTH_UNIFICATION.md`）：
  - `Core/internal/ssh/session.go`：新增 `Resolver.PrepareAskpass(secret)`，复用密码校验、askpass 可执行校验与既有匿名管道（预写 `<secret>\n` 后关写端），返回最小 askpass 环境、fd 3 读端与 cleanup；空密码返回非交互环境且不设 `SSH_ASKPASS`。
  - `Core/internal/sftp/sftp.go`：`OpenOptions` 新增内存字段 `Secret`；独立进程模式有密码时走 `PrepareAskpass`（`cmd.ExtraFiles` + askpass env），standalone 参数改为 `BatchMode=no` + `NumberOfPasswordPrompts=1`；无密码仍 `BatchMode=yes`；ControlMaster 复用模式忽略 Secret、行为不变。
  - `Core/internal/forward/forward.go`：新增 `CreateOptions{Secret}` 与 `CreateWithOptions`；优先 mux 转发不变，回退独立 `ssh -N` 时有密码走 `PrepareAskpass` 与 `BatchMode=no` + `NumberOfPasswordPrompts=1`，无密码仍 `BatchMode=yes`。
  - `Core/internal/rpc/sftp_protocol.go`、`forward_protocol.go`、`server.go`、`sftp.go`、`forward.go`：`sftp.open` / `forward.create` 新增可选 `hostId`；`savedHostSecret` 从 Keychain 读取（未保存回落空，读取失败 `-32060`，负值 `-32602`，`ssh.ErrInvalidSecret` 映射参数错误）；密码不经过 RPC、argv、env、SQLite、日志或会话/转发状态。
  - Swift：`RPCClient` / `CoreService` 的 `openSFTP` / `createForward` 可选 `hostId`（>0 才编码）；`SFTPConnectDraft` / `PortForwardDraft` 记录来源 `hostID`，`apply(host:)` 设置，手动改动目标/用户名/端口（`didSet`）清除；`SFTPPrefill` / `PortForwardPrefill` 从当前主机带入。
  - 测试：`ssh` 新增 `TestPrepareAskpassEnvironmentAndFD3`；`sftp` 新增 `TestSFTPAskpassArgsAndSavedSecretInjection`；`forward` 新增 `TestManagerIndependentProcessUsesSavedSecretAskpass`；`rpc` 新增 `TestSFTPAndForwardRPCUseSavedCredentialAskpass`（含 fd 3、argv/env/错误无密码、`-32060`/`-32602`）。
  - 验证结果：`go test -count=1 ./...`、`go test -race ./internal/sftp ./internal/forward ./internal/session ./internal/ssh`、`validate-security-audit.sh`（10 项）、`validate-core-fullstack-soak.sh`（6 轮：fd 14 不变，RSS 12.2→19.5 MiB，SSH/SFTP/转发中位 205/114/56ms）、`build-mac.sh`、`swift test`（46 tests / 8 suites）全部通过。
  - 限制：`sftp.open` / `forward.create` 尚无内联首次主机密钥确认，首次连接仍需先经 SSH 会话信任 known_hosts；VNC 隧道仍未传 hostId，需复用 ControlMaster 或密钥/agent + 已信任主机；一个主机仍共享一个 Keychain 密码（I13/D43 已拆分为按用途凭据并接入 VNC 隧道独立 SSH 凭据）。

- D43（阶段 I13）：按用途隔离 Keychain 凭据与 VNC 隧道独立认证（报告见 `Reports/CREDENTIAL_PURPOSES.md`）：
  - `Core/internal/credentials/credentials.go`：新增 `HostPurpose`（`ssh`/`rdp`/`vnc`）、`ParseHostPurpose`、`HostAccountFor(hostID, purpose)`（`host:<id>:<purpose>`）与 `HostAccounts`（三用途 + 旧版通用账户）；`HostAccount(hostID)` 保留为旧版 `host:<id>` 兼容回退。
  - JSON-RPC：`credential.status/set/delete` 新增可选 `purpose`（空默认 `ssh`）；`status` 返回 `{configured, purpose, legacy}`，优先用途独立账户，不存在时只读回退旧版 `host:<id>`；`set` 只写用途独立账户；`delete` 删除用途独立账户，若该用途仅靠旧版回退则同时删除旧版账户；非法用途 `-32602`；`host.delete` 清理四个账户。
  - `Core/internal/rpc/server.go`：`savedHostSecret(hostID, purpose)` 统一按用途取密（独立账户优先、旧版回退）；SSH/SFTP/端口转发使用 `ssh`，RDP 使用 `rdp`，VNC helper 使用 `vnc`，VNC SSH 隧道使用 `ssh` 用途密码并分别传给 `CreateVNCWithSecrets`。
  - `Core/internal/vnc/tunnel.go`、`session.go`、`Core/internal/session/session.go`：新增可选 `SecretTunnelOpener.OpenWithSecret`，`SSHTunnelOpener` 通过 `forward.CreateWithOptions` 在独立 ssh 进程回退时注入 SSH 隧道密码，复用 ControlMaster 时忽略；`SessionOptions.TunnelSecret` 与 VNC `Password` 分离并在启动后清零；非 secret opener 遇到隧道密码显式失败；`Manager.CreateVNCWithSecrets` 支持双密码，旧 `CreateVNC` 保持兼容。
  - Swift：`RPCCredentialStatus` 增 `purpose`/`legacy`；`RPCClient` / `CoreService` 凭据方法增加 `purpose`；`HostEditorDraft` 记录 `credentialPurpose`/`credentialLegacyFallback`，`HostEditorView` 新增 SSH/RDP/VNC 分段选择与用途说明，切换时清空未保存输入并重查状态，旧版回退时提示重新保存；`saveEditor` 按用途写入/删除；`prepareVNCSheet` 查询 `vnc` 用途；VNC 连接说明明确 VNC 与 SSH 隧道凭据隔离。
  - 测试：`credentials` 新增用途账户/解析测试；`rpc/credential_test.go` 新增 `TestCredentialRPCPurposeIsolationAndLegacyFallback` 并更新默认用途与主机删除清理断言；`rpc/vnc_frame_test.go` fake 隧道支持 `OpenWithSecret` 并断言 SSH/VNC 用途密码分离；`vnc/session_test.go` 新增 `TestVNCSessionRejectsTunnelSecretWithoutSupport` 与 `TestVNCSessionPassesTunnelSecretSeparately`；`validate-vnc-h3.sh` 纳入新测试。
  - 验证结果：`gofmt -l .` 无输出、`go vet ./...`、`go test -count=1 ./...`、`go test -race ./internal/credentials ./internal/rpc ./internal/vnc ./internal/session ./internal/sftp ./internal/forward`、`validate-security-audit.sh`（10 项）、`validate-core-fullstack-soak.sh`（6 轮，SSH/SFTP/转发中位 201/114/55ms，fd 不变，RSS 12.3→19.6 MiB）、`build-mac.sh`、`swift build`、`swift test`、`validate-vnc-h3.sh`（真实 sshd + LibVNCServer 端到端）均通过。
  - 限制：旧版 `host:<id>` 通用密码仍会在用途无独立密码时回退使用，删除仅靠回退的用途会同时删除旧版账户；主机数据模型仍只有单一 hostname/port/username，RDP domain、VNC remote target、多协议独立端口/用户名/凭据账号尚未持久化（I14/D44 已补齐 RDP 端口/用户名/域、VNC 远端目标与收藏/最近使用持久化）；SFTP/端口转发/VNC 隧道仍无内联异步首次主机密钥确认；未做 Swift UI 点击级人工验收。

- D44（阶段 I14）：主机数据模型多协议配置持久化与收藏/最近使用（报告见 `Reports/HOST_PROTOCOL_PROFILES.md`）：
  - `Core/internal/storage/storage.go`、`types.go`、`validate.go`、`hosts.go`：schema 升至 v4，迁移 `host_protocol_profiles` 为 `hosts` 新增 `rdp_port`（默认 3389）、`rdp_username`、`rdp_domain`、`vnc_remote_host`（默认 `127.0.0.1`）、`vnc_remote_port`（默认 5900）、`favorite`、`last_used_at`，并用 `port<>22` 的历史规则回填 `rdp_port`；`Host`/`HostInput` 增加对应字段；校验端口范围、空白/控制字符与 VNC 远端主机禁止 `-` 开头；新增 `Store.MarkHostUsed`；`host.list` 排序支持 `favorite`/`lastUsedAt`。
  - JSON-RPC：`host.create` / `host.update` 支持 `rdpPort/rdpUsername/rdpDomain/vncRemoteHost/vncRemotePort/favorite`；新增 `host.markUsed {id}` 返回完整主机；`host.get/list` 返回新字段；仍不含凭据。
  - Swift：`RPCHost` 宽容解码新字段（旧 JSON 回落默认）；`RPCClient` / `CoreService` 扩展主机读写并新增 `markHostUsed`；`HostEditorDraft`/`HostEditorView` 新增“协议配置（RDP / VNC）”区域（RDP 端口/用户名/域、VNC 远端 host/port、收藏复选框）与保存校验；`HostSortField` 增加收藏/最近使用；`HostRowView` 显示收藏星标与协议摘要；`openRDP` 使用 `rdpPort`，`startRDP` 使用 `rdpUsername`（空回落 `username`）并传递 `rdpDomain`；`VNCConnectDraft.configure` 使用 `vncRemoteHost/vncRemotePort`；SSH/RDP/VNC 发起时调用 `host.markUsed`。
  - 测试：storage 新增协议默认/校验/更新、`MarkHostUsed`/排序、v3→v4 迁移保留旧主机与 RDP 端口回退测试；rpc 新增协议字段/markUsed/排序/非法参数测试；Swift 新增多协议字段解码与 VNC 默认目标测试。
  - 验证结果：`gofmt -l .` 无输出、`go vet ./...`、`go test -count=1 ./...`、`go test -race ./internal/storage ./internal/rpc ./internal/session ./internal/vnc`、`validate-security-audit.sh`（10 项）、`validate-core-fullstack-soak.sh`（6 轮，SSH/SFTP/转发中位 206/116/57ms，fd 不变，RSS 12.4→19.9 MiB）、`build-mac.sh`、`swift build`、`swift test`（38 tests/6 suites + 9 tests/2 suites，共 47 tests/8 suites）、`validate-vnc-h3.sh` 全部通过。
  - 限制：RDP domain/用户名尚未在真实外部 Windows 主机验证；VNC 仍无滚轮/剪贴板且 SSH 隧道目标复用主机 SSH 用户名/端口；串口/转发预设与 SFTP 偏好未纳入数据模型；最近使用排序需刷新列表；SFTP/端口转发/VNC 隧道仍无内联异步首次主机密钥确认（I15/D45 已补齐）；未做 Swift UI 图形化点击级验收。

- D45（阶段 I15）：SFTP / 端口转发 / VNC 隧道首次主机密钥异步确认（报告见 `Reports/HOST_KEY_PREFLIGHT.md`）：
  - Go 内核：`session.Manager` 新增 `BeginHostKeyCheck` / `HostKeyCheckStatus` 与内存预检任务（TTL 5 分钟、上限 64、`CloseAll` 取消清理），`PendingHostKey` 增加 `operation`/`jobId`，`prompterFor(owner)` 按 `ssh`/`vnc`/`sftp`/`forward`/job 统一路由；`sftp.OpenOptions`、`forward.CreateOptions`、`vnc.SessionOptions` 新增 `HostKeyPrompter`；新增 `vnc.HostKeyAwareTunnelOpener`，真实 `SSHTunnelOpener` 在建立隧道前调用 `Resolver.VerifyHostKey`（ControlMaster 复用跳过）。
  - JSON-RPC：新增 `ssh.hostKeyCheck` / `ssh.hostKeyCheckStatus`；新增错误码 `-32032`（需先预检）`-32033`（拒绝）`-32034`（变更）`-32035`（校验失败）`-32036`（任务不存在）；`sftp.open` / `forward.create` 注入非交互确认器，遇到首次确认立即返回 `-32032`，避免阻塞串行控制连接；`sshErrorResponse`/`sftpErrorResponse`/`forwardErrorResponse` 统一映射主机密钥错误。
  - Swift：`RPCProtocol` 增加 `RPCHostKeyCheckResult` 与 `RPCPendingHostKey.operation/jobId`；`RPCClient`/`CoreService` 增加预检与状态查询；新增 `HostKeyCheckSupport.swift`（`ensureHostKeyConfirmed` 统一启动/轮询/浮层流程与错误文案）；SFTP 连接表单、端口转发表单与 VNC `connecting` 窗格接入 `HostKeyPromptView`，等待确认时可取消并自动拒绝；`VNCFailureMessages` 增加拒绝/变更/超时中文映射。
  - 测试：Go 新增 `TestAsyncHostKeyCheckApproveRejectChangedAndValidation`、`TestCreateVNCWithSecretsRoutesHostKeyPromptToSession`、`TestSSHHostKeyCheckRPCPreflightAndEnforcement`、`TestVNCSessionPassesHostKeyPrompterToAwareTunnelOpener`，既有 RPC fake ssh 脚本补充已知主机探测分支；Swift 新增预检结果/旧 pending JSON 解码与 VNC 失败文案测试。
  - 验证结果：`gofmt -l Core` 无输出、`go vet ./...`、`go test -count=1 ./...`、关键包 `-race`、`validate-security-audit.sh`（10 项）、`validate-core-fullstack-soak.sh`（6 轮，SSH/SFTP/转发中位 203/116/57ms，fd 不变，RSS 12.3→19.5 MiB）、`validate-vnc-h3.sh`、`build-mac.sh`、`swift build`、`swift test`（48 tests / 8 suites：39/6 + 9/2）全部通过。
  - 限制：SFTP/端口转发的首次确认依赖客户端遵循“先 `ssh.hostKeyCheck` 再 `sftp.open`/`forward.create`”流程，直接调用阻塞 RPC 会得到 `-32032`；预检结果仅在内存保留 5 分钟；未做 Swift UI 图形化点击级验收与真实外部主机验收。

后续路线图：阶段 F 的 F5 已完成（真实 RDP 服务全链路验收与报告见 `Reports/RDP_VALIDATION.md`；F4 可选增强分屏/自动重试/失焦自动降分辨率与外部 Windows 主机人工验收仍待做）；阶段 G Telnet 的 G1（内核/RPC）、G2（Swift 显式启用警告与 Telnet 会话 UI/重连/错误提示）与 G3（真实 GNU telnetd 端到端、内存与稳定性验证，报告见 `Reports/TELNET_VALIDATION.md`）已完成；阶段 H VNC 的 H1（VNC helper 最小可执行程序、LibVNCClient 初始化、DKMV 共享内存帧环骨架、Go 握手/清理与打包签名）、H2（仅 127.0.0.1 的真实连接/认证、帧发布、键鼠输入、运行期断线检测与真实 RFB 测试服务器验证）、H3（强制 SSH 隧道、Go 内核 VNC 会话/RPC/二进制帧流、真实 sshd 端到端验证）、H4（Swift VNC RPC/UI 接入：连接表单、强制 SSH 隧道提示、VNC 标签/画面/键鼠输入、重连与状态提示）与 H5（一键回归脚本、H3 可选 RSS 采样、VNC 最终验证报告 `Reports/VNC_VALIDATION.md`）已完成，后续外部真实 VNC 主机人工验收与 VNC GUI 点击级人工验收尚未执行；阶段 I 的 I1（Go 内核稳定性/安全基线审计与 IPC 加固，报告见 `Reports/SECURITY_STABILITY_AUDIT.md`）、I2（IPC 首消息超时与短时 soak/资源回收验证，报告见 `Reports/SOAK_VALIDATION.md`）、I3（信号/RPC 退出、活跃会话回收与陈旧 socket 重启验证，报告见 `Reports/LIFECYCLE_VALIDATION.md`）与 I4（安全审计与私有目录/文件符号链接加固，报告见 `Reports/SECURITY_AUDIT.md`）与 I5（解析器 Go fuzz harness 与短时模糊测试门槛，报告见 `Reports/FUZZ_VALIDATION.md`）与 I6（私有目录/文件同 UID TOCTOU 的 Unix `O_NOFOLLOW`/fd `Fchmod` 加固，报告见 `Reports/FILESYSTEM_HARDENING.md`）与 I7（本地真实 OpenSSH 全栈 SSH/SFTP/端口转发/IPC soak，报告见 `Reports/FULLSTACK_SOAK_VALIDATION.md`）、I8（SFTP 本地文件 O_NOFOLLOW 加固，报告见 `Reports/SFTP_LOCAL_HARDENING.md`）、I9（VNC/RDP helper 控制协议解析 fuzz 扩展，报告见 `Reports/HELPER_PROTOCOL_FUZZ.md`）与 I10（VNC/RDP 输入帧解码抽取与 fuzz 扩展，报告见 `Reports/INPUT_FRAME_FUZZ.md`）、I11（20 轮 × 1 MiB SFTP 长时全栈 soak 与 OpenSSH 10.6 主机密钥预检惩罚修复，报告见 `Reports/LONG_SOAK_VALIDATION.md`）、I12（SSH 认证管线统一：SFTP/独立端口转发支持 hostId + Keychain askpass，报告见 `Reports/SSH_AUTH_UNIFICATION.md`）、I13（按用途隔离 Keychain 凭据 ssh/rdp/vnc + VNC 隧道独立 SSH 凭据，报告见 `Reports/CREDENTIAL_PURPOSES.md`）、I14（主机数据模型多协议配置：RDP 端口/用户名/域、VNC 远端目标、收藏/最近使用与 schema v4，报告见 `Reports/HOST_PROTOCOL_PROFILES.md`）与 I15（SFTP / 端口转发 / VNC 隧道首次主机密钥异步确认，报告见 `Reports/HOST_KEY_PREFLIGHT.md`）已完成；后续 GUI 收口 J1（GUI 全量走查与缺口清单，报告见 `Reports/GUI_GAP_AUDIT.md`）已完成，J2（主窗口信息架构与导航收口）已完成，J3（主机列表与统一连接入口，报告见 `Reports/GUI_HOST_LIST_CONNECTIONS.md`）已完成，J4（右侧面板与 SFTP/端口转发工作区，报告见 `Reports/GUI_RIGHT_PANEL_WORKSPACE.md`）已完成，J5（表单与状态组件统一，报告见 `Reports/GUI_FORMS_STATUS.md`）已完成，J6（视觉收口与 GUI 回归，报告见 `Reports/GUI_VISUAL_REGRESSION.md`）已完成，阶段 J（J1–J6）GUI 收口全部完成；再往后包括 RDP/VNC 基础体验、SFTP 高级操作、串口/转发预设、可分发打包、其他功能缺口和外部真实主机/GUI 人工验收。

## 目录结构（当前）

```
dockmoor/
├── README.md
├── Reports/
│   ├── RDP_VALIDATION.md       F5 RDP 真实服务全链路验证报告（验收矩阵、采样、限制与外部主机清单）
│   ├── TELNET_VALIDATION.md    G3 Telnet 真实 GNU telnetd 验证报告（验收矩阵、RSS/延迟采样、限制与外部主机清单）
│   ├── VNC_VALIDATION.md       H5 VNC 强制 SSH 隧道/helper/内核流/H4 Swift 验证报告（验收矩阵、RSS 采样、限制与外部主机清单）
│   ├── SECURITY_STABILITY_AUDIT.md  I1 Go 内核稳定性/安全基线审计报告（IPC 加固、已核验控制、残余风险）
│   ├── SOAK_VALIDATION.md      I2 Go 内核 IPC/本地会话短时 soak 与资源回收验证报告（fd/RSS 曲线、限制）
│   ├── LIFECYCLE_VALIDATION.md I3 dockmoord 信号/RPC 退出、活跃会话回收与陈旧 socket 重启验证报告
│   ├── SECURITY_AUDIT.md       I4 Dockmoor 安全审计报告（控制矩阵、符号链接加固、静态扫描、残余风险）
│   ├── FUZZ_VALIDATION.md      I5 RPC/帧环解析 fuzz 验证报告
│   ├── FILESYSTEM_HARDENING.md I6 私有目录/文件 O_NOFOLLOW 与 fd 级加固报告
│   ├── FULLSTACK_SOAK_VALIDATION.md I7 真实 OpenSSH 全栈 soak 验证报告
│   ├── SFTP_LOCAL_HARDENING.md I8 SFTP 本地文件 O_NOFOLLOW 加固报告
│   ├── HELPER_PROTOCOL_FUZZ.md I9 VNC/RDP helper 控制协议 fuzz 报告
│   ├── INPUT_FRAME_FUZZ.md     I10 VNC/RDP 输入帧解码 fuzz 报告
│   ├── LONG_SOAK_VALIDATION.md I11 20 轮 × 1 MiB SFTP 长时全栈 soak 与 OpenSSH 10.6 预检惩罚修复报告
│   ├── SSH_AUTH_UNIFICATION.md I12 SFTP/端口转发 hostId + Keychain askpass 认证管线统一报告
│   ├── CREDENTIAL_PURPOSES.md  I13 按用途隔离 Keychain 凭据与 VNC 隧道独立认证报告
│   ├── HOST_PROTOCOL_PROFILES.md I14 主机多协议配置持久化与收藏/最近使用报告
│   ├── HOST_KEY_PREFLIGHT.md   I15 SFTP/端口转发/VNC 隧道首次主机密钥异步确认报告
│   ├── GUI_GAP_AUDIT.md        J1 GUI 全量走查与缺口清单
│   ├── GUI_WORKSPACE_SHELL.md  J2 主窗口信息架构与导航收口
│   ├── GUI_HOST_LIST_CONNECTIONS.md J3 主机列表与统一连接入口
│   ├── GUI_RIGHT_PANEL_WORKSPACE.md J4 右侧面板与 SFTP/端口转发工作区
│   ├── GUI_FORMS_STATUS.md J5 表单与状态组件统一
│   └── GUI_VISUAL_REGRESSION.md J6 视觉收口与 GUI 回归
├── Scripts/
│   ├── build-mac.sh            一键构建 + 签名 build/Dockmoor.app（含 dockmoor-askpass、DockmoorRDPHelper）
│   ├── measure-memory.sh       统计 Dockmoor 相关进程 RSS / footprint
│   ├── validate-ssh.sh         C11 真实 SSH 阶段验证（临时 sshd + 临时 HOME + dockmoord）
│   ├── ssh_validation.py       validate-ssh.sh 的 RPC/终端帧测试与内存/延迟采样
│   ├── validate-serial.sh      E3 串口阶段验证（临时 HOME + pty 模拟串口 + dockmoord）
│   ├── serial_validation.py    validate-serial.sh 的断开/重开/内存报告测试
│   ├── validate-telnet.sh      G1 Telnet 内核/RPC 真实验证（临时 HOME + 本地 Telnet 模拟服务端）
│   ├── telnet_validation.py    validate-telnet.sh 的默认关闭/显式启用/协商/输入输出/失败测试
│   ├── validate-telnet-g3.sh   G3 Telnet 真实验证（临时 HOME + 真实 GNU inetutils gtelnetd + 内存/稳定性采样）
│   ├── telnet_stability.py     validate-telnet-g3.sh 的真实 telnetd/PTY/NAWS/并发/吞吐/长连接/RSS 测试
│   ├── validate-rdp-helper.sh  F1 RDP helper 真实握手/帧环/清理验证
│   ├── validate-rdp-connect.sh F2 RDP 连接/证书确认/拒绝旧式安全层验证（本地 shadow server）
│   ├── validate-rdp-frames.sh  F3 RDP 离屏 framebuffer/脏矩形/共享内存三缓冲/键鼠输入真实验证
│   ├── validate-rdp-session.sh F4 RDP 会话生命周期/RPC/证书/二进制流/崩溃清理/4K 真实验证
│   ├── validate-rdp-f5.sh      F5 一键运行 F1–F4 验证 + 竞态测试 + 1080p/4K 采样
│   ├── validate-vnc-helper.sh  H1 VNC helper 版本/自检/真实握手/帧环/secret 通道验证
│   ├── validate-vnc-h2.sh      H2 VNC 连接/认证/首帧与脏矩形/键鼠输入/断线验证（真实 LibVNCServer 测试服务器）
│   ├── validate-vnc-h3.sh      H3 VNC 强制 SSH 隧道/内核会话/RPC/二进制帧流真实验证（临时 sshd + dockmoord + VNC 测试服务器）
│   ├── validate-vnc.sh         H5 VNC 一键回归（H1/H2/H3 + Go 竞态 + Swift 全量测试 + 签名/残留/数据隔离检查）
│   ├── validate-core-hardening.sh  I1 Go 内核 gofmt/vet/关键包测试/RPC 竞态/Linux+Windows 交叉编译
│   ├── validate-core-soak.sh   I2 Go 内核 IPC 连接循环/本地会话/半开连接/fd+RSS soak 验证
│   ├── soak_core.py            validate-core-soak.sh 的 RPC/流压测与资源采样脚本
│   ├── validate-core-lifecycle.sh  I3 信号/RPC 退出清理与陈旧 socket 重启验证
│   ├── lifecycle_core.py       validate-core-lifecycle.sh 的退出/子进程回收/重启场景脚本
│   ├── validate-security-audit.sh  I4 安全静态约束扫描 + 安全关键包单测/竞态
│   ├── audit-security.py       I4 安全基线静态扫描（UI/依赖/Go shell/helper/权限/符号链接）
│   ├── validate-fuzz.sh        I5 解析器短时 fuzz 门槛（RPC JSON/流帧/VNC/RDP 元数据与帧环头）
│   ├── validate-core-fullstack-soak.sh  I7 真实 OpenSSH 全栈 SSH/SFTP/转发/IPC soak
│   ├── fullstack_soak.py       I7 全栈 soak 负载与 RSS/fd/残留进程检查
│   ├── vnc_validation.py       H3 端到端验证脚本（JSON-RPC session.create/get/close/forward.list + FrameVNCBegin/Chunk/Input；可选 RSS 采样）
│   └── vnc_test_server.c       H2/H3 自动化用本机 RFB 3.8 测试服务器（仅 127.0.0.1，可选 VNCAuth，周期脏块与事件文件）
├── Helpers/
│   ├── RDPHelper/              F1–F3 独立 RDP helper（C11 + CMake + FreeRDP 3.35.0；main.c / frame_ring.c /
│   │                           frame_ring.h / CMakeLists.txt / DockmoorRDPHelper.entitlements）
│   └── VNCHelper/              H1–H2 独立 VNC helper 0.2.0（C11 + CMake + LibVNCServer/LibVNCClient 0.9.15；main.c /
│                               frame_ring.c / frame_ring.h / CMakeLists.txt / DockmoorVNCHelper.entitlements）
├── App/
│   ├── Package.swift           SwiftPM：DockmoorRPC、DockmoorUI、DockmoorFrames、DockmoorTerminal、DockmoorApp
│   ├── Package.resolved        锁定 SwiftTerm 1.11.2 等依赖版本
│   ├── Sources/
│   │   ├── DockmoorRPC/        JSON-RPC 客户端、UnixSocket、终端二进制帧与 TerminalStream、RDP/VNC 画面流
│   │   │                       （RPCProtocol.swift / UnixSocket.swift / RPCClient.swift /
│   │   │                         TerminalFrame.swift / TerminalStream.swift / RDPStream.swift /
│   │   │                         VNCStream.swift / VNCConnectModel.swift /
│   │   │                         TelnetConnectModel.swift；含 host/group/tag CRUD、
│   │   │                         搜索排序、SSH 会话/指纹确认、端口转发 forward.* 与 SFTP sftp.* RPC、
│   │   │                         RDP 证书确认模型 RDPCertificate.swift、RDP 证书 pending/decision 与 RDPStream 画面重组/输入编码、
│   │   │                         Telnet 明文确认表单模型 telnet.status/setEnabled/createTelnetSession、
│   │   │                         VNC 连接草稿/失败提示与 VNCStream 画面重组/键鼠输入编码）
│   │   ├── DockmoorUI/         主题 token + 排版基线 + 窗口布局状态 + 设置模型/持久化 + 主题库/字体解析
│   │   │                       （ThemeColor.swift / Theme.swift / ThemeDocument.swift / ThemeCatalog.swift /
│   │   │                         LayoutMetrics.swift / WorkspaceLayout.swift / StructureResizeHandle.swift /
│   │   │                         SettingsModels.swift / SettingsStore.swift / SettingsFonts.swift /
│   │   │                         PrivateFileWriter.swift）
│   │   ├── DockmoorFrames/     RDP/VNC 画面与输入组件（FrameTypes.swift / FrameKeyMapper.swift /
│   │   │                       FrameSurface.swift / FrameCanvasView.swift / VNCFrameInput.swift /
│   │   │                       VNCFrameCanvasView.swift：BGRA 离屏表面、脏矩形应用、aspect-fit 绘制、
│   │   │                       RDP 扫描码映射与 AppKit 键鼠/滚轮捕获、VNC keysym 映射与键鼠捕获）
│   │   ├── DockmoorTerminal/   SwiftTerm 的 SwiftUI 封装（TerminalEmulatorView.swift：主题、字体/光标/回滚/
│   │   │                       透明度、响铃与剪贴板确认、renderingActive 暂停绘制、点击焦点回调）
│   │   └── DockmoorApp/        App 入口、CoreService、AppDelegate、主机管理（HostListController / HostSidebarView /
│   │                           HostEditorView / GroupTagManagerView）、多标签与分屏终端会话（TerminalSessionController）、
│   │                           扁平分屏布局与窗格浮层（TerminalSplitWorkspace.swift）、主窗口骨架与标签栏/状态栏
│   │                           （WorkspaceSkeleton.swift）、端口转发状态与面板/新增表单（PortForwardController.swift /
│   │                           PortForwardPanelView.swift）、右侧面板页签容器与 SFTP 文件浏览（RightPanelView.swift /
│   │                           SFTPController.swift / SFTPPanelView.swift）、设置窗口（SettingsView.swift /
│   │                           SettingsUIState.swift，含固定项只读页与恢复默认）、Telnet 明文确认面板与 Telnet 标签
│   │                           （TelnetSessionView.swift / TelnetConnectModel 接入）、VNC 连接面板与 VNC 标签/
│   │                           画面/键鼠输入/重连（VNCConnectView.swift / VNCConnectModel / VNCStream 接入）
│   └── Tests/
│       ├── DockmoorUITests/    设置模型与 JSON 持久化、主题 JSON / 主题目录 / 字体解析、RDP 证书模型与 RDP 流协议、
│       │                       Telnet 明文确认模型/失败提示、VNC 连接模型/帧编解码/VNCStream 测试（Swift Testing）
│       └── DockmoorFramesTests/ RDP 画面映射、帧表面脏矩形/缩放/绘制、键盘输入转发与 VNC keysym 映射测试（Swift Testing）
└── Core/
    ├── go.mod / go.sum         module dockmoor/core（creack/pty v1.1.24、go.bug.st/serial v1.8.0、golang.org/x/sys v0.51.0、github.com/pkg/sftp v1.13.13、modernc.org/sqlite v1.64.0）
    ├── cmd/
    │   ├── dockmoord/          内核守护进程（启动时打开主机库 hosts.db 并恢复 SFTP 传输历史，接入 macOS Keychain 凭据存储，注入 SSH 解析器/askpass 与会话、转发、SFTP 管理器）
    │   ├── dockmoor-askpass/   最小 SSH askpass Helper（只从继承的 fd 3 读一行凭据写 stdout）
    │   └── dockmoorctl/        最小调试客户端（handshake / ping / shutdown）
    └── internal/
        ├── platform/           平台差异收口：目录/权限/IPC 监听/对端 UID/SSH 路径/SSH config 路径/askpass Helper 路径/RDP Helper 路径/VNC Helper 路径/系统 security 路径/数据库路径/ControlMaster 目录
        ├── security/           日志前缀与脱敏
        ├── credentials/        SecretStore 抽象与 macOS Keychain 实现（/usr/bin/security，stdin 写入密码、脱敏、限长与超时）
        ├── pty/                伪终端抽象与 ExtraFiles 继承 fd（Unix: creack/pty；Windows 预留 ConPTY）
        ├── session/            会话管理器（本地 PTY、异步 SSH 会话状态机、串口 KindSerial、Telnet KindTelnet、RDP KindRDP 与 VNC KindVNC，共用有界输出队列/合并/终止帧）
        ├── serial/             串口端口枚举、参数校验、go.bug.st/serial 打开/读写、Unix termios 流控与 PTY 适配
        ├── telnet/             Telnet 明文客户端（配置校验、TCP 连接、IAC 选项协商、TTYPE/NAWS、0xFF 转义、PTY 适配）
        ├── rdp/                F1–F4a RDP helper 控制协议、共享内存帧环、连接/证书确认、画面/输入 API 与会话生命周期
        │                       （helper.go / connect.go / ring.go / ring_unix.go / frames.go / input.go / session.go；
        │                       原子槽位状态、WaitFrame 脏矩形合并、懒启动/证书等待/帧泵/崩溃检测/Close 清理）
        ├── vnc/                H1–H4 VNC helper 控制协议、DKMV 共享内存帧环、真实连接/隧道与会话生命周期
        │                       （helper.go / ring.go / ring_unix.go / connect.go / frames.go / input.go /
        │                        tunnel.go / session.go；仅 127.0.0.1 连接/认证、SSH 本地转发强制、
        │                        首帧与脏矩形帧更新、键鼠输入、运行期断线检测、helper 清理与 Close 幂等）
        ├── ssh/                ssh_config 路径检查、ssh -G 解析器、主机密钥预检与提示解析、SSH 会话启动、ControlMaster 复用/清理、askpass 凭据读取
        ├── forward/            SSH 端口转发管理器（-L/-R/-D）：优先 mux ssh -O forward/cancel，回退独立 ssh -N 进程，状态轮询与取消/退出清理
        ├── sftp/               SFTP 会话、文件操作与传输管理器（pkg/sftp over ssh -s sftp 管道）：优先 ControlMaster，回退独立进程；目录浏览、mkdir/rename/remove、上传/下载、单文件断点续传、FIFO 队列与并发上限、失败重试、原子提交、取消与临时文件清理
        ├── storage/            SQLite 主机库（schema 迁移、分组/标签/主机 CRUD、搜索排序、SFTP 传输历史持久化）
        └── rpc/                JSON-RPC 控制服务 + 二进制帧终端流/RDP 流/VNC 流 + 主机库、SSH 配置、端口转发、SFTP、串口、Telnet（默认关闭/显式启用）、RDP 会话/证书与 VNC 会话方法（rdp_frame.go / vnc_frame.go：Begin/Chunk/Input 编解码与 Serve）
```

构建产物输出到 `build/Dockmoor.app`（可删除，由脚本重新生成）：

```
Dockmoor.app/Contents/
├── Info.plist
├── PkgInfo
├── MacOS/Dockmoor            SwiftUI 主程序（静态链接 SwiftTerm）
├── MacOS/dockmoord           Go 内核
├── Helpers/dockmoor-askpass  SSH askpass Helper（仅从 fd 3 读取凭据）
├── Helpers/DockmoorRDPHelper RDP Helper（动态链接 Homebrew FreeRDP 3.35.0；仅此 helper 关闭库校验）
├── Helpers/DockmoorVNCHelper VNC Helper 0.2.0（动态链接 Homebrew LibVNCServer/LibVNCClient 0.9.15；独立关闭库校验）
└── Resources/                预留
```

## 环境要求

- macOS 14+（Apple Silicon 优先）
- 仅需 Command Line Tools（不要求完整 Xcode；因此 SwiftTerm 锁定 1.11.2，避免 1.12+ 的 Metal 着色器构建）
- Go 1.27.x（当前验证版本：go1.27.5 darwin/arm64）
- Swift 6（SwiftPM 构建）
- CMake + pkg-config、固定版本 FreeRDP 3.35.0 开发库（Homebrew `freerdp 3.35.0`）与固定版本 LibVNCServer/LibVNCClient 0.9.15 开发库（Homebrew `libvncserver 0.9.15`）；`build-mac.sh` 会分别校验 `pkg-config freerdp3` 与 `pkg-config libvncclient` 版本
  - `DockmoorRDPHelper` 动态链接 Homebrew FreeRDP 及其依赖（不随 `.app` 复制）；`DockmoorVNCHelper` 动态链接 Homebrew LibVNCServer/LibVNCClient 及其依赖（不随 `.app` 复制），两者各自启用独立 `disable-library-validation` entitlement，主 App 与 Go 内核不包含该 entitlement

## 常用命令

构建并运行 macOS App（在工程根目录执行）：

```sh
./Scripts/build-mac.sh          # 编译 + 组装 + ad-hoc 签名，输出 build/Dockmoor.app
open build/Dockmoor.app
```

Go 内核稳定性/安全基线回归（I1，不触碰真实数据目录）：

```sh
./Scripts/validate-core-hardening.sh                       # gofmt/go vet/关键包单测/RPC 竞态/Linux+Windows 交叉编译
./Scripts/validate-core-soak.sh                            # 控制连接循环/串行与并发本地会话/半开 IPC 回收/fd+RSS 曲线
./Scripts/validate-core-lifecycle.sh                       # SIGTERM/SIGINT/RPC shutdown/SIGKILL 子进程回收与陈旧 socket 重启
./Scripts/validate-security-audit.sh                       # 安全静态约束 + platform/rpc/credentials/ssh/vnc/rdp/sftp 等关键包测试与竞态
./Scripts/validate-fuzz.sh                                 # I5 解析器短时 fuzz（默认 3s/目标，DOCKMOOR_FUZZ_TIME 可调）
./Scripts/validate-core-fullstack-soak.sh                  # I7/I11 真实 sshd 下 SSH/SFTP/本地转发/IPC 循环 soak（默认 6 轮；DOCKMOOR_FULLSTACK_ROUNDS=20 DOCKMOOR_FULLSTACK_SFTP_BYTES=1048576 可跑长时扩展）
# 报告：Reports/SECURITY_STABILITY_AUDIT.md、Reports/SOAK_VALIDATION.md、Reports/LIFECYCLE_VALIDATION.md、Reports/SECURITY_AUDIT.md、Reports/LONG_SOAK_VALIDATION.md
```

内存基线（App 运行中采样）：

```sh
./Scripts/measure-memory.sh                                # 单次 RSS
./Scripts/measure-memory.sh --samples 3 --interval 1 --footprint
```

SSH 阶段真实验证（临时本机 sshd，不触碰真实数据目录与 known_hosts）：

```sh
./Scripts/validate-ssh.sh                                  # 首次连接/密钥变化/20 会话/背压/断开重连
KEEP=1 ./Scripts/validate-ssh.sh                           # 保留 /tmp/dvXXXXXX 用于排查
```

串口阶段真实验证与内存报告（临时 HOME + pty 模拟串口，不触碰真实数据目录）：

```sh
./Scripts/validate-serial.sh                               # 无设备/断开/重开/20 会话/2 MiB 输出/内存报告
KEEP=1 ./Scripts/validate-serial.sh                        # 保留 /tmp/dvXXXXXX 用于排查
```

Telnet 阶段 G1 真实验证（临时 HOME + 本地 Python Telnet 模拟服务端；不触碰真实数据目录与 Keychain）：

```sh
./Scripts/validate-telnet.sh                               # 默认关闭/显式启用/IAC 协商/输入输出/NAWS/Exit/失败
KEEP=1 ./Scripts/validate-telnet.sh                        # 保留 /tmp/dtXXXXXX 用于排查
```

Telnet 阶段 G3 真实验证（临时 HOME + 本机真实 GNU inetutils `gtelnetd`；先 `brew install inetutils` 或设置 `TELNETD=/path/to/gtelnetd`；不触碰真实数据目录与 Keychain）：

```sh
brew install inetutils                                     # 仅验证工具，提供真实 gtelnetd 2.8（非 App 运行依赖）
./Scripts/validate-telnet-g3.sh                            # 真实 telnetd/PTY/NAWS/远端断开/20 轮串行/8 路并发/8 MiB 输出/10s 长连接/RSS
KEEP=1 ./Scripts/validate-telnet-g3.sh                     # 保留 /tmp/dt3XXXXXX 用于排查
DOCKMOOR_TELNET_G3_IDLE_SECONDS=60 ./Scripts/validate-telnet-g3.sh   # 可调长连接时长
```

RDP helper 骨架验证（先构建，再验证打包后的 helper 握手/帧环，不连接任何 RDP 服务器）：

```sh
./Scripts/build-mac.sh
./Scripts/validate-rdp-helper.sh                           # --version / --self-test / 真实握手与帧环测试
./Scripts/validate-vnc-helper.sh                           # H1 VNC helper --version / --self-test / 真实握手/帧环/secret 通道
```

VNC H2 连接验证（本机 LibVNCServer 测试服务器，仅 127.0.0.1；构建依赖仅用于验证/构建，动态库不随 `.app` 复制）：

```sh
brew install libvncserver                                  # 固定 LibVNCServer/LibVNCClient 0.9.15（GPL-2.0-or-later）
./Scripts/build-mac.sh                                     # 同时构建并签名 Contents/Helpers/DockmoorVNCHelper
./Scripts/validate-vnc-helper.sh                           # H1 helper 握手/帧环/secret 通道回归
./Scripts/validate-vnc-h2.sh                               # H2 认证/首帧与脏矩形/键鼠/失败分类/断线（含 -race）
./Scripts/validate-vnc-h3.sh                               # H3 强制 SSH 隧道/内核会话/RPC/帧流/真实 sshd 端到端
DOCKMOOR_VNC_MEMORY_REPORT=1 ./Scripts/validate-vnc.sh     # H5 一键回归（H1–H4、Go 竞态、Swift 测试、签名/清理/RSS 采样）
cd App && swift test                                       # H4 Swift VNC 画面流/键鼠编码/连接模型与全量 App 测试
# 报告：Reports/VNC_VALIDATION.md（H5 验收矩阵、RSS 采样、已知限制与外部真实 VNC 主机人工验收清单）
```

RDP 连接验证（本地 `freerdp-shadow-cli` macOS 后端 + 临时 SAM，不触碰真实数据目录）：

```sh
./Scripts/validate-rdp-connect.sh                          # NLA+TLS/TLS/拒证书/错密码/旧式RDP拒绝/不可达/取消
```

RDP 画面/输入验证（本地 NLA shadow `-may-interact`，不注入真实桌面）：

```sh
./Scripts/validate-rdp-frames.sh                           # 首帧/脏矩形/三缓冲/键鼠/Unicode/滚轮/清理
./Scripts/validate-rdp-session.sh                          # 会话生命周期/RPC/证书确认拒绝/二进制流/崩溃清理/4K
```

F5 真实 RDP 服务全链路验收（依次执行 F1–F4 脚本 + 竞态测试 + 1080p/4K 内存采样）：

```sh
./Scripts/build-mac.sh
./Scripts/validate-rdp-f5.sh                               # 结束后无残留 helper/shadow 与帧环目录
# 报告：Reports/RDP_VALIDATION.md（含已知限制与外部 Windows 主机人工验收清单）
```

Go 内核检查（在 `Core/` 目录下执行）：

```sh
gofmt -l .                                            # 应无输出
go vet ./...                                          # 应无输出
go test -count=1 ./...                                # 全部测试通过
go test -race -count=1 ./internal/...                 # 竞态检测通过
GOOS=linux GOARCH=amd64 go build ./...                # 交叉编译通过
GOOS=windows GOARCH=amd64 go build ./...              # 交叉编译通过
go run ./cmd/dockmoord                                # 启动守护进程（后台常驻）
go run ./cmd/dockmoorctl ping                         # 调试：握手并 ping
go run ./cmd/dockmoorctl shutdown                     # 调试：请求内核退出
```

Swift 构建与测试：

```sh
cd App && swift build
cd App && swift test        # DockmoorUITests 39 个 + DockmoorFramesTests 9 个，共 48 个测试
```

本地数据目录：

```
~/Library/Application Support/Dockmoor/         0700
├── settings.json                               0600（外观/终端设置，阶段 B3–B4）
├── themes.json                                 0600（自定义主题库，首次导入主题时创建）
├── hosts.db                                    0600（SQLite 主机库，schema v4，含主机/分组/标签、多协议连接配置/收藏/最近使用与 SFTP 传输历史表（含断点续传/中断重试元数据））
├── run/core.sock                               0600（内核 IPC）
└── ctl/                                        0700（ControlMaster mux socket 目录；socket 0600，会话结束时清理）
```

## IPC 协议摘要

- 监听 `~/Library/Application Support/Dockmoor/run/core.sock`：目录 0700、socket 0600；所有连接均校验对端 UID 与内核一致。
- 连接建立后按首字节分流：
  - `{`（0x7B）→ **控制连接**：换行分隔 JSON-RPC 2.0，单条消息上限 1 MiB；握手前只允许 `handshake`。
    - `handshake` → `{protocolVersion, coreVersion, platform, pid}`
    - `ping` → `{pong, coreVersion, uptimeMs}`
    - `shutdown` → `{ok}`
    - `session.create {kind?, cols?, rows?, target?, user?, port?, configPath?, domain?, hostId?, serialPort?, baudRate?, dataBits?, parity?, stopBits?, flowControl?}` → `{sessionId, kind, state, pid, cols, rows, width?, height?, error?}`（`kind` 省略为 `local`；`telnet` 使用 `target` 必填、`port?` 默认 23、`cols?`/`rows?`，无凭据字段，必须先在本次 daemon 运行期调用 `telnet.setEnabled {enabled:true, confirmInsecure:true}` 显式开启（默认关闭且不持久化），否则返回 `-32090` 且不拨号；立即返回 `connecting`、`pid:0`，TCP 连接成功后转 `running`，失败转 `failed` 并经流发送 `Error` + `Exit(-1)`；`ssh` 使用 `target` 必填与 `user?` / `port?` / `configPath?`，与 `ssh.resolve` 一致，不接受密码字段；可选 `hostId` 仅用于内核从 macOS Keychain 读取 `ssh` 用途已保存密码并通过 askpass fd 注入，未保存则回落交互式认证；`serial` 使用 `serialPort` 必填与可选串口参数，直接打开串口并进入 `running`、`pid:0`；`rdp` 使用 `target`（主机）、`user`、`domain?`、`port?`（默认 3389）、`hostId?`（从 Keychain 读取 `rdp` 用途密码，RPC 不接受密码字段），默认 1920×1080，可选 `width`/`height` 仅允许 1920×1080 或 3840×2160（4K），立即返回 `connecting` 并懒启动 `DockmoorRDPHelper`；默认 80x24；本地与串口会话立即 `running`，SSH/RDP 会话立即返回 `connecting`、`pid:0`，后台完成确认与连接）
    - 串口：`serial.list` → `{ports:[{name}]}`（按名称排序去重，空列表为 `[]`）；`session.create(kind:"serial")` 参数与错误码见上；串口会话复用既有终端二进制流读写，`session.close` 关闭端口；串口不可用/打开失败 `-32070`，配置/流控非法 `-32602`。
    - Telnet（默认关闭）：`telnet.status` → `{enabled}`；`telnet.setEnabled {enabled, confirmInsecure?}` → `{enabled}`，其中开启必须 `confirmInsecure:true`，否则 `-32602`；关闭只阻止新会话、不中断已建立会话，且不持久化（daemon 重启恢复关闭）。`session.create(kind:"telnet")` 未启用返回 `-32090`，目标/端口/尺寸非法返回 `-32602`，连接器未注入返回 `-32091`；输出/输入复用既有二进制终端流（`Data`/`Input`），`session.resize` 在服务器协商 NAWS 时发送窗口大小，`session.close` 关闭 TCP 并发 `Exit(0)`。
    - `session.get {sessionId}` → 会话 Info（`state`：`connecting`/`running`/`exited`/`failed`；失败时含脱敏 `error`）
    - `session.hostKeyPending {sessionId?}` → `{requests:[{requestId, sessionId, target, host, keyType, fingerprint, prompt, operation?, jobId?}]}`（列出等待 UI 确认的主机密钥请求，可按 `sessionId` 过滤；`operation` 为 `ssh`/`vnc`/`sftp`/`forward`；无请求时 `requests: []`）
    - `session.hostKeyDecision {requestId, accept}` → `{ok}`（`accept` 为必填布尔；接受后系统 ssh 将密钥写入 known_hosts 并启动会话/继续预检/隧道，拒绝或超时使会话失败；未知/过期请求错误码 `-32030`）
    - `ssh.hostKeyCheck {target, user?, port?, configPath?, operation}` → `{jobId, state, error?}`（`operation` 仅 `sftp`/`forward`；立即返回 `checking`，后台 `VerifyHostKey` 结果保留 5 分钟/最多 64 个）；`ssh.hostKeyCheckStatus {jobId}` → 同结构，`state`：`checking`/`verified`/`rejected`/`changed`/`failed`；未知/过期任务 `-32036`；主机密钥确认相关错误码 `-32032` 需先预检、`-32033` 拒绝、`-32034` 变更、`-32035` 校验失败
    - `session.rdpCertPending {sessionId?}` → `{requests:[{sessionId, requestId, host, port, commonName, subject, issuer, fingerprint, flags, changed, hostMismatch, legacy, oldSubject, oldIssuer, oldFingerprint}]}`（等待 UI 确认的 RDP 服务器证书请求，可按 `sessionId` 过滤；无请求时 `requests: []`）
    - `session.rdpCertDecision {sessionId, requestId, accept}` → `{ok}`（`accept` 必填布尔；接受仅对本次会话有效，拒绝使会话失败为 `certificate_rejected`；未知/过期请求 `-32031`，会话不存在 `-32004`）
    - `session.resize {sessionId, cols, rows}` → `{ok}`（connecting 阶段仅记录尺寸，启动 SSH 时生效）
    - `session.close {sessionId}` → `{ok}`（取消 connecting 中的预检/确认并清除待确认请求）
    - `group.list` → `{groups:[{id,name,hostCount,createdAt,updatedAt}]}`
    - `group.create {name}` → `{id,name,hostCount,createdAt,updatedAt}`
    - `group.update {id,name}` → 分组对象；`group.delete {id}` → `{ok}`
    - `tag.list` → `{tags:[{id,name,hostCount,createdAt}]}`
    - `tag.create {name}` → 标签对象；`tag.update {id,name}` → 标签对象；`tag.delete {id}` → `{ok}`
    - `host.list {search?, groupId?, sortBy?, sortDir?}` → `{hosts:[{id,name,hostname,port,username,rdpPort,rdpUsername,rdpDomain,vncRemoteHost,vncRemotePort,favorite,lastUsedAt,groupId,tags,notes,createdAt,updatedAt}]}`（`sortBy`：`name`/`hostname`/`username`/`favorite`/`lastUsedAt`/`createdAt`/`updatedAt`；`sortDir`：`asc`/`desc`）
    - `host.get {id}` → 主机对象；`host.create` / `host.update {id, name, hostname, port?, username?, rdpPort?, rdpUsername?, rdpDomain?, vncRemoteHost?, vncRemotePort?, favorite?, groupId?, tags?, notes?}` → 主机对象（`port` 省略为 22，`rdpPort` 默认 3389，`vncRemoteHost` 默认 `127.0.0.1`，`vncRemotePort` 默认 5900，`tags` 为标签名数组）；`host.markUsed {id}` → 更新 `lastUsedAt` 并返回主机对象；`host.delete {id}` → `{ok}`（成功后 best-effort 删除该主机的 `ssh`/`rdp`/`vnc` 三个用途凭据与旧版通用凭据）
    - 凭据（只写单向，无 `credential.get`）：`credential.status {hostId, purpose?}` → `{configured, purpose, legacy}`（`purpose` 为 `ssh`/`rdp`/`vnc`，省略默认 `ssh`；优先查询 `host:<id>:<purpose>`，不存在时只读回退旧版 `host:<id>` 并令 `legacy:true`）；`credential.set {hostId, purpose?, password}` → `{configured:true, purpose, legacy:false}`（只写用途独立账户，密码只进入 macOS Keychain，响应不回显）；`credential.delete {hostId, purpose?}` → `{configured:false, purpose, legacy:false}`（幂等；删除用途独立账户，若该用途当时仅依赖旧版通用账户则同时删除旧版账户）；`purpose`/密码/`hostId` 非法 `-32602`，主机不存在 `-32010`，钥匙串不可用或读写失败 `-32060`。
    - 主机库错误码：`-32010` 主机不存在、`-32011` 分组不存在、`-32012` 标签不存在、`-32013` 分组重名、`-32014` 标签重名；参数非法为 `-32602`。
    - 端口转发：`forward.create {kind, target, user?, port?, configPath?, hostId?, listenHost?, listenPort, destHost?, destPort?}`、`forward.list` → `{forwardings:[...]}`、`forward.cancel {id}` → `{ok}`；`hostId` 可选，仅独立进程回退时用于从 Keychain 读取密码并经 fd 3 askpass 注入（复用 ControlMaster 时忽略；未保存/未提供则仍 `BatchMode=yes`）；独立进程模式首次连接未知主机且未先完成 `ssh.hostKeyCheck` 时返回 `-32032`（拒绝/变更/失败对应 `-32033`/`-32034`/`-32035`）；错误码 `-32040` 转发不存在、`-32041` 重复转发。
    - SFTP：`sftp.open {target, user?, port?, configPath?, hostId?}` → `{id, target, state, mode, pid, home?, error?, createdAt}`（`hostId` 可选，仅独立进程模式用于从 Keychain 读取密码并经 fd 3 askpass 注入，复用 ControlMaster 或未保存密码时回落既有认证）（`mode`：`mux`/`process`；`state`：`connected`/`failed`）；`sftp.list {id, path?}` → `{path, parent, entries:[{name, path, isDir, isSymlink, size, mode, modified}], truncated?}`；`sftp.close {id}` → `{ok}`；`sftp.download {id, remotePath, localPath, overwrite?, resume?}` / `sftp.upload {id, localPath, remotePath, overwrite?, resume?}` → `{id, sessionId, direction, name, remotePath, localPath, state, bytesTransferred, totalBytes, error?, createdAt, finishedAt?, restored?}`；`sftp.transfers {id?}` → `{transfers:[...]}`；`sftp.transferCancel {transferId}` / `sftp.transferDismiss {transferId}` → `{ok}`；`sftp.transferRetry {transferId}` → `TransferInfo`（`state` 含 `queued` / `running` / `completed` / `failed` / `cancelled`）；`sftp.downloadDir {id, remotePath, localPath, overwrite?}` / `sftp.uploadDir {id, localPath, remotePath, overwrite?}` → `{transfers:[TransferInfo...]}`；`sftp.mkdir {id, path}` / `sftp.rename {id, oldPath, newPath}` / `sftp.remove {id, path, recursive?}` → `{ok}`；错误码 `-32050` SFTP 会话不存在、`-32051` 建立/读取/文件操作失败、`-32052` 传输不存在、`-32053` 目标已存在、`-32054` 传输仍在进行；独立进程模式首次连接未知主机且未先完成 `ssh.hostKeyCheck` 时返回 `-32032`（拒绝/变更/失败对应 `-32033`/`-32034`/`-32035`）；路径非法为 `-32602`。
    - `ssh.configPath {configPath?}` → `{path, exists}`（只读检查默认或显式 ssh config 路径；显式路径不存在返回 `exists:false`）
    - `ssh.resolve {target, user?, port?, configPath?}` → `{target, hostname, user, port, proxyJump, proxyCommand}`（调用系统 `ssh -G`；未启用代理时 `proxyJump` / `proxyCommand` 为空字符串）；显式 config 不存在错误码 `-32020`，`ssh -G` 失败或输出畸形错误码 `-32021`，参数非法 `-32602`。
    - SSH 会话 `session.create` 同步校验错误码：目标/用户/端口/配置路径/尺寸非法 `-32602`，显式 config 不存在 `-32020`，无 SSH 解析器/askpass Helper 不可用/凭据非法/内部启动失败 `-32603`；主机密钥确认、密钥变更与后台 ssh 启动失败通过 `session.get` 的 `failed` + `error` 以及终端流 `error` 帧交付；`ssh` 子进程 stdout/stderr 与退出码经终端流二进制帧返回。主机密钥请求相关错误码：`-32030` 请求不存在或已过期。
  - `0x00` → **终端流连接**：二进制帧 `[magic 0x00, type u8, flags u16 BE, length u32 BE, payload]`，单帧负载上限 256 KiB。
    - 首帧必须 `attach(0x06)`（payload 为会话 ID）；
    - UI → 内核：`input(0x02)`、`resize(0x03, cols u16 + rows u16)`；
    - 内核 → UI：`data(0x01)`、`exit(0x04, int32 退出码，-1 表示被信号终止或 SSH/RDP 建立失败/helper 崩溃)`、`error(0x05, UTF-8)`；SSH 主机密钥被拒绝/变更/确认超时/后台启动失败或 RDP 失败/helper 崩溃时先发 `error` 再发 `exit(-1)`，晚 attach 到已失败/已结束会话也会补发。
    - RDP 会话流：内核 → UI 为 `rdp_begin(0x10, 52 字节 BE 元数据) + 若干 rdp_chunk(0x11, ≤256 KiB 紧凑 BGRA 像素)`，每条 `rdp_chunk` 拼接总字节数必须等于 `totalBytes`；UI → 内核为 `rdp_input(0x12, 固定 8 字节：key/unicode/mouse)`；`session.close` 时活动会话向流发送 `exit(0)`；`error` 仍为 `0x05`、`exit` 仍为 `0x04`。
- 会话输出有界队列（64 块 × 32 KiB）形成背压，发送前 8 ms / 32 KiB 合并；内核写帧有 5 秒超时，客户端不读不会永久阻塞内核。

## 架构与安全约定（摘要）

- SwiftUI / AppKit 仅做展示与交互；会话、协议、存储、安全校验均在 Go 内核。
- Go 内核不依赖任何 macOS-only UI API，平台差异统一收口到 `internal/platform`。
- SSH 调用系统 OpenSSH（绝对路径 + 参数数组，禁止 shell 拼接）；`ssh -G` 仅解析配置、不建立网络连接、不修改 `~/.ssh/config`；SSH 会话使用 `-tt` + 本地 PTY，子进程只接收白名单环境变量，密码不进 argv/env/文件/日志，只通过 `os.Pipe()` 继承 fd 3 传给 `Contents/Helpers/dockmoor-askpass`（`SSH_ASKPASS_REQUIRE=force`），错误信息统一脱敏；SFTP 通过 `ssh -s <target> sftp` 管道交给 `pkg/sftp`，优先复用 ControlMaster、否则独立 ssh 进程（强制 `StrictHostKeyChecking=yes`、最小环境；无保存密码时 `BatchMode=yes` 仅密钥/agent，提供 `hostId` 密码时改为 `BatchMode=no` + `NumberOfPasswordPrompts=1` 并经 fd 3 askpass 注入）；PTY 用 `creack/pty`；串口用 `go.bug.st/serial`（Unix 流控通过 `x/sys/unix` termios 补充，非 Unix 仅支持无流控）；主机库用纯 Go SQLite（`modernc.org/sqlite`）。
- SSH 主机指纹：首次连接由内核以独立预检连接捕获系统 ssh 提示（强制 `StrictHostKeyChecking=ask`），必须经 UI 确认后才启动实际会话（`StrictHostKeyChecking=yes` 二次校验，不接受 `no` 绕过）；`known_hosts` 已有 key 变化时硬拒绝、不提示确认、不写 known_hosts、不启动实际 ssh；确认等待默认 2 分钟超时，关闭会话立即取消。SFTP 与端口转发通过 `ssh.hostKeyCheck` 异步预检任务避免阻塞串行 RPC，VNC 强制 SSH 隧道通过会话级 prompter 在 `connecting` 窗格内确认。
- 主机库 `hosts.db`（schema v4）保存连接元数据：SSH 端口/用户名、RDP 端口/用户名/域、VNC 远端 host/port、收藏与最近使用时间（`last_used_at`），不保存密码或私钥。
- 凭据只存系统凭据库（macOS Keychain，服务名 `com.wenbo.dockmoor.credentials`），按用途使用独立账户 `host:<id>:ssh` / `host:<id>:rdp` / `host:<id>:vnc`；旧版 `host:<id>` 仅在该用途没有独立账户时只读回退。SSH / SFTP / 端口转发 / VNC 隧道使用 `ssh` 用途，RDP 使用 `rdp` 用途，VNC helper 使用 `vnc` 用途。不写数据库、JSON 或日志；日志与错误脱敏。UI 只能单向写入或删除密码、按用途查询是否已配置，永远不能读回已保存密码；连接时由 Go 内核按 `hostId` 读取，并通过 `os.Pipe()` 继承 fd 3 交给 `dockmoor-askpass` / VNC helper / RDP helper，VNC 隧道的 SSH 密码也经独立 askpass fd 3 注入，密码不出现在 RPC、ssh argv/env 或文件中。
- 本地 IPC 使用 Unix domain socket（目录 0700、socket 0600，校验对端 UID）；控制消息 JSON-RPC 2.0，终端/画面走二进制帧，禁止 base64 包裹。
- RDP 会话（F4）：`KindRDP` 由 `session.Manager` 登记，`rdp.Session` 懒启动 helper 并管理证书等待、帧泵、输入与关闭；`session.rdpCertPending/rdpCertDecision` 只传指纹/证书元数据与决定，密码仍只从 Keychain 经 helper fd 3 注入；RDP 画面经二进制流 `rdp_begin + rdp_chunk` 拆帧传给 UI（不走 JSON/base64），输入经 `rdp_input` 二进制帧回传；helper 崩溃只影响该会话并使其进入 `failed`。Swift 侧 `RDPStream` 按严格上限重组 `rdp_begin/rdp_chunk` 为 `RemoteFrameUpdate` 并编码 8 字节输入，`TerminalPane` 将 RDP 证书确认、画面渲染（`DockmoorFrameView`）与失败隔离接入现有标签/窗格体系；主机菜单显式“通过 RDP 连接…”触发，不自动从 SSH 回退或切换协议。
- Telnet 会话（G2）：内核侧 `telnet.Manager` 默认关闭，daemon 运行期内存开关不持久化；Swift 每次发起连接都弹出明文风险确认 Sheet，必须手动勾选并调用 `telnet.setEnabled(enabled:true, confirmInsecure:true)` 后才创建会话（即使本次运行期已启用也重新确认），UI 不保存 Telnet 密码、不复用 SSH 密钥；Telnet 标签使用现有二进制终端帧流，禁止分屏，状态栏/窗格角标持续提示“明文”，失败后仅重连当前标签；明文协议无传输加密与服务器身份校验，仅用于可信隔离网络或设备调试。
- RDP 使用独立进程 `DockmoorRDPHelper`（C + 固定版本 FreeRDP 3.35.0），主 App 与 Go 内核不链接 FreeRDP；helper 以绝对路径启动、只传白名单环境（无 `PATH`/凭据；`XDG_CONFIG_HOME` 指向本次专用 0700 临时目录以隔离 FreeRDP known_hosts/配置），控制消息为小 JSON 行，大帧只通过共享内存帧环（0600 文件 `MAP_SHARED`、映射后立即 unlink），不走 JSON/base64。RDP 密码只通过启动 pipe fd 3 以长度前缀二进制传给 helper，不进入 argv/env/文件/日志/控制 JSON；连接默认 NLA+TLS（NLA 优先，TLS 也可用），强制禁用旧式 RDP Security 且连接后复核 `SelectedProtocol`；服务器证书（含变化证书）必须经 `certificate` 事件由上层/UI 确认，helper 仅返回会话级接受（不写 FreeRDP known_hosts），拒绝即中止；文件/剪贴板/打印机/串口/并口重定向与音频默认全部关闭。F3 起 helper 在连接成功后创建 GDI 离屏 framebuffer（BGRA32），通过三缓冲共享内存帧环发布完整快照与脏矩形，事件循环与输入发送共用互斥锁；Go 侧原子读写槽位状态，只把合并后的紧凑脏矩形 BGRA 像素交给上层，`DockmoorFrames` 在 Swift 离屏表面增量应用并按 aspect-fit 绘制；键鼠与 Unicode 输入经 helper 校验后转发。仅 helper 因链接 Homebrew 动态库带 `disable-library-validation` entitlement。
- 默认不内嵌 WebView，不引入 Electron / Tauri / Flutter / Qt / Rust。
- 所有主题色集中定义在 `App/Sources/DockmoorUI`（Dockmoor Aurora），SwiftUI 与 SwiftTerm 共用同一套 token，禁止散落硬编码颜色；Go 内核不保存颜色主题。
- Swift 工具链限制：仅 CLT 环境缺少 SwiftUIMacros，应用状态不使用 `@State`，由常驻 `AppDelegate` 持有 `@Observable` 对象并通过 `.environment` 注入。# dockmoor
