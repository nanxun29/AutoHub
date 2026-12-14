package main

import (
	"strings"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

func (s *server) renameDevice(c *gin.Context) {
	var input struct {
		Name string `json:"name"`
	}
	if !bind(c, &input) {
		return
	}
	name := strings.TrimSpace(input.Name)
	if name == "" || len(name) > 240 || strings.ContainsAny(name, "\x00\r\n") {
		fail(c, 400, "请输入有效设备名称，最多 240 字节")
		return
	}
	result := s.db.WithContext(c.Request.Context()).Model(&Device{}).Where("id = ? AND revoked = false", c.Param("device")).Update("name", name)
	if report(c, result.Error) {
		return
	}
	if result.RowsAffected == 0 {
		fail(c, 404, "设备不存在或已解除配对")
		return
	}
	c.Status(204)
}

// Keep the device as a tombstone for run history and credential revocation.
func (s *server) removeDevice(c *gin.Context) {
	id := c.Param("device")
	err := s.db.WithContext(c.Request.Context()).Transaction(func(tx *gorm.DB) error {
		var device Device
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).First(&device, "id = ? AND revoked = false", id).Error; err != nil {
			return err
		}
		active := tx.Model(&Run{}).Where("device_id = ? AND status IN ?", id, []string{"queued", "running", "stopping"})
		var count int64
		if err := active.Count(&count).Error; err != nil {
			return err
		}
		if count > 0 {
			if available(device) {
				return workflowConflict("设备仍有任务执行中，请停止任务后再删除")
			}
			if err := active.Update("status", "failed").Error; err != nil {
				return err
			}
		}
		if err := tx.Where("device_id = ? AND acknowledged_at IS NULL", id).Delete(&Command{}).Error; err != nil {
			return err
		}
		return tx.Model(&device).Update("revoked", true).Error
	})
	if !report(c, err) {
		c.Status(204)
	}
}
