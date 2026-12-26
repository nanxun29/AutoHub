package main

import (
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

type draftDebugPackage struct {
	id        string
	deviceID  string
	archive   []byte
	signature string
	expires   time.Time
}

type draftDebugStore struct {
	sync.Mutex
	items map[string]*draftDebugPackage
}

func (d *draftDebugStore) put(deviceID string, archive []byte, signature string) string {
	d.Lock()
	defer d.Unlock()
	if d.items == nil {
		d.items = make(map[string]*draftDebugPackage)
	}
	now := time.Now()
	for k, v := range d.items {
		if !now.Before(v.expires) {
			delete(d.items, k)
		}
	}
	if len(d.items) >= 16 {
		var oldestKey string
		var oldestTime time.Time
		for k, v := range d.items {
			if oldestKey == "" || v.expires.Before(oldestTime) {
				oldestKey, oldestTime = k, v.expires
			}
		}
		if oldestKey != "" {
			delete(d.items, oldestKey)
		}
	}
	id := randomID()
	d.items[id] = &draftDebugPackage{
		id:        id,
		deviceID:  deviceID,
		archive:   archive,
		signature: signature,
		expires:   now.Add(15 * time.Minute),
	}
	return id
}

func (d *draftDebugStore) get(id, deviceID string) *draftDebugPackage {
	d.Lock()
	defer d.Unlock()
	pkg := d.items[id]
	if pkg == nil || pkg.deviceID != deviceID || !time.Now().Before(pkg.expires) {
		return nil
	}
	return pkg
}

func (s *server) startDraftDebugRun(c *gin.Context) {
	noStore(c)
	pluginID := c.Param("id")
	var input struct {
		Revision    *int64              `json:"revision"`
		DeviceID    string              `json:"deviceId"`
		Entry       string              `json:"entry"`
		Node        string              `json:"node"`
		Breakpoints map[string][]string `json:"breakpoints"`
	}
	if !bind(c, &input) {
		return
	}
	if input.DeviceID == "" {
		fail(c, 400, "请选择调试设备")
		return
	}
	if input.Node != "" && !debugNodeID(input.Node) {
		fail(c, 400, "无效的节点 ID")
		return
	}
	var device Device
	if report(c, s.db.First(&device, "id = ? AND revoked = false", input.DeviceID).Error) {
		return
	}
	if !available(device) || !s.debug.ready(device.ID) {
		fail(c, 409, "设备未连接或版本不支持调试")
		return
	}
	var wf WorkflowDraft
	if report(c, s.db.First(&wf, "plugin_id = ?", pluginID).Error) {
		return
	}
	if input.Revision != nil && *input.Revision != wf.Revision {
		fail(c, 409, "草稿版本已变化，请刷新并核对后重新调试")
		return
	}
	var graph Workflow
	if err := json.Unmarshal(wf.Graph, &graph); err != nil {
		fail(c, 400, "工作流草稿格式无效")
		return
	}
	var images []WorkflowImage
	if report(c, s.db.Where("plugin_id = ?", pluginID).Order("name").Find(&images).Error) {
		return
	}
	var models []WorkflowModel
	if report(c, s.db.Where("plugin_id = ?", pluginID).Order("kind, name").Find(&models).Error) {
		return
	}
	archive, err := packageWorkflow(graph, images, models...)
	if report(c, err) {
		return
	}
	if report(c, s.checkArchiveCapabilities(device.ID, archive)) {
		return
	}
	entry := input.Entry
	taskName := graph.Manifest.Name
	if entry == "" {
		if len(graph.Manifest.Tasks) == 0 {
			fail(c, 400, "请先在任务面板配置至少一个入口任务")
			return
		}
		entry = graph.Manifest.Tasks[0].Entry
		if graph.Manifest.Tasks[0].Name != "" {
			taskName = graph.Manifest.Tasks[0].Name
		}
	}
	if input.Entry != "" {
		for _, task := range graph.Manifest.Tasks {
			if task.Entry == entry && task.Name != "" {
				taskName = task.Name
				break
			}
		}
	}
	if taskName == "" {
		taskName = pluginID
	}
	sig := base64.StdEncoding.EncodeToString(ed25519.Sign(s.key, archive))
	draftPkgID := s.draftDebug.put(device.ID, archive, sig)

	items := []gin.H{{
		"name":           taskName + "（草稿调试）",
		"pluginId":       pluginID,
		"version":        graph.Manifest.Version,
		"entry":          entry,
		"configuration":  gin.H{"count": 1},
		"draftPackageId": draftPkgID,
		"draftSignature": sig,
	}}
	run := Run{
		ID:       randomID(),
		DeviceID: device.ID,
		Source:   "web",
		Items:    encoded(items),
		Status:   "queued",
	}
	payload := gin.H{
		"id":    run.ID,
		"items": items,
	}
	if input.Node != "" {
		payload["node"] = input.Node
	}
	if len(input.Breakpoints) > 0 {
		payload["breakpoints"] = input.Breakpoints
	}
	err = s.db.Transaction(func(tx *gorm.DB) error {
		var latest WorkflowDraft
		if err := tx.Clauses(clause.Locking{Strength: "SHARE"}).Select("revision").First(&latest, "plugin_id = ?", pluginID).Error; err != nil {
			return err
		}
		if latest.Revision != wf.Revision {
			return workflowConflict("打包期间草稿已更新，请刷新并核对后重新调试")
		}
		if err := reserveRun(tx, &run); err != nil {
			return workflowConflict("设备已有运行中的任务批次")
		}
		payload["items"] = injectSecretsIntoRawItems(tx, items)
		return tx.Create(&Command{
			ID:       randomID(),
			DeviceID: device.ID,
			Kind:     "debugRun",
			Payload:  encoded(payload),
		}).Error
	})
	if report(c, err) {
		return
	}
	c.JSON(201, run)
}

func (s *server) downloadDraftDebugPackage(c *gin.Context) {
	noStore(c)
	pkg := s.draftDebug.get(c.Param("id"), c.GetString("device"))
	if pkg == nil {
		fail(c, 404, "临时调试包已过期或不存在")
		return
	}
	c.Header("X-AutoHub-Signature", pkg.signature)
	c.Header("Content-Disposition", fmt.Sprintf("attachment; filename=%q", pkg.id+".zip"))
	c.Data(200, "application/zip", pkg.archive)
}
