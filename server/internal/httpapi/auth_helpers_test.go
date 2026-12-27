package httpapi

import (
	"net/http/httptest"
	"net/netip"
	"strings"
	"testing"
)

func TestAuthRequestMetaTrustBoundary(t *testing.T) {
	const peer = "10.0.0.1:4321"
	const client = "192.0.2.1"
	for _, tc := range []struct {
		name, remote string
		trusted      bool
		forwarded    []string
		want         string
	}{
		{"disabled", peer, false, []string{client}, "10.0.0.1"},
		{"direct", "198.51.100.1:9999", true, []string{client}, "198.51.100.1"},
		{"no forwarding", peer, true, nil, "10.0.0.1"},
		{"single proxy", peer, true, []string{client}, client},
		{"ignore spoofed prefix", peer, true, []string{"198.51.100.1, 192.0.2.1, 10.0.0.2"}, client},
		{"multiple lines", peer, true, []string{"198.51.100.1", "192.0.2.1, 10.0.0.3"}, client},
		{"IPv6 proxy", "[2001:db8:1::1]:9000", true, []string{"2001:db8:2::01, 10.0.0.2"}, "2001:db8:2::1"},
		{"IPv4 mapped", "[::ffff:10.0.0.1]:99", true, []string{"::ffff:192.0.2.1"}, client},
		{"bad hop", peer, true, []string{"192.0.2.1, bad, 10.0.0.2"}, "10.0.0.1"},
		{"empty hop", peer, true, []string{"192.0.2.1,"}, "10.0.0.1"},
		{"zoned", peer, true, []string{"fe80::1%other"}, "10.0.0.1"},
		{"all trusted", peer, true, []string{"10.0.0.3, 10.0.0.2"}, "10.0.0.1"},
		{"too many hops", peer, true, []string{client + strings.Repeat(",10.0.0.2", 32)}, "10.0.0.1"},
		{"unknown peer", "local", true, []string{client}, "local"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := &Server{}
			if tc.trusted {
				s.Config.HTTP.TrustedProxyCIDRs = []netip.Prefix{netip.MustParsePrefix("10.0.0.0/24"), netip.MustParsePrefix("2001:db8:1::/48")}
			}
			r := httptest.NewRequest("POST", "/", nil)
			r.RemoteAddr = tc.remote
			r.Header.Set("X-Real-IP", "203.0.113.1")
			for _, line := range tc.forwarded {
				r.Header.Add("X-Forwarded-For", line)
			}
			if got := s.authRequestMeta(r).ClientIP; got != tc.want {
				t.Fatalf("client IP = %q, want %q", got, tc.want)
			}
		})
	}
}
