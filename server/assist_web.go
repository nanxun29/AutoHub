package main

import (
	"bytes"
	"context"
	"encoding/json"
	"encoding/xml"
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

func querySearchEngine(ctx context.Context, engine, q string, cfg effectiveSearchConfig, aiCfg AIConfig) ([]searchHit, error) {
	endpoint, key, body := "", "", map[string]any(nil)
	switch engine {
	case "tavily":
		key = cfg.TavilyAPIKey
		if key == "" {
			return nil, errors.New("未配置 Tavily API Key")
		}
		endpoint = "https://api.tavily.com/search"
		body = map[string]any{"query": q, "max_results": 5}
	case "searxng":
		base := cfg.SearxngURL
		if base == "" {
			return nil, errors.New("未配置 SearXNG 服务地址")
		}
		endpoint = base + "/search?format=json&q=" + url.QueryEscape(q)
	case "bing":
		endpoint = "https://cn.bing.com/search?format=rss&q=" + url.QueryEscape(q)
	case "wikipedia":
		endpoint = "https://zh.wikipedia.org/w/api.php?action=opensearch&format=json&limit=5&search=" + url.QueryEscape(q)
	case "native":
		if strings.TrimSpace(aiCfg.BaseURL) == "" {
			return nil, errors.New("未配置默认 AI 模型")
		}
		endpoint = strings.TrimSuffix(aiEndpointURL(aiCfg.BaseURL), "/chat/completions") + "/responses"
		key = aiCfg.APIKey
		body = map[string]any{"model": aiCfg.Model, "input": q, "tools": []any{map[string]string{"type": "web_search"}}, "tool_choice": "required", "store": false}
	default:
		return nil, errors.New("未知搜索渠道")
	}
	sub, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	return requestSearch(sub, engine, endpoint, key, body)
}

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
		if (engine == "tavily" && cfg.TavilyAPIKey == "") ||
			(engine == "searxng" && cfg.SearxngURL == "") ||
			(engine == "native" && strings.TrimSpace(w.cfg.BaseURL) == "") {
			continue
		}
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		w.emit("status", map[string]any{"stage": "正在搜索 · " + engine + " · " + q})
		hits, err := querySearchEngine(ctx, engine, q, cfg, w.cfg)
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
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	req.Header.Set("User-Agent", "Mozilla/5.0 (compatible; AutoHub/1.0)")
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	if res.StatusCode != 200 {
		return nil, errors.New(res.Status)
	}
	limited := io.LimitReader(res.Body, 2<<20)
	if engine == "bing" {
		var rss struct {
			Channel struct {
				Items []struct {
					Title       string `xml:"title"`
					Link        string `xml:"link"`
					Description string `xml:"description"`
				} `xml:"item"`
			} `xml:"channel"`
		}
		if err := xml.NewDecoder(limited).Decode(&rss); err != nil {
			return nil, errors.New("Bing RSS 响应解析失败")
		}
		hits := make([]searchHit, 0, min(5, len(rss.Channel.Items)))
		for _, item := range rss.Channel.Items {
			link := strings.TrimSpace(item.Link)
			title := strings.TrimSpace(item.Title)
			if link == "" || title == "" {
				continue
			}
			hits = append(hits, searchHit{
				Title:   title,
				URL:     link,
				Content: strings.TrimSpace(item.Description),
			})
			if len(hits) >= 5 {
				break
			}
		}
		return hits, nil
	}
	dec := json.NewDecoder(limited)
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
