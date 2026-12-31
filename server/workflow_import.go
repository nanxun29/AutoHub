package main

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"path"
	"slices"
	"sort"
	"strings"
)

func importWorkflow(data []byte) (Workflow, workflowAssets, error) {
	var graph Workflow
	var assets workflowAssets
	archive, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return graph, assets, badRequest("无法读取已发布的 ZIP")
	}
	files := slices.Clone(archive.File)
	sort.Slice(files, func(i, j int) bool { return files[i].Name < files[j].Name })
	locations := map[string]string{}
	rawNodes := map[string]json.RawMessage{}
	var incompatibilities []string
	var agentEntry string
	for _, file := range files {
		if file.FileInfo().IsDir() {
			continue
		}
		reader, err := file.Open()
		if err != nil {
			return graph, assets, err
		}
		data, err := io.ReadAll(reader)
		reader.Close()
		if err != nil || uint64(len(data)) != file.UncompressedSize64 {
			return graph, assets, badRequest(file.Name + "：文件读取失败")
		}
		switch {
		case file.Name == displayMarker || file.Name == runtimeMarker || file.Name == policyMarker || file.Name == appTestMarker || file.Name == installMarker || file.Name == coordinateMarker || file.Name == restoreAppMarker || file.Name == budgetMarker || file.Name == nestedLoopMarker || file.Name == loopScreenMarker || file.Name == interactiveMarker || file.Name == widgetMarker || file.Name == widgetV2Marker:
			continue
		case file.Name == agentMarker:
			agentEntry, err = parseAgentMarker(data)
			if err != nil {
				return graph, assets, badRequest(err.Error())
			}
		case isAgentArchivePath(file.Name):
			if graph.AgentFiles == nil {
				graph.AgentFiles = map[string]string{}
			}
			graph.AgentFiles[strings.TrimPrefix(file.Name, "agent/")] = string(data)
		case file.Name == "plugin.json":
			fields, err := workflowObject(data)
			if err != nil {
				return graph, assets, badRequest("plugin.json：" + err.Error())
			}
			if err := workflowFields(fields, "id", "name", "version", "description", "budgetSeconds", "display", "agent", "tasks", "defaults", "taskDefaults", "subflowGraph"); err != nil {
				return graph, assets, badRequest("plugin.json：" + err.Error())
			}
			var tasks []json.RawMessage
			if err := json.Unmarshal(fields["tasks"], &tasks); err != nil {
				return graph, assets, badRequest("plugin.json · tasks 无效")
			}
			for i, task := range tasks {
				values, err := workflowObject(task)
				if err == nil {
					err = workflowFields(values, "id", "name", "entry", "group", "defaultCheck")
				}
				if err != nil {
					return graph, assets, badRequest(fmt.Sprintf("plugin.json · tasks[%d]：%s", i, err))
				}
			}
			var pkg struct {
				Manifest
				Defaults     *WorkflowDefaults            `json:"defaults,omitempty"`
				TaskDefaults map[string]*WorkflowDefaults `json:"taskDefaults,omitempty"`
				SubflowGraph *packagedSubflowGraph        `json:"subflowGraph,omitempty"`
			}
			if err := json.Unmarshal(data, &pkg); err != nil {
				return graph, assets, badRequest("plugin.json：字段格式无效")
			}
			graph.Manifest = pkg.Manifest
			graph.Defaults = pkg.Defaults
			graph.TaskDefaults = pkg.TaskDefaults
			if pkg.SubflowGraph != nil && len(pkg.SubflowGraph.Subflows) > 0 {
				graph.Nodes = pkg.SubflowGraph.Nodes
				graph.Subflows = pkg.SubflowGraph.Subflows
			}
		case strings.HasPrefix(file.Name, "image/"):
			image, err := decodeWorkflowImage(strings.TrimPrefix(file.Name, "image/"), data)
			if err != nil {
				return graph, assets, badRequest(file.Name + "：" + err.Error())
			}
			assets.Images = append(assets.Images, image)
		case strings.HasPrefix(file.Name, "model/"):
			kind, name, ok := modelArchivePath(file.Name)
			if !ok || !validResource(kind, data) {
				return graph, assets, badRequest(file.Name + "：资源路径或内容无效")
			}
			assets.Models = append(assets.Models, WorkflowModel{Kind: kind, Name: name, Content: data, Size: int64(len(data))})
		case strings.HasPrefix(file.Name, "pipeline/") && strings.HasSuffix(file.Name, ".json"):
			if strings.EqualFold(path.Base(file.Name), "default_pipeline.json") {
				return graph, assets, badRequest(file.Name + "：不支持全局 Pipeline 默认配置")
			}
			nodes, err := workflowObject(data)
			if err != nil {
				return graph, assets, badRequest(file.Name + "：" + err.Error())
			}
			for _, id := range sortedWorkflowKeys(nodes) {
				location := file.Name + " · " + id
				if previous := locations[id]; previous != "" {
					return graph, assets, badRequest(location + "：节点重复，首次定义在 " + previous)
				}
				rawNodes[id] = nodes[id]
				locations[id] = location
			}
		default:
			return graph, assets, badRequest(file.Name + "：文件类型不支持转换")
		}
	}
	if agentEntry != "" {
		if graph.Manifest.Agent != nil && graph.Manifest.Agent.Entry != "" && strings.TrimSpace(graph.Manifest.Agent.Entry) != agentEntry {
			return graph, assets, badRequest("Python Agent 入口与 plugin.json 不一致")
		}
		graph.Manifest.Agent = &AgentConfig{Entry: agentEntry}
	}
	if len(graph.Subflows) > 0 {
		if _, err := compileWorkflow(graph, assets.Images, assets.Models...); err != nil {
			return graph, assets, err
		}
		return graph, assets, nil
	}
	nodes, loops, returns, err := collapseWorkflowLoops(rawNodes)
	if err != nil {
		return graph, assets, badRequest(err.Error())
	}
	for _, id := range sortedWorkflowKeys(nodes) {
		node, err := readPipelineNodeWithAgent(id, nodes[id], false, agentEntry != "" && len(graph.AgentFiles) > 0)
		if err != nil {
			incompatibilities = append(incompatibilities, locations[id]+"："+err.Error())
			continue
		}
		if loop, exists := loops[id]; exists {
			node.Loop = &loop
		}
		node.ReturnTo, node.BreakLoop = returns[id].owner, returns[id].stop
		graph.Nodes = append(graph.Nodes, node)
	}
	if len(incompatibilities) > 0 {
		return graph, assets, badRequest(strings.Join(incompatibilities, "\n"))
	}
	if raw, ok := strings.CutPrefix(archive.Comment, workflowLabelsPrefix); ok {
		labels := strings.Split(raw, "\n")
		if len(labels) == len(rawNodes) && locationsAreGenerated(locations) {
			byID := map[string]string{}
			for i, id := range sortedWorkflowKeys(rawNodes) {
				byID[id] = labels[i]
			}
			for i := range graph.Nodes {
				graph.Nodes[i].Label = byID[graph.Nodes[i].ID]
			}
		}
	}
	resources := map[string]bool{}
	for _, image := range assets.Images {
		resources[image.Name] = true
	}
	for _, node := range graph.Nodes {
		for _, target := range node.outgoing() {
			if target != "" && nodes[target] == nil {
				return graph, assets, badRequest(fmt.Sprintf("%s：找不到后继节点 %q", locations[node.ID], target))
			}
		}
		if _, err := nodePipeline(node, resources, workflowModelNames(assets.Models)); err != nil {
			return graph, assets, badRequest(locations[node.ID] + "：" + err.Error())
		}
	}
	if _, err := compileWorkflow(graph, assets.Images, assets.Models...); err != nil {
		return graph, assets, err
	}
	if len(loops) != 0 {
		if err := verifyWorkflowLoopHelpers(graph, rawNodes, nil); err != nil {
			return graph, assets, badRequest(err.Error())
		}
	}
	layoutWorkflow(&graph)
	return graph, assets, nil
}

func locationsAreGenerated(locations map[string]string) bool {
	for _, location := range locations {
		if !strings.HasPrefix(location, "pipeline/workflow.json · ") {
			return false
		}
	}
	return true
}

func workflowObject(data []byte) (map[string]json.RawMessage, error) {
	reader := json.NewDecoder(bytes.NewReader(data))
	start, err := reader.Token()
	if err != nil || start != json.Delim('{') {
		return nil, fmt.Errorf("必须为 JSON 对象")
	}
	fields := map[string]json.RawMessage{}
	for reader.More() {
		token, err := reader.Token()
		if err != nil {
			return nil, fmt.Errorf("JSON 字段无效")
		}
		key, ok := token.(string)
		if !ok {
			return nil, fmt.Errorf("JSON 字段无效")
		}
		if _, exists := fields[key]; exists {
			return nil, fmt.Errorf("重复字段 %q", key)
		}
		var value json.RawMessage
		if err := reader.Decode(&value); err != nil {
			return nil, fmt.Errorf("%s 格式无效", key)
		}
		fields[key] = value
	}
	if _, err := reader.Token(); err != nil {
		return nil, fmt.Errorf("JSON 对象不完整")
	}
	if _, err := reader.Token(); err != io.EOF {
		return nil, fmt.Errorf("JSON 对象后有额外内容")
	}
	return fields, nil
}

func sortedWorkflowKeys(fields map[string]json.RawMessage) []string {
	keys := make([]string, 0, len(fields))
	for key := range fields {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return keys
}

func workflowFields(fields map[string]json.RawMessage, allowed ...string) error {
	var unsupported []string
	for _, key := range sortedWorkflowKeys(fields) {
		if !slices.Contains(allowed, key) {
			unsupported = append(unsupported, fmt.Sprintf("%q", key))
		}
		if bytes.Equal(fields[key], []byte("null")) {
			return fmt.Errorf("%s：不支持 null", key)
		}
	}
	if len(unsupported) > 0 {
		return fmt.Errorf("不支持字段 %s", strings.Join(unsupported, "、"))
	}
	return nil
}

func importNode(id string, data []byte) (WorkflowNode, error) {
	return readPipelineNode(id, data, false)
}

func readPipelineNode(id string, data []byte, incomplete bool) (WorkflowNode, error) {
	return readPipelineNodeWithAgent(id, data, incomplete, false)
}

func readPipelineNodeWithAgent(id string, data []byte, incomplete, hasAgent bool) (WorkflowNode, error) {
	node := WorkflowNode{ID: id, Label: id, Recognition: "DirectHit", Action: "DoNothing"}
	fields, err := workflowObject(data)
	if err != nil {
		return node, err
	}
	read := func(name string, dst any) error {
		if value, exists := fields[name]; exists && (bytes.Equal(value, []byte("null")) || json.Unmarshal(value, dst) != nil) {
			return fmt.Errorf("%s：字段格式不支持", name)
		}
		return nil
	}
	recoFields, err := importRecognition(fields, &node, 0, incomplete)
	if err != nil {
		return node, err
	}
	if err := read("action", &node.Action); err != nil {
		return node, err
	}
	params := map[string]any{"timeout": &node.Timeout, "post_wait_freezes": &node.StableMs}
	allowed := append(recoFields, "action", "next", "on_error")
	params["post_delay"] = &node.PostDelay
	if raw, exists := fields["attach"]; exists {
		attach, parseErr := workflowObject(raw)
		if parseErr != nil {
			return node, parseErr
		}
		if flag, ok := attach["autohubDisabled"]; ok {
			var dis bool
			if json.Unmarshal(flag, &dis) != nil {
				return node, fmt.Errorf("禁用标记无效")
			}
			node.Disabled = dis
			delete(attach, "autohubDisabled")
		}
		if flag, ok := attach["autohubReuse"]; ok {
			var reuse bool
			if json.Unmarshal(flag, &reuse) != nil {
				return node, fmt.Errorf("画面复用标记无效")
			}
			node.ReuseScreen = reuse
			delete(attach, "autohubReuse")
		}
		if flag, ok := attach["autohubHooks"]; ok {
			obj, err := workflowObject(flag)
			if err != nil || workflowFields(obj, "before", "after", "failure", "checkpoint") != nil || json.Unmarshal(flag, &node.Hooks) != nil || node.Hooks == nil {
				return node, fmt.Errorf("执行钩子无效")
			}
			delete(attach, "autohubHooks")
		}
		if flag, ok := attach["autohubSaveAs"]; ok {
			var name string
			if json.Unmarshal(flag, &name) != nil {
				return node, fmt.Errorf("变量名无效")
			}
			node.SaveAs = name
			delete(attach, "autohubSaveAs")
		}
		if flag, ok := attach["autohubSaveRegex"]; ok {
			var pattern string
			if json.Unmarshal(flag, &pattern) != nil {
				return node, fmt.Errorf("变量提取正则无效")
			}
			node.SaveRegex = pattern
			delete(attach, "autohubSaveRegex")
		}
		defaultPolicy := false
		if flag, ok := attach["autohubDefaultPolicy"]; ok {
			_ = json.Unmarshal(flag, &defaultPolicy)
			delete(attach, "autohubDefaultPolicy")
		}
		if flag, ok := attach["autohubPolicy"]; ok {
			fields, e := workflowObject(flag)
			if e != nil || workflowFields(fields, "verify", "mode", "miss", "onMiss", "attempts", "backoffMaxMs", "intervalMs", "timeoutMs", "maxHits", "cooldownMs", "cases") != nil || json.Unmarshal(flag, &node.Policy) != nil || node.Policy == nil {
				return node, fmt.Errorf("识别策略无效")
			}
			if cases, ok := fields["cases"]; ok {
				if err := importCases(cases, node.Policy, incomplete); err != nil {
					return node, err
				}
			}
			if defaultPolicy {
				node.Policy = nil
			}
			delete(attach, "autohubPolicy")
		}
		if len(attach) > 0 {
			node.Coordinates, err = readRelativePositions(json.RawMessage(encoded(attach)))
		}
		if err != nil {
			return node, fmt.Errorf("attach：%w", err)
		}
		allowed = append(allowed, "attach")
	}
	switch node.Action {
	case "DoNothing", "":
		node.Action = "DoNothing"
		if rawDelay, hasDelay := fields["post_delay"]; hasDelay {
			var ms int
			if json.Unmarshal(rawDelay, &ms) != nil || ms < 0 {
				return node, fmt.Errorf("post_delay 无效")
			}
			if ms >= 100 {
				node.Action = "Sleep"
				node.Duration = &ms
				delete(params, "post_delay")
			}
			allowed = append(allowed, "post_delay")
		}
	case "Click":
		allowed = append(allowed, "target")
	case "LongPress":
		allowed = append(allowed, "target")
		params["duration"] = &node.Duration
	case "Swipe":
		params["begin"], params["end"], params["duration"] = &node.Begin, &node.End, &node.Duration
	case "StartApp", "StopApp":
		params["package"] = &node.Package
	case "ClickKey":
		allowed = append(allowed, "key")
	case "InputText":
		params["input_text"] = &node.InputText
	case "MultiSwipe":
		allowed = append(allowed, "swipes")
	case "Custom":
		var name string
		if err := read("custom_action", &name); err != nil || strings.TrimSpace(name) == "" {
			return node, fmt.Errorf("自定义动作名称无效")
		}
		if name != interactiveActionName && name != appTestAction && name != installAction && name != sleepAction && name != aiActAction && name != setVarAction && name != restoreAppAction && name != "AutoHubVerifyChangeV1" && name != wakeUpAction && name != screenOffAction && name != clearInputAction && name != typeKeysAction && name != webViewAction && name != httpRequestAction && name != sharedVarAction {
			if hasAgent {
				node.CustomAction = name
				allowed = append(allowed, "custom_action")
				params["custom_action_param"] = &node.CustomActionParam
				break
			}
			return node, fmt.Errorf("不支持的自定义动作")
		}
		allowed = append(allowed, "custom_action", "custom_action_param")
		if name == "AutoHubVerifyChangeV1" {
			var cfg struct {
				Package   string
				TimeoutMs int
			}
			if read("custom_action_param", &cfg) != nil {
				return node, fmt.Errorf("验证参数无效")
			}
			node.Action = "VerifyChange"
			node.Package = cfg.Package
			node.VerifyMs = cfg.TimeoutMs
			break
		}
		if name == restoreAppAction {
			var config struct {
				Package string `json:"package"`
				LaunchOptions
			}
			var params map[string]json.RawMessage
			if read("custom_action_param", &params) == nil && params["foregroundMs"] != nil {
				if len(params) != 5 || read("custom_action_param", &config) != nil {
					return node, fmt.Errorf("启动参数无效")
				}
				node.Action = "StartApp"
				node.Package = config.Package
				node.Launch = &config.LaunchOptions
				break
			}
			var arg map[string]string
			if err := read("custom_action_param", &arg); err != nil || len(arg) != 1 || (!incomplete && !validAndroidPackage(arg["package"])) {
				return node, fmt.Errorf("应用恢复参数无效")
			}
			node.Action = "RestoreApp"
			node.Package = arg["package"]
			break
		}
		if name == wakeUpAction {
			var wp struct {
				Pin string `json:"pin"`
			}
			_ = read("custom_action_param", &wp)
			node.Action = "WakeUp"
			node.InputText = wp.Pin
			break
		}
		if name == screenOffAction {
			node.Action = "ScreenOff"
			break
		}
		if name == clearInputAction {
			node.Action = "ClearInput"
			break
		}
		if name == typeKeysAction {
			var tk struct {
				Text string `json:"text"`
			}
			if err := read("custom_action_param", &tk); err != nil {
				return node, fmt.Errorf("逐键输入参数无效")
			}
			node.Action = "TypeKeys"
			node.InputText = tk.Text
			break
		}
		if name == webViewAction {
			var wv WorkflowWebView
			if err := read("custom_action_param", &wv); err != nil || wv.validate(incomplete) != nil {
				return node, fmt.Errorf("WebView 操作参数无效")
			}
			node.Action = "WebView"
			node.WebView = &wv
			break
		}
		if name == httpRequestAction {
			var h WorkflowHTTP
			if err := read("custom_action_param", &h); err != nil || h.validate(incomplete) != nil {
				return node, fmt.Errorf("HTTP 请求参数无效")
			}
			node.Action = "HttpRequest"
			node.HTTP = &h
			break
		}
		if name == sharedVarAction {
			var sv WorkflowSharedVar
			if err := read("custom_action_param", &sv); err != nil || sv.validate(incomplete) != nil {
				return node, fmt.Errorf("共享变量参数无效")
			}
			node.Action = "SharedVar"
			node.SharedVar = &sv
			break
		}
		if name == setVarAction {
			var v WorkflowVariable
			if err := read("custom_action_param", &v); err != nil || v.validate(incomplete) != nil {
				return node, fmt.Errorf("变量设置参数无效")
			}
			node.Action = "SetVariable"
			node.Variable = &v
			break
		}
		if name == aiActAction {
			var ai WorkflowAIAct
			if err := read("custom_action_param", &ai); err != nil {
				return node, fmt.Errorf("AI 操作参数无效")
			}
			if ai.MaxSteps == 0 {
				ai.MaxSteps = 3
			}
			node.Action = "AIAct"
			node.AI = &ai
			break
		}
		if name == sleepAction {
			var sp struct {
				MinMs int `json:"minMs"`
				MaxMs int `json:"maxMs"`
			}
			if err := read("custom_action_param", &sp); err != nil {
				return node, fmt.Errorf("等待参数无效")
			}
			node.Action = "Sleep"
			node.Duration = &sp.MinMs
			if sp.MaxMs > sp.MinMs {
				node.DurationMax = &sp.MaxMs
			}
			break
		} else if name == appTestAction || name == installAction {
			var params appTestParams
			obj, err := workflowObject(fields["custom_action_param"])
			if err != nil || workflowFields(obj, "operation", "package", "install") != nil || read("custom_action_param", &params) != nil || !params.valid(incomplete) {
				return node, fmt.Errorf("应用测试动作或包名无效")
			}
			if (params.Install != nil) != (name == installAction) || params.Install != nil && (params.Operation != "InstallApp" || params.Install.validate(incomplete) != nil) {
				return node, fmt.Errorf("安装来源无效")
			}
			node.Install = params.Install
			node.Action, node.Package = params.Operation, params.Package
			break
		}
		data := &WorkflowIntervention{}
		if err := read("custom_action_param", data); err != nil {
			return node, err
		}
		node.Intervention = data
		if data.Mode == "qr" {
			node.Action = "NotifyQR"
		} else {
			node.Action = "WaitForOperator"
		}
		if err := data.validate(node.Action, incomplete); err != nil {
			return node, err
		}
	case "StopTask":
	default:
		return node, fmt.Errorf("action：不支持 %q", node.Action)
	}
	for _, name := range sortedWorkflowKeys(fields) {
		if dst, exists := params[name]; exists {
			if err := read(name, dst); err != nil {
				return node, err
			}
		}
	}
	for name := range params {
		allowed = append(allowed, name)
	}
	if err := workflowFields(fields, allowed...); err != nil {
		return node, err
	}
	if value, exists := fields["key"]; exists {
		var code int
		if json.Unmarshal(value, &code) == nil {
			node.KeyCodes = []int{code}
		} else if err := read("key", &node.KeyCodes); err != nil {
			return node, err
		}
	}
	if value, exists := fields["swipes"]; exists {
		var err error
		node.Swipes, err = importSwipes(value, incomplete || len(node.Coordinates) > 0)
		if err != nil {
			return node, err
		}
	}
	if value, exists := fields["target"]; exists && !bytes.Equal(value, []byte("true")) {
		if err := read("target", &node.Target); err != nil {
			return node, err
		}
		if !incomplete && !coordinate(node.Target) {
			return node, fmt.Errorf("target：只支持固定坐标 [X, Y]")
		}
	}
	for _, key := range []string{"next", "on_error"} {
		value, exists := fields[key]
		if !exists {
			continue
		}
		var id string
		var targets []string
		if json.Unmarshal(value, &id) == nil {
			targets = []string{id}
		} else if json.Unmarshal(value, &targets) != nil || key == "on_error" && len(targets) > 1 {
			return node, fmt.Errorf("%s：后继节点格式不支持", key)
		}
		for i, target := range targets {
			if clean, jump := strings.CutPrefix(target, jumpBackPrefix); jump {
				targets[i], target = clean, clean
				if key == "next" {
					node.JumpBack = append(node.JumpBack, clean)
				} else {
					node.ErrorJumpBack = true
				}
			}
			if target == "" || strings.ContainsAny(target, "[]") {
				return node, fmt.Errorf("%s：不支持空名称或流程指令 %q", key, target)
			}
		}
		if key == "next" {
			node.setNext(targets)
		} else if len(targets) > 0 {
			node.OnError = targets[0]
		}
	}
	return node, nil
}

func importSwipes(raw json.RawMessage, incomplete bool) ([]WorkflowSwipe, error) {
	var list []json.RawMessage
	if err := json.Unmarshal(raw, &list); err != nil || (!incomplete && len(list) == 0) || len(list) > 16 {
		return nil, fmt.Errorf("swipes：须包含 1 至 16 条轨迹")
	}
	swipes := make([]WorkflowSwipe, len(list))
	for i, item := range list {
		fields, err := workflowObject(item)
		if err == nil {
			err = workflowFields(fields, "begin", "end", "starting", "duration")
		}
		if err != nil {
			return nil, fmt.Errorf("swipes[%d]：%w", i, err)
		}
		for _, key := range []string{"begin", "end"} {
			if _, exists := fields[key]; incomplete && !exists {
				continue
			}
			var pair []*int
			if err := json.Unmarshal(fields[key], &pair); err != nil || len(pair) != 2 || pair[0] == nil || pair[1] == nil {
				return nil, fmt.Errorf("swipes[%d] · %s：只支持固定坐标 [X, Y]", i, key)
			}
		}
		for _, key := range []string{"starting", "duration"} {
			if value, exists := fields[key]; exists && json.Unmarshal(value, new(int)) != nil {
				return nil, fmt.Errorf("swipes[%d] · %s：只支持单个整数", i, key)
			}
		}
		if err := json.Unmarshal(item, &swipes[i]); err != nil {
			return nil, fmt.Errorf("swipes[%d]：轨迹格式无效", i)
		}
	}
	return swipes, nil
}

func layoutWorkflow(graph *Workflow) {
	indices := map[string]int{}
	for i, node := range graph.Nodes {
		indices[node.ID] = i
	}
	rows, placed := map[int]int{}, map[string]bool{}
	var place func(string, int)
	place = func(id string, depth int) {
		if id == "" || placed[id] {
			return
		}
		placed[id] = true
		node := &graph.Nodes[indices[id]]
		node.X, node.Y = float64(depth*245), float64(rows[depth]*140)
		rows[depth]++
		for _, next := range node.outgoing() {
			place(next, depth+1)
		}
	}
	for _, task := range graph.Manifest.Tasks {
		place(task.Entry, 0)
	}
	for _, node := range graph.Nodes {
		place(node.ID, 0)
	}
}
