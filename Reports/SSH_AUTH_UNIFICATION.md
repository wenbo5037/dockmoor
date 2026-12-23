# Dockmoor SSH 认证管线统一（SFTP / 端口转发）验证报告（I12）

日期：2026-12-23  
范围：Go 内核 `ssh` / `sftp` / `forward` / `rpc` 与 Swift RPC/表单参数透传；不改主机库 schema，不改变 SSH 会话既有安全语义。

## 1. 背景与目标

I11 评估发现：SSH 交互会话已支持 Keychain 保存密码（`hostId` → fd 3 askpass）和首次主机密钥确认，但 SFTP 与独立端口转发进程仍强制 `BatchMode=yes`、只支持密钥/ssh-agent，完全不读取已保存密码。结果是“只有密码的服务器”必须先建立并保持一个 SSH ControlMaster，才能使用 SFTP/端口转发。

本轮目标（最小完整步骤）：

1. 抽出可复用的 askpass 环境/FD 3 准备逻辑；
2. `sftp.open` 与 `forward.create` 支持可选 `hostId`，由内核从 Keychain 读取密码并经 fd 3 注入；
3. 未提供密码时保持原有 `BatchMode=yes` 行为不变；
4. 密码不进入 RPC、argv、env、SQLite、日志或会话/转发状态；
5. 保持 `StrictHostKeyChecking=yes`、ControlMaster 优先复用与现有错误/进程清理语义。

## 2. 实现

### 2.1 `Core/internal/ssh`

- 抽取 `validateAskpassCredentials`，新增导出方法：
  `Resolver.PrepareAskpass(secret string) (env []string, extraFiles []*os.File, cleanup func(), err error)`
  - 空密码：返回 `NonInteractiveEnvironment()`、无 extraFiles；
  - 非空密码：校验密码（非空、≤4096、无 CR/LF/NUL）与 askpass 可执行文件，调用既有 `makeSecretPipe` 预写 `<secret>\n` 并关闭写端，返回带 `SSH_ASKPASS` / `SSH_ASKPASS_REQUIRE=force` 的最小环境与 fd 3 读端；`cleanup` 关闭父进程读端。
- `StartSession` / `ValidateSession` 行为保持不变。

### 2.2 `Core/internal/sftp`

- `OpenOptions` 新增 `Secret string`（仅内存；ControlMaster 复用模式忽略）。
- 独立进程模式：`Secret` 非空时调用 `PrepareAskpass`，设置 `cmd.ExtraFiles` 与 askpass 环境，参数改为 `BatchMode=no` + `NumberOfPasswordPrompts=1`（OpenSSH 在 `BatchMode=yes` 下会禁用密码/口令提示并忽略 askpass）；无密码时仍为 `BatchMode=yes`。
- 复用 ControlMaster 模式：沿用 `muxArgs` 与最小非交互环境，不使用密码。
- `StrictHostKeyChecking=yes`、`ControlMaster=no`/`ControlPath=none`/`ControlPersist=no`、独立进程组、有界 stderr 与退出清理不变。

### 2.3 `Core/internal/forward`

- 新增 `CreateOptions{Secret string}` 与 `CreateWithOptions(ctx, req, spec, options)`；`Create` 保持兼容（等价于空 Secret）。
- 优先 `ssh -O forward` 复用 ControlMaster（忽略 Secret）；回退独立 `ssh -N` 时，`Secret` 非空则走 `PrepareAskpass`、fd 3 与 `BatchMode=no` + `NumberOfPasswordPrompts=1`，同时保留 `ExitOnForwardFailure=yes` / `StrictHostKeyChecking=yes` / 禁用 ControlMaster 参数；无密码保持 `BatchMode=yes`。
- 进程组、stderr 脱敏、取消/关闭等待与重复转发保护不变。

### 2.4 JSON-RPC

- `SFTPOpenParams` 与 `ForwardCreateParams` 新增可选 `hostId`（`omitempty`）。
- `Server.savedHostSecret(hostID)`：`<=0` 或未配置凭据存储返回空；Keychain `ErrNotFound` 返回空；其他读取失败映射 `-32060 CodeCredentialFailed`，响应不包含密码。
- 负 `hostId` 返回 `-32602 CodeInvalidParams`；`ssh.ErrInvalidSecret` 映射到参数错误。
- 其他字段与错误码不变；不新增 `credential.get`。

### 2.5 Swift RPC/表单透传

- `RPCClient.createForward` / `openSFTP` 与 `CoreService` 新增可选 `hostId`（默认 nil，仅 >0 时编码）。
- `SFTPConnectDraft` / `PortForwardDraft` 记录来源 `hostID`，从主机库填入（`apply(host:)`）时设置；手动修改目标/用户名/端口（`didSet`）会清除 `hostID`，避免把主机 A 的保存密码用于手动改成的其他目标；`SFTPPrefill` / `PortForwardPrefill` 从当前选中主机带入 `hostID`。
- 无 `hostID` 时请求与旧版完全一致。

## 3. 安全性质

- 密码来源仍只有 Keychain；`credential.get` 不存在，RPC 不接收/回传密码。
- 独立进程只通过继承 fd 3 读取管道中的单行密码；环境变量仅含 askpass 路径/策略，不含密码；argv 不含密码；日志与错误消息脱敏。
- 主机密钥仍强制 `StrictHostKeyChecking=yes`；ControlMaster 复用仍走已认证的 mux socket；`BatchMode=no` 仅在提供保存密码的独立进程路径启用，并限制 `NumberOfPasswordPrompts=1`。
- 父进程在进程启动后关闭 fd 3 读端副本，不改变子进程继承的读端；匿名管道不落盘。

## 4. 测试与验证

新增/更新测试：

- `Core/internal/ssh/session_test.go`：`TestPrepareAskpassEnvironmentAndFD3`（空/非空密码、fd 3 内容、env 无密码、非法换行、缺 askpass）。
- `Core/internal/sftp/sftp_test.go`：`TestSFTPAskpassArgsAndSavedSecretInjection`（`BatchMode=no`/`NumberOfPasswordPrompts=1`、argv/env 无密码、fd 3 正确、`mode=process`）。
- `Core/internal/forward/forward_test.go`：`TestManagerIndependentProcessUsesSavedSecretAskpass`（独立进程启动、fd 3、askpass env、args 无密码）。
- `Core/internal/rpc/credential_test.go`：`TestSFTPAndForwardRPCUseSavedCredentialAskpass`（`forward.create` / `sftp.open hostId` 读取 Keychain、fd 3 注入、argv/env/错误无密码、读取失败 `-32060`、负 `hostId` `-32602`）。

回归结果：

- `cd Core && go test -count=1 ./...`：全部通过；
- `go test -race -count=1 ./internal/sftp ./internal/forward ./internal/session ./internal/ssh`：通过；
- `./Scripts/validate-security-audit.sh`：10 项静态检查 + 安全关键包测试/竞态通过；
- `./Scripts/validate-core-fullstack-soak.sh`：6 轮通过，fd 14 不变，RSS 12.2 → 19.5 MiB（+7.3 MiB），中位 SSH 205ms / SFTP 114ms / 转发 56ms，daemon 退出码 0、无残留进程、真实 hosts.db/known_hosts 未修改；
- `./Scripts/build-mac.sh`：Go 内核、askpass、RDP/VNC helper 构建签名与自检通过；
- `cd App && swift test`：46 tests / 8 suites 通过。

## 5. 限制与后续

- `sftp.open` / `forward.create` 仍是同步 RPC，尚无内联首次主机密钥确认流程；首次连接某主机仍需先通过 SSH 会话接受主机指纹（或 known_hosts 已有记录），否则返回 ssh 主机密钥校验失败。下一步可把主机密钥确认抽成可等待的共享认证上下文，或提供异步 pending 流程。
- VNC 会话的 SSH 隧道仍通过 `forward.Manager` 建立且未传 `hostId`/密码，仍需已有 ControlMaster 或密钥/agent + 已信任 known_hosts；VNC 会话凭据与 SSH 隧道凭据共用 `host:<id>`，后续需要拆分协议/用途凭据账号后单独接入，避免把 VNC 密码用于 SSH 认证。
- 一个主机仍只有一个共享 Keychain 密码；SSH/RDP/VNC/SFTP/转发独立密码属于主机数据模型升级（下一优先级）。
- 测试用假 ssh/askpass 验证了参数、环境与 fd 3；未使用真实系统用户密码登录 sshd（需要系统账户密码）；真实 sshd 全栈 soak 覆盖的是密钥/无密码路径。
