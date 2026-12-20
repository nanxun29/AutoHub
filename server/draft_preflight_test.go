package main

import (
	"bytes"
	"crypto/ed25519"
	"net/http/httptest"
	"os"
	"testing"

	"github.com/gin-gonic/gin"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
)

func TestDraftDebugPreflight(t *testing.T) {
	dsn := os.Getenv("AUTOHUB_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("requires disposable postgres")
	}
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	db, err := gorm.Open(postgres.Open(dsn))
	must(err)
	must(migrate(db))
	tx := db.Begin()
	defer tx.Rollback()
	_, key, err := ed25519.GenerateKey(nil)
	must(err)
	s := &server{db: tx, key: key}
	device := randomID()
	graph := exampleLoop("count")
	graph.Nodes[3].Action = "RestoreApp"
	graph.Nodes[3].Package = "com.example.app"
	plugin := graph.Manifest.ID
	must(tx.Exec("INSERT INTO devices(id,name,token_hash,last_seen) VALUES(?,?,?,now())", device, device, device).Error)
	must(tx.Exec("INSERT INTO plugins(id,draft) VALUES(?, '{}')", plugin).Error)
	must(tx.Create(&WorkflowDraft{PluginID: plugin, Graph: encoded(graph), Revision: 2}).Error)
	request := func(revision, expected int) {
		t.Helper()
		w := httptest.NewRecorder()
		ctx, _ := gin.CreateTestContext(w)
		ctx.Params = gin.Params{{Key: "id", Value: plugin}}
		ctx.Request = httptest.NewRequest("POST", "/", bytes.NewReader(encoded(gin.H{"deviceId": device, "revision": revision})))
		s.startDraftDebugRun(ctx)
		if w.Code != expected {
			t.Fatalf("want %d, got %d: %s", expected, w.Code, w.Body.String())
		}
	}
	request(2, 409)
	s.debug.connect(device, nil)
	request(1, 409)
	request(2, 400)
	var count int64
	must(tx.Model(&Command{}).Where("device_id=?", device).Count(&count).Error)
	if count != 0 || len(s.draftDebug.items) > 0 {
		t.Fatal("preflight failure issued a package or command")
	}
	s.launchers.Store(device, &launcherPeer{restoreApp: true})
	request(2, 201)
	must(tx.Model(&Command{}).Where("device_id=? AND kind='debugRun'", device).Count(&count).Error)
	if count != 1 {
		t.Fatal(count)
	}
}
