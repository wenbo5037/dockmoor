#!/usr/bin/env bash
# 阶段 I7：真实 OpenSSH 全栈 soak 验证（SSH 交互 + SFTP 传输 + 本地端口转发 + IPC）。
# 临时 HOME 启动当前源码构建的 dockmoord 与本机 sshd，循环执行真实协议操作，
# 采样 RSS/fd、检查退出与进程清理；不触碰真实 hosts.db / ~/.ssh / Keychain。
set -euo pipefail

ROOT="$(cd "$(dirname "$0")/.." && pwd)"
BASE="$(mktemp -d /tmp/dfXXXXXX)"
DAEMON_PID=""
SSHD_PID=""
KEEP="${KEEP:-0}"

cleanup() {
  set +e
  if [ -n "${DAEMON_PID}" ] && kill -0 "${DAEMON_PID}" 2>/dev/null; then
    kill "${DAEMON_PID}" 2>/dev/null
    sleep 0.2
    kill -9 "${DAEMON_PID}" 2>/dev/null
  fi
  if [ -n "${SSHD_PID}" ] && kill -0 "${SSHD_PID}" 2>/dev/null; then
    kill "${SSHD_PID}" 2>/dev/null
    sleep 0.1
    kill -9 "${SSHD_PID}" 2>/dev/null
  fi
  pkill -f "${BASE}/ssh/config" 2>/dev/null || true
  if [ "${KEEP}" = "1" ]; then
    echo "[validate-core-fullstack-soak] 保留临时目录 ${BASE}"
  else
    rm -rf "${BASE}"
  fi
}
trap cleanup EXIT INT TERM

[ "$(uname -s)" = "Darwin" ] || { echo "仅支持 macOS" >&2; exit 1; }
for cmd in go python3 ssh-keygen awk ps lsof /usr/sbin/sshd; do
  command -v "$cmd" >/dev/null 2>&1 || { echo "缺少命令：${cmd}" >&2; exit 1; }
done
[ -x /usr/libexec/sftp-server ] || { echo "缺少 /usr/libexec/sftp-server" >&2; exit 1; }

mkdir -p "${BASE}/ssh" "${BASE}/.ssh" "${BASE}/run"
chmod 700 "${BASE}" "${BASE}/ssh" "${BASE}/.ssh"
PORT="$(python3 - <<'PY'
import socket
s = socket.socket(); s.bind(("127.0.0.1", 0)); print(s.getsockname()[1]); s.close()
PY
)"

REAL_DB="${HOME}/Library/Application Support/Dockmoor/hosts.db"
REAL_KH="${HOME}/.ssh/known_hosts"
REAL_DB_BEFORE=""
REAL_KH_BEFORE=""
[ -f "${REAL_DB}" ] && REAL_DB_BEFORE="$(shasum -a 256 "${REAL_DB}" | awk '{print $1}')"
[ -f "${REAL_KH}" ] && REAL_KH_BEFORE="$(shasum -a 256 "${REAL_KH}" | awk '{print $1}')"

echo "[validate-core-fullstack-soak] 临时目录 ${BASE}，sshd 端口 ${PORT}"
(cd "${ROOT}/Core" && go build -o "${BASE}/dockmoord" ./cmd/dockmoord)

ssh-keygen -q -t ed25519 -N '' -f "${BASE}/ssh/id_ed25519" -C dockmoor-fullstack-client
ssh-keygen -q -t ed25519 -N '' -f "${BASE}/ssh/sshd_ed25519" -C dockmoor-fullstack-host
cp "${BASE}/ssh/id_ed25519.pub" "${BASE}/ssh/authorized_keys"
chmod 600 "${BASE}/ssh/authorized_keys" "${BASE}/ssh/id_ed25519" "${BASE}/ssh/sshd_ed25519"
: > "${BASE}/ssh/known_hosts"
chmod 600 "${BASE}/ssh/known_hosts"

cat > "${BASE}/sshd_config" <<SSHD
Port ${PORT}
ListenAddress 127.0.0.1
HostKey ${BASE}/ssh/sshd_ed25519
PidFile ${BASE}/run/sshd.pid
AuthorizedKeysFile ${BASE}/ssh/authorized_keys
StrictModes no
UsePAM no
PasswordAuthentication no
KbdInteractiveAuthentication no
PubkeyAuthentication yes
PermitRootLogin no
AllowUsers $(id -un)
AllowTcpForwarding yes
MaxSessions 20
Subsystem sftp /usr/libexec/sftp-server
LogLevel ERROR
SSHD

cat > "${BASE}/ssh/config" <<SSHCONF
Host lab
  HostName 127.0.0.1
  Port ${PORT}
  User $(id -un)
  IdentityFile ${BASE}/ssh/id_ed25519
  UserKnownHostsFile ${BASE}/ssh/known_hosts
  StrictHostKeyChecking yes
  IdentitiesOnly yes
SSHCONF
chmod 600 "${BASE}/ssh/config"

# 直接用本地生成的主机公钥构造 known_hosts，避免 ssh-keyscan 发起额外
# 未认证连接触发 OpenSSH 10.6+ PerSourcePenalties。
awk -v h="[127.0.0.1]:${PORT}" '{print h " " $1 " " $2}' "${BASE}/ssh/sshd_ed25519.pub" > "${BASE}/ssh/known_hosts"
chmod 600 "${BASE}/ssh/known_hosts"

/usr/sbin/sshd -D -f "${BASE}/sshd_config" -E "${BASE}/sshd.log" &
SSHD_PID=$!
ready=0
for _ in $(seq 1 60); do
  if /usr/sbin/lsof -nP -iTCP:"${PORT}" -sTCP:LISTEN >/dev/null 2>&1; then
    ready=1
    break
  fi
  sleep 0.1
done
[ "${ready}" = "1" ] || { cat "${BASE}/sshd.log" >&2 || true; echo "sshd 未就绪" >&2; exit 1; }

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
  cat "${BASE}/daemon.log" >&2 || true
  echo "dockmoord 启动失败" >&2
  exit 1
fi

python3 "${ROOT}/Scripts/fullstack_soak.py" "${BASE}" "${PORT}" "${DAEMON_PID}"
wait "${DAEMON_PID}"
DAEMON_EXIT=$?
echo "[validate-core-fullstack-soak] dockmoord 退出码 ${DAEMON_EXIT}"
[ "${DAEMON_EXIT}" = "0" ] || { cat "${BASE}/daemon.log" >&2; exit 1; }

if [ -n "${REAL_DB_BEFORE}" ]; then
  REAL_DB_AFTER="$(shasum -a 256 "${REAL_DB}" 2>/dev/null | awk '{print $1}')"
  [ "${REAL_DB_AFTER}" = "${REAL_DB_BEFORE}" ] || { echo "真实 hosts.db 被修改！" >&2; exit 1; }
fi
if [ -n "${REAL_KH_BEFORE}" ]; then
  REAL_KH_AFTER="$(shasum -a 256 "${REAL_KH}" 2>/dev/null | awk '{print $1}')"
  [ "${REAL_KH_AFTER}" = "${REAL_KH_BEFORE}" ] || { echo "真实 known_hosts 被修改！" >&2; exit 1; }
fi
echo "[validate-core-fullstack-soak] 真实 hosts.db/known_hosts 未修改"
echo "[validate-core-fullstack-soak] 通过：SSH/SFTP/端口转发/控制连接循环与资源回收正常"
