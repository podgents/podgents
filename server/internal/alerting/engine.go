package alerting

import (
	"context"
	"log/slog"
	"sync"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/podgents/podgents/server/internal/sqlkit"
)

const (
	defaultEvalTickInterval  = 15 * time.Second
	defaultBuiltinSyncPeriod = 2 * time.Minute
	alertingEngineLockKey    = int64(781029384710399)
	maxConcurrentAlertHooks  = 8
	alertHookTimeout         = 15 * time.Second
	alertChannelSendTimeout  = 15 * time.Second
)

// Engine runs the background alert rule evaluator under a single-leader PostgreSQL advisory lock.
type Engine struct {
	svc        *Service
	pool       *pgxpool.Pool
	logger     *slog.Logger
	leaderConn *pgxpool.Conn
	lastSync   time.Time
	hookSem    chan struct{}
	hookWG     sync.WaitGroup
}

// NewEngine constructs the background alert evaluation engine.
func NewEngine(svc *Service, logger *slog.Logger) *Engine {
	if logger == nil {
		logger = slog.Default()
	}
	var pool *pgxpool.Pool
	if svc != nil {
		pool = svc.pool
	}
	return &Engine{
		svc:     svc,
		pool:    pool,
		logger:  logger,
		hookSem: make(chan struct{}, maxConcurrentAlertHooks),
	}
}

// WaitHooks blocks until all asynchronously dispatched alert hooks have finished.
func (e *Engine) WaitHooks() {
	e.hookWG.Wait()
}

func (e *Engine) dispatchHook(ctx context.Context, hook AlertHook, ev Event, rule Rule) {
	if hook == nil {
		return
	}
	sem := e.hookSem
	e.hookWG.Add(1)
	go func() {
		defer e.hookWG.Done()
		if sem != nil {
			sem <- struct{}{}
			defer func() { <-sem }()
		}
		defer func() {
			if rec := recover(); rec != nil {
				e.logger.Error("alert_hook_panic", "event_id", ev.ID, "rule_id", rule.ID, "panic", rec)
			}
		}()
		hookCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), alertHookTimeout)
		defer cancel()
		hook(hookCtx, ev, rule)
	}()
}

func (e *Engine) ensureLeader(ctx context.Context) bool {
	if e.leaderConn != nil {
		if ok, err := sqlkit.QueryScalar[bool](ctx, e.leaderConn, "SELECT true"); err == nil && ok {
			return true
		}
		e.leaderConn.Release()
		e.leaderConn = nil
	}
	conn, err := e.pool.Acquire(ctx)
	if err != nil {
		return false
	}
	if acquired, err := sqlkit.QueryScalar[bool](ctx, conn, "SELECT pg_try_advisory_lock($1)", alertingEngineLockKey); err != nil || !acquired {
		conn.Release()
		return false
	}
	e.leaderConn = conn
	return true
}

func (e *Engine) releaseLeader() {
	if e.leaderConn == nil {
		return
	}
	_, _ = e.leaderConn.Exec(context.Background(), "SELECT pg_advisory_unlock($1)", alertingEngineLockKey)
	e.leaderConn.Release()
	e.leaderConn = nil
}

// Run starts the alert evaluation loop until ctx is canceled.
func (e *Engine) Run(ctx context.Context) {
	if e.pool == nil || e.svc == nil {
		return
	}
	defer func() {
		e.WaitHooks()
		e.releaseLeader()
	}()

	ticker := time.NewTicker(defaultEvalTickInterval)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			if !e.ensureLeader(ctx) {
				continue
			}
			now := e.svc.now()
			if now.Sub(e.lastSync) >= defaultBuiltinSyncPeriod {
				e.syncAllWorkspaces(ctx)
				e.lastSync = now
			}
			e.EvaluateDueRules(ctx, now)
		}
	}
}

func (e *Engine) syncAllWorkspaces(ctx context.Context) {
	ids, err := sqlkit.QueryScalars[string](ctx, e.pool, `SELECT id::text FROM workspaces WHERE deleted_at IS NULL`)
	if err != nil {
		return
	}
	for _, id := range ids {
		if ctx.Err() != nil {
			return
		}
		_ = e.svc.EnsureWorkspaceDefaults(ctx, id)
	}
}

type evalWorkspaceCache struct {
	silences    map[string][]Silence
	targetNames map[string]map[string]string
	channels    map[string][]Channel
}

func newEvalWorkspaceCache() *evalWorkspaceCache {
	return &evalWorkspaceCache{
		silences:    make(map[string][]Silence),
		targetNames: make(map[string]map[string]string),
		channels:    make(map[string][]Channel),
	}
}

func (c *evalWorkspaceCache) getSilences(ctx context.Context, svc *Service, workspaceID string, now time.Time) []Silence {
	if c == nil {
		list, _ := svc.listActiveSilencesRaw(ctx, workspaceID, now)
		return list
	}
	if list, ok := c.silences[workspaceID]; ok {
		return list
	}
	list, _ := svc.listActiveSilencesRaw(ctx, workspaceID, now)
	c.silences[workspaceID] = list
	return list
}

func (c *evalWorkspaceCache) getTargetNames(ctx context.Context, svc *Service, workspaceID string) map[string]string {
	if c == nil {
		return svc.loadTargetNames(ctx, workspaceID)
	}
	if names, ok := c.targetNames[workspaceID]; ok {
		return names
	}
	names := svc.loadTargetNames(ctx, workspaceID)
	c.targetNames[workspaceID] = names
	return names
}

func (c *evalWorkspaceCache) getChannels(ctx context.Context, svc *Service, workspaceID string) ([]Channel, error) {
	if c == nil {
		return svc.listChannelsWithSecrets(ctx, workspaceID)
	}
	if list, ok := c.channels[workspaceID]; ok {
		return list, nil
	}
	list, err := svc.listChannelsWithSecrets(ctx, workspaceID)
	if err != nil {
		return nil, err
	}
	c.channels[workspaceID] = list
	return list, nil
}

// EvaluateDueRules evaluates all enabled rules whose evaluation interval has elapsed.
func (e *Engine) EvaluateDueRules(ctx context.Context, now time.Time) {
	rules, err := sqlkit.QueryAll(ctx, e.pool, `
		SELECT `+ruleSelectColumns+`, 0
		FROM alert_rules r
		JOIN workspaces w ON w.id = r.workspace_id AND w.deleted_at IS NULL
		WHERE r.enabled = true
		  AND (r.last_eval_at IS NULL OR r.last_eval_at + make_interval(secs => r.eval_interval_seconds) <= $1)
		ORDER BY r.last_eval_at NULLS FIRST
		LIMIT 500`, scanRule, now)
	if err != nil {
		e.logger.Warn("alert_due_rules_query_failed", "error", err)
		return
	}

	cache := newEvalWorkspaceCache()
	for _, rule := range rules {
		if ctx.Err() != nil {
			return
		}
		if err := e.evaluateRuleWithCache(ctx, rule, now, cache); err != nil {
			e.logger.Debug("alert_rule_eval_error", "rule_id", rule.ID, "error", err)
		}
	}
}

// EvaluateRule runs one evaluation cycle for a single alert rule, updating pending/firing/resolved state and dispatching notifications.
func (e *Engine) EvaluateRule(ctx context.Context, rule Rule, now time.Time) error {
	return e.evaluateRuleWithCache(ctx, rule, now, nil)
}
