#!/usr/bin/env bash
# 构建 fnOS 应用包（.fpk）：原生运行，包内自带 PostgreSQL 17。
#
#   scripts/build-fnos-fpk.sh --version 0.2.0 --payload dist/payload
#
# payload 目录约定：
#   payload/autohub                 服务端二进制（linux/amd64，静态编译）
#   payload/web/                    管理台静态文件（dist-app）
#   payload/pg/usr/...              由 scripts/fetch-fnos-pg.sh 生成
#
# 依赖：bash、curl 或 wget、sed、tar；fnpack 自动下载到 .cache/fnpack。
set -euo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
SRC="$ROOT/packaging/fnos"
APPNAME="autohub"
PG_MAJOR="${PG_MAJOR:-17}"
FNPACK_VERSION="${FNPACK_VERSION:-1.2.3}"
VERSION=""
PAYLOAD=""
OUTPUT="$ROOT/dist"
CHANGELOG=""
FNPACK_BIN="${FNPACK_BIN:-}"

usage() {
    cat <<'USAGE'
用法: scripts/build-fnos-fpk.sh --version <x.y.z> --payload <目录> [选项]

  --version <x.y.z>   应用版本号，写入 manifest（必填）
  --payload <dir>     运行文件目录，需含 autohub、web/、pg/（必填）
  --output <dir>      产物目录，默认 dist/
  --changelog <text>  更新说明，写入 manifest
  --fnpack <path>     使用已有的 fnpack 可执行文件
USAGE
}

while [ $# -gt 0 ]; do
    case "$1" in
        --version) VERSION="${2:-}"; shift 2 ;;
        --payload) PAYLOAD="${2:-}"; shift 2 ;;
        --output) OUTPUT="${2:-}"; shift 2 ;;
        --changelog) CHANGELOG="${2:-}"; shift 2 ;;
        --fnpack) FNPACK_BIN="${2:-}"; shift 2 ;;
        -h|--help) usage; exit 0 ;;
        *) echo "未知参数: $1" >&2; usage; exit 2 ;;
    esac
done

[ -n "$VERSION" ] || { echo "缺少 --version" >&2; exit 2; }
printf '%s' "$VERSION" | grep -Eq '^[0-9]+\.[0-9]+\.[0-9]+([-+][0-9A-Za-z.-]+)?$' \
    || { echo "版本号需为 x.y.z 形式: $VERSION" >&2; exit 2; }
[ -n "$PAYLOAD" ] || { echo "缺少 --payload" >&2; exit 2; }
[ -d "$PAYLOAD" ] || { echo "payload 目录不存在: $PAYLOAD" >&2; exit 2; }
PAYLOAD_ABS="$(cd "$PAYLOAD" && pwd)"
[ -f "$PAYLOAD_ABS/autohub" ] || { echo "payload 缺少 autohub 二进制" >&2; exit 2; }
[ -d "$PAYLOAD_ABS/web" ] || { echo "payload 缺少 web/" >&2; exit 2; }
[ -d "$PAYLOAD_ABS/pg/usr/lib/postgresql/$PG_MAJOR/bin" ] \
    || { echo "payload 缺少 pg/（先运行 scripts/fetch-fnos-pg.sh）" >&2; exit 2; }

# manifest 是 INI，changelog 不能带换行，也不能出现 sed 的替换分隔符
CHANGELOG="$(printf '%s' "${CHANGELOG:-AutoHub $VERSION}" | tr -d '\r\n' | tr -d '|&\\')"

detect_platform() {
    local os arch
    case "$(uname -s)" in
        Linux) os=linux ;;
        Darwin) os=darwin ;;
        MINGW*|MSYS*|CYGWIN*) os=windows ;;
        *) echo "不支持的系统: $(uname -s)" >&2; exit 1 ;;
    esac
    case "$(uname -m)" in
        x86_64|amd64) arch=amd64 ;;
        arm64|aarch64) arch=arm64 ;;
        *) echo "不支持的架构: $(uname -m)" >&2; exit 1 ;;
    esac
    case "$os-$arch" in
        windows-arm64) echo "官方未提供 windows-arm64 版 fnpack" >&2; exit 1 ;;
    esac
    echo "$os-$arch"
}

download() {
    if command -v curl >/dev/null 2>&1; then
        curl -fsSL -o "$2" "$1"
    elif command -v wget >/dev/null 2>&1; then
        wget -q -O "$2" "$1"
    else
        echo "需要 curl 或 wget 下载 fnpack" >&2
        exit 1
    fi
}

if [ -z "$FNPACK_BIN" ]; then
    platform="$(detect_platform)"
    cache_dir="$ROOT/.cache/fnpack"
    mkdir -p "$cache_dir"
    FNPACK_BIN="$cache_dir/fnpack-${FNPACK_VERSION}-${platform}"
    [ "$platform" = "windows-amd64" ] && FNPACK_BIN="$FNPACK_BIN.exe"
    if [ ! -x "$FNPACK_BIN" ]; then
        echo "下载 fnpack ${FNPACK_VERSION} (${platform})"
        download "https://static2.fnnas.com/fnpack/fnpack-${FNPACK_VERSION}-${platform}" "$FNPACK_BIN"
        chmod +x "$FNPACK_BIN"
    fi
fi

[ -x "$FNPACK_BIN" ] || { echo "fnpack 不可执行: $FNPACK_BIN" >&2; exit 1; }

STAGE="$(mktemp -d)"
# Git Bash 的 mktemp 会返回 C:\... 形式，统一成 POSIX 路径便于后续命令处理
case "$(uname -s)" in
    MINGW*|MSYS*|CYGWIN*) STAGE="$(cygpath -u "$STAGE")" ;;
esac
trap 'rm -rf "$STAGE"' EXIT

cp -R "$SRC/." "$STAGE/"
# 仓库里用 base64 保存图标、用 README 说明用法，这些不进入安装包
rm -rf "$STAGE/assets" "$STAGE/README.md"
find "$STAGE" -name '.DS_Store' -delete
find "$STAGE" -name '*.fpk' -delete

decode_icon() {
    local src="$1" dst="$2"
    if ! base64 -d < "$src" > "$dst" 2>/dev/null; then
        base64 -D < "$src" > "$dst"
    fi
}

decode_icon "$SRC/assets/icon-64.b64" "$STAGE/ICON.PNG"
decode_icon "$SRC/assets/icon-256.b64" "$STAGE/ICON_256.PNG"
mkdir -p "$STAGE/app/ui/images"
cp "$STAGE/ICON.PNG" "$STAGE/app/ui/images/icon_64.png"
cp "$STAGE/ICON_256.PNG" "$STAGE/app/ui/images/icon_256.png"

# 运行文件：二进制 + 管理台 + 内置 PostgreSQL
cp "$PAYLOAD_ABS/autohub" "$STAGE/app/autohub"
chmod 755 "$STAGE/app/autohub"
cp -R "$PAYLOAD_ABS/web" "$STAGE/app/web"
cp -R "$PAYLOAD_ABS/pg" "$STAGE/app/pg"
chmod -R a+rX "$STAGE/app/pg" "$STAGE/app/web"

mkdir -p "$STAGE/wizard"
sed -e "s|__VERSION__|$VERSION|g" -e "s|__CHANGELOG__|$CHANGELOG|g" \
    "$STAGE/manifest" > "$STAGE/manifest.new"
mv "$STAGE/manifest.new" "$STAGE/manifest"

chmod +x "$STAGE"/cmd/*
case "$(uname -s)" in
    MINGW*|MSYS*|CYGWIN*)
        echo "警告: 当前文件系统没有可执行位，包内 cmd/* 将是 644，正式发布请走 Linux/CI 构建" >&2
        ;;
    *)
        [ -x "$STAGE/cmd/main" ] || { echo "cmd/* 未获得可执行权限" >&2; exit 1; }
        ;;
esac

if grep -rn '__[A-Z_]\+__' "$STAGE/manifest"; then
    echo "仍有未替换的占位符" >&2
    exit 1
fi

mkdir -p "$OUTPUT"
OUT_ABS="$(cd "$OUTPUT" && pwd)"
# Git Bash 下 fnpack 只认 Windows 风格路径
BUILD_ARG="$STAGE"
case "$(uname -s)" in
    MINGW*|MSYS*|CYGWIN*) BUILD_ARG="$(cygpath -w "$STAGE")" ;;
esac

echo "打包 $APPNAME $VERSION -> $OUT_ABS"
( cd "$OUT_ABS" && "$FNPACK_BIN" build -d "$BUILD_ARG" )

ARTIFACT="$OUT_ABS/${APPNAME}_${VERSION}_x86.fpk"
mv "$OUT_ABS/${APPNAME}.fpk" "$ARTIFACT"

if command -v sha256sum >/dev/null 2>&1; then
    ( cd "$OUT_ABS" && sha256sum "$(basename "$ARTIFACT")" > "$(basename "$ARTIFACT").sha256" )
else
    ( cd "$OUT_ABS" && shasum -a 256 "$(basename "$ARTIFACT")" > "$(basename "$ARTIFACT").sha256" )
fi

echo "产物: $ARTIFACT ($(du -h "$ARTIFACT" | cut -f1))"
tar tzf "$ARTIFACT" | sort | sed 's/^/  /'
