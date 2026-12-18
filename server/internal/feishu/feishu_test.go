package feishu

import (
	"bytes"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gorilla/websocket"
)

func TestWebhookSendRedactsURLOnTransportError(t *testing.T) {
	failingClient := &http.Client{
		Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
			return nil, errors.New("dial tcp timeout")
		}),
	}
	secretURL := "https://open.feishu.cn/open-apis/bot/v2/hook/secret-token-never-leak"
	err := SendWebhookCard(context.Background(), failingClient, secretURL, "", map[string]any{"header": map[string]any{}})
	if err == nil {
		t.Fatal("expected error")
	}
	if strings.Contains(err.Error(), "secret-token-never-leak") {
		t.Fatalf("webhook secret leaked in error: %v", err)
	}
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestValidateWebhookURL(t *testing.T) {
	valid := []string{
		"https://open.feishu.cn/open-apis/bot/v2/hook/123456",
		"https://open.larksuite.com/open-apis/bot/v2/hook/abcdef",
	}
	for _, u := range valid {
		if _, err := ValidateWebhookURL(u); err != nil {
			t.Fatalf("expected valid webhook url %q, got %v", u, err)
		}
	}
	invalid := []string{
		"",
		"http://open.feishu.cn/open-apis/bot/v2/hook/123",
		"https://localhost/hook",
		"https://127.0.0.1/hook",
		"https://10.0.0.1/hook",
		"https://169.254.169.254/latest/meta-data",
		"https://user:pass@open.feishu.cn/hook",
	}
	for _, u := range invalid {
		if _, err := ValidateWebhookURL(u); err == nil {
			t.Fatalf("expected error for invalid webhook url %q", u)
		}
	}
}

func TestSendWebhookCardSignedAndErrorCode(t *testing.T) {
	var received map[string]any
	returnCode := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewDecoder(r.Body).Decode(&received)
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"code": returnCode, "msg": "ok"})
	}))
	defer srv.Close()

	card := BuildAlertCard(AlertCardInput{
		Severity:   "critical",
		RuleName:   "High CPU",
		TargetName: "prod-node-1",
		ScopeKind:  "machine",
		ValueText:  "96.2% > 90%",
		Summary:    "CPU saturated",
		LinkURL:    "https://podgents.example/#/monitoring/alerts",
	})
	if err := SendWebhookCard(context.Background(), srv.Client(), srv.URL, "secret-key", card); err != nil {
		t.Fatalf("SendWebhookCard failed: %v", err)
	}
	if received["msg_type"] != "interactive" {
		t.Fatalf("expected interactive msg_type, got %v", received["msg_type"])
	}
	if received["sign"] == "" || received["timestamp"] == "" {
		t.Fatalf("expected signature and timestamp fields, got %v", received)
	}

	returnCode = 19021
	if err := SendWebhookCard(context.Background(), srv.Client(), srv.URL, "", card); err == nil {
		t.Fatal("expected error when Feishu returns non-zero code")
	}
}

func TestClientTokenCacheBotInfoAndMessaging(t *testing.T) {
	var tokenCalls atomic.Int32
	var lastMsg map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/open-apis/auth/v3/tenant_access_token/internal":
			tokenCalls.Add(1)
			_ = json.NewEncoder(w).Encode(map[string]any{
				"code":                0,
				"tenant_access_token": "t-test-token",
				"expire":              7200,
			})
		case "/open-apis/bot/v3/info":
			if r.Header.Get("Authorization") != "Bearer t-test-token" {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"code": 0,
				"bot": map[string]any{
					"app_name":        "PodGents Bot",
					"open_id":         "ou_bot_1",
					"avatar_url":      "https://img.example/bot.png",
					"activate_status": 2,
				},
			})
		case "/open-apis/im/v1/messages":
			_ = json.NewDecoder(r.Body).Decode(&lastMsg)
			_ = json.NewEncoder(w).Encode(map[string]any{
				"code": 0,
				"data": map[string]any{"message_id": "om_sent_1"},
			})
		case "/open-apis/im/v1/messages/om_parent/reply":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"code": 0,
				"data": map[string]any{"message_id": "om_reply_1"},
			})
		case "/open-apis/im/v1/messages/om_parent/reactions":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"code": 0,
				"data": map[string]any{"reaction_id": "rx_1"},
			})
		case "/open-apis/im/v1/messages/om_parent/reactions/rx_1":
			if r.Method != http.MethodDelete {
				w.WriteHeader(http.StatusMethodNotAllowed)
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"code": 0, "msg": "ok"})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	client := NewClient("cli_app_1", "sec_1", ClientOptions{BaseURL: srv.URL, HTTPClient: srv.Client()})
	info, err := client.GetBotInfo(context.Background())
	if err != nil {
		t.Fatalf("GetBotInfo failed: %v", err)
	}
	if info.OpenID != "ou_bot_1" || info.AppName != "PodGents Bot" {
		t.Fatalf("unexpected bot info: %+v", info)
	}
	msgID, err := client.SendMessage(context.Background(), "chat_id", "oc_chat_1", "text", TextContentJSON("hello"))
	if err != nil || msgID != "om_sent_1" {
		t.Fatalf("SendMessage failed: id=%q err=%v", msgID, err)
	}
	if lastMsg["receive_id"] != "oc_chat_1" {
		t.Fatalf("unexpected receive_id: %v", lastMsg["receive_id"])
	}
	replyID, err := client.ReplyMessage(context.Background(), "om_parent", "interactive", CardJSON(BuildAgentReplyCard("Dev", "Done", "")), true)
	if err != nil || replyID != "om_reply_1" {
		t.Fatalf("ReplyMessage failed: id=%q err=%v", replyID, err)
	}
	rxID, err := client.AddReaction(context.Background(), "om_parent", "THINKING")
	if err != nil || rxID != "rx_1" {
		t.Fatalf("AddReaction failed: id=%q err=%v", rxID, err)
	}
	if err := client.DeleteReaction(context.Background(), "om_parent", rxID); err != nil {
		t.Fatalf("DeleteReaction failed: %v", err)
	}
	if tokenCalls.Load() != 1 {
		t.Fatalf("expected tenant_access_token to be cached (1 call), got %d", tokenCalls.Load())
	}
}

func TestBuildAgentReplyCardOmitsActionButtons(t *testing.T) {
	card := BuildAgentReplyCard("Ops Bot", "## Summary\n\n```go\nfmt.Println(\"ok\")\n```", "footer note")
	if card["schema"] != "2.0" {
		t.Fatalf("expected Card JSON 2.0 schema, got %v", card["schema"])
	}
	body, ok := card["body"].(map[string]any)
	if !ok {
		t.Fatalf("expected card.body object, got %#v", card["body"])
	}
	elements, ok := body["elements"].([]map[string]any)
	if !ok || len(elements) != 2 {
		t.Fatalf("expected markdown and notation elements only, got %#v", body["elements"])
	}
	if elements[1]["text_size"] != "notation" {
		t.Fatalf("expected notation footer markdown element, got %#v", elements[1])
	}
	for _, el := range elements {
		if el["tag"] == "action" || el["tag"] == "note" {
			t.Fatalf("unexpected element tag in Card 2.0 reply card: %#v", el)
		}
	}
	if strings.Contains(CardJSON(card), "在 PodGents 中查看") {
		t.Fatalf("agent reply card must not include view-in-podgents button: %s", CardJSON(card))
	}
}

func TestClientInvalidatesTokenAndRetriesOnExpiredCode(t *testing.T) {
	var tokenCalls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/open-apis/auth/v3/tenant_access_token/internal":
			n := tokenCalls.Add(1)
			tok := "t-stale"
			if n >= 2 {
				tok = "t-fresh"
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"code":                0,
				"tenant_access_token": tok,
				"expire":              7200,
			})
		case "/open-apis/bot/v3/info":
			if r.Header.Get("Authorization") == "Bearer t-stale" {
				_ = json.NewEncoder(w).Encode(map[string]any{
					"code": 99991663,
					"msg":  "Invalid access token for authorization",
				})
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"code": 0,
				"bot":  map[string]any{"app_name": "Recovered Bot", "open_id": "ou_bot_recovered"},
			})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	client := NewClient("cli_retry", "sec_retry", ClientOptions{BaseURL: srv.URL, HTTPClient: srv.Client()})
	info, err := client.GetBotInfo(context.Background())
	if err != nil {
		t.Fatalf("GetBotInfo should recover after stale token refresh, got error: %v", err)
	}
	if info.AppName != "Recovered Bot" || tokenCalls.Load() != 2 {
		t.Fatalf("unexpected info=%+v tokenCalls=%d", info, tokenCalls.Load())
	}
}

func TestDecryptEventAndVerifySignature(t *testing.T) {
	encryptKey := "my-secret-encrypt-key"
	plain := []byte(`{"type":"url_verification","challenge":"ch_123","token":"tok_1"}`)

	// Encrypt using Feishu AES-256-CBC scheme.
	key := sha256.Sum256([]byte(encryptKey))
	block, err := aes.NewCipher(key[:])
	if err != nil {
		t.Fatal(err)
	}
	iv := bytes.Repeat([]byte{0x42}, aes.BlockSize)
	padLen := aes.BlockSize - (len(plain) % aes.BlockSize)
	padded := append(append([]byte{}, plain...), bytes.Repeat([]byte{byte(padLen)}, padLen)...)
	ct := make([]byte, len(padded))
	cipher.NewCBCEncrypter(block, iv).CryptBlocks(ct, padded)
	encrypted := base64.StdEncoding.EncodeToString(append(iv, ct...))

	envelopeRaw, _ := json.Marshal(map[string]string{"encrypt": encrypted})
	env, err := ParseEventEnvelope(envelopeRaw, encryptKey)
	if err != nil {
		t.Fatalf("ParseEventEnvelope failed: %v", err)
	}
	if env.Type != "url_verification" || env.Challenge != "ch_123" {
		t.Fatalf("unexpected decrypted envelope: %+v", env)
	}

	// Verify signature helper.
	ts, nonce := "1700000000", "abc123"
	h := sha256.New()
	h.Write([]byte(ts + nonce + encryptKey))
	h.Write(envelopeRaw)
	sig := hex.EncodeToString(h.Sum(nil))
	if !VerifyCallbackSignature(encryptKey, ts, nonce, sig, envelopeRaw) {
		t.Fatal("expected valid callback signature")
	}
	if VerifyCallbackSignature(encryptKey, ts, nonce, "deadbeef", envelopeRaw) {
		t.Fatal("expected invalid callback signature to fail")
	}
}

func TestParseMessageContent(t *testing.T) {
	mentions := []EventMention{
		{Key: "@_user_1", Name: "DevBot", ID: EventUserID{OpenID: "ou_bot"}},
		{Key: "@_user_2", Name: "Alice", ID: EventUserID{OpenID: "ou_alice"}},
	}
	parsed := ParseMessageContent("text", `{"text":"@_user_1 please check @_user_2 PR"}`, mentions, "ou_bot")
	if !parsed.BotMentioned {
		t.Fatal("expected bot mention to be detected")
	}
	if parsed.Text != "please check @Alice PR" {
		t.Fatalf("unexpected parsed text: %q", parsed.Text)
	}

	postRaw := `{"title":"Incident","content":[[{"tag":"at","user_id":"ou_bot","user_name":"DevBot"},{"tag":"text","text":"See "},{"tag":"a","text":"logs","href":"https://example.com"},{"tag":"img","image_key":"img_1"}]]}`
	postParsed := ParseMessageContent("post", postRaw, nil, "ou_bot")
	if !postParsed.BotMentioned {
		t.Fatal("expected bot mention inside post content to set BotMentioned")
	}
	if !strings.Contains(postParsed.Text, "Incident") || !strings.Contains(postParsed.Text, "[logs](https://example.com)") {
		t.Fatalf("unexpected post text: %q", postParsed.Text)
	}
	if len(postParsed.Resources) != 1 || postParsed.Resources[0].Key != "img_1" {
		t.Fatalf("unexpected post resources: %+v", postParsed.Resources)
	}

	// Zero-width spaces around bot mention must be stripped so slash commands parse cleanly.
	zwParsed := ParseMessageContent("text", "{\"text\":\"@_user_1\u200b /help\"}", mentions[:1], "ou_bot")
	if zwParsed.Text != "/help" {
		t.Fatalf("expected /help after stripping zero-width space, got %q", zwParsed.Text)
	}

	// Media messages are extracted as file resources; unsupported JSON envelopes do not leak raw JSON text.
	mediaParsed := ParseMessageContent("media", `{"file_key":"file_vid_1","file_name":"demo.mp4"}`, nil, "ou_bot")
	if len(mediaParsed.Resources) != 1 || mediaParsed.Resources[0].Key != "file_vid_1" {
		t.Fatalf("unexpected media resources: %+v", mediaParsed.Resources)
	}
	stickerParsed := ParseMessageContent("sticker", `{"file_key":"stk_1"}`, nil, "ou_bot")
	if stickerParsed.Text != "" {
		t.Fatalf("expected raw sticker JSON to be omitted, got %q", stickerParsed.Text)
	}
}

func TestFrameCodecAndWSClient(t *testing.T) {
	orig := Frame{
		SeqID:           42,
		LogID:           999,
		Service:         123,
		Method:          frameMethodData,
		Headers:         []FrameHeader{{Key: "type", Value: "event"}, {Key: "message_id", Value: "m1"}},
		PayloadEncoding: "utf-8",
		PayloadType:     "application/json",
		Payload:         []byte(`{"hello":"world"}`),
		LogIDNew:        "log-new-1",
	}
	encoded := MarshalFrame(orig)
	decoded, err := UnmarshalFrame(encoded)
	if err != nil {
		t.Fatalf("UnmarshalFrame failed: %v", err)
	}
	if decoded.SeqID != orig.SeqID || decoded.LogID != orig.LogID || decoded.Service != orig.Service ||
		decoded.Method != orig.Method || decoded.Header("type") != "event" ||
		string(decoded.Payload) != string(orig.Payload) || decoded.LogIDNew != orig.LogIDNew {
		t.Fatalf("frame mismatch: got %+v want %+v", decoded, orig)
	}

	upgrader := websocket.Upgrader{}
	ackCh := make(chan Frame, 1)
	var wsServerURL string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/callback/ws/endpoint":
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"code": 0,
				"data": map[string]any{
					"URL":          wsServerURL + "/ws?service_id=77",
					"ClientConfig": map[string]any{"PingInterval": 60},
				},
			})
		case "/ws":
			conn, err := upgrader.Upgrade(w, r, nil)
			if err != nil {
				return
			}
			defer func() { _ = conn.Close() }()
			// Send a 2-chunk event frame.
			part1 := MarshalFrame(Frame{
				SeqID:   1,
				Service: 77,
				Method:  frameMethodData,
				Headers: []FrameHeader{
					{Key: headerType, Value: messageTypeEvent},
					{Key: headerMessageID, Value: "chunked-1"},
					{Key: headerSum, Value: "2"},
					{Key: headerSeq, Value: "0"},
				},
				Payload: []byte(`{"header":{"event_id":"ev1"},`),
			})
			part2 := MarshalFrame(Frame{
				SeqID:   2,
				Service: 77,
				Method:  frameMethodData,
				Headers: []FrameHeader{
					{Key: headerType, Value: messageTypeEvent},
					{Key: headerMessageID, Value: "chunked-1"},
					{Key: headerSum, Value: "2"},
					{Key: headerSeq, Value: "1"},
				},
				Payload: []byte(`"event":{"ok":true}}`),
			})
			_ = conn.WriteMessage(websocket.BinaryMessage, part1)
			_ = conn.WriteMessage(websocket.BinaryMessage, part2)

			_, rawAck, err := conn.ReadMessage()
			if err == nil {
				if ackFrame, err := UnmarshalFrame(rawAck); err == nil {
					ackCh <- ackFrame
				}
			}
		}
	}))
	defer srv.Close()
	wsServerURL = "ws" + strings.TrimPrefix(srv.URL, "http")

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	var mu sync.Mutex
	var gotPayload string
	received := make(chan struct{})
	client := NewWSClient("cli_1", "sec_1", func(_ context.Context, msgType string, payload []byte) ([]byte, int) {
		mu.Lock()
		gotPayload = msgType + ":" + string(payload)
		mu.Unlock()
		close(received)
		return nil, http.StatusOK
	}, WSClientOptions{BaseURL: srv.URL, HTTPClient: srv.Client()})

	go client.Run(ctx)

	select {
	case <-received:
	case <-ctx.Done():
		t.Fatal("timed out waiting for reassembled websocket event")
	}
	select {
	case ack := <-ackCh:
		if ack.Header(headerBizRT) == "" || !strings.Contains(string(ack.Payload), `"code":200`) {
			t.Fatalf("unexpected ack frame: headers=%+v payload=%s", ack.Headers, string(ack.Payload))
		}
	case <-ctx.Done():
		t.Fatal("timed out waiting for ws ack frame")
	}
	mu.Lock()
	defer mu.Unlock()
	if gotPayload != `event:{"header":{"event_id":"ev1"},"event":{"ok":true}}` {
		t.Fatalf("unexpected reassembled payload: %s", gotPayload)
	}
}

func TestQRRegistrationFlow(t *testing.T) {
	pollStep := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		w.Header().Set("Content-Type", "application/json")
		switch r.Form.Get("action") {
		case "init":
			_ = json.NewEncoder(w).Encode(map[string]any{"supported_auth_methods": []string{"client_secret"}})
		case "begin":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"device_code":               "dev_123",
				"user_code":                 "ABCD-1234",
				"verification_uri":          "https://accounts.feishu.cn/qr",
				"verification_uri_complete": "https://accounts.feishu.cn/qr?code=ABCD-1234",
				"expires_in":                300,
				"interval":                  2,
			})
		case "poll":
			pollStep++
			if pollStep == 1 {
				w.WriteHeader(http.StatusBadRequest)
				_ = json.NewEncoder(w).Encode(map[string]any{"error": "authorization_pending"})
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"client_id":     "cli_created_1",
				"client_secret": "sec_created_1",
				"user_info":     map[string]any{"open_id": "ou_owner_1"},
			})
		}
	}))
	defer srv.Close()

	begin, err := BeginQRRegistration(context.Background(), srv.Client(), RegionFeishu, srv.URL)
	if err != nil {
		t.Fatalf("BeginQRRegistration failed: %v", err)
	}
	if begin.DeviceCode != "dev_123" || begin.VerificationURIComplete == "" {
		t.Fatalf("unexpected begin result: %+v", begin)
	}
	first, err := PollQRRegistration(context.Background(), srv.Client(), RegionFeishu, srv.URL, begin.DeviceCode)
	if err != nil || first.Status != "pending" {
		t.Fatalf("expected pending first poll, got %+v err=%v", first, err)
	}
	second, err := PollQRRegistration(context.Background(), srv.Client(), RegionFeishu, srv.URL, begin.DeviceCode)
	if err != nil || second.Status != "approved" || second.ClientID != "cli_created_1" || second.UserOpenID != "ou_owner_1" {
		t.Fatalf("expected approved second poll, got %+v err=%v", second, err)
	}
}

func TestSplitMarkdownChunks(t *testing.T) {
	text := strings.Repeat("line of text\n", 100)
	chunks := SplitMarkdownChunks(text, 200)
	if len(chunks) < 5 {
		t.Fatalf("expected multiple chunks, got %d", len(chunks))
	}
	for _, c := range chunks {
		if len([]rune(c)) > 200 {
			t.Fatalf("chunk exceeded limit: %d", len([]rune(c)))
		}
	}
	zh := strings.Repeat("中文内容测试段落\n", 40)
	zhChunks := SplitMarkdownChunks(zh, 50)
	if len(zhChunks) < 6 {
		t.Fatalf("expected multiple utf-8 chunks, got %d", len(zhChunks))
	}
	for _, c := range zhChunks {
		if len([]rune(c)) > 50 {
			t.Fatalf("utf-8 chunk exceeded limit: %d", len([]rune(c)))
		}
	}
	if got := truncateRunes("你好世界", 2); got != "你…" {
		t.Fatalf("truncateRunes() = %q, want %q", got, "你…")
	}
	if got := truncateRunes("你好", 2); got != "你好" {
		t.Fatalf("truncateRunes() = %q, want %q", got, "你好")
	}
}
