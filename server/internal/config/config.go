// Package config defines the configuration model for control-plane and self-hosted instances.
//
// Source precedence: built-in defaults < YAML file < environment variables (PODGENTS_*).
// Hosted and self-hosted share one set of fields: differences are expressed by instance_mode
// and features, not by maintaining two code paths.
// Secrets (database passwords, connection keys) are read only from env vars or files and never
// written to the repo, logs, or responses.
package config

import (
	"net/netip"
	"strings"
	"time"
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

// DefaultEventStreamHeartbeat is the default SSE heartbeat period, used when unset or <= 0.
const DefaultEventStreamHeartbeat = 20 * time.Second

// MailModeNone means no mail channel is configured.
const MailModeNone = "none"

// MailModeSMTP delivers invitations and reset links over SMTP.
const MailModeSMTP = "smtp"

// DevSecretKey is a sample 32-byte encryption key for dev only; Validate rejects it outside dev.
const DevSecretKey = "cG9kZ2VudHMtZGV2LW9ubHktc2VjcmV0LWtleS0zMmI="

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
	// OfficialRuntime is the platform-provided Pi host that runs Agents without a user-connected machine.
	OfficialRuntime OfficialRuntime `yaml:"official_runtime"`
	Artifacts       Artifacts       `yaml:"artifacts"`
	Agent           Agent           `yaml:"agent"`
	LLM             LLM             `yaml:"llm"`
	Deploy          Deploy          `yaml:"deploy"`
	// DevTokens is allowed only in the dev environment for local integration and contract tests.
	DevTokens []DevToken `yaml:"dev_tokens"`
}

// Deploy is the configurable boundary for rollout and operations.
type Deploy struct {
	HealthWindow       time.Duration `yaml:"health_window"`
	RolloutTimeout     time.Duration `yaml:"rollout_timeout"`
	PollInterval       time.Duration `yaml:"poll_interval"`
	MaxLogLines        int           `yaml:"max_log_lines"`
	LogFollowHeartbeat time.Duration `yaml:"log_follow_heartbeat"`
	IngressNamespaces  []string      `yaml:"ingress_namespaces"`
}

// Secrets holds the envelope encryption key for secret storage.
type Secrets struct {
	EncryptionKey string `yaml:"encryption_key"`
	KeyVersion    int    `yaml:"key_version"`
}

// Storage is the local file storage config.
type Storage struct {
	FilesDir string `yaml:"files_dir"`
}

// Machine holds instance parameters for machine onboarding and Daemon heartbeats.
type Machine struct {
	ConnectTokenTTL   time.Duration `yaml:"connect_token_ttl"`
	HeartbeatInterval time.Duration `yaml:"heartbeat_interval"`
	OfflineAfter      time.Duration `yaml:"offline_after"`
	CredentialTTL     time.Duration `yaml:"credential_ttl"`
}

// SSH configures the interactive shell gateway over the HTTP WebSocket listener.
type SSH struct {
	SessionTTL time.Duration `yaml:"session_ttl"`
}

// OfficialRuntime configures the platform-provided execution host.
type OfficialRuntime struct {
	Enabled         bool   `yaml:"enabled"`
	DaemonBinary    string `yaml:"daemon_binary"`
	DataDir         string `yaml:"data_dir"`
	ControlPlaneURL string `yaml:"control_plane_url"`
	Capacity        int    `yaml:"capacity"`
}

// Artifacts configures the pinned version and artifact source for one-command install.
type Artifacts struct {
	Version                 string   `yaml:"version"`
	ControlplaneVersion     string   `yaml:"controlplane_version"`
	WebVersion              string   `yaml:"web_version"`
	DesktopVersion          string   `yaml:"desktop_version"`
	VDesktopImageRepository string   `yaml:"vdesktop_image_repository"`
	VDesktopImageTag        string   `yaml:"vdesktop_image_tag"`
	VDesktopImageTags       []string `yaml:"vdesktop_image_tags"`
	MinDaemonVersion        string   `yaml:"min_daemon_version"`
	Targets                 []string `yaml:"targets"`
	LocalDir                string   `yaml:"local_dir"`
	BaseURL                 string   `yaml:"base_url"`
	CacheDir                string   `yaml:"cache_dir"`
	GitHubRepo              string   `yaml:"github_repo"`
	GitHubTokenEnv          string   `yaml:"github_token_env"`
}

// Agent holds instance parameters for Agent config and single-use elevation.
type Agent struct {
	ElevationTTL time.Duration `yaml:"elevation_ttl"`
}

// LLM is the instance config for the control plane's internal helper model.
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
	Addr            string        `yaml:"addr"`
	PublicURL       string        `yaml:"public_url"`
	WebDir          string        `yaml:"web_dir"`
	ReadTimeout     time.Duration `yaml:"read_timeout"`
	WriteTimeout    time.Duration `yaml:"write_timeout"`
	IdleTimeout     time.Duration `yaml:"idle_timeout"`
	ShutdownTimeout time.Duration `yaml:"shutdown_timeout"`
	Compress        bool          `yaml:"compress"`
	// Only list proxies that append or overwrite X-Forwarded-For with the peer IP.
	TrustedProxyCIDRs []netip.Prefix `yaml:"trusted_proxy_cidrs"`
}

// Site configures public-facing website metadata displayed on the landing page.
type Site struct {
	ICPNumber string `yaml:"icp_number"`
	ICPURL    string `yaml:"icp_url"`
}

// Desktop configures the desktop client download entry shown by the web client.
type Desktop struct {
	DownloadURL string `yaml:"download_url"`
}

// Database is the PostgreSQL connection config.
type Database struct {
	URL            string        `yaml:"url"`
	MaxConns       int32         `yaml:"max_conns"`
	ConnectTimeout time.Duration `yaml:"connect_timeout"`
	AutoMigrate    bool          `yaml:"auto_migrate"`
}

// Auth configures login methods and sessions.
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

// OAuthProvider is endpoint config for OAuth authorization-code login.
type OAuthProvider struct {
	ClientID     string   `yaml:"client_id"`
	ClientSecret string   `yaml:"client_secret"`
	AuthorizeURL string   `yaml:"authorize_url"`
	TokenURL     string   `yaml:"token_url"`
	UserInfoURL  string   `yaml:"user_info_url"`
	Scopes       []string `yaml:"scopes"`
}

// Mail delivers invitations and password resets.
type Mail struct {
	Mode     string `yaml:"mode"`
	Host     string `yaml:"host"`
	Port     int    `yaml:"port"`
	Username string `yaml:"username"`
	Password string `yaml:"password"`
	From     string `yaml:"from"`
}

// I18N configures UI locales.
type I18N struct {
	Locales       []string `yaml:"locales"`
	DefaultLocale string   `yaml:"default_locale"`
}

// Limits are observable release parameters.
type Limits struct {
	RunRetryMaxAttempts     int           `yaml:"run_retry_max_attempts"`
	RunHeartbeatTimeout     time.Duration `yaml:"run_heartbeat_timeout"`
	RunReconcileTimeout     time.Duration `yaml:"run_reconcile_timeout"`
	ResultSubmitWindow      time.Duration `yaml:"result_submit_window"`
	AutomationWorkExpiry    time.Duration `yaml:"automation_work_expiry"`
	AutomationRunTimeout    time.Duration `yaml:"automation_run_timeout"`
	LogRetention            time.Duration `yaml:"log_retention"`
	MetricsSampleInterval   time.Duration `yaml:"metrics_sample_interval"`
	EventReplayMax          int           `yaml:"event_replay_max"`
	EventStreamHeartbeat    time.Duration `yaml:"event_stream_heartbeat"`
	MaxUploadBytes          int64         `yaml:"max_upload_bytes"`
	RunContextBudgetTokens  int           `yaml:"run_context_budget_tokens"`
	SkillAutoUpdateInterval time.Duration `yaml:"skill_auto_update_interval"`
}

// Support holds the version minimums advertised in the support matrix.
type Support struct {
	MinDaemonVersion     string `yaml:"min_daemon_version"`
	MinWebVersion        string `yaml:"min_web_version"`
	MinKubernetesVersion string `yaml:"min_kubernetes_version"`
}

// Log is the logging config.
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
