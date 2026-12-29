package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
)

func TestAIModelsEndpointURL(t *testing.T) {
	cases := []struct {
		in   string
		want string
	}{
		{"https://api.openai.com/v1", "https://api.openai.com/v1/models"},
		{"https://api.openai.com/v1/", "https://api.openai.com/v1/models"},
		{"https://api.openai.com/v1/chat/completions", "https://api.openai.com/v1/models"},
		{"https://api.openai.com/v1/models", "https://api.openai.com/v1/models"},
	}
	for _, tc := range cases {
		if got := aiModelsEndpointURL(tc.in); got != tc.want {
			t.Fatalf("aiModelsEndpointURL(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestValidateAIModelInput(t *testing.T) {
	in := aiModelInput{Model: "  qwen-vl-max  "}
	if msg := validateAIModelInput(&in); msg != "" {
		t.Fatalf("unexpected error: %s", msg)
	}
	if in.Model != "qwen-vl-max" || in.Name != "qwen-vl-max" {
		t.Fatalf("expected name to default to model, got model=%q name=%q", in.Model, in.Name)
	}
	bad := aiModelInput{Model: ""}
	if msg := validateAIModelInput(&bad); msg == "" {
		t.Fatalf("expected error for empty model")
	}
}

func TestFetchAIProviderModels(t *testing.T) {
	gin.SetMode(gin.TestMode)
	var gotAuth string
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/models" {
			http.NotFound(w, r)
			return
		}
		gotAuth = r.Header.Get("Authorization")
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"data":[{"id":"gpt-4o"},{"id":"gpt-4o-mini"},{"id":"gpt-4o"}]}`))
	}))
	defer upstream.Close()

	s := &server{}
	r := gin.New()
	r.POST("/ai/providers/fetch-models", s.fetchAIProviderModels)

	req := httptest.NewRequest(http.MethodPost, "/ai/providers/fetch-models", strings.NewReader(`{"baseUrl":"`+upstream.URL+`/v1","apiKey":"sk-test"}`))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}
	if gotAuth != "Bearer sk-test" {
		t.Fatalf("auth = %q, want Bearer sk-test", gotAuth)
	}
	var resp struct {
		Models []string `json:"models"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if len(resp.Models) != 2 || resp.Models[0] != "gpt-4o" || resp.Models[1] != "gpt-4o-mini" {
		t.Fatalf("unexpected models: %#v", resp.Models)
	}
}
