package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestContextBreakdown(t *testing.T) {
	messages := []aiChatMessage{{Role: "system", Content: "rules\n- 当前工作流 JSON：\n{}"}, {Role: "user", Content: "项目记忆（已确认）示例"}, {Role: "tool", Content: "ok"}}
	usage := describeContext(messages, 20, 4096, 100)
	if usage.Tokens != 100 || usage.Estimated || usage.Breakdown["当前流程"] != 1 || usage.Breakdown["项目记忆"] == 0 || usage.Breakdown["工具定义"] != 10 {
		t.Fatal(usage)
	}
	if strings.Contains(cleanNote("key: sk-abcdef12345678\n密码：123456"), "123456") {
		t.Fatal("credential retained")
	}
}

func TestReviewChildrenReadOnly(t *testing.T) {
	var active, peak atomic.Int32
	host := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var payload map[string]any
		if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
			t.Error(err)
		}
		if payload["tools"] != nil || payload["tool_choice"] != nil {
			t.Error("child received executable tools")
		}
		n := active.Add(1)
		defer active.Add(-1)
		for p := peak.Load(); p < n && !peak.CompareAndSwap(p, n); p = peak.Load() {
		}
		time.Sleep(40 * time.Millisecond)
		fmt.Fprint(w, `{"choices":[{"message":{"content":"已分析"}}],"usage":{"prompt_tokens":37}}`)
	}))
	defer host.Close()
	completed := 0
	w := assistWorkspace{cfg: AIConfig{BaseURL: host.URL, Model: "test"}, emit: func(_ string, v any) {
		if p := v.(reviewProgress); p.Status == "完成" && p.Tokens == 37 {
			completed++
		}
	}}
	result := w.review(context.Background(), aiToolCall{Source: "graph", Tasks: []string{"one", "two", "three", "four"}}, Workflow{})
	if !result.OK || completed != 4 || peak.Load() > 2 {
		t.Fatalf("peak %d completed %d: %+v", peak.Load(), completed, result)
	}
	if w.review(context.Background(), aiToolCall{Source: "device", Tasks: []string{"test"}}, Workflow{}).OK {
		t.Fatal("unexpected device scope")
	}
}
