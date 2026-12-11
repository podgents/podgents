package bot

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/server/internal/agent"
	"github.com/podgents/podgents/server/internal/audit"
	"github.com/podgents/podgents/server/internal/events"
	"github.com/podgents/podgents/server/internal/llm"
	"github.com/podgents/podgents/server/internal/notification"
	"github.com/podgents/podgents/server/internal/topic"
	"github.com/podgents/podgents/server/internal/vault"
)

// Options tunes Bot service behavior for production and tests.
type Options struct {
	Logger       *slog.Logger
	Now          func() time.Time
	Vault        *vault.Vault
	PublicURL    string
	HTTPClient   *http.Client
	OfflineAfter time.Duration
	LLM          *llm.Client
}

// Service owns Bot configuration, status projection, memory, todos, follow-ups, watchers, webhooks, takeovers, and scheduling.
type Service struct {
	pool                    *pgxpool.Pool
	agents                  *agent.Service
	topics                  *topic.Service
	pub                     *events.Publisher
	notifier                *notification.Service
	vault                   *vault.Vault
	llm                     *llm.Client
	publicURL               string
	httpClient              *http.Client
	offlineAfter            time.Duration
	logger                  *slog.Logger
	now                     func() time.Time
	memoryMaintMu           sync.Mutex
	lastMemoryMaint         time.Time
	episodicDistillBusy     bool
	episodicDistillCooldown map[string]time.Time
}

// New constructs a Bot service.
func New(
	pool *pgxpool.Pool,
	agents *agent.Service,
	topics *topic.Service,
	pub *events.Publisher,
	notifier *notification.Service,
	opts Options,
) *Service {
	logger := opts.Logger
	if logger == nil {
		logger = slog.Default()
	}
	now := opts.Now
	if now == nil {
		now = func() time.Time { return time.Now().UTC() }
	}
	return &Service{
		pool:         pool,
		agents:       agents,
		topics:       topics,
		pub:          pub,
		notifier:     notifier,
		vault:        opts.Vault,
		llm:          opts.LLM,
		publicURL:    strings.TrimSuffix(strings.TrimSpace(opts.PublicURL), "/"),
		httpClient:   opts.HTTPClient,
		offlineAfter: opts.OfflineAfter,
		logger:       logger,
		now:          now,
	}
}

// SetClock overrides the service clock for deterministic tests.
func (s *Service) SetClock(fn func() time.Time) {
	if fn != nil {
		s.now = fn
	}
}

// SetHTTPClient overrides the HTTP client used by HTTP watchers (tests only; SSRF URL validation remains enforced).
func (s *Service) SetHTTPClient(client *http.Client) {
	s.httpClient = client
}

// SetLLM overrides the optional helper LLM/embedding client for memory operations (tests only).
func (s *Service) SetLLM(client *llm.Client) {
	s.llm = client
}

type botRow struct {
	AgentID                  string
	WorkspaceID              string
	Enabled                  bool
	AutonomyPaused           bool
	DelegatedBy              string
	DelegatedByName          string
	HomeTopicID              string
	WakeSlotID               string
	QuietHours               QuietHours
	DailyWakeLimit           int
	DailyTokenBudget         int64
	MinWakeIntervalSeconds   int
	HeartbeatEnabled         bool
	HeartbeatIntervalMinutes int
	HeartbeatPrompt          string
	DesktopPreference        string
	DesktopSource            string
	DesktopMachineID         string
	NextHeartbeatAt          *time.Time
	Version                  int
	CreatedAt                time.Time
	UpdatedAt                time.Time
}

func (r botRow) toConfig() Config {
	created := r.CreatedAt.UTC()
	updated := r.UpdatedAt.UTC()
	return Config{
		AgentID:                  r.AgentID,
		WorkspaceID:              r.WorkspaceID,
		Configured:               true,
		Enabled:                  r.Enabled,
		AutonomyPaused:           r.AutonomyPaused,
		DelegatedBy:              r.DelegatedBy,
		DelegatedByName:          r.DelegatedByName,
		HomeTopicID:              r.HomeTopicID,
		WakeSlotID:               r.WakeSlotID,
		QuietHours:               r.QuietHours,
		DailyWakeLimit:           r.DailyWakeLimit,
		DailyTokenBudget:         r.DailyTokenBudget,
		MinWakeIntervalSeconds:   r.MinWakeIntervalSeconds,
		HeartbeatEnabled:         r.HeartbeatEnabled,
		HeartbeatIntervalMinutes: r.HeartbeatIntervalMinutes,
		HeartbeatPrompt:          r.HeartbeatPrompt,
		DesktopPreference:        normalizeDesktopPreference(r.DesktopPreference),
		DesktopSource:            normalizeDesktopSource(r.DesktopSource),
		DesktopMachineID:         r.DesktopMachineID,
		NextHeartbeatAt:          utcPtr(r.NextHeartbeatAt),
		Version:                  r.Version,
		CreatedAt:                &created,
		UpdatedAt:                &updated,
	}
}

func normalizeDesktopPreference(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if v1.IsValidDesktopPreference(trimmed) {
		return trimmed
	}
	return v1.DesktopPreferenceHostFirst
}

func normalizeDesktopSource(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if v1.IsValidDesktopSource(trimmed) {
		return trimmed
	}
	return v1.DesktopSourceAuto
}

func defaultConfig(workspaceID, agentID string) Config {
	return Config{
		AgentID:                  agentID,
		WorkspaceID:              workspaceID,
		Configured:               false,
		Enabled:                  false,
		AutonomyPaused:           false,
		QuietHours:               DefaultQuietHours(),
		DailyWakeLimit:           DefaultDailyWakeLimit,
		DesktopPreference:        v1.DesktopPreferenceHostFirst,
		DesktopSource:            v1.DesktopSourceAuto,
		DailyTokenBudget:         DefaultDailyTokenBudget,
		MinWakeIntervalSeconds:   DefaultMinWakeIntervalSeconds,
		HeartbeatEnabled:         false,
		HeartbeatIntervalMinutes: DefaultHeartbeatIntervalMinutes,
	}
}

type rowQuerier interface {
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}

func loadBotRow(ctx context.Context, q rowQuerier, workspaceID, agentID string, forUpdate bool) (botRow, bool, error) {
	query := `
		SELECT b.agent_id::text, b.workspace_id::text, b.enabled, b.autonomy_paused,
		       b.delegated_by::text, coalesce(nullif(u.display_name, ''), u.email, ''),
		       coalesce(b.home_topic_id::text, ''), b.wake_slot_id, b.quiet_hours,
		       b.daily_wake_limit, b.daily_token_budget, b.min_wake_interval_seconds,
		       b.heartbeat_enabled, b.heartbeat_interval_minutes, b.heartbeat_prompt,
		       b.desktop_preference, b.desktop_source, coalesce(b.desktop_machine_id::text, ''),
		       b.next_heartbeat_at, b.version, b.created_at, b.updated_at
		FROM agent_bots b
		LEFT JOIN users u ON u.id = b.delegated_by
		WHERE b.workspace_id = $1 AND b.agent_id = $2`
	if forUpdate {
		query += ` FOR UPDATE OF b`
	}
	var row botRow
	var qhRaw []byte
	err := q.QueryRow(ctx, query, workspaceID, agentID).Scan(
		&row.AgentID, &row.WorkspaceID, &row.Enabled, &row.AutonomyPaused,
		&row.DelegatedBy, &row.DelegatedByName,
		&row.HomeTopicID, &row.WakeSlotID, &qhRaw,
		&row.DailyWakeLimit, &row.DailyTokenBudget, &row.MinWakeIntervalSeconds,
		&row.HeartbeatEnabled, &row.HeartbeatIntervalMinutes, &row.HeartbeatPrompt,
		&row.DesktopPreference, &row.DesktopSource, &row.DesktopMachineID,
		&row.NextHeartbeatAt, &row.Version, &row.CreatedAt, &row.UpdatedAt,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return botRow{}, false, nil
	}
	if err != nil {
		return botRow{}, false, unavailable()
	}
	row.QuietHours = decodeQuietHours(qhRaw)
	row.NextHeartbeatAt = utcPtr(row.NextHeartbeatAt)
	row.CreatedAt = row.CreatedAt.UTC()
	row.UpdatedAt = row.UpdatedAt.UTC()
	return row, true, nil
}

func decodeQuietHours(raw []byte) QuietHours {
	qh := DefaultQuietHours()
	if len(raw) > 0 {
		_ = json.Unmarshal(raw, &qh)
	}
	if qh.Start == "" {
		qh.Start = DefaultQuietStart
	}
	if qh.End == "" {
		qh.End = DefaultQuietEnd
	}
	if qh.Timezone == "" {
		qh.Timezone = DefaultQuietTimezone
	}
	return qh
}

// loadAccessibleAgent returns the rendered agent after checking visibility and, when actor is an
// agent run credential without workspace-wide manage access, requiring self-targeting.
func (s *Service) loadAccessibleAgent(ctx context.Context, workspaceID, agentID string, actor Actor, requireUse bool) (agent.Agent, error) {
	if _, err := uuid.Parse(agentID); err != nil {
		return agent.Agent{}, notFound("agent")
	}
	if actor.Kind == "agent" && actor.ID != agentID && !actor.ManagesAny {
		return agent.Agent{}, forbidden("bot_self_only")
	}
	managesAny := actor.ManagesAny
	if actor.Kind == "agent" && actor.ID == agentID {
		managesAny = true
	}
	item, err := s.agents.Get(ctx, workspaceID, agentID, actor.UserID, managesAny)
	if err != nil {
		return agent.Agent{}, err
	}
	if requireUse && actor.Kind == "user" && !item.CanUse {
		return agent.Agent{}, v1.NewAPIError(v1.ErrAgentUsageDenied, map[string]any{"agent_id": agentID})
	}
	return item, nil
}

func (s *Service) requireManager(ctx context.Context, workspaceID, agentID string, actor Actor) (agent.Agent, error) {
	item, err := s.loadAccessibleAgent(ctx, workspaceID, agentID, actor, false)
	if err != nil {
		return agent.Agent{}, err
	}
	if actor.Kind == "user" && item.CreatedBy != actor.UserID && !actor.ManagesAny {
		return agent.Agent{}, forbidden("not_agent_manager")
	}
	return item, nil
}

func (s *Service) verifyDelegator(ctx context.Context, q rowQuerier, workspaceID string, item agent.Agent, userID string) error {
	if _, err := uuid.Parse(userID); err != nil {
		return invalid("delegated_by", "invalid_uuid")
	}
	var exists bool
	if err := q.QueryRow(ctx, `
		SELECT EXISTS (
			SELECT 1 FROM workspace_members
			WHERE workspace_id = $1 AND user_id = $2 AND removed_at IS NULL
		)`, workspaceID, userID).Scan(&exists); err != nil {
		return unavailable()
	}
	if !exists {
		return invalid("delegated_by", "user_not_member")
	}
	if item.Visibility == "private" && item.CreatedBy != userID {
		return invalid("delegated_by", "private_agent_creator_only")
	}
	return nil
}

// verifyDesktopMachine ensures a pinned remote virtual desktop host belongs to the workspace,
// is not revoked or official, and has the virtual desktop pool enabled.
func (s *Service) verifyDesktopMachine(ctx context.Context, q rowQuerier, workspaceID, machineID string) error {
	var kind string
	var revokedAt *time.Time
	var poolCfgRaw []byte
	err := q.QueryRow(ctx, `
		SELECT kind, revoked_at, virtual_desktop_pool_config
		FROM machines
		WHERE workspace_id = $1 AND id = $2`, workspaceID, machineID).Scan(&kind, &revokedAt, &poolCfgRaw)
	if errors.Is(err, pgx.ErrNoRows) {
		return invalid("desktop_machine_id", "machine_not_found")
	}
	if err != nil {
		return unavailable()
	}
	if revokedAt != nil {
		return invalid("desktop_machine_id", "machine_revoked")
	}
	if kind == "official" {
		return invalid("desktop_machine_id", "official_runtime_host")
	}
	var poolCfg v1.VirtualDesktopPoolConfig
	if len(poolCfgRaw) == 0 || json.Unmarshal(poolCfgRaw, &poolCfg) != nil || !poolCfg.Enabled {
		return invalid("desktop_machine_id", "vdesktop_pool_disabled")
	}
	return nil
}

func nullableUUID(raw string) any {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return nil
	}
	return trimmed
}

func (s *Service) isDelegatorEligible(ctx context.Context, q rowQuerier, workspaceID, visibility, createdBy, delegatedBy string) (bool, error) {
	if delegatedBy == "" {
		return false, nil
	}
	if visibility == "private" && createdBy != delegatedBy {
		return false, nil
	}
	var active bool
	if err := q.QueryRow(ctx, `
		SELECT EXISTS (
			SELECT 1 FROM workspace_members
			WHERE workspace_id = $1 AND user_id = $2 AND removed_at IS NULL
		)`, workspaceID, delegatedBy).Scan(&active); err != nil {
		return false, unavailable()
	}
	return active, nil
}

// Get returns the bot configuration and real-time fact-derived status for an agent.
// Agents that have never enabled Bot mode return a disabled default view.
func (s *Service) Get(ctx context.Context, workspaceID, agentID string, actor Actor) (View, error) {
	item, err := s.loadAccessibleAgent(ctx, workspaceID, agentID, actor, false)
	if err != nil {
		return View{}, err
	}
	return s.buildView(ctx, workspaceID, item)
}

func (s *Service) buildView(ctx context.Context, workspaceID string, item agent.Agent) (View, error) {
	row, found, err := loadBotRow(ctx, s.pool, workspaceID, item.ID, false)
	if err != nil {
		return View{}, err
	}
	cfg := defaultConfig(workspaceID, item.ID)
	if found {
		cfg = row.toConfig()
	}
	status, err := s.deriveStatus(ctx, workspaceID, item, cfg)
	if err != nil {
		return View{}, err
	}
	return View{Config: cfg, Status: status}, nil
}

// Enable turns Bot mode on for an agent. The first enable creates the persistent bot_home topic
// and initializes an empty memory row in the same transaction; re-enabling reuses existing history.
func (s *Service) Enable(ctx context.Context, workspaceID, agentID string, actor Actor, in UpdateInput, meta RequestMeta) (View, error) {
	if err := requireNonExternal(actor); err != nil {
		return View{}, err
	}
	item, err := s.requireManager(ctx, workspaceID, agentID, actor)
	if err != nil {
		return View{}, err
	}
	if item.ArchivedAt != nil {
		return View{}, conflict("agent_archived")
	}
	if !item.Enabled {
		return View{}, conflict("agent_disabled")
	}
	if item.Visibility != "private" {
		return View{}, conflict("bot_private_only")
	}
	if in.DelegatedBy != nil {
		if actor.Kind == "agent" {
			return View{}, forbidden("agent_cannot_change_delegator")
		}
		target := strings.TrimSpace(*in.DelegatedBy)
		if target != "" && target != actor.UserID {
			return View{}, forbidden("delegated_by_must_be_self")
		}
	}

	now := s.now().UTC()
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return View{}, unavailable()
	}
	defer func() { _ = tx.Rollback(ctx) }()

	// Lock the agent row so concurrent first-time enables create only one home topic.
	var agentName, visibility, createdBy string
	var agentEnabled bool
	var archivedAt *time.Time
	err = tx.QueryRow(ctx, `
		SELECT name, visibility, created_by::text, enabled, archived_at
		FROM agents
		WHERE workspace_id = $1 AND id = $2 AND deleted_at IS NULL
		FOR UPDATE`, workspaceID, agentID).Scan(&agentName, &visibility, &createdBy, &agentEnabled, &archivedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return View{}, notFound("agent")
	}
	if err != nil {
		return View{}, unavailable()
	}
	if archivedAt != nil {
		return View{}, conflict("agent_archived")
	}
	if !agentEnabled {
		return View{}, conflict("agent_disabled")
	}
	if visibility != "private" {
		return View{}, conflict("bot_private_only")
	}

	existing, found, err := loadBotRow(ctx, tx, workspaceID, agentID, true)
	if err != nil {
		return View{}, err
	}
	if found && in.IfMatch != nil && *in.IfMatch != existing.Version {
		return View{}, v1.NewAPIError(v1.ErrPrecondition, map[string]any{
			"expected": *in.IfMatch, "actual": existing.Version,
		})
	}

	var cfg botRow
	if found {
		cfg = existing
	} else {
		cfg = botRow{
			AgentID:                  agentID,
			WorkspaceID:              workspaceID,
			DelegatedBy:              actor.UserID,
			QuietHours:               DefaultQuietHours(),
			DailyWakeLimit:           DefaultDailyWakeLimit,
			DailyTokenBudget:         DefaultDailyTokenBudget,
			MinWakeIntervalSeconds:   DefaultMinWakeIntervalSeconds,
			HeartbeatEnabled:         false,
			HeartbeatIntervalMinutes: DefaultHeartbeatIntervalMinutes,
		}
	}
	if visibility == "private" && cfg.DelegatedBy != createdBy {
		if actor.UserID != createdBy {
			return View{}, forbidden("private_agent_creator_only")
		}
		cfg.DelegatedBy = createdBy
	}
	if err := applyConfigPatch(&cfg, item, in); err != nil {
		return View{}, err
	}
	if err := s.verifyDelegator(ctx, tx, workspaceID, item, cfg.DelegatedBy); err != nil {
		return View{}, err
	}
	if cfg.DesktopMachineID != "" && (in.DesktopMachineID != nil || !found || existing.DesktopMachineID != cfg.DesktopMachineID) {
		if err := s.verifyDesktopMachine(ctx, tx, workspaceID, cfg.DesktopMachineID); err != nil {
			return View{}, err
		}
	}
	cfg.Enabled = true

	// Ensure home_topic_id exists and has not been soft-deleted.
	homeTopicID := cfg.HomeTopicID
	if homeTopicID != "" {
		var alive bool
		if err := tx.QueryRow(ctx, `
			SELECT EXISTS (
				SELECT 1 FROM topics WHERE workspace_id = $1 AND id = $2 AND deleted_at IS NULL
			)`, workspaceID, homeTopicID).Scan(&alive); err != nil {
			return View{}, unavailable()
		}
		if !alive {
			homeTopicID = ""
		}
	}
	if homeTopicID == "" {
		homeTopicID, err = s.topics.CreateBotHomeTx(ctx, tx, workspaceID, agentID, agentName, visibility, createdBy, cfg.DelegatedBy)
		if err != nil {
			return View{}, err
		}
	}
	cfg.HomeTopicID = homeTopicID
	cfg.NextHeartbeatAt = computeNextHeartbeat(cfg, now, !found || !existing.Enabled || !existing.HeartbeatEnabled ||
		existing.HeartbeatIntervalMinutes != cfg.HeartbeatIntervalMinutes || (existing.AutonomyPaused && !cfg.AutonomyPaused))

	qhJSON, _ := json.Marshal(cfg.QuietHours)
	if !found {
		if err := tx.QueryRow(ctx, `
			INSERT INTO agent_bots (
				agent_id, workspace_id, enabled, autonomy_paused, delegated_by, home_topic_id,
				wake_slot_id, quiet_hours, daily_wake_limit, daily_token_budget,
				min_wake_interval_seconds, heartbeat_enabled, heartbeat_interval_minutes,
				heartbeat_prompt, desktop_preference, desktop_source, desktop_machine_id, next_heartbeat_at, version, created_at, updated_at
			) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17,$18,1,$19,$19)
			RETURNING version`,
			agentID, workspaceID, cfg.Enabled, cfg.AutonomyPaused, cfg.DelegatedBy, cfg.HomeTopicID,
			cfg.WakeSlotID, qhJSON, cfg.DailyWakeLimit, cfg.DailyTokenBudget,
			cfg.MinWakeIntervalSeconds, cfg.HeartbeatEnabled, cfg.HeartbeatIntervalMinutes,
			cfg.HeartbeatPrompt, normalizeDesktopPreference(cfg.DesktopPreference), normalizeDesktopSource(cfg.DesktopSource), nullableUUID(cfg.DesktopMachineID), cfg.NextHeartbeatAt, now).Scan(&cfg.Version); err != nil {
			return View{}, v1.NewAPIError(v1.ErrInternal, nil)
		}
	} else {
		if err := tx.QueryRow(ctx, `
			UPDATE agent_bots
			SET enabled = $3, autonomy_paused = $4, delegated_by = $5, home_topic_id = $6,
			    wake_slot_id = $7, quiet_hours = $8, daily_wake_limit = $9, daily_token_budget = $10,
			    min_wake_interval_seconds = $11, heartbeat_enabled = $12, heartbeat_interval_minutes = $13,
			    heartbeat_prompt = $14, desktop_preference = $15, desktop_source = $16, desktop_machine_id = $17, next_heartbeat_at = $18, version = version + 1, updated_at = $19
			WHERE workspace_id = $1 AND agent_id = $2
			RETURNING version`,
			workspaceID, agentID, cfg.Enabled, cfg.AutonomyPaused, cfg.DelegatedBy, cfg.HomeTopicID,
			cfg.WakeSlotID, qhJSON, cfg.DailyWakeLimit, cfg.DailyTokenBudget,
			cfg.MinWakeIntervalSeconds, cfg.HeartbeatEnabled, cfg.HeartbeatIntervalMinutes,
			cfg.HeartbeatPrompt, normalizeDesktopPreference(cfg.DesktopPreference), normalizeDesktopSource(cfg.DesktopSource), nullableUUID(cfg.DesktopMachineID), cfg.NextHeartbeatAt, now).Scan(&cfg.Version); err != nil {
			return View{}, v1.NewAPIError(v1.ErrInternal, nil)
		}
	}

	// Ensure a persistent MEMORY.md row exists on first enable without overwriting prior notes.
	if _, err := tx.Exec(ctx, `
		INSERT INTO agent_bot_memories (
			workspace_id, agent_id, content, max_bytes, version, updated_by_kind, updated_by_id, updated_at
		) VALUES ($1, $2, '', $3, 1, $4, $5, $6)
		ON CONFLICT (workspace_id, agent_id) DO NOTHING`,
		workspaceID, agentID, DefaultMemoryMaxBytes, actor.Kind, actor.ID, now); err != nil {
		return View{}, v1.NewAPIError(v1.ErrInternal, nil)
	}

	if err := audit.Write(ctx, tx, audit.Entry{
		WorkspaceID: workspaceID,
		ActorKind:   actor.Kind,
		ActorID:     actor.ID,
		Action:      "bot.enabled",
		TargetKind:  "agent",
		TargetID:    agentID,
		RequestID:   meta.RequestID,
		TraceID:     meta.TraceID,
		Details: map[string]any{
			"home_topic_id": cfg.HomeTopicID,
			"delegated_by":  cfg.DelegatedBy,
			"version":       cfg.Version,
		},
	}); err != nil {
		return View{}, v1.NewAPIError(v1.ErrInternal, nil)
	}
	if err := tx.Commit(ctx); err != nil {
		return View{}, v1.NewAPIError(v1.ErrInternal, nil)
	}

	view, err := s.buildView(ctx, workspaceID, item)
	if err != nil {
		return View{}, err
	}
	s.emitBotUpdated(ctx, workspaceID, actor, view, meta)
	return view, nil
}

// Disable turns Bot mode off while retaining home_topic_id, memory, todos, and wakeup history.
func (s *Service) Disable(ctx context.Context, workspaceID, agentID string, actor Actor, ifMatch *int, meta RequestMeta) (View, error) {
	if err := requireNonExternal(actor); err != nil {
		return View{}, err
	}
	item, err := s.requireManager(ctx, workspaceID, agentID, actor)
	if err != nil {
		return View{}, err
	}
	now := s.now().UTC()
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return View{}, unavailable()
	}
	defer func() { _ = tx.Rollback(ctx) }()

	existing, found, err := loadBotRow(ctx, tx, workspaceID, agentID, true)
	if err != nil {
		return View{}, err
	}
	if !found {
		return s.buildView(ctx, workspaceID, item)
	}
	if ifMatch != nil && *ifMatch != existing.Version {
		return View{}, v1.NewAPIError(v1.ErrPrecondition, map[string]any{
			"expected": *ifMatch, "actual": existing.Version,
		})
	}
	if _, err := tx.Exec(ctx, `
		UPDATE agent_bots
		SET enabled = false, next_heartbeat_at = NULL, version = version + 1, updated_at = $3
		WHERE workspace_id = $1 AND agent_id = $2`,
		workspaceID, agentID, now); err != nil {
		return View{}, v1.NewAPIError(v1.ErrInternal, nil)
	}
	if err := audit.Write(ctx, tx, audit.Entry{
		WorkspaceID: workspaceID,
		ActorKind:   actor.Kind,
		ActorID:     actor.ID,
		Action:      "bot.disabled",
		TargetKind:  "agent",
		TargetID:    agentID,
		RequestID:   meta.RequestID,
		TraceID:     meta.TraceID,
	}); err != nil {
		return View{}, v1.NewAPIError(v1.ErrInternal, nil)
	}
	if err := tx.Commit(ctx); err != nil {
		return View{}, v1.NewAPIError(v1.ErrInternal, nil)
	}

	view, err := s.buildView(ctx, workspaceID, item)
	if err != nil {
		return View{}, err
	}
	s.emitBotUpdated(ctx, workspaceID, actor, view, meta)
	return view, nil
}

// UpdateConfig patches Bot settings. When enabled is set to true on an unconfigured agent it
// delegates to Enable so home_topic_id is provisioned atomically.
func (s *Service) UpdateConfig(ctx context.Context, workspaceID, agentID string, actor Actor, in UpdateInput, meta RequestMeta) (View, error) {
	if err := requireNonExternal(actor); err != nil {
		return View{}, err
	}
	if in.Enabled != nil && *in.Enabled {
		return s.Enable(ctx, workspaceID, agentID, actor, in, meta)
	}
	item, err := s.requireManager(ctx, workspaceID, agentID, actor)
	if err != nil {
		return View{}, err
	}
	if in.DelegatedBy != nil && actor.Kind == "agent" {
		return View{}, forbidden("agent_cannot_change_delegator")
	}

	now := s.now().UTC()
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return View{}, unavailable()
	}
	defer func() { _ = tx.Rollback(ctx) }()

	var agentVisibility string
	if err := tx.QueryRow(ctx, `
		SELECT visibility FROM agents
		WHERE workspace_id = $1 AND id = $2 AND deleted_at IS NULL
		FOR SHARE`, workspaceID, agentID).Scan(&agentVisibility); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return View{}, notFound("agent")
		}
		return View{}, unavailable()
	}

	existing, found, err := loadBotRow(ctx, tx, workspaceID, agentID, true)
	if err != nil {
		return View{}, err
	}
	if !found {
		return View{}, notFound("bot")
	}
	if in.IfMatch != nil && *in.IfMatch != existing.Version {
		return View{}, v1.NewAPIError(v1.ErrPrecondition, map[string]any{
			"expected": *in.IfMatch, "actual": existing.Version,
		})
	}
	if in.DelegatedBy != nil {
		target := strings.TrimSpace(*in.DelegatedBy)
		if target != "" && target != existing.DelegatedBy && target != actor.UserID {
			return View{}, forbidden("delegated_by_must_be_self")
		}
	}

	cfg := existing
	// Re-align stale delegator when a previously public disabled Bot was converted to private.
	if agentVisibility == "private" && cfg.DelegatedBy != item.CreatedBy && in.DelegatedBy == nil && actor.UserID == item.CreatedBy {
		cfg.DelegatedBy = item.CreatedBy
	}
	if err := applyConfigPatch(&cfg, item, in); err != nil {
		return View{}, err
	}
	if in.Enabled != nil {
		cfg.Enabled = *in.Enabled
	}
	if cfg.Enabled && agentVisibility != "private" {
		return View{}, conflict("bot_private_only")
	}
	if err := s.verifyDelegator(ctx, tx, workspaceID, item, cfg.DelegatedBy); err != nil {
		return View{}, err
	}
	if cfg.DesktopMachineID != "" && (in.DesktopMachineID != nil || existing.DesktopMachineID != cfg.DesktopMachineID) {
		if err := s.verifyDesktopMachine(ctx, tx, workspaceID, cfg.DesktopMachineID); err != nil {
			return View{}, err
		}
	}
	resetHeartbeat := !existing.HeartbeatEnabled ||
		existing.HeartbeatIntervalMinutes != cfg.HeartbeatIntervalMinutes ||
		(existing.AutonomyPaused && !cfg.AutonomyPaused) ||
		(!existing.Enabled && cfg.Enabled)
	cfg.NextHeartbeatAt = computeNextHeartbeat(cfg, now, resetHeartbeat)

	qhJSON, _ := json.Marshal(cfg.QuietHours)
	if _, err := tx.Exec(ctx, `
		UPDATE agent_bots
		SET enabled = $3, autonomy_paused = $4, delegated_by = $5, wake_slot_id = $6,
		    quiet_hours = $7, daily_wake_limit = $8, daily_token_budget = $9,
		    min_wake_interval_seconds = $10, heartbeat_enabled = $11,
		    heartbeat_interval_minutes = $12, heartbeat_prompt = $13,
		    desktop_preference = $14, desktop_source = $15, desktop_machine_id = $16,
		    next_heartbeat_at = $17, version = version + 1, updated_at = $18
		WHERE workspace_id = $1 AND agent_id = $2`,
		workspaceID, agentID, cfg.Enabled, cfg.AutonomyPaused, cfg.DelegatedBy, cfg.WakeSlotID,
		qhJSON, cfg.DailyWakeLimit, cfg.DailyTokenBudget,
		cfg.MinWakeIntervalSeconds, cfg.HeartbeatEnabled, cfg.HeartbeatIntervalMinutes,
		cfg.HeartbeatPrompt, normalizeDesktopPreference(cfg.DesktopPreference), normalizeDesktopSource(cfg.DesktopSource), nullableUUID(cfg.DesktopMachineID), cfg.NextHeartbeatAt, now); err != nil {
		return View{}, v1.NewAPIError(v1.ErrInternal, nil)
	}
	if err := audit.Write(ctx, tx, audit.Entry{
		WorkspaceID: workspaceID,
		ActorKind:   actor.Kind,
		ActorID:     actor.ID,
		Action:      "bot.updated",
		TargetKind:  "agent",
		TargetID:    agentID,
		RequestID:   meta.RequestID,
		TraceID:     meta.TraceID,
	}); err != nil {
		return View{}, v1.NewAPIError(v1.ErrInternal, nil)
	}
	if err := tx.Commit(ctx); err != nil {
		return View{}, v1.NewAPIError(v1.ErrInternal, nil)
	}

	view, err := s.buildView(ctx, workspaceID, item)
	if err != nil {
		return View{}, err
	}
	s.emitBotUpdated(ctx, workspaceID, actor, view, meta)
	return view, nil
}

// Pause pauses autonomous wakeups without disabling Bot mode or blocking direct human messages.
func (s *Service) Pause(ctx context.Context, workspaceID, agentID string, actor Actor, ifMatch *int, meta RequestMeta) (View, error) {
	paused := true
	return s.UpdateConfig(ctx, workspaceID, agentID, actor, UpdateInput{AutonomyPaused: &paused, IfMatch: ifMatch}, meta)
}

// Resume resumes autonomous wakeups for an enabled Bot.
func (s *Service) Resume(ctx context.Context, workspaceID, agentID string, actor Actor, ifMatch *int, meta RequestMeta) (View, error) {
	paused := false
	return s.UpdateConfig(ctx, workspaceID, agentID, actor, UpdateInput{AutonomyPaused: &paused, IfMatch: ifMatch}, meta)
}

// Wake triggers an immediate manual wakeup in the bot's persistent home topic under the caller's
// own grants. Human callers bypass autonomous pause, quiet hours, daily budget, and cooldown checks
// while still rejecting duplicate queued manual wakes. Agent callers are subject to full autonomous
// guardrails so a bot cannot self-wake in an unbounded loop.
func (s *Service) Wake(ctx context.Context, workspaceID, agentID string, actor Actor, in WakeInput, meta RequestMeta) (Wakeup, error) {
	item, err := s.loadAccessibleAgent(ctx, workspaceID, agentID, actor, true)
	if err != nil {
		return Wakeup{}, err
	}
	if item.ArchivedAt != nil {
		return Wakeup{}, conflict("agent_archived")
	}
	if !item.Enabled {
		return Wakeup{}, conflict("agent_disabled")
	}
	prompt := strings.TrimSpace(in.Prompt)
	if prompt == "" {
		prompt = DefaultManualWakePrompt
	}
	if utf8.RuneCountInString(prompt) > MaxWakeupPromptRunes {
		return Wakeup{}, invalid("prompt", "too_long")
	}
	slotID := strings.TrimSpace(in.SlotID)
	if err := validateSlotExists(item, slotID); err != nil {
		return Wakeup{}, err
	}
	if _, err := uuid.Parse(actor.UserID); err != nil {
		return Wakeup{}, forbidden("origin_user_required")
	}

	now := s.now().UTC()
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return Wakeup{}, unavailable()
	}
	defer func() { _ = tx.Rollback(ctx) }()

	cfg, found, err := loadBotRow(ctx, tx, workspaceID, agentID, true)
	if err != nil {
		return Wakeup{}, err
	}
	if !found || !cfg.Enabled || cfg.HomeTopicID == "" {
		return Wakeup{}, conflict("bot_disabled")
	}

	var queuedManual bool
	if err := tx.QueryRow(ctx, `
		SELECT EXISTS (
			SELECT 1 FROM agent_bot_wakeups
			WHERE workspace_id = $1 AND agent_id = $2
			  AND source = 'manual_wake' AND status = 'queued'
		)`, workspaceID, agentID).Scan(&queuedManual); err != nil {
		return Wakeup{}, unavailable()
	}
	if queuedManual {
		return Wakeup{}, conflict("wakeup_already_queued")
	}

	if actor.Kind == "agent" {
		if cfg.AutonomyPaused {
			return Wakeup{}, conflict("autonomy_paused")
		}
		ag, agFound, err := loadAgentGateRow(ctx, tx, workspaceID, agentID)
		if err != nil {
			return Wakeup{}, err
		}
		if !agFound || !ag.Enabled || ag.Archived || ag.Deleted {
			return Wakeup{}, conflict("agent_disabled")
		}
		gate, err := s.evaluateAutonomousGateTx(ctx, tx, cfg, ag, actor.UserID, false, now)
		if err != nil {
			return Wakeup{}, err
		}
		if gate.DeferUntil != nil {
			return Wakeup{}, conflict("cooldown_active", map[string]any{
				"retry_after": gate.DeferUntil.Format(time.RFC3339),
			})
		}
		if !gate.Allowed {
			if gate.Status == WakeupSkippedBudget {
				skipped, insErr := scanWakeup(tx.QueryRow(ctx, `
					INSERT INTO agent_bot_wakeups (
						workspace_id, agent_id, source, source_id, created_by_kind, created_by_id,
						origin_user_id, prompt, slot_id, scheduled_at, status, reason, created_at, finished_at
					) VALUES ($1,$2,$3,$4,$5,$6,$7::uuid,$8,$9,$10,$11,$12,$10,$10)
					RETURNING `+wakeupColumns,
					workspaceID, agentID, SourceManualWake, actor.ID, actor.Kind, actor.ID,
					actor.UserID, prompt, slotID, now, gate.Status, gate.Reason))
				if insErr != nil {
					return Wakeup{}, v1.NewAPIError(v1.ErrInternal, nil)
				}
				if err := tx.Commit(ctx); err != nil {
					return Wakeup{}, v1.NewAPIError(v1.ErrInternal, nil)
				}
				s.emitWakeupUpdated(ctx, workspaceID, actor.eventSource(), skipped, meta)
				if gate.NotifyBudget {
					s.notifyBudgetReached(ctx, workspaceID, agentID, gate)
				}
			}
			return Wakeup{}, conflict(gate.Reason)
		}
	}

	wakeupID := uuid.NewString()
	work, err := s.topics.EnqueueSilentWorkTx(ctx, tx, workspaceID, cfg.HomeTopicID, agentID,
		actor.UserID, "bot_wakeup:"+wakeupID, []string{topic.TriggerDirect})
	if err != nil {
		return Wakeup{}, err
	}
	childProvenance := ""
	if actor.IsExternalProvenance() {
		childProvenance = actor.Provenance
	}
	wakeup, err := scanWakeup(tx.QueryRow(ctx, `
		INSERT INTO agent_bot_wakeups (
			id, workspace_id, agent_id, source, source_id, provenance, created_by_kind, created_by_id,
			origin_user_id, prompt, slot_id, scheduled_at, status, work_item_id, created_at
		) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9::uuid,$10,$11,$12,'queued',$13,$12)
		RETURNING `+wakeupColumns,
		wakeupID, workspaceID, agentID, SourceManualWake, actor.ID, childProvenance, actor.Kind, actor.ID,
		actor.UserID, prompt, slotID, now, work.ID))
	if err != nil {
		return Wakeup{}, v1.NewAPIError(v1.ErrInternal, nil)
	}
	if err := audit.Write(ctx, tx, audit.Entry{
		WorkspaceID: workspaceID,
		ActorKind:   actor.Kind,
		ActorID:     actor.ID,
		Action:      "bot.woken",
		TargetKind:  "agent",
		TargetID:    agentID,
		RequestID:   meta.RequestID,
		TraceID:     meta.TraceID,
		Details: map[string]any{
			"wakeup_id": wakeup.ID,
			"slot_id":   slotID,
		},
	}); err != nil {
		return Wakeup{}, v1.NewAPIError(v1.ErrInternal, nil)
	}
	if err := tx.Commit(ctx); err != nil {
		return Wakeup{}, v1.NewAPIError(v1.ErrInternal, nil)
	}

	s.emitWakeupUpdated(ctx, workspaceID, actor.eventSource(), wakeup, meta)
	return wakeup, nil
}

func applyConfigPatch(cfg *botRow, item agent.Agent, in UpdateInput) error {
	if in.AutonomyPaused != nil {
		cfg.AutonomyPaused = *in.AutonomyPaused
	}
	if in.DelegatedBy != nil {
		if trimmed := strings.TrimSpace(*in.DelegatedBy); trimmed != "" {
			cfg.DelegatedBy = trimmed
		}
	}
	if in.WakeSlotID != nil {
		slotID := strings.TrimSpace(*in.WakeSlotID)
		if err := validateSlotExists(item, slotID); err != nil {
			return err
		}
		cfg.WakeSlotID = slotID
	}
	if in.QuietHours != nil {
		qh, err := NormalizeQuietHours(*in.QuietHours)
		if err != nil {
			return err
		}
		cfg.QuietHours = qh
	}
	if in.DailyWakeLimit != nil {
		if *in.DailyWakeLimit < 0 || *in.DailyWakeLimit > MaxDailyWakeLimit {
			return invalid("daily_wake_limit", "out_of_range")
		}
		cfg.DailyWakeLimit = *in.DailyWakeLimit
	}
	if in.DailyTokenBudget != nil {
		if *in.DailyTokenBudget < 0 {
			return invalid("daily_token_budget", "out_of_range")
		}
		cfg.DailyTokenBudget = *in.DailyTokenBudget
	}
	if in.MinWakeIntervalSeconds != nil {
		if *in.MinWakeIntervalSeconds < 0 || *in.MinWakeIntervalSeconds > MaxMinWakeIntervalSeconds {
			return invalid("min_wake_interval_seconds", "out_of_range")
		}
		cfg.MinWakeIntervalSeconds = *in.MinWakeIntervalSeconds
	}
	if in.HeartbeatEnabled != nil {
		cfg.HeartbeatEnabled = *in.HeartbeatEnabled
	}
	if in.DesktopPreference != nil {
		pref := strings.TrimSpace(*in.DesktopPreference)
		if !v1.IsValidDesktopPreference(pref) {
			return invalid("desktop_preference", "invalid_value")
		}
		cfg.DesktopPreference = pref
	}
	if in.DesktopSource != nil {
		src := strings.TrimSpace(*in.DesktopSource)
		if !v1.IsValidDesktopSource(src) {
			return invalid("desktop_source", "invalid_value")
		}
		cfg.DesktopSource = src
	}
	effectiveSource := normalizeDesktopSource(cfg.DesktopSource)
	if in.DesktopMachineID != nil {
		mid := strings.TrimSpace(*in.DesktopMachineID)
		if mid != "" {
			if effectiveSource == v1.DesktopSourceLocal {
				return invalid("desktop_machine_id", "desktop_source_local_only")
			}
			if _, err := uuid.Parse(mid); err != nil {
				return invalid("desktop_machine_id", "invalid_uuid")
			}
		}
		cfg.DesktopMachineID = mid
	} else if effectiveSource == v1.DesktopSourceLocal {
		cfg.DesktopMachineID = ""
	}
	if in.HeartbeatIntervalMinutes != nil {
		if *in.HeartbeatIntervalMinutes < MinHeartbeatIntervalMinutes || *in.HeartbeatIntervalMinutes > MaxHeartbeatIntervalMinutes {
			return invalid("heartbeat_interval_minutes", "out_of_range")
		}
		cfg.HeartbeatIntervalMinutes = *in.HeartbeatIntervalMinutes
	}
	if in.HeartbeatPrompt != nil {
		trimmed := strings.TrimSpace(*in.HeartbeatPrompt)
		if utf8.RuneCountInString(trimmed) > MaxHeartbeatPromptRunes {
			return invalid("heartbeat_prompt", "too_long")
		}
		cfg.HeartbeatPrompt = trimmed
	}
	return nil
}

func computeNextHeartbeat(cfg botRow, now time.Time, reset bool) *time.Time {
	if !cfg.Enabled || cfg.AutonomyPaused || !cfg.HeartbeatEnabled {
		return nil
	}
	interval := cfg.HeartbeatIntervalMinutes
	if interval < MinHeartbeatIntervalMinutes {
		interval = DefaultHeartbeatIntervalMinutes
	}
	if !reset && cfg.NextHeartbeatAt != nil && cfg.NextHeartbeatAt.After(now) {
		return utcPtr(cfg.NextHeartbeatAt)
	}
	next := now.Add(time.Duration(interval) * time.Minute).UTC()
	return &next
}

func (s *Service) deriveStatus(ctx context.Context, workspaceID string, item agent.Agent, cfg Config) (Status, error) {
	now := s.now().UTC()
	dayStart, dayEnd := DayWindow(cfg.QuietHours.Timezone, now)
	status := Status{
		MemoryMaxBytes: DefaultMemoryMaxBytes,
		BrowserSession: BrowserSessionName(item.ID),
	}

	// Active run check (leased or running).
	var activeRunID, activeRunTopicID, activeRunTopicTitle, activeSource string
	var activeStartedAt *time.Time
	err := s.pool.QueryRow(ctx, `
		SELECT r.id::text, r.topic_id::text, coalesce(t.title, ''),
		       coalesce(ra.started_at, r.created_at), coalesce(bw.source, '')
		FROM runs r
		LEFT JOIN topics t ON t.workspace_id = r.workspace_id AND t.id = r.topic_id
		LEFT JOIN run_attempts ra ON ra.id = r.current_attempt_id AND ra.workspace_id = r.workspace_id
		LEFT JOIN agent_bot_wakeups bw ON bw.workspace_id = r.workspace_id
		  AND (bw.run_id = r.id OR bw.work_item_id = r.work_item_id)
		WHERE r.workspace_id = $1 AND r.agent_id = $2 AND r.state IN ('leased', 'running')
		ORDER BY r.created_at ASC
		LIMIT 1`, workspaceID, item.ID).Scan(&activeRunID, &activeRunTopicID, &activeRunTopicTitle, &activeStartedAt, &activeSource)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return Status{}, unavailable()
	}
	working := activeRunID != ""
	status.ActiveRunID = activeRunID
	status.ActiveRunTopicID = activeRunTopicID
	status.ActiveRunTopicTitle = activeRunTopicTitle
	status.ActiveRunStartedAt = utcPtr(activeStartedAt)
	status.ActiveWakeupSource = activeSource

	// Queued work/run/wakeup check.
	var queued bool
	if err := s.pool.QueryRow(ctx, `
		SELECT EXISTS (
			SELECT 1 FROM runs
			WHERE workspace_id = $1 AND agent_id = $2 AND state IN ('queued', 'waiting')
		) OR EXISTS (
			SELECT 1 FROM topic_work_items
			WHERE workspace_id = $1 AND agent_id = $2 AND state = 'pending'
		) OR EXISTS (
			SELECT 1 FROM agent_bot_wakeups
			WHERE workspace_id = $1 AND agent_id = $2 AND status = 'queued'
		)`, workspaceID, item.ID).Scan(&queued); err != nil {
		return Status{}, unavailable()
	}

	// Pending single-use elevation approvals.
	if err := s.pool.QueryRow(ctx, `
		SELECT count(*) FROM operation_journal
		WHERE workspace_id = $1 AND agent_id = $2 AND state = 'requested' AND expires_at > $3`,
		workspaceID, item.ID, now).Scan(&status.PendingApprovalCount); err != nil {
		return Status{}, unavailable()
	}

	// Active human takeover requests (pending or in_control, excluding expired).
	if err := s.pool.QueryRow(ctx, `
		SELECT count(*),
		       coalesce((
		           SELECT id::text FROM agent_bot_takeovers
		           WHERE workspace_id = $1 AND agent_id = $2
		             AND status IN ('pending', 'in_control') AND expires_at > $3
		           ORDER BY (status = 'in_control') DESC, created_at DESC
		           LIMIT 1
		       ), ''),
		       coalesce((
		           SELECT status FROM agent_bot_takeovers
		           WHERE workspace_id = $1 AND agent_id = $2
		             AND status IN ('pending', 'in_control') AND expires_at > $3
		           ORDER BY (status = 'in_control') DESC, created_at DESC
		           LIMIT 1
		       ), '')
		FROM agent_bot_takeovers
		WHERE workspace_id = $1 AND agent_id = $2
		  AND status IN ('pending', 'in_control') AND expires_at > $3`,
		workspaceID, item.ID, now).Scan(&status.PendingTakeoverCount, &status.ActiveTakeoverID, &status.ActiveTakeoverStatus); err != nil {
		return Status{}, unavailable()
	}

	// Autonomous wakeup count today, zero-token skips today, pending followups, and next scheduled followup.
	var nextFollowup *time.Time
	if err := s.pool.QueryRow(ctx, `
		SELECT
			count(*) FILTER (
				WHERE `+autonomousWakeupSQL+`
				  AND status IN ('queued', 'running', 'completed', 'silent', 'failed')
				  AND ((scheduled_at >= $3 AND scheduled_at < $4)
				       OR (finished_at IS NOT NULL AND finished_at >= $3 AND finished_at < $4))
			),
			count(*) FILTER (
				WHERE status IN ('skipped_unchanged', 'skipped_filtered')
				  AND finished_at IS NOT NULL AND finished_at >= $3 AND finished_at < $4
			),
			count(*) FILTER (WHERE source = 'followup' AND status = 'scheduled'),
			min(scheduled_at) FILTER (WHERE status = 'scheduled')
		FROM agent_bot_wakeups
		WHERE workspace_id = $1 AND agent_id = $2`,
		workspaceID, item.ID, dayStart, dayEnd).Scan(
		&status.TodayWakeCount, &status.TodayZeroTokenSkips, &status.PendingFollowupCount, &nextFollowup,
	); err != nil {
		return Status{}, unavailable()
	}

	// Last finished or active wakeup for timeline summary.
	var lastWakeAt *time.Time
	var lastWakeStatus string
	err = s.pool.QueryRow(ctx, `
		SELECT coalesce(finished_at, scheduled_at), status
		FROM agent_bot_wakeups
		WHERE workspace_id = $1 AND agent_id = $2 AND status <> 'scheduled'
		ORDER BY coalesce(finished_at, created_at) DESC
		LIMIT 1`, workspaceID, item.ID).Scan(&lastWakeAt, &lastWakeStatus)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return Status{}, unavailable()
	}
	status.LastWakeAt = utcPtr(lastWakeAt)
	status.LastWakeStatus = lastWakeStatus

	// Token consumption today across all attempts for this agent.
	status.TodayTokenUsage, err = s.todayTokenUsage(ctx, s.pool, workspaceID, item.ID, dayStart, dayEnd)
	if err != nil {
		return Status{}, err
	}

	// Open Work todos count.
	if err := s.pool.QueryRow(ctx, `
		SELECT count(*) FROM agent_bot_todos
		WHERE workspace_id = $1 AND agent_id = $2 AND status = 'open'`,
		workspaceID, item.ID).Scan(&status.OpenTodoCount); err != nil {
		return Status{}, unavailable()
	}

	// Bound routines count and earliest scheduled run.
	var nextRoutine *time.Time
	if err := s.pool.QueryRow(ctx, `
		SELECT count(*), min(next_run_at) FILTER (WHERE enabled AND next_run_at IS NOT NULL)
		FROM workflows
		WHERE workspace_id = $1 AND bot_agent_id = $2 AND deleted_at IS NULL AND archived_at IS NULL`,
		workspaceID, item.ID).Scan(&status.RoutineCount, &nextRoutine); err != nil {
		return Status{}, unavailable()
	}

	// Configured watchers and inbound webhooks counts.
	if err := s.pool.QueryRow(ctx, `
		SELECT
			(SELECT count(*) FROM agent_bot_watchers WHERE workspace_id = $1 AND agent_id = $2),
			(SELECT count(*) FROM agent_bot_webhooks WHERE workspace_id = $1 AND agent_id = $2)`,
		workspaceID, item.ID).Scan(&status.WatcherCount, &status.WebhookCount); err != nil {
		return Status{}, unavailable()
	}

	// Memory usage summary.
	var memBytes, memMax int
	err = s.pool.QueryRow(ctx, `
		SELECT octet_length(content), max_bytes
		FROM agent_bot_memories
		WHERE workspace_id = $1 AND agent_id = $2`,
		workspaceID, item.ID).Scan(&memBytes, &memMax)
	if err == nil {
		status.MemoryBytes = memBytes
		status.MemoryMaxBytes = memMax
	} else if !errors.Is(err, pgx.ErrNoRows) {
		return Status{}, unavailable()
	}

	if err := s.pool.QueryRow(ctx, `
		SELECT count(*)
		FROM agent_bot_memory_entries
		WHERE workspace_id = $1 AND agent_id = $2 AND status = 'active'`,
		workspaceID, item.ID).Scan(&status.MemoryEntryCount); err != nil {
		return Status{}, unavailable()
	}

	if cfg.Enabled && !cfg.AutonomyPaused {
		status.NextWakeAt = earliestTime(nextFollowup, nextRoutine, cfg.NextHeartbeatAt)
	}
	status.State = DeriveState(StateFacts{
		AgentEnabled:     item.Enabled,
		AgentArchived:    item.ArchivedAt != nil,
		BotEnabled:       cfg.Enabled,
		Offline:          IsAgentOffline(item),
		Working:          working,
		Queued:           queued,
		PendingApprovals: status.PendingApprovalCount,
		PendingTakeovers: status.PendingTakeoverCount,
		DailyWakeLimit:   cfg.DailyWakeLimit,
		TodayWakeCount:   status.TodayWakeCount,
		DailyTokenBudget: cfg.DailyTokenBudget,
		TodayTokenUsage:  status.TodayTokenUsage,
		AutonomyPaused:   cfg.AutonomyPaused,
	})
	return status, nil
}

func (s *Service) todayTokenUsage(ctx context.Context, q rowQuerier, workspaceID, agentID string, from, to time.Time) (int64, error) {
	var total int64
	err := q.QueryRow(ctx, `
		SELECT coalesce(sum(
			CASE WHEN jsonb_typeof(ra.usage -> 'input_tokens') = 'number'
			     THEN (ra.usage ->> 'input_tokens')::bigint ELSE 0 END +
			CASE WHEN jsonb_typeof(ra.usage -> 'output_tokens') = 'number'
			     THEN (ra.usage ->> 'output_tokens')::bigint ELSE 0 END), 0)
		FROM run_attempts ra
		JOIN runs r ON r.workspace_id = ra.workspace_id AND r.id = ra.run_id
		WHERE ra.workspace_id = $1 AND r.agent_id = $2 AND ra.created_at >= $3 AND ra.created_at < $4`,
		workspaceID, agentID, from, to).Scan(&total)
	if err != nil {
		return 0, unavailable()
	}
	return total, nil
}

// LoadAgentSummaries implements agent.BotSummaryLoader and batch-loads lightweight Bot summaries
// for rendered agents with constant query count (zero N+1).
func (s *Service) LoadAgentSummaries(ctx context.Context, workspaceID string, items []agent.Agent) (map[string]agent.BotSummary, error) {
	out := make(map[string]agent.BotSummary)
	if len(items) == 0 {
		return out, nil
	}
	agentIDs := make([]string, 0, len(items))
	byID := make(map[string]agent.Agent, len(items))
	for _, item := range items {
		agentIDs = append(agentIDs, item.ID)
		byID[item.ID] = item
	}

	rows, err := s.pool.Query(ctx, `
		SELECT agent_id::text, enabled, autonomy_paused, coalesce(home_topic_id::text, ''),
		       quiet_hours, daily_wake_limit, daily_token_budget, next_heartbeat_at
		FROM agent_bots
		WHERE workspace_id = $1 AND agent_id = ANY($2::uuid[])`,
		workspaceID, agentIDs)
	if err != nil {
		return nil, unavailable()
	}
	defer rows.Close()

	type metaRow struct {
		agentID          string
		enabled          bool
		paused           bool
		homeTopicID      string
		quietHours       QuietHours
		dailyWakeLimit   int
		dailyTokenBudget int64
		nextHeartbeat    *time.Time
	}
	bots := make([]metaRow, 0)
	enabledIDs := make([]string, 0)
	for rows.Next() {
		var m metaRow
		var qhRaw []byte
		if err := rows.Scan(&m.agentID, &m.enabled, &m.paused, &m.homeTopicID,
			&qhRaw, &m.dailyWakeLimit, &m.dailyTokenBudget, &m.nextHeartbeat); err != nil {
			return nil, unavailable()
		}
		m.quietHours = decodeQuietHours(qhRaw)
		m.nextHeartbeat = utcPtr(m.nextHeartbeat)
		bots = append(bots, m)
		if m.enabled {
			enabledIDs = append(enabledIDs, m.agentID)
		}
	}
	if rows.Err() != nil {
		return nil, unavailable()
	}
	if len(bots) == 0 {
		return out, nil
	}

	now := s.now().UTC()
	workingMap := map[string]bool{}
	queuedMap := map[string]bool{}
	approvalsMap := map[string]int{}
	takeoversMap := map[string]int{}
	nextFollowupMap := map[string]*time.Time{}
	nextRoutineMap := map[string]*time.Time{}
	wakeCountMap := map[string]int{}
	tokenUsageMap := map[string]int64{}

	if len(enabledIDs) > 0 {
		// Batch active and queued runs.
		rRows, err := s.pool.Query(ctx, `
			SELECT agent_id::text,
			       bool_or(state IN ('leased', 'running')),
			       bool_or(state IN ('queued', 'waiting'))
			FROM runs
			WHERE workspace_id = $1 AND agent_id = ANY($2::uuid[])
			  AND state IN ('queued', 'leased', 'running', 'waiting')
			GROUP BY agent_id`, workspaceID, enabledIDs)
		if err != nil {
			return nil, unavailable()
		}
		for rRows.Next() {
			var id string
			var w, q bool
			if err := rRows.Scan(&id, &w, &q); err != nil {
				rRows.Close()
				return nil, unavailable()
			}
			workingMap[id] = w
			if q {
				queuedMap[id] = true
			}
		}
		rRows.Close()

		// Batch pending topic work items.
		wRows, err := s.pool.Query(ctx, `
			SELECT DISTINCT agent_id::text
			FROM topic_work_items
			WHERE workspace_id = $1 AND agent_id = ANY($2::uuid[]) AND state = 'pending'`,
			workspaceID, enabledIDs)
		if err != nil {
			return nil, unavailable()
		}
		for wRows.Next() {
			var id string
			if err := wRows.Scan(&id); err != nil {
				wRows.Close()
				return nil, unavailable()
			}
			queuedMap[id] = true
		}
		wRows.Close()

		// Batch pending elevation requests.
		opRows, err := s.pool.Query(ctx, `
			SELECT agent_id::text, count(*)
			FROM operation_journal
			WHERE workspace_id = $1 AND agent_id = ANY($2::uuid[])
			  AND state = 'requested' AND expires_at > $3
			GROUP BY agent_id`, workspaceID, enabledIDs, now)
		if err != nil {
			return nil, unavailable()
		}
		for opRows.Next() {
			var id string
			var cnt int
			if err := opRows.Scan(&id, &cnt); err != nil {
				opRows.Close()
				return nil, unavailable()
			}
			approvalsMap[id] = cnt
		}
		opRows.Close()

		// Batch active human takeover requests.
		tkActiveRows, err := s.pool.Query(ctx, `
			SELECT agent_id::text, count(*)
			FROM agent_bot_takeovers
			WHERE workspace_id = $1 AND agent_id = ANY($2::uuid[])
			  AND status IN ('pending', 'in_control') AND expires_at > $3
			GROUP BY agent_id`, workspaceID, enabledIDs, now)
		if err != nil {
			return nil, unavailable()
		}
		for tkActiveRows.Next() {
			var id string
			var cnt int
			if err := tkActiveRows.Scan(&id, &cnt); err != nil {
				tkActiveRows.Close()
				return nil, unavailable()
			}
			takeoversMap[id] = cnt
		}
		tkActiveRows.Close()

		// Batch earliest scheduled wakeup and queued wakeup flags.
		nfRows, err := s.pool.Query(ctx, `
			SELECT agent_id::text,
			       bool_or(status = 'queued'),
			       min(scheduled_at) FILTER (WHERE status = 'scheduled')
			FROM agent_bot_wakeups
			WHERE workspace_id = $1 AND agent_id = ANY($2::uuid[])
			  AND status IN ('scheduled', 'queued')
			GROUP BY agent_id`, workspaceID, enabledIDs)
		if err != nil {
			return nil, unavailable()
		}
		for nfRows.Next() {
			var id string
			var q bool
			var next *time.Time
			if err := nfRows.Scan(&id, &q, &next); err != nil {
				nfRows.Close()
				return nil, unavailable()
			}
			if q {
				queuedMap[id] = true
			}
			nextFollowupMap[id] = utcPtr(next)
		}
		nfRows.Close()

		// Batch earliest bound workflow routine run.
		wfRows, err := s.pool.Query(ctx, `
			SELECT bot_agent_id::text, min(next_run_at)
			FROM workflows
			WHERE workspace_id = $1 AND bot_agent_id = ANY($2::uuid[])
			  AND enabled AND deleted_at IS NULL AND archived_at IS NULL AND next_run_at IS NOT NULL
			GROUP BY bot_agent_id`, workspaceID, enabledIDs)
		if err != nil {
			return nil, unavailable()
		}
		for wfRows.Next() {
			var id string
			var next *time.Time
			if err := wfRows.Scan(&id, &next); err != nil {
				wfRows.Close()
				return nil, unavailable()
			}
			nextRoutineMap[id] = utcPtr(next)
		}
		wfRows.Close()

		// Compute the widest day-window across enabled bots' timezones so wake counts and token
		// usage are each fetched in a single batched query, then bucketed per bot timezone.
		var minStart, maxEnd time.Time
		dayBounds := make(map[string][2]time.Time, len(enabledIDs))
		for _, m := range bots {
			if !m.enabled {
				continue
			}
			st, en := DayWindow(m.quietHours.Timezone, now)
			dayBounds[m.agentID] = [2]time.Time{st, en}
			if minStart.IsZero() || st.Before(minStart) {
				minStart = st
			}
			if maxEnd.IsZero() || en.After(maxEnd) {
				maxEnd = en
			}
		}

		// Batched autonomous wakeups in window.
		bwRows, err := s.pool.Query(ctx, `
			SELECT agent_id::text, scheduled_at, finished_at
			FROM agent_bot_wakeups
			WHERE workspace_id = $1 AND agent_id = ANY($2::uuid[])
			  AND `+autonomousWakeupSQL+`
			  AND status IN ('queued', 'running', 'completed', 'silent', 'failed')
			  AND ((scheduled_at >= $3 AND scheduled_at < $4)
			       OR (finished_at IS NOT NULL AND finished_at >= $3 AND finished_at < $4))`,
			workspaceID, enabledIDs, minStart, maxEnd)
		if err != nil {
			return nil, unavailable()
		}
		for bwRows.Next() {
			var id string
			var sched time.Time
			var fin *time.Time
			if err := bwRows.Scan(&id, &sched, &fin); err != nil {
				bwRows.Close()
				return nil, unavailable()
			}
			bounds := dayBounds[id]
			schedUTC := sched.UTC()
			inDay := !schedUTC.Before(bounds[0]) && schedUTC.Before(bounds[1])
			if !inDay && fin != nil {
				finUTC := fin.UTC()
				inDay = !finUTC.Before(bounds[0]) && finUTC.Before(bounds[1])
			}
			if inDay {
				wakeCountMap[id]++
			}
		}
		bwRows.Close()

		// Batched token attempts only for bots with an explicit daily_token_budget.
		budgetIDs := make([]string, 0)
		for _, m := range bots {
			if m.enabled && m.dailyTokenBudget > 0 {
				budgetIDs = append(budgetIDs, m.agentID)
			}
		}
		if len(budgetIDs) > 0 {
			tkRows, err := s.pool.Query(ctx, `
				SELECT r.agent_id::text, ra.created_at,
				       CASE WHEN jsonb_typeof(ra.usage -> 'input_tokens') = 'number'
				            THEN (ra.usage ->> 'input_tokens')::bigint ELSE 0 END +
				       CASE WHEN jsonb_typeof(ra.usage -> 'output_tokens') = 'number'
				            THEN (ra.usage ->> 'output_tokens')::bigint ELSE 0 END
				FROM run_attempts ra
				JOIN runs r ON r.workspace_id = ra.workspace_id AND r.id = ra.run_id
				WHERE ra.workspace_id = $1 AND r.agent_id = ANY($2::uuid[])
				  AND ra.created_at >= $3 AND ra.created_at < $4`,
				workspaceID, budgetIDs, minStart, maxEnd)
			if err != nil {
				return nil, unavailable()
			}
			for tkRows.Next() {
				var id string
				var createdAt time.Time
				var tokens int64
				if err := tkRows.Scan(&id, &createdAt, &tokens); err != nil {
					tkRows.Close()
					return nil, unavailable()
				}
				bounds := dayBounds[id]
				c := createdAt.UTC()
				if !c.Before(bounds[0]) && c.Before(bounds[1]) {
					tokenUsageMap[id] += tokens
				}
			}
			tkRows.Close()
		}
	}

	for _, m := range bots {
		item := byID[m.agentID]
		var nextWake *time.Time
		if m.enabled && !m.paused {
			nextWake = earliestTime(nextFollowupMap[m.agentID], nextRoutineMap[m.agentID], m.nextHeartbeat)
		}
		out[m.agentID] = agent.BotSummary{
			Enabled:        m.enabled,
			AutonomyPaused: m.paused,
			HomeTopicID:    m.homeTopicID,
			NextWakeAt:     nextWake,
			State: DeriveState(StateFacts{
				AgentEnabled:     item.Enabled,
				AgentArchived:    item.ArchivedAt != nil,
				BotEnabled:       m.enabled,
				Offline:          IsAgentOffline(item),
				Working:          workingMap[m.agentID],
				Queued:           queuedMap[m.agentID],
				PendingApprovals: approvalsMap[m.agentID],
				PendingTakeovers: takeoversMap[m.agentID],
				DailyWakeLimit:   m.dailyWakeLimit,
				TodayWakeCount:   wakeCountMap[m.agentID],
				DailyTokenBudget: m.dailyTokenBudget,
				TodayTokenUsage:  tokenUsageMap[m.agentID],
				AutonomyPaused:   m.paused,
			}),
		}
	}
	return out, nil
}

func (a Actor) eventSource() v1.EventSource {
	switch a.Kind {
	case "agent":
		return v1.EventSource{Kind: v1.SourceKindAgent, ID: nonEmpty(a.ID, "agent")}
	case "system":
		return v1.EventSource{Kind: v1.SourceKindSystem, ID: nonEmpty(a.ID, "bot-scheduler")}
	default:
		return v1.EventSource{Kind: v1.SourceKindUser, ID: nonEmpty(a.ID, a.UserID, "user")}
	}
}

func (s *Service) emit(ctx context.Context, workspaceID string, eventType v1.EventType, source v1.EventSource, subject v1.Subject, payload any, meta RequestMeta) {
	if s.pub == nil || s.pub.Journal == nil {
		return
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		return
	}
	traceID := nonEmpty(meta.TraceID, meta.RequestID, uuid.NewString())
	env := v1.EventEnvelope{
		EventID:       uuid.NewString(),
		Type:          eventType,
		SchemaVersion: v1.SchemaVersion,
		WorkspaceID:   workspaceID,
		OccurredAt:    s.now().UTC(),
		Source:        source,
		Subject:       subject,
		Causality:     v1.Causality{TraceID: traceID},
		Payload:       raw,
	}
	emitCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 3*time.Second)
	defer cancel()
	if _, err := s.pub.Append(emitCtx, env); err != nil {
		s.logger.Warn("bot_event_emit_failed", "type", string(eventType), "workspace_id", workspaceID, "error", err)
	}
}

func (s *Service) emitBotUpdated(ctx context.Context, workspaceID string, actor Actor, view View, meta RequestMeta) {
	s.emit(ctx, workspaceID, v1.EventBotUpdated, actor.eventSource(),
		v1.Subject{AgentID: view.AgentID, TopicID: view.HomeTopicID},
		v1.BotUpdatedPayload{
			Enabled:        view.Enabled,
			AutonomyPaused: view.AutonomyPaused,
			State:          view.Status.State,
			HomeTopicID:    view.HomeTopicID,
			Version:        view.Version,
		}, meta)
}

func (s *Service) emitMemoryUpdated(ctx context.Context, workspaceID string, actor Actor, mem Memory, meta RequestMeta) {
	s.emit(ctx, workspaceID, v1.EventBotMemoryUpdated, actor.eventSource(),
		v1.Subject{AgentID: mem.AgentID},
		v1.BotMemoryUpdatedPayload{
			SizeBytes:     mem.SizeBytes,
			MaxBytes:      mem.MaxBytes,
			Version:       mem.Version,
			UpdatedByKind: mem.UpdatedByKind,
			UpdatedByID:   mem.UpdatedByID,
		}, meta)
}

func (s *Service) emitMemoryEntryUpdated(ctx context.Context, workspaceID string, actor Actor, agentID, entryID, action, kind, status string, version int, meta RequestMeta) {
	s.emit(ctx, workspaceID, v1.EventBotMemoryEntryUpdated, actor.eventSource(),
		v1.Subject{AgentID: agentID},
		v1.BotMemoryEntryUpdatedPayload{
			EntryID: entryID,
			Action:  action,
			Kind:    kind,
			Status:  status,
			Version: version,
		}, meta)
}

func (s *Service) emitTodoUpdated(ctx context.Context, workspaceID string, actor Actor, agentID, todoID, action, status string, version int, meta RequestMeta) {
	s.emit(ctx, workspaceID, v1.EventBotTodoUpdated, actor.eventSource(),
		v1.Subject{AgentID: agentID},
		v1.BotTodoUpdatedPayload{
			TodoID:  todoID,
			Action:  action,
			Status:  status,
			Version: version,
		}, meta)
}

func (s *Service) emitWakeupUpdated(ctx context.Context, workspaceID string, source v1.EventSource, w Wakeup, meta RequestMeta) {
	s.emit(ctx, workspaceID, v1.EventBotWakeupUpdated, source,
		v1.Subject{AgentID: w.AgentID, RunID: w.RunID},
		v1.BotWakeupUpdatedPayload{
			WakeupID: w.ID,
			Source:   w.Source,
			Status:   w.Status,
			RunID:    w.RunID,
			TodoID:   w.TodoID,
			Reason:   w.Reason,
		}, meta)
}

func (s *Service) emitWatcherUpdated(ctx context.Context, workspaceID string, source v1.EventSource, w Watcher, action string, meta RequestMeta) {
	s.emit(ctx, workspaceID, v1.EventBotWatcherUpdated, source,
		v1.Subject{AgentID: w.AgentID},
		v1.BotWatcherUpdatedPayload{
			WatcherID: w.ID,
			Action:    action,
			Kind:      w.Kind,
			Enabled:   w.Enabled,
			Version:   w.Version,
		}, meta)
}

func (s *Service) emitWebhookUpdated(ctx context.Context, workspaceID string, source v1.EventSource, wh Webhook, action string, meta RequestMeta) {
	s.emit(ctx, workspaceID, v1.EventBotWebhookUpdated, source,
		v1.Subject{AgentID: wh.AgentID},
		v1.BotWebhookUpdatedPayload{
			WebhookID: wh.ID,
			Action:    action,
			Enabled:   wh.Enabled,
			Version:   wh.Version,
		}, meta)
}

func (s *Service) emitTakeoverUpdated(ctx context.Context, workspaceID string, source v1.EventSource, tk Takeover, action string, meta RequestMeta) {
	s.emit(ctx, workspaceID, v1.EventBotTakeoverUpdated, source,
		v1.Subject{AgentID: tk.AgentID, TopicID: tk.TopicID},
		v1.BotTakeoverUpdatedPayload{
			TakeoverID:       tk.ID,
			Action:           action,
			Status:           tk.Status,
			ControllerUserID: tk.ControllerUserID,
			ResumeWakeupID:   tk.ResumeWakeupID,
			Version:          tk.Version,
		}, meta)
}

func nonEmpty(values ...string) string {
	for _, value := range values {
		if trimmed := strings.TrimSpace(value); trimmed != "" {
			return trimmed
		}
	}
	return ""
}
