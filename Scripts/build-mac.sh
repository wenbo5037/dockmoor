#!/bin/bash
#
# build-mac.sh — 一次完成 Dockmoor macOS 应用构建
#
# 步骤：
#   1. 编译 Go 内核 dockmoord 与 askpass 辅助程序 dockmoor-askpass（darwin/arm64，纯 Go，CGO 关闭）
#   1b. 编译 RDP helper DockmoorRDPHelper（C + 固定版本 FreeRDP 3，独立进程）
#   1c. 编译 VNC helper DockmoorVNCHelper（C + 固定版本 LibVNCServer/LibVNCClient，独立进程）
#   2. 编译 Swift App（release）
#   3. 组装 Dockmoor.app（Info.plist / Contents/MacOS / Contents/Helpers / Contents/Resources）
#   4. ad-hoc codesign（启用 Hardened Runtime）
#   5. 校验签名与产物（含 RDP / VNC helper 版本与自检）
#
# 用法：
#   Scripts/build-mac.sh
#
# 环境变量（可选）：
#   VERSION=0.1.0      写入 Info.plist 与 dockmoord 的版本号
#   BUILD_NUMBER=1     写入 Info.plist 的 CFBundleVersion
#
set -euo pipefail

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
ROOT_DIR="$(cd "${SCRIPT_DIR}/.." && pwd)"

APP_NAME="Dockmoor"
BUNDLE_ID="com.wenbo.dockmoor"
EXECUTABLE_NAME="Dockmoor"
DAEMON_NAME="dockmoord"
ASKPASS_NAME="dockmoor-askpass"
RDP_HELPER_NAME="DockmoorRDPHelper"
FREERDP_REQUIRED_VERSION="3.35.0"
VNC_HELPER_NAME="DockmoorVNCHelper"
LIBVNCCLIENT_REQUIRED_VERSION="0.9.15"
VERSION="${VERSION:-0.1.0}"
BUILD_NUMBER="${BUILD_NUMBER:-1}"
MIN_MACOS="14.0"

BUILD_DIR="${ROOT_DIR}/build"
APP_BUNDLE="${BUILD_DIR}/${APP_NAME}.app"
CONTENTS_DIR="${APP_BUNDLE}/Contents"
MACOS_DIR="${CONTENTS_DIR}/MacOS"
HELPERS_DIR="${CONTENTS_DIR}/Helpers"
RESOURCES_DIR="${CONTENTS_DIR}/Resources"
PLIST_PATH="${CONTENTS_DIR}/Info.plist"

log() {
    printf '[build-mac] %s\n' "$*"
}

die() {
    printf '[build-mac] 错误：%s\n' "$*" >&2
    exit 1
}

require_cmd() {
    command -v "$1" >/dev/null 2>&1 || die "缺少命令：$1"
}

require_cmd go
require_cmd swift
require_cmd codesign
require_cmd plutil
require_cmd lipo
require_cmd cmake
require_cmd pkg-config

[ "$(uname -s)" = "Darwin" ] || die "本脚本仅在 macOS 上运行"
[ "$(uname -m)" = "arm64" ] || log "提示：当前机器架构为 $(uname -m)，Go 内核仍按 darwin/arm64 编译"

# ---------------------------------------------------------------------------
# 0. 清理旧产物
# ---------------------------------------------------------------------------
log "清理旧产物：${APP_BUNDLE}"
rm -rf "${APP_BUNDLE}"
mkdir -p "${MACOS_DIR}" "${HELPERS_DIR}" "${RESOURCES_DIR}"

# ---------------------------------------------------------------------------
# 1. 编译 Go 内核（darwin/arm64）
# ---------------------------------------------------------------------------
log "编译 Go 内核 ${DAEMON_NAME}（darwin/arm64，version=${VERSION}）"
(
    cd "${ROOT_DIR}/Core"
    CGO_ENABLED=0 GOOS=darwin GOARCH=arm64 \
        go build -trimpath \
        -ldflags "-s -w -X main.version=${VERSION}" \
        -o "${MACOS_DIR}/${DAEMON_NAME}" \
        ./cmd/dockmoord
)

log "编译 askpass 辅助程序 ${ASKPASS_NAME}（darwin/arm64）"
(
    cd "${ROOT_DIR}/Core"
    CGO_ENABLED=0 GOOS=darwin GOARCH=arm64 \
        go build -trimpath \
        -ldflags "-s -w" \
        -o "${HELPERS_DIR}/${ASKPASS_NAME}" \
        ./cmd/dockmoor-askpass
)

log "编译 RDP helper ${RDP_HELPER_NAME}（C/FreeRDP ${FREERDP_REQUIRED_VERSION}）"
FREERDP_PC_VERSION="$(pkg-config --modversion freerdp3 2>/dev/null || true)"
if [ -z "${FREERDP_PC_VERSION}" ]; then
    die "未找到 FreeRDP 3 开发库（pkg-config freerdp3）；请先安装固定版本 freerdp ${FREERDP_REQUIRED_VERSION}"
fi
if [ "${FREERDP_PC_VERSION}" != "${FREERDP_REQUIRED_VERSION}" ]; then
    die "FreeRDP 版本为 ${FREERDP_PC_VERSION}，脚本固定要求 ${FREERDP_REQUIRED_VERSION}；请安装匹配版本"
fi
RDP_HELPER_BUILD_DIR="${BUILD_DIR}/rdphelper"
rm -rf "${RDP_HELPER_BUILD_DIR}"
cmake -S "${ROOT_DIR}/Helpers/RDPHelper" -B "${RDP_HELPER_BUILD_DIR}" \
    -DCMAKE_BUILD_TYPE=Release >/dev/null
cmake --build "${RDP_HELPER_BUILD_DIR}" --config Release --parallel
[ -x "${RDP_HELPER_BUILD_DIR}/${RDP_HELPER_NAME}" ] || die "未找到 RDP helper 构建产物"
cp "${RDP_HELPER_BUILD_DIR}/${RDP_HELPER_NAME}" "${HELPERS_DIR}/${RDP_HELPER_NAME}"

log "编译 VNC helper ${VNC_HELPER_NAME}（C/LibVNCServer ${LIBVNCCLIENT_REQUIRED_VERSION}）"
LIBVNCCLIENT_PC_VERSION="$(pkg-config --modversion libvncclient 2>/dev/null || true)"
if [ -z "${LIBVNCCLIENT_PC_VERSION}" ]; then
    die "未找到 LibVNCServer/LibVNCClient 开发库（pkg-config libvncclient）；请先安装固定版本 libvncserver ${LIBVNCCLIENT_REQUIRED_VERSION}"
fi
if [ "${LIBVNCCLIENT_PC_VERSION}" != "${LIBVNCCLIENT_REQUIRED_VERSION}" ]; then
    die "LibVNCServer 版本为 ${LIBVNCCLIENT_PC_VERSION}，脚本固定要求 ${LIBVNCCLIENT_REQUIRED_VERSION}；请安装匹配版本"
fi
VNC_HELPER_BUILD_DIR="${BUILD_DIR}/vnchelper"
rm -rf "${VNC_HELPER_BUILD_DIR}"
cmake -S "${ROOT_DIR}/Helpers/VNCHelper" -B "${VNC_HELPER_BUILD_DIR}" \
    -DCMAKE_BUILD_TYPE=Release >/dev/null
cmake --build "${VNC_HELPER_BUILD_DIR}" --config Release --parallel
[ -x "${VNC_HELPER_BUILD_DIR}/${VNC_HELPER_NAME}" ] || die "未找到 VNC helper 构建产物"
cp "${VNC_HELPER_BUILD_DIR}/${VNC_HELPER_NAME}" "${HELPERS_DIR}/${VNC_HELPER_NAME}"

# ---------------------------------------------------------------------------
# 2. 编译 Swift App（release）
# ---------------------------------------------------------------------------
log "编译 Swift App（release）"
swift build -c release --package-path "${ROOT_DIR}/App" --product "${EXECUTABLE_NAME}"
SWIFT_BIN_DIR="$(swift build -c release --package-path "${ROOT_DIR}/App" --show-bin-path)"
SWIFT_BINARY="${SWIFT_BIN_DIR}/${EXECUTABLE_NAME}"
[ -x "${SWIFT_BINARY}" ] || die "未找到 Swift 构建产物：${SWIFT_BINARY}"
cp "${SWIFT_BINARY}" "${MACOS_DIR}/${EXECUTABLE_NAME}"

# ---------------------------------------------------------------------------
# 3. 生成 Info.plist 与 PkgInfo
# ---------------------------------------------------------------------------
log "生成 Info.plist"
cat > "${PLIST_PATH}" <<EOF
<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
    <key>CFBundleDevelopmentRegion</key>
    <string>zh_CN</string>
    <key>CFBundleDisplayName</key>
    <string>${APP_NAME}</string>
    <key>CFBundleExecutable</key>
    <string>${EXECUTABLE_NAME}</string>
    <key>CFBundleIdentifier</key>
    <string>${BUNDLE_ID}</string>
    <key>CFBundleInfoDictionaryVersion</key>
    <string>6.0</string>
    <key>CFBundleName</key>
    <string>${APP_NAME}</string>
    <key>CFBundlePackageType</key>
    <string>APPL</string>
    <key>CFBundleShortVersionString</key>
    <string>${VERSION}</string>
    <key>CFBundleVersion</key>
    <string>${BUILD_NUMBER}</string>
    <key>LSApplicationCategoryType</key>
    <string>public.app-category.utilities</string>
    <key>LSMinimumSystemVersion</key>
    <string>${MIN_MACOS}</string>
    <key>NSHighResolutionCapable</key>
    <true/>
    <key>NSPrincipalClass</key>
    <string>NSApplication</string>
    <key>NSSupportsAutomaticGraphicsSwitching</key>
    <true/>
</dict>
</plist>
EOF
plutil -lint "${PLIST_PATH}" >/dev/null || die "Info.plist 校验失败"
printf 'APPL????' > "${CONTENTS_DIR}/PkgInfo"

# ---------------------------------------------------------------------------
# 4. ad-hoc codesign（Hardened Runtime）
# ---------------------------------------------------------------------------
log "ad-hoc 签名（启用 Hardened Runtime）"

# 先签 Helper 目录内的可执行文件（dockmoor-askpass、DockmoorRDPHelper、DockmoorVNCHelper）。
# RDP helper 链接 Homebrew FreeRDP、VNC helper 链接 Homebrew LibVNCServer 动态库，各自需要
# 独立的 disable-library-validation entitlement；主 App 与 dockmoord 不包含该 entitlement，也不链接两者。
RDP_HELPER_ENTITLEMENTS="${ROOT_DIR}/Helpers/RDPHelper/DockmoorRDPHelper.entitlements"
VNC_HELPER_ENTITLEMENTS="${ROOT_DIR}/Helpers/VNCHelper/DockmoorVNCHelper.entitlements"
[ -f "${RDP_HELPER_ENTITLEMENTS}" ] || die "缺少 RDP helper entitlements：${RDP_HELPER_ENTITLEMENTS}"
[ -f "${VNC_HELPER_ENTITLEMENTS}" ] || die "缺少 VNC helper entitlements：${VNC_HELPER_ENTITLEMENTS}"
shopt -s nullglob
for helper in "${HELPERS_DIR}"/*; do
    if [ -f "${helper}" ] && [ -x "${helper}" ]; then
        case "$(basename "${helper}")" in
            "${RDP_HELPER_NAME}")
                codesign --force --sign - --options runtime --timestamp=none \
                    --entitlements "${RDP_HELPER_ENTITLEMENTS}" "${helper}"
                ;;
            "${VNC_HELPER_NAME}")
                codesign --force --sign - --options runtime --timestamp=none \
                    --entitlements "${VNC_HELPER_ENTITLEMENTS}" "${helper}"
                ;;
            *)
                codesign --force --sign - --options runtime --timestamp=none "${helper}"
                ;;
        esac
    fi
done
shopt -u nullglob

# 再签主可执行文件与内核
codesign --force --sign - --options runtime --timestamp=none "${MACOS_DIR}/${EXECUTABLE_NAME}"
codesign --force --sign - --options runtime --timestamp=none "${MACOS_DIR}/${DAEMON_NAME}"

# 最后签整个 App bundle
codesign --force --sign - --options runtime --timestamp=none "${APP_BUNDLE}"

# ---------------------------------------------------------------------------
# 5. 校验
# ---------------------------------------------------------------------------
log "校验签名"
codesign --verify --deep --strict --verbose=2 "${APP_BUNDLE}"

log "校验可执行文件架构"
lipo -archs "${MACOS_DIR}/${EXECUTABLE_NAME}" | grep -q "arm64" || die "主程序不是 arm64"
lipo -archs "${MACOS_DIR}/${DAEMON_NAME}" | grep -q "arm64" || die "${DAEMON_NAME} 不是 arm64"
lipo -archs "${HELPERS_DIR}/${ASKPASS_NAME}" | grep -q "arm64" || die "${ASKPASS_NAME} 不是 arm64"
lipo -archs "${HELPERS_DIR}/${RDP_HELPER_NAME}" | grep -q "arm64" || die "${RDP_HELPER_NAME} 不是 arm64"
lipo -archs "${HELPERS_DIR}/${VNC_HELPER_NAME}" | grep -q "arm64" || die "${VNC_HELPER_NAME} 不是 arm64"

log "内核版本自检"
DAEMON_OUTPUT="$("${MACOS_DIR}/${DAEMON_NAME}" -version)"
log "  ${DAEMON_OUTPUT}"

log "RDP helper 版本与骨架自检"
RDP_HELPER_VERSION_OUTPUT="$("${HELPERS_DIR}/${RDP_HELPER_NAME}" --version)" || die "${RDP_HELPER_NAME} 无法运行"
log "  ${RDP_HELPER_VERSION_OUTPUT}"
RDP_HELPER_SELFTEST_OUTPUT="$("${HELPERS_DIR}/${RDP_HELPER_NAME}" --self-test)" || die "${RDP_HELPER_NAME} --self-test 失败"
log "  ${RDP_HELPER_SELFTEST_OUTPUT}"

log "VNC helper 版本与骨架自检"
VNC_HELPER_VERSION_OUTPUT="$("${HELPERS_DIR}/${VNC_HELPER_NAME}" --version)" || die "${VNC_HELPER_NAME} 无法运行"
log "  ${VNC_HELPER_VERSION_OUTPUT}"
VNC_HELPER_SELFTEST_OUTPUT="$("${HELPERS_DIR}/${VNC_HELPER_NAME}" --self-test)" || die "${VNC_HELPER_NAME} --self-test 失败"
log "  ${VNC_HELPER_SELFTEST_OUTPUT}"

# ---------------------------------------------------------------------------
# 完成
# ---------------------------------------------------------------------------
log "构建完成：${APP_BUNDLE}"
log "版本：${VERSION}（${BUILD_NUMBER}）  架构：arm64  Bundle ID：${BUNDLE_ID}"
log "运行：open \"${APP_BUNDLE}\""