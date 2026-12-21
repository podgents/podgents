package app

import (
	"context"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/podgents/podgents/server/internal/audit"
	"github.com/podgents/podgents/server/internal/machine"
	"github.com/podgents/podgents/server/internal/sqlkit"
)

func (s *Service) machineStates(ctx context.Context, workspaceID string) (map[string]machine.Machine, error) {
	if s.machines == nil {
		return nil, nil
	}
	items, err := s.machines.List(ctx, workspaceID)
	if err != nil {
		return nil, err
	}
	out := make(map[string]machine.Machine, len(items))
	for _, item := range items {
		out[item.ID] = item
	}
	return out, nil
}

func applyMachineStates(machines []BuildTargetMachine, states map[string]machine.Machine) {
	for i := range machines {
		item, ok := states[machines[i].MachineID]
		if !ok {
			continue
		}
		machines[i].DaemonState = item.DaemonState
		if len(item.Registrations) > 0 {
			machines[i].Revoked = item.Registrations[0].State == "revoked"
		}
	}
}

func (s *Service) buildTargetRows(ctx context.Context, q sqlkit.Querier, workspaceID string) ([]BuildTargetMachine, error) {
	out, err := sqlkit.QueryAll(ctx, q, `
		SELECT m.id::text, m.name, m.os, m.arch, m.revoked_at IS NOT NULL, w.assigned_at
		FROM workspace_build_machines w
		JOIN machines m ON m.id = w.machine_id
		WHERE w.workspace_id = $1 AND m.kind IN ('user', 'desktop')
		ORDER BY w.position`, func(row sqlkit.Scanner) (BuildTargetMachine, error) {
		var item BuildTargetMachine
		err := row.Scan(&item.MachineID, &item.MachineName, &item.OS, &item.Arch, &item.Revoked, &item.assignedAt)
		return item, err
	}, workspaceID)
	if err != nil {
		return nil, errUnavailable("")
	}
	return out, nil
}

func (s *Service) buildTargetMachines(ctx context.Context, q sqlkit.Querier, workspaceID string) ([]BuildTargetMachine, error) {
	out, err := s.buildTargetRows(ctx, q, workspaceID)
	if err != nil {
		return nil, err
	}
	states, err := s.machineStates(ctx, workspaceID)
	if err != nil {
		return nil, err
	}
	applyMachineStates(out, states)
	return out, nil
}

// resolveBuildMachine picks the machine for a newly queued build according to workspace strategy.
func (s *Service) resolveBuildMachine(ctx context.Context, workspaceID string) (string, string, error) {
	states, err := s.machineStates(ctx, workspaceID)
	if err != nil {
		return "", "", err
	}
	type pick struct {
		machineID string
		waiting   string
	}
	res, err := runTxValue(ctx, s, func(tx pgx.Tx) (pick, error) {
		strategy, err := sqlkit.QueryScalar[string](ctx, tx,
			`SELECT strategy FROM workspace_build_targets WHERE workspace_id = $1 FOR UPDATE`, workspaceID)
		if sqlkit.IsNotFound(err) {
			return pick{}, errInvalid("build_target", "build_target_not_configured")
		}
		if err != nil {
			return pick{}, errUnavailable("")
		}
		machines, err := s.buildTargetRows(ctx, tx, workspaceID)
		if err != nil {
			return pick{}, err
		}
		applyMachineStates(machines, states)
		if len(machines) == 0 {
			return pick{}, errInvalid("build_target", "build_target_not_configured")
		}
		active, online, preferredID := 0, 0, ""
		for _, item := range machines {
			if item.Revoked {
				continue
			}
			active++
			if item.DaemonState != "online" {
				continue
			}
			online++
			if preferredID == "" {
				preferredID = item.MachineID
			}
		}
		if active == 0 {
			return pick{}, errInvalid("build_target", "machine_revoked")
		}
		if online == 0 {
			return pick{waiting: "machine_offline"}, nil
		}
		switch strategy {
		case BuildStrategyPreferred:
			return pick{machineID: preferredID}, nil
		case BuildStrategyRoundRobin:
			rotatingID := ""
			var rotatingAt *time.Time
			for i := range machines {
				item := &machines[i]
				if item.Revoked || item.DaemonState != "online" {
					continue
				}
				if rotatingID == "" || assignedLongerAgo(item.assignedAt, rotatingAt) {
					rotatingID, rotatingAt = item.MachineID, item.assignedAt
				}
			}
			if rotatingID == "" {
				return pick{waiting: "machine_offline"}, nil
			}
			if _, err := tx.Exec(ctx, `
				UPDATE workspace_build_machines SET assigned_at = $3
				WHERE workspace_id = $1 AND machine_id = $2`, workspaceID, rotatingID, s.now()); err != nil {
				return pick{}, errUnavailable("")
			}
			return pick{machineID: rotatingID}, nil
		default:
			return pick{}, nil
		}
	})
	if err != nil {
		return "", "", err
	}
	return res.machineID, res.waiting, nil
}

// SetBuildTarget replaces the workspace build target; an empty machine list clears it.
func (s *Service) SetBuildTarget(ctx context.Context, workspaceID, actorID string, in SetBuildTargetInput, meta RequestMeta) (BuildTarget, error) {
	strategy, err := normalizeBuildStrategy(in.Strategy)
	if err != nil {
		return BuildTarget{}, err
	}
	rawIDs := sqlkit.UniqueNonEmpty(in.MachineIDs)
	ids := make([]string, 0, len(rawIDs))
	for _, id := range rawIDs {
		parsed, err := uuid.Parse(id)
		if err != nil {
			return BuildTarget{}, errInvalid("machine_id", "invalid_uuid")
		}
		ids = append(ids, parsed.String())
	}
	ids = sqlkit.UniqueNonEmpty(ids)
	if err := s.runTx(ctx, func(tx pgx.Tx) error {
		if len(ids) > 0 {
			found, err := sqlkit.QueryMap(ctx, tx, `
				SELECT id::text, revoked_at IS NOT NULL FROM machines
				WHERE workspace_id = $1 AND kind IN ('user', 'desktop') AND id = ANY($2::uuid[])`,
				func(row sqlkit.Scanner) (string, bool, error) {
					var id string
					var revoked bool
					err := row.Scan(&id, &revoked)
					return id, revoked, err
				}, workspaceID, ids)
			if err != nil {
				return errUnavailable("")
			}
			for _, id := range ids {
				revoked, ok := found[id]
				if !ok {
					return errInvalid("machine_id", "machine_not_found")
				}
				if revoked {
					return errInvalid("machine_id", "machine_revoked")
				}
			}
		}
		if len(ids) == 0 {
			if _, err := tx.Exec(ctx, `DELETE FROM workspace_build_machines WHERE workspace_id = $1`, workspaceID); err != nil {
				return errUnavailable("")
			}
			if _, err := tx.Exec(ctx, `DELETE FROM workspace_build_targets WHERE workspace_id = $1`, workspaceID); err != nil {
				return errUnavailable("")
			}
			if _, err := tx.Exec(ctx, `
				UPDATE app_builds SET machine_id = NULL, updated_at = now(), version = version + 1
				WHERE workspace_id = $1 AND state = 'queued' AND machine_id IS NOT NULL`, workspaceID); err != nil {
				return errUnavailable("")
			}
			return nil
		}
		if _, err := tx.Exec(ctx, `
			INSERT INTO workspace_build_targets (workspace_id, strategy, updated_by, updated_at)
			VALUES ($1,$2,$3,now())
			ON CONFLICT (workspace_id) DO UPDATE
			SET strategy = EXCLUDED.strategy, updated_by = EXCLUDED.updated_by, updated_at = now()`,
			workspaceID, strategy, actorID); err != nil {
			return errUnavailable("")
		}
		if _, err := tx.Exec(ctx, `
			DELETE FROM workspace_build_machines WHERE workspace_id = $1 AND NOT (machine_id = ANY($2::uuid[]))`,
			workspaceID, ids); err != nil {
			return errUnavailable("")
		}
		if _, err := tx.Exec(ctx, `UPDATE workspace_build_machines SET position = position + 1000 WHERE workspace_id = $1`,
			workspaceID); err != nil {
			return errUnavailable("")
		}
		var batch pgx.Batch
		for index, id := range ids {
			batch.Queue(`
				INSERT INTO workspace_build_machines (workspace_id, machine_id, position)
				VALUES ($1,$2,$3)
				ON CONFLICT (workspace_id, machine_id) DO UPDATE SET position = EXCLUDED.position`,
				workspaceID, id, index)
		}
		if err := sqlkit.ExecBatch(ctx, tx, &batch); err != nil {
			return errUnavailable("")
		}
		if _, err := tx.Exec(ctx, `
			UPDATE app_builds SET machine_id = NULL, updated_at = now(), version = version + 1
			WHERE workspace_id = $1 AND state = 'queued' AND machine_id IS NOT NULL
			  AND NOT (machine_id = ANY($2::uuid[]))`, workspaceID, ids); err != nil {
			return errUnavailable("")
		}
		if err := audit.Write(ctx, tx, audit.Entry{
			WorkspaceID: workspaceID, ActorKind: "user", ActorID: actorID,
			Action: "app.build_target.updated", TargetKind: "workspace", TargetID: workspaceID,
			RequestID: meta.RequestID, TraceID: meta.TraceID,
			Details: map[string]any{"strategy": strategy, "machine_ids": ids},
		}); err != nil {
			return errUnavailable("")
		}
		return nil
	}); err != nil {
		return BuildTarget{}, err
	}
	return s.GetBuildTarget(ctx, workspaceID)
}

// GetBuildTarget returns the build target; when unconfigured it returns the default strategy and no machines.
func (s *Service) GetBuildTarget(ctx context.Context, workspaceID string) (BuildTarget, error) {
	out := BuildTarget{Strategy: BuildStrategyAuto, Machines: []BuildTargetMachine{}}
	var updatedAt *time.Time
	err := s.pool.QueryRow(ctx, `SELECT strategy, updated_at FROM workspace_build_targets WHERE workspace_id = $1`,
		workspaceID).Scan(&out.Strategy, &updatedAt)
	if sqlkit.IsNotFound(err) {
		return out, nil
	}
	if err != nil {
		return BuildTarget{}, errUnavailable("")
	}
	out.UpdatedAt = updatedAt
	machines, err := s.buildTargetMachines(ctx, s.pool, workspaceID)
	if err != nil {
		return BuildTarget{}, err
	}
	out.Machines = machines
	return out, nil
}

func (s *Service) waitingReason(ctx context.Context, workspaceID, machineID string) string {
	states, err := s.machineStates(ctx, workspaceID)
	if err != nil {
		return ""
	}
	var target []BuildTargetMachine
	if machineID == "" {
		rows, err := s.buildTargetRows(ctx, s.pool, workspaceID)
		if err != nil {
			return ""
		}
		applyMachineStates(rows, states)
		target = rows
	}
	return computeWaitingReason(machineID, states, target)
}

func (s *Service) populateWaitingReasons(ctx context.Context, workspaceID string, builds []Build) {
	needBound, needUnbound := false, false
	for i := range builds {
		if builds[i].State != "queued" {
			continue
		}
		if builds[i].MachineID == "" {
			needUnbound = true
		} else {
			needBound = true
		}
	}
	if !needBound && !needUnbound {
		return
	}
	states, err := s.machineStates(ctx, workspaceID)
	if err != nil {
		return
	}
	var target []BuildTargetMachine
	targetOK := false
	if needUnbound {
		if rows, err := s.buildTargetRows(ctx, s.pool, workspaceID); err == nil {
			applyMachineStates(rows, states)
			target, targetOK = rows, true
		}
	}
	for i := range builds {
		if builds[i].State != "queued" {
			continue
		}
		if builds[i].MachineID == "" && !targetOK {
			continue
		}
		builds[i].WaitingReason = computeWaitingReason(builds[i].MachineID, states, target)
	}
}

func computeWaitingReason(machineID string, states map[string]machine.Machine, target []BuildTargetMachine) string {
	if machineID == "" {
		active, online := 0, 0
		for _, item := range target {
			if item.Revoked {
				continue
			}
			active++
			if item.DaemonState == "online" {
				online++
			}
		}
		if len(target) == 0 {
			return "build_target_not_configured"
		}
		if active > 0 && online == 0 {
			return "machine_offline"
		}
		if active == 0 {
			return "machine_revoked"
		}
		return ""
	}
	if states == nil {
		return ""
	}
	item, ok := states[machineID]
	if !ok {
		return "machine_not_found"
	}
	if len(item.Registrations) > 0 && item.Registrations[0].State == "revoked" {
		return "machine_revoked"
	}
	if item.DaemonState != "online" {
		return "machine_offline"
	}
	return ""
}
