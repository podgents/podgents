package monitoring

import (
	"context"
	"log/slog"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/podgents/podgents/server/internal/infra"
)

const (
	defaultCollectInterval     = 30 * time.Second
	defaultMaintenanceInterval = 6 * time.Hour
	monitoringLeaderLockKey    = int64(781029384710395)
	minRunErrorRateSamples     = 5
	restartRateWindow          = 15 * time.Minute
)

type restartDeltaEvent struct {
	at    time.Time
	delta int
}

// Collector periodically gathers default cluster and container metrics into the PostgreSQL time-series store
// and runs partition maintenance under a single-leader PostgreSQL advisory lock.
type Collector struct {
	pool   *pgxpool.Pool
	store  *PGStore
	svc    *Service
	infra  *infra.Service
	logger *slog.Logger

	leaderConn        *pgxpool.Conn
	containerRestarts map[string]int
	appRestartEvents  map[string][]restartDeltaEvent
	restartsHydrated  bool
	maintenanceDone   bool
}

// NewCollector builds a control-plane background metrics collector.
func NewCollector(pool *pgxpool.Pool, svc *Service, infraSvc *infra.Service, logger *slog.Logger) *Collector {
	if logger == nil {
		logger = slog.Default()
	}
	var st *PGStore
	if svc != nil {
		st = svc.Store()
	}
	return &Collector{
		pool:   pool,
		store:  st,
		svc:    svc,
		infra:  infraSvc,
		logger: logger,
	}
}

func (c *Collector) ensureLeader(ctx context.Context) bool {
	if c.leaderConn != nil {
		var ok bool
		if err := c.leaderConn.QueryRow(ctx, "SELECT true").Scan(&ok); err == nil && ok {
			return true
		}
		c.leaderConn.Release()
		c.leaderConn = nil
		c.resetRestartState()
		c.maintenanceDone = false
	}
	conn, err := c.pool.Acquire(ctx)
	if err != nil {
		return false
	}
	var acquired bool
	if err := conn.QueryRow(ctx, "SELECT pg_try_advisory_lock($1)", monitoringLeaderLockKey).Scan(&acquired); err != nil || !acquired {
		conn.Release()
		return false
	}
	c.leaderConn = conn
	c.resetRestartState()
	c.maintenanceDone = false
	return true
}

func (c *Collector) releaseLeader(ctx context.Context) {
	if c.leaderConn == nil {
		return
	}
	_, _ = c.leaderConn.Exec(ctx, "SELECT pg_advisory_unlock($1)", monitoringLeaderLockKey)
	c.leaderConn.Release()
	c.leaderConn = nil
	c.resetRestartState()
	c.maintenanceDone = false
}

func (c *Collector) resetRestartState() {
	c.restartsHydrated = false
	c.containerRestarts = nil
	c.appRestartEvents = nil
}

// Run starts default cluster/container metric collection and partition maintenance until ctx is canceled.
func (c *Collector) Run(ctx context.Context) {
	if c.pool == nil || c.store == nil {
		return
	}
	defer c.releaseLeader(context.Background())

	if err := c.store.EnsurePartitions(ctx, time.Now().UTC()); err != nil && ctx.Err() == nil {
		c.logger.Warn("monitoring_ensure_partitions_failed", "error", err)
	}

	maintenanceTicker := time.NewTicker(defaultMaintenanceInterval)
	defer maintenanceTicker.Stop()

	collectTicker := time.NewTicker(defaultCollectInterval)
	defer collectTicker.Stop()

	if c.ensureLeader(ctx) {
		c.runMaintenance(ctx)
	}

	for {
		select {
		case <-ctx.Done():
			return
		case <-maintenanceTicker.C:
			if !c.ensureLeader(ctx) {
				continue
			}
			c.runMaintenance(ctx)
		case <-collectTicker.C:
			if c.ensureLeader(ctx) {
				if !c.maintenanceDone {
					c.runMaintenance(ctx)
				}
				c.collectOnce(ctx)
			}
		}
	}
}

func (c *Collector) runMaintenance(ctx context.Context) {
	now := time.Now().UTC()
	if err := c.store.EnsurePartitions(ctx, now); err != nil && ctx.Err() == nil {
		c.logger.Warn("monitoring_ensure_partitions_failed", "error", err)
	}
	if err := c.store.PurgeExpired(ctx, now); err != nil && ctx.Err() == nil {
		c.logger.Warn("monitoring_purge_expired_failed", "error", err)
	}
	c.maintenanceDone = true
}

func (c *Collector) collectOnce(ctx context.Context) {
	now := time.Now().UTC()
	if c.infra != nil {
		c.collectClusterMetrics(ctx, now)
		c.collectContainerMetrics(ctx, now)
	}
	c.collectEnvironmentMetrics(ctx, now)
	c.collectSystemMetrics(ctx, now)
}
