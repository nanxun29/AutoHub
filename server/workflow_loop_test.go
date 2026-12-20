package main

import (
	"encoding/json"
	"reflect"
	"slices"
	"strings"
	"testing"
)

func exampleLoop(mode string) Workflow {
	limit := 3
	node := func(id string) WorkflowNode {
		return WorkflowNode{ID: id, Label: id + " name", Recognition: "DirectHit", Action: "DoNothing"}
	}
	head, selection, swipe, alternative, done, recover := node("Loop"), node("Select"), node("Swipe"), node("Else"), node("Done"), node("Recover")
	head.Next, head.OnError = done.ID, recover.ID
	head.Loop = &WorkflowLoop{Mode: mode, Body: selection.ID, Limit: &limit}
	selection.setNext([]string{swipe.ID, alternative.ID})
	swipe.Action, swipe.Begin, swipe.End = "Swipe", []int{200, 800}, []int{200, 200}
	swipe.ReturnTo = head.ID
	alternative.Next = swipe.ID
	switch mode {
	case "recognition":
		head.Loop.Limit = nil
		head.Loop.Compare = "miss"
		head.Loop.Condition = &WorkflowNode{Recognition: "OCR", RecognitionOptions: RecognitionOptions{Expected: []any{"领取(1)"}}}
	case "screen":
		head.Loop.Swipe = swipe.ID
		head.Loop.Region = &RelativePosition{Mode: "screen", Orientation: "portrait", Values: []float64{0.1, 0.2, 0.8, 0.6}}
	}
	return Workflow{Manifest: Manifest{ID: "example-loop", Name: "Loop", Version: "1.0.0",
		Tasks: []Action{{ID: "main", Name: "Main", Entry: head.ID}}},
		Nodes: []WorkflowNode{head, selection, swipe, alternative, done, recover}}
}

func TestWorkflowBudget(t *testing.T) {
	g := exampleLoop("count")
	for _, limit := range []int{-1, 86401} {
		g.Manifest.BudgetSeconds = limit
		if _, err := packageWorkflow(g, nil); err == nil {
			t.Fatalf("accepted %d", limit)
		}
	}
	g.Manifest.BudgetSeconds = 120
	archive, err := packageWorkflow(g, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !archiveHasMarker(archive, budgetMarker) {
		t.Fatal("no budget marker")
	}
	if _, err := validateArchive(archive); err != nil {
		t.Fatal(err)
	}
	imported, _, err := importWorkflow(archive)
	if err != nil || imported.Manifest.BudgetSeconds != 120 {
		t.Fatalf("lost budget %v", err)
	}
}
func TestLoopExitAfterCall(t *testing.T) {
	g := exampleLoop("count")
	g.Nodes[3] = WorkflowNode{ID: "Else", Recognition: "DirectHit", Action: "CallSubflow", Subflow: &WorkflowSubflowCall{SubflowID: "child"}, ReturnTo: "Loop", BreakLoop: true}
	g.Subflows = []WorkflowSubflow{{ID: "child", Name: "Child", Entry: "Work", Nodes: []WorkflowNode{{ID: "Work", Action: "DoNothing", Recognition: "DirectHit"}}}}
	p, err := compileWorkflow(g, nil)
	if err != nil {
		t.Fatal(err)
	}
	next := func(id string) string { return p[id]["next"].([]string)[0] }
	if next(next(next("Else"))) != loopHelper("Loop", "complete") {
		t.Fatal("child did not resume at loop exit")
	}
}
func TestNestedLoopPackage(t *testing.T) {
	g := exampleLoop("count")
	inner := WorkflowNode{ID: "Inner", Recognition: "DirectHit", Action: "DoNothing", Next: "FinishInner", Loop: &WorkflowLoop{Mode: "count", Body: "Select", Limit: g.Nodes[0].Loop.Limit}}
	g.Nodes[0].Loop.Body = inner.ID
	g.Nodes[2].ReturnTo = inner.ID
	g.Nodes[3].Next = ""
	g.Nodes[3].ReturnTo = inner.ID
	g.Nodes[3].BreakLoop = true
	g.Nodes = append(g.Nodes, inner, WorkflowNode{ID: "FinishInner", Recognition: "DirectHit", Action: "DoNothing", ReturnTo: "Loop"})
	archive, err := packageWorkflow(g, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !archiveHasMarker(archive, nestedLoopMarker) {
		t.Fatal("missing capability")
	}
	restored, _, err := importWorkflow(archive)
	if err != nil {
		t.Fatal(err)
	}
	pipeline, err := compileWorkflow(restored, nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"Inner", "Swipe", loopHelper("Inner", "round")} {
		if !reflect.DeepEqual(pipeline[id]["on_error"], []string{"Recover"}) {
			t.Fatalf("lost outer handler on %s", id)
		}
	}
	if !reflect.DeepEqual(pipeline["Else"]["next"], []string{loopHelper("Inner", "complete")}) {
		t.Fatal("break lost")
	}
	for id, parent := range map[string]string{"Loop": "", "Inner": "Loop"} {
		gate := pipeline[loopHelper(id, "round")]
		if gate["custom_recognition"] != nestedRecognition || gate["max_hit"] != nil || gate["custom_recognition_param"].(map[string]string)["parent"] != parent {
			t.Fatalf("wrong gate %v", gate)
		}
	}
	g.Nodes[2].ReturnTo = "Loop"
	if _, err := packageWorkflow(g, nil); err == nil {
		t.Fatal("cross-loop return accepted")
	}
}

func TestWorkflowLoopRoundTrip(t *testing.T) {
	for _, mode := range []string{"count", "recognition", "screen"} {
		t.Run(mode, func(t *testing.T) {
			graph := exampleLoop(mode)
			pipeline, err := compileWorkflow(graph, nil)
			if err != nil {
				t.Fatal(err)
			}
			gate, limit, condition, back, complete := loopHelper("Loop", "round"), loopHelper("Loop", "limit"),
				loopHelper("Loop", "condition"), loopHelper("Loop", "return"), loopHelper("Loop", "complete")
			if !reflect.DeepEqual(pipeline["Select"]["next"], []string{"Swipe", "Else"}) ||
				!reflect.DeepEqual(pipeline["Swipe"]["next"], []string{back}) ||
				!reflect.DeepEqual(pipeline["Swipe"]["on_error"], []string{"Recover"}) ||
				!reflect.DeepEqual(pipeline[complete]["next"], []string{"Done"}) {
				t.Fatalf("unexpected pipeline: %#v", pipeline)
			}
			switch mode {
			case "count":
				if !reflect.DeepEqual(pipeline["Loop"]["next"], []string{gate, limit}) || pipeline[gate]["max_hit"] != 3 {
					t.Fatalf("unexpected counter: %v %v", pipeline["Loop"], pipeline[gate])
				}
			case "recognition":
				if !reflect.DeepEqual(pipeline["Loop"]["next"], []string{condition, gate}) || pipeline[condition]["inverse"] != true ||
					!strings.Contains(string(encoded(pipeline[condition])), `"领取\\(1\\)"`) {
					t.Fatalf("unexpected exit condition: %s", encoded(pipeline[condition]))
				}
			case "screen":
				if !reflect.DeepEqual(pipeline["Loop"]["next"], []string{condition, gate, limit}) ||
					pipeline[condition]["custom_recognition"] != loopScreenRecognition {
					t.Fatalf("unexpected screenshot condition: %v", pipeline[condition])
				}
			}
			docs, err := exportWorkflowJSON(graph)
			if err != nil {
				t.Fatal(err)
			}
			applied, err := applyWorkflowJSON(graph, true, docs)
			if err != nil || !reflect.DeepEqual(applied, graph) {
				t.Fatalf("JSON round trip: %v, %#v", err, applied.Nodes)
			}
			archive, err := packageWorkflow(graph, nil)
			if err != nil {
				t.Fatal(err)
			}
			if archiveHasMarker(archive, loopScreenMarker) != (mode == "screen") {
				t.Fatal("incorrect Android capability requirement")
			}
			imported, _, err := importWorkflow(archive)
			if err != nil {
				t.Fatal(err)
			}
			for _, want := range graph.Nodes {
				index := slices.IndexFunc(imported.Nodes, func(node WorkflowNode) bool { return node.ID == want.ID })
				if index < 0 {
					t.Fatalf("missing canvas node %s after importing", want.ID)
				}
				got := imported.Nodes[index]
				got.X, got.Y = want.X, want.Y
				if !reflect.DeepEqual(got, want) {
					t.Fatalf("converted node %s: got %s, want %s", want.ID, encoded(got), encoded(want))
				}
			}
		})
	}
}

func TestWorkflowRejectsInvalidLoopBody(t *testing.T) {
	for _, tc := range []struct {
		patch func(*Workflow)
		want  string
	}{
		{func(g *Workflow) { g.Nodes[2].ReturnTo = "" }, "本轮结束"},
		{func(g *Workflow) { g.Nodes[3].ReturnTo, g.Nodes[3].Next = "Loop", "" }, "须经过选定的滑动节点"},
		{func(g *Workflow) { g.Nodes[2].Next = "Select" }, "循环连线"},
		{func(g *Workflow) { g.Nodes[4].Next = "Swipe" }, "必须通过循环入口"},
		{func(g *Workflow) { g.Manifest.Tasks[0].Entry = "Swipe" }, "入口必须在循环体外"},
	} {
		graph := exampleLoop("screen")
		tc.patch(&graph)
		if _, err := compileWorkflow(graph, nil); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("expected %q, got %v", tc.want, err)
		}
	}
}

func TestWorkflowJSONRegeneratesLoopHelpers(t *testing.T) {
	graph := exampleLoop("count")
	docs, err := exportWorkflowJSON(graph)
	if err != nil {
		t.Fatal(err)
	}
	docs.Pipeline = strings.Replace(docs.Pipeline, `"limit": 3`, `"limit": 5`, 1)
	applied, err := applyWorkflowJSON(graph, true, docs)
	if err != nil {
		t.Fatal(err)
	}
	exported, err := exportWorkflowJSON(applied)
	if err != nil || !strings.Contains(exported.Pipeline, `"max_hit": 5`) {
		t.Fatalf("helper did not pick up the new limit: %v, %s", err, exported.Pipeline)
	}
	docs.Pipeline = strings.Replace(docs.Pipeline, `"max_hit": 3`, `"max_hit": 8`, 1)
	if _, err := applyWorkflowJSON(graph, true, docs); err == nil {
		t.Fatal("accepted a helper that disagrees with the authored loop")
	}
}

func TestImportOrderedNativeBranches(t *testing.T) {
	manifest := exampleLoop("count").Manifest
	archive := workflowArchive(t, manifest, []byte(`{"Loop":{"next":["Second","First"]},"First":{},"Second":{}}`))
	graph, _, err := importWorkflow(archive)
	if err != nil {
		t.Fatal(err)
	}
	pipeline, err := compileWorkflow(graph, nil)
	if err != nil {
		t.Fatal(err)
	}
	var next []string
	if err := json.Unmarshal(encoded(pipeline["Loop"]["next"]), &next); err != nil ||
		!slices.Equal(next, []string{"Second", "First"}) {
		t.Fatalf("incorrect order: %v, %v", next, err)
	}
}
