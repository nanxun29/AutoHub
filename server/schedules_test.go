package main

import (
	"errors"
	"strings"
	"testing"
	"time"
)

func TestNodeInvalidIncludesLabelAndNodeID(t *testing.T) {
	node := WorkflowNode{
		ID:          "step_9202c264-2674-466f-81bc-9396477a879a",
		Label:       "登录检查",
		Recognition: "OCR",
		Action:      "DoNothing",
		Policy:      &RecognitionPolicy{Mode: "condition", Miss: "branch"},
	}
	graph := Workflow{
		Manifest: Manifest{ID: "demo", Name: "demo", Version: "1.0.0", Tasks: []Action{{ID: "main", Name: "主任务", Entry: node.ID}}},
		Nodes:    []WorkflowNode{node},
	}
	_, err := compileWorkflow(graph, nil)
	if err == nil {
		t.Fatal("expected validation error")
	}
	var ne nodeError
	if !errors.As(err, &ne) || ne.nodeID != node.ID {
		t.Fatalf("expected nodeError with nodeID %q, got %#v", node.ID, err)
	}
	if !strings.Contains(err.Error(), "登录检查") {
		t.Fatalf("expected human label in error, got %q", err.Error())
	}
}

func TestSleepDisabledAndReuseCompileAndRoundTrip(t *testing.T) {
	d := 1500
	dMax := 3000
	graph := Workflow{
		Manifest: Manifest{ID: "ux", Name: "UX", Version: "1.0.0", Tasks: []Action{{ID: "main", Name: "主任务", Entry: "WaitFixed"}}},
		Nodes: []WorkflowNode{
			{ID: "WaitFixed", Label: "等待1.5秒", Recognition: "DirectHit", Action: "Sleep", Duration: &d, Next: "WaitRand"},
			{ID: "WaitRand", Label: "随机等待", Recognition: "DirectHit", Action: "Sleep", Duration: &d, DurationMax: &dMax, Next: "Skipped"},
			{ID: "Skipped", Label: "临时跳过", Recognition: "OCR", Action: "Click", Disabled: true, Next: "ReuseStep"},
			{ID: "ReuseStep", Label: "复用点击", Recognition: "OCR", Action: "Click", RecognitionOptions: RecognitionOptions{Expected: []any{"确定"}, ReuseScreen: true}},
		},
	}
	pipeline, err := compileWorkflow(graph, nil)
	if err != nil {
		t.Fatal(err)
	}
	if pipeline["WaitFixed"]["action"] != "DoNothing" || pipeline["WaitFixed"]["post_delay"] != 1500 {
		t.Fatalf("unexpected fixed sleep: %#v", pipeline["WaitFixed"])
	}
	if pipeline["WaitRand"]["action"] != "Custom" || pipeline["WaitRand"]["custom_action"] != sleepAction {
		t.Fatalf("unexpected random sleep: %#v", pipeline["WaitRand"])
	}
	if pipeline["Skipped"]["recognition"] != "DirectHit" || pipeline["Skipped"]["action"] != "DoNothing" {
		t.Fatalf("unexpected disabled node: %#v", pipeline["Skipped"])
	}
	attach, _ := pipeline["ReuseStep"]["attach"].(map[string]any)
	if attach["autohubReuse"] != true {
		t.Fatalf("expected autohubReuse on ReuseStep: %#v", pipeline["ReuseStep"])
	}
	docs, err := exportWorkflowJSON(graph)
	if err != nil {
		t.Fatal(err)
	}
	applied, err := applyWorkflowJSON(graph, true, docs)
	if err != nil {
		t.Fatalf("JSON round trip failed: %v", err)
	}
	if len(applied.Nodes) != len(graph.Nodes) {
		t.Fatalf("unexpected round trip nodes: %d", len(applied.Nodes))
	}
}

func TestComputeNextScheduleRun(t *testing.T) {
	now := time.Date(2026, 12, 16, 7, 30, 0, 0, time.Local) // Wednesday (3)
	next := computeNextScheduleRun("08:00", []int{3}, 0, now)
	if next == nil || next.Hour() != 8 || next.Minute() != 0 || next.Day() != 16 {
		t.Fatalf("unexpected next run: %v", next)
	}
	nextWeek := computeNextScheduleRun("07:00", []int{3}, 0, now)
	if nextWeek == nil || nextWeek.Day() != 23 {
		t.Fatalf("expected next week Wednesday, got %v", nextWeek)
	}
	jittered := computeNextScheduleRun("08:00", []int{3}, 10, now)
	if jittered == nil || jittered.Before(time.Date(2026, 12, 16, 8, 0, 0, 0, time.Local)) || jittered.After(time.Date(2026, 12, 16, 8, 10, 0, 0, time.Local)) {
		t.Fatalf("jittered run out of range: %v", jittered)
	}
}

func TestScheduleTimeZone(t *testing.T) {
	loc, err := scheduleLocation("Asia/Shanghai")
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 12, 19, 23, 0, 0, 0, time.UTC)
	next := computeNextScheduleRun("08:00", []int{0}, 0, now.In(loc))
	if next == nil || !next.Equal(now.Add(time.Hour)) {
		t.Fatal(next)
	}
	if _, err := scheduleLocation("Invalid/Here"); err == nil {
		t.Fatal("accepted invalid zone")
	}
	if loc, _ := scheduleLocation(""); loc != time.Local {
		t.Fatal("legacy timezone changed")
	}
	ny, err := scheduleLocation("America/New_York")
	if err != nil {
		t.Fatal(err)
	}
	gap := computeNextScheduleRun("02:30", []int{0}, 0, time.Date(2026, 3, 8, 0, 0, 0, 0, ny))
	if gap == nil || gap.Day() != 15 {
		t.Fatal(gap)
	}
}

func TestSchedulePolicies(t *testing.T) {
	p := SchedulePolicy{MaintenanceStart: "23:00", MaintenanceEnd: "02:00", ConflictPolicy: "queue", Priority: 9, CatchUpMinutes: 5}
	if err := p.validate(); err != nil {
		t.Fatal(err)
	}
	for hour := 0; hour < 24; hour++ {
		if p.inMaintenance(time.Date(2026, 1, 1, hour, 0, 0, 0, time.UTC)) != (hour < 2 || hour >= 23) {
			t.Fatalf("maintenance at %d", hour)
		}
	}
	now := time.Now()
	sched := Schedule{SchedulePolicy: p, NextRunAt: &now}
	if sched.missed(now.Add(5*time.Minute)) || !sched.missed(now.Add(6*time.Minute)) {
		t.Fatal("compensation window")
	}
	p.Priority = 10
	if p.validate() == nil {
		t.Fatal("accepted invalid priority")
	}
}

func TestCalendarConflicts(t *testing.T) {
	sample := Schedule{ID: "a", Enabled: true, TimeZone: "UTC", DeviceIDs: encoded([]string{"one", "one", "two"}), Weekdays: encoded([]int{1}), TimeOfDay: "08:30", JitterMinutes: 10}
	overlap := sample
	overlap.ID = "b"
	overlap.TimeOfDay = "08:39"
	overlap.DeviceIDs = encoded([]string{"one"})
	entries, err := calendarEntries([]Schedule{sample, overlap}, time.Date(2026, 1, 4, 0, 0, 0, 0, time.UTC))
	if err != nil || len(entries) != 6 {
		t.Fatalf("wrong calendar %v %v", entries, err)
	}
	for _, entry := range entries {
		if entry.Conflict != (entry.DeviceID == "one") {
			t.Fatal(entry)
		}
	}
}

func TestPowerConditions(t *testing.T) {
	p := SchedulePolicy{ChargingOnly: true, MinBattery: 50}
	now := time.Now()
	h := deviceHealth{Battery: 50, Charging: true, ReportedAt: now, Controller: "Shizuku"}
	data := encoded(h)
	if !h.valid() || p.checkPower(&data, now) != "" || p.checkPower(nil, now) == "" || p.checkPower(&data, now.Add(time.Minute*2)) == "" {
		t.Fatal("power gate mismatch")
	}
	h.Charging = false
	data = encoded(h)
	if p.checkPower(&data, now) == "" {
		t.Fatal("allowed unplugged device")
	}
}
