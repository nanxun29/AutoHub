package main

import (
	"bytes"
	"encoding/json"
	"fmt"
)

func importRecognition(fields map[string]json.RawMessage, node *WorkflowNode, depth int, incomplete bool) ([]string, error) {
	if depth > 16 {
		return nil, fmt.Errorf("组合识别嵌套超过 16 层")
	}
	read := func(key string, dst any) error {
		if v, ok := fields[key]; ok && (bytes.Equal(v, []byte("null")) || json.Unmarshal(v, dst) != nil) {
			return fmt.Errorf("%s：字段格式不支持", key)
		}
		return nil
	}
	node.Recognition = "DirectHit"
	if err := read("recognition", &node.Recognition); err != nil {
		return nil, err
	}
	if node.Recognition == "" {
		node.Recognition = "DirectHit"
	}
	params := map[string]any{"inverse": &node.Inverse}
	allowed := []string{"recognition", "roi"}
	var method = 4
	var composite string
	switch node.Recognition {
	case "DirectHit":
	case "ColorMatch":
		params["method"], params["lower"], params["upper"] = &method, &node.Lower, &node.Upper
		params["count"], params["connected"] = &node.Count, &node.Connected
	case "TemplateMatch", "FeatureMatch":
		allowed = append(allowed, "template")
		params["green_mask"] = &node.GreenMask
		if node.Recognition == "TemplateMatch" {
			params["threshold"] = &node.Threshold
		} else {
			params["count"], params["detector"], params["ratio"] = &node.Count, &node.Detector, &node.Ratio
		}
		if v, ok := fields["template"]; ok {
			if bytes.Equal(v, []byte("null")) {
				return nil, fmt.Errorf("template：字段格式不支持")
			}
			if json.Unmarshal(v, &node.Template) != nil {
				if err := read("template", &node.Templates); err != nil {
					return nil, err
				}
			}
		}
	case "OCR", "NeuralNetworkClassify", "NeuralNetworkDetect":
		allowed = append(allowed, "expected")
		if node.Recognition == "OCR" {
			node.Regex = true
		} else {
			params["model"], params["labels"] = &node.Model, &node.Labels
		}
		if node.Recognition != "NeuralNetworkClassify" {
			params["threshold"] = &node.Threshold
		}
		if _, ok := fields["expected"]; ok {
			var decoded any
			if err := read("expected", &decoded); err != nil {
				return nil, err
			}
			if list, ok := decoded.([]any); ok {
				node.Expected = list
			} else {
				node.Expected = []any{decoded}
			}
		}
	case "And", "Or":
		composite = "any_of"
		if node.Recognition == "And" {
			composite = "all_of"
			params["box_index"] = &node.BoxIndex
		}
		allowed = append(allowed, composite)
	case "Custom":
		params["custom_recognition"] = &node.CustomRecognition
		var name string
		if err := read("custom_recognition", &name); err != nil {
			return nil, err
		}
		if name == widgetRecognition || name == widgetV2 {
			selector, err := decodeWidgetSelector(fields["custom_recognition_param"], incomplete)
			if err != nil {
				return nil, err
			}
			node.Recognition, node.WidgetSelector = "AndroidWidget", &selector
			allowed = append(allowed, "custom_recognition_param")
		} else if name != androidRecognition {
			params["custom_recognition_param"] = &node.CustomRecognitionParam
		}
	default:
		return nil, fmt.Errorf("recognition：不支持 %q", node.Recognition)
	}
	for _, key := range sortedWorkflowKeys(fields) {
		if dst, ok := params[key]; ok {
			if err := read(key, dst); err != nil {
				return nil, err
			}
		}
	}
	for key := range params {
		allowed = append(allowed, key)
	}
	if node.Recognition == "AndroidWidget" {
		node.CustomRecognition = ""
	}
	if method != 4 {
		return nil, fmt.Errorf("method：只支持 RGB (4)，当前值为 %d", method)
	}
	if v, ok := fields["roi"]; ok {
		if bytes.Equal(v, []byte("null")) {
			return nil, fmt.Errorf("roi：字段格式不支持")
		}
		if json.Unmarshal(v, &node.ROIReference) != nil {
			var coords []*int
			if err := read("roi", &coords); err != nil {
				return nil, err
			}
			for _, part := range coords {
				if part == nil {
					return nil, fmt.Errorf("roi：坐标须为整数")
				}
				node.ROI = append(node.ROI, *part)
			}
		}
	}
	if composite != "" {
		var children []json.RawMessage
		if err := read(composite, &children); err != nil {
			return nil, err
		}
		for i, child := range children {
			var c RecognitionCondition
			if bytes.HasPrefix(child, []byte{'"'}) {
				if json.Unmarshal(child, &c.Node) != nil || (!incomplete && c.Node == "") {
					return nil, fmt.Errorf("%s[%d]：节点引用无效", composite, i)
				}
			} else {
				childFields, err := workflowObject(child)
				if err != nil {
					return nil, fmt.Errorf("%s[%d]：%w", composite, i, err)
				}
				if v, ok := childFields["sub_name"]; ok && (bytes.Equal(v, []byte("null")) || json.Unmarshal(v, &c.Alias) != nil) {
					return nil, fmt.Errorf("%s[%d] · sub_name：字段格式不支持", composite, i)
				}
				c.Inline = &WorkflowNode{}
				keys, err := importRecognition(childFields, c.Inline, depth+1, incomplete)
				if err == nil {
					err = workflowFields(childFields, append(keys, "sub_name")...)
				}
				if err != nil {
					return nil, fmt.Errorf("%s[%d]：%w", composite, i, err)
				}
			}
			node.Conditions = append(node.Conditions, c)
		}
	}
	return allowed, nil
}
