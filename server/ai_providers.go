package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"sort"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

type AIProvider struct {
	ID        string    `gorm:"primaryKey" json:"id"`
	Name      string    `json:"name"`
	BaseURL   string    `json:"baseUrl"`
	APIKey    string    `json:"-"`
	UpdatedAt time.Time `json:"updatedAt"`
}

func (AIProvider) TableName() string { return "ai_providers" }

type aiProviderView struct {
	ID         string         `json:"id"`
	Name       string         `json:"name"`
	BaseURL    string         `json:"baseUrl"`
	HasAPIKey  bool           `json:"hasApiKey"`
	APIKeyHint string         `json:"apiKeyHint"`
	UpdatedAt  time.Time      `json:"updatedAt"`
	Models     []aiConfigView `json:"models"`
}

type aiModelInput struct {
	Name          string `json:"name"`
	Model         string `json:"model"`
	Vision        *bool  `json:"vision"`
	ContextWindow int    `json:"contextWindow"`
	MaxTokens     int    `json:"maxTokens"`
	IsDefault     bool   `json:"isDefault"`
}

func (p AIProvider) view(models []aiConfigView) aiProviderView {
	if models == nil {
		models = []aiConfigView{}
	}
	return aiProviderView{
		ID:         p.ID,
		Name:       p.Name,
		BaseURL:    p.BaseURL,
		HasAPIKey:  strings.TrimSpace(p.APIKey) != "",
		APIKeyHint: maskAPIKey(p.APIKey),
		UpdatedAt:  p.UpdatedAt,
		Models:     models,
	}
}

func validateAIModelInput(in *aiModelInput) string {
	in.Model = strings.TrimSpace(in.Model)
	in.Name = strings.TrimSpace(in.Name)
	if in.Model == "" || len(in.Model) > 120 {
		return "请填写模型名称（例如 qwen-vl-max、gpt-4o、glm-4v-plus）"
	}
	if in.Name == "" {
		in.Name = in.Model
	}
	if len(in.Name) > 80 {
		return "模型显示名称不能超过 80 字"
	}
	if in.ContextWindow != 0 && (in.ContextWindow < 4096 || in.ContextWindow > 4000000) {
		return "上下文窗口须为 4096 至 4000000"
	}
	if in.MaxTokens < 0 || (in.MaxTokens > 0 && (in.MaxTokens < 256 || in.MaxTokens > 262144)) {
		return "max_tokens 须留空（0 表示默认 16384）或在 256 至 262144 之间"
	}
	return ""
}

// ensureAIProvidersMigrated lazily migrates legacy ai_configs rows (provider_id = '')
// into ai_providers, grouping entries that share the same base_url and api_key.
func (s *server) ensureAIProvidersMigrated(ctx context.Context) error {
	var orphanCount int64
	if err := s.db.WithContext(ctx).Model(&AIConfig{}).Where("provider_id = ''").Count(&orphanCount).Error; err != nil {
		return err
	}
	if orphanCount == 0 {
		return nil
	}
	return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var orphans []AIConfig
		if err := tx.Where("provider_id = ''").Order("is_default DESC, updated_at DESC").Find(&orphans).Error; err != nil {
			return err
		}
		if len(orphans) == 0 {
			return nil
		}
		var existingProviders []AIProvider
		if err := tx.Order("updated_at DESC").Find(&existingProviders).Error; err != nil {
			return err
		}
		type provKey struct{ baseURL, apiKey string }
		byKey := make(map[provKey]string, len(existingProviders))
		for _, p := range existingProviders {
			k := provKey{strings.TrimRight(strings.TrimSpace(p.BaseURL), "/"), strings.TrimSpace(p.APIKey)}
			if _, exists := byKey[k]; !exists {
				byKey[k] = p.ID
			}
		}
		for _, cfg := range orphans {
			base := strings.TrimRight(strings.TrimSpace(cfg.BaseURL), "/")
			key := strings.TrimSpace(cfg.APIKey)
			k := provKey{base, key}
			pid, ok := byKey[k]
			if !ok {
				pid = randomID()
				pName := strings.TrimSpace(cfg.Name)
				if pName == "" {
					pName = base
				}
				prov := AIProvider{
					ID:        pid,
					Name:      pName,
					BaseURL:   base,
					APIKey:    key,
					UpdatedAt: cfg.UpdatedAt,
				}
				if err := tx.Create(&prov).Error; err != nil {
					return err
				}
				byKey[k] = pid
			}
			if err := tx.Model(&AIConfig{}).Where("id = ?", cfg.ID).Update("provider_id", pid).Error; err != nil {
				return err
			}
		}
		return nil
	})
}

func (s *server) loadProviderMap(ctx context.Context) (map[string]AIProvider, error) {
	var providers []AIProvider
	if err := s.db.WithContext(ctx).Find(&providers).Error; err != nil {
		return nil, err
	}
	m := make(map[string]AIProvider, len(providers))
	for _, p := range providers {
		m[p.ID] = p
	}
	return m, nil
}

func (s *server) listAIProviders(c *gin.Context) {
	noStore(c)
	ctx := c.Request.Context()
	if err := s.ensureAIProvidersMigrated(ctx); err != nil {
		internal(c, err)
		return
	}
	var providers []AIProvider
	if err := s.db.WithContext(ctx).Order("updated_at DESC").Find(&providers).Error; err != nil {
		internal(c, err)
		return
	}
	var rows []AIConfig
	if err := s.db.WithContext(ctx).Order("is_default DESC, updated_at DESC").Find(&rows).Error; err != nil {
		internal(c, err)
		return
	}
	provByID := make(map[string]AIProvider, len(providers))
	for _, p := range providers {
		provByID[p.ID] = p
	}
	modelsByProvider := make(map[string][]aiConfigView, len(providers))
	for _, r := range rows {
		pName := ""
		if p, ok := provByID[r.ProviderID]; ok {
			pName = p.Name
			r.BaseURL = p.BaseURL
			r.APIKey = p.APIKey
		}
		modelsByProvider[r.ProviderID] = append(modelsByProvider[r.ProviderID], r.viewWithProvider(pName))
	}
	out := make([]aiProviderView, 0, len(providers))
	for _, p := range providers {
		out = append(out, p.view(modelsByProvider[p.ID]))
	}
	c.JSON(200, gin.H{"providers": out})
}

func (s *server) saveAIProvider(c *gin.Context) {
	noStore(c)
	c.Request.Body = httpMax(c, 64<<10)
	var input struct {
		Name     string         `json:"name"`
		BaseURL  string         `json:"baseUrl"`
		APIKey   string         `json:"apiKey"`
		ClearKey bool           `json:"clearApiKey"`
		Models   []aiModelInput `json:"models"`
	}
	if c.ShouldBindJSON(&input) != nil {
		fail(c, 400, "AI 服务商配置参数无效")
		return
	}
	input.Name = strings.TrimSpace(input.Name)
	input.BaseURL = strings.TrimRight(strings.TrimSpace(input.BaseURL), "/")
	input.APIKey = strings.TrimSpace(input.APIKey)
	if input.Name == "" || len(input.Name) > 80 {
		fail(c, 400, "请填写 1-80 字的服务商名称")
		return
	}
	if !validAIBaseURL(input.BaseURL) || len(input.BaseURL) > 512 {
		fail(c, 400, "请填写有效的 http/https Base URL")
		return
	}
	if len(input.Models) > 50 {
		fail(c, 400, "单次最多添加 50 个模型")
		return
	}
	for i := range input.Models {
		if msg := validateAIModelInput(&input.Models[i]); msg != "" {
			fail(c, 400, msg)
			return
		}
	}
	id := strings.TrimSpace(c.Param("id"))
	var savedProvider AIProvider
	var savedModels []aiConfigView
	err := s.db.WithContext(c.Request.Context()).Transaction(func(tx *gorm.DB) error {
		now := time.Now()
		if id == "" {
			savedProvider = AIProvider{
				ID:        randomID(),
				Name:      input.Name,
				BaseURL:   input.BaseURL,
				APIKey:    input.APIKey,
				UpdatedAt: now,
			}
			if err := tx.Create(&savedProvider).Error; err != nil {
				return err
			}
		} else {
			if err := tx.First(&savedProvider, "id = ?", id).Error; err != nil {
				return err
			}
			savedProvider.Name = input.Name
			savedProvider.BaseURL = input.BaseURL
			if input.ClearKey {
				savedProvider.APIKey = ""
			} else if input.APIKey != "" {
				savedProvider.APIKey = input.APIKey
			}
			savedProvider.UpdatedAt = now
			if err := tx.Save(&savedProvider).Error; err != nil {
				return err
			}
			// Sync base_url and api_key to all child models so direct queries stay consistent.
			if err := tx.Model(&AIConfig{}).Where("provider_id = ?", savedProvider.ID).Updates(map[string]any{
				"base_url": savedProvider.BaseURL,
				"api_key":  savedProvider.APIKey,
			}).Error; err != nil {
				return err
			}
		}
		if len(input.Models) > 0 {
			var existingCount int64
			if err := tx.Model(&AIConfig{}).Count(&existingCount).Error; err != nil {
				return err
			}
			anyDefault := false
			for _, m := range input.Models {
				if m.IsDefault {
					anyDefault = true
					break
				}
			}
			if anyDefault {
				if err := tx.Model(&AIConfig{}).Where("is_default = true").Update("is_default", false).Error; err != nil {
					return err
				}
			}
			defaultAssigned := false
			for idx, m := range input.Models {
				vision := true
				if m.Vision != nil {
					vision = *m.Vision
				}
				isDef := false
				if m.IsDefault && !defaultAssigned {
					isDef = true
					defaultAssigned = true
				} else if !anyDefault && existingCount == 0 && idx == 0 {
					isDef = true
					defaultAssigned = true
				}
				cfg := AIConfig{
					ID:            randomID(),
					ProviderID:    savedProvider.ID,
					Name:          m.Name,
					BaseURL:       savedProvider.BaseURL,
					APIKey:        savedProvider.APIKey,
					Model:         m.Model,
					Vision:        vision,
					ContextWindow: m.ContextWindow,
					MaxTokens:     m.MaxTokens,
					IsDefault:     isDef,
					UpdatedAt:     now,
				}
				if err := tx.Create(&cfg).Error; err != nil {
					return err
				}
			}
		}
		var rows []AIConfig
		if err := tx.Where("provider_id = ?", savedProvider.ID).Order("is_default DESC, updated_at DESC").Find(&rows).Error; err != nil {
			return err
		}
		savedModels = make([]aiConfigView, 0, len(rows))
		for _, r := range rows {
			savedModels = append(savedModels, r.viewWithProvider(savedProvider.Name))
		}
		return nil
	})
	if report(c, err) {
		return
	}
	c.JSON(200, savedProvider.view(savedModels))
}

func (s *server) deleteAIProvider(c *gin.Context) {
	noStore(c)
	id := strings.TrimSpace(c.Param("id"))
	err := s.db.WithContext(c.Request.Context()).Transaction(func(tx *gorm.DB) error {
		var existing AIProvider
		if err := tx.First(&existing, "id = ?", id).Error; err != nil {
			return err
		}
		var hadDefault int64
		if err := tx.Model(&AIConfig{}).Where("provider_id = ? AND is_default = true", id).Count(&hadDefault).Error; err != nil {
			return err
		}
		if err := tx.Where("provider_id = ?", id).Delete(&AIConfig{}).Error; err != nil {
			return err
		}
		if err := tx.Delete(&existing).Error; err != nil {
			return err
		}
		if hadDefault > 0 {
			var next AIConfig
			if err := tx.Order("updated_at DESC").First(&next).Error; err == nil {
				_ = tx.Model(&AIConfig{}).Where("id = ?", next.ID).Update("is_default", true).Error
			}
		}
		return nil
	})
	if report(c, err) {
		return
	}
	c.Status(204)
}

func (s *server) addAIProviderModel(c *gin.Context) {
	noStore(c)
	c.Request.Body = httpMax(c, 32<<10)
	providerID := strings.TrimSpace(c.Param("id"))
	var input struct {
		Name          string         `json:"name"`
		Model         string         `json:"model"`
		Vision        *bool          `json:"vision"`
		ContextWindow int            `json:"contextWindow"`
		MaxTokens     int            `json:"maxTokens"`
		IsDefault     bool           `json:"isDefault"`
		Models        []aiModelInput `json:"models"`
	}
	if c.ShouldBindJSON(&input) != nil {
		fail(c, 400, "AI 模型参数无效")
		return
	}
	items := input.Models
	if len(items) == 0 {
		items = []aiModelInput{{
			Name:          input.Name,
			Model:         input.Model,
			Vision:        input.Vision,
			ContextWindow: input.ContextWindow,
			MaxTokens:     input.MaxTokens,
			IsDefault:     input.IsDefault,
		}}
	}
	if len(items) > 50 {
		fail(c, 400, "单次最多添加 50 个模型")
		return
	}
	for i := range items {
		if msg := validateAIModelInput(&items[i]); msg != "" {
			fail(c, 400, msg)
			return
		}
	}
	var created []aiConfigView
	err := s.db.WithContext(c.Request.Context()).Transaction(func(tx *gorm.DB) error {
		var prov AIProvider
		if err := tx.First(&prov, "id = ?", providerID).Error; err != nil {
			return err
		}
		var existingCount int64
		if err := tx.Model(&AIConfig{}).Count(&existingCount).Error; err != nil {
			return err
		}
		anyDefault := false
		for _, m := range items {
			if m.IsDefault {
				anyDefault = true
				break
			}
		}
		if anyDefault {
			if err := tx.Model(&AIConfig{}).Where("is_default = true").Update("is_default", false).Error; err != nil {
				return err
			}
		}
		now := time.Now()
		defaultAssigned := false
		created = make([]aiConfigView, 0, len(items))
		for idx, m := range items {
			vision := true
			if m.Vision != nil {
				vision = *m.Vision
			}
			isDef := false
			if m.IsDefault && !defaultAssigned {
				isDef = true
				defaultAssigned = true
			} else if !anyDefault && existingCount == 0 && idx == 0 {
				isDef = true
				defaultAssigned = true
			}
			cfg := AIConfig{
				ID:            randomID(),
				ProviderID:    prov.ID,
				Name:          m.Name,
				BaseURL:       prov.BaseURL,
				APIKey:        prov.APIKey,
				Model:         m.Model,
				Vision:        vision,
				ContextWindow: m.ContextWindow,
				MaxTokens:     m.MaxTokens,
				IsDefault:     isDef,
				UpdatedAt:     now,
			}
			if err := tx.Create(&cfg).Error; err != nil {
				return err
			}
			created = append(created, cfg.viewWithProvider(prov.Name))
		}
		_ = tx.Model(&AIProvider{}).Where("id = ?", prov.ID).Update("updated_at", now).Error
		return nil
	})
	if report(c, err) {
		return
	}
	if len(created) == 1 && len(input.Models) == 0 {
		c.JSON(200, created[0])
		return
	}
	c.JSON(200, gin.H{"models": created})
}

func aiModelsEndpointURL(baseURL string) string {
	trimmed := strings.TrimRight(strings.TrimSpace(baseURL), "/")
	trimmed = strings.TrimSuffix(trimmed, "/chat/completions")
	if strings.HasSuffix(trimmed, "/models") {
		return trimmed
	}
	return trimmed + "/models"
}

func (s *server) fetchAIProviderModels(c *gin.Context) {
	noStore(c)
	c.Request.Body = httpMax(c, 16<<10)
	var input struct {
		BaseURL string `json:"baseUrl"`
		APIKey  string `json:"apiKey"`
	}
	_ = c.ShouldBindJSON(&input)

	baseURL := strings.TrimRight(strings.TrimSpace(input.BaseURL), "/")
	apiKey := strings.TrimSpace(input.APIKey)

	if id := strings.TrimSpace(c.Param("id")); id != "" {
		var prov AIProvider
		if err := s.db.WithContext(c.Request.Context()).First(&prov, "id = ?", id).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				fail(c, 404, "指定的 AI 服务商不存在")
				return
			}
			internal(c, err)
			return
		}
		if baseURL == "" {
			baseURL = prov.BaseURL
		}
		if apiKey == "" {
			apiKey = prov.APIKey
		}
	}
	if !validAIBaseURL(baseURL) {
		fail(c, 400, "请先填写有效的 http/https Base URL")
		return
	}

	ctx, cancel := context.WithTimeout(c.Request.Context(), 15*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, aiModelsEndpointURL(baseURL), nil)
	if err != nil {
		fail(c, 400, "模型列表地址无效")
		return
	}
	if apiKey != "" {
		req.Header.Set("Authorization", "Bearer "+apiKey)
	}
	req.Header.Set("Accept", "application/json")
	resp, err := aiHTTPClient.Do(req)
	if err != nil {
		fail(c, 502, fmt.Sprintf("拉取模型列表失败：%v", err))
		return
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		fail(c, 502, "读取模型列表响应失败")
		return
	}
	if resp.StatusCode >= 400 {
		msg := strings.TrimSpace(string(body))
		if len(msg) > 200 {
			msg = msg[:200] + "…"
		}
		fail(c, 502, fmt.Sprintf("拉取模型列表失败（HTTP %d）：%s", resp.StatusCode, msg))
		return
	}
	var parsed struct {
		Data []struct {
			ID string `json:"id"`
		} `json:"data"`
		Models []struct {
			ID   string `json:"id"`
			Name string `json:"name"`
		} `json:"models"`
	}
	if err := json.Unmarshal(body, &parsed); err != nil {
		fail(c, 502, "模型列表响应格式不兼容 OpenAI /models 协议")
		return
	}
	seen := make(map[string]struct{})
	models := make([]string, 0, len(parsed.Data)+len(parsed.Models))
	for _, item := range parsed.Data {
		id := strings.TrimSpace(item.ID)
		if id != "" {
			if _, ok := seen[id]; !ok {
				seen[id] = struct{}{}
				models = append(models, id)
			}
		}
	}
	for _, item := range parsed.Models {
		id := strings.TrimSpace(item.ID)
		if id == "" {
			id = strings.TrimSpace(item.Name)
		}
		if id != "" {
			if _, ok := seen[id]; !ok {
				seen[id] = struct{}{}
				models = append(models, id)
			}
		}
	}
	sort.Strings(models)
	c.JSON(200, gin.H{"models": models})
}
