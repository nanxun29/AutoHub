#!/usr/bin/env bash
# 从官方 postgres 镜像里取出可重定位的 PostgreSQL 运行时，供 fnOS 应用包内置使用。
#
# 关键点：PostgreSQL 用「可执行文件相对路径」解析 share 目录
# （src/port/path.c 的 get_share_path → make_relative_path），
# 因此只要保持 usr/lib/postgresql/<ver>/bin 与 usr/share/postgresql/<ver> 的
# 相对结构不变，整套二进制可以放到任意目录，不需要打补丁或建系统软链。
#
# 用法: scripts/fetch-fnos-pg.sh --output payload/pg [--image postgres:17-bookworm]
set -euo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
OUTPUT=""
IMAGE="${PG_IMAGE:-postgres:17-bookworm}"
PG_MAJOR="${PG_MAJOR:-17}"
KEEP_BINS="postgres initdb pg_ctl pg_isready createdb psql pg_dump pg_restore"

while [ $# -gt 0 ]; do
    case "$1" in
        --output) OUTPUT="${2:-}"; shift 2 ;;
        --image) IMAGE="${2:-}"; shift 2 ;;
        -h|--help) sed -n '2,14p' "$0"; exit 0 ;;
        *) echo "未知参数: $1" >&2; exit 2 ;;
    esac
done

[ -n "$OUTPUT" ] || { echo "缺少 --output" >&2; exit 2; }
command -v docker >/dev/null 2>&1 || { echo "需要 docker 才能从镜像提取 PostgreSQL" >&2; exit 1; }

mkdir -p "$OUTPUT/usr/lib/postgresql" "$OUTPUT/usr/share/postgresql"
OUT_ABS="$(cd "$OUTPUT" && pwd)"

CONTAINER="autohub-pg-src-$$"
docker create --name "$CONTAINER" "$IMAGE" >/dev/null
cleanup() { docker rm -f "$CONTAINER" >/dev/null 2>&1 || true; }
trap cleanup EXIT

echo "提取二进制与 share"
docker cp "$CONTAINER:/usr/lib/postgresql/$PG_MAJOR" "$OUT_ABS/usr/lib/postgresql/$PG_MAJOR"
docker cp "$CONTAINER:/usr/share/postgresql/$PG_MAJOR" "$OUT_ABS/usr/share/postgresql/$PG_MAJOR"
# 官方镜像把 postgresql.conf.sample 移到 share/postgresql 上一层，版本目录里只留相对软链
# （../postgresql.conf.sample），只拷版本目录会得到断链，initdb 会直接报文件不存在。
if ! docker cp "$CONTAINER:/usr/share/postgresql/postgresql.conf.sample" \
    "$OUT_ABS/usr/share/postgresql/postgresql.conf.sample" 2>/dev/null; then
    echo "上层没有 postgresql.conf.sample，交给后面的完整性检查处理"
fi

BIN_DIR="$OUT_ABS/usr/lib/postgresql/$PG_MAJOR/bin"
SHARE_DIR="$OUT_ABS/usr/share/postgresql/$PG_MAJOR"

# 只保留服务运行和数据维护需要的工具
for file in "$BIN_DIR"/*; do
    name="$(basename "$file")"
    keep=no
    for wanted in $KEEP_BINS; do
        [ "$name" = "$wanted" ] && keep=yes
    done
    [ "$keep" = "yes" ] || rm -rf "$file"
done

# 去掉用不到的 message 翻译（约 7 MB）。
# 注意 share/extension 必须保留：initdb 要用 extension/plpgsql.control 安装 plpgsql。
rm -rf "$SHARE_DIR/locale"

# 收集非 glibc 的共享库依赖（libc/libm 等用系统自带的，保证与 fnOS 一致）
echo "收集共享库依赖"
docker run --rm -v "$OUT_ABS/usr/lib:/out" --entrypoint /bin/bash "$IMAGE" -c '
set -euo pipefail
mkdir -p /out/x86_64-linux-gnu
deps=$(for b in postgres initdb pg_ctl pg_isready createdb psql pg_dump pg_restore; do
        ldd "/usr/lib/postgresql/'"$PG_MAJOR"'/bin/$b" 2>/dev/null || true
    done | sed -n "s/.*=> \(\/[^ ]*\).*/\1/p" | sort -u)
count=0
for lib in $deps; do
    case "$lib" in
        */libc.so.6|*/libm.so.6|*/libpthread.so.0|*/libdl.so.2|*/librt.so.1|*/libresolv.so.2|*/ld-linux-x86-64.so.2) continue ;;
    esac
    cp -L "$lib" /out/x86_64-linux-gnu/
    count=$((count + 1))
done
echo "bundled libs: $count"
'

# 校验：必需文件齐全 + 没有断链
echo "校验产物完整性"
for required in "$SHARE_DIR/postgresql.conf.sample" "$SHARE_DIR/postgres.bki" \
    "$SHARE_DIR/system_views.sql" "$SHARE_DIR/extension/plpgsql.control" \
    "$BIN_DIR/postgres" "$BIN_DIR/initdb"; do
    if [ ! -e "$required" ]; then
        echo "缺少必需文件: $required" >&2
        echo "--- share 目录 ---" >&2
        ls -la "$SHARE_DIR" >&2 || true
        echo "--- 镜像里的 share ---" >&2
        docker run --rm --entrypoint ls "$IMAGE" -la "/usr/share/postgresql/$PG_MAJOR" >&2 || true
        exit 1
    fi
done

# Debian 打包的 PostgreSQL 用 --with-system-tzdata=/usr/share/zoneinfo，
# 包里没有 timezone 目录是正常的：运行时读系统 tzdata（fnOS 自带）。
if [ -d "$SHARE_DIR/timezone" ]; then
    echo "使用包内时区数据"
else
    echo "包内无 timezone 目录，运行时使用系统 /usr/share/zoneinfo"
fi

broken="$(find "$OUT_ABS" -xtype l 2>/dev/null || true)"
if [ -n "$broken" ]; then
    echo "警告: 存在断链（运行时可能读不到）:" >&2
    echo "$broken" >&2
fi

# 校验：在干净容器里跑一次版本查询
echo "校验内置 PostgreSQL"
docker run --rm -v "$OUT_ABS:/pg:ro" -u postgres --entrypoint /bin/bash "$IMAGE" -c "
LD_LIBRARY_PATH=/pg/usr/lib/x86_64-linux-gnu /pg/usr/lib/postgresql/$PG_MAJOR/bin/postgres --version
"

du -sh "$OUT_ABS"
echo "完成: $OUT_ABS"
