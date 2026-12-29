package main

import (
	"archive/zip"
	"bytes"
	"fmt"
	"image/png"
	"math"
	"path"
	"regexp"
	"sort"
	"strings"
)

type Workflow struct {
	Manifest     Manifest                     `json:"manifest"`
	Nodes        []WorkflowNode               `json:"nodes"`
	Subflows     []WorkflowSubflow            `json:"subflows,omitempty"`
	Viewport     *WorkflowViewport            `json:"viewport,omitempty"`
	Defaults     *WorkflowDefaults            `json:"defaults,omitempty"`
	TaskDefaults map[string]*WorkflowDefaults `json:"taskDefaults,omitempty"`
	AgentFiles   map[string]string            `json:"agentFiles,omitempty"`
}

type WorkflowViewport struct {
	X    float64 `json:"x"`
	Y    float64 `json:"y"`
	Zoom float64 `json:"zoom"`
}

type ExecutionHooks struct {
	Before     string `json:"before,omitempty"`
	After      string `json:"after,omitempty"`
	Failure    string `json:"failure,omitempty"`
	Checkpoint bool   `json:"checkpoint,omitempty"`
}
type LaunchOptions struct {
	ForegroundMs   int  `json:"foregroundMs"`
	IntervalMs     int  `json:"intervalMs"`
	Retries        int  `json:"retries"`
	SkipForeground bool `json:"skipForeground"`
}

type WorkflowNode struct {
	PostDelay     *int               `json:"postDelay,omitempty"`
	JumpBack      []string           `json:"jumpBack,omitempty"`
	ErrorJumpBack bool               `json:"errorJumpBack,omitempty"`
	VerifyMs      int                `json:"verifyMs,omitempty"`
	Launch        *LaunchOptions     `json:"launch,omitempty"`
	Hooks         *ExecutionHooks    `json:"hooks,omitempty"`
	Policy        *RecognitionPolicy `json:"policy,omitempty"`
	RecognitionOptions
	ID                     string                      `json:"id"`
	Label                  string                      `json:"label"`
	X                      float64                     `json:"x"`
	Y                      float64                     `json:"y"`
	Recognition            string                      `json:"recognition"`
	Action                 string                      `json:"action"`
	CustomRecognitionParam any                         `json:"customRecognitionParam,omitempty"`
	CustomAction           string                      `json:"customAction,omitempty"`
	CustomActionParam      any                         `json:"customActionParam,omitempty"`
	Next                   string                      `json:"next,omitempty"`
	NextBranches           []string                    `json:"nextBranches,omitempty"`
	OnError                string                      `json:"onError,omitempty"`
	BreakLoop              bool                        `json:"breakLoop,omitempty"`
	ReturnTo               string                      `json:"returnTo,omitempty"`
	Loop                   *WorkflowLoop               `json:"loop,omitempty"`
	Lower                  []int                       `json:"lower,omitempty"`
	Upper                  []int                       `json:"upper,omitempty"`
	Count                  *int                        `json:"count,omitempty"`
	Connected              *bool                       `json:"connected,omitempty"`
	Template               string                      `json:"template,omitempty"`
	Threshold              *float64                    `json:"threshold,omitempty"`
	Target                 []int                       `json:"target,omitempty"`
	Begin                  []int                       `json:"begin,omitempty"`
	End                    []int                       `json:"end,omitempty"`
	Duration               *int                        `json:"duration,omitempty"`
	DurationMax            *int                        `json:"durationMax,omitempty"`
	Disabled               bool                        `json:"disabled,omitempty"`
	StableMs               *int                        `json:"stableMs,omitempty"`
	Timeout                *int                        `json:"timeout,omitempty"`
	Package                string                      `json:"package,omitempty"`
	Install                *InstallSource              `json:"install,omitempty"`
	KeyCodes               []int                       `json:"keyCodes,omitempty"`
	InputText              string                      `json:"inputText,omitempty"`
	Swipes                 []WorkflowSwipe             `json:"swipes,omitempty"`
	Intervention           *WorkflowIntervention       `json:"intervention,omitempty"`
	AI                     *WorkflowAIAct              `json:"ai,omitempty"`
	Variable               *WorkflowVariable           `json:"variable,omitempty"`
	HTTP                   *WorkflowHTTP               `json:"http,omitempty"`
	WebView                *WorkflowWebView            `json:"webview,omitempty"`
	SharedVar              *WorkflowSharedVar          `json:"sharedVar,omitempty"`
	Subflow                *WorkflowSubflowCall        `json:"subflow,omitempty"`
	SaveAs                 string                      `json:"saveAs,omitempty"`
	SaveRegex              string                      `json:"saveRegex,omitempty"`
	Note                   string                      `json:"note,omitempty"`
	Group                  string                      `json:"group,omitempty"`
	Coordinates            map[string]RelativePosition `json:"coordinates,omitempty"`
}

type WorkflowAIAct struct {
	Prompt   string `json:"prompt"`
	MaxSteps int    `json:"maxSteps,omitempty"`
	ConfigID string `json:"configId,omitempty"`
}

type WorkflowSwipe struct {
	Begin    []int `json:"begin,omitempty"`
	End      []int `json:"end,omitempty"`
	Starting *int  `json:"starting,omitempty"`
	Duration *int  `json:"duration,omitempty"`
}

var androidPackage = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_]*(\.[A-Za-z][A-Za-z0-9_]*)+$`)

// A ZIP comment keeps the signed display names compatible with older Android
// clients, whose extractor only accepts the existing set of files.
const workflowLabelsPrefix = "AutoHub-Node-Labels/1\n"

type WorkflowImage struct {
	PluginID string `gorm:"primaryKey" json:"-"`
	Name     string `gorm:"primaryKey" json:"name"`
	Content  []byte `json:"-"`
	Width    int    `json:"width"`
	Height   int    `json:"height"`
}

func imageName(name string) bool {
	return name != "" && len(name) <= 180 && path.Clean(name) == name && !strings.HasPrefix(name, "/") &&
		!strings.HasPrefix(name, "../") && !strings.ContainsAny(name, "\\:\x00\r\n") && strings.EqualFold(path.Ext(name), ".png")
}

func decodeWorkflowImage(name string, body []byte) (WorkflowImage, error) {
	if !imageName(name) || len(body) == 0 || len(body) > maxImage {
		return WorkflowImage{}, badRequest("图片须为大小不超过 16 MiB 的 PNG")
	}
	config, err := png.DecodeConfig(bytes.NewReader(body))
	if err != nil || config.Width <= 0 || config.Height <= 0 || config.Width > 8192 || config.Height > 8192 || config.Width*config.Height > 16*1024*1024 {
		return WorkflowImage{}, badRequest("无效的 PNG 或图片尺寸过大")
	}
	if _, err := png.Decode(bytes.NewReader(body)); err != nil {
		return WorkflowImage{}, badRequest("PNG 文件已损坏")
	}
	return WorkflowImage{Name: name, Content: body, Width: config.Width, Height: config.Height}, nil
}

func validateDraft(graph Workflow) error {
	return validateWorkflowShape(graph, false)
}

func validateWorkflowShape(graph Workflow, incomplete bool) error {
	if v := graph.Viewport; v != nil && (math.Abs(v.X) > 1000000 || math.Abs(v.Y) > 1000000 || v.Zoom < 0.1 || v.Zoom > 2) {
		return badRequest("画布缩放或位置超限")
	}
	m := graph.Manifest
	if d := m.Display; d != nil && d.Mode == "force_16_9" {
		if d.Density != 0 && (d.Density < 120 || d.Density > 640) {
			return badRequest("屏幕密度范围 120 至 640 DPI")
		}
		w, h := d.Width, d.Height
		if w == 0 {
			w = 720
		}
		if h == 0 {
			h = 1280
		}
		if w < 360 || w > 2160 || h < 640 || h > 3840 || w*16 != h*9 || (d.Orientation != "" && d.Orientation != "portrait" && d.Orientation != "landscape") {
			return badRequest("强制 16:9 需要有效的短边、长边及方向")
		}
	}
	if (!incomplete || m.ID != "") && !identifier.MatchString(m.ID) ||
		!incomplete && strings.TrimSpace(m.Name) == "" || len(m.Name) > 240 ||
		(!incomplete || m.Version != "") && !versionPattern.MatchString(m.Version) || len(m.Description) > 4000 {
		return badRequest("请填写有效的插件标识、名称和版本（例如 1.0.0）")
	}
	if err := validateWorkflowDefaults(graph.Defaults); err != nil {
		return err
	}
	for _, td := range graph.TaskDefaults {
		if err := validateWorkflowDefaults(td); err != nil {
			return err
		}
	}
	ids := map[string]bool{}
	for _, node := range graph.Nodes {
		if strings.TrimSpace(node.ID) != node.ID || node.ID == "" || len(node.ID) > 128 || strings.ContainsAny(node.ID, "[]\x00\r\n") || ids[node.ID] {
			return badRequest(fmt.Sprintf("节点标识无效或重复：%q", node.ID))
		}
		if len(node.Label) > 240 || math.Abs(node.X) > 100000 || math.Abs(node.Y) > 100000 {
			return badRequest("节点名称或画布位置超限")
		}
		ids[node.ID] = true
	}
	return validateSubflowsShape(graph, incomplete)
}

func coordinate(value []int) bool {
	if len(value) != 2 {
		return false
	}
	return value[0] >= 0 && value[1] >= 0 && value[0] <= 32767 && value[1] <= 32767
}

func nodePipeline(n WorkflowNode, images, models map[string]bool) (map[string]any, error) {
	return buildNodePipeline(n, images, models, false)
}

const sleepAction = "AutoHubSleep"
const aiActAction = "AutoHubAIAct"

func nodeDisplayName(n WorkflowNode) string {
	label := strings.TrimSpace(n.Label)
	if label == "" || label == n.ID {
		return n.ID
	}
	short := n.ID
	if len(short) > 10 {
		short = short[:10]
	}
	return fmt.Sprintf("%s（%s）", label, short)
}

func nodeInvalid(n WorkflowNode, message string) error {
	return nodeError{nodeID: n.ID, message: fmt.Sprintf("节点「%s」：%s", nodeDisplayName(n), message)}
}

func buildNodePipeline(n WorkflowNode, images, models map[string]bool, incomplete bool) (map[string]any, error) {
	invalid := func(message string) (map[string]any, error) {
		return nil, nodeInvalid(n, message)
	}
	if n.Disabled {
		if n.Loop != nil || n.Policy != nil {
			return invalid("循环与策略节点不支持临时禁用")
		}
		fields := map[string]any{
			"recognition": "DirectHit",
			"action":      "DoNothing",
			"attach":      map[string]any{"autohubDisabled": true},
		}
		if next := n.pipelineNext(); len(next) != 0 {
			fields["next"] = next
		}
		if n.OnError != "" {
			fields["on_error"] = []string{jumpTarget(n.OnError, n.ErrorJumpBack)}
		}
		return fields, nil
	}
	fields, err := recognitionFields(n, images, models, 0, incomplete)
	if err != nil {
		return invalid(err.Error())
	}
	if w := n.WidgetSelector; !incomplete && n.Recognition == "AndroidWidget" && w != nil {
		if w.Strategy == "exists" && n.Action != "DoNothing" {
			return invalid("仅判断存在时请选择空操作")
		}
		if w.Strategy == "all" && ((n.Action != "Click" && n.Action != "LongPress") || len(n.Target) > 0 || len(n.Coordinates) > 0) {
			return invalid("批量控件操作需使用识别位置点击或长按")
		}
	}
	if err := validateRelativePositions(n); err != nil {
		return invalid(err.Error())
	}
	if n.SaveAs != "" && !varNamePattern.MatchString(n.SaveAs) {
		return invalid("存入变量名须以字母或下划线开头，仅含字母、数字和下划线（最多 48 位）")
	}
	if n.SaveRegex != "" {
		if len(n.SaveRegex) > 300 {
			return invalid("变量提取正则不能超过 300 字符")
		}
		if _, err := regexp.Compile(n.SaveRegex); err != nil {
			return invalid("变量提取正则无效：" + err.Error())
		}
	}
	if n.Policy != nil || len(n.Coordinates) > 0 || n.ReuseScreen || n.SaveAs != "" || n.SaveRegex != "" || n.Hooks != nil {
		attach := map[string]any{}
		if h := n.Hooks; h != nil {
			for _, key := range []string{h.Before, h.After, h.Failure} {
				if key != "" && !varNamePattern.MatchString(key) {
					return invalid("执行钩子的变量名无效")
				}
			}
			attach["autohubHooks"] = h
		}
		if n.Policy != nil {
			if err := validatePolicy(n, incomplete); err != nil {
				return invalid(err.Error())
			}
			attach["autohubPolicy"] = n.Policy
			if n.Policy.isSwitch() {
				value, e := switchPipeline(n, images, models, incomplete)
				if e != nil {
					return invalid(e.Error())
				}
				attach["autohubPolicy"] = value
			}
		}
		if len(n.Coordinates) > 0 {
			attach["autohubCoordinates"] = n.Coordinates
		}
		if n.ReuseScreen {
			attach["autohubReuse"] = true
		}
		if n.SaveAs != "" {
			attach["autohubSaveAs"] = n.SaveAs
		}
		if n.SaveRegex != "" {
			attach["autohubSaveRegex"] = n.SaveRegex
		}
		fields["attach"] = attach
	}
	usable := func(key string, point []int) bool {
		_, relative := n.Coordinates[key]
		return coordinate(point) || relative
	}
	if n.Install != nil {
		if n.Action != "InstallApp" {
			return invalid("只有安装应用支持安装来源")
		}
		if err := n.Install.validate(incomplete); err != nil {
			return invalid(err.Error())
		}
		if !incomplete && n.Install.Source == "asset" && !models["apk/"+n.Install.Asset] {
			return invalid("找不到 APK 资源")
		}
	}
	fields["action"] = n.Action
	switch n.Action {
	case "DoNothing":
	case "Sleep":
		d := 1000
		if n.Duration != nil {
			d = *n.Duration
		}
		if !incomplete && (d < 100 || d > 300000) {
			return invalid("等待时长须在 100 至 300000 毫秒")
		}
		if n.DurationMax != nil {
			if !incomplete && (*n.DurationMax < d || *n.DurationMax > 300000) {
				return invalid("随机等待上限须不小于最小时长且不超过 300000 毫秒")
			}
		}
		if n.DurationMax != nil && *n.DurationMax > d {
			fields["action"] = "Custom"
			fields["custom_action"] = sleepAction
			fields["custom_action_param"] = map[string]int{"minMs": d, "maxMs": *n.DurationMax}
		} else {
			fields["action"] = "DoNothing"
			fields["post_delay"] = d
		}
	case "Click", "LongPress":
		if len(n.Target) > 0 {
			if !incomplete && !coordinate(n.Target) {
				return invalid("动作坐标须填写有效的 X、Y")
			}
			fields["target"] = n.Target
		}
		if n.Action == "LongPress" && n.Duration != nil {
			if !validActionTime(n.Duration) {
				return invalid("长按时长须在 0 至 60000 毫秒")
			}
			fields["duration"] = *n.Duration
		}
	case "Swipe":
		if !incomplete && (!usable("begin", n.Begin) || !usable("end", n.End)) {
			return invalid("滑动须填写有效的起点和终点坐标")
		}
		if len(n.Begin) > 0 {
			fields["begin"] = n.Begin
		}
		if len(n.End) > 0 {
			fields["end"] = n.End
		}
		if n.Duration != nil {
			if !validActionTime(n.Duration) {
				return invalid("滑动时长须在 0 至 60000 毫秒")
			}
			fields["duration"] = *n.Duration
		}
	case "InstallApp", "UninstallApp", "ClearAppData", "CheckAppInstalled":
		params := appTestParams{Operation: n.Action, Package: n.Package, Install: n.Install}
		if !params.valid(incomplete) {
			return invalid("请填写有效的测试应用包名，不能操作 AutoHub 自身")
		}
		fields["action"] = "Custom"
		fields["custom_action"] = appTestAction
		if n.Install != nil {
			fields["custom_action"] = installAction
		}
		fields["custom_action_param"] = params
	case "VerifyChange":
		if n.Package != "" && !validAndroidPackage(n.Package) {
			return invalid("验证目标包名无效")
		}
		ms := n.VerifyMs
		if ms == 0 {
			ms = 5000
		}
		if ms < 300 || ms > 60000 {
			return invalid("验证超时范围 300 至 60000 毫秒")
		}
		fields["action"] = "Custom"
		fields["custom_action"] = "AutoHubVerifyChangeV1"
		fields["custom_action_param"] = map[string]any{"package": n.Package, "timeoutMs": ms}
	case "RestoreApp":
		if !incomplete && !validAndroidPackage(n.Package) {
			return invalid("请填写要恢复的 Android 应用包名")
		}
		fields["action"] = "Custom"
		fields["custom_action"] = restoreAppAction
		fields["custom_action_param"] = map[string]string{"package": n.Package}
	case "StartApp", "StopApp":
		if !incomplete && !validAndroidPackage(n.Package) {
			return invalid("请填写 Android 应用包名，例如 com.example.app")
		}
		if l := n.Launch; n.Action == "StartApp" && l != nil {
			if l.ForegroundMs < 300 || l.ForegroundMs > 60000 || l.IntervalMs < 100 || l.IntervalMs > 2000 || l.Retries < 0 || l.Retries > 3 {
				return invalid("启动等待参数越界")
			}
			fields["action"] = "Custom"
			fields["custom_action"] = restoreAppAction
			fields["custom_action_param"] = map[string]any{"package": n.Package, "foregroundMs": l.ForegroundMs, "intervalMs": l.IntervalMs, "retries": l.Retries, "skipForeground": l.SkipForeground}
		} else {
			fields["package"] = n.Package
		}
	case "ClickKey":
		if !incomplete && len(n.KeyCodes) == 0 {
			return invalid("请填写至少一个 Android 键码")
		}
		for _, key := range n.KeyCodes {
			if (!incomplete && key == 0) || key < 0 || key > math.MaxInt32 {
				return invalid("Android 键码须为有效的正整数")
			}
		}
		if len(n.KeyCodes) > 0 {
			fields["key"] = n.KeyCodes
		}
	case "InputText":
		if !incomplete && n.InputText == "" {
			return invalid("请输入要发送的文本")
		}
		fields["input_text"] = n.InputText
	case "MultiSwipe":
		if (!incomplete && len(n.Swipes) == 0) || len(n.Swipes) > 16 {
			return invalid("多段滑动须包含 1 至 16 条轨迹")
		}
		for i, swipe := range n.Swipes {
			if !incomplete && (!usable(fmt.Sprintf("swipes.%d.begin", i), swipe.Begin) || !usable(fmt.Sprintf("swipes.%d.end", i), swipe.End)) {
				return invalid(fmt.Sprintf("第 %d 条轨迹须填写有效的起点和终点坐标", i+1))
			}
			if !validActionTime(swipe.Starting) || !validActionTime(swipe.Duration) {
				return invalid(fmt.Sprintf("第 %d 条轨迹的起始延迟和时长须在 0 至 60000 毫秒", i+1))
			}
		}
		if len(n.Swipes) > 0 {
			fields["swipes"] = n.Swipes
		}
	case "WaitForOperator", "NotifyQR":
		if err := n.Intervention.validate(n.Action, incomplete); err != nil {
			return invalid(err.Error())
		}
		fields["action"] = "Custom"
		fields["custom_action"] = interactiveActionName
		fields["custom_action_param"] = n.Intervention
	case "AIAct":
		var ai WorkflowAIAct
		if n.AI != nil {
			ai = *n.AI
		}
		ai.Prompt = strings.TrimSpace(ai.Prompt)
		ai.ConfigID = strings.TrimSpace(ai.ConfigID)
		if !incomplete && ai.Prompt == "" {
			return invalid("请填写 AI 操作目标描述")
		}
		if len(ai.Prompt) > 1000 {
			return invalid("AI 操作目标描述不能超过 1000 字")
		}
		if ai.MaxSteps == 0 {
			ai.MaxSteps = 3
		}
		if ai.MaxSteps < 1 || ai.MaxSteps > 8 {
			return invalid("AI 最大步数须在 1 至 8 步之间")
		}
		fields["action"] = "Custom"
		fields["custom_action"] = aiActAction
		fields["custom_action_param"] = ai
	case "WakeUp":
		fields["action"] = "Custom"
		fields["custom_action"] = wakeUpAction
		if strings.TrimSpace(n.InputText) != "" {
			fields["custom_action_param"] = map[string]any{"pin": strings.TrimSpace(n.InputText)}
		} else {
			fields["custom_action_param"] = map[string]any{}
		}
	case "ScreenOff":
		fields["action"] = "Custom"
		fields["custom_action"] = screenOffAction
		fields["custom_action_param"] = map[string]any{}
	case "ClearInput":
		fields["action"] = "Custom"
		fields["custom_action"] = clearInputAction
		fields["custom_action_param"] = map[string]any{}
	case "TypeKeys":
		if !incomplete && n.InputText == "" {
			return invalid("请输入要逐键发送的文本或变量")
		}
		fields["action"] = "Custom"
		fields["custom_action"] = typeKeysAction
		fields["custom_action_param"] = map[string]any{"text": n.InputText}
	case "HttpRequest":
		if err := n.HTTP.validate(incomplete); err != nil {
			return invalid(err.Error())
		}
		var h WorkflowHTTP
		if n.HTTP != nil {
			h = *n.HTTP
		}
		if h.Method == "" {
			h.Method = "GET"
		}
		if h.TimeoutSeconds == 0 {
			h.TimeoutSeconds = 15
		}
		fields["action"] = "Custom"
		fields["custom_action"] = httpRequestAction
		fields["custom_action_param"] = h
	case "SetVariable":
		if err := n.Variable.validate(incomplete); err != nil {
			return invalid(err.Error())
		}
		var v WorkflowVariable
		if n.Variable != nil {
			v = *n.Variable
		}
		v.Name = strings.TrimSpace(v.Name)
		if v.Op == "" {
			v.Op = "set"
		}
		fields["action"] = "Custom"
		fields["custom_action"] = setVarAction
		fields["custom_action_param"] = v
	case "WebView":
		if err := n.WebView.validate(incomplete); err != nil {
			return invalid(err.Error())
		}
		var wv WorkflowWebView
		if n.WebView != nil {
			wv = *n.WebView
		}
		if strings.TrimSpace(wv.Op) == "" {
			wv.Op = "click"
		}
		fields["action"] = "Custom"
		fields["custom_action"] = webViewAction
		fields["custom_action_param"] = wv
	case "SharedVar":
		if err := n.SharedVar.validate(incomplete); err != nil {
			return invalid(err.Error())
		}
		var sv WorkflowSharedVar
		if n.SharedVar != nil {
			sv = *n.SharedVar
		}
		if strings.TrimSpace(sv.Op) == "" {
			sv.Op = "get"
		}
		sv.Op = strings.ToLower(strings.TrimSpace(sv.Op))
		sv.Namespace = strings.TrimSpace(sv.Namespace)
		sv.Key = strings.TrimSpace(sv.Key)
		if sv.Op == "set" && sv.TTLSeconds == 0 {
			sv.TTLSeconds = 3600
		}
		if sv.Op == "wait" && sv.TimeoutSeconds == 0 {
			sv.TimeoutSeconds = 60
		}
		fields["action"] = "Custom"
		fields["custom_action"] = sharedVarAction
		fields["custom_action_param"] = sv
	case "CallSubflow":
		if err := n.Subflow.validate(incomplete); err != nil {
			return invalid(err.Error())
		}
		fields["action"] = "DoNothing"
	case "StopTask":
		if !incomplete && (len(n.nextNodes()) != 0 || n.OnError != "" || n.ReturnTo != "") {
			return invalid("停止当前任务是终点，请清除下一步和异常连线")
		}
	case "Custom":
		if !incomplete && strings.TrimSpace(n.CustomAction) == "" {
			return invalid("自定义动作缺少 customAction 名称")
		}
		fields["action"] = "Custom"
		fields["custom_action"] = strings.TrimSpace(n.CustomAction)
		if n.CustomActionParam != nil {
			fields["custom_action_param"] = n.CustomActionParam
		}
	default:
		return invalid("动作不受支持")
	}
	if n.Intervention != nil && n.Action != "WaitForOperator" && n.Action != "NotifyQR" {
		return invalid("此动作不支持人工处理参数")
	}
	if n.AI != nil && n.Action != "AIAct" {
		return invalid("此动作不支持 AI 操作参数")
	}
	if n.Variable != nil && n.Action != "SetVariable" {
		return invalid("此动作不支持变量设置参数")
	}
	if n.HTTP != nil && n.Action != "HttpRequest" {
		return invalid("此动作不支持 HTTP 请求参数")
	}
	if n.WebView != nil && n.Action != "WebView" {
		return invalid("此动作不支持 WebView 操作参数")
	}
	if n.SharedVar != nil && n.Action != "SharedVar" {
		return invalid("此动作不支持共享变量参数")
	}
	if n.Subflow != nil && n.Action != "CallSubflow" {
		return invalid("此动作不支持子流程调用参数")
	}
	if n.StableMs != nil {
		if *n.StableMs < 100 || *n.StableMs > 5000 {
			return invalid("页面稳定等待须在 100 至 5000 毫秒之间")
		}
		fields["post_wait_freezes"] = *n.StableMs
	}
	if n.PostDelay != nil && n.Action != "Sleep" {
		if *n.PostDelay < 0 || *n.PostDelay > 300000 {
			return invalid("动作后延迟须在 0 至 300000 毫秒")
		}
		fields["post_delay"] = *n.PostDelay
	}
	if n.Timeout != nil {
		if *n.Timeout < 0 || *n.Timeout > 120000 {
			return invalid("后继识别超时须在 0 至 120000 毫秒")
		}
		fields["timeout"] = *n.Timeout
	}
	if next := n.pipelineNext(); len(next) != 0 {
		fields["next"] = next
	}
	if n.OnError != "" {
		fields["on_error"] = []string{jumpTarget(n.OnError, n.ErrorJumpBack)}
	}
	return fields, nil
}

func validActionTime(value *int) bool {
	return value == nil || (*value >= 0 && *value <= 60000)
}

func validAndroidPackage(value string) bool {
	return len(value) <= 255 && androidPackage.MatchString(value)
}

func compileWorkflow(graph Workflow, images []WorkflowImage, models ...WorkflowModel) (map[string]map[string]any, error) {
	if err := validateDraft(graph); err != nil {
		return nil, err
	}
	if err := validateManifest(graph.Manifest); err != nil {
		return nil, badRequest("任务须填写唯一标识、名称和入口节点")
	}
	expanded, err := expandSubflows(graph, false)
	if err != nil {
		return nil, err
	}
	if err := validateWorkflowLinks(expanded, false); err != nil {
		return nil, err
	}
	if len(graph.AgentFiles) == 0 {
		for _, node := range expanded.Nodes {
			if node.Recognition == "Custom" && node.CustomRecognition != androidRecognition {
				return nil, nodeInvalid(node, fmt.Sprintf("仅支持内置自定义识别 %s（如需外部自定义识别请附带 Python Agent）", androidRecognition))
			}
		}
	}
	resources := map[string]bool{}
	for _, image := range images {
		resources[image.Name] = true
	}
	modelNames := workflowModelNames(models)
	return buildWorkflowPipeline(expanded, resources, modelNames, false)
}

func validateWorkflowLinks(graph Workflow, incomplete bool) error {
	nodes := make(map[string]WorkflowNode, len(graph.Nodes))
	for _, node := range graph.Nodes {
		nodes[node.ID] = node
	}
	for _, task := range graph.Manifest.Tasks {
		if nodes[task.Entry].listener() {
			return badRequest("全局监听不能作为任务入口")
		}
		if _, exists := nodes[task.Entry]; !exists && !(incomplete && task.Entry == "") {
			return badRequest(fmt.Sprintf("任务「%s」的入口节点 %q 不存在", task.Name, task.Entry))
		}
	}
	for _, node := range graph.Nodes {
		if node.Action == "StopTask" && (len(node.nextNodes()) != 0 || node.OnError != "" || node.ReturnTo != "") {
			return nodeInvalid(node, "停止当前任务是终点，请清除下一步和异常连线")
		}
		seen := map[string]bool{}
		for _, to := range node.nextNodes() {
			if to == "" || seen[to] {
				return nodeInvalid(node, "存在空白或重复的下一步")
			}
			seen[to] = true
		}
		for _, to := range node.outgoing() {
			if nodes[to].listener() {
				return nodeInvalid(node, "全局监听不能作为连线目标")
			}
			if _, exists := nodes[to]; !exists && to != "" {
				return nodeInvalid(node, fmt.Sprintf("连到不存在的节点 %q", to))
			}
		}
	}
	for _, node := range graph.Nodes {
		if err := validateCoordinateAnchors(nodes, node); err != nil {
			return err
		}
	}
	if err := validateRecognitionReferences(nodes); err != nil {
		return err
	}
	colors := map[string]int{}
	var visit func(string) error
	visit = func(id string) error {
		if id == "" || colors[id] == 2 {
			return nil
		}
		if colors[id] == 1 {
			return nodeInvalid(nodes[id], "存在循环连线")
		}
		colors[id] = 1
		for _, to := range nodes[id].outgoing() {
			if err := visit(to); err != nil {
				return err
			}
		}
		colors[id] = 2
		return nil
	}
	for _, node := range graph.Nodes {
		if err := visit(node.ID); err != nil {
			return err
		}
	}
	if !incomplete {
		if err := validateListenerPaths(graph, nodes); err != nil {
			return err
		}
	}
	return validateWorkflowLoops(graph, nodes, incomplete)
}

func packageWorkflow(graph Workflow, images []WorkflowImage, models ...WorkflowModel) ([]byte, error) {
	pipeline, err := compileWorkflow(graph, images, models...)
	if err != nil {
		return nil, err
	}
	expanded, err := expandSubflows(graph, false)
	if err != nil {
		return nil, err
	}
	var archive bytes.Buffer
	writer := zip.NewWriter(&archive)
	byID := map[string]string{}
	for _, node := range expanded.Nodes {
		byID[node.ID] = node.Label
		for _, role := range loopRoles {
			byID[loopHelper(node.ID, role)] = node.Label + " · " + loopRoleLabels[role]
		}
	}
	ordered := make([]string, 0, len(pipeline))
	for id := range pipeline {
		ordered = append(ordered, id)
	}
	sort.Strings(ordered)
	labels := make([]string, len(ordered))
	for i, id := range ordered {
		labels[i] = strings.NewReplacer("\r", " ", "\n", " ", "\x00", " ").Replace(byID[id])
	}
	if comment := workflowLabelsPrefix + strings.Join(labels, "\n"); len(comment) <= 65535 {
		if err := writer.SetComment(comment); err != nil {
			return nil, err
		}
	}
	write := func(name string, data []byte) error {
		file, err := writer.Create(name)
		if err != nil {
			return err
		}
		_, err = file.Write(data)
		return err
	}
	type packagedManifest struct {
		Manifest
		Defaults     *WorkflowDefaults            `json:"defaults,omitempty"`
		TaskDefaults map[string]*WorkflowDefaults `json:"taskDefaults,omitempty"`
		SubflowGraph *packagedSubflowGraph        `json:"subflowGraph,omitempty"`
	}
	var sfMeta *packagedSubflowGraph
	if len(graph.Subflows) > 0 {
		sfMeta = &packagedSubflowGraph{
			Nodes:    graph.Nodes,
			Subflows: graph.Subflows,
		}
	}
	enabledNodes := make([]WorkflowNode, 0, len(expanded.Nodes))
	for _, node := range expanded.Nodes {
		if !node.Disabled {
			enabledNodes = append(enabledNodes, node)
		}
	}
	for _, node := range enabledNodes {
		if node.Action == "RestoreApp" || (node.Action == "StartApp" && node.Launch != nil) {
			if err := write(restoreAppMarker, []byte(`{"version":1}`)); err != nil {
				return nil, err
			}
			break
		}
	}
	for _, node := range enabledNodes {
		if (node.Policy != nil && node.Policy.Verify) || node.Action == "VerifyChange" || (node.Action == "StartApp" && node.Launch != nil) {
			if err := write(runtimeMarker, []byte(`{"version":2}`)); err != nil {
				return nil, err
			}
			break
		}
	}
	if graph.Manifest.BudgetSeconds > 0 {
		if err := write(budgetMarker, []byte(`{"version":1}`)); err != nil {
			return nil, err
		}
	}
	if err := write("plugin.json", encoded(packagedManifest{
		Manifest:     graph.Manifest,
		Defaults:     graph.Defaults,
		TaskDefaults: graph.TaskDefaults,
		SubflowGraph: sfMeta,
	})); err != nil {
		return nil, err
	}
	needsInstall := false
	for _, m := range models {
		needsInstall = needsInstall || m.Kind == "apk"
	}
	for _, node := range enabledNodes {
		needsInstall = needsInstall || node.Install != nil
	}
	if needsInstall {
		if err := write(installMarker, []byte(`{"version":2}`)); err != nil {
			return nil, err
		}
	}
	for _, fields := range pipeline {
		if fields["custom_recognition"] == nestedRecognition {
			if err := write(nestedLoopMarker, []byte(`{"version":1}`)); err != nil {
				return nil, err
			}
			break
		}
	}
	if err := write("pipeline/workflow.json", encoded(pipeline)); err != nil {
		return nil, err
	}
	for _, node := range enabledNodes {
		if usesWidgetV2(node) || node.Loop != nil && node.Loop.Condition != nil && usesWidgetV2(*node.Loop.Condition) {
			if err := write(widgetV2Marker, []byte(`{"version":2}`)); err != nil {
				return nil, err
			}
			break
		}
	}
	for _, node := range enabledNodes {
		if usesWidgetRecognition(node) || node.Loop != nil && node.Loop.Condition != nil && usesWidgetRecognition(*node.Loop.Condition) {
			if err := write(widgetMarker, []byte(`{"version":1}`)); err != nil {
				return nil, err
			}
			break
		}
	}
	needsPolicy := false
	for _, node := range enabledNodes {
		if node.Policy != nil {
			needsPolicy = true
			break
		}
	}
	if !needsPolicy {
		for _, compiled := range pipeline {
			if attach, ok := compiled["attach"].(map[string]any); ok {
				if _, has := attach["autohubPolicy"]; has {
					needsPolicy = true
					break
				}
			}
		}
	}
	if needsPolicy {
		if err := write(policyMarker, []byte(`{"version":1}`)); err != nil {
			return nil, err
		}
	}
	for _, node := range enabledNodes {
		if isAppTest(node.Action) {
			if err := write(appTestMarker, []byte(`{"version":1}`)); err != nil {
				return nil, err
			}
			break
		}
	}
	for _, node := range enabledNodes {
		if node.Action == "WaitForOperator" || node.Action == "NotifyQR" {
			if err := write(interactiveMarker, []byte(`{"version":1}`)); err != nil {
				return nil, err
			}
			break
		}
	}
	for _, node := range enabledNodes {
		if node.Loop != nil && node.Loop.Mode == "screen" {
			if err := write(loopScreenMarker, []byte(`{"version":1}`)); err != nil {
				return nil, err
			}
			break
		}
	}
	for _, node := range enabledNodes {
		if len(node.Coordinates) != 0 {
			if err := write(coordinateMarker, []byte(`{"version":1}`)); err != nil {
				return nil, err
			}
			break
		}
	}
	if graph.Manifest.Display != nil && graph.Manifest.Display.Mode != "" && graph.Manifest.Display.Mode != "none" {
		if err := write(displayMarker, encoded(graph.Manifest.Display)); err != nil {
			return nil, err
		}
	}
	if len(graph.AgentFiles) > 0 {
		entry := "agent/main.py"
		if graph.Manifest.Agent != nil && strings.TrimSpace(graph.Manifest.Agent.Entry) != "" {
			entry = strings.TrimSpace(graph.Manifest.Agent.Entry)
		}
		if err := write(agentMarker, encoded(map[string]any{"version": 1, "entry": entry})); err != nil {
			return nil, err
		}
		agentPaths := make([]string, 0, len(graph.AgentFiles))
		for p := range graph.AgentFiles {
			agentPaths = append(agentPaths, p)
		}
		sort.Strings(agentPaths)
		for _, rel := range agentPaths {
			clean := path.Clean(strings.TrimPrefix(rel, "/"))
			if !strings.HasPrefix(clean, "agent/") {
				clean = "agent/" + clean
			}
			if !isAgentArchivePath(clean) {
				continue
			}
			if err := write(clean, []byte(graph.AgentFiles[rel])); err != nil {
				return nil, err
			}
		}
	}
	sort.Slice(images, func(i, j int) bool { return images[i].Name < images[j].Name })
	for _, image := range images {
		if err := write("image/"+image.Name, image.Content); err != nil {
			return nil, err
		}
	}
	for _, model := range models {
		if err := write("model/"+model.Kind+"/"+model.Name, model.Content); err != nil {
			return nil, err
		}
	}
	if err := writer.Close(); err != nil {
		return nil, err
	}
	if _, err := validateArchive(archive.Bytes()); err != nil {
		return nil, badRequest(err.Error())
	}
	return archive.Bytes(), nil
}
