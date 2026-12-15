package main

import (
	"bytes"
	"encoding/json"
	"image"
	"image/png"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
)

func TestLauncherAppsProtocol(t *testing.T) {
	dsn := os.Getenv("AUTOHUB_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("requires a test database")
	}
	db, err := gorm.Open(postgres.Open(dsn))
	if err != nil {
		t.Fatal(err)
	}
	if err = migrate(db); err != nil {
		t.Fatal(err)
	}
	app := &server{db: db, admin: randomID()}
	host := httptest.NewServer(app.routes(""))
	defer host.Close()
	token, other, id := randomID(), randomID(), randomID()
	for device, key := range map[string]string{id: token, randomID(): other} {
		if err := db.Create(&Device{ID: device, Name: "Launcher", TokenHash: digest(key), Installed: JSON("{}"), LastSeen: time.Now()}).Error; err != nil {
			t.Fatal(err)
		}
	}
	request := func(method, path, key string, body any) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, "/api/v1"+path, bytes.NewReader(encoded(body)))
		if key == "admin" {
			r.AddCookie(&http.Cookie{Name: "autohub_session", Value: app.sessionToken()})
		} else if key != "" {
			r.Header.Set("Authorization", "Bearer "+key)
		}
		w := httptest.NewRecorder()
		host.Config.Handler.ServeHTTP(w, r)
		return w
	}
	path := "/devices/" + id + "/launcher-apps"
	if w := request("POST", path, "", nil); w.Code != 401 {
		t.Fatalf("unauthenticated: %d", w.Code)
	}
	if w := request("POST", path, "admin", nil); w.Code != 409 {
		t.Fatalf("unsupported: %d", w.Code)
	}
	ws, _, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(host.URL, "http")+"/api/v1/device/socket", http.Header{"Authorization": {"Bearer " + token}, launcherHeader: {"1"}, appTestHeader: {"1"}})
	if err != nil {
		t.Fatal(err)
	}
	defer ws.Close()
	deadline := time.Now().Add(5 * time.Second)
	ws.SetReadDeadline(deadline)
	for {
		if _, ok := app.launchers.Load(id); ok {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("socket not ready")
		}
		time.Sleep(time.Millisecond * 10)
	}
	result := make(chan *httptest.ResponseRecorder, 1)
	go func() { result <- request("POST", path, "admin", nil) }()
	var cmd struct{ Kind, ID string }
	if err := ws.ReadJSON(&cmd); err != nil || cmd.Kind != "launcherApps" {
		t.Fatalf("command %+v: %v", cmd, err)
	}
	var icon bytes.Buffer
	png.Encode(&icon, image.NewRGBA(image.Rect(0, 0, 48, 48)))
	upload := "/device/launcher-apps/" + cmd.ID
	data := launcherResult{Apps: []launcherApp{{Name: "示例", Test: true, APK: true, Package: "dev.example", Icon: icon.Bytes()}, {Package: "bad/path"}}}
	if w := request("PUT", upload, other, data); w.Code != 404 {
		t.Fatal("accepted another device")
	}
	if w := request("PUT", upload, token, data); w.Code != 204 {
		t.Fatalf("upload: %d", w.Code)
	}
	w := <-result
	var got launcherResult
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &got) != nil || len(got.Apps) != 1 || !got.AppTests || !got.Apps[0].Test || !got.Apps[0].APK || got.Apps[0].Name != "示例" || !bytes.Equal(got.Apps[0].Icon, icon.Bytes()) {
		t.Fatal("invalid response", w.Code)
	}
	if w := request("PUT", upload, token, data); w.Code != 404 {
		t.Fatal("reused completed request")
	}
}
