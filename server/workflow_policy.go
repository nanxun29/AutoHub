package main

import "fmt"

const policyMarker = "autohub-policy-v1.json"
const policyHeader = "X-AutoHub-Policy"

type RecognitionPolicy struct {
	Verify     bool         `json:"verify,omitempty"`
	Cases      []SwitchCase `json:"cases,omitempty"`
	Mode       string       `json:"mode"`
	Miss       string       `json:"miss"`
	OnMiss     string       `json:"onMiss,omitempty"`
	Attempts   int          `json:"attempts"`
	BackoffMax int          `json:"backoffMaxMs,omitempty"`
	Interval   int          `json:"intervalMs"`
	Timeout    int          `json:"timeoutMs"`
	MaxHits    int          `json:"maxHits"`
	Cooldown   int          `json:"cooldownMs"`
}

func (n WorkflowNode) listener() bool { return n.Policy != nil && n.Policy.Mode == "listener" }

func validatePolicy(n WorkflowNode, incomplete bool) error {
	p := n.Policy
	if !p.isSwitch() && len(p.Cases) > 0 {
		return fmt.Errorf("普通识别策略不能包含 Case")
	}
	if n.Loop != nil || (!n.listener() && p.Mode != "condition" && p.Mode != "step" && !p.isSwitch()) {
		return fmt.Errorf("识别策略类型无效")
	}
	for _, v := range []int{p.Attempts, p.BackoffMax, p.Interval, p.Timeout, p.MaxHits, p.Cooldown} {
		if v < 0 || v > 86400000 {
			return fmt.Errorf("识别策略参数超出范围")
		}
	}
	if p.BackoffMax > 0 && (p.Interval <= 0 || p.BackoffMax < p.Interval) {
		return fmt.Errorf("启用退避时识别间隔须大于零且不超过退避上限")
	}
	if n.listener() && (p.Miss != "skip" || n.ReturnTo != "" || n.Inverse || n.ROIReference != "" || n.Recognition == "DirectHit" || n.Recognition == "Custom" || (!incomplete && n.Recognition == "OCR" && len(n.Expected) == 0)) {
		return fmt.Errorf("全局监听需要独立的正向识别条件，未命中时跳过")
	}
	if n.Recognition == "AndroidWidget" && n.WidgetSelector != nil && n.WidgetSelector.Strategy == "all" {
		return fmt.Errorf("识别策略不支持批量控件")
	}
	switch p.Miss {
	case "skip", "stop":
		if p.OnMiss != "" {
			return fmt.Errorf("请清除未命中连线")
		}
	case "branch":
		if !incomplete && p.OnMiss == "" {
			return fmt.Errorf("请选择未命中分支")
		}
	default:
		return fmt.Errorf("未命中策略无效")
	}
	return nil
}

// A listener returns via JumpBack. Sharing its handler with the task path would
// suppress listening on that path and could replay normal actions on return.
func validateListenerPaths(graph Workflow, nodes map[string]WorkflowNode) error {
	handlers := map[string]bool{}
	for _, n := range graph.Nodes {
		if n.listener() {
			for _, id := range loopBody(n.ID, nodes) {
				handlers[id] = true
			}
		}
	}
	if len(handlers) == 0 {
		return nil
	}
	for _, task := range graph.Manifest.Tasks {
		for _, id := range loopBody(task.Entry, nodes) {
			if handlers[id] {
				return badRequest(fmt.Sprintf("监听分支和主流程不能共用节点「%s」，监听分支结束后会自动返回", id))
			}
		}
	}
	return nil
}
