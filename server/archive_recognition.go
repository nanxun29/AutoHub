package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strings"
)

func validateZIPRecognition(raw json.RawMessage, location string, resources map[string]string, depth int) (WorkflowNode, error) {
	var node WorkflowNode
	invalid := func(message string) (WorkflowNode, error) { return node, fmt.Errorf("%s：%s", location, message) }
	if depth > 16 {
		return invalid("组合识别嵌套超过 16 层")
	}
	var input struct {
		Recognition string            `json:"recognition"`
		Model       string            `json:"model"`
		CustomParam json.RawMessage   `json:"custom_recognition_param"`
		Inverse     bool              `json:"inverse"`
		Custom      string            `json:"custom_recognition"`
		All         []json.RawMessage `json:"all_of"`
		Any         []json.RawMessage `json:"any_of"`
		Template    json.RawMessage   `json:"template"`
	}
	if len(raw) == 0 || raw[0] != '{' || json.Unmarshal(raw, &input) != nil {
		return invalid("识别配置格式无效")
	}
	node.Recognition = input.Recognition
	switch input.Recognition {
	case "", "DirectHit", "ColorMatch":
	case "TemplateMatch", "FeatureMatch":
		var names []string
		var name string
		if json.Unmarshal(input.Template, &name) == nil && name != "" {
			names = []string{name}
		} else if json.Unmarshal(input.Template, &names) != nil || len(names) == 0 {
			return invalid("缺少有效的模板图片")
		}
		for _, name := range names {
			if strings.TrimSpace(name) == "" {
				return invalid("模板图片名称不能为空")
			}
			resources["image/"+name] = location
		}
	case "OCR":
		if input.Model != "" {
			return invalid("OCR 请使用 APK 内置模型")
		}
	case "NeuralNetworkClassify", "NeuralNetworkDetect":
		kind := modelKind(input.Recognition)
		if !validModel(kind, input.Model) {
			return invalid("请指定有效的 ONNX 模型")
		}
		resources["model/"+kind+"/"+input.Model] = location
	case "Custom":
		switch input.Custom {
		case androidRecognition:
		case widgetRecognition, widgetV2:
			selector, err := decodeWidgetSelector(input.CustomParam, false)
			if err != nil {
				return invalid(err.Error())
			}
			if input.Inverse {
				return invalid("Android 控件识别仅支持正向匹配")
			}
			node.Recognition, node.WidgetSelector = "AndroidWidget", &selector
		default:
			if strings.TrimSpace(input.Custom) == "" {
				return invalid("缺少自定义识别名称")
			}
			node.CustomRecognition = strings.TrimSpace(input.Custom)
		}
	case "And", "Or":
		children := input.All
		if input.Recognition == "Or" {
			children = input.Any
		}
		if len(children) == 0 {
			return invalid("组合识别缺少条件")
		}
		for i, child := range children {
			if bytes.HasPrefix(child, []byte{'"'}) {
				var ref string
				if json.Unmarshal(child, &ref) != nil || ref == "" {
					return invalid("识别引用无效")
				}
				node.Conditions = append(node.Conditions, RecognitionCondition{Node: ref})
			} else {
				inline, err := validateZIPRecognition(child, fmt.Sprintf("%s · 条件 %d", location, i+1), resources, depth+1)
				if err != nil {
					return node, err
				}
				node.Conditions = append(node.Conditions, RecognitionCondition{Inline: &inline})
			}
		}
	default:
		return invalid(fmt.Sprintf("Pipeline 识别类型 %q 不受支持", input.Recognition))
	}
	return node, nil
}
