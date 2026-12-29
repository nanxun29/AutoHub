package main

import (
	"context"
	"strings"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

// A task is owned by one running request. Reconnecting clients only read snapshots.
const assistTaskSchema = `CREATE TABLE ai_assist_tasks (
 plugin_id text NOT NULL REFERENCES plugins(id) ON DELETE CASCADE,
 id text NOT NULL, snapshot jsonb NOT NULL, updated_at timestamptz NOT NULL DEFAULT now(),
 PRIMARY KEY(plugin_id,id)
);
CREATE INDEX ai_assist_tasks_expiry ON ai_assist_tasks(updated_at)`

var activeAssistTasks sync.Map

type assistSnapshot struct {
	EditTargets                                 []editTarget
	LockedReadOnly                              bool
	ContextVersion                              int               `json:",omitempty"`
	DraftRevision                               int64             `json:",omitempty"`
	MemoryReferences                            []memoryReference `json:",omitempty"`
	Completed                                   []int
	Breakdown                                   map[string]int
	DeviceID, ParentID, AttachmentID, Summary   string
	Instructions, Inbox                         []string
	Tokens, Window, Retries                     int
	TrimmedMessages, SavedTokens, ReportedInput int
	Estimated                                   bool
	Goal                                        string
	Revision                                    int64
	Sequence                                    int
	Status, Stage, Reply, Error                 string
	Tasks                                       []string
	Steps                                       []assistProgress
	Workflow                                    *Workflow
	Question                                    *aiUserQuestion
	Valid                                       bool
}
type assistProgress struct {
	CallID                                       string `json:",omitempty"`
	CallSequence, ResultSequence, ContextVersion int
	DraftRevision                                int64
	HasImage                                     bool
	Label, Summary, Tool                         string
	OK, Pending, Unknown                         bool
	Started                                      time.Time
	Elapsed                                      int64
}

func (snap *assistSnapshot) update(event string, payload any, rev int64) {
	snap.Revision = rev
	snap.Sequence++
	switch event {
	case "context":
		info := payload.(contextUsage)
		snap.Breakdown = info.Breakdown
		snap.MemoryReferences = info.MemoryReferences
		snap.ContextVersion = info.ContextVersion
		snap.DraftRevision = info.DraftRevision
		snap.Tokens = info.Tokens
		snap.TrimmedMessages = info.TrimmedMessages
		snap.SavedTokens = info.SavedTokens
		snap.ReportedInput = info.ReportedInput
		snap.Window = info.Window
		snap.Estimated = info.Estimated
	case "ask_user":
		q := payload.(aiUserQuestion)
		snap.Question = &q
	case "summary":
		snap.Summary = payload.(string)
	case "retry":
		snap.Retries++
	case "tasks":
		snap.Tasks = payload.(gin.H)["tasks"].([]string)
		snap.Completed, _ = payload.(gin.H)["completed"].([]int)
	case "status":
		snap.Stage, _ = payload.(map[string]any)["stage"].(string)
	case "tool_call":
		step := payload.(aiToolStep)
		snap.Stage = step.Label
		snap.Steps = append(snap.Steps, assistProgress{
			CallID: step.ID, CallSequence: snap.Sequence, ContextVersion: snap.ContextVersion,
			DraftRevision: rev, Tool: step.Tool, Label: step.Label, Started: time.Now(), Pending: true,
		})
	case "tool_result":
		if len(snap.Steps) == 0 {
			return
		}
		step := payload.(aiToolStep)
		index := len(snap.Steps) - 1
		for index >= 0 {
			candidate := snap.Steps[index]
			if candidate.Pending && candidate.CallID == step.ID {
				break
			}
			index--
		}
		if index < 0 {
			return
		}
		p := &snap.Steps[index]
		p.ResultSequence = snap.Sequence
		p.HasImage = step.ImageBase64 != ""
		p.Pending = false
		p.OK = step.OK
		p.Elapsed = time.Since(p.Started).Milliseconds()
		p.Summary = shortText(step.Summary, 400)
	case "upstream_synced":
		view := payload.(workflowView)
		snap.Workflow = &view.Workflow
		snap.Valid = true
	case "workflow_update":
		data := payload.(gin.H)
		wf := data["workflow"].(Workflow)
		snap.Workflow = &wf
		snap.Valid = data["valid"].(bool)
	case "done":
		result := payload.(aiAssistResult)
		snap.Status = "completed"
		if result.Question != nil || len(snap.Inbox) > 0 {
			snap.Status = "waiting_user"
		}
		snap.Reply = result.Reply
		snap.Question = result.Question
		if result.Workflow != nil {
			snap.Workflow = result.Workflow
			snap.Valid = result.Valid
		}
	case "error":
		switch snap.Status {
		case "canceling":
			snap.Status = "canceled"
		case "pausing":
			snap.Status = "paused"
		default:
			snap.Status = "failed"
			if payload.(gin.H)["pause"] == true {
				snap.Status = "paused"
			}
		}
		for i := range snap.Steps {
			if snap.Steps[i].Pending {
				snap.Steps[i].Unknown = true
				snap.Steps[i].Pending = false
			}
		}
		snap.Error = payload.(gin.H)["error"].(string)
	}
}
func shortText(s string, n int) string {
	if len(s) <= n {
		return s
	}
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n]) + "…"
}

func (s *server) assistTask(c *gin.Context) {
	plugin, id := c.Param("id"), c.Param("task")
	snap, err := readSnapshot(s.db.WithContext(c.Request.Context()), plugin, id)
	if report(c, err) {
		return
	}
	if _, ok := activeAssistTasks.Load(plugin + "/" + id); !ok && (snap.Status == "running" || snap.Status == "queued" || snap.Status == "pausing" || snap.Status == "canceling") {
		interrupted(&snap)
	}
	noStore(c)
	c.JSON(200, snap)
}

func (w *assistWorkspace) track(c *gin.Context, id, goal string, graph Workflow) (context.Context, context.CancelFunc, error) {
	parent := c.Request.Context()
	if id != "" {
		parent = context.WithoutCancel(parent)
	}
	ctx, cancel := context.WithCancel(parent)
	key := w.plugin + "/" + id
	if id != "" {
		if len(id) > 100 || w.revision < 1 || strings.ContainsAny(id, "/\\") {
			cancel()
			return nil, nil, badRequest("无效任务或草稿版本")
		}
		r := &agentRun{db: w.db, plugin: w.plugin, id: id, cancel: cancel, snap: assistSnapshot{EditTargets: w.editTargets, LockedReadOnly: w.lockedReadOnly, Workflow: &graph, Valid: !w.initialInvalid, Goal: goal, DeviceID: w.deviceID, ParentID: w.parentID, Status: "queued", Revision: w.revision}}
		if w.prior != nil {
			r.snap.Goal = w.prior.Goal
			r.snap.Tasks = w.prior.Tasks
			r.snap.Summary = w.prior.Summary
			r.snap.Instructions = append(append([]string{}, w.prior.Instructions...), w.prior.Inbox...)
			r.snap.Instructions = append(r.snap.Instructions, goal)
		}
		if len(w.png) > 0 {
			r.snap.AttachmentID = id
		}
		r.mu.Lock()
		if _, exists := activeAssistTasks.LoadOrStore(key, r); exists {
			r.mu.Unlock()
			cancel()
			return nil, nil, workflowConflict("任务正在运行")
		}
		err := w.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
			if _, err := lockWorkflow(tx, w.plugin, w.revision); err != nil {
				return err
			}
			if w.parentID != "" {
				var n int64
				if err := tx.Table("ai_assist_tasks").Where("plugin_id=? AND snapshot->>'ParentID'=?", w.plugin, w.parentID).Count(&n).Error; err != nil {
					return err
				}
				if n != 0 {
					return workflowConflict("此检查点已经续做，请查看后续任务")
				}
			}
			raw, err := safeJournalJSON(r.snap)
			if err != nil {
				return err
			}
			if err := tx.Exec("INSERT INTO ai_assist_tasks(plugin_id,id,snapshot) VALUES(?,?,?::jsonb)", w.plugin, id, string(raw)).Error; err != nil {
				return err
			}
			if len(w.png) > 0 {
				return tx.Exec("INSERT INTO ai_assist_attachments(plugin_id,task_id,content) VALUES(?,?,?)", w.plugin, id, w.png).Error
			}
			return nil
		})
		if err == nil {
			r.snap.Status = "running"
			err = r.commit("started", gin.H{"revision": w.revision, "parent": w.parentID})
		}
		r.mu.Unlock()
		if err != nil {
			activeAssistTasks.Delete(key)
			cancel()
			return nil, nil, err
		}
		w.run = r
	}
	cleanup := func() {
		cancel()
		if id != "" {
			activeAssistTasks.Delete(key)
		}
	}
	w.emit = func(event string, payload any) {
		if w.run != nil && event != "delta" && event != "reasoning" {
			if err := w.run.record(event, payload, w.revision); err != nil {
				if c.Request.Context().Err() == nil {
					writeSSEEvent(c.Writer, "error", gin.H{"error": "保存任务状态失败，已中断，请检查设备和草稿"})
				}
				return
			}
		}
		if c.Request.Context().Err() == nil {
			if event == "done" && ctx.Err() != nil {
				writeSSEEvent(c.Writer, "error", gin.H{"error": "任务已停止"})
				return
			}
			writeSSEEvent(c.Writer, event, payload)
		}
	}
	return ctx, cleanup, nil
}

// Keep explicit user constraints and previously verified outcomes in a bounded extractive summary.
func summarizeAssist(history []aiAssistHistoryItem) string {
	if len(history) <= 20 {
		return ""
	}
	var lines []string
	for _, m := range history[:len(history)-20] {
		if m.Role == "user" || strings.Contains(m.Content, "验证") || strings.Contains(m.Content, "已完成") {
			lines = append(lines, m.Role+"："+shortText(m.Content, 240))
		}
	}
	if len(lines) > 16 {
		lines = append(lines[:4], lines[len(lines)-12:]...)
	}
	return strings.Join(lines, "\n")
}
