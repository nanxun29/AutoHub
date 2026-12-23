package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"
)

var secretQuery = regexp.MustCompile(`(?i)(bearer\s|sk-[\w-]{10}|password|api[_-]?key|token=|://[^/ ]+@|[\w.+-]+@[\w.-]+\.)`)

type searchHit struct{ Title, URL, Content string }

func (w *assistWorkspace) web(ctx context.Context, q string) (string, error) {
	if q == "" || len(q) > 512 || secretQuery.MatchString(q) {
		return "", errors.New("请改用简短且不含凭据的公开关键词")
	}
	cfg := resolveAISearchConfig(ctx, w.db)
	if len(cfg.Order) == 0 {
		return "", errors.New("未启用任何联网搜索渠道，请在 AI 设置中开启并配置")
	}
	seen := map[string]bool{}
	empty := false
	for _, engine := range cfg.Order {
		engine = strings.TrimSpace(engine)
		if seen[engine] {
			continue
		}
		seen[engine] = true
		if time.Now().Before(w.cooldown[engine]) {
			continue
		}
		endpoint, key, body := "", "", map[string]any(nil)
		switch engine {
		case "tavily":
			key = cfg.TavilyAPIKey
			if key == "" {
				continue
			}
			endpoint = "https://api.tavily.com/search"
			body = map[string]any{"query": q, "max_results": 5}
		case "searxng":
			base := cfg.SearxngURL
			if base == "" {
				continue
			}
			endpoint = base + "/search?format=json&q=" + url.QueryEscape(q)
		case "wikipedia":
			endpoint = "https://zh.wikipedia.org/w/api.php?action=opensearch&format=json&limit=5&search=" + url.QueryEscape(q)
		case "native":
			if strings.TrimSpace(w.cfg.BaseURL) == "" {
				continue
			}
			endpoint = strings.TrimSuffix(aiEndpointURL(w.cfg.BaseURL), "/chat/completions") + "/responses"
			key = w.cfg.APIKey
			body = map[string]any{"model": w.cfg.Model, "input": q, "tools": []any{map[string]string{"type": "web_search"}}, "tool_choice": "required", "store": false}
		default:
			continue
		}
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		w.emit("status", map[string]any{"stage": "正在搜索 · " + engine + " · " + q})
		sub, cancel := context.WithTimeout(ctx, 15*time.Second)
		hits, err := requestSearch(sub, engine, endpoint, key, body)
		cancel()
		if err != nil {
			if w.cooldown == nil {
				w.cooldown = map[string]time.Time{}
			}
			w.cooldown[engine] = time.Now().Add(time.Minute)
			continue
		}
		if len(hits) == 0 {
			empty = true
			continue
		}
		var b strings.Builder
		for _, h := range hits {
			u, e := url.Parse(h.URL)
			if e != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https") {
				continue
			}
			b.WriteString("[" + engine + "] " + h.Title + " " + h.URL + "\n" + h.Content + "\n")
			if b.Len() > 8000 {
				break
			}
		}
		if b.Len() > 0 {
			return b.String(), nil
		}
	}
	if empty {
		return "检索成功但无匹配结果，可换用其他关键词", nil
	}
	return "", errors.New("联网搜索渠道均不可用，请检查配置。不能将未验证资料作为搜索结果")
}

func requestSearch(ctx context.Context, engine, endpoint, key string, body map[string]any) ([]searchHit, error) {
	method := "GET"
	var reader io.Reader
	if body != nil {
		method = "POST"
		raw, _ := json.Marshal(body)
		reader = bytes.NewReader(raw)
	}
	req, err := http.NewRequestWithContext(ctx, method, endpoint, reader)
	if err != nil {
		return nil, err
	}
	if key != "" {
		req.Header.Set("Authorization", "Bearer "+key)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", "AutoHub/1.0 (https://github.com/nanxun29/AutoHub)")
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	if res.StatusCode != 200 {
		return nil, errors.New(res.Status)
	}
	dec := json.NewDecoder(io.LimitReader(res.Body, 2<<20))
	var hits []searchHit
	if engine == "wikipedia" {
		var v []json.RawMessage
		var titles, links []string
		if dec.Decode(&v) != nil || len(v) != 4 || json.Unmarshal(v[1], &titles) != nil || json.Unmarshal(v[3], &links) != nil || len(titles) != len(links) {
			return nil, errors.New("搜索响应无效")
		}
		for i, title := range titles {
			hits = append(hits, searchHit{title, links[i], ""})
		}
		return hits, nil
	}
	var result struct {
		Results []searchHit
		Output  []struct {
			Content []struct {
				Text        string
				Annotations []searchHit
			}
		}
	}
	if err := dec.Decode(&result); err != nil {
		return nil, err
	}
	if engine == "native" {
		for _, o := range result.Output {
			for _, part := range o.Content {
				for _, a := range part.Annotations {
					a.Content = part.Text
					hits = append(hits, a)
					part.Text = ""
				}
			}
		}
		if len(hits) > 0 {
			return hits, nil
		}
	}
	if result.Results == nil {
		return nil, errors.New("缺少搜索结果")
	}
	return result.Results, nil
}
