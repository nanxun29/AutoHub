# AutoHub

Android 与 Web 使用同一设备执行队列。先勾选任务，再统一开始执行。服务端保存批次快照和日志，Android 将尚未上传的运行事件保存到本地，重连后补传。`ui-prototype` 的 `npm run dev` 仍提供独立原型，真实管理台使用 `npm run build:app`。

## 启动服务和真实管理台

需要 Go 1.24+、Node.js 22+ 和 PostgreSQL 17。Docker 方式可以在项目根目录运行以下 PowerShell 命令，密码和管理员令牌保存在当前终端环境中。

```powershell
$env:AUTOHUB_DB_PASSWORD = [guid]::NewGuid().ToString('N')
$env:AUTOHUB_ADMIN_TOKEN = [guid]::NewGuid().ToString('N')
$env:AUTOHUB_DATABASE_URL = "postgres://autohub:$env:AUTOHUB_DB_PASSWORD@127.0.0.1:5432/autohub?sslmode=disable"
docker compose up -d postgres
Push-Location ui-prototype
npm ci
npm run build:app
Pop-Location
$env:AUTOHUB_WEB_DIR = Join-Path (Get-Location) 'ui-prototype/dist-app'
Push-Location server
$env:AUTOHUB_SIGNING_SEED = go run . keygen
$publicKey = go run . public-key
go run .
```

打开 [真实管理台](http://127.0.0.1:8080)，使用当前的 `AUTOHUB_ADMIN_TOKEN`。默认通过 HTTP 监听所有网卡的 8080 端口，可用 `AUTOHUB_ADDR` 指定监听地址。配置 `AUTOHUB_TLS_CERT` 和 `AUTOHUB_TLS_KEY` 可使用 HTTPS。

## 在线编写插件

在「插件中心」选择「在线新建」，填写插件信息，在「任务」为每项任务选择入口节点。节点的「下一步」和「异常」可以拖线或从属性面板选取。图片模板匹配使用「资源」中的 PNG。

「保存草稿」保存流程、画布位置、任务和资源。发布时服务端检查可执行流程和版本号，生成并签名 ZIP。已发布版本可从列表转为节点草稿，修改后提高版本号再发布。「上传插件 ZIP」仍可直接导入现成插件包。

普通节点可以连接多个「下一步」，在节点属性中调整识别顺序。每次执行选择第一个识别命中的分支。把「直接命中」放在最后可作为兜底。

「添加循环」支持固定次数、识别到退出条件以及滑动后列表画面无变化。把循环体的每条正常路径接回「本轮结束」。领取奖励时可选文字「不等于」并填写「领取」，在指定区域内找不到该完整文字时继续「完成」出口。无底部提示的列表可以框选列表区域并绑定滑动节点，连续两轮无明显变化后结束。画面判定需要 Android AutoHub 0.2.6 或更新版本。

在线 Pipeline JSON 可直接修改 `next` 分支顺序。循环参数位于循环节点的 `attach.autohubLoop`，应用 JSON 后会重新生成对应的辅助节点。

需要从桌面启动目标应用时，在任务入口选择「打开应用」并填写 Android 包名。后继识别节点会等待目标画面出现。「多段滑动」可配置多条轨迹，同时开始的轨迹用于多指操作。「停止当前任务」结束当前任务链，批次会继续执行其他已勾选任务。

「文字识别」可填预期文字或 MaaFramework 正则。Android 新版 APK 自带简体中文 OCR 模型。「特征匹配」使用资源中的 PNG。「全部满足」和「任一满足」可内联识别条件或引用画布节点。神经网络分类和检测分别使用「资源」里上传的自包含 ONNX 模型，发布时模型随插件签名打包。插件 ZIP 上限为 64 MiB，解压总量上限为 128 MiB，单个 ONNX 上限为 48 MiB。

点击、长按、滑动和识别区域可以通过节点属性的截图按钮回填。选空闲的联网设备抓取当前画面，或上传手机原始截图。固定像素沿用短边 720 的坐标系。屏幕百分比以整张截图为基准。识别框百分比须选择参照节点，并在预览上框出它预期命中的位置。百分比插件和在线截图需要 Android AutoHub 0.2.5 或更新版本。

## Android 和测试插件

需要 JDK 17+、Gradle 8.14、Android SDK 35 和 ARM64 Android 13+ 设备。将服务端 `public-key` 的输出作为调试 APK 的 `autohubPublicKey` 构建属性，签名私钥仅保留在服务端。

```powershell
& ./scripts/setup-maa.ps1
& ./scripts/package-fixtures.ps1
gradle -p android :app:assembleDebug :fixture:assembleDebug "-PautohubPublicKey=$publicKey"
adb install -r android/fixture/build/outputs/apk/debug/fixture-debug.apk
adb install -r android/app/build/outputs/apk/debug/app-debug.apk
adb reverse tcp:8080 tcp:8080
```

在 Web「设备管理」生成 6 位一次性配对码。Android「设置」支持 HTTP 和 HTTPS，地址也可直接填写 `192.168.1.10:8080` 这样的主机和端口，省略协议时使用 HTTP。通过 USB 端口转发时可填写 `127.0.0.1:8080`。执行任务前，在设备上启动 Shizuku 并授予权限。

在 Web「插件中心」点击「上传插件 ZIP」，选择脚本生成的 ZIP。核对从 `plugin.json` 读取的版本和任务，确认发布，再分别安装到设备。然后在任务管理新增两条实例，按显示顺序勾选并启动。测试应用中红色「巡检」和蓝色「校验」的计数应分别增加。Android 的本机任务页也能勾选并启动同一批任务。计划触发时间由 Android 系统调度决定。

测试资源和运行器使用独立的 AutoHub 测试应用。构建前运行 `scripts/setup-maa.ps1`，脚本拉取并校验 [MaaFramework v5.15.0](https://github.com/MaaXYZ/MaaFramework/releases/tag/v5.15.0) 与 [MaaCommonAssets 简体中文 PP-OCRv5 模型](https://github.com/MaaXYZ/MaaCommonAssets/tree/dabcd4681ac990dc4361de26416d986abd80e4aa/OCR/ppocr_v5/zh_cn)。使用新增识别的插件前先升级 Android APK。

## 验证

- `go test ./...` 检查插件包和版本规则。设置 `AUTOHUB_TEST_DATABASE_URL` 为独立测试数据库的连接串后，同时跑真实 PostgreSQL、HTTP、WebSocket、批次顺序和事件去重的集成测试。
- `npm run typecheck` 和 `npm run build:app` 检查和构建真实 Web 入口。
- 真机验收分三步：Web 启动两项任务并核对测试应用计数，停止批次检查后续任务是否跳过，断开连接从 Android 运行并在重连后核对 Web 日志是否只补传一次。

## 镜像与 fnOS 应用包

`.github/workflows/build.yml` 三个 job 串起来出制品：

1. `docker`：构建 `linux/amd64` 镜像并推送到 `ccr.ccs.tencentyun.com/nanxun111/autohub`，标签为版本号、`sha-<commit>`，主干和 tag 额外打 `latest`。需要仓库 secrets `CCC_USERNAME`、`CCC_PASSWORD`。
2. `fpk`：从刚推送的镜像里取出二进制与管理台，配上包内自带的 PostgreSQL 17，在 `debian:12` 里把打好的包按安装布局展开，跑一遍「安装 → 启动 → 改端口 → 改密码 → 停止」（含 `/healthz`），通过后才产出 `autohub_<version>_x86.fpk`。
3. `release`：仅 tag 触发，把 fpk 与 sha256 附到 GitHub Release。

fnOS 包是**原生**的：直接运行 Go 二进制，不依赖 Docker，也不用 fnOS 系统自带的 PostgreSQL——数据库是包内的一份 PG 17，数据目录在应用自己的 `@appdata`，只监听私有 unix socket。安装时可在向导里设置管理台端口和管理员密码，装好后在「应用设置」里可以改端口或重设密码（留空表示保持不变）。

版本号取自 tag：

```sh
git tag v0.2.0
git push origin v0.2.0
```

也可以在 Actions 页面手动 Run workflow 并填写版本号，此时只出镜像和 fpk，不发版。

单独用镜像启动：

```sh
docker run -d --name autohub -p 18080:8080 \
  -e AUTOHUB_DATABASE_URL='postgres://autohub:<密码>@127.0.0.1:5432/autohub?sslmode=disable' \
  -e AUTOHUB_ADMIN_TOKEN='<至少 24 位>' \
  -e AUTOHUB_SIGNING_SEED='<在 server 目录执行 go run . keygen>' \
  ccr.ccs.tencentyun.com/nanxun111/autohub:latest
```

fnOS 包的目录结构、端口和数据位置见 `packaging/fnos/README.md`。
