package main

import (
	"strings"
	"testing"
)

func TestSubflowExpandReuseInputsAndRoundTrip(t *testing.T) {
	graph := Workflow{
		Manifest: Manifest{
			ID:      "subflow_demo",
			Name:    "子流程示例",
			Version: "1.0.0",
			Tasks:   []Action{{ID: "main", Name: "主任务", Entry: "start"}},
		},
		Nodes: []WorkflowNode{
			{
				ID:          "start",
				Label:       "打开应用",
				Recognition: "DirectHit",
				Action:      "StartApp",
				Package:     "com.example.demo",
				Next:        "call_login_1",
			},
			{
				ID:          "call_login_1",
				Label:       "首次登录",
				Recognition: "DirectHit",
				Action:      "CallSubflow",
				Subflow: &WorkflowSubflowCall{
					SubflowID: "sf_login",
					Inputs:    map[string]string{"phone": "13800138000"},
				},
				Next:    "call_login_2",
				OnError: "fallback",
			},
			{
				ID:          "call_login_2",
				Label:       "二次校验",
				Recognition: "DirectHit",
				Action:      "CallSubflow",
				Subflow:     &WorkflowSubflowCall{SubflowID: "sf_login"},
				Next:        "finish",
			},
			{
				ID:          "fallback",
				Label:       "异常兜底",
				Recognition: "DirectHit",
				Action:      "StopTask",
			},
			{
				ID:          "finish",
				Label:       "完成任务",
				Recognition: "DirectHit",
				Action:      "StopTask",
			},
		},
		Subflows: []WorkflowSubflow{
			{
				ID:    "sf_login",
				Name:  "短信验证码登录",
				Entry: "sf_click_login",
				Nodes: []WorkflowNode{
					{
						ID:          "sf_click_login",
						Label:       "点击登录",
						Recognition: "OCR",
						Action:      "Click",
						RecognitionOptions: RecognitionOptions{
							Expected: []any{"登录"},
						},
						Next: "sf_call_code",
					},
					{
						ID:          "sf_call_code",
						Label:       "输入验证码子流程",
						Recognition: "DirectHit",
						Action:      "CallSubflow",
						Subflow:     &WorkflowSubflowCall{SubflowID: "sf_code"},
					},
				},
			},
			{
				ID:    "sf_code",
				Name:  "输入验证码",
				Entry: "sf_type",
				Nodes: []WorkflowNode{
					{
						ID:          "sf_type",
						Label:       "逐键输入",
						Recognition: "DirectHit",
						Action:      "TypeKeys",
						InputText:   "{{sms_code}}",
					},
				},
			},
		},
	}

	pipeline, err := compileWorkflow(graph, nil)
	if err != nil {
		t.Fatalf("compileWorkflow failed: %v", err)
	}
	// call_login_1 should bridge to input setter -> sf_click_login -> nested sf_type -> call_login_2
	bridge1 := pipeline["call_login_1"]
	if bridge1 == nil || bridge1["action"] != "DoNothing" {
		t.Fatalf("expected call_login_1 bridge DoNothing, got %#v", bridge1)
	}
	next1, _ := bridge1["next"].([]string)
	if len(next1) != 1 || !strings.HasPrefix(next1[0], subflowPrefixMarker) || !strings.HasSuffix(next1[0], "__in_0") {
		t.Fatalf("expected call_login_1 to enter synthesized input node, got %#v", next1)
	}
	// Verify two call sites expanded into distinct prefixes
	bridge2 := pipeline["call_login_2"]
	next2, _ := bridge2["next"].([]string)
	if len(next2) != 1 || !strings.HasPrefix(next2[0], subflowPrefixMarker) || next2[0] == next1[0] {
		t.Fatalf("expected distinct expansion prefix for second call site, got %#v vs %#v", next1, next2)
	}
	// Package and import round-trip should preserve multi-canvas subflows
	archive, err := packageWorkflow(graph, nil)
	if err != nil {
		t.Fatalf("packageWorkflow failed: %v", err)
	}
	imported, _, err := importWorkflow(archive)
	if err != nil {
		t.Fatalf("importWorkflow failed: %v", err)
	}
	if len(imported.Subflows) != 2 || len(imported.Nodes) != 5 {
		t.Fatalf("expected 5 main nodes and 2 subflows restored, got %d nodes and %d subflows", len(imported.Nodes), len(imported.Subflows))
	}
	if imported.Subflows[0].ID != "sf_login" || len(imported.Subflows[0].Nodes) != 2 {
		t.Fatalf("unexpected restored subflow: %#v", imported.Subflows[0])
	}
}

func TestSubflowCycleDetection(t *testing.T) {
	graph := Workflow{
		Manifest: Manifest{
			ID:      "cycle_demo",
			Name:    "循环子流程",
			Version: "1.0.0",
			Tasks:   []Action{{ID: "main", Name: "主任务", Entry: "start"}},
		},
		Nodes: []WorkflowNode{
			{
				ID:          "start",
				Label:       "调用A",
				Recognition: "DirectHit",
				Action:      "CallSubflow",
				Subflow:     &WorkflowSubflowCall{SubflowID: "sf_a"},
			},
		},
		Subflows: []WorkflowSubflow{
			{
				ID:    "sf_a",
				Name:  "子流程A",
				Entry: "a1",
				Nodes: []WorkflowNode{
					{ID: "a1", Label: "调B", Recognition: "DirectHit", Action: "CallSubflow", Subflow: &WorkflowSubflowCall{SubflowID: "sf_b"}},
				},
			},
			{
				ID:    "sf_b",
				Name:  "子流程B",
				Entry: "b1",
				Nodes: []WorkflowNode{
					{ID: "b1", Label: "调A", Recognition: "DirectHit", Action: "CallSubflow", Subflow: &WorkflowSubflowCall{SubflowID: "sf_a"}},
				},
			},
		},
	}

	if _, err := compileWorkflow(graph, nil); err == nil || !strings.Contains(err.Error(), "循环调用") {
		t.Fatalf("expected subflow cycle error, got: %v", err)
	}
}
