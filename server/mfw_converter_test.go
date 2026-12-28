package main

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"testing"
)

func makeTinyPNG(t *testing.T) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 16, 16))
	img.Set(0, 0, color.RGBA{R: 255, G: 0, B: 0, A: 255})
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func makeMfwTestZip(t *testing.T, extraImages int) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	add := func(name string, data []byte) {
		w, err := zw.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write(data); err != nil {
			t.Fatal(err)
		}
	}

	iface := map[string]any{
		"name":        "NarutoMobileTest",
		"version":     "1.2.3",
		"description": "Test MFW project",
		"group": []map[string]any{
			{"name": "daily", "label": "日常任务"},
			{"name": "pvp", "label": "决斗场"},
		},
		"option": map[string]any{
			"Difficulty": map[string]any{
				"default_case": "Hard",
				"cases": []map[string]any{
					{
						"name": "Hard",
						"pipeline_override": map[string]any{
							"DailyStart": map[string]any{"timeout": 5000},
						},
					},
				},
			},
		},
		"task": []map[string]any{
			{
				"name":   "DailySign",
				"label":  "每日签到",
				"entry":  "DailyStart",
				"group":  "daily",
				"option": []string{"Difficulty"},
			},
			{
				"name":  "DuelAuto",
				"label": "决斗场自动",
				"entry": "DuelStart",
				"group": []string{"pvp"},
			},
		},
	}
	ifaceJSON, _ := json.Marshal(iface)
	add("repo-main/assets/interface.json", ifaceJSON)

	pipeline := map[string]any{
		"DailyStart": map[string]any{
			"recognition": "TemplateMatch",
			"template":    "ui/sign.png",
			"roi":         []int{100, 200, 300, 120},
			"action":      "Click",
			"next":        []string{"DailyDone"},
		},
		"DailyDone": map[string]any{
			"recognition": "OCR",
			"expected":    []string{"已签到"},
			"action":      "StopTask",
		},
		"DuelStart": map[string]any{
			"recognition":        "Custom",
			"custom_recognition": "DuelDetector",
			"action":             "Custom",
			"custom_action":      "DuelFight",
		},
	}
	pipeJSON, _ := json.Marshal(pipeline)
	add("repo-main/assets/resource/base/pipeline/main.json", pipeJSON)

	tiny := makeTinyPNG(t)
	add("repo-main/assets/resource/base/image/ui/sign.png", tiny)
	add("repo-main/assets/resource/base/image/unused/extra.png", tiny)
	for i := 0; i < extraImages; i++ {
		add(fmt.Sprintf("repo-main/assets/resource/base/image/bulk/img_%04d.png", i), tiny)
	}

	add("repo-main/assets/agent/main.py", []byte("print('agent')\n"))
	add("repo-main/assets/agent/custom/duel.py", []byte("class DuelFight: pass\n"))

	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestParseAndImportMfwProject(t *testing.T) {
	zipData := makeMfwTestZip(t, 0)
	proj, err := parseMfwArchive(zipData)
	if err != nil {
		t.Fatalf("parseMfwArchive failed: %v", err)
	}
	if proj.Name != "NarutoMobileTest" || proj.Version != "1.2.3" {
		t.Fatalf("unexpected project metadata: %+v", proj)
	}
	if len(proj.AgentFiles) != 2 || proj.AgentEntry != "agent/main.py" {
		t.Fatalf("expected 2 agent files with agent/main.py entry, got %d (%s)", len(proj.AgentFiles), proj.AgentEntry)
	}
	if len(proj.TaskSummaries) != 2 {
		t.Fatalf("expected 2 task summaries, got %d", len(proj.TaskSummaries))
	}
	if proj.TaskSummaries[0].RequiresPython {
		t.Fatalf("expected DailySign not to require Python")
	}
	if !proj.TaskSummaries[1].RequiresPython {
		t.Fatalf("expected DuelAuto to require Python")
	}

	// Import only the daily group with widescreen_roi and pruned images.
	graph := Workflow{
		Manifest: Manifest{ID: "naruto-test", Name: "火影测试", Version: "1.0.0"},
	}
	prune := true
	res := importMfwTasksIntoWorkflow(proj, &graph, mfwImportDraftRequest{
		Groups:            []string{"daily"},
		DisplayMode:       "widescreen_roi",
		PruneUnusedImages: &prune,
	})
	if len(res.ImportedTasks) != 1 || res.ImportedTasks[0] != "每日签到" {
		t.Fatalf("unexpected imported tasks: %+v", res.ImportedTasks)
	}
	if res.ImportedImages != 1 || res.WorkflowImages[0].Name != "ui/sign.png" {
		t.Fatalf("expected only referenced ui/sign.png to be imported, got %+v", res.WorkflowImages)
	}
	if graph.Manifest.Display == nil || graph.Manifest.Display.Mode != "widescreen_roi" {
		t.Fatalf("expected widescreen_roi display config, got %+v", graph.Manifest.Display)
	}
	if len(graph.Subflows) != 1 || len(graph.Subflows[0].Nodes) != 2 {
		t.Fatalf("expected 1 subflow with 2 nodes, got %+v", graph.Subflows)
	}
	// In widescreen_roi mode, hardcoded ROI should be cleared.
	for _, n := range graph.Subflows[0].Nodes {
		if len(n.ROI) > 0 {
			t.Fatalf("expected ROI to be cleared in widescreen_roi mode, got %v", n.ROI)
		}
	}
}

func TestBuildMfwPluginArchiveAndNo1000FileLimit(t *testing.T) {
	// Include >1000 images to verify the old 1000-file archive limit is gone.
	zipData := makeMfwTestZip(t, 1050)
	proj, err := parseMfwArchive(zipData)
	if err != nil {
		t.Fatalf("parseMfwArchive failed: %v", err)
	}
	pruneFalse := false
	includeAgent := true
	archive, manifest, err := buildMfwPluginArchive(proj, "naruto-bulk", "火影大包", "1.0.0", mfwImportDraftRequest{
		DisplayMode:       "force_16_9",
		IncludeAgent:      &includeAgent,
		PruneUnusedImages: &pruneFalse,
	})
	if err != nil {
		t.Fatalf("buildMfwPluginArchive failed: %v", err)
	}
	if manifest.Display == nil || manifest.Display.Mode != "force_16_9" {
		t.Fatalf("expected force_16_9 display config, got %+v", manifest.Display)
	}
	if manifest.Agent == nil || manifest.Agent.Entry != "agent/main.py" {
		t.Fatalf("expected agent config, got %+v", manifest.Agent)
	}
	// Validate the generated plugin archive with validateArchive (must allow >1000 files + agent/* + markers).
	validated, err := validateArchive(archive)
	if err != nil {
		t.Fatalf("validateArchive failed on >1000-file MFW archive: %v", err)
	}
	if validated.ID != "naruto-bulk" || len(validated.Tasks) != 2 {
		t.Fatalf("unexpected validated manifest: %+v", validated)
	}
}

func TestMfwDuplicateNextAndCyclesPassCompileWorkflow(t *testing.T) {
	proj := &mfwProject{
		Name:    "CycleAndDup",
		Version: "1.0.0",
		Tasks: []mfwTaskDef{
			{Name: "BlackMarket", Label: "黑市商人", Entry: "Entry"},
		},
		PipelineNodes: map[string]map[string]any{
			"Entry": {
				"recognition": "DirectHit",
				"action":      "DoNothing",
				"next":        []any{"StepA", "[JumpBack]StepA", "[Anchor]StepB", "StepB", "Done"},
			},
			"StepA": {
				"recognition": "DirectHit",
				"action":      "DoNothing",
				"next":        []any{"Entry", "StepB"}, // cycle back to Entry
			},
			"StepB": {
				"recognition": "DirectHit",
				"action":      "DoNothing",
				"next":        []any{"Done", "StepA"}, // cycle back to StepA
			},
			"Done": {
				"recognition": "DirectHit",
				"action":      "StopTask",
				"next":        []any{"Entry"}, // StopTask with next in raw MFW JSON
			},
		},
	}
	graph := Workflow{
		Manifest: Manifest{ID: "cycle-dup-test", Name: "去重与破环测试", Version: "1.0.0"},
	}
	res := importMfwTasksIntoWorkflow(proj, &graph, mfwImportDraftRequest{DisplayMode: "none"})
	if len(res.ImportedTasks) != 1 {
		t.Fatalf("expected 1 imported task, got %d", len(res.ImportedTasks))
	}
	if _, err := compileWorkflow(graph, nil); err != nil {
		t.Fatalf("compileWorkflow should pass after dedup & cycle breaking, got: %v", err)
	}
}

func TestMfwChineseTasksRectsDirTemplatesAndColorMatch(t *testing.T) {
	tiny := makeTinyPNG(t)
	proj := &mfwProject{
		Name:    "NarutoChinese",
		Version: "1.0.0",
		Tasks: []mfwTaskDef{
			{Name: "轻松助手", Label: "轻松助手", Entry: "N1", Group: "daily"},
			{Name: "招财", Label: "招财", Entry: "N2", Group: "daily"},
			{Name: "心悦会员", Label: "心悦会员", Entry: "N3", Group: "weekly"},
			{Name: "羁绊追寻", Label: "羁绊追寻", Entry: "N4", Group: "weekly"},
		},
		Images: map[string][]byte{
			"battle/通灵/a.png": tiny,
			"battle/通灵/b.png": tiny,
		},
		PipelineNodes: map[string]map[string]any{
			"N1": {
				"recognition": "TemplateMatch",
				"template":    "battle/通灵", // directory-style template
				"action":      "Click",
				"target":      []any{float64(1205), float64(32), float64(39), float64(34)}, // 4-tuple rect
			},
			"N2": {
				"recognition": "ColorMatch",
				"lower":       []any{[]any{float64(224), float64(199), float64(147)}},
				"upper":       []any{[]any{float64(231), float64(215), float64(175)}},
				"count":       float64(1500),
				"action":      "Swipe",
				"begin":       []any{float64(100), float64(200), float64(40), float64(20)},
				"end":         []any{float64(500), float64(200), float64(40), float64(20)},
			},
			"N3": {
				"recognition": "TemplateMatch",
				"template":    "home/决斗场/", // missing directory -> gracefully degrades to DirectHit
				"action":      "DoNothing",
			},
			"N4": {
				"recognition": "DirectHit",
				"action":      "DoNothing",
			},
		},
	}

	graph := Workflow{
		Manifest: Manifest{ID: "naruto-cn", Name: "火影中文测试", Version: "1.0.0"},
	}
	res1 := importMfwTasksIntoWorkflow(proj, &graph, mfwImportDraftRequest{Groups: []string{"daily"}, DisplayMode: "force_16_9"})
	res2 := importMfwTasksIntoWorkflow(proj, &graph, mfwImportDraftRequest{Groups: []string{"weekly"}, DisplayMode: "force_16_9"})

	if len(graph.Subflows) != 4 || len(graph.Nodes) != 4 || len(graph.Manifest.Tasks) != 4 {
		t.Fatalf("expected 4 distinct Chinese tasks/subflows/nodes, got subflows=%d nodes=%d tasks=%d", len(graph.Subflows), len(graph.Nodes), len(graph.Manifest.Tasks))
	}
	if len(res1.WorkflowImages) != 2 {
		t.Fatalf("expected directory template battle/通灵 to expand to 2 PNGs, got %d", len(res1.WorkflowImages))
	}
	// Check 4-tuple rect converted to center point [1205+19, 32+17] = [1224, 49]
	n1 := graph.Subflows[0].Nodes[0]
	if len(n1.Target) != 2 || n1.Target[0] != 1224 || n1.Target[1] != 49 {
		t.Fatalf("expected rect target converted to [1224,49], got %v", n1.Target)
	}
	if len(n1.Templates) != 2 {
		t.Fatalf("expected 2 expanded templates on N1, got %v", n1.Templates)
	}
	// Check ColorMatch preserved
	n2 := graph.Subflows[1].Nodes[0]
	if n2.Recognition != "ColorMatch" || len(n2.Lower) != 3 || n2.Lower[0] != 224 || len(n2.Upper) != 3 || n2.Upper[2] != 175 {
		t.Fatalf("expected ColorMatch RGB preserved, got %+v", n2)
	}
	allImgs := append(res1.WorkflowImages, res2.WorkflowImages...)
	if _, err := compileWorkflow(graph, allImgs); err != nil {
		t.Fatalf("compileWorkflow failed on Chinese MFW tasks: %v", err)
	}
}
