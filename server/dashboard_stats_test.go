package main

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
	"math"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"os"
	"testing"
	"time"

	"gorm.io/driver/postgres"
	"gorm.io/gorm"
)

func TestComputeSuccessRate(t *testing.T) {
	now := time.Date(2026, 12, 20, 10, 0, 0, 0, time.UTC)
	rows := []runStatRow{
		{ID: "r1", DeviceID: "d1", Status: "done", Items: encoded([]map[string]string{{"pluginId": "p1"}})},
		{ID: "r2", DeviceID: "d1", Status: "done", Items: encoded([]map[string]string{{"pluginId": "p1"}})},
		{ID: "r3", DeviceID: "d1", Status: "failed", Items: encoded([]map[string]string{{"pluginId": "p1"}})},
		{ID: "r4", DeviceID: "d1", Status: "stopped", Items: encoded([]map[string]string{{"pluginId": "p1"}})},
		{ID: "r5", DeviceID: "d2", Status: "running", Items: encoded([]map[string]string{{"pluginId": "p2"}})},
		{ID: "r6", DeviceID: "d2", Status: "unconfirmed", Items: encoded([]map[string]string{{"pluginId": "p2"}})},
		{ID: "r7", DeviceID: "d2", Status: "weird_status", Items: encoded([]map[string]string{{"pluginId": "p2"}})},
	}

	res := computeSuccessRate(
		rows,
		map[string]string{"d1": "Pixel 8", "d2": "Xiaomi 14"},
		map[string]string{"p1": "每日签到", "p2": "巡检"},
		"",
		"7d",
		nil,
		now,
	)

	if res.Summary.Total != 7 {
		t.Fatalf("expected total 7, got %d", res.Summary.Total)
	}
	if res.Summary.Denominator != 3 {
		t.Fatalf("expected denominator 3 (done+failed), got %d", res.Summary.Denominator)
	}
	if res.Summary.Stopped != 1 || res.Summary.Active != 1 || res.Summary.Unconfirmed != 1 || res.Summary.Unknown != 1 {
		t.Fatalf("unexpected excluded counts: %+v", res.Summary)
	}
	if res.Summary.SuccessRate == nil || math.Abs(*res.Summary.SuccessRate-(2.0/3.0)) > 1e-6 {
		t.Fatalf("unexpected summary successRate: %v", res.Summary.SuccessRate)
	}

	// Filter by plugin p2 -> zero denominator -> SuccessRate must be nil (not 0).
	filtered := computeSuccessRate(rows, map[string]string{"d2": "Xiaomi 14"}, map[string]string{"p2": "巡检"}, "p2", "7d", nil, now)
	if filtered.Summary.Denominator != 0 || filtered.Summary.SuccessRate != nil {
		t.Fatalf("expected nil successRate for zero denominator, got %+v", filtered.Summary)
	}
}

func openTestAnalyticsServer(t *testing.T) (*gorm.DB, *httptest.Server, *http.Client) {
	t.Helper()
	dsn := os.Getenv("AUTOHUB_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("set AUTOHUB_TEST_DATABASE_URL to a disposable PostgreSQL database")
	}
	db, err := gorm.Open(postgres.Open(dsn), &gorm.Config{TranslateError: true})
	if err != nil {
		t.Fatal(err)
	}
	if err := migrate(db); err != nil {
		t.Fatal(err)
	}
	_, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	adminToken := randomID()
	app := &server{db: db, key: key, admin: adminToken}
	host := httptest.NewServer(app.routes(""))
	t.Cleanup(host.Close)

	jar, err := cookiejar.New(nil)
	if err != nil {
		t.Fatal(err)
	}
	client := &http.Client{Jar: jar, Timeout: 10 * time.Second}

	// Verify unauthenticated request is rejected (preserves admin auth).
	unauthResp, err := http.Get(host.URL + "/api/v1/dashboard/success-rate")
	if err != nil {
		t.Fatal(err)
	}
	unauthResp.Body.Close()
	if unauthResp.StatusCode != 401 {
		t.Fatalf("expected 401 for unauthenticated dashboard stats, got %d", unauthResp.StatusCode)
	}

	loginReq, err := http.NewRequest("POST", host.URL+"/api/v1/session", bytes.NewReader(encoded(map[string]string{"token": adminToken})))
	if err != nil {
		t.Fatal(err)
	}
	loginReq.Header.Set("Content-Type", "application/json")
	loginResp, err := client.Do(loginReq)
	if err != nil {
		t.Fatal(err)
	}
	loginResp.Body.Close()
	if loginResp.StatusCode != 204 && loginResp.StatusCode != 200 {
		t.Fatalf("login failed with status %d", loginResp.StatusCode)
	}
	return db, host, client
}

func TestDashboardSuccessRateDatabaseIntegration(t *testing.T) {
	db, host, client := openTestAnalyticsServer(t)
	now := time.Now().UTC()
	tag := randomID()[:8]
	devA := "stat-dev-a-" + tag
	devB := "stat-dev-b-" + tag
	plugA := "stat-plug-a-" + tag
	plugB := "stat-plug-b-" + tag

	t.Cleanup(func() {
		db.Where("device_id IN ?", []string{devA, devB}).Delete(&RunEvent{})
		db.Where("device_id IN ?", []string{devA, devB}).Delete(&Run{})
		db.Where("id IN ?", []string{devA, devB}).Delete(&Device{})
		db.Where("id IN ?", []string{plugA, plugB}).Delete(&Plugin{})
	})

	if err := db.Create(&[]Device{
		{ID: devA, Name: "统计机 A", TokenHash: randomID(), LastSeen: now, Installed: encoded(map[string]string{})},
		{ID: devB, Name: "统计机 B", TokenHash: randomID(), LastSeen: now, Installed: encoded(map[string]string{})},
	}).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Create(&[]Plugin{
		{ID: plugA, Draft: encoded(map[string]string{"id": plugA, "name": "签到插件"}), UpdatedAt: now},
		{ID: plugB, Draft: encoded(map[string]string{"id": plugB, "name": "巡检插件"}), UpdatedAt: now},
	}).Error; err != nil {
		t.Fatal(err)
	}

	// Create 30 recent runs (> single page size 25) + 1 old run outside 24h window.
	runs := make([]Run, 0, 31)
	for i := 0; i < 20; i++ {
		runs = append(runs, Run{
			ID: randomID(), DeviceID: devA, Source: "web", Status: "done", Progress: 100,
			Items: encoded([]map[string]string{{"name": "签到", "pluginId": plugA, "version": "1.0.0"}}),
			CreatedAt: now.Add(-2 * time.Hour), UpdatedAt: now.Add(-2*time.Hour + 5*time.Second),
		})
	}
	for i := 0; i < 5; i++ {
		runs = append(runs, Run{
			ID: randomID(), DeviceID: devA, Source: "web", Status: "failed", Progress: 40,
			Items: encoded([]map[string]string{{"name": "签到", "pluginId": plugA, "version": "1.0.0"}}),
			CreatedAt: now.Add(-1 * time.Hour), UpdatedAt: now.Add(-1*time.Hour + 3*time.Second),
		})
	}
	for i := 0; i < 3; i++ {
		runs = append(runs, Run{
			ID: randomID(), DeviceID: devA, Source: "web", Status: "stopped", Progress: 50,
			Items: encoded([]map[string]string{{"name": "签到", "pluginId": plugA, "version": "1.0.0"}}),
			CreatedAt: now.Add(-30 * time.Minute), UpdatedAt: now.Add(-29 * time.Minute),
		})
	}
	runs = append(runs,
		Run{
			ID: randomID(), DeviceID: devB, Source: "web", Status: "running", Progress: 20,
			Items: encoded([]map[string]string{{"name": "巡检", "pluginId": plugB, "version": "1.0.0"}}),
			CreatedAt: now.Add(-10 * time.Minute), UpdatedAt: now.Add(-9 * time.Minute),
		},
		Run{
			ID: randomID(), DeviceID: devB, Source: "web", Status: "unconfirmed", Progress: 10,
			Items: encoded([]map[string]string{{"name": "巡检", "pluginId": plugB, "version": "1.0.0"}}),
			CreatedAt: now.Add(-5 * time.Minute), UpdatedAt: now.Add(-4 * time.Minute),
		},
		Run{
			ID: randomID(), DeviceID: devA, Source: "web", Status: "failed", Progress: 0,
			Items: encoded([]map[string]string{{"name": "旧失败", "pluginId": plugA, "version": "1.0.0"}}),
			CreatedAt: now.Add(-72 * time.Hour), UpdatedAt: now.Add(-72*time.Hour + 2*time.Second),
		},
	)
	if err := db.Create(&runs).Error; err != nil {
		t.Fatal(err)
	}

	// Query 24h filtered by devA -> must aggregate all 28 runs (20 done, 5 failed, 3 stopped), NOT truncated to 25.
	resp, err := client.Get(host.URL + "/api/v1/dashboard/success-rate?period=24h&device=" + devA)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		t.Fatalf("expected 200, got %d", resp.StatusCode)
	}
	var res successRateResponse
	if err := json.NewDecoder(resp.Body).Decode(&res); err != nil {
		t.Fatal(err)
	}
	if res.Summary.Total != 28 || res.Summary.Done != 20 || res.Summary.Failed != 5 || res.Summary.Stopped != 3 || res.Summary.Denominator != 25 {
		t.Fatalf("unexpected 24h devA summary: %+v", res.Summary)
	}
	if res.Summary.SuccessRate == nil || math.Abs(*res.Summary.SuccessRate-0.8) > 1e-6 {
		t.Fatalf("expected 0.8 success rate, got %v", res.Summary.SuccessRate)
	}

	// Query 7d filtered by plugA -> includes the 72h-old failed run too (20 done, 6 failed).
	resp7d, err := client.Get(host.URL + "/api/v1/dashboard/success-rate?period=7d&plugin=" + plugA)
	if err != nil {
		t.Fatal(err)
	}
	defer resp7d.Body.Close()
	var res7d successRateResponse
	if err := json.NewDecoder(resp7d.Body).Decode(&res7d); err != nil {
		t.Fatal(err)
	}
	if res7d.Summary.Done != 20 || res7d.Summary.Failed != 6 || res7d.Summary.Denominator != 26 {
		t.Fatalf("unexpected 7d plugA summary: %+v", res7d.Summary)
	}
}
