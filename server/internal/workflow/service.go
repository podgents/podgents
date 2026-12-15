package workflow

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/server/internal/topic"
)

// TextGenerator is the control plane's helper model, used only to decide natural-language
// conditions. It is optional: when disabled, conditions fall back to local phrase rules.
type TextGenerator interface {
	Enabled() bool
	GenerateText(ctx context.Context, systemPrompt, userPrompt string) (string, error)
}

// Options tunes execution for deployments and tests.
type Options struct {
	Logger *slog.Logger
	Now    func() time.Time
	// PollInterval is how often an agent step checks whether its run finished.
	PollInterval time.Duration
	// RunTimeout bounds a whole recipe execution.
	RunTimeout time.Duration
	// SchedulerInterval is the scan cadence for due schedules.
	SchedulerInterval time.Duration
	// MaxConcurrentRuns limits recipes executing at the same time in one control-plane process.
	MaxConcurrentRuns int
	// LeaseTTL is how long one control-plane process holds ownership of a running execution
	// before another instance may resume it after a crash.
	LeaseTTL time.Duration
}

const (
	defaultPollInterval      = 2 * time.Second
	defaultRunTimeout        = 45 * time.Minute
	defaultSchedulerInterval = 15 * time.Second
	defaultMaxConcurrentRuns = 4
	defaultLeaseTTL          = 45 * time.Second
	queuedRecoveryAge        = 30 * time.Second
)

// BotHook bridges bot routine guardrails, slot fallback, and wakeup tracking into workflow execution.
type BotHook interface {
	BeforeScheduledRoutine(ctx context.Context, workspaceID, workflowID, agentID, originUserID, prompt string, now time.Time) (effectiveUserID string, allowed bool, deferUntil *time.Time, err error)
	ResolveRoutineSlot(ctx context.Context, workspaceID, agentID, workflowSlotID string) string
	EnqueueSilentRoutineWork(ctx context.Context, workspaceID, topicID, agentID, originUserID, sourceEventKey, workflowID, prompt, slotID string, link topic.AutomationLink) (topic.WorkItem, error)
	RecordRoutineWakeup(ctx context.Context, workspaceID, agentID, originUserID, workflowID, prompt, slotID, workItemID string) error
}

// Service owns automation definitions, their schedules and execution history.
type Service struct {
	pool           *pgxpool.Pool
	topics         *topic.Service
	llm            TextGenerator
	botHook        BotHook
	opts           Options
	now            func() time.Time
	slots          chan struct{}
	instanceID     string
	mu             sync.Mutex
	shuttingDown   bool
	active         map[string]bool
	wake           map[string]func()
	shutdownCtx    context.Context
	shutdownCancel context.CancelFunc
	wg             sync.WaitGroup
}

// New builds the automation service. topics provides the existing topic/run trigger path;
// llm may be nil or disabled.
func New(pool *pgxpool.Pool, topics *topic.Service, llm TextGenerator, opts Options) *Service {
	if opts.Now == nil {
		opts.Now = func() time.Time { return time.Now().UTC() }
	}
	if opts.PollInterval <= 0 {
		opts.PollInterval = defaultPollInterval
	}
	if opts.RunTimeout <= 0 {
		opts.RunTimeout = defaultRunTimeout
	}
	if opts.SchedulerInterval <= 0 {
		opts.SchedulerInterval = defaultSchedulerInterval
	}
	if opts.MaxConcurrentRuns <= 0 {
		opts.MaxConcurrentRuns = defaultMaxConcurrentRuns
	}
	if opts.LeaseTTL <= 0 {
		opts.LeaseTTL = defaultLeaseTTL
	}
	if opts.Logger == nil {
		opts.Logger = slog.Default()
	}
	shutdownCtx, shutdownCancel := context.WithCancel(context.Background())
	return &Service{
		pool: pool, topics: topics, llm: llm, opts: opts, now: opts.Now,
		slots:          make(chan struct{}, opts.MaxConcurrentRuns),
		instanceID:     uuid.NewString(),
		active:         map[string]bool{},
		wake:           map[string]func(){},
		shutdownCtx:    shutdownCtx,
		shutdownCancel: shutdownCancel,
	}
}

// Shutdown stops in-flight workflow executions without failing their runs and releases their
// leases immediately so a replacement control plane can resume them on startup.
func (s *Service) Shutdown(ctx context.Context) {
	s.mu.Lock()
	s.shuttingDown = true
	s.shutdownCancel()
	s.mu.Unlock()

	done := make(chan struct{})
	go func() {
		s.wg.Wait()
		close(done)
	}()
	select {
	case <-done:
	case <-ctx.Done():
	}
	releaseCtx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if _, err := s.pool.Exec(releaseCtx, `
		UPDATE workflow_runs
		SET lease_owner = '', lease_expires_at = now()
		WHERE lease_owner LIKE $1 AND status = 'running'`, s.instanceID+":%"); err != nil {
		s.logger().Error("workflow_shutdown_lease_release_failed", "error", err)
	}
}

func (s *Service) newLeaseToken() string {
	return s.instanceID + ":" + uuid.NewString()
}

func (s *Service) leaseRenewInterval() time.Duration {
	interval := s.opts.LeaseTTL / 3
	if interval < 100*time.Millisecond {
		interval = 100 * time.Millisecond
	}
	return interval
}

func (s *Service) isShuttingDown() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.shuttingDown
}

func (s *Service) tryAcquireSlot() bool {
	if s.isShuttingDown() {
		return false
	}
	select {
	case s.slots <- struct{}{}:
		if s.isShuttingDown() {
			<-s.slots
			return false
		}
		return true
	default:
		return false
	}
}

func (s *Service) isRunActive(runID string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.active[runID]
}

func (s *Service) tryTrackRun(runID string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.shuttingDown || s.active[runID] {
		return false
	}
	s.active[runID] = true
	s.wg.Add(1)
	return true
}

func (s *Service) untrackRun(runID string) {
	s.mu.Lock()
	delete(s.active, runID)
	wake := s.wake[runID]
	delete(s.wake, runID)
	s.mu.Unlock()
	if wake != nil {
		wake()
	}
	s.wg.Done()
}

func (s *Service) launchExecute(runID, workflowID, workspaceID string) {
	if !s.tryTrackRun(runID) {
		return
	}
	go func() {
		defer s.untrackRun(runID)
		s.execute(runID, workflowID, workspaceID)
	}()
}

// launchResume runs an already-claimed, slot-holding resumption in a tracked goroutine.
func (s *Service) launchResume(runID, workflowID, workspaceID, leaseToken string) {
	if !s.tryTrackRun(runID) {
		s.releaseLease(runID, leaseToken)
		<-s.slots
		return
	}
	go func() {
		defer s.untrackRun(runID)
		defer func() { <-s.slots }()
		s.resumeWithSlot(runID, workflowID, workspaceID, leaseToken)
	}()
}

// SetClock fixes the clock for tests.
func (s *Service) SetClock(now func() time.Time) { s.now = now; s.opts.Now = now }

// SetBotHook injects bot lifecycle callbacks for bot-bound routines.
func (s *Service) SetBotHook(hook BotHook) { s.botHook = hook }

// ScanDue runs one synchronous pass over due scheduled workflows.
func (s *Service) ScanDue(ctx context.Context) error { return s.scanDue(ctx) }

func (s *Service) logger() *slog.Logger { return s.opts.Logger }

type rowScanner interface {
	Scan(dest ...any) error
}

func (s *Service) requireMember(ctx context.Context, workspaceID, userID string) error {
	var role string
	err := s.pool.QueryRow(ctx, `
		SELECT role FROM workspace_members
		WHERE workspace_id = $1 AND user_id = $2 AND removed_at IS NULL`,
		workspaceID, userID).Scan(&role)
	if errors.Is(err, pgx.ErrNoRows) {
		return v1.NewAPIError(v1.ErrWorkspaceScope, nil)
	}
	if err != nil {
		return unavailable()
	}
	return nil
}

// canManage follows work-group rules: the creator or an administrator can edit, run or delete.
func (s *Service) canManage(ctx context.Context, workspaceID, workflowID, userID string) (bool, error) {
	if _, err := uuid.Parse(workflowID); err != nil {
		return false, notFound()
	}
	var createdBy, role string
	err := s.pool.QueryRow(ctx, `
		SELECT w.created_by::text, m.role
		FROM workflows w
		JOIN workspace_members m ON m.workspace_id = w.workspace_id AND m.user_id = $3 AND m.removed_at IS NULL
		WHERE w.workspace_id = $1 AND w.id = $2 AND w.deleted_at IS NULL`,
		workspaceID, workflowID, userID).Scan(&createdBy, &role)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, notFound()
	}
	if err != nil {
		return false, unavailable()
	}
	return createdBy == userID || role == "admin" || role == "superadmin", nil
}

func (s *Service) canManageGroup(ctx context.Context, workspaceID, groupID, userID string) error {
	var createdBy, role string
	err := s.pool.QueryRow(ctx, `
		SELECT g.created_by::text, m.role
		FROM work_groups g
		JOIN workspace_members m ON m.workspace_id = g.workspace_id AND m.user_id = $3 AND m.removed_at IS NULL
		WHERE g.workspace_id = $1 AND g.id = $2 AND g.deleted_at IS NULL`,
		workspaceID, groupID, userID).Scan(&createdBy, &role)
	if errors.Is(err, pgx.ErrNoRows) {
		return notFound()
	}
	if err != nil {
		return unavailable()
	}
	if createdBy != userID && role != "admin" && role != "superadmin" {
		return forbidden("not_group_manager")
	}
	return nil
}

// validateAgents ensures single-agent steps reference an enabled agent the creator may use.
func (s *Service) validateAgents(ctx context.Context, workspaceID, userID string, steps []Step) error {
	ids := map[string]bool{}
	var walk func([]Step)
	walk = func(items []Step) {
		for _, step := range items {
			if (step.Kind == StepAgent || step.Kind == StepHandoff) && step.AgentID != "" {
				ids[step.AgentID] = true
			}
			walk(step.TrueSteps)
			walk(step.FalseSteps)
			walk(step.Body)
		}
	}
	walk(steps)
	if len(ids) == 0 {
		return nil
	}
	list := make([]string, 0, len(ids))
	for id := range ids {
		list = append(list, id)
	}
	rows, err := s.pool.Query(ctx, `
		SELECT id::text FROM agents
		WHERE workspace_id = $1 AND id = ANY($2::text[]::uuid[]) AND deleted_at IS NULL AND enabled
		  AND (visibility = 'public' OR created_by = $3)`, workspaceID, list, userID)
	if err != nil {
		return unavailable()
	}
	defer rows.Close()
	found := map[string]bool{}
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return unavailable()
		}
		found[id] = true
	}
	if rows.Err() != nil {
		return unavailable()
	}
	for id := range ids {
		if !found[id] {
			return v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{
				"field": "steps", "reason": "agent_unavailable", "agent_id": id,
			})
		}
	}
	return nil
}

// validateGroupTargets keeps fixed agent steps and handoff choices inside the
// group roster captured by the recipe. Rule-driven steps are checked at runtime.
func (s *Service) validateGroupTargets(ctx context.Context, workspaceID, groupID string, steps []Step) error {
	rows, err := s.pool.Query(ctx, `
		SELECT gm.agent_id::text
		FROM work_group_members gm
		JOIN agents a ON a.id = gm.agent_id AND a.workspace_id = gm.workspace_id AND a.deleted_at IS NULL
		WHERE gm.workspace_id = $1 AND gm.group_id = $2`, workspaceID, groupID)
	if err != nil {
		return unavailable()
	}
	defer rows.Close()
	member := map[string]bool{}
	for rows.Next() {
		var agentID string
		if err := rows.Scan(&agentID); err != nil {
			return unavailable()
		}
		member[agentID] = true
	}
	if rows.Err() != nil {
		return unavailable()
	}
	var walk func([]Step) error
	walk = func(items []Step) error {
		for _, step := range items {
			fixed := (step.Kind == StepAgent && (step.Target == TargetFixed ||
				(step.Target == TargetRule && step.AgentID != ""))) ||
				(step.Kind == StepHandoff && step.AgentID != "")
			if fixed && !member[step.AgentID] {
				return v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{
					"field": "steps", "reason": "handoff_target_not_in_roster", "agent_id": step.AgentID,
				})
			}
			if err := walk(step.TrueSteps); err != nil {
				return err
			}
			if err := walk(step.FalseSteps); err != nil {
				return err
			}
			if err := walk(step.Body); err != nil {
				return err
			}
		}
		return nil
	}
	return walk(steps)
}

const workflowColumns = `
	w.id::text, w.workspace_id::text, coalesce(w.work_group_id::text, ''), coalesce(g.name, ''),
	coalesce(w.bot_agent_id::text, ''), coalesce(w.target_topic_id::text, ''), w.silent_on_no_reply, w.slot_id,
	w.name, w.description, w.icon, w.color, w.enabled, w.hide_topic, w.trigger, w.steps,
	w.next_run_at, w.last_run_at, w.created_by::text, w.created_at, w.updated_at, w.version, w.archived_at`

const workflowSummaryColumns = `
	w.id::text, w.workspace_id::text, coalesce(w.work_group_id::text, ''), coalesce(g.name, ''),
	coalesce(w.bot_agent_id::text, ''), coalesce(w.target_topic_id::text, ''), w.silent_on_no_reply, w.slot_id,
	w.name, w.description, w.icon, w.color, w.enabled, w.hide_topic, w.trigger, w.steps,
	w.next_run_at, r.run_at, w.created_by::text, w.created_at, w.updated_at, w.version, w.archived_at,
	coalesce(r.status, ''),
	(SELECT count(*) FROM workflow_runs wr
	  WHERE wr.workspace_id = w.workspace_id AND wr.workflow_id = w.id)`

const workflowSummaryFrom = `
	FROM workflows w
	LEFT JOIN work_groups g ON g.id = w.work_group_id AND g.workspace_id = w.workspace_id
	LEFT JOIN LATERAL (
		SELECT ` + runStatus + ` AS status, coalesce(started_at, created_at) AS run_at
		FROM workflow_runs
		WHERE workspace_id = w.workspace_id AND workflow_id = w.id
		ORDER BY created_at DESC LIMIT 1
	) r ON true`

const workflowDefinitionJSON = `
	jsonb_build_object(
		'name', w.name,
		'work_group_id', coalesce(w.work_group_id::text, ''),
		'bot_agent_id', coalesce(w.bot_agent_id::text, ''),
		'target_topic_id', coalesce(w.target_topic_id::text, ''),
		'silent_on_no_reply', w.silent_on_no_reply,
		'slot_id', w.slot_id,
		'hide_topic', w.hide_topic,
		'steps', w.steps
	)`

func scanWorkflow(row rowScanner) (Workflow, error) {
	var item Workflow
	var triggerRaw, stepsRaw []byte
	err := row.Scan(&item.ID, &item.WorkspaceID, &item.WorkGroupID, &item.WorkGroupName,
		&item.BotAgentID, &item.TargetTopicID, &item.SilentOnNoReply, &item.SlotID,
		&item.Name, &item.Description, &item.Icon, &item.Color, &item.Enabled, &item.HideTopic, &triggerRaw, &stepsRaw,
		&item.NextRunAt, &item.LastRunAt, &item.CreatedBy, &item.CreatedAt, &item.UpdatedAt, &item.Version,
		&item.ArchivedAt)
	if err != nil {
		return Workflow{}, err
	}
	if len(triggerRaw) > 0 {
		if err := json.Unmarshal(triggerRaw, &item.Trigger); err != nil {
			return Workflow{}, err
		}
	}
	steps, err := decodeSteps(stepsRaw)
	if err != nil {
		return Workflow{}, err
	}
	item.Steps = steps
	item.CreatedAt = item.CreatedAt.UTC()
	item.UpdatedAt = item.UpdatedAt.UTC()
	item.NextRunAt = utcPtr(item.NextRunAt)
	item.LastRunAt = utcPtr(item.LastRunAt)
	item.ArchivedAt = utcPtr(item.ArchivedAt)
	return item, nil
}

func utcPtr(value *time.Time) *time.Time {
	if value == nil {
		return nil
	}
	utc := value.UTC()
	return &utc
}

// List returns workspace recipes, optionally narrowed to one work group. Archived recipes are
// one list of their own: the default list only carries recipes in use.
func (s *Service) List(ctx context.Context, workspaceID, viewerID, groupID string, archived bool) ([]Workflow, error) {
	return s.ListFiltered(ctx, workspaceID, viewerID, groupID, "", archived)
}

// ListFiltered returns workspace recipes narrowed by optional work group and bot agent filters.
func (s *Service) ListFiltered(ctx context.Context, workspaceID, viewerID, groupID, botAgentID string, archived bool) ([]Workflow, error) {
	if err := s.requireMember(ctx, workspaceID, viewerID); err != nil {
		return nil, err
	}
	args := []any{workspaceID}
	filter := ""
	if groupID != "" {
		if _, err := uuid.Parse(groupID); err != nil {
			return nil, invalid("work_group_id", "invalid_uuid")
		}
		args = append(args, groupID)
		filter += ` AND w.work_group_id = $` + strconv.Itoa(len(args))
	}
	if botAgentID != "" {
		if _, err := uuid.Parse(botAgentID); err != nil {
			return nil, invalid("bot_agent_id", "invalid_uuid")
		}
		args = append(args, botAgentID)
		filter += ` AND w.bot_agent_id = $` + strconv.Itoa(len(args))
	}
	if archived {
		filter += ` AND w.archived_at IS NOT NULL`
	} else {
		filter += ` AND w.archived_at IS NULL`
	}
	rows, err := s.pool.Query(ctx, `
		SELECT `+workflowSummaryColumns+workflowSummaryFrom+`
		WHERE w.workspace_id = $1 AND w.deleted_at IS NULL`+filter+`
		ORDER BY w.created_at DESC`, args...)
	if err != nil {
		return nil, unavailable()
	}
	defer rows.Close()
	items := make([]Workflow, 0)
	for rows.Next() {
		item, err := scanWorkflowWithStatus(rows)
		if err != nil {
			return nil, unavailable()
		}
		items = append(items, item)
	}
	if rows.Err() != nil {
		return nil, unavailable()
	}
	return items, nil
}

// scanWorkflowWithStatus reads a workflow row along with its latest run status and total run count.
func scanWorkflowWithStatus(row rowScanner) (Workflow, error) {
	var item Workflow
	var triggerRaw, stepsRaw []byte
	err := row.Scan(&item.ID, &item.WorkspaceID, &item.WorkGroupID, &item.WorkGroupName,
		&item.BotAgentID, &item.TargetTopicID, &item.SilentOnNoReply, &item.SlotID,
		&item.Name, &item.Description, &item.Icon, &item.Color, &item.Enabled, &item.HideTopic, &triggerRaw, &stepsRaw,
		&item.NextRunAt, &item.LastRunAt, &item.CreatedBy, &item.CreatedAt, &item.UpdatedAt, &item.Version,
		&item.ArchivedAt, &item.LastRunStatus, &item.RunCount)
	if err != nil {
		return Workflow{}, err
	}
	if len(triggerRaw) > 0 {
		if err := json.Unmarshal(triggerRaw, &item.Trigger); err != nil {
			return Workflow{}, err
		}
	}
	steps, err := decodeSteps(stepsRaw)
	if err != nil {
		return Workflow{}, err
	}
	item.Steps = steps
	item.CreatedAt = item.CreatedAt.UTC()
	item.UpdatedAt = item.UpdatedAt.UTC()
	item.NextRunAt = utcPtr(item.NextRunAt)
	item.LastRunAt = utcPtr(item.LastRunAt)
	item.ArchivedAt = utcPtr(item.ArchivedAt)
	return item, nil
}

// Get returns one recipe visible to the workspace member.
func (s *Service) Get(ctx context.Context, workspaceID, workflowID, viewerID string) (Workflow, error) {
	if err := s.requireMember(ctx, workspaceID, viewerID); err != nil {
		return Workflow{}, err
	}
	if _, err := uuid.Parse(workflowID); err != nil {
		return Workflow{}, notFound()
	}
	item, err := scanWorkflowWithStatus(s.pool.QueryRow(ctx, `
		SELECT `+workflowSummaryColumns+workflowSummaryFrom+`
		WHERE w.workspace_id = $1 AND w.id = $2 AND w.deleted_at IS NULL`,
		workspaceID, workflowID))
	if errors.Is(err, pgx.ErrNoRows) {
		return Workflow{}, notFound()
	}
	if err != nil {
		return Workflow{}, unavailable()
	}
	return item, nil
}

// Create stores a recipe and computes its first scheduled occurrence.
func (s *Service) Create(ctx context.Context, workspaceID, userID string, in Write) (Workflow, error) {
	if err := s.requireMember(ctx, workspaceID, userID); err != nil {
		return Workflow{}, err
	}
	in.WorkGroupID = strings.TrimSpace(in.WorkGroupID)
	if in.WorkGroupID != "" {
		if _, err := uuid.Parse(in.WorkGroupID); err != nil {
			return Workflow{}, invalid("work_group_id", "invalid_uuid")
		}
		if err := s.canManageGroup(ctx, workspaceID, in.WorkGroupID, userID); err != nil {
			return Workflow{}, err
		}
	}
	if in.Trigger.Kind == TriggerEvent && in.WorkGroupID == "" {
		return Workflow{}, invalid("work_group_id", "event_requires_group")
	}
	silentOnNoReply, err := s.validateBotAndTarget(ctx, workspaceID, userID, &in)
	if err != nil {
		return Workflow{}, err
	}
	fillBotStepAgents(in.Steps, in.BotAgentID)
	next, err := normalizeWrite(&in, s.now(), in.WorkGroupID != "")
	if err != nil {
		return Workflow{}, err
	}
	if err := s.validateAgents(ctx, workspaceID, userID, in.Steps); err != nil {
		return Workflow{}, err
	}
	if in.WorkGroupID != "" {
		if err := s.validateGroupTargets(ctx, workspaceID, in.WorkGroupID, in.Steps); err != nil {
			return Workflow{}, err
		}
	}
	triggerRaw, _ := json.Marshal(in.Trigger)
	stepsRaw, _ := json.Marshal(in.Steps)
	var id string
	err = s.pool.QueryRow(ctx, `
		INSERT INTO workflows (
			workspace_id, work_group_id, bot_agent_id, target_topic_id, silent_on_no_reply, slot_id,
			name, description, icon, color, enabled, hide_topic, trigger, steps,
			next_run_at, created_by
		) VALUES (
			$1, NULLIF($2,'')::uuid, NULLIF($3,'')::uuid, NULLIF($4,'')::uuid, $5, $6,
			$7, $8, $9, $10, $11, $12, $13, $14, $15, $16
		)
		RETURNING id::text`,
		workspaceID, in.WorkGroupID, in.BotAgentID, in.TargetTopicID, silentOnNoReply, in.SlotID,
		in.Name, in.Description, in.Icon, in.Color, in.Enabled, in.HideTopic,
		triggerRaw, stepsRaw, next, userID).Scan(&id)
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && pgErr.Code == "23505" {
		return Workflow{}, conflict("workflow_name_exists")
	}
	if err != nil {
		return Workflow{}, unavailable()
	}
	return s.Get(ctx, workspaceID, id, userID)
}

// Update fully replaces a recipe, its schedule and its steps.
func (s *Service) Update(ctx context.Context, workspaceID, workflowID, userID string, in Write, ifMatch *int) (Workflow, error) {
	if err := s.requireMember(ctx, workspaceID, userID); err != nil {
		return Workflow{}, err
	}
	manage, err := s.canManage(ctx, workspaceID, workflowID, userID)
	if err != nil {
		return Workflow{}, err
	}
	if !manage {
		return Workflow{}, forbidden("not_workflow_manager")
	}
	in.WorkGroupID = strings.TrimSpace(in.WorkGroupID)
	if in.WorkGroupID != "" {
		if _, err := uuid.Parse(in.WorkGroupID); err != nil {
			return Workflow{}, invalid("work_group_id", "invalid_uuid")
		}
		if err := s.canManageGroup(ctx, workspaceID, in.WorkGroupID, userID); err != nil {
			return Workflow{}, err
		}
	}
	if in.Trigger.Kind == TriggerEvent && in.WorkGroupID == "" {
		return Workflow{}, invalid("work_group_id", "event_requires_group")
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return Workflow{}, unavailable()
	}
	defer func() { _ = tx.Rollback(ctx) }()
	var current int
	if err := tx.QueryRow(ctx, `SELECT version FROM workflows
		WHERE workspace_id = $1 AND id = $2 AND deleted_at IS NULL FOR UPDATE`,
		workspaceID, workflowID).Scan(&current); err != nil {
		return Workflow{}, notFound()
	}
	if ifMatch != nil && *ifMatch != current {
		return Workflow{}, v1.NewAPIError(v1.ErrPrecondition, map[string]any{"expected": *ifMatch, "actual": current})
	}
	silentOnNoReply, err := s.validateBotAndTarget(ctx, workspaceID, userID, &in)
	if err != nil {
		return Workflow{}, err
	}
	fillBotStepAgents(in.Steps, in.BotAgentID)
	next, err := normalizeWrite(&in, s.now(), in.WorkGroupID != "")
	if err != nil {
		return Workflow{}, err
	}
	if err := s.validateAgents(ctx, workspaceID, userID, in.Steps); err != nil {
		return Workflow{}, err
	}
	if in.WorkGroupID != "" {
		if err := s.validateGroupTargets(ctx, workspaceID, in.WorkGroupID, in.Steps); err != nil {
			return Workflow{}, err
		}
	}
	triggerRaw, _ := json.Marshal(in.Trigger)
	stepsRaw, _ := json.Marshal(in.Steps)
	_, err = tx.Exec(ctx, `
		UPDATE workflows SET
			work_group_id = NULLIF($3,'')::uuid,
			bot_agent_id = NULLIF($4,'')::uuid,
			target_topic_id = NULLIF($5,'')::uuid,
			silent_on_no_reply = $6,
			slot_id = $7,
			name = $8, description = $9, icon = $10,
			color = $11, enabled = $12, hide_topic = $13, trigger = $14, steps = $15, next_run_at = $16,
			version = version + 1, updated_at = now()
		WHERE workspace_id = $1 AND id = $2`,
		workspaceID, workflowID, in.WorkGroupID, in.BotAgentID, in.TargetTopicID, silentOnNoReply, in.SlotID,
		in.Name, in.Description, in.Icon,
		in.Color, in.Enabled, in.HideTopic, triggerRaw, stepsRaw, next)
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && pgErr.Code == "23505" {
		return Workflow{}, conflict("workflow_name_exists")
	}
	if err != nil {
		return Workflow{}, unavailable()
	}
	if err := tx.Commit(ctx); err != nil {
		return Workflow{}, unavailable()
	}
	return s.Get(ctx, workspaceID, workflowID, userID)
}

// Delete soft-deletes a recipe and cancels its queued or running executions.
func (s *Service) Delete(ctx context.Context, workspaceID, workflowID, userID string) error {
	if err := s.requireMember(ctx, workspaceID, userID); err != nil {
		return err
	}
	manage, err := s.canManage(ctx, workspaceID, workflowID, userID)
	if err != nil {
		return err
	}
	if !manage {
		return forbidden("not_workflow_manager")
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return unavailable()
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if _, err := tx.Exec(ctx, `UPDATE workflows
		SET deleted_at = now(), enabled = false, next_run_at = NULL, version = version + 1
		WHERE workspace_id = $1 AND id = $2 AND deleted_at IS NULL`, workspaceID, workflowID); err != nil {
		return unavailable()
	}
	if _, err := tx.Exec(ctx, `UPDATE workflow_runs
		SET status = 'cancelled', finished_at = now(), lease_owner = '', lease_expires_at = NULL
		WHERE workspace_id = $1 AND workflow_id = $2 AND status IN ('queued', 'running')`,
		workspaceID, workflowID); err != nil {
		return unavailable()
	}
	if _, err := tx.Exec(ctx, `UPDATE workflow_run_steps g
		SET status = CASE WHEN g.status = 'running' THEN 'skipped' ELSE g.status END,
		    output = CASE WHEN g.status = 'running' THEN '' ELSE g.output END,
		    finished_at = r.finished_at
		FROM workflow_runs r WHERE g.run_id = r.id AND r.workspace_id = $1 AND r.workflow_id = $2
		  AND r.status = 'cancelled' AND g.finished_at IS NULL AND g.kind = 'human_gate'`, workspaceID, workflowID); err != nil {
		return unavailable()
	}
	// Work the recipe already queued stops with it; otherwise deleting the automation still leaves
	// its requests waiting for a free machine, and they start hours later as if it had fired again.
	if _, err := s.topics.CancelWorkflowWorkTx(ctx, tx, workspaceID, workflowID); err != nil {
		return unavailable()
	}
	if err := tx.Commit(ctx); err != nil {
		return unavailable()
	}
	return nil
}

// SetArchived archives a recipe or restores it. Archiving stops the schedule and cancels work the
// recipe already queued but never started; the definition, runs and group binding stay, and a
// restore comes back disabled so it never starts firing on its own.
func (s *Service) SetArchived(ctx context.Context, workspaceID, workflowID, userID string, archived bool) (Workflow, error) {
	if err := s.requireMember(ctx, workspaceID, userID); err != nil {
		return Workflow{}, err
	}
	manage, err := s.canManage(ctx, workspaceID, workflowID, userID)
	if err != nil {
		return Workflow{}, err
	}
	if !manage {
		return Workflow{}, forbidden("not_workflow_manager")
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return Workflow{}, unavailable()
	}
	defer func() { _ = tx.Rollback(ctx) }()
	var archivedAt any
	if archived {
		archivedAt = s.now()
	}
	// Archiving stops the schedule; restoring keeps the recipe disabled until someone turns it back on.
	tag, err := tx.Exec(ctx, `
		UPDATE workflows
		SET archived_at = CASE WHEN $3::boolean THEN COALESCE(archived_at, $4::timestamptz) ELSE NULL END,
		    enabled = CASE WHEN $3::boolean THEN false ELSE enabled END,
		    next_run_at = CASE WHEN $3::boolean THEN NULL ELSE next_run_at END,
		    version = version + 1,
		    updated_at = now()
		WHERE workspace_id = $1 AND id = $2 AND deleted_at IS NULL`,
		workspaceID, workflowID, archived, archivedAt)
	if err != nil {
		return Workflow{}, unavailable()
	}
	if tag.RowsAffected() == 0 {
		return Workflow{}, notFound()
	}
	// Archiving also drops the work this recipe queued and never started: those requests would
	// otherwise sit on the machine's queue and begin long after the schedule was stopped.
	if archived {
		if _, err := s.topics.CancelWorkflowWorkTx(ctx, tx, workspaceID, workflowID); err != nil {
			return Workflow{}, unavailable()
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return Workflow{}, unavailable()
	}
	return s.Get(ctx, workspaceID, workflowID, userID)
}

// RunNow queues a manual execution. The HTTP request returns immediately; the engine runs
// in the background and streams progress through the run record.
func (s *Service) RunNow(ctx context.Context, workspaceID, workflowID, userID string) (Run, error) {
	if err := s.requireMember(ctx, workspaceID, userID); err != nil {
		return Run{}, err
	}
	manage, err := s.canManage(ctx, workspaceID, workflowID, userID)
	if err != nil {
		return Run{}, err
	}
	if !manage {
		return Run{}, forbidden("not_workflow_manager")
	}
	var archived, groupArchived bool
	if err := s.pool.QueryRow(ctx, `
		SELECT w.archived_at IS NOT NULL,
		       EXISTS (SELECT 1 FROM work_groups g
		               WHERE g.id = w.work_group_id AND g.workspace_id = w.workspace_id
		                 AND g.archived_at IS NOT NULL)
		FROM workflows w
		WHERE w.workspace_id = $1 AND w.id = $2 AND w.deleted_at IS NULL`,
		workspaceID, workflowID).Scan(&archived, &groupArchived); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return Run{}, notFound()
		}
		return Run{}, unavailable()
	}
	if archived {
		return Run{}, conflict("workflow_archived")
	}
	if groupArchived {
		return Run{}, conflict("work_group_archived")
	}
	run, err := s.createRun(ctx, workspaceID, workflowID, "manual", userID)
	if err != nil {
		return Run{}, err
	}
	s.launchExecute(run.ID, workflowID, workspaceID)
	return run, nil
}

func (s *Service) createRun(ctx context.Context, workspaceID, workflowID, trigger, userID string) (Run, error) {
	var run Run
	var definition []byte
	err := s.pool.QueryRow(ctx, `
		INSERT INTO workflow_runs (workspace_id, workflow_id, status, trigger, created_by, definition_version, definition)
		SELECT $1, $2, 'queued', $3, $4, w.version, `+workflowDefinitionJSON+`
		FROM workflows w
		WHERE w.workspace_id = $1 AND w.id = $2 AND w.deleted_at IS NULL
		RETURNING id::text, workspace_id::text, workflow_id::text, status, trigger,
		          input, output, error, coalesce(topic_id::text, ''), coalesce(created_by::text, ''),
		          definition_version, definition, created_at, started_at, finished_at`,
		workspaceID, workflowID, trigger, userID).Scan(&run.ID, &run.WorkspaceID, &run.WorkflowID,
		&run.Status, &run.Trigger, &run.Input, &run.Output, &run.Error, &run.TopicID,
		&run.CreatedBy, &run.DefinitionVersion, &definition, &run.CreatedAt,
		&run.StartedAt, &run.FinishedAt)
	if err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "23505" {
			return Run{}, conflict("workflow_run_active")
		}
		if errors.Is(err, pgx.ErrNoRows) {
			return Run{}, notFound()
		}
		return Run{}, unavailable()
	}
	_, _ = s.pool.Exec(ctx, `UPDATE workflows SET last_run_at = now() WHERE workspace_id = $1 AND id = $2`,
		workspaceID, workflowID)
	run.Definition = definition
	run.CreatedAt = run.CreatedAt.UTC()
	run.StartedAt = utcPtr(run.StartedAt)
	run.FinishedAt = utcPtr(run.FinishedAt)
	return run, nil
}

// ListRuns returns recent executions newest first, without per-step traces.
func (s *Service) ListRuns(ctx context.Context, workspaceID, workflowID, viewerID string, limit int) ([]Run, error) {
	if err := s.requireMember(ctx, workspaceID, viewerID); err != nil {
		return nil, err
	}
	if _, err := s.Get(ctx, workspaceID, workflowID, viewerID); err != nil {
		return nil, err
	}
	if limit <= 0 || limit > 50 {
		limit = 20
	}
	rows, err := s.pool.Query(ctx, `
		SELECT id::text, workspace_id::text, workflow_id::text, `+runStatus+`, trigger,
		       input, output, error, coalesce(topic_id::text, ''), coalesce(created_by::text, ''),
		       definition_version, '{}'::jsonb, created_at, started_at, finished_at
		FROM workflow_runs
		WHERE workspace_id = $1 AND workflow_id = $2
		  AND `+gateVisible+`
		ORDER BY created_at DESC LIMIT $3`, workspaceID, workflowID, limit, viewerID)
	if err != nil {
		return nil, unavailable()
	}
	defer rows.Close()
	items := make([]Run, 0)
	for rows.Next() {
		item, err := scanRun(rows)
		if err != nil {
			return nil, unavailable()
		}
		items = append(items, item)
	}
	if rows.Err() != nil {
		return nil, unavailable()
	}
	return items, nil
}

// GetRun returns one execution with its step trace.
func (s *Service) GetRun(ctx context.Context, workspaceID, workflowID, runID, viewerID string) (Run, error) {
	return s.getRun(ctx, workspaceID, workflowID, runID, viewerID, nil)
}

func (s *Service) getRun(ctx context.Context, workspaceID, workflowID, runID, viewerID string, limit *int) (Run, error) {
	if err := s.requireMember(ctx, workspaceID, viewerID); err != nil {
		return Run{}, err
	}
	if _, err := uuid.Parse(workflowID); err != nil {
		return Run{}, notFound()
	}
	if _, err := uuid.Parse(runID); err != nil {
		return Run{}, notFound()
	}
	// Read access, status and trace against one snapshot. A card or its answer
	// can commit between the two queries.
	tx, err := s.pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly})
	if err != nil {
		return Run{}, unavailable()
	}
	defer func() { _ = tx.Rollback(ctx) }()
	run, err := scanRun(tx.QueryRow(ctx, `
		SELECT id::text, workspace_id::text, workflow_id::text, `+runStatus+`, trigger,
		       input, output, error, coalesce(topic_id::text, ''), coalesce(created_by::text, ''),
		       definition_version, CASE WHEN $5 THEN definition ELSE '{}'::jsonb END, created_at, started_at, finished_at
		FROM workflow_runs
		WHERE workspace_id = $1 AND workflow_id = $2 AND id = $3 AND `+gateVisible, workspaceID, workflowID, runID, viewerID, limit != nil))
	if errors.Is(err, pgx.ErrNoRows) {
		return Run{}, notFound()
	}
	if err != nil {
		return Run{}, unavailable()
	}
	rows, err := tx.Query(ctx, `
		SELECT id::text, step_id, parent_step_id, kind, status, iteration, input, output, error,
		       coalesce(decision_id::text, ''), created_at, started_at, finished_at
		FROM workflow_run_steps
		WHERE workspace_id = $1 AND run_id = $2
		ORDER BY created_at LIMIT $3`, workspaceID, runID, limit)
	if err != nil {
		return Run{}, unavailable()
	}
	defer rows.Close()
	run.Steps = make([]RunStep, 0)
	for rows.Next() {
		var step RunStep
		if err := rows.Scan(&step.ID, &step.StepID, &step.ParentStepID, &step.Kind, &step.Status,
			&step.Iteration, &step.Input, &step.Output, &step.Error, &step.DecisionID, &step.CreatedAt,
			&step.StartedAt, &step.FinishedAt); err != nil {
			return Run{}, unavailable()
		}
		step.CreatedAt = step.CreatedAt.UTC()
		step.StartedAt = utcPtr(step.StartedAt)
		step.FinishedAt = utcPtr(step.FinishedAt)
		if step.Kind == StepHumanGate {
			step.readGate()
		}
		run.Steps = append(run.Steps, step)
	}
	if rows.Err() != nil {
		return Run{}, unavailable()
	}
	return run, nil
}

func scanRun(row rowScanner) (Run, error) {
	var item Run
	var definition []byte
	if err := row.Scan(&item.ID, &item.WorkspaceID, &item.WorkflowID, &item.Status, &item.Trigger,
		&item.Input, &item.Output, &item.Error, &item.TopicID, &item.CreatedBy,
		&item.DefinitionVersion, &definition, &item.CreatedAt,
		&item.StartedAt, &item.FinishedAt); err != nil {
		return Run{}, err
	}
	item.Definition = definition
	item.CreatedAt = item.CreatedAt.UTC()
	item.StartedAt = utcPtr(item.StartedAt)
	item.FinishedAt = utcPtr(item.FinishedAt)
	return item, nil
}

// StartScheduler runs the schedule scanner until the context ends. Only one scanner should be
// started per process; row locks make additional instances safe but unnecessary.
func (s *Service) StartScheduler(ctx context.Context, interval time.Duration) {
	if interval <= 0 {
		interval = s.opts.SchedulerInterval
	}
	s.reconcileInterrupted(ctx)
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			if err := s.scanDue(ctx); err != nil {
				s.logger().Error("workflow_schedule_scan_failed", "error", err)
			}
			s.reconcileInterrupted(ctx)
		}
	}
}

// reconcileInterrupted resumes runs whose owner process exited while budget remains, and
// concludes runs that detached or exhausted their budget. Queued runs stranded by a restart
// before execution began are also re-dispatched.
func (s *Service) reconcileInterrupted(ctx context.Context) {
	s.resumeOrphanedRuns(ctx)

	grace := s.opts.RunTimeout + 5*time.Minute
	rows, err := s.pool.Query(ctx, `
		SELECT workspace_id::text, id::text FROM workflow_runs
		WHERE status = 'running'
		  AND (
		      (detached_at IS NOT NULL AND (lease_expires_at IS NULL OR lease_expires_at <= now()))
		      OR (lease_expires_at IS NOT NULL AND lease_expires_at <= now()
		          AND `+budgetStart+` <= now() - make_interval(secs => $1))
		      OR (lease_expires_at IS NULL AND NOT `+waitingGate+` AND `+budgetStart+` < now() - make_interval(secs => $2))
		  )
		ORDER BY started_at LIMIT 20`, s.opts.RunTimeout.Seconds(), grace.Seconds())
	if err != nil {
		s.logger().Error("workflow_run_recovery_failed", "error", err)
		return
	}
	type orphan struct{ workspaceID, runID string }
	orphans := make([]orphan, 0, 20)
	for rows.Next() {
		var item orphan
		if err := rows.Scan(&item.workspaceID, &item.runID); err != nil {
			rows.Close()
			s.logger().Error("workflow_run_recovery_failed", "error", err)
			return
		}
		orphans = append(orphans, item)
	}
	rows.Close()
	for _, item := range orphans {
		s.settleInterrupted(ctx, item.workspaceID, item.runID)
	}
	if _, err := s.pool.Exec(ctx, `
		UPDATE workflow_runs
		SET status = 'failed', error = 'run_never_started', finished_at = now(),
		    lease_owner = '', lease_expires_at = NULL
		WHERE status = 'queued' AND started_at IS NULL AND created_at < now() - interval '1 hour'`); err != nil {
		s.logger().Error("workflow_queue_recovery_failed", "error", err)
	}
	s.resumeOrphanedQueued(ctx)
}

// resumeOrphanedRuns claims running workflow executions whose lease expired while time
// remains in their RunTimeout budget and resumes them from persisted step state. A
// concurrency slot is acquired before claiming the lease so a full pool never leaves a
// claimed lease unrenewed while waiting for capacity.
func (s *Service) resumeOrphanedRuns(ctx context.Context) {
	if s.isShuttingDown() {
		return
	}
	rows, err := s.pool.Query(ctx, `
		SELECT workspace_id::text, workflow_id::text, id::text
		FROM workflow_runs
		WHERE status = 'running'
		  AND detached_at IS NULL
		  AND lease_expires_at IS NOT NULL
		  AND lease_expires_at <= now()
		  AND `+budgetStart+` > now() - make_interval(secs => $1)
		ORDER BY started_at LIMIT 20`, s.opts.RunTimeout.Seconds())
	if err != nil {
		s.logger().Error("workflow_run_resume_scan_failed", "error", err)
		return
	}
	type candidate struct{ workspaceID, workflowID, runID string }
	candidates := make([]candidate, 0, 20)
	for rows.Next() {
		var item candidate
		if err := rows.Scan(&item.workspaceID, &item.workflowID, &item.runID); err != nil {
			rows.Close()
			s.logger().Error("workflow_run_resume_scan_failed", "error", err)
			return
		}
		candidates = append(candidates, item)
	}
	rows.Close()
	for _, item := range candidates {
		if s.isRunActive(item.runID) {
			continue
		}
		if !s.tryAcquireSlot() {
			return
		}
		leaseToken := s.newLeaseToken()
		tag, err := s.pool.Exec(ctx, `
			UPDATE workflow_runs
			SET lease_owner = $2, lease_expires_at = now() + make_interval(secs => $3)
			WHERE workspace_id = $1 AND id = $4
			  AND status = 'running' AND detached_at IS NULL
			  AND lease_expires_at IS NOT NULL AND lease_expires_at <= now()`,
			item.workspaceID, leaseToken, s.opts.LeaseTTL.Seconds(), item.runID)
		if err != nil {
			<-s.slots
			s.logger().Error("workflow_run_resume_claim_failed", "run_id", item.runID, "error", err)
			continue
		}
		if tag.RowsAffected() != 1 {
			<-s.slots
			continue
		}
		s.logger().Info("workflow_run_resuming", "run_id", item.runID, "workflow_id", item.workflowID)
		s.launchResume(item.runID, item.workflowID, item.workspaceID, leaseToken)
	}
}

// resumeOrphanedQueued launches queued runs that were persisted just before a restart and
// never reached execute. execute claims queued -> running atomically, so duplicate launches
// are harmless.
func (s *Service) resumeOrphanedQueued(ctx context.Context) {
	if s.isShuttingDown() {
		return
	}
	rows, err := s.pool.Query(ctx, `
		SELECT workspace_id::text, workflow_id::text, id::text
		FROM workflow_runs
		WHERE status = 'queued'
		  AND (started_at IS NOT NULL OR created_at < now() - make_interval(secs => $1))
		ORDER BY created_at LIMIT 20`, queuedRecoveryAge.Seconds())
	if err != nil {
		s.logger().Error("workflow_queued_resume_scan_failed", "error", err)
		return
	}
	type queued struct{ workspaceID, workflowID, runID string }
	items := make([]queued, 0, 20)
	for rows.Next() {
		var item queued
		if err := rows.Scan(&item.workspaceID, &item.workflowID, &item.runID); err != nil {
			rows.Close()
			s.logger().Error("workflow_queued_resume_scan_failed", "error", err)
			return
		}
		items = append(items, item)
	}
	rows.Close()
	for _, item := range items {
		s.launchExecute(item.runID, item.workflowID, item.workspaceID)
	}
}

// openStep is a step record left running by the lost execution.
type openStep struct {
	id, stepID, parentID, kind, workItemID string
}

// settleInterrupted closes one orphaned run from its final step. The step must be the
// recipe's last root step: that is the only position where nothing is left to execute,
// so the outcome can be adopted instead of re-running work that already happened.
func (s *Service) settleInterrupted(ctx context.Context, workspaceID, runID string) {
	var definition []byte
	var startedAt time.Time
	var detached bool
	if err := s.pool.QueryRow(ctx, `
		SELECT coalesce(definition, '{}'::jsonb), `+budgetStart+`, detached_at IS NOT NULL
		FROM workflow_runs
		WHERE workspace_id = $1 AND id = $2 AND status = 'running'`, workspaceID, runID).
		Scan(&definition, &startedAt, &detached); err != nil {
		if !errors.Is(err, pgx.ErrNoRows) {
			s.logger().Error("workflow_run_settle_failed", "run_id", runID, "error", err)
		}
		return
	}
	rows, err := s.pool.Query(ctx, `
		SELECT id::text, step_id, coalesce(parent_step_id, ''), kind, coalesce(work_item_id::text, '')
		FROM workflow_run_steps
		WHERE workspace_id = $1 AND run_id = $2 AND status = 'running'
		ORDER BY created_at`, workspaceID, runID)
	if err != nil {
		s.logger().Error("workflow_run_settle_failed", "run_id", runID, "error", err)
		return
	}
	open := make([]openStep, 0, 2)
	for rows.Next() {
		var item openStep
		if err := rows.Scan(&item.id, &item.stepID, &item.parentID, &item.kind, &item.workItemID); err != nil {
			rows.Close()
			s.logger().Error("workflow_run_settle_failed", "run_id", runID, "error", err)
			return
		}
		open = append(open, item)
	}
	rows.Close()
	reason := interruptReason(detached)
	if len(open) != 1 {
		s.interruptRun(ctx, runID, open, reason)
		return
	}
	step := open[0]
	if step.parentID != "" || step.workItemID == "" ||
		(step.kind != StepAgent && step.kind != StepHandoff) || !lastRootStep(definition, step.stepID) {
		s.interruptRun(ctx, runID, open, reason)
		return
	}
	pending, active, runs, err := s.chainState(ctx, workspaceID, step.workItemID)
	if err != nil {
		s.logger().Error("workflow_run_settle_failed", "run_id", runID, "error", err)
		return
	}
	if pending > 0 || active > 0 {
		// The agent is still working: the next sweep reads its outcome. A run open for
		// twice its budget is not progressing, so it stops holding the recipe's slot.
		if time.Since(startedAt) <= 2*s.opts.RunTimeout {
			return
		}
		s.interruptRun(ctx, runID, open, "run_never_settled")
		return
	}
	if runs == 0 {
		s.finishStep(step.id, StatusFailed, "", "workflow: no agent was triggered", time.Time{})
		s.finishRun(ctx, runID, "", StatusFailed, "", "workflow: no agent was triggered", time.Time{})
		return
	}
	// The run ended when the agent stopped working, not when this sweep found it.
	endedAt := s.chainEndedAt(ctx, workspaceID, step.workItemID)
	output, failure := s.collectRuns(ctx, workspaceID, step.workItemID)
	if failure != nil {
		s.finishStep(step.id, StatusFailed, "", errorText(failure), endedAt)
		s.finishRun(ctx, runID, "", StatusFailed, "", errorText(failure), endedAt)
		return
	}
	s.finishStep(step.id, StatusSucceeded, output, "", endedAt)
	s.finishRun(ctx, runID, "", StatusSucceeded, output, "", endedAt)
}

// interruptRun closes a run whose work cannot be identified: the process died between
// steps or inside a branch, so there is no outcome to adopt and claiming one would lie.
func (s *Service) interruptRun(ctx context.Context, runID string, steps []openStep, reason string) {
	for _, step := range steps {
		s.finishStep(step.id, StatusFailed, "", reason, time.Time{})
	}
	s.finishRun(ctx, runID, "", StatusFailed, "", reason, time.Time{})
	s.logger().Info("workflow_run_interrupted", "run_id", runID, "reason", reason)
}

// chainEndedAt is the moment the last run of a settled chain stopped working. Reporting a
// run's duration to here keeps the record about the work, not about when the sweep ran.
func (s *Service) chainEndedAt(ctx context.Context, workspaceID, workID string) time.Time {
	var endedAt *time.Time
	err := s.pool.QueryRow(ctx, chainRunsCTE+`
		SELECT max(r.updated_at)
		FROM runs r
		JOIN chain_runs cr ON cr.id = r.id
		WHERE r.workspace_id = $1`,
		workspaceID, workID).Scan(&endedAt)
	if err != nil || endedAt == nil {
		return time.Time{}
	}
	return *endedAt
}

// interruptReason says why a run had to be closed without an outcome: it spent its budget
// and could not go on, or its process disappeared.
func interruptReason(detached bool) string {
	if detached {
		return "run_timed_out"
	}
	return "control_plane_restarted"
}

// lastRootStep reports whether stepID is the recipe's final root step.
func lastRootStep(definition []byte, stepID string) bool {
	var pinned runDefinition
	if err := json.Unmarshal(definition, &pinned); err != nil || len(pinned.Steps) == 0 {
		return false
	}
	return pinned.Steps[len(pinned.Steps)-1].ID == stepID
}

// scanDue claims due recipes one row at a time. The workflow row lock serializes multiple
// control-plane instances; the unique active-run index is the second guard.
func (s *Service) scanDue(ctx context.Context) error {
	now := s.now().UTC()
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	rows, err := tx.Query(ctx, `
		SELECT id::text, workspace_id::text, trigger, steps, enabled, created_by::text,
		       coalesce(bot_agent_id::text, ''), name
		FROM workflows
		WHERE enabled AND deleted_at IS NULL AND archived_at IS NULL
		  AND NOT EXISTS (SELECT 1 FROM work_groups g
		                  WHERE g.id = workflows.work_group_id
		                    AND g.workspace_id = workflows.workspace_id
		                    AND g.archived_at IS NOT NULL)
		  AND next_run_at IS NOT NULL AND next_run_at <= $1
		ORDER BY next_run_at
		LIMIT 5
		FOR UPDATE SKIP LOCKED`, now)
	if err != nil {
		return err
	}
	type due struct {
		id, workspaceID, createdBy, botAgentID, name string
		trigger                                      Trigger
		steps                                        []Step
	}
	items := make([]due, 0)
	for rows.Next() {
		var item due
		var raw, stepsRaw []byte
		var enabled bool
		if err := rows.Scan(&item.id, &item.workspaceID, &raw, &stepsRaw, &enabled, &item.createdBy, &item.botAgentID, &item.name); err != nil {
			rows.Close()
			return err
		}
		if err := json.Unmarshal(raw, &item.trigger); err != nil {
			rows.Close()
			return err
		}
		item.steps, _ = decodeSteps(stepsRaw)
		items = append(items, item)
	}
	rows.Close()
	if rows.Err() != nil {
		return rows.Err()
	}
	launch := make([]string, 0, len(items))
	for _, item := range items {
		var active bool
		if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM workflow_runs
			WHERE workflow_id = $1 AND status IN ('queued', 'running'))`, item.id).Scan(&active); err != nil {
			return err
		}
		next, err := NextRun(item.trigger, now)
		if err != nil {
			s.logger().Error("workflow_schedule_invalid", "workflow_id", item.id, "error", err)
			next = nil
		}
		runUser := item.createdBy
		if item.botAgentID != "" && s.botHook != nil && !active {
			prompt := firstStepInstruction(item.steps)
			if prompt == "" {
				prompt = item.name
			}
			effectiveUser, allowed, deferUntil, gateErr := s.botHook.BeforeScheduledRoutine(ctx, item.workspaceID, item.id, item.botAgentID, item.createdBy, prompt, now)
			if gateErr != nil {
				s.logger().Warn("workflow_bot_gate_failed", "workflow_id", item.id, "agent_id", item.botAgentID, "error", gateErr)
				continue
			}
			if deferUntil != nil {
				// Cooldown active: keep enabled and retry once the bot's cooldown clears.
				if _, err := tx.Exec(ctx, `UPDATE workflows SET next_run_at = $2 WHERE id = $1`, item.id, deferUntil.UTC()); err != nil {
					return err
				}
				continue
			}
			if !allowed {
				enabled := next != nil
				if _, err := tx.Exec(ctx, `UPDATE workflows SET next_run_at = $2, enabled = $3 WHERE id = $1`, item.id, next, enabled); err != nil {
					return err
				}
				continue
			}
			if effectiveUser != "" {
				runUser = effectiveUser
			}
		}
		enabled := next != nil
		if _, err := tx.Exec(ctx, `UPDATE workflows SET next_run_at = $2, enabled = $3
			WHERE id = $1`, item.id, next, enabled); err != nil {
			return err
		}
		if active {
			continue
		}
		var runID string
		if err := tx.QueryRow(ctx, `
			INSERT INTO workflow_runs (workspace_id, workflow_id, status, trigger, created_by, definition_version, definition)
			SELECT $1, $2, 'queued', 'schedule', NULLIF($3,'')::uuid, w.version, `+workflowDefinitionJSON+`
			FROM workflows w WHERE w.id = $2
			RETURNING id::text`, item.workspaceID, item.id, runUser).Scan(&runID); err != nil {
			var pgErr *pgconn.PgError
			if errors.As(err, &pgErr) && pgErr.Code == "23505" {
				continue
			}
			return err
		}
		if _, err := tx.Exec(ctx, `UPDATE workflows SET last_run_at = $2 WHERE id = $1`, item.id, now); err != nil {
			return err
		}
		launch = append(launch, runID+"|"+item.id+"|"+item.workspaceID)
	}
	if err := tx.Commit(ctx); err != nil {
		return err
	}
	for _, item := range launch {
		parts := strings.SplitN(item, "|", 3)
		if len(parts) == 3 {
			s.launchExecute(parts[0], parts[1], parts[2])
		}
	}
	return nil
}

func (s *Service) validateBotAndTarget(ctx context.Context, workspaceID, userID string, in *Write) (bool, error) {
	in.BotAgentID = strings.TrimSpace(in.BotAgentID)
	in.TargetTopicID = strings.TrimSpace(in.TargetTopicID)
	in.SlotID = strings.TrimSpace(in.SlotID)
	if len(in.SlotID) > 64 {
		return false, invalid("slot_id", "too_long")
	}
	if in.BotAgentID != "" {
		if in.WorkGroupID != "" {
			return false, invalid("bot_agent_id", "conflicts_with_work_group")
		}
		if _, err := uuid.Parse(in.BotAgentID); err != nil {
			return false, invalid("bot_agent_id", "invalid_uuid")
		}
		var botEnabled bool
		var homeTopicID string
		var poolRaw []byte
		err := s.pool.QueryRow(ctx, `
			SELECT coalesce(b.enabled, false), coalesce(b.home_topic_id::text, ''), a.runtime_pool
			FROM agents a
			LEFT JOIN agent_bots b ON b.workspace_id = a.workspace_id AND b.agent_id = a.id
			WHERE a.workspace_id = $1 AND a.id = $2 AND a.deleted_at IS NULL AND a.archived_at IS NULL AND a.enabled
			  AND (a.visibility = 'public' OR a.created_by = $3)`,
			workspaceID, in.BotAgentID, userID).Scan(&botEnabled, &homeTopicID, &poolRaw)
		if errors.Is(err, pgx.ErrNoRows) {
			return false, invalid("bot_agent_id", "agent_unavailable")
		}
		if err != nil {
			return false, unavailable()
		}
		if !botEnabled || homeTopicID == "" {
			return false, conflict("bot_disabled")
		}
		if in.TargetTopicID == "" {
			in.TargetTopicID = homeTopicID
		}
		if in.SlotID != "" && !slotExistsInPoolJSON(poolRaw, in.SlotID) {
			return false, invalid("slot_id", "unknown_slot")
		}
	}
	if in.TargetTopicID != "" {
		if _, err := uuid.Parse(in.TargetTopicID); err != nil {
			return false, invalid("target_topic_id", "invalid_uuid")
		}
		var visible bool
		err := s.pool.QueryRow(ctx, `
			SELECT (t.visibility = 'public' OR EXISTS (
				SELECT 1 FROM topic_participants tp
				WHERE tp.workspace_id = t.workspace_id AND tp.topic_id = t.id
				  AND tp.participant_kind = 'user' AND tp.participant_id = $3 AND tp.removed_at IS NULL
			))
			FROM topics t
			WHERE t.workspace_id = $1 AND t.id = $2 AND t.deleted_at IS NULL`,
			workspaceID, in.TargetTopicID, userID).Scan(&visible)
		if errors.Is(err, pgx.ErrNoRows) || (err == nil && !visible) {
			return false, invalid("target_topic_id", "topic_unavailable")
		}
		if err != nil {
			return false, unavailable()
		}
	}
	if in.SilentOnNoReply != nil {
		return *in.SilentOnNoReply, nil
	}
	return in.BotAgentID != "", nil
}

func slotExistsInPoolJSON(raw []byte, slotID string) bool {
	var parsed struct {
		Slots []struct {
			ID string `json:"id"`
		} `json:"slots"`
	}
	if len(raw) > 0 {
		_ = json.Unmarshal(raw, &parsed)
	}
	if len(parsed.Slots) == 0 {
		return slotID == "slot-1"
	}
	for _, slot := range parsed.Slots {
		if slot.ID == slotID {
			return true
		}
	}
	return false
}
