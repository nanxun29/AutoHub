# AutoHub B 组并行开发交付与验证记录

## 1. 基线与交付概要

- **独立分支**：`codex/handoff-b`（独立工作区 `/home/antigravity/nanxun29/AutoHub-B`）
- **本地交接快照基线 (`$base`)**：`5f3646f021fd92a4f1316dd6c4e48057515328be`（基于远端 `85477848a5a5cecf7eba9df31a134f0e41cfc228` 应用 `AutoHub-B-baseline.patch`，不纳入交付补丁）
- **功能提交批次**：
  1. `feat(server): add read-only dashboard success-rate, diagnostics center, and performance APIs (C12, O06, O10)`（仅新增 `dashboard_stats*.go`、`diagnostics_center*.go` 及 `server/main.go` 2 行最小路由注册接线）
  2. `feat(web): add P/V/W/X/F design system, terminology, icons, empty/error states, and feedback store`
  3. `feat(web): integrate Q/R/S/C/O/Y/Z console dashboard, diagnostics, task/log tools, AI settings, and responsive views`
  4. **跨组最小接线提交**：`feat(web): wire Z07-Z10 responsive shell for WorkflowEditor and AIAssistModal`（仅涉及自适应外壳、全屏属性/AI 抽屉与 `visualViewport` 软键盘 CSS 变量，未改动草稿保存、图结构、聊天流、权限或设备协议）
  5. `docs: record handoff-b implementation and verification results`
  6. `test(server): add PostgreSQL HTTP integration tests and fix live UI findings`（补充真实 PostgreSQL 集成测试，并修复实服验证中发现的定时计划 `deviceIds` 数组兼容、S15 单页过滤计数/重置条、390px 长设备名溢出与页头标题截断、任务页重复选中提示条及诊断表 R15 实机画面能力限制）
- **导出补丁目录**：`/home/antigravity/nanxun29/AutoHub-B-delivery`（由 `git format-patch --output-directory ../AutoHub-B-delivery "$base..HEAD"` 生成）

## 2. 自动化测试与实服验证记录

| 检查项 | 执行命令 / 环境 | 结果 | 说明 |
| --- | --- | --- | --- |
| 前端单元测试（模拟/纯逻辑） | `cd ui-prototype && node --test tests/*.mjs tests/*.cjs` | 通过（23/23） | 覆盖原有 7 组测试 + 新增 `consoleFoundation.test.mjs`、`consoleNavAndLogs.test.mjs` |
| TypeScript 类型检查 | `cd ui-prototype && npm run typecheck` | 通过（0 错误） | 完整通过 `max setup && tsc --noEmit` |
| 生产管理台构建 | `cd ui-prototype && npm run build:app` | 通过 | `dist-app` 打包成功，无 esbuild 冲突 |
| Go 静态检查 | `cd server && go vet ./...` | 通过（0 警告） | 覆盖新增 `dashboard_stats.go`、`diagnostics_center.go` |
| Go 全量测试（含独立临时 PostgreSQL 16） | `AUTOHUB_TEST_DATABASE_URL="postgres://...@127.0.0.1:55432/autohub_test?sslmode=disable" go test -count=1 ./...` | 全部通过（9.3s） | 含新增真实数据库 HTTP 集成测试 `TestDashboardSuccessRateDatabaseIntegration`（验证 401 鉴权、30+ 条跨页全量聚合、周期/设备/插件过滤）与 `TestDiagnosticsAndPerformanceDatabaseIntegration`（验证诊断脱敏、耗时与首事件延迟统计、缺失指标不可用标记及 3 秒节流缓存）及仓库全部原有 PostgreSQL 集成测试 |
| 真实 Go 服务 + Playwright 浏览器全链路 E2E | 独立临时 PostgreSQL 16 + 编译后 Go 服务端 + `dist-app` 生产前端 | 18/18 项全部通过（0 页面错误，0 横向溢出） | 实测覆盖：空态登录与新手引导（R14）、配对码生成与倒计时（R12）、总览异常优先/C12成功率/定时计划/设备状态/自定义布局与撤销（R01-R15, X08）、Ctrl+K 命令面板/收藏/术语表（Q12, V01）、诊断中心脱敏与性能监控（C12, O06, O10）、任务页跨设备清空勾选与敏感参数掩码预览（S05, S06, S08）、35 条跨页执行记录与 320 条大日志分页/错误过滤/重置/脱敏/批量停止范围确认（S10, S13, S15, S16, S18）、AI 设置分组/预设保护/显式清空密钥不回显/默认模型/离开保护（Y06-Y12）、浅色与深色主题（P11, P12）、1440×900 桌面、1024×768 平板横屏（Z12）、390×844 手机卡片/筛选抽屉/底部固定条/窄屏编辑器分步切换/全屏属性/全屏 AI 抽屉（Z02, Z03, Z05, Z07, Z08, Z09）、720×450 200% 缩放（Z15） |
| 剩余需真机联调项 | 需连接真实 Android 设备 | 待真机联调 | 真实 WebSocket 实机画面帧流、人工接管手势回传、移动设备原生软键盘实际弹起/收起高度及真实 AI 服务商外网连通测试需在带真机环境联调复测 |

## 3. 跨组接线清单（供 A 组合并参考）

1. **`server/main.go`**（2 行最小接线）：在 `admin` 路由组末尾调用 `s.registerDashboardRoutes(admin)` 和 `s.registerDiagnosticsRoutes(admin)`，沿用原有管理员鉴权中间件，新增只读接口：
   - `GET /api/v1/dashboard/success-rate?period=7d&device=&plugin=`
   - `GET /api/v1/diagnostics/overview?device=`
   - `GET /api/v1/diagnostics/performance?period=24h&device=`
2. **`ui-prototype/src/pages/WorkflowEditor.tsx` & `WorkflowEditor.css`**（Z07、Z08、Z12 独立小提交）：
   - 仅新增 `nodeFullscreen` 状态、`#workflow-node-panel` 全屏属性切换按钮（`.workflow-node-fullscreen`）以及窄屏底部切换条（`.workflow-narrow-bar`：画布 / 工具 / 属性）。
   - 关闭全屏属性或切换窄屏步骤均不卸载 ReactFlow 画布，不修改草稿保存与图结构逻辑。
3. **`ui-prototype/src/pages/AIAssistModal.tsx` & `AIAssistModal.css`**（Z09、Z10 独立小提交）：
   - 引入 `useResponsiveAIDrawer()`（来自 `src/pages/console/useSoftKeyboard.ts`），将窄屏宽度切换为 `100vw`（`.ai-drawer-fullscreen`）并将 `visualViewport` 软键盘高度写入 `--ai-kb-inset` CSS 变量，确保输入区与发送按钮不被软键盘遮挡。
   - 不改动聊天流、附件、任务状态与权限逻辑。

## 4. 逐项交付与验收清单（共 106 项）

### P 组 · 设计规范（14 项）

| 编号 | 原始范围 | 修改路径 | 验收方法 | 结果 | 证据与剩余限制 |
| --- | --- | --- | --- | --- | --- |
| P01 | 设计变量 | `ui-prototype/src/pages/console/console.css`, `Workspace.css` | 统一 CSS 变量并移除 `Workspace.css` 硬编码色值 | 已实现 | `npm run build:app` 通过 |
| P02 | 主题色 | `ui-prototype/config/defaultSettings.ts`, `Workspace.tsx`, `console.css` | 沿用 Ant Design `ConfigProvider` 主题色与焦点态 | 已实现 | 浅色 `#176953`、深色 `#69c9aa` |
| P03 | 字体 | `console.css` | 建立页面副标题、区块标题、正文、辅助元信息、代码字号层级与 `tabular-nums` | 已实现 | `.hub-page-subtitle` / `.hub-section-title` / `.hub-meta-text` / `.hub-code-block` |
| P04 | 间距 | `console.css`, `Workspace.tsx` | 表单、列表、卡片统一间距变量并联动 `data-density="compact\|standard"` | 已实现 | 设置页与顶栏菜单均可切换紧凑模式 |
| P05 | 边框阴影 | `console.css` | 普通容器去重阴影，浮层（Modal/Drawer/Popover/Dropdown）统一 `--hub-shadow-float` | 已实现 | 嵌套卡片降级为 `--hub-border-subtle` |
| P06 | 卡片层级 | `Workspace.tsx`, `OverviewDashboard.tsx`, `DiagnosticsCenter.tsx` | 减少嵌套卡片，每页保持单一清晰主操作区 | 已实现 | PageContainer `extra` + 顶部工具条分工清晰 |
| P07 | 按钮 | `console/feedback.tsx` (`useSubmitGuard`), `Workspace.tsx`, `AISettings.tsx` | 统一主次/危险/禁用/加载态并防重复提交 | 已实现 | 任务派发、保存配置与测试均带并发防重 |
| P08 | 标题 | `Workspace.tsx`, `console.css` | 统一页面标题、副标题、区块标题与操作区对齐 | 已实现 | `PageContainer` + `.hub-section-header` |
| P09 | 表格 | `Workspace.tsx`, `AISettings.tsx`, `DiagnosticsCenter.tsx`, `console.css` | 统一行高、空态 (`HubEmptyState`)、分页、溢出折行与操作列 | 已实现 | `.hub-long-text` 与统一空态接入 |
| P10 | 状态标签 | `console/icons.tsx` (`StatusTag`), `console/terminology.ts` | 设备、任务、日志共用 `StatusTag`，未知状态兜底 | 已实现并单测 | `consoleFoundation.test.mjs` 通过 |
| P11 | 浅色对比 | `console.css` | 浅色主题正文、辅助色、边框与选中态使用高对比色阶 | 已实现 | 待真机与桌面浏览器实拍复测 |
| P12 | 深色适配 | `console.css`, `Workspace.tsx` | `data-theme="dark"` 覆盖背景、浮层、代码、错误块与禁用态 | 已实现 | 与 Ant Design `theme.darkAlgorithm` 联动 |
| P14 | 骨架屏 | `console/feedback.tsx` (`WorkspaceSkeleton`), `Workspace.tsx` | 首次加载按仪表盘结构占位，刷新时不清空已有 `data` | 已实现 | 保留旧数据并静默/非破坏刷新 |
| P15 | 产品标识 | `config/defaultSettings.ts`, `console/icons.tsx` (`BrandLogo`), `Workspace.tsx` | 统一 `AutoHub` 名称、SVG 图标与 `document.title` | 已实现 | 替换默认 `Ant Design Pro` 占位配置 |

### V 组 · 文案与术语（14 项）

| 编号 | 原始范围 | 修改路径 | 验收方法 | 结果 | 证据与剩余限制 |
| --- | --- | --- | --- | --- | --- |
| V01 | 术语表 | `console/terminology.ts`, `console/feedback.tsx` (`GlossaryModal`), `Workspace.tsx` | 可检索术语表接入顶栏、命令面板与系统设置 | 已实现并单测 | `consoleFoundation.test.mjs` 覆盖搜索 |
| V02 | 操作动词 | `console/terminology.ts`, `Workspace.tsx`, `AISettings.tsx` | 统一保存、发布、安装、执行、停止、取消、强停动词 | 已实现 | `VERBS` 常量集中维护 |
| V03 | 设备术语 | `console/terminology.ts`, `DeviceHealth.tsx`, `Workspace.tsx` | 统一设备、手机端、实机画面、配对用语 | 已实现 | `DOMAIN_NAMES` 统一口径 |
| V04 | 状态文案 | `console/terminology.ts`, `console/icons.tsx` | 区分未发送、已发送/待确认、排队中、执行中、停止请求中、超时、待核实/未知 | 已实现并单测 | `RUN_STATUS_MAP` + `consoleFoundation.test.mjs` |
| V05 | AI名称 | `console/terminology.ts`, `AISettings.tsx` | 统一 AI 流程助手、AI 模型、服务商名称 | 已实现 | 表单与提示文案统一 |
| V06 | 单位格式 | `console/terminology.ts`, `DeviceHealth.tsx`, `DiagnosticsCenter.tsx` | 统一时间/容量/百分比/次数格式，`0` 与 `未知` 明确区分 | 已实现并单测 | `formatDuration`/`formatBytes`/`formatPercent`/`formatCount` 单测通过 |
| V07 | 标点 | `Workspace.tsx`, `AISettings.tsx`, `console/*` | 统一中英文空格、中文全角标点与按钮文案 | 已实现 | 覆盖全部新增与修改页面 |
| V08 | 移除方位 | `Workspace.tsx`, `OverviewDashboard.tsx`, `TaskRunHelpers.tsx` | 引导使用具体控件名（如「设备管理」「配对设备」）替代方位词 | 已实现 | 无依赖左右上下的引导文案 |
| V09 | 技术解释 | `console/feedback.tsx` (`InlineHelp`), `Workspace.tsx`, `AISettings.tsx` | `Pipeline 入口`、`Base URL`、`max_tokens`、`分行执行` 附短解释与可复制标识 | 已实现 | `InlineHelp` 气泡可点击/悬停展开 |
| V10 | 错误建议 | `console/terminology.ts` (`classifyErrorAdvice`), `console/feedback.tsx` | 错误面板包含原因、影响与可执行恢复步骤 | 已实现并单测 | `consoleFoundation.test.mjs` 通过 |
| V11 | 确认文案 | `console/terminology.ts` (`buildConfirmCopy`), `Workspace.tsx`, `AISettings.tsx` | 确认框写清动作对象、数量及不可逆后果 | 已实现并单测 | 删除、解除配对、批量删除均已接入 |
| V12 | 发送与完成 | `Workspace.tsx`, `TaskRunHelpers.tsx`, `console/terminology.ts` | 明确区分「已发送执行/停止请求，等待设备确认」与「已完成」 | 已实现 | 提交 toast 与状态标签不再误报完成 |
| V13 | 占位符 | `Workspace.tsx`, `AISettings.tsx` | 占位符均为合法示例且不替代字段标题 | 已实现 | 覆盖登录、插件、任务与 AI 设置表单 |
| V14 | 空态文案 | `console/terminology.ts`, `console/feedback.tsx` (`HubEmptyState`) | 区分首次使用、无记录、无匹配、无权限、离线、请求失败 | 已实现 | 全部管理台列表与详情统一接入 |

### W 组 · 图标及无障碍（10 项）

| 编号 | 原始范围 | 修改路径 | 验收方法 | 结果 | 证据与剩余限制 |
| --- | --- | --- | --- | --- | --- |
| W01 | 图标映射 | `console/icons.tsx`, `Workspace.tsx`, `AISettings.tsx` | 共享 `ACTION_ICONS` / `NAV_ICONS` 接入实际页面 | 已实现 | 集中映射便于跨页一致 |
| W02 | 尺寸 | `console/icons.tsx` (`ICON_SIZE`) | 统一按钮、列表、导航与空态图标尺寸层级 | 已实现 | 12/14/16/20/32px 规范 |
| W03 | 热区 | `console.css`, `console/icons.tsx` | 桌面 `>=32px`、触屏 `>=44px` 最小热区，相邻操作保留间距 | 已实现 | `@media (pointer: coarse)` 规则生效 |
| W04 | 提示 | `console/icons.tsx` (`IconActionButton`) | 图标按钮支持 `hover` 与 `focus` 提示并保留可访问标签 | 已实现 | 顶栏命令面板、术语表、收藏按钮已接入 |
| W05 | 可访问名称 | `console/icons.tsx`, `console.css`, `Workspace.tsx` | 纯图标按钮具备 `aria-label` 与 `:focus-visible` 焦点环 | 已实现 | 键盘 Tab 焦点清晰可见 |
| W06 | 关键文字 | `Workspace.tsx`, `AISettings.tsx`, `OverviewDashboard.tsx` | 执行、停止、强停、删除、保存、发布均保留明确文字 | 已实现 | 无纯图标危险/关键按钮 |
| W07 | 状态符号 | `console/icons.tsx` (`renderStatusSymbol`, `StatusTag`) | 成功/进行中/排队/警告/失败/停止/未知均配独立符号 | 已实现 | 不依赖颜色单独传达状态 |
| W08 | 导航图标 | `console/icons.tsx`, `Workspace.tsx` | 全套 Outlined 风格，折叠后悬停/聚焦显示名称 | 已实现 | 联动 Q11 `Tooltip` |
| W09 | 状态色 | `console/icons.tsx`, `console.css` | 统一引用 Ant Design 语义色与 CSS 变量 | 已实现 | 无零散硬编码状态色 |
| W10 | 主题 | `console.css`, `console/icons.tsx` | 浅色、深色与禁用态均继承主题语义色 | 已实现 | 需在真机深浅色视觉巡检复核 |

### X 组 · 提示与反馈（15 项）

| 编号 | 原始范围 | 修改路径 | 验收方法 | 结果 | 证据与剩余限制 |
| --- | --- | --- | --- | --- | --- |
| X01 | 精简成功提示 | `console/feedbackStore.ts` (`shouldShowSuccessToast`), `Workspace.tsx` | 页面已有明显结果时按偏好精简常规成功 toast | 已实现并单测 | `consoleFoundation.test.mjs` 通过 |
| X02 | 合并错误 | `console/feedbackStore.ts` (`mergeAggregatedError`), `console/feedback.tsx` | 同源错误去重并记录最近时间、累计次数与脱敏详情 | 已实现并单测 | `ErrorAggregatorBanner` 接入工作区顶部 |
| X03 | 按需帮助 | `console/feedback.tsx` (`InlineHelp`) | 低频技术解释折叠到字段旁气泡，必填/核心约束保持可见 | 已实现 | 已接入插件、任务与 AI 设置表单 |
| X04 | 反馈分级 | `console/feedback.tsx`, `Workspace.tsx` | 普通反馈用 toast/内联，告警/阻塞用 Alert，危险用确认弹窗 | 已实现 | 分级清晰 |
| X05 | 信息降权 | `console/feedback.tsx` (`MetaText`), `console.css` | 次要元数据降权为辅助字色且保留查看与复制 | 已实现 | 运行 ID、时间戳、参数汇总已接入 |
| X06 | 任务进度 | `console/feedback.tsx` (`LongTaskBanner`), `OverviewDashboard.tsx`, `Workspace.tsx` | 展示进度条、最后更新时间、耗时与允许的停止操作 | 已实现 | 首页与执行详情同步展示 |
| X07 | 临时持续错误 | `console/terminology.ts`, `console/feedbackStore.ts`, `console/feedback.tsx` | 区分临时网络错误（警告可重试）与持续错误 | 已实现并单测 | `classifyErrorAdvice` + `clearTransientErrors` |
| X08 | 撤销 | `console/feedbackStore.ts`, `Workspace.tsx`, `OverviewDashboard.tsx` | 隐藏总览区块、清空最近访问提供 8 秒真实撤销与超时说明 | 已实现并单测 | `createUndoEntry` / `isUndoExpired` 单测通过 |
| X09 | 危险确认 | `console/terminology.ts`, `Workspace.tsx`, `AISettings.tsx` | 删除、清理、解除配对、强停写明范围与不可逆后果 | 已实现 | 全部危险操作统一接入 |
| X10 | 自动清错 | `console/feedbackStore.ts`, `Workspace.tsx` | 切页或后续成功自动清除对应来源旧错，不掩盖持续错误 | 已实现并单测 | `clearErrorsBySource` 已接入 |
| X11 | 字段报错 | `console/feedback.tsx` (`scrollToFirstFormError`), `AISettings.tsx` | 提交校验失败定位首个错误字段并保留用户输入 | 已实现 | AI 模型设置保存路径已接入 |
| X12 | 空态入口 | `console/feedback.tsx` (`HubEmptyState`), `Workspace.tsx` | 空态提供有效下一步，筛选无结果提供「清除筛选条件」 | 已实现 | 设备、插件、任务、日志、诊断页已接入 |
| X13 | 精简介绍 | `console/navigationStore.ts`, `Workspace.tsx` | 精简跨页重复说明，保留单行副标题与术语表帮助入口 | 已实现 | `PageContainer` `subTitle` + 术语表入口 |
| X14 | 通知偏好 | `console/feedbackStore.ts`, `Workspace.tsx` | 系统设置提供通知偏好并持久化，重要故障仍在页面可见 | 已实现并单测 | 存入 `autohub-notification-prefs-v1` |
| X15 | 通知堆叠 | `Workspace.tsx` (`antdMessage.config`), `console/feedbackStore.ts` | 限制并发浮层上限（默认 2，可配 1–5）并按键去重 | 已实现 | 避免遮挡主操作 |

### Q 组 · 导航与返回（7 项）

| 编号 | 原始范围 | 修改路径 | 验收方法 | 结果 | 证据与剩余限制 |
| --- | --- | --- | --- | --- | --- |
| Q01 | 导航分组 | `console/navigationStore.ts`, `Workspace.tsx` | 按「监控与诊断 / 自动化管理 / 系统与集成」分组，保留所有原路径 | 已实现 | `/`, `/devices`, `/plugins`, `/tasks`, `/schedules`, `/logs`, `/notifications`, `/ai`, `/settings` 均不变 |
| Q02 | 页面命名 | `console/navigationStore.ts`, `Workspace.tsx` | 侧栏、页面标题、`document.title` 与命令面板共用 `ROUTE_CATALOG` | 已实现并单测 | `consoleNavAndLogs.test.mjs` 通过 |
| Q08 | 面包屑 | `Workspace.tsx` | 顶部面包屑支持从详情返回列表，保留分组与来源对象 | 已实现 | `.hub-context-bar` 面包屑可逐级返回 |
| Q09 | 返回位置 | `console/navigationStore.ts` (`saveViewSnapshot`/`loadViewSnapshot`), `Workspace.tsx` | 打开/关闭详情或返回列表时恢复筛选、分页与滚动位置 | 已实现并单测 | `sessionStorage` 持久化与恢复单测通过 |
| Q10 | 最近访问 | `console/navigationStore.ts`, `Workspace.tsx` | 最多记录 8 条、可清空（支持撤销），删除对象自动裁剪无死链 | 已实现并单测 | `pruneQuickEntries` 联动 `refresh()` |
| Q11 | 折叠提示 | `Workspace.tsx` | 侧栏菜单项配 `Tooltip`（`hover` + `focus`）与 `aria-label` | 已实现 | 折叠态鼠标悬停和键盘聚焦均可辨认 |
| Q12 | 收藏 | `console/navigationStore.ts`, `Workspace.tsx` | 支持收藏/取消当前页、持久化、命令面板直达与失效清理 | 已实现并单测 | `toggleFavorite` + `pruneQuickEntries` |

### R 组 · 首页和设备（10 项）

| 编号 | 原始范围 | 修改路径 | 验收方法 | 结果 | 证据与剩余限制 |
| --- | --- | --- | --- | --- | --- |
| R01 | 异常优先 | `console/OverviewDashboard.tsx` | 首页最上方展示待核实、权限异常与近期失败记录，直达详情 | 已实现 | `alerts` 区块默认排首位 |
| R03 | 成功率 | `console/OverviewDashboard.tsx`, `server/dashboard_stats.go` | 首页展示近 7 天样本量与成功率，口径与 C12 完全一致 | 已实现并单测 | 复用 `/api/v1/dashboard/success-rate` |
| R04 | 即将执行 | `console/OverviewDashboard.tsx`, `console/consoleApi.ts` | 列出最近计划、目标设备、下次执行时间与停用原因 | 已实现 | 复用 `/api/v1/schedules` |
| R05 | 自定义总览 | `console/OverviewDashboard.tsx`, `console/navigationStore.ts` | 抽屉支持显示/隐藏、上移/下移与恢复默认并持久化 | 已实现并单测 | `consoleNavAndLogs.test.mjs` 通过 |
| R06 | 设备视图 | `console/OverviewDashboard.tsx`, `Workspace.tsx`, `console/consoleApi.ts` | 区分在线、忙碌、离线、待核实、权限异常与未知并支持筛选 | 已实现 | 首页与设备管理页均支持筛选 |
| R09 | 任务进度 | `console/OverviewDashboard.tsx` | 首页展示当前运行步骤、进度条、启动时间与停止/详情入口 | 已实现 | 停止中自动禁用重复停止 |
| R12 | 配对引导 | `console/TaskRunHelpers.tsx` (`PairingGuidePanel`), `Workspace.tsx` | 分步配对指引、过期倒计时、过期态与重新生成入口 | 已实现 | 替代原纯文本配对码 |
| R13 | 离线说明 | `DeviceHealth.tsx`, `console/consoleApi.ts`, `server/diagnostics_center.go` | 区分离线、断联待核实、权限缺失与过期心跳，提供对应排查步骤 | 已实现并单测 | `TestEvaluateDeviceDiagnostic` 通过 |
| R14 | 首次引导 | `console/OverviewDashboard.tsx` | 配对 -> 插件 -> 首次任务三步引导，支持跳过与重新打开 | 已实现 | `localStorage` 持久化跳过状态 |
| R15 | 设备快捷入口 | `console/OverviewDashboard.tsx`, `Workspace.tsx`, `console/consoleApi.ts` | 设备卡直达详情、任务、实机画面与日志，实机画面遵守能力与权限限制 | 已实现 | `canUseDeviceLiveScreen` 校验能力与在线态 |

### S 组 · 任务和运行日志（12 项）

| 编号 | 原始范围 | 修改路径 | 验收方法 | 结果 | 证据与剩余限制 |
| --- | --- | --- | --- | --- | --- |
| S02 | 无插件引导 | `Workspace.tsx` | 插件中心与任务页无插件时提供新建/导入引导 | 已实现 | `HubEmptyState` 引导直达 |
| S03 | 无任务引导 | `Workspace.tsx` | 无任务时引导选设备、插件并新增第一个任务 | 已实现 | 覆盖无设备/无插件/无任务三种状态 |
| S05 | 设备范围 | `Workspace.tsx` | 顶部展示当前设备范围与状态，切换设备清空旧勾选并重置调试 | 已实现 | `handleSelectDevice` 防止跨设备误派发 |
| S06 | 执行预览 | `console/TaskRunHelpers.tsx` (`RunPreviewModal`), `Workspace.tsx` | 执行前预览目标设备、插件版本、总执行次数与默认掩码参数 | 已实现 | 保留分行参数与掩码查看能力 |
| S08 | 批量工具 | `Workspace.tsx` | 显示已选数量，支持批量预览执行、批量复制、批量删除并逐项反馈失败 | 已实现 | 部分失败弹窗逐条列出 |
| S09 | 进度停止 | `Workspace.tsx`, `console/terminology.ts`, `OverviewDashboard.tsx` | 区分排队、等待确认、执行中、停止请求中、已停止，停止中禁重复发令 | 已实现 | 停止中/待核实才显示强停确认 |
| S10 | 日志摘要 | `runLogs.ts` (`summarizeRunLogs`), `Workspace.tsx` | 日志顶部汇总耗时、异常数、疑似节点、脱敏关键消息与下一步建议 | 已实现并单测 | `consoleNavAndLogs.test.mjs` 通过 |
| S11 | 执行状态 | `console/icons.tsx` (`StatusTag`), `Workspace.tsx`, `OverviewDashboard.tsx` | 总览、列表、详情与实时更新共用 `StatusTag` | 已实现 | 彻底消除状态文案不一致 |
| S13 | 批量停止 | `console/TaskRunHelpers.tsx` (`BatchStopModal`), `Workspace.tsx` | 批量停止先列范围、跳过停止中/待核实、逐台普通停止并逐项反馈，不自动强停 | 已实现 | 替代原无范围预览的直接全停 |
| S15 | 错误过滤 | `runLogs.ts` (`filterRunEvents`), `Workspace.tsx` | 运行日志支持「仅看失败/异常」与关键词过滤，变更自动重置页码 | 已实现并单测 | `consoleNavAndLogs.test.mjs` 通过 |
| S16 | 跟随滚动 | `runLogs.ts` (`nextFollowScrollState`), `Workspace.tsx` | 查看历史页时不抢滚动，显示新增条数并提供「返回最新」按钮 | 已实现并单测 | `consoleNavAndLogs.test.mjs` 通过 |
| S18 | 失败排查 | `Workspace.tsx` (`RunPanel`) | 失败记录顶部直达失败截图、AI 诊断、节点编辑器与版本确认重试 | 已实现 | 保留版本变化确认与待核实禁重试约束 |

### C 组 · 成功率统计（1 项）

| 编号 | 原始范围 | 修改路径 | 验收方法 | 结果 | 证据与剩余限制 |
| --- | --- | --- | --- | --- | --- |
| C12 | 成功率分析 | `server/dashboard_stats.go`, `server/dashboard_stats_test.go`, `console/DiagnosticsCenter.tsx` | 全量按周期/设备/插件统计终态，`成功 / (成功 + 失败)`，停止/运行中/待核实/未知单列 | 已实现并单测 | Go `TestComputeSuccessRate` 通过；需带 PG 环境复测 SQL |

### F 组 · 空态和错误（2 项）

| 编号 | 原始范围 | 修改路径 | 验收方法 | 结果 | 证据与剩余限制 |
| --- | --- | --- | --- | --- | --- |
| F21 | 空态区分 | `console/terminology.ts`, `console/feedback.tsx` (`HubEmptyState`) | 明确区分未配置/首次使用、无记录、无匹配、无权限、离线、请求失败 | 已实现 | 全管理台页面接入 |
| F22 | 统一错误 | `console/terminology.ts`, `console/feedback.tsx` (`UnifiedErrorPanel`) | 统一原因/影响/步骤、脱敏原始信息、一键复制、重试与定位 | 已实现并单测 | 脱敏正则覆盖 Bearer/sk-/token/验证码 |

### O 组 · 诊断和性能（2 项）

| 编号 | 原始范围 | 修改路径 | 验收方法 | 结果 | 证据与剩余限制 |
| --- | --- | --- | --- | --- | --- |
| O06 | 诊断中心 | `server/diagnostics_center.go`, `server/diagnostics_center_test.go`, `console/DiagnosticsCenter.tsx` | 汇总设备健康/连接/权限与近 7 天失败记录，按设备筛选并显示采集时间 | 已实现并单测 | 日志消息服务端脱敏；需带 PG 复测 |
| O10 | 性能监控 | `server/diagnostics_center.go`, `server/diagnostics_center_test.go`, `console/DiagnosticsCenter.tsx` | 展示真实任务耗时/首事件延迟（avg/p50/p95/max + 样本量），缺失指标标不可用，服务端 3 秒节流缓存 | 已实现并单测 | `TestSummarizeDurations` 通过；不虚构 CPU/内存 |

### Y 组 · AI 设置（7 项）

| 编号 | 原始范围 | 修改路径 | 验收方法 | 结果 | 证据与剩余限制 |
| --- | --- | --- | --- | --- | --- |
| Y06 | 表单分组 | `ui-prototype/src/pages/AISettings.tsx` | 按「1. 连接与鉴权 / 2. 模型能力与默认项 / 3. 参数与高级选项」分组 | 已实现 | `npm run typecheck` & `build:app` 通过 |
| Y07 | 服务商预设 | `ui-prototype/src/pages/AISettings.tsx` | 预设填入合理默认值，追踪手工修改字段不覆盖用户输入 | 已实现 | `manualFields` 保护手工输入 |
| Y08 | 连接测试 | `ui-prototype/src/pages/AISettings.tsx` | 展示进行中/成功延迟/失败原因（脱敏），单调 ticket + `updatedAt` 防止旧响应覆盖新配置 | 已实现 | 并发点击测试或保存后自动失效旧请求 |
| Y09 | 密钥交互 | `ui-prototype/src/pages/AISettings.tsx` | 默认隐藏、留空保留原值、显式勾选 `clearApiKey` 清空，不回显旧密钥 | 已实现 | 复用 `server/ai.go` 既有 `clearApiKey` 字段 |
| Y10 | 默认模型 | `ui-prototype/src/pages/AISettings.tsx` | 顶部横幅明示默认模型，列表支持一键「设为默认」并持久化 | 已实现 | 刷新后与服务端状态一致 |
| Y11 | 影响说明 | `ui-prototype/src/pages/AISettings.tsx` | 编辑或删除默认模型前明确提示受影响的默认项与助手/诊断引用 | 已实现 | 弹窗与表单警示横幅双重提示 |
| Y12 | 设置保存 | `ui-prototype/src/pages/AISettings.tsx` | 未保存离开确认、失败保留表单并内联报错、成功后同步刷新列表 | 已实现 | 联动 `scrollToFirstFormError` |

### Z 组 · 响应式与触屏（12 项）

| 编号 | 原始范围 | 修改路径 | 验收方法 | 结果 | 证据与剩余限制 |
| --- | --- | --- | --- | --- | --- |
| Z02 | 卡片表格 | `Workspace.tsx`, `console.css` | 窄屏（`<=767px`）将设备、任务、执行记录转为可读卡片并保留筛选与操作 | 已实现 | `.hub-card-list` / `.hub-mobile-card` |
| Z03 | 筛选抽屉 | `console/TaskRunHelpers.tsx` (`MobileFilterDrawer`), `Workspace.tsx` | 窄屏执行记录筛选收纳为底部抽屉，支持应用/重置/取消并显示已选数 | 已实现 | 窄屏顶部显示筛选计数 |
| Z05 | 底部操作 | `console.css`, `Workspace.tsx` | 窄屏任务批量操作使用 `.hub-sticky-bar` + `safe-area-inset-bottom` + 底部留白不遮挡末行 | 已实现 | `.hub-bottom-spacer` 防遮挡 |
| Z06 | 触屏热区 | `console.css` | `@media (pointer: coarse)` 保证 `>=44px` 触屏图标热区与合理间距 | 已实现 | 避免手势与按钮误触 |
| Z07 | 窄屏编辑 | `WorkflowEditor.tsx`, `WorkflowEditor.css`, `console/responsiveShell.ts` | 窄屏底部「画布 / 工具 / 属性」分步切换，不卸载画布、不丢草稿 | 已实现并单测 | 独立跨组接线提交；待真机触屏复测 |
| Z08 | 全屏属性 | `WorkflowEditor.tsx`, `WorkflowEditor.css` | 节点属性支持全屏切换（`.workflow-node-fullscreen`），关闭保留原节点与视口 | 已实现 | 独立跨组接线提交 |
| Z09 | 全屏AI | `AIAssistModal.tsx`, `AIAssistModal.css`, `console/useSoftKeyboard.ts` | 窄屏 AI 流程助手抽屉自动 100vw/100dvh 全屏，保留输入/附件/运行态 | 已实现并单测 | 独立跨组接线提交 |
| Z10 | 软键盘 | `console/useSoftKeyboard.ts`, `console/responsiveShell.ts`, `AIAssistModal.tsx`, `AIAssistModal.css` | 监听 `visualViewport` 计算 `--ai-kb-inset` 保证输入框与发送可见，收起后恢复高度 | 已实现并单测 | `computeKeyboardInset` 单测通过；需真机键盘复测 |
| Z11 | 弹窗滚动 | `console.css`, `Workspace.tsx`, `AISettings.tsx`, `TaskRunHelpers.tsx` | `.hub-modal-scroll` 与 `overscroll-behavior: contain` 保证弹窗独立滚动、背景不穿透 | 已实现 | 标题与底部操作栏始终可达 |
| Z12 | 平板横屏 | `console.css`, `WorkflowEditor.css`, `console/responsiveShell.ts` | 768–1199px 双栏与编辑器侧栏宽度约束，防重叠溢出 | 已实现并单测 | `classifyViewportBand` 单测通过 |
| Z13 | 长文适配 | `console.css`, `Workspace.tsx`, `AISettings.tsx`, `DiagnosticsCenter.tsx` | `.hub-long-text`（`overflow-wrap: anywhere`）覆盖长设备名、路径、错误与代码 | 已实现 | 不撑破表格与卡片布局 |
| Z15 | 缩放字体 | `console.css` | 200% 缩放下页头与操作区自动换行，核心按钮可达不截断 | 已实现 | 需桌面浏览器 200% 实机视觉复核 |
