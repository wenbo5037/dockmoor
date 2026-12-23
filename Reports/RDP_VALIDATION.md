# Dockmoor RDP 真实验证报告（F5）

- 报告日期：2026-12-23
- 验证对象：`build/Dockmoor.app`（版本 `0.1.0 (1)`，arm64，ad-hoc Hardened Runtime 签名通过）
- 验证环境：macOS 27.3 arm64；Go 1.27.5；Swift 6.4.4；FreeRDP 3.35.0（Homebrew 固定版本）
- helper：`DockmoorRDPHelper 0.3.0 (protocol 1, FreeRDP 3.35.0)`，`--self-test` 通过
- 复现命令：`./Scripts/validate-rdp-f5.sh`（执行前先运行 `./Scripts/build-mac.sh`）

## 1. 结论

Dockmoor 的 RDP 链路已在本机真实 RDP 服务端（FreeRDP `freerdp-shadow-cli` 3.35.0，NLA+TLS/TLS/旧式 RDP Security 均由其真实协议栈实现）上完成 F1–F4 全链路验收：helper 握手与共享内存帧环、连接与证书确认/拒绝、离屏帧与脏矩形、键鼠/Unicode/滚轮输入、Go 会话生命周期与 RPC、二进制帧流、helper 崩溃清理、4K 会话、后台降帧以及 RDP/RPC 竞态测试均通过；1080p 与 4K 首帧延迟和 helper 内存占用已采样。

**边界说明**：本轮未连接外部独立 Windows / Windows Server / 云主机 RDP 服务，也未进行真实 App 窗口的点击级 UI 自动化；`session.create(kind:"rdp")` 的 RPC 真实验证使用 Go 测试进程内的假凭据存储，避免读写用户真实 Keychain 与 `~/Library/Application Support/Dockmoor`。因此本报告证明的是“真实 RDP 协议服务 + 真实 helper + 真实 Go 内核/Unix socket 二进制流”的完整链路，不等同于外部 Windows 生产主机兼容性认证或完整 GUI 端到端验收。

## 2. 验证服务端与隔离措施

- 服务端：`/opt/homebrew/opt/freerdp/bin/freerdp-shadow-cli`，仅绑定 `127.0.0.1`，临时 SAM 账号 `test` / `TESTDOM` / `secret`（`winpr-hash` 在临时目录生成）。
- 端口：`13389`（NLA+TLS 多场景）、`13390`（TLS-only）、`13391`（仅旧式 RDP Security）、`13392`（帧/输入）、`13393`（会话/RPC/4K）、`13395`（内存采样）；每个脚本启动前检查端口空闲，结束后关闭 shadow。
- 输入隔离：所有 shadow 以 `-may-interact` 启动，只观察客户端输入，不向本机桌面注入键鼠。
- 数据隔离：未修改真实 `~/Library/Application Support/Dockmoor`；RPC 测试使用进程内 fakeSecretStore 向 `host:1` 注入测试密码，不触碰真实 Keychain。
- 残留检查：全部脚本结束后无残留 `DockmoorRDPHelper` / `freerdp-shadow-cli` 进程与 `dockmoor-rdp-ring-*` 临时目录。

## 3. 验收矩阵与实测结果

| 范围 | 覆盖内容 | 结果 |
| --- | --- | --- |
| F1 helper | `--version` / `--self-test`；Go 经真实 pipe 启动 helper 完成 hello→init→ready；共享内存帧环映射、槽位元数据/像素读写、ping、shutdown 清理；错误启动路径 | 通过（`validate-rdp-helper.sh`） |
| F2 连接与安全 | NLA+TLS 成功并触发证书指纹回调；TLS-only 成功；拒绝服务器证书 → `certificate_rejected`；错误密码 → `authentication_failed`（Logon failed）；仅旧式 RDP Security → `security_negotiation_failed` 且不回退；不可达端口清晰报错；证书确认期间取消并清理 | 通过（`validate-rdp-connect.sh`，7 场景） |
| F3 帧与输入 | 1920×1080 BGRA32 首帧 `8,294,400` 字节且非零；后续帧 `seq=1→2`、脏矩形 `(0,0 1710×1080)`、`full=false`；键盘/Unicode/鼠标移动/点击/滚轮经 helper 转发；三缓冲与清理 | 通过（`validate-rdp-frames.sh`） |
| F4 会话/RPC/流 | 证书拒绝 → `failed(certificate_rejected)` 且流 `Error+Exit(-1)`；接受证书 → running + 首帧 + 脏矩形 + 输入；`SIGKILL` helper → `failed` + `Error+Exit(-1)` + PID 消失；RPC `session.create(kind:"rdp")`（hostId 取密）→ `rdpCertPending/Decision` → `FrameRDPBegin(0x10)+Chunk(0x11)` 重组 → `FrameRDPInput(0x12)` → `session.close` 后 `Exit(0)`；4K `3840×2160` 首帧 `33,177,600` 字节 | 通过（`validate-rdp-session.sh`） |
| 并发安全 | `go test -race -count=1 ./internal/rdp ./internal/rpc` 与全量 Go 测试/竞态测试/跨平台编译 | 通过 |
| Swift 侧 | `swift build`；`swift test` **34 tests / 5 suites**（`DockmoorUITests` 27 / 4 suites + `DockmoorFramesTests` 7 / 1 suite）；`./Scripts/build-mac.sh` 与 `codesign --verify --deep --strict build/Dockmoor.app` | 通过 |

## 4. 1080p / 4K 首帧与内存采样

采样条件：本机 loopback 上的 NLA+TLS shadow，单个会话从调用 `rdp.NewSession` 起计时，包含 helper 启动、连接、证书决策（脚本每 10ms 轮询）、首帧读取；RSS 为 `ps -o rss= -p <helper_pid>` 采样值；Go 堆为测试进程 `runtime.MemStats.HeapAlloc`（非 daemon 进程数）。以下为单次运行结果，仅用于量级参考，不是基准测试：

| 档位 | 分辨率 | 首帧字节数 | 首帧耗时 | helper RSS | Go 测试进程堆 |
| --- | --- | ---: | ---: | ---: | ---: |
| 1080p | 1920×1080 | 8,294,400 | 86 ms | 41,168 KB（约 40.2 MiB） | 8.2 MB |
| 4K | 3840×2160 | 33,177,600 | 83 ms | 95,712 KB（约 93.5 MiB） | 31.9 MB（含测试进程持有首帧切片） |

解读：4K 的帧缓冲与三缓冲共享内存显著抬高 helper 与读取侧堆占用（约为 1080p 的 2.3 倍 RSS、3.9 倍测试进程堆）；因此保持“默认 1080p、仅在聚焦时由用户显式切换 4K”的产品约束是合理的。采样退出后 helper PID 均已消失，无残留进程/帧环目录。

## 5. 本轮发现与已知限制

1. **未验证外部 Windows 主机**：FreeRDP shadow 验证的是标准 RDP 协议路径（CredSSP/NLA、TLS、证书、GDI 离屏绘制与输入 PDU），但无法覆盖真实 Windows 组策略、域控 NLA 细节、多显示器/DPI 缩放、真实桌面重绘频率、广域网高延迟/丢包与 NAT 超时。
2. **未验证真实 Windows 客户端行为差异**：例如 Windows Server 对客户端分辨率、颜色深度、证书主题与 NLA 参数的额外约束。
3. **未进行 GUI 点击自动化**：Swift 侧由协议/流/画面单测与 release 构建覆盖；真实窗口中的鼠标键盘转发、工具栏 4K 切换、证书浮层与状态栏显示仍建议人工点验一次（尤其连接外部主机时）。
4. **动态库依赖**：helper 动态链接本机 Homebrew FreeRDP 3.35.0，未将 dylib 复制进 `.app`；分发到其他 Mac 前需解决固定版本打包（F1 已记录）。
5. **可选增强未做**：RDP 分屏、自动重试/退避、失焦自动降回 1080p 仍为 F4 可选增强，不在 F5 验收范围内。
6. **安全默认不变**：每次连接仍必须由用户确认服务器证书，不持久化指纹；默认关闭文件重定向、剪贴板与文件传输；禁止回退旧式 RDP Security。

## 6. 外部真实 RDP 主机验收清单（后续人工执行）

准备一台可达的 Windows / Windows Server RDP 主机（TCP 3389，启用 NLA），在 Dockmoor 中新增主机并保存密码后逐项检查：

- [ ] 主机菜单“通过 RDP 连接…”进入 connecting，显示证书确认浮层；核对 SHA-256 指纹与服务器 `Get-ChildItem Cert:\LocalMachine\Remote Desktop` 一致。
- [ ] 拒绝证书：会话失败且提示 `certificate_rejected`，无 helper/shadow 残留。
- [ ] 接受证书：1080p 首帧出现 Windows 登录/桌面，鼠标、键盘、Unicode 与滚轮输入正常；底部状态栏显示 `RDP 已连接（1080p）`。
- [ ] 切换到其他标签/App 失焦：内核降为约 4 fps，切回后恢复流畅；不触发重连或新证书提示。
- [ ] 聚焦工具栏切到 4K：重新连接并再次要求确认证书；成功后显示 `RDP 已连接（4K）`；切回 1080p 同样重连确认。
- [ ] 切回本地标签后回到 RDP：画面继续刷新、键盘焦点可用。
- [ ] 断开/重启网络或远端注销：该标签进入失败/断开浮层，点击“重新连接”可恢复且不影响其他标签。
- [ ] 退出 App：helper 进程退出、帧环临时目录清理；检查系统日志与 App/daemon 日志无密码、证书私钥或剪贴板内容。
