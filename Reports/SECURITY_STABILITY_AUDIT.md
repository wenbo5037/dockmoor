# 阶段 I1：Go 内核稳定性与安全基线审计

日期：2026-12-23
范围：`Core/internal/rpc`、`internal/credentials`、`internal/platform`、`internal/security`，以及 SSH / RDP / VNC / SFTP 的凭据与进程边界抽查。
结论：完成 3 项内核 IPC / 凭据内存卫生加固，新增 7 个回归测试与一键验证脚本；Go 全量测试、竞态测试、Linux/Windows 交叉编译、App 打包签名与 Swift 46 个测试全部通过。

## 1. 本阶段发现并修复

| 编号 | 位置 | 风险 | 修复 | 回归测试 |
| --- | --- | --- | --- | --- |
| S1 | `Core/internal/rpc/server.go` | 控制连接写 JSON-RPC 响应没有写超时；对端不读取大响应时服务端 goroutine 可能永久阻塞在 `Write` | 新增 `writeControlResponse`：写前设置 `controlWriteTimeout = 5s`，写完或失败后清除写截止时间；正常响应与 `CodeMessageTooLarge` 错误响应均走该路径 | `TestWriteControlResponseSetsAndClearsDeadline`、`TestWriteControlResponseClearsDeadlineOnError` |
| S2 | `Core/internal/rpc/server.go` | IPC 连接只增不减地上限跟踪；异常同 UID 客户端可打开大量连接耗尽 fd / goroutine | 新增 `defaultMaxConnections = 128`，`trackConn` 达到上限时记录日志并拒绝（直接关闭），连接退出后释放名额；`Close` 与原有清理逻辑不变 | `TestTrackConnEnforcesLimit`、`TestNewServerSetsDefaultConnectionLimit`、`TestServerRejectsConnectionsOverLimit` |
| S3 | `Core/internal/credentials/keychain_darwin.go` | `Set` 用 `secret + "\n" + secret + "\n"` 产生不可清零的字符串副本；`security` 失败/超时/输出溢出路径未清零 stdout 缓冲，密码可能残留在堆内存 | `Set` 改用可清零字节切片并使用 `defer clearBytes`；`run` 改为接收 `[]byte`；失败、超时、输出超限与非零退出路径调用 `limitedBuffer.clear()` 清零 stdout | `TestKeychainStoreErrorsClearSecretStdout`、`TestLimitedBufferClear` |

未修改协议、RPC 方法集合、helper 协议、文件格式或 UI 行为；`credential.set` 仍是唯一写入 Keychain 的 RPC。

## 2. 已核验的安全控制

- **本地 IPC 边界**：Unix socket 必须绝对路径且 ≤103 字节；拒绝抢占活跃监听、不删除非 socket 文件；创建后 chmod 0600；对端 UID 必须等于 `os.Getuid()`；首字节探测超时 5 秒；握手前仅允许 `handshake`；单条控制消息硬上限 1 MiB；`Close` 关闭监听与全部活动连接。
- **凭据不进入 argv / env / 文件 / 日志**：Keychain 通过 stdin 两次输入密码（`add-generic-password ... -w`），fake `security` 测试断言 argv/env 均无密码；SSH askpass 从 fd 3 读取单行（≤4096 字节，逐字节读取、不预读、清零缓冲）；VNC/RDP helper 经 fd 3 传密码（2 字节长度 + 原文，≤1024 字节，拒绝 NUL）；helper 环境仅保留 `LC_ALL=C` 与最小 `HOME`/`TMPDIR`（RDP 另加 0700 临时 `XDG_CONFIG_HOME`）；错误文本经 `security.Redact` 脱敏。
- **会话与 helper 隔离**：helper 使用绝对路径 + 参数数组启动、每进程只连接一次、仅允许 `127.0.0.1`；VNC 强制 SSH 隧道并固定 `StrictHostKeyChecking=yes`、`ExitOnForwardFailure=yes`、`BatchMode=yes` 等选项；共享内存帧环文件校验当前用户所有、0600、普通文件与预期大小；会话密码在 `run()` 启动后清空并在退出时清零。
- **数据目录与配置权限**：应用数据目录 0700、文件 0600；控制连接 socket 0600；ControlMaster 目录 0700 / socket 0600；settings / themes / hosts.db 原子写入与权限检查已有单测覆盖。
- **技术与依赖约束**：业务、会话、协议、存储与安全逻辑均在 Go 内核；Swift 仅使用 SwiftUI + AppKit；本轮 `swift test` 在缺少 SwiftUIMacros 的 CLT 工具链上编译通过，说明未使用 `@State` / `@Binding` / `@Bindable` 宏；未引入 WebView / SwiftData / Electron / Tauri / Flutter / Qt / Rust。

## 3. 验证记录

- `./Scripts/validate-core-hardening.sh`：通过（`gofmt` 无输出、`go vet ./...`、`go test -count=1 ./internal/rpc ./internal/credentials ./internal/platform ./internal/security`、`go test -race -count=1 ./internal/rpc`、Linux/Windows 交叉编译 `dockmoord`）。
- `cd Core && go test -count=1 ./...`：全部包通过。
- `./Scripts/build-mac.sh`：通过，`build/Dockmoor.app` 重新编译、签名并通过 `DockmoorVNCHelper 0.2.0` / `DockmoorRDPHelper 0.3.0` 自检。
- `cd App && swift test`：46 个测试 / 8 个套件通过（DockmoorUITests 37/6 + DockmoorFramesTests 9/2）。
- `./Scripts/validate-vnc-h3.sh`：通过，真实 `dockmoord` + 本机 sshd + LibVNCServer 测试服务器端到端回归正常（VNC 首帧/脏块、键鼠输入、关闭与清理）。

## 4. 残余风险与后续项

- **同 UID 信任边界**：IPC 只校验对端 UID，不隔离同一用户下的其他进程；受入侵的同用户进程仍可握手调用 RPC。这是本地桌面应用的既定模型，不等同于抵御同用户恶意软件。
- **内存清零是尽力而为**：Go 字符串不可变，`credential.set` 的 JSON 请求体、Keychain `Get` 返回的字符串、askpass 与 helper 内部的字符串/库副本无法保证全部清零；`security` / LibVNCServer / FreeRDP 等第三方进程或动态库内部内存不在控制范围内。
- **RPC 传输形态**：密码通过 0600 Unix socket 上的 JSON-RPC 传输，JSON 解析会产生临时副本；只允许同 UID，不提供跨用户传输或磁盘落盘。
- **符号链接**：应用数据目录由 `MkdirAll` + `Chmod` 准备，I1 时未拒绝符号链接；I4 已在最终路径增加 `Lstat` 拒绝符号链接/非普通文件（父路径符号链接如 `/tmp` 仍允许），同 UID TOCTOU 仍未完全消除。
- **长时稳定性**：本阶段只验证单次回归与竞态，尚未做长时间运行、反复连接/断开、并发连接压测下的 fd / goroutine / RSS 泄漏曲线；建议作为阶段 I 后续项。
- **完整安全审计（I4）**：本轮是内核关键路径基线审计，尚未逐行证明全部日志调用、helper C 代码内存安全与外部真实 VNC/RDP/Telnet 主机人工验收。
