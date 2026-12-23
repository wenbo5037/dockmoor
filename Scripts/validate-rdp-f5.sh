#!/bin/bash
#
# validate-rdp-f5.sh — F5 真实 RDP 服务全链路验收与采样
#
# 验证内容：
#   1. 依次运行 F1–F4 的四个 RDP 验证脚本（helper、连接/证书、帧/输入、会话/RPC/流/4K）
#   2. RDP 包并发竞态测试（go test -race）
#   3. 在真实本地 NLA+TLS shadow server 上采样 1080p 与 4K 的会话首帧延迟、helper RSS 与 Go 堆占用
#   4. 校验结束后无残留 helper / shadow 进程与帧环目录
#
# 说明：本脚本使用 Homebrew FreeRDP 3.35.0 的 freerdp-shadow-cli 作为真实 RDP 服务端
# （实现 NLA+TLS/TLS/旧式 RDP Security 协商，macOS 后端不需要 X11/Xvfb）；不修改真实
# ~/Library/Application Support/Dockmoor 与系统 Keychain。外部 Windows/第三方 RDP 主机
# 验证清单见 Reports/RDP_VALIDATION.md。
#
# 用法：
#   ./Scripts/build-mac.sh
#   ./Scripts/validate-rdp-f5.sh [helper路径]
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
PORT="${DOCKMOOR_RDP_F5_PORT:-13395}"

log() { printf '[validate-rdp-f5] %s\n' "$*"; }
die() { printf '[validate-rdp-f5] 错误：%s\n' "$*" >&2; exit 1; }

[ -x "${HELPER}" ] || die "未找到可执行 helper：${HELPER}（请先运行 ./Scripts/build-mac.sh）"
[ -x "${SHADOW}" ] || die "未找到 freerdp-shadow-cli：${SHADOW}"
[ -x "${HASH}" ] || die "未找到 winpr-hash：${HASH}"

TMP_DIR="$(mktemp -d "${TMPDIR:-/tmp}/dockmoor-rdp-f5.XXXXXX")"
SAM_FILE="${TMP_DIR}/sam"
SHADOW_PID=""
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

log "步骤 1/6：F1 helper 握手与帧环"
"${SCRIPT_DIR}/validate-rdp-helper.sh" "${HELPER}"

log "步骤 2/6：F2 连接条件、证书确认/拒绝与协议安全"
"${SCRIPT_DIR}/validate-rdp-connect.sh" "${HELPER}"

log "步骤 3/6：F3 离屏帧、脏矩形与输入转发"
"${SCRIPT_DIR}/validate-rdp-frames.sh" "${HELPER}"

log "步骤 4/6：F4 会话生命周期、RPC、二进制帧流、helper 崩溃与 4K"
"${SCRIPT_DIR}/validate-rdp-session.sh" "${HELPER}"

log "步骤 5/6：RDP/RPC 并发竞态测试"
(
    cd "${ROOT_DIR}/Core"
    go test -race -count=1 ./internal/rdp ./internal/rpc
)

log "步骤 6/6：真实本地 NLA+TLS shadow 的 1080p/4K 内存与首帧采样"
if /usr/sbin/lsof -nP -iTCP:"${PORT}" -sTCP:LISTEN >/dev/null 2>&1; then
    die "端口 ${PORT} 已被占用，无法启动内存采样 shadow server"
fi
"${HASH}" -u test -d TESTDOM -p secret -f sam > "${SAM_FILE}"
[ -s "${SAM_FILE}" ] || die "winpr-hash 未生成 SAM 文件"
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

MEM_OUT="${TMP_DIR}/memory.log"
(
    cd "${ROOT_DIR}/Core"
    DOCKMOOR_RDP_HELPER="${HELPER}" \
    DOCKMOOR_RDP_MEMORY_REPORT=1 \
    DOCKMOOR_RDP_TEST_PORT="${PORT}" \
    go test -count=1 -v -run '^TestRDPSessionMemoryReportLocalServer$' ./internal/rdp
) 2>&1 | tee "${MEM_OUT}"
grep -q 'RDP_REPORT .*profile=1080p' "${MEM_OUT}" || die "未获得 1080p 采样结果"
grep -q 'RDP_REPORT .*profile=4K' "${MEM_OUT}" || die "未获得 4K 采样结果"

# 关闭本脚本启动的 shadow，再做残留检查。
kill "${SHADOW_PID}" 2>/dev/null || true
sleep 0.2
kill -9 "${SHADOW_PID}" 2>/dev/null || true
wait "${SHADOW_PID}" 2>/dev/null || true
SHADOW_PID=""

if pgrep -f "${HELPER} --ring-dir" >/dev/null 2>&1; then
    die "验证结束后仍有残留 DockmoorRDPHelper 进程"
fi
if pgrep -f "freerdp-shadow-cli .*:${PORT}" >/dev/null 2>&1; then
    die "验证结束后仍有残留 shadow 进程"
fi

log "通过：F1–F4 真实 shadow 全链路、RPC 竞态测试与 1080p/4K 采样全部完成"
log "完成时间：$(date '+%Y-%m-%d %H:%M:%S %Z')"
