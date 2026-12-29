package main

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"

	"github.com/gin-gonic/gin"
)

type mcpRequest struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      any             `json:"id,omitempty"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params,omitempty"`
}

type mcpError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

type mcpResponse struct {
	JSONRPC string    `json:"jsonrpc"`
	ID      any       `json:"id,omitempty"`
	Result  any       `json:"result,omitempty"`
	Error   *mcpError `json:"error,omitempty"`
}

type mcpToolSpec struct {
	Name        string         `json:"name"`
	Description string         `json:"description"`
	InputSchema map[string]any `json:"inputSchema"`
	Scope       string         `json:"-"`
}

func mcpToolCatalog() []mcpToolSpec {
	return []mcpToolSpec{
		{
			Name:        "list_devices",
			Description: "List all registered Android devices with online/busy status, client version, and last seen timestamp.",
			Scope:       scopeRead,
			InputSchema: map[string]any{"type": "object", "properties": map[string]any{}},
		},
		{
			Name:        "get_device_runtime",
			Description: "Inspect a device's current display resolution, rotation, foreground app, health, and active run reservations.",
			Scope:       scopeRead,
			InputSchema: map[string]any{
				"type":       "object",
				"properties": map[string]any{"deviceId": map[string]any{"type": "string", "description": "Target device ID"}},
				"required":   []string{"deviceId"},
			},
		},
		{
			Name:        "list_plugins",
			Description: "List all plugins and their published versions and task entries.",
			Scope:       scopeRead,
			InputSchema: map[string]any{"type": "object", "properties": map[string]any{}},
		},
		{
			Name:        "get_workflow",
			Description: "Read a plugin's workflow draft graph JSON.",
			Scope:       scopeRead,
			InputSchema: map[string]any{
				"type":       "object",
				"properties": map[string]any{"pluginId": map[string]any{"type": "string"}},
				"required":   []string{"pluginId"},
			},
		},
		{
			Name:        "list_runs",
			Description: "List recent task execution runs and their statuses.",
			Scope:       scopeRead,
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"deviceId": map[string]any{"type": "string", "description": "Optional device ID filter"},
					"limit":    map[string]any{"type": "integer", "description": "Max items (1-50, default 15)"},
				},
			},
		},
		{
			Name:        "diagnose_run",
			Description: "Inspect a run's status, recent event logs, and display adaptation history.",
			Scope:       scopeRead,
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"deviceId": map[string]any{"type": "string"},
					"runId":    map[string]any{"type": "string", "description": "Optional run ID; defaults to latest run on device"},
				},
				"required": []string{"deviceId"},
			},
		},
		{
			Name:        "list_schedules",
			Description: "List configured scheduled tasks.",
			Scope:       scopeRead,
			InputSchema: map[string]any{"type": "object", "properties": map[string]any{}},
		},
		{
			Name:        "get_shared_vars",
			Description: "List cross-device shared variables.",
			Scope:       scopeRead,
			InputSchema: map[string]any{
				"type":       "object",
				"properties": map[string]any{"namespace": map[string]any{"type": "string", "description": "Optional namespace filter"}},
			},
		},
		{
			Name:        "capture_screenshot",
			Description: "Capture a fresh screenshot from an online Android device and return it as a PNG image with dimensions.",
			Scope:       scopeDeviceControl,
			InputSchema: map[string]any{
				"type":       "object",
				"properties": map[string]any{"deviceId": map[string]any{"type": "string"}},
				"required":   []string{"deviceId"},
			},
		},
		{
			Name:        "capture_widgets",
			Description: "Capture the current Android UI accessibility widget tree on a device.",
			Scope:       scopeDeviceControl,
			InputSchema: map[string]any{
				"type":       "object",
				"properties": map[string]any{"deviceId": map[string]any{"type": "string"}},
				"required":   []string{"deviceId"},
			},
		},
		{
			Name:        "capture_ocr",
			Description: "Run OCR on the current device screen and return detected text boxes.",
			Scope:       scopeDeviceControl,
			InputSchema: map[string]any{
				"type":       "object",
				"properties": map[string]any{"deviceId": map[string]any{"type": "string"}},
				"required":   []string{"deviceId"},
			},
		},
		{
			Name:        "list_installed_apps",
			Description: "List installed launcher apps and package names on a device.",
			Scope:       scopeDeviceControl,
			InputSchema: map[string]any{
				"type":       "object",
				"properties": map[string]any{"deviceId": map[string]any{"type": "string"}},
				"required":   []string{"deviceId"},
			},
		},
		{
			Name:        "device_action",
			Description: "Execute a UI action on a device: click, swipe, input, key, startapp, stopapp, or sleep.",
			Scope:       scopeDeviceControl,
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"deviceId":   map[string]any{"type": "string"},
					"action":     map[string]any{"type": "string", "enum": []string{"click", "swipe", "input", "key", "startapp", "stopapp", "sleep"}},
					"x":          map[string]any{"type": "integer"},
					"y":          map[string]any{"type": "integer"},
					"endX":       map[string]any{"type": "integer"},
					"endY":       map[string]any{"type": "integer"},
					"durationMs": map[string]any{"type": "integer"},
					"text":       map[string]any{"type": "string"},
					"keyCode":    map[string]any{"type": "integer"},
					"package":    map[string]any{"type": "string"},
				},
				"required": []string{"deviceId", "action"},
			},
		},
		{
			Name:        "device_display",
			Description: "Query, override, or reset a device's display resolution/orientation.",
			Scope:       scopeDeviceControl,
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"deviceId":    map[string]any{"type": "string"},
					"action":      map[string]any{"type": "string", "enum": []string{"state", "set", "reset"}},
					"width":       map[string]any{"type": "integer"},
					"height":      map[string]any{"type": "integer"},
					"density":     map[string]any{"type": "integer"},
					"orientation": map[string]any{"type": "string", "enum": []string{"landscape", "portrait", "keep"}},
				},
				"required": []string{"deviceId", "action"},
			},
		},
		{
			Name:        "device_shell",
			Description: "Execute a shell command on an Android device (requires device_shell scope).",
			Scope:       scopeDeviceShell,
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"deviceId":   map[string]any{"type": "string"},
					"command":    map[string]any{"type": "string"},
					"timeoutSec": map[string]any{"type": "integer"},
				},
				"required": []string{"deviceId", "command"},
			},
		},
		{
			Name:        "start_run",
			Description: "Start a plugin task or saved task batch on a device.",
			Scope:       scopeRun,
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"deviceId": map[string]any{"type": "string"},
					"taskIds":  map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
					"pluginId": map[string]any{"type": "string"},
					"version":  map[string]any{"type": "string"},
					"actionId": map[string]any{"type": "string"},
					"count":    map[string]any{"type": "integer"},
					"vars":     map[string]any{"type": "object"},
				},
				"required": []string{"deviceId"},
			},
		},
		{
			Name:        "stop_run",
			Description: "Stop a currently running task batch.",
			Scope:       scopeRun,
			InputSchema: map[string]any{
				"type":       "object",
				"properties": map[string]any{"runId": map[string]any{"type": "string"}},
				"required":   []string{"runId"},
			},
		},
		{
			Name:        "run_draft_debug",
			Description: "Package and run a plugin's current workflow draft directly on a device for debugging.",
			Scope:       scopeRun,
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"pluginId": map[string]any{"type": "string"},
					"deviceId": map[string]any{"type": "string"},
					"actionId": map[string]any{"type": "string"},
					"node":     map[string]any{"type": "string"},
				},
				"required": []string{"pluginId", "deviceId"},
			},
		},
		{
			Name:        "trigger_schedule",
			Description: "Trigger a saved schedule immediately.",
			Scope:       scopeRun,
			InputSchema: map[string]any{
				"type":       "object",
				"properties": map[string]any{"scheduleId": map[string]any{"type": "string"}},
				"required":   []string{"scheduleId"},
			},
		},
		{
			Name:        "trigger_orchestration",
			Description: "Trigger a multi-device orchestration immediately.",
			Scope:       scopeRun,
			InputSchema: map[string]any{
				"type":       "object",
				"properties": map[string]any{"orchestrationId": map[string]any{"type": "string"}},
				"required":   []string{"orchestrationId"},
			},
		},
		{
			Name:        "set_shared_var",
			Description: "Set a cross-device shared variable.",
			Scope:       scopeRun,
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"namespace": map[string]any{"type": "string"},
					"key":       map[string]any{"type": "string"},
					"value":     map[string]any{"type": "string"},
					"ttlSec":    map[string]any{"type": "integer"},
				},
				"required": []string{"key", "value"},
			},
		},
		{
			Name:        "validate_workflow",
			Description: "Validate a plugin's workflow draft.",
			Scope:       scopeWorkflow,
			InputSchema: map[string]any{
				"type":       "object",
				"properties": map[string]any{"pluginId": map[string]any{"type": "string"}},
				"required":   []string{"pluginId"},
			},
		},
		{
			Name:        "publish_workflow",
			Description: "Publish a plugin's workflow draft as a new installable version.",
			Scope:       scopeWorkflow,
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"pluginId": map[string]any{"type": "string"},
					"version":  map[string]any{"type": "string"},
				},
				"required": []string{"pluginId"},
			},
		},
	}
}

func mcpTextResult(text string, isError bool) map[string]any {
	res := map[string]any{
		"content": []map[string]any{{"type": "text", "text": text}},
	}
	if isError {
		res["isError"] = true
	}
	return res
}

func mcpJSONResult(v any) map[string]any {
	b, _ := json.MarshalIndent(v, "", "  ")
	return mcpTextResult(string(b), false)
}

func invokeGinHandler(ctx context.Context, scopes map[string]bool, method string, params gin.Params, body any, handler gin.HandlerFunc) (int, []byte) {
	var bodyBytes []byte
	if body != nil {
		bodyBytes, _ = json.Marshal(body)
	}
	rec := httptest.NewRecorder()
	gc, _ := gin.CreateTestContext(rec)
	req := httptest.NewRequest(method, "/internal", bytes.NewReader(bodyBytes)).WithContext(ctx)
	if len(bodyBytes) > 0 {
		req.Header.Set("Content-Type", "application/json")
	}
	gc.Request = req
	gc.Params = params
	gc.Set("apiKeyScopes", scopes)
	handler(gc)
	return rec.Code, rec.Body.Bytes()
}

func (s *server) handleMCP(c *gin.Context) {
	noStore(c)
	c.Request.Body = httpMax(c, 1<<20)
	var req mcpRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(200, mcpResponse{JSONRPC: "2.0", Error: &mcpError{Code: -32700, Message: "Invalid JSON-RPC request"}})
		return
	}
	if req.JSONRPC == "" {
		req.JSONRPC = "2.0"
	}
	scopes := s.contextScopes(c)

	switch req.Method {
	case "initialize":
		c.JSON(200, mcpResponse{
			JSONRPC: "2.0",
			ID:      req.ID,
			Result: map[string]any{
				"protocolVersion": "2025-03-26",
				"capabilities": map[string]any{
					"tools": map[string]any{"listChanged": false},
				},
				"serverInfo": map[string]any{
					"name":    "autohub",
					"version": "1.0.0",
				},
			},
		})
		return
	case "notifications/initialized":
		c.Status(204)
		return
	case "ping":
		c.JSON(200, mcpResponse{JSONRPC: "2.0", ID: req.ID, Result: map[string]any{}})
		return
	case "tools/list":
		catalog := mcpToolCatalog()
		allowed := make([]mcpToolSpec, 0, len(catalog))
		for _, t := range catalog {
			if hasScope(scopes, t.Scope) {
				allowed = append(allowed, t)
			}
		}
		c.JSON(200, mcpResponse{
			JSONRPC: "2.0",
			ID:      req.ID,
			Result:  map[string]any{"tools": allowed},
		})
		return
	case "tools/call":
		var params struct {
			Name      string         `json:"name"`
			Arguments map[string]any `json:"arguments"`
		}
		if err := json.Unmarshal(req.Params, &params); err != nil || strings.TrimSpace(params.Name) == "" {
			c.JSON(200, mcpResponse{JSONRPC: "2.0", ID: req.ID, Error: &mcpError{Code: -32602, Message: "Invalid tools/call params"}})
			return
		}
		if params.Arguments == nil {
			params.Arguments = map[string]any{}
		}
		var spec *mcpToolSpec
		for _, t := range mcpToolCatalog() {
			if t.Name == params.Name {
				cp := t
				spec = &cp
				break
			}
		}
		if spec == nil {
			c.JSON(200, mcpResponse{JSONRPC: "2.0", ID: req.ID, Error: &mcpError{Code: -32602, Message: "Unknown tool: " + params.Name}})
			return
		}
		if !hasScope(scopes, spec.Scope) {
			c.JSON(200, mcpResponse{
				JSONRPC: "2.0",
				ID:      req.ID,
				Result:  mcpTextResult("权限不足：调用 "+spec.Name+" 需要 "+spec.Scope+" 权限", true),
			})
			return
		}
		result := s.executeMCPTool(c.Request.Context(), scopes, spec.Name, params.Arguments)
		c.JSON(200, mcpResponse{JSONRPC: "2.0", ID: req.ID, Result: result})
		return
	default:
		c.JSON(200, mcpResponse{JSONRPC: "2.0", ID: req.ID, Error: &mcpError{Code: -32601, Message: "Method not found: " + req.Method}})
		return
	}
}

func mcpArgString(args map[string]any, key string) string {
	v, ok := args[key]
	if !ok || v == nil {
		return ""
	}
	if s, ok := v.(string); ok {
		return strings.TrimSpace(s)
	}
	return strings.TrimSpace(fmt.Sprint(v))
}

func mcpArgInt(args map[string]any, key string, fallback int) int {
	v, ok := args[key]
	if !ok || v == nil {
		return fallback
	}
	switch n := v.(type) {
	case float64:
		return int(n)
	case int:
		return n
	default:
		return fallback
	}
}

func (s *server) executeMCPTool(ctx context.Context, scopes map[string]bool, name string, args map[string]any) map[string]any {
	db := s.db.WithContext(ctx)
	switch name {
	case "list_devices":
		var devices []Device
		if err := db.Where("revoked = false").Order("name ASC").Find(&devices).Error; err != nil {
			return mcpTextResult(err.Error(), true)
		}
		out := make([]map[string]any, 0, len(devices))
		for _, d := range devices {
			out = append(out, map[string]any{
				"id":            d.ID,
				"name":          d.Name,
				"online":        available(d),
				"clientVersion": d.ClientVersion,
				"lastSeen":      d.LastSeen,
				"health":        d.Health,
			})
		}
		return mcpJSONResult(map[string]any{"devices": out})

	case "get_device_runtime":
		deviceID := mcpArgString(args, "deviceId")
		res := s.runtimeDiagnostic(ctx, deviceID, aiToolCall{Tool: "get_runtime_environment"}, false)
		return mcpTextResult(res.TextForLLM, !res.OK)

	case "list_plugins":
		var plugins []Plugin
		if err := db.Order("updated_at DESC").Find(&plugins).Error; err != nil {
			return mcpTextResult(err.Error(), true)
		}
		var versions []Version
		_ = db.Select("plugin_id, version, manifest, created_at, shared").Order("created_at DESC").Find(&versions).Error
		return mcpJSONResult(map[string]any{"plugins": plugins, "versions": versions})

	case "get_workflow":
		pluginID := mcpArgString(args, "pluginId")
		code, body := invokeGinHandler(ctx, scopes, http.MethodGet, gin.Params{{Key: "id", Value: pluginID}}, nil, s.getWorkflow)
		return mcpTextResult(string(body), code >= 400)

	case "list_runs":
		limit := mcpArgInt(args, "limit", 15)
		if limit < 1 || limit > 50 {
			limit = 15
		}
		q := db.Select("id, device_id, source, status, current_item, progress, created_at, updated_at").Order("created_at DESC").Limit(limit)
		if did := mcpArgString(args, "deviceId"); did != "" {
			q = q.Where("device_id = ?", did)
		}
		var runs []Run
		if err := q.Find(&runs).Error; err != nil {
			return mcpTextResult(err.Error(), true)
		}
		return mcpJSONResult(map[string]any{"runs": runs})

	case "diagnose_run":
		deviceID := mcpArgString(args, "deviceId")
		runID := mcpArgString(args, "runId")
		res := s.runtimeDiagnostic(ctx, deviceID, aiToolCall{Tool: "diagnose_run", RunID: runID}, false)
		return mcpTextResult(res.TextForLLM, !res.OK)

	case "list_schedules":
		code, body := invokeGinHandler(ctx, scopes, http.MethodGet, nil, nil, s.listSchedules)
		return mcpTextResult(string(body), code >= 400)

	case "get_shared_vars":
		code, body := invokeGinHandler(ctx, scopes, http.MethodGet, nil, nil, s.adminListSharedVars)
		return mcpTextResult(string(body), code >= 400)

	case "capture_screenshot":
		deviceID := mcpArgString(args, "deviceId")
		raw, w, h, err := s.captureScreenshotBytesSync(ctx, deviceID)
		if err != nil {
			return mcpTextResult(err.Error(), true)
		}
		return map[string]any{
			"content": []map[string]any{
				{"type": "text", "text": fmt.Sprintf(`{"deviceId":%q,"width":%d,"height":%d}`, deviceID, w, h)},
				{"type": "image", "mimeType": "image/png", "data": base64.StdEncoding.EncodeToString(raw)},
			},
		}

	case "capture_widgets":
		snap, err := s.captureWidgetSnapshotSync(ctx, mcpArgString(args, "deviceId"))
		if err != nil {
			return mcpTextResult(err.Error(), true)
		}
		return mcpJSONResult(snap)

	case "capture_ocr":
		snap, err := s.captureOcrSnapshotSync(ctx, mcpArgString(args, "deviceId"))
		if err != nil {
			return mcpTextResult(err.Error(), true)
		}
		return mcpJSONResult(snap)

	case "list_installed_apps":
		res, err := s.listLauncherAppsSync(ctx, mcpArgString(args, "deviceId"))
		if err != nil {
			return mcpTextResult(err.Error(), true)
		}
		return mcpJSONResult(res)

	case "device_action":
		deviceID := mcpArgString(args, "deviceId")
		payload := remoteActionPayload{
			Action:     mcpArgString(args, "action"),
			X:          mcpArgInt(args, "x", 0),
			Y:          mcpArgInt(args, "y", 0),
			EndX:       mcpArgInt(args, "endX", 0),
			EndY:       mcpArgInt(args, "endY", 0),
			DurationMs: mcpArgInt(args, "durationMs", 0),
			Text:       mcpArgString(args, "text"),
			KeyCode:    mcpArgInt(args, "keyCode", 0),
			Package:    mcpArgString(args, "package"),
		}
		if strings.EqualFold(payload.Action, "shell") {
			return mcpTextResult("请使用 device_shell 工具执行 Shell 命令", true)
		}
		if err := validateRemoteAction(&payload); err != nil {
			return mcpTextResult(err.Error(), true)
		}
		data, err := s.executeRemoteActionWithData(ctx, deviceID, payload)
		if err != nil {
			return mcpTextResult(err.Error(), true)
		}
		if strings.TrimSpace(data) == "" {
			return mcpJSONResult(map[string]any{"ok": true, "action": payload.Action})
		}
		return mcpTextResult(data, false)

	case "device_display":
		deviceID := mcpArgString(args, "deviceId")
		code, body := invokeGinHandler(ctx, scopes, http.MethodPost, gin.Params{{Key: "device", Value: deviceID}}, args, s.controlDeviceDisplay)
		return mcpTextResult(string(body), code >= 400)

	case "device_shell":
		deviceID := mcpArgString(args, "deviceId")
		payload := remoteActionPayload{
			Action:     "shell",
			Command:    mcpArgString(args, "command"),
			TimeoutSec: mcpArgInt(args, "timeoutSec", 15),
		}
		if err := validateRemoteAction(&payload); err != nil {
			return mcpTextResult(err.Error(), true)
		}
		data, err := s.executeRemoteActionWithData(ctx, deviceID, payload)
		if err != nil {
			return mcpTextResult(err.Error(), true)
		}
		return mcpTextResult(data, false)

	case "start_run":
		code, body := invokeGinHandler(ctx, scopes, http.MethodPost, nil, args, s.startRun)
		return mcpTextResult(string(body), code >= 400)

	case "stop_run":
		runID := mcpArgString(args, "runId")
		code, body := invokeGinHandler(ctx, scopes, http.MethodPost, gin.Params{{Key: "id", Value: runID}}, nil, s.stopRun)
		if code >= 200 && code < 300 && len(body) == 0 {
			return mcpJSONResult(map[string]any{"ok": true, "runId": runID})
		}
		return mcpTextResult(string(body), code >= 400)

	case "run_draft_debug":
		pluginID := mcpArgString(args, "pluginId")
		code, body := invokeGinHandler(ctx, scopes, http.MethodPost, gin.Params{{Key: "id", Value: pluginID}}, args, s.startDraftDebugRun)
		return mcpTextResult(string(body), code >= 400)

	case "trigger_schedule":
		scheduleID := mcpArgString(args, "scheduleId")
		code, body := invokeGinHandler(ctx, scopes, http.MethodPost, gin.Params{{Key: "id", Value: scheduleID}}, nil, s.triggerScheduleNow)
		return mcpTextResult(string(body), code >= 400)

	case "trigger_orchestration":
		orchID := mcpArgString(args, "orchestrationId")
		code, body := invokeGinHandler(ctx, scopes, http.MethodPost, gin.Params{{Key: "id", Value: orchID}}, nil, s.triggerOrchestration)
		return mcpTextResult(string(body), code >= 400)

	case "set_shared_var":
		code, body := invokeGinHandler(ctx, scopes, http.MethodPut, nil, args, s.adminSetSharedVar)
		return mcpTextResult(string(body), code >= 400)

	case "validate_workflow":
		pluginID := mcpArgString(args, "pluginId")
		code, body := invokeGinHandler(ctx, scopes, http.MethodPost, gin.Params{{Key: "id", Value: pluginID}}, nil, s.validateWorkflow)
		return mcpTextResult(string(body), code >= 400)

	case "publish_workflow":
		pluginID := mcpArgString(args, "pluginId")
		code, body := invokeGinHandler(ctx, scopes, http.MethodPost, gin.Params{{Key: "id", Value: pluginID}}, args, s.publishWorkflow)
		return mcpTextResult(string(body), code >= 400)

	default:
		return mcpTextResult("未知工具："+name, true)
	}
}
