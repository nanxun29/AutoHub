package main

import (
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

type aiChatMessage struct {
	Role    string `json:"role"`
	Content any    `json:"content"`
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

type aiAssistResult struct {
	Reply           string    `json:"reply"`
	Summary         string    `json:"summary"`
	Workflow        *Workflow `json:"workflow"`
	Valid           bool      `json:"valid"`
	ValidationError string    `json:"validationError,omitempty"`
	Repaired        bool      `json:"repaired,omitempty"`
	Model           string    `json:"model"`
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

func parseAssistReply(raw string) (replyText string, summary string, wf *Workflow, brokenWorkflow bool) {
	type assistEnvelope struct {
		Reply    string    `json:"reply"`
		Summary  string    `json:"summary"`
		Workflow *Workflow `json:"workflow"`
	}
	trimmed := strings.TrimSpace(raw)
	extracted := extractJSONObject(trimmed)
	var candidate assistEnvelope
	if err := json.Unmarshal([]byte(extracted), &candidate); err == nil {
		replyText = strings.TrimSpace(candidate.Reply)
		summary = strings.TrimSpace(candidate.Summary)
		if candidate.Workflow != nil && (len(candidate.Workflow.Nodes) > 0 || len(candidate.Workflow.Manifest.Tasks) > 0) {
			return replyText, summary, candidate.Workflow, false
		}
		if replyText == "" {
			replyText = summary
		}
		if replyText == "" {
			replyText = trimmed
		}
		return replyText, "", nil, false
	}
	if strings.Contains(trimmed, `"workflow"`) && (strings.Contains(trimmed, `"nodes"`) || strings.Contains(trimmed, `"manifest"`)) {
		return "", "", nil, true
	}
	return trimmed, "", nil, false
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

func runWorkflowAssist(
	ctx context.Context,
	cfg AIConfig,
	graph Workflow,
	images []WorkflowImage,
	models []WorkflowModel,
	history []aiAssistHistoryItem,
	imageBase64 string,
) (aiAssistResult, error) {
	imageNames := make([]string, 0, len(images))
	for _, im := range images {
		imageNames = append(imageNames, im.Name)
	}
	graphJSON, _ := json.Marshal(graph)

	systemPrompt := fmt.Sprintf(`你是 AutoHub 可视化工作流编排助手，以多轮对话的方式协助用户分析、讨论和修改 Android 自动化流程。

工作模式（请根据用户当前意图自动判断）：
1. **纯对话模式**（用户在提问、分析当前流程、咨询方案思路、排查问题，尚未要求直接改动流程）：
   仅输出 JSON 对象：{"reply":"清晰的中文自然语言回复","workflow":null}
2. **修改方案模式**（用户明确要求新增、删除、修改或修复流程节点/连线，或确认按讨论的方案生成修改）：
   仅输出 JSON 对象：{"reply":"自然语言说明改了什么以及原因","summary":"一句话修改摘要","workflow":{...完整Workflow对象...}}

生成 workflow 时必须严格遵守以下 AutoHub 规范：
1. workflow.manifest.id 必须保持原值，workflow.manifest.tasks 至少包含一个 {id,name,entry} 且 entry 必须是 nodes 中存在的节点 id。
2. 每个 node 包含：id（唯一，不含[]与换行）、label（中文可读名称）、x、y（画布坐标）、recognition、action。
3. 常用 recognition：
   - "DirectHit"（直接命中，无需额外参数）
   - "OCR"（需 expected: ["文字1"]，可选 threshold: 0.3）
   - "TemplateMatch"（需 template 为已有图片名）
   - "AndroidWidget"（控件识别，已有节点请原样保留其 widget 字段）
4. 常用 action：
   - "DoNothing"、"Click"（可选 target:[x,y]）、"LongPress"、"Swipe"（begin:[x,y], end:[x,y], duration:300）
   - "InputText"（inputText:"文本"）、"ClickKey"（keyCodes:[4] 如4返回/3主页/66回车）
   - "Sleep"（duration:1000，可选 durationMax:2000）
   - "StartApp" / "StopApp"（package:"com.example.app"）
   - "AIAct"（ai:{prompt:"自然语言目标", maxSteps:3}，用于非标准弹窗/动态页面视觉操作）
   - "StopTask"（终点节点，不可有 next/onError）
5. 连线字段：next（单后继节点 id）、nextBranches（多后继节点 id 数组）、onError（异常分支节点 id）。不要制造环路（循环请用 loop 字段）。
6. 保留用户原有未要求删除的节点、坐标和控件/图片配置。

当前画布上下文（最新状态）：
- 可用模板图片：%v
- 当前工作流 JSON：
%s`, imageNames, string(graphJSON))

	messages := make([]aiChatMessage, 0, len(history)+3)
	messages = append(messages, aiChatMessage{Role: "system", Content: systemPrompt})

	lastUserIdx := -1
	for i := len(history) - 1; i >= 0; i-- {
		if history[i].Role == "user" {
			lastUserIdx = i
			break
		}
	}
	hasImg := strings.TrimSpace(imageBase64) != ""
	for i, item := range history {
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

	var outReply string
	var outSummary string
	var outWorkflow *Workflow
	var compileErr error
	repaired := false

	for attempt := 0; attempt < 2; attempt++ {
		reply, err := callChatCompletion(ctx, cfg, messages, 4096, 0.2)
		if err != nil {
			return aiAssistResult{}, err
		}
		replyText, summary, wf, brokenWorkflow := parseAssistReply(reply)
		if brokenWorkflow {
			compileErr = errors.New("模型输出的工作流 JSON 格式不完整，无法解析")
			if attempt == 0 {
				repaired = true
				messages = append(messages,
					aiChatMessage{Role: "assistant", Content: reply},
					aiChatMessage{Role: "user", Content: "你刚才输出的 JSON 格式不完整，无法解析。请修复后重新输出完整的 JSON 对象（{\"reply\":\"...\",\"summary\":\"...\",\"workflow\":{...}}）。"},
				)
				continue
			}
			outReply = "本次生成的修改方案 JSON 格式异常，请尝试重新描述需求。"
			break
		}
		if wf == nil {
			outReply = replyText
			outSummary = ""
			outWorkflow = nil
			compileErr = nil
			break
		}

		wf.Manifest.ID = graph.Manifest.ID
		if wf.Manifest.Version == "" {
			wf.Manifest.Version = graph.Manifest.Version
		}
		if wf.Manifest.Name == "" {
			wf.Manifest.Name = graph.Manifest.Name
		}
		_, compileErr = compileWorkflow(*wf, images, models...)
		outReply = replyText
		outSummary = summary
		outWorkflow = wf
		if compileErr == nil {
			break
		}
		if attempt == 0 {
			repaired = true
			messages = append(messages,
				aiChatMessage{Role: "assistant", Content: reply},
				aiChatMessage{Role: "user", Content: fmt.Sprintf("你生成的 workflow 未通过 AutoHub 校验，报错如下：\n%s\n请修复后重新输出完整的 JSON 对象（{\"reply\":\"...\",\"summary\":\"...\",\"workflow\":{...}}）。", compileErr.Error())},
			)
		}
	}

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
		Summary:         outSummary,
		Workflow:        outWorkflow,
		Valid:           compileErr == nil,
		ValidationError: validationError,
		Repaired:        repaired,
		Model:           cfg.Model,
	}, nil
}

func (s *server) assistWorkflowWithAI(c *gin.Context) {
	noStore(c)
	c.Request.Body = httpMax(c, 2<<20)
	pluginID := strings.TrimSpace(c.Param("id"))
	var input struct {
		ConfigID    string                `json:"configId"`
		Instruction string                `json:"instruction"`
		Messages    []aiAssistHistoryItem `json:"messages"`
		Graph       Workflow              `json:"graph"`
		ImageBase64 string                `json:"imageBase64"`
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
	cfg, err := s.resolveAIConfig(c.Request.Context(), input.ConfigID, hasImg)
	if report(c, err) {
		return
	}

	ctx, cancel := context.WithTimeout(c.Request.Context(), 60*time.Second)
	defer cancel()

	res, err := runWorkflowAssist(ctx, cfg, input.Graph, images, models, history, input.ImageBase64)
	if err != nil {
		fail(c, 502, err.Error())
		return
	}
	c.JSON(200, res)
}
