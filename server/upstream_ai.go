package main

import (
	"context"
	"fmt"
	"strings"

	"github.com/gin-gonic/gin"
)

func (e *agentExecutor) upstreamTool(ctx context.Context, c aiToolCall) aiToolOutput {
	w := e.cb.Workspace
	if w == nil || w.srv == nil || w.db == nil || w.revision <= 0 || w.plugin == "" || w.plugin != e.graph.Manifest.ID {
		return toolAnswer("", badRequest("请先打开已保存的插件草稿"))
	}
	db := w.db.WithContext(ctx)
	if c.Op == "status" {
		info, err := upstreamInfo(db, w.plugin)
		return toolAnswer(string(encoded(info)), err)
	}
	readOnly := e.readOnlyMode || !w.allowUpstreamWrite
	if c.Op != "check" && readOnly {
		return toolAnswer("", badRequest("只读或未开启自动应用，请保存后在完整画布编辑模式操作"))
	}
	if e.mutated {
		return toolAnswer("", badRequest("当前轮已编辑画布，请先保存再同步"))
	}
	in := upstreamRequest{Revision: w.revision, Op: c.Op, URL: c.GithubURL, Ref: c.Ref, Format: c.SourceFormat, Auto: c.SourceAuto, Token: c.PreviewToken, Choices: c.SourceChoices, previewOnly: readOnly}
	if in.Format == "" {
		in.Format = "mfw"
	}
	if j := jobFrom(ctx); j != nil && c.Op == "apply" {
		commit, err := w.srv.prepareUpstream(ctx, w.plugin, in)
		if err != nil {
			return toolAnswer("", err)
		}
		base := fingerprint(encoded(e.graph))
		j.prepared = func(ctx context.Context, live *agentExecutor) aiToolOutput {
			current := live.cb.Workspace
			if !current.allowUpstreamWrite || live.readOnlyMode || live.mutated || current.revision != in.Revision || base != fingerprint(encoded(live.graph)) {
				return toolAnswer("", badRequest("同步期间画布或权限已变更，请重新检查"))
			}
			if _, err := commit(ctx); err != nil {
				return toolAnswer("", err)
			}
			return live.reloadUpstream(ctx)
		}
		return toolAnswer("下载完成，等待校验草稿", nil)
	}
	var result gin.H
	var err error
	switch c.Op {
	case "rollback":
		_, err = restoreWorkflowDraft(db, w.plugin, w.revision, c.SnapshotRevision, true)
	case "check", "bind", "unbind", "schedule", "apply":
		result, err = w.srv.runUpstream(ctx, w.plugin, in)
	default:
		return toolAnswer("", badRequest("未知上游操作"))
	}
	if err != nil {
		return toolAnswer("", err)
	}
	if c.Op == "check" {
		changes := result["changes"].([]sourceChange)
		query := strings.ToLower(strings.TrimSpace(c.Query))
		var matches []sourceChange
		for _, v := range changes {
			if strings.Contains(strings.ToLower(v.Key+" "+v.Kind+" "+v.Name), query) {
				matches = append(matches, v)
			}
		}
		start := max(0, min(c.SourceOffset, len(matches)))
		end := min(start+3, len(matches))
		payload := gin.H{"previewToken": result["token"], "latest": result["latest"], "total": len(changes), "matched": len(matches), "changes": matches[start:end], "nextOffset": end}
		return aiToolOutput{OK: true, Summary: fmt.Sprintf("上游共 %d 项变更，筛选命中 %d 项", len(changes), len(matches)), TextForLLM: string(encoded(payload))}
	}
	if c.Op != "apply" && c.Op != "rollback" {
		return toolAnswer("上游配置已更新", nil)
	}
	return e.reloadUpstream(ctx)
}
func (e *agentExecutor) reloadUpstream(ctx context.Context) aiToolOutput {
	w := e.cb.Workspace
	db := w.db.WithContext(ctx)
	var d WorkflowDraft
	if err := db.First(&d, "plugin_id=? AND revision=?", w.plugin, w.revision+1).Error; err != nil {
		return toolAnswer("", badRequest("操作已提交，草稿已变动，请刷新"))
	}
	view, err := viewWorkflow(db, d)
	if err != nil {
		return toolAnswer("", err)
	}
	e.upstreamSynced = true
	w.revision = d.Revision
	e.graph = view.Workflow
	e.images = view.Images
	e.models = view.Models
	if w.emit != nil {
		w.emit("upstream_synced", view)
	}
	return toolAnswer(fmt.Sprintf("草稿已更新至修订 %d，快照 %d 可恢复，未发布。", d.Revision, d.Revision-1), nil)
}
