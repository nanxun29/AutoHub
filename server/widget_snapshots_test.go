package main

import (
	"bytes"
	"encoding/json"
	"image"
	"image/jpeg"
	"net/http"
	"net/http/httptest"
	"os"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
)

func TestWidgetSnapshotDeviceProtocol(t *testing.T) {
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
	app := &server{db: db, admin: randomID()}
	host := httptest.NewServer(app.routes(""))
	defer host.Close()
	client := &http.Client{Timeout: 5 * time.Second}
	call := func(method, path, token, snapshotKey string, admin bool, body any, status int, capable ...bool) *http.Response {
		t.Helper()
		request, err := http.NewRequest(method, host.URL+"/api/v1"+path, bytes.NewReader(encoded(body)))
		if err != nil {
			t.Fatal(err)
		}
		request.Header.Set("Content-Type", "application/json")
		request.Header.Set(widgetSnapshotKey, snapshotKey)
		if len(capable) != 0 && capable[0] {
			request.Header.Set(widgetCapabilityHeader, "1")
		}
		if token != "" {
			request.Header.Set("Authorization", "Bearer "+token)
		}
		if admin {
			request.AddCookie(&http.Cookie{Name: "autohub_session", Value: app.sessionToken()})
		}
		response, err := client.Do(request)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { response.Body.Close() })
		if response.StatusCode != status {
			t.Fatalf("%s %s = %d, want %d", method, path, response.StatusCode, status)
		}
		return response
	}
	device := func() (Device, string) {
		t.Helper()
		token := randomID()
		device := Device{ID: randomID(), Name: "Widget test", TokenHash: digest(token), LastSeen: time.Now(), Installed: JSON(`{}`)}
		if err := db.Create(&device).Error; err != nil {
			t.Fatal(err)
		}
		return device, token
	}
	phone, token := device()
	_, otherToken := device()
	root := "/devices/" + phone.ID + "/widget-snapshots"
	call("POST", root, "", "", true, nil, 409)
	graph := Workflow{
		Manifest: Manifest{ID: "widget-" + randomID(), Name: "Android 控件", Version: "1.0.0", Tasks: []Action{{ID: "main", Name: "定位", Entry: "Entry"}}},
		Nodes: []WorkflowNode{{ID: "Entry", Recognition: "AndroidWidget", Action: "Click", RecognitionOptions: RecognitionOptions{
			WidgetSelector: &WidgetSelector{Text: "登录"},
		}}},
	}
	archive, err := packageWorkflow(graph, nil)
	if err != nil {
		t.Fatal(err)
	}
	version := Version{PluginID: graph.Manifest.ID, Version: graph.Manifest.Version, Manifest: encoded(graph.Manifest), Archive: archive}
	if err := db.Create(&Plugin{ID: version.PluginID, Draft: version.Manifest}).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Create(&version).Error; err != nil {
		t.Fatal(err)
	}
	pluginURL := "/device/plugins/" + version.PluginID + "/" + version.Version
	call("GET", pluginURL, token, "", false, nil, 409)
	call("GET", pluginURL, token, "", false, nil, 200, true)
	installURL := "/devices/" + phone.ID + "/install"
	install := map[string]string{"pluginId": version.PluginID, "version": version.Version}
	call("POST", installURL, "", "", true, install, 400)
	if err := db.Model(&phone).Update("installed", encoded(map[string]string{version.PluginID: version.Version})).Error; err != nil {
		t.Fatal(err)
	}
	task := Task{ID: randomID(), DeviceID: phone.ID, PluginID: version.PluginID, ActionID: "main", Name: "定位", Configuration: encoded(Configuration{Count: 1})}
	if err := db.Create(&task).Error; err != nil {
		t.Fatal(err)
	}
	call("POST", "/runs", "", "", true, map[string]any{"deviceId": phone.ID, "taskIds": []string{task.ID}}, 400)
	ws, _, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(host.URL, "http")+"/api/v1/device/socket", http.Header{
		"Authorization": {"Bearer " + token}, widgetCapabilityHeader: {"1"},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer ws.Close()
	wait := func(condition func() bool) {
		t.Helper()
		for deadline := time.Now().Add(3 * time.Second); !condition(); time.Sleep(10 * time.Millisecond) {
			if time.Now().After(deadline) {
				t.Fatal("device socket state did not change")
			}
		}
	}
	wait(func() bool { return app.widgets.supports(phone.ID) })

	run := Run{ID: randomID(), DeviceID: phone.ID, Source: "android", Status: "running", Items: JSON(`[]`)}
	if err := db.Create(&run).Error; err != nil {
		t.Fatal(err)
	}
	call("POST", root, "", "", true, nil, 409)
	if err := db.Model(&run).Update("status", "done").Error; err != nil {
		t.Fatal(err)
	}

	var capture struct{ ID, Key string }
	response := call("POST", root, "", "", true, nil, 202)
	if err := json.NewDecoder(response.Body).Decode(&capture); err != nil || capture.ID == "" || capture.Key == "" {
		t.Fatalf("invalid capture session: %+v, %v", capture, err)
	}
	call("POST", root, "", "", true, nil, 409)
	resultURL := root + "/" + capture.ID
	call("GET", resultURL, "", "", true, nil, 404)
	call("GET", resultURL, "", capture.Key, true, nil, 202)
	_ = ws.SetReadDeadline(time.Now().Add(5 * time.Second))
	var message deviceMessage
	if err := ws.ReadJSON(&message); err != nil || message.Kind != "widgetSnapshot" || message.ID != capture.ID {
		t.Fatalf("widget snapshot command %+v: %v", message, err)
	}
	var preview bytes.Buffer
	if err := jpeg.Encode(&preview, image.NewRGBA(image.Rect(0, 0, 60, 100)), nil); err != nil {
		t.Fatal(err)
	}
	data := widgetSnapshotData{Image: preview.Bytes(), Width: 60, Height: 100, Widgets: []widgetCandidate{
		{WidgetSelector: WidgetSelector{Text: "登录"}, Bounds: []int{5, 7, 40, 30}},
	}}
	upload := "/device/widget-snapshots/" + capture.ID
	call("PUT", upload, otherToken, "", false, data, 404)
	call("PUT", upload, token, "", false, data, 204)
	call("PUT", upload, token, "", false, data, 404)
	call("GET", resultURL, token, capture.Key, false, nil, 401)
	response = call("GET", resultURL, "", capture.Key, true, nil, 200)
	var read widgetSnapshotData
	if err := json.NewDecoder(response.Body).Decode(&read); err != nil || !bytes.Equal(read.Image, data.Image) ||
		len(read.Widgets) != 1 || !reflect.DeepEqual(read.Widgets[0], data.Widgets[0]) || response.Header.Get("Cache-Control") != "no-store" {
		t.Fatalf("invalid snapshot response: %v", err)
	}
	app.widgets.Lock()
	app.widgets.peers[phone.ID].snapshot.deadline = time.Now().Add(-time.Second)
	app.widgets.Unlock()
	call("GET", resultURL, "", capture.Key, true, nil, 404)
	response = call("POST", root, "", "", true, nil, 202)
	if err := json.NewDecoder(response.Body).Decode(&capture); err != nil {
		t.Fatal(err)
	}
	_ = ws.Close()
	wait(func() bool { return !app.widgets.supports(phone.ID) })
	call("GET", root+"/"+capture.ID, "", capture.Key, true, nil, 404)
}
