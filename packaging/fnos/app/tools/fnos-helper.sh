#!/bin/bash
# 生命周期脚本共用的配置读写。由 cmd/* 通过 . 引入，不直接执行。
#
# 约定：运行配置只落一份在 $TRIM_PKGETC/autohub.env；
# 桌面入口和 manifest 里的端口必须跟着它走，否则图标会指向旧端口。

autohub_env_value() {
    local key="$1" file="$2"
    [ -f "$file" ] || return 0
    grep -E "^$key=" "$file" 2>/dev/null | head -n 1 | cut -d= -f2-
}

# 把目录交给应用用户。fnOS 上 TRIM_GROUPNAME 未必等于用户名，按组 chown 失败时
# 退回只改属主——否则数据库目录留在 root 名下，initdb 会直接 Permission denied。
autohub_take_ownership() {
    local dir
    for dir in "$@"; do
        [ -e "$dir" ] || continue
        if [ -n "${RUN_GROUP:-}" ] && getent group "$RUN_GROUP" >/dev/null 2>&1; then
            chown -R "$RUN_USER:$RUN_GROUP" "$dir" 2>/dev/null && continue
        fi
        chown -R "$RUN_USER" "$dir" 2>/dev/null || true
    done
}

autohub_valid_port() {
    case "${1:-}" in
    ''|*[!0-9]*) return 1 ;;
    esac
    [ "$1" -ge 1 ] && [ "$1" -le 65535 ]
}

autohub_write_env() {
    # $1=文件 $2=端口 $3=管理员令牌 $4=签名种子 $5=时区
    local file="$1" port="$2" token="$3" seed="$4" tz="$5"
    ( umask 077
      cat > "$file" <<EOF
AUTOHUB_PORT=$port
AUTOHUB_ADMIN_TOKEN=$token
AUTOHUB_SIGNING_SEED=$seed
TZ=$tz
EOF
      chmod 600 "$file"
    )
}

autohub_sync_entry() {
    # $1=端口 $2=TRIM_APPDEST $3=应用根目录（放 manifest 的地方）
    local port="$1" app="$2" root="$3" ui manifest
    ui="$app/ui/config"
    if [ -f "$ui" ]; then
        sed -i -E "s/(\"port\"[[:space:]]*:[[:space:]]*\")[^\"]*(\")/\1$port\2/" "$ui" 2>/dev/null || true
    fi
    manifest="$root/manifest"
    if [ -f "$manifest" ]; then
        sed -i -E "s/^service_port[[:space:]]*=.*/service_port          = $port/" "$manifest" 2>/dev/null || true
    fi
}

autohub_app_root() {
    # TRIM_APPDEST 可能是 target 软链，也可能是真实卷路径
    local app="$1" name="${TRIM_APPNAME:-autohub}"
    if [ -d "/var/apps/$name" ]; then
        echo "/var/apps/$name"
    else
        dirname "$app"
    fi
}
