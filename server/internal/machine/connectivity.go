package machine

import (
	"context"
	"time"
)

// Notifier receives machine lifecycle facts after the registration transaction commits.
// Implementations must be best-effort: they never change the registration result.
type Notifier interface {
	MachineConnected(ctx context.Context, workspaceID, machineID, recipientID string)
	MachineConnectFailed(ctx context.Context, workspaceID, recipientID, machineName, reason string)
	MachineDisconnected(ctx context.Context, workspaceID, machineID string)
}

// SetNotifier injects the notification sink.
func (s *Service) SetNotifier(notifier Notifier) {
	s.notifier = notifier
}

// WatchConnectivity marks machines offline after they stop heartbeating and notifies their owner
// when a notifier is configured. It runs as a background loop; a machine that is still online but
// has a stale last_seen_at is persisted as offline so a later heartbeat is a reconnection.
func (s *Service) WatchConnectivity(ctx context.Context, interval time.Duration) {
	if interval <= 0 {
		interval = 30 * time.Second
	}
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	s.sweepOffline(ctx)
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			s.sweepOffline(ctx)
		}
	}
}

func (s *Service) notifyConnectFailure(ctx context.Context, workspaceID, userID, machineName, reason string) {
	if s.notifier == nil || userID == "" {
		return
	}
	s.notifier.MachineConnectFailed(ctx, workspaceID, userID, machineName, reason)
}

func (s *Service) sweepOffline(ctx context.Context) {
	cutoff := s.now().Add(-s.opts.OfflineAfter)
	rows, err := s.pool.Query(ctx, `
		WITH stale AS (
			SELECT id
			FROM machines
			WHERE revoked_at IS NULL
			  AND kind IN ('user', 'desktop')
			  AND daemon_state = 'online'
			  AND last_seen_at IS NOT NULL
			  AND last_seen_at < $1
			FOR UPDATE SKIP LOCKED
		)
		UPDATE machines m
		SET daemon_state = 'offline', updated_at = now(), version = version + 1
		FROM stale
		WHERE m.id = stale.id
		RETURNING m.workspace_id::text, m.id::text`, cutoff)
	if err != nil {
		return
	}
	type staleMachine struct {
		WorkspaceID string
		MachineID   string
	}
	items := make([]staleMachine, 0)
	for rows.Next() {
		var item staleMachine
		if err := rows.Scan(&item.WorkspaceID, &item.MachineID); err != nil {
			rows.Close()
			return
		}
		items = append(items, item)
	}
	rows.Close()
	if rows.Err() != nil {
		return
	}
	if s.notifier == nil {
		return
	}
	for _, item := range items {
		s.notifier.MachineDisconnected(ctx, item.WorkspaceID, item.MachineID)
	}
}
