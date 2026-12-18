package vdesktoppool

import (
	"context"
	"encoding/json"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/server/internal/sqlkit"
)

// ListWorkspacePool returns aggregated pool capacity across the workspace and optional machine-filtered instances.
func (s *Service) ListWorkspacePool(ctx context.Context, workspaceID, machineID string) (v1.WorkspaceVirtualDesktopPoolOverview, error) {
	if machineID != "" {
		if _, err := uuid.Parse(machineID); err != nil {
			return v1.WorkspaceVirtualDesktopPoolOverview{}, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "machine_id"})
		}
	}
	overview := v1.WorkspaceVirtualDesktopPoolOverview{Instances: []v1.VirtualDesktopInstance{}}
	type poolHost struct {
		id                  string
		cfgRaw, statusRaw   []byte
		lastSeen, revokedAt *time.Time
	}
	hosts, err := sqlkit.QueryAll(ctx, s.pool, `
		SELECT id::text, virtual_desktop_pool_config, virtual_desktop_pool_status, last_seen_at, revoked_at
		FROM machines
		WHERE workspace_id = $1 AND revoked_at IS NULL AND kind <> 'official'`,
		func(sc sqlkit.Scanner) (poolHost, error) {
			var h poolHost
			return h, sc.Scan(&h.id, &h.cfgRaw, &h.statusRaw, &h.lastSeen, &h.revokedAt)
		}, workspaceID)
	if err != nil {
		return overview, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	for _, h := range hosts {
		if machineID != "" && h.id != machineID {
			continue
		}
		cfg := s.decodePoolConfig(h.cfgRaw)
		if !cfg.Enabled {
			continue
		}
		overview.EnabledMachines++
		st := decodePoolStatus(h.statusRaw)
		if s.isOnline(h.lastSeen, h.revokedAt) && st != nil && st.DockerAvailable {
			overview.ReadyMachines++
			overview.TotalCapacity += cfg.MaxInstances
		}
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

// BotSummary computes effective local/remote virtual desktop availability for a Bot.
func (s *Service) BotSummary(ctx context.Context, workspaceID, agentID string) (v1.BotVirtualDesktopSummary, error) {
	var runtimeKind, machineID, source, pinnedMachineID, pinnedMachineName string
	var botEnabled bool
	var localVDRaw []byte
	err := s.pool.QueryRow(ctx, `
		SELECT a.runtime_kind, coalesce(a.machine_id::text, ''), coalesce(b.enabled, false),
		       coalesce(b.desktop_source, 'auto'), coalesce(b.desktop_machine_id::text, ''),
		       coalesce(pm.name, ''), lm.virtual_desktop_status
		FROM agents a
		LEFT JOIN agent_bots b ON b.workspace_id = a.workspace_id AND b.agent_id = a.id
		LEFT JOIN machines pm ON pm.workspace_id = a.workspace_id AND pm.id = b.desktop_machine_id
		LEFT JOIN machines lm ON lm.workspace_id = a.workspace_id AND lm.id = a.machine_id AND lm.revoked_at IS NULL
		WHERE a.workspace_id = $1 AND a.id = $2 AND a.deleted_at IS NULL`, workspaceID, agentID).
		Scan(&runtimeKind, &machineID, &botEnabled, &source, &pinnedMachineID, &pinnedMachineName, &localVDRaw)
	if sqlkit.IsNotFound(err) {
		return v1.BotVirtualDesktopSummary{}, v1.NewAPIError(v1.ErrNotFound, map[string]any{"resource": "agent"})
	}
	if err != nil {
		return v1.BotVirtualDesktopSummary{}, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	if !v1.IsValidDesktopSource(source) {
		source = v1.DesktopSourceAuto
	}
	out := v1.BotVirtualDesktopSummary{
		Mode:              v1.VirtualDesktopModeNone,
		Source:            source,
		PinnedMachineID:   pinnedMachineID,
		PinnedMachineName: pinnedMachineName,
	}
	if !botEnabled {
		return out, nil
	}

	localEnabled := false
	if runtimeKind != "official" && machineID != "" && len(localVDRaw) > 0 {
		var vd v1.VirtualDesktopStatus
		if json.Unmarshal(localVDRaw, &vd) == nil && vd.Enabled {
			localEnabled = true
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

// MachinePoolCounts maps machine_id -> (active, running) pooled virtual desktop counts for a workspace.
func MachinePoolCounts(ctx context.Context, pool *pgxpool.Pool, workspaceID string) map[string][2]int {
	if pool == nil {
		return nil
	}
	out, err := sqlkit.QueryMap(ctx, pool, `
		SELECT machine_id::text,
		       count(*) FILTER (WHERE state <> 'removing'),
		       count(*) FILTER (WHERE state = 'running')
		FROM virtual_desktop_instances
		WHERE workspace_id = $1
		GROUP BY machine_id`,
		func(sc sqlkit.Scanner) (string, [2]int, error) {
			var id string
			var active, running int
			err := sc.Scan(&id, &active, &running)
			return id, [2]int{active, running}, err
		}, workspaceID)
	if err != nil {
		return nil
	}
	return out
}
