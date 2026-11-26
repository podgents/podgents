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
	defaultFlushBatchSize      = 200
	maxScannerLineBytes        = 1 << 20
	collectorAdvisoryLockKey   = int64(781029384710293)
)

// Collector streams pod logs from active deployment targets into the unified log store
// and runs periodic partition pre-creation and expiration cleanup.
type Collector struct {
	pool   *pgxpool.Pool
	store  Store
	infra  *infra.Service
	logger *slog.Logger

	mu         sync.Mutex
	streams    map[string]context.CancelFunc
	leaderConn *pgxpool.Conn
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
		streams: map[string]context.CancelFunc{},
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
	return true
}

func (c *Collector) releaseLeader(ctx context.Context) {
	if c.leaderConn == nil {
		return
	}
	_, _ = c.leaderConn.Exec(ctx, "SELECT pg_advisory_unlock($1)", collectorAdvisoryLockKey)
	c.leaderConn.Release()
	c.leaderConn = nil
}

// Run starts partition maintenance and active pod log collection until ctx is canceled.
func (c *Collector) Run(ctx context.Context) {
	if c.store == nil || c.pool == nil {
		return
	}
	defer func() {
		c.stopAll()
		c.releaseLeader(context.Background())
	}()

	if err := c.store.EnsurePartitions(ctx, time.Now().UTC()); err != nil && ctx.Err() == nil {
		c.logger.Warn("logstore_ensure_partitions_failed", "error", err)
	}

	maintenanceTicker := time.NewTicker(defaultMaintenanceInterval)
	defer maintenanceTicker.Stop()

	syncTicker := time.NewTicker(defaultSyncInterval)
	defer syncTicker.Stop()

	if c.infra != nil && c.ensureLeader(ctx) {
		c.syncTargets(ctx)
	}

	for {
		select {
		case <-ctx.Done():
			return
		case <-maintenanceTicker.C:
			if !c.ensureLeader(ctx) {
				continue
			}
			now := time.Now().UTC()
			if err := c.store.EnsurePartitions(ctx, now); err != nil && ctx.Err() == nil {
				c.logger.Warn("logstore_ensure_partitions_failed", "error", err)
			}
			if err := c.store.PurgeExpired(ctx, now); err != nil && ctx.Err() == nil {
				c.logger.Warn("logstore_purge_expired_failed", "error", err)
			}
		case <-syncTicker.C:
			if c.infra != nil && c.ensureLeader(ctx) {
				c.syncTargets(ctx)
			}
		}
	}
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
	for _, target := range targets {
		client, err := c.infra.ClusterClientFor(ctx, target.WorkspaceID, target.ClusterID)
		if err != nil {
			continue
		}
		pods, err := c.listPods(ctx, client, target.Namespace, target.AppID)
		if err != nil {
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
				c.ensureStream(ctx, key, target, pod.Name, container)
			}
		}
	}

	c.mu.Lock()
	for key, cancel := range c.streams {
		if !activeKeys[key] {
			cancel()
			delete(c.streams, key)
		}
	}
	c.mu.Unlock()
}

func (c *Collector) ensureStream(parent context.Context, key string, target targetRecord, pod, container string) {
	c.mu.Lock()
	if _, exists := c.streams[key]; exists {
		c.mu.Unlock()
		return
	}
	streamCtx, cancel := context.WithCancel(parent)
	c.streams[key] = cancel
	c.mu.Unlock()

	go func() {
		defer func() {
			c.mu.Lock()
			delete(c.streams, key)
			c.mu.Unlock()
		}()
		c.followPod(streamCtx, target, pod, container)
	}()
}

func (c *Collector) stopAll() {
	c.mu.Lock()
	defer c.mu.Unlock()
	for key, cancel := range c.streams {
		cancel()
		delete(c.streams, key)
	}
}

func (c *Collector) listActiveTargets(ctx context.Context) ([]targetRecord, error) {
	rows, err := c.pool.Query(ctx, `
		SELECT dt.workspace_id::text, dt.app_id::text, dt.environment_id::text,
		       dt.cluster_id::text, coalesce(cl.name, ''), coalesce(ec.namespace, '')
		FROM deployment_targets dt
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
	backoff := 2 * time.Second
	for {
		if ctx.Err() != nil {
			return
		}
		err := c.streamOnce(ctx, target, pod, container)
		if ctx.Err() != nil {
			return
		}
		if err != nil {
			c.logger.Debug("logcollector_stream_ended", "pod", pod, "error", err)
		}
		timer := time.NewTimer(backoff)
		select {
		case <-ctx.Done():
			timer.Stop()
			return
		case <-timer.C:
		}
		if backoff < 30*time.Second {
			backoff *= 2
		}
	}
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
	if since != nil {
		// Advance by 1 nanosecond to avoid duplicating the last persisted line on reconnect.
		query.Set("sinceTime", since.Add(time.Nanosecond).UTC().Format(time.RFC3339Nano))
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
	flush := func() {
		if len(batch) == 0 {
			return
		}
		if err := c.store.WriteBatch(ctx, batch); err != nil {
			c.logger.Warn("logcollector_write_failed", "pod", pod, "error", err)
		} else if !latestTS.IsZero() {
			c.saveCursor(ctx, target, pod, container, latestTS)
		}
		batch = batch[:0]
	}

	for {
		select {
		case <-ctx.Done():
			flush()
			return ctx.Err()
		case <-flushTicker.C:
			flush()
		case line, ok := <-linesCh:
			if !ok {
				flush()
				return <-readErrCh
			}
			ts, msg := parseKubeLogLine(line)
			if ts.IsZero() {
				ts = time.Now().UTC()
			}
			if ts.After(latestTS) {
				latestTS = ts
			}
			batch = append(batch, Entry{
				WorkspaceID:   target.WorkspaceID,
				TS:            ts,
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
				flush()
			}
		}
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
		target.WorkspaceID, target.ClusterID, target.Namespace, pod, container, ts.UTC())
	if err != nil && ctx.Err() == nil {
		c.logger.Debug("logcollector_cursor_write_failed", "error", err)
	}
}
