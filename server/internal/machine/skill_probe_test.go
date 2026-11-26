package machine

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/podgents/podgents/server/internal/pgtest"
	"github.com/podgents/podgents/server/internal/store"
)

// TestSkillProbeRoundTrip is a real PostgreSQL integration test covering probe request, claim, report and cached reads.
func TestSkillProbeRoundTrip(t *testing.T) {
	const schema = "podgents_skill_probe_it"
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

	workspaceID, machineID, token := uuid.NewString(), uuid.NewString(), "probe-token"
	if _, err := pool.Exec(ctx, `INSERT INTO workspaces (id, name) VALUES ($1, 'ws')`, workspaceID); err != nil {
		t.Fatalf("seed workspace: %v", err)
	}
	if _, err := pool.Exec(ctx, `
		INSERT INTO machines (id, workspace_id, name, os, arch, daemon_state)
		VALUES ($1, $2, 'mac', 'darwin', 'arm64', 'online')`, machineID, workspaceID); err != nil {
		t.Fatalf("seed machine: %v", err)
	}
	if _, err := pool.Exec(ctx, `
		INSERT INTO machine_credentials (workspace_id, machine_id, token_hash)
		VALUES ($1, $2, $3)`, workspaceID, machineID, hashToken(token)); err != nil {
		t.Fatalf("seed credential: %v", err)
	}

	svc := New(pool, Options{})

	// 1) No probe yet: reading requests a probe; the daemon claims it and reports the snapshot.
	skills, probedAt, err := svc.ProbeRuntimeSkills(ctx, workspaceID, machineID)
	if err != nil {
		t.Fatalf("probe: %v", err)
	}
	if len(skills) != 0 || probedAt != nil {
		t.Fatalf("无探测记录时应返回空快照: %#v %v", skills, probedAt)
	}
	claim, err := svc.ClaimSkillProbe(ctx, token)
	if err != nil || !claim.Requested {
		t.Fatalf("待处理探测必须被领取: %#v %v", claim, err)
	}
	if claim, err := svc.ClaimSkillProbe(ctx, token); err != nil || claim.Requested {
		t.Fatalf("领取后不应再返回请求: %#v %v", claim, err)
	}

	// Regular probes report metadata only: the default form, keeping skill bodies out of one request.
	if err := svc.ReportSkillProbe(ctx, token, SkillProbeReport{Skills: []RuntimeSkill{{
		Tool: "pi", Name: "review", Description: "检查", Path: "/home/u/.pi/agent/skills/review",
		Hash: "h1",
	}}}); err != nil {
		t.Fatalf("report: %v", err)
	}
	skills, probedAt, err = svc.RuntimeSkillSnapshot(ctx, workspaceID, machineID)
	if err != nil || len(skills) != 1 || skills[0].Content != "" || probedAt == nil {
		t.Fatalf("元数据探测不应带正文: %#v %v %v", skills, probedAt, err)
	}

	// Content must be requested by path: the daemon includes that path's body only in this report.
	if err := svc.RequestSkillProbe(ctx, workspaceID, machineID, "/home/u/.pi/agent/skills/review"); err != nil {
		t.Fatalf("request content: %v", err)
	}
	contentClaim, err := svc.ClaimSkillProbe(ctx, token)
	if err != nil || !contentClaim.Requested || len(contentClaim.Paths) != 1 {
		t.Fatalf("按路径取正文的请求应带上路径: %#v %v", contentClaim, err)
	}
	if err := svc.ReportSkillProbe(ctx, token, SkillProbeReport{Skills: []RuntimeSkill{{
		Tool: "pi", Name: "review", Description: "检查", Path: "/home/u/.pi/agent/skills/review",
		Hash: "h1", Content: "步骤",
	}}}); err != nil {
		t.Fatalf("content report: %v", err)
	}
	skills, _, err = svc.RuntimeSkillSnapshot(ctx, workspaceID, machineID)
	if err != nil || len(skills) != 1 || skills[0].Content != "步骤" {
		t.Fatalf("点名路径的正文应保存: %#v %v", skills, err)
	}

	// 2) Lists return metadata only and trigger no new probe while the cache is fresh.
	list, err := svc.RuntimeSkills(ctx, workspaceID, machineID)
	if err != nil || len(list) != 1 || list[0].Content != "" {
		t.Fatalf("列表应只含元数据: %#v %v", list, err)
	}
	if claim, err := svc.ClaimSkillProbe(ctx, token); err != nil || claim.Requested {
		t.Fatalf("新鲜缓存不应再发起探测: %#v %v", claim, err)
	}

	// 2b) The same probe also reports runtime MCP servers (name, transport, source only).
	if err := svc.ReportSkillProbe(ctx, token, SkillProbeReport{
		Skills: []RuntimeSkill{{Tool: "pi", Name: "review", Path: "/home/u/.pi/agent/skills/review", Hash: "h1"}},
		MCPServers: []RuntimeMCPServer{
			{Tool: "claude-code", Name: "playwright", Transport: "stdio", Source: "user"},
			{Tool: "codex", Name: "remote", Transport: "http", Source: "user"},
		},
	}); err != nil {
		t.Fatalf("report mcp: %v", err)
	}
	mcp, err := svc.RuntimeMCPServers(ctx, workspaceID, machineID)
	if err != nil || len(mcp) != 2 || mcp[0].Name != "playwright" || mcp[1].Transport != "http" {
		t.Fatalf("MCP 清单应保存: %#v %v", mcp, err)
	}

	// 3) An empty report means the machine currently has no skills.
	if err := svc.ReportSkillProbe(ctx, token, SkillProbeReport{}); err != nil {
		t.Fatalf("empty report: %v", err)
	}
	if skills, _, err := svc.RuntimeSkillSnapshot(ctx, workspaceID, machineID); err != nil || len(skills) != 0 {
		t.Fatalf("空回报应清空快照: %#v %v", skills, err)
	}

	// 4) Stale cache: reading triggers a probe; a daemon report within the wait window supplies fresh content.
	if _, err := pool.Exec(ctx, `
		UPDATE machines SET runtime_skills_probed_at = now() - interval '10 minutes'
		WHERE id = $1`, machineID); err != nil {
		t.Fatalf("age snapshot: %v", err)
	}
	go func() {
		deadline := time.Now().Add(5 * time.Second)
		for time.Now().Before(deadline) {
			claimed, err := svc.ClaimSkillProbe(context.Background(), token)
			if err != nil {
				return
			}
			if claimed.Requested {
				_ = svc.ReportSkillProbe(context.Background(), token, SkillProbeReport{Skills: []RuntimeSkill{{
					Tool: "claude-code", Name: "deploy", Path: "/home/u/.claude/skills/deploy",
					Hash: "h2",
				}}})
				return
			}
			time.Sleep(100 * time.Millisecond)
		}
	}()
	skills, probedAt, err = svc.ProbeRuntimeSkills(ctx, workspaceID, machineID)
	if err != nil {
		t.Fatalf("stale probe: %v", err)
	}
	if len(skills) != 1 || skills[0].Name != "deploy" || skills[0].Tool != "claude-code" {
		t.Fatalf("过期缓存应换成新快照: %#v", skills)
	}
	if probedAt == nil || time.Since(*probedAt) > time.Minute {
		t.Fatalf("探测时间应是本次回报: %v", probedAt)
	}

	// 5) Revoked machines reject probes.
	if _, err := pool.Exec(ctx, `UPDATE machines SET revoked_at = now() WHERE id = $1`, machineID); err != nil {
		t.Fatalf("revoke: %v", err)
	}
	if err := svc.RequestSkillProbe(ctx, workspaceID, machineID); err == nil {
		t.Fatal("解绑机器不应接受探测请求")
	}
}
