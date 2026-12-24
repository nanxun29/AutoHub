package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

const aiSandboxSettingsSchema = `CREATE TABLE IF NOT EXISTS ai_sandbox_settings (
    id integer PRIMARY KEY CHECK (id = 1),
    enabled boolean NOT NULL DEFAULT false,
    base_url text NOT NULL DEFAULT '',
    api_key text NOT NULL DEFAULT '',
    updated_at timestamptz NOT NULL DEFAULT now()
)`

const maxSandboxOutputBytes = 32 * 1024

var (
	sandboxCandidateURLs = []string{
		"http://sandbox:8080",
		"http://127.0.0.1:18080",
	}
	sandboxProbeMu      sync.Mutex
	sandboxProbeCached  string
	sandboxProbeChecked time.Time
)

func probeSandboxCandidates(ctx context.Context) string {
	sandboxProbeMu.Lock()
	if !sandboxProbeChecked.IsZero() && time.Since(sandboxProbeChecked) < 30*time.Second {
		cached := sandboxProbeCached
		sandboxProbeMu.Unlock()
		return cached
	}
	sandboxProbeMu.Unlock()

	found := ""
	client := &http.Client{Timeout: 800 * time.Millisecond}
	for _, candidate := range sandboxCandidateURLs {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, candidate+"/v1/sandbox", nil)
		if err != nil {
			continue
		}
		res, err := client.Do(req)
		if err == nil {
			_, _ = io.Copy(io.Discard, io.LimitReader(res.Body, 4096))
			res.Body.Close()
			if res.StatusCode >= 200 && res.StatusCode < 300 {
				found = candidate
				break
			}
		}
	}

	sandboxProbeMu.Lock()
	sandboxProbeCached = found
	sandboxProbeChecked = time.Now()
	sandboxProbeMu.Unlock()
	return found
}

type AISandboxSettings struct {
	ID        int       `gorm:"primaryKey" json:"-"`
	Enabled   bool      `gorm:"column:enabled" json:"enabled"`
	BaseURL   string    `gorm:"column:base_url" json:"baseUrl"`
	APIKey    string    `gorm:"column:api_key" json:"-"`
	UpdatedAt time.Time `json:"updatedAt"`
}

func (AISandboxSettings) TableName() string { return "ai_sandbox_settings" }

type effectiveSandboxConfig struct {
	Enabled      bool
	BaseURL      string
	APIKey       string
	AutoDetected bool
	HasRecord    bool
	Record       AISandboxSettings
}

func resolveAISandboxConfig(ctx context.Context, db *gorm.DB) effectiveSandboxConfig {
	envURL := strings.TrimRight(strings.TrimSpace(os.Getenv("AUTOHUB_SANDBOX_URL")), "/")
	envKey := strings.TrimSpace(os.Getenv("AUTOHUB_SANDBOX_API_KEY"))
	res := effectiveSandboxConfig{
		Enabled: envURL != "",
		BaseURL: envURL,
		APIKey:  envKey,
	}
	if db != nil {
		var rec AISandboxSettings
		if err := db.WithContext(ctx).First(&rec, "id = 1").Error; err == nil {
			res.HasRecord = true
			res.Record = rec
			res.Enabled = rec.Enabled
			if u := strings.TrimRight(strings.TrimSpace(rec.BaseURL), "/"); u != "" {
				res.BaseURL = u
			}
			if k := strings.TrimSpace(rec.APIKey); k != "" {
				res.APIKey = k
			}
		}
	}
	// Auto-discover local / Docker Compose sandbox when no explicit URL is configured.
	if res.BaseURL == "" {
		if detected := probeSandboxCandidates(ctx); detected != "" {
			res.BaseURL = detected
			res.AutoDetected = true
			if !res.HasRecord {
				res.Enabled = true
			}
		}
	}
	return res
}

func buildAISandboxConfigView(eff effectiveSandboxConfig) gin.H {
	dbURL := strings.TrimRight(strings.TrimSpace(eff.Record.BaseURL), "/")
	envURL := strings.TrimRight(strings.TrimSpace(os.Getenv("AUTOHUB_SANDBOX_URL")), "/")
	dbKey := strings.TrimSpace(eff.Record.APIKey)
	envKey := strings.TrimSpace(os.Getenv("AUTOHUB_SANDBOX_API_KEY"))
	return gin.H{
		"enabled":      eff.Enabled,
		"baseUrl":      dbURL,
		"urlFromEnv":   dbURL == "" && envURL != "",
		"envBaseUrl":   envURL,
		"autoDetected": eff.AutoDetected,
		"detectedUrl":  map[bool]string{true: eff.BaseURL, false: ""}[eff.AutoDetected],
		"hasApiKey":    dbKey != "",
		"apiKeyHint":   maskAPIKey(dbKey),
		"keyFromEnv":   dbKey == "" && envKey != "",
		"updatedAt":    eff.Record.UpdatedAt,
	}
}

func (s *server) getAISandboxConfig(c *gin.Context) {
	noStore(c)
	eff := resolveAISandboxConfig(c.Request.Context(), s.db)
	c.JSON(200, buildAISandboxConfigView(eff))
}

func (s *server) saveAISandboxConfig(c *gin.Context) {
	noStore(c)
	c.Request.Body = httpMax(c, 32<<10)
	var input struct {
		Enabled     bool    `json:"enabled"`
		BaseURL     string  `json:"baseUrl"`
		APIKey      *string `json:"apiKey"`
		ClearAPIKey bool    `json:"clearApiKey"`
	}
	if c.ShouldBindJSON(&input) != nil {
		fail(c, 400, "沙箱配置格式无效")
		return
	}
	baseURL := strings.TrimRight(strings.TrimSpace(input.BaseURL), "/")
	if baseURL != "" {
		u, err := url.Parse(baseURL)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
			fail(c, 400, "沙箱地址须为有效的 http:// 或 https:// URL")
			return
		}
	}
	db := s.db.WithContext(c.Request.Context())
	var existing AISandboxSettings
	err := db.First(&existing, "id = 1").Error
	if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
		report(c, err)
		return
	}
	apiKey := existing.APIKey
	if input.ClearAPIKey {
		apiKey = ""
	} else if input.APIKey != nil && strings.TrimSpace(*input.APIKey) != "" {
		apiKey = strings.TrimSpace(*input.APIKey)
	}
	rec := AISandboxSettings{
		ID:        1,
		Enabled:   input.Enabled,
		BaseURL:   baseURL,
		APIKey:    apiKey,
		UpdatedAt: time.Now(),
	}
	if err := db.Clauses(clause.OnConflict{
		Columns:   []clause.Column{{Name: "id"}},
		DoUpdates: clause.AssignmentColumns([]string{"enabled", "base_url", "api_key", "updated_at"}),
	}).Create(&rec).Error; report(c, err) {
		return
	}
	eff := resolveAISandboxConfig(c.Request.Context(), s.db)
	c.JSON(200, buildAISandboxConfigView(eff))
}

func (s *server) testAISandboxConfig(c *gin.Context) {
	noStore(c)
	c.Request.Body = httpMax(c, 16<<10)
	var input struct {
		BaseURL     *string `json:"baseUrl"`
		APIKey      string  `json:"apiKey"`
		ClearAPIKey bool    `json:"clearApiKey"`
	}
	_ = c.ShouldBindJSON(&input)
	eff := resolveAISandboxConfig(c.Request.Context(), s.db)
	if input.BaseURL != nil {
		if trimmed := strings.TrimRight(strings.TrimSpace(*input.BaseURL), "/"); trimmed != "" {
			eff.BaseURL = trimmed
		}
	}
	if input.ClearAPIKey {
		eff.APIKey = ""
	} else if strings.TrimSpace(input.APIKey) != "" {
		eff.APIKey = strings.TrimSpace(input.APIKey)
	}
	if eff.BaseURL == "" {
		c.JSON(200, gin.H{"ok": false, "error": "请先填写 AIO Sandbox 服务地址"})
		return
	}
	start := time.Now()
	info, err := sandboxGetInfo(c.Request.Context(), eff)
	if err != nil {
		c.JSON(200, gin.H{"ok": false, "latencyMs": time.Since(start).Milliseconds(), "error": err.Error()})
		return
	}
	out, err := sandboxExecShell(c.Request.Context(), eff, "echo autohub-sandbox-ok", "", 15)
	latency := time.Since(start).Milliseconds()
	if err != nil {
		c.JSON(200, gin.H{"ok": false, "latencyMs": latency, "error": err.Error()})
		return
	}
	if !strings.Contains(out, "autohub-sandbox-ok") {
		c.JSON(200, gin.H{"ok": false, "latencyMs": latency, "error": "沙箱命令返回异常：" + shortText(out, 160)})
		return
	}
	c.JSON(200, gin.H{"ok": true, "latencyMs": latency, "homeDir": info.HomeDir})
}

func sandboxRequest(ctx context.Context, cfg effectiveSandboxConfig, method, path string, payload any) ([]byte, error) {
	if strings.TrimSpace(cfg.BaseURL) == "" {
		return nil, errors.New("未配置 AIO Sandbox 服务地址")
	}
	var bodyReader io.Reader
	if payload != nil {
		raw, err := json.Marshal(payload)
		if err != nil {
			return nil, err
		}
		bodyReader = bytes.NewReader(raw)
	}
	req, err := http.NewRequestWithContext(ctx, method, strings.TrimRight(cfg.BaseURL, "/")+path, bodyReader)
	if err != nil {
		return nil, err
	}
	if payload != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	req.Header.Set("Accept", "application/json")
	if cfg.APIKey != "" {
		req.Header.Set("Authorization", "Bearer "+cfg.APIKey)
		req.Header.Set("X-AIO-API-Key", cfg.APIKey)
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(res.Body, 2<<20))
	if err != nil {
		return nil, err
	}
	if res.StatusCode < 200 || res.StatusCode >= 300 {
		msg := strings.TrimSpace(string(raw))
		if len(msg) > 240 {
			msg = msg[:240] + "…"
		}
		if msg == "" {
			msg = res.Status
		}
		return nil, fmt.Errorf("沙箱请求失败（HTTP %d）：%s", res.StatusCode, msg)
	}
	return raw, nil
}

type sandboxInfo struct {
	HomeDir string `json:"home_dir"`
}

func sandboxGetInfo(ctx context.Context, cfg effectiveSandboxConfig) (sandboxInfo, error) {
	sub, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	raw, err := sandboxRequest(sub, cfg, http.MethodGet, "/v1/sandbox", nil)
	if err != nil {
		return sandboxInfo{}, err
	}
	var m map[string]any
	if err := json.Unmarshal(raw, &m); err != nil {
		return sandboxInfo{}, fmt.Errorf("沙箱信息响应格式无效：%s", shortText(strings.TrimSpace(string(raw)), 120))
	}
	var homeDir string
	if v, ok := m["home_dir"].(string); ok && strings.TrimSpace(v) != "" {
		homeDir = strings.TrimSpace(v)
	}
	if homeDir == "" {
		if data, ok := m["data"].(map[string]any); ok {
			if v, ok := data["home_dir"].(string); ok && strings.TrimSpace(v) != "" {
				homeDir = strings.TrimSpace(v)
			} else if v, ok := data["workspace"].(string); ok && strings.TrimSpace(v) != "" {
				homeDir = strings.TrimSpace(v)
			}
		}
	}
	return sandboxInfo{HomeDir: homeDir}, nil
}

func truncateSandboxOutput(s string) string {
	if len(s) <= maxSandboxOutputBytes {
		return s
	}
	return s[:maxSandboxOutputBytes] + "\n...[输出已截断，超过 32KB]"
}

func sandboxExecShell(ctx context.Context, cfg effectiveSandboxConfig, command, cwd string, timeoutSec int) (string, error) {
	command = strings.TrimSpace(command)
	if command == "" {
		return "", errors.New("command 不能为空")
	}
	payload := map[string]any{"command": command}
	if strings.TrimSpace(cwd) != "" {
		payload["exec_dir"] = strings.TrimSpace(cwd)
	}
	if timeoutSec > 0 {
		payload["timeout"] = timeoutSec
	}
	runCtx := ctx
	var cancel context.CancelFunc
	if timeoutSec > 0 {
		runCtx, cancel = context.WithTimeout(ctx, time.Duration(timeoutSec+5)*time.Second)
		defer cancel()
	}
	start := time.Now()
	raw, err := sandboxRequest(runCtx, cfg, http.MethodPost, "/v1/shell/exec", payload)
	elapsed := time.Since(start).Round(time.Millisecond)
	if err != nil {
		log.Printf("[ai-sandbox] exec failed (%s) cmd=%q err=%v", elapsed, shortText(command, 120), err)
		return "", err
	}
	var resp struct {
		Success bool   `json:"success"`
		Message string `json:"message"`
		Data    struct {
			Output   string `json:"output"`
			ExitCode *int   `json:"exit_code"`
			Status   string `json:"status"`
		} `json:"data"`
	}
	if err := json.Unmarshal(raw, &resp); err != nil {
		return "", errors.New("沙箱命令响应解析失败")
	}
	out := truncateSandboxOutput(resp.Data.Output)
	exitCode := 0
	if resp.Data.ExitCode != nil {
		exitCode = *resp.Data.ExitCode
	}
	log.Printf("[ai-sandbox] exec done (%s) exit=%d cmd=%q bytes=%d", elapsed, exitCode, shortText(command, 120), len(resp.Data.Output))
	if !resp.Success && resp.Message != "" && out == "" {
		return "", errors.New(resp.Message)
	}
	if exitCode != 0 {
		if strings.TrimSpace(out) == "" {
			return fmt.Sprintf("exit_code=%d", exitCode), nil
		}
		return fmt.Sprintf("exit_code=%d\n%s", exitCode, out), nil
	}
	if strings.TrimSpace(out) == "" {
		return "命令执行成功（无输出）", nil
	}
	return out, nil
}

func sandboxReadFile(ctx context.Context, cfg effectiveSandboxConfig, filePath string) (string, error) {
	filePath = strings.TrimSpace(filePath)
	if filePath == "" {
		return "", errors.New("file 路径不能为空")
	}
	sub, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	raw, err := sandboxRequest(sub, cfg, http.MethodPost, "/v1/file/read", map[string]any{"file": filePath})
	if err != nil {
		return "", err
	}
	var resp struct {
		Success bool   `json:"success"`
		Message string `json:"message"`
		Data    struct {
			Content string `json:"content"`
		} `json:"data"`
	}
	if err := json.Unmarshal(raw, &resp); err != nil {
		return "", errors.New("沙箱读取文件响应解析失败")
	}
	if !resp.Success && resp.Message != "" {
		return "", errors.New(resp.Message)
	}
	return truncateSandboxOutput(resp.Data.Content), nil
}

func sandboxWriteFile(ctx context.Context, cfg effectiveSandboxConfig, filePath, content string) (string, error) {
	filePath = strings.TrimSpace(filePath)
	if filePath == "" {
		return "", errors.New("file 路径不能为空")
	}
	if len(content) > 1<<20 {
		return "", errors.New("单次写入文件不能超过 1MB")
	}
	sub, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	raw, err := sandboxRequest(sub, cfg, http.MethodPost, "/v1/file/write", map[string]any{
		"file":    filePath,
		"content": content,
	})
	if err != nil {
		return "", err
	}
	var resp struct {
		Success bool   `json:"success"`
		Message string `json:"message"`
	}
	if err := json.Unmarshal(raw, &resp); err != nil {
		return "", errors.New("沙箱写入文件响应解析失败")
	}
	if !resp.Success && resp.Message != "" {
		return "", errors.New(resp.Message)
	}
	return fmt.Sprintf("已写入 %s（%d 字节）", filePath, len(content)), nil
}
