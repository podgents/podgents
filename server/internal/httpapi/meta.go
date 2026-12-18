package httpapi

import (
	"encoding/json"
	"net/http"
	"strconv"
	"strings"
	"time"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/server/internal/config"
)

// featureFlags exposes login methods and session capabilities to the login page;
// the UI must not assume a feature exists or hide the product entry when one is unavailable.
func featureFlags(cfg config.Config) map[string]bool {
	flags := map[string]bool{
		"forgot_password":  cfg.Auth.ForgotPassword,
		"event_stream":     true,
		"elevation":        true,
		"official_runtime": cfg.OfficialRuntime.Enabled,
	}
	for _, provider := range cfg.Auth.Providers {
		switch provider {
		case "password":
			flags["password_login"] = true
		case "email":
			// A code cannot be delivered without a transport; do not advertise a dead method.
			if cfg.Auth.Mail.Mode != config.MailModeNone {
				flags["email_login"] = true
			}
		case "github":
			flags["github_login"] = true
		case "gitlab":
			flags["gitlab_login"] = true
		case "google":
			flags["google_login"] = true
		}
	}
	return flags
}

// instanceMeta builds the contract response from config. Using contract types instead of hand-written maps
// keeps the server response, JSON Schema and TypeScript types from drifting apart.
func instanceMeta(cfg config.Config, version string) v1.InstanceMeta {
	vdMeta := cfg.EffectiveVirtualDesktopMeta()
	return v1.InstanceMeta{
		Version:            version,
		Product:            "podgents",
		APIVersion:         "v1",
		SchemaVersion:      v1.SchemaVersion,
		InstanceMode:       string(cfg.InstanceMode),
		PublicURL:          cfg.HTTP.PublicURL,
		Locales:            cfg.I18N.Locales,
		DefaultLocale:      cfg.I18N.DefaultLocale,
		DesktopDownloadURL: cfg.Desktop.DownloadURL,
		DesktopVersion:     cfg.Artifacts.DesktopVersion,
		ICPNumber:          strings.TrimSpace(cfg.Site.ICPNumber),
		ICPURL:             strings.TrimSpace(cfg.Site.ICPURL),
		Features:           featureFlags(cfg),
		VirtualDesktop:     &vdMeta,
		Support: v1.MetaSupport{
			MinDaemonVersion:     cfg.Support.MinDaemonVersion,
			MinWebVersion:        cfg.Support.MinWebVersion,
			MinKubernetesVersion: cfg.Support.MinKubernetesVersion,
		},
		Limits: v1.MetaLimits{
			RunRetryMaxAttempts:          cfg.Limits.RunRetryMaxAttempts,
			RunHeartbeatTimeoutSeconds:   int(cfg.Limits.RunHeartbeatTimeout.Seconds()),
			ResultSubmitWindowHours:      int(cfg.Limits.ResultSubmitWindow.Hours()),
			LogRetentionDays:             int(cfg.Limits.LogRetention.Hours() / 24),
			MetricsSampleIntervalSeconds: int(cfg.Limits.MetricsSampleInterval.Seconds()),
			EventReplayMax:               cfg.Limits.EventReplayMax,
			MaxUploadBytes:               cfg.Limits.MaxUploadBytes,
			RunContextBudgetTokens:       cfg.Limits.RunContextBudgetTokens,
			EventStreamHeartbeatSeconds:  heartbeatSeconds(cfg.EffectiveEventStreamHeartbeat()),
		},
	}
}

// heartbeatSeconds converts the effective heartbeat interval to whole seconds, rounding up
// so a sub-second value is sent as 1 and clients never treat 0 as "no heartbeat" and disable their watchdog.
func heartbeatSeconds(effective time.Duration) int {
	seconds := int(effective / time.Second)
	if effective%time.Second != 0 {
		seconds++
	}
	if seconds < 1 {
		seconds = 1
	}
	return seconds
}

// cachedMeta returns the pre-encoded JSON payload and strong ETag for /api/v1/meta.
func (s *Server) cachedMeta() (body []byte, lenStr, etag string) {
	s.metaOnce.Do(func() {
		raw, err := json.Marshal(instanceMeta(s.Config, s.Version))
		if err != nil {
			return
		}
		raw = append(raw, '\n')
		s.metaBody = raw
		s.metaLenStr = strconv.Itoa(len(raw))
		s.metaETag = `"` + shortSHA256Hex(raw) + `"`
	})
	return s.metaBody, s.metaLenStr, s.metaETag
}

// handleMeta returns instance metadata without authentication and supports ETag / 304 Not Modified.
func (s *Server) handleMeta(w http.ResponseWriter, r *http.Request) {
	setCorrelationHeaders(w, r)
	body, lenStr, etag := s.cachedMeta()
	if len(body) == 0 {
		writeJSON(w, http.StatusOK, instanceMeta(s.Config, s.Version))
		return
	}
	header := w.Header()
	header.Set("ETag", etag)
	header.Set("Cache-Control", "no-cache")
	if etagMatches(r.Header.Get("If-None-Match"), etag) {
		w.WriteHeader(http.StatusNotModified)
		return
	}
	header.Set("Content-Type", "application/json; charset=utf-8")
	header.Set("Content-Length", lenStr)
	w.WriteHeader(http.StatusOK)
	if r.Method == http.MethodHead {
		return
	}
	_, _ = w.Write(body)
}
