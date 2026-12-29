package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

const agentSchema = `
ALTER TABLE ai_configs ADD COLUMN context_window integer NOT NULL DEFAULT 0;
CREATE TABLE ai_assist_events (
 plugin_id text NOT NULL, task_id text NOT NULL, seq bigint NOT NULL, kind text NOT NULL,
 payload jsonb NOT NULL, created_at timestamptz NOT NULL DEFAULT now(),
 PRIMARY KEY(plugin_id,task_id,seq),
 FOREIGN KEY(plugin_id,task_id) REFERENCES ai_assist_tasks(plugin_id,id) ON DELETE CASCADE);
CREATE TABLE ai_assist_checkpoints (
 plugin_id text NOT NULL,task_id text NOT NULL,seq bigint NOT NULL, snapshot jsonb NOT NULL,
 PRIMARY KEY(plugin_id,task_id), FOREIGN KEY(plugin_id,task_id) REFERENCES ai_assist_tasks(plugin_id,id) ON DELETE CASCADE);
CREATE TABLE ai_assist_attachments (
 plugin_id text NOT NULL,task_id text NOT NULL,content bytea NOT NULL,PRIMARY KEY(plugin_id,task_id),
 FOREIGN KEY(plugin_id,task_id) REFERENCES ai_assist_tasks(plugin_id,id) ON DELETE CASCADE);
UPDATE ai_assist_tasks SET snapshot=jsonb_set(snapshot,'{Status}','"completed"') WHERE snapshot->>'Status'='done'`

type agentRun struct {
	mu         sync.Mutex
	db         *gorm.DB
	plugin, id string
	snap       assistSnapshot
	cancel     context.CancelFunc
	err        error
}
type journalEvent struct {
	Seq       int
	Kind      string
	Payload   JSON
	CreatedAt time.Time
}

func interrupted(s *assistSnapshot) {
	s.Status = "interrupted"
	s.Error = "服务中断，请核对设备和草稿。结果未知的操作不会自动重放。"
	for i := range s.Steps {
		p := &s.Steps[i]
		if p.Pending {
			p.Unknown = true
			p.Pending = false
		}
	}
}

func recoverInterrupted(db *gorm.DB) error {
	// One AutoHub service owns the device connections and task runners.
	var rows []struct {
		PluginID, ID string
		Snapshot     JSON
	}
	if err := db.Table("ai_assist_tasks").Where("snapshot->>'Status' IN ('running','queued','canceling','pausing')").Find(&rows).Error; err != nil {
		return err
	}
	for _, row := range rows {
		r := agentRun{db: db, plugin: row.PluginID, id: row.ID}
		if err := json.Unmarshal(row.Snapshot, &r.snap); err != nil {
			return err
		}
		interrupted(&r.snap)
		if err := r.commit("interrupted", gin.H{"status": "interrupted"}); err != nil {
			return err
		}
	}
	return nil
}
func taskStartup(ctx context.Context, db *gorm.DB) error {
	if err := recoverInterrupted(db); err != nil {
		return err
	}
	go func() {
		t := time.NewTicker(6 * time.Hour)
		defer t.Stop()
		for {
			_ = collectHistoryBlobs(db.WithContext(ctx))
			db.WithContext(ctx).Where("ended > 0 AND ended < ?", time.Now().Add(-jobRetention).UnixMilli()).Delete(&storedJob{})
			db.WithContext(ctx).Exec("DELETE FROM ai_assist_tasks WHERE updated_at < now()-interval '7 days' AND snapshot->>'Status' NOT IN ('running','queued','canceling','pausing','paused','waiting_user')")
			select {
			case <-ctx.Done():
				return
			case <-t.C:
			}
		}
	}()
	return nil
}

// The event, projection and last safe recovery point advance together.
// An optimistic sequence fence prevents a stale worker overwriting a newer projection.
func (r *agentRun) commit(kind string, data any) error {
	old := r.snap.Sequence
	r.snap.Sequence++
	raw, err := safeJournalJSON(r.snap)
	if err != nil {
		return err
	}
	payload, err := safeJournalJSON(data)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		res := tx.Exec("UPDATE ai_assist_tasks SET snapshot=?::jsonb,updated_at=now() WHERE plugin_id=? AND id=? AND (snapshot->>'Sequence')::int=?", string(raw), r.plugin, r.id, old)
		if res.Error != nil {
			return res.Error
		}
		if res.RowsAffected != 1 {
			return errors.New("任务版本冲突")
		}
		if err := tx.Exec("INSERT INTO ai_assist_events(plugin_id,task_id,seq,kind,payload) VALUES(?,?,?,?,?::jsonb)", r.plugin, r.id, r.snap.Sequence, kind, string(payload)).Error; err != nil {
			return err
		}
		return tx.Exec("INSERT INTO ai_assist_checkpoints(plugin_id,task_id,seq,snapshot) VALUES(?,?,?,?::jsonb) ON CONFLICT(plugin_id,task_id) DO UPDATE SET seq=excluded.seq,snapshot=excluded.snapshot", r.plugin, r.id, r.snap.Sequence, string(raw)).Error
	})
}

func (r *agentRun) record(kind string, payload any, rev int64) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.err != nil {
		return r.err
	}
	if kind == "done" || kind == "error" {
		if r.snap.Status == "canceling" || r.snap.Status == "pausing" {
			kind = "error"
			payload = gin.H{"error": "任务已停止"}
		}
	}
	seq := r.snap.Sequence
	r.snap.update(kind, payload, rev)
	r.snap.Sequence = seq
	var data any = payload
	switch kind {
	case "tool_call", "tool_result":
		p := payload.(aiToolStep)
		p.ImageBase64 = ""
		p.Summary = shortText(p.Summary, 1000)
		data = p
	case "workflow_update":
		data = gin.H{"valid": r.snap.Valid, "revision": rev, "summary": payload.(gin.H)["summary"]}
	case "done", "error":
		data = gin.H{"status": r.snap.Status, "reply": shortText(r.snap.Reply, 2000), "error": r.snap.Error}
	}
	r.err = r.commit(kind, data)
	if r.err != nil {
		r.cancel()
	}
	return r.err
}

func (r *agentRun) control(op, input string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.err != nil {
		return r.err
	}
	if r.snap.Status != "running" && r.snap.Status != "queued" {
		return workflowConflict("任务已停止或正在停止")
	}
	switch op {
	case "pause":
		r.snap.Status = "pausing"
	case "cancel":
		r.snap.Status = "canceling"
	case "input":
		if len(r.snap.Inbox) >= 16 {
			return workflowConflict("待处理指令过多")
		}
		r.snap.Inbox = append(r.snap.Inbox, input)
	default:
		return errors.New("无效指令")
	}
	r.err = r.commit(op, gin.H{"status": r.snap.Status, "input": input})
	if op != "input" || r.err != nil {
		r.cancel()
	}
	return r.err
}
func (r *agentRun) drain() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	if len(r.snap.Inbox) == 0 || r.snap.Status != "running" {
		return nil
	}
	pending := r.snap.Inbox
	r.snap.Inbox = nil
	r.snap.Instructions = append(r.snap.Instructions, pending...)
	r.err = r.commit("input_applied", gin.H{"count": len(pending)})
	if r.err != nil {
		r.cancel()
		return nil
	}
	return pending
}

func (s *server) listAssistTasks(c *gin.Context) {
	noStore(c)
	var list []struct {
		ID, Status, Goal string
		UpdatedAt        time.Time
	}
	err := s.db.WithContext(c.Request.Context()).Table("ai_assist_tasks").Select("id,snapshot->>'Status' AS status,left(snapshot->>'Goal',140) AS goal,updated_at").Where("plugin_id=?", c.Param("id")).Order("updated_at DESC").Limit(50).Scan(&list).Error
	if !report(c, err) {
		c.JSON(200, gin.H{"tasks": list})
	}
}
func (s *server) taskEvents(c *gin.Context) {
	noStore(c)
	after, err := strconv.Atoi(c.DefaultQuery("after", "0"))
	if err != nil || after < 0 {
		fail(c, 400, "事件序号无效")
		return
	}
	var list []journalEvent
	err = s.db.WithContext(c.Request.Context()).Table("ai_assist_events").Where("plugin_id=? AND task_id=? AND seq>?", c.Param("id"), c.Param("task"), after).Order("seq").Limit(100).Find(&list).Error
	if !report(c, err) {
		c.JSON(200, gin.H{"events": list})
	}
}
func (s *server) controlTask(c *gin.Context) {
	op := "cancel"
	var in struct{ Text string }
	if c.Request.Method == "POST" {
		op = "pause"
		if strings.HasSuffix(c.FullPath(), "/input") {
			op = "input"
			c.Request.Body = httpMax(c, 20000)
			if c.ShouldBindJSON(&in) != nil || strings.TrimSpace(in.Text) == "" || len(in.Text) > 16000 {
				fail(c, 400, "指令为空或过长")
				return
			}
		}
	}
	v, ok := activeAssistTasks.Load(c.Param("id") + "/" + c.Param("task"))
	if !ok {
		fail(c, 409, "任务未运行，请刷新任务状态")
		return
	}
	if !report(c, v.(*agentRun).control(op, in.Text)) {
		c.Status(204)
	}
}
func readCheckpoint(db *gorm.DB, plugin, id string) (assistSnapshot, error) {
	var row struct{ Snapshot JSON }
	var snap assistSnapshot
	err := db.Table("ai_assist_checkpoints").Where("plugin_id=? AND task_id=?", plugin, id).Take(&row).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return readSnapshot(db, plugin, id)
	}
	if err == nil {
		err = json.Unmarshal(row.Snapshot, &snap)
	}
	return snap, err
}

func readSnapshot(db *gorm.DB, plugin, id string) (assistSnapshot, error) {
	var row struct{ Snapshot JSON }
	var snap assistSnapshot
	err := db.Table("ai_assist_tasks").Where("plugin_id=? AND id=?", plugin, id).Take(&row).Error
	if err == nil {
		err = json.Unmarshal(row.Snapshot, &snap)
	}
	return snap, err
}

func priorTaskContext(s assistSnapshot) string {
	var b strings.Builder
	fmt.Fprintf(&b, "任务目标：%s\n摘要：%s\n已确认指令：%s\n步骤：%s\n", s.Goal, s.Summary, strings.Join(s.Instructions, "\n"), strings.Join(s.Tasks, "\n"))
	for _, step := range s.Steps {
		if step.Unknown || step.Pending {
			fmt.Fprintf(&b, "%s 结果未知，禁止重放，先核验当前状态。\n", step.Label)
		} else {
			fmt.Fprintf(&b, "%s 成功=%t %s\n", step.Label, step.OK, shortText(step.Summary, 120))
		}
	}
	return b.String()
}

func (r *agentRun) hasInput() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.snap.Inbox) > 0
}

var credentialText = regexp.MustCompile(`(?i)(bearer\s+|(?:password|api[_-]?key|authorization|access[_-]?token)\s*[:=]\s*)[^\s,"}]+|sk-[a-z0-9_-]{12,}`)

var credentialKey = regexp.MustCompile(`(?i)^(password|api[_-]?key|authorization|access[_-]?token)$`)

func redactEntry(v any) any {
	switch x := v.(type) {
	case string:
		return credentialText.ReplaceAllString(x, "$1[redacted]")
	case []any:
		for i, item := range x {
			x[i] = redactEntry(item)
		}
	case map[string]any:
		for k, item := range x {
			if credentialKey.MatchString(k) {
				if _, ok := item.(string); ok {
					x[k] = "[redacted]"
					continue
				}
			}
			x[k] = redactEntry(item)
		}
	}
	return v
}
func safeJournalJSON(v any) ([]byte, error) {
	raw, err := json.Marshal(v)
	if err != nil {
		return nil, err
	}
	var value any
	decoder := json.NewDecoder(strings.NewReader(string(raw)))
	decoder.UseNumber()
	if err = decoder.Decode(&value); err != nil {
		return nil, err
	}
	return json.Marshal(redactEntry(value))
}
