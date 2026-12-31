package main

import (
	"context"
	"errors"
	"os"
	"reflect"
	"strings"
	"sync"
	"testing"

	"gorm.io/driver/postgres"
	"gorm.io/gorm"
)

func TestAgentArchiveRoundTrip(t *testing.T) {
	g := Workflow{Manifest: Manifest{ID: "agent-test", Name: "Agent", Version: "1.0.0", Tasks: []Action{{ID: "main", Name: "Main", Entry: "Gate"}}, Agent: &AgentConfig{Entry: "agent/start.py"}},
		AgentFiles: map[string]string{"custom/__init__.py": "", "start.py": "import custom\n", "custom/config.yaml": "enabled: true"},
		Nodes: []WorkflowNode{
			{ID: "Gate", Recognition: "Custom", RecognitionOptions: RecognitionOptions{CustomRecognition: "IsHome"}, CustomRecognitionParam: map[string]any{"name": "home"}, Action: "Custom", CustomAction: "Enter", CustomActionParam: map[string]any{"mode": "auto"}, Policy: &RecognitionPolicy{Mode: "condition", Miss: "branch", OnMiss: "Wait", Attempts: 2, Timeout: 25000}},
			{ID: "Wait", Recognition: "DirectHit", Action: "DoNothing"},
		}}
	for _, entry := range []string{"agent/start.py", "agent/main.py"} {
		if entry == "agent/main.py" {
			g.Manifest.Agent = nil
			g.AgentFiles["main.py"] = "import custom"
		}
		data, err := packageWorkflow(g, nil)
		if err != nil {
			t.Fatal(err)
		}
		got, _, err := importWorkflow(data)
		if err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(g.AgentFiles, got.AgentFiles) || got.Manifest.Agent == nil || got.Manifest.Agent.Entry != entry {
			t.Fatalf("agent: %#v %#v", got.AgentFiles, got.Manifest.Agent)
		}
		n := got.Nodes[0]
		if n.CustomAction != "Enter" || n.CustomRecognition != "IsHome" || !reflect.DeepEqual(n.CustomActionParam, g.Nodes[0].CustomActionParam) || !reflect.DeepEqual(n.CustomRecognitionParam, g.Nodes[0].CustomRecognitionParam) {
			t.Fatalf("lost agent parameters: %+v", n)
		}
		if _, err = packageWorkflow(got, nil); err != nil {
			t.Fatal(err)
		}
	}
	// Imported MaaFramework tasks normally live inside a subflow.
	g.Subflows = []WorkflowSubflow{{ID: "sf_gate", Name: "Gate", Entry: "Gate", Nodes: g.Nodes}}
	g.Nodes = []WorkflowNode{{ID: "Start", Recognition: "DirectHit", Action: "CallSubflow", Subflow: &WorkflowSubflowCall{SubflowID: "sf_gate"}}}
	g.Manifest.Tasks[0].Entry = "Start"
	data, err := packageWorkflow(g, nil)
	if err != nil {
		t.Fatal(err)
	}
	got, _, err := importWorkflow(data)
	if err != nil || len(got.Subflows) != 1 || !reflect.DeepEqual(got.AgentFiles, g.AgentFiles) {
		t.Fatalf("subflow import: %v", err)
	}

}

func TestAgentImportRevision(t *testing.T) {
	dsn := os.Getenv("AUTOHUB_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("requires disposable postgres")
	}
	db, err := gorm.Open(postgres.Open(dsn))
	if err != nil {
		t.Fatal(err)
	}
	if err = migrate(db); err != nil {
		t.Fatal(err)
	}
	tx := db.Begin()
	defer tx.Rollback()
	id := randomID()
	g := sampleWorkflow(id)
	g.AgentFiles = map[string]string{"main.py": "original"}
	g.Subflows = []WorkflowSubflow{{ID: "sf_gate", Viewport: &WorkflowViewport{Zoom: 1}}}
	if err = tx.Create(&Plugin{ID: id, Draft: encoded(g.Manifest)}).Error; err != nil {
		t.Fatal(err)
	}
	if err = tx.Create(&WorkflowDraft{PluginID: id, Graph: encoded(g), Revision: 3}).Error; err != nil {
		t.Fatal(err)
	}
	w := assistWorkspace{plugin: id, db: tx, revision: 1}
	g.Viewport = nil
	g.Subflows[0].Viewport.Zoom = 0.5
	ctx := context.Background()
	img := WorkflowImage{Name: "button.png", Content: []byte("test"), Width: 1, Height: 1}
	changed := cloneWorkflow(g)
	changed.AgentFiles["main.py"] = "edit"
	if err = w.saveImportResources(ctx, changed, nil, nil, []WorkflowImage{img}); !errors.Is(err, errImportConflict) {
		t.Fatalf("accepted changed script: %v", err)
	}
	e := agentExecutor{cb: aiAssistCallbacks{Workspace: &w}, graph: changed, failures: &sync.Map{}, reg: toolRegistry{"import_mfw_to_draft": {}}}
	if out := e.commitImport(ctx, &preparedImport{base: fingerprint(encoded(changed))}); out.OK || out.Summary != errImportConflict.Error() {
		t.Fatal(out)
	}
	if out := e.execute(ctx, aiToolCall{Tool: "import_mfw_to_draft"}); out.OK || !strings.Contains(out.TextForLLM, "跳过重复请求") {
		t.Fatal(out)
	}
	if err = w.saveImportResources(ctx, g, nil, nil, nil); err != nil || w.revision != 3 {
		t.Fatalf("autosave: %v, rev %d", err, w.revision)
	}
	w.revision = 1
	if err = w.saveImportResources(ctx, g, nil, nil, []WorkflowImage{img}); err != nil || w.revision != 4 {
		t.Fatalf("image import: %v, rev %d", err, w.revision)
	}
	w.revision = 3
	img.Content = []byte("other")
	if err = w.saveImportResources(ctx, g, []WorkflowImage{img}, nil, nil); !errors.Is(err, errImportConflict) {
		t.Fatalf("accepted changed resource: %v", err)
	}
}

func TestAgentSkipUnchangedPackageFailure(t *testing.T) {
	calls := 0
	e := agentExecutor{failures: &sync.Map{}, graph: sampleWorkflow("demo"), deviceCtx: &aiAssistDeviceContext{AllowControl: true}, reg: toolRegistry{"run_draft_debug": {}}}
	e.cb.RunDraftDebug = func(context.Context, Workflow, []WorkflowImage, []WorkflowModel, string, string, int) aiToolOutput {
		calls++
		return aiToolOutput{Summary: "草稿打包失败"}
	}
	call := aiToolCall{Tool: "run_draft_debug"}
	for range 2 {
		e.execute(context.Background(), call)
	}
	if calls != 1 {
		t.Fatalf("attempts: %d", calls)
	}
	e.graph.Nodes[0].Next = "Recover"
	e.execute(context.Background(), call)
	if calls != 2 {
		t.Fatal("blocked modified draft")
	}
}
