package vdesktoppool

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"sort"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/server/internal/audit"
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

func decodePoolConfig(raw []byte) v1.VirtualDesktopPoolConfig {
	return decodePoolConfigWithDefault(raw, v1.DefaultVirtualDesktopImage)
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
			state := sanitizeInstanceState(item.State)
			out.Instances = append(out.Instances, v1.VirtualDesktopPoolInstanceReport{
				ID:             id,
				State:          state,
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
	switch strings.TrimSpace(raw) {
	case v1.VirtualDesktopStateStarting,
		v1.VirtualDesktopStateRunning,
		v1.VirtualDesktopStateSleeping,
		v1.VirtualDesktopStateStopping,
		v1.VirtualDesktopStateError:
		return strings.TrimSpace(raw)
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

// GetMachinePool returns desired config, observed Docker status, and instances for one machine.
func (s *Service) GetMachinePool(ctx context.Context, workspaceID, machineID string) (v1.MachineVirtualDesktopPool, error) {
	if _, err := uuid.Parse(machineID); err != nil {
		return v1.MachineVirtualDesktopPool{}, v1.NewAPIError(v1.ErrNotFound, map[string]any{"resource": "machine"})
	}
	var kind string
	var cfgRaw, statusRaw []byte
	var lastSeen, revokedAt *time.Time
	err := s.pool.QueryRow(ctx, `
		SELECT kind, virtual_desktop_pool_config, virtual_desktop_pool_status, last_seen_at, revoked_at
		FROM machines
		WHERE workspace_id = $1 AND id = $2`, workspaceID, machineID).
		Scan(&kind, &cfgRaw, &statusRaw, &lastSeen, &revokedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return v1.MachineVirtualDesktopPool{}, v1.NewAPIError(v1.ErrNotFound, map[string]any{"resource": "machine"})
	}
	if err != nil {
		return v1.MachineVirtualDesktopPool{}, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	instances, err := s.listInstances(ctx, workspaceID, machineID)
	if err != nil {
		return v1.MachineVirtualDesktopPool{}, err
	}
	cfg := s.decodePoolConfig(cfgRaw)
	activeIDs := make([]string, 0, len(instances))
	for _, inst := range instances {
		if inst.State != v1.VirtualDesktopStateRemoving {
			activeIDs = append(activeIDs, inst.ID)
		}
	}
	cfg.ActiveInstanceIDs = activeIDs
	return v1.MachineVirtualDesktopPool{
		MachineID: machineID,
		Connected: s.isOnline(lastSeen, revokedAt),
		Config:    cfg,
		Observed:  decodePoolStatus(statusRaw),
		Instances: instances,
	}, nil
}

// SaveMachinePool updates a machine's desired virtual desktop pool settings with optimistic revision check.
func (s *Service) SaveMachinePool(
	ctx context.Context,
	workspaceID, machineID, actorKind, actorID string,
	settings v1.VirtualDesktopPoolSettings,
	expectedRevision int64,
	meta RequestMeta,
) (v1.MachineVirtualDesktopPool, error) {
	if _, err := uuid.Parse(machineID); err != nil {
		return v1.MachineVirtualDesktopPool{}, v1.NewAPIError(v1.ErrNotFound, map[string]any{"resource": "machine"})
	}
	if strings.TrimSpace(settings.Image) == "" {
		settings.Image = s.effectiveDefaultImage()
	}
	normalized, err := settings.Normalize()
	if err != nil {
		return v1.MachineVirtualDesktopPool{}, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{
			"field":  "virtual_desktop_pool",
			"detail": err.Error(),
		})
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return v1.MachineVirtualDesktopPool{}, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	var kind string
	var cfgRaw []byte
	var revokedAt *time.Time
	err = tx.QueryRow(ctx, `
		SELECT kind, virtual_desktop_pool_config, revoked_at
		FROM machines
		WHERE workspace_id = $1 AND id = $2
		FOR UPDATE`, workspaceID, machineID).Scan(&kind, &cfgRaw, &revokedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return v1.MachineVirtualDesktopPool{}, v1.NewAPIError(v1.ErrNotFound, map[string]any{"resource": "machine"})
	}
	if err != nil {
		return v1.MachineVirtualDesktopPool{}, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	if kind == "official" {
		return v1.MachineVirtualDesktopPool{}, v1.NewAPIError(v1.ErrPrecondition, map[string]any{"reason": "official_runtime_host"})
	}
	if revokedAt != nil {
		return v1.MachineVirtualDesktopPool{}, v1.NewAPIError(v1.ErrConflict, map[string]any{"reason": "machine_revoked"})
	}
	current := s.decodePoolConfig(cfgRaw)
	if current.Revision != expectedRevision {
		return v1.MachineVirtualDesktopPool{}, v1.NewAPIError(v1.ErrConflict, map[string]any{
			"reason":           "revision_mismatch",
			"current_revision": current.Revision,
		})
	}
	next := v1.VirtualDesktopPoolConfig{
		VirtualDesktopPoolSettings: normalized,
		Revision:                   current.Revision + 1,
	}
	encoded, err := json.Marshal(next)
	if err != nil {
		return v1.MachineVirtualDesktopPool{}, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	if _, err := tx.Exec(ctx, `
		UPDATE machines
		SET virtual_desktop_pool_config = $3
		WHERE workspace_id = $1 AND id = $2`,
		workspaceID, machineID, encoded); err != nil {
		return v1.MachineVirtualDesktopPool{}, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	if err := audit.Write(ctx, tx, audit.Entry{
		WorkspaceID: workspaceID,
		ActorKind:   actorKind,
		ActorID:     actorID,
		Action:      "machine.vdesktop_pool.save",
		TargetKind:  "machine",
		TargetID:    machineID,
		RequestID:   meta.RequestID,
		TraceID:     meta.TraceID,
		Details: map[string]any{
			"revision":               next.Revision,
			"enabled":                next.Enabled,
			"max_instances":          next.MaxInstances,
			"cpus_per_desktop":       next.CPUsPerDesktop,
			"memory_mib_per_desktop": next.MemoryMiBPerDesktop,
			"shm_size_mib":           next.ShmSizeMiB,
			"pids_limit":             next.PidsLimit,
			"resolution":             next.Resolution,
			"image":                  next.Image,
			"idle_sleep_minutes":     next.IdleSleepMinutes,
		},
	}); err != nil {
		return v1.MachineVirtualDesktopPool{}, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	if err := tx.Commit(ctx); err != nil {
		return v1.MachineVirtualDesktopPool{}, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	return s.GetMachinePool(ctx, workspaceID, machineID)
}

// ApplyHeartbeat persists daemon-reported pool health, reconciles instance states, and returns
// the desired pool config with current active instance IDs for orphan cleanup.
func (s *Service) ApplyHeartbeat(ctx context.Context, workspaceID, machineID string, reported *v1.VirtualDesktopPoolStatus) (*v1.VirtualDesktopPoolConfig, error) {
	now := s.now().UTC()
	sanitized := SanitizePoolStatus(reported)
	if sanitized != nil {
		raw, _ := json.Marshal(sanitized)
		if _, err := s.pool.Exec(ctx, `
			UPDATE machines
			SET virtual_desktop_pool_status = $3
			WHERE workspace_id = $1 AND id = $2`, workspaceID, machineID, raw); err != nil {
			return nil, err
		}
		byID := make(map[string]v1.VirtualDesktopPoolInstanceReport, len(sanitized.Instances))
		for _, item := range sanitized.Instances {
			byID[item.ID] = item
		}
		rows, err := s.pool.Query(ctx, `
			SELECT id::text, state, updated_at
			FROM virtual_desktop_instances
			WHERE workspace_id = $1 AND machine_id = $2 AND state <> 'removing'`, workspaceID, machineID)
		if err == nil {
			type dbInst struct {
				id        string
				state     string
				updatedAt time.Time
			}
			var existing []dbInst
			for rows.Next() {
				var d dbInst
				if rows.Scan(&d.id, &d.state, &d.updatedAt) == nil {
					existing = append(existing, d)
				}
			}
			rows.Close()
			for _, d := range existing {
				rep, seen := byID[d.id]
				if seen {
					// Keep active starting state if heartbeat raced with an in-flight start.
					if d.state == v1.VirtualDesktopStateStarting && now.Sub(d.updatedAt) < 30*time.Second && rep.State != v1.VirtualDesktopStateRunning {
						continue
					}
					if rep.Viewers > 0 {
						_, _ = s.pool.Exec(ctx, `
							UPDATE virtual_desktop_instances
							SET state = $3, error_reason = $4, last_activity_at = GREATEST(last_activity_at, $5), updated_at = $5
							WHERE id = $1 AND workspace_id = $2 AND state <> 'removing'`,
							d.id, workspaceID, rep.State, rep.ErrorReason, now)
					} else if rep.State != d.state {
						_, _ = s.pool.Exec(ctx, `
							UPDATE virtual_desktop_instances
							SET state = $3, error_reason = $4, updated_at = $5
							WHERE id = $1 AND workspace_id = $2 AND state <> 'removing'`,
							d.id, workspaceID, rep.State, rep.ErrorReason, now)
					}
				} else if d.state == v1.VirtualDesktopStateRunning && now.Sub(d.updatedAt) > 45*time.Second {
					_, _ = s.pool.Exec(ctx, `
						UPDATE virtual_desktop_instances
						SET state = $3, updated_at = $4
						WHERE id = $1 AND workspace_id = $2 AND state = 'running'`,
						d.id, workspaceID, v1.VirtualDesktopStateSleeping, now)
				}
			}
		}
	}

	var cfgRaw []byte
	if err := s.pool.QueryRow(ctx, `
		SELECT virtual_desktop_pool_config
		FROM machines
		WHERE workspace_id = $1 AND id = $2`, workspaceID, machineID).Scan(&cfgRaw); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, nil
		}
		return nil, err
	}
	hasReportedInstances := sanitized != nil && len(sanitized.Instances) > 0
	if len(cfgRaw) == 0 && !hasReportedInstances {
		return nil, nil
	}
	cfg := s.decodePoolConfig(cfgRaw)
	activeIDs := []string{}
	rows, err := s.pool.Query(ctx, `
		SELECT id::text
		FROM virtual_desktop_instances
		WHERE workspace_id = $1 AND machine_id = $2 AND state <> 'removing'
		ORDER BY created_at ASC`, workspaceID, machineID)
	if err == nil {
		for rows.Next() {
			var id string
			if rows.Scan(&id) == nil {
				activeIDs = append(activeIDs, id)
			}
		}
		rows.Close()
	}
	cfg.ActiveInstanceIDs = activeIDs
	return &cfg, nil
}

// ListWorkspacePool returns aggregated pool capacity across the workspace and optional machine-filtered instances.
func (s *Service) ListWorkspacePool(ctx context.Context, workspaceID, machineID string) (v1.WorkspaceVirtualDesktopPoolOverview, error) {
	if machineID != "" {
		if _, err := uuid.Parse(machineID); err != nil {
			return v1.WorkspaceVirtualDesktopPoolOverview{}, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "machine_id"})
		}
	}
	overview := v1.WorkspaceVirtualDesktopPoolOverview{Instances: []v1.VirtualDesktopInstance{}}
	rows, err := s.pool.Query(ctx, `
		SELECT id::text, kind, virtual_desktop_pool_config, virtual_desktop_pool_status, last_seen_at, revoked_at
		FROM machines
		WHERE workspace_id = $1 AND revoked_at IS NULL AND kind <> 'official'`, workspaceID)
	if err != nil {
		return overview, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	for rows.Next() {
		var id, kind string
		var cfgRaw, statusRaw []byte
		var lastSeen, revokedAt *time.Time
		if err := rows.Scan(&id, &kind, &cfgRaw, &statusRaw, &lastSeen, &revokedAt); err != nil {
			rows.Close()
			return overview, v1.NewAPIError(v1.ErrUnavailable, nil)
		}
		if machineID != "" && id != machineID {
			continue
		}
		cfg := s.decodePoolConfig(cfgRaw)
		if !cfg.Enabled {
			continue
		}
		overview.EnabledMachines++
		st := decodePoolStatus(statusRaw)
		if s.isOnline(lastSeen, revokedAt) && st != nil && st.DockerAvailable {
			overview.ReadyMachines++
			overview.TotalCapacity += cfg.MaxInstances
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return overview, v1.NewAPIError(v1.ErrUnavailable, nil)
	}

	instances, err := s.listInstances(ctx, workspaceID, machineID)
	if err != nil {
		return overview, err
	}
	overview.Instances = instances
	for _, inst := range instances {
		if inst.State == v1.VirtualDesktopStateRemoving {
			continue
		}
		overview.ActiveInstances++
		if inst.State == v1.VirtualDesktopStateRunning {
			overview.RunningInstances++
		}
	}
	return overview, nil
}

// ActiveLeaseForBot returns the Bot's currently leased remote pool desktop, if any.
func (s *Service) ActiveLeaseForBot(ctx context.Context, workspaceID, agentID string) (*v1.VirtualDesktopInstance, error) {
	if _, err := uuid.Parse(agentID); err != nil {
		return nil, nil
	}
	row := s.pool.QueryRow(ctx, `
		SELECT i.id::text, i.workspace_id::text, i.machine_id::text, coalesce(m.name, ''), m.last_seen_at, m.revoked_at,
		       coalesce(i.agent_id::text, ''), coalesce(a.name, ''),
		       i.backend, i.state, i.cpus, i.memory_mib, i.shm_size_mib, i.pids_limit,
		       i.resolution, i.image, i.idle_sleep_minutes, i.error_reason, i.error_detail,
		       i.leased_at, i.last_activity_at, i.created_at, i.updated_at
		FROM virtual_desktop_instances i
		LEFT JOIN machines m ON m.workspace_id = i.workspace_id AND m.id = i.machine_id
		LEFT JOIN agents a ON a.workspace_id = i.workspace_id AND a.id = i.agent_id
		WHERE i.workspace_id = $1 AND i.agent_id = $2 AND i.state <> 'removing'
		LIMIT 1`, workspaceID, agentID)
	inst, err := s.scanInstance(row)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	return &inst, nil
}

// BotSummary computes effective local/remote virtual desktop availability for a Bot.
func (s *Service) BotSummary(ctx context.Context, workspaceID, agentID string) (v1.BotVirtualDesktopSummary, error) {
	var runtimeKind, machineID, source, pinnedMachineID string
	var botEnabled bool
	err := s.pool.QueryRow(ctx, `
		SELECT a.runtime_kind, coalesce(a.machine_id::text, ''), coalesce(b.enabled, false),
		       coalesce(b.desktop_source, 'auto'), coalesce(b.desktop_machine_id::text, '')
		FROM agents a
		LEFT JOIN agent_bots b ON b.workspace_id = a.workspace_id AND b.agent_id = a.id
		WHERE a.workspace_id = $1 AND a.id = $2 AND a.deleted_at IS NULL`, workspaceID, agentID).
		Scan(&runtimeKind, &machineID, &botEnabled, &source, &pinnedMachineID)
	if errors.Is(err, pgx.ErrNoRows) {
		return v1.BotVirtualDesktopSummary{}, v1.NewAPIError(v1.ErrNotFound, map[string]any{"resource": "agent"})
	}
	if err != nil {
		return v1.BotVirtualDesktopSummary{}, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	if !v1.IsValidDesktopSource(source) {
		source = v1.DesktopSourceAuto
	}
	out := v1.BotVirtualDesktopSummary{
		Mode:            v1.VirtualDesktopModeNone,
		Source:          source,
		PinnedMachineID: pinnedMachineID,
	}
	if pinnedMachineID != "" {
		var pinnedName string
		if qErr := s.pool.QueryRow(ctx, `
			SELECT name FROM machines WHERE workspace_id = $1 AND id = $2`,
			workspaceID, pinnedMachineID).Scan(&pinnedName); qErr == nil {
			out.PinnedMachineName = pinnedName
		}
	}
	if !botEnabled {
		return out, nil
	}

	localEnabled := false
	if runtimeKind != "official" && machineID != "" {
		var vdRaw []byte
		if qErr := s.pool.QueryRow(ctx, `
			SELECT virtual_desktop_status FROM machines
			WHERE workspace_id = $1 AND id = $2 AND revoked_at IS NULL`, workspaceID, machineID).Scan(&vdRaw); qErr == nil && len(vdRaw) > 0 {
			var vd v1.VirtualDesktopStatus
			if json.Unmarshal(vdRaw, &vd) == nil && vd.Enabled {
				localEnabled = true
			}
		}
	}

	overview, err := s.ListWorkspacePool(ctx, workspaceID, pinnedMachineID)
	if err != nil {
		return out, err
	}
	out.PoolMachines = overview.ReadyMachines
	out.PoolCapacity = overview.TotalCapacity
	out.PoolInUse = overview.ActiveInstances
	out.PoolReady = overview.ReadyMachines > 0 && overview.TotalCapacity > 0
	if pinnedMachineID != "" {
		out.PinnedMachineReady = out.PoolReady
	}

	lease, err := s.ActiveLeaseForBot(ctx, workspaceID, agentID)
	if err != nil {
		return out, err
	}
	out.Instance = lease

	if runtimeKind == "official" {
		if source != v1.DesktopSourceLocal && (out.PoolReady || lease != nil) {
			out.Available = true
			out.Mode = v1.VirtualDesktopModeRemote
		}
		return out, nil
	}
	switch source {
	case v1.DesktopSourceLocal:
		if localEnabled {
			out.Available = true
			out.Mode = v1.VirtualDesktopModeLocal
		}
	case v1.DesktopSourcePool:
		if out.PoolReady || lease != nil {
			out.Available = true
			out.Mode = v1.VirtualDesktopModeRemote
		}
	default:
		if pinnedMachineID != "" {
			if out.PoolReady || lease != nil {
				out.Available = true
				out.Mode = v1.VirtualDesktopModeRemote
			}
		} else if localEnabled {
			out.Available = true
			out.Mode = v1.VirtualDesktopModeLocal
		} else if out.PoolReady || lease != nil {
			out.Available = true
			out.Mode = v1.VirtualDesktopModeRemote
		}
	}
	return out, nil
}

// AcquireForBot reuses a Bot's existing pool desktop lease or dynamically allocates one on the
// least-loaded online pool-enabled machine with Docker available.
func (s *Service) AcquireForBot(ctx context.Context, workspaceID, agentID string, ensureRunning bool) (v1.VirtualDesktopInstance, error) {
	if _, err := uuid.Parse(agentID); err != nil {
		return v1.VirtualDesktopInstance{}, v1.NewAPIError(v1.ErrNotFound, map[string]any{"resource": "agent"})
	}
	inst, created, err := s.allocateOrReuseLease(ctx, workspaceID, agentID, ensureRunning)
	if err != nil {
		return v1.VirtualDesktopInstance{}, err
	}
	if !ensureRunning {
		return inst, nil
	}
	if inst.State == v1.VirtualDesktopStateRunning && inst.MachineOnline {
		return inst, nil
	}
	spec := specFromInstance(inst)
	res, _, dispErr := s.relay.Dispatch(ctx, workspaceID, inst.MachineID, v1.VirtualDesktopCommand{
		DesktopID:      inst.ID,
		Action:         v1.VirtualDesktopCmdEnsureStarted,
		Spec:           &spec,
		TimeoutSeconds: 600,
	}, nil, s.claimTimeout)
	if dispErr != nil {
		if created {
			_, _ = s.pool.Exec(ctx, `DELETE FROM virtual_desktop_instances WHERE id = $1 AND workspace_id = $2`, inst.ID, workspaceID)
		} else {
			s.recordInstanceError(ctx, workspaceID, inst.ID, "daemon_unreachable", dispErr.Error())
		}
		return v1.VirtualDesktopInstance{}, dispErr
	}
	if !res.OK {
		code := res.ErrorCode
		if code == "" {
			code = "start_failed"
		}
		if created {
			_, _ = s.pool.Exec(ctx, `DELETE FROM virtual_desktop_instances WHERE id = $1 AND workspace_id = $2`, inst.ID, workspaceID)
		} else {
			s.recordInstanceError(ctx, workspaceID, inst.ID, code, res.ErrorDetail)
		}
		return v1.VirtualDesktopInstance{}, v1.NewAPIError(v1.ErrUnavailable, map[string]any{
			"reason": code,
			"detail": trimBounded(res.ErrorDetail, 240),
		})
	}
	now := s.now().UTC()
	_, _ = s.pool.Exec(ctx, `
		UPDATE virtual_desktop_instances
		SET state = $3, error_reason = '', error_detail = '', last_activity_at = $4, updated_at = $4
		WHERE id = $1 AND workspace_id = $2 AND state <> 'removing'`,
		inst.ID, workspaceID, v1.VirtualDesktopStateRunning, now)
	updated, err := s.getInstance(ctx, workspaceID, inst.ID)
	if err != nil {
		return inst, nil
	}
	return updated, nil
}

func (s *Service) allocateOrReuseLease(ctx context.Context, workspaceID, agentID string, ensureRunning bool) (v1.VirtualDesktopInstance, bool, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return v1.VirtualDesktopInstance{}, false, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	var botEnabled bool
	var source, pinnedMachineID string
	err = tx.QueryRow(ctx, `
		SELECT b.enabled, coalesce(b.desktop_source, 'auto'), coalesce(b.desktop_machine_id::text, '')
		FROM agent_bots b
		JOIN agents a ON a.workspace_id = b.workspace_id AND a.id = b.agent_id
		WHERE b.workspace_id = $1 AND b.agent_id = $2 AND a.deleted_at IS NULL`, workspaceID, agentID).
		Scan(&botEnabled, &source, &pinnedMachineID)
	if errors.Is(err, pgx.ErrNoRows) || !botEnabled {
		return v1.VirtualDesktopInstance{}, false, v1.NewAPIError(v1.ErrConflict, map[string]any{"reason": "bot_disabled"})
	}
	if err != nil {
		return v1.VirtualDesktopInstance{}, false, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	if source == v1.DesktopSourceLocal {
		return v1.VirtualDesktopInstance{}, false, v1.NewAPIError(v1.ErrPrecondition, map[string]any{"reason": "desktop_source_local_only"})
	}

	// Reuse existing lease when present and compatible with any pinned host setting.
	var existingID, existingMachineID, existingMachineName, existingState string
	var existingLastSeen, existingRevoked *time.Time
	var existingStatusRaw []byte
	err = tx.QueryRow(ctx, `
		SELECT i.id::text, i.machine_id::text, coalesce(m.name, ''), i.state, m.last_seen_at, m.revoked_at, m.virtual_desktop_pool_status
		FROM virtual_desktop_instances i
		JOIN machines m ON m.workspace_id = i.workspace_id AND m.id = i.machine_id
		WHERE i.workspace_id = $1 AND i.agent_id = $2 AND i.state <> 'removing'
		FOR UPDATE OF i`, workspaceID, agentID).
		Scan(&existingID, &existingMachineID, &existingMachineName, &existingState, &existingLastSeen, &existingRevoked, &existingStatusRaw)
	if err == nil {
		if existingRevoked != nil {
			// Previous host was revoked: remove stale DB lease so the Bot can acquire on a healthy host.
			if _, dErr := tx.Exec(ctx, `DELETE FROM virtual_desktop_instances WHERE id = $1 AND workspace_id = $2`, existingID, workspaceID); dErr != nil {
				return v1.VirtualDesktopInstance{}, false, v1.NewAPIError(v1.ErrUnavailable, nil)
			}
		} else if pinnedMachineID != "" && existingMachineID != pinnedMachineID {
			// Do not silently destroy or drift from an existing lease when the pinned host changed.
			return v1.VirtualDesktopInstance{}, false, v1.NewAPIError(v1.ErrConflict, map[string]any{
				"reason":            "vdesktop_pinned_machine_mismatch",
				"machine_id":        existingMachineID,
				"machine_name":      existingMachineName,
				"pinned_machine_id": pinnedMachineID,
				"desktop_id":        existingID,
			})
		} else {
			st := decodePoolStatus(existingStatusRaw)
			if s.isOnline(existingLastSeen, existingRevoked) && st != nil && st.DockerAvailable {
				if ensureRunning {
					now := s.now().UTC()
					if existingState == v1.VirtualDesktopStateRunning {
						if _, uErr := tx.Exec(ctx, `
							UPDATE virtual_desktop_instances SET last_activity_at = $3, updated_at = $3
							WHERE id = $1 AND workspace_id = $2`, existingID, workspaceID, now); uErr != nil {
							return v1.VirtualDesktopInstance{}, false, v1.NewAPIError(v1.ErrUnavailable, nil)
						}
					} else {
						if _, uErr := tx.Exec(ctx, `
							UPDATE virtual_desktop_instances
							SET state = $3, error_reason = '', error_detail = '', last_activity_at = $4, updated_at = $4
							WHERE id = $1 AND workspace_id = $2`,
							existingID, workspaceID, v1.VirtualDesktopStateStarting, now); uErr != nil {
							return v1.VirtualDesktopInstance{}, false, v1.NewAPIError(v1.ErrUnavailable, nil)
						}
					}
				}
				if err := tx.Commit(ctx); err != nil {
					return v1.VirtualDesktopInstance{}, false, v1.NewAPIError(v1.ErrUnavailable, nil)
				}
				inst, gErr := s.getInstance(ctx, workspaceID, existingID)
				return inst, false, gErr
			}
			return v1.VirtualDesktopInstance{}, false, v1.NewAPIError(v1.ErrUnavailable, map[string]any{
				"reason":     "vdesktop_host_offline",
				"machine_id": existingMachineID,
				"desktop_id": existingID,
			})
		}
	} else if !errors.Is(err, pgx.ErrNoRows) {
		return v1.VirtualDesktopInstance{}, false, v1.NewAPIError(v1.ErrUnavailable, nil)
	}

	type candidate struct {
		id       string
		name     string
		cfg      v1.VirtualDesktopPoolConfig
		active   int
		lastSeen time.Time
	}

	var chosen candidate
	if pinnedMachineID != "" {
		// Pin mode: allocate strictly on the configured host without falling back to other pool hosts.
		var id, name, kind string
		var cfgRaw, statusRaw []byte
		var lastSeen, revokedAt *time.Time
		err := tx.QueryRow(ctx, `
			SELECT m.id::text, m.name, m.kind, m.virtual_desktop_pool_config, m.virtual_desktop_pool_status, m.last_seen_at, m.revoked_at
			FROM machines m
			WHERE m.workspace_id = $1 AND m.id = $2
			FOR UPDATE`, workspaceID, pinnedMachineID).
			Scan(&id, &name, &kind, &cfgRaw, &statusRaw, &lastSeen, &revokedAt)
		if errors.Is(err, pgx.ErrNoRows) {
			return v1.VirtualDesktopInstance{}, false, v1.NewAPIError(v1.ErrPrecondition, map[string]any{
				"reason":     "vdesktop_pinned_machine_not_found",
				"machine_id": pinnedMachineID,
			})
		}
		if err != nil {
			return v1.VirtualDesktopInstance{}, false, v1.NewAPIError(v1.ErrUnavailable, nil)
		}
		if revokedAt != nil {
			return v1.VirtualDesktopInstance{}, false, v1.NewAPIError(v1.ErrPrecondition, map[string]any{
				"reason":       "vdesktop_pinned_machine_revoked",
				"machine_id":   id,
				"machine_name": name,
			})
		}
		if kind == "official" {
			return v1.VirtualDesktopInstance{}, false, v1.NewAPIError(v1.ErrPrecondition, map[string]any{
				"reason":     "official_runtime_host",
				"machine_id": id,
			})
		}
		cfg := s.decodePoolConfig(cfgRaw)
		if !cfg.Enabled {
			return v1.VirtualDesktopInstance{}, false, v1.NewAPIError(v1.ErrPrecondition, map[string]any{
				"reason":       "vdesktop_pinned_pool_disabled",
				"machine_id":   id,
				"machine_name": name,
			})
		}
		if !s.isOnline(lastSeen, revokedAt) {
			return v1.VirtualDesktopInstance{}, false, v1.NewAPIError(v1.ErrUnavailable, map[string]any{
				"reason":       "vdesktop_pinned_machine_offline",
				"machine_id":   id,
				"machine_name": name,
			})
		}
		st := decodePoolStatus(statusRaw)
		if st == nil || !st.DockerAvailable {
			return v1.VirtualDesktopInstance{}, false, v1.NewAPIError(v1.ErrUnavailable, map[string]any{
				"reason":       "vdesktop_pinned_docker_unavailable",
				"machine_id":   id,
				"machine_name": name,
			})
		}
		var active int
		if err := tx.QueryRow(ctx, `
			SELECT count(*) FROM virtual_desktop_instances
			WHERE workspace_id = $1 AND machine_id = $2 AND state <> 'removing'`, workspaceID, id).Scan(&active); err != nil {
			return v1.VirtualDesktopInstance{}, false, v1.NewAPIError(v1.ErrUnavailable, nil)
		}
		if active >= cfg.MaxInstances {
			return v1.VirtualDesktopInstance{}, false, v1.NewAPIError(v1.ErrConflict, map[string]any{
				"reason":        "vdesktop_pinned_machine_full",
				"machine_id":    id,
				"machine_name":  name,
				"active":        active,
				"max_instances": cfg.MaxInstances,
			})
		}
		chosen = candidate{id: id, name: name, cfg: cfg, active: active, lastSeen: *lastSeen}
	} else {
		// Lock non-revoked candidate host machines in deterministic ID order to avoid deadlocks.
		rows, err := tx.Query(ctx, `
			SELECT m.id::text, m.name, m.virtual_desktop_pool_config, m.virtual_desktop_pool_status, m.last_seen_at, m.revoked_at
			FROM machines m
			WHERE m.workspace_id = $1
			  AND m.revoked_at IS NULL
			  AND m.kind <> 'official'
			  AND m.virtual_desktop_pool_config IS NOT NULL
			ORDER BY m.id ASC
			FOR UPDATE`, workspaceID)
		if err != nil {
			return v1.VirtualDesktopInstance{}, false, v1.NewAPIError(v1.ErrUnavailable, nil)
		}
		var candidates []candidate
		enabledHosts := 0
		for rows.Next() {
			var id, name string
			var cfgRaw, statusRaw []byte
			var lastSeen, revokedAt *time.Time
			if err := rows.Scan(&id, &name, &cfgRaw, &statusRaw, &lastSeen, &revokedAt); err != nil {
				rows.Close()
				return v1.VirtualDesktopInstance{}, false, v1.NewAPIError(v1.ErrUnavailable, nil)
			}
			cfg := s.decodePoolConfig(cfgRaw)
			if !cfg.Enabled {
				continue
			}
			enabledHosts++
			st := decodePoolStatus(statusRaw)
			if !s.isOnline(lastSeen, revokedAt) || st == nil || !st.DockerAvailable {
				continue
			}
			candidates = append(candidates, candidate{id: id, name: name, cfg: cfg, lastSeen: *lastSeen})
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return v1.VirtualDesktopInstance{}, false, v1.NewAPIError(v1.ErrUnavailable, nil)
		}
		if len(candidates) == 0 {
			reason := "vdesktop_pool_not_configured"
			if enabledHosts > 0 {
				reason = "vdesktop_pool_hosts_unavailable"
			}
			return v1.VirtualDesktopInstance{}, false, v1.NewAPIError(v1.ErrPrecondition, map[string]any{"reason": reason})
		}

		var available []candidate
		for _, c := range candidates {
			var active int
			if err := tx.QueryRow(ctx, `
				SELECT count(*) FROM virtual_desktop_instances
				WHERE workspace_id = $1 AND machine_id = $2 AND state <> 'removing'`, workspaceID, c.id).Scan(&active); err != nil {
				return v1.VirtualDesktopInstance{}, false, v1.NewAPIError(v1.ErrUnavailable, nil)
			}
			c.active = active
			if active < c.cfg.MaxInstances {
				available = append(available, c)
			}
		}
		if len(available) == 0 {
			return v1.VirtualDesktopInstance{}, false, v1.NewAPIError(v1.ErrConflict, map[string]any{"reason": "vdesktop_pool_capacity_exhausted"})
		}

		sort.Slice(available, func(i, j int) bool {
			// Least-utilized host first (ratio active/max_instances), breaking ties by lower absolute count and freshest heartbeat.
			li := available[i].active * available[j].cfg.MaxInstances
			lj := available[j].active * available[i].cfg.MaxInstances
			if li != lj {
				return li < lj
			}
			if available[i].active != available[j].active {
				return available[i].active < available[j].active
			}
			return available[i].lastSeen.After(available[j].lastSeen)
		})

		chosen = available[0]
	}
	desktopID := uuid.NewString()
	now := s.now().UTC()
	if _, err := tx.Exec(ctx, `
		INSERT INTO virtual_desktop_instances (
			id, workspace_id, machine_id, agent_id, backend, state,
			cpus, memory_mib, shm_size_mib, pids_limit, resolution, image, idle_sleep_minutes,
			leased_at, last_activity_at, created_at, updated_at
		) VALUES (
			$1, $2, $3, $4, 'docker', 'starting',
			$5, $6, $7, $8, $9, $10, $11,
			$12, $12, $12, $12
		)`,
		desktopID, workspaceID, chosen.id, agentID,
		chosen.cfg.CPUsPerDesktop, chosen.cfg.MemoryMiBPerDesktop, chosen.cfg.ShmSizeMiB, chosen.cfg.PidsLimit,
		chosen.cfg.Resolution, chosen.cfg.Image, chosen.cfg.IdleSleepMinutes,
		now); err != nil {
		return v1.VirtualDesktopInstance{}, false, v1.NewAPIError(v1.ErrConflict, map[string]any{"reason": "vdesktop_lease_conflict"})
	}
	if err := tx.Commit(ctx); err != nil {
		return v1.VirtualDesktopInstance{}, false, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	inst, err := s.getInstance(ctx, workspaceID, desktopID)
	return inst, true, err
}

// ExecForBot automatically acquires/wakes the Bot's pool desktop and executes argv inside it.
func (s *Service) ExecForBot(
	ctx context.Context,
	workspaceID, agentID string,
	argv []string,
	workDir string,
	env []string,
	stdinBase64 string,
	timeoutSeconds int,
) (v1.VirtualDesktopCommandResult, v1.VirtualDesktopInstance, error) {
	if len(argv) == 0 {
		return v1.VirtualDesktopCommandResult{}, v1.VirtualDesktopInstance{}, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "argv"})
	}
	if len(argv) > 256 {
		return v1.VirtualDesktopCommandResult{}, v1.VirtualDesktopInstance{}, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "argv"})
	}
	if timeoutSeconds <= 0 {
		timeoutSeconds = 120
	}
	if timeoutSeconds > 300 {
		timeoutSeconds = 300
	}
	inst, err := s.AcquireForBot(ctx, workspaceID, agentID, true)
	if err != nil {
		return v1.VirtualDesktopCommandResult{}, v1.VirtualDesktopInstance{}, err
	}
	spec := specFromInstance(inst)
	res, _, err := s.relay.Dispatch(ctx, workspaceID, inst.MachineID, v1.VirtualDesktopCommand{
		DesktopID:      inst.ID,
		Action:         v1.VirtualDesktopCmdExec,
		Spec:           &spec,
		Argv:           argv,
		WorkDir:        strings.TrimSpace(workDir),
		Env:            env,
		StdinBase64:    stdinBase64,
		TimeoutSeconds: timeoutSeconds,
	}, nil, s.claimTimeout)
	if err != nil {
		return v1.VirtualDesktopCommandResult{}, inst, err
	}
	now := s.now().UTC()
	_, _ = s.pool.Exec(ctx, `
		UPDATE virtual_desktop_instances SET state = 'running', last_activity_at = $3, updated_at = $3
		WHERE id = $1 AND workspace_id = $2 AND state <> 'removing'`, inst.ID, workspaceID, now)
	return res, inst, nil
}

// CopyInForBot acquires/wakes the Bot's pool desktop and writes payload to guestPath.
func (s *Service) CopyInForBot(ctx context.Context, workspaceID, agentID, guestPath string, payload []byte) (int64, v1.VirtualDesktopInstance, error) {
	if strings.TrimSpace(guestPath) == "" || strings.ContainsRune(guestPath, 0) || strings.HasPrefix(strings.TrimSpace(guestPath), "-") {
		return 0, v1.VirtualDesktopInstance{}, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "guest_path"})
	}
	if int64(len(payload)) > MaxCopyPayloadBytes {
		return 0, v1.VirtualDesktopInstance{}, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{
			"field": "body", "reason": "file_too_large", "max_bytes": MaxCopyPayloadBytes,
		})
	}
	inst, err := s.AcquireForBot(ctx, workspaceID, agentID, true)
	if err != nil {
		return 0, v1.VirtualDesktopInstance{}, err
	}
	spec := specFromInstance(inst)
	res, _, err := s.relay.Dispatch(ctx, workspaceID, inst.MachineID, v1.VirtualDesktopCommand{
		DesktopID:      inst.ID,
		Action:         v1.VirtualDesktopCmdCopyIn,
		Spec:           &spec,
		GuestPath:      strings.TrimSpace(guestPath),
		TimeoutSeconds: 120,
	}, payload, s.claimTimeout)
	if err != nil {
		return 0, inst, err
	}
	if !res.OK {
		return 0, inst, v1.NewAPIError(v1.ErrUnavailable, map[string]any{
			"reason": firstNonEmpty(res.ErrorCode, "copy_in_failed"),
			"detail": trimBounded(res.ErrorDetail, 240),
		})
	}
	now := s.now().UTC()
	_, _ = s.pool.Exec(ctx, `
		UPDATE virtual_desktop_instances SET last_activity_at = $3, updated_at = $3
		WHERE id = $1 AND workspace_id = $2 AND state <> 'removing'`, inst.ID, workspaceID, now)
	return res.SizeBytes, inst, nil
}

// CopyOutForBot extracts guestPath from the Bot's active pool desktop.
func (s *Service) CopyOutForBot(ctx context.Context, workspaceID, agentID, guestPath string) ([]byte, v1.VirtualDesktopInstance, error) {
	if strings.TrimSpace(guestPath) == "" || strings.ContainsRune(guestPath, 0) || strings.HasPrefix(strings.TrimSpace(guestPath), "-") {
		return nil, v1.VirtualDesktopInstance{}, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "guest_path"})
	}
	inst, err := s.AcquireForBot(ctx, workspaceID, agentID, true)
	if err != nil {
		return nil, v1.VirtualDesktopInstance{}, err
	}
	spec := specFromInstance(inst)
	res, data, err := s.relay.Dispatch(ctx, workspaceID, inst.MachineID, v1.VirtualDesktopCommand{
		DesktopID:      inst.ID,
		Action:         v1.VirtualDesktopCmdCopyOut,
		Spec:           &spec,
		GuestPath:      strings.TrimSpace(guestPath),
		TimeoutSeconds: 120,
	}, nil, s.claimTimeout)
	if err != nil {
		return nil, inst, err
	}
	if !res.OK {
		return nil, inst, v1.NewAPIError(v1.ErrUnavailable, map[string]any{
			"reason": firstNonEmpty(res.ErrorCode, "copy_out_failed"),
			"detail": trimBounded(res.ErrorDetail, 240),
		})
	}
	now := s.now().UTC()
	_, _ = s.pool.Exec(ctx, `
		UPDATE virtual_desktop_instances SET last_activity_at = $3, updated_at = $3
		WHERE id = $1 AND workspace_id = $2 AND state <> 'removing'`, inst.ID, workspaceID, now)
	return data, inst, nil
}

// StopInstance puts one pooled desktop container to sleep while retaining its lease and home volume.
func (s *Service) StopInstance(ctx context.Context, workspaceID, desktopID, actorKind, actorID string, meta RequestMeta) (v1.VirtualDesktopInstance, error) {
	inst, err := s.getInstance(ctx, workspaceID, desktopID)
	if err != nil {
		return v1.VirtualDesktopInstance{}, err
	}
	if inst.MachineOnline {
		res, _, dispErr := s.relay.Dispatch(ctx, workspaceID, inst.MachineID, v1.VirtualDesktopCommand{
			DesktopID:      inst.ID,
			Action:         v1.VirtualDesktopCmdStop,
			TimeoutSeconds: 30,
		}, nil, s.claimTimeout)
		if dispErr != nil {
			return inst, dispErr
		}
		if !res.OK {
			return inst, v1.NewAPIError(v1.ErrUnavailable, map[string]any{
				"reason": firstNonEmpty(res.ErrorCode, "stop_failed"),
				"detail": trimBounded(res.ErrorDetail, 240),
			})
		}
	}
	now := s.now().UTC()
	_, _ = s.pool.Exec(ctx, `
		UPDATE virtual_desktop_instances
		SET state = 'sleeping', error_reason = '', error_detail = '', updated_at = $3
		WHERE id = $1 AND workspace_id = $2`, inst.ID, workspaceID, now)
	_ = audit.Write(ctx, s.pool, audit.Entry{
		WorkspaceID: workspaceID, ActorKind: actorKind, ActorID: actorID,
		Action: "vdesktop.instance.stop", TargetKind: "virtual_desktop", TargetID: inst.ID,
		RequestID: meta.RequestID, TraceID: meta.TraceID,
		Details: map[string]any{"machine_id": inst.MachineID, "agent_id": inst.AgentID},
	})
	return s.getInstance(ctx, workspaceID, inst.ID)
}

// ResetInstance stops one pooled desktop and wipes its persistent home volume while preserving the lease.
func (s *Service) ResetInstance(ctx context.Context, workspaceID, desktopID, actorKind, actorID string, meta RequestMeta) (v1.VirtualDesktopInstance, error) {
	inst, err := s.getInstance(ctx, workspaceID, desktopID)
	if err != nil {
		return v1.VirtualDesktopInstance{}, err
	}
	if !inst.MachineOnline {
		return inst, v1.NewAPIError(v1.ErrPrecondition, map[string]any{"reason": "machine_offline", "machine_id": inst.MachineID})
	}
	res, _, dispErr := s.relay.Dispatch(ctx, workspaceID, inst.MachineID, v1.VirtualDesktopCommand{
		DesktopID:      inst.ID,
		Action:         v1.VirtualDesktopCmdReset,
		TimeoutSeconds: 45,
	}, nil, s.claimTimeout)
	if dispErr != nil {
		return inst, dispErr
	}
	if !res.OK {
		return inst, v1.NewAPIError(v1.ErrUnavailable, map[string]any{
			"reason": firstNonEmpty(res.ErrorCode, "reset_failed"),
			"detail": trimBounded(res.ErrorDetail, 240),
		})
	}
	now := s.now().UTC()
	_, _ = s.pool.Exec(ctx, `
		UPDATE virtual_desktop_instances
		SET state = 'sleeping', error_reason = '', error_detail = '', last_activity_at = $3, updated_at = $3
		WHERE id = $1 AND workspace_id = $2`, inst.ID, workspaceID, now)
	_ = audit.Write(ctx, s.pool, audit.Entry{
		WorkspaceID: workspaceID, ActorKind: actorKind, ActorID: actorID,
		Action: "vdesktop.instance.reset", TargetKind: "virtual_desktop", TargetID: inst.ID,
		RequestID: meta.RequestID, TraceID: meta.TraceID,
		Details: map[string]any{"machine_id": inst.MachineID, "agent_id": inst.AgentID},
	})
	return s.getInstance(ctx, workspaceID, inst.ID)
}

// UpgradeInstance switches one pooled desktop to a target OCI image (or re-pulls the same tag
// when forcePull is set) while preserving its lease and persistent /home/podgents volume.
func (s *Service) UpgradeInstance(
	ctx context.Context,
	workspaceID, desktopID, actorKind, actorID, image string,
	forcePull bool,
	meta RequestMeta,
) (v1.VirtualDesktopInstance, error) {
	inst, err := s.getInstance(ctx, workspaceID, desktopID)
	if err != nil {
		return v1.VirtualDesktopInstance{}, err
	}
	if inst.State == v1.VirtualDesktopStateRemoving {
		return inst, v1.NewAPIError(v1.ErrConflict, map[string]any{"reason": "vdesktop_removing"})
	}
	targetImage := strings.TrimSpace(image)
	if targetImage == "" {
		var cfgRaw []byte
		if qErr := s.pool.QueryRow(ctx, `
			SELECT virtual_desktop_pool_config
			FROM machines
			WHERE workspace_id = $1 AND id = $2`, workspaceID, inst.MachineID).Scan(&cfgRaw); qErr == nil {
			targetImage = s.decodePoolConfig(cfgRaw).Image
		} else {
			targetImage = s.effectiveDefaultImage()
		}
	}
	validImage, err := v1.ValidateVirtualDesktopImage(targetImage)
	if err != nil {
		return inst, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{
			"field":  "image",
			"detail": err.Error(),
		})
	}
	previousImage := inst.Image
	applyLive := inst.State == v1.VirtualDesktopStateRunning || forcePull
	if applyLive {
		if !inst.MachineOnline {
			return inst, v1.NewAPIError(v1.ErrPrecondition, map[string]any{"reason": "machine_offline", "machine_id": inst.MachineID})
		}
		spec := specFromInstance(inst)
		spec.Image = validImage
		spec.ForcePull = forcePull
		res, _, dispErr := s.relay.Dispatch(ctx, workspaceID, inst.MachineID, v1.VirtualDesktopCommand{
			DesktopID:      inst.ID,
			Action:         v1.VirtualDesktopCmdEnsureStarted,
			Spec:           &spec,
			TimeoutSeconds: 600,
		}, nil, s.claimTimeout)
		if dispErr != nil {
			return inst, dispErr
		}
		if !res.OK {
			return inst, v1.NewAPIError(v1.ErrUnavailable, map[string]any{
				"reason": firstNonEmpty(res.ErrorCode, "upgrade_failed"),
				"detail": trimBounded(res.ErrorDetail, 240),
			})
		}
		now := s.now().UTC()
		_, _ = s.pool.Exec(ctx, `
			UPDATE virtual_desktop_instances
			SET image = $3, state = 'running', error_reason = '', error_detail = '', last_activity_at = $4, updated_at = $4
			WHERE id = $1 AND workspace_id = $2 AND state <> 'removing'`, inst.ID, workspaceID, validImage, now)
	} else {
		now := s.now().UTC()
		_, _ = s.pool.Exec(ctx, `
			UPDATE virtual_desktop_instances
			SET image = $3, updated_at = $4
			WHERE id = $1 AND workspace_id = $2 AND state <> 'removing'`, inst.ID, workspaceID, validImage, now)
	}
	_ = audit.Write(ctx, s.pool, audit.Entry{
		WorkspaceID: workspaceID, ActorKind: actorKind, ActorID: actorID,
		Action: "vdesktop.instance.upgrade", TargetKind: "virtual_desktop", TargetID: inst.ID,
		RequestID: meta.RequestID, TraceID: meta.TraceID,
		Details: map[string]any{
			"machine_id":     inst.MachineID,
			"agent_id":       inst.AgentID,
			"previous_image": previousImage,
			"image":          validImage,
			"force_pull":     forcePull,
		},
	})
	return s.getInstance(ctx, workspaceID, inst.ID)
}

// ReleaseInstance marks a pooled desktop removing, triggers best-effort container+volume cleanup on
// the host Daemon (falling back to heartbeat ActiveInstanceIDs reconciliation when offline), and
// deletes the row so capacity returns to the workspace pool immediately.
func (s *Service) ReleaseInstance(ctx context.Context, workspaceID, desktopID, actorKind, actorID, reason string, meta RequestMeta) error {
	inst, err := s.getInstance(ctx, workspaceID, desktopID)
	if err != nil {
		return err
	}
	_, _ = s.pool.Exec(ctx, `
		UPDATE virtual_desktop_instances SET state = 'removing', updated_at = $3
		WHERE id = $1 AND workspace_id = $2`, inst.ID, workspaceID, s.now().UTC())
	return s.finalizeInstanceRemoval(ctx, inst, actorKind, actorID, reason, meta)
}

func (s *Service) finalizeInstanceRemoval(ctx context.Context, inst v1.VirtualDesktopInstance, actorKind, actorID, reason string, meta RequestMeta) error {
	if inst.MachineOnline {
		rmCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
		_, _, rmErr := s.relay.Dispatch(rmCtx, inst.WorkspaceID, inst.MachineID, v1.VirtualDesktopCommand{
			DesktopID:      inst.ID,
			Action:         v1.VirtualDesktopCmdRemove,
			TimeoutSeconds: 20,
		}, nil, 5*time.Second)
		cancel()
		if rmErr != nil {
			s.logger.Warn("vdesktop_pool_remove_deferred", "desktop_id", inst.ID, "machine_id", inst.MachineID, "error", rmErr.Error())
		}
	}

	if _, err := s.pool.Exec(ctx, `
		DELETE FROM virtual_desktop_instances WHERE id = $1 AND workspace_id = $2`, inst.ID, inst.WorkspaceID); err != nil {
		return v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	_ = audit.Write(ctx, s.pool, audit.Entry{
		WorkspaceID: inst.WorkspaceID, ActorKind: actorKind, ActorID: actorID,
		Action: "vdesktop.instance.release", TargetKind: "virtual_desktop", TargetID: inst.ID,
		RequestID: meta.RequestID, TraceID: meta.TraceID,
		Details: map[string]any{"machine_id": inst.MachineID, "agent_id": inst.AgentID, "reason": reason},
	})
	return nil
}

// claimIdleForRemoval re-validates idle eligibility under a row lock and atomically transitions the
// instance to 'removing' so concurrent wakeups or active runs/takeovers cannot be evicted mid-flight.
func (s *Service) claimIdleForRemoval(ctx context.Context, workspaceID, desktopID string) (v1.VirtualDesktopInstance, bool, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return v1.VirtualDesktopInstance{}, false, err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	now := s.now().UTC()
	var lockedID string
	err = tx.QueryRow(ctx, `
		SELECT i.id::text
		FROM virtual_desktop_instances i
		WHERE i.workspace_id = $1
		  AND i.id = $2
		  AND i.idle_sleep_minutes > 0
		  AND i.state IN ('running', 'sleeping', 'error')
		  AND i.last_activity_at + (i.idle_sleep_minutes * interval '1 minute') <= $3
		  AND (i.agent_id IS NULL OR NOT EXISTS (
		      SELECT 1 FROM runs r
		      WHERE r.workspace_id = i.workspace_id
		        AND r.agent_id = i.agent_id
		        AND r.state IN ('queued', 'leased', 'running', 'waiting')
		  ))
		  AND (i.agent_id IS NULL OR NOT EXISTS (
		      SELECT 1 FROM agent_bot_takeovers t
		      WHERE t.workspace_id = i.workspace_id
		        AND t.agent_id = i.agent_id
		        AND t.status IN ('pending', 'in_control')
		        AND t.expires_at > $3
		  ))
		FOR UPDATE OF i`, workspaceID, desktopID, now).Scan(&lockedID)
	if errors.Is(err, pgx.ErrNoRows) {
		return v1.VirtualDesktopInstance{}, false, nil
	}
	if err != nil {
		return v1.VirtualDesktopInstance{}, false, err
	}
	if _, err := tx.Exec(ctx, `
		UPDATE virtual_desktop_instances SET state = 'removing', updated_at = $3
		WHERE workspace_id = $1 AND id = $2`, workspaceID, lockedID, now); err != nil {
		return v1.VirtualDesktopInstance{}, false, err
	}
	row := tx.QueryRow(ctx, `
		SELECT i.id::text, i.workspace_id::text, i.machine_id::text, coalesce(m.name, ''), m.last_seen_at, m.revoked_at,
		       coalesce(i.agent_id::text, ''), coalesce(a.name, ''),
		       i.backend, i.state, i.cpus, i.memory_mib, i.shm_size_mib, i.pids_limit,
		       i.resolution, i.image, i.idle_sleep_minutes, i.error_reason, i.error_detail,
		       i.leased_at, i.last_activity_at, i.created_at, i.updated_at
		FROM virtual_desktop_instances i
		LEFT JOIN machines m ON m.workspace_id = i.workspace_id AND m.id = i.machine_id
		LEFT JOIN agents a ON a.workspace_id = i.workspace_id AND a.id = i.agent_id
		WHERE i.workspace_id = $1 AND i.id = $2`, workspaceID, lockedID)
	inst, err := s.scanInstance(row)
	if err != nil {
		return v1.VirtualDesktopInstance{}, false, err
	}
	if err := tx.Commit(ctx); err != nil {
		return v1.VirtualDesktopInstance{}, false, err
	}
	return inst, true, nil
}

// ReapIdle releases pooled desktop instances past idle_sleep_minutes that have no active run,
// no open human takeover, and no connected stage viewer.
func (s *Service) ReapIdle(ctx context.Context) int {
	s.relay.SweepExpired()
	if s.pool == nil {
		return 0
	}
	now := s.now().UTC()
	rows, err := s.pool.Query(ctx, `
		SELECT i.id::text, i.workspace_id::text, coalesce(i.agent_id::text, '')
		FROM virtual_desktop_instances i
		WHERE i.idle_sleep_minutes > 0
		  AND i.state IN ('running', 'sleeping', 'error')
		  AND i.last_activity_at + (i.idle_sleep_minutes * interval '1 minute') <= $1
		  AND (i.agent_id IS NULL OR NOT EXISTS (
		      SELECT 1 FROM runs r
		      WHERE r.workspace_id = i.workspace_id
		        AND r.agent_id = i.agent_id
		        AND r.state IN ('queued', 'leased', 'running', 'waiting')
		  ))
		  AND (i.agent_id IS NULL OR NOT EXISTS (
		      SELECT 1 FROM agent_bot_takeovers t
		      WHERE t.workspace_id = i.workspace_id
		        AND t.agent_id = i.agent_id
		        AND t.status IN ('pending', 'in_control')
		        AND t.expires_at > $1
		  ))
		LIMIT 32`, now)
	if err != nil {
		s.logger.Debug("vdesktop_pool_reap_query_failed", "error", err.Error())
		return 0
	}
	type candidate struct{ id, ws, agentID string }
	var due []candidate
	for rows.Next() {
		var c candidate
		if rows.Scan(&c.id, &c.ws, &c.agentID) == nil {
			due = append(due, c)
		}
	}
	rows.Close()

	reaped := 0
	for _, c := range due {
		if ctx.Err() != nil {
			break
		}
		sessionName := v1.VirtualDesktopInstanceStageSession(c.id)
		if s.hasActiveViewers != nil && c.agentID != "" && s.hasActiveViewers(c.ws, c.agentID, sessionName) {
			touchNow := s.now().UTC()
			_, _ = s.pool.Exec(ctx, `
				UPDATE virtual_desktop_instances SET last_activity_at = $3, updated_at = $3
				WHERE id = $1 AND workspace_id = $2`, c.id, c.ws, touchNow)
			continue
		}
		inst, claimed, err := s.claimIdleForRemoval(ctx, c.ws, c.id)
		if err != nil || !claimed {
			continue
		}
		if err := s.finalizeInstanceRemoval(ctx, inst, "system", "vdesktop-reaper", "idle_expired", RequestMeta{}); err == nil {
			reaped++
		}
	}
	return reaped
}

// StartReaper periodically sweeps expired relay commands and idle pooled desktop leases.
func (s *Service) StartReaper(ctx context.Context, interval time.Duration) {
	if interval <= 0 {
		interval = 30 * time.Second
	}
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			s.ReapIdle(ctx)
		}
	}
}

func (s *Service) recordInstanceError(ctx context.Context, workspaceID, desktopID, code, detail string) {
	_, _ = s.pool.Exec(ctx, `
		UPDATE virtual_desktop_instances
		SET state = 'error', error_reason = $3, error_detail = $4, updated_at = $5
		WHERE id = $1 AND workspace_id = $2 AND state <> 'removing'`,
		desktopID, workspaceID, trimBounded(code, 64), trimBounded(detail, 240), s.now().UTC())
}

func (s *Service) getInstance(ctx context.Context, workspaceID, desktopID string) (v1.VirtualDesktopInstance, error) {
	if _, err := uuid.Parse(desktopID); err != nil {
		return v1.VirtualDesktopInstance{}, v1.NewAPIError(v1.ErrNotFound, map[string]any{"resource": "virtual_desktop"})
	}
	row := s.pool.QueryRow(ctx, `
		SELECT i.id::text, i.workspace_id::text, i.machine_id::text, coalesce(m.name, ''), m.last_seen_at, m.revoked_at,
		       coalesce(i.agent_id::text, ''), coalesce(a.name, ''),
		       i.backend, i.state, i.cpus, i.memory_mib, i.shm_size_mib, i.pids_limit,
		       i.resolution, i.image, i.idle_sleep_minutes, i.error_reason, i.error_detail,
		       i.leased_at, i.last_activity_at, i.created_at, i.updated_at
		FROM virtual_desktop_instances i
		LEFT JOIN machines m ON m.workspace_id = i.workspace_id AND m.id = i.machine_id
		LEFT JOIN agents a ON a.workspace_id = i.workspace_id AND a.id = i.agent_id
		WHERE i.workspace_id = $1 AND i.id = $2`, workspaceID, desktopID)
	inst, err := s.scanInstance(row)
	if errors.Is(err, pgx.ErrNoRows) {
		return v1.VirtualDesktopInstance{}, v1.NewAPIError(v1.ErrNotFound, map[string]any{"resource": "virtual_desktop"})
	}
	if err != nil {
		return v1.VirtualDesktopInstance{}, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	return inst, nil
}

func (s *Service) listInstances(ctx context.Context, workspaceID, machineID string) ([]v1.VirtualDesktopInstance, error) {
	query := `
		SELECT i.id::text, i.workspace_id::text, i.machine_id::text, coalesce(m.name, ''), m.last_seen_at, m.revoked_at,
		       coalesce(i.agent_id::text, ''), coalesce(a.name, ''),
		       i.backend, i.state, i.cpus, i.memory_mib, i.shm_size_mib, i.pids_limit,
		       i.resolution, i.image, i.idle_sleep_minutes, i.error_reason, i.error_detail,
		       i.leased_at, i.last_activity_at, i.created_at, i.updated_at
		FROM virtual_desktop_instances i
		LEFT JOIN machines m ON m.workspace_id = i.workspace_id AND m.id = i.machine_id
		LEFT JOIN agents a ON a.workspace_id = i.workspace_id AND a.id = i.agent_id
		WHERE i.workspace_id = $1 AND i.state <> 'removing'`
	args := []any{workspaceID}
	if machineID != "" {
		query += ` AND i.machine_id = $2`
		args = append(args, machineID)
	}
	query += ` ORDER BY i.last_activity_at DESC, i.created_at DESC`

	rows, err := s.pool.Query(ctx, query, args...)
	if err != nil {
		return nil, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	defer rows.Close()
	out := []v1.VirtualDesktopInstance{}
	for rows.Next() {
		inst, err := s.scanInstance(rows)
		if err != nil {
			return nil, v1.NewAPIError(v1.ErrUnavailable, nil)
		}
		out = append(out, inst)
	}
	if err := rows.Err(); err != nil {
		return nil, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	return out, nil
}

type rowScanner interface {
	Scan(dest ...any) error
}

func (s *Service) scanInstance(row rowScanner) (v1.VirtualDesktopInstance, error) {
	var inst v1.VirtualDesktopInstance
	var lastSeen, revokedAt *time.Time
	if err := row.Scan(
		&inst.ID, &inst.WorkspaceID, &inst.MachineID, &inst.MachineName, &lastSeen, &revokedAt,
		&inst.AgentID, &inst.AgentName,
		&inst.Backend, &inst.State, &inst.CPUs, &inst.MemoryMiB, &inst.ShmSizeMiB, &inst.PidsLimit,
		&inst.Resolution, &inst.Image, &inst.IdleSleepMinutes, &inst.ErrorReason, &inst.ErrorDetail,
		&inst.LeasedAt, &inst.LastActivityAt, &inst.CreatedAt, &inst.UpdatedAt,
	); err != nil {
		return v1.VirtualDesktopInstance{}, err
	}
	inst.MachineOnline = s.isOnline(lastSeen, revokedAt)
	inst.StageSession = v1.VirtualDesktopInstanceStageSession(inst.ID)
	inst.LastActivityAt = inst.LastActivityAt.UTC()
	inst.CreatedAt = inst.CreatedAt.UTC()
	inst.UpdatedAt = inst.UpdatedAt.UTC()
	if inst.LeasedAt != nil {
		t := inst.LeasedAt.UTC()
		inst.LeasedAt = &t
	}
	return inst, nil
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

// MachinePoolCounts maps machine_id -> (active, running) pooled virtual desktop counts for a workspace.
func MachinePoolCounts(ctx context.Context, pool *pgxpool.Pool, workspaceID string) map[string][2]int {
	if pool == nil {
		return nil
	}
	rows, err := pool.Query(ctx, `
		SELECT machine_id::text,
		       count(*) FILTER (WHERE state <> 'removing'),
		       count(*) FILTER (WHERE state = 'running')
		FROM virtual_desktop_instances
		WHERE workspace_id = $1
		GROUP BY machine_id`, workspaceID)
	if err != nil {
		return nil
	}
	defer rows.Close()
	out := map[string][2]int{}
	for rows.Next() {
		var id string
		var active, running int
		if rows.Scan(&id, &active, &running) == nil {
			out[id] = [2]int{active, running}
		}
	}
	return out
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
