package main

import (
	"encoding/json"
	"reflect"
	"testing"
)

func TestUpstreamMerge(t *testing.T) {
	base := sampleWorkflow("demo")
	local, remote := cloneWorkflow(base), cloneWorkflow(base)
	local.Nodes[0].X = 700
	local.Nodes[0].Note = "我的注释"
	remote.Nodes[0].Label = "新入口"
	local.Nodes[1].Label = "本地"
	remote.Nodes[1].Label = "上游"
	remote.Nodes = remote.Nodes[:2]
	a := workflowAssets{Images: []WorkflowImage{{Name: "button.png", Content: []byte("before")}}}
	b := workflowAssets{Images: []WorkflowImage{{Name: "button.png", Content: []byte("after")}}}
	out, next, changes := mergeSource(splitSource(base, a), splitSource(local, a), splitSource(remote, b), map[string]string{"node/Start": "remote", "node/Match": "local", "image/button.png": "remote"})
	if len(changes) != 4 || changes[1].Kind != "冲突" || changes[2].Kind != "删除" {
		t.Fatal(changes)
	}
	got, assets, err := joinSource(local, remote, out, a, b)
	if err != nil || got.Nodes[0].X != 700 || got.Nodes[0].Label != "新入口" || got.Nodes[0].Note != "我的注释" || got.Nodes[1].Label != "本地" || len(got.Nodes) != 3 || !reflect.DeepEqual(assets, b) {
		t.Fatal(got, assets, err)
	}
	_, _, pending := mergeSource(next, splitSource(got, assets), splitSource(remote, b), nil)
	if len(pending) != 1 || pending[0].Kind != "删除" {
		t.Fatal(pending)
	}
}
func TestUpstreamMfw(t *testing.T) {
	st := upstreamState{Format: "mfw"}
	g, a, err := st.material("demo", makeMfwTestZip(t, 0), nil)
	if err != nil {
		t.Fatal(err)
	}
	parts := splitSource(g, a)
	got, assets, err := joinSource(g, g, parts, a, a)
	if err != nil || !reflect.DeepEqual(parts, splitSource(got, assets)) {
		t.Fatal(err, got)
	}
	remote := cloneWorkflow(g)
	f := &remote.Subflows[0]
	f.Nodes = []WorkflowNode{{ID: "n_1", Label: "insert", Next: "n_2"}, {ID: "n_2", Label: g.Subflows[0].Nodes[0].Label}}
	alignSource(&remote, parts, g)
	if f.Nodes[0].ID == "n_1" || f.Nodes[1].ID != "n_1" || f.Nodes[0].Next != "n_1" {
		t.Fatal(f.Nodes)
	}
}

func testUpstreamAI(t *testing.T, s *server, d workflowView, choices map[string]string) {
	id := d.Manifest.ID
	var events []workflowView
	w := &assistWorkspace{db: s.db, srv: s, plugin: id, revision: d.Revision, allowUpstreamWrite: true, emit: func(event string, value any) {
		if event == "upstream_synced" {
			events = append(events, value.(workflowView))
		}
	}}
	e := agentExecutor{cb: aiAssistCallbacks{Workspace: w}, graph: d.Workflow, readOnlyMode: true, reg: registerTools(w.tools(true), id, "")}
	execute := func(c aiToolCall) aiToolOutput { c.Tool = "plugin_upstream"; return e.execute(t.Context(), c) }
	if out := execute(aiToolCall{Op: "status"}); !out.OK {
		t.Fatal(out)
	}
	if out := execute(aiToolCall{Op: "unbind"}); out.OK {
		t.Fatal("read-only unbound upstream")
	}
	check := execute(aiToolCall{Op: "check"})
	var response struct {
		PreviewToken string
		Total        int
	}
	if !check.OK || json.Unmarshal([]byte(check.TextForLLM), &response) != nil || response.Total != len(choices) {
		t.Fatal(check)
	}
	apply := aiToolCall{Op: "apply", PreviewToken: response.PreviewToken, SourceChoices: choices}
	if execute(apply).OK {
		t.Fatal("read-only applied")
	}
	e.readOnlyMode = false
	e.reg = registerTools(w.tools(false), id, "")
	if out := execute(apply); !out.OK || len(events) != 1 || len(e.graph.Subflows) == 0 || len(e.images) == 0 {
		t.Fatal(out)
	}
	if out := execute(aiToolCall{Op: "rollback", SnapshotRevision: d.Revision}); !out.OK || len(events) != 2 || !reflect.DeepEqual(e.graph, d.Workflow) || w.revision != d.Revision+2 {
		t.Fatal(out)
	}
}
