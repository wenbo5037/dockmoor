#!/bin/bash
#
# validate-ssh.sh — 路线图 C11 SSH 阶段真实验证
#
# 在临时目录中启动本机 OpenSSH sshd 与临时 HOME 下的 dockmoord，
# 验证：首次连接主机指纹确认、known_hosts 变化硬拒绝、20 个并发 SSH 会话、
# 16 MiB 高输出背压与内核 RSS、断开重连、延迟统计。不触碰真实 hosts.db /
# ~/.ssh/known_hosts / 真实 macOS Keychain。
#
# 用法：Scripts/validate-ssh.sh
#   KEEP=1 保留临时目录用于排查（默认结束后清理）
#
set -euo pipefail

ROOT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
KEEP="${KEEP:-0}"

[ "$(uname -s)" = "Darwin" ] || { echo "仅支持在 macOS 上运行" >&2; exit 1; }
for cmd in go python3 ssh-keygen ssh-keyscan /usr/sbin/sshd ps pgrep; do
    command -v "$cmd" >/dev/null 2>&1 || { echo "缺少命令：$cmd" >&2; exit 1; }
done
[ -x /usr/sbin/sshd ] || { echo "缺少 /usr/sbin/sshd" >&2; exit 1; }

BASE="$(mktemp -d /tmp/dvXXXXXX)"
DAEMON_PID=""
SSHD_PID=""

cleanup() {
    set +e
    if [ -n "${DAEMON_PID}" ] && kill -0 "${DAEMON_PID}" 2>/dev/null; then
        kill "${DAEMON_PID}" 2>/dev/null
        sleep 0.2
        kill -9 "${DAEMON_PID}" 2>/dev/null
    fi
    if [ -n "${SSHD_PID}" ] && kill -0 "${SSHD_PID}" 2>/dev/null; then
        kill "${SSHD_PID}" 2>/dev/null
        sleep 0.2
        kill -9 "${SSHD_PID}" 2>/dev/null
    fi
    pkill -f "${BASE}/ssh/config" 2>/dev/null
    if [ "${KEEP}" = "1" ]; then
        echo "保留临时目录：${BASE}"
    else
        rm -rf "${BASE}"
    fi
}
trap cleanup EXIT INT TERM

mkdir -p "${BASE}/run" "${BASE}/ssh"
chmod 700 "${BASE}" "${BASE}/ssh"

PORT="$(python3 - <<'PY'
import socket
s = socket.socket()
s.bind(("127.0.0.1", 0))
print(s.getsockname()[1])
s.close()
PY
)"

REAL_DB="${HOME}/Library/Application Support/Dockmoor/hosts.db"
REAL_KH="${HOME}/.ssh/known_hosts"
REAL_DB_BEFORE=""
REAL_KH_BEFORE=""
[ -f "${REAL_DB}" ] && REAL_DB_BEFORE="$(shasum -a 256 "${REAL_DB}" | awk '{print $1}')"
[ -f "${REAL_KH}" ] && REAL_KH_BEFORE="$(shasum -a 256 "${REAL_KH}" | awk '{print $1}')"

echo "[validate-ssh] 临时目录 ${BASE}，sshd 端口 ${PORT}"
(cd "${ROOT_DIR}/Core" && go build -o "${BASE}/dockmoord" ./cmd/dockmoord)

ssh-keygen -q -t ed25519 -N '' -f "${BASE}/ssh/id_ed25519" -C dockmoor-validation-client
ssh-keygen -q -t ed25519 -N '' -f "${BASE}/ssh/sshd_ed25519_a" -C dockmoor-validation-host-a
ssh-keygen -q -t ed25519 -N '' -f "${BASE}/ssh/sshd_ed25519_b" -C dockmoor-validation-host-b
cp "${BASE}/ssh/id_ed25519.pub" "${BASE}/ssh/authorized_keys"
chmod 600 "${BASE}/ssh/authorized_keys" "${BASE}/ssh/id_ed25519" \
    "${BASE}/ssh/sshd_ed25519_a" "${BASE}/ssh/sshd_ed25519_b"
: > "${BASE}/ssh/known_hosts"
chmod 600 "${BASE}/ssh/known_hosts"

cat > "${BASE}/sshd_config" <<EOF
Port ${PORT}
ListenAddress 127.0.0.1
HostKey ${BASE}/ssh/sshd_ed25519_a
PidFile ${BASE}/run/sshd.pid
AuthorizedKeysFile ${BASE}/ssh/authorized_keys
StrictModes no
UsePAM no
PasswordAuthentication no
KbdInteractiveAuthentication no
PubkeyAuthentication yes
PermitRootLogin no
AllowUsers $(id -un)
MaxSessions 100
MaxStartups 100:30:200
Subsystem sftp /usr/libexec/sftp-server
LogLevel ERROR
EOF

cat > "${BASE}/ssh/config" <<EOF
Host lab
  HostName 127.0.0.1
  Port ${PORT}
  User $(id -un)
  IdentityFile ${BASE}/ssh/id_ed25519
  UserKnownHostsFile ${BASE}/ssh/known_hosts
  StrictHostKeyChecking ask
  IdentitiesOnly yes
EOF
chmod 600 "${BASE}/ssh/config"

/usr/sbin/sshd -D -f "${BASE}/sshd_config" -E "${BASE}/sshd.log" &
SSHD_PID=$!

# 等待 sshd 监听端口。
ready=0
for _ in $(seq 1 50); do
    if python3 - "${PORT}" <<'PY'
import socket, sys
s = socket.socket()
s.settimeout(0.2)
try:
    s.connect(("127.0.0.1", int(sys.argv[1])))
    sys.exit(0)
except OSError:
    sys.exit(1)
finally:
    s.close()
PY
    then ready=1; break; fi
    sleep 0.1
done
[ "${ready}" = "1" ] || { echo "sshd 未能启动" >&2; cat "${BASE}/sshd.log" >&2 || true; exit 1; }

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

python3 "${ROOT_DIR}/Scripts/ssh_validation.py" "${BASE}" "${PORT}" "${DAEMON_PID}"
wait "${DAEMON_PID}"
DAEMON_EXIT=$?
echo "[validate-ssh] dockmoord 退出码 ${DAEMON_EXIT}"
[ "${DAEMON_EXIT}" = "0" ] || { cat "${BASE}/daemon.log" >&2; exit 1; }
SHA="$(shasum -a 256 "${BASE}/Library/Application Support/Dockmoor/hosts.db" | awk '{print $1}')"
echo "[validate-ssh] 临时 hosts.db sha256 ${SHA:0:16}…"
if [ -n "${REAL_DB_BEFORE}" ]; then
    REAL_DB_AFTER="$(shasum -a 256 "${REAL_DB}" 2>/dev/null | awk '{print $1}')"
    [ "${REAL_DB_AFTER}" = "${REAL_DB_BEFORE}" ] || { echo "真实 hosts.db 被修改！" >&2; exit 1; }
fi
if [ -n "${REAL_KH_BEFORE}" ]; then
    REAL_KH_AFTER="$(shasum -a 256 "${REAL_KH}" 2>/dev/null | awk '{print $1}')"
    [ "${REAL_KH_AFTER}" = "${REAL_KH_BEFORE}" ] || { echo "真实 known_hosts 被修改！" >&2; exit 1; }
fi
echo "[validate-ssh] 已校验真实 hosts.db 与 ~/.ssh/known_hosts 未变化"
