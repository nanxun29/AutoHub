package main

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
)

func TestJobAgentSteeringAndObservation(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 6*time.Second)
	defer cancel()
	srv := &server{}
	turn := newJobTurn(srv, "p/chat")
	defer turn.finish()
	started, release, waiting := make(chan struct{}), make(chan struct{}), make(chan struct{})
	var calls, launches atomic.Int32
	host := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		w.Header().Set("Content-Type", "application/json")
		n := calls.Add(1)
		name := ""
		switch n {
		case 1:
			name = "run_draft_debug"
		case 2:
			name = "wait_jobs"
			close(waiting)
		case 3:
			if !strings.Contains(string(raw), "现在看屏幕") {
				t.Error("missing user input")
			}
			name = "capture_widgets"
		case 4:
			if !strings.Contains(string(raw), "当前在登录页") {
				t.Error("missing observation")
			}
			close(release)
			name = "wait_jobs"
		case 5:
			if !strings.Contains(string(raw), "完成测试流程") {
				t.Error("missing final event")
			}
		default:
			t.Error("unexpected model call")
		}
		m := gin.H{"content": "已收到结果"}
		if name != "" {
			m = gin.H{"tool_calls": []any{aiWireToolCall{ID: randomID(), Type: "function", Function: aiWireToolFunction{Name: name, Arguments: "{}"}}}}
		}
		w.Write(encoded(gin.H{"choices": []any{gin.H{"message": m}}}))
	}))
	defer host.Close()
	d := &aiAssistDeviceContext{DeviceID: "phone", AllowControl: true, SupportsControl: true, ExecuteTool: func(ctx context.Context, c aiToolCall) aiToolOutput {
		if ctx.Value(observeKey{}) != turn || c.Tool != "capture_widgets" {
			t.Error("invalid observation")
		}
		return toolAnswer("当前在登录页", nil)
	}}
	cb := aiAssistCallbacks{Workspace: &assistWorkspace{srv: srv, turn: turn, emit: func(string, any) {}}, RunDraftDebug: func(bg context.Context, _ Workflow, _ []WorkflowImage, _ []WorkflowModel, _, _ string, _ int) aiToolOutput {
		launches.Add(1)
		close(started)
		select {
		case <-ctx.Done():
			return toolAnswer("", ctx.Err())
		case <-release:
			return toolAnswer("完成测试流程", nil)
		}
	}}
	go func() {
		select {
		case <-started:
		case <-ctx.Done():
			return
		}
		select {
		case <-waiting:
			turn.steer("现在看屏幕")
		case <-ctx.Done():
		}
	}()
	_, err := runWorkflowAssistAgent(ctx, AIConfig{BaseURL: host.URL}, Workflow{}, nil, nil, []aiAssistHistoryItem{{Role: "user", Content: "试跑"}}, "", d, cb)
	if err != nil || calls.Load() != 5 || launches.Load() != 1 {
		t.Fatalf("%v calls %d launches %d", err, calls.Load(), launches.Load())
	}
}

func TestJobAutoAndStopIsolation(t *testing.T) {
	s := &server{}
	turn := newJobTurn(s, "key")
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	var calls atomic.Int32
	v := jobView{Tool: "sandbox_exec"}
	out := turn.launch(ctx, v, time.Second, time.Second, "", func(context.Context) aiToolOutput { return toolAnswer("fast", nil) })
	if out.Summary != "fast" || len(s.jobs.list("key")) != 0 {
		t.Fatal(out)
	}
	out = turn.launch(ctx, v, time.Second, time.Millisecond, "", func(bg context.Context) aiToolOutput { calls.Add(1); <-bg.Done(); return toolAnswer("", bg.Err()) })
	cancel()
	turn.finish()
	j := s.jobs.find("key", s.jobs.list("key")[0].ID)
	if !out.OK || j == nil || s.jobs.find("other", j.view.ID) != nil {
		t.Fatal(out)
	}
	select {
	case <-j.done:
		t.Fatal("generation canceled job")
	case <-time.After(20 * time.Millisecond):
	}
	if err := j.control("cancel"); err != nil {
		t.Fatal(err)
	}
	<-j.done
	if calls.Load() != 1 || j.view.Status != "canceled" {
		t.Fatal(j.view)
	}
}
func TestJobMonitorControls(t *testing.T) {
	s := &server{}
	turn := newJobTurn(s, "key")
	v := jobView{ID: "job", Device: "a", RunID: "r", Tool: "run_draft_debug", Status: "running"}
	j := &agentJob{view: v, owner: turn, stall: 30 * time.Second}
	if err := s.jobs.add(j); err != nil {
		t.Fatal(err)
	}
	if s.jobs.add(&agentJob{view: v, owner: turn}) == nil {
		t.Fatal("duplicate device")
	}
	s.debug.connect("a", nil)
	s.debug.peers["a"].state = &debugState{Run: "other", Token: "old"}
	if j.control("pause") == nil {
		t.Fatal("allowed unrelated run")
	}
	st := debugState{Run: "r", Stage: "login", Token: "nonce"}
	s.debug.peers["a"].state = &st
	if err := j.control("pause"); err != nil {
		t.Fatal(err)
	}
	if cmd := s.debug.take("a", nil); cmd == nil || cmd.Token != "nonce" {
		t.Fatal(cmd)
	}
	st.Paused = true
	if err := j.control("resume"); err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	r := Run{Status: "running"}
	j.update(r, st, nil, nil, 0, now)
	j.update(r, st, nil, nil, 0, now.Add(time.Minute))
	if len(turn.pending) != 0 {
		t.Fatal("paused task emitted alert")
	}
	st.Paused = false
	for i := range 8 {
		st.Stage = randomID()
		j.update(r, st, []RunEvent{{Message: "重试", Sequence: i + 1}}, []byte{1}, int64(i+1), now.Add(time.Minute))
	}
	if len(turn.pending) != 1 || len(j.frames) != 5 {
		t.Fatal(turn.pending, j.frames)
	}
	j.update(r, st, nil, nil, 0, now.Add(2*time.Minute))
	if len(turn.pending) != 2 {
		t.Fatal("no stall event")
	}
}

func TestJobSessionInputAndScope(t *testing.T) {
	s := &server{}
	key := sessionRunKey("p", "chat")
	turn := newJobTurn(s, key)
	r := &activeSessionRun{key: key, scopeID: "p", sessionID: "chat", assistantID: "current", turn: turn}
	if !aiSessions.register(r) {
		t.Fatal("register")
	}
	defer aiSessions.removeIfSame(r)
	h := gin.New()
	h.POST("/:id/:sessionId/input", s.steerSession)
	h.GET("/:id/:sessionId/jobs/:job", s.sessionJobs)
	request := func(path, body string) int {
		w := httptest.NewRecorder()
		method := "GET"
		if body != "" {
			method = "POST"
		}
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		h.ServeHTTP(w, req)
		return w.Code
	}
	if request("/p/chat/input", `{"text":"hello","assistantId":"old"}`) != 409 || turn.hasInput() {
		t.Fatal("stale assistant accepted")
	}
	body := `{"text":"hello","assistantId":"current"}`
	if request("/p/chat/input", body) != 204 || !turn.hasInput() || len(r.baseMessages) != 1 || r.events[0].Event != "steer" {
		t.Fatal("input lost")
	}
	turn.finish()
	if request("/p/chat/input", body) != 409 {
		t.Fatal("input after finish")
	}
	j := &agentJob{owner: turn, view: jobView{ID: "j"}}
	if err := s.jobs.add(j); err != nil {
		t.Fatal(err)
	}
	if request("/p/chat/jobs/j", "") != 200 || request("/p/another/jobs/j", "") != 404 {
		t.Fatal("bad session boundary")
	}
}

func TestJobStaleImportAndUnconfirmed(t *testing.T) {
	turn := newJobTurn(&server{}, "p/chat")
	e := agentExecutor{cb: aiAssistCallbacks{Workspace: &assistWorkspace{turn: turn}}}
	pending := &preparedImport{base: fingerprint(encoded(e.graph))}
	e.graph.Manifest.Name = "new draft"
	if out := e.commitImport(t.Context(), pending); out.OK || e.graph.Manifest.Name != "new draft" {
		t.Fatal("overwrote new draft")
	}
	j := &agentJob{owner: turn, prepared: func(ctx context.Context, live *agentExecutor) aiToolOutput { return live.commitImport(ctx, pending) }}
	turn.pending = []jobNotice{{job: j, final: true}}
	turn.finish()
	if j.prepared != nil || j.view.Status != "canceled" {
		t.Fatal("stale import")
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	j = &agentJob{owner: turn, cancel: cancel, done: make(chan struct{})}
	j.run(ctx, func(context.Context) aiToolOutput { j.outcome = "unconfirmed"; return toolAnswer("", ctx.Err()) })
	if j.view.Status != "unconfirmed" {
		t.Fatal("stop reported as confirmed")
	}
}

func TestJobPreviewLease(t *testing.T) {
	s := &server{}
	j := &agentJob{owner: newJobTurn(s, "test")}
	peer := &interactivePeer{}
	s.interactive.peers = map[string]*interactivePeer{"a": peer}
	j.frame("a", true)
	if peer.preview == nil || peer.preview.id != j.previewID {
		t.Fatal("missing lease")
	}
	j.releasePreview("a")
	if peer.preview != nil {
		t.Fatal("leak")
	}
	browser := &preview{id: "other", expires: time.Now().Add(time.Minute), latest: frameInfo{at: time.Now()}, image: []byte{1}}
	peer.preview = browser
	b, _ := j.frame("a", true)
	j.releasePreview("a")
	if len(b) != 1 || peer.preview != browser {
		t.Fatal("disrupted user preview")
	}
}

func TestJobFinalScreenVerification(t *testing.T) {
	j := &agentJob{}
	if _, msg := j.evaluate(nil, nil); !strings.Contains(msg, "未验证") {
		t.Fatal(msg)
	}
	j.want = "领取成功"
	if ok, _ := j.evaluate(nil, context.DeadlineExceeded); ok {
		t.Fatal("missing OCR")
	}
	data := &ocrSnapshotData{Items: []ocrCandidate{{Text: "登录"}}}
	if ok, _ := j.evaluate(data, nil); ok {
		t.Fatal("accepted login screen")
	}
	data.Items[0].Text = "今日领取成功"
	if ok, _ := j.evaluate(data, nil); !ok {
		t.Fatal("expected target")
	}
}
