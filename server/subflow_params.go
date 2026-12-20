package main

import (
	"crypto/sha256"
	"fmt"
	"regexp"
	"sort"
	"strings"
)

var parameterHead = regexp.MustCompile(`\{\{\s*[A-Za-z_][A-Za-z0-9_]*`)

type localParams map[string]string

func (p localParams) name(name string) string {
	if v, ok := p[strings.TrimSpace(name)]; ok {
		return v
	}
	return name
}

func (p localParams) template(value string) string {
	return parameterHead.ReplaceAllStringFunc(value, func(head string) string {
		key := strings.TrimSpace(head[2:])
		return head[:len(head)-len(key)] + p.name(key)
	})
}

// Apply only to runtime expressions and variable destinations. Never rewrite
// graph identifiers, literal regex patterns or recognition templates.
func (p localParams) bind(n *WorkflowNode) {
	if len(p) == 0 {
		return
	}
	n.SaveAs = p.name(n.SaveAs)
	n.InputText = p.template(n.InputText)
	if v := n.Variable; v != nil {
		v.Name = p.name(v.Name)
		v.Value = p.template(v.Value)
	}
	if h := n.HTTP; h != nil {
		h.SaveAs = p.name(h.SaveAs)
		h.URL = p.template(h.URL)
		h.Body = p.template(h.Body)
		for k, v := range h.Headers {
			h.Headers[k] = p.template(v)
		}
	}
	if w := n.WebView; w != nil {
		w.SaveAs = p.name(w.SaveAs)
		w.Text = p.template(w.Text)
		w.Selector = p.template(w.Selector)
		w.JS = p.template(w.JS)
		w.PackageName = p.template(w.PackageName)
	}
	if i := n.Intervention; i != nil {
		i.SaveAs = p.name(i.SaveAs)
		i.Prompt = p.template(i.Prompt)
	}
	if n.AI != nil {
		n.AI.Prompt = p.template(n.AI.Prompt)
	}
	if n.Policy != nil {
		for i, c := range n.Policy.Cases {
			n.Policy.Cases[i].Value = p.template(c.Value)
		}
	}
}

func (c *WorkflowSubflowCall) params(path string) localParams {
	p := localParams{}
	if c.LocalInputs {
		for name := range c.Inputs {
			sum := sha256.Sum256([]byte(path + "\x00" + name))
			p[name] = fmt.Sprintf("_local_%x", sum[:10])
		}
	}
	return p
}

func (c *WorkflowSubflowCall) exportNodes(prefix string, p localParams, next, onError string) []WorkflowNode {
	keys := make([]string, 0, len(c.Outputs))
	for key := range c.Outputs {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	out := make([]WorkflowNode, len(keys))
	for i := len(keys) - 1; i >= 0; i-- {
		key := keys[i]
		id := fmt.Sprintf("%s__out_%d", prefix, i)
		out[i] = WorkflowNode{ID: id, Recognition: "DirectHit", Action: "SetVariable", Variable: &WorkflowVariable{Name: c.Outputs[key], Value: "{{" + p.name(key) + "}}", Op: "set"}, Next: next, OnError: onError}
		next = id
	}
	return out
}
