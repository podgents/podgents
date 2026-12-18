package infra

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"net/mail"
	"net/url"
	"regexp"
	"strings"
	"time"

	"golang.org/x/crypto/acme"
)

const (
	ACMEDirectoryLetsEncrypt        = "https://acme-v02.api.letsencrypt.org/directory"
	ACMEDirectoryLetsEncryptStaging = "https://acme-staging-v02.api.letsencrypt.org/directory"
)

var acmeDomainLabelPattern = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$`)

// TXTLookupFunc resolves DNS TXT records for DNS-01 propagation checks.
type TXTLookupFunc func(ctx context.Context, name string) ([]string, error)

// ACMEIssueRequest describes one ACME certificate issuance or renewal execution.
type ACMEIssueRequest struct {
	WorkspaceID  string
	DirectoryURL string
	Email        string
	Domains      []string
	Provider     DNSProvider
}

// ACMEIssuedCertificate holds the PEM-encoded certificate chain and private key produced by ACME.
type ACMEIssuedCertificate struct {
	CertificatePEM string
	PrivateKeyPEM  string
}

// ACMEIssuer performs an ACME order and returns a signed certificate chain and private key.
type ACMEIssuer interface {
	Issue(ctx context.Context, req ACMEIssueRequest) (ACMEIssuedCertificate, error)
}

// acmeRateLimitError preserves Retry-After hints returned by the ACME server.
type acmeRateLimitError struct {
	err        error
	retryAfter time.Duration
}

// NewACMERateLimitError wraps err with a CA Retry-After duration.
func NewACMERateLimitError(err error, retryAfter time.Duration) error {
	return &acmeRateLimitError{err: err, retryAfter: retryAfter}
}

func (e *acmeRateLimitError) Error() string { return e.err.Error() }
func (e *acmeRateLimitError) Unwrap() error { return e.err }

// normalizeACMEDirectory resolves preset aliases or validates a custom HTTPS ACME directory URL.
func (s *Service) normalizeACMEDirectory(raw string) (string, error) {
	trimmed := strings.TrimSpace(raw)
	switch strings.ToLower(trimmed) {
	case "", "letsencrypt", "letsencrypt_production", "production":
		return ACMEDirectoryLetsEncrypt, nil
	case "letsencrypt_staging", "staging":
		return ACMEDirectoryLetsEncryptStaging, nil
	}
	parsed, err := url.Parse(trimmed)
	if err != nil || parsed.Host == "" || parsed.User != nil || parsed.Fragment != "" {
		return "", errInvalid("acme_directory", "invalid_url")
	}
	scheme := strings.ToLower(parsed.Scheme)
	if scheme != "https" && !(s.opts.AllowInsecureACMEForTest && scheme == "http") {
		return "", errInvalid("acme_directory", "must_use_https")
	}
	if !s.opts.AllowInsecureACMEForTest {
		host := strings.ToLower(parsed.Hostname())
		if host == "" || host == "localhost" || strings.HasSuffix(host, ".localhost") || strings.HasSuffix(host, ".local") {
			return "", errInvalid("acme_directory", "private_host_not_allowed")
		}
		if ip := net.ParseIP(host); ip != nil && isDisallowedACMEIP(ip) {
			return "", errInvalid("acme_directory", "private_host_not_allowed")
		}
	}
	return parsed.String(), nil
}

func isDisallowedACMEIP(ip net.IP) bool {
	if ip == nil {
		return true
	}
	return ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast() ||
		ip.IsLinkLocalMulticast() || ip.IsMulticast() || ip.IsUnspecified()
}

// normalizeACMEEmail validates an optional ACME account contact email.
func normalizeACMEEmail(raw string) (string, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", nil
	}
	if len(trimmed) > 254 {
		return "", errInvalid("acme_email", "too_long")
	}
	parsed, err := mail.ParseAddress(trimmed)
	if err != nil || parsed.Address != trimmed {
		return "", errInvalid("acme_email", "invalid_email")
	}
	return strings.ToLower(trimmed), nil
}

// normalizeACMEDomains validates and deduplicates requested ACME domain names (including single-level wildcards).
func normalizeACMEDomains(raw []string) ([]string, error) {
	if len(raw) == 0 {
		return nil, errInvalid("domains", "required")
	}
	seen := make(map[string]bool, len(raw))
	out := make([]string, 0, len(raw))
	for _, entry := range raw {
		domain := strings.TrimSuffix(strings.ToLower(strings.TrimSpace(entry)), ".")
		if domain == "" || seen[domain] {
			continue
		}
		if !isValidACMEDomain(domain) {
			return nil, errInvalid("domains", "invalid_domain")
		}
		seen[domain] = true
		out = append(out, domain)
	}
	if len(out) == 0 {
		return nil, errInvalid("domains", "required")
	}
	if len(out) > 50 {
		return nil, errInvalid("domains", "too_many_domains")
	}
	return out, nil
}

func isValidACMEDomain(domain string) bool {
	if len(domain) == 0 || len(domain) > 253 {
		return false
	}
	if net.ParseIP(domain) != nil {
		return false
	}
	body := strings.TrimPrefix(domain, "*.")
	if strings.Contains(body, "*") {
		return false
	}
	labels := strings.Split(body, ".")
	if len(labels) < 2 {
		return false
	}
	for _, label := range labels {
		if !acmeDomainLabelPattern.MatchString(label) {
			return false
		}
	}
	return true
}

func (s *Service) acmeHTTPClient() *http.Client {
	if s.opts.ACMEHTTPClient != nil {
		return s.opts.ACMEHTTPClient
	}
	dialer := &net.Dialer{Timeout: 15 * time.Second, KeepAlive: 30 * time.Second}
	transport := &http.Transport{
		Proxy:               http.ProxyFromEnvironment,
		TLSHandshakeTimeout: 15 * time.Second,
		DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
			if s.opts.AllowInsecureACMEForTest {
				return dialer.DialContext(ctx, network, addr)
			}
			host, port, err := net.SplitHostPort(addr)
			if err != nil {
				return nil, err
			}
			ips, err := net.DefaultResolver.LookupIPAddr(ctx, host)
			if err != nil {
				return nil, err
			}
			for _, ipAddr := range ips {
				if isDisallowedACMEIP(ipAddr.IP) {
					return nil, fmt.Errorf("acme host %s resolved to disallowed address", host)
				}
			}
			if len(ips) == 0 {
				return nil, fmt.Errorf("acme host %s resolved to no addresses", host)
			}
			return dialer.DialContext(ctx, network, net.JoinHostPort(ips[0].IP.String(), port))
		},
	}
	return &http.Client{
		Timeout:   60 * time.Second,
		Transport: transport,
	}
}

func wrapACMEError(stage string, err error) error {
	if err == nil {
		return nil
	}
	if retryAfter, limited := acme.RateLimit(err); limited {
		return &acmeRateLimitError{
			err:        fmt.Errorf("acme %s rate limited: %w", stage, err),
			retryAfter: retryAfter,
		}
	}
	return fmt.Errorf("acme %s: %w", stage, err)
}

func sanitizeRenewalError(err error) string {
	if err == nil {
		return ""
	}
	msg := strings.TrimSpace(err.Error())
	msg = strings.ReplaceAll(msg, "\r", " ")
	msg = strings.ReplaceAll(msg, "\n", " ")
	if len(msg) > 500 {
		msg = msg[:500]
	}
	return msg
}
