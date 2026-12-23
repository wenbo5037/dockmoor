#!/usr/bin/env bash
# 阶段 I3：dockmoord 信号/RPC 退出、活跃会话回收与陈旧 socket 重启验证。
set -euo pipefail

ROOT="$(cd "$(dirname "$0")/.." && pwd)"
BASE="$(mktemp -d /tmp/dlXXXXXX)"
cleanup() { rm -rf "${BASE}"; }
trap cleanup EXIT INT TERM

for cmd in go python3 pgrep ps; do
  command -v "$cmd" >/dev/null 2>&1 || { echo "缺少命令：${cmd}" >&2; exit 1; }
done

REAL_DB="${HOME}/Library/Application Support/Dockmoor/hosts.db"
REAL_KH="${HOME}/.ssh/known_hosts"
REAL_DB_BEFORE=""
REAL_KH_BEFORE=""
[ -f "${REAL_DB}" ] && REAL_DB_BEFORE="$(shasum -a 256 "${REAL_DB}" | awk '{print $1}')"
[ -f "${REAL_KH}" ] && REAL_KH_BEFORE="$(shasum -a 256 "${REAL_KH}" | awk '{print $1}')"

echo "[validate-core-lifecycle] 临时目录 ${BASE}"
(cd "${ROOT}/Core" && go build -o "${BASE}/dockmoord" ./cmd/dockmoord)
python3 "${ROOT}/Scripts/lifecycle_core.py" "${BASE}/dockmoord" "${BASE}"

if [ -n "${REAL_DB_BEFORE}" ]; then
  REAL_DB_AFTER="$(shasum -a 256 "${REAL_DB}" 2>/dev/null | awk '{print $1}')"
  [ "${REAL_DB_AFTER}" = "${REAL_DB_BEFORE}" ] || { echo "真实 hosts.db 被修改！" >&2; exit 1; }
fi
if [ -n "${REAL_KH_BEFORE}" ]; then
  REAL_KH_AFTER="$(shasum -a 256 "${REAL_KH}" 2>/dev/null | awk '{print $1}')"
  [ "${REAL_KH_AFTER}" = "${REAL_KH_BEFORE}" ] || { echo "真实 known_hosts 被修改！" >&2; exit 1; }
fi
echo "[validate-core-lifecycle] 真实 hosts.db/known_hosts 未修改"
echo "[validate-core-lifecycle] 通过：SIGTERM/SIGINT/RPC shutdown/SIGKILL 子进程回收与陈旧 socket 重启均正常"
