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
			var ok bool
			if err := leaderConn.QueryRow(ctx, "SELECT true").Scan(&ok); err == nil && ok {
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
		var acquired bool
		if err := conn.QueryRow(ctx, "SELECT pg_try_advisory_lock($1)", feishuManagerLockKey).Scan(&acquired); err != nil || !acquired {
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

		rows, err := s.pool.Query(ctx, `
			SELECT `+integrationColumns+`
			FROM agent_integrations i
			JOIN agents a ON a.id = i.agent_id AND a.workspace_id = i.workspace_id AND a.deleted_at IS NULL
			JOIN workspaces w ON w.id = i.workspace_id AND w.deleted_at IS NULL
			WHERE i.provider = 'feishu' AND i.enabled = true AND i.connection_mode = 'websocket'`)
		if err != nil {
			return
		}
		desired := map[string]integrationRow{}
		for rows.Next() {
			r, scanErr := scanIntegrationRow(rows)
			if scanErr == nil {
				desired[r.ID] = r
			}
		}
		rows.Close()

		mu.Lock()
		defer mu.Unlock()

		// Stop connections that were disabled, deleted, switched to webhook, or rotated.
		for id, entry := range running {
			r, stillWanted := desired[id]
			fp := wsFingerprint(r)
			if !stillWanted || entry.fingerprint != fp {
				entry.cancel()
				delete(running, id)
			}
		}

		// Start newly desired WebSocket connections.
		for id, r := range desired {
			if _, active := running[id]; active {
				continue
			}
			secrets, err := s.openSecretMap(ctx, s.pool, r.WorkspaceID, r.SecretID, "agent_integration")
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
			running[id] = runningWS{
				fingerprint: wsFingerprint(r),
				cancel:      cancel,
			}
			expectedVersion := r.Version
			wsClient := feishu.NewWSClient(
				appID,
				secrets["app_secret"],
				func(hCtx context.Context, msgType string, payload []byte) ([]byte, int) {
					return s.handleFeishuWSPayload(hCtx, r.ID, msgType, payload)
				},
				feishu.WSClientOptions{
					Region:     stringVal(r.Config, "region"),
					BaseURL:    s.feishuBaseURL,
					HTTPClient: s.httpClient,
					Logger:     s.logger,
					OnStatus: func(status, message string) {
						// Ignore disconnect notifications emitted after the supervisor intentionally cancelled
						// this connection (e.g. reconnect, mode switch, disable, delete, or shutdown) so a
						// retiring goroutine never overwrites the newer integration status.
						if connCtx.Err() != nil {
							return
						}
						bgCtx, cancelStatus := context.WithTimeout(context.Background(), 5*time.Second)
						defer cancelStatus()
						s.updateConnectionStatus(bgCtx, r.WorkspaceID, r.AgentID, r.ID, expectedVersion, status, message)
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

func wsFingerprint(r integrationRow) string {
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
	var tagRows int64
	switch status {
	case StatusConnected:
		tag, err := s.pool.Exec(ctx, `
			UPDATE agent_integrations
			SET status = $3, status_message = '', last_connected_at = $4, updated_at = $4
			WHERE workspace_id = $1 AND id = $2 AND enabled = true AND connection_mode = 'websocket' AND version = $5`,
			workspaceID, integrationID, status, now, version)
		if err == nil {
			tagRows = tag.RowsAffected()
		}
	case StatusError:
		tag, err := s.pool.Exec(ctx, `
			UPDATE agent_integrations
			SET status = $3, status_message = $4, last_error_at = $5, updated_at = $5
			WHERE workspace_id = $1 AND id = $2 AND enabled = true AND connection_mode = 'websocket' AND version = $6`,
			workspaceID, integrationID, status, msg, now, version)
		if err == nil {
			tagRows = tag.RowsAffected()
		}
	default:
		tag, err := s.pool.Exec(ctx, `
			UPDATE agent_integrations
			SET status = $3, status_message = $4, updated_at = $5
			WHERE workspace_id = $1 AND id = $2 AND enabled = true AND connection_mode = 'websocket' AND version = $6`,
			workspaceID, integrationID, status, msg, now, version)
		if err == nil {
			tagRows = tag.RowsAffected()
		}
	}
	if tagRows == 0 {
		return
	}
	s.emitUpdated(ctx, workspaceID, v1.EventSource{Kind: v1.SourceKindSystem, ID: "feishu-manager"}, Integration{
		ID: integrationID, WorkspaceID: workspaceID, AgentID: agentID,
		Provider: ProviderFeishu, Status: status, Enabled: enabled, Version: version,
	}, "status_changed", RequestMeta{})
}
