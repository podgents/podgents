package httpapi_test

import (
	"bytes"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/server/internal/agent"
	"github.com/podgents/podgents/server/internal/alerting"
	"github.com/podgents/podgents/server/internal/auth"
	"github.com/podgents/podgents/server/internal/config"
	"github.com/podgents/podgents/server/internal/events"
	"github.com/podgents/podgents/server/internal/file"
	"github.com/podgents/podgents/server/internal/httpapi"
	"github.com/podgents/podgents/server/internal/idempotency"
	"github.com/podgents/podgents/server/internal/identity"
	"github.com/podgents/podgents/server/internal/integration"
	"github.com/podgents/podgents/server/internal/machine"
	"github.com/podgents/podgents/server/internal/monitoring"
	"github.com/podgents/podgents/server/internal/notification"
	"github.com/podgents/podgents/server/internal/pgtest"
	"github.com/podgents/podgents/server/internal/run"
	"github.com/podgents/podgents/server/internal/skill"
	"github.com/podgents/podgents/server/internal/store"
	"github.com/podgents/podgents/server/internal/team"
	"github.com/podgents/podgents/server/internal/topic"
	"github.com/podgents/podgents/server/internal/vault"
)

type fakeFeishuRecord struct {
	Method string
	Path   string
	Query  string
	Body   map[string]any
}

type fakeFeishuServer struct {
	server *httptest.Server
	client *http.Client

	mu          sync.Mutex
	records     []fakeFeishuRecord
	qrPollHit   int
	reactionSeq int
}

type fakeFeishuRoundTripper struct {
	target *httptest.Server
}

func (rt fakeFeishuRoundTripper) RoundTrip(r *http.Request) (*http.Response, error) {
	clone := r.Clone(r.Context())
	clone.URL.Scheme = "http"
	clone.URL.Host = strings.TrimPrefix(rt.target.URL, "http://")
	return rt.target.Client().Transport.RoundTrip(clone)
}

func newFakeFeishuServer(t *testing.T) *fakeFeishuServer {
	t.Helper()
	f := &fakeFeishuServer{}
	f.server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		var body map[string]any
		_ = json.Unmarshal(raw, &body)

		f.mu.Lock()
		f.records = append(f.records, fakeFeishuRecord{
			Method: r.Method,
			Path:   r.URL.Path,
			Query:  r.URL.RawQuery,
			Body:   body,
		})
		f.mu.Unlock()

		w.Header().Set("Content-Type", "application/json")
		switch {
		case strings.HasSuffix(r.URL.Path, "/oauth/v1/app/registration"):
			_ = r.ParseForm()
			// Since body was already read into raw, parse from raw.
			vals := parseFormValues(string(raw))
			switch vals["action"] {
			case "init":
				_, _ = w.Write([]byte(`{"ok":true}`))
			case "begin":
				_, _ = w.Write([]byte(`{"device_code":"dev_code_1","user_code":"ABCD-1234","verification_uri":"https://accounts.feishu.cn/verify","verification_uri_complete":"https://accounts.feishu.cn/verify?code=dev_code_1","expires_in":300,"interval":2}`))
			case "poll":
				f.mu.Lock()
				f.qrPollHit++
				hit := f.qrPollHit
				f.mu.Unlock()
				if hit == 1 {
					_, _ = w.Write([]byte(`{"error":"authorization_pending"}`))
					return
				}
				_, _ = w.Write([]byte(`{"client_id":"cli_qr_app_1","client_secret":"sec_qr_app_1","user_info":{"open_id":"ou_qr_owner_1"}}`))
			}
		case strings.HasSuffix(r.URL.Path, "/auth/v3/tenant_access_token/internal"):
			_, _ = w.Write([]byte(`{"code":0,"tenant_access_token":"t-feishu-token","expire":7200}`))
		case strings.HasSuffix(r.URL.Path, "/bot/v3/info"):
			_, _ = w.Write([]byte(`{"code":0,"bot":{"app_name":"PodGents Ops Bot","open_id":"ou_bot_1","avatar_url":"https://example.com/bot.png"}}`))
		case strings.Contains(r.URL.Path, "/im/v1/messages/") && strings.HasSuffix(r.URL.Path, "/reactions"):
			f.mu.Lock()
			f.reactionSeq++
			rxID := fmt.Sprintf("rx_%d", f.reactionSeq)
			f.mu.Unlock()
			_, _ = fmt.Fprintf(w, `{"code":0,"data":{"reaction_id":%q}}`, rxID)
		case r.Method == http.MethodDelete && strings.Contains(r.URL.Path, "/im/v1/messages/") && strings.Contains(r.URL.Path, "/reactions/"):
			_, _ = w.Write([]byte(`{"code":0,"msg":"ok"}`))
		case strings.Contains(r.URL.Path, "/im/v1/messages/") && strings.HasSuffix(r.URL.Path, "/reply"):
			_, _ = w.Write([]byte(`{"code":0,"data":{"message_id":"om_reply_1"}}`))
		case strings.HasSuffix(r.URL.Path, "/im/v1/messages"):
			_, _ = w.Write([]byte(`{"code":0,"data":{"message_id":"om_sent_1"}}`))
		case strings.Contains(r.URL.Path, "/im/v1/chats/"):
			_, _ = w.Write([]byte(`{"code":0,"data":{"name":"Ops War Room"}}`))
		case strings.Contains(r.URL.Path, "/contact/v3/users/"):
			_, _ = w.Write([]byte(`{"code":0,"data":{"user":{"name":"Alice Chen","union_id":"on_alice","avatar":{"avatar_origin":"https://example.com/alice.png"}}}}`))
		case strings.Contains(r.URL.Path, "/open-apis/bot/v2/hook/"):
			_, _ = w.Write([]byte(`{"code":0,"msg":"success"}`))
		default:
			_, _ = w.Write([]byte(`{"code":0,"data":{}}`))
		}
	}))
	t.Cleanup(f.server.Close)
	f.client = &http.Client{
		Transport: fakeFeishuRoundTripper{target: f.server},
		Timeout:   5 * time.Second,
	}
	return f
}

func parseFormValues(raw string) map[string]string {
	out := map[string]string{}
	for _, pair := range strings.Split(raw, "&") {
		k, v, ok := strings.Cut(pair, "=")
		if ok {
			out[k] = v
		}
	}
	return out
}

func (f *fakeFeishuServer) waitForPath(t *testing.T, substr string, timeout time.Duration) fakeFeishuRecord {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		f.mu.Lock()
		for i := len(f.records) - 1; i >= 0; i-- {
			if strings.Contains(f.records[i].Path, substr) {
				rec := f.records[i]
				f.mu.Unlock()
				return rec
			}
		}
		f.mu.Unlock()
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for Feishu request containing %q", substr)
	return fakeFeishuRecord{}
}

func (f *fakeFeishuServer) waitForMethodPath(t *testing.T, method, substr string, timeout time.Duration) fakeFeishuRecord {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		f.mu.Lock()
		for i := len(f.records) - 1; i >= 0; i-- {
			if f.records[i].Method == method && strings.Contains(f.records[i].Path, substr) {
				rec := f.records[i]
				f.mu.Unlock()
				return rec
			}
		}
		f.mu.Unlock()
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for Feishu %s request containing %q", method, substr)
	return fakeFeishuRecord{}
}

func (f *fakeFeishuServer) countPath(substr string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	n := 0
	for _, r := range f.records {
		if strings.Contains(r.Path, substr) {
			n++
		}
	}
	return n
}

func newIntegrationTestEnv(t *testing.T, schema string) (*t05Env, *integration.Service, *notification.Service, *fakeFeishuServer) {
	t.Helper()
	dsn := pgtest.DSN(t, schema)
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	t.Cleanup(cancel)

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
	db := store.New(pool)
	if _, err := db.MigrateUp(ctx); err != nil {
		t.Fatalf("migrate up: %v", err)
	}

	cfg := config.Default()
	cfg.InstanceMode = config.ModeHosted
	cfg.HTTP.PublicURL = "https://podgents.test"
	secretVault, err := vault.New(cfg.Secrets.EncryptionKey, cfg.Secrets.KeyVersion)
	if err != nil {
		t.Fatal(err)
	}
	filesDir := t.TempDir()
	fileService, err := file.New(pool, filesDir, 1<<20)
	if err != nil {
		t.Fatal(err)
	}
	logBuffer := &syncBuffer{}
	logger := slog.New(slog.NewTextHandler(logBuffer, &slog.HandlerOptions{Level: slog.LevelDebug}))
	hub := events.NewHub()
	notifService := notification.New(pool, logger)
	publisher := &events.Publisher{Journal: db, Hub: hub, Observers: []events.Observer{notifService}, SyncObservers: true}

	identityService := identity.New(pool, cfg.Auth, cfg.I18N.Locales, cfg.I18N.DefaultLocale)
	skillService := skill.New(pool)
	agentService := agent.New(pool, secretVault, skillService, publisher, agent.Options{
		ElevationTTL: cfg.Agent.ElevationTTL,
		OfflineAfter: cfg.Machine.OfflineAfter,
		Logger:       logger,
	})
	topicService := topic.New(pool, agentService, publisher, topic.Options{Logger: logger})
	runService := run.New(pool, topicService, agentService, publisher, run.Options{Logger: logger})
	machineService := machine.New(pool, machine.Options{Installer: testInstaller(t, cfg)})

	fakeFeishu := newFakeFeishuServer(t)
	integrationService := integration.New(pool, agentService, topicService, runService, fileService, publisher, integration.Options{
		Logger:           logger,
		Vault:            secretVault,
		PublicURL:        cfg.HTTP.PublicURL,
		HTTPClient:       fakeFeishu.client,
		FeishuBaseURL:    fakeFeishu.server.URL,
		FeishuAccountURL: fakeFeishu.server.URL,
	})
	agentService.SetIntegrationSummaryLoader(integrationService)
	notifService.SetPushHook(integrationService.DeliverUserNotification)
	publisher.Observers = append(publisher.Observers, integrationService)

	monStore := monitoring.NewPGStore(pool, nil)
	alertSvc := alerting.New(pool, monStore, notifService, secretVault, logger)
	alertSvc.SetPublicURL(cfg.HTTP.PublicURL)
	alertSvc.SetFeishuTransport(fakeFeishu.client, fakeFeishu.server.URL)

	server := httpapi.New(cfg, db, hub, auth.Chain{identityService}, logger)
	reapers := team.NewRegistry(team.CoreReaper{}, machine.Reaper{}, agent.Reaper{}, topic.Reaper{}, run.Reaper{})
	reapers.MarkPending("clusters", "applications")
	server.Identity = identityService
	server.Team = team.New(pool, time.Hour, reapers)
	server.Files = fileService
	server.Machines = machineService
	server.Agents = agentService
	server.Skills = skillService
	server.Topics = topicService
	server.Runs = runService
	server.Notifications = notifService
	server.Integrations = integrationService
	server.Alerting = alertSvc
	server.FileVisibility = topicService
	server.Idempotency = idempotency.New(pool, 24*time.Hour)

	httpServer := httptest.NewServer(server.Routes())
	t.Cleanup(httpServer.Close)

	env := &t05Env{
		t07Env: &t07Env{
			t02Env: &t02Env{
				t: t, server: httpServer, pool: pool, store: db,
				identity: identityService, filesDir: filesDir, logs: logBuffer,
			},
			agents: agentService,
			topics: topicService,
		},
		runs:     runService,
		machines: machineService,
	}
	return env, integrationService, notifService, fakeFeishu
}

func TestFeishuAgentIntegrationHubBidirectionalPushAndAlerts(t *testing.T) {
	env, intgSvc, notifSvc, fakeFeishu := newIntegrationTestEnv(t, "intg_feishu_e2e")

	// Bootstrap owner, workspace, and agent.
	reg := env.request(http.MethodPost, "/api/v1/auth/register", "", authBody("feishu-owner@example.test", "correct horse battery", "Feishu Owner"))
	expectStatus(t, reg, http.StatusCreated, "register owner")
	token := str(reg.body, "token")
	ownerUser, _ := reg.body["user"].(map[string]any)
	ownerID := str(ownerUser, "id")

	wsResp := env.request(http.MethodPost, "/api/v1/workspaces", token, map[string]any{"name": "Feishu Hub Lab"})
	expectStatus(t, wsResp, http.StatusCreated, "create workspace")
	ws := str(wsResp.body, "id")

	connect := env.request(http.MethodPost, "/api/v1/workspaces/"+ws+"/machines/connect-tokens", token, nil)
	expectStatus(t, connect, http.StatusCreated, "connect token")
	enrolled := env.request(http.MethodPost, "/api/v1/machines/enroll", "", map[string]any{
		"token": str(connect.body, "token"), "name": "feishu-host", "os": "darwin", "arch": "arm64",
		"daemon_version": "0.1.0", "capacity": 4,
	})
	expectStatus(t, enrolled, http.StatusCreated, "enroll machine")
	machineID, machineToken := str(enrolled.body, "machine_id"), str(enrolled.body, "machine_token")
	hb := env.request(http.MethodPost, "/api/v1/machines/heartbeat", machineToken, map[string]any{
		"daemon_version": "0.1.0", "daemon_state": "online", "capacity": 4,
		"tools": []map[string]any{
			{"tool": "claude-code", "installed": true, "version": "2.1.0", "authenticated": true, "version_supported": true},
		},
	})
	expectStatus(t, hb, http.StatusOK, "machine heartbeat")

	agentResp := env.request(http.MethodPost, "/api/v1/workspaces/"+ws+"/agents", token, map[string]any{
		"name":        "Ops Companion",
		"visibility":  "public",
		"machine_id":  machineID,
		"tool":        "claude-code",
		"role_prompt": "Platform SRE assistant",
	})
	expectStatus(t, agentResp, http.StatusCreated, "create agent")
	agentID := str(agentResp.body, "id")
	grantResp := env.request(http.MethodPut, "/api/v1/workspaces/"+ws+"/agents/"+agentID+"/permissions", token, map[string]any{
		"permission_points": []string{"collab.topic.message"},
	})
	expectStatus(t, grantResp, http.StatusOK, "grant agent collab.topic.message")

	// 1. Extensible provider catalog includes available Feishu + planned slots.
	catResp := env.request(http.MethodGet, "/api/v1/workspaces/"+ws+"/integrations/catalog", token, nil)
	expectStatus(t, catResp, http.StatusOK, "integration catalog")
	providers, _ := catResp.body["providers"].([]any)
	if len(providers) < 4 {
		t.Fatalf("expected >=4 providers in catalog, got %d: %s", len(providers), catResp.raw)
	}

	// 2. Feishu QR begin & poll auto-creates integration and binds owner's Feishu open_id.
	qrBegin := env.request(http.MethodPost, "/api/v1/workspaces/"+ws+"/agents/"+agentID+"/integrations/feishu/qr/begin", token, map[string]any{"region": "feishu"})
	expectStatus(t, qrBegin, http.StatusOK, "qr begin")
	deviceCode := str(qrBegin.body, "device_code")
	if deviceCode != "dev_code_1" {
		t.Fatalf("device_code = %q", deviceCode)
	}
	qrPoll1 := env.request(http.MethodPost, "/api/v1/workspaces/"+ws+"/agents/"+agentID+"/integrations/feishu/qr/poll", token, map[string]any{
		"region":      "feishu",
		"device_code": deviceCode,
		"name":        "QR Feishu Bot",
	})
	expectStatus(t, qrPoll1, http.StatusOK, "qr poll pending")
	if str(qrPoll1.body, "status") != "pending" {
		t.Fatalf("first poll status = %q, want pending", str(qrPoll1.body, "status"))
	}
	qrPoll2 := env.request(http.MethodPost, "/api/v1/workspaces/"+ws+"/agents/"+agentID+"/integrations/feishu/qr/poll", token, map[string]any{
		"region":      "feishu",
		"device_code": deviceCode,
		"name":        "QR Feishu Bot",
	})
	expectStatus(t, qrPoll2, http.StatusOK, "qr poll approved")
	if str(qrPoll2.body, "status") != "approved" {
		t.Fatalf("second poll status = %q, want approved", str(qrPoll2.body, "status"))
	}
	qrIntg, _ := qrPoll2.body["integration"].(map[string]any)
	qrIntgID := str(qrIntg, "id")
	if qrIntgID == "" {
		t.Fatalf("expected created integration id in approved poll response: %s", qrPoll2.raw)
	}

	// Re-polling an already approved QR session must be idempotent and return the existing integration.
	qrPoll3 := env.request(http.MethodPost, "/api/v1/workspaces/"+ws+"/agents/"+agentID+"/integrations/feishu/qr/poll", token, map[string]any{
		"region":      "feishu",
		"device_code": deviceCode,
		"name":        "QR Feishu Bot",
	})
	expectStatus(t, qrPoll3, http.StatusOK, "qr poll replay")
	if str(qrPoll3.body, "status") != "approved" {
		t.Fatalf("replay poll status = %q, want approved", str(qrPoll3.body, "status"))
	}
	qrIntgReplay, _ := qrPoll3.body["integration"].(map[string]any)
	if str(qrIntgReplay, "id") != qrIntgID {
		t.Fatalf("replay poll returned different integration id %q, want %q", str(qrIntgReplay, "id"), qrIntgID)
	}
	listAfterQR := env.request(http.MethodGet, "/api/v1/workspaces/"+ws+"/agents/"+agentID+"/integrations", token, nil)
	expectStatus(t, listAfterQR, http.StatusOK, "list integrations after qr replay")
	if items, _ := listAfterQR.body["items"].([]any); len(items) != 1 {
		t.Fatalf("expected 1 integration after qr replay, got %d: %s", len(items), listAfterQR.raw)
	}

	// Manually creating another integration with the same app_id on the same agent must fail with conflict.
	dupManual := env.request(http.MethodPost, "/api/v1/workspaces/"+ws+"/agents/"+agentID+"/integrations", token, map[string]any{
		"provider":        "feishu",
		"name":            "Duplicate QR App",
		"connection_mode": "websocket",
		"config":          map[string]any{"region": "feishu", "app_id": "cli_qr_app_1"},
		"secrets":         map[string]string{"app_secret": "sec_qr_app_1"},
	})
	expectStatus(t, dupManual, http.StatusConflict, "duplicate app_id manual create")

	// Verify auto-bound Feishu external identity exists.
	identResp := env.request(http.MethodGet, "/api/v1/workspaces/"+ws+"/external-identities", token, nil)
	expectStatus(t, identResp, http.StatusOK, "list external identities")
	if !strings.Contains(string(identResp.raw), "ou_qr_owner_1") {
		t.Fatalf("expected auto-bound open_id ou_qr_owner_1, got: %s", identResp.raw)
	}

	// 3. Create HTTP webhook-mode Feishu integration with encrypted secret; verify secret is never leaked.
	createResp := env.request(http.MethodPost, "/api/v1/workspaces/"+ws+"/agents/"+agentID+"/integrations", token, map[string]any{
		"provider":        "feishu",
		"name":            "Feishu SRE Bot",
		"connection_mode": "webhook",
		"config": map[string]any{
			"region":          "feishu",
			"app_id":          "cli_sre_1",
			"session_mode":    "per_chat",
			"group_policy":    "mention_only",
			"reply_format":    "card",
			"reply_in_thread": true,
			"identity_mode":   "delegated_fallback",
		},
		"secrets": map[string]string{
			"app_secret":         "super_secret_app_value",
			"verification_token": "test-token",
		},
	})
	expectStatus(t, createResp, http.StatusCreated, "create webhook integration")
	if strings.Contains(string(createResp.raw), "super_secret_app_value") || strings.Contains(string(createResp.raw), "test-token") {
		t.Fatalf("secret leaked in create response: %s", createResp.raw)
	}
	integrationID := str(createResp.body, "id")
	callbackPath := str(createResp.body, "callback_path")
	if !strings.HasPrefix(callbackPath, "/api/v1/integrations/feishu/events/intg_") {
		t.Fatalf("unexpected callback_path = %q", callbackPath)
	}

	// Verify Agent detail hydrates integration summaries cleanly.
	getAgent := env.request(http.MethodGet, "/api/v1/workspaces/"+ws+"/agents/"+agentID, token, nil)
	expectStatus(t, getAgent, http.StatusOK, "get agent with integrations")
	if !strings.Contains(string(getAgent.raw), "Feishu SRE Bot") {
		t.Fatalf("expected agent integrations summary hydrated, got: %s", getAgent.raw)
	}

	// 4. Feishu URL verification challenge handshake on callback endpoint.
	challengeResp := env.request(http.MethodPost, callbackPath, "", map[string]any{
		"type":      "url_verification",
		"token":     "test-token",
		"challenge": "chal_xyz_999",
	})
	expectStatus(t, challengeResp, http.StatusOK, "feishu url_verification")
	if str(challengeResp.body, "challenge") != "chal_xyz_999" {
		t.Fatalf("challenge mismatch: %s", challengeResp.raw)
	}

	// 5. Inbound Feishu DM creates a PodGents topic & user message, adds THINKING reaction, and deduplicates replays.
	inboundEvent := map[string]any{
		"schema": "2.0",
		"header": map[string]any{
			"event_id":   "evt_dm_001",
			"event_type": "im.message.receive_v1",
			"token":      "test-token",
			"tenant_key": "tk_1",
		},
		"event": map[string]any{
			"sender": map[string]any{
				"sender_type": "user",
				"sender_id":   map[string]any{"open_id": "ou_qr_owner_1"},
			},
			"message": map[string]any{
				"message_id":   "om_inbound_1",
				"chat_id":      "oc_dm_chat_1",
				"chat_type":    "p2p",
				"message_type": "text",
				"content":      `{"text":"Check production API latency"}`,
			},
		},
	}
	cbResp := env.request(http.MethodPost, callbackPath, "", inboundEvent)
	expectStatus(t, cbResp, http.StatusOK, "inbound DM event")
	// Duplicate delivery with same event_id must be ignored idempotently.
	cbDup := env.request(http.MethodPost, callbackPath, "", inboundEvent)
	expectStatus(t, cbDup, http.StatusOK, "duplicate inbound DM event")

	// Wait for asynchronous inbound message processing to create the bound thread.
	var threadItems []any
	var threadsResp response
	notifDeadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(notifDeadline) {
		threadsResp = env.request(http.MethodGet, "/api/v1/workspaces/"+ws+"/agents/"+agentID+"/integrations/"+integrationID+"/threads", token, nil)
		expectStatus(t, threadsResp, http.StatusOK, "list threads")
		threadItems, _ = threadsResp.body["items"].([]any)
		if len(threadItems) > 0 {
			break
		}
		time.Sleep(30 * time.Millisecond)
	}
	if len(threadItems) != 1 {
		t.Fatalf("expected 1 bound thread, got %d: %s (logs: %s)", len(threadItems), threadsResp.raw, env.logs.String())
	}
	firstThread, _ := threadItems[0].(map[string]any)
	topicID := str(firstThread, "topic_id")
	if topicID == "" {
		t.Fatalf("missing topic_id in thread: %+v", firstThread)
	}
	msgsResp := env.request(http.MethodGet, "/api/v1/workspaces/"+ws+"/topics/"+topicID+"/messages", token, nil)
	expectStatus(t, msgsResp, http.StatusOK, "list topic messages")
	topicMsgs := decodeItems(t, msgsResp)
	if len(topicMsgs) != 1 || !strings.Contains(str(topicMsgs[0], "body"), "Check production API latency") {
		t.Fatalf("expected exactly 1 deduplicated user message, got %d: %s", len(topicMsgs), msgsResp.raw)
	}

	// 6. Agent replies in the topic -> outbound observer delivers a clean Feishu card reply (no view button)
	// and removes the THINKING reaction from the inbound user message.
	replyCountBefore := fakeFeishu.countPath("/reply") + fakeFeishu.countPath("/im/v1/messages")
	_, err := env.topics.PostMessage(context.Background(), ws, topicID, topic.AgentActor(agentID, ownerID), topic.MessageInput{
		Body: "API p99 latency is 42ms — all healthy.",
	}, topic.RequestMeta{})
	if err != nil {
		t.Fatalf("post agent message: %v", err)
	}
	replyRec := fakeFeishu.waitForPath(t, "/reply", 3*time.Second)
	if fakeFeishu.countPath("/reply")+fakeFeishu.countPath("/im/v1/messages") <= replyCountBefore {
		t.Fatal("expected outbound reply sent to Feishu")
	}
	if replyContent, _ := replyRec.Body["content"].(string); strings.Contains(replyContent, "在 PodGents 中查看") || strings.Contains(replyContent, `"tag":"action"`) {
		t.Fatalf("agent reply card should not contain an action button: %s", replyContent)
	}
	fakeFeishu.waitForMethodPath(t, http.MethodDelete, "/im/v1/messages/om_inbound_1/reactions/rx_1", 3*time.Second)

	// 7. Slash command /help and /bind generate Feishu card responses without polluting the topic.
	bindCmd := map[string]any{
		"schema": "2.0",
		"header": map[string]any{
			"event_id":   "evt_cmd_bind",
			"event_type": "im.message.receive_v1",
			"token":      "test-token",
		},
		"event": map[string]any{
			"sender": map[string]any{
				"sender_type": "user",
				"sender_id":   map[string]any{"open_id": "ou_second_user"},
			},
			"message": map[string]any{
				"message_id":   "om_cmd_bind",
				"chat_id":      "oc_dm_chat_2",
				"chat_type":    "p2p",
				"message_type": "text",
				"content":      `{"text":"/bind"}`,
			},
		},
	}
	expectStatus(t, env.request(http.MethodPost, callbackPath, "", bindCmd), http.StatusOK, "slash /bind command")

	// Wait for asynchronous /bind handler to push the bind card containing a bind token URL.
	var bindToken string
	bindDeadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(bindDeadline) && bindToken == "" {
		fakeFeishu.mu.Lock()
		for _, rec := range fakeFeishu.records {
			rawBytes, _ := json.Marshal(rec.Body)
			if idx := strings.Index(string(rawBytes), "feishu/bind?token="); idx >= 0 {
				rest := string(rawBytes)[idx+len("feishu/bind?token="):]
				if end := strings.IndexAny(rest, `"\' )`); end > 0 {
					bindToken = rest[:end]
					break
				}
			}
		}
		fakeFeishu.mu.Unlock()
		if bindToken == "" {
			time.Sleep(30 * time.Millisecond)
		}
	}
	if bindToken == "" {
		t.Fatalf("expected /bind to send a Feishu card containing a bind token URL (logs: %s)", env.logs.String())
	}

	// Preview & complete bind token as a second workspace member.
	u2 := env.request(http.MethodPost, "/api/v1/auth/register", "", authBody("member2@example.test", "correct horse battery", "Member Two"))
	expectStatus(t, u2, http.StatusCreated, "register member2")
	u2Token := str(u2.body, "token")
	u2User, _ := u2.body["user"].(map[string]any)
	u2ID := str(u2User, "id")
	if _, err := env.pool.Exec(context.Background(), `INSERT INTO workspace_members (workspace_id, user_id, role) VALUES ($1, $2, 'member')`, ws, u2ID); err != nil {
		t.Fatalf("add member2: %v", err)
	}
	prevResp := env.request(http.MethodGet, "/api/v1/integrations/bind/preview?token="+bindToken, u2Token, nil)
	expectStatus(t, prevResp, http.StatusOK, "preview bind token")
	if str(prevResp.body, "external_user_id") != "ou_second_user" {
		t.Fatalf("unexpected preview: %s", prevResp.raw)
	}
	compResp := env.request(http.MethodPost, "/api/v1/integrations/bind/complete", u2Token, map[string]any{"token": bindToken})
	expectStatus(t, compResp, http.StatusOK, "complete bind token")
	if str(compResp.body, "external_user_id") != "ou_second_user" {
		t.Fatalf("unexpected bound identity: %s", compResp.raw)
	}

	// 8. Proactive send via HTTP endpoint.
	sendResp := env.request(http.MethodPost, "/api/v1/workspaces/"+ws+"/agents/"+agentID+"/integrations/"+integrationID+"/send", token, map[string]any{
		"title":  "Daily Summary",
		"text":   "All services nominal.",
		"format": "card",
	})
	expectStatus(t, sendResp, http.StatusOK, "proactive send")
	if str(sendResp.body, "receive_id") != "oc_dm_chat_1" {
		t.Fatalf("expected default receive_id oc_dm_chat_1, got: %s", sendResp.raw)
	}

	// 9. Personal Feishu Push channel (Webhook mode) + automatic delivery via notification.Service.Publish.
	savePush := env.request(http.MethodPut, "/api/v1/workspaces/"+ws+"/notification-channels/feishu", token, map[string]any{
		"name":    "My Feishu Webhook",
		"enabled": true,
		"mode":    "webhook",
		"config": map[string]any{
			"min_severity": "info",
		},
		"secrets": map[string]string{
			"webhook_url": "https://open.feishu.cn/open-apis/bot/v2/hook/personal-hook-1",
			"sign_secret": "personal_sec_1",
		},
	})
	expectStatus(t, savePush, http.StatusOK, "save personal push channel")
	if strings.Contains(string(savePush.raw), "personal-hook-1") || strings.Contains(string(savePush.raw), "personal_sec_1") {
		t.Fatalf("personal push secrets leaked: %s", savePush.raw)
	}
	testPush := env.request(http.MethodPost, "/api/v1/workspaces/"+ws+"/notification-channels/feishu/test", token, nil)
	expectStatus(t, testPush, http.StatusOK, "test personal push channel")
	fakeFeishu.waitForPath(t, "/open-apis/bot/v2/hook/personal-hook-1", 2*time.Second)

	beforeNotifCount := fakeFeishu.countPath("/open-apis/bot/v2/hook/personal-hook-1")
	if err := notifSvc.Publish(context.Background(), notification.Input{
		WorkspaceID: ws,
		Recipients:  []string{ownerID},
		Type:        "topic.mention",
		Category:    "collaboration",
		Severity:    "info",
		Title:       "New @mention in Deploy Review",
		Body:        "Please approve production rollout",
		Link:        "/#/topics/" + topicID,
	}); err != nil {
		t.Fatalf("publish notification: %v", err)
	}
	notifDeadline = time.Now().Add(3 * time.Second)
	for time.Now().Before(notifDeadline) {
		if fakeFeishu.countPath("/open-apis/bot/v2/hook/personal-hook-1") > beforeNotifCount {
			break
		}
		time.Sleep(25 * time.Millisecond)
	}
	if fakeFeishu.countPath("/open-apis/bot/v2/hook/personal-hook-1") <= beforeNotifCount {
		t.Fatal("expected notification.Service.Publish to trigger async Feishu personal push")
	}
	pushRec := fakeFeishu.waitForPath(t, "/open-apis/bot/v2/hook/personal-hook-1", 2*time.Second)
	pushRaw, _ := json.Marshal(pushRec.Body)
	if strings.Contains(string(pushRaw), "/#/#/") || !strings.Contains(string(pushRaw), "https://podgents.test/#/topics/"+topicID) {
		t.Fatalf("expected normalized single-hash deep link in personal push card, got: %s", string(pushRaw))
	}

	// 10. Alerting Feishu Channel CRUD + Test endpoint.
	alertChResp := env.request(http.MethodPost, "/api/v1/workspaces/"+ws+"/alerting/channels", token, map[string]any{
		"name":         "Prod Alerts Feishu",
		"channel_type": "feishu",
		"enabled":      true,
		"config":       map[string]any{"mode": "webhook"},
		"secrets": map[string]string{
			"webhook_url": "https://open.feishu.cn/open-apis/bot/v2/hook/alert-hook-1",
		},
	})
	expectStatus(t, alertChResp, http.StatusCreated, "create feishu alert channel")
	alertChID := str(alertChResp.body, "id")
	if strings.Contains(string(alertChResp.raw), "alert-hook-1") {
		t.Fatalf("alert channel secret leaked: %s", alertChResp.raw)
	}
	alertTestResp := env.request(http.MethodPost, "/api/v1/workspaces/"+ws+"/alerting/channels/"+alertChID+"/test", token, nil)
	expectStatus(t, alertTestResp, http.StatusOK, "test feishu alert channel")
	fakeFeishu.waitForPath(t, "/open-apis/bot/v2/hook/alert-hook-1", 2*time.Second)

	alertDelResp := env.request(http.MethodDelete, "/api/v1/workspaces/"+ws+"/alerting/channels/"+alertChID, token, nil)
	expectStatus(t, alertDelResp, http.StatusNoContent, "delete feishu alert channel")

	// 11. Group chat message without @mention is ignored under mention_only policy.
	groupNoMention := map[string]any{
		"schema": "2.0",
		"header": map[string]any{"event_id": "evt_grp_ignored", "event_type": "im.message.receive_v1", "token": "test-token"},
		"event": map[string]any{
			"sender": map[string]any{"sender_type": "user", "sender_id": map[string]any{"open_id": "ou_qr_owner_1"}},
			"message": map[string]any{
				"message_id":   "om_grp_ignored",
				"chat_id":      "oc_group_ignored",
				"chat_type":    "group",
				"message_type": "text",
				"content":      `{"text":"Just casual chatter without mentioning bot"}`,
			},
		},
	}
	expectStatus(t, env.request(http.MethodPost, callbackPath, "", groupNoMention), http.StatusOK, "group chatter without mention")
	time.Sleep(100 * time.Millisecond)
	threadsAfterGrp := env.request(http.MethodGet, "/api/v1/workspaces/"+ws+"/agents/"+agentID+"/integrations/"+integrationID+"/threads", token, nil)
	expectStatus(t, threadsAfterGrp, http.StatusOK, "list threads after ignored group message")
	if items, _ := threadsAfterGrp.body["items"].([]any); len(items) != 1 {
		t.Fatalf("expected unmentioned group message to create no thread, got %d threads", len(items))
	}

	// 12. Interactive approval card callback rejects unbound Feishu users before calling DecideOperation.
	cardUnbound := env.request(http.MethodPost, callbackPath, "", map[string]any{
		"schema": "2.0",
		"header": map[string]any{"event_id": "evt_card_unbound", "event_type": "card.action.trigger", "token": "test-token"},
		"event": map[string]any{
			"operator": map[string]any{"open_id": "ou_unknown_stranger"},
			"action": map[string]any{
				"value": map[string]any{
					"podgents_action": "operation_decide",
					"operation_id":    "00000000-0000-0000-0000-000000000001",
					"decision":        "approved",
				},
			},
		},
	})
	expectStatus(t, cardUnbound, http.StatusOK, "unbound card action")
	if !strings.Contains(string(cardUnbound.raw), "/bind") {
		t.Fatalf("expected bind requirement toast for unbound operator, got: %s", cardUnbound.raw)
	}

	// 13. Personal Feishu Push preserves min_severity="critical" and filters out warning notifications.
	saveCritical := env.request(http.MethodPut, "/api/v1/workspaces/"+ws+"/notification-channels/feishu", token, map[string]any{
		"name":             "My Feishu Webhook",
		"enabled":          true,
		"mode":             "webhook",
		"secret_operation": "keep",
		"config": map[string]any{
			"min_severity": "critical",
		},
	})
	expectStatus(t, saveCritical, http.StatusOK, "save personal push critical severity")
	critCfg, _ := saveCritical.body["config"].(map[string]any)
	if str(critCfg, "min_severity") != "critical" {
		t.Fatalf("expected min_severity=critical to persist, got %q (%s)", str(critCfg, "min_severity"), saveCritical.raw)
	}
	beforeWarnCount := fakeFeishu.countPath("/open-apis/bot/v2/hook/personal-hook-1")
	if err := notifSvc.Publish(context.Background(), notification.Input{
		WorkspaceID: ws,
		Recipients:  []string{ownerID},
		Type:        "alert.warning",
		Category:    "alert",
		Severity:    "warning",
		Title:       "Minor warning should be filtered",
		Body:        "Should not push under critical threshold",
	}); err != nil {
		t.Fatalf("publish warning notification: %v", err)
	}
	time.Sleep(150 * time.Millisecond)
	if fakeFeishu.countPath("/open-apis/bot/v2/hook/personal-hook-1") != beforeWarnCount {
		t.Fatalf("expected warning notification to be filtered out under min_severity=critical")
	}
	if err := notifSvc.Publish(context.Background(), notification.Input{
		WorkspaceID: ws,
		Recipients:  []string{ownerID},
		Type:        "alert.critical",
		Category:    "alert",
		Severity:    "error",
		Title:       "Critical incident must push",
		Body:        "Should push under critical threshold",
	}); err != nil {
		t.Fatalf("publish critical/error notification: %v", err)
	}
	critDeadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(critDeadline) {
		if fakeFeishu.countPath("/open-apis/bot/v2/hook/personal-hook-1") > beforeWarnCount {
			break
		}
		time.Sleep(25 * time.Millisecond)
	}
	if fakeFeishu.countPath("/open-apis/bot/v2/hook/personal-hook-1") <= beforeWarnCount {
		t.Fatal("expected critical notification to deliver under min_severity=critical")
	}

	// 14. HTTP callback with encrypt_key configured rejects plaintext downgrade and missing signatures.
	encKey := "feishu-encrypt-key-strict-check"
	encIntg := env.request(http.MethodPost, "/api/v1/workspaces/"+ws+"/agents/"+agentID+"/integrations", token, map[string]any{
		"provider":        "feishu",
		"name":            "Encrypted Feishu Bot",
		"connection_mode": "webhook",
		"config": map[string]any{
			"region": "feishu",
			"app_id": "cli_enc_1",
		},
		"secrets": map[string]string{
			"app_secret":  "sec_enc_1",
			"encrypt_key": encKey,
		},
	})
	expectStatus(t, encIntg, http.StatusCreated, "create encrypted webhook integration")
	encCallbackPath := str(encIntg.body, "callback_path")

	// Plaintext event must be rejected with 401 when encrypt_key is configured.
	plainBypass := env.request(http.MethodPost, encCallbackPath, "", map[string]any{
		"type":      "url_verification",
		"challenge": "chal_plain_bypass",
	})
	expectStatus(t, plainBypass, http.StatusUnauthorized, "reject plaintext when encrypt_key configured")

	// Encrypted url_verification succeeds without X-Lark-Signature.
	encChallengeBody := encryptFeishuTestPayload(t, encKey, map[string]any{
		"type":      "url_verification",
		"challenge": "chal_enc_ok",
	})
	encChallengeResp := postRawFeishuCallback(t, env.server.URL+encCallbackPath, encChallengeBody, nil)
	if encChallengeResp.StatusCode != http.StatusOK {
		t.Fatalf("encrypted url_verification status = %d, want 200", encChallengeResp.StatusCode)
	}
	var encChallengeData map[string]any
	_ = json.NewDecoder(encChallengeResp.Body).Decode(&encChallengeData)
	_ = encChallengeResp.Body.Close()
	if str(encChallengeData, "challenge") != "chal_enc_ok" {
		t.Fatalf("encrypted challenge mismatch: %+v", encChallengeData)
	}

	// Encrypted event missing X-Lark-Signature must be rejected with 401.
	encEventBody := encryptFeishuTestPayload(t, encKey, map[string]any{
		"schema": "2.0",
		"header": map[string]any{"event_id": "evt_enc_nosig", "event_type": "im.message.receive_v1"},
		"event": map[string]any{
			"sender":  map[string]any{"sender_type": "user", "sender_id": map[string]any{"open_id": "ou_qr_owner_1"}},
			"message": map[string]any{"message_id": "om_enc_1", "chat_id": "oc_enc_1", "chat_type": "p2p", "message_type": "text", "content": `{"text":"hello"}`},
		},
	})
	missingSigResp := postRawFeishuCallback(t, env.server.URL+encCallbackPath, encEventBody, nil)
	_ = missingSigResp.Body.Close()
	if missingSigResp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("encrypted event without signature status = %d, want 401", missingSigResp.StatusCode)
	}

	// Encrypted event with valid X-Lark-Signature succeeds with 200.
	ts, nonce := "1733800000", "nonce-123"
	signedResp := postRawFeishuCallback(t, env.server.URL+encCallbackPath, encEventBody, map[string]string{
		"X-Lark-Request-Timestamp": ts,
		"X-Lark-Request-Nonce":     nonce,
		"X-Lark-Signature":         signFeishuTestCallback(encKey, ts, nonce, encEventBody),
	})
	_ = signedResp.Body.Close()
	if signedResp.StatusCode != http.StatusOK {
		t.Fatalf("encrypted event with valid signature status = %d, want 200", signedResp.StatusCode)
	}

	// 15. Slash command /new enforces sender identity & private-agent usage authorization.
	privAgentResp := env.request(http.MethodPost, "/api/v1/workspaces/"+ws+"/agents", token, map[string]any{
		"name":        "Private SRE",
		"visibility":  "private",
		"machine_id":  machineID,
		"tool":        "claude-code",
		"role_prompt": "Owner-only assistant",
	})
	expectStatus(t, privAgentResp, http.StatusCreated, "create private agent")
	privAgentID := str(privAgentResp.body, "id")
	privIntgResp := env.request(http.MethodPost, "/api/v1/workspaces/"+ws+"/agents/"+privAgentID+"/integrations", token, map[string]any{
		"provider":        "feishu",
		"name":            "Private Feishu Bot",
		"connection_mode": "webhook",
		"config": map[string]any{
			"region":        "feishu",
			"app_id":        "cli_priv_1",
			"identity_mode": "bound_only",
		},
		"secrets": map[string]string{
			"app_secret":         "sec_priv_1",
			"verification_token": "priv_tok_1",
		},
	})
	expectStatus(t, privIntgResp, http.StatusCreated, "create private agent feishu integration")
	privIntgID := str(privIntgResp.body, "id")
	privCallbackPath := str(privIntgResp.body, "callback_path")

	// Owner establishes an active bound thread on the private agent.
	ownerMsg := map[string]any{
		"schema": "2.0",
		"header": map[string]any{"event_id": "evt_priv_owner", "event_type": "im.message.receive_v1", "token": "priv_tok_1"},
		"event": map[string]any{
			"sender":  map[string]any{"sender_type": "user", "sender_id": map[string]any{"open_id": "ou_qr_owner_1"}},
			"message": map[string]any{"message_id": "om_priv_1", "chat_id": "oc_priv_chat", "chat_type": "p2p", "message_type": "text", "content": `{"text":"owner secret task"}`},
		},
	}
	expectStatus(t, env.request(http.MethodPost, privCallbackPath, "", ownerMsg), http.StatusOK, "owner message to private agent")
	privDeadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(privDeadline) {
		r := env.request(http.MethodGet, "/api/v1/workspaces/"+ws+"/agents/"+privAgentID+"/integrations/"+privIntgID+"/threads", token, nil)
		if items, _ := r.body["items"].([]any); len(items) == 1 {
			break
		}
		time.Sleep(25 * time.Millisecond)
	}

	// Member 2 (bound to ou_second_user, NOT authorized for private agent) sends /new on the same chat -> must be blocked and thread stays active.
	unauthNew := map[string]any{
		"schema": "2.0",
		"header": map[string]any{"event_id": "evt_priv_unauth_new", "event_type": "im.message.receive_v1", "token": "priv_tok_1"},
		"event": map[string]any{
			"sender":  map[string]any{"sender_type": "user", "sender_id": map[string]any{"open_id": "ou_second_user"}},
			"message": map[string]any{"message_id": "om_priv_new_unauth", "chat_id": "oc_priv_chat", "chat_type": "p2p", "message_type": "text", "content": `{"text":"/new"}`},
		},
	}
	expectStatus(t, env.request(http.MethodPost, privCallbackPath, "", unauthNew), http.StatusOK, "unauthorized /new on private agent")
	time.Sleep(150 * time.Millisecond)
	privThreads := env.request(http.MethodGet, "/api/v1/workspaces/"+ws+"/agents/"+privAgentID+"/integrations/"+privIntgID+"/threads", token, nil)
	expectStatus(t, privThreads, http.StatusOK, "list private agent threads after unauthorized /new")
	if items, _ := privThreads.body["items"].([]any); len(items) != 1 {
		t.Fatalf("expected unauthorized /new to leave private agent thread intact, got %d threads: %s", len(items), privThreads.raw)
	}

	// 16. Multiple rapid inbound messages clear all pending THINKING reactions on reply,
	// and terminal runs without a reply (e.g. run.no_reply) also clear pending THINKING reactions.
	for _, m := range []struct {
		evID  string
		msgID string
		text  string
	}{
		{"evt_multi_1", "om_multi_1", "First follow-up"},
		{"evt_multi_2", "om_multi_2", "Second follow-up"},
	} {
		ev := map[string]any{
			"schema": "2.0",
			"header": map[string]any{"event_id": m.evID, "event_type": "im.message.receive_v1", "token": "test-token"},
			"event": map[string]any{
				"sender":  map[string]any{"sender_type": "user", "sender_id": map[string]any{"open_id": "ou_qr_owner_1"}},
				"message": map[string]any{"message_id": m.msgID, "chat_id": "oc_dm_chat_1", "chat_type": "p2p", "message_type": "text", "content": fmt.Sprintf(`{"text":%q}`, m.text)},
			},
		}
		expectStatus(t, env.request(http.MethodPost, callbackPath, "", ev), http.StatusOK, "rapid inbound "+m.msgID)
		fakeFeishu.waitForMethodPath(t, http.MethodPost, "/im/v1/messages/"+m.msgID+"/reactions", 3*time.Second)
	}
	// Wait until both pending reactions are recorded on the thread before posting the reply.
	rxRecordDeadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(rxRecordDeadline) {
		var pendingCount int
		_ = env.pool.QueryRow(context.Background(), `
			SELECT jsonb_array_length(pending_reactions)
			FROM agent_integration_threads
			WHERE integration_id = $1 AND external_chat_id = 'oc_dm_chat_1' AND active = true`, integrationID).Scan(&pendingCount)
		if pendingCount == 2 {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if _, err := env.topics.PostMessage(context.Background(), ws, topicID, topic.AgentActor(agentID, ownerID), topic.MessageInput{
		Body: "Handled both follow-ups.",
	}, topic.RequestMeta{}); err != nil {
		t.Fatalf("post follow-up agent reply: %v", err)
	}
	fakeFeishu.waitForMethodPath(t, http.MethodDelete, "/im/v1/messages/om_multi_1/reactions/", 3*time.Second)
	fakeFeishu.waitForMethodPath(t, http.MethodDelete, "/im/v1/messages/om_multi_2/reactions/", 3*time.Second)

	// Inbound message followed by a silent terminal run (no reply) must still remove THINKING.
	noReplyEv := map[string]any{
		"schema": "2.0",
		"header": map[string]any{"event_id": "evt_noreply_1", "event_type": "im.message.receive_v1", "token": "test-token"},
		"event": map[string]any{
			"sender":  map[string]any{"sender_type": "user", "sender_id": map[string]any{"open_id": "ou_qr_owner_1"}},
			"message": map[string]any{"message_id": "om_noreply_1", "chat_id": "oc_dm_chat_1", "chat_type": "p2p", "message_type": "text", "content": `{"text":"Ack only"}`},
		},
	}
	expectStatus(t, env.request(http.MethodPost, callbackPath, "", noReplyEv), http.StatusOK, "inbound before no_reply")
	fakeFeishu.waitForMethodPath(t, http.MethodPost, "/im/v1/messages/om_noreply_1/reactions", 3*time.Second)
	noReplyRecordDeadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(noReplyRecordDeadline) {
		var pendingCount int
		_ = env.pool.QueryRow(context.Background(), `
			SELECT jsonb_array_length(pending_reactions)
			FROM agent_integration_threads
			WHERE integration_id = $1 AND external_chat_id = 'oc_dm_chat_1' AND active = true`, integrationID).Scan(&pendingCount)
		if pendingCount == 1 {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	// Mark any queued runs in this topic as terminal so hasActiveAgentRun reflects an idle topic.
	_, _ = env.pool.Exec(context.Background(), `
		UPDATE runs SET state = 'succeeded', finished_at = now()
		WHERE workspace_id = $1 AND topic_id = $2 AND agent_id = $3 AND state IN ('queued','leased','running','waiting')`,
		ws, topicID, agentID)
	intgSvc.HandleEvent(context.Background(), v1.EventEnvelope{
		WorkspaceID: ws,
		Type:        v1.EventRunNoReply,
		Subject:     v1.Subject{TopicID: topicID, AgentID: agentID},
	})
	fakeFeishu.waitForMethodPath(t, http.MethodDelete, "/im/v1/messages/om_noreply_1/reactions/", 3*time.Second)
}

func TestFeishuQRPollConcurrentDeduplication(t *testing.T) {
	env, _, _, fakeFeishu := newIntegrationTestEnv(t, "intg_feishu_qr_dedupe")

	reg := env.request(http.MethodPost, "/api/v1/auth/register", "", authBody("qr-dedupe@example.test", "correct horse battery", "QR Owner"))
	expectStatus(t, reg, http.StatusCreated, "register owner")
	token := str(reg.body, "token")

	wsResp := env.request(http.MethodPost, "/api/v1/workspaces", token, map[string]any{"name": "QR Dedupe Lab"})
	expectStatus(t, wsResp, http.StatusCreated, "create workspace")
	ws := str(wsResp.body, "id")

	connect := env.request(http.MethodPost, "/api/v1/workspaces/"+ws+"/machines/connect-tokens", token, nil)
	expectStatus(t, connect, http.StatusCreated, "connect token")
	enrolled := env.request(http.MethodPost, "/api/v1/machines/enroll", "", map[string]any{
		"token": str(connect.body, "token"), "name": "qr-host", "os": "darwin", "arch": "arm64",
		"daemon_version": "0.1.0", "capacity": 4,
	})
	expectStatus(t, enrolled, http.StatusCreated, "enroll machine")
	machineID, machineToken := str(enrolled.body, "machine_id"), str(enrolled.body, "machine_token")
	hb := env.request(http.MethodPost, "/api/v1/machines/heartbeat", machineToken, map[string]any{
		"daemon_version": "0.1.0", "daemon_state": "online", "capacity": 4,
		"tools": []map[string]any{
			{"tool": "claude-code", "installed": true, "version": "2.1.0", "authenticated": true, "version_supported": true},
		},
	})
	expectStatus(t, hb, http.StatusOK, "machine heartbeat")

	agentResp := env.request(http.MethodPost, "/api/v1/workspaces/"+ws+"/agents", token, map[string]any{
		"name":        "QR Dedupe Bot",
		"visibility":  "public",
		"machine_id":  machineID,
		"tool":        "claude-code",
		"role_prompt": "Assistant",
	})
	expectStatus(t, agentResp, http.StatusCreated, "create agent")
	agentID := str(agentResp.body, "id")

	qrBegin := env.request(http.MethodPost, "/api/v1/workspaces/"+ws+"/agents/"+agentID+"/integrations/feishu/qr/begin", token, map[string]any{"region": "feishu"})
	expectStatus(t, qrBegin, http.StatusOK, "qr begin")
	deviceCode := str(qrBegin.body, "device_code")

	// Advance mock past the initial pending hit so all concurrent polls receive approval.
	fakeFeishu.mu.Lock()
	fakeFeishu.qrPollHit = 1
	fakeFeishu.mu.Unlock()

	const workers = 4
	results := make([]response, workers)
	start := make(chan struct{})
	var wg sync.WaitGroup
	wg.Add(workers)
	for i := 0; i < workers; i++ {
		idx := i
		go func() {
			defer wg.Done()
			<-start
			results[idx] = env.request(http.MethodPost, "/api/v1/workspaces/"+ws+"/agents/"+agentID+"/integrations/feishu/qr/poll", token, map[string]any{
				"region":      "feishu",
				"device_code": deviceCode,
				"name":        "QR Feishu Bot",
			})
		}()
	}
	close(start)
	wg.Wait()

	var sharedID string
	for i, res := range results {
		expectStatus(t, res, http.StatusOK, "concurrent qr poll")
		if str(res.body, "status") != "approved" {
			t.Fatalf("worker %d status = %q, want approved", i, str(res.body, "status"))
		}
		intg, _ := res.body["integration"].(map[string]any)
		id := str(intg, "id")
		if id == "" {
			t.Fatalf("worker %d missing integration id: %s", i, res.raw)
		}
		if sharedID == "" {
			sharedID = id
		} else if id != sharedID {
			t.Fatalf("worker %d created duplicate integration %q, want %q", i, id, sharedID)
		}
	}

	listResp := env.request(http.MethodGet, "/api/v1/workspaces/"+ws+"/agents/"+agentID+"/integrations", token, nil)
	expectStatus(t, listResp, http.StatusOK, "list integrations after concurrent polls")
	if items, _ := listResp.body["items"].([]any); len(items) != 1 {
		t.Fatalf("expected exactly 1 integration after %d concurrent polls, got %d: %s", workers, len(items), listResp.raw)
	}
}

func encryptFeishuTestPayload(t *testing.T, encryptKey string, payload any) []byte {
	t.Helper()
	plain, err := json.Marshal(payload)
	if err != nil {
		t.Fatalf("marshal plaintext: %v", err)
	}
	key := sha256.Sum256([]byte(encryptKey))
	block, err := aes.NewCipher(key[:])
	if err != nil {
		t.Fatalf("aes cipher: %v", err)
	}
	pad := aes.BlockSize - (len(plain) % aes.BlockSize)
	padded := append(append([]byte{}, plain...), bytes.Repeat([]byte{byte(pad)}, pad)...)
	iv := bytes.Repeat([]byte{0x11}, aes.BlockSize)
	ciphertext := make([]byte, len(padded))
	cipher.NewCBCEncrypter(block, iv).CryptBlocks(ciphertext, padded)
	encoded := base64.StdEncoding.EncodeToString(append(iv, ciphertext...))
	body, err := json.Marshal(map[string]string{"encrypt": encoded})
	if err != nil {
		t.Fatalf("marshal encrypted body: %v", err)
	}
	return body
}

func signFeishuTestCallback(encryptKey, ts, nonce string, rawBody []byte) string {
	h := sha256.New()
	h.Write([]byte(ts))
	h.Write([]byte(nonce))
	h.Write([]byte(encryptKey))
	h.Write(rawBody)
	return hex.EncodeToString(h.Sum(nil))
}

func postRawFeishuCallback(t *testing.T, url string, rawBody []byte, headers map[string]string) *http.Response {
	t.Helper()
	req, err := http.NewRequest(http.MethodPost, url, bytes.NewReader(rawBody))
	if err != nil {
		t.Fatalf("new request: %v", err)
	}
	req.Header.Set("Content-Type", "application/json")
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("do callback request: %v", err)
	}
	return resp
}
