package main

import (
	"bytes"
	"context"
	"crypto/aes"
	"crypto/md5"
	"crypto/rand"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

const (
	clawbotDefaultBaseURL = "https://ilinkai.weixin.qq.com"
	clawbotDefaultCDNBase = "https://novac2c.cdn.weixin.qq.com/c2c"
	clawbotChannelVersion = "2.0.0"
)

type clawbotSession struct {
	ReceiverID   string `gorm:"primaryKey"`
	BaseURL      string
	BotToken     string
	BotID        string
	UserID       string
	ContextToken string
	UpdatesBuf   string
	LastError    string
	UpdatedAt    time.Time
}

type clawbotQRState struct {
	receiverID string
	expires    time.Time
}

type clawbotManager struct {
	mu            sync.Mutex
	pollers       map[string]context.CancelFunc
	qrCache       map[string]clawbotQRState
	apiBase       string
	cdnBase       string
	allowTestHTTP bool
	httpClient    *http.Client
	pollClient    *http.Client
}

func newClawbotManager() *clawbotManager {
	return &clawbotManager{
		pollers:    make(map[string]context.CancelFunc),
		qrCache:    make(map[string]clawbotQRState),
		apiBase:    clawbotDefaultBaseURL,
		cdnBase:    clawbotDefaultCDNBase,
		httpClient: &http.Client{Timeout: 15 * time.Second},
		pollClient: &http.Client{Timeout: 50 * time.Second},
	}
}

func (m *clawbotManager) defaultBaseURL() string {
	if m != nil && m.apiBase != "" {
		return strings.TrimRight(m.apiBase, "/")
	}
	return clawbotDefaultBaseURL
}

func (m *clawbotManager) defaultCDNBase() string {
	if m != nil && m.cdnBase != "" {
		return strings.TrimRight(m.cdnBase, "/")
	}
	return clawbotDefaultCDNBase
}

func (m *clawbotManager) validateBaseURL(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return m.defaultBaseURL(), nil
	}
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" || u.User != nil || u.Fragment != "" {
		return "", fmt.Errorf("invalid clawbot base url")
	}
	if !m.allowTestHTTP {
		host := strings.ToLower(u.Hostname())
		if u.Scheme != "https" || (host != "ilinkai.weixin.qq.com" && !strings.HasSuffix(host, ".weixin.qq.com")) {
			return "", fmt.Errorf("untrusted clawbot base url")
		}
	} else if u.Scheme != "http" && u.Scheme != "https" {
		return "", fmt.Errorf("invalid clawbot scheme")
	}
	return strings.TrimRight(u.Scheme+"://"+u.Host+u.Path, "/"), nil
}

func (m *clawbotManager) startAll(s *server) {
	if m == nil || s.db == nil {
		return
	}
	var sessions []clawbotSession
	if err := s.receiverDB().Where("bot_token <> ''").Find(&sessions).Error; err != nil {
		log.Printf("clawbot load sessions: %v", err)
		return
	}
	for _, sess := range sessions {
		m.startPoller(s, sess.ReceiverID)
	}
}

func (m *clawbotManager) startPoller(s *server, receiverID string) {
	if m == nil {
		return
	}
	m.mu.Lock()
	if cancel := m.pollers[receiverID]; cancel != nil {
		cancel()
	}
	ctx, cancel := context.WithCancel(context.Background())
	m.pollers[receiverID] = cancel
	m.mu.Unlock()
	go m.pollLoop(ctx, s, receiverID)
}

func (m *clawbotManager) stopPoller(receiverID string) {
	if m == nil {
		return
	}
	m.mu.Lock()
	if cancel := m.pollers[receiverID]; cancel != nil {
		cancel()
		delete(m.pollers, receiverID)
	}
	for qrID, state := range m.qrCache {
		if state.receiverID == receiverID {
			delete(m.qrCache, qrID)
		}
	}
	m.mu.Unlock()
}

func (m *clawbotManager) stopAll() {
	if m == nil {
		return
	}
	m.mu.Lock()
	for id, cancel := range m.pollers {
		cancel()
		delete(m.pollers, id)
	}
	m.mu.Unlock()
}

func maskClawbotUser(userID string) string {
	userID = strings.TrimSpace(userID)
	if userID == "" {
		return ""
	}
	runes := []rune(userID)
	if len(runes) <= 8 {
		return userID
	}
	return string(runes[:4]) + "…" + string(runes[len(runes)-4:])
}

func clawbotSessionStatus(sess *clawbotSession) (status string, connected bool, account string, lastError string) {
	if sess == nil || sess.BotToken == "" {
		return "unbound", false, "", ""
	}
	account = maskClawbotUser(sess.UserID)
	if sess.ContextToken == "" {
		return "waiting_message", false, account, sess.LastError
	}
	return "ready", true, account, sess.LastError
}

func randomWeChatUIN() string {
	var b [4]byte
	_, _ = rand.Read(b[:])
	n := binary.BigEndian.Uint32(b[:])
	return base64.StdEncoding.EncodeToString([]byte(strconv.FormatUint(uint64(n), 10)))
}

func (m *clawbotManager) setHeaders(req *http.Request, token string) {
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-WECHAT-UIN", randomWeChatUIN())
	if token != "" {
		req.Header.Set("AuthorizationType", "ilink_bot_token")
		req.Header.Set("Authorization", "Bearer "+token)
	}
}

type clawbotQRResponse struct {
	QRCode           string `json:"qrcode"`
	QRCodeImgContent string `json:"qrcode_img_content"`
}

type clawbotQRStatusResponse struct {
	Status      string `json:"status"`
	BotToken    string `json:"bot_token"`
	ILinkBotID  string `json:"ilink_bot_id"`
	ILinkUserID string `json:"ilink_user_id"`
	BaseURL     string `json:"baseurl"`
}

type clawbotTextItem struct {
	Text string `json:"text"`
}

type clawbotCDNMedia struct {
	EncryptQueryParam string `json:"encrypt_query_param"`
	AESKey            string `json:"aes_key"`
	EncryptType       int    `json:"encrypt_type"`
}

type clawbotImageItem struct {
	Media   clawbotCDNMedia `json:"media"`
	MidSize int             `json:"mid_size"`
}

type clawbotMessageItem struct {
	Type      int               `json:"type"`
	TextItem  *clawbotTextItem  `json:"text_item,omitempty"`
	ImageItem *clawbotImageItem `json:"image_item,omitempty"`
}

type clawbotInboundMessage struct {
	FromUserID   string               `json:"from_user_id"`
	ContextToken string               `json:"context_token"`
	MessageType  int                  `json:"message_type"`
	ItemList     []clawbotMessageItem `json:"item_list"`
}

type clawbotGetUpdatesResponse struct {
	Ret          int                     `json:"ret"`
	ErrCode      int                     `json:"errcode"`
	ErrMsg       string                  `json:"errmsg"`
	Msgs         []clawbotInboundMessage `json:"msgs"`
	GetUpdatesBuf string                 `json:"get_updates_buf"`
}

type clawbotUploadURLResponse struct {
	Ret           int    `json:"ret"`
	ErrMsg        string `json:"errmsg"`
	UploadParam   string `json:"upload_param"`
	UploadFullURL string `json:"upload_full_url"`
}

func (s *server) ensureClawbotManager() *clawbotManager {
	if s.clawbot == nil {
		s.clawbot = newClawbotManager()
	}
	return s.clawbot
}

func (s *server) loadClawbotSession(receiverID string) (*clawbotSession, error) {
	var sess clawbotSession
	err := s.receiverDB().First(&sess, "receiver_id = ?", receiverID).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &sess, nil
}

func (s *server) setClawbotError(receiverID, msg string) {
	if len(msg) > 240 {
		msg = msg[:240]
	}
	_ = s.receiverDB().Model(&clawbotSession{}).Where("receiver_id = ?", receiverID).
		Updates(map[string]any{"last_error": msg, "updated_at": time.Now()}).Error
}

func (s *server) clawbotCreateQR(c *gin.Context) {
	noStore(c)
	id := c.Param("receiver")
	var r notificationReceiver
	if report(c, s.receiverDB().First(&r, "id = ? AND transport = 'clawbot'", id).Error) {
		return
	}
	m := s.ensureClawbotManager()
	endpoint := m.defaultBaseURL() + "/ilink/bot/get_bot_qrcode?bot_type=3"
	req, err := http.NewRequestWithContext(c.Request.Context(), http.MethodGet, endpoint, nil)
	if err != nil {
		internal(c, err)
		return
	}
	m.setHeaders(req, "")
	resp, err := m.httpClient.Do(req)
	if err != nil {
		fail(c, 502, "无法连接微信 ClawBot 服务")
		return
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		fail(c, 502, "获取微信登录二维码失败")
		return
	}
	var payload clawbotQRResponse
	if err := json.NewDecoder(io.LimitReader(resp.Body, 64<<10)).Decode(&payload); err != nil || payload.QRCode == "" || payload.QRCodeImgContent == "" {
		fail(c, 502, "微信登录二维码响应无效")
		return
	}
	now := time.Now()
	m.mu.Lock()
	for k, v := range m.qrCache {
		if !now.Before(v.expires) {
			delete(m.qrCache, k)
		}
	}
	m.qrCache[payload.QRCode] = clawbotQRState{receiverID: id, expires: now.Add(10 * time.Minute)}
	m.mu.Unlock()
	c.JSON(200, gin.H{"qrId": payload.QRCode, "qrContent": payload.QRCodeImgContent})
}

func (s *server) clawbotPollQR(c *gin.Context) {
	noStore(c)
	id := c.Param("receiver")
	qrID := c.Param("qrId")
	var r notificationReceiver
	if report(c, s.receiverDB().First(&r, "id = ? AND transport = 'clawbot'", id).Error) {
		return
	}
	m := s.ensureClawbotManager()
	m.mu.Lock()
	state, ok := m.qrCache[qrID]
	m.mu.Unlock()
	if !ok || state.receiverID != id || !time.Now().Before(state.expires) {
		fail(c, 404, "登录二维码已过期，请重新获取")
		return
	}
	endpoint := m.defaultBaseURL() + "/ilink/bot/get_qrcode_status?qrcode=" + url.QueryEscape(qrID)
	req, err := http.NewRequestWithContext(c.Request.Context(), http.MethodGet, endpoint, nil)
	if err != nil {
		internal(c, err)
		return
	}
	m.setHeaders(req, "")
	req.Header.Set("iLink-App-ClientVersion", "1")
	resp, err := m.httpClient.Do(req)
	if err != nil {
		fail(c, 502, "查询微信扫码状态失败")
		return
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		fail(c, 502, "微信扫码状态接口异常")
		return
	}
	var payload clawbotQRStatusResponse
	if err := json.NewDecoder(io.LimitReader(resp.Body, 64<<10)).Decode(&payload); err != nil || payload.Status == "" {
		fail(c, 502, "微信扫码状态响应无效")
		return
	}
	if payload.Status == "expired" {
		m.mu.Lock()
		delete(m.qrCache, qrID)
		m.mu.Unlock()
		c.JSON(200, gin.H{"status": "expired"})
		return
	}
	if payload.Status == "confirmed" {
		if payload.BotToken == "" || payload.ILinkUserID == "" {
			fail(c, 502, "微信授权凭证不完整")
			return
		}
		baseURL, err := m.validateBaseURL(payload.BaseURL)
		if err != nil {
			fail(c, 502, "微信返回的服务地址不受信任")
			return
		}
		sess := clawbotSession{
			ReceiverID:   id,
			BaseURL:      baseURL,
			BotToken:     payload.BotToken,
			BotID:        payload.ILinkBotID,
			UserID:       payload.ILinkUserID,
			ContextToken: "",
			UpdatesBuf:   "",
			LastError:    "",
			UpdatedAt:    time.Now(),
		}
		if err := s.receiverDB().Clauses(clause.OnConflict{
			Columns:   []clause.Column{{Name: "receiver_id"}},
			DoUpdates: clause.AssignmentColumns([]string{"base_url", "bot_token", "bot_id", "user_id", "context_token", "updates_buf", "last_error", "updated_at"}),
		}).Create(&sess).Error; err != nil {
			internal(c, err)
			return
		}
		m.mu.Lock()
		delete(m.qrCache, qrID)
		m.mu.Unlock()
		m.startPoller(s, id)
		c.JSON(200, gin.H{"status": "confirmed", "account": maskClawbotUser(payload.ILinkUserID)})
		return
	}
	c.JSON(200, gin.H{"status": payload.Status})
}

func (s *server) clawbotUnbind(c *gin.Context) {
	noStore(c)
	id := c.Param("receiver")
	var r notificationReceiver
	if report(c, s.receiverDB().First(&r, "id = ? AND transport = 'clawbot'", id).Error) {
		return
	}
	s.interactive.Lock()
	err := s.receiverDB().Delete(&clawbotSession{}, "receiver_id = ?", id).Error
	if err == nil {
		s.ensureClawbotManager().stopPoller(id)
		s.interactive.invalidateReceiverLocked(id)
	}
	s.interactive.Unlock()
	if report(c, err) {
		return
	}
	c.Status(204)
}

func (m *clawbotManager) pollLoop(ctx context.Context, s *server, receiverID string) {
	backoff := time.Second
	for {
		if ctx.Err() != nil {
			return
		}
		sess, err := s.loadClawbotSession(receiverID)
		if err != nil || sess == nil || sess.BotToken == "" {
			return
		}
		resp, err := m.getUpdates(ctx, *sess)
		if ctx.Err() != nil {
			return
		}
		if err != nil {
			s.setClawbotError(receiverID, "拉取微信消息失败，正在重试")
			select {
			case <-ctx.Done():
				return
			case <-time.After(backoff):
			}
			if backoff < 15*time.Second {
				backoff *= 2
			}
			continue
		}
		backoff = time.Second
		if resp.Ret != 0 && resp.ErrCode != 0 {
			msg := strings.TrimSpace(resp.ErrMsg)
			if msg == "" {
				msg = fmt.Sprintf("微信会话异常（错误码 %d），请重新扫码绑定", resp.ErrCode)
			}
			s.setClawbotError(receiverID, msg)
			select {
			case <-ctx.Done():
				return
			case <-time.After(10 * time.Second):
			}
			continue
		}
		if resp.GetUpdatesBuf != "" && resp.GetUpdatesBuf != sess.UpdatesBuf {
			_ = s.receiverDB().Model(&clawbotSession{}).Where("receiver_id = ?", receiverID).
				Updates(map[string]any{"updates_buf": resp.GetUpdatesBuf, "updated_at": time.Now()}).Error
		}
		for _, msg := range resp.Msgs {
			s.handleClawbotInbound(ctx, receiverID, msg)
		}
	}
}

func (m *clawbotManager) getUpdates(ctx context.Context, sess clawbotSession) (clawbotGetUpdatesResponse, error) {
	body, _ := json.Marshal(map[string]any{
		"get_updates_buf": sess.UpdatesBuf,
		"base_info":       map[string]string{"channel_version": clawbotChannelVersion},
	})
	endpoint := strings.TrimRight(sess.BaseURL, "/") + "/ilink/bot/getupdates"
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		return clawbotGetUpdatesResponse{}, err
	}
	m.setHeaders(req, sess.BotToken)
	resp, err := m.pollClient.Do(req)
	if err != nil {
		return clawbotGetUpdatesResponse{}, err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return clawbotGetUpdatesResponse{}, fmt.Errorf("getupdates http %d", resp.StatusCode)
	}
	var out clawbotGetUpdatesResponse
	if err := json.NewDecoder(io.LimitReader(resp.Body, 2<<20)).Decode(&out); err != nil {
		return clawbotGetUpdatesResponse{}, err
	}
	return out, nil
}

func (m *clawbotManager) sendMessage(ctx context.Context, sess clawbotSession, items []clawbotMessageItem) error {
	if sess.ContextToken == "" {
		return fmt.Errorf("missing context_token")
	}
	payload := map[string]any{
		"msg": map[string]any{
			"from_user_id":  "",
			"to_user_id":    sess.UserID,
			"client_id":     "autohub-" + randomID(),
			"message_type":  2,
			"message_state": 2,
			"context_token": sess.ContextToken,
			"item_list":     items,
		},
		"base_info": map[string]string{"channel_version": clawbotChannelVersion},
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	endpoint := strings.TrimRight(sess.BaseURL, "/") + "/ilink/bot/sendmessage"
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		return err
	}
	m.setHeaders(req, sess.BotToken)
	resp, err := m.httpClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("sendmessage http %d", resp.StatusCode)
	}
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
	if len(bytes.TrimSpace(raw)) == 0 {
		return nil
	}
	var res struct {
		Ret    int    `json:"ret"`
		ErrMsg string `json:"errmsg"`
	}
	if json.Unmarshal(raw, &res) == nil && res.Ret != 0 {
		if res.ErrMsg != "" {
			return fmt.Errorf("微信发送失败: %s", res.ErrMsg)
		}
		return fmt.Errorf("微信发送失败 (ret=%d)", res.Ret)
	}
	return nil
}

func (m *clawbotManager) sendText(ctx context.Context, sess clawbotSession, text string) error {
	return m.sendMessage(ctx, sess, []clawbotMessageItem{{Type: 1, TextItem: &clawbotTextItem{Text: text}}})
}

func aesECBPKCS7Encrypt(plain, key []byte) ([]byte, error) {
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	pad := aes.BlockSize - (len(plain) % aes.BlockSize)
	padded := make([]byte, len(plain)+pad)
	copy(padded, plain)
	for i := len(plain); i < len(padded); i++ {
		padded[i] = byte(pad)
	}
	out := make([]byte, len(padded))
	for i := 0; i < len(padded); i += aes.BlockSize {
		block.Encrypt(out[i:i+aes.BlockSize], padded[i:i+aes.BlockSize])
	}
	return out, nil
}

func (m *clawbotManager) uploadAndSendImage(ctx context.Context, sess clawbotSession, pngBytes []byte) error {
	var aesKeyBytes [16]byte
	if _, err := rand.Read(aesKeyBytes[:]); err != nil {
		return err
	}
	aesKeyHex := hex.EncodeToString(aesKeyBytes[:])
	cipherBytes, err := aesECBPKCS7Encrypt(pngBytes, aesKeyBytes[:])
	if err != nil {
		return err
	}
	rawMD5 := md5.Sum(pngBytes)
	fileKey := randomID()
	reqBody, _ := json.Marshal(map[string]any{
		"filekey":       fileKey,
		"media_type":    1,
		"to_user_id":    sess.UserID,
		"rawsize":       len(pngBytes),
		"rawfilemd5":    hex.EncodeToString(rawMD5[:]),
		"filesize":      len(cipherBytes),
		"no_need_thumb": true,
		"aeskey":        aesKeyHex,
		"base_info":     map[string]string{"channel_version": clawbotChannelVersion},
	})
	endpoint := strings.TrimRight(sess.BaseURL, "/") + "/ilink/bot/getuploadurl"
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(reqBody))
	if err != nil {
		return err
	}
	m.setHeaders(req, sess.BotToken)
	resp, err := m.httpClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("getuploadurl http %d", resp.StatusCode)
	}
	var upResp clawbotUploadURLResponse
	if err := json.NewDecoder(io.LimitReader(resp.Body, 64<<10)).Decode(&upResp); err != nil {
		return err
	}
	if upResp.Ret != 0 {
		return fmt.Errorf("getuploadurl ret=%d %s", upResp.Ret, upResp.ErrMsg)
	}
	uploadURL := strings.TrimSpace(upResp.UploadFullURL)
	if uploadURL == "" {
		if upResp.UploadParam == "" {
			return fmt.Errorf("missing upload_param")
		}
		uploadURL = m.defaultCDNBase() + "/upload?encrypted_query_param=" + url.QueryEscape(upResp.UploadParam) + "&filekey=" + url.QueryEscape(fileKey)
	}
	cdnReq, err := http.NewRequestWithContext(ctx, http.MethodPost, uploadURL, bytes.NewReader(cipherBytes))
	if err != nil {
		return err
	}
	cdnReq.Header.Set("Content-Type", "application/octet-stream")
	cdnResp, err := m.httpClient.Do(cdnReq)
	if err != nil {
		return err
	}
	defer cdnResp.Body.Close()
	if cdnResp.StatusCode < 200 || cdnResp.StatusCode >= 300 {
		return fmt.Errorf("cdn upload http %d", cdnResp.StatusCode)
	}
	encryptedParam := strings.TrimSpace(cdnResp.Header.Get("x-encrypted-param"))
	if encryptedParam == "" {
		return fmt.Errorf("missing x-encrypted-param")
	}
	aesKeyB64 := base64.StdEncoding.EncodeToString([]byte(aesKeyHex))
	return m.sendMessage(ctx, sess, []clawbotMessageItem{{
		Type: 2,
		ImageItem: &clawbotImageItem{
			Media: clawbotCDNMedia{
				EncryptQueryParam: encryptedParam,
				AESKey:            aesKeyB64,
				EncryptType:       1,
			},
			MidSize: len(cipherBytes),
		},
	}})
}

func (s *server) deviceDisplayName(deviceID string) string {
	if s.db != nil && deviceID != "" {
		var d Device
		if s.db.Select("name").First(&d, "id = ?", deviceID).Error == nil && strings.TrimSpace(d.Name) != "" {
			return strings.TrimSpace(d.Name)
		}
	}
	if len(deviceID) > 8 {
		return deviceID[:8]
	}
	return deviceID
}

func (s *server) deliverClawbot(r notificationReceiver, id string) {
	sess, err := s.loadClawbotSession(r.ID)
	if err != nil || sess == nil || sess.BotToken == "" {
		s.notificationDelivery(id, r.ID, "failed")
		return
	}
	if sess.ContextToken == "" {
		s.setClawbotError(r.ID, "尚未激活会话，请在微信中向机器人发送任意消息")
		s.notificationDelivery(id, r.ID, "failed")
		return
	}
	s.interactive.Lock()
	w := s.interactive.waiting[id]
	if w == nil || w.receiver != r.ID {
		s.interactive.Unlock()
		return
	}
	event, ok := w.notification(time.Now())
	pendingCount := 0
	for _, item := range s.interactive.waiting {
		item.refresh(time.Now())
		if item.receiver == r.ID && item.State == "pending" {
			pendingCount++
		}
	}
	s.interactive.Unlock()
	if !ok {
		return
	}
	m := s.ensureClawbotManager()
	ctx, cancel := context.WithDeadline(context.Background(), event.Expires)
	defer cancel()
	if len(event.Image) > 0 {
		if err := m.uploadAndSendImage(ctx, *sess, event.Image); err != nil {
			s.setClawbotError(r.ID, "发送二维码图片失败，请在微信发送消息刷新会话")
			s.notificationDelivery(id, r.ID, "failed")
			return
		}
	}
	text := formatClawbotPrompt(s.deviceDisplayName(event.Device), event, pendingCount > 1)
	if err := m.sendText(ctx, *sess, text); err != nil {
		s.setClawbotError(r.ID, "发送微信通知失败，请在微信发送消息刷新会话")
		s.notificationDelivery(id, r.ID, "failed")
		return
	}
	if sess.LastError != "" {
		s.setClawbotError(r.ID, "")
	}
	s.notificationDelivery(id, r.ID, "sent")
}

func formatClawbotPrompt(deviceName string, event notificationEvent, multi bool) string {
	var b strings.Builder
	shortID := event.ID
	if len(shortID) > 4 {
		shortID = shortID[:4]
	}
	remaining := int(time.Until(event.Expires).Seconds())
	if remaining < 1 {
		remaining = 1
	}
	switch {
	case event.Mode == "notify":
		b.WriteString("【AutoHub 二维码通知】\n")
	case event.Mode == "code":
		b.WriteString("【AutoHub 验证码请求】\n")
	default:
		b.WriteString("【AutoHub 人工处理】\n")
	}
	b.WriteString("设备：")
	b.WriteString(deviceName)
	b.WriteString("\n")
	if event.Prompt != "" {
		b.WriteString("提示：")
		b.WriteString(event.Prompt)
		b.WriteString("\n")
	}
	fmt.Fprintf(&b, "有效期：%d 秒\n", remaining)
	switch event.Mode {
	case "code":
		if multi {
			fmt.Fprintf(&b, "请回复「#%s 验证码」提交（当前有多个待处理请求）", shortID)
		} else {
			fmt.Fprintf(&b, "请直接回复验证码（编号 #%s）", shortID)
		}
	case "manual":
		if multi {
			fmt.Fprintf(&b, "处理完成后请回复「#%s 继续」（当前有多个待处理请求）", shortID)
		} else {
			fmt.Fprintf(&b, "处理完成后请回复「继续」或「ok」（编号 #%s）", shortID)
		}
	case "notify":
		b.WriteString("二维码已发送，无需回复。")
	}
	return b.String()
}

func isClawbotContinueReply(text string) bool {
	switch strings.ToLower(strings.TrimSpace(text)) {
	case "继续", "确认", "完成", "好了", "已处理", "ok", "yes", "y", "continue", "done":
		return true
	default:
		return false
	}
}

func parseClawbotReply(text string) (prefix string, body string) {
	trimmed := strings.TrimSpace(text)
	if strings.HasPrefix(trimmed, "#") {
		fields := strings.Fields(trimmed)
		if len(fields) >= 2 && len(fields[0]) >= 2 {
			return strings.ToLower(strings.TrimPrefix(fields[0], "#")), strings.TrimSpace(strings.TrimPrefix(trimmed, fields[0]))
		}
	}
	return "", trimmed
}

func (s *server) handleClawbotInbound(ctx context.Context, receiverID string, msg clawbotInboundMessage) {
	if msg.MessageType != 0 && msg.MessageType != 1 {
		return
	}
	sess, err := s.loadClawbotSession(receiverID)
	if err != nil || sess == nil || sess.BotToken == "" || sess.UserID == "" {
		return
	}
	if msg.FromUserID != sess.UserID {
		return
	}
	wasWaiting := sess.ContextToken == ""
	if msg.ContextToken != "" && msg.ContextToken != sess.ContextToken {
		sess.ContextToken = msg.ContextToken
		_ = s.receiverDB().Model(&clawbotSession{}).Where("receiver_id = ?", receiverID).
			Updates(map[string]any{"context_token": msg.ContextToken, "last_error": "", "updated_at": time.Now()}).Error
	}
	var parts []string
	for _, item := range msg.ItemList {
		if item.Type == 1 && item.TextItem != nil {
			if t := strings.TrimSpace(item.TextItem.Text); t != "" {
				parts = append(parts, t)
			}
		}
	}
	text := strings.TrimSpace(strings.Join(parts, " "))
	m := s.ensureClawbotManager()
	if text == "" {
		if wasWaiting && sess.ContextToken != "" {
			_ = m.sendText(ctx, *sess, "AutoHub 微信通道已激活，有人工处理或二维码通知时会自动推送到这里。")
		}
		return
	}

	prefix, body := parseClawbotReply(text)
	now := time.Now()
	s.interactive.Lock()
	var pending []*intervention
	for _, w := range s.interactive.waiting {
		w.refresh(now)
		if w.receiver == receiverID && w.State == "pending" && w.action == nil {
			pending = append(pending, w)
		}
	}
	sort.Slice(pending, func(i, j int) bool { return pending[i].Expires.Before(pending[j].Expires) })
	if len(pending) == 0 {
		s.interactive.Unlock()
		if wasWaiting {
			_ = m.sendText(ctx, *sess, "AutoHub 微信通道已激活，有人工处理或二维码通知时会自动推送到这里。")
		} else {
			_ = m.sendText(ctx, *sess, "会话已刷新，当前没有待处理的人工请求。")
		}
		return
	}

	var target *intervention
	if prefix != "" {
		var matched []*intervention
		for _, w := range pending {
			if strings.HasPrefix(w.ID, prefix) {
				matched = append(matched, w)
			}
		}
		if len(matched) == 1 {
			target = matched[0]
		} else {
			s.interactive.Unlock()
			_ = m.sendText(ctx, *sess, formatClawbotPendingList(s, pending, "未找到唯一匹配的编号，请核对后重试："))
			return
		}
	} else if len(pending) == 1 {
		target = pending[0]
	} else {
		s.interactive.Unlock()
		_ = m.sendText(ctx, *sess, formatClawbotPendingList(s, pending, "当前有多个待处理请求，请带编号回复（例如 #编号 验证码 或 #编号 继续）："))
		return
	}

	var action, code string
	switch target.Mode {
	case "code":
		if !verificationCode.MatchString(body) {
			s.interactive.Unlock()
			_ = m.sendText(ctx, *sess, "验证码格式无效，请回复 1 至 32 位英文字母或数字。")
			return
		}
		action, code = "code", body
	case "manual":
		if !isClawbotContinueReply(body) {
			s.interactive.Unlock()
			_ = m.sendText(ctx, *sess, "当前请求需要手动处理后确认，请回复「继续」或「ok」。")
			return
		}
		action = "continue"
	default:
		s.interactive.Unlock()
		return
	}
	status, errMsg := s.resolveInterventionLocked(target, action, code, false)
	s.interactive.Unlock()
	if status != 202 {
		_ = m.sendText(ctx, *sess, "处理失败："+errMsg)
		return
	}
	if action == "code" {
		_ = m.sendText(ctx, *sess, "已提交验证码，等待设备输入。")
	} else {
		_ = m.sendText(ctx, *sess, "已确认继续，等待设备执行。")
	}
}

func formatClawbotPendingList(s *server, pending []*intervention, header string) string {
	var b strings.Builder
	b.WriteString(header)
	for _, w := range pending {
		shortID := w.ID
		if len(shortID) > 4 {
			shortID = shortID[:4]
		}
		kind := "手动确认"
		if w.Mode == "code" {
			kind = "验证码"
		}
		fmt.Fprintf(&b, "\n#%s（%s / %s）", shortID, s.deviceDisplayName(w.device), kind)
	}
	return b.String()
}
