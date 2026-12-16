package main

import (
	"bytes"
	"image/jpeg"
	"math"
	"net/http"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/gorilla/websocket"
)

const ocrSnapshotTTL = 45 * time.Second
const ocrSnapshotLimit = 2 << 20
const ocrCapabilityHeader = "X-AutoHub-OCR-Preview"

type ocrCandidate struct {
	Text   string  `json:"text"`
	Score  float64 `json:"score"`
	Bounds []int   `json:"bounds"`
}

type ocrSnapshotData struct {
	Image    []byte         `json:"image,omitempty"`
	Width    int            `json:"width,omitempty"`
	Height   int            `json:"height,omitempty"`
	Rotation int            `json:"rotation"`
	Items    []ocrCandidate `json:"items,omitempty"`
	Error    string         `json:"error,omitempty"`
}

func (data ocrSnapshotData) valid() bool {
	if data.Error != "" {
		return len(data.Error) <= 512 && len(data.Image) == 0 && len(data.Items) == 0
	}
	if len(data.Image) > previewLimit || data.Width < 1 || data.Height < 1 || data.Width > 8192 || data.Height > 8192 ||
		data.Rotation < 0 || data.Rotation > 3 || len(data.Items) > 500 {
		return false
	}
	cfg, err := jpeg.DecodeConfig(bytes.NewReader(data.Image))
	if err != nil || cfg.Width < 1 || cfg.Height < 1 || cfg.Width > 960 || cfg.Height > 960 ||
		abs(cfg.Width*data.Height-cfg.Height*data.Width) > max(data.Width, data.Height) {
		return false
	}
	for _, item := range data.Items {
		if len(item.Bounds) != 4 || len(item.Text) > 1024 || math.IsNaN(item.Score) || math.IsInf(item.Score, 0) {
			return false
		}
		x0, y0, x1, y1 := item.Bounds[0], item.Bounds[1], item.Bounds[2], item.Bounds[3]
		if x0 < 0 || y0 < 0 || x1 <= x0 || y1 <= y0 || x1 > data.Width || y1 > data.Height {
			return false
		}
	}
	return true
}

type ocrSnapshot struct {
	id, key  string
	deadline time.Time
	sent     bool
	result   *ocrSnapshotData
}

type ocrPeer struct {
	socket   *websocket.Conn
	snapshot *ocrSnapshot
}

type ocrSnapshotStore struct {
	sync.Mutex
	peers map[string]*ocrPeer
}

func (s *ocrSnapshotStore) connect(device string, socket *websocket.Conn, supported bool) {
	s.Lock()
	defer s.Unlock()
	if s.peers == nil {
		s.peers = make(map[string]*ocrPeer)
	}
	if supported {
		s.peers[device] = &ocrPeer{socket: socket}
	} else {
		delete(s.peers, device)
	}
}

func (s *ocrSnapshotStore) disconnect(device string, socket *websocket.Conn) {
	s.Lock()
	defer s.Unlock()
	if peer := s.peers[device]; peer != nil && peer.socket == socket {
		delete(s.peers, device)
	}
}

func (s *ocrSnapshotStore) take(device string, socket *websocket.Conn) string {
	s.Lock()
	defer s.Unlock()
	peer := s.peers[device]
	if peer == nil || peer.socket != socket || peer.snapshot == nil || peer.snapshot.sent || !time.Now().Before(peer.snapshot.deadline) {
		return ""
	}
	peer.snapshot.sent = true
	return peer.snapshot.id
}

func (s *ocrSnapshotStore) lookup(device, id string) *ocrSnapshot {
	if peer := s.peers[device]; peer != nil && peer.snapshot != nil && peer.snapshot.id == id && time.Now().Before(peer.snapshot.deadline) {
		return peer.snapshot
	}
	return nil
}

func (s *server) startOcrSnapshot(c *gin.Context) {
	noStore(c)
	device := c.Param("device")
	var exists int64
	if report(c, s.db.Model(&Device{}).Where("id = ? AND revoked = false", device).Count(&exists).Error) {
		return
	}
	if exists == 0 {
		fail(c, 404, "设备不存在")
		return
	}
	var active int64
	if report(c, s.db.Model(&Run{}).Where("device_id = ? AND status IN ?", device,
		[]string{"queued", "running", "stopping"}).Count(&active).Error) {
		return
	}
	if active > 0 {
		fail(c, 409, "设备正在执行任务，请在空闲时测试文字识别")
		return
	}
	store := &s.ocr
	store.Lock()
	defer store.Unlock()
	peer := store.peers[device]
	if peer == nil {
		fail(c, 409, "设备离线或尚未升级到支持 OCR 实时测试的 APK")
		return
	}
	now := time.Now()
	if peer.snapshot != nil && now.Before(peer.snapshot.deadline) && peer.snapshot.result == nil {
		fail(c, 409, "设备正在进行文字识别测试，请稍候")
		return
	}
	snapshot := &ocrSnapshot{id: randomID(), key: randomID(), deadline: now.Add(ocrSnapshotTTL)}
	peer.snapshot = snapshot
	id := snapshot.id
	time.AfterFunc(ocrSnapshotTTL, func() {
		store.Lock()
		defer store.Unlock()
		if current := store.peers[device]; current != nil && current.snapshot != nil && current.snapshot.id == id {
			current.snapshot = nil
		}
	})
	c.Header(widgetSnapshotKey, snapshot.key)
	c.JSON(201, gin.H{"id": snapshot.id, "key": snapshot.key, "expiresAt": snapshot.deadline})
}

func (s *server) finishOcrSnapshot(c *gin.Context) {
	noStore(c)
	device := c.GetString("device")
	id := c.Param("snapshot")
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, ocrSnapshotLimit)
	var data ocrSnapshotData
	if c.ShouldBindJSON(&data) != nil || !data.valid() {
		data = ocrSnapshotData{Error: "设备返回的 OCR 识别快照无效或超限"}
	}
	store := &s.ocr
	store.Lock()
	if snapshot := store.lookup(device, id); snapshot != nil && snapshot.result == nil {
		snapshot.result = &data
	}
	store.Unlock()
	c.Status(204)
}

func (s *server) readOcrSnapshot(c *gin.Context) {
	noStore(c)
	store := &s.ocr
	store.Lock()
	snapshot := store.lookup(c.Param("device"), c.Param("snapshot"))
	if snapshot == nil || !equal(snapshot.key, c.GetHeader(widgetSnapshotKey)) {
		store.Unlock()
		fail(c, 404, "OCR 测试快照已过期")
		return
	}
	result := snapshot.result
	if result != nil {
		store.peers[c.Param("device")].snapshot = nil
	}
	store.Unlock()
	if result == nil {
		c.JSON(200, gin.H{"status": "pending"})
		return
	}
	c.JSON(200, result)
}

func (s *server) deleteOcrSnapshot(c *gin.Context) {
	noStore(c)
	device := c.Param("device")
	store := &s.ocr
	store.Lock()
	if snapshot := store.lookup(device, c.Param("snapshot")); snapshot != nil && equal(snapshot.key, c.GetHeader(widgetSnapshotKey)) {
		store.peers[device].snapshot = nil
	}
	store.Unlock()
	c.Status(204)
}
