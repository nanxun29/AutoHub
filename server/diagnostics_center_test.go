package main

import (
	"encoding/json"
	"net/http"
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

func TestDiagnosticsAndPerformanceDatabaseIntegration(t *testing.T) {
	db, host, client := openTestAnalyticsServer(t)

	// Verify unauthenticated requests are blocked on both diagnostics endpoints.
	for _, path := range []string{"/api/v1/diagnostics/overview", "/api/v1/diagnostics/performance"} {
		resp, err := http.Get(host.URL + path)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode != 401 {
			t.Fatalf("expected 401 on %s, got %d", path, resp.StatusCode)
		}
	}

	now := time.Now().UTC()
	tag := randomID()[:8]
	devID := "diag-dev-" + tag
	runID := "diag-run-" + tag
	doneRunID := "diag-done-" + tag

	t.Cleanup(func() {
		db.Where("run_id IN ?", []string{runID, doneRunID}).Delete(&RunEvent{})
		db.Where("id IN ?", []string{runID, doneRunID}).Delete(&Run{})
		db.Where("id = ?", devID).Delete(&Device{})
		perfCacheMu.Lock()
		delete(perfCache, "24h|"+devID)
		perfCacheMu.Unlock()
	})

	health := encoded(deviceHealth{
		Battery:       18,
		Charging:      false,
		FreeBytes:     1024 * 1024 * 1024,
		Controller:    "Shizuku",
		Authorization: "DENIED",
		ReportedAt:    now.Add(-5 * time.Second),
	})
	if err := db.Create(&Device{
		ID: devID, Name: "诊断测试机", TokenHash: randomID(), LastSeen: now,
		ClientVersion: "0.3.0", Health: &health, Installed: encoded(map[string]string{}),
	}).Error; err != nil {
		t.Fatal(err)
	}

	if err := db.Create(&[]Run{
		{
			ID: runID, DeviceID: devID, Source: "web", Status: "failed", Progress: 50,
			Items: encoded([]map[string]string{{"name": "登录检查", "pluginId": "p1", "version": "1.0.0"}}),
			CreatedAt: now.Add(-10 * time.Minute), UpdatedAt: now.Add(-9 * time.Minute),
		},
		{
			ID: doneRunID, DeviceID: devID, Source: "web", Status: "done", Progress: 100,
			Items: encoded([]map[string]string{{"name": "签到", "pluginId": "p1", "version": "1.0.0"}}),
			CreatedAt: now.Add(-20 * time.Minute), UpdatedAt: now.Add(-20*time.Minute + 4*time.Second),
		},
	}).Error; err != nil {
		t.Fatal(err)
	}

	if err := db.Create(&[]RunEvent{
		{
			RunID: runID, DeviceID: devID, Sequence: 1, Status: "failed", Progress: 50, CurrentItem: 1,
			Message: "请求失败 Authorization: Bearer secret-jwt-token 验证码=998877",
			CreatedAt: now.Add(-10*time.Minute + 800*time.Millisecond),
		},
		{
			RunID: doneRunID, DeviceID: devID, Sequence: 1, Status: "done", Progress: 100, CurrentItem: 1,
			Message: "任务完成",
			CreatedAt: now.Add(-20*time.Minute + 500*time.Millisecond),
		},
	}).Error; err != nil {
		t.Fatal(err)
	}

	// 1. Diagnostics overview filtered by device.
	ovResp, err := client.Get(host.URL + "/api/v1/diagnostics/overview?device=" + devID)
	if err != nil {
		t.Fatal(err)
	}
	defer ovResp.Body.Close()
	if ovResp.StatusCode != 200 {
		t.Fatalf("expected 200 for overview, got %d", ovResp.StatusCode)
	}
	var ov diagnosticsOverviewResponse
	if err := json.NewDecoder(ovResp.Body).Decode(&ov); err != nil {
		t.Fatal(err)
	}
	if ov.DeviceCount != 1 || ov.IssueCount != 1 || len(ov.Devices) != 1 || ov.Devices[0].State != "permission_issue" {
		t.Fatalf("unexpected diagnostics overview: %+v", ov)
	}
	if len(ov.RecentFailures) != 1 {
		t.Fatalf("expected 1 recent failure, got %d", len(ov.RecentFailures))
	}
	if strings.Contains(ov.RecentFailures[0].LastMessage, "secret-jwt-token") || strings.Contains(ov.RecentFailures[0].LastMessage, "998877") {
		t.Fatalf("sensitive info leaked in diagnostics failure message: %q", ov.RecentFailures[0].LastMessage)
	}

	// 2. Performance endpoint: first call computes live metrics; immediate second call hits throttle cache.
	perfResp1, err := client.Get(host.URL + "/api/v1/diagnostics/performance?period=24h&device=" + devID)
	if err != nil {
		t.Fatal(err)
	}
	defer perfResp1.Body.Close()
	var p1 performanceResponse
	if err := json.NewDecoder(perfResp1.Body).Decode(&p1); err != nil {
		t.Fatal(err)
	}
	if p1.Cached {
		t.Fatalf("expected first performance call to be live (not cached)")
	}
	if !p1.RunDuration.Available || p1.RunDuration.SampleCount != 2 {
		t.Fatalf("expected 2 run duration samples, got %+v", p1.RunDuration)
	}
	if !p1.FirstEventLatency.Available || p1.FirstEventLatency.SampleCount != 2 {
		t.Fatalf("expected 2 first-event latency samples, got %+v", p1.FirstEventLatency)
	}
	if p1.DeviceCPU.Available || p1.DeviceMemory.Available {
		t.Fatalf("expected missing CPU/Memory metrics to be marked unavailable")
	}

	perfResp2, err := client.Get(host.URL + "/api/v1/diagnostics/performance?period=24h&device=" + devID)
	if err != nil {
		t.Fatal(err)
	}
	defer perfResp2.Body.Close()
	var p2 performanceResponse
	if err := json.NewDecoder(perfResp2.Body).Decode(&p2); err != nil {
		t.Fatal(err)
	}
	if !p2.Cached {
		t.Fatalf("expected immediate second performance call to be served from throttle cache")
	}
}
