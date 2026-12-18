package infra

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
)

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
