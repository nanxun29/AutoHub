package main

import (
	"context"
	"testing"
)

// Run offline with go test -run TestAgentEvaluation. Every case checks the
// actual registry used to authorize calls, including workspace extensions.
func TestAgentEvaluation(t *testing.T) {
	cases := []struct {
		name                                            string
		readOnly, selected, control, attachment, global bool
		required, forbidden                             []string
	}{
		{"inspect without device", true, false, false, false, false,
			[]string{"validate_workflow", "search_docs", "search_project", "ask_user"},
			[]string{"upsert_node", "device_action", "capture_ocr", "save_template_image", "run_draft_debug"}},
		{"edit without device", false, false, false, true, false,
			[]string{"upsert_node", "save_template_image", "search_templates"},
			[]string{"device_action", "capture_widgets", "copy_template", "run_draft_debug"}},
		{"inspect selected device", true, true, true, true, true,
			[]string{"capture_widgets", "capture_ocr", "test_recognition", "search_runs"},
			[]string{"device_action", "webview_action", "upsert_node", "copy_template", "run_draft_debug"}},
		{"observe only", false, true, false, false, false,
			[]string{"capture_widgets", "test_recognition", "upsert_node"},
			[]string{"device_action", "webview_action", "run_draft_debug", "copy_template"}},
		{"operate selected device", false, true, true, true, true,
			[]string{"device_action", "webview_action", "run_draft_debug", "crop_template_image", "copy_template", "save_template_image"}, nil},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var device *aiAssistDeviceContext
			if tc.selected {
				device = &aiAssistDeviceContext{DeviceID: "test", AllowControl: tc.control, SupportsControl: true, ExecuteTool: func(context.Context, aiToolCall) aiToolOutput {
					t.Fatal("evaluation dispatched a device action")
					return aiToolOutput{}
				}}
			}
			w := assistWorkspace{global: tc.global, revision: 1}
			if tc.attachment {
				w.png = []byte("fixture")
			}
			tools := buildAssistTools(tc.readOnly, device, true, true, true, true)
			tools = append(tools, w.tools(tc.readOnly)...)
			registry := registerTools(tools, "sample", "test")
			if len(registry) != len(tools) {
				t.Fatal("duplicate tools")
			}
			for _, name := range tc.required {
				if _, ok := registry[name]; !ok {
					t.Errorf("missing %s", name)
				}
			}
			for _, name := range tc.forbidden {
				if _, ok := registry[name]; ok {
					t.Errorf("unexpected %s", name)
				}
			}
		})
	}
}
