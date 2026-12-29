package main

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"
)

func (j *agentJob) control(op string) error {
	defer j.checkpoint()
	j.mu.Lock()
	defer j.mu.Unlock()
	v := &j.view
	if v.Ended != 0 {
		return badRequest("任务已结束")
	}
	if op == "cancel" {
		if v.Status == "committing" {
			return badRequest("已开始提交，请等待结果")
		}
		if v.Status == "preparing" {
			j.prepared = nil
			j.output = toolAnswer("", badRequest("已取消，未提交草稿变更"))
			v.Status = "canceled"
			v.Summary = j.output.Summary
			v.Ended = time.Now().UnixMilli()
			return nil
		}
		v.Status = "stopping"
		j.cancel()
		return nil
	}
	if (op != "pause" && op != "resume") || v.Tool != "run_draft_debug" || v.RunID == "" || v.Status != "running" {
		return badRequest("当前任务不支持该操作")
	}
	h := &j.owner.srv.debug
	h.Lock()
	defer h.Unlock()
	p := h.peers[v.Device]
	if p == nil || p.state == nil || p.state.Run != v.RunID || p.state.Token == "" || p.pending != nil || p.state.Paused != (op == "resume") {
		return badRequest("调试状态已变化，请稍后重试")
	}
	p.pending = &debugCommand{Kind: "debugControl", Run: v.RunID, Token: p.state.Token, Action: op}
	p.expires = time.Now().Add(4 * time.Second)
	return nil
}

func (s *server) ensureObservation(ctx context.Context, dev string) error {
	if t, _ := ctx.Value(observeKey{}).(*jobTurn); t != nil {
		for _, v := range s.jobs.list(t.key) {
			if v.Device != dev || v.Tool != "run_draft_debug" || v.RunID == "" || v.Status != "running" {
				continue
			}
			var n int64
			if err := s.db.WithContext(ctx).Model(&Run{}).Where("id=? AND device_id=? AND status=?", v.RunID, dev, "running").Count(&n).Error; err != nil {
				return err
			}
			if n == 1 {
				return s.ensureDeviceOnline(ctx, dev)
			}
		}
	}
	return s.ensureDeviceIdle(ctx, dev)
}

// Borrow an existing preview without extending its lease or closing it.
func (j *agentJob) frame(dev string, active bool) ([]byte, int64) {
	h := &j.owner.srv.interactive
	h.Lock()
	defer h.Unlock()
	p := h.peers[dev]
	if p == nil {
		return nil, 0
	}
	now := time.Now()
	if p.preview == nil || now.After(p.preview.expires) {
		if !active {
			return nil, 0
		}
		n := 0
		for _, peer := range h.peers {
			if peer.preview != nil && now.Before(peer.preview.expires) {
				n++
			}
		}
		if n >= 16 {
			return nil, 0
		}
		j.previewID = randomID()
		p.preview = &preview{id: j.previewID, expires: now.Add(previewLease)}
		h.expirePreview(dev, p.preview)
	}
	v := p.preview
	if v.id == j.previewID {
		v.expires = now.Add(previewLease)
	}
	if len(v.image) == 0 || now.Sub(v.latest.at) > frameAge {
		return nil, 0
	}
	return v.image, v.latest.at.UnixMilli()
}
func (j *agentJob) releasePreview(dev string) {
	h := &j.owner.srv.interactive
	h.Lock()
	defer h.Unlock()
	if p := h.peers[dev]; p != nil && p.preview != nil && j.previewID != "" && p.preview.id == j.previewID {
		p.preview = nil
	}
}
func (j *agentJob) recordLocked(img []byte, at int64, stage string, key bool) {
	if len(img) == 0 {
		return
	}
	j.latest = img
	j.view.FrameAt = at
	if !key && len(j.frames) > 0 {
		return
	}
	if n := len(j.frames); n > 0 && j.frames[n-1].At == at {
		return
	}
	if len(j.frames) >= 5 {
		j.frames = slices.Delete(j.frames, 0, 1)
	}
	j.frames = append(j.frames, jobFrame{at, stage, img})
}
func (j *agentJob) sample(ctx context.Context, r Run) {
	s := j.owner.srv
	var events []RunEvent
	s.db.WithContext(ctx).Where("run_id=? AND sequence>?", r.ID, j.lastEvent).Order("sequence DESC").Limit(40).Find(&events)
	slices.Reverse(events)
	var st debugState
	s.debug.Lock()
	if p := s.debug.peers[r.DeviceID]; p != nil && p.state != nil && p.state.Run == r.ID {
		st = *p.state
	}
	s.debug.Unlock()
	img, at := j.frame(r.DeviceID, r.Status == "running")
	j.update(r, st, events, img, at, time.Now())
}
func (j *agentJob) update(r Run, st debugState, events []RunEvent, img []byte, at int64, now time.Time) {
	j.mu.Lock()
	v := &j.view
	changed := v.Progress != r.Progress || v.Stage != st.Stage || v.Paused != st.Paused
	if changed || st.Paused {
		j.lastProgress = now
	}
	v.Stage = st.Stage
	v.Debug = st.Token != ""
	v.Paused = st.Paused
	v.Progress = r.Progress
	var alert string
	for _, ev := range events {
		j.lastEvent = ev.Sequence
		m := ev.Message
		if strings.Contains(m, "失败") || strings.Contains(m, "异常") || strings.Contains(m, "重试") || j.monitor != "" && strings.Contains(m, j.monitor) {
			alert = shortText(m, 400)
		}
	}
	j.events = append(j.events, events...)
	if len(j.events) > 60 {
		j.events = slices.Delete(j.events, 0, len(j.events)-60)
	}
	if changed && strings.Contains(st.Stage, "重试") {
		alert = st.Stage
	}
	if now.Sub(j.lastProgress) >= j.stall {
		alert = fmt.Sprintf("阶段 %s 已 %d 秒没有变化，请检查运行状态", v.Stage, int(now.Sub(j.lastProgress).Seconds()))
		j.lastProgress = now
	}
	if r.Status != "running" || st.Paused || now.Sub(j.timeAlert) < 10*time.Second {
		alert = ""
	}
	if alert != "" {
		j.timeAlert = now
	}
	j.recordLocked(img, at, st.Stage, changed || alert != "" || r.Status != "running")
	j.mu.Unlock()
	if alert != "" {
		j.owner.notify(jobNotice{job: j, text: alert})
	}
}
func (j *agentJob) verify(ctx context.Context, dev string) (bool, string) {
	var data *ocrSnapshotData
	var err error
	if j.want != "" {
		release, lockErr := acquireResources(ctx, []string{"observe/" + dev})
		if lockErr != nil {
			return j.evaluate(nil, lockErr)
		}
		defer release()
		data, err = j.owner.srv.captureOcrSnapshotSync(ctx, dev)
	}
	return j.evaluate(data, err)
}
func (j *agentJob) evaluate(data *ocrSnapshotData, err error) (bool, string) {
	ok := true
	label := "执行结束，未验证目标页面"
	if j.want != "" {
		ok = false
		if err != nil {
			label = "无法验证终态：" + err.Error()
		} else {
			label = "终态未识别到「" + j.want + "」"
			for _, item := range data.Items {
				if strings.Contains(item.Text, j.want) {
					ok = true
					label = "终态已识别到「" + j.want + "」"
					break
				}
			}
			j.mu.Lock()
			j.recordLocked(data.Image, time.Now().UnixMilli(), "终态", true)
			j.mu.Unlock()
		}
	}
	j.mu.Lock()
	j.view.Verification = label
	j.mu.Unlock()
	return ok, label
}
func (j *agentJob) follow(ctx context.Context, r OrchestrationRun) aiToolOutput {
	s := j.owner.srv
	tick := time.NewTicker(time.Second)
	defer tick.Stop()
	for {
		j.mu.Lock()
		j.view.RunID = r.ID
		j.view.Stage = fmt.Sprintf("阶段 %d/%d", r.CurrentStage, r.TotalStages)
		j.mu.Unlock()
		if r.Status != "running" {
			out := toolAnswer(string(encoded(r)), nil)
			out.OK = r.Status == "done"
			out.Summary = "编排 " + r.Status + " " + r.Error
			return out
		}
		select {
		case <-ctx.Done():
			stop, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			if err := s.stopOrchestrationRun(stop, r.ID); err != nil {
				return toolAnswer("", err)
			}
			return toolAnswer("", ctx.Err())
		case <-tick.C:
			var cur OrchestrationRun
			if s.db.WithContext(ctx).First(&cur, "id=?", r.ID).Error == nil {
				r = cur
			}
		}
	}
}
