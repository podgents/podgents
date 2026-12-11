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
	"context"
	"crypto/sha256"
	"embed"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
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
		opts.Getenv = func(key string) string { return "" }
	}
	opts.PublicURL = strings.TrimRight(strings.TrimSpace(opts.PublicURL), "/")

	service := &Service{pool: pool, opts: opts, now: opts.Now}
	service.source, service.warnings = newSource(opts)
	logger := opts.Logger
	if logger == nil {
		logger = slog.Default()
	}
	for _, warning := range service.warnings {
		logger.Warn("install_artifact_source_degraded", "reason", warning)
	}
	// Naming the artifact keeps the warning actionable without leaking values: the operator only
	// needs to know which configured version to fill in.
	for _, component := range unsetComponentVersions(opts) {
		logger.Warn("artifacts_component_version_unset", "component", component,
			"env", "PODGENTS_ARTIFACTS_"+strings.ToUpper(component)+"_VERSION")
	}
	return service
}

func newSource(opts Options) (artifactSource, []string) {
	version := strings.TrimSpace(opts.Version)
	if version == "" || strings.EqualFold(version, "latest") {
		return nil, []string{"artifacts.version_missing_or_latest"}
	}
	var warnings []string
	if dir := strings.TrimSpace(opts.LocalDir); dir != "" {
		return &dirSource{dir: dir, version: version}, warnings
	}
	if rawBaseURL := strings.TrimSpace(opts.BaseURL); rawBaseURL != "" {
		parsed, err := url.Parse(rawBaseURL)
		if err != nil || parsed.Host == "" || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.RawQuery != "" || parsed.Fragment != "" {
			return nil, []string{"artifacts.base_url_invalid"}
		}
		cacheDir := strings.TrimSpace(opts.CacheDir)
		if cacheDir == "" {
			cacheDir = filepath.Join(os.TempDir(), "podgents-artifacts-cache")
		}
		return &httpMirrorSource{
			baseURL:        strings.TrimRight(rawBaseURL, "/"),
			version:        version,
			client:         opts.HTTPClient,
			downloadClient: opts.DownloadClient,
			ttl:            60 * time.Second,
			cacheDir:       cacheDir,
			logger:         opts.Logger,
			now:            opts.Now,
		}, warnings
	}
	if repo := strings.TrimSpace(opts.GitHubRepo); repo != "" {
		token := ""
		if env := strings.TrimSpace(opts.GitHubTokenEnv); env != "" {
			token = strings.TrimSpace(opts.Getenv(env))
			if token == "" {
				// Without release credentials downloads fail; warn but keep the source
				// so requests return an actionable unavailable instead of silently
				// falling back to a local directory.
				warnings = append(warnings, "github_token_env_empty")
			}
		}
		cacheDir := strings.TrimSpace(opts.CacheDir)
		if cacheDir == "" {
			cacheDir = filepath.Join(os.TempDir(), "podgents-artifacts-cache")
		}
		return &githubSource{
			repo:           repo,
			token:          token,
			version:        version,
			client:         opts.HTTPClient,
			downloadClient: opts.DownloadClient,
			apiBase:        "https://api.github.com",
			ttl:            60 * time.Second,
			cacheDir:       cacheDir,
			logger:         opts.Logger,
			now:            opts.Now,
		}, warnings
	}
	return nil, []string{"artifacts.source_missing"}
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
//
// The command has no newlines; the one-time token appears in argv and shell history,
// on par with the existing enroll flow, bounded by a short TTL, single use and
// workspace binding. The script itself uses set +x and never echoes the token.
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

// Manifest exchanges a connect token for the pinned-version manifest.
func (s *Service) Manifest(ctx context.Context, plainToken string) (Manifest, error) {
	if !s.Configured() {
		return Manifest{}, errSourceUnconfigured
	}
	if _, err := s.authorizeToken(ctx, plainToken, tokenMustBeUnused, false); err != nil {
		return Manifest{}, err
	}
	manifest, err := s.source.Manifest(ctx)
	if err != nil {
		return Manifest{}, err
	}
	if manifest.Version != s.opts.Version {
		// A pinned version mismatch is an implementation/release defect: fail closed
		// so clients cannot install another version.
		return Manifest{}, v1.NewAPIError(v1.ErrUnavailable, map[string]any{
			"reason": "artifact_manifest_version_mismatch",
		})
	}
	// Per-artifact versions catch a release directory that was copied only partly: the Daemon
	// archive would install while the control plane and web assets stay on another version.
	if err := verifyComponentVersions(manifest, s.opts); err != nil {
		return Manifest{}, err
	}
	if err := manifest.Validate(s.opts.Targets); err != nil {
		s.opts.Logger.Error("install_manifest_invalid", "error", err.Error())
		return Manifest{}, v1.NewAPIError(v1.ErrUnavailable, map[string]any{"reason": "artifact_manifest_invalid"})
	}
	if s.opts.MinDaemonVersion != "" {
		manifest.MinDaemonVersion = s.opts.MinDaemonVersion
	}
	return manifest, nil
}

// Artifact is the download response metadata for one target.
type Artifact struct {
	Body    io.ReadCloser
	Size    int64
	SHA256  string
	Version string
	Name    string
	ModTime time.Time
}

// Artifact downloads an allowlisted artifact using a connect token.
func (s *Service) Artifact(ctx context.Context, plainToken, osName, arch string) (Artifact, error) {
	if !s.Configured() {
		return Artifact{}, errSourceUnconfigured
	}
	if _, err := s.authorizeToken(ctx, plainToken, tokenMustBeUnused, false); err != nil {
		return Artifact{}, err
	}
	if !allowedTarget(s.opts.Targets, osName, arch) {
		return Artifact{}, errArtifactUnavailable()
	}
	manifest, err := s.source.Manifest(ctx)
	if err != nil {
		return Artifact{}, err
	}
	target, ok := manifest.Target(osName, arch)
	if !ok {
		return Artifact{}, errArtifactUnavailable()
	}
	body, err := s.source.Open(ctx, target)
	if err != nil {
		return Artifact{}, err
	}
	return Artifact{
		Body: body, Size: target.Size, SHA256: target.SHA256,
		Version: manifest.Version, Name: ArtifactName(manifest.Version, osName, arch),
		ModTime: readerModTime(body),
	}, nil
}

// componentVersions pairs each artifact other than the Daemon with the version the manifest
// declares and the version the config names, so the mismatch check and the startup report
// cannot disagree about which components this instance ships.
func componentVersions(manifest Manifest, opts Options) []struct {
	component, declared, configured string
} {
	return []struct {
		component, declared, configured string
	}{
		{"controlplane", manifest.ControlplaneVersion, opts.ControlplaneVersion},
		{"web", manifest.WebVersion, opts.WebVersion},
		{"desktop", manifest.DesktopVersion, opts.DesktopVersion},
	}
}

// verifyComponentVersions fails closed when the release manifest and the configured versions
// disagree for an artifact other than the Daemon.
func verifyComponentVersions(manifest Manifest, opts Options) error {
	for _, check := range componentVersions(manifest, opts) {
		if check.configured == "" || check.declared == check.configured {
			continue
		}
		return v1.NewAPIError(v1.ErrUnavailable, map[string]any{
			"reason":     "artifact_manifest_component_mismatch",
			"component":  check.component,
			"manifest":   check.declared,
			"configured": check.configured,
		})
	}
	return nil
}

// unsetComponentVersions reports artifacts the release manifest declares while the config leaves
// the version empty.
//
// Leaving one empty is legal: the instance simply does not advertise that artifact. But the
// contract omits empty strings, so nothing in the response shows the gap and a client that reads
// the field fails without a server-side trace. Reading the manifest costs one local file, so only
// the local source is inspected; the GitHub source would need a network call at startup.
func unsetComponentVersions(opts Options) []string {
	dir := strings.TrimSpace(opts.LocalDir)
	if dir == "" {
		return nil
	}
	data, err := os.ReadFile(filepath.Join(dir, "manifest.json"))
	if err != nil {
		return nil
	}
	manifest, err := ParseManifest(data)
	if err != nil {
		return nil
	}
	var unset []string
	for _, check := range componentVersions(manifest, opts) {
		if check.declared != "" && check.configured == "" {
			unset = append(unset, check.component)
		}
	}
	return unset
}

func allowedTarget(targets []string, osName, arch string) bool {
	key := TargetKey(osName, arch)
	for _, target := range targets {
		if target == key {
			return true
		}
	}
	return false
}

// ArtifactTarget is the artifact verification info for a platform at the pinned
// release, used by registered machines for updates.
type ArtifactTarget struct {
	Version string
	SHA256  string
	Size    int64
}

// Target returns the artifact verification info for a platform at the pinned release.
//
// Unlike Artifact, authentication differs: install uses a one-time connect token
// (unused, unexpired) while updates use machine credentials, so token checks happen
// at the HTTP layer and this only verifies version, allowlist and manifest consistency.
func (s *Service) Target(ctx context.Context, osName, arch string) (ArtifactTarget, error) {
	manifest, target, err := s.resolveTarget(ctx, osName, arch)
	if err != nil {
		return ArtifactTarget{}, err
	}
	return ArtifactTarget{Version: manifest.Version, SHA256: target.SHA256, Size: target.Size}, nil
}

// ArtifactForUpdate streams the artifact for the pinned release; the caller has
// already verified machine credentials.
func (s *Service) ArtifactForUpdate(ctx context.Context, osName, arch string) (Artifact, error) {
	manifest, manifestTarget, err := s.resolveTarget(ctx, osName, arch)
	if err != nil {
		return Artifact{}, err
	}
	body, err := s.source.Open(ctx, manifestTarget)
	if err != nil {
		return Artifact{}, err
	}
	return Artifact{
		Body: body, Size: manifestTarget.Size, SHA256: manifestTarget.SHA256,
		Version: manifest.Version, Name: ArtifactName(manifest.Version, osName, arch),
		ModTime: readerModTime(body),
	}, nil
}

func (s *Service) resolveTarget(ctx context.Context, osName, arch string) (Manifest, ManifestTarget, error) {
	if !s.Configured() {
		return Manifest{}, ManifestTarget{}, errSourceUnconfigured
	}
	if !allowedTarget(s.opts.Targets, osName, arch) {
		return Manifest{}, ManifestTarget{}, errArtifactUnavailable()
	}
	manifest, err := s.source.Manifest(ctx)
	if err != nil {
		return Manifest{}, ManifestTarget{}, err
	}
	if manifest.Version != s.opts.Version {
		// A pinned version mismatch is a release defect: fail closed so machines
		// cannot upgrade to an unreviewed version.
		return Manifest{}, ManifestTarget{}, v1.NewAPIError(v1.ErrUnavailable, map[string]any{
			"reason": "artifact_manifest_version_mismatch",
		})
	}
	if err := verifyComponentVersions(manifest, s.opts); err != nil {
		return Manifest{}, ManifestTarget{}, err
	}
	target, ok := manifest.Target(osName, arch)
	if !ok {
		return Manifest{}, ManifestTarget{}, errArtifactUnavailable()
	}
	return manifest, target, nil
}

func readerModTime(body io.ReadCloser) time.Time {
	file, ok := body.(*os.File)
	if !ok {
		return time.Time{}
	}
	info, err := file.Stat()
	if err != nil {
		return time.Time{}
	}
	return info.ModTime()
}

// ProgressInput is the progress and failure reason reported by the script.
type ProgressInput struct {
	Stage        string          `json:"stage"`
	MachineID    string          `json:"machine_id"`
	Failure      *ProgressFailed `json:"failure"`
	ArtifactSize int64           `json:"-"`
}

// ProgressFailed is the failure stage and stable reason code.
type ProgressFailed struct {
	Stage  string `json:"stage"`
	Reason string `json:"reason"`
}

// Progress records progress reported by the install script. The script authenticates
// by token, so no session_id is needed.
func (s *Service) Progress(ctx context.Context, plainToken string, in ProgressInput) error {
	// Progress may continue after a successful enroll (the page needs stages like
	// service_started), but a used token cannot report reused_existing.
	record, err := s.authorizeToken(ctx, plainToken, tokenMayBeUsed, true)
	if err != nil {
		return err
	}
	stage := strings.TrimSpace(in.Stage)
	var failureStage, failureReason string
	if in.Failure != nil {
		failureStage = strings.TrimSpace(in.Failure.Stage)
		failureReason = strings.TrimSpace(in.Failure.Reason)
		if !validFailureStages[failureStage] || !validReasons[failureReason] {
			return v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "failure"})
		}
	}
	if stage == "" && failureStage == "" {
		return v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "stage"})
	}
	if stage != "" && !validStages[stage] {
		return v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "stage"})
	}
	if stage == StageReusedExisting {
		// The reused terminal state only applies to the unused-token plus already
		// registered machine path: a used token cannot change the session, otherwise
		// a post-enroll repair would read as a reuse.
		if record.UsedAt != nil {
			return v1.NewAPIError(v1.ErrConflict, map[string]any{"reason": "connect_token_used"})
		}
		if strings.TrimSpace(in.MachineID) == "" {
			return v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "machine_id"})
		}
		if err := s.assertReusableMachine(ctx, record.WorkspaceID, in.MachineID); err != nil {
			return err
		}
	} else if stage != "" && strings.TrimSpace(in.MachineID) != "" {
		// machine_id is only allowed for reused_existing; enroll writes it for other stages.
		return v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "machine_id"})
	}

	machineID := record.MachineID
	if stage == StageReusedExisting {
		id := strings.TrimSpace(in.MachineID)
		machineID = &id
	}
	_, err = s.pool.Exec(ctx, `
		UPDATE machine_connect_tokens
		SET progress_stage = COALESCE(NULLIF($2, ''), progress_stage),
		    failure_stage = $3,
		    failure_reason = $4,
		    progress_at = $5,
		    machine_id = COALESCE($6, machine_id)
		WHERE id = $1`,
		record.ID, stage, nullText(failureStage), nullText(failureReason), s.now(), machineID)
	if err != nil {
		return v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	return nil
}

func nullText(value string) any {
	if strings.TrimSpace(value) == "" {
		return nil
	}
	return value
}

func (s *Service) assertReusableMachine(ctx context.Context, workspaceID, machineID string) error {
	var revokedAt *time.Time
	err := s.pool.QueryRow(ctx,
		`SELECT revoked_at FROM machines WHERE id = $1 AND workspace_id = $2`, machineID, workspaceID,
	).Scan(&revokedAt)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "machine_id"})
		}
		return v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	if revokedAt != nil {
		return v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "machine_id", "reason": "machine_revoked"})
	}
	return nil
}

// tokenRecord is the session view of a connect token.
type tokenRecord struct {
	ID              string
	WorkspaceID     string
	ExpiresAt       time.Time
	UsedAt          *time.Time
	MachineID       *string
	Stage           *string
	FailureStage    *string
	FailureReason   *string
	ProgressAt      *time.Time
	ArtifactVersion *string
}

// Token usage modes: download endpoints require an unused token; progress may
// continue after enroll.
const (
	tokenMustBeUnused = false
	tokenMayBeUsed    = true
)

// authorizeToken validates a connect token. Error semantics match enroll: unknown
// token 401, used/expired 409.
func (s *Service) authorizeToken(ctx context.Context, plainToken string, allowUsed, forUpdate bool) (tokenRecord, error) {
	if s.pool == nil {
		return tokenRecord{}, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	token := strings.TrimSpace(plainToken)
	if token == "" {
		return tokenRecord{}, v1.NewAPIError(v1.ErrUnauthorized, map[string]any{"reason": "connect_token_invalid"})
	}
	query := `
		SELECT id, workspace_id, expires_at, used_at, machine_id, progress_stage,
		       failure_stage, failure_reason, progress_at, artifacts_version
		FROM machine_connect_tokens WHERE token_hash = $1`
	if forUpdate {
		query += " FOR UPDATE"
	}
	var record tokenRecord
	err := s.pool.QueryRow(ctx, query, hashToken(token)).Scan(
		&record.ID, &record.WorkspaceID, &record.ExpiresAt, &record.UsedAt, &record.MachineID,
		&record.Stage, &record.FailureStage, &record.FailureReason, &record.ProgressAt, &record.ArtifactVersion)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return tokenRecord{}, v1.NewAPIError(v1.ErrUnauthorized, map[string]any{"reason": "connect_token_invalid"})
		}
		return tokenRecord{}, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	if record.UsedAt != nil && !allowUsed {
		return tokenRecord{}, v1.NewAPIError(v1.ErrConflict, map[string]any{"reason": "connect_token_used"})
	}
	if !record.ExpiresAt.After(s.now()) {
		return tokenRecord{}, v1.NewAPIError(v1.ErrConflict, map[string]any{
			"reason": "connect_token_expired", "expires_at": record.ExpiresAt,
		})
	}
	return record, nil
}

// Session is the connect session state polled by the page.
type Session struct {
	SessionID        string          `json:"session_id"`
	ExpiresAt        time.Time       `json:"expires_at"`
	State            string          `json:"state"`
	MachineID        *string         `json:"machine_id"`
	MachineState     *string         `json:"machine_state"`
	LastSeenAt       *time.Time      `json:"last_seen_at"`
	Stage            *string         `json:"stage"`
	Failure          *ProgressFailed `json:"failure"`
	ArtifactsVersion string          `json:"artifacts_version,omitempty"`
}

// Session returns the state of one connect session in workspaces visible to the caller.
//
// allowedWorkspaces is the caller's current workspace set; a session outside it is
// treated as missing, without revealing whether it exists in another workspace.
func (s *Service) Session(ctx context.Context, allowedWorkspaces []string, sessionID string) (Session, error) {
	if s.pool == nil {
		return Session{}, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	if _, err := uuid.Parse(sessionID); err != nil || len(allowedWorkspaces) == 0 {
		return Session{}, v1.NewAPIError(v1.ErrNotFound, nil)
	}
	var (
		record      tokenRecord
		machineID   *string
		daemonState *string
		lastSeenAt  *time.Time
		revokedAt   *time.Time
	)
	err := s.pool.QueryRow(ctx, `
		SELECT t.id, t.expires_at, t.used_at, t.machine_id, t.progress_stage,
		       t.failure_stage, t.failure_reason, t.artifacts_version,
		       m.id, m.daemon_state, m.last_seen_at, m.revoked_at
		FROM machine_connect_tokens t
		LEFT JOIN machines m ON m.id = t.machine_id
		WHERE t.id = $1 AND t.workspace_id = ANY($2)`, sessionID, allowedWorkspaces,
	).Scan(&record.ID, &record.ExpiresAt, &record.UsedAt, &record.MachineID, &record.Stage,
		&record.FailureStage, &record.FailureReason, &record.ArtifactVersion,
		&machineID, &daemonState, &lastSeenAt, &revokedAt)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return Session{}, v1.NewAPIError(v1.ErrNotFound, nil)
		}
		return Session{}, v1.NewAPIError(v1.ErrUnavailable, nil)
	}

	session := Session{SessionID: record.ID, ExpiresAt: record.ExpiresAt}
	if record.ArtifactVersion != nil {
		session.ArtifactsVersion = *record.ArtifactVersion
	}
	session.Stage = record.Stage
	if record.FailureStage != nil || record.FailureReason != nil {
		failure := &ProgressFailed{}
		if record.FailureStage != nil {
			failure.Stage = *record.FailureStage
		}
		if record.FailureReason != nil {
			failure.Reason = *record.FailureReason
		}
		session.Failure = failure
	}
	session.MachineID = machineID
	if machineID != nil {
		state := deriveMachineState(daemonState, lastSeenAt, revokedAt, s.now(), s.opts.OfflineAfter)
		session.MachineState = &state
		session.LastSeenAt = lastSeenAt
	}
	session.State = deriveSessionState(record, machineID, revokedAt, s.now())
	return session, nil
}

// deriveSessionState derives the session state in priority order:
// revoked > reused > enrolled > expired > pending.
func deriveSessionState(record tokenRecord, machineID *string, revokedAt *time.Time, now time.Time) string {
	switch {
	case machineID != nil && revokedAt != nil:
		return StateRevoked
	case record.Stage != nil && *record.Stage == StageReusedExisting:
		// Reuse is terminal: it does not fall back to expired when the token later expires.
		return StateReused
	case record.UsedAt != nil:
		return StateEnrolled
	case !record.ExpiresAt.After(now):
		return StateExpired
	default:
		return StatePending
	}
}

// deriveMachineState derives online state from server-side observations; clients
// cannot claim to be online.
func deriveMachineState(stored *string, lastSeenAt *time.Time, revokedAt *time.Time, now time.Time, offlineAfter time.Duration) string {
	if revokedAt != nil {
		return "offline"
	}
	if lastSeenAt == nil {
		return "unknown"
	}
	if now.Sub(*lastSeenAt) <= offlineAfter {
		return "online"
	}
	return "offline"
}

// InstallScript returns the bootstrap script contents (no secrets).
func InstallScript() ([]byte, error) {
	return scriptFS.ReadFile("scripts/install.sh")
}

//go:embed scripts/install.sh
var scriptFS embed.FS
