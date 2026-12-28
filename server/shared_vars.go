package main

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

type SharedVar struct {
	Namespace string    `gorm:"primaryKey;column:namespace" json:"namespace"`
	VarKey    string    `gorm:"primaryKey;column:var_key" json:"key"`
	Value     string    `gorm:"column:value" json:"value"`
	UpdatedBy string    `gorm:"column:updated_by" json:"updatedBy,omitempty"`
	ExpiresAt time.Time `gorm:"column:expires_at" json:"expiresAt"`
	UpdatedAt time.Time `gorm:"column:updated_at" json:"updatedAt"`
}

func (SharedVar) TableName() string { return "shared_vars" }

type sharedVarHub struct {
	mu      sync.Mutex
	waiters map[string][]chan struct{}
}

func (h *sharedVarHub) key(ns, k string) string { return ns + "\x00" + k }

func (h *sharedVarHub) subscribe(ns, k string) (chan struct{}, func()) {
	ch := make(chan struct{}, 1)
	fk := h.key(ns, k)
	h.mu.Lock()
	if h.waiters == nil {
		h.waiters = map[string][]chan struct{}{}
	}
	h.waiters[fk] = append(h.waiters[fk], ch)
	h.mu.Unlock()
	return ch, func() {
		h.mu.Lock()
		defer h.mu.Unlock()
		list := h.waiters[fk]
		for i, c := range list {
			if c == ch {
				list = append(list[:i], list[i+1:]...)
				break
			}
		}
		if len(list) == 0 {
			delete(h.waiters, fk)
		} else {
			h.waiters[fk] = list
		}
	}
}

func (h *sharedVarHub) notify(ns, k string) {
	fk := h.key(ns, k)
	h.mu.Lock()
	list := append([]chan struct{}(nil), h.waiters[fk]...)
	h.mu.Unlock()
	for _, ch := range list {
		select {
		case ch <- struct{}{}:
		default:
		}
	}
}

func normalizeSharedVarKey(ns, key string) (string, string, error) {
	ns = strings.TrimSpace(ns)
	if ns == "" {
		ns = "default"
	}
	key = strings.TrimSpace(key)
	if len(ns) > 128 {
		return "", "", badRequest("共享变量命名空间不能超过 128 字符")
	}
	if key == "" || len(key) > 128 {
		return "", "", badRequest("共享变量键名须为 1-128 字符")
	}
	return ns, key, nil
}

func (s *server) setSharedVarRecord(ctx context.Context, ns, key, value, updatedBy string, ttlSeconds int) (SharedVar, error) {
	ns, key, err := normalizeSharedVarKey(ns, key)
	if err != nil {
		return SharedVar{}, err
	}
	if len(value) > 64*1024 {
		return SharedVar{}, badRequest("共享变量值不能超过 64 KiB")
	}
	if ttlSeconds <= 0 {
		ttlSeconds = 3600
	}
	if ttlSeconds > 7*86400 {
		ttlSeconds = 7 * 86400
	}
	now := time.Now()
	row := SharedVar{
		Namespace: ns,
		VarKey:    key,
		Value:     value,
		UpdatedBy: strings.TrimSpace(updatedBy),
		ExpiresAt: now.Add(time.Duration(ttlSeconds) * time.Second),
		UpdatedAt: now,
	}
	err = s.db.WithContext(ctx).Clauses(clause.OnConflict{
		Columns:   []clause.Column{{Name: "namespace"}, {Name: "var_key"}},
		DoUpdates: clause.AssignmentColumns([]string{"value", "updated_by", "expires_at", "updated_at"}),
	}).Create(&row).Error
	if err != nil {
		return SharedVar{}, err
	}
	s.sharedVars.notify(ns, key)
	return row, nil
}

func (s *server) getSharedVarRecord(ctx context.Context, ns, key string) (SharedVar, bool, error) {
	ns, key, err := normalizeSharedVarKey(ns, key)
	if err != nil {
		return SharedVar{}, false, err
	}
	var row SharedVar
	err = s.db.WithContext(ctx).First(&row, "namespace = ? AND var_key = ? AND expires_at > ?", ns, key, time.Now()).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return SharedVar{}, false, nil
	}
	if err != nil {
		return SharedVar{}, false, err
	}
	return row, true, nil
}

func (s *server) deleteSharedVarRecord(ctx context.Context, ns, key string) error {
	ns, key, err := normalizeSharedVarKey(ns, key)
	if err != nil {
		return err
	}
	return s.db.WithContext(ctx).Delete(&SharedVar{}, "namespace = ? AND var_key = ?", ns, key).Error
}

func (s *server) listSharedVarRecords(ctx context.Context, ns string) ([]SharedVar, error) {
	q := s.db.WithContext(ctx).Where("expires_at > ?", time.Now()).Order("updated_at DESC").Limit(500)
	if trimmed := strings.TrimSpace(ns); trimmed != "" {
		q = q.Where("namespace = ?", trimmed)
	}
	var rows []SharedVar
	if err := q.Find(&rows).Error; err != nil {
		return nil, err
	}
	return rows, nil
}

func (s *server) waitSharedVarRecord(ctx context.Context, ns, key, expected string, waitSeconds int) (SharedVar, bool, error) {
	ns, key, err := normalizeSharedVarKey(ns, key)
	if err != nil {
		return SharedVar{}, false, err
	}
	matches := func(row SharedVar) bool {
		if expected == "" {
			return true
		}
		return row.Value == expected
	}
	if row, ok, err := s.getSharedVarRecord(ctx, ns, key); err != nil {
		return SharedVar{}, false, err
	} else if ok && matches(row) {
		return row, true, nil
	}
	if waitSeconds <= 0 {
		return SharedVar{}, false, nil
	}
	if waitSeconds > 30 {
		waitSeconds = 30
	}
	ch, unsub := s.sharedVars.subscribe(ns, key)
	defer unsub()
	// Re-check after subscribing to avoid missed wakeup.
	if row, ok, err := s.getSharedVarRecord(ctx, ns, key); err != nil {
		return SharedVar{}, false, err
	} else if ok && matches(row) {
		return row, true, nil
	}
	timer := time.NewTimer(time.Duration(waitSeconds) * time.Second)
	defer timer.Stop()
	for {
		select {
		case <-ctx.Done():
			return SharedVar{}, false, ctx.Err()
		case <-timer.C:
			return SharedVar{}, false, nil
		case <-ch:
			if row, ok, err := s.getSharedVarRecord(ctx, ns, key); err != nil {
				return SharedVar{}, false, err
			} else if ok && matches(row) {
				return row, true, nil
			}
		}
	}
}

// Device endpoints: /api/v1/device/shared-vars
func (s *server) deviceSetSharedVar(c *gin.Context) {
	noStore(c)
	var input struct {
		Namespace  string `json:"namespace"`
		Key        string `json:"key"`
		Value      string `json:"value"`
		TTLSeconds int    `json:"ttlSeconds"`
	}
	if !bind(c, &input) {
		return
	}
	row, err := s.setSharedVarRecord(c.Request.Context(), input.Namespace, input.Key, input.Value, "device:"+c.GetString("device"), input.TTLSeconds)
	if report(c, err) {
		return
	}
	c.JSON(200, row)
}

func (s *server) deviceGetSharedVar(c *gin.Context) {
	noStore(c)
	ns := c.Query("namespace")
	key := c.Query("key")
	expected := c.Query("expected")
	waitSec, _ := strconv.Atoi(c.Query("waitSeconds"))
	row, found, err := s.waitSharedVarRecord(c.Request.Context(), ns, key, expected, waitSec)
	if err != nil {
		if errors.Is(err, context.Canceled) {
			return
		}
		report(c, err)
		return
	}
	if !found {
		c.JSON(200, gin.H{"found": false})
		return
	}
	c.JSON(200, gin.H{"found": true, "namespace": row.Namespace, "key": row.VarKey, "value": row.Value, "updatedAt": row.UpdatedAt, "expiresAt": row.ExpiresAt})
}

func (s *server) deviceDeleteSharedVar(c *gin.Context) {
	noStore(c)
	if report(c, s.deleteSharedVarRecord(c.Request.Context(), c.Query("namespace"), c.Query("key"))) {
		return
	}
	c.Status(204)
}

// Admin endpoints: /api/v1/shared-vars
func (s *server) adminListSharedVars(c *gin.Context) {
	noStore(c)
	rows, err := s.listSharedVarRecords(c.Request.Context(), c.Query("namespace"))
	if report(c, err) {
		return
	}
	c.JSON(200, gin.H{"vars": rows})
}

func (s *server) adminSetSharedVar(c *gin.Context) {
	noStore(c)
	var input struct {
		Namespace  string `json:"namespace"`
		Key        string `json:"key"`
		Value      string `json:"value"`
		TTLSeconds int    `json:"ttlSeconds"`
	}
	if !bind(c, &input) {
		return
	}
	row, err := s.setSharedVarRecord(c.Request.Context(), input.Namespace, input.Key, input.Value, "admin", input.TTLSeconds)
	if report(c, err) {
		return
	}
	c.JSON(200, row)
}

func (s *server) adminDeleteSharedVar(c *gin.Context) {
	noStore(c)
	if report(c, s.deleteSharedVarRecord(c.Request.Context(), c.Query("namespace"), c.Query("key"))) {
		return
	}
	c.Status(204)
}
