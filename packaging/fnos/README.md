# fnOS 应用包（.fpk）

飞牛 fnOS 的原生应用包：直接运行 Go 二进制，**不用 Docker**，**不使用 fnOS 系统自带的 PostgreSQL**。包内自带 PostgreSQL 17，数据目录在应用自己的 `@appdata`，只监听应用私有目录下的 unix socket（不占 TCP 端口，也不影响系统库）。

```
packaging/fnos/
├── manifest                          # 应用元数据（version / 端口 / 桌面入口）
├── assets/icon-*.b64                 # 图标（base64 文本，构建时还原成 PNG）
├── app/
│   ├── ui/config                     # 桌面入口（端口 18080）
│   ├── ui/images/icon_{64,256}.png   # 构建时还原
│   ├── autohub                       # 构建时注入：服务端二进制
│   ├── web/                          # 构建时注入：管理台静态文件
│   └── pg/usr/...                    # 构建时注入：内置 PostgreSQL 17
├── cmd/                              # 生命周期脚本（启停、安装、升级、卸载）
└── config/
    ├── privilege                     # 以应用用户 autohub 运行
    └── resource                      # 无共享目录、无 Docker 项目
```

## 内置数据库怎么做到可搬迁

PostgreSQL 用**可执行文件相对路径**解析自己的 share 目录（`src/port/path.c` 里 `get_share_path` 调用 `make_relative_path`）。所以只要保持 `usr/lib/postgresql/17/bin` 与 `usr/share/postgresql/17` 的相对结构不变，整套二进制放到任何目录都能用，不需要打补丁或往 `/usr/share` 建软链。

`scripts/fetch-fnos-pg.sh` 就是从官方 `postgres:17-bookworm` 镜像里按这个结构取文件，并把非 glibc 的依赖库（icu、ssl 等）收进 `usr/lib/x86_64-linux-gnu`，运行时用 `LD_LIBRARY_PATH` 指过去。glibc 用系统自带的，与 fnOS 一致。

## 安装与设置

安装向导（`wizard/install`）：

| 字段 | 说明 |
| --- | --- |
| 管理台端口 | 默认 18080，写入 `autohub.env`，同时同步到桌面入口和 manifest |
| 管理员密码 | 至少 6 个字符；留空则自动生成，落在 `etc/admin-token.txt` |

应用设置（`wizard/config`）：

| 字段 | 说明 |
| --- | --- |
| 管理台端口 | **留空表示不修改**，填了才切换 |
| 管理员新密码 | **留空表示不修改** |

保存设置后 `cmd/config_callback` 会重写 `autohub.env`、同步 `ui/config` 与 `manifest` 的端口，然后重启服务；改密码会让已登录的浏览器会话失效（cookie 由密码派生），需要在页面上用新密码重新登录。

> 设置页的字段故意不预填当前值：向导的 `initValue` 是静态的，预填会把「上次改成的端口」在所有设备上覆盖回默认值，所以设计成留空即保持不变。

## 运行期约定

| 项目 | 位置 |
| --- | --- |
| 管理台 | `http://<NAS IP>:18080` |
| 管理员令牌 | `/var/apps/autohub/etc/admin-token.txt` |
| 运行配置（令牌 / 签名种子） | `/var/apps/autohub/etc/autohub.env` |
| 数据库数据 | `/var/apps/autohub/var/pgdata`（升级保留） |
| 数据库日志 | `/var/apps/autohub/var/postgres.log` |
| 应用日志 | `/var/apps/autohub/var/autohub.log` |

- `cmd/main start` 顺序是：缺数据目录就 `initdb` → 起 PostgreSQL（`-h ''` 只开 socket）→ 建 `autohub` 库 → 起服务；`stop` 反向执行。
- 端口以 `etc/autohub.env` 的 `AUTOHUB_PORT` 为准，每次启动都会把 `ui/config` 和 `manifest` 的端口对齐。
- `manifest` 里 `checkport = false`：平台预检的是**声明端口**（18080），这个端口一旦被别的服务占用，即使在向导里选了别的端口也会被平台直接拒绝启动。所以改成由应用自己绑定并在日志里给出可读报错。
- 桌面图标的端口是 fnOS 自己记录的应用属性（社区实测改 `ui/config` 不生效，值在平台的 PostgreSQL 里）。如果换端口后图标仍指向旧端口，去「应用中心 → 应用设置 → 端口」改一次，让平台记录跟上；应用侧只要监听同一个端口即可。
- 数据库连接串由 `cmd/main` 按安装路径拼装（`host=<appdata>/pgsock port=5433 user=autohub dbname=autohub`），不写进环境文件，换卷或迁移不会残留旧路径。
- 首次安装会生成管理员令牌和 Ed25519 签名种子；升级沿用旧值，已配对设备不用重新配对。
- 数据目录的 PostgreSQL 大版本必须和包一致（当前 17），不一致时启动会直接报错而不是尝试启动。
- 如需向内网地址主动发送 Webhook，在 `/var/apps/autohub/etc/webhook-lan-allow.txt` 的第一行写入逗号分隔的 `主机:端口`，然后重启应用。留空或不建文件即不放行。选 WebSocket 无需此配置。
- Android 端需要服务端公钥时执行 `/var/apps/autohub/target/autohub public-key`（带上 `etc/autohub.env` 里的签名种子环境变量）。
- 端口写死 18080，要改需同步改 `manifest` 的 `service_port` 与 `app/ui/config` 的 `port`。

## 本地构建

```sh
# 1) 服务端二进制与管理台（也可以直接从已推送的镜像里 docker cp 出来）
go build -C server -trimpath -ldflags "-s -w" -o ../payload/autohub .
(cd ui-prototype && npm ci && npm run build:app) && cp -R ui-prototype/dist-app payload/web

# 2) 内置 PostgreSQL
scripts/fetch-fnos-pg.sh --output payload/pg

# 3) 打包
scripts/build-fnos-fpk.sh --version 0.2.0 --payload payload

# 4) 冒烟测试：把包按安装布局展开，跑 install_callback → 启动 → 改端口 → 改密码 → 停止
scripts/smoke-fnos-fpk.sh dist/autohub_0.2.0_x86.fpk
```

产物是 `dist/autohub_<version>_x86.fpk` 和对应的 `.sha256`。CI 走的是同一条路径，只是第 1 步改成从刚推送的镜像里 `docker cp`，保证 fpk 与镜像里的二进制完全一致。

> Windows 的 Git Bash 也能打包，但 NTFS 没有可执行位，包里 `cmd/*` 会是 644；正式包必须在 Linux/CI 上出。
