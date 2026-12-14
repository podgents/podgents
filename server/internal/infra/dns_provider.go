package infra

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha1"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
)

// DNSProviderField describes one credential field required by a DNS provider.
type DNSProviderField struct {
	Key      string `json:"key"`
	Label    string `json:"label"`
	Secret   bool   `json:"secret"`
	Required bool   `json:"required"`
}

// DNSProviderSpec describes a supported DNS-01 provider and its credential schema.
type DNSProviderSpec struct {
	ID     string             `json:"id"`
	Name   string             `json:"name"`
	Fields []DNSProviderField `json:"fields"`
}

// DNSProvider creates and removes ACME DNS-01 TXT challenge records.
type DNSProvider interface {
	Present(ctx context.Context, fqdn, value string) error
	CleanUp(ctx context.Context, fqdn, value string) error
}

// DNSProviderFactory builds a DNSProvider from decrypted provider credentials.
type DNSProviderFactory func(provider string, credentials map[string]string, client *http.Client) (DNSProvider, error)

var supportedDNSProviders = []DNSProviderSpec{
	{
		ID:   "cloudflare",
		Name: "Cloudflare",
		Fields: []DNSProviderField{
			{Key: "api_token", Label: "API Token", Secret: true, Required: true},
		},
	},
	{
		ID:   "alidns",
		Name: "Alibaba Cloud DNS",
		Fields: []DNSProviderField{
			{Key: "access_key_id", Label: "AccessKey ID", Secret: true, Required: true},
			{Key: "access_key_secret", Label: "AccessKey Secret", Secret: true, Required: true},
		},
	},
	{
		ID:   "dnspod",
		Name: "Tencent Cloud DNSPod",
		Fields: []DNSProviderField{
			{Key: "secret_id", Label: "SecretId", Secret: true, Required: true},
			{Key: "secret_key", Label: "SecretKey", Secret: true, Required: true},
		},
	},
}

// SupportedDNSProviders returns the static catalog of supported DNS-01 providers.
func SupportedDNSProviders() []DNSProviderSpec {
	out := make([]DNSProviderSpec, len(supportedDNSProviders))
	for i, spec := range supportedDNSProviders {
		fields := make([]DNSProviderField, len(spec.Fields))
		copy(fields, spec.Fields)
		spec.Fields = fields
		out[i] = spec
	}
	return out
}

func findDNSProviderSpec(provider string) (DNSProviderSpec, bool) {
	normalized := strings.ToLower(strings.TrimSpace(provider))
	for _, spec := range supportedDNSProviders {
		if spec.ID == normalized {
			return spec, true
		}
	}
	return DNSProviderSpec{}, false
}

// validateDNSProviderCredentials normalizes and validates credentials for a provider.
func validateDNSProviderCredentials(provider string, credentials map[string]string) (string, map[string]string, error) {
	spec, ok := findDNSProviderSpec(provider)
	if !ok {
		return "", nil, errInvalid("provider", "unsupported_dns_provider")
	}
	allowed := make(map[string]DNSProviderField, len(spec.Fields))
	for _, field := range spec.Fields {
		allowed[field.Key] = field
	}
	cleaned := make(map[string]string, len(spec.Fields))
	for key, raw := range credentials {
		k := strings.TrimSpace(key)
		if _, known := allowed[k]; !known {
			return "", nil, errInvalid("credentials."+k, "unknown_field")
		}
		cleaned[k] = strings.TrimSpace(raw)
	}
	for _, field := range spec.Fields {
		if field.Required && cleaned[field.Key] == "" {
			return "", nil, errInvalid("credentials."+field.Key, "required")
		}
	}
	return spec.ID, cleaned, nil
}

// defaultDNSProviderFactory constructs the built-in DNS-01 provider implementation.
func defaultDNSProviderFactory(provider string, credentials map[string]string, client *http.Client) (DNSProvider, error) {
	if client == nil {
		client = &http.Client{Timeout: 20 * time.Second}
	}
	switch strings.ToLower(strings.TrimSpace(provider)) {
	case "cloudflare":
		token := strings.TrimSpace(credentials["api_token"])
		if token == "" {
			return nil, fmt.Errorf("cloudflare api_token is required")
		}
		return &cloudflareDNSProvider{
			apiToken: token,
			baseURL:  "https://api.cloudflare.com/client/v4",
			client:   client,
			records:  map[string][]cloudflareRecordRef{},
		}, nil
	case "alidns":
		keyID := strings.TrimSpace(credentials["access_key_id"])
		keySecret := strings.TrimSpace(credentials["access_key_secret"])
		if keyID == "" || keySecret == "" {
			return nil, fmt.Errorf("alidns access_key_id and access_key_secret are required")
		}
		return &alidnsProvider{
			accessKeyID:     keyID,
			accessKeySecret: keySecret,
			endpoint:        "https://alidns.aliyuncs.com/",
			client:          client,
			records:         map[string][]string{},
		}, nil
	case "dnspod":
		secretID := strings.TrimSpace(credentials["secret_id"])
		secretKey := strings.TrimSpace(credentials["secret_key"])
		if secretID == "" || secretKey == "" {
			return nil, fmt.Errorf("dnspod secret_id and secret_key are required")
		}
		return &dnspodProvider{
			secretID:  secretID,
			secretKey: secretKey,
			endpoint:  "https://dnspod.tencentcloudapi.com",
			host:      "dnspod.tencentcloudapi.com",
			client:    client,
			records:   map[string][]dnspodRecordRef{},
		}, nil
	default:
		return nil, fmt.Errorf("unsupported dns provider %q", provider)
	}
}

// dnsZoneCandidates returns parent domain candidates from most specific to root (at least 2 labels).
func dnsZoneCandidates(fqdn string) []string {
	trimmed := strings.TrimSuffix(strings.ToLower(strings.TrimSpace(fqdn)), ".")
	labels := strings.Split(trimmed, ".")
	if len(labels) < 2 {
		return nil
	}
	out := make([]string, 0, len(labels)-1)
	for i := 0; i <= len(labels)-2; i++ {
		if labels[i] == "_acme-challenge" && i == 0 {
			continue
		}
		out = append(out, strings.Join(labels[i:], "."))
	}
	return out
}

func dnsSubdomain(fqdn, zone string) string {
	name := strings.TrimSuffix(strings.ToLower(strings.TrimSpace(fqdn)), ".")
	z := strings.TrimSuffix(strings.ToLower(strings.TrimSpace(zone)), ".")
	if name == z {
		return "@"
	}
	suffix := "." + z
	return strings.TrimSuffix(name, suffix)
}

func dnsRecordKey(fqdn, value string) string {
	return strings.TrimSuffix(strings.ToLower(strings.TrimSpace(fqdn)), ".") + "\x00" + value
}

// --- Cloudflare DNS-01 Provider ---

type cloudflareRecordRef struct {
	zoneID   string
	recordID string
}

type cloudflareDNSProvider struct {
	apiToken string
	baseURL  string
	client   *http.Client
	mu       sync.Mutex
	records  map[string][]cloudflareRecordRef
}

func (p *cloudflareDNSProvider) do(ctx context.Context, method, path string, body any, out any) error {
	var reader io.Reader
	if body != nil {
		payload, err := json.Marshal(body)
		if err != nil {
			return err
		}
		reader = bytes.NewReader(payload)
	}
	req, err := http.NewRequestWithContext(ctx, method, strings.TrimRight(p.baseURL, "/")+path, reader)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+p.apiToken)
	req.Header.Set("Accept", "application/json")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := p.client.Do(req)
	if err != nil {
		return fmt.Errorf("cloudflare api request failed: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return fmt.Errorf("cloudflare api read failed: %w", err)
	}
	var envelope struct {
		Success bool `json:"success"`
		Errors  []struct {
			Code    int    `json:"code"`
			Message string `json:"message"`
		} `json:"errors"`
		Result json.RawMessage `json:"result"`
	}
	if err := json.Unmarshal(raw, &envelope); err != nil {
		return fmt.Errorf("cloudflare api returned HTTP %d", resp.StatusCode)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 || !envelope.Success {
		if len(envelope.Errors) > 0 {
			return fmt.Errorf("cloudflare api error (%d): %s", envelope.Errors[0].Code, envelope.Errors[0].Message)
		}
		return fmt.Errorf("cloudflare api returned HTTP %d", resp.StatusCode)
	}
	if out != nil && len(envelope.Result) > 0 {
		if err := json.Unmarshal(envelope.Result, out); err != nil {
			return fmt.Errorf("cloudflare api decode result: %w", err)
		}
	}
	return nil
}

func (p *cloudflareDNSProvider) findZoneID(ctx context.Context, fqdn string) (string, error) {
	for _, candidate := range dnsZoneCandidates(fqdn) {
		var zones []struct {
			ID   string `json:"id"`
			Name string `json:"name"`
		}
		path := "/zones?name=" + url.QueryEscape(candidate) + "&status=active&per_page=1"
		if err := p.do(ctx, http.MethodGet, path, nil, &zones); err != nil {
			return "", err
		}
		for _, zone := range zones {
			if strings.EqualFold(zone.Name, candidate) && zone.ID != "" {
				return zone.ID, nil
			}
		}
	}
	return "", fmt.Errorf("cloudflare zone not found for %s", strings.TrimSuffix(fqdn, "."))
}

func (p *cloudflareDNSProvider) Present(ctx context.Context, fqdn, value string) error {
	zoneID, err := p.findZoneID(ctx, fqdn)
	if err != nil {
		return err
	}
	name := strings.TrimSuffix(strings.ToLower(strings.TrimSpace(fqdn)), ".")
	var created struct {
		ID string `json:"id"`
	}
	err = p.do(ctx, http.MethodPost, "/zones/"+url.PathEscape(zoneID)+"/dns_records", map[string]any{
		"type":    "TXT",
		"name":    name,
		"content": value,
		"ttl":     120,
	}, &created)
	if err != nil {
		return err
	}
	key := dnsRecordKey(fqdn, value)
	p.mu.Lock()
	p.records[key] = append(p.records[key], cloudflareRecordRef{zoneID: zoneID, recordID: created.ID})
	p.mu.Unlock()
	return nil
}

func (p *cloudflareDNSProvider) CleanUp(ctx context.Context, fqdn, value string) error {
	key := dnsRecordKey(fqdn, value)
	p.mu.Lock()
	refs := p.records[key]
	delete(p.records, key)
	p.mu.Unlock()

	if len(refs) == 0 {
		zoneID, err := p.findZoneID(ctx, fqdn)
		if err != nil {
			return err
		}
		name := strings.TrimSuffix(strings.ToLower(strings.TrimSpace(fqdn)), ".")
		var existing []struct {
			ID string `json:"id"`
		}
		q := "/zones/" + url.PathEscape(zoneID) + "/dns_records?type=TXT&name=" + url.QueryEscape(name) + "&content=" + url.QueryEscape(value)
		if err := p.do(ctx, http.MethodGet, q, nil, &existing); err != nil {
			return err
		}
		for _, item := range existing {
			refs = append(refs, cloudflareRecordRef{zoneID: zoneID, recordID: item.ID})
		}
	}
	var firstErr error
	for _, ref := range refs {
		if ref.recordID == "" {
			continue
		}
		err := p.do(ctx, http.MethodDelete, "/zones/"+url.PathEscape(ref.zoneID)+"/dns_records/"+url.PathEscape(ref.recordID), nil, nil)
		if err != nil && firstErr == nil {
			firstErr = err
		}
	}
	return firstErr
}

// --- Alibaba Cloud DNS (AliDNS) Provider ---

type alidnsProvider struct {
	accessKeyID     string
	accessKeySecret string
	endpoint        string
	client          *http.Client
	mu              sync.Mutex
	records         map[string][]string
}

func aliyunPercentEncode(s string) string {
	encoded := url.QueryEscape(s)
	encoded = strings.ReplaceAll(encoded, "+", "%20")
	encoded = strings.ReplaceAll(encoded, "*", "%2A")
	encoded = strings.ReplaceAll(encoded, "%7E", "~")
	return encoded
}

func (p *alidnsProvider) do(ctx context.Context, action string, params map[string]string, out any) error {
	all := map[string]string{
		"AccessKeyId":      p.accessKeyID,
		"Action":           action,
		"Format":           "JSON",
		"SignatureMethod":  "HMAC-SHA1",
		"SignatureNonce":   uuid.NewString(),
		"SignatureVersion": "1.0",
		"Timestamp":        time.Now().UTC().Format("2006-01-02T15:04:05Z"),
		"Version":          "2015-01-09",
	}
	for k, v := range params {
		all[k] = v
	}
	keys := make([]string, 0, len(all))
	for k := range all {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	parts := make([]string, 0, len(keys))
	for _, k := range keys {
		parts = append(parts, aliyunPercentEncode(k)+"="+aliyunPercentEncode(all[k]))
	}
	canonical := strings.Join(parts, "&")
	stringToSign := "POST&%2F&" + aliyunPercentEncode(canonical)
	mac := hmac.New(sha1.New, []byte(p.accessKeySecret+"&"))
	mac.Write([]byte(stringToSign))
	signature := base64.StdEncoding.EncodeToString(mac.Sum(nil))
	body := canonical + "&Signature=" + aliyunPercentEncode(signature)

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, p.endpoint, strings.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	resp, err := p.client.Do(req)
	if err != nil {
		return fmt.Errorf("alidns request failed: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return fmt.Errorf("alidns read failed: %w", err)
	}
	var errResp struct {
		Code    string `json:"Code"`
		Message string `json:"Message"`
	}
	_ = json.Unmarshal(raw, &errResp)
	if resp.StatusCode < 200 || resp.StatusCode >= 300 || errResp.Code != "" {
		if errResp.Code != "" {
			return fmt.Errorf("alidns error (%s): %s", errResp.Code, errResp.Message)
		}
		return fmt.Errorf("alidns returned HTTP %d", resp.StatusCode)
	}
	if out != nil && len(raw) > 0 {
		if err := json.Unmarshal(raw, out); err != nil {
			return fmt.Errorf("alidns decode response: %w", err)
		}
	}
	return nil
}

func (p *alidnsProvider) findZone(ctx context.Context, fqdn string) (string, error) {
	for _, candidate := range dnsZoneCandidates(fqdn) {
		var res struct {
			Domains struct {
				Domain []struct {
					DomainName string `json:"DomainName"`
				} `json:"Domain"`
			} `json:"Domains"`
		}
		if err := p.do(ctx, "DescribeDomains", map[string]string{"KeyWord": candidate, "PageSize": "50"}, &res); err != nil {
			return "", err
		}
		for _, item := range res.Domains.Domain {
			if strings.EqualFold(item.DomainName, candidate) {
				return strings.ToLower(item.DomainName), nil
			}
		}
	}
	return "", fmt.Errorf("alidns zone not found for %s", strings.TrimSuffix(fqdn, "."))
}

func (p *alidnsProvider) Present(ctx context.Context, fqdn, value string) error {
	zone, err := p.findZone(ctx, fqdn)
	if err != nil {
		return err
	}
	rr := dnsSubdomain(fqdn, zone)
	var res struct {
		RecordId string `json:"RecordId"`
	}
	err = p.do(ctx, "AddDomainRecord", map[string]string{
		"DomainName": zone,
		"RR":         rr,
		"Type":       "TXT",
		"Value":      value,
		"TTL":        "600",
	}, &res)
	if err != nil {
		return err
	}
	key := dnsRecordKey(fqdn, value)
	p.mu.Lock()
	p.records[key] = append(p.records[key], res.RecordId)
	p.mu.Unlock()
	return nil
}

func (p *alidnsProvider) CleanUp(ctx context.Context, fqdn, value string) error {
	key := dnsRecordKey(fqdn, value)
	p.mu.Lock()
	ids := p.records[key]
	delete(p.records, key)
	p.mu.Unlock()

	if len(ids) == 0 {
		zone, err := p.findZone(ctx, fqdn)
		if err != nil {
			return err
		}
		rr := dnsSubdomain(fqdn, zone)
		var res struct {
			DomainRecords struct {
				Record []struct {
					RecordId string `json:"RecordId"`
					RR       string `json:"RR"`
					Value    string `json:"Value"`
				} `json:"Record"`
			} `json:"DomainRecords"`
		}
		if err := p.do(ctx, "DescribeDomainRecords", map[string]string{
			"DomainName":   zone,
			"RRKeyWord":    rr,
			"Type":         "TXT",
			"ValueKeyWord": value,
		}, &res); err != nil {
			return err
		}
		for _, rec := range res.DomainRecords.Record {
			if strings.EqualFold(rec.RR, rr) && rec.Value == value {
				ids = append(ids, rec.RecordId)
			}
		}
	}
	var firstErr error
	for _, id := range ids {
		if id == "" {
			continue
		}
		if err := p.do(ctx, "DeleteDomainRecord", map[string]string{"RecordId": id}, nil); err != nil && firstErr == nil {
			firstErr = err
		}
	}
	return firstErr
}

// --- Tencent Cloud DNSPod Provider ---

type dnspodRecordRef struct {
	domain   string
	recordID uint64
}

type dnspodProvider struct {
	secretID  string
	secretKey string
	endpoint  string
	host      string
	client    *http.Client
	mu        sync.Mutex
	records   map[string][]dnspodRecordRef
}

func tc3HMACSHA256(key []byte, message string) []byte {
	mac := hmac.New(sha256.New, key)
	mac.Write([]byte(message))
	return mac.Sum(nil)
}

func (p *dnspodProvider) do(ctx context.Context, action string, body any, out any) error {
	payload, err := json.Marshal(body)
	if err != nil {
		return err
	}
	now := time.Now().UTC()
	timestamp := strconv.FormatInt(now.Unix(), 10)
	date := now.Format("2006-01-02")
	service := "dnspod"
	contentType := "application/json; charset=utf-8"
	host := p.host
	if host == "" {
		if parsed, err := url.Parse(p.endpoint); err == nil {
			host = parsed.Host
		}
	}

	payloadHash := sha256.Sum256(payload)
	canonicalHeaders := fmt.Sprintf("content-type:%s\nhost:%s\nx-tc-action:%s\n",
		contentType, host, strings.ToLower(action))
	signedHeaders := "content-type;host;x-tc-action"
	canonicalRequest := strings.Join([]string{
		"POST",
		"/",
		"",
		canonicalHeaders,
		signedHeaders,
		hex.EncodeToString(payloadHash[:]),
	}, "\n")
	credScope := date + "/" + service + "/tc3_request"
	reqHash := sha256.Sum256([]byte(canonicalRequest))
	stringToSign := strings.Join([]string{
		"TC3-HMAC-SHA256",
		timestamp,
		credScope,
		hex.EncodeToString(reqHash[:]),
	}, "\n")
	secretDate := tc3HMACSHA256([]byte("TC3"+p.secretKey), date)
	secretService := tc3HMACSHA256(secretDate, service)
	secretSigning := tc3HMACSHA256(secretService, "tc3_request")
	signature := hex.EncodeToString(tc3HMACSHA256(secretSigning, stringToSign))
	authorization := fmt.Sprintf("TC3-HMAC-SHA256 Credential=%s/%s, SignedHeaders=%s, Signature=%s",
		p.secretID, credScope, signedHeaders, signature)

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, p.endpoint, bytes.NewReader(payload))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", contentType)
	req.Header.Set("Host", host)
	req.Header.Set("X-TC-Action", action)
	req.Header.Set("X-TC-Version", "2021-03-23")
	req.Header.Set("X-TC-Timestamp", timestamp)
	req.Header.Set("Authorization", authorization)

	resp, err := p.client.Do(req)
	if err != nil {
		return fmt.Errorf("dnspod request failed: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return fmt.Errorf("dnspod read failed: %w", err)
	}
	var envelope struct {
		Response json.RawMessage `json:"Response"`
	}
	if err := json.Unmarshal(raw, &envelope); err != nil {
		return fmt.Errorf("dnspod returned HTTP %d", resp.StatusCode)
	}
	var errBody struct {
		Error *struct {
			Code    string `json:"Code"`
			Message string `json:"Message"`
		} `json:"Error"`
	}
	_ = json.Unmarshal(envelope.Response, &errBody)
	if resp.StatusCode < 200 || resp.StatusCode >= 300 || errBody.Error != nil {
		if errBody.Error != nil {
			return fmt.Errorf("dnspod error (%s): %s", errBody.Error.Code, errBody.Error.Message)
		}
		return fmt.Errorf("dnspod returned HTTP %d", resp.StatusCode)
	}
	if out != nil && len(envelope.Response) > 0 {
		if err := json.Unmarshal(envelope.Response, out); err != nil {
			return fmt.Errorf("dnspod decode response: %w", err)
		}
	}
	return nil
}

func (p *dnspodProvider) findZone(ctx context.Context, fqdn string) (string, error) {
	for _, candidate := range dnsZoneCandidates(fqdn) {
		var res struct {
			DomainInfo struct {
				Domain string `json:"Domain"`
			} `json:"DomainInfo"`
		}
		err := p.do(ctx, "DescribeDomain", map[string]any{"Domain": candidate}, &res)
		if err == nil && strings.EqualFold(res.DomainInfo.Domain, candidate) {
			return strings.ToLower(res.DomainInfo.Domain), nil
		}
	}
	return "", fmt.Errorf("dnspod zone not found for %s", strings.TrimSuffix(fqdn, "."))
}

func (p *dnspodProvider) Present(ctx context.Context, fqdn, value string) error {
	zone, err := p.findZone(ctx, fqdn)
	if err != nil {
		return err
	}
	sub := dnsSubdomain(fqdn, zone)
	var res struct {
		RecordId uint64 `json:"RecordId"`
	}
	err = p.do(ctx, "CreateRecord", map[string]any{
		"Domain":     zone,
		"SubDomain":  sub,
		"RecordType": "TXT",
		"RecordLine": "默认",
		"Value":      value,
		"TTL":        600,
	}, &res)
	if err != nil {
		return err
	}
	key := dnsRecordKey(fqdn, value)
	p.mu.Lock()
	p.records[key] = append(p.records[key], dnspodRecordRef{domain: zone, recordID: res.RecordId})
	p.mu.Unlock()
	return nil
}

func (p *dnspodProvider) CleanUp(ctx context.Context, fqdn, value string) error {
	key := dnsRecordKey(fqdn, value)
	p.mu.Lock()
	refs := p.records[key]
	delete(p.records, key)
	p.mu.Unlock()

	if len(refs) == 0 {
		zone, err := p.findZone(ctx, fqdn)
		if err != nil {
			return err
		}
		sub := dnsSubdomain(fqdn, zone)
		var res struct {
			RecordList []struct {
				RecordId uint64 `json:"RecordId"`
				Value    string `json:"Value"`
			} `json:"RecordList"`
		}
		if err := p.do(ctx, "DescribeRecordList", map[string]any{
			"Domain":     zone,
			"Subdomain":  sub,
			"RecordType": "TXT",
		}, &res); err != nil {
			return err
		}
		for _, rec := range res.RecordList {
			if rec.Value == value {
				refs = append(refs, dnspodRecordRef{domain: zone, recordID: rec.RecordId})
			}
		}
	}
	var firstErr error
	for _, ref := range refs {
		if ref.recordID == 0 {
			continue
		}
		err := p.do(ctx, "DeleteRecord", map[string]any{
			"Domain":   ref.domain,
			"RecordId": ref.recordID,
		}, nil)
		if err != nil && firstErr == nil {
			firstErr = err
		}
	}
	return firstErr
}
