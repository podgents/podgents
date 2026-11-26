package notification

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/server/internal/pgtest"
	"github.com/podgents/podgents/server/internal/store"
)

func TestNotificationsPersistFilterAndSync(t *testing.T) {
	dsn := pgtest.DSN(t, "notification_service")
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	pool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	defer pool.Close()
	if _, err := store.New(pool).MigrateUp(ctx); err != nil {
		t.Fatalf("migrate: %v", err)
	}

	workspaceID, firstUser, secondUser := uuid.NewString(), uuid.NewString(), uuid.NewString()
	if _, err := pool.Exec(ctx, `
		INSERT INTO workspaces (id, name) VALUES ($1, 'notifications')
		`, workspaceID); err != nil {
		t.Fatalf("workspace: %v", err)
	}
	for index, userID := range []string{firstUser, secondUser} {
		locale := "en"
		if index == 0 {
			locale = "zh-CN"
		}
		if _, err := pool.Exec(ctx, `
			INSERT INTO users (id, email, display_name, locale) VALUES ($1, $2, $3, $4)`,
			userID, userID+"@example.test", "User "+userID[:4], locale); err != nil {
			t.Fatalf("user: %v", err)
		}
		if _, err := pool.Exec(ctx, `
			INSERT INTO workspace_members (workspace_id, user_id, role) VALUES ($1, $2, 'member')`,
			workspaceID, userID); err != nil {
			t.Fatalf("member: %v", err)
		}
	}

	service := New(pool, nil)
	subscription := service.Subscribe(workspaceID, firstUser)
	defer service.Unsubscribe(subscription)

	// Successful runs are opt-in: the reply itself is the completion signal.
	if err := service.Publish(ctx, Input{
		WorkspaceID: workspaceID, Type: TypeRunSucceeded, EventID: uuid.NewString(),
		Recipients: []string{firstUser}, Link: "topics/topic-0",
		Metadata: map[string]any{"agent_name": "Forge", "topic_title": "Ship"},
	}); err != nil {
		t.Fatalf("publish default-off run: %v", err)
	}
	if page, err := service.List(ctx, workspaceID, firstUser, ListFilter{}); err != nil {
		t.Fatalf("list before opt-in: %v", err)
	} else if len(page.Items) != 0 {
		t.Fatalf("run completion should be opt-in, got %+v", page.Items)
	}

	eventID := uuid.NewString()
	input := Input{
		WorkspaceID: workspaceID, Type: TypeRunFailed, EventID: eventID,
		Recipients: []string{firstUser, secondUser},
		Link:       "topics/topic-1",
		Metadata: map[string]any{
			"agent_name": "Forge", "topic_title": "Ship the release",
			"failure_stage": "tool",
		},
	}
	if err := service.Publish(ctx, input); err != nil {
		t.Fatalf("publish: %v", err)
	}
	// The same source event must not create a second row.
	if err := service.Publish(ctx, input); err != nil {
		t.Fatalf("publish duplicate: %v", err)
	}

	select {
	case event := <-subscription.Events:
		if event.Kind != EventNotification || event.Notification == nil {
			t.Fatalf("unexpected event: %+v", event)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("live notification not delivered")
	}

	page, err := service.List(ctx, workspaceID, firstUser, ListFilter{})
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if len(page.Items) != 1 || page.Unread != 1 {
		t.Fatalf("page = %+v", page)
	}
	if page.Items[0].Title == "" || page.Items[0].Category != "run" || page.Items[0].Severity != "error" {
		t.Fatalf("item = %+v", page.Items[0])
	}

	if err := service.SavePreferences(ctx, workspaceID, secondUser, []PreferenceUpdate{
		{Type: TypeRunFailed, Enabled: false},
	}); err != nil {
		t.Fatalf("save preferences: %v", err)
	}
	if err := service.Publish(ctx, Input{
		WorkspaceID: workspaceID, Type: TypeRunFailed, EventID: uuid.NewString(),
		Recipients: []string{firstUser, secondUser},
	}); err != nil {
		t.Fatalf("publish second: %v", err)
	}
	secondPage, err := service.List(ctx, workspaceID, secondUser, ListFilter{})
	if err != nil {
		t.Fatalf("list second: %v", err)
	}
	failures := 0
	for _, item := range secondPage.Items {
		if item.Type == TypeRunFailed {
			failures++
		}
	}
	if failures != 1 {
		t.Fatalf("opted-out user has %d run-failed notifications, want the original one only: %+v", failures, secondPage.Items)
	}
	if len(secondPage.Items) != 1 {
		t.Fatalf("second user items = %+v", secondPage.Items)
	}

drain:
	for {
		select {
		case <-subscription.Events:
		default:
			break drain
		}
	}
	unread, err := service.MarkRead(ctx, workspaceID, firstUser, ReadFilter{})
	if err != nil {
		t.Fatalf("mark read: %v", err)
	}
	if unread != 0 {
		t.Fatalf("unread after mark all = %d", unread)
	}
	// Mark-all clears the list by flag instead of replaying every id in the stream frame.
	select {
	case event := <-subscription.Events:
		if event.Kind != EventRead || event.Read == nil || !event.Read.All || len(event.Read.IDs) != 0 {
			t.Fatalf("mark-all event = %+v", event)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("mark-all read event not delivered")
	}
	// Enable the opt-in completion receipts this test exercises.
	if err := service.SavePreferences(ctx, workspaceID, firstUser, []PreferenceUpdate{
		{Type: TypeRunSucceeded, Enabled: true},
	}); err != nil {
		t.Fatalf("enable run receipts: %v", err)
	}
	// Reading a topic clears its run notifications without touching other destinations or
	// notifications that still need an approval.
	for _, link := range []string{"topics/topic-a", "topics/topic-b"} {
		if err := service.Publish(ctx, Input{
			WorkspaceID: workspaceID, Type: TypeRunSucceeded, EventID: uuid.NewString(),
			Recipients: []string{firstUser}, Link: link,
			Metadata: map[string]any{"agent_name": "Forge", "topic_title": "Ship"},
		}); err != nil {
			t.Fatalf("publish %s: %v", link, err)
		}
	}
	if err := service.Publish(ctx, Input{
		WorkspaceID: workspaceID, Type: TypeOperationRequested, EventID: uuid.NewString(),
		Recipients: []string{firstUser}, Link: "topics/topic-a",
		Metadata: map[string]any{"agent_name": "Forge", "topic_title": "Ship"},
	}); err != nil {
		t.Fatalf("publish approval: %v", err)
	}
	unread, err = service.MarkRead(ctx, workspaceID, firstUser, ReadFilter{
		Link: "topics/topic-a", Types: []string{TypeRunSucceeded},
	})
	if err != nil {
		t.Fatalf("mark read by link: %v", err)
	}
	if unread != 2 {
		t.Fatalf("unread after link read = %d, want 2", unread)
	}
	linkedPage, err := service.List(ctx, workspaceID, firstUser, ListFilter{})
	if err != nil {
		t.Fatalf("list after link read: %v", err)
	}
	for _, item := range linkedPage.Items {
		switch {
		case item.Link == "topics/topic-a" && item.Type == TypeRunSucceeded && item.ReadAt == nil:
			t.Fatalf("topic-a run notification still unread: %+v", item)
		case item.Link == "topics/topic-a" && item.Type == TypeOperationRequested && item.ReadAt != nil:
			t.Fatalf("approval notification should stay unread: %+v", item)
		case item.Link == "topics/topic-b" && item.ReadAt != nil:
			t.Fatalf("topic-b notification should stay unread: %+v", item)
		}
	}
	preferences, err := service.Preferences(ctx, workspaceID, secondUser, "zh-CN")
	if err != nil {
		t.Fatalf("preferences: %v", err)
	}
	found := false
	for _, category := range preferences {
		for _, item := range category.Types {
			if item.Type == TypeRunFailed {
				found = true
				if item.Enabled {
					t.Fatal("saved opt-out not reflected")
				}
			}
		}
	}
	if !found {
		t.Fatal("run failed preference missing")
	}
}

func TestHandleOperationRequestedNotifiesRequesterAndAdmins(t *testing.T) {
	dsn := pgtest.DSN(t, "notification_event")
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	pool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	defer pool.Close()
	if _, err := store.New(pool).MigrateUp(ctx); err != nil {
		t.Fatalf("migrate: %v", err)
	}

	workspaceID, requester, admin := uuid.NewString(), uuid.NewString(), uuid.NewString()
	if _, err := pool.Exec(ctx, `INSERT INTO workspaces (id, name) VALUES ($1, 'events')`, workspaceID); err != nil {
		t.Fatal(err)
	}
	for userID, role := range map[string]string{requester: "member", admin: "admin"} {
		if _, err := pool.Exec(ctx, `
			INSERT INTO users (id, email, display_name, locale) VALUES ($1, $2, 'User', 'en')`,
			userID, userID+"@example.test"); err != nil {
			t.Fatal(err)
		}
		if _, err := pool.Exec(ctx, `
			INSERT INTO workspace_members (workspace_id, user_id, role) VALUES ($1, $2, $3)`,
			workspaceID, userID, role); err != nil {
			t.Fatal(err)
		}
	}
	agentID, topicID, runID, operationID := uuid.NewString(), uuid.NewString(), uuid.NewString(), uuid.NewString()
	if _, err := pool.Exec(ctx, `
		INSERT INTO agents (id, workspace_id, name, visibility, tool, created_by)
		VALUES ($1, $2, 'Forge', 'private', 'pi', $3)`, agentID, workspaceID, requester); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `
		INSERT INTO topics (id, workspace_id, title, visibility, mode, owner_kind, owner_id, created_by,
			creator_kind, creator_id, started_at, started_by)
		VALUES ($1, $2, 'Release topic', 'public', 'directed', 'user', $3, $3, 'user', $3, now(), $3)`,
		topicID, workspaceID, requester); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `
		INSERT INTO operation_journal (
			id, workspace_id, run_id, topic_id, agent_id, permission_point, target_resource,
			params_digest, state, expires_at, requested_by, summary_key)
		VALUES ($1, $2, $3, $4, $5, 'app.release.deploy', 'app-1', 'digest', 'requested',
		        now() + interval '10 minutes', $6, 'summary')`,
		operationID, workspaceID, runID, topicID, agentID, requester); err != nil {
		t.Fatalf("operation: %v", err)
	}

	service := New(pool, nil)
	service.HandleEvent(ctx, v1Envelope(workspaceID, operationID, topicID, runID, agentID))
	for _, userID := range []string{requester, admin} {
		page, err := service.List(ctx, workspaceID, userID, ListFilter{})
		if err != nil {
			t.Fatalf("list %s: %v", userID, err)
		}
		if len(page.Items) != 1 || page.Items[0].Type != TypeOperationRequested {
			t.Fatalf("user %s notifications = %+v", userID, page.Items)
		}
	}
}

func v1Envelope(workspaceID, operationID, topicID, runID, agentID string) v1.EventEnvelope {
	return v1.EventEnvelope{
		EventID: uuid.NewString(), Type: v1.EventOperationRequested,
		SchemaVersion: v1.SchemaVersion, WorkspaceID: workspaceID,
		Source:  v1.EventSource{Kind: v1.SourceKindAgent, ID: agentID},
		Subject: v1.Subject{OperationID: operationID, TopicID: topicID, RunID: runID, AgentID: agentID},
		Payload: json.RawMessage(`{"permission_point":"app.release.deploy","target_resource":"app-1"}`),
	}
}

func TestHandleDeliveryEventsNotifiesActor(t *testing.T) {
	dsn := pgtest.DSN(t, "notification_delivery")
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	pool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	defer pool.Close()
	if _, err := store.New(pool).MigrateUp(ctx); err != nil {
		t.Fatalf("migrate: %v", err)
	}

	workspaceID, userID := uuid.NewString(), uuid.NewString()
	if _, err := pool.Exec(ctx, `INSERT INTO workspaces (id, name) VALUES ($1, 'delivery')`, workspaceID); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `
		INSERT INTO users (id, email, display_name, locale) VALUES ($1, $2, 'User', 'en')`,
		userID, userID+"@example.test"); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `
		INSERT INTO workspace_members (workspace_id, user_id, role) VALUES ($1, $2, 'member')`,
		workspaceID, userID); err != nil {
		t.Fatal(err)
	}
	appID, buildID, versionID, environmentID, releaseID :=
		uuid.NewString(), uuid.NewString(), uuid.NewString(), uuid.NewString(), uuid.NewString()
	if _, err := pool.Exec(ctx, `
		INSERT INTO apps (id, workspace_id, name, owner_id, source, created_by)
		VALUES ($1, $2, 'Atlas', $3, 'image', $3)`, appID, workspaceID, userID); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `
		INSERT INTO environments (id, workspace_id, name, created_by)
		VALUES ($1, $2, 'production', $3)`, environmentID, workspaceID, userID); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `
		INSERT INTO app_versions (id, workspace_id, app_id, source, image_digest, image_ref, created_by)
		VALUES ($1, $2, $3, 'image', 'sha256:abc', 'repo@sha256:abc', $4)`,
		versionID, workspaceID, appID, userID); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `
		INSERT INTO app_builds (id, workspace_id, app_id, kind, state, stage, created_by)
		VALUES ($1, $2, $3, 'build', 'succeeded', 'succeeded', $4)`,
		buildID, workspaceID, appID, userID); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `
		INSERT INTO releases (
			id, workspace_id, app_id, environment_id, intent, state, app_version_id,
			config_version, image_ref, image_digest, snapshot, snapshot_digest, actor_kind, actor_id)
		VALUES ($1, $2, $3, $4, 'deploy', 'succeeded', $5, 1, 'repo@sha256:abc', 'sha256:abc',
		        '{}', 'digest', 'user', $6)`,
		releaseID, workspaceID, appID, environmentID, versionID, userID); err != nil {
		t.Fatal(err)
	}

	service := New(pool, nil)
	service.HandleEvent(ctx, eventEnvelope(workspaceID, v1.EventAppBuildFinished,
		v1.Subject{AppID: appID, BuildID: buildID}, `{"state":"succeeded","stage":"succeeded"}`))
	service.HandleEvent(ctx, eventEnvelope(workspaceID, v1.EventReleaseFinished,
		v1.Subject{AppID: appID, ReleaseID: releaseID}, `{"state":"succeeded"}`))

	page, err := service.List(ctx, workspaceID, userID, ListFilter{})
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	types := map[string]bool{}
	for _, item := range page.Items {
		types[item.Type] = true
	}
	if !types[TypeBuildFinished] || !types[TypeReleaseFinished] {
		t.Fatalf("delivery notifications = %+v", page.Items)
	}
}

func eventEnvelope(workspaceID string, eventType v1.EventType, subject v1.Subject, payload string) v1.EventEnvelope {
	return v1.EventEnvelope{
		EventID: uuid.NewString(), Type: eventType, SchemaVersion: v1.SchemaVersion, WorkspaceID: workspaceID,
		Source:  v1.EventSource{Kind: v1.SourceKindSystem, ID: "controlplane"},
		Subject: subject, Payload: json.RawMessage(payload),
	}
}

func TestRetryableRunFailureDoesNotNotify(t *testing.T) {
	dsn := pgtest.DSN(t, "notification_retry")
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	pool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	defer pool.Close()
	if _, err := store.New(pool).MigrateUp(ctx); err != nil {
		t.Fatalf("migrate: %v", err)
	}

	workspaceID, userID := uuid.NewString(), uuid.NewString()
	agentID, topicID, roundID, workID, runID := uuid.NewString(), uuid.NewString(), uuid.NewString(), uuid.NewString(), uuid.NewString()
	if _, err := pool.Exec(ctx, `INSERT INTO workspaces (id, name) VALUES ($1, 'retry')`, workspaceID); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `
		INSERT INTO users (id, email, display_name, locale) VALUES ($1, $2, 'User', 'en')`,
		userID, userID+"@example.test"); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `
		INSERT INTO workspace_members (workspace_id, user_id, role) VALUES ($1, $2, 'member')`,
		workspaceID, userID); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `
		INSERT INTO agents (id, workspace_id, name, visibility, tool, created_by)
		VALUES ($1, $2, 'Forge', 'private', 'pi', $3)`, agentID, workspaceID, userID); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `
		INSERT INTO topics (id, workspace_id, title, visibility, mode, owner_kind, owner_id, created_by,
			creator_kind, creator_id, started_at, started_by)
		VALUES ($1, $2, 'Retry topic', 'public', 'directed', 'user', $3, $3, 'user', $3, now(), $3)`,
		topicID, workspaceID, userID); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `
		INSERT INTO topic_rounds (id, workspace_id, topic_id, state, mode, opened_by)
		VALUES ($1, $2, $3, 'open', 'directed', $4)`, roundID, workspaceID, topicID, userID); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `
		INSERT INTO topic_work_items (
			id, workspace_id, topic_id, round_id, agent_id, source_event_key, input_watermark, origin_user_id)
		VALUES ($1, $2, $3, $4, $5, 'message:retry', 1, $6)`,
		workID, workspaceID, topicID, roundID, agentID, userID); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `
		INSERT INTO runs (
			id, workspace_id, topic_id, round_id, agent_id, work_item_id,
			correlation_id, trigger, input_watermark, origin_user_id, config_version, state)
		VALUES ($1, $2, $3, $4, $5, $6, 'corr', 'mention', 1, $7, 1, 'queued')`,
		runID, workspaceID, topicID, roundID, agentID, workID, userID); err != nil {
		t.Fatal(err)
	}

	service := New(pool, nil)
	payload := `{"attempt_id":"` + uuid.NewString() + `","code":"timeout","failure_stage":"tool","retryable":true}`
	service.HandleEvent(ctx, eventEnvelope(workspaceID, v1.EventRunFailed,
		v1.Subject{RunID: runID, TopicID: topicID, AgentID: agentID}, payload))
	page, err := service.List(ctx, workspaceID, userID, ListFilter{})
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if len(page.Items) != 0 {
		t.Fatalf("retryable failure should not notify: %+v", page.Items)
	}

	if _, err := pool.Exec(ctx, `UPDATE runs SET state = 'failed' WHERE id = $1`, runID); err != nil {
		t.Fatal(err)
	}
	service.HandleEvent(ctx, eventEnvelope(workspaceID, v1.EventRunFailed,
		v1.Subject{RunID: runID, TopicID: topicID, AgentID: agentID}, payload))
	page, err = service.List(ctx, workspaceID, userID, ListFilter{})
	if err != nil {
		t.Fatalf("list terminal: %v", err)
	}
	if len(page.Items) != 1 || page.Items[0].Type != TypeRunFailed {
		t.Fatalf("terminal failure notifications = %+v", page.Items)
	}
}
