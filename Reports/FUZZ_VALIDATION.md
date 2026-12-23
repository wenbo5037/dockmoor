# Dockmoor 解析器短时模糊测试验证（阶段 I5）

日期：2026-12-23  
环境：macOS 27.3 arm64，Go 1.27.5  
范围：RPC 控制请求 JSON、RPC 二进制流帧、VNC/RDP Begin 元数据、VNC/RDP 共享内存帧环头校验。

## 1. 目的与边界

I4 安全审计指出解析器此前只有表驱动与边界单测，缺少持续 fuzz harness。I5 为最外层不可信输入边界增加 Go 原生 fuzz 目标：

- RPC 控制连接接收的任意字节（`0x00` 流魔数之外的 JSON-RPC 行）；
- RPC 流连接帧头与载荷边界；
- UI/VNC/RDP 画面流 `FrameVNCBegin` / `FrameRDPBegin` 固定 52 字节元数据；
- VNC/RDP helper 共享内存帧环头部（magic、版本、几何、偏移、槽位与总字节）。

不覆盖：FreeRDP/LibVNCServer/SwiftTerm 内部解析，helper C 代码，实际网络字节流（网络断开/重连），以及 Go 标准库 JSON 解析器自身。

## 2. 改动

- `Core/internal/rpc/server.go`：把 `handleLine` 开头的 JSON-RPC 2.0 信封校验抽取为纯函数 `parseControlRequest(line []byte) (Request, *Response)`，错误文案、错误码与 `id` 回传语义保持不变；`handleLine` 调用该函数后继续原有握手状态机与分发逻辑。
- `Core/internal/rpc/fuzz_test.go`：
  - `FuzzReadFrame`：任意输入下 `ReadFrame` 不 panic；成功返回的载荷长度不超过 `MaxFramePayload`（256 KiB），且输入长度足以容纳帧头与载荷。
  - `FuzzParseControlRequest`：任意输入下 `parseControlRequest` 不 panic；仅当 `jsonrpc=="2.0"` 且 `method!=""` 时接受；拒绝时返回 `CodeParseError` 或 `CodeInvalidRequest` 错误响应。
  - `FuzzDecodeVNCBegin` / `FuzzDecodeRDPBegin`：通过校验的头部必须满足尺寸上限 7680×4320、脏矩形非负且不越出帧、`totalBytes == width*height*4` 且不超过最大帧字节数。
- `Core/internal/vnc/fuzz_test.go`、`Core/internal/rdp/fuzz_test.go`：
  - `FuzzValidateRingHeader`（各一份）：以 1×1、1 槽的最小合法规格构造 4100 字节映射，将 fuzz 输入写入头部区域后调用 `validateRingHeader`；通过校验时 magic、版本、头部大小、几何、槽位、总字节、元数据/数据偏移与 flags 必须全部匹配期望值。
- `Scripts/validate-fuzz.sh`：先执行 `gofmt` 与 `go vet`，再依次对 6 个 fuzz 目标运行 `go test -run '^$' -fuzz '^<target>$' -fuzztime <时长>`（默认 `3s`，可用 `DOCKMOOR_FUZZ_TIME` 覆盖），最后执行三个包的种子语料回归测试。

## 3. 运行结果

执行 `./Scripts/validate-fuzz.sh`（默认 3s / 目标，8 workers）：

| 目标 | 包 | 执行次数 | 新增 interesting | 结果 |
| --- | --- | ---: | ---: | --- |
| `FuzzReadFrame` | `internal/rpc` | 71,356 | 4（total 9） | PASS |
| `FuzzParseControlRequest` | `internal/rpc` | 70,448 | 141（total 147） | PASS |
| `FuzzDecodeVNCBegin` | `internal/rpc` | 40,296 | 2（total 5） | PASS |
| `FuzzDecodeRDPBegin` | `internal/rpc` | 32,400 | 2（total 5） | PASS |
| `FuzzValidateRingHeader` | `internal/vnc` | 275,386 | 10（total 14） | PASS |
| `FuzzValidateRingHeader` | `internal/rdp` | 347,772 | 10（total 14） | PASS |

合计约 83.8 万次目标执行，未发现 panic、越界、非法接受（违反断言）或 OOM 导致的问题。种子语料回归 `go test -count=1 ./internal/rpc ./internal/vnc ./internal/rdp` 全部通过。

## 4. 回归验证

- `./Scripts/validate-fuzz.sh`：通过（gofmt、go vet、6 个 fuzz 目标、种子回归）。
- `./Scripts/validate-core-hardening.sh`：通过（gofmt、go vet、安全/稳定性关键包单测、RPC 竞态、Linux/Windows 交叉编译）。
- `./Scripts/validate-security-audit.sh`：通过（8 项静态检查 + 安全关键包单测/竞态）。
- `cd Core && go test -count=1 ./...`：全部包通过。
- `cd Core && go test -race -count=1 ./internal/rpc ./internal/vnc ./internal/rdp`：全部通过。
- `./Scripts/build-mac.sh`：重新打包签名通过，`dockmoord 0.1.0`、`DockmoorRDPHelper 0.3.0`、`DockmoorVNCHelper 0.2.0` 自检正常。
- `cd App && swift test`：46 tests / 8 suites 通过。

## 5. 限制与结论

- 每个目标默认只跑 3s，属于提交前短时门槛，不等价于长时间 fuzzing 或证明解析器绝对无缺陷；可在 CI/本地用 `DOCKMOOR_FUZZ_TIME=60s` 或更长时长加强。
- 新增的 `FuzzValidateRingHeader` 只变异帧环头部，不驱动 helper 实际映射文件或并发槽位状态机；`FuzzReadFrame` 覆盖帧头与长度上限，未模拟慢速/分片 reader 的超时行为（读超时由 I2 的首帧超时与流关闭测试覆盖）。
- 结论：I4 建议的最外层解析入口已具备可重复、可扩展的 Go fuzz harness，当前短时门槛全部通过，未发现需要代码修复的解析缺陷；后续若新增二进制协议或改变布局，应在同一脚本中加入对应 fuzz 目标。
