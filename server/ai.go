package main

import (
	"bufio"
	"bytes"
	"context"
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/draw"
	_ "image/jpeg"
	"image/png"
	"io"
	"math"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

type AIConfig struct {
	ID            string    `gorm:"primaryKey" json:"id"`
	ProviderID    string    `json:"providerId"`
	Name          string    `json:"name"`
	BaseURL       string    `json:"baseUrl"`
	APIKey        string    `json:"-"`
	Model         string    `json:"model"`
	Vision        bool      `json:"vision"`
	ContextWindow int       `json:"contextWindow"`
	MaxTokens     int       `json:"maxTokens,omitempty"`
	IsDefault     bool      `json:"isDefault"`
	UpdatedAt     time.Time `json:"updatedAt"`
}

func (AIConfig) TableName() string { return "ai_configs" }

type aiConfigView struct {
	ID            string    `json:"id"`
	ProviderID    string    `json:"providerId"`
	ProviderName  string    `json:"providerName,omitempty"`
	Name          string    `json:"name"`
	BaseURL       string    `json:"baseUrl"`
	HasAPIKey     bool      `json:"hasApiKey"`
	APIKeyHint    string    `json:"apiKeyHint"`
	Model         string    `json:"model"`
	Vision        bool      `json:"vision"`
	ContextWindow int       `json:"contextWindow"`
	MaxTokens     int       `json:"maxTokens,omitempty"`
	IsDefault     bool      `json:"isDefault"`
	UpdatedAt     time.Time `json:"updatedAt"`
}

func maskAPIKey(key string) string {
	key = strings.TrimSpace(key)
	if key == "" {
		return ""
	}
	if len(key) <= 8 {
		return "****"
	}
	return key[:4] + "..." + key[len(key)-4:]
}

func (c AIConfig) view() aiConfigView {
	return c.viewWithProvider("")
}

func (c AIConfig) viewWithProvider(providerName string) aiConfigView {
	return aiConfigView{
		ID:            c.ID,
		ProviderID:    c.ProviderID,
		ProviderName:  providerName,
		Name:          c.Name,
		BaseURL:       c.BaseURL,
		HasAPIKey:     strings.TrimSpace(c.APIKey) != "",
		APIKeyHint:    maskAPIKey(c.APIKey),
		Model:         c.Model,
		Vision:        c.Vision,
		MaxTokens:     c.MaxTokens,
		ContextWindow: c.ContextWindow,
		IsDefault:     c.IsDefault,
		UpdatedAt:     c.UpdatedAt,
	}
}

func validAIBaseURL(raw string) bool {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Host == "" {
		return false
	}
	return u.Scheme == "http" || u.Scheme == "https"
}

func (s *server) listAIConfigs(c *gin.Context) {
	noStore(c)
	ctx := c.Request.Context()
	if err := s.ensureAIProvidersMigrated(ctx); err != nil {
		internal(c, err)
		return
	}
	var rows []AIConfig
	if err := s.db.WithContext(ctx).Order("is_default DESC, updated_at DESC").Find(&rows).Error; err != nil {
		internal(c, err)
		return
	}
	provMap, err := s.loadProviderMap(ctx)
	if err != nil {
		internal(c, err)
		return
	}
	out := make([]aiConfigView, 0, len(rows))
	for _, r := range rows {
		pName := ""
		if p, ok := provMap[r.ProviderID]; ok {
			pName = p.Name
			r.BaseURL = p.BaseURL
			r.APIKey = p.APIKey
		}
		out = append(out, r.viewWithProvider(pName))
	}
	c.JSON(200, gin.H{"configs": out})
}

func (s *server) saveAIConfig(c *gin.Context) {
	noStore(c)
	c.Request.Body = httpMax(c, 32<<10)
	var input struct {
		ProviderID    string `json:"providerId"`
		Name          string `json:"name"`
		BaseURL       string `json:"baseUrl"`
		APIKey        string `json:"apiKey"`
		ClearKey      bool   `json:"clearApiKey"`
		Model         string `json:"model"`
		Vision        *bool  `json:"vision"`
		ContextWindow int    `json:"contextWindow"`
		MaxTokens     int    `json:"maxTokens"`
		IsDefault     bool   `json:"isDefault"`
	}
	if c.ShouldBindJSON(&input) != nil {
		fail(c, 400, "AI 模型配置参数无效")
		return
	}
	input.ProviderID = strings.TrimSpace(input.ProviderID)
	input.Name = strings.TrimSpace(input.Name)
	input.BaseURL = strings.TrimRight(strings.TrimSpace(input.BaseURL), "/")
	input.Model = strings.TrimSpace(input.Model)
	input.APIKey = strings.TrimSpace(input.APIKey)
	if input.Model == "" || len(input.Model) > 120 {
		fail(c, 400, "请填写模型名称（例如 qwen-vl-max、gpt-4o、glm-4v-plus）")
		return
	}
	if input.Name == "" {
		input.Name = input.Model
	}
	if len(input.Name) > 80 {
		fail(c, 400, "请填写 1-80 字的配置名称")
		return
	}
	if input.ContextWindow != 0 && (input.ContextWindow < 4096 || input.ContextWindow > 4000000) {
		fail(c, 400, "上下文窗口须为 4096 至 4000000")
		return
	}
	if input.MaxTokens < 0 || (input.MaxTokens > 0 && (input.MaxTokens < 256 || input.MaxTokens > 262144)) {
		fail(c, 400, "max_tokens 须留空（0 表示默认 16384）或在 256 至 262144 之间")
		return
	}
	vision := true
	if input.Vision != nil {
		vision = *input.Vision
	}
	id := strings.TrimSpace(c.Param("id"))
	if id == "" && input.ProviderID == "" && (!validAIBaseURL(input.BaseURL) || len(input.BaseURL) > 512) {
		fail(c, 400, "请填写有效的 http/https Base URL")
		return
	}
	if input.BaseURL != "" && (!validAIBaseURL(input.BaseURL) || len(input.BaseURL) > 512) {
		fail(c, 400, "请填写有效的 http/https Base URL")
		return
	}
	var saved AIConfig
	var providerName string
	err := s.db.WithContext(c.Request.Context()).Transaction(func(tx *gorm.DB) error {
		var count int64
		if err := tx.Model(&AIConfig{}).Count(&count).Error; err != nil {
			return err
		}
		if id == "" {
			var prov AIProvider
			if input.ProviderID != "" {
				if err := tx.First(&prov, "id = ?", input.ProviderID).Error; err != nil {
					return err
				}
			} else {
				// Legacy POST /ai/configs: reuse matching provider by (base_url, api_key) or create one.
				if err := tx.Where("base_url = ? AND api_key = ?", input.BaseURL, input.APIKey).First(&prov).Error; err != nil {
					if !errors.Is(err, gorm.ErrRecordNotFound) {
						return err
					}
					prov = AIProvider{
						ID:        randomID(),
						Name:      input.Name,
						BaseURL:   input.BaseURL,
						APIKey:    input.APIKey,
						UpdatedAt: time.Now(),
					}
					if err := tx.Create(&prov).Error; err != nil {
						return err
					}
				}
			}
			providerName = prov.Name
			saved = AIConfig{
				ID:            randomID(),
				ProviderID:    prov.ID,
				Name:          input.Name,
				BaseURL:       prov.BaseURL,
				APIKey:        prov.APIKey,
				Model:         input.Model,
				Vision:        vision,
				MaxTokens:     input.MaxTokens,
				ContextWindow: input.ContextWindow,
				IsDefault:     input.IsDefault || count == 0,
				UpdatedAt:     time.Now(),
			}
			if saved.IsDefault {
				if err := tx.Model(&AIConfig{}).Where("is_default = true").Update("is_default", false).Error; err != nil {
					return err
				}
			}
			return tx.Create(&saved).Error
		}
		if err := tx.First(&saved, "id = ?", id).Error; err != nil {
			return err
		}
		saved.Name = input.Name
		saved.Model = input.Model
		saved.Vision = vision
		saved.MaxTokens = input.MaxTokens
		saved.ContextWindow = input.ContextWindow
		if input.ProviderID != "" && input.ProviderID != saved.ProviderID {
			var prov AIProvider
			if err := tx.First(&prov, "id = ?", input.ProviderID).Error; err != nil {
				return err
			}
			saved.ProviderID = prov.ID
			saved.BaseURL = prov.BaseURL
			saved.APIKey = prov.APIKey
			providerName = prov.Name
		} else if saved.ProviderID != "" {
			var prov AIProvider
			if err := tx.First(&prov, "id = ?", saved.ProviderID).Error; err == nil {
				providerName = prov.Name
				// If caller explicitly passed baseUrl/apiKey/clearApiKey (legacy PUT /ai/configs/:id),
				// keep provider and sibling models in sync only when baseUrl/key changed.
				if input.BaseURL != "" {
					saved.BaseURL = input.BaseURL
				} else {
					saved.BaseURL = prov.BaseURL
				}
				if input.ClearKey {
					saved.APIKey = ""
				} else if input.APIKey != "" {
					saved.APIKey = input.APIKey
				} else {
					saved.APIKey = prov.APIKey
				}
			}
		} else {
			if input.BaseURL != "" {
				saved.BaseURL = input.BaseURL
			}
			if input.ClearKey {
				saved.APIKey = ""
			} else if input.APIKey != "" {
				saved.APIKey = input.APIKey
			}
		}
		saved.UpdatedAt = time.Now()
		if input.IsDefault {
			if err := tx.Model(&AIConfig{}).Where("id <> ? AND is_default = true", saved.ID).Update("is_default", false).Error; err != nil {
				return err
			}
			saved.IsDefault = true
		} else if saved.IsDefault && count > 1 {
			saved.IsDefault = false
		}
		return tx.Save(&saved).Error
	})
	if report(c, err) {
		return
	}
	c.JSON(200, saved.viewWithProvider(providerName))
}

func (s *server) deleteAIConfig(c *gin.Context) {
	noStore(c)
	id := strings.TrimSpace(c.Param("id"))
	err := s.db.WithContext(c.Request.Context()).Transaction(func(tx *gorm.DB) error {
		var existing AIConfig
		if err := tx.First(&existing, "id = ?", id).Error; err != nil {
			return err
		}
		if err := tx.Delete(&existing).Error; err != nil {
			return err
		}
		if existing.IsDefault {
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

func (s *server) hydrateAIConfigProvider(ctx context.Context, cfg *AIConfig) {
	if cfg == nil || strings.TrimSpace(cfg.ProviderID) == "" {
		return
	}
	var prov AIProvider
	if err := s.db.WithContext(ctx).First(&prov, "id = ?", cfg.ProviderID).Error; err == nil {
		cfg.BaseURL = prov.BaseURL
		cfg.APIKey = prov.APIKey
	}
}

func (s *server) resolveAIConfig(ctx context.Context, configID string, preferVision bool) (AIConfig, error) {
	var cfg AIConfig
	id := strings.TrimSpace(configID)
	if id != "" {
		if err := s.db.WithContext(ctx).First(&cfg, "id = ?", id).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return cfg, badRequest("指定的 AI 模型配置不存在")
			}
			return cfg, err
		}
		s.hydrateAIConfigProvider(ctx, &cfg)
		return cfg, nil
	}
	q := s.db.WithContext(ctx).Order("is_default DESC, updated_at DESC")
	if preferVision {
		if err := q.Where("vision = true").First(&cfg).Error; err == nil {
			s.hydrateAIConfigProvider(ctx, &cfg)
			return cfg, nil
		}
	}
	if err := s.db.WithContext(ctx).Order("is_default DESC, updated_at DESC").First(&cfg).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return cfg, badRequest("尚未配置 AI 模型，请先前往「AI 模型」页添加配置")
		}
		return cfg, err
	}
	s.hydrateAIConfigProvider(ctx, &cfg)
	return cfg, nil
}

type aiWireToolFunction struct {
	Name      string `json:"name"`
	Arguments string `json:"arguments"`
}

type aiWireToolCall struct {
	ID       string             `json:"id"`
	Type     string             `json:"type"`
	Function aiWireToolFunction `json:"function"`
}

type aiToolFunctionSchema struct {
	Name        string         `json:"name"`
	Description string         `json:"description"`
	Parameters  map[string]any `json:"parameters"`
}

type aiToolDefinition struct {
	Type     string               `json:"type"`
	Function aiToolFunctionSchema `json:"function"`
}

type aiChatMessage struct {
	Role             string           `json:"role"`
	Content          any              `json:"content,omitempty"`
	ReasoningContent string           `json:"reasoning_content,omitempty"`
	ToolCalls        []aiWireToolCall `json:"tool_calls,omitempty"`
	ToolCallID       string           `json:"tool_call_id,omitempty"`
	Name             string           `json:"name,omitempty"`
}

type aiChatTurnResult struct {
	PromptTokens int
	Content      string
	Reasoning    string
	ToolCalls    []aiWireToolCall
	FinishReason string
}

func aiEndpointURL(baseURL string) string {
	trimmed := strings.TrimRight(strings.TrimSpace(baseURL), "/")
	if strings.HasSuffix(trimmed, "/chat/completions") {
		return trimmed
	}
	return trimmed + "/chat/completions"
}

var aiHTTPClient = &http.Client{}

func callChatCompletion(ctx context.Context, cfg AIConfig, messages []aiChatMessage, maxTokens int, temperature float64) (string, error) {
	payload := map[string]any{
		"model":       cfg.Model,
		"messages":    messages,
		"temperature": temperature,
	}
	if maxTokens > 0 {
		payload["max_tokens"] = maxTokens
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return "", err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, aiEndpointURL(cfg.BaseURL), bytes.NewReader(body))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/json")
	if key := strings.TrimSpace(cfg.APIKey); key != "" {
		req.Header.Set("Authorization", "Bearer "+key)
	}
	resp, err := aiHTTPClient.Do(req)
	if err != nil {
		return "", &modelTransportError{err}
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 2<<20))
	if err != nil {
		return "", fmt.Errorf("读取模型响应失败：%w", err)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		snippet := strings.TrimSpace(string(raw))
		if len(snippet) > 300 {
			snippet = snippet[:300]
		}
		return "", &modelHTTPError{resp.StatusCode, resp.Header.Get("Retry-After"), snippet}
	}
	var parsed struct {
		Choices []struct {
			Message struct {
				Content any `json:"content"`
			} `json:"message"`
		} `json:"choices"`
		Error *struct {
			Message string `json:"message"`
		} `json:"error"`
	}
	if err := json.Unmarshal(raw, &parsed); err != nil {
		return "", fmt.Errorf("模型返回 JSON 无法解析：%w", err)
	}
	if parsed.Error != nil && parsed.Error.Message != "" {
		return "", &modelHTTPError{body: parsed.Error.Message}
	}
	if len(parsed.Choices) == 0 {
		return "", errors.New("模型未返回任何候选内容")
	}
	switch v := parsed.Choices[0].Message.Content.(type) {
	case string:
		return strings.TrimSpace(v), nil
	case []any:
		var parts []string
		for _, item := range v {
			if obj, ok := item.(map[string]any); ok {
				if txt, ok := obj["text"].(string); ok {
					parts = append(parts, txt)
				}
			}
		}
		return strings.TrimSpace(strings.Join(parts, "\n")), nil
	default:
		return "", errors.New("模型返回内容格式不支持")
	}
}

var aiStreamHTTPClient = &http.Client{
	Transport: &http.Transport{
		Proxy:              http.ProxyFromEnvironment,
		DisableCompression: true,
	},
}

func extractContentString(content any) string {
	switch v := content.(type) {
	case string:
		return v
	case []any:
		var parts []string
		for _, item := range v {
			if obj, ok := item.(map[string]any); ok {
				if txt, ok := obj["text"].(string); ok {
					parts = append(parts, txt)
				}
			}
		}
		return strings.Join(parts, "")
	default:
		return ""
	}
}

type aiToolCallDelta struct {
	Index    *int    `json:"index"`
	ID       *string `json:"id"`
	Type     *string `json:"type"`
	Function *struct {
		Name      *string `json:"name"`
		Arguments *string `json:"arguments"`
	} `json:"function"`
}

func mergeToolCallDeltas(acc *[]aiWireToolCall, deltas []aiToolCallDelta, onFirstTool func(name string)) {
	for _, d := range deltas {
		idx := len(*acc)
		if d.Index != nil && *d.Index >= 0 {
			idx = *d.Index
		} else if len(*acc) > 0 && (d.ID == nil || strings.TrimSpace(*d.ID) == "") && (d.Function == nil || d.Function.Name == nil || strings.TrimSpace(*d.Function.Name) == "") {
			// Continuation chunk without index: append arguments to the last tool call.
			idx = len(*acc) - 1
		}
		for len(*acc) <= idx {
			*acc = append(*acc, aiWireToolCall{Type: "function"})
		}
		tc := &(*acc)[idx]
		// Null-safe merge: only set ID/Type/Name when non-empty (protects against SGLang/vLLM null continuation chunks).
		if d.ID != nil && strings.TrimSpace(*d.ID) != "" {
			tc.ID = strings.TrimSpace(*d.ID)
		}
		if d.Type != nil && strings.TrimSpace(*d.Type) != "" {
			tc.Type = strings.TrimSpace(*d.Type)
		}
		if tc.Type == "" {
			tc.Type = "function"
		}
		if d.Function != nil {
			if d.Function.Name != nil && strings.TrimSpace(*d.Function.Name) != "" {
				tc.Function.Name = strings.TrimSpace(*d.Function.Name)
				if onFirstTool != nil {
					onFirstTool(tc.Function.Name)
				}
			}
			if d.Function.Arguments != nil && *d.Function.Arguments != "" {
				tc.Function.Arguments += *d.Function.Arguments
			}
		}
	}
}

func finalizeWireToolCalls(calls []aiWireToolCall) []aiWireToolCall {
	out := make([]aiWireToolCall, 0, len(calls))
	for _, tc := range calls {
		name := strings.TrimSpace(tc.Function.Name)
		if name == "" && strings.TrimSpace(tc.Function.Arguments) == "" && strings.TrimSpace(tc.ID) == "" {
			continue
		}
		if tc.Type == "" {
			tc.Type = "function"
		}
		tc.ID = strings.TrimSpace(tc.ID)
		tc.Function.Name = name
		out = append(out, tc)
	}
	return out
}

func callChatCompletionWithTools(
	ctx context.Context,
	cfg AIConfig,
	messages []aiChatMessage,
	tools []aiToolDefinition,
	maxTokens int,
	temperature float64,
	stream bool,
	onDelta func(chunk string),
	onReasoning func(chunk string),
	onStage func(stage string),
) (aiChatTurnResult, error) {
	payload := map[string]any{
		"model":       cfg.Model,
		"messages":    messages,
		"temperature": temperature,
		"stream":      stream,
	}
	if maxTokens > 0 {
		payload["max_tokens"] = maxTokens
	}
	if len(tools) > 0 {
		payload["tools"] = tools
		payload["tool_choice"] = "auto"
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return aiChatTurnResult{}, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, aiEndpointURL(cfg.BaseURL), bytes.NewReader(body))
	if err != nil {
		return aiChatTurnResult{}, err
	}
	req.Header.Set("Content-Type", "application/json")
	if stream {
		req.Header.Set("Accept", "text/event-stream")
		req.Header.Set("Accept-Encoding", "identity")
	}
	if key := strings.TrimSpace(cfg.APIKey); key != "" {
		req.Header.Set("Authorization", "Bearer "+key)
	}
	client := aiStreamHTTPClient
	if !stream {
		client = aiHTTPClient
	}
	resp, err := client.Do(req)
	if err != nil {
		return aiChatTurnResult{}, &modelTransportError{err}
	}
	defer resp.Body.Close()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		raw, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
		snippet := strings.TrimSpace(string(raw))
		if len(snippet) > 300 {
			snippet = snippet[:300]
		}
		return aiChatTurnResult{}, &modelHTTPError{resp.StatusCode, resp.Header.Get("Retry-After"), snippet}
	}

	stageEmitted := false
	emitToolStage := func(toolName string) {
		if stageEmitted || onStage == nil {
			return
		}
		stageEmitted = true
		if strings.EqualFold(strings.TrimSpace(toolName), "replace_workflow") {
			onStage("generating_workflow")
		} else {
			onStage("calling_tool")
		}
	}

	// Non-streaming or provider ignored stream=true and returned a single JSON body.
	contentType := strings.ToLower(resp.Header.Get("Content-Type"))
	if !stream || strings.Contains(contentType, "application/json") {
		raw, err := io.ReadAll(io.LimitReader(resp.Body, 2<<20))
		if err != nil {
			return aiChatTurnResult{}, fmt.Errorf("读取模型响应失败：%w", err)
		}
		var parsed struct {
			Usage struct {
				Prompt int `json:"prompt_tokens"`
			} `json:"usage"`
			Choices []struct {
				FinishReason string `json:"finish_reason"`
				Message      struct {
					Content          any              `json:"content"`
					ReasoningContent any              `json:"reasoning_content"`
					Reasoning        any              `json:"reasoning"`
					ToolCalls        []aiWireToolCall `json:"tool_calls"`
				} `json:"message"`
			} `json:"choices"`
			Error *struct {
				Message string `json:"message"`
			} `json:"error"`
		}
		if err := json.Unmarshal(raw, &parsed); err != nil {
			return aiChatTurnResult{}, fmt.Errorf("模型返回 JSON 无法解析：%w", err)
		}
		if parsed.Error != nil && parsed.Error.Message != "" {
			return aiChatTurnResult{}, &modelHTTPError{body: parsed.Error.Message}
		}
		if len(parsed.Choices) == 0 {
			return aiChatTurnResult{}, errors.New("模型未返回任何候选内容")
		}
		msg := parsed.Choices[0].Message
		reasoning := extractContentString(msg.ReasoningContent)
		if reasoning == "" {
			reasoning = extractContentString(msg.Reasoning)
		}
		if reasoning != "" && onReasoning != nil {
			onReasoning(reasoning)
		}
		full := extractContentString(msg.Content)
		if full != "" && onDelta != nil {
			onDelta(full)
		}
		wireCalls := finalizeWireToolCalls(msg.ToolCalls)
		if len(wireCalls) > 0 {
			emitToolStage(wireCalls[0].Function.Name)
		}
		return aiChatTurnResult{
			PromptTokens: parsed.Usage.Prompt, Content: strings.TrimSpace(full),
			Reasoning:    strings.TrimSpace(reasoning),
			ToolCalls:    wireCalls,
			FinishReason: strings.TrimSpace(parsed.Choices[0].FinishReason),
		}, nil
	}

	scanner := bufio.NewScanner(resp.Body)
	scanner.Buffer(make([]byte, 64<<10), 2<<20)
	var contentAcc strings.Builder
	var reasoningAcc strings.Builder
	var promptTokens int
	var wireCalls []aiWireToolCall
	var finishReason string

	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" || strings.HasPrefix(line, ":") {
			continue
		}
		if !strings.HasPrefix(line, "data:") {
			continue
		}
		data := strings.TrimSpace(strings.TrimPrefix(line, "data:"))
		if data == "" || data == "[DONE]" {
			continue
		}
		var chunk struct {
			Usage struct {
				Prompt int `json:"prompt_tokens"`
			} `json:"usage"`
			Choices []struct {
				FinishReason string `json:"finish_reason"`
				Delta        struct {
					Content          any               `json:"content"`
					ReasoningContent any               `json:"reasoning_content"`
					Reasoning        any               `json:"reasoning"`
					ToolCalls        []aiToolCallDelta `json:"tool_calls"`
				} `json:"delta"`
				Message struct {
					Content          any              `json:"content"`
					ReasoningContent any              `json:"reasoning_content"`
					Reasoning        any              `json:"reasoning"`
					ToolCalls        []aiWireToolCall `json:"tool_calls"`
				} `json:"message"`
			} `json:"choices"`
			Error *struct {
				Message string `json:"message"`
			} `json:"error"`
		}
		if err := json.Unmarshal([]byte(data), &chunk); err != nil {
			continue
		}
		if chunk.Usage.Prompt > 0 {
			promptTokens = chunk.Usage.Prompt
		}
		if chunk.Error != nil && chunk.Error.Message != "" {
			return aiChatTurnResult{}, &modelHTTPError{body: chunk.Error.Message}
		}
		if len(chunk.Choices) == 0 {
			continue
		}
		choice := chunk.Choices[0]
		if fr := strings.TrimSpace(choice.FinishReason); fr != "" {
			finishReason = fr
		}
		reasoningDelta := extractContentString(choice.Delta.ReasoningContent)
		if reasoningDelta == "" {
			reasoningDelta = extractContentString(choice.Delta.Reasoning)
		}
		if reasoningDelta == "" {
			reasoningDelta = extractContentString(choice.Message.ReasoningContent)
		}
		if reasoningDelta == "" {
			reasoningDelta = extractContentString(choice.Message.Reasoning)
		}
		if reasoningDelta != "" {
			reasoningAcc.WriteString(reasoningDelta)
			if onReasoning != nil {
				onReasoning(reasoningDelta)
			}
		}
		delta := extractContentString(choice.Delta.Content)
		if delta == "" {
			delta = extractContentString(choice.Message.Content)
		}
		if delta != "" {
			contentAcc.WriteString(delta)
			if onDelta != nil {
				onDelta(delta)
			}
		}
		if len(choice.Delta.ToolCalls) > 0 {
			mergeToolCallDeltas(&wireCalls, choice.Delta.ToolCalls, emitToolStage)
		} else if len(choice.Message.ToolCalls) > 0 {
			wireCalls = append(wireCalls, choice.Message.ToolCalls...)
			emitToolStage(choice.Message.ToolCalls[0].Function.Name)
		}
	}
	if err := scanner.Err(); err != nil {
		return aiChatTurnResult{}, fmt.Errorf("读取模型流式响应失败：%w", err)
	}
	return aiChatTurnResult{
		PromptTokens: promptTokens, Content: strings.TrimSpace(contentAcc.String()),
		Reasoning:    strings.TrimSpace(reasoningAcc.String()),
		ToolCalls:    finalizeWireToolCalls(wireCalls),
		FinishReason: finishReason,
	}, nil
}

func extractJSONObject(text string) string {
	trimmed := strings.TrimSpace(text)
	if idx := strings.Index(trimmed, "```"); idx >= 0 {
		rest := trimmed[idx+3:]
		if nl := strings.Index(rest, "\n"); nl >= 0 {
			rest = rest[nl+1:]
		}
		if end := strings.Index(rest, "```"); end >= 0 {
			trimmed = strings.TrimSpace(rest[:end])
		}
	}
	start := strings.Index(trimmed, "{")
	end := strings.LastIndex(trimmed, "}")
	if start >= 0 && end > start {
		return trimmed[start : end+1]
	}
	return trimmed
}

func (s *server) testAIConfig(c *gin.Context) {
	noStore(c)
	cfg, err := s.resolveAIConfig(c.Request.Context(), c.Param("id"), false)
	if report(c, err) {
		return
	}
	started := time.Now()
	reply, err := callChatCompletion(c.Request.Context(), cfg, []aiChatMessage{
		{Role: "user", Content: "Reply with OK only."},
	}, 16, 0)
	latency := time.Since(started).Milliseconds()
	if err != nil {
		c.JSON(200, gin.H{"ok": false, "error": err.Error(), "latencyMs": latency})
		return
	}
	c.JSON(200, gin.H{"ok": true, "reply": reply, "latencyMs": latency})
}

func (s *server) diagnoseRunWithAI(c *gin.Context) {
	noStore(c)
	runID := strings.TrimSpace(c.Param("id"))
	var input struct {
		ConfigID string `json:"configId"`
	}
	_ = c.ShouldBindJSON(&input)

	var run Run
	if report(c, s.db.WithContext(c.Request.Context()).First(&run, "id = ?", runID).Error) {
		return
	}
	var events []RunEvent
	if err := s.db.WithContext(c.Request.Context()).Where("run_id = ?", runID).Order("sequence DESC").Limit(30).Find(&events).Error; err != nil {
		internal(c, err)
		return
	}
	for i, j := 0, len(events)-1; i < j; i, j = i+1, j-1 {
		events[i], events[j] = events[j], events[i]
	}
	var img RunFailureImage
	hasImg := s.db.WithContext(c.Request.Context()).First(&img, "run_id = ?", runID).Error == nil && len(img.Image) > 0

	cfg, err := s.resolveAIConfig(c.Request.Context(), input.ConfigID, hasImg)
	if report(c, err) {
		return
	}

	lastMsg := ""
	if len(events) > 0 {
		lastMsg = events[len(events)-1].Message
	}
	var logBuf strings.Builder
	fmt.Fprintf(&logBuf, "任务状态：%s\n最后记录：%s\n最近执行日志（共 %d 条）：\n", run.Status, lastMsg, len(events))
	for _, ev := range events {
		fmt.Fprintf(&logBuf, "- [%s] %s\n", ev.CreatedAt.Format("15:04:05"), ev.Message)
	}

	systemPrompt := `你是 AutoHub Android 自动化流程诊断专家。根据用户提供的执行日志和失败现场截图（如有），分析流程失败的根本原因并给出可落地的修复建议。
请严格仅输出一个 JSON 对象，不要包含额外解释，格式如下：
{
  "summary": "一句话总结失败原因",
  "rootCause": "结合截图和日志的详细根因分析",
  "nodeHint": "推测需要检查或修改的节点名称（不确定则留空）",
  "suggestions": ["具体修复建议1", "具体修复建议2"]
}`

	var userContent any
	usedImage := hasImg && cfg.Vision
	if usedImage {
		userContent = []map[string]any{
			{"type": "text", "text": logBuf.String()},
			{"type": "image_url", "image_url": map[string]any{
				"url": "data:image/jpeg;base64," + base64.StdEncoding.EncodeToString(img.Image),
			}},
		}
	} else {
		userContent = logBuf.String()
	}

	started := time.Now()
	reply, err := callChatCompletion(c.Request.Context(), cfg, []aiChatMessage{
		{Role: "system", Content: systemPrompt},
		{Role: "user", Content: userContent},
	}, 900, 0.2)
	if err != nil {
		fail(c, 502, err.Error())
		return
	}

	var result struct {
		Summary     string   `json:"summary"`
		RootCause   string   `json:"rootCause"`
		NodeHint    string   `json:"nodeHint"`
		Suggestions []string `json:"suggestions"`
	}
	if err := json.Unmarshal([]byte(extractJSONObject(reply)), &result); err != nil || strings.TrimSpace(result.Summary) == "" {
		result.Summary = "已完成 AI 诊断"
		result.RootCause = reply
	}
	c.JSON(200, gin.H{
		"summary":     result.Summary,
		"rootCause":   result.RootCause,
		"nodeHint":    result.NodeHint,
		"suggestions": result.Suggestions,
		"model":       cfg.Model,
		"usedImage":   usedImage,
		"latencyMs":   time.Since(started).Milliseconds(),
	})
}

type aiStepRequest struct {
	ConfigID    string   `json:"configId"`
	Prompt      string   `json:"prompt"`
	Step        int      `json:"step"`
	MaxSteps    int      `json:"maxSteps"`
	Width       int      `json:"width"`
	Height      int      `json:"height"`
	History     []string `json:"history"`
	ImageBase64 string   `json:"imageBase64"`
}

type aiStepDecision struct {
	Action     string `json:"action"`
	X          int    `json:"x"`
	Y          int    `json:"y"`
	EndX       int    `json:"endX"`
	EndY       int    `json:"endY"`
	Text       string `json:"text"`
	DurationMs int    `json:"durationMs"`
	Reason     string `json:"reason"`
	Model      string `json:"model,omitempty"`
}

func clampInt(v, lo, hi int) int {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

func normToPixel(norm, size int) int {
	n := clampInt(norm, 0, 1000)
	if size <= 1 {
		return 0
	}
	px := int(math.Round(float64(n) * float64(size-1) / 1000.0))
	return clampInt(px, 0, size-1)
}

func (s *server) deviceAIStep(c *gin.Context) {
	noStore(c)
	c.Request.Body = httpMax(c, 2<<20)
	var req aiStepRequest
	if c.ShouldBindJSON(&req) != nil {
		fail(c, 400, "AI 决策请求格式无效")
		return
	}
	req.Prompt = strings.TrimSpace(req.Prompt)
	if req.Prompt == "" || len(req.Prompt) > 1000 {
		fail(c, 400, "AI 操作目标不能为空且不超过 1000 字")
		return
	}
	if req.Width <= 0 || req.Height <= 0 || req.Width > 8192 || req.Height > 8192 {
		fail(c, 400, "屏幕分辨率无效")
		return
	}
	if req.MaxSteps <= 0 {
		req.MaxSteps = 3
	}
	if req.MaxSteps > 8 {
		req.MaxSteps = 8
	}
	if req.Step <= 0 {
		req.Step = 1
	}
	if strings.TrimSpace(req.ImageBase64) == "" {
		fail(c, 400, "缺少当前屏幕截图")
		return
	}
	cfg, err := s.resolveAIConfig(c.Request.Context(), req.ConfigID, true)
	if report(c, err) {
		return
	}
	if !cfg.Vision {
		fail(c, 400, fmt.Sprintf("模型配置「%s」未开启视觉（Vision）支持，无法执行 AI 视觉操作", cfg.Name))
		return
	}

	systemPrompt := `你是 Android 屏幕操作执行器。你会看到当前手机屏幕截图和用户的目标描述。
坐标系规则：无论屏幕实际分辨率如何，请统一输出归一化坐标 [0, 1000]（左上角为 (0,0)，右下角为 (1000,1000)）。
你必须严格只输出一个 JSON 对象，不要输出任何额外说明或 Markdown，字段如下：
{
  "action": "click | swipe | input | back | wait | done | fail",
  "x": 0-1000整数（click、swipe起点、input可选点击位置）,
  "y": 0-1000整数,
  "endX": 0-1000整数（仅swipe需要）,
  "endY": 0-1000整数（仅swipe需要）,
  "text": "要输入的文本（仅input需要）",
  "durationMs": 300（swipe滑动时长或wait等待毫秒数，100-5000）,
  "reason": "不超过40字的简短中文理由"
}
规则：
1. 若目标已经达成，返回 action="done"。
2. 若当前界面无法完成目标（例如需要人工验证或报错卡死），返回 action="fail"。
3. 每次只执行最关键的一步动作，尽量精准点击目标中心。`

	var textPrompt strings.Builder
	fmt.Fprintf(&textPrompt, "当前步骤：第 %d / %d 步\n操作目标：%s\n", req.Step, req.MaxSteps, req.Prompt)
	if len(req.History) > 0 {
		textPrompt.WriteString("已执行历史：\n")
		for _, h := range req.History {
			textPrompt.WriteString("- " + h + "\n")
		}
	}

	imgURL := req.ImageBase64
	if !strings.HasPrefix(imgURL, "data:image/") {
		imgURL = "data:image/jpeg;base64," + imgURL
	}

	reply, err := callChatCompletion(c.Request.Context(), cfg, []aiChatMessage{
		{Role: "system", Content: systemPrompt},
		{Role: "user", Content: []map[string]any{
			{"type": "text", "text": textPrompt.String()},
			{"type": "image_url", "image_url": map[string]any{"url": imgURL}},
		}},
	}, 400, 0.1)
	if err != nil {
		fail(c, 502, err.Error())
		return
	}

	var raw aiStepDecision
	if err := json.Unmarshal([]byte(extractJSONObject(reply)), &raw); err != nil {
		fail(c, 502, "模型返回的动作 JSON 无法解析")
		return
	}
	action := strings.ToLower(strings.TrimSpace(raw.Action))
	switch action {
	case "click", "swipe", "input", "back", "wait", "done", "fail":
	default:
		fail(c, 502, fmt.Sprintf("模型返回了不支持的动作 %q", raw.Action))
		return
	}
	decision := aiStepDecision{
		Action:     action,
		Text:       raw.Text,
		DurationMs: clampInt(raw.DurationMs, 100, 5000),
		Reason:     strings.TrimSpace(raw.Reason),
		Model:      cfg.Model,
	}
	if decision.DurationMs == 0 {
		decision.DurationMs = 300
	}
	if action == "click" || action == "swipe" || (action == "input" && (raw.X > 0 || raw.Y > 0)) {
		decision.X = normToPixel(raw.X, req.Width)
		decision.Y = normToPixel(raw.Y, req.Height)
	}
	if action == "swipe" {
		decision.EndX = normToPixel(raw.EndX, req.Width)
		decision.EndY = normToPixel(raw.EndY, req.Height)
	}
	c.JSON(200, decision)
}

type aiAssistHistoryItem struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

type aiToolStep struct {
	ID          string `json:"id"`
	Tool        string `json:"tool"`
	Label       string `json:"label"`
	OK          bool   `json:"ok"`
	Summary     string `json:"summary"`
	ImageBase64 string `json:"imageBase64,omitempty"`
	StartedAt   int64  `json:"startedAt,omitempty"`
	DurationMs  int64  `json:"durationMs,omitempty"`
}

type aiAssistResult struct {
	Reply           string          `json:"reply"`
	Reasoning       string          `json:"reasoning,omitempty"`
	Summary         string          `json:"summary"`
	Workflow        *Workflow       `json:"workflow"`
	Valid           bool            `json:"valid"`
	ValidationError string          `json:"validationError,omitempty"`
	Repaired        bool            `json:"repaired,omitempty"`
	Model           string          `json:"model"`
	ToolSteps       []aiToolStep    `json:"toolSteps,omitempty"`
	Question        *aiUserQuestion `json:"question,omitempty"`
}

type aiUserQuestionOption struct {
	Label       string `json:"label"`
	Description string `json:"description,omitempty"`
}

type aiUserQuestion struct {
	ID          string                 `json:"id"`
	Question    string                 `json:"question"`
	Options     []aiUserQuestionOption `json:"options,omitempty"`
	MultiSelect bool                   `json:"multiSelect,omitempty"`
	AllowCustom bool                   `json:"allowCustom,omitempty"`
}

func normalizeAssistHistory(messages []aiAssistHistoryItem, instruction string) ([]aiAssistHistoryItem, error) {
	items := messages
	if len(items) == 0 {
		if trimmed := strings.TrimSpace(instruction); trimmed != "" {
			items = []aiAssistHistoryItem{{Role: "user", Content: trimmed}}
		}
	}
	cleaned := make([]aiAssistHistoryItem, 0, len(items))
	for _, m := range items {
		role := strings.ToLower(strings.TrimSpace(m.Role))
		if role != "user" && role != "assistant" {
			continue
		}
		content := strings.TrimSpace(m.Content)
		if content == "" {
			continue
		}
		cleaned = append(cleaned, aiAssistHistoryItem{Role: role, Content: content})
	}
	if len(cleaned) > 20 {
		cleaned = cleaned[len(cleaned)-20:]
	}
	hasUser := false
	for _, m := range cleaned {
		if m.Role == "user" {
			hasUser = true
			break
		}
	}
	if !hasUser {
		return nil, badRequest("请输入对话内容")
	}
	return cleaned, nil
}

type aiToolCall struct {
	Execution          string                 `json:"execution,omitempty"`
	JobID              string                 `json:"jobId,omitempty"`
	VerifyText         string                 `json:"verifyText,omitempty"`
	StallSec           int                    `json:"stallSec,omitempty"`
	PreviewToken       string                 `json:"previewToken,omitempty"`
	SourceChoices      map[string]string      `json:"choices,omitempty"`
	SourceFormat       string                 `json:"format,omitempty"`
	SourceAuto         bool                   `json:"auto,omitempty"`
	SnapshotRevision   int64                  `json:"snapshotRevision,omitempty"`
	SourceOffset       int                    `json:"offset,omitempty"`
	RunID              string                 `json:"runId,omitempty"`
	Completed          []int                  `json:"completed,omitempty"`
	Query              string                 `json:"query,omitempty"`
	Source             string                 `json:"source,omitempty"`
	Tasks              []string               `json:"tasks,omitempty"`
	Tool               string                 `json:"tool"`
	DeviceID           string                 `json:"deviceId,omitempty"`
	Keyword            string                 `json:"keyword,omitempty"`
	Action             string                 `json:"action,omitempty"`
	X                  int                    `json:"x,omitempty"`
	Y                  int                    `json:"y,omitempty"`
	EndX               int                    `json:"endX,omitempty"`
	EndY               int                    `json:"endY,omitempty"`
	Text               string                 `json:"text,omitempty"`
	KeyCode            int                    `json:"keyCode,omitempty"`
	Package            string                 `json:"package,omitempty"`
	DurationMs         int                    `json:"durationMs,omitempty"`
	Node               *WorkflowNode          `json:"node,omitempty"`
	AfterNodeID        string                 `json:"afterNodeId,omitempty"`
	Edge               string                 `json:"edge,omitempty"`
	SetEntry           bool                   `json:"setEntry,omitempty"`
	From               string                 `json:"from,omitempty"`
	To                 string                 `json:"to,omitempty"`
	NodeID             string                 `json:"nodeId,omitempty"`
	Summary            string                 `json:"summary,omitempty"`
	Workflow           *Workflow              `json:"workflow,omitempty"`
	Question           string                 `json:"question,omitempty"`
	Options            []aiUserQuestionOption `json:"options,omitempty"`
	MultiSelect        bool                   `json:"multiSelect,omitempty"`
	AllowCustom        *bool                  `json:"allowCustom,omitempty"`
	Limit              int                    `json:"limit,omitempty"`
	Entry              string                 `json:"entry,omitempty"`
	DebugNode          string                 `json:"debugNode,omitempty"`
	TimeoutSec         int                    `json:"timeoutSec,omitempty"`
	Name               string                 `json:"name,omitempty"`
	Width              int                    `json:"width,omitempty"`
	Height             int                    `json:"height,omitempty"`
	Overwrite          *bool                  `json:"overwrite,omitempty"`
	Fresh              *bool                  `json:"fresh,omitempty"`
	SubflowID          string                 `json:"subflowId,omitempty"`
	Subflow            *WorkflowSubflow       `json:"subflow,omitempty"`
	Op                 string                 `json:"op,omitempty"`
	Selector           string                 `json:"selector,omitempty"`
	JS                 string                 `json:"js,omitempty"`
	Index              int                    `json:"index,omitempty"`
	Command            string                 `json:"command,omitempty"`
	Cwd                string                 `json:"cwd,omitempty"`
	File               string                 `json:"file,omitempty"`
	Content            string                 `json:"content,omitempty"`
	GithubURL          string                 `json:"githubUrl,omitempty"`
	Ref                string                 `json:"ref,omitempty"`
	ImportToken        string                 `json:"importToken,omitempty"`
	Groups             []string               `json:"groups,omitempty"`
	OptionValues       map[string]string      `json:"optionValues,omitempty"`
	DisplayMode        string                 `json:"displayMode,omitempty"`
	IncludeAgent       *bool                  `json:"includeAgent,omitempty"`
	PruneUnusedImages  *bool                  `json:"pruneUnusedImages,omitempty"`
	PluginID           string                 `json:"pluginId,omitempty"`
	Version            string                 `json:"version,omitempty"`
	PublishNow         *bool                  `json:"publishNow,omitempty"`
	Orientation        string                 `json:"orientation,omitempty"`
	OrchestrationID    string                 `json:"orchestrationId,omitempty"`
	OrchestrationRunID string                 `json:"orchestrationRunId,omitempty"`
	Description        string                 `json:"description,omitempty"`
	Stages             []OrchestrationStage   `json:"stages,omitempty"`
	Vars               map[string]string      `json:"vars,omitempty"`
	Wait               *bool                  `json:"wait,omitempty"`
	Namespace          string                 `json:"namespace,omitempty"`
	Key                string                 `json:"key,omitempty"`
	Value              string                 `json:"value,omitempty"`
	TTLSeconds         int                    `json:"ttlSeconds,omitempty"`
}

func buildAssistTools(readOnlyMode bool, deviceCtx *aiAssistDeviceContext, hasRecentRuns bool, hasDraftDebug bool, hasCropTemplate bool, hasTestRecognition bool) []aiToolDefinition {
	tools := []aiToolDefinition{
		{
			Type: "function",
			Function: aiToolFunctionSchema{
				Name:        "ask_user",
				Description: "向用户发起结构化问答或确认卡片并暂停等待回复。适用于：真机探索遇到多个候选入口/登录/验证码需人工处理、/plan 方案存在分支取舍需用户拍板、或需求存在歧义时。",
				Parameters: map[string]any{
					"type": "object",
					"properties": map[string]any{
						"question": map[string]any{
							"type":        "string",
							"description": "清晰简明的问题或确认说明",
						},
						"options": map[string]any{
							"type":        "array",
							"description": "可供用户一键点选的选项列表（建议 2-4 项）",
							"items": map[string]any{
								"type": "object",
								"properties": map[string]any{
									"label":       map[string]any{"type": "string", "description": "选项短标题"},
									"description": map[string]any{"type": "string", "description": "可选补充说明"},
								},
								"required": []string{"label"},
							},
						},
						"multiSelect": map[string]any{
							"type":        "boolean",
							"description": "是否允许多选，默认 false",
						},
						"allowCustom": map[string]any{
							"type":        "boolean",
							"description": "是否允许用户输入自定义回复，默认 true",
						},
					},
					"required": []string{"question"},
				},
			},
		},
		{
			Type: "function",
			Function: aiToolFunctionSchema{
				Name:        "validate_workflow",
				Description: "立即对当前画布工作流执行完整的 AutoHub 编译校验，返回是否通过及具体错误。",
				Parameters: map[string]any{
					"type":       "object",
					"properties": map[string]any{},
				},
			},
		},
	}
	if hasRecentRuns {
		tools = append(tools, aiToolDefinition{
			Type: "function",
			Function: aiToolFunctionSchema{
				Name:        "get_recent_runs",
				Description: "读取当前插件最近在真机上的运行记录、执行日志与最新失败现场截图，非常适合排查流程卡点或报错原因。",
				Parameters: map[string]any{
					"type": "object",
					"properties": map[string]any{
						"limit": map[string]any{
							"type":        "integer",
							"description": "读取最近运行条数（1-5，默认 3）",
						},
					},
				},
			},
		})
	}
	if !readOnlyMode {
		tools = append(tools,
			aiToolDefinition{
				Type: "function",
				Function: aiToolFunctionSchema{
					Name:        "upsert_node",
					Description: "增量新增或按 id 覆盖更新单个画布节点，并实时校验左侧画布。传入 afterNodeId 可自动连线并排布在前驱右侧。",
					Parameters: map[string]any{
						"type": "object",
						"properties": map[string]any{
							"node": map[string]any{
								"type":        "object",
								"description": "AutoHub WorkflowNode 对象，必须包含唯一 id、label、recognition、action 及对应参数。",
								"properties": map[string]any{
									"id":            map[string]any{"type": "string"},
									"label":         map[string]any{"type": "string"},
									"recognition":   map[string]any{"type": "string"},
									"conditions":    gin.H{"type": "array", "items": gin.H{"type": "object", "properties": gin.H{"node": gin.H{"type": "string"}, "alias": gin.H{"type": "string"}, "inline": gin.H{"type": "object"}}}},
									"boxIndex":      gin.H{"type": "integer", "minimum": 0},
									"greenMask":     gin.H{"type": "boolean"},
									"postDelay":     gin.H{"type": "integer", "minimum": 0, "maximum": 300000},
									"next":          gin.H{"type": "string"},
									"nextBranches":  gin.H{"type": "array", "items": gin.H{"type": "string"}},
									"jumpBack":      gin.H{"type": "array", "items": gin.H{"type": "string"}},
									"onError":       gin.H{"type": "string"},
									"errorJumpBack": gin.H{"type": "boolean"},
									"action":        map[string]any{"type": "string"},
								},
								"required": []string{"id"},
							},
							"afterNodeId": map[string]any{
								"type":        "string",
								"description": "可选前驱节点 id，传入后会从前驱连线到当前节点并自动排版。",
							},
							"edge": map[string]any{
								"type":        "string",
								"enum":        []string{"next", "onError", "nextBranches"},
								"description": "连线类型，默认 next。",
							},
							"setEntry": map[string]any{
								"type":        "boolean",
								"description": "是否将该节点设为入口 entry（主流程或所在子流程）。",
							},
							"subflowId": map[string]any{
								"type":        "string",
								"description": "可选子流程 id；留空操作主画布，传入则向指定子流程写入节点。",
							},
						},
						"required": []string{"node"},
					},
				},
			},
			aiToolDefinition{
				Type: "function",
				Function: aiToolFunctionSchema{
					Name:        "connect_nodes",
					Description: "修改画布上两个已有节点之间的连线。",
					Parameters: map[string]any{
						"type": "object",
						"properties": map[string]any{
							"from": map[string]any{"type": "string", "description": "起点节点 id"},
							"to":   map[string]any{"type": "string", "description": "终点节点 id"},
							"edge": map[string]any{
								"type":        "string",
								"enum":        []string{"next", "onError", "nextBranches"},
								"description": "连线类型，默认 next。",
							},
							"subflowId": map[string]any{
								"type":        "string",
								"description": "可选子流程 id；留空操作主画布。",
							},
						},
						"required": []string{"from", "to"},
					},
				},
			},
			aiToolDefinition{
				Type: "function",
				Function: aiToolFunctionSchema{
					Name:        "delete_node",
					Description: "删除指定 id 的画布节点并自动清理所有悬空连线。",
					Parameters: map[string]any{
						"type": "object",
						"properties": map[string]any{
							"nodeId":    map[string]any{"type": "string", "description": "要删除的节点 id"},
							"subflowId": map[string]any{"type": "string", "description": "可选子流程 id；留空操作主画布。"},
						},
						"required": []string{"nodeId"},
					},
				},
			},
			aiToolDefinition{
				Type: "function",
				Function: aiToolFunctionSchema{
					Name:        "upsert_subflow",
					Description: "新建或更新子流程（子画布），用于把长流程按阶段拆分（如短信登录、过广告、领流量），主流程用 CallSubflow 节点调用。",
					Parameters: map[string]any{
						"type": "object",
						"properties": map[string]any{
							"subflow": map[string]any{
								"type":        "object",
								"description": "WorkflowSubflow 对象，包含 id、name、entry、nodes（可选，新建时可先空数组再用 upsert_node 逐步写入）。",
								"properties": map[string]any{
									"id":          map[string]any{"type": "string"},
									"name":        map[string]any{"type": "string"},
									"description": map[string]any{"type": "string"},
									"entry":       map[string]any{"type": "string"},
									"nodes":       map[string]any{"type": "array", "items": map[string]any{"type": "object"}},
								},
								"required": []string{"id", "name"},
							},
						},
						"required": []string{"subflow"},
					},
				},
			},
			aiToolDefinition{
				Type: "function",
				Function: aiToolFunctionSchema{
					Name:        "delete_subflow",
					Description: "删除指定 id 的子流程。",
					Parameters: map[string]any{
						"type": "object",
						"properties": map[string]any{
							"subflowId": map[string]any{"type": "string", "description": "要删除的子流程 id"},
						},
						"required": []string{"subflowId"},
					},
				},
			},
			aiToolDefinition{
				Type: "function",
				Function: aiToolFunctionSchema{
					Name:        "replace_workflow",
					Description: "一次性整体替换整份工作流草稿（含 manifest、nodes 和可选 subflows），适用于大规模重构或新建完整流程。",
					Parameters: map[string]any{
						"type": "object",
						"properties": map[string]any{
							"summary": map[string]any{"type": "string", "description": "一句话中文修改摘要"},
							"workflow": map[string]any{
								"type":        "object",
								"description": "完整的 AutoHub Workflow 对象，包含 manifest、nodes 和可选 subflows。",
								"properties": map[string]any{
									"manifest": map[string]any{"type": "object"},
									"nodes":    map[string]any{"type": "array", "items": map[string]any{"type": "object"}},
									"subflows": map[string]any{"type": "array", "items": map[string]any{"type": "object"}},
								},
								"required": []string{"manifest", "nodes"},
							},
						},
						"required": []string{"summary", "workflow"},
					},
				},
			},
		)
	}

	if deviceCtx != nil && deviceCtx.ExecuteTool != nil {
		tools = append(tools, runtimeTools(!readOnlyMode && deviceCtx.AllowControl && deviceCtx.SupportsControl)...)
		tools = append(tools,
			aiToolDefinition{
				Type: "function",
				Function: aiToolFunctionSchema{
					Name:        "capture_widgets",
					Description: "抓取真机当前截图、分辨率和关键无障碍控件树（优先返回带 text/description 的可见控件与 WebView 映射节点，最多 300 个；也可传 keyword 在全量控件树中精准搜索）。",
					Parameters: map[string]any{
						"type": "object",
						"properties": map[string]any{
							"keyword": map[string]any{"type": "string", "description": "可选：按 text / description / resourceId / className 过滤全量控件树"},
						},
					},
				},
			},
			aiToolDefinition{
				Type: "function",
				Function: aiToolFunctionSchema{
					Name:        "capture_ocr",
					Description: "抓取真机当前截图与全屏 OCR 识别文字及坐标。",
					Parameters: map[string]any{
						"type":       "object",
						"properties": map[string]any{},
					},
				},
			},
			aiToolDefinition{
				Type: "function",
				Function: aiToolFunctionSchema{
					Name:        "list_apps",
					Description: "读取真机已安装应用名称与包名。",
					Parameters: map[string]any{
						"type": "object",
						"properties": map[string]any{
							"keyword": map[string]any{"type": "string", "description": "可选过滤关键词"},
						},
					},
				},
			},
			aiToolDefinition{
				Type: "function",
				Function: aiToolFunctionSchema{
					Name:        "capture_webview_dom",
					Description: "通过 WebView CDP 调试通道直接抓取当前 H5/WebView 页面的真实 DOM 元素（含 CSS 选择器、文本、placeholder、value、disabled 与视口坐标）。适用于已开启 WebView 调试（如 KernelSU）的设备，比控件树和 OCR 更精准。",
					Parameters: map[string]any{
						"type": "object",
						"properties": map[string]any{
							"keyword": map[string]any{"type": "string", "description": "可选过滤关键词，按文本/选择器/placeholder 过滤"},
							"package": map[string]any{"type": "string", "description": "可选目标应用包名，多 WebView 进程时优先匹配"},
						},
					},
				},
			},
		)
		if !readOnlyMode && deviceCtx.AllowControl && deviceCtx.SupportsControl {
			tools = append(tools,
				aiToolDefinition{
					Type: "function",
					Function: aiToolFunctionSchema{
						Name:        "device_action",
						Description: "在真机上执行单步操作（点击、滑动、输入文本、按键、启停应用或等待）。操控后建议调用 capture_widgets 观察新界面。",
						Parameters: map[string]any{
							"type": "object",
							"properties": map[string]any{
								"action": map[string]any{
									"type":        "string",
									"enum":        []string{"click", "swipe", "input", "key", "startApp", "stopApp", "sleep"},
									"description": "操作类型",
								},
								"x":          map[string]any{"type": "integer", "description": "起点/点击 X 坐标"},
								"y":          map[string]any{"type": "integer", "description": "起点/点击 Y 坐标"},
								"endX":       map[string]any{"type": "integer", "description": "滑动终点 X 坐标"},
								"endY":       map[string]any{"type": "integer", "description": "滑动终点 Y 坐标"},
								"text":       map[string]any{"type": "string", "description": "input 操作的输入文本"},
								"keyCode":    map[string]any{"type": "integer", "description": "Android 按键码（4=返回, 3=主页, 66=回车）"},
								"package":    map[string]any{"type": "string", "description": "startApp/stopApp 的应用包名"},
								"durationMs": map[string]any{"type": "integer", "description": "swipe 持续时间或 sleep 等待毫秒数"},
							},
							"required": []string{"action"},
						},
					},
				},
				aiToolDefinition{
					Type: "function",
					Function: aiToolFunctionSchema{
						Name:        "webview_action",
						Description: "通过 WebView CDP 直接在真机 H5 页面上执行 DOM 操作：click（按 CSS 选择器或文本点击）、input（向 Vue/React 输入框填值并触发 input/change）、exists（检查元素可见）或 eval（执行 JS 表达式返回结果）。",
						Parameters: map[string]any{
							"type": "object",
							"properties": map[string]any{
								"op":       map[string]any{"type": "string", "enum": []string{"click", "input", "exists", "eval"}, "description": "操作类型"},
								"selector": map[string]any{"type": "string", "description": "CSS 选择器（如 #submit-btn 或 input[type=tel]）"},
								"text":     map[string]any{"type": "string", "description": "click/exists 时的匹配文本，或 input 时要填入的文本"},
								"js":       map[string]any{"type": "string", "description": "op=eval 时执行的 JS 函数体（需 return 返回值）"},
								"index":    map[string]any{"type": "integer", "description": "命中多个元素时的 0-based 序号，默认 0"},
								"package":  map[string]any{"type": "string", "description": "可选目标应用包名"},
							},
							"required": []string{"op"},
						},
					},
				},
			)
		}
		if !readOnlyMode && deviceCtx.AllowShell && deviceCtx.SupportsControl {
			tools = append(tools, aiToolDefinition{
				Type: "function",
				Function: aiToolFunctionSchema{
					Name:        "device_shell",
					Description: "在已连接的 Android 真机上执行一条 Shell 命令（如 dumpsys、pm、ls、ps、logcat -d 等），返回退出码和 stdout/stderr 输出。",
					Parameters: map[string]any{
						"type": "object",
						"properties": map[string]any{
							"command":    map[string]any{"type": "string", "description": "要执行的 Shell 命令（不超过 2000 字符）"},
							"timeoutSec": map[string]any{"type": "integer", "description": "可选超时时间（秒），不传则默认 60 秒；传正整数则按指定时长生效（不设上限）"},
						},
						"required": []string{"command"},
					},
				},
			})
		}
		if !readOnlyMode && deviceCtx.AllowControl && deviceCtx.SupportsControl {
			tools = append(tools, aiToolDefinition{
				Type: "function",
				Function: aiToolFunctionSchema{
					Name:        "device_display",
					Description: "切换真机虚拟分辨率与方向（如切换为 16:9 横屏 720x1280 以适配游戏/MFW 插件）或恢复系统默认分辨率。",
					Parameters: map[string]any{
						"type": "object",
						"properties": map[string]any{
							"op":          map[string]any{"type": "string", "enum": []string{"set_16_9", "reset"}, "description": "操作类型：set_16_9 切为 16:9 横屏（默认 720x1280），reset 恢复系统默认分辨率与旋转设置"},
							"width":       map[string]any{"type": "integer", "description": "可选短边像素宽（默认 720，范围 360-2160）"},
							"height":      map[string]any{"type": "integer", "description": "可选长边像素高（默认 1280，范围 640-4096）"},
							"orientation": map[string]any{"type": "string", "enum": []string{"landscape", "portrait", "keep"}, "description": "可选方向，默认 landscape"},
						},
						"required": []string{"op"},
					},
				},
			})
		}
		if hasTestRecognition {
			tools = append(tools, aiToolDefinition{
				Type: "function",
				Function: aiToolFunctionSchema{
					Name:        "test_recognition",
					Description: "纯只读测试某个节点或自定义识别规则（AndroidWidget / OCR）在当前真机画面上的精确匹配结果（包含命中数、坐标、置信度、ROI 过滤与多命中唯一性检查），不会触发点击或修改画布。",
					Parameters: map[string]any{
						"type": "object",
						"properties": map[string]any{
							"nodeId": map[string]any{"type": "string", "description": "要测试的当前画布已有节点 id（与 node 二选一）"},
							"node": map[string]any{
								"type":        "object",
								"description": "可选：直接传入临时节点识别配置进行预测试（需含 recognition 及 widgetSelector / expected / threshold / regex / exact / roi / inverse）",
							},
							"fresh": map[string]any{"type": "boolean", "description": "是否重新抓取当前真机画面（默认 true；同一页面连续测多个规则可传 false 复用缓存快照以加速）"},
						},
					},
				},
			})
		}
		if !readOnlyMode && hasCropTemplate {
			tools = append(tools, aiToolDefinition{
				Type: "function",
				Function: aiToolFunctionSchema{
					Name:        "crop_template_image",
					Description: "从最近一次抓取的真机截图中按像素坐标裁剪出一块区域，保存为当前工作流的 PNG 模板图片资源，供 TemplateMatch 节点直接使用。",
					Parameters: map[string]any{
						"type": "object",
						"properties": map[string]any{
							"name":      map[string]any{"type": "string", "description": "模板图片文件名（例如 sign_btn.png，缺省自动补 .png）"},
							"x":         map[string]any{"type": "integer", "description": "裁剪区域左上角 X 像素坐标"},
							"y":         map[string]any{"type": "integer", "description": "裁剪区域左上角 Y 像素坐标"},
							"width":     map[string]any{"type": "integer", "description": "裁剪区域宽度（像素，至少 8）"},
							"height":    map[string]any{"type": "integer", "description": "裁剪区域高度（像素，至少 8）"},
							"overwrite": map[string]any{"type": "boolean", "description": "同名时自动另存，参数已弃用"},
						},
						"required": []string{"name", "x", "y", "width", "height"},
					},
				},
			})
		}
		if !readOnlyMode && hasDraftDebug && deviceCtx.AllowControl {
			tools = append(tools, aiToolDefinition{
				Type: "function",
				Function: aiToolFunctionSchema{
					Name:        "run_draft_debug",
					Description: "将当前画布工作流打包并在关联真机上直接试跑一次，等待运行结束并返回执行状态、日志和失败现场截图；传入 debugNode 时仅单独执行该单个节点（不继续执行后续节点）。",
					Parameters: map[string]any{
						"type": "object",
						"properties": map[string]any{
							"entry":      map[string]any{"type": "string", "description": "可选入口节点 id（留空则使用 manifest.tasks[0].entry）"},
							"debugNode":  map[string]any{"type": "string", "description": "可选：传入节点 id 时仅单独执行该节点（不触发后续 next/onError）"},
							"timeoutSec": map[string]any{"type": "integer", "description": "可选超时时间（秒），不传则默认 120 秒；传正整数则按指定时长生效（不设上限）"},
						},
					},
				},
			})
		}
		if len(deviceCtx.Devices) > 1 {
			injectMultiDeviceParam(tools, deviceCtx.Devices)
		}
	}

	return tools
}

func preserveWorkflowNodePositions(existing []WorkflowNode, updated []WorkflowNode) {
	existingPos := map[string][2]float64{}
	maxX := 80.0
	for _, n := range existing {
		existingPos[n.ID] = [2]float64{n.X, n.Y}
		if n.X > maxX {
			maxX = n.X
		}
	}
	newIdx := 0
	for i := range updated {
		n := &updated[i]
		if pos, ok := existingPos[n.ID]; ok && n.X == 0 && n.Y == 0 {
			n.X, n.Y = pos[0], pos[1]
		} else if _, ok := existingPos[n.ID]; !ok && n.X == 0 && n.Y == 0 {
			n.X = maxX + 260 + float64(newIdx%3)*260
			n.Y = 120 + float64(newIdx/3)*180
			newIdx++
		}
	}
}

type aiToolOutput struct {
	Unknown     bool
	OK          bool
	Summary     string
	TextForLLM  string
	ImageBase64 string
}

type aiAssistCallbacks struct {
	EditTargets       []editTarget
	Workspace         *assistWorkspace
	Action            string
	ReadOnly          bool
	SelectedNodeID    string
	OnText            func(chunk string)
	OnReasoning       func(chunk string)
	OnStage           func(stage string)
	OnToolCall        func(step aiToolStep)
	OnToolResult      func(step aiToolStep)
	OnWorkflowUpdate  func(wf Workflow, summary string, valid bool, validationError string)
	OnAskUser         func(q aiUserQuestion)
	FetchRecentRuns   func(ctx context.Context, limit int) aiToolOutput
	RunDraftDebug     func(ctx context.Context, graph Workflow, images []WorkflowImage, models []WorkflowModel, entry string, debugNode string, timeoutSec int) aiToolOutput
	CropTemplateImage func(ctx context.Context, name string, x, y, width, height int, overwrite bool) (WorkflowImage, aiToolOutput)
	TestRecognition   func(ctx context.Context, node WorkflowNode, fresh bool) aiToolOutput
}

type aiAssistDeviceContext struct {
	DeviceID        string
	DeviceName      string
	Devices         []aiDeviceInfo
	AllowControl    bool
	AllowShell      bool
	SupportsControl bool
	ExecuteTool     func(ctx context.Context, call aiToolCall) aiToolOutput
}

func normalizeAssistActionName(raw string) string {
	switch strings.ToLower(strings.TrimPrefix(strings.TrimSpace(raw), "/")) {
	case "explore", "edit", "inspect", "plan", "fix":
		return strings.ToLower(strings.TrimPrefix(strings.TrimSpace(raw), "/"))
	default:
		return ""
	}
}

func resolveAssistAction(explicit string, history []aiAssistHistoryItem) (string, []aiAssistHistoryItem) {
	action := normalizeAssistActionName(explicit)
	out := make([]aiAssistHistoryItem, len(history))
	copy(out, history)
	if action != "" {
		return action, out
	}
	for i := len(out) - 1; i >= 0; i-- {
		if out[i].Role != "user" {
			continue
		}
		trimmed := strings.TrimSpace(out[i].Content)
		if !strings.HasPrefix(trimmed, "/") {
			break
		}
		fields := strings.Fields(trimmed)
		if len(fields) == 0 {
			break
		}
		if parsed := normalizeAssistActionName(fields[0]); parsed != "" {
			action = parsed
			rest := strings.TrimSpace(strings.TrimPrefix(trimmed, fields[0]))
			if rest != "" {
				out[i].Content = rest
			}
		}
		break
	}
	return action, out
}

func describeToolCall(call aiToolCall) string {
	switch call.Tool {
	case "search_project":
		return "搜索项目"
	case "search_templates":
		return "查找模板"
	case "search_docs":
		return "查询节点说明"
	case "search_runs":
		return "搜索历史记录"
	case "web_search":
		return "联网搜索"
	case "spawn_agent":
		return "子助手 · " + shortText(cleanNote(call.Question), 48)
	case "parallel_review":
		return fmt.Sprintf("并行分析 %d 个问题", len(call.Tasks))
	case "todo_write":
		return "更新任务进度"
	case "todo_read":
		return "查看任务清单"
	case "save_template_image":
		return "保存上传的 PNG"
	case "copy_template":
		return "复制模板"
	case "sandbox_exec":
		return "沙箱执行命令"
	case "sandbox_read_file":
		return "读取沙箱文件"
	case "sandbox_write_file":
		return "写入沙箱文件"
	case "ask_user":
		return "向用户确认"
	case "validate_workflow":
		return "校验当前工作流草稿"
	case "get_recent_runs":
		return "读取最近执行记录与日志"
	case "test_recognition":
		if strings.TrimSpace(call.NodeID) != "" {
			return fmt.Sprintf("测试节点「%s」识别命中", strings.TrimSpace(call.NodeID))
		}
		if call.Node != nil && strings.TrimSpace(call.Node.Recognition) != "" {
			return fmt.Sprintf("测试 %s 识别规则", strings.TrimSpace(call.Node.Recognition))
		}
		return "测试真机识别命中"
	case "run_draft_debug":
		if strings.TrimSpace(call.DebugNode) != "" {
			return fmt.Sprintf("真机调试节点「%s」", strings.TrimSpace(call.DebugNode))
		}
		if strings.TrimSpace(call.Entry) != "" {
			return fmt.Sprintf("真机试跑草稿（入口 %s）", strings.TrimSpace(call.Entry))
		}
		return "真机试跑当前工作流草稿"
	case "crop_template_image":
		name := strings.TrimSpace(call.Name)
		if name == "" {
			name = "模板图片"
		}
		return fmt.Sprintf("裁剪模板图片「%s」(%d,%d %dx%d)", name, call.X, call.Y, call.Width, call.Height)
	case "capture_widgets":
		return "抓取真机画面与控件树"
	case "capture_ocr":
		return "抓取真机画面与 OCR 文字"
	case "capture_webview_dom":
		if strings.TrimSpace(call.Keyword) != "" {
			return fmt.Sprintf("抓取 WebView DOM（关键词：%s）", strings.TrimSpace(call.Keyword))
		}
		return "抓取真机 WebView DOM 树"
	case "webview_action":
		op := strings.TrimSpace(call.Op)
		if op == "" {
			op = "click"
		}
		target := strings.TrimSpace(call.Selector)
		if target == "" {
			target = strings.TrimSpace(call.Text)
		}
		if target != "" {
			return fmt.Sprintf("WebView %s「%s」", op, target)
		}
		return "执行 WebView DOM 操作（" + op + "）"
	case "list_apps":
		if strings.TrimSpace(call.Keyword) != "" {
			return fmt.Sprintf("查询真机应用（%s）", strings.TrimSpace(call.Keyword))
		}
		return "读取真机已安装应用列表"
	case "device_action":
		switch strings.ToLower(strings.TrimSpace(call.Action)) {
		case "click":
			return fmt.Sprintf("真机点击 (%d, %d)", call.X, call.Y)
		case "swipe":
			return fmt.Sprintf("真机滑动 (%d,%d)→(%d,%d)", call.X, call.Y, call.EndX, call.EndY)
		case "input":
			return "真机输入文本"
		case "key":
			return fmt.Sprintf("真机按键 keyCode=%d", call.KeyCode)
		case "startapp":
			return fmt.Sprintf("真机打开应用 %s", call.Package)
		case "stopapp":
			return fmt.Sprintf("真机停止应用 %s", call.Package)
		case "sleep":
			return fmt.Sprintf("等待 %dms", call.DurationMs)
		default:
			return "执行真机操作"
		}
	case "device_shell":
		cmd := strings.TrimSpace(call.Command)
		if len(cmd) > 48 {
			cmd = cmd[:48] + "…"
		}
		if cmd != "" {
			return "执行真机 Shell：" + cmd
		}
		return "执行真机 Shell"
	case "device_display":
		if strings.EqualFold(strings.TrimSpace(call.Op), "reset") {
			return "恢复真机默认分辨率"
		}
		return "切换真机为 16:9 横屏模式"
	case "plugin_upstream":
		if name := map[string]string{"status": "查看上游来源和快照", "check": "检查上游变更", "apply": "同步上游到草稿", "rollback": "恢复同步快照", "bind": "绑定上游仓库", "unbind": "解除上游绑定", "schedule": "设置上游检查"}[call.Op]; name != "" {
			return name
		}
		return "插件上游同步"
	case "inspect_mfw_project":
		if u := strings.TrimSpace(call.GithubURL); u != "" {
			return "解析 MFW 项目：" + u
		}
		return "解析 MFW 项目结构"
	case "import_mfw_to_draft":
		if len(call.Groups) > 0 {
			return "导入 MFW 分组到画布：" + strings.Join(call.Groups, "、")
		}
		if len(call.Tasks) > 0 {
			return fmt.Sprintf("导入 %d 个 MFW 任务到画布", len(call.Tasks))
		}
		return "导入 MFW 任务到当前画布"
	case "convert_mfw_project":
		if id := strings.TrimSpace(call.PluginID); id != "" {
			return "打包转换 MFW 插件：" + id
		}
		return "打包转换 MFW 项目为插件"
	case "list_orchestrations":
		return "查询多设备联动编排列表"
	case "save_orchestration":
		if n := strings.TrimSpace(call.Name); n != "" {
			return "保存联动编排「" + n + "」"
		}
		return "保存多设备联动编排"
	case "run_orchestration":
		return "运行多设备联动编排"
	case "stop_orchestration_run":
		return "停止多设备联动执行"
	case "shared_var":
		op := strings.TrimSpace(call.Op)
		if op == "" {
			op = "list"
		}
		if k := strings.TrimSpace(call.Key); k != "" {
			return fmt.Sprintf("共享变量 %s（%s）", op, k)
		}
		return "查询跨设备共享变量"
	case "upsert_node":
		if call.Node != nil {
			name := strings.TrimSpace(call.Node.Label)
			if name == "" {
				name = strings.TrimSpace(call.Node.ID)
			}
			if name != "" {
				return fmt.Sprintf("写入节点「%s」", name)
			}
		}
		return "写入画布节点"
	case "connect_nodes":
		return fmt.Sprintf("连线 %s → %s", strings.TrimSpace(call.From), strings.TrimSpace(call.To))
	case "delete_node":
		id := strings.TrimSpace(call.NodeID)
		if id == "" && call.Node != nil {
			id = strings.TrimSpace(call.Node.ID)
		}
		if id != "" {
			return fmt.Sprintf("删除节点「%s」", id)
		}
		return "删除画布节点"
	case "upsert_subflow":
		if call.Subflow != nil && strings.TrimSpace(call.Subflow.Name) != "" {
			return fmt.Sprintf("写入子流程「%s」", strings.TrimSpace(call.Subflow.Name))
		}
		return "写入子流程"
	case "delete_subflow":
		if id := strings.TrimSpace(call.SubflowID); id != "" {
			return fmt.Sprintf("删除子流程「%s」", id)
		}
		return "删除子流程"
	case "replace_workflow":
		if sum := strings.TrimSpace(call.Summary); sum != "" {
			return fmt.Sprintf("替换工作流（%s）", sum)
		}
		return "整体替换工作流"
	default:
		return "调用工具 " + call.Tool
	}
}

func cloneWorkflow(w Workflow) Workflow {
	raw, err := json.Marshal(w)
	if err != nil {
		return w
	}
	var out Workflow
	if json.Unmarshal(raw, &out) != nil {
		return w
	}
	return out
}

func isWorkflowMutationTool(tool string) bool {
	switch tool {
	case "upsert_node", "connect_nodes", "delete_node", "upsert_subflow", "delete_subflow", "replace_workflow":
		return true
	default:
		return false
	}
}

func applyWorkflowEdge(from *WorkflowNode, toID, edge string) {
	switch strings.ToLower(strings.TrimSpace(edge)) {
	case "onerror":
		from.OnError = toID
	case "nextbranches", "branch":
		for _, existing := range from.NextBranches {
			if existing == toID {
				return
			}
		}
		from.NextBranches = append(from.NextBranches, toID)
	default:
		from.Next = toID
	}
}

func applyWorkflowMutation(
	graph *Workflow,
	call aiToolCall,
	images []WorkflowImage,
	models []WorkflowModel,
) (ok bool, summary string, valid bool, validationErr string, textForLLM string) {
	resolveTargetNodes := func(subflowID string) (*[]WorkflowNode, *WorkflowSubflow, string) {
		sfID := strings.TrimSpace(subflowID)
		if sfID == "" {
			return &graph.Nodes, nil, ""
		}
		for i := range graph.Subflows {
			if graph.Subflows[i].ID == sfID {
				return &graph.Subflows[i].Nodes, &graph.Subflows[i], ""
			}
		}
		return nil, nil, fmt.Sprintf("子流程 %q 不存在，请先调用 upsert_subflow 创建。", sfID)
	}

	switch call.Tool {
	case "upsert_subflow":
		if call.Subflow == nil || strings.TrimSpace(call.Subflow.ID) == "" {
			return false, "缺少子流程 id", false, "", "upsert_subflow 失败：subflow 对象及其 id 不能为空。"
		}
		sf := *call.Subflow
		sf.ID = strings.TrimSpace(sf.ID)
		sf.Name = strings.TrimSpace(sf.Name)
		if sf.Name == "" {
			sf.Name = sf.ID
		}
		sf.Entry = strings.TrimSpace(sf.Entry)
		if sf.Nodes == nil {
			sf.Nodes = []WorkflowNode{}
		}
		updated := false
		for i := range graph.Subflows {
			if graph.Subflows[i].ID == sf.ID {
				if len(sf.Nodes) == 0 && len(graph.Subflows[i].Nodes) > 0 {
					sf.Nodes = graph.Subflows[i].Nodes
				}
				if sf.Entry == "" {
					sf.Entry = graph.Subflows[i].Entry
				}
				graph.Subflows[i] = sf
				updated = true
				break
			}
		}
		if !updated {
			graph.Subflows = append(graph.Subflows, sf)
			summary = fmt.Sprintf("新增子流程「%s」", sf.Name)
		} else {
			summary = fmt.Sprintf("更新子流程「%s」", sf.Name)
		}

	case "delete_subflow":
		sfID := strings.TrimSpace(call.SubflowID)
		found := -1
		for i := range graph.Subflows {
			if graph.Subflows[i].ID == sfID {
				found = i
				break
			}
		}
		if found < 0 {
			return false, "子流程不存在", false, "", fmt.Sprintf("delete_subflow 失败：子流程 %q 不存在。", sfID)
		}
		name := graph.Subflows[found].Name
		graph.Subflows = append(graph.Subflows[:found], graph.Subflows[found+1:]...)
		summary = fmt.Sprintf("已删除子流程「%s」", name)

	case "upsert_node":
		if call.Node == nil || strings.TrimSpace(call.Node.ID) == "" {
			return false, "缺少节点 id", false, "", "upsert_node 失败：node 对象及其 id 不能为空。"
		}
		targetNodes, targetSF, errMsg := resolveTargetNodes(call.SubflowID)
		if errMsg != "" {
			return false, "子流程不存在", false, "", "upsert_node 失败：" + errMsg
		}
		node := *call.Node
		node.ID = strings.TrimSpace(node.ID)
		if strings.TrimSpace(node.Label) == "" {
			node.Label = node.ID
		}
		if strings.TrimSpace(node.Recognition) == "" {
			node.Recognition = "DirectHit"
		}
		if strings.TrimSpace(node.Action) == "" {
			node.Action = "DoNothing"
		}

		nodes := *targetNodes
		predIdx := -1
		afterID := strings.TrimSpace(call.AfterNodeID)
		if afterID != "" {
			for i := range nodes {
				if nodes[i].ID == afterID {
					predIdx = i
					break
				}
			}
		}

		existingIdx := -1
		maxX := 80.0
		for i := range nodes {
			if nodes[i].X > maxX {
				maxX = nodes[i].X
			}
			if nodes[i].ID == node.ID {
				existingIdx = i
			}
		}

		if existingIdx >= 0 {
			if node.X == 0 && node.Y == 0 {
				node.X = nodes[existingIdx].X
				node.Y = nodes[existingIdx].Y
			}
			nodes[existingIdx] = node
			summary = fmt.Sprintf("更新节点「%s」", node.Label)
		} else {
			if node.X == 0 && node.Y == 0 {
				if predIdx >= 0 {
					nx := nodes[predIdx].X + 260
					ny := nodes[predIdx].Y
					for {
						conflict := false
						for _, other := range nodes {
							if math.Abs(other.X-nx) < 120 && math.Abs(other.Y-ny) < 80 {
								conflict = true
								break
							}
						}
						if !conflict {
							break
						}
						ny += 140
					}
					node.X, node.Y = nx, ny
				} else {
					node.X = maxX + 260
					node.Y = 120
				}
			}
			nodes = append(nodes, node)
			summary = fmt.Sprintf("新增节点「%s」", node.Label)
		}

		if predIdx >= 0 && afterID != node.ID {
			applyWorkflowEdge(&nodes[predIdx], node.ID, call.Edge)
		}
		*targetNodes = nodes

		nodeExists := func(id string) bool {
			for _, n := range nodes {
				if n.ID == id {
					return true
				}
			}
			return false
		}
		if targetSF != nil {
			if call.SetEntry || !nodeExists(targetSF.Entry) {
				targetSF.Entry = node.ID
			}
			summary = fmt.Sprintf("%s（子流程「%s」）", summary, targetSF.Name)
		} else {
			if len(graph.Manifest.Tasks) == 0 {
				graph.Manifest.Tasks = []Action{{ID: "main", Name: "主任务", Entry: node.ID}}
			} else if call.SetEntry || !nodeExists(graph.Manifest.Tasks[0].Entry) {
				graph.Manifest.Tasks[0].Entry = node.ID
			}
		}

	case "connect_nodes":
		targetNodes, _, errMsg := resolveTargetNodes(call.SubflowID)
		if errMsg != "" {
			return false, "子流程不存在", false, "", "connect_nodes 失败：" + errMsg
		}
		nodes := *targetNodes
		fromID := strings.TrimSpace(call.From)
		toID := strings.TrimSpace(call.To)
		fromIdx, toIdx := -1, -1
		for i := range nodes {
			if nodes[i].ID == fromID {
				fromIdx = i
			}
			if nodes[i].ID == toID {
				toIdx = i
			}
		}
		if fromIdx < 0 || toIdx < 0 {
			return false, "节点不存在", false, "", fmt.Sprintf("connect_nodes 失败：起点 %q 或终点 %q 不存在。", fromID, toID)
		}
		applyWorkflowEdge(&nodes[fromIdx], toID, call.Edge)
		*targetNodes = nodes
		summary = fmt.Sprintf("已连线 %s → %s", fromID, toID)

	case "delete_node":
		targetNodes, targetSF, errMsg := resolveTargetNodes(call.SubflowID)
		if errMsg != "" {
			return false, "子流程不存在", false, "", "delete_node 失败：" + errMsg
		}
		nodes := *targetNodes
		targetID := strings.TrimSpace(call.NodeID)
		if targetID == "" && call.Node != nil {
			targetID = strings.TrimSpace(call.Node.ID)
		}
		foundIdx := -1
		for i := range nodes {
			if nodes[i].ID == targetID {
				foundIdx = i
				break
			}
		}
		if foundIdx < 0 {
			return false, "节点不存在", false, "", fmt.Sprintf("delete_node 失败：节点 %q 不存在。", targetID)
		}
		nodes = append(nodes[:foundIdx], nodes[foundIdx+1:]...)
		for i := range nodes {
			if nodes[i].Next == targetID {
				nodes[i].Next = ""
			}
			if nodes[i].OnError == targetID {
				nodes[i].OnError = ""
			}
			if len(nodes[i].NextBranches) > 0 {
				kept := nodes[i].NextBranches[:0]
				for _, b := range nodes[i].NextBranches {
					if b != targetID {
						kept = append(kept, b)
					}
				}
				nodes[i].NextBranches = kept
			}
		}
		*targetNodes = nodes
		if targetSF != nil {
			if targetSF.Entry == targetID {
				if len(nodes) > 0 {
					targetSF.Entry = nodes[0].ID
				} else {
					targetSF.Entry = ""
				}
			}
		} else if len(graph.Manifest.Tasks) > 0 && graph.Manifest.Tasks[0].Entry == targetID && len(nodes) > 0 {
			graph.Manifest.Tasks[0].Entry = nodes[0].ID
		}
		summary = fmt.Sprintf("已删除节点「%s」", targetID)

	case "replace_workflow":
		if call.Workflow == nil || (len(call.Workflow.Nodes) == 0 && len(call.Workflow.Manifest.Tasks) == 0) {
			return false, "工作流内容为空", false, "", "replace_workflow 失败：workflow 对象不能为空，必须包含 manifest 和 nodes。"
		}
		wf := cloneWorkflow(*call.Workflow)
		wf.Manifest.ID = graph.Manifest.ID
		if wf.Manifest.Version == "" {
			wf.Manifest.Version = graph.Manifest.Version
		}
		if wf.Manifest.Name == "" {
			wf.Manifest.Name = graph.Manifest.Name
		}
		preserveWorkflowNodePositions(graph.Nodes, wf.Nodes)
		*graph = wf
		summary = strings.TrimSpace(call.Summary)
		if summary == "" {
			summary = "整体更新工作流"
		}

	default:
		return false, "未知画布工具", false, "", "未知画布工具：" + call.Tool
	}

	_, err := compileWorkflow(*graph, images, models...)
	if err != nil {
		validationErr = err.Error()
		textForLLM = fmt.Sprintf("画布已更新（%s，当前共 %d 个节点），但校验存在提示：%s。你可以继续修改或补齐后续节点。",
			summary, len(graph.Nodes), validationErr)
		return true, fmt.Sprintf("%s（共 %d 个节点，待完善校验）", summary, len(graph.Nodes)), false, validationErr, textForLLM
	}
	textForLLM = fmt.Sprintf("画布已实时更新并通过校验（%s，当前共 %d 个节点）。", summary, len(graph.Nodes))
	return true, fmt.Sprintf("%s（共 %d 个节点，校验通过）", summary, len(graph.Nodes)), true, "", textForLLM
}

func formatWidgetSnapshotForLLM(data *widgetSnapshotData, keyword string) (summary string, text string) {
	const maxWidgetsForLLM = 300
	type compactWidget struct {
		PackageName string `json:"packageName,omitempty"`
		ResourceID  string `json:"resourceId,omitempty"`
		Text        string `json:"text,omitempty"`
		Description string `json:"description,omitempty"`
		ClassName   string `json:"className,omitempty"`
		Clickable   bool   `json:"clickable,omitempty"`
		Bounds      []int  `json:"bounds"`
		Center      [2]int `json:"center"`
	}
	kw := strings.ToLower(strings.TrimSpace(keyword))
	var tier1, tier2, tier3 []compactWidget
	totalInformative := 0
	for _, w := range data.Widgets {
		if len(w.Bounds) != 4 {
			continue
		}
		hasText := strings.TrimSpace(w.Text) != "" || strings.TrimSpace(w.Description) != ""
		hasID := strings.TrimSpace(w.ResourceID) != ""
		clickable := w.Clickable == "true"
		if !hasText && !hasID && !clickable {
			continue
		}
		if kw != "" {
			if !strings.Contains(strings.ToLower(w.Text), kw) &&
				!strings.Contains(strings.ToLower(w.Description), kw) &&
				!strings.Contains(strings.ToLower(w.ResourceID), kw) &&
				!strings.Contains(strings.ToLower(w.Class), kw) {
				continue
			}
		}
		totalInformative++
		cx := (w.Bounds[0] + w.Bounds[2]) / 2
		cy := (w.Bounds[1] + w.Bounds[3]) / 2
		item := compactWidget{
			PackageName: w.Package,
			ResourceID:  w.ResourceID,
			Text:        w.Text,
			Description: w.Description,
			ClassName:   w.Class,
			Clickable:   clickable,
			Bounds:      w.Bounds,
			Center:      [2]int{cx, cy},
		}
		switch {
		case hasText:
			tier1 = append(tier1, item)
		case hasID && clickable:
			tier2 = append(tier2, item)
		default:
			tier3 = append(tier3, item)
		}
	}
	items := make([]compactWidget, 0, min(totalInformative, maxWidgetsForLLM))
	for _, bucket := range [][]compactWidget{tier1, tier2, tier3} {
		for _, it := range bucket {
			if len(items) >= maxWidgetsForLLM {
				break
			}
			items = append(items, it)
		}
		if len(items) >= maxWidgetsForLLM {
			break
		}
	}
	encoded, _ := json.Marshal(items)
	if kw != "" {
		summary = fmt.Sprintf("分辨率 %dx%d，关键词「%s」匹配到 %d 个控件（总计 %d）", data.Width, data.Height, strings.TrimSpace(keyword), len(items), len(data.Widgets))
	} else {
		summary = fmt.Sprintf("分辨率 %dx%d，提取到 %d 个关键控件（总计 %d）", data.Width, data.Height, len(items), len(data.Widgets))
	}
	truncNote := ""
	if totalInformative > len(items) {
		truncNote = fmt.Sprintf("\n（已按有文字/描述优先保留前 %d 个，另有 %d 个次要容器未展开；如需检索特定元素可传 keyword 参数）", len(items), totalInformative-len(items))
	}
	text = fmt.Sprintf("真机控件树快照结果：\n- 屏幕分辨率：%dx%d（旋转=%d）\n- 关键控件列表（共 %d 个）：%s\n%s",
		data.Width, data.Height, data.Rotation, len(items), truncNote, string(encoded))
	return summary, text
}

// maaScaledSize returns MaaFramework's internal 720p short-side coordinate dimensions
// used by OCR/TemplateMatch recognition boxes and workflow ROI fields.
func maaScaledSize(width, height int) (int, int) {
	if width <= 0 || height <= 0 {
		return width, height
	}
	shortSide := width
	if height < shortSide {
		shortSide = height
	}
	scale := 720.0 / float64(shortSide)
	return int(math.Round(float64(width) * scale)), int(math.Round(float64(height) * scale))
}

func formatOcrSnapshotForLLM(data *ocrSnapshotData) (summary string, text string) {
	const maxOCRForLLM = 200
	type compactOCR struct {
		Text   string  `json:"text"`
		Score  float64 `json:"score"`
		Bounds []int   `json:"bounds"`
		Center [2]int  `json:"center"`
	}
	items := make([]compactOCR, 0, min(len(data.Items), maxOCRForLLM))
	for _, it := range data.Items {
		if len(it.Bounds) != 4 || strings.TrimSpace(it.Text) == "" {
			continue
		}
		items = append(items, compactOCR{
			Text:   it.Text,
			Score:  math.Round(it.Score*100) / 100,
			Bounds: it.Bounds,
			Center: [2]int{(it.Bounds[0] + it.Bounds[2]) / 2, (it.Bounds[1] + it.Bounds[3]) / 2},
		})
		if len(items) >= maxOCRForLLM {
			break
		}
	}
	encoded, _ := json.Marshal(items)
	maaW, maaH := maaScaledSize(data.Width, data.Height)
	summary = fmt.Sprintf("OCR 坐标系 %dx%d（物理 %dx%d），识别到 %d 条文字", maaW, maaH, data.Width, data.Height, len(items))
	text = fmt.Sprintf("真机 OCR 快照结果：\n- Maa OCR/ROI 坐标系：%dx%d（短边 720 缩放，对应物理分辨率 %dx%d；写 OCR/TemplateMatch 节点的 roi 请直接使用下方 bounds 坐标系，勿套用控件树物理坐标）\n- 识别文字（共 %d 条）：\n%s",
		maaW, maaH, data.Width, data.Height, len(items), string(encoded))
	return summary, text
}

func (s *server) makeDeviceToolExecutor(deviceID string, allowControl bool, allowShell bool, onScreenshot func([]byte)) func(ctx context.Context, call aiToolCall) aiToolOutput {
	return func(ctx context.Context, call aiToolCall) aiToolOutput {
		switch call.Tool {
		case "get_runtime_environment", "get_execution_state", "recover_device", "get_display_state", "get_foreground_app", "inspect_coordinates", "diagnose_run":
			return s.runtimeDiagnostic(ctx, deviceID, call, allowControl)
		case "capture_widgets":
			data, err := s.captureWidgetSnapshotSync(ctx, deviceID)
			if err != nil {
				return aiToolOutput{OK: false, Summary: err.Error(), TextForLLM: "工具执行失败：" + err.Error()}
			}
			summary, text := formatWidgetSnapshotForLLM(data, call.Keyword)
			imgB64 := ""
			if len(data.Image) > 0 {
				if onScreenshot != nil {
					onScreenshot(data.Image)
				}
				imgB64 = base64.StdEncoding.EncodeToString(data.Image)
			}
			return aiToolOutput{OK: true, Summary: summary, TextForLLM: text, ImageBase64: imgB64}

		case "capture_ocr":
			data, err := s.captureOcrSnapshotSync(ctx, deviceID)
			if err != nil {
				return aiToolOutput{OK: false, Summary: err.Error(), TextForLLM: "工具执行失败：" + err.Error()}
			}
			summary, text := formatOcrSnapshotForLLM(data)
			imgB64 := ""
			if len(data.Image) > 0 {
				if onScreenshot != nil {
					onScreenshot(data.Image)
				}
				imgB64 = base64.StdEncoding.EncodeToString(data.Image)
			}
			return aiToolOutput{OK: true, Summary: summary, TextForLLM: text, ImageBase64: imgB64}

		case "list_apps":
			res, err := s.listLauncherAppsSync(ctx, deviceID)
			if err != nil {
				return aiToolOutput{OK: false, Summary: err.Error(), TextForLLM: "工具执行失败：" + err.Error()}
			}
			kw := strings.ToLower(strings.TrimSpace(call.Keyword))
			type compactApp struct {
				Name    string `json:"name"`
				Package string `json:"package"`
			}
			matched := make([]compactApp, 0, 80)
			for _, app := range res.Apps {
				if kw != "" && !strings.Contains(strings.ToLower(app.Name), kw) && !strings.Contains(strings.ToLower(app.Package), kw) {
					continue
				}
				matched = append(matched, compactApp{Name: app.Name, Package: app.Package})
				if len(matched) >= 80 {
					break
				}
			}
			encoded, _ := json.Marshal(matched)
			summary := fmt.Sprintf("找到 %d 个应用", len(matched))
			return aiToolOutput{
				OK:         true,
				Summary:    summary,
				TextForLLM: fmt.Sprintf("真机已安装应用（共 %d 个）：\n%s", len(matched), string(encoded)),
			}

		case "capture_webview_dom":
			payload := remoteActionPayload{
				Action:  "webview_dom",
				Keyword: call.Keyword,
				Package: call.Package,
			}
			data, err := s.executeRemoteActionWithData(ctx, deviceID, payload)
			if err != nil {
				return aiToolOutput{OK: false, Summary: err.Error(), TextForLLM: "抓取 WebView DOM 失败：" + err.Error()}
			}
			if len(data) > 24000 {
				data = data[:24000] + "\n...(DOM 已截断，请传 keyword 缩小范围)"
			}
			return aiToolOutput{
				OK:         true,
				Summary:    "已获取 WebView DOM 树",
				TextForLLM: "当前 WebView DOM 快照（JSON）：\n" + data,
			}

		case "webview_action":
			if !allowControl {
				msg := "用户未开启「允许 AI 操控真机」，无法执行 WebView 操作。"
				return aiToolOutput{OK: false, Summary: "未授权操控真机", TextForLLM: msg}
			}
			payload := remoteActionPayload{
				Action:   "webview_action",
				Op:       call.Op,
				Selector: call.Selector,
				Text:     call.Text,
				JS:       call.JS,
				Index:    call.Index,
				Package:  call.Package,
			}
			data, err := s.executeRemoteActionWithData(ctx, deviceID, payload)
			if err != nil {
				return aiToolOutput{OK: false, Summary: err.Error(), TextForLLM: "WebView 操作失败：" + err.Error()}
			}
			summary := "执行成功"
			if strings.TrimSpace(data) != "" {
				summary = "返回：" + strings.TrimSpace(data)
				if len([]rune(summary)) > 80 {
					summary = string([]rune(summary)[:80]) + "…"
				}
			}
			return aiToolOutput{
				OK:         true,
				Summary:    summary,
				TextForLLM: fmt.Sprintf("WebView 操作已成功执行（%s）。返回值：%s", describeToolCall(call), data),
			}

		case "device_action":
			if !allowControl {
				msg := "用户未开启「允许 AI 操控真机」，无法执行点击/滑动/启停应用等操作，请先向用户说明或仅基于画面分析。"
				return aiToolOutput{OK: false, Summary: "未授权操控真机", TextForLLM: msg}
			}
			payload := remoteActionPayload{
				Action:     call.Action,
				X:          call.X,
				Y:          call.Y,
				EndX:       call.EndX,
				EndY:       call.EndY,
				Text:       call.Text,
				KeyCode:    call.KeyCode,
				Package:    call.Package,
				DurationMs: call.DurationMs,
			}
			if err := s.executeRemoteActionSync(ctx, deviceID, payload); err != nil {
				return aiToolOutput{OK: false, Summary: err.Error(), TextForLLM: "真机操作失败：" + err.Error()}
			}
			return aiToolOutput{
				OK:         true,
				Summary:    "已下发，效果未验证",
				TextForLLM: fmt.Sprintf("真机操作已下发，业务效果未验证（%s）。如需确认页面变化，可继续调用 capture_widgets 或 capture_ocr 查看最新画面。", describeToolCall(call)),
			}

		case "device_shell":
			if !allowShell {
				msg := "用户未开启「允许执行 Shell」，无法在真机执行 Shell 命令。"
				return aiToolOutput{OK: false, Summary: "未授权执行 Shell", TextForLLM: msg}
			}
			timeoutSec := call.TimeoutSec
			if timeoutSec <= 0 {
				timeoutSec = 60
			}
			payload := remoteActionPayload{
				Action:     "shell",
				Command:    call.Command,
				TimeoutSec: timeoutSec,
			}
			data, err := s.executeRemoteActionWithData(ctx, deviceID, payload)
			if err != nil {
				return aiToolOutput{OK: false, Summary: err.Error(), TextForLLM: "真机 Shell 执行失败：" + err.Error()}
			}
			var res struct {
				ExitCode int    `json:"exitCode"`
				Output   string `json:"output"`
			}
			if json.Unmarshal([]byte(data), &res) == nil {
				summary := fmt.Sprintf("退出码 %d", res.ExitCode)
				out := strings.TrimSpace(res.Output)
				if out != "" {
					first := out
					if idx := strings.IndexByte(first, '\n'); idx >= 0 {
						first = first[:idx]
					}
					if len(first) > 120 {
						first = first[:120] + "…"
					}
					summary = fmt.Sprintf("退出码 %d · %s", res.ExitCode, first)
				}
				return aiToolOutput{
					OK:         res.ExitCode == 0,
					Summary:    summary,
					TextForLLM: fmt.Sprintf("Shell 命令（%s）执行完成，退出码：%d\n输出：\n%s", strings.TrimSpace(call.Command), res.ExitCode, res.Output),
				}
			}
			return aiToolOutput{
				OK:         true,
				Summary:    "执行完成",
				TextForLLM: "Shell 输出：\n" + data,
			}

		case "device_display":
			if !allowControl {
				msg := "用户未开启「允许 AI 操控真机」，无法调整真机分辨率与方向。"
				return aiToolOutput{OK: false, Summary: "未授权操控真机", TextForLLM: msg}
			}
			op := strings.ToLower(strings.TrimSpace(call.Op))
			var payload remoteActionPayload
			if op == "reset" {
				payload = remoteActionPayload{Action: "reset_display"}
			} else {
				payload = remoteActionPayload{
					Action:      "set_display",
					Width:       call.Width,
					Height:      call.Height,
					Orientation: call.Orientation,
				}
			}
			data, err := s.executeRemoteActionWithData(ctx, deviceID, payload)
			if err != nil {
				return aiToolOutput{OK: false, Summary: err.Error(), TextForLLM: "真机显示设置失败：" + err.Error()}
			}
			if op == "reset" {
				return aiToolOutput{OK: true, Summary: "已恢复默认分辨率", TextForLLM: "已恢复真机默认分辨率与旋转设置。" + data}
			}
			return aiToolOutput{OK: true, Summary: "已切换 16:9 横屏", TextForLLM: "已切换真机虚拟分辨率与方向，调试或运行结束后请记得恢复默认分辨率。" + data}

		default:
			msg := fmt.Sprintf("未知工具：%s", call.Tool)
			return aiToolOutput{OK: false, Summary: msg, TextForLLM: msg}
		}
	}
}

func runWorkflowAssist(
	ctx context.Context,
	cfg AIConfig,
	graph Workflow,
	images []WorkflowImage,
	models []WorkflowModel,
	history []aiAssistHistoryItem,
	imageBase64 string,
) (aiAssistResult, error) {
	return runWorkflowAssistAgent(ctx, cfg, graph, images, models, history, imageBase64, nil, aiAssistCallbacks{})
}

func runWorkflowAssistStream(
	ctx context.Context,
	cfg AIConfig,
	graph Workflow,
	images []WorkflowImage,
	models []WorkflowModel,
	history []aiAssistHistoryItem,
	imageBase64 string,
	onText func(chunk string),
	onStage func(stage string),
) (aiAssistResult, error) {
	return runWorkflowAssistAgent(ctx, cfg, graph, images, models, history, imageBase64, nil, aiAssistCallbacks{
		OnText:  onText,
		OnStage: onStage,
	})
}

const (
	aiMaxKeepToolImages    = 2
	aiSoftContextCharLimit = 90000
	aiMaxCompactRetries    = 2
)

func isToolImageMessage(m aiChatMessage) bool {
	if m.Role != "user" {
		return false
	}
	parts, ok := m.Content.([]map[string]any)
	if !ok || len(parts) == 0 {
		return false
	}
	hasImage := false
	for _, p := range parts {
		if p["type"] == "image_url" {
			hasImage = true
			break
		}
	}
	if !hasImage {
		return false
	}
	if text, ok := parts[0]["text"].(string); ok && strings.HasPrefix(text, "以上工具调用返回的") {
		return true
	}
	return false
}

// pruneAssistMessagesImages keeps at most keepLast tool-returned screenshots in messages,
// replacing older multimodal image messages with a lightweight text placeholder to avoid token bloat.
func pruneAssistMessagesImages(messages []aiChatMessage, keepLast int) int {
	if keepLast < 0 {
		keepLast = 0
	}
	kept := 0
	pruned := 0
	for i := len(messages) - 1; i >= 0; i-- {
		if !isToolImageMessage(messages[i]) {
			continue
		}
		if kept < keepLast {
			kept++
			continue
		}
		messages[i].Content = "[较早的真机截图已折叠以节省上下文，如需查看最新画面请重新采集]"
		pruned++
	}
	return pruned
}

func estimateMessagesChars(messages []aiChatMessage) int {
	total := 0
	for _, m := range messages {
		switch v := m.Content.(type) {
		case string:
			total += len(v)
		case []map[string]any:
			for _, p := range v {
				if p["type"] == "image_url" {
					total += 2500
				} else if t, ok := p["text"].(string); ok {
					total += len(t)
				}
			}
		}
		for _, tc := range m.ToolCalls {
			total += len(tc.Function.Name) + len(tc.Function.Arguments) + 32
		}
	}
	return total
}

func isContextOverflowError(err error) bool {
	if err == nil {
		return false
	}
	var response *modelHTTPError
	if errors.As(err, &response) {
		return classifyProvider(response).Kind == "context"
	}
	return overflowText(strings.ToLower(err.Error()))
}
func overflowText(lower string) bool {
	for _, kw := range []string{
		"context_length_exceeded",
		"maximum context length",
		"context length",
		"context window",
		"too many tokens",
		"token limit",
		"tokens exceed",
		"prompt is too long",
		"input is too long",
		"request too large",
		"exceeds the maximum",
		"reduce the length of the messages",
	} {
		if strings.Contains(lower, kw) {
			return true
		}
	}
	return false
}

// compactAssistMessages shrinks older tool outputs and, when aggressive is true or needed,
// drops the oldest completed tool-call round while preserving OpenAI assistant/tool_call_id pairing.
func compactAssistMessages(messages []aiChatMessage, aggressive bool) ([]aiChatMessage, bool) {
	changed := false
	keepImages := 1
	if aggressive {
		keepImages = 0
	}
	if pruneAssistMessagesImages(messages, keepImages) > 0 {
		changed = true
	}

	// Pass 1: truncate bulky older role="tool" outputs (keep the newest 4 intact, or 2 in aggressive mode).
	keepFullTools := 4
	if aggressive {
		keepFullTools = 2
	}
	toolSeen := 0
	for i := len(messages) - 1; i >= 0; i-- {
		if messages[i].Role != "tool" {
			continue
		}
		toolSeen++
		if toolSeen <= keepFullTools {
			continue
		}
		content, ok := messages[i].Content.(string)
		if !ok || len([]rune(content)) <= 450 {
			continue
		}
		runes := []rune(content)
		limit := 320
		if aggressive {
			limit = 160
		}
		messages[i].Content = fmt.Sprintf("%s\n...[较早的工具输出已压缩，原长 %d 字]", string(runes[:limit]), len(runes))
		changed = true
	}

	if !aggressive && estimateMessagesChars(messages) <= aiSoftContextCharLimit {
		return messages, changed
	}

	// Pass 2: drop the oldest completed tool-call round (assistant w/ ToolCalls + its tool responses + optional image user msg).
	// Always keep messages[0] (system prompt) and never drop the last round.
	firstToolRound := -1
	toolRoundCount := 0
	for i := 1; i < len(messages); i++ {
		if messages[i].Role == "assistant" && len(messages[i].ToolCalls) > 0 {
			if firstToolRound == -1 {
				firstToolRound = i
			}
			toolRoundCount++
		}
	}
	if firstToolRound != -1 && toolRoundCount >= 2 {
		end := firstToolRound + 1
		for end < len(messages) && messages[end].Role == "tool" {
			end++
		}
		if end < len(messages) && messages[end].Role == "user" {
			if isToolImageMessage(messages[end]) {
				end++
			} else if s, ok := messages[end].Content.(string); ok && strings.HasPrefix(s, "[较早的真机截图已折叠") {
				end++
			}
		}
		note := aiChatMessage{
			Role:    "user",
			Content: "[系统提示：为避免超出模型上下文窗口，较早的一轮工具调用记录已自动折叠；当前画布状态请以最新工具返回为准。]",
		}
		out := make([]aiChatMessage, 0, len(messages)-(end-firstToolRound)+1)
		out = append(out, messages[:firstToolRound]...)
		if len(out) == 0 || out[len(out)-1].Content != note.Content {
			out = append(out, note)
		}
		out = append(out, messages[end:]...)
		return out, true
	}

	// Pass 3: if still overflowing and there are older plain history turns before the latest user message, drop the oldest 2 messages after system.
	if aggressive && len(messages) > 4 && messages[3].Role != "tool" && len(messages[2].ToolCalls) == 0 {
		out := make([]aiChatMessage, 0, len(messages)-2)
		out = append(out, messages[0])
		out = append(out, messages[3:]...)
		return out, true
	}
	return messages, changed
}

func (s *server) makeRecentRunsFetcher(pluginID string) func(ctx context.Context, limit int) aiToolOutput {
	return func(ctx context.Context, limit int) aiToolOutput {
		if limit <= 0 {
			limit = 3
		}
		if limit > 5 {
			limit = 5
		}
		var allRuns []Run
		if err := s.db.WithContext(ctx).Where("items @> ?::jsonb", string(encoded([]map[string]string{{"pluginId": pluginID}}))).Order("created_at DESC").Limit(limit).Find(&allRuns).Error; err != nil {
			return aiToolOutput{OK: false, Summary: "查询运行记录失败", TextForLLM: "读取运行记录失败：" + err.Error()}
		}
		matched := make([]Run, 0, limit)
		for _, r := range allRuns {
			var items []Item
			if json.Unmarshal(r.Items, &items) != nil {
				continue
			}
			for _, it := range items {
				if it.PluginID == pluginID {
					matched = append(matched, r)
					break
				}
			}
			if len(matched) >= limit {
				break
			}
		}
		if len(matched) == 0 {
			return aiToolOutput{
				OK:         true,
				Summary:    "暂无历史运行记录",
				TextForLLM: "当前插件暂无历史运行记录。",
			}
		}

		var buf strings.Builder
		var failureImgB64 string
		fmt.Fprintf(&buf, "当前插件最近 %d 次运行记录：\n", len(matched))
		for idx, r := range matched {
			var items []Item
			if json.Unmarshal(r.Items, &items) != nil {
				continue
			}
			var indices []int
			for i, it := range items {
				if it.PluginID == pluginID {
					indices = append(indices, i+1)
				}
			}
			var events []RunEvent
			_ = s.db.WithContext(ctx).Where("run_id = ? AND current_item IN ?", r.ID, indices).Order("sequence DESC").Limit(15).Find(&events).Error
			for i, j := 0, len(events)-1; i < j; i, j = i+1, j-1 {
				events[i], events[j] = events[j], events[i]
			}
			fmt.Fprintf(&buf, "\n%d. Run %s（状态=%s，时间=%s，进度=%d%%）\n",
				idx+1, r.ID, r.Status, r.CreatedAt.Format("2006-01-02 15:04:05"), r.Progress)
			for _, ev := range events {
				fmt.Fprintf(&buf, "   - [%s] %s\n", ev.CreatedAt.Format("15:04:05"), ev.Message)
			}
			if failureImgB64 == "" && r.HasFailureImage && len(indices) == len(items) {
				var img RunFailureImage
				if s.db.WithContext(ctx).First(&img, "run_id = ?", r.ID).Error == nil && len(img.Image) > 0 {
					failureImgB64 = base64.StdEncoding.EncodeToString(img.Image)
				}
			}
		}
		summary := fmt.Sprintf("已读取最近 %d 次运行日志", len(matched))
		if failureImgB64 != "" {
			summary += "（含失败截图）"
		}
		return aiToolOutput{
			OK:          true,
			Summary:     summary,
			TextForLLM:  buf.String(),
			ImageBase64: failureImgB64,
		}
	}
}

// isolateSingleNodeDraft prepares a single-node draft for top-level non-loop nodes
// without cross-node ROI/coordinate dependencies so single-node AI runs work even
// before an Android client APK upgrade. Updated Android clients also honor payload["node"].
func isolateSingleNodeDraft(graph Workflow, debugNode string) (Workflow, bool) {
	if debugNode == "" || strings.Contains(debugNode, ":") {
		return graph, false
	}
	idx := -1
	for i := range graph.Nodes {
		if graph.Nodes[i].ID == debugNode {
			idx = i
			break
		}
	}
	if idx < 0 {
		return graph, false
	}
	n := graph.Nodes[idx]
	if n.Loop != nil || n.BreakLoop || n.ReturnTo != "" || n.Subflow != nil ||
		strings.TrimSpace(n.ROIReference) != "" || len(n.Coordinates) > 0 {
		return graph, false
	}
	isolated := cloneWorkflow(graph)
	isolated.Nodes[idx].Next = ""
	isolated.Nodes[idx].NextBranches = nil
	isolated.Nodes[idx].OnError = ""
	return isolated, true
}

func (s *server) makeDraftDebugRunner(pluginID, deviceID string) func(ctx context.Context, graph Workflow, images []WorkflowImage, models []WorkflowModel, entry string, debugNode string, timeoutSec int) aiToolOutput {
	return func(ctx context.Context, graph Workflow, images []WorkflowImage, models []WorkflowModel, entry string, debugNode string, timeoutSec int) aiToolOutput {
		debugNode = strings.TrimSpace(debugNode)
		if debugNode != "" && !debugNodeID(debugNode) {
			return aiToolOutput{OK: false, Summary: "节点 ID 无效", TextForLLM: "无效的调试节点 ID：" + debugNode}
		}
		if !s.debug.ready(deviceID) {
			return aiToolOutput{OK: false, Summary: "设备未就绪", TextForLLM: "当前设备未建立调试通道或版本不支持草稿调试，请确认设备在线且 AutoHub 辅助服务已启动。"}
		}
		packGraph := graph
		entry = strings.TrimSpace(entry)
		if debugNode != "" {
			if isolated, ok := isolateSingleNodeDraft(graph, debugNode); ok {
				packGraph = isolated
				entry = debugNode
			}
		}
		archive, err := packageWorkflow(packGraph, images, models...)
		if err != nil {
			return aiToolOutput{OK: false, Summary: "草稿打包失败", TextForLLM: "草稿未下发。请先解决打包错误，勿重复试跑或用重新导入覆盖草稿。文件类型不支持转换表示转换器不支持该类型，不能据此判断文件损坏或写入中断。错误：" + err.Error()}
		}
		if err := s.checkArchiveCapabilities(deviceID, archive); err != nil {
			return aiToolOutput{OK: false, Summary: "设备能力不匹配", TextForLLM: err.Error()}
		}
		taskName := graph.Manifest.Name
		if entry == "" {
			if len(graph.Manifest.Tasks) == 0 {
				return aiToolOutput{OK: false, Summary: "缺少入口任务", TextForLLM: "请先在 manifest.tasks 中配置至少一个入口任务。"}
			}
			entry = graph.Manifest.Tasks[0].Entry
			if graph.Manifest.Tasks[0].Name != "" {
				taskName = graph.Manifest.Tasks[0].Name
			}
		}
		if taskName == "" {
			taskName = pluginID
		}
		sig := base64.StdEncoding.EncodeToString(ed25519.Sign(s.key, archive))
		draftPkgID := s.draftDebug.put(deviceID, archive, sig)

		items := []gin.H{{
			"name":           taskName + "（AI 草稿试跑）",
			"pluginId":       pluginID,
			"version":        graph.Manifest.Version,
			"entry":          entry,
			"configuration":  gin.H{"count": 1},
			"draftPackageId": draftPkgID,
			"draftSignature": sig,
		}}
		run := Run{
			ID:       randomID(),
			DeviceID: deviceID,
			Source:   "ai",
			Items:    encoded(items),
			Status:   "queued",
		}
		payload := gin.H{
			"id":    run.ID,
			"items": items,
		}
		job := jobFrom(ctx)
		if job != nil {
			payload["observe"] = true
		}
		if debugNode != "" {
			payload["node"] = debugNode
		}
		err = s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
			if err := reserveRun(tx, &run); err != nil {
				return workflowConflict("设备已有运行中的任务批次")
			}
			if job != nil {
				if err := job.link(tx, run.ID); err != nil {
					return err
				}
			}
			payload["items"] = injectSecretsIntoRawItems(tx, items)
			return tx.Create(&Command{
				ID:       randomID(),
				DeviceID: deviceID,
				Kind:     "run",
				Payload:  encoded(payload),
			}).Error
		})
		if err != nil {
			return aiToolOutput{OK: false, Summary: "下发试跑失败", TextForLLM: "无法启动草稿试跑：" + err.Error()}
		}

		if job != nil {
			job.mu.Lock()
			job.view.RunID = run.ID
			job.view.Device = deviceID
			job.mu.Unlock()
			defer job.releasePreview(deviceID)
		}
		if timeoutSec <= 0 {
			timeoutSec = 120
		}
		deadline := time.Now().Add(time.Duration(timeoutSec) * time.Second)
		ticker := time.NewTicker(1200 * time.Millisecond)
		defer ticker.Stop()

		timedOut := false
		canceled := false
		var latest Run
		for {
			if err := s.db.WithContext(ctx).First(&latest, "id = ?", run.ID).Error; err == nil {
				if job != nil {
					job.sample(ctx, latest)
				}
				if terminal(latest.Status) || latest.Status == "unconfirmed" {
					break
				}
			}
			if !deadline.IsZero() && time.Now().After(deadline) {
				timedOut = true
				break
			}
			select {
			case <-ctx.Done():
				canceled = true
			case <-ticker.C:
			}
			if canceled {
				break
			}
		}

		if timedOut || canceled {
			stopCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			stopErr := s.requestStop(stopCtx, run.ID, false)
			if job != nil {
				job.outcome = "unconfirmed"
				if stopErr == nil {
					for i := 0; i < 12 && stopCtx.Err() == nil; i++ {
						var state Run
						if s.db.WithContext(stopCtx).First(&state, "id = ?", run.ID).Error != nil || state.Status != "stopping" {
							break
						}
						time.Sleep(250 * time.Millisecond)
					}
				}
			}
			if err := s.db.WithContext(stopCtx).First(&latest, "id = ?", run.ID).Error; err != nil || (stopErr != nil && !terminal(latest.Status) && latest.Status != "unconfirmed") {
				return aiToolOutput{Summary: "试跑状态待核实", TextForLLM: "无法确认停止请求或设备状态，请在执行记录核实任务 " + run.ID + "，暂停重试与设备操作。"}
			}
			if terminal(latest.Status) {
				if job != nil {
					job.outcome = ""
					if timedOut {
						job.outcome = "timeout"
					}
				}
				timedOut = false
			}
		}

		if job != nil && latest.Status == "unconfirmed" {
			job.outcome = "unconfirmed"
		}
		var events []RunEvent
		readCtx := ctx
		if canceled {
			var cancelRead context.CancelFunc
			readCtx, cancelRead = context.WithTimeout(context.Background(), 5*time.Second)
			defer cancelRead()
		}
		_ = s.db.WithContext(readCtx).Where("run_id = ?", run.ID).Order("sequence DESC").Limit(30).Find(&events).Error
		for i, j := 0, len(events)-1; i < j; i, j = i+1, j-1 {
			events[i], events[j] = events[j], events[i]
		}
		var failureImgB64 string
		if latest.HasFailureImage || latest.Status == "failed" {
			var img RunFailureImage
			if s.db.WithContext(readCtx).First(&img, "run_id = ?", run.ID).Error == nil && len(img.Image) > 0 {
				failureImgB64 = base64.StdEncoding.EncodeToString(img.Image)
			}
		}

		var buf strings.Builder
		statusLabel := latest.Status
		if timedOut {
			statusLabel = fmt.Sprintf("timeout（等待 %ds 后已自动请求停止，当前状态=%s）", timeoutSec, latest.Status)
		} else if canceled {
			statusLabel = "已取消等待，设备状态为 " + latest.Status
		}
		fmt.Fprintf(&buf, "草稿真机试跑结果（Run %s）：\n- 最终状态：%s（进度 %d%%）\n", run.ID, statusLabel, latest.Progress)
		if len(events) == 0 {
			buf.WriteString("- 执行日志：暂无日志上报（请确认设备是否在线并接收到调试命令）。\n")
		} else {
			buf.WriteString("- 执行日志：\n")
			for _, ev := range events {
				fmt.Fprintf(&buf, "  - [%s] %s\n", ev.CreatedAt.Format("15:04:05"), ev.Message)
			}
		}
		if failureImgB64 != "" {
			buf.WriteString("- 已附带失败现场截图，请结合截图和日志定位卡点。\n")
		}

		ok := !timedOut && !canceled && latest.Status == "done"
		summary := fmt.Sprintf("试跑%s（%d 条日志）", latest.Status, len(events))
		if ok {
			summary = fmt.Sprintf("试跑成功（%d 条日志）", len(events))
		} else if timedOut {
			summary = fmt.Sprintf("试跑超时（%ds），已请求停止，等待设备确认", timeoutSec)
		} else if latest.Status == "unconfirmed" {
			summary = "设备状态待核实，暂停试跑"
		} else if failureImgB64 != "" {
			summary = fmt.Sprintf("试跑失败（含失败截图，%d 条日志）", len(events))
		}
		if job != nil && job.outcome == "unconfirmed" {
			summary = "设备状态待核实，请勿重复运行"
			buf.WriteString(summary)
		}
		if ok && job != nil {
			ok, summary = job.verify(ctx, deviceID)
			buf.WriteString(summary)
		}
		return aiToolOutput{
			OK:          ok,
			Summary:     summary,
			TextForLLM:  buf.String(),
			ImageBase64: failureImgB64,
		}
	}
}

func (s *server) makeTemplateImageCropper(ws *assistWorkspace, deviceID string, getLastScreenshot func() []byte) func(ctx context.Context, name string, x, y, width, height int, overwrite bool) (WorkflowImage, aiToolOutput) {
	return func(ctx context.Context, name string, x, y, width, height int, overwrite bool) (WorkflowImage, aiToolOutput) {
		name = strings.TrimSpace(name)
		if name == "" {
			return WorkflowImage{}, aiToolOutput{OK: false, Summary: "缺少图片名", TextForLLM: "请提供模板图片文件名（例如 sign_btn.png）。"}
		}
		if !strings.HasSuffix(strings.ToLower(name), ".png") {
			name += ".png"
		}
		if !imageName(name) {
			return WorkflowImage{}, aiToolOutput{OK: false, Summary: "文件名无效", TextForLLM: "模板图片文件名无效（不能包含路径分隔符或特殊字符，且须以 .png 结尾）：" + name}
		}
		if width < 8 || height < 8 {
			return WorkflowImage{}, aiToolOutput{OK: false, Summary: "裁剪尺寸过小", TextForLLM: fmt.Sprintf("裁剪宽高须至少为 8x8 像素，当前为 %dx%d。", width, height)}
		}

		raw := getLastScreenshot()
		if len(raw) == 0 {
			if data, err := s.captureWidgetSnapshotSync(ctx, deviceID); err == nil && len(data.Image) > 0 {
				raw = data.Image
			} else if data, err := s.captureOcrSnapshotSync(ctx, deviceID); err == nil && len(data.Image) > 0 {
				raw = data.Image
			}
		}
		if len(raw) == 0 {
			return WorkflowImage{}, aiToolOutput{OK: false, Summary: "无可用截图", TextForLLM: "尚未获取到真机截图，请先调用 capture_widgets 或 capture_ocr 抓取当前画面后再裁剪。"}
		}

		src, _, err := image.Decode(bytes.NewReader(raw))
		if err != nil {
			return WorkflowImage{}, aiToolOutput{OK: false, Summary: "截图解码失败", TextForLLM: "真机截图解码失败：" + err.Error()}
		}
		bounds := src.Bounds()
		rect := image.Rect(x, y, x+width, y+height).Intersect(bounds)
		if rect.Dx() < 8 || rect.Dy() < 8 {
			return WorkflowImage{}, aiToolOutput{
				OK:         false,
				Summary:    "裁剪区域超出画面",
				TextForLLM: fmt.Sprintf("裁剪区域 (%d,%d,%dx%d) 超出截图范围 (%dx%d) 或有效尺寸小于 8x8。", x, y, width, height, bounds.Dx(), bounds.Dy()),
			}
		}
		dst := image.NewRGBA(image.Rect(0, 0, rect.Dx(), rect.Dy()))
		draw.Draw(dst, dst.Bounds(), src, rect.Min, draw.Src)

		var pngBuf bytes.Buffer
		if err := png.Encode(&pngBuf, dst); err != nil {
			return WorkflowImage{}, aiToolOutput{OK: false, Summary: "PNG 编码失败", TextForLLM: "裁剪后的模板图编码失败：" + err.Error()}
		}
		wfImg, err := decodeWorkflowImage(name, pngBuf.Bytes())
		if err != nil {
			return WorkflowImage{}, aiToolOutput{OK: false, Summary: "模板图校验失败", TextForLLM: err.Error()}
		}
		err = ws.save(ctx, &wfImg)
		if err != nil {
			return WorkflowImage{}, aiToolOutput{OK: false, Summary: "保存模板图失败", TextForLLM: "保存模板图片失败：" + err.Error()}
		}

		b64 := base64.StdEncoding.EncodeToString(wfImg.Content)
		return wfImg, aiToolOutput{
			OK:          true,
			Summary:     fmt.Sprintf("已保存 %s（%dx%d）", wfImg.Name, wfImg.Width, wfImg.Height),
			TextForLLM:  fmt.Sprintf("已成功从真机截图裁剪并保存模板图片 %q（%dx%d 像素），现在可以直接在 TemplateMatch 节点中设置 template: %q。", wfImg.Name, wfImg.Width, wfImg.Height, wfImg.Name),
			ImageBase64: b64,
		}
	}
}

func boundsInROI(bounds []int, roi []int) bool {
	if len(roi) != 4 || (roi[2] <= 0 && roi[3] <= 0) {
		return true
	}
	if len(bounds) != 4 {
		return false
	}
	cx := (bounds[0] + bounds[2]) / 2
	cy := (bounds[1] + bounds[3]) / 2
	return cx >= roi[0] && cx <= roi[0]+roi[2] && cy >= roi[1] && cy <= roi[1]+roi[3]
}

func evaluateWidgetRecognition(node WorkflowNode, data *widgetSnapshotData) aiToolOutput {
	sel := node.WidgetSelector
	if sel == nil || !sel.identifiesWidget() {
		return aiToolOutput{
			OK:         false,
			Summary:    "widgetSelector 未配置",
			TextForLLM: "该 AndroidWidget 节点缺少有效的 widgetSelector（至少需配置 resourceId、text、description、xpath 或 packageName+className）。",
		}
	}
	var textRe *regexp.Regexp
	textMode := strings.ToLower(strings.TrimSpace(sel.TextMode))
	if sel.Text != "" && textMode == "regex" {
		re, err := regexp.Compile(sel.Text)
		if err != nil {
			return aiToolOutput{OK: false, Summary: "正则无效", TextForLLM: "widgetSelector.text 正则语法无效：" + err.Error()}
		}
		textRe = re
	}

	type matchedWidget struct {
		ResourceID  string `json:"resourceId,omitempty"`
		Text        string `json:"text,omitempty"`
		Description string `json:"description,omitempty"`
		ClassName   string `json:"className,omitempty"`
		PackageName string `json:"packageName,omitempty"`
		Clickable   bool   `json:"clickable"`
		Bounds      []int  `json:"bounds"`
		Center      [2]int `json:"center"`
	}
	matched := make([]matchedWidget, 0, 8)
	for _, w := range data.Widgets {
		if len(w.Bounds) != 4 || !boundsInROI(w.Bounds, node.ROI) {
			continue
		}
		if sel.ResourceID != "" && w.ResourceID != sel.ResourceID {
			continue
		}
		if sel.Description != "" && w.Description != sel.Description {
			continue
		}
		if sel.Package != "" && w.Package != sel.Package {
			continue
		}
		if sel.Class != "" && w.Class != sel.Class {
			continue
		}
		if sel.Text != "" {
			ok := false
			switch textMode {
			case "contains":
				ok = strings.Contains(w.Text, sel.Text)
			case "prefix":
				ok = strings.HasPrefix(w.Text, sel.Text)
			case "suffix":
				ok = strings.HasSuffix(w.Text, sel.Text)
			case "regex":
				ok = textRe != nil && textRe.MatchString(w.Text)
			default:
				ok = w.Text == sel.Text
			}
			if !ok {
				continue
			}
		}
		matched = append(matched, matchedWidget{
			ResourceID:  w.ResourceID,
			Text:        w.Text,
			Description: w.Description,
			ClassName:   w.Class,
			PackageName: w.Package,
			Clickable:   w.Clickable == "true",
			Bounds:      w.Bounds,
			Center:      [2]int{(w.Bounds[0] + w.Bounds[2]) / 2, (w.Bounds[1] + w.Bounds[3]) / 2},
		})
	}

	strategy := strings.ToLower(strings.TrimSpace(sel.Strategy))
	rawHit := false
	var chosen *matchedWidget
	reason := ""
	switch strategy {
	case "", "unique":
		if len(matched) == 1 {
			rawHit = true
			chosen = &matched[0]
		} else if len(matched) == 0 {
			reason = "未找到匹配控件"
		} else {
			reason = fmt.Sprintf("匹配到 %d 个控件，默认唯一策略（unique）将判定失败！请补充 resourceId/text/roi 缩小范围，或设置 strategy（first/last/index/all）", len(matched))
		}
	case "first":
		if len(matched) > 0 {
			rawHit = true
			chosen = &matched[0]
		} else {
			reason = "未找到匹配控件"
		}
	case "last":
		if len(matched) > 0 {
			rawHit = true
			chosen = &matched[len(matched)-1]
		} else {
			reason = "未找到匹配控件"
		}
	case "index":
		if sel.Index >= 0 && sel.Index < len(matched) {
			rawHit = true
			chosen = &matched[sel.Index]
		} else {
			reason = fmt.Sprintf("共匹配到 %d 个控件，但 index=%d 越界", len(matched), sel.Index)
		}
	case "all":
		if len(matched) > 0 {
			rawHit = true
			chosen = &matched[0]
		} else {
			reason = "未找到匹配控件"
		}
	default:
		if len(matched) > 0 {
			rawHit = true
			chosen = &matched[0]
		} else {
			reason = "未找到匹配控件"
		}
	}

	finalHit := rawHit
	if node.Inverse {
		finalHit = !rawHit
	}

	preview := matched
	if len(preview) > 10 {
		preview = preview[:10]
	}
	encodedMatches, _ := json.Marshal(preview)
	var buf strings.Builder
	fmt.Fprintf(&buf, "AndroidWidget 识别测试结果（分辨率 %dx%d，共扫描 %d 个控件）：\n", data.Width, data.Height, len(data.Widgets))
	fmt.Fprintf(&buf, "- 最终判定：%s（原始匹配 %d 个", map[bool]string{true: "命中", false: "未命中"}[finalHit], len(matched))
	if node.Inverse {
		buf.WriteString("，已启用 inverse 取反")
	}
	buf.WriteString("）\n")
	if reason != "" {
		fmt.Fprintf(&buf, "- 说明：%s\n", reason)
	}
	if strings.TrimSpace(sel.XPath) != "" {
		buf.WriteString("- 提示：该选择器包含 xpath，本测试仅校验其余属性与 ROI；xpath 需通过 run_draft_debug 在设备端验证。\n")
	}
	if chosen != nil {
		fmt.Fprintf(&buf, "- 选中目标中心坐标：(%d, %d)，bounds=%v\n", chosen.Center[0], chosen.Center[1], chosen.Bounds)
	}
	if len(preview) > 0 {
		fmt.Fprintf(&buf, "- 匹配列表（展示前 %d 个）：\n%s\n", len(preview), string(encodedMatches))
	}

	summary := "未命中（0 个匹配）"
	if finalHit && chosen != nil {
		summary = fmt.Sprintf("命中 %d 个控件，中心 (%d, %d)", len(matched), chosen.Center[0], chosen.Center[1])
	} else if finalHit {
		summary = "命中（inverse 取反生效）"
	} else if len(matched) > 1 {
		summary = fmt.Sprintf("多命中冲突（%d 个，唯一策略会失败）", len(matched))
	}
	imgB64 := ""
	if len(data.Image) > 0 {
		imgB64 = base64.StdEncoding.EncodeToString(data.Image)
	}
	return aiToolOutput{
		OK:          finalHit,
		Summary:     summary,
		TextForLLM:  buf.String(),
		ImageBase64: imgB64,
	}
}

func evaluateOCRRecognition(node WorkflowNode, data *ocrSnapshotData) aiToolOutput {
	expected := make([]string, 0, len(node.Expected))
	for _, raw := range node.Expected {
		if s, ok := raw.(string); ok && strings.TrimSpace(s) != "" {
			expected = append(expected, s)
		}
	}
	if len(expected) == 0 {
		return aiToolOutput{
			OK:         false,
			Summary:    "expected 为空",
			TextForLLM: "该 OCR 节点未配置 expected 期望文字列表。",
		}
	}
	threshold := 0.3
	if node.Threshold != nil && *node.Threshold > 0 {
		threshold = *node.Threshold
	}
	var regexes []*regexp.Regexp
	if node.Regex {
		for _, pat := range expected {
			re, err := regexp.Compile(pat)
			if err != nil {
				return aiToolOutput{OK: false, Summary: "正则无效", TextForLLM: fmt.Sprintf("OCR 正则 %q 语法无效：%v", pat, err)}
			}
			regexes = append(regexes, re)
		}
	}

	type matchedOCR struct {
		Text   string  `json:"text"`
		Score  float64 `json:"score"`
		Bounds []int   `json:"bounds"`
		Center [2]int  `json:"center"`
	}
	matched := make([]matchedOCR, 0, 8)
	belowThresh := make([]matchedOCR, 0, 4)
	outsideROI := make([]matchedOCR, 0, 4)

	matchesText := func(text string) bool {
		if node.Regex {
			for _, re := range regexes {
				if re.MatchString(text) {
					return true
				}
			}
			return false
		}
		for _, exp := range expected {
			if node.Exact {
				if text == exp {
					return true
				}
			} else {
				if strings.Contains(text, exp) {
					return true
				}
			}
		}
		return false
	}

	for _, it := range data.Items {
		if len(it.Bounds) != 4 || strings.TrimSpace(it.Text) == "" {
			continue
		}
		if !matchesText(it.Text) {
			continue
		}
		entry := matchedOCR{
			Text:   it.Text,
			Score:  math.Round(it.Score*100) / 100,
			Bounds: it.Bounds,
			Center: [2]int{(it.Bounds[0] + it.Bounds[2]) / 2, (it.Bounds[1] + it.Bounds[3]) / 2},
		}
		if !boundsInROI(it.Bounds, node.ROI) {
			outsideROI = append(outsideROI, entry)
			continue
		}
		if it.Score < threshold {
			belowThresh = append(belowThresh, entry)
			continue
		}
		matched = append(matched, entry)
	}

	rawHit := len(matched) > 0
	finalHit := rawHit
	if node.Inverse {
		finalHit = !rawHit
	}

	var buf strings.Builder
	maaW, maaH := maaScaledSize(data.Width, data.Height)
	fmt.Fprintf(&buf, "OCR 识别测试结果（Maa OCR/ROI 坐标系 %dx%d，物理分辨率 %dx%d，共识别 %d 条文字，阈值=%.2f）：\n", maaW, maaH, data.Width, data.Height, len(data.Items), threshold)
	fmt.Fprintf(&buf, "- 最终判定：%s（命中 %d 条", map[bool]string{true: "命中", false: "未命中"}[finalHit], len(matched))
	if node.Inverse {
		buf.WriteString("，已启用 inverse 取反")
	}
	buf.WriteString("）\n")
	if len(matched) > 0 {
		enc, _ := json.Marshal(matched)
		fmt.Fprintf(&buf, "- 命中项：%s\n", string(enc))
	}
	if len(belowThresh) > 0 {
		enc, _ := json.Marshal(belowThresh)
		fmt.Fprintf(&buf, "- 文字匹配但置信度低于阈值 %.2f：%s\n", threshold, string(enc))
	}
	if len(outsideROI) > 0 {
		enc, _ := json.Marshal(outsideROI)
		fmt.Fprintf(&buf, "- 文字匹配但超出 ROI %v：%s\n", node.ROI, string(enc))
	}
	if len(matched) == 0 && len(belowThresh) == 0 && len(outsideROI) == 0 {
		// Provide sample OCR texts on screen so the LLM can adjust expected wording.
		sample := make([]string, 0, 20)
		for _, it := range data.Items {
			if strings.TrimSpace(it.Text) != "" {
				sample = append(sample, fmt.Sprintf("%q(%.2f)", it.Text, it.Score))
				if len(sample) >= 20 {
					break
				}
			}
		}
		fmt.Fprintf(&buf, "- 当前画面部分 OCR 文字参考：%s\n", strings.Join(sample, ", "))
	}

	summary := "OCR 未命中"
	if finalHit && len(matched) > 0 {
		summary = fmt.Sprintf("OCR 命中「%s」(%.2f, 中心 %d,%d)", matched[0].Text, matched[0].Score, matched[0].Center[0], matched[0].Center[1])
	} else if finalHit {
		summary = "OCR 命中（inverse 取反生效）"
	} else if len(belowThresh) > 0 {
		summary = fmt.Sprintf("OCR 未命中（置信度 %.2f < %.2f）", belowThresh[0].Score, threshold)
	} else if len(outsideROI) > 0 {
		summary = "OCR 未命中（目标在 ROI 之外）"
	}
	imgB64 := ""
	if len(data.Image) > 0 {
		imgB64 = base64.StdEncoding.EncodeToString(data.Image)
	}
	return aiToolOutput{
		OK:          finalHit,
		Summary:     summary,
		TextForLLM:  buf.String(),
		ImageBase64: imgB64,
	}
}

func (s *server) makeRecognitionTester(deviceID string, onScreenshot func([]byte)) func(ctx context.Context, node WorkflowNode, fresh bool) aiToolOutput {
	var mu sync.Mutex
	var cachedWidgets *widgetSnapshotData
	var cachedOCR *ocrSnapshotData
	return func(ctx context.Context, node WorkflowNode, fresh bool) aiToolOutput {
		switch node.Recognition {
		case "DirectHit":
			return aiToolOutput{OK: true, Summary: "DirectHit 始终命中", TextForLLM: "DirectHit 无需识别画面，始终命中。"}
		case "AndroidWidget":
			mu.Lock()
			data := cachedWidgets
			mu.Unlock()
			if fresh || data == nil {
				captured, err := s.captureWidgetSnapshotSync(ctx, deviceID)
				if err != nil {
					return aiToolOutput{OK: false, Summary: "抓取控件失败", TextForLLM: "抓取真机控件树失败：" + err.Error()}
				}
				if len(captured.Image) > 0 && onScreenshot != nil {
					onScreenshot(captured.Image)
				}
				mu.Lock()
				cachedWidgets = captured
				mu.Unlock()
				data = captured
			}
			return evaluateWidgetRecognition(node, data)
		case "OCR":
			mu.Lock()
			data := cachedOCR
			mu.Unlock()
			if fresh || data == nil {
				captured, err := s.captureOcrSnapshotSync(ctx, deviceID)
				if err != nil {
					return aiToolOutput{OK: false, Summary: "抓取 OCR 失败", TextForLLM: "抓取真机 OCR 快照失败：" + err.Error()}
				}
				if len(captured.Image) > 0 && onScreenshot != nil {
					onScreenshot(captured.Image)
				}
				mu.Lock()
				cachedOCR = captured
				mu.Unlock()
				data = captured
			}
			return evaluateOCRRecognition(node, data)
		default:
			return aiToolOutput{
				OK:         false,
				Summary:    "不支持直接只读测试 " + node.Recognition,
				TextForLLM: fmt.Sprintf("test_recognition 目前直接支持 AndroidWidget 和 OCR 的只读精确匹配；对于 %s，建议通过 run_draft_debug(debugNode) 在真机引擎中验证。", node.Recognition),
			}
		}
	}
}

func writeSSEEvent(w gin.ResponseWriter, event string, payload any) {
	raw, err := json.Marshal(payload)
	if err != nil {
		return
	}
	_, _ = fmt.Fprintf(w, "event: %s\ndata: %s\n\n", event, string(raw))
	w.Flush()
}

func (s *server) assistWorkflowWithAI(c *gin.Context) {
	noStore(c)
	c.Request.Body = httpMax(c, 28<<20)
	pluginID := strings.TrimSpace(c.Param("id"))
	isUnsaved := pluginID == "" || pluginID == "_unsaved" || pluginID == "_global"
	var input struct {
		Confirmed          bool                  `json:"confirmed"`
		AttachmentID       string                `json:"attachmentID"`
		GlobalSearch       bool                  `json:"globalSearch"`
		PluginIDs          []string              `json:"pluginIds"`
		AllowUpstreamWrite bool                  `json:"allowUpstreamWrite"`
		Revision           int64                 `json:"revision"`
		OriginalPNG        string                `json:"originalPNG"`
		TaskID             string                `json:"taskId"`
		ConfigID           string                `json:"configId"`
		Instruction        string                `json:"instruction"`
		Messages           []aiAssistHistoryItem `json:"messages"`
		Graph              Workflow              `json:"graph"`
		ImageBase64        string                `json:"imageBase64"`
		Stream             bool                  `json:"stream"`
		DeviceID           string                `json:"deviceId"`
		DeviceIDs          []string              `json:"deviceIds"`
		AllowDeviceControl bool                  `json:"allowDeviceControl"`
		AllowShell         bool                  `json:"allowShell"`
		AllowSandbox       bool                  `json:"allowSandbox"`
		Action             string                `json:"action"`
		EditTargets        []editTarget          `json:"editTargets"`
		SelectedNodeID     string                `json:"selectedNodeId"`
		ReadOnly           bool                  `json:"readOnly"`
	}
	if c.ShouldBindJSON(&input) != nil {
		fail(c, 400, "AI 编排请求格式无效")
		return
	}
	history, err := normalizeAssistHistory(input.Messages, input.Instruction)
	if report(c, err) {
		return
	}
	if len(input.EditTargets) > 0 && !withinEditScope(input.Graph, input.Graph, input.EditTargets) {
		fail(c, 400, "锁定节点不存在或过多，请重新选择")
		return
	}
	if input.Graph.Manifest.ID == "" && !isUnsaved {
		input.Graph.Manifest.ID = pluginID
	}

	if !isUnsaved && input.Graph.Manifest.ID != pluginID {
		fail(c, 409, "插件与画布不一致")
		return
	}
	var prior *assistSnapshot
	parentID := c.Param("task")
	if parentID != "" {
		if !input.Confirmed || input.TaskID == "" || !input.Stream {
			fail(c, 400, "请核对画布和设备后确认续做")
			return
		}
		old, e := readCheckpoint(s.db.WithContext(c.Request.Context()), pluginID, parentID)
		if report(c, e) {
			return
		}
		switch old.Status {
		case "interrupted", "paused", "failed", "waiting_user":
		default:
			fail(c, 409, "该任务当前不能续做")
			return
		}
		if old.Revision != input.Revision || old.DeviceID != input.DeviceID {
			fail(c, 409, "草稿版本或设备发生变化，请重新核对")
			return
		}
		if old.LockedReadOnly {
			input.ReadOnly = true
		}
		if len(old.EditTargets) > 0 {
			if !withinEditScope(input.Graph, input.Graph, old.EditTargets) {
				fail(c, 409, "原锁定节点已变化，请重新选择范围并新建任务")
				return
			}
			input.EditTargets = old.EditTargets
		}
		prior = &old
		if input.AttachmentID == "" && input.OriginalPNG == "" {
			input.AttachmentID = old.AttachmentID
		}
		history = append([]aiAssistHistoryItem{{Role: "user", Content: priorTaskContext(old) + "\n" + strings.Join(old.Inbox, "\n")}}, history...)
	}
	if summary := summarizeAssist(input.Messages); summary != "" {
		history = append([]aiAssistHistoryItem{{Role: "user", Content: "早期对话摘要（以最新要求为准）\n" + summary}}, history...)
	}
	var images []WorkflowImage
	var models []WorkflowModel
	if !isUnsaved {
		_ = s.db.WithContext(c.Request.Context()).Where("plugin_id = ?", pluginID).Find(&images).Error
		_ = s.db.WithContext(c.Request.Context()).Where("plugin_id = ?", pluginID).Find(&models).Error
	}

	hasImg := strings.TrimSpace(input.ImageBase64) != "" || input.AttachmentID != "" || input.OriginalPNG != ""
	selectedDeviceIDs := normalizeSelectedDeviceIDs(input.DeviceID, input.DeviceIDs)
	deviceID := ""
	if len(selectedDeviceIDs) > 0 {
		deviceID = selectedDeviceIDs[0]
	}
	cfg, err := s.resolveAIConfig(c.Request.Context(), input.ConfigID, hasImg || len(selectedDeviceIDs) > 0)
	if report(c, err) {
		return
	}

	var memoryReferences []memoryReference
	if !isUnsaved {
		notes, noteErr := activeProjectNotes(s.db.WithContext(c.Request.Context()), pluginID)
		if report(c, noteErr) {
			return
		}
		memory, references := prepareProjectMemory(notes, min(8000, windowSize(cfg)/4))
		memoryReferences = references
		if memory != "" {
			history = append([]aiAssistHistoryItem{{Role: "user", Content: "项目记忆（已确认，仅作参考，以当前要求为准）" + memory}}, history...)
		}
	}
	selectedPlugins := make([]string, 0, len(input.PluginIDs))
	seenPlugins := map[string]bool{}
	for _, raw := range input.PluginIDs {
		id := strings.TrimSpace(raw)
		if id != "" && !seenPlugins[id] {
			seenPlugins[id] = true
			selectedPlugins = append(selectedPlugins, id)
		}
	}
	if len(selectedPlugins) > 0 && (isUnsaved || len(selectedPlugins) > 1 || selectedPlugins[0] != pluginID) {
		var drafts []WorkflowDraft
		if err := s.db.WithContext(c.Request.Context()).Where("plugin_id IN ?", selectedPlugins).Order("plugin_id").Find(&drafts).Error; err == nil && len(drafts) > 0 {
			var sb strings.Builder
			sb.WriteString("用户本轮选定可操作的插件范围（可用 search_project / search_templates / search_runs 检索）：")
			for _, d := range drafts {
				var wf Workflow
				_ = json.Unmarshal(d.Graph, &wf)
				name := strings.TrimSpace(wf.Manifest.Name)
				if name == "" {
					name = d.PluginID
				}
				fmt.Fprintf(&sb, "\n- %s（id=%s，%d 个节点）", name, d.PluginID, len(wf.Nodes))
			}
			history = append([]aiAssistHistoryItem{{Role: "user", Content: sb.String()}}, history...)
		}
	}
	sandboxCfg := resolveAISandboxConfig(c.Request.Context(), s.db)
	ws := &assistWorkspace{allowUpstreamWrite: input.AllowUpstreamWrite && !input.ReadOnly && input.Revision > 0 && len(input.EditTargets) == 0, srv: s, db: s.db, plugin: pluginID, plugins: selectedPlugins, global: input.GlobalSearch, allowSandbox: input.AllowSandbox && !input.ReadOnly, sandboxCfg: sandboxCfg, revision: input.Revision, cfg: cfg, memoryReferences: memoryReferences, emit: func(string, any) {}}
	if isUnsaved {
		ws.revision = 0
	} else if ws.revision == 0 && input.TaskID == "" {
		// Clients predating task tracking send no revision.
		if report(c, s.db.Model(&WorkflowDraft{}).Where("plugin_id=?", pluginID).Select("revision").Scan(&ws.revision).Error) {
			return
		}
	}
	ws.deviceID = deviceID
	ws.parentID = parentID
	ws.editTargets = input.EditTargets
	ws.lockedReadOnly = input.ReadOnly
	ws.prior = prior
	if prior != nil {
		ws.tasks = prior.Tasks
		ws.completed = prior.Completed
	}
	if input.AttachmentID != "" && input.OriginalPNG == "" {
		var row struct{ Content []byte }
		if report(c, s.db.WithContext(c.Request.Context()).Table("ai_assist_attachments").Where("plugin_id=? AND task_id=?", pluginID, input.AttachmentID).Take(&row).Error) {
			return
		}
		ws.png = row.Content
	}
	if input.OriginalPNG != "" {
		ws.png, err = base64.StdEncoding.DecodeString(input.OriginalPNG)
		if err != nil || len(ws.png) > maxImage {
			fail(c, 400, "PNG 原件无效或过大")
			return
		}
	}
	if len(ws.png) > 0 && input.ImageBase64 == "" && cfg.Vision {
		if _, e := decodeWorkflowImage("attachment.png", ws.png); report(c, e) {
			return
		}
		input.ImageBase64 = "data:image/png;base64," + base64.StdEncoding.EncodeToString(ws.png)
	}
	allowControl := input.AllowDeviceControl && !input.ReadOnly
	allowShell := input.AllowShell && !input.ReadOnly
	devBundle := s.buildAssistDeviceBundle(
		c.Request.Context(),
		ws,
		pluginID,
		!isUnsaved,
		allowControl,
		allowShell,
		input.ReadOnly,
		deviceID,
		input.DeviceIDs,
	)
	deviceCtx := devBundle.deviceCtx
	runDraftDebug := devBundle.runDraftDebug
	cropTemplateImage := devBundle.cropTemplateImage
	testRecognition := devBundle.testRecognition

	if prior != nil && prior.DeviceID != "" && deviceCtx == nil {
		fail(c, 409, "原设备已离线，无法继续")
		return
	}
	if prior != nil && prior.Workflow != nil && len(prior.Workflow.Nodes) > 0 {
		if _, check := compileWorkflow(*prior.Workflow, images, models...); check != nil && prior.Valid {
			fail(c, 409, "检查点无法通过当前资源校验，请核对草稿")
			return
		}
	}
	var fetchRecentRuns func(ctx context.Context, limit int) aiToolOutput
	if !isUnsaved {
		fetchRecentRuns = s.makeRecentRunsFetcher(pluginID)
	}

	if input.Stream {
		if input.TaskID != "" && ws.revision > 0 {
			_, invalid := compileWorkflow(input.Graph, images, models...)
			ws.initialInvalid = invalid != nil
		}
		ctx, cleanup, trackErr := ws.track(c, input.TaskID, history[len(history)-1].Content, input.Graph)
		if report(c, trackErr) {
			return
		}
		defer cleanup()
		c.Header("Content-Type", "text/event-stream; charset=utf-8")
		c.Header("Cache-Control", "no-cache")
		c.Header("Content-Encoding", "identity")
		c.Header("X-Accel-Buffering", "no")
		c.Status(200)
		_, _ = fmt.Fprint(c.Writer, ": open\n\n")
		c.Writer.Flush()

		res, err := runWorkflowAssistAgent(
			ctx,
			cfg,
			input.Graph,
			images,
			models,
			history,
			input.ImageBase64,
			deviceCtx,
			aiAssistCallbacks{
				Workspace: ws, Action: input.Action,
				ReadOnly:    input.ReadOnly,
				EditTargets: input.EditTargets, SelectedNodeID: input.SelectedNodeID,
				FetchRecentRuns:   fetchRecentRuns,
				RunDraftDebug:     runDraftDebug,
				CropTemplateImage: cropTemplateImage,
				TestRecognition:   testRecognition,
				OnText: func(chunk string) {
					ws.emit("delta", gin.H{"text": chunk})
				},
				OnReasoning: func(chunk string) {
					ws.emit("reasoning", gin.H{"text": chunk})
				},
				OnStage: func(stage string) {
					ws.emit("status", map[string]any{"stage": stage})
				},
				OnToolCall: func(step aiToolStep) {
					ws.emit("tool_call", step)
				},
				OnToolResult: func(step aiToolStep) {
					ws.emit("tool_result", step)
				},
				OnWorkflowUpdate: func(wf Workflow, summary string, valid bool, validationError string) {
					ws.emit("workflow_update", gin.H{
						"workflow":        wf,
						"summary":         summary,
						"valid":           valid,
						"validationError": validationError,
					})
				},
				OnAskUser: func(q aiUserQuestion) {
					ws.emit("ask_user", q)
				},
			},
		)
		if err != nil {
			ws.emit("error", gin.H{"error": err.Error(), "pause": errors.Is(err, errAssistPause) || errors.Is(err, context.DeadlineExceeded)})
			return
		}
		ws.emit("done", res)
		return
	}

	res, err := runWorkflowAssistAgent(c.Request.Context(), cfg, input.Graph, images, models, history, input.ImageBase64, deviceCtx, aiAssistCallbacks{
		Workspace: ws, Action: input.Action,
		ReadOnly:    input.ReadOnly,
		EditTargets: input.EditTargets, SelectedNodeID: input.SelectedNodeID,
		FetchRecentRuns:   fetchRecentRuns,
		RunDraftDebug:     runDraftDebug,
		CropTemplateImage: cropTemplateImage,
		TestRecognition:   testRecognition,
	})
	if err != nil {
		fail(c, 502, err.Error())
		return
	}
	c.JSON(200, res)
}

type sessionSummary struct {
	Summary string `json:"summary"`
	Through string `json:"through"`
	Before  int    `json:"before"`
	After   int    `json:"after"`
}

func sessionCompact(input *sessionSummary, raw json.RawMessage) (*JSON, error) {
	if input == nil {
		return nil, nil
	}
	var rows []struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal(raw, &rows); err != nil {
		return nil, err
	}
	if strings.TrimSpace(input.Summary) == "" || len(input.Summary) > 24000 || input.Through == "" || input.Before <= 0 || input.After < 1 || input.After >= input.Before {
		return nil, badRequest("压缩摘要无效")
	}
	found := false
	for i, row := range rows {
		if row.ID == input.Through {
			if found || i >= len(rows)-4 {
				return nil, badRequest("压缩范围无效，请保留最近四条消息")
			}
			found = true
		}
	}
	if !found {
		return nil, badRequest("对话已变化，请重新生成摘要")
	}
	data := encoded(input)
	return &data, nil
}

type AIChatSession struct {
	Compact   *JSON           `gorm:"type:jsonb" json:"compact,omitempty"`
	Revision  int64           `json:"revision"`
	PluginID  string          `gorm:"primaryKey" json:"pluginId"`
	Messages  json.RawMessage `gorm:"type:jsonb" json:"messages"`
	UpdatedAt time.Time       `json:"updatedAt"`
}

func (AIChatSession) TableName() string { return "ai_chat_sessions" }

const maxPersistedSessionMessages = 60

// sanitizeAIChatSessionMessages trims the session history to the most recent entries
// and strips heavy base64 image payloads before persisting to PostgreSQL.
func sanitizeAIChatSessionMessages(raw json.RawMessage) (json.RawMessage, error) {
	if len(bytes.TrimSpace(raw)) == 0 {
		return json.RawMessage("[]"), nil
	}
	var items []map[string]any
	if err := json.Unmarshal(raw, &items); err != nil {
		return nil, badRequest("会话消息格式无效，须为 JSON 数组")
	}
	if len(items) > maxPersistedSessionMessages {
		items = items[len(items)-maxPersistedSessionMessages:]
	}
	cleaned := make([]map[string]any, 0, len(items))
	for _, msg := range items {
		if msg == nil {
			continue
		}
		role, _ := msg["role"].(string)
		if role != "user" && role != "assistant" {
			continue
		}
		delete(msg, "imageBase64")
		delete(msg, "reasoning")
		if steps, ok := msg["toolSteps"].([]any); ok {
			for _, st := range steps {
				if sm, ok := st.(map[string]any); ok {
					delete(sm, "imageBase64")
				}
			}
		}
		if parts, ok := msg["parts"].([]any); ok {
			for _, p := range parts {
				if pm, ok := p.(map[string]any); ok {
					if step, ok := pm["step"].(map[string]any); ok {
						delete(step, "imageBase64")
					}
				}
			}
		}
		cleaned = append(cleaned, msg)
	}
	encodedBytes, err := json.Marshal(cleaned)
	if err != nil {
		return nil, err
	}
	return json.RawMessage(encodedBytes), nil
}

func (s *server) getAIChatSession(c *gin.Context) {
	noStore(c)
	pluginID := strings.TrimSpace(c.Param("id"))
	if pluginID == "" || pluginID == "_unsaved" {
		c.JSON(200, gin.H{"messages": []any{}})
		return
	}
	var session AIChatSession
	err := s.db.WithContext(c.Request.Context()).First(&session, "plugin_id = ?", pluginID).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		c.JSON(200, gin.H{"messages": []any{}})
		return
	}
	if report(c, err) {
		return
	}
	msgs := session.Messages
	if len(bytes.TrimSpace(msgs)) == 0 {
		msgs = json.RawMessage("[]")
	}
	c.JSON(200, gin.H{
		"compact":   session.Compact,
		"revision":  session.Revision,
		"pluginId":  session.PluginID,
		"messages":  msgs,
		"updatedAt": session.UpdatedAt,
	})
}

func (s *server) saveAIChatSession(c *gin.Context) {
	noStore(c)
	c.Request.Body = httpMax(c, 2<<20)
	pluginID := strings.TrimSpace(c.Param("id"))
	if pluginID == "" || pluginID == "_unsaved" {
		fail(c, 400, "未保存的插件暂不支持服务端同步会话")
		return
	}
	var input struct {
		Compact  *sessionSummary `json:"compact"`
		Revision int64           `json:"revision"`
		Messages json.RawMessage `json:"messages"`
	}
	if c.ShouldBindJSON(&input) != nil || input.Revision < 0 || len(input.Messages) == 0 {
		fail(c, 400, "会话保存请求格式无效")
		return
	}
	sanitized, err := sanitizeAIChatSessionMessages(input.Messages)
	if report(c, err) {
		return
	}
	var count int64
	if err := s.db.WithContext(c.Request.Context()).Model(&Plugin{}).Where("id = ?", pluginID).Count(&count).Error; report(c, err) {
		return
	}
	if count == 0 {
		fail(c, 404, "插件不存在，请先保存插件草稿")
		return
	}
	compact, err := sessionCompact(input.Compact, sanitized)
	if report(c, err) {
		return
	}
	s.writeSession(c, pluginID, input.Revision, sanitized, compact)
}

func (s *server) writeSession(c *gin.Context, pluginID string, revision int64, messages json.RawMessage, compact *JSON) {
	db := s.db.WithContext(c.Request.Context())
	rec := AIChatSession{Compact: compact, PluginID: pluginID, Revision: revision + 1, Messages: messages, UpdatedAt: time.Now()}
	var op *gorm.DB
	if revision == 0 {
		op = db.Clauses(clause.OnConflict{DoNothing: true}).Create(&rec)
	} else {
		op = db.Model(&AIChatSession{}).Where("plugin_id=? AND revision=?", pluginID, revision).Select("compact", "messages", "revision", "updated_at").Updates(&rec)
	}
	if report(c, op.Error) {
		return
	}
	if op.RowsAffected != 1 {
		fail(c, 409, "会话已在其他窗口修改，请保留当前内容并重新加载")
		return
	}
	c.JSON(200, gin.H{"revision": rec.Revision, "pluginId": pluginID, "updatedAt": rec.UpdatedAt})
}

func (s *server) deleteAIChatSession(c *gin.Context) {
	noStore(c)
	var input struct{ Revision int64 }
	if !bind(c, &input) {
		return
	}
	s.writeSession(c, c.Param("id"), input.Revision, json.RawMessage("[]"), nil)
}
