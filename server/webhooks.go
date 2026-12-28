package main

import (
	"encoding/json"
	"errors"
	"io"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

const webhooksSchema = `CREATE TABLE IF NOT EXISTS webhooks (
  id text PRIMARY KEY,
  name text NOT NULL,
  token_hash text NOT NULL UNIQUE,
  token_hint text NOT NULL DEFAULT '',
  device_id text NOT NULL REFERENCES devices(id) ON DELETE CASCADE,
  plugin_id text NOT NULL REFERENCES plugins(id) ON DELETE CASCADE,
  action_id text NOT NULL,
  task_name text NOT NULL DEFAULT '',
  count integer NOT NULL DEFAULT 1,
  vars jsonb NOT NULL DEFAULT '{}'::jsonb,
  enabled boolean NOT NULL DEFAULT true,
  trigger_count integer NOT NULL DEFAULT 0,
  last_triggered_at timestamptz,
  created_at timestamptz NOT NULL DEFAULT now(),
  updated_at timestamptz NOT NULL DEFAULT now()
)`

type Webhook struct {
	ID              string     `gorm:"primaryKey" json:"id"`
	Name            string     `json:"name"`
	TokenHash       string     `gorm:"column:token_hash" json:"-"`
	TokenHint       string     `gorm:"column:token_hint" json:"tokenHint"`
	DeviceID        string     `gorm:"column:device_id" json:"deviceId"`
	PluginID        string     `gorm:"column:plugin_id" json:"pluginId"`
	ActionID        string     `gorm:"column:action_id" json:"actionId"`
	OrchestrationID string     `gorm:"column:orchestration_id" json:"orchestrationId,omitempty"`
	TaskName        string     `gorm:"column:task_name" json:"taskName"`
	Count           int        `json:"count"`
	Vars            JSON       `gorm:"type:jsonb" json:"vars"`
	Enabled         bool       `json:"enabled"`
	TriggerCount    int        `gorm:"column:trigger_count" json:"triggerCount"`
	LastTriggeredAt *time.Time `gorm:"column:last_triggered_at" json:"lastTriggeredAt,omitempty"`
	CreatedAt       time.Time  `gorm:"column:created_at" json:"createdAt"`
	UpdatedAt       time.Time  `gorm:"column:updated_at" json:"updatedAt"`
}

func (Webhook) TableName() string { return "webhooks" }

func (s *server) listWebhooks(c *gin.Context) {
	noStore(c)
	var rows []Webhook
	if err := s.db.WithContext(c.Request.Context()).Order("updated_at DESC, created_at DESC").Find(&rows).Error; report(c, err) {
		return
	}
	c.JSON(200, gin.H{"webhooks": rows})
}

func (s *server) saveWebhook(c *gin.Context) {
	noStore(c)
	var input struct {
		Name            string            `json:"name"`
		DeviceID        string            `json:"deviceId"`
		PluginID        string            `json:"pluginId"`
		ActionID        string            `json:"actionId"`
		OrchestrationID string            `json:"orchestrationId"`
		TaskName        string            `json:"taskName"`
		Count           int               `json:"count"`
		Vars            map[string]string `json:"vars"`
		Enabled         *bool             `json:"enabled"`
	}
	if !bind(c, &input) {
		return
	}
	name := strings.TrimSpace(input.Name)
	deviceID := strings.TrimSpace(input.DeviceID)
	pluginID := strings.TrimSpace(input.PluginID)
	actionID := strings.TrimSpace(input.ActionID)
	orchID := strings.TrimSpace(input.OrchestrationID)
	if name == "" || len(name) > 120 {
		fail(c, 400, "请输入 1-120 字的 Webhook 名称")
		return
	}
	if orchID == "" && (deviceID == "" || pluginID == "" || actionID == "") {
		fail(c, 400, "请选择目标设备、插件与任务入口，或选择一个多设备联动编排")
		return
	}
	count := input.Count
	if count < 1 || count > 5 {
		count = 1
	}
	vars := input.Vars
	if vars == nil {
		vars = map[string]string{}
	}
	taskName := strings.TrimSpace(input.TaskName)
	if taskName == "" {
		taskName = name
	}

	db := s.db.WithContext(c.Request.Context())
	if orchID != "" {
		var orch Orchestration
		if err := db.First(&orch, "id = ?", orchID).Error; err != nil {
			fail(c, 404, "目标联动编排不存在")
			return
		}
	} else {
		var dev Device
		if err := db.First(&dev, "id = ? AND revoked = false", deviceID).Error; err != nil {
			fail(c, 404, "目标设备不存在")
			return
		}
		var plugin Plugin
		if err := db.First(&plugin, "id = ?", pluginID).Error; err != nil {
			fail(c, 404, "目标插件不存在")
			return
		}
	}

	id := strings.TrimSpace(c.Param("id"))
	now := time.Now()
	if id != "" {
		var existing Webhook
		if err := db.First(&existing, "id = ?", id).Error; err != nil {
			fail(c, 404, "Webhook 不存在")
			return
		}
		existing.Name = name
		existing.DeviceID = deviceID
		existing.PluginID = pluginID
		existing.ActionID = actionID
		existing.OrchestrationID = orchID
		existing.TaskName = taskName
		existing.Count = count
		existing.Vars = encoded(vars)
		if input.Enabled != nil {
			existing.Enabled = *input.Enabled
		}
		existing.UpdatedAt = now
		if err := db.Save(&existing).Error; report(c, err) {
			return
		}
		c.JSON(200, gin.H{"webhook": existing})
		return
	}

	rawToken := "wh_" + randomID() + randomID()
	enabled := true
	if input.Enabled != nil {
		enabled = *input.Enabled
	}
	rec := Webhook{
		ID:              randomID(),
		Name:            name,
		TokenHash:       digest(rawToken),
		TokenHint:       maskSecretValue(rawToken),
		DeviceID:        deviceID,
		PluginID:        pluginID,
		ActionID:        actionID,
		OrchestrationID: orchID,
		TaskName:        taskName,
		Count:           count,
		Vars:            encoded(vars),
		Enabled:         enabled,
		CreatedAt:       now,
		UpdatedAt:       now,
	}
	if err := db.Create(&rec).Error; report(c, err) {
		return
	}
	c.JSON(201, gin.H{"webhook": rec, "token": rawToken})
}

func (s *server) rotateWebhookToken(c *gin.Context) {
	noStore(c)
	id := strings.TrimSpace(c.Param("id"))
	db := s.db.WithContext(c.Request.Context())
	var rec Webhook
	if err := db.First(&rec, "id = ?", id).Error; err != nil {
		fail(c, 404, "Webhook 不存在")
		return
	}
	rawToken := "wh_" + randomID() + randomID()
	rec.TokenHash = digest(rawToken)
	rec.TokenHint = maskSecretValue(rawToken)
	rec.UpdatedAt = time.Now()
	if err := db.Save(&rec).Error; report(c, err) {
		return
	}
	c.JSON(200, gin.H{"webhook": rec, "token": rawToken})
}

func (s *server) deleteWebhook(c *gin.Context) {
	noStore(c)
	id := strings.TrimSpace(c.Param("id"))
	if err := s.db.WithContext(c.Request.Context()).Delete(&Webhook{}, "id = ?", id).Error; report(c, err) {
		return
	}
	c.Status(204)
}

func (s *server) triggerWebhook(c *gin.Context) {
	noStore(c)
	token := strings.TrimSpace(c.Param("token"))
	if len(token) < 12 || len(token) > 200 {
		fail(c, 404, "Webhook 不存在或已失效")
		return
	}

	var overrideVars map[string]string
	overrideCount := 0
	if c.Request.Method == "POST" && c.Request.Body != nil {
		var body struct {
			Vars  map[string]string `json:"vars"`
			Count int               `json:"count"`
		}
		if err := json.NewDecoder(httpMax(c, 64<<10)).Decode(&body); err != nil && !errors.Is(err, io.EOF) {
			fail(c, 400, "请求体 JSON 格式无效")
			return
		}
		overrideVars = body.Vars
		if body.Count > 0 {
			overrideCount = min(5, max(1, body.Count))
		}
	}

	db := s.db.WithContext(c.Request.Context())
	var wh Webhook
	if err := db.First(&wh, "token_hash = ?", digest(token)).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			fail(c, 404, "Webhook 不存在或已失效")
			return
		}
		report(c, err)
		return
	}
	if !wh.Enabled {
		fail(c, 403, "该 Webhook 已停用")
		return
	}

	if strings.TrimSpace(wh.OrchestrationID) != "" {
		mergedVars := map[string]string{}
		_ = json.Unmarshal(wh.Vars, &mergedVars)
		for k, v := range overrideVars {
			mergedVars[k] = v
		}
		orchRun, err := s.startOrchestrationRun(c.Request.Context(), wh.OrchestrationID, "webhook", mergedVars)
		if report(c, err) {
			return
		}
		now := time.Now()
		_ = db.Model(&Webhook{}).Where("id = ?", wh.ID).Updates(map[string]any{
			"trigger_count":     gorm.Expr("trigger_count + 1"),
			"last_triggered_at": now,
		}).Error
		c.JSON(200, gin.H{"ok": true, "orchestrationRunId": orchRun.ID, "status": orchRun.Status})
		return
	}

	var dev Device
	if err := db.First(&dev, "id = ? AND revoked = false", wh.DeviceID).Error; err != nil {
		fail(c, 404, "目标设备不存在")
		return
	}
	if !available(dev) {
		fail(c, 409, "目标设备当前离线")
		return
	}

	installed := map[string]string{}
	_ = json.Unmarshal(dev.Installed, &installed)
	ver := installed[wh.PluginID]
	if ver == "" {
		fail(c, 409, "目标设备尚未安装该插件")
		return
	}

	var versionRec Version
	if err := db.Select("version", "manifest").First(&versionRec, "plugin_id = ? AND version = ?", wh.PluginID, ver).Error; err != nil {
		fail(c, 404, "找不到已安装的插件版本")
		return
	}
	var manifest Manifest
	if err := json.Unmarshal(versionRec.Manifest, &manifest); err != nil {
		fail(c, 500, "插件清单无效")
		return
	}
	entry := ""
	for _, t := range manifest.Tasks {
		if t.ID == wh.ActionID {
			entry = t.Entry
			break
		}
	}
	if entry == "" {
		fail(c, 400, "找不到插件任务入口")
		return
	}

	mergedVars := map[string]string{}
	_ = json.Unmarshal(wh.Vars, &mergedVars)
	for k, v := range overrideVars {
		mergedVars[k] = v
	}

	runCount := max(1, wh.Count)
	if overrideCount > 0 {
		runCount = overrideCount
	}
	items := []Item{{
		Name:          wh.TaskName,
		PluginID:      wh.PluginID,
		Version:       ver,
		ActionID:      wh.ActionID,
		Entry:         entry,
		Configuration: Configuration{Count: runCount, Vars: mergedVars},
	}}
	dispatchItems := injectSecretsIntoItems(db, items)
	run := Run{
		ID:       randomID(),
		DeviceID: dev.ID,
		Source:   "webhook",
		Items:    encoded(items),
		Status:   "queued",
	}
	now := time.Now()
	err := db.Transaction(func(tx *gorm.DB) error {
		if err := enqueueRun(tx, &run, true); err != nil {
			return err
		}
		if err := tx.Model(&Webhook{}).Where("id = ?", wh.ID).Updates(map[string]any{
			"trigger_count":     gorm.Expr("trigger_count + 1"),
			"last_triggered_at": now,
		}).Error; err != nil {
			return err
		}
		if run.Status == "waiting" {
			return nil
		}
		return tx.Create(&Command{
			ID:       randomID(),
			DeviceID: dev.ID,
			Kind:     "run",
			Payload:  encoded(gin.H{"id": run.ID, "items": dispatchItems}),
		}).Error
	})
	if report(c, err) {
		return
	}
	c.JSON(202, gin.H{"runId": run.ID, "deviceId": dev.ID, "status": run.Status})
}
