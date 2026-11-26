package topic

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/podgents/podgents/server/internal/pgtest"
	"github.com/podgents/podgents/server/internal/store"
)

// TestCreateHiddenTopicStaysOutOfList covers the automation path: the topic is created with
// the hidden switch, omitted from the list, and still readable by its owner.
func TestCreateHiddenTopicStaysOutOfList(t *testing.T) {
	dsn := pgtest.DSN(t, "topic_hidden")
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
	userID, workspaceID := uuid.NewString(), uuid.NewString()
	if _, err := pool.Exec(ctx, `INSERT INTO users (id, email, display_name) VALUES ($1, $2, 'Hidden')`,
		userID, "hidden-"+userID[:8]+"@example.dev"); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO workspaces (id, name) VALUES ($1, 'Hidden')`, workspaceID); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO workspace_members (workspace_id, user_id, role)
		VALUES ($1, $2, 'superadmin')`, workspaceID, userID); err != nil {
		t.Fatal(err)
	}
	service := New(pool, nil, nil, Options{})
	create := func(title string, hidden bool) Topic {
		t.Helper()
		item, err := service.CreateWithActor(ctx, workspaceID, UserActor(userID), CreateInput{
			Title: title, Visibility: "private", Mode: "directed", Hidden: hidden,
			FirstMessage: MessageInput{BodyFormat: "markdown", Body: "开始执行"},
		}, RequestMeta{})
		if err != nil {
			t.Fatalf("create %q: %v", title, err)
		}
		return item
	}
	visible := create("visible", false)
	hidden := create("hidden", true)

	listed, err := service.List(ctx, workspaceID, userID, ListOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if len(listed.Items) != 1 || listed.Items[0].ID != visible.ID {
		t.Fatalf("listed topics = %+v, want only %s", listed.Items, visible.ID)
	}
	if _, err := service.Get(ctx, workspaceID, hidden.ID, userID); err != nil {
		t.Fatalf("hidden topic must stay readable by id: %v", err)
	}
}
