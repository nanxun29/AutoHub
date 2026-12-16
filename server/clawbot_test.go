package main

import (
	"bytes"
	"context"
	"crypto/aes"
	"crypto/ed25519"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"gorm.io/driver/postgres"
	"gorm.io/gorm"
)

func TestClawbotHelpersAndCrypto(t *testing.T) {
	m := newClawbotManager()
	if got, err := m.validateBaseURL(""); err != nil || got != clawbotDefaultBaseURL {
		t.Fatalf("default base url = %q, err = %v", got, err)
	}
	if got, err := m.validateBaseURL("https://ilinkai.weixin.qq.com/"); err != nil || got != clawbotDefaultBaseURL {
		t.Fatalf("weixin base url = %q, err = %v", got, err)
	}
	for _, bad := range []string{"http://ilinkai.weixin.qq.com", "https://evil.example.com", "https://127.0.0.1"} {
		if _, err := m.validateBaseURL(bad); err == nil {
			t.Fatalf("expected %q to be rejected", bad)
		}
	}

	key := []byte("0123456789abcdef")
	plain := []byte("autohub-qr-png-payload")
	enc, err := aesECBPKCS7Encrypt(plain, key)
	if err != nil {
		t.Fatal(err)
	}
	if len(enc)%aes.BlockSize != 0 || bytes.Equal(enc, plain) {
		t.Fatalf("unexpected encrypted length %d", len(enc))
	}
	block, _ := aes.NewCipher(key)
	dec := make([]byte, len(enc))
	for i := 0; i < len(enc); i += aes.BlockSize {
		block.Decrypt(dec[i:i+aes.BlockSize], enc[i:i+aes.BlockSize])
	}
	pad := int(dec[len(dec)-1])
	if !bytes.Equal(dec[:len(dec)-pad], plain) {
		t.Fatalf("decrypted mismatch: %q", dec[:len(dec)-pad])
	}

	if prefix, body := parseClawbotReply("#A1b2  482910"); prefix != "a1b2" || body != "482910" {
		t.Fatalf("parseClawbotReply = (%q, %q)", prefix, body)
	}
	if prefix, body := parseClawbotReply("  继续 "); prefix != "" || body != "继续" {
		t.Fatalf("parseClawbotReply plain = (%q, %q)", prefix, body)
	}
	if !isClawbotContinueReply("OK") || !isClawbotContinueReply("继续") || isClawbotContinueReply("123456") {
		t.Fatal("unexpected continue reply detection")
	}
	if got := maskClawbotUser("wxid_1234567890abcd"); got != "wxid…abcd" {
		t.Fatalf("maskClawbotUser = %q", got)
	}
	if status, conn, _, _ := clawbotSessionStatus(nil); status != "unbound" || conn {
		t.Fatalf("unbound status = %q, %v", status, conn)
	}
	if status, conn, _, _ := clawbotSessionStatus(&clawbotSession{BotToken: "tok", UserID: "wxid_1234567890"}); status != "waiting_message" || conn {
		t.Fatalf("waiting status = %q, %v", status, conn)
	}
	if status, conn, _, _ := clawbotSessionStatus(&clawbotSession{BotToken: "tok", UserID: "wxid_1234567890", ContextToken: "ctx"}); status != "ready" || !conn {
		t.Fatalf("ready status = %q, %v", status, conn)
	}
}

func TestClawbotUploadAndSendImage(t *testing.T) {
	var mu sync.Mutex
	var uploadedCipher []byte
	var aesKeyHex string
	var sentItems []clawbotMessageItem

	mock := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-WECHAT-UIN") == "" && !strings.HasPrefix(r.URL.Path, "/c2c/") {
			t.Errorf("missing X-WECHAT-UIN on %s", r.URL.Path)
		}
		switch r.URL.Path {
		case "/ilink/bot/getuploadurl":
			var req map[string]any
			_ = json.NewDecoder(r.Body).Decode(&req)
			mu.Lock()
			aesKeyHex, _ = req["aeskey"].(string)
			mu.Unlock()
			_ = json.NewEncoder(w).Encode(map[string]any{
				"ret":          0,
				"upload_param": "up_param_1",
			})
		case "/c2c/upload":
			data, _ := io.ReadAll(r.Body)
			mu.Lock()
			uploadedCipher = data
			mu.Unlock()
			w.Header().Set("x-encrypted-param", "enc_download_param_1")
			w.WriteHeader(200)
		case "/ilink/bot/sendmessage":
			var body struct {
				Msg struct {
					ToUserID     string               `json:"to_user_id"`
					ContextToken string               `json:"context_token"`
					ItemList     []clawbotMessageItem `json:"item_list"`
				} `json:"msg"`
			}
			_ = json.NewDecoder(r.Body).Decode(&body)
			if body.Msg.ToUserID != "wxid_owner" || body.Msg.ContextToken != "ctx_1" {
				t.Errorf("unexpected sendmessage target: %+v", body.Msg)
			}
			mu.Lock()
			sentItems = append(sentItems, body.Msg.ItemList...)
			mu.Unlock()
			_ = json.NewEncoder(w).Encode(map[string]any{"ret": 0})
		default:
			w.WriteHeader(404)
		}
	}))
	defer mock.Close()

	m := newClawbotManager()
	m.apiBase = mock.URL
	m.cdnBase = mock.URL + "/c2c"
	m.allowTestHTTP = true
	sess := clawbotSession{
		ReceiverID:   "r1",
		BaseURL:      mock.URL,
		BotToken:     "bot_tok",
		UserID:       "wxid_owner",
		ContextToken: "ctx_1",
	}
	pngData := []byte{0x89, 'P', 'N', 'G', 0x0d, 0x0a, 0x1a, 0x0a, 1, 2, 3, 4}
	if err := m.uploadAndSendImage(context.Background(), sess, pngData); err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(uploadedCipher) == 0 || len(sentItems) != 1 || sentItems[0].Type != 2 || sentItems[0].ImageItem == nil {
		t.Fatalf("unexpected upload/send result: cipher=%d items=%+v", len(uploadedCipher), sentItems)
	}
	if sentItems[0].ImageItem.Media.EncryptQueryParam != "enc_download_param_1" {
		t.Fatalf("unexpected encrypt_query_param: %q", sentItems[0].ImageItem.Media.EncryptQueryParam)
	}
	decodedKeyHex, err := base64.StdEncoding.DecodeString(sentItems[0].ImageItem.Media.AESKey)
	if err != nil || string(decodedKeyHex) != aesKeyHex {
		t.Fatalf("aes_key mismatch: got %q, want %q", string(decodedKeyHex), aesKeyHex)
	}
	if _, err := hex.DecodeString(aesKeyHex); err != nil || len(aesKeyHex) != 32 {
		t.Fatalf("invalid aeskey hex: %q", aesKeyHex)
	}
}

func TestClawbotBindDeliverAndResolve(t *testing.T) {
	dsn := os.Getenv("AUTOHUB_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("set AUTOHUB_TEST_DATABASE_URL to a disposable PostgreSQL database")
	}
	db, err := gorm.Open(postgres.Open(dsn), &gorm.Config{TranslateError: true})
	if err != nil {
		t.Fatal(err)
	}
	if err = migrate(db); err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	var sentTexts []string
	mock := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/ilink/bot/get_bot_qrcode":
			_ = json.NewEncoder(w).Encode(map[string]any{"qrcode": "qr_token_1", "qrcode_img_content": "https://liteapp.weixin.qq.com/q/test"})
		case "/ilink/bot/get_qrcode_status":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"status":        "confirmed",
				"bot_token":     "bot_tok_live",
				"ilink_bot_id":  "bot_1",
				"ilink_user_id": "wxid_owner_1234",
				"baseurl":       "",
			})
		case "/ilink/bot/getupdates":
			time.Sleep(100 * time.Millisecond)
			_ = json.NewEncoder(w).Encode(map[string]any{"ret": 0, "msgs": []any{}, "get_updates_buf": "buf1"})
		case "/ilink/bot/sendmessage":
			var body struct {
				Msg struct {
					ItemList []clawbotMessageItem `json:"item_list"`
				} `json:"msg"`
			}
			_ = json.NewDecoder(r.Body).Decode(&body)
			mu.Lock()
			for _, it := range body.Msg.ItemList {
				if it.TextItem != nil {
					sentTexts = append(sentTexts, it.TextItem.Text)
				}
			}
			mu.Unlock()
			_ = json.NewEncoder(w).Encode(map[string]any{"ret": 0})
		default:
			w.WriteHeader(404)
		}
	}))
	defer mock.Close()

	_, key, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	mgr := newClawbotManager()
	mgr.apiBase = mock.URL
	mgr.cdnBase = mock.URL + "/c2c"
	mgr.allowTestHTTP = true
	defer mgr.stopAll()

	app := &server{db: db, key: key, admin: randomID(), clawbot: mgr}
	host := httptest.NewServer(app.routes(""))
	defer host.Close()
	admin := app.sessionToken()
	client := &http.Client{Timeout: 4 * time.Second}
	call := func(method, path string, payload any, want int) []byte {
		t.Helper()
		var body io.Reader
		if payload != nil {
			body = bytes.NewReader(encoded(payload))
		}
		req, _ := http.NewRequest(method, host.URL+"/api/v1"+path, body)
		req.Header.Set("Content-Type", "application/json")
		req.AddCookie(&http.Cookie{Name: "autohub_session", Value: admin})
		resp, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		out, _ := io.ReadAll(resp.Body)
		if resp.StatusCode != want {
			t.Fatalf("%s %s -> %d (%s), want %d", method, path, resp.StatusCode, string(out), want)
		}
		return out
	}

	var created struct {
		Receiver receiverView `json:"receiver"`
	}
	_ = json.Unmarshal(call("POST", "/notifications", map[string]any{"name": "wx-" + randomID()[:6], "transport": "clawbot"}, 200), &created)
	defer call("DELETE", "/notifications/"+created.Receiver.ID, nil, 204)
	if created.Receiver.Status != "unbound" {
		t.Fatalf("initial status = %q", created.Receiver.Status)
	}

	var qr struct {
		QRID string `json:"qrId"`
	}
	_ = json.Unmarshal(call("POST", "/notifications/"+created.Receiver.ID+"/clawbot/qr", nil, 200), &qr)
	var poll struct {
		Status string `json:"status"`
	}
	_ = json.Unmarshal(call("GET", "/notifications/"+created.Receiver.ID+"/clawbot/qr/"+qr.QRID, nil, 200), &poll)
	if poll.Status != "confirmed" {
		t.Fatalf("poll status = %q", poll.Status)
	}

	// Simulate user activating context_token via inbound message.
	app.handleClawbotInbound(context.Background(), created.Receiver.ID, clawbotInboundMessage{
		FromUserID:   "wxid_owner_1234",
		ContextToken: "ctx_activated",
		MessageType:  1,
		ItemList:     []clawbotMessageItem{{Type: 1, TextItem: &clawbotTextItem{Text: "激活"}}},
	})

	// Create a pending code intervention and deliver via ClawBot.
	intID := randomID()
	app.interactive.Lock()
	app.interactive.waiting = map[string]*intervention{
		intID: {
			interventionView: interventionView{ID: intID, RunID: randomID(), Mode: "code", Prompt: "请输入短信验证码", State: "pending", Delivery: "queued", Expires: time.Now().Add(time.Minute)},
			device:           randomID(),
			receiver:         created.Receiver.ID,
		},
	}
	app.interactive.Unlock()
	app.deliverClawbot(notificationReceiver{ID: created.Receiver.ID, Transport: "clawbot"}, intID)

	app.interactive.Lock()
	delivery := app.interactive.waiting[intID].Delivery
	app.interactive.Unlock()
	if delivery != "sent" {
		t.Fatalf("delivery = %q, want sent", delivery)
	}

	// Unauthorized user must be ignored.
	app.handleClawbotInbound(context.Background(), created.Receiver.ID, clawbotInboundMessage{
		FromUserID:   "wxid_stranger",
		ContextToken: "ctx_evil",
		MessageType:  1,
		ItemList:     []clawbotMessageItem{{Type: 1, TextItem: &clawbotTextItem{Text: "999999"}}},
	})
	app.interactive.Lock()
	if app.interactive.waiting[intID].State != "pending" {
		app.interactive.Unlock()
		t.Fatal("stranger message should not resolve intervention")
	}
	app.interactive.Unlock()

	// Bound user replies with verification code -> resolves intervention.
	app.handleClawbotInbound(context.Background(), created.Receiver.ID, clawbotInboundMessage{
		FromUserID:   "wxid_owner_1234",
		ContextToken: "ctx_reply",
		MessageType:  1,
		ItemList:     []clawbotMessageItem{{Type: 1, TextItem: &clawbotTextItem{Text: "482910"}}},
	})
	app.interactive.Lock()
	w := app.interactive.waiting[intID]
	state := w.State
	var kind, code string
	if w.action != nil {
		kind, code = w.action.Kind, w.action.Text
	}
	app.interactive.Unlock()
	if state != "submitted" || kind != "code" || code != "482910" {
		t.Fatalf("unexpected resolved state: state=%q kind=%q code=%q", state, kind, code)
	}
	mu.Lock()
	if len(sentTexts) < 3 {
		mu.Unlock()
		t.Fatalf("expected activation, prompt, and confirmation texts; got %v", sentTexts)
	}
	mu.Unlock()
}
