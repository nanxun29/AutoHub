package main

import (
	"bytes"
	"image/png"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/gorilla/websocket"
)

const coordinateCapabilityHeader = "X-AutoHub-Capability"
const coordinateCapability = "coordinates-v1"
const loopScreenCapabilityHeader = "X-AutoHub-Loop-Screen"
const screenshotLimit = 8 << 20

type screenshot struct {
	device, status, message string
	deadline                time.Time
	sent                    bool
	image                   []byte
}

type screenshotStore struct {
	sync.Mutex
	connections map[string]*websocket.Conn
	budget      map[string]*websocket.Conn
	nested      map[string]*websocket.Conn
	loopScreens map[string]*websocket.Conn
	captures    map[string]*screenshot
}

type runtimeCapabilities struct{ nested, budget bool }

func (s *screenshotStore) connect(device string, socket *websocket.Conn, supported, loopScreen bool, runtime ...runtimeCapabilities) {
	s.Lock()
	defer s.Unlock()
	if s.connections == nil {
		s.connections = make(map[string]*websocket.Conn)
		s.loopScreens = make(map[string]*websocket.Conn)
	}
	if supported {
		s.connections[device] = socket
	} else {
		delete(s.connections, device)
	}
	if s.nested == nil {
		s.nested = make(map[string]*websocket.Conn)
	}
	if s.budget == nil {
		s.budget = make(map[string]*websocket.Conn)
	}
	if len(runtime) > 0 && runtime[0].budget {
		s.budget[device] = socket
	} else {
		delete(s.budget, device)
	}
	if len(runtime) > 0 && runtime[0].nested {
		s.nested[device] = socket
	} else {
		delete(s.nested, device)
	}
	if loopScreen {
		s.loopScreens[device] = socket
	} else {
		delete(s.loopScreens, device)
	}
}

func (s *screenshotStore) disconnect(device string, socket *websocket.Conn) {
	s.Lock()
	defer s.Unlock()
	if s.budget[device] == socket {
		delete(s.budget, device)
	}
	if s.nested[device] == socket {
		delete(s.nested, device)
	}
	if s.loopScreens[device] == socket {
		delete(s.loopScreens, device)
	}
	if s.connections[device] != socket {
		return
	}
	delete(s.connections, device)
	for _, capture := range s.captures {
		if capture.device == device && capture.status == "pending" {
			capture.status, capture.message = "failed", "设备已断开连接"
		}
	}
}

func (s *screenshotStore) supportsLoopScreen(device string) bool {
	s.Lock()
	defer s.Unlock()
	return s.loopScreens[device] != nil
}
func (s *screenshotStore) supportsNested(device string) bool {
	s.Lock()
	defer s.Unlock()
	return s.nested[device] != nil
}
func (s *screenshotStore) supportsBudget(device string) bool {
	s.Lock()
	defer s.Unlock()
	return s.budget[device] != nil
}

func (s *screenshotStore) supports(device string) bool {
	s.Lock()
	defer s.Unlock()
	return s.connections[device] != nil
}

func (s *screenshotStore) take(device string, socket *websocket.Conn) string {
	s.Lock()
	defer s.Unlock()
	if s.connections[device] != socket {
		return ""
	}
	for id, capture := range s.captures {
		if capture.device == device && capture.status == "pending" && !capture.sent && time.Now().Before(capture.deadline) {
			capture.sent = true
			return id
		}
	}
	return ""
}

func (s *server) startScreenshot(c *gin.Context) {
	var device Device
	if report(c, s.db.First(&device, "id = ? AND revoked = false", c.Param("device")).Error) {
		return
	}
	store := &s.screens
	store.Lock()
	defer store.Unlock()
	if !available(device) {
		fail(c, 409, "设备离线，可上传截图")
		return
	}
	if store.connections[device.ID] == nil {
		fail(c, 409, "请升级 Android AutoHub 并重新连接，或上传截图")
		return
	}
	if store.captures == nil {
		store.captures = make(map[string]*screenshot)
	}
	now := time.Now()
	for id, item := range store.captures {
		if now.After(item.deadline) {
			delete(store.captures, id)
		} else if item.device == device.ID && item.status == "pending" {
			fail(c, 409, "设备正在截图，请稍后重试")
			return
		}
	}
	if len(store.captures) >= 16 {
		fail(c, 429, "截图请求过多，请稍后重试")
		return
	}
	id := randomID()
	item := &screenshot{device: device.ID, status: "pending", deadline: now.Add(25 * time.Second)}
	store.captures[id] = item
	store.scheduleExpiry(id, item)
	c.JSON(202, gin.H{"id": id})
}

func (s *server) finishScreenshot(c *gin.Context) {
	id, device := c.Param("capture"), c.GetString("device")
	store := &s.screens
	store.Lock()
	item := store.captures[id]
	valid := item != nil && item.device == device && item.sent && item.status == "pending" && time.Now().Before(item.deadline)
	store.Unlock()
	if !valid {
		fail(c, 404, "截图请求已失效")
		return
	}
	var body []byte
	var message string
	if c.ContentType() == "image/png" {
		var err error
		body, err = io.ReadAll(http.MaxBytesReader(c.Writer, c.Request.Body, screenshotLimit))
		cfg, decodeErr := png.DecodeConfig(bytes.NewReader(body))
		if err != nil || decodeErr != nil || cfg.Width < 1 || cfg.Height < 1 || cfg.Width > 8192 || cfg.Height > 8192 {
			message = "设备返回的截图无效或超限"
		}
	} else {
		var info struct {
			Error string `json:"error"`
		}
		c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 4096)
		if c.ShouldBindJSON(&info) != nil || strings.TrimSpace(info.Error) == "" {
			message = "设备截图失败"
		} else {
			message = info.Error
		}
	}
	store.Lock()
	defer store.Unlock()
	if store.captures[id] != item || item.status != "pending" || time.Now().After(item.deadline) {
		fail(c, 404, "截图请求已失效")
		return
	}
	if message == "" {
		item.status, item.image = "ready", body
	} else {
		item.status, item.message = "failed", message
	}
	item.deadline = time.Now().Add(90 * time.Second)
	store.scheduleExpiry(id, item)
	c.Status(204)
}

// Called while holding the store lock so the deadline is consistent with the stage.
func (s *screenshotStore) scheduleExpiry(id string, item *screenshot) {
	time.AfterFunc(time.Until(item.deadline), func() {
		s.Lock()
		defer s.Unlock()
		if s.captures[id] == item && !time.Now().Before(item.deadline) {
			delete(s.captures, id)
		}
	})
}

func (s *server) screenshotStatus(c *gin.Context) {
	s.screens.Lock()
	defer s.screens.Unlock()
	item := s.screens.captures[c.Param("capture")]
	c.Header("Cache-Control", "no-store")
	if item == nil || time.Now().After(item.deadline) {
		c.JSON(200, gin.H{"status": "failed", "message": "截图请求已超时"})
		return
	}
	c.JSON(200, gin.H{"status": item.status, "message": item.message})
}

func (s *server) screenshotImage(c *gin.Context) {
	s.screens.Lock()
	var image []byte
	if item := s.screens.captures[c.Param("capture")]; item != nil && item.status == "ready" && time.Now().Before(item.deadline) {
		image = item.image
		delete(s.screens.captures, c.Param("capture"))
	}
	s.screens.Unlock()
	c.Header("Cache-Control", "no-store")
	if image == nil {
		fail(c, 404, "截图已过期")
		return
	}
	c.Data(200, "image/png", image)
}
