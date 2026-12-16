package main

import (
	"testing"
)

func TestNewActionsCompileImportAndValidateAll(t *testing.T) {
	graph := Workflow{
		Manifest: Manifest{
			ID:      "ops-actions",
			Name:    "Ops Actions",
			Version: "1.0.0",
			Tasks:   []Action{{ID: "main", Name: "主任务", Entry: "wake"}},
		},
		Nodes: []WorkflowNode{
			{
				ID:          "wake",
				Label:       "唤醒亮屏",
				Recognition: "DirectHit",
				Action:      "WakeUp",
				Note:        "凌晨先亮屏",
				Group:       "准备阶段",
				Next:        "clear",
			},
			{
				ID:          "clear",
				Label:       "清空输入",
				Recognition: "DirectHit",
				Action:      "ClearInput",
				Next:        "http_push",
			},
			{
				ID:          "http_push",
				Label:       "上报结果",
				Recognition: "DirectHit",
				Action:      "HttpRequest",
				HTTP: &WorkflowHTTP{
					Method:         "POST",
					URL:            "https://example.com/hook?code={{last_code}}",
					Headers:        map[string]string{"X-Token": "abc"},
					Body:           `{"msg":"ok"}`,
					SaveAs:         "resp_text",
					TimeoutSeconds: 10,
				},
			},
		},
	}

	archive, err := packageWorkflow(graph, nil)
	if err != nil {
		t.Fatalf("packageWorkflow failed: %v", err)
	}
	imported, _, err := importWorkflow(archive)
	if err != nil {
		t.Fatalf("importWorkflow failed: %v", err)
	}
	byID := map[string]WorkflowNode{}
	for _, n := range imported.Nodes {
		byID[n.ID] = n
	}
	if byID["wake"].Action != "WakeUp" {
		t.Fatalf("wake action = %q", byID["wake"].Action)
	}
	if byID["clear"].Action != "ClearInput" {
		t.Fatalf("clear action = %q", byID["clear"].Action)
	}
	if byID["http_push"].Action != "HttpRequest" || byID["http_push"].HTTP == nil || byID["http_push"].HTTP.SaveAs != "resp_text" {
		t.Fatalf("http_push mismatch: %#v", byID["http_push"])
	}

	// Test multi-error collection
	bad := Workflow{
		Manifest: Manifest{
			ID:      "bad-multi",
			Name:    "Bad Multi",
			Version: "1.0.0",
			Tasks:   []Action{{ID: "main", Name: "主任务", Entry: "n1"}},
		},
		Nodes: []WorkflowNode{
			{ID: "n1", Label: "空HTTP", Recognition: "DirectHit", Action: "HttpRequest", HTTP: &WorkflowHTTP{URL: ""}},
			{ID: "n2", Label: "空AI", Recognition: "DirectHit", Action: "AIAct", AI: &WorkflowAIAct{Prompt: ""}},
		},
	}
	issues := validateWorkflowAll(bad, nil)
	if len(issues) < 2 {
		t.Fatalf("expected >=2 issues from validateWorkflowAll, got %d: %#v", len(issues), issues)
	}
}

func TestWorkflowJSONPreservesDefaultsAndNoteGroup(t *testing.T) {
	graph := Workflow{
		Manifest: Manifest{
			ID:      "json-meta",
			Name:    "JSON Meta",
			Version: "1.0.0",
			Tasks:   []Action{{ID: "main", Name: "主任务", Entry: "n1"}},
		},
		Defaults:     &WorkflowDefaults{Timeout: intPtr(12000)},
		TaskDefaults: map[string]*WorkflowDefaults{"main": {Attempts: intPtr(3)}},
		Nodes: []WorkflowNode{
			{ID: "n1", Label: "步骤1", Recognition: "DirectHit", Action: "WakeUp", Note: "测试备注", Group: "初始化"},
		},
	}
	docs, err := exportWorkflowJSON(graph)
	if err != nil {
		t.Fatalf("exportWorkflowJSON failed: %v", err)
	}
	applied, err := applyWorkflowJSON(graph, false, docs)
	if err != nil {
		t.Fatalf("applyWorkflowJSON failed: %v", err)
	}
	if applied.Defaults == nil || *applied.Defaults.Timeout != 12000 {
		t.Fatalf("defaults lost after applyWorkflowJSON: %#v", applied.Defaults)
	}
	if applied.TaskDefaults["main"] == nil || *applied.TaskDefaults["main"].Attempts != 3 {
		t.Fatalf("taskDefaults lost after applyWorkflowJSON: %#v", applied.TaskDefaults)
	}
	if applied.Nodes[0].Note != "测试备注" || applied.Nodes[0].Group != "初始化" {
		t.Fatalf("note/group lost after applyWorkflowJSON: %#v", applied.Nodes[0])
	}
}
