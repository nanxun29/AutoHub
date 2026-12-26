package main

import (
	"bytes"
	"fmt"
	"image/jpeg"
	"io"
	"net/http"
	"regexp"
	"strconv"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/gorilla/websocket"
)

const interactiveHeader = "X-AutoHub-Interactive"
const interactiveVersion = "1"
const previewLimit = 512 << 10
const previewLease = 15 * time.Second
const frameAge = 4 * time.Second

var interactiveID = regexp.MustCompile(`^[a-f0-9]{32}$`)

type frameInfo struct {
	ID       string `json:"id"`
	Width    int    `json:"width"`
	Height   int    `json:"height"`
	Rotation int    `json:"rotation"`
	at       time.Time
}

type preview struct {
	id      string
	expires time.Time
	latest  frameInfo
	recent  []frameInfo
	image   []byte
	message string
}

type interactivePeer struct {
	socket  *websocket.Conn
	preview *preview
}

type receiverConn struct {
	conn    *websocket.Conn
	writeMu sync.Mutex
}

func (rc *receiverConn) writeJSON(v any, timeout time.Duration) error {
	rc.writeMu.Lock()
	defer rc.writeMu.Unlock()
	_ = rc.conn.SetWriteDeadline(time.Now().Add(timeout))
	return rc.conn.WriteJSON(v)
}

func (rc *receiverConn) writePing(timeout time.Duration) error {
	rc.writeMu.Lock()
	defer rc.writeMu.Unlock()
	return rc.conn.WriteControl(websocket.PingMessage, nil, time.Now().Add(timeout))
}

func (rc *receiverConn) close() error {
	rc.writeMu.Lock()
	defer rc.writeMu.Unlock()
	return rc.conn.Close()
}

type interactiveStore struct {
	sync.Mutex
	peers           map[string]*interactivePeer
	waiting         map[string]*intervention
	receiverClients map[string]*receiverConn
}

func noStore(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	c.Header("X-Content-Type-Options", "nosniff")
}

func (s *interactiveStore) connect(device string, conn *websocket.Conn, capable bool) {
	s.Lock()
	defer s.Unlock()
	if s.peers == nil {
		s.peers = make(map[string]*interactivePeer)
	}
	if old := s.peers[device]; old != nil && old.socket != conn {
		if old.preview != nil {
			old.preview.image = nil
		}
		_ = old.socket.Close()
	}
	delete(s.peers, device)
	if capable {
		s.peers[device] = &interactivePeer{socket: conn}
	}
}
func (s *interactiveStore) disconnect(device string, conn *websocket.Conn) {
	s.Lock()
	defer s.Unlock()
	if p := s.peers[device]; p != nil && p.socket == conn {
		if p.preview != nil {
			p.preview.image = nil
		}
		delete(s.peers, device)
	}
}
func (s *interactiveStore) supports(device string) bool {
	s.Lock()
	defer s.Unlock()
	return s.peers[device] != nil
}
func (s *interactiveStore) previewID(device string, conn *websocket.Conn) string {
	s.Lock()
	defer s.Unlock()
	p := s.peers[device]
	if p == nil || p.socket != conn || p.preview == nil || !time.Now().Before(p.preview.expires) {
		return ""
	}
	return p.preview.id
}

func (s *server) startPreview(c *gin.Context) {
	noStore(c)
	device := c.Param("device")
	s.interactive.Lock()
	defer s.interactive.Unlock()
	peer := s.interactive.peers[device]
	if peer == nil {
		fail(c, 409, "设备离线或需升级 Android AutoHub")
		return
	}
	if peer.preview != nil && time.Now().Before(peer.preview.expires) {
		fail(c, 409, "设备已有预览窗口，请关闭原窗口后重试")
		return
	}
	now := time.Now()
	count := 0
	for _, p := range s.interactive.peers {
		if p.preview != nil && now.Before(p.preview.expires) {
			count++
		}
	}
	if count >= 16 {
		fail(c, 429, "预览窗口过多，请稍后重试")
		return
	}
	if peer.preview != nil {
		peer.preview.image = nil
	}
	v := &preview{id: randomID(), expires: now.Add(previewLease)}
	peer.preview = v
	s.interactive.expirePreview(device, v)
	c.JSON(201, gin.H{"id": v.id})
}

// The expiry timer also releases frame bytes when a browser disappears without sending DELETE.
func (s *interactiveStore) expirePreview(device string, v *preview) {
	time.AfterFunc(time.Until(v.expires), func() {
		s.Lock()
		defer s.Unlock()
		p := s.peers[device]
		if p == nil || p.preview != v {
			return
		}
		if time.Now().Before(v.expires) {
			s.expirePreview(device, v)
			return
		}
		p.preview = nil
	})
}

func (s *server) endPreview(c *gin.Context) {
	noStore(c)
	s.interactive.Lock()
	defer s.interactive.Unlock()
	if p := s.interactive.peers[c.Param("device")]; p != nil && p.preview != nil && p.preview.id == c.Param("preview") {
		p.preview.image = nil
		p.preview = nil
	}
	c.Status(204)
}

func (s *server) readPreview(c *gin.Context) {
	noStore(c)
	s.interactive.Lock()
	p := s.interactive.peers[c.Param("device")]
	if p == nil || p.preview == nil || p.preview.id != c.Param("preview") || !time.Now().Before(p.preview.expires) {
		s.interactive.Unlock()
		fail(c, 410, "预览已断开，请重新打开")
		return
	}
	v := p.preview
	v.expires = time.Now().Add(previewLease)
	info, body, message := v.latest, v.image, v.message
	s.interactive.Unlock()
	if message != "" {
		c.Header("X-AutoHub-Frame-Warning", "capture")
		if len(body) == 0 {
			c.JSON(202, gin.H{"message": message})
			return
		}
	}
	if len(body) == 0 {
		c.JSON(202, gin.H{"message": "等待设备画面"})
		return
	}
	if time.Since(info.at) > frameAge {
		c.JSON(202, gin.H{"message": "当前画面已过期，正在等待设备更新"})
		return
	}
	if c.Query("after") == info.ID {
		c.Status(204)
		return
	}
	c.Header("X-AutoHub-Frame", info.ID)
	c.Header("X-AutoHub-Width", strconv.Itoa(info.Width))
	c.Header("X-AutoHub-Height", strconv.Itoa(info.Height))
	c.Header("X-AutoHub-Rotation", strconv.Itoa(info.Rotation))
	c.Data(200, "image/jpeg", body)
}

func (s *server) finishPreview(c *gin.Context) {
	noStore(c)
	device, id := c.GetString("device"), c.Param("preview")
	now := time.Now()
	s.interactive.Lock()
	p := s.interactive.peers[device]
	var v *preview
	if p != nil {
		v = p.preview
	}
	ok := v != nil && v.id == id && now.Before(v.expires) && (v.latest.at.IsZero() || now.Sub(v.latest.at) >= 450*time.Millisecond)
	s.interactive.Unlock()
	if !ok {
		fail(c, 409, "预览不可用或上传过快")
		return
	}
	var img []byte
	var info frameInfo
	if c.ContentType() == "image/jpeg" {
		var err error
		img, err = io.ReadAll(http.MaxBytesReader(c.Writer, c.Request.Body, previewLimit))
		cfg, decodeErr := jpeg.DecodeConfig(bytes.NewReader(img))
		info.ID = randomID()
		info.Width, _ = strconv.Atoi(c.GetHeader("X-AutoHub-Width"))
		info.Height, _ = strconv.Atoi(c.GetHeader("X-AutoHub-Height"))
		info.Rotation, err = parseRotation(c.GetHeader("X-AutoHub-Rotation"), err)
		if err != nil || decodeErr != nil || cfg.Width < 1 || cfg.Height < 1 || cfg.Width > 1280 || cfg.Height > 1280 || info.Width < cfg.Width || info.Height < cfg.Height || info.Width > 8192 || info.Height > 8192 {
			fail(c, 400, "设备预览画面无效")
			return
		}
	} else if c.ContentType() != "application/json" {
		fail(c, 415, "画面格式不受支持")
		return
	}
	s.interactive.Lock()
	defer s.interactive.Unlock()
	if s.interactive.peers[device] != p || p.preview != v || !time.Now().Before(v.expires) || (!v.latest.at.IsZero() && time.Since(v.latest.at) < 450*time.Millisecond) {
		fail(c, 409, "预览不可用或上传过快")
		return
	}
	if img == nil {
		v.message = "无法抓取设备画面，请检查 Shizuku 或当前页面的截图限制"
		v.latest, v.image, v.recent = frameInfo{}, nil, nil
	} else {
		info.at = time.Now()
		v.latest, v.image, v.message = info, img, ""
		v.recent = append(v.recent, info)
		if len(v.recent) > 8 {
			v.recent = v.recent[len(v.recent)-8:]
		}
	}
	c.Status(204)
}

func parseRotation(value string, prior error) (int, error) {
	if prior != nil {
		return 0, prior
	}
	n, err := strconv.Atoi(value)
	if err != nil || n < 0 || n > 3 {
		return 0, fmt.Errorf("invalid rotation")
	}
	return n, nil
}

func (s *server) recordPreviewGesture(c *gin.Context) {
	noStore(c)
	var in struct {
		Frame            string `json:"frameId"`
		Kind             string `json:"kind"`
		X, Y, EndX, EndY *float64
		Duration         int
	}
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 2048)
	unit := func(x *float64) bool { return x != nil && *x >= 0 && *x <= 1 }
	if c.ShouldBindJSON(&in) != nil || !unit(in.X) || !unit(in.Y) || (in.Kind != "tap" && in.Kind != "swipe") ||
		in.Kind == "swipe" && (!unit(in.EndX) || !unit(in.EndY) || in.Duration < 100 || in.Duration > 1200) {
		fail(c, 400, "仅支持有效的点击或滑动操作")
		return
	}
	device := c.Param("device")
	s.interactive.Lock()
	peer := s.interactive.peers[device]
	var frame *frameInfo
	now := time.Now()
	if peer != nil && peer.preview != nil && peer.preview.id == c.Param("preview") && now.Before(peer.preview.expires) {
		latest := peer.preview.latest
		for _, candidate := range peer.preview.recent {
			if candidate.ID == in.Frame && now.Sub(candidate.at) <= frameAge && candidate.Width == latest.Width &&
				candidate.Height == latest.Height && candidate.Rotation == latest.Rotation {
				match := candidate
				frame = &match
				break
			}
		}
	}
	s.interactive.Unlock()
	if frame == nil {
		fail(c, 409, "画面已变化，等待新画面后再操作")
		return
	}
	pixel := func(v float64, n int) int { return min(n-1, int(v*float64(n))) }
	payload := remoteActionPayload{Action: "click", X: pixel(*in.X, frame.Width), Y: pixel(*in.Y, frame.Height), Frame: frame}
	if in.Kind == "swipe" {
		payload.Action = "swipe"
		payload.EndX = pixel(*in.EndX, frame.Width)
		payload.EndY = pixel(*in.EndY, frame.Height)
		payload.DurationMs = in.Duration
	}
	if err := s.executeRemoteActionSync(c.Request.Context(), device, payload); err != nil {
		fail(c, 409, err.Error())
		return
	}
	c.JSON(200, gin.H{"frameId": frame.ID})
}
