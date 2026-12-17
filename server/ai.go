package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

type AIConfig struct {
	ID        string    `gorm:"primaryKey" json:"id"`
	Name      string    `json:"name"`
	BaseURL   string    `json:"baseUrl"`
	APIKey    string    `json:"-"`
	Model     string    `json:"model"`
	Vision    bool      `json:"vision"`
	IsDefault bool      `json:"isDefault"`
	UpdatedAt time.Time `json:"updatedAt"`
}

func (AIConfig) TableName() string { return "ai_configs" }

type aiConfigView struct {
	ID         string    `json:"id"`
	Name       string    `json:"name"`
	BaseURL    string    `json:"baseUrl"`
	HasAPIKey  bool      `json:"hasApiKey"`
	APIKeyHint string    `json:"apiKeyHint"`
	Model      string    `json:"model"`
	Vision     bool      `json:"vision"`
	IsDefault  bool      `json:"isDefault"`
	UpdatedAt  time.Time `json:"updatedAt"`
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
	return aiConfigView{
		ID:         c.ID,
		Name:       c.Name,
		BaseURL:    c.BaseURL,
		HasAPIKey:  strings.TrimSpace(c.APIKey) != "",
		APIKeyHint: maskAPIKey(c.APIKey),
		Model:      c.Model,
		Vision:     c.Vision,
		IsDefault:  c.IsDefault,
		UpdatedAt:  c.UpdatedAt,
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
	var rows []AIConfig
	if err := s.db.WithContext(c.Request.Context()).Order("is_default DESC, updated_at DESC").Find(&rows).Error; err != nil {
		internal(c, err)
		return
	}
	out := make([]aiConfigView, 0, len(rows))
	for _, r := range rows {
		out = append(out, r.view())
	}
	c.JSON(200, gin.H{"configs": out})
}

func (s *server) saveAIConfig(c *gin.Context) {
	noStore(c)
	c.Request.Body = httpMax(c, 32<<10)
	var input struct {
		Name      string `json:"name"`
		BaseURL   string `json:"baseUrl"`
		APIKey    string `json:"apiKey"`
		ClearKey  bool   `json:"clearApiKey"`
		Model     string `json:"model"`
		Vision    *bool  `json:"vision"`
		IsDefault bool   `json:"isDefault"`
	}
	if c.ShouldBindJSON(&input) != nil {
		fail(c, 400, "AI 模型配置参数无效")
		return
	}
	input.Name = strings.TrimSpace(input.Name)
	input.BaseURL = strings.TrimRight(strings.TrimSpace(input.BaseURL), "/")
	input.Model = strings.TrimSpace(input.Model)
	input.APIKey = strings.TrimSpace(input.APIKey)
	if input.Name == "" || len(input.Name) > 80 {
		fail(c, 400, "请填写 1-80 字的配置名称")
		return
	}
	if !validAIBaseURL(input.BaseURL) || len(input.BaseURL) > 512 {
		fail(c, 400, "请填写有效的 http/https Base URL")
		return
	}
	if input.Model == "" || len(input.Model) > 120 {
		fail(c, 400, "请填写模型名称（例如 qwen-vl-max、gpt-4o、glm-4v-plus）")
		return
	}
	vision := true
	if input.Vision != nil {
		vision = *input.Vision
	}
	id := strings.TrimSpace(c.Param("id"))
	var saved AIConfig
	err := s.db.WithContext(c.Request.Context()).Transaction(func(tx *gorm.DB) error {
		var count int64
		if err := tx.Model(&AIConfig{}).Count(&count).Error; err != nil {
			return err
		}
		if id == "" {
			saved = AIConfig{
				ID:        randomID(),
				Name:      input.Name,
				BaseURL:   input.BaseURL,
				APIKey:    input.APIKey,
				Model:     input.Model,
				Vision:    vision,
				IsDefault: input.IsDefault || count == 0,
				UpdatedAt: time.Now(),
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
		saved.BaseURL = input.BaseURL
		saved.Model = input.Model
		saved.Vision = vision
		if input.ClearKey {
			saved.APIKey = ""
		} else if input.APIKey != "" {
			saved.APIKey = input.APIKey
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
	c.JSON(200, saved.view())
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
		return cfg, nil
	}
	q := s.db.WithContext(ctx).Order("is_default DESC, updated_at DESC")
	if preferVision {
		if err := q.Where("vision = true").First(&cfg).Error; err == nil {
			return cfg, nil
		}
	}
	if err := s.db.WithContext(ctx).Order("is_default DESC, updated_at DESC").First(&cfg).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return cfg, badRequest("尚未配置 AI 模型，请先前往「AI 模型」页添加配置")
		}
		return cfg, err
	}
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
	Content   string
	Reasoning string
	ToolCalls []aiWireToolCall
}

func aiEndpointURL(baseURL string) string {
	trimmed := strings.TrimRight(strings.TrimSpace(baseURL), "/")
	if strings.HasSuffix(trimmed, "/chat/completions") {
		return trimmed
	}
	return trimmed + "/chat/completions"
}

var aiHTTPClient = &http.Client{Timeout: 60 * time.Second}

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
		return "", fmt.Errorf("请求模型接口失败：%w", err)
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
		return "", fmt.Errorf("模型接口返回 HTTP %d：%s", resp.StatusCode, snippet)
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
		return "", fmt.Errorf("模型返回错误：%s", parsed.Error.Message)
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
		return aiChatTurnResult{}, fmt.Errorf("请求模型接口失败：%w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		raw, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
		snippet := strings.TrimSpace(string(raw))
		if len(snippet) > 300 {
			snippet = snippet[:300]
		}
		return aiChatTurnResult{}, fmt.Errorf("模型接口返回 HTTP %d：%s", resp.StatusCode, snippet)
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
			Choices []struct {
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
		if err := json.Unmarshal(raw, &parsed); err != nil {
			return aiChatTurnResult{}, fmt.Errorf("模型返回 JSON 无法解析：%w", err)
		}
		if parsed.Error != nil && parsed.Error.Message != "" {
			return aiChatTurnResult{}, fmt.Errorf("模型返回错误：%s", parsed.Error.Message)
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
			Content:   strings.TrimSpace(full),
			Reasoning: strings.TrimSpace(reasoning),
			ToolCalls: wireCalls,
		}, nil
	}

	scanner := bufio.NewScanner(resp.Body)
	scanner.Buffer(make([]byte, 64<<10), 2<<20)
	var contentAcc strings.Builder
	var reasoningAcc strings.Builder
	var wireCalls []aiWireToolCall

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
			Choices []struct {
				Delta struct {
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
		if chunk.Error != nil && chunk.Error.Message != "" {
			return aiChatTurnResult{}, fmt.Errorf("模型返回错误：%s", chunk.Error.Message)
		}
		if len(chunk.Choices) == 0 {
			continue
		}
		choice := chunk.Choices[0]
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
		Content:   strings.TrimSpace(contentAcc.String()),
		Reasoning: strings.TrimSpace(reasoningAcc.String()),
		ToolCalls: finalizeWireToolCalls(wireCalls),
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
	ctx, cancel := context.WithTimeout(c.Request.Context(), 25*time.Second)
	defer cancel()
	reply, err := callChatCompletion(ctx, cfg, []aiChatMessage{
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
	ctx, cancel := context.WithTimeout(c.Request.Context(), 45*time.Second)
	defer cancel()
	reply, err := callChatCompletion(ctx, cfg, []aiChatMessage{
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

	ctx, cancel := context.WithTimeout(c.Request.Context(), 30*time.Second)
	defer cancel()
	reply, err := callChatCompletion(ctx, cfg, []aiChatMessage{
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
}

type aiAssistResult struct {
	Reply           string       `json:"reply"`
	Reasoning       string       `json:"reasoning,omitempty"`
	Summary         string       `json:"summary"`
	Workflow        *Workflow    `json:"workflow"`
	Valid           bool         `json:"valid"`
	ValidationError string       `json:"validationError,omitempty"`
	Repaired        bool         `json:"repaired,omitempty"`
	Model           string       `json:"model"`
	ToolSteps       []aiToolStep `json:"toolSteps,omitempty"`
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
		if len([]rune(content)) > 4000 {
			return nil, badRequest("单条对话消息不能超过 4000 字")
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
	Tool        string        `json:"tool"`
	Keyword     string        `json:"keyword,omitempty"`
	Action      string        `json:"action,omitempty"`
	X           int           `json:"x,omitempty"`
	Y           int           `json:"y,omitempty"`
	EndX        int           `json:"endX,omitempty"`
	EndY        int           `json:"endY,omitempty"`
	Text        string        `json:"text,omitempty"`
	KeyCode     int           `json:"keyCode,omitempty"`
	Package     string        `json:"package,omitempty"`
	DurationMs  int           `json:"durationMs,omitempty"`
	Node        *WorkflowNode `json:"node,omitempty"`
	AfterNodeID string        `json:"afterNodeId,omitempty"`
	Edge        string        `json:"edge,omitempty"`
	SetEntry    bool          `json:"setEntry,omitempty"`
	From        string        `json:"from,omitempty"`
	To          string        `json:"to,omitempty"`
	NodeID      string        `json:"nodeId,omitempty"`
	Summary     string        `json:"summary,omitempty"`
	Workflow    *Workflow     `json:"workflow,omitempty"`
}

func buildAssistTools(readOnlyMode bool, deviceCtx *aiAssistDeviceContext) []aiToolDefinition {
	var tools []aiToolDefinition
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
									"id":          map[string]any{"type": "string"},
									"label":       map[string]any{"type": "string"},
									"recognition": map[string]any{"type": "string"},
									"action":      map[string]any{"type": "string"},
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
								"description": "是否将该节点设为主任务入口 entry。",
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
							"nodeId": map[string]any{"type": "string", "description": "要删除的节点 id"},
						},
						"required": []string{"nodeId"},
					},
				},
			},
			aiToolDefinition{
				Type: "function",
				Function: aiToolFunctionSchema{
					Name:        "replace_workflow",
					Description: "一次性整体替换整份工作流草稿（含 manifest 和 nodes），适用于大规模重构或新建完整流程。",
					Parameters: map[string]any{
						"type": "object",
						"properties": map[string]any{
							"summary": map[string]any{"type": "string", "description": "一句话中文修改摘要"},
							"workflow": map[string]any{
								"type":        "object",
								"description": "完整的 AutoHub Workflow 对象，包含 manifest 和 nodes。",
								"properties": map[string]any{
									"manifest": map[string]any{"type": "object"},
									"nodes":    map[string]any{"type": "array", "items": map[string]any{"type": "object"}},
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
		tools = append(tools,
			aiToolDefinition{
				Type: "function",
				Function: aiToolFunctionSchema{
					Name:        "capture_widgets",
					Description: "抓取真机当前截图、分辨率和关键无障碍控件树（含 resourceId / text / description / packageName / bounds / center）。优先用它获取精准的 AndroidWidget 选择器。",
					Parameters: map[string]any{
						"type":       "object",
						"properties": map[string]any{},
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
		)
		if !readOnlyMode && deviceCtx.AllowControl && deviceCtx.SupportsControl {
			tools = append(tools, aiToolDefinition{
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
			})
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
	OK          bool
	Summary     string
	TextForLLM  string
	ImageBase64 string
}

type aiAssistCallbacks struct {
	Action           string
	OnText           func(chunk string)
	OnReasoning      func(chunk string)
	OnStage          func(stage string)
	OnToolCall       func(step aiToolStep)
	OnToolResult     func(step aiToolStep)
	OnWorkflowUpdate func(wf Workflow, summary string, valid bool, validationError string)
}

type aiAssistDeviceContext struct {
	DeviceID        string
	DeviceName      string
	AllowControl    bool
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
	case "capture_widgets":
		return "抓取真机画面与控件树"
	case "capture_ocr":
		return "抓取真机画面与 OCR 文字"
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
			return fmt.Sprintf("真机输入文本「%s」", call.Text)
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
	case "upsert_node", "connect_nodes", "delete_node", "replace_workflow":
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
	switch call.Tool {
	case "upsert_node":
		if call.Node == nil || strings.TrimSpace(call.Node.ID) == "" {
			return false, "缺少节点 id", false, "", "upsert_node 失败：node 对象及其 id 不能为空。"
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

		// Find predecessor if afterNodeId provided
		predIdx := -1
		afterID := strings.TrimSpace(call.AfterNodeID)
		if afterID != "" {
			for i := range graph.Nodes {
				if graph.Nodes[i].ID == afterID {
					predIdx = i
					break
				}
			}
		}

		existingIdx := -1
		maxX := 80.0
		for i := range graph.Nodes {
			if graph.Nodes[i].X > maxX {
				maxX = graph.Nodes[i].X
			}
			if graph.Nodes[i].ID == node.ID {
				existingIdx = i
			}
		}

		if existingIdx >= 0 {
			if node.X == 0 && node.Y == 0 {
				node.X = graph.Nodes[existingIdx].X
				node.Y = graph.Nodes[existingIdx].Y
			}
			graph.Nodes[existingIdx] = node
			summary = fmt.Sprintf("更新节点「%s」", node.Label)
		} else {
			if node.X == 0 && node.Y == 0 {
				if predIdx >= 0 {
					nx := graph.Nodes[predIdx].X + 260
					ny := graph.Nodes[predIdx].Y
					// Avoid overlapping another node at the same position
					for {
						conflict := false
						for _, other := range graph.Nodes {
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
			graph.Nodes = append(graph.Nodes, node)
			summary = fmt.Sprintf("新增节点「%s」", node.Label)
		}

		if predIdx >= 0 && afterID != node.ID {
			applyWorkflowEdge(&graph.Nodes[predIdx], node.ID, call.Edge)
		}

		// Ensure valid task entry
		nodeExists := func(id string) bool {
			for _, n := range graph.Nodes {
				if n.ID == id {
					return true
				}
			}
			return false
		}
		if len(graph.Manifest.Tasks) == 0 {
			graph.Manifest.Tasks = []Action{{ID: "main", Name: "主任务", Entry: node.ID}}
		} else if call.SetEntry || !nodeExists(graph.Manifest.Tasks[0].Entry) {
			graph.Manifest.Tasks[0].Entry = node.ID
		}

	case "connect_nodes":
		fromID := strings.TrimSpace(call.From)
		toID := strings.TrimSpace(call.To)
		fromIdx, toIdx := -1, -1
		for i := range graph.Nodes {
			if graph.Nodes[i].ID == fromID {
				fromIdx = i
			}
			if graph.Nodes[i].ID == toID {
				toIdx = i
			}
		}
		if fromIdx < 0 || toIdx < 0 {
			return false, "节点不存在", false, "", fmt.Sprintf("connect_nodes 失败：起点 %q 或终点 %q 不存在。", fromID, toID)
		}
		applyWorkflowEdge(&graph.Nodes[fromIdx], toID, call.Edge)
		summary = fmt.Sprintf("已连线 %s → %s", fromID, toID)

	case "delete_node":
		targetID := strings.TrimSpace(call.NodeID)
		if targetID == "" && call.Node != nil {
			targetID = strings.TrimSpace(call.Node.ID)
		}
		foundIdx := -1
		for i := range graph.Nodes {
			if graph.Nodes[i].ID == targetID {
				foundIdx = i
				break
			}
		}
		if foundIdx < 0 {
			return false, "节点不存在", false, "", fmt.Sprintf("delete_node 失败：节点 %q 不存在。", targetID)
		}
		graph.Nodes = append(graph.Nodes[:foundIdx], graph.Nodes[foundIdx+1:]...)
		for i := range graph.Nodes {
			if graph.Nodes[i].Next == targetID {
				graph.Nodes[i].Next = ""
			}
			if graph.Nodes[i].OnError == targetID {
				graph.Nodes[i].OnError = ""
			}
			if len(graph.Nodes[i].NextBranches) > 0 {
				kept := graph.Nodes[i].NextBranches[:0]
				for _, b := range graph.Nodes[i].NextBranches {
					if b != targetID {
						kept = append(kept, b)
					}
				}
				graph.Nodes[i].NextBranches = kept
			}
		}
		if len(graph.Manifest.Tasks) > 0 && graph.Manifest.Tasks[0].Entry == targetID && len(graph.Nodes) > 0 {
			graph.Manifest.Tasks[0].Entry = graph.Nodes[0].ID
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

func formatWidgetSnapshotForLLM(data *widgetSnapshotData) (summary string, text string) {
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
	items := make([]compactWidget, 0, 80)
	for _, w := range data.Widgets {
		if len(w.Bounds) != 4 {
			continue
		}
		hasInfo := strings.TrimSpace(w.Text) != "" ||
			strings.TrimSpace(w.Description) != "" ||
			strings.TrimSpace(w.ResourceID) != "" ||
			w.Clickable == "true"
		if !hasInfo {
			continue
		}
		cx := (w.Bounds[0] + w.Bounds[2]) / 2
		cy := (w.Bounds[1] + w.Bounds[3]) / 2
		items = append(items, compactWidget{
			PackageName: w.Package,
			ResourceID:  w.ResourceID,
			Text:        w.Text,
			Description: w.Description,
			ClassName:   w.Class,
			Clickable:   w.Clickable == "true",
			Bounds:      w.Bounds,
			Center:      [2]int{cx, cy},
		})
		if len(items) >= 80 {
			break
		}
	}
	encoded, _ := json.Marshal(items)
	summary = fmt.Sprintf("分辨率 %dx%d，提取到 %d 个关键控件（总计 %d）", data.Width, data.Height, len(items), len(data.Widgets))
	text = fmt.Sprintf("真机控件树快照结果：\n- 屏幕分辨率：%dx%d（旋转=%d）\n- 关键控件列表（共 %d 个）：\n%s",
		data.Width, data.Height, data.Rotation, len(items), string(encoded))
	return summary, text
}

func formatOcrSnapshotForLLM(data *ocrSnapshotData) (summary string, text string) {
	type compactOCR struct {
		Text   string  `json:"text"`
		Score  float64 `json:"score"`
		Bounds []int   `json:"bounds"`
		Center [2]int  `json:"center"`
	}
	items := make([]compactOCR, 0, 80)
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
		if len(items) >= 80 {
			break
		}
	}
	encoded, _ := json.Marshal(items)
	summary = fmt.Sprintf("分辨率 %dx%d，OCR 识别到 %d 条文字", data.Width, data.Height, len(items))
	text = fmt.Sprintf("真机 OCR 快照结果：\n- 屏幕分辨率：%dx%d\n- 识别文字（共 %d 条）：\n%s",
		data.Width, data.Height, len(items), string(encoded))
	return summary, text
}

func (s *server) makeDeviceToolExecutor(deviceID string, allowControl bool) func(ctx context.Context, call aiToolCall) aiToolOutput {
	return func(ctx context.Context, call aiToolCall) aiToolOutput {
		switch call.Tool {
		case "capture_widgets":
			data, err := s.captureWidgetSnapshotSync(ctx, deviceID)
			if err != nil {
				return aiToolOutput{OK: false, Summary: err.Error(), TextForLLM: "工具执行失败：" + err.Error()}
			}
			summary, text := formatWidgetSnapshotForLLM(data)
			imgB64 := ""
			if len(data.Image) > 0 {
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
				Summary:    "执行成功",
				TextForLLM: fmt.Sprintf("真机操作已成功执行（%s）。如需确认页面变化，可继续调用 capture_widgets 或 capture_ocr 查看最新画面。", describeToolCall(call)),
			}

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

func runWorkflowAssistAgent(
	ctx context.Context,
	cfg AIConfig,
	graph Workflow,
	images []WorkflowImage,
	models []WorkflowModel,
	history []aiAssistHistoryItem,
	imageBase64 string,
	deviceCtx *aiAssistDeviceContext,
	cb aiAssistCallbacks,
) (aiAssistResult, error) {
	action, cleanedHistory := resolveAssistAction(cb.Action, history)
	readOnlyMode := action == "plan" || action == "inspect"

	currentGraph := cloneWorkflow(graph)
	graphMutated := false
	lastMutationSummary := ""

	imageNames := make([]string, 0, len(images))
	for _, im := range images {
		imageNames = append(imageNames, im.Name)
	}
	graphJSON, _ := json.Marshal(currentGraph)

	var actionDoc strings.Builder
	switch action {
	case "explore":
		actionDoc.WriteString("\n\n【当前指令模式：/explore 边探索真机边建节点】\n你正在执行真机探索并同步建流程的任务：\n1. 每当在真机上确认了一个有效操作（如打开目标应用、点击有效入口、滑动定位到目标控件），请**立即**调用 `upsert_node` 工具将该步骤沉淀到画布上并用 `afterNodeId` 连好线，让用户实时看到画布生长，**不要**等所有页面都探索完才一次性调用 `replace_workflow`。\n2. 试错失败的点击/滑动不要写入画布；如果前面写错或需要优化，随时调用 `upsert_node`（同 id 覆盖）或 `delete_node` 清理。\n3. 全部探索完成且画布已通过校验后，直接用中文 Markdown 总结已完成的工作流即可。")
	case "edit":
		actionDoc.WriteString("\n\n【当前指令模式：/edit 增量修改画布节点】\n请优先调用 `upsert_node`、`connect_nodes`、`delete_node` 工具精准增删改画布节点并实时校验，无需每次重写整份大 JSON。")
	case "inspect":
		actionDoc.WriteString("\n\n【当前指令模式：/inspect 真机与流程只读诊断】\n本轮仅做画面/控件树/OCR 抓取与分析，**严禁**操控真机或修改画布，直接输出诊断结论。")
	case "plan":
		actionDoc.WriteString("\n\n【当前指令模式：/plan 先讨论方案再动手】\n本轮只输出清晰的结构化 Markdown 流程设计方案，与用户对齐节点拆分和识别策略；**严禁**操控真机或修改画布，等待用户确认后再执行。")
	case "fix":
		actionDoc.WriteString("\n\n【当前指令模式：/fix 排查并修复流程卡点】\n请重点检查当前工作流中的识别器（OCR/widgetSelector）、policy 重试超时参数和 onError 异常分支，必要时先调用真机采集工具核对真实界面，再调用 `upsert_node` / `connect_nodes` 直接修复。")
	}

	var deviceNote strings.Builder
	if deviceCtx != nil && deviceCtx.ExecuteTool != nil {
		deviceNote.WriteString("\n\n真机联动状态：当前已关联在线真机")
		if deviceCtx.DeviceName != "" {
			deviceNote.WriteString("「" + deviceCtx.DeviceName + "」")
		}
		if readOnlyMode {
			deviceNote.WriteString("（只读模式，仅允许使用采集工具）。")
		} else if !deviceCtx.AllowControl {
			deviceNote.WriteString("（用户未开启「允许 AI 操控真机」，仅可使用只读采集工具）。")
		} else if !deviceCtx.SupportsControl {
			deviceNote.WriteString("（当前设备 APK 版本暂不支持远程操控，仅可使用只读采集工具）。")
		} else {
			deviceNote.WriteString("（已允许远程操控，操控后建议调用 capture_widgets 观察新界面）。")
		}
	}

	tools := buildAssistTools(readOnlyMode, deviceCtx)

	systemPrompt := fmt.Sprintf(`你是 AutoHub 可视化工作流编排助手，以多轮对话的方式协助用户分析、讨论和修改 Android 自动化流程。

工作方式：
1. 所有真机操作与画布编辑都必须通过原生工具（Function Calling）调用，**严禁**在回复正文中输出 `+"`"+`autohub-tool`+"`"+`、`+"`"+`autohub-workflow`+"`"+` 或伪造工具调用标签。
2. 纯对话、提问、分析或 /plan、/inspect 模式时，直接用清晰、结构化的中文 **Markdown** 回复。
3. 修改流程时，优先调用增量画布工具（`+"`"+`upsert_node`+"`"+` / `+"`"+`connect_nodes`+"`"+` / `+"`"+`delete_node`+"`"+`）逐个实时写入并校验；如需大规模重构或一次性替换整份工作流，可调用 `+"`"+`replace_workflow`+"`"+`。%s%s

生成节点与 workflow 时必须严格遵守以下 AutoHub 规范：
1. workflow.manifest.id 必须保持原值，workflow.manifest.tasks 至少包含一个 {id,name,entry} 且 entry 必须是 nodes 中存在的节点 id。
2. 每个 node 包含：id（唯一，不含[]与换行）、label（中文可读名称）、x、y（画布坐标，新增可留 0 由系统自动排布）、recognition、action。
3. 常用 recognition：
   - "DirectHit"（直接命中，无需额外参数）
   - "OCR"（需 expected: ["文字1"]，可选 threshold: 0.3）
   - "TemplateMatch"（需 template 为已有图片名）
   - "AndroidWidget"（控件识别，可用 widgetSelector:{resourceId,text,description,className,packageName}，已有节点请原样保留其 widgetSelector 字段）
4. 常用 action：
   - "DoNothing"、"Click"（可选 target:[x,y]）、"LongPress"、"Swipe"（begin:[x,y], end:[x,y], duration:300）
   - "InputText"（inputText:"文本"，支持流程变量 {{var}} / {{var[0]}} / {{last_code}}）、"ClearInput"（清空当前输入框）、"ClickKey"（keyCodes:[4] 如4返回/3主页/66回车）
   - "Sleep"（duration:1000，可选 durationMax:2000）、"WakeUp"（点亮并解锁屏幕）
   - "StartApp" / "StopApp"（package:"com.example.app"）
   - "SetVariable"（variable:{name:"var_name", op:"set"|"inc", value:"..."}）
   - "HttpRequest"（http:{method:"POST", url:"https://...", headers:{}, body:"...", saveAs:"resp"}）
   - "AIAct"（ai:{prompt:"自然语言目标（支持 {{var}}）", maxSteps:3}，用于非标准弹窗/动态页面视觉操作）
   - "WaitForOperator"（intervention:{mode:"code"|"manual", prompt:"...", seconds:180, saveAs:"sms_code", autoInput:true}）
   - "StopTask"（终点节点，不可有 next/onError）
5. 识别提取与元数据：非 DirectHit 节点可设置 saveAs（变量名）与 saveRegex（提取正则）；任意节点可设置 group（分组标签）与 note（备注）。
6. 连线字段：next（单后继节点 id）、nextBranches（多后继节点 id 数组）、onError（异常分支节点 id）。不要制造环路（循环请用 loop 字段）。
7. 保留用户原有未要求删除的节点、坐标和控件/图片配置。

当前画布上下文（最新状态）：
- 可用模板图片：%v
- 当前工作流 JSON：
%s`, actionDoc.String(), deviceNote.String(), imageNames, string(graphJSON))

	messages := make([]aiChatMessage, 0, len(cleanedHistory)+8)
	messages = append(messages, aiChatMessage{Role: "system", Content: systemPrompt})

	lastUserIdx := -1
	for i := len(cleanedHistory) - 1; i >= 0; i-- {
		if cleanedHistory[i].Role == "user" {
			lastUserIdx = i
			break
		}
	}
	hasImg := strings.TrimSpace(imageBase64) != ""
	for i, item := range cleanedHistory {
		if i == lastUserIdx && hasImg && cfg.Vision {
			imgURL := strings.TrimSpace(imageBase64)
			if !strings.HasPrefix(imgURL, "data:image/") {
				imgURL = "data:image/jpeg;base64," + imgURL
			}
			messages = append(messages, aiChatMessage{
				Role: item.Role,
				Content: []map[string]any{
					{"type": "text", "text": item.Content},
					{"type": "image_url", "image_url": map[string]any{"url": imgURL}},
				},
			})
		} else {
			messages = append(messages, aiChatMessage{Role: item.Role, Content: item.Content})
		}
	}

	var replyParts []string
	var reasoningAcc strings.Builder
	var toolSteps []aiToolStep
	var outSummary string
	var outWorkflow *Workflow
	var compileErr error
	repaired := false
	hadValidationIssue := false

	streaming := cb.OnText != nil || cb.OnReasoning != nil || cb.OnStage != nil
	onReasoning := func(chunk string) {
		if chunk == "" {
			return
		}
		reasoningAcc.WriteString(chunk)
		if cb.OnReasoning != nil {
			cb.OnReasoning(chunk)
		}
	}

	const maxToolRounds = 25
	for round := 0; round < maxToolRounds; round++ {
		roundTextStarted := false
		onDelta := func(chunk string) {
			if chunk == "" || cb.OnText == nil {
				return
			}
			if !roundTextStarted {
				roundTextStarted = true
				if len(replyParts) > 0 {
					cb.OnText("\n\n")
				}
			}
			cb.OnText(chunk)
		}

		turn, err := callChatCompletionWithTools(ctx, cfg, messages, tools, 4096, 0.2, streaming, onDelta, onReasoning, cb.OnStage)
		if err != nil {
			return aiAssistResult{}, err
		}

		cleanContent := strings.TrimSpace(strings.ReplaceAll(strings.ReplaceAll(turn.Content, "<response>", ""), "</response>", ""))
		if cleanContent != "" {
			replyParts = append(replyParts, cleanContent)
		}

		if len(turn.ToolCalls) == 0 {
			break
		}

		// Ensure every tool call has a non-empty ID for OpenAI role="tool" correlation.
		wireCalls := make([]aiWireToolCall, len(turn.ToolCalls))
		for i, tc := range turn.ToolCalls {
			if tc.ID == "" {
				tc.ID = "call_" + randomID()
			}
			if tc.Type == "" {
				tc.Type = "function"
			}
			wireCalls[i] = tc
		}

		assistantMsg := aiChatMessage{
			Role:      "assistant",
			Content:   turn.Content,
			ToolCalls: wireCalls,
		}
		if turn.Reasoning != "" {
			assistantMsg.ReasoningContent = turn.Reasoning
		}
		messages = append(messages, assistantMsg)

		var visionParts []map[string]any
		for _, tc := range wireCalls {
			toolName := strings.ToLower(strings.TrimSpace(tc.Function.Name))
			rawArgs := strings.TrimSpace(tc.Function.Arguments)
			if rawArgs == "" {
				rawArgs = "{}"
			}

			var call aiToolCall
			if err := json.Unmarshal([]byte(rawArgs), &call); err != nil {
				errMsg := fmt.Sprintf("工具 %q 参数 JSON 解析失败：%v。请修正参数为合法 JSON 后重新调用。", toolName, err)
				step := aiToolStep{
					ID:      tc.ID,
					Tool:    toolName,
					Label:   "调用工具 " + toolName,
					OK:      false,
					Summary: "参数 JSON 无效",
				}
				if cb.OnToolCall != nil {
					cb.OnToolCall(step)
				}
				toolSteps = append(toolSteps, step)
				if cb.OnToolResult != nil {
					cb.OnToolResult(step)
				}
				messages = append(messages, aiChatMessage{
					Role:       "tool",
					ToolCallID: tc.ID,
					Name:       toolName,
					Content:    errMsg,
				})
				continue
			}
			call.Tool = toolName

			step := aiToolStep{
				ID:    tc.ID,
				Tool:  call.Tool,
				Label: describeToolCall(call),
			}
			if cb.OnToolCall != nil {
				cb.OnToolCall(step)
			}

			var toolOut aiToolOutput
			if isWorkflowMutationTool(call.Tool) {
				if readOnlyMode {
					msg := fmt.Sprintf("当前处于 /%s 只读模式，不允许修改画布，请直接向用户输出文字分析或方案。", action)
					toolOut = aiToolOutput{OK: false, Summary: "只读模式已拦截", TextForLLM: msg}
				} else {
					ok, sum, valid, valErr, llmText := applyWorkflowMutation(&currentGraph, call, images, models)
					toolOut = aiToolOutput{OK: ok, Summary: sum, TextForLLM: llmText}
					if ok {
						graphMutated = true
						lastMutationSummary = sum
						if !valid {
							hadValidationIssue = true
						} else if hadValidationIssue {
							repaired = true
						}
						if cb.OnWorkflowUpdate != nil {
							cb.OnWorkflowUpdate(cloneWorkflow(currentGraph), sum, valid, valErr)
						}
					}
				}
			} else if deviceCtx != nil && deviceCtx.ExecuteTool != nil {
				if readOnlyMode && call.Tool == "device_action" {
					msg := fmt.Sprintf("当前处于 /%s 只读模式，禁止操控真机，请仅使用只读采集或输出文字。", action)
					toolOut = aiToolOutput{OK: false, Summary: "只读模式已拦截", TextForLLM: msg}
				} else {
					toolOut = deviceCtx.ExecuteTool(ctx, call)
				}
			} else {
				msg := "当前未关联在线真机，无法调用真机工具：" + call.Tool
				toolOut = aiToolOutput{OK: false, Summary: "未关联真机", TextForLLM: msg}
			}

			step.OK = toolOut.OK
			step.Summary = toolOut.Summary
			step.ImageBase64 = toolOut.ImageBase64
			toolSteps = append(toolSteps, step)
			if cb.OnToolResult != nil {
				cb.OnToolResult(step)
			}

			messages = append(messages, aiChatMessage{
				Role:       "tool",
				ToolCallID: tc.ID,
				Name:       call.Tool,
				Content:    toolOut.TextForLLM,
			})
			if toolOut.ImageBase64 != "" && cfg.Vision {
				visionParts = append(visionParts, map[string]any{
					"type": "image_url",
					"image_url": map[string]any{
						"url": "data:image/jpeg;base64," + toolOut.ImageBase64,
					},
				})
			}
		}

		// Attach screenshots in a follow-up user message after all role="tool" responses
		// for maximum compatibility with OpenAI / DeepSeek chat completions APIs.
		if len(visionParts) > 0 {
			content := make([]map[string]any, 0, len(visionParts)+1)
			content = append(content, map[string]any{"type": "text", "text": "以上工具调用返回的真机当前画面截图如下："})
			content = append(content, visionParts...)
			messages = append(messages, aiChatMessage{
				Role:    "user",
				Content: content,
			})
		}
	}

	if graphMutated && !readOnlyMode {
		finalWF := cloneWorkflow(currentGraph)
		_, compileErr = compileWorkflow(finalWF, images, models...)
		outWorkflow = &finalWF
		outSummary = lastMutationSummary
	}

	outReply := strings.TrimSpace(strings.Join(replyParts, "\n\n"))
	if outWorkflow != nil {
		preserveWorkflowNodePositions(graph.Nodes, outWorkflow.Nodes)
		if outSummary == "" {
			outSummary = "已根据对话更新工作流草稿"
		}
		if outReply == "" {
			outReply = outSummary
		}
	}
	if outReply == "" {
		outReply = "已收到你的消息。"
	}

	validationError := ""
	if compileErr != nil {
		validationError = compileErr.Error()
	}
	return aiAssistResult{
		Reply:           outReply,
		Reasoning:       strings.TrimSpace(reasoningAcc.String()),
		Summary:         outSummary,
		Workflow:        outWorkflow,
		Valid:           compileErr == nil,
		ValidationError: validationError,
		Repaired:        repaired,
		Model:           cfg.Model,
		ToolSteps:       toolSteps,
	}, nil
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
	c.Request.Body = httpMax(c, 2<<20)
	pluginID := strings.TrimSpace(c.Param("id"))
	var input struct {
		ConfigID           string                `json:"configId"`
		Instruction        string                `json:"instruction"`
		Messages           []aiAssistHistoryItem `json:"messages"`
		Graph              Workflow              `json:"graph"`
		ImageBase64        string                `json:"imageBase64"`
		Stream             bool                  `json:"stream"`
		DeviceID           string                `json:"deviceId"`
		AllowDeviceControl bool                  `json:"allowDeviceControl"`
		Action             string                `json:"action"`
	}
	if c.ShouldBindJSON(&input) != nil {
		fail(c, 400, "AI 编排请求格式无效")
		return
	}
	history, err := normalizeAssistHistory(input.Messages, input.Instruction)
	if report(c, err) {
		return
	}
	if input.Graph.Manifest.ID == "" {
		input.Graph.Manifest.ID = pluginID
	}

	var images []WorkflowImage
	var models []WorkflowModel
	_ = s.db.WithContext(c.Request.Context()).Where("plugin_id = ?", pluginID).Find(&images).Error
	_ = s.db.WithContext(c.Request.Context()).Where("plugin_id = ?", pluginID).Find(&models).Error

	hasImg := strings.TrimSpace(input.ImageBase64) != ""
	deviceID := strings.TrimSpace(input.DeviceID)
	cfg, err := s.resolveAIConfig(c.Request.Context(), input.ConfigID, hasImg || deviceID != "")
	if report(c, err) {
		return
	}

	var deviceCtx *aiAssistDeviceContext
	if deviceID != "" {
		var dev Device
		if err := s.db.WithContext(c.Request.Context()).First(&dev, "id = ? AND revoked = false", deviceID).Error; err == nil && available(dev) {
			deviceCtx = &aiAssistDeviceContext{
				DeviceID:        dev.ID,
				DeviceName:      dev.Name,
				AllowControl:    input.AllowDeviceControl,
				SupportsControl: s.remoteActions.supports(dev.ID),
				ExecuteTool:     s.makeDeviceToolExecutor(dev.ID, input.AllowDeviceControl),
			}
		}
	}

	if input.Stream {
		c.Header("Content-Type", "text/event-stream; charset=utf-8")
		c.Header("Cache-Control", "no-cache")
		c.Header("Content-Encoding", "identity")
		c.Header("X-Accel-Buffering", "no")
		c.Status(200)
		_, _ = fmt.Fprint(c.Writer, ": open\n\n")
		c.Writer.Flush()

		ctx := c.Request.Context()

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
				Action: input.Action,
				OnText: func(chunk string) {
					writeSSEEvent(c.Writer, "delta", gin.H{"text": chunk})
				},
				OnReasoning: func(chunk string) {
					writeSSEEvent(c.Writer, "reasoning", gin.H{"text": chunk})
				},
				OnStage: func(stage string) {
					writeSSEEvent(c.Writer, "status", gin.H{"stage": stage})
				},
				OnToolCall: func(step aiToolStep) {
					writeSSEEvent(c.Writer, "tool_call", step)
				},
				OnToolResult: func(step aiToolStep) {
					writeSSEEvent(c.Writer, "tool_result", step)
				},
				OnWorkflowUpdate: func(wf Workflow, summary string, valid bool, validationError string) {
					writeSSEEvent(c.Writer, "workflow_update", gin.H{
						"workflow":        wf,
						"summary":         summary,
						"valid":           valid,
						"validationError": validationError,
					})
				},
			},
		)
		if err != nil {
			if ctx.Err() == nil {
				writeSSEEvent(c.Writer, "error", gin.H{"error": err.Error()})
			}
			return
		}
		writeSSEEvent(c.Writer, "done", res)
		return
	}

	res, err := runWorkflowAssistAgent(c.Request.Context(), cfg, input.Graph, images, models, history, input.ImageBase64, deviceCtx, aiAssistCallbacks{Action: input.Action})
	if err != nil {
		fail(c, 502, err.Error())
		return
	}
	c.JSON(200, res)
}
