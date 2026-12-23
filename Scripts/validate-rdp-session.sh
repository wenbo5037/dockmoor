#!/bin/bash
#
# validate-rdp-session.sh — F4 RDP 会话生命周期 / RPC / 二进制流验证
#
# 依赖：/opt/homebrew/opt/freerdp/bin/freerdp-shadow-cli、winpr-hash
# 验证内容：
#   1. core/internal/rdp.Session：懒启动 helper、证书提示/拒绝、accept 后首帧与输入、
#      helper 被 SIGKILL 后会话进入 failed 并向流发 Error/Exit(-1)、4K（3840x2160）首帧、Close 后无残留进程
#   2. RPC 层：session.create(kind=rdp)（hostId 从凭据存储取密码，不经 RPC 传明文）、
#      session.rdpCertPending/rdpCertDecision、二进制流 FrameRDPBegin + FrameRDPChunk、
#      FrameRDPInput 键鼠/Unicode/滚轮、session.close 后收到 Exit(0)
# 注意：shadow server 以 -may-interact 启动，只观察客户端输入而不注入本机桌面。
#
set -euo pipefail

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
ROOT_DIR="$(cd "${SCRIPT_DIR}/.." && pwd)"
HELPER="${1:-${ROOT_DIR}/build/Dockmoor.app/Contents/Helpers/DockmoorRDPHelper}"
if [[ "${HELPER}" != /* ]]; then
    HELPER="$(cd "$(dirname "${HELPER}")" && pwd)/$(basename "${HELPER}")"
fi
SHADOW="/opt/homebrew/opt/freerdp/bin/freerdp-shadow-cli"
HASH="/opt/homebrew/opt/freerdp/bin/winpr-hash"

log() { printf '[validate-rdp-session] %s\n' "$*"; }
die() { printf '[validate-rdp-session] 错误：%s\n' "$*" >&2; exit 1; }

[ -x "${HELPER}" ] || die "未找到可执行 helper：${HELPER}（请先运行 ./Scripts/build-mac.sh）"
[ -x "${SHADOW}" ] || die "未找到 freerdp-shadow-cli：${SHADOW}"
[ -x "${HASH}" ] || die "未找到 winpr-hash：${HASH}"

TMP_DIR="$(mktemp -d "${TMPDIR:-/tmp}/dockmoor-rdp-session.XXXXXX")"
SAM_FILE="${TMP_DIR}/sam"
SHADOW_PID=""
PORT=13393
cleanup() {
    if [ -n "${SHADOW_PID}" ]; then
        kill "${SHADOW_PID}" 2>/dev/null || true
        sleep 0.2
        kill -9 "${SHADOW_PID}" 2>/dev/null || true
        wait "${SHADOW_PID}" 2>/dev/null || true
    fi
    rm -rf "${TMP_DIR}"
}
trap cleanup EXIT

"${HASH}" -u test -d TESTDOM -p secret -f sam > "${SAM_FILE}"
[ -s "${SAM_FILE}" ] || die "winpr-hash 未生成 SAM 文件"

if /usr/sbin/lsof -nP -iTCP:"${PORT}" -sTCP:LISTEN >/dev/null 2>&1; then
    die "端口 ${PORT} 已被占用，无法启动本地 shadow server"
fi

log "启动 NLA+TLS shadow server（127.0.0.1:${PORT}, -may-interact）"
env -u DISPLAY "${SHADOW}" /bind-address:127.0.0.1 "/port:${PORT}" "/sam-file:${SAM_FILE}" /sec:nla -may-interact >"${TMP_DIR}/shadow.log" 2>&1 &
SHADOW_PID=$!
ready=0
for _ in $(seq 1 40); do
    if /usr/sbin/lsof -nP -iTCP:"${PORT}" -sTCP:LISTEN >/dev/null 2>&1; then
        ready=1
        break
    fi
    if ! kill -0 "${SHADOW_PID}" 2>/dev/null; then
        die "shadow 提前退出：$(cat "${TMP_DIR}/shadow.log" 2>/dev/null || true)"
    fi
    sleep 0.1
done
[ "${ready}" -eq 1 ] || die "shadow 未监听端口 ${PORT}"

log "运行 RDP 会话生命周期测试（helper=${HELPER}）"
(
    cd "${ROOT_DIR}/Core"
    DOCKMOOR_RDP_HELPER="${HELPER}" \
    DOCKMOOR_RDP_TEST_PORT="${PORT}" \
    go test -count=1 -v -run '^TestRDPSessionLocalServer$' ./internal/rdp
)

log "运行 RPC 会话创建/证书确认/二进制帧流/输入测试"
(
    cd "${ROOT_DIR}/Core"
    DOCKMOOR_RDP_HELPER="${HELPER}" \
    DOCKMOOR_RDP_TEST_PORT="${PORT}" \
    go test -count=1 -v -run '^TestRDPSessionRPCLocalServer$' ./internal/rpc
)

kill "${SHADOW_PID}" 2>/dev/null || true
sleep 0.2
kill -9 "${SHADOW_PID}" 2>/dev/null || true
wait "${SHADOW_PID}" 2>/dev/null || true
SHADOW_PID=""

if pgrep -f "${HELPER} --ring-dir" >/dev/null 2>&1; then
    die "验证结束后仍有残留 DockmoorRDPHelper 进程"
fi
if compgen -G "${TMPDIR:-/tmp}/dockmoor-rdp-ring-*" >/dev/null 2>&1; then
    die "验证结束后仍有残留 dockmoor-rdp-ring 临时目录"
fi
log "通过：RDP 会话创建/证书确认/拒绝、二进制帧流、键鼠输入、4K 分辨率与 helper 崩溃检测/清理均正常"
