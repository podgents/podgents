package infra

import (
	"context"
	"crypto/hmac"
	"crypto/sha1"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
)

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
