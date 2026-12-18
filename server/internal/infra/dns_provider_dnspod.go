package infra

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"
)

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
