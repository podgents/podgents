package modelquota_test

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/podgents/podgents/server/internal/config"
	"github.com/podgents/podgents/server/internal/identity"
	"github.com/podgents/podgents/server/internal/modelquota"
	"github.com/podgents/podgents/server/internal/pgtest"
	"github.com/podgents/podgents/server/internal/store"
)

// TestQuotaPolicyUsageAndCheck covers the storage and measurement path end to end: a policy with
// an override, usage limited to the rolling window, and the claim-time decision for both modes.
func TestQuotaPolicyUsageAndCheck(t *testing.T) {
	url := pgtest.DSN(t, "modelquota")
	ctx, cancel := context.WithTimeout(context.Background(), 120*time.Second)
	defer cancel()

	db, err := store.Open(ctx, config.Database{URL: url, MaxConns: 2, ConnectTimeout: 10 * time.Second})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.MigrateUp(ctx); err != nil {
		db.Close()
		t.Fatalf("migrate isolated database: %v", err)
	}
	db.Close()

	pool, err := pgxpool.New(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()

	now := time.Date(2026, 11, 17, 10, 0, 0, 0, time.UTC)
	schema := seedQuotaFixture(t, ctx, pool, now)

	service := modelquota.New(pool)
	service.SetNow(func() time.Time { return now })

	saved, err := service.Save(ctx, schema.workspaceID, schema.ownerID, modelquota.Write{
		Enabled: true, Mode: modelquota.ModePerMember, Period: modelquota.PeriodMonth, TokenLimit: 1000,
		Overrides: []modelquota.Override{{UserID: schema.secondUserID, TokenLimit: 400}},
	}, testMeta())
	if err != nil {
		t.Fatalf("save policy: %v", err)
	}
	if !saved.Enabled || saved.TokenLimit != 1000 || len(saved.Overrides) != 1 {
		t.Fatalf("saved policy = %+v", saved)
	}
	cleaned, err := service.Save(ctx, schema.workspaceID, schema.ownerID, modelquota.Write{
		Enabled: true, Mode: modelquota.ModePerMember, Period: modelquota.PeriodMonth, TokenLimit: 1000,
		Overrides: []modelquota.Override{
			{UserID: schema.secondUserID, TokenLimit: 400},
			{UserID: uuid.NewString(), TokenLimit: 10},
		},
	}, testMeta())
	if err != nil {
		t.Fatalf("save with a former member override: %v", err)
	}
	if len(cleaned.Overrides) != 1 || cleaned.Overrides[0].UserID != schema.secondUserID {
		t.Fatalf("a limit for a non-member must be dropped, not block the save: %+v", cleaned.Overrides)
	}

	view, err := service.Usage(ctx, schema.workspaceID)
	if err != nil {
		t.Fatalf("usage: %v", err)
	}
	if view.Totals.TotalTokens != 1650 || view.Totals.Attempts != 3 || view.Totals.UsageSamples != 3 {
		t.Fatalf("totals = %+v", view.Totals)
	}
	if len(view.Members) != 2 {
		t.Fatalf("members = %+v", view.Members)
	}
	if view.Members[0].UserID != schema.ownerID || view.Members[0].TotalTokens != 1000 {
		t.Errorf("largest member = %+v", view.Members[0])
	}
	if view.Members[1].TokenLimit != 400 || !view.Members[1].Override {
		t.Errorf("override row = %+v", view.Members[1])
	}
	if len(view.Models) != 2 || view.Models[0].Model != "glm-5.3" || view.Models[0].TotalTokens != 1000 ||
		view.Models[1].TotalTokens != 650 {
		t.Errorf("models = %+v", view.Models)
	}

	blocked, err := service.Check(ctx, pool, schema.workspaceID, schema.ownerID, now)
	if err != nil {
		t.Fatalf("check owner: %v", err)
	}
	if !blocked.Blocked || blocked.Used != 1000 || blocked.Limit != 1000 {
		t.Errorf("owner decision = %+v", blocked)
	}
	second, err := service.Check(ctx, pool, schema.workspaceID, schema.secondUserID, now)
	if err != nil {
		t.Fatalf("check second member: %v", err)
	}
	if !second.Blocked || second.Limit != 400 {
		t.Errorf("second decision = %+v", second)
	}

	if _, err := service.Save(ctx, schema.workspaceID, schema.ownerID, modelquota.Write{
		Enabled: true, Mode: modelquota.ModeShared, Period: modelquota.PeriodMonth, TokenLimit: 2000,
	}, testMeta()); err != nil {
		t.Fatalf("save shared policy: %v", err)
	}
	shared, err := service.Check(ctx, pool, schema.workspaceID, schema.ownerID, now)
	if err != nil {
		t.Fatalf("check shared: %v", err)
	}
	if shared.Blocked || shared.Limit != 2000 || shared.Used != 1650 {
		t.Errorf("shared decision = %+v", shared)
	}

	// Disabled means measurement only: even with a zero budget, nothing is blocked.
	if _, err := service.Save(ctx, schema.workspaceID, schema.ownerID, modelquota.Write{
		Enabled: false, Mode: modelquota.ModeShared, Period: modelquota.PeriodMonth, TokenLimit: 1,
	}, testMeta()); err != nil {
		t.Fatalf("disable policy: %v", err)
	}
	off, err := service.Check(ctx, pool, schema.workspaceID, schema.ownerID, now)
	if err != nil {
		t.Fatalf("check disabled: %v", err)
	}
	if off.Blocked {
		t.Errorf("disabled policy must not block: %+v", off)
	}
}

// seedQuotaFixture creates one workspace and two members with attempts on the official host, the
// desktop runtime's bundled Pi, a tool the user installed on that same device, a user-connected
// machine and one attempt older than the window. Only attempts that ran through the workspace model
// service may count.
func seedQuotaFixture(t *testing.T, ctx context.Context, pool *pgxpool.Pool, now time.Time) quotaFixture {
	t.Helper()
	f := quotaFixture{
		workspaceID: uuid.NewString(), ownerID: uuid.NewString(), secondUserID: uuid.NewString(),
		machineID: uuid.NewString(), desktopMachineID: uuid.NewString(), userMachineID: uuid.NewString(),
		agentID: uuid.NewString(), localAgentID: uuid.NewString(), machineAgentID: uuid.NewString(),
		desktopToolAgentID: uuid.NewString(),
		topicID:            uuid.NewString(),
	}
	exec := func(query string, args ...any) {
		t.Helper()
		if _, err := pool.Exec(ctx, query, args...); err != nil {
			t.Fatalf("seed: %v", err)
		}
	}
	exec(`INSERT INTO workspaces (id, name) VALUES ($1, 'quota-test')`, f.workspaceID)
	exec(`INSERT INTO users (id, email, display_name) VALUES
		($1, 'owner@quota.test', 'Owner'), ($2, 'second@quota.test', 'Second'),
		($3, 'gone@quota.test', 'Gone')`, f.ownerID, f.secondUserID, uuid.NewString())
	exec(`INSERT INTO workspace_members (workspace_id, user_id, role) VALUES ($1, $2, 'superadmin'), ($1, $3, 'member')`,
		f.workspaceID, f.ownerID, f.secondUserID)
	exec(`INSERT INTO machines (id, workspace_id, name, os, arch, kind, owner_user_id) VALUES
		($1, $2, 'official', 'linux', 'amd64', 'official', NULL),
		($3, $2, 'desktop', 'darwin', 'arm64', 'desktop', $4),
		($5, $2, 'user', 'linux', 'amd64', 'user', NULL)`,
		f.machineID, f.workspaceID, f.desktopMachineID, f.ownerID, f.userMachineID)
	exec(`INSERT INTO agents (id, workspace_id, name, visibility, machine_id, tool, created_by, runtime_kind) VALUES
		($1, $2, 'Forge', 'public', $3, 'pi', $4, 'official'),
		($5, $2, 'Local Forge', 'private', $6, 'pi', $4, 'local'),
		($7, $2, 'Own tool', 'public', $8, 'pi', $4, 'machine'),
		($9, $2, 'Desktop own tool', 'public', $6, 'claude-code', $4, 'machine')`,
		f.agentID, f.workspaceID, f.machineID, f.ownerID,
		f.localAgentID, f.desktopMachineID, f.machineAgentID, f.userMachineID, f.desktopToolAgentID)
	exec(`INSERT INTO topics (id, workspace_id, title, visibility, mode, owner_kind, owner_id, created_by,
		creator_kind, creator_id, started_at, started_by) VALUES
		($1, $2, 'Quota topic', 'public', 'free', 'user', $3, $3, 'user', $3, now(), $3)`, f.topicID, f.workspaceID, f.ownerID)

	for index, item := range []struct {
		userID       string
		machineID    string
		agentID      string
		model        string
		input        int
		output       int
		modelService bool
		createdAt    time.Time
	}{
		{f.ownerID, f.machineID, f.agentID, "glm-5.3", 700, 300, true, now.Add(-time.Hour)},
		{f.secondUserID, f.machineID, f.agentID, "claude-sonnet-4-5", 300, 200, true, now.Add(-2 * time.Hour)},
		{f.ownerID, f.machineID, f.agentID, "glm-5.3", 999_999, 1, true, now.Add(-40 * 24 * time.Hour)},
		// The Pi that ships with the desktop app bills the workspace model service, so it counts too.
		{f.secondUserID, f.desktopMachineID, f.localAgentID, "claude-sonnet-4-5", 100, 50, true, now.Add(-30 * time.Minute)},
		// A tool the user installed on that same device keeps its own account: no workspace usage.
		{f.secondUserID, f.desktopMachineID, f.desktopToolAgentID, "claude-sonnet-4-5", 4000, 2000, false, now.Add(-30 * time.Minute)},
		// A user-connected machine runs its own tool and model: its tokens are not workspace usage.
		{f.ownerID, f.userMachineID, f.machineAgentID, "gpt-4o", 5000, 1000, false, now.Add(-30 * time.Minute)},
	} {
		roundID := uuid.NewString()
		workID := uuid.NewString()
		runID := uuid.NewString()
		exec(`INSERT INTO topic_rounds (id, workspace_id, topic_id, state, mode, opened_by, ended_at) VALUES
			($1, $2, $3, 'ended', 'free', $4, $5)`, roundID, f.workspaceID, f.topicID, f.ownerID, now)
		exec(`INSERT INTO topic_work_items (id, workspace_id, topic_id, round_id, agent_id, source_event_key,
			input_watermark, origin_user_id, state, outcome) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,'completed','replied')`,
			workID, f.workspaceID, f.topicID, roundID, item.agentID, "message:"+uuid.NewString(), index+1, item.userID)
		exec(`INSERT INTO runs (id, workspace_id, topic_id, round_id, agent_id, machine_id, work_item_id,
			correlation_id, trigger, input_watermark, origin_user_id, config_version, state) VALUES
			($1,$2,$3,$4,$5,$6,$7,$8,'direct',$9,$10,1,'succeeded')`,
			runID, f.workspaceID, f.topicID, roundID, item.agentID, item.machineID, workID,
			uuid.NewString(), index+1, item.userID)
		exec(`INSERT INTO run_attempts (id, workspace_id, run_id, attempt_no, state, daemon_instance, machine_id,
			tool, model, config_version, model_service, usage, created_at, started_at, finished_at) VALUES
			($1,$2,$3,1,'succeeded','test',  $4, 'pi', $5, 1, $9,
			 jsonb_build_object('input_tokens',$6::bigint,'output_tokens',$7::bigint,'completeness','complete'), $8, $8, $8)`,
			uuid.NewString(), f.workspaceID, runID, item.machineID, item.model, item.input, item.output,
			item.createdAt, item.modelService)
	}
	return f
}

type quotaFixture struct {
	workspaceID, ownerID, secondUserID             string
	machineID, desktopMachineID, userMachineID     string
	agentID, localAgentID, machineAgentID, topicID string
	desktopToolAgentID                             string
}

func testMeta() identity.RequestMeta {
	return identity.RequestMeta{RequestID: "req-test", TraceID: "trace-test"}
}
