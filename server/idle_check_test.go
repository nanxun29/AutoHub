package main

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/gorilla/websocket"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
)

func TestIdleVerificationAfterLostStop(t *testing.T) {
	dsn := os.Getenv("AUTOHUB_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("requires disposable PostgreSQL")
	}
	db, err := gorm.Open(postgres.Open(dsn))
	if err != nil {
		t.Fatal(err)
	}
	if err = migrate(db); err != nil {
		t.Fatal(err)
	}
	d, id := randomID(), randomID()
	if err = db.Exec("INSERT INTO devices(id,name,token_hash) VALUES(?,?,?)", d, "test", d).Error; err != nil {
		t.Fatal(err)
	}
	defer db.Exec("DELETE FROM devices WHERE id=?", d)
	defer db.Exec("DELETE FROM runs WHERE id=?", id)
	defer db.Exec("DELETE FROM run_events WHERE run_id=?", id)
	defer db.Exec("DELETE FROM commands WHERE device_id=?", d)
	if err = db.Exec("INSERT INTO runs(id,device_id,source,items,status,progress,updated_at) VALUES(?,?,'ai','[]','unconfirmed',25,now()-interval '2 days')", id, d).Error; err != nil {
		t.Fatal(err)
	}
	old := Command{ID: randomID(), DeviceID: d, Kind: "stop", Payload: encoded(gin.H{"runId": id})}
	if err = db.Create(&old).Error; err != nil {
		t.Fatal(err)
	}
	s := &server{db: db}
	h := gin.New()
	h.GET("/ws", func(c *gin.Context) { c.Set("device", d); s.socket(c) })
	host := httptest.NewServer(h)
	defer host.Close()
	ws, _, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(host.URL, "http")+"/ws", nil)
	if err != nil {
		t.Fatal(err)
	}
	defer ws.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	deadline, _ := ctx.Deadline()
	ws.SetReadDeadline(deadline)
	if err = ws.WriteJSON(deviceMessage{Kind: "health", Health: &deviceHealth{Controller: "Root", CanVerifyIdle: true}}); err != nil {
		t.Fatal(err)
	}
	readCheck := func() string {
		t.Helper()
		for {
			var cmd Command
			if err := ws.ReadJSON(&cmd); err != nil {
				t.Fatal(err)
			}
			if cmd.ID == old.ID {
				continue
			}
			var payload struct {
				RunID      string
				VerifyIdle bool
			}
			if json.Unmarshal(cmd.Payload, &payload) != nil || cmd.Kind != "stop" || !payload.VerifyIdle || payload.RunID != id {
				t.Fatal(cmd)
			}
			return cmd.ID
		}
	}
	first := readCheck()
	if err = ws.WriteJSON(deviceMessage{Kind: "ack", ID: first, Result: "failed", Detail: "引擎忙"}); err != nil {
		t.Fatal(err)
	}
	for {
		var n int64
		if err = db.WithContext(ctx).Model(&Command{}).Where("id=? AND acknowledged_at IS NOT NULL", first).Count(&n).Error; err != nil {
			t.Fatal(err)
		}
		if n == 1 {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if err = s.ensureDeviceIdle(ctx, d); err == nil {
		t.Fatal("failed confirmation released device")
	}
	done := make(chan aiToolOutput, 1)
	go func() { done <- s.runtimeDiagnostic(ctx, d, aiToolCall{Tool: "recover_device", RunID: id}, true) }()
	second := readCheck()
	if first == second {
		t.Fatal("replayed cached failure")
	}
	if err = ws.WriteJSON(deviceMessage{Kind: "ack", ID: second, Result: "success", Detail: "idle_verified", DisplayPending: true}); err != nil {
		t.Fatal(err)
	}
	result := <-done
	if !result.OK || !strings.Contains(result.TextForLLM, `"released":true`) {
		t.Fatal(result)
	}
	if err = s.ensureDeviceIdle(ctx, d); err != nil {
		t.Fatal(err)
	}
	var event RunEvent
	if err = db.First(&event, "run_id=?", id).Error; err != nil || event.Progress != 25 || event.Status != "stopped" || !strings.Contains(event.Message, "显示设置尚未恢复") {
		t.Fatal(event, err)
	}
}
