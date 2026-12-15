package run

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/server/internal/agent"
	"github.com/podgents/podgents/server/internal/machine"
	"github.com/podgents/podgents/server/internal/topic"
)

// Claim selects executable logical work for a Daemon claim request and creates a lease.
//
// Order (docs/ARCHITECTURE.md#5-state-machines):
//  1. Reap expired leases first: attempts not started are requeued, started attempts only enter waiting/reconciling and are never rerun.
//  2. Deliver arrived inputs to in-flight runs on this machine (EX-05), without touching runs whose rounds have ended.
//  3. Check whether machine capacity allows more parallelism; capacity counts leased/running/waiting on this machine.
//  4. Resume queued runs first (retry/requeue), then claim new pending work.
//
// The machine row lock is held for the whole transaction so one machine cannot claim beyond capacity concurrently, and the same work cannot be claimed twice.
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
	// The version floor is a runtime gate, not just an install gate: Daemons below it stop
	// claiming new work while in-flight runs are unaffected, and resume automatically once
	// upgraded, with no manual machine state change.
	if BelowMinDaemonVersion(m.DaemonVersion, s.opts.MinDaemonVersion) {
		if err := tx.Commit(ctx); err != nil {
			return v1.RunClaimResponse{}, v1.NewAPIError(v1.ErrInternal, nil)
		}
		return v1.RunClaimResponse{Reason: v1.ClaimReasonBelowMinVersion}, nil
	}
	// A desktop machine carries its owner: local-runtime Agents are claimed only there, so a run
	// always executes on the computer of the Agent's creator.
	var capacity int
	var localOwner *string
	if err := tx.QueryRow(ctx, `
		SELECT coalesce(nullif(capacity, 0), 1), owner_user_id::text FROM machines
		WHERE workspace_id = $1 AND id = $2 FOR UPDATE`, m.WorkspaceID, m.MachineID).Scan(&capacity, &localOwner); err != nil {
		return v1.RunClaimResponse{}, unavailable()
	}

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

	var active int
	if err := tx.QueryRow(ctx, `
		SELECT count(*) FROM runs
		WHERE workspace_id = $1 AND machine_id = $2
		  AND state IN ('leased', 'running', 'waiting')`,
		m.WorkspaceID, m.MachineID).Scan(&active); err != nil {
		return v1.RunClaimResponse{}, unavailable()
	}

	limit := capacity
	if req.Capacity > 0 && req.Capacity < limit {
		// A Daemon may report a concurrency limit lower than its declared capacity; take the more conservative value.
		limit = req.Capacity
	}

	var lease *v1.RunLease
	// Runs closed before they started create no attempt and no run event; the topic notice is
	// written after commit so the failure is visible instead of silent.
	failedRuns := make([]string, 0, 1)
	archiveJobs := make([]pendingArchiveJob, 0, 1)
	reason := v1.ClaimReasonNoWork
	if active >= limit {
		reason = v1.ClaimReasonCapacity
	} else {
		var machinesSnap map[string]machineSnapshot
		lease, events, err = s.leaseQueuedTx(ctx, tx, m, localOwner, daemonInstance, &machinesSnap, limit, active, now, events, &failedRuns, &archiveJobs)
		if err != nil {
			return v1.RunClaimResponse{}, err
		}
		if lease == nil {
			lease, events, err = s.claimNewTx(ctx, tx, m, localOwner, daemonInstance, &machinesSnap, limit, active, now, events, &failedRuns, &archiveJobs)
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
		// The claim request may be cancelled by then (daemon disconnected, poll timed out), and the
		// failure must still be visible; write the notice detached from the request with its own budget.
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

// leaseQueuedTx creates a new attempt for a queued run (retry/requeue/failover). Retries reuse the same logical work and input watermark.
func (s *Service) leaseQueuedTx(ctx context.Context, tx pgx.Tx, m machine.Credential, localOwner *string,
	daemonInstance string, machinesSnap *map[string]machineSnapshot, limit, active int, now time.Time, events []v1.EventEnvelope,
	failedRuns *[]string, archiveJobs *[]pendingArchiveJob) (*v1.RunLease, []v1.EventEnvelope, error) {
	isOfficial, err := s.isOfficialMachineTx(ctx, tx, m.WorkspaceID, m.MachineID)
	if err != nil {
		return nil, events, err
	}
	rows, err := tx.Query(ctx, `
		SELECT r.id FROM runs r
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
		FOR UPDATE OF r SKIP LOCKED`, m.WorkspaceID, m.MachineID, now, localOwner, isOfficial)
	if err != nil {
		return nil, events, unavailable()
	}
	candidates := make([]string, 0, 20)
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return nil, events, unavailable()
		}
		candidates = append(candidates, id)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return nil, events, unavailable()
	}
	rows.Close()

	for _, runID := range candidates {
		if *machinesSnap == nil {
			loaded, err := s.loadMachineSnapshotsTx(ctx, tx, m.WorkspaceID, now)
			if err != nil {
				return nil, events, err
			}
			*machinesSnap = loaded
		}
		run, err := s.loadRun(ctx, tx, m.WorkspaceID, runID, true)
		if err != nil {
			return nil, events, err
		}
		slotID, ok, err := s.selectSlotForMachineTx(ctx, tx, m, *machinesSnap, run.AgentID, run.AttemptedSlotIDs, run.TargetSlotID, limit, active, now)
		if err != nil {
			return nil, events, err
		}
		if !ok {
			continue
		}
		execution, err := s.agents.PrepareExecutionForSlot(ctx, run.WorkspaceID, run.AgentID, run.OriginUserID, slotID)
		if err != nil {
			// If config is unavailable (disabled/missing skills/unresolvable secret), do not silently start with the old config:
			// close the run as a non-retryable failure, release the work item, and keep existing results with a clear continue path.
			if failErr := s.failQueuedRunTx(ctx, tx, run, "context", "", "", false, "agent_config_unavailable", failedRuns); failErr != nil {
				return nil, events, failErr
			}
			continue
		}
		// A retry that would start over the cap must not consume more: close it like a new blocked run
		// instead of opening another attempt.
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
func (s *Service) claimNewTx(ctx context.Context, tx pgx.Tx, m machine.Credential, localOwner *string,
	daemonInstance string, machinesSnap *map[string]machineSnapshot, limit, active int, now time.Time, events []v1.EventEnvelope,
	failedRuns *[]string, archiveJobs *[]pendingArchiveJob) (*v1.RunLease, []v1.EventEnvelope, error) {
	isOfficial, err := s.isOfficialMachineTx(ctx, tx, m.WorkspaceID, m.MachineID)
	if err != nil {
		return nil, events, err
	}
	rows, err := tx.Query(ctx, `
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
		FOR UPDATE OF w SKIP LOCKED`, m.WorkspaceID, m.MachineID, localOwner, isOfficial)
	if err != nil {
		return nil, events, unavailable()
	}
	type candidateWork struct {
		ID           string
		AgentID      string
		TargetSlotID string
	}
	candidates := make([]candidateWork, 0, 20)
	for rows.Next() {
		var item candidateWork
		if err := rows.Scan(&item.ID, &item.AgentID, &item.TargetSlotID); err != nil {
			rows.Close()
			return nil, events, unavailable()
		}
		candidates = append(candidates, item)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return nil, events, unavailable()
	}
	rows.Close()

	for _, candidate := range candidates {
		if *machinesSnap == nil {
			loaded, err := s.loadMachineSnapshotsTx(ctx, tx, m.WorkspaceID, now)
			if err != nil {
				return nil, events, err
			}
			*machinesSnap = loaded
		}
		slotID, ok, err := s.selectSlotForMachineTx(ctx, tx, m, *machinesSnap, candidate.AgentID, nil, strings.TrimSpace(candidate.TargetSlotID), limit, active, now)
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
		execution, err := s.agents.PrepareExecutionForSlot(ctx, m.WorkspaceID, work.AgentID, work.OriginUserID, slotID)
		if err != nil {
			// Current config cannot run safely: put the work back in the queue instead of claiming it as a fake run.
			if err := s.releaseWorkTx(ctx, tx, work.WorkspaceID, work.ID); err != nil {
				return nil, events, err
			}
			continue
		}
		// Bundled-Pi runs (official or local) bill the workspace model service: refuse work whose
		// initiator already used the cap, but keep a run record so the request and its reason stay
		// visible.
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
	_, err := tx.Exec(ctx, `
		INSERT INTO runs (
			id, workspace_id, topic_id, round_id, agent_id, machine_id, target_slot_id, work_item_id,
			correlation_id, trigger, provenance, input_watermark, origin_user_id, config_version, state,
			created_at, updated_at)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,'leased',$15,$15)`,
		runID, m.WorkspaceID, work.TopicID, work.RoundID, work.AgentID, m.MachineID, execution.SlotID, work.ID,
		work.SourceEventKey, trigger, provenance, work.InputWatermark, work.OriginUserID,
		execution.ConfigVersion, now)
	if err != nil {
		return Run{}, v1.NewAPIError(v1.ErrInternal, nil)
	}
	return s.loadRun(ctx, tx, m.WorkspaceID, runID, true)
}

// startAttemptTx creates an attempt for a run and returns the lease.
func (s *Service) startAttemptTx(ctx context.Context, tx pgx.Tx, m machine.Credential, run Run,
	execution agent.Execution, daemonInstance string, now time.Time,
	events []v1.EventEnvelope, archiveJobs *[]pendingArchiveJob) (*v1.RunLease, []v1.EventEnvelope, error) {
	attemptNo := run.AttemptCount + 1
	attemptID := uuid.NewString()
	leaseExpiresAt := now.Add(s.opts.HeartbeatTimeout)

	// Resumption base: session and directory are verified separately; suggested values come from this topic+agent+tool history.
	contextRow, err := s.loadContextRow(ctx, tx, m.WorkspaceID, run.TopicID, run.AgentID, execution.Tool)
	if err != nil {
		return nil, events, err
	}
	dirRef := canonicalDirRef(run.WorkspaceID, run.TopicID, run.AgentID, execution.WorkDir)
	if contextRow.DirRef == "" {
		contextRow.DirRef = dirRef
	}

	sessionPlan, archiveJob, err := s.prepareSessionPlanTx(ctx, tx, m.WorkspaceID, run, execution, &contextRow, now)
	if err != nil {
		return nil, events, err
	}
	if archiveJob != nil && archiveJobs != nil {
		*archiveJobs = append(*archiveJobs, *archiveJob)
	}

	inputsForPrompt, err := s.pendingInputs(ctx, m.WorkspaceID, run.ID)
	if err != nil {
		return nil, events, err
	}
	assembled, err := s.assembleContext(ctx, tx, m.WorkspaceID, run.TopicID, &execution, run, inputsForPrompt, sessionPlan)
	if err != nil {
		return nil, events, err
	}

	attemptEpoch := contextRow.SessionEpoch
	if attemptEpoch < 1 {
		attemptEpoch = 1
	}
	if _, err := tx.Exec(ctx, `
		INSERT INTO run_attempts (
			id, workspace_id, run_id, attempt_no, state, daemon_instance, machine_id, slot_id, tool,
			tool_version, model, thinking_level, fast_mode, config_version, prefix_hash, topic_state_hash,
			bootstrap_tokens, delta_tokens, session_ref, session_epoch, dir_ref, model_service,
			lease_expires_at, created_at, updated_at)
		VALUES ($1,$2,$3,$4,'leased',$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17,$18,$19,$20,$21,$22,$23,$23)`,
		attemptID, m.WorkspaceID, run.ID, attemptNo, daemonInstance, m.MachineID, execution.SlotID, execution.Tool,
		execution.ToolVersion, execution.Model, execution.ThinkingLevel, execution.FastMode,
		execution.ConfigVersion, assembled.PrefixHash, assembled.TopicStateHash,
		int64(assembled.EstimatedTokens), int64(assembled.DeltaEstimatedTokens),
		contextRow.SessionRef, attemptEpoch, dirRef,
		execution.ModelService != nil, leaseExpiresAt, now); err != nil {
		return nil, events, v1.NewAPIError(v1.ErrInternal, nil)
	}
	// New attempts use the current effective config version: in-flight attempt inputs are not rewritten, later attempts take the new version (AG-09).
	if _, err := tx.Exec(ctx, `
		UPDATE runs SET state = 'leased', waiting_reason = '', machine_id = $3, target_slot_id = $8,
		       config_version = $4, attempt_count = $5, current_attempt_id = $6,
		       failure_stage = '', retryable = false, continue_key = '', next_attempt_at = NULL,
		       updated_at = $7
		WHERE workspace_id = $1 AND id = $2`,
		m.WorkspaceID, run.ID, m.MachineID, execution.ConfigVersion, attemptNo, attemptID, now, execution.SlotID); err != nil {
		return nil, events, v1.NewAPIError(v1.ErrInternal, nil)
	}

	leaseInputs, err := s.inputsForLease(ctx, m.WorkspaceID, run.ID)
	if err != nil {
		return nil, events, err
	}

	queuePosition := 1
	if err := tx.QueryRow(ctx, `
		SELECT count(*) FROM topic_work_items
		WHERE workspace_id = $1 AND topic_id = $2 AND agent_id = $3 AND state = 'pending'`,
		run.WorkspaceID, run.TopicID, run.AgentID).Scan(&queuePosition); err != nil {
		return nil, events, unavailable()
	}

	events = append(events,
		v1.EventEnvelope{
			WorkspaceID: m.WorkspaceID,
			Type:        v1.EventRunQueued,
			Source:      v1.EventSource{Kind: v1.SourceKindSystem, ID: "controlplane"},
			Subject: v1.Subject{TopicID: run.TopicID, RoundID: run.RoundID, RunID: run.ID,
				AgentID: run.AgentID, AttemptID: attemptID, MachineID: m.MachineID},
			Causality: v1.Causality{TraceID: uuid.NewString(), CorrelationID: run.CorrelationID,
				InputWatermark: run.InputWatermark},
			Payload: mustPayload(v1.RunQueuedPayload{
				CorrelationID: run.CorrelationID, QueuePosition: queuePosition, Reason: "serial_topic_agent",
			}),
		},
		v1.EventEnvelope{
			WorkspaceID: m.WorkspaceID,
			Type:        v1.EventRunLeased,
			Source:      v1.EventSource{Kind: v1.SourceKindDaemon, ID: daemonInstance},
			Subject: v1.Subject{TopicID: run.TopicID, RoundID: run.RoundID, RunID: run.ID,
				AgentID: run.AgentID, AttemptID: attemptID, MachineID: m.MachineID},
			Causality: v1.Causality{TraceID: uuid.NewString(), CorrelationID: run.CorrelationID,
				InputWatermark: run.InputWatermark},
			Versions: v1.Versions{AgentConfigVersion: int64(execution.ConfigVersion), Tool: execution.Tool},
			Payload: mustPayload(v1.RunLeasedPayload{
				LeaseExpiresAt: leaseExpiresAt.UTC().Format(time.RFC3339),
				DaemonInstance: daemonInstance,
			}),
		},
	)

	forceNewSession := false
	rotationReason := ""
	if sessionPlan != nil {
		forceNewSession = sessionPlan.ForceNewSession
		rotationReason = sessionPlan.RotationReason
	}

	execPayload := executionPayload(execution)
	execPayload.VirtualDesktop = s.resolveRunVirtualDesktop(ctx, m.WorkspaceID, run.AgentID, m.MachineID)

	browserSession := v1.TopicBrowserSessionName(run.TopicID, run.AgentID)
	if assembled.TopicKind == "bot_home" || assembled.BotEnabled {
		browserSession = v1.BotBrowserSessionName(run.AgentID)
	}

	return &v1.RunLease{
		RunID: run.ID, AttemptID: attemptID, TopicID: run.TopicID, TopicTitle: assembled.TopicTitle,
		RoundID: run.RoundID, AgentID: run.AgentID, AgentName: execution.Name,
		BrowserSession: browserSession, SlotID: execution.SlotID, MachineID: m.MachineID, CorrelationID: run.CorrelationID,
		Trigger: run.Trigger, LeaseExpiresAt: leaseExpiresAt, Tool: execution.Tool,
		ToolVersion: execution.ToolVersion, Model: execution.Model,
		ThinkingLevel: execution.ThinkingLevel, FastMode: execution.FastMode,
		ServiceTier:   execution.ServiceTier,
		ConfigVersion: execution.ConfigVersion, Execution: execPayload,
		OriginUserID: run.OriginUserID,
		PromptPrefix: assembled.Prefix, PromptPrefixHash: assembled.PrefixHash,
		DynamicContext:      assembled.Dynamic,
		ResumePrompt:        assembled.ResumePrompt,
		ResumeAfterSequence: assembled.ResumeAfterSequence,
		ForceNewSession:     forceNewSession,
		RotationReason:      rotationReason,
		SessionRef:          contextRow.SessionRef, SessionAvailable: contextRow.SessionRef != "",
		DirRef: dirRef, DirAvailable: contextRow.DirRef == dirRef && dirRef != "",
		AppendSupported: m.SupportsCapability(execution.Tool, "append_input"),
		Inputs:          leaseInputs, Sources: assembled.Sources, Attachments: assembled.Attachments,
		TrimmedMessages: assembled.TrimmedMessages, ContextBudgetTokens: assembled.BudgetTokens,
	}, events, nil
}

func executionPayload(execution agent.Execution) *v1.RunExecution {
	payload := &v1.RunExecution{
		ConfigVersion: execution.ConfigVersion, SkillSetVersion: execution.SkillSetVersion,
		Tool: execution.Tool, ToolVersion: execution.ToolVersion, Model: execution.Model,
		ThinkingLevel: execution.ThinkingLevel, FastMode: execution.FastMode,
		ServiceTier: execution.ServiceTier, LaunchArgs: execution.LaunchArgs,
		RolePrompt: execution.RolePrompt, WorkDir: execution.WorkDir,
		PermissionPoints: execution.PermissionPoints, Skills: make([]v1.RunSkill, 0, len(execution.Skills)),
		RuntimeSkills: make([]v1.RunSkillToggle, 0, len(execution.RuntimeSkills)),
		McpServers:    make([]v1.RunMcp, 0, len(execution.McpServers)), Variables: execution.Variables,
		ModelService: execution.ModelService,
	}
	for _, skill := range execution.Skills {
		payload.Skills = append(payload.Skills, v1.RunSkill{
			ID: skill.ID, Name: skill.Name, Version: skill.Version, Content: skill.Content,
		})
	}
	for _, toggle := range execution.RuntimeSkills {
		payload.RuntimeSkills = append(payload.RuntimeSkills, v1.RunSkillToggle{
			Tool: toggle.Tool, Name: toggle.Name, Path: toggle.Path, Enabled: toggle.Enabled,
		})
	}
	for _, mcp := range execution.McpServers {
		payload.McpServers = append(payload.McpServers, v1.RunMcp{
			ConnectionID: mcp.ConnectionID, Name: mcp.Name, Endpoint: mcp.Endpoint,
			Config: mcp.Config, Secret: mcp.Secret,
		})
	}
	return payload
}

type contextRow struct {
	SessionRef              string
	SessionUpdatedAt        *time.Time
	DirRef                  string
	SessionEpoch            int
	ConfigVersion           int
	Model                   string
	PrefixHash              string
	TopicStateHash          string
	LastSyncedSequence      int64
	SessionStartSequence    int64
	SessionStartedAt        *time.Time
	LastActivityAt          *time.Time
	TurnCount               int
	ContextTokens           int64
	ContextWindow           int64
	EstimatedTokens         int64
	ObservedCacheTTLSeconds int
	LastBootstrapTokens     int64
	MemoryHash              string
	TodosHash               string
	PendingRotationReason   string
}

func (s *Service) loadContextRow(ctx context.Context, tx pgx.Tx, workspaceID, topicID, agentID, tool string) (contextRow, error) {
	var row contextRow
	err := tx.QueryRow(ctx, `
		SELECT session_ref, session_updated_at, dir_ref, session_epoch, config_version, model, prefix_hash,
		       topic_state_hash, last_synced_sequence, session_start_sequence, session_started_at, last_activity_at,
		       turn_count, context_tokens, context_window, estimated_tokens, observed_cache_ttl_seconds,
		       last_bootstrap_tokens, memory_hash, todos_hash, pending_rotation_reason
		FROM run_contexts
		WHERE workspace_id = $1 AND topic_id = $2 AND agent_id = $3 AND tool = $4`,
		workspaceID, topicID, agentID, tool).Scan(
		&row.SessionRef, &row.SessionUpdatedAt, &row.DirRef, &row.SessionEpoch, &row.ConfigVersion, &row.Model, &row.PrefixHash,
		&row.TopicStateHash, &row.LastSyncedSequence, &row.SessionStartSequence, &row.SessionStartedAt, &row.LastActivityAt,
		&row.TurnCount, &row.ContextTokens, &row.ContextWindow, &row.EstimatedTokens, &row.ObservedCacheTTLSeconds,
		&row.LastBootstrapTokens, &row.MemoryHash, &row.TodosHash, &row.PendingRotationReason,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return contextRow{SessionEpoch: 1}, nil
	}
	if err != nil {
		return contextRow{}, unavailable()
	}
	if row.SessionUpdatedAt != nil {
		u := row.SessionUpdatedAt.UTC()
		row.SessionUpdatedAt = &u
	}
	if row.SessionStartedAt != nil {
		u := row.SessionStartedAt.UTC()
		row.SessionStartedAt = &u
	}
	if row.LastActivityAt != nil {
		u := row.LastActivityAt.UTC()
		row.LastActivityAt = &u
	}
	return row, nil
}

// canonicalDirRef is the canonical run directory identifier: <workspace>/topics/<topic>/agents/<agent>[/<work_dir>].
// The Daemon must report the same identifier; a mismatch means the executor switched directories and is rejected as an error rather than silently accepted (EX-06).
func canonicalDirRef(workspaceID, topicID, agentID, workDir string) string {
	base := workspaceID + "/topics/" + topicID + "/agents/" + agentID
	workDir = strings.Trim(strings.TrimSpace(workDir), "/")
	if workDir == "" {
		return base
	}
	return base + "/" + workDir
}

// inputsForLease returns inputs not yet consumed by this run (including message bodies), for the Daemon to append or resume.
func (s *Service) inputsForLease(ctx context.Context, workspaceID, runID string) ([]v1.RunInput, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT i.work_item_id::text, coalesce(i.message_id::text, ''), i.watermark, i.mode, i.created_at,
		       coalesce(m.author_kind, ''), coalesce(m.author_id::text, ''),
		       coalesce(u.display_name, a.name, ''),
		       coalesce(m.body_format, ''), coalesce(m.body, '')
		FROM run_inputs i
		LEFT JOIN topic_messages m ON m.id = i.message_id AND m.workspace_id = i.workspace_id
		LEFT JOIN users u ON m.author_kind = 'user' AND u.id::text = m.author_id
		LEFT JOIN agents a ON m.author_kind = 'agent' AND a.id::text = m.author_id
		WHERE i.workspace_id = $1 AND i.run_id = $2 AND i.state = 'delivered'
		  AND (m.id IS NULL OR m.withdrawn_at IS NULL)
		ORDER BY i.watermark, i.created_at`, workspaceID, runID)
	if err != nil {
		return nil, unavailable()
	}
	defer rows.Close()
	out := make([]v1.RunInput, 0)
	for rows.Next() {
		var item v1.RunInput
		if err := rows.Scan(&item.ID, &item.MessageID, &item.Watermark, &item.Mode, &item.CreatedAt,
			&item.AuthorKind, &item.AuthorID, &item.AuthorName, &item.BodyFormat, &item.Body); err != nil {
			return nil, unavailable()
		}
		item.CreatedAt = item.CreatedAt.UTC()
		out = append(out, item)
	}
	if err := rows.Err(); err != nil {
		return nil, unavailable()
	}
	return out, nil
}

// attachInputsTx delivers arrived new work to in-flight runs on this machine (EX-05).
//
// Only inputs in still-open rounds with a watermark above the run start are handled; new inputs for finished rounds
// belong to a new round and are not appended to the old execution. When the tool does not support appending, inputs
// are marked queued and resumed in order after the current round ends.
func (s *Service) attachInputsTx(ctx context.Context, tx pgx.Tx, m machine.Credential,
	now time.Time) ([]v1.EventEnvelope, error) {
	type activeRun struct {
		ID        string
		TopicID   string
		RobotID   string
		RoundID   string
		Watermark int64
		Tool      string
	}
	rows, err := tx.Query(ctx, `
		SELECT r.id, r.topic_id, r.agent_id, r.round_id, r.input_watermark,
		       coalesce(a.tool, '')
		FROM runs r
		LEFT JOIN run_attempts a ON a.id = r.current_attempt_id
		WHERE r.workspace_id = $1 AND r.machine_id = $2 AND r.state IN ('leased', 'running')
		  AND r.cancel_requested_at IS NULL
		ORDER BY r.created_at
		FOR UPDATE OF r`, m.WorkspaceID, m.MachineID)
	if err != nil {
		return nil, unavailable()
	}
	active := make([]activeRun, 0)
	for rows.Next() {
		var item activeRun
		if err := rows.Scan(&item.ID, &item.TopicID, &item.RobotID, &item.RoundID,
			&item.Watermark, &item.Tool); err != nil {
			rows.Close()
			return nil, unavailable()
		}
		active = append(active, item)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return nil, unavailable()
	}
	rows.Close()

	events := make([]v1.EventEnvelope, 0)
	for _, item := range active {
		candidates, err := s.pendingWorkTx(ctx, tx, m.WorkspaceID, item.TopicID, item.RobotID,
			item.RoundID, item.Watermark)
		if err != nil {
			return nil, err
		}
		mode := v1.InputModeQueued
		if m.SupportsCapability(item.Tool, "append_input") {
			mode = v1.InputModeAppended
		}
		for _, work := range candidates {
			// Delivery is not claiming: the work item stays pending (shown as "pending/delivered").
			// Only consume acknowledgement advances the watermark; unconsumed inputs at run end stay queued for the next run.
			// Recheck pending & non-withdrawn state under FOR SHARE (m -> w order matching WithdrawMessage)
			// so a concurrent withdrawal cannot slip past READ COMMITTED snapshots and be resurrected.
			tag, err := tx.Exec(ctx, `
				INSERT INTO run_inputs (workspace_id, run_id, work_item_id, message_id, watermark, mode, state)
				SELECT $1, $2, w.id, w.trigger_message_id, $4, $5, 'delivered'
				FROM topic_messages m
				JOIN topic_work_items w ON w.trigger_message_id = m.id AND w.workspace_id = m.workspace_id
				WHERE w.workspace_id = $1 AND w.id = $3 AND w.state = 'pending' AND m.withdrawn_at IS NULL
				FOR SHARE OF m, w
				ON CONFLICT (workspace_id, work_item_id) DO UPDATE
				SET run_id = EXCLUDED.run_id, mode = EXCLUDED.mode, state = 'delivered',
				    consumed_at = NULL
				WHERE run_inputs.state = 'requeued'`,
				m.WorkspaceID, item.ID, work.ID, work.InputWatermark, mode)
			if err != nil {
				return nil, v1.NewAPIError(v1.ErrInternal, nil)
			}
			if tag.RowsAffected() == 0 {
				continue
			}
			events = append(events, v1.EventEnvelope{
				WorkspaceID: m.WorkspaceID,
				Type:        v1.EventRunInputAppended,
				Source:      v1.EventSource{Kind: v1.SourceKindSystem, ID: "controlplane"},
				Subject: v1.Subject{TopicID: item.TopicID, RoundID: item.RoundID, RunID: item.ID,
					AgentID: item.RobotID, MessageID: work.TriggerMessageID},
				Causality: v1.Causality{TraceID: uuid.NewString(), CorrelationID: work.SourceEventKey,
					InputWatermark: work.InputWatermark},
				Payload: mustPayload(v1.RunInputAppendedPayload{
					MessageID: work.TriggerMessageID, Mode: mode, Watermark: work.InputWatermark,
				}),
			})
		}
	}
	return events, nil
}

// pendingWorkTx returns new work items deliverable to in-flight runs: same topic, same agent, same open round, newer watermark.
// Read-only, no claiming: delivering to a run is not claiming; ConsumeWork handles consume acknowledgement.
func (s *Service) pendingWorkTx(ctx context.Context, tx pgx.Tx, workspaceID, topicID, agentID,
	roundID string, afterWatermark int64) ([]topic.WorkItem, error) {
	rows, err := tx.Query(ctx, `
		SELECT w.id, w.topic_id, coalesce(w.round_id::text, ''), w.agent_id, w.source_event_key,
		       w.triggers, coalesce(w.trigger_message_id::text, ''), coalesce(w.trigger_handoff_id::text, ''),
		       w.input_watermark, w.origin_user_id, w.state, w.outcome, w.created_at, w.claimed_at, w.completed_at
		FROM topic_work_items w
		JOIN topic_rounds rd ON rd.id = w.round_id AND rd.workspace_id = w.workspace_id
		JOIN topic_messages m ON m.id = w.trigger_message_id AND m.workspace_id = w.workspace_id
		WHERE w.workspace_id = $1 AND w.topic_id = $2 AND w.agent_id = $3
		  AND w.round_id = $4 AND w.state = 'pending' AND w.input_watermark > $5
		  AND w.trigger_message_id IS NOT NULL
		  AND m.withdrawn_at IS NULL
		  AND rd.state = 'open'
		ORDER BY w.input_watermark, w.created_at
		LIMIT 10`, workspaceID, topicID, agentID, roundID, afterWatermark)
	if err != nil {
		return nil, unavailable()
	}
	defer rows.Close()
	out := make([]topic.WorkItem, 0, 4)
	for rows.Next() {
		var item topic.WorkItem
		if err := rows.Scan(&item.ID, &item.TopicID, &item.RoundID, &item.AgentID, &item.SourceEventKey,
			&item.Triggers, &item.TriggerMessageID, &item.TriggerHandoffID, &item.InputWatermark,
			&item.OriginUserID, &item.State, &item.Outcome, &item.CreatedAt, &item.ClaimedAt,
			&item.CompletedAt); err != nil {
			return nil, unavailable()
		}
		item.WorkspaceID = workspaceID
		out = append(out, item)
	}
	if err := rows.Err(); err != nil {
		return nil, unavailable()
	}
	return out, nil
}

// failQueuedRunTx closes a run that has not started: no attempt is created, no retry, and the work item and unconsumed inputs are released.
func (s *Service) failQueuedRunTx(ctx context.Context, tx pgx.Tx, run Run,
	stage, reason, detail string, retryable bool, continueKey string, failedRuns *[]string) error {
	if _, err := tx.Exec(ctx, `
		UPDATE runs SET state = 'failed', failure_stage = $3, failure_reason = $4, failure_detail = $5,
		       retryable = $6, continue_key = $7, current_attempt_id = NULL, updated_at = now()
		WHERE workspace_id = $1 AND id = $2`, run.WorkspaceID, run.ID, stage, reason, detail, retryable, continueKey); err != nil {
		return v1.NewAPIError(v1.ErrInternal, nil)
	}
	if err := s.topics.FailWorkTx(ctx, tx, run.WorkspaceID, run.WorkItemID, false); err != nil {
		return err
	}
	if err := s.requeueInputsTx(ctx, tx, run); err != nil {
		return err
	}
	if failedRuns != nil {
		*failedRuns = append(*failedRuns, run.ID)
	}
	return nil
}

func (s *Service) releaseWorkTx(ctx context.Context, tx pgx.Tx, workspaceID, workID string) error {
	if _, err := tx.Exec(ctx, `
		UPDATE topic_work_items SET state = 'pending', claimed_at = NULL
		WHERE workspace_id = $1 AND id = $2 AND state = 'claimed'`, workspaceID, workID); err != nil {
		return v1.NewAPIError(v1.ErrInternal, nil)
	}
	return nil
}
