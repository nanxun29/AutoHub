package main

import (
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"
)

func (s *server) runHistory(c *gin.Context) {
	noStore(c)
	page, err := strconv.Atoi(c.DefaultQuery("page", "1"))
	if err != nil || page < 1 || page > 1000000 {
		fail(c, 400, "无效页码")
		return
	}
	size, err := strconv.Atoi(c.DefaultQuery("size", "25"))
	if err != nil || size < 1 || size > 100 {
		fail(c, 400, "每页须为 1 至 100 条")
		return
	}
	q := s.db.WithContext(c.Request.Context()).Model(&Run{})
	if id := c.Query("device"); id != "" {
		q = q.Where("device_id=?", id)
	}
	if status := c.Query("status"); status == "active" {
		q = q.Where("status IN ?", busyStatuses)
	} else if status != "" {
		q = q.Where("status=?", status)
	}
	if keyword := strings.TrimSpace(c.Query("q")); keyword != "" {
		q = q.Where(`(strpos(lower(runs.id),lower(?))>0
  OR EXISTS (SELECT 1 FROM devices d WHERE d.id=runs.device_id AND NOT d.revoked AND strpos(lower(d.name),lower(?))>0)
  OR EXISTS (SELECT 1 FROM jsonb_array_elements(runs.items) AS item WHERE strpos(lower(concat_ws(' ',item->>'name',item->>'pluginId')),lower(?))>0)
  OR strpos(CASE status WHEN 'done' THEN '已完成' WHEN 'failed' THEN '失败' WHEN 'waiting' THEN '排队中' WHEN 'queued' THEN '等待设备确认' WHEN 'running' THEN '执行中' WHEN 'stopped' THEN '已停止' WHEN 'stopping' THEN '停止中' WHEN 'unconfirmed' THEN '设备状态待核实' END,?)>0)`, keyword, keyword, keyword, keyword)
	}
	var total int64
	if report(c, q.Count(&total).Error) {
		return
	}
	rows := []Run{}
	if report(c, q.Order("created_at DESC, id DESC").Offset((page-1)*size).Limit(size).Find(&rows).Error) {
		return
	}
	c.JSON(200, gin.H{"total": total, "rows": rows})
}
