package main

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"time"

	"gorm.io/gorm"
)

const jobSchema = `
CREATE TABLE ai_background_jobs (
 id text PRIMARY KEY, scope text NOT NULL, session text NOT NULL,
 snapshot jsonb NOT NULL, run_id text NOT NULL DEFAULT '', deadline timestamptz NOT NULL,
 ended bigint NOT NULL DEFAULT 0, result text NOT NULL DEFAULT ''
);
CREATE INDEX ai_background_jobs_expiry ON ai_background_jobs(ended)`

const jobRetention = 30 * time.Minute

type storedJob struct {
	ID, Scope, Session, RunID string
	Snapshot                  JSON
	Deadline                  time.Time
	Ended                     int64
	Result                    string
}

func (storedJob) TableName() string { return "ai_background_jobs" }

// Never serialize a tool invocation, a screenshot, the model configuration,
// or a deferred write. Recovery follows an existing Run; it never dispatches one.
func (j *agentJob) stored() storedJob {
	j.mu.Lock()
	defer j.mu.Unlock()
	v := j.view
	v.Debug = false
	v.FrameAt = 0
	v.Paused = false
	v.Label = cleanNote(v.Label)
	v.Stage = cleanNote(v.Stage)
	v.Verification = cleanNote(v.Verification)
	v.Summary = cleanNote(v.Summary)
	switch v.Tool {
	case "device_shell", "sandbox_exec", "capture_ocr", "capture_widgets", "test_recognition", "inspect_mfw_project", "convert_mfw_project":
		// The ordinary summary can contain raw stdout, UI text or an import token.
		if v.Tool == "device_shell" {
			v.Label = "设备命令"
		}
		v.Summary = ""
		if v.Ended != 0 {
			v.Summary = "原始输出仅在服务重启前可用"
		}
	}
	result := v.Summary
	if v.Tool == "spawn_agent" || v.Tool == "parallel_review" {
		result = cleanNote(shortText(j.output.TextForLLM, 6000))
	}
	return storedJob{ID: v.ID, Scope: v.Scope, Session: v.Session, RunID: v.RunID, Deadline: j.deadline, Snapshot: encoded(v), Ended: v.Ended, Result: result}
}
func (j *agentJob) insert(ctx context.Context) error {
	db := j.owner.srv.db
	if db == nil {
		return nil
	}
	row := j.stored()
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	return db.WithContext(ctx).Create(&row).Error
}
func (j *agentJob) link(tx *gorm.DB, id string) error {
	j.mu.Lock()
	key := j.view.ID
	j.mu.Unlock()
	res := tx.Model(&storedJob{}).Where("id=? AND run_id='' AND ended=0", key).Update("run_id", id)
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected != 1 {
		return errors.New("任务已失效，未下发")
	}
	return nil
}
func (j *agentJob) logStoreError(err error) { log.Printf("background job persistence: %v", err) }
func (j *agentJob) checkpoint() {
	db := j.owner.srv.db
	if db == nil {
		return
	}
	j.persistMu.Lock()
	defer j.persistMu.Unlock()
	row := j.stored()
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	// run_id is written only in the transaction creating the device command.
	err := db.WithContext(ctx).Model(&storedJob{}).Where("id=?", row.ID).Updates(map[string]any{"snapshot": row.Snapshot, "ended": row.Ended, "result": row.Result}).Error
	if err != nil {
		j.logStoreError(err)
	}
}
func (s *server) restoreJobs(ctx context.Context) error {
	cutoff := time.Now().Add(-jobRetention).UnixMilli()
	var rows []storedJob
	if err := s.db.WithContext(ctx).Where("ended=0 OR ended>?", cutoff).Order("ended ASC").Find(&rows).Error; err != nil {
		return err
	}
	for _, row := range rows {
		var v jobView
		if err := json.Unmarshal(row.Snapshot, &v); err != nil {
			return err
		}
		v.ID = row.ID
		v.RunID = row.RunID
		v.Scope = row.Scope
		v.Session = row.Session
		v.Recovered = true
		t := newJobTurn(s, sessionRunKey(row.Scope, row.Session))
		t.closed = true
		j := &agentJob{owner: t, view: v, deadline: row.Deadline, done: make(chan struct{}), lastProgress: time.Now(), stall: 30 * time.Second}
		if row.Ended != 0 {
			j.output = aiToolOutput{OK: v.Status == "completed", Summary: v.Summary, TextForLLM: row.Result}
			close(j.done)
			if err := s.jobs.add(j); err != nil {
				return err
			}
			time.AfterFunc(time.Until(time.UnixMilli(row.Ended).Add(jobRetention)), func() { s.jobs.remove(row.ID) })
			continue
		}
		bg, cancel := context.WithDeadline(ctx, row.Deadline)
		j.cancel = cancel
		if err := s.jobs.add(j); err != nil {
			cancel()
			return err
		}
		if v.Status == "stopping" {
			cancel()
		}
		go func() {
			j.run(bg, func(bg context.Context) aiToolOutput { return j.recoverExecution(bg, ctx, v) })
			if ctx.Err() == nil {
				j.checkpoint()
			}
			time.AfterFunc(jobRetention, func() { s.jobs.remove(row.ID) })
		}()
	}
	return nil
}

func (j *agentJob) recoverExecution(ctx, lifetime context.Context, v jobView) aiToolOutput {
	s := j.owner.srv
	if v.RunID != "" && v.Tool == "run_draft_debug" {
		defer j.releasePreview(v.Device)
		tick := time.NewTicker(1200 * time.Millisecond)
		defer tick.Stop()
		for {
			if lifetime.Err() != nil {
				return toolAnswer("", lifetime.Err())
			}
			var r Run
			if err := s.db.WithContext(lifetime).Where("id=? AND device_id=? AND source='ai'", v.RunID, v.Device).First(&r).Error; err != nil {
				j.outcome = "unconfirmed"
				return toolAnswer("", errors.New("无法确认原试跑状态，未重新下发"))
			}
			j.sample(lifetime, r)
			if terminal(r.Status) {
				if r.Status == "done" {
					return toolAnswer("原试跑已完成，目标页面未验证", nil)
				}
				if r.Status == "stopped" {
					j.outcome = "canceled"
				}
				return toolAnswer("", errors.New("原试跑已结束："+r.Status))
			}
			if r.Status == "unconfirmed" {
				j.outcome = "unconfirmed"
				return toolAnswer("", errors.New("设备状态待核实"))
			}
			select {
			case <-ctx.Done():
				if lifetime.Err() != nil {
					return toolAnswer("", lifetime.Err())
				}
				stop, cancel := context.WithTimeout(lifetime, 5*time.Second)
				defer cancel()
				j.outcome = "unconfirmed"
				if err := s.requestStop(stop, r.ID, false); err != nil {
					return toolAnswer("", err)
				}
				for i := 0; i < 12; i++ {
					var status string
					if err := s.db.WithContext(stop).Model(&Run{}).Select("status").Where("id=?", r.ID).Scan(&status).Error; err != nil {
						break
					}
					if status == "stopped" {
						j.outcome = "canceled"
						return toolAnswer("", errors.New("设备已确认停止"))
					}
					if status != "stopping" {
						break
					}
					select {
					case <-stop.Done():
						return toolAnswer("", stop.Err())
					case <-time.After(250 * time.Millisecond):
					}
				}
				return toolAnswer("", errors.New("已请求停止，请在执行记录核实设备状态"))
			case <-tick.C:
			}
		}
	}
	if v.RunID != "" && v.Tool == "run_orchestration" {
		var r OrchestrationRun
		if err := s.db.WithContext(lifetime).First(&r, "id=? AND source='ai'", v.RunID).Error; err == nil {
			if r.Status == "done" {
				return toolAnswer("原编排已完成", nil)
			}
			if r.Status == "running" {
				// The dispatch loop was lost. Do not replay steps with unknown effects.
				if err := s.stopOrchestrationRun(lifetime, r.ID); err != nil {
					j.outcome = "unconfirmed"
					return toolAnswer("", err)
				}
				j.outcome = "interrupted"
				return toolAnswer("", errors.New("服务重启，编排已中断，已请求停止关联设备任务，请核实执行记录"))
			}
			return toolAnswer("", errors.New("编排已结束："+r.Status))
		}
	}
	j.outcome = "interrupted"
	return toolAnswer("", errors.New("服务重启导致任务中断，未自动重试，请核实已有结果"))
}
