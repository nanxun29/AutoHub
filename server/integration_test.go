package main

import (
	"archive/zip"
	"bufio"
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
)

var fixtureManifest = Manifest{ID: "fixture", Name: "Fixture", Version: "1.0.0", Tasks: []Action{{ID: "first", Name: "First", Entry: "One"}, {ID: "second", Name: "Second", Entry: "Two"}}}

func fixtureArchive(t *testing.T, extra string) []byte {
	t.Helper()
	var buf bytes.Buffer
	writer := zip.NewWriter(&buf)
	files := map[string][]byte{"plugin.json": encoded(fixtureManifest), "pipeline/task.json": []byte(`{"One":{},"Two":{}}`)}
	if extra != "" {
		files[extra] = []byte(`{}`)
	}
	for name, content := range files {
		file, err := writer.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := file.Write(content); err != nil {
			t.Fatal(err)
		}
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestPluginArchive(t *testing.T) {
	if manifest, err := validateArchive(fixtureArchive(t, "")); err != nil || len(manifest.Tasks) != 2 {
		t.Fatalf("manifest=%+v, error=%v", manifest, err)
	}
	for _, path := range []string{"../outside.json", "pipeline/../outside.json", "pipeline/TOOL.exe", `C:\unsafe`} {
		if _, err := validateArchive(fixtureArchive(t, path)); err == nil {
			t.Fatalf("accepted %q", path)
		}
	}
	if !versionLess("1.9.8", "1.10.0") || versionLess("2.0.0", "1.99.0") || versionLess("2.0.0", "2.0.0") {
		t.Fatal("invalid version ordering")
	}
}

func TestRealDatabaseAndDeviceProtocol(t *testing.T) {
	dsn := os.Getenv("AUTOHUB_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("set AUTOHUB_TEST_DATABASE_URL to a disposable PostgreSQL database")
	}
	db, err := gorm.Open(postgres.Open(dsn), &gorm.Config{TranslateError: true})
	if err != nil {
		t.Fatal(err)
	}
	if err := migrate(db); err != nil {
		t.Fatal(err)
	}
	pub, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	app := &server{db: db, key: key, admin: randomID()}
	fixtureZip := makeMfwTestZip(t, 0)
	app.upstreamDownload = func(context.Context, string, string, string) ([]byte, string, error) { return fixtureZip, "main", nil }
	go app.publishLoop(t.Context())
	host := httptest.NewServer(app.routes(""))
	t.Cleanup(host.Close)
	jar, err := cookiejar.New(nil)
	if err != nil {
		t.Fatal(err)
	}
	client := &http.Client{Jar: jar, Timeout: 10 * time.Second}
	request := func(method, path string, payload any, token string, expect int) []byte {
		t.Helper()
		var body io.Reader
		if payload != nil {
			if raw, ok := payload.([]byte); ok {
				body = bytes.NewReader(raw)
			} else {
				body = bytes.NewReader(encoded(payload))
			}
		}
		req, err := http.NewRequest(method, host.URL+"/api/v1"+path, body)
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Content-Type", "application/json")
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		resp, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		data, err := io.ReadAll(resp.Body)
		if err != nil || resp.StatusCode != expect {
			t.Fatalf("%s %s: %d %s (error=%v), want %d", method, path, resp.StatusCode, data, err, expect)
		}
		return data
	}
	request("GET", "/workspace", nil, "", 401)
	request("POST", "/session", map[string]string{"token": app.admin}, "", 204)
	var pairing struct{ Code string }
	_ = json.Unmarshal(request("POST", "/pairing-codes", nil, "", 201), &pairing)
	if !pairingCodePattern.MatchString(pairing.Code) {
		t.Fatalf("wanted a six-digit pairing code, got %q", pairing.Code)
	}
	input := map[string]string{"code": pairing.Code, "name": "Transport integration"}
	var auth struct{ DeviceID, Token string }
	_ = json.Unmarshal(request("POST", "/pair", input, "", 201), &auth)
	request("POST", "/pair", input, "", 400)
	t.Run("retention settings and cleanup", func(t *testing.T) {
		var state struct{ Policy retentionPolicy }
		if err := json.Unmarshal(request("GET", "/settings/retention", nil, "", 200), &state); err != nil || state.Policy.Revision == 0 {
			t.Fatal(err)
		}
		policy := state.Policy
		policy.RunDays = -1
		request("PUT", "/settings/retention", policy, "", 400)
		policy.RunDays = 30
		request("POST", "/settings/retention/preview", policy, "", 200)
		request("PUT", "/settings/retention", policy, "", 200)
		request("PUT", "/settings/retention", policy, "", 409)
		tx := db.Begin()
		defer tx.Rollback()
		now := time.Now()
		for _, status := range []string{"unconfirmed", "waiting", "failed", "done"} {
			age := now.AddDate(0, 0, -40)
			if status == "done" {
				age = now
			}
			row := Run{ID: randomID(), DeviceID: auth.DeviceID, Source: "android", Status: status, Items: JSON("[]"), CreatedAt: age, UpdatedAt: age}
			if err := tx.Create(&row).Error; err != nil {
				t.Fatal(err)
			}
		}
		if err := pruneBatch(tx, now); err != nil {
			t.Fatal(err)
		}
		var statuses []string
		if err := tx.Model(&Run{}).Where("device_id=?", auth.DeviceID).Order("status").Pluck("status", &statuses).Error; err != nil || len(statuses) != 3 || statuses[0] != "done" || statuses[1] != "unconfirmed" || statuses[2] != "waiting" {
			t.Fatalf("unexpected retained runs %v %v", statuses, err)
		}
	})
	testWorkflowAPI(t, request, host.URL, auth.Token, pub, app)
	t.Run("collect orphan history without deleting shared assets", func(t *testing.T) {
		tx := db.Begin()
		defer tx.Rollback()
		if err := tx.Exec("INSERT INTO workflow_blobs(digest,content) VALUES(sha256('unused'::bytea),'unused'::bytea)").Error; err != nil {
			t.Fatal(err)
		}
		if err := collectHistoryBlobs(tx); err != nil {
			t.Fatal(err)
		}
		var count int64
		if err := tx.Raw("SELECT count(*) FROM workflow_blobs WHERE digest=sha256('unused'::bytea)").Scan(&count).Error; err != nil || count != 0 {
			t.Fatalf("orphan count=%d err=%v", count, err)
		}
	})
	testWorkflowModelAPI(t, request)
	manifest := fixtureManifest
	manifest.ID = "fixture-" + randomID()
	var archive bytes.Buffer
	zipper := zip.NewWriter(&archive)
	manifestFile, _ := zipper.Create("plugin.json")
	_, _ = manifestFile.Write(encoded(manifest))
	resource, _ := zipper.Create("pipeline/sample.json")
	_, _ = resource.Write([]byte(`{"One":{},"Two":{}}`))
	if err := zipper.Close(); err != nil {
		t.Fatal(err)
	}
	request("POST", "/plugins/inspect?pluginId=other-plugin", archive.Bytes(), "", 400)
	var preview Manifest
	if err := json.Unmarshal(request("POST", "/plugins/inspect", archive.Bytes(), "", 200), &preview); err != nil || preview.ID != manifest.ID || len(preview.Tasks) != 2 {
		t.Fatalf("archive preview=%+v, error=%v", preview, err)
	}
	var created int64
	if err := db.Model(&Plugin{}).Where("id = ?", manifest.ID).Count(&created).Error; err != nil || created != 0 {
		t.Fatalf("inspection changed stored plugins: count=%d, error=%v", created, err)
	}
	var version Version
	_ = json.Unmarshal(request("POST", "/plugins/import", archive.Bytes(), "", 201), &version)
	request("POST", "/plugins/import", archive.Bytes(), "", 400)
	signature, _ := base64.StdEncoding.DecodeString(version.Signature)
	if !ed25519.Verify(pub, request("GET", "/device/plugins/"+manifest.ID+"/1.0.0", nil, auth.Token, 200), signature) {
		t.Fatal("invalid retrieved package signature")
	}
	socket, _, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(host.URL, "http")+"/api/v1/device/socket", http.Header{
		"Authorization": {"Bearer " + auth.Token}, coordinateCapabilityHeader: {coordinateCapability}, "X-AutoHub-Version": {"0.2.8"}, "X-AutoHub-Debug": {"1"}, "X-AutoHub-Uninstall": {"1"},
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = socket.Close() })
	if err := socket.WriteJSON(deviceMessage{Kind: "inventory", Installed: map[string]string{manifest.ID: "1.0.0"}}); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(5 * time.Second)
	for {
		var device Device
		if db.First(&device, "id = ?", auth.DeviceID).Error == nil && strings.Contains(string(device.Installed), manifest.ID) {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("inventory did not arrive")
		}
		time.Sleep(20 * time.Millisecond)
	}
	screenshotEndpoint := "/devices/" + auth.DeviceID + "/screenshots"
	var shot struct{ ID string }
	if err := json.Unmarshal(request("POST", screenshotEndpoint, nil, "", 202), &shot); err != nil {
		t.Fatal(err)
	}
	socket.SetReadDeadline(time.Now().Add(5 * time.Second))
	var capture deviceMessage
	if err := socket.ReadJSON(&capture); err != nil || capture.Kind != "screenshot" || capture.ID != shot.ID {
		t.Fatalf("screenshot command: %+v (%v)", capture, err)
	}
	socket.SetReadDeadline(time.Time{})
	png := workflowPNG(t)
	upload, err := http.NewRequest("PUT", host.URL+"/api/v1/device/screenshots/"+shot.ID, bytes.NewReader(png))
	if err != nil {
		t.Fatal(err)
	}
	upload.Header.Set("Authorization", "Bearer "+auth.Token)
	upload.Header.Set("Content-Type", "image/png")
	response, err := http.DefaultClient.Do(upload)
	if err != nil {
		t.Fatal(err)
	}
	response.Body.Close()
	if response.StatusCode != 204 {
		t.Fatalf("screenshot upload: %d", response.StatusCode)
	}
	if status := httptestRequest(t, host.URL+"/api/v1/screenshots/"+shot.ID+"/image", "GET", auth.Token); status != 401 {
		t.Fatalf("device credential could read screenshot: %d", status)
	}
	if data := request("GET", "/screenshots/"+shot.ID+"/image", nil, "", 200); !bytes.Equal(data, png) {
		t.Fatal("screenshot did not match the device PNG")
	}
	endpoint := "/devices/" + auth.DeviceID + "/plugins"
	request("GET", endpoint, nil, "", 200)
	request("DELETE", "/plugins/"+manifest.ID, nil, "", 409)
	request("DELETE", endpoint+"/"+manifest.ID, nil, "", 202)
	var remove Command
	_ = socket.SetReadDeadline(time.Now().Add(5 * time.Second))
	if err := socket.ReadJSON(&remove); err != nil || remove.Kind != "uninstall" {
		t.Fatalf("uninstall: %v %+v", err, remove)
	}
	if err := socket.WriteJSON(deviceMessage{Kind: "ack", ID: remove.ID}); err != nil {
		t.Fatal(err)
	}
	_ = socket.SetReadDeadline(time.Time{})
	var order []string
	for _, action := range manifest.Tasks {
		var task Task
		data := request("POST", "/tasks", map[string]any{"deviceId": auth.DeviceID, "pluginId": manifest.ID, "actionId": action.ID, "name": action.Name, "configuration": map[string]int{"count": 1}}, "", 200)
		if err := json.Unmarshal(data, &task); err != nil {
			t.Fatal(err)
		}
		order = append(order, task.ID)
	}
	request("DELETE", endpoint+"/"+manifest.ID, nil, "", 409)
	var run struct {
		ID    string
		Items []Item
	}
	runBody := map[string]any{"deviceId": auth.DeviceID, "taskIds": []string{order[1], order[0]}}
	if err := json.Unmarshal(request("POST", "/runs", runBody, "", 202), &run); err != nil {
		t.Fatal(err)
	}
	if len(run.Items) != 2 || run.Items[0].TaskID != order[0] {
		t.Fatal("batch order does not follow task list")
	}
	request("POST", "/runs", runBody, "", 409)
	if err := socket.WriteJSON(deviceMessage{Kind: "health", Health: &deviceHealth{Battery: 82, Charging: true, Controller: "Shizuku", Authorization: "GRANTED"}}); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 50; i++ {
		var current Device
		if err := db.First(&current, "id=?", auth.DeviceID).Error; err != nil {
			t.Fatal(err)
		}
		if current.Health != nil && current.Capabilities != nil && strings.Contains(string(*current.Health), "82") {
			break
		}
		if i == 49 {
			t.Fatal("missing device health")
		}
		time.Sleep(20 * time.Millisecond)
	}
	request("POST", "/devices/"+auth.DeviceID+"/self-update", map[string]string{"url": "https://example.org/app.apk"}, "", 409)
	var upgrade struct{ State, Version string }
	if err := json.Unmarshal(request("GET", "/devices/"+auth.DeviceID+"/self-update", nil, "", 200), &upgrade); err != nil || upgrade.State != "idle" || upgrade.Version != "0.2.8" {
		t.Fatalf("unexpected version report %+v %v", upgrade, err)
	}
	var waiter Run
	if err := json.Unmarshal(request("POST", "/runs", map[string]any{"deviceId": auth.DeviceID, "taskIds": order, "enqueue": true}, "", 202), &waiter); err != nil || waiter.Status != "waiting" {
		t.Fatalf("waiting: %s %v", waiter.Status, err)
	}
	request("POST", "/runs/"+waiter.ID+"/stop", nil, "", 202)
	if err := db.First(&waiter, "id=?", waiter.ID).Error; err != nil || waiter.Status != "stopped" {
		t.Fatal("waiter not cancelled", err)
	}
	var waiterCommands int64
	if err := db.Model(&Command{}).Where("id=? OR payload->>'runId'=?", waiter.ID, waiter.ID).Count(&waiterCommands).Error; err != nil || waiterCommands != 0 {
		t.Fatal("cancellation sent device command", err)
	}
	_ = socket.SetReadDeadline(time.Now().Add(5 * time.Second))
	var command Command
	if err := socket.ReadJSON(&command); err != nil || command.ID != run.ID || command.Kind != "run" {
		t.Fatalf("command=%+v, error=%v", command, err)
	}
	var retired struct{ IDs []string }
	missing := randomID()
	if err := json.Unmarshal(request("POST", "/device/commands/retired", map[string]any{"ids": []string{command.ID, missing}}, auth.Token, 200), &retired); err != nil || len(retired.IDs) != 1 || retired.IDs[0] != missing {
		t.Fatalf("pending command forgotten: %+v %v", retired, err)
	}
	request("POST", "/device/commands/retired", map[string]any{"ids": []string{"invalid"}}, auth.Token, 400)
	if err := socket.WriteJSON(deviceMessage{Kind: "ack", ID: command.ID}); err != nil {
		t.Fatal(err)
	}
	request("DELETE", "/tasks/"+order[0], nil, "", 204)
	t.Run("device presence on opted-in event stream", func(t *testing.T) {
		resp, err := client.Get(host.URL + "/api/v1/events?presence=1")
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		scan := bufio.NewScanner(resp.Body)
		for scan.Scan() {
			if scan.Text() != "event: presence" {
				continue
			}
			if !scan.Scan() {
				t.Fatal("missing presence data")
			}
			var rows []map[string]string
			if err := json.Unmarshal([]byte(strings.TrimPrefix(scan.Text(), "data: ")), &rows); err != nil {
				t.Fatal(err)
			}
			for _, row := range rows {
				if row["id"] == auth.DeviceID && len(row) == 2 && row["lastSeen"] != "" {
					return
				}
			}
			t.Fatal("expected paired device and last seen only")
		}
		t.Fatalf("missing presence event: %v", scan.Err())
	})
	stream, err := client.Get(host.URL + "/api/v1/events")
	if err != nil {
		t.Fatal(err)
	}
	defer stream.Body.Close()
	if stream.StatusCode != http.StatusOK || !strings.HasPrefix(stream.Header.Get("Content-Type"), "text/event-stream") {
		t.Fatalf("SSE unavailable: %d", stream.StatusCode)
	}
	events := map[string]any{"runId": run.ID, "events": []map[string]any{
		{"sequence": 1, "status": "running", "currentItem": 1, "progress": 20, "message": "First running"},
		{"sequence": 2, "status": "done", "currentItem": 2, "progress": 100, "message": "Done"},
	}}
	request("POST", "/device/events", events, auth.Token, 200)
	request("POST", "/device/events", events, auth.Token, 200)
	scanner := bufio.NewScanner(stream.Body)
	var live []RunEvent
	for scanner.Scan() {
		if item, found := strings.CutPrefix(scanner.Text(), "data: "); found {
			var event RunEvent
			if err := json.Unmarshal([]byte(item), &event); err != nil {
				t.Fatal(err)
			}
			if event.RunID == run.ID {
				live = append(live, event)
			}
			if len(live) == 2 {
				break
			}
		}
	}
	if len(live) != 2 || live[0].Status != "running" || live[1].Status != "done" {
		t.Fatalf("unexpected live events: %+v (%v)", live, scanner.Err())
	}
	t.Run("reconnect resumes after the last delivered event", func(t *testing.T) {
		req, err := http.NewRequest(http.MethodGet, host.URL+"/api/v1/events", nil)
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Last-Event-ID", strconv.FormatInt(live[0].StreamID, 10))
		res, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		replay := bufio.NewScanner(res.Body)
		for replay.Scan() {
			if raw, ok := strings.CutPrefix(replay.Text(), "data: "); ok {
				var ev RunEvent
				if json.Unmarshal([]byte(raw), &ev) != nil || ev.StreamID != live[1].StreamID || ev.RunID != run.ID || ev.Sequence != 2 {
					t.Fatalf("unexpected replay %s", raw)
				}
				return
			}
		}
		t.Fatal("no event on reconnect")
	})
	var history []RunEvent
	if err := json.Unmarshal(request("GET", "/runs/"+run.ID+"/events", nil, "", 200), &history); err != nil || len(history) != 2 || history[1].Status != "done" {
		t.Fatalf("history=%+v, error=%v", history, err)
	}
	debugRequest := map[string]any{"deviceId": auth.DeviceID, "taskIds": []string{order[1]}, "debug": true, "node": "Two", "breakpoints": map[string][]string{"Two": {"动作前"}}}
	var debugRun Run
	if err := json.Unmarshal(request("POST", "/runs", debugRequest, "", 202), &debugRun); err != nil {
		t.Fatal(err)
	}
	_ = socket.SetReadDeadline(time.Now().Add(6 * time.Second))
	var debugStart Command
	if err := socket.ReadJSON(&debugStart); err != nil || debugStart.Kind != "debugRun" || debugStart.ID != debugRun.ID {
		t.Fatalf("wrong debug start: %v %+v", err, debugStart)
	}
	var payload struct {
		ID          string
		Node        string
		Breakpoints map[string][]string
	}
	if err := json.Unmarshal(debugStart.Payload, &payload); err != nil || payload.ID != debugRun.ID || payload.Node != "Two" || len(payload.Breakpoints["Two"]) != 1 {
		t.Fatalf("bad debug payload: %+v", payload)
	}
	if err := socket.WriteJSON(deviceMessage{Kind: "ack", ID: debugStart.ID}); err != nil {
		t.Fatal(err)
	}
	state := debugState{Run: debugRun.ID, Token: "first", Stage: "动作前 · Two", Paused: true}
	if err := socket.WriteJSON(deviceMessage{Kind: "debugState", Debug: &state}); err != nil {
		t.Fatal(err)
	}
	path := "/runs/" + debugRun.ID + "/debug"
	for i := 0; i < 50; i++ {
		var got debugState
		if err := json.Unmarshal(request("GET", path, nil, "", 200), &got); err != nil {
			t.Fatal(err)
		}
		if got == state {
			break
		}
		if i == 49 {
			t.Fatal("no debug pause reported")
		}
		time.Sleep(20 * time.Millisecond)
	}
	request("POST", path, map[string]string{"action": "step", "token": "old"}, "", 409)
	request("POST", path, map[string]string{"action": "step", "token": "first"}, "", 204)
	var control debugCommand
	if err := socket.ReadJSON(&control); err != nil || control.Kind != "debugControl" || control.Action != "step" || control.Run != debugRun.ID || control.Token != "first" {
		t.Fatalf("bad debug delivery: %v %+v", err, control)
	}

	t.Run("atomic schedule dispatch", func(t *testing.T) {
		tx := db.Begin()
		defer tx.Rollback()
		due := time.Now().Add(-time.Minute).Truncate(time.Second)
		sched := Schedule{ID: randomID(), Name: randomID(), Enabled: true, NextRunAt: &due, TimeOfDay: "09:00", Weekdays: encoded([]int{0, 1, 2, 3, 4, 5, 6}), Count: 1, DeviceIDs: encoded([]string{auth.DeviceID}), PluginID: manifest.ID, ActionID: manifest.Tasks[0].ID, Vars: JSON("{}")}
		if err := tx.Create(&sched).Error; err != nil {
			t.Fatal(err)
		}
		sched.ConflictPolicy = "queue"
		sched.Priority = 8
		if err := tx.SavePoint("queue_test").Error; err != nil {
			t.Fatal(err)
		}
		if n, _, err := dispatchSchedule(tx, sched); err != nil || n != 1 {
			t.Fatalf("queue schedule %v %d", err, n)
		}
		var waiting Run
		if err := tx.First(&waiting, "schedule_id=? AND status='waiting'", sched.ID).Error; err != nil || waiting.Priority != 8 {
			t.Fatal(err, waiting.Priority)
		}
		if err := tx.RollbackTo("queue_test").Error; err != nil {
			t.Fatal(err)
		}
		if err := tx.Model(&Run{}).Where("id=?", debugRun.ID).Update("status", "stopped").Error; err != nil {
			t.Fatal(err)
		}
		testApp := server{db: tx}
		for i := 0; i < 2; i++ {
			if err := testApp.dispatchDue(context.Background(), sched, time.Now()); err != nil {
				t.Fatal(err)
			}
		}
		var runs []Run
		if err := tx.Where("schedule_id=?", sched.ID).Find(&runs).Error; err != nil || len(runs) != 1 {
			t.Fatalf("dispatch count %d: %v", len(runs), err)
		}
		var count int64
		if err := tx.Model(&Command{}).Where("payload->>'id' = ?", runs[0].ID).Count(&count).Error; err != nil || count != 1 {
			t.Fatalf("command count %d: %v", count, err)
		}
	})
	devicePath := "/devices/" + auth.DeviceID
	request("PATCH", devicePath, map[string]string{"name": "   "}, "", 400)
	request("PATCH", devicePath, map[string]string{"name": "  测试设备  "}, "", 204)
	var renamed Device
	if err := db.First(&renamed, "id = ?", auth.DeviceID).Error; err != nil || renamed.Name != "测试设备" {
		t.Fatalf("rename failed: %v", err)
	}
	request("DELETE", devicePath, nil, "", 409)
	if err := db.Model(&Run{}).Where("id = ?", debugRun.ID).Update("status", "stopped").Error; err != nil {
		t.Fatal(err)
	}
	t.Run("confirm changed version and keep original parameters", func(t *testing.T) {
		original := run.Items[0]
		item := original
		item.Version = "0.0.0-old"
		item.Configuration = Configuration{Count: 2, Vars: map[string]string{"reference": "keep"}}
		previous := Run{ID: randomID(), DeviceID: auth.DeviceID, Source: "web", Status: "failed", Items: encoded([]Item{item})}
		if err := db.Create(&previous).Error; err != nil {
			t.Fatal(err)
		}
		endpoint := "/runs/" + previous.ID + "/rerun"
		request("POST", endpoint, nil, "", 409)
		request("POST", endpoint, map[string]any{"confirmedVersions": map[string]string{item.PluginID: "outdated"}}, "", 409)
		var retry Run
		if err := json.Unmarshal(request("POST", endpoint, map[string]any{"confirmedVersions": map[string]string{item.PluginID: original.Version}}, "", 200), &retry); err != nil {
			t.Fatal(err)
		}
		var items []Item
		if json.Unmarshal(retry.Items, &items) != nil || len(items) != 1 || items[0].Configuration.Count != 2 || items[0].Configuration.Vars["reference"] != "keep" || items[0].Version != original.Version {
			t.Fatal("incorrect rerun", items)
		}
		if err := db.Model(&retry).Update("status", "stopped").Error; err != nil {
			t.Fatal(err)
		}
	})
	t.Run("group scheduling and dependencies", func(t *testing.T) {
		body := map[string]any{"name": "first", "enabled": false, "groupName": "test", "priority": 3, "conflictPolicy": "queue", "deviceIds": []string{auth.DeviceID}, "pluginId": manifest.ID, "actionId": manifest.Tasks[0].ID, "count": 1, "timeOfDay": "07:00", "weekdays": []int{0, 1, 2, 3, 4, 5, 6}}
		var a, b Schedule
		if err := json.Unmarshal(request("POST", "/schedules", body, "", 200), &a); err != nil {
			t.Fatal(err)
		}
		body["name"] = "second"
		body["dependsOn"] = a.ID
		if err := json.Unmarshal(request("POST", "/schedules", body, "", 200), &b); err != nil {
			t.Fatal(err)
		}
		body["name"] = "first"
		body["dependsOn"] = b.ID
		request("PUT", "/schedules/"+a.ID, body, "", 400)
		request("DELETE", "/schedules/"+a.ID, nil, "", 409)
		request("POST", "/schedules/group", map[string]any{"name": "test", "ids": []string{a.ID, b.ID}, "enabled": true}, "", 200)
		var entries []calendarEntry
		if json.Unmarshal(request("GET", "/schedules/calendar?group=test", nil, "", 200), &entries) != nil || len(entries) < 26 || !entries[0].Conflict {
			t.Fatal("missing group conflict")
		}
		request("DELETE", "/schedules/"+b.ID, nil, "", 204)
		request("DELETE", "/schedules/"+a.ID, nil, "", 204)
	})
	t.Run("project backup preview and atomic restore", func(t *testing.T) {
		path := "/backup/project"
		archive := request("GET", path+"?groups=plugins,config,devices,history,media,tasks,memory,schedules&secrets=1", nil, "", 200)
		if len(archive) < 200 {
			t.Fatal("empty archive")
		}
		request("POST", path+"?inspect=1", archive, "", 200)
		request("POST", path+"?secrets=1", archive, "", 200)
		request("POST", path, archive[:len(archive)/2], "", 400)
		pluginID := randomID()
		cfgID := randomID()
		if err := db.Exec("INSERT INTO plugins(id,draft) VALUES(?, '{}')", pluginID).Error; err != nil {
			t.Fatal(err)
		}
		if err := db.Exec("INSERT INTO workflow_drafts(plugin_id,graph,revision) VALUES(?,'{}',1)", pluginID).Error; err != nil {
			t.Fatal(err)
		}
		if err := db.Exec("INSERT INTO workflow_images(plugin_id,name,content,width,height) VALUES(?,'x.png',?,1,1)", pluginID, []byte{0, 1, 2, 255}).Error; err != nil {
			t.Fatal(err)
		}
		if err := db.Exec("INSERT INTO ai_configs(id,name,base_url,model,api_key) VALUES(?,?,'https://example.com','model','abcdef')", cfgID, cfgID).Error; err != nil {
			t.Fatal(err)
		}
		data := request("GET", path+"?groups=plugins,config", nil, "", 200)
		if err := db.Exec("DELETE FROM plugins WHERE id=?", pluginID).Error; err != nil {
			t.Fatal(err)
		}
		if err := db.Exec("DELETE FROM ai_configs WHERE id=?", cfgID).Error; err != nil {
			t.Fatal(err)
		}
		var out struct {
			Stamp   string
			Applied bool
			Counts  map[string]restoreCount
		}
		if err := json.Unmarshal(request("POST", path, data, "", 200), &out); err != nil || out.Applied || out.Stamp == "" || out.Counts["plugins"].Added != 1 {
			t.Fatal(err, out)
		}
		request("POST", path+"?confirm=stale", data, "", 409)
		var n int64
		if err := db.Model(&Plugin{}).Where("id=?", pluginID).Count(&n).Error; err != nil || n != 0 {
			t.Fatal("preview modified data", err)
		}
		if err := json.Unmarshal(request("POST", path+"?confirm="+out.Stamp, data, "", 200), &out); err != nil || !out.Applied {
			t.Fatal(err, out)
		}
		var img WorkflowImage
		if err := db.First(&img, "plugin_id=?", pluginID).Error; err != nil || !bytes.Equal(img.Content, []byte{0, 1, 2, 255}) {
			t.Fatal("missing image", err)
		}
		var config AIConfig
		if err := db.First(&config, "id=?", cfgID).Error; err != nil || config.APIKey != "" {
			t.Fatal("included secret in public backup", err)
		}
	})
	t.Run("only matching idle confirmation releases a stale run", func(t *testing.T) {
		tx := db.Begin()
		defer tx.Rollback()
		srv := &server{db: tx}
		held := Run{ID: randomID(), DeviceID: auth.DeviceID, Source: "web", Status: "unconfirmed", Items: encoded(run.Items)}
		if err := tx.Create(&held).Error; err != nil {
			t.Fatal(err)
		}
		diagnosis := srv.runtimeDiagnostic(t.Context(), auth.DeviceID, aiToolCall{Tool: "diagnose_run", RunID: held.ID}, false)
		if !diagnosis.OK || !strings.Contains(diagnosis.TextForLLM, held.ID) || !strings.Contains(diagnosis.TextForLLM, "unconfirmed") {
			t.Fatal(diagnosis.TextForLLM)
		}
		for range 2 {
			if err := srv.requestIdleCheck(auth.DeviceID); err != nil {
				t.Fatal(err)
			}
		}
		var commands []Command
		if err := tx.Where("device_id=? AND payload->>'runId'=?", auth.DeviceID, held.ID).Find(&commands).Error; err != nil || len(commands) != 1 {
			t.Fatal(err, len(commands))
		}
		if err := srv.confirmIdle(randomID(), commands[0].ID, false); err != nil {
			t.Fatal(err)
		}
		if err := tx.First(&held, "id=?", held.ID).Error; err != nil || held.Status != "unconfirmed" {
			t.Fatal(err, held.Status)
		}
		for range 2 {
			if err := srv.confirmIdle(auth.DeviceID, commands[0].ID, false); err != nil {
				t.Fatal(err)
			}
		}
		if err := tx.First(&held, "id=?", held.ID).Error; err != nil || held.Status != "stopped" {
			t.Fatal(err, held.Status)
		}
		var count int64
		if err := tx.Model(&RunEvent{}).Where("run_id=?", held.ID).Count(&count).Error; err != nil || count != 1 {
			t.Fatal(err, count)
		}
	})
	t.Run("queued snapshots promote once and respect uncertain devices", func(t *testing.T) {
		tx := db.Begin()
		defer tx.Rollback()
		first := Run{ID: randomID(), DeviceID: auth.DeviceID, Source: "web", Status: "queued", Items: encoded(run.Items)}
		second := Run{ID: randomID(), DeviceID: auth.DeviceID, Source: "web", Status: "queued", Items: first.Items}
		if err := enqueueRun(tx, &first, true); err != nil || first.Status != "queued" {
			t.Fatalf("first: %v %v", first.Status, err)
		}
		if err := enqueueRun(tx, &second, true); err != nil || second.Status != "waiting" {
			t.Fatalf("second: %v %v", second.Status, err)
		}
		for _, state := range []string{"running", "unconfirmed", "done", "done"} {
			if err := tx.Model(&first).Update("status", state).Error; err != nil {
				t.Fatal(err)
			}
			if state == "unconfirmed" {
				another := Run{ID: randomID(), DeviceID: auth.DeviceID, Source: "web", Status: "queued", Items: first.Items}
				if enqueueRun(tx, &another, true) == nil {
					t.Fatal("queued during hold")
				}
			}
			if err := promoteWaiting(tx, auth.DeviceID); err != nil {
				t.Fatal(err)
			}
			var count int64
			if err := tx.Model(&Command{}).Where("id=?", second.ID).Count(&count).Error; err != nil || (state == "done") != (count == 1) {
				t.Fatalf("%s: %d %v", state, count, err)
			}
		}
	})
	// A device cursor must never count a server-generated event as an upload.
	pending := Run{ID: randomID(), DeviceID: auth.DeviceID, Source: "schedule", Status: "running", Items: encoded(run.Items), UpdatedAt: time.Now().Add(-48 * time.Hour)}
	if err := db.Create(&pending).Error; err != nil {
		t.Fatal(err)
	}
	app.timeoutStaleRuns()
	var held Run
	if err := db.First(&held, "id = ?", pending.ID).Error; err != nil || held.Status != "unconfirmed" {
		t.Fatalf("missing device hold: %v %v", held.Status, err)
	}
	var checks int64
	if err := db.Model(&Command{}).Where("device_id=? AND kind='stop' AND payload->>'runId'=? AND payload->>'verifyIdle'='true'", held.DeviceID, held.ID).Count(&checks).Error; err != nil || checks != 1 {
		t.Fatalf("timeout must request a run-scoped idle check: %v %d", err, checks)
	}
	if err := db.Transaction(func(tx *gorm.DB) error {
		return reserveRun(tx, &Run{ID: randomID(), DeviceID: auth.DeviceID, Source: "rerun", Status: "queued", Items: encoded(run.Items)})
	}); err == nil {
		t.Fatal("accepted new run on uncertain device")
	}
	request("DELETE", "/runs", nil, "", 400)
	request("DELETE", "/runs", map[string]any{"ids": []string{run.ID, held.ID}}, "", 409)
	var page struct {
		Total int
		Rows  []Run
	}
	if err := json.Unmarshal(request("GET", "/runs?size=1&q="+run.ID, nil, "", 200), &page); err != nil || page.Total != 1 || len(page.Rows) != 1 || page.Rows[0].ID != run.ID {
		t.Fatalf("bad history: %v %v", page, err)
	}
	var tail []RunEvent
	if err := json.Unmarshal(request("GET", "/runs/"+run.ID+"/events?after=1", nil, "", 200), &tail); err != nil || len(tail) != 1 || tail[0].Sequence != 2 {
		t.Fatalf("bad event tail %v", tail)
	}
	var acknowledged struct{ Sequence int }
	late := map[string]any{"runId": held.ID, "events": []map[string]any{{"sequence": 1, "status": "stopped", "message": "device stopped"}}}
	if err := json.Unmarshal(request("POST", "/device/events", late, auth.Token, 200), &acknowledged); err != nil || acknowledged.Sequence != 1 {
		t.Fatalf("bad device ack %v", acknowledged)
	}
	request("POST", "/device/events", late, auth.Token, 200)
	var timeline []RunEvent
	if err := json.Unmarshal(request("GET", "/runs/"+held.ID+"/events", nil, "", 200), &timeline); err != nil || len(timeline) != 2 || !timeline[0].ServerEvent || timeline[1].Status != "stopped" {
		t.Fatalf("bad timeline: %v", timeline)
	}
	request("DELETE", devicePath, nil, "", 204)
	request("DELETE", devicePath, nil, "", 404)
	request("PATCH", devicePath, map[string]string{"name": "revived"}, "", 404)
	request("POST", "/device/events", events, auth.Token, 401)
	var after struct {
		Devices []Device
		Tasks   []Task
	}
	if err := json.Unmarshal(request("GET", "/workspace", nil, "", 200), &after); err != nil {
		t.Fatal(err)
	}
	for _, d := range after.Devices {
		if d.ID == auth.DeviceID {
			t.Fatal("revoked device still visible")
		}
	}
	for _, task := range after.Tasks {
		if task.DeviceID == auth.DeviceID {
			t.Fatal("orphan task visible")
		}
	}
	if err := json.Unmarshal(request("GET", "/runs/"+run.ID+"/events", nil, "", 200), &history); err != nil || len(history) != 2 {
		t.Fatal("lost run history")
	}
	sessionPath := "/plugins/" + manifest.ID + "/ai-session"
	reqBody := map[string]any{"revision": 0, "messages": []map[string]any{{"role": "user", "content": "hello"}}}
	request("PUT", sessionPath, reqBody, "", 200)
	request("PUT", sessionPath, reqBody, "", 409)
	request("DELETE", sessionPath, map[string]int{"revision": 1}, "", 200)
	reqBody["revision"] = 1
	request("PUT", sessionPath, reqBody, "", 409)
	var cleared AIChatSession
	if err := json.Unmarshal(request("GET", sessionPath, nil, "", 200), &cleared); err != nil || cleared.Revision != 2 || string(cleared.Messages) != "[]" {
		t.Fatalf("session not cleared: %+v", cleared)
	}
	t.Run("compressed session retains originals and clears stale summaries", func(t *testing.T) {
		messages := []map[string]string{}
		for _, id := range []string{"a", "b", "c", "d", "e"} {
			messages = append(messages, map[string]string{"role": "user", "id": id, "content": "original"})
		}
		summary := sessionSummary{Summary: "短摘要", Through: "b", Before: 100, After: 12}
		payload := map[string]any{"revision": 2, "messages": messages, "compact": &summary}
		request("PUT", sessionPath, payload, "", 400)
		summary.Through = "a"
		request("PUT", sessionPath, payload, "", 200)
		var session AIChatSession
		if err := json.Unmarshal(request("GET", sessionPath, nil, "", 200), &session); err != nil || session.Compact == nil || !strings.Contains(string(*session.Compact), "短摘要") || strings.Count(string(session.Messages), "original") != 5 {
			t.Fatal("summary or source lost", err)
		}
		request("PUT", sessionPath, payload, "", 409)
		delete(payload, "compact")
		payload["revision"] = 3
		request("PUT", sessionPath, payload, "", 200)
		var restored AIChatSession
		if err := json.Unmarshal(request("GET", sessionPath, nil, "", 200), &restored); err != nil || restored.Compact != nil || strings.Count(string(restored.Messages), "original") != 5 {
			t.Fatal("originals not restored", err)
		}
	})
	memoryPath := "/plugins/" + manifest.ID + "/memories"
	var note projectMemory
	request("POST", memoryPath, map[string]string{"content": "密码：secret"}, "", 400)
	if err := json.Unmarshal(request("POST", memoryPath, map[string]string{"content": "优先 OCR"}, "", 201), &note); err != nil || note.ID == "" {
		t.Fatal("missing memory", err)
	}
	request("PUT", memoryPath+"/"+note.ID, map[string]any{"revision": 1, "content": "优先控件"}, "", 204)
	request("DELETE", memoryPath+"/"+note.ID, map[string]int{"revision": 1}, "", 409)
	request("DELETE", "/plugins/unrelated/memories/"+note.ID, map[string]int{"revision": 2}, "", 409)
	request("DELETE", memoryPath+"/"+note.ID, map[string]int{"revision": 2}, "", 204)
	t.Run("memory expiry and renewal", func(t *testing.T) {
		request("POST", memoryPath, map[string]any{"content": "old", "expiresAt": time.Now().Add(-time.Hour)}, "", 400)
		var n projectMemory
		if err := json.Unmarshal(request("POST", memoryPath, map[string]any{"content": "temporary", "expiresAt": time.Now().Add(time.Hour)}, "", 201), &n); err != nil || n.ExpiresAt == nil {
			t.Fatalf("missing expiry %v", err)
		}
		if err := db.Model(&projectMemory{}).Where("id=?", n.ID).Update("expires_at", time.Now().Add(-time.Hour)).Error; err != nil {
			t.Fatal(err)
		}
		if active, err := activeProjectNotes(db, manifest.ID); err != nil || len(active) != 0 {
			t.Fatalf("expired memory injected %v", err)
		}
		var rows []projectMemory
		if json.Unmarshal(request("GET", memoryPath, nil, "", 200), &rows) != nil || len(rows) != 1 || !rows[0].Expired {
			t.Fatal("expired note lost")
		}
		request("PUT", memoryPath+"/"+n.ID, map[string]any{"revision": 1, "content": "renew", "clearExpiry": true}, "", 204)
		if active, err := activeProjectNotes(db, manifest.ID); err != nil || len(active) != 1 || active[0].ExpiresAt != nil {
			t.Fatal("renewal failed")
		}
		request("DELETE", memoryPath+"/"+n.ID, map[string]int{"revision": 2}, "", 204)
	})
	request("DELETE", "/plugins/"+manifest.ID, nil, "", 204)
	request("DELETE", "/plugins/"+manifest.ID, nil, "", 404)

	request("DELETE", "/runs", map[string]any{"ids": []string{run.ID}}, "", 200)
	request("GET", "/runs/"+debugRun.ID+"/events?after=-1", nil, "", 400)

}
