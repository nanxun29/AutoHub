package main

import (
	"testing"
	"time"
)

func TestSharedVarWorkflowCompilePackageAndImport(t *testing.T) {
	wf := Workflow{
		Manifest: Manifest{
			ID:      "shared-var-demo",
			Name:    "跨设备协作演示",
			Version: "1.0.0",
			Tasks:   []Action{{ID: "sync", Name: "实时协作", Entry: "write_code"}},
		},
		Nodes: []WorkflowNode{
			{
				ID:          "write_code",
				Label:       "写入验证码",
				Recognition: "DirectHit",
				Action:      "SharedVar",
				SharedVar: &WorkflowSharedVar{
					Op:         "set",
					Key:        "sms_code",
					Value:      "{{code}}",
					TTLSeconds: 600,
				},
				Next: "wait_ready",
			},
			{
				ID:          "wait_ready",
				Label:       "等待对方就绪",
				Recognition: "DirectHit",
				Action:      "SharedVar",
				SharedVar: &WorkflowSharedVar{
					Op:             "wait",
					Namespace:      "team_room",
					Key:            "ready",
					Expected:       "1",
					TimeoutSeconds: 90,
					SaveAs:         "peer_state",
				},
			},
		},
	}

	archive, err := packageWorkflow(wf, nil)
	if err != nil {
		t.Fatalf("packageWorkflow failed: %v", err)
	}
	manifest, err := validateArchive(archive)
	if err != nil {
		t.Fatalf("validateArchive failed: %v", err)
	}
	if manifest.ID != "shared-var-demo" {
		t.Fatalf("unexpected manifest id: %s", manifest.ID)
	}

	imported, _, err := importWorkflow(archive)
	if err != nil {
		t.Fatalf("importWorkflow failed: %v", err)
	}
	byID := map[string]WorkflowNode{}
	for _, n := range imported.Nodes {
		byID[n.ID] = n
	}
	if byID["write_code"].Action != "SharedVar" || byID["write_code"].SharedVar == nil || byID["write_code"].SharedVar.Op != "set" {
		t.Fatalf("write_code not preserved on import: %+v", byID["write_code"])
	}
	if byID["wait_ready"].Action != "SharedVar" || byID["wait_ready"].SharedVar == nil || byID["wait_ready"].SharedVar.TimeoutSeconds != 90 || byID["wait_ready"].SharedVar.SaveAs != "peer_state" {
		t.Fatalf("wait_ready not preserved on import: %+v", byID["wait_ready"])
	}
}

func TestOrchestrationTemplateAndCondition(t *testing.T) {
	states := map[string]OrchestrationStepState{
		"s1": {
			StepID:  "s1",
			Status:  "done",
			Outputs: map[string]string{"roomCode": "8848", "ok": "true"},
		},
	}
	initial := map[string]string{"env": "prod"}
	shared := func(ns, key string) string {
		if ns == "orch123" && key == "token" {
			return "abc"
		}
		if ns == "global" && key == "flag" {
			return "yes"
		}
		return ""
	}

	got := interpolateOrchTemplate("room={{steps.s1.outputs.roomCode}} env={{vars.env}} run={{orchestration_run_id}} tok={{shared.token}} flg={{shared.global.flag}}", "orch123", states, initial, shared)
	want := "room=8848 env=prod run=orch123 tok=abc flg=yes"
	if got != want {
		t.Fatalf("interpolateOrchTemplate got %q, want %q", got, want)
	}

	if !evalOrchCondition("{{steps.s1.status}} == done", "orch123", states, initial, shared) {
		t.Fatalf("expected == condition to be true")
	}
	if evalOrchCondition("{{steps.s1.status}} != done", "orch123", states, initial, shared) {
		t.Fatalf("expected != condition to be false")
	}
	if !evalOrchCondition("{{steps.s1.outputs.ok}}", "orch123", states, initial, shared) {
		t.Fatalf("expected truthy condition to be true")
	}
	if evalOrchCondition("{{steps.missing.outputs.ok}}", "orch123", states, initial, shared) {
		t.Fatalf("expected empty condition to be false")
	}
}

func TestValidateOrchestrationStages(t *testing.T) {
	valid, err := validateOrchestrationStages([]OrchestrationStage{
		{
			Name: "建房",
			Steps: []OrchestrationStep{
				{ID: "host", Name: "主号建房", DeviceID: "d1", PluginID: "p1", ActionID: "create"},
			},
		},
		{
			Name: "组队",
			Steps: []OrchestrationStep{
				{ID: "alt1", Name: "小号1", DeviceID: "d2", PluginID: "p2", ActionID: "join", OnFailure: "continue"},
				{ID: "alt2", Name: "小号2", DeviceID: "d3", PluginID: "p2", ActionID: "join", OnFailure: "skip_stage"},
			},
		},
	})
	if err != nil {
		t.Fatalf("expected valid stages, got error: %v", err)
	}
	if len(valid) != 2 || valid[0].Steps[0].OnFailure != "stop" || valid[0].Steps[0].Count != 1 {
		t.Fatalf("unexpected normalized stages: %+v", valid)
	}

	// Duplicate step IDs must fail
	if _, err := validateOrchestrationStages([]OrchestrationStage{
		{Steps: []OrchestrationStep{
			{ID: "dup", DeviceID: "d1", PluginID: "p1", ActionID: "a1"},
			{ID: "dup", DeviceID: "d2", PluginID: "p1", ActionID: "a1"},
		}},
	}); err == nil {
		t.Fatalf("expected duplicate step ID error")
	}
}

func TestSharedVarHubInstantWakeup(t *testing.T) {
	var hub sharedVarHub
	ch, unsub := hub.subscribe("ns1", "k1")
	defer unsub()
	hub.notify("ns1", "k1")
	select {
	case <-ch:
	case <-time.After(200 * time.Millisecond):
		t.Fatalf("expected instant wakeup notification")
	}
}
