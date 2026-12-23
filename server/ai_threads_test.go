package main

import (
	"encoding/json"
	"testing"
)

func TestDeriveAIThreadTitle(t *testing.T) {
	t.Run("extracts first user message and strips node refs", func(t *testing.T) {
		raw := json.RawMessage(`[
			{"role":"assistant","content":"hi"},
			{"role":"user","content":"帮我修复签到按钮点击失败的问题\n\n引用节点（流程、编号、名称）：[{\"id\":\"n1\"}]"}
		]`)
		got := deriveAIThreadTitle(raw)
		if got != "帮我修复签到按钮点击失败的问题" {
			t.Fatalf("unexpected title: %q", got)
		}
	})

	t.Run("truncates long title to 24 runes", func(t *testing.T) {
		raw := json.RawMessage(`[{"role":"user","content":"这是一段非常长非常长的用户提问内容用来测试标题自动截断逻辑是否正常"}]`)
		got := deriveAIThreadTitle(raw)
		if len([]rune(got)) != 24 {
			t.Fatalf("expected 24 runes, got %d (%q)", len([]rune(got)), got)
		}
	})

	t.Run("falls back to default title when empty", func(t *testing.T) {
		if got := deriveAIThreadTitle(json.RawMessage(`[]`)); got != defaultAIThreadTitle {
			t.Fatalf("expected %q, got %q", defaultAIThreadTitle, got)
		}
	})
}

func TestCountJSONArrayItems(t *testing.T) {
	if got := countJSONArrayItems(json.RawMessage(`[{"a":1},{"a":2}]`)); got != 2 {
		t.Fatalf("expected 2, got %d", got)
	}
	if got := countJSONArrayItems(json.RawMessage(`[]`)); got != 0 {
		t.Fatalf("expected 0, got %d", got)
	}
}
