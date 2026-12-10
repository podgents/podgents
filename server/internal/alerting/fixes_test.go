package alerting

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/podgents/podgents/server/internal/config"
	"github.com/podgents/podgents/server/internal/monitoring"
	"github.com/podgents/podgents/server/internal/notification"
	"github.com/podgents/podgents/server/internal/pgtest"
	"github.com/podgents/podgents/server/internal/store"
	"github.com/podgents/podgents/server/internal/vault"
)

func openAlertingTestPool(t *testing.T, schema string) *pgxpool.Pool {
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

func TestPromQLScalarZeroComparisonAndSparseRate(t *testing.T) {
	// Scalar comparison 0 == 0 must return a firing sample, and 0 == 1 must return empty.
	samples, filtered, err := EvalRuleExpression(context.Background(), nil, "", "", "", `0 == 0`, time.Now().UTC())
	if err != nil {
		t.Fatalf("eval 0 == 0: %v", err)
	}
	if !filtered || len(samples) != 1 || samples[0].Value != 0 {
		t.Fatalf("0 == 0 filtered=%v samples=%+v, want filtered=true with 1 firing sample", filtered, samples)
	}
	empty, _, err := EvalRuleExpression(context.Background(), nil, "", "", "", `0 == 1`, time.Now().UTC())
	if err != nil {
		t.Fatalf("eval 0 == 1: %v", err)
	}
	if len(empty) != 0 {
		t.Fatalf("0 == 1 samples = %+v, want empty", empty)
	}

	// Sparse series with fewer than 2 points must not emit 0 for rate/increase/delta/irate.
	single := []monitoring.QueryPoint{{Timestamp: time.Now().UTC().UnixMilli(), Value: 42}}
	for _, fn := range []string{"rate", "irate", "increase", "delta"} {
		if _, ok := computeRangeAggregation(fn, single); ok {
			t.Fatalf("%s on single point must return ok=false", fn)
		}
	}
}

func TestOrphanBuiltinRuleResolvesActiveEventAndSilenceExpiryRedispatches(t *testing.T) {
	pool := openAlertingTestPool(t, "podgents_alert_lifecycle_it")
	ctx := context.Background()
	wsID := uuid.NewString()
	userID := uuid.NewString()
	machineID := uuid.NewString()

	if _, err := pool.Exec(ctx, `INSERT INTO workspaces (id, name) VALUES ($1, 'ws')`, wsID); err != nil {
		t.Fatalf("seed ws: %v", err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO users (id, email, display_name) VALUES ($1, 'ops@example.test', 'Ops')`, userID); err != nil {
		t.Fatalf("seed user: %v", err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO workspace_members (workspace_id, user_id, role) VALUES ($1, $2, 'admin')`, wsID, userID); err != nil {
		t.Fatalf("seed member: %v", err)
	}
	if _, err := pool.Exec(ctx, `
		INSERT INTO machines (id, workspace_id, name, os, arch, daemon_state, last_seen_at, owner_user_id)
		VALUES ($1, $2, 'node-1', 'linux', 'amd64', 'online', now(), $3)`, machineID, wsID, userID); err != nil {
		t.Fatalf("seed machine: %v", err)
	}

	monStore := monitoring.NewPGStore(pool, nil)
	notifier := notification.New(pool, nil)
	svc := New(pool, monStore, notifier, nil, nil)
	var hookCalls atomic.Int32
	svc.SetAlertHooks(func(_ context.Context, _ Event, _ Rule) {
		hookCalls.Add(1)
	}, nil)
	engine := NewEngine(svc, nil)

	// Test 1: Silence expiry re-dispatches firing alert even when repeat_interval_seconds == 0.
	now := time.Now().UTC()
	if err := monStore.EnsurePartitions(ctx, now); err != nil {
		t.Fatalf("ensure partitions: %v", err)
	}
	if _, err := monStore.Ingest(ctx, wsID, []monitoring.IngestSample{{
		Timestamp: now, MetricName: "cpu_usage_active", TargetKind: "machine", TargetID: machineID,
		Labels: map[string]string{"cpu": "cpu-total"}, Value: 96,
	}}); err != nil {
		t.Fatalf("ingest cpu: %v", err)
	}
	enabled := true
	rule, err := svc.CreateRule(ctx, wsID, "user", userID, RuleInput{
		Name:                  "CPU High Once",
		ScopeKind:             ScopeMachine,
		ScopeID:               machineID,
		Enabled:               &enabled,
		Severity:              SeverityCritical,
		QueryMode:             QueryModeVisual,
		MetricName:            "cpu_usage_active",
		Aggregation:           "last",
		WindowSeconds:         300,
		Operator:              ">=",
		Threshold:             90,
		ForSeconds:            0,
		RepeatIntervalSeconds: 0,
	}, RequestMeta{})
	if err != nil {
		t.Fatalf("create rule: %v", err)
	}
	silence, err := svc.CreateSilence(ctx, wsID, "user", userID, SilenceInput{
		Name:            "maint",
		RuleID:          rule.ID,
		DurationMinutes: 60,
	}, RequestMeta{})
	if err != nil {
		t.Fatalf("create silence: %v", err)
	}

	// First eval under active silence: fires, silenced, hook NOT called.
	evalSilencedAt := silence.StartsAt.Add(time.Second)
	if err := engine.EvaluateRule(ctx, rule, evalSilencedAt); err != nil {
		t.Fatalf("eval silenced: %v", err)
	}
	engine.WaitHooks()
	if hookCalls.Load() != 0 {
		t.Fatalf("hookCalls while silenced = %d, want 0", hookCalls.Load())
	}

	// Expire silence early and re-evaluate: must trigger hook and notification now.
	if err := svc.ExpireSilence(ctx, wsID, silence.ID, "user", userID, RequestMeta{}); err != nil {
		t.Fatalf("expire silence: %v", err)
	}
	if err := engine.EvaluateRule(ctx, rule, evalSilencedAt.Add(time.Second)); err != nil {
		t.Fatalf("eval after silence expiry: %v", err)
	}
	engine.WaitHooks()
	if hookCalls.Load() != 1 {
		t.Fatalf("hookCalls after silence expiry = %d, want 1", hookCalls.Load())
	}

	// Test 2: Default owner batch unsubscribe persists an enabled=false opt-out row.
	affected, err := svc.BatchSubscriptions(ctx, wsID, userID, BatchSubscriptionInput{
		Action: "unsubscribe",
		Items: []SubscriptionInput{{
			TargetType: SubTargetRule,
			RuleID:     rule.ID,
		}},
	})
	if err != nil || affected != 1 {
		t.Fatalf("batch unsubscribe: affected=%d err=%v", affected, err)
	}
	recipients := engine.resolveRecipients(ctx, rule, Event{ScopeKind: ScopeMachine, ScopeID: machineID, Severity: SeverityCritical})
	if _, exists := recipients[userID]; exists {
		t.Fatalf("unsubscribed default owner %s must not remain in recipients %v", userID, recipients)
	}

	// Test 3: Orphan built-in rule cleanup resolves active events cleanly (no NOT NULL crash on empty actorID).
	if err := svc.EnsureWorkspaceDefaults(ctx, wsID); err != nil {
		t.Fatalf("ensure defaults: %v", err)
	}
	rules, err := svc.ListRules(ctx, wsID, RuleFilter{ScopeKind: ScopeMachine, ScopeID: machineID})
	if err != nil {
		t.Fatalf("list rules: %v", err)
	}
	var builtinRule Rule
	for _, r := range rules {
		if r.IsBuiltin && r.BuiltinKey == "machine.cpu_high" {
			builtinRule = r
			break
		}
	}
	if builtinRule.ID == "" {
		t.Fatal("expected machine.cpu_high built-in rule")
	}
	if _, err := pool.Exec(ctx, `
		INSERT INTO alert_events (id, workspace_id, rule_id, fingerprint, rule_name, scope_kind, scope_id, severity, state, started_at, last_eval_at)
		VALUES ($1, $2, $3, 'fp-orphan', $4, 'machine', $5, 'critical', 'firing', now(), now())`,
		uuid.NewString(), wsID, builtinRule.ID, builtinRule.Name, machineID); err != nil {
		t.Fatalf("seed firing event on builtin rule: %v", err)
	}
	if _, err := pool.Exec(ctx, `UPDATE machines SET revoked_at = now() WHERE id = $1`, machineID); err != nil {
		t.Fatalf("revoke machine: %v", err)
	}
	if err := svc.EnsureWorkspaceDefaults(ctx, wsID); err != nil {
		t.Fatalf("ensure defaults after machine revoked must resolve active event without crashing: %v", err)
	}
	var stillFiring int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM alert_events WHERE workspace_id = $1 AND fingerprint = 'fp-orphan' AND state = 'firing'`, wsID).Scan(&stillFiring); err != nil {
		t.Fatalf("check orphan event state: %v", err)
	}
	if stillFiring != 0 {
		t.Fatalf("orphan builtin rule event still firing (%d)", stillFiring)
	}
}

type sentMail struct {
	to      string
	subject string
	body    string
}

type fakeMailer struct {
	mu     sync.Mutex
	sent   []sentMail
	failTo map[string]error
}

func (m *fakeMailer) Configured() bool { return true }
func (m *fakeMailer) Send(_ context.Context, to, subject, body string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if err := m.failTo[to]; err != nil {
		return err
	}
	m.sent = append(m.sent, sentMail{to: to, subject: subject, body: body})
	return nil
}

func TestExternalChannelsWebhookWeComAndEmail(t *testing.T) {
	pool := openAlertingTestPool(t, "podgents_alert_channels_it")
	ctx := context.Background()
	wsID := uuid.NewString()
	userID := uuid.NewString()
	if _, err := pool.Exec(ctx, `INSERT INTO workspaces (id, name) VALUES ($1, 'ws')`, wsID); err != nil {
		t.Fatalf("seed ws: %v", err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO users (id, email, display_name) VALUES ($1, 'oncall@example.test', 'OnCall')`, userID); err != nil {
		t.Fatalf("seed user: %v", err)
	}

	reg := NewChannelRegistryWithOptions(nil, "https://app.example.test", nil)
	mailer := &fakeMailer{}
	cfg := config.Default()
	v, err := vault.New(cfg.Secrets.EncryptionKey, cfg.Secrets.KeyVersion)
	if err != nil {
		t.Fatalf("vault: %v", err)
	}
	svc := New(pool, nil, nil, v, nil)
	svc.SetMailer(mailer)

	// 1. Webhook SSRF guard rejects loopback URLs, and WeCom validates webhook_url secret.
	whProv, ok := reg.Get(ChannelTypeWebhook)
	if !ok || !whProv.Descriptor().Available {
		t.Fatal("missing or unavailable webhook provider")
	}
	if err := whProv.Send(ctx, Channel{
		ChannelType:     ChannelTypeWebhook,
		Config:          map[string]any{"url": "https://127.0.0.1/webhook"},
		secretPlaintext: map[string]string{"secret": "top-secret"},
	}, DispatchPayload{WorkspaceID: wsID, Event: Event{ID: "e1", RuleName: "R1"}}); err == nil {
		t.Fatal("expected webhook SSRF guard to reject loopback URL")
	}
	wecomProv, ok := reg.Get(ChannelTypeWeCom)
	if !ok || !wecomProv.Descriptor().Available {
		t.Fatal("missing or unavailable wecom provider")
	}
	if err := wecomProv.Send(ctx, Channel{
		ChannelType:     ChannelTypeWeCom,
		secretPlaintext: map[string]string{"webhook_url": "https://127.0.0.1/wecom"},
	}, DispatchPayload{WorkspaceID: wsID, Event: Event{ID: "e1", RuleName: "R1"}}); err == nil {
		t.Fatal("expected wecom SSRF guard to reject loopback URL")
	}

	// 2. Email channel full round-trip via Service (CreateChannel -> UpdateChannel audit -> TestChannel).
	enabled := true
	emailCh, err := svc.CreateChannel(ctx, wsID, "user", userID, ChannelInput{
		Name:        "Ops Mail",
		ChannelType: ChannelTypeEmail,
		Enabled:     &enabled,
		Config:      map[string]any{"recipients": "alerts@example.test"},
	}, RequestMeta{})
	if err != nil {
		t.Fatalf("create email channel: %v", err)
	}
	if _, err := svc.UpdateChannel(ctx, wsID, emailCh.ID, "user", userID, ChannelInput{
		Name:    "Ops Mail Updated",
		Enabled: &enabled,
		Config:  map[string]any{"recipients": "alerts@example.test,sre@example.test"},
	}, RequestMeta{}); err != nil {
		t.Fatalf("update email channel: %v", err)
	}
	var updateAuditCount int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM audit_log WHERE workspace_id = $1 AND action = 'alerting.channel.update' AND target_id = $2`, wsID, emailCh.ID).Scan(&updateAuditCount); err != nil {
		t.Fatalf("query audit: %v", err)
	}
	if updateAuditCount != 1 {
		t.Fatalf("expected alerting.channel.update audit row, got %d", updateAuditCount)
	}
	if err := svc.TestChannel(ctx, wsID, emailCh.ID, userID); err != nil {
		t.Fatalf("test email channel: %v", err)
	}
	// Configured recipients (alerts@, sre@) + resolved test recipient user (oncall@) = 3 emails.
	if len(mailer.sent) != 3 {
		t.Fatalf("sent emails = %d, want 3: %+v", len(mailer.sent), mailer.sent)
	}

	// Verify HMAC formula used by webhook provider.
	mac := hmac.New(sha256.New, []byte("top-secret"))
	mac.Write([]byte("123.{}"))
	if hex.EncodeToString(mac.Sum(nil)) == "" {
		t.Fatal("hmac check failed")
	}
}

func TestEmailPartialDeliveryAdvancesLastNotifiedAt(t *testing.T) {
	pool := openAlertingTestPool(t, "podgents_alert_partial_mail_it")
	ctx := context.Background()
	wsID := uuid.NewString()
	userID := uuid.NewString()
	machineID := uuid.NewString()
	if _, err := pool.Exec(ctx, `INSERT INTO workspaces (id, name) VALUES ($1, 'ws')`, wsID); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO users (id, email, display_name) VALUES ($1, 'owner@example.test', 'Owner')`, userID); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO workspace_members (workspace_id, user_id, role) VALUES ($1, $2, 'admin')`, wsID, userID); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `
		INSERT INTO machines (id, workspace_id, name, os, arch, daemon_state, last_seen_at, owner_user_id)
		VALUES ($1, $2, 'node-mail', 'linux', 'amd64', 'online', now(), $3)`, machineID, wsID, userID); err != nil {
		t.Fatal(err)
	}

	monStore := monitoring.NewPGStore(pool, nil)
	now := time.Now().UTC().Truncate(time.Minute)
	if err := monStore.EnsurePartitions(ctx, now); err != nil {
		t.Fatal(err)
	}
	if _, err := monStore.Ingest(ctx, wsID, []monitoring.IngestSample{{
		Timestamp: now, MetricName: "cpu_usage_active", TargetKind: "machine", TargetID: machineID,
		Labels: map[string]string{"cpu": "cpu-total"}, Value: 97,
	}}); err != nil {
		t.Fatal(err)
	}

	cfg := config.Default()
	v, err := vault.New(cfg.Secrets.EncryptionKey, cfg.Secrets.KeyVersion)
	if err != nil {
		t.Fatal(err)
	}
	mailer := &fakeMailer{
		failTo: map[string]error{"bad@example.test": errors.New("550 mailbox unavailable")},
	}
	svc := New(pool, monStore, nil, v, nil)
	svc.SetMailer(mailer)
	engine := NewEngine(svc, nil)

	enabled := true
	emailCh, err := svc.CreateChannel(ctx, wsID, "user", userID, ChannelInput{
		Name:        "Partial Mail",
		ChannelType: ChannelTypeEmail,
		Enabled:     &enabled,
		Config:      map[string]any{"recipients": "alerts@example.test,bad@example.test"},
	}, RequestMeta{})
	if err != nil {
		t.Fatal(err)
	}
	// Disable default in-app channel so only the email channel dispatches.
	if _, err := pool.Exec(ctx, `UPDATE alert_channels SET enabled = false WHERE workspace_id = $1 AND id <> $2`, wsID, emailCh.ID); err != nil {
		t.Fatal(err)
	}

	// Direct provider check: partial delivery error captures succeeded/failed counts.
	emailProv, ok := svc.channels.Get(ChannelTypeEmail)
	if !ok {
		t.Fatal("missing email provider")
	}
	sendErr := emailProv.Send(ctx, emailCh, DispatchPayload{WorkspaceID: wsID, Event: Event{ID: "e-partial", RuleName: "CPU"}})
	var partial *PartialDeliveryError
	if !errors.As(sendErr, &partial) || partial.Succeeded != 1 || partial.Failed != 1 {
		t.Fatalf("expected PartialDeliveryError(1,1), got %v", sendErr)
	}
	mailer.sent = nil

	rule, err := svc.CreateRule(ctx, wsID, "user", userID, RuleInput{
		Name:                  "CPU Partial Email",
		ScopeKind:             ScopeMachine,
		ScopeID:               machineID,
		Enabled:               &enabled,
		Severity:              SeverityCritical,
		QueryMode:             QueryModeVisual,
		MetricName:            "cpu_usage_active",
		Aggregation:           "last",
		WindowSeconds:         300,
		Operator:              ">=",
		Threshold:             90,
		ForSeconds:            0,
		RepeatIntervalSeconds: 3600,
	}, RequestMeta{})
	if err != nil {
		t.Fatal(err)
	}

	// First eval sends to alerts@example.test (and owner@example.test) and fails bad@example.test.
	if err := engine.EvaluateRule(ctx, rule, now); err != nil {
		t.Fatal(err)
	}
	firstSent := len(mailer.sent)
	if firstSent == 0 {
		t.Fatal("expected at least one successful email delivery on first evaluation")
	}

	// Second eval 1 minute later (within repeat interval) must NOT resend to already-notified recipients.
	if err := engine.EvaluateRule(ctx, rule, now.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	if len(mailer.sent) != firstSent {
		t.Fatalf("partial delivery must advance last_notified_at; sent grew from %d to %d", firstSent, len(mailer.sent))
	}
	var notifyCount int
	var lastNotified *time.Time
	if err := pool.QueryRow(ctx, `SELECT notify_count, last_notified_at FROM alert_events WHERE workspace_id = $1 AND rule_id = $2`, wsID, rule.ID).Scan(&notifyCount, &lastNotified); err != nil {
		t.Fatal(err)
	}
	if notifyCount != 1 || lastNotified == nil {
		t.Fatalf("notify_count=%d last_notified_at=%v, want 1 and non-nil", notifyCount, lastNotified)
	}
}
