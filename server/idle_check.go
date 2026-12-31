package main

import (
	"context"
	"encoding/json"
	"time"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

type idleResult struct {
	RunID    string `json:"runId"`
	Released bool   `json:"released"`
	Message  string `json:"message"`
}

func (s *server) verifyIdleHandler(c *gin.Context) {
	noStore(c)
	result, err := s.verifyReservation(c.Request.Context(), c.Param("id"), "")
	if !report(c, err) {
		c.JSON(200, result)
	}
}

func (s *server) verifyReservation(ctx context.Context, runID, device string) (idleResult, error) {
	result := idleResult{RunID: runID}
	db := s.db.WithContext(ctx)
	var cmdID string
	err := db.Transaction(func(tx *gorm.DB) error {
		var r Run
		q := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("id=?", runID)
		if device != "" {
			q = q.Where("device_id=?", device)
		}
		if err := q.First(&r).Error; err != nil {
			return err
		}
		if terminal(r.Status) {
			result.Released = true
			result.Message = "该任务已经结束"
			return nil
		}
		if r.Status != "unconfirmed" {
			return badRequest("只能核实状态待确认的任务")
		}
		var d Device
		if err := tx.Select("id,last_seen,health,revoked").First(&d, "id=?", r.DeviceID).Error; err != nil {
			return err
		}
		if !available(d) {
			return badRequest("设备离线，无法核实")
		}
		var h deviceHealth
		if d.Health == nil || json.Unmarshal(*d.Health, &h) != nil || !h.CanVerifyIdle {
			return badRequest("尚未收到支持空闲核实的设备上报，请检查客户端版本")
		}
		if h.ActiveRunID != "" {
			return badRequest("手机最近仍上报运行中的任务，请等待下一次状态上报")
		}
		var err error
		cmdID, err = queueIdleCheck(tx, r, true)
		return err
	})
	if err != nil || result.Released {
		return result, err
	}

	// The transaction must end before waiting: the socket reader needs the same row lock.
	tick := time.NewTicker(350 * time.Millisecond)
	defer tick.Stop()
	timeout := time.NewTimer(6 * time.Second)
	defer timeout.Stop()
	for {
		select {
		case <-ctx.Done():
			return result, ctx.Err()
		case <-timeout.C:
			result.Message = "尚未收到空闲确认，保留占用，设备上线后将继续核实"
			return result, nil
		case <-tick.C:
			var state struct {
				Status, Result, ResultMessage string
				AcknowledgedAt                *time.Time
			}
			if err := db.Table("runs r").Select("r.status,c.result,c.result_message,c.acknowledged_at").Joins("LEFT JOIN commands c ON c.id=? AND c.device_id=r.device_id", cmdID).Where("r.id=?", runID).Take(&state).Error; err != nil {
				return result, err
			}
			if terminal(state.Status) {
				result.Released = true
				result.Message = "该任务的设备占用已解除"
				return result, nil
			}
			if state.AcknowledgedAt != nil {
				result.Message = "手机未确认执行引擎空闲，已保留占用"
				if state.ResultMessage != "" && state.Result != "success" {
					result.Message += "：" + state.ResultMessage
				}
				return result, nil
			}
		}
	}
}
