package main

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
)

func TestAISessionHubReplayAndMultiSubscriber(t *testing.T) {
	hub := newAISessionHub()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	userMsg, _ := json.Marshal(map[string]any{"id": "u1", "role": "user", "content": "帮我排查问题"})
	run := &activeSessionRun{
		key:          sessionRunKey(globalAIScopeID, "sess-1"),
		scopeID:      globalAIScopeID,
		sessionID:    "sess-1",
		assistantID:  "a1",
		ctx:          ctx,
		cancel:       cancel,
		subs:         map[chan sessionSSEEvent]struct{}{},
		baseMessages: []json.RawMessage{userMsg},
		assistant: sessionAssistantMsg{
			ID:        "a1",
			Role:      "assistant",
			Parts:     []sessionChatPart{},
			CreatedAt: time.Now().UnixMilli(),
		},
		toolStarts: map[string]time.Time{},
	}
	if !hub.register(run) {
		t.Fatal("failed to register run")
	}
	if hub.register(run) {
		t.Fatal("duplicate register should fail while running")
	}
	if !hub.isRunning(globalAIScopeID, "sess-1") {
		t.Fatal("expected run to be marked running")
	}

	// Client 1 subscribes from the beginning
	replay1, ch1, done1 := run.subscribe(0)
	if done1 || len(replay1) != 0 || ch1 == nil {
		t.Fatalf("unexpected initial subscribe state: done=%v replay=%d", done1, len(replay1))
	}

	run.emit("tasks", gin.H{"tasks": []string{"步骤一", "步骤二"}, "completed": []int{}})
	run.emit("delta", gin.H{"text": "正在排查"})
	run.emit("tool_call", aiToolStep{ID: "tc1", Tool: "shell_exec", Label: "执行 Shell"})

	// Client 1 disconnects (simulating tab close) — must NOT cancel the run!
	run.unsubscribe(ch1)
	if ctx.Err() != nil {
		t.Fatal("unsubscribing a client must not cancel the server-side run")
	}

	// Background run continues emitting
	run.emit("tool_result", aiToolStep{ID: "tc1", Tool: "shell_exec", Label: "执行 Shell", OK: true, Summary: "ok"})
	run.emit("delta", gin.H{"text": "，已定位。"})

	// Client 2 (another device / refreshed tab) reads liveState and subscribes from lastSeq
	msgsRaw, _, lastSeq, running, assistantID, tasks, _, _, _, _ := run.liveState()
	if !running || assistantID != "a1" || lastSeq != 5 || len(tasks) != 2 {
		t.Fatalf("unexpected liveState: running=%v assistantID=%s lastSeq=%d tasks=%v", running, assistantID, lastSeq, tasks)
	}
	var parsedMsgs []map[string]any
	if err := json.Unmarshal(msgsRaw, &parsedMsgs); err != nil || len(parsedMsgs) != 2 {
		t.Fatalf("expected 2 messages in liveState, got err=%v len=%d", err, len(parsedMsgs))
	}

	// Client 3 reconnects with afterSeq=2 and gets replay of seq 3,4,5
	replay3, ch3, done3 := run.subscribe(2)
	if done3 || len(replay3) != 3 || replay3[0].Seq != 3 || replay3[2].Seq != 5 {
		t.Fatalf("unexpected replay for afterSeq=2: done=%v len=%d", done3, len(replay3))
	}
	defer run.unsubscribe(ch3)

	run.finishDone(aiAssistResult{
		Reply: "正在排查，已定位。",
		Model: "test-model",
		ToolSteps: []aiToolStep{
			{ID: "tc1", Tool: "shell_exec", Label: "执行 Shell", OK: true, Summary: "ok"},
		},
	})

	select {
	case ev := <-ch3:
		if run.assistant.TurnMs == nil || len(run.assistant.Parts) != 3 {
			t.Fatal("missing duration or lost process parts")
		}
		if ev.Event != "done" {
			t.Fatalf("expected done event, got %s", ev.Event)
		}
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for done event")
	}
	if hub.isRunning(globalAIScopeID, "sess-1") {
		t.Fatal("expected run to no longer be running after finishDone")
	}
}

func TestAISessionHubStopFinalizesRunningTools(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	run := &activeSessionRun{
		key:         sessionRunKey("demo", "sess-stop"),
		scopeID:     "demo",
		sessionID:   "sess-stop",
		assistantID: "a2",
		ctx:         ctx,
		cancel:      cancel,
		subs:        map[chan sessionSSEEvent]struct{}{},
		assistant: sessionAssistantMsg{
			ID:        "a2",
			Role:      "assistant",
			Parts:     []sessionChatPart{},
			CreatedAt: time.Now().UnixMilli(),
		},
		toolStarts: map[string]time.Time{},
	}

	_, ch, _ := run.subscribe(0)
	defer run.unsubscribe(ch)

	run.emit("tool_call", aiToolStep{ID: "tc-run", Tool: "capture_screen", Label: "截屏"})
	<-ch // consume tool_call

	run.stop()
	if ctx.Err() == nil {
		t.Fatal("expected run.stop() to cancel context")
	}
	run.finishError(context.Canceled)
	if run.assistant.TurnMs != nil {
		t.Fatal("stopped turn marked complete")
	}

	select {
	case ev := <-ch:
		if ev.Event != "stopped" {
			t.Fatalf("expected stopped event, got %s", ev.Event)
		}
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for stopped event")
	}
	if len(run.assistant.ToolSteps) != 1 || run.assistant.ToolSteps[0].Status != "done" || run.assistant.ToolSteps[0].Summary != "已手动停止" {
		t.Fatalf("expected running tool step finalized as stopped, got %+v", run.assistant.ToolSteps)
	}
}
