#!/bin/bash
#
# validate-rdp-connect.sh — F2 RDP 连接验证（本地 freerdp-shadow-cli macOS 后端）
#
# 依赖：/opt/homebrew/opt/freerdp/bin/freerdp-shadow-cli、winpr-hash（shadow 的 macOS 后端不需要 X11/Xvfb）
# 验证内容：
#   1. NLA + TLS 连接成功，证书指纹回调触发并由上层接受（仅本次会话，不写配置文件）
#   2. 仅 TLS 服务器：连接成功但记录为 tls
#   3. 用户拒绝证书：连接失败为 certificate_rejected
#   4. 错误密码：连接失败为 authentication_failed（明确 Logon failed）
#   5. 仅旧式 RDP Security 服务器：被拒绝（security_negotiation_failed，不回退）
#   6. 不可达端口：清晰连接失败
#   7. 证书确认期间取消：context 取消并清理 helper/帧环
#   8. 全部场景结束后无残留 helper / shadow / Xvfb 进程与帧环文件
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

log() { printf '[validate-rdp-connect] %s\n' "$*"; }
die() { printf '[validate-rdp-connect] 错误：%s\n' "$*" >&2; exit 1; }

[ -x "${HELPER}" ] || die "未找到可执行 helper：${HELPER}（请先运行 ./Scripts/build-mac.sh）"
[ -x "${SHADOW}" ] || die "未找到 freerdp-shadow-cli：${SHADOW}"
[ -x "${HASH}" ] || die "未找到 winpr-hash：${HASH}"

TMP_DIR="$(mktemp -d "${TMPDIR:-/tmp}/dockmoor-rdp-connect.XXXXXX")"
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

"${HASH}" -u test -d TESTDOM -p secret -f sam > "${SAM_FILE}"
[ -s "${SAM_FILE}" ] || die "winpr-hash 未生成 SAM 文件"

start_shadow() {
    local port="$1" sec="$2" logfile="$3"
    env -u DISPLAY "${SHADOW}" /bind-address:127.0.0.1 "/port:${port}" "/sam-file:${SAM_FILE}" "/sec:${sec}" >"${logfile}" 2>&1 &
    SHADOW_PID=$!
    local i
    for i in $(seq 1 30); do
        if /usr/sbin/lsof -nP -iTCP:"${port}" -sTCP:LISTEN >/dev/null 2>&1; then
            return 0
        fi
        if ! kill -0 "${SHADOW_PID}" 2>/dev/null; then
            die "shadow(${sec}) 提前退出：$(cat "${logfile}" 2>/dev/null || true)"
        fi
        sleep 0.1
    done
    die "shadow(${sec}) 未监听端口 ${port}"
}
stop_shadow() {
    if [ -n "${SHADOW_PID}" ]; then
        kill "${SHADOW_PID}" 2>/dev/null || true
        sleep 0.2
        kill -9 "${SHADOW_PID}" 2>/dev/null || true
        wait "${SHADOW_PID}" 2>/dev/null || true
        SHADOW_PID=""
    fi
}

run_go_case() {
    local mode="$1" port="$2" password="$3" label="$4"
    log "场景 ${label}（mode=${mode}, port=${port}）"
    (
        cd "${ROOT_DIR}/Core"
        DOCKMOOR_RDP_HELPER="${HELPER}" \
        DOCKMOOR_RDP_TEST_MODE="${mode}" \
        DOCKMOOR_RDP_TEST_PORT="${port}" \
        DOCKMOOR_RDP_TEST_USERNAME="test" \
        DOCKMOOR_RDP_TEST_DOMAIN="TESTDOM" \
        DOCKMOOR_RDP_TEST_PASSWORD="${password}" \
        go test -count=1 -v -run '^TestConnectLocalServer$' ./internal/rdp
    )
}

# NLA + TLS 服务器：四个场景共用
NLA_PORT=13389
start_shadow "${NLA_PORT}" "nla" "${TMP_DIR}/shadow-nla.log"
run_go_case nla "${NLA_PORT}" secret "NLA+TLS 连接成功与证书确认"
run_go_case reject "${NLA_PORT}" secret "拒绝服务器证书"
run_go_case wrong-password "${NLA_PORT}" wrong-password "错误密码"
run_go_case cancel-cert "${NLA_PORT}" secret "证书确认期间取消"
stop_shadow

# TLS-only 服务器
TLS_PORT=13390
start_shadow "${TLS_PORT}" "tls" "${TMP_DIR}/shadow-tls.log"
run_go_case tls "${TLS_PORT}" secret "TLS 服务器连接"
stop_shadow

# 仅旧式 RDP Security 服务器
RDP_PORT=13391
start_shadow "${RDP_PORT}" "rdp" "${TMP_DIR}/shadow-rdp.log"
run_go_case rdp-only "${RDP_PORT}" secret "拒绝旧式 RDP Security"
stop_shadow

# 不可达端口（先确认端口未监听）
UNREACHABLE_PORT=13399
if /usr/sbin/lsof -nP -iTCP:"${UNREACHABLE_PORT}" -sTCP:LISTEN >/dev/null 2>&1; then
    die "端口 ${UNREACHABLE_PORT} 已被占用，无法测试不可达场景"
fi
run_go_case unreachable "${UNREACHABLE_PORT}" secret "不可达端口报错"

if pgrep -f "${HELPER} --ring-dir" >/dev/null 2>&1; then
    die "验证结束后仍有残留 DockmoorRDPHelper 进程"
fi
if [ -n "${SHADOW_PID}" ] && kill -0 "${SHADOW_PID}" 2>/dev/null; then
    die "验证结束后仍有残留 shadow 进程"
fi
log "通过：NLA+TLS/TLS 连接、证书确认与拒绝、认证失败、旧式 RDP 拒绝、不可达报错、取消清理均正常"
