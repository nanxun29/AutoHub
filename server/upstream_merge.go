package main

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"maps"
	"reflect"
	"slices"
	"strings"
)

// An upstream snapshot contains the source graph and asset digests, never binary payloads.
type sourceParts map[string]any
type sourceChange struct {
	Key      string `json:"key"`
	Name     string `json:"name"`
	Kind     string `json:"kind"`
	Local    string `json:"local"`
	Incoming string `json:"incoming"`
}

func fingerprint(v []byte) string { return fmt.Sprintf("%x", sha256.Sum256(v)) }
func sourceObject(v any) map[string]any {
	var o map[string]any
	if err := json.Unmarshal(encoded(v), &o); err != nil {
		panic(err)
	}
	return o
}
func splitSource(g Workflow, a workflowAssets) sourceParts {
	p := sourceParts{}
	for _, t := range g.Manifest.Tasks {
		p["task/"+t.ID] = sourceObject(t)
	}
	for _, n := range g.Nodes {
		p["node/"+n.ID] = sourceObject(n)
	}
	for _, f := range g.Subflows {
		for _, n := range f.Nodes {
			p["step/"+f.ID+"/"+n.ID] = sourceObject(n)
		}
		f.Nodes = nil
		f.Viewport = nil
		p["flow/"+f.ID] = sourceObject(f)
	}
	for k, v := range g.AgentFiles {
		p["agent/"+k] = v
	}
	for _, v := range a.Images {
		p["image/"+v.Name] = fingerprint(v.Content)
	}
	for _, v := range a.Models {
		p["model/"+v.Kind+"/"+v.Name] = fingerprint(v.Content)
	}
	// Keep the local plugin identity, release version and canvas viewport independent.
	g.Nodes = nil
	g.Subflows = nil
	g.Manifest.Tasks = nil
	g.Viewport = nil
	g.AgentFiles = nil
	meta := sourceObject(g)
	delete(meta, "nodes")
	manifest := meta["manifest"].(map[string]any)
	for _, k := range []string{"id", "version", "name", "description", "tasks"} {
		delete(manifest, k)
	}
	for k, v := range manifest {
		p["config/"+k] = v
	}
	delete(meta, "manifest")
	for k, v := range meta {
		p["workflow/"+k] = v
	}
	return p
}

func sourceText(v any) string {
	if v == nil {
		return "无"
	}
	if str, ok := v.(string); ok {
		return shortText(str, 1000)
	}
	b, _ := json.MarshalIndent(v, "", "  ")
	return shortText(string(b), 1200)
}

// Preserve independent edits to different fields of a node. Arrays (including
// ordered branches) are atomic. No partial edits of a conflicting item.
func mergeSource(base, local, remote sourceParts, choices map[string]string) (sourceParts, sourceParts, []sourceChange) {
	out, next := maps.Clone(local), maps.Clone(base)
	if next == nil {
		next = sourceParts{}
	}
	keys := maps.Clone(remote)
	maps.Copy(keys, base)
	changes := []sourceChange{}
	for _, k := range slices.Sorted(maps.Keys(keys)) {
		b, l, r := base[k], local[k], remote[k]
		if reflect.DeepEqual(b, r) {
			continue
		}
		candidate := r
		conflict := !reflect.DeepEqual(b, l) && !reflect.DeepEqual(l, r)
		bm, bok := b.(map[string]any)
		lm, lok := l.(map[string]any)
		rm, rok := r.(map[string]any)
		isNode := strings.HasPrefix(k, "step/") || strings.HasPrefix(k, "node/")
		if !bok && lok && rok && isNode {
			// The first manual preview has no common ancestor. Keep the local layout
			// even when the user explicitly chooses upstream node parameters.
			merged := maps.Clone(rm)
			for _, field := range []string{"x", "y"} {
				if value, ok := lm[field]; ok {
					merged[field] = value
				} else {
					delete(merged, field)
				}
			}
			candidate = merged
		}
		if bok && lok && rok {
			merged := maps.Clone(lm)
			fields := maps.Clone(bm)
			maps.Copy(fields, rm)
			conflict = false
			for key := range fields {
				if (isNode && (key == "x" || key == "y")) || reflect.DeepEqual(bm[key], rm[key]) {
					continue
				}
				if !reflect.DeepEqual(lm[key], bm[key]) && !reflect.DeepEqual(lm[key], rm[key]) {
					conflict = true
				}
				if val, ok := rm[key]; ok {
					merged[key] = val
				} else {
					delete(merged, key)
				}
			}
			candidate = merged
		}
		if !reflect.DeepEqual(candidate, l) {
			kind := "修改"
			switch {
			case conflict:
				kind = "冲突"
			case r == nil:
				kind = "删除"
			case l == nil:
				kind = "新增"
			}
			name := k
			for _, m := range []map[string]any{rm, lm, bm} {
				if s, _ := m["label"].(string); s != "" {
					name = s
					break
				}
				if s, _ := m["name"].(string); s != "" {
					name = s
					break
				}
			}
			changes = append(changes, sourceChange{k, name, kind, sourceText(l), sourceText(candidate)})
			switch choices[k] {
			case "local": // Acknowledge upstream while keeping this local edit.
			case "remote":
				if candidate == nil {
					delete(out, k)
				} else {
					out[k] = candidate
				}
			default:
				continue // deferred items retain their previous common ancestor
			}
		}
		if r == nil {
			delete(next, k)
		} else {
			next[k] = r
		}
	}
	return out, next, changes
}

func joinSource(local, remote Workflow, parts sourceParts, have, incoming workflowAssets) (Workflow, workflowAssets, error) {
	g := Workflow{Manifest: Manifest{ID: local.Manifest.ID, Version: local.Manifest.Version, Name: local.Manifest.Name, Description: local.Manifest.Description}, Viewport: local.Viewport}
	meta, manifest := map[string]any{}, map[string]any{}
	for k, v := range parts {
		kind, id, _ := strings.Cut(k, "/")
		switch kind {
		case "config":
			manifest[id] = v
		case "workflow":
			meta[id] = v
		case "agent":
			if g.AgentFiles == nil {
				g.AgentFiles = map[string]string{}
			}
			g.AgentFiles[id] = v.(string)
		}
	}
	meta["manifest"] = manifest
	if err := json.Unmarshal(encoded(meta), &g); err != nil {
		return g, workflowAssets{}, err
	}
	seen := map[string]bool{}
	take := func(key string, dst any) bool {
		if seen[key] || parts[key] == nil {
			return false
		}
		seen[key] = true
		return json.Unmarshal(encoded(parts[key]), dst) == nil
	}
	for _, graph := range []Workflow{local, remote} {
		for _, t := range graph.Manifest.Tasks {
			var v Action
			if take("task/"+t.ID, &v) {
				g.Manifest.Tasks = append(g.Manifest.Tasks, v)
			}
		}
		for _, n := range graph.Nodes {
			var v WorkflowNode
			if take("node/"+n.ID, &v) {
				g.Nodes = append(g.Nodes, v)
			}
		}
		for _, f := range graph.Subflows {
			var v WorkflowSubflow
			if take("flow/"+f.ID, &v) {
				v.Viewport = f.Viewport
				g.Subflows = append(g.Subflows, v)
			}
		}
	}
	flows := map[string]*WorkflowSubflow{}
	for i := range g.Subflows {
		flows[g.Subflows[i].ID] = &g.Subflows[i]
	}
	for _, graph := range []Workflow{local, remote} {
		for _, f := range graph.Subflows {
			for _, n := range f.Nodes {
				var v WorkflowNode
				if take("step/"+f.ID+"/"+n.ID, &v) {
					flow := flows[f.ID]
					if flow == nil {
						return g, workflowAssets{}, badRequest("请同时选择子流程及其节点，或保留本地子流程：" + f.Name)
					}
					flow.Nodes = append(flow.Nodes, v)
				}
			}
		}
	}
	assets := workflowAssets{}
	for _, set := range []workflowAssets{have, incoming} {
		for _, v := range set.Images {
			key := "image/" + v.Name
			if !seen[key] && parts[key] == fingerprint(v.Content) {
				assets.Images = append(assets.Images, v)
				seen[key] = true
			}
		}
		for _, v := range set.Models {
			key := "model/" + v.Kind + "/" + v.Name
			if !seen[key] && parts[key] == fingerprint(v.Content) {
				assets.Models = append(assets.Models, v)
				seen[key] = true
			}
		}
	}
	return g, assets, nil
}

// MFW n_1, n_2… depend on traversal order. Match by original Pipeline name
// before diffing, so a new first branch cannot replace every subsequent node.
func alignSource(g *Workflow, base sourceParts, local Workflow) {
	for i := range g.Subflows {
		f := &g.Subflows[i]
		prefix := "step/" + f.ID + "/"
		labels := map[string]string{}
		used := map[string]bool{}
		for key, val := range base {
			if id, ok := strings.CutPrefix(key, prefix); ok {
				used[id] = true
				if o, ok := val.(map[string]any); ok {
					if name, _ := o["label"].(string); name != "" {
						labels[name] = id
					}
				}
			}
		}
		for _, old := range local.Subflows {
			if old.ID == f.ID {
				for _, n := range old.Nodes {
					used[n.ID] = true
					if base[prefix+n.ID] == nil && labels[n.Label] == "" && n.Label != "" {
						labels[n.Label] = n.ID
					}
				}
			}
		}
		ids := map[string]string{}
		for _, n := range f.Nodes {
			id := labels[n.Label]
			if id == "" {
				id = n.ID
				if used[id] {
					id = "src_" + fingerprint([]byte(n.Label))[:16]
				}
			}
			used[id] = true
			ids[n.ID] = id
		}
		remap := func(id string) string {
			if v := ids[id]; v != "" {
				return v
			}
			return id
		}
		f.Entry = remap(f.Entry)
		for j, n := range f.Nodes {
			f.Nodes[j] = rewriteNodeIDs(n, remap)
		}
	}
}
