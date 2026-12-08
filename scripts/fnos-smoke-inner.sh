#!/bin/bash
# 在 debian:12 容器内按 fnOS 的安装布局展开 fpk，然后跑完整生命周期：
# install_callback → main start → /healthz → 改端口 → 改密码 → main stop。
# 这里的 TRIM_* 变量模拟 fnOS 注入的环境。
set -euo pipefail

ROOT=/var/apps/autohub
# 故意用非默认端口安装：验证向导端口真的生效，而不是回落到 manifest 的 18080
PORT1=18099
PORT2=18090
# 用 6 位密码（允许的最短长度）跑一遍，确保服务端与向导的最小长度一致
TOKEN1=abc123
TOKEN2=xyz789

id autohub >/dev/null 2>&1 || useradd -m -u 1000 -s /bin/bash autohub

echo "1) 展开 fpk 到 $ROOT"
mkdir -p "$ROOT/target" "$ROOT/var" "$ROOT/etc"
tar xzf /artifact/autohub.fpk -C "$ROOT"
tar xzf "$ROOT/app.tgz" -C "$ROOT/target"
rm -f "$ROOT/app.tgz"
chmod +x "$ROOT"/cmd/*

export TRIM_APPDEST="$ROOT/target"
export TRIM_PKGVAR="$ROOT/var"
export TRIM_PKGETC="$ROOT/etc"
export TRIM_APPNAME=autohub
export TRIM_USERNAME=autohub
export TRIM_GROUPNAME=autohub
export TRIM_SERVICE_PORT=$PORT1

wait_healthz() {
    local port="$1" i
    for i in $(seq 1 30); do
        if exec 3<>/dev/tcp/127.0.0.1/"$port" 2>/dev/null; then
            printf 'GET /healthz HTTP/1.0\r\nHost: localhost\r\n\r\n' >&3
            local resp
            resp="$(timeout 5 head -c 400 <&3 2>/dev/null || true)"
            exec 3<&- 3>&-
            case "$resp" in
            *'"status":"ok"'*) return 0 ;;
            esac
        fi
        sleep 1
    done
    return 1
}

echo "2) install_callback（端口 $PORT1，向导设置密码）"
wizard_port="$PORT1" wizard_admin_token="$TOKEN1" "$ROOT/cmd/install_callback"
grep -q "AUTOHUB_PORT=$PORT1" "$ROOT/etc/autohub.env" || { echo "环境文件端口不正确"; cat "$ROOT/etc/autohub.env"; exit 1; }
grep -q "\"port\": \"$PORT1\"" "$ROOT/target/ui/config" || { echo "ui/config 端口未同步"; cat "$ROOT/target/ui/config"; exit 1; }

echo "3) main start"
if ! "$ROOT/cmd/main" start; then
    echo "启动失败"
    ls -ld "$ROOT" "$ROOT/var" "$ROOT/var/pgdata" "$ROOT/var/pgdata"/*.log 2>/dev/null || true
    tail -n 40 "$ROOT/var/autohub.log" || true
    tail -n 20 "$ROOT/var/postgres.log" || true
    exit 1
fi

echo "4) main status"
"$ROOT/cmd/main" status || { echo "status 未返回运行中"; exit 1; }

echo "5) 等待 /healthz（$PORT1）"
if ! wait_healthz "$PORT1"; then
    echo "端口 $PORT1 上 /healthz 未就绪"
    tail -n 40 "$ROOT/var/autohub.log" || true
    tail -n 20 "$ROOT/var/postgres.log" || true
    exit 1
fi
echo "   healthz OK"

# 向导端口必须真的生效：默认端口 18080 上不应该有监听
if timeout 2 bash -c 'exec 3<>/dev/tcp/127.0.0.1/18080' 2>/dev/null; then
    echo "错误：服务仍在 18080 上监听，向导端口未生效"
    exit 1
fi

echo "6) config_callback 改端口到 $PORT2"
set +e
wizard_port="$PORT2" bash -x "$ROOT/cmd/config_callback"
rc=$?
set -e
if [ "$rc" -ne 0 ]; then
    echo "改端口失败 (exit=$rc)"
    echo "--- 环境文件 ---"
    cat "$ROOT/etc/autohub.env" || true
    echo "--- var 目录 ---"
    ls -l "$ROOT/var" 2>/dev/null || true
    echo "--- 手动 restart（trace） ---"
    set +e
    bash -x "$ROOT/cmd/main" restart 2>&1 | tail -n 60
    echo "restart exit=${PIPESTATUS[0]}"
    set -e
    echo "--- autohub.log（去掉 GIN 路由） ---"
    grep -v "GIN-debug" "$ROOT/var/autohub.log" | tail -n 40 || true
    echo "--- pid 文件 ---"
    cat "$ROOT/var/autohub.pid" 2>/dev/null || echo "无 pid 文件"
    pid="$(cat "$ROOT/var/autohub.pid" 2>/dev/null || true)"
    if [ -n "$pid" ] && [ -r "/proc/$pid/stat" ]; then
        echo "进程状态: $(awk '{print $3}' "/proc/$pid/stat")"
    fi
    echo "--- postgres.log ---"
    tail -n 20 "$ROOT/var/postgres.log" || true
    echo "--- 进程 ---"
    if command -v ps >/dev/null 2>&1; then
        ps -ef | grep -E "autohub|postgres" | grep -v grep || echo "无相关进程"
    else
        echo "容器内没有 ps"
    fi
    exit 1
fi
grep -q "\"port\": \"$PORT2\"" "$ROOT/target/ui/config" || { echo "ui/config 未更新到新端口"; cat "$ROOT/target/ui/config"; exit 1; }
wait_healthz "$PORT2" || { echo "改端口后 /healthz 未就绪"; tail -n 40 "$ROOT/var/autohub.log"; exit 1; }
echo "   healthz OK on $PORT2"

echo "7) config_callback 只改密码，端口应保持不变"
wizard_admin_token="$TOKEN2" "$ROOT/cmd/config_callback" || exit 1
grep -q "AUTOHUB_ADMIN_TOKEN=$TOKEN2" "$ROOT/etc/autohub.env" || { echo "密码未更新"; exit 1; }
grep -q "AUTOHUB_PORT=$PORT2" "$ROOT/etc/autohub.env" || { echo "端口被意外改回"; exit 1; }
wait_healthz "$PORT2" || { echo "改密码后服务未恢复"; exit 1; }
echo "   healthz OK"

echo "8) main stop"
"$ROOT/cmd/main" stop
if "$ROOT/cmd/main" status; then
    echo "停止后 status 仍报运行中"
    exit 1
fi
if timeout 3 bash -c "exec 3<>/dev/tcp/127.0.0.1/$PORT2" 2>/dev/null; then
    echo "停止后端口仍在监听"
    exit 1
fi

echo "冒烟测试通过：安装、启动、改端口、改密码、停止都正常"
