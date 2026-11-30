package skill

import (
	"context"
	"errors"
	"strings"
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
	svc, _, wsID, userID := builtinFixture(t, "podgents_skill_builtin_it")
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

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
	if got := builtinByKey(t, skills, BuiltinKeyAgentBrowser).UpstreamVersion; got != builtinAgentBrowserVersion {
		t.Fatalf("browser version = %q, want %q", got, builtinAgentBrowserVersion)
	}
	if got := builtinByKey(t, skills, BuiltinKeyAgentDesktop).UpstreamVersion; got != builtinAgentDesktopVersion {
		t.Fatalf("desktop version = %q, want %q", got, builtinAgentDesktopVersion)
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
	}, SourceRepo, map[string]any{"kind": SourceRepo}, "", OnConflictOverwrite, RequestMeta{})
	if err != nil || res.Status != ImportConflict || res.Reason != "builtin_skill_cannot_overwrite" {
		t.Fatalf("overwrite builtin = %+v, %v", res, err)
	}
}

// builtinFixture provisions an isolated schema holding one workspace and returns the skill service.
func builtinFixture(t *testing.T, schema string) (*Service, *pgxpool.Pool, string, string) {
	t.Helper()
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
	return New(pool), pool, wsID, userID
}

func TestBuiltinCopyUntouched(t *testing.T) {
	cases := []struct {
		name         string
		version      int
		upstreamHash string
		current      string
		want         bool
	}{
		{"original seed", 1, "", "a", true},
		{"unmodified release content", 2, "a", "a", true},
		{"edited release content", 2, "a", "b", false},
		{"edited seed", 2, "", "b", false},
	}
	for _, tc := range cases {
		if got := builtinCopyUntouched(tc.version, tc.upstreamHash, tc.current); got != tc.want {
			t.Fatalf("%s: builtinCopyUntouched = %v, want %v", tc.name, got, tc.want)
		}
	}
}

func TestBuiltinContentFollowsRelease(t *testing.T) {
	svc, _, wsID, userID := builtinFixture(t, "podgents_skill_builtin_release_it")
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	original := append([]builtinSpec(nil), builtinSpecs...)
	t.Cleanup(func() { builtinSpecs = original })

	skills, err := svc.List(ctx, wsID)
	if err != nil {
		t.Fatalf("list skills: %v", err)
	}
	if got := builtinByKey(t, skills, BuiltinKeyAgentBrowser).Version; got != 1 {
		t.Fatalf("seeded browser version = %d, want 1", got)
	}

	// A release ships new built-in content: untouched copies move to it.
	shipBuiltin(t, BuiltinKeyAgentBrowser, "# agent-browser\n\nrelease two", "Browser automation CLI for AI agents")
	shipBuiltin(t, BuiltinKeyAgentDesktop, "# agent-desktop\n\nrelease two", "Drive desktop apps")
	skills, err = svc.List(ctx, wsID)
	if err != nil {
		t.Fatalf("list skills after release: %v", err)
	}
	browser := builtinByKey(t, skills, BuiltinKeyAgentBrowser)
	if browser.Version != 2 || !strings.Contains(browser.Content, "release two") {
		t.Fatalf("browser after release = version %d content %q, want version 2 with the release content", browser.Version, browser.Content)
	}
	if got := builtinByKey(t, skills, BuiltinKeyAgentDesktop).Version; got != 2 {
		t.Fatalf("desktop after release = version %d, want 2", got)
	}

	// A workspace description edit stays while the content keeps following the release.
	wording := "Drive desktop apps on the Mac"
	described, err := svc.Update(ctx, wsID, userID, builtinByKey(t, skills, BuiltinKeyAgentDesktop).ID,
		Update{Description: &wording}, nil, RequestMeta{})
	if err != nil {
		t.Fatalf("edit builtin description: %v", err)
	}
	if described.Description != wording {
		t.Fatalf("description after edit = %q, want %q", described.Description, wording)
	}

	// A workspace content edit survives later releases.
	custom := "# agent-browser\n\nworkspace copy"
	edited, err := svc.Update(ctx, wsID, userID, browser.ID, Update{Content: &custom}, nil, RequestMeta{})
	if err != nil {
		t.Fatalf("edit builtin content: %v", err)
	}
	shipBuiltin(t, BuiltinKeyAgentBrowser, "# agent-browser\n\nrelease three", "Browser automation CLI for AI agents")
	shipBuiltin(t, BuiltinKeyAgentDesktop, "# agent-desktop\n\nrelease three", "Drive desktop apps on the computer")
	skills, err = svc.List(ctx, wsID)
	if err != nil {
		t.Fatalf("list skills after second release: %v", err)
	}
	browser = builtinByKey(t, skills, BuiltinKeyAgentBrowser)
	if browser.Version != edited.Version || strings.TrimSpace(browser.Content) != custom {
		t.Fatalf("edited builtin = version %d, want version %d kept with workspace content", browser.Version, edited.Version)
	}
	desktop := builtinByKey(t, skills, BuiltinKeyAgentDesktop)
	if !strings.Contains(desktop.Content, "release three") {
		t.Fatalf("desktop content = %q, want the release content", desktop.Content)
	}
	if desktop.Description != wording {
		t.Fatalf("desktop description = %q, want the workspace wording %q", desktop.Description, wording)
	}
}

func TestBuiltinCheckKeepsFollowingTheRelease(t *testing.T) {
	svc, _, wsID, _ := builtinFixture(t, "podgents_skill_builtin_check_it")
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	original := append([]builtinSpec(nil), builtinSpecs...)
	t.Cleanup(func() { builtinSpecs = original })

	skills, err := svc.List(ctx, wsID)
	if err != nil {
		t.Fatalf("list skills: %v", err)
	}
	browser := builtinByKey(t, skills, BuiltinKeyAgentBrowser)

	// A release ships new content and the workspace checks it before the catalog is listed again.
	shipBuiltin(t, BuiltinKeyAgentBrowser, "# agent-browser\n\nrelease two", "Browser automation CLI for AI agents")
	checked, err := svc.CheckUpdate(ctx, wsID, browser.ID)
	if err != nil {
		t.Fatalf("check builtin update: %v", err)
	}
	if !checked.UpdateAvailable {
		t.Fatalf("checked builtin = no update available, want one")
	}
	if checked.UpstreamHash != "" {
		t.Fatalf("checked builtin = upstream hash %q, want the alignment marker left alone", checked.UpstreamHash)
	}

	skills, err = svc.List(ctx, wsID)
	if err != nil {
		t.Fatalf("list skills after check: %v", err)
	}
	browser = builtinByKey(t, skills, BuiltinKeyAgentBrowser)
	if browser.Version != 2 || !strings.Contains(browser.Content, "release two") {
		t.Fatalf("builtin after check = version %d content %q, want version 2 with the release content", browser.Version, browser.Content)
	}
}

// shipBuiltin replaces the shipped content of one built-in skill, standing in for a release.
func shipBuiltin(t *testing.T, key, content, description string) {
	t.Helper()
	for i := range builtinSpecs {
		if builtinSpecs[i].Key == key {
			builtinSpecs[i].Content = strings.TrimSpace(content)
			builtinSpecs[i].Description = description
			return
		}
	}
	t.Fatalf("builtin spec %q not found", key)
}

func builtinByKey(t *testing.T, skills []Skill, key string) Skill {
	t.Helper()
	for _, item := range skills {
		if item.BuiltinKey == key {
			return item
		}
	}
	t.Fatalf("builtin skill %q not found", key)
	return Skill{}
}
