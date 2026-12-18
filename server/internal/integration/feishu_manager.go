package integration

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/server/internal/feishu"
	"github.com/podgents/podgents/server/internal/sqlkit"
)

const (
	feishuManagerLockKey    = int64(781029384710411)
	feishuReconcileInterval = 15 * time.Second
	deliveryCleanupInterval = 30 * time.Minute
)

type runningWS struct {
	fingerprint string
	cancel      context.CancelFunc
}

type wsDesiredRow struct {
	ID            string
	WorkspaceID   string
	AgentID       string
	SecretID      string
	SecretVersion int
	Version       int
	Config        map[string]any
}

// StartFeishuManager runs the leader-elected persistent WebSocket long-connection supervisor
// for all enabled Feishu agent integrations in websocket mode.
func (s *Service) StartFeishuManager(ctx context.Context) {
	if s == nil || s.pool == nil {
		return
	}
	var (
		leaderConn  *pgxpool.Conn
		mu          sync.Mutex
		running     = map[string]runningWS{}
		lastCleanup time.Time
	)

	stopAll := func() {
		mu.Lock()
		for id, entry := range running {
			entry.cancel()
			delete(running, id)
		}
		mu.Unlock()
	}

	releaseLeader := func() {
		stopAll()
		if leaderConn != nil {
			_, _ = leaderConn.Exec(context.Background(), "SELECT pg_advisory_unlock($1)", feishuManagerLockKey)
			leaderConn.Release()
			leaderConn = nil
		}
	}
	defer releaseLeader()

	ensureLeader := func() bool {
		if leaderConn != nil {
			if ok, err := sqlkit.QueryScalar[bool](ctx, leaderConn, "SELECT true"); err == nil && ok {
				return true
			}
			stopAll()
			leaderConn.Release()
			leaderConn = nil
		}
		conn, err := s.pool.Acquire(ctx)
		if err != nil {
			return false
		}
		if acquired, err := sqlkit.QueryScalar[bool](ctx, conn, "SELECT pg_try_advisory_lock($1)", feishuManagerLockKey); err != nil || !acquired {
			conn.Release()
			return false
		}
		leaderConn = conn
		return true
	}

	reconcile := func() {
		if !ensureLeader() {
			return
		}
		if time.Since(lastCleanup) >= deliveryCleanupInterval {
			_, _ = s.pool.Exec(ctx, `DELETE FROM agent_integration_deliveries WHERE expires_at < now()`)
			_, _ = s.pool.Exec(ctx, `DELETE FROM external_identity_bind_tokens WHERE expires_at < now()`)
			lastCleanup = time.Now()
		}

		desiredList, err := sqlkit.QueryAll(ctx, s.pool, `
			SELECT i.id::text, i.workspace_id::text, i.agent_id::text,
			       coalesce(i.secret_id::text, ''), i.secret_version, i.version, i.config
			FROM agent_integrations i
			JOIN agents a ON a.id = i.agent_id AND a.workspace_id = i.workspace_id AND a.deleted_at IS NULL
			JOIN workspaces w ON w.id = i.workspace_id AND w.deleted_at IS NULL
			WHERE i.provider = 'feishu' AND i.enabled = true AND i.connection_mode = 'websocket'`,
			func(sc sqlkit.Scanner) (wsDesiredRow, error) {
				var r wsDesiredRow
				var cfgRaw []byte
				err := sc.Scan(&r.ID, &r.WorkspaceID, &r.AgentID, &r.SecretID, &r.SecretVersion, &r.Version, &cfgRaw)
				r.Config = decodeAnyMap(cfgRaw)
				return r, err
			})
		if err != nil {
			return
		}
		desired := make(map[string]wsDesiredRow, len(desiredList))
		for _, r := range desiredList {
			desired[r.ID] = r
		}

		mu.Lock()
		// Stop connections that were disabled, deleted, switched to webhook, or rotated.
		for id, entry := range running {
			r, stillWanted := desired[id]
			if !stillWanted || entry.fingerprint != wsFingerprint(r) {
				entry.cancel()
				delete(running, id)
			}
		}

		toStart := make([]wsDesiredRow, 0)
		secretIDs := make([]string, 0)
		for _, r := range desiredList {
			if _, active := running[r.ID]; active {
				continue
			}
			toStart = append(toStart, r)
			if r.SecretID != "" {
				secretIDs = append(secretIDs, r.SecretID)
			}
		}
		mu.Unlock()

		if len(toStart) == 0 {
			return
		}
		sealedSecrets := s.loadSealedSecretsByIDs(ctx, secretIDs, "agent_integration")

		mu.Lock()
		defer mu.Unlock()
		for _, r := range toStart {
			if _, active := running[r.ID]; active {
				continue
			}
			secrets, err := s.unsealRowSecret(r.WorkspaceID, r.SecretID, sealedSecrets)
			if err != nil || strings.TrimSpace(secrets["app_secret"]) == "" {
				s.updateConnectionStatus(ctx, r.WorkspaceID, r.AgentID, r.ID, r.Version, StatusError, "missing app_secret")
				continue
			}
			appID := strings.TrimSpace(stringVal(r.Config, "app_id"))
			if appID == "" {
				s.updateConnectionStatus(ctx, r.WorkspaceID, r.AgentID, r.ID, r.Version, StatusError, "missing app_id")
				continue
			}
			connCtx, cancel := context.WithCancel(ctx)
			running[r.ID] = runningWS{
				fingerprint: wsFingerprint(r),
				cancel:      cancel,
			}
			expectedVersion := r.Version
			rowCopy := r
			wsClient := feishu.NewWSClient(
				appID,
				secrets["app_secret"],
				func(hCtx context.Context, msgType string, payload []byte) ([]byte, int) {
					return s.handleFeishuWSPayload(hCtx, rowCopy.ID, msgType, payload)
				},
				feishu.WSClientOptions{
					Region:     stringVal(rowCopy.Config, "region"),
					BaseURL:    s.feishuBaseURL,
					HTTPClient: s.httpClient,
					Logger:     s.logger,
					OnStatus: func(status, message string) {
						// Ignore status notifications after intentional cancellation so retiring goroutines never overwrite newer state.
						if connCtx.Err() != nil {
							return
						}
						bgCtx, cancelStatus := context.WithTimeout(context.Background(), 5*time.Second)
						defer cancelStatus()
						s.updateConnectionStatus(bgCtx, rowCopy.WorkspaceID, rowCopy.AgentID, rowCopy.ID, expectedVersion, status, message)
					},
				},
			)
			go wsClient.Run(connCtx)
		}
	}

	reconcile()
	ticker := time.NewTicker(feishuReconcileInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-s.reconcileCh:
			reconcile()
		case <-ticker.C:
			reconcile()
		}
	}
}

func wsFingerprint(r wsDesiredRow) string {
	return fmt.Sprintf("%s|%s|%d|%d", stringVal(r.Config, "region"), stringVal(r.Config, "app_id"), r.SecretVersion, r.Version)
}

func (s *Service) updateConnectionStatus(ctx context.Context, workspaceID, agentID, integrationID string, expectedVersion int, status, message string) {
	if s.pool == nil {
		return
	}
	msg := truncateRunes(strings.TrimSpace(message), 400)
	var prevStatus, prevMsg, connMode string
	var enabled bool
	var version int
	err := s.pool.QueryRow(ctx, `
		SELECT status, status_message, connection_mode, enabled, version
		FROM agent_integrations WHERE workspace_id = $1 AND id = $2`,
		workspaceID, integrationID).Scan(&prevStatus, &prevMsg, &connMode, &enabled, &version)
	if err != nil {
		return
	}
	if !enabled || connMode != ConnModeWebSocket || (expectedVersion > 0 && version != expectedVersion) {
		return
	}
	if prevStatus == status && prevMsg == msg {
		return
	}
	now := s.now().UTC()
	ub := sqlkit.NewUpdate("agent_integrations").
		Set("status", status).
		Set("updated_at", now)
	switch status {
	case StatusConnected:
		ub.Set("status_message", "").Set("last_connected_at", now)
	case StatusError:
		ub.Set("status_message", msg).Set("last_error_at", now)
	default:
		ub.Set("status_message", msg)
	}
	query, args := ub.
		WhereEq("workspace_id", workspaceID).
		WhereEq("id", integrationID).
		Where("enabled = true AND connection_mode = 'websocket'").
		WhereEq("version", version).
		Build()
	tag, err := s.pool.Exec(ctx, query, args...)
	if err != nil || tag.RowsAffected() == 0 {
		return
	}
	s.emitUpdated(ctx, workspaceID, v1.EventSource{Kind: v1.SourceKindSystem, ID: "feishu-manager"}, Integration{
		ID: integrationID, WorkspaceID: workspaceID, AgentID: agentID,
		Provider: ProviderFeishu, Status: status, Enabled: enabled, Version: version,
	}, "status_changed", RequestMeta{})
}
