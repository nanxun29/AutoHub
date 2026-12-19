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
