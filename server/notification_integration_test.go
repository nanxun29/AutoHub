package main

import (
	"bytes"
	"crypto/ed25519"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
)

func TestNotificationSocketReplayAndCallback(t *testing.T) {
	dsn := os.Getenv("AUTOHUB_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("set AUTOHUB_TEST_DATABASE_URL to a disposable PostgreSQL database")
	}
	db, err := gorm.Open(postgres.Open(dsn), &gorm.Config{TranslateError: true})
	if err != nil {
		t.Fatal(err)
	}
	if err = migrate(db); err != nil {
		t.Fatal(err)
	}
	_, key, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	app := &server{db: db, key: key, admin: randomID()}
	host := httptest.NewServer(app.routes(""))
	defer host.Close()
	admin := app.sessionToken()
	client := &http.Client{Timeout: 4 * time.Second}
	call := func(method, path string, payload any, token string, asAdmin bool, want int) []byte {
		t.Helper()
		var data []byte
		if payload != nil {
			data = encoded(payload)
		}
		r, e := http.NewRequest(method, host.URL+"/api/v1"+path, bytes.NewReader(data))
		if e != nil {
			t.Fatal(e)
		}
		r.Header.Set("Content-Type", "application/json")
		if token != "" {
			r.Header.Set("Authorization", "Bearer "+token)
		}
		if asAdmin {
			r.AddCookie(&http.Cookie{Name: "autohub_session", Value: admin})
		}
		resp, e := client.Do(r)
		if e != nil {
			t.Fatal(e)
		}
		defer resp.Body.Close()
		body, e := io.ReadAll(resp.Body)
		if e != nil || resp.StatusCode != want {
			t.Fatalf("%s %s = %d %s %v, want %d", method, path, resp.StatusCode, body, e, want)
		}
		return body
	}
	token := randomID() + randomID()
	device := Device{ID: randomID(), Name: "Interactive test", TokenHash: digest(token), LastSeen: time.Now(), Installed: encoded(map[string]string{})}
	if e := db.Create(&device).Error; e != nil {
		t.Fatal(e)
	}
	run := Run{ID: randomID(), DeviceID: device.ID, Source: "android", Status: "running", Items: encoded([]Item{})}
	if e := db.Create(&run).Error; e != nil {
		t.Fatal(e)
	}
	wsHost := "ws" + strings.TrimPrefix(host.URL, "http") + "/api/v1"
	deviceWS, _, err := websocket.DefaultDialer.Dial(wsHost+"/device/socket", http.Header{"Authorization": {"Bearer " + token}, interactiveHeader: {interactiveVersion}})
	if err != nil {
		t.Fatal(err)
	}
	defer deviceWS.Close()
	// The device WebSocket is upgraded before the authenticated capability is registered.
	for deadline := time.Now().Add(2 * time.Second); !app.interactive.supports(device.ID); time.Sleep(10 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("device capability unavailable")
		}
	}
	var created struct {
		Receiver receiverView
		Secret   string
	}
	parsed := json.Unmarshal(call("POST", "/notifications", map[string]string{"name": "test-" + randomID(), "transport": "websocket"}, "", true, 200), &created)
	if parsed != nil || len(created.Secret) != 64 {
		t.Fatalf("invalid receiver result: %v", parsed)
	}
	if bytes.Contains(call("GET", "/notifications", nil, "", true, 200), []byte(created.Secret)) {
		t.Fatal("receiver list leaked credential")
	}
	t.Cleanup(func() { _ = db.Delete(&notificationReceiver{}, "id = ?", created.Receiver.ID).Error })
	id := randomID()
	call("POST", "/device/interventions", map[string]any{"id": id, "runId": run.ID, "receiverId": created.Receiver.ID, "mode": "manual", "seconds": 60, "prompt": "请扫码", "image": workflowPNG(t)}, token, false, 201)
	path := "/notifications/" + created.Receiver.ID + "/socket"
	if conn, resp, e := websocket.DefaultDialer.Dial(wsHost+path, http.Header{"Authorization": {"Bearer " + strings.Repeat("0", 64)}}); e == nil || resp == nil || resp.StatusCode != 401 {
		if conn != nil {
			conn.Close()
		}
		t.Fatal("receiver accepted an incorrect credential")
	} else {
		resp.Body.Close()
	}
	receive := func() notificationEvent {
		t.Helper()
		conn, _, e := websocket.DefaultDialer.Dial(wsHost+path, http.Header{"Authorization": {"Bearer " + created.Secret}})
		if e != nil {
			t.Fatal(e)
		}
		defer conn.Close()
		var event notificationEvent
		_ = conn.SetReadDeadline(time.Now().Add(3 * time.Second))
		e = conn.ReadJSON(&event)
		if e != nil || event.ID != id || event.Type != "qr.available" || !bytes.Equal(event.Image, workflowPNG(t)) || event.Token == "" {
			t.Fatalf("notification failed validation: %v", e)
		}
		return event
	}
	first, replay := receive(), receive()
	if first.ID != replay.ID || first.Token != replay.Token || first.Callback != replay.Callback {
		t.Fatal("reconnect did not replay the same pending event")
	}
	callback := strings.TrimPrefix(first.Callback, "/api/v1")
	call("POST", callback, map[string]string{"action": "continue"}, first.Token, false, 202)
	call("POST", callback, map[string]string{"action": "continue"}, first.Token, false, 409)
	var action interactiveAction
	_ = json.Unmarshal(call("GET", "/device/interventions/"+id, nil, token, false, 200), &action)
	if action.Kind != "continue" || action.ID == "" {
		t.Fatal("device did not receive the confirmation")
	}
	call("PUT", "/device/interventions/"+id, map[string]any{"actionId": action.ID, "ok": true}, token, false, 204)
	call("PUT", "/device/interventions/"+id, map[string]any{"actionId": action.ID, "ok": true}, token, false, 204)
	call("GET", "/interventions/"+id+"/image", nil, "", true, 404)
	second := randomID()
	call("POST", "/device/interventions", map[string]any{"id": second, "runId": run.ID, "mode": "code", "seconds": 60}, token, false, 201)
	call("POST", "/runs/"+run.ID+"/stop", nil, "", true, 202)
	call("POST", "/interventions/"+second+"/resolve", map[string]string{"action": "code", "code": "abc"}, "", true, 410)
	call("GET", "/device/interventions/"+second, nil, token, false, 410)
}

// Opt in with a private address assigned to the test host. The production HTTP
// dialer intentionally refuses loopback and public cleartext destinations.
func TestWebhookSignsAndRetriesPrivateReceiver(t *testing.T) {
	ip := os.Getenv("AUTOHUB_TEST_WEBHOOK_IP")
	if ip == "" {
		t.Skip("set AUTOHUB_TEST_WEBHOOK_IP to an assigned private IP")
	}
	listener, e := net.Listen("tcp", net.JoinHostPort(ip, "0"))
	if e != nil {
		t.Fatal(e)
	}
	upstream := httptest.NewUnstartedServer(nil)
	_ = upstream.Listener.Close()
	upstream.Listener = listener
	t.Setenv("AUTOHUB_WEBHOOK_LAN_ALLOW", listener.Addr().String())
	_, key, e := ed25519.GenerateKey(nil)
	if e != nil {
		t.Fatal(e)
	}
	app := &server{key: key}
	r := notificationReceiver{ID: randomID(), Transport: "webhook", Credential: randomID() + randomID(), URL: "http://" + listener.Addr().String()}
	id := randomID()
	app.interactive.waiting = map[string]*intervention{id: {interventionView: interventionView{ID: id, RunID: randomID(), Mode: "manual", State: "pending", Delivery: "queued", Expires: time.Now().Add(time.Minute)}, device: randomID(), receiver: r.ID, token: randomID() + randomID()}}
	shared, _ := hex.DecodeString(app.hmacCredential(r))
	var attempts atomic.Int32
	upstream.Config.Handler = http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		body, err := io.ReadAll(req.Body)
		stamp := req.Header.Get("X-AutoHub-Timestamp")
		stampValue, stampErr := strconv.ParseInt(stamp, 10, 64)
		h := hmac.New(sha256.New, shared)
		h.Write([]byte(stamp + "\n"))
		h.Write(body)
		sig := "sha256=" + hex.EncodeToString(h.Sum(nil))
		var event notificationEvent
		if err != nil || stampErr != nil || time.Since(time.Unix(stampValue, 0)) > 10*time.Second || req.Method != "POST" || req.Header.Get("X-AutoHub-Signature") != sig || json.Unmarshal(body, &event) != nil || event.ID != id || event.Token == "" {
			t.Error("unexpected webhook method, timestamp, signature or event")
			w.WriteHeader(400)
			return
		}
		if attempts.Add(1) == 1 {
			w.WriteHeader(503)
			return
		}
		w.WriteHeader(204)
	})
	upstream.Start()
	defer upstream.Close()
	app.deliverWebhook(r, id)
	if attempts.Load() != 2 || app.interactive.waiting[id].Delivery != "sent" {
		t.Fatalf("retries=%d, delivery=%s", attempts.Load(), app.interactive.waiting[id].Delivery)
	}
}
