package main

import (
	"testing"
)

func intPtr(v int) *int    { return &v }
func boolPtr(v bool) *bool { return &v }

func TestWorkflowVariablesAndDefaultsRoundTrip(t *testing.T) {
	graph := Workflow{
		Manifest: Manifest{
			ID:      "vars-demo",
			Name:    "Vars Demo",
			Version: "1.0.0",
			Tasks: []Action{
				{ID: "t1", Name: "任务1", Entry: "get_code"},
			},
		},
		Defaults: &WorkflowDefaults{Timeout: intPtr(15000), Attempts: intPtr(4), IntervalMs: intPtr(500)},
		TaskDefaults: map[string]*WorkflowDefaults{
			"t1": {Timeout: intPtr(8000)},
		},
		Nodes: []WorkflowNode{
			{
				ID:          "get_code",
				Label:       "收验证码",
				Recognition: "DirectHit",
				Action:      "WaitForOperator",
				Intervention: &WorkflowIntervention{
					Mode:      "code",
					Prompt:    "请输入验证码",
					Seconds:   180,
					SaveAs:    "sms_code",
					AutoInput: boolPtr(false),
				},
				Next: "ocr_read",
			},
			{
				ID:                 "ocr_read",
				Label:              "读取标题",
				Recognition:        "OCR",
				RecognitionOptions: RecognitionOptions{Expected: []any{"订单"}},
				Action:             "DoNothing",
				SaveAs:             "order_no",
				SaveRegex:          `(\d+)`,
				Next:               "set_var",
			},
			{
				ID:          "set_var",
				Label:       "计数加一",
				Recognition: "DirectHit",
				Action:      "SetVariable",
				Variable:    &WorkflowVariable{Name: "retry_cnt", Value: "1", Op: "inc"},
				Next:        "input_code",
			},
			{
				ID:          "input_code",
				Label:       "输入验证码",
				Recognition: "DirectHit",
				Action:      "InputText",
				InputText:   "{{sms_code}}-{{order_no}}",
				Next:        "extract_code",
			},
			{
				ID:          "extract_code",
				Label:       "正则提取前4位",
				Recognition: "DirectHit",
				Action:      "SetVariable",
				Variable:    &WorkflowVariable{Name: "short_code", Value: "{{sms_code}}", Op: "set", Regex: `(\d{4})`},
				Next:        "type_code",
			},
			{
				ID:          "type_code",
				Label:       "逐键输入验证码",
				Recognition: "DirectHit",
				Action:      "TypeKeys",
				InputText:   "{{short_code}}",
			},
		},
	}

	pipeline, err := compileWorkflow(graph, nil)
	if err != nil {
		t.Fatalf("compileWorkflow failed: %v", err)
	}
	// Task default timeout (8000) should override plugin default (15000) on ocr_read
	if pipeline["ocr_read"]["timeout"] != 8000 {
		t.Fatalf("expected task default timeout 8000 on ocr_read, got %#v", pipeline["ocr_read"]["timeout"])
	}
	// Plugin default attempts (4) should synthesize policy on non-DirectHit ocr_read
	attach, _ := pipeline["ocr_read"]["attach"].(map[string]any)
	if attach == nil || attach["autohubDefaultPolicy"] != true || attach["autohubSaveAs"] != "order_no" {
		t.Fatalf("unexpected ocr_read attach: %#v", attach)
	}
	if pipeline["type_code"]["custom_action"] != typeKeysAction {
		t.Fatalf("expected AutoHubTypeKeys custom action, got %#v", pipeline["type_code"])
	}
	// Package and re-import round trip
	archive, err := packageWorkflow(graph, nil)
	if err != nil {
		t.Fatalf("packageWorkflow failed: %v", err)
	}
	imported, _, err := importWorkflow(archive)
	if err != nil {
		t.Fatalf("importWorkflow failed: %v", err)
	}
	if imported.Defaults == nil || imported.Defaults.Timeout == nil || *imported.Defaults.Timeout != 15000 {
		t.Fatalf("plugin defaults lost on import: %#v", imported.Defaults)
	}
	if imported.TaskDefaults["t1"] == nil || *imported.TaskDefaults["t1"].Timeout != 8000 {
		t.Fatalf("task defaults lost on import: %#v", imported.TaskDefaults)
	}
	byID := map[string]WorkflowNode{}
	for _, n := range imported.Nodes {
		byID[n.ID] = n
	}
	if byID["get_code"].Intervention == nil || byID["get_code"].Intervention.SaveAs != "sms_code" || byID["get_code"].Intervention.AutoInput == nil || *byID["get_code"].Intervention.AutoInput {
		t.Fatalf("intervention variable settings lost: %#v", byID["get_code"].Intervention)
	}
	if byID["ocr_read"].SaveAs != "order_no" || byID["ocr_read"].SaveRegex != `(\d+)` || byID["ocr_read"].Policy != nil {
		t.Fatalf("ocr_read import mismatch (expected synthesized policy stripped): %#v", byID["ocr_read"])
	}
	if byID["set_var"].Action != "SetVariable" || byID["set_var"].Variable == nil || byID["set_var"].Variable.Name != "retry_cnt" || byID["set_var"].Variable.Op != "inc" {
		t.Fatalf("set_var import mismatch: %#v", byID["set_var"])
	}
	if byID["extract_code"].Variable == nil || byID["extract_code"].Variable.Regex != `(\d{4})` {
		t.Fatalf("extract_code regex lost on import: %#v", byID["extract_code"])
	}
	if byID["type_code"].Action != "TypeKeys" || byID["type_code"].InputText != "{{short_code}}" {
		t.Fatalf("type_code import mismatch: %#v", byID["type_code"])
	}
}
