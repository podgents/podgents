package run

import (
	"context"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/server/internal/agent"
	"github.com/podgents/podgents/server/internal/machine"
	"github.com/podgents/podgents/server/internal/sqlkit"
	"github.com/podgents/podgents/server/internal/topic"
)

// Claim selects executable logical work for a Daemon claim request and creates a lease.
//
// Order:
//  1. Reap expired leases first: unstarted attempts are requeued, started attempts enter waiting/reconciling.
//  2. Deliver arrived inputs to in-flight runs on this machine without touching ended rounds.
//  3. Check whether machine capacity allows more parallelism (counting leased/running/waiting).
//  4. Resume queued runs first (retry/requeue/failover), then claim new pending work.
//
// The machine row lock is held for the transaction so one machine cannot claim beyond capacity concurrently.
func (s *Service) Claim(ctx context.Context, m machine.Credential, req v1.RunClaimRequest) (v1.RunClaimResponse, error) {
	daemonInstance := strings.TrimSpace(req.DaemonInstance)
	if daemonInstance == "" || len(daemonInstance) > 120 {
		return v1.RunClaimResponse{}, invalid("daemon_instance", "required")
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return v1.RunClaimResponse{}, unavailable()
	}
	defer func() { _ = tx.Rollback(ctx) }()

	if err := s.requireMachine(ctx, tx, m); err != nil {
		return v1.RunClaimResponse{}, err
	}
	if BelowMinDaemonVersion(m.DaemonVersion, s.opts.MinDaemonVersion) {
		if err := tx.Commit(ctx); err != nil {
			return v1.RunClaimResponse{}, v1.NewAPIError(v1.ErrInternal, nil)
		}
		return v1.RunClaimResponse{Reason: v1.ClaimReasonBelowMinVersion}, nil
	}
	// A desktop machine carries its owner: local-runtime agents are claimed only there.
	var capacity int
	var localOwner *string
	var machineKind string
	if err := tx.QueryRow(ctx, `
		SELECT coalesce(nullif(capacity, 0), 1), owner_user_id::text, kind FROM machines
		WHERE workspace_id = $1 AND id = $2 FOR UPDATE`, m.WorkspaceID, m.MachineID).Scan(&capacity, &localOwner, &machineKind); err != nil {
		return v1.RunClaimResponse{}, unavailable()
	}
	isOfficial := machineKind == "official"

	now := s.now()
	events, _, err := s.reapTx(ctx, tx, m.WorkspaceID, now)
	if err != nil {
		return v1.RunClaimResponse{}, err
	}
	attached, err := s.attachInputsTx(ctx, tx, m, now)
	if err != nil {
		return v1.RunClaimResponse{}, err
	}
	events = append(events, attached...)

	active, err := sqlkit.QueryScalar[int](ctx, tx, `
		SELECT count(*)::int FROM runs
		WHERE workspace_id = $1 AND machine_id = $2
		  AND state IN ('leased', 'running', 'waiting')`,
		m.WorkspaceID, m.MachineID)
	if err != nil {
		return v1.RunClaimResponse{}, unavailable()
	}

	limit := capacity
	if req.Capacity > 0 && req.Capacity < limit {
		limit = req.Capacity
	}

	var lease *v1.RunLease
	failedRuns := make([]string, 0, 1)
	archiveJobs := make([]pendingArchiveJob, 0, 1)
	reason := v1.ClaimReasonNoWork
	if active >= limit {
		reason = v1.ClaimReasonCapacity
	} else {
		var machinesSnap map[string]machineSnapshot
		lease, events, err = s.leaseQueuedTx(ctx, tx, m, localOwner, isOfficial, daemonInstance, &machinesSnap, limit, active, now, events, &failedRuns, &archiveJobs)
		if err != nil {
			return v1.RunClaimResponse{}, err
		}
		if lease == nil {
			lease, events, err = s.claimNewTx(ctx, tx, m, localOwner, isOfficial, daemonInstance, &machinesSnap, limit, active, now, events, &failedRuns, &archiveJobs)
			if err != nil {
				return v1.RunClaimResponse{}, err
			}
		}
		if lease == nil {
			reason = v1.ClaimReasonNoWork
		}
	}

	if err := tx.Commit(ctx); err != nil {
		return v1.RunClaimResponse{}, v1.NewAPIError(v1.ErrInternal, nil)
	}
	s.scheduleArchiveSummaries(archiveJobs)
	for _, envelope := range events {
		s.emit(ctx, envelope)
	}
	for _, runID := range failedRuns {
		noticeCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		err := s.topics.PostRunFailureNoticeByRunID(noticeCtx, m.WorkspaceID, runID)
		cancel()
		if err != nil {
			s.logger().Error("run_failure_notice_failed", "error", err,
				"workspace_id", m.WorkspaceID, "run_id", runID)
		}
	}
	if lease == nil {
		return v1.RunClaimResponse{Reason: reason}, nil
	}
	return v1.RunClaimResponse{Lease: lease}, nil
}

// Execution errors are local to one candidate. A savepoint protects the
// remaining candidates if a configuration query fails in PostgreSQL.
func (s *Service) prepareExecutionTx(ctx context.Context, tx pgx.Tx, workspaceID, agentID, userID, slotID string) (agent.Execution, error) {
	return sqlkit.WithTxValue(ctx, tx, func(sp pgx.Tx) (agent.Execution, error) {
		return s.agents.PrepareExecutionForSlot(ctx, sp, workspaceID, agentID, userID, slotID)
	})
}

// leaseQueuedTx creates a new attempt for a queued run (retry/requeue/failover).
func (s *Service) leaseQueuedTx(ctx context.Context, tx pgx.Tx, m machine.Credential, localOwner *string, isOfficial bool,
	daemonInstance string, machinesSnap *map[string]machineSnapshot, limit, active int, now time.Time, events []v1.EventEnvelope,
	failedRuns *[]string, archiveJobs *[]pendingArchiveJob) (*v1.RunLease, []v1.EventEnvelope, error) {
	candidates, err := sqlkit.QueryAllCap(ctx, tx, 20, `
		SELECT `+runColumnsAliased+` FROM runs r
		JOIN agents a ON a.id = r.agent_id AND a.workspace_id = r.workspace_id
		WHERE r.workspace_id = $1 AND r.state = 'queued'
		  AND (
		      a.machine_id = $2
		      OR (a.runtime_kind = 'local' AND a.machine_id IS NULL AND a.created_by = $4::uuid)
		      OR EXISTS (
		          SELECT 1 FROM jsonb_array_elements(coalesce(a.runtime_pool->'slots', '[]'::jsonb)) AS s
		          WHERE coalesce((s->>'enabled')::boolean, true)
		            AND (
		                s->>'machine_id' = $2::text
		                OR (s->>'runtime_kind' = 'local' AND coalesce(s->>'machine_id', '') = '' AND a.created_by = $4::uuid)
		                OR (s->>'runtime_kind' = 'official' AND $5::boolean)
		            )
		      )
		  )
		  AND a.enabled AND a.deleted_at IS NULL
		  AND (r.next_attempt_at IS NULL OR r.next_attempt_at <= $3)
		  AND NOT EXISTS (
		      SELECT 1 FROM runs x
		      WHERE x.workspace_id = r.workspace_id AND x.topic_id = r.topic_id
		        AND x.agent_id = r.agent_id AND x.state IN ('leased', 'running', 'waiting'))
		ORDER BY r.created_at
		LIMIT 20
		FOR UPDATE OF r SKIP LOCKED`, scanRun, m.WorkspaceID, m.MachineID, now, localOwner, isOfficial)
	if err != nil {
		return nil, events, unavailable()
	}
	if len(candidates) == 0 {
		return nil, events, nil
	}

	if *machinesSnap == nil {
		loaded, err := s.loadMachineSnapshotsTx(ctx, tx, m.WorkspaceID, now)
		if err != nil {
			return nil, events, err
		}
		*machinesSnap = loaded
	}
	agentIDs := make([]string, len(candidates))
	for i, run := range candidates {
		agentIDs[i] = run.AgentID
	}
	slotCache, err := s.loadSlotSelectionCacheTx(ctx, tx, m.WorkspaceID, agentIDs)
	if err != nil {
		return nil, events, err
	}

	for _, run := range candidates {
		slotID, ok, err := s.selectSlotForMachineCachedTx(ctx, tx, m, *machinesSnap, slotCache, run.AgentID, run.AttemptedSlotIDs, run.TargetSlotID, limit, active, now)
		if err != nil {
			return nil, events, err
		}
		if !ok {
			continue
		}
		execution, err := s.prepareExecutionTx(ctx, tx, run.WorkspaceID, run.AgentID, run.OriginUserID, slotID)
		if err != nil {
			if failErr := s.failQueuedRunTx(ctx, tx, run, "context", "", "", false, "agent_config_unavailable", failedRuns); failErr != nil {
				return nil, events, failErr
			}
			continue
		}
		if execution.ModelService != nil && s.opts.Quota != nil {
			decision, err := s.opts.Quota.Check(ctx, tx, m.WorkspaceID, run.OriginUserID, now)
			if err != nil {
				return nil, events, err
			}
			if decision.Blocked {
				if err := s.failQueuedRunTx(ctx, tx, run, "quota", "model_quota_exceeded", decision.Detail(), false, "", failedRuns); err != nil {
					return nil, events, err
				}
				continue
			}
		}
		lease, envelopes, err := s.startAttemptTx(ctx, tx, m, run, execution, daemonInstance, now, events, archiveJobs)
		if err != nil {
			return nil, events, err
		}
		return lease, envelopes, nil
	}
	return nil, events, nil
}

// claimNewTx claims one new pending work item and creates a run.
func (s *Service) claimNewTx(ctx context.Context, tx pgx.Tx, m machine.Credential, localOwner *string, isOfficial bool,
	daemonInstance string, machinesSnap *map[string]machineSnapshot, limit, active int, now time.Time, events []v1.EventEnvelope,
	failedRuns *[]string, archiveJobs *[]pendingArchiveJob) (*v1.RunLease, []v1.EventEnvelope, error) {
	type candidateWork struct {
		ID           string
		AgentID      string
		TargetSlotID string
	}
	candidates, err := sqlkit.QueryAllCap(ctx, tx, 20, `
		SELECT w.id, w.agent_id::text,
		       coalesce(
		           nullif(m.meta->>'slot_id', ''),
		           nullif((
		               SELECT bw.slot_id FROM agent_bot_wakeups bw
		               WHERE bw.workspace_id = w.workspace_id AND bw.work_item_id = w.id
		               ORDER BY bw.created_at DESC LIMIT 1
		           ), ''),
		           ''
		       )
		FROM topic_work_items w
		JOIN agents a ON a.id = w.agent_id AND a.workspace_id = w.workspace_id
		JOIN topics t ON t.id = w.topic_id AND t.workspace_id = w.workspace_id
		LEFT JOIN topic_messages m ON m.workspace_id = w.workspace_id AND m.id = w.trigger_message_id
		WHERE w.workspace_id = $1 AND w.state = 'pending'
		  AND (
		      a.machine_id = $2
		      OR (a.runtime_kind = 'local' AND a.machine_id IS NULL AND a.created_by = $3::uuid)
		      OR EXISTS (
		          SELECT 1 FROM jsonb_array_elements(coalesce(a.runtime_pool->'slots', '[]'::jsonb)) AS s
		          WHERE coalesce((s->>'enabled')::boolean, true)
		            AND (
		                s->>'machine_id' = $2::text
		                OR (s->>'runtime_kind' = 'local' AND coalesce(s->>'machine_id', '') = '' AND a.created_by = $3::uuid)
		                OR (s->>'runtime_kind' = 'official' AND $4::boolean)
		            )
		      )
		  )
		  AND a.enabled AND a.deleted_at IS NULL AND t.deleted_at IS NULL
		  AND (m.id IS NULL OR m.withdrawn_at IS NULL)
		  AND NOT EXISTS (
		      SELECT 1 FROM runs x
		      WHERE x.workspace_id = w.workspace_id AND x.topic_id = w.topic_id
		        AND x.agent_id = w.agent_id AND x.state IN ('queued', 'leased', 'running', 'waiting'))
		  AND NOT EXISTS (
		      SELECT 1 FROM runs x WHERE x.workspace_id = w.workspace_id AND x.work_item_id = w.id)
		ORDER BY w.input_watermark, w.created_at, w.id
		LIMIT 20
		FOR UPDATE OF w SKIP LOCKED`,
		func(sc sqlkit.Scanner) (candidateWork, error) {
			var item candidateWork
			err := sc.Scan(&item.ID, &item.AgentID, &item.TargetSlotID)
			return item, err
		}, m.WorkspaceID, m.MachineID, localOwner, isOfficial)
	if err != nil {
		return nil, events, unavailable()
	}
	if len(candidates) == 0 {
		return nil, events, nil
	}

	if *machinesSnap == nil {
		loaded, err := s.loadMachineSnapshotsTx(ctx, tx, m.WorkspaceID, now)
		if err != nil {
			return nil, events, err
		}
		*machinesSnap = loaded
	}
	agentIDs := make([]string, len(candidates))
	for i, c := range candidates {
		agentIDs[i] = c.AgentID
	}
	slotCache, err := s.loadSlotSelectionCacheTx(ctx, tx, m.WorkspaceID, agentIDs)
	if err != nil {
		return nil, events, err
	}

	for _, candidate := range candidates {
		slotID, ok, err := s.selectSlotForMachineCachedTx(ctx, tx, m, *machinesSnap, slotCache, candidate.AgentID, nil, strings.TrimSpace(candidate.TargetSlotID), limit, active, now)
		if err != nil {
			return nil, events, err
		}
		if !ok {
			continue
		}
		work, ok, err := s.topics.ClaimWorkTx(ctx, tx, m.WorkspaceID, candidate.ID)
		if err != nil {
			return nil, events, err
		}
		if !ok {
			continue
		}
		execution, err := s.prepareExecutionTx(ctx, tx, m.WorkspaceID, work.AgentID, work.OriginUserID, slotID)
		if err != nil {
			if err := s.releaseWorkTx(ctx, tx, work.WorkspaceID, work.ID); err != nil {
				return nil, events, err
			}
			continue
		}
		if execution.ModelService != nil && s.opts.Quota != nil {
			decision, err := s.opts.Quota.Check(ctx, tx, m.WorkspaceID, work.OriginUserID, now)
			if err != nil {
				return nil, events, err
			}
			if decision.Blocked {
				run, err := s.createRunTx(ctx, tx, m, work, execution, now)
				if err != nil {
					return nil, events, err
				}
				if err := s.failQueuedRunTx(ctx, tx, run, "quota", "model_quota_exceeded", decision.Detail(), false, "", failedRuns); err != nil {
					return nil, events, err
				}
				continue
			}
		}
		run, err := s.createRunTx(ctx, tx, m, work, execution, now)
		if err != nil {
			return nil, events, err
		}
		lease, envelopes, err := s.startAttemptTx(ctx, tx, m, run, execution, daemonInstance, now, events, archiveJobs)
		if err != nil {
			return nil, events, err
		}
		return lease, envelopes, nil
	}
	return nil, events, nil
}

// createRunTx turns a claimed work item into a run. A work item can have only one run (unique index).
func (s *Service) createRunTx(ctx context.Context, tx pgx.Tx, m machine.Credential,
	work topic.WorkItem, execution agent.Execution, now time.Time) (Run, error) {
	runID := uuid.NewString()
	trigger := triggerFromWork(work.Triggers)
	if !validTrigger(trigger) {
		trigger = "free"
	}
	provenance := "human"
	if trigger == "automation" {
		provenance = "automation"
	}
	var wakeupSource, wakeupProvenance string
	if wErr := tx.QueryRow(ctx, `
		SELECT source, provenance
		FROM agent_bot_wakeups
		WHERE workspace_id = $1 AND work_item_id = $2
		ORDER BY created_at DESC LIMIT 1`,
		m.WorkspaceID, work.ID).Scan(&wakeupSource, &wakeupProvenance); wErr == nil {
		if wakeupProvenance != "" {
			provenance = wakeupProvenance
		} else if wakeupSource != "" {
			provenance = wakeupSource
		}
	}
	run, err := sqlkit.QueryOne(ctx, tx, `
		INSERT INTO runs (
			id, workspace_id, topic_id, round_id, agent_id, machine_id, target_slot_id, work_item_id,
			correlation_id, trigger, provenance, input_watermark, origin_user_id, config_version, state,
			created_at, updated_at)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,'leased',$15,$15)
		RETURNING `+runColumns,
		scanRun,
		runID, m.WorkspaceID, work.TopicID, work.RoundID, work.AgentID, m.MachineID, execution.SlotID, work.ID,
		work.SourceEventKey, trigger, provenance, work.InputWatermark, work.OriginUserID,
		execution.ConfigVersion, now)
	if err != nil {
		return Run{}, v1.NewAPIError(v1.ErrInternal, nil)
	}
	return run, nil
}
