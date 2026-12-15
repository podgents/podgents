package ops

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

func openOpsTestPool(t *testing.T, schema string) *pgxpool.Pool {
	t.Helper()
	dsn := pgtest.DSN(t, schema)
	ctx := context.Background()
	pool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	t.Cleanup(pool.Close)
	if _, err := store.New(pool).MigrateUp(ctx); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	return pool
}

func seedRunForOpsTest(t *testing.T, pool *pgxpool.Pool, wsID, agentID, userID, state string) (string, string) {
	t.Helper()
	ctx := context.Background()
	topicID := uuid.NewString()
	roundID := uuid.NewString()
	workItemID := uuid.NewString()
	runID := uuid.NewString()
	if _, err := pool.Exec(ctx, `
		INSERT INTO topics (id, workspace_id, title, visibility, mode, owner_kind, owner_id, creator_id, created_by)
		VALUES ($1, $2, 't', 'public', 'directed', 'user', $3, $3, $3)`, topicID, wsID, userID); err != nil {
		t.Fatalf("seed topic: %v", err)
	}
	if _, err := pool.Exec(ctx, `
		INSERT INTO topic_rounds (id, workspace_id, topic_id, state, mode)
		VALUES ($1, $2, $3, 'open', 'directed')`, roundID, wsID, topicID); err != nil {
		t.Fatalf("seed round: %v", err)
	}
	if _, err := pool.Exec(ctx, `
		INSERT INTO topic_work_items (id, workspace_id, topic_id, round_id, agent_id, source_event_key, input_watermark, origin_user_id)
		VALUES ($1, $2, $3, $4, $5, $6, 1, $7)`, workItemID, wsID, topicID, roundID, agentID, "ev-"+workItemID, userID); err != nil {
		t.Fatalf("seed work item: %v", err)
	}
	if _, err := pool.Exec(ctx, `
		INSERT INTO runs (id, workspace_id, topic_id, round_id, agent_id, work_item_id, correlation_id, trigger, input_watermark, origin_user_id, config_version, state)
		VALUES ($1, $2, $3, $4, $5, $6, $7, 'mention', 1, $8, 1, $9)`,
		runID, wsID, topicID, roundID, agentID, workItemID, "corr-"+runID, userID, state); err != nil {
		t.Fatalf("seed run: %v", err)
	}
	return topicID, runID
}

func TestObserverStateMachineReaperAndClosedImmutability(t *testing.T) {
	pool := openOpsTestPool(t, "podgents_ops_observer_it")
	ctx := context.Background()
	wsID := uuid.NewString()
	userID := uuid.NewString()
	agentID := uuid.NewString()
	appID := uuid.NewString()

	if _, err := pool.Exec(ctx, `INSERT INTO workspaces (id, name) VALUES ($1, 'ws')`, wsID); err != nil {
		t.Fatalf("seed ws: %v", err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO users (id, email, display_name) VALUES ($1, 'u@example.test', 'U')`, userID); err != nil {
		t.Fatalf("seed user: %v", err)
	}
	if _, err := pool.Exec(ctx, `
		INSERT INTO agents (id, workspace_id, name, visibility, tool, enabled, created_by)
		VALUES ($1, $2, 'sre-bot', 'public', 'pi', true, $3)`, agentID, wsID, userID); err != nil {
		t.Fatalf("seed agent: %v", err)
	}
	if _, err := pool.Exec(ctx, `
		INSERT INTO apps (id, workspace_id, name, owner_id, source, created_by)
		VALUES ($1, $2, 'orders', $3, 'git', $3)`, appID, wsID, userID); err != nil {
		t.Fatalf("seed app: %v", err)
	}

	topic1, run1 := seedRunForOpsTest(t, pool, wsID, agentID, userID, "running")
	topic2, run2 := seedRunForOpsTest(t, pool, wsID, agentID, userID, "succeeded")
	topic3, run3 := seedRunForOpsTest(t, pool, wsID, agentID, userID, "running")

	svc := New(pool, nil, nil, nil, nil)

	// Incident 1: approval rejected while run is still active must move to investigating (NOT acting),
	// then EventRunNoReply marks failed, and a subsequent EventRunSucceeded must not overwrite the closed state.
	inc1 := uuid.NewString()
	if _, err := pool.Exec(ctx, `
		INSERT INTO agent_ops_incidents (id, workspace_id, object_kind, object_id, agent_id, delegated_by, trigger_kind, topic_id, run_id, state, title, started_at, created_at, updated_at)
		VALUES ($1, $2, 'app', $3, $4, $5, 'alert', $6, $7, 'awaiting_approval', 'inc1', now(), now(), now())`,
		inc1, wsID, appID, agentID, userID, topic1, run1); err != nil {
		t.Fatalf("seed inc1: %v", err)
	}

	rejectedPayload, _ := json.Marshal(v1.OperationDecidedPayload{Decision: "rejected"})
	svc.HandleEvent(ctx, v1.EventEnvelope{
		Type:        v1.EventOperationDecided,
		WorkspaceID: wsID,
		Subject:     v1.Subject{RunID: run1, TopicID: topic1},
		Payload:     rejectedPayload,
	})
	var state string
	if err := pool.QueryRow(ctx, `SELECT state FROM agent_ops_incidents WHERE id = $1`, inc1).Scan(&state); err != nil {
		t.Fatal(err)
	}
	if state != IncidentInvestigating {
		t.Fatalf("state after rejection = %q, want %q", state, IncidentInvestigating)
	}

	svc.HandleEvent(ctx, v1.EventEnvelope{
		Type:        v1.EventRunNoReply,
		WorkspaceID: wsID,
		Subject:     v1.Subject{RunID: run1, TopicID: topic1},
	})
	if err := pool.QueryRow(ctx, `SELECT state FROM agent_ops_incidents WHERE id = $1`, inc1).Scan(&state); err != nil {
		t.Fatal(err)
	}
	if state != IncidentFailed {
		t.Fatalf("state after NoReply = %q, want %q", state, IncidentFailed)
	}

	// Subsequent EventRunSucceeded must NOT overwrite the closed incident.
	svc.HandleEvent(ctx, v1.EventEnvelope{
		Type:        v1.EventRunSucceeded,
		WorkspaceID: wsID,
		Subject:     v1.Subject{RunID: run1, TopicID: topic1},
	})
	if err := pool.QueryRow(ctx, `SELECT state FROM agent_ops_incidents WHERE id = $1`, inc1).Scan(&state); err != nil {
		t.Fatal(err)
	}
	if state != IncidentFailed {
		t.Fatalf("closed incident state mutated to %q", state)
	}

	// Incident 2: EventRunSucceeded with empty summary and 0 actions marks failed (not resolved).
	inc2 := uuid.NewString()
	if _, err := pool.Exec(ctx, `
		INSERT INTO agent_ops_incidents (id, workspace_id, object_kind, object_id, agent_id, delegated_by, trigger_kind, topic_id, run_id, state, title, started_at, created_at, updated_at)
		VALUES ($1, $2, 'app', $3, $4, $5, 'alert', $6, $7, 'investigating', 'inc2', now(), now(), now())`,
		inc2, wsID, appID, agentID, userID, topic2, run2); err != nil {
		t.Fatalf("seed inc2: %v", err)
	}
	svc.HandleEvent(ctx, v1.EventEnvelope{
		Type:        v1.EventRunSucceeded,
		WorkspaceID: wsID,
		Subject:     v1.Subject{RunID: run2, TopicID: topic2},
	})
	if err := pool.QueryRow(ctx, `SELECT state FROM agent_ops_incidents WHERE id = $1`, inc2).Scan(&state); err != nil {
		t.Fatal(err)
	}
	if state != IncidentFailed {
		t.Fatalf("empty EventRunSucceeded with 0 actions = %q, want %q", state, IncidentFailed)
	}

	// Incident 3: stale active incident past hard timeout (2h) is reaped as failed.
	inc3 := uuid.NewString()
	staleAt := time.Now().UTC().Add(-3 * time.Hour)
	if _, err := pool.Exec(ctx, `
		INSERT INTO agent_ops_incidents (id, workspace_id, object_kind, object_id, agent_id, delegated_by, trigger_kind, topic_id, run_id, state, title, started_at, created_at, updated_at)
		VALUES ($1, $2, 'app', $3, $4, $5, 'alert', $6, $7, 'investigating', 'inc3', $8, $8, $8)`,
		inc3, wsID, appID, agentID, userID, topic3, run3, staleAt); err != nil {
		t.Fatalf("seed inc3: %v", err)
	}
	reaped := svc.ReapTimedOutIncidents(ctx)
	if reaped != 1 {
		t.Fatalf("reaped = %d, want 1", reaped)
	}
	if err := pool.QueryRow(ctx, `SELECT state FROM agent_ops_incidents WHERE id = $1`, inc3).Scan(&state); err != nil {
		t.Fatal(err)
	}
	if state != IncidentFailed {
		t.Fatalf("reaped incident state = %q, want %q", state, IncidentFailed)
	}
}

func TestMultiHopInheritanceAndCooldownByRuleAndSeverity(t *testing.T) {
	pool := openOpsTestPool(t, "podgents_ops_inherit_it")
	ctx := context.Background()
	wsID := uuid.NewString()
	userID := uuid.NewString()
	envAgent := uuid.NewString()
	disabledClusterAgent := uuid.NewString()
	envID := uuid.NewString()
	clusterID := uuid.NewString()
	machineID := uuid.NewString()

	if _, err := pool.Exec(ctx, `INSERT INTO workspaces (id, name) VALUES ($1, 'ws')`, wsID); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO users (id, email, display_name) VALUES ($1, 'u@example.test', 'U')`, userID); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `
		INSERT INTO agents (id, workspace_id, name, visibility, tool, enabled, created_by)
		VALUES ($1, $2, 'env-bot', 'public', 'pi', true, $3)`, envAgent, wsID, userID); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `
		INSERT INTO agents (id, workspace_id, name, visibility, tool, enabled, created_by)
		VALUES ($1, $2, 'disabled-bot', 'public', 'pi', false, $3)`, disabledClusterAgent, wsID, userID); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO environments (id, workspace_id, name, created_by) VALUES ($1, $2, 'prod', $3)`, envID, wsID, userID); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO clusters (id, workspace_id, name, origin, created_by) VALUES ($1, $2, 'c1', 'adopted', $3)`, clusterID, wsID, userID); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `
		INSERT INTO environment_clusters (workspace_id, environment_id, cluster_id, namespace, state)
		VALUES ($1, $2, $3, 'default', 'active')`, wsID, envID, clusterID); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO machines (id, workspace_id, name, os, arch) VALUES ($1, $2, 'm1', 'linux', 'amd64')`, machineID, wsID); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `
		INSERT INTO cluster_nodes (id, workspace_id, cluster_id, machine_id, name, role, state)
		VALUES ($1, $2, $3, $4, 'node-1', 'worker', 'ready')`, uuid.NewString(), wsID, clusterID, machineID); err != nil {
		t.Fatal(err)
	}

	svc := New(pool, nil, nil, nil, nil)
	if _, err := svc.UpsertAssignment(ctx, wsID, userID, AssignmentInput{
		ObjectKind: ObjectEnvironment, ObjectID: envID, AgentID: envAgent,
	}, RequestMeta{}); err != nil {
		t.Fatalf("assign env: %v", err)
	}
	if _, err := svc.UpsertAssignment(ctx, wsID, userID, AssignmentInput{
		ObjectKind: ObjectCluster, ObjectID: clusterID, AgentID: disabledClusterAgent,
	}, RequestMeta{}); err != nil {
		t.Fatalf("assign cluster: %v", err)
	}

	// Machine -> cluster (disabled agent skipped) -> environment (active agent resolved).
	resolved, err := svc.ResolveResponsibleAgent(ctx, wsID, ObjectMachine, machineID)
	if err != nil {
		t.Fatalf("resolve machine: %v", err)
	}
	if resolved.Assignment == nil || !resolved.Inherited || resolved.Assignment.AgentID != envAgent || resolved.InheritedFromKind != ObjectEnvironment {
		t.Fatalf("unexpected multi-hop resolution: %+v", resolved)
	}

	// Cooldown separation: recent warning alert for ruleA must NOT suppress critical alert or ruleB.
	evWarn := uuid.NewString()
	ruleA := uuid.NewString()
	ruleB := uuid.NewString()
	if _, err := pool.Exec(ctx, `
		INSERT INTO alert_rules (id, workspace_id, name, scope_kind, severity, query_mode, promql_expr)
		VALUES ($1, $3, 'RuleA', 'machine', 'warning', 'promql', 'up == 0'),
		       ($2, $3, 'RuleB', 'machine', 'warning', 'promql', 'up == 0')`,
		ruleA, ruleB, wsID); err != nil {
		t.Fatalf("seed rules: %v", err)
	}
	if _, err := pool.Exec(ctx, `
		INSERT INTO alert_events (id, workspace_id, rule_id, fingerprint, rule_name, scope_kind, scope_id, severity, state, started_at, last_eval_at)
		VALUES ($1, $2, $3, 'fp-w', 'RuleA', 'machine', $4, 'warning', 'firing', now(), now())`,
		evWarn, wsID, ruleA, machineID); err != nil {
		t.Fatalf("seed alert event: %v", err)
	}
	if _, err := pool.Exec(ctx, `
		INSERT INTO agent_ops_incidents (id, workspace_id, object_kind, object_id, agent_id, delegated_by, trigger_kind, alert_event_id, state, title, started_at, created_at, updated_at)
		VALUES ($1, $2, 'machine', $3, $4, $5, 'alert', $6, 'resolved', 'warn inc', now(), now(), now())`,
		uuid.NewString(), wsID, machineID, envAgent, userID, evWarn); err != nil {
		t.Fatalf("seed recent incident: %v", err)
	}

	if !svc.isAlertInCooldown(ctx, wsID, ObjectMachine, machineID, 300, AlertSnapshot{RuleID: ruleA, RuleName: "RuleA", Severity: "warning"}) {
		t.Fatal("same rule + same severity must be in cooldown")
	}
	if svc.isAlertInCooldown(ctx, wsID, ObjectMachine, machineID, 300, AlertSnapshot{RuleID: ruleA, RuleName: "RuleA", Severity: "critical"}) {
		t.Fatal("higher severity alert must NOT be suppressed by lower severity cooldown")
	}
	if svc.isAlertInCooldown(ctx, wsID, ObjectMachine, machineID, 300, AlertSnapshot{RuleID: ruleB, RuleName: "RuleB", Severity: "warning"}) {
		t.Fatal("different alert rule must NOT be suppressed by ruleA cooldown")
	}
}
