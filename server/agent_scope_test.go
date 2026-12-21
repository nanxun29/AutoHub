package main

import "testing"

func TestEditTargetIsolation(t *testing.T) {
	graph := Workflow{Nodes: []WorkflowNode{{ID: "one"}, {ID: "two"}}, Subflows: []WorkflowSubflow{{ID: "child", Nodes: []WorkflowNode{{ID: "one"}}}}}
	scope := []editTarget{{Scope: "child", ID: "one"}}
	changed := cloneWorkflow(graph)
	changed.Subflows[0].Nodes[0].Label = "updated"
	if !withinEditScope(graph, changed, scope) {
		t.Fatal("subflow change rejected")
	}
	for _, mutate := range []func(*Workflow){
		func(g *Workflow) { g.Nodes[0].Label = "escaped" },
		func(g *Workflow) { g.Manifest.Name = "escaped" },
		func(g *Workflow) { g.Subflows[0].Nodes = nil },
		func(g *Workflow) { g.Subflows[0].Nodes = append(g.Subflows[0].Nodes, WorkflowNode{ID: "one"}) },
	} {
		invalid := cloneWorkflow(changed)
		mutate(&invalid)
		if withinEditScope(graph, invalid, scope) {
			t.Fatal("escaped edit scope")
		}
	}
}

func TestExecutionHooksAndStabilityRoundTrip(t *testing.T) {
	ms := 350
	n := WorkflowNode{ID: "Start", Action: "DoNothing", Recognition: "DirectHit", StableMs: &ms, Hooks: &ExecutionHooks{Before: "started", After: "finished", Failure: "failed", Checkpoint: true}}
	fields, err := nodePipeline(n, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	restored, err := importNode(n.ID, encoded(fields))
	if err != nil || restored.Hooks == nil || *restored.Hooks != *n.Hooks || restored.StableMs == nil || *restored.StableMs != ms {
		t.Fatalf("roundtrip failed: %+v %v", restored, err)
	}
	n.Hooks.Before = "invalid key"
	if _, err := nodePipeline(n, nil, nil); err == nil {
		t.Fatal("accepted invalid hook variable")
	}
}
