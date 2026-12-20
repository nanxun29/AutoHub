package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
)

func TestMemoryReferencesFollowContextBudget(t *testing.T) {
	notes := []projectMemory{
		{ID: "too-long", Revision: 1, Content: "this exceeds the budget"},
		{ID: "included", Revision: 2, Content: "OCR", Source: "user"},
		{ID: "excluded", Revision: 3, Content: "tap"},
	}
	text, refs := prepareProjectMemory(notes, 6)
	if text != "\n- OCR" || len(refs) != 1 || refs[0].ID != "included" || refs[0].Revision != 2 {
		t.Fatalf("unexpected sourced memory: %q %+v", text, refs)
	}
	snapshot := assistSnapshot{}
	snapshot.update("context", contextUsage{MemoryReferences: refs}, 4)
	if len(snapshot.MemoryReferences) != 1 || snapshot.MemoryReferences[0] != refs[0] {
		t.Fatal("snapshot lost provenance")
	}
}

func TestModelRetryAgainstProvider(t *testing.T) {
	for _, tc := range []struct {
		name, body string
		retried    bool
	}{
		{"rate-limited", "rate_limit_exceeded", true},
		{"quota-exhausted", "insufficient_quota", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var requests atomic.Int32
			provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if requests.Add(1) == 1 {
					w.Header().Set("Retry-After", "0")
					w.WriteHeader(http.StatusTooManyRequests)
					fmt.Fprintf(w, `{"error":{"code":"%s","message":"private-data"}}`, tc.body)
					return
				}
				w.Header().Set("Content-Type", "application/json")
				io.WriteString(w, `{"choices":[{"message":{"content":"done"}}]}`)
			}))
			defer provider.Close()
			turn, err := (aiAssistCallbacks{}).request(t.Context(), AIConfig{Model: "stub", BaseURL: provider.URL}, nil, nil, 100, false, func(string) {}, func(string) {})
			if tc.retried {
				if err != nil || turn.Content != "done" || requests.Load() != 2 {
					t.Fatalf("result %v, %v requests %d", turn, err, requests.Load())
				}
			} else if err == nil || modelFailureFor(err).Kind != "quota" || strings.Contains(err.Error(), "private-data") || requests.Load() != 1 {
				t.Fatalf("quota response: %v, requests %d", err, requests.Load())
			}
		})
	}
}

func TestModelFailureDecisions(t *testing.T) {
	for _, tc := range []struct {
		status     int
		body, kind string
		retry      bool
	}{
		{401, "", "authentication", false}, {403, "", "permission", false}, {404, "", "model", false},
		{429, "insufficient_quota", "quota", false}, {429, "token limit", "rate_limit", true},
		{400, "context_length_exceeded", "context", false}, {413, "", "size", false},
		{400, "unsupported tools", "tools", false}, {503, "", "provider", true}, {501, "", "provider", false},
		{200, "content_filter", "filtered", false}, {504, "", "timeout", true},
	} {
		err := fmt.Errorf("wrapped: %w", &modelHTTPError{status: tc.status, body: tc.body + " private-data"})
		if f := modelFailureFor(err); f.Kind != tc.kind || strings.Contains(err.Error(), "private-data") {
			t.Errorf("%d: %v", tc.status, f)
		}
		if _, ok := modelDelay(err, 0); ok != tc.retry {
			t.Errorf("retry %s", tc.kind)
		}
		if isContextOverflowError(err) != (tc.kind == "context") {
			t.Errorf("overflow %s", tc.kind)
		}
	}
	if _, ok := modelDelay(&modelHTTPError{status: 429, retryAfter: "86400"}, 0); ok {
		t.Fatal("must not retry before requested time")
	}
	for _, err := range []error{context.Canceled, io.ErrUnexpectedEOF, &net.DNSError{IsNotFound: true, Name: "private-data"}, errors.New("private-data")} {
		wrapped := &modelTransportError{err}
		if !errors.Is(wrapped, err) || strings.Contains(wrapped.Error(), "private-data") {
			t.Error(wrapped)
		}
	}
}
