package main

import (
	"context"
	"fmt"
	"strings"
	"sync"
)

type aiDeviceInfo struct {
	ID              string
	Name            string
	SupportsControl bool
}

type assistTargetDeviceKey struct{}

func withAssistTargetDevice(ctx context.Context, deviceID string) context.Context {
	id := strings.TrimSpace(deviceID)
	if id == "" {
		return ctx
	}
	return context.WithValue(ctx, assistTargetDeviceKey{}, id)
}

func assistTargetDevice(ctx context.Context) string {
	if ctx == nil {
		return ""
	}
	v, _ := ctx.Value(assistTargetDeviceKey{}).(string)
	return strings.TrimSpace(v)
}

func normalizeSelectedDeviceIDs(single string, many []string) []string {
	seen := map[string]bool{}
	out := make([]string, 0, len(many)+1)
	add := func(raw string) {
		id := strings.TrimSpace(raw)
		if id != "" && !seen[id] {
			seen[id] = true
			out = append(out, id)
		}
	}
	for _, raw := range many {
		add(raw)
	}
	add(single)
	return out
}

func resolveTargetAssistDevice(requested string, devices []aiDeviceInfo) (aiDeviceInfo, error) {
	if len(devices) == 0 {
		return aiDeviceInfo{}, fmt.Errorf("当前未关联在线真机")
	}
	req := strings.TrimSpace(requested)
	if req == "" {
		return devices[0], nil
	}
	for _, d := range devices {
		if d.ID == req || strings.EqualFold(d.Name, req) {
			return d, nil
		}
	}
	names := make([]string, 0, len(devices))
	for _, d := range devices {
		names = append(names, fmt.Sprintf("%s(id=%s)", d.Name, d.ID))
	}
	return aiDeviceInfo{}, fmt.Errorf("未找到目标设备 %q，当前已关联设备：%s", req, strings.Join(names, "、"))
}

func (s *server) resolveOnlineAssistDevices(ctx context.Context, single string, many []string) []aiDeviceInfo {
	ids := normalizeSelectedDeviceIDs(single, many)
	if len(ids) == 0 {
		return nil
	}
	var rows []Device
	if err := s.db.WithContext(ctx).Where("id IN ? AND revoked = false", ids).Find(&rows).Error; err != nil {
		return nil
	}
	byID := make(map[string]Device, len(rows))
	for _, d := range rows {
		if available(d) {
			byID[d.ID] = d
		}
	}
	out := make([]aiDeviceInfo, 0, len(ids))
	for _, id := range ids {
		if dev, ok := byID[id]; ok {
			out = append(out, aiDeviceInfo{
				ID:              dev.ID,
				Name:            dev.Name,
				SupportsControl: s.remoteActions.supports(dev.ID),
			})
		}
	}
	return out
}

var deviceToolNames = map[string]bool{
	"get_runtime_environment": true, "get_execution_state": true, "recover_device": true, "get_display_state": true, "get_foreground_app": true, "inspect_coordinates": true, "diagnose_run": true,
	"capture_widgets":     true,
	"capture_ocr":         true,
	"list_apps":           true,
	"capture_webview_dom": true,
	"device_action":       true,
	"webview_action":      true,
	"device_shell":        true,
	"device_display":      true,
	"test_recognition":    true,
	"crop_template_image": true,
	"run_draft_debug":     true,
}

func injectMultiDeviceParam(tools []aiToolDefinition, devices []aiDeviceInfo) {
	if len(devices) <= 1 {
		return
	}
	parts := make([]string, 0, len(devices))
	for _, d := range devices {
		parts = append(parts, fmt.Sprintf("%s(%s)", d.Name, d.ID))
	}
	desc := fmt.Sprintf("可选目标设备 ID 或名称（留空默认第一台 %s）；当前可选：%s", devices[0].Name, strings.Join(parts, "、"))
	for i := range tools {
		if !deviceToolNames[tools[i].Function.Name] {
			continue
		}
		props, ok := tools[i].Function.Parameters["properties"].(map[string]any)
		if !ok {
			continue
		}
		props["deviceId"] = map[string]any{
			"type":        "string",
			"description": desc,
		}
	}
}

type assistDeviceBundle struct {
	deviceCtx         *aiAssistDeviceContext
	testRecognition   func(ctx context.Context, node WorkflowNode, fresh bool) aiToolOutput
	cropTemplateImage func(ctx context.Context, name string, x, y, width, height int, overwrite bool) (WorkflowImage, aiToolOutput)
	runDraftDebug     func(ctx context.Context, graph Workflow, images []WorkflowImage, models []WorkflowModel, entry string, debugNode string, timeoutSec int) aiToolOutput
}

func (s *server) buildAssistDeviceBundle(
	ctx context.Context,
	ws *assistWorkspace,
	pluginID string,
	canEditPlugin bool,
	allowControl bool,
	allowShell bool,
	readOnly bool,
	singleDeviceID string,
	deviceIDs []string,
) assistDeviceBundle {
	devices := s.resolveOnlineAssistDevices(ctx, singleDeviceID, deviceIDs)
	if len(devices) == 0 {
		return assistDeviceBundle{}
	}

	var shotMu sync.Mutex
	shotsByDevice := map[string][]byte{}
	var lastShotAny []byte
	setLastShot := func(devID string, b []byte) {
		if len(b) == 0 {
			return
		}
		cp := make([]byte, len(b))
		copy(cp, b)
		shotMu.Lock()
		shotsByDevice[devID] = cp
		lastShotAny = cp
		shotMu.Unlock()
	}
	getLastShot := func(devID string) []byte {
		shotMu.Lock()
		defer shotMu.Unlock()
		if b := shotsByDevice[devID]; len(b) > 0 {
			return b
		}
		return lastShotAny
	}

	supportsAnyControl := false
	for _, d := range devices {
		if d.SupportsControl {
			supportsAnyControl = true
			break
		}
	}

	primary := devices[0]
	bundle := assistDeviceBundle{
		deviceCtx: &aiAssistDeviceContext{
			DeviceID:        primary.ID,
			DeviceName:      primary.Name,
			Devices:         devices,
			AllowControl:    allowControl,
			AllowShell:      allowShell,
			SupportsControl: supportsAnyControl,
			ExecuteTool:     s.makeMultiDeviceToolExecutor(devices, allowControl, allowShell, setLastShot),
		},
		testRecognition: func(callCtx context.Context, node WorkflowNode, fresh bool) aiToolOutput {
			dev, err := resolveTargetAssistDevice(assistTargetDevice(callCtx), devices)
			if err != nil {
				return aiToolOutput{OK: false, Summary: err.Error(), TextForLLM: err.Error()}
			}
			tester := s.makeRecognitionTester(dev.ID, func(b []byte) { setLastShot(dev.ID, b) })
			return tester(callCtx, node, fresh)
		},
	}
	if !readOnly && canEditPlugin {
		bundle.cropTemplateImage = func(callCtx context.Context, name string, x, y, width, height int, overwrite bool) (WorkflowImage, aiToolOutput) {
			dev, err := resolveTargetAssistDevice(assistTargetDevice(callCtx), devices)
			if err != nil {
				return WorkflowImage{}, aiToolOutput{OK: false, Summary: err.Error(), TextForLLM: err.Error()}
			}
			cropper := s.makeTemplateImageCropper(ws, dev.ID, func() []byte { return getLastShot(dev.ID) })
			return cropper(callCtx, name, x, y, width, height, overwrite)
		}
	}
	if allowControl && canEditPlugin {
		bundle.runDraftDebug = func(callCtx context.Context, graph Workflow, images []WorkflowImage, models []WorkflowModel, entry string, debugNode string, timeoutSec int) aiToolOutput {
			dev, err := resolveTargetAssistDevice(assistTargetDevice(callCtx), devices)
			if err != nil {
				return aiToolOutput{OK: false, Summary: err.Error(), TextForLLM: err.Error()}
			}
			runner := s.makeDraftDebugRunner(pluginID, dev.ID)
			return runner(callCtx, graph, images, models, entry, debugNode, timeoutSec)
		}
	}
	return bundle
}

func (s *server) makeMultiDeviceToolExecutor(
	devices []aiDeviceInfo,
	allowControl bool,
	allowShell bool,
	onScreenshot func(deviceID string, img []byte),
) func(ctx context.Context, call aiToolCall) aiToolOutput {
	return func(ctx context.Context, call aiToolCall) aiToolOutput {
		dev, err := resolveTargetAssistDevice(call.DeviceID, devices)
		if err != nil {
			return aiToolOutput{OK: false, Summary: err.Error(), TextForLLM: err.Error()}
		}
		exec := s.makeDeviceToolExecutor(dev.ID, allowControl, allowShell, func(b []byte) {
			if onScreenshot != nil {
				onScreenshot(dev.ID, b)
			}
		})
		out := exec(ctx, call)
		if len(devices) > 1 && out.TextForLLM != "" {
			out.TextForLLM = fmt.Sprintf("[设备 %s (id=%s)] %s", dev.Name, dev.ID, out.TextForLLM)
		}
		return out
	}
}
