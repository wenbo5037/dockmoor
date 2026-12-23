# Dockmoor Telnet 真实验证报告（G3）

- 报告日期：2026-12-23
- 验证对象：G2 打包产物 `build/Dockmoor.app`（版本 `0.1.0 (1)`，arm64，ad-hoc Hardened Runtime 签名通过）中的 Go 内核同源代码；G3 使用当前源码在临时 HOME 下构建的 `dockmoord`（`0.1.0-dev`）执行真实验证，未改动生产代码
- 验证环境：macOS 27.3 arm64；Go 1.27.5；Python 3；GNU inetutils `telnetd (GNU inetutils) 2.8`（Homebrew `inetutils`：`/opt/homebrew/opt/inetutils/libexec/gtelnetd`）；远端 shell 为 `/bin/sh`
- 复现命令：`brew install inetutils`（仅提供验证用真实 `gtelnetd`，不是 App 运行依赖），然后执行 `./Scripts/validate-telnet-g3.sh`

## 1. 结论

Dockmoor 的 Telnet 客户端已在本机**真实 GNU inetutils telnetd 2.8**（非 Python 模拟服务端）上通过 G3 全链路验证：真实 Telnet 选项协商、真实 PTY 与 shell、`stty size` 初始窗口与 `resize` → NAWS、命令输入输出、客户端关闭 `Exit(0)`、远端主动断开 `EOF → exited → Exit(0)`、20 轮串行连接、8 路并发各 2 MiB 输出、单会话 8 MiB 连续输出以及 10 秒长连接心跳均通过。两次连续运行的 `dockmoord` RSS 基线约 12.1–12.2 MiB，峰值/最终约 21.2–21.4 MiB（增长 9.1 MiB），结束后 0 残留 telnetd/shell 子进程与会话，关闭运行期开关后不再拨号，真实 `hosts.db` / `known_hosts` 未被修改。

**边界说明**：本轮使用的是本机回环上的真实 GNU telnetd（以 `-h -E /bin/sh` 的 inetd 风格启动，免登录认证），**不是**外部独立路由器/交换机/Unix 生产主机，也未做真实 App 窗口点击级 UI 自动化；10 秒长连接与 32 次真实连接属于有界稳定性验证，不等同于数小时 soak、真实广域网延迟/丢包或生产设备兼容性认证。G3 证明的是“真实 Telnet 协议服务 + 真实 PTY/shell + 真实 Go 内核/Unix socket 二进制流”的完整数据路径。

## 2. 验证服务端与隔离措施

- 服务端：`/opt/homebrew/opt/inetutils/libexec/gtelnetd`（GNU inetutils 2.8），由 `Scripts/telnet_stability.py` 的本地 TCP 监听器按 inetd 风格逐连接启动：每个已接受的 loopback socket 作为 telnetd 的 stdin/stdout/stderr，参数 `-h -E /bin/sh`，独立进程组，不修改系统 inetd 配置。
- 网络：仅绑定 `127.0.0.1` 临时端口，所有服务端与客户端均在同一台机器；不访问外部网络。
- 数据隔离：`validate-telnet-g3.sh` 在 `/tmp/dt3XXXXXX` 临时 HOME 下启动 `dockmoord`，不读写真实 `~/Library/Application Support/Dockmoor`、不触碰 Keychain、不写入真实 `~/.ssh/known_hosts`；脚本结束时校验真实 `hosts.db` 与 `known_hosts` 的 SHA-256 未变化。
- 安全约束：沿用 G1/G2 的默认关闭语义——`telnet.status=false`，`telnet.setEnabled(enabled=true, confirmInsecure=true)` 后才允许会话；测试不保存或注入 Telnet 密码，`-E /bin/sh` 不涉及登录认证。
- 残留检查：每个会话结束后等待对应 telnetd/shell 进程组退出，所有阶段结束后断言无残留子进程；`dockmoord` 正常 `shutdown` 退出码 0。

## 3. 验收矩阵与实测结果

| 范围 | 覆盖内容 | 结果 |
| --- | --- | --- |
| G1 回归 | `./Scripts/validate-telnet.sh`：默认关闭不拨号、显式确认启用、参数校验、IAC 协商/0xFF 转义、NAWS、关闭开关只阻止新会话、正常关闭、连接拒绝 `failed + Error/Exit(-1)` | 通过（真实 `hosts.db`/`known_hosts` 未修改） |
| 真实 telnetd 端到端 | GNU telnetd 2.8 启动 → 选项协商（TTYPE/NAWS/ECHO/SGA 等，其他选项按最小集拒绝）→ shell 提示 `sh-3.2$`；终端数据中无原始 IAC 0xFF；`stty size` 初始 `30 100`，`session.resize(120×40)` 后 `40 120`；标记命令执行；`session.close` 后流 `Exit(0)` 且 `session.get` 返回 `-32004` | 通过（32 次真实连接） |
| 远端主动断开 | 终止当前真实 telnetd 子进程组模拟对端关闭 → 客户端流 `Exit(0)`，`session.get` 进入 `exited`，随后 `session.close` 移除记录，无残留进程 | 通过 |
| 串行稳定性 | 20 轮新建→等待提示→执行唯一标记命令→关闭（其中 5 轮由远端断开触发 `exited`，每 5 轮执行 `resize` 并用 `stty size` 验证 `35 110`）；每轮后 `telnetd` 进程组退出 | 通过，打开 p50/p95 39.4–40.7/42.7–44.0 ms，命令 p50/p95 10.3/10.3 ms（两次运行） |
| 并发稳定性 | 8 路并发，每路独立 RPC/终端流，真实 shell 输出 `2,097,152` 个 `Z` 字节（`head -c` + `tr`），逐字节计数完全一致后关闭 | 通过，总计 16.0 MiB，耗时 0.35–0.38 s，0 残留 |
| 连续输出/背压 | 单会话真实 shell 连续输出 `8,388,608` 个 `Z` 字节（8.0 MiB），校验计数与标记，验证有界队列背压 | 通过，耗时 0.43 s，约 18.6–18.7 MiB/s |
| 长连接稳定性 | 单会话保持 10 秒，每秒执行一次唯一标记命令并检查 `session.get == running`，最后正常关闭 | 通过，10 次心跳命令 p50/p95 10.5/11.0–14.5 ms |
| 内存与清理 | 50 ms 采样的 `dockmoord` RSS；结束后 `ping` 正常、`telnet.setEnabled(false)` 后新会话返回 `-32090` 且真实 telnetd 接受计数不变 | 通过（见第 4 节；峰值 21.4 MiB，增长 9.1 MiB） |
| Go 质量门 | `gofmt -l .` 无输出、`go vet ./...`、`go test -count=1 ./...`、`go test -race -count=1 ./internal/telnet ./internal/session ./internal/rpc`、Linux/Windows 交叉编译 | 全部通过 |
| Swift/G2 回归 | `cd App && swift test`（DockmoorUITests 32 + DockmoorFramesTests 7 = 39 tests / 6 suites）；G2 打包产物 `build/Dockmoor.app` 已通过 `build-mac.sh` 与 `codesign --verify --deep --strict`（本轮无 Swift 改动） | 通过 |

## 4. 内存与延迟采样

采样条件：本机 loopback 真实 GNU telnetd 2.8；`dockmoord` 为当前源码构建，临时 HOME；RSS 为 `ps -o rss= -p <daemon_pid>`（KB，约 50 ms 轮询取峰值）；下列为两次连续完整运行的结果，仅用于量级参考，不是正式基准测试。

| 阶段 | Run 1 RSS | Run 2 RSS |
| --- | ---: | ---: |
| 启动后基线（TCP 未连接） | 12.1 MiB | 12.2 MiB |
| 20 轮串行后 | 14.0 MiB | 14.2 MiB |
| 8 路并发 × 2 MiB 后 | 21.1 MiB | 21.1 MiB |
| 单会话 8 MiB 连续输出后 | 21.2 MiB | 21.4 MiB |
| 10 秒长连接后 / 最终 | 21.2 MiB | 21.4 MiB |
| 全程峰值 | 21.2 MiB | 21.4 MiB |
| 相对基线增长 | +9.1 MiB | +9.1 MiB |

| 指标 | Run 1 | Run 2 |
| --- | ---: | ---: |
| 真实 telnetd 接受连接数 | 32 | 32 |
| 会话打开 p50 / p95 | 40.7 / 44.0 ms | 39.4 / 42.7 ms |
| 串行命令 p50 / p95 | 10.3 / 10.3 ms | 10.3 / 10.3 ms |
| 8 路 × 2 MiB 总耗时 | 0.38 s | 0.35 s |
| 单会话 8 MiB 耗时 / 吞吐 | 0.43 s / 18.7 MiB/s | 0.43 s / 18.6 MiB/s |
| 长连接心跳 p50 / p95 | 10.5 / 11.0 ms | 10.5 / 14.5 ms |
| 结束后残留 telnetd/shell 子进程 | 0 | 0 |

解读：RSS 在并发/大流量阶段因 Go 运行时堆与终端输出去抖动升到约 21 MiB，之后连续输出与长连接阶段不再增长；所有会话关闭后回到同一水平（OS RSS 不一定立即下降属正常），全程增长仅 +9.1 MiB，远低于脚本默认上限（峰值 ≤192 MiB、增长 ≤96 MiB）。真实 telnetd 每次连接都由独立进程承载，会话关闭后全部退出，没有发现进程或会话记录泄漏。

## 5. 已知限制

1. **未连接外部真实网络设备**：本机 GNU inetutils telnetd 2.8 验证了标准 Telnet 协议、PTY 与 shell 输出，但无法覆盖路由器/交换机/嵌入式设备/旧式 Unix telnetd 的私有选项、登录认证、超时、`TERMINAL-TYPE` 变体、LINEMODE 或异常协商行为。
2. **未验证登录认证**：测试以 `-E /bin/sh` 启动真实 telnetd（免认证），不涉及用户名/密码提示、口令失败重试或登录后退出流程；Dockmoor 自身不保存 Telnet 密码，登录必须在终端中手动输入。
3. **重新连接/失败浮层未做 GUI 点击自动化**：G2 的确认 Sheet、明文角标、失败浮层和单标签“重新连接”由 Swift 模型单测与编译/打包验证覆盖；G3 只经真实 RPC/二进制流驱动内核，未驱动 App 窗口点击。
4. **有界稳定性**：10 秒长连接 + 20 轮串行 + 8 路并发 + 8 MiB 连续输出不是数小时 soak，也未覆盖真实广域网高延迟、丢包、NAT 超时或服务器异常协商攻击；G1 已覆盖恶意/超限子协商与未知选项拒绝。
5. **协议范围最小**：仅支持 BINARY/ECHO/SGA/TTYPE/NAWS；其他选项（含 LINEMODE、NEW-ENVIRON、X-DISPLAY 等）拒绝，不支持文件传输、认证或加密协商；Telnet 明文无传输加密与服务器身份校验，安全风险不因 G3 验证而改变。
6. **验证用 telnetd 是系统额外工具**：Homebrew `inetutils` 仅用于本机真实验证，不是 Dockmoor 的构建或运行依赖；未打包进 `build/Dockmoor.app`。
7. **采样口径**：只采样 `dockmoord` 的 RSS，未采集 Go 堆/OS footprint 或 Swift App 进程内存；数值为两次单机 loopback 运行，不代表外部主机性能。

## 6. 外部真实 Telnet 主机人工验收清单（后续人工执行）

准备一台可达的真实 Telnet 主机（例如启用 telnetd 的 Linux/Unix 主机、路由器或交换机，TCP 23 或自定义端口），在 Dockmoor 中新增主机（端口 23 或自定义端口）后逐项检查：

- [ ] 启动 App 后 `telnet.status` 默认关闭；从主机菜单选“通过 Telnet 连接…（明文）”时弹出明文风险确认 Sheet，未勾选不能提交。
- [ ] 勾选确认并点击“启用 Telnet 并连接”，会话从 connecting 进入 running；状态栏显示“Telnet 已连接（明文）”，窗格右上角显示“Telnet · 明文”角标且使用 warning 色提示。
- [ ] 退出 App 重启后再次确认 Telnet 恢复关闭；发起第二次 Telnet 连接仍必须重新弹出并勾选确认（即使本次运行期已启用）。
- [ ] 在终端内手动输入用户名/密码（Dockmoor 不保存 Telnet 密码、不复用 SSH 密钥），确认登录、命令输出、回显、退格、Ctrl+C 与方向键正常。
- [ ] 执行 `stty size`（或设备等价命令）核对初始行列；调整窗口大小后再次核对 NAWS 更新；确认字符编码/中文显示正常。
- [ ] 远端主机断开、重启服务或退出登录：该标签进入 failed/断开浮层，点击“重新连接”只重连当前标签，其他标签与本地终端不受影响；Telnet 标签不能分屏。
- [ ] 关闭标签/窗格出现“Telnet 会话（明文）”确认文案；关闭后内核无残留会话，远端连接断开；App 退出后无残留 `dockmoord`。
- [ ] 检查 `hosts.db`、日志与 RPC 参数中均无 Telnet 明文密码；确认未将 Telnet 开关或密码持久化到磁盘。
- [ ] 长连接保持至少 10 分钟（或按设备超时策略）观察内存与断线表现，记录设备型号、固件/系统版本、选项协商差异与异常日志，必要时补充设备特有兼容项。
