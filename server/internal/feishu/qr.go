package feishu

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
)

// QRRegistrationBeginResult holds the device authorization parameters returned by Feishu
// so the UI can render a scannable QR code and poll until the user confirms app creation.
type QRRegistrationBeginResult struct {
	Region                  string `json:"region"`
	DeviceCode              string `json:"device_code"`
	UserCode                string `json:"user_code,omitempty"`
	VerificationURI         string `json:"verification_uri"`
	VerificationURIComplete string `json:"verification_uri_complete"`
	ExpiresIn               int    `json:"expires_in"`
	Interval                int    `json:"interval"`
}

// QRRegistrationPollResult holds the status of an in-progress QR app registration session.
type QRRegistrationPollResult struct {
	Status       string `json:"status"` // "pending" | "approved" | "expired" | "denied"
	ClientID     string `json:"client_id,omitempty"`
	ClientSecret string `json:"client_secret,omitempty"`
	UserOpenID   string `json:"user_open_id,omitempty"`
	Error        string `json:"error,omitempty"`
}

// BeginQRRegistration initiates Feishu/Lark's device QR code app provisioning flow.
func BeginQRRegistration(ctx context.Context, httpClient *http.Client, region, customBaseURL string) (QRRegistrationBeginResult, error) {
	httpClient, regRegion, regURL := resolveQRRegistrationEndpoint(httpClient, region, customBaseURL)

	// Best-effort capability probe matching Feishu's registration handshake.
	_, _ = postRegistrationForm(ctx, httpClient, regURL, url.Values{"action": {"init"}})

	form := url.Values{
		"action":                  {"begin"},
		"archetype":               {"PersonalAgent"},
		"auth_method":             {"client_secret"},
		"request_client_metadata": {"true"},
	}
	raw, err := postRegistrationForm(ctx, httpClient, regURL, form)
	if err != nil {
		return QRRegistrationBeginResult{}, err
	}
	var resp struct {
		DeviceCode              string `json:"device_code"`
		UserCode                string `json:"user_code"`
		VerificationURI         string `json:"verification_uri"`
		VerificationURIComplete string `json:"verification_uri_complete"`
		ExpiresIn               int    `json:"expires_in"`
		Interval                int    `json:"interval"`
		Error                   string `json:"error"`
		ErrorDescription        string `json:"error_description"`
	}
	if err := json.Unmarshal(raw, &resp); err != nil {
		return QRRegistrationBeginResult{}, fmt.Errorf("decode qr registration response: %w", err)
	}
	if resp.Error != "" {
		msg := resp.ErrorDescription
		if msg == "" {
			msg = resp.Error
		}
		return QRRegistrationBeginResult{}, errors.New(msg)
	}
	uri := strings.TrimSpace(resp.VerificationURIComplete)
	if uri == "" {
		uri = strings.TrimSpace(resp.VerificationURI)
	}
	if resp.DeviceCode == "" || uri == "" {
		return QRRegistrationBeginResult{}, errors.New("feishu registration endpoint returned incomplete qr data")
	}
	expires := resp.ExpiresIn
	if expires <= 0 {
		expires = 300
	}
	interval := resp.Interval
	if interval <= 0 {
		interval = 3
	}
	return QRRegistrationBeginResult{
		Region:                  regRegion,
		DeviceCode:              resp.DeviceCode,
		UserCode:                resp.UserCode,
		VerificationURI:         resp.VerificationURI,
		VerificationURIComplete: uri,
		ExpiresIn:               expires,
		Interval:                interval,
	}, nil
}

// PollQRRegistration checks whether the user has confirmed app creation on mobile Feishu/Lark.
func PollQRRegistration(ctx context.Context, httpClient *http.Client, region, customBaseURL, deviceCode string) (QRRegistrationPollResult, error) {
	if strings.TrimSpace(deviceCode) == "" {
		return QRRegistrationPollResult{}, errors.New("device_code is required")
	}
	httpClient, _, regURL := resolveQRRegistrationEndpoint(httpClient, region, customBaseURL)

	form := url.Values{
		"action":      {"poll"},
		"device_code": {strings.TrimSpace(deviceCode)},
	}
	raw, err := postRegistrationForm(ctx, httpClient, regURL, form)
	if err != nil {
		return QRRegistrationPollResult{}, err
	}
	var resp struct {
		ClientID         string `json:"client_id"`
		ClientSecret     string `json:"client_secret"`
		Error            string `json:"error"`
		ErrorDescription string `json:"error_description"`
		UserInfo         struct {
			OpenID string `json:"open_id"`
		} `json:"user_info"`
	}
	if err := json.Unmarshal(raw, &resp); err != nil {
		return QRRegistrationPollResult{}, fmt.Errorf("decode qr poll response: %w", err)
	}
	if resp.ClientID != "" && resp.ClientSecret != "" {
		return QRRegistrationPollResult{
			Status:       "approved",
			ClientID:     resp.ClientID,
			ClientSecret: resp.ClientSecret,
			UserOpenID:   resp.UserInfo.OpenID,
		}, nil
	}
	switch strings.ToLower(strings.TrimSpace(resp.Error)) {
	case "", "authorization_pending", "slow_down":
		return QRRegistrationPollResult{Status: "pending"}, nil
	case "expired_token":
		return QRRegistrationPollResult{Status: "expired", Error: resp.ErrorDescription}, nil
	case "access_denied":
		return QRRegistrationPollResult{Status: "denied", Error: resp.ErrorDescription}, nil
	default:
		msg := resp.ErrorDescription
		if msg == "" {
			msg = resp.Error
		}
		return QRRegistrationPollResult{Status: "denied", Error: msg}, nil
	}
}

func resolveQRRegistrationEndpoint(httpClient *http.Client, region, customBaseURL string) (*http.Client, string, string) {
	if httpClient == nil {
		httpClient = &http.Client{Timeout: defaultHTTPTimeout}
	}
	regRegion := NormalizeRegion(region)
	endpoint := strings.TrimRight(strings.TrimSpace(customBaseURL), "/")
	if endpoint == "" {
		endpoint = AccountBaseURL(regRegion)
	}
	return httpClient, regRegion, endpoint + "/oauth/v1/app/registration"
}

func postRegistrationForm(ctx context.Context, httpClient *http.Client, endpoint string, form url.Values) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, strings.NewReader(form.Encode()))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")
	resp, err := httpClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return nil, err
	}
	// Feishu device-poll returns HTTP 400 with {"error":"authorization_pending"} while waiting.
	if resp.StatusCode >= 500 {
		return nil, &APIError{HTTPStatus: resp.StatusCode, Msg: strings.TrimSpace(string(raw))}
	}
	return raw, nil
}
