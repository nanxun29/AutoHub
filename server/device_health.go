package main

import (
	"encoding/json"
	"github.com/gin-gonic/gin"
	"time"
)

const healthSchema = `
ALTER TABLE devices ADD COLUMN IF NOT EXISTS capabilities jsonb, ADD COLUMN IF NOT EXISTS health jsonb;
ALTER TABLE schedules ADD COLUMN IF NOT EXISTS min_battery integer NOT NULL DEFAULT 0, ADD COLUMN IF NOT EXISTS charging_only boolean NOT NULL DEFAULT false;
`

type deviceHealth struct {
	LastNode           string    `json:"lastNode,omitempty"`
	LastEventMillis    int64     `json:"lastEventMillis,omitempty"`
	ProcessID          int       `json:"processId,omitempty"`
	ActiveRunID        string    `json:"activeRunId,omitempty"`
	DisplayPending     bool      `json:"displayPending,omitempty"`
	CanVerifyIdle      bool      `json:"canVerifyIdle,omitempty"`
	DeviceMillis       int64     `json:"deviceMillis,omitempty"`
	ClockOffsetSeconds int64     `json:"clockOffsetSeconds,omitempty"`
	Battery            int       `json:"battery"`
	Charging           bool      `json:"charging"`
	FreeBytes          int64     `json:"freeBytes"`
	Controller         string    `json:"controller"`
	Authorization      string    `json:"authorization"`
	PythonRuntime      string    `json:"pythonRuntime,omitempty"`
	ReportedAt         time.Time `json:"reportedAt"`
}

func (h deviceHealth) valid() bool {
	return len(h.LastNode) <= 360 && len(h.ActiveRunID) <= 128 && h.Battery >= -1 && h.Battery <= 100 && h.FreeBytes >= 0 && (h.Controller == "Root" || h.Controller == "Shizuku") && len(h.Authorization) <= 30
}
func deviceCapabilities(c *gin.Context) JSON {
	return encoded(map[string]bool{
		"screen":      c.GetHeader(coordinateCapabilityHeader) == coordinateCapability,
		"debug":       c.GetHeader("X-AutoHub-Debug") == "1",
		"loopScreen":  c.GetHeader(loopScreenCapabilityHeader) == "1",
		"interactive": c.GetHeader(interactiveHeader) == interactiveVersion,
		"widget":      c.GetHeader(widgetCapabilityHeader) == "1",
		"widgetV2":    c.GetHeader("X-AutoHub-Widget-V2") == "1",
		"ocr":         c.GetHeader(ocrCapabilityHeader) == "1",
		"remote":      c.GetHeader(remoteActionCapabilityHeader) == "1",
		"apps":        c.GetHeader(launcherHeader) == "1",
		"appTests":    c.GetHeader(appTestHeader) == "1",
		"install":     c.GetHeader(installHeader) == "2",
		"uninstall":   c.GetHeader("X-AutoHub-Uninstall") == "1",
		"recognition": c.GetHeader(policyHeader) == "1",
	})
}
func (p SchedulePolicy) checkPower(raw *JSON, now time.Time) string {
	if p.MinBattery == 0 && !p.ChargingOnly {
		return ""
	}
	var h deviceHealth
	if raw == nil || json.Unmarshal(*raw, &h) != nil || now.Sub(h.ReportedAt) > 90*time.Second {
		return "设备未上报近期电量状态"
	}
	if p.ChargingOnly && !h.Charging {
		return "设备未在充电"
	}
	if p.MinBattery > 0 && h.Battery < p.MinBattery {
		return "设备电量不足或未知"
	}
	return ""
}
