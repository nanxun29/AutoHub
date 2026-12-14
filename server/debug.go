package main

import (
	"github.com/gin-gonic/gin"
	"github.com/gorilla/websocket"
	"strings"
	"sync"
	"time"
)

func debugNodeID(id string) bool {
	return strings.TrimSpace(id) == id && id != "" && len(id) <= 128 && !strings.ContainsAny(id, "[]\x00\r\n")
}

type debugState struct {
	Run    string `json:"run"`
	Token  string `json:"token"`
	Stage  string `json:"stage"`
	Paused bool   `json:"paused"`
}

type debugCommand struct {
	Kind   string `json:"kind"`
	Run    string `json:"run"`
	Token  string `json:"token"`
	Action string `json:"action"`
	Target string `json:"target"`
}

type debugPeer struct {
	conn    *websocket.Conn
	state   *debugState
	pending *debugCommand
	expires time.Time
}

// Commands never survive a reconnect, and each pause has a device-issued nonce.
type debugHub struct {
	sync.Mutex
	peers map[string]*debugPeer
}

func (h *debugHub) connect(id string, c *websocket.Conn) {
	h.Lock()
	defer h.Unlock()
	if h.peers == nil {
		h.peers = make(map[string]*debugPeer)
	}
	h.peers[id] = &debugPeer{conn: c}
}
func (h *debugHub) disconnect(id string, c *websocket.Conn) {
	h.Lock()
	defer h.Unlock()
	if p := h.peers[id]; p != nil && p.conn == c {
		delete(h.peers, id)
	}
}
func (h *debugHub) ready(id string) bool {
	h.Lock()
	defer h.Unlock()
	return h.peers[id] != nil
}
func (h *debugHub) update(id string, c *websocket.Conn, state *debugState) {
	h.Lock()
	defer h.Unlock()
	if p := h.peers[id]; p != nil && p.conn == c {
		if state != nil && (len(state.Token) > 64 || state.Token == "" || len(state.Stage) > 512 || len(state.Run) > 64) {
			return
		}
		p.state = state
	}
}
func (h *debugHub) take(id string, c *websocket.Conn) *debugCommand {
	h.Lock()
	defer h.Unlock()
	p := h.peers[id]
	if p == nil || p.conn != c {
		return nil
	}
	cmd := p.pending
	p.pending = nil
	if cmd == nil || p.state == nil || p.state.Run != cmd.Run || p.state.Token != cmd.Token || time.Now().After(p.expires) {
		return nil
	}
	return cmd
}

func (s *server) debugRun(c *gin.Context) {
	var run Run
	if report(c, s.db.Select("id", "device_id", "status").First(&run, "id = ?", c.Param("id")).Error) {
		return
	}
	var cmd debugCommand
	post := c.Request.Method == "POST"
	if post && !bind(c, &cmd) {
		return
	}
	s.debug.Lock()
	defer s.debug.Unlock()
	p := s.debug.peers[run.DeviceID]
	if p == nil || p.state == nil || p.state.Run != run.ID || (run.Status != "running" && run.Status != "queued") {
		if post {
			fail(c, 409, "调试会话已结束或设备离线")
		} else {
			c.JSON(200, gin.H{"status": run.Status})
		}
		return
	}
	if !post {
		c.JSON(200, p.state)
		return
	}
	if p.pending != nil || cmd.Token != p.state.Token {
		fail(c, 409, "调试状态已变化，请刷新")
		return
	}
	switch cmd.Action {
	case "pause":
	case "step", "resume", "until", "remaining":
		if !p.state.Paused {
			fail(c, 409, "请先暂停")
			return
		}
		if cmd.Action == "until" && !debugNodeID(cmd.Target) {
			fail(c, 400, "需要有效的节点 ID")
			return
		}
	default:
		fail(c, 400, "无效调试命令")
		return
	}
	cmd.Run = run.ID
	cmd.Kind = "debugControl"
	p.pending = &cmd
	p.expires = time.Now().Add(4 * time.Second)
	c.Status(204)
}
