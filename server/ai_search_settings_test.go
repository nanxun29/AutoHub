package main

import (
	"context"
	"net/http"
	"net/http/httptest"
	"reflect"
	"testing"
)

func TestNormalizeSearchOrderList(t *testing.T) {
	got := normalizeSearchOrderList([]string{" Tavily ", "invalid", "bing", "searxng", "tavily", "native"})
	want := []string{"tavily", "bing", "searxng", "native"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
}

func TestResolveAISearchConfigEnvFallback(t *testing.T) {
	t.Setenv("AUTOHUB_SEARCH_ORDER", "bing,searxng,tavily")
	t.Setenv("TAVILY_API_KEY", "tvly-test-key")
	t.Setenv("SEARXNG_URL", "http://searxng:8080/")

	cfg := resolveAISearchConfig(context.Background(), nil)
	wantOrder := []string{"bing", "searxng", "tavily"}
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

func TestBingRSSSearchParsing(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/rss+xml; charset=utf-8")
		_, _ = w.Write([]byte(`<?xml version="1.0" encoding="utf-8"?>
<rss version="2.0"><channel>
  <item><title>Android ADB 文档</title><link>https://developer.android.com/tools/adb</link><description>Android 调试桥工具说明</description></item>
  <item><title>AutoHub</title><link>https://github.com/nanxun29/AutoHub</link><description>自动化控制台</description></item>
</channel></rss>`))
	}))
	defer srv.Close()

	hits, err := requestSearch(context.Background(), "bing", srv.URL, "", nil)
	if err != nil {
		t.Fatalf("requestSearch bing failed: %v", err)
	}
	if len(hits) != 2 || hits[0].Title != "Android ADB 文档" || hits[0].URL != "https://developer.android.com/tools/adb" {
		t.Fatalf("unexpected hits: %+v", hits)
	}
}
