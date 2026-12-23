#!/bin/bash
#
# validate-telnet.sh — 路线图 G1 Telnet 内核/RPC 真实验证
#
# 在临时 HOME 下启动当前源码构建的 dockmoord，启动本地 Python Telnet 模拟服务端，
# 通过真实 Unix socket JSON-RPC 与二进制终端流验证：
#   - Telnet 默认关闭（telnet.status=false；session.create(kind=telnet) 返回 -32090 且不拨号）
#   - 必须 telnet.setEnabled(enabled=true, confirmInsecure=true) 显式启用，缺失确认返回 -32602
#   - 目标/端口/尺寸参数校验、异步 connecting→running
#   - IAC 选项协商（ECHO/SGA/NAWS/TTYPE 接受、未知选项拒绝）、输出剥离与 0xFF 还原
#   - 终端流 Input/Data、0xFF 转义、resize→NAWS、关闭开关只阻止新会话、Exit(0)
#   - 连接被拒绝 → failed + Error/Exit(-1)
# 不触碰真实 hosts.db / ~/.ssh/known_hosts / 真实 macOS Keychain。
#
# 用法：Scripts/validate-telnet.sh
#   KEEP=1 保留临时目录用于排查（默认结束后清理）
#
set -euo pipefail

ROOT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
KEEP="${KEEP:-0}"

[ "$(uname -s)" = "Darwin" ] || { echo "仅支持在 macOS 上运行" >&2; exit 1; }
for cmd in go python3; do
    command -v "$cmd" >/dev/null 2>&1 || { echo "缺少命令：${cmd}" >&2; exit 1; }
done

BASE="$(mktemp -d /tmp/dtXXXXXX)"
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

echo "[validate-telnet] 临时目录 ${BASE}"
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

python3 "${ROOT_DIR}/Scripts/telnet_validation.py" "${BASE}" "${DAEMON_PID}"
wait "${DAEMON_PID}"
DAEMON_EXIT=$?
echo "[validate-telnet] dockmoord 退出码 ${DAEMON_EXIT}"
[ "${DAEMON_EXIT}" = "0" ] || { cat "${BASE}/daemon.log" >&2; exit 1; }

if [ -n "${REAL_DB_BEFORE}" ]; then
    REAL_DB_AFTER="$(shasum -a 256 "${REAL_DB}" 2>/dev/null | awk '{print $1}')"
    [ "${REAL_DB_AFTER}" = "${REAL_DB_BEFORE}" ] || { echo "真实 hosts.db 被修改！" >&2; exit 1; }
fi
if [ -n "${REAL_KH_BEFORE}" ]; then
    REAL_KH_AFTER="$(shasum -a 256 "${REAL_KH}" 2>/dev/null | awk '{print $1}')"
    [ "${REAL_KH_AFTER}" = "${REAL_KH_BEFORE}" ] || { echo "真实 known_hosts 被修改！" >&2; exit 1; }
fi
echo "[validate-telnet] 真实 hosts.db/known_hosts 未修改"
echo "[validate-telnet] 通过：默认关闭/显式启用/协商/输入输出/NAWS/关闭/连接失败均正常"
