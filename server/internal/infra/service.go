// Package infra implements workspace-level infrastructure: cluster onboarding and
// self-hosting, node lifecycle, environments and deployment scopes, unified ingress
// (domain/path/certificate/state layering), and external action records.
package infra

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/podgents/podgents/server/internal/identity"
	"github.com/podgents/podgents/server/internal/sqlkit"
	"github.com/podgents/podgents/server/internal/vault"
)

// RequestMeta carries the request identifier for auditing.
type RequestMeta = identity.RequestMeta

// querier is satisfied by *pgxpool.Pool, *pgx.Conn, and pgx.Tx.
type querier = sqlkit.Querier

// Options is the instance-level configuration for the infrastructure module.
// Zero values are filled with safe defaults.
type Options struct {
	KubernetesMinMinor       int
	KubernetesMaxMinor       int
	DefaultKubernetesVersion string
	StepLeaseTTL             time.Duration
	ObservationTTL           time.Duration
	CertExpiryWarning        time.Duration
	VerifyTimeout            time.Duration
	GatewayTimeout           time.Duration
	Resolver                 HostResolver
	HTTPClient               HTTPDoer
	ACMEIssuer               ACMEIssuer
	ACMEHTTPClient           *http.Client
	DNSProviderFactory       DNSProviderFactory
	TXTLookup                TXTLookupFunc
	DNSPropagationTimeout    time.Duration
	DNSPropagationInterval   time.Duration
	CertRenewalLeaseTTL      time.Duration
	CertManualRenewCooldown  time.Duration
	AllowInsecureACMEForTest bool
}

// AppValidator confirms that an app_id belongs to the workspace and is not deleted.
type AppValidator interface {
	AppExists(ctx context.Context, workspaceID, appID string) (bool, error)
}

// HostResolver resolves ingress domains.
type HostResolver interface {
	LookupHost(ctx context.Context, host string) ([]string, error)
}

// HTTPDoer performs HTTP requests for cluster probing and ingress connectivity checks.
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

	probeHTTPClient HTTPDoer

	probeMu      sync.Mutex
	probeStreaks map[string]probeStreak

	certJobs sync.WaitGroup
}

// WaitCertificateJobs waits for all asynchronously started ACME issuance and renewal jobs to finish.
func (s *Service) WaitCertificateJobs() {
	s.certJobs.Wait()
}

// SetAppValidator registers the app existence validator.
func (s *Service) SetAppValidator(validator AppValidator) { s.apps = validator }

// SetAlertProvisioner registers a callback invoked after cluster or environment creation to provision built-in alert rules.
func (s *Service) SetAlertProvisioner(fn func(ctx context.Context, workspaceID, scopeKind, scopeID, targetName, creatorID string) error) {
	s.alertProvisioner = fn
}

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

// New constructs the infrastructure service. When vault is nil, secret writes are rejected.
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

// SetDeployTargets injects the release module's dependency-check capability.
func (s *Service) SetDeployTargets(targets DeployTargets) { s.release = targets }

// Options returns the effective instance configuration.
func (s *Service) Options() Options { return s.opts }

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
