package main

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"math"
	"slices"
	"sort"
	"strings"
)

const (
	maxSubflowCount     = 500
	maxSubflowDepth     = 5
	maxExpandedNodes    = 20000
	subflowPrefixMarker = "__sf_"
)

type WorkflowSubflow struct {
	ID          string            `json:"id"`
	Name        string            `json:"name"`
	Description string            `json:"description,omitempty"`
	Entry       string            `json:"entry"`
	Nodes       []WorkflowNode    `json:"nodes"`
	Viewport    *WorkflowViewport `json:"viewport,omitempty"`
}

type WorkflowSubflowCall struct {
	SubflowID   string            `json:"subflowId"`
	LocalInputs bool              `json:"localInputs,omitempty"`
	Outputs     map[string]string `json:"outputs,omitempty"`
	Inputs      map[string]string `json:"inputs,omitempty"`
}

type packagedSubflowGraph struct {
	Nodes    []WorkflowNode    `json:"nodes"`
	Subflows []WorkflowSubflow `json:"subflows"`
}

func (c *WorkflowSubflowCall) validate(incomplete bool) error {
	if c == nil {
		if incomplete {
			return nil
		}
		return badRequest("请选择要调用的子流程")
	}
	id := strings.TrimSpace(c.SubflowID)
	if !incomplete && id == "" {
		return badRequest("请选择要调用的子流程")
	}
	if len(c.Inputs) > 32 {
		return badRequest("子流程入参变量不能超过 32 个")
	}
	destinations := map[string]bool{}
	for k, dest := range c.Outputs {
		if _, ok := c.Inputs[k]; !c.LocalInputs || !ok || !varNamePattern.MatchString(dest) || destinations[dest] {
			return badRequest("返回参数须引用已声明的局部参数，目标变量名须有效且不能重复")
		}
		destinations[dest] = true
	}
	for k, v := range c.Inputs {
		name := strings.TrimSpace(k)
		if !varNamePattern.MatchString(name) || c.LocalInputs && k != name {
			return badRequest(fmt.Sprintf("子流程入参变量名无效：%q", k))
		}
		if len(v) > 2000 {
			return badRequest(fmt.Sprintf("子流程入参 %q 的值不能超过 2000 字", name))
		}
	}
	return nil
}

func validateSubflowsShape(graph Workflow, incomplete bool) error {
	seenSubflows := make(map[string]bool, len(graph.Subflows))
	for _, sf := range graph.Subflows {
		if strings.TrimSpace(sf.ID) != sf.ID || sf.ID == "" || len(sf.ID) > 64 || strings.ContainsAny(sf.ID, "[]\x00\r\n/\\") || seenSubflows[sf.ID] {
			return badRequest(fmt.Sprintf("子流程标识无效或重复：%q", sf.ID))
		}
		if !incomplete && strings.TrimSpace(sf.Name) == "" {
			return badRequest(fmt.Sprintf("子流程 %q 缺少名称", sf.ID))
		}
		if len(sf.Name) > 120 || len(sf.Description) > 1000 {
			return badRequest(fmt.Sprintf("子流程「%s」名称或说明过长", sf.Name))
		}
		if v := sf.Viewport; v != nil && (math.Abs(v.X) > 1000000 || math.Abs(v.Y) > 1000000 || v.Zoom < 0.1 || v.Zoom > 2) {
			return badRequest(fmt.Sprintf("子流程「%s」画布缩放或位置超限", sf.Name))
		}
		seenSubflows[sf.ID] = true
		nodeIDs := make(map[string]bool, len(sf.Nodes))
		for _, node := range sf.Nodes {
			if strings.TrimSpace(node.ID) != node.ID || node.ID == "" || len(node.ID) > 128 || strings.ContainsAny(node.ID, "[]\x00\r\n") || nodeIDs[node.ID] {
				return badRequest(fmt.Sprintf("子流程「%s」节点标识无效或重复：%q", sf.Name, node.ID))
			}
			if len(node.Label) > 240 || math.Abs(node.X) > 100000 || math.Abs(node.Y) > 100000 {
				return badRequest(fmt.Sprintf("子流程「%s」节点名称或画布位置超限", sf.Name))
			}
			nodeIDs[node.ID] = true
		}
	}
	return nil
}

func hasSubflowUsage(graph Workflow) bool {
	if len(graph.Subflows) > 0 {
		return true
	}
	for _, n := range graph.Nodes {
		if n.Action == "CallSubflow" || n.Subflow != nil {
			return true
		}
	}
	return false
}

func subflowCallPrefix(callPath string) string {
	sum := sha256.Sum256([]byte(callPath))
	return fmt.Sprintf("%s%x_", subflowPrefixMarker, sum[:6])
}

func cloneWorkflowNode(n WorkflowNode) WorkflowNode {
	var out WorkflowNode
	raw, err := json.Marshal(n)
	if err == nil {
		_ = json.Unmarshal(raw, &out)
		return out
	}
	return n
}

func rewriteRecognitionRefs(n *WorkflowNode, remap func(string) string) {
	if n == nil {
		return
	}
	if n.ROIReference != "" {
		n.ROIReference = remap(n.ROIReference)
	}
	for i := range n.Conditions {
		if n.Conditions[i].Node != "" {
			n.Conditions[i].Node = remap(n.Conditions[i].Node)
		}
		if n.Conditions[i].Inline != nil {
			rewriteRecognitionRefs(n.Conditions[i].Inline, remap)
		}
	}
}

func rewriteNodeIDs(n WorkflowNode, remap func(string) string) WorkflowNode {
	n = cloneWorkflowNode(n)
	n.ID = remap(n.ID)
	if n.Next != "" {
		n.Next = remap(n.Next)
	}
	for i := range n.JumpBack {
		n.JumpBack[i] = remap(n.JumpBack[i])
	}
	for i := range n.NextBranches {
		if n.NextBranches[i] != "" {
			n.NextBranches[i] = remap(n.NextBranches[i])
		}
	}
	if n.OnError != "" {
		n.OnError = remap(n.OnError)
	}
	if n.ReturnTo != "" {
		n.ReturnTo = remap(n.ReturnTo)
	}
	rewriteRecognitionRefs(&n, remap)
	if n.Policy != nil {
		if n.Policy.OnMiss != "" {
			n.Policy.OnMiss = remap(n.Policy.OnMiss)
		}
		for i := range n.Policy.Cases {
			if n.Policy.Cases[i].Target != "" {
				n.Policy.Cases[i].Target = remap(n.Policy.Cases[i].Target)
			}
			if n.Policy.Cases[i].Spec != nil {
				rewriteRecognitionRefs(n.Policy.Cases[i].Spec, remap)
			}
		}
	}
	if n.Loop != nil {
		if n.Loop.Body != "" {
			n.Loop.Body = remap(n.Loop.Body)
		}
		if n.Loop.Swipe != "" {
			n.Loop.Swipe = remap(n.Loop.Swipe)
		}
		if n.Loop.Condition != nil {
			rewriteRecognitionRefs(n.Loop.Condition, remap)
		}
		if n.Loop.Region != nil && n.Loop.Region.Mode == "anchor" && n.Loop.Region.Anchor != "" {
			n.Loop.Region.Anchor = remap(n.Loop.Region.Anchor)
		}
	}
	for key, pos := range n.Coordinates {
		if pos.Mode == "anchor" && pos.Anchor != "" {
			pos.Anchor = remap(pos.Anchor)
			n.Coordinates[key] = pos
		}
	}
	return n
}

func validateSubflowDefinition(sf WorkflowSubflow, subflowMap map[string]WorkflowSubflow, incomplete bool) error {
	prefix := fmt.Sprintf("子流程「%s」", sf.Name)
	if sf.Name == "" {
		prefix = fmt.Sprintf("子流程 %q", sf.ID)
	}
	if len(sf.Nodes) == 0 {
		if incomplete {
			return nil
		}
		return badRequest(prefix + "：至少需要一个节点")
	}
	nodeMap := make(map[string]WorkflowNode, len(sf.Nodes))
	for _, n := range sf.Nodes {
		nodeMap[n.ID] = n
	}
	entry := strings.TrimSpace(sf.Entry)
	if entry == "" {
		if !incomplete {
			return badRequest(prefix + "：请指定入口节点")
		}
	} else {
		entryNode, exists := nodeMap[entry]
		if !exists {
			return badRequest(fmt.Sprintf("%s：入口节点 %q 不存在", prefix, entry))
		}
		if entryNode.listener() {
			return badRequest(prefix + "：全局监听不能作为子流程入口")
		}
	}
	for _, n := range sf.Nodes {
		if n.Action == "CallSubflow" {
			if err := n.Subflow.validate(incomplete); err != nil {
				return badRequest(fmt.Sprintf("%s · %s：%s", prefix, nodeDisplayName(n), err.Error()))
			}
			if n.Subflow != nil && strings.TrimSpace(n.Subflow.SubflowID) != "" {
				if _, ok := subflowMap[strings.TrimSpace(n.Subflow.SubflowID)]; !ok {
					return badRequest(fmt.Sprintf("%s · %s：引用的子流程 %q 不存在", prefix, nodeDisplayName(n), n.Subflow.SubflowID))
				}
			}
		}
	}
	// Reuse standard link validation inside this subflow.
	subGraph := Workflow{
		Manifest: Manifest{
			ID:      "subflow",
			Name:    sf.Name,
			Version: "1.0.0",
			Tasks:   []Action{{ID: "entry", Name: sf.Name, Entry: entry}},
		},
		Nodes: sf.Nodes,
	}
	if err := validateWorkflowLinks(subGraph, incomplete); err != nil {
		return badRequest(prefix + " · " + err.Error())
	}
	return nil
}

func detectSubflowCycles(subflowMap map[string]WorkflowSubflow) error {
	// 0 = unvisited, 1 = visiting, 2 = visited
	state := make(map[string]int, len(subflowMap))
	var stack []string
	var dfs func(id string, depth int) error
	dfs = func(id string, depth int) error {
		if state[id] == 2 {
			return nil
		}
		if state[id] == 1 {
			names := make([]string, 0, len(stack)+1)
			for _, sid := range stack {
				names = append(names, subflowMap[sid].Name)
			}
			names = append(names, subflowMap[id].Name)
			return badRequest("子流程存在循环调用：" + strings.Join(names, " → "))
		}
		if depth > maxSubflowDepth {
			return badRequest(fmt.Sprintf("子流程嵌套层级不能超过 %d 层", maxSubflowDepth))
		}
		state[id] = 1
		stack = append(stack, id)
		sf := subflowMap[id]
		for _, n := range sf.Nodes {
			if n.Action == "CallSubflow" && n.Subflow != nil {
				target := strings.TrimSpace(n.Subflow.SubflowID)
				if target != "" {
					if _, exists := subflowMap[target]; exists {
						if err := dfs(target, depth+1); err != nil {
							return err
						}
					}
				}
			}
		}
		stack = stack[:len(stack)-1]
		state[id] = 2
		return nil
	}
	keys := make([]string, 0, len(subflowMap))
	for id := range subflowMap {
		keys = append(keys, id)
	}
	sort.Strings(keys)
	for _, id := range keys {
		if err := dfs(id, 1); err != nil {
			return err
		}
	}
	return nil
}

// expandSubflows validates all Subflow definitions and expands every CallSubflow node
// into standard flat WorkflowNodes with deterministic call-site prefixes.
func expandSubflows(graph Workflow, incomplete bool) (Workflow, error) {
	if !hasSubflowUsage(graph) {
		return graph, nil
	}
	if err := validateSubflowsShape(graph, incomplete); err != nil {
		return Workflow{}, err
	}
	subflowMap := make(map[string]WorkflowSubflow, len(graph.Subflows))
	for _, sf := range graph.Subflows {
		subflowMap[sf.ID] = sf
	}
	for _, sf := range graph.Subflows {
		if err := validateSubflowDefinition(sf, subflowMap, incomplete); err != nil {
			return Workflow{}, err
		}
	}
	if err := detectSubflowCycles(subflowMap); err != nil {
		return Workflow{}, err
	}

	var expandNodes func(nodes []WorkflowNode, pathPrefix, labelPrefix string, depth int) ([]WorkflowNode, error)
	expandNodes = func(nodes []WorkflowNode, pathPrefix, labelPrefix string, depth int) ([]WorkflowNode, error) {
		out := make([]WorkflowNode, 0, len(nodes))
		for _, raw := range nodes {
			if raw.Action != "CallSubflow" || raw.Disabled {
				out = append(out, raw)
				continue
			}
			if err := raw.Subflow.validate(incomplete); err != nil {
				return nil, nodeInvalid(raw, err.Error())
			}
			if raw.Subflow == nil || strings.TrimSpace(raw.Subflow.SubflowID) == "" {
				if incomplete {
					bridge := cloneWorkflowNode(raw)
					bridge.Action = "DoNothing"
					bridge.Subflow = nil
					out = append(out, bridge)
					continue
				}
				return nil, nodeInvalid(raw, "请选择要调用的子流程")
			}
			if depth >= maxSubflowDepth {
				return nil, nodeInvalid(raw, fmt.Sprintf("子流程嵌套层级不能超过 %d 层", maxSubflowDepth))
			}
			targetID := strings.TrimSpace(raw.Subflow.SubflowID)
			sf, exists := subflowMap[targetID]
			if !exists {
				return nil, nodeInvalid(raw, fmt.Sprintf("引用的子流程 %q 不存在", targetID))
			}
			if len(sf.Nodes) == 0 || strings.TrimSpace(sf.Entry) == "" {
				if incomplete {
					bridge := cloneWorkflowNode(raw)
					bridge.Action = "DoNothing"
					bridge.Subflow = nil
					out = append(out, bridge)
					continue
				}
				return nil, nodeInvalid(raw, fmt.Sprintf("子流程「%s」未配置入口或节点", sf.Name))
			}

			callPath := pathPrefix + "/" + raw.ID + ":" + sf.ID
			prefix := subflowCallPrefix(callPath)
			callLabel := strings.TrimSpace(raw.Label)
			if callLabel == "" {
				callLabel = sf.Name
			}
			if labelPrefix != "" {
				callLabel = labelPrefix + " / " + callLabel
			}

			// First recursively expand any nested CallSubflow nodes inside sf.Nodes.
			innerExpanded, err := expandNodes(sf.Nodes, callPath, callLabel, depth+1)
			if err != nil {
				return nil, err
			}

			innerIDSet := make(map[string]bool, len(innerExpanded))
			for _, in := range innerExpanded {
				innerIDSet[in.ID] = true
			}
			remap := func(id string) string {
				if id == "" || !innerIDSet[id] {
					return id
				}
				return prefix + id
			}

			// A call can itself end an iteration. Route natural exits through a
			// single continuation so the return never competes with the entry.
			var continuation *WorkflowNode
			params := raw.Subflow.params(callPath)
			var outputs []WorkflowNode
			if raw.ReturnTo != "" || len(raw.Subflow.Outputs) > 0 {
				continuation = &WorkflowNode{ID: prefix + "__exit", Recognition: "DirectHit", Action: "DoNothing", Next: raw.Next, NextBranches: slices.Clone(raw.NextBranches), JumpBack: slices.Clone(raw.JumpBack), ReturnTo: raw.ReturnTo, BreakLoop: raw.BreakLoop}
			}
			if continuation != nil {
				outputs = raw.Subflow.exportNodes(prefix, params, continuation.ID, raw.OnError)
			}
			// JumpBack handlers must terminate without the caller continuation so Maa can pop its return stack.
			handlers := jumpBackHandlers(innerExpanded)
			remapped := make([]WorkflowNode, 0, len(innerExpanded))
			for _, in := range innerExpanded {
				rn := rewriteNodeIDs(in, remap)
				params.bind(&rn)
				if rn.Label == "" {
					rn.Label = in.ID
				}
				if !strings.HasPrefix(rn.Label, callLabel+" / ") {
					rn.Label = callLabel + " / " + rn.Label
				}
				// Wire natural exits inside the subflow to callNode's next targets.
				if !handlers[in.ID] && len(rn.nextNodes()) == 0 && rn.ReturnTo == "" && rn.Action != "StopTask" && !rn.listener() {
					rn.Next = raw.Next
					rn.NextBranches = slices.Clone(raw.NextBranches)
					rn.JumpBack = slices.Clone(raw.JumpBack)
					if continuation != nil {
						rn.Next = continuation.ID
						if len(outputs) > 0 {
							rn.Next = outputs[0].ID
						}
						rn.NextBranches = nil
						rn.JumpBack = nil
					}
				}
				// Inherit callNode's OnError as subflow-level fallback when inner node has no custom OnError.
				if raw.OnError != "" && rn.OnError == "" && rn.Action != "StopTask" && !rn.listener() {
					rn.OnError = raw.OnError
					rn.ErrorJumpBack = raw.ErrorJumpBack
				}
				remapped = append(remapped, rn)
			}

			entryTarget := remap(strings.TrimSpace(sf.Entry))

			// Synthesize optional SetVariable nodes for CallSubflow inputs before entering entryTarget.
			var inputNodes []WorkflowNode
			if len(raw.Subflow.Inputs) > 0 {
				keys := make([]string, 0, len(raw.Subflow.Inputs))
				for k := range raw.Subflow.Inputs {
					keys = append(keys, k)
				}
				sort.Strings(keys)
				for i, k := range keys {
					inID := fmt.Sprintf("%s__in_%d", prefix, i)
					nextTarget := entryTarget
					if i+1 < len(keys) {
						nextTarget = fmt.Sprintf("%s__in_%d", prefix, i+1)
					}
					inputNodes = append(inputNodes, WorkflowNode{
						ID:          inID,
						Label:       fmt.Sprintf("%s / 参数 %s", callLabel, strings.TrimSpace(k)),
						Recognition: "DirectHit",
						Action:      "SetVariable",
						Variable: &WorkflowVariable{
							Name:  params.name(strings.TrimSpace(k)),
							Value: raw.Subflow.Inputs[k],
							Op:    "set",
						},
						Next:    nextTarget,
						OnError: raw.OnError,
					})
				}
				entryTarget = inputNodes[0].ID
			}

			// Transform callNode itself into a bridge node preserving its recognition/policy/ROI/timeout.
			bridge := cloneWorkflowNode(raw)
			bridge.Action = "DoNothing"
			bridge.Subflow = nil
			bridge.Next = entryTarget
			bridge.ReturnTo, bridge.BreakLoop = "", false
			if continuation != nil {
				remapped = append(remapped, outputs...)
				remapped = append(remapped, *continuation)
			}
			bridge.NextBranches = nil
			bridge.JumpBack = nil

			out = append(out, bridge)
			out = append(out, inputNodes...)
			out = append(out, remapped...)
		}
		return out, nil
	}

	expandedNodes, err := expandNodes(graph.Nodes, "", "", 0)
	if err != nil {
		return Workflow{}, err
	}
	expanded := graph
	expanded.Nodes = expandedNodes
	expanded.Subflows = nil
	return expanded, nil
}

func jumpBackHandlers(nodes []WorkflowNode) map[string]bool {
	index := make(map[string]WorkflowNode, len(nodes))
	var queue []string
	for _, n := range nodes {
		index[n.ID] = n
		for _, target := range n.nextNodes() {
			if slices.Contains(n.JumpBack, target) {
				queue = append(queue, target)
			}
		}
		if n.ErrorJumpBack {
			queue = append(queue, n.OnError)
		}
	}
	seen := map[string]bool{}
	for len(queue) > 0 {
		id := queue[0]
		queue = queue[1:]
		if id == "" || seen[id] {
			continue
		}
		seen[id] = true
		queue = append(queue, index[id].outgoing()...)
	}
	return seen
}
