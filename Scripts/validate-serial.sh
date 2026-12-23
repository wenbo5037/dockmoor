#!/bin/bash
#
# validate-serial.sh — 路线图 E3 串口阶段真实验证与内存报告
#
# 在临时 HOME 下启动当前源码构建的 dockmoord，用伪终端（pty）模拟串口设备，
# 通过真实 Unix socket JSON-RPC 与二进制终端流验证：
#   - 无设备/不存在设备时 serial.list 正常、打开返回 -32070 且内核不崩溃
#   - 串口输入/输出走二进制帧、正常关闭退出码 0
#   - 模拟设备拔出：先收到 Error 帧、再收到 Exit(-1)，会话状态 failed
#   - 清理后重新打开新设备成功（重开）
#   - 20 个并发串口会话与 2 MiB 连续输出前后的内核 RSS 内存报告
# 不触碰真实 hosts.db / ~/.ssh/known_hosts / 真实 macOS Keychain。
#
# 用法：Scripts/validate-serial.sh
#   KEEP=1 保留临时目录用于排查（默认结束后清理）
#
set -euo pipefail

ROOT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
KEEP="${KEEP:-0}"

[ "$(uname -s)" = "Darwin" ] || { echo "仅支持在 macOS 上运行" >&2; exit 1; }
for cmd in go python3 ps pgrep; do
    command -v "$cmd" >/dev/null 2>&1 || { echo "缺少命令：${cmd}" >&2; exit 1; }
done

BASE="$(mktemp -d /tmp/dvXXXXXX)"
DAEMON_PID=""

cleanup() {
    set +e
    if [ -n "${DAEMON_PID}" ] && kill -0 "${DAEMON_PID}" 2>/dev/null; then
        kill "${DAEMON_PID}" 2>/dev/null
        sleep 0.2
        kill -9 "${DAEMON_PID}" 2>/dev/null
    fi
    if [ "${KEEP}" = "1" ]; then
        echo "保留临时目录：${BASE}"
    else
        rm -rf "${BASE}"
    fi
}
trap cleanup EXIT INT TERM

REAL_DB="${HOME}/Library/Application Support/Dockmoor/hosts.db"
REAL_KH="${HOME}/.ssh/known_hosts"
REAL_DB_BEFORE=""
REAL_KH_BEFORE=""
[ -f "${REAL_DB}" ] && REAL_DB_BEFORE="$(shasum -a 256 "${REAL_DB}" | awk '{print $1}')"
[ -f "${REAL_KH}" ] && REAL_KH_BEFORE="$(shasum -a 256 "${REAL_KH}" | awk '{print $1}')"

echo "[validate-serial] 临时目录 ${BASE}"
(cd "${ROOT_DIR}/Core" && go build -o "${BASE}/dockmoord" ./cmd/dockmoord)

HOME="${BASE}" "${BASE}/dockmoord" >"${BASE}/daemon.log" 2>&1 &
DAEMON_PID=$!
SOCK="${BASE}/Library/Application Support/Dockmoor/run/core.sock"
ready=0
for _ in $(seq 1 100); do
    if [ -S "${SOCK}" ]; then ready=1; break; fi
    if ! kill -0 "${DAEMON_PID}" 2>/dev/null; then break; fi
    sleep 0.1
done
if [ "${ready}" != "1" ]; then
    echo "dockmoord 启动失败：" >&2
    cat "${BASE}/daemon.log" >&2 || true
    exit 1
fi

python3 "${ROOT_DIR}/Scripts/serial_validation.py" "${BASE}" "${DAEMON_PID}"
wait "${DAEMON_PID}"
DAEMON_EXIT=$?
echo "[validate-serial] dockmoord 退出码 ${DAEMON_EXIT}"
[ "${DAEMON_EXIT}" = "0" ] || { cat "${BASE}/daemon.log" >&2; exit 1; }

if [ -n "${REAL_DB_BEFORE}" ]; then
    REAL_DB_AFTER="$(shasum -a 256 "${REAL_DB}" 2>/dev/null | awk '{print $1}')"
    [ "${REAL_DB_AFTER}" = "${REAL_DB_BEFORE}" ] || { echo "真实 hosts.db 被修改！" >&2; exit 1; }
fi
if [ -n "${REAL_KH_BEFORE}" ]; then
    REAL_KH_AFTER="$(shasum -a 256 "${REAL_KH}" 2>/dev/null | awk '{print $1}')"
    [ "${REAL_KH_AFTER}" = "${REAL_KH_BEFORE}" ] || { echo "真实 known_hosts 被修改！" >&2; exit 1; }
fi
echo "[validate-serial] 真实 hosts.db/known_hosts 未修改"
