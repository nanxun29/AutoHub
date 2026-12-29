package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
)

func TestAPIKeyTokenAndScopes(t *testing.T) {
	token, hash, hint := generateAPIKeyToken()
	if !strings.HasPrefix(token, "ah_live_") || len(token) < 40 {
		t.Fatalf("unexpected token format: %q", token)
	}
	if hash != digest(token) {
		t.Fatalf("hash mismatch")
	}
	if !strings.HasPrefix(hint, "ah_live_") || !strings.Contains(hint, "...") {
		t.Fatalf("unexpected hint: %q", hint)
	}

	readOnly := map[string]bool{scopeRead: true}
	if !hasScope(readOnly, scopeRead) || hasScope(readOnly, scopeRun) || hasScope(readOnly, scopeDeviceShell) {
		t.Fatalf("readOnly scope check failed")
	}
	control := map[string]bool{scopeDeviceControl: true}
	if !hasScope(control, scopeRead) || !hasScope(control, scopeDeviceControl) || hasScope(control, scopeDeviceShell) {
		t.Fatalf("control scope check failed")
	}
	admin := map[string]bool{scopeAdmin: true}
	if !hasScope(admin, scopeDeviceShell) || !hasScope(admin, scopeAdmin) {
		t.Fatalf("admin scope check failed")
	}
}

func TestRequiredScopeForRequest(t *testing.T) {
	cases := []struct {
		method, path, want string
	}{
		{http.MethodGet, "/api/v1/workspace", scopeRead},
		{http.MethodPost, "/api/v1/runs", scopeRun},
		{http.MethodPost, "/api/v1/devices/:device/actions", scopeDeviceControl},
		{http.MethodPost, "/api/v1/devices/:device/shell", scopeDeviceShell},
		{http.MethodPut, "/api/v1/plugins/:id/workflow", scopeWorkflow},
		{http.MethodPost, "/api/v1/api-keys", scopeAdmin},
		{http.MethodGet, "/api/v1/api-keys", scopeAdmin},
		{http.MethodPost, "/api/v1/mcp", ""},
		{http.MethodGet, "/api/v1/openapi.json", ""},
	}
	for _, tc := range cases {
		if got := requiredScopeForRequest(tc.method, tc.path); got != tc.want {
			t.Fatalf("requiredScopeForRequest(%s, %s) = %q, want %q", tc.method, tc.path, got, tc.want)
		}
	}
}

func TestSameOriginAllowsAPIKeyHeader(t *testing.T) {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.Use(sameOrigin)
	r.GET("/ping", func(c *gin.Context) { c.Status(200) })

	// Cross-origin without API key -> blocked 403
	req1 := httptest.NewRequest(http.MethodGet, "http://autohub.local/ping", nil)
	req1.Header.Set("Origin", "https://external-ai.example")
	rec1 := httptest.NewRecorder()
	r.ServeHTTP(rec1, req1)
	if rec1.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for cross-origin cookie request, got %d", rec1.Code)
	}

	// Cross-origin with Bearer API key -> allowed 200
	req2 := httptest.NewRequest(http.MethodGet, "http://autohub.local/ping", nil)
	req2.Header.Set("Origin", "https://external-ai.example")
	req2.Header.Set("Authorization", "Bearer ah_live_testtoken")
	rec2 := httptest.NewRecorder()
	r.ServeHTTP(rec2, req2)
	if rec2.Code != http.StatusOK {
		t.Fatalf("expected 200 for Bearer API key request, got %d", rec2.Code)
	}
}

func TestMCPEndpointInitializeAndScopeFilteredTools(t *testing.T) {
	gin.SetMode(gin.TestMode)
	s := &server{}
	r := gin.New()
	r.POST("/api/v1/mcp", func(c *gin.Context) {
		c.Set("apiKeyScopes", map[string]bool{scopeRead: true})
		s.handleMCP(c)
	})
	r.GET("/api/v1/openapi.json", s.openAPISpec)

	// 1. initialize
	req := httptest.NewRequest(http.MethodPost, "/api/v1/mcp", strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"initialize"}`))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)
	if rec.Code != 200 {
		t.Fatalf("initialize status = %d", rec.Code)
	}
	var initResp mcpResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &initResp); err != nil || initResp.Error != nil {
		t.Fatalf("initialize failed: %s", rec.Body.String())
	}

	// 2. tools/list with read-only scope must exclude device_shell and device_action
	req2 := httptest.NewRequest(http.MethodPost, "/api/v1/mcp", strings.NewReader(`{"jsonrpc":"2.0","id":2,"method":"tools/list"}`))
	req2.Header.Set("Content-Type", "application/json")
	rec2 := httptest.NewRecorder()
	r.ServeHTTP(rec2, req2)
	body2 := rec2.Body.String()
	if !strings.Contains(body2, `"list_devices"`) {
		t.Fatalf("expected list_devices in read-only tools/list: %s", body2)
	}
	if strings.Contains(body2, `"device_shell"`) || strings.Contains(body2, `"device_action"`) {
		t.Fatalf("did not expect privileged tools in read-only tools/list: %s", body2)
	}

	// 3. tools/call on device_shell with read-only scope must return isError=true
	req3 := httptest.NewRequest(http.MethodPost, "/api/v1/mcp", strings.NewReader(`{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"device_shell","arguments":{"deviceId":"d1","command":"echo hi"}}}`))
	req3.Header.Set("Content-Type", "application/json")
	rec3 := httptest.NewRecorder()
	r.ServeHTTP(rec3, req3)
	if !strings.Contains(rec3.Body.String(), `"isError":true`) {
		t.Fatalf("expected isError=true for unauthorized tool call: %s", rec3.Body.String())
	}

	// 4. openapi.json returns valid OpenAPI 3.0 spec
	req4 := httptest.NewRequest(http.MethodGet, "/api/v1/openapi.json", nil)
	rec4 := httptest.NewRecorder()
	r.ServeHTTP(rec4, req4)
	if rec4.Code != 200 || !strings.Contains(rec4.Body.String(), `"openapi":"3.0.3"`) {
		t.Fatalf("unexpected openapi.json response: %d %s", rec4.Code, rec4.Body.String())
	}
}
