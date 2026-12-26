package main

import (
	"encoding/json"
	"log"
	"strings"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

func (s *server) updateDeviceAutoUpdate(c *gin.Context) {
	noStore(c)
	deviceID := strings.TrimSpace(c.Param("device"))
	var input struct {
		AutoUpdatePlugins bool `json:"autoUpdatePlugins"`
	}
	if !bind(c, &input) {
		return
	}
	res := s.db.WithContext(c.Request.Context()).Model(&Device{}).
		Where("id = ? AND revoked = false", deviceID).
		Update("auto_update_plugins", input.AutoUpdatePlugins)
	if report(c, res.Error) {
		return
	}
	if res.RowsAffected == 0 {
		fail(c, 404, "设备不存在")
		return
	}
	if input.AutoUpdatePlugins {
		var dev Device
		if err := s.db.WithContext(c.Request.Context()).First(&dev, "id = ?", deviceID).Error; err == nil && available(dev) {
			installed := map[string]string{}
			_ = json.Unmarshal(dev.Installed, &installed)
			go s.autoUpdateDevicePlugins(dev.ID, installed)
		}
	}
	c.JSON(200, gin.H{"id": deviceID, "autoUpdatePlugins": input.AutoUpdatePlugins})
}

func (s *server) queueAutoInstallIfNeeded(deviceID, pluginID, latestVersion string) {
	if s.db == nil || deviceID == "" || pluginID == "" || latestVersion == "" {
		return
	}
	var ver Version
	if err := s.db.Select("plugin_id", "version", "archive").First(&ver, "plugin_id = ? AND version = ?", pluginID, latestVersion).Error; err != nil {
		return
	}
	if err := s.checkArchiveCapabilities(deviceID, ver.Archive); err != nil {
		return
	}
	err := s.db.Transaction(func(tx *gorm.DB) error {
		var dev Device
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).First(&dev, "id = ? AND revoked = false", deviceID).Error; err != nil {
			return err
		}
		if !dev.AutoUpdatePlugins {
			return nil
		}
		var busy int64
		if err := tx.Model(&Run{}).Where("device_id = ? AND status IN ?", deviceID, busyStatuses).Count(&busy).Error; err != nil || busy > 0 {
			return err
		}
		var pending []Command
		if err := tx.Where("device_id = ? AND kind = 'install' AND acknowledged_at IS NULL", deviceID).Find(&pending).Error; err != nil {
			return err
		}
		for _, cmd := range pending {
			var p installInput
			if json.Unmarshal(cmd.Payload, &p) == nil && p.ID == pluginID && p.Version == latestVersion {
				return nil
			}
		}
		return tx.Create(&Command{
			ID:       randomID(),
			DeviceID: deviceID,
			Kind:     "install",
			Payload:  encoded(installInput{ID: pluginID, Version: latestVersion}),
		}).Error
	})
	if err != nil {
		log.Printf("[auto-update] failed to queue install %s@%s for %s: %v", pluginID, latestVersion, deviceID, err)
	}
}

// autoUpdatePluginOnDevices pushes a newly published plugin version to all online
// devices that already have the plugin installed and have auto_update_plugins enabled.
func (s *server) autoUpdatePluginOnDevices(pluginID, newVersion string) {
	if s.db == nil || pluginID == "" || newVersion == "" {
		return
	}
	var devices []Device
	if err := s.db.Where("revoked = false AND auto_update_plugins = true").Find(&devices).Error; err != nil {
		return
	}
	for _, dev := range devices {
		if !available(dev) {
			continue
		}
		installed := map[string]string{}
		if json.Unmarshal(dev.Installed, &installed) != nil {
			continue
		}
		cur := installed[pluginID]
		if cur == "" || !versionLess(cur, newVersion) {
			continue
		}
		s.queueAutoInstallIfNeeded(dev.ID, pluginID, newVersion)
	}
}

// autoUpdateDevicePlugins checks a device's reported installed plugins against the
// latest published version of each plugin and queues silent updates when outdated.
func (s *server) autoUpdateDevicePlugins(deviceID string, installed map[string]string) {
	if s.db == nil || deviceID == "" || len(installed) == 0 {
		return
	}
	var dev Device
	if err := s.db.Select("id", "revoked", "auto_update_plugins", "last_seen").First(&dev, "id = ? AND revoked = false", deviceID).Error; err != nil {
		return
	}
	if !dev.AutoUpdatePlugins {
		return
	}
	pluginIDs := make([]string, 0, len(installed))
	for pid := range installed {
		pluginIDs = append(pluginIDs, pid)
	}
	var versions []Version
	if err := s.db.Select("plugin_id", "version").Where("plugin_id IN ?", pluginIDs).Find(&versions).Error; err != nil {
		return
	}
	latestByPlugin := map[string]string{}
	for _, v := range versions {
		if cur, ok := latestByPlugin[v.PluginID]; !ok || versionLess(cur, v.Version) {
			latestByPlugin[v.PluginID] = v.Version
		}
	}
	for pid, curVer := range installed {
		latest := latestByPlugin[pid]
		if latest != "" && versionLess(curVer, latest) {
			s.queueAutoInstallIfNeeded(deviceID, pid, latest)
		}
	}
}

func latestPluginVersion(db *gorm.DB, pluginID string) string {
	var versions []Version
	if err := db.Select("version").Where("plugin_id = ?", pluginID).Find(&versions).Error; err != nil {
		return ""
	}
	latest := ""
	for _, v := range versions {
		if latest == "" || versionLess(latest, v.Version) {
			latest = v.Version
		}
	}
	return latest
}
