package main

import (
	"github.com/gin-gonic/gin"
	"time"
)

type activityItem struct {
	ID       string    `json:"id"`
	Scope    string    `json:"scope"`
	Status   string    `json:"status"`
	Detail   string    `json:"detail"`
	At       time.Time `json:"at"`
	HasImage bool      `json:"hasImage"`
}

// Do not include command payloads, model inputs or full snapshots in the index.
func (s *server) activity(c *gin.Context) {
	noStore(c)
	var query string
	switch c.Query("kind") {
	case "events":
		query = "SELECT run_id AS id,device_id AS scope,status,left(message,300) AS detail,created_at AS at,false AS has_image FROM run_events ORDER BY stream_id DESC LIMIT 150"
	case "commands":
		query = "SELECT id,device_id AS scope,CASE WHEN acknowledged_at IS NULL THEN 'pending' ELSE coalesce(nullif(result,''),'acknowledged') END AS status,kind || CASE WHEN result_message='' THEN '' ELSE ' · ' || left(result_message,300) END AS detail,coalesce(acknowledged_at,created_at) AS at,false AS has_image FROM commands ORDER BY coalesce(acknowledged_at,created_at) DESC LIMIT 150"
	case "agent":
		query = "SELECT id,plugin_id AS scope,snapshot->>'Status' AS status,'AI' AS detail,updated_at AS at,false AS has_image FROM ai_assist_tasks ORDER BY updated_at DESC LIMIT 150"
	case "runs":
		query = "SELECT id,device_id AS scope,status,progress::text || '%' AS detail,updated_at AS at,has_failure_image AS has_image FROM runs ORDER BY updated_at DESC LIMIT 150"
	default:
		fail(c, 400, "未知活动类型")
		return
	}
	items := []activityItem{}
	if report(c, s.db.WithContext(c.Request.Context()).Raw(query).Scan(&items).Error) {
		return
	}
	c.JSON(200, items)
}
