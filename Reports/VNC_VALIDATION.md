# Dockmoor VNC 真实验证报告（H5）

- 报告日期：2026-12-23
- 验证对象：`build/Dockmoor.app`（版本 `0.1.0 (1)`，arm64，ad-hoc Hardened Runtime 签名通过）中的 `Dockmoor`、`dockmoord` 与 `Contents/Helpers/DockmoorVNCHelper`
- 验证环境：macOS 27.3 arm64；Go 1.27.5；Swift 6.4.4；CMake + pkg-config；Homebrew LibVNCServer/LibVNCClient `0.9.15_1`（pkg-config 版本 `0.9.15`）；OpenSSH 10.6p1（`/usr/sbin/sshd`、`ssh-keygen`、`ssh-keyscan`）；Python 3
- helper：`DockmoorVNCHelper 0.2.0 (protocol 1, LibVNCServer 0.9.15)`，`--self-test` 通过
- 复现命令：先执行 `./Scripts/build-mac.sh`，再执行 `DOCKMOOR_VNC_MEMORY_REPORT=1 ./Scripts/validate-vnc.sh`（或 `./Scripts/validate-vnc-h3.sh` 单独运行真实 sshd + dockmoord 端到端）

## 1. 结论

Dockmoor 的 VNC 链路已完成 H1–H5 验收：独立 VNC helper 握手/共享内存帧环/secret 通道、本机真实 LibVNCServer 上的 VNCAuth 与无认证连接、首帧与脏矩形、键鼠输入、失败分类与断线检测、Go 内核 VNC 会话生命周期、**强制 SSH 隧道（helper 只连 `127.0.0.1` 本地转发端口）**、daemon RPC 与 `FrameVNCBegin/Chunk/Input` 二进制流、Swift VNC 画面流/键鼠编码/连接表单/UI 接入均通过自动化验证；`DOCKMOOR_VNC_MEMORY_REPORT=1 ./Scripts/validate-vnc.sh` 一键回归通过，结束后无残留 helper、测试服务器、ssh 隧道或 `dockmoor-vnc-ring-*` 临时目录，真实 `hosts.db` 与 `~/.ssh/known_hosts` 未被修改。

**边界说明**：本轮端到端验证使用本机回环上的真实 OpenSSH sshd 与真实 LibVNCServer 测试服务器（320×200、无认证），**没有连接外部独立 Linux/Unix VNC 主机（如 TigerVNC、x11vnc、RealVNC、UltraVNC、macOS 屏幕共享）**，也没有做真实 App 窗口的点击级 UI 自动化。H3 的真实 daemon 端到端使用无认证 VNC 服务器以避免触碰真实 macOS Keychain；VNCAuth 路径由 H2 真实 helper/测试服务器集成测试与 Go fake-tunnel/fake-credential RPC 集成测试覆盖，Swift 侧凭据状态与流处理由单测覆盖。因此本报告证明的是“强制 SSH 隧道 + 真实 RFB 服务/真实 helper + 真实 Go 内核/Unix socket 二进制流 + Swift VNC 流与模型”的完整自动化数据路径，不等同于外部 VNC 生产主机兼容性认证或完整 GUI 点击验收。

## 2. 验证服务端与隔离措施

- VNC 服务端：`Scripts/vnc_test_server.c` 使用本机 LibVNCServer `0.9.15` 构建，只绑定 `127.0.0.1` 随机端口；H2 覆盖 VNCAuth（密码来自 helper fd 3）与无认证，H3 端到端使用无认证 320×200。基础图案为 `RGB=(x&0xff, y&0xff, 64)`，主线程每 80ms 切换 `(80,60)` 起点 20×20 脏块（红/绿）；可选事件文件记录 `key down/up <keysym>` 与 `pointer <mask> <x> <y>`。
- SSH 服务端：H3 在临时 HOME 下启动系统 `/usr/sbin/sshd`，仅监听 `127.0.0.1` 随机端口；临时 ed25519 主机密钥/客户端密钥、临时 `authorized_keys`、`AllowTcpForwarding yes`；临时 `.ssh/config` 配置 `Host lab`（`StrictHostKeyChecking yes`、临时 `UserKnownHostsFile`、`IdentityFile`），并用 `ssh-keyscan` 预填 `known_hosts`。
- 内核：`build/Dockmoor.app/Contents/MacOS/dockmoord` 在临时 HOME 下启动，注入 app 内 `DockmoorVNCHelper`；通过真实 Unix socket JSON-RPC 与二进制流驱动。
- 数据隔离：全部脚本使用 `/tmp` 临时目录与临时 HOME，不读写真实 `~/Library/Application Support/Dockmoor/hosts.db`、不触碰真实 Keychain、不写入真实 `~/.ssh/known_hosts`；脚本结束校验真实 `hosts.db`/`known_hosts` 的 SHA-256 未变化。
- 残留检查：H1/H2/H3 各自等待 helper/测试服务器/ssh 子进程退出；`validate-vnc.sh` 最终断言无 `DockmoorVNCHelper --ring-dir`、无 `vnc_test_server`、无 `dockmoor-vnc-ring-*` 临时目录，并执行 `codesign --verify --deep --strict build/Dockmoor.app`。

## 3. 验收矩阵与实测结果

| 范围 | 覆盖内容 | 结果 |
| --- | --- | --- |
| H1 helper | `./Scripts/validate-vnc-helper.sh`：`--version` / `--self-test`；真实 pipe 启动 helper 完成握手；DKMV 共享内存帧环映射/槽位读写；fd 3 secret 通道；`shutdown` 清理 | 通过 |
| H2 真实 RFB 连接 | `./Scripts/validate-vnc-h2.sh`：本机 LibVNCServer；VNCAuth 正确连接；首帧 BGRA 像素、周期性 20×20 脏块红/绿切换；键鼠事件文件；无认证连接；错误密码/缺少密码/分辨率不匹配/不可达端口/非 `127.0.0.1` 目标的分类错误；杀测试服务器后 `WaitFrame` 返回 `disconnected` | 通过（含 `-race`） |
| H3 强制 SSH 隧道与内核流 | `./Scripts/validate-vnc-h3.sh`：临时 sshd + 真实 `dockmoord` + VNC 测试服务器；非法 `session.create(kind=vnc)` 同步返回 RPC 错误；合法创建 → connecting → running；`forward.list` 不暴露内部隧道；`ps` 可见 `/usr/bin/ssh ... -L 127.0.0.1:<local>:127.0.0.1:<vncPort> ... -- lab`；二进制流收到 `FrameVNCBegin(52B)+FrameVNCChunk` 首帧，像素 `(40,50)=BGRA[64,50,40]`；发送 `FrameVNCInput` 键盘 `a` down/up 与指针 `(50,40) mask=1` 并核对事件文件；收到后续脏块；`session.close` 流收到 `Exit(0)`、会话/helper/ssh 全部消失；真实 hosts.db/known_hosts 未改变 | 通过（含 `-race`） |
| H3 VNCAuth RPC 路径 | Go `TestVNCSessionFakeTunnelAuthFramesInputAndDisconnect`、`TestVNCSessionRPCLocalServer`：fake tunnel + 真实 helper/测试服务器 + fake 凭据库；验证 `hostId` 经 fake credential `HostAccount(1)` 读取密码并通过 fd 3 注入，VNCAuth running，首帧/脏块/键鼠/断线/关闭清理 | 通过 |
| H4 Swift VNC 画面流与模型 | `cd App && swift test`：VNC Begin 解码及保留字节/stride/总长度/越界/超限校验；键鼠输入固定 8 字节编码与非法范围拒绝；连接草稿默认值/字段映射/IPv6/非法输入/帧环预算/重置；失败提示映射；Unix socket 假服务端下 Attach + Begin/Chunk 重组 + 键鼠输入转发 + Exit；VNC keysym 打印字符/Unicode/修饰键/方向键/功能键/数字键盘映射 | 通过（DockmoorUITests 37 tests / 6 suites + DockmoorFramesTests 9 tests / 2 suites，合计 46 tests / 8 suites） |
| App 构建与打包 | `./Scripts/build-mac.sh` 重新打包/签名；`DockmoorVNCHelper 0.2.0` 自检；`codesign --verify --deep --strict build/Dockmoor.app`；H4 UI 接入（主机菜单入口、VNC 连接 Sheet、强制隧道提示、VNC 标签画面/键鼠、连接中/失败浮层、重新连接、状态栏、禁止分屏、关闭清理）随 App 编译通过 | 通过（未做窗口点击级 GUI 自动化） |
| Go 质量门 | `gofmt -l Core` 无输出；`go vet ./...`；`go test -count=1 ./...`；`go test -race -count=1 ./internal/vnc ./internal/rpc`；Linux/Windows `go build ./cmd/dockmoord` 交叉编译 | 全部通过 |
| 回归 | `validate-vnc-helper.sh`、`validate-vnc-h2.sh`、`validate-vnc-h3.sh`、`validate-rdp-helper.sh`、`validate-rdp-session.sh`、`validate-telnet-g3.sh` 以及 `validate-vnc.sh` 一键回归 | 通过，无残留进程/临时目录 |
| 清理与数据隔离 | H3 结束断言 helper pid 消失、ssh `-L` 进程消失、`session.get` 返回会话不存在、`forward.list` 为空；脚本结束无残留帧环目录；真实 `hosts.db`/`known_hosts` 哈希不变；`dockmoord` 经 `shutdown` 退出码 0 | 通过 |

## 4. H3 会话内存采样（320×200，单会话）

采样条件：`DOCKMOOR_VNC_MEMORY_REPORT=1 ./Scripts/validate-vnc-h3.sh`，临时 HOME 下真实 `dockmoord` + 本机 sshd + LibVNCServer 测试服务器（320×200 无认证）；RSS 来自 `ps -o rss= -p <pid>`，在脚本阶段点采样（非高频峰值采样，非正式基准）。两次连续运行结果：

| 阶段 | Run 1 daemon RSS | Run 2 daemon RSS | helper RSS（两次） |
| --- | ---: | ---: | ---: |
| 启动后基线（握手后、未创建 VNC 会话） | 12,304 KiB（约 12.02 MiB） | 12,592 KiB（约 12.30 MiB） | — |
| 首帧已收到（运行中） | 14,512 KiB（约 14.17 MiB） | 14,576 KiB（约 14.23 MiB） | 3,072 KiB（约 3.0 MiB） |
| 周期脏块已收到（运行中） | 14,688 KiB（约 14.34 MiB） | 14,752 KiB（约 14.41 MiB） | 3,072 KiB（约 3.0 MiB） |
| 会话关闭、helper/ssh 退出后 | 14,352 KiB（约 14.02 MiB） | 14,464 KiB（约 14.12 MiB） | — |

解读：在 320×200 小画面下，helper RSS 约 3.0 MiB；`dockmoord` 从基线到首帧/脏块约增加 2.1–2.2 MiB，会话关闭后回落到约 14 MiB，仍比启动基线高约 1.8–2.0 MiB（Go 运行时堆/内存页保留，未做长时 soak，不能据此断言长期零增长）。本采样只覆盖单会话短时运行与 320×200 画面，未覆盖 1080p/4K 大画面、长时间或并发 VNC 会话；Swift App 进程内存未采样。

## 5. 已知限制

1. **未连接外部真实 VNC 主机**：自动化使用本机 LibVNCServer 0.9.15 测试服务器，未覆盖 TigerVNC、x11vnc、RealVNC、UltraVNC、macOS 屏幕共享等不同服务器/编码/安全类型/桌面环境的差异，也未覆盖真实广域网延迟、丢包、NAT 超时、SSH 跳板机限制或服务器端分辨率动态变化。
2. **未做 GUI 点击级自动化**：H4 的主机菜单、VNC 连接 Sheet、`known_hosts` 提示、VNC 标签画面显示、键鼠输入、连接中/失败浮层、“重新连接”、状态栏与关闭确认仅通过 Swift 单测、模型测试、流测试、编译打包验证；真实 App 窗口交互需人工点验。
3. **真实 daemon 的 VNCAuth/Keychain 路径未直接端到端**：H3 真实 daemon 端到端使用无认证 VNC 服务端，避免读写真实 Keychain；VNCAuth 密码经 fd 3 注入路径由 Go fake-tunnel/fake-credential 集成测试与 H2 helper 集成测试覆盖，Swift 凭据状态只读模型由单测覆盖；尚未在真实 App UI 中验证“保存密码 → hostId 读取 → VNC 认证”全链路。
4. **输入范围有限**：`FrameVNCInput` 仅定义键盘 keysym 与指针按钮掩码/坐标，**不支持滚轮**、剪贴板、文件传输、音频或特殊扩展键；指针按钮掩码仅低 5 位。
5. **画面尺寸必须预先精确匹配**：`width`/`height` 必须等于远端 VNC framebuffer，否则 helper 返回 `resolution_mismatch`；当前 UI 默认 1920×1080，不自动探测或协商远端分辨率，用户需按实际桌面尺寸填写。
6. **SSH 隧道安全前置条件**：使用系统 `ssh -L` 且 `StrictHostKeyChecking=yes`、`ExitOnForwardFailure=yes`，依赖已有 `known_hosts` 信任与 SSH 允许 TCP 转发；UI 未提供首次主机密钥确认流程，未知主机密钥会以 SSH 隧道失败提示结束。
7. **单窗格限制**：VNC 标签暂不支持分屏；SSH 隧道和 helper 随会话关闭/失败清理。
8. **动态库依赖**：`DockmoorVNCHelper` 动态链接本机 Homebrew `libvncserver 0.9.15`（GPL-2.0-or-later），未将 dylib 复制进 `.app`；保留“dylib built for newer macOS”链接告警。分发到其他 Mac 前需解决固定版本打包/许可证问题。
9. **采样口径**：RSS 采样仅为 320×200 单会话短时运行的两个点样本（非连续峰值、非长时），未采集 Swift App 进程/OS footprint；不能替代长时间稳定性与性能基准。

## 6. 外部真实 VNC 主机人工验收清单（后续人工执行）

准备一台可通过 SSH 访问、且 SSH 主机侧可达 VNC 服务的真实主机（例如启用 TigerVNC/x11vnc 的 Linux，或 macOS 屏幕共享），确保该 SSH 主机已存在于本机 `~/.ssh/known_hosts`（或使用已信任的 `~/.ssh/config` Host 别名），并在 Dockmoor 主机库中保存对应主机（若 VNC 需要密码，在主机编辑中保存 Keychain 密码）。逐项检查：

- [ ] 主机菜单/右键菜单出现“通过 VNC 连接…（SSH 隧道）”；Sheet 显示 SSH 隧道主机、`SSH 目标`、远端 VNC 默认 `127.0.0.1:5900`、期望宽高与 Keychain 凭据状态；非法端口/主机/尺寸/以 `-` 开头目标不能提交。
- [ ] 按远端真实 framebuffer 填写宽高并连接；标签进入 connecting，状态栏显示“正在通过 SSH 隧道连接 VNC…”，成功后显示“VNC 已连接（SSH 隧道）”与右上角“VNC · SSH 隧道”徽标。
- [ ] 画面按 aspect-fit 显示且随窗口缩放不拉伸/不裁切；确认首帧与远端桌面一致。
- [ ] 用 `ps`/`lsof` 核对存在 `ssh -L 127.0.0.1:<local>:127.0.0.1:<remotePort>`（或对应 remoteHost），helper 只连接本地 `127.0.0.1` 端口；`forward.list` 不出现该内部隧道。
- [ ] 键盘：字母/数字/Shift、Ctrl+C、Tab、Backspace、Delete、方向键、Home/End、PageUp/PageDown、F1–F12、修饰键在远端行为正常；如远端支持 UTF-8，测试中文/符号输入（Unicode keysym）并记录输入法差异；注意当前不支持滚轮。
- [ ] 鼠标：移动、左键、右键、中键/双击/拖拽在远端坐标正确且无偏移；记录远端高 DPI/缩放场景下的表现。
- [ ] 认证失败场景：清空/改错 Keychain 密码 → 提示 `authentication_failed` 或 `password_required`；未知 SSH 主机密钥 → 提示 SSH 隧道建立失败并说明检查 `known_hosts`；错误画面尺寸 → 提示 `resolution_mismatch`；均无残留 helper/ssh/帧环。
- [ ] 运行中断开：停止远端 VNC 服务、断开 SSH 或杀掉 ssh 进程 → 当前标签进入“VNC 连接已断开”失败浮层，显示原因与“重新连接”；点击“重新连接”仅重连当前标签，不影响其他标签；VNC 标签不能分屏。
- [ ] 关闭 VNC 标签/窗格弹出“VNC 会话（SSH 隧道）”确认；关闭后核对 helper、ssh 转发进程、`dockmoor-vnc-ring-*` 临时目录均消失，`session.get` 返回会话不存在。
- [ ] 检查 App 日志、daemon 日志、RPC 请求、进程 argv/env、主机库文件与帧环临时目录中均无 VNC 明文密码。
- [ ] 长连接保持至少 10–30 分钟并在此期间移动鼠标/输入命令/切换标签，观察画面响应、内存变化与断线表现；记录远端 VNC 服务端类型/版本、编码、色彩深度、认证类型与发现的问题。

## 7. 后续项

- 外部真实 VNC 主机人工验收与 VNC GUI 点击级验收（清单见第 6 节）。
- 可选增强：VNC 滚轮输入协议与实现、远端 framebuffer 自动探测/尺寸预设、SSH 首次主机密钥确认整合、VNC 分屏、长时间稳定性/并发采样。
- 阶段 I 稳定性/安全审计尚未开始；RDP F4 可选增强与外部 Windows 主机人工验收、Telnet 外部主机人工验收仍待执行。
