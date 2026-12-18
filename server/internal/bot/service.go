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

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/server/internal/agent"
	"github.com/podgents/podgents/server/internal/events"
	"github.com/podgents/podgents/server/internal/llm"
	"github.com/podgents/podgents/server/internal/notification"
	"github.com/podgents/podgents/server/internal/sqlkit"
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

func loadBotRow(ctx context.Context, q sqlkit.Querier, workspaceID, agentID string, forUpdate bool) (botRow, bool, error) {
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
	if sqlkit.IsNotFound(err) {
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
	qh := sqlkit.UnmarshalJSONOr(raw, DefaultQuietHours())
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

func (s *Service) verifyDelegator(ctx context.Context, q sqlkit.Querier, workspaceID string, item agent.Agent, userID string) error {
	if _, err := uuid.Parse(userID); err != nil {
		return invalid("delegated_by", "invalid_uuid")
	}
	exists, err := sqlkit.QueryScalar[bool](ctx, q, `
		SELECT EXISTS (
			SELECT 1 FROM workspace_members
			WHERE workspace_id = $1 AND user_id = $2 AND removed_at IS NULL
		)`, workspaceID, userID)
	if err != nil {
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

func (s *Service) verifyDesktopMachine(ctx context.Context, q sqlkit.Querier, workspaceID, machineID string) error {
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
	return sqlkit.NullString(strings.TrimSpace(raw))
}

func (s *Service) isDelegatorEligible(ctx context.Context, q sqlkit.Querier, workspaceID, visibility, createdBy, delegatedBy string) (bool, error) {
	if delegatedBy == "" {
		return false, nil
	}
	if visibility == "private" && createdBy != delegatedBy {
		return false, nil
	}
	active, err := sqlkit.QueryScalar[bool](ctx, q, `
		SELECT EXISTS (
			SELECT 1 FROM workspace_members
			WHERE workspace_id = $1 AND user_id = $2 AND removed_at IS NULL
		)`, workspaceID, delegatedBy)
	if err != nil {
		return false, unavailable()
	}
	return active, nil
}

// Get returns the bot configuration and real-time fact-derived status for an agent.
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
