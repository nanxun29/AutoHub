package main

import (
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"os"
	"testing"
)

func TestCommitOrderAndEventBacklog(t *testing.T) {
	dsn := os.Getenv("AUTOHUB_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("requires disposable PostgreSQL")
	}
	db, err := gorm.Open(postgres.Open(dsn), &gorm.Config{})
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(err)
	must(migrate(db))
	device, a, b := randomID(), randomID(), randomID()
	must(db.Exec("INSERT INTO devices(id,name,token_hash) VALUES(?,?,?)", device, device, device).Error)
	defer db.Exec("DELETE FROM devices WHERE id=?", device)
	defer db.Exec("DELETE FROM runs WHERE device_id=?", device)
	defer db.Exec("DELETE FROM run_events WHERE device_id=?", device)
	for _, id := range []string{a, b} {
		must(db.Exec("INSERT INTO runs(id,device_id,source,items,status) VALUES(?,?,'web','[]','done')", id, device).Error)
	}
	must(publishEvents(db))
	var cursor int64
	must(db.Raw("SELECT COALESCE(MAX(sse_id),0) FROM run_events").Scan(&cursor).Error)
	first := db.Begin()
	defer first.Rollback()
	insert := "INSERT INTO run_events(device_id,run_id,sequence,status,current_item,progress,message) SELECT ?,?,n,'done',1,100,'sample' FROM generate_series(1,?) n"
	must(first.Exec(insert, device, a, 1).Error)
	must(db.Exec(insert, device, b, 551).Error)
	for _, want := range []int{250, 250, 51} {
		must(publishEvents(db))
		page, err := readPublished(db, cursor)
		must(err)
		if len(page) != want {
			t.Fatalf("expected %d events, got %d", want, len(page))
		}
		for _, event := range page {
			if event.StreamID <= cursor || event.RunID != b {
				t.Fatalf("wrong order %+v", event)
			}
			cursor = event.StreamID
		}
	}
	must(first.Commit().Error)
	must(publishEvents(db))
	page, err := readPublished(db, cursor)
	must(err)
	if len(page) != 1 || page[0].RunID != a || page[0].StreamID <= cursor {
		t.Fatal("late commit skipped")
	}
}
