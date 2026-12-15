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

管理台在前台点击、键入、触摸或滚动时续期登录 Cookie，每个标签页最多每 5 分钟续期一次，有效期从续期时重新计算 8 小时。仅后台轮询不会续期。登录过期时，请在当前页面重新登录并重试未完成的操作。未保存的编辑内容仅保留在当前页面，刷新或关闭页面会丢失。

## 管理已配对设备

在「设备管理」或「运行总览」的设备行点击「编辑」修改管理端名称。更名不会改变设备 ID、配对凭据或任务关联。

「删除并解绑」会使旧凭据失效、取消未下发的命令并隐藏关联任务，历史记录和手机本地数据保留。在线设备有未结束任务时请先停止任务。离线删除无法停止手机上正在执行的操作，服务端会将未结束的记录标为失败。新版 Android 收到解绑响应后可重新输入配对码，重新绑定会产生新的设备 ID。

## 插件分发和设备安装

插件中心按全局插件展示草稿、已发布版本和安装设备数量。点击「分发」可勾选多台在线设备，已是最新版本的设备会自动跳过。设备管理中点击「插件」可安装、更新或卸载单台设备上的插件。卸载需要新版 Android，若有依赖任务或本地计划，请先解除引用。

任务管理在选定设备后可以直接选择已发布的插件任务。保存时如果缺少相应版本，管理台先请求安装，再等手机上报已安装版本。超过 60 秒未确认时不会提交任务，请先查看设备提示，安装请求本身可能仍在执行。

删除全局插件会移除草稿、资源和全部发布版本，保留运行记录。仍在安装、被任务引用或已安装到已配对设备的插件不可删除。

## 在线编写插件

在「插件中心」选择「在线新建」，填写插件信息，在「任务」为每项任务选择入口节点。节点的「下一步」和「异常」可以拖线或从属性面板选取。图片模板匹配和特征匹配可以选用「资源」中的 PNG，也可以点击「从实机截取模板」。先填好插件标识和名称，选择在线空闲设备获取截图，再拖框裁剪。裁出的 PNG 按短边 720 的识别坐标系保存并自动选中，最后保存草稿以保留节点引用。

编辑器独占窗口。左侧工具栏可打开插件信息、任务或资源，点击节点打开属性，拖动属性面板左边缘可调整宽度。点击画布空白处收起面板，双击空白处新增节点。在画布上按 Tab 切换专注模式，按住空格拖动平移。顶部可切换画布与 JSON。

右键点击画布、节点或连线可查看操作。按 N 新增节点，F 适应画布，Esc 取消选择，Delete 删除已选节点或断开连线。Ctrl+C/V 复制粘贴，Ctrl+D 创建副本（不复制连线），Ctrl+Z 撤销，Ctrl+Shift+Z 重做，Ctrl+S 保存。macOS 可使用 Command。首次保存、资源变更或应用 JSON 后会清空画布撤销记录。

画布左侧的「节点库」支持搜索、点击添加和拖放。可以选用「识字并点击」等组合节点，也可以把识别和动作拆开。点击和长按的属性可直接引用上游识别框中心。引用时请选择与实际设备一致的横竖屏方向。

### 控件检查器

在「Android 控件」中抓取实机画面，点选截图或控件树。属性和 XPath 同时生效。文本默认为精确匹配，可改为包含、开头、结尾或正则。其他非空属性精确匹配。复杂 XPath 保留原文，简单属性条件可直接编辑。正则由浏览器与 Android 分别执行，两端的方言有差异。

- 控件节点使用 `node`，例如 `//node[@text='每日签到']/../node[@text='领取']`。状态属性有 `clickable`、`enabled`、`selected`、`checked`。系统跳过的祖先使用无内容的 `group` 保留层级，密码子树不采集。原生同级位置 `@index` 从 0 开始，XPath 和匹配策略序号从 1 开始。
- 默认要求唯一命中。可选第一个、最后一个、指定序号、全部匹配、仅判断存在。仅判断存在配合空操作使用。预览针对当前快照，执行时还会应用识别区域限制。
- 全部匹配适用于使用识别位置的点击和长按。静态快照依次使用原位置。动态匹配每次重查并选择首项，可能纳入新目标。锁定目标要求初始属性唯一，属性改变或无法唯一定位会停止。默认最多 50 次，间隔 500 毫秒，总超时 60 秒。
- 高级条件需要支持 V2 的服务端和 Android 客户端。自绘画面可改用模板或 OCR。

### 工作流调试

先发布并安装目标版本，在「任务管理」为设备创建任务。编辑器中展开节点的「调试与断点」，选择已安装任务，可在识别前、动作前和动作后设置断点。断点在本次编辑器会话内维护，启动时下发。调试使用手机上已安装的版本，未发布的草稿不参与运行。

1. 「单独执行」隔离普通节点的后续和异常连线，只补跑坐标锚点及识别区域引用的上游识别。补跑失败可调整页面后重试或停止。循环控制节点使用「调试流程」。
2. 「调试流程」从任务入口开始。控制台可查看阶段、日志、实机画面，使用单步、继续、暂停、运行到指定节点 ID 或停止。识别前停点可能已取得本帧截图，暂停可能计入引擎的等待时间。动作前暂停后继续使用原位置，页面滚动可能导致误触。
3. 批量节点逐目标暂停。「执行剩余目标」只跳过当前批次的断点，批次结束后暂停。任务结束或停止后清除本次调试状态。
4. Android 设置中的悬浮控制栏可选。授予显示在其他应用上层的权限后返回开启，提供状态、暂停、继续、单步及停止。悬浮栏可能遮挡目标，遇到遮挡可关闭悬浮栏并通过 Web 调试。

「保存草稿」保存流程、画布位置、任务和资源。发布时服务端检查可执行流程和版本号，生成并签名 ZIP。已发布版本可从列表转为节点草稿，修改后提高版本号再发布。「上传插件 ZIP」仍可直接导入现成插件包。

普通节点可以连接多个「下一步」，在节点属性中调整识别顺序。每次执行选择第一个识别命中的分支。把「直接命中」放在最后可作为兜底。

「添加循环」支持固定次数、识别到退出条件以及滑动后列表画面无变化。把循环体的每条正常路径接回「本轮结束」。领取奖励时可选文字「不等于」并填写「领取」，在指定区域内找不到该完整文字时继续「完成」出口。无底部提示的列表可以框选列表区域并绑定滑动节点，连续两轮无明显变化后结束。画面判定需要 Android AutoHub 0.2.6 或更新版本。

在线 Pipeline JSON 可直接修改 `next` 分支顺序。循环参数位于循环节点的 `attach.autohubLoop`，应用 JSON 后会重新生成对应的辅助节点。

节点库按动作、识别、组合和流程分组，可搜索节点名称或类型，点击添加或拖到画布指定位置。

画布工具栏提供「自动整理」和「网格吸附」。自动整理按连线从左到右排列，可用 Ctrl+Z 撤销。按住 Shift 在空白处拖动框选，拖动选区可批量移动，也可在上方对齐或均匀分布。循环请先连接「循环体」，再将末尾节点的「下一步」接回所属循环的「本轮结束」。断开循环体时，失去归属的回线会一起移除。

在「打开应用」或「关闭应用」的节点属性中，点击「从设备选择应用」，选择在线设备，按名称或包名搜索，核对图标后点击应用即可填入包名。列表仅包含设备当前用户可从桌面启动的应用，最多显示 500 个，服务端不保存清单。此功能需要同步更新 Web、服务端和 Android 客户端。也可以手动填写包名。

在任务入口使用「打开应用」时，后继识别节点会等待目标画面出现。「多段滑动」可配置多条轨迹，同时开始的轨迹用于多指操作。「停止当前任务」结束当前任务链，批次会继续执行其他已勾选任务。

「文字识别」可填预期文字或 MaaFramework 正则。Android 新版 APK 自带简体中文 OCR 模型。「特征匹配」使用资源中的 PNG。「全部满足」和「任一满足」可内联识别条件或引用画布节点。神经网络分类和检测分别使用「资源」里上传的自包含 ONNX 模型，发布时模型随插件签名打包。插件 ZIP 上限为 64 MiB，解压总量上限为 128 MiB，单个 ONNX 上限为 48 MiB。

点击、长按、滑动和识别区域可以通过节点属性的截图按钮回填。选空闲的联网设备抓取当前画面，或上传手机原始截图。固定像素沿用短边 720 的坐标系。屏幕百分比以整张截图为基准。识别框百分比须选择参照节点，并在预览上框出它预期命中的位置。百分比插件和在线截图需要 Android AutoHub 0.2.5 或更新版本。

## 实机画面和人工处理

Android AutoHub 0.2.7 起，在「设备管理」或「执行详情」打开「实机画面」，可查看空闲或运行中的设备，每秒约 1–2 帧。关闭窗口会停止采集。预览需要已授权的 Shizuku 或 Root 执行服务，遵循系统和应用的截图限制；流程编辑器里的原尺寸截图不变。

- **等待人工处理**：在插件节点设置「手动操作后确认」或「人工提交验证码」。只在等待期间可通过 Web 点击、滑动和向当前焦点输入文字；也可直接在设备上处理，再确认继续。验证码为 1–32 位英文字母或数字，会原样输入已聚焦的框，不会自动识别或提交；让下一节点处理确认按钮和登录结果。等待超时走节点的异常出口，停止批次会撤销等待。
- **推送登录二维码**：选择通知接收端，可限制二维码的搜索区域。多码或未识别到时走异常出口；推送仅附二维码 PNG，不包含整屏或解码文本。可等待用户确认，也可在 AutoHub 接受通知后立即走下一节点。Web 预览也支持自行识别或框选放大二维码。
- **通知接收端**：先在管理台创建接收端，再在编辑器选用。接收端名称可修改；删除后，旧插件仍可在管理台处理，但不会送达该接收端。凭证只在创建和轮换时显示。Android 旧版本可以使用原有插件，但不能安装含人工处理或二维码推送节点的新插件。

### 外部接收端协议

**WebSocket**：客户端主动连接 AutoHub 的 `/api/v1/notifications/{receiverId}/socket`，用 `Authorization: Bearer <接收端令牌>` 请求头握手（使用支持自定义握手头的客户端）。无需接收端有公网 IP，但客户端必须能通过局域网、VPN 或 HTTPS 反代访问 AutoHub。公网部署请用 `wss://` 或 HTTPS，反代须转发 WebSocket Upgrade，并保留客户端请求的 Host。客户端应处理 ping/pong；断线可重连，AutoHub 会补发仍有效且未处理的通知，请按 `eventId` 去重。每个接收端同时保留一个连接。

**HTTP Webhook**：AutoHub 向配置地址 POST JSON，收到 2xx 视为已送达；失败会在有效期内重试，最多 3 次，不跟随重定向。`X-AutoHub-Timestamp` 为 Unix 秒，`X-AutoHub-Signature` 格式为 `sha256=<十六进制 HMAC>`。将管理台生成的密钥从十六进制解码，计算 `HMAC-SHA256(timestamp + 换行 + 原始请求体)`；接收端应同时校验时间戳及 `eventId`，避免重复处理。默认仅允许公网 HTTPS。局域网接收端需由部署者通过 `AUTOHUB_WEBHOOK_LAN_ALLOW` 显式放行，例如 `192.168.1.20:8081,nas.example.lan:443`（逗号分隔）；明文 HTTP 仅在该放行地址确实解析至私有 IP 时可用。环回、链路本地地址等不可用。fnOS 应用可在 `etc/webhook-lan-allow.txt` 的第一行配置同样的名单，然后重启应用。

两种传输使用相同 JSON：`eventId`、type（`intervention.requested / qr.available`）、deviceId、runId、prompt、mode、expiresAt。二维码事件附 `imagePngBase64`；需要回复的事件附 `callbackPath`、`callbackToken`。收到通知后，用 AutoHub 的服务根地址拼接 `callbackPath`，POST 以下 JSON，并传 `Authorization: Bearer <本次回调令牌>`：

- 文字验证码：`{ "action": "code", "code": "A01234" }`
- 处理后继续：`{ "action": "continue" }`

外部回调按通知 `mode` 选择：`code` 只接受验证码，`manual` 只接受确认；无需等待的 `notify` 不提供回调。HTTP 202 表示 AutoHub 已接受，设备确认后才显示「已处理」；409 表示已经提交或正在处理，410 表示已取消或过期。验证码、二维码图片及回调令牌不写入数据库或运行日志，AutoHub 重启后不会恢复旧等待或重发旧通知。请勿在接收端或反代记录这些请求的正文及授权头。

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

在 Web「设备管理」生成 6 位一次性配对码。Android「设置」支持 HTTP 和 HTTPS，地址也可直接填写 `192.168.1.10:8080` 这样的主机和端口，省略协议时使用 HTTP。通过 USB 端口转发时可填写 `127.0.0.1:8080`。执行任务前，在 Android 首页「控制器与权限」选择执行方式并检查授权状态。

- **Shizuku（默认）**：先启动 Shizuku，点击「申请 Shizuku 授权」。首页会显示服务是否启动、是否已授权。
- **Root**：仅适用于已经 Root 的设备。选择 Root 后点击「申请 Root 授权」，在设备的 Root 管理器中确认。仅任务执行、截图和控件读取等操作由独立的 Root 服务处理。切换方式前请停止任务。请只连接可信的服务端，推荐使用 HTTPS。
- **开机自启与连接保活**：完成设备绑定并成功授权 Root 后可手动开启。重启并首次解锁后，应用尝试恢复执行服务和设备连接，网络断开后自动重连。允许通知以便从通知栏断开连接并关闭自启。切回 Shizuku 也会关闭自启。若设备要求每次确认 Root，仍需手动授权。强行停止应用、厂商后台限制或禁用系统自启动可能阻止恢复。中断的任务不会自动重放。

在 Web「插件中心」点击「上传插件 ZIP」，选择脚本生成的 ZIP。核对从 `plugin.json` 读取的版本和任务，确认发布，再分别安装到设备。然后在任务管理新增两条实例，按显示顺序勾选并启动。测试应用中红色「巡检」和蓝色「校验」的计数应分别增加。Android 的本机任务页也能勾选并启动同一批任务。计划触发时间由 Android 系统调度决定。

测试资源和运行器使用独立的 AutoHub 测试应用。构建前运行 `scripts/setup-maa.ps1`，脚本拉取并校验 [MaaFramework v5.15.0](https://github.com/MaaXYZ/MaaFramework/releases/tag/v5.15.0) 与 [MaaCommonAssets 简体中文 PP-OCRv5 模型](https://github.com/MaaXYZ/MaaCommonAssets/tree/dabcd4681ac990dc4361de26416d986abd80e4aa/OCR/ppocr_v5/zh_cn)。使用新增识别的插件前先升级 Android APK。

## 验证

- `go test ./...` 检查插件包和版本规则。设置 `AUTOHUB_TEST_DATABASE_URL` 为独立测试数据库的连接串后，同时跑真实 PostgreSQL、HTTP、WebSocket、批次顺序和事件去重的集成测试。
- `npm run typecheck` 和 `npm run build:app` 检查和构建真实 Web 入口。
- 真机验收分三步：Web 启动两项任务并核对测试应用计数，停止批次检查后续任务是否跳过，断开连接从 Android 运行并在重连后核对 Web 日志是否只补传一次。

## 镜像、fnOS 应用包与 Android APK

`.github/workflows/build.yml` 在推送到 main、推送 v* 标签或手动运行时构建以下制品。

1. `docker`：构建 `linux/amd64` 镜像并推送到 `ccr.ccs.tencentyun.com/nanxun111/autohub`，标签为版本号、`sha-<commit>`，主干和 tag 额外打 `latest`。需要仓库 secrets `CCC_USERNAME`、`CCC_PASSWORD`。
2. `fpk`：从刚推送的镜像里取出二进制与管理台，配上包内自带的 PostgreSQL 17，在 `debian:12` 里把打好的包按安装布局展开，跑一遍「安装 → 启动 → 改端口 → 改密码 → 停止」（含 `/healthz`），通过后才产出 `autohub_<version>_x86.fpk`。
3. `apk` 在 Windows 上独立构建 ARM64 调试包。可在 Actions 的 `android-apk-<version>` 制品中下载 APK 和 SHA-256 校验文件。应用版本名使用构建版本，版本码使用工作流运行编号。
4. `release` 在标签构建成功后将 FPK、APK 和各自的校验文件附到 GitHub Release。

要在 APK 中安装插件，请在 GitHub 仓库 Settings → Secrets and variables → Actions 的 Repository variables 或 Repository secrets 中将 `AUTOHUB_PUBLIC_KEY` 设为目标服务端的 `public-key` 输出，再运行构建。只填写公钥，签名私钥留在服务端。两处均设置时优先读取非空变量。公钥缺失或格式错误时，CI 会停止 APK 构建。即使使用 Secrets，公钥也会写入 APK。调试包使用运行器生成的调试证书，不同构建之间可能无法覆盖安装。

fnOS 包是**原生**的：直接运行 Go 二进制，不依赖 Docker，也不用 fnOS 系统自带的 PostgreSQL——数据库是包内的一份 PG 17，数据目录在应用自己的 `@appdata`，只监听私有 unix socket。安装时可在向导里设置管理台端口和管理员密码，装好后在「应用设置」里可以改端口或重设密码（留空表示保持不变）。

版本号取自 tag：

```sh
git tag v0.2.0
git push origin v0.2.0
```

也可以在 Actions 页面手动 Run workflow 并填写版本号，选择 main 分支时会生成镜像、FPK 和 APK，不发版。

单独用镜像启动：

```sh
docker run -d --name autohub -p 18080:8080 \
  -e AUTOHUB_DATABASE_URL='postgres://autohub:<密码>@127.0.0.1:5432/autohub?sslmode=disable' \
  -e AUTOHUB_ADMIN_TOKEN='<至少 6 位>' \
  -e AUTOHUB_SIGNING_SEED='<在 server 目录执行 go run . keygen>' \
  ccr.ccs.tencentyun.com/nanxun111/autohub:latest
```

fnOS 包的目录结构、端口和数据位置见 `packaging/fnos/README.md`。
