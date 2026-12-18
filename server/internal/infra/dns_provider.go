package infra

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"time"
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
	return strings.TrimSuffix(name, "."+z)
}

func dnsRecordKey(fqdn, value string) string {
	return strings.TrimSuffix(strings.ToLower(strings.TrimSpace(fqdn)), ".") + "\x00" + value
}
