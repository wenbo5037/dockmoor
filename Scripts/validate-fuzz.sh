#!/bin/bash
# I5/I9/I10: 短时 Go fuzz 门槛（解析/帧边界/helper 控制协议/输入帧），覆盖 RPC JSON、二进制流帧、VNC/RDP 画面头与输入帧、帧环头与 helper hello/reply。
set -euo pipefail

ROOT="$(cd "$(dirname "$0")/.." && pwd)"
cd "$ROOT/Core"

FUZZTIME="${DOCKMOOR_FUZZ_TIME:-3s}"

if [ -n "$(gofmt -l ./internal/rpc ./internal/vnc ./internal/rdp)" ]; then
  echo "gofmt check failed:"
  gofmt -l ./internal/rpc ./internal/vnc ./internal/rdp
  exit 1
fi

go vet ./internal/rpc ./internal/vnc ./internal/rdp

run_fuzz() {
  local pkg="$1"
  local target="$2"
  echo "== fuzz $pkg $target ($FUZZTIME) =="
  go test "$pkg" -run '^$' -fuzz "^${target}$" -fuzztime "$FUZZTIME"
}

run_fuzz ./internal/rpc FuzzReadFrame
run_fuzz ./internal/rpc FuzzParseControlRequest
run_fuzz ./internal/rpc FuzzDecodeVNCBegin
run_fuzz ./internal/rpc FuzzDecodeRDPBegin
run_fuzz ./internal/rpc FuzzDecodeVNCInput
run_fuzz ./internal/rpc FuzzDecodeRDPInput
run_fuzz ./internal/vnc FuzzValidateRingHeader
run_fuzz ./internal/rdp FuzzValidateRingHeader
run_fuzz ./internal/vnc FuzzParseHelperHello
run_fuzz ./internal/vnc FuzzParseHelperReply
run_fuzz ./internal/rdp FuzzParseHelperHello
run_fuzz ./internal/rdp FuzzParseHelperReply

echo "== fuzz seed corpus regression =="
go test -count=1 ./internal/rpc ./internal/vnc ./internal/rdp

echo "fuzz validation passed"
