package main

import (
	"encoding/json"
	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
	"sort"
	"strings"
	"time"
)

type calendarEntry struct {
	ID          string    `json:"id"`
	Name        string    `json:"name"`
	DeviceID    string    `json:"deviceId"`
	Start       time.Time `json:"start"`
	End         time.Time `json:"end"`
	Conflict    bool      `json:"conflict"`
	Maintenance bool      `json:"maintenance"`
}

func calendarEntries(rows []Schedule, now time.Time) ([]calendarEntry, error) {
	end := now.AddDate(0, 0, 14)
	entries := []calendarEntry{}
	for _, s := range rows {
		if !s.Enabled {
			continue
		}
		zone, err := scheduleLocation(s.TimeZone)
		if err != nil {
			return nil, err
		}
		var days []int
		var devices []string
		if json.Unmarshal(s.Weekdays, &days) != nil || json.Unmarshal(s.DeviceIDs, &devices) != nil {
			return nil, badRequest("计划数据无效，请编辑后重试")
		}
		start := now.In(zone)
		for i := 0; i < 15; i++ {
			next := computeNextScheduleRun(s.TimeOfDay, days, 0, start)
			if next == nil || next.After(end) {
				break
			}
			start = *next
			stop := start.Add(time.Duration(s.JitterMinutes) * time.Minute)
			seen := map[string]bool{}
			for _, id := range devices {
				if seen[id] {
					continue
				}
				seen[id] = true
				if len(entries) >= 50000 {
					return nil, badRequest("计划较多，请按分组查询")
				}
				entries = append(entries, calendarEntry{ID: s.ID, Name: s.Name, DeviceID: id, Start: start, End: stop, Maintenance: s.inMaintenance(start) || s.inMaintenance(stop)})
			}
		}
	}
	sort.SliceStable(entries, func(i, j int) bool { return entries[i].Start.Before(entries[j].Start) })
	furthest := map[string]int{}
	for i, row := range entries {
		j, ok := furthest[row.DeviceID]
		if ok && !entries[j].End.Before(row.Start) {
			entries[i].Conflict = true
			entries[j].Conflict = true
		}
		if !ok || row.End.After(entries[j].End) {
			furthest[row.DeviceID] = i
		}
	}
	return entries, nil
}

func (s *server) scheduleCalendar(c *gin.Context) {
	noStore(c)
	q := s.db.WithContext(c.Request.Context()).Where("enabled")
	if group := c.Query("group"); group != "" {
		q = q.Where("group_name=?", group)
	}
	var rows []Schedule
	if report(c, q.Order("name,id").Find(&rows).Error) {
		return
	}
	entries, err := calendarEntries(rows, time.Now())
	if !report(c, err) {
		c.JSON(200, entries)
	}
}

func (s *server) scheduleGroup(c *gin.Context) {
	var in struct {
		Name    string   `json:"name"`
		Enabled *bool    `json:"enabled"`
		IDs     []string `json:"ids"`
	}
	if !bind(c, &in) {
		return
	}
	if strings.TrimSpace(in.Name) == "" || in.Enabled == nil || len(in.IDs) == 0 || len(in.IDs) > 1000 {
		fail(c, 400, "请选择有效的计划分组")
		return
	}
	err := s.db.WithContext(c.Request.Context()).Transaction(func(tx *gorm.DB) error {
		var rows []Schedule
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("group_name=? AND id IN ?", in.Name, in.IDs).Order("id").Find(&rows).Error; err != nil {
			return err
		}
		if len(rows) != len(in.IDs) {
			return workflowConflict("分组成员已变化，请刷新后重试")
		}
		now := time.Now()
		for _, sc := range rows {
			if sc.Enabled == *in.Enabled {
				continue
			}
			var next *time.Time
			if *in.Enabled {
				loc, err := scheduleLocation(sc.TimeZone)
				if err != nil {
					return err
				}
				var days []int
				if err := json.Unmarshal(sc.Weekdays, &days); err != nil {
					return err
				}
				next = computeNextScheduleRun(sc.TimeOfDay, days, sc.JitterMinutes, now.In(loc))
				if next == nil {
					return badRequest("无法启用计划 " + sc.Name)
				}
			}
			if err := tx.Model(&sc).Updates(map[string]any{"enabled": *in.Enabled, "next_run_at": next, "updated_at": now}).Error; err != nil {
				return err
			}
		}
		return nil
	})
	if !report(c, err) {
		c.JSON(200, gin.H{"count": len(in.IDs)})
	}
}
