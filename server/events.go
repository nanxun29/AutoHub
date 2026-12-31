package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/gorilla/websocket"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

type deviceMessage struct {
	DisplayPending bool              `json:"displayPending"`
	Health         *deviceHealth     `json:"health"`
	Result         string            `json:"result"`
	Detail         string            `json:"detail"`
	Debug          *debugState       `json:"debug"`
	Kind           string            `json:"kind"`
	ID             string            `json:"id"`
	Installed      map[string]string `json:"installed"`
}

func (s *server) socket(c *gin.Context) {
	id := c.GetString("device")
	connected := time.Now()
	upgrader := websocket.Upgrader{}
	connection, err := upgrader.Upgrade(c.Writer, c.Request, nil)
	if err != nil {
		return
	}
	defer connection.Close()
	if c.GetHeader("X-AutoHub-Uninstall") == "1" {
		s.uninstallPeers.Store(id, connection)
		defer s.uninstallPeers.CompareAndDelete(id, connection)
	} else {
		s.uninstallPeers.Delete(id)
	}
	captureReady := c.GetHeader(coordinateCapabilityHeader) == coordinateCapability
	connection.SetReadLimit(64 << 10)
	_ = connection.SetReadDeadline(time.Now().Add(25 * time.Second))
	connection.SetPongHandler(func(string) error { return connection.SetReadDeadline(time.Now().Add(25 * time.Second)) })
	if c.GetHeader("X-AutoHub-Debug") == "1" {
		s.debug.connect(id, connection)
		defer s.debug.disconnect(id, connection)
	}
	res := s.db.Model(&Device{}).Where("id = ? AND revoked = false", id).Updates(map[string]any{"connected_at": connected, "health": nil, "capabilities": deviceCapabilities(c), "last_seen": connected, "client_version": shortText(cleanNote(c.GetHeader("X-AutoHub-Version")), 80)})
	if res.Error != nil || res.RowsAffected == 0 {
		return
	}
	s.screens.connect(id, connection, captureReady, c.GetHeader(loopScreenCapabilityHeader) == "1", runtimeCapabilities{nested: c.GetHeader(nestedHeader) == "1", budget: c.GetHeader("X-AutoHub-Budget") == "1"})
	defer s.screens.disconnect(id, connection)
	s.interactive.connect(id, connection, c.GetHeader(interactiveHeader) == interactiveVersion)
	defer s.interactive.disconnect(id, connection)
	s.widgets.connect(id, connection, c.GetHeader(widgetCapabilityHeader) == "1", c.GetHeader("X-AutoHub-Widget-V2") == "1")
	defer s.widgets.disconnect(id, connection)
	s.ocr.connect(id, connection, c.GetHeader(ocrCapabilityHeader) == "1")
	defer s.ocr.disconnect(id, connection)
	var remoteActionCh chan remoteActionEnvelope
	if peer := s.remoteActions.connect(id, connection, c.GetHeader(remoteActionCapabilityHeader) == "1"); peer != nil {
		remoteActionCh = peer.send
		defer s.remoteActions.disconnect(id, connection)
	}
	var appRequests chan string
	if c.GetHeader(launcherHeader) == "1" {
		appRequests = make(chan string)
		peer := &launcherPeer{runtimeV2: c.GetHeader(runtimeHeader) == "2", restoreApp: c.GetHeader(restoreAppHeader) == "1", installV2: c.GetHeader(installHeader) == "2", policies: c.GetHeader(policyHeader) == "1", appTests: c.GetHeader(appTestHeader) == "1", send: appRequests, done: make(chan struct{})}
		s.launchers.Store(id, peer)
		defer close(peer.done)
		defer s.launchers.CompareAndDelete(id, peer)
	} else {
		s.launchers.Delete(id)
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		for {
			var message deviceMessage
			if err := connection.ReadJSON(&message); err != nil {
				return
			}
			switch message.Kind {
			case "debugState":
				s.debug.update(id, connection, message.Debug)
			case "ack":
				result := message.Result
				if result != "failed" && result != "success" && result != "accepted" {
					result = "received"
				}
				if result == "success" && message.Detail == "idle_verified" {
					if err := s.confirmIdle(id, message.ID, message.DisplayPending); err != nil {
						return
					}
				}
				detail := redactGlobalSecrets(c.Request.Context(), s.db, shortText(cleanNote(message.Detail), 350))
				if err := s.db.Model(&Command{}).Where("id = ? AND device_id = ? AND (acknowledged_at IS NULL OR (kind = 'selfUpdate' AND result='accepted' AND ?='failed'))", message.ID, id, result).Updates(map[string]any{"acknowledged_at": time.Now(), "result": result, "result_message": detail}).Error; err != nil {
					return
				}
			case "health":
				if message.Health == nil || !message.Health.valid() {
					continue
				}
				message.Health.ReportedAt = time.Now()
				message.Health.ClockOffsetSeconds = 0
				if message.Health.DeviceMillis > 0 {
					message.Health.ClockOffsetSeconds = message.Health.DeviceMillis/1000 - message.Health.ReportedAt.Unix()
				}
				if err := s.db.Model(&Device{}).Where("id=? AND revoked=false AND connected_at=?", id, connected).Update("health", encoded(message.Health)).Error; err != nil {
					return
				}
				if message.Health.CanVerifyIdle && message.Health.ActiveRunID == "" {
					if err := s.requestIdleCheck(id); err != nil {
						log.Printf("device reconciliation: %v", err)
					}
				}
			case "inventory":
				if len(message.Installed) > 250 {
					return
				}
				for key, version := range message.Installed {
					if !identifier.MatchString(key) || !versionPattern.MatchString(version) {
						return
					}
				}
				if err := s.db.Model(&Device{}).Where("id = ? AND revoked = false", id).Update("installed", encoded(message.Installed)).Error; err != nil {
					return
				}
				go s.autoUpdateDevicePlugins(id, message.Installed)
			}
		}
	}()
	commands := time.NewTicker(time.Second)
	defer commands.Stop()
	heartbeat := time.NewTicker(6 * time.Second)
	defer heartbeat.Stop()
	refresh := func() bool {
		result := s.db.Model(&Device{}).Where("id = ? AND revoked = false", id).Update("last_seen", time.Now())
		return result.Error == nil && result.RowsAffected == 1
	}
	lastPreview := ""
	lastSent := map[string]time.Time{}
	for {
		select {
		case <-done:
			return
		case <-c.Request.Context().Done():
			return
		case <-heartbeat.C:
			if !refresh() || connection.WriteControl(websocket.PingMessage, nil, time.Now().Add(3*time.Second)) != nil {
				return
			}
		case request := <-appRequests:
			_ = connection.SetWriteDeadline(time.Now().Add(4 * time.Second))
			if connection.WriteJSON(gin.H{"kind": "launcherApps", "id": request}) != nil {
				return
			}
		case req := <-remoteActionCh:
			_ = connection.SetWriteDeadline(time.Now().Add(4 * time.Second))
			var msg gin.H
			if req.Cancel {
				msg = gin.H{"kind": "cancelRemoteAction", "id": req.ID}
			} else {
				msg = gin.H{"kind": "remoteAction", "id": req.ID, "action": req.Action}
			}
			if connection.WriteJSON(msg) != nil {
				return
			}
		case <-commands.C:
			if cmd := s.debug.take(id, connection); cmd != nil {
				_ = connection.SetWriteDeadline(time.Now().Add(4 * time.Second))
				if connection.WriteJSON(cmd) != nil {
					return
				}
			}
			if preview := s.interactive.previewID(id, connection); preview != lastPreview {
				_ = connection.SetWriteDeadline(time.Now().Add(4 * time.Second))
				if connection.WriteJSON(gin.H{"kind": "preview", "id": preview}) != nil {
					return
				}
				lastPreview = preview
			}
			if capture := s.screens.take(id, connection); capture != "" {
				_ = connection.SetWriteDeadline(time.Now().Add(4 * time.Second))
				if connection.WriteJSON(gin.H{"id": capture, "kind": "screenshot", "payload": gin.H{}}) != nil {
					return
				}
			}
			if snapshot := s.widgets.take(id, connection); snapshot != "" {
				_ = connection.SetWriteDeadline(time.Now().Add(4 * time.Second))
				if connection.WriteJSON(gin.H{"kind": "widgetSnapshot", "id": snapshot}) != nil {
					return
				}
			}
			if snapshot := s.ocr.take(id, connection); snapshot != "" {
				_ = connection.SetWriteDeadline(time.Now().Add(4 * time.Second))
				if connection.WriteJSON(gin.H{"kind": "ocrSnapshot", "id": snapshot}) != nil {
					return
				}
			}
			if err := promoteWaiting(s.db, id); err != nil {
				return
			}
			var pending []Command
			if s.db.Where("device_id = ? AND acknowledged_at IS NULL AND (kind NOT IN ('run','debugRun') OR EXISTS (SELECT 1 FROM runs WHERE runs.id = (commands.payload->>'id') AND runs.device_id = commands.device_id AND runs.status IN ('queued','running')))", id).Order("created_at, id").Limit(64).Find(&pending).Error != nil {
				return
			}
			now := time.Now()
			for key, sent := range lastSent {
				if now.Sub(sent) > 10*time.Second {
					delete(lastSent, key)
				}
			}
			for _, command := range pending {
				if sent, ok := lastSent[command.ID]; ok && now.Sub(sent) < 5*time.Second {
					continue
				}
				command.SentAt = time.Now().UTC()
				lastSent[command.ID] = now
				_ = connection.SetWriteDeadline(time.Now().Add(4 * time.Second))
				if connection.WriteJSON(command) != nil {
					return
				}
			}
		}
	}
}

type eventInput struct {
	RunID   string            `json:"runId"`
	Items   []Item            `json:"items"`
	Outputs map[string]string `json:"outputs,omitempty"`
	Events  []struct {
		Sequence    int       `json:"sequence"`
		Status      string    `json:"status"`
		CurrentItem int       `json:"currentItem"`
		Progress    int       `json:"progress"`
		Message     string    `json:"message"`
		Time        time.Time `json:"time"`
	} `json:"events"`
}

func terminal(status string) bool {
	return status == "done" || status == "failed" || status == "stopped"
}

func (s *server) receiveEvents(c *gin.Context) {
	var input eventInput
	if !bind(c, &input) {
		return
	}
	if len(input.RunID) != 32 || len(input.Events) == 0 || len(input.Events) > 100 {
		fail(c, 400, "运行记录无效")
		return
	}
	for i := range input.Events {
		input.Events[i].Message = redactGlobalSecrets(c.Request.Context(), s.db, input.Events[i].Message)
	}
	device := c.GetString("device")
	last := 0
	var terminalStatus string
	var finalRun Run
	var finalMessage, lastMessage string
	err := s.db.Transaction(func(tx *gorm.DB) error {
		var owner Device
		if err := tx.Clauses(clause.Locking{Strength: "SHARE"}).Select("id").First(&owner, "id = ? AND revoked = false", device).Error; err != nil {
			return err
		}
		var run Run
		err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).First(&run, "id = ?", input.RunID).Error
		if errors.Is(err, gorm.ErrRecordNotFound) && len(input.Items) > 0 && len(input.Items) <= 50 && input.Events[0].Sequence == 1 {
			run = Run{ID: input.RunID, DeviceID: device, Source: "android", Items: encoded(input.Items), Status: "queued"}
			err = tx.Create(&run).Error
		}
		if err != nil {
			return err
		}
		if run.DeviceID != device || run.Status == "waiting" {
			return gorm.ErrRecordNotFound
		}
		var items []Item
		if err := json.Unmarshal(run.Items, &items); err != nil {
			return err
		}
		var cursor struct{ Timeline, Device int }
		if err := tx.Model(&RunEvent{}).Where("run_id = ?", run.ID).Select("COALESCE(MAX(sequence),0) AS timeline, count(*) FILTER (WHERE NOT server_event) AS device").Scan(&cursor).Error; err != nil {
			return err
		}
		last = cursor.Device
		closed := terminal(run.Status)
		changed := false
		for _, event := range input.Events {
			if event.Sequence > 0 && event.Sequence <= last {
				continue
			}
			if event.Sequence != last+1 || (!closed && terminal(run.Status)) || (event.Status != "running" && !terminal(event.Status)) ||
				event.CurrentItem < run.CurrentItem || event.CurrentItem > len(items) || event.Progress < run.Progress || event.Progress > 100 || len(event.Message) > 4000 || strings.TrimSpace(event.Message) == "" {
				return badRequest("运行事件顺序或状态无效")
			}
			if event.Time.IsZero() {
				event.Time = time.Now()
			}
			last = event.Sequence
			cursor.Timeline++
			entry := RunEvent{DeviceID: device, RunID: run.ID, Sequence: cursor.Timeline, Status: event.Status, CurrentItem: event.CurrentItem, Progress: event.Progress, Message: event.Message, CreatedAt: event.Time}
			if err := tx.Create(&entry).Error; err != nil {
				return err
			}
			changed = true
			if closed {
				continue
			}
			if (run.Status != "stopping" && run.Status != "unconfirmed") || terminal(event.Status) {
				run.Status = event.Status
			}
			run.CurrentItem, run.Progress = event.CurrentItem, event.Progress
			lastMessage = event.Message
		}
		if !changed || closed {
			return nil
		}
		updates := map[string]any{"status": run.Status, "current_item": run.CurrentItem, "progress": run.Progress, "updated_at": time.Now()}
		if len(input.Outputs) > 0 {
			cleanOutputs := make(map[string]string, len(input.Outputs))
			count := 0
			for k, v := range input.Outputs {
				k = strings.TrimSpace(k)
				if k == "" || len(k) > 128 || strings.HasPrefix(strings.ToLower(k), "secret.") || strings.HasPrefix(k, "__") {
					continue
				}
				cleanOutputs[k] = shortText(redactGlobalSecrets(c.Request.Context(), s.db, v), 4096)
				count++
				if count >= 100 {
					break
				}
			}
			if len(cleanOutputs) > 0 {
				run.Outputs = encoded(cleanOutputs)
				updates["outputs"] = run.Outputs
			}
		}
		if terminal(run.Status) {
			terminalStatus = run.Status
			finalRun = run
			finalMessage = lastMessage
		}
		return tx.Model(&run).Updates(updates).Error
	})
	if !report(c, err) {
		if terminalStatus != "" {
			s.interactive.cancelRun(input.RunID, terminalStatus == "stopped")
			if finalRun.NotifyReceiverID != "" {
				go s.notifyRunOutcome(finalRun, finalMessage)
			}
			s.notifyOrchestrationRunTerminal(finalRun)
		}
		c.JSON(200, gin.H{"sequence": last})
	}
}

func (s *server) runEvents(c *gin.Context) {
	entries := []RunEvent{}
	after, err := strconv.Atoi(c.DefaultQuery("after", "0"))
	if err != nil || after < 0 {
		fail(c, 400, "无效的日志起点")
		return
	}
	q := s.db.WithContext(c.Request.Context()).Where("run_id = ? AND sequence > ?", c.Param("id"), after).Order("sequence")
	if c.Query("after") != "" {
		q = q.Limit(500)
	}
	if !report(c, q.Find(&entries).Error) {
		c.JSON(200, entries)
	}
}

// Only the publisher serializes cursor allocation. Writers hold per-run locks,
// but a transaction with an earlier stream_id may still commit later.
const eventDeliverySchema = `
ALTER TABLE run_events ADD COLUMN sse_id bigint;
UPDATE run_events SET sse_id=stream_id;
CREATE UNIQUE INDEX run_event_delivery ON run_events(sse_id) WHERE sse_id IS NOT NULL;
CREATE INDEX run_event_pending ON run_events(stream_id) WHERE sse_id IS NULL;
`

func publishEvents(db *gorm.DB) error {
	return db.Transaction(func(tx *gorm.DB) error {
		var acquired bool
		if err := tx.Raw("SELECT pg_try_advisory_xact_lock(760319)").Scan(&acquired).Error; err != nil || !acquired {
			return err
		}
		// Reuse the existing monotonic sequence so pre-upgrade Last-Event-ID
		// cursors remain valid even if the latest events have since been purged.
		return tx.Exec(`WITH pending AS MATERIALIZED (
 SELECT stream_id FROM run_events WHERE sse_id IS NULL ORDER BY stream_id LIMIT 500
 ), numbered AS MATERIALIZED (
 SELECT stream_id, nextval(pg_get_serial_sequence('run_events','stream_id')) AS cursor
 FROM pending ORDER BY stream_id
 )
 UPDATE run_events e SET sse_id=n.cursor FROM numbered n WHERE e.stream_id=n.stream_id`).Error
	})
}

// Drain pending commits even when the dashboard is closed. One publisher per
// process, independent of subscriber count. Other replicas try without waiting.
func (s *server) publishLoop(ctx context.Context) {
	db := s.db.WithContext(ctx)
	timer := time.NewTimer(0)
	defer timer.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-timer.C:
			var pending bool
			err := db.Raw("SELECT EXISTS (SELECT 1 FROM run_events WHERE sse_id IS NULL)").Scan(&pending).Error
			if err == nil && pending {
				err = publishEvents(db)
			}
			if err != nil {
				if ctx.Err() != nil {
					return
				}
				log.Printf("publish run events: %v", err)
				timer.Reset(3 * time.Second)
			} else if pending {
				timer.Reset(100 * time.Millisecond)
			} else {
				timer.Reset(500 * time.Millisecond)
			}
		}
	}
}

func readPublished(db *gorm.DB, cursor int64) ([]RunEvent, error) {
	var entries []RunEvent
	err := db.Raw(`SELECT sse_id AS stream_id,device_id,run_id,sequence,status,current_item,progress,message,created_at,server_event
 FROM run_events WHERE sse_id>? ORDER BY sse_id LIMIT 250`, cursor).Scan(&entries).Error
	return entries, err
}

func (s *server) stream(c *gin.Context) {
	db := s.db.WithContext(c.Request.Context())
	cursor, err := strconv.ParseInt(c.GetHeader("Last-Event-ID"), 10, 64)
	if err != nil || cursor < 0 {
		if report(c, db.Model(&RunEvent{}).Select("COALESCE(MAX(sse_id), 0)").Scan(&cursor).Error) {
			return
		}
	}
	c.Header("Content-Type", "text/event-stream")
	c.Header("Cache-Control", "no-cache")
	c.Header("X-Accel-Buffering", "no")
	fmt.Fprintf(c.Writer, "id: %d\n: begin\n\n", cursor)
	c.Writer.Flush()
	// Only opted-in clients understand named events alongside replayable run events.
	presence := c.Query("presence") == "1"
	var nextPresence time.Time
	var previous string
	timer := time.NewTimer(0)
	defer timer.Stop()
	for {
		select {
		case <-c.Request.Context().Done():
			return
		case <-timer.C:
			entries, err := readPublished(db, cursor)
			if err != nil {
				return
			}
			for _, entry := range entries {
				if _, err := fmt.Fprintf(c.Writer, "id: %d\ndata: %s\n\n", entry.StreamID, encoded(entry)); err != nil {
					return
				}
				cursor = entry.StreamID
			}
			if presence && !time.Now().Before(nextPresence) {
				nextPresence = time.Now().Add(5 * time.Second)
				rows := []struct {
					ID       string    `json:"id"`
					LastSeen time.Time `json:"lastSeen"`
				}{}
				if db.Model(&Device{}).Select("id", "last_seen").Where("revoked = false").Order("id").Find(&rows).Error != nil {
					return
				}
				payload := string(encoded(rows))
				if payload != previous {
					if _, err := fmt.Fprintf(c.Writer, "event: presence\ndata: %s\n\n", payload); err != nil {
						return
					}
					previous = payload
				}
			}
			if _, err := fmt.Fprint(c.Writer, ": heartbeat\n\n"); err != nil {
				return
			}
			c.Writer.Flush()
			if len(entries) == 250 {
				timer.Reset(50 * time.Millisecond)
			} else {
				timer.Reset(time.Second)
			}
		}
	}
}

// A heartbeat may be stale. Only an explicit, run-scoped acknowledgement
// after the device fenced the old command can release a reservation.
func (s *server) requestIdleCheck(device string) error {
	return s.db.Transaction(func(tx *gorm.DB) error {
		var runs []Run
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("device_id=? AND status='unconfirmed'", device).Find(&runs).Error; err != nil {
			return err
		}
		for _, r := range runs {
			if _, err := queueIdleCheck(tx, r, false); err != nil {
				return err
			}
		}
		return nil
	})
}

// Caller holds the run row lock. A plain stop acknowledgement cannot prove
// engine idleness, so an outstanding stop must never suppress a verification.
func queueIdleCheck(tx *gorm.DB, r Run, manual bool) (string, error) {
	q := tx.Where("device_id=? AND kind='stop' AND payload->>'runId'=? AND payload->>'verifyIdle'='true'", r.DeviceID, r.ID)
	if manual {
		q = q.Where("acknowledged_at IS NULL")
	} else {
		q = q.Where("acknowledged_at IS NULL OR created_at>?", time.Now().Add(-25*time.Second))
	}
	var prior Command
	if err := q.Order("created_at DESC").Limit(1).Find(&prior).Error; err != nil {
		return "", err
	}
	if prior.ID != "" {
		return prior.ID, nil
	}
	cmd := Command{ID: randomID(), DeviceID: r.DeviceID, Kind: "stop", Payload: encoded(gin.H{"runId": r.ID, "verifyIdle": true})}
	err := tx.Create(&cmd).Error
	return cmd.ID, err
}

func (s *server) confirmIdle(device, command string, displayPending bool) error {
	return s.db.Transaction(func(tx *gorm.DB) error {
		var cmd Command
		if err := tx.Where("id=? AND device_id=? AND kind='stop' AND acknowledged_at IS NULL", command, device).Limit(1).Find(&cmd).Error; err != nil {
			return err
		}
		var p struct {
			RunID      string
			VerifyIdle bool
		}
		if json.Unmarshal(cmd.Payload, &p) != nil || !p.VerifyIdle || p.RunID == "" {
			return nil
		}
		var r Run
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("id=? AND device_id=? AND status='unconfirmed'", p.RunID, device).Limit(1).Find(&r).Error; err != nil {
			return err
		}
		if r.ID == "" {
			return nil
		}
		var last int
		if err := tx.Model(&RunEvent{}).Where("run_id=?", r.ID).Select("COALESCE(MAX(sequence),0)").Scan(&last).Error; err != nil {
			return err
		}
		now := time.Now()
		message := "设备已确认执行引擎空闲，自动解除占用"
		if displayPending {
			message += "；显示设置尚未恢复，下次执行前将重试"
		}
		if err := tx.Create(&RunEvent{ServerEvent: true, DeviceID: device, RunID: r.ID, Sequence: last + 1, Status: "stopped", CurrentItem: r.CurrentItem, Progress: r.Progress, Message: message, CreatedAt: now}).Error; err != nil {
			return err
		}
		return tx.Model(&r).Updates(map[string]any{"status": "stopped", "updated_at": now}).Error
	})
}
