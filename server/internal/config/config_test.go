package config_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/podgents/podgents/server/internal/config"
)

func TestTrustedProxyCIDRs(t *testing.T) {
	if len(config.Default().HTTP.TrustedProxyCIDRs) != 0 {
		t.Fatal("proxy trust must be opt-in")
	}
	path := filepath.Join(t.TempDir(), "config.yaml")
	if err := os.WriteFile(path, []byte("http:\n  trusted_proxy_cidrs: [192.0.2.0/24, '2001:db8::/48']\n"), 0600); err != nil {
		t.Fatal(err)
	}
	const key = "PODGENTS_HTTP_TRUSTED_PROXY_CIDRS"
	t.Setenv(key, "")
	if err := os.Unsetenv(key); err != nil {
		t.Fatal(err)
	}
	cfg, err := config.Load(path)
	if err != nil || len(cfg.HTTP.TrustedProxyCIDRs) != 2 || cfg.HTTP.TrustedProxyCIDRs[1].String() != "2001:db8::/48" {
		t.Fatalf("YAML prefixes = %v, err = %v", cfg.HTTP.TrustedProxyCIDRs, err)
	}
	t.Setenv(key, "127.0.0.1/32, ::1/128")
	cfg, err = config.Load(path)
	if err != nil || len(cfg.HTTP.TrustedProxyCIDRs) != 2 || cfg.HTTP.TrustedProxyCIDRs[0].String() != "127.0.0.1/32" {
		t.Fatalf("env prefixes = %v, err = %v", cfg.HTTP.TrustedProxyCIDRs, err)
	}
	t.Setenv(key, "")
	cfg, err = config.Load(path)
	if err != nil || len(cfg.HTTP.TrustedProxyCIDRs) != 0 {
		t.Fatalf("empty override must disable forwarding: %v, %v", cfg.HTTP.TrustedProxyCIDRs, err)
	}
	for _, bad := range []string{"not-a-cidr", "127.0.0.1", "::/0", "0.0.0.0/0", "192.0.2.1/24", "::ffff:192.0.2.0/120"} {
		t.Setenv(key, bad)
		if _, err := config.Load(path); err == nil {
			t.Errorf("accepted unsafe prefix %q", bad)
		}
	}
}

func TestDefaultConfigIsValid(t *testing.T) {
	cfg := config.Default()
	if err := cfg.Validate(); err != nil {
		t.Fatalf("default config must be valid: %v", err)
	}
	if cfg.I18N.DefaultLocale != "en" {
		t.Errorf("default locale = %s, want en (unknown language falls back to English)", cfg.I18N.DefaultLocale)
	}
	if cfg.InstanceMode != config.ModeSelfHosted {
		t.Errorf("default instance mode = %s, want self_hosted", cfg.InstanceMode)
	}
}

// TestOfficialRuntimeIsOptIn guards the deployment default: the bundled runtime stays off
// until a deployment enables it and exposes it through the feature flags.
func TestOfficialRuntimeIsOptIn(t *testing.T) {
	cfg := config.Default()
	if cfg.OfficialRuntime.Enabled {
		t.Fatal("official runtime must be disabled by default")
	}
	t.Setenv("PODGENTS_OFFICIAL_RUNTIME_ENABLED", "true")
	enabled, err := config.Load("")
	if err != nil {
		t.Fatalf("load with official runtime enabled: %v", err)
	}
	if !enabled.OfficialRuntime.Enabled {
		t.Fatal("PODGENTS_OFFICIAL_RUNTIME_ENABLED=true must enable the official runtime")
	}
}

func TestLoadYAMLAndEnvOverride(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "controlplane.yaml")
	yaml := `
environment: dev
instance_mode: self_hosted
http:
  addr: ":9090"
  public_url: "https://podgents.example.com"
database:
  url: "postgres://user:pass@localhost:5432/podgents"
  max_conns: 20
auth:
  providers: [password, github]
  forgot_password: false
  session_ttl: 12h
i18n:
  locales: [zh-CN, en]
  default_locale: zh-CN
limits:
  run_retry_max_attempts: 3
  run_heartbeat_timeout: 30s
  result_submit_window: 6h
  log_retention: 168h
  metrics_sample_interval: 10s
  event_replay_max: 500
dev_tokens:
  - token: "dev-token-1"
    user_id: "user-1"
    workspace_id: "ws-jia"
    role: member
`
	if err := os.WriteFile(path, []byte(yaml), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PODGENTS_HTTP_ADDR", ":7070")
	t.Setenv("PODGENTS_AUTH_PROVIDERS", "password,gitlab")

	cfg, err := config.Load(path)
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if cfg.HTTP.Addr != ":7070" {
		t.Errorf("env override failed: addr=%s", cfg.HTTP.Addr)
	}
	if len(cfg.Auth.Providers) != 2 || cfg.Auth.Providers[1] != "gitlab" {
		t.Errorf("providers = %v, want [password gitlab]", cfg.Auth.Providers)
	}
	if cfg.Auth.ForgotPassword {
		t.Error("forgot_password should be false from YAML")
	}
	if cfg.Limits.RunHeartbeatTimeout != 30*time.Second {
		t.Errorf("heartbeat timeout = %s", cfg.Limits.RunHeartbeatTimeout)
	}
	if cfg.Database.MaxConns != 20 {
		t.Errorf("max conns = %d", cfg.Database.MaxConns)
	}
	if len(cfg.DevTokens) != 1 {
		t.Errorf("dev tokens = %d", len(cfg.DevTokens))
	}
	redacted := cfg.Redacted()
	if _, leaks := redacted["database_url"]; leaks {
		t.Error("redacted config must not expose the database url")
	}
	if redacted["database_set"] != true {
		t.Error("redacted config should report whether a database is configured")
	}
}

// TestExampleConfigLoads checks that the repository example config used by `make serve` loads directly:
// duration fields must be Go duration literals (e.g. 0s); bare integer 0 fails parsing at startup.
func TestExampleConfigLoads(t *testing.T) {
	// Load applies environment overrides; this test only validates the example file, so isolate PODGENTS_* variables.
	for _, entry := range os.Environ() {
		key, value, ok := strings.Cut(entry, "=")
		if !ok || !strings.HasPrefix(key, "PODGENTS_") {
			continue
		}
		if err := os.Unsetenv(key); err != nil {
			t.Fatalf("unset %s: %v", key, err)
		}
		t.Cleanup(func() { _ = os.Setenv(key, value) })
	}

	cfg, err := config.Load(filepath.Join("..", "..", "configs", "controlplane.example.yaml"))
	if err != nil {
		t.Fatalf("example config must load: %v", err)
	}
	// Example default: machine credentials never expire; only unbinding or workspace deletion revokes them.
	if cfg.Machine.CredentialTTL != 0 {
		t.Errorf("credential_ttl = %s, want 0s (no expiry)", cfg.Machine.CredentialTTL)
	}
}

func TestLLMConfigFromEnvAndRedaction(t *testing.T) {
	t.Setenv("PODGENTS_LLM_API_KEY", "secret-key")
	t.Setenv("PODGENTS_LLM_BASE_URL", "https://llm.example.com/v1")
	t.Setenv("PODGENTS_LLM_DEFAULT_MODEL", "title-model")
	t.Setenv("PODGENTS_LLM_TIMEOUT", "4s")
	cfg, err := config.Load("")
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if !cfg.LLM.Enabled() {
		t.Fatal("llm should be enabled with an API key")
	}
	if cfg.LLM.BaseURL != "https://llm.example.com/v1" || cfg.LLM.DefaultModel != "title-model" {
		t.Fatalf("llm config = %#v", cfg.LLM)
	}
	if cfg.LLM.Timeout != 4*time.Second {
		t.Fatalf("llm timeout = %s", cfg.LLM.Timeout)
	}
	redacted := cfg.Redacted()
	if redacted["llm_enabled"] != true {
		t.Fatal("redacted config should report llm enabled")
	}
	if redacted["llm_model"] != "title-model" {
		t.Fatalf("redacted llm model = %v", redacted["llm_model"])
	}
	if _, leaks := redacted["llm_api_key"]; leaks {
		t.Fatal("redacted config must not expose the llm api key")
	}
}

func TestValidationRejectsUnsafeConfigs(t *testing.T) {
	cases := map[string]struct {
		mutate func(*config.Config)
		want   string
	}{
		"dev tokens outside dev": {
			mutate: func(c *config.Config) {
				c.Environment = config.EnvProd
				c.DevTokens = []config.DevToken{{Token: "t", UserID: "u", WorkspaceID: "w", Role: "member"}}
			},
			want: "dev_tokens are only allowed in the dev environment",
		},
		"unknown login provider": {
			mutate: func(c *config.Config) { c.Auth.Providers = []string{"saml"} },
			want:   "not supported",
		},
		"default locale missing from locales": {
			mutate: func(c *config.Config) { c.I18N.Locales = []string{"zh-CN"} },
			want:   "default_locale must be one of",
		},
		"relative public url": {
			mutate: func(c *config.Config) { c.HTTP.PublicURL = "/api" },
			want:   "absolute URL",
		},
		"zero retry attempts": {
			mutate: func(c *config.Config) { c.Limits.RunRetryMaxAttempts = 0 },
			want:   "run_retry_max_attempts",
		},
		"unknown instance mode": {
			mutate: func(c *config.Config) { c.InstanceMode = "cloud" },
			want:   "instance_mode",
		},
		"llm timeout": {
			mutate: func(c *config.Config) { c.LLM.Timeout = 0 },
			want:   "llm.timeout",
		},
		"llm relative base URL": {
			mutate: func(c *config.Config) { c.LLM.BaseURL = "/v1" },
			want:   "llm.base_url",
		},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			cfg := config.Default()
			tc.mutate(&cfg)
			err := cfg.Validate()
			if err == nil {
				t.Fatalf("expected validation error")
			}
			if !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("error %q does not contain %q", err.Error(), tc.want)
			}
		})
	}
}

// TestRunReconcileTimeoutDefaultAndValidation verifies the run reconcile timeout default and validation:
// it bounds how long a run survives after executor loss and must be positive.
func TestRunReconcileTimeoutDefaultAndValidation(t *testing.T) {
	cfg := config.Default()
	if cfg.Limits.RunReconcileTimeout != time.Hour {
		t.Fatalf("default run_reconcile_timeout = %s, want 1h", cfg.Limits.RunReconcileTimeout)
	}
	if err := cfg.Validate(); err != nil {
		t.Fatalf("default config must validate: %v", err)
	}
	// The reconcile grace period must exceed a deployment's unreachable window, or a deployment would end the run.
	if cfg.Limits.RunReconcileTimeout <= cfg.Limits.RunHeartbeatTimeout {
		t.Fatalf("run_reconcile_timeout (%s) must exceed run_heartbeat_timeout (%s)",
			cfg.Limits.RunReconcileTimeout, cfg.Limits.RunHeartbeatTimeout)
	}
	cfg.Limits.RunReconcileTimeout = 0
	if err := cfg.Validate(); err == nil {
		t.Fatal("zero run_reconcile_timeout must be rejected")
	}
}

func TestDesktopDownloadURL(t *testing.T) {
	cfg := config.Default()
	if cfg.Desktop.DownloadURL == "" {
		t.Fatal("default desktop download URL is empty")
	}
	t.Setenv("PODGENTS_DESKTOP_DOWNLOAD_URL", "https://downloads.example.com/desktop")
	loaded, err := config.Load("")
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if loaded.Desktop.DownloadURL != "https://downloads.example.com/desktop" {
		t.Fatalf("desktop download = %q", loaded.Desktop.DownloadURL)
	}

	invalid := config.Default()
	invalid.Desktop.DownloadURL = "relative/path"
	if err := invalid.Validate(); err == nil {
		t.Fatal("relative desktop download URL must be rejected")
	}
	invalid.Desktop.DownloadURL = ""
	if err := invalid.Validate(); err != nil {
		t.Fatalf("an empty desktop download URL disables the entry instead of failing: %v", err)
	}
}

func TestReleaseDownloadDefaults(t *testing.T) {
	cfg := config.Default()
	if !strings.HasPrefix(cfg.Desktop.DownloadURL, "https://github.com/podgents/podgents/releases") {
		t.Fatalf("desktop download default = %q, want the project GitHub releases", cfg.Desktop.DownloadURL)
	}
	if cfg.Artifacts.GitHubRepo != "podgents/podgents" {
		t.Fatalf("artifact repository default = %q, want podgents/podgents", cfg.Artifacts.GitHubRepo)
	}
	if cfg.Artifacts.GitHubTokenEnv != "" {
		t.Fatalf("public releases need no token by default, got env %q", cfg.Artifacts.GitHubTokenEnv)
	}
	if got := cfg.EffectiveArtifactsCacheDir(); got != "data/artifacts-cache" {
		t.Fatalf("default artifacts cache dir = %q, want data/artifacts-cache", got)
	}

	t.Setenv("PODGENTS_ARTIFACTS_CACHE_DIR", "/var/cache/podgents-artifacts")
	loaded, err := config.Load("")
	if err != nil {
		t.Fatalf("load with cache dir env: %v", err)
	}
	if got := loaded.EffectiveArtifactsCacheDir(); got != "/var/cache/podgents-artifacts" {
		t.Fatalf("env artifacts cache dir = %q, want /var/cache/podgents-artifacts", got)
	}
}

func TestSiteICPConfig(t *testing.T) {
	cfg := config.Default()
	if cfg.Site.ICPNumber != "" || cfg.Site.ICPURL != "" {
		t.Fatalf("default ICP config must be empty, got %#v", cfg.Site)
	}
	t.Setenv("PODGENTS_SITE_ICP_NUMBER", "浙ICP备2026000001号-1")
	t.Setenv("PODGENTS_SITE_ICP_URL", "https://beian.miit.gov.cn/")
	loaded, err := config.Load("")
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if loaded.Site.ICPNumber != "浙ICP备2026000001号-1" || loaded.Site.ICPURL != "https://beian.miit.gov.cn/" {
		t.Fatalf("site icp = %#v", loaded.Site)
	}

	invalid := config.Default()
	invalid.Site.ICPURL = "not-a-url"
	if err := invalid.Validate(); err == nil || !strings.Contains(err.Error(), "site.icp_url") {
		t.Fatalf("relative site.icp_url must be rejected, got %v", err)
	}
}

func TestArtifactsBaseURLConfig(t *testing.T) {
	cfg := config.Default()
	if cfg.Artifacts.BaseURL != "" {
		t.Fatalf("default artifacts.base_url = %q, want empty", cfg.Artifacts.BaseURL)
	}

	dir := t.TempDir()
	path := filepath.Join(dir, "controlplane.yaml")
	yaml := `
artifacts:
  base_url: "https://dl.podgents.com/releases"
`
	if err := os.WriteFile(path, []byte(yaml), 0o600); err != nil {
		t.Fatal(err)
	}
	fromYAML, err := config.Load(path)
	if err != nil {
		t.Fatalf("load yaml artifacts.base_url: %v", err)
	}
	if fromYAML.Artifacts.BaseURL != "https://dl.podgents.com/releases" {
		t.Fatalf("yaml artifacts.base_url = %q", fromYAML.Artifacts.BaseURL)
	}

	t.Setenv("PODGENTS_ARTIFACTS_BASE_URL", "https://mirror.example.com/podgents/releases")
	fromEnv, err := config.Load(path)
	if err != nil {
		t.Fatalf("load env artifacts.base_url: %v", err)
	}
	if fromEnv.Artifacts.BaseURL != "https://mirror.example.com/podgents/releases" {
		t.Fatalf("env artifacts.base_url = %q", fromEnv.Artifacts.BaseURL)
	}

	for _, bad := range []string{
		"/relative/releases",
		"ftp://dl.podgents.com/releases",
		"https://dl.podgents.com/releases?foo=bar",
		"https://dl.podgents.com/releases#frag",
	} {
		invalid := config.Default()
		invalid.Artifacts.BaseURL = bad
		if err := invalid.Validate(); err == nil || !strings.Contains(err.Error(), "artifacts.base_url") {
			t.Fatalf("invalid artifacts.base_url %q must be rejected, got %v", bad, err)
		}
	}
}
