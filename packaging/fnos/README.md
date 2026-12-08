# fnOS 应用包（.fpk）

本目录是飞牛 fnOS 的应用定义，由 `scripts/build-fnos-fpk.sh` 组装成 `.fpk`。应用以 Docker 项目形式运行：一个 `postgres:17` 容器加一个 AutoHub 容器。

```
packaging/fnos/
├── manifest                          # 应用元数据（version / 图标 / 端口 / 入口）
├── ICON.PNG?                         # 构建时由 assets/*.b64 还原，不入库
├── assets/
│   ├── icon-64.b64                   # 64×64 图标（base64 文本，便于 diff 和 review）
│   └── icon-256.b64                  # 256×256 图标
├── app/
│   ├── ui/config                     # 桌面入口（端口 18080）
│   ├── ui/images/icon_{64,256}.png   # 构建时还原
│   └── docker/docker-compose.yaml    # __IMAGE__ 由构建脚本替换成实际镜像
├── cmd/                              # 生命周期脚本（安装 / 升级 / 启停 / 卸载）
└── config/
    ├── resource                      # docker-project 声明：fnOS 托管容器启停
    └── privilege                     # 以应用用户 running，不落 root
```

## 运行期约定

| 项目 | 位置 |
| --- | --- |
| 管理台 | `http://<NAS IP>:18080` |
| 管理员令牌 | `/var/apps/autohub/etc/admin-token.txt` |
| 运行凭据（库密码 / 令牌 / 签名种子） | `/var/apps/autohub/etc/autohub.env` |
| 数据库数据 | `/var/apps/autohub/var/postgres`（升级保留） |

- `install_callback` 首次安装时生成数据库密码（16 字节 hex）、管理员令牌（24 字节 hex）和 Ed25519 签名种子；重装时优先复用已有 `autohub.env` / `var/autohub.env.bak`，因此"保留数据重装"不会和旧库密码冲突。
- 若数据库目录已存在但环境文件丢失，安装会直接失败并提示删除 `var/postgres`，而不是静默生成一个连不上的库。
- Android 端需要服务端公钥时执行 `docker exec autohub autohub public-key`。
- 端口写死 18080。要改端口需同步改三处：`manifest` 的 `service_port`、`app/ui/config` 的 `port`、`app/docker/docker-compose.yaml` 的端口映射。

## 私有镜像仓库

镜像在 `ccr.ccs.tencentyun.com/nanxun111/autohub`。如果该仓库不是公开的，安装前需要在 NAS 上先登录一次，否则拉取镜像会失败：

```sh
ssh <NAS>
docker login ccr.ccs.tencentyun.com -u <用户名>
```

## 本地构建

```sh
scripts/build-fnos-fpk.sh --version 0.2.0 \
  --image ccr.ccs.tencentyun.com/nanxun111/autohub:0.2.0
```

脚本会下载对应平台的 `fnpack`（缓存在 `.cache/fnpack`）、还原图标、替换 `manifest` 版本号与 compose 镜像地址，产物为 `dist/autohub_<version>_x86.fpk` 及其 `.sha256`。

> 在 Windows 的 Git Bash 里也能打出包，但 NTFS 没有可执行位，`cmd/*` 在包内会是 644。正式发布的包应来自 CI（Linux），脚本会检查这一点。
