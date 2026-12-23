#!/bin/bash
#
# validate-vnc.sh — 阶段 H（VNC）一键回归与验收脚本
#
# 验证内容：
#   1. VNC helper 自检/握手/共享内存帧环/secret 通道（H1）
#   2. 真实 LibVNCServer 测试服务器上的认证/首帧/脏矩形/键鼠/断线（H2）
#   3. 真实 sshd + 强制 SSH 隧道 + daemon RPC/二进制帧流端到端（H3，含可选 RSS 采样）
#   4. Go VNC/RPC 并发竞态测试
#   5. Swift App 全量测试（含 H4 VNC 连接模型/帧编解码/VNCStream/keysym）
#   6. 打包产物签名与残留进程/帧环目录检查；不修改真实 hosts.db / known_hosts
#
# 用法：
#   ./Scripts/build-mac.sh
#   DOCKMOOR_VNC_MEMORY_REPORT=1 ./Scripts/validate-vnc.sh
#
set -euo pipefail

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
ROOT_DIR="$(cd "${SCRIPT_DIR}/.." && pwd)"
APP_DIR="${ROOT_DIR}/build/Dockmoor.app"
DAEMON="${APP_DIR}/Contents/MacOS/dockmoord"
HELPER="${APP_DIR}/Contents/Helpers/DockmoorVNCHelper"

log() { printf '[validate-vnc] %s\n' "$*"; }
die() { printf '[validate-vnc] 错误：%s\n' "$*" >&2; exit 1; }

[ "$(uname -s)" = "Darwin" ] || die "仅支持在 macOS 上运行"
for cmd in cc pkg-config python3 go swift ssh-keygen ssh-keyscan /usr/sbin/sshd ps pgrep lsof codesign; do
    command -v "$cmd" >/dev/null 2>&1 || die "缺少命令：$cmd"
done
[ -x "${DAEMON}" ] || die "未找到 dockmoord：${DAEMON}（请先运行 ./Scripts/build-mac.sh）"
[ -x "${HELPER}" ] || die "未找到 VNCHelper：${HELPER}（请先运行 ./Scripts/build-mac.sh）"
pkg-config --exists libvncserver || die "未找到 libvncserver 开发库（brew install libvncserver）"
VERSION="$(pkg-config --modversion libvncserver)"
[ "${VERSION}" = "0.9.15" ] || die "libvncserver 版本为 ${VERSION}，脚本固定要求 0.9.15"

REAL_DB="${HOME}/Library/Application Support/Dockmoor/hosts.db"
REAL_KH="${HOME}/.ssh/known_hosts"
REAL_DB_BEFORE=""
REAL_KH_BEFORE=""
[ -f "${REAL_DB}" ] && REAL_DB_BEFORE="$(shasum -a 256 "${REAL_DB}" | awk '{print $1}')"
[ -f "${REAL_KH}" ] && REAL_KH_BEFORE="$(shasum -a 256 "${REAL_KH}" | awk '{print $1}')"

log "步骤 1/6：H1 helper 版本/自检/握手/帧环/secret 通道"
"${SCRIPT_DIR}/validate-vnc-helper.sh"

log "步骤 2/6：H2 真实 LibVNCServer 连接/认证/首帧/脏矩形/键鼠/断线"
"${SCRIPT_DIR}/validate-vnc-h2.sh"

log "步骤 3/6：H3 真实 sshd + 强制 SSH 隧道 + daemon RPC/二进制帧流端到端"
if [ "${DOCKMOOR_VNC_MEMORY_REPORT:-0}" = "1" ]; then
    DOCKMOOR_VNC_MEMORY_REPORT=1 "${SCRIPT_DIR}/validate-vnc-h3.sh"
else
    "${SCRIPT_DIR}/validate-vnc-h3.sh"
fi

log "步骤 4/6：Go VNC/RPC 并发竞态测试"
(
    cd "${ROOT_DIR}/Core"
    go test -race -count=1 ./internal/vnc ./internal/rpc
)

log "步骤 5/6：Swift App 全量测试（H4 VNC 画面流/键鼠/连接模型）"
(
    cd "${ROOT_DIR}/App"
    swift test
)

log "步骤 6/6：签名与残留检查"
codesign --verify --deep --strict "${APP_DIR}"
if pgrep -f "${HELPER} --ring-dir" >/dev/null 2>&1; then
    die "验证结束后仍有残留 DockmoorVNCHelper 进程"
fi
if pgrep -f "vnc_test_server" >/dev/null 2>&1; then
    die "验证结束后仍有残留 VNC 测试服务器进程"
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

log "通过：VNC H1–H4 一键回归、Go 竞态、Swift 全量测试与清理检查全部完成"
log "完成时间：$(date '+%Y-%m-%d %H:%M:%S %Z')"
