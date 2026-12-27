package workflow

import (
	"context"
	"encoding/json"
	"log/slog"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/server/internal/sqlkit"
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
	BeforeScheduledRoutine(ctx context.Context, tx pgx.Tx, workspaceID, workflowID, agentID, originUserID, prompt string, now time.Time) (effectiveUserID string, allowed bool, deferUntil *time.Time, afterCommit func(), err error)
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

func (s *Service) requireMember(ctx context.Context, workspaceID, userID string) error {
	_, err := sqlkit.QueryScalar[string](ctx, s.pool, `
		SELECT role FROM workspace_members
		WHERE workspace_id = $1 AND user_id = $2 AND removed_at IS NULL`,
		workspaceID, userID)
	if sqlkit.IsNotFound(err) {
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
	if sqlkit.IsNotFound(err) {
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
	if sqlkit.IsNotFound(err) {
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

func scanWorkflow(row sqlkit.Scanner) (Workflow, error) {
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
	return finalizeWorkflow(item, triggerRaw, stepsRaw)
}

// scanWorkflowWithStatus reads a workflow row along with its latest run status and total run count.
func scanWorkflowWithStatus(row sqlkit.Scanner) (Workflow, error) {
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
	return finalizeWorkflow(item, triggerRaw, stepsRaw)
}

func finalizeWorkflow(item Workflow, triggerRaw, stepsRaw []byte) (Workflow, error) {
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
