#!/bin/bash
#
# validate-vnc-h3.sh — H3 VNC 内核会话 + 强制 SSH 隧道 + RPC/二进制帧流真实验证
#
# 依赖：已运行的 ./Scripts/build-mac.sh（build/Dockmoor.app 内的 dockmoord 与 VNCHelper）、
#       Homebrew libvncserver 0.9.15（pkg-config）、/usr/sbin/sshd、ssh-keygen、ssh-keyscan。
#
# 在临时目录中启动本机 OpenSSH sshd、真实 LibVNCServer 测试服务器与临时 HOME 下的
# Dockmoor.app dockmoord，验证：
#   1. session.create(kind=vnc) 强制经 SSH 本地端口转发（127.0.0.1），内部隧道不出现在 forward.list
#   2. FrameVNCBegin + FrameVNCChunk 首帧与周期脏块、FrameVNCInput 键盘/指针转发
#   3. 非法参数同步返回 RPC 错误、session.close 后流收到 Exit(0)
#   4. helper 与 ssh -L 转发进程全部退出，无残留；不触碰真实 hosts.db / ~/.ssh / Keychain
#
# 同时运行 Go 侧 H3 会话/RPC 集成测试（fake tunnel + 真实 helper/测试服务器）。
#
# 用法：./Scripts/validate-vnc-h3.sh
#   KEEP=1 保留临时目录用于排查（默认结束后清理）
#
set -euo pipefail

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
ROOT_DIR="$(cd "${SCRIPT_DIR}/.." && pwd)"
APP_DIR="${ROOT_DIR}/build/Dockmoor.app"
DAEMON="${APP_DIR}/Contents/MacOS/dockmoord"
HELPER="${APP_DIR}/Contents/Helpers/DockmoorVNCHelper"
KEEP="${KEEP:-0}"

log() { printf '[validate-vnc-h3] %s\n' "$*"; }
die() { printf '[validate-vnc-h3] 错误：%s\n' "$*" >&2; exit 1; }

[ "$(uname -s)" = "Darwin" ] || die "仅支持在 macOS 上运行"
for cmd in cc pkg-config python3 ssh-keygen ssh-keyscan /usr/sbin/sshd ps pgrep lsof; do
    command -v "$cmd" >/dev/null 2>&1 || die "缺少命令：$cmd"
done
[ -x "${DAEMON}" ] || die "未找到 dockmoord：${DAEMON}（请先运行 ./Scripts/build-mac.sh）"
[ -x "${HELPER}" ] || die "未找到 VNCHelper：${HELPER}（请先运行 ./Scripts/build-mac.sh）"
pkg-config --exists libvncserver || die "未找到 libvncserver 开发库（brew install libvncserver）"
VERSION="$(pkg-config --modversion libvncserver)"
[ "${VERSION}" = "0.9.15" ] || die "libvncserver 版本为 ${VERSION}，脚本固定要求 0.9.15"

BASE="$(mktemp -d /tmp/dockmoor-vnc-h3.XXXXXX)"
DAEMON_PID=""
SSHD_PID=""
VNC_PID=""

cleanup() {
    set +e
    if [ -n "${VNC_PID}" ] && kill -0 "${VNC_PID}" 2>/dev/null; then
        kill "${VNC_PID}" 2>/dev/null || true
        sleep 0.1
        if kill -0 "${VNC_PID}" 2>/dev/null; then
            kill -9 "${VNC_PID}" 2>/dev/null || true
        fi
        wait "${VNC_PID}" 2>/dev/null || true
    fi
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
    pkill -f "ssh.*-L.*127\.0\.0\.1:${VNC_PORT:-0}" 2>/dev/null
    if [ "${KEEP}" = "1" ]; then
        log "保留临时目录：${BASE}"
    else
        rm -rf "${BASE}"
    fi
}
trap cleanup EXIT INT TERM

mkdir -p "${BASE}/run" "${BASE}/ssh" "${BASE}/.ssh"
chmod 700 "${BASE}" "${BASE}/ssh" "${BASE}/.ssh"

SSH_PORT="$(python3 - <<'PY'
import socket
s = socket.socket(); s.bind(("127.0.0.1", 0)); print(s.getsockname()[1]); s.close()
PY
)"
VNC_PORT="$(python3 - <<'PY'
import socket
s = socket.socket(); s.bind(("127.0.0.1", 0)); print(s.getsockname()[1]); s.close()
PY
)"
[ "${SSH_PORT}" != "${VNC_PORT}" ] || die "端口分配冲突"

REAL_DB="${HOME}/Library/Application Support/Dockmoor/hosts.db"
REAL_KH="${HOME}/.ssh/known_hosts"
REAL_DB_BEFORE=""
REAL_KH_BEFORE=""
[ -f "${REAL_DB}" ] && REAL_DB_BEFORE="$(shasum -a 256 "${REAL_DB}" | awk '{print $1}')"
[ -f "${REAL_KH}" ] && REAL_KH_BEFORE="$(shasum -a 256 "${REAL_KH}" | awk '{print $1}')"

log "编译本机 RFB 测试服务器（LibVNCServer ${VERSION}）"
# shellcheck disable=SC2046
cc -std=c11 -Wall -Wextra -O2 $(pkg-config --cflags libvncserver) \
    "${SCRIPT_DIR}/vnc_test_server.c" -o "${BASE}/vnc_test_server" \
    $(pkg-config --libs libvncserver) || die "测试服务器编译失败"

log "启动本机 OpenSSH sshd（127.0.0.1:${SSH_PORT}）与 VNC 测试服务器（127.0.0.1:${VNC_PORT}，无认证）"
ssh-keygen -q -t ed25519 -N '' -f "${BASE}/ssh/id_ed25519" -C dockmoor-vnc-h3-client
ssh-keygen -q -t ed25519 -N '' -f "${BASE}/ssh/sshd_ed25519" -C dockmoor-vnc-h3-host
cp "${BASE}/ssh/id_ed25519.pub" "${BASE}/ssh/authorized_keys"
chmod 600 "${BASE}/ssh/authorized_keys" "${BASE}/ssh/id_ed25519" "${BASE}/ssh/sshd_ed25519"

cat > "${BASE}/sshd_config" <<SSHD
Port ${SSH_PORT}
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
AllowTcpForwarding yes
AllowUsers $(id -un)
MaxSessions 20
LogLevel ERROR
SSHD

: > "${BASE}/ssh/known_hosts"
chmod 600 "${BASE}/ssh/known_hosts"

cat > "${BASE}/.ssh/config" <<SSHCONF
Host lab
  HostName 127.0.0.1
  Port ${SSH_PORT}
  User $(id -un)
  IdentityFile ${BASE}/ssh/id_ed25519
  UserKnownHostsFile ${BASE}/ssh/known_hosts
  StrictHostKeyChecking yes
  IdentitiesOnly yes
SSHCONF
chmod 600 "${BASE}/.ssh/config"

/usr/sbin/sshd -D -f "${BASE}/sshd_config" -E "${BASE}/sshd.log" &
SSHD_PID=$!

keyscan_ok=0
for _ in $(seq 1 50); do
    if ssh-keyscan -T 3 -p "${SSH_PORT}" 127.0.0.1 > "${BASE}/ssh/known_hosts.tmp" 2>/dev/null && [ -s "${BASE}/ssh/known_hosts.tmp" ]; then
        mv "${BASE}/ssh/known_hosts.tmp" "${BASE}/ssh/known_hosts"
        keyscan_ok=1
        break
    fi
    sleep 0.1
done
[ "${keyscan_ok}" = "1" ] || die "ssh-keyscan 未获取 sshd 主机公钥"

"${BASE}/vnc_test_server" \
    --port "${VNC_PORT}" --width 320 --height 200 \
    --events-file "${BASE}/vnc_events.log" --ready-file "${BASE}/vnc_ready" \
    >"${BASE}/vnc_server.log" 2>&1 &
VNC_PID=$!

ready=0
for _ in $(seq 1 60); do
    if [ -f "${BASE}/vnc_ready" ] && python3 - "${SSH_PORT}" <<'PY'
import socket, sys
s = socket.socket(); s.settimeout(0.2)
try:
    s.connect(("127.0.0.1", int(sys.argv[1]))); sys.exit(0)
except OSError:
    sys.exit(1)
finally:
    s.close()
PY
    then ready=1; break; fi
    sleep 0.1
done
if [ "${ready}" != "1" ]; then
    cat "${BASE}/sshd.log" >&2 || true
    cat "${BASE}/vnc_server.log" >&2 || true
    die "sshd 或 VNC 测试服务器未就绪"
fi

log "启动临时 HOME 下的 dockmoord（helper=${HELPER}）"
HOME="${BASE}" "${DAEMON}" >"${BASE}/daemon.log" 2>&1 &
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
    die "dockmoord 启动失败"
fi

log "运行 Go H3 会话/RPC 集成测试（真实 helper + 测试 VNC 服务器 + fake tunnel）"
(
    cd "${ROOT_DIR}/Core"
    DOCKMOOR_VNC_HELPER="${HELPER}" \
    DOCKMOOR_VNC_TEST_SERVER="${BASE}/vnc_test_server" \
    go test -count=1 -v -race \
        -run 'TestNewVNCSessionValidatesBeforeTunnel|TestSSHTunnelOpenerRejectsInvalidInput|TestNormalizeRemoteTarget|TestVNCSessionRejectsTunnelSecretWithoutSupport|TestVNCSessionPassesTunnelSecretSeparately|TestVNCSessionFakeTunnelAuthFramesInputAndDisconnect|TestVNCSessionCloseAndTunnelFailure|TestVNCFrameBeginCodecAndValidation|TestVNCInputEncoding|TestVNCFrameSinkChunking|TestVNCSessionCreateValidationNoHelper|TestVNCSessionRPCLocalServer' \
        ./internal/vnc ./internal/rpc
)

log "运行真实 dockmoord + sshd + VNC 测试服务器端到端验证"
python3 "${SCRIPT_DIR}/vnc_validation.py" "${BASE}" "${VNC_PORT}" "${DAEMON_PID}"

# shutdown RPC 应让 dockmoord 正常退出。
for _ in $(seq 1 60); do
    if ! kill -0 "${DAEMON_PID}" 2>/dev/null; then break; fi
    sleep 0.1
done
wait "${DAEMON_PID}"
DAEMON_EXIT=$?
DAEMON_PID=""
[ "${DAEMON_EXIT}" = "0" ] || { cat "${BASE}/daemon.log" >&2; die "dockmoord 退出码 ${DAEMON_EXIT}"; }

if [ -n "${VNC_PID}" ] && kill -0 "${VNC_PID}" 2>/dev/null; then
    kill "${VNC_PID}" 2>/dev/null || true
    sleep 0.1
    if kill -0 "${VNC_PID}" 2>/dev/null; then
        kill -9 "${VNC_PID}" 2>/dev/null || true
    fi
    wait "${VNC_PID}" 2>/dev/null || true
fi
VNC_PID=""

if pgrep -f "${HELPER} --ring-dir" >/dev/null 2>&1; then
    die "验证结束后仍有残留 DockmoorVNCHelper 进程"
fi
if compgen -G "${TMPDIR:-/tmp}/dockmoor-vnc-ring-*" >/dev/null 2>&1; then
    die "验证结束后仍有残留 dockmoor-vnc-ring 临时目录"
fi

if [ -n "${REAL_DB_BEFORE}" ]; then
    REAL_DB_AFTER="$(shasum -a 256 "${REAL_DB}" 2>/dev/null | awk '{print $1}')"
    [ "${REAL_DB_AFTER}" = "${REAL_DB_BEFORE}" ] || die "真实 hosts.db 被修改"
fi
if [ -n "${REAL_KH_BEFORE}" ]; then
    REAL_KH_AFTER="$(shasum -a 256 "${REAL_KH}" 2>/dev/null | awk '{print $1}')"
    [ "${REAL_KH_AFTER}" = "${REAL_KH_BEFORE}" ] || die "真实 ~/.ssh/known_hosts 被修改"
fi

log "通过：VNC 强制 SSH 隧道（127.0.0.1）、会话/RPC/二进制帧流、键鼠输入、关闭清理全部正常"
