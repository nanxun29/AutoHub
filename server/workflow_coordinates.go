package main

import (
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
)

const coordinateMarker = "autohub-coordinates-v1.json"

type RelativePosition struct {
	Mode        string    `json:"mode"`
	Orientation string    `json:"orientation"`
	Anchor      string    `json:"anchor,omitempty"`
	Values      []float64 `json:"values"`
}

func readRelativePositions(raw json.RawMessage) (map[string]RelativePosition, error) {
	attach, err := workflowObject(raw)
	if err != nil {
		return nil, err
	}
	if err := workflowFields(attach, "autohubCoordinates"); err != nil {
		return nil, err
	}
	fields, err := workflowObject(attach["autohubCoordinates"])
	if err != nil {
		return nil, fmt.Errorf("autohubCoordinates：%w", err)
	}
	result := make(map[string]RelativePosition, len(fields))
	for _, key := range sortedWorkflowKeys(fields) {
		field, err := workflowObject(fields[key])
		if err == nil {
			err = workflowFields(field, "mode", "orientation", "anchor", "values")
		}
		var position RelativePosition
		if err == nil {
			err = json.Unmarshal(fields[key], &position)
		}
		if err != nil {
			return nil, fmt.Errorf("%s：%w", key, err)
		}
		result[key] = position
	}
	return result, nil
}

func validateRelativePositions(node WorkflowNode) error {
	for key, point := range node.Coordinates {
		count := 2
		switch key {
		case "roi":
			count = 4
			if len(node.ROI) != 0 || node.ROIReference != "" {
				return fmt.Errorf("roi：固定区域、引用位置和百分比只能选一种")
			}
		case "target":
			if (node.Action != "Click" && node.Action != "LongPress") || len(node.Target) != 0 {
				return fmt.Errorf("target：百分比须用于点击或长按，且不能同时设置固定点")
			}
		case "begin", "end":
			if node.Action != "Swipe" || key == "begin" && len(node.Begin) != 0 || key == "end" && len(node.End) != 0 {
				return fmt.Errorf("%s：百分比须用于滑动，且不能同时设置固定点", key)
			}
		default:
			parts := strings.Split(key, ".")
			if node.Action != "MultiSwipe" || len(parts) != 3 || parts[0] != "swipes" || (parts[2] != "begin" && parts[2] != "end") {
				return fmt.Errorf("不支持的百分比坐标字段 %q", key)
			}
			index, err := strconv.Atoi(parts[1])
			if err != nil || strconv.Itoa(index) != parts[1] || index < 0 || index >= len(node.Swipes) {
				return fmt.Errorf("%s：滑动轨迹不存在", key)
			}
			track := node.Swipes[index]
			if (parts[2] == "begin" && len(track.Begin) != 0) || (parts[2] == "end" && len(track.End) != 0) {
				return fmt.Errorf("%s：不能同时设置固定点和百分比", key)
			}
		}
		if point.Orientation != "portrait" && point.Orientation != "landscape" {
			return fmt.Errorf("%s：请选择截图方向", key)
		}
		if point.Mode != "screen" && point.Mode != "anchor" ||
			point.Mode == "screen" && point.Anchor != "" ||
			point.Mode == "anchor" && (point.Anchor == "" || (key == "roi" && point.Anchor == node.ID)) {
			return fmt.Errorf("%s：参照坐标无效", key)
		}
		if len(point.Values) != count {
			return fmt.Errorf("%s：百分比坐标数量无效", key)
		}
		for _, value := range point.Values {
			if value < 0 || value > 1 {
				return fmt.Errorf("%s：百分比须在 0%% 到 100%%", key)
			}
		}
		if count == 4 && (point.Values[2] <= 0 || point.Values[3] <= 0 ||
			point.Values[0]+point.Values[2] > 1+1e-9 || point.Values[1]+point.Values[3] > 1+1e-9) {
			return fmt.Errorf("%s：百分比区域须在参照框内", key)
		}
	}
	return nil
}

func validateCoordinateAnchors(nodes map[string]WorkflowNode, current WorkflowNode) error {
	for key, position := range current.Coordinates {
		if position.Mode != "anchor" {
			continue
		}
		anchor, exists := nodes[position.Anchor]
		if !exists || anchor.Recognition == "DirectHit" || anchor.Inverse {
			return badRequest(fmt.Sprintf("节点「%s」的 %s 须引用能返回识别框的节点", current.ID, key))
		}
		pending := []string{anchor.ID}
		seen := make(map[string]bool)
		for len(pending) > 0 {
			id := pending[len(pending)-1]
			pending = pending[:len(pending)-1]
			if id == "" || seen[id] {
				continue
			}
			seen[id] = true
			pending = append(pending, nodes[id].outgoing()...)
		}
		if !seen[current.ID] {
			return badRequest(fmt.Sprintf("节点「%s」的 %s 须引用当前或上游节点", current.ID, key))
		}
	}
	return nil
}
