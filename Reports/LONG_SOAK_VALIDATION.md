# Dockmoor 长时全栈 soak 验证报告（I11）

日期：2026-12-23  
环境：macOS arm64（本机回环），Go 1.27.5，OpenSSH 10.6p1，临时 `HOME` 隔离；未触碰真实 `hosts.db`、`known_hosts` 与 Keychain。

## 1. 目标

在 I7 全栈 soak（真实 sshd 下控制连接 + SSH 会话 + SFTP 上传/下载 + 本地端口转发循环）基础上，扩展 SFTP 负载并拉长到 20 轮，验证：

- 更长时间、更大 SFTP 文件（1 MiB）下 dockmoord 的 fd/RSS 稳定性与进程回收；
- OpenSSH 10.6p1 默认 `PerSourcePenalties` 环境下，主机密钥预检不会累积源地址惩罚；
- 真实数据目录与 SSH 已知主机文件保持零修改。

## 2. 扩展负载

- `Scripts/fullstack_soak.py` 新增 `DOCKMOOR_FULLSTACK_SFTP_BYTES`（默认仍为 100 KiB，本轮设为 1 MiB），按固定单元重复并截断生成上传负载，其余逐字节比对、远端删除与阈值不变。
- `Scripts/validate-core-fullstack-soak.sh` 的 `known_hosts` 预置改为由本地生成的 `sshd_ed25519.pub` 直接构造，不再调用 `ssh-keyscan` 发起额外未认证连接；就绪等待使用 `lsof` 检查监听端口，不建立探测连接。
- 20 轮命令：

```sh
DOCKMOOR_FULLSTACK_ROUNDS=20 DOCKMOOR_FULLSTACK_SFTP_BYTES=1048576 ./Scripts/validate-core-fullstack-soak.sh
```

## 3. 发现的问题与根因

首次两次 20 轮运行分别在第 20 轮、第 19 轮创建 SSH 会话时失败：`session ... ended early: {state: exited}`，前 18 轮完整成功。

经临时 `DEBUG2` sshd 日志（验证后已还原为 `LogLevel ERROR`）确认：

- 每次 SSH 会话前 `session.create` 都会调用 `ssh.Resolver.VerifyHostKey`，其探测参数包含 `PreferredAuthentications=none`，完成 KEX 后以未认证方式关闭，sshd 记录 `Connection closed ... [preauth]`；
- OpenSSH 10.6p1 默认启用 `PerSourcePenalties`，将这类连接记为 `connections without attempting authentication`，每次对 `127.0.0.1` 施加惩罚并累加；约 18 轮后总惩罚超过新连接容忍时间，sshd 直接以 `drop connection ... penalty: connections without attempting authentication` 丢弃后续连接；
- readiness 循环中的 `ssh-keyscan` 同样产生未认证连接并触发初始惩罚；
- 独立对照的 25 次 `ssh -T` 与 25 次 `sftp -b` 连续成功，排除 `MaxSessions` 与通道泄漏。

## 4. 修复

- `Core/internal/ssh/resolver.go`：`Resolver` 增加带互斥锁的进程内主机密钥预检成功缓存 `hostKeyVerified`（TTL 5 分钟），缓存键包含目标、用户、端口、配置路径及配置文件存在性/修改时间/大小。
- `Core/internal/ssh/hostkey.go`：`VerifyHostKey` 在参数与 `prompter` 校验后命中未过期缓存则直接返回 `nil`；仅在探测成功（已知主机匹配或用户接受并写入）后记录缓存；拒绝、指纹变更、探测失败、取消均不缓存。
- 安全语义不变：真实 SSH/SFTP 会话仍以 `StrictHostKeyChecking=yes` 对 `known_hosts` 做二次硬校验；未知主机仍会探测并询问 UI，指纹变更仍返回 `ErrHostKeyChanged` 且不进入询问；缓存只减少同一 daemon 进程内重复的未认证探测连接。
- `Core/internal/ssh/hostkey_test.go`：新增 `TestVerifyHostKeyRepeatedSkipsProbeAndExpires`，验证同一已知目标重复调用仅探测 1 次、TTL 过期后重新探测、不同目标独立探测。

## 5. 验证结果

20 轮 × 1 MiB SFTP 全栈 soak 通过：

- 握手成功，daemon pid 80806，版本 `0.1.0-dev`；
- fd：基线 14，全程 14，循环结束/关闭前均 14（增长 0）；
- RSS：基线 12.3 MiB → 关闭前 20.5 MiB（最终增长 8.2 MiB，峰值增长 8.2 MiB，阈值内）；
- 中位耗时：SSH 201ms，SFTP 115ms，本地转发 56ms；
- daemon 退出码 0，无残留 ssh/sftp 进程，真实 `hosts.db` 与 `~/.ssh/known_hosts` 未修改。

回归验证：

- `cd Core && go test -count=1 ./...` 全部通过；
- `go test -race -count=1 ./internal/ssh ./internal/session` 通过；
- `./Scripts/validate-security-audit.sh` 通过（10 项静态检查）；
- `./Scripts/validate-core-hardening.sh` 通过（含 Linux/Windows 交叉编译）；
- `./Scripts/build-mac.sh` 与 `cd App && swift test`（46 tests / 8 suites）通过。

## 6. 限制与后续

- 仍为本机回环、单 daemon、20 轮约 30 秒量级的扩展 soak，不等价小时级或外部真实主机/广域网 soak；
- 主机密钥预检缓存 TTL 为 5 分钟，跨 daemon 重启不保留；真实会话的 `StrictHostKeyChecking=yes` 仍是最终安全校验；
- 未覆盖 GUI 人工交互、跨主机网络抖动与长时间并发转发场景。
