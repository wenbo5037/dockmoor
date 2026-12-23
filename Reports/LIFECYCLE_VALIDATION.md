# 阶段 I3：dockmoord 信号/RPC 退出、活跃会话回收与陈旧 socket 重启验证

日期：2026-12-23
范围：`Core/internal/session` 的 `Manager.CloseAll` 退出等待加固，以及真实 `dockmoord` 在 SIGTERM / SIGINT / RPC shutdown / SIGKILL 下的活跃会话、子进程与陈旧 socket 行为。
结论：`CloseAll` 现在会在总时限 2s 内等待 PTY/SSH/串口/Telnet 会话进程退出并完成 `onFinish` 清理；4 种退出场景（含 3 个跑 `sleep 300` 的本地 PTY 会话、已 Attach 流、2 条半开 IPC 连接）全部通过，daemon 退出后无被跟踪子进程残留，同一 HOME 可在陈旧 socket 上重新启动并正常 `ping` / `shutdown`。

## 1. 本阶段改动

- **`Manager.CloseAll` 等待子进程退出**（`Core/internal/session/session.go`）：
  - 先对所有会话发送终止/取消，再以 `closeAllExitTimeout = 2s` 为总时限等待各会话 `exitCh` 关闭，确保 `waitLoop` 已回收子进程、`onFinish`（如 SSH ControlMaster 租约清理）完成后 `CloseAll` 才返回。
  - RDP / VNC 会话跳过 `exitCh` 等待，仍由各自 `Session.Close()` 清理 helper 与 SSH 隧道资源。
  - 超时只用于避免不可杀子进程拖住 daemon 退出；正常 SIGKILL 子进程后耗时在毫秒级。
- **测试更新**（`Core/internal/session/session_test.go`）：
  - `TestCloseAll` 在 `CloseAll` 返回后立即断言两个本地会话的 `exitCh` 已关闭，证明不会提前返回。

## 2. 新增验证脚本

- `Scripts/lifecycle_core.py`：
  - 启动真实 `dockmoord`（临时 HOME）→ 创建 3 个本地 PTY 会话并运行前台 `sleep 300` → 每条会话 Attach 流 → 额外打开 2 条半开 IPC 连接（只发 `{` / `0x00`）→ 根据场景发送 SIGTERM / SIGINT / SIGKILL 或调用 RPC `shutdown`。
  - 断言 daemon 退出码：SIGTERM / SIGINT / RPC shutdown 为 `0`，SIGKILL 为 `-9`；通过 `ps` / `pgrep -P` 收集 daemon 会话的 shell 与前台 `sleep 300` 进程，退出后 5s 内全部消失；检查日志包含正确的 `received signal` / `stopped` 标记。
  - 随后在同一 HOME 重新启动 daemon（覆盖陈旧 socket 文件被 `ListenIPC` 清理并重新监听的路径），验证 `ping` 成功并 RPC `shutdown` 退出码 0。
- `Scripts/validate-core-lifecycle.sh`：构建当前源码 `dockmoord`，依次运行 `sigterm`、`sigint`、`shutdown`、`sigkill` 四个场景；临时目录 `/tmp/dlXXXXXX`，结束校验真实 `hosts.db` / `~/.ssh/known_hosts` 哈希未变化。

## 3. 验证结果

- `./Scripts/validate-core-lifecycle.sh` 连续运行 2 次全部通过：
  - `sigterm`：3 会话 + 前台 sleep + 2 半开连接；daemon 退出码 0；日志含 `received signal terminated` 与 `stopped`；被跟踪子进程全部消失；同 HOME 重启 ping/shutdown 通过。
  - `sigint`：同上，退出码 0；同 HOME 重启通过。
  - `shutdown`：RPC `shutdown` 返回后退出码 0；同 HOME 重启通过。
  - `sigkill`：退出码 -9；PTY 主端由内核关闭后前台 shell/sleep 进程全部消失（无残留）；同 HOME 重启时陈旧 socket 被清理并恢复服务。
- `./Scripts/validate-core-hardening.sh`：通过（`gofmt`、`go vet`、关键包单测、`internal/rpc` 竞态、Linux/Windows 交叉编译）。
- `cd Core && go test -count=1 ./...`：全部包通过（`internal/session` 含更新后的 `TestCloseAll`）。
- `./Scripts/build-mac.sh`：通过，`build/Dockmoor.app` 重新打包签名并通过 RDP/VNC helper 自检。
- `cd App && swift test`：46 tests / 8 suites 通过。
- `./Scripts/validate-vnc-h3.sh`：真实 `dockmoord` + sshd + LibVNCServer 端到端回归通过。
- `./Scripts/validate-telnet-g3.sh`：真实 GNU telnetd 端到端回归通过，`dockmoord` 退出码 0。

## 4. 已知限制与后续项

- SIGKILL 场景下 daemon 无法执行任何清理逻辑；前台 shell/sleep 的回收依赖内核关闭 PTY 主端与终端 `SIGHUP` 语义。若子进程自行 `setsid` 脱离控制终端或忽略 `SIGHUP`，仍可能残留，需要更重的进程组/作业控制方案，当前不承诺 SIGKILL 后强杀所有后代。
- `CloseAll` 等待上限为 2s（总时限）；若子进程处于不可中断状态或杀不掉，daemon 最坏延迟 2s 后仍会退出。
- 本阶段退出场景聚焦本地 PTY 会话 + 半开 IPC；RDP/VNC helper 在 daemon 信号退出时的专门场景由 H3 关闭清理验证覆盖，但未纳入本脚本的外部真实主机长时测试。
- 完整 I4 安全审计、外部真实 VNC/RDP/Telnet 主机人工验收与更长时间的 SSH/RDP/VNC/SFTP/转发的 soak 仍待后续。
