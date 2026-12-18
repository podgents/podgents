package machine

import (
	"context"
	"encoding/json"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/server/internal/audit"
	"github.com/podgents/podgents/server/internal/sqlkit"
)

func (s *Service) Collector(ctx context.Context, workspaceID, machineID string) (v1.MachineCollector, error) {
	if _, err := uuid.Parse(machineID); err != nil {
		return v1.MachineCollector{}, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "machine_id"})
	}
	var raw, status []byte
	var rev int64
	var seen *time.Time
	err := s.pool.QueryRow(ctx, `SELECT collector_config, collector_revision, collector_status, collector_seen_at FROM machines
 WHERE workspace_id=$1 AND id=$2 AND kind IN ('user','desktop') AND revoked_at IS NULL`, workspaceID, machineID).Scan(&raw, &rev, &status, &seen)
	if sqlkit.IsNotFound(err) {
		return v1.MachineCollector{}, v1.NewAPIError(v1.ErrNotFound, nil)
	}
	if err != nil {
		return v1.MachineCollector{}, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	out := v1.MachineCollector{CollectorConfig: v1.CollectorConfig{CollectorSettings: v1.CollectorSettings{Enabled: true, Engine: "categraf", IntervalSeconds: 15}, Revision: rev}}
	if raw != nil {
		if json.Unmarshal(raw, &out.CollectorSettings) != nil {
			return out, v1.NewAPIError(v1.ErrInternal, nil)
		}
		out.CollectorSettings.Engine = "categraf"
	}
	if status != nil && json.Unmarshal(status, &out.Observed) != nil {
		return out, v1.NewAPIError(v1.ErrInternal, nil)
	}
	out.Connected = seen != nil && s.now().Sub(*seen) <= 2*time.Minute
	return out, nil
}

func (s *Service) SaveCollector(ctx context.Context, workspaceID, machineID, actorKind, actorID string, cfg v1.CollectorConfig, meta RequestMeta) (v1.CollectorConfig, error) {
	if _, err := uuid.Parse(machineID); err != nil {
		return cfg, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "machine_id"})
	}
	if cfg.Engine == "" {
		cfg.Engine = "categraf"
	}
	if !cfg.Valid() || cfg.Revision < 0 {
		return cfg, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "collector_config"})
	}
	saved, err := sqlkit.WithTxValue(ctx, s.pool, func(tx pgx.Tx) (v1.CollectorConfig, error) {
		current, err := sqlkit.QueryScalar[int64](ctx, tx,
			`SELECT collector_revision FROM machines WHERE workspace_id=$1 AND id=$2 AND kind IN ('user','desktop') AND revoked_at IS NULL FOR UPDATE`,
			workspaceID, machineID)
		if sqlkit.IsNotFound(err) {
			return cfg, v1.NewAPIError(v1.ErrNotFound, nil)
		}
		if err != nil {
			return cfg, v1.NewAPIError(v1.ErrUnavailable, nil)
		}
		if current != cfg.Revision {
			return cfg, v1.NewAPIError(v1.ErrConflict, map[string]any{"reason": "collector_revision_changed", "revision": current})
		}
		next := cfg
		next.Revision++
		data, _ := json.Marshal(next.CollectorSettings)
		if _, err = tx.Exec(ctx, `UPDATE machines SET collector_config=$3,collector_revision=$4 WHERE workspace_id=$1 AND id=$2`, workspaceID, machineID, data, next.Revision); err != nil {
			return cfg, v1.NewAPIError(v1.ErrInternal, nil)
		}
		if err = audit.Write(ctx, tx, audit.Entry{
			WorkspaceID: workspaceID, ActorKind: actorKind, ActorID: actorID,
			Action: "machine.collector.save", TargetKind: "machine", TargetID: machineID,
			RequestID: meta.RequestID, TraceID: meta.TraceID,
			Details: map[string]any{"revision": next.Revision, "enabled": next.Enabled, "engine": next.Engine, "interval_seconds": next.IntervalSeconds},
		}); err != nil {
			return cfg, v1.NewAPIError(v1.ErrInternal, nil)
		}
		return next, nil
	})
	if err != nil {
		return cfg, wrapAPIError(err, v1.ErrUnavailable)
	}
	return saved, nil
}

func collectorHeartbeat(ctx context.Context, tx pgx.Tx, workspaceID, machineID string, status *v1.CollectorStatus, now time.Time) (*v1.CollectorConfig, error) {
	if status == nil {
		return nil, nil
	}
	if status.Revision < 0 || (status.State != "idle" && status.State != "applied" && status.State != "rejected") {
		return nil, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "collector_status"})
	}
	data, _ := json.Marshal(status)
	var raw []byte
	var rev int64
	err := tx.QueryRow(ctx, `UPDATE machines SET collector_status=$3,collector_seen_at=$4
 WHERE workspace_id=$1 AND id=$2 AND kind IN ('user','desktop') AND revoked_at IS NULL
 RETURNING collector_config,collector_revision`, workspaceID, machineID, data, now).Scan(&raw, &rev)
	if sqlkit.IsNotFound(err) {
		return nil, nil
	}
	if err != nil {
		return nil, v1.NewAPIError(v1.ErrInternal, nil)
	}
	if raw == nil {
		return nil, nil
	}
	cfg := v1.CollectorConfig{Revision: rev}
	if json.Unmarshal(raw, &cfg.CollectorSettings) != nil {
		return nil, v1.NewAPIError(v1.ErrInternal, nil)
	}
	cfg.Engine = "categraf"
	return &cfg, nil
}
