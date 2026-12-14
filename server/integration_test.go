package main

import (
	"archive/zip"
	"bufio"
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
)

var fixtureManifest = Manifest{ID: "fixture", Name: "Fixture", Version: "1.0.0", Tasks: []Action{{"first", "First", "One"}, {"second", "Second", "Two"}}}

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
	testWorkflowAPI(t, request, host.URL, auth.Token, pub)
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
		"Authorization": {"Bearer " + auth.Token}, coordinateCapabilityHeader: {coordinateCapability}, "X-AutoHub-Debug": {"1"}, "X-AutoHub-Uninstall": {"1"},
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
	_ = socket.SetReadDeadline(time.Now().Add(5 * time.Second))
	var command Command
	if err := socket.ReadJSON(&command); err != nil || command.ID != run.ID || command.Kind != "run" {
		t.Fatalf("command=%+v, error=%v", command, err)
	}
	if err := socket.WriteJSON(deviceMessage{Kind: "ack", ID: command.ID}); err != nil {
		t.Fatal(err)
	}
	request("DELETE", "/tasks/"+order[0], nil, "", 204)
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
	request("DELETE", "/plugins/"+manifest.ID, nil, "", 204)
	request("DELETE", "/plugins/"+manifest.ID, nil, "", 404)
}
