package main

import (
	"gorm.io/gorm"
	"time"
)

const schedulePolicySchema = `
ALTER TABLE schedules ADD COLUMN IF NOT EXISTS conflict_policy text NOT NULL DEFAULT 'skip',
 ADD COLUMN IF NOT EXISTS catch_up_minutes integer NOT NULL DEFAULT 0,
 ADD COLUMN IF NOT EXISTS priority integer NOT NULL DEFAULT 0,
 ADD COLUMN IF NOT EXISTS maintenance_start text NOT NULL DEFAULT '',
 ADD COLUMN IF NOT EXISTS maintenance_end text NOT NULL DEFAULT '',
 ADD COLUMN IF NOT EXISTS failure_limit integer NOT NULL DEFAULT 0,
 ADD COLUMN IF NOT EXISTS depends_on text NOT NULL DEFAULT '',
 ADD COLUMN IF NOT EXISTS group_name text NOT NULL DEFAULT '';
ALTER TABLE runs ADD COLUMN IF NOT EXISTS priority integer NOT NULL DEFAULT 0;
CREATE INDEX IF NOT EXISTS waiting_order ON runs(device_id, priority DESC, created_at, id) WHERE status='waiting';
CREATE INDEX IF NOT EXISTS schedule_results ON runs(schedule_id,device_id,created_at DESC);
`

type SchedulePolicy struct {
	MinBattery       int    `json:"minBattery"`
	ChargingOnly     bool   `json:"chargingOnly"`
	ConflictPolicy   string `json:"conflictPolicy"`
	CatchUpMinutes   int    `json:"catchUpMinutes"`
	Priority         int    `json:"priority"`
	MaintenanceStart string `json:"maintenanceStart"`
	MaintenanceEnd   string `json:"maintenanceEnd"`
	FailureLimit     int    `json:"failureLimit"`
	DependsOn        string `json:"dependsOn"`
	GroupName        string `json:"groupName"`
}

func (p SchedulePolicy) validate() error {
	if p.ConflictPolicy != "" && p.ConflictPolicy != "skip" && p.ConflictPolicy != "queue" {
		return badRequest("无效的冲突策略")
	}
	if p.MinBattery < 0 || p.MinBattery > 100 {
		return badRequest("最低电量须为 0 到 100")
	}
	if p.Priority < 0 || p.Priority > 9 || p.CatchUpMinutes < 0 || p.CatchUpMinutes > 1440 || p.FailureLimit < 0 || p.FailureLimit > 10 || len(p.GroupName) > 120 {
		return badRequest("计划优先级、补偿窗口、分组或熔断设置无效")
	}
	if p.MaintenanceStart != "" || p.MaintenanceEnd != "" {
		if !scheduleTimePattern.MatchString(p.MaintenanceStart) || !scheduleTimePattern.MatchString(p.MaintenanceEnd) || p.MaintenanceStart == p.MaintenanceEnd {
			return badRequest("请填写不同的维护开始和结束时间")
		}
	}
	return nil
}
func (p SchedulePolicy) inMaintenance(local time.Time) bool {
	a, b := p.MaintenanceStart, p.MaintenanceEnd
	t := local.Format("15:04")
	if a == "" || b == "" {
		return false
	}
	if a < b {
		return t >= a && t < b
	}
	return t >= a || t < b
}
func (s Schedule) missed(now time.Time) bool {
	return s.CatchUpMinutes > 0 && s.NextRunAt != nil && now.Sub(*s.NextRunAt) > time.Duration(s.CatchUpMinutes)*time.Minute
}
func (s Schedule) checkDependency(tx *gorm.DB) error {
	seen := map[string]bool{s.ID: true}
	for id := s.DependsOn; id != ""; {
		if seen[id] {
			return badRequest("计划之间不能循环依赖")
		}
		seen[id] = true
		var parent Schedule
		if err := tx.Select("id,depends_on").First(&parent, "id=?", id).Error; err != nil {
			return err
		}
		id = parent.DependsOn
	}
	return nil
}
func (s Schedule) blocked(db *gorm.DB, device string, now time.Time) (string, error) {
	loc, err := scheduleLocation(s.TimeZone)
	if err != nil {
		return "", err
	}
	if s.inMaintenance(now.In(loc)) {
		return "计划维护时段", nil
	}
	if s.MinBattery > 0 || s.ChargingOnly {
		var d Device
		if err := db.Select("health").First(&d, "id=?", device).Error; err != nil {
			return "", err
		}
		if reason := s.checkPower(d.Health, now); reason != "" {
			return reason, nil
		}
	}
	if s.DependsOn != "" {
		var parent Run
		if err := db.Select("status").Where("device_id=? AND schedule_id=?", device, s.DependsOn).Order("created_at DESC,id DESC").Limit(1).Find(&parent).Error; err != nil {
			return "", err
		}
		if parent.Status != "done" {
			return "前置计划最近一次执行未成功", nil
		}
	}
	if s.FailureLimit > 0 {
		var results []string
		if err := db.Model(&Run{}).Where("device_id=? AND schedule_id=? AND status IN ?", device, s.ID, []string{"failed", "done", "stopped"}).Order("created_at DESC,id DESC").Limit(s.FailureLimit).Pluck("status", &results).Error; err != nil {
			return "", err
		}
		if len(results) == s.FailureLimit {
			for _, v := range results {
				if v != "failed" {
					return "", nil
				}
			}
			return "连续失败已达到上限，请排查后调整熔断设置", nil
		}
	}
	return "", nil
}
