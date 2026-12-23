#!/bin/bash
#
# validate-rdp-helper.sh — F1 RDP helper 骨架验证（不连接任何 RDP 服务器）
#
# 验证内容：
#   1. 打包进 Dockmoor.app 的 DockmoorRDPHelper 可执行，版本/自检通过
#   2. Go 内核通过真实 pipe 启动 helper，完成 hello → init → ready 握手
#   3. 共享内存帧环映射、槽位元数据与像素区读写、ping、shutdown 清理
#   4. 失败退出后不遗留 helper 进程与帧环文件
#
# 用法：
#   ./Scripts/build-mac.sh              # 先生成 build/Dockmoor.app
#   ./Scripts/validate-rdp-helper.sh
#
set -euo pipefail

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
ROOT_DIR="$(cd "${SCRIPT_DIR}/.." && pwd)"
HELPER="${1:-${ROOT_DIR}/build/Dockmoor.app/Contents/Helpers/DockmoorRDPHelper}"

log() {
    printf '[validate-rdp-helper] %s\n' "$*"
}

die() {
    printf '[validate-rdp-helper] 错误：%s\n' "$*" >&2
    exit 1
}

[ -x "${HELPER}" ] || die "未找到可执行 helper：${HELPER}（请先运行 ./Scripts/build-mac.sh）"

log "helper 版本：$("${HELPER}" --version)"
log "helper 自检：$("${HELPER}" --self-test)"

log "运行 Go 侧真实握手/帧环测试"
(
    cd "${ROOT_DIR}/Core"
    DOCKMOOR_RDP_HELPER="${HELPER}" go test -count=1 -v \
        -run 'TestHelperHandshakeWithBuiltHelper|TestHelperStartupErrorIsReported|TestStartHelperRejectsBadInputs' \
        ./internal/rdp
)

if pgrep -f "${HELPER} --ring-dir" >/dev/null 2>&1; then
    die "验证结束后仍有残留 DockmoorRDPHelper 进程"
fi

log "通过：helper 握手、共享内存帧环与清理均正常"