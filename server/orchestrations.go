package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

type OrchestrationStep struct {
	ID             string            `json:"id"`
	Name           string            `json:"name"`
	DeviceID       string            `json:"deviceId"`
	PluginID       string            `json:"pluginId"`
	ActionID       string            `json:"actionId"`
	Count          int               `json:"count,omitempty"`
	Vars           map[string]string `json:"vars,omitempty"`
	Condition      string            `json:"condition,omitempty"`
	OnFailure      string            `json:"onFailure,omitempty"` // "stop" | "continue" | "skip_stage"
	TimeoutSeconds int               `json:"timeoutSeconds,omitempty"`
}

type OrchestrationStage struct {
	ID    string              `json:"id"`
	Name  string              `json:"name"`
	Steps []OrchestrationStep `json:"steps"`
}

type Orchestration struct {
	ID               string    `gorm:"primaryKey" json:"id"`
	Name             string    `json:"name"`
	Description      string    `json:"description"`
	Stages           JSON      `gorm:"type:jsonb" json:"stages"`
	NotifyReceiverID string    `gorm:"column:notify_receiver_id" json:"notifyReceiverId,omitempty"`
	NotifyOn         string    `gorm:"column:notify_on" json:"notifyOn,omitempty"`
	UpdatedAt        time.Time `json:"updatedAt"`
}

func (Orchestration) TableName() string { return "orchestrations" }

type OrchestrationStepState struct {
	StepID     string            `json:"stepId"`
	StepName   string            `json:"stepName"`
	StageIndex int               `json:"stageIndex"`
	DeviceID   string            `json:"deviceId"`
	PluginID   string            `json:"pluginId"`
	ActionID   string            `json:"actionId"`
	RunID      string            `json:"runId,omitempty"`
	Status     string            `json:"status"` // "pending" | "running" | "done" | "failed" | "stopped" | "skipped"
	Outputs    map[string]string `json:"outputs,omitempty"`
	Error      string            `json:"error,omitempty"`
	StartedAt  *time.Time        `json:"startedAt,omitempty"`
	FinishedAt *time.Time        `json:"finishedAt,omitempty"`
}

type OrchestrationRun struct {
	ID                string    `gorm:"primaryKey" json:"id"`
	OrchestrationID   string    `gorm:"column:orchestration_id" json:"orchestrationId"`
	OrchestrationName string    `gorm:"column:orchestration_name" json:"orchestrationName"`
	Source            string    `json:"source"`
	Status            string    `json:"status"` // "running" | "done" | "failed" | "stopped"
	CurrentStage      int       `gorm:"column:current_stage" json:"currentStage"`
	TotalStages       int       `gorm:"column:total_stages" json:"totalStages"`
	Stages            JSON      `gorm:"type:jsonb" json:"stages"`
	StepStates        JSON      `gorm:"column:step_states;type:jsonb" json:"stepStates"`
	InitialVars       JSON      `gorm:"column:initial_vars;type:jsonb" json:"initialVars,omitempty"`
	Error             string    `json:"error,omitempty"`
	CreatedAt         time.Time `json:"createdAt"`
	UpdatedAt         time.Time `json:"updatedAt"`
}

func (OrchestrationRun) TableName() string { return "orchestration_runs" }

type activeOrchExecution struct {
	cancel context.CancelFunc
	wake   chan struct{}
}

type orchestratorHub struct {
	mu     sync.Mutex
	active map[string]*activeOrchExecution // orchestrationRunId -> exec
	byRun  map[string]string               // childRunId -> orchestrationRunId
}

func (h *orchestratorHub) register(orchRunID string, cancel context.CancelFunc) chan struct{} {
	wake := make(chan struct{}, 8)
	h.mu.Lock()
	if h.active == nil {
		h.active = map[string]*activeOrchExecution{}
	}
	if h.byRun == nil {
		h.byRun = map[string]string{}
	}
	h.active[orchRunID] = &activeOrchExecution{cancel: cancel, wake: wake}
	h.mu.Unlock()
	return wake
}

func (h *orchestratorHub) unregister(orchRunID string) {
	h.mu.Lock()
	delete(h.active, orchRunID)
	for runID, oid := range h.byRun {
		if oid == orchRunID {
			delete(h.byRun, runID)
		}
	}
	h.mu.Unlock()
}

func (h *orchestratorHub) trackChild(childRunID, orchRunID string) {
	h.mu.Lock()
	if h.byRun == nil {
		h.byRun = map[string]string{}
	}
	h.byRun[childRunID] = orchRunID
	h.mu.Unlock()
}

func (h *orchestratorHub) notifyChild(childRunID string) {
	h.mu.Lock()
	oid := h.byRun[childRunID]
	exec := h.active[oid]
	h.mu.Unlock()
	if exec != nil {
		select {
		case exec.wake <- struct{}{}:
		default:
		}
	}
}

func (h *orchestratorHub) cancel(orchRunID string) bool {
	h.mu.Lock()
	exec := h.active[orchRunID]
	h.mu.Unlock()
	if exec != nil {
		exec.cancel()
		return true
	}
	return false
}

func (s *server) notifyOrchestrationRunTerminal(run Run) {
	if run.OrchestrationRunID != "" {
		s.orchestrator.notifyChild(run.ID)
	}
}

var orchPlaceholderRe = regexp.MustCompile(`\{\{\s*([^{}]+?)\s*\}\}`)

func interpolateOrchTemplate(raw string, orchRunID string, states map[string]OrchestrationStepState, initialVars map[string]string, lookupShared func(ns, key string) string) string {
	if !strings.Contains(raw, "{{") {
		return raw
	}
	return orchPlaceholderRe.ReplaceAllStringFunc(raw, func(match string) string {
		sub := orchPlaceholderRe.FindStringSubmatch(match)
		if len(sub) < 2 {
			return match
		}
		expr := strings.TrimSpace(sub[1])
		if expr == "orchestration_run_id" {
			return orchRunID
		}
		if strings.HasPrefix(expr, "vars.") {
			k := strings.TrimPrefix(expr, "vars.")
			if v, ok := initialVars[k]; ok {
				return v
			}
			return ""
		}
		if strings.HasPrefix(expr, "steps.") {
			parts := strings.Split(strings.TrimPrefix(expr, "steps."), ".")
			if len(parts) >= 2 {
				st, ok := states[parts[0]]
				if !ok {
					return ""
				}
				if parts[1] == "status" {
					return st.Status
				}
				if parts[1] == "outputs" && len(parts) >= 3 {
					key := strings.Join(parts[2:], ".")
					return st.Outputs[key]
				}
			}
			return ""
		}
		if strings.HasPrefix(expr, "shared.") && lookupShared != nil {
			rest := strings.TrimPrefix(expr, "shared.")
			if idx := strings.IndexByte(rest, '.'); idx > 0 {
				return lookupShared(rest[:idx], rest[idx+1:])
			}
			return lookupShared(orchRunID, rest)
		}
		if v, ok := initialVars[expr]; ok {
			return v
		}
		return match
	})
}

func evalOrchCondition(cond string, orchRunID string, states map[string]OrchestrationStepState, initialVars map[string]string, lookupShared func(ns, key string) string) bool {
	cond = strings.TrimSpace(cond)
	if cond == "" {
		return true
	}
	resolved := strings.TrimSpace(interpolateOrchTemplate(cond, orchRunID, states, initialVars, lookupShared))
	if idx := strings.Index(resolved, "!="); idx >= 0 {
		left := strings.Trim(strings.TrimSpace(resolved[:idx]), `"'`)
		right := strings.Trim(strings.TrimSpace(resolved[idx+2:]), `"'`)
		return left != right
	}
	if idx := strings.Index(resolved, "=="); idx >= 0 {
		left := strings.Trim(strings.TrimSpace(resolved[:idx]), `"'`)
		right := strings.Trim(strings.TrimSpace(resolved[idx+2:]), `"'`)
		return left == right
	}
	lower := strings.ToLower(resolved)
	return lower != "" && lower != "false" && lower != "0" && lower != "no"
}

func validateOrchestrationStages(stages []OrchestrationStage) ([]OrchestrationStage, error) {
	if len(stages) == 0 || len(stages) > 20 {
		return nil, badRequest("联动编排须包含 1 至 20 个阶段")
	}
	seenSteps := map[string]bool{}
	totalSteps := 0
	out := make([]OrchestrationStage, 0, len(stages))
	for i, st := range stages {
		if len(st.Steps) == 0 || len(st.Steps) > 20 {
			return nil, badRequest(fmt.Sprintf("阶段 %d 须包含 1 至 20 个步骤", i+1))
		}
		stageID := strings.TrimSpace(st.ID)
		if stageID == "" {
			stageID = fmt.Sprintf("stage_%d", i+1)
		}
		stageName := strings.TrimSpace(st.Name)
		if stageName == "" {
			stageName = fmt.Sprintf("阶段 %d", i+1)
		}
		cleanSteps := make([]OrchestrationStep, 0, len(st.Steps))
		for j, step := range st.Steps {
			totalSteps++
			if totalSteps > 50 {
				return nil, badRequest("联动编排总步骤数不能超过 50")
			}
			sid := strings.TrimSpace(step.ID)
			if sid == "" {
				sid = fmt.Sprintf("s%d_%d", i+1, j+1)
			}
			if seenSteps[sid] {
				return nil, badRequest(fmt.Sprintf("步骤标识「%s」重复", sid))
			}
			seenSteps[sid] = true
			step.ID = sid
			step.Name = strings.TrimSpace(step.Name)
			if step.Name == "" {
				step.Name = sid
			}
			step.DeviceID = strings.TrimSpace(step.DeviceID)
			step.PluginID = strings.TrimSpace(step.PluginID)
			step.ActionID = strings.TrimSpace(step.ActionID)
			if step.DeviceID == "" || step.PluginID == "" || step.ActionID == "" {
				return nil, badRequest(fmt.Sprintf("步骤「%s」须指定目标设备、插件与任务入口", step.Name))
			}
			if step.Count <= 0 {
				step.Count = 1
			}
			if step.Count > 20 {
				return nil, badRequest(fmt.Sprintf("步骤「%s」执行次数须在 1 至 20 之间", step.Name))
			}
			onFail := strings.ToLower(strings.TrimSpace(step.OnFailure))
			if onFail == "" {
				onFail = "stop"
			}
			if onFail != "stop" && onFail != "continue" && onFail != "skip_stage" {
				return nil, badRequest(fmt.Sprintf("步骤「%s」的失败策略无效，仅支持 stop / continue / skip_stage", step.Name))
			}
			step.OnFailure = onFail
			if step.TimeoutSeconds < 0 || step.TimeoutSeconds > 86400 {
				return nil, badRequest(fmt.Sprintf("步骤「%s」超时须在 0 至 86400 秒", step.Name))
			}
			cleanSteps = append(cleanSteps, step)
		}
		out = append(out, OrchestrationStage{ID: stageID, Name: stageName, Steps: cleanSteps})
	}
	return out, nil
}

func (s *server) saveOrchestrationRecord(ctx context.Context, id, name, description string, stages []OrchestrationStage, notifyReceiverID, notifyOn string) (Orchestration, error) {
	name = strings.TrimSpace(name)
	if name == "" || len(name) > 120 {
		return Orchestration{}, badRequest("请输入 1-120 字的联动编排名称")
	}
	cleanStages, err := validateOrchestrationStages(stages)
	if err != nil {
		return Orchestration{}, err
	}
	now := time.Now()
	db := s.db.WithContext(ctx)
	if strings.TrimSpace(id) != "" {
		var existing Orchestration
		if err := db.First(&existing, "id = ?", id).Error; err != nil {
			return Orchestration{}, err
		}
		existing.Name = name
		existing.Description = shortText(strings.TrimSpace(description), 1000)
		existing.Stages = encoded(cleanStages)
		existing.NotifyReceiverID = strings.TrimSpace(notifyReceiverID)
		existing.NotifyOn = strings.TrimSpace(notifyOn)
		existing.UpdatedAt = now
		if err := db.Save(&existing).Error; err != nil {
			return Orchestration{}, err
		}
		return existing, nil
	}
	row := Orchestration{
		ID:               randomID(),
		Name:             name,
		Description:      shortText(strings.TrimSpace(description), 1000),
		Stages:           encoded(cleanStages),
		NotifyReceiverID: strings.TrimSpace(notifyReceiverID),
		NotifyOn:         strings.TrimSpace(notifyOn),
		UpdatedAt:        now,
	}
	if err := db.Create(&row).Error; err != nil {
		return Orchestration{}, err
	}
	return row, nil
}

func (s *server) startOrchestrationRun(ctx context.Context, orchID, source string, initialVars map[string]string) (OrchestrationRun, error) {
	var orch Orchestration
	if err := s.db.WithContext(ctx).First(&orch, "id = ?", strings.TrimSpace(orchID)).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return OrchestrationRun{}, badRequest("找不到指定的联动编排")
		}
		return OrchestrationRun{}, err
	}
	var stages []OrchestrationStage
	if err := json.Unmarshal(orch.Stages, &stages); err != nil || len(stages) == 0 {
		return OrchestrationRun{}, badRequest("联动编排阶段配置无效")
	}
	states := map[string]OrchestrationStepState{}
	for idx, st := range stages {
		for _, step := range st.Steps {
			states[step.ID] = OrchestrationStepState{
				StepID:     step.ID,
				StepName:   step.Name,
				StageIndex: idx + 1,
				DeviceID:   step.DeviceID,
				PluginID:   step.PluginID,
				ActionID:   step.ActionID,
				Status:     "pending",
			}
		}
	}
	if initialVars == nil {
		initialVars = map[string]string{}
	}
	now := time.Now()
	runRec := OrchestrationRun{
		ID:                randomID(),
		OrchestrationID:   orch.ID,
		OrchestrationName: orch.Name,
		Source:            source,
		Status:            "running",
		CurrentStage:      0,
		TotalStages:       len(stages),
		Stages:            orch.Stages,
		StepStates:        encoded(states),
		InitialVars:       encoded(initialVars),
		CreatedAt:         now,
		UpdatedAt:         now,
	}
	if err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if j := jobFrom(ctx); j != nil {
			if err := j.link(tx, runRec.ID); err != nil {
				return err
			}
		}
		return tx.Create(&runRec).Error
	}); err != nil {
		return OrchestrationRun{}, err
	}
	execCtx, cancel := context.WithCancel(context.Background())
	wake := s.orchestrator.register(runRec.ID, cancel)
	go s.executeOrchestrationRun(execCtx, runRec.ID, orch, stages, states, initialVars, wake)
	return runRec, nil
}

func (s *server) dispatchOrchestrationStep(ctx context.Context, orchRunID string, step OrchestrationStep, vars map[string]string) (Run, error) {
	var dev Device
	if err := s.db.WithContext(ctx).First(&dev, "id = ? AND revoked = false", step.DeviceID).Error; err != nil {
		return Run{}, fmt.Errorf("设备不存在")
	}
	if !available(dev) {
		return Run{}, fmt.Errorf("设备「%s」当前离线", dev.Name)
	}
	installed := map[string]string{}
	_ = json.Unmarshal(dev.Installed, &installed)
	ver := installed[step.PluginID]
	if ver == "" {
		return Run{}, fmt.Errorf("设备「%s」尚未安装插件 %s", dev.Name, step.PluginID)
	}
	var versionRec Version
	if err := s.db.WithContext(ctx).Select("version", "manifest").First(&versionRec, "plugin_id = ? AND version = ?", step.PluginID, ver).Error; err != nil {
		return Run{}, fmt.Errorf("找不到插件 %s@%s", step.PluginID, ver)
	}
	var manifest Manifest
	if err := json.Unmarshal(versionRec.Manifest, &manifest); err != nil {
		return Run{}, fmt.Errorf("插件清单无效")
	}
	entry := ""
	for _, t := range manifest.Tasks {
		if t.ID == step.ActionID {
			entry = t.Entry
			break
		}
	}
	if entry == "" {
		return Run{}, fmt.Errorf("插件 %s 中找不到入口 %s", step.PluginID, step.ActionID)
	}
	mergedVars := map[string]string{"orchestration_run_id": orchRunID}
	for k, v := range vars {
		mergedVars[k] = v
	}
	items := []Item{{
		Name:          step.Name,
		PluginID:      step.PluginID,
		Version:       ver,
		ActionID:      step.ActionID,
		Entry:         entry,
		Configuration: Configuration{Count: max(1, step.Count), Vars: mergedVars},
	}}
	run := Run{
		ID:                 randomID(),
		DeviceID:           dev.ID,
		Source:             "orchestration",
		Items:              encoded(items),
		Status:             "queued",
		OrchestrationRunID: orchRunID,
	}
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := enqueueRun(tx, &run, true); err != nil {
			return err
		}
		if run.Status == "waiting" {
			return nil
		}
		dispatchItems := injectSecretsIntoItems(tx, items)
		payload := gin.H{"id": run.ID, "items": dispatchItems}
		return tx.Create(&Command{
			ID:       randomID(),
			DeviceID: dev.ID,
			Kind:     "run",
			Payload:  encoded(payload),
		}).Error
	})
	if err != nil {
		return Run{}, err
	}
	return run, nil
}

func (s *server) stopChildRuns(orchRunID string) {
	var runs []Run
	if err := s.db.Where("orchestration_run_id = ? AND status IN ?", orchRunID, []string{"waiting", "queued", "running", "unconfirmed"}).Find(&runs).Error; err != nil {
		return
	}
	now := time.Now()
	for _, r := range runs {
		if r.Status == "waiting" {
			_ = s.db.Model(&Run{}).Where("id = ? AND status = 'waiting'", r.ID).Updates(map[string]any{"status": "stopped", "updated_at": now}).Error
			continue
		}
		_ = s.db.Model(&Run{}).Where("id = ? AND status IN ?", r.ID, []string{"queued", "running", "unconfirmed"}).Updates(map[string]any{"status": "stopping", "updated_at": now}).Error
		_ = s.db.Create(&Command{
			ID:       randomID(),
			DeviceID: r.DeviceID,
			Kind:     "stop",
			Payload:  encoded(gin.H{"runId": r.ID}),
		}).Error
	}
}

func (s *server) executeOrchestrationRun(
	ctx context.Context,
	orchRunID string,
	orch Orchestration,
	stages []OrchestrationStage,
	states map[string]OrchestrationStepState,
	initialVars map[string]string,
	wake chan struct{},
) {
	defer s.orchestrator.unregister(orchRunID)

	persist := func(status string, stageIdx int, errMsg string) {
		_ = s.db.Model(&OrchestrationRun{}).Where("id = ?", orchRunID).Updates(map[string]any{
			"status":        status,
			"current_stage": stageIdx,
			"step_states":   encoded(states),
			"error":         errMsg,
			"updated_at":    time.Now(),
		}).Error
	}

	lookupShared := func(ns, key string) string {
		row, ok, err := s.getSharedVarRecord(ctx, ns, key)
		if err != nil || !ok {
			return ""
		}
		return row.Value
	}

	finalStatus := "done"
	finalErr := ""

	for stageIdx, stage := range stages {
		if ctx.Err() != nil {
			finalStatus = "stopped"
			break
		}
		persist("running", stageIdx+1, "")

		type pendingStep struct {
			step     OrchestrationStep
			runID    string
			deadline time.Time
		}
		activeSteps := []pendingStep{}
		stageAborted := false
		skipRemainingStages := false

		for _, step := range stage.Steps {
			st := states[step.ID]
			if !evalOrchCondition(step.Condition, orchRunID, states, initialVars, lookupShared) {
				st.Status = "skipped"
				now := time.Now()
				st.FinishedAt = &now
				states[step.ID] = st
				continue
			}
			resolvedVars := map[string]string{}
			for k, v := range step.Vars {
				resolvedVars[k] = interpolateOrchTemplate(v, orchRunID, states, initialVars, lookupShared)
			}
			now := time.Now()
			st.StartedAt = &now
			child, err := s.dispatchOrchestrationStep(ctx, orchRunID, step, resolvedVars)
			if err != nil {
				st.Status = "failed"
				st.Error = err.Error()
				fin := time.Now()
				st.FinishedAt = &fin
				states[step.ID] = st
				if step.OnFailure == "stop" {
					stageAborted = true
					finalStatus = "failed"
					finalErr = fmt.Sprintf("阶段 %d 步骤「%s」启动失败：%s", stageIdx+1, step.Name, err.Error())
					break
				} else if step.OnFailure == "skip_stage" {
					skipRemainingStages = true
				}
				continue
			}
			st.RunID = child.ID
			st.Status = "running"
			states[step.ID] = st
			s.orchestrator.trackChild(child.ID, orchRunID)
			var dl time.Time
			if step.TimeoutSeconds > 0 {
				dl = time.Now().Add(time.Duration(step.TimeoutSeconds) * time.Second)
			}
			activeSteps = append(activeSteps, pendingStep{step: step, runID: child.ID, deadline: dl})
		}
		persist("running", stageIdx+1, finalErr)

		if stageAborted {
			s.stopChildRuns(orchRunID)
			break
		}

		// Wait for all active steps in this stage (Fan-in).
		ticker := time.NewTicker(2 * time.Second)
		for len(activeSteps) > 0 {
			if ctx.Err() != nil {
				finalStatus = "stopped"
				s.stopChildRuns(orchRunID)
				break
			}
			remaining := make([]pendingStep, 0, len(activeSteps))
			changed := false
			for _, ps := range activeSteps {
				var r Run
				if err := s.db.First(&r, "id = ?", ps.runID).Error; err != nil {
					continue
				}
				if terminal(r.Status) {
					st := states[ps.step.ID]
					st.Status = r.Status
					fin := time.Now()
					st.FinishedAt = &fin
					if len(r.Outputs) > 0 {
						var outs map[string]string
						if json.Unmarshal(r.Outputs, &outs) == nil {
							st.Outputs = outs
						}
					}
					if r.Status != "done" {
						st.Error = fmt.Sprintf("子任务以 %s 结束", r.Status)
						if ps.step.OnFailure == "stop" {
							stageAborted = true
							finalStatus = "failed"
							finalErr = fmt.Sprintf("阶段 %d 步骤「%s」执行失败（%s）", stageIdx+1, ps.step.Name, r.Status)
						} else if ps.step.OnFailure == "skip_stage" {
							skipRemainingStages = true
						}
					}
					states[ps.step.ID] = st
					changed = true
					continue
				}
				if !ps.deadline.IsZero() && time.Now().After(ps.deadline) {
					// Step timed out; stop child run and mark failed.
					_ = s.db.Create(&Command{
						ID:       randomID(),
						DeviceID: ps.step.DeviceID,
						Kind:     "stop",
						Payload:  encoded(gin.H{"runId": ps.runID}),
					}).Error
					st := states[ps.step.ID]
					st.Status = "failed"
					st.Error = fmt.Sprintf("步骤执行超过 %d 秒超时", ps.step.TimeoutSeconds)
					fin := time.Now()
					st.FinishedAt = &fin
					states[ps.step.ID] = st
					changed = true
					if ps.step.OnFailure == "stop" {
						stageAborted = true
						finalStatus = "failed"
						finalErr = fmt.Sprintf("阶段 %d 步骤「%s」超时", stageIdx+1, ps.step.Name)
					} else if ps.step.OnFailure == "skip_stage" {
						skipRemainingStages = true
					}
					continue
				}
				remaining = append(remaining, ps)
			}
			activeSteps = remaining
			if changed {
				persist("running", stageIdx+1, finalErr)
			}
			if stageAborted {
				s.stopChildRuns(orchRunID)
				break
			}
			if len(activeSteps) == 0 {
				break
			}
			select {
			case <-ctx.Done():
			case <-wake:
			case <-ticker.C:
			}
		}
		ticker.Stop()

		if finalStatus == "stopped" || stageAborted || skipRemainingStages {
			break
		}
	}

	if ctx.Err() != nil && finalStatus == "running" {
		finalStatus = "stopped"
	}
	persist(finalStatus, len(stages), finalErr)
}

func (s *server) stopOrchestrationRun(ctx context.Context, orchRunID string) error {
	var rec OrchestrationRun
	if err := s.db.WithContext(ctx).First(&rec, "id = ?", strings.TrimSpace(orchRunID)).Error; err != nil {
		return err
	}
	s.orchestrator.cancel(rec.ID)
	s.stopChildRuns(rec.ID)
	if rec.Status == "running" {
		return s.db.WithContext(ctx).Model(&rec).Updates(map[string]any{
			"status":     "stopped",
			"updated_at": time.Now(),
		}).Error
	}
	return nil
}

// REST handlers
func (s *server) listOrchestrations(c *gin.Context) {
	noStore(c)
	var rows []Orchestration
	if err := s.db.WithContext(c.Request.Context()).Order("updated_at DESC").Find(&rows).Error; report(c, err) {
		return
	}
	c.JSON(200, gin.H{"orchestrations": rows})
}

func (s *server) saveOrchestration(c *gin.Context) {
	noStore(c)
	var input struct {
		Name             string               `json:"name"`
		Description      string               `json:"description"`
		Stages           []OrchestrationStage `json:"stages"`
		NotifyReceiverID string               `json:"notifyReceiverId"`
		NotifyOn         string               `json:"notifyOn"`
	}
	if !bind(c, &input) {
		return
	}
	saved, err := s.saveOrchestrationRecord(c.Request.Context(), c.Param("id"), input.Name, input.Description, input.Stages, input.NotifyReceiverID, input.NotifyOn)
	if report(c, err) {
		return
	}
	c.JSON(200, saved)
}

func (s *server) deleteOrchestration(c *gin.Context) {
	noStore(c)
	id := strings.TrimSpace(c.Param("id"))
	if report(c, s.db.WithContext(c.Request.Context()).Delete(&Orchestration{}, "id = ?", id).Error) {
		return
	}
	c.Status(204)
}

func (s *server) triggerOrchestration(c *gin.Context) {
	noStore(c)
	var input struct {
		Vars map[string]string `json:"vars"`
	}
	_ = c.ShouldBindJSON(&input)
	runRec, err := s.startOrchestrationRun(c.Request.Context(), c.Param("id"), "web", input.Vars)
	if report(c, err) {
		return
	}
	c.JSON(200, runRec)
}

func (s *server) listOrchestrationRuns(c *gin.Context) {
	noStore(c)
	q := s.db.WithContext(c.Request.Context()).Order("created_at DESC").Limit(100)
	if oid := strings.TrimSpace(c.Query("orchestrationId")); oid != "" {
		q = q.Where("orchestration_id = ?", oid)
	}
	var rows []OrchestrationRun
	if err := q.Find(&rows).Error; report(c, err) {
		return
	}
	c.JSON(200, gin.H{"runs": rows})
}

func (s *server) getOrchestrationRun(c *gin.Context) {
	noStore(c)
	var row OrchestrationRun
	if err := s.db.WithContext(c.Request.Context()).First(&row, "id = ?", c.Param("id")).Error; report(c, err) {
		return
	}
	c.JSON(200, row)
}

func (s *server) stopOrchestrationRunHandler(c *gin.Context) {
	noStore(c)
	if report(c, s.stopOrchestrationRun(c.Request.Context(), c.Param("id"))) {
		return
	}
	c.JSON(200, gin.H{"ok": true})
}
