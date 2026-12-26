package main

import (
	"encoding/json"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
	"time"
)

const runOriginSchema = `
ALTER TABLE run_events ADD COLUMN IF NOT EXISTS server_event boolean NOT NULL DEFAULT false;
UPDATE run_events SET server_event = true WHERE message IN ('已在管理台强制结束','管理员批量强制停止任务','设备长时间未回报执行状态，服务端已自动超时终止') AND status IN ('failed','stopped');
CREATE INDEX IF NOT EXISTS run_device_busy ON runs (device_id, status);
`

var busyStatuses = []string{"waiting", "queued", "running", "stopping", "unconfirmed"}

// All remote admission paths share the same transaction-scoped device lock.
// Uploaded Android history is not an admission request.
func reserveRun(tx *gorm.DB, run *Run) error {
	return enqueueRun(tx, run, false)
}

func enqueueRun(tx *gorm.DB, run *Run, allowWaiting bool) error {
	if err := tx.Exec("SELECT pg_advisory_xact_lock(760320, hashtext(?))", run.DeviceID).Error; err != nil {
		return err
	}
	var count int64
	if err := tx.Model(&Run{}).Where("device_id = ? AND status IN ?", run.DeviceID, busyStatuses).Count(&count).Error; err != nil {
		return err
	}
	if count != 0 && allowWaiting {
		var held int64
		if err := tx.Model(&Run{}).Where("device_id=? AND status='unconfirmed'", run.DeviceID).Count(&held).Error; err != nil {
			return err
		}
		if held == 0 {
			run.Status = "waiting"
			return tx.Create(run).Error
		}
	}
	if count != 0 {
		return workflowConflict("设备有未结束的任务，请先核实执行状态")
	}
	return tx.Create(run).Error
}

// Only the connected device's command pump can promote a waiting snapshot.
// No command exists before promotion, so cancelling a waiter needs no device ACK.
func promoteWaiting(db *gorm.DB, device string) error {
	var ready bool
	if err := db.Raw("SELECT EXISTS(SELECT 1 FROM runs WHERE device_id=? AND status='waiting')", device).Scan(&ready).Error; err != nil || !ready {
		return err
	}
	return db.Transaction(func(tx *gorm.DB) error {
		if err := tx.Exec("SELECT pg_advisory_xact_lock(760320, hashtext(?))", device).Error; err != nil {
			return err
		}
		var count int64
		if err := tx.Model(&Run{}).Where("device_id=? AND status IN ?", device, []string{"queued", "running", "stopping", "unconfirmed"}).Count(&count).Error; err != nil || count > 0 {
			return err
		}
		var run Run
		res := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("device_id=? AND status='waiting'", device).Order("priority DESC,created_at,id").Limit(1).Find(&run)
		if res.Error != nil || res.RowsAffected == 0 {
			return res.Error
		}
		var scheduleRec *Schedule
		if run.ScheduleID != "" {
			var sc Schedule
			if err := tx.First(&sc, "id=?", run.ScheduleID).Error; err != nil {
				return err
			}
			scheduleRec = &sc
			reason, err := sc.blocked(tx, device, time.Now())
			if err != nil {
				return err
			}
			if !sc.Enabled {
				reason = "计划已停用"
			}
			if reason != "" {
				if err := tx.Create(&RunEvent{ServerEvent: true, RunID: run.ID, DeviceID: device, Status: "stopped", Sequence: 1, Message: "排队任务已跳过：" + reason, CreatedAt: time.Now()}).Error; err != nil {
					return err
				}
				return tx.Model(&run).Update("status", "stopped").Error
			}
		}
		var dev Device
		if err := tx.Select("id", "installed").First(&dev, "id=?", device).Error; err != nil {
			return err
		}
		var installed map[string]string
		var items []Item
		if err := json.Unmarshal(dev.Installed, &installed); err != nil {
			return err
		}
		if err := json.Unmarshal(run.Items, &items); err != nil {
			return err
		}
		for _, item := range items {
			if item.PluginID == "" || item.Version == "" || installed[item.PluginID] == item.Version {
				continue
			}
			reason := "排队期间插件版本变化：" + item.PluginID + " 原版本 " + item.Version + "。请恢复原版本或确认后重新运行。"
			if err := tx.Create(&RunEvent{ServerEvent: true, RunID: run.ID, DeviceID: device, Status: "stopped", Sequence: 1, Message: reason, CreatedAt: time.Now()}).Error; err != nil {
				return err
			}
			return tx.Model(&run).Updates(map[string]any{"status": "stopped", "updated_at": time.Now()}).Error
		}
		run.Status = "queued"
		run.UpdatedAt = time.Now()
		if err := tx.Model(&run).Updates(map[string]any{"status": run.Status, "updated_at": run.UpdatedAt}).Error; err != nil {
			return err
		}
		dispatchItems := injectSecretsIntoItems(tx, items)
		payload := map[string]any{
			"id":       run.ID,
			"deviceId": run.DeviceID,
			"source":   run.Source,
			"items":    dispatchItems,
			"status":   run.Status,
		}
		if scheduleRec != nil {
			if pre := resolveScheduleHook(tx, scheduleRec.PreHook, installed); pre != nil {
				payload["preHook"] = pre
			}
			if post := resolveScheduleHook(tx, scheduleRec.PostHook, installed); post != nil {
				payload["postHook"] = post
			}
		}
		return tx.Create(&Command{ID: run.ID, DeviceID: device, Kind: "run", Payload: encoded(payload)}).Error
	})
}
