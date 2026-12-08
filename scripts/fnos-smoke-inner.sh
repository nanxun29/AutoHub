#!/bin/bash
# 在 debian:12 容器内执行：首轮以 root 建应用用户，再降权到该用户跑真实流程。
set -euo pipefail

if [ "${1:-}" != "--as-user" ]; then
    id autohub >/dev/null 2>&1 || useradd -m -u 1000 -s /bin/bash autohub
    exec su autohub -s /bin/bash -c "bash /smoke.sh --as-user"
fi

export LD_LIBRARY_PATH=/payload/pg/usr/lib/x86_64-linux-gnu
PGBIN=/payload/pg/usr/lib/postgresql/17/bin
PGPORT=5433

work="$(mktemp -d)"
cleanup() {
    # 注意不能写成 kill "${app:-0}"：空值时 kill 0 会杀掉整个进程组
    if [ -n "${app:-}" ]; then
        kill "$app" 2>/dev/null || true
    fi
    if [ -x "$PGBIN/pg_ctl" ] && [ -d "$work/data" ]; then
        "$PGBIN/pg_ctl" -D "$work/data" -m immediate -w stop >/dev/null 2>&1 || true
    fi
    rm -rf "$work"
}
trap cleanup EXIT

echo "1) 版本"
"$PGBIN/postgres" --version
/payload/autohub --help >/dev/null 2>&1 || true

echo "2) initdb"
"$PGBIN/initdb" -D "$work/data" -U autohub \
    --auth-local=trust --auth-host=reject \
    --encoding=UTF8 --locale=C.UTF-8 >"$work/initdb.log" 2>&1 || {
    cat "$work/initdb.log"; echo "initdb 失败"; exit 1;
}

echo "3) 启动 PostgreSQL（仅 socket）"
mkdir -p "$work/run"
"$PGBIN/pg_ctl" -D "$work/data" -l "$work/pg.log" \
    -o "-k $work/run -h '' -p $PGPORT" -w -t 30 start >/dev/null 2>&1 || {
    cat "$work/pg.log"; echo "PostgreSQL 启动失败"; exit 1;
}
"$PGBIN/createdb" -h "$work/run" -p "$PGPORT" -U autohub autohub

echo "4) 启动 AutoHub"
AUTOHUB_DATABASE_URL="host=$work/run port=$PGPORT user=autohub dbname=autohub sslmode=disable" \
AUTOHUB_ADMIN_TOKEN="smoke-test-admin-token-0001" \
AUTOHUB_SIGNING_SEED="$(head -c 32 /dev/urandom | base64 | tr -d '\n')" \
AUTOHUB_WEB_DIR=/payload/web \
AUTOHUB_ADDR=127.0.0.1:18080 \
/payload/autohub >"$work/app.log" 2>&1 &
app=$!

ok=0
for _ in $(seq 1 30); do
    if exec 3<>/dev/tcp/127.0.0.1/18080 2>/dev/null; then
        printf 'GET /healthz HTTP/1.0\r\nHost: localhost\r\n\r\n' >&3
        resp="$(timeout 5 head -c 400 <&3 2>/dev/null || true)"
        exec 3<&- 3>&-
        case "$resp" in
        *'"status":"ok"'*) ok=1; break ;;
        esac
    fi
    sleep 1
done

if [ "$ok" = "1" ]; then
    echo "冒烟测试通过：内置 PostgreSQL + AutoHub /healthz 正常"
    exit 0
fi

echo "冒烟测试失败"
echo "--- app.log ---"
tail -n 40 "$work/app.log" || true
echo "--- pg.log ---"
tail -n 20 "$work/pg.log" || true
exit 1
