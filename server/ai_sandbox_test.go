package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestResolveAISandboxConfigEnvFallback(t *testing.T) {
	t.Setenv("AUTOHUB_SANDBOX_URL", "http://127.0.0.1:18080/")
	t.Setenv("AUTOHUB_SANDBOX_API_KEY", "aio-secret-1234")

	cfg := resolveAISandboxConfig(context.Background(), nil)
	if !cfg.Enabled || cfg.BaseURL != "http://127.0.0.1:18080" || cfg.APIKey != "aio-secret-1234" {
		t.Fatalf("unexpected sandbox config: %+v", cfg)
	}
}

func TestSandboxHTTPClient(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-AIO-API-Key") != "test-key" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		switch r.URL.Path {
		case "/v1/sandbox":
			_, _ = w.Write([]byte(`{"success":true,"data":{"home_dir":"/home/gem"}}`))
		case "/v1/shell/exec":
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			_, _ = w.Write([]byte(`{"success":true,"data":{"output":"hello from sandbox","exit_code":0}}`))
		case "/v1/file/write":
			_, _ = w.Write([]byte(`{"success":true}`))
		case "/v1/file/read":
			_, _ = w.Write([]byte(`{"success":true,"data":{"content":"print(42)"}}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	cfg := effectiveSandboxConfig{Enabled: true, BaseURL: srv.URL, APIKey: "test-key"}
	ctx := context.Background()

	info, err := sandboxGetInfo(ctx, cfg)
	if err != nil || info.HomeDir != "/home/gem" {
		t.Fatalf("sandboxGetInfo failed: %+v, err=%v", info, err)
	}
	out, err := sandboxExecShell(ctx, cfg, "echo hi", "/home/gem", 10)
	if err != nil || out != "hello from sandbox" {
		t.Fatalf("sandboxExecShell failed: %q, err=%v", out, err)
	}
	wMsg, err := sandboxWriteFile(ctx, cfg, "/home/gem/a.py", "print(42)")
	if err != nil || !strings.Contains(wMsg, "a.py") {
		t.Fatalf("sandboxWriteFile failed: %q, err=%v", wMsg, err)
	}
	content, err := sandboxReadFile(ctx, cfg, "/home/gem/a.py")
	if err != nil || content != "print(42)" {
		t.Fatalf("sandboxReadFile failed: %q, err=%v", content, err)
	}
}

func TestTruncateSandboxOutput(t *testing.T) {
	big := strings.Repeat("a", maxSandboxOutputBytes+100)
	got := truncateSandboxOutput(big)
	if !strings.Contains(got, "输出已截断") {
		t.Fatalf("expected truncation notice")
	}
}

func TestResolveAISandboxConfigAutoDiscovery(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v1/sandbox" {
			_, _ = w.Write([]byte(`{"success":true,"data":{"home_dir":"/home/gem"}}`))
			return
		}
		w.WriteHeader(http.StatusNotFound)
	}))
	defer srv.Close()

	prevCandidates := sandboxCandidateURLs
	sandboxCandidateURLs = []string{srv.URL}
	sandboxProbeMu.Lock()
	sandboxProbeCached = ""
	sandboxProbeChecked = time.Time{}
	sandboxProbeMu.Unlock()
	defer func() {
		sandboxCandidateURLs = prevCandidates
		sandboxProbeMu.Lock()
		sandboxProbeCached = ""
		sandboxProbeChecked = time.Time{}
		sandboxProbeMu.Unlock()
	}()

	t.Setenv("AUTOHUB_SANDBOX_URL", "")
	cfg := resolveAISandboxConfig(context.Background(), nil)
	if !cfg.AutoDetected || !cfg.Enabled || cfg.BaseURL != srv.URL {
		t.Fatalf("expected auto-discovered sandbox %s, got %+v", srv.URL, cfg)
	}
}

func TestSandboxGetInfoStringData(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"success":true,"message":"ok","data":"running","home_dir":"/home/gem"}`))
	}))
	defer srv.Close()

	info, err := sandboxGetInfo(context.Background(), effectiveSandboxConfig{BaseURL: srv.URL})
	if err != nil || info.HomeDir != "/home/gem" {
		t.Fatalf("unexpected info: %+v, err=%v", info, err)
	}
}
