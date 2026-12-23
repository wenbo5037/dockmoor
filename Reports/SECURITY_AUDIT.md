# 阶段 I4：Dockmoor 安全审计报告

日期：2026-12-23
范围：Go 内核（IPC、凭据、进程、存储、SSH/SFTP/Telnet/RDP/VNC/serial/forward）、helper 进程与 C 代码、Swift UI 技术约束。
方法：逐项代码审阅 + 静态约束扫描（`Scripts/audit-security.py`）+ 安全关键包单测/竞态测试（`Scripts/validate-security-audit.sh`）+ 既有端到端回归。
结论：完成 1 项文件系统边界加固（私有目录/文件拒绝符号链接），新增 3 个测试与 8 项静态安全约束扫描；安全关键包单测/竞态、全量 Go 测试、生命周期回归、VNC H3 真实端到端、App 打包签名与 Swift 测试全部通过。未发现可直接远程利用或跨用户提权的问题；主要残余风险集中在同 UID 信任边界、Go/第三方库内存清零与外部真实主机人工验收。

## 1. 本阶段发现与修复

| 编号 | 位置 | 风险 | 修复 | 回归测试 |
| --- | --- | --- | --- | --- |
| F1 | `Core/internal/platform/platform.go` | `EnsurePrivateDir` / `EnsurePrivateFile` 使用 `os.Stat` / `os.OpenFile` / `os.Chmod`，若最终路径被替换为符号链接会跟随目标并修改目标权限（此前 I1 报告列为残余风险） | `EnsurePrivateDir` 在 `MkdirAll` 后改用 `os.Lstat`，拒绝最终路径为符号链接或非目录，再 chmod 0700；`EnsurePrivateFile` 在打开前后两次 `Lstat` 拒绝符号链接与非普通文件，再 chmod 0600 | `TestEnsurePrivateDirRejectsSymlink`（目标权限保持 0755）、`TestEnsurePrivateFileRejectsSymlink`（目标内容与 0644 权限均不变）、`TestEnsurePrivateFileRejectsDirectory` |

说明：Lstat 检查不是原子操作，但本机威胁模型中应用数据目录为 0700 且攻击者需同 UID；同 UID 本身已是 IPC 信任边界内主体。

## 2. 安全控制核验矩阵

| 领域 | 已核验控制 | 证据/测试 |
| --- | --- | --- |
| 本地 IPC 认证与边界 | socket 路径必须绝对且 ≤103 字节；仅删除失效 socket 不删非 socket 文件；权限 0600；对端 UID 必须等于 `os.Getuid()`；握手前仅允许 `handshake`；单条控制消息 ≤1 MiB；首字节探测超时 5s；首条控制请求/流 Attach 超时 10s；控制响应写超时 5s；并发连接上限 128 | `internal/platform`、`internal/rpc` 测试；I1/I2 验证脚本；`server_hardening_test.go` |
| 协议帧解析 | 流帧严格区分控制/流魔数；帧头魔数/类型/长度校验；单帧载荷 ≤256 KiB；VNC Begin 52 字节校验、Chunk ≤256 KiB、BGRA8888 尺寸上限 7680×4320 | `internal/rpc`、`internal/vnc` 测试；H3 端到端 |
| 凭据存储与注入 | Keychain 只用 stdin 两次输入密码，不进入 argv/env；错误/超时/溢出清 stdout 缓冲并使用 `security.Redact`；SSH askpass 从 fd 3 逐字节读单行（≤4096，清零）；RDP/VNC helper 经 fd 3 传 2 字节长度+原文（≤1024，拒绝 NUL，写后清零临时帧）；helper 环境仅 `LC_ALL=C` + 最小 `HOME`/`TMPDIR`（RDP 另有 0700 `XDG_CONFIG_HOME`）；VNC/RDP 会话启动后清空内存中的 password 副本 | `internal/credentials`（含 fake `security` 无 argv/env 泄漏断言）、`internal/ssh/askpass_test.go`、`internal/rdp`、`internal/vnc` 测试；I1 审计 |
| 进程执行边界 | 所有外部命令使用绝对路径 + 参数数组，不经过 shell；静态扫描确认生产 Go 代码无 `sh/bash/zsh -c` 调用；helper C 代码无 `system/popen/exec*`；Go `exec.Command` 附近未出现 password/secret/token 变量；`CloseAll` 有界等待子进程退出；SIGTERM/SIGINT/RPC shutdown/SIGKILL 后子进程回收且陈旧 socket 可重启 | `audit-security.py`；`validate-core-lifecycle.sh`；`internal/session` 测试 |
| SSH / 端口转发 / SFTP | 目标/用户校验拒绝 `-` 开头、`@`、`/`、`\`、空白/控制字符；配置文件必须绝对路径普通文件；会话强制 `StrictHostKeyChecking=yes`；主机密钥预检写入/匹配 known_hosts；ControlMaster socket 0700/0600；端口转发与 SFTP 使用参数数组与最小环境 | `internal/ssh`、`internal/forward`、`internal/sftp` 测试；`audit-security.py` |
| 文件与本地路径 | 应用数据/运行/ControlMaster 目录 0700，数据库/文件/Unix socket 0600；私有目录/文件拒绝符号链接（I4）；Unix 上私有文件/目录以 `O_NOFOLLOW` 打开并在同一 fd 上 `Fstat` 校验类型与 `Fchmod` 收紧权限，消除最终路径 `Lstat→chmod` 竞争（I6）；SFTP 下载 `.part`、断点元数据与上传源文件统一走 `OpenPrivateFileNoFollow`（I8）；SFTP 单文件/递归传输拒绝本地目标符号链接与目录、拒绝远端源符号链接、递归深度 ≤64 / 条目 ≤10000、下载先写同目录临时文件再原子提交、临时/续传元数据 0600 | `internal/platform`（I4 3 + I6 5 + I8 3 测试）、`internal/storage`、`internal/sftp` 测试（含 `TestDownloadResumeMetaRejectsSymlink`） |
| 网络协议安全 | VNC helper 仅允许连接 `127.0.0.1`，内核强制经 SSH 本地端口转发（`ExitOnForwardFailure=yes`、`BatchMode=yes`、固定 `ControlMaster=no` 等）；RDP 禁止旧式 RDP Security，证书指纹需 UI 确认；Telnet 默认关闭，需显式 `telnet.setEnabled(confirmInsecure=true)` 且每次连接确认；Mosh/WebView 等未引入 | `internal/vnc`、`internal/rdp`、`internal/telnet`、`internal/rpc` 测试；H3 真实 sshd+LibVNCServer 回归；Telnet G3 历史端到端 |
| 架构与依赖约束 | Swift 仅 SwiftUI + AppKit，无 `WebKit`/`SwiftData`/`Electron`/`Tauri`/`Flutter`/`Qt`，源码无 `@State`/`@Binding`/`@Bindable` 宏；SwiftPM 仅依赖 SwiftTerm 1.11.2；Go 模块无禁用框架 | `audit-security.py` 扫描 50 个 Swift 源文件、87 个 Go 生产源文件、6 个 helper `.c/.h` 文件、`Package.swift`、`go.mod` |

## 3. 自动化验证结果

- `./Scripts/validate-security-audit.sh`：通过。
  - `audit-security.py`：8 项静态检查全部满足（Swift UI 约束、SwiftPM 依赖、Go shell 约束、Go `exec.Command` 凭据参数静态检查、平台权限常量、平台符号链接拒绝检查、Go 模块禁用依赖、helper C 约束）。
  - `go test -count=1 ./internal/platform ./internal/rpc ./internal/credentials ./internal/security ./internal/ssh ./internal/forward ./internal/vnc ./internal/rdp ./internal/storage ./internal/sftp`：全部通过。
  - `go test -race -count=1 ./internal/platform ./internal/rpc ./internal/credentials ./internal/ssh ./internal/security`：全部通过。
- `./Scripts/validate-core-hardening.sh`：通过（gofmt、go vet、关键包测试、RPC 竞态、Linux/Windows 交叉编译）。
- `cd Core && go test -count=1 ./...`：全部包通过（含 I4 新增 platform 测试）。
- `./Scripts/validate-core-lifecycle.sh`：SIGTERM/SIGINT/RPC shutdown/SIGKILL 与陈旧 socket 重启全部通过。
- `./Scripts/validate-vnc-h3.sh`：真实 `dockmoord` + sshd + LibVNCServer 端到端回归通过。
- `./Scripts/build-mac.sh`：重新打包签名通过，RDP/VNC helper 自检正常。
- `cd App && swift test`：46 tests / 8 suites 通过。

## 4. 残余风险

- **同 UID 信任边界**：IPC 仅校验对端 UID；同一用户下的其他进程可通过握手调用 RPC。这是本机桌面应用模型，不防御同用户恶意软件。
- **内存清零不彻底**：Go 字符串不可变；`credential.set` 的 JSON 解码副本、Keychain `Get` 返回字符串、SSH secret 字符串与 helper/FreeRDP/LibVNCServer 内部副本无法保证全部清零；VNC helper `vnc_get_password` 返回给 LibVNCClient 的 malloc 副本由第三方库释放，未由项目清零。
- **TOCTOU 与同用户竞争**：I6 已将 `EnsurePrivateDir` / `EnsurePrivateFile` 的最终路径收紧为 Unix `O_NOFOLLOW` 打开 + 同 fd `Fstat`/`Fchmod`（详见 `Reports/FILESYSTEM_HARDENING.md`），最终组件 `Lstat→chmod` 竞争已消除；SFTP 本地临时文件/断点元数据/上传源文件已在 I8 统一改为 `OpenPrivateFileNoFollow`；父目录链未逐级 `openat`、SFTP 目标提交校验与 `ListenIPC` 陈旧 socket 清理仍是检查后操作，Windows 回退分支仍为路径级检查，同 UID 竞争未完全消除。
- **第三方代码**：FreeRDP 3.35.0、LibVNCServer/LibVNCClient 0.9.15、SwiftTerm 1.11.2 与系统 `ssh`/`security` 的内部内存安全与解析行为未做形式化审计；VNC/RDP helper 依赖 Homebrew 动态库，未打包分发。
- **解析器模糊测试覆盖有限**：I5 已为 RPC 控制 JSON、RPC 二进制流帧、VNC/RDP Begin 元数据与帧环头加入 6 个 Go fuzz 目标与 `Scripts/validate-fuzz.sh` 短时门槛（详见 `Reports/FUZZ_VALIDATION.md`），但默认只跑 3s/目标，未覆盖 helper C 代码与第三方库内部解析，不等价于长时间 fuzzing 或形式化证明。
- **异常退出与外部主机**：SIGKILL 后后代进程回收依赖 PTY 主端关闭与 SIGHUP 语义；外部真实 VNC/RDP/Telnet 主机、GUI 点击级人工验收与更长时外部主机 soak 尚未执行。
- **审计性质**：本报告为基于代码与自动化测试的安全审计，不等价于形式化验证或独立第三方渗透测试。

## 5. 后续建议

1. ~~为 RPC JSON 解析、流帧解码、VNC/RDP 帧环解析增加 Go fuzz harness（`go test -fuzz` 短时门槛）。~~ I5 已完成：见 `Reports/FUZZ_VALIDATION.md`；可在发布前用更长 `DOCKMOOR_FUZZ_TIME` 加强，并在新增协议解析入口时同步补充目标。
2. 在外部真实主机与 GUI 层面完成 VNC/RDP/Telnet 人工验收（沿用各验证报告清单）。
3. ~~如需进一步收紧同 UID 竞争，可在 Unix 上用 `O_NOFOLLOW` 打开私有文件并对目录使用 `openat`/`fstatat` 校验。~~ I6 已完成 Unix 最终路径 `O_NOFOLLOW` + fd `Fstat`/`Fchmod`（见 `Reports/FILESYSTEM_HARDENING.md`）；父目录链逐级 `openat` 与 Windows reparse point 句柄加固可按需继续。
4. 对 RDP/VNC helper 的动态库版本与打包策略做发布前确认。
