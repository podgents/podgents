package logstore

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"sync"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/podgents/podgents/server/internal/infra"
	"github.com/podgents/podgents/server/internal/sqlkit"
)

const (
	defaultSyncInterval        = 15 * time.Second
	defaultMaintenanceInterval = 6 * time.Hour
	defaultFlushInterval       = 500 * time.Millisecond
	defaultExitFlushTimeout    = 5 * time.Second
	defaultFlushBatchSize      = 200
	defaultStreamBaseBackoff   = 2 * time.Second
	defaultStreamMaxBackoff    = 30 * time.Second
	healthyStreamResetDuration = 30 * time.Second
	maxScannerLineBytes        = 1 << 20
	collectorAdvisoryLockKey   = int64(781029384710293)
)

type streamHandle struct {
	cancel    context.CancelFunc
	targetKey string
}

type targetRecord struct {
	WorkspaceID   string
	AppID         string
	EnvironmentID string
	ClusterID     string
	ClusterName   string
	Namespace     string
}

func (t targetRecord) key() string {
	return fmt.Sprintf("%s|%s|%s|%s", t.WorkspaceID, t.ClusterID, t.Namespace, t.AppID)
}

type podInfo struct {
	Name       string
	Containers []string
}

// Collector streams pod logs from active deployment targets into the unified log store
// and runs periodic partition pre-creation and expiration cleanup.
type Collector struct {
	pool   *pgxpool.Pool
	store  Store
	infra  *infra.Service
	logger *slog.Logger

	mu              sync.Mutex
	wg              sync.WaitGroup
	streams         map[string]*streamHandle
	leaderConn      *pgxpool.Conn
	maintenanceDone bool
}

// NewCollector creates a background collector bound to the given pool, store, and infra service.
func NewCollector(pool *pgxpool.Pool, store Store, infraService *infra.Service, logger *slog.Logger) *Collector {
	if logger == nil {
		logger = slog.Default()
	}
	return &Collector{
		pool:    pool,
		store:   store,
		infra:   infraService,
		logger:  logger,
		streams: map[string]*streamHandle{},
	}
}

// ensureLeader holds a session-level PostgreSQL advisory lock so only one control-plane
// replica actively tails pod logs and runs partition maintenance at a time.
func (c *Collector) ensureLeader(ctx context.Context) bool {
	if c.leaderConn != nil {
		ok, err := sqlkit.QueryScalar[bool](ctx, c.leaderConn, "SELECT true")
		if err == nil && ok {
			return true
		}
		c.leaderConn.Release()
		c.leaderConn = nil
		c.maintenanceDone = false
		c.stopAll()
	}
	conn, err := c.pool.Acquire(ctx)
	if err != nil {
		return false
	}
	acquired, err := sqlkit.QueryScalar[bool](ctx, conn, "SELECT pg_try_advisory_lock($1)", collectorAdvisoryLockKey)
	if err != nil || !acquired {
		conn.Release()
		return false
	}
	c.leaderConn = conn
	c.maintenanceDone = false
	return true
}

func (c *Collector) releaseLeader(ctx context.Context) {
	if c.leaderConn == nil {
		return
	}
	_, _ = c.leaderConn.Exec(ctx, "SELECT pg_advisory_unlock($1)", collectorAdvisoryLockKey)
	c.leaderConn.Release()
	c.leaderConn = nil
	c.maintenanceDone = false
}

// Run starts partition maintenance and active pod log collection until ctx is canceled.
func (c *Collector) Run(ctx context.Context) {
	if c.store == nil || c.pool == nil {
		return
	}
	defer func() {
		c.stopAll()
		c.wg.Wait()
		c.releaseLeader(context.Background())
	}()

	if err := c.store.EnsurePartitions(ctx, time.Now().UTC()); err != nil && ctx.Err() == nil {
		c.logger.Warn("logstore_ensure_partitions_failed", "error", err)
	}

	maintenanceTicker := time.NewTicker(defaultMaintenanceInterval)
	defer maintenanceTicker.Stop()

	syncTicker := time.NewTicker(defaultSyncInterval)
	defer syncTicker.Stop()

	if c.ensureLeader(ctx) {
		c.runMaintenance(ctx)
		if c.infra != nil {
			c.syncTargets(ctx)
		}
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
		case <-syncTicker.C:
			if c.ensureLeader(ctx) {
				if !c.maintenanceDone {
					c.runMaintenance(ctx)
				}
				if c.infra != nil {
					c.syncTargets(ctx)
				}
			}
		}
	}
}

func (c *Collector) runMaintenance(ctx context.Context) {
	now := time.Now().UTC()
	if err := c.store.EnsurePartitions(ctx, now); err != nil && ctx.Err() == nil {
		c.logger.Warn("logstore_ensure_partitions_failed", "error", err)
	}
	if err := c.store.PurgeExpired(ctx, now); err != nil && ctx.Err() == nil {
		c.logger.Warn("logstore_purge_expired_failed", "error", err)
	}
	c.maintenanceDone = true
}

func (c *Collector) syncTargets(ctx context.Context) {
	targets, err := c.listActiveTargets(ctx)
	if err != nil {
		if ctx.Err() == nil {
			c.logger.Debug("logcollector_list_targets_failed", "error", err)
		}
		return
	}

	type clusterKey struct{ wsID, clusterID string }
	clients := make(map[clusterKey]*infra.ClusterClient)
	failedClusters := make(map[clusterKey]bool)

	activeKeys := map[string]bool{}
	failedTargets := map[string]bool{}
	for _, target := range targets {
		targetKey := target.key()
		ck := clusterKey{wsID: target.WorkspaceID, clusterID: target.ClusterID}
		if failedClusters[ck] {
			failedTargets[targetKey] = true
			continue
		}
		client, ok := clients[ck]
		if !ok {
			client, err = c.infra.ClusterClientFor(ctx, target.WorkspaceID, target.ClusterID)
			if err != nil {
				failedClusters[ck] = true
				failedTargets[targetKey] = true
				continue
			}
			clients[ck] = client
		}
		pods, err := c.listPods(ctx, client, target.Namespace, target.AppID)
		if err != nil {
			failedTargets[targetKey] = true
			continue
		}
		for _, pod := range pods {
			containers := pod.Containers
			if len(containers) == 0 {
				containers = []string{"app"}
			}
			for _, container := range containers {
				key := fmt.Sprintf("%s|%s|%s|%s|%s", target.WorkspaceID, target.ClusterID, target.Namespace, pod.Name, container)
				activeKeys[key] = true
				c.ensureStream(ctx, key, targetKey, target, pod.Name, container)
			}
		}
	}

	c.mu.Lock()
	for key, handle := range c.streams {
		if activeKeys[key] || failedTargets[handle.targetKey] {
			continue
		}
		handle.cancel()
		delete(c.streams, key)
	}
	c.mu.Unlock()
}

func (c *Collector) ensureStream(parent context.Context, key, targetKey string, target targetRecord, pod, container string) {
	c.mu.Lock()
	if _, exists := c.streams[key]; exists {
		c.mu.Unlock()
		return
	}
	streamCtx, cancel := context.WithCancel(parent)
	handle := &streamHandle{cancel: cancel, targetKey: targetKey}
	c.streams[key] = handle
	c.mu.Unlock()

	c.wg.Add(1)
	go func() {
		defer c.wg.Done()
		defer func() {
			c.mu.Lock()
			if c.streams[key] == handle {
				delete(c.streams, key)
			}
			c.mu.Unlock()
		}()
		c.followPod(streamCtx, target, pod, container)
	}()
}

func (c *Collector) stopAll() {
	c.mu.Lock()
	defer c.mu.Unlock()
	for key, handle := range c.streams {
		handle.cancel()
		delete(c.streams, key)
	}
}

func (c *Collector) listActiveTargets(ctx context.Context) ([]targetRecord, error) {
	return sqlkit.QueryAll(ctx, c.pool, `
		SELECT dt.workspace_id::text, dt.app_id::text, dt.environment_id::text,
		       dt.cluster_id::text, coalesce(cl.name, ''), coalesce(ec.namespace, '')
		FROM deployment_targets dt
		JOIN apps a ON a.id = dt.app_id AND a.deleted_at IS NULL
		JOIN environment_clusters ec
		  ON ec.workspace_id = dt.workspace_id
		 AND ec.environment_id = dt.environment_id
		 AND ec.cluster_id = dt.cluster_id
		 AND ec.state = 'active'
		JOIN clusters cl
		  ON cl.id = dt.cluster_id
		 AND cl.detached_at IS NULL
		 AND cl.destroyed_at IS NULL
		WHERE dt.state <> 'exited'
		  AND coalesce(ec.namespace, '') <> ''`,
		func(s sqlkit.Scanner) (targetRecord, error) {
			var item targetRecord
			err := s.Scan(&item.WorkspaceID, &item.AppID, &item.EnvironmentID,
				&item.ClusterID, &item.ClusterName, &item.Namespace)
			return item, err
		})
}

func (c *Collector) listPods(ctx context.Context, client *infra.ClusterClient, namespace, appID string) ([]podInfo, error) {
	var list struct {
		Items []struct {
			Metadata struct {
				Name string `json:"name"`
			} `json:"metadata"`
			Spec struct {
				Containers []struct {
					Name string `json:"name"`
				} `json:"containers"`
			} `json:"spec"`
		} `json:"items"`
	}
	query := url.Values{}
	query.Set("labelSelector", "podgents.io/app-id="+appID)
	callCtx, cancel := context.WithTimeout(ctx, client.Timeout())
	defer cancel()
	status, err := client.Do(callCtx, http.MethodGet,
		"/api/v1/namespaces/"+namespace+"/pods?"+query.Encode(), nil, &list)
	if err != nil || status < 200 || status >= 300 {
		return nil, fmt.Errorf("list pods status %d: %w", status, err)
	}
	out := make([]podInfo, 0, len(list.Items))
	for _, item := range list.Items {
		if item.Metadata.Name == "" {
			continue
		}
		containers := make([]string, 0, len(item.Spec.Containers))
		for _, container := range item.Spec.Containers {
			if container.Name != "" {
				containers = append(containers, container.Name)
			}
		}
		out = append(out, podInfo{Name: item.Metadata.Name, Containers: containers})
	}
	return out, nil
}
