package main

import "testing"

func TestSubflowLocalParams(t *testing.T) {
	call := &WorkflowSubflowCall{SubflowID: "child", LocalInputs: true, Inputs: map[string]string{"a": "{{b}}", "b": "{{a}}"}, Outputs: map[string]string{"a": "b", "b": "a"}}
	g := Workflow{Nodes: []WorkflowNode{
		{ID: "First", Recognition: "DirectHit", Action: "CallSubflow", Subflow: call, Next: "Second", OnError: "Fail"},
		{ID: "Second", Recognition: "DirectHit", Action: "CallSubflow", Subflow: call},
		{ID: "Fail", Recognition: "DirectHit", Action: "StopTask"},
	}, Subflows: []WorkflowSubflow{{ID: "child", Name: "Child", Entry: "Work", Nodes: []WorkflowNode{
		{ID: "Work", Recognition: "DirectHit", Action: "SetVariable", Variable: &WorkflowVariable{Name: "a", Value: "{{ b | trim }} {{a[0]}} {{shared}}", Op: "set"}},
	}}}}
	g.Manifest = Manifest{ID: "local-params", Name: "Params", Version: "1.0.0", Tasks: []Action{{ID: "main", Name: "Main", Entry: "First"}}}
	archive, err := packageWorkflow(g, nil)
	if err != nil {
		t.Fatal(err)
	}
	restored, _, err := importWorkflow(archive)
	if err != nil {
		t.Fatal(err)
	}
	if restored.Nodes[0].Subflow == nil || !restored.Nodes[0].Subflow.LocalInputs || restored.Nodes[0].Subflow.Outputs["a"] != "b" {
		t.Fatal("lost local binding metadata")
	}
	expanded, err := expandSubflows(g, false)
	if err != nil {
		t.Fatal(err)
	}
	nodes := map[string]WorkflowNode{}
	for _, n := range expanded.Nodes {
		nodes[n.ID] = n
	}
	seen := map[string]bool{}
	for _, id := range []string{"First", "Second"} {
		a := nodes[nodes[id].Next]
		b := nodes[a.Next]
		work := nodes[b.Next]
		out := nodes[work.Next]
		other := nodes[out.Next]
		if a.Variable.Value != "{{b}}" || b.Variable.Value != "{{a}}" {
			t.Fatal("inputs must resolve in caller")
		}
		x, y := a.Variable.Name, b.Variable.Name
		if seen[x] || seen[y] || x == y || x == "a" || y == "b" {
			t.Fatal("local names collided")
		}
		seen[x], seen[y] = true, true
		if work.Variable.Name != x || work.Variable.Value != "{{ "+y+" | trim }} {{"+x+"[0]}} {{shared}}" {
			t.Fatal(work.Variable)
		}
		if out.Variable.Name != "b" || out.Variable.Value != "{{"+x+"}}" || other.Variable.Name != "a" || other.Variable.Value != "{{"+y+"}}" {
			t.Fatal("wrong export")
		}
		if id == "First" && (work.OnError != "Fail" || nodes[other.Next].Next != "Second") {
			t.Fatal("failure or continuation misrouted")
		}
	}
	if g.Subflows[0].Nodes[0].Variable.Name != "a" {
		t.Fatal("mutated source")
	}
	g.Nodes[0].Disabled = true
	skipped, err := compileWorkflow(g, nil)
	if err != nil {
		t.Fatal(err)
	}
	next := skipped["First"]["next"].([]string)
	if len(next) != 1 || next[0] != "Second" {
		t.Fatal("disabled call entered child or assigned inputs", next)
	}
	g.Nodes[0].Disabled = false
	call.Outputs["a"] = "a"
	if _, err := expandSubflows(g, false); err == nil {
		t.Fatal("duplicate output accepted")
	}
}
