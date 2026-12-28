package main

import (
	"context"
	"strings"
	"testing"
)

func TestMultiDeviceAssistHelpers(t *testing.T) {
	ids := normalizeSelectedDeviceIDs("dev-2", []string{" dev-1 ", "dev-2", "", "dev-1", "dev-3"})
	if len(ids) != 3 || ids[0] != "dev-1" || ids[1] != "dev-2" || ids[2] != "dev-3" {
		t.Fatalf("unexpected normalized ids: %v", ids)
	}

	devices := []aiDeviceInfo{
		{ID: "dev-1", Name: "Pixel 8", SupportsControl: true},
		{ID: "dev-2", Name: "Xiaomi 14", SupportsControl: true},
	}

	// Default resolves to first device
	d, err := resolveTargetAssistDevice("", devices)
	if err != nil || d.ID != "dev-1" {
		t.Fatalf("default device mismatch: %+v err=%v", d, err)
	}
	// Resolve by ID
	d, err = resolveTargetAssistDevice("dev-2", devices)
	if err != nil || d.ID != "dev-2" {
		t.Fatalf("by-id mismatch: %+v err=%v", d, err)
	}
	// Resolve by Name (case-insensitive)
	d, err = resolveTargetAssistDevice("xiaomi 14", devices)
	if err != nil || d.ID != "dev-2" {
		t.Fatalf("by-name mismatch: %+v err=%v", d, err)
	}
	// Unknown device returns error listing available devices
	if _, err := resolveTargetAssistDevice("dev-999", devices); err == nil || !strings.Contains(err.Error(), "Pixel 8") {
		t.Fatalf("expected helpful error for unknown device, got: %v", err)
	}

	// Context helper roundtrip
	ctx := withAssistTargetDevice(context.Background(), "dev-2")
	if got := assistTargetDevice(ctx); got != "dev-2" {
		t.Fatalf("context device mismatch: got %q", got)
	}

	// Tool schema injection for multi-device
	tools := buildAssistTools(false, &aiAssistDeviceContext{
		DeviceID:        "dev-1",
		DeviceName:      "Pixel 8",
		Devices:         devices,
		AllowControl:    true,
		AllowShell:      true,
		SupportsControl: true,
		ExecuteTool:     func(context.Context, aiToolCall) aiToolOutput { return aiToolOutput{OK: true} },
	}, false, true, true, true)
	foundShellDeviceParam := false
	for _, tool := range tools {
		props, _ := tool.Function.Parameters["properties"].(map[string]any)
		if tool.Function.Name == "device_shell" {
			if _, ok := props["deviceId"]; ok {
				foundShellDeviceParam = true
			}
		}
		if tool.Function.Name == "upsert_node" {
			if _, ok := props["deviceId"]; ok {
				t.Fatalf("non-device tool upsert_node should not have deviceId injected")
			}
		}
	}
	if !foundShellDeviceParam {
		t.Fatalf("expected device_shell to receive deviceId parameter when multiple devices are selected")
	}
}
