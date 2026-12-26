package main

import (
	"context"
	"errors"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

const globalSecretsSchema = `CREATE TABLE IF NOT EXISTS global_secrets (
  name text PRIMARY KEY,
  value text NOT NULL,
  is_secret boolean NOT NULL DEFAULT true,
  description text NOT NULL DEFAULT '',
  updated_at timestamptz NOT NULL DEFAULT now()
)`

var secretNamePattern = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]{0,63}$`)

type GlobalSecret struct {
	Name        string    `gorm:"primaryKey" json:"name"`
	Value       string    `json:"-"`
	IsSecret    bool      `gorm:"column:is_secret" json:"isSecret"`
	Description string    `json:"description"`
	UpdatedAt   time.Time `json:"updatedAt"`
}

func (GlobalSecret) TableName() string { return "global_secrets" }

type globalSecretView struct {
	Name        string    `json:"name"`
	Value       string    `json:"value,omitempty"`
	HasValue    bool      `json:"hasValue"`
	ValueHint   string    `json:"valueHint,omitempty"`
	IsSecret    bool      `json:"isSecret"`
	Description string    `json:"description"`
	UpdatedAt   time.Time `json:"updatedAt"`
}

func maskSecretValue(v string) string {
	r := []rune(v)
	switch {
	case len(r) == 0:
		return ""
	case len(r) <= 4:
		return "****"
	case len(r) <= 8:
		return string(r[:1]) + "****" + string(r[len(r)-1:])
	default:
		return string(r[:2]) + "****" + string(r[len(r)-2:])
	}
}

func toGlobalSecretView(rec GlobalSecret) globalSecretView {
	view := globalSecretView{
		Name:        rec.Name,
		HasValue:    rec.Value != "",
		IsSecret:    rec.IsSecret,
		Description: rec.Description,
		UpdatedAt:   rec.UpdatedAt,
	}
	if rec.IsSecret {
		view.ValueHint = maskSecretValue(rec.Value)
	} else {
		view.Value = rec.Value
	}
	return view
}

func (s *server) listGlobalSecrets(c *gin.Context) {
	noStore(c)
	var rows []GlobalSecret
	if err := s.db.WithContext(c.Request.Context()).Order("name ASC").Find(&rows).Error; report(c, err) {
		return
	}
	out := make([]globalSecretView, 0, len(rows))
	for _, r := range rows {
		out = append(out, toGlobalSecretView(r))
	}
	c.JSON(200, gin.H{"secrets": out})
}

func (s *server) saveGlobalSecret(c *gin.Context) {
	noStore(c)
	var input struct {
		Name        string `json:"name"`
		Value       string `json:"value"`
		IsSecret    *bool  `json:"isSecret"`
		Description string `json:"description"`
	}
	if !bind(c, &input) {
		return
	}
	name := strings.TrimSpace(c.Param("name"))
	if name == "" {
		name = strings.TrimSpace(input.Name)
	}
	if !secretNamePattern.MatchString(name) {
		fail(c, 400, "变量名须以字母或下划线开头，仅含字母、数字和下划线（最多 64 位）")
		return
	}
	if len(input.Value) > 8192 {
		fail(c, 400, "变量值不能超过 8192 字符")
		return
	}
	desc := strings.TrimSpace(input.Description)
	if len(desc) > 240 {
		fail(c, 400, "说明不能超过 240 字符")
		return
	}

	db := s.db.WithContext(c.Request.Context())
	var existing GlobalSecret
	err := db.First(&existing, "name = ?", name).Error
	exists := err == nil
	if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
		report(c, err)
		return
	}
	isSecret := true
	if input.IsSecret != nil {
		isSecret = *input.IsSecret
	} else if exists {
		isSecret = existing.IsSecret
	}
	val := input.Value
	if val == "" && exists {
		val = existing.Value
	}
	if val == "" {
		fail(c, 400, "请输入变量值")
		return
	}
	rec := GlobalSecret{
		Name:        name,
		Value:       val,
		IsSecret:    isSecret,
		Description: desc,
		UpdatedAt:   time.Now(),
	}
	if exists {
		if err := db.Save(&rec).Error; report(c, err) {
			return
		}
	} else {
		if err := db.Create(&rec).Error; report(c, err) {
			return
		}
	}
	c.JSON(200, toGlobalSecretView(rec))
}

func (s *server) deleteGlobalSecret(c *gin.Context) {
	noStore(c)
	name := strings.TrimSpace(c.Param("name"))
	if name == "" {
		fail(c, 400, "缺少变量名")
		return
	}
	if err := s.db.WithContext(c.Request.Context()).Delete(&GlobalSecret{}, "name = ?", name).Error; report(c, err) {
		return
	}
	c.Status(204)
}

func loadGlobalSecretMap(db *gorm.DB) map[string]string {
	if db == nil {
		return nil
	}
	var rows []GlobalSecret
	if err := db.Find(&rows).Error; err != nil || len(rows) == 0 {
		return nil
	}
	out := make(map[string]string, len(rows))
	for _, r := range rows {
		if r.Name != "" && r.Value != "" {
			out["secret."+r.Name] = r.Value
		}
	}
	return out
}

// injectSecretsIntoItems returns a cloned items slice with global secret.* variables
// merged into each item's Configuration.Vars without mutating the stored Run.Items.
func injectSecretsIntoItems(db *gorm.DB, items []Item) []Item {
	secrets := loadGlobalSecretMap(db)
	if len(secrets) == 0 || len(items) == 0 {
		return items
	}
	out := make([]Item, len(items))
	for i, item := range items {
		cp := item
		merged := make(map[string]string, len(secrets)+len(item.Configuration.Vars))
		for k, v := range secrets {
			merged[k] = v
		}
		for k, v := range item.Configuration.Vars {
			merged[k] = v
		}
		cp.Configuration.Vars = merged
		out[i] = cp
	}
	return out
}

func injectSecretsIntoRawItems(db *gorm.DB, items []gin.H) []gin.H {
	secrets := loadGlobalSecretMap(db)
	if len(secrets) == 0 || len(items) == 0 {
		return items
	}
	out := make([]gin.H, len(items))
	for i, it := range items {
		cp := gin.H{}
		for k, v := range it {
			cp[k] = v
		}
		cfgMap := gin.H{}
		if existingCfg, ok := it["configuration"].(gin.H); ok {
			for k, v := range existingCfg {
				cfgMap[k] = v
			}
		} else if existingCfg, ok := it["configuration"].(map[string]any); ok {
			for k, v := range existingCfg {
				cfgMap[k] = v
			}
		}
		varsMap := map[string]string{}
		for k, v := range secrets {
			varsMap[k] = v
		}
		if existingVars, ok := cfgMap["vars"].(map[string]string); ok {
			for k, v := range existingVars {
				varsMap[k] = v
			}
		}
		cfgMap["vars"] = varsMap
		cp["configuration"] = cfgMap
		out[i] = cp
	}
	return out
}

// redactGlobalSecrets replaces all stored secret values (len >= 4) with ***.
func redactGlobalSecrets(ctx context.Context, db *gorm.DB, text string) string {
	if db == nil || text == "" {
		return text
	}
	var rows []GlobalSecret
	if err := db.WithContext(ctx).Where("is_secret = true").Find(&rows).Error; err != nil || len(rows) == 0 {
		return text
	}
	vals := make([]string, 0, len(rows))
	for _, r := range rows {
		if len(r.Value) >= 4 {
			vals = append(vals, r.Value)
		}
	}
	// Replace longest secrets first to avoid partial masking.
	sort.Slice(vals, func(i, j int) bool { return len(vals[i]) > len(vals[j]) })
	res := text
	for _, v := range vals {
		if strings.Contains(res, v) {
			res = strings.ReplaceAll(res, v, "***")
		}
	}
	return res
}
