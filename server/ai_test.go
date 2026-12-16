package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestExtractJSONObject(t *testing.T) {
	cases := []struct {
		in   string
		want string
	}{
		{"```json\n{\"action\":\"click\",\"x\":500}\n```", `{"action":"click","x":500}`},
		{"Here is the result: {\"ok\":true} thanks", `{"ok":true}`},
		{`{"summary":"ok"}`, `{"summary":"ok"}`},
	}
	for _, tc := range cases {
		if got := extractJSONObject(tc.in); got != tc.want {
			t.Fatalf("extractJSONObject(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestNormToPixel(t *testing.T) {
	if got := normToPixel(0, 1080); got != 0 {
		t.Fatalf("got %d, want 0", got)
	}
	if got := normToPixel(1000, 1080); got != 1079 {
		t.Fatalf("got %d, want 1079", got)
	}
	if got := normToPixel(500, 1080); got != 540 {
		t.Fatalf("got %d, want 540", got)
	}
	if got := normToPixel(-50, 1080); got != 0 {
		t.Fatalf("negative clamp got %d, want 0", got)
	}
	if got := normToPixel(1500, 1080); got != 1079 {
		t.Fatalf("overflow clamp got %d, want 1079", got)
	}
}

func TestAIEndpointAndMaskKey(t *testing.T) {
	if got := aiEndpointURL("https://api.openai.com/v1/"); got != "https://api.openai.com/v1/chat/completions" {
		t.Fatalf("unexpected url: %s", got)
	}
	if got := aiEndpointURL("https://example.com/v1/chat/completions"); got != "https://example.com/v1/chat/completions" {
		t.Fatalf("unexpected url: %s", got)
	}
	if got := maskAPIKey("sk-1234567890abcd"); got != "sk-1...abcd" {
		t.Fatalf("unexpected mask: %s", got)
	}
	if got := maskAPIKey(""); got != "" {
		t.Fatalf("unexpected empty mask: %s", got)
	}
}

func TestCallChatCompletionMock(t *testing.T) {
	var gotAuth string
	var gotModel string
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/chat/completions" {
			t.Errorf("unexpected path: %s", r.URL.Path)
		}
		gotAuth = r.Header.Get("Authorization")
		var body struct {
			Model string `json:"model"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		gotModel = body.Model
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"choices":[{"message":{"content":"{\"action\":\"click\",\"x\":500,\"y\":300,\"reason\":\"关闭弹窗\"}"}}]}`))
	}))
	defer ts.Close()

	cfg := AIConfig{
		Name:    "mock",
		BaseURL: ts.URL + "/v1",
		APIKey:  "sk-test-key",
		Model:   "qwen-vl-max",
		Vision:  true,
	}
	reply, err := callChatCompletion(context.Background(), cfg, []aiChatMessage{
		{Role: "user", Content: "test"},
	}, 100, 0.1)
	if err != nil {
		t.Fatalf("callChatCompletion failed: %v", err)
	}
	if gotAuth != "Bearer sk-test-key" {
		t.Fatalf("auth = %q, want Bearer sk-test-key", gotAuth)
	}
	if gotModel != "qwen-vl-max" {
		t.Fatalf("model = %q, want qwen-vl-max", gotModel)
	}
	if !strings.Contains(reply, `"action":"click"`) {
		t.Fatalf("unexpected reply: %s", reply)
	}
}

func TestAIActWorkflowCompileAndImportRoundTrip(t *testing.T) {
	graph := Workflow{
		Manifest: Manifest{
			ID:      "ai-demo",
			Name:    "AI Demo",
			Version: "1.0.0",
			Tasks:   []Action{{ID: "main", Name: "主任务", Entry: "ai_close_ad"}},
		},
		Nodes: []WorkflowNode{
			{
				ID:          "ai_close_ad",
				Label:       "AI 关闭弹窗",
				Recognition: "DirectHit",
				Action:      "AIAct",
				AI: &WorkflowAIAct{
					Prompt:   "关闭当前屏幕上的广告弹窗",
					MaxSteps: 4,
					ConfigID: "cfg_1",
				},
			},
		},
	}
	pipeline, err := compileWorkflow(graph, nil)
	if err != nil {
		t.Fatalf("compileWorkflow failed: %v", err)
	}
	node := pipeline["ai_close_ad"]
	if node["action"] != "Custom" || node["custom_action"] != aiActAction {
		t.Fatalf("unexpected compiled AIAct node: %#v", node)
	}

	raw, err := json.Marshal(node)
	if err != nil {
		t.Fatalf("marshal compiled node: %v", err)
	}
	imported, err := importNode("ai_close_ad", raw)
	if err != nil {
		t.Fatalf("importNode failed: %v", err)
	}
	if imported.Action != "AIAct" || imported.AI == nil {
		t.Fatalf("unexpected imported node: %#v", imported)
	}
	if imported.AI.Prompt != "关闭当前屏幕上的广告弹窗" || imported.AI.MaxSteps != 4 || imported.AI.ConfigID != "cfg_1" {
		t.Fatalf("unexpected imported AI params: %#v", imported.AI)
	}

	// Empty prompt should fail compilation
	bad := graph
	bad.Nodes = []WorkflowNode{{ID: "ai_close_ad", Label: "AI", Recognition: "DirectHit", Action: "AIAct", AI: &WorkflowAIAct{Prompt: "  "}}}
	if _, err := compileWorkflow(bad, nil); err == nil {
		t.Fatal("expected error for empty AIAct prompt")
	}

	// Out of range maxSteps should fail
	bad.Nodes = []WorkflowNode{{ID: "ai_close_ad", Label: "AI", Recognition: "DirectHit", Action: "AIAct", AI: &WorkflowAIAct{Prompt: "点击", MaxSteps: 20}}}
	if _, err := compileWorkflow(bad, nil); err == nil {
		t.Fatal("expected error for maxSteps > 8")
	}
}
