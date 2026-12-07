package bot

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
	"time"
)

const maxWatcherRedirects = 5

var blockedWatcherPrefixes = []netip.Prefix{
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

type ipLookupResolver interface {
	LookupIPAddr(ctx context.Context, host string) ([]net.IPAddr, error)
}

// ValidateWatcherURL parses and validates an HTTP watcher URL against SSRF rules.
func ValidateWatcherURL(raw string) (*url.URL, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return nil, invalid("target", "required")
	}
	if len(trimmed) > MaxWatcherTargetBytes {
		return nil, invalid("target", "too_long")
	}
	parsed, err := url.Parse(trimmed)
	if err != nil {
		return nil, invalid("target", "invalid_url")
	}
	scheme := strings.ToLower(parsed.Scheme)
	if scheme != "http" && scheme != "https" {
		return nil, invalid("target", "unsupported_scheme")
	}
	if parsed.User != nil {
		return nil, invalid("target", "userinfo_not_allowed")
	}
	if p := parsed.Port(); p != "" {
		n, err := strconv.Atoi(p)
		if err != nil || n < 1 || n > 65535 {
			return nil, invalid("target", "invalid_port")
		}
	}
	host := strings.ToLower(strings.TrimSuffix(strings.TrimSpace(parsed.Hostname()), "."))
	if host == "" {
		return nil, invalid("target", "host_required")
	}
	if isBlockedWatcherHost(host) {
		return nil, invalid("target", "blocked_host")
	}
	if ip, err := netip.ParseAddr(host); err == nil {
		if isBlockedWatcherIP(ip) {
			return nil, invalid("target", "blocked_ip")
		}
	}
	return parsed, nil
}

func isBlockedWatcherHost(host string) bool {
	return host == "localhost" ||
		strings.HasSuffix(host, ".localhost") ||
		strings.HasSuffix(host, ".local") ||
		strings.HasSuffix(host, ".internal")
}

// isBlockedWatcherIP reports whether an IP belongs to loopback, private, link-local, multicast,
// unspecified, CGNAT, NAT64, or reserved address space.
func isBlockedWatcherIP(addr netip.Addr) bool {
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
	for _, prefix := range blockedWatcherPrefixes {
		if prefix.Contains(addr) {
			return true
		}
	}
	return false
}

// makeSafeWatcherDialContext resolves hostnames once, rejects any blocked IP to prevent DNS
// rebinding, and dials the verified literal IP directly.
func makeSafeWatcherDialContext(resolver ipLookupResolver, timeout time.Duration) func(ctx context.Context, network, address string) (net.Conn, error) {
	if resolver == nil {
		resolver = net.DefaultResolver
	}
	return func(ctx context.Context, network, address string) (net.Conn, error) {
		host, port, err := net.SplitHostPort(address)
		if err != nil {
			return nil, err
		}
		cleanHost := strings.ToLower(strings.TrimSuffix(strings.TrimSpace(host), "."))
		if isBlockedWatcherHost(cleanHost) {
			return nil, errors.New("ssrf_blocked_host")
		}
		dialer := &net.Dialer{Timeout: timeout}
		if ip, err := netip.ParseAddr(cleanHost); err == nil {
			if isBlockedWatcherIP(ip) {
				return nil, errors.New("ssrf_blocked_ip")
			}
			return dialer.DialContext(ctx, network, net.JoinHostPort(ip.Unmap().String(), port))
		}
		addrs, err := resolver.LookupIPAddr(ctx, cleanHost)
		if err != nil {
			return nil, err
		}
		allowed := make([]string, 0, len(addrs))
		for _, item := range addrs {
			ip, ok := netip.AddrFromSlice(item.IP)
			if !ok || isBlockedWatcherIP(ip) {
				return nil, errors.New("ssrf_blocked_ip")
			}
			allowed = append(allowed, ip.Unmap().String())
		}
		if len(allowed) == 0 {
			return nil, errors.New("dns_no_addresses")
		}
		var lastErr error
		for _, targetIP := range allowed {
			conn, dialErr := dialer.DialContext(ctx, network, net.JoinHostPort(targetIP, port))
			if dialErr == nil {
				return conn, nil
			}
			lastErr = dialErr
		}
		return nil, lastErr
	}
}

func newSafeWatcherHTTPClient(timeout time.Duration) *http.Client {
	if timeout <= 0 {
		timeout = time.Duration(DefaultHTTPWatcherTimeoutSeconds) * time.Second
	}
	return &http.Client{
		Timeout: timeout,
		Transport: &http.Transport{
			Proxy:                 nil,
			DialContext:           makeSafeWatcherDialContext(net.DefaultResolver, timeout),
			DisableKeepAlives:     true,
			TLSHandshakeTimeout:   minDuration(timeout, 10*time.Second),
			ResponseHeaderTimeout: timeout,
		},
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= maxWatcherRedirects {
				return errors.New("too_many_redirects")
			}
			if _, err := ValidateWatcherURL(req.URL.String()); err != nil {
				return errors.New("ssrf_redirect_blocked")
			}
			if len(via) > 0 {
				prev := via[len(via)-1]
				if strings.EqualFold(prev.URL.Scheme, "https") && strings.EqualFold(req.URL.Scheme, "http") {
					return errors.New("ssrf_redirect_downgrade")
				}
				if !strings.EqualFold(req.URL.Scheme, via[0].URL.Scheme) || !strings.EqualFold(req.URL.Host, via[0].URL.Host) {
					for k := range req.Header {
						if !strings.EqualFold(k, "User-Agent") && !strings.EqualFold(k, "Accept") {
							req.Header.Del(k)
						}
					}
				}
			}
			return nil
		},
	}
}

func minDuration(a, b time.Duration) time.Duration {
	if a < b {
		return a
	}
	return b
}
