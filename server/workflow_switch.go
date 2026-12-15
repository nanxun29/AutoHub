package main

import (
	"encoding/json"
	"fmt"
	"regexp"
)

type SwitchCase struct {
	Target string        `json:"target,omitempty"`
	Op     string        `json:"op,omitempty"`
	Value  string        `json:"value,omitempty"`
	Spec   *WorkflowNode `json:"spec,omitempty"`
}

func (p *RecognitionPolicy) isSwitch() bool {
	return p != nil && (p.Mode == "conditions" || p.Mode == "result")
}

var decimalValue = regexp.MustCompile(`^[+-]?[0-9]+(\.[0-9]+)?$`)

// Compile each condition using the same selector and asset checks as a normal node.
func switchPipeline(n WorkflowNode, images, models map[string]bool, incomplete bool) (any, error) {
	p := n.Policy
	if n.Action != "DoNothing" || p.Miss != "branch" || len(n.nextNodes()) != 0 || n.ReturnTo != "" || n.OnError != "" || len(p.Cases) < 1 || len(p.Cases) > 32 ||
		(p.Mode == "result" && (n.Recognition != "OCR" || n.Inverse)) || (p.Mode == "conditions" && n.Recognition != "DirectHit") {
		return nil, fmt.Errorf("多路分支需配置 1 至 32 个 Case 和默认出口，结果模式仅支持正向 OCR")
	}
	cases := []map[string]any{}
	for i, c := range p.Cases {
		if !incomplete && c.Target == "" {
			return nil, fmt.Errorf("Case %d 未连接", i+1)
		}
		item := map[string]any{"target": c.Target}
		if p.Mode == "conditions" {
			s := c.Spec
			if s == nil || s.Policy != nil || s.ROIReference != "" || c.Op != "" || c.Value != "" || (s.Recognition != "OCR" && s.Recognition != "TemplateMatch" && s.Recognition != "AndroidWidget") || s.WidgetSelector != nil && s.WidgetSelector.Strategy == "all" {
				return nil, fmt.Errorf("Case %d 识别条件无效", i+1)
			}
			probe, err := recognitionFields(*s, images, models, 0, incomplete)
			if err != nil {
				return nil, fmt.Errorf("Case %d：%w", i+1, err)
			}
			item["probe"] = probe
		} else {
			valid := c.Spec == nil && len(c.Value) <= 512
			switch c.Op {
			case "eq", "ne", "contains":
				valid = valid && c.Value != ""
			case "regex":
				_, err := regexp.Compile(c.Value)
				valid = valid && c.Value != "" && err == nil
			case "gt", "ge", "lt", "le":
				valid = valid && decimalValue.MatchString(c.Value)
			default:
				return nil, fmt.Errorf("Case %d 比较方式无效", i+1)
			}
			if !valid && !incomplete {
				return nil, fmt.Errorf("Case %d 比较值无效", i+1)
			}
			item["op"] = c.Op
			item["value"] = c.Value
		}
		cases = append(cases, item)
	}
	var out map[string]any
	if err := json.Unmarshal([]byte(encoded(p)), &out); err != nil {
		return nil, err
	}
	out["cases"] = cases
	return out, nil
}

func importCases(raw json.RawMessage, p *RecognitionPolicy, incomplete bool) error {
	var cases []json.RawMessage
	if err := json.Unmarshal(raw, &cases); err != nil {
		return err
	}
	for i, b := range cases {
		fields, err := workflowObject(b)
		if err != nil || workflowFields(fields, "target", "op", "value", "probe") != nil {
			return fmt.Errorf("Case %d 格式无效", i+1)
		}
		if probe, ok := fields["probe"]; ok {
			spec := &WorkflowNode{}
			obj, err := workflowObject(probe)
			if err != nil {
				return err
			}
			allowed, err := importRecognition(obj, spec, 0, incomplete)
			if err != nil || workflowFields(obj, allowed...) != nil {
				return fmt.Errorf("Case %d 识别配置无效", i+1)
			}
			p.Cases[i].Spec = spec
		}
	}
	return nil
}
