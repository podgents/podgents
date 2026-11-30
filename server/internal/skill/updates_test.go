package skill

import (
	"context"
	"encoding/json"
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

func TestResolveSourceTargetMultiProviders(t *testing.T) {
	cases := []struct {
		name         string
		raw          string
		allowCustom  bool
		wantProvider string
		wantURL      string
	}{
		{
			name:         "gitlab tree",
			raw:          "https://gitlab.com/group/sub/repo/-/tree/main/skills/audit",
			wantProvider: ProviderGitLab,
			wantURL:      "https://gitlab.com/group/sub/repo/-/raw/main/skills/audit/SKILL.md",
		},
		{
			name:         "gitee repo root",
			raw:          "https://gitee.com/acme/skills",
			wantProvider: ProviderGitee,
			wantURL:      "https://gitee.com/acme/skills/raw/HEAD/SKILL.md",
		},
		{
			name:         "skills.sh skill path",
			raw:          "https://skills.sh/vercel-labs/agent-skills/react-best-practices",
			wantProvider: ProviderSkillsSH,
			wantURL:      "https://raw.githubusercontent.com/vercel-labs/agent-skills/HEAD/skills/react-best-practices/SKILL.md",
		},
		{
			name:         "clawhub skill",
			raw:          "https://clawhub.ai/acme/browser-helper",
			wantProvider: ProviderClawHub,
			wantURL:      "https://clawhub.ai/api/v1/skills/browser-helper/file?path=SKILL.md",
		},
		{
			name:         "npm shorthand",
			raw:          "npm:@acme/skill-pack",
			wantProvider: ProviderNPM,
		},
		{
			name:         "custom HTTPS markdown URL",
			raw:          "https://skills.example.org/team/review/SKILL.md",
			allowCustom:  true,
			wantProvider: ProviderCustom,
			wantURL:      "https://skills.example.org/team/review/SKILL.md",
		},
	}

	for _, item := range cases {
		t.Run(item.name, func(t *testing.T) {
			spec, err := resolveSourceTarget(item.raw, item.allowCustom)
			if err != nil {
				t.Fatalf("resolveSourceTarget(%q) error = %v", item.raw, err)
			}
			if spec.provider != item.wantProvider {
				t.Fatalf("provider = %q, want %q", spec.provider, item.wantProvider)
			}
			if item.wantURL != "" && (len(spec.candidates) == 0 || spec.candidates[0] != item.wantURL) {
				t.Fatalf("candidates = %v, want %q", spec.candidates, item.wantURL)
			}
		})
	}

	if _, err := resolveSourceTarget("https://skills.example.org/team/review/SKILL.md", false); err == nil {
		t.Fatal("custom host must require allowCustom=true")
	}
}

func TestSkillCheckUpdateApplyAndLinkSource(t *testing.T) {
	const schema = "podgents_skill_updates_it"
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

	workspaceID, machineID, userID := uuid.NewString(), uuid.NewString(), uuid.NewString()
	if _, err := pool.Exec(ctx, `INSERT INTO workspaces (id, name) VALUES ($1, 'ws')`, workspaceID); err != nil {
		t.Fatalf("seed workspace: %v", err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO users (id, email, display_name) VALUES ($1, $2, 'owner')`, userID, userID[:8]+"@example.test"); err != nil {
		t.Fatalf("seed user: %v", err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO machines (id, workspace_id, name, os, arch, daemon_state) VALUES ($1, $2, 'mac', 'darwin', 'arm64', 'online')`, machineID, workspaceID); err != nil {
		t.Fatalf("seed machine: %v", err)
	}

	snapshot, _ := json.Marshal([]map[string]any{
		{
			"tool": "pi", "name": "review", "path": "/skills/review", "hash": "h1",
			"source_url": "https://skills.sh/acme/skills/review", "content": "---\nname: review\nversion: 1.0.0\n---\nv1 body",
		},
	})
	if _, err := pool.Exec(ctx, `UPDATE machines SET runtime_skills = $2, runtime_skills_probed_at = now() WHERE id = $1`, machineID, snapshot); err != nil {
		t.Fatalf("seed snapshot: %v", err)
	}

	svc := New(pool)
	upstreamBody := "---\nname: review\nversion: 1.0.0\n---\nv1 body"
	svc.SetFetcher(func(_ context.Context, _ string) ([]byte, error) {
		return []byte(upstreamBody), nil
	})

	// 1. Runtime import detects upstream origin and leaves auto_update false by default.
	imported, err := svc.Import(ctx, workspaceID, userID, ImportRequest{
		Source: SourceRuntime, MachineID: machineID, Path: "/skills/review",
	}, RequestMeta{})
	if err != nil || imported.Skill == nil {
		t.Fatalf("runtime import: %v %+v", err, imported)
	}
	if imported.Skill.AutoUpdate {
		t.Fatal("auto_update must default to false")
	}
	if got, _ := imported.Skill.Origin["url"].(string); got != "https://skills.sh/acme/skills/review" {
		t.Fatalf("expected detected upstream url, got %#v", imported.Skill.Origin)
	}
	if imported.Skill.UpstreamVersion != "1.0.0" {
		t.Fatalf("imported version = %q, want the version the skill file declares", imported.Skill.UpstreamVersion)
	}

	// 2. Upstream changes -> CheckUpdate only flags the update and keeps the held version;
	// ApplyUpdate then moves both content and version to the upstream release.
	upstreamBody = "---\nname: review\nversion: 2.0.0\n---\nv2 body"
	checked, err := svc.CheckUpdate(ctx, workspaceID, imported.Skill.ID)
	if err != nil {
		t.Fatalf("CheckUpdate: %v", err)
	}
	if !checked.UpdateAvailable || checked.UpstreamVersion != "1.0.0" || checked.Version != 1 {
		t.Fatalf("unexpected checked state: %+v", checked)
	}

	applied, err := svc.ApplyUpdate(ctx, workspaceID, userID, imported.Skill.ID, &checked.Version, RequestMeta{})
	if err != nil {
		t.Fatalf("ApplyUpdate: %v", err)
	}
	if applied.Version != 2 || applied.UpdateAvailable || applied.Content != "v2 body" || applied.UpstreamVersion != "2.0.0" {
		t.Fatalf("unexpected applied state: %+v", applied)
	}

	// 3. Manual skill linked to a custom source can check & apply updates.
	manual, err := svc.Create(ctx, workspaceID, userID, Write{Name: "custom-skill", Content: "initial"}, RequestMeta{})
	if err != nil {
		t.Fatalf("Create manual: %v", err)
	}
	linked, err := svc.LinkSource(ctx, workspaceID, userID, manual.ID, LinkSourceInput{
		URL: "https://custom.example.org/skills/custom-skill/SKILL.md", AllowCustom: true,
	}, &manual.Version, RequestMeta{})
	if err != nil {
		t.Fatalf("LinkSource: %v", err)
	}
	if linked.Source != SourceRepo || linked.Origin["custom"] != true {
		t.Fatalf("unexpected linked skill: %+v", linked)
	}

	upstreamBody = "---\nname: custom-skill\nversion: 1.1.0\n---\nupdated custom"
	checkedManual, err := svc.CheckUpdate(ctx, workspaceID, linked.ID)
	if err != nil || !checkedManual.UpdateAvailable {
		t.Fatalf("CheckUpdate manual linked = %+v, %v", checkedManual, err)
	}
	updatedManual, err := svc.ApplyUpdate(ctx, workspaceID, userID, linked.ID, &linked.Version, RequestMeta{})
	if err != nil || updatedManual.Version != 2 || updatedManual.Content != "updated custom" {
		t.Fatalf("ApplyUpdate manual linked = %+v, %v", updatedManual, err)
	}

	// 4. Manual content update clears stale update_available and upstream tracking state.
	upstreamBody = "---\nname: custom-skill\nversion: 1.2.0\n---\nnewer upstream"
	flagged, err := svc.CheckUpdate(ctx, workspaceID, updatedManual.ID)
	if err != nil || !flagged.UpdateAvailable || flagged.UpstreamVersion != "1.1.0" {
		t.Fatalf("expected UpdateAvailable=true and the held version 1.1.0, got %+v, %v", flagged, err)
	}
	newBody := "manual override"
	edited, err := svc.Update(ctx, workspaceID, userID, flagged.ID, Update{Content: &newBody}, &flagged.Version, RequestMeta{})
	if err != nil {
		t.Fatalf("manual Update: %v", err)
	}
	if edited.UpdateAvailable || edited.UpstreamVersion != "" || edited.LastCheckError != "" {
		t.Fatalf("manual content update left stale update metadata: %+v", edited)
	}

	// 5. Clearing source reverts linked repo skill back to manual and disables auto_update.
	unlinked, err := svc.LinkSource(ctx, workspaceID, userID, edited.ID, LinkSourceInput{URL: ""}, &edited.Version, RequestMeta{})
	if err != nil {
		t.Fatalf("unlink source: %v", err)
	}
	if unlinked.Source != SourceManual || unlinked.AutoUpdate {
		t.Fatalf("unlinked = %+v", unlinked)
	}
	if _, err := svc.CheckUpdate(ctx, workspaceID, unlinked.ID); err == nil {
		t.Fatal("manual skill without source must reject CheckUpdate")
	} else {
		var apiErr v1.APIError
		if !errors.As(err, &apiErr) || apiErr.Details["reason"] != "skill_no_source" {
			t.Fatalf("unexpected error: %v", err)
		}
	}

	// 6. A repo import records the version its skill file declares.
	upstreamBody = "---\nname: release-notes\nversion: 4.1.0\n---\nrepo body"
	fromRepo, err := svc.Import(ctx, workspaceID, userID, ImportRequest{
		Source: SourceRepo, URL: "https://github.com/acme/skills/tree/main/release-notes",
	}, RequestMeta{})
	if err != nil || fromRepo.Skill == nil {
		t.Fatalf("repo import: %v %+v", err, fromRepo)
	}
	if fromRepo.Skill.UpstreamVersion != "4.1.0" {
		t.Fatalf("repo import version = %q, want 4.1.0", fromRepo.Skill.UpstreamVersion)
	}
}
