package httpapi_test

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/server/internal/agent"
	"github.com/podgents/podgents/server/internal/bot"
	"github.com/podgents/podgents/server/internal/events"
	"github.com/podgents/podgents/server/internal/machine"
	"github.com/podgents/podgents/server/internal/run"
	"github.com/podgents/podgents/server/internal/skill"
	"github.com/podgents/podgents/server/internal/store"
	"github.com/podgents/podgents/server/internal/topic"
)

func TestClaimRetryAndLateResultSingleConnection(t *testing.T) {
	env := newT05EnvWithSchema(t, "run_single_connection")
	token, user := env.registerUser("claim@example.dev", "Claim")
	ws := env.createWorkspace(token, "Claim")
	mid, _ := env.enrollMachine(token, ws, 2)
	aid := env.createRunAgent(token, ws, mid, "Worker")
	env.createMentionTopic(token, ws, aid, "Pool test", "Start")

	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	cfg := env.pool.Config()
	cfg.MaxConns = 1
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	pub := &events.Publisher{Journal: store.New(pool), Hub: events.NewHub()}
	agents := agent.New(pool, nil, skill.New(pool), pub, agent.Options{})
	topics := topic.New(pool, agents, pub, topic.Options{})
	runs := run.New(pool, topics, agents, pub, run.Options{RetryBackoffBase: time.Nanosecond})
	runs.SetBotMemoryRecaller(testBotMemoryRecaller{bots: bot.New(pool, agents, topics, pub, nil, bot.Options{})})
	if _, err := pool.Exec(ctx, `INSERT INTO agent_bots (workspace_id, agent_id, enabled, delegated_by)
		VALUES ($1,$2,true,$3)`, ws, aid, user); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO agent_bot_memory_entries (workspace_id, agent_id, kind, summary, content, pinned)
		VALUES ($1,$2,'semantic','Pool test','remember-this-cue',true)`, ws, aid); err != nil {
		t.Fatal(err)
	}
	m := machine.Credential{WorkspaceID: ws, MachineID: mid}
	claim := func() *v1.RunLease {
		t.Helper()
		res, err := runs.Claim(ctx, m, v1.RunClaimRequest{DaemonInstance: "worker"})
		if err != nil || res.Lease == nil {
			t.Fatalf("claim: reason = %s, err = %v (ctx: %v)", res.Reason, err, ctx.Err())
		}
		return res.Lease
	}
	first := claim()
	if !strings.Contains(first.DynamicContext, "remember-this-cue") {
		t.Fatal("missing bot memory in lease")
	}
	_, err = runs.ReportResult(ctx, m, first.RunID, v1.RunResultRequest{
		AttemptID: first.AttemptID, DaemonInstance: "worker", State: "failed",
		Failure: &v1.RunFailure{Stage: "tool", Retryable: true},
	}, run.RequestMeta{})
	if err != nil {
		t.Fatal(err)
	}
	second := claim()
	if !strings.Contains(first.DynamicContext, "--title") || strings.Contains(second.DynamicContext, "--title") {
		t.Fatal("only the initial attempt should name the topic")
	}
	if first.RunID != second.RunID || first.AttemptID == second.AttemptID {
		t.Fatal("expected a fresh attempt on the same run")
	}
	req := v1.RunResultRequest{AttemptID: first.AttemptID, DaemonInstance: "worker", State: "succeeded", Outcome: "replied",
		Reply: &v1.RunReply{BodyFormat: "markdown", Body: "Done", Mentions: []string{aid}}}
	_, err = runs.ReportResult(ctx, m, first.RunID, req, run.RequestMeta{})
	var apiErr v1.APIError
	if !errors.As(err, &apiErr) || apiErr.Code != v1.ErrAttemptSuperseded {
		t.Fatalf("late report: %v", err)
	}
	var reports int
	var current string
	if err := pool.QueryRow(ctx, `SELECT a.late_reports, r.current_attempt_id::text FROM run_attempts a
		JOIN runs r ON r.id = a.run_id WHERE a.id = $1 AND a.state = 'failed'`, first.AttemptID).Scan(&reports, &current); err != nil {
		t.Fatal(err)
	}
	if reports != 1 || current != second.AttemptID {
		t.Fatalf("reports = %d, current = %s", reports, current)
	}
	req.AttemptID = second.AttemptID
	if res, err := runs.ReportResult(ctx, m, second.RunID, req, run.RequestMeta{}); err != nil || res.ResultMessageID == "" {
		t.Fatalf("current result: %+v, err = %v (ctx: %v)", res, err, ctx.Err())
	}
}
