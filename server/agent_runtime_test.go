package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
)

func TestToolEvidenceMatchesPendingCall(t *testing.T) {
	snapshot := assistSnapshot{ContextVersion: 3}
	snapshot.update("tool_call", aiToolStep{ID: "first"}, 7)
	snapshot.update("tool_call", aiToolStep{ID: "second"}, 7)
	snapshot.update("tool_result", aiToolStep{ID: "first", OK: true, ImageBase64: "image"}, 8)
	snapshot.update("tool_result", aiToolStep{ID: "first", OK: false}, 8)
	step := snapshot.Steps[0]
	if step.Pending || !step.OK || !step.HasImage || step.ContextVersion != 3 || step.DraftRevision != 7 || step.CallSequence != 1 || step.ResultSequence != 3 || !snapshot.Steps[1].Pending {
		t.Fatal(snapshot.Steps)
	}
}

func TestReplanAfterUserInput(t *testing.T) {
	workspace := assistWorkspace{tasks: []string{"confirmed", "pending"}, completed: []int{1}}
	messages := workspace.replan(nil, []string{"new scope", "latest input"})
	if len(messages) != 3 || messages[2].Content != "latest input" || len(workspace.tasks) > 0 || len(workspace.completed) > 0 {
		t.Fatal("stale plan or lost instruction")
	}
	history := messages[0].Content.(string)
	if !strings.Contains(history, "confirmed") || !strings.Contains(history, "pending") {
		t.Fatal("lost task context")
	}
}

func TestToolReferenceHonorsAvailability(t *testing.T) {
	w := assistWorkspace{}
	readOnly := toolReference(w.tools(true))
	if strings.Contains(readOnly, "save_template_image ") || !strings.Contains(readOnly, "search_docs ") || !strings.Contains(readOnly, "CallSubflow") {
		t.Fatal("incorrect tool documentation")
	}
}

func TestAgentCyclesAndProgress(t *testing.T) {
	for period := 1; period <= 5; period++ {
		var g assistGuard
		for i := 0; i < period*5; i++ {
			args := `{"a":1,"b":2}`
			if i%2 == 0 {
				args = `{ "b":2,"a":1 }`
			}
			if err := g.before(t.Context(), fmt.Sprint(i%period), args); err != nil {
				t.Fatal(err)
			}
			g.record(toolAnswer("same", nil))
			if i+1 == period*3 && !g.warn {
				t.Fatal("no warning", period)
			}
		}
		if !g.stuck {
			t.Fatal("missed cycle", period)
		}
	}
	var g assistGuard
	for i := 0; i < 30; i++ {
		if err := g.before(t.Context(), "capture_widgets", "{}"); err != nil {
			t.Fatal(err)
		}
		g.record(aiToolOutput{OK: true, ImageBase64: fmt.Sprint(i)})
	}
	var stream streamGuard
	if stream.add("```\n" + strings.Repeat("正在分析当前页面\n", 30) + "```\n") {
		t.Fatal("flagged code")
	}
	if !stream.add(strings.Repeat("正在分析当前页面\n", 10)) {
		t.Fatal("missed repeated output")
	}
}

func TestAgentBudgetAndLock(t *testing.T) {
	call := aiToolCall{Tool: "run_draft_debug", TimeoutSec: 300}
	if (toolPolicy{}).budget(call) != 315*time.Second {
		t.Fatal("cut off long debug")
	}
	ctx, cancel := context.WithCancel(t.Context())
	release, err := acquireResources(ctx, []string{"device/test"})
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	done := make(chan error, 1)
	go func() { _, err := acquireResources(ctx, []string{"device/test"}); done <- err }()
	cancel()
	select {
	case e := <-done:
		if !errors.Is(e, context.Canceled) {
			t.Fatal(e)
		}
	case <-time.After(time.Second):
		t.Fatal("waiter ignored cancel")
	}
}

func TestAgentRetryAndSummary(t *testing.T) {
	if _, yes := modelDelay(&modelHTTPError{status: 401}, 0); yes {
		t.Fatal("retried credentials")
	}
	if d, yes := modelDelay(&modelHTTPError{status: 429, retryAfter: "7"}, 0); !yes || d != 7*time.Second {
		t.Fatal(d)
	}
	if _, yes := modelDelay(&modelHTTPError{status: 503}, 3); yes {
		t.Fatal("retry cap missed")
	}
	host := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		json.NewDecoder(r.Body).Decode(&body)
		if body["tools"] != nil {
			t.Error("summary exposed tools")
		}
		fmt.Fprint(w, `{"choices":[{"message":{"content":"目标：签到；约束：只读"}}]}`)
	}))
	defer host.Close()
	m := []aiChatMessage{{Role: "system", Content: "rules"}, {Role: "user", Content: "目标：签到"}, {Role: "assistant", ToolCalls: []aiWireToolCall{{ID: "a"}}}, {Role: "tool", ToolCallID: "a", Content: "A"}, {Role: "user", Content: "只读"}, {Role: "assistant", ToolCalls: []aiWireToolCall{{ID: "b"}}}, {Role: "tool", ToolCallID: "b", Content: "B"}, {Role: "user", Content: "新要求"}}
	memory := aiChatMessage{Role: "user", Content: "项目记忆（已确认，仅作参考）优先控件"}
	withMemory := append([]aiChatMessage{m[0], memory}, m[1:]...)
	kept, changed := (aiAssistCallbacks{}).condense(t.Context(), AIConfig{BaseURL: host.URL}, withMemory)
	if !changed || len(kept) < 3 || kept[1].Content != memory.Content {
		t.Fatal("lost confirmed project memory")
	}
	out, ok := (aiAssistCallbacks{}).condense(t.Context(), AIConfig{BaseURL: host.URL}, m)
	if !ok || out[0].Content != "rules" || !strings.Contains(out[1].Content.(string), "只读") || out[len(out)-1].Content != "新要求" || out[2].Role == "tool" {
		t.Fatal(out)
	}
}

func TestAgentDurableControl(t *testing.T) {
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
	start := func(id string) (*assistWorkspace, context.Context, context.CancelFunc) {
		c, _ := gin.CreateTestContext(httptest.NewRecorder())
		c.Request = httptest.NewRequest("POST", "/", nil)
		ws := &assistWorkspace{db: tx, plugin: plugin, revision: 1}
		ctx, stop, e := ws.track(c, id, "goal", Workflow{})
		if e != nil {
			t.Fatal(e)
		}
		return ws, ctx, stop
	}
	w, ctx, stop := start("one")
	defer stop()
	if e := w.run.control("input", "改用模板"); e != nil {
		t.Fatal(e)
	}
	if len(w.run.drain()) != 1 || len(w.run.drain()) != 0 {
		t.Fatal("input duplicated")
	}
	w.emit("tool_call", aiToolStep{ID: "a", Tool: "device_action"})
	if e := w.run.control("pause", ""); e != nil || ctx.Err() == nil {
		t.Fatal("pause ignored", e)
	}
	w.emit("error", gin.H{"error": "paused"})
	snap, e := readSnapshot(tx, plugin, "one")
	if e != nil || snap.Status != "paused" || !snap.Steps[0].Unknown || len(snap.Instructions) != 1 {
		t.Fatal(snap, e)
	}
	if w.run.control("input", "unexpected") == nil {
		t.Fatal("terminal accepted input")
	}
	var count int64
	tx.Table("ai_assist_events").Where("plugin_id=?", plugin).Count(&count)
	if count != int64(snap.Sequence) {
		t.Fatal(count, snap.Sequence)
	}
	// A fresh HTTP client can discover the task and replay only later events.
	app := server{db: tx}
	router := gin.New()
	router.GET("/:id/tasks", app.listAssistTasks)
	router.GET("/:id/tasks/:task/events", app.taskEvents)
	router.POST("/:id/tasks/:task/resume", app.assistWorkflowWithAI)
	for _, path := range []string{"/tasks", "/tasks/one/events?after=1"} {
		rr := httptest.NewRecorder()
		router.ServeHTTP(rr, httptest.NewRequest("GET", "/"+plugin+path, nil))
		if rr.Code != 200 || !strings.Contains(rr.Body.String(), "paused") {
			t.Fatal(rr.Code, rr.Body.String())
		}
		if path != "/tasks" && strings.Contains(rr.Body.String(), `"Seq":1,`) {
			t.Fatal("duplicate event")
		}
	}
	model := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		var input struct{ Messages []aiChatMessage }
		if json.NewDecoder(req.Body).Decode(&input) != nil || !strings.Contains(string(encoded(input.Messages)), "结果未知") {
			t.Error("missing uncertainty in recovery")
		}
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{"choices":[{"message":{"content":"已核对"}}]}`)
	}))
	defer model.Close()
	if err := tx.Exec("INSERT INTO ai_configs(id,name,base_url,model) VALUES(?,'test',?,'test')", plugin, model.URL).Error; err != nil {
		t.Fatal(err)
	}
	resume := func(id string, confirmed bool, rev int) int {
		body := encoded(gin.H{"stream": true, "configId": plugin, "instruction": "继续", "taskId": id, "revision": rev, "confirmed": confirmed})
		rr := httptest.NewRecorder()
		router.ServeHTTP(rr, httptest.NewRequest("POST", "/"+plugin+"/tasks/one/resume", bytes.NewReader(body)))
		if rr.Code == 200 && !strings.Contains(rr.Body.String(), "event: done") {
			t.Fatal(rr.Body.String())
		}
		return rr.Code
	}
	if resume("bad", false, 1) != 400 || resume("stale", true, 2) != 409 || resume("resumed", true, 1) != 200 || resume("duplicate", true, 1) != 409 {
		t.Fatal("resume guard")
	}
	canceled, cctx, finish := start("cancel")
	defer finish()
	if err := canceled.run.control("cancel", ""); err != nil || cctx.Err() == nil {
		t.Fatal("cancel ignored", err)
	}
	canceled.emit("error", gin.H{"error": "cancel"})
	if canceled.run.snap.Status != "canceled" {
		t.Fatal(canceled.run.snap.Status)
	}
	lost, _, disconnect := start("abrupt")
	lost.emit("tool_call", aiToolStep{Tool: "device_action", Label: "click"})
	disconnect()
	if err := recoverInterrupted(tx); err != nil {
		t.Fatal(err)
	}
	restored, err := readCheckpoint(tx, plugin, "abrupt")
	if err != nil || restored.Status != "interrupted" || len(restored.Steps) != 1 || !restored.Steps[0].Unknown {
		t.Fatal(restored, err)
	}
	w, ctx, cleanup := start("two")
	defer cleanup()
	if e := tx.Exec("DELETE FROM ai_assist_tasks WHERE plugin_id=? AND id='two'", plugin).Error; e != nil {
		t.Fatal(e)
	}
	w.emit("tool_call", aiToolStep{Tool: "device_action"})
	if ctx.Err() == nil {
		t.Fatal("failed checkpoint allowed dispatch")
	}
}

func TestAgentReadBarrier(t *testing.T) {
	started := make(chan struct{}, 2)
	release := make(chan struct{})
	e := agentExecutor{reg: toolRegistry{"get_recent_runs": {parallel: true, timeout: time.Second}}, cb: aiAssistCallbacks{FetchRecentRuns: func(ctx context.Context, n int) aiToolOutput {
		started <- struct{}{}
		select {
		case <-ctx.Done():
			return toolAnswer("", ctx.Err())
		case <-release:
			return toolAnswer(fmt.Sprint(n), nil)
		}
	}}}
	var calls []aiWireToolCall
	for i, name := range []string{"get_recent_runs", "get_recent_runs", "device_action", "get_recent_runs"} {
		calls = append(calls, aiWireToolCall{Function: aiWireToolFunction{Name: name, Arguments: fmt.Sprintf(`{"limit":%d}`, i+1)}})
	}
	done := make(chan []aiToolOutput, 1)
	go func() { done <- e.reads(t.Context(), calls, 4) }()
	for i := 0; i < 2; i++ {
		select {
		case <-started:
		case <-time.After(time.Second):
			t.Fatal("not concurrent")
		}
	}
	close(release)
	out := <-done
	if len(out) != 2 || out[0].Summary != "1" || out[1].Summary != "2" {
		t.Fatal(out)
	}
	if e.execute(t.Context(), aiToolCall{Tool: "device_action"}).OK {
		t.Fatal("unregistered action executed")
	}
}

func TestJournalRemovesCredentials(t *testing.T) {
	b, err := safeJournalJSON(gin.H{"apiKey": "abcd", "nested": []string{"Bearer abc.def", "token sk-1234567890123456"}})
	if err != nil || !json.Valid(b) || strings.Contains(string(b), "abc") || strings.Contains(string(b), "123456") {
		t.Fatal(string(b), err)
	}
}

func TestCancelDuringCheckpoint(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	host := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		call := aiWireToolCall{ID: "run", Type: "function", Function: aiWireToolFunction{Name: "device_action", Arguments: string(encoded(gin.H{"action": "click", "x": 20, "y": 30}))}}
		w.Write(encoded(gin.H{"choices": []any{gin.H{"message": gin.H{"tool_calls": []any{call}}}}}))
	}))
	defer host.Close()
	d := &aiAssistDeviceContext{AllowControl: true, SupportsControl: true, ExecuteTool: func(context.Context, aiToolCall) aiToolOutput {
		t.Fatal("canceled action was dispatched")
		return aiToolOutput{}
	}}
	_, err := runWorkflowAssistAgent(ctx, AIConfig{BaseURL: host.URL}, Workflow{}, nil, nil, []aiAssistHistoryItem{{Role: "user", Content: "测试"}}, "", d, aiAssistCallbacks{OnToolCall: func(aiToolStep) { cancel() }})
	if !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
}

func TestSwipeChecksActualPage(t *testing.T) {
	for _, moving := range []bool{true, false} {
		n := 0
		e := agentExecutor{reg: toolRegistry{"capture_widgets": {timeout: time.Second}}, deviceCtx: &aiAssistDeviceContext{
			ExecuteTool: func(ctx context.Context, c aiToolCall) aiToolOutput {
				if moving {
					n++
				}
				return toolAnswer(fmt.Sprintf("view %d", n), nil)
			},
		}}
		var g assistGuard
		call := aiToolCall{Tool: "device_action", Action: "swipe"}
		for i := 0; i < 12; i++ {
			if g.before(t.Context(), call.Tool, "{}") != nil {
				break
			}
			g.record(toolAnswer("ok", nil))
			g.checkSwipe(t.Context(), &e, call)
		}
		if g.stuck == moving {
			t.Fatal("wrong swipe decision", moving)
		}
	}
}

func TestAgentDistinctFailuresAllowRecovery(t *testing.T) {
	var g assistGuard
	for i := 0; i < 8; i++ {
		if err := g.before(t.Context(), "capture_widgets", "{}"); err != nil {
			t.Fatal(err)
		}
		g.record(aiToolOutput{OK: false, TextForLLM: fmt.Sprintf("failure %d", i)})
	}
	if err := g.before(t.Context(), "capture_screen", "{}"); err != nil {
		t.Fatal(err)
	}
}
