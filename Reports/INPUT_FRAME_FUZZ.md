# Dockmoor VNC/RDP 输入帧解码抽取与 fuzz 扩展（阶段 I10）

日期：2026-12-23  
环境：macOS 27.3 arm64，Go 1.27.5  
范围：`Core/internal/rpc/vnc_frame.go`、`Core/internal/rpc/rdp_frame.go` 的 `FrameVNCInput` / `FrameRDPInput` 8 字节负载解码，新增 2 个 fuzz 目标（fuzz 总数 12）。

## 1. 背景

I9 覆盖了 helper 控制通道 JSON，但画面流反向输入帧（Swift UI → daemon 的 `FrameVNCInput` / `FrameRDPInput`）仍是 `dispatchVNCInput` / `dispatchRDPInput` 内联解析：固定 8 字节，包含事件类型、保留字节零校验、坐标/按键/Unicode/鼠标动作解码。虽然流层有 256 KiB 单帧上限，输入帧本身也是不可信输入边界（尤其来自 UI 进程或错误客户端），应具备纯解码函数与 fuzz 覆盖。

## 2. 改动

- `Core/internal/rpc/vnc_frame.go`：
  - 抽取 `vncInputEvent` 与 `decodeVNCInput(payload []byte) (vncInputEvent, error)`：校验固定长度 8、key 保留字节（[1]≤1、[2]/[3]==0）与 pointer 保留字节，解析 keysym / 坐标 / buttonMask；未知事件类型返回 `ErrVNCFrameMalformed`。
  - `dispatchVNCInput` 先检查 `sess == nil`，再调用 `decodeVNCInput` 并按 kind 分发到 `SendKey` / `SendPointer`；原有错误文案与 nil 会话优先顺序保持不变。
- `Core/internal/rpc/rdp_frame.go`：
  - 抽取 `rdpInputEvent` 与 `decodeRDPInput(payload []byte) (rdpInputEvent, error)`：校验固定长度 8、key/unicode/mouse 保留字节与鼠标动作码，解析 scancode/flags、codepoint、坐标、WheelDelta；
  - `dispatchRDPInput` 改为调用纯解码函数后分发 `SendKey` / `SendUnicodeKey` / `SendMouse`，保留原有校验语义与错误路径。
- `Core/internal/rpc/fuzz_test.go`：新增 `FuzzDecodeVNCInput` 与 `FuzzDecodeRDPInput`：
  - 任意 upto 256 字节输入不 panic；
  - 仅接受长度恰为 8 的负载；
  - 接受时 kind 必须属于已知事件类型，指针/鼠标坐标在 uint16 范围内；不重复断言上层 `SendPointer` 才校验的 buttonMask 约束（保持原语义）。
  - 种子包含全部事件类型、保留字节非零、未知类型、截断输入。
- `Scripts/validate-fuzz.sh`：fuzz 目标从 10 个扩至 12 个（+ `FuzzDecodeVNCInput`、`FuzzDecodeRDPInput`）。首次 fuzz 曾捕获一个“buttonMask 48 被 decoder 接受”的输入，经核对属于上层 `SendPointer` 既有校验范围，已修正 fuzz 断言而非改变产品行为，并清理失败语料。

## 3. 运行结果

执行 `./Scripts/validate-fuzz.sh`（默认 3s/目标，8 workers）：

| 目标 | 包 | 执行次数 | 新增 interesting | 结果 |
| --- | --- | ---: | ---: | --- |
| `FuzzReadFrame` | `internal/rpc` | 77,486 | 0（total 9） | PASS |
| `FuzzParseControlRequest` | `internal/rpc` | 61,500 | 29（total 257） | PASS |
| `FuzzDecodeVNCBegin` | `internal/rpc` | 29,272 | 1（total 8） | PASS |
| `FuzzDecodeRDPBegin` | `internal/rpc` | 56,246 | 2（total 9） | PASS |
| `FuzzDecodeVNCInput` | `internal/rpc` | 6,795 | 1（total 10） | PASS |
| `FuzzDecodeRDPInput` | `internal/rpc` | 7,623 | 9（total 15） | PASS |
| `FuzzValidateRingHeader` | `internal/vnc` | 373,598 | 0（total 14） | PASS |
| `FuzzValidateRingHeader` | `internal/rdp` | 491,935 | 0（total 14） | PASS |
| `FuzzParseHelperHello` | `internal/vnc` | 336,437 | 54（total 281） | PASS |
| `FuzzParseHelperReply` | `internal/vnc` | 344,175 | 55（total 298） | PASS |
| `FuzzParseHelperHello` | `internal/rdp` | 448,938 | 93（total 304） | PASS |
| `FuzzParseHelperReply` | `internal/rdp` | 471,778 | 55（total 313） | PASS |

合计约 270.6 万次执行，全部 PASS，种子语料回归 `internal/rpc`、`internal/vnc`、`internal/rdp` 全部通过。

## 4. 回归验证

- `./Scripts/validate-fuzz.sh`：通过（12 个目标 + 种子回归）。
- `./Scripts/validate-security-audit.sh`：通过（10 项静态检查 + 安全关键包单测/竞态）。
- `cd Core && go test -count=1 ./...`：全部包通过。
- `cd Core && go test -race -count=1 ./internal/rpc`：通过。
- `./Scripts/build-mac.sh`：打包签名通过。
- `cd App && swift test`：46 tests / 8 suites 通过。

## 5. 限制

- `FuzzDecodeVNCInput` / `FuzzDecodeRDPInput` 执行速率明显低于纯 JSON 目标，原因是 8 字节固定长度输入中 99% 被快速拒绝、8 workers 下 fuzz 调度开销占主导；当前短时门槛仍通过且无缺陷。
- 只覆盖 Go 侧输入帧解码，不覆盖 Swift 输入端编码（由 Swift 单测与真实验证覆盖），也不覆盖 helper 对输入事件的最终协议编码（由 VNC/RDP 真实端到端测试覆盖）。
