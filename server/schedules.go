package main

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"image/jpeg"
	"io"
	"log"
	"math/big"
	"net/http"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
	_ "time/tzdata"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

type RunFailureImage struct {
	RunID     string `gorm:"primaryKey"`
	Image     []byte
	CreatedAt time.Time
}

type ScheduleHook struct {
	Type     string `json:"type"`               // "action" | "plugin"
	Action   string `json:"action,omitempty"`   // "WakeUp" | "ScreenOff"
	Pin      string `json:"pin,omitempty"`      // optional PIN or {{secret.xxx}} for WakeUp
	PluginID string `json:"pluginId,omitempty"` // target plugin for type="plugin"
	ActionID string `json:"actionId,omitempty"` // target task actionId for type="plugin"
}

func (h *ScheduleHook) validate(label string) error {
	if h == nil || strings.TrimSpace(h.Type) == "" {
		return nil
	}
	switch h.Type {
	case "action":
		if h.Action != "WakeUp" && h.Action != "ScreenOff" {
			return badRequest(label + "仅支持 WakeUp 或 ScreenOff 内置动作")
		}
		if len(h.Pin) > 128 {
			return badRequest(label + "解锁密码过长")
		}
	case "plugin":
		if strings.TrimSpace(h.PluginID) == "" || strings.TrimSpace(h.ActionID) == "" {
			return badRequest(label + "需指定插件和任务入口")
		}
	default:
		return badRequest(label + "类型无效")
	}
	return nil
}

func resolveScheduleHook(db *gorm.DB, raw *JSON, installed map[string]string) gin.H {
	if raw == nil || len(*raw) == 0 {
		return nil
	}
	var hook ScheduleHook
	if json.Unmarshal(*raw, &hook) != nil || hook.Type == "" {
		return nil
	}
	if hook.Type == "action" {
		pin := strings.TrimSpace(hook.Pin)
		if strings.HasPrefix(pin, "{{") && strings.HasSuffix(pin, "}}") {
			key := strings.TrimSpace(strings.TrimSuffix(strings.TrimPrefix(pin, "{{"), "}}"))
			if secrets := loadGlobalSecretMap(db); secrets != nil {
				if val, ok := secrets[key]; ok {
					pin = val
				}
			}
		}
		out := gin.H{"type": "action", "action": hook.Action}
		if pin != "" {
			out["pin"] = pin
		}
		return out
	}
	if hook.Type == "plugin" {
		ver := installed[hook.PluginID]
		if ver == "" {
			return nil
		}
		var v Version
		if err := db.Select("manifest").First(&v, "plugin_id = ? AND version = ?", hook.PluginID, ver).Error; err != nil {
			return nil
		}
		var m Manifest
		if json.Unmarshal(v.Manifest, &m) != nil {
			return nil
		}
		entry := ""
		for _, t := range m.Tasks {
			if t.ID == hook.ActionID {
				entry = t.Entry
				break
			}
		}
		if entry == "" {
			return nil
		}
		return gin.H{
			"type":     "plugin",
			"pluginId": hook.PluginID,
			"version":  ver,
			"entry":    entry,
		}
	}
	return nil
}

type Schedule struct {
	SchedulePolicy   `gorm:"embedded"`
	ID               string     `gorm:"primaryKey" json:"id"`
	Name             string     `json:"name"`
	Enabled          bool       `json:"enabled"`
	DeviceIDs        JSON       `json:"deviceIds"`
	PluginID         string     `json:"pluginId"`
	ActionID         string     `json:"actionId"`
	OrchestrationID  string     `gorm:"column:orchestration_id" json:"orchestrationId,omitempty"`
	TaskName         string     `json:"taskName"`
	Count            int        `json:"count"`
	TimeOfDay        string     `json:"timeOfDay"`
	TimeZone         string     `json:"timeZone"`
	Weekdays         JSON       `json:"weekdays"`
	JitterMinutes    int        `json:"jitterMinutes"`
	RetryLimit       int        `json:"retryLimit"`
	NotifyReceiverID string     `json:"notifyReceiverId"`
	NotifyOn         string     `json:"notifyOn"`
	Vars             JSON       `json:"vars"`
	PreHook          *JSON      `gorm:"column:pre_hook;type:jsonb" json:"preHook,omitempty"`
	PostHook         *JSON      `gorm:"column:post_hook;type:jsonb" json:"postHook,omitempty"`
	NextRunAt        *time.Time `json:"nextRunAt,omitempty"`
	LastRunAt        *time.Time `json:"lastRunAt,omitempty"`
	LastStatus       string     `json:"lastStatus"`
	LastError        string     `json:"lastError"`
	UpdatedAt        time.Time  `json:"updatedAt"`
}

var scheduleTimePattern = regexp.MustCompile(`^([01][0-9]|2[0-3]):([0-5][0-9])$`)

func scheduleLocation(zone string) (*time.Location, error) {
	if zone == "" {
		return time.Local, nil
	}
	if len(zone) > 100 || zone == "Local" {
		return nil, badRequest("无效的计划时区")
	}
	return time.LoadLocation(zone)
}

func computeNextScheduleRun(timeOfDay string, weekdays []int, jitterMinutes int, now time.Time) *time.Time {
	matches := scheduleTimePattern.FindStringSubmatch(timeOfDay)
	if len(matches) != 3 || len(weekdays) == 0 {
		return nil
	}
	hour, _ := strconv.Atoi(matches[1])
	minute, _ := strconv.Atoi(matches[2])
	allowed := map[time.Weekday]bool{}
	for _, w := range weekdays {
		if w >= 0 && w <= 6 {
			allowed[time.Weekday(w)] = true
		}
	}
	if len(allowed) == 0 {
		return nil
	}
	loc := now.Location()
	for offset := 0; offset <= 7; offset++ {
		day := now.AddDate(0, 0, offset)
		if !allowed[day.Weekday()] {
			continue
		}
		candidate := time.Date(day.Year(), day.Month(), day.Day(), hour, minute, 0, 0, loc)
		if candidate.Hour() != hour || candidate.Minute() != minute || !candidate.After(now) {
			continue
		}
		if jitterMinutes > 0 {
			n, _ := rand.Int(rand.Reader, big.NewInt(int64(jitterMinutes*60+1)))
			if n != nil {
				candidate = candidate.Add(time.Duration(n.Int64()) * time.Second)
			}
		}
		return &candidate
	}
	return nil
}

func (s *server) uploadFailureImage(c *gin.Context) {
	noStore(c)
	runID := c.Param("id")
	device := c.GetString("device")
	var run Run
	if report(c, s.db.Select("id", "device_id", "status").First(&run, "id = ? AND device_id = ?", runID, device).Error) {
		return
	}
	body, err := io.ReadAll(io.LimitReader(c.Request.Body, 256*1024+1))
	if err != nil || len(body) == 0 || len(body) > 256*1024 {
		fail(c, 400, "失败截图无效或超出 256 KB 限制")
		return
	}
	if _, err := jpeg.DecodeConfig(bytes.NewReader(body)); err != nil {
		fail(c, 400, "失败截图须为有效的 JPEG 图片")
		return
	}
	err = s.db.Transaction(func(tx *gorm.DB) error {
		img := RunFailureImage{RunID: runID, Image: body, CreatedAt: time.Now()}
		if err := tx.Clauses(clause.OnConflict{
			Columns:   []clause.Column{{Name: "run_id"}},
			DoUpdates: clause.AssignmentColumns([]string{"image", "created_at"}),
		}).Create(&img).Error; err != nil {
			return err
		}
		return tx.Model(&Run{}).Where("id = ?", runID).Update("has_failure_image", true).Error
	})
	if !report(c, err) {
		c.Status(204)
	}
}

func (s *server) readFailureImage(c *gin.Context) {
	noStore(c)
	var img RunFailureImage
	if report(c, s.db.First(&img, "run_id = ?", c.Param("id")).Error) {
		return
	}
	c.Data(200, "image/jpeg", img.Image)
}

func (s *server) notifyRunOutcome(run Run, lastMessage string) {
	if run.NotifyReceiverID == "" || run.NotifyOn == "" || run.NotifyOn == "never" {
		return
	}
	if run.NotifyOn == "failed" && run.Status != "failed" && run.Status != "unconfirmed" {
		return
	}
	if run.Status != "failed" && run.Status != "done" && run.Status != "unconfirmed" {
		return
	}
	var r notificationReceiver
	if s.receiverDB().First(&r, "id = ?", run.NotifyReceiverID).Error != nil {
		return
	}
	var items []Item
	_ = json.Unmarshal(run.Items, &items)
	taskTitle := "任务批次"
	if len(items) == 1 && items[0].Name != "" {
		taskTitle = items[0].Name
	} else if len(items) > 1 {
		taskTitle = fmt.Sprintf("%s 等 %d 项任务", items[0].Name, len(items))
	}
	deviceName := s.deviceDisplayName(run.DeviceID)
	durationSec := int(time.Since(run.CreatedAt).Seconds())
	if durationSec < 0 {
		durationSec = 0
	}
	statusText := "已完成"
	eventType := "run.done"
	if run.Status == "failed" {
		statusText = "执行失败"
		eventType = "run.failed"
	} else if run.Status == "unconfirmed" {
		statusText = "执行超时待核实"
		eventType = "run.unconfirmed"
	}
	var failureImg []byte
	if run.Status == "failed" && run.HasFailureImage {
		var img RunFailureImage
		if s.db.First(&img, "run_id = ?", run.ID).Error == nil {
			failureImg = img.Image
		}
	}
	summary := fmt.Sprintf("【AutoHub %s】\n设备：%s\n任务：%s\n耗时：%d 秒", statusText, deviceName, taskTitle, durationSec)
	if lastMessage != "" {
		summary += "\n结果：" + lastMessage
	}

	switch r.Transport {
	case "clawbot":
		sess, err := s.loadClawbotSession(r.ID)
		if err != nil || sess == nil || sess.BotToken == "" || sess.ContextToken == "" {
			return
		}
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		m := s.ensureClawbotManager()
		if len(failureImg) > 0 {
			_ = m.uploadAndSendImage(ctx, *sess, failureImg)
		}
		if err := m.sendText(ctx, *sess, summary); err != nil {
			s.setClawbotError(r.ID, "发送任务结果通知失败："+err.Error())
		}
	case "webhook":
		u, err := validateWebhookURL(r.URL)
		if err != nil {
			return
		}
		event := notificationEvent{
			ID:      randomID(),
			Type:    eventType,
			Device:  run.DeviceID,
			Run:     run.ID,
			Prompt:  summary,
			Expires: time.Now().Add(time.Minute),
			Mode:    "notify",
		}
		raw, err := json.Marshal(event)
		if err != nil {
			return
		}
		ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
		defer cancel()
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, u.String(), bytes.NewReader(raw))
		if err != nil {
			return
		}
		ts := strconv.FormatInt(time.Now().Unix(), 10)
		secret, _ := hex.DecodeString(s.hmacCredential(r))
		mac := hmac.New(sha256.New, secret)
		_, _ = mac.Write([]byte(ts + "\n"))
		_, _ = mac.Write(raw)
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-AutoHub-Timestamp", ts)
		req.Header.Set("X-AutoHub-Signature", "sha256="+hex.EncodeToString(mac.Sum(nil)))
		if resp, err := webhookClient(u).Do(req); err == nil {
			_ = resp.Body.Close()
		}
	case "websocket":
		s.interactive.Lock()
		rc := s.interactive.receiverClients[r.ID]
		s.interactive.Unlock()
		if rc != nil {
			_ = rc.writeJSON(notificationEvent{
				ID:      randomID(),
				Type:    eventType,
				Device:  run.DeviceID,
				Run:     run.ID,
				Prompt:  summary,
				Expires: time.Now().Add(time.Minute),
				Mode:    "notify",
			}, 4*time.Second)
		}
	}
}

func (s *server) listSchedules(c *gin.Context) {
	noStore(c)
	var rows []Schedule
	if report(c, s.db.Order("name, id").Find(&rows).Error) {
		return
	}
	c.JSON(200, rows)
}

func (s *server) saveSchedule(c *gin.Context) {
	noStore(c)
	var input struct {
		SchedulePolicy
		Name             string            `json:"name"`
		Enabled          *bool             `json:"enabled"`
		DeviceIDs        []string          `json:"deviceIds"`
		PluginID         string            `json:"pluginId"`
		ActionID         string            `json:"actionId"`
		OrchestrationID  string            `json:"orchestrationId"`
		TaskName         string            `json:"taskName"`
		Count            int               `json:"count"`
		TimeOfDay        string            `json:"timeOfDay"`
		TimeZone         string            `json:"timeZone"`
		Weekdays         []int             `json:"weekdays"`
		JitterMinutes    int               `json:"jitterMinutes"`
		RetryLimit       int               `json:"retryLimit"`
		NotifyReceiverID string            `json:"notifyReceiverId"`
		NotifyOn         string            `json:"notifyOn"`
		Vars             map[string]string `json:"vars"`
		PreHook          *ScheduleHook     `json:"preHook,omitempty"`
		PostHook         *ScheduleHook     `json:"postHook,omitempty"`
	}
	if !bind(c, &input) {
		return
	}
	if err := input.PreHook.validate("启动前钩子"); err != nil {
		fail(c, 400, err.Error())
		return
	}
	if err := input.PostHook.validate("结束后钩子"); err != nil {
		fail(c, 400, err.Error())
		return
	}
	input.Name = strings.TrimSpace(input.Name)
	input.OrchestrationID = strings.TrimSpace(input.OrchestrationID)
	if input.Name == "" || len(input.Name) > 80 {
		fail(c, 400, "请填写有效的定时计划名称")
		return
	}
	if input.OrchestrationID == "" && (len(input.DeviceIDs) == 0 || input.PluginID == "" || input.ActionID == "") {
		fail(c, 400, "请选择至少一台设备和要执行的插件任务，或选择一个多设备联动编排")
		return
	}
	if !scheduleTimePattern.MatchString(input.TimeOfDay) {
		fail(c, 400, "执行时间格式须为 HH:MM（24小时制）")
		return
	}
	if len(input.Weekdays) == 0 {
		fail(c, 400, "请至少选择一个重复星期")
		return
	}
	for _, day := range input.Weekdays {
		if day < 0 || day > 6 {
			fail(c, 400, "星期须为 0 至 6")
			return
		}
	}
	if input.Count < 1 || input.Count > 5 {
		fail(c, 400, "执行次数须为 1 至 5 次")
		return
	}
	if input.JitterMinutes < 0 || input.JitterMinutes > 60 {
		fail(c, 400, "随机抖动须在 0 至 60 分钟")
		return
	}
	if input.RetryLimit < 0 || input.RetryLimit > 2 {
		fail(c, 400, "失败自动重试次数须在 0 至 2 次")
		return
	}
	if input.NotifyOn == "" {
		input.NotifyOn = "failed"
	}
	if input.NotifyOn != "never" && input.NotifyOn != "failed" && input.NotifyOn != "always" {
		fail(c, 400, "无效的通知时机")
		return
	}
	enabled := true
	if input.Enabled != nil {
		enabled = *input.Enabled
	}
	loc, zoneErr := scheduleLocation(input.TimeZone)
	if zoneErr != nil {
		fail(c, 400, "无效的计划时区")
		return
	}
	var nextRun *time.Time
	if enabled {
		nextRun = computeNextScheduleRun(input.TimeOfDay, input.Weekdays, input.JitterMinutes, time.Now().In(loc))
	}
	var preHookJSON, postHookJSON *JSON
	if input.PreHook != nil && input.PreHook.Type != "" {
		j := encoded(input.PreHook)
		preHookJSON = &j
	}
	if input.PostHook != nil && input.PostHook.Type != "" {
		j := encoded(input.PostHook)
		postHookJSON = &j
	}
	id := c.Param("id")
	if input.DeviceIDs == nil {
		input.DeviceIDs = []string{}
	}
	sched := Schedule{
		SchedulePolicy:   input.SchedulePolicy,
		ID:               id,
		Name:             input.Name,
		Enabled:          enabled,
		DeviceIDs:        encoded(input.DeviceIDs),
		PluginID:         input.PluginID,
		ActionID:         input.ActionID,
		OrchestrationID:  input.OrchestrationID,
		TaskName:         strings.TrimSpace(input.TaskName),
		Count:            input.Count,
		TimeOfDay:        input.TimeOfDay,
		TimeZone:         input.TimeZone,
		Weekdays:         encoded(input.Weekdays),
		JitterMinutes:    input.JitterMinutes,
		RetryLimit:       input.RetryLimit,
		NotifyReceiverID: input.NotifyReceiverID,
		NotifyOn:         input.NotifyOn,
		Vars:             encoded(input.Vars),
		PreHook:          preHookJSON,
		PostHook:         postHookJSON,
		NextRunAt:        nextRun,
		UpdatedAt:        time.Now(),
	}
	if err := sched.validate(); report(c, err) {
		return
	}
	if sched.TaskName == "" {
		sched.TaskName = sched.Name
	}
	var err error
	if id == "" {
		sched.ID = randomID()
		err = s.persistSchedule(&sched, true)
	} else {
		var existing Schedule
		if report(c, s.db.First(&existing, "id = ?", id).Error) {
			return
		}
		sched.LastRunAt = existing.LastRunAt
		sched.LastStatus = existing.LastStatus
		sched.LastError = existing.LastError
		err = s.persistSchedule(&sched, false)
	}
	if err != nil {
		var invalid badRequest
		if errors.As(err, &invalid) {
			fail(c, 400, invalid.Error())
		} else if errors.Is(err, gorm.ErrRecordNotFound) {
			fail(c, 409, "插件或前置计划已不存在，请刷新后重试")
		} else {
			fail(c, 409, "保存定时计划失败，请检查名称是否重复")
		}
		return
	}
	c.JSON(200, sched)
}

func (s *server) persistSchedule(sched *Schedule, create bool) error {
	return s.db.Transaction(func(tx *gorm.DB) error {
		if err := tx.Exec("SELECT pg_advisory_xact_lock(760322)").Error; err != nil {
			return err
		}
		if err := sched.checkDependency(tx); err != nil {
			return err
		}
		var plugin Plugin
		if err := tx.Clauses(clause.Locking{Strength: "SHARE"}).Select("id").First(&plugin, "id = ?", sched.PluginID).Error; err != nil {
			return err
		}
		if create {
			return tx.Create(sched).Error
		}
		res := tx.Model(&Schedule{}).Where("id=?", sched.ID).Select("*").Omit("id", "last_run_at", "last_status", "last_error").Updates(sched)
		if res.Error == nil && res.RowsAffected == 0 {
			return gorm.ErrRecordNotFound
		}
		return res.Error
	})
}

func (s *server) deleteSchedule(c *gin.Context) {
	noStore(c)
	if report(c, s.db.Transaction(func(tx *gorm.DB) error {
		if err := tx.Exec("SELECT pg_advisory_xact_lock(760322)").Error; err != nil {
			return err
		}
		id := c.Param("id")
		var count int64
		if err := tx.Model(&Schedule{}).Where("depends_on=?", id).Count(&count).Error; err != nil {
			return err
		}
		if count > 0 {
			return workflowConflict("请先解除其他计划对此计划的依赖")
		}
		if err := tx.Model(&Run{}).Where("schedule_id=? AND status='waiting'", id).Count(&count).Error; err != nil {
			return err
		}
		if count > 0 {
			return workflowConflict("请先取消排队中的计划任务")
		}
		return tx.Delete(&Schedule{}, "id=?", id).Error
	})) {
		return
	}
	c.Status(204)
}

func (s *server) triggerScheduleNow(c *gin.Context) {
	noStore(c)
	var sched Schedule
	if report(c, s.db.First(&sched, "id = ?", c.Param("id")).Error) {
		return
	}
	if strings.TrimSpace(sched.OrchestrationID) != "" {
		var schedVars map[string]string
		_ = json.Unmarshal(sched.Vars, &schedVars)
		orchRun, err := s.startOrchestrationRun(c.Request.Context(), sched.OrchestrationID, "schedule", schedVars)
		if report(c, err) {
			return
		}
		now := time.Now()
		_ = s.db.Model(&sched).Updates(map[string]any{"last_run_at": now, "last_status": "started", "last_error": ""}).Error
		c.JSON(200, gin.H{"started": 1, "skipped": []string{}, "orchestrationRunId": orchRun.ID})
		return
	}
	var started int
	var skipped []string
	err := s.db.WithContext(c.Request.Context()).Transaction(func(tx *gorm.DB) error {
		var err error
		started, skipped, err = dispatchSchedule(tx, sched)
		return err
	})
	if report(c, err) {
		return
	}
	c.JSON(200, gin.H{"started": started, "skipped": skipped})
}

// Commit the occurrence, its commands and the next deadline together. A crash
// before commit leaves the old deadline due for the next poll.
func (s *server) dispatchDue(ctx context.Context, sched Schedule, now time.Time) error {
	var orchToStart string
	var orchVars map[string]string
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var current Schedule
		err := tx.Clauses(clause.Locking{Strength: "UPDATE", Options: "SKIP LOCKED"}).Where("id=? AND enabled AND next_run_at=? AND next_run_at<=?", sched.ID, sched.NextRunAt, now).First(&current).Error
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil
		}
		if err != nil {
			return err
		}
		var weekdays []int
		if err := json.Unmarshal(current.Weekdays, &weekdays); err != nil {
			return err
		}
		loc, err := scheduleLocation(current.TimeZone)
		if err != nil {
			return err
		}
		next := computeNextScheduleRun(current.TimeOfDay, weekdays, current.JitterMinutes, now.In(loc))
		if next == nil {
			return badRequest("无法计算下次执行时间")
		}
		if current.missed(now) {
			return tx.Model(&current).Updates(map[string]any{"last_run_at": now, "last_status": "skipped", "last_error": "已超过补偿窗口", "next_run_at": next}).Error
		}
		if strings.TrimSpace(current.OrchestrationID) != "" {
			orchToStart = current.OrchestrationID
			_ = json.Unmarshal(current.Vars, &orchVars)
			return tx.Model(&current).Updates(map[string]any{"last_run_at": now, "last_status": "started", "last_error": "", "next_run_at": next}).Error
		}
		if _, _, err := dispatchSchedule(tx, current); err != nil {
			return err
		}
		return tx.Model(&current).Update("next_run_at", next).Error
	})
	if err != nil {
		return err
	}
	if orchToStart != "" {
		if _, startErr := s.startOrchestrationRun(ctx, orchToStart, "schedule", orchVars); startErr != nil {
			_ = s.db.WithContext(ctx).Model(&Schedule{}).Where("id = ?", sched.ID).Updates(map[string]any{"last_status": "failed", "last_error": shortText(startErr.Error(), 300)}).Error
		}
	}
	return nil
}

func dispatchSchedule(db *gorm.DB, sched Schedule) (int, []string, error) {
	var deviceIDs []string
	if err := json.Unmarshal(sched.DeviceIDs, &deviceIDs); err != nil {
		return 0, nil, err
	}
	sort.Strings(deviceIDs)
	var versions []Version
	if err := db.Select("version", "manifest").Where("plugin_id = ?", sched.PluginID).Order("created_at DESC").Find(&versions).Error; err != nil {
		return 0, nil, err
	}
	started := 0
	var skipped []string
	now := time.Now()
	for i, devID := range deviceIDs {
		if i > 0 && deviceIDs[i-1] == devID {
			continue
		}
		var dev Device
		if err := db.Clauses(clause.Locking{Strength: "SHARE"}).First(&dev, "id = ? AND revoked = false", devID).Error; err != nil {
			if !errors.Is(err, gorm.ErrRecordNotFound) {
				return 0, nil, err
			}
			skipped = append(skipped, devID+":设备不存在")
			continue
		}
		if !available(dev) {
			skipped = append(skipped, dev.Name+":设备离线")
			continue
		}
		if reason, err := sched.blocked(db, dev.ID, now); err != nil {
			return 0, nil, err
		} else if reason != "" {
			skipped = append(skipped, dev.Name+"："+reason)
			continue
		}
		installed := map[string]string{}
		_ = json.Unmarshal(dev.Installed, &installed)
		ver := installed[sched.PluginID]
		if ver == "" {
			skipped = append(skipped, dev.Name+":未安装插件")
			continue
		}
		var entry string
		for _, v := range versions {
			if v.Version != ver {
				continue
			}
			var m Manifest
			if json.Unmarshal(v.Manifest, &m) == nil {
				for _, t := range m.Tasks {
					if t.ID == sched.ActionID {
						entry = t.Entry
						break
					}
				}
			}
		}
		if entry == "" {
			skipped = append(skipped, dev.Name+":找不到插件任务入口")
			continue
		}
		var schedVars map[string]string
		_ = json.Unmarshal(sched.Vars, &schedVars)
		items := []Item{{
			Name:          sched.TaskName,
			PluginID:      sched.PluginID,
			Version:       ver,
			ActionID:      sched.ActionID,
			Entry:         entry,
			Configuration: Configuration{Count: sched.Count, Vars: schedVars},
		}}
		run := Run{
			ID:               randomID(),
			DeviceID:         dev.ID,
			Source:           "schedule",
			Items:            encoded(items),
			Status:           "queued",
			NotifyReceiverID: sched.NotifyReceiverID,
			NotifyOn:         sched.NotifyOn,
			ScheduleID:       sched.ID,
			Priority:         sched.Priority,
		}
		dispatchItems := injectSecretsIntoItems(db, items)
		payload := gin.H{"id": run.ID, "items": dispatchItems}
		if pre := resolveScheduleHook(db, sched.PreHook, installed); pre != nil {
			payload["preHook"] = pre
		}
		if post := resolveScheduleHook(db, sched.PostHook, installed); post != nil {
			payload["postHook"] = post
		}
		err := db.Transaction(func(tx *gorm.DB) error {
			if err := enqueueRun(tx, &run, sched.ConflictPolicy == "queue"); err != nil {
				return err
			}
			if run.Status == "waiting" {
				return nil
			}
			return tx.Create(&Command{
				ID:       randomID(),
				DeviceID: dev.ID,
				Kind:     "run",
				Payload:  encoded(payload),
			}).Error
		})
		if err != nil {
			var busy workflowConflict
			if !errors.As(err, &busy) {
				return 0, nil, err
			}
			skipped = append(skipped, dev.Name+"："+busy.Error())
			continue
		}
		started++
	}
	status := "ok"
	lastErr := ""
	if len(skipped) > 0 {
		lastErr = strings.Join(skipped, "；")
		if started == 0 {
			status = "skipped"
		} else {
			status = "partial"
		}
	}
	err := db.Model(&Schedule{}).Where("id = ?", sched.ID).Updates(map[string]any{
		"last_run_at": now,
		"last_status": status,
		"last_error":  lastErr,
		"updated_at":  now,
	}).Error
	return started, skipped, err
}

func (s *server) startBackgroundLoops(ctx context.Context) {
	go func() {
		ticker := time.NewTicker(15 * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case now := <-ticker.C:
				var due []Schedule
				if err := s.db.Where("enabled = true AND next_run_at IS NOT NULL AND next_run_at <= ?", now).Order("priority DESC,next_run_at,id").Find(&due).Error; err != nil {
					continue
				}
				for _, sched := range due {
					if err := s.dispatchDue(ctx, sched, now); err != nil {
						log.Printf("schedule dispatch %s rolled back: %v", sched.ID, err)
					}
				}
				s.retryFailedScheduledRuns()
			}
		}
	}()
	go func() {
		ticker := time.NewTicker(time.Minute)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				s.timeoutStaleRuns()
				s.checkDeviceOfflineAlerts()
			}
		}
	}()
	go func() {
		ticker := time.NewTicker(time.Hour)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				s.pruneOldRuns()
			}
		}
	}()
}

func (s *server) pruneOldRuns() {
	if err := s.db.Transaction(func(tx *gorm.DB) error { return pruneBatch(tx, time.Now()) }); err != nil {
		log.Printf("history cleanup failed: %v", err)
	}
}
