# 阶段 I2：Go 内核 IPC 与会话 soak / 资源回收验证

日期：2026-12-23
范围：`Core/internal/rpc` 首消息超时加固，以及真实 `dockmoord` 上的控制连接循环、串行/并发本地 PTY 会话、半开 IPC 连接回收与 fd/RSS 采样。
结论：新增 IPC 首消息超时后，默认负载下 200 次控制连接、30 轮串行会话、8 路并发 × 64 KiB 输出与 4 条半开连接全部通过；两次运行结束时 fd 增长均为 0，最终 RSS 均 19.5 MiB（较基线 +7.2 MiB，为 Go 运行时初始堆增长，后续阶段保持平稳），daemon 正常关闭且无残留。

## 1. 本阶段加固与新增验证

- **IPC 首消息超时**：`Core/internal/rpc/server.go` 新增 `defaultFirstMessageTimeout = 10s`。
  - 控制连接：首个非空 JSON-RPC 请求必须在 10s 内完成，收到后清除读截止时间，已握手连接可正常长时间空闲。
  - 流连接：首帧 `FrameAttach` 必须在 10s 内到达，收到后清除读截止时间，终端/画面流可正常空闲。
  - 与 I1 的连接上限（128）配合，半开连接不会长期占用连接名额。
- **新增测试**（`Core/internal/rpc/server_hardening_test.go`）：
  - `TestControlConnectionFirstMessageTimeout`：只发 `{` 不换行，服务端在首消息超时后关闭连接。
  - `TestStreamConnectionFirstMessageTimeout`：只发流魔数 `0x00`，服务端在首消息超时后关闭连接。
  - `TestHandshakedConnectionSurvivesFirstMessageTimeout`：握手完成后空闲超过 `firstMessageTimeout` 仍可正常 `ping`。
- **soak 脚本**：
  - `Scripts/soak_core.py`：真实 Unix socket JSON-RPC/二进制流压测与资源采样（`ps` RSS + `/usr/sbin/lsof` fd 计数）。
  - `Scripts/validate-core-soak.sh`：临时 HOME + 当前源码构建的 `dockmoord`，结束后校验退出码 0、真实 `hosts.db` / `~/.ssh/known_hosts` 未修改。

## 2. 测试环境与隔离

- 环境：macOS arm64，Go 工具链与 Python 3；临时目录 `/tmp/dsXXXXXX` 作为 `HOME`，使用当前源码构建的独立 `dockmoord`。
- 隔离：不触碰真实 `~/Library/Application Support/Dockmoor`、真实 `~/.ssh/known_hosts` 与 Keychain；本地 PTY 会话仅运行 `/bin/zsh` 测试命令。
- 负载（默认参数，可由环境变量覆盖）：
  - 控制连接：200 次 `connect → handshake → ping → close`，8 线程并发。
  - 串行会话：30 轮本地 PTY 创建、执行 `printf` 标记命令、`session.close` 并读取 Exit 帧。
  - 并发会话：8 路各自创建本地 PTY，输出 64 KiB（`/dev/zero | tr` 转换为 `Q` 并精确计数）后关闭。
  - 半开连接：4 条，交替发送 `{`（控制半行）与单字节 `0x00`（流半帧），等待服务端首消息超时关闭（超时上限 15s）。
- 阈值：最终 fd 增长 ≤ 8；RSS 峰值增长 ≤ 64 MiB。

## 3. 两次运行结果

| 采样点 | Run1 RSS / fd | Run2 RSS / fd |
| --- | --- | --- |
| 基线（持久 RPC 握手后） | 12.4 MiB / 14 | 12.3 MiB / 14 |
| 200 次控制连接后 | 18.0 MiB / 14 | 17.9 MiB / 14 |
| 串行 10 轮 | 18.2 MiB / 14 | 18.1 MiB / 14 |
| 串行 20 轮 | 18.2 MiB / 14 | 18.1 MiB / 14 |
| 串行 30 轮 | 18.2 MiB / 14 | 18.1 MiB / 14 |
| 8 路并发 × 64 KiB 后 | 19.5 MiB / 14 | 19.4 MiB / 14 |
| 4 条半开连接回收后 | 19.5 MiB / 14 | 19.5 MiB / 14 |
| 最终（再等待 0.5s） | 19.5 MiB / 14 | 19.5 MiB / 14 |
| 峰值 RSS | 19.5 MiB | 19.5 MiB |
| fd 增长 / RSS 峰值增长 | 0 / 7.2 MiB | 0 / 7.2 MiB |

- 延迟：
  - Run1：串行创建 p50 2.5 ms、命令 p50 33.1 ms；并发总耗时 0.14s、创建 p50 15.6 ms、命令 p50 112.8 ms；半开连接最长 10.00s 关闭。
  - Run2：串行创建 p50 2.6 ms、命令 p50 34.4 ms；并发总耗时 0.18s、创建 p50 10.9 ms、命令 p50 158.4 ms；半开连接最长 10.00s 关闭。
- 结论：200 次控制连接后 RSS 因 Go 运行时堆增长跃升约 5.6 MiB，随后 30 轮串行会话保持稳定；并发阶段再增加约 1.3 MiB 后保持至最终，无持续爬升。fd 全程保持 14，说明控制连接、流连接、PTY 与半开连接均被回收。

## 4. 回归验证

- `./Scripts/validate-core-soak.sh`：两次连续运行全部通过，`dockmoord` 退出码 0，真实 `hosts.db` / `known_hosts` 未修改。
- `./Scripts/validate-core-hardening.sh`：通过（`gofmt`、`go vet`、关键包单测、`internal/rpc` 竞态、Linux/Windows 交叉编译）。
- `cd Core && go test -count=1 ./...`：全部包通过。
- `./Scripts/build-mac.sh`：通过，`build/Dockmoor.app` 重新打包签名并通过 RDP/VNC helper 自检。
- `cd App && swift test`：46 tests / 8 suites 通过（本轮未改 Swift）。
- `./Scripts/validate-vnc-h3.sh`：通过，真实 `dockmoord` + 本机 sshd + LibVNCServer 端到端回归正常。

## 5. 已知限制与后续项

- 本阶段为**短时 soak**（默认 200 次控制连接 / 30 轮串行 / 8 路并发 / 4 条半开连接），不是数小时长时压测；可按需通过环境变量放大负载。
- 会话压测使用本地 PTY；SSH / RDP / VNC / SFTP / 端口转发的外部主机长时并发压测仍需单独覆盖。
- 未从外部采集 Go goroutine 数（未暴露调试指标接口）；以 fd、连接回收、RSS 与关闭行为间接验证。
- RSS 采样为 `ps` RSS，包含 Go 运行时保留堆；数值变化不等价于精确堆内对象泄漏量。
- 半开连接超时为固定 10s（测试允许 15s 内关闭）；首消息完成后连接可无限空闲，符合持久控制连接与终端/画面流的使用方式。
- 完整 I4 安全审计、外部真实 VNC/RDP/Telnet 主机与 GUI 点击级人工验收仍待后续。
