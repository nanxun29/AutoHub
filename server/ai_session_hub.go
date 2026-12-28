package main

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

type sessionSSEEvent struct {
	Seq   int
	Event string
	Data  any
}

type sessionToolStep struct {
	ID          string `json:"id"`
	Tool        string `json:"tool"`
	Label       string `json:"label"`
	Status      string `json:"status"`
	OK          *bool  `json:"ok,omitempty"`
	Summary     string `json:"summary,omitempty"`
	ImageBase64 string `json:"imageBase64,omitempty"`
	StartedAt   int64  `json:"startedAt,omitempty"`
	DurationMs  *int64 `json:"durationMs,omitempty"`
}

type sessionChatPart struct {
	Type string           `json:"type"`
	Text string           `json:"text,omitempty"`
	Step *sessionToolStep `json:"step,omitempty"`
}

type sessionChatProposal struct {
	Summary         string    `json:"summary"`
	Workflow        *Workflow `json:"workflow,omitempty"`
	Valid           bool      `json:"valid"`
	ValidationError string    `json:"validationError,omitempty"`
	Repaired        bool      `json:"repaired,omitempty"`
	Applied         bool      `json:"applied,omitempty"`
	LiveSynced      bool      `json:"liveSynced,omitempty"`
}

type sessionAssistantMsg struct {
	ID          string               `json:"id"`
	Role        string               `json:"role"`
	Content     string               `json:"content"`
	Parts       []sessionChatPart    `json:"parts,omitempty"`
	Reasoning   string               `json:"reasoning,omitempty"`
	ReasoningMs *int64               `json:"reasoningMs,omitempty"`
	Model       string               `json:"model,omitempty"`
	ToolSteps   []sessionToolStep    `json:"toolSteps,omitempty"`
	Proposal    *sessionChatProposal `json:"proposal,omitempty"`
	Question    *aiUserQuestion      `json:"question,omitempty"`
	CreatedAt   int64                `json:"createdAt"`
}

type activeSessionRun struct {
	key         string
	scopeID     string
	sessionID   string
	assistantID string
	taskID      string
	titleHint   string
	compact     *JSON
	db          *gorm.DB

	ctx    context.Context
	cancel context.CancelFunc

	mu             sync.Mutex
	done           bool
	stopped        bool
	deleted        bool
	receivedAny    bool
	seq            int
	revision       int64
	events         []sessionSSEEvent
	subs           map[chan sessionSSEEvent]struct{}
	baseMessages   []json.RawMessage
	assistant      sessionAssistantMsg
	tasks          []string
	completed      []int
	stage          string
	progress       *contextUsage
	retries        int
	toolStarts     map[string]time.Time
	reasoningStart *time.Time
	reasoningMs    int64
	lastPersistAt  time.Time
}

type aiSessionHub struct {
	mu   sync.RWMutex
	runs map[string]*activeSessionRun
}

func newAISessionHub() *aiSessionHub {
	return &aiSessionHub{runs: map[string]*activeSessionRun{}}
}

var aiSessions = newAISessionHub()

func sessionRunKey(scopeID, sessionID string) string {
	return scopeID + "/" + sessionID
}

func (h *aiSessionHub) get(scopeID, sessionID string) *activeSessionRun {
	h.mu.RLock()
	defer h.mu.RUnlock()
	return h.runs[sessionRunKey(scopeID, sessionID)]
}

func (h *aiSessionHub) isRunning(scopeID, sessionID string) bool {
	r := h.get(scopeID, sessionID)
	if r == nil {
		return false
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	return !r.done
}

func (h *aiSessionHub) register(r *activeSessionRun) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	if existing, ok := h.runs[r.key]; ok {
		existing.mu.Lock()
		running := !existing.done
		existing.mu.Unlock()
		if running {
			return false
		}
	}
	h.runs[r.key] = r
	return true
}

func (h *aiSessionHub) removeIfSame(r *activeSessionRun) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.runs[r.key] == r {
		delete(h.runs, r.key)
	}
}

func (r *activeSessionRun) appendTextLocked(chunk string) {
	if chunk == "" {
		return
	}
	r.assistant.Content += chunk
	if n := len(r.assistant.Parts); n > 0 && r.assistant.Parts[n-1].Type == "text" {
		r.assistant.Parts[n-1].Text += chunk
		return
	}
	r.assistant.Parts = append(r.assistant.Parts, sessionChatPart{Type: "text", Text: chunk})
}

func (r *activeSessionRun) finishReasoningLocked() {
	if r.reasoningStart == nil {
		return
	}
	r.reasoningMs += time.Since(*r.reasoningStart).Milliseconds()
	r.reasoningStart = nil
	ms := r.reasoningMs
	r.assistant.ReasoningMs = &ms
}

func (r *activeSessionRun) finalizeRunningStepsLocked(reason string) {
	f := false
	for i := range r.assistant.ToolSteps {
		if r.assistant.ToolSteps[i].Status == "running" {
			r.assistant.ToolSteps[i].Status = "done"
			r.assistant.ToolSteps[i].OK = &f
			if r.assistant.ToolSteps[i].Summary == "" {
				r.assistant.ToolSteps[i].Summary = reason
			}
		}
	}
	for i := range r.assistant.Parts {
		if r.assistant.Parts[i].Type == "tool" && r.assistant.Parts[i].Step != nil && r.assistant.Parts[i].Step.Status == "running" {
			r.assistant.Parts[i].Step.Status = "done"
			r.assistant.Parts[i].Step.OK = &f
			if r.assistant.Parts[i].Step.Summary == "" {
				r.assistant.Parts[i].Step.Summary = reason
			}
		}
	}
}

func (r *activeSessionRun) buildMessagesJSONLocked(includeAssistant bool) json.RawMessage {
	list := make([]json.RawMessage, 0, len(r.baseMessages)+1)
	list = append(list, r.baseMessages...)
	if includeAssistant {
		clean := r.assistant
		if len(clean.ToolSteps) > 0 {
			steps := make([]sessionToolStep, len(clean.ToolSteps))
			for i, s := range clean.ToolSteps {
				s.ImageBase64 = ""
				steps[i] = s
			}
			clean.ToolSteps = steps
		}
		if len(clean.Parts) > 0 {
			parts := make([]sessionChatPart, len(clean.Parts))
			for i, p := range clean.Parts {
				if p.Type == "tool" && p.Step != nil {
					cp := *p.Step
					cp.ImageBase64 = ""
					p.Step = &cp
				}
				parts[i] = p
			}
			clean.Parts = parts
		}
		raw, err := json.Marshal(clean)
		if err == nil {
			list = append(list, raw)
		}
	}
	raw, err := json.Marshal(list)
	if err != nil {
		return json.RawMessage("[]")
	}
	return raw
}

func (r *activeSessionRun) persistLocked(includeAssistant bool) int64 {
	if r.db == nil || r.deleted {
		return r.revision
	}
	rawMsgs := r.buildMessagesJSONLocked(includeAssistant)
	sanitized, err := sanitizeAIChatSessionMessages(rawMsgs)
	if err != nil {
		sanitized = rawMsgs
	}
	now := time.Now()
	var existing AIChatThread
	err = r.db.Select("id", "title", "revision").Where("id = ? AND scope_id = ?", r.sessionID, r.scopeID).First(&existing).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		title := trimTitleRunes(r.titleHint, 48)
		if title == "" || title == defaultAIThreadTitle {
			title = deriveAIThreadTitle(sanitized)
		}
		rec := AIChatThread{
			ID:        r.sessionID,
			ScopeID:   r.scopeID,
			Title:     title,
			Messages:  sanitized,
			Compact:   r.compact,
			Revision:  1,
			CreatedAt: now,
			UpdatedAt: now,
		}
		if createErr := r.db.Create(&rec).Error; createErr == nil {
			r.revision = 1
			r.lastPersistAt = now
		}
		return r.revision
	}
	if err != nil {
		return r.revision
	}
	nextRev := existing.Revision + 1
	updates := map[string]any{
		"messages":   sanitized,
		"revision":   nextRev,
		"updated_at": now,
	}
	if r.compact != nil {
		updates["compact"] = r.compact
	}
	if strings.TrimSpace(existing.Title) == "" || existing.Title == defaultAIThreadTitle {
		if derived := deriveAIThreadTitle(sanitized); derived != "" && derived != defaultAIThreadTitle {
			updates["title"] = derived
		}
	}
	if updErr := r.db.Model(&AIChatThread{}).Where("id = ? AND scope_id = ?", r.sessionID, r.scopeID).Updates(updates).Error; updErr == nil {
		r.revision = nextRev
		r.lastPersistAt = now
	}
	return r.revision
}

func (r *activeSessionRun) broadcastLocked(event string, data any) sessionSSEEvent {
	r.seq++
	ev := sessionSSEEvent{Seq: r.seq, Event: event, Data: data}
	r.events = append(r.events, ev)
	// Keep bounded buffer in memory (copy tail to release old backing array)
	if len(r.events) > 4000 {
		tail := make([]sessionSSEEvent, 3000)
		copy(tail, r.events[len(r.events)-3000:])
		r.events = tail
	}
	terminal := event == "done" || event == "error" || event == "stopped"
	for ch := range r.subs {
		select {
		case ch <- ev:
		default:
			if terminal {
				// Evict one stale buffered event so terminal event is never dropped for slow consumers.
				select {
				case <-ch:
				default:
				}
				select {
				case ch <- ev:
				default:
				}
			}
		}
	}
	return ev
}

func (r *activeSessionRun) emit(event string, payload any) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.done {
		return
	}
	shouldPersist := false
	switch event {
	case "context":
		if u, ok := payload.(contextUsage); ok {
			cp := u
			r.progress = &cp
		}
	case "retry":
		r.retries++
	case "tasks":
		if m, ok := payload.(gin.H); ok {
			if t, ok := m["tasks"].([]string); ok {
				r.tasks = append([]string(nil), t...)
			}
			if c, ok := m["completed"].([]int); ok {
				r.completed = append([]int(nil), c...)
			}
		}
	case "status":
		if m, ok := payload.(map[string]any); ok {
			r.stage, _ = m["stage"].(string)
		}
	case "reasoning":
		if r.reasoningStart == nil {
			now := time.Now()
			r.reasoningStart = &now
		}
		if m, ok := payload.(gin.H); ok {
			if text, ok := m["text"].(string); ok && text != "" {
				r.receivedAny = true
				r.assistant.Reasoning += text
			}
		}
	case "delta":
		r.finishReasoningLocked()
		r.stage = ""
		if m, ok := payload.(gin.H); ok {
			if text, ok := m["text"].(string); ok && text != "" {
				r.receivedAny = true
				r.appendTextLocked(text)
			}
		}
		if time.Since(r.lastPersistAt) >= 2*time.Second {
			shouldPersist = true
		}
	case "tool_call":
		r.finishReasoningLocked()
		r.stage = ""
		if step, ok := payload.(aiToolStep); ok && step.ID != "" {
			r.receivedAny = true
			now := time.Now()
			r.toolStarts[step.ID] = now
			startedAt := step.StartedAt
			if startedAt <= 0 {
				startedAt = now.UnixMilli()
			}
			st := sessionToolStep{
				ID:        step.ID,
				Tool:      step.Tool,
				Label:     step.Label,
				Status:    "running",
				StartedAt: startedAt,
			}
			if st.Label == "" {
				st.Label = st.Tool
			}
			r.assistant.ToolSteps = append(r.assistant.ToolSteps, st)
			stCopy := st
			r.assistant.Parts = append(r.assistant.Parts, sessionChatPart{Type: "tool", Step: &stCopy})
		}
	case "tool_result":
		r.finishReasoningLocked()
		if step, ok := payload.(aiToolStep); ok && step.ID != "" {
			r.receivedAny = true
			var durPtr *int64
			if started, exists := r.toolStarts[step.ID]; exists {
				ms := time.Since(started).Milliseconds()
				durPtr = &ms
				delete(r.toolStarts, step.ID)
			}
			okVal := step.OK
			patch := func(s *sessionToolStep) {
				s.Status = "done"
				s.OK = &okVal
				s.Summary = step.Summary
				s.ImageBase64 = step.ImageBase64
				if durPtr != nil {
					s.DurationMs = durPtr
				}
			}
			for i := range r.assistant.ToolSteps {
				if r.assistant.ToolSteps[i].ID == step.ID {
					patch(&r.assistant.ToolSteps[i])
				}
			}
			for i := range r.assistant.Parts {
				if r.assistant.Parts[i].Type == "tool" && r.assistant.Parts[i].Step != nil && r.assistant.Parts[i].Step.ID == step.ID {
					patch(r.assistant.Parts[i].Step)
				}
			}
			shouldPersist = true
		}
	case "workflow_update":
		r.finishReasoningLocked()
		if m, ok := payload.(gin.H); ok {
			r.receivedAny = true
			var wfCopy *Workflow
			if wf, ok := m["workflow"].(Workflow); ok {
				c := cloneWorkflow(wf)
				wfCopy = &c
			}
			summary, _ := m["summary"].(string)
			if summary == "" {
				summary = "已实时更新画布节点"
			}
			valid, _ := m["valid"].(bool)
			valErr, _ := m["validationError"].(string)
			r.assistant.Proposal = &sessionChatProposal{
				Summary:         summary,
				Workflow:        wfCopy,
				Valid:           valid,
				ValidationError: valErr,
			}
			shouldPersist = true
		}
	case "ask_user":
		r.finishReasoningLocked()
		if q, ok := payload.(aiUserQuestion); ok {
			r.receivedAny = true
			cp := q
			r.assistant.Question = &cp
			shouldPersist = true
		}
	}
	if shouldPersist {
		r.persistLocked(true)
	}
	r.broadcastLocked(event, payload)
}

func (r *activeSessionRun) finishDone(res aiAssistResult) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.done {
		return
	}
	r.finishReasoningLocked()
	replyText := strings.TrimSpace(res.Reply)
	if replyText == "" {
		replyText = strings.TrimSpace(res.Summary)
	}
	if replyText == "" {
		replyText = "已收到你的消息。"
	}
	finalTools := map[string]sessionToolStep{}
	for _, t := range res.ToolSteps {
		okVal := t.OK
		finalTools[t.ID] = sessionToolStep{
			ID:          t.ID,
			Tool:        t.Tool,
			Label:       t.Label,
			Status:      "done",
			OK:          &okVal,
			Summary:     t.Summary,
			ImageBase64: t.ImageBase64,
		}
	}
	nextParts := make([]sessionChatPart, 0, len(r.assistant.Parts)+1)
	for _, p := range r.assistant.Parts {
		if p.Type == "tool" && p.Step != nil {
			st := *p.Step
			st.Status = "done"
			if ft, ok := finalTools[st.ID]; ok {
				ft.DurationMs = st.DurationMs
				st = ft
			}
			nextParts = append(nextParts, sessionChatPart{Type: "tool", Step: &st})
		} else if trimmed := strings.TrimSpace(p.Text); trimmed != "" {
			nextParts = append(nextParts, sessionChatPart{Type: "text", Text: trimmed})
		}
	}
	if len(nextParts) == 0 {
		for _, t := range res.ToolSteps {
			st := finalTools[t.ID]
			nextParts = append(nextParts, sessionChatPart{Type: "tool", Step: &st})
		}
		if replyText != "" {
			nextParts = append(nextParts, sessionChatPart{Type: "text", Text: replyText})
		}
	} else if nextParts[len(nextParts)-1].Type == "tool" && replyText != "" {
		var textParts []string
		for _, p := range nextParts {
			if p.Type == "text" {
				textParts = append(textParts, p.Text)
			}
		}
		prefix := strings.Join(textParts, "\n\n")
		tail := replyText
		if prefix != "" && strings.HasPrefix(replyText, prefix) {
			tail = strings.TrimSpace(strings.TrimPrefix(replyText, prefix))
		}
		if tail != "" {
			nextParts = append(nextParts, sessionChatPart{Type: "text", Text: tail})
		}
	}

	r.assistant.Content = replyText
	r.assistant.Parts = nextParts
	if res.Reasoning != "" {
		r.assistant.Reasoning = res.Reasoning
	}
	if res.Model != "" {
		r.assistant.Model = res.Model
	}
	if len(res.ToolSteps) > 0 {
		ordered := make([]sessionToolStep, 0, len(res.ToolSteps))
		for _, t := range res.ToolSteps {
			st := finalTools[t.ID]
			for _, old := range r.assistant.ToolSteps {
				if old.ID == t.ID && old.DurationMs != nil {
					st.DurationMs = old.DurationMs
					break
				}
			}
			ordered = append(ordered, st)
		}
		r.assistant.ToolSteps = ordered
	}
	if res.Workflow != nil {
		wfCopy := cloneWorkflow(*res.Workflow)
		summary := strings.TrimSpace(res.Summary)
		if summary == "" {
			summary = "已生成工作流修改方案"
		}
		r.assistant.Proposal = &sessionChatProposal{
			Summary:         summary,
			Workflow:        &wfCopy,
			Valid:           res.Valid,
			ValidationError: res.ValidationError,
			Repaired:        res.Repaired,
		}
	}
	if res.Question != nil {
		cp := *res.Question
		r.assistant.Question = &cp
	}

	rev := r.persistLocked(true)
	r.done = true
	payload := gin.H{
		"reply":           res.Reply,
		"reasoning":       res.Reasoning,
		"summary":         res.Summary,
		"workflow":        res.Workflow,
		"valid":           res.Valid,
		"validationError": res.ValidationError,
		"repaired":        res.Repaired,
		"model":           res.Model,
		"toolSteps":       res.ToolSteps,
		"question":        res.Question,
		"sessionRevision": rev,
	}
	r.broadcastLocked("done", payload)
	r.closeSubscribersLocked()
}

func (r *activeSessionRun) finishError(err error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.done {
		return
	}
	r.finishReasoningLocked()
	isStopped := r.stopped || errors.Is(err, context.Canceled)
	includeAssistant := true
	if isStopped {
		if !r.receivedAny {
			includeAssistant = false
		} else {
			r.finalizeRunningStepsLocked("已手动停止")
		}
	} else {
		if r.receivedAny {
			r.finalizeRunningStepsLocked("执行中断")
		}
		errMsg := strings.TrimSpace(err.Error())
		if errMsg == "" {
			errMsg = "AI 生成失败"
		}
		if r.assistant.Content != "" {
			r.assistant.Content += "\n\n" + errMsg
		} else {
			r.assistant.Content = errMsg
		}
		r.assistant.Parts = append(r.assistant.Parts, sessionChatPart{Type: "text", Text: errMsg})
	}
	rev := r.persistLocked(includeAssistant)
	r.done = true
	if isStopped {
		r.broadcastLocked("stopped", gin.H{
			"stopped":         true,
			"receivedAny":     r.receivedAny,
			"sessionRevision": rev,
		})
	} else {
		r.broadcastLocked("error", gin.H{
			"error":           err.Error(),
			"sessionRevision": rev,
		})
	}
	r.closeSubscribersLocked()
}

func (r *activeSessionRun) markDeleted() {
	r.mu.Lock()
	r.deleted = true
	r.mu.Unlock()
}

func (r *activeSessionRun) stop() {
	r.mu.Lock()
	r.stopped = true
	cancel := r.cancel
	r.mu.Unlock()
	if cancel != nil {
		cancel()
	}
}

func (r *activeSessionRun) closeSubscribersLocked() {
	for ch := range r.subs {
		close(ch)
		delete(r.subs, ch)
	}
}

func (r *activeSessionRun) subscribe(afterSeq int) ([]sessionSSEEvent, chan sessionSSEEvent, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	replay := make([]sessionSSEEvent, 0, len(r.events))
	for _, ev := range r.events {
		if ev.Seq > afterSeq {
			replay = append(replay, ev)
		}
	}
	if r.done {
		return replay, nil, true
	}
	ch := make(chan sessionSSEEvent, 256)
	r.subs[ch] = struct{}{}
	return replay, ch, false
}

func (r *activeSessionRun) unsubscribe(ch chan sessionSSEEvent) {
	if ch == nil {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, ok := r.subs[ch]; ok {
		delete(r.subs, ch)
		close(ch)
	}
}

func (r *activeSessionRun) liveState() (json.RawMessage, int64, int, bool, string, []string, []int, string, *contextUsage, int) {
	r.mu.Lock()
	defer r.mu.Unlock()
	msgs := r.buildMessagesJSONLocked(!r.done || r.receivedAny || r.assistant.Content != "")
	tasks := append([]string(nil), r.tasks...)
	completed := append([]int(nil), r.completed...)
	var prog *contextUsage
	if r.progress != nil {
		cp := *r.progress
		prog = &cp
	}
	return msgs, r.revision, r.seq, !r.done, r.assistantID, tasks, completed, r.stage, prog, r.retries
}

func (s *server) startAISessionRun(c *gin.Context) {
	noStore(c)
	scopeID := strings.TrimSpace(c.Param("id"))
	sessionID := strings.TrimSpace(c.Param("sessionId"))
	if scopeID == "" || scopeID == "_unsaved" || sessionID == "" {
		fail(c, 400, "未保存的插件暂不支持服务端托管会话")
		return
	}
	if !s.ensureAIScopeExists(c, scopeID) {
		return
	}
	isGlobal := scopeID == globalAIScopeID

	var input struct {
		PluginIDs          []string              `json:"pluginIds"`
		GlobalSearch       bool                  `json:"globalSearch"`
		AttachmentID       string                `json:"attachmentID"`
		Revision           int64                 `json:"revision"`
		OriginalPNG        string                `json:"originalPNG"`
		TaskID             string                `json:"taskId"`
		ConfigID           string                `json:"configId"`
		Instruction        string                `json:"instruction"`
		Messages           []aiAssistHistoryItem `json:"messages"`
		ThreadMessages     []json.RawMessage     `json:"threadMessages"`
		AssistantID        string                `json:"assistantId"`
		Title              string                `json:"title"`
		Compact            *sessionSummary       `json:"compact"`
		Graph              Workflow              `json:"graph"`
		ImageBase64        string                `json:"imageBase64"`
		DeviceID           string                `json:"deviceId"`
		AllowDeviceControl bool                  `json:"allowDeviceControl"`
		AllowShell         bool                  `json:"allowShell"`
		AllowSandbox       bool                  `json:"allowSandbox"`
		Action             string                `json:"action"`
		EditTargets        []editTarget          `json:"editTargets"`
		SelectedNodeID     string                `json:"selectedNodeId"`
		ReadOnly           bool                  `json:"readOnly"`
	}
	if c.ShouldBindJSON(&input) != nil {
		fail(c, 400, "AI 会话启动请求格式无效")
		return
	}
	history, err := normalizeAssistHistory(input.Messages, input.Instruction)
	if report(c, err) {
		return
	}
	if len(input.EditTargets) > 0 && !withinEditScope(input.Graph, input.Graph, input.EditTargets) {
		fail(c, 400, "锁定节点不存在或过多，请重新选择")
		return
	}
	if input.Graph.Manifest.ID == "" && !isGlobal {
		input.Graph.Manifest.ID = scopeID
	}
	if !isGlobal && input.Graph.Manifest.ID != scopeID {
		fail(c, 409, "插件与画布不一致")
		return
	}
	if summary := summarizeAssist(input.Messages); summary != "" {
		history = append([]aiAssistHistoryItem{{Role: "user", Content: "早期对话摘要（以最新要求为准）\n" + summary}}, history...)
	}

	var images []WorkflowImage
	var models []WorkflowModel
	if !isGlobal {
		_ = s.db.WithContext(c.Request.Context()).Where("plugin_id = ?", scopeID).Find(&images).Error
		_ = s.db.WithContext(c.Request.Context()).Where("plugin_id = ?", scopeID).Find(&models).Error
	}

	hasImg := strings.TrimSpace(input.ImageBase64) != "" || input.AttachmentID != "" || input.OriginalPNG != ""
	deviceID := strings.TrimSpace(input.DeviceID)
	cfg, err := s.resolveAIConfig(c.Request.Context(), input.ConfigID, hasImg || deviceID != "")
	if report(c, err) {
		return
	}

	var memoryReferences []memoryReference
	if !isGlobal {
		notes, noteErr := activeProjectNotes(s.db.WithContext(c.Request.Context()), scopeID)
		if report(c, noteErr) {
			return
		}
		memory, references := prepareProjectMemory(notes, min(8000, windowSize(cfg)/4))
		memoryReferences = references
		if memory != "" {
			history = append([]aiAssistHistoryItem{{Role: "user", Content: "项目记忆（已确认，仅作参考，以当前要求为准）" + memory}}, history...)
		}
	}

	selectedPlugins := make([]string, 0, len(input.PluginIDs))
	seenPlugins := map[string]bool{}
	for _, raw := range input.PluginIDs {
		id := strings.TrimSpace(raw)
		if id != "" && !seenPlugins[id] {
			seenPlugins[id] = true
			selectedPlugins = append(selectedPlugins, id)
		}
	}
	if len(selectedPlugins) > 0 && (isGlobal || len(selectedPlugins) > 1 || selectedPlugins[0] != scopeID) {
		var drafts []WorkflowDraft
		if err := s.db.WithContext(c.Request.Context()).Where("plugin_id IN ?", selectedPlugins).Order("plugin_id").Find(&drafts).Error; err == nil && len(drafts) > 0 {
			var sb strings.Builder
			sb.WriteString("用户本轮选定可操作的插件范围（可用 search_project / search_templates / search_runs 检索）：")
			for _, d := range drafts {
				var wf Workflow
				_ = json.Unmarshal(d.Graph, &wf)
				name := strings.TrimSpace(wf.Manifest.Name)
				if name == "" {
					name = d.PluginID
				}
				fmt.Fprintf(&sb, "\n- %s（id=%s，%d 个节点）", name, d.PluginID, len(wf.Nodes))
			}
			history = append([]aiAssistHistoryItem{{Role: "user", Content: sb.String()}}, history...)
		}
	}

	sandboxCfg := resolveAISandboxConfig(c.Request.Context(), s.db)
	ws := &assistWorkspace{
		srv:              s,
		db:               s.db,
		plugin:           scopeID,
		plugins:          selectedPlugins,
		global:           input.GlobalSearch,
		allowSandbox:     input.AllowSandbox && !input.ReadOnly,
		sandboxCfg:       sandboxCfg,
		revision:         input.Revision,
		cfg:              cfg,
		memoryReferences: memoryReferences,
		emit:             func(string, any) {},
	}
	if isGlobal {
		ws.revision = 0
	} else if ws.revision == 0 {
		_ = s.db.Model(&WorkflowDraft{}).Where("plugin_id=?", scopeID).Select("revision").Scan(&ws.revision).Error
	}
	ws.deviceID = deviceID
	ws.editTargets = input.EditTargets
	ws.lockedReadOnly = input.ReadOnly

	if input.AttachmentID != "" && input.OriginalPNG == "" && !isGlobal {
		var row struct{ Content []byte }
		if err := s.db.WithContext(c.Request.Context()).Table("ai_assist_attachments").Where("plugin_id=? AND task_id=?", scopeID, input.AttachmentID).Take(&row).Error; err == nil {
			ws.png = row.Content
		}
	}
	if input.OriginalPNG != "" {
		ws.png, err = base64.StdEncoding.DecodeString(input.OriginalPNG)
		if err != nil || len(ws.png) > maxImage {
			fail(c, 400, "PNG 原件无效或过大")
			return
		}
	}
	if len(ws.png) > 0 && input.ImageBase64 == "" && cfg.Vision {
		if _, e := decodeWorkflowImage("attachment.png", ws.png); report(c, e) {
			return
		}
		input.ImageBase64 = "data:image/png;base64," + base64.StdEncoding.EncodeToString(ws.png)
	}

	var lastShotMu sync.Mutex
	var lastShot []byte
	setLastShot := func(b []byte) {
		if len(b) == 0 {
			return
		}
		cp := make([]byte, len(b))
		copy(cp, b)
		lastShotMu.Lock()
		lastShot = cp
		lastShotMu.Unlock()
	}
	getLastShot := func() []byte {
		lastShotMu.Lock()
		defer lastShotMu.Unlock()
		return lastShot
	}

	allowControl := input.AllowDeviceControl && !input.ReadOnly
	allowShell := input.AllowShell && !input.ReadOnly
	var deviceCtx *aiAssistDeviceContext
	var runDraftDebug func(ctx context.Context, graph Workflow, images []WorkflowImage, models []WorkflowModel, entry string, debugNode string, timeoutSec int) aiToolOutput
	var cropTemplateImage func(ctx context.Context, name string, x, y, width, height int, overwrite bool) (WorkflowImage, aiToolOutput)
	var testRecognition func(ctx context.Context, node WorkflowNode, fresh bool) aiToolOutput
	if deviceID != "" {
		var dev Device
		if err := s.db.WithContext(c.Request.Context()).First(&dev, "id = ? AND revoked = false", deviceID).Error; err == nil && available(dev) {
			deviceCtx = &aiAssistDeviceContext{
				DeviceID:        dev.ID,
				DeviceName:      dev.Name,
				AllowControl:    allowControl,
				AllowShell:      allowShell,
				SupportsControl: s.remoteActions.supports(dev.ID),
				ExecuteTool:     s.makeDeviceToolExecutor(dev.ID, allowControl, allowShell, setLastShot),
			}
			testRecognition = s.makeRecognitionTester(dev.ID, setLastShot)
			if !input.ReadOnly && !isGlobal {
				cropTemplateImage = s.makeTemplateImageCropper(ws, dev.ID, getLastShot)
			}
			if allowControl && !isGlobal {
				runDraftDebug = s.makeDraftDebugRunner(scopeID, dev.ID)
			}
		}
	}

	var fetchRecentRuns func(ctx context.Context, limit int) aiToolOutput
	if !isGlobal {
		fetchRecentRuns = s.makeRecentRunsFetcher(scopeID)
	}

	assistantID := strings.TrimSpace(input.AssistantID)
	if assistantID == "" {
		assistantID = "msg-" + randomID()
	}

	baseMessages := input.ThreadMessages
	if len(baseMessages) == 0 {
		// Fallback: synthesize UI messages from history if caller omitted threadMessages.
		nowMs := time.Now().UnixMilli()
		for i, h := range input.Messages {
			raw, _ := json.Marshal(map[string]any{
				"id":        fmt.Sprintf("msg-%d-%s", i, randomID()),
				"role":      h.Role,
				"content":   h.Content,
				"createdAt": nowMs,
			})
			baseMessages = append(baseMessages, raw)
		}
	}

	var compactJSON *JSON
	if input.Compact != nil && len(baseMessages) > 0 {
		rawBase, _ := json.Marshal(baseMessages)
		if cj, err := sessionCompact(input.Compact, rawBase); err == nil {
			compactJSON = cj
		}
	}

	bgCtx, bgCancel := context.WithCancel(context.Background())
	run := &activeSessionRun{
		key:          sessionRunKey(scopeID, sessionID),
		scopeID:      scopeID,
		sessionID:    sessionID,
		assistantID:  assistantID,
		taskID:       strings.TrimSpace(input.TaskID),
		titleHint:    input.Title,
		compact:      compactJSON,
		db:           s.db,
		ctx:          bgCtx,
		cancel:       bgCancel,
		subs:         map[chan sessionSSEEvent]struct{}{},
		baseMessages: baseMessages,
		assistant: sessionAssistantMsg{
			ID:        assistantID,
			Role:      "assistant",
			Content:   "",
			Parts:     []sessionChatPart{},
			CreatedAt: time.Now().UnixMilli(),
		},
		toolStarts: map[string]time.Time{},
	}

	if !aiSessions.register(run) {
		bgCancel()
		fail(c, 409, "该会话正在生成中，请等待完成或先停止")
		return
	}

	// Persist immediately so any other tab/device sees the user message + running state right away.
	run.mu.Lock()
	rev := run.persistLocked(true)
	run.mu.Unlock()

	ws.emit = run.emit

	graphCopy := cloneWorkflow(input.Graph)
	imageB64 := input.ImageBase64
	action := input.Action
	readOnly := input.ReadOnly
	editTargets := input.EditTargets
	selectedNodeID := input.SelectedNodeID

	go func() {
		defer bgCancel()
		defer func() {
			if rec := recover(); rec != nil {
				run.finishError(fmt.Errorf("AI 执行发生内部异常：%v", rec))
			}
			// Keep finished run briefly so late-connecting SSE clients receive the final event.
			time.AfterFunc(30*time.Second, func() {
				aiSessions.removeIfSame(run)
			})
		}()
		res, runErr := runWorkflowAssistAgent(
			bgCtx,
			cfg,
			graphCopy,
			images,
			models,
			history,
			imageB64,
			deviceCtx,
			aiAssistCallbacks{
				Workspace:         ws,
				Action:            action,
				ReadOnly:          readOnly,
				EditTargets:       editTargets,
				SelectedNodeID:    selectedNodeID,
				FetchRecentRuns:   fetchRecentRuns,
				RunDraftDebug:     runDraftDebug,
				CropTemplateImage: cropTemplateImage,
				TestRecognition:   testRecognition,
				OnText: func(chunk string) {
					run.emit("delta", gin.H{"text": chunk})
				},
				OnReasoning: func(chunk string) {
					run.emit("reasoning", gin.H{"text": chunk})
				},
				OnStage: func(stage string) {
					run.emit("status", map[string]any{"stage": stage})
				},
				OnToolCall: func(step aiToolStep) {
					run.emit("tool_call", step)
				},
				OnToolResult: func(step aiToolStep) {
					run.emit("tool_result", step)
				},
				OnWorkflowUpdate: func(wf Workflow, summary string, valid bool, validationError string) {
					run.emit("workflow_update", gin.H{
						"workflow":        wf,
						"summary":         summary,
						"valid":           valid,
						"validationError": validationError,
					})
				},
				OnAskUser: func(q aiUserQuestion) {
					run.emit("ask_user", q)
				},
			},
		)
		if runErr != nil {
			run.finishError(runErr)
			return
		}
		run.finishDone(res)
	}()

	c.JSON(202, gin.H{
		"sessionId":   sessionID,
		"assistantId": assistantID,
		"taskId":      run.taskID,
		"revision":    rev,
		"running":     true,
	})
}

func (s *server) streamAISessionRun(c *gin.Context) {
	noStore(c)
	scopeID := strings.TrimSpace(c.Param("id"))
	sessionID := strings.TrimSpace(c.Param("sessionId"))
	afterSeq, _ := strconv.Atoi(strings.TrimSpace(c.Query("after")))
	if afterSeq < 0 {
		afterSeq = 0
	}

	c.Header("Content-Type", "text/event-stream; charset=utf-8")
	c.Header("Cache-Control", "no-cache")
	c.Header("Content-Encoding", "identity")
	c.Header("X-Accel-Buffering", "no")
	c.Status(200)
	_, _ = fmt.Fprint(c.Writer, ": open\n\n")
	c.Writer.Flush()

	run := aiSessions.get(scopeID, sessionID)
	if run == nil {
		writeSSEEvent(c.Writer, "sync", gin.H{"running": false})
		return
	}

	replay, ch, alreadyDone := run.subscribe(afterSeq)
	defer run.unsubscribe(ch)

	writeSeqEvent := func(ev sessionSSEEvent) {
		raw, err := json.Marshal(ev.Data)
		if err != nil {
			return
		}
		_, _ = fmt.Fprintf(c.Writer, "id: %d\nevent: %s\ndata: %s\n\n", ev.Seq, ev.Event, raw)
		c.Writer.Flush()
	}

	for _, ev := range replay {
		writeSeqEvent(ev)
		if ev.Event == "done" || ev.Event == "error" || ev.Event == "stopped" {
			return
		}
	}
	if alreadyDone {
		writeSSEEvent(c.Writer, "sync", gin.H{"running": false})
		return
	}

	keepalive := time.NewTicker(15 * time.Second)
	defer keepalive.Stop()
	reqDone := c.Request.Context().Done()
	for {
		select {
		case <-reqDone:
			return
		case <-keepalive.C:
			_, _ = fmt.Fprint(c.Writer, ": ping\n\n")
			c.Writer.Flush()
		case ev, ok := <-ch:
			if !ok {
				return
			}
			writeSeqEvent(ev)
			if ev.Event == "done" || ev.Event == "error" || ev.Event == "stopped" {
				return
			}
		}
	}
}

func (s *server) stopAISessionRun(c *gin.Context) {
	noStore(c)
	scopeID := strings.TrimSpace(c.Param("id"))
	sessionID := strings.TrimSpace(c.Param("sessionId"))
	run := aiSessions.get(scopeID, sessionID)
	if run == nil {
		c.JSON(200, gin.H{"stopped": false, "running": false})
		return
	}
	run.stop()
	c.JSON(200, gin.H{"stopped": true})
}
