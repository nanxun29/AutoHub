package main

import (
	"context"
	"reflect"
	"testing"
)

func TestNormalizeSearchOrderList(t *testing.T) {
	got := normalizeSearchOrderList([]string{" Tavily ", "invalid", "searxng", "tavily", "native"})
	want := []string{"tavily", "searxng", "native"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
}

func TestResolveAISearchConfigEnvFallback(t *testing.T) {
	t.Setenv("AUTOHUB_SEARCH_ORDER", "searxng,tavily")
	t.Setenv("TAVILY_API_KEY", "tvly-test-key")
	t.Setenv("SEARXNG_URL", "http://searxng:8080/")

	cfg := resolveAISearchConfig(context.Background(), nil)
	wantOrder := []string{"searxng", "tavily"}
	if !reflect.DeepEqual(cfg.Order, wantOrder) {
		t.Fatalf("order = %v, want %v", cfg.Order, wantOrder)
	}
	if cfg.TavilyAPIKey != "tvly-test-key" {
		t.Fatalf("tavily key = %q", cfg.TavilyAPIKey)
	}
	if cfg.SearxngURL != "http://searxng:8080" {
		t.Fatalf("searxng url = %q", cfg.SearxngURL)
	}
}
