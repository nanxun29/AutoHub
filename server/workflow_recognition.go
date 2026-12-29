package main

import (
	"fmt"
	"math"
	"regexp"
	"strings"
)

const androidRecognition = "CheckIsAndroid"

type RecognitionOptions struct {
	GreenMask         bool                   `json:"greenMask,omitempty"`
	ROI               []int                  `json:"roi,omitempty"`
	ROIReference      string                 `json:"roiReference,omitempty"`
	Inverse           bool                   `json:"inverse,omitempty"`
	Templates         []string               `json:"templates,omitempty"`
	Detector          string                 `json:"detector,omitempty"`
	Ratio             *float64               `json:"ratio,omitempty"`
	Expected          []any                  `json:"expected,omitempty"`
	Regex             bool                   `json:"regex,omitempty"`
	Exact             bool                   `json:"exact,omitempty"`
	Model             string                 `json:"model,omitempty"`
	Labels            []string               `json:"labels,omitempty"`
	Conditions        []RecognitionCondition `json:"conditions,omitempty"`
	BoxIndex          *int                   `json:"boxIndex,omitempty"`
	WidgetSelector    *WidgetSelector        `json:"widgetSelector,omitempty"`
	CustomRecognition string                 `json:"customRecognition,omitempty"`
	ReuseScreen       bool                   `json:"reuseScreen,omitempty"`
}

type RecognitionCondition struct {
	Node   string        `json:"node,omitempty"`
	Alias  string        `json:"alias,omitempty"`
	Inline *WorkflowNode `json:"inline,omitempty"`
}

func modelKind(recognition string) string {
	switch recognition {
	case "NeuralNetworkClassify":
		return "classify"
	case "NeuralNetworkDetect":
		return "detect"
	default:
		return ""
	}
}

func validConfidence(value *float64) bool {
	return value == nil || (*value >= 0 && *value <= 1)
}

func recognitionFields(n WorkflowNode, images, models map[string]bool, depth int, incomplete bool) (map[string]any, error) {
	if depth > 16 {
		return nil, fmt.Errorf("组合识别嵌套超过 16 层")
	}
	fields := map[string]any{"recognition": n.Recognition}
	if n.ROIReference != "" && len(n.ROI) > 0 {
		return nil, fmt.Errorf("请使用固定区域或引用区域其中一种")
	}
	if n.ROIReference != "" {
		fields["roi"] = n.ROIReference
	}
	if len(n.ROI) > 0 {
		if !incomplete && len(n.ROI) != 4 {
			return nil, fmt.Errorf("识别区域需要 X、Y、宽和高")
		}
		fields["roi"] = n.ROI
	}
	if n.Inverse {
		fields["inverse"] = true
	}
	switch n.Recognition {
	case "DirectHit":
	case "ColorMatch":
		if !incomplete {
			if len(n.Lower) != 3 || len(n.Upper) != 3 {
				return nil, fmt.Errorf("请设置 RGB 下限和上限")
			}
			for i := range 3 {
				if n.Lower[i] < 0 || n.Upper[i] > 255 || n.Lower[i] > n.Upper[i] {
					return nil, fmt.Errorf("RGB 值须在 0 至 255，下限不能高于上限")
				}
			}
		}
		fields["method"] = 4
		if len(n.Lower) > 0 {
			fields["lower"] = n.Lower
		}
		if len(n.Upper) > 0 {
			fields["upper"] = n.Upper
		}
		if n.Count != nil {
			if *n.Count < 0 {
				return nil, fmt.Errorf("像素数量不能为负")
			}
			fields["count"] = *n.Count
		}
		if n.Connected != nil {
			fields["connected"] = *n.Connected
		}
	case "TemplateMatch", "FeatureMatch":
		templates := imageReferences(n)
		if !incomplete && len(templates) == 0 {
			return nil, fmt.Errorf("请选择已上传的模板 PNG")
		}
		for _, name := range templates {
			if !incomplete && !images[name] {
				return nil, fmt.Errorf("找不到模板 PNG %q", name)
			}
		}
		if len(templates) == 1 {
			fields["template"] = templates[0]
		} else if len(templates) > 1 {
			fields["template"] = templates
		}
		if n.GreenMask {
			fields["green_mask"] = true
		}
		if n.Recognition == "TemplateMatch" {
			if !validConfidence(n.Threshold) {
				return nil, fmt.Errorf("匹配阈值须在 0 至 1")
			}
			if n.Threshold != nil {
				fields["threshold"] = *n.Threshold
			}
			break
		}
		if n.Count != nil {
			if *n.Count < 0 {
				return nil, fmt.Errorf("特征点数不能为负")
			}
			fields["count"] = *n.Count
		}
		switch n.Detector {
		case "":
		case "SIFT", "KAZE", "AKAZE", "BRISK", "ORB":
			fields["detector"] = n.Detector
		default:
			return nil, fmt.Errorf("不支持特征检测器 %q", n.Detector)
		}
		if !validConfidence(n.Ratio) {
			return nil, fmt.Errorf("匹配比例须在 0 至 1")
		}
		if n.Ratio != nil {
			fields["ratio"] = *n.Ratio
		}
	case "OCR":
		if !incomplete && n.Exact && len(n.Expected) == 0 {
			return nil, fmt.Errorf("等于或不等于匹配须填写预期文字")
		}
		expected := make([]string, 0, len(n.Expected))
		for _, value := range n.Expected {
			input, ok := value.(string)
			if !ok || (!incomplete && input == "") {
				return nil, fmt.Errorf("预期文字须为非空文本")
			}
			if !n.Regex || n.Exact {
				input = regexp.QuoteMeta(input)
			}
			if n.Exact {
				input = "^" + input + "$"
			}
			expected = append(expected, input)
		}
		if len(expected) != 0 {
			fields["expected"] = expected
		}
		if !validConfidence(n.Threshold) {
			return nil, fmt.Errorf("文字置信度须在 0 至 1")
		}
		if n.Threshold != nil {
			fields["threshold"] = *n.Threshold
		}
	case "NeuralNetworkClassify", "NeuralNetworkDetect":
		if !incomplete && !models[modelKind(n.Recognition)+"/"+n.Model] {
			return nil, fmt.Errorf("请选择已上传的 %s ONNX 模型", map[string]string{"classify": "分类", "detect": "检测"}[modelKind(n.Recognition)])
		}
		fields["model"] = n.Model
		for _, value := range n.Expected {
			switch entry := value.(type) {
			case float64:
				if entry < 0 || entry > math.MaxInt32 || math.Trunc(entry) != entry {
					return nil, fmt.Errorf("类别编号须为非负整数")
				}
			case string:
				if strings.TrimSpace(entry) == "" {
					return nil, fmt.Errorf("类别名称不能为空")
				}
			default:
				return nil, fmt.Errorf("预期类别须填写名称或编号")
			}
		}
		if len(n.Expected) > 0 {
			fields["expected"] = n.Expected
		}
		if len(n.Labels) > 0 {
			fields["labels"] = n.Labels
		}
		if n.Recognition == "NeuralNetworkDetect" {
			if !validConfidence(n.Threshold) {
				return nil, fmt.Errorf("检测置信度须在 0 至 1")
			}
			if n.Threshold != nil {
				fields["threshold"] = *n.Threshold
			}
		}
	case "And", "Or":
		if !incomplete && len(n.Conditions) == 0 {
			return nil, fmt.Errorf("请添加组合识别条件")
		}
		key := "any_of"
		if n.Recognition == "And" {
			key = "all_of"
			if n.BoxIndex != nil {
				if !incomplete && (*n.BoxIndex < 0 || *n.BoxIndex >= len(n.Conditions)) {
					return nil, fmt.Errorf("点击位置须来自组内有效条件")
				}
				fields["box_index"] = *n.BoxIndex
			}
		}
		values := make([]any, 0, len(n.Conditions))
		aliases := map[string]bool{}
		for i, c := range n.Conditions {
			switch {
			case c.Node != "" && c.Inline == nil && c.Alias == "":
				values = append(values, c.Node)
			case c.Node == "" && c.Inline != nil:
				inline, err := recognitionFields(*c.Inline, images, models, depth+1, incomplete)
				if err != nil {
					return nil, fmt.Errorf("条件 %d：%w", i+1, err)
				}
				if c.Alias != "" {
					if aliases[c.Alias] {
						return nil, fmt.Errorf("条件 %d 的别名重复", i+1)
					}
					aliases[c.Alias] = true
					inline["sub_name"] = c.Alias
				}
				values = append(values, inline)
			default:
				if !incomplete {
					return nil, fmt.Errorf("条件 %d 须选择识别方式或引用节点", i+1)
				}
				values = append(values, "")
			}
		}
		fields[key] = values
	case "AndroidWidget":
		selector := WidgetSelector{}
		if n.WidgetSelector != nil {
			selector = *n.WidgetSelector
		}
		if err := selector.validate(incomplete); err != nil {
			return nil, err
		}
		if n.Inverse {
			return nil, fmt.Errorf("Android 控件识别仅支持正向匹配")
		}
		fields["recognition"] = "Custom"
		fields["custom_recognition"] = widgetRecognition
		if selector.XPath != "" || selector.Strategy != "" || selector.TextMode != "" {
			fields["custom_recognition"] = widgetV2
		}
		fields["custom_recognition_param"] = selector
	case "Custom":
		name := strings.TrimSpace(n.CustomRecognition)
		if !incomplete && name == "" {
			return nil, fmt.Errorf("自定义识别缺少 customRecognition 名称")
		}
		fields["recognition"] = "Custom"
		fields["custom_recognition"] = name
		if n.CustomRecognitionParam != nil {
			fields["custom_recognition_param"] = n.CustomRecognitionParam
		}
	default:
		return nil, fmt.Errorf("识别方式 %q 不受支持", n.Recognition)
	}
	return fields, nil
}

func imageReferences(n WorkflowNode) []string {
	if n.Recognition != "TemplateMatch" && n.Recognition != "FeatureMatch" {
		return nil
	}
	if len(n.Templates) > 0 {
		return n.Templates
	}
	if n.Template != "" {
		return []string{n.Template}
	}
	return nil
}

// visitRecognition walks inline conditions. Referenced nodes are validated and walked separately.
func visitRecognition(n WorkflowNode, visit func(WorkflowNode, string)) {
	if n.Policy.isSwitch() {
		for _, c := range n.Policy.Cases {
			if c.Spec != nil {
				visit(*c.Spec, "")
			}
		}
	}
	visit(n, "")
	if n.Recognition != "And" && n.Recognition != "Or" {
		return
	}
	for _, c := range n.Conditions {
		if c.Inline != nil {
			visitRecognition(*c.Inline, visit)
		}
		if c.Node != "" {
			visit(n, c.Node)
		}
	}
}

func validateRecognitionReferences(nodes map[string]WorkflowNode) error {
	colors := map[string]int{}
	var walk func(string) error
	walk = func(id string) error {
		if colors[id] == 2 {
			return nil
		}
		if colors[id] == 1 {
			return nodeInvalid(nodes[id], "存在循环识别引用")
		}
		node, exists := nodes[id]
		if !exists {
			return fmt.Errorf("引用的识别节点 %q 不存在", id)
		}
		colors[id] = 1
		var err error
		visitRecognition(node, func(_ WorkflowNode, ref string) {
			if ref != "" && err == nil {
				err = walk(ref)
			}
		})
		if err != nil {
			return nodeInvalid(node, err.Error())
		}
		colors[id] = 2
		return nil
	}
	for id := range nodes {
		if err := walk(id); err != nil {
			return err
		}
	}
	return nil
}
