package main

import (
	"encoding/json"
	"math"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
)

// registerDiagnosticsRoutes registers read-only diagnostics and performance monitoring endpoints (O06, O10).
func (s *server) registerDiagnosticsRoutes(admin *gin.RouterGroup) {
	admin.GET("/diagnostics/overview", s.diagnosticsOverview)
	admin.GET("/diagnostics/performance", s.diagnosticsPerformance)
}

var (
	diagBearerRe   = regexp.MustCompile(`(?i)(Authorization\s*:\s*Bearer\s+|Bearer\s+)[A-Za-z0-9._-]{8,}`)
	diagOpenAIRe   = regexp.MustCompile(`\bsk-[A-Za-z0-9_-]{8,}\b`)
	diagSecretKVRe = regexp.MustCompile(`(?i)((?:api[_-]?key|token|secret|password|passwd|cookie|captcha|verify[_-]?code|验证码|密钥|口令)\s*[:=]\s*["']?)([^"'\s,;}\]]+)`)
)

// sanitizeDiagnosticText redacts tokens, keys, auth headers, and verification codes before returning diagnostics.
func sanitizeDiagnosticText(input string) string {
	out := diagBearerRe.ReplaceAllString(input, "${1}***")
	out = diagOpenAIRe.ReplaceAllString(out, "sk-***")
	out = diagSecretKVRe.ReplaceAllString(out, "${1}***")
	return out
}

type diagnosticDeviceItem struct {
	DeviceID         string          `json:"deviceId"`
	Name             string          `json:"name"`
	State            string          `json:"state"`
	Online           bool            `json:"online"`
	ClientVersion    string          `json:"clientVersion,omitempty"`
	LastSeen         time.Time       `json:"lastSeen"`
	Health           *deviceHealth   `json:"health,omitempty"`
	HealthStale      bool            `json:"healthStale"`
	Capabilities     map[string]bool `json:"capabilities,omitempty"`
	Issues           []string        `json:"issues"`
	CheckSteps       []string        `json:"checkSteps"`
	ActiveRunID      string          `json:"activeRunId,omitempty"`
	ActiveRunStatus  string          `json:"activeRunStatus,omitempty"`
	RecentFailCount  int             `json:"recentFailCount"`
	LastFailureRunID string          `json:"lastFailureRunId,omitempty"`
}

type diagnosticFailureItem struct {
	RunID           string    `json:"runId"`
	DeviceID        string    `json:"deviceId"`
	DeviceName      string    `json:"deviceName"`
	Status          string    `json:"status"`
	TaskName        string    `json:"taskName"`
	HasFailureImage bool      `json:"hasFailureImage"`
	LastMessage     string    `json:"lastMessage"`
	CreatedAt       time.Time `json:"createdAt"`
	UpdatedAt       time.Time `json:"updatedAt"`
}

type diagnosticsOverviewResponse struct {
	CollectedAt    time.Time               `json:"collectedAt"`
	DeviceCount    int                     `json:"deviceCount"`
	IssueCount     int                     `json:"issueCount"`
	Devices        []diagnosticDeviceItem  `json:"devices"`
	RecentFailures []diagnosticFailureItem `json:"recentFailures"`
}

func evaluateDeviceDiagnostic(d Device, activeRun *Run, recentFailCount int, lastFailureID string, now time.Time) diagnosticDeviceItem {
	isOnline := now.Sub(d.LastSeen) < 18*time.Second
	var health *deviceHealth
	if d.Health != nil && len(*d.Health) > 0 {
		var parsed deviceHealth
		if json.Unmarshal(*d.Health, &parsed) == nil {
			health = &parsed
		}
	}
	healthStale := health == nil || now.Sub(health.ReportedAt) > 90*time.Second

	var caps map[string]bool
	if d.Capabilities != nil && len(*d.Capabilities) > 0 {
		_ = json.Unmarshal(*d.Capabilities, &caps)
	}

	issues := []string{}
	steps := []string{}
	state := "online"

	if activeRun != nil && activeRun.Status == "unconfirmed" {
		state = "unconfirmed"
		issues = append(issues, "设备处于断联待核实状态，已暂停新任务与重试")
		steps = append(steps, "检查手机端是否仍在运行任务", "恢复网络后前往「执行记录」核实并解除锁定")
	} else if !isOnline {
		state = "offline"
		issues = append(issues, "设备离线，超过 18 秒未收到心跳")
		steps = append(steps, "确认手机端 AutoHub 正在前台或后台保活运行", "检查手机网络及与管理端的连通性")
	} else if healthStale {
		state = "unknown"
		issues = append(issues, "暂无近期健康报告（超过 90 秒未上报）")
		steps = append(steps, "升级手机端至支持健康上报的版本，或等待 30 秒后刷新")
	} else {
		if health.Authorization != "GRANTED" {
			state = "permission_issue"
			issues = append(issues, health.Controller+" 授权未就绪（"+health.Authorization+"）")
			steps = append(steps, "在手机端打开 AutoHub 重新授予 "+health.Controller+" 执行权限")
		}
		if health.Battery >= 0 && health.Battery < 20 && !health.Charging {
			issues = append(issues, "设备电量偏低且未充电")
			steps = append(steps, "为设备连接电源，避免执行中断")
		}
		if health.FreeBytes > 0 && health.FreeBytes < 512*1024*1024 {
			issues = append(issues, "设备可用存储空间低于 512 MB")
			steps = append(steps, "清理手机存储空间以保证截图与插件下载正常")
		}
		if state == "online" && activeRun != nil {
			state = "busy"
		}
	}

	item := diagnosticDeviceItem{
		DeviceID:         d.ID,
		Name:             d.Name,
		State:            state,
		Online:           isOnline,
		ClientVersion:    d.ClientVersion,
		LastSeen:         d.LastSeen,
		Health:           health,
		HealthStale:      healthStale,
		Capabilities:     caps,
		Issues:           issues,
		CheckSteps:       steps,
		RecentFailCount:  recentFailCount,
		LastFailureRunID: lastFailureID,
	}
	if activeRun != nil {
		item.ActiveRunID = activeRun.ID
		item.ActiveRunStatus = activeRun.Status
	}
	return item
}

func (s *server) diagnosticsOverview(c *gin.Context) {
	noStore(c)
	now := time.Now().UTC()
	deviceFilter := strings.TrimSpace(c.Query("device"))

	dq := s.db.WithContext(c.Request.Context()).Model(&Device{}).Where("NOT revoked")
	if deviceFilter != "" {
		dq = dq.Where("id = ?", deviceFilter)
	}
	var devices []Device
	if report(c, dq.Order("name ASC").Find(&devices).Error) {
		return
	}

	deviceNames := make(map[string]string, len(devices))
	for _, d := range devices {
		deviceNames[d.ID] = d.Name
	}

	// Active/unconfirmed runs per device.
	rq := s.db.WithContext(c.Request.Context()).Model(&Run{}).Where("status IN ?", busyStatuses)
	if deviceFilter != "" {
		rq = rq.Where("device_id = ?", deviceFilter)
	}
	var activeRuns []Run
	if report(c, rq.Order("created_at DESC").Find(&activeRuns).Error) {
		return
	}
	activeByDevice := map[string]*Run{}
	for i := range activeRuns {
		r := &activeRuns[i]
		if existing, ok := activeByDevice[r.DeviceID]; !ok || (existing.Status != "unconfirmed" && r.Status == "unconfirmed") {
			activeByDevice[r.DeviceID] = r
		}
	}

	// Recent failed or unconfirmed runs (last 7 days, capped at 25).
	fq := s.db.WithContext(c.Request.Context()).Model(&Run{}).
		Where("status IN ?", []string{"failed", "unconfirmed"}).
		Where("created_at >= ?", now.Add(-7*24*time.Hour))
	if deviceFilter != "" {
		fq = fq.Where("device_id = ?", deviceFilter)
	}
	var failRuns []Run
	if report(c, fq.Order("created_at DESC").Limit(25).Find(&failRuns).Error) {
		return
	}

	failCountByDevice := map[string]int{}
	lastFailByDevice := map[string]string{}
	runIDs := make([]string, 0, len(failRuns))
	for _, r := range failRuns {
		failCountByDevice[r.DeviceID]++
		if _, ok := lastFailByDevice[r.DeviceID]; !ok {
			lastFailByDevice[r.DeviceID] = r.ID
		}
		runIDs = append(runIDs, r.ID)
	}

	lastMsgByRun := map[string]string{}
	if len(runIDs) > 0 {
		var evs []RunEvent
		if err := s.db.WithContext(c.Request.Context()).
			Where("run_id IN ?", runIDs).
			Order("sequence DESC").
			Find(&evs).Error; err == nil {
			for _, ev := range evs {
				if _, ok := lastMsgByRun[ev.RunID]; !ok {
					lastMsgByRun[ev.RunID] = sanitizeDiagnosticText(ev.Message)
				}
			}
		}
	}

	diagDevices := make([]diagnosticDeviceItem, 0, len(devices))
	issueCount := 0
	for _, d := range devices {
		item := evaluateDeviceDiagnostic(d, activeByDevice[d.ID], failCountByDevice[d.ID], lastFailByDevice[d.ID], now)
		if len(item.Issues) > 0 {
			issueCount++
		}
		diagDevices = append(diagDevices, item)
	}

	recentFailures := make([]diagnosticFailureItem, 0, len(failRuns))
	for _, r := range failRuns {
		taskName := r.ID
		var items []struct {
			Name string `json:"name"`
		}
		if json.Unmarshal(r.Items, &items) == nil && len(items) > 0 && items[0].Name != "" {
			taskName = items[0].Name
		}
		name := deviceNames[r.DeviceID]
		if name == "" {
			name = r.DeviceID
		}
		recentFailures = append(recentFailures, diagnosticFailureItem{
			RunID:           r.ID,
			DeviceID:        r.DeviceID,
			DeviceName:      name,
			Status:          r.Status,
			TaskName:        taskName,
			HasFailureImage: r.HasFailureImage,
			LastMessage:     lastMsgByRun[r.ID],
			CreatedAt:       r.CreatedAt,
			UpdatedAt:       r.UpdatedAt,
		})
	}

	c.JSON(200, diagnosticsOverviewResponse{
		CollectedAt:    now,
		DeviceCount:    len(diagDevices),
		IssueCount:     issueCount,
		Devices:        diagDevices,
		RecentFailures: recentFailures,
	})
}

// O10: Performance metrics with real observable latency/duration, explicit unavailable indicators, and query throttling.
type metricValue struct {
	Available   bool     `json:"available"`
	AvgMs       *float64 `json:"avgMs,omitempty"`
	P50Ms       *float64 `json:"p50Ms,omitempty"`
	P95Ms       *float64 `json:"p95Ms,omitempty"`
	MaxMs       *float64 `json:"maxMs,omitempty"`
	SampleCount int      `json:"sampleCount"`
	Reason      string   `json:"reason,omitempty"`
}

type performanceResponse struct {
	Period            string      `json:"period"`
	CollectedAt       time.Time   `json:"collectedAt"`
	Cached            bool        `json:"cached"`
	MinIntervalSec    int         `json:"minIntervalSec"`
	OnlineDevices     int         `json:"onlineDevices"`
	TotalDevices      int         `json:"totalDevices"`
	ActiveRuns        int         `json:"activeRuns"`
	QueuedRuns        int         `json:"queuedRuns"`
	RunDuration       metricValue `json:"runDuration"`
	FirstEventLatency metricValue `json:"firstEventLatency"`
	DeviceCPU         metricValue `json:"deviceCpu"`
	DeviceMemory      metricValue `json:"deviceMemory"`
}

type perfCacheEntry struct {
	expiresAt time.Time
	payload   performanceResponse
}

var (
	perfCacheMu sync.Mutex
	perfCache   = map[string]perfCacheEntry{}
)

const perfMinInterval = 3 * time.Second

func summarizeDurations(samples []float64, unavailableReason string) metricValue {
	if len(samples) == 0 {
		return metricValue{
			Available:   false,
			SampleCount: 0,
			Reason:      unavailableReason,
		}
	}
	sorted := append([]float64(nil), samples...)
	sort.Float64s(sorted)
	var sum float64
	for _, v := range sorted {
		sum += v
	}
	avg := math.Round(sum / float64(len(sorted)))
	p50 := math.Round(sorted[(len(sorted)-1)/2])
	p95Idx := int(math.Ceil(0.95*float64(len(sorted)))) - 1
	if p95Idx < 0 {
		p95Idx = 0
	}
	if p95Idx >= len(sorted) {
		p95Idx = len(sorted) - 1
	}
	p95 := math.Round(sorted[p95Idx])
	maxVal := math.Round(sorted[len(sorted)-1])
	return metricValue{
		Available:   true,
		AvgMs:       &avg,
		P50Ms:       &p50,
		P95Ms:       &p95,
		MaxMs:       &maxVal,
		SampleCount: len(sorted),
	}
}

func (s *server) diagnosticsPerformance(c *gin.Context) {
	noStore(c)
	now := time.Now().UTC()
	period, since := parseStatPeriod(c.DefaultQuery("period", "24h"), now)
	deviceFilter := strings.TrimSpace(c.Query("device"))
	cacheKey := period + "|" + deviceFilter

	perfCacheMu.Lock()
	if entry, ok := perfCache[cacheKey]; ok && now.Before(entry.expiresAt) {
		cachedPayload := entry.payload
		cachedPayload.Cached = true
		perfCacheMu.Unlock()
		c.JSON(200, cachedPayload)
		return
	}
	perfCacheMu.Unlock()

	var devices []Device
	if report(c, s.db.WithContext(c.Request.Context()).Where("NOT revoked").Select("id, last_seen").Find(&devices).Error) {
		return
	}
	onlineCount := 0
	for _, d := range devices {
		if now.Sub(d.LastSeen) < 18*time.Second {
			onlineCount++
		}
	}

	rq := s.db.WithContext(c.Request.Context()).Model(&Run{}).
		Select("id, device_id, status, created_at, updated_at")
	if since != nil {
		rq = rq.Where("created_at >= ?", *since)
	}
	if deviceFilter != "" {
		rq = rq.Where("device_id = ?", deviceFilter)
	}
	var runs []Run
	if report(c, rq.Order("created_at DESC").Limit(500).Find(&runs).Error) {
		return
	}

	activeRuns := 0
	queuedRuns := 0
	durations := make([]float64, 0, len(runs))
	runCreated := make(map[string]time.Time, len(runs))
	runIDs := make([]string, 0, len(runs))
	for _, r := range runs {
		switch r.Status {
		case "waiting", "queued":
			queuedRuns++
			activeRuns++
		case "running", "stopping", "unconfirmed":
			activeRuns++
		case "done", "failed", "stopped":
			ms := float64(r.UpdatedAt.Sub(r.CreatedAt).Milliseconds())
			if ms >= 0 {
				durations = append(durations, ms)
			}
		}
		runCreated[r.ID] = r.CreatedAt
		runIDs = append(runIDs, r.ID)
	}

	firstLatencies := []float64{}
	if len(runIDs) > 0 {
		type firstEventRow struct {
			RunID   string
			FirstAt time.Time
		}
		var firstRows []firstEventRow
		if err := s.db.WithContext(c.Request.Context()).
			Model(&RunEvent{}).
			Select("run_id, MIN(created_at) AS first_at").
			Where("run_id IN ?", runIDs).
			Group("run_id").
			Scan(&firstRows).Error; err == nil {
			for _, fr := range firstRows {
				if created, ok := runCreated[fr.RunID]; ok {
					ms := float64(fr.FirstAt.Sub(created).Milliseconds())
					if ms >= 0 {
						firstLatencies = append(firstLatencies, ms)
					}
				}
			}
		}
	}

	payload := performanceResponse{
		Period:            period,
		CollectedAt:       now,
		Cached:            false,
		MinIntervalSec:    int(perfMinInterval.Seconds()),
		OnlineDevices:     onlineCount,
		TotalDevices:      len(devices),
		ActiveRuns:        activeRuns,
		QueuedRuns:        queuedRuns,
		RunDuration:       summarizeDurations(durations, "当前周期内尚无已结束的任务样本"),
		FirstEventLatency: summarizeDurations(firstLatencies, "当前周期内尚无首条事件回报样本"),
		DeviceCPU: metricValue{
			Available: false,
			Reason:    "当前手机端健康心跳未采集 CPU 占用率",
		},
		DeviceMemory: metricValue{
			Available: false,
			Reason:    "当前手机端健康心跳未采集内存占用率",
		},
	}

	perfCacheMu.Lock()
	perfCache[cacheKey] = perfCacheEntry{expiresAt: now.Add(perfMinInterval), payload: payload}
	perfCacheMu.Unlock()

	c.JSON(200, payload)
}
