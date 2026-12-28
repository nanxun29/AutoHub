package main

import "testing"

func TestPolicyRoundTrip(t *testing.T) {
	rule := WorkflowNode{ID: "Close", Policy: &RecognitionPolicy{Mode: "listener", Miss: "skip"}, Recognition: "AndroidWidget", Action: "Click", RecognitionOptions: RecognitionOptions{WidgetSelector: &WidgetSelector{ResourceID: "app:id/close"}}}
	graph := Workflow{Manifest: Manifest{ID: "policy", Name: "policy", Version: "1.0.0", Tasks: []Action{{ID: "main", Name: "Main", Entry: "Start"}}}, Nodes: []WorkflowNode{{ID: "Start", Recognition: "DirectHit", Action: "DoNothing"}, rule}}
	data, err := packageWorkflow(graph, nil)
	if err != nil || !archiveHasMarker(data, policyMarker) {
		t.Fatalf("package: %v", err)
	}
	if _, err := validateArchive(data); err != nil {
		t.Fatal(err)
	}
	got, _, err := importWorkflow(data)
	if err != nil || len(got.Nodes) != 2 || !(got.Nodes[0].listener() || got.Nodes[1].listener()) {
		t.Fatalf("import: %v %+v", err, got)
	}
	for _, edit := range []func(*WorkflowNode){
		func(n *WorkflowNode) { n.Recognition = "DirectHit" },
		func(n *WorkflowNode) { n.Policy = &RecognitionPolicy{Mode: "condition", Miss: "branch"} },
		func(n *WorkflowNode) { n.Recognition = "OCR"; n.WidgetSelector = nil },
		func(n *WorkflowNode) { n.Next = "Close" },
		func(n *WorkflowNode) {
			n.Policy = &RecognitionPolicy{Mode: "step", Miss: "stop", Interval: 200, BackoffMax: 100}
		},
		func(n *WorkflowNode) { n.Policy = &RecognitionPolicy{Mode: "step", Miss: "skip", Attempts: -1} },
	} {
		graph.Nodes[1] = rule
		edit(&graph.Nodes[1])
		if _, err := compileWorkflow(graph, nil); err == nil {
			t.Fatal("accepted invalid policy")
		}
	}
	graph.Nodes[1] = rule
	graph.Nodes[0].Next = "Close"
	if _, err := compileWorkflow(graph, nil); err == nil {
		t.Fatal("accepted wired policy")
	}
	graph.Nodes[0].Next = ""
	graph.Manifest.Tasks[0].Entry = "Close"
	if _, err := compileWorkflow(graph, nil); err == nil {
		t.Fatal("accepted policy entry")
	}
}

func TestPolicyJSONWithMainBranch(t *testing.T) {
	graph := Workflow{Manifest: Manifest{ID: "policy", Name: "policy", Version: "1.0.0", Tasks: []Action{{ID: "main", Name: "Main", Entry: "Start"}}}, Nodes: []WorkflowNode{
		{ID: "Start", Recognition: "DirectHit", Action: "DoNothing", Next: "End"},
		{ID: "End", Recognition: "DirectHit", Action: "StopTask"},
		{ID: "Close", Policy: &RecognitionPolicy{Mode: "listener", Miss: "skip"}, Recognition: "OCR", Action: "Click", RecognitionOptions: RecognitionOptions{Expected: []any{"关闭"}, Exact: true}},
		{ID: "Dismiss", Policy: &RecognitionPolicy{Mode: "listener", Miss: "skip"}, Recognition: "TemplateMatch", Action: "Click", RecognitionOptions: RecognitionOptions{Templates: []string{"close.png"}}},
	}}
	docs, err := exportWorkflowJSON(graph)
	if err != nil {
		t.Fatal(err)
	}
	updated, err := applyWorkflowJSON(graph, true, docs)
	if err != nil {
		t.Fatal(err)
	}
	if len(updated.Nodes) != 4 || !updated.Nodes[2].listener() || !updated.Nodes[3].listener() || updated.Nodes[0].Next != "End" {
		t.Fatalf("unexpected graph: %+v", updated.Nodes)
	}
	pipeline, err := compileWorkflow(updated, []WorkflowImage{{Name: "close.png"}})
	if err != nil {
		t.Fatal(err)
	}
	if pipeline["Close"]["action"] != "Click" || pipeline["Dismiss"]["recognition"] != "TemplateMatch" {
		t.Fatal("policy actions changed")
	}
}

func TestPolicyBranches(t *testing.T) {
	p := &RecognitionPolicy{Mode: "condition", Attempts: 3, Interval: 200, BackoffMax: 700, Timeout: 1500, MaxHits: 5, Cooldown: 300, Miss: "branch", OnMiss: "Absent"}
	graph := Workflow{Manifest: Manifest{ID: "test", Name: "Test", Version: "1.0.0", Tasks: []Action{{ID: "main", Name: "Main", Entry: "Check"}}}, Nodes: []WorkflowNode{
		{ID: "Check", Policy: p, Recognition: "OCR", RecognitionOptions: RecognitionOptions{Expected: []any{"确认"}}, Action: "DoNothing", Next: "Hit", OnError: "Failed"},
		{ID: "Hit", Recognition: "DirectHit", Action: "DoNothing"},
		{ID: "Absent", Recognition: "DirectHit", Action: "DoNothing"},
		{ID: "Failed", Recognition: "DirectHit", Action: "DoNothing"},
		{ID: "Watch", Policy: &RecognitionPolicy{Mode: "listener", Miss: "skip"}, Recognition: "OCR", RecognitionOptions: RecognitionOptions{Expected: []any{"继续"}}, Action: "DoNothing", Next: "Handler"},
		{ID: "Handler", Recognition: "DirectHit", Action: "ClickKey", KeyCodes: []int{4}},
	}}
	data, err := packageWorkflow(graph, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = validateArchive(data); err != nil {
		t.Fatal(err)
	}
	got, _, err := importWorkflow(data)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, n := range got.Nodes {
		if n.ID == "Check" {
			found = n.Policy != nil && string(encoded(n.Policy)) == string(encoded(p)) && n.OnError == "Failed" && n.Next == "Hit"
		}
	}
	if !found {
		t.Fatal("lost policy or branches")
	}
	for _, target := range []string{"", "Check", "Watch", "Handler", "Unknown"} {
		p.OnMiss = target
		if _, err := compileWorkflow(graph, nil); err == nil {
			t.Errorf("accepted invalid miss branch %q", target)
		}
	}
}

func TestSwitchRoundTrip(t *testing.T) {
	p := &RecognitionPolicy{Mode: "conditions", Miss: "branch", OnMiss: "Default", Attempts: 2, Cases: []SwitchCase{
		{Target: "A", Spec: &WorkflowNode{Recognition: "AndroidWidget", RecognitionOptions: RecognitionOptions{WidgetSelector: &WidgetSelector{ResourceID: "app:id/button", Strategy: "first"}}}},
		{Target: "B", Spec: &WorkflowNode{Recognition: "OCR", RecognitionOptions: RecognitionOptions{Expected: []any{"确认"}}}},
	}}
	g := Workflow{Manifest: Manifest{ID: "demo", Name: "Demo", Version: "1.0.0", Tasks: []Action{{ID: "main", Name: "Main", Entry: "Check"}}}, Nodes: []WorkflowNode{
		{ID: "Check", Recognition: "DirectHit", Action: "DoNothing", Policy: p},
		{ID: "A", Recognition: "DirectHit", Action: "DoNothing"},
		{ID: "B", Recognition: "DirectHit", Action: "DoNothing"},
		{ID: "Default", Recognition: "DirectHit", Action: "DoNothing"},
	}}
	for _, mode := range []string{"conditions", "result"} {
		if mode == "result" {
			p.Mode = mode
			g.Nodes[0].Recognition = "OCR"
			p.Cases = []SwitchCase{{Target: "A", Op: "ge", Value: "100"}, {Target: "B", Op: "regex", Value: "优惠"}}
		}
		docs, err := exportWorkflowJSON(g)
		if err != nil {
			t.Fatal(err)
		}
		edited, err := applyWorkflowJSON(g, true, docs)
		if err != nil {
			t.Fatal(err)
		}
		data, err := packageWorkflow(edited, nil)
		if err != nil {
			t.Fatal(err)
		}
		if _, err = validateArchive(data); err != nil {
			t.Fatal(err)
		}
		got, _, err := importWorkflow(data)
		if err != nil {
			t.Fatal(err)
		}
		if len(got.Nodes) != 4 {
			t.Fatal("lost nodes")
		}
		for _, n := range got.Nodes {
			if n.ID == "Check" && (n.Policy == nil || len(n.Policy.Cases) != 2 || n.Policy.Cases[1].Target != "B" || n.Policy.Mode != mode) {
				t.Fatal("lost case")
			}
		}
	}
	p.Cases[0].Target = "Check"
	if _, err := compileWorkflow(g, nil); err == nil {
		t.Fatal("accepted cycle")
	}
	p.Cases[0].Target = "A"
	p.Cases[1].Value = "["
	if _, err := compileWorkflow(g, nil); err == nil {
		t.Fatal("accepted invalid regex")
	}
}
