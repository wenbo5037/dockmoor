#!/bin/bash
#
# measure-memory.sh — 统计 Dockmoor 相关进程的内存基线（RSS，可选 footprint）
#
# 统计对象（按可执行文件完整路径精确匹配，不依赖模糊 pgrep）：
#   - Dockmoor.app/Contents/MacOS/Dockmoor         UI 主进程
#   - Dockmoor.app/Contents/MacOS/dockmoord        Go 内核
#   - Dockmoor.app/Contents/Helpers/DockmoorRDPHelper  （后续阶段启用）
#   - Dockmoor.app/Contents/Helpers/DockmoorVNCHelper  （后续阶段启用）
#
# 用法：
#   Scripts/measure-memory.sh                     # 采样一次
#   Scripts/measure-memory.sh --samples 3 --interval 1
#   Scripts/measure-memory.sh --footprint         # 额外调用 footprint（需要 Xcode 工具）
#
# 说明：
#   - RSS 取自 `ps -axo pid=,rss=,comm=`，单位 KB（macOS ps 的 RSS 以 KB 计）；
#   - footprint 为 phys_footprint（macOS 推荐的物理内存口径），不可用时自动跳过。
#
set -euo pipefail

SAMPLES=1
INTERVAL=1
WITH_FOOTPRINT=0

usage() {
    cat <<'EOF'
用法：Scripts/measure-memory.sh [--samples N] [--interval 秒] [--footprint]
  --samples N     采样次数（默认 1）
  --interval 秒   采样间隔（默认 1）
  --footprint     额外显示 footprint 物理内存（若系统提供 footprint 命令）
EOF
}

while [ $# -gt 0 ]; do
    case "$1" in
        --samples)
            SAMPLES="${2:-1}"
            shift 2
            ;;
        --interval)
            INTERVAL="${2:-1}"
            shift 2
            ;;
        --footprint)
            WITH_FOOTPRINT=1
            shift
            ;;
        -h|--help)
            usage
            exit 0
            ;;
        *)
            printf '未知参数：%s\n' "$1" >&2
            usage >&2
            exit 2
            ;;
    esac
done

case "${SAMPLES}" in
    ''|*[!0-9]*|0)
        printf -- '--samples 需要正整数\n' >&2
        exit 2
        ;;
esac

ROLES=(
    "Dockmoor|/Contents/MacOS/Dockmoor$"
    "dockmoord|/Contents/MacOS/dockmoord$"
    "DockmoorRDPHelper|/Contents/Helpers/DockmoorRDPHelper$"
    "DockmoorVNCHelper|/Contents/Helpers/DockmoorVNCHelper$"
)

HAVE_FOOTPRINT=0
if [ "${WITH_FOOTPRINT}" = "1" ] && command -v footprint >/dev/null 2>&1; then
    HAVE_FOOTPRINT=1
fi

# 打印一次采样；结果通过全局数组 LAST_RSS / LAST_PIDS 回传。
LAST_PIDS=()
LAST_RSS=()
LAST_FOOTPRINT=()

sample_once() {
    local ps_out
    ps_out="$(ps -axo pid=,rss=,comm=)"

    LAST_PIDS=()
    LAST_RSS=()
    LAST_FOOTPRINT=()

    local role name pattern pid rss comm found
    for role in "${ROLES[@]}"; do
        name="${role%%|*}"
        pattern="${role#*|}"
        pid=""
        rss=""
        found=0
        while read -r p r rest; do
            [ -z "${p:-}" ] && continue
            if [[ "${rest}" =~ ${pattern} ]]; then
                # 正常只有一个实例；若多开只取 RSS 最大的一个。
                if [ -z "${rss}" ] || [ "${r}" -gt "${rss}" ]; then
                    pid="${p}"
                    rss="${r}"
                    found=1
                fi
            fi
        done <<< "${ps_out}"
        LAST_PIDS+=("${pid}")
        LAST_RSS+=("${rss}")
        if [ "${found}" = "0" ]; then
            LAST_FOOTPRINT+=("")
        elif [ "${HAVE_FOOTPRINT}" = "1" ]; then
            # footprint 末尾的 "phys_footprint: 73 MB" 是 macOS 推荐的物理内存口径。
            local fp
            fp="$(footprint -p "${pid}" 2>/dev/null | awk '/^[[:space:]]*phys_footprint:/ { sub(/^[[:space:]]+/, ""); sub(/^phys_footprint:[[:space:]]+/, ""); print; exit }' || true)"
            LAST_FOOTPRINT+=("${fp}")
        else
            LAST_FOOTPRINT+=("")
        fi
    done
}

print_sample() {
    local index="$1"
    printf '\n采样 %d / %d   %s\n' "${index}" "${SAMPLES}" "$(date '+%Y-%m-%d %H:%M:%S')"
    if [ "${HAVE_FOOTPRINT}" = "1" ]; then
        printf '%-18s %8s %12s %10s  %s\n' "进程" "PID" "RSS(KB)" "RSS(MiB)" "Footprint"
    else
        printf '%-18s %8s %12s %10s\n' "进程" "PID" "RSS(KB)" "RSS(MiB)"
    fi

    local i role name pid rss fp mib
    local total_kb=0
    local any=0
    for i in "${!ROLES[@]}"; do
        name="${ROLES[$i]%%|*}"
        pid="${LAST_PIDS[$i]}"
        rss="${LAST_RSS[$i]}"
        if [ -z "${pid}" ]; then
            if [ "${HAVE_FOOTPRINT}" = "1" ]; then
                printf '%-18s %8s %12s %10s  %s\n' "${name}" "-" "-" "-" "未运行"
            else
                printf '%-18s %8s %12s %10s\n' "${name}" "-" "-" "-"
            fi
            continue
        fi
        any=1
        mib="$(awk -v kb="${rss}" 'BEGIN { printf "%.1f", kb / 1024 }')"
        total_kb=$((total_kb + rss))
        if [ "${HAVE_FOOTPRINT}" = "1" ]; then
            fp="${LAST_FOOTPRINT[$i]}"
            [ -z "${fp}" ] && fp="n/a"
            printf '%-18s %8s %12s %10s  %s\n' "${name}" "${pid}" "${rss}" "${mib}" "${fp}"
        else
            printf '%-18s %8s %12s %10s\n' "${name}" "${pid}" "${rss}" "${mib}"
        fi
    done

    if [ "${any}" = "0" ]; then
        printf '未发现运行中的 Dockmoor 进程（请先 open build/Dockmoor.app）。\n'
    else
        printf '%-18s %8s %12s %10s\n' "合计（RSS）" "" "${total_kb}" "$(awk -v kb="${total_kb}" 'BEGIN { printf "%.1f", kb / 1024 }')"
    fi
}

printf 'Dockmoor 内存基线（采样 %d 次，间隔 %s 秒）\n' "${SAMPLES}" "${INTERVAL}"
if [ "${WITH_FOOTPRINT}" = "1" ] && [ "${HAVE_FOOTPRINT}" = "0" ]; then
    printf '提示：未找到 footprint 命令，已跳过物理内存列。\n'
fi

for ((s = 1; s <= SAMPLES; s++)); do
    sample_once
    print_sample "${s}"
    if [ "${s}" -lt "${SAMPLES}" ]; then
        sleep "${INTERVAL}"
    fi
done