package main

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"image"
	"image/png"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
)

func TestAssistGuardAndHistory(t *testing.T) {
	var guard assistGuard
	for i := 0; i < 5; i++ {
		if err := guard.before(context.Background(), "search_docs", "{}"); err != nil {
			t.Fatal(err)
		}
		guard.record(toolAnswer("unchanged", nil))
	}
	if !guard.stuck {
		t.Fatal("missed stuck cycle")
	}
	if err := guard.before(context.Background(), "search_docs", "{}"); err != nil {
		t.Fatalf("expected no hard pause error, got %v", err)
	}
	h := make([]aiAssistHistoryItem, 25)
	h[0] = aiAssistHistoryItem{Role: "user", Content: "只改签到"}
	if !strings.Contains(summarizeAssist(h), "只改签到") {
		t.Fatal("lost goal")
	}
	var snap assistSnapshot
	snap.update("tool_call", aiToolStep{Tool: "device_action"}, 2)
	if !snap.Steps[0].Pending {
		t.Fatal("expected pending")
	}
	snap.update("tool_result", aiToolStep{OK: true}, 2)
	if snap.Steps[0].Pending || snap.Sequence != 2 {
		t.Fatal(snap)
	}
}

func TestAssistSearchFallback(t *testing.T) {
	host := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/search" {
			w.WriteHeader(429)
			return
		}
		if r.URL.Path != "/responses" {
			t.Error(r.URL.Path)
		}
		w.Write([]byte(`{"output":[{"content":[{"text":"answer","annotations":[{"title":"source","url":"https://example.org"}]}]}]}`))
	}))
	defer host.Close()
	t.Setenv("SEARXNG_URL", host.URL)
	t.Setenv("AUTOHUB_SEARCH_ORDER", "searxng,native")
	ws := assistWorkspace{cfg: AIConfig{BaseURL: host.URL}, emit: func(string, any) {}}
	s, err := ws.web(context.Background(), "Android")
	if err != nil || !strings.Contains(s, "example.org") {
		t.Fatal(s, err)
	}
	if _, err = ws.web(context.Background(), "Bearer secret"); err == nil {
		t.Fatal("unsafe query")
	}
}

func TestAssistDatabase(t *testing.T) {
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
	a, b := randomID(), randomID()
	for _, id := range []string{a, b} {
		if err = tx.Exec("INSERT INTO plugins(id,draft) VALUES(?, '{}')", id).Error; err != nil {
			t.Fatal(err)
		}
		if err = tx.Exec("INSERT INTO workflow_drafts(plugin_id,graph,revision) VALUES(?, '{}',1)", id).Error; err != nil {
			t.Fatal(err)
		}
	}
	var buf bytes.Buffer
	png.Encode(&buf, image.NewRGBA(image.Rect(0, 0, 16, 16)))
	ws := assistWorkspace{db: tx, plugin: a, revision: 1, png: buf.Bytes(), emit: func(string, any) {}}
	exec := func(call aiToolCall) aiToolOutput {
		_, out := ws.execute(context.Background(), call, Workflow{}, false)
		return out
	}
	save := aiToolCall{Tool: "save_template_image", Name: "sign.png"}
	if out := exec(save); !out.OK {
		t.Fatal(out)
	}
	if out := exec(save); !strings.Contains(out.Summary, "sign_2.png") {
		t.Fatal(out)
	}
	ws.revision = 1
	if exec(save).OK {
		t.Fatal("accepted stale version")
	}
	ws.plugin = b
	copyCall := aiToolCall{Tool: "copy_template", Source: a, Name: save.Name}
	if exec(copyCall).OK {
		t.Fatal("cross-plugin copy in local mode")
	}
	ws.global = true
	if out := exec(copyCall); !out.OK {
		t.Fatal(out)
	}
	for _, name := range []string{"search_runs", "search_templates", "search_project"} {
		if out := exec(aiToolCall{Tool: name}); !out.OK {
			t.Fatal(out)
		}
	}
	ctx, _ := gin.CreateTestContext(httptest.NewRecorder())
	ctx.Request = httptest.NewRequest("GET", "/", nil)
	_, stop, err := ws.track(ctx, "test", "goal", Workflow{})
	if err != nil {
		t.Fatal(err)
	}
	defer stop()
	ws.emit("tasks", gin.H{"tasks": []string{"step"}})
	ws.emit("done", aiAssistResult{Reply: "complete"})
	var row struct{ Snapshot JSON }
	if err = tx.Table("ai_assist_tasks").Where("plugin_id=?", b).Take(&row).Error; err != nil {
		t.Fatal(err)
	}
	var snap assistSnapshot
	if json.Unmarshal(row.Snapshot, &snap) != nil || snap.Reply != "complete" || snap.Sequence != 3 {
		t.Fatal(snap)
	}
}

func TestAssistStreamWithAttachment(t *testing.T) {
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
	plugin := randomID()
	if err = tx.Exec("INSERT INTO plugins(id,draft) VALUES(?, '{}')", plugin).Error; err != nil {
		t.Fatal(err)
	}
	if err = tx.Exec("INSERT INTO workflow_drafts(plugin_id,graph,revision) VALUES(?, '{}',1)", plugin).Error; err != nil {
		t.Fatal(err)
	}
	round := 0
	host := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		round++
		w.Header().Set("Content-Type", "text/event-stream")
		delta := gin.H{"content": "操作完成"}
		if round < 3 {
			name, args := "todo_write", string(encoded(gin.H{"tasks": []string{"保存模板"}}))
			if round == 2 {
				name = "save_template_image"
				args = string(encoded(gin.H{"name": "test.png"}))
			}
			delta = gin.H{"tool_calls": []any{gin.H{"index": 0, "id": name, "type": "function", "function": gin.H{"name": name, "arguments": args}}}}
		}
		w.Write([]byte("data: " + string(encoded(gin.H{"choices": []any{gin.H{"delta": delta}}})) + "\n\ndata: [DONE]\n\n"))
	}))
	defer host.Close()
	if err = tx.Exec("INSERT INTO ai_configs(id,name,base_url,model) VALUES(?,'test',?,'test')", plugin, host.URL).Error; err != nil {
		t.Fatal(err)
	}
	var buf bytes.Buffer
	png.Encode(&buf, image.NewRGBA(image.Rect(0, 0, 10, 10)))
	body := encoded(gin.H{"configId": plugin, "taskId": "sample", "revision": 1, "stream": true, "originalPNG": base64.StdEncoding.EncodeToString(buf.Bytes()), "instruction": "保存模板", "graph": Workflow{Manifest: Manifest{ID: plugin, Name: "Example", Version: "1.0.0"}}})
	app := server{db: tx}
	engine := gin.New()
	engine.POST("/:id", app.assistWorkflowWithAI)
	engine.GET("/:id/:task", app.assistTask)
	rr := httptest.NewRecorder()
	engine.ServeHTTP(rr, httptest.NewRequest("POST", "/"+plugin, bytes.NewReader(body)))
	for _, event := range []string{"tasks", "resources", "done"} {
		if !strings.Contains(rr.Body.String(), "event: "+event) {
			t.Fatalf("missing %s: %s", event, rr.Body.String())
		}
	}
	var img WorkflowImage
	if err = tx.First(&img, "plugin_id = ?", plugin).Error; err != nil || !bytes.Equal(buf.Bytes(), img.Content) {
		t.Fatal("PNG changed", err)
	}
	rr = httptest.NewRecorder()
	engine.ServeHTTP(rr, httptest.NewRequest("GET", "/"+plugin+"/sample", nil))
	var saved struct{ Content []byte }
	if err = tx.Table("ai_assist_attachments").Where("plugin_id=? AND task_id=?", plugin, "sample").Take(&saved).Error; err != nil || !bytes.Equal(saved.Content, buf.Bytes()) {
		t.Fatal("missing attachment", err)
	}
	var state assistSnapshot
	if err = json.Unmarshal(rr.Body.Bytes(), &state); err != nil || state.Revision != 2 || state.Status != "completed" || len(state.Steps) != 2 || state.Reply != "操作完成" {
		t.Fatal(err, rr.Body.String())
	}
}

func TestTodoWriteAppendOnly(t *testing.T) {
	w := &assistWorkspace{emit: func(string, any) {}}
	// 1. Initial creation
	_, out := w.execute(context.Background(), aiToolCall{Tool: "todo_write", Tasks: []string{"步骤一", "步骤二"}, Completed: []int{}}, Workflow{}, false)
	if !out.OK || len(w.tasks) != 2 {
		t.Fatalf("initial todo_write failed: %+v", out)
	}
	// 2. Status-only update (omitting tasks)
	_, out = w.execute(context.Background(), aiToolCall{Tool: "todo_write", Completed: []int{1}}, Workflow{}, false)
	if !out.OK || len(w.tasks) != 2 || len(w.completed) != 1 || w.completed[0] != 1 {
		t.Fatalf("status-only update failed: %+v tasks=%v completed=%v", out, w.tasks, w.completed)
	}
	// 3. Reject modifying an existing item
	_, out = w.execute(context.Background(), aiToolCall{Tool: "todo_write", Tasks: []string{"步骤一改写", "步骤二"}, Completed: []int{1}}, Workflow{}, false)
	if out.OK || w.tasks[0] != "步骤一" {
		t.Fatalf("expected modification rejection, got ok=%v tasks=%v", out.OK, w.tasks)
	}
	// 4. Reject deleting an existing item
	_, out = w.execute(context.Background(), aiToolCall{Tool: "todo_write", Tasks: []string{"步骤一"}, Completed: []int{1}}, Workflow{}, false)
	if out.OK || len(w.tasks) != 2 {
		t.Fatalf("expected deletion rejection, got ok=%v tasks=%v", out.OK, w.tasks)
	}
	// 5. Allow appending a new item at the end
	_, out = w.execute(context.Background(), aiToolCall{Tool: "todo_write", Tasks: []string{"步骤一", "步骤二", "步骤三"}, Completed: []int{1, 2}}, Workflow{}, false)
	if !out.OK || len(w.tasks) != 3 || w.tasks[2] != "步骤三" || len(w.completed) != 2 {
		t.Fatalf("append failed: %+v tasks=%v completed=%v", out, w.tasks, w.completed)
	}
}

func TestIsolateSingleNodeDraft(t *testing.T) {
	wf := Workflow{
		Manifest: Manifest{ID: "demo", Name: "Demo", Version: "1.0.0", Tasks: []Action{{ID: "main", Name: "主任务", Entry: "n1"}}},
		Nodes: []WorkflowNode{
			{ID: "n1", Label: "节点1", Recognition: "DirectHit", Action: "DoNothing", Next: "n2", OnError: "n3"},
			{ID: "n2", Label: "节点2", Recognition: "DirectHit", Action: "DoNothing", NextBranches: []string{"n3"}},
			{ID: "n3", Label: "节点3", Recognition: "DirectHit", Action: "DoNothing", RecognitionOptions: RecognitionOptions{ROIReference: "n1"}},
		},
	}
	isolated, ok := isolateSingleNodeDraft(wf, "n1")
	if !ok {
		t.Fatal("expected n1 to be isolated")
	}
	if isolated.Nodes[0].Next != "" || isolated.Nodes[0].OnError != "" || len(isolated.Nodes[0].NextBranches) != 0 {
		t.Fatalf("expected n1 links cleared, got %+v", isolated.Nodes[0])
	}
	if wf.Nodes[0].Next != "n2" {
		t.Fatal("original workflow was mutated")
	}
	if _, ok := isolateSingleNodeDraft(wf, "n3"); ok {
		t.Fatal("expected node with ROIReference to defer to Android isolateNode")
	}
	if _, ok := isolateSingleNodeDraft(wf, "sub:n1"); ok {
		t.Fatal("expected subflow node to defer to Android isolateNode")
	}
}
