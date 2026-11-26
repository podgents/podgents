package skill

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/server/internal/pgtest"
	"github.com/podgents/podgents/server/internal/store"
)

func TestValidateAutoUpdate(t *testing.T) {
	if err := validateAutoUpdate(SourceManual, false); err != nil {
		t.Fatalf("手动技能关闭自动更新应当允许: %v", err)
	}
	for _, source := range []string{SourceRepo, SourceRuntime} {
		if err := validateAutoUpdate(source, true); err != nil {
			t.Fatalf("%s 开启自动更新应当允许: %v", source, err)
		}
	}
	err := validateAutoUpdate(SourceManual, true)
	var apiErr v1.APIError
	if !errors.As(err, &apiErr) || apiErr.Code != v1.ErrInvalidArgument {
		t.Fatalf("手动技能开启自动更新应被拒绝: %v", err)
	}
	if reason, _ := apiErr.Details["reason"].(string); reason != "auto_update_unsupported_source" {
		t.Fatalf("reason = %q", reason)
	}
}

func TestSyncFailureReason(t *testing.T) {
	cases := []struct {
		name string
		err  error
		want string
	}{
		{"reason", v1.NewAPIError(v1.ErrUnavailable, map[string]any{"reason": "repo_fetch_failed"}), "repo_fetch_failed"},
		{"field", v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "path"}), "invalid_path"},
		{"other", errors.New("boom"), "sync_failed"},
	}
	for _, item := range cases {
		t.Run(item.name, func(t *testing.T) {
			if got := syncFailureReason(item.err); got != item.want {
				t.Fatalf("got %q want %q", got, item.want)
			}
		})
	}
}

// TestAutoUpdateSync is a real PostgreSQL integration test: only content changes create a new version; failures only update status.
func TestAutoUpdateSync(t *testing.T) {
	const schema = "podgents_skill_au_it"
	dsn := pgtest.DSN(t, schema)
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	admin, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Fatalf("connect admin pool: %v", err)
	}
	if _, err := admin.Exec(ctx, "DROP SCHEMA IF EXISTS "+schema+" CASCADE"); err != nil {
		t.Fatalf("drop schema: %v", err)
	}
	if _, err := admin.Exec(ctx, "CREATE SCHEMA "+schema); err != nil {
		t.Fatalf("create schema: %v", err)
	}
	admin.Close()

	cfg, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		t.Fatalf("parse dsn: %v", err)
	}
	cfg.AfterConnect = func(ctx context.Context, conn *pgx.Conn) error {
		_, err := conn.Exec(ctx, "SET search_path TO "+schema)
		return err
	}
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		t.Fatalf("connect pool: %v", err)
	}
	t.Cleanup(pool.Close)
	if _, err := store.New(pool).MigrateUp(ctx); err != nil {
		t.Fatalf("migrate: %v", err)
	}

	workspaceID, userID := uuid.NewString(), uuid.NewString()
	if _, err := pool.Exec(ctx, `INSERT INTO workspaces (id, name) VALUES ($1, 'ws')`, workspaceID); err != nil {
		t.Fatalf("seed workspace: %v", err)
	}
	if _, err := pool.Exec(ctx,
		`INSERT INTO users (id, email, display_name) VALUES ($1, $2, 'owner')`,
		userID, userID[:8]+"@example.test"); err != nil {
		t.Fatalf("seed user: %v", err)
	}

	svc := New(pool)
	body := []byte("---\nname: release\ndescription: 发布流程\n---\n步骤一")
	svc.SetFetcher(func(context.Context, string) ([]byte, error) { return body, nil })

	imported, err := svc.Import(ctx, workspaceID, userID, ImportRequest{
		Source: SourceRepo, URL: "https://github.com/acme/skills/tree/main/release",
	}, RequestMeta{})
	if err != nil || imported.Status != ImportCreated {
		t.Fatalf("import: %v %+v", err, imported)
	}
	skillID := imported.Skill.ID

	// Manual skills cannot enable auto-update.
	manual, err := svc.Create(ctx, workspaceID, userID, Write{Name: "manual", Content: "内容"}, RequestMeta{})
	if err != nil {
		t.Fatalf("create manual: %v", err)
	}
	enabled := true
	if _, err := svc.Update(ctx, workspaceID, userID, manual.ID, Update{AutoUpdate: &enabled}, nil, RequestMeta{}); err == nil {
		t.Fatal("手动技能开启自动更新必须被拒绝")
	}

	// Enabling auto-update does not create a new version.
	before := imported.Skill.Version
	toggled, err := svc.Update(ctx, workspaceID, userID, skillID, Update{AutoUpdate: &enabled}, nil, RequestMeta{})
	if err != nil {
		t.Fatalf("enable auto update: %v", err)
	}
	if !toggled.AutoUpdate || toggled.Version != before {
		t.Fatalf("auto_update=%v version=%d, want true and %d", toggled.AutoUpdate, toggled.Version, before)
	}
	if toggled.LastSyncedAt != nil || toggled.LastSyncStatus != "" {
		t.Fatalf("开启后应重置同步记录: %+v", toggled)
	}

	// Unchanged content: no new version, only a successful sync record.
	if bumped, err := svc.SyncAutoUpdate(ctx, 0); err != nil || bumped != 0 {
		t.Fatalf("same content sync: bumped=%d err=%v", bumped, err)
	}
	current, err := svc.Get(ctx, workspaceID, skillID)
	if err != nil {
		t.Fatalf("get after sync: %v", err)
	}
	if current.Version != before || current.LastSyncStatus != SyncOK || current.LastSyncedAt == nil {
		t.Fatalf("未变化时不应产生新版本: version=%d status=%q synced=%v",
			current.Version, current.LastSyncStatus, current.LastSyncedAt)
	}

	// Not due: a recently synced skill is not fetched again within the minimum interval.
	if bumped, err := svc.SyncAutoUpdate(ctx, time.Hour); err != nil || bumped != 0 {
		t.Fatalf("freshly synced skill must wait for the interval: bumped=%d err=%v", bumped, err)
	}

	// Changed content: create a new version and keep the name unchanged.
	svc.SetFetcher(func(context.Context, string) ([]byte, error) {
		return []byte("---\nname: release\ndescription: 发布流程 v2\n---\n步骤一\n步骤二"), nil
	})
	if bumped, err := svc.SyncAutoUpdate(ctx, 0); err != nil || bumped != 1 {
		t.Fatalf("changed content sync: bumped=%d err=%v", bumped, err)
	}
	current, err = svc.Get(ctx, workspaceID, skillID)
	if err != nil {
		t.Fatalf("get after bump: %v", err)
	}
	if current.Version != before+1 || current.Name != "release" || current.Description != "发布流程 v2" {
		t.Fatalf("version=%d name=%q description=%q", current.Version, current.Name, current.Description)
	}
	content, missing, err := svc.ResolveContent(ctx, workspaceID, skillID, current.Version)
	if err != nil || missing || content != "步骤一\n步骤二" {
		t.Fatalf("resolved content = %q missing=%v err=%v", content, missing, err)
	}

	// Fetch failure: only record status; content and version remain unchanged.
	svc.SetFetcher(func(context.Context, string) ([]byte, error) { return nil, errors.New("network down") })
	if _, err := svc.SyncAutoUpdate(ctx, 0); err != nil {
		t.Fatalf("failing sync must not abort the loop: %v", err)
	}
	current, err = svc.Get(ctx, workspaceID, skillID)
	if err != nil {
		t.Fatalf("get after failure: %v", err)
	}
	if current.Version != before+1 || current.LastSyncStatus != SyncFailed ||
		current.LastSyncError != "repo_fetch_failed" {
		t.Fatalf("失败后应保留原版本并记录原因: version=%d status=%q error=%q",
			current.Version, current.LastSyncStatus, current.LastSyncError)
	}

	// No further sync after disabling auto-update.
	disabled := false
	if _, err := svc.Update(ctx, workspaceID, userID, skillID, Update{AutoUpdate: &disabled}, nil, RequestMeta{}); err != nil {
		t.Fatalf("disable auto update: %v", err)
	}
	svc.SetFetcher(func(context.Context, string) ([]byte, error) {
		return []byte("---\nname: release\n---\n步骤三"), nil
	})
	if bumped, err := svc.SyncAutoUpdate(ctx, 0); err != nil || bumped != 0 {
		t.Fatalf("disabled skill must be skipped: bumped=%d err=%v", bumped, err)
	}
	current, err = svc.Get(ctx, workspaceID, skillID)
	if err != nil {
		t.Fatalf("get after disable: %v", err)
	}
	if current.Version != before+1 {
		t.Fatalf("关闭后不应再更新: version=%d", current.Version)
	}
}

