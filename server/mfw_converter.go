package main

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/url"
	"os"
	"path"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

const (
	mfwCacheTTL     = 30 * time.Minute
	mfwMaxDownload  = 256 << 20
	mfwMaxCacheSize = 8
)

type mfwCachedSource struct {
	Token      string
	SourceName string
	GithubURL  string
	Ref        string
	ZipBytes   []byte
	Parsed     *mfwProject
	CreatedAt  time.Time
}

var mfwCache = struct {
	sync.Mutex
	items map[string]*mfwCachedSource
}{items: map[string]*mfwCachedSource{}}

func mfwCachePut(item *mfwCachedSource) {
	mfwCache.Lock()
	defer mfwCache.Unlock()
	now := time.Now()
	for k, v := range mfwCache.items {
		if now.Sub(v.CreatedAt) > mfwCacheTTL {
			delete(mfwCache.items, k)
		}
	}
	if len(mfwCache.items) >= mfwMaxCacheSize {
		var oldestKey string
		var oldestAt time.Time
		for k, v := range mfwCache.items {
			if oldestKey == "" || v.CreatedAt.Before(oldestAt) {
				oldestKey, oldestAt = k, v.CreatedAt
			}
		}
		if oldestKey != "" {
			delete(mfwCache.items, oldestKey)
		}
	}
	mfwCache.items[item.Token] = item
}

func mfwCacheGet(token string) (*mfwCachedSource, bool) {
	mfwCache.Lock()
	defer mfwCache.Unlock()
	item, ok := mfwCache.items[strings.TrimSpace(token)]
	if !ok {
		return nil, false
	}
	if time.Since(item.CreatedAt) > mfwCacheTTL {
		delete(mfwCache.items, token)
		return nil, false
	}
	return item, true
}

type mfwGroupDef struct {
	Name  string `json:"name"`
	Label string `json:"label"`
}

type mfwOptionCase struct {
	Name             string                    `json:"name"`
	Label            string                    `json:"label,omitempty"`
	PipelineOverride map[string]map[string]any `json:"pipeline_override,omitempty"`
}

type mfwOptionDef struct {
	Type        string          `json:"type,omitempty"`
	DefaultCase string          `json:"default_case,omitempty"`
	Cases       []mfwOptionCase `json:"cases,omitempty"`
}

type mfwTaskDef struct {
	Name             string                    `json:"name"`
	Label            string                    `json:"label,omitempty"`
	Entry            string                    `json:"entry"`
	Group            any                       `json:"group,omitempty"`
	DefaultCheck     *bool                     `json:"default_check,omitempty"`
	Option           []string                  `json:"option,omitempty"`
	PipelineOverride map[string]map[string]any `json:"pipeline_override,omitempty"`
}

type mfwTaskSummary struct {
	Name           string   `json:"name"`
	Label          string   `json:"label"`
	Entry          string   `json:"entry"`
	Groups         []string `json:"groups,omitempty"`
	Options        []string `json:"options,omitempty"`
	NodeCount      int      `json:"nodeCount"`
	ImageCount     int      `json:"imageCount"`
	RequiresPython bool     `json:"requiresPython"`
	CustomNames    []string `json:"customNames,omitempty"`
}

type mfwProject struct {
	Name          string
	Description   string
	Version       string
	RootPrefix    string
	AssetsPrefix  string
	ResourcePaths []string
	Groups        []mfwGroupDef
	Tasks         []mfwTaskDef
	TaskSummaries []mfwTaskSummary
	Options       map[string]mfwOptionDef
	PipelineNodes map[string]map[string]any
	Images        map[string][]byte // relative to image/, e.g. "daily/sign.png"
	AgentFiles    map[string]string // relative to agent/, e.g. "main.py"
	AgentEntry    string
}

type mfwInspectResponse struct {
	ImportToken    string                  `json:"importToken"`
	SuggestedID    string                  `json:"suggestedId"`
	Name           string                  `json:"name"`
	Description    string                  `json:"description,omitempty"`
	Version        string                  `json:"version"`
	HasAgent       bool                    `json:"hasAgent"`
	AgentEntry     string                  `json:"agentEntry,omitempty"`
	AgentFileCount int                     `json:"agentFileCount"`
	PipelineCount  int                     `json:"pipelineNodeCount"`
	ImageCount     int                     `json:"imageCount"`
	Groups         []mfwGroupDef           `json:"groups"`
	Tasks          []mfwTaskSummary        `json:"tasks"`
	Options        map[string]mfwOptionDef `json:"options,omitempty"`
}

var githubRepoPathRE = regexp.MustCompile(`^([A-Za-z0-9_.-]+)/([A-Za-z0-9_.-]+?)(?:\.git)?(?:/tree/([^/?#]+))?/?$`)

func parseGithubRepoSpec(raw, explicitRef string) (owner, repo, ref string, err error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return "", "", "", errors.New("请提供 GitHub 仓库地址")
	}
	if strings.HasPrefix(s, "http://") || strings.HasPrefix(s, "https://") {
		u, parseErr := url.Parse(s)
		if parseErr != nil || !strings.EqualFold(u.Hostname(), "github.com") {
			return "", "", "", errors.New("目前仅支持 github.com 仓库地址")
		}
		s = strings.TrimPrefix(u.Path, "/")
	}
	m := githubRepoPathRE.FindStringSubmatch(s)
	if m == nil {
		return "", "", "", errors.New("GitHub 仓库地址格式无效，例如 https://github.com/duorua/narutomobile")
	}
	owner, repo, ref = m[1], m[2], m[3]
	if strings.TrimSpace(explicitRef) != "" {
		ref = strings.TrimSpace(explicitRef)
	}
	return owner, repo, ref, nil
}

func downloadGithubZip(ctx context.Context, owner, repo, ref string) ([]byte, string, error) {
	candidates := []struct {
		url string
		ref string
	}{}
	if ref != "" {
		candidates = append(candidates,
			struct{ url, ref string }{fmt.Sprintf("https://codeload.github.com/%s/%s/zip/refs/heads/%s", owner, repo, url.PathEscape(ref)), ref},
			struct{ url, ref string }{fmt.Sprintf("https://codeload.github.com/%s/%s/zip/refs/tags/%s", owner, repo, url.PathEscape(ref)), ref},
		)
	} else {
		candidates = append(candidates,
			struct{ url, ref string }{fmt.Sprintf("https://codeload.github.com/%s/%s/zip/refs/heads/main", owner, repo), "main"},
			struct{ url, ref string }{fmt.Sprintf("https://codeload.github.com/%s/%s/zip/refs/heads/master", owner, repo), "master"},
		)
	}
	client := &http.Client{Timeout: 120 * time.Second}
	var lastErr error
	for _, cand := range candidates {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, cand.url, nil)
		if err != nil {
			lastErr = err
			continue
		}
		req.Header.Set("User-Agent", "AutoHub-MFW-Importer/1.0")
		resp, err := client.Do(req)
		if err != nil {
			lastErr = err
			continue
		}
		if resp.StatusCode != http.StatusOK {
			_ = resp.Body.Close()
			lastErr = fmt.Errorf("HTTP %d", resp.StatusCode)
			continue
		}
		body, readErr := io.ReadAll(io.LimitReader(resp.Body, mfwMaxDownload+1))
		_ = resp.Body.Close()
		if readErr != nil {
			lastErr = readErr
			continue
		}
		if len(body) > mfwMaxDownload {
			return nil, "", errors.New("仓库压缩包超过 256 MiB 限制")
		}
		return body, cand.ref, nil
	}
	return nil, "", fmt.Errorf("无法下载 GitHub 仓库 %s/%s：%v", owner, repo, lastErr)
}

func sanitizePluginID(raw string) string {
	s := strings.ToLower(strings.TrimSpace(raw))
	var b strings.Builder
	for _, r := range s {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '.' || r == '_' || r == '-' {
			b.WriteRune(r)
		} else if b.Len() > 0 {
			b.WriteByte('-')
		}
	}
	out := strings.Trim(b.String(), "-_.")
	if out == "" || out[0] < 'a' || out[0] > 'z' {
		out = "mfw-" + out
	}
	if len(out) > 48 {
		out = out[:48]
	}
	return out
}

func parseMfwArchive(zipBytes []byte) (*mfwProject, error) {
	zr, err := zip.NewReader(bytes.NewReader(zipBytes), int64(len(zipBytes)))
	if err != nil {
		return nil, errors.New("无法解析 ZIP 压缩包")
	}
	files := map[string]*zip.File{}
	var allPaths []string
	for _, f := range zr.File {
		if f.FileInfo().IsDir() {
			continue
		}
		p := path.Clean(strings.ReplaceAll(f.Name, "\\", "/"))
		if strings.HasPrefix(p, "../") || strings.HasPrefix(p, "/") {
			continue
		}
		files[p] = f
		allPaths = append(allPaths, p)
	}
	sort.Strings(allPaths)

	readFile := func(p string) ([]byte, error) {
		f, ok := files[p]
		if !ok {
			return nil, osErrNotExist(p)
		}
		rc, err := f.Open()
		if err != nil {
			return nil, err
		}
		defer rc.Close()
		return io.ReadAll(rc)
	}

	// Detect common top-level wrapper folder (GitHub codeload adds "<repo>-<ref>/").
	rootPrefix := ""
	if len(allPaths) > 0 {
		firstSlash := strings.IndexByte(allPaths[0], '/')
		if firstSlash > 0 {
			cand := allPaths[0][:firstSlash+1]
			allMatch := true
			for _, p := range allPaths {
				if !strings.HasPrefix(p, cand) {
					allMatch = false
					break
				}
			}
			if allMatch {
				rootPrefix = cand
			}
		}
	}

	// Find interface.json (root or assets/).
	assetsPrefix := rootPrefix
	ifacePath := ""
	for _, cand := range []string{rootPrefix + "interface.json", rootPrefix + "assets/interface.json"} {
		if _, ok := files[cand]; ok {
			ifacePath = cand
			assetsPrefix = strings.TrimSuffix(cand, "interface.json")
			break
		}
	}
	if ifacePath == "" {
		// Fallback: find any interface.json closest to root.
		for _, p := range allPaths {
			if path.Base(p) == "interface.json" && !strings.Contains(p, "/android/") {
				ifacePath = p
				assetsPrefix = strings.TrimSuffix(p, "interface.json")
				break
			}
		}
	}
	if ifacePath == "" {
		return nil, errors.New("压缩包中未找到 MaaFramework 的 interface.json")
	}

	rawIface, err := readFile(ifacePath)
	if err != nil {
		return nil, err
	}
	var iface struct {
		Name        string `json:"name"`
		Description string `json:"description"`
		Version     string `json:"version"`
		Resource    []struct {
			Name string   `json:"name"`
			Path []string `json:"path"`
		} `json:"resource"`
		Group  []mfwGroupDef           `json:"group"`
		Task   []mfwTaskDef            `json:"task"`
		Option map[string]mfwOptionDef `json:"option"`
		Import []string                `json:"import"`
	}
	if err := json.Unmarshal(rawIface, &iface); err != nil {
		return nil, fmt.Errorf("解析 interface.json 失败：%v", err)
	}

	proj := &mfwProject{
		Name:          strings.TrimSpace(iface.Name),
		Description:   strings.TrimSpace(iface.Description),
		Version:       strings.TrimSpace(iface.Version),
		RootPrefix:    rootPrefix,
		AssetsPrefix:  assetsPrefix,
		Groups:        append([]mfwGroupDef(nil), iface.Group...),
		Tasks:         append([]mfwTaskDef(nil), iface.Task...),
		Options:       map[string]mfwOptionDef{},
		PipelineNodes: map[string]map[string]any{},
		Images:        map[string][]byte{},
		AgentFiles:    map[string]string{},
	}
	for k, v := range iface.Option {
		proj.Options[k] = v
	}

	// Recursively load imported task/option/group JSON fragments (MFW v2 interface.json).
	visitedImports := map[string]bool{}
	var loadImport func(rel string)
	loadImport = func(rel string) {
		full := path.Clean(assetsPrefix + strings.TrimPrefix(rel, "/"))
		if visitedImports[full] {
			return
		}
		visitedImports[full] = true
		body, err := readFile(full)
		if err != nil {
			return
		}
		var frag struct {
			Group  []mfwGroupDef           `json:"group"`
			Task   []mfwTaskDef            `json:"task"`
			Option map[string]mfwOptionDef `json:"option"`
			Import []string                `json:"import"`
		}
		if json.Unmarshal(body, &frag) != nil {
			return
		}
		proj.Groups = append(proj.Groups, frag.Group...)
		proj.Tasks = append(proj.Tasks, frag.Task...)
		for k, v := range frag.Option {
			if _, exists := proj.Options[k]; !exists {
				proj.Options[k] = v
			}
		}
		for _, sub := range frag.Import {
			loadImport(sub)
		}
	}
	for _, imp := range iface.Import {
		loadImport(imp)
	}

	// Resolve resource directories.
	if len(iface.Resource) > 0 && len(iface.Resource[0].Path) > 0 {
		for _, rp := range iface.Resource[0].Path {
			clean := strings.Trim(strings.ReplaceAll(rp, "{PROJECT_DIR}", ""), "/")
			if clean != "" {
				proj.ResourcePaths = append(proj.ResourcePaths, path.Clean(assetsPrefix+clean)+"/")
			}
		}
	}
	if len(proj.ResourcePaths) == 0 {
		proj.ResourcePaths = []string{assetsPrefix + "resource/base/", assetsPrefix + "resource/"}
	}

	// Load pipelines and images from resource paths.
	for _, resPrefix := range proj.ResourcePaths {
		pipePrefix := resPrefix + "pipeline/"
		imgPrefix := resPrefix + "image/"
		for _, p := range allPaths {
			if strings.HasPrefix(p, pipePrefix) && strings.HasSuffix(strings.ToLower(p), ".json") {
				body, err := readFile(p)
				if err != nil {
					continue
				}
				var nodes map[string]map[string]any
				if json.Unmarshal(body, &nodes) == nil {
					for nodeName, nodeBody := range nodes {
						if nodeBody != nil {
							proj.PipelineNodes[nodeName] = nodeBody
						}
					}
				}
			} else if strings.HasPrefix(p, imgPrefix) && strings.HasSuffix(strings.ToLower(p), ".png") {
				rel := strings.TrimPrefix(p, imgPrefix)
				if rel != "" {
					if body, err := readFile(p); err == nil && len(body) > 0 && len(body) <= maxImage {
						proj.Images[rel] = body
					}
				}
			}
		}
	}

	// Load agent/ Python files (check both rootPrefix+"agent/" and assetsPrefix+"agent/").
	for _, agentPrefix := range []string{rootPrefix + "agent/", assetsPrefix + "agent/"} {
		for _, p := range allPaths {
			if strings.HasPrefix(p, agentPrefix) {
				rel := strings.TrimPrefix(p, agentPrefix)
				target := "agent/" + rel
				if isAgentArchivePath(target) {
					if body, err := readFile(p); err == nil && len(body) <= maxImage {
						proj.AgentFiles[rel] = string(body)
						if rel == "main.py" {
							proj.AgentEntry = "agent/main.py"
						}
					}
				}
			}
		}
		if len(proj.AgentFiles) > 0 {
			break
		}
	}
	if len(proj.AgentFiles) > 0 && proj.AgentEntry == "" {
		for rel := range proj.AgentFiles {
			if strings.HasSuffix(rel, "main.py") {
				proj.AgentEntry = "agent/" + rel
				break
			}
		}
	}

	// Normalize version to semver.
	if !versionPattern.MatchString(proj.Version) {
		proj.Version = "1.0.0"
	}
	if proj.Name == "" {
		proj.Name = "MFW 插件"
	}

	// Build task summaries with reachability & Python custom analysis.
	proj.TaskSummaries = make([]mfwTaskSummary, 0, len(proj.Tasks))
	for _, t := range proj.Tasks {
		if strings.TrimSpace(t.Entry) == "" {
			continue
		}
		reach, imgs, customs := proj.analyzeTask(t, nil)
		label := strings.TrimSpace(t.Label)
		if label == "" {
			label = t.Name
		}
		proj.TaskSummaries = append(proj.TaskSummaries, mfwTaskSummary{
			Name:           t.Name,
			Label:          label,
			Entry:          t.Entry,
			Groups:         mfwTaskGroups(t.Group),
			Options:        t.Option,
			NodeCount:      len(reach),
			ImageCount:     len(imgs),
			RequiresPython: len(customs) > 0,
			CustomNames:    customs,
		})
	}
	return proj, nil
}

func osErrNotExist(p string) error { return fmt.Errorf("file not found: %s", p) }

func mfwTaskGroups(raw any) []string {
	switch v := raw.(type) {
	case string:
		if strings.TrimSpace(v) != "" {
			return []string{strings.TrimSpace(v)}
		}
	case []any:
		var out []string
		for _, it := range v {
			if s, ok := it.(string); ok && strings.TrimSpace(s) != "" {
				out = append(out, strings.TrimSpace(s))
			}
		}
		return out
	}
	return nil
}

func mfwStringSlice(raw any) []string {
	switch v := raw.(type) {
	case string:
		s := strings.TrimSpace(v)
		if s != "" {
			return []string{s}
		}
	case []any:
		var out []string
		for _, it := range v {
			if s, ok := it.(string); ok && strings.TrimSpace(s) != "" {
				out = append(out, strings.TrimSpace(s))
			} else if m, ok := it.(map[string]any); ok {
				if name, ok := m["name"].(string); ok && strings.TrimSpace(name) != "" {
					out = append(out, strings.TrimSpace(name))
				}
			}
		}
		return out
	}
	return nil
}

func (p *mfwProject) mergedPipeline(overrides ...map[string]map[string]any) map[string]map[string]any {
	out := make(map[string]map[string]any, len(p.PipelineNodes))
	for k, v := range p.PipelineNodes {
		cp := make(map[string]any, len(v))
		for fk, fv := range v {
			cp[fk] = fv
		}
		out[k] = cp
	}
	for _, ov := range overrides {
		for nodeName, patch := range ov {
			dst := out[nodeName]
			if dst == nil {
				dst = map[string]any{}
				out[nodeName] = dst
			}
			for fk, fv := range patch {
				dst[fk] = fv
			}
		}
	}
	return out
}

func (p *mfwProject) analyzeTask(task mfwTaskDef, optChoices map[string]string) (reachable []string, images map[string]bool, customs []string) {
	overrides := []map[string]map[string]any{}
	if len(task.PipelineOverride) > 0 {
		overrides = append(overrides, task.PipelineOverride)
	}
	for _, optName := range task.Option {
		def, ok := p.Options[optName]
		if !ok {
			continue
		}
		chosen := def.DefaultCase
		if c, exists := optChoices[optName]; exists && c != "" {
			chosen = c
		}
		for _, cs := range def.Cases {
			if cs.Name == chosen && len(cs.PipelineOverride) > 0 {
				overrides = append(overrides, cs.PipelineOverride)
				break
			}
		}
	}
	nodes := p.mergedPipeline(overrides...)
	seen := map[string]bool{}
	images = map[string]bool{}
	customSet := map[string]bool{}
	queue := []string{task.Entry}
	for len(queue) > 0 {
		cur := queue[0]
		queue = queue[1:]
		if cur == "" || seen[cur] {
			continue
		}
		seen[cur] = true
		reachable = append(reachable, cur)
		body := nodes[cur]
		if body == nil {
			continue
		}
		// Follow recognition-only nodes too, including references inside nested combinations.
		var scan func(map[string]any, int)
		scan = func(raw map[string]any, depth int) {
			if depth > 16 {
				return
			}
			part := mfwFlatNode(raw)
			if part["recognition"] == "Custom" {
				if name, _ := part["custom_recognition"].(string); name != "" {
					customSet["reco:"+name] = true
				}
			}
			for _, tpl := range mfwExpandTemplates(mfwStringSlice(part["template"]), p.Images) {
				images[tpl] = true
			}
			for _, key := range []string{"any_of", "all_of"} {
				children, _ := part[key].([]any)
				for _, child := range children {
					switch c := child.(type) {
					case string:
						queue = append(queue, c)
					case map[string]any:
						scan(c, depth+1)
					}
				}
			}
		}
		scan(body, 0)
		body = mfwFlatNode(body)
		if body["action"] == "Custom" {
			if name, _ := body["custom_action"].(string); name != "" {
				customSet["action:"+name] = true
			}
		}
		// Enqueue next / on_error / interrupt
		for _, field := range []string{"next", "on_error", "interrupt"} {
			for _, ref := range mfwStringSlice(body[field]) {
				ref, _ = mfwLink(ref)
				if ref != "" && !seen[ref] {
					queue = append(queue, ref)
				}
			}
		}
	}
	for c := range customSet {
		customs = append(customs, c)
	}
	sort.Strings(customs)
	return reachable, images, customs
}

// mfwTaskSlug produces a deterministic, collision-free ASCII identifier for any task name (including Chinese names).
func mfwTaskSlug(name string) string {
	h := sha256.Sum256([]byte(strings.TrimSpace(name)))
	hash8 := hex.EncodeToString(h[:4])
	var b strings.Builder
	prevSep := false
	for _, r := range strings.ToLower(strings.TrimSpace(name)) {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			b.WriteRune(r)
			prevSep = false
		} else if !prevSep && b.Len() > 0 {
			b.WriteByte('-')
			prevSep = true
		}
		if b.Len() >= 20 {
			break
		}
	}
	stem := strings.Trim(b.String(), "-")
	if stem == "" || stem[0] < 'a' || stem[0] > 'z' {
		if stem != "" {
			stem = "t-" + stem
		} else {
			stem = "t"
		}
	}
	return stem + "-" + hash8
}

// mfwExpandTemplates resolves both exact PNG paths and MaaFramework directory-style template references
// (e.g. "battle/通灵" or "home/决斗场/") into sorted lists of concrete PNG paths present in avail.
func mfwExpandTemplates(raw []string, avail map[string][]byte) []string {
	if len(raw) == 0 || len(avail) == 0 {
		return nil
	}
	seen := map[string]bool{}
	var out []string
	for _, entry := range raw {
		clean := strings.TrimSpace(strings.ReplaceAll(entry, "\\", "/"))
		clean = strings.TrimPrefix(clean, "./")
		clean = strings.TrimPrefix(clean, "/")
		if clean == "" {
			continue
		}
		if _, ok := avail[clean]; ok {
			if !seen[clean] {
				seen[clean] = true
				out = append(out, clean)
			}
			continue
		}
		dirPrefix := strings.TrimRight(clean, "/") + "/"
		var matches []string
		for k := range avail {
			if strings.HasPrefix(k, dirPrefix) && !seen[k] {
				matches = append(matches, k)
			}
		}
		sort.Strings(matches)
		for _, m := range matches {
			seen[m] = true
			out = append(out, m)
		}
	}
	return out
}

func mfwToIntSlice(raw any) []int {
	arr, ok := raw.([]any)
	if !ok {
		return nil
	}
	out := make([]int, 0, len(arr))
	for _, it := range arr {
		switch n := it.(type) {
		case float64:
			out = append(out, int(n))
		case int:
			out = append(out, n)
		}
	}
	return out
}

// mfwToPoint converts either a 2-tuple [x,y] or a 4-tuple rect [x,y,w,h] into a 2-tuple point [x,y].
func mfwToPoint(raw any) []int {
	vals := mfwToIntSlice(raw)
	if len(vals) == 2 {
		return vals
	}
	if len(vals) == 4 {
		return []int{vals[0] + vals[2]/2, vals[1] + vals[3]/2}
	}
	return nil
}

// mfwToRGB extracts a 3-element RGB triplet from either [r,g,b] or [[r,g,b], ...].
func mfwToRGB(raw any) []int {
	if direct := mfwToIntSlice(raw); len(direct) == 3 {
		return direct
	}
	if outer, ok := raw.([]any); ok && len(outer) > 0 {
		if inner := mfwToIntSlice(outer[0]); len(inner) == 3 {
			return inner
		}
	}
	return nil
}

// Accept both flat Pipeline fields and the v2 {type,param} syntax.
func mfwFlatNode(body map[string]any) map[string]any {
	out := body
	for _, key := range []string{"recognition", "action"} {
		if obj, ok := body[key].(map[string]any); ok {
			out = maps.Clone(out)
			out[key] = obj["type"]
			if params, ok := obj["param"].(map[string]any); ok {
				maps.Copy(out, params)
			}
		}
	}
	return out
}

func mfwInteger(value any) int {
	switch v := value.(type) {
	case float64:
		if float64(int(v)) == v {
			return int(v)
		}
	case int:
		return v
	}
	return -1
}

func mfwLink(ref string) (string, bool) {
	jump := false
	for {
		ref = strings.TrimSpace(ref)
		switch {
		case strings.HasPrefix(ref, jumpBackPrefix):
			jump = true
			ref = strings.TrimPrefix(ref, jumpBackPrefix)
		case strings.HasPrefix(ref, "[Anchor]"):
			ref = strings.TrimPrefix(ref, "[Anchor]")
		default:
			return ref, jump
		}
	}
}

func mfwConvertRecognition(node *WorkflowNode, body map[string]any, idMap map[string]string, availImages map[string][]byte, widescreenROI bool, depth int) {
	if depth > 16 {
		node.Recognition = "Or"
		node.Note = "组合识别嵌套超过 16 层"
		return
	}
	body = mfwFlatNode(body)
	rec, _ := body["recognition"].(string)
	_, declared := body["recognition"]
	if rec == "" && body["any_of"] != nil {
		rec = "Or"
	} else if rec == "" && body["all_of"] != nil {
		rec = "And"
	}
	if rec == "" {
		if depth > 0 || declared || body == nil {
			// An empty condition group remains editable, but cannot be published.
			node.Recognition = "Or"
			node.Note = "缺少有效的识别类型"
			if body == nil {
				node.Note = "源项目缺少引用的节点：" + node.Label
			}
			return
		}
		rec = "DirectHit"
	}
	node.Recognition = rec
	switch rec {
	case "And", "Or":
		key := "any_of"
		if rec == "And" {
			key = "all_of"
			if v, exists := body["box_index"]; exists {
				idx := mfwInteger(v)
				node.BoxIndex = &idx
			}
		}
		children, _ := body[key].([]any)
		if len(children) == 0 {
			node.Note = "组合识别缺少条件：" + key
		}
		for _, raw := range children {
			var condition RecognitionCondition
			switch child := raw.(type) {
			case string:
				condition.Node = idMap[child]
				if condition.Node == "" {
					node.Note = "无法解析组合识别引用：" + child
				}
			case map[string]any:
				condition.Alias, _ = child["sub_name"].(string)
				condition.Inline = &WorkflowNode{}
				mfwConvertRecognition(condition.Inline, child, idMap, availImages, widescreenROI, depth+1)
				if condition.Inline.Note != "" {
					node.Note = condition.Inline.Note
				}
			default:
				node.Note = "无效的组合识别条件"
			}
			node.Conditions = append(node.Conditions, condition)
		}
	case "DirectHit", "TemplateMatch", "FeatureMatch", "ColorMatch", "OCR", "Custom":
	default:
		node.Note = "不支持的识别方式：" + rec
	}
	if node.Recognition == "TemplateMatch" || node.Recognition == "FeatureMatch" {
		rawTpls := mfwStringSlice(body["template"])
		node.GreenMask, _ = body["green_mask"].(bool)
		tpls := mfwExpandTemplates(rawTpls, availImages)
		if len(rawTpls) == 0 {
			node.Note = "缺少模板"
		}
		if len(rawTpls) == 1 && len(tpls) == 0 {
			node.Note = "原模板缺失：" + rawTpls[0]
			tpls = rawTpls
		} else if len(rawTpls) > 1 {
			for _, raw := range rawTpls {
				if len(mfwExpandTemplates([]string{raw}, availImages)) == 0 {
					node.Note = "原模板缺失：" + raw
					tpls = append(tpls, raw)
				}
			}
		}
		if len(tpls) == 1 {
			node.Template = tpls[0]
		} else {
			node.Templates = tpls
		}
	}

	if node.Recognition == "ColorMatch" {
		lower := mfwToRGB(body["lower"])
		upper := mfwToRGB(body["upper"])
		validRGB := len(lower) == 3 && len(upper) == 3
		if validRGB {
			for i := 0; i < 3; i++ {
				if lower[i] < 0 || upper[i] > 255 || lower[i] > upper[i] {
					validRGB = false
					break
				}
			}
		}
		if validRGB {
			node.Lower = lower
			node.Upper = upper
			if cnt, ok := body["count"].(float64); ok && cnt >= 0 {
				c := int(cnt)
				node.Count = &c
			}
			if conn, ok := body["connected"].(bool); ok {
				node.Connected = &conn
			}
		} else {
			node.Note = "原 ColorMatch 缺少有效 RGB 参数"
		}
	}
	if node.Recognition == "OCR" {
		exps := mfwStringSlice(body["expected"])
		if len(exps) > 0 {
			vals := make([]any, 0, len(exps))
			for _, e := range exps {
				vals = append(vals, e)
			}
			node.Expected = vals
			node.Regex = true
		}
	}
	if node.Recognition == "Custom" {
		if cn, ok := body["custom_recognition"].(string); ok {
			node.CustomRecognition = cn
		}
		if cp, ok := body["custom_recognition_param"]; ok {
			node.CustomRecognitionParam = cp
		}
		if strings.TrimSpace(node.CustomRecognition) == "" {
			node.Note = "缺少自定义识别名称"
		}
	}
	if !widescreenROI {
		if roi := mfwToIntSlice(body["roi"]); len(roi) == 4 && roi[2] > 0 && roi[3] > 0 {
			node.ROI = roi
		}
	}
	if th, ok := body["threshold"].(float64); ok && th >= 0 && th <= 1 {
		node.Threshold = &th
	}
	if inv, ok := body["inverse"].(bool); ok && inv {
		node.Inverse = true
	}
}

func mfwConvertNode(id string, body map[string]any, idx int, idMap map[string]string, availImages map[string][]byte, widescreenROI bool) WorkflowNode {
	node := WorkflowNode{
		ID:     idMap[id],
		Label:  id,
		X:      float64((idx % 4) * 300),
		Y:      float64((idx / 4) * 190),
		Action: "DoNothing",
	}
	body = mfwFlatNode(body)
	mfwConvertRecognition(&node, body, idMap, availImages, widescreenROI, 0)
	if delay, exists := body["post_delay"]; exists {
		ms := mfwInteger(delay)
		node.PostDelay = &ms
	}
	if act, ok := body["action"].(string); ok && act != "" {
		switch act {
		case "DoNothing", "Click", "LongPress", "Swipe", "MultiSwipe", "ClickKey", "InputText", "StartApp", "StopApp", "StopTask", "Custom":
			node.Action = act
		default:
			node.Action = "DoNothing"
		}
	}
	if node.Action == "Custom" {
		if cn, ok := body["custom_action"].(string); ok {
			node.CustomAction = cn
		}
		if cp, ok := body["custom_action_param"]; ok {
			node.CustomActionParam = cp
		}
		if strings.TrimSpace(node.CustomAction) == "" {
			node.Action = "DoNothing"
		}
	}
	if target := mfwToPoint(body["target"]); len(target) == 2 {
		node.Target = target
	}
	if begin := mfwToPoint(body["begin"]); len(begin) == 2 {
		node.Begin = begin
	}
	if end := mfwToPoint(body["end"]); len(end) == 2 {
		node.End = end
	}
	if node.Action == "Swipe" && (len(node.Begin) != 2 || len(node.End) != 2) {
		node.Action = "DoNothing"
		node.Begin = nil
		node.End = nil
	}
	if node.Action == "MultiSwipe" {
		// MultiSwipe requires structured swipes array; degrade safely if absent.
		node.Action = "DoNothing"
	}
	if node.Action == "ClickKey" {
		if keys := mfwToIntSlice(body["key"]); len(keys) > 0 {
			node.KeyCodes = keys
		} else if single, ok := body["key"].(float64); ok && single > 0 {
			node.KeyCodes = []int{int(single)}
		} else {
			node.Action = "DoNothing"
		}
	}
	if dur, ok := body["duration"].(float64); ok && dur > 0 {
		d := int(dur)
		node.Duration = &d
	}
	if pkg, ok := body["package"].(string); ok && validAndroidPackage(pkg) {
		node.Package = pkg
	}
	if (node.Action == "StartApp" || node.Action == "StopApp") && node.Package == "" {
		node.Action = "DoNothing"
	}
	if txt, ok := body["input_text"].(string); ok && txt != "" {
		node.InputText = txt
	}
	if node.Action == "InputText" && node.InputText == "" {
		node.Action = "DoNothing"
	}
	if to, ok := body["timeout"].(float64); ok && to >= 0 && to <= 120000 {
		t := int(to)
		node.Timeout = &t
	}

	// Map next & on_error edges using local subflow node IDs (deduplicated; StopTask is terminal).
	if node.Action != "StopTask" {
		nextRaw := mfwStringSlice(body["next"])
		var mappedNext []string
		seenNext := map[string]bool{}
		for _, ref := range nextRaw {
			clean, jump := mfwLink(ref)
			if targetID, ok := idMap[clean]; ok && targetID != "" && targetID != node.ID && !seenNext[targetID] {
				seenNext[targetID] = true
				if jump {
					node.JumpBack = append(node.JumpBack, targetID)
				}
				mappedNext = append(mappedNext, targetID)
			}
		}
		if len(mappedNext) > 0 {
			node.setNext(mappedNext)
		}
		for _, ref := range mfwStringSlice(body["on_error"]) {
			clean, jump := mfwLink(ref)
			if targetID, ok := idMap[clean]; ok && targetID != "" && targetID != node.ID {
				node.OnError = targetID
				node.ErrorJumpBack = jump
				break
			}
		}
	}
	return node
}

// mfwBreakSubflowCycles breaks DFS back-edges in an imported MFW subflow so it satisfies
// AutoHub's acyclic graph validator without requiring manual per-node edits.
func mfwBreakSubflowCycles(nodes []WorkflowNode, entryID string) []WorkflowNode {
	idxByID := make(map[string]int, len(nodes))
	for i, n := range nodes {
		idxByID[n.ID] = i
	}
	color := make(map[string]int, len(nodes)) // 0=unvisited, 1=visiting, 2=done
	var dfs func(id string)
	dfs = func(id string) {
		i, ok := idxByID[id]
		if !ok || color[id] != 0 {
			return
		}
		color[id] = 1
		n := &nodes[i]
		// Filter nextNodes (Next + NextBranches) and write back via setNext.
		if rawNext := n.nextNodes(); len(rawNext) > 0 {
			kept := make([]string, 0, len(rawNext))
			seen := map[string]bool{}
			for _, to := range rawNext {
				if to == "" || to == n.ID || seen[to] || color[to] == 1 {
					continue
				}
				seen[to] = true
				kept = append(kept, to)
				dfs(to)
			}
			n.setNext(kept)
		}
		if n.OnError != "" {
			if n.OnError == n.ID || color[n.OnError] == 1 {
				n.OnError = ""
			} else {
				dfs(n.OnError)
			}
		}
		color[id] = 2
	}
	if entryID != "" {
		dfs(entryID)
	}
	for i := range nodes {
		if color[nodes[i].ID] == 0 {
			dfs(nodes[i].ID)
		}
	}
	return nodes
}

type mfwImportDraftRequest struct {
	ImportToken       string            `json:"importToken"`
	Groups            []string          `json:"groups,omitempty"`
	Tasks             []string          `json:"tasks,omitempty"`
	Options           map[string]string `json:"options,omitempty"`
	DisplayMode       string            `json:"displayMode,omitempty"` // force_16_9 | widescreen_roi | none
	IncludeAgent      *bool             `json:"includeAgent,omitempty"`
	PruneUnusedImages *bool             `json:"pruneUnusedImages,omitempty"`
}

type mfwImportDraftResult struct {
	ImportedTasks  []string
	ImportedNodes  int
	ImportedImages int
	AgentFileCount int
	DisplayMode    string
	SkippedTasks   []string
	WorkflowImages []WorkflowImage
}

func importMfwTasksIntoWorkflow(proj *mfwProject, graph *Workflow, req mfwImportDraftRequest) mfwImportDraftResult {
	res := mfwImportDraftResult{}
	groupFilter := map[string]bool{}
	for _, g := range req.Groups {
		if s := strings.TrimSpace(g); s != "" {
			groupFilter[strings.ToLower(s)] = true
		}
	}
	taskFilter := map[string]bool{}
	for _, t := range req.Tasks {
		if s := strings.TrimSpace(t); s != "" {
			taskFilter[strings.ToLower(s)] = true
		}
	}
	includeAgent := true
	if req.IncludeAgent != nil {
		includeAgent = *req.IncludeAgent
	}
	pruneImages := true
	if req.PruneUnusedImages != nil {
		pruneImages = *req.PruneUnusedImages
	}
	displayMode := strings.TrimSpace(req.DisplayMode)
	if displayMode == "" {
		displayMode = "force_16_9"
	}
	res.DisplayMode = displayMode
	widescreenROI := displayMode == "widescreen_roi"

	if displayMode == "force_16_9" {
		graph.Manifest.Display = &DisplayConfig{Mode: "force_16_9", Width: 720, Height: 1280, Orientation: "landscape", PreserveNative: true}
	} else if displayMode == "widescreen_roi" {
		graph.Manifest.Display = &DisplayConfig{Mode: "widescreen_roi", Orientation: "landscape"}
	}

	if includeAgent && len(proj.AgentFiles) > 0 {
		if graph.AgentFiles == nil {
			graph.AgentFiles = map[string]string{}
		}
		for k, v := range proj.AgentFiles {
			graph.AgentFiles[k] = v
		}
		entry := proj.AgentEntry
		if entry == "" {
			entry = "agent/main.py"
		}
		graph.Manifest.Agent = &AgentConfig{Entry: entry}
		res.AgentFileCount = len(graph.AgentFiles)
	}

	selected := []mfwTaskDef{}
	for _, t := range proj.Tasks {
		if strings.TrimSpace(t.Entry) == "" {
			continue
		}
		if len(taskFilter) > 0 {
			if !taskFilter[strings.ToLower(t.Name)] && !taskFilter[strings.ToLower(t.Label)] {
				continue
			}
		} else if len(groupFilter) > 0 {
			matched := false
			for _, g := range mfwTaskGroups(t.Group) {
				if groupFilter[strings.ToLower(g)] {
					matched = true
					break
				}
			}
			if !matched {
				continue
			}
		}
		selected = append(selected, t)
	}

	usedImages := map[string]bool{}
	existingSubflows := map[string]int{}
	for i, sf := range graph.Subflows {
		existingSubflows[sf.ID] = i
	}
	existingMainNodes := map[string]int{}
	for i, n := range graph.Nodes {
		existingMainNodes[n.ID] = i
	}
	existingTasks := map[string]int{}
	for i, a := range graph.Manifest.Tasks {
		existingTasks[a.ID] = i
	}

	for _, t := range selected {
		reach, imgs, customs := proj.analyzeTask(t, req.Options)
		if !includeAgent && len(customs) > 0 {
			res.SkippedTasks = append(res.SkippedTasks, t.Name+"（依赖 Python Agent）")
			continue
		}
		if len(reach) == 0 {
			continue
		}
		// Build local merged pipeline with task & option overrides.
		overrides := []map[string]map[string]any{}
		if len(t.PipelineOverride) > 0 {
			overrides = append(overrides, t.PipelineOverride)
		}
		for _, optName := range t.Option {
			def, ok := proj.Options[optName]
			if !ok {
				continue
			}
			chosen := def.DefaultCase
			if c, exists := req.Options[optName]; exists && c != "" {
				chosen = c
			}
			for _, cs := range def.Cases {
				if cs.Name == chosen && len(cs.PipelineOverride) > 0 {
					overrides = append(overrides, cs.PipelineOverride)
					break
				}
			}
		}
		merged := proj.mergedPipeline(overrides...)

		slug := mfwTaskSlug(t.Name)
		sfID := "sf_" + strings.ReplaceAll(slug, "-", "_")
		if len(sfID) > 48 {
			sfID = sfID[:48]
		}
		idMap := make(map[string]string, len(reach))
		for i, origName := range reach {
			idMap[origName] = fmt.Sprintf("n_%d", i+1)
		}

		sfNodes := make([]WorkflowNode, 0, len(reach))
		for i, origName := range reach {
			body := merged[origName]
			wn := mfwConvertNode(origName, body, i, idMap, proj.Images, widescreenROI)
			if pruneImages {
				// Do not prune evidence needed to repair an incomplete import.
				_, invalid := recognitionFields(wn, imgs, nil, 0, false)
				if invalid != nil || wn.Note != "" || (wn.PostDelay != nil && (*wn.PostDelay < 0 || *wn.PostDelay > 300000)) {
					pruneImages = false
				}
			}
			sfNodes = append(sfNodes, wn)
		}
		sfNodes = mfwBreakSubflowCycles(sfNodes, idMap[t.Entry])
		label := strings.TrimSpace(t.Label)
		if label == "" {
			label = t.Name
		}
		sf := WorkflowSubflow{
			ID:    sfID,
			Name:  label,
			Entry: idMap[t.Entry],
			Nodes: sfNodes,
		}
		if pos, ok := existingSubflows[sfID]; ok {
			graph.Subflows[pos] = sf
		} else {
			existingSubflows[sfID] = len(graph.Subflows)
			graph.Subflows = append(graph.Subflows, sf)
		}

		mainNodeID := "task_" + strings.ReplaceAll(slug, "-", "_")
		if len(mainNodeID) > 48 {
			mainNodeID = mainNodeID[:48]
		}
		col := len(existingMainNodes) % 4
		row := len(existingMainNodes) / 4
		mainNode := WorkflowNode{
			ID:          mainNodeID,
			Label:       label,
			X:           float64(80 + col*280),
			Y:           float64(80 + row*160),
			Recognition: "DirectHit",
			Action:      "CallSubflow",
			Subflow:     &WorkflowSubflowCall{SubflowID: sfID},
		}
		if pos, ok := existingMainNodes[mainNodeID]; ok {
			graph.Nodes[pos] = mainNode
		} else {
			existingMainNodes[mainNodeID] = len(graph.Nodes)
			graph.Nodes = append(graph.Nodes, mainNode)
		}

		taskGroup := ""
		if groups := mfwTaskGroups(t.Group); len(groups) > 0 {
			taskGroup = groups[0]
		}
		taskAction := Action{
			ID:           slug,
			Name:         label,
			Entry:        mainNodeID,
			Group:        taskGroup,
			DefaultCheck: t.DefaultCheck,
		}
		if pos, ok := existingTasks[taskAction.ID]; ok {
			graph.Manifest.Tasks[pos] = taskAction
		} else {
			existingTasks[taskAction.ID] = len(graph.Manifest.Tasks)
			graph.Manifest.Tasks = append(graph.Manifest.Tasks, taskAction)
		}

		for img := range imgs {
			usedImages[img] = true
		}
		res.ImportedTasks = append(res.ImportedTasks, label)
		res.ImportedNodes += len(sfNodes)
	}

	// Decode referenced (or all) PNG images for DB upsert.
	imgNames := make([]string, 0, len(proj.Images))
	for name := range proj.Images {
		if pruneImages && !usedImages[name] {
			continue
		}
		imgNames = append(imgNames, name)
	}
	sort.Strings(imgNames)
	for _, name := range imgNames {
		if decoded, err := decodeWorkflowImage(name, proj.Images[name]); err == nil {
			res.WorkflowImages = append(res.WorkflowImages, decoded)
		}
	}
	res.ImportedImages = len(res.WorkflowImages)
	return res
}

// buildMfwPluginArchive builds a complete signed-ready AutoHub plugin ZIP directly from a parsed MFW project.
func buildMfwPluginArchive(proj *mfwProject, pluginID, name, version string, req mfwImportDraftRequest) ([]byte, Manifest, error) {
	graph := Workflow{
		Manifest: Manifest{
			ID:          pluginID,
			Name:        name,
			Version:     version,
			Description: proj.Description,
			Tasks:       []Action{},
		},
		Nodes: []WorkflowNode{},
	}
	imported := importMfwTasksIntoWorkflow(proj, &graph, req)
	if len(graph.Manifest.Tasks) == 0 {
		return nil, Manifest{}, badRequest("未匹配到可转换的任务（请检查勾选的任务或开启 Python Agent）")
	}
	archive, err := packageWorkflow(graph, imported.WorkflowImages)
	if err != nil {
		return nil, Manifest{}, err
	}
	return archive, graph.Manifest, nil
}

// REST: POST /api/v1/plugins/import-mfw/prepare
// Accepts either JSON { githubUrl, ref, pluginId, name } or multipart form with "file" (.zip).
// Caches the parsed MFW project and ensures an empty draft exists for immediate entry into WorkflowEditor.
func (s *server) prepareMfwImport(c *gin.Context) {
	noStore(c)
	var zipBytes []byte
	var sourceName, githubURL, ref, pluginID, pluginName string

	ct := c.GetHeader("Content-Type")
	if strings.HasPrefix(ct, "multipart/form-data") {
		fileHeader, err := c.FormFile("file")
		if err != nil {
			fail(c, 400, "请上传 MFW 项目 ZIP 压缩包")
			return
		}
		f, err := fileHeader.Open()
		if err != nil {
			fail(c, 400, "无法读取上传文件")
			return
		}
		body, readErr := io.ReadAll(io.LimitReader(f, mfwMaxDownload+1))
		_ = f.Close()
		if readErr != nil || len(body) > mfwMaxDownload {
			fail(c, 400, "ZIP 文件读取失败或超过 256 MiB")
			return
		}
		zipBytes = body
		sourceName = fileHeader.Filename
		pluginID = strings.TrimSpace(c.PostForm("pluginId"))
		pluginName = strings.TrimSpace(c.PostForm("name"))
	} else {
		var in struct {
			UploadID  string `json:"uploadId"`
			GithubURL string `json:"githubUrl"`
			Ref       string `json:"ref"`
			PluginID  string `json:"pluginId"`
			Name      string `json:"name"`
		}
		if err := c.ShouldBindJSON(&in); err != nil {
			fail(c, 400, "请求参数无效")
			return
		}
		if strings.TrimSpace(in.UploadID) != "" {
			filePath, fname, _, clean, err := acquireChunkedUpload(in.UploadID, true)
			if err != nil {
				fail(c, 400, err.Error())
				return
			}
			body, readErr := os.ReadFile(filePath)
			clean()
			if readErr != nil {
				fail(c, 500, "无法读取已合并的 ZIP 文件")
				return
			}
			zipBytes = body
			sourceName = fname
			pluginID = strings.TrimSpace(in.PluginID)
			pluginName = strings.TrimSpace(in.Name)
		} else {
			owner, repo, resolvedRef, err := parseGithubRepoSpec(in.GithubURL, in.Ref)
			if err != nil {
				fail(c, 400, err.Error())
				return
			}
			body, actualRef, err := downloadGithubZip(c.Request.Context(), owner, repo, resolvedRef)
			if err != nil {
				fail(c, 400, err.Error())
				return
			}
			zipBytes = body
			githubURL = fmt.Sprintf("https://github.com/%s/%s", owner, repo)
			ref = actualRef
			sourceName = repo
			pluginID = strings.TrimSpace(in.PluginID)
			pluginName = strings.TrimSpace(in.Name)
		}
	}

	proj, err := parseMfwArchive(zipBytes)
	if err != nil {
		fail(c, 400, err.Error())
		return
	}
	if pluginID == "" {
		pluginID = sanitizePluginID(sourceName)
		if pluginID == "mfw-" {
			pluginID = sanitizePluginID(proj.Name)
		}
	}
	if !identifier.MatchString(pluginID) {
		fail(c, 400, "插件标识格式无效（须以小写字母开头，仅含小写字母、数字、._-）")
		return
	}
	if pluginName == "" {
		pluginName = proj.Name
	}

	token := randomID()
	mfwCachePut(&mfwCachedSource{
		Token:      token,
		SourceName: sourceName,
		GithubURL:  githubURL,
		Ref:        ref,
		ZipBytes:   zipBytes,
		Parsed:     proj,
		CreatedAt:  time.Now(),
	})

	// Ensure plugin & draft exist so the frontend can immediately open /workflows/:pluginId.
	err = s.db.Transaction(func(tx *gorm.DB) error {
		var existing WorkflowDraft
		if tx.First(&existing, "plugin_id = ?", pluginID).Error == nil {
			return nil
		}
		initial := Workflow{
			Manifest: Manifest{
				ID:          pluginID,
				Name:        pluginName,
				Version:     proj.Version,
				Description: proj.Description,
				Tasks:       []Action{},
				Display:     &DisplayConfig{Mode: "force_16_9", Width: 720, Height: 1280, Orientation: "landscape", PreserveNative: true},
			},
			Nodes: []WorkflowNode{},
		}
		if err := tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&Plugin{
			ID:    pluginID,
			Draft: encoded(initial.Manifest),
		}).Error; err != nil {
			return err
		}
		draft := WorkflowDraft{PluginID: pluginID}
		return persistWorkflow(tx, &draft, initial)
	})
	if report(c, err) {
		return
	}

	c.JSON(200, gin.H{
		"importToken":    token,
		"pluginId":       pluginID,
		"name":           pluginName,
		"version":        proj.Version,
		"githubUrl":      githubURL,
		"ref":            ref,
		"hasAgent":       len(proj.AgentFiles) > 0,
		"agentFileCount": len(proj.AgentFiles),
		"taskCount":      len(proj.TaskSummaries),
		"imageCount":     len(proj.Images),
		"groups":         proj.Groups,
	})
}

// REST: POST /api/v1/plugins/import-mfw/inspect
func (s *server) inspectMfwProject(c *gin.Context) {
	noStore(c)
	var in struct {
		ImportToken string `json:"importToken"`
		GithubURL   string `json:"githubUrl"`
		Ref         string `json:"ref"`
	}
	if err := c.ShouldBindJSON(&in); err != nil {
		fail(c, 400, "请求参数无效")
		return
	}
	cached, err := resolveMfwSource(c.Request.Context(), in.ImportToken, in.GithubURL, in.Ref)
	if err != nil {
		fail(c, 400, err.Error())
		return
	}
	proj := cached.Parsed
	c.JSON(200, mfwInspectResponse{
		ImportToken:    cached.Token,
		SuggestedID:    sanitizePluginID(cached.SourceName),
		Name:           proj.Name,
		Description:    proj.Description,
		Version:        proj.Version,
		HasAgent:       len(proj.AgentFiles) > 0,
		AgentEntry:     proj.AgentEntry,
		AgentFileCount: len(proj.AgentFiles),
		PipelineCount:  len(proj.PipelineNodes),
		ImageCount:     len(proj.Images),
		Groups:         proj.Groups,
		Tasks:          proj.TaskSummaries,
		Options:        proj.Options,
	})
}

func resolveMfwSource(ctx context.Context, token, githubURL, ref string) (*mfwCachedSource, error) {
	if strings.TrimSpace(token) != "" {
		if cached, ok := mfwCacheGet(token); ok {
			return cached, nil
		}
		if strings.TrimSpace(githubURL) == "" {
			return nil, errors.New("导入会话已过期，请重新提供 GitHub 地址或上传 ZIP")
		}
	}
	owner, repo, resolvedRef, err := parseGithubRepoSpec(githubURL, ref)
	if err != nil {
		return nil, err
	}
	body, actualRef, err := downloadGithubZip(ctx, owner, repo, resolvedRef)
	if err != nil {
		return nil, err
	}
	proj, err := parseMfwArchive(body)
	if err != nil {
		return nil, err
	}
	newToken := randomID()
	cached := &mfwCachedSource{
		Token:      newToken,
		SourceName: repo,
		GithubURL:  fmt.Sprintf("https://github.com/%s/%s", owner, repo),
		Ref:        actualRef,
		ZipBytes:   body,
		Parsed:     proj,
		CreatedAt:  time.Now(),
	}
	mfwCachePut(cached)
	return cached, nil
}
