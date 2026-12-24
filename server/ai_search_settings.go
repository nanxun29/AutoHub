package main

import (
	"context"
	"errors"
	"net/url"
	"os"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

const aiSearchSettingsSchema = `CREATE TABLE IF NOT EXISTS ai_search_settings (
    id integer PRIMARY KEY CHECK (id = 1),
    search_order text NOT NULL DEFAULT 'tavily,searxng,bing,wikipedia,native',
    tavily_api_key text NOT NULL DEFAULT '',
    searxng_url text NOT NULL DEFAULT '',
    updated_at timestamptz NOT NULL DEFAULT now()
)`

var validSearchEngines = map[string]bool{
	"tavily":    true,
	"searxng":   true,
	"bing":      true,
	"wikipedia": true,
	"native":    true,
}

var defaultSearchEngineOrder = []string{"tavily", "searxng", "bing", "wikipedia", "native"}

type AISearchSettings struct {
	ID           int       `gorm:"primaryKey" json:"-"`
	SearchOrder  string    `gorm:"column:search_order" json:"-"`
	TavilyAPIKey string    `gorm:"column:tavily_api_key" json:"-"`
	SearxngURL   string    `gorm:"column:searxng_url" json:"-"`
	UpdatedAt    time.Time `json:"updatedAt"`
}

func (AISearchSettings) TableName() string { return "ai_search_settings" }

type effectiveSearchConfig struct {
	Order        []string
	TavilyAPIKey string
	SearxngURL   string
	HasRecord    bool
	Record       AISearchSettings
}

func normalizeSearchOrderList(items []string) []string {
	seen := map[string]bool{}
	out := make([]string, 0, len(items))
	for _, raw := range items {
		eng := strings.ToLower(strings.TrimSpace(raw))
		if !validSearchEngines[eng] || seen[eng] {
			continue
		}
		seen[eng] = true
		out = append(out, eng)
	}
	return out
}

func parseSearchOrderString(raw string) []string {
	if strings.TrimSpace(raw) == "" {
		return []string{}
	}
	return normalizeSearchOrderList(strings.Split(raw, ","))
}

func resolveAISearchConfig(ctx context.Context, db *gorm.DB) effectiveSearchConfig {
	res := effectiveSearchConfig{
		Order:        append([]string(nil), defaultSearchEngineOrder...),
		TavilyAPIKey: strings.TrimSpace(os.Getenv("TAVILY_API_KEY")),
		SearxngURL:   strings.TrimRight(strings.TrimSpace(os.Getenv("SEARXNG_URL")), "/"),
	}
	if envOrder := strings.TrimSpace(os.Getenv("AUTOHUB_SEARCH_ORDER")); envOrder != "" {
		if parsed := parseSearchOrderString(envOrder); len(parsed) > 0 {
			res.Order = parsed
		}
	}
	if db == nil {
		return res
	}
	var rec AISearchSettings
	err := db.WithContext(ctx).First(&rec, "id = 1").Error
	if err != nil {
		return res
	}
	res.HasRecord = true
	res.Record = rec
	res.Order = parseSearchOrderString(rec.SearchOrder)
	if strings.TrimSpace(rec.TavilyAPIKey) != "" {
		res.TavilyAPIKey = strings.TrimSpace(rec.TavilyAPIKey)
	}
	if strings.TrimSpace(rec.SearxngURL) != "" {
		res.SearxngURL = strings.TrimRight(strings.TrimSpace(rec.SearxngURL), "/")
	}
	return res
}

func buildAISearchConfigView(eff effectiveSearchConfig) gin.H {
	dbTavily := strings.TrimSpace(eff.Record.TavilyAPIKey)
	envTavily := strings.TrimSpace(os.Getenv("TAVILY_API_KEY"))
	dbSearxng := strings.TrimRight(strings.TrimSpace(eff.Record.SearxngURL), "/")
	envSearxng := strings.TrimRight(strings.TrimSpace(os.Getenv("SEARXNG_URL")), "/")
	return gin.H{
		"order":            eff.Order,
		"hasTavilyApiKey":  dbTavily != "",
		"tavilyApiKeyHint": maskAPIKey(dbTavily),
		"tavilyFromEnv":    dbTavily == "" && envTavily != "",
		"searxngUrl":       dbSearxng,
		"searxngFromEnv":   dbSearxng == "" && envSearxng != "",
		"searxngEnvUrl":    envSearxng,
		"updatedAt":        eff.Record.UpdatedAt,
	}
}

func (s *server) getAISearchConfig(c *gin.Context) {
	noStore(c)
	eff := resolveAISearchConfig(c.Request.Context(), s.db)
	c.JSON(200, buildAISearchConfigView(eff))
}

func (s *server) saveAISearchConfig(c *gin.Context) {
	noStore(c)
	c.Request.Body = httpMax(c, 32<<10)
	var input struct {
		Order             []string `json:"order"`
		TavilyAPIKey      *string  `json:"tavilyApiKey"`
		ClearTavilyAPIKey bool     `json:"clearTavilyApiKey"`
		SearxngURL        string   `json:"searxngUrl"`
	}
	if c.ShouldBindJSON(&input) != nil {
		fail(c, 400, "搜索配置格式无效")
		return
	}
	order := normalizeSearchOrderList(input.Order)
	searxngURL := strings.TrimRight(strings.TrimSpace(input.SearxngURL), "/")
	if searxngURL != "" {
		u, err := url.Parse(searxngURL)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
			fail(c, 400, "SearXNG 地址须为有效的 http:// 或 https:// URL")
			return
		}
	}

	db := s.db.WithContext(c.Request.Context())
	var existing AISearchSettings
	err := db.First(&existing, "id = 1").Error
	if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
		report(c, err)
		return
	}
	tavilyKey := existing.TavilyAPIKey
	if input.ClearTavilyAPIKey {
		tavilyKey = ""
	} else if input.TavilyAPIKey != nil && strings.TrimSpace(*input.TavilyAPIKey) != "" {
		tavilyKey = strings.TrimSpace(*input.TavilyAPIKey)
	}

	rec := AISearchSettings{
		ID:           1,
		SearchOrder:  strings.Join(order, ","),
		TavilyAPIKey: tavilyKey,
		SearxngURL:   searxngURL,
		UpdatedAt:    time.Now(),
	}
	if err := db.Clauses(clause.OnConflict{
		Columns:   []clause.Column{{Name: "id"}},
		DoUpdates: clause.AssignmentColumns([]string{"search_order", "tavily_api_key", "searxng_url", "updated_at"}),
	}).Create(&rec).Error; report(c, err) {
		return
	}
	eff := resolveAISearchConfig(c.Request.Context(), s.db)
	c.JSON(200, buildAISearchConfigView(eff))
}

func (s *server) testAISearchConfig(c *gin.Context) {
	noStore(c)
	c.Request.Body = httpMax(c, 16<<10)
	var input struct {
		Query             string   `json:"query"`
		Order             []string `json:"order"`
		TavilyAPIKey      string   `json:"tavilyApiKey"`
		ClearTavilyAPIKey bool     `json:"clearTavilyApiKey"`
		SearxngURL        *string  `json:"searxngUrl"`
	}
	_ = c.ShouldBindJSON(&input)
	q := strings.TrimSpace(input.Query)
	if q == "" {
		q = "Android ADB"
	}
	eff := resolveAISearchConfig(c.Request.Context(), s.db)
	if input.Order != nil {
		eff.Order = normalizeSearchOrderList(input.Order)
	}
	if input.ClearTavilyAPIKey {
		eff.TavilyAPIKey = ""
	} else if strings.TrimSpace(input.TavilyAPIKey) != "" {
		eff.TavilyAPIKey = strings.TrimSpace(input.TavilyAPIKey)
	}
	if input.SearxngURL != nil {
		eff.SearxngURL = strings.TrimRight(strings.TrimSpace(*input.SearxngURL), "/")
	}

	var aiCfg AIConfig
	_ = s.db.WithContext(c.Request.Context()).Order("is_default DESC, updated_at DESC").First(&aiCfg).Error

	type engineResult struct {
		Engine    string `json:"engine"`
		OK        bool   `json:"ok"`
		LatencyMs int64  `json:"latencyMs"`
		Count     int    `json:"count,omitempty"`
		Error     string `json:"error,omitempty"`
	}
	results := make([]engineResult, 0, len(eff.Order))
	anyOK := false
	for _, engine := range eff.Order {
		start := time.Now()
		hits, err := querySearchEngine(c.Request.Context(), engine, q, eff, aiCfg)
		latency := time.Since(start).Milliseconds()
		if err != nil {
			results = append(results, engineResult{
				Engine:    engine,
				OK:        false,
				LatencyMs: latency,
				Error:     err.Error(),
			})
			continue
		}
		if len(hits) == 0 {
			results = append(results, engineResult{
				Engine:    engine,
				OK:        false,
				LatencyMs: latency,
				Error:     "返回结果为空",
			})
			continue
		}
		anyOK = true
		results = append(results, engineResult{
			Engine:    engine,
			OK:        true,
			LatencyMs: latency,
			Count:     len(hits),
		})
	}
	c.JSON(200, gin.H{"ok": anyOK, "results": results})
}
