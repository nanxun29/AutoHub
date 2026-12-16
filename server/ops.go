package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

func (s *server) rerunRun(c *gin.Context) {
	noStore(c)
	oldID := strings.TrimSpace(c.Param("id"))
	var prev Run
	if report(c, s.db.WithContext(c.Request.Context()).First(&prev, "id = ?", oldID).Error) {
		return
	}
	if strings.Contains(string(prev.Items), `"draftPackageId"`) {
		fail(c, 400, "草稿热调试记录不支持直接重跑，请在节点编辑器中重新发起热调试")
		return
	}
	var items []Item
	if err := json.Unmarshal(prev.Items, &items); err != nil || len(items) == 0 {
		fail(c, 400, "历史执行记录缺少可重跑的任务项")
		return
	}
	run := Run{
		ID:               randomID(),
		DeviceID:         prev.DeviceID,
		Source:           "rerun",
		Items:            prev.Items,
		Status:           "queued",
		NotifyReceiverID: prev.NotifyReceiverID,
		NotifyOn:         prev.NotifyOn,
	}
	err := s.db.WithContext(c.Request.Context()).Transaction(func(tx *gorm.DB) error {
		var device Device
		if err := tx.Clauses(clause.Locking{Strength: "SHARE"}).First(&device, "id = ? AND revoked = false", prev.DeviceID).Error; err != nil {
			return err
		}
		if !available(device) {
			return badRequest("设备离线")
		}
		var activeCount int64
		if err := tx.Model(&Run{}).Where("device_id = ? AND status IN ?", prev.DeviceID, []string{"queued", "running", "stopping"}).Count(&activeCount).Error; err != nil {
			return err
		}
		if activeCount > 0 {
			return badRequest("设备已有正在执行的任务")
		}
		if err := tx.Create(&run).Error; err != nil {
			return err
		}
		return tx.Create(&Command{
			ID:       randomID(),
			DeviceID: prev.DeviceID,
			Kind:     "run",
			Payload:  encoded(gin.H{"id": run.ID, "items": items}),
		}).Error
	})
	if report(c, err) {
		return
	}
	c.JSON(200, run)
}

func (s *server) stopAllRuns(c *gin.Context) {
	noStore(c)
	force := c.Query("force") == "1" || c.Query("force") == "true"
	var activeRuns []Run
	if err := s.db.WithContext(c.Request.Context()).Where("status IN ?", []string{"queued", "running", "stopping"}).Find(&activeRuns).Error; err != nil {
		internal(c, err)
		return
	}
	stopped := 0
	now := time.Now()
	for _, run := range activeRuns {
		err := s.db.WithContext(c.Request.Context()).Transaction(func(tx *gorm.DB) error {
			if force {
				if err := tx.Model(&Run{}).Where("id = ?", run.ID).Updates(map[string]any{"status": "stopped", "updated_at": now}).Error; err != nil {
					return err
				}
				var lastSeq int
				_ = tx.Model(&RunEvent{}).Where("run_id = ?", run.ID).Select("COALESCE(MAX(sequence), 0)").Scan(&lastSeq).Error
				return tx.Create(&RunEvent{
					DeviceID:    run.DeviceID,
					RunID:       run.ID,
					Sequence:    lastSeq + 1,
					Status:      "stopped",
					CurrentItem: run.CurrentItem,
					Progress:    run.Progress,
					Message:     "管理员批量强制停止任务",
					CreatedAt:   now,
				}).Error
			}
			if err := tx.Model(&Run{}).Where("id = ?", run.ID).Updates(map[string]any{"status": "stopping", "updated_at": now}).Error; err != nil {
				return err
			}
			return tx.Create(&Command{
				ID:       randomID(),
				DeviceID: run.DeviceID,
				Kind:     "stop",
				Payload:  encoded(gin.H{"runId": run.ID}),
			}).Error
		})
		if err == nil {
			stopped++
		}
	}
	c.JSON(200, gin.H{"stopped": stopped, "total": len(activeRuns)})
}

func (s *server) batchInstallPlugin(c *gin.Context) {
	noStore(c)
	var input struct {
		DeviceIDs []string `json:"deviceIds"`
		PluginID  string   `json:"pluginId"`
		Version   string   `json:"version"`
	}
	if !bind(c, &input) {
		return
	}
	if len(input.DeviceIDs) == 0 || len(input.DeviceIDs) > 100 || input.PluginID == "" || input.Version == "" {
		fail(c, 400, "请选择至少一台设备及有效的插件版本")
		return
	}
	var version Version
	if report(c, s.db.WithContext(c.Request.Context()).First(&version, "plugin_id = ? AND version = ?", input.PluginID, input.Version).Error) {
		return
	}
	var devices []Device
	if err := s.db.WithContext(c.Request.Context()).Where("id IN ? AND revoked = false", input.DeviceIDs).Find(&devices).Error; err != nil {
		internal(c, err)
		return
	}
	needsWidgetV2 := archiveHasMarker(version.Archive, widgetV2Marker)
	needsWidget := archiveHasMarker(version.Archive, widgetMarker)
	needsInteractive := archiveHasMarker(version.Archive, interactiveMarker)
	queued := 0
	var skipped []string
	for _, dev := range devices {
		if !available(dev) {
			skipped = append(skipped, dev.Name+":离线")
			continue
		}
		if (needsWidgetV2 && !s.widgets.advanced(dev.ID)) || (needsWidget && !s.widgets.supports(dev.ID)) {
			skipped = append(skipped, dev.Name+":客户端版本不支持控件识别")
			continue
		}
		if needsInteractive && !s.interactive.supports(dev.ID) {
			skipped = append(skipped, dev.Name+":客户端版本不支持人工处理")
			continue
		}
		err := s.db.WithContext(c.Request.Context()).Create(&Command{
			ID:       randomID(),
			DeviceID: dev.ID,
			Kind:     "install",
			Payload:  encoded(gin.H{"pluginId": version.PluginID, "version": version.Version, "signature": version.Signature}),
		}).Error
		if err != nil {
			skipped = append(skipped, dev.Name+":下发失败")
			continue
		}
		queued++
	}
	c.JSON(200, gin.H{"queued": queued, "skipped": skipped})
}

func (s *server) downloadPluginVersion(c *gin.Context) {
	noStore(c)
	id := strings.TrimSpace(c.Param("id"))
	ver := strings.TrimSpace(c.Param("version"))
	var row Version
	if report(c, s.db.WithContext(c.Request.Context()).First(&row, "plugin_id = ? AND version = ?", id, ver).Error) {
		return
	}
	filename := fmt.Sprintf("%s-%s.zip", row.PluginID, row.Version)
	c.Header("Content-Disposition", fmt.Sprintf("attachment; filename=%q", filename))
	c.Data(200, "application/zip", row.Archive)
}

func (s *server) exportConfigBackup(c *gin.Context) {
	noStore(c)
	includeSecrets := c.Query("includeSecrets") == "1" || c.Query("includeSecrets") == "true"
	var receivers []notificationReceiver
	var aiConfigs []AIConfig
	var schedules []Schedule
	if err := s.db.WithContext(c.Request.Context()).Find(&receivers).Error; err != nil {
		internal(c, err)
		return
	}
	if err := s.db.WithContext(c.Request.Context()).Find(&aiConfigs).Error; err != nil {
		internal(c, err)
		return
	}
	if err := s.db.WithContext(c.Request.Context()).Find(&schedules).Error; err != nil {
		internal(c, err)
		return
	}
	type backupAI struct {
		ID        string `json:"id"`
		Name      string `json:"name"`
		BaseURL   string `json:"baseUrl"`
		APIKey    string `json:"apiKey,omitempty"`
		Model     string `json:"model"`
		Vision    bool   `json:"vision"`
		IsDefault bool   `json:"isDefault"`
	}
	type backupReceiver struct {
		ID        string `json:"id"`
		Name      string `json:"name"`
		Transport string `json:"transport"`
		URL       string `json:"url"`
		Secret    string `json:"secret,omitempty"`
		TokenHash string `json:"-"`
	}
	aiOut := make([]backupAI, 0, len(aiConfigs))
	for _, a := range aiConfigs {
		key := ""
		if includeSecrets {
			key = a.APIKey
		}
		aiOut = append(aiOut, backupAI{ID: a.ID, Name: a.Name, BaseURL: a.BaseURL, APIKey: key, Model: a.Model, Vision: a.Vision, IsDefault: a.IsDefault})
	}
	recOut := make([]backupReceiver, 0, len(receivers))
	for _, r := range receivers {
		sec := ""
		if includeSecrets {
			sec = r.Credential
		}
		recOut = append(recOut, backupReceiver{ID: r.ID, Name: r.Name, Transport: r.Transport, URL: r.URL, Secret: sec})
	}
	c.Header("Content-Disposition", fmt.Sprintf("attachment; filename=\"autohub-config-%s.json\"", time.Now().Format("20060102-150405")))
	c.JSON(200, gin.H{
		"version":         1,
		"exportedAt":      time.Now(),
		"includesSecrets": includeSecrets,
		"receivers":       recOut,
		"aiConfigs":       aiOut,
		"schedules":       schedules,
	})
}

func (s *server) importConfigBackup(c *gin.Context) {
	noStore(c)
	c.Request.Body = httpMax(c, 2<<20)
	var input struct {
		Receivers []struct {
			ID        string `json:"id"`
			Name      string `json:"name"`
			Transport string `json:"transport"`
			URL       string `json:"url"`
			Secret    string `json:"secret"`
		} `json:"receivers"`
		AIConfigs []struct {
			ID        string `json:"id"`
			Name      string `json:"name"`
			BaseURL   string `json:"baseUrl"`
			APIKey    string `json:"apiKey"`
			Model     string `json:"model"`
			Vision    bool   `json:"vision"`
			IsDefault bool   `json:"isDefault"`
		} `json:"aiConfigs"`
		Schedules []Schedule `json:"schedules"`
	}
	if c.ShouldBindJSON(&input) != nil {
		fail(c, 400, "备份 JSON 格式无效")
		return
	}
	importedReceivers := 0
	importedAI := 0
	importedSchedules := 0
	err := s.db.WithContext(c.Request.Context()).Transaction(func(tx *gorm.DB) error {
		now := time.Now()
		for _, r := range input.Receivers {
			name := strings.TrimSpace(r.Name)
			transport := strings.TrimSpace(r.Transport)
			if name == "" || (transport != "webhook" && transport != "websocket" && transport != "clawbot") {
				continue
			}
			id := strings.TrimSpace(r.ID)
			if id == "" {
				id = randomID()
			}
			var existing notificationReceiver
			found := tx.First(&existing, "id = ?", id).Error == nil
			cred := strings.TrimSpace(r.Secret)
			if cred == "" && found {
				cred = existing.Credential
			}
			rec := notificationReceiver{
				ID:         id,
				Name:       name,
				Transport:  transport,
				URL:        strings.TrimSpace(r.URL),
				Credential: cred,
				UpdatedAt:  now,
			}
			if err := tx.Clauses(clause.OnConflict{UpdateAll: true}).Create(&rec).Error; err != nil {
				return err
			}
			importedReceivers++
		}
		for _, a := range input.AIConfigs {
			if strings.TrimSpace(a.Name) == "" || !validAIBaseURL(a.BaseURL) || strings.TrimSpace(a.Model) == "" {
				continue
			}
			id := strings.TrimSpace(a.ID)
			if id == "" {
				id = randomID()
			}
			var existing AIConfig
			found := tx.First(&existing, "id = ?", id).Error == nil
			key := strings.TrimSpace(a.APIKey)
			if key == "" && found {
				key = existing.APIKey
			}
			rec := AIConfig{
				ID:        id,
				Name:      strings.TrimSpace(a.Name),
				BaseURL:   strings.TrimRight(strings.TrimSpace(a.BaseURL), "/"),
				APIKey:    key,
				Model:     strings.TrimSpace(a.Model),
				Vision:    a.Vision,
				IsDefault: a.IsDefault,
				UpdatedAt: now,
			}
			if err := tx.Clauses(clause.OnConflict{UpdateAll: true}).Create(&rec).Error; err != nil {
				return err
			}
			importedAI++
		}
		for _, sc := range input.Schedules {
			if strings.TrimSpace(sc.Name) == "" || sc.PluginID == "" || sc.ActionID == "" || !scheduleTimePattern.MatchString(sc.TimeOfDay) {
				continue
			}
			if sc.ID == "" {
				sc.ID = randomID()
			}
			if len(sc.Vars) == 0 {
				sc.Vars = JSON("{}")
			}
			var weekdays []int
			_ = json.Unmarshal(sc.Weekdays, &weekdays)
			sc.NextRunAt = nil
			if sc.Enabled {
				sc.NextRunAt = computeNextScheduleRun(sc.TimeOfDay, weekdays, sc.JitterMinutes, now)
			}
			sc.UpdatedAt = now
			if err := tx.Clauses(clause.OnConflict{UpdateAll: true}).Create(&sc).Error; err != nil {
				return err
			}
			importedSchedules++
		}
		return nil
	})
	if report(c, err) {
		return
	}
	c.JSON(200, gin.H{"importedReceivers": importedReceivers, "importedAiConfigs": importedAI, "importedSchedules": importedSchedules})
}

func (s *server) selfUpdateDevice(c *gin.Context) {
	noStore(c)
	deviceID := strings.TrimSpace(c.Param("device"))
	var input struct {
		URL string `json:"url"`
	}
	if !bind(c, &input) {
		return
	}
	u, err := url.Parse(strings.TrimSpace(input.URL))
	if err != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https") || len(input.URL) > 1024 {
		fail(c, 400, "请填写有效的 http/https APK 下载地址")
		return
	}
	err = s.db.WithContext(c.Request.Context()).Transaction(func(tx *gorm.DB) error {
		var device Device
		if err := tx.First(&device, "id = ? AND revoked = false", deviceID).Error; err != nil {
			return err
		}
		if !available(device) {
			return badRequest("设备离线")
		}
		return tx.Create(&Command{
			ID:       randomID(),
			DeviceID: device.ID,
			Kind:     "selfUpdate",
			Payload:  encoded(gin.H{"url": strings.TrimSpace(input.URL)}),
		}).Error
	})
	if report(c, err) {
		return
	}
	c.JSON(200, gin.H{"status": "queued"})
}

var proxyHTTPClient = &http.Client{Timeout: 30 * time.Second}

func (s *server) deviceHTTPProxy(c *gin.Context) {
	noStore(c)
	c.Request.Body = httpMax(c, 512<<10)
	var req struct {
		Method         string            `json:"method"`
		URL            string            `json:"url"`
		Headers        map[string]string `json:"headers"`
		Body           string            `json:"body"`
		TimeoutSeconds int               `json:"timeoutSeconds"`
	}
	if c.ShouldBindJSON(&req) != nil {
		fail(c, 400, "HTTP 请求参数无效")
		return
	}
	method := strings.ToUpper(strings.TrimSpace(req.Method))
	if method == "" {
		method = http.MethodGet
	}
	switch method {
	case http.MethodGet, http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete:
	default:
		fail(c, 400, "不支持的 HTTP 方法")
		return
	}
	u, err := url.Parse(strings.TrimSpace(req.URL))
	if err != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https") {
		fail(c, 400, "HTTP 请求地址无效")
		return
	}
	timeout := req.TimeoutSeconds
	if timeout <= 0 {
		timeout = 15
	}
	if timeout > 30 {
		timeout = 30
	}
	ctx, cancel := context.WithTimeout(c.Request.Context(), time.Duration(timeout)*time.Second)
	defer cancel()
	var bodyReader io.Reader
	if req.Body != "" && method != http.MethodGet {
		bodyReader = bytes.NewBufferString(req.Body)
	}
	httpReq, err := http.NewRequestWithContext(ctx, method, u.String(), bodyReader)
	if err != nil {
		fail(c, 400, err.Error())
		return
	}
	for k, v := range req.Headers {
		if strings.TrimSpace(k) != "" {
			httpReq.Header.Set(k, v)
		}
	}
	resp, err := proxyHTTPClient.Do(httpReq)
	if err != nil {
		fail(c, 502, "外部 HTTP 请求失败："+err.Error())
		return
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 512<<10))
	c.JSON(200, gin.H{
		"statusCode": resp.StatusCode,
		"ok":         resp.StatusCode >= 200 && resp.StatusCode < 300,
		"body":       string(raw),
	})
}

func (s *server) staleRunTimeout() time.Duration {
	if raw := strings.TrimSpace(os.Getenv("AUTOHUB_STALE_RUN_MINUTES")); raw != "" {
		if mins, err := strconv.Atoi(raw); err == nil && mins >= 1 && mins <= 1440 {
			return time.Duration(mins) * time.Minute
		}
	}
	return 10 * time.Minute
}

func (s *server) timeoutStaleRuns() {
	cutoff := time.Now().Add(-s.staleRunTimeout())
	var stale []Run
	if err := s.db.Where("status IN ? AND updated_at < ?", []string{"queued", "running", "stopping"}, cutoff).Find(&stale).Error; err != nil {
		return
	}
	now := time.Now()
	for _, run := range stale {
		err := s.db.Transaction(func(tx *gorm.DB) error {
			res := tx.Model(&Run{}).Where("id = ? AND status IN ?", run.ID, []string{"queued", "running", "stopping"}).
				Updates(map[string]any{"status": "failed", "updated_at": now})
			if res.Error != nil || res.RowsAffected == 0 {
				return res.Error
			}
			var lastSeq int
			_ = tx.Model(&RunEvent{}).Where("run_id = ?", run.ID).Select("COALESCE(MAX(sequence), 0)").Scan(&lastSeq).Error
			return tx.Create(&RunEvent{
				DeviceID:    run.DeviceID,
				RunID:       run.ID,
				Sequence:    lastSeq + 1,
				Status:      "failed",
				CurrentItem: run.CurrentItem,
				Progress:    run.Progress,
				Message:     "设备长时间未回报执行状态，服务端已自动超时终止",
				CreatedAt:   now,
			}).Error
		})
		if err == nil {
			run.Status = "failed"
			log.Printf("auto-timed out stale run %s on device %s", run.ID, run.DeviceID)
			go s.notifyRunOutcome(run, "设备长时间未回报执行状态，服务端已自动超时终止")
		}
	}
}

func (s *server) retryFailedScheduledRuns() {
	now := time.Now()
	retryAfter := now.Add(-3 * time.Minute)
	retryWindow := now.Add(-30 * time.Minute)
	var failed []Run
	if err := s.db.Where("status = ? AND schedule_id <> '' AND updated_at <= ? AND updated_at >= ?", "failed", retryAfter, retryWindow).Find(&failed).Error; err != nil {
		return
	}
	for _, prev := range failed {
		var sched Schedule
		if err := s.db.First(&sched, "id = ? AND enabled = true", prev.ScheduleID).Error; err != nil {
			continue
		}
		if prev.RetryAttempt >= sched.RetryLimit {
			continue
		}
		var newer int64
		if err := s.db.Model(&Run{}).Where("schedule_id = ? AND device_id = ? AND created_at > ?", prev.ScheduleID, prev.DeviceID, prev.CreatedAt).Count(&newer).Error; err != nil || newer > 0 {
			continue
		}
		var items []Item
		if err := json.Unmarshal(prev.Items, &items); err != nil || len(items) == 0 {
			continue
		}
		retryRun := Run{
			ID:               randomID(),
			DeviceID:         prev.DeviceID,
			Source:           "schedule-retry",
			Items:            prev.Items,
			Status:           "queued",
			NotifyReceiverID: prev.NotifyReceiverID,
			NotifyOn:         prev.NotifyOn,
			ScheduleID:       prev.ScheduleID,
			RetryAttempt:     prev.RetryAttempt + 1,
		}
		err := s.db.Transaction(func(tx *gorm.DB) error {
			var dev Device
			if err := tx.Clauses(clause.Locking{Strength: "SHARE"}).First(&dev, "id = ? AND revoked = false", prev.DeviceID).Error; err != nil {
				return err
			}
			if !available(dev) {
				return badRequest("设备离线")
			}
			var busy int64
			if err := tx.Model(&Run{}).Where("device_id = ? AND status IN ?", prev.DeviceID, []string{"queued", "running", "stopping"}).Count(&busy).Error; err != nil {
				return err
			}
			if busy > 0 {
				return badRequest("设备忙")
			}
			if err := tx.Create(&retryRun).Error; err != nil {
				return err
			}
			return tx.Create(&Command{
				ID:       randomID(),
				DeviceID: prev.DeviceID,
				Kind:     "run",
				Payload:  encoded(gin.H{"id": retryRun.ID, "items": items}),
			}).Error
		})
		if err == nil {
			log.Printf("scheduled retry #%d started for schedule %s on device %s (run %s)", retryRun.RetryAttempt, sched.ID, prev.DeviceID, retryRun.ID)
		}
	}
}

type AlertSettings struct {
	ID             string    `gorm:"primaryKey" json:"id"`
	Enabled        bool      `json:"enabled"`
	ReceiverID     string    `json:"receiverId"`
	OfflineMinutes int       `json:"offlineMinutes"`
	NotifyRecovery bool      `json:"notifyRecovery"`
	UpdatedAt      time.Time `json:"updatedAt"`
}

func (AlertSettings) TableName() string { return "alert_settings" }

func (s *server) getOfflineAlert(c *gin.Context) {
	noStore(c)
	var cfg AlertSettings
	if err := s.db.WithContext(c.Request.Context()).First(&cfg, "id = ?", "offline").Error; err != nil {
		cfg = AlertSettings{ID: "offline", Enabled: false, OfflineMinutes: 3, NotifyRecovery: true}
	}
	c.JSON(200, cfg)
}

func (s *server) saveOfflineAlert(c *gin.Context) {
	noStore(c)
	var input struct {
		Enabled        bool   `json:"enabled"`
		ReceiverID     string `json:"receiverId"`
		OfflineMinutes int    `json:"offlineMinutes"`
		NotifyRecovery bool   `json:"notifyRecovery"`
	}
	if !bind(c, &input) {
		return
	}
	if input.OfflineMinutes < 1 || input.OfflineMinutes > 1440 {
		fail(c, 400, "离线判定时间须在 1 至 1440 分钟之间")
		return
	}
	if input.Enabled && strings.TrimSpace(input.ReceiverID) == "" {
		fail(c, 400, "开启设备离线告警前请先选择通知接收端")
		return
	}
	cfg := AlertSettings{
		ID:             "offline",
		Enabled:        input.Enabled,
		ReceiverID:     strings.TrimSpace(input.ReceiverID),
		OfflineMinutes: input.OfflineMinutes,
		NotifyRecovery: input.NotifyRecovery,
		UpdatedAt:      time.Now(),
	}
	if report(c, s.db.WithContext(c.Request.Context()).Clauses(clause.OnConflict{UpdateAll: true}).Create(&cfg).Error) {
		return
	}
	c.JSON(200, cfg)
}

func (s *server) sendSystemNotice(receiverID, eventType, deviceID, summary string) {
	if strings.TrimSpace(receiverID) == "" {
		return
	}
	var r notificationReceiver
	if s.db.First(&r, "id = ?", receiverID).Error != nil {
		return
	}
	switch r.Transport {
	case "clawbot":
		sess, err := s.loadClawbotSession(r.ID)
		if err != nil || sess == nil || sess.BotToken == "" || sess.ContextToken == "" {
			return
		}
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		_ = s.ensureClawbotManager().sendText(ctx, *sess, summary)
	case "webhook":
		u, err := validateWebhookURL(r.URL)
		if err != nil {
			return
		}
		raw, err := json.Marshal(notificationEvent{
			ID:      randomID(),
			Type:    eventType,
			Device:  deviceID,
			Prompt:  summary,
			Expires: time.Now().Add(time.Minute),
			Mode:    "notify",
		})
		if err != nil {
			return
		}
		ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
		defer cancel()
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, u.String(), bytes.NewReader(raw))
		if err != nil {
			return
		}
		req.Header.Set("Content-Type", "application/json")
		_, _ = proxyHTTPClient.Do(req)
	case "websocket":
		s.interactive.Lock()
		conn := s.interactive.receiverClients[r.ID]
		s.interactive.Unlock()
		if conn != nil {
			_ = conn.SetWriteDeadline(time.Now().Add(4 * time.Second))
			_ = conn.WriteJSON(notificationEvent{
				ID:      randomID(),
				Type:    eventType,
				Device:  deviceID,
				Prompt:  summary,
				Expires: time.Now().Add(time.Minute),
				Mode:    "notify",
			})
		}
	}
}

func (s *server) checkDeviceOfflineAlerts() {
	var cfg AlertSettings
	if err := s.db.First(&cfg, "id = ?", "offline").Error; err != nil || !cfg.Enabled || cfg.ReceiverID == "" {
		return
	}
	mins := cfg.OfflineMinutes
	if mins < 1 {
		mins = 3
	}
	threshold := time.Now().Add(-time.Duration(mins) * time.Minute)
	var devices []Device
	if err := s.db.Where("revoked = false").Find(&devices).Error; err != nil {
		return
	}
	for _, dev := range devices {
		isOnline := available(dev)
		if !isOnline && !dev.OfflineAlerted && !dev.LastSeen.IsZero() && dev.LastSeen.Before(threshold) {
			if s.db.Model(&Device{}).Where("id = ? AND offline_alerted = false", dev.ID).Update("offline_alerted", true).RowsAffected == 1 {
				msg := fmt.Sprintf("【AutoHub 设备离线告警】\n设备：%s\n最后在线：%s\n已持续离线超过 %d 分钟，请检查设备供电或网络。", dev.Name, dev.LastSeen.Format("2006-01-02 15:04:05"), mins)
				go s.sendSystemNotice(cfg.ReceiverID, "device.offline", dev.ID, msg)
			}
		} else if isOnline && dev.OfflineAlerted {
			if s.db.Model(&Device{}).Where("id = ? AND offline_alerted = true", dev.ID).Update("offline_alerted", false).RowsAffected == 1 && cfg.NotifyRecovery {
				msg := fmt.Sprintf("【AutoHub 设备恢复上线】\n设备：%s\n状态：已重新连接在线", dev.Name)
				go s.sendSystemNotice(cfg.ReceiverID, "device.online", dev.ID, msg)
			}
		}
	}
}

func (s *server) copyTaskToDevices(c *gin.Context) {
	noStore(c)
	sourceID := strings.TrimSpace(c.Param("id"))
	var input struct {
		DeviceIDs []string `json:"deviceIds"`
	}
	if !bind(c, &input) || len(input.DeviceIDs) == 0 || len(input.DeviceIDs) > 100 {
		fail(c, 400, "请选择至少一台目标设备")
		return
	}
	var src Task
	if report(c, s.db.WithContext(c.Request.Context()).First(&src, "id = ?", sourceID).Error) {
		return
	}
	copied := 0
	var skipped []string
	for _, devID := range input.DeviceIDs {
		if devID == src.DeviceID {
			continue
		}
		var dev Device
		if s.db.WithContext(c.Request.Context()).First(&dev, "id = ? AND revoked = false", devID).Error != nil {
			skipped = append(skipped, devID+":设备不存在")
			continue
		}
		clone := Task{
			ID:            randomID(),
			DeviceID:      dev.ID,
			Name:          src.Name,
			PluginID:      src.PluginID,
			ActionID:      src.ActionID,
			Configuration: src.Configuration,
		}
		err := s.db.WithContext(c.Request.Context()).Transaction(func(tx *gorm.DB) error {
			if _, err := deviceItem(tx, dev, clone); err != nil {
				return err
			}
			return tx.Create(&clone).Error
		})
		if err != nil {
			skipped = append(skipped, dev.Name+":"+err.Error())
			continue
		}
		copied++
	}
	c.JSON(200, gin.H{"copied": copied, "skipped": skipped})
}
