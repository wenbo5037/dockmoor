# Dockmoor 真实 OpenSSH 全栈 soak 验证（阶段 I7）

日期：2026-12-23  
环境：macOS 27.3 arm64，Go 1.27.5，OpenSSH 10.6p1（`/usr/sbin/sshd`、`ssh-keygen`、`ssh-keyscan`）  
范围：临时 HOME 下的真实 `dockmoord` + 本机 OpenSSH sshd，经 RPC 循环执行 SSH 交互、SFTP 上传/下载、本地端口转发与多线程控制连接，采样 daemon 的 fd/RSS 与残留进程。

## 1. 目的与边界

I2 的 soak 只覆盖本地 PTY 会话与 IPC；阶段 C/H 的 SSH/SFTP/端口转发验证为一次性功能与并发测试，未做多协议混合循环下的资源回收基线。I7 增加一个可重复的本地全栈 soak，用于发现跨协议会话/子进程/转发监听器的 fd、内存与残留泄漏：

- 每轮 4 线程 × 8 次控制连接 `handshake` + `ping` + 关闭；
- 每轮 1 个真实 SSH shell 会话：`session.create(kind=ssh)` → 流 Attach → 执行 `printf ...; exit` → 校验 marker 与 Exit(0) → 关闭；
- 每轮 1 个真实 SFTP 会话：`sftp.open` → 上传约 100 KiB 文件并校验字节数 → 下载并逐字节比对 → 远端删除 → `sftp.close`；
- 每轮 1 个本地端口转发：`forward.create(kind=local, 127.0.0.1:<随机端口> → 本机 TCP banner 服务)` → 通过转发连接读取 `DOCKMOOR_FORWARD_OK` → 校验 `forward.list` → `forward.cancel` 并从列表消失。

不覆盖：外部真实主机/广域网、RDP/VNC/Telnet 混合、多个并发 SFTP 大文件传输、长时间数小时 soak；不触碰真实 `hosts.db`、`~/.ssh/known_hosts` 或 Keychain。

## 2. 改动

- 新增 `Scripts/fullstack_soak.py`：
  - 复用 `telnet_validation.py` 的 RPC/流客户端。
  - 使用后台 50ms 采样线程记录 daemon RSS 峰值；`ps` 采样 RSS、`/usr/sbin/lsof` 采样 fd。
  - 每轮结束/每两轮打印资源快照；关闭前检查 fd 增长 ≤8、最终 RSS 增长 ≤64 MiB、峰值增长 ≤128 MiB。
  - `shutdown` 后在 5s 内等待匹配临时 ssh config 的 `ssh`/`sftp` 进程全部消失，并校验 daemon 退出码 0。
- 新增 `Scripts/validate-core-fullstack-soak.sh`：
  - 临时 HOME/`BASE=/tmp/dfXXXXXX` 启动本机 `sshd`（仅 127.0.0.1、ed25519 密钥、`Subsystem sftp /usr/libexec/sftp-server`、`AllowTcpForwarding yes`）、预置 `known_hosts` 与 `ssh/config`；
  - 从当前源码构建并启动临时 `dockmoord`；
  - 运行 `fullstack_soak.py` 后检查 daemon 退出码、真实 `~/Library/Application Support/Dockmoor/hosts.db` 与 `~/.ssh/known_hosts` 哈希不变，离开时清理 daemon/sshd/残留 ssh 与临时目录。
  - 轮数可用 `DOCKMOOR_FULLSTACK_ROUNDS` 调整（默认 6），资源阈值可用环境变量调整。

## 3. 运行结果

默认 6 轮连续运行 2 次：

| 运行 | 基线 RSS/fd | 第 1 轮 | 第 2 轮 | 第 4 轮 | 第 6 轮/关闭前 | 最终 fd 增长 | 最终/峰值 RSS 增长 | 中位耗时（SSH / SFTP / 转发） |
| --- | --- | --- | --- | --- | --- | ---: | --- | --- |
| 1 | 12.3 MiB / 14 | 17.0 / 14 | 18.5 / 14 | 19.1 / 14 | 19.4 / 14 | 0 | 7.2 / 7.2 MiB | 366ms / 117ms / 59ms |
| 2 | 12.4 MiB / 14 | 16.7 / 14 | 18.2 / 14 | 19.2 / 14 | 19.2 / 14 | 0 | 6.9 / 6.9 MiB | 360ms / 116ms / 57ms |

两次运行均：`dockmoord` 退出码 0；无残留 `ssh`/`sftp` 进程；真实 `hosts.db` 与 `known_hosts` 未修改；临时目录清理正常。另以 `DOCKMOOR_FULLSTACK_ROUNDS=2` 做过一次快速冒烟（fd 增长 0、RSS +6.0 MiB）。

## 4. 限制与结论

- 每轮 SFTP 仅传输约 100 KiB 单文件，未覆盖断点续传、递归目录、并发大文件与传输队列上限场景；端口转发每次 1 个连接；SSH 会话为短命令后立即退出。
- 6 轮为短时循环门槛，不足以暴露极低频泄漏；可用 `DOCKMOOR_FULLSTACK_ROUNDS=60` 延长，或后续接入外部主机 soak。
- daemon 的 Go 内部 goroutine 数未采样（`ps`/`lsof` 只能观察进程级 RSS/fd 与子进程残留）；SFTP 历史持久化会正常增长临时目录中的数据库记录。
- 结论：SSH + SFTP + 本地端口转发 + IPC 混合循环未观察到 fd 持续增长、RSS 异常增长或 ssh/sftp 子进程残留，现有资源回收路径在本地真实 sshd 环境下保持稳定。
