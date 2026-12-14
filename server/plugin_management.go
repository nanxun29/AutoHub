package main

import (
	"encoding/json"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

func (s *server) inventory(c *gin.Context) {
	var d Device
	if report(c, s.db.Select("id", "installed", "last_seen").First(&d, "id = ? AND revoked = false", c.Param("device")).Error) {
		return
	}
	c.Header("Cache-Control", "no-store")
	c.JSON(200, gin.H{"installed": d.Installed, "online": available(d)})
}

func (s *server) uninstall(c *gin.Context) {
	id, plugin := c.Param("device"), c.Param("plugin")
	err := s.db.Transaction(func(tx *gorm.DB) error {
		var d Device
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).First(&d, "id = ? AND revoked = false", id).Error; err != nil {
			return err
		}
		if !available(d) {
			return badRequest("设备离线")
		}
		if _, ok := s.uninstallPeers.Load(id); !ok {
			return badRequest("请升级支持卸载的 Android 客户端并重新连接")
		}
		var installed map[string]string
		if err := json.Unmarshal(d.Installed, &installed); err != nil {
			return err
		}
		if installed[plugin] == "" {
			return badRequest("设备未安装此插件")
		}
		var count int64
		if err := tx.Model(&Task{}).Where("device_id = ? AND plugin_id = ?", id, plugin).Count(&count).Error; err != nil {
			return err
		}
		if count > 0 {
			return workflowConflict("请先移除该设备上引用此插件的任务")
		}
		if err := tx.Model(&Run{}).Where("device_id = ? AND status IN ?", id, []string{"queued", "running", "stopping"}).Count(&count).Error; err != nil {
			return err
		}
		if count > 0 {
			return workflowConflict("请等待设备任务结束后再卸载")
		}
		return tx.Create(&Command{ID: randomID(), DeviceID: id, Kind: "uninstall", Payload: encoded(gin.H{"pluginId": plugin, "version": installed[plugin]})}).Error
	})
	if !report(c, err) {
		c.Status(202)
	}
}

func (s *server) deletePlugin(c *gin.Context) {
	id := c.Param("id")
	err := s.db.Transaction(func(tx *gorm.DB) error {
		var plugin Plugin
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).First(&plugin, "id = ?", id).Error; err != nil {
			return err
		}
		var count int64
		if err := tx.Model(&Device{}).Where("revoked = false AND jsonb_exists(installed, ?)", id).Count(&count).Error; err != nil {
			return err
		}
		if count > 0 {
			return workflowConflict("仍有设备安装了该插件，请先卸载")
		}
		if err := tx.Model(&Command{}).Where("acknowledged_at IS NULL AND kind = 'install' AND payload->>'pluginId' = ?", id).Count(&count).Error; err != nil {
			return err
		}
		if count > 0 {
			return workflowConflict("仍有设备正在安装该插件")
		}
		if err := tx.Where("plugin_id = ? AND device_id IN (SELECT id FROM devices WHERE revoked)", id).Delete(&Task{}).Error; err != nil {
			return err
		}
		if err := tx.Model(&Task{}).Where("plugin_id = ?", id).Count(&count).Error; err != nil {
			return err
		}
		if count > 0 {
			return workflowConflict("仍有任务引用此插件，请先移除相关任务")
		}
		if err := tx.Where("plugin_id = ?", id).Delete(&Version{}).Error; err != nil {
			return err
		}
		return tx.Delete(&plugin).Error
	})
	if !report(c, err) {
		c.Status(204)
	}
}
