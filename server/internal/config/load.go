package config

import (
	"fmt"
	"net/netip"
	"os"
	"strconv"
	"strings"
	"time"

	"gopkg.in/yaml.v3"
)

// Default returns the built-in default config for self-hosting and local development.
func Default() Config {
	return Config{
		Environment:  EnvDev,
		InstanceMode: ModeSelfHosted,
		HTTP: HTTP{
			Addr:            ":8080",
			PublicURL:       "http://localhost:8080",
			ReadTimeout:     30 * time.Second,
			WriteTimeout:    0,
			IdleTimeout:     120 * time.Second,
			ShutdownTimeout: 15 * time.Second,
			Compress:        true,
		},
		Desktop: Desktop{
			DownloadURL: "https://github.com/podgents/podgents/releases",
		},
		Artifacts: Artifacts{
			GitHubRepo: "podgents/podgents",
		},
		Database: Database{
			URL:            "",
			MaxConns:       10,
			ConnectTimeout: 5 * time.Second,
			AutoMigrate:    false,
		},
		Auth: Auth{
			Providers:         []string{"password"},
			ForgotPassword:    true,
			SessionTTL:        30 * 24 * time.Hour,
			AllowRegistration: true,
			InvitationTTL:     7 * 24 * time.Hour,
			ResetTTL:          2 * time.Hour,
			PasswordMinLength: 8,
			GitHub:            defaultOAuthProvider("github"),
			GitLab:            defaultOAuthProvider("gitlab"),
			Google:            defaultOAuthProvider("google"),
			Mail:              Mail{Mode: MailModeNone, Port: 587},
		},
		I18N: I18N{
			Locales:       []string{"zh-CN", "en"},
			DefaultLocale: "en",
		},
		Agent: Agent{ElevationTTL: 15 * time.Minute},
		LLM:   LLM{Timeout: 6 * time.Second},
		Deploy: Deploy{
			HealthWindow:       2 * time.Minute,
			RolloutTimeout:     2 * time.Minute,
			PollInterval:       2 * time.Second,
			MaxLogLines:        1000,
			LogFollowHeartbeat: 15 * time.Second,
		},
		Machine: Machine{
			ConnectTokenTTL:   30 * time.Minute,
			HeartbeatInterval: 30 * time.Second,
			OfflineAfter:      90 * time.Second,
			CredentialTTL:     0,
		},
		SSH:             SSH{SessionTTL: 8 * time.Hour},
		OfficialRuntime: OfficialRuntime{Enabled: false, Capacity: 1},
		Limits: Limits{
			RunRetryMaxAttempts:     5,
			RunHeartbeatTimeout:     45 * time.Second,
			RunReconcileTimeout:     60 * time.Minute,
			ResultSubmitWindow:      7 * 24 * time.Hour,
			AutomationWorkExpiry:    12 * time.Hour,
			AutomationRunTimeout:    45 * time.Minute,
			LogRetention:            14 * 24 * time.Hour,
			MetricsSampleInterval:   15 * time.Second,
			EventReplayMax:          2000,
			EventStreamHeartbeat:    DefaultEventStreamHeartbeat,
			MaxUploadBytes:          64 << 20,
			RunContextBudgetTokens:  12000,
			SkillAutoUpdateInterval: 15 * time.Minute,
		},
		Support: Support{
			MinDaemonVersion:     "0.1.0",
			MinWebVersion:        "0.1.0",
			MinKubernetesVersion: "1.27",
		},
		Log:     Log{Level: "info", Format: "json"},
		Secrets: Secrets{EncryptionKey: DevSecretKey, KeyVersion: 1},
		Storage: Storage{FilesDir: "data/files"},
	}
}

func defaultOAuthProvider(kind string) OAuthProvider {
	switch kind {
	case "github":
		return OAuthProvider{
			AuthorizeURL: "https://github.com/login/oauth/authorize",
			TokenURL:     "https://github.com/login/oauth/access_token",
			UserInfoURL:  "https://api.github.com/user",
			Scopes:       []string{"read:user", "user:email"},
		}
	case "google":
		return OAuthProvider{
			AuthorizeURL: "https://accounts.google.com/o/oauth2/v2/auth",
			TokenURL:     "https://oauth2.googleapis.com/token",
			UserInfoURL:  "https://openidconnect.googleapis.com/v1/userinfo",
			Scopes:       []string{"openid", "email", "profile"},
		}
	default:
		return OAuthProvider{
			AuthorizeURL: "https://gitlab.com/oauth/authorize",
			TokenURL:     "https://gitlab.com/oauth/token",
			UserInfoURL:  "https://gitlab.com/api/v4/user",
			Scopes:       []string{"read_user"},
		}
	}
}

// Load reads the config file (path may be empty), applies env overrides, and validates.
func Load(path string) (Config, error) {
	cfg := Default()
	if path != "" {
		data, err := os.ReadFile(path)
		if err != nil {
			return cfg, fmt.Errorf("read config %s: %w", path, err)
		}
		if err := yaml.Unmarshal(data, &cfg); err != nil {
			return cfg, fmt.Errorf("parse config %s: %w", path, err)
		}
	}
	if err := applyEnv(&cfg); err != nil {
		return cfg, err
	}
	if err := cfg.Validate(); err != nil {
		return cfg, err
	}
	return cfg, nil
}

func applyEnv(cfg *Config) error {
	for _, b := range []struct {
		key string
		dst *string
	}{
		{"PODGENTS_ENV", (*string)(&cfg.Environment)},
		{"PODGENTS_INSTANCE_MODE", (*string)(&cfg.InstanceMode)},
		{"PODGENTS_HTTP_ADDR", &cfg.HTTP.Addr},
		{"PODGENTS_HTTP_WEB_DIR", &cfg.HTTP.WebDir},
		{"PODGENTS_PUBLIC_URL", &cfg.HTTP.PublicURL},
		{"PODGENTS_SITE_ICP_NUMBER", &cfg.Site.ICPNumber},
		{"PODGENTS_SITE_ICP_URL", &cfg.Site.ICPURL},
		{"PODGENTS_DESKTOP_DOWNLOAD_URL", &cfg.Desktop.DownloadURL},
		{"PODGENTS_DATABASE_URL", &cfg.Database.URL},
		{"PODGENTS_LOG_LEVEL", &cfg.Log.Level},
		{"PODGENTS_SECRET_ENCRYPTION_KEY", &cfg.Secrets.EncryptionKey},
		{"PODGENTS_FILES_DIR", &cfg.Storage.FilesDir},
		{"PODGENTS_ARTIFACTS_VERSION", &cfg.Artifacts.Version},
		{"PODGENTS_ARTIFACTS_CONTROLPLANE_VERSION", &cfg.Artifacts.ControlplaneVersion},
		{"PODGENTS_ARTIFACTS_WEB_VERSION", &cfg.Artifacts.WebVersion},
		{"PODGENTS_ARTIFACTS_DESKTOP_VERSION", &cfg.Artifacts.DesktopVersion},
		{"PODGENTS_ARTIFACTS_VDESKTOP_IMAGE_REPOSITORY", &cfg.Artifacts.VDesktopImageRepository},
		{"PODGENTS_ARTIFACTS_VDESKTOP_IMAGE_TAG", &cfg.Artifacts.VDesktopImageTag},
		{"PODGENTS_ARTIFACTS_LOCAL_DIR", &cfg.Artifacts.LocalDir},
		{"PODGENTS_ARTIFACTS_BASE_URL", &cfg.Artifacts.BaseURL},
		{"PODGENTS_ARTIFACTS_CACHE_DIR", &cfg.Artifacts.CacheDir},
		{"PODGENTS_ARTIFACTS_GITHUB_REPO", &cfg.Artifacts.GitHubRepo},
		{"PODGENTS_OFFICIAL_RUNTIME_BINARY", &cfg.OfficialRuntime.DaemonBinary},
		{"PODGENTS_OFFICIAL_RUNTIME_DIR", &cfg.OfficialRuntime.DataDir},
		{"PODGENTS_OFFICIAL_RUNTIME_URL", &cfg.OfficialRuntime.ControlPlaneURL},
		{"PODGENTS_LLM_API_KEY", &cfg.LLM.APIKey},
		{"PODGENTS_LLM_BASE_URL", &cfg.LLM.BaseURL},
		{"PODGENTS_LLM_DEFAULT_MODEL", &cfg.LLM.DefaultModel},
		{"PODGENTS_LLM_EMBEDDING_MODEL", &cfg.LLM.EmbeddingModel},
		{"PODGENTS_MAIL_MODE", &cfg.Auth.Mail.Mode},
		{"PODGENTS_SMTP_HOST", &cfg.Auth.Mail.Host},
		{"PODGENTS_SMTP_USERNAME", &cfg.Auth.Mail.Username},
		{"PODGENTS_SMTP_PASSWORD", &cfg.Auth.Mail.Password},
		{"PODGENTS_SMTP_FROM", &cfg.Auth.Mail.From},
		{"PODGENTS_GITHUB_CLIENT_ID", &cfg.Auth.GitHub.ClientID},
		{"PODGENTS_GITHUB_CLIENT_SECRET", &cfg.Auth.GitHub.ClientSecret},
		{"PODGENTS_GITLAB_CLIENT_ID", &cfg.Auth.GitLab.ClientID},
		{"PODGENTS_GITLAB_CLIENT_SECRET", &cfg.Auth.GitLab.ClientSecret},
		{"PODGENTS_GOOGLE_CLIENT_ID", &cfg.Auth.Google.ClientID},
		{"PODGENTS_GOOGLE_CLIENT_SECRET", &cfg.Auth.Google.ClientSecret},
	} {
		if value, ok := os.LookupEnv(b.key); ok {
			*b.dst = value
		}
	}

	for _, b := range []struct {
		key string
		dst *bool
	}{
		{"PODGENTS_HTTP_COMPRESS", &cfg.HTTP.Compress},
		{"PODGENTS_OFFICIAL_RUNTIME_ENABLED", &cfg.OfficialRuntime.Enabled},
		{"PODGENTS_ALLOW_REGISTRATION", &cfg.Auth.AllowRegistration},
	} {
		if value, ok := os.LookupEnv(b.key); ok {
			parsed, err := strconv.ParseBool(value)
			if err != nil {
				return fmt.Errorf("%s: %w", b.key, err)
			}
			*b.dst = parsed
		}
	}

	for _, b := range []struct {
		key string
		dst *int
	}{
		{"PODGENTS_OFFICIAL_RUNTIME_CAPACITY", &cfg.OfficialRuntime.Capacity},
		{"PODGENTS_SMTP_PORT", &cfg.Auth.Mail.Port},
		{"PODGENTS_EVENT_REPLAY_MAX", &cfg.Limits.EventReplayMax},
	} {
		if value, ok := os.LookupEnv(b.key); ok {
			parsed, err := strconv.Atoi(value)
			if err != nil {
				return fmt.Errorf("%s: %w", b.key, err)
			}
			*b.dst = parsed
		}
	}

	for _, b := range []struct {
		key string
		dst *time.Duration
	}{
		{"PODGENTS_LLM_TIMEOUT", &cfg.LLM.Timeout},
		{"PODGENTS_AGENT_ELEVATION_TTL", &cfg.Agent.ElevationTTL},
		{"PODGENTS_MACHINE_CONNECT_TOKEN_TTL", &cfg.Machine.ConnectTokenTTL},
		{"PODGENTS_MACHINE_HEARTBEAT_INTERVAL", &cfg.Machine.HeartbeatInterval},
		{"PODGENTS_MACHINE_OFFLINE_AFTER", &cfg.Machine.OfflineAfter},
		{"PODGENTS_SSH_SESSION_TTL", &cfg.SSH.SessionTTL},
		{"PODGENTS_SHUTDOWN_TIMEOUT", &cfg.HTTP.ShutdownTimeout},
		{"PODGENTS_SKILL_AUTO_UPDATE_INTERVAL", &cfg.Limits.SkillAutoUpdateInterval},
	} {
		if value, ok := os.LookupEnv(b.key); ok {
			parsed, err := time.ParseDuration(value)
			if err != nil {
				return fmt.Errorf("%s: %w", b.key, err)
			}
			*b.dst = parsed
		}
	}

	for _, b := range []struct {
		key string
		dst *[]string
	}{
		{"PODGENTS_ARTIFACTS_VDESKTOP_IMAGE_TAGS", &cfg.Artifacts.VDesktopImageTags},
		{"PODGENTS_ARTIFACTS_TARGETS", &cfg.Artifacts.Targets},
		{"PODGENTS_AUTH_PROVIDERS", &cfg.Auth.Providers},
		{"PODGENTS_LOCALES", &cfg.I18N.Locales},
		{"PODGENTS_DEPLOY_INGRESS_NAMESPACES", &cfg.Deploy.IngressNamespaces},
	} {
		if value, ok := os.LookupEnv(b.key); ok {
			*b.dst = splitList(value)
		}
	}
	if value, ok := os.LookupEnv("PODGENTS_HTTP_TRUSTED_PROXY_CIDRS"); ok {
		cfg.HTTP.TrustedProxyCIDRs = nil
		for _, item := range splitList(value) {
			prefix, err := netip.ParsePrefix(item)
			if err != nil {
				return fmt.Errorf("PODGENTS_HTTP_TRUSTED_PROXY_CIDRS: %w", err)
			}
			cfg.HTTP.TrustedProxyCIDRs = append(cfg.HTTP.TrustedProxyCIDRs, prefix)
		}
	}
	return nil
}

func splitList(value string) []string {
	parts := strings.Split(value, ",")
	out := make([]string, 0, len(parts))
	for _, part := range parts {
		if trimmed := strings.TrimSpace(part); trimmed != "" {
			out = append(out, trimmed)
		}
	}
	return out
}
