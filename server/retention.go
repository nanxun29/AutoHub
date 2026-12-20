package main

import (
	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
	"time"
)

const retentionSchema = `
CREATE TABLE IF NOT EXISTS retention_policies (
 id integer PRIMARY KEY CHECK (id=1),
 revision bigint NOT NULL DEFAULT 1,
 run_days integer NOT NULL DEFAULT 30,
 max_runs integer NOT NULL DEFAULT 500,
 image_days integer NOT NULL DEFAULT 30,
 command_days integer NOT NULL DEFAULT 30
);
INSERT INTO retention_policies(id) VALUES(1) ON CONFLICT DO NOTHING;
CREATE INDEX IF NOT EXISTS acknowledged_commands ON commands(acknowledged_at) WHERE acknowledged_at IS NOT NULL;
`

type retentionPolicy struct {
	ID          int   `json:"-"`
	Revision    int64 `json:"revision"`
	RunDays     int   `json:"runDays"`
	MaxRuns     int   `json:"maxRuns"`
	ImageDays   int   `json:"imageDays"`
	CommandDays int   `json:"commandDays"`
}

func (p retentionPolicy) valid() bool {
	return p.RunDays >= 0 && p.RunDays <= 3650 && p.ImageDays >= 0 && p.ImageDays <= 3650 && p.CommandDays >= 1 && p.CommandDays <= 3650 && p.MaxRuns >= 0 && p.MaxRuns <= 1000000
}
func (s *server) retention(c *gin.Context) {
	noStore(c)
	var policy retentionPolicy
	db := s.db.WithContext(c.Request.Context())
	if c.Request.Method == "GET" {
		if report(c, db.First(&policy, 1).Error) {
			return
		}
	} else {
		if !bind(c, &policy) {
			return
		}
		if !policy.valid() {
			fail(c, 400, "请检查保留天数和记录上限")
			return
		}
		if c.Request.Method == "PUT" {
			old := policy.Revision
			policy.ID = 1
			policy.Revision++
			op := db.Model(&retentionPolicy{}).Where("id=1 AND revision=?", old).Select("revision", "run_days", "max_runs", "image_days", "command_days").Updates(&policy)
			if report(c, op.Error) {
				return
			}
			if op.RowsAffected == 0 {
				fail(c, 409, "清理设置已更新，请重新加载")
				return
			}
		}
	}
	var count int64
	if report(c, expiredRuns(db, policy, time.Now()).Count(&count).Error) {
		return
	}
	c.JSON(200, gin.H{"policy": policy, "expiredRuns": count, "timeoutMinutes": int(s.staleRunTimeout().Minutes())})
}
func expiredRuns(tx *gorm.DB, p retentionPolicy, now time.Time) *gorm.DB {
	terminal := []string{"done", "failed", "stopped"}
	q := tx.Model(&Run{}).Where("status IN ?", terminal)
	filters := tx.Session(&gorm.Session{NewDB: true}).Where("false")
	if p.RunDays > 0 {
		filters = filters.Or("updated_at < ?", now.AddDate(0, 0, -p.RunDays))
	}
	if p.MaxRuns > 0 {
		filters = filters.Or("id IN (?)", tx.Model(&Run{}).Select("id").Where("status IN ?", terminal).Order("created_at DESC,id DESC").Offset(p.MaxRuns))
	}
	return q.Where(filters)
}
func pruneBatch(tx *gorm.DB, now time.Time) error {
	var p retentionPolicy
	if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).First(&p, 1).Error; err != nil {
		return err
	}
	var ids []string
	if err := expiredRuns(tx, p, now).Order("updated_at,id").Limit(500).Clauses(clause.Locking{Strength: "UPDATE", Options: "SKIP LOCKED"}).Pluck("id", &ids).Error; err != nil {
		return err
	}
	if len(ids) > 0 {
		if err := tx.Where("run_id IN ?", ids).Delete(&RunEvent{}).Error; err != nil {
			return err
		}
		if err := tx.Where("id IN ?", ids).Delete(&Run{}).Error; err != nil {
			return err
		}
	}
	if p.ImageDays > 0 {
		if err := tx.Exec(`WITH expired AS (SELECT r.id FROM runs r JOIN run_failure_images f ON f.run_id=r.id WHERE r.status IN ('done','failed','stopped') AND f.created_at < ? ORDER BY f.created_at LIMIT 500 FOR UPDATE OF r SKIP LOCKED),
 removed AS (DELETE FROM run_failure_images WHERE run_id IN (SELECT id FROM expired) RETURNING run_id)
 UPDATE runs SET has_failure_image=false WHERE id IN (SELECT run_id FROM removed)`, now.AddDate(0, 0, -p.ImageDays)).Error; err != nil {
			return err
		}
	}
	return tx.Exec("DELETE FROM commands WHERE id IN (SELECT id FROM commands WHERE acknowledged_at < ? ORDER BY acknowledged_at LIMIT 2000)", now.AddDate(0, 0, -p.CommandDays)).Error
}

// A phone must not forget an id while its acknowledgement might still be
// lost. Commands already removed by retention are never reissued.
func (s *server) retiredCommands(c *gin.Context) {
	noStore(c)
	var input struct {
		IDs []string `json:"ids"`
	}
	if !bind(c, &input) {
		return
	}
	if len(input.IDs) == 0 || len(input.IDs) > 256 {
		fail(c, 400, "每次查询 1 至 256 条命令")
		return
	}
	for _, id := range input.IDs {
		if len(id) != 32 {
			fail(c, 400, "命令编号无效")
			return
		}
	}
	var pending []string
	if report(c, s.db.WithContext(c.Request.Context()).Model(&Command{}).Where("device_id=? AND id IN ? AND acknowledged_at IS NULL", c.GetString("device"), input.IDs).Pluck("id", &pending).Error) {
		return
	}
	keep := map[string]bool{}
	for _, id := range pending {
		keep[id] = true
	}
	ids := []string{}
	for _, id := range input.IDs {
		if !keep[id] {
			ids = append(ids, id)
		}
	}
	c.JSON(200, gin.H{"ids": ids})
}
