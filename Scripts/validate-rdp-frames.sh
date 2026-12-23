#!/bin/bash
#
# validate-rdp-frames.sh — F3 离屏 framebuffer / 脏矩形 / 输入转发验证
#
# 依赖：/opt/homebrew/opt/freerdp/bin/freerdp-shadow-cli、winpr-hash（macOS 后端不需要 X11/Xvfb）
# 验证内容：
#   1. 连接本地 NLA+TLS shadow server，helper 建立 GDI 离屏 framebuffer
#   2. 通过共享内存三缓冲收到首帧（1920x1080 BGRA8888 完整帧）
#   3. 若 shadow 继续推送更新，校验后续帧序号递增与脏矩形合法
#   4. 通过控制通道转发键盘、Unicode、鼠标移动/点击/滚轮输入
#   5. 结束后 helper 退出、无残留帧环/临时目录/进程
#   注意：shadow server 以 -may-interact 启动，只观察客户端输入而不注入本机桌面。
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

log() { printf '[validate-rdp-frames] %s\n' "$*"; }
die() { printf '[validate-rdp-frames] 错误：%s\n' "$*" >&2; exit 1; }

[ -x "${HELPER}" ] || die "未找到可执行 helper：${HELPER}（请先运行 ./Scripts/build-mac.sh）"
[ -x "${SHADOW}" ] || die "未找到 freerdp-shadow-cli：${SHADOW}"
[ -x "${HASH}" ] || die "未找到 winpr-hash：${HASH}"

TMP_DIR="$(mktemp -d "${TMPDIR:-/tmp}/dockmoor-rdp-frames.XXXXXX")"
SAM_FILE="${TMP_DIR}/sam"
SHADOW_PID=""
PORT=13392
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

log "运行真实帧缓冲与输入转发测试（helper=${HELPER}）"
(
    cd "${ROOT_DIR}/Core"
    DOCKMOOR_RDP_HELPER="${HELPER}" \
    DOCKMOOR_RDP_TEST_PORT="${PORT}" \
    go test -count=1 -v -run '^TestFramesAndInputLocalServer$' ./internal/rdp
)

kill "${SHADOW_PID}" 2>/dev/null || true
sleep 0.2
kill -9 "${SHADOW_PID}" 2>/dev/null || true
wait "${SHADOW_PID}" 2>/dev/null || true
SHADOW_PID=""

if pgrep -f "${HELPER} --ring-dir" >/dev/null 2>&1; then
    die "验证结束后仍有残留 DockmoorRDPHelper 进程"
fi
log "通过：离屏 framebuffer、共享内存三缓冲、脏矩形读取、键鼠/Unicode 输入转发与清理均正常"
