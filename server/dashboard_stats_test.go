package main

import (
	"math"
	"testing"
	"time"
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
