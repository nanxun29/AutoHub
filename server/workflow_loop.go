package main

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"slices"
	"sort"
)

const nestedLoopMarker = "autohub-nested-loop-v1.json"
const nestedRecognition = "AutoHubNestedRoundV1"
const nestedHeader = "X-AutoHub-Nested-Loop"
const loopScreenMarker = "autohub-loop-screen-v1.json"
const loopScreenRecognition = "AutoHubLoopScreenV1"

type WorkflowLoop struct {
	Mode      string            `json:"mode"`
	Limit     *int              `json:"limit,omitempty"`
	Body      string            `json:"body,omitempty"`
	Condition *WorkflowNode     `json:"condition,omitempty"`
	Compare   string            `json:"compare,omitempty"`
	Swipe     string            `json:"swipe,omitempty"`
	Region    *RelativePosition `json:"region,omitempty"`
}

var loopRoles = []string{"round", "return", "condition", "limit", "complete"}
var loopRoleLabels = map[string]string{"round": "开始本轮", "return": "本轮结束", "condition": "满足退出条件", "limit": "达到次数上限", "complete": "循环完成"}

type workflowLoopMarker struct {
	WorkflowLoop
	Inherited []string `json:"inherited,omitempty"`
}

func loopHelper(id, role string) string {
	hash := sha256.Sum256([]byte(id))
	return fmt.Sprintf("__autohub_loop_%x_%s", hash[:12], role)
}

const jumpBackPrefix = "[JumpBack]"

func jumpTarget(id string, jump bool) string {
	if jump {
		return jumpBackPrefix + id
	}
	return id
}

// Canvas links use plain IDs. Restore the edge directive only at the Pipeline boundary.
func (n WorkflowNode) pipelineNext() []string {
	links := n.nextNodes()
	for i, id := range links {
		links[i] = jumpTarget(id, slices.Contains(n.JumpBack, id))
	}
	return links
}

func (n WorkflowNode) nextNodes() []string {
	if n.Next == "" && len(n.NextBranches) == 0 {
		return nil
	}
	return append([]string{n.Next}, n.NextBranches...)
}

func (n *WorkflowNode) setNext(next []string) {
	n.Next, n.NextBranches = "", nil
	if len(next) > 0 {
		n.Next = next[0]
	}
	if len(next) > 1 {
		n.NextBranches = slices.Clone(next[1:])
	}
}

func (n WorkflowNode) outgoing() []string {
	links := append(n.nextNodes(), n.OnError)
	if n.Policy.isSwitch() {
		for _, c := range n.Policy.Cases {
			links = append(links, c.Target)
		}
	}
	if n.Policy != nil && n.Policy.OnMiss != "" {
		links = append(links, n.Policy.OnMiss)
	}
	if n.Loop != nil {
		links = append(links, n.Loop.Body)
	}
	return links
}

// Traversal is over the acyclic authoring graph. Returns are separate edges.
func loopBody(entry string, nodes map[string]WorkflowNode) []string {
	var ordered []string
	seen := map[string]bool{}
	var visit func(string)
	visit = func(id string) {
		if id == "" || seen[id] {
			return
		}
		seen[id] = true
		ordered = append(ordered, id)
		step := nodes[id]
		step.Loop = nil // Child bodies belong to their own loop.
		for _, to := range step.outgoing() {
			visit(to)
		}
	}
	visit(entry)
	return ordered
}

func validateWorkflowLoops(graph Workflow, nodes map[string]WorkflowNode, incomplete bool) error {
	owners := map[string]string{}
	for _, node := range graph.Nodes {
		loop := node.Loop
		if loop == nil {
			continue
		}
		invalid := func(message string) error { return badRequest(fmt.Sprintf("循环「%s」：%s", node.ID, message)) }
		if node.Action != "DoNothing" || node.Recognition != "DirectHit" || len(node.NextBranches) != 0 || node.ReturnTo != "" || len(node.Coordinates) != 0 {
			return invalid("循环节点只接受一个完成出口和一个异常出口")
		}
		for _, role := range loopRoles {
			if _, exists := nodes[loopHelper(node.ID, role)]; exists {
				return invalid("存在同名的内部节点")
			}
		}
		if loop.Limit != nil && (*loop.Limit < 1 || *loop.Limit > 100000) {
			return invalid("次数须在 1 至 100000 之间")
		}
		switch loop.Mode {
		case "count":
			if loop.Condition != nil || loop.Region != nil || loop.Swipe != "" || loop.Compare != "" || !incomplete && loop.Limit == nil {
				return invalid("固定次数模式须填写次数")
			}
		case "recognition":
			if loop.Region != nil || loop.Swipe != "" || loop.Compare != "match" && loop.Compare != "miss" ||
				!incomplete && (loop.Condition == nil || loop.Condition.Recognition == "DirectHit") {
				return invalid("请选择有效的退出识别条件")
			}
		case "screen":
			if loop.Condition != nil || loop.Compare != "" || !incomplete && (loop.Region == nil || loop.Swipe == "") {
				return invalid("请选择滑动节点和列表截图区域")
			}
			if loop.Region != nil {
				if loop.Region.Mode != "screen" || validateRelativePositions(WorkflowNode{
					Coordinates: map[string]RelativePosition{"roi": *loop.Region},
				}) != nil {
					return invalid("列表区域须使用屏幕百分比")
				}
			}
		default:
			return invalid("循环模式无效")
		}
		if incomplete {
			continue
		}
		if loop.Body == "" {
			return invalid("请连接循环体")
		}
		body := loopBody(loop.Body, nodes)
		members := map[string]bool{}
		for _, id := range body {
			members[id] = true
			step := nodes[id]
			if id == node.ID || owners[id] != "" {
				return invalid("循环体不能引用自身或共用节点「" + id + "」")
			}
			owners[id] = node.ID
			if step.Action == "StopTask" || step.ReturnTo != "" && step.ReturnTo != node.ID ||
				!step.Policy.isSwitch() && len(step.nextNodes()) == 0 && step.ReturnTo != node.ID {
				return invalid("节点「" + id + "」的正常路径须返回本轮结束")
			}
		}
		if loop.Mode == "screen" {
			if swipe := nodes[loop.Swipe]; !members[loop.Swipe] || swipe.Action != "Swipe" && swipe.Action != "MultiSwipe" {
				return invalid("画面判定须选择循环体内的滑动节点")
			}
			for _, id := range loopBodyExcept(loop.Body, loop.Swipe, nodes) {
				if nodes[id].ReturnTo == node.ID && !nodes[id].BreakLoop {
					return invalid("每条正常路径都须经过选定的滑动节点")
				}
			}
		}
	}
	for _, node := range graph.Nodes {
		for id, depth := node.ID, 0; owners[id] != ""; id, depth = owners[id], depth+1 {
			if depth >= 5 {
				return badRequest("循环最多嵌套五层")
			}
		}
		if node.BreakLoop && node.ReturnTo == "" {
			return badRequest("跳出循环须选择所属循环")
		}
		if node.ReturnTo != "" && (nodes[node.ReturnTo].Loop == nil || node.ReturnTo == node.ID || !incomplete && owners[node.ID] != node.ReturnTo) {
			return badRequest(fmt.Sprintf("节点「%s」的本轮结束连线未指向所属循环", node.ID))
		}
		for _, target := range node.outgoing() {
			if owner := owners[target]; owner != "" && owner != owners[node.ID] && (owner != node.ID || node.Loop.Body != target || node.Next == target || node.OnError == target) {
				return badRequest(fmt.Sprintf("节点「%s」必须通过循环入口进入节点「%s」", node.ID, target))
			}
		}
	}
	for _, task := range graph.Manifest.Tasks {
		if owners[task.Entry] != "" {
			return badRequest(fmt.Sprintf("任务「%s」入口必须在循环体外", task.Name))
		}
	}
	return nil
}

func loopBodyExcept(entry, excluded string, nodes map[string]WorkflowNode) []string {
	clone := make(map[string]WorkflowNode, len(nodes))
	for id, node := range nodes {
		clone[id] = node
	}
	clone[excluded] = WorkflowNode{}
	return slices.DeleteFunc(loopBody(entry, clone), func(id string) bool { return id == excluded })
}

func buildWorkflowPipeline(graph Workflow, images, models map[string]bool, incomplete bool) (map[string]map[string]any, error) {
	pipeline := make(map[string]map[string]any, len(graph.Nodes))
	nodes := make(map[string]WorkflowNode, len(graph.Nodes))
	defaultsByNode := resolveNodeDefaults(graph)
	for _, node := range graph.Nodes {
		nodes[node.ID] = node
		effective := node
		synthesizedPolicy := false
		if !incomplete {
			effective, synthesizedPolicy = applyNodeDefaults(node, defaultsByNode[node.ID])
		}
		fields, err := buildNodePipeline(effective, images, models, incomplete)
		if err != nil {
			return nil, err
		}
		if synthesizedPolicy {
			if attach, ok := fields["attach"].(map[string]any); ok {
				attach["autohubDefaultPolicy"] = true
			}
		}
		if node.ReturnTo != "" {
			role := "return"
			if node.BreakLoop {
				role = "complete"
			}
			fields["next"] = append(node.pipelineNext(), loopHelper(node.ReturnTo, role))
		}
		pipeline[node.ID] = fields
	}
	parents := map[string]string{}
	for _, n := range graph.Nodes {
		if n.Loop != nil {
			for _, id := range loopBody(n.Loop.Body, nodes) {
				if nodes[id].Loop != nil {
					parents[id] = n.ID
					if _, ok := parents[n.ID]; !ok {
						parents[n.ID] = ""
					}
				}
			}
		}
	}
	direct := func(next string) map[string]any {
		fields := map[string]any{"recognition": "DirectHit", "action": "DoNothing"}
		if next != "" {
			fields["next"] = []string{next}
		}
		return fields
	}
	for _, node := range graph.Nodes {
		if node.Loop == nil {
			continue
		}
		for _, role := range loopRoles {
			if _, exists := nodes[loopHelper(node.ID, role)]; exists {
				return nil, badRequest("循环「" + node.ID + "」存在同名的内部节点")
			}
		}
		loop := *node.Loop
		marker := workflowLoopMarker{WorkflowLoop: loop}
		head := pipeline[node.ID]
		round, back := loopHelper(node.ID, "round"), loopHelper(node.ID, "return")
		complete := loopHelper(node.ID, "complete")
		gate := direct(loop.Body)
		if parent, nested := parents[node.ID]; nested {
			gate["recognition"] = "Custom"
			gate["custom_recognition"] = nestedRecognition
			gate["custom_recognition_param"] = map[string]string{"loop": node.ID, "parent": parent}
		} else if loop.Limit != nil {
			gate["max_hit"] = *loop.Limit
		}
		pipeline[round], pipeline[back] = gate, direct(node.ID)
		pipeline[complete] = direct(node.Next)
		handler := node.OnError
		for parent, depth := parents[node.ID], 0; handler == "" && parent != "" && depth < 5; parent, depth = parents[parent], depth+1 {
			handler = nodes[parent].OnError
		}
		linkError := func(fields map[string]any) {
			if handler != "" {
				fields["on_error"] = []string{handler}
			}
		}
		linkError(pipeline[back])
		linkError(gate)
		if loop.Mode == "recognition" {
			pipeline[back]["post_wait_freezes"] = 350
		}
		var choices []string
		if loop.Mode == "screen" || loop.Mode == "recognition" && loop.Condition != nil {
			check := direct(complete)
			if loop.Mode == "screen" {
				check["recognition"], check["custom_recognition"] = "Custom", loopScreenRecognition
				check["custom_recognition_param"] = map[string]string{"loop": node.ID}
			} else {
				spec := *loop.Condition
				spec.ID, spec.Action, spec.Inverse = loopHelper(node.ID, "condition"), "DoNothing", loop.Compare == "miss"
				if spec.ROIReference != "" || len(spec.Coordinates) != 0 {
					return nil, badRequest("循环「" + node.ID + "」的退出条件须使用固定识别区域")
				}
				fields, err := recognitionFields(spec, images, models, 0, incomplete)
				if err != nil {
					return nil, badRequest("循环「" + node.ID + "」：" + err.Error())
				}
				for key, value := range fields {
					check[key] = value
				}
			}
			id := loopHelper(node.ID, "condition")
			pipeline[id] = check
			choices = append(choices, id)
		}
		choices = append(choices, round)
		if loop.Limit != nil {
			id := loopHelper(node.ID, "limit")
			pipeline[id] = direct(complete)
			choices = append(choices, id)
		}
		if node.OnError != "" {
			pending := loopBody(loop.Body, nodes)
			seen := map[string]bool{}
			for len(pending) > 0 {
				id := pending[0]
				pending = pending[1:]
				if seen[id] {
					continue
				}
				seen[id] = true
				if fields := pipeline[id]; fields != nil && nodes[id].OnError == "" {
					if child := nodes[id].Loop; child != nil {
						pending = append(pending, loopBody(child.Body, nodes)...)
					}
					marker.Inherited = append(marker.Inherited, id)
					linkError(fields)
				}
			}
		}
		head["next"] = choices
		head["attach"] = map[string]any{"autohubLoop": marker}
	}
	return pipeline, nil
}

// Remove the generated nodes, retaining the native order of user-authored edges.
// The original nodes remain available to verify that imported helpers match the editor.
type loopExit struct {
	owner string
	stop  bool
}

func collapseWorkflowLoops(raw map[string]json.RawMessage) (map[string]json.RawMessage, map[string]WorkflowLoop, map[string]loopExit, error) {
	fields := make(map[string]json.RawMessage, len(raw))
	loops := map[string]WorkflowLoop{}
	returns := map[string]loopExit{}
	helperOwners := map[string]string{}
	for _, id := range sortedWorkflowKeys(raw) {
		node, err := workflowObject(raw[id])
		if err != nil {
			return nil, nil, nil, fmt.Errorf("节点「%s」：%w", id, err)
		}
		fields[id] = raw[id]
		if node["attach"] == nil {
			continue
		}
		attach, _ := workflowObject(node["attach"])
		if attach["autohubLoop"] == nil {
			continue
		}
		var marker workflowLoopMarker
		markerFields, markerErr := workflowObject(attach["autohubLoop"])
		if err := workflowFields(attach, "autohubLoop"); err != nil || markerErr != nil ||
			workflowFields(markerFields, "mode", "limit", "body", "condition", "compare", "swipe", "region", "inherited") != nil ||
			json.Unmarshal(attach["autohubLoop"], &marker) != nil {
			return nil, nil, nil, fmt.Errorf("循环「%s」的标记格式无效", id)
		}
		loops[id] = marker.WorkflowLoop
		delete(node, "attach")
		delete(node, "next")
		for _, role := range loopRoles {
			helper := loopHelper(id, role)
			helperOwners[helper] = id
			if role == "complete" {
				if candidate, _ := workflowObject(raw[helper]); candidate["next"] != nil {
					node["next"] = candidate["next"]
				}
			}
		}
		fields[id] = json.RawMessage(encoded(node))
	}
	for helper := range helperOwners {
		delete(fields, helper)
	}
	loopIDs := make([]string, 0, len(loops))
	for id := range loops {
		loopIDs = append(loopIDs, id)
	}
	sort.Strings(loopIDs)
	for _, id := range loopIDs {
		node, _ := workflowObject(raw[id])
		attach, _ := workflowObject(node["attach"])
		var marker workflowLoopMarker
		_ = json.Unmarshal(attach["autohubLoop"], &marker)
		for _, member := range marker.Inherited {
			step, err := workflowObject(fields[member])
			if err != nil || !sameWorkflowJSON(node["on_error"], step["on_error"]) {
				return nil, nil, nil, fmt.Errorf("循环「%s」的节点「%s」异常出口与生成内容不一致", id, member)
			}
			delete(step, "on_error")
			fields[member] = json.RawMessage(encoded(step))
		}
	}
	for id, data := range fields {
		node, _ := workflowObject(data)
		var next []string
		if json.Unmarshal(node["next"], &next) == nil && len(next) != 0 {
			last := next[len(next)-1]
			if owner := helperOwners[last]; owner != "" && (last == loopHelper(owner, "return") || last == loopHelper(owner, "complete")) {
				returns[id] = loopExit{owner, last == loopHelper(owner, "complete")}
				node["next"] = json.RawMessage(encoded(next[:len(next)-1]))
				fields[id] = json.RawMessage(encoded(node))
			}
		}
	}
	return fields, loops, returns, nil
}

func verifyWorkflowLoopHelpers(graph Workflow, raw map[string]json.RawMessage, previous *Workflow) error {
	compiled, err := buildWorkflowPipeline(graph, nil, nil, true)
	if err != nil {
		return err
	}
	var prior map[string]map[string]any
	if previous != nil {
		prior, _ = buildWorkflowPipeline(*previous, nil, nil, true)
	}
	for _, node := range graph.Nodes {
		if node.Loop == nil {
			continue
		}
		ids := []string{node.ID}
		for _, role := range loopRoles {
			ids = append(ids, loopHelper(node.ID, role))
		}
		// In the editor, changing the loop settings regenerates its helpers.
		// Archives must already contain the generated form.
		preserved := prior[node.ID] != nil
		if preserved {
			for _, id := range ids {
				old, exists := prior[id]
				actual := raw[id]
				if id == node.ID {
					oldHead, _ := workflowObject(encoded(old))
					newHead, _ := workflowObject(actual)
					delete(oldHead, "attach")
					delete(newHead, "attach")
					preserved = sameWorkflowJSON(encoded(oldHead), encoded(newHead))
				} else {
					preserved = exists == (actual != nil) && (!exists || sameWorkflowJSON(encoded(old), actual))
				}
				if !preserved {
					break
				}
			}
		}
		if preserved {
			continue
		}
		for _, id := range ids {
			expected, exists := compiled[id]
			actual := raw[id]
			if exists != (actual != nil) || exists && !sameWorkflowJSON(encoded(expected), actual) {
				return fmt.Errorf("循环「%s」的生成节点「%s」与循环配置不一致", node.ID, id)
			}
		}
	}
	return nil
}
