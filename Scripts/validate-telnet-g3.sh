#!/bin/bash
#
# validate-telnet-g3.sh — 路线图 G3 Telnet 真实主机/内存/稳定性验证
#
# 在临时 HOME 下启动当前源码构建的 dockmoord，并通过本机真实 GNU inetutils telnetd
# （gtelnetd，非模拟服务端）验证 Telnet 客户端链路、PTY 尺寸/NAWS、远端断开、
# 串行 20 轮、8 路并发×2 MiB、单会话 8 MiB 连续输出、10 秒长连接心跳、RSS 采样、
# 子进程/会话清理与关闭开关阻止新会话。
#
# 依赖：Go、Python 3、真实 gtelnetd（macOS 可通过 `brew install inetutils` 获取，
# 默认查找 /opt/homebrew/opt/inetutils/libexec/gtelnetd；也可用 TELNETD=... 指定）。
# 用法：Scripts/validate-telnet-g3.sh
#   KEEP=1 保留临时目录用于排查（默认结束后清理）
#   DOCKMOOR_TELNET_G3_ROUNDS / _CONCURRENCY / _CONCURRENCY_BYTES /
#   _THROUGHPUT_BYTES / _IDLE_SECONDS / _MAX_RSS_KB / _MAX_GROWTH_KB 可调参数
#
set -euo pipefail

ROOT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
KEEP="${KEEP:-0}"

[ "$(uname -s)" = "Darwin" ] || { echo "仅支持在 macOS 上运行" >&2; exit 1; }
for cmd in go python3 ps; do
    command -v "$cmd" >/dev/null 2>&1 || { echo "缺少命令：${cmd}" >&2; exit 1; }
done

find_telnetd() {
    if [ -n "${TELNETD:-}" ] && [ -x "${TELNETD}" ]; then
        printf '%s' "${TELNETD}"
        return 0
    fi
    if command -v gtelnetd >/dev/null 2>&1; then
        command -v gtelnetd
        return 0
    fi
    local candidate
    for candidate in \
        /opt/homebrew/opt/inetutils/libexec/gtelnetd \
        /usr/local/opt/inetutils/libexec/gtelnetd; do
        if [ -x "${candidate}" ]; then
            printf '%s' "${candidate}"
            return 0
        fi
    done
    if command -v brew >/dev/null 2>&1; then
        local prefix
        prefix="$(brew --prefix inetutils 2>/dev/null || true)"
        if [ -n "${prefix}" ] && [ -x "${prefix}/libexec/gtelnetd" ]; then
            printf '%s' "${prefix}/libexec/gtelnetd"
            return 0
        fi
    fi
    for candidate in /opt/homebrew/Cellar/inetutils/*/libexec/gtelnetd; do
        if [ -x "${candidate}" ]; then
            printf '%s' "${candidate}"
            return 0
        fi
    done
    return 1
}

TELNETD_PATH="$(find_telnetd || true)"
if [ -z "${TELNETD_PATH}" ]; then
    echo "未找到真实 GNU telnetd（gtelnetd）。请先执行：brew install inetutils，或设置 TELNETD=/path/to/gtelnetd" >&2
    exit 1
fi

BASE="$(mktemp -d /tmp/dt3XXXXXX)"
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

echo "[validate-telnet-g3] 临时目录 ${BASE}"
echo "[validate-telnet-g3] 真实 telnetd：${TELNETD_PATH}（$("${TELNETD_PATH}" --version | head -1)）"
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

python3 "${ROOT_DIR}/Scripts/telnet_stability.py" "${BASE}" "${DAEMON_PID}" "${TELNETD_PATH}"
wait "${DAEMON_PID}"
DAEMON_EXIT=$?
echo "[validate-telnet-g3] dockmoord 退出码 ${DAEMON_EXIT}"
[ "${DAEMON_EXIT}" = "0" ] || { cat "${BASE}/daemon.log" >&2; exit 1; }

if [ -n "${REAL_DB_BEFORE}" ]; then
    REAL_DB_AFTER="$(shasum -a 256 "${REAL_DB}" 2>/dev/null | awk '{print $1}')"
    [ "${REAL_DB_AFTER}" = "${REAL_DB_BEFORE}" ] || { echo "真实 hosts.db 被修改！" >&2; exit 1; }
fi
if [ -n "${REAL_KH_BEFORE}" ]; then
    REAL_KH_AFTER="$(shasum -a 256 "${REAL_KH}" 2>/dev/null | awk '{print $1}')"
    [ "${REAL_KH_AFTER}" = "${REAL_KH_BEFORE}" ] || { echo "真实 known_hosts 被修改！" >&2; exit 1; }
fi
echo "[validate-telnet-g3] 真实 hosts.db/known_hosts 未修改"
echo "[validate-telnet-g3] 通过：真实 telnetd/NAWS/远端断开/串行/并发/大流量/长连接/内存/清理均正常"
