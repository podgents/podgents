package config

import (
	"net"
	"path/filepath"
	"strings"
	"time"

	v1 "github.com/podgents/podgents/contracts/go/v1"
)

// EffectiveEventStreamHeartbeat returns the effective SSE heartbeat period.
func (c Config) EffectiveEventStreamHeartbeat() time.Duration {
	if c.Limits.EventStreamHeartbeat > 0 {
		return c.Limits.EventStreamHeartbeat
	}
	return DefaultEventStreamHeartbeat
}

// EffectiveOfficialDataDir returns the official runtime data directory, defaulting to a sibling of files_dir.
func (c Config) EffectiveOfficialDataDir() string {
	return siblingOfFilesDir(c.OfficialRuntime.DataDir, c.Storage.FilesDir, "runtime")
}

// EffectiveArtifactsCacheDir returns the local cache directory for remote release artifacts, defaulting to a sibling of files_dir.
func (c Config) EffectiveArtifactsCacheDir() string {
	return siblingOfFilesDir(c.Artifacts.CacheDir, c.Storage.FilesDir, "artifacts-cache")
}

func siblingOfFilesDir(configured, filesDir, sibling string) string {
	if dir := strings.TrimSpace(configured); dir != "" {
		return dir
	}
	files := strings.TrimSpace(filesDir)
	if files == "" {
		files = "/data/files"
	}
	return filepath.Join(filepath.Dir(files), sibling)
}

// EffectiveOfficialControlPlaneURL returns the callback URL for the local runtime, preferring loopback over PublicURL.
func (c Config) EffectiveOfficialControlPlaneURL() string {
	if value := strings.TrimSpace(c.OfficialRuntime.ControlPlaneURL); value != "" {
		return strings.TrimRight(value, "/")
	}
	addr := strings.TrimSpace(c.HTTP.Addr)
	if host, port, err := net.SplitHostPort(addr); err == nil && port != "" {
		switch host {
		case "", "0.0.0.0", "::", "[::]":
			host = "127.0.0.1"
		}
		return "http://" + net.JoinHostPort(host, port)
	}
	return strings.TrimRight(c.HTTP.PublicURL, "/")
}

// EffectiveVirtualDesktopMeta resolves the recommended virtual desktop OCI image and selectable tags.
func (c Config) EffectiveVirtualDesktopMeta() v1.MetaVirtualDesktop {
	return v1.BuildVirtualDesktopMeta(
		c.Artifacts.VDesktopImageRepository,
		c.Artifacts.VDesktopImageTag,
		c.Artifacts.VDesktopImageTags,
	)
}

// RequiresDatabase reports whether the command needs a database connection.
func (c Config) RequiresDatabase() bool { return strings.TrimSpace(c.Database.URL) != "" }

// Redacted returns a log-safe config summary without database DSN, tokens, or secrets.
func (c Config) Redacted() map[string]any {
	return map[string]any{
		"environment":   c.Environment,
		"instance_mode": c.InstanceMode,
		"http_addr":     c.HTTP.Addr,
		"public_url":    c.HTTP.PublicURL,
		"machine": map[string]any{
			"connect_token_ttl":  c.Machine.ConnectTokenTTL.String(),
			"heartbeat_interval": c.Machine.HeartbeatInterval.String(),
			"offline_after":      c.Machine.OfflineAfter.String(),
			"credential_ttl":     c.Machine.CredentialTTL.String(),
		},
		"ssh": map[string]any{
			"session_ttl": c.SSH.SessionTTL.String(),
		},
		"providers":    c.Auth.Providers,
		"locales":      c.I18N.Locales,
		"database_set": c.RequiresDatabase(),
		"secrets_key":  c.Secrets.EncryptionKey != "",
		"mail_mode":    c.Auth.Mail.Mode,
		"files_dir":    c.Storage.FilesDir,
		"registration": c.Auth.AllowRegistration,
		"official_runtime": map[string]any{
			"enabled":  c.OfficialRuntime.Enabled,
			"capacity": c.OfficialRuntime.Capacity,
		},
		"llm_enabled":         c.LLM.Enabled(),
		"llm_model":           c.LLM.DefaultModel,
		"llm_embedding_model": c.LLM.EmbeddingModel,
	}
}
