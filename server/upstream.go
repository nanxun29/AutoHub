package main

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

const upstreamSchema = `
CREATE TABLE plugin_upstreams(
 plugin_id text PRIMARY KEY REFERENCES plugins(id) ON DELETE CASCADE,
 state jsonb NOT NULL, pending boolean NOT NULL DEFAULT false
);
CREATE TABLE upstream_records(
 plugin_id text, revision bigint, state jsonb NOT NULL, label text NOT NULL,
 PRIMARY KEY(plugin_id,revision),
 FOREIGN KEY(plugin_id,revision) REFERENCES workflow_history(plugin_id,revision) ON DELETE CASCADE
);`

type upstreamState struct {
	URL     string                  `json:"url"`
	Ref     string                  `json:"ref"`
	Format  string                  `json:"format"`
	SHA     string                  `json:"sha"`
	Latest  string                  `json:"latest"`
	Auto    bool                    `json:"auto"`
	Partial bool                    `json:"partial"`
	Checked string                  `json:"checked"`
	Imports []mfwImportDraftRequest `json:"imports,omitempty"`
	Base    sourceParts             `json:"base,omitempty"`
}

func readUpstream(db *gorm.DB, id string) (st upstreamState, err error) {
	var row struct{ State JSON }
	if err = db.Raw("SELECT state FROM plugin_upstreams WHERE plugin_id=?", id).Scan(&row).Error; err == nil && len(row.State) > 0 {
		err = json.Unmarshal(row.State, &st)
	}
	return
}
func saveUpstream(tx *gorm.DB, id string, st upstreamState) error {
	if st.URL == "" {
		return tx.Exec("DELETE FROM plugin_upstreams WHERE plugin_id=?", id).Error
	}
	return tx.Exec("INSERT INTO plugin_upstreams(plugin_id,state,pending) VALUES(?,?::jsonb,?) ON CONFLICT(plugin_id) DO UPDATE SET state=excluded.state,pending=excluded.pending", id, string(encoded(st)), st.Partial || st.Latest != st.SHA).Error
}
func recordUpstream(tx *gorm.DB, d WorkflowDraft, st upstreamState, label string) error {
	return tx.Exec("INSERT INTO upstream_records(plugin_id,revision,state,label) VALUES(?,?,?::jsonb,?)", d.PluginID, d.Revision, string(encoded(st)), label).Error
}
func undoUpstream(tx *gorm.DB, d WorkflowDraft, target int64) error {
	var row struct{ State JSON }
	if err := tx.Table("upstream_records").Where("plugin_id=? AND revision=?", d.PluginID, target).Take(&row).Error; err != nil {
		return err
	}
	var prior upstreamState
	if err := json.Unmarshal(row.State, &prior); err != nil {
		return err
	}
	st, err := readUpstream(tx, d.PluginID)
	if err != nil {
		return err
	}
	if err = recordUpstream(tx, d, st, "回滚前"); err != nil {
		return err
	}
	return saveUpstream(tx, d.PluginID, prior)
}
func zipCommit(data []byte) string {
	if z, e := zip.NewReader(bytes.NewReader(data), int64(len(data))); e == nil && len(z.Comment) == 40 {
		return z.Comment
	}
	return fingerprint(data)
}
func (st upstreamState) material(id string, data []byte, proj *mfwProject) (Workflow, workflowAssets, error) {
	g := Workflow{Manifest: Manifest{ID: id, Name: id, Version: "1.0.0"}}
	a := workflowAssets{}
	if st.Format == "autohub" {
		z, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
		if err != nil {
			return g, a, err
		}
		var buf bytes.Buffer
		w := zip.NewWriter(&buf)
		for _, f := range z.File {
			if f.FileInfo().IsDir() {
				continue
			}
			entry := *f
			_, entry.Name, _ = strings.Cut(f.Name, "/")
			if err = w.Copy(&entry); err != nil {
				return g, a, err
			}
		}
		if err = w.Close(); err != nil {
			return g, a, err
		}
		if _, err = validateArchive(buf.Bytes()); err != nil {
			return g, a, err
		}
		return importWorkflow(buf.Bytes())
	}
	if proj == nil {
		var err error
		proj, err = parseMfwArchive(data)
		if err != nil {
			return g, a, err
		}
	}
	if len(st.Imports) == 0 {
		st.Imports = []mfwImportDraftRequest{{}}
	}
	seen := map[string]bool{}
	for _, req := range st.Imports {
		res := importMfwTasksIntoWorkflow(proj, &g, req)
		for _, v := range res.WorkflowImages {
			if !seen[v.Name] {
				seen[v.Name] = true
				a.Images = append(a.Images, v)
			}
		}
	}
	if len(g.Manifest.Tasks) == 0 {
		return g, a, badRequest("上游未匹配到可导入的任务，请检查绑定范围")
	}
	return g, a, nil
}

func (w *assistWorkspace) trackImport(ctx context.Context, c *mfwCachedSource, req mfwImportDraftRequest) error {
	if w == nil || w.db == nil || w.plugin == "" || strings.HasPrefix(w.plugin, "_") || c.GithubURL == "" {
		return nil
	}
	sha := zipCommit(c.ZipBytes)
	return w.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := lockPlugin(tx, w.plugin); err != nil {
			return err
		}
		st, err := readUpstream(tx, w.plugin)
		if err != nil {
			return err
		}
		if st.URL == "" {
			st = upstreamState{URL: c.GithubURL, Ref: c.Ref, Format: "mfw", SHA: sha, Latest: sha}
		} else if st.URL != c.GithubURL || st.Ref != c.Ref || st.SHA != sha || st.Partial || st.Format != "mfw" || len(st.Imports) == 0 {
			return nil
		}
		req.ImportToken = ""
		for _, existing := range st.Imports {
			if bytes.Equal(encoded(req), encoded(existing)) {
				return nil
			}
		}
		st.Imports = append(st.Imports, req)
		g, a, err := st.material(w.plugin, nil, c.Parsed)
		if err != nil {
			return err
		}
		alignSource(&g, st.Base, Workflow{})
		st.Base = splitSource(g, a)
		return saveUpstream(tx, w.plugin, st)
	})
}

func (s *server) getUpstream(c *gin.Context) {
	info, err := upstreamInfo(s.db.WithContext(c.Request.Context()), c.Param("id"))
	if !report(c, err) {
		c.JSON(200, info)
	}
}
func upstreamInfo(db *gorm.DB, id string) (gin.H, error) {
	st, err := readUpstream(db, id)
	if err != nil {
		return nil, err
	}
	st.Base = nil
	st.Imports = nil
	var rev int64
	if err = db.Raw("SELECT revision FROM workflow_drafts WHERE plugin_id=?", id).Scan(&rev).Error; err != nil {
		return nil, err
	}
	rows := []struct {
		Revision int64     `json:"revision"`
		Label    string    `json:"label"`
		At       time.Time `json:"at"`
	}{}
	if err = db.Raw("SELECT revision,label,archived_at AS at FROM upstream_records JOIN workflow_history USING(plugin_id,revision) WHERE plugin_id=? ORDER BY revision DESC LIMIT 30", id).Scan(&rows).Error; err != nil {
		return nil, err
	}
	return gin.H{"source": st, "revision": rev, "history": rows}, nil
}

func replaceDraft(tx *gorm.DB, d WorkflowDraft, st upstreamState, label string, g Workflow, a workflowAssets) error {
	if g.Manifest.ID != d.PluginID {
		return badRequest("插件 ID 不一致")
	}
	if _, err := compileWorkflow(g, a.Images, a.Models...); err != nil {
		return badRequest("合并校验失败：" + err.Error())
	}
	if err := archiveDraft(tx, d, true); err != nil {
		return err
	}
	if err := recordUpstream(tx, d, st, label); err != nil {
		return err
	}
	for _, model := range []any{&WorkflowImage{}, &WorkflowModel{}} {
		if err := tx.Where("plugin_id=?", d.PluginID).Delete(model).Error; err != nil {
			return err
		}
	}
	for i := range a.Images {
		a.Images[i].PluginID = d.PluginID
	}
	for i := range a.Models {
		a.Models[i].PluginID = d.PluginID
	}
	if len(a.Images) > 0 {
		if err := tx.CreateInBatches(a.Images, 8).Error; err != nil {
			return err
		}
	}
	if len(a.Models) > 0 {
		if err := tx.CreateInBatches(a.Models, 8).Error; err != nil {
			return err
		}
	}
	return persistWorkflow(tx, &d, g)
}

type upstreamRequest struct {
	Op, URL, Ref, Format, Token, Version string
	Auto                                 bool
	Revision                             int64
	Choices                              map[string]string
	previewOnly                          bool
}

func (s *server) updateUpstream(c *gin.Context) {
	var in upstreamRequest
	if !bind(c, &in) {
		return
	}
	result, err := s.runUpstream(c.Request.Context(), c.Param("id"), in)
	if !report(c, err) {
		c.JSON(200, result)
	}
}
func (s *server) runUpstream(ctx context.Context, id string, in upstreamRequest) (gin.H, error) {
	commit, err := s.prepareUpstream(ctx, id, in)
	if err != nil {
		return nil, err
	}
	return commit(ctx)
}

// Resolve remote resources outside the transaction. The commit rechecks the
// source, draft revision and preview token under the workflow row lock.
func (s *server) prepareUpstream(ctx context.Context, id string, in upstreamRequest) (func(context.Context) (gin.H, error), error) {
	db := s.db.WithContext(ctx)
	st, err := readUpstream(db, id)
	if err != nil {
		return nil, err
	}
	var remote Workflow
	var incoming workflowAssets
	var latest string
	if in.Op == "check" || in.Op == "apply" {
		owner, repo, ref, e := parseGithubRepoSpec(st.URL, st.Ref)
		if e != nil {
			return nil, badRequest("请先绑定上游仓库")
		}
		download := s.upstreamDownload
		if download == nil {
			download = downloadGithubZip
		}
		data, _, e := download(ctx, owner, repo, ref)
		if e != nil {
			return nil, badRequest(e.Error())
		}
		latest = zipCommit(data)
		remote, incoming, e = st.material(id, data, nil)
		if e != nil {
			return nil, badRequest(e.Error())
		}
	}
	return func(commitCtx context.Context) (gin.H, error) {
		return s.commitUpstream(commitCtx, id, in, st, remote, incoming, latest)
	}, nil
}
func (s *server) commitUpstream(commitCtx context.Context, id string, in upstreamRequest, st upstreamState, remote Workflow, incoming workflowAssets, latest string) (gin.H, error) {
	result := gin.H{}
	err := s.db.WithContext(commitCtx).Transaction(func(tx *gorm.DB) error {
		d, e := lockWorkflow(tx, id, in.Revision)
		if e != nil {
			return e
		}
		current, e := readUpstream(tx, id)
		if e != nil {
			return e
		}
		if !bytes.Equal(encoded(current), encoded(st)) {
			return workflowConflict("来源已变更，请重新检查")
		}
		switch in.Op {
		case "bind":
			if st.URL != "" {
				return badRequest("请先解除现有绑定")
			}
			owner, repo, ref, e := parseGithubRepoSpec(in.URL, in.Ref)
			if e != nil || strings.Trim(owner, ".") == "" || strings.Trim(repo, ".") == "" || len(ref) > 240 {
				return badRequest("请填写有效的 GitHub 地址和分支")
			}
			if ref == "" {
				ref = "main"
			}
			if in.Format != "mfw" && in.Format != "autohub" {
				return badRequest("未知的仓库类型")
			}
			st = upstreamState{URL: "https://github.com/" + owner + "/" + repo, Ref: ref, Format: in.Format, Auto: in.Auto}
		case "unbind":
			st = upstreamState{}
		case "schedule":
			st.Auto = in.Auto
		case "version":
			var v Version
			if e = tx.First(&v, "plugin_id=? AND version=?", id, in.Version).Error; e != nil {
				return e
			}
			g, a, e := importWorkflow(v.Archive)
			if e != nil {
				return e
			}
			return replaceDraft(tx, d, st, "恢复 v"+v.Version+" 前", g, a)
		case "check", "apply":
			var local Workflow
			if e = json.Unmarshal(d.Graph, &local); e != nil {
				return e
			}
			images, e := workflowImages(tx, id, true)
			if e != nil {
				return e
			}
			models, e := workflowModels(tx, id, true)
			if e != nil {
				return e
			}
			have := workflowAssets{Images: images, Models: models}
			if st.Format == "mfw" {
				alignSource(&remote, st.Base, local)
			}
			l, r := splitSource(local, have), splitSource(remote, incoming)
			token := fingerprint(encoded([]any{st.URL, st.Ref, st.Format, st.Base, latest, l, r, d.Revision}))
			out, next, changes := mergeSource(st.Base, l, r, in.Choices)
			result = gin.H{"token": token, "changes": changes, "latest": latest}
			if in.Op == "apply" {
				if token != in.Token {
					return workflowConflict("上游或本地内容已变化，请重新检查")
				}
				selected := 0
				for _, change := range changes {
					if v := in.Choices[change.Key]; v == "local" || v == "remote" {
						selected++
					}
				}
				if selected == 0 {
					return badRequest("请选择要处理的变更")
				}
				g, a, e := joinSource(local, remote, out, have, incoming)
				if e != nil {
					return e
				}
				if e = replaceDraft(tx, d, st, "同步 "+latest[:8]+" 前", g, a); e != nil {
					return e
				}
				st.Base = next
				st.Partial = selected < len(changes)
			} else {
				st.Partial = len(changes) > 0
			}
			if !st.Partial {
				st.Base = next
				st.SHA = latest
			}
			st.Latest = latest
			st.Checked = time.Now().UTC().Format(time.RFC3339)
		default:
			return badRequest("无效操作")
		}
		if in.previewOnly {
			return nil
		}
		return saveUpstream(tx, id, st)
	})
	return result, err
}

// Periodic checks read only the public commit identifier. A user must explicitly
// preview and accept changes before a draft can be modified.
func (s *server) checkSources(ctx context.Context) {
	ticker := time.NewTicker(time.Hour)
	defer ticker.Stop()
	for {
		var rows []struct{ PluginID, URL, Ref string }
		db := s.db.WithContext(ctx)
		if db.Raw(`SELECT plugin_id,state->>'url' AS url,state->>'ref' AS ref FROM plugin_upstreams
   WHERE state->>'auto'='true' AND coalesce(nullif(state->>'checked','')::timestamptz,'epoch')<now()-interval '6 hours'`).Scan(&rows).Error == nil {
			for _, row := range rows {
				if ctx.Err() != nil {
					return
				}
				owner, repo, ref, e := parseGithubRepoSpec(row.URL, row.Ref)
				if e != nil {
					continue
				}
				req, e := http.NewRequestWithContext(ctx, "GET", fmt.Sprintf("https://api.github.com/repos/%s/%s/commits/%s", owner, repo, url.PathEscape(ref)), nil)
				if e != nil {
					continue
				}
				req.Header.Set("Accept", "application/vnd.github.sha")
				resp, e := (&http.Client{Timeout: 15 * time.Second}).Do(req)
				if e != nil {
					continue
				}
				raw, e := io.ReadAll(io.LimitReader(resp.Body, 128))
				sha := strings.TrimSpace(string(raw))
				resp.Body.Close()
				if resp.StatusCode != 200 || e != nil || len(sha) != 40 {
					continue
				}
				db.Exec(`UPDATE plugin_upstreams SET state=state||jsonb_build_object('latest',?::text,'checked',now()),pending=(state->>'sha'<>? OR state->>'partial'='true') WHERE plugin_id=? AND state->>'url'=? AND state->>'ref'=? AND state->>'auto'='true' AND coalesce(nullif(state->>'checked','')::timestamptz,'epoch')<now()-interval '6 hours'`, sha, sha, row.PluginID, row.URL, row.Ref)
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}
