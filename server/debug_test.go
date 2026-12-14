package main

import (
	"github.com/gorilla/websocket"
	"testing"
	"time"
)

func TestDebugSessionIsolation(t *testing.T) {
	var h debugHub
	a, b := new(websocket.Conn), new(websocket.Conn)
	h.connect("phone", a)
	queue := func(token string) {
		h.peers["phone"].pending = &debugCommand{Run: "run1", Token: token, Action: "step"}
		h.peers["phone"].expires = time.Now().Add(time.Second)
	}
	h.update("phone", a, &debugState{Run: "run1", Token: "pause1", Paused: true})
	queue("pause1")
	if h.take("phone", b) != nil || h.take("phone", a) == nil || h.take("phone", a) != nil {
		t.Fatal("command must be delivered once to its own connection")
	}
	queue("pause1")
	h.update("phone", a, &debugState{Run: "run1", Token: "pause2", Paused: true})
	if h.take("phone", a) != nil {
		t.Fatal("stale command reached a later pause")
	}
	queue("pause2")
	h.connect("phone", b)
	h.disconnect("phone", a)
	if !h.ready("phone") || h.take("phone", b) != nil {
		t.Fatal("reconnect must discard old commands")
	}
}
