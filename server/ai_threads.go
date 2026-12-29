package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

const aiThreadsSchema = `CREATE TABLE IF NOT EXISTS ai_chat_threads (
    id text PRIMARY KEY,
    scope_id text NOT NULL,
    title text NOT NULL DEFAULT '新对话',
    messages jsonb NOT NULL DEFAULT '[]'::jsonb,
    compact jsonb,
    revision bigint NOT NULL DEFAULT 1,
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX IF NOT EXISTS idx_ai_chat_threads_scope_updated ON ai_chat_threads (scope_id, updated_at DESC)`

const (
	globalAIScopeID      = "_global"
	defaultAIThreadTitle = "新对话"
)

type AIChatThread struct {
	ID        string          `gorm:"primaryKey" json:"id"`
	ScopeID   string          `gorm:"column:scope_id" json:"scopeId"`
	Title     string          `json:"title"`
	Messages  json.RawMessage `gorm:"type:jsonb" json:"messages"`
	Compact   *JSON           `gorm:"type:jsonb" json:"compact,omitempty"`
	Revision  int64           `json:"revision"`
	CreatedAt time.Time       `json:"createdAt"`
	UpdatedAt time.Time       `json:"updatedAt"`
}

func (AIChatThread) TableName() string { return "ai_chat_threads" }

type aiChatThreadSummary struct {
	ID           string    `json:"id"`
	ScopeID      string    `json:"scopeId"`
	Title        string    `json:"title"`
	MessageCount int       `json:"messageCount"`
	Revision     int64     `json:"revision"`
	Running      bool      `json:"running"`
	CreatedAt    time.Time `json:"createdAt"`
	UpdatedAt    time.Time `json:"updatedAt"`
}

func trimTitleRunes(s string, max int) string {
	s = strings.TrimSpace(strings.ReplaceAll(strings.ReplaceAll(s, "\r", " "), "\n", " "))
	if s == "" || max <= 0 {
		return ""
	}
	if utf8.RuneCountInString(s) <= max {
		return s
	}
	runes := []rune(s)
	return strings.TrimSpace(string(runes[:max]))
}

func deriveAIThreadTitle(raw json.RawMessage) string {
	if len(bytes.TrimSpace(raw)) == 0 {
		return defaultAIThreadTitle
	}
	var items []struct {
		Role    string `json:"role"`
		Content string `json:"content"`
	}
	if err := json.Unmarshal(raw, &items); err != nil {
		return defaultAIThreadTitle
	}
	for _, item := range items {
		if item.Role != "user" {
			continue
		}
		text := strings.TrimSpace(item.Content)
		if idx := strings.Index(text, "\n\n引用节点（"); idx >= 0 {
			text = strings.TrimSpace(text[:idx])
		}
		if idx := strings.IndexAny(text, "\r\n"); idx >= 0 {
			text = strings.TrimSpace(text[:idx])
		}
		if title := trimTitleRunes(text, 24); title != "" {
			return title
		}
	}
	return defaultAIThreadTitle
}

func countJSONArrayItems(raw json.RawMessage) int {
	if len(bytes.TrimSpace(raw)) == 0 {
		return 0
	}
	var items []json.RawMessage
	if err := json.Unmarshal(raw, &items); err != nil {
		return 0
	}
	return len(items)
}

func (s *server) ensureAIScopeExists(c *gin.Context, scopeID string) bool {
	if scopeID == globalAIScopeID {
		return true
	}
	var count int64
	if err := s.db.WithContext(c.Request.Context()).Model(&Plugin{}).Where("id = ?", scopeID).Count(&count).Error; report(c, err) {
		return false
	}
	if count == 0 {
		fail(c, 404, "插件不存在，请先保存插件草稿")
		return false
	}
	return true
}

func (s *server) listAIChatThreads(c *gin.Context) {
	noStore(c)
	scopeID := strings.TrimSpace(c.Param("id"))
	if scopeID == "" || scopeID == "_unsaved" {
		c.JSON(200, gin.H{"sessions": []aiChatThreadSummary{}})
		return
	}
	db := s.db.WithContext(c.Request.Context())
	var threads []AIChatThread
	if err := db.Where("scope_id = ?", scopeID).Order("updated_at DESC, created_at DESC").Limit(100).Find(&threads).Error; report(c, err) {
		return
	}
	// Smoothly migrate legacy single-session history into the first thread when none exist yet.
	if len(threads) == 0 && scopeID != globalAIScopeID {
		var legacy AIChatSession
		err := db.First(&legacy, "plugin_id = ?", scopeID).Error
		if err == nil && countJSONArrayItems(legacy.Messages) > 0 {
			now := legacy.UpdatedAt
			if now.IsZero() {
				now = time.Now()
			}
			migrated := AIChatThread{
				ID:        "legacy-" + scopeID,
				ScopeID:   scopeID,
				Title:     deriveAIThreadTitle(legacy.Messages),
				Messages:  legacy.Messages,
				Compact:   legacy.Compact,
				Revision:  max(int64(1), legacy.Revision),
				CreatedAt: now,
				UpdatedAt: now,
			}
			if migrated.Title == defaultAIThreadTitle {
				migrated.Title = "历史对话"
			}
			if err := db.Clauses(clause.OnConflict{DoNothing: true}).Create(&migrated).Error; err == nil {
				_ = db.Where("plugin_id = ?", scopeID).Delete(&AIChatSession{}).Error
			}
			_ = db.Where("scope_id = ?", scopeID).Order("updated_at DESC, created_at DESC").Limit(100).Find(&threads).Error
		}
	}
	summaries := make([]aiChatThreadSummary, 0, len(threads))
	for _, t := range threads {
		title := strings.TrimSpace(t.Title)
		if title == "" {
			title = defaultAIThreadTitle
		}
		summaries = append(summaries, aiChatThreadSummary{
			ID:           t.ID,
			ScopeID:      t.ScopeID,
			Title:        title,
			MessageCount: countJSONArrayItems(t.Messages),
			Revision:     t.Revision,
			Running:      aiSessions.isRunning(scopeID, t.ID),
			CreatedAt:    t.CreatedAt,
			UpdatedAt:    t.UpdatedAt,
		})
	}
	c.JSON(200, gin.H{"sessions": summaries})
}

func (s *server) createAIChatThread(c *gin.Context) {
	noStore(c)
	c.Request.Body = httpMax(c, 64<<10)
	scopeID := strings.TrimSpace(c.Param("id"))
	if scopeID == "" || scopeID == "_unsaved" {
		fail(c, 400, "未保存的插件暂不支持服务端同步会话")
		return
	}
	if !s.ensureAIScopeExists(c, scopeID) {
		return
	}
	var input struct {
		Title string `json:"title"`
	}
	_ = c.ShouldBindJSON(&input)
	title := trimTitleRunes(input.Title, 48)
	if title == "" {
		title = defaultAIThreadTitle
	}
	now := time.Now()
	rec := AIChatThread{
		ID:        randomID(),
		ScopeID:   scopeID,
		Title:     title,
		Messages:  json.RawMessage("[]"),
		Revision:  1,
		CreatedAt: now,
		UpdatedAt: now,
	}
	if err := s.db.WithContext(c.Request.Context()).Create(&rec).Error; report(c, err) {
		return
	}
	c.JSON(201, rec)
}

func (s *server) getAIChatThread(c *gin.Context) {
	noStore(c)
	scopeID := strings.TrimSpace(c.Param("id"))
	sessionID := strings.TrimSpace(c.Param("sessionId"))
	if scopeID == "" || scopeID == "_unsaved" || sessionID == "" {
		fail(c, 404, "会话不存在")
		return
	}
	var rec AIChatThread
	err := s.db.WithContext(c.Request.Context()).Where("id = ? AND scope_id = ?", sessionID, scopeID).First(&rec).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		fail(c, 404, "会话不存在")
		return
	}
	if report(c, err) {
		return
	}
	if len(bytes.TrimSpace(rec.Messages)) == 0 {
		rec.Messages = json.RawMessage("[]")
	}
	if strings.TrimSpace(rec.Title) == "" {
		rec.Title = defaultAIThreadTitle
	}
	resp := gin.H{
		"id":        rec.ID,
		"scopeId":   rec.ScopeID,
		"title":     rec.Title,
		"messages":  rec.Messages,
		"compact":   rec.Compact,
		"revision":  rec.Revision,
		"createdAt": rec.CreatedAt,
		"updatedAt": rec.UpdatedAt,
		"running":   false,
	}
	if run := aiSessions.get(scopeID, sessionID); run != nil {
		msgs, rev, lastSeq, running, assistantID, tasks, completed, stage, progress, retries := run.liveState()
		if running {
			resp["messages"] = msgs
			if rev > rec.Revision {
				resp["revision"] = rev
			}
			resp["running"] = true
			resp["activeAssistantId"] = assistantID
			resp["lastSeq"] = lastSeq
			resp["tasks"] = tasks
			resp["completed"] = completed
			resp["stage"] = stage
			resp["progress"] = progress
			resp["retries"] = retries
		}
	}
	c.JSON(200, resp)
}

func (s *server) saveAIChatThread(c *gin.Context) {
	noStore(c)
	c.Request.Body = httpMax(c, 2<<20)
	scopeID := strings.TrimSpace(c.Param("id"))
	sessionID := strings.TrimSpace(c.Param("sessionId"))
	if scopeID == "" || scopeID == "_unsaved" || sessionID == "" {
		fail(c, 400, "未保存的插件暂不支持服务端同步会话")
		return
	}
	if !s.ensureAIScopeExists(c, scopeID) {
		return
	}
	var input struct {
		Compact  *sessionSummary `json:"compact"`
		Revision int64           `json:"revision"`
		Title    string          `json:"title"`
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
	compact, err := sessionCompact(input.Compact, sanitized)
	if report(c, err) {
		return
	}
	db := s.db.WithContext(c.Request.Context())
	now := time.Now()
	title := trimTitleRunes(input.Title, 48)
	if input.Revision == 0 {
		if title == "" || title == defaultAIThreadTitle {
			title = deriveAIThreadTitle(sanitized)
		}
		rec := AIChatThread{
			ID:        sessionID,
			ScopeID:   scopeID,
			Title:     title,
			Messages:  sanitized,
			Compact:   compact,
			Revision:  1,
			CreatedAt: now,
			UpdatedAt: now,
		}
		op := db.Clauses(clause.OnConflict{DoNothing: true}).Create(&rec)
		if report(c, op.Error) {
			return
		}
		if op.RowsAffected != 1 {
			fail(c, 409, "会话已在其他窗口修改，请保留当前内容并重新加载")
			return
		}
		c.JSON(200, gin.H{"id": rec.ID, "scopeId": rec.ScopeID, "title": rec.Title, "revision": rec.Revision, "updatedAt": rec.UpdatedAt})
		return
	}
	var existing AIChatThread
	if err := db.Select("id", "title", "revision").Where("id = ? AND scope_id = ?", sessionID, scopeID).First(&existing).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			fail(c, 404, "会话不存在")
			return
		}
		report(c, err)
		return
	}
	nextTitle := existing.Title
	if title != "" && title != defaultAIThreadTitle {
		nextTitle = title
	} else if strings.TrimSpace(nextTitle) == "" || nextTitle == defaultAIThreadTitle {
		nextTitle = deriveAIThreadTitle(sanitized)
	}
	rec := AIChatThread{
		Title:     nextTitle,
		Messages:  sanitized,
		Compact:   compact,
		Revision:  input.Revision + 1,
		UpdatedAt: now,
	}
	op := db.Model(&AIChatThread{}).
		Where("id = ? AND scope_id = ? AND revision = ?", sessionID, scopeID, input.Revision).
		Select("title", "compact", "messages", "revision", "updated_at").
		Updates(&rec)
	if report(c, op.Error) {
		return
	}
	if op.RowsAffected != 1 {
		fail(c, 409, "会话已在其他窗口修改，请保留当前内容并重新加载")
		return
	}
	c.JSON(200, gin.H{"id": sessionID, "scopeId": scopeID, "title": nextTitle, "revision": rec.Revision, "updatedAt": now})
}

func (s *server) renameAIChatThread(c *gin.Context) {
	noStore(c)
	c.Request.Body = httpMax(c, 16<<10)
	scopeID := strings.TrimSpace(c.Param("id"))
	sessionID := strings.TrimSpace(c.Param("sessionId"))
	var input struct {
		Title string `json:"title"`
	}
	if c.ShouldBindJSON(&input) != nil {
		fail(c, 400, "会话名称格式无效")
		return
	}
	title := trimTitleRunes(input.Title, 48)
	if title == "" {
		fail(c, 400, "会话名称不能为空")
		return
	}
	now := time.Now()
	op := s.db.WithContext(c.Request.Context()).
		Model(&AIChatThread{}).
		Where("id = ? AND scope_id = ?", sessionID, scopeID).
		Updates(map[string]any{"title": title, "updated_at": now})
	if report(c, op.Error) {
		return
	}
	if op.RowsAffected != 1 {
		fail(c, 404, "会话不存在")
		return
	}
	c.JSON(200, gin.H{"id": sessionID, "title": title, "updatedAt": now})
}

func (s *server) deleteAIChatThread(c *gin.Context) {
	noStore(c)
	scopeID := strings.TrimSpace(c.Param("id"))
	sessionID := strings.TrimSpace(c.Param("sessionId"))
	key := sessionRunKey(scopeID, sessionID)
	for _, v := range s.jobs.list(key) {
		if v.Ended == 0 {
			fail(c, 409, "请先停止此会话的后台任务")
			return
		}
	}
	if run := aiSessions.get(scopeID, sessionID); run != nil {
		run.markDeleted()
		run.stop()
		aiSessions.removeIfSame(run)
	}
	err := s.db.WithContext(c.Request.Context()).Transaction(func(tx *gorm.DB) error {
		if err := tx.Where("id = ? AND scope_id = ?", sessionID, scopeID).Delete(&AIChatThread{}).Error; err != nil {
			return err
		}
		if sessionID == "legacy-"+scopeID && scopeID != "" && scopeID != globalAIScopeID {
			if err := tx.Where("plugin_id=?", scopeID).Delete(&AIChatSession{}).Error; err != nil {
				return err
			}
		}
		return tx.Where("scope=? AND session=?", scopeID, sessionID).Delete(&storedJob{}).Error
	})
	if report(c, err) {
		return
	}
	for _, v := range s.jobs.list(key) {
		if v.Ended != 0 {
			s.jobs.remove(v.ID)
		}
	}
	c.Status(204)
}
