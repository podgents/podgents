package httpapi

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/podgents/podgents/server/internal/config"
)

func TestCheckWebSocketOrigin(t *testing.T) {
	srv := &Server{
		Config: config.Config{
			HTTP: config.HTTP{
				PublicURL: "https://app.podgents.com",
			},
		},
	}

	cases := []struct {
		name     string
		host     string
		origin   string
		fwdHost  string
		expected bool
	}{
		{
			name:     "no origin header allowed for non-browser clients",
			host:     "127.0.0.1:8080",
			origin:   "",
			expected: true,
		},
		{
			name:     "exact same host allowed",
			host:     "app.podgents.com",
			origin:   "https://app.podgents.com",
			expected: true,
		},
		{
			name:     "forwarded host allowed when proxy rewrites upstream host",
			host:     "127.0.0.1:8080",
			origin:   "https://app.podgents.com",
			fwdHost:  "app.podgents.com",
			expected: true,
		},
		{
			name:     "first forwarded host in chain allowed",
			host:     "controlplane:8080",
			origin:   "https://stage.example.com",
			fwdHost:  "stage.example.com:443, internal.local",
			expected: true,
		},
		{
			name:     "configured public url host allowed when proxy omits forwarded host",
			host:     "127.0.0.1:8080",
			origin:   "https://app.podgents.com",
			expected: true,
		},
		{
			name:     "foreign origin rejected",
			host:     "127.0.0.1:8080",
			origin:   "https://evil.example.net",
			fwdHost:  "app.podgents.com",
			expected: false,
		},
		{
			name:     "malformed origin rejected",
			host:     "app.podgents.com",
			origin:   "://bad-origin",
			expected: false,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, "http://"+tc.host+"/api/v1/bot/stage/web", nil)
			req.Host = tc.host
			if tc.origin != "" {
				req.Header.Set("Origin", tc.origin)
			}
			if tc.fwdHost != "" {
				req.Header.Set("X-Forwarded-Host", tc.fwdHost)
			}
			if got := srv.checkWebSocketOrigin(req); got != tc.expected {
				t.Fatalf("checkWebSocketOrigin() = %v, want %v", got, tc.expected)
			}
		})
	}
}
