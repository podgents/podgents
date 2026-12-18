package feishu

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
)

// EventEnvelope models the top-level JSON pushed by Feishu over HTTP callback or WebSocket.
type EventEnvelope struct {
	Schema    string          `json:"schema"`
	Type      string          `json:"type"`
	Challenge string          `json:"challenge"`
	Token     string          `json:"token"`
	Encrypt   string          `json:"encrypt"`
	Header    *EventHeader    `json:"header"`
	Event     json.RawMessage `json:"event"`
}

// EventHeader carries Schema 2.0 event metadata.
type EventHeader struct {
	EventID    string `json:"event_id"`
	EventType  string `json:"event_type"`
	CreateTime string `json:"create_time"`
	Token      string `json:"token"`
	AppID      string `json:"app_id"`
	TenantKey  string `json:"tenant_key"`
}

// MessageReceiveEvent represents `im.message.receive_v1`.
type MessageReceiveEvent struct {
	Sender  EventSender  `json:"sender"`
	Message EventMessage `json:"message"`
}

// EventSender identifies the sender of a Feishu message.
type EventSender struct {
	SenderID   EventUserID `json:"sender_id"`
	SenderType string      `json:"sender_type"`
	TenantKey  string      `json:"tenant_key"`
}

// EventUserID carries Feishu user identifiers.
type EventUserID struct {
	UnionID string `json:"union_id"`
	UserID  string `json:"user_id"`
	OpenID  string `json:"open_id"`
}

// EventMessage carries the received IM message fields.
type EventMessage struct {
	MessageID   string         `json:"message_id"`
	RootID      string         `json:"root_id"`
	ParentID    string         `json:"parent_id"`
	ThreadID    string         `json:"thread_id"`
	CreateTime  string         `json:"create_time"`
	ChatID      string         `json:"chat_id"`
	ChatType    string         `json:"chat_type"` // "p2p" | "group"
	MessageType string         `json:"message_type"`
	Content     string         `json:"content"`
	Mentions    []EventMention `json:"mentions"`
}

// EventMention represents an @-mention placeholder inside a Feishu message.
type EventMention struct {
	Key       string      `json:"key"`
	ID        EventUserID `json:"id"`
	Name      string      `json:"name"`
	TenantKey string      `json:"tenant_key"`
}

// CardActionEvent represents `card.action.trigger` (Schema 2.0 interactive card callback).
type CardActionEvent struct {
	Operator struct {
		TenantKey string `json:"tenant_key"`
		UserID    string `json:"user_id"`
		OpenID    string `json:"open_id"`
		UnionID   string `json:"union_id"`
	} `json:"operator"`
	Token  string `json:"token"`
	Action struct {
		Value map[string]any `json:"value"`
		Tag   string         `json:"tag"`
	} `json:"action"`
	Context struct {
		OpenMessageID string `json:"open_message_id"`
		OpenChatID    string `json:"open_chat_id"`
	} `json:"context"`
}

// ParsedMessageResource describes an image or file embedded in an inbound Feishu message.
type ParsedMessageResource struct {
	Type     string // "image" | "file"
	Key      string
	FileName string
}

// ParsedMessage holds normalized text and attachments extracted from a Feishu message payload.
type ParsedMessage struct {
	Text         string
	Resources    []ParsedMessageResource
	BotMentioned bool
}

// DecryptEvent decrypts a Feishu AES-256-CBC encrypted callback payload using encryptKey.
func DecryptEvent(encryptKey, encryptedBase64 string) ([]byte, error) {
	if strings.TrimSpace(encryptKey) == "" {
		return nil, errors.New("encrypt_key is required for encrypted callback")
	}
	cipherBytes, err := base64.StdEncoding.DecodeString(strings.TrimSpace(encryptedBase64))
	if err != nil {
		return nil, fmt.Errorf("decode encrypted event: %w", err)
	}
	if len(cipherBytes) < aes.BlockSize*2 {
		return nil, errors.New("encrypted event payload too short")
	}
	key := sha256.Sum256([]byte(encryptKey))
	block, err := aes.NewCipher(key[:])
	if err != nil {
		return nil, err
	}
	iv := cipherBytes[:aes.BlockSize]
	body := cipherBytes[aes.BlockSize:]
	if len(body)%aes.BlockSize != 0 {
		return nil, errors.New("encrypted event body is not block-aligned")
	}
	plain := make([]byte, len(body))
	cipher.NewCBCDecrypter(block, iv).CryptBlocks(plain, body)
	pad := int(plain[len(plain)-1])
	if pad <= 0 || pad > aes.BlockSize || pad > len(plain) {
		return nil, errors.New("invalid pkcs7 padding in encrypted event")
	}
	for i := len(plain) - pad; i < len(plain); i++ {
		if int(plain[i]) != pad {
			return nil, errors.New("corrupt pkcs7 padding in encrypted event")
		}
	}
	return plain[:len(plain)-pad], nil
}

// VerifyCallbackSignature validates Feishu's X-Lark-Signature SHA-256 header.
func VerifyCallbackSignature(encryptKey, timestamp, nonce, signature string, rawBody []byte) bool {
	if strings.TrimSpace(encryptKey) == "" || strings.TrimSpace(signature) == "" {
		return false
	}
	h := sha256.New()
	h.Write([]byte(timestamp))
	h.Write([]byte(nonce))
	h.Write([]byte(encryptKey))
	h.Write(rawBody)
	expected := hex.EncodeToString(h.Sum(nil))
	return subtle.ConstantTimeCompare([]byte(expected), []byte(strings.ToLower(strings.TrimSpace(signature)))) == 1
}

// ParseEventEnvelope decodes a raw Feishu callback or WebSocket payload, decrypting if necessary.
func ParseEventEnvelope(raw []byte, encryptKey string) (EventEnvelope, error) {
	var env EventEnvelope
	if err := json.Unmarshal(raw, &env); err != nil {
		return EventEnvelope{}, fmt.Errorf("decode feishu envelope: %w", err)
	}
	if env.Encrypt != "" {
		plain, err := DecryptEvent(encryptKey, env.Encrypt)
		if err != nil {
			return EventEnvelope{}, err
		}
		var decrypted EventEnvelope
		if err := json.Unmarshal(plain, &decrypted); err != nil {
			return EventEnvelope{}, fmt.Errorf("decode decrypted feishu envelope: %w", err)
		}
		return decrypted, nil
	}
	return env, nil
}

// ParseMessageContent extracts readable text, resource references, and bot mention detection.
func ParseMessageContent(msgType, rawContent string, mentions []EventMention, botOpenID string) ParsedMessage {
	var out ParsedMessage
	for _, m := range mentions {
		if botOpenID != "" && m.ID.OpenID == botOpenID {
			out.BotMentioned = true
			break
		}
	}

	switch strings.ToLower(strings.TrimSpace(msgType)) {
	case "text":
		var payload struct {
			Text string `json:"text"`
		}
		if json.Unmarshal([]byte(rawContent), &payload) == nil {
			out.Text = cleanMentions(payload.Text, mentions, botOpenID)
		}
	case "post":
		var postMentioned bool
		out.Text, out.Resources, postMentioned = parsePostContent(rawContent, mentions, botOpenID)
		if postMentioned {
			out.BotMentioned = true
		}
	case "image":
		var payload struct {
			ImageKey string `json:"image_key"`
		}
		if json.Unmarshal([]byte(rawContent), &payload) == nil && payload.ImageKey != "" {
			out.Resources = append(out.Resources, ParsedMessageResource{
				Type:     "image",
				Key:      payload.ImageKey,
				FileName: payload.ImageKey + ".png",
			})
		}
	case "file", "media":
		var payload struct {
			FileKey  string `json:"file_key"`
			FileName string `json:"file_name"`
		}
		if json.Unmarshal([]byte(rawContent), &payload) == nil && payload.FileKey != "" {
			name := strings.TrimSpace(payload.FileName)
			if name == "" {
				name = payload.FileKey
			}
			out.Resources = append(out.Resources, ParsedMessageResource{
				Type:     "file",
				Key:      payload.FileKey,
				FileName: name,
			})
		}
	default:
		trimmed := trimMessageSpace(rawContent)
		if trimmed != "" && !strings.HasPrefix(trimmed, "{") {
			out.Text = trimmed
		}
	}
	out.Text = trimMessageSpace(out.Text)
	return out
}

func trimMessageSpace(s string) string {
	return strings.TrimFunc(s, func(r rune) bool {
		return r == '\u200b' || r == '\ufeff' || r == ' ' || r == '\t' || r == '\n' || r == '\r'
	})
}

func cleanMentions(text string, mentions []EventMention, botOpenID string) string {
	if len(mentions) == 0 {
		return trimMessageSpace(text)
	}
	result := text
	for _, m := range mentions {
		if m.Key == "" {
			continue
		}
		if botOpenID != "" && m.ID.OpenID == botOpenID {
			result = strings.ReplaceAll(result, m.Key, "")
		} else if m.Name != "" {
			result = strings.ReplaceAll(result, m.Key, "@"+m.Name)
		} else {
			result = strings.ReplaceAll(result, m.Key, "")
		}
	}
	return trimMessageSpace(result)
}

func parsePostContent(rawContent string, mentions []EventMention, botOpenID string) (string, []ParsedMessageResource, bool) {
	var body struct {
		Title   string `json:"title"`
		Content [][]struct {
			Tag      string `json:"tag"`
			Text     string `json:"text"`
			Href     string `json:"href"`
			UserID   string `json:"user_id"`
			UserName string `json:"user_name"`
			ImageKey string `json:"image_key"`
			FileKey  string `json:"file_key"`
			FileName string `json:"file_name"`
		} `json:"content"`
	}
	rawBytes := []byte(rawContent)
	// Post payloads may be either direct {title, content} or locale-wrapped {"zh_cn": {title, content}}.
	if err := json.Unmarshal(rawBytes, &body); err != nil || (body.Title == "" && len(body.Content) == 0) {
		var localized map[string]json.RawMessage
		if json.Unmarshal(rawBytes, &localized) == nil {
			for _, preferred := range []string{"zh_cn", "en_us", "ja_jp"} {
				if raw, ok := localized[preferred]; ok && json.Unmarshal(raw, &body) == nil {
					break
				}
			}
			if body.Title == "" && len(body.Content) == 0 {
				for _, raw := range localized {
					if json.Unmarshal(raw, &body) == nil {
						break
					}
				}
			}
		}
	}

	var lines []string
	var resources []ParsedMessageResource
	botMentioned := false
	if strings.TrimSpace(body.Title) != "" {
		lines = append(lines, strings.TrimSpace(body.Title))
	}
	for _, para := range body.Content {
		var b strings.Builder
		for _, elem := range para {
			switch elem.Tag {
			case "text":
				b.WriteString(elem.Text)
			case "a":
				if elem.Href != "" {
					label := elem.Text
					if label == "" {
						label = elem.Href
					}
					b.WriteByte('[')
					b.WriteString(label)
					b.WriteString("](")
					b.WriteString(elem.Href)
					b.WriteByte(')')
				} else {
					b.WriteString(elem.Text)
				}
			case "at":
				if botOpenID != "" && elem.UserID == botOpenID {
					botMentioned = true
					continue
				}
				if elem.UserName != "" {
					b.WriteByte('@')
					b.WriteString(elem.UserName)
				}
			case "img":
				if elem.ImageKey != "" {
					resources = append(resources, ParsedMessageResource{
						Type:     "image",
						Key:      elem.ImageKey,
						FileName: elem.ImageKey + ".png",
					})
				}
			case "media":
				if elem.FileKey != "" {
					name := strings.TrimSpace(elem.FileName)
					if name == "" {
						name = elem.FileKey
					}
					resources = append(resources, ParsedMessageResource{
						Type:     "file",
						Key:      elem.FileKey,
						FileName: name,
					})
				}
			case "code_block":
				if elem.Text != "" {
					b.WriteString("\n```\n")
					b.WriteString(elem.Text)
					b.WriteString("\n```\n")
				}
			}
		}
		if line := cleanMentions(b.String(), mentions, botOpenID); line != "" {
			lines = append(lines, line)
		}
	}
	return strings.Join(lines, "\n"), resources, botMentioned
}
