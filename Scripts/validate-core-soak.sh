#!/usr/bin/env bash
# 阶段 I2：Go 内核 IPC/会话 soak 与资源回收验证。
# 临时 HOME 启动当前源码构建的 dockmoord，验证控制连接循环、串行/并发本地会话、
# 半开 IPC 回收、fd/RSS 采样与 daemon 正常关闭；不触碰真实数据目录与 known_hosts。
set -euo pipefail

ROOT="$(cd "$(dirname "$0")/.." && pwd)"
BASE="$(mktemp -d /tmp/dsXXXXXX)"
DAEMON_PID=""
cleanup() {
  set +e
  if [ -n "${DAEMON_PID}" ] && kill -0 "${DAEMON_PID}" 2>/dev/null; then
    kill "${DAEMON_PID}" 2>/dev/null
    sleep 0.2
    kill -9 "${DAEMON_PID}" 2>/dev/null
  fi
  rm -rf "${BASE}"
}
trap cleanup EXIT INT TERM

for cmd in go python3 ps lsof; do
  command -v "$cmd" >/dev/null 2>&1 || { echo "缺少命令：${cmd}" >&2; exit 1; }
done

REAL_DB="${HOME}/Library/Application Support/Dockmoor/hosts.db"
REAL_KH="${HOME}/.ssh/known_hosts"
REAL_DB_BEFORE=""
REAL_KH_BEFORE=""
[ -f "${REAL_DB}" ] && REAL_DB_BEFORE="$(shasum -a 256 "${REAL_DB}" | awk '{print $1}')"
[ -f "${REAL_KH}" ] && REAL_KH_BEFORE="$(shasum -a 256 "${REAL_KH}" | awk '{print $1}')"

echo "[validate-core-soak] 临时目录 ${BASE}"
(cd "${ROOT}/Core" && go build -o "${BASE}/dockmoord" ./cmd/dockmoord)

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

python3 "${ROOT}/Scripts/soak_core.py" "${BASE}" "${DAEMON_PID}"
wait "${DAEMON_PID}"
DAEMON_EXIT=$?
echo "[validate-core-soak] dockmoord 退出码 ${DAEMON_EXIT}"
[ "${DAEMON_EXIT}" = "0" ] || { cat "${BASE}/daemon.log" >&2; exit 1; }

if [ -n "${REAL_DB_BEFORE}" ]; then
  REAL_DB_AFTER="$(shasum -a 256 "${REAL_DB}" 2>/dev/null | awk '{print $1}')"
  [ "${REAL_DB_AFTER}" = "${REAL_DB_BEFORE}" ] || { echo "真实 hosts.db 被修改！" >&2; exit 1; }
fi
if [ -n "${REAL_KH_BEFORE}" ]; then
  REAL_KH_AFTER="$(shasum -a 256 "${REAL_KH}" 2>/dev/null | awk '{print $1}')"
  [ "${REAL_KH_AFTER}" = "${REAL_KH_BEFORE}" ] || { echo "真实 known_hosts 被修改！" >&2; exit 1; }
fi
echo "[validate-core-soak] 真实 hosts.db/known_hosts 未修改"
echo "[validate-core-soak] 通过：控制连接循环/串行与并发本地会话/半开 IPC 回收/fd 与 RSS 资源曲线均正常"
