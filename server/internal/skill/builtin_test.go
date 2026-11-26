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

func TestBuiltinSpecsValid(t *testing.T) {
	if len(builtinSpecs) != 2 {
		t.Fatalf("builtinSpecs count = %d, want 2", len(builtinSpecs))
	}
	seen := map[string]bool{}
	for _, spec := range builtinSpecs {
		seen[spec.Key] = true
		name, desc, content, err := validateWrite(Write{
			Name:        spec.Name,
			Description: spec.Description,
			Content:     spec.Content,
		})
		if err != nil {
			t.Fatalf("builtin spec %q invalid: %v", spec.Key, err)
		}
		if name != spec.Key || desc == "" || content == "" {
			t.Fatalf("unexpected spec values: %+v", spec)
		}
	}
	if !seen[BuiltinKeyAgentBrowser] || !seen[BuiltinKeyAgentDesktop] {
		t.Fatalf("missing expected builtin keys: %+v", seen)
	}
}

func TestBuiltinSkillsLifecycle(t *testing.T) {
	const schema = "podgents_skill_builtin_it"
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

	poolCfg, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		t.Fatalf("parse dsn: %v", err)
	}
	poolCfg.AfterConnect = func(ctx context.Context, conn *pgx.Conn) error {
		_, err := conn.Exec(ctx, "SET search_path TO "+schema)
		return err
	}
	pool, err := pgxpool.NewWithConfig(ctx, poolCfg)
	if err != nil {
		t.Fatalf("connect pool: %v", err)
	}
	t.Cleanup(pool.Close)
	if _, err := store.New(pool).MigrateUp(ctx); err != nil {
		t.Fatalf("migrate: %v", err)
	}

	wsID := uuid.NewString()
	userID := uuid.NewString()
	if _, err := pool.Exec(ctx, `INSERT INTO users (id, email, display_name) VALUES ($1, $2, 'Test')`, userID, userID+"@example.dev"); err != nil {
		t.Fatalf("insert user: %v", err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO workspaces (id, name) VALUES ($1, 'ws')`, wsID); err != nil {
		t.Fatalf("insert workspace: %v", err)
	}

	svc := New(pool)
	skills, err := svc.List(ctx, wsID)
	if err != nil {
		t.Fatalf("list skills: %v", err)
	}
	if len(skills) != 2 {
		t.Fatalf("skills count = %d, want 2", len(skills))
	}
	for _, item := range skills {
		if !item.IsBuiltin || item.Source != SourceBuiltin {
			t.Fatalf("expected builtin skill, got %+v", item)
		}
	}

	// EnsureBuiltin is idempotent and BuiltinSkillIDs returns both in canonical order.
	ids, err := svc.BuiltinSkillIDs(ctx, wsID)
	if err != nil || len(ids) != 2 {
		t.Fatalf("BuiltinSkillIDs = %v, %v", ids, err)
	}

	browser := skills[0]
	// Built-in skills cannot be deleted.
	err = svc.Delete(ctx, wsID, userID, browser.ID, nil, RequestMeta{})
	var apiErr v1.APIError
	if !errors.As(err, &apiErr) || apiErr.Code != v1.ErrConflict || apiErr.Details["reason"] != "builtin_skill_cannot_delete" {
		t.Fatalf("delete builtin = %v, want conflict/builtin_skill_cannot_delete", err)
	}

	// Built-in skills cannot be renamed or auto-updated.
	newName := "renamed"
	_, err = svc.Update(ctx, wsID, userID, browser.ID, Update{Name: &newName}, nil, RequestMeta{})
	if !errors.As(err, &apiErr) || apiErr.Details["reason"] != "builtin_skill_name_immutable" {
		t.Fatalf("rename builtin = %v, want builtin_skill_name_immutable", err)
	}
	autoOn := true
	_, err = svc.Update(ctx, wsID, userID, browser.ID, Update{AutoUpdate: &autoOn}, nil, RequestMeta{})
	if !errors.As(err, &apiErr) || apiErr.Details["reason"] != "auto_update_unsupported_source" {
		t.Fatalf("auto_update builtin = %v, want auto_update_unsupported_source", err)
	}

	// Overwrite import must not clobber a built-in skill.
	res, err := svc.applyImport(ctx, wsID, userID, Write{
		Name: browser.Name, Description: "custom", Content: "custom body",
	}, SourceRepo, map[string]any{"kind": SourceRepo}, OnConflictOverwrite, RequestMeta{})
	if err != nil || res.Status != ImportConflict || res.Reason != "builtin_skill_cannot_overwrite" {
		t.Fatalf("overwrite builtin = %+v, %v", res, err)
	}
}
