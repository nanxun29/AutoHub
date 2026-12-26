package main

import (
	"bytes"
	"errors"
	"image/png"
	"net/http"
	"regexp"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

const qrLimit = 192 << 10
const maxInterventionBody = 270 << 10

var verificationCode = regexp.MustCompile(`^[a-zA-Z0-9]{1,32}$`)

type interventionView struct {
	ID       string    `json:"id"`
	RunID    string    `json:"runId"`
	Mode     string    `json:"mode"`
	Prompt   string    `json:"prompt"`
	State    string    `json:"state"`
	Delivery string    `json:"delivery,omitempty"`
	Expires  time.Time `json:"expiresAt"`
	QR       bool      `json:"qr"`
	Result   string    `json:"result,omitempty"`
	Busy     bool      `json:"busy"`
}
type intervention struct {
	interventionView
	device, receiver, token, tokenHash, completedAction string
	image                                               []byte
	action                                              *interactiveAction
}
type interactiveAction struct {
	ID       string     `json:"id"`
	TTL      int64      `json:"ttlMs"`
	Kind     string     `json:"kind"`
	Text     string     `json:"text,omitempty"`
	X        float64    `json:"x"`
	Y        float64    `json:"y"`
	EndX     float64    `json:"endX"`
	EndY     float64    `json:"endY"`
	Duration int        `json:"duration"`
	Frame    *frameInfo `json:"frame,omitempty"`
	expires  time.Time
	session  string
	sent     bool
}

func (w *intervention) view() interventionView {
	v := w.interventionView
	v.Busy = w.action != nil
	return v
}
func (w *intervention) close(state string) {
	w.State, w.token, w.Result = state, "", ""
	w.image, w.action = nil, nil
}
func (w *intervention) refresh(now time.Time) {
	if (w.State == "pending" || w.State == "submitted" || w.State == "notified") && !now.Before(w.Expires) {
		w.close("expired")
		if w.Delivery == "queued" {
			w.Delivery = "failed"
		}
	} else if w.action != nil && !now.Before(w.action.expires) {
		if w.State == "submitted" {
			w.close("failed")
			w.Result = "设备未确认处理结果"
		} else {
			w.action = nil
			w.Result = "设备未确认操作"
		}
	}
}
func (s *interactiveStore) cancelRun(id string, includeNotifications bool) {
	s.Lock()
	defer s.Unlock()
	s.cancelRunLocked(id, includeNotifications)
}

func (s *interactiveStore) cancelRunLocked(id string, includeNotifications bool) {
	for _, w := range s.waiting {
		if w.RunID == id && (w.State == "pending" || w.State == "submitted" || (includeNotifications && w.State == "notified")) {
			w.close("cancelled")
		}
	}
}

func (s *server) createIntervention(c *gin.Context) {
	noStore(c)
	var input struct {
		ID       string `json:"id"`
		RunID    string `json:"runId"`
		Mode     string `json:"mode"`
		Prompt   string `json:"prompt"`
		Receiver string `json:"receiverId"`
		Seconds  int    `json:"seconds"`
		Image    []byte `json:"image"`
	}
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, maxInterventionBody)
	if c.ShouldBindJSON(&input) != nil {
		fail(c, 400, "人工处理请求无效")
		return
	}
	device := c.GetString("device")
	input.Prompt = redactGlobalSecrets(c.Request.Context(), s.db, strings.TrimSpace(input.Prompt))
	if !interactiveID.MatchString(input.ID) || !interactiveID.MatchString(input.RunID) || len(input.Prompt) > 1200 || input.Seconds < 30 || input.Seconds > 600 || (input.Mode != "code" && input.Mode != "manual" && input.Mode != "notify") {
		fail(c, 400, "人工处理参数无效")
		return
	}
	if len(input.Image) > 0 {
		cfg, err := png.DecodeConfig(bytes.NewReader(input.Image))
		if err != nil || len(input.Image) > qrLimit || cfg.Width < 1 || cfg.Height < 1 || cfg.Width > 1024 || cfg.Height > 1024 {
			fail(c, 400, "二维码图片无效或超限")
			return
		}
	}
	if (input.Mode == "notify" && len(input.Image) == 0) || (len(input.Image) > 0 && input.Receiver == "") || (input.Mode == "code" && len(input.Image) > 0) {
		fail(c, 400, "二维码通知配置无效")
		return
	}
	var receiver notificationReceiver
	if input.Receiver != "" {
		err := s.receiverDB().First(&receiver, "id = ?", input.Receiver).Error
		if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
			internal(c, err)
			return
		}
	}
	var run Run
	if report(c, s.db.Select("id", "status").First(&run, "id = ? AND device_id = ?", input.RunID, device).Error) {
		return
	}
	if run.Status != "running" {
		fail(c, 409, "批次未在运行")
		return
	}
	now := time.Now()
	w := &intervention{interventionView: interventionView{ID: input.ID, RunID: run.ID, Mode: input.Mode, Prompt: input.Prompt, State: "pending", Expires: now.Add(time.Duration(input.Seconds) * time.Second), QR: len(input.Image) > 0}, device: device, receiver: receiver.ID, image: input.Image}
	if input.Mode == "notify" {
		w.State = "notified"
	}
	if input.Receiver != "" {
		w.Delivery = "failed"
	}
	if receiver.ID != "" {
		w.Delivery = "queued"
		if input.Mode != "notify" {
			w.token = randomID() + randomID()
			w.tokenHash = digest(w.token)
		}
	}
	st := &s.interactive
	st.Lock()
	if previous := st.waiting[w.ID]; previous != nil {
		previous.refresh(now)
		view := previous.view()
		st.Unlock()
		if previous.device != device || view.RunID != run.ID {
			fail(c, 404, "人工请求不存在")
			return
		}
		c.JSON(200, view)
		return
	}
	if st.peers[device] == nil {
		st.Unlock()
		fail(c, 409, "设备连接不可用")
		return
	}
	if s.db.Select("status").First(&run, "id = ?", input.RunID).Error != nil || run.Status != "running" {
		st.Unlock()
		fail(c, 409, "批次未在运行")
		return
	}
	if receiver.ID != "" {
		var current notificationReceiver
		if s.receiverDB().First(&current, "id = ?", receiver.ID).Error != nil || current.Credential != receiver.Credential || current.URL != receiver.URL {
			st.Unlock()
			fail(c, 409, "通知接收端已变更")
			return
		}
	}
	for _, existing := range st.waiting {
		existing.refresh(now)
		if existing.device == device && (existing.State == "pending" || existing.State == "submitted" || (w.QR && existing.State == "notified" && existing.QR)) {
			if existing.State == "notified" {
				existing.close("cancelled")
			} else {
				st.Unlock()
				fail(c, 409, "设备已有人工处理请求")
				return
			}
		}
	}
	if len(st.waiting) >= 256 {
		st.Unlock()
		fail(c, 429, "人工处理请求过多")
		return
	}
	if st.waiting == nil {
		st.waiting = make(map[string]*intervention)
	}
	st.waiting[w.ID] = w
	view := w.view()
	st.Unlock()
	id := w.ID
	time.AfterFunc(time.Until(w.Expires), func() {
		st.Lock()
		defer st.Unlock()
		if item := st.waiting[id]; item != nil {
			item.refresh(time.Now())
		}
	})
	time.AfterFunc(time.Until(w.Expires.Add(30*time.Second)), func() { st.Lock(); defer st.Unlock(); delete(st.waiting, id) })
	if receiver.Transport == "webhook" {
		go s.deliverWebhook(receiver, w.ID)
	} else if receiver.Transport == "clawbot" {
		go s.deliverClawbot(receiver, w.ID)
	}
	c.JSON(201, view)
}

func (s *server) listInterventions(c *gin.Context) {
	noStore(c)
	s.interactive.Lock()
	defer s.interactive.Unlock()
	var current, qr, recent *interventionView
	for _, w := range s.interactive.waiting {
		if w.device != c.Param("device") {
			continue
		}
		w.refresh(time.Now())
		view := w.view()
		if w.State == "pending" || w.State == "submitted" {
			current = &view
		}
		if len(w.image) > 0 && (qr == nil || view.Expires.After(qr.Expires)) {
			qr = &view
		}
		if w.State == "applied" || w.State == "failed" || w.State == "expired" || w.State == "cancelled" {
			if recent == nil || view.Expires.After(recent.Expires) {
				recent = &view
			}
		}
	}
	c.JSON(200, gin.H{"current": current, "qr": qr, "recent": recent})
}
func (s *server) interventionImage(c *gin.Context) {
	noStore(c)
	s.interactive.Lock()
	var img []byte
	if w := s.interactive.waiting[c.Param("id")]; w != nil {
		w.refresh(time.Now())
		img = w.image
	}
	s.interactive.Unlock()
	if len(img) == 0 {
		fail(c, 404, "二维码已失效")
		return
	}
	c.Data(200, "image/png", img)
}

func (s *server) resolveIntervention(c *gin.Context) {
	noStore(c)
	session, _ := c.Cookie("autohub_session")
	admin := equal(session, s.sessionToken())
	token, hasBearer := strings.CutPrefix(c.GetHeader("Authorization"), "Bearer ")
	if !admin && (!hasBearer || len(token) != 64) {
		fail(c, 401, "人工处理凭证无效")
		return
	}
	var input struct {
		Action string `json:"action"`
		Code   string `json:"code"`
	}
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 1024)
	if c.ShouldBindJSON(&input) != nil || (input.Action != "code" && input.Action != "continue") || (input.Action == "code" && !verificationCode.MatchString(input.Code)) || (input.Action == "continue" && input.Code != "") {
		fail(c, 400, "请输入 1 至 32 位英文字母或数字，或确认继续")
		return
	}
	s.interactive.Lock()
	defer s.interactive.Unlock()
	w := s.interactive.waiting[c.Param("id")]
	if w == nil || (!admin && !equal(w.tokenHash, digest(token))) {
		fail(c, 404, "人工请求不存在")
		return
	}
	status, errMsg := s.resolveInterventionLocked(w, input.Action, input.Code, admin)
	if status != 202 {
		fail(c, status, errMsg)
		return
	}
	c.JSON(202, w.view())
}

func (s *server) resolveInterventionLocked(w *intervention, action, code string, allowContinueOnCode bool) (int, string) {
	w.refresh(time.Now())
	if w.State == "expired" || w.State == "cancelled" {
		return 410, "人工请求已失效"
	}
	if w.State != "pending" || w.action != nil {
		return 409, "请求已提交或正在处理，请稍后重试"
	}
	if (action == "code" && w.Mode != "code") || (action == "continue" && w.Mode == "code" && !allowContinueOnCode) {
		return 400, "该节点不接受此种处理方式"
	}
	w.State, w.token, w.Result = "submitted", "", ""
	w.action = &interactiveAction{ID: randomID(), Kind: action, Text: code, expires: time.Now().Add(20 * time.Second)}
	s.interactive.expireAction(w)
	return 202, ""
}

func (s *server) controlIntervention(c *gin.Context) {
	noStore(c)
	var input struct {
		Preview  string  `json:"previewId"`
		Frame    string  `json:"frameId"`
		Kind     string  `json:"kind"`
		Text     string  `json:"text"`
		X        float64 `json:"x"`
		Y        float64 `json:"y"`
		EndX     float64 `json:"endX"`
		EndY     float64 `json:"endY"`
		Duration int     `json:"duration"`
	}
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 2048)
	if c.ShouldBindJSON(&input) != nil {
		fail(c, 400, "操作无效")
		return
	}
	unit := func(n float64) bool { return n >= 0 && n <= 1 }
	switch input.Kind {
	case "tap":
		if !unit(input.X) || !unit(input.Y) {
			fail(c, 400, "点击坐标无效")
			return
		}
	case "swipe":
		if !unit(input.X) || !unit(input.Y) || !unit(input.EndX) || !unit(input.EndY) || input.Duration < 100 || input.Duration > 1200 {
			fail(c, 400, "滑动参数无效")
			return
		}
	case "text":
		if len(input.Text) == 0 || len(input.Text) > 128 || strings.ContainsAny(input.Text, "\r\n\x00") {
			fail(c, 400, "请输入 1 至 128 字节的单行文本")
			return
		}
	default:
		fail(c, 400, "不支持此操作")
		return
	}
	s.interactive.Lock()
	defer s.interactive.Unlock()
	w := s.interactive.waiting[c.Param("id")]
	if w == nil {
		fail(c, 404, "人工请求不存在")
		return
	}
	now := time.Now()
	w.refresh(now)
	p := s.interactive.peers[w.device]
	if w.State != "pending" || p == nil || p.preview == nil || p.preview.id != input.Preview || !now.Before(p.preview.expires) {
		fail(c, 409, "人工接管已结束或预览不可用")
		return
	}
	if w.action != nil {
		fail(c, 409, "请等待上一个操作完成")
		return
	}
	var frame *frameInfo
	for _, f := range p.preview.recent {
		if f.ID == input.Frame && now.Sub(f.at) <= frameAge && f.Rotation == p.preview.latest.Rotation && f.Width == p.preview.latest.Width && f.Height == p.preview.latest.Height {
			frame = &f
			break
		}
	}
	if frame == nil {
		fail(c, 409, "画面已过期或已旋转，请在新画面上操作")
		return
	}
	w.action = &interactiveAction{ID: randomID(), Kind: input.Kind, Text: input.Text, X: input.X, Y: input.Y, EndX: input.EndX, EndY: input.EndY, Duration: input.Duration, Frame: frame, expires: frame.at.Add(frameAge), session: input.Preview}
	w.Result = ""
	s.interactive.expireAction(w)
	c.JSON(202, w.view())
}

// Release request text even when the device stops polling or never claims it.
func (s *interactiveStore) expireAction(w *intervention) {
	id, expires := w.action.ID, w.action.expires
	time.AfterFunc(time.Until(expires), func() {
		s.Lock()
		defer s.Unlock()
		if s.waiting[w.ID] == w && w.action != nil && w.action.ID == id {
			w.refresh(time.Now())
		}
	})
}

func (s *server) pollIntervention(c *gin.Context) {
	noStore(c)
	s.interactive.Lock()
	defer s.interactive.Unlock()
	w := s.interactive.waiting[c.Param("id")]
	device := c.GetString("device")
	if w == nil || w.device != device {
		fail(c, 404, "人工请求已失效")
		return
	}
	now := time.Now()
	w.refresh(now)
	if w.State != "pending" && w.State != "submitted" {
		fail(c, 410, "人工请求已结束")
		return
	}
	if w.action == nil || w.action.sent {
		c.Status(204)
		return
	}
	if w.action.session != "" {
		p := s.interactive.peers[device]
		if p == nil || p.preview == nil || p.preview.id != w.action.session || !now.Before(p.preview.expires) || p.preview.latest.ID == "" {
			w.action = nil
			w.Result = "预览已关闭"
			c.Status(204)
			return
		}
		latest := p.preview.latest
		expected := w.action.Frame
		if expected == nil || latest.Width != expected.Width || latest.Height != expected.Height || latest.Rotation != expected.Rotation {
			w.action = nil
			w.Result = "画面已经旋转，请重新操作"
			c.Status(204)
			return
		}
	}
	// Claim before sending. A lost reply may time out, but can never cause a duplicate injection.
	action := *w.action
	action.TTL = min(action.expires.Sub(now), w.Expires.Sub(now)).Milliseconds()
	w.action.sent, w.action.Text = true, ""
	c.JSON(200, action)
}
func (s *server) finishIntervention(c *gin.Context) {
	noStore(c)
	var input struct {
		ID     string `json:"actionId"`
		OK     bool   `json:"ok"`
		Cancel bool   `json:"cancel"`
	}
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 1024)
	if c.ShouldBindJSON(&input) != nil {
		fail(c, 400, "设备处理结果无效")
		return
	}
	s.interactive.Lock()
	defer s.interactive.Unlock()
	w := s.interactive.waiting[c.Param("id")]
	if w == nil || w.device != c.GetString("device") {
		fail(c, 404, "人工请求已失效")
		return
	}
	w.refresh(time.Now())
	if w.State == "applied" && !input.Cancel && input.OK && w.completedAction == input.ID && input.ID != "" {
		c.Status(204)
		return
	}
	if w.State != "pending" && w.State != "submitted" {
		fail(c, 410, "人工请求已结束")
		return
	}
	if input.Cancel {
		w.close("cancelled")
		c.Status(204)
		return
	}
	if w.action == nil || w.action.ID != input.ID || !w.action.sent {
		fail(c, 409, "操作已失效")
		return
	}
	if w.State == "submitted" {
		if input.OK {
			w.completedAction = input.ID
			w.close("applied")
		} else {
			code := w.action.Kind == "code"
			w.close("failed")
			if code {
				w.Result = "设备未能输入验证码，请检查输入焦点或键盘"
			} else {
				w.Result = "设备未能确认继续"
			}
		}
	} else {
		w.action = nil
		if !input.OK {
			w.Result = "设备未能执行操作，画面可能已变化"
		}
	}
	c.Status(204)
}
