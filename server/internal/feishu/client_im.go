package feishu

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/url"
	"strings"
)

type messageIDResp struct {
	apiStatus
	Data struct {
		MessageID string `json:"message_id"`
	} `json:"data"`
}

// SendMessage sends a message to a chat_id, open_id, user_id, or email and returns its message_id.
func (c *Client) SendMessage(ctx context.Context, receiveIDType, receiveID, msgType, contentJSON string) (string, error) {
	if receiveIDType == "" {
		receiveIDType = "chat_id"
	}
	path := "/open-apis/im/v1/messages?receive_id_type=" + url.QueryEscape(receiveIDType)
	body := map[string]any{
		"receive_id": receiveID,
		"msg_type":   msgType,
		"content":    contentJSON,
	}
	resp, err := callAuthed[messageIDResp](c, ctx, http.MethodPost, path, body, "decode send message response")
	if err != nil {
		return "", err
	}
	return resp.Data.MessageID, nil
}

// ReplyMessage replies to an existing Feishu message, optionally inside its thread.
func (c *Client) ReplyMessage(ctx context.Context, parentMessageID, msgType, contentJSON string, replyInThread bool) (string, error) {
	path := "/open-apis/im/v1/messages/" + url.PathEscape(parentMessageID) + "/reply"
	body := map[string]any{
		"msg_type": msgType,
		"content":  contentJSON,
	}
	if replyInThread {
		body["reply_in_thread"] = true
	}
	resp, err := callAuthed[messageIDResp](c, ctx, http.MethodPost, path, body, "decode reply message response")
	if err != nil {
		return "", err
	}
	return resp.Data.MessageID, nil
}

// UpdateCard updates an interactive card message in place.
func (c *Client) UpdateCard(ctx context.Context, messageID, cardJSON string) error {
	path := "/open-apis/im/v1/messages/" + url.PathEscape(messageID)
	_, err := callAuthed[apiStatus](c, ctx, http.MethodPatch, path, map[string]any{
		"content": cardJSON,
	}, "")
	return err
}

// AddReaction adds an emoji reaction (e.g. "THINKING", "Typing", "DONE") to a message.
func (c *Client) AddReaction(ctx context.Context, messageID, emojiType string) (string, error) {
	type reactionResp struct {
		apiStatus
		Data struct {
			ReactionID string `json:"reaction_id"`
		} `json:"data"`
	}
	path := "/open-apis/im/v1/messages/" + url.PathEscape(messageID) + "/reactions"
	resp, err := callAuthed[reactionResp](c, ctx, http.MethodPost, path, map[string]any{
		"reaction_type": map[string]string{"emoji_type": emojiType},
	}, "")
	if err != nil {
		return "", err
	}
	return resp.Data.ReactionID, nil
}

// DeleteReaction removes a previously added emoji reaction from a message.
func (c *Client) DeleteReaction(ctx context.Context, messageID, reactionID string) error {
	if strings.TrimSpace(reactionID) == "" {
		return nil
	}
	path := "/open-apis/im/v1/messages/" + url.PathEscape(messageID) + "/reactions/" + url.PathEscape(reactionID)
	_, err := callAuthed[apiStatus](c, ctx, http.MethodDelete, path, nil, "")
	return err
}

// DownloadMessageResource downloads an image or file attachment referenced by an inbound message.
func (c *Client) DownloadMessageResource(ctx context.Context, messageID, fileKey, resourceType string, maxBytes int64) ([]byte, string, error) {
	token, err := c.TenantAccessToken(ctx)
	if err != nil {
		return nil, "", err
	}
	if resourceType == "" {
		resourceType = "file"
	}
	if maxBytes <= 0 || maxBytes > maxResourceBytes {
		maxBytes = maxResourceBytes
	}
	endpoint := c.baseURL + "/open-apis/im/v1/messages/" + url.PathEscape(messageID) + "/resources/" + url.PathEscape(fileKey) + "?type=" + url.QueryEscape(resourceType)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, "", err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, "", err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		snippet, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		apiErr := parseHTTPAPIError(resp.StatusCode, snippet)
		if isTokenInvalidErr(apiErr) {
			c.invalidateToken(token)
		}
		return nil, "", apiErr
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxBytes+1))
	if err != nil {
		return nil, "", err
	}
	if int64(len(data)) > maxBytes {
		return nil, "", fmt.Errorf("feishu resource exceeds %d bytes", maxBytes)
	}
	return data, resp.Header.Get("Content-Type"), nil
}

// UploadImage uploads an image for sending in IM messages and returns its image_key.
func (c *Client) UploadImage(ctx context.Context, filename string, data []byte) (string, error) {
	if filename == "" {
		filename = "image.png"
	}
	raw, err := c.uploadMultipart(ctx, "/open-apis/im/v1/images", map[string]string{
		"image_type": "message",
	}, "image", filename, data)
	if err != nil {
		return "", err
	}
	var parsed struct {
		apiStatus
		Data struct {
			ImageKey string `json:"image_key"`
		} `json:"data"`
	}
	if err := json.Unmarshal(raw, &parsed); err != nil {
		return "", err
	}
	return parsed.Data.ImageKey, nil
}

// UploadFile uploads a file attachment for sending in IM messages and returns its file_key.
func (c *Client) UploadFile(ctx context.Context, filename string, data []byte) (string, error) {
	if filename == "" {
		filename = "attachment.bin"
	}
	raw, err := c.uploadMultipart(ctx, "/open-apis/im/v1/files", map[string]string{
		"file_type": inferFeishuFileType(filename),
		"file_name": filename,
	}, "file", filename, data)
	if err != nil {
		return "", err
	}
	var parsed struct {
		apiStatus
		Data struct {
			FileKey string `json:"file_key"`
		} `json:"data"`
	}
	if err := json.Unmarshal(raw, &parsed); err != nil {
		return "", err
	}
	return parsed.Data.FileKey, nil
}

func (c *Client) uploadMultipart(ctx context.Context, path string, fields map[string]string, fileField, filename string, data []byte) ([]byte, error) {
	token, err := c.TenantAccessToken(ctx)
	if err != nil {
		return nil, err
	}
	var buf bytes.Buffer
	buf.Grow(len(data) + 512)
	mw := multipart.NewWriter(&buf)
	for k, v := range fields {
		_ = mw.WriteField(k, v)
	}
	part, err := mw.CreateFormFile(fileField, filename)
	if err != nil {
		return nil, err
	}
	if _, err := part.Write(data); err != nil {
		return nil, err
	}
	if err := mw.Close(); err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.baseURL+path, &buf)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseBodyBytes))
	if err != nil {
		return nil, err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		apiErr := parseHTTPAPIError(resp.StatusCode, raw)
		if isTokenInvalidErr(apiErr) {
			c.invalidateToken(token)
		}
		return nil, apiErr
	}
	var st apiStatus
	if err := json.Unmarshal(raw, &st); err != nil {
		return nil, err
	}
	if st.Code != 0 {
		apiErr := &APIError{Code: st.Code, Msg: st.Msg}
		if isTokenInvalidErr(apiErr) {
			c.invalidateToken(token)
		}
		return nil, apiErr
	}
	return raw, nil
}

func inferFeishuFileType(filename string) string {
	lower := strings.ToLower(filename)
	switch {
	case strings.HasSuffix(lower, ".pdf"):
		return "pdf"
	case strings.HasSuffix(lower, ".doc"), strings.HasSuffix(lower, ".docx"):
		return "doc"
	case strings.HasSuffix(lower, ".xls"), strings.HasSuffix(lower, ".xlsx"):
		return "xls"
	case strings.HasSuffix(lower, ".ppt"), strings.HasSuffix(lower, ".pptx"):
		return "ppt"
	case strings.HasSuffix(lower, ".mp4"):
		return "mp4"
	case strings.HasSuffix(lower, ".opus"):
		return "opus"
	default:
		return "stream"
	}
}
