package feishu

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"
)

var (
	defaultSafeHTTPClientOnce sync.Once
	defaultSafeHTTPClient     *http.Client
)

func sharedSafeHTTPClient() *http.Client {
	defaultSafeHTTPClientOnce.Do(func() {
		defaultSafeHTTPClient = NewSafeHTTPClient(defaultHTTPTimeout)
	})
	return defaultSafeHTTPClient
}

var blockedWebhookPrefixes = []netip.Prefix{
	netip.MustParsePrefix("0.0.0.0/8"),
	netip.MustParsePrefix("100.64.0.0/10"),
	netip.MustParsePrefix("198.18.0.0/15"),
	netip.MustParsePrefix("240.0.0.0/4"),
	netip.MustParsePrefix("255.255.255.255/32"),
	netip.MustParsePrefix("64:ff9b::/96"),
	netip.MustParsePrefix("64:ff9b:1::/48"),
	netip.MustParsePrefix("100::/64"),
	netip.MustParsePrefix("fec0::/10"),
}

// ValidateWebhookURL checks that a Feishu/Lark custom bot webhook URL is HTTPS and not targeting
// loopback, private, link-local, or internal hosts.
func ValidateWebhookURL(raw string) (*url.URL, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return nil, errors.New("webhook_url is required")
	}
	if len(trimmed) > 2048 {
		return nil, errors.New("webhook_url is too long")
	}
	parsed, err := url.Parse(trimmed)
	if err != nil {
		return nil, errors.New("webhook_url is invalid")
	}
	if !strings.EqualFold(parsed.Scheme, "https") {
		return nil, errors.New("webhook_url must use https")
	}
	if parsed.User != nil {
		return nil, errors.New("webhook_url must not contain credentials")
	}
	host := strings.ToLower(strings.TrimSuffix(strings.TrimSpace(parsed.Hostname()), "."))
	if host == "" {
		return nil, errors.New("webhook_url host is required")
	}
	if isBlockedHost(host) {
		return nil, errors.New("webhook_url host is not allowed")
	}
	if ip, err := netip.ParseAddr(host); err == nil {
		if isBlockedIP(ip) {
			return nil, errors.New("webhook_url IP is not allowed")
		}
	}
	return parsed, nil
}

func isBlockedHost(host string) bool {
	return host == "localhost" ||
		strings.HasSuffix(host, ".localhost") ||
		strings.HasSuffix(host, ".local") ||
		strings.HasSuffix(host, ".internal")
}

func isBlockedIP(addr netip.Addr) bool {
	addr = addr.Unmap()
	if !addr.IsValid() {
		return true
	}
	if addr.IsLoopback() ||
		addr.IsPrivate() ||
		addr.IsLinkLocalUnicast() ||
		addr.IsLinkLocalMulticast() ||
		addr.IsInterfaceLocalMulticast() ||
		addr.IsMulticast() ||
		addr.IsUnspecified() {
		return true
	}
	for _, prefix := range blockedWebhookPrefixes {
		if prefix.Contains(addr) {
			return true
		}
	}
	return false
}

// NewSafeHTTPClient builds an HTTP client that rejects SSRF targets after DNS resolution.
func NewSafeHTTPClient(timeout time.Duration) *http.Client {
	if timeout <= 0 {
		timeout = defaultHTTPTimeout
	}
	return &http.Client{
		Timeout: timeout,
		Transport: &http.Transport{
			Proxy: nil,
			DialContext: func(ctx context.Context, network, address string) (net.Conn, error) {
				host, port, err := net.SplitHostPort(address)
				if err != nil {
					return nil, err
				}
				clean := strings.ToLower(strings.TrimSuffix(strings.TrimSpace(host), "."))
				if isBlockedHost(clean) {
					return nil, errors.New("ssrf_blocked_host")
				}
				dialer := &net.Dialer{Timeout: timeout}
				if ip, err := netip.ParseAddr(clean); err == nil {
					if isBlockedIP(ip) {
						return nil, errors.New("ssrf_blocked_ip")
					}
					return dialer.DialContext(ctx, network, net.JoinHostPort(ip.Unmap().String(), port))
				}
				addrs, err := net.DefaultResolver.LookupIPAddr(ctx, clean)
				if err != nil {
					return nil, err
				}
				for _, addr := range addrs {
					ip, ok := netip.AddrFromSlice(addr.IP)
					if !ok || isBlockedIP(ip) {
						return nil, errors.New("ssrf_blocked_ip")
					}
				}
				if len(addrs) == 0 {
					return nil, errors.New("dns_no_addresses")
				}
				var lastErr error
				for _, addr := range addrs {
					ip, _ := netip.AddrFromSlice(addr.IP)
					conn, dialErr := dialer.DialContext(ctx, network, net.JoinHostPort(ip.Unmap().String(), port))
					if dialErr == nil {
						return conn, nil
					}
					lastErr = dialErr
				}
				return nil, lastErr
			},
			TLSHandshakeTimeout:   10 * time.Second,
			ResponseHeaderTimeout: timeout,
			MaxIdleConns:          32,
			MaxIdleConnsPerHost:   8,
			IdleConnTimeout:       60 * time.Second,
		},
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			return errors.New("redirects are not allowed for webhook delivery")
		},
	}
}

// SignWebhook produces the Feishu custom bot webhook HMAC-SHA256 signature.
func SignWebhook(secret string, timestamp int64) string {
	stringToSign := fmt.Sprintf("%d\n%s", timestamp, secret)
	mac := hmac.New(sha256.New, []byte(stringToSign))
	return base64.StdEncoding.EncodeToString(mac.Sum(nil))
}

// SendWebhookCard delivers an interactive card payload to a Feishu/Lark custom group bot webhook.
func SendWebhookCard(ctx context.Context, httpClient *http.Client, webhookURL, signSecret string, card map[string]any) error {
	payload := map[string]any{
		"msg_type": "interactive",
		"card":     card,
	}
	return SendWebhook(ctx, httpClient, webhookURL, signSecret, payload)
}

// SendWebhook delivers a signed or unsigned JSON payload to a Feishu/Lark custom bot webhook.
func SendWebhook(ctx context.Context, httpClient *http.Client, webhookURL, signSecret string, payload map[string]any) error {
	if httpClient == nil {
		if _, err := ValidateWebhookURL(webhookURL); err != nil {
			return err
		}
		httpClient = sharedSafeHTTPClient()
	}
	bodyMap := make(map[string]any, len(payload)+2)
	for k, v := range payload {
		bodyMap[k] = v
	}
	if secret := strings.TrimSpace(signSecret); secret != "" {
		ts := time.Now().Unix()
		bodyMap["timestamp"] = strconv.FormatInt(ts, 10)
		bodyMap["sign"] = SignWebhook(secret, ts)
	}
	encoded, err := json.Marshal(bodyMap)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, strings.TrimSpace(webhookURL), bytes.NewReader(encoded))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json; charset=utf-8")
	resp, err := httpClient.Do(req)
	if err != nil {
		// Unwrap *url.Error so secret webhook tokens in the URL never leak into error messages or logs.
		var urlErr *url.Error
		if errors.As(err, &urlErr) && urlErr.Err != nil {
			return fmt.Errorf("feishu webhook delivery failed: %w", urlErr.Err)
		}
		return errors.New("feishu webhook delivery failed")
	}
	defer func() { _ = resp.Body.Close() }()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return &APIError{HTTPStatus: resp.StatusCode, Msg: strings.TrimSpace(string(raw))}
	}
	var result struct {
		Code          int    `json:"code"`
		Msg           string `json:"msg"`
		StatusCode    int    `json:"StatusCode"`
		StatusMessage string `json:"StatusMessage"`
	}
	if json.Unmarshal(raw, &result) == nil {
		if result.Code != 0 {
			return &APIError{HTTPStatus: resp.StatusCode, Code: result.Code, Msg: result.Msg}
		}
		if result.StatusCode != 0 {
			return &APIError{HTTPStatus: resp.StatusCode, Code: result.StatusCode, Msg: result.StatusMessage}
		}
	}
	return nil
}
