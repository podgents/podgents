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
)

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

	inputsForPrompt, err := s.pendingInputs(ctx, tx, m.WorkspaceID, run.ID)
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
	// New attempts use the current effective config version so in-flight inputs are never rewritten.
	if _, err := tx.Exec(ctx, `
		UPDATE runs SET state = 'leased', waiting_reason = '', machine_id = $3, target_slot_id = $8,
		       config_version = $4, attempt_count = $5, current_attempt_id = $6,
		       failure_stage = '', retryable = false, continue_key = '', next_attempt_at = NULL,
		       updated_at = $7
		WHERE workspace_id = $1 AND id = $2`,
		m.WorkspaceID, run.ID, m.MachineID, execution.ConfigVersion, attemptNo, attemptID, now, execution.SlotID); err != nil {
		return nil, events, v1.NewAPIError(v1.ErrInternal, nil)
	}

	leaseInputs, err := s.inputsForLease(ctx, tx, m.WorkspaceID, run.ID)
	if err != nil {
		return nil, events, err
	}

	queuePosition, err := sqlkit.QueryScalar[int](ctx, tx, `
		SELECT count(*)::int FROM topic_work_items
		WHERE workspace_id = $1 AND topic_id = $2 AND agent_id = $3 AND state = 'pending'`,
		run.WorkspaceID, run.TopicID, run.AgentID)
	if err != nil {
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
	execPayload.VirtualDesktop = s.resolveRunVirtualDesktop(ctx, tx, m.WorkspaceID, run.AgentID, m.MachineID)

	browserSession := v1.TopicBrowserSessionName(run.TopicID, run.AgentID)
	if assembled.TopicKind == "bot_home" ||
		(assembled.BotEnabled && assembled.TopicKind != "project_lead" && assembled.TopicKind != "project_task") {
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
	if sqlkit.IsNotFound(err) {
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
func canonicalDirRef(workspaceID, topicID, agentID, workDir string) string {
	base := workspaceID + "/topics/" + topicID + "/agents/" + agentID
	workDir = strings.Trim(strings.TrimSpace(workDir), "/")
	if workDir == "" {
		return base
	}
	return base + "/" + workDir
}

// failQueuedRunTx closes a run that has not started: no attempt is created, no retry, and work/inputs are released.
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
