# Dockmoor helper 控制协议解析提取与 fuzz 扩展（阶段 I9）

日期：2026-12-23  
环境：macOS 27.3 arm64，Go 1.27.5  
范围：`Core/internal/vnc/helper.go`、`Core/internal/rdp/helper.go` 的 helper hello/reply JSON 解析，新增 4 个 fuzz 目标并扩展 `Scripts/validate-fuzz.sh`。

## 1. 背景

I5 为 RPC 信封/流帧、VNC/RDP Begin 元数据与帧环头建立了 6 个 fuzz 目标，但 helper 控制通道（dockmoord 与 DockmoorVNCHelper / DockmoorRDPHelper 之间的 stdout JSON 行协议）仍只有普通单测。helper 是独立子进程，虽然由内核启动并固定路径，其 stdout 仍属于不可信输入边界：握手 hello 与命令回复的 JSON 解析、类型/id/ok/版本/PID 校验应具备 fuzz 覆盖。

## 2. 改动

- `Core/internal/vnc/helper.go`：
  - 将 `handshakeLocked` 中的 hello 解析与版本/PID 校验抽取为 `parseHelperHello(line []byte, expectedPID int) (HelperInfo, error)`；错误文案与校验顺序保持不变；
  - 将 `readReplyLocked` 中的回复解析与类型/id/ok 校验抽取为 `parseHelperReply(line []byte, id int, expectedType string) (helperReply, error)`；保留结构化 `*helperError` 与错误 id 校验语义。
- `Core/internal/rdp/helper.go`：按 RDP helper 既有语义（错误为普通 `fmt.Errorf`、`freerdpVersion` 字段）抽取 `parseHelperHello` 与 `parseHelperReply`，`handshakeLocked`/`readReplyLocked` 改为调用纯函数。
- `Core/internal/vnc/fuzz_test.go`、`Core/internal/rdp/fuzz_test.go`：各新增 `FuzzParseHelperHello` 与 `FuzzParseHelperReply`（共 4 个目标）：
  - 任意 upto 4096 字节输入不 panic；
  - hello 接受时必须 `protocol==1`、版本字段非空、PID 等于期望 PID；
  - reply 接受时必须 `type==expectedType`、`id==expected`、`ok==true`；VNC 错误路径仍允许返回 `*helperError` 或普通解析错误。
- `Scripts/validate-fuzz.sh`：目标从 6 个扩至 10 个，顺序为 rpc 4 + vnc/rdp 帧环各 1 + vnc/rdp helper hello/reply 各 2，随后执行三包种子语料回归。

## 3. 运行结果

执行 `./Scripts/validate-fuzz.sh`（默认 3s/目标，8 workers）：

| 目标 | 包 | 执行次数 | 新增 interesting | 结果 |
| --- | --- | ---: | ---: | --- |
| `FuzzReadFrame` | `internal/rpc` | 77,128 | 0（total 9） | PASS |
| `FuzzParseControlRequest` | `internal/rpc` | 62,933 | 57（total 204） | PASS |
| `FuzzDecodeVNCBegin` | `internal/rpc` | 63,926 | 1（total 6） | PASS |
| `FuzzDecodeRDPBegin` | `internal/rpc` | 42,374 | 1（total 6） | PASS |
| `FuzzValidateRingHeader` | `internal/vnc` | 290,531 | 0（total 14） | PASS |
| `FuzzValidateRingHeader` | `internal/rdp` | 383,138 | 0（total 14） | PASS |
| `FuzzParseHelperHello` | `internal/vnc` | 277,286 | 222（total 227） | PASS |
| `FuzzParseHelperReply` | `internal/vnc` | 273,746 | 238（total 243） | PASS |
| `FuzzParseHelperHello` | `internal/rdp` | 336,445 | 206（total 211） | PASS |
| `FuzzParseHelperReply` | `internal/rdp` | 343,677 | 253（total 258） | PASS |

合计约 215.1 万次执行；新增 4 个 helper 目标约 123.1 万次，未发现 panic、非法接受或 OOM。种子语料回归 `internal/rpc`、`internal/vnc`、`internal/rdp` 全部通过。

## 4. 回归验证

- `./Scripts/validate-fuzz.sh`：通过（10 个目标 + 种子回归）。
- `./Scripts/validate-security-audit.sh`：通过（10 项静态检查 + 安全关键包单测/竞态）。
- `cd Core && go test -count=1 ./...`：全部包通过。
- `cd Core && go test -race -count=1 ./internal/vnc ./internal/rdp`：通过。
- `./Scripts/build-mac.sh`：打包签名与 VNC/RDP helper 自检通过。
- `cd App && swift test`：46 tests / 8 suites 通过。

## 5. 限制

- 默认仍是 3s/目标短时门槛，不等价于长时间 fuzzing；helper 的 stdout 行长度/超时/子进程退出行为由现有 helper 测试覆盖，不在本次 fuzz 范围。
- 抽取保持原校验语义，但不改变 helper C 代码内部解析；后续 helper 增减字段时需同步更新纯函数与种子。
