// Package install implements the server side of one-command download, verify,
// install, configure, start and connect.
//
// Boundaries:
//   - The one-time connect token is the only secret: while unused and unexpired it
//     additionally grants controlled download access; repository credentials stay
//     in the control-plane environment and clients only talk to the control plane.
//   - Pinned version plus allowlist: no version/URL/path parameters, unknown targets
//     return 404, no runtime fallback.
//   - Session state only shows the progress of this connect attempt; a successful
//     connection is still decided by machine_state=online derived from server-side
//     last_seen_at, not by script exit codes or HTTP 200.
//   - Tokens are stored as sha256 only; manifest, artifact, session and progress
//     responses never echo tokens or repository credentials.
package install

import (
	"crypto/sha256"
	"embed"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	v1 "github.com/podgents/podgents/contracts/go/v1"
)

// DefaultTargets is the pinned set of installable targets (single source of truth).
//
// darwin/amd64 may still be cross-built as a fallback but is not in the install
// allowlist: there is no Intel Mac evidence and notarization/distribution is
// undecided, so no instruction targets a machine it cannot install on.
var DefaultTargets = []string{"darwin/arm64", "linux/amd64", "linux/arm64"}

// Install script stages reported by the script and only displayed in the page.
const (
	StageManifestOK     = "manifest_ok"
	StageDownloaded     = "downloaded"
	StageInstalled      = "installed"
	StageServiceStarted = "service_started"
	StageReusedExisting = "reused_existing"
)

// Failure stages and stable reason codes. Reasons are enumerated and never free
// text, so tokens, paths or upstream diagnostics cannot leak into session state.
const (
	FailureStageDownload = "download"
	FailureStageVerify   = "verify"
	FailureStageInstall  = "install"
	FailureStageService  = "service"
	FailureStageEnroll   = "enroll"

	ReasonChecksumMismatch = "checksum_mismatch"
	ReasonDownloadFailed   = "download_failed"
	ReasonVersionMismatch  = "version_mismatch"
	ReasonTargetRejected   = "target_unsupported"
	ReasonPermissionDenied = "permission_denied"
	ReasonServiceFailed    = "service_start_failed"
	ReasonHostLock         = "host_lock_conflict"
	ReasonEnrollFailed     = "enroll_failed"
	ReasonTokenInvalid     = "connect_token_invalid"
	ReasonTokenUsed        = "connect_token_used"
	ReasonTokenExpired     = "connect_token_expired"
	ReasonUnsupported      = "unsupported_platform"
	// Service identity, migration and persistence reasons.
	ReasonIdentityUnprovable  = "identity_unprovable"
	ReasonUserManagerUnavail  = "user_manager_unavailable"
	ReasonLingerUnavailable   = "linger_unavailable"
	ReasonServicePrivilege    = "service_privilege_required"
	ReasonServiceScopeUnknown = "service_scope_unknown"
	ReasonDataOwnerMixed      = "data_owner_mixed"
	ReasonServiceBusy         = "service_busy"
)

// Session states.
const (
	StatePending  = "pending"
	StateReused   = "reused"
	StateEnrolled = "enrolled"
	StateRevoked  = "revoked"
	StateExpired  = "expired"
)

var validStages = map[string]bool{
	StageManifestOK: true, StageDownloaded: true, StageInstalled: true,
	StageServiceStarted: true, StageReusedExisting: true,
}

var validFailureStages = map[string]bool{
	FailureStageDownload: true, FailureStageVerify: true, FailureStageInstall: true,
	FailureStageService: true, FailureStageEnroll: true,
}

var validReasons = map[string]bool{
	ReasonChecksumMismatch: true, ReasonDownloadFailed: true, ReasonVersionMismatch: true,
	ReasonTargetRejected: true, ReasonPermissionDenied: true, ReasonServiceFailed: true,
	ReasonHostLock: true, ReasonEnrollFailed: true, ReasonTokenInvalid: true,
	ReasonTokenUsed: true, ReasonTokenExpired: true, ReasonUnsupported: true,
	ReasonIdentityUnprovable: true, ReasonUserManagerUnavail: true, ReasonLingerUnavailable: true,
	ReasonServicePrivilege: true, ReasonServiceScopeUnknown: true, ReasonDataOwnerMixed: true,
	ReasonServiceBusy: true,
}

// Options configures install distribution. Defaults fail closed: without a pinned
// version or artifact source no command is generated and installability is not advertised.
type Options struct {
	// PublicURL is the public control-plane address; empty falls back to the http config.
	PublicURL string
	// Environment "dev" allows loopback and HTTP addresses; other environments require HTTPS.
	Environment string
	// Version is the pinned Daemon artifact version; "latest" is rejected.
	Version string
	// ControlplaneVersion, WebVersion and DesktopVersion are the versions this instance ships.
	// Empty values skip the check for that artifact.
	ControlplaneVersion string
	WebVersion          string
	DesktopVersion      string
	// MinDaemonVersion is the minimum daemon version declared by the manifest.
	MinDaemonVersion string
	// Targets is the install allowlist; empty uses DefaultTargets.
	Targets []string
	// LocalDir is the local artifact directory (manifest.json + podgents-agent-*.tar.gz).
	LocalDir string
	// BaseURL is an optional static HTTP(S) mirror URL hosting release artifacts
	// ({base_url}/v{version}/manifest.json or {base_url}/manifest.json alongside tarballs).
	BaseURL string
	// CacheDir is the local cache directory for artifacts downloaded from remote sources.
	CacheDir string
	// GitHubRepo is the repository holding releases (owner/name).
	GitHubRepo string
	// GitHubTokenEnv names the environment variable holding an optional read-only token.
	GitHubTokenEnv string
	// OfflineAfter is the same threshold as the machine module, turning last_seen_at into online/offline.
	OfflineAfter time.Duration
	// HTTPClient is used for GitHub API metadata requests; empty uses a default client with short timeout.
	HTTPClient *http.Client
	// DownloadClient is used for large artifact downloads; empty uses a client without a whole-body timeout.
	DownloadClient *http.Client
	// Logger records artifact source warnings (never tokens).
	Logger *slog.Logger
	// Now lets tests control time.
	Now func() time.Time
	// Getenv lets tests inject environment variables.
	Getenv func(string) string
}

// Service is the single entry point for install distribution and session state.
type Service struct {
	pool     *pgxpool.Pool
	opts     Options
	source   artifactSource
	warnings []string
	now      func() time.Time
}

// New builds the install service. Incomplete configuration still constructs the
// service, but Configured is false and endpoints generating connect commands fail
// closed instead of returning commands that cannot run.
func New(pool *pgxpool.Pool, opts Options) *Service {
	if len(opts.Targets) == 0 {
		opts.Targets = append([]string(nil), DefaultTargets...)
	}
	if opts.OfflineAfter <= 0 {
		opts.OfflineAfter = 90 * time.Second
	}
	userClient := opts.HTTPClient
	if opts.HTTPClient == nil {
		opts.HTTPClient = newMetadataHTTPClient()
	}
	if opts.DownloadClient == nil {
		opts.DownloadClient = newDownloadHTTPClient(userClient)
	}
	if opts.Logger == nil {
		opts.Logger = slog.Default()
	}
	if opts.Now == nil {
		opts.Now = func() time.Time { return time.Now().UTC() }
	}
	if opts.Getenv == nil {
		opts.Getenv = func(string) string { return "" }
	}
	opts.PublicURL = strings.TrimRight(strings.TrimSpace(opts.PublicURL), "/")

	service := &Service{pool: pool, opts: opts, now: opts.Now}
	service.source, service.warnings = newSource(opts)
	for _, warning := range service.warnings {
		opts.Logger.Warn("install_artifact_source_degraded", "reason", warning)
	}
	for _, component := range unsetComponentVersions(opts) {
		opts.Logger.Warn("artifacts_component_version_unset", "component", component,
			"env", "PODGENTS_ARTIFACTS_"+strings.ToUpper(component)+"_VERSION")
	}
	return service
}

func resolveReleaseVersion(opts Options) string {
	if tag := strings.TrimSpace(opts.ControlplaneVersion); tag != "" {
		return tag
	}
	return strings.TrimSpace(opts.Version)
}

func newSource(opts Options) (artifactSource, []string) {
	version := strings.TrimSpace(opts.Version)
	if version == "" || strings.EqualFold(version, "latest") {
		return nil, []string{"artifacts.version_missing_or_latest"}
	}
	releaseVersion := resolveReleaseVersion(opts)
	var warnings []string
	if dir := strings.TrimSpace(opts.LocalDir); dir != "" {
		return &dirSource{dir: dir, version: version}, warnings
	}
	if rawBaseURL := strings.TrimSpace(opts.BaseURL); rawBaseURL != "" {
		parsed, err := url.Parse(rawBaseURL)
		if err != nil || parsed.Host == "" || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.RawQuery != "" || parsed.Fragment != "" {
			return nil, []string{"artifacts.base_url_invalid"}
		}
		return &httpMirrorSource{
			baseURL:        strings.TrimRight(rawBaseURL, "/"),
			version:        version,
			releaseVersion: releaseVersion,
			client:         opts.HTTPClient,
			downloadClient: opts.DownloadClient,
			ttl:            60 * time.Second,
			cacheDir:       defaultCacheDir(opts.CacheDir),
			logger:         opts.Logger,
			now:            opts.Now,
		}, warnings
	}
	if repo := strings.TrimSpace(opts.GitHubRepo); repo != "" {
		token := ""
		if env := strings.TrimSpace(opts.GitHubTokenEnv); env != "" {
			token = strings.TrimSpace(opts.Getenv(env))
			if token == "" {
				warnings = append(warnings, "github_token_env_empty")
			}
		}
		return &githubSource{
			repo:           repo,
			token:          token,
			version:        version,
			releaseVersion: releaseVersion,
			client:         opts.HTTPClient,
			downloadClient: opts.DownloadClient,
			apiBase:        "https://api.github.com",
			ttl:            60 * time.Second,
			cacheDir:       defaultCacheDir(opts.CacheDir),
			logger:         opts.Logger,
			now:            opts.Now,
		}, warnings
	}
	return nil, []string{"artifacts.source_missing"}
}

func defaultCacheDir(dir string) string {
	if trimmed := strings.TrimSpace(dir); trimmed != "" {
		return trimmed
	}
	return filepath.Join(os.TempDir(), "podgents-artifacts-cache")
}

// Configured reports whether both a pinned version and an artifact source are present.
func (s *Service) Configured() bool { return s != nil && s.source != nil }

// Close cancels any in-flight background artifact cache downloads.
func (s *Service) Close() {
	if s == nil || s.source == nil {
		return
	}
	if closer, ok := s.source.(interface{ Close() }); ok {
		closer.Close()
	}
}

// Platforms returns the os/arch list derived from the allowlist.
func (s *Service) Platforms() []string {
	if s == nil {
		return nil
	}
	return append([]string(nil), s.opts.Targets...)
}

// Version returns the pinned release version.
func (s *Service) Version() string {
	if s == nil {
		return ""
	}
	return s.opts.Version
}

// ManifestURL is the manifest endpoint address.
func (s *Service) ManifestURL() string {
	if s == nil || s.opts.PublicURL == "" {
		return ""
	}
	return s.opts.PublicURL + "/api/v1/install/manifest"
}

// InstallerURL is the bootstrap script address.
func (s *Service) InstallerURL() string {
	if s == nil || s.opts.PublicURL == "" {
		return ""
	}
	return s.opts.PublicURL + "/install.sh"
}

// PublicURL returns the validated public address.
func (s *Service) PublicURL() string {
	if s == nil {
		return ""
	}
	return s.opts.PublicURL
}

// ValidatePublicURL checks the public address: installers must be able to reach it.
//
// An empty address, loopback, or http outside dev would produce a command that
// cannot install, so generation is rejected.
func ValidatePublicURL(raw, environment string) error {
	trimmed := strings.TrimRight(strings.TrimSpace(raw), "/")
	if trimmed == "" {
		return v1.NewAPIError(v1.ErrUnavailable, map[string]any{"reason": "public_url_unconfigured"})
	}
	if strings.ContainsAny(trimmed, " \t\n\r\"'`") {
		return v1.NewAPIError(v1.ErrUnavailable, map[string]any{"reason": "public_url_invalid"})
	}
	parsed, err := url.Parse(trimmed)
	if err != nil || parsed.Host == "" {
		return v1.NewAPIError(v1.ErrUnavailable, map[string]any{"reason": "public_url_invalid"})
	}
	dev := environment == "dev"
	if parsed.Scheme != "https" && !dev {
		return v1.NewAPIError(v1.ErrUnavailable, map[string]any{
			"reason": "public_url_requires_https", "public_url": trimmed,
		})
	}
	if parsed.Scheme != "https" && parsed.Scheme != "http" {
		return v1.NewAPIError(v1.ErrUnavailable, map[string]any{"reason": "public_url_invalid"})
	}
	if !dev {
		host := strings.ToLower(strings.TrimSuffix(parsed.Hostname(), "."))
		if host == "localhost" || strings.HasSuffix(host, ".localhost") ||
			strings.HasPrefix(host, "127.") || host == "::1" || host == "0.0.0.0" || host == "" {
			return v1.NewAPIError(v1.ErrUnavailable, map[string]any{
				"reason": "public_url_loopback", "public_url": trimmed,
			})
		}
	}
	return nil
}

// InstallCommand builds a single-line, paste-ready connect command.
func (s *Service) InstallCommand(workspaceID, token string) (string, error) {
	if err := ValidatePublicURL(s.opts.PublicURL, s.opts.Environment); err != nil {
		return "", err
	}
	base := s.opts.PublicURL
	return fmt.Sprintf("curl -fsSL %s/install.sh | sh -s -- --server %s --workspace %s --token %s",
		base, base, workspaceID, token), nil
}

// hashToken uses the same digest rule as the machine module (sha256, no plaintext).
func hashToken(token string) []byte {
	sum := sha256.Sum256([]byte(token))
	return sum[:]
}

// InstallScript returns the bootstrap script contents (no secrets).
func InstallScript() ([]byte, error) {
	return scriptFS.ReadFile("scripts/install.sh")
}

//go:embed scripts/install.sh
var scriptFS embed.FS
