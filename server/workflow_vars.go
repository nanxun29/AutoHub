package main

import (
	"regexp"
	"strings"
)

const setVarAction = "AutoHubSetVar"
const wakeUpAction = "AutoHubWakeUp"
const screenOffAction = "AutoHubScreenOff"
const clearInputAction = "AutoHubClearInput"
const typeKeysAction = "AutoHubTypeKeys"
const webViewAction = "AutoHubWebView"
const httpRequestAction = "AutoHubHttp"
const sharedVarAction = "AutoHubSharedVar"

type WorkflowSharedVar struct {
	Op             string `json:"op"`                       // "set" | "get" | "wait" | "delete"
	Namespace      string `json:"namespace,omitempty"`      // defaults to {{orchestration_run_id}} or "default"
	Key            string `json:"key"`                      // shared variable key
	Value          string `json:"value,omitempty"`          // op=set
	Expected       string `json:"expected,omitempty"`       // op=wait optional expected value
	TTLSeconds     int    `json:"ttlSeconds,omitempty"`     // op=set default 3600
	TimeoutSeconds int    `json:"timeoutSeconds,omitempty"` // op=wait default 60, max 600
	SaveAs         string `json:"saveAs,omitempty"`         // op=get/wait local variable name
	SaveRegex      string `json:"saveRegex,omitempty"`      // optional regex extraction
}

func (sv *WorkflowSharedVar) validate(incomplete bool) error {
	if sv == nil {
		if incomplete {
			return nil
		}
		return badRequest("请填写共享变量操作参数")
	}
	op := strings.ToLower(strings.TrimSpace(sv.Op))
	if op == "" {
		op = "get"
	}
	if op != "set" && op != "get" && op != "wait" && op != "delete" {
		return badRequest("不支持的共享变量操作，仅支持 set / get / wait / delete")
	}
	if !incomplete && strings.TrimSpace(sv.Key) == "" {
		return badRequest("请填写共享变量键名")
	}
	if len(sv.Namespace) > 128 || len(sv.Key) > 128 || len(sv.Value) > 32768 || len(sv.Expected) > 2000 {
		return badRequest("共享变量参数过长")
	}
	if sv.TTLSeconds < 0 || sv.TTLSeconds > 7*86400 {
		return badRequest("共享变量 TTL 须在 0 至 604800 秒")
	}
	if sv.TimeoutSeconds < 0 || sv.TimeoutSeconds > 600 {
		return badRequest("共享变量等待超时须在 0 至 600 秒")
	}
	if sv.SaveAs != "" && !varNamePattern.MatchString(sv.SaveAs) {
		return badRequest("共享变量存入本地变量名无效")
	}
	if sv.SaveRegex != "" {
		if _, err := regexp.Compile(sv.SaveRegex); err != nil {
			return badRequest("共享变量提取正则无效：" + err.Error())
		}
	}
	return nil
}

type WorkflowWebView struct {
	Op          string `json:"op"`                    // "click" | "input" | "exists" | "eval"
	Selector    string `json:"selector,omitempty"`    // CSS selector
	Text        string `json:"text,omitempty"`        // match text (click/exists) or input value (input)
	JS          string `json:"js,omitempty"`          // JS expression/body for eval
	Index       int    `json:"index,omitempty"`       // 0-based match index
	PackageName string `json:"packageName,omitempty"` // optional preferred app package
	SaveAs      string `json:"saveAs,omitempty"`
	SaveRegex   string `json:"saveRegex,omitempty"`
}

func (w *WorkflowWebView) validate(incomplete bool) error {
	if w == nil {
		if incomplete {
			return nil
		}
		return badRequest("请填写 WebView DOM 操作参数")
	}
	op := strings.ToLower(strings.TrimSpace(w.Op))
	if op == "" {
		op = "click"
	}
	switch op {
	case "click", "exists":
		if !incomplete && strings.TrimSpace(w.Selector) == "" && strings.TrimSpace(w.Text) == "" {
			return badRequest("WebView 点击/检查须填写 CSS 选择器或元素文本")
		}
	case "input":
		if !incomplete && w.Text == "" {
			return badRequest("WebView 输入须填写要写入的文本或变量")
		}
	case "eval":
		if !incomplete && strings.TrimSpace(w.JS) == "" {
			return badRequest("WebView JS 执行须填写脚本内容")
		}
	default:
		return badRequest("不支持的 WebView 操作类型，仅支持 click / input / exists / eval")
	}
	if len(w.Selector) > 1000 || len(w.Text) > 2000 || len(w.JS) > 8192 {
		return badRequest("WebView 参数内容过长")
	}
	if w.Index < 0 || w.Index > 100 {
		return badRequest("WebView 匹配序号须在 0 至 100")
	}
	if w.SaveAs != "" && !varNamePattern.MatchString(w.SaveAs) {
		return badRequest("WebView 结果存入变量名无效")
	}
	if w.SaveRegex != "" {
		if _, err := regexp.Compile(w.SaveRegex); err != nil {
			return badRequest("WebView 提取正则无效：" + err.Error())
		}
	}
	return nil
}

type WorkflowHTTP struct {
	Method         string            `json:"method,omitempty"`
	URL            string            `json:"url"`
	Headers        map[string]string `json:"headers,omitempty"`
	Body           string            `json:"body,omitempty"`
	SaveAs         string            `json:"saveAs,omitempty"`
	SaveRegex      string            `json:"saveRegex,omitempty"`
	TimeoutSeconds int               `json:"timeoutSeconds,omitempty"`
}

func (h *WorkflowHTTP) validate(incomplete bool) error {
	if h == nil {
		if incomplete {
			return nil
		}
		return badRequest("请填写 HTTP 请求参数")
	}
	u := strings.TrimSpace(h.URL)
	if !incomplete && u == "" {
		return badRequest("请填写 HTTP 请求地址")
	}
	if u != "" && !strings.HasPrefix(u, "http://") && !strings.HasPrefix(u, "https://") && !strings.Contains(u, "{{") {
		return badRequest("HTTP 请求地址须以 http:// 或 https:// 开头")
	}
	if len(u) > 2000 || len(h.Body) > 32768 {
		return badRequest("HTTP 地址或请求体过长")
	}
	method := strings.ToUpper(strings.TrimSpace(h.Method))
	if method != "" && method != "GET" && method != "POST" && method != "PUT" && method != "PATCH" && method != "DELETE" {
		return badRequest("不支持的 HTTP 请求方法")
	}
	if h.SaveAs != "" && !varNamePattern.MatchString(h.SaveAs) {
		return badRequest("响应存入变量名无效")
	}
	if h.SaveRegex != "" {
		if _, err := regexp.Compile(h.SaveRegex); err != nil {
			return badRequest("响应提取正则无效：" + err.Error())
		}
	}
	if h.TimeoutSeconds < 0 || h.TimeoutSeconds > 30 {
		return badRequest("HTTP 超时须在 0 至 30 秒")
	}
	return nil
}

type ValidationIssue struct {
	NodeID  string `json:"nodeId,omitempty"`
	Message string `json:"message"`
}

func validateWorkflowAll(graph Workflow, images []WorkflowImage, models ...WorkflowModel) []ValidationIssue {
	var issues []ValidationIssue
	addErr := func(err error) {
		if err == nil {
			return
		}
		if ne, ok := err.(nodeError); ok {
			issues = append(issues, ValidationIssue{NodeID: ne.nodeID, Message: ne.message})
		} else {
			issues = append(issues, ValidationIssue{Message: err.Error()})
		}
	}
	addErr(validateDraft(graph))
	if err := validateManifest(graph.Manifest); err != nil {
		addErr(badRequest("任务须填写唯一标识、名称和入口节点"))
	}
	expanded, err := expandSubflows(graph, false)
	if err != nil {
		addErr(err)
		return issues
	}
	addErr(validateWorkflowLinks(expanded, false))
	resources := map[string]bool{}
	for _, img := range images {
		resources[img.Name] = true
	}
	modelNames := workflowModelNames(models)
	defaultsByNode := resolveNodeDefaults(expanded)
	for _, node := range expanded.Nodes {
		effective, _ := applyNodeDefaults(node, defaultsByNode[node.ID])
		if _, err := buildNodePipeline(effective, resources, modelNames, false); err != nil {
			addErr(err)
		}
	}
	return issues
}

var varNamePattern = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]{0,47}$`)

type WorkflowVariable struct {
	Name  string `json:"name"`
	Value string `json:"value,omitempty"`
	Op    string `json:"op,omitempty"` // "set" (default) or "inc"
	Regex string `json:"regex,omitempty"`
}

func (v *WorkflowVariable) validate(incomplete bool) error {
	if v == nil {
		if incomplete {
			return nil
		}
		return badRequest("请填写变量配置")
	}
	name := strings.TrimSpace(v.Name)
	if !incomplete && name == "" {
		return badRequest("请填写变量名")
	}
	if name != "" && !varNamePattern.MatchString(name) {
		return badRequest("变量名须以字母或下划线开头，仅含字母、数字和下划线（最多 48 位）")
	}
	if len(v.Value) > 2000 {
		return badRequest("变量值不能超过 2000 字")
	}
	if v.Op != "" && v.Op != "set" && v.Op != "inc" {
		return badRequest("变量操作类型仅支持 set 或 inc")
	}
	if v.Regex != "" {
		if len(v.Regex) > 500 {
			return badRequest("变量提取正则过长")
		}
		if _, err := regexp.Compile(v.Regex); err != nil {
			return badRequest("变量提取正则无效：" + err.Error())
		}
	}
	return nil
}

func validateWorkflowDefaults(d *WorkflowDefaults) error {
	if d == nil {
		return nil
	}
	if d.Timeout != nil && (*d.Timeout < 0 || *d.Timeout > 120000) {
		return badRequest("默认后继识别超时须在 0 至 120000 毫秒")
	}
	if d.Attempts != nil && (*d.Attempts < 1 || *d.Attempts > 50) {
		return badRequest("默认识别尝试次数须在 1 至 50 次")
	}
	if d.IntervalMs != nil && (*d.IntervalMs < 0 || *d.IntervalMs > 60000) {
		return badRequest("默认重试间隔须在 0 至 60000 毫秒")
	}
	return nil
}

func mergeWorkflowDefaults(base, override *WorkflowDefaults) WorkflowDefaults {
	var out WorkflowDefaults
	if base != nil {
		out = *base
	}
	if override != nil {
		if override.Timeout != nil {
			out.Timeout = override.Timeout
		}
		if override.Attempts != nil {
			out.Attempts = override.Attempts
		}
		if override.IntervalMs != nil {
			out.IntervalMs = override.IntervalMs
		}
	}
	return out
}

func resolveNodeDefaults(graph Workflow) map[string]WorkflowDefaults {
	nodes := make(map[string]WorkflowNode, len(graph.Nodes))
	for _, n := range graph.Nodes {
		nodes[n.ID] = n
	}
	owners := map[string]map[int]bool{}
	for idx, task := range graph.Manifest.Tasks {
		if task.Entry == "" {
			continue
		}
		queue := []string{task.Entry}
		seen := map[string]bool{}
		for len(queue) > 0 {
			id := queue[0]
			queue = queue[1:]
			if seen[id] {
				continue
			}
			node, ok := nodes[id]
			if !ok {
				continue
			}
			seen[id] = true
			if owners[id] == nil {
				owners[id] = map[int]bool{}
			}
			owners[id][idx] = true
			for _, next := range node.outgoing() {
				if next != "" && !seen[next] {
					queue = append(queue, next)
				}
			}
		}
	}
	result := make(map[string]WorkflowDefaults, len(graph.Nodes))
	for _, n := range graph.Nodes {
		var taskDefaults *WorkflowDefaults
		if set := owners[n.ID]; len(set) == 1 {
			for idx := range set {
				taskDefaults = graph.TaskDefaults[graph.Manifest.Tasks[idx].ID]
			}
		}
		result[n.ID] = mergeWorkflowDefaults(graph.Defaults, taskDefaults)
	}
	return result
}

func applyNodeDefaults(n WorkflowNode, d WorkflowDefaults) (WorkflowNode, bool) {
	if n.Disabled || n.Action == "StopTask" || n.Loop != nil || n.listener() {
		return n, false
	}
	if n.Timeout == nil && d.Timeout != nil {
		v := *d.Timeout
		n.Timeout = &v
	}
	synthesizedPolicy := false
	if n.Policy != nil {
		cp := *n.Policy
		if cp.Attempts == 0 && d.Attempts != nil {
			cp.Attempts = *d.Attempts
		}
		if cp.Interval == 0 && d.IntervalMs != nil {
			cp.Interval = *d.IntervalMs
		}
		n.Policy = &cp
	} else if n.Recognition != "DirectHit" && n.Recognition != "" && d.Attempts != nil && *d.Attempts > 0 {
		interval := 300
		if d.IntervalMs != nil {
			interval = *d.IntervalMs
		}
		n.Policy = &RecognitionPolicy{
			Mode:     "step",
			Miss:     "stop",
			Attempts: *d.Attempts,
			Interval: interval,
		}
		synthesizedPolicy = true
	}
	return n, synthesizedPolicy
}
