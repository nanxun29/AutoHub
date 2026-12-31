package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"
)

type toolPolicy struct {
	schema    aiToolDefinition
	parallel  bool
	resources []string
	timeout   time.Duration
}
type toolRegistry map[string]toolPolicy

func registerTools(defs []aiToolDefinition, plugin, device string) toolRegistry {
	reg := toolRegistry{}
	for _, d := range defs {
		p := toolPolicy{schema: d, timeout: 15 * time.Second}
		switch d.Function.Name {
		case "spawn_agent", "parallel_review":
			p.timeout = 120 * time.Second
		case "search_docs", "search_runs", "search_project", "search_templates", "get_recent_runs":
			p.parallel = true
		case "web_search":
			p.timeout = 65 * time.Second
			p.parallel = true
		case "copy_template", "save_template_image":
			p.resources = []string{"plugin/" + plugin}
			p.timeout = 30 * time.Second
		case "crop_template_image":
			p.resources = []string{"plugin/" + plugin, "device/" + device}
			p.timeout = 30 * time.Second
		case "device_shell":
			p.timeout = 60 * time.Second
		case "device_display", "get_runtime_environment", "get_execution_state", "recover_device", "get_display_state", "get_foreground_app", "inspect_coordinates", "diagnose_run":
			p.resources = []string{"device/" + device}
			p.timeout = 15 * time.Second
		case "plugin_upstream":
			p.resources = []string{"plugin/" + plugin}
			p.timeout = 150 * time.Second
		case "inspect_mfw_project":
			p.parallel = true
			p.timeout = 60 * time.Second
		case "import_mfw_to_draft":
			p.resources = []string{"plugin/" + plugin}
			p.timeout = 60 * time.Second
		case "convert_mfw_project":
			p.timeout = 90 * time.Second
		case "list_orchestrations":
			p.parallel = true
			p.timeout = 15 * time.Second
		case "save_orchestration", "stop_orchestration_run", "shared_var":
			p.timeout = 20 * time.Second
		case "run_orchestration":
			p.timeout = 180 * time.Second
		case "sandbox_exec", "sandbox_write_file":
			p.resources = []string{"sandbox/default"}
			p.timeout = 60 * time.Second
		case "sandbox_read_file":
			p.parallel = true
			p.timeout = 20 * time.Second
		case "run_draft_debug":
			p.resources = []string{"device/" + device}
			p.timeout = 120 * time.Second
		case "capture_widgets", "capture_ocr", "capture_webview_dom", "device_action", "webview_action", "list_apps", "test_recognition":
			p.resources = []string{"device/" + device}
			p.timeout = 30 * time.Second
		default:
			if isWorkflowMutationTool(d.Function.Name) {
				p.resources = []string{"plugin/" + plugin}
			}
		}
		reg[d.Function.Name] = p
	}
	return reg
}
func (p toolPolicy) budget(call aiToolCall) time.Duration {
	if call.Tool == "run_draft_debug" && strings.TrimSpace(call.VerifyText) != "" {
		// Allow final OCR (25s) after the device has finished its own run budget.
		call.VerifyText = ""
		return p.budget(call) + 30*time.Second
	}
	if call.TimeoutSec > 0 {
		return time.Duration(call.TimeoutSec+15) * time.Second
	}
	if p.timeout > 0 {
		switch p.schema.Function.Name {
		case "device_shell", "sandbox_exec", "run_draft_debug":
			return p.timeout + 15*time.Second
		default:
			return p.timeout
		}
	}
	return 0
}

// Scope the locks to the resource, not the chat. All compound acquisitions
// use plugin before device. Canceled waiters never dispatch the tool.
var resourceLocks sync.Map

func acquireResources(ctx context.Context, keys []string) (func(), error) {
	var held []chan struct{}
	release := func() {
		for i := len(held) - 1; i >= 0; i-- {
			<-held[i]
		}
	}
	for _, key := range keys {
		v, _ := resourceLocks.LoadOrStore(key, make(chan struct{}, 1))
		ch := v.(chan struct{})
		select {
		case ch <- struct{}{}:
			held = append(held, ch)
		case <-ctx.Done():
			release()
			return nil, ctx.Err()
		}
	}
	if err := ctx.Err(); err != nil {
		release()
		return nil, err
	}
	return release, nil
}

type agentExecutor struct {
	failures                    *sync.Map // shared with this turn's background workers
	upstreamSynced              bool
	cb                          aiAssistCallbacks
	deviceCtx                   *aiAssistDeviceContext
	action                      string
	readOnlyMode                bool
	graph                       Workflow
	images                      []WorkflowImage
	models                      []WorkflowModel
	mutated, hadIssue, repaired bool
	summary                     string
	reg                         toolRegistry
}

func (e *agentExecutor) failureKey(call aiToolCall) string {
	var revision int64
	if w := e.cb.Workspace; w != nil {
		revision = w.revision
	}
	return fmt.Sprintf("%s/%d/%s/%s/%s", call.Tool, revision, fingerprint(encoded(e.graph)), resourceFingerprint(e.images, e.models), call.DebugNode)
}

func (e *agentExecutor) execute(ctx context.Context, call aiToolCall) aiToolOutput {
	p, ok := e.reg[call.Tool]
	if !ok {
		return toolAnswer("", fmt.Errorf("未授权或不可用的工具 %s", call.Tool))
	}
	if e.failures != nil && (call.Tool == "run_draft_debug" || call.Tool == "import_mfw_to_draft") {
		if cached, ok := e.failures.Load(e.failureKey(call)); ok {
			out := cached.(aiToolOutput)
			out.TextForLLM = "已跳过重复请求。" + out.TextForLLM
			return out
		}
	}
	if w := e.cb.Workspace; w != nil && w.turn != nil {
		switch call.Tool {
		case "list_jobs", "get_job", "control_job", "read_job_output", "wait_jobs", "monitor":
			if call.Tool == "control_job" {
				if j := w.turn.srv.jobs.find(w.turn.key, call.JobID); j != nil {
					j.mu.Lock()
					dev := j.view.Device
					j.mu.Unlock()
					if dev != "" && (e.deviceCtx == nil || !e.deviceCtx.AllowControl || e.targetID(aiToolCall{DeviceID: dev}) != dev) {
						return toolAnswer("", badRequest("未授权控制该设备"))
					}
				}
			}
			return w.turn.tool(ctx, call, e.readOnlyMode)
		}
		if mode := jobMode(call.Tool); mode != "" && (call.Tool != "plugin_upstream" || call.Op == "check" || call.Op == "apply") {
			return e.schedule(ctx, call, p, mode)
		}
	}
	return e.executeNow(ctx, call, p)
}
func (e *agentExecutor) executeNow(ctx context.Context, call aiToolCall, p toolPolicy) aiToolOutput {
	toolCtx := ctx
	var cancel context.CancelFunc = func() {}
	limit := p.budget(call)
	if limit > 0 {
		toolCtx, cancel = context.WithTimeout(ctx, limit)
	}
	defer cancel()
	keys := append([]string(nil), p.resources...)
	dev := e.targetID(call)
	if dev != "" {
		for i, k := range keys {
			if strings.HasPrefix(k, "device/") {
				keys[i] = "device/" + dev
			}
		}
		switch call.Tool {
		case "run_draft_debug":
			keys = []string{"device/" + dev}
		case "capture_widgets", "capture_ocr", "test_recognition", "get_execution_state", "get_runtime_environment", "get_foreground_app", "diagnose_run", "get_display_state", "inspect_coordinates":
			keys = []string{"observe/" + dev}
			if w := e.cb.Workspace; w != nil && w.turn != nil {
				toolCtx = context.WithValue(toolCtx, observeKey{}, w.turn)
			}
		case "device_shell", "device_action", "webview_action", "device_display", "recover_device":
			if w := e.cb.Workspace; w != nil && w.turn != nil && w.turn.srv.jobs.runningDevice(dev) {
				return toolAnswer("", badRequest("试跑占用设备，请先停止并等待确认"))
			}
			keys = []string{"device/" + dev}
		}
	}
	release, err := acquireResources(toolCtx, keys)
	if err != nil {
		return toolAnswer("", err)
	}
	defer release()
	if e.cb.Workspace != nil && e.cb.Workspace.run != nil && e.cb.Workspace.run.hasInput() {
		return toolAnswer("", fmt.Errorf("用户已追加指令，暂缓执行"))
	}
	if toolCtx.Err() != nil {
		return toolAnswer("", toolCtx.Err())
	}
	out := e.dispatch(toolCtx, call)
	if toolCtx.Err() == context.DeadlineExceeded && call.Tool != "run_draft_debug" {
		effectiveSec := call.TimeoutSec
		if effectiveSec <= 0 {
			if p.timeout > 0 {
				effectiveSec = int(p.timeout / time.Second)
			} else {
				effectiveSec = int(limit / time.Second)
			}
		}
		return toolAnswer("", fmt.Errorf("%s 执行超时（%ds）", call.Tool, effectiveSec))
	}
	return out
}

// Only pre-dispatch a contiguous group of read-only tools. Deliver outcomes
// in the model's order and never cross a mutation, question or invalid call.
func (e *agentExecutor) reads(ctx context.Context, wire []aiWireToolCall, limit int) []aiToolOutput {
	var calls []aiToolCall
	web := false
	for _, tc := range wire {
		name := strings.ToLower(strings.TrimSpace(tc.Function.Name))
		if len(calls) >= min(4, limit) || !e.reg[name].parallel || name == "web_search" && web {
			break
		}
		var call aiToolCall
		if json.Unmarshal([]byte(tc.Function.Arguments), &call) != nil {
			break
		}
		call.Tool = name
		calls = append(calls, call)
		web = web || name == "web_search"
	}
	if len(calls) < 2 {
		return nil
	}
	out := make([]aiToolOutput, len(calls))
	var group sync.WaitGroup
	for i, call := range calls {
		group.Add(1)
		go func() { defer group.Done(); out[i] = e.execute(ctx, call) }()
	}
	group.Wait()
	return out
}

func (e *agentExecutor) dispatch(toolCtx context.Context, call aiToolCall) aiToolOutput {
	cb, readOnlyMode, action, deviceCtx := e.cb, e.readOnlyMode, e.action, e.deviceCtx
	var toolOut aiToolOutput
	if call.Tool == "plugin_upstream" {
		return e.upstreamTool(toolCtx, call)
	}
	if call.Tool == "import_mfw_to_draft" {
		if readOnlyMode {
			msg := fmt.Sprintf("当前处于 /%s 只读模式，不允许导入修改画布。", action)
			toolOut = aiToolOutput{OK: false, Summary: "只读模式已拦截", TextForLLM: msg}
		} else {
			cached, err := resolveMfwSource(toolCtx, call.ImportToken, call.GithubURL, call.Ref)
			if err != nil {
				toolOut = toolAnswer("", err)
			} else {
				req := mfwImportDraftRequest{
					ImportToken:       cached.Token,
					Groups:            call.Groups,
					Tasks:             call.Tasks,
					Options:           call.OptionValues,
					DisplayMode:       call.DisplayMode,
					IncludeAgent:      call.IncludeAgent,
					PruneUnusedImages: call.PruneUnusedImages,
				}
				candidate := cloneWorkflow(e.graph)
				res := importMfwTasksIntoWorkflow(cached.Parsed, &candidate, req)
				if len(res.ImportedTasks) == 0 {
					toolOut = aiToolOutput{
						OK:         false,
						Summary:    "未匹配到可导入任务",
						TextForLLM: fmt.Sprintf("未能导入任何任务（跳过：%s）。请检查 groups/tasks 名称或先调用 inspect_mfw_project 查看准确任务名。", strings.Join(res.SkippedTasks, "、")),
					}
				} else {
					prepared := &preparedImport{candidate, res, cached, req, fingerprint(encoded(e.graph))}
					if job := jobFrom(toolCtx); job != nil {
						job.prepared = func(ctx context.Context, live *agentExecutor) aiToolOutput { return live.commitImport(ctx, prepared) }
						return toolAnswer("转换完成，等待校验草稿", nil)
					}
					return e.commitImport(toolCtx, prepared)
				}
			}
		}
	} else if cb.Workspace != nil && cb.Workspace.handles(call.Tool) {
		var img WorkflowImage
		img, toolOut = cb.Workspace.execute(toolCtx, call, e.graph, readOnlyMode)
		if img.Name != "" && toolOut.OK {
			e.images = append(e.images, img)
		}
	} else if call.Tool == "validate_workflow" {
		if _, err := compileWorkflow(e.graph, e.images, e.models...); err != nil {
			toolOut = aiToolOutput{
				OK:         false,
				Summary:    "校验未通过",
				TextForLLM: fmt.Sprintf("当前画布（共 %d 个节点）校验未通过：%s", len(e.graph.Nodes), err.Error()),
			}
		} else {
			toolOut = aiToolOutput{
				OK:         true,
				Summary:    fmt.Sprintf("校验通过（共 %d 个节点）", len(e.graph.Nodes)),
				TextForLLM: fmt.Sprintf("当前画布（共 %d 个节点）校验通过，无结构或参数错误。", len(e.graph.Nodes)),
			}
		}
	} else if call.Tool == "get_recent_runs" {
		if cb.FetchRecentRuns != nil {
			toolOut = cb.FetchRecentRuns(toolCtx, call.Limit)
		} else {
			toolOut = aiToolOutput{OK: false, Summary: "暂不可用", TextForLLM: "当前环境不支持读取运行记录。"}
		}
	} else if call.Tool == "test_recognition" {
		if cb.TestRecognition == nil {
			toolOut = aiToolOutput{OK: false, Summary: "未关联真机", TextForLLM: "当前未关联在线真机，无法测试识别规则。"}
		} else {
			var target WorkflowNode
			found := false
			if call.Node != nil && strings.TrimSpace(call.Node.Recognition) != "" {
				target = *call.Node
				found = true
			} else if nid := strings.TrimSpace(call.NodeID); nid != "" {
				for _, n := range e.graph.Nodes {
					if n.ID == nid {
						target = n
						found = true
						break
					}
				}
				if !found {
					toolOut = aiToolOutput{OK: false, Summary: "节点不存在", TextForLLM: fmt.Sprintf("当前画布中找不到节点 id=%q。", nid)}
				}
			} else {
				toolOut = aiToolOutput{OK: false, Summary: "缺少参数", TextForLLM: "请传入 nodeId（当前画布节点 ID）或 node（临时识别配置）。"}
			}
			if found {
				fresh := true
				if call.Fresh != nil {
					fresh = *call.Fresh
				}
				toolOut = cb.TestRecognition(withAssistTargetDevice(toolCtx, call.DeviceID), target, fresh)
			}
		}
	} else if call.Tool == "run_draft_debug" {
		if readOnlyMode {
			msg := fmt.Sprintf("当前处于 /%s 只读模式，禁止在真机上试跑草稿。", action)
			toolOut = aiToolOutput{OK: false, Summary: "只读模式已拦截", TextForLLM: msg}
		} else if deviceCtx == nil || !deviceCtx.AllowControl {
			toolOut = aiToolOutput{OK: false, Summary: "未授权操控真机", TextForLLM: "请先关联真机并开启「允许 AI 操控真机」后再试跑草稿。"}
		} else if cb.RunDraftDebug != nil {
			toolOut = cb.RunDraftDebug(withAssistTargetDevice(toolCtx, call.DeviceID), cloneWorkflow(e.graph), e.images, e.models, call.Entry, call.DebugNode, call.TimeoutSec)
			if toolOut.Summary == "草稿打包失败" && e.failures != nil {
				e.failures.Store(e.failureKey(call), toolOut)
			}
		} else {
			toolOut = aiToolOutput{OK: false, Summary: "暂不可用", TextForLLM: "当前环境不支持真机草稿试跑。"}
		}
	} else if call.Tool == "crop_template_image" {
		if readOnlyMode {
			msg := fmt.Sprintf("当前处于 /%s 只读模式，不允许保存模板图片。", action)
			toolOut = aiToolOutput{OK: false, Summary: "只读模式已拦截", TextForLLM: msg}
		} else if cb.CropTemplateImage != nil {
			overwrite := false
			if call.Overwrite != nil {
				overwrite = *call.Overwrite
			}
			savedImg, out := cb.CropTemplateImage(withAssistTargetDevice(toolCtx, call.DeviceID), call.Name, call.X, call.Y, call.Width, call.Height, overwrite)
			toolOut = out
			if out.OK && savedImg.Name != "" {
				replaced := false
				for i := range e.images {
					if strings.EqualFold(e.images[i].Name, savedImg.Name) {
						e.images[i] = savedImg
						replaced = true
						break
					}
				}
				if !replaced {
					e.images = append(e.images, savedImg)
				}
			}
		} else {
			toolOut = aiToolOutput{OK: false, Summary: "暂不可用", TextForLLM: "当前未关联在线真机或不支持裁剪模板图片。"}
		}
	} else if isWorkflowMutationTool(call.Tool) {
		if readOnlyMode {
			msg := fmt.Sprintf("当前处于 /%s 只读模式，不允许修改画布，请直接向用户输出文字分析或方案。", action)
			toolOut = aiToolOutput{OK: false, Summary: "只读模式已拦截", TextForLLM: msg}
		} else {
			candidate := e.graph
			if len(cb.EditTargets) > 0 {
				candidate = cloneWorkflow(e.graph)
			}
			ok, sum, valid, valErr, llmText := applyWorkflowMutation(&candidate, call, e.images, e.models)
			if ok && !withinEditScope(e.graph, candidate, cb.EditTargets) {
				ok = false
				sum = "超出节点编辑范围"
				llmText = "只能修改锁定节点，已拒绝整次修改。请保留其他节点、入口、资源与连线。"
			}
			if ok {
				e.graph = candidate
			}
			toolOut = aiToolOutput{OK: ok, Summary: sum, TextForLLM: llmText}
			if ok {
				e.mutated = true
				e.summary = sum
				if !valid {
					e.hadIssue = true
				} else if e.hadIssue {
					e.repaired = true
				}
				if cb.OnWorkflowUpdate != nil {
					cb.OnWorkflowUpdate(cloneWorkflow(e.graph), sum, valid, valErr)
				}
			}
		}
	} else if deviceCtx != nil && deviceCtx.ExecuteTool != nil {
		if readOnlyMode && (call.Tool == "device_action" || call.Tool == "webview_action" || call.Tool == "device_shell" || call.Tool == "device_display" || call.Tool == "recover_device") {
			msg := fmt.Sprintf("当前处于 /%s 只读模式，禁止操控真机或执行 Shell，请仅使用只读采集或输出文字。", action)
			toolOut = aiToolOutput{OK: false, Summary: "只读模式已拦截", TextForLLM: msg}
		} else {
			toolOut = deviceCtx.ExecuteTool(toolCtx, call)
		}
	} else {
		msg := "当前未关联在线真机，无法调用真机工具：" + call.Tool
		toolOut = aiToolOutput{OK: false, Summary: "未关联真机", TextForLLM: msg}
	}

	return toolOut
}

type preparedImport struct {
	graph  Workflow
	result mfwImportDraftResult
	source *mfwCachedSource
	req    mfwImportDraftRequest
	base   string
}

func (e *agentExecutor) commitImport(toolCtx context.Context, p *preparedImport) aiToolOutput {
	cb := e.cb
	if p.base != fingerprint(encoded(e.graph)) {
		return toolAnswer("", badRequest("转换期间画布已变化，未覆盖，请按最新草稿重新导入"))
	}
	candidate, res, cached, req := p.graph, p.result, p.source, p.req
	var toolOut aiToolOutput
	if w := cb.Workspace; w != nil {
		if err := w.saveImportResources(toolCtx, e.graph, e.images, e.models, res.WorkflowImages); err != nil {
			if errors.Is(err, errImportConflict) {
				out := toolAnswer("", err)
				if e.failures != nil {
					e.failures.Store(e.failureKey(aiToolCall{Tool: "import_mfw_to_draft"}), out)
				}
				return out
			}
			return toolAnswer("", fmt.Errorf("核对草稿或写入资源失败，未导入：%w", err))
		}
	}
	existingImg := make(map[string]bool, len(e.images))
	for _, img := range e.images {
		existingImg[strings.ToLower(img.Name)] = true
	}
	for _, img := range res.WorkflowImages {
		key := strings.ToLower(img.Name)
		if !existingImg[key] {
			existingImg[key] = true
			e.images = append(e.images, img)
		}
	}
	e.graph = candidate
	e.mutated = true
	sum := fmt.Sprintf("导入 %d 个任务（%d 节点，%d 张模板图）", len(res.ImportedTasks), res.ImportedNodes, res.ImportedImages)
	if err := cb.Workspace.trackImport(toolCtx, cached, req); err != nil {
		sum += "；上游绑定失败：" + err.Error()
	}
	e.summary = sum
	valid := true
	valErr := ""
	if _, cerr := compileWorkflow(e.graph, e.images, e.models...); cerr != nil {
		valid = false
		valErr = cerr.Error()
		e.hadIssue = true
	} else if e.hadIssue {
		e.repaired = true
	}
	if cb.OnWorkflowUpdate != nil {
		cb.OnWorkflowUpdate(cloneWorkflow(e.graph), sum, valid, valErr)
	}
	reportPayload := map[string]any{
		"importToken":    cached.Token,
		"importedTasks":  res.ImportedTasks,
		"importedNodes":  res.ImportedNodes,
		"importedImages": res.ImportedImages,
		"agentFileCount": res.AgentFileCount,
		"displayMode":    res.DisplayMode,
		"skippedTasks":   res.SkippedTasks,
		"totalSubflows":  len(e.graph.Subflows),
		"totalMainNodes": len(e.graph.Nodes),
		"valid":          valid,
		"validationErr":  valErr,
	}
	toolOut = aiToolOutput{
		OK:         true,
		Summary:    sum,
		TextForLLM: "已实时写入当前画布草稿：\n" + string(encoded(reportPayload)),
	}
	return toolOut
}
