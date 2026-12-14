package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strings"
)

const widgetMarker = "autohub-widgets-v1.json"
const widgetRecognition = "AutoHubAndroidWidgetV1"
const widgetCapabilityHeader = "X-AutoHub-Android-Widget"
const widgetUpgradeMessage = "该功能需要支持 Android 控件识别的 AutoHub，请升级并重新连接设备"
const widgetValueLimit = 1024

const widgetV2Marker = "autohub-widgets-v2.json"

func usesWidgetV2(node WorkflowNode) bool {
	found := false
	visitRecognition(node, func(r WorkflowNode, _ string) {
		w := r.WidgetSelector
		if r.Recognition == "AndroidWidget" && w != nil && (w.XPath != "" || w.Strategy != "" || w.TextMode != "") {
			found = true
		}
	})
	return found
}

const widgetV2 = "AutoHubAndroidWidgetV2"

type WidgetSelector struct {
	TextMode    string `json:"textMode,omitempty"`
	Strategy    string `json:"strategy,omitempty"`
	Index       int    `json:"index,omitempty"`
	Batch       string `json:"batch,omitempty"`
	Limit       int    `json:"limit,omitempty"`
	Interval    int    `json:"interval,omitempty"`
	Timeout     int    `json:"timeout,omitempty"`
	XPath       string `json:"xpath,omitempty"`
	ResourceID  string `json:"resourceId,omitempty"`
	Text        string `json:"text,omitempty"`
	Description string `json:"description,omitempty"`
	Package     string `json:"packageName,omitempty"`
	Class       string `json:"className,omitempty"`
}

func (w WidgetSelector) identifiesWidget() bool {
	return strings.TrimSpace(w.XPath) != "" || strings.TrimSpace(w.ResourceID) != "" || strings.TrimSpace(w.Text) != "" || strings.TrimSpace(w.Description) != "" ||
		(strings.TrimSpace(w.Class) != "" && strings.TrimSpace(w.Package) != "")
}

func (w WidgetSelector) validate(incomplete bool) error {
	switch w.TextMode {
	case "", "exact", "contains", "prefix", "suffix", "regex":
	default:
		return fmt.Errorf("无效文本条件")
	}
	switch w.Strategy {
	case "", "unique", "first", "last", "all", "exists":
	case "index":
		if w.Index < 1 || w.Index > 1000 {
			return fmt.Errorf("控件序号须为 1 至 1000")
		}
	default:
		return fmt.Errorf("无效控件匹配策略")
	}
	switch w.Batch {
	case "", "static", "dynamic", "locked":
	default:
		return fmt.Errorf("无效批量模式")
	}
	if w.Limit < 0 || w.Limit > 1000 || w.Interval < 0 || w.Interval > 60000 || w.Timeout < 0 || w.Timeout > 600000 {
		return fmt.Errorf("批量参数超出允许范围")
	}
	for _, value := range []string{w.XPath, w.ResourceID, w.Text, w.Description, w.Package, w.Class} {
		if len(value) > widgetValueLimit {
			return fmt.Errorf("控件选择器字段超出长度限制")
		}
	}
	if !incomplete && !w.identifiesWidget() {
		return fmt.Errorf("请填写控件的资源 ID、文本、内容描述或包名与类名组合")
	}
	return nil
}

func decodeWidgetSelector(raw json.RawMessage, incomplete bool) (WidgetSelector, error) {
	var selector WidgetSelector
	fields, err := workflowObject(raw)
	if err != nil {
		return selector, fmt.Errorf("控件选择器格式无效")
	}
	if err := workflowFields(fields, "textMode", "strategy", "index", "batch", "limit", "interval", "timeout", "xpath", "resourceId", "text", "description", "packageName", "className"); err != nil {
		return selector, err
	}
	for key, value := range fields {
		if bytes.Equal(value, []byte("null")) {
			return selector, fmt.Errorf("控件选择器字段 %s 须为文本", key)
		}
	}
	if err := json.Unmarshal(raw, &selector); err != nil {
		return selector, fmt.Errorf("控件选择器字段须为文本")
	}
	return selector, selector.validate(incomplete)
}

func usesWidgetRecognition(node WorkflowNode) bool {
	usesWidget := false
	visitRecognition(node, func(reco WorkflowNode, _ string) {
		usesWidget = usesWidget || reco.Recognition == "AndroidWidget"
	})
	return usesWidget
}
