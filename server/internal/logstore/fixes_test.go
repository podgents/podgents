package logstore

import (
	"context"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
)

func TestWriteBatchAssignsPositiveIDsClusterFilterAndQueryAfter(t *testing.T) {
	pgStore, _, wsID := openTestPGStore(t, "logstore_fixes_it")
	ctx := context.Background()
	appID := uuid.NewString()
	envID := uuid.NewString()
	clusterA := uuid.NewString()
	clusterB := uuid.NewString()
	now := time.Now().UTC().Truncate(time.Millisecond)

	subCh, cancel := pgStore.Subscribe(StreamFilter{
		WorkspaceID: wsID,
		Source:      "app",
		ResourceID:  appID,
		ClusterID:   clusterA,
	})
	defer cancel()

	longChinese := strings.Repeat("日志消息", maxMessageLength)
	entries := []Entry{
		{
			WorkspaceID: wsID, TS: now.Add(-2 * time.Second), Source: "app", ResourceID: appID, EnvironmentID: envID,
			Scope: map[string]any{"cluster_id": clusterA, "pod": "api-a"}, Level: "info", Message: longChinese,
		},
		{
			WorkspaceID: wsID, TS: now.Add(-1 * time.Second), Source: "app", ResourceID: appID, EnvironmentID: envID,
			Scope: map[string]any{"cluster_id": clusterB, "pod": "api-b"}, Level: "info", Message: "cluster B log",
		},
		{
			WorkspaceID: wsID, TS: now, Source: "app", ResourceID: appID, EnvironmentID: envID,
			Scope: map[string]any{"cluster_id": clusterA, "pod": "api-a"}, Level: "error", Message: "cluster A second",
		},
	}
	if err := pgStore.WriteBatch(ctx, entries); err != nil {
		t.Fatalf("write batch: %v", err)
	}

	// Subscriber filtered to clusterA receives only clusterA entries with positive sequence IDs.
	var firstLive Entry
	select {
	case firstLive = <-subCh:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for first clusterA entry")
	}
	if firstLive.ID <= 0 {
		t.Fatalf("expected positive live entry ID, got %d", firstLive.ID)
	}
	if !utf8.ValidString(firstLive.Message) {
		t.Fatal("truncated Chinese message must remain valid UTF-8")
	}

	// Query with ClusterID narrows strictly to clusterA.
	page, err := pgStore.Query(ctx, Query{WorkspaceID: wsID, Source: "app", ResourceID: appID, ClusterID: clusterA})
	if err != nil {
		t.Fatalf("query clusterA: %v", err)
	}
	if len(page.Items) != 2 {
		t.Fatalf("clusterA count = %d, want 2", len(page.Items))
	}

	// QueryAfter returns only entries strictly after the first clusterA entry (cross-replica SSE tailing).
	after, err := pgStore.QueryAfter(ctx, Query{
		WorkspaceID: wsID, Source: "app", ResourceID: appID, ClusterID: clusterA, Limit: 50,
	}, firstLive.TS, firstLive.ID)
	if err != nil {
		t.Fatalf("query after: %v", err)
	}
	if len(after) != 1 || after[0].Message != "cluster A second" || after[0].ID <= firstLive.ID {
		t.Fatalf("unexpected QueryAfter result: %+v", after)
	}
}

func TestPurgeExpiredCleansStaleCollectorCursors(t *testing.T) {
	pgStore, db, wsID := openTestPGStore(t, "logstore_cursor_purge_it")
	ctx := context.Background()
	now := time.Now().UTC()

	deletedWS := uuid.NewString()
	if _, err := db.Pool().Exec(ctx, `INSERT INTO workspaces (id, name, deleted_at) VALUES ($1, 'deleted-ws', now())`, deletedWS); err != nil {
		t.Fatalf("seed deleted ws: %v", err)
	}
	clusterID := uuid.NewString()

	// Seed an active cursor, a stale cursor older than retention, and a deleted-workspace cursor.
	for _, row := range []struct {
		ws   string
		pod  string
		seen time.Time
	}{
		{wsID, "pod-active", now.Add(-time.Hour)},
		{wsID, "pod-stale", now.AddDate(0, 0, -40)},
		{deletedWS, "pod-deleted-ws", now.Add(-time.Minute)},
	} {
		if _, err := db.Pool().Exec(ctx, `
			INSERT INTO log_collector_cursors (workspace_id, cluster_id, namespace, pod, container, last_ts, updated_at)
			VALUES ($1, $2, 'ns', $3, 'app', $4, $4)`,
			row.ws, clusterID, row.pod, row.seen); err != nil {
			t.Fatalf("seed cursor %s: %v", row.pod, err)
		}
	}

	if err := pgStore.PurgeExpired(ctx, now); err != nil {
		t.Fatalf("purge expired: %v", err)
	}

	var remaining []string
	rows, err := db.Pool().Query(ctx, `SELECT pod FROM log_collector_cursors ORDER BY pod`)
	if err != nil {
		t.Fatalf("list cursors: %v", err)
	}
	defer rows.Close()
	for rows.Next() {
		var pod string
		if err := rows.Scan(&pod); err != nil {
			t.Fatal(err)
		}
		remaining = append(remaining, pod)
	}
	if len(remaining) != 1 || remaining[0] != "pod-active" {
		t.Fatalf("remaining cursors = %v, want [pod-active]", remaining)
	}
}

func TestCollectorBackoffAndExitFlushWithCanceledContext(t *testing.T) {
	if got := nextStreamBackoff(16*time.Second, nil, 35*time.Second); got != 2*time.Second {
		t.Fatalf("healthy stream backoff = %v, want 2s reset", got)
	}
	if got := nextStreamBackoff(20*time.Second, context.DeadlineExceeded, time.Second); got != 30*time.Second {
		t.Fatalf("capped backoff = %v, want 30s", got)
	}

	pgStore, db, wsID := openTestPGStore(t, "logstore_flush_exit_it")
	collector := NewCollector(db.Pool(), pgStore, nil, nil)
	canceledCtx, cancel := context.WithCancel(context.Background())
	cancel()

	target := targetRecord{
		WorkspaceID: wsID, ClusterID: uuid.NewString(), AppID: uuid.NewString(),
		EnvironmentID: uuid.NewString(), Namespace: "default",
	}
	ts := time.Now().UTC().Truncate(time.Microsecond)
	collector.flushBatchOnExit(canceledCtx, target, "web-0", "app", []Entry{{
		WorkspaceID: wsID, TS: ts, Source: "app", ResourceID: target.AppID, EnvironmentID: target.EnvironmentID,
		Scope: map[string]any{"pod": "web-0"}, Level: "info", Message: "tail log before shutdown",
	}}, ts)

	page, err := pgStore.Query(context.Background(), Query{WorkspaceID: wsID, Source: "app", ResourceID: target.AppID})
	if err != nil {
		t.Fatalf("query after exit flush: %v", err)
	}
	if len(page.Items) != 1 || page.Items[0].Message != "tail log before shutdown" {
		t.Fatalf("exit flush lost tail logs: %+v", page.Items)
	}
}
