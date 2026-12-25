package main

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestMaskSecretValue(t *testing.T) {
	cases := []struct {
		in   string
		want string
	}{
		{"", ""},
		{"1234", "****"},
		{"123456", "1****6"},
		{"supersecret123", "su****23"},
	}
	for _, tc := range cases {
		if got := maskSecretValue(tc.in); got != tc.want {
			t.Fatalf("maskSecretValue(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestScheduleHookValidate(t *testing.T) {
	valid := []*ScheduleHook{
		nil,
		{Type: "action", Action: "WakeUp"},
		{Type: "action", Action: "WakeUp", Pin: "{{secret.pin}}"},
		{Type: "action", Action: "ScreenOff"},
		{Type: "plugin", PluginID: "demo", ActionID: "main"},
	}
	for i, h := range valid {
		if err := h.validate("钩子"); err != nil {
			t.Fatalf("valid case %d failed: %v", i, err)
		}
	}
	invalid := []*ScheduleHook{
		{Type: "unknown"},
		{Type: "action", Action: "Click"},
		{Type: "plugin", PluginID: "demo", ActionID: ""},
		{Type: "plugin", PluginID: "", ActionID: "main"},
	}
	for i, h := range invalid {
		if err := h.validate("钩子"); err == nil {
			t.Fatalf("invalid case %d expected error, got nil", i)
		}
	}
}

func TestScreenOffAndWakeUpPinCompileRoundTrip(t *testing.T) {
	graph := Workflow{
		Manifest: Manifest{
			ID:      "screen-test",
			Name:    "Screen Test",
			Version: "1.0.0",
			Tasks:   []Action{{ID: "main", Name: "Main", Entry: "wake"}},
		},
		Nodes: []WorkflowNode{
			{
				ID:          "wake",
				Label:       "Wake",
				Recognition: "DirectHit",
				Action:      "WakeUp",
				InputText:   "{{secret.unlock_pin}}",
				Next:        "off",
			},
			{
				ID:          "off",
				Label:       "Off",
				Recognition: "DirectHit",
				Action:      "ScreenOff",
			},
		},
	}

	compiled, err := compileWorkflow(graph, nil)
	if err != nil {
		t.Fatalf("compileWorkflow failed: %v", err)
	}
	raw, err := json.Marshal(compiled)
	if err != nil {
		t.Fatalf("marshal compiled failed: %v", err)
	}
	s := string(raw)
	if !strings.Contains(s, "AutoHubWakeUp") || !strings.Contains(s, "{{secret.unlock_pin}}") {
		t.Fatalf("compiled pipeline missing AutoHubWakeUp or PIN: %s", s)
	}
	if !strings.Contains(s, "AutoHubScreenOff") {
		t.Fatalf("compiled pipeline missing AutoHubScreenOff: %s", s)
	}

	wakeRaw, err := json.Marshal(compiled["wake"])
	if err != nil {
		t.Fatalf("marshal wake failed: %v", err)
	}
	wakeNode, err := importNode("wake", wakeRaw)
	if err != nil {
		t.Fatalf("importNode(wake) failed: %v", err)
	}
	if wakeNode.Action != "WakeUp" || wakeNode.InputText != "{{secret.unlock_pin}}" {
		t.Fatalf("imported wake node mismatch: %+v", wakeNode)
	}

	offRaw, err := json.Marshal(compiled["off"])
	if err != nil {
		t.Fatalf("marshal off failed: %v", err)
	}
	offNode, err := importNode("off", offRaw)
	if err != nil {
		t.Fatalf("importNode(off) failed: %v", err)
	}
	if offNode.Action != "ScreenOff" {
		t.Fatalf("imported off node mismatch: %+v", offNode)
	}
}
