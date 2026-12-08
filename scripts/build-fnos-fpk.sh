#!/usr/bin/env bash
# 构建 fnOS 应用包（.fpk）。CI 与本地共用同一条命令，产物只依赖传入的版本号与镜像地址。
#
#   scripts/build-fnos-fpk.sh --version 0.2.0 \
#       --image ccr.ccs.tencentyun.com/nanxun111/autohub:0.2.0
#
# 依赖：bash、curl 或 wget、sed、tar；fnpack 会自动下载到 .cache/fnpack。
set -euo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
SRC="$ROOT/packaging/fnos"
APPNAME="autohub"
FNPACK_VERSION="${FNPACK_VERSION:-1.2.3}"
VERSION=""
IMAGE=""
OUTPUT="$ROOT/dist"
CHANGELOG=""
FNPACK_BIN="${FNPACK_BIN:-}"

usage() {
    cat <<'USAGE'
用法: scripts/build-fnos-fpk.sh --version <x.y.z> --image <镜像地址> [选项]

  --version <x.y.z>   应用版本号，写入 manifest（必填）
  --image <ref>      容器镜像地址，写入 docker-compose.yaml（必填）
  --output <dir>     产物目录，默认 dist/
  --changelog <text> 更新说明，写入 manifest
  --fnpack <path>    使用已有的 fnpack 可执行文件
USAGE
}

while [ $# -gt 0 ]; do
    case "$1" in
        --version) VERSION="${2:-}"; shift 2 ;;
        --image) IMAGE="${2:-}"; shift 2 ;;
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
[ -n "$IMAGE" ] || { echo "缺少 --image" >&2; exit 2; }
printf '%s' "$IMAGE" | grep -Eq '^[a-z0-9][a-z0-9._:/-]*$' \
    || { echo "镜像地址不合法: $IMAGE" >&2; exit 2; }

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

mkdir -p "$STAGE/wizard"
sed -e "s|__VERSION__|$VERSION|g" -e "s|__CHANGELOG__|$CHANGELOG|g" \
    "$STAGE/manifest" > "$STAGE/manifest.new"
mv "$STAGE/manifest.new" "$STAGE/manifest"
sed -e "s|__IMAGE__|$IMAGE|g" \
    "$STAGE/app/docker/docker-compose.yaml" > "$STAGE/app/docker/docker-compose.yaml.new"
mv "$STAGE/app/docker/docker-compose.yaml.new" "$STAGE/app/docker/docker-compose.yaml"

chmod +x "$STAGE"/cmd/*
case "$(uname -s)" in
    MINGW*|MSYS*|CYGWIN*)
        echo "警告: 当前文件系统没有可执行位，包内 cmd/* 将是 644，正式发布请走 Linux/CI 构建" >&2
        ;;
    *)
        [ -x "$STAGE/cmd/main" ] || { echo "cmd/* 未获得可执行权限" >&2; exit 1; }
        ;;
esac

if grep -rn '__[A-Z_]\+__' "$STAGE/manifest" "$STAGE/app/docker/docker-compose.yaml"; then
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

echo "产物: $ARTIFACT"
tar tzf "$ARTIFACT" | sort | sed 's/^/  /'
