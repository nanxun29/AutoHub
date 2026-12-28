package main

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/gorilla/websocket"
)

const (
	remoteActionCapabilityHeader = "X-AutoHub-Remote-Action"
	remoteActionTimeout          = 15 * time.Second
)

type remoteActionPayload struct {
	Action     string     `json:"action"`
	Frame      *frameInfo `json:"frame,omitempty"`
	X          int        `json:"x"`
	Y          int        `json:"y"`
	EndX       int        `json:"endX"`
	EndY       int        `json:"endY"`
	Text       string     `json:"text,omitempty"`
	KeyCode    int        `json:"keyCode,omitempty"`
	Package    string     `json:"package,omitempty"`
	DurationMs int        `json:"durationMs,omitempty"`
	Op         string     `json:"op,omitempty"`
	Selector   string     `json:"selector,omitempty"`
	JS         string     `json:"js,omitempty"`
	Keyword    string     `json:"keyword,omitempty"`
	Index      int        `json:"index,omitempty"`
	Command     string     `json:"command,omitempty"`
	TimeoutSec  int        `json:"timeoutSec,omitempty"`
	Width       int        `json:"width,omitempty"`
	Height      int        `json:"height,omitempty"`
	Orientation string     `json:"orientation,omitempty"`
}

type remoteActionResult struct {
	OK    bool   `json:"ok"`
	Error string `json:"error,omitempty"`
	Data  string `json:"data,omitempty"`
}

type remoteActionEnvelope struct {
	ID     string              `json:"id"`
	Cancel bool                `json:"cancel,omitempty"`
	Action remoteActionPayload `json:"action"`
}

type remoteActionRequest struct {
	id    string
	reply chan remoteActionResult
}

type remoteActionPeer struct {
	socket    *websocket.Conn
	send      chan remoteActionEnvelope
	done      chan struct{}
	mu        sync.Mutex
	pending   map[string]*remoteActionRequest
	exclusive *remoteActionRequest
}

type remoteActionStore struct {
	sync.Mutex
	peers map[string]*remoteActionPeer
}

func (s *remoteActionStore) connect(device string, socket *websocket.Conn, supported bool) *remoteActionPeer {
	s.Lock()
	defer s.Unlock()
	if s.peers == nil {
		s.peers = make(map[string]*remoteActionPeer)
	}
	if old := s.peers[device]; old != nil {
		select {
		case <-old.done:
		default:
			close(old.done)
		}
		delete(s.peers, device)
	}
	if !supported {
		return nil
	}
	peer := &remoteActionPeer{
		socket:  socket,
		send:    make(chan remoteActionEnvelope, 16),
		done:    make(chan struct{}),
		pending: make(map[string]*remoteActionRequest),
	}
	s.peers[device] = peer
	return peer
}

func (s *remoteActionStore) disconnect(device string, socket *websocket.Conn) {
	s.Lock()
	defer s.Unlock()
	if peer := s.peers[device]; peer != nil && peer.socket == socket {
		select {
		case <-peer.done:
		default:
			close(peer.done)
		}
		delete(s.peers, device)
	}
}

func (s *remoteActionStore) supports(device string) bool {
	s.Lock()
	defer s.Unlock()
	return s.peers[device] != nil
}

func validateRemoteAction(a *remoteActionPayload) error {
	a.Action = strings.ToLower(strings.TrimSpace(a.Action))
	switch a.Action {
	case "click":
		if a.X < 0 || a.Y < 0 || a.X > 8192 || a.Y > 8192 {
			return badRequest("点击坐标超出有效范围")
		}
	case "swipe":
		if a.X < 0 || a.Y < 0 || a.EndX < 0 || a.EndY < 0 || a.X > 8192 || a.Y > 8192 || a.EndX > 8192 || a.EndY > 8192 {
			return badRequest("滑动坐标超出有效范围")
		}
		if a.DurationMs <= 0 {
			a.DurationMs = 300
		}
		a.DurationMs = clampInt(a.DurationMs, 100, 5000)
	case "input":
		a.Text = strings.TrimSpace(a.Text)
		if a.Text == "" || len([]rune(a.Text)) > 500 {
			return badRequest("输入文本不能为空且不超过 500 字")
		}
		if a.X < 0 || a.Y < 0 || a.X > 8192 || a.Y > 8192 {
			return badRequest("输入框坐标超出有效范围")
		}
	case "key":
		if a.KeyCode <= 0 || a.KeyCode > 350 {
			return badRequest("无效的 Android 按键码")
		}
	case "startapp", "stopapp":
		a.Package = strings.TrimSpace(a.Package)
		if !validAndroidPackage(a.Package) {
			return badRequest("无效的 Android 包名")
		}
		if a.Action == "startapp" {
			a.Action = "startApp"
		} else {
			a.Action = "stopApp"
		}
	case "sleep":
		if a.DurationMs <= 0 {
			a.DurationMs = 1000
		}
		a.DurationMs = clampInt(a.DurationMs, 100, 5000)
	case "webview_dom":
		a.Keyword = strings.TrimSpace(a.Keyword)
		a.Package = strings.TrimSpace(a.Package)
	case "webview_action":
		a.Op = strings.ToLower(strings.TrimSpace(a.Op))
		if a.Op == "" {
			a.Op = "click"
		}
		if a.Op != "click" && a.Op != "input" && a.Op != "exists" && a.Op != "eval" {
			return badRequest("不支持的 WebView 操作类型")
		}
		if len(a.Selector) > 1000 || len(a.Text) > 2000 || len(a.JS) > 8192 {
			return badRequest("WebView 操作参数过长")
		}
	case "shell":
		a.Command = strings.TrimSpace(a.Command)
		if a.Command == "" || len(a.Command) > 2000 {
			return badRequest("Shell 命令不能为空且不超过 2000 字符")
		}
		if a.TimeoutSec < 0 {
			a.TimeoutSec = 0
		}
	case "set_display":
		if a.Width <= 0 {
			a.Width = 720
		}
		if a.Height <= 0 {
			a.Height = 1280
		}
		if a.Width < 360 || a.Width > 2160 || a.Height < 640 || a.Height > 3840 {
			return badRequest("目标分辨率超出有效范围")
		}
		a.Orientation = strings.ToLower(strings.TrimSpace(a.Orientation))
		if a.Orientation == "" {
			a.Orientation = "landscape"
		}
	case "reset_display":
	default:
		return badRequest(fmt.Sprintf("不支持的远程操作类型：%s", a.Action))
	}
	return nil
}

func (s *remoteActionStore) dispatch(ctx context.Context, device string, action remoteActionPayload) (remoteActionResult, error) {
	if err := validateRemoteAction(&action); err != nil {
		return remoteActionResult{}, err
	}
	s.Lock()
	peer := s.peers[device]
	s.Unlock()
	if peer == nil {
		return remoteActionResult{}, errors.New("设备离线或尚未升级到支持远程操控的 APK 版本")
	}

	req := &remoteActionRequest{
		id:    randomID(),
		reply: make(chan remoteActionResult, 1),
	}
	isShell := action.Action == "shell"
	peer.mu.Lock()
	if !isShell && peer.exclusive != nil {
		peer.mu.Unlock()
		return remoteActionResult{}, errors.New("设备正在执行上一条远程操作，请稍候")
	}
	if isShell && len(peer.pending) >= 16 {
		peer.mu.Unlock()
		return remoteActionResult{}, errors.New("并发 Shell 数量已达上限，请稍候")
	}
	if peer.pending == nil {
		peer.pending = make(map[string]*remoteActionRequest)
	}
	peer.pending[req.id] = req
	if !isShell {
		peer.exclusive = req
	}
	peer.mu.Unlock()

	sent := false
	completed := false
	defer func() {
		peer.mu.Lock()
		delete(peer.pending, req.id)
		if peer.exclusive == req {
			peer.exclusive = nil
		}
		peer.mu.Unlock()
		if sent && !completed {
			select {
			case peer.send <- remoteActionEnvelope{ID: req.id, Cancel: true}:
			default:
			}
		}
	}()

	env := remoteActionEnvelope{ID: req.id, Action: action}
	var timeoutCh <-chan time.Time
	if isShell {
		if action.TimeoutSec > 0 {
			timer := time.NewTimer(time.Duration(action.TimeoutSec+10) * time.Second)
			defer timer.Stop()
			timeoutCh = timer.C
		}
	} else {
		timer := time.NewTimer(remoteActionTimeout)
		defer timer.Stop()
		timeoutCh = timer.C
	}

	sendCh := peer.send
	for {
		select {
		case sendCh <- env:
			sent = true
			sendCh = nil
		case res := <-req.reply:
			completed = true
			return res, nil
		case <-ctx.Done():
			return remoteActionResult{}, ctx.Err()
		case <-peer.done:
			return remoteActionResult{}, errors.New("设备连接已断开")
		case <-timeoutCh:
			return remoteActionResult{}, errors.New("等待真机执行操作超时")
		}
	}
}

func (s *remoteActionStore) finish(device, id string, res remoteActionResult) bool {
	s.Lock()
	peer := s.peers[device]
	s.Unlock()
	if peer == nil {
		return false
	}
	peer.mu.Lock()
	req := peer.pending[id]
	peer.mu.Unlock()
	if req == nil {
		return false
	}
	select {
	case req.reply <- res:
		return true
	default:
		return false
	}
}

func (s *server) finishRemoteAction(c *gin.Context) {
	noStore(c)
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 1<<20)
	var res remoteActionResult
	if c.ShouldBindJSON(&res) != nil {
		res = remoteActionResult{OK: false, Error: "设备返回的操作结果格式无效"}
	}
	if !s.remoteActions.finish(c.GetString("device"), c.Param("id"), res) {
		c.Status(http.StatusNotFound)
		return
	}
	c.Status(http.StatusNoContent)
}

func (s *server) ensureDeviceOnline(ctx context.Context, deviceID string) error {
	var device Device
	if err := s.db.WithContext(ctx).First(&device, "id = ? AND revoked = false", deviceID).Error; err != nil {
		return errors.New("指定的设备不存在")
	}
	if !available(device) {
		return errors.New("设备当前离线")
	}
	return nil
}

func (s *server) ensureDeviceIdle(ctx context.Context, deviceID string) error {
	if err := s.ensureDeviceOnline(ctx, deviceID); err != nil {
		return err
	}
	var active int64
	if err := s.db.WithContext(ctx).Model(&Run{}).Where("device_id = ? AND status IN ?", deviceID,
		busyStatuses).Count(&active).Error; err != nil {
		return err
	}
	if active > 0 {
		return errors.New("设备正在执行自动化任务，请等待任务结束或停止后再操作")
	}
	return nil
}

func (s *server) captureWidgetSnapshotSync(ctx context.Context, deviceID string) (*widgetSnapshotData, error) {
	if err := s.ensureDeviceIdle(ctx, deviceID); err != nil {
		return nil, err
	}
	store := &s.widgets
	store.Lock()
	peer := store.peers[deviceID]
	if peer == nil {
		store.Unlock()
		return nil, errors.New(widgetUpgradeMessage)
	}
	now := time.Now()
	if peer.snapshot != nil && now.Before(peer.snapshot.deadline) && peer.snapshot.result == nil {
		store.Unlock()
		return nil, errors.New("设备已有进行中的控件抓取请求，请稍后重试")
	}
	snapshot := &widgetSnapshot{id: randomID(), key: randomID(), deadline: now.Add(widgetSnapshotTTL)}
	peer.snapshot = snapshot
	snapshotID := snapshot.id
	store.Unlock()

	defer func() {
		store.Lock()
		if current := store.peers[deviceID]; current != nil && current.snapshot != nil && current.snapshot.id == snapshotID {
			current.snapshot = nil
		}
		store.Unlock()
	}()

	ticker := time.NewTicker(250 * time.Millisecond)
	defer ticker.Stop()
	timeout := time.NewTimer(widgetSnapshotTTL)
	defer timeout.Stop()

	for {
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-timeout.C:
			store.Lock()
			cur := store.lookup(deviceID, snapshotID)
			sent := cur != nil && cur.sent
			store.Unlock()
			if !sent {
				return nil, errors.New("抓取真机控件树超时（指令未能下发到设备，请确认手机端 WebSocket 在线）")
			}
			return nil, errors.New("抓取真机控件树超时（已下发但 30 秒内未收到回传，请确认手机亮屏且 Shizuku/Root 已授权，或尝试改用 capture_ocr）")
		case <-ticker.C:
			store.Lock()
			cur := store.lookup(deviceID, snapshotID)
			var data *widgetSnapshotData
			if cur != nil {
				data = cur.result
			}
			store.Unlock()
			if cur == nil {
				return nil, errors.New("控件抓取请求已中断")
			}
			if data != nil {
				if data.Error != "" {
					return nil, errors.New(data.Error)
				}
				return data, nil
			}
		}
	}
}

func (s *server) captureOcrSnapshotSync(ctx context.Context, deviceID string) (*ocrSnapshotData, error) {
	if err := s.ensureDeviceIdle(ctx, deviceID); err != nil {
		return nil, err
	}
	store := &s.ocr
	store.Lock()
	peer := store.peers[deviceID]
	if peer == nil {
		store.Unlock()
		return nil, errors.New("设备离线或尚未升级到支持 OCR 实时测试的 APK")
	}
	now := time.Now()
	if peer.snapshot != nil && now.Before(peer.snapshot.deadline) && peer.snapshot.result == nil {
		store.Unlock()
		return nil, errors.New("设备正在进行文字识别测试，请稍候")
	}
	snapshot := &ocrSnapshot{id: randomID(), key: randomID(), deadline: now.Add(ocrSnapshotTTL)}
	peer.snapshot = snapshot
	snapshotID := snapshot.id
	store.Unlock()

	defer func() {
		store.Lock()
		if current := store.peers[deviceID]; current != nil && current.snapshot != nil && current.snapshot.id == snapshotID {
			current.snapshot = nil
		}
		store.Unlock()
	}()

	ticker := time.NewTicker(250 * time.Millisecond)
	defer ticker.Stop()
	timeout := time.NewTimer(25 * time.Second)
	defer timeout.Stop()

	for {
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-timeout.C:
			return nil, errors.New("抓取真机 OCR 快照超时")
		case <-ticker.C:
			store.Lock()
			cur := store.lookup(deviceID, snapshotID)
			var data *ocrSnapshotData
			if cur != nil {
				data = cur.result
			}
			store.Unlock()
			if cur == nil {
				return nil, errors.New("OCR 抓取请求已中断")
			}
			if data != nil {
				if data.Error != "" {
					return nil, errors.New(data.Error)
				}
				return data, nil
			}
		}
	}
}

func (s *server) listLauncherAppsSync(ctx context.Context, deviceID string) (launcherResult, error) {
	var device Device
	if err := s.db.WithContext(ctx).First(&device, "id = ? AND revoked = false", deviceID).Error; err != nil {
		return launcherResult{}, errors.New("指定的设备不存在")
	}
	if !available(device) {
		return launcherResult{}, errors.New("设备当前离线")
	}
	value, ok := s.launchers.Load(deviceID)
	if !ok {
		return launcherResult{}, errors.New("设备未连接或不支持读取应用列表")
	}
	peer := value.(*launcherPeer)
	req := &launcherRequest{id: randomID(), reply: make(chan launcherResult, 1)}
	if !peer.pending.CompareAndSwap(nil, req) {
		return launcherResult{}, errors.New("设备正在读取应用列表，请稍后重试")
	}
	defer peer.pending.CompareAndSwap(req, nil)

	timer := time.NewTimer(15 * time.Second)
	defer timer.Stop()
	sendCh := peer.send
	for {
		select {
		case sendCh <- req.id:
			sendCh = nil
		case result := <-req.reply:
			if result.Error {
				return launcherResult{}, errors.New("设备无法读取应用列表")
			}
			return result, nil
		case <-ctx.Done():
			return launcherResult{}, ctx.Err()
		case <-peer.done:
			return launcherResult{}, errors.New("设备连接已断开")
		case <-timer.C:
			return launcherResult{}, errors.New("获取应用列表超时")
		}
	}
}

func (s *server) executeRemoteActionWithData(ctx context.Context, deviceID string, action remoteActionPayload) (string, error) {
	act := strings.ToLower(strings.TrimSpace(action.Action))
	if act == "shell" || act == "set_display" || act == "reset_display" {
		if err := s.ensureDeviceOnline(ctx, deviceID); err != nil {
			return "", err
		}
	} else {
		if err := s.ensureDeviceIdle(ctx, deviceID); err != nil {
			return "", err
		}
	}
	res, err := s.remoteActions.dispatch(ctx, deviceID, action)
	if err != nil {
		return "", err
	}
	if !res.OK {
		if strings.TrimSpace(res.Error) != "" {
			return "", errors.New(res.Error)
		}
		return "", errors.New("真机执行操作失败")
	}
	return res.Data, nil
}

func (s *server) executeRemoteActionSync(ctx context.Context, deviceID string, action remoteActionPayload) error {
	_, err := s.executeRemoteActionWithData(ctx, deviceID, action)
	return err
}

func (s *server) controlDeviceDisplay(c *gin.Context) {
	noStore(c)
	deviceID := strings.TrimSpace(c.Param("device"))
	var input struct {
		Op          string `json:"op"` // "set_16_9" | "reset"
		Width       int    `json:"width"`
		Height      int    `json:"height"`
		Orientation string `json:"orientation"`
	}
	_ = c.ShouldBindJSON(&input)
	op := strings.ToLower(strings.TrimSpace(input.Op))
	if op == "" {
		op = "reset"
	}
	var payload remoteActionPayload
	if op == "set_16_9" || op == "set_display" {
		payload = remoteActionPayload{
			Action:      "set_display",
			Width:       input.Width,
			Height:      input.Height,
			Orientation: input.Orientation,
		}
	} else {
		payload = remoteActionPayload{Action: "reset_display"}
	}
	data, err := s.executeRemoteActionWithData(c.Request.Context(), deviceID, payload)
	if err != nil {
		fail(c, 400, err.Error())
		return
	}
	c.JSON(200, gin.H{"ok": true, "op": op, "data": data})
}

func (s *server) captureWebViewDom(c *gin.Context) {
	noStore(c)
	deviceID := strings.TrimSpace(c.Param("device"))
	var input struct {
		Keyword string `json:"keyword"`
		Package string `json:"package"`
	}
	_ = c.ShouldBindJSON(&input)
	data, err := s.executeRemoteActionWithData(c.Request.Context(), deviceID, remoteActionPayload{
		Action:  "webview_dom",
		Keyword: strings.TrimSpace(input.Keyword),
		Package: strings.TrimSpace(input.Package),
	})
	if err != nil {
		fail(c, 400, err.Error())
		return
	}
	if strings.TrimSpace(data) == "" {
		c.JSON(200, gin.H{"elements": []any{}})
		return
	}
	c.Data(200, "application/json; charset=utf-8", []byte(data))
}
