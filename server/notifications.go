package main

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/gin-gonic/gin"
	"github.com/gorilla/websocket"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

type notificationReceiver struct {
	ID                               string `gorm:"primaryKey"`
	Name, Transport, URL, Credential string
	UpdatedAt                        time.Time
}

type receiverView struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	Transport string `json:"transport"`
	Origin    string `json:"origin,omitempty"`
	Connected bool   `json:"connected"`
	Status    string `json:"status,omitempty"`
	Account   string `json:"account,omitempty"`
	LastError string `json:"lastError,omitempty"`
}

func (s *server) receiverDB() *gorm.DB {
	return s.db.Session(&gorm.Session{Logger: logger.Default.LogMode(logger.Silent)})
}
func (s *server) receiverView(r notificationReceiver) receiverView {
	if r.Transport == "clawbot" {
		sess, _ := s.loadClawbotSession(r.ID)
		status, connected, account, lastErr := clawbotSessionStatus(sess)
		return receiverView{ID: r.ID, Name: r.Name, Transport: r.Transport, Connected: connected, Status: status, Account: account, LastError: lastErr}
	}
	u, _ := url.Parse(r.URL)
	origin := ""
	if u != nil && u.Host != "" {
		origin = u.Scheme + "://" + u.Host
	}
	s.interactive.Lock()
	defer s.interactive.Unlock()
	return receiverView{ID: r.ID, Name: r.Name, Transport: r.Transport, Origin: origin, Connected: s.interactive.receiverClients[r.ID] != nil}
}
func (s *server) listReceivers(c *gin.Context) {
	noStore(c)
	var receivers []notificationReceiver
	if s.receiverDB().Order("name,id").Find(&receivers).Error != nil {
		fail(c, 500, "无法读取通知接收端")
		return
	}
	out := make([]receiverView, 0, len(receivers))
	for _, r := range receivers {
		out = append(out, s.receiverView(r))
	}
	c.JSON(200, out)
}
func (s *server) hmacCredential(r notificationReceiver) string {
	mac := hmac.New(sha256.New, s.key.Seed())
	_, _ = mac.Write([]byte("AutoHub webhook v1\x00" + r.ID + "\x00" + r.Credential))
	return hex.EncodeToString(mac.Sum(nil))
}
func (s *server) saveReceiver(c *gin.Context) {
	noStore(c)
	var input struct {
		Name, Transport, URL string
		Rotate               bool
	}
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 8192)
	if c.ShouldBindJSON(&input) != nil {
		fail(c, 400, "接收端配置无效")
		return
	}
	input.Name = strings.TrimSpace(input.Name)
	if input.Name == "" || utf8.RuneCountInString(input.Name) > 80 || strings.ContainsAny(input.Name, "\r\n") || (input.Transport != "webhook" && input.Transport != "websocket" && input.Transport != "clawbot") {
		fail(c, 400, "请填写名称和通知方式")
		return
	}
	id := c.Param("receiver")
	var r notificationReceiver
	if id != "" {
		if report(c, s.receiverDB().First(&r, "id = ?", id).Error) {
			return
		}
	} else {
		r.ID = randomID()
	}
	previous := r
	rotate := input.Transport != "clawbot" && (input.Rotate || r.Credential == "" || r.Transport != input.Transport)
	invalidate := rotate || r.Transport != input.Transport || (input.URL != "" && r.URL != input.URL)
	if input.Transport == "webhook" {
		if input.URL == "" {
			input.URL = r.URL
		}
		u, err := validateWebhookURL(input.URL)
		if err != nil {
			fail(c, 400, "Webhook 须使用公网 HTTPS，或部署显式放行的内网地址")
			return
		}
		r.URL = u.String()
	} else {
		r.URL = ""
	}
	r.Name, r.Transport = input.Name, input.Transport
	secret := ""
	if r.Transport == "clawbot" {
		r.Credential = ""
	} else if rotate {
		secret = randomID() + randomID()
		if r.Transport == "websocket" {
			r.Credential = digest(secret)
		} else {
			r.Credential = secret
			secret = s.hmacCredential(r)
		}
	}
	db := s.receiverDB()
	var err error
	if id == "" {
		err = db.Transaction(func(tx *gorm.DB) error {
			if err := tx.Exec("SELECT pg_advisory_xact_lock(760320)").Error; err != nil {
				return err
			}
			var count int64
			if err := tx.Model(&notificationReceiver{}).Count(&count).Error; err != nil {
				return err
			}
			if count >= 64 {
				return fmt.Errorf("receiver limit")
			}
			return tx.Create(&r).Error
		})
	} else {
		s.interactive.Lock()
		update := db.Model(&notificationReceiver{}).Where("id = ? AND updated_at = ?", id, previous.UpdatedAt).Updates(map[string]any{"name": r.Name, "transport": r.Transport, "url": r.URL, "credential": r.Credential})
		if update.Error == nil && update.RowsAffected == 1 && invalidate {
			if previous.Transport == "clawbot" && r.Transport != "clawbot" {
				s.clawbot.stopPoller(id)
				_ = db.Delete(&clawbotSession{}, "receiver_id = ?", id).Error
			}
			s.interactive.invalidateReceiverLocked(id)
		}
		s.interactive.Unlock()
		err = update.Error
		if err == nil && update.RowsAffected != 1 {
			fail(c, 409, "接收端已变更，请刷新后重试")
			return
		}
	}
	if err != nil {
		fail(c, 409, "无法保存接收端，请检查名称是否重复及数量限制")
		return
	}
	c.JSON(200, gin.H{"receiver": s.receiverView(r), "secret": secret})
}
func (s *interactiveStore) invalidateReceiverLocked(id string) {
	if conn := s.receiverClients[id]; conn != nil {
		_ = conn.Close()
		delete(s.receiverClients, id)
	}
	for _, w := range s.waiting {
		if w.receiver == id {
			w.receiver, w.token, w.tokenHash, w.Delivery = "", "", "", "failed"
		}
	}
}
func (s *server) deleteReceiver(c *gin.Context) {
	noStore(c)
	id := c.Param("receiver")
	s.interactive.Lock()
	err := s.receiverDB().Delete(&notificationReceiver{}, "id = ?", id).Error
	if err == nil {
		s.clawbot.stopPoller(id)
		s.interactive.invalidateReceiverLocked(id)
	}
	s.interactive.Unlock()
	if report(c, err) {
		return
	}
	c.Status(204)
}

func (s *server) testReceiver(c *gin.Context) {
	noStore(c)
	id := c.Param("receiver")
	var r notificationReceiver
	if report(c, s.receiverDB().First(&r, "id = ?", id).Error) {
		return
	}
	switch r.Transport {
	case "clawbot":
		sess, err := s.loadClawbotSession(r.ID)
		if err != nil {
			internal(c, err)
			return
		}
		if sess == nil || sess.BotToken == "" {
			fail(c, 409, "尚未扫码绑定微信 ClawBot")
			return
		}
		if sess.ContextToken == "" {
			fail(c, 409, "尚未激活会话，请先在微信中向机器人发送任意一条消息")
			return
		}
		ctx, cancel := context.WithTimeout(c.Request.Context(), 12*time.Second)
		defer cancel()
		if err := s.ensureClawbotManager().sendText(ctx, *sess, "【AutoHub 测试通知】微信 ClawBot 通道连接正常。"); err != nil {
			s.setClawbotError(r.ID, err.Error())
			fail(c, 502, err.Error())
			return
		}
		if sess.LastError != "" {
			s.setClawbotError(r.ID, "")
		}
		c.JSON(200, gin.H{"ok": true, "message": "测试消息已发送到微信"})
	case "websocket":
		s.interactive.Lock()
		conn := s.interactive.receiverClients[r.ID]
		s.interactive.Unlock()
		if conn == nil {
			fail(c, 409, "WebSocket 接收端当前未连接")
			return
		}
		event := notificationEvent{
			ID:      randomID(),
			Type:    "test",
			Prompt:  "AutoHub WebSocket 测试通知",
			Expires: time.Now().Add(time.Minute),
			Mode:    "notify",
		}
		_ = conn.SetWriteDeadline(time.Now().Add(4 * time.Second))
		if err := conn.WriteJSON(event); err != nil {
			fail(c, 502, "推送测试消息失败，连接可能已断开")
			return
		}
		c.JSON(200, gin.H{"ok": true, "message": "测试消息已推送到 WebSocket 接收端"})
	case "webhook":
		u, err := validateWebhookURL(r.URL)
		if err != nil {
			fail(c, 400, "Webhook URL 无效")
			return
		}
		event := notificationEvent{
			ID:      randomID(),
			Type:    "test",
			Prompt:  "AutoHub Webhook 测试通知",
			Expires: time.Now().Add(time.Minute),
			Mode:    "notify",
		}
		raw, _ := json.Marshal(event)
		ctx, cancel := context.WithTimeout(c.Request.Context(), 8*time.Second)
		defer cancel()
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, u.String(), bytes.NewReader(raw))
		if err != nil {
			fail(c, 400, "无法构造 Webhook 请求")
			return
		}
		ts := strconv.FormatInt(time.Now().Unix(), 10)
		secret, _ := hex.DecodeString(s.hmacCredential(r))
		mac := hmac.New(sha256.New, secret)
		_, _ = mac.Write([]byte(ts + "\n"))
		_, _ = mac.Write(raw)
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-AutoHub-Timestamp", ts)
		req.Header.Set("X-AutoHub-Signature", "sha256="+hex.EncodeToString(mac.Sum(nil)))
		resp, err := webhookClient(u).Do(req)
		if err != nil {
			fail(c, 502, "Webhook 请求失败："+err.Error())
			return
		}
		_ = resp.Body.Close()
		if resp.StatusCode < 200 || resp.StatusCode >= 300 {
			fail(c, 502, fmt.Sprintf("Webhook 返回 HTTP %d", resp.StatusCode))
			return
		}
		c.JSON(200, gin.H{"ok": true, "message": fmt.Sprintf("Webhook 响应正常（HTTP %d）", resp.StatusCode)})
	default:
		fail(c, 400, "不支持的通知方式")
	}
}

type notificationEvent struct {
	ID       string    `json:"eventId"`
	Type     string    `json:"type"`
	Device   string    `json:"deviceId"`
	Run      string    `json:"runId"`
	Prompt   string    `json:"prompt"`
	Expires  time.Time `json:"expiresAt"`
	Image    []byte    `json:"imagePngBase64,omitempty"`
	Callback string    `json:"callbackPath,omitempty"`
	Token    string    `json:"callbackToken,omitempty"`
	Mode     string    `json:"mode"`
}

func (w *intervention) notification(now time.Time) (notificationEvent, bool) {
	w.refresh(now)
	if w.State != "pending" && w.State != "notified" {
		return notificationEvent{}, false
	}
	event := notificationEvent{ID: w.ID, Type: "intervention.requested", Device: w.device, Run: w.RunID, Prompt: w.Prompt, Expires: w.Expires, Mode: w.Mode, Image: w.image}
	if w.QR {
		event.Type = "qr.available"
	}
	if w.token != "" {
		event.Callback = "/api/v1/interventions/" + w.ID + "/resolve"
		event.Token = w.token
	}
	return event, true
}

func (s *server) receiverSocket(c *gin.Context) {
	noStore(c)
	id := c.Param("receiver")
	token, ok := strings.CutPrefix(c.GetHeader("Authorization"), "Bearer ")
	var r notificationReceiver
	if !ok || len(token) != 64 || s.receiverDB().First(&r, "id = ? AND transport = 'websocket'", id).Error != nil || !equal(r.Credential, digest(token)) {
		fail(c, 401, "通知接收端凭证无效")
		return
	}
	upgrader := websocket.Upgrader{CheckOrigin: func(req *http.Request) bool { return req.Header.Get("Origin") == "" }}
	conn, err := upgrader.Upgrade(c.Writer, c.Request, nil)
	if err != nil {
		return
	}
	defer conn.Close()
	st := &s.interactive
	st.Lock()
	if st.receiverClients == nil {
		st.receiverClients = make(map[string]*websocket.Conn)
	}
	// Recheck under the connection lock so credential rotation cannot leave an old connection active.
	var current notificationReceiver
	if s.receiverDB().First(&current, "id = ? AND transport = 'websocket'", id).Error != nil || current.Credential != r.Credential {
		st.Unlock()
		return
	}
	if old := st.receiverClients[id]; old != nil {
		_ = old.Close()
	}
	st.receiverClients[id] = conn
	st.Unlock()
	defer func() {
		st.Lock()
		defer st.Unlock()
		if st.receiverClients[id] == conn {
			delete(st.receiverClients, id)
		}
	}()
	conn.SetReadLimit(1024)
	_ = conn.SetReadDeadline(time.Now().Add(25 * time.Second))
	conn.SetPongHandler(func(string) error { return conn.SetReadDeadline(time.Now().Add(25 * time.Second)) })
	done := make(chan struct{})
	go func() {
		defer close(done)
		for {
			if _, _, err := conn.ReadMessage(); err != nil {
				return
			}
		}
	}()
	pulse := time.NewTicker(500 * time.Millisecond)
	defer pulse.Stop()
	heartbeat := time.NewTicker(8 * time.Second)
	defer heartbeat.Stop()
	sent := map[string]bool{}
	for {
		st.Lock()
		events := []notificationEvent{}
		live := map[string]bool{}
		for id, w := range st.waiting {
			if w.receiver != r.ID {
				continue
			}
			if e, ok := w.notification(time.Now()); ok {
				live[id] = true
				if !sent[id] {
					events = append(events, e)
				}
			}
		}
		st.Unlock()
		for id := range sent {
			if !live[id] {
				delete(sent, id)
			}
		}
		for _, e := range events {
			if !time.Now().Before(e.Expires) {
				continue
			}
			_ = conn.SetWriteDeadline(time.Now().Add(4 * time.Second))
			if conn.WriteJSON(e) != nil {
				return
			}
			sent[e.ID] = true
			s.notificationDelivery(e.ID, r.ID, "sent")
		}
		select {
		case <-done:
			return
		case <-c.Request.Context().Done():
			return
		case <-pulse.C:
		case <-heartbeat.C:
			if conn.WriteControl(websocket.PingMessage, nil, time.Now().Add(3*time.Second)) != nil {
				return
			}
		}
	}
}

var webhookSlots = make(chan struct{}, 8)

func (s *server) notificationDelivery(eventID, receiver, state string) {
	s.interactive.Lock()
	defer s.interactive.Unlock()
	if w := s.interactive.waiting[eventID]; w != nil && w.receiver == receiver {
		w.Delivery = state
	}
}
func (s *server) deliverWebhook(r notificationReceiver, id string) {
	for _, delay := range []time.Duration{0, 2 * time.Second, 6 * time.Second} {
		time.Sleep(delay)
		webhookSlots <- struct{}{}
		deliver := s.sendWebhook(r, id)
		<-webhookSlots
		if deliver {
			return
		}
	}
	s.notificationDelivery(id, r.ID, "failed")
}
func (s *server) sendWebhook(r notificationReceiver, id string) bool {
	s.interactive.Lock()
	w := s.interactive.waiting[id]
	if w == nil || w.receiver != r.ID {
		s.interactive.Unlock()
		return true
	}
	event, ok := w.notification(time.Now())
	s.interactive.Unlock()
	if !ok {
		return true
	}
	u, err := validateWebhookURL(r.URL)
	if err != nil {
		return false
	}
	ctx, cancel := context.WithDeadline(context.Background(), event.Expires)
	defer cancel()
	raw, err := json.Marshal(event)
	if err != nil {
		return false
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, u.String(), bytes.NewReader(raw))
	if err != nil {
		return false
	}
	ts := strconv.FormatInt(time.Now().Unix(), 10)
	secret, _ := hex.DecodeString(s.hmacCredential(r))
	mac := hmac.New(sha256.New, secret)
	_, _ = mac.Write([]byte(ts + "\n"))
	_, _ = mac.Write(raw)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-AutoHub-Timestamp", ts)
	req.Header.Set("X-AutoHub-Signature", "sha256="+hex.EncodeToString(mac.Sum(nil)))
	client := webhookClient(u)
	response, err := client.Do(req)
	if err != nil {
		return false
	}
	_ = response.Body.Close()
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		return false
	}
	s.notificationDelivery(id, r.ID, "sent")
	return true
}

func webhookAuthority(u *url.URL) string {
	port := u.Port()
	if port == "" {
		if u.Scheme == "https" {
			port = "443"
		} else {
			port = "80"
		}
	}
	return net.JoinHostPort(strings.TrimSuffix(strings.ToLower(u.Hostname()), "."), port)
}
func webhookLAN(authority string) bool {
	for _, v := range strings.Split(os.Getenv("AUTOHUB_WEBHOOK_LAN_ALLOW"), ",") {
		if strings.EqualFold(strings.TrimSpace(v), authority) {
			return true
		}
	}
	return false
}
func validateWebhookURL(value string) (*url.URL, error) {
	u, err := url.Parse(strings.TrimSpace(value))
	if err != nil || len(value) > 2048 || u.User != nil || u.Fragment != "" || u.Opaque != "" || u.Hostname() == "" || strings.Contains(u.Hostname(), "%") ||
		(u.Scheme != "https" && !(u.Scheme == "http" && webhookLAN(webhookAuthority(u)))) {
		return nil, fmt.Errorf("webhook URL not permitted")
	}
	if port := u.Port(); port != "" {
		n, e := strconv.Atoi(port)
		if e != nil || n < 1 || n > 65535 {
			return nil, fmt.Errorf("invalid webhook port")
		}
	}
	if ip, e := netip.ParseAddr(u.Hostname()); e == nil && !webhookIP(ip, webhookLAN(webhookAuthority(u)), u.Scheme == "https") {
		return nil, fmt.Errorf("webhook IP not permitted")
	}
	return u, nil
}

var blockedWebhookNetworks = []netip.Prefix{
	netip.MustParsePrefix("0.0.0.0/8"), netip.MustParsePrefix("100.64.0.0/10"), netip.MustParsePrefix("192.0.0.0/24"), netip.MustParsePrefix("192.0.2.0/24"),
	netip.MustParsePrefix("192.88.99.0/24"), netip.MustParsePrefix("198.18.0.0/15"), netip.MustParsePrefix("198.51.100.0/24"), netip.MustParsePrefix("203.0.113.0/24"), netip.MustParsePrefix("240.0.0.0/4"),
	netip.MustParsePrefix("2001::/23"), netip.MustParsePrefix("2001:db8::/32"), netip.MustParsePrefix("2002::/16"), netip.MustParsePrefix("3fff::/20"),
}
var globalV6 = netip.MustParsePrefix("2000::/3")

func webhookIP(ip netip.Addr, lan, secure bool) bool {
	ip = ip.Unmap()
	if !ip.IsGlobalUnicast() || ip.IsLoopback() || ip.IsLinkLocalUnicast() || ip.Zone() != "" {
		return false
	}
	if ip.IsPrivate() {
		return lan
	}
	if !secure || (ip.Is6() && !globalV6.Contains(ip)) {
		return false
	}
	for _, network := range blockedWebhookNetworks {
		if network.Contains(ip) {
			return false
		}
	}
	return true
}
func webhookClient(u *url.URL) *http.Client {
	authority := webhookAuthority(u)
	transport := &http.Transport{DisableKeepAlives: true, TLSHandshakeTimeout: 3 * time.Second, ResponseHeaderTimeout: 4 * time.Second,
		DialContext: func(ctx context.Context, network, address string) (net.Conn, error) {
			host, port, err := net.SplitHostPort(address)
			if err != nil || net.JoinHostPort(strings.TrimSuffix(strings.ToLower(host), "."), port) != authority {
				return nil, fmt.Errorf("webhook dial target not permitted")
			}
			ips, err := net.DefaultResolver.LookupNetIP(ctx, "ip", host)
			if err != nil {
				return nil, err
			}
			for _, ip := range ips {
				if !webhookIP(ip, webhookLAN(authority), u.Scheme == "https") {
					return nil, fmt.Errorf("webhook resolved to restricted address")
				}
			}
			dialer := net.Dialer{Timeout: 2 * time.Second}
			for _, ip := range ips {
				if conn, e := dialer.DialContext(ctx, network, net.JoinHostPort(ip.String(), port)); e == nil {
					return conn, nil
				}
			}
			return nil, fmt.Errorf("webhook destination unavailable")
		},
	}
	return &http.Client{Transport: transport, Timeout: 6 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
}
