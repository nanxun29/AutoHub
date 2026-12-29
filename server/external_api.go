package main

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"image/png"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
)

func (s *server) captureScreenshotBytesSync(ctx context.Context, deviceID string) ([]byte, int, int, error) {
	var device Device
	if err := s.db.WithContext(ctx).First(&device, "id = ? AND revoked = false", deviceID).Error; err != nil {
		return nil, 0, 0, badRequest("设备不存在")
	}
	store := &s.screens
	store.Lock()
	if !available(device) {
		store.Unlock()
		return nil, 0, 0, badRequest("设备离线")
	}
	if store.connections[device.ID] == nil {
		store.Unlock()
		return nil, 0, 0, badRequest("请升级 Android AutoHub 并重新连接")
	}
	if store.captures == nil {
		store.captures = make(map[string]*screenshot)
	}
	now := time.Now()
	for id, item := range store.captures {
		if now.After(item.deadline) {
			delete(store.captures, id)
		} else if item.device == device.ID && item.status == "pending" {
			store.Unlock()
			return nil, 0, 0, badRequest("设备正在截图，请稍后重试")
		}
	}
	if len(store.captures) >= 16 {
		store.Unlock()
		return nil, 0, 0, errors.New("截图请求过多，请稍后重试")
	}
	captureID := randomID()
	item := &screenshot{device: device.ID, status: "pending", deadline: now.Add(20 * time.Second)}
	store.captures[captureID] = item
	store.scheduleExpiry(captureID, item)
	store.Unlock()

	deadline := time.NewTimer(15 * time.Second)
	defer deadline.Stop()
	ticker := time.NewTicker(120 * time.Millisecond)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return nil, 0, 0, ctx.Err()
		case <-deadline.C:
			return nil, 0, 0, errors.New("等待设备截图超时")
		case <-ticker.C:
			store.Lock()
			cur := store.captures[captureID]
			if cur == nil {
				store.Unlock()
				return nil, 0, 0, errors.New("截图请求已失效")
			}
			if cur.status == "ready" {
				raw := cur.image
				delete(store.captures, captureID)
				store.Unlock()
				w, h := 0, 0
				if cfg, err := png.DecodeConfig(bytes.NewReader(raw)); err == nil {
					w, h = cfg.Width, cfg.Height
				}
				return raw, w, h, nil
			}
			if cur.status == "failed" {
				msg := cur.message
				delete(store.captures, captureID)
				store.Unlock()
				if msg == "" {
					msg = "设备截图失败"
				}
				return nil, 0, 0, errors.New(msg)
			}
			store.Unlock()
		}
	}
}

func (s *server) captureScreenshotSyncHandler(c *gin.Context) {
	noStore(c)
	raw, w, h, err := s.captureScreenshotBytesSync(c.Request.Context(), c.Param("device"))
	if report(c, err) {
		return
	}
	c.JSON(200, gin.H{
		"width":       w,
		"height":      h,
		"contentType": "image/png",
		"imageBase64": base64.StdEncoding.EncodeToString(raw),
	})
}

func (s *server) externalDeviceAction(c *gin.Context) {
	noStore(c)
	c.Request.Body = httpMax(c, 32<<10)
	var payload remoteActionPayload
	if c.ShouldBindJSON(&payload) != nil {
		fail(c, 400, "设备操作参数无效")
		return
	}
	act := strings.ToLower(strings.TrimSpace(payload.Action))
	if act == "shell" {
		fail(c, 403, "执行 Shell 请调用专用接口 POST /api/v1/devices/:device/shell（需 device_shell 权限）")
		return
	}
	if err := validateRemoteAction(&payload); report(c, err) {
		return
	}
	data, err := s.executeRemoteActionWithData(c.Request.Context(), c.Param("device"), payload)
	if report(c, err) {
		return
	}
	var parsed any
	if strings.TrimSpace(data) != "" && json.Unmarshal([]byte(data), &parsed) == nil {
		c.JSON(200, gin.H{"ok": true, "action": payload.Action, "data": parsed})
		return
	}
	c.JSON(200, gin.H{"ok": true, "action": payload.Action, "data": data})
}

func (s *server) externalDeviceShell(c *gin.Context) {
	noStore(c)
	c.Request.Body = httpMax(c, 16<<10)
	var input struct {
		Command    string `json:"command"`
		TimeoutSec int    `json:"timeoutSec"`
	}
	if c.ShouldBindJSON(&input) != nil {
		fail(c, 400, "Shell 参数无效")
		return
	}
	payload := remoteActionPayload{
		Action:     "shell",
		Command:    input.Command,
		TimeoutSec: input.TimeoutSec,
	}
	if err := validateRemoteAction(&payload); report(c, err) {
		return
	}
	data, err := s.executeRemoteActionWithData(c.Request.Context(), c.Param("device"), payload)
	if report(c, err) {
		return
	}
	var parsed map[string]any
	if json.Unmarshal([]byte(data), &parsed) == nil {
		c.JSON(200, parsed)
		return
	}
	c.JSON(200, gin.H{"exitCode": 0, "output": data})
}

func (s *server) externalDeviceRuntime(c *gin.Context) {
	noStore(c)
	res := s.runtimeDiagnostic(c.Request.Context(), c.Param("device"), aiToolCall{Tool: "get_runtime_environment"}, false)
	if !res.OK {
		fail(c, 400, res.TextForLLM)
		return
	}
	c.Data(200, "application/json; charset=utf-8", []byte(res.TextForLLM))
}

func (s *server) openAPISpec(c *gin.Context) {
	noStore(c)
	scheme := "http"
	if c.Request.TLS != nil || strings.EqualFold(c.GetHeader("X-Forwarded-Proto"), "https") {
		scheme = "https"
	}
	baseURL := scheme + "://" + c.Request.Host + "/api/v1"
	spec := map[string]any{
		"openapi": "3.0.3",
		"info": map[string]any{
			"title":       "AutoHub External API",
			"version":     "1.0.0",
			"description": "External REST & MCP API for controlling AutoHub devices, workflows, tasks, and runs.",
		},
		"servers": []map[string]any{{"url": baseURL}},
		"components": map[string]any{
			"securitySchemes": map[string]any{
				"BearerAuth": map[string]any{
					"type":         "http",
					"scheme":       "bearer",
					"bearerFormat": "API Key (ah_live_...)",
				},
			},
		},
		"security": []map[string]any{{"BearerAuth": []string{}}},
		"paths": map[string]any{
			"/workspace": map[string]any{
				"get": map[string]any{
					"summary":     "Get workspace overview (devices, plugins, versions, tasks, runs)",
					"operationId": "getWorkspace",
					"responses":   map[string]any{"200": map[string]any{"description": "Workspace snapshot"}},
				},
			},
			"/devices/{device}/runtime": map[string]any{
				"get": map[string]any{
					"summary":     "Get device runtime state, display geometry, foreground app, and active reservations",
					"operationId": "getDeviceRuntime",
					"parameters":  []map[string]any{{"name": "device", "in": "path", "required": true, "schema": map[string]any{"type": "string"}}},
					"responses":   map[string]any{"200": map[string]any{"description": "Device runtime state"}},
				},
			},
			"/devices/{device}/screenshot-sync": map[string]any{
				"post": map[string]any{
					"summary":     "Capture a fresh screenshot synchronously and return base64 PNG",
					"operationId": "captureScreenshotSync",
					"parameters":  []map[string]any{{"name": "device", "in": "path", "required": true, "schema": map[string]any{"type": "string"}}},
					"responses":   map[string]any{"200": map[string]any{"description": "Base64 PNG screenshot"}},
				},
			},
			"/devices/{device}/actions": map[string]any{
				"post": map[string]any{
					"summary":     "Execute a device UI action (click, swipe, input, key, startapp, stopapp, sleep, webview_action)",
					"operationId": "executeDeviceAction",
					"parameters":  []map[string]any{{"name": "device", "in": "path", "required": true, "schema": map[string]any{"type": "string"}}},
					"responses":   map[string]any{"200": map[string]any{"description": "Action dispatched"}},
				},
			},
			"/devices/{device}/shell": map[string]any{
				"post": map[string]any{
					"summary":     "Execute a shell command on device (requires device_shell scope)",
					"operationId": "executeDeviceShell",
					"parameters":  []map[string]any{{"name": "device", "in": "path", "required": true, "schema": map[string]any{"type": "string"}}},
					"responses":   map[string]any{"200": map[string]any{"description": "Shell command output"}},
				},
			},
			"/devices/{device}/display": map[string]any{
				"post": map[string]any{
					"summary":     "Query, override, or reset device display resolution and rotation",
					"operationId": "controlDeviceDisplay",
					"parameters":  []map[string]any{{"name": "device", "in": "path", "required": true, "schema": map[string]any{"type": "string"}}},
					"responses":   map[string]any{"200": map[string]any{"description": "Display state"}},
				},
			},
			"/runs": map[string]any{
				"get":  map[string]any{"summary": "List recent runs", "operationId": "listRuns", "responses": map[string]any{"200": map[string]any{"description": "Runs list"}}},
				"post": map[string]any{"summary": "Start a run on a device", "operationId": "startRun", "responses": map[string]any{"202": map[string]any{"description": "Run started"}}},
			},
			"/runs/{id}/stop": map[string]any{
				"post": map[string]any{
					"summary":     "Stop an active run",
					"operationId": "stopRun",
					"parameters":  []map[string]any{{"name": "id", "in": "path", "required": true, "schema": map[string]any{"type": "string"}}},
					"responses":   map[string]any{"204": map[string]any{"description": "Stopped"}},
				},
			},
			"/runs/{id}/events": map[string]any{
				"get": map[string]any{
					"summary":     "Get run event logs",
					"operationId": "getRunEvents",
					"parameters":  []map[string]any{{"name": "id", "in": "path", "required": true, "schema": map[string]any{"type": "string"}}},
					"responses":   map[string]any{"200": map[string]any{"description": "Run events"}},
				},
			},
			"/plugins/{id}/workflow": map[string]any{
				"get": map[string]any{
					"summary":     "Get plugin workflow draft",
					"operationId": "getWorkflow",
					"parameters":  []map[string]any{{"name": "id", "in": "path", "required": true, "schema": map[string]any{"type": "string"}}},
					"responses":   map[string]any{"200": map[string]any{"description": "Workflow draft"}},
				},
				"put": map[string]any{
					"summary":     "Save plugin workflow draft",
					"operationId": "saveWorkflow",
					"parameters":  []map[string]any{{"name": "id", "in": "path", "required": true, "schema": map[string]any{"type": "string"}}},
					"responses":   map[string]any{"200": map[string]any{"description": "Saved"}},
				},
			},
			"/plugins/{id}/workflow/validate": map[string]any{
				"post": map[string]any{
					"summary":     "Validate plugin workflow draft",
					"operationId": "validateWorkflow",
					"parameters":  []map[string]any{{"name": "id", "in": "path", "required": true, "schema": map[string]any{"type": "string"}}},
					"responses":   map[string]any{"200": map[string]any{"description": "Validation result"}},
				},
			},
			"/plugins/{id}/workflow/publish": map[string]any{
				"post": map[string]any{
					"summary":     "Publish plugin workflow draft as a new version",
					"operationId": "publishWorkflow",
					"parameters":  []map[string]any{{"name": "id", "in": "path", "required": true, "schema": map[string]any{"type": "string"}}},
					"responses":   map[string]any{"201": map[string]any{"description": "Published version"}},
				},
			},
			"/mcp": map[string]any{
				"post": map[string]any{
					"summary":     "Model Context Protocol (MCP) JSON-RPC 2.0 Streamable HTTP endpoint",
					"operationId": "mcpEndpoint",
					"responses":   map[string]any{"200": map[string]any{"description": "JSON-RPC 2.0 response"}},
				},
			},
		},
	}
	c.JSON(200, spec)
}
