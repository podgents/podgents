package vdesktoppool

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/server/internal/identity"
)

// RequestMeta carries request and trace identifiers for audit logging.
type RequestMeta = identity.RequestMeta

// Options configures the dynamic virtual desktop pool service.
type Options struct {
	Now          func() time.Time
	Logger       *slog.Logger
	OfflineAfter time.Duration
	ClaimTimeout time.Duration
	// DefaultImage overrides the fallback virtual desktop OCI image when a pool config omits image.
	DefaultImage string
	// HasActiveViewers reports whether a viewer is currently watching a given botstage session.
	HasActiveViewers func(workspaceID, agentID, sessionName string) bool
}

// Service manages machine pool configuration, Bot lease scheduling, heartbeat reconciliation,
// idle reclamation, and in-memory command relaying.
type Service struct {
	pool             *pgxpool.Pool
	relay            *RelayHub
	now              func() time.Time
	logger           *slog.Logger
	offlineAfter     time.Duration
	claimTimeout     time.Duration
	defaultImage     string
	hasActiveViewers func(workspaceID, agentID, sessionName string) bool
}

// New constructs a virtual desktop pool service.
func New(pool *pgxpool.Pool, opts Options) *Service {
	if opts.Now == nil {
		opts.Now = time.Now
	}
	if opts.Logger == nil {
		opts.Logger = slog.Default()
	}
	if opts.OfflineAfter <= 0 {
		opts.OfflineAfter = 90 * time.Second
	}
	if opts.ClaimTimeout <= 0 {
		opts.ClaimTimeout = defaultClaimTimeout
	}
	defaultImage, err := v1.ValidateVirtualDesktopImage(opts.DefaultImage)
	if err != nil {
		defaultImage = v1.DefaultVirtualDesktopImage
	}
	return &Service{
		pool:             pool,
		relay:            NewRelayHub(opts.Now),
		now:              opts.Now,
		logger:           opts.Logger,
		offlineAfter:     opts.OfflineAfter,
		claimTimeout:     opts.ClaimTimeout,
		defaultImage:     defaultImage,
		hasActiveViewers: opts.HasActiveViewers,
	}
}

// Relay exposes the underlying low-latency command hub for daemon endpoints.
func (s *Service) Relay() *RelayHub { return s.relay }

func (s *Service) isOnline(lastSeen *time.Time, revokedAt *time.Time) bool {
	if revokedAt != nil || lastSeen == nil {
		return false
	}
	return !lastSeen.Before(s.now().UTC().Add(-s.offlineAfter))
}

func (s *Service) effectiveDefaultImage() string {
	if s != nil && s.defaultImage != "" {
		return s.defaultImage
	}
	return v1.DefaultVirtualDesktopImage
}

func (s *Service) decodePoolConfig(raw []byte) v1.VirtualDesktopPoolConfig {
	return decodePoolConfigWithDefault(raw, s.effectiveDefaultImage())
}

func decodePoolConfigWithDefault(raw []byte, defaultImage string) v1.VirtualDesktopPoolConfig {
	defaults := v1.DefaultVirtualDesktopPoolSettings()
	if valid, err := v1.ValidateVirtualDesktopImage(defaultImage); err == nil {
		defaults.Image = valid
	}
	out := v1.VirtualDesktopPoolConfig{
		VirtualDesktopPoolSettings: defaults,
		Revision:                   0,
	}
	if len(raw) == 0 {
		return out
	}
	var parsed v1.VirtualDesktopPoolConfig
	if err := json.Unmarshal(raw, &parsed); err != nil {
		return out
	}
	if strings.TrimSpace(parsed.Image) == "" {
		parsed.Image = defaults.Image
	}
	if norm, err := parsed.VirtualDesktopPoolSettings.Normalize(); err == nil {
		parsed.VirtualDesktopPoolSettings = norm
	} else {
		parsed.VirtualDesktopPoolSettings = out.VirtualDesktopPoolSettings
	}
	return parsed
}

func decodePoolStatus(raw []byte) *v1.VirtualDesktopPoolStatus {
	if len(raw) == 0 {
		return nil
	}
	var parsed v1.VirtualDesktopPoolStatus
	if err := json.Unmarshal(raw, &parsed); err != nil {
		return nil
	}
	return &parsed
}

// SanitizePoolStatus bounds and redacts daemon-reported pool health before persistence.
func SanitizePoolStatus(in *v1.VirtualDesktopPoolStatus) *v1.VirtualDesktopPoolStatus {
	if in == nil {
		return nil
	}
	out := &v1.VirtualDesktopPoolStatus{
		Revision:        max(int64(0), in.Revision),
		DockerAvailable: in.DockerAvailable,
		ErrorReason:     trimBounded(in.ErrorReason, 64),
		ErrorDetail:     trimBounded(in.ErrorDetail, 240),
		RunningCount:    max(0, min(in.RunningCount, v1.MaxVirtualDesktopPoolInstances)),
	}
	limit := min(len(in.Instances), v1.MaxVirtualDesktopPoolInstances*2)
	if limit > 0 {
		out.Instances = make([]v1.VirtualDesktopPoolInstanceReport, 0, limit)
		for i := 0; i < limit; i++ {
			item := in.Instances[i]
			id := strings.TrimSpace(item.ID)
			if _, err := uuid.Parse(id); err != nil {
				continue
			}
			out.Instances = append(out.Instances, v1.VirtualDesktopPoolInstanceReport{
				ID:             id,
				State:          sanitizeInstanceState(item.State),
				Resolution:     trimBounded(item.Resolution, 24),
				Image:          trimBounded(item.Image, 256),
				ImageDigest:    trimBounded(item.ImageDigest, 128),
				Viewers:        max(0, min(item.Viewers, 64)),
				ErrorReason:    trimBounded(item.ErrorReason, 64),
				LastActivityAt: trimBounded(item.LastActivityAt, 40),
			})
		}
	}
	return out
}

func sanitizeInstanceState(raw string) string {
	switch trimmed := strings.TrimSpace(raw); trimmed {
	case v1.VirtualDesktopStateStarting,
		v1.VirtualDesktopStateRunning,
		v1.VirtualDesktopStateSleeping,
		v1.VirtualDesktopStateStopping,
		v1.VirtualDesktopStateError:
		return trimmed
	default:
		return v1.VirtualDesktopStateSleeping
	}
}

func trimBounded(raw string, limit int) string {
	s := strings.TrimSpace(raw)
	if len(s) > limit {
		return s[:limit]
	}
	return s
}

// BuildPoolSummary derives a compact machine summary from stored pool columns and instance counts.
func BuildPoolSummary(cfgRaw, statusRaw []byte, activeCount, runningCount int, defaultImage ...string) *v1.VirtualDesktopPoolSummary {
	if len(cfgRaw) == 0 && len(statusRaw) == 0 && activeCount == 0 {
		return nil
	}
	fallback := v1.DefaultVirtualDesktopImage
	if len(defaultImage) > 0 && strings.TrimSpace(defaultImage[0]) != "" {
		fallback = defaultImage[0]
	}
	cfg := decodePoolConfigWithDefault(cfgRaw, fallback)
	st := decodePoolStatus(statusRaw)
	summary := &v1.VirtualDesktopPoolSummary{
		Enabled:             cfg.Enabled,
		Revision:            cfg.Revision,
		MaxInstances:        cfg.MaxInstances,
		ActiveInstances:     activeCount,
		RunningInstances:    runningCount,
		CPUsPerDesktop:      cfg.CPUsPerDesktop,
		MemoryMiBPerDesktop: cfg.MemoryMiBPerDesktop,
		ShmSizeMiB:          cfg.ShmSizeMiB,
		PidsLimit:           cfg.PidsLimit,
		Resolution:          cfg.Resolution,
		Image:               cfg.Image,
		IdleSleepMinutes:    cfg.IdleSleepMinutes,
	}
	if st != nil {
		summary.DockerAvailable = st.DockerAvailable
		summary.ErrorReason = st.ErrorReason
	}
	return summary
}

func specFromInstance(inst v1.VirtualDesktopInstance) v1.VirtualDesktopCommandSpec {
	return v1.VirtualDesktopCommandSpec{
		CPUs:       inst.CPUs,
		MemoryMiB:  inst.MemoryMiB,
		ShmSizeMiB: inst.ShmSizeMiB,
		PidsLimit:  inst.PidsLimit,
		Resolution: inst.Resolution,
		Image:      inst.Image,
	}
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if trimmed := strings.TrimSpace(v); trimmed != "" {
			return trimmed
		}
	}
	return ""
}

func wrapUnavailable(err error) error {
	if err == nil {
		return nil
	}
	var apiErr v1.APIError
	if errors.As(err, &apiErr) {
		return apiErr
	}
	return v1.NewAPIError(v1.ErrUnavailable, nil)
}

// ErrorToAPI converts internal relay errors to structured contract API errors.
func ErrorToAPI(err error) error {
	if err == nil {
		return nil
	}
	var apiErr v1.APIError
	if errors.As(err, &apiErr) {
		return apiErr
	}
	switch {
	case errors.Is(err, errCommandNotFound):
		return v1.NewAPIError(v1.ErrNotFound, map[string]any{"resource": "virtual_desktop_command"})
	case errors.Is(err, errRelayFull):
		return v1.NewAPIError(v1.ErrConflict, map[string]any{"reason": "vdesktop_relay_busy"})
	case errors.Is(err, errPayloadTooLarge):
		return v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"reason": "file_too_large", "max_bytes": MaxCopyPayloadBytes})
	case errors.Is(err, context.DeadlineExceeded), errors.Is(err, errCommandExpired):
		return v1.NewAPIError(v1.ErrUnavailable, map[string]any{"reason": "vdesktop_command_timeout"})
	default:
		return v1.NewAPIError(v1.ErrUnavailable, map[string]any{"detail": fmt.Sprintf("%v", err)})
	}
}
