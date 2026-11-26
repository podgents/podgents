package workflow

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/podgents/podgents/server/internal/pgtest"
	"github.com/podgents/podgents/server/internal/store"
)

// TestTopicEventStartsRecipe covers one event fire, dedupe, and execution in the
// triggering topic without an agent step.
func TestTopicEventStartsRecipe(t *testing.T) {
	dsn := pgtest.DSN(t, "workflow_events")
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	pool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	if _, err := store.New(pool).MigrateUp(ctx); err != nil {
		t.Fatal(err)
	}
	userID, workspaceID, groupID := uuid.NewString(), uuid.NewString(), uuid.NewString()
	topicID, workflowID := uuid.NewString(), uuid.NewString()
	if _, err := pool.Exec(ctx, `INSERT INTO users (id, email, display_name) VALUES ($1, $2, 'Event')`,
		userID, "event-"+userID[:8]+"@example.dev"); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO workspaces (id, name) VALUES ($1, 'Event')`, workspaceID); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO work_groups (id, workspace_id, name, created_by)
		VALUES ($1, $2, 'Events', $3)`, groupID, workspaceID, userID); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO topics (
		id, workspace_id, title, visibility, mode, owner_kind, owner_id, group_id, group_name, created_by,
		creator_kind, creator_id, started_at, started_by)
		VALUES ($1, $2, 'Event topic', 'private', 'directed', 'user', $3, $4, 'Events', $3,
		'user', $3, now(), $3)`,
		topicID, workspaceID, userID, groupID); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO topic_participants (
		workspace_id, topic_id, participant_kind, participant_id, role, added_by)
		VALUES ($1, $2, 'user', $3, 'owner', $3)`, workspaceID, topicID, userID); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO topic_rounds (workspace_id, topic_id, state, mode, opened_by)
		VALUES ($1, $2, 'open', 'directed', $3)`, workspaceID, topicID, userID); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO workflows (
		id, workspace_id, work_group_id, name, trigger, steps, created_by)
		VALUES ($1, $2, $3, 'Event recipe',
		        '{"kind":"event","event":"message.posted"}'::jsonb,
		        '[{"id":"check","kind":"condition","condition":"结果为空"}]'::jsonb, $4)`,
		workflowID, workspaceID, groupID, userID); err != nil {
		t.Fatal(err)
	}
	service := New(pool, nil, nil, Options{})
	eventKey := "message:" + uuid.NewString()
	if err := service.TopicEvent(ctx, workspaceID, topicID, EventMessagePosted, eventKey); err != nil {
		t.Fatal(err)
	}
	// A second delivery of the same event must not create another fire.
	if err := service.TopicEvent(ctx, workspaceID, topicID, EventMessagePosted, eventKey); err != nil {
		t.Fatal(err)
	}
	var fires, runs int
	var runID, trigger, runTopic string
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM workflow_event_fires WHERE workflow_id = $1`, workflowID).Scan(&fires); err != nil {
		t.Fatal(err)
	}
	if fires != 1 {
		t.Fatalf("fires = %d, want 1", fires)
	}
	if err := pool.QueryRow(ctx, `SELECT id::text, trigger, coalesce(topic_id::text, '')
		FROM workflow_runs WHERE workflow_id = $1`, workflowID).Scan(&runID, &trigger, &runTopic); err != nil {
		t.Fatal(err)
	}
	if trigger != "event" || runTopic != topicID {
		t.Fatalf("run trigger=%q topic=%q", trigger, runTopic)
	}
	deadline := time.Now().Add(3 * time.Second)
	for {
		var status string
		if err := pool.QueryRow(ctx, `SELECT status FROM workflow_runs WHERE id = $1`, runID).Scan(&status); err != nil {
			t.Fatal(err)
		}
		if status == StatusSucceeded {
			break
		}
		if status == StatusFailed || time.Now().After(deadline) {
			t.Fatalf("run status = %q", status)
		}
		time.Sleep(20 * time.Millisecond)
	}
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM workflow_runs WHERE workflow_id = $1`, workflowID).Scan(&runs); err != nil {
		t.Fatal(err)
	}
	if runs != 1 {
		t.Fatalf("runs = %d, want 1", runs)
	}

	// A creator who cannot speak in a private topic is recorded as skipped.
	outsiderID, outsiderWorkflow := uuid.NewString(), uuid.NewString()
	if _, err := pool.Exec(ctx, `INSERT INTO users (id, email, display_name) VALUES ($1, $2, 'Outsider')`,
		outsiderID, "outsider-"+outsiderID[:8]+"@example.dev"); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO workflows (
		id, workspace_id, work_group_id, name, trigger, steps, created_by)
		VALUES ($1, $2, $3, 'Outsider recipe',
		        '{"kind":"event","event":"message.posted"}'::jsonb,
		        '[{"id":"check","kind":"condition","condition":"结果为空"}]'::jsonb, $4)`,
		outsiderWorkflow, workspaceID, groupID, outsiderID); err != nil {
		t.Fatal(err)
	}
	if err := service.TopicEvent(ctx, workspaceID, topicID, EventMessagePosted, "message:"+uuid.NewString()); err != nil {
		t.Fatal(err)
	}
	var status string
	if err := pool.QueryRow(ctx, `SELECT status FROM workflow_event_fires WHERE workflow_id = $1`,
		outsiderWorkflow).Scan(&status); err != nil {
		t.Fatal(err)
	}
	if status != "skipped_identity" {
		t.Fatalf("outsider fire status = %q", status)
	}
	var outsiderRuns int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM workflow_runs WHERE workflow_id = $1`,
		outsiderWorkflow).Scan(&outsiderRuns); err != nil {
		t.Fatal(err)
	}
	if outsiderRuns != 0 {
		t.Fatalf("outsider runs = %d", outsiderRuns)
	}
}
