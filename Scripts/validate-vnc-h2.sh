#!/bin/bash
#
# validate-vnc-h2.sh — H2 VNC 真实连接/认证/帧环/输入/断线验证（仅 127.0.0.1）
#
# 依赖：Homebrew libvncserver 0.9.15（pkg-config libvncserver / libvncclient）
# 验证内容：
#   1. 本机真实 RFB 3.8 测试服务器（LibVNCServer，仅绑定 127.0.0.1，可选 VNCAuth）
#   2. VNCAuth 连接、首帧 BGRA 像素、后续脏矩形更新、键鼠事件转发
#   3. 错误密码、缺少密码、分辨率不匹配、无认证、不可达端口的结构化错误
#   4. helper 拒绝非 127.0.0.1 目标且不破坏后续 ping
#   5. 服务器停止后 helper 运行期断线检测（WaitFrame 返回 disconnected）
#   6. 结束后无残留 helper 与测试服务器进程
#
# 用法：
#   ./Scripts/build-mac.sh              # 先生成 build/Dockmoor.app
#   ./Scripts/validate-vnc-h2.sh
#
set -euo pipefail

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
ROOT_DIR="$(cd "${SCRIPT_DIR}/.." && pwd)"
HELPER="${1:-${ROOT_DIR}/build/Dockmoor.app/Contents/Helpers/DockmoorVNCHelper}"
if [[ "${HELPER}" != /* ]]; then
    HELPER="$(cd "$(dirname "${HELPER}")" && pwd)/$(basename "${HELPER}")"
fi

log() { printf '[validate-vnc-h2] %s\n' "$*"; }
die() { printf '[validate-vnc-h2] 错误：%s\n' "$*" >&2; exit 1; }

[ -x "${HELPER}" ] || die "未找到可执行 helper：${HELPER}（请先运行 ./Scripts/build-mac.sh）"
command -v pkg-config >/dev/null 2>&1 || die "未找到 pkg-config"
pkg-config --exists libvncserver || die "未找到 libvncserver 开发库（brew install libvncserver）"
VERSION="$(pkg-config --modversion libvncserver)"
[ "${VERSION}" = "0.9.15" ] || die "libvncserver 版本为 ${VERSION}，脚本固定要求 0.9.15"

TMP_DIR="$(mktemp -d "${TMPDIR:-/tmp}/dockmoor-vnc-h2.XXXXXX")"
TEST_SERVER="${TMP_DIR}/vnc_test_server"
cleanup() { rm -rf "${TMP_DIR}"; }
trap cleanup EXIT

log "编译本机 RFB 测试服务器（LibVNCServer ${VERSION}）"
# shellcheck disable=SC2046
cc -std=c11 -Wall -Wextra -O2 $(pkg-config --cflags libvncserver) \
    "${SCRIPT_DIR}/vnc_test_server.c" -o "${TEST_SERVER}" \
    $(pkg-config --libs libvncserver) || die "测试服务器编译失败"
[ -x "${TEST_SERVER}" ] || die "未生成测试服务器：${TEST_SERVER}"

log "helper 版本：$("${HELPER}" --version)"
log "运行 Go 侧 VNC H2 集成/单元测试"
(
    cd "${ROOT_DIR}/Core"
    DOCKMOOR_VNC_HELPER="${HELPER}" \
    DOCKMOOR_VNC_TEST_SERVER="${TEST_SERVER}" \
    go test -count=1 -v -race \
        -run 'TestVNCConnectAuthFramesAndInput|TestVNCConnectFailures|TestHelperRejectsNonLoopbackTarget|TestConnectConfigValidate|TestKeyAndPointerValidation' \
        ./internal/vnc
)

if pgrep -f "${HELPER} --ring-dir" >/dev/null 2>&1; then
    die "验证结束后仍有残留 DockmoorVNCHelper 进程"
fi
if pgrep -f "${TEST_SERVER}" >/dev/null 2>&1; then
    die "验证结束后仍有残留 VNC 测试服务器进程"
fi

log "通过：VNC 认证/连接、首帧与脏矩形更新、键鼠输入、失败分类、运行期断线与清理均正常"
