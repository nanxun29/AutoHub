package main

import (
	"encoding/json"
	"sort"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
)

// registerDashboardRoutes registers read-only dashboard analytics endpoints under admin auth (C12, R03).
func (s *server) registerDashboardRoutes(admin *gin.RouterGroup) {
	admin.GET("/dashboard/success-rate", s.dashboardSuccessRate)
}

type runStatRow struct {
	ID        string
	DeviceID  string
	Status    string
	Items     JSON
	CreatedAt time.Time
	UpdatedAt time.Time
}

type successRateBucket struct {
	Key         string   `json:"key"`
	Label       string   `json:"label"`
	Done        int      `json:"done"`
	Failed      int      `json:"failed"`
	Stopped     int      `json:"stopped"`
	Active      int      `json:"active"`
	Unconfirmed int      `json:"unconfirmed"`
	Unknown     int      `json:"unknown"`
	Total       int      `json:"total"`
	Denominator int      `json:"denominator"`
	SuccessRate *float64 `json:"successRate"`
}

type successRateResponse struct {
	Period      string              `json:"period"`
	Since       *time.Time          `json:"since,omitempty"`
	CollectedAt time.Time           `json:"collectedAt"`
	Formula     string              `json:"formula"`
	Summary     successRateBucket   `json:"summary"`
	ByDevice    []successRateBucket `json:"byDevice"`
	ByPlugin    []successRateBucket `json:"byPlugin"`
}

func parseStatPeriod(raw string, now time.Time) (string, *time.Time) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "24h", "1d":
		t := now.Add(-24 * time.Hour)
		return "24h", &t
	case "30d":
		t := now.Add(-30 * 24 * time.Hour)
		return "30d", &t
	case "all":
		return "all", nil
	default:
		t := now.Add(-7 * 24 * time.Hour)
		return "7d", &t
	}
}

func accumulateBucket(b *successRateBucket, status string) {
	b.Total++
	switch status {
	case "done":
		b.Done++
	case "failed":
		b.Failed++
	case "stopped":
		b.Stopped++
	case "waiting", "queued", "running", "stopping":
		b.Active++
	case "unconfirmed":
		b.Unconfirmed++
	default:
		b.Unknown++
	}
}

func finalizeBucket(b *successRateBucket) {
	b.Denominator = b.Done + b.Failed
	if b.Denominator > 0 {
		rate := float64(b.Done) / float64(b.Denominator)
		b.SuccessRate = &rate
	} else {
		b.SuccessRate = nil
	}
}

func extractRunPluginIDs(raw JSON) []string {
	if len(raw) == 0 {
		return nil
	}
	var items []struct {
		PluginID string `json:"pluginId"`
	}
	if err := json.Unmarshal(raw, &items); err != nil {
		return nil
	}
	seen := make(map[string]struct{}, len(items))
	out := make([]string, 0, len(items))
	for _, it := range items {
		id := strings.TrimSpace(it.PluginID)
		if id == "" {
			continue
		}
		if _, ok := seen[id]; ok {
			continue
		}
		seen[id] = struct{}{}
		out = append(out, id)
	}
	return out
}

func computeSuccessRate(
	rows []runStatRow,
	deviceNames map[string]string,
	pluginNames map[string]string,
	pluginFilter string,
	period string,
	since *time.Time,
	now time.Time,
) successRateResponse {
	summary := successRateBucket{Key: "all", Label: "全部"}
	devMap := map[string]*successRateBucket{}
	plugMap := map[string]*successRateBucket{}

	for _, row := range rows {
		plugins := extractRunPluginIDs(row.Items)
		if pluginFilter != "" {
			matched := false
			for _, pid := range plugins {
				if pid == pluginFilter {
					matched = true
					break
				}
			}
			if !matched {
				continue
			}
		}

		accumulateBucket(&summary, row.Status)

		devKey := row.DeviceID
		if devKey == "" {
			devKey = "unknown"
		}
		devBucket, ok := devMap[devKey]
		if !ok {
			label := deviceNames[devKey]
			if label == "" {
				if len(devKey) > 8 {
					label = devKey[:8]
				} else {
					label = devKey
				}
			}
			devBucket = &successRateBucket{Key: devKey, Label: label}
			devMap[devKey] = devBucket
		}
		accumulateBucket(devBucket, row.Status)

		for _, pid := range plugins {
			if pluginFilter != "" && pid != pluginFilter {
				continue
			}
			pb, ok := plugMap[pid]
			if !ok {
				label := pluginNames[pid]
				if label == "" {
					label = pid
				}
				pb = &successRateBucket{Key: pid, Label: label}
				plugMap[pid] = pb
			}
			accumulateBucket(pb, row.Status)
		}
	}

	finalizeBucket(&summary)
	byDevice := make([]successRateBucket, 0, len(devMap))
	for _, b := range devMap {
		finalizeBucket(b)
		byDevice = append(byDevice, *b)
	}
	sort.Slice(byDevice, func(i, j int) bool {
		if byDevice[i].Total != byDevice[j].Total {
			return byDevice[i].Total > byDevice[j].Total
		}
		return byDevice[i].Label < byDevice[j].Label
	})

	byPlugin := make([]successRateBucket, 0, len(plugMap))
	for _, b := range plugMap {
		finalizeBucket(b)
		byPlugin = append(byPlugin, *b)
	}
	sort.Slice(byPlugin, func(i, j int) bool {
		if byPlugin[i].Total != byPlugin[j].Total {
			return byPlugin[i].Total > byPlugin[j].Total
		}
		return byPlugin[i].Label < byPlugin[j].Label
	})

	return successRateResponse{
		Period:      period,
		Since:       since,
		CollectedAt: now,
		Formula:     "成功率 = 成功数 / (成功数 + 失败数)；已停止、运行中、待核实与未知状态单独列示，不计入分母。",
		Summary:     summary,
		ByDevice:    byDevice,
		ByPlugin:    byPlugin,
	}
}

func (s *server) dashboardSuccessRate(c *gin.Context) {
	noStore(c)
	now := time.Now().UTC()
	period, since := parseStatPeriod(c.Query("period"), now)
	deviceFilter := strings.TrimSpace(c.Query("device"))
	pluginFilter := strings.TrimSpace(c.Query("plugin"))

	q := s.db.WithContext(c.Request.Context()).Model(&Run{}).
		Select("id, device_id, status, items, created_at, updated_at")
	if since != nil {
		q = q.Where("created_at >= ?", *since)
	}
	if deviceFilter != "" {
		q = q.Where("device_id = ?", deviceFilter)
	}
	var rows []runStatRow
	if report(c, q.Find(&rows).Error) {
		return
	}

	deviceNames := map[string]string{}
	var devices []Device
	if err := s.db.WithContext(c.Request.Context()).Select("id, name").Find(&devices).Error; err == nil {
		for _, d := range devices {
			deviceNames[d.ID] = d.Name
		}
	}

	pluginNames := map[string]string{}
	var plugins []Plugin
	if err := s.db.WithContext(c.Request.Context()).Select("id, draft").Find(&plugins).Error; err == nil {
		for _, p := range plugins {
			var m struct {
				Name string `json:"name"`
			}
			if json.Unmarshal(p.Draft, &m) == nil && m.Name != "" {
				pluginNames[p.ID] = m.Name
			}
		}
	}

	res := computeSuccessRate(rows, deviceNames, pluginNames, pluginFilter, period, since, now)
	c.JSON(200, res)
}
