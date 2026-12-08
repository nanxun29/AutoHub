#!/usr/bin/env bash
# 在 debian:12 里跑一遍 payload：initdb → 起库 → 建库 → 起服务 → 请求 /healthz。
# fnOS 是 Debian 系，这个环境能复现绝大多数依赖与权限问题；缺这一步就等于把包直接丢给用户试。
set -euo pipefail

PAYLOAD="${1:-dist/payload}"
HERE="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"

[ -f "$PAYLOAD/autohub" ] || { echo "payload 缺少 autohub: $PAYLOAD" >&2; exit 1; }
[ -d "$PAYLOAD/pg/usr/lib/postgresql/17/bin" ] || { echo "payload 缺少内置 PostgreSQL" >&2; exit 1; }
[ -d "$PAYLOAD/web" ] || { echo "payload 缺少 web/" >&2; exit 1; }
command -v docker >/dev/null 2>&1 || { echo "需要 docker 运行冒烟测试" >&2; exit 1; }

PAYLOAD_ABS="$(cd "$PAYLOAD" && pwd)"

docker run --rm \
    -v "$PAYLOAD_ABS:/payload:ro" \
    -v "$HERE/fnos-smoke-inner.sh:/smoke.sh:ro" \
    debian:12 \
    bash /smoke.sh
