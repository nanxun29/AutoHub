package main

import (
	"bytes"
	"image/jpeg"
	"net/http"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/gorilla/websocket"
)

const widgetSnapshotTTL = 30 * time.Second
const widgetSnapshotLimit = 2 << 20
const widgetSnapshotKey = "X-AutoHub-Snapshot-Key"

type widgetCandidate struct {
	TreePath  string `json:"treePath,omitempty"`
	Clickable string `json:"clickable,omitempty"`
	Enabled   string `json:"enabled,omitempty"`
	Selected  string `json:"selected,omitempty"`
	Checked   string `json:"checked,omitempty"`
	WidgetSelector
	Bounds []int `json:"bounds"`
	Depth  int   `json:"depth"`
}

type widgetSnapshotData struct {
	Image    []byte            `json:"image,omitempty"`
	Width    int               `json:"width,omitempty"`
	Height   int               `json:"height,omitempty"`
	Rotation int               `json:"rotation"`
	Widgets  []widgetCandidate `json:"widgets,omitempty"`
	Unstable bool              `json:"unstable,omitempty"`
	Error    string            `json:"error,omitempty"`
}

func (data widgetSnapshotData) valid() bool {
	if data.Error != "" {
		return len(data.Error) <= widgetValueLimit && len(data.Image) == 0 && len(data.Widgets) == 0
	}
	if len(data.Image) > previewLimit || data.Width < 1 || data.Height < 1 || data.Width > 8192 || data.Height > 8192 ||
		data.Rotation < 0 || data.Rotation > 3 || len(data.Widgets) > 1000 {
		return false
	}
	cfg, err := jpeg.DecodeConfig(bytes.NewReader(data.Image))
	if err != nil || cfg.Width < 1 || cfg.Height < 1 || cfg.Width > 960 || cfg.Height > 960 ||
		abs(cfg.Width*data.Height-cfg.Height*data.Width) > max(data.Width, data.Height) {
		return false
	}
	for _, widget := range data.Widgets {
		if len(widget.Bounds) != 4 || len(widget.TreePath) > 512 {
			return false
		}
		x0, y0, x1, y1 := widget.Bounds[0], widget.Bounds[1], widget.Bounds[2], widget.Bounds[3]
		if x0 < 0 || y0 < 0 || x1 <= x0 || y1 <= y0 || x1 > data.Width || y1 > data.Height ||
			widget.Depth < 0 || widget.Depth > 80 || widget.WidgetSelector.validate(false) != nil {
			return false
		}
	}
	return true
}

func abs(value int) int { return max(value, -value) }

type widgetSnapshot struct {
	id, key  string
	deadline time.Time
	sent     bool
	result   *widgetSnapshotData
}

type widgetPeer struct {
	v2       bool
	socket   *websocket.Conn
	snapshot *widgetSnapshot
}

type widgetSnapshotStore struct {
	sync.Mutex
	peers map[string]*widgetPeer
}

func (s *widgetSnapshotStore) connect(device string, socket *websocket.Conn, supported bool, advanced ...bool) {
	s.Lock()
	defer s.Unlock()
	if s.peers == nil {
		s.peers = make(map[string]*widgetPeer)
	}
	if supported {
		s.peers[device] = &widgetPeer{socket: socket, v2: len(advanced) > 0 && advanced[0]}
	} else {
		delete(s.peers, device)
	}
}

func (s *widgetSnapshotStore) disconnect(device string, socket *websocket.Conn) {
	s.Lock()
	defer s.Unlock()
	if peer := s.peers[device]; peer != nil && peer.socket == socket {
		delete(s.peers, device)
	}
}

func (s *widgetSnapshotStore) advanced(device string) bool {
	s.Lock()
	defer s.Unlock()
	return s.peers[device] != nil && s.peers[device].v2
}

func (s *widgetSnapshotStore) supports(device string) bool {
	s.Lock()
	defer s.Unlock()
	return s.peers[device] != nil
}

func (s *widgetSnapshotStore) take(device string, socket *websocket.Conn) string {
	s.Lock()
	defer s.Unlock()
	peer := s.peers[device]
	if peer == nil || peer.socket != socket || peer.snapshot == nil || peer.snapshot.sent || !time.Now().Before(peer.snapshot.deadline) {
		return ""
	}
	peer.snapshot.sent = true
	return peer.snapshot.id
}

// Call with the store lock held. Check the deadline even if the expiry timer has not run yet.
func (s *widgetSnapshotStore) lookup(device, id string) *widgetSnapshot {
	if peer := s.peers[device]; peer != nil && peer.snapshot != nil && peer.snapshot.id == id && time.Now().Before(peer.snapshot.deadline) {
		return peer.snapshot
	}
	return nil
}

func (s *server) startWidgetSnapshot(c *gin.Context) {
	var device Device
	if report(c, s.db.First(&device, "id = ? AND revoked = false", c.Param("device")).Error) {
		return
	}
	if !available(device) {
		fail(c, 409, "设备离线")
		return
	}
	var active int64
	if report(c, s.db.Model(&Run{}).Where("device_id = ? AND status IN ?", device.ID,
		[]string{"queued", "running", "stopping"}).Count(&active).Error) {
		return
	}
	if active > 0 {
		fail(c, 409, "请在设备空闲时取件")
		return
	}
	store := &s.widgets
	store.Lock()
	defer store.Unlock()
	peer := store.peers[device.ID]
	if peer == nil {
		fail(c, 409, widgetUpgradeMessage)
		return
	}
	now := time.Now()
	if peer.snapshot != nil && time.Now().Before(peer.snapshot.deadline) {
		fail(c, 409, "设备已有取件请求，请稍后重试")
		return
	}
	count := 0
	for _, other := range store.peers {
		if other.snapshot != nil && now.Before(other.snapshot.deadline) {
			count++
		}
	}
	if count >= 16 {
		fail(c, 429, "取件请求过多，请稍后重试")
		return
	}
	snapshot := &widgetSnapshot{id: randomID(), key: randomID(), deadline: now.Add(widgetSnapshotTTL)}
	peer.snapshot = snapshot
	// The timer captures only IDs so closing a session releases its data immediately.
	deviceID, snapshotID := device.ID, snapshot.id
	time.AfterFunc(widgetSnapshotTTL, func() {
		store.Lock()
		defer store.Unlock()
		if current := store.peers[deviceID]; current != nil && current.snapshot != nil && current.snapshot.id == snapshotID {
			current.snapshot = nil
		}
	})
	c.Header("Cache-Control", "no-store")
	c.JSON(http.StatusAccepted, gin.H{"id": snapshot.id, "key": snapshot.key})
}

func (s *server) finishWidgetSnapshot(c *gin.Context) {
	device, id := c.GetString("device"), c.Param("snapshot")
	store := &s.widgets
	store.Lock()
	snapshot := store.lookup(device, id)
	accept := snapshot != nil && snapshot.sent && snapshot.result == nil
	store.Unlock()
	if !accept {
		fail(c, 404, "取件请求已失效")
		return
	}
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, widgetSnapshotLimit)
	var data widgetSnapshotData
	if c.ShouldBindJSON(&data) != nil || !data.valid() {
		data = widgetSnapshotData{Error: "设备返回的控件快照无效或超限"}
	}
	store.Lock()
	defer store.Unlock()
	if store.lookup(device, id) != snapshot || snapshot.result != nil {
		fail(c, 404, "取件请求已失效")
		return
	}
	snapshot.result = &data
	c.Status(http.StatusNoContent)
}

func (s *server) readWidgetSnapshot(c *gin.Context) {
	store := &s.widgets
	store.Lock()
	snapshot := store.lookup(c.Param("device"), c.Param("snapshot"))
	if snapshot == nil || !equal(snapshot.key, c.GetHeader(widgetSnapshotKey)) {
		store.Unlock()
		fail(c, 404, "取件请求已断开或过期，请重新抓取")
		return
	}
	data := snapshot.result
	store.Unlock()
	c.Header("Cache-Control", "no-store")
	if data == nil {
		c.JSON(http.StatusAccepted, gin.H{"status": "pending"})
		return
	}
	c.JSON(http.StatusOK, data)
}

func (s *server) deleteWidgetSnapshot(c *gin.Context) {
	device := c.Param("device")
	store := &s.widgets
	store.Lock()
	defer store.Unlock()
	if snapshot := store.lookup(device, c.Param("snapshot")); snapshot != nil && equal(snapshot.key, c.GetHeader(widgetSnapshotKey)) {
		store.peers[device].snapshot = nil
	}
	c.Status(http.StatusNoContent)
}
