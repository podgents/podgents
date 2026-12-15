package logstore

import (
	"bufio"
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/podgents/podgents/server/internal/infra"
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
		var ok bool
		if err := c.leaderConn.QueryRow(ctx, "SELECT true").Scan(&ok); err == nil && ok {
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
	var acquired bool
	if err := conn.QueryRow(ctx, "SELECT pg_try_advisory_lock($1)", collectorAdvisoryLockKey).Scan(&acquired); err != nil || !acquired {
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

type targetRecord struct {
	WorkspaceID   string
	AppID         string
	EnvironmentID string
	ClusterID     string
	ClusterName   string
	Namespace     string
}

func (c *Collector) syncTargets(ctx context.Context) {
	targets, err := c.listActiveTargets(ctx)
	if err != nil {
		if ctx.Err() == nil {
			c.logger.Debug("logcollector_list_targets_failed", "error", err)
		}
		return
	}

	activeKeys := map[string]bool{}
	failedTargets := map[string]bool{}
	for _, target := range targets {
		targetKey := target.key()
		client, err := c.infra.ClusterClientFor(ctx, target.WorkspaceID, target.ClusterID)
		if err != nil {
			failedTargets[targetKey] = true
			continue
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

func (t targetRecord) key() string {
	return fmt.Sprintf("%s|%s|%s|%s", t.WorkspaceID, t.ClusterID, t.Namespace, t.AppID)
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
	rows, err := c.pool.Query(ctx, `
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
		  AND coalesce(ec.namespace, '') <> ''`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]targetRecord, 0)
	for rows.Next() {
		var item targetRecord
		if err := rows.Scan(&item.WorkspaceID, &item.AppID, &item.EnvironmentID,
			&item.ClusterID, &item.ClusterName, &item.Namespace); err != nil {
			return nil, err
		}
		out = append(out, item)
	}
	return out, rows.Err()
}

type podInfo struct {
	Name       string
	Containers []string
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

func (c *Collector) followPod(ctx context.Context, target targetRecord, pod, container string) {
	backoff := defaultStreamBaseBackoff
	for {
		if ctx.Err() != nil {
			return
		}
		started := time.Now()
		err := c.streamOnce(ctx, target, pod, container)
		if ctx.Err() != nil {
			return
		}
		if err != nil {
			c.logger.Debug("logcollector_stream_ended", "pod", pod, "error", err)
		}
		backoff = nextStreamBackoff(backoff, err, time.Since(started))
		timer := time.NewTimer(backoff)
		select {
		case <-ctx.Done():
			timer.Stop()
			return
		case <-timer.C:
		}
	}
}

func nextStreamBackoff(current time.Duration, err error, elapsed time.Duration) time.Duration {
	if err == nil || elapsed >= healthyStreamResetDuration {
		return defaultStreamBaseBackoff
	}
	next := current * 2
	if next < defaultStreamBaseBackoff {
		next = defaultStreamBaseBackoff
	}
	if next > defaultStreamMaxBackoff {
		next = defaultStreamMaxBackoff
	}
	return next
}

func (c *Collector) streamOnce(ctx context.Context, target targetRecord, pod, container string) error {
	client, err := c.infra.ClusterClientFor(ctx, target.WorkspaceID, target.ClusterID)
	if err != nil {
		return err
	}
	since := c.loadCursor(ctx, target, pod, container)

	query := url.Values{}
	query.Set("container", container)
	query.Set("timestamps", "true")
	query.Set("follow", "true")
	var sinceMicro time.Time
	if since != nil {
		// Floor to whole seconds for Kubernetes metav1.Time compatibility and filter duplicates at microsecond precision.
		sinceMicro = since.UTC().Truncate(time.Microsecond)
		query.Set("sinceTime", sinceMicro.Truncate(time.Second).Format(time.RFC3339))
	} else {
		query.Set("tailLines", "200")
	}
	path := "/api/v1/namespaces/" + target.Namespace + "/pods/" + pod + "/log?" + query.Encode()
	body, status, err := client.Stream(ctx, path)
	if err != nil {
		return err
	}
	if status < 200 || status >= 300 {
		_ = body.Close()
		return fmt.Errorf("pod log stream HTTP %d", status)
	}
	defer func() { _ = body.Close() }()

	linesCh := make(chan string, 256)
	readErrCh := make(chan error, 1)
	go func() {
		scanner := bufio.NewScanner(body)
		scanner.Buffer(make([]byte, 64*1024), maxScannerLineBytes)
		for scanner.Scan() {
			select {
			case linesCh <- scanner.Text():
			case <-ctx.Done():
				readErrCh <- ctx.Err()
				close(linesCh)
				return
			}
		}
		readErrCh <- scanner.Err()
		close(linesCh)
	}()

	flushTicker := time.NewTicker(defaultFlushInterval)
	defer flushTicker.Stop()

	batch := make([]Entry, 0, defaultFlushBatchSize)
	var latestTS time.Time
	flush := func(flushCtx context.Context) {
		if len(batch) == 0 {
			return
		}
		if err := c.store.WriteBatch(flushCtx, batch); err != nil {
			c.logger.Warn("logcollector_write_failed", "pod", pod, "error", err)
		} else if !latestTS.IsZero() {
			c.saveCursor(flushCtx, target, pod, container, latestTS)
		}
		batch = batch[:0]
	}
	flushOnExit := func() {
		c.flushBatchOnExit(ctx, target, pod, container, batch, latestTS)
		batch = batch[:0]
	}

	for {
		select {
		case <-ctx.Done():
			flushOnExit()
			return ctx.Err()
		case <-flushTicker.C:
			flush(ctx)
		case line, ok := <-linesCh:
			if !ok {
				flushOnExit()
				return <-readErrCh
			}
			ts, msg := parseKubeLogLine(line)
			if ts.IsZero() {
				ts = time.Now().UTC()
			}
			tsMicro := ts.UTC().Truncate(time.Microsecond)
			if !sinceMicro.IsZero() && !tsMicro.After(sinceMicro) {
				continue
			}
			if tsMicro.After(latestTS) {
				latestTS = tsMicro
			}
			batch = append(batch, Entry{
				WorkspaceID:   target.WorkspaceID,
				TS:            tsMicro,
				Source:        "app",
				ResourceID:    target.AppID,
				EnvironmentID: target.EnvironmentID,
				Scope: map[string]any{
					"cluster_id": target.ClusterID,
					"cluster":    target.ClusterName,
					"namespace":  target.Namespace,
					"pod":        pod,
					"container":  container,
				},
				Level:   ParseLevel(msg),
				Message: msg,
			})
			if len(batch) >= defaultFlushBatchSize {
				flush(ctx)
			}
		}
	}
}

func (c *Collector) flushBatchOnExit(parentCtx context.Context, target targetRecord, pod, container string, batch []Entry, latestTS time.Time) {
	if len(batch) == 0 {
		return
	}
	exitCtx, cancel := context.WithTimeout(context.WithoutCancel(parentCtx), defaultExitFlushTimeout)
	defer cancel()
	if err := c.store.WriteBatch(exitCtx, batch); err != nil {
		c.logger.Warn("logcollector_write_failed", "pod", pod, "error", err)
		return
	}
	if !latestTS.IsZero() {
		c.saveCursor(exitCtx, target, pod, container, latestTS)
	}
}

func parseKubeLogLine(raw string) (time.Time, string) {
	index := strings.IndexByte(raw, ' ')
	if index <= 0 {
		return time.Time{}, raw
	}
	parsed, err := time.Parse(time.RFC3339Nano, raw[:index])
	if err != nil {
		return time.Time{}, raw
	}
	return parsed.UTC(), raw[index+1:]
}

func (c *Collector) loadCursor(ctx context.Context, target targetRecord, pod, container string) *time.Time {
	var ts time.Time
	err := c.pool.QueryRow(ctx, `
		SELECT last_ts FROM log_collector_cursors
		WHERE workspace_id = $1 AND cluster_id = $2 AND namespace = $3 AND pod = $4 AND container = $5`,
		target.WorkspaceID, target.ClusterID, target.Namespace, pod, container).Scan(&ts)
	if err != nil {
		if err != pgx.ErrNoRows {
			c.logger.Debug("logcollector_cursor_read_failed", "error", err)
		}
		return nil
	}
	utc := ts.UTC()
	return &utc
}

func (c *Collector) saveCursor(ctx context.Context, target targetRecord, pod, container string, ts time.Time) {
	_, err := c.pool.Exec(ctx, `
		INSERT INTO log_collector_cursors (workspace_id, cluster_id, namespace, pod, container, last_ts, updated_at)
		VALUES ($1, $2, $3, $4, $5, $6, now())
		ON CONFLICT (workspace_id, cluster_id, namespace, pod, container)
		DO UPDATE SET last_ts = GREATEST(log_collector_cursors.last_ts, EXCLUDED.last_ts), updated_at = now()`,
		target.WorkspaceID, target.ClusterID, target.Namespace, pod, container, ts.UTC().Truncate(time.Microsecond))
	if err != nil && ctx.Err() == nil {
		c.logger.Debug("logcollector_cursor_write_failed", "error", err)
	}
}
