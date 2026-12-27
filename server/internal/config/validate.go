package config

import (
	"encoding/base64"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	v1 "github.com/podgents/podgents/contracts/go/v1"
)

// Validate checks the config. It is shared by service startup and CLI config checks.
func (c Config) Validate() error {
	var problems []string
	add := func(msg string) { problems = append(problems, msg) }

	if c.Deploy.HealthWindow < 0 || c.Deploy.HealthWindow > time.Hour {
		add("deploy.health_window must be between 0 and 1h")
	}
	switch c.Environment {
	case EnvDev, EnvStaging, EnvProd:
	default:
		add(fmt.Sprintf("environment %q is not supported", c.Environment))
	}
	switch c.InstanceMode {
	case ModeHosted, ModeSelfHosted:
	default:
		add(fmt.Sprintf("instance_mode %q is not supported", c.InstanceMode))
	}
	if c.HTTP.Addr == "" {
		add("http.addr is required")
	}
	for _, prefix := range c.HTTP.TrustedProxyCIDRs {
		if !prefix.IsValid() || prefix.Bits() == 0 || prefix.Addr().Is4In6() || prefix != prefix.Masked() {
			add(fmt.Sprintf("http.trusted_proxy_cidrs entry %q must be a canonical IPv4 or IPv6 network with a nonzero prefix length", prefix))
		}
	}
	if c.HTTP.PublicURL == "" {
		add("http.public_url is required")
	} else if parsed, err := url.Parse(c.HTTP.PublicURL); err != nil || parsed.Scheme == "" || parsed.Host == "" {
		add("http.public_url must be an absolute URL")
	}
	if c.Desktop.DownloadURL != "" && !isHTTPURL(c.Desktop.DownloadURL) {
		add("desktop.download_url must be an absolute http(s) URL")
	}
	if raw := strings.TrimSpace(c.Site.ICPURL); raw != "" && !isHTTPURL(raw) {
		add("site.icp_url must be an absolute http(s) URL")
	}
	if c.HTTP.WebDir != "" {
		info, err := os.Stat(c.HTTP.WebDir)
		if err != nil {
			add(fmt.Sprintf("http.web_dir %q is not readable: %v", c.HTTP.WebDir, err))
		} else if !info.IsDir() {
			add(fmt.Sprintf("http.web_dir %q is not a directory", c.HTTP.WebDir))
		} else if _, err := os.Stat(filepath.Join(c.HTTP.WebDir, "index.html")); err != nil {
			add(fmt.Sprintf("http.web_dir %q has no index.html", c.HTTP.WebDir))
		}
	}
	if c.Database.MaxConns <= 0 {
		add("database.max_conns must be positive")
	}

	c.validateAuth(add)
	c.validateSecretsAndI18N(add)
	c.validateLimitsAndRuntime(add)
	c.validateArtifactsAndDevTokens(add)

	if len(problems) > 0 {
		return errors.New("invalid config: " + strings.Join(problems, "; "))
	}
	return nil
}

func (c Config) validateAuth(add func(string)) {
	if len(c.Auth.Providers) == 0 {
		add("auth.providers must not be empty")
	}
	for _, provider := range c.Auth.Providers {
		switch provider {
		case "password", "email", "github", "gitlab", "google":
		default:
			add(fmt.Sprintf("auth provider %q is not supported", provider))
		}
	}
	if c.Auth.SessionTTL <= 0 {
		add("auth.session_ttl must be positive")
	}
	if c.Auth.InvitationTTL <= 0 {
		add("auth.invitation_ttl must be positive")
	}
	if c.Auth.ResetTTL <= 0 {
		add("auth.reset_ttl must be positive")
	}
	if c.Auth.PasswordMinLength < 8 {
		add("auth.password_min_length must be at least 8")
	}
	switch c.Auth.Mail.Mode {
	case MailModeNone:
	case MailModeSMTP:
		if strings.TrimSpace(c.Auth.Mail.Host) == "" {
			add("auth.mail.host is required when mode is smtp")
		}
		if strings.TrimSpace(c.Auth.Mail.From) == "" {
			add("auth.mail.from is required when mode is smtp")
		}
		if c.Auth.Mail.Port < 1 || c.Auth.Mail.Port > 65535 {
			add("auth.mail.port must be between 1 and 65535")
		}
	default:
		add(fmt.Sprintf("auth.mail.mode %q is not supported", c.Auth.Mail.Mode))
	}
}

func (c Config) validateSecretsAndI18N(add func(string)) {
	if c.Secrets.KeyVersion < 1 {
		add("secrets.key_version must be positive")
	}
	if decoded, err := base64.StdEncoding.DecodeString(c.Secrets.EncryptionKey); err != nil || len(decoded) != 32 {
		add("secrets.encryption_key must be base64 of 32 bytes")
	} else if c.Environment != EnvDev && c.Secrets.EncryptionKey == DevSecretKey {
		add("secrets.encryption_key must be unique outside the dev environment")
	}
	if strings.TrimSpace(c.Storage.FilesDir) == "" {
		add("storage.files_dir is required")
	}
	if len(c.I18N.Locales) == 0 {
		add("i18n.locales must not be empty")
	}
	defaultFound := false
	for _, locale := range c.I18N.Locales {
		switch locale {
		case "zh-CN", "en":
		default:
			add(fmt.Sprintf("locale %q is not supported in v1", locale))
		}
		if locale == c.I18N.DefaultLocale {
			defaultFound = true
		}
	}
	if !defaultFound {
		add("i18n.default_locale must be one of i18n.locales")
	}
}

func (c Config) validateLimitsAndRuntime(add func(string)) {
	if c.Limits.RunRetryMaxAttempts <= 0 {
		add("limits.run_retry_max_attempts must be positive")
	}
	if c.Limits.RunHeartbeatTimeout <= 0 {
		add("limits.run_heartbeat_timeout must be positive")
	}
	if c.Limits.RunReconcileTimeout <= 0 {
		add("limits.run_reconcile_timeout must be positive")
	}
	if c.Limits.AutomationRunTimeout <= 0 {
		add("limits.automation_run_timeout must be positive")
	}
	if c.Limits.ResultSubmitWindow <= 0 {
		add("limits.result_submit_window must be positive")
	}
	if c.Limits.AutomationWorkExpiry < 0 {
		add("limits.automation_work_expiry must be zero (never expire) or positive")
	}
	if c.Limits.EventReplayMax <= 0 {
		add("limits.event_replay_max must be positive")
	}
	if c.Limits.RunContextBudgetTokens <= 0 {
		add("limits.run_context_budget_tokens must be positive")
	}
	if c.Limits.SkillAutoUpdateInterval < 0 {
		add("limits.skill_auto_update_interval must be zero (default) or positive")
	}
	if c.Machine.ConnectTokenTTL <= 0 {
		add("machine.connect_token_ttl must be positive")
	}
	if c.Machine.HeartbeatInterval <= 0 {
		add("machine.heartbeat_interval must be positive")
	}
	if c.Machine.OfflineAfter < c.Machine.HeartbeatInterval {
		add("machine.offline_after must be at least machine.heartbeat_interval")
	}
	if c.Agent.ElevationTTL <= 0 {
		add("agent.elevation_ttl must be positive")
	}
	if c.LLM.Timeout <= 0 {
		add("llm.timeout must be positive")
	}
	if raw := strings.TrimSpace(c.LLM.BaseURL); raw != "" && !isHTTPURL(raw) {
		add("llm.base_url must be an absolute http(s) URL")
	}
	if c.Machine.CredentialTTL < 0 {
		add("machine.credential_ttl must be zero (no expiry) or positive")
	}
	if c.SSH.SessionTTL <= 0 {
		add("ssh.session_ttl must be positive")
	}
	if c.OfficialRuntime.Enabled {
		if c.OfficialRuntime.Capacity <= 0 || c.OfficialRuntime.Capacity > 64 {
			add("official_runtime.capacity must be between 1 and 64")
		}
		if raw := strings.TrimSpace(c.OfficialRuntime.ControlPlaneURL); raw != "" && !isHTTPURL(raw) {
			add("official_runtime.control_plane_url must be an absolute http(s) URL")
		}
	}
}

func (c Config) validateArtifactsAndDevTokens(add func(string)) {
	if raw := strings.TrimSpace(c.Artifacts.BaseURL); raw != "" {
		parsed, err := url.Parse(raw)
		if err != nil || parsed.Host == "" || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.RawQuery != "" || parsed.Fragment != "" {
			add("artifacts.base_url must be an absolute http(s) URL without query or fragment")
		}
	}
	if raw := strings.TrimSpace(c.Artifacts.VDesktopImageRepository); raw != "" {
		if len(raw) > 200 || strings.ContainsAny(raw, " \t\r\n@") || strings.HasPrefix(raw, "-") {
			add(fmt.Sprintf("artifacts.vdesktop_image_repository %q is invalid", c.Artifacts.VDesktopImageRepository))
		}
	}
	if raw := strings.TrimSpace(c.Artifacts.VDesktopImageTag); raw != "" {
		if _, err := v1.ValidateVirtualDesktopImageTag(raw); err != nil {
			add(fmt.Sprintf("artifacts.vdesktop_image_tag %q is invalid", c.Artifacts.VDesktopImageTag))
		}
	}
	for _, rawTag := range c.Artifacts.VDesktopImageTags {
		if _, err := v1.ValidateVirtualDesktopImageTag(rawTag); err != nil {
			add(fmt.Sprintf("artifacts.vdesktop_image_tags entry %q is invalid", rawTag))
		}
	}
	if len(c.DevTokens) > 0 && c.Environment != EnvDev {
		add("dev_tokens are only allowed in the dev environment")
	}
	for _, token := range c.DevTokens {
		if token.Token == "" || token.UserID == "" || token.WorkspaceID == "" {
			add("dev_tokens entries require token, user_id and workspace_id")
		}
		switch token.Role {
		case "superadmin", "admin", "member":
		default:
			add(fmt.Sprintf("dev token role %q is not supported", token.Role))
		}
	}
}

func isHTTPURL(raw string) bool {
	parsed, err := url.Parse(raw)
	return err == nil && parsed.Host != "" && (parsed.Scheme == "http" || parsed.Scheme == "https")
}
