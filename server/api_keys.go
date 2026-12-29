package main

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

const (
	scopeRead          = "read"
	scopeRun           = "run"
	scopeWorkflow      = "workflow"
	scopeDeviceControl = "device_control"
	scopeDeviceShell   = "device_shell"
	scopeAdmin         = "admin"
)

var validAPIKeyScopes = map[string]bool{
	scopeRead:          true,
	scopeRun:           true,
	scopeWorkflow:      true,
	scopeDeviceControl: true,
	scopeDeviceShell:   true,
	scopeAdmin:         true,
}

type APIKey struct {
	ID         string     `gorm:"primaryKey" json:"id"`
	Name       string     `json:"name"`
	TokenHash  string     `gorm:"column:token_hash" json:"-"`
	TokenHint  string     `gorm:"column:token_hint" json:"tokenHint"`
	Scopes     JSON       `gorm:"type:jsonb" json:"scopes"`
	Enabled    bool       `json:"enabled"`
	ExpiresAt  *time.Time `gorm:"column:expires_at" json:"expiresAt,omitempty"`
	CallCount  int64      `gorm:"column:call_count" json:"callCount"`
	LastUsedAt *time.Time `gorm:"column:last_used_at" json:"lastUsedAt,omitempty"`
	CreatedAt  time.Time  `gorm:"column:created_at" json:"createdAt"`
	UpdatedAt  time.Time  `gorm:"column:updated_at" json:"updatedAt"`
}

func (APIKey) TableName() string { return "api_keys" }

func generateAPIKeyToken() (token, hash, hint string) {
	var raw [24]byte
	if _, err := rand.Read(raw[:]); err != nil {
		panic(err)
	}
	token = "ah_live_" + hex.EncodeToString(raw[:])
	hash = digest(token)
	hint = token[:12] + "..." + token[len(token)-4:]
	return token, hash, hint
}

func normalizeAPIKeyScopes(in []string) ([]string, error) {
	seen := make(map[string]bool, len(in))
	out := make([]string, 0, len(in))
	for _, raw := range in {
		s := strings.TrimSpace(raw)
		if s == "" {
			continue
		}
		if !validAPIKeyScopes[s] {
			return nil, badRequest("无效的权限范围：" + s)
		}
		if !seen[s] {
			seen[s] = true
			out = append(out, s)
		}
	}
	if len(out) == 0 {
		out = []string{scopeRead}
	}
	return out, nil
}

func parseAPIKeyScopes(raw JSON) map[string]bool {
	m := make(map[string]bool)
	var list []string
	if len(raw) > 0 && json.Unmarshal(raw, &list) == nil {
		for _, s := range list {
			m[s] = true
		}
	}
	return m
}

func hasScope(scopes map[string]bool, required string) bool {
	if required == "" {
		return true
	}
	if scopes[scopeAdmin] {
		return true
	}
	if required == scopeRead && (scopes[scopeRead] || scopes[scopeRun] || scopes[scopeWorkflow] || scopes[scopeDeviceControl]) {
		return true
	}
	return scopes[required]
}

func extractAPIKeyHeader(c *gin.Context) string {
	auth := strings.TrimSpace(c.GetHeader("Authorization"))
	if len(auth) > 7 && strings.EqualFold(auth[:7], "Bearer ") {
		return strings.TrimSpace(auth[7:])
	}
	if key := strings.TrimSpace(c.GetHeader("X-API-Key")); key != "" {
		return key
	}
	return ""
}

func requiredScopeForRequest(method, fullPath string) string {
	path := strings.TrimPrefix(fullPath, "/api/v1")
	if path == "/mcp" || path == "/openapi.json" {
		return "" // MCP checks scope per-tool; openapi.json is readable by any authenticated key
	}
	// API keys, secrets, backups, AI providers/configs, webhooks mutations require admin.
	if strings.HasPrefix(path, "/api-keys") ||
		strings.HasPrefix(path, "/secrets") ||
		strings.HasPrefix(path, "/backup") ||
		strings.HasPrefix(path, "/settings") {
		if method == http.MethodGet && !strings.HasPrefix(path, "/api-keys") && !strings.HasPrefix(path, "/backup") {
			return scopeRead
		}
		return scopeAdmin
	}
	if strings.HasPrefix(path, "/devices/:device/shell") {
		return scopeDeviceShell
	}
	if strings.HasPrefix(path, "/devices/:device/actions") ||
		strings.HasPrefix(path, "/devices/:device/display") ||
		strings.HasPrefix(path, "/devices/:device/screenshot-sync") ||
		strings.HasPrefix(path, "/devices/:device/screenshots") ||
		strings.HasPrefix(path, "/devices/:device/widget-snapshots") ||
		strings.HasPrefix(path, "/devices/:device/ocr-snapshots") ||
		strings.HasPrefix(path, "/devices/:device/webview-dom") ||
		strings.HasPrefix(path, "/devices/:device/launcher-apps") ||
		strings.HasPrefix(path, "/devices/:device/previews") {
		return scopeDeviceControl
	}
	if method == http.MethodGet {
		return scopeRead
	}
	if strings.HasPrefix(path, "/runs") ||
		strings.HasPrefix(path, "/tasks") ||
		strings.HasPrefix(path, "/shared-vars") ||
		path == "/plugins/:id/debug-run" ||
		path == "/schedules/:id/run" ||
		path == "/orchestrations/:id/run" ||
		strings.HasPrefix(path, "/orchestration-runs") {
		return scopeRun
	}
	if strings.HasPrefix(path, "/plugins") ||
		strings.HasPrefix(path, "/workflows") ||
		strings.HasPrefix(path, "/schedules") ||
		strings.HasPrefix(path, "/orchestrations") ||
		strings.HasPrefix(path, "/uploads") {
		return scopeWorkflow
	}
	if strings.HasPrefix(path, "/devices") {
		return scopeDeviceControl
	}
	return scopeAdmin
}

func (s *server) contextScopes(c *gin.Context) map[string]bool {
	if v, ok := c.Get("apiKeyScopes"); ok {
		if m, ok := v.(map[string]bool); ok {
			return m
		}
	}
	return map[string]bool{scopeAdmin: true}
}

func (s *server) authenticateAPIKey(c *gin.Context, token string) bool {
	if s.db == nil {
		fail(c, 401, "API Key 无效")
		return false
	}
	var key APIKey
	if err := s.db.WithContext(c.Request.Context()).First(&key, "token_hash = ?", digest(token)).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			fail(c, 401, "API Key 无效或已吊销")
			return false
		}
		internal(c, err)
		return false
	}
	if !key.Enabled {
		fail(c, 401, "API Key 已停用")
		return false
	}
	if key.ExpiresAt != nil && time.Now().After(*key.ExpiresAt) {
		fail(c, 401, "API Key 已过期")
		return false
	}
	scopes := parseAPIKeyScopes(key.Scopes)
	reqScope := requiredScopeForRequest(c.Request.Method, c.FullPath())
	if !hasScope(scopes, reqScope) {
		fail(c, 403, "API Key 缺少所需权限："+reqScope)
		return false
	}
	c.Set("apiKeyID", key.ID)
	c.Set("apiKeyScopes", scopes)
	// Best-effort async usage tracking so API latency is unaffected.
	go func(id string) {
		now := time.Now()
		_ = s.db.Model(&APIKey{}).Where("id = ?", id).Updates(map[string]any{
			"call_count":   gorm.Expr("call_count + 1"),
			"last_used_at": now,
		}).Error
	}(key.ID)
	return true
}

func (s *server) listAPIKeys(c *gin.Context) {
	noStore(c)
	var rows []APIKey
	if err := s.db.WithContext(c.Request.Context()).Order("created_at DESC").Find(&rows).Error; report(c, err) {
		return
	}
	c.JSON(200, gin.H{"apiKeys": rows})
}

func (s *server) saveAPIKey(c *gin.Context) {
	noStore(c)
	c.Request.Body = httpMax(c, 16<<10)
	var input struct {
		Name          string     `json:"name"`
		Scopes        []string   `json:"scopes"`
		Enabled       *bool      `json:"enabled"`
		ExpiresAt     *time.Time `json:"expiresAt"`
		ClearExpiry   bool       `json:"clearExpiry"`
		ExpiresInDays int        `json:"expiresInDays"`
	}
	if c.ShouldBindJSON(&input) != nil {
		fail(c, 400, "API Key 参数无效")
		return
	}
	name := strings.TrimSpace(input.Name)
	if name == "" || len(name) > 80 {
		fail(c, 400, "请填写 1-80 字的密钥名称")
		return
	}
	scopes, err := normalizeAPIKeyScopes(input.Scopes)
	if err != nil {
		report(c, err)
		return
	}
	scopesJSON, _ := json.Marshal(scopes)
	enabled := true
	if input.Enabled != nil {
		enabled = *input.Enabled
	}
	var expiresAt *time.Time
	if !input.ClearExpiry {
		if input.ExpiresAt != nil {
			t := *input.ExpiresAt
			expiresAt = &t
		} else if input.ExpiresInDays > 0 {
			t := time.Now().Add(time.Duration(input.ExpiresInDays) * 24 * time.Hour)
			expiresAt = &t
		}
	}

	id := strings.TrimSpace(c.Param("id"))
	db := s.db.WithContext(c.Request.Context())
	now := time.Now()
	if id == "" {
		token, hash, hint := generateAPIKeyToken()
		row := APIKey{
			ID:        randomID(),
			Name:      name,
			TokenHash: hash,
			TokenHint: hint,
			Scopes:    JSON(scopesJSON),
			Enabled:   enabled,
			ExpiresAt: expiresAt,
			CreatedAt: now,
			UpdatedAt: now,
		}
		if err := db.Create(&row).Error; report(c, err) {
			return
		}
		c.JSON(200, gin.H{"apiKey": row, "token": token})
		return
	}
	var existing APIKey
	if err := db.First(&existing, "id = ?", id).Error; report(c, err) {
		return
	}
	existing.Name = name
	existing.Scopes = JSON(scopesJSON)
	existing.Enabled = enabled
	if input.ClearExpiry {
		existing.ExpiresAt = nil
	} else if expiresAt != nil {
		existing.ExpiresAt = expiresAt
	}
	existing.UpdatedAt = now
	if err := db.Save(&existing).Error; report(c, err) {
		return
	}
	c.JSON(200, gin.H{"apiKey": existing})
}

func (s *server) rotateAPIKey(c *gin.Context) {
	noStore(c)
	id := strings.TrimSpace(c.Param("id"))
	db := s.db.WithContext(c.Request.Context())
	var existing APIKey
	if err := db.First(&existing, "id = ?", id).Error; report(c, err) {
		return
	}
	token, hash, hint := generateAPIKeyToken()
	existing.TokenHash = hash
	existing.TokenHint = hint
	existing.UpdatedAt = time.Now()
	if err := db.Save(&existing).Error; report(c, err) {
		return
	}
	c.JSON(200, gin.H{"apiKey": existing, "token": token})
}

func (s *server) deleteAPIKey(c *gin.Context) {
	noStore(c)
	id := strings.TrimSpace(c.Param("id"))
	res := s.db.WithContext(c.Request.Context()).Delete(&APIKey{}, "id = ?", id)
	if report(c, res.Error) {
		return
	}
	if res.RowsAffected == 0 {
		fail(c, 404, "API Key 不存在")
		return
	}
	c.Status(204)
}
