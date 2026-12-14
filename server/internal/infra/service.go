// Package infra implements workspace-level infrastructure: cluster onboarding and
// self-hosting, node lifecycle, environments and deployment scopes, unified ingress
// (domain/path/certificate/state layering), and external action records.
//
// Rules:
//   - Cluster credentials, join tokens, and certificate private keys are write-only:
//     plaintext appears only in the request, is encrypted via secrets at rest, and
//     responses only indicate whether they are configured; certificate PEM is public
//     material and may be echoed back.
//   - Onboarded clusters must not be reinstalled or have existing workloads
//     overwritten; self-hosted clusters use only already-onboarded Linux machines.
//     Offboarding only unbinds the platform; destruction is a separate action that
//     must explicitly name the target and downtime impact.
//   - Node readiness (observed from the cluster API) and machine daemon liveness are
//     two independent pieces of information.
//   - App deployment scope is stored as an explicit set of clusters: adding a cluster
//     to an environment does not automatically widen existing app scope.
//   - Unimplemented release-side capabilities (in-flight release verification, real
//     load closure) are declared through the DeployTargets interface; when not
//     injected they return unavailable/blocked rather than faking "no dependencies"
//     or "closed".
package infra

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/server/internal/identity"
	"github.com/podgents/podgents/server/internal/vault"
)

// RequestMeta carries the request identifier for auditing.
type RequestMeta = identity.RequestMeta

// Options is the instance-level configuration for the infrastructure module.
// Zero values are filled with safe defaults.
type Options struct {
	// KubernetesMinMinor / KubernetesMaxMinor is the supported range (1.27–1.31).
	KubernetesMinMinor int
	KubernetesMaxMinor int
	// DefaultKubernetesVersion is the version installed by default for self-hosted
	// clusters (minor version only, e.g. "1.30").
	DefaultKubernetesVersion string
	// StepLeaseTTL is the lease for an executor machine claiming a step.
	StepLeaseTTL time.Duration
	// ObservationTTL is how long an ingress observation stays valid; older results
	// are marked stale and not treated as current.
	ObservationTTL time.Duration
	// CertExpiryWarning is the warning window before a certificate expires.
	CertExpiryWarning time.Duration
	// VerifyTimeout is the per-check timeout for DNS/connectivity checks.
	VerifyTimeout time.Duration
	// GatewayTimeout is the timeout for a single gateway apply/observation call.
	GatewayTimeout time.Duration
	// Resolver and HTTPClient are injectable for tests; when nil, system DNS and the
	// default client are used.
	Resolver   HostResolver
	HTTPClient HTTPDoer
	// ACMEIssuer, ACMEHTTPClient, DNSProviderFactory, and TXTLookup are optional
	// hooks used to customize or test ACME DNS-01 issuance and renewal.
	ACMEIssuer             ACMEIssuer
	ACMEHTTPClient         *http.Client
	DNSProviderFactory     DNSProviderFactory
	TXTLookup              TXTLookupFunc
	DNSPropagationTimeout  time.Duration
	DNSPropagationInterval time.Duration
	// CertRenewalLeaseTTL is the distributed lock duration for one issuance/renewal attempt.
	CertRenewalLeaseTTL time.Duration
	// CertManualRenewCooldown prevents accidental rapid repeated renewals of already-valid certificates.
	CertManualRenewCooldown time.Duration
	// AllowInsecureACMEForTest permits local/http ACME directory URLs in automated tests only.
	AllowInsecureACMEForTest bool
}

// AppValidator is injected by the app module: it confirms app_id belongs to this
// workspace and has not been deleted.
//
// app_environment_scopes / ingress_routes / deployment_targets already reference
// app_id as a uuid. The app table is created later, so no hard foreign key is added
// here (historical data may reference apps that do not exist yet, and a hard foreign
// key would make upgrades fail); new references are validated at the service boundary.
// When not injected, no extra validation is done (keeping the module independently
// testable); production wiring injects it from the control plane.
type AppValidator interface {
	AppExists(ctx context.Context, workspaceID, appID string) (bool, error)
}

// HostResolver resolves ingress domains. Tests may inject a stub; production uses
// the system resolver.
type HostResolver interface {
	LookupHost(ctx context.Context, host string) ([]string, error)
}

// HTTPDoer performs ingress connectivity probes.
type HTTPDoer interface {
	Do(req *http.Request) (*http.Response, error)
}

// Service is the single entry point for clusters, environments, and ingress.
type Service struct {
	pool             *pgxpool.Pool
	vault            *vault.Vault
	opts             Options
	now              func() time.Time
	newID            func() string
	probe            *kubeProber
	release          DeployTargets
	apps             AppValidator
	alertProvisioner func(ctx context.Context, workspaceID, scopeKind, scopeID, targetName, creatorID string) error

	// probeHTTPClient is an SSRF-hardened client used for ingress connectivity probes when no custom HTTPClient is injected.
	probeHTTPClient HTTPDoer

	// probeMu guards probeStreaks, the consecutive background probe outcomes used to debounce
	// visible cluster state.
	probeMu      sync.Mutex
	probeStreaks map[string]probeStreak

	// certJobs tracks in-flight asynchronous ACME issuance/renewal jobs.
	certJobs sync.WaitGroup
}

// WaitCertificateJobs waits for all asynchronously started ACME issuance and renewal jobs to finish.
func (s *Service) WaitCertificateJobs() {
	s.certJobs.Wait()
}

// SetAppValidator is called by the control plane after the app module is created.
func (s *Service) SetAppValidator(validator AppValidator) { s.apps = validator }

// SetAlertProvisioner registers a callback invoked after cluster or environment creation to provision built-in alert rules.
func (s *Service) SetAlertProvisioner(fn func(ctx context.Context, workspaceID, scopeKind, scopeID, targetName, creatorID string) error) {
	s.alertProvisioner = fn
}

// requireApp validates app references; without an injected validator it keeps the
// original behavior.
func (s *Service) requireApp(ctx context.Context, workspaceID, appID string) error {
	if s.apps == nil {
		return nil
	}
	exists, err := s.apps.AppExists(ctx, workspaceID, appID)
	if err != nil {
		return err
	}
	if !exists {
		return errNotFound()
	}
	return nil
}

// New constructs the infrastructure service. When vault is nil, any secret write
// (credentials, private keys, join tokens) is rejected.
func New(pool *pgxpool.Pool, store *vault.Vault, opts Options) *Service {
	if opts.KubernetesMinMinor <= 0 {
		opts.KubernetesMinMinor = 27
	}
	if opts.KubernetesMaxMinor <= 0 {
		opts.KubernetesMaxMinor = 31
	}
	if opts.KubernetesMaxMinor < opts.KubernetesMinMinor {
		opts.KubernetesMaxMinor = opts.KubernetesMinMinor
	}
	if strings.TrimSpace(opts.DefaultKubernetesVersion) == "" {
		opts.DefaultKubernetesVersion = "1.30"
	}
	if opts.StepLeaseTTL <= 0 {
		opts.StepLeaseTTL = 2 * time.Minute
	}
	if opts.ObservationTTL <= 0 {
		opts.ObservationTTL = 5 * time.Minute
	}
	if opts.CertExpiryWarning <= 0 {
		opts.CertExpiryWarning = 30 * 24 * time.Hour
	}
	if opts.VerifyTimeout <= 0 {
		opts.VerifyTimeout = 5 * time.Second
	}
	if opts.GatewayTimeout <= 0 {
		opts.GatewayTimeout = 20 * time.Second
	}
	if opts.CertRenewalLeaseTTL <= 0 {
		opts.CertRenewalLeaseTTL = 10 * time.Minute
	}
	if opts.CertManualRenewCooldown <= 0 {
		opts.CertManualRenewCooldown = 60 * time.Second
	}
	if opts.Resolver == nil {
		opts.Resolver = net.DefaultResolver
	}
	customHTTP := opts.HTTPClient != nil
	if opts.HTTPClient == nil {
		opts.HTTPClient = &http.Client{Timeout: opts.VerifyTimeout}
	}
	probeHTTP := opts.HTTPClient
	if !customHTTP {
		probeHTTP = newSafeProbeHTTPClient(opts.VerifyTimeout, opts.Resolver)
	}
	service := &Service{
		pool:            pool,
		vault:           store,
		opts:            opts,
		now:             func() time.Time { return time.Now().UTC() },
		newID:           func() string { return uuid.NewString() },
		probeHTTPClient: probeHTTP,
	}
	service.probe = &kubeProber{client: opts.HTTPClient, timeout: opts.VerifyTimeout}
	return service
}

// SetClock lets tests control time.
func (s *Service) SetClock(now func() time.Time) { s.now = now }

// SetACMEHooks replaces the ACME issuer and DNS provider factory for integration tests.
func (s *Service) SetACMEHooks(issuer ACMEIssuer, dnsFactory DNSProviderFactory) {
	s.opts.ACMEIssuer = issuer
	s.opts.DNSProviderFactory = dnsFactory
}

// SetDeployTargets injects the release module's dependency-check capability; when not
// injected, related checks are reported as unavailable.
func (s *Service) SetDeployTargets(targets DeployTargets) { s.release = targets }

// Options returns the effective instance configuration.
func (s *Service) Options() Options { return s.opts }

// querier is satisfied by both *pgxpool.Pool and pgx.Tx, allowing state and action
// records to be written in the same transaction.
type querier interface {
	Exec(ctx context.Context, sql string, arguments ...any) (pgconn.CommandTag, error)
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}

// DistributionSupport describes one supported self-hosted Kubernetes distribution.
type DistributionSupport struct {
	ID                        string   `json:"id"`
	Name                      string   `json:"name"`
	Versions                  []string `json:"versions"`
	DefaultVersion            string   `json:"default_version"`
	IngressClasses            []string `json:"ingress_classes"`
	DefaultIngressClass       string   `json:"default_ingress_class"`
	SupportsMultiControlPlane bool     `json:"supports_multi_control_plane"`
	Status                    string   `json:"status"`
	Detail                    string   `json:"detail,omitempty"`
}

// SupportMatrix is the declared cluster support range.
type SupportMatrix struct {
	Kubernetes    SupportRange          `json:"kubernetes"`
	Machines      SupportRange          `json:"machines"`
	Distributions []DistributionSupport `json:"distributions,omitempty"`
	Note          string                `json:"note"`
}

// SupportRange is the support range for a single dimension.
type SupportRange struct {
	Min    string `json:"min"`
	Max    string `json:"max,omitempty"`
	OS     string `json:"os,omitempty"`
	Arch   string `json:"arch,omitempty"`
	Status string `json:"status"`
	Detail string `json:"detail,omitempty"`
}

func (s *Service) selfHostedDistributions() []DistributionSupport {
	allVersions := []string{"1.29", "1.30", "1.31"}
	versions := make([]string, 0, len(allVersions))
	for _, v := range allVersions {
		minor := parseMinor(v)
		if minor >= s.opts.KubernetesMinMinor && minor <= s.opts.KubernetesMaxMinor {
			versions = append(versions, v)
		}
	}
	defaultVer := s.opts.DefaultKubernetesVersion
	if len(versions) > 0 && indexOf(versions, defaultVer) >= len(versions) {
		defaultVer = versions[len(versions)-1]
	}
	return []DistributionSupport{
		{
			ID:                        "k3s",
			Name:                      "K3s",
			Versions:                  versions,
			DefaultVersion:            defaultVer,
			IngressClasses:            []string{"traefik"},
			DefaultIngressClass:       "traefik",
			SupportsMultiControlPlane: true,
			Status:                    "supported",
			Detail:                    "轻量级 Kubernetes 发行版，内置 traefik 入口控制器，支持单机及多控制面高可用",
		},
		{
			ID:                        "rke2",
			Name:                      "RKE2",
			Versions:                  versions,
			DefaultVersion:            defaultVer,
			IngressClasses:            []string{"nginx"},
			DefaultIngressClass:       "nginx",
			SupportsMultiControlPlane: true,
			Status:                    "supported",
			Detail:                    "生产加固型 Kubernetes 发行版，内置 rke2-ingress-nginx 入口控制器，支持多控制面高可用",
		},
	}
}

func (s *Service) distributionSupportOf(name string) (DistributionSupport, bool) {
	target := strings.ToLower(strings.TrimSpace(name))
	if target == "" {
		target = "k3s"
	}
	for _, item := range s.selfHostedDistributions() {
		if item.ID == target {
			return item, true
		}
	}
	return DistributionSupport{}, false
}

// SupportMatrix returns the support range declared by this release.
func (s *Service) SupportMatrix() SupportMatrix {
	return SupportMatrix{
		Kubernetes: SupportRange{
			Min:    fmt.Sprintf("1.%d", s.opts.KubernetesMinMinor),
			Max:    fmt.Sprintf("1.%d", s.opts.KubernetesMaxMinor),
			Status: "supported",
			Detail: "纳管支持 1.27–1.31，自建支持 k3s / rke2（1.29–1.31）；范围外版本在预检阶段失败",
		},
		Machines: SupportRange{
			OS:     "linux",
			Arch:   "amd64/arm64",
			Status: "supported",
			Detail: "仅使用已接入的 Linux 机器，需 root 权限；支持 k3s 与 RKE2（Kubernetes 1.29–1.31），" +
				"已有 Kubernetes 组件的机器不安装、不覆盖",
		},
		Distributions: s.selfHostedDistributions(),
	}
}

// Failure locates a failed external action: stage + stable error code + readable message.
type Failure struct {
	Stage    string    `json:"stage,omitempty"`
	Code     string    `json:"code"`
	Message  string    `json:"message,omitempty"`
	Category string    `json:"category,omitempty"`
	At       time.Time `json:"at"`
}

func (s *Service) failure(stage, code, message, category string) *Failure {
	return &Failure{Stage: stage, Code: code, Message: message, Category: category, At: s.now()}
}

func errInvalid(field string, reason string) error {
	details := map[string]any{"field": field}
	if reason != "" {
		details["reason"] = reason
	}
	return v1.NewAPIError(v1.ErrInvalidArgument, details)
}

func errNotFound() error { return v1.NewAPIError(v1.ErrNotFound, nil) }

func errConflict(reason string, extra map[string]any) error {
	details := map[string]any{"reason": reason}
	for key, value := range extra {
		details[key] = value
	}
	return v1.NewAPIError(v1.ErrConflict, details)
}

func errUnavailable(reason string) error {
	details := map[string]any{}
	if reason != "" {
		details["reason"] = reason
	}
	return v1.NewAPIError(v1.ErrUnavailable, details)
}

func errSecretUnavailable() error {
	return v1.NewAPIError(v1.ErrUnavailable, map[string]any{"reason": "secret_key_not_configured"})
}

func isUUID(value string) bool { _, err := uuid.Parse(value); return err == nil }

func marshaled(value any) []byte {
	payload, err := json.Marshal(value)
	if err != nil {
		return []byte("{}")
	}
	return payload
}

func unmarshalMap(payload []byte) map[string]any {
	out := map[string]any{}
	if len(payload) == 0 {
		return out
	}
	if err := json.Unmarshal(payload, &out); err != nil {
		return map[string]any{}
	}
	return out
}

// setClusterState validates the state-machine transition and writes the cluster
// state; repeating the same state is treated as idempotent success.
func setClusterState(ctx context.Context, db querier, workspaceID, clusterID string, to v1.ClusterState, at time.Time) error {
	var current string
	if err := db.QueryRow(ctx, `
		SELECT state FROM clusters WHERE workspace_id = $1 AND id = $2 FOR UPDATE`,
		workspaceID, clusterID).Scan(&current); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return errNotFound()
		}
		return errUnavailable("")
	}
	from := v1.ClusterState(current)
	if !v1.CanTransitionCluster(from, to) {
		return errConflict("invalid_state_transition", map[string]any{"from": current, "to": string(to)})
	}
	if _, err := db.Exec(ctx, `
		UPDATE clusters SET state = $3, updated_at = $4, version = version + 1
		WHERE workspace_id = $1 AND id = $2`, workspaceID, clusterID, string(to), at); err != nil {
		return errUnavailable("")
	}
	return nil
}

// setNodeState validates the state-machine transition and writes the node state.
func setNodeState(ctx context.Context, db querier, workspaceID, nodeID string, to v1.NodeState, at time.Time) error {
	var current string
	if err := db.QueryRow(ctx, `
		SELECT state FROM cluster_nodes WHERE workspace_id = $1 AND id = $2 FOR UPDATE`,
		workspaceID, nodeID).Scan(&current); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return errNotFound()
		}
		return errUnavailable("")
	}
	if !v1.CanTransitionNode(v1.NodeState(current), to) {
		return errConflict("invalid_state_transition", map[string]any{"from": current, "to": string(to)})
	}
	if _, err := db.Exec(ctx, `
		UPDATE cluster_nodes SET state = $3, updated_at = $4, version = version + 1
		WHERE workspace_id = $1 AND id = $2`, workspaceID, nodeID, string(to), at); err != nil {
		return errUnavailable("")
	}
	return nil
}

var slugPattern = regexp.MustCompile(`[^a-z0-9-]+`)

// namespaceFor generates a stable, valid namespace from the environment name and ID;
// different environments in the same cluster never share one.
func namespaceFor(environmentID, name string) string {
	slug := slugPattern.ReplaceAllString(strings.ToLower(strings.TrimSpace(name)), "-")
	slug = strings.Trim(slug, "-")
	if slug == "" {
		slug = "env"
	}
	if len(slug) > 40 {
		slug = slug[:40]
		slug = strings.Trim(slug, "-")
	}
	suffix := strings.ReplaceAll(environmentID, "-", "")
	if len(suffix) > 8 {
		suffix = suffix[:8]
	}
	return fmt.Sprintf("podgents-%s-%s", slug, suffix)
}

// storeSecretTx encrypts a write-only value into secrets; returns the secret ID for
// later injection.
func (s *Service) storeSecretTx(ctx context.Context, tx pgx.Tx, workspaceID, purpose, hint, value string) (string, error) {
	if s.vault == nil {
		return "", errSecretUnavailable()
	}
	sealed, err := s.vault.Seal([]byte(value))
	if err != nil {
		return "", errUnavailable("secret_encrypt_failed")
	}
	if len(hint) > 120 {
		hint = hint[:120]
	}
	var secretID string
	if err := tx.QueryRow(ctx, `
		INSERT INTO secrets (workspace_id, purpose, key_hint, ciphertext, key_version)
		VALUES ($1, $2, $3, $4, $5) RETURNING id`,
		workspaceID, purpose, hint, sealed, s.vault.Version()).Scan(&secretID); err != nil {
		return "", errUnavailable("")
	}
	return secretID, nil
}

// openSecret reads secret plaintext only inside the server (cluster probing,
// injection at execution); it must never reach responses or logs.
func (s *Service) openSecret(ctx context.Context, workspaceID, secretID string) (string, error) {
	if s.vault == nil {
		return "", errSecretUnavailable()
	}
	if secretID == "" {
		return "", errConflict("secret_not_configured", nil)
	}
	var ciphertext []byte
	if err := s.pool.QueryRow(ctx, `
		SELECT ciphertext FROM secrets
		WHERE workspace_id = $1 AND id = $2 AND cleared_at IS NULL`,
		workspaceID, secretID).Scan(&ciphertext); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return "", errConflict("secret_unavailable", nil)
		}
		return "", errUnavailable("")
	}
	plaintext, err := s.vault.Open(ciphertext)
	if err != nil {
		return "", errConflict("secret_unreadable", nil)
	}
	return string(plaintext), nil
}

// unmarshalAny decodes a jsonb value from the database; on corruption it returns nil
// and the caller treats it as unknown.
func unmarshalAny(payload []byte) any {
	if len(payload) == 0 {
		return nil
	}
	var out any
	if err := json.Unmarshal(payload, &out); err != nil {
		return nil
	}
	return out
}
