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

func TestNormalizeAssistHistory(t *testing.T) {
	// Legacy instruction fallback
	h, err := normalizeAssistHistory(nil, "  帮我分析流程  ")
	if err != nil {
		t.Fatalf("unexpected err: %v", err)
	}
	if len(h) != 1 || h[0].Role != "user" || h[0].Content != "帮我分析流程" {
		t.Fatalf("unexpected history: %#v", h)
	}

	// Filters invalid roles and empty items
	h, err = normalizeAssistHistory([]aiAssistHistoryItem{
		{Role: "system", Content: "ignore me"},
		{Role: "user", Content: "第一轮"},
		{Role: "assistant", Content: "  "},
		{Role: "assistant", Content: "回复一"},
		{Role: "user", Content: "第二轮"},
	}, "")
	if err != nil {
		t.Fatalf("unexpected err: %v", err)
	}
	if len(h) != 3 || h[0].Content != "第一轮" || h[1].Content != "回复一" || h[2].Content != "第二轮" {
		t.Fatalf("unexpected cleaned history: %#v", h)
	}

	// Empty should error
	if _, err := normalizeAssistHistory(nil, "   "); err == nil {
		t.Fatal("expected error for empty input")
	}
}

func TestRunWorkflowAssistConversationalAndProposal(t *testing.T) {
	baseGraph := Workflow{
		Manifest: Manifest{
			ID:      "demo",
			Name:    "Demo",
			Version: "1.0.0",
			Tasks:   []Action{{ID: "main", Name: "主任务", Entry: "start"}},
		},
		Nodes: []WorkflowNode{
			{ID: "start", Label: "开始", X: 120, Y: 200, Recognition: "DirectHit", Action: "DoNothing"},
		},
	}

	t.Run("pure chat JSON reply without workflow", func(t *testing.T) {
		var calls int
		ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			calls++
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"choices":[{"message":{"content":"{\"reply\":\"目前只有一个开始节点，建议先加上启动应用和等待节点。\",\"workflow\":null}"}}]}`))
		}))
		defer ts.Close()

		cfg := AIConfig{BaseURL: ts.URL + "/v1", Model: "mock-chat"}
		res, err := runWorkflowAssist(context.Background(), cfg, baseGraph, nil, nil, []aiAssistHistoryItem{
			{Role: "user", Content: "帮我看看当前流程有什么问题？"},
		}, "")
		if err != nil {
			t.Fatalf("runWorkflowAssist failed: %v", err)
		}
		if calls != 1 {
			t.Fatalf("expected 1 LLM call, got %d", calls)
		}
		if res.Workflow != nil {
			t.Fatalf("expected nil workflow for pure chat, got %#v", res.Workflow)
		}
		if !res.Valid || !strings.Contains(res.Reply, "启动应用") {
			t.Fatalf("unexpected result: %#v", res)
		}
	})

	t.Run("plain text fallback when model skips JSON envelope", func(t *testing.T) {
		ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"choices":[{"message":{"content":"你可以先在异常分支里加一个 Sleep 1000ms，再用 AIAct 关闭弹窗。"}}]}`))
		}))
		defer ts.Close()

		cfg := AIConfig{BaseURL: ts.URL + "/v1", Model: "mock-chat"}
		res, err := runWorkflowAssist(context.Background(), cfg, baseGraph, nil, nil, []aiAssistHistoryItem{
			{Role: "user", Content: "弹窗怎么处理比较稳妥？"},
		}, "")
		if err != nil {
			t.Fatalf("runWorkflowAssist failed: %v", err)
		}
		if res.Workflow != nil || !res.Valid {
			t.Fatalf("expected valid pure chat fallback, got %#v", res)
		}
		if !strings.Contains(res.Reply, "AIAct") {
			t.Fatalf("unexpected reply: %q", res.Reply)
		}
	})

	t.Run("multi-turn workflow proposal validates and preserves positions", func(t *testing.T) {
		var receivedRoles []string
		ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			var body struct {
				Messages []struct {
					Role string `json:"role"`
				} `json:"messages"`
			}
			_ = json.NewDecoder(r.Body).Decode(&body)
			for _, m := range body.Messages {
				receivedRoles = append(receivedRoles, m.Role)
			}
			proposal := map[string]any{
				"reply":   "已为你追加了一个 1 秒等待节点。",
				"summary": "新增等待 1 秒节点",
				"workflow": map[string]any{
					"manifest": map[string]any{
						"id":    "demo",
						"tasks": []map[string]any{{"id": "main", "name": "主任务", "entry": "start"}},
					},
					"nodes": []map[string]any{
						{"id": "start", "label": "开始", "x": 0, "y": 0, "recognition": "DirectHit", "action": "DoNothing", "next": "wait_1s"},
						{"id": "wait_1s", "label": "等待 1 秒", "x": 0, "y": 0, "recognition": "DirectHit", "action": "Sleep", "duration": 1000},
					},
				},
			}
			contentBytes, _ := json.Marshal(proposal)
			respPayload := map[string]any{
				"choices": []map[string]any{
					{"message": map[string]any{"content": string(contentBytes)}},
				},
			}
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(respPayload)
		}))
		defer ts.Close()

		cfg := AIConfig{BaseURL: ts.URL + "/v1", Model: "mock-chat"}
		res, err := runWorkflowAssist(context.Background(), cfg, baseGraph, nil, nil, []aiAssistHistoryItem{
			{Role: "user", Content: "当前流程缺什么？"},
			{Role: "assistant", Content: "建议在开始后加一个等待节点。"},
			{Role: "user", Content: "好的，按你说的帮我加上吧"},
		}, "")
		if err != nil {
			t.Fatalf("runWorkflowAssist failed: %v", err)
		}
		if len(receivedRoles) != 4 || receivedRoles[0] != "system" || receivedRoles[1] != "user" || receivedRoles[2] != "assistant" || receivedRoles[3] != "user" {
			t.Fatalf("unexpected forwarded roles: %v", receivedRoles)
		}
		if !res.Valid || res.Workflow == nil || len(res.Workflow.Nodes) != 2 {
			t.Fatalf("expected valid 2-node workflow, got %#v", res)
		}
		if res.Workflow.Nodes[0].X != 120 || res.Workflow.Nodes[0].Y != 200 {
			t.Fatalf("expected existing node position preserved (120,200), got (%v,%v)", res.Workflow.Nodes[0].X, res.Workflow.Nodes[0].Y)
		}
		if res.Workflow.Nodes[1].X == 0 && res.Workflow.Nodes[1].Y == 0 {
			t.Fatalf("expected new node auto-placed, got (0,0)")
		}
	})

	t.Run("streaming markdown plus fenced autohub-workflow hides raw JSON from deltas", func(t *testing.T) {
		proposalJSON := `{"summary":"追加等待节点","workflow":{"manifest":{"id":"demo","tasks":[{"id":"main","name":"主任务","entry":"start"}]},"nodes":[{"id":"start","label":"开始","x":0,"y":0,"recognition":"DirectHit","action":"DoNothing","next":"wait_1s"},{"id":"wait_1s","label":"等待1秒","x":0,"y":0,"recognition":"DirectHit","action":"Sleep","duration":1000}]}}`
		chunks := []string{
			"### 修改说明\n\n- 在**开始**后追加 `Sleep` 节点\n\n`",
			"``autohub-",
			"workflow\n",
			proposalJSON[:40],
			proposalJSON[40:] + "\n```",
		}
		ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "text/event-stream")
			flusher, _ := w.(http.Flusher)
			for _, c := range chunks {
				line, _ := json.Marshal(map[string]any{
					"choices": []map[string]any{
						{"delta": map[string]any{"content": c}},
					},
				})
				_, _ = w.Write([]byte("data: " + string(line) + "\n\n"))
				if flusher != nil {
					flusher.Flush()
				}
			}
			_, _ = w.Write([]byte("data: [DONE]\n\n"))
		}))
		defer ts.Close()

		var streamed strings.Builder
		var stages []string
		cfg := AIConfig{BaseURL: ts.URL + "/v1", Model: "mock-stream"}
		res, err := runWorkflowAssistStream(
			context.Background(),
			cfg,
			baseGraph,
			nil,
			nil,
			[]aiAssistHistoryItem{{Role: "user", Content: "帮我加个等待节点"}},
			"",
			func(chunk string) { streamed.WriteString(chunk) },
			func(stage string) { stages = append(stages, stage) },
		)
		if err != nil {
			t.Fatalf("runWorkflowAssistStream failed: %v", err)
		}
		if strings.Contains(streamed.String(), "autohub-workflow") || strings.Contains(streamed.String(), `"workflow"`) {
			t.Fatalf("workflow fence leaked into streamed text: %q", streamed.String())
		}
		if !strings.Contains(streamed.String(), "### 修改说明") || !strings.Contains(streamed.String(), "`Sleep`") {
			t.Fatalf("unexpected streamed markdown: %q", streamed.String())
		}
		if len(stages) != 1 || stages[0] != "generating_workflow" {
			t.Fatalf("unexpected stages: %v", stages)
		}
		if !res.Valid || res.Workflow == nil || len(res.Workflow.Nodes) != 2 || res.Summary != "追加等待节点" {
			t.Fatalf("unexpected final result: %#v", res)
		}
		if res.Workflow.Nodes[0].X != 120 || res.Workflow.Nodes[0].Y != 200 {
			t.Fatalf("expected existing node position preserved, got (%v,%v)", res.Workflow.Nodes[0].X, res.Workflow.Nodes[0].Y)
		}
	})
}


