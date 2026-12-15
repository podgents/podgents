package httpapi_test

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/podgents/podgents/server/internal/agent"
	"github.com/podgents/podgents/server/internal/app"
	"github.com/podgents/podgents/server/internal/auth"
	"github.com/podgents/podgents/server/internal/config"
	"github.com/podgents/podgents/server/internal/connection"
	"github.com/podgents/podgents/server/internal/events"
	"github.com/podgents/podgents/server/internal/field"
	"github.com/podgents/podgents/server/internal/file"
	"github.com/podgents/podgents/server/internal/httpapi"
	"github.com/podgents/podgents/server/internal/idempotency"
	"github.com/podgents/podgents/server/internal/identity"
	"github.com/podgents/podgents/server/internal/infra"
	"github.com/podgents/podgents/server/internal/logstore"
	"github.com/podgents/podgents/server/internal/machine"
	"github.com/podgents/podgents/server/internal/pgtest"
	"github.com/podgents/podgents/server/internal/release"
	runsvc "github.com/podgents/podgents/server/internal/run"
	"github.com/podgents/podgents/server/internal/skill"
	"github.com/podgents/podgents/server/internal/stats"
	"github.com/podgents/podgents/server/internal/store"
	"github.com/podgents/podgents/server/internal/team"
	"github.com/podgents/podgents/server/internal/topic"
	"github.com/podgents/podgents/server/internal/vault"
)

type t13Env struct {
	*t02Env
	machines *machine.Service
	infra    *infra.Service
	apps     *app.Service
	topics   *topic.Service
	releases *release.Service
	logStore *logstore.PGStore
}

func newT13Env(t *testing.T) *t13Env {
	t.Helper()
	return newAppEnv(t, "podgents_t13_it")
}

// newAppEnv builds the integration test environment for app delivery; the schema name isolates tests.
func newAppEnv(t *testing.T, schema string) *t13Env {
	t.Helper()
	dsn := pgtest.DSN(t, schema)
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	t.Cleanup(cancel)

	admin, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Fatalf("connect admin pool: %v", err)
	}
	if _, err := admin.Exec(ctx, "DROP SCHEMA IF EXISTS "+schema+" CASCADE"); err != nil {
		t.Fatalf("drop test schema: %v", err)
	}
	if _, err := admin.Exec(ctx, "CREATE SCHEMA "+schema); err != nil {
		t.Fatalf("create test schema: %v", err)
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
		t.Fatalf("connect test pool: %v", err)
	}
	t.Cleanup(pool.Close)
	db := store.New(pool)
	if _, err := db.MigrateUp(ctx); err != nil {
		t.Fatalf("migrate test schema: %v", err)
	}

	cfg := config.Default()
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
	identityService := identity.New(pool, cfg.Auth, cfg.I18N.Locales, cfg.I18N.DefaultLocale)
	machineService := machine.New(pool, machine.Options{
		Installer: testInstaller(t, cfg), ConnectTokenTTL: 30 * time.Minute,
		HeartbeatInterval: 30 * time.Second, OfflineAfter: 90 * time.Second,
	})
	logBuffer := &syncBuffer{}
	logger := slog.New(slog.NewTextHandler(logBuffer, &slog.HandlerOptions{Level: slog.LevelDebug}))
	publisher := &events.Publisher{Journal: db, Hub: events.NewHub()}
	infraService := infra.New(pool, secretVault, infra.Options{})
	skillService := skill.New(pool)
	agentService := agent.New(pool, secretVault, skillService, publisher, agent.Options{Logger: logger})
	topicService := topic.New(pool, agentService, publisher, topic.Options{Logger: logger})
	appService := app.New(pool, secretVault, publisher, machineService, infraService, app.Options{Logger: logger})
	topicService.Projects().SetAppDirectory(appService)
	infraService.SetAppValidator(appService)
	releaseService := release.New(pool, publisher, appService, infraService, release.Options{
		Logger: logger, RolloutTimeout: 2 * time.Second, RolloutPollInterval: 10 * time.Millisecond,
		MaxLogLines: 50, HealthWindow: 3 * time.Second, PostNotice: topicService.PostSystemNoticeOnce,
	})
	infraService.SetDeployTargets(releaseService)
	// Release operation origin is traceable to agent runs; use the real run scheduler and run IDs to verify attribution.
	runService := runsvc.New(pool, topicService, agentService, publisher, runsvc.Options{
		Logger: logger, RetryMaxAttempts: 2, HeartbeatTimeout: 45 * time.Second,
		ContextBudgetTokens: 12000, RetryBackoffBase: time.Millisecond,
	})
	agentService.SetRunVisibility(topicService.NewRunVisibility(runService))

	reapers := team.NewRegistry(team.CoreReaper{}, machine.Reaper{}, agent.Reaper{}, topic.Reaper{},
		runsvc.Reaper{}, infra.Reaper{}, app.Reaper{})
	teamService := team.New(pool, time.Hour, reapers)
	teamService.SetBlobCleaner(fileService)

	server := httpapi.New(cfg, db, events.NewHub(), auth.Chain{identityService}, logger)
	server.Identity = identityService
	server.Team = teamService
	server.Files = fileService
	server.Fields = field.New(pool)
	server.Connections = connection.New(pool, secretVault)
	server.Machines = machineService
	server.Agents = agentService
	server.Skills = skillService
	server.Topics = topicService
	server.Infra = infraService
	pgLogs := logstore.NewPGStore(pool, nil)
	appService.SetLogStore(pgLogs)
	appService.SetDeployReleaseFunc(releaseService.DeployFromAppDeploy)
	server.App = appService
	server.Release = releaseService
	server.LogStore = pgLogs
	server.Runs = runService
	// Stats reads existing fact tables only; wire the same services as production here.
	server.Stats = stats.New(pool, stats.Options{
		OfflineAfter: 90 * time.Second, InstanceStaleAfter: 15 * time.Minute,
		// Same threshold as production (4 sampling periods). CPU/memory use the metrics read path;
		// unreachable target clusters are recorded as missing, not zero.
		ResourceSampleTTL: 60 * time.Second,
		SampleResources: func(ctx context.Context, target stats.SampleTarget) (stats.ResourceSample, error) {
			usage, err := releaseService.SampleResourceUsage(ctx, target.WorkspaceID,
				target.AppID, target.EnvironmentID, target.ClusterID)
			if err != nil {
				return stats.ResourceSample{}, err
			}
			return stats.ResourceSample{
				CPUMillicores: usage.CPUMillicores, MemoryBytes: usage.MemoryBytes,
				Pods: usage.Pods, SampledAt: usage.SampledAt, MissingReason: usage.MissingReason,
			}, nil
		},
	})
	server.Idempotency = idempotency.New(pool, 24*time.Hour)
	httpServer := httptest.NewServer(server.Routes())
	t.Cleanup(httpServer.Close)

	return &t13Env{
		t02Env: &t02Env{t: t, server: httpServer, pool: pool, store: db, identity: identityService,
			filesDir: filesDir, logs: logBuffer},
		machines: machineService,
		infra:    infraService,
		apps:     appService,
		topics:   topicService,
		releases: releaseService,
		logStore: pgLogs,
	}
}

func (e *t13Env) bootstrap(name string) (string, string, string) {
	e.t.Helper()
	registered := e.request(http.MethodPost, "/api/v1/auth/register", "",
		authBody("owner"+name+"@example.dev", "correct horse battery", "Owner"))
	expectStatus(e.t, registered, http.StatusCreated, "register owner")
	token := str(registered.body, "token")
	user := registered.body["user"].(map[string]any)
	workspace := e.request(http.MethodPost, "/api/v1/workspaces", token, map[string]any{"name": name})
	expectStatus(e.t, workspace, http.StatusCreated, "create workspace")
	return token, str(workspace.body, "id"), str(user, "id")
}

func (e *t13Env) enrollMachine(workspaceID, token, name string) (string, string) {
	e.t.Helper()
	connect := e.request(http.MethodPost, "/api/v1/workspaces/"+workspaceID+"/machines/connect-tokens", token, nil)
	expectStatus(e.t, connect, http.StatusCreated, "create connect token")
	enrolled := e.request(http.MethodPost, "/api/v1/machines/enroll", "", map[string]any{
		"token": str(connect.body, "token"), "name": name, "os": "linux", "arch": "amd64",
		"daemon_version": "0.1.0", "capacity": 1,
	})
	expectStatus(e.t, enrolled, http.StatusCreated, "enroll machine")
	heartbeat := e.request(http.MethodPost, "/api/v1/machines/heartbeat", str(enrolled.body, "machine_token"),
		map[string]any{"daemon_version": "0.1.0", "daemon_state": "online", "capacity": 1, "tools": []any{}})
	expectStatus(e.t, heartbeat, http.StatusOK, "machine heartbeat")
	return str(enrolled.body, "machine_id"), str(enrolled.body, "machine_token")
}

func (e *t13Env) adoptCluster(token, workspaceID, name string, fake *fakeKube) string {
	e.t.Helper()
	adopted := e.request(http.MethodPost, "/api/v1/workspaces/"+workspaceID+"/clusters", token, map[string]any{
		"source": "adopted", "name": name, "api_server": fake.server.URL, "credential": "test-cluster-token",
	})
	expectStatus(e.t, adopted, http.StatusCreated, "adopt cluster")
	return clusterIDOf(adopted)
}

func (e *t13Env) createEnvironment(token, workspaceID, name string, clusterIDs ...string) string {
	e.t.Helper()
	clusters := make([]any, 0, len(clusterIDs))
	for _, id := range clusterIDs {
		clusters = append(clusters, map[string]any{"cluster_id": id})
	}
	created := e.request(http.MethodPost, "/api/v1/workspaces/"+workspaceID+"/environments", token,
		map[string]any{"name": name, "description": "test", "clusters": clusters})
	expectStatus(e.t, created, http.StatusCreated, "create environment")
	return str(created.body, "id")
}

func (e *t13Env) createGitApp(token, workspaceID, name string) response {
	e.t.Helper()
	return e.request(http.MethodPost, "/api/v1/workspaces/"+workspaceID+"/apps", token, map[string]any{
		"name": name, "description": "checkout service", "source": "git", "service_port": 8080,
		"git": map[string]any{
			"repository":       "https://git.example.dev/pay/checkout.git",
			"branch":           "main",
			"dockerfile_path":  "deploy/Dockerfile",
			"context_dir":      ".",
			"image_repository": "registry.example.dev/pay/checkout",
		},
	})
}

func (e *t13Env) setBuildTarget(token, workspaceID, strategy string, machineIDs ...string) response {
	e.t.Helper()
	ids := machineIDs
	if ids == nil {
		ids = []string{}
	}
	body := map[string]any{"machine_ids": ids}
	if strategy != "" {
		body["strategy"] = strategy
	}
	return e.request(http.MethodPut, "/api/v1/workspaces/"+workspaceID+"/build-target", token, body)
}

// buildTargetMachineIDs reads the configured machine ids in scheduling order.
func buildTargetMachineIDs(body map[string]any) []string {
	items, _ := body["machines"].([]any)
	out := make([]string, 0, len(items))
	for _, item := range items {
		if machine, ok := item.(map[string]any); ok {
			out = append(out, str(machine, "machine_id"))
		}
	}
	return out
}

// claimBuild claims a build with the machine credential.
func (e *t13Env) claimBuild(machineToken string) map[string]any {
	e.t.Helper()
	claimed := e.request(http.MethodPost, "/api/v1/machines/app-builds/claim", machineToken, map[string]any{})
	expectStatus(e.t, claimed, http.StatusOK, "claim build")
	build, _ := claimed.body["build"].(map[string]any)
	return build
}

func (e *t13Env) reportBuild(buildID, machineToken string, body map[string]any) response {
	e.t.Helper()
	return e.request(http.MethodPost, "/api/v1/machines/app-builds/"+buildID+"/result", machineToken, body)
}

func (e *t13Env) reportProgress(buildID, machineToken string, body map[string]any) response {
	e.t.Helper()
	return e.request(http.MethodPost, "/api/v1/machines/app-builds/"+buildID+"/progress", machineToken, body)
}

func findSecret(t *testing.T, body map[string]any, key string) map[string]any {
	t.Helper()
	item := findSecretOptional(body, key)
	if item == nil {
		t.Fatalf("secret %q missing from %v", key, body["secrets"])
	}
	return item
}

func findSecretOptional(body map[string]any, key string) map[string]any {
	items, _ := body["secrets"].([]any)
	for _, item := range items {
		entry, _ := item.(map[string]any)
		if entry != nil && entry["key"] == key {
			return entry
		}
	}
	return nil
}

func secretClearedAt(t *testing.T, env *t13Env, workspaceID, secretID string) *time.Time {
	t.Helper()
	var clearedAt *time.Time
	if err := env.pool.QueryRow(context.Background(), `
		SELECT cleared_at FROM secrets WHERE workspace_id = $1 AND id = $2`,
		workspaceID, secretID).Scan(&clearedAt); err != nil {
		t.Fatalf("query secret %s: %v", secretID, err)
	}
	return clearedAt
}

const t13Digest = "sha256:8f3a2c1d4e5f60718f3a2c1d4e5f60718f3a2c1d4e5f60718f3a2c1d4e5f6071"
const t13Commit = "8f3a2c1d4e5f60718293a4b5c6d7e8f901234567"

// TestAppLifecycleAndAuthorization covers unique names, ownership, projects, initial grants, and unauthorized access.
func TestAppLifecycleAndAuthorization(t *testing.T) {
	env := newT13Env(t)
	ownerToken, workspaceID, ownerID := env.bootstrap("apps")

	ownerProject := env.request(http.MethodPost, "/api/v1/workspaces/"+workspaceID+"/projects", ownerToken,
		map[string]any{"name": "管理员项目", "description": "owner project"})
	expectStatus(t, ownerProject, http.StatusCreated, "create owner project")
	ownerProjectID := str(ownerProject.body, "id")

	// Invite a member; members who create apps automatically receive app grants.
	second := env.request(http.MethodPost, "/api/v1/auth/register", "",
		authBody("member@example.dev", "correct horse battery", "Member"))
	expectStatus(t, second, http.StatusCreated, "register member")
	memberToken := str(second.body, "token")
	memberID := str(second.body["user"].(map[string]any), "id")
	invitation := env.request(http.MethodPost, "/api/v1/workspaces/"+workspaceID+"/invitations", ownerToken,
		map[string]any{"email": "member@example.dev", "role": "member"})
	expectStatus(t, invitation, http.StatusCreated, "invite member")
	accepted := env.request(http.MethodPost, "/api/v1/auth/invitations/accept", memberToken,
		map[string]any{"token": str(invitation.body, "token")})
	expectStatus(t, accepted, http.StatusCreated, "accept invitation")

	// Members cannot attach a new app to a project they do not manage.
	unmanagedAttach := env.request(http.MethodPost, "/api/v1/workspaces/"+workspaceID+"/apps", memberToken, map[string]any{
		"name": "unmanaged-attach", "source": "git", "project_ids": []string{ownerProjectID},
		"git": map[string]any{
			"repository": "https://git.example.dev/pay/checkout.git", "branch": "main",
			"dockerfile_path": "Dockerfile", "context_dir": ".", "image_repository": "registry.example.dev/pay/checkout",
		},
	})
	expectStatus(t, unmanagedAttach, http.StatusForbidden, "member cannot attach app to another user's project")

	project := env.request(http.MethodPost, "/api/v1/workspaces/"+workspaceID+"/projects", memberToken,
		map[string]any{"name": "结算中心", "description": "billing"})
	expectStatus(t, project, http.StatusCreated, "member creates own project")
	projectID := str(project.body, "id")

	created := env.request(http.MethodPost, "/api/v1/workspaces/"+workspaceID+"/apps", memberToken, map[string]any{
		"name": "checkout-api", "description": "结算服务", "source": "git", "service_port": 8080,
		"project_ids": []string{projectID},
		"git": map[string]any{
			"repository": "https://git.example.dev/pay/checkout.git", "branch": "main",
			"dockerfile_path": "Dockerfile", "context_dir": ".", "image_repository": "registry.example.dev/pay/checkout",
		},
	})
	expectStatus(t, created, http.StatusCreated, "member creates app")
	appID := str(created.body, "id")
	if str(created.body, "owner_id") != memberID {
		t.Fatalf("owner_id = %s, want creator %s", str(created.body, "owner_id"), memberID)
	}
	if projects, _ := created.body["project_ids"].([]any); len(projects) != 1 || projects[0] != projectID {
		t.Fatalf("project_ids = %v, want [%s]", created.body["project_ids"], projectID)
	}
	// The creator receives an app grant.
	me := env.request(http.MethodGet, "/api/v1/workspaces/"+workspaceID+"/members", ownerToken, nil)
	if !strings.Contains(string(me.raw), appID) {
		t.Fatalf("creator must receive app grant, members = %s", me.raw)
	}

	duplicate := env.request(http.MethodPost, "/api/v1/workspaces/"+workspaceID+"/apps", memberToken, map[string]any{
		"name": "Checkout-API", "source": "git",
		"git": map[string]any{
			"repository": "https://git.example.dev/other.git", "branch": "main",
			"dockerfile_path": "Dockerfile", "context_dir": ".", "image_repository": "registry.example.dev/other",
		},
	})
	expectStatus(t, duplicate, http.StatusConflict, "duplicate app name")
	expectCode(t, duplicate, "conflict", "duplicate app name")

	invalidPort := env.request(http.MethodPost, "/api/v1/workspaces/"+workspaceID+"/apps", memberToken, map[string]any{
		"name": "bad-port", "source": "git", "service_port": 70000,
		"git": map[string]any{
			"repository": "https://git.example.dev/x.git", "branch": "main",
			"dockerfile_path": "Dockerfile", "context_dir": ".", "image_repository": "registry.example.dev/x",
		},
	})
	expectStatus(t, invalidPort, http.StatusBadRequest, "invalid port")
	if strings.Contains(string(invalidPort.raw), appID) {
		t.Fatal("failed create must not produce a half-written app")
	}

	// Cross-workspace owners: a user from another workspace cannot own an app here.
	otherToken, otherWorkspaceID, otherUserID := env.bootstrap("otherapps")
	_ = otherWorkspaceID
	_ = otherToken
	crossOwner := env.request(http.MethodPost, "/api/v1/workspaces/"+workspaceID+"/apps", memberToken, map[string]any{
		"name": "cross-owner", "source": "git", "owner_id": otherUserID,
		"git": map[string]any{
			"repository": "https://git.example.dev/x.git", "branch": "main",
			"dockerfile_path": "Dockerfile", "context_dir": ".", "image_repository": "registry.example.dev/x",
		},
	})
	expectStatus(t, crossOwner, http.StatusBadRequest, "cross workspace owner")

	// Path traversal is rejected at app creation.
	traversal := env.request(http.MethodPost, "/api/v1/workspaces/"+workspaceID+"/apps", memberToken, map[string]any{
		"name": "traversal", "source": "git",
		"git": map[string]any{
			"repository": "https://git.example.dev/x.git", "branch": "main",
			"dockerfile_path": "../../etc/passwd", "context_dir": ".",
			"image_repository": "registry.example.dev/x",
		},
	})
	expectStatus(t, traversal, http.StatusBadRequest, "path traversal")

	// Members without grants cannot read or link the app.
	third := env.request(http.MethodPost, "/api/v1/auth/register", "",
		authBody("outsider@example.dev", "correct horse battery", "Outsider"))
	expectStatus(t, third, http.StatusCreated, "register outsider")
	thirdToken := str(third.body, "token")
	inviteThird := env.request(http.MethodPost, "/api/v1/workspaces/"+workspaceID+"/invitations", ownerToken,
		map[string]any{"email": "outsider@example.dev", "role": "member"})
	expectStatus(t, inviteThird, http.StatusCreated, "invite outsider")
	acceptThird := env.request(http.MethodPost, "/api/v1/auth/invitations/accept", thirdToken,
		map[string]any{"token": str(inviteThird.body, "token")})
	expectStatus(t, acceptThird, http.StatusCreated, "accept outsider")

	denied := env.request(http.MethodGet, "/api/v1/workspaces/"+workspaceID+"/apps/"+appID, thirdToken, nil)
	expectStatus(t, denied, http.StatusForbidden, "unauthorized app read")
	expectCode(t, denied, "app_not_authorized", "unauthorized app read")
	listed := env.request(http.MethodGet, "/api/v1/workspaces/"+workspaceID+"/apps", thirdToken, nil)
	expectStatus(t, listed, http.StatusOK, "list apps for member without grants")
	var listedApps []map[string]any
	if err := json.Unmarshal(listed.raw, &listedApps); err != nil {
		t.Fatal(err)
	}
	if len(listedApps) != 0 {
		t.Fatalf("member without grants must not see apps, got %d", len(listedApps))
	}
	adminList := env.request(http.MethodGet, "/api/v1/workspaces/"+workspaceID+"/apps", ownerToken, nil)
	expectStatus(t, adminList, http.StatusOK, "admin lists apps")
	if !strings.Contains(string(adminList.raw), appID) {
		t.Fatalf("admin must see all apps: %s", adminList.raw)
	}

	// Project linking requires both project management permission and app authorization.
	linked := env.request(http.MethodPut, "/api/v1/workspaces/"+workspaceID+"/projects/"+projectID+"/apps/"+appID,
		memberToken, nil)
	expectStatus(t, linked, http.StatusOK, "link app to own project")
	deniedProjectLink := env.request(http.MethodPut, "/api/v1/workspaces/"+workspaceID+"/projects/"+projectID+"/apps/"+appID,
		thirdToken, nil)
	expectStatus(t, deniedProjectLink, http.StatusForbidden, "outsider cannot mutate another user's project")
	thirdProject := env.request(http.MethodPost, "/api/v1/workspaces/"+workspaceID+"/projects", thirdToken,
		map[string]any{"name": "外人项目"})
	expectStatus(t, thirdProject, http.StatusCreated, "outsider creates own project")
	deniedLink := env.request(http.MethodPut, "/api/v1/workspaces/"+workspaceID+"/projects/"+str(thirdProject.body, "id")+"/apps/"+appID,
		thirdToken, nil)
	expectCode(t, deniedLink, "app_not_authorized", "outsider links unauthorized app to own project")

	// Owner updates: stale versions return precondition_failed; the current version succeeds.
	current := env.request(http.MethodGet, "/api/v1/workspaces/"+workspaceID+"/apps/"+appID, ownerToken, nil)
	expectStatus(t, current, http.StatusOK, "get app")
	// Missing If-Match skips optimistic concurrency checks; only an explicit wrong version is rejected.
	wrongVersion := env.requestWithHeaders(http.MethodPatch, "/api/v1/workspaces/"+workspaceID+"/apps/"+appID,
		ownerToken, map[string]any{"description": "new"}, map[string]string{"If-Match": "99"})
	expectStatus(t, wrongVersion, http.StatusPreconditionFailed, "stale If-Match")
	updated := env.requestWithHeaders(http.MethodPatch, "/api/v1/workspaces/"+workspaceID+"/apps/"+appID,
		ownerToken, map[string]any{"description": "更新后的说明"}, map[string]string{"If-Match": "1"})
	expectStatus(t, updated, http.StatusOK, "owner updates app")
	if str(updated.body, "description") != "更新后的说明" {
		t.Fatalf("description not saved: %s", updated.raw)
	}
	outsiderUpdate := env.request(http.MethodPatch, "/api/v1/workspaces/"+workspaceID+"/apps/"+appID, thirdToken,
		map[string]any{"description": "hijack"})
	expectCode(t, outsiderUpdate, "app_not_authorized", "outsider updates app")

	_ = ownerID
}

// TestBuildPipeline covers source builds, image resolution, failed builds without versions, retries, and pinned commits.
func TestBuildPipeline(t *testing.T) {
	env := newT13Env(t)
	ownerToken, workspaceID, _ := env.bootstrap("builds")
	machineID, machineToken := env.enrollMachine(workspaceID, ownerToken, "build-01")
	fake := newFakeKube(t)
	fake.allowAllRequired()
	clusterID := env.adoptCluster(ownerToken, workspaceID, "hz-c1", fake)
	env.createEnvironment(ownerToken, workspaceID, "staging", clusterID)

	target := env.setBuildTarget(ownerToken, workspaceID, "", machineID)
	expectStatus(t, target, http.StatusOK, "set build target")
	if ids := buildTargetMachineIDs(target.body); len(ids) != 1 || ids[0] != machineID {
		t.Fatalf("build target = %s", target.raw)
	}

	created := env.createGitApp(ownerToken, workspaceID, "checkout-api")
	expectStatus(t, created, http.StatusCreated, "create git app")
	appID := str(created.body, "id")

	// Without a commit, the executor resolves and pins it after queueing.
	queued := env.request(http.MethodPost, "/api/v1/workspaces/"+workspaceID+"/apps/"+appID+"/builds",
		ownerToken, map[string]any{})
	expectStatus(t, queued, http.StatusAccepted, "queue build")
	buildID := str(queued.body, "id")
	if str(queued.body, "state") != "queued" {
		t.Fatalf("new build state = %s", queued.raw)
	}

	claimed := env.claimBuild(machineToken)
	if claimed == nil || str(claimed, "build_id") != buildID {
		t.Fatalf("claimed build = %v, want %s", claimed, buildID)
	}
	if str(claimed, "kind") != "build" {
		t.Fatalf("claimed kind = %s", str(claimed, "kind"))
	}
	progress := env.reportProgress(buildID, machineToken, map[string]any{
		"stage": "resolving", "message": "commit_pinned", "attributes": map[string]any{"commit_sha": t13Commit},
	})
	expectStatus(t, progress, http.StatusNoContent, "report resolving")
	changed := env.reportProgress(buildID, machineToken, map[string]any{
		"stage": "building", "message": "docker build", "attributes": map[string]any{"commit_sha": "deadbeefdeadbeef"},
	})
	expectCode(t, changed, "conflict", "commit cannot change after pinning")

	result := env.reportBuild(buildID, machineToken, map[string]any{
		"state": "succeeded", "stage": "succeeded", "commit_sha": t13Commit,
		"image_digest": t13Digest, "architecture": "amd64", "os": "linux",
	})
	expectStatus(t, result, http.StatusOK, "report build success")
	if str(result.body, "state") != "succeeded" {
		t.Fatalf("build state = %s", result.raw)
	}
	versionID := str(result.body, "app_version_id")
	if versionID == "" {
		t.Fatalf("successful build must produce a version: %s", result.raw)
	}
	version := env.request(http.MethodGet, "/api/v1/workspaces/"+workspaceID+"/apps/"+appID+"/versions/"+versionID,
		ownerToken, nil)
	expectStatus(t, version, http.StatusOK, "get version")
	if str(version.body, "commit_sha") != t13Commit || str(version.body, "image_digest") != t13Digest {
		t.Fatalf("version content = %s", version.raw)
	}
	if !strings.HasSuffix(str(version.body, "image_ref"), "@"+t13Digest) {
		t.Fatalf("image_ref must pin digest: %s", version.raw)
	}
	if strings.Contains(string(version.raw), "registry.example.dev/pay/checkout:") {
		t.Fatalf("image_ref must not be a mutable tag: %s", version.raw)
	}

	// Repeating the same terminal state is idempotent and does not create another version.
	replay := env.reportBuild(buildID, machineToken, map[string]any{"state": "succeeded", "image_digest": t13Digest})
	expectStatus(t, replay, http.StatusOK, "idempotent result replay")
	versions := env.request(http.MethodGet, "/api/v1/workspaces/"+workspaceID+"/apps/"+appID+"/versions",
		ownerToken, nil)
	var versionList []map[string]any
	if err := json.Unmarshal(versions.raw, &versionList); err != nil {
		t.Fatal(err)
	}
	if len(versionList) != 1 {
		t.Fatalf("versions = %d, want 1", len(versionList))
	}

	// Failed builds include a stage and reason and produce no version.
	second := env.request(http.MethodPost, "/api/v1/workspaces/"+workspaceID+"/apps/"+appID+"/builds",
		ownerToken, map[string]any{"commit": t13Commit})
	expectStatus(t, second, http.StatusAccepted, "queue second build")
	secondID := str(second.body, "id")
	if str(second.body, "commit_sha") != t13Commit {
		t.Fatalf("explicit commit must be pinned at enqueue: %s", second.raw)
	}
	env.claimBuild(machineToken)
	failed := env.reportBuild(secondID, machineToken, map[string]any{
		"state": "failed", "stage": "building", "message": "构建命令失败",
		"error": map[string]any{"stage": "building", "code": "build_failed", "message": "构建命令失败"},
	})
	expectStatus(t, failed, http.StatusOK, "report build failure")
	if str(failed.body, "state") != "failed" || str(failed.body, "app_version_id") != "" {
		t.Fatalf("failed build must not have a version: %s", failed.raw)
	}
	afterFailure := env.request(http.MethodGet, "/api/v1/workspaces/"+workspaceID+"/apps/"+appID+"/versions",
		ownerToken, nil)
	var afterFailureList []map[string]any
	if err := json.Unmarshal(afterFailure.raw, &afterFailureList); err != nil {
		t.Fatal(err)
	}
	if len(afterFailureList) != 1 {
		t.Fatalf("failed build produced a version: %d", len(afterFailureList))
	}

	// Retries reuse the same parameter snapshot and link to the original build.
	retried := env.request(http.MethodPost,
		"/api/v1/workspaces/"+workspaceID+"/apps/"+appID+"/builds/"+secondID+"/retry", ownerToken, nil)
	expectStatus(t, retried, http.StatusAccepted, "retry build")
	if str(retried.body, "retry_of_build_id") != secondID || int(retried.body["attempt"].(float64)) != 2 {
		t.Fatalf("retry relationship = %s", retried.raw)
	}
	retriedID := str(retried.body, "id")
	claimedRetry := env.claimBuild(machineToken)
	if str(claimedRetry, "build_id") != retriedID {
		t.Fatalf("claimed retry = %v", claimedRetry)
	}
	success := env.reportBuild(retriedID, machineToken, map[string]any{
		"state": "succeeded", "image_digest": t13Digest, "commit_sha": t13Commit,
	})
	expectStatus(t, success, http.StatusOK, "retry succeeds")
	if str(success.body, "app_version_id") == "" {
		t.Fatalf("retry success must produce a version: %s", success.raw)
	}

	// A success report without a digest must not create a version.
	third := env.request(http.MethodPost, "/api/v1/workspaces/"+workspaceID+"/apps/"+appID+"/builds",
		ownerToken, map[string]any{})
	expectStatus(t, third, http.StatusAccepted, "queue third build")
	thirdID := str(third.body, "id")
	env.claimBuild(machineToken)
	noDigest := env.reportBuild(thirdID, machineToken, map[string]any{"state": "succeeded", "commit_sha": t13Commit})
	expectStatus(t, noDigest, http.StatusOK, "succeeded without digest")
	if str(noDigest.body, "state") != "failed" {
		t.Fatalf("missing digest must fail the build: %s", noDigest.raw)
	}
	errorInfo, _ := noDigest.body["error"].(map[string]any)
	if str(errorInfo, "code") != "artifact_digest_missing" {
		t.Fatalf("error = %v", noDigest.body["error"])
	}

	// Expired leases are marked unknown and produce no version.
	fourth := env.request(http.MethodPost, "/api/v1/workspaces/"+workspaceID+"/apps/"+appID+"/builds",
		ownerToken, map[string]any{})
	expectStatus(t, fourth, http.StatusAccepted, "queue fourth build")
	fourthID := str(fourth.body, "id")
	env.claimBuild(machineToken)
	if _, err := env.pool.Exec(context.Background(), `
		UPDATE app_builds SET lease_expires_at = now() - interval '1 minute' WHERE id = $1`, fourthID); err != nil {
		t.Fatal(err)
	}
	// The next claim reclaims expired leases before claiming a new job; none is available here.
	env.claimBuild(machineToken)
	expired := env.request(http.MethodGet, "/api/v1/workspaces/"+workspaceID+"/apps/"+appID+"/builds/"+fourthID,
		ownerToken, nil)
	expectStatus(t, expired, http.StatusOK, "get expired build")
	if str(expired.body, "state") != "unknown" || str(expired.body, "app_version_id") != "" {
		t.Fatalf("expired build = %s", expired.raw)
	}

	// A queued build may become unclaimable when the build target changes; retry cancels it and requeues for the current target.
	queuedStuck := env.request(http.MethodPost, "/api/v1/workspaces/"+workspaceID+"/apps/"+appID+"/builds",
		ownerToken, map[string]any{})
	expectStatus(t, queuedStuck, http.StatusAccepted, "queue stuck build")
	stuckID := str(queuedStuck.body, "id")
	requeued := env.request(http.MethodPost,
		"/api/v1/workspaces/"+workspaceID+"/apps/"+appID+"/builds/"+stuckID+"/retry", ownerToken, nil)
	expectStatus(t, requeued, http.StatusAccepted, "retry queued build")
	if str(requeued.body, "retry_of_build_id") != stuckID {
		t.Fatalf("retry relationship = %s", requeued.raw)
	}
	original := env.request(http.MethodGet,
		"/api/v1/workspaces/"+workspaceID+"/apps/"+appID+"/builds/"+stuckID, ownerToken, nil)
	expectStatus(t, original, http.StatusOK, "get original queued build")
	if str(original.body, "state") != "cancelled" {
		t.Fatalf("original queued build must be cancelled, got %s", original.raw)
	}
	// Drain the queue: claim the requeued build and fail it so later cases only handle image resolution.
	requeuedClaim := env.claimBuild(machineToken)
	expectStatus(t, env.reportBuild(str(requeuedClaim, "build_id"), machineToken, map[string]any{
		"state": "failed", "stage": "building", "message": "stop",
	}), http.StatusOK, "fail requeued build")

	// Existing image: skip source build and pin the digest and architecture.
	imageApp := env.request(http.MethodPost, "/api/v1/workspaces/"+workspaceID+"/apps", ownerToken, map[string]any{
		"name": "payment-gw", "source": "image", "service_port": 9000,
		"image": map[string]any{"reference": "registry.example.dev/pay/payment-gw:latest", "platform": "linux/amd64"},
	})
	expectStatus(t, imageApp, http.StatusCreated, "create image app")
	imageAppID := str(imageApp.body, "id")
	imageBuild := env.request(http.MethodPost, "/api/v1/workspaces/"+workspaceID+"/apps/"+imageAppID+"/builds",
		ownerToken, map[string]any{})
	expectStatus(t, imageBuild, http.StatusAccepted, "queue image resolve")
	if str(imageBuild.body, "kind") != "image" {
		t.Fatalf("image build kind = %s", imageBuild.raw)
	}
	imageBuildID := str(imageBuild.body, "id")
	claimedImage := env.claimBuild(machineToken)
	if str(claimedImage, "build_id") != imageBuildID {
		t.Fatalf("claimed image build = %v", claimedImage)
	}
	imageResult := env.reportBuild(imageBuildID, machineToken, map[string]any{
		"state": "succeeded", "image_digest": t13Digest, "architecture": "amd64", "os": "linux",
	})
	expectStatus(t, imageResult, http.StatusOK, "image resolve result")
	imageVersionID := str(imageResult.body, "app_version_id")
	if imageVersionID == "" {
		t.Fatalf("image resolve must produce a version: %s", imageResult.raw)
	}
	imageVersion := env.request(http.MethodGet,
		"/api/v1/workspaces/"+workspaceID+"/apps/"+imageAppID+"/versions/"+imageVersionID, ownerToken, nil)
	expectStatus(t, imageVersion, http.StatusOK, "get image version")
	if str(imageVersion.body, "source") != "image" {
		t.Fatalf("image version source = %s", imageVersion.raw)
	}
	if str(imageVersion.body, "image_ref") != "registry.example.dev/pay/payment-gw@"+t13Digest {
		t.Fatalf("image_ref = %s", str(imageVersion.body, "image_ref"))
	}
}

// TestEnvConfigAndSecrets covers config versions, save-only, pending state, and secret keep/set/clear.
func TestEnvConfigAndSecrets(t *testing.T) {
	env := newT13Env(t)
	ownerToken, workspaceID, ownerID := env.bootstrap("configs")
	machineID, machineToken := env.enrollMachine(workspaceID, ownerToken, "build-02")
	fake := newFakeKube(t)
	fake.allowAllRequired()
	clusterID := env.adoptCluster(ownerToken, workspaceID, "hz-c1", fake)
	secondClusterID := env.adoptCluster(ownerToken, workspaceID, "sh-c2", fake)
	environmentID := env.createEnvironment(ownerToken, workspaceID, "staging", clusterID, secondClusterID)
	expectStatus(t, env.setBuildTarget(ownerToken, workspaceID, "", machineID), http.StatusOK, "set build target")

	created := env.createGitApp(ownerToken, workspaceID, "checkout-api")
	expectStatus(t, created, http.StatusCreated, "create app")
	appID := str(created.body, "id")
	queued := env.request(http.MethodPost, "/api/v1/workspaces/"+workspaceID+"/apps/"+appID+"/builds",
		ownerToken, map[string]any{"commit": t13Commit})
	expectStatus(t, queued, http.StatusAccepted, "queue build")
	buildID := str(queued.body, "id")
	env.claimBuild(machineToken)
	success := env.reportBuild(buildID, machineToken, map[string]any{
		"state": "succeeded", "image_digest": t13Digest, "commit_sha": t13Commit,
	})
	expectStatus(t, success, http.StatusOK, "build success")
	versionID := str(success.body, "app_version_id")

	basePath := "/api/v1/workspaces/" + workspaceID + "/apps/" + appID + "/environments/" + environmentID + "/config"

	missing := env.request(http.MethodGet, basePath, ownerToken, nil)
	expectStatus(t, missing, http.StatusNotFound, "config not saved yet")
	expectCode(t, missing, "not_found", "config not saved yet")

	first := env.request(http.MethodPut, basePath, ownerToken, map[string]any{
		"origin":         map[string]any{"config_version": 0},
		"app_version_id": versionID,
		"service_port":   8080,
		"replicas":       2,
		"resources": map[string]any{
			"cpu_request_millicores": 250, "cpu_limit_millicores": 1000,
			"memory_request_bytes": 268435456, "memory_limit_bytes": 536870912,
		},
		"health_check": map[string]any{"path": "/healthz", "period_seconds": 10},
		"cluster_ids":  []string{clusterID},
		"env": []any{
			map[string]any{"key": "LOG_LEVEL", "value_operation": "set", "value": "info"},
		},
		"secrets": []any{
			map[string]any{"key": "DB_PASSWORD", "operation": "set", "value": "S1-plaintext"},
			map[string]any{"key": "API_TOKEN", "operation": "set", "value": "secret-v1"},
		},
		"deploy_now": false,
	})
	expectStatus(t, first, http.StatusOK, "save config v1")
	if int(first.body["config_version"].(float64)) != 1 {
		t.Fatalf("config version = %s", first.raw)
	}
	if first.body["pending"] != true {
		t.Fatalf("saved config must be pending: %s", first.raw)
	}
	if strings.Contains(string(first.raw), "S1-plaintext") {
		t.Fatalf("secret plaintext leaked: %s", first.raw)
	}
	if strings.Contains(string(env.logs.String()), "S1-plaintext") {
		t.Fatal("secret plaintext must not be logged")
	}
	secretRef := findSecret(t, first.body, "DB_PASSWORD")
	tokenRef := findSecret(t, first.body, "API_TOKEN")
	if int(secretRef["secret_version"].(float64)) != 1 || int(tokenRef["secret_version"].(float64)) != 1 {
		t.Fatalf("secret refs = %v", first.body["secrets"])
	}
	if first.body["deploy_intent"] != nil {
		t.Fatalf("save-only must not create a deploy intent: %s", first.raw)
	}
	// Save-only does not change runtime state.
	var targetCount int
	if err := env.pool.QueryRow(context.Background(), `
		SELECT count(*) FROM deployment_targets WHERE workspace_id = $1 AND app_id = $2`,
		workspaceID, appID).Scan(&targetCount); err != nil {
		t.Fatal(err)
	}
	if targetCount != 0 {
		t.Fatalf("save-only must not touch deployment targets, got %d", targetCount)
	}

	// Save-and-deploy records an immutable snapshot and intent without changing runtime state.
	second := env.request(http.MethodPut, basePath, ownerToken, map[string]any{
		"origin":      map[string]any{"config_version": 1},
		"replicas":    3,
		"cluster_ids": []string{clusterID, secondClusterID},
		"env": []any{
			map[string]any{"key": "LOG_LEVEL", "value_operation": "keep"},
			map[string]any{"key": "FEATURE_X", "value_operation": "set", "value": "1"},
		},
		"secrets": []any{
			map[string]any{"key": "DB_PASSWORD", "operation": "keep"},
			map[string]any{"key": "API_TOKEN", "operation": "set", "value": "secret-v2"},
		},
		"deploy_now": true,
	})
	expectStatus(t, second, http.StatusOK, "save and deploy intent")
	// Rotation keeps the old ciphertext so historical versions referencing it remain usable for rollback.
	if cleared := secretClearedAt(t, env, workspaceID, str(tokenRef, "secret_id")); cleared != nil {
		t.Fatal("rotation must keep the previous secret version usable for rollback")
	}
	rotatedToken := findSecret(t, second.body, "API_TOKEN")
	if int(rotatedToken["secret_version"].(float64)) != 2 {
		t.Fatalf("rotated secret version = %v", rotatedToken)
	}
	intent, _ := second.body["deploy_intent"].(map[string]any)
	if intent == nil || str(intent, "status") != "pending_release" {
		t.Fatalf("deploy intent = %v", second.body["deploy_intent"])
	}
	if digest := str(intent, "snapshot_digest"); !strings.HasPrefix(digest, "sha256:") {
		t.Fatalf("snapshot digest = %q", digest)
	}
	if second.body["pending"] != true {
		t.Fatalf("deploy intent must still be pending until released: %s", second.raw)
	}
	if err := env.pool.QueryRow(context.Background(), `
		SELECT count(*) FROM deployment_targets WHERE workspace_id = $1 AND app_id = $2`,
		workspaceID, appID).Scan(&targetCount); err != nil {
		t.Fatal(err)
	}
	if targetCount != 0 {
		t.Fatalf("save+deploy intent must not deploy by itself, got %d targets", targetCount)
	}

	// Masked values cannot be treated as new secrets.
	masked := env.request(http.MethodPut, basePath, ownerToken, map[string]any{
		"origin": map[string]any{"config_version": 2},
		"secrets": []any{
			map[string]any{"key": "DB_PASSWORD", "operation": "set", "value": "••••••••"},
		},
		"deploy_now": false,
	})
	expectStatus(t, masked, http.StatusBadRequest, "masked secret")
	if !strings.Contains(string(masked.raw), "masked_value") {
		t.Fatalf("masked secret reason = %s", masked.raw)
	}

	// Invalid configurations are rejected.
	negative := env.request(http.MethodPut, basePath, ownerToken, map[string]any{
		"origin":     map[string]any{"config_version": 2},
		"replicas":   -1,
		"deploy_now": false,
	})
	expectStatus(t, negative, http.StatusBadRequest, "negative replicas")
	badHealth := env.request(http.MethodPut, basePath, ownerToken, map[string]any{
		"origin":       map[string]any{"config_version": 2},
		"health_check": map[string]any{"path": "healthz"},
		"deploy_now":   false,
	})
	expectStatus(t, badHealth, http.StatusBadRequest, "health path must start with slash")
	badRequestLimit := env.request(http.MethodPut, basePath, ownerToken, map[string]any{
		"origin": map[string]any{"config_version": 2},
		"resources": map[string]any{
			"cpu_request_millicores": 2000, "cpu_limit_millicores": 1000,
		},
		"deploy_now": false,
	})
	expectStatus(t, badRequestLimit, http.StatusBadRequest, "request above limit")

	// Stale versions cannot overwrite another save.
	stale := env.request(http.MethodPut, basePath, ownerToken, map[string]any{
		"origin":     map[string]any{"config_version": 1},
		"deploy_now": false,
	})
	expectStatus(t, stale, http.StatusPreconditionFailed, "stale config version")

	// Clearing a secret revokes the old ciphertext and omits its reference from the response.
	cleared := env.request(http.MethodPut, basePath, ownerToken, map[string]any{
		"origin": map[string]any{"config_version": 2},
		"secrets": []any{
			map[string]any{"key": "DB_PASSWORD", "operation": "clear"},
		},
		"deploy_now": false,
	})
	expectStatus(t, cleared, http.StatusOK, "clear secret")
	if remaining := findSecretOptional(cleared.body, "DB_PASSWORD"); remaining != nil {
		t.Fatalf("cleared secrets = %v", cleared.body["secrets"])
	}
	if secretClearedAt(t, env, workspaceID, str(secretRef, "secret_id")) == nil {
		t.Fatal("cleared secret must be revoked so historical references fail explicitly")
	}
	// Clearing one variable does not affect other variables' ciphertext.
	if secretClearedAt(t, env, workspaceID, str(rotatedToken, "secret_id")) != nil {
		t.Fatal("clearing one secret must not revoke another")
	}

	// Setting a new value starts the new secret version at 1 because the old reference was revoked.
	rotated := env.request(http.MethodPut, basePath, ownerToken, map[string]any{
		"origin": map[string]any{"config_version": 3},
		"secrets": []any{
			map[string]any{"key": "DB_PASSWORD", "operation": "set", "value": "S2-plaintext"},
		},
		"deploy_now": false,
	})
	expectStatus(t, rotated, http.StatusOK, "set new secret")
	if strings.Contains(string(rotated.raw), "S2-plaintext") {
		t.Fatalf("new secret leaked: %s", rotated.raw)
	}

	// Historical versions remain readable by version number; revoked references fail explicitly during rollback.
	history := env.request(http.MethodGet, basePath+"/versions", ownerToken, nil)
	expectStatus(t, history, http.StatusOK, "list config versions")
	var historyList []map[string]any
	if err := json.Unmarshal(history.raw, &historyList); err != nil {
		t.Fatal(err)
	}
	if len(historyList) != 4 {
		t.Fatalf("config versions = %d, want 4", len(historyList))
	}
	old := env.request(http.MethodGet, basePath+"/versions/1", ownerToken, nil)
	expectStatus(t, old, http.StatusOK, "get historical config")
	if int(old.body["config_version"].(float64)) != 1 {
		t.Fatalf("historical config = %s", old.raw)
	}

	// Simulate the release module writing effective versions; config is no longer pending only after every cluster in scope is effective.
	if _, err := env.pool.Exec(context.Background(), `
		INSERT INTO deployment_targets (workspace_id, app_id, environment_id, cluster_id, state,
		                               app_version_id, config_version)
		VALUES ($1,$2,$3,$4,'succeeded',$5,4)`,
		workspaceID, appID, environmentID, clusterID, versionID); err != nil {
		t.Fatal(err)
	}
	partial := env.request(http.MethodGet, basePath, ownerToken, nil)
	expectStatus(t, partial, http.StatusOK, "get config with partial targets")
	if partial.body["pending"] != true {
		t.Fatalf("范围里仍有集群未生效，pending 必须为 true: %s", partial.raw)
	}
	if _, err := env.pool.Exec(context.Background(), `
		INSERT INTO deployment_targets (workspace_id, app_id, environment_id, cluster_id, state,
		                               app_version_id, config_version)
		VALUES ($1,$2,$3,$4,'succeeded',$5,4)`,
		workspaceID, appID, environmentID, secondClusterID, versionID); err != nil {
		t.Fatal(err)
	}
	latest := env.request(http.MethodGet, basePath, ownerToken, nil)
	expectStatus(t, latest, http.StatusOK, "get latest config")
	if latest.body["pending"] != false {
		t.Fatalf("config 4 is effective on every target, pending = %v", latest.body["pending"])
	}
	effective, _ := latest.body["effective"].([]any)
	if len(effective) != 2 {
		t.Fatalf("effective = %v", latest.body["effective"])
	}
	for _, item := range effective {
		if int(item.(map[string]any)["config_version"].(float64)) != 4 {
			t.Fatalf("effective = %v", latest.body["effective"])
		}
	}

	// Another environment has independent config.
	otherEnvironment := env.createEnvironment(ownerToken, workspaceID, "production", clusterID)
	otherPath := "/api/v1/workspaces/" + workspaceID + "/apps/" + appID + "/environments/" + otherEnvironment + "/config"
	otherSaved := env.request(http.MethodPut, otherPath, ownerToken, map[string]any{
		"origin":         map[string]any{"config_version": 0},
		"app_version_id": versionID,
		"deploy_now":     false,
	})
	expectStatus(t, otherSaved, http.StatusOK, "save other environment config")
	if int(otherSaved.body["config_version"].(float64)) != 1 {
		t.Fatalf("other environment config version = %s", otherSaved.raw)
	}
	if str(otherSaved.body, "environment_id") != otherEnvironment {
		t.Fatalf("other environment = %s", otherSaved.raw)
	}

	_ = ownerID
}

// TestWorkspaceReaper covers workspace deletion: app soft deletion, in-flight build blocking, and cancellation.
func TestWorkspaceReaper(t *testing.T) {
	env := newT13Env(t)
	ownerToken, workspaceID, _ := env.bootstrap("reapapps")
	machineID, machineToken := env.enrollMachine(workspaceID, ownerToken, "build-03")
	expectStatus(t, env.setBuildTarget(ownerToken, workspaceID, "", machineID), http.StatusOK, "set build target")
	created := env.createGitApp(ownerToken, workspaceID, "reap-me")
	expectStatus(t, created, http.StatusCreated, "create app")
	appID := str(created.body, "id")
	queued := env.request(http.MethodPost, "/api/v1/workspaces/"+workspaceID+"/apps/"+appID+"/builds",
		ownerToken, map[string]any{})
	expectStatus(t, queued, http.StatusAccepted, "queue build")

	impact := env.request(http.MethodGet, "/api/v1/workspaces/"+workspaceID+"/deletion-impact", ownerToken, nil)
	expectStatus(t, impact, http.StatusOK, "deletion impact")
	if !strings.Contains(string(impact.raw), "app_builds_in_flight") {
		t.Fatalf("deletion impact must report in-flight app builds: %s", impact.raw)
	}
	blocked := env.request(http.MethodDelete, "/api/v1/workspaces/"+workspaceID, ownerToken,
		map[string]any{"confirm_name": "reapapps"})
	expectStatus(t, blocked, http.StatusConflict, "workspace deletion blocked")
	expectCode(t, blocked, "workspace_delete_blocked", "workspace deletion blocked")

	// Deletion succeeds after the build fails; the reaper cancels in-flight builds and soft-deletes apps.
	env.claimBuild(machineToken)
	buildID := str(queued.body, "id")
	expectStatus(t, env.reportBuild(buildID, machineToken, map[string]any{
		"state": "failed", "stage": "building", "message": "stop",
	}), http.StatusOK, "fail build")

	deleted := env.request(http.MethodDelete, "/api/v1/workspaces/"+workspaceID, ownerToken,
		map[string]any{"confirm_name": "reapapps"})
	expectStatus(t, deleted, http.StatusAccepted, "delete workspace")
	var deletedAt *time.Time
	if err := env.pool.QueryRow(context.Background(), `
		SELECT deleted_at FROM apps WHERE workspace_id = $1 AND id = $2`,
		workspaceID, appID).Scan(&deletedAt); err != nil {
		t.Fatal(err)
	}
	if deletedAt == nil {
		t.Fatal("workspace deletion must soft delete apps")
	}
}

// TestBuildTargetScheduling covers multi-machine build targets: unbound auto assignment,
// preferred order, round-robin rotation, and releasing builds bound to a machine that leaves.
func TestBuildTargetScheduling(t *testing.T) {
	env := newT13Env(t)
	ownerToken, workspaceID, _ := env.bootstrap("scheduling")
	created := env.createGitApp(ownerToken, workspaceID, "scheduler")
	expectStatus(t, created, http.StatusCreated, "create git app")
	appID := str(created.body, "id")

	machineA, tokenA := env.enrollMachine(workspaceID, ownerToken, "runner-a")
	machineB, _ := env.enrollMachine(workspaceID, ownerToken, "runner-b")

	queueBuild := func() (string, map[string]any) {
		t.Helper()
		queued := env.request(http.MethodPost, "/api/v1/workspaces/"+workspaceID+"/apps/"+appID+"/builds",
			ownerToken, map[string]any{})
		expectStatus(t, queued, http.StatusAccepted, "queue build")
		id := str(queued.body, "id")
		record := env.request(http.MethodGet, "/api/v1/workspaces/"+workspaceID+"/apps/"+appID+"/builds/"+id,
			ownerToken, nil)
		expectStatus(t, record, http.StatusOK, "read build")
		return id, record.body
	}

	invalid := env.setBuildTarget(ownerToken, workspaceID, "random", machineA)
	expectStatus(t, invalid, http.StatusBadRequest, "reject unknown strategy")
	expectCode(t, invalid, "invalid_argument", "reject unknown strategy")

	// auto: the build stays unbound and the machine that claims it records the assignment.
	target := env.setBuildTarget(ownerToken, workspaceID, "auto", machineA, machineB)
	expectStatus(t, target, http.StatusOK, "set auto target")
	if str(target.body, "strategy") != "auto" {
		t.Fatalf("build target = %s", target.raw)
	}
	autoID, autoBuild := queueBuild()
	if str(autoBuild, "machine_id") != "" {
		t.Fatalf("auto build must stay unbound while queued: %s", autoBuild)
	}
	claimed := env.claimBuild(tokenA)
	if claimed == nil || str(claimed, "build_id") != autoID {
		t.Fatalf("claim by runner-a = %v, want build %s", claimed, autoID)
	}
	running := env.request(http.MethodGet, "/api/v1/workspaces/"+workspaceID+"/apps/"+appID+"/builds/"+autoID,
		ownerToken, nil)
	expectStatus(t, running, http.StatusOK, "read claimed build")
	if str(running.body, "machine_id") != machineA {
		t.Fatalf("claimed build = %s, want runner-a recorded", running.raw)
	}

	// preferred: the first configured machine takes the build.
	target = env.setBuildTarget(ownerToken, workspaceID, "preferred", machineB, machineA)
	expectStatus(t, target, http.StatusOK, "set preferred target")
	if ids := buildTargetMachineIDs(target.body); len(ids) != 2 || ids[0] != machineB || ids[1] != machineA {
		t.Fatalf("preferred order = %v", ids)
	}
	preferredID, preferredBuild := queueBuild()
	if str(preferredBuild, "machine_id") != machineB {
		t.Fatalf("preferred build = %s, want runner-b", preferredBuild)
	}

	// round_robin: builds alternate between the configured machines.
	target = env.setBuildTarget(ownerToken, workspaceID, "round_robin", machineA, machineB)
	expectStatus(t, target, http.StatusOK, "set round-robin target")
	firstID, firstBuild := queueBuild()
	secondID, secondBuild := queueBuild()
	thirdID, thirdBuild := queueBuild()
	if str(firstBuild, "machine_id") != machineA || str(secondBuild, "machine_id") != machineB ||
		str(thirdBuild, "machine_id") != machineA {
		t.Fatalf("round robin = [%s %s %s], want [runner-a runner-b runner-a]",
			str(firstBuild, "machine_id"), str(secondBuild, "machine_id"), str(thirdBuild, "machine_id"))
	}

	// A machine that never took a build goes before machines already used, even when it is listed first.
	machineC, _ := env.enrollMachine(workspaceID, ownerToken, "runner-c")
	expectStatus(t, env.setBuildTarget(ownerToken, workspaceID, "round_robin", machineC, machineA),
		http.StatusOK, "set round-robin target with a new machine")
	_, freshBuild := queueBuild()
	if str(freshBuild, "machine_id") != machineC {
		t.Fatalf("round robin picked %s, want the unused runner-c", str(freshBuild, "machine_id"))
	}

	// Removing a machine releases the queued builds bound to it so another machine can claim them.
	target = env.setBuildTarget(ownerToken, workspaceID, "preferred", machineA)
	expectStatus(t, target, http.StatusOK, "narrow target")
	for _, id := range []string{preferredID, secondID} {
		released := env.request(http.MethodGet, "/api/v1/workspaces/"+workspaceID+"/apps/"+appID+"/builds/"+id,
			ownerToken, nil)
		expectStatus(t, released, http.StatusOK, "read released build")
		if str(released.body, "machine_id") != "" {
			t.Fatalf("build %s still bound after its machine left the target: %s", id, released.raw)
		}
	}
	for _, id := range []string{firstID, thirdID} {
		kept := env.request(http.MethodGet, "/api/v1/workspaces/"+workspaceID+"/apps/"+appID+"/builds/"+id,
			ownerToken, nil)
		expectStatus(t, kept, http.StatusOK, "read kept build")
		if str(kept.body, "machine_id") != machineA {
			t.Fatalf("build %s lost its machine: %s", id, kept.raw)
		}
	}

	// Every configured machine silent past the offline threshold: an unbound build stays queued and says why.
	if _, err := env.pool.Exec(context.Background(),
		`UPDATE machines SET last_seen_at = now() - interval '1 day' WHERE workspace_id = $1`, workspaceID); err != nil {
		t.Fatal(err)
	}
	env.setBuildTarget(ownerToken, workspaceID, "auto", machineA, machineB)
	waitingID, _ := queueBuild()
	waiting := env.request(http.MethodGet, "/api/v1/workspaces/"+workspaceID+"/apps/"+appID+"/builds/"+waitingID,
		ownerToken, nil)
	expectStatus(t, waiting, http.StatusOK, "read waiting build")
	if str(waiting.body, "machine_id") != "" || str(waiting.body, "waiting_reason") != "machine_offline" {
		t.Fatalf("waiting build = %s, want unbound and waiting for a machine", waiting.raw)
	}
}

// TestBuildTargetClearing covers the target body contract and what clearing does to queued builds.
func TestBuildTargetClearing(t *testing.T) {
	env := newT13Env(t)
	ownerToken, workspaceID, _ := env.bootstrap("clearing")
	created := env.createGitApp(ownerToken, workspaceID, "clearing")
	expectStatus(t, created, http.StatusCreated, "create git app")
	appID := str(created.body, "id")

	machineID, machineToken := env.enrollMachine(workspaceID, ownerToken, "runner-a")

	// A body without machine_ids is a client bug: it must not wipe the saved target.
	missing := env.request(http.MethodPut, "/api/v1/workspaces/"+workspaceID+"/build-target", ownerToken,
		map[string]any{"strategy": "auto"})
	expectStatus(t, missing, http.StatusBadRequest, "reject missing machine_ids")
	expectCode(t, missing, "invalid_argument", "reject missing machine_ids")

	expectStatus(t, env.setBuildTarget(ownerToken, workspaceID, "preferred", machineID), http.StatusOK, "set build target")
	queued := env.request(http.MethodPost, "/api/v1/workspaces/"+workspaceID+"/apps/"+appID+"/builds",
		ownerToken, map[string]any{})
	expectStatus(t, queued, http.StatusAccepted, "queue build")
	buildID := str(queued.body, "id")
	if record := env.request(http.MethodGet, "/api/v1/workspaces/"+workspaceID+"/apps/"+appID+"/builds/"+buildID,
		ownerToken, nil); str(record.body, "machine_id") != machineID {
		t.Fatalf("preferred build = %s, want bound to the only machine", record.raw)
	}

	// Revoking the only machine leaves the unbound build waiting, not silently claimable.
	if _, err := env.pool.Exec(context.Background(),
		`UPDATE machines SET revoked_at = now() WHERE workspace_id = $1`, workspaceID); err != nil {
		t.Fatal(err)
	}
	revoked := env.request(http.MethodGet, "/api/v1/workspaces/"+workspaceID+"/apps/"+appID+"/builds/"+buildID,
		ownerToken, nil)
	expectStatus(t, revoked, http.StatusOK, "read build with revoked target")
	if str(revoked.body, "waiting_reason") != "machine_revoked" {
		t.Fatalf("revoked target build = %s, want machine_revoked", revoked.raw)
	}
	if _, err := env.pool.Exec(context.Background(),
		`UPDATE machines SET revoked_at = NULL WHERE workspace_id = $1`, workspaceID); err != nil {
		t.Fatal(err)
	}

	// Clearing keeps no machine rows behind, so the queued build cannot be claimed by a machine that
	// the target no longer lists.
	cleared := env.setBuildTarget(ownerToken, workspaceID, "auto")
	expectStatus(t, cleared, http.StatusOK, "clear build target")
	if ids := buildTargetMachineIDs(cleared.body); len(ids) != 0 {
		t.Fatalf("cleared target = %s", cleared.raw)
	}
	var configured int
	if err := env.pool.QueryRow(context.Background(),
		`SELECT count(*) FROM workspace_build_machines WHERE workspace_id = $1`, workspaceID).Scan(&configured); err != nil {
		t.Fatal(err)
	}
	if configured != 0 {
		t.Fatalf("cleared target still lists %d machines", configured)
	}
	if claimed := env.claimBuild(machineToken); claimed != nil {
		t.Fatalf("cleared target handed out build %v", claimed)
	}
}

// TestBuildBridgesGitConnectionID verifies that an app's git.connection_id is preserved across
// creation, non-source updates, and build claim credential resolution.
func TestBuildBridgesGitConnectionID(t *testing.T) {
	env := newT13Env(t)
	ownerToken, workspaceID, _ := env.bootstrap("git-conn")
	machineID, machineToken := env.enrollMachine(workspaceID, ownerToken, "build-conn-01")
	expectStatus(t, env.setBuildTarget(ownerToken, workspaceID, "preferred", machineID), http.StatusOK, "set build target")

	const gitSecret = "ghp_PrivateRepoToken123"
	conn := env.request(http.MethodPost, "/api/v1/workspaces/"+workspaceID+"/connections", ownerToken, map[string]any{
		"kind": "git", "name": "github-private", "endpoint": "https://github.com", "secret": gitSecret,
	})
	expectStatus(t, conn, http.StatusCreated, "create git connection")
	connectionID := str(conn.body, "id")

	created := env.request(http.MethodPost, "/api/v1/workspaces/"+workspaceID+"/apps", ownerToken, map[string]any{
		"name":   "private-repo-app",
		"source": "git",
		"git": map[string]any{
			"repository":       "https://github.com/org/private-repo.git",
			"branch":           "main",
			"image_repository": "registry.example.dev/org/private-repo",
			"connection_id":    connectionID,
		},
	})
	expectStatus(t, created, http.StatusCreated, "create app with git connection")
	appID := str(created.body, "id")
	if str(created.body, "source_connection_id") != connectionID {
		t.Fatalf("source_connection_id = %q, want %q", str(created.body, "source_connection_id"), connectionID)
	}
	gitObj, _ := created.body["git"].(map[string]any)
	if str(gitObj, "connection_id") != connectionID {
		t.Fatalf("git.connection_id = %q, want %q", str(gitObj, "connection_id"), connectionID)
	}

	// Non-source metadata update must preserve source_connection_id and git.connection_id.
	updated := env.request(http.MethodPatch, "/api/v1/workspaces/"+workspaceID+"/apps/"+appID, ownerToken, map[string]any{
		"description": "updated description",
	})
	expectStatus(t, updated, http.StatusOK, "update app description")
	if str(updated.body, "source_connection_id") != connectionID {
		t.Fatalf("source_connection_id lost after update: %s", updated.raw)
	}

	queued := env.request(http.MethodPost, "/api/v1/workspaces/"+workspaceID+"/apps/"+appID+"/builds", ownerToken, map[string]any{})
	expectStatus(t, queued, http.StatusAccepted, "queue build")

	claimed := env.claimBuild(machineToken)
	if claimed == nil {
		t.Fatal("expected claimed build")
	}
	gitAuth, _ := claimed["git_auth"].(map[string]any)
	if gitAuth == nil || str(gitAuth, "password") != gitSecret {
		t.Fatalf("claimed build must carry decrypted git_auth from app connection: %+v", claimed)
	}
}

var _ = fmt.Sprintf
