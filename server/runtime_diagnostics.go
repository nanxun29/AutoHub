package main

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"strings"
)

var runtimeReads = []struct{ name, description string }{
	{"get_runtime_environment", "查询当前显示尺寸、旋转、前台应用、设备健康与执行占用。历史运行用 diagnose_run。"},
	{"get_display_state", "读取物理分辨率、覆盖尺寸、显示方向与短边720尺寸，不修改设备。"},
	{"get_foreground_app", "查询当前焦点包名，空值表示未知。"},
	{"get_execution_state", "查询设备上报的执行 ID、待恢复显示状态和服务端占用。"},
	{"inspect_coordinates", "把当前设备物理坐标 x,y 转为 Maa 短边720坐标，检查越界。"},
	{"diagnose_run", "按 runId（可省略，默认此设备最新运行）查看状态、分辨率记录及最近事件。"},
}

func runtimeTools(control bool) []aiToolDefinition {
	var tools []aiToolDefinition
	add := func(name, desc string) {
		props := map[string]any{}
		schema := map[string]any{"type": "object", "properties": props}
		if name == "inspect_coordinates" {
			props["x"] = map[string]any{"type": "integer"}
			props["y"] = map[string]any{"type": "integer"}
			schema["required"] = []string{"x", "y"}
		}
		if name == "diagnose_run" || name == "recover_device" {
			props["runId"] = map[string]any{"type": "string"}
		}
		tools = append(tools, aiToolDefinition{Type: "function", Function: aiToolFunctionSchema{Name: name, Description: desc, Parameters: schema}})
	}
	for _, t := range runtimeReads {
		add(t.name, t.description)
	}
	if control {
		add("recover_device", "核实指定 runId（可省略，默认最早的待核实运行）。仅手机确认后解除占用，不能强制解锁。")
	}
	return tools
}

func mapScreenPoint(w, h, x, y int) (map[string]any, error) {
	if w <= 0 || h <= 0 || x < 0 || y < 0 || x >= w || y >= h {
		return nil, fmt.Errorf("物理坐标 (%d,%d) 超出 %dx%d", x, y, w, h)
	}
	k := 720 / float64(min(w, h))
	scale := func(n int) int { return int(math.Round(float64(n) * k)) }
	return map[string]any{"maaSize": []int{scale(w), scale(h)}, "maaPoint": []int{min(scale(x), scale(w)-1), min(scale(y), scale(h)-1)}, "scale": k}, nil
}

func (s *server) runtimeDiagnostic(ctx context.Context, id string, c aiToolCall, control bool) aiToolOutput {
	fail := func(e error) aiToolOutput { return aiToolOutput{Summary: "诊断失败", TextForLLM: e.Error()} }
	db := s.db.WithContext(ctx)
	var d Device
	if err := db.Select("id", "health", "client_version", "last_seen").Where("id=? AND revoked=false", id).First(&d).Error; err != nil {
		return fail(err)
	}
	out := map[string]any{"health": d.Health, "clientVersion": d.ClientVersion, "lastSeen": d.LastSeen}
	var busy []Run
	if err := db.Select("id,status,progress,updated_at").Where("device_id=? AND status IN ?", id, busyStatuses).Limit(10).Find(&busy).Error; err != nil {
		return fail(err)
	}
	out["reservations"] = busy
	switch c.Tool {
	case "recover_device":
		if !control {
			return fail(fmt.Errorf("未授权操控设备"))
		}
		var held Run
		held.ID = strings.TrimSpace(c.RunID)
		if held.ID == "" {
			if err := db.Where("device_id=? AND status='unconfirmed'", id).Order("updated_at").Limit(1).Find(&held).Error; err != nil {
				return fail(err)
			}
			if held.ID == "" {
				out["result"] = "没有待核实的运行"
				break
			}
		}
		result, err := s.verifyReservation(ctx, held.ID, id)
		if err != nil {
			return fail(err)
		}
		if err := db.Select("id,status,progress,updated_at").Where("device_id=? AND status IN ?", id, busyStatuses).Limit(10).Find(&busy).Error; err != nil {
			return fail(err)
		}
		out["reservations"] = busy
		out["result"] = result
		return aiToolOutput{OK: result.Released, Summary: result.Message, TextForLLM: string(encoded(out))}
	case "diagnose_run":
		var r Run
		q := db.Select("id,status,progress,updated_at").Where("device_id=?", id)
		if c.RunID != "" {
			q = q.Where("id=?", c.RunID)
		}
		if err := q.Order("updated_at DESC").First(&r).Error; err != nil {
			return fail(err)
		}
		out["run"] = r
		var rows []RunEvent
		if err := db.Where("run_id=? AND device_id=?", r.ID, id).Order("sequence DESC").Limit(25).Find(&rows).Error; err != nil {
			return fail(err)
		}
		var history []string
		for _, v := range rows {
			history = append(history, shortText(v.Message, 400))
		}
		var display []string
		if err := db.Model(&RunEvent{}).Where("run_id=? AND device_id=? AND (message LIKE '%分辨率%' OR message LIKE '%切换后截图%')", r.ID, id).Order("sequence DESC").Limit(8).Pluck("message", &display).Error; err != nil {
			return fail(err)
		}
		out["events"] = redactGlobalSecrets(ctx, s.db, strings.Join(history, "\n"))
		out["displayHistory"] = redactGlobalSecrets(ctx, s.db, strings.Join(display, "\n"))
	case "get_execution_state":
	default:
		raw, err := s.executeRemoteActionWithData(ctx, id, remoteActionPayload{Action: "display_state"})
		if err != nil {
			if c.Tool != "get_runtime_environment" {
				return fail(err)
			}
			out["displayError"] = err.Error()
			break
		}
		var state struct{ Width, Height int }
		if json.Unmarshal([]byte(raw), &state) != nil {
			return fail(fmt.Errorf("显示状态不可用"))
		}
		pt, err := mapScreenPoint(state.Width, state.Height, c.X, c.Y)
		if err != nil {
			return fail(err)
		}
		if c.Tool != "inspect_coordinates" {
			delete(pt, "maaPoint")
		}
		out["display"] = json.RawMessage(raw)
		out["coordinates"] = pt
	}
	return aiToolOutput{OK: true, Summary: "设备状态", TextForLLM: string(encoded(out))}
}
