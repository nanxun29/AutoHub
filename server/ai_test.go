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
		if len(receivedTools) != 6 {
			t.Fatalf("expected 6 tools registered, got %v", receivedTools)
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
	if planToolCount != 2 {
		t.Fatalf("expected 2 read-only/Q&A tools (ask_user, validate_workflow) exposed in /plan without device, got %d", planToolCount)
	}
	if planUpdates != 0 || planRes.Workflow != nil {
		t.Fatalf("expected no workflow mutation in /plan mode, updates=%d wf=%#v", planUpdates, planRes.Workflow)
	}
}

func TestAskUserAndReadOnlyTools(t *testing.T) {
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
		switch round {
		case 1:
			line, _ := json.Marshal(map[string]any{
				"choices": []map[string]any{{
					"delta": map[string]any{
						"tool_calls": []map[string]any{
							{
								"index": 0,
								"id":    "call_runs",
								"type":  "function",
								"function": map[string]any{
									"name":      "get_recent_runs",
									"arguments": `{"limit":2}`,
								},
							},
							{
								"index": 1,
								"id":    "call_val",
								"type":  "function",
								"function": map[string]any{
									"name":      "validate_workflow",
									"arguments": `{}`,
								},
							},
						},
					},
				}},
			})
			_, _ = w.Write([]byte("data: " + string(line) + "\n\n"))
		default:
			line, _ := json.Marshal(map[string]any{
				"choices": []map[string]any{{
					"delta": map[string]any{
						"content": "我查了最近日志，超时策略有两种处理方式，请确认：",
						"tool_calls": []map[string]any{
							{
								"index": 0,
								"id":    "call_ask",
								"type":  "function",
								"function": map[string]any{
									"name":      "ask_user",
									"arguments": `{"question":"超时后希望如何处理？","options":[{"label":"延长超时到 30 秒"},{"label":"改走异常重试分支"}],"multiSelect":false}`,
								},
							},
						},
					},
				}},
			})
			_, _ = w.Write([]byte("data: " + string(line) + "\n\n"))
		}
		_, _ = w.Write([]byte("data: [DONE]\n\n"))
	}))
	defer ts.Close()

	var asked *aiUserQuestion
	runsCalled := false
	res, err := runWorkflowAssistAgent(
		context.Background(),
		AIConfig{BaseURL: ts.URL + "/v1", Model: "mock-ask"},
		baseGraph,
		nil,
		nil,
		[]aiAssistHistoryItem{{Role: "user", Content: "/fix 帮我看看为什么老失败"}},
		"",
		nil,
		aiAssistCallbacks{
			OnText: func(string) {},
			OnAskUser: func(q aiUserQuestion) {
				asked = &q
			},
			FetchRecentRuns: func(ctx context.Context, limit int) aiToolOutput {
				runsCalled = true
				return aiToolOutput{OK: true, Summary: "读取到 1 条失败记录", TextForLLM: "Run 1: failed at node start (timeout)"}
			},
		},
	)
	if err != nil {
		t.Fatalf("runWorkflowAssistAgent failed: %v", err)
	}
	if !runsCalled {
		t.Fatal("expected get_recent_runs to be called")
	}
	if asked == nil || res.Question == nil || len(res.Question.Options) != 2 {
		t.Fatalf("expected ask_user question with 2 options, got asked=%#v res.Question=%#v", asked, res.Question)
	}
	if round != 2 {
		t.Fatalf("expected loop to stop immediately after ask_user (2 rounds), got %d", round)
	}
}

func TestContextPruningAndOverflowCompaction(t *testing.T) {
	// 1. Image pruning keeps only newest 2 tool screenshots and leaves user-uploaded image intact.
	msgs := []aiChatMessage{
		{Role: "system", Content: "sys"},
		{Role: "user", Content: []map[string]any{
			{"type": "text", "text": "用户上传的参考图"},
			{"type": "image_url", "image_url": map[string]any{"url": "data:image/jpeg;base64,userimg"}},
		}},
		{Role: "user", Content: []map[string]any{
			{"type": "text", "text": "以上工具调用返回的真机当前画面截图如下："},
			{"type": "image_url", "image_url": map[string]any{"url": "data:image/jpeg;base64,img1"}},
		}},
		{Role: "user", Content: []map[string]any{
			{"type": "text", "text": "以上工具调用返回的真机当前画面截图如下："},
			{"type": "image_url", "image_url": map[string]any{"url": "data:image/jpeg;base64,img2"}},
		}},
		{Role: "user", Content: []map[string]any{
			{"type": "text", "text": "以上工具调用返回的真机当前画面截图如下："},
			{"type": "image_url", "image_url": map[string]any{"url": "data:image/jpeg;base64,img3"}},
		}},
	}
	if pruned := pruneAssistMessagesImages(msgs, 2); pruned != 1 {
		t.Fatalf("expected 1 pruned tool screenshot, got %d", pruned)
	}
	if _, ok := msgs[1].Content.([]map[string]any); !ok {
		t.Fatal("user uploaded image should not be pruned")
	}
	if _, ok := msgs[2].Content.(string); !ok {
		t.Fatal("oldest tool screenshot should be replaced with text placeholder")
	}
	if _, ok := msgs[3].Content.([]map[string]any); !ok {
		t.Fatal("second newest tool screenshot should be kept")
	}
	if _, ok := msgs[4].Content.([]map[string]any); !ok {
		t.Fatal("newest tool screenshot should be kept")
	}

	// 2. Reactive overflow compaction retries cleanly when upstream returns context_length_exceeded.
	baseGraph := Workflow{
		Manifest: Manifest{ID: "demo", Name: "Demo", Tasks: []Action{{ID: "main", Name: "主流程", Entry: "start"}}},
		Nodes:    []WorkflowNode{{ID: "start", Label: "起点", Recognition: "DirectHit", Action: "DoNothing"}},
	}
	callCount := 0
	var stages []string
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		callCount++
		if callCount == 1 {
			w.Header().Set("Content-Type", "text/event-stream")
			line, _ := json.Marshal(map[string]any{
				"choices": []map[string]any{{
					"delta": map[string]any{
						"tool_calls": []map[string]any{{
							"index": 0, "id": "call_big", "type": "function",
							"function": map[string]any{"name": "validate_workflow", "arguments": "{}"},
						}},
					},
				}},
			})
			_, _ = w.Write([]byte("data: " + string(line) + "\n\ndata: [DONE]\n\n"))
			return
		}
		if callCount == 2 {
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(`{"error":{"message":"This model's maximum context length is 32768 tokens (context_length_exceeded)"}}`))
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = w.Write([]byte("data: {\"choices\":[{\"delta\":{\"content\":\"压缩上下文后已继续完成。\"}}]}\n\ndata: [DONE]\n\n"))
	}))
	defer ts.Close()

	res, err := runWorkflowAssistAgent(
		context.Background(),
		AIConfig{BaseURL: ts.URL + "/v1", Model: "mock-compact"},
		baseGraph,
		nil,
		nil,
		[]aiAssistHistoryItem{
			{Role: "user", Content: "第一轮问题"},
			{Role: "assistant", Content: "第一轮回复"},
			{Role: "user", Content: "第二轮问题"},
		},
		"",
		nil,
		aiAssistCallbacks{
			OnText:  func(string) {},
			OnStage: func(s string) { stages = append(stages, s) },
		},
	)
	if err != nil {
		t.Fatalf("expected auto-compaction retry to succeed, got err: %v", err)
	}
	if callCount != 3 {
		t.Fatalf("expected 3 upstream calls (1 tool + 1 overflow + 1 retry), got %d", callCount)
	}
	if !strings.Contains(res.Reply, "压缩上下文后已继续完成") {
		t.Fatalf("unexpected reply: %q", res.Reply)
	}
	if len(stages) == 0 {
		t.Fatal("expected compaction stage notification")
	}
}

func TestDraftDebugCropTemplateAndSelectedNode(t *testing.T) {
	baseGraph := Workflow{
		Manifest: Manifest{ID: "demo", Name: "Demo", Version: "1.0.0", Tasks: []Action{{ID: "main", Name: "主流程", Entry: "start"}}},
		Nodes:    []WorkflowNode{{ID: "start", Label: "打开首页", Recognition: "DirectHit", Action: "DoNothing"}},
	}

	round := 0
	var sawSelectedNodeInPrompt bool
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		round++
		var reqBody struct {
			Messages []struct {
				Role    string `json:"role"`
				Content any    `json:"content"`
			} `json:"messages"`
		}
		_ = json.NewDecoder(r.Body).Decode(&reqBody)
		if round == 1 && len(reqBody.Messages) > 0 {
			if sys, ok := reqBody.Messages[0].Content.(string); ok {
				sawSelectedNodeInPrompt = strings.Contains(sys, `id="start"`) && strings.Contains(sys, "打开首页")
			}
		}

		w.Header().Set("Content-Type", "text/event-stream")
		switch round {
		case 1:
			line, _ := json.Marshal(map[string]any{
				"choices": []map[string]any{{
					"delta": map[string]any{
						"tool_calls": []map[string]any{{
							"index": 0, "id": "call_crop", "type": "function",
							"function": map[string]any{
								"name":      "crop_template_image",
								"arguments": `{"name":"sign_icon.png","x":10,"y":20,"width":64,"height":64}`,
							},
						}},
					},
				}},
			})
			_, _ = w.Write([]byte("data: " + string(line) + "\n\n"))
		case 2:
			argsBytes, _ := json.Marshal(map[string]any{
				"afterNodeId": "start",
				"node": map[string]any{
					"id":          "click_icon",
					"label":       "点击签到图标",
					"recognition": "TemplateMatch",
					"template":    "sign_icon.png",
					"action":      "Click",
				},
			})
			line, _ := json.Marshal(map[string]any{
				"choices": []map[string]any{{
					"delta": map[string]any{
						"tool_calls": []map[string]any{{
							"index": 0, "id": "call_upsert", "type": "function",
							"function": map[string]any{"name": "upsert_node", "arguments": string(argsBytes)},
						}},
					},
				}},
			})
			_, _ = w.Write([]byte("data: " + string(line) + "\n\n"))
		case 3:
			line, _ := json.Marshal(map[string]any{
				"choices": []map[string]any{{
					"delta": map[string]any{
						"tool_calls": []map[string]any{{
							"index": 0, "id": "call_dbg", "type": "function",
							"function": map[string]any{"name": "run_draft_debug", "arguments": `{"timeoutSec":30}`},
						}},
					},
				}},
			})
			_, _ = w.Write([]byte("data: " + string(line) + "\n\n"))
		default:
			_, _ = w.Write([]byte("data: {\"choices\":[{\"delta\":{\"content\":\"已裁剪模板图、写入节点并在真机试跑通过。\"}}]}\n\n"))
		}
		_, _ = w.Write([]byte("data: [DONE]\n\n"))
	}))
	defer ts.Close()

	cropped := false
	debugRan := false
	deviceCtx := &aiAssistDeviceContext{
		DeviceID:        "dev-1",
		DeviceName:      "Pixel 8",
		AllowControl:    true,
		SupportsControl: true,
		ExecuteTool: func(ctx context.Context, call aiToolCall) aiToolOutput {
			return aiToolOutput{OK: true}
		},
	}

	res, err := runWorkflowAssistAgent(
		context.Background(),
		AIConfig{BaseURL: ts.URL + "/v1", Model: "mock-e2e", Vision: true},
		baseGraph,
		nil,
		nil,
		[]aiAssistHistoryItem{{Role: "user", Content: "帮我裁剪签到图标并试跑这个节点"}},
		"",
		deviceCtx,
		aiAssistCallbacks{
			SelectedNodeID: "start",
			OnText:         func(string) {},
			CropTemplateImage: func(ctx context.Context, name string, x, y, width, height int, overwrite bool) (WorkflowImage, aiToolOutput) {
				cropped = true
				img := WorkflowImage{PluginID: "demo", Name: name, Width: width, Height: height, Content: []byte("fake")}
				return img, aiToolOutput{OK: true, Summary: "已保存 " + name, TextForLLM: "已保存模板图 " + name}
			},
			RunDraftDebug: func(ctx context.Context, graph Workflow, images []WorkflowImage, models []WorkflowModel, entry string, debugNode string, timeoutSec int) aiToolOutput {
				debugRan = true
				if len(images) != 1 || images[0].Name != "sign_icon.png" {
					t.Errorf("expected cropped template image to be available in run_draft_debug, got %#v", images)
				}
				return aiToolOutput{OK: true, Summary: "试跑成功", TextForLLM: "最终状态：done"}
			},
		},
	)
	if err != nil {
		t.Fatalf("runWorkflowAssistAgent failed: %v", err)
	}
	if !sawSelectedNodeInPrompt {
		t.Fatal("expected selectedNodeId to be injected into system prompt")
	}
	if !cropped || !debugRan {
		t.Fatalf("expected both crop_template_image (%v) and run_draft_debug (%v) to run", cropped, debugRan)
	}
	if !res.Valid || res.Workflow == nil || len(res.Workflow.Nodes) != 2 {
		t.Fatalf("expected valid 2-node workflow, got valid=%v err=%q nodes=%d", res.Valid, res.ValidationError, len(res.Workflow.Nodes))
	}
}

func TestReadOnlyPermissionAndSessionSanitize(t *testing.T) {
	// 1. ReadOnly: true hides mutation & device-control tools and blocks any attempted write.
	baseGraph := Workflow{
		Manifest: Manifest{ID: "demo", Name: "Demo", Version: "1.0.0", Tasks: []Action{{ID: "main", Name: "主流程", Entry: "start"}}},
		Nodes:    []WorkflowNode{{ID: "start", Label: "起点", Recognition: "DirectHit", Action: "DoNothing"}},
	}
	var sentToolNames []string
	round := 0
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		round++
		var reqBody struct {
			Tools []struct {
				Function struct {
					Name string `json:"name"`
				} `json:"function"`
			} `json:"tools"`
		}
		_ = json.NewDecoder(r.Body).Decode(&reqBody)
		if round == 1 {
			for _, tool := range reqBody.Tools {
				sentToolNames = append(sentToolNames, tool.Function.Name)
			}
			w.Header().Set("Content-Type", "text/event-stream")
			// Even if the model hallucinates calling upsert_node, runtime guard must block it.
			line, _ := json.Marshal(map[string]any{
				"choices": []map[string]any{{
					"delta": map[string]any{
						"tool_calls": []map[string]any{{
							"index": 0, "id": "call_ro_1", "type": "function",
							"function": map[string]any{
								"name":      "upsert_node",
								"arguments": `{"node":{"id":"n2","label":"非法写入","recognition":"DirectHit","action":"DoNothing"}}`,
							},
						}},
					},
				}},
			})
			_, _ = w.Write([]byte("data: " + string(line) + "\n\ndata: [DONE]\n\n"))
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = w.Write([]byte("data: {\"choices\":[{\"delta\":{\"content\":\"当前为只读模式，仅给出文字建议。\"}}]}\n\ndata: [DONE]\n\n"))
	}))
	defer ts.Close()

	deviceCtx := &aiAssistDeviceContext{
		DeviceID:        "dev-1",
		DeviceName:      "Pixel 8",
		AllowControl:    true,
		SupportsControl: true,
		ExecuteTool:     func(ctx context.Context, call aiToolCall) aiToolOutput { return aiToolOutput{OK: true} },
	}
	res, err := runWorkflowAssistAgent(
		context.Background(),
		AIConfig{BaseURL: ts.URL + "/v1", Model: "mock-ro"},
		baseGraph,
		nil,
		nil,
		[]aiAssistHistoryItem{{Role: "user", Content: "帮我加一个节点"}},
		"",
		deviceCtx,
		aiAssistCallbacks{
			ReadOnly: true,
			OnText:   func(string) {},
			RunDraftDebug: func(ctx context.Context, graph Workflow, images []WorkflowImage, models []WorkflowModel, entry string, debugNode string, timeoutSec int) aiToolOutput {
				return aiToolOutput{OK: true}
			},
			CropTemplateImage: func(ctx context.Context, name string, x, y, width, height int, overwrite bool) (WorkflowImage, aiToolOutput) {
				return WorkflowImage{}, aiToolOutput{OK: true}
			},
		},
	)
	if err != nil {
		t.Fatalf("runWorkflowAssistAgent failed: %v", err)
	}
	for _, forbidden := range []string{"upsert_node", "connect_nodes", "delete_node", "replace_workflow", "device_action", "run_draft_debug", "crop_template_image"} {
		for _, got := range sentToolNames {
			if got == forbidden {
				t.Fatalf("forbidden tool %q should not be exposed in ReadOnly mode, got %v", forbidden, sentToolNames)
			}
		}
	}
	if res.Workflow != nil {
		t.Fatal("expected no workflow mutation in ReadOnly mode")
	}

	// 2. Session sanitizer strips imageBase64 and enforces maxPersistedSessionMessages.
	raw := json.RawMessage(`[
		{"id":"1","role":"user","content":"hi","imageBase64":"BIG_BASE64"},
		{"id":"2","role":"assistant","content":"ok","toolSteps":[{"id":"t1","imageBase64":"SHOT1"}],"parts":[{"type":"tool","step":{"id":"t1","imageBase64":"SHOT2"}}]},
		{"id":"3","role":"system","content":"ignored"}
	]`)
	sanitized, err := sanitizeAIChatSessionMessages(raw)
	if err != nil {
		t.Fatalf("sanitizeAIChatSessionMessages failed: %v", err)
	}
	if strings.Contains(string(sanitized), "BIG_BASE64") || strings.Contains(string(sanitized), "SHOT1") || strings.Contains(string(sanitized), "SHOT2") {
		t.Fatalf("expected all imageBase64 fields to be stripped, got %s", string(sanitized))
	}
	var parsed []map[string]any
	if err := json.Unmarshal(sanitized, &parsed); err != nil || len(parsed) != 2 {
		t.Fatalf("expected 2 sanitized messages, got %d (%v)", len(parsed), err)
	}
}

func TestEvaluateRecognitionTools(t *testing.T) {
	wData := &widgetSnapshotData{
		Width:  1080,
		Height: 2400,
		Widgets: []widgetCandidate{
			{WidgetSelector: WidgetSelector{ResourceID: "com.demo:id/btn", Text: "立即签到"}, Bounds: []int{100, 200, 300, 280}, Clickable: "true"},
			{WidgetSelector: WidgetSelector{ResourceID: "com.demo:id/btn", Text: "每日分享"}, Bounds: []int{100, 500, 300, 580}, Clickable: "true"},
		},
	}

	// 1. Multi-hit with default unique strategy -> OK=false with clear conflict warning.
	multi := evaluateWidgetRecognition(WorkflowNode{
		Recognition:        "AndroidWidget",
		RecognitionOptions: RecognitionOptions{WidgetSelector: &WidgetSelector{ResourceID: "com.demo:id/btn"}},
	}, wData)
	if multi.OK || !strings.Contains(multi.Summary, "多命中冲突") {
		t.Fatalf("expected multi-hit conflict, got OK=%v summary=%q", multi.OK, multi.Summary)
	}

	// 2. Narrowed with textMode=contains -> unique hit!
	unique := evaluateWidgetRecognition(WorkflowNode{
		Recognition:        "AndroidWidget",
		RecognitionOptions: RecognitionOptions{WidgetSelector: &WidgetSelector{ResourceID: "com.demo:id/btn", Text: "签到", TextMode: "contains"}},
	}, wData)
	if !unique.OK || !strings.Contains(unique.Summary, "(200, 240)") {
		t.Fatalf("expected unique hit at (200,240), got OK=%v summary=%q", unique.OK, unique.Summary)
	}

	// 3. OCR threshold & ROI diagnostics.
	oData := &ocrSnapshotData{
		Width:  1080,
		Height: 2400,
		Items: []ocrCandidate{
			{Text: "立即分享领积分", Score: 0.92, Bounds: []int{100, 1200, 500, 1280}},
			{Text: "去完成", Score: 0.45, Bounds: []int{700, 1200, 900, 1280}},
		},
	}
	highThresh := 0.8
	ocrLow := evaluateOCRRecognition(WorkflowNode{
		Recognition:        "OCR",
		Threshold:          &highThresh,
		RecognitionOptions: RecognitionOptions{Expected: []any{"去完成"}},
	}, oData)
	if ocrLow.OK || !strings.Contains(ocrLow.Summary, "置信度") {
		t.Fatalf("expected below-threshold diagnostic, got OK=%v summary=%q", ocrLow.OK, ocrLow.Summary)
	}

	ocrOutROI := evaluateOCRRecognition(WorkflowNode{
		Recognition:        "OCR",
		RecognitionOptions: RecognitionOptions{Expected: []any{"立即分享"}, ROI: []int{0, 0, 1080, 600}},
	}, oData)
	if ocrOutROI.OK || !strings.Contains(ocrOutROI.Summary, "ROI") {
		t.Fatalf("expected outside-ROI diagnostic, got OK=%v summary=%q", ocrOutROI.OK, ocrOutROI.Summary)
	}

	ocrHit := evaluateOCRRecognition(WorkflowNode{
		Recognition:        "OCR",
		RecognitionOptions: RecognitionOptions{Expected: []any{"分享.*积分"}, Regex: true, ROI: []int{0, 1000, 1080, 500}},
	}, oData)
	if !ocrHit.OK || !strings.Contains(ocrHit.Summary, "立即分享领积分") {
		t.Fatalf("expected regex OCR hit, got OK=%v summary=%q", ocrHit.OK, ocrHit.Summary)
	}
}

func TestMaxTokensAndLengthAutoContinue(t *testing.T) {
	if w, h := maaScaledSize(1080, 2400); w != 720 || h != 1600 {
		t.Fatalf("expected maaScaledSize(1080,2400) = 720x1600, got %dx%d", w, h)
	}

	baseGraph := Workflow{
		Manifest: Manifest{ID: "demo", Name: "Demo", Version: "1.0.0", Tasks: []Action{{ID: "main", Name: "主流程", Entry: "start"}}},
		Nodes:    []WorkflowNode{{ID: "start", Label: "起点", Recognition: "DirectHit", Action: "DoNothing"}},
	}

	var gotMaxTokens int
	round := 0
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		round++
		var reqBody struct {
			MaxTokens int `json:"max_tokens"`
		}
		_ = json.NewDecoder(r.Body).Decode(&reqBody)
		gotMaxTokens = reqBody.MaxTokens

		w.Header().Set("Content-Type", "text/event-stream")
		if round == 1 {
			// Simulate thinking model hitting max_tokens mid-thought with no content/tool_calls.
			_, _ = w.Write([]byte("data: {\"choices\":[{\"delta\":{\"reasoning_content\":\"正在纠结坐标...\"},\"finish_reason\":\"length\"}]}\n\ndata: [DONE]\n\n"))
			return
		}
		_, _ = w.Write([]byte("data: {\"choices\":[{\"delta\":{\"content\":\"已完成全部检查和修改。\"},\"finish_reason\":\"stop\"}]}\n\ndata: [DONE]\n\n"))
	}))
	defer ts.Close()

	res, err := runWorkflowAssistAgent(
		context.Background(),
		AIConfig{BaseURL: ts.URL + "/v1", Model: "mock-thinking", MaxTokens: 32768},
		baseGraph,
		nil,
		nil,
		[]aiAssistHistoryItem{{Role: "user", Content: "帮我检查流程"}},
		"",
		nil,
		aiAssistCallbacks{OnText: func(string) {}},
	)
	if err != nil {
		t.Fatalf("runWorkflowAssistAgent failed: %v", err)
	}
	if gotMaxTokens != 32768 {
		t.Fatalf("expected custom max_tokens=32768, got %d", gotMaxTokens)
	}
	if round != 2 {
		t.Fatalf("expected auto-continue after finish_reason=length (2 rounds), got %d", round)
	}
	if !strings.Contains(res.Reply, "已完成全部检查和修改") {
		t.Fatalf("unexpected reply: %q", res.Reply)
	}
}










