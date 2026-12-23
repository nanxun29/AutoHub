package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestValidateRemoteActionShell(t *testing.T) {
	a := remoteActionPayload{Action: "shell", Command: "  dumpsys window  ", TimeoutSec: 60}
	if err := validateRemoteAction(&a); err != nil {
		t.Fatalf("expected valid shell action, got %v", err)
	}
	if a.Command != "dumpsys window" || a.TimeoutSec != 30 {
		t.Fatalf("unexpected normalized shell action: %+v", a)
	}
	empty := remoteActionPayload{Action: "shell", Command: "   "}
	if err := validateRemoteAction(&empty); err == nil {
		t.Fatal("expected error for empty shell command")
	}
}

func TestStagedSelfUpdateCleanup(t *testing.T) {
	f, err := os.CreateTemp("", selfUpdateFilePrefix+"test-*.apk")
	if err != nil {
		t.Fatal(err)
	}
	path := f.Name()
	_ = f.Close()

	selfUpdateMu.Lock()
	selfUpdateUploads["tok-1"] = &stagedSelfUpdate{
		token:    "tok-1",
		deviceID: "dev-1",
		path:     path,
	}
	selfUpdateMu.Unlock()

	cleanupDeviceSelfUpdates("dev-1")
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("expected staged apk %s to be deleted, stat err=%v", filepath.Base(path), err)
	}
}
