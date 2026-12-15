// Package config defines the configuration model for control-plane and self-hosted instances.
//
// Source precedence: built-in defaults < YAML file < environment variables (PODGENTS_*).
// Hosted and self-hosted share one set of fields: differences are expressed by instance_mode
// and features, not by maintaining two code paths.
// Secrets (database passwords, connection keys) are read only from env vars or files and never
// written to the repo, logs, or responses.
package config

import (
	"encoding/base64"
	"errors"
	"fmt"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"gopkg.in/yaml.v3"

	v1 "github.com/podgents/podgents/contracts/go/v1"
)

// InstanceMode distinguishes the official hosted control plane from a user self-hosted one; product capabilities are identical.
type InstanceMode string

const (
	ModeHosted     InstanceMode = "hosted"
	ModeSelfHosted InstanceMode = "self_hosted"
)

// Environment identifies the runtime environment and affects logging and security defaults.
type Environment string

const (
	EnvDev     Environment = "dev"
	EnvStaging Environment = "staging"
	EnvProd    Environment = "production"
)

// Config is the complete instance configuration.
type Config struct {
	Environment  Environment  `yaml:"environment"`
	InstanceMode InstanceMode `yaml:"instance_mode"`
	HTTP         HTTP         `yaml:"http"`
	Site         Site         `yaml:"site"`
	Desktop      Desktop      `yaml:"desktop"`
	Database     Database     `yaml:"database"`
	Auth         Auth         `yaml:"auth"`
	I18N         I18N         `yaml:"i18n"`
	Limits       Limits       `yaml:"limits"`
	Support      Support      `yaml:"support"`
	Log          Log          `yaml:"log"`
	Secrets      Secrets      `yaml:"secrets"`
	Storage      Storage      `yaml:"storage"`
	Machine      Machine      `yaml:"machine"`
	SSH          SSH          `yaml:"ssh"`
	// OfficialRuntime is the platform-provided Pi host that runs Agents without a user-connected
	// machine. It is opt-in; while disabled the runtime is hidden and its Agents stay blocked.
	OfficialRuntime OfficialRuntime `yaml:"official_runtime"`
	Artifacts       Artifacts       `yaml:"artifacts"`
	Agent           Agent           `yaml:"agent"`
	LLM             LLM             `yaml:"llm"`
	Deploy          Deploy          `yaml:"deploy"`
	// DevTokens is allowed only in the dev environment: maps static tokens to principals for local
	// integration and contract tests. Startup is rejected if set in production, so a debug backdoor never ships.
	DevTokens []DevToken `yaml:"dev_tokens"`
}

// Deploy is the configurable boundary for rollout and operations; timeouts and log retention are set by release config and visible in the UI.
type Deploy struct {
	// HealthWindow bounds observation after rollout; it does not extend the deployment lock.
	HealthWindow time.Duration `yaml:"health_window"`
	// RolloutTimeout is the upper bound for one target to become ready during rollout; on timeout it is reported as not ready, never as success.
	RolloutTimeout time.Duration `yaml:"rollout_timeout"`
	// PollInterval is the rollout status polling interval.
	PollInterval time.Duration `yaml:"poll_interval"`
	// MaxLogLines is the max lines returned per log query/follow; overflow is marked truncated.
	MaxLogLines int `yaml:"max_log_lines"`
	// LogFollowHeartbeat is the heartbeat interval of the log-follow stream.
	LogFollowHeartbeat time.Duration `yaml:"log_follow_heartbeat"`
	// IngressNamespaces lists additional Kubernetes namespaces allowed to reach app Pods through the environment NetworkPolicy.
	IngressNamespaces []string `yaml:"ingress_namespaces"`
}

// Secrets holds the envelope encryption key for secret storage. Values come only from env vars, never the repo.
type Secrets struct {
	// EncryptionKey is a base64-encoded 32-byte AES-256 key.
	EncryptionKey string `yaml:"encryption_key"`
	// KeyVersion identifies the current key version; stored with ciphertext to support rotation.
	KeyVersion int `yaml:"key_version"`
}

// Storage is the local file storage config. Files are stored by workspace and file ID; no public URLs.
type Storage struct {
	FilesDir string `yaml:"files_dir"`
}

// Machine holds instance parameters for machine onboarding and Daemon heartbeats.
type Machine struct {
	// ConnectTokenTTL is the onboarding command lifetime; it must be regenerated after expiry.
	ConnectTokenTTL time.Duration `yaml:"connect_token_ttl"`
	// HeartbeatInterval is sent to Daemons; missed heartbeats alone do not mark a machine offline.
	HeartbeatInterval time.Duration `yaml:"heartbeat_interval"`
	// OfflineAfter is how long after last contact a machine is shown offline (awaits recovery, is not migrated).
	OfflineAfter time.Duration `yaml:"offline_after"`
	// CredentialTTL is the optional machine credential lifetime; 0 means no expiry, revoked only on unbind.
	CredentialTTL time.Duration `yaml:"credential_ttl"`
}

// SSH configures the interactive shell gateway. The transport is WebSocket on the normal HTTP
// listener; no separate SSH port is opened.
type SSH struct {
	// SessionTTL is the hard cap for one shell session; the reaper closes it when it passes.
	SessionTTL time.Duration `yaml:"session_ttl"`
}

// OfficialRuntime configures the platform-provided execution host.
type OfficialRuntime struct {
	// Enabled opts into the bundled runtime; deployments that need it turn it on explicitly.
	Enabled bool `yaml:"enabled"`
	// DaemonBinary is the Daemon executable; empty resolves the binary shipped next to the control plane.
	DaemonBinary string `yaml:"daemon_binary"`
	// DataDir holds registrations and work directories; empty derives it from the files directory.
	DataDir string `yaml:"data_dir"`
	// ControlPlaneURL is the address the host calls back on; empty uses the loopback listener.
	ControlPlaneURL string `yaml:"control_plane_url"`
	// Capacity is the number of concurrent runs per workspace. The host runs one executor per
	// workspace registration, so total concurrency is capacity × workspaces using the runtime.
	Capacity int `yaml:"capacity"`
}

// Artifacts configures the pinned version and artifact source for one-command install.
//
// With an empty version or no usable artifact source, the onboarding-command endpoint
// fails closed (unavailable / artifact_source_unconfigured) rather than emitting a command
// that cannot install.
type Artifacts struct {
	// Version is the pinned Daemon artifact version; "latest" is not accepted.
	Version string `yaml:"version"`
	// ControlplaneVersion is the control plane version served by this instance (optional).
	ControlplaneVersion string `yaml:"controlplane_version"`
	// WebVersion is the web client version bundled with this instance (optional).
	WebVersion string `yaml:"web_version"`
	// DesktopVersion is the desktop app version this instance ships (optional). It is published in
	// /api/v1/meta so a client without in-place updates can compare against it.
	DesktopVersion string `yaml:"desktop_version"`
	// VDesktopImageRepository overrides the default OCI repository for virtual desktop images (optional).
	VDesktopImageRepository string `yaml:"vdesktop_image_repository"`
	// VDesktopImageTag pins the recommended virtual desktop OCI image tag advertised in /api/v1/meta (optional).
	VDesktopImageTag string `yaml:"vdesktop_image_tag"`
	// VDesktopImageTags lists additional official tags selectable in the UI (optional).
	VDesktopImageTags []string `yaml:"vdesktop_image_tags"`
	// MinDaemonVersion is the minimum Daemon version declared by the manifest (optional).
	MinDaemonVersion string `yaml:"min_daemon_version"`
	// Targets is the list of installable os/arch values, the single source of truth; falls back to the built-in allowlist when empty.
	Targets []string `yaml:"targets"`
	// LocalDir is the local artifact directory (manifest.json + podgents-agent-*.tar.gz).
	LocalDir string `yaml:"local_dir"`
	// BaseURL is an optional static HTTP(S) mirror URL hosting release artifacts
	// ({base_url}/v{version}/manifest.json or {base_url}/manifest.json alongside tarballs).
	BaseURL string `yaml:"base_url"`
	// CacheDir is the local cache directory for artifacts downloaded from remote sources.
	// Empty derives a sibling "artifacts-cache" directory next to storage.files_dir.
	CacheDir string `yaml:"cache_dir"`
	// GitHubRepo is the repository hosting releases (owner/name); server-side only.
	GitHubRepo string `yaml:"github_repo"`
	// GitHubTokenEnv is the env var name holding an optional read-only token; the token never goes into config or the repo.
	GitHubTokenEnv string `yaml:"github_token_env"`
}

// Agent holds instance parameters for Agent config and single-use elevation.
type Agent struct {
	// ElevationTTL is the lifetime of one elevation request. Expired requests stay invalid; a late approval cannot revive them.
	ElevationTTL time.Duration `yaml:"elevation_ttl"`
}

// LLM is the instance config for the control plane's internal helper model (currently used
// to generate titles when creating a topic).
//
// Disabled when neither APIKey nor BaseURL is set: topic creation derives the title from the
// first message only and makes no upstream request. When enabled, the first message is sent
// to the configured OpenAI-compatible endpoint; APIKey comes only from PODGENTS_LLM_API_KEY,
// never from YAML or the repo.
type LLM struct {
	APIKey         string        `yaml:"-"`
	BaseURL        string        `yaml:"base_url"`
	DefaultModel   string        `yaml:"default_model"`
	EmbeddingModel string        `yaml:"embedding_model"`
	Timeout        time.Duration `yaml:"timeout"`
}

// Enabled reports whether a helper model endpoint is configured.
func (l LLM) Enabled() bool {
	return strings.TrimSpace(l.APIKey) != "" || strings.TrimSpace(l.BaseURL) != ""
}

// HTTP is the HTTP listener and public address config.
type HTTP struct {
	Addr      string `yaml:"addr"`
	PublicURL string `yaml:"public_url"`
	// WebDir is the web build output directory (Vite dist). When empty, only the API is served.
	// Hosted and self-hosted use the same artifact: the control plane and API share an origin,
	// so the frontend needs no cross-origin config.
	WebDir          string        `yaml:"web_dir"`
	ReadTimeout     time.Duration `yaml:"read_timeout"`
	WriteTimeout    time.Duration `yaml:"write_timeout"`
	IdleTimeout     time.Duration `yaml:"idle_timeout"`
	ShutdownTimeout time.Duration `yaml:"shutdown_timeout"`
	// Compress gzip-encodes JSON API responses when the client offers it. Self-hosted instances are
	// often reached over a home uplink and their proxies usually leave `application/json` out of
	// `gzip_types`, so the control plane compresses by default; set it to false only when a proxy in
	// front already compresses the same responses.
	Compress bool `yaml:"compress"`
}

// Site configures public-facing website metadata displayed on the landing page.
type Site struct {
	// ICPNumber is the operator-provided ICP filing number shown in the website footer.
	ICPNumber string `yaml:"icp_number"`
	// ICPURL is an optional filing lookup URL for the ICP number (defaults to the MIIT registry in the UI).
	ICPURL string `yaml:"icp_url"`
}

// Desktop configures the desktop client download entry shown by the web client.
// The control plane does not serve desktop updates; the client checks its own feed, installs
// updates itself, and reads the pinned desktop version from /api/v1/meta when it cannot.
type Desktop struct {
	// DownloadURL is the page or file users open to download the desktop client.
	DownloadURL string `yaml:"download_url"`
}

// Database is the PostgreSQL connection config. v1 uses no Redis or separate message queue.
type Database struct {
	URL            string        `yaml:"url"`
	MaxConns       int32         `yaml:"max_conns"`
	ConnectTimeout time.Duration `yaml:"connect_timeout"`
	// AutoMigrate is for local development only; hosted and production run migrations explicitly in the release flow.
	AutoMigrate bool `yaml:"auto_migrate"`
}

// Auth configures login methods and sessions. Each method is advertised only when enabled per instance.
// Email codes require a mail transport; GitHub, GitLab and Google require OAuth client credentials.
type Auth struct {
	Providers         []string      `yaml:"providers"`
	ForgotPassword    bool          `yaml:"forgot_password"`
	SessionTTL        time.Duration `yaml:"session_ttl"`
	AllowRegistration bool          `yaml:"allow_registration"`
	InvitationTTL     time.Duration `yaml:"invitation_ttl"`
	ResetTTL          time.Duration `yaml:"reset_ttl"`
	PasswordMinLength int           `yaml:"password_min_length"`
	GitHub            OAuthProvider `yaml:"github"`
	GitLab            OAuthProvider `yaml:"gitlab"`
	Google            OAuthProvider `yaml:"google"`
	Mail              Mail          `yaml:"mail"`
}

// OAuthProvider is endpoint config for OAuth authorization-code login. Empty ClientID hides this method from public advertisement.
type OAuthProvider struct {
	ClientID     string   `yaml:"client_id"`
	ClientSecret string   `yaml:"client_secret"`
	AuthorizeURL string   `yaml:"authorize_url"`
	TokenURL     string   `yaml:"token_url"`
	UserInfoURL  string   `yaml:"user_info_url"`
	Scopes       []string `yaml:"scopes"`
}

// Mail delivers invitations and password resets. With mode=none it reports not configured rather than pretending to send.
type Mail struct {
	Mode     string `yaml:"mode"`
	Host     string `yaml:"host"`
	Port     int    `yaml:"port"`
	Username string `yaml:"username"`
	Password string `yaml:"password"`
	From     string `yaml:"from"`
}

// I18N configures UI locales: locale is a per-user preference; the instance only provides available locales and a fallback.
type I18N struct {
	Locales       []string `yaml:"locales"`
	DefaultLocale string   `yaml:"default_locale"`
}

// DefaultEventStreamHeartbeat is the default SSE heartbeat period, used when unset or <= 0.
// The event stream and /api/v1/meta must share this computation so the client watchdog and
// the server period do not drift.
const DefaultEventStreamHeartbeat = 20 * time.Second

// EffectiveEventStreamHeartbeat returns the effective SSE heartbeat period.
func (c Config) EffectiveEventStreamHeartbeat() time.Duration {
	if c.Limits.EventStreamHeartbeat > 0 {
		return c.Limits.EventStreamHeartbeat
	}
	return DefaultEventStreamHeartbeat
}

// Limits are observable release parameters; the UI and acceptance records must cite actual values.
type Limits struct {
	RunRetryMaxAttempts int           `yaml:"run_retry_max_attempts"`
	RunHeartbeatTimeout time.Duration `yaml:"run_heartbeat_timeout"`
	// RunReconcileTimeout bounds how long we wait for executor reconciliation and is the sole
	// upper bound on how long a run survives after its executor goes unreachable: in-flight
	// attempts move to waiting/reconciling once the lease expires, and only after this duration
	// with no reconciliation is the run closed as unknown (and requeued within the retry
	// budget). It must be far larger than the unreachable window of one rollout — control-plane
	// upgrades, network loss, and proxy restarts all fall in that window and must not become
	// terminal.
	RunReconcileTimeout time.Duration `yaml:"run_reconcile_timeout"`
	// ResultSubmitWindow is the retention period for late result submission (shared by the
	// executor's local ledger and the UI "pending sync"): it only decides how long automatic
	// retries are worthwhile, not when to discard a result — deterministic rejection is judged
	// separately.
	ResultSubmitWindow time.Duration `yaml:"result_submit_window"`
	// AutomationWorkExpiry is how long automation work may wait for a free machine before it is
	// dropped. A recipe's request stops being useful long before it stops being claimable, and
	// without a bound a machine that comes back after hours executes the whole stale backlog at
	// once. Zero keeps queued automation work indefinitely.
	AutomationWorkExpiry time.Duration `yaml:"automation_work_expiry"`
	// AutomationRunTimeout bounds one recipe execution including every step. Steps wait for the
	// agent run they started, so this is the only clock a recipe has; a long task that is still
	// progressing needs a budget that covers it.
	AutomationRunTimeout  time.Duration `yaml:"automation_run_timeout"`
	LogRetention          time.Duration `yaml:"log_retention"`
	MetricsSampleInterval time.Duration `yaml:"metrics_sample_interval"`
	EventReplayMax        int           `yaml:"event_replay_max"`
	EventStreamHeartbeat  time.Duration `yaml:"event_stream_heartbeat"`
	MaxUploadBytes        int64         `yaml:"max_upload_bytes"`
	// RunContextBudgetTokens is the message budget (estimated tokens) for assembling a run's context.
	// Long histories are trimmed to budget with the omitted range disclosed; not all history is guaranteed to fit.
	RunContextBudgetTokens int `yaml:"run_context_budget_tokens"`
	// SkillAutoUpdateInterval is the sync period for skills with auto-update enabled; <= 0 uses the default.
	SkillAutoUpdateInterval time.Duration `yaml:"skill_auto_update_interval"`
}

// Support holds the version minimums advertised in the support matrix.
type Support struct {
	MinDaemonVersion     string `yaml:"min_daemon_version"`
	MinWebVersion        string `yaml:"min_web_version"`
	MinKubernetesVersion string `yaml:"min_kubernetes_version"`
}

// Log is the logging config. Retention and sampling periods are set by Limits.
type Log struct {
	Level  string `yaml:"level"`
	Format string `yaml:"format"`
}

// DevToken is a static token principal for the dev environment.
type DevToken struct {
	Token       string   `yaml:"token"`
	UserID      string   `yaml:"user_id"`
	WorkspaceID string   `yaml:"workspace_id"`
	Role        string   `yaml:"role"`
	AppIDs      []string `yaml:"app_ids"`
}

// Default returns the built-in default config (for self-hosting and local development).
func Default() Config {
	return Config{
		Environment:  EnvDev,
		InstanceMode: ModeSelfHosted,
		HTTP: HTTP{
			Addr:            ":8080",
			PublicURL:       "http://localhost:8080",
			ReadTimeout:     30 * time.Second,
			WriteTimeout:    0, // SSE long connections are governed by heartbeats and client disconnects
			IdleTimeout:     120 * time.Second,
			ShutdownTimeout: 15 * time.Second,
			Compress:        true,
		},
		Desktop: Desktop{
			DownloadURL: "https://github.com/podgents/podgents/releases",
		},
		Artifacts: Artifacts{
			// Releases are public: the daemon installer reads the pinned artifacts from GitHub without a token.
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
		Agent: Agent{
			ElevationTTL: 15 * time.Minute,
		},
		LLM: LLM{
			Timeout: 6 * time.Second,
		},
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
		SSH: SSH{
			SessionTTL: 8 * time.Hour,
		},
		OfficialRuntime: OfficialRuntime{
			Enabled:  false,
			Capacity: 1,
		},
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
		Log: Log{Level: "info", Format: "json"},
		Secrets: Secrets{
			EncryptionKey: DevSecretKey,
			KeyVersion:    1,
		},
		Storage: Storage{
			FilesDir: "data/files",
		},
	}
}

// MailModeNone means no mail channel is configured.
const MailModeNone = "none"

// MailModeSMTP delivers invitations and reset links over SMTP.
const MailModeSMTP = "smtp"

// DevSecretKey is a sample 32-byte encryption key for dev only.
// Validate rejects it in staging/production so the public key never ships.
const DevSecretKey = "cG9kZ2VudHMtZGV2LW9ubHktc2VjcmV0LWtleS0zMmI="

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
	setString := func(key string, target *string) {
		if value, ok := os.LookupEnv(key); ok {
			*target = value
		}
	}
	setDuration := func(key string, target *time.Duration) error {
		value, ok := os.LookupEnv(key)
		if !ok {
			return nil
		}
		parsed, err := time.ParseDuration(value)
		if err != nil {
			return fmt.Errorf("%s: %w", key, err)
		}
		*target = parsed
		return nil
	}
	setInt := func(key string, target *int) error {
		value, ok := os.LookupEnv(key)
		if !ok {
			return nil
		}
		parsed, err := strconv.Atoi(value)
		if err != nil {
			return fmt.Errorf("%s: %w", key, err)
		}
		*target = parsed
		return nil
	}
	setBool := func(key string, target *bool) error {
		value, ok := os.LookupEnv(key)
		if !ok {
			return nil
		}
		parsed, err := strconv.ParseBool(value)
		if err != nil {
			return fmt.Errorf("%s: %w", key, err)
		}
		*target = parsed
		return nil
	}

	setString("PODGENTS_ENV", (*string)(&cfg.Environment))
	setString("PODGENTS_INSTANCE_MODE", (*string)(&cfg.InstanceMode))
	setString("PODGENTS_HTTP_ADDR", &cfg.HTTP.Addr)
	setString("PODGENTS_HTTP_WEB_DIR", &cfg.HTTP.WebDir)
	if err := setBool("PODGENTS_HTTP_COMPRESS", &cfg.HTTP.Compress); err != nil {
		return err
	}
	setString("PODGENTS_PUBLIC_URL", &cfg.HTTP.PublicURL)
	setString("PODGENTS_SITE_ICP_NUMBER", &cfg.Site.ICPNumber)
	setString("PODGENTS_SITE_ICP_URL", &cfg.Site.ICPURL)
	setString("PODGENTS_DESKTOP_DOWNLOAD_URL", &cfg.Desktop.DownloadURL)
	setString("PODGENTS_DATABASE_URL", &cfg.Database.URL)
	setString("PODGENTS_LOG_LEVEL", &cfg.Log.Level)
	setString("PODGENTS_SECRET_ENCRYPTION_KEY", &cfg.Secrets.EncryptionKey)
	setString("PODGENTS_FILES_DIR", &cfg.Storage.FilesDir)
	setString("PODGENTS_ARTIFACTS_VERSION", &cfg.Artifacts.Version)
	setString("PODGENTS_ARTIFACTS_CONTROLPLANE_VERSION", &cfg.Artifacts.ControlplaneVersion)
	setString("PODGENTS_ARTIFACTS_WEB_VERSION", &cfg.Artifacts.WebVersion)
	setString("PODGENTS_ARTIFACTS_DESKTOP_VERSION", &cfg.Artifacts.DesktopVersion)
	setString("PODGENTS_ARTIFACTS_VDESKTOP_IMAGE_REPOSITORY", &cfg.Artifacts.VDesktopImageRepository)
	setString("PODGENTS_ARTIFACTS_VDESKTOP_IMAGE_TAG", &cfg.Artifacts.VDesktopImageTag)
	if value, ok := os.LookupEnv("PODGENTS_ARTIFACTS_VDESKTOP_IMAGE_TAGS"); ok {
		cfg.Artifacts.VDesktopImageTags = splitList(value)
	}
	setString("PODGENTS_ARTIFACTS_LOCAL_DIR", &cfg.Artifacts.LocalDir)
	setString("PODGENTS_ARTIFACTS_BASE_URL", &cfg.Artifacts.BaseURL)
	setString("PODGENTS_ARTIFACTS_CACHE_DIR", &cfg.Artifacts.CacheDir)
	setString("PODGENTS_ARTIFACTS_GITHUB_REPO", &cfg.Artifacts.GitHubRepo)
	setString("PODGENTS_OFFICIAL_RUNTIME_BINARY", &cfg.OfficialRuntime.DaemonBinary)
	setString("PODGENTS_OFFICIAL_RUNTIME_DIR", &cfg.OfficialRuntime.DataDir)
	setString("PODGENTS_OFFICIAL_RUNTIME_URL", &cfg.OfficialRuntime.ControlPlaneURL)
	if err := setBool("PODGENTS_OFFICIAL_RUNTIME_ENABLED", &cfg.OfficialRuntime.Enabled); err != nil {
		return err
	}
	if err := setInt("PODGENTS_OFFICIAL_RUNTIME_CAPACITY", &cfg.OfficialRuntime.Capacity); err != nil {
		return err
	}
	setString("PODGENTS_LLM_API_KEY", &cfg.LLM.APIKey)
	setString("PODGENTS_LLM_BASE_URL", &cfg.LLM.BaseURL)
	setString("PODGENTS_LLM_DEFAULT_MODEL", &cfg.LLM.DefaultModel)
	setString("PODGENTS_LLM_EMBEDDING_MODEL", &cfg.LLM.EmbeddingModel)
	if err := setDuration("PODGENTS_LLM_TIMEOUT", &cfg.LLM.Timeout); err != nil {
		return err
	}
	if value, ok := os.LookupEnv("PODGENTS_ARTIFACTS_TARGETS"); ok {
		cfg.Artifacts.Targets = splitList(value)
	}
	if err := setDuration("PODGENTS_AGENT_ELEVATION_TTL", &cfg.Agent.ElevationTTL); err != nil {
		return err
	}
	if err := setDuration("PODGENTS_MACHINE_CONNECT_TOKEN_TTL", &cfg.Machine.ConnectTokenTTL); err != nil {
		return err
	}
	if err := setDuration("PODGENTS_MACHINE_HEARTBEAT_INTERVAL", &cfg.Machine.HeartbeatInterval); err != nil {
		return err
	}
	if err := setDuration("PODGENTS_MACHINE_OFFLINE_AFTER", &cfg.Machine.OfflineAfter); err != nil {
		return err
	}
	if err := setDuration("PODGENTS_SSH_SESSION_TTL", &cfg.SSH.SessionTTL); err != nil {
		return err
	}
	setString("PODGENTS_MAIL_MODE", &cfg.Auth.Mail.Mode)
	setString("PODGENTS_SMTP_HOST", &cfg.Auth.Mail.Host)
	setString("PODGENTS_SMTP_USERNAME", &cfg.Auth.Mail.Username)
	setString("PODGENTS_SMTP_PASSWORD", &cfg.Auth.Mail.Password)
	setString("PODGENTS_SMTP_FROM", &cfg.Auth.Mail.From)
	setString("PODGENTS_GITHUB_CLIENT_ID", &cfg.Auth.GitHub.ClientID)
	setString("PODGENTS_GITHUB_CLIENT_SECRET", &cfg.Auth.GitHub.ClientSecret)
	setString("PODGENTS_GITLAB_CLIENT_ID", &cfg.Auth.GitLab.ClientID)
	setString("PODGENTS_GITLAB_CLIENT_SECRET", &cfg.Auth.GitLab.ClientSecret)
	setString("PODGENTS_GOOGLE_CLIENT_ID", &cfg.Auth.Google.ClientID)
	setString("PODGENTS_GOOGLE_CLIENT_SECRET", &cfg.Auth.Google.ClientSecret)
	if err := setInt("PODGENTS_SMTP_PORT", &cfg.Auth.Mail.Port); err != nil {
		return err
	}
	if err := setBool("PODGENTS_ALLOW_REGISTRATION", &cfg.Auth.AllowRegistration); err != nil {
		return err
	}
	if err := setDuration("PODGENTS_SHUTDOWN_TIMEOUT", &cfg.HTTP.ShutdownTimeout); err != nil {
		return err
	}
	if err := setInt("PODGENTS_EVENT_REPLAY_MAX", &cfg.Limits.EventReplayMax); err != nil {
		return err
	}
	if err := setDuration("PODGENTS_SKILL_AUTO_UPDATE_INTERVAL", &cfg.Limits.SkillAutoUpdateInterval); err != nil {
		return err
	}
	if value, ok := os.LookupEnv("PODGENTS_AUTH_PROVIDERS"); ok {
		cfg.Auth.Providers = splitList(value)
	}
	if value, ok := os.LookupEnv("PODGENTS_LOCALES"); ok {
		cfg.I18N.Locales = splitList(value)
	}
	if value, ok := os.LookupEnv("PODGENTS_DEPLOY_INGRESS_NAMESPACES"); ok {
		cfg.Deploy.IngressNamespaces = splitList(value)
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

// Validate checks the config. It must be shared by service startup and CLI config checks.
func (c Config) Validate() error {
	var problems []string
	if c.Deploy.HealthWindow < 0 || c.Deploy.HealthWindow > time.Hour {
		problems = append(problems, "deploy.health_window must be between 0 and 1h")
	}
	switch c.Environment {
	case EnvDev, EnvStaging, EnvProd:
	default:
		problems = append(problems, fmt.Sprintf("environment %q is not supported", c.Environment))
	}
	switch c.InstanceMode {
	case ModeHosted, ModeSelfHosted:
	default:
		problems = append(problems, fmt.Sprintf("instance_mode %q is not supported", c.InstanceMode))
	}
	if c.HTTP.Addr == "" {
		problems = append(problems, "http.addr is required")
	}
	if c.HTTP.PublicURL == "" {
		problems = append(problems, "http.public_url is required")
	} else if parsed, err := url.Parse(c.HTTP.PublicURL); err != nil || parsed.Scheme == "" || parsed.Host == "" {
		problems = append(problems, "http.public_url must be an absolute URL")
	}
	if c.Desktop.DownloadURL != "" {
		parsed, err := url.Parse(c.Desktop.DownloadURL)
		if err != nil || parsed.Host == "" || (parsed.Scheme != "http" && parsed.Scheme != "https") {
			problems = append(problems, "desktop.download_url must be an absolute http(s) URL")
		}
	}
	if raw := strings.TrimSpace(c.Site.ICPURL); raw != "" {
		parsed, err := url.Parse(raw)
		if err != nil || parsed.Host == "" || (parsed.Scheme != "http" && parsed.Scheme != "https") {
			problems = append(problems, "site.icp_url must be an absolute http(s) URL")
		}
	}
	if c.HTTP.WebDir != "" {
		info, err := os.Stat(c.HTTP.WebDir)
		if err != nil {
			problems = append(problems, fmt.Sprintf("http.web_dir %q is not readable: %v", c.HTTP.WebDir, err))
		} else if !info.IsDir() {
			problems = append(problems, fmt.Sprintf("http.web_dir %q is not a directory", c.HTTP.WebDir))
		} else if _, err := os.Stat(filepath.Join(c.HTTP.WebDir, "index.html")); err != nil {
			problems = append(problems, fmt.Sprintf("http.web_dir %q has no index.html", c.HTTP.WebDir))
		}
	}
	if c.Database.MaxConns <= 0 {
		problems = append(problems, "database.max_conns must be positive")
	}
	if len(c.Auth.Providers) == 0 {
		problems = append(problems, "auth.providers must not be empty")
	}
	for _, provider := range c.Auth.Providers {
		switch provider {
		case "password", "email", "github", "gitlab", "google":
		default:
			problems = append(problems, fmt.Sprintf("auth provider %q is not supported", provider))
		}
	}
	if c.Auth.SessionTTL <= 0 {
		problems = append(problems, "auth.session_ttl must be positive")
	}
	if c.Auth.InvitationTTL <= 0 {
		problems = append(problems, "auth.invitation_ttl must be positive")
	}
	if c.Auth.ResetTTL <= 0 {
		problems = append(problems, "auth.reset_ttl must be positive")
	}
	if c.Auth.PasswordMinLength < 8 {
		problems = append(problems, "auth.password_min_length must be at least 8")
	}
	switch c.Auth.Mail.Mode {
	case MailModeNone:
	case MailModeSMTP:
		if strings.TrimSpace(c.Auth.Mail.Host) == "" {
			problems = append(problems, "auth.mail.host is required when mode is smtp")
		}
		if strings.TrimSpace(c.Auth.Mail.From) == "" {
			problems = append(problems, "auth.mail.from is required when mode is smtp")
		}
		if c.Auth.Mail.Port < 1 || c.Auth.Mail.Port > 65535 {
			problems = append(problems, "auth.mail.port must be between 1 and 65535")
		}
	default:
		problems = append(problems, fmt.Sprintf("auth.mail.mode %q is not supported", c.Auth.Mail.Mode))
	}
	if c.Secrets.KeyVersion < 1 {
		problems = append(problems, "secrets.key_version must be positive")
	}
	if decoded, err := base64.StdEncoding.DecodeString(c.Secrets.EncryptionKey); err != nil || len(decoded) != 32 {
		problems = append(problems, "secrets.encryption_key must be base64 of 32 bytes")
	} else if c.Environment != EnvDev && c.Secrets.EncryptionKey == DevSecretKey {
		problems = append(problems, "secrets.encryption_key must be unique outside the dev environment")
	}
	if strings.TrimSpace(c.Storage.FilesDir) == "" {
		problems = append(problems, "storage.files_dir is required")
	}
	if len(c.I18N.Locales) == 0 {
		problems = append(problems, "i18n.locales must not be empty")
	}
	defaultFound := false
	for _, locale := range c.I18N.Locales {
		switch locale {
		case "zh-CN", "en":
		default:
			problems = append(problems, fmt.Sprintf("locale %q is not supported in v1", locale))
		}
		if locale == c.I18N.DefaultLocale {
			defaultFound = true
		}
	}
	if !defaultFound {
		problems = append(problems, "i18n.default_locale must be one of i18n.locales")
	}
	if c.Limits.RunRetryMaxAttempts <= 0 {
		problems = append(problems, "limits.run_retry_max_attempts must be positive")
	}
	if c.Limits.RunHeartbeatTimeout <= 0 {
		problems = append(problems, "limits.run_heartbeat_timeout must be positive")
	}
	if c.Limits.RunReconcileTimeout <= 0 {
		problems = append(problems, "limits.run_reconcile_timeout must be positive")
	}
	if c.Limits.AutomationRunTimeout <= 0 {
		problems = append(problems, "limits.automation_run_timeout must be positive")
	}
	if c.Limits.ResultSubmitWindow <= 0 {
		problems = append(problems, "limits.result_submit_window must be positive")
	}
	if c.Limits.AutomationWorkExpiry < 0 {
		problems = append(problems, "limits.automation_work_expiry must be zero (never expire) or positive")
	}
	if c.Limits.EventReplayMax <= 0 {
		problems = append(problems, "limits.event_replay_max must be positive")
	}
	if c.Limits.RunContextBudgetTokens <= 0 {
		problems = append(problems, "limits.run_context_budget_tokens must be positive")
	}
	if c.Limits.SkillAutoUpdateInterval < 0 {
		problems = append(problems, "limits.skill_auto_update_interval must be zero (default) or positive")
	}
	if c.Machine.ConnectTokenTTL <= 0 {
		problems = append(problems, "machine.connect_token_ttl must be positive")
	}
	if c.Machine.HeartbeatInterval <= 0 {
		problems = append(problems, "machine.heartbeat_interval must be positive")
	}
	if c.Machine.OfflineAfter < c.Machine.HeartbeatInterval {
		problems = append(problems, "machine.offline_after must be at least machine.heartbeat_interval")
	}
	if c.Agent.ElevationTTL <= 0 {
		problems = append(problems, "agent.elevation_ttl must be positive")
	}
	if c.LLM.Timeout <= 0 {
		problems = append(problems, "llm.timeout must be positive")
	}
	if raw := strings.TrimSpace(c.LLM.BaseURL); raw != "" {
		parsed, err := url.Parse(raw)
		if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Host == "" {
			problems = append(problems, "llm.base_url must be an absolute http(s) URL")
		}
	}
	if c.Machine.CredentialTTL < 0 {
		problems = append(problems, "machine.credential_ttl must be zero (no expiry) or positive")
	}
	if c.SSH.SessionTTL <= 0 {
		problems = append(problems, "ssh.session_ttl must be positive")
	}
	if c.OfficialRuntime.Enabled {
		if c.OfficialRuntime.Capacity <= 0 || c.OfficialRuntime.Capacity > 64 {
			problems = append(problems, "official_runtime.capacity must be between 1 and 64")
		}
		if raw := strings.TrimSpace(c.OfficialRuntime.ControlPlaneURL); raw != "" {
			parsed, err := url.Parse(raw)
			if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Host == "" {
				problems = append(problems, "official_runtime.control_plane_url must be an absolute http(s) URL")
			}
		}
	}
	if raw := strings.TrimSpace(c.Artifacts.BaseURL); raw != "" {
		parsed, err := url.Parse(raw)
		if err != nil || parsed.Host == "" || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.RawQuery != "" || parsed.Fragment != "" {
			problems = append(problems, "artifacts.base_url must be an absolute http(s) URL without query or fragment")
		}
	}
	if raw := strings.TrimSpace(c.Artifacts.VDesktopImageRepository); raw != "" {
		if len(raw) > 200 || strings.ContainsAny(raw, " \t\r\n@") || strings.HasPrefix(raw, "-") {
			problems = append(problems, fmt.Sprintf("artifacts.vdesktop_image_repository %q is invalid", c.Artifacts.VDesktopImageRepository))
		}
	}
	if raw := strings.TrimSpace(c.Artifacts.VDesktopImageTag); raw != "" {
		if _, err := v1.ValidateVirtualDesktopImageTag(raw); err != nil {
			problems = append(problems, fmt.Sprintf("artifacts.vdesktop_image_tag %q is invalid", c.Artifacts.VDesktopImageTag))
		}
	}
	for _, rawTag := range c.Artifacts.VDesktopImageTags {
		if _, err := v1.ValidateVirtualDesktopImageTag(rawTag); err != nil {
			problems = append(problems, fmt.Sprintf("artifacts.vdesktop_image_tags entry %q is invalid", rawTag))
		}
	}
	if len(c.DevTokens) > 0 && c.Environment != EnvDev {
		problems = append(problems, "dev_tokens are only allowed in the dev environment")
	}
	for _, token := range c.DevTokens {
		if token.Token == "" || token.UserID == "" || token.WorkspaceID == "" {
			problems = append(problems, "dev_tokens entries require token, user_id and workspace_id")
		}
		switch token.Role {
		case "superadmin", "admin", "member":
		default:
			problems = append(problems, fmt.Sprintf("dev token role %q is not supported", token.Role))
		}
	}
	if len(problems) > 0 {
		return errors.New("invalid config: " + strings.Join(problems, "; "))
	}
	return nil
}

// EffectiveOfficialDataDir returns the official runtime data directory. The default is a sibling of
// the files directory, so one volume carries both workspace files and runtime state.
func (c Config) EffectiveOfficialDataDir() string {
	if dir := strings.TrimSpace(c.OfficialRuntime.DataDir); dir != "" {
		return dir
	}
	files := strings.TrimSpace(c.Storage.FilesDir)
	if files == "" {
		files = "/data/files"
	}
	return filepath.Join(filepath.Dir(files), "runtime")
}

// EffectiveArtifactsCacheDir returns the local cache directory for artifacts fetched from remote
// releases. The default is a sibling of the files directory so cached packages persist across restarts.
func (c Config) EffectiveArtifactsCacheDir() string {
	if dir := strings.TrimSpace(c.Artifacts.CacheDir); dir != "" {
		return dir
	}
	files := strings.TrimSpace(c.Storage.FilesDir)
	if files == "" {
		files = "/data/files"
	}
	return filepath.Join(filepath.Dir(files), "artifacts-cache")
}

// EffectiveOfficialControlPlaneURL returns the address the local runtime calls back on. The
// loopback listener is preferred over the public URL: the host runs in the same container and must
// not depend on external DNS, TLS termination, or egress.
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
