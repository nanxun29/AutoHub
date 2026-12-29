package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
)

func TestJobPreparedCancellation(t *testing.T) {
	s := &server{}
	turn := newJobTurn(s, "p/c")
	e := agentExecutor{cb: aiAssistCallbacks{Workspace: &assistWorkspace{turn: turn}}}
	out := turn.launch(t.Context(), jobView{Tool: "import_mfw_to_draft"}, time.Second, 0, "", func(ctx context.Context) aiToolOutput {
		jobFrom(ctx).prepared = func(context.Context, *agentExecutor) aiToolOutput { t.Fatal("unexpected write"); return aiToolOutput{} }
		return toolAnswer("ready", nil)
	})
	if !out.OK || !turn.wait(t.Context()) {
		t.Fatal(out)
	}
	row := s.jobs.list(turn.key)[0]
	if row.Ended != 0 || row.Status != "preparing" {
		t.Fatal(row)
	}
	j := s.jobs.find(turn.key, row.ID)
	if err := j.control("cancel"); err != nil {
		t.Fatal(err)
	}
	e.consumeJobs(t.Context(), nil, false)
	if j.view.Status != "canceled" || j.view.Ended == 0 {
		t.Fatal(j.view)
	}
}

func TestJobIndependentAgent(t *testing.T) {
	var calls atomic.Int32
	host := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Tools    []aiToolDefinition
			Messages []aiChatMessage
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Error(err)
		}
		if len(req.Tools) != 4 {
			t.Errorf("unexpected tools: %d", len(req.Tools))
		}
		for _, d := range req.Tools {
			if !childRead(d.Function.Name) {
				t.Error(d.Function.Name)
			}
		}
		m := gin.H{"content": "请检查识别节点"}
		switch calls.Add(1) {
		case 1, 3:
			name := "search_docs"
			if calls.Load() == 3 {
				name = "device_action"
			}
			m = gin.H{"tool_calls": []any{aiWireToolCall{ID: "q", Type: "function", Function: aiWireToolFunction{Name: name, Arguments: `{"query":"TemplateMatch"}`}}}}
		case 2:
			if !strings.Contains(string(encoded(req.Messages)), "PNG") {
				t.Error("missing evidence")
			}
		}
		w.Header().Set("Content-Type", "application/json")
		w.Write(encoded(gin.H{"choices": []any{gin.H{"message": m}}}))
	}))
	defer host.Close()
	s := &server{}
	turn := newJobTurn(s, "p/session")
	ws := &assistWorkspace{turn: turn, cfg: AIConfig{BaseURL: host.URL}}
	e := agentExecutor{cb: aiAssistCallbacks{Workspace: ws}, reg: registerTools(jobTools(ws.tools(true), true), "p", ""), readOnlyMode: true}
	for _, success := range []bool{true, false} {
		out := e.execute(t.Context(), aiToolCall{Tool: "spawn_agent", Question: "核查模板"})
		if !out.OK || !turn.wait(t.Context()) {
			t.Fatal(out)
		}
		var id struct{ JobID string }
		json.Unmarshal([]byte(out.TextForLLM), &id)
		j := s.jobs.find(turn.key, id.JobID)
		if j == nil || j.result().OK != success {
			t.Fatal(out, j)
		}
		if len(e.consumeJobs(t.Context(), nil, false)) != 1 {
			t.Fatal("missing result")
		}
	}
}

func TestJobRestart(t *testing.T) {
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
	dev, id := randomID(), randomID()
	if err = db.Exec("INSERT INTO devices(id,name,token_hash) VALUES(?,?,?)", dev, "test", dev).Error; err != nil {
		t.Fatal(err)
	}
	defer db.Exec("DELETE FROM devices WHERE id=?", dev)
	defer db.Exec("DELETE FROM runs WHERE id=?", id)
	defer db.Exec("DELETE FROM ai_background_jobs WHERE scope=?", dev)
	old := newJobTurn(&server{db: db}, dev+"/chat")
	makeJob := func(tool string) *agentJob {
		j := &agentJob{view: jobView{ID: randomID(), Scope: dev, Session: "chat", Device: dev, Tool: tool, Status: "running", Started: time.Now().UnixMilli()}, owner: old, deadline: time.Now().Add(time.Minute)}
		if err := j.insert(t.Context()); err != nil {
			t.Fatal(err)
		}
		return j
	}
	draft := makeJob("run_draft_debug")
	shell := makeJob("device_shell")
	shell.output.TextForLLM = "private command output"
	shell.view.Label = shell.output.TextForLLM
	shell.view.Summary = shell.output.TextForLLM
	if strings.Contains(string(encoded(shell.stored())), "private command") {
		t.Fatal("raw output persisted")
	}
	if err = db.Transaction(func(tx *gorm.DB) error {
		if err := draft.link(tx, id); err != nil {
			return err
		}
		return tx.Exec("INSERT INTO runs(id,device_id,source,items,status) VALUES(?,?,'ai','[]','running')", id, dev).Error
	}); err != nil {
		t.Fatal(err)
	}
	srv := &server{db: db}
	ctx, cancel := context.WithTimeout(t.Context(), 8*time.Second)
	defer cancel()
	if err = srv.restoreJobs(ctx); err != nil {
		t.Fatal(err)
	}
	restored := srv.jobs.find(old.key, draft.view.ID)
	if restored == nil || !restored.view.Recovered || restored.view.RunID != id {
		t.Fatal("lost original run")
	}
	if err = db.Exec("UPDATE runs SET status='done' WHERE id=?", id).Error; err != nil {
		t.Fatal(err)
	}
	for _, src := range []*agentJob{draft, shell} {
		j := srv.jobs.find(old.key, src.view.ID)
		if j == nil {
			t.Fatal("missing job")
		}
		select {
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		case <-j.done:
		}
		if src == draft && j.view.Status != "completed" || src == shell && j.view.Status != "interrupted" {
			t.Fatal(j.view)
		}
	}
	var count int64
	if err = db.Table("commands").Where("device_id=?", dev).Count(&count).Error; err != nil || count != 0 {
		t.Fatal("unexpected redispatch", count, err)
	}
}

func TestJobWaitAcrossTurns(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	srv := &server{}
	owner := newJobTurn(srv, "a/session")
	next := newJobTurn(srv, owner.key)
	gate := make(chan struct{})
	out := owner.launch(ctx, jobView{Tool: "sandbox_exec"}, time.Second, 0, "", func(bg context.Context) aiToolOutput {
		select {
		case <-gate:
			return toolAnswer("finished", nil)
		case <-bg.Done():
			return toolAnswer("", bg.Err())
		}
	})
	if !out.OK {
		t.Fatal(out)
	}
	owner.finish()
	c := aiToolCall{Tool: "wait_jobs", JobID: srv.jobs.list(owner.key)[0].ID}
	if newJobTurn(srv, "a/other").tool(ctx, c, true).OK {
		t.Fatal("session boundary")
	}
	go func() { time.Sleep(20 * time.Millisecond); close(gate) }()
	got := next.tool(ctx, c, true)
	if !got.OK || !strings.Contains(got.TextForLLM, "finished") {
		t.Fatal(got)
	}
}
