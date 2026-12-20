package main

import (
	"strings"
	"testing"
	"time"
)

func TestSanitizeDiagnosticText(t *testing.T) {
	raw := "Authorization: Bearer eyJhbGciOi.secret123 sk-abc1234567890 apiKey=topsecret 验证码=849201"
	got := sanitizeDiagnosticText(raw)
	for _, secret := range []string{"eyJhbGciOi", "sk-abc1234567890", "topsecret", "849201"} {
		if strings.Contains(got, secret) {
			t.Fatalf("expected %q to be redacted from %q", secret, got)
		}
	}
}

func TestEvaluateDeviceDiagnostic(t *testing.T) {
	now := time.Date(2026, 12, 20, 10, 0, 0, 0, time.UTC)
	healthJSON := encoded(deviceHealth{
		Battery:       15,
		Charging:      false,
		FreeBytes:     200 * 1024 * 1024,
		Controller:    "Shizuku",
		Authorization: "DENIED",
		ReportedAt:    now.Add(-10 * time.Second),
	})
	d := Device{
		ID:       "dev-1",
		Name:     "测试机",
		LastSeen: now.Add(-5 * time.Second),
		Health:   &healthJSON,
	}

	diag := evaluateDeviceDiagnostic(d, nil, 2, "run-99", now)
	if diag.State != "permission_issue" {
		t.Fatalf("expected permission_issue, got %s", diag.State)
	}
	if len(diag.Issues) < 3 {
		t.Fatalf("expected permission, battery, and storage issues, got %v", diag.Issues)
	}

	// Unconfirmed run overrides state.
	unconfirmed := evaluateDeviceDiagnostic(d, &Run{ID: "run-1", Status: "unconfirmed"}, 0, "", now)
	if unconfirmed.State != "unconfirmed" {
		t.Fatalf("expected unconfirmed state, got %s", unconfirmed.State)
	}

	// Offline device.
	offlineDev := Device{ID: "dev-2", Name: "离线机", LastSeen: now.Add(-60 * time.Second)}
	offline := evaluateDeviceDiagnostic(offlineDev, nil, 0, "", now)
	if offline.State != "offline" || offline.Online {
		t.Fatalf("expected offline diagnostic, got %+v", offline)
	}
}

func TestSummarizeDurations(t *testing.T) {
	empty := summarizeDurations(nil, "no samples")
	if empty.Available || empty.Reason != "no samples" {
		t.Fatalf("expected unavailable metric, got %+v", empty)
	}
	m := summarizeDurations([]float64{100, 200, 300, 400, 1000}, "none")
	if !m.Available || m.SampleCount != 5 || *m.AvgMs != 400 || *m.P50Ms != 300 || *m.MaxMs != 1000 {
		t.Fatalf("unexpected metric summary: %+v", m)
	}
}
