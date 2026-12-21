package main

import "bytes"

type editTarget struct {
	ID    string `json:"id"`
	Scope string `json:"scope"`
}

// Compare complete graph structure after masking only the explicitly editable nodes.
func withinEditScope(before, after Workflow, targets []editTarget) bool {
	if len(targets) == 0 {
		return true
	}
	if len(targets) > 100 {
		return false
	}
	allowed := map[editTarget]bool{}
	for _, target := range targets {
		if target.ID == "" {
			return false
		}
		allowed[target] = true
	}
	mask := func(w Workflow) ([]byte, bool) {
		copy := cloneWorkflow(w)
		found := map[editTarget]bool{}
		replace := func(scope string, nodes []WorkflowNode) bool {
			for i, n := range nodes {
				key := editTarget{ID: n.ID, Scope: scope}
				if !allowed[key] {
					continue
				}
				if found[key] {
					return false
				}
				found[key] = true
				nodes[i] = WorkflowNode{ID: n.ID}
			}
			return true
		}
		if !replace("", copy.Nodes) {
			return nil, false
		}
		for _, sf := range copy.Subflows {
			if !replace(sf.ID, sf.Nodes) {
				return nil, false
			}
		}
		return encoded(copy), len(found) == len(allowed)
	}
	a, ok := mask(before)
	if !ok {
		return false
	}
	b, ok := mask(after)
	return ok && bytes.Equal(a, b)
}
