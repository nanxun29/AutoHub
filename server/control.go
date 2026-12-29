package main

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/big"
	"net/http"
	"regexp"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

type badRequest string

func (e badRequest) Error() string { return string(e) }

type nodeError struct {
	nodeID  string
	message string
}

func (e nodeError) Error() string { return e.message }

type multiValidationError struct {
	issues []ValidationIssue
}

func (e multiValidationError) Error() string {
	if len(e.issues) == 0 {
		return "工作流校验未通过"
	}
	return e.issues[0].Message
}

func report(c *gin.Context, err error) bool {
	if err == nil {
		return false
	}
	var invalid badRequest
	var nodeErr nodeError
	var multiErr multiValidationError
	var conflict workflowConflict
	switch {
	case errors.As(err, &conflict):
		fail(c, 409, conflict.Error())
	case errors.As(err, &multiErr):
		firstNode := ""
		if len(multiErr.issues) > 0 {
			firstNode = multiErr.issues[0].NodeID
		}
		c.AbortWithStatusJSON(400, gin.H{"error": multiErr.Error(), "nodeId": firstNode, "errors": multiErr.issues})
	case errors.As(err, &nodeErr):
		c.AbortWithStatusJSON(400, gin.H{"error": nodeErr.message, "nodeId": nodeErr.nodeID})
	case errors.As(err, &invalid):
		fail(c, 400, invalid.Error())
	case errors.Is(err, gorm.ErrRecordNotFound):
		fail(c, 404, "记录不存在")
	case errors.Is(err, gorm.ErrDuplicatedKey):
		fail(c, 409, "操作冲突，请刷新后重试")
	default:
		internal(c, err)
	}
	return true
}

func httpMax(c *gin.Context, limit int64) io.ReadCloser {
	return http.MaxBytesReader(c.Writer, c.Request.Body, limit)
}
func bind(c *gin.Context, value any) bool {
	c.Request.Body = httpMax(c, 256<<10)
	if c.ShouldBindJSON(value) != nil {
		fail(c, 400, "请求参数无效")
		return false
	}
	return true
}

func (s *server) workspace(c *gin.Context) {
	devices, plugins, versions, tasks, runs := []Device{}, []Plugin{}, []Version{}, []Task{}, []Run{}
	for _, query := range []struct {
		into any
		db   *gorm.DB
	}{
		{&devices, s.db.Where("revoked = false").Order("name")}, {&plugins, s.db.Order("updated_at DESC")},
		{&versions, s.db.Omit("archive").Order("created_at DESC")}, {&tasks, s.db.Where("device_id IN (?)", s.db.Model(&Device{}).Select("id").Where("revoked = false")).Order("position")},
		{&runs, s.db.Where("status IN ? OR id IN (?)", busyStatuses, s.db.Model(&Run{}).Select("id").Order("created_at DESC").Limit(100)).Order("created_at DESC")},
	} {
		if report(c, query.db.Find(query.into).Error) {
			return
		}
	}
	onlineDrafts := []string{}
	if report(c, s.db.Model(&WorkflowDraft{}).Pluck("plugin_id", &onlineDrafts).Error) {
		return
	}
	var updated []string
	if report(c, s.db.Table("plugin_upstreams").Where("pending").Pluck("plugin_id", &updated).Error) {
		return
	}
	c.JSON(200, gin.H{"upstreamUpdates": updated, "devices": devices, "plugins": plugins, "versions": versions, "tasks": tasks, "runs": runs, "workflowIds": onlineDrafts})
}

var pairingCodePattern = regexp.MustCompile(`^[0-9]{6}$`)

func (s *server) createPairingCode(c *gin.Context) {
	var input struct {
		DeviceID string `json:"deviceId"`
	}
	if c.Request.Body != nil {
		if err := json.NewDecoder(httpMax(c, 8<<10)).Decode(&input); err != nil && !errors.Is(err, io.EOF) {
			fail(c, 400, "请求格式无效")
			return
		}
	}
	targetID := strings.TrimSpace(input.DeviceID)
	targetName := ""
	if targetID != "" {
		var dev Device
		if err := s.db.WithContext(c.Request.Context()).First(&dev, "id = ? AND revoked = false", targetID).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				fail(c, 404, "目标设备不存在或已解除配对")
				return
			}
			report(c, err)
			return
		}
		targetName = dev.Name
	}
	expires := time.Now().Add(5 * time.Minute)
	for range 8 {
		number, err := rand.Int(rand.Reader, big.NewInt(1_000_000))
		if report(c, err) {
			return
		}
		code := fmt.Sprintf("%06d", number.Int64())
		result := s.db.WithContext(c.Request.Context()).Exec(`
			INSERT INTO pairing_codes (hash, expires_at, target_device_id) VALUES (?, ?, ?)
			ON CONFLICT (hash) DO UPDATE SET expires_at = EXCLUDED.expires_at, target_device_id = EXCLUDED.target_device_id
			WHERE pairing_codes.expires_at <= now()`, digest(code), expires, targetID)
		if report(c, result.Error) {
			return
		}
		if result.RowsAffected == 1 {
			resp := gin.H{"code": code, "expiresAt": expires}
			if targetID != "" {
				resp["deviceId"] = targetID
				resp["deviceName"] = targetName
			}
			c.JSON(201, resp)
			return
		}
	}
	fail(c, 503, "暂时无法生成配对码，请重试")
}

func (s *server) pairDevice(c *gin.Context) {
	var input struct {
		Code string `json:"code"`
		Name string `json:"name"`
	}
	if !bind(c, &input) {
		return
	}
	input.Name = strings.TrimSpace(input.Name)
	input.Code = strings.TrimSpace(input.Code)
	if !pairingCodePattern.MatchString(input.Code) || input.Name == "" || len(input.Name) > 240 {
		fail(c, 400, "请输入 6 位数字配对码和设备名称")
		return
	}
	secret := randomID() + randomID()
	var deviceID string
	err := s.db.Transaction(func(tx *gorm.DB) error {
		var pc PairingCode
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).
			Where("hash = ? AND expires_at > now()", digest(input.Code)).
			First(&pc).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return badRequest("配对码已使用或已过期")
			}
			return err
		}
		if err := tx.Where("hash = ?", pc.Hash).Delete(&PairingCode{}).Error; err != nil {
			return err
		}
		targetID := strings.TrimSpace(pc.TargetDeviceID)
		if targetID != "" {
			res := tx.Model(&Device{}).
				Where("id = ? AND revoked = false", targetID).
				Updates(map[string]any{
					"token_hash":      digest(secret),
					"last_seen":       time.Now(),
					"installed":       JSON(`{}`),
					"offline_alerted": false,
				})
			if res.Error != nil {
				return res.Error
			}
			if res.RowsAffected != 1 {
				return badRequest("目标设备不存在或已解除配对")
			}
			deviceID = targetID
			return nil
		}
		device := Device{ID: randomID(), Name: input.Name, TokenHash: digest(secret), LastSeen: time.Now(), Installed: JSON(`{}`)}
		if err := tx.Create(&device).Error; err != nil {
			return err
		}
		deviceID = device.ID
		return nil
	})
	if report(c, err) {
		return
	}
	c.JSON(201, gin.H{"deviceId": deviceID, "token": secret})
}

func available(device Device) bool {
	return !device.Revoked && time.Since(device.LastSeen) < 18*time.Second
}

type installInput struct {
	ID      string `json:"pluginId"`
	Version string `json:"version"`
}

func (s *server) install(c *gin.Context) {
	var input installInput
	if !bind(c, &input) {
		return
	}
	commandID := randomID()
	if !report(c, s.queueInstall(c, c.Param("device"), commandID, input)) {
		c.JSON(202, gin.H{"commandId": commandID})
	}
}

func (s *server) checkArchiveCapabilities(deviceID string, archive []byte) error {
	if archiveNeedsCoordinates(archive) && !s.screens.supports(deviceID) {
		return badRequest("该插件使用百分比坐标，请升级 Android AutoHub 并重新连接")
	}
	if archiveHasMarker(archive, runtimeMarker) {
		peer, ok := s.launchers.Load(deviceID)
		if !ok || !peer.(*launcherPeer).runtimeV2 {
			return badRequest("应用启动等待或操作验证需要新版 Android AutoHub，请升级后重新连接")
		}
	}
	if archiveHasMarker(archive, restoreAppMarker) {
		peer, ok := s.launchers.Load(deviceID)
		if !ok || !peer.(*launcherPeer).restoreApp {
			return badRequest("恢复应用需要新版 Android AutoHub，请升级后重新连接")
		}
	}
	if archiveHasMarker(archive, budgetMarker) && !s.screens.supportsBudget(deviceID) {
		return badRequest("该插件设置了任务总时限，请升级 Android AutoHub 并重新连接")
	}
	if archiveHasMarker(archive, nestedLoopMarker) && !s.screens.supportsNested(deviceID) {
		return badRequest("该插件使用嵌套循环，请升级 Android AutoHub 并重新连接")
	}
	if archiveHasMarker(archive, loopScreenMarker) && !s.screens.supportsLoopScreen(deviceID) {
		return badRequest("该插件使用循环画面判定，请升级 Android AutoHub 并重新连接")
	}
	if archiveHasMarker(archive, policyMarker) {
		peer, online := s.launchers.Load(deviceID)
		if !online || !peer.(*launcherPeer).policies {
			return badRequest("该插件使用识别策略，请升级 Android AutoHub 并重新连接")
		}
	}
	if archiveHasMarker(archive, installMarker) {
		peer, online := s.launchers.Load(deviceID)
		if !online || !peer.(*launcherPeer).installV2 {
			return badRequest("请升级支持远程及插件 APK 安装的 Android 客户端并重新连接")
		}
	}
	if archiveHasMarker(archive, appTestMarker) {
		peer, online := s.launchers.Load(deviceID)
		if !online || !peer.(*launcherPeer).appTests {
			return badRequest("该插件使用应用测试，请升级 Android AutoHub 并重新连接")
		}
	}
	if archiveHasMarker(archive, interactiveMarker) && !s.interactive.supports(deviceID) {
		return badRequest("该插件使用人工处理或二维码通知，请升级 Android AutoHub 并重新连接")
	}
	if archiveHasMarker(archive, widgetV2Marker) && !s.widgets.advanced(deviceID) {
		return badRequest("请升级到支持控件 V2 的 Android 客户端")
	}
	if archiveHasMarker(archive, widgetMarker) && !s.widgets.supports(deviceID) {
		return badRequest(widgetUpgradeMessage)
	}
	return nil
}

func (s *server) queueInstall(c *gin.Context, deviceID, commandID string, input installInput) error {
	return s.db.WithContext(c.Request.Context()).Transaction(func(tx *gorm.DB) error {
		var device Device
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).First(&device, "id = ? AND revoked = false", deviceID).Error; err != nil {
			return err
		}
		if !available(device) {
			return badRequest("设备离线")
		}
		var busy int64
		if err := tx.Model(&Run{}).Where("device_id=? AND status IN ?", device.ID, busyStatuses).Count(&busy).Error; err != nil {
			return err
		}
		if busy > 0 {
			return workflowConflict("请等待设备任务结束后再安装或更新插件")
		}
		var owner Plugin
		if err := tx.Clauses(clause.Locking{Strength: "SHARE"}).Select("id").First(&owner, "id = ?", input.ID).Error; err != nil {
			return err
		}
		var version Version
		if err := tx.Select("plugin_id", "version", "archive").First(&version, "plugin_id = ? AND version = ?", input.ID, input.Version).Error; err != nil {
			return err
		}
		if err := s.checkArchiveCapabilities(device.ID, version.Archive); err != nil {
			return err
		}
		return tx.Create(&Command{ID: commandID, DeviceID: device.ID, Kind: "install", Payload: encoded(input)}).Error
	})

}

func deviceItem(tx *gorm.DB, device Device, task Task) (Item, error) {
	var installed map[string]string
	if err := json.Unmarshal(device.Installed, &installed); err != nil {
		return Item{}, err
	}
	version := installed[task.PluginID]
	if version == "" {
		return Item{}, badRequest("设备未安装任务所属插件")
	}
	var plugin Version
	if err := tx.Omit("archive").First(&plugin, "plugin_id = ? AND version = ?", task.PluginID, version).Error; err != nil {
		return Item{}, err
	}
	var manifest Manifest
	if err := json.Unmarshal(plugin.Manifest, &manifest); err != nil {
		return Item{}, err
	}
	var configuration Configuration
	if err := json.Unmarshal(task.Configuration, &configuration); err != nil {
		return Item{}, err
	}
	if err := validateTaskRows(configuration); err != nil {
		return Item{}, err
	}
	for _, action := range manifest.Tasks {
		if action.ID == task.ActionID {
			return Item{task.ID, task.Name, task.PluginID, version, action.ID, action.Entry, configuration}, nil
		}
	}
	return Item{}, badRequest("已安装版本未提供此任务")
}

func (s *server) saveTask(c *gin.Context) {
	var input struct {
		DeviceID      string        `json:"deviceId"`
		PluginID      string        `json:"pluginId"`
		ActionID      string        `json:"actionId"`
		Name          string        `json:"name"`
		Configuration Configuration `json:"configuration"`
	}
	if !bind(c, &input) {
		return
	}
	input.Name = strings.TrimSpace(input.Name)
	if input.Name == "" || len(input.Name) > 240 || input.Configuration.Count < 1 || input.Configuration.Count > 5 {
		fail(c, 400, "请填写任务名称，执行次数须为 1 至 5")
		return
	}
	id := c.Param("id")
	task := Task{ID: id, DeviceID: input.DeviceID, Name: input.Name, PluginID: input.PluginID, ActionID: input.ActionID, Configuration: encoded(input.Configuration)}
	err := s.db.Transaction(func(tx *gorm.DB) error {
		var device Device
		if err := tx.Clauses(clause.Locking{Strength: "SHARE"}).First(&device, "id = ? AND revoked = false", input.DeviceID).Error; err != nil {
			return err
		}
		if _, err := deviceItem(tx, device, task); err != nil {
			return err
		}
		if id == "" {
			task.ID = randomID()
			return tx.Create(&task).Error
		}
		result := tx.Model(&Task{}).Where("id = ?", id).Select("DeviceID", "PluginID", "ActionID", "Name", "Configuration").Updates(task)
		if result.Error != nil {
			return result.Error
		}
		if result.RowsAffected == 0 {
			return gorm.ErrRecordNotFound
		}
		return tx.First(&task, "id = ?", id).Error
	})
	if !report(c, err) {
		c.JSON(200, task)
	}
}

func (s *server) deleteTask(c *gin.Context) {
	result := s.db.Where("id = ?", c.Param("id")).Delete(&Task{})
	if report(c, result.Error) {
		return
	}
	if result.RowsAffected == 0 {
		fail(c, 404, "任务不存在")
		return
	}
	c.Status(204)
}

func (s *server) saveTasksBatch(c *gin.Context) {
	var input struct {
		DeviceID string `json:"deviceId"`
		Items    []struct {
			PluginID      string        `json:"pluginId"`
			ActionID      string        `json:"actionId"`
			Name          string        `json:"name"`
			Configuration Configuration `json:"configuration"`
			Enabled       *bool         `json:"enabled"`
		} `json:"items"`
	}
	if !bind(c, &input) {
		return
	}
	if strings.TrimSpace(input.DeviceID) == "" || len(input.Items) == 0 {
		fail(c, 400, "请选择设备和至少一项任务")
		return
	}
	var created []Task
	skipped := 0
	err := s.db.Transaction(func(tx *gorm.DB) error {
		var device Device
		if err := tx.Clauses(clause.Locking{Strength: "SHARE"}).First(&device, "id = ? AND revoked = false", input.DeviceID).Error; err != nil {
			return err
		}
		var existing []Task
		if err := tx.Where("device_id = ?", input.DeviceID).Find(&existing).Error; err != nil {
			return err
		}
		exists := make(map[[2]string]bool, len(existing))
		for _, t := range existing {
			exists[[2]string{t.PluginID, t.ActionID}] = true
		}
		for _, item := range input.Items {
			key := [2]string{item.PluginID, item.ActionID}
			if exists[key] {
				skipped++
				continue
			}
			cfg := item.Configuration
			if cfg.Count < 1 {
				cfg.Count = 1
			}
			if cfg.Count > 5 {
				cfg.Count = 5
			}
			name := strings.TrimSpace(item.Name)
			if name == "" {
				name = item.ActionID
			}
			if len(name) > 240 {
				name = name[:240]
			}
			enabled := true
			if item.Enabled != nil {
				enabled = *item.Enabled
			}
			task := Task{
				ID:            randomID(),
				DeviceID:      input.DeviceID,
				PluginID:      item.PluginID,
				ActionID:      item.ActionID,
				Name:          name,
				Configuration: encoded(cfg),
				Enabled:       &enabled,
			}
			if _, err := deviceItem(tx, device, task); err != nil {
				return err
			}
			if err := tx.Create(&task).Error; err != nil {
				return err
			}
			exists[key] = true
			created = append(created, task)
		}
		return nil
	})
	if !report(c, err) {
		c.JSON(200, gin.H{"created": created, "createdCount": len(created), "skipped": skipped})
	}
}

func (s *server) toggleTaskEnabled(c *gin.Context) {
	var input struct {
		Enabled bool `json:"enabled"`
	}
	if !bind(c, &input) {
		return
	}
	id := strings.TrimSpace(c.Param("id"))
	result := s.db.Model(&Task{}).Where("id = ?", id).Update("enabled", input.Enabled)
	if report(c, result.Error) {
		return
	}
	if result.RowsAffected == 0 {
		fail(c, 404, "任务不存在")
		return
	}
	c.JSON(200, gin.H{"id": id, "enabled": input.Enabled})
}

func (s *server) startRun(c *gin.Context) {
	type directRunItem struct {
		PluginID      string        `json:"pluginId"`
		ActionID      string        `json:"actionId"`
		Name          string        `json:"name"`
		Configuration Configuration `json:"configuration"`
	}
	var request struct {
		DeviceID    string              `json:"deviceId"`
		TaskIDs     []string            `json:"taskIds"`
		DirectItems []directRunItem     `json:"directItems"`
		Enqueue     bool                `json:"enqueue"`
		Debug       bool                `json:"debug"`
		Node        string              `json:"node"`
		Breakpoints map[string][]string `json:"breakpoints"`
	}
	if !bind(c, &request) {
		return
	}
	useDirect := len(request.DirectItems) > 0
	if !useDirect && len(request.TaskIDs) == 0 {
		fail(c, 400, "请至少选择 1 项任务")
		return
	}
	if request.Node != "" && (!request.Debug || useDirect || len(request.TaskIDs) != 1 || !debugNodeID(request.Node)) {
		fail(c, 400, "单节点调试需要选择一个任务和有效节点")
		return
	}
	if len(request.Breakpoints) > 100 {
		fail(c, 400, "最多设置 100 个断点节点")
		return
	}
	for node, phases := range request.Breakpoints {
		if !debugNodeID(node) || len(phases) > 3 {
			fail(c, 400, "断点配置无效")
			return
		}
		for _, phase := range phases {
			if phase != "识别前" && phase != "动作前" && phase != "动作后" {
				fail(c, 400, "断点阶段无效")
				return
			}
		}
	}
	if request.Debug && !s.debug.ready(request.DeviceID) {
		fail(c, 409, "请连接支持调试的新版 Android 客户端")
		return
	}
	run := Run{ID: randomID(), DeviceID: request.DeviceID, Source: "web", Status: "queued"}
	err := s.db.Transaction(func(tx *gorm.DB) error {
		var device Device
		if err := tx.Clauses(clause.Locking{Strength: "SHARE"}).First(&device, "id = ? AND revoked = false", request.DeviceID).Error; err != nil {
			return err
		}
		if !available(device) {
			return badRequest("设备离线")
		}
		var tasks []Task
		if useDirect {
			tasks = make([]Task, 0, len(request.DirectItems))
			for _, di := range request.DirectItems {
				cfg := di.Configuration
				if cfg.Count < 1 {
					cfg.Count = 1
				}
				if cfg.Count > 5 {
					cfg.Count = 5
				}
				name := strings.TrimSpace(di.Name)
				if name == "" {
					name = di.ActionID
				}
				tasks = append(tasks, Task{
					DeviceID:      request.DeviceID,
					PluginID:      di.PluginID,
					ActionID:      di.ActionID,
					Name:          name,
					Configuration: encoded(cfg),
				})
			}
		} else {
			if err := tx.Where("device_id = ? AND id IN ?", request.DeviceID, request.TaskIDs).Order("position").Find(&tasks).Error; err != nil {
				return err
			}
			if len(tasks) != len(request.TaskIDs) {
				return badRequest("选中的任务已变更，请刷新任务列表")
			}
		}
		items := make([]Item, 0, len(tasks))
		checkWidgets := !s.widgets.advanced(device.ID)
		checked := make(map[[2]string]bool)
		for _, task := range tasks {
			item, err := deviceItem(tx, device, task)
			if err != nil {
				return err
			}
			key := [2]string{item.PluginID, item.Version}
			if checkWidgets && !checked[key] {
				var version Version
				if err := tx.Select("archive").First(&version, "plugin_id = ? AND version = ?", item.PluginID, item.Version).Error; err != nil {
					return err
				}
				if archiveHasMarker(version.Archive, widgetV2Marker) || archiveHasMarker(version.Archive, widgetMarker) && !s.widgets.supports(device.ID) {
					return badRequest(widgetUpgradeMessage)
				}
				checked[key] = true
			}
			items, err = appendTaskRows(items, item, request.Debug)
			if err != nil {
				return err
			}
		}
		if request.Node != "" {
			items[0].Configuration.Count = 1
		}
		run.Items = encoded(items)
		if len(run.Items) > 4*1024*1024 {
			return badRequest("运行参数展开后超过 4 MiB，请分批执行")
		}
		if err := enqueueRun(tx, &run, request.Enqueue && !request.Debug); err != nil {
			return err
		}
		if run.Status == "waiting" {
			return nil
		}
		dispatchRun := run
		dispatchRun.Items = encoded(injectSecretsIntoItems(tx, items))
		kind := "run"
		payload := encoded(dispatchRun)
		if request.Debug {
			kind = "debugRun"
			payload = encoded(struct {
				Run
				Node        string              `json:"node"`
				Breakpoints map[string][]string `json:"breakpoints"`
			}{dispatchRun, request.Node, request.Breakpoints})
		}
		return tx.Create(&Command{ID: run.ID, DeviceID: device.ID, Kind: kind, Payload: payload}).Error
	})
	if !report(c, err) {
		c.JSON(202, run)
	}
}

func (s *server) stopRun(c *gin.Context) {
	force := c.Query("force") == "1"
	err := s.requestStop(c.Request.Context(), c.Param("id"), force)
	if !report(c, err) {
		c.Status(202)
	}
}

func (s *server) requestStop(ctx context.Context, id string, force bool) error {
	// Serialize the stop commit with interactive action claims.
	s.interactive.Lock()
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var run Run
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).First(&run, "id = ?", id).Error; err != nil {
			return err
		}
		if run.Status == "waiting" {
			return tx.Model(&run).Update("status", "stopped").Error
		}
		if !(force && run.Status == "unconfirmed") && run.Status != "queued" && run.Status != "running" && run.Status != "stopping" {
			return badRequest("任务已结束")
		}
		if !force {
			if run.Status == "stopping" {
				return nil
			}
			if err := tx.Model(&run).Updates(map[string]any{"status": "stopping", "updated_at": time.Now()}).Error; err != nil {
				return err
			}
			return tx.Create(&Command{ID: randomID(), DeviceID: run.DeviceID, Kind: "stop", Payload: encoded(gin.H{"runId": run.ID})}).Error
		}
		var last int
		if err := tx.Model(&RunEvent{}).Where("run_id = ?", run.ID).Select("COALESCE(MAX(sequence), 0)").Scan(&last).Error; err != nil {
			return err
		}
		now := time.Now()
		entry := RunEvent{ServerEvent: true,
			DeviceID:    run.DeviceID,
			RunID:       run.ID,
			Sequence:    last + 1,
			Status:      "stopped",
			CurrentItem: run.CurrentItem,
			Progress:    run.Progress,
			Message:     "管理员手动解除设备占用，已请求停止，设备实际状态需另行核实",
			CreatedAt:   now,
		}
		if err := tx.Create(&entry).Error; err != nil {
			return err
		}
		if err := tx.Model(&run).Updates(map[string]any{"status": "stopped", "updated_at": now}).Error; err != nil {
			return err
		}
		return tx.Create(&Command{ID: randomID(), DeviceID: run.DeviceID, Kind: "stop", Payload: encoded(gin.H{"runId": run.ID})}).Error
	})
	if err == nil {
		s.interactive.cancelRunLocked(id, true)
	}
	s.interactive.Unlock()
	return err
}

func (s *server) deleteRun(c *gin.Context) {
	id := c.Param("id")
	err := s.db.Transaction(func(tx *gorm.DB) error {
		var run Run
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).First(&run, "id = ?", id).Error; err != nil {
			return err
		}
		if !terminal(run.Status) {
			return workflowConflict("运行中的任务无法删除，请先停止")
		}
		if err := tx.Delete(&RunEvent{}, "run_id = ?", id).Error; err != nil {
			return err
		}
		return tx.Delete(&Run{}, "id = ?", id).Error
	})
	if !report(c, err) {
		c.Status(204)
	}
}

func (s *server) deleteRuns(c *gin.Context) {
	var input struct{ IDs []string }
	if !bind(c, &input) {
		return
	}
	if len(input.IDs) == 0 || len(input.IDs) > 500 {
		fail(c, 400, "请指定 1 至 500 条已结束的执行记录")
		return
	}
	var deleted int64
	err := s.db.WithContext(c.Request.Context()).Transaction(func(tx *gorm.DB) error {
		var ids []string
		if err := tx.Model(&Run{}).Clauses(clause.Locking{Strength: "UPDATE"}).
			Where("id IN ? AND status IN ?", input.IDs, []string{"done", "failed", "stopped"}).
			Order("id").Pluck("id", &ids).Error; err != nil {
			return err
		}
		if len(ids) != len(input.IDs) {
			return workflowConflict("记录已变化，请刷新后重新确认")
		}
		if err := tx.Where("run_id IN ?", ids).Delete(&RunEvent{}).Error; err != nil {
			return err
		}
		res := tx.Where("id IN ?", ids).Delete(&Run{})
		deleted = res.RowsAffected
		return res.Error
	})
	if !report(c, err) {
		c.JSON(200, gin.H{"deleted": deleted})
	}
}
