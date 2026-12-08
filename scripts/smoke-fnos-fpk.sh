#!/usr/bin/env bash
# 冒烟测试：把打好的 .fpk 在 debian:12 里按真实安装布局展开，
# 依次执行 install_callback → main start → /healthz → 改端口 → 重启。
# 这是唯一能在非 fnOS 环境里验证 cmd/* 生命周期脚本的办法。
set -euo pipefail

FPK="${1:-}"
HERE="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"

if [ -z "$FPK" ] || [ ! -f "$FPK" ]; then
    echo "用法: scripts/smoke-fnos-fpk.sh <x.fpk>" >&2
    exit 2
fi

command -v docker >/dev/null 2>&1 || { echo "需要 docker 运行冒烟测试" >&2; exit 1; }

FPK_ABS="$(cd "$(dirname "$FPK")" && pwd)/$(basename "$FPK")"

docker run --rm --init \
    -v "$FPK_ABS:/artifact/autohub.fpk:ro" \
    -v "$HERE/fnos-smoke-inner.sh:/smoke.sh:ro" \
    debian:12 \
    bash /smoke.sh
