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

	t.Run("multi-turn workflow proposal via replace_workflow tool validates and preserves positions", func(t *testing.T) {
		var receivedRoles []string
		var receivedTools []string
		round := 0
		ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			round++
			var body struct {
				Messages []struct {
					Role       string `json:"role"`
					ToolCallID string `json:"tool_call_id"`
				} `json:"messages"`
				Tools []struct {
					Function struct {
						Name string `json:"name"`
					} `json:"function"`
				} `json:"tools"`
			}
			_ = json.NewDecoder(r.Body).Decode(&body)
			if round == 1 {
				for _, m := range body.Messages {
					receivedRoles = append(receivedRoles, m.Role)
				}
				for _, tl := range body.Tools {
					receivedTools = append(receivedTools, tl.Function.Name)
				}
				argsBytes, _ := json.Marshal(map[string]any{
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
				})
				respPayload := map[string]any{
					"choices": []map[string]any{
						{
							"message": map[string]any{
								"content": "好的，我来为你追加等待节点。",
								"tool_calls": []map[string]any{
									{
										"id":   "call_replace_1",
										"type": "function",
										"function": map[string]any{
											"name":      "replace_workflow",
											"arguments": string(argsBytes),
										},
									},
								},
							},
						},
					},
				}
				w.Header().Set("Content-Type", "application/json")
				_ = json.NewEncoder(w).Encode(respPayload)
				return
			}
			// Round 2: verify role="tool" message with matching tool_call_id
			lastMsg := body.Messages[len(body.Messages)-1]
			if lastMsg.Role != "tool" || lastMsg.ToolCallID != "call_replace_1" {
				t.Errorf("expected role=tool tool_call_id=call_replace_1, got %#v", lastMsg)
			}
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"choices": []map[string]any{
					{"message": map[string]any{"content": "已为你追加了一个 1 秒等待节点。"}},
				},
			})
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
		if len(receivedTools) != 4 {
			t.Fatalf("expected 4 canvas tools registered, got %v", receivedTools)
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

	t.Run("streaming chunked tool_calls merges null continuation chunks cleanly", func(t *testing.T) {
		proposalJSON := `{"summary":"追加等待节点","workflow":{"manifest":{"id":"demo","tasks":[{"id":"main","name":"主任务","entry":"start"}]},"nodes":[{"id":"start","label":"开始","x":0,"y":0,"recognition":"DirectHit","action":"DoNothing","next":"wait_1s"},{"id":"wait_1s","label":"等待1秒","x":0,"y":0,"recognition":"DirectHit","action":"Sleep","duration":1000}]}}`
		round := 0
		ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			round++
			w.Header().Set("Content-Type", "text/event-stream")
			flusher, _ := w.(http.Flusher)
			writeData := func(raw string) {
				_, _ = w.Write([]byte("data: " + raw + "\n\n"))
				if flusher != nil {
					flusher.Flush()
				}
			}
			if round == 1 {
				writeData(`{"choices":[{"delta":{"content":"### 修改说明\n\n- 在**开始**后追加 ` + "`Sleep`" + ` 节点"}}]}`)
				// First tool_call chunk with id + name + first part of arguments
				firstChunk, _ := json.Marshal(map[string]any{
					"choices": []map[string]any{
						{"delta": map[string]any{
							"tool_calls": []map[string]any{
								{
									"index": 0,
									"id":    "call_stream_1",
									"type":  "function",
									"function": map[string]any{
										"name":      "replace_workflow",
										"arguments": proposalJSON[:40],
									},
								},
							},
						}},
					},
				})
				writeData(string(firstChunk))
				// Continuation chunk with explicit null id & function.name (SGLang/vLLM behavior)
				contChunk, _ := json.Marshal(map[string]any{
					"choices": []map[string]any{
						{"delta": map[string]any{
							"tool_calls": []map[string]any{
								{
									"index": 0,
									"id":    nil,
									"type":  nil,
									"function": map[string]any{
										"name":      nil,
										"arguments": proposalJSON[40:],
									},
								},
							},
						}},
					},
				})
				writeData(string(contChunk))
				writeData("[DONE]")
				return
			}
			writeData(`{"choices":[{"delta":{"content":"已更新画布并通过校验。"}}]}`)
			writeData("[DONE]")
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
		if strings.Contains(streamed.String(), `"workflow"`) {
			t.Fatalf("raw tool arguments leaked into streamed text: %q", streamed.String())
		}
		if !strings.Contains(streamed.String(), "### 修改说明") || !strings.Contains(streamed.String(), "`Sleep`") {
			t.Fatalf("unexpected streamed markdown: %q", streamed.String())
		}
		if len(stages) != 1 || stages[0] != "generating_workflow" {
			t.Fatalf("unexpected stages: %v", stages)
		}
		if !res.Valid || res.Workflow == nil || len(res.Workflow.Nodes) != 2 {
			t.Fatalf("unexpected final result: %#v", res)
		}
		if res.Workflow.Nodes[0].X != 120 || res.Workflow.Nodes[0].Y != 200 {
			t.Fatalf("expected existing node position preserved, got (%v,%v)", res.Workflow.Nodes[0].X, res.Workflow.Nodes[0].Y)
		}
	})

	t.Run("streaming forwards reasoning_content, preserves it on tool turns, and disables upstream gzip", func(t *testing.T) {
		var gotAcceptEncoding string
		var round2AssistantReasoning string
		round := 0
		ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			round++
			gotAcceptEncoding = r.Header.Get("Accept-Encoding")
			if round == 2 {
				var body struct {
					Messages []aiChatMessage `json:"messages"`
				}
				_ = json.NewDecoder(r.Body).Decode(&body)
				for _, m := range body.Messages {
					if m.Role == "assistant" && len(m.ToolCalls) > 0 {
						round2AssistantReasoning = m.ReasoningContent
					}
				}
			}
			w.Header().Set("Content-Type", "text/event-stream")
			if round == 1 {
				_, _ = w.Write([]byte("data: {\"choices\":[{\"delta\":{\"reasoning_content\":\"先分析流程结构\"}}]}\n\n"))
				_, _ = w.Write([]byte("data: {\"choices\":[{\"delta\":{\"reasoning_content\":\"再给建议\"}}]}\n\n"))
				_, _ = w.Write([]byte("data: {\"choices\":[{\"delta\":{\"tool_calls\":[{\"index\":0,\"id\":\"call_r1\",\"type\":\"function\",\"function\":{\"name\":\"upsert_node\",\"arguments\":\"{\\\"afterNodeId\\\":\\\"start\\\",\\\"node\\\":{\\\"id\\\":\\\"w1\\\",\\\"label\\\":\\\"等待\\\",\\\"recognition\\\":\\\"DirectHit\\\",\\\"action\\\":\\\"Sleep\\\",\\\"duration\\\":1000}}\"}}]}}]}\n\n"))
				_, _ = w.Write([]byte("data: [DONE]\n\n"))
				return
			}
			_, _ = w.Write([]byte("data: {\"choices\":[{\"delta\":{\"content\":\"建议增加等待节点。\"}}]}\n\n"))
			_, _ = w.Write([]byte("data: [DONE]\n\n"))
		}))
		defer ts.Close()

		var gotReasoning, gotContent strings.Builder
		cfg := AIConfig{BaseURL: ts.URL + "/v1", Model: "deepseek-reasoner"}
		res, err := runWorkflowAssistAgent(
			context.Background(),
			cfg,
			baseGraph,
			nil,
			nil,
			[]aiAssistHistoryItem{{Role: "user", Content: "分析并加个等待"}},
			"",
			nil,
			aiAssistCallbacks{
				OnText:      func(c string) { gotContent.WriteString(c) },
				OnReasoning: func(c string) { gotReasoning.WriteString(c) },
			},
		)
		if err != nil {
			t.Fatalf("runWorkflowAssistAgent failed: %v", err)
		}
		if gotAcceptEncoding != "identity" {
			t.Fatalf("Accept-Encoding = %q, want identity", gotAcceptEncoding)
		}
		if gotReasoning.String() != "先分析流程结构再给建议" || res.Reasoning != "先分析流程结构再给建议" {
			t.Fatalf("unexpected reasoning: stream=%q final=%q", gotReasoning.String(), res.Reasoning)
		}
		if round2AssistantReasoning != "先分析流程结构再给建议" {
			t.Fatalf("expected reasoning_content echoed back on assistant tool_calls message, got %q", round2AssistantReasoning)
		}
		if gotContent.String() != "建议增加等待节点。" || res.Reply != "建议增加等待节点。" {
			t.Fatalf("unexpected content: stream=%q final=%q", gotContent.String(), res.Reply)
		}
	})

	t.Run("agent tool loop captures widgets with vision screenshot then mutates workflow", func(t *testing.T) {
		round := 0
		var sawToolRole, sawVisionUserMsg bool
		ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			round++
			var reqBody struct {
				Messages []struct {
					Role       string `json:"role"`
					ToolCallID string `json:"tool_call_id"`
					Content    any    `json:"content"`
				} `json:"messages"`
			}
			_ = json.NewDecoder(r.Body).Decode(&reqBody)
			if round == 2 {
				for _, m := range reqBody.Messages {
					if m.Role == "tool" && m.ToolCallID == "call_cap_1" {
						sawToolRole = true
					}
					if m.Role == "user" {
						if parts, ok := m.Content.([]any); ok && len(parts) >= 2 {
							sawVisionUserMsg = true
						}
					}
				}
			}

			w.Header().Set("Content-Type", "text/event-stream")
			switch round {
			case 1:
				line, _ := json.Marshal(map[string]any{
					"choices": []map[string]any{
						{"delta": map[string]any{
							"content": "我先抓取真机画面查看签到按钮。",
							"tool_calls": []map[string]any{
								{"index": 0, "id": "call_cap_1", "type": "function", "function": map[string]any{"name": "capture_widgets", "arguments": "{}"}},
							},
						}},
					},
				})
				_, _ = w.Write([]byte("data: " + string(line) + "\n\n"))
			case 2:
				argsBytes, _ := json.Marshal(map[string]any{
					"afterNodeId": "start",
					"node": map[string]any{
						"id":             "click_checkin",
						"label":          "点击签到",
						"recognition":    "AndroidWidget",
						"action":         "Click",
						"widgetSelector": map[string]any{"resourceId": "com.demo:id/btn_checkin", "text": "立即签到"},
					},
				})
				line, _ := json.Marshal(map[string]any{
					"choices": []map[string]any{
						{"delta": map[string]any{
							"tool_calls": []map[string]any{
								{"index": 0, "id": "call_up_1", "type": "function", "function": map[string]any{"name": "upsert_node", "arguments": string(argsBytes)}},
							},
						}},
					},
				})
				_, _ = w.Write([]byte("data: " + string(line) + "\n\n"))
			default:
				_, _ = w.Write([]byte("data: {\"choices\":[{\"delta\":{\"content\":\"已定位到签到按钮并为你写入节点。\"}}]}\n\n"))
			}
			_, _ = w.Write([]byte("data: [DONE]\n\n"))
		}))
		defer ts.Close()

		var streamed strings.Builder
		var calledTools []string
		deviceCtx := &aiAssistDeviceContext{
			DeviceID:        "dev-1",
			DeviceName:      "Pixel 8",
			AllowControl:    true,
			SupportsControl: true,
			ExecuteTool: func(ctx context.Context, call aiToolCall) aiToolOutput {
				calledTools = append(calledTools, call.Tool)
				return aiToolOutput{
					OK:          true,
					Summary:     "提取到 1 个控件",
					TextForLLM:  `控件列表：[{"resourceId":"com.demo:id/btn_checkin","text":"立即签到","bounds":[100,200,300,280]}]`,
					ImageBase64: "ZmFrZV9qcGVn",
				}
			},
		}
		cfg := AIConfig{BaseURL: ts.URL + "/v1", Model: "mock-agent", Vision: true}
		res, err := runWorkflowAssistAgent(
			context.Background(),
			cfg,
			baseGraph,
			nil,
			nil,
			[]aiAssistHistoryItem{{Role: "user", Content: "结合真机画面加个点击签到节点"}},
			"",
			deviceCtx,
			aiAssistCallbacks{
				OnText: func(c string) { streamed.WriteString(c) },
			},
		)
		if err != nil {
			t.Fatalf("runWorkflowAssistAgent failed: %v", err)
		}
		if round != 3 {
			t.Fatalf("expected 3 LLM rounds, got %d", round)
		}
		if !sawToolRole || !sawVisionUserMsg {
			t.Fatalf("expected role=tool (%v) and follow-up vision user msg (%v)", sawToolRole, sawVisionUserMsg)
		}
		if len(calledTools) != 1 || calledTools[0] != "capture_widgets" {
			t.Fatalf("unexpected called tools: %v", calledTools)
		}
		if !res.Valid || res.Workflow == nil || len(res.Workflow.Nodes) != 2 || len(res.ToolSteps) != 2 {
			t.Fatalf("unexpected final agent result: %#v", res)
		}
	})
}

func TestValidateRemoteAction(t *testing.T) {
	a := remoteActionPayload{Action: "click", X: 540, Y: 1200}
	if err := validateRemoteAction(&a); err != nil {
		t.Fatalf("valid click failed: %v", err)
	}
	badCoord := remoteActionPayload{Action: "click", X: -1, Y: 100}
	if err := validateRemoteAction(&badCoord); err == nil {
		t.Fatal("expected error for negative coordinate")
	}
	app := remoteActionPayload{Action: "startApp", Package: "com.example.demo"}
	if err := validateRemoteAction(&app); err != nil || app.Action != "startApp" {
		t.Fatalf("valid startApp failed: %v (%#v)", err, app)
	}
	badApp := remoteActionPayload{Action: "startApp", Package: "bad;rm -rf /"}
	if err := validateRemoteAction(&badApp); err == nil {
		t.Fatal("expected error for invalid package name")
	}
}

func TestNativeToolErrorSelfHealingAndMultiCall(t *testing.T) {
	baseGraph := Workflow{
		Manifest: Manifest{
			ID:      "demo",
			Name:    "Demo",
			Version: "1.0.0",
			Tasks:   []Action{{ID: "main", Name: "主任务", Entry: "start"}},
		},
		Nodes: []WorkflowNode{
			{ID: "start", Label: "开始", X: 100, Y: 150, Recognition: "DirectHit", Action: "DoNothing"},
		},
	}

	round := 0
	var sawErrorFeedback bool
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		round++
		var reqBody struct {
			Messages []struct {
				Role    string `json:"role"`
				Content any    `json:"content"`
			} `json:"messages"`
		}
		_ = json.NewDecoder(r.Body).Decode(&reqBody)
		if round == 2 {
			for _, m := range reqBody.Messages {
				if m.Role == "tool" {
					if s, ok := m.Content.(string); ok && strings.Contains(s, "解析失败") {
						sawErrorFeedback = true
					}
				}
			}
		}

		w.Header().Set("Content-Type", "text/event-stream")
		switch round {
		case 1:
			// Malformed JSON arguments -> harness feeds error back via role="tool"
			line, _ := json.Marshal(map[string]any{
				"choices": []map[string]any{
					{"delta": map[string]any{
						"tool_calls": []map[string]any{
							{"index": 0, "id": "call_bad", "type": "function", "function": map[string]any{"name": "upsert_node", "arguments": "{bad_json"}},
						},
					}},
				},
			})
			_, _ = w.Write([]byte("data: " + string(line) + "\n\n"))
		case 2:
			// Multi-tool call in a single turn: upsert_node + connect_nodes
			line, _ := json.Marshal(map[string]any{
				"choices": []map[string]any{
					{"delta": map[string]any{
						"tool_calls": []map[string]any{
							{"index": 0, "id": "call_ok_1", "type": "function", "function": map[string]any{"name": "upsert_node", "arguments": `{"node":{"id":"step2","label":"等待","recognition":"DirectHit","action":"Sleep","duration":500}}`}},
							{"index": 1, "id": "call_ok_2", "type": "function", "function": map[string]any{"name": "connect_nodes", "arguments": `{"from":"start","to":"step2","edge":"next"}`}},
						},
					}},
				},
			})
			_, _ = w.Write([]byte("data: " + string(line) + "\n\n"))
		default:
			_, _ = w.Write([]byte("data: {\"choices\":[{\"delta\":{\"content\":\"已修正并完成连线。\"}}]}\n\n"))
		}
		_, _ = w.Write([]byte("data: [DONE]\n\n"))
	}))
	defer ts.Close()

	res, err := runWorkflowAssistAgent(
		context.Background(),
		AIConfig{BaseURL: ts.URL + "/v1", Model: "mock-heal"},
		baseGraph,
		nil,
		nil,
		[]aiAssistHistoryItem{{Role: "user", Content: "加个等待并连线"}},
		"",
		nil,
		aiAssistCallbacks{OnText: func(string) {}},
	)
	if err != nil {
		t.Fatalf("runWorkflowAssistAgent failed: %v", err)
	}
	if !sawErrorFeedback {
		t.Fatal("expected malformed JSON error fed back to model via role=tool")
	}
	if !res.Valid || res.Workflow == nil || len(res.Workflow.Nodes) != 2 || res.Workflow.Nodes[0].Next != "step2" {
		t.Fatalf("unexpected final workflow after multi-call: %#v", res)
	}
	if len(res.ToolSteps) != 3 || res.ToolSteps[0].OK || !res.ToolSteps[1].OK || !res.ToolSteps[2].OK {
		t.Fatalf("unexpected tool steps: %#v", res.ToolSteps)
	}
}

func TestAssistActionAndLiveMutations(t *testing.T) {
	// Slash prefix resolution
	act, cleaned := resolveAssistAction("", []aiAssistHistoryItem{
		{Role: "user", Content: "/explore 打开抖音找到签到入口"},
	})
	if act != "explore" || cleaned[0].Content != "打开抖音找到签到入口" {
		t.Fatalf("unexpected resolveAssistAction: act=%q content=%q", act, cleaned[0].Content)
	}

	// Live upsert_node -> OnWorkflowUpdate -> delete_node
	baseGraph := Workflow{
		Manifest: Manifest{
			ID:      "demo",
			Name:    "Demo",
			Version: "1.0.0",
			Tasks:   []Action{{ID: "main", Name: "主任务", Entry: "start"}},
		},
		Nodes: []WorkflowNode{
			{ID: "start", Label: "开始", X: 100, Y: 150, Recognition: "DirectHit", Action: "DoNothing"},
		},
	}

	round := 0
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		round++
		w.Header().Set("Content-Type", "text/event-stream")
		var payload map[string]any
		switch round {
		case 1:
			payload = map[string]any{
				"choices": []map[string]any{{"delta": map[string]any{
					"content": "先添加一个等待节点。",
					"tool_calls": []map[string]any{
						{"index": 0, "id": "call_live_1", "type": "function", "function": map[string]any{
							"name":      "upsert_node",
							"arguments": `{"afterNodeId":"start","node":{"id":"wait_1s","label":"等待1秒","recognition":"DirectHit","action":"Sleep","duration":1000}}`,
						}},
					},
				}}},
			}
		case 2:
			payload = map[string]any{
				"choices": []map[string]any{{"delta": map[string]any{
					"content": "再把临时节点删掉试试。",
					"tool_calls": []map[string]any{
						{"index": 0, "id": "call_live_2", "type": "function", "function": map[string]any{
							"name":      "delete_node",
							"arguments": `{"nodeId":"wait_1s"}`,
						}},
					},
				}}},
			}
		default:
			payload = map[string]any{
				"choices": []map[string]any{{"delta": map[string]any{"content": "演示完成。"}}},
			}
		}
		line, _ := json.Marshal(payload)
		_, _ = w.Write([]byte("data: " + string(line) + "\n\n"))
		_, _ = w.Write([]byte("data: [DONE]\n\n"))
	}))
	defer ts.Close()

	var updates []Workflow
	cfg := AIConfig{BaseURL: ts.URL + "/v1", Model: "mock-live"}
	res, err := runWorkflowAssistAgent(
		context.Background(),
		cfg,
		baseGraph,
		nil,
		nil,
		[]aiAssistHistoryItem{{Role: "user", Content: "帮我边试边建节点"}},
		"",
		nil,
		aiAssistCallbacks{
			Action: "explore",
			OnText: func(string) {},
			OnWorkflowUpdate: func(wf Workflow, summary string, valid bool, validationError string) {
				updates = append(updates, wf)
			},
		},
	)
	if err != nil {
		t.Fatalf("runWorkflowAssistAgent failed: %v", err)
	}
	if len(updates) != 2 {
		t.Fatalf("expected 2 live workflow updates, got %d", len(updates))
	}
	if len(updates[0].Nodes) != 2 || updates[0].Nodes[0].Next != "wait_1s" || updates[0].Nodes[1].X != 360 || updates[0].Nodes[1].Y != 150 {
		t.Fatalf("unexpected first live update: %#v", updates[0].Nodes)
	}
	if len(updates[1].Nodes) != 1 || updates[1].Nodes[0].Next != "" {
		t.Fatalf("expected dangling next cleaned on delete_node, got %#v", updates[1].Nodes)
	}
	if !res.Valid || res.Workflow == nil || len(res.Workflow.Nodes) != 1 {
		t.Fatalf("unexpected final result: %#v", res)
	}

	// /plan read-only mode must omit write tools from request AND block forced upsert_node
	planRound := 0
	var planToolCount int
	planServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		planRound++
		var reqBody struct {
			Tools []any `json:"tools"`
		}
		_ = json.NewDecoder(r.Body).Decode(&reqBody)
		if planRound == 1 {
			planToolCount = len(reqBody.Tools)
		}
		w.Header().Set("Content-Type", "text/event-stream")
		var payload map[string]any
		if planRound == 1 {
			payload = map[string]any{
				"choices": []map[string]any{{"delta": map[string]any{
					"tool_calls": []map[string]any{
						{"index": 0, "id": "call_plan_bad", "type": "function", "function": map[string]any{
							"name":      "upsert_node",
							"arguments": `{"node":{"id":"x","label":"X"}}`,
						}},
					},
				}}},
			}
		} else {
			payload = map[string]any{
				"choices": []map[string]any{{"delta": map[string]any{"content": "先给出文字规划。"}}},
			}
		}
		line, _ := json.Marshal(payload)
		_, _ = w.Write([]byte("data: " + string(line) + "\n\n"))
		_, _ = w.Write([]byte("data: [DONE]\n\n"))
	}))
	defer planServer.Close()

	planUpdates := 0
	planRes, err := runWorkflowAssistAgent(
		context.Background(),
		AIConfig{BaseURL: planServer.URL + "/v1", Model: "mock-plan"},
		baseGraph,
		nil,
		nil,
		[]aiAssistHistoryItem{{Role: "user", Content: "/plan 设计一个签到流程"}},
		"",
		nil,
		aiAssistCallbacks{
			OnText: func(string) {},
			OnWorkflowUpdate: func(wf Workflow, summary string, valid bool, validationError string) {
				planUpdates++
			},
		},
	)
	if err != nil {
		t.Fatalf("plan run failed: %v", err)
	}
	if planToolCount != 0 {
		t.Fatalf("expected 0 tools exposed in /plan without device, got %d", planToolCount)
	}
	if planUpdates != 0 || planRes.Workflow != nil {
		t.Fatalf("expected no workflow mutation in /plan mode, updates=%d wf=%#v", planUpdates, planRes.Workflow)
	}
}





