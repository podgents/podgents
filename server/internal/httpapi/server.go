// Package httpapi is the skeleton of the control-plane HTTP entrypoint.
//
// It owns request IDs and tracing, authentication and workspace boundary checks,
// the unified authorization entry, idempotency keys, unified error responses,
// identity/workspace/security endpoints, instance metadata and event streams.
// Unimplemented endpoints return the stable error code `unsupported` and the owning
// stage, never fabricated success data.
package httpapi

import (
	"context"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/go-chi/chi/v5"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/server/internal/agent"
	"github.com/podgents/podgents/server/internal/alerting"
	"github.com/podgents/podgents/server/internal/app"
	"github.com/podgents/podgents/server/internal/audit"
	"github.com/podgents/podgents/server/internal/auth"
	"github.com/podgents/podgents/server/internal/bot"
	"github.com/podgents/podgents/server/internal/botstage"
	"github.com/podgents/podgents/server/internal/config"
	"github.com/podgents/podgents/server/internal/connection"
	"github.com/podgents/podgents/server/internal/events"
	"github.com/podgents/podgents/server/internal/field"
	"github.com/podgents/podgents/server/internal/file"
	"github.com/podgents/podgents/server/internal/idempotency"
	"github.com/podgents/podgents/server/internal/identity"
	"github.com/podgents/podgents/server/internal/infra"
	"github.com/podgents/podgents/server/internal/install"
	"github.com/podgents/podgents/server/internal/integration"
	"github.com/podgents/podgents/server/internal/logstore"
	"github.com/podgents/podgents/server/internal/machine"
	"github.com/podgents/podgents/server/internal/mail"
	"github.com/podgents/podgents/server/internal/modelcfg"
	"github.com/podgents/podgents/server/internal/modelquota"
	"github.com/podgents/podgents/server/internal/monitoring"
	"github.com/podgents/podgents/server/internal/notification"
	"github.com/podgents/podgents/server/internal/ops"
	"github.com/podgents/podgents/server/internal/release"
	"github.com/podgents/podgents/server/internal/repository"
	"github.com/podgents/podgents/server/internal/run"
	"github.com/podgents/podgents/server/internal/shell"
	"github.com/podgents/podgents/server/internal/skill"
	"github.com/podgents/podgents/server/internal/sshgw"
	"github.com/podgents/podgents/server/internal/stats"
	"github.com/podgents/podgents/server/internal/team"
	"github.com/podgents/podgents/server/internal/topic"
	"github.com/podgents/podgents/server/internal/vdesktoppool"
	"github.com/podgents/podgents/server/internal/workflow"
)

// FileVisibility reports whether a user may access a file; false is treated as resource-not-found.
type FileVisibility interface {
	CanAccessFile(ctx context.Context, workspaceID, fileID, userID string) (bool, error)
}

// TopicVisibility reports whether a user may view a topic; used to filter workspace event streams.
type TopicVisibility interface {
	CanViewTopic(ctx context.Context, workspaceID, topicID, userID string) (bool, error)
}

// Server aggregates control-plane dependencies. All are interfaces or values so contract tests can inject them.
type Server struct {
	Config    config.Config
	Journal   events.Journal
	Hub       *events.Hub
	Resolver  auth.Resolver
	Logger    *slog.Logger
	StartedAt time.Time
	// Version is the running build version reported by /api/v1/meta.
	Version string
	// Ready is the readiness probe; nil means only that the process started.
	Ready func(ctx context.Context) error

	// Identity, workspace and security shared capabilities; nil makes those endpoints return unavailable rather than fake success.
	Identity    *identity.Service
	Team        *team.Service
	Connections *connection.Service
	Files       *file.Service
	Fields      *field.Service
	// Machine onboarding and Daemon registration; nil makes the related endpoints return unavailable.
	Machines *machine.Service
	// One-click install pinned-version manifest, controlled artifact downloads and onboarding session state.
	// Nil or an unconfigured artifact source fails closed for onboarding instructions and downloads.
	Installs *install.Service
	// Agent configuration, skills and one-time elevation; nil makes the related endpoints return unavailable.
	Agents *agent.Service
	// Bots manages always-on Bot mode, persistent memory, Open Work todos, followups, takeovers, and wakeups.
	Bots *bot.Service
	// Integrations manages extensible Agent external integrations (such as Feishu), external identity bindings, and personal push channels.
	Integrations *integration.Service
	// BotStage relays on-demand remote browser/desktop frames and single-controller input between Daemons and web clients.
	BotStage *botstage.Service
	// VDesktopPool manages dynamic multi-instance Docker virtual desktops and relays remote commands to host Daemons.
	VDesktopPool *vdesktoppool.Service
	// stageWeb tracks browser remote-stage sockets so shutdown can close them immediately.
	stageWeb    *botStageWebHub
	Skills      *skill.Service
	Idempotency *idempotency.Service
	Mailer      mail.Sender
	// Interactive terminal sessions; nil makes the SSH gateway and machine session endpoints unavailable.
	Shell *shell.Service
	// SSHHostKey / SSHFingerprint are the public host identity of the SSH gateway; empty keeps the gateway reported as disabled.
	SSHHostKey     string
	SSHFingerprint string
	// SSHGateway serves SSH over the platform's WebSocket endpoint; nil makes that endpoint report unavailable.
	SSHGateway *sshgw.Server
	// shellWeb tracks browser terminal sockets so shutdown can close them.
	shellWeb *shellWebHub
	// Topics, subtopics, messages, rounds, work groups and projects; nil makes the related endpoints return unavailable.
	Topics *topic.Service
	// Run scheduling, context continuation and reliable recovery; nil makes the related endpoints return unavailable.
	Runs *run.Service
	// Clusters, nodes, environments and unified ingress; nil makes the related endpoints return unavailable.
	Infra *infra.Service
	// Apps, builds, versions and environment configuration; nil makes the related endpoints return unavailable.
	App *app.Service
	// Releases, rollback, failed-target retries and basic operations; nil makes the related endpoints return unavailable.
	Release *release.Service
	// LogStore provides unified PostgreSQL-partitioned log storage and live SSE tailing.
	LogStore logstore.Store
	// Monitoring provides Categraf collection configuration and PostgreSQL-partitioned time-series metrics.
	Monitoring *monitoring.Service
	// Alerting provides alert rules, evaluation previews, event lifecycle, silences, subscriptions, and notification channels.
	Alerting *alerting.Service
	// Ops provides responsible-agent assignments, autonomous alert triage, patrols, and action audit logs.
	Ops *ops.Service
	// Audit provides read-only workspace audit log queries.
	Audit *audit.Service
	// Stats, regionalization and export; nil makes the related endpoints return unavailable.
	Stats *stats.Service
	// Workflow automation recipes, schedules and execution history; nil makes the related endpoints return unavailable.
	Workflows *workflow.Service
	// ModelServices is the workspace model endpoint the official runtime executes with.
	ModelServices *modelcfg.Service
	// ModelQuotas caps and measures official model usage per workspace and per member.
	ModelQuotas *modelquota.Service
	// Notifications stores per-user in-app notifications and personal preferences.
	Notifications *notification.Service
	// Workspace-level repository catalog and machine cache summaries.
	Repositories *repository.Service
	// FileVisibility is injected by the topic module so private topic attachments cannot be downloaded by unrelated members via generic file links.
	FileVisibility FileVisibility
	// TopicVisibility overrides Topics for event-stream visibility checks in unit tests; when nil, Topics is used.
	TopicVisibility TopicVisibility
	// ObserveModeCheck overrides Ops.IsObserveModeRun in unit tests.
	ObserveModeCheck func(ctx context.Context, workspaceID, runID, topicID string) (bool, error)
	// Now lets tests control time; zero means the current UTC time.
	Now func() time.Time

	// agentRules declares how protected routes treat run credentials (Agents), populated by Routes:
	// each route declares the permission points it requires or that it only accepts interactive sessions. See agent_rules.go.
	agentRules map[string]agentRule

	desktopReleasesOnce sync.Once
	desktopReleases     *desktopReleaseResolver
}

// New constructs the server.
func New(cfg config.Config, journal events.Journal, hub *events.Hub, resolver auth.Resolver, logger *slog.Logger) *Server {
	if hub == nil {
		hub = events.NewHub()
	}
	if logger == nil {
		logger = slog.Default()
	}
	srv := &Server{
		Config:    cfg,
		Journal:   journal,
		Hub:       hub,
		Resolver:  resolver,
		Logger:    logger,
		StartedAt: time.Now().UTC(),
		shellWeb:  newShellWebHub(),
		stageWeb:  newBotStageWebHub(),
	}
	srv.BotStage = botstage.New(botstage.Options{
		Now:               srv.now,
		Logger:            logger,
		OnControlReleased: srv.onStageControlReleased,
	})
	srv.desktopReleases = newDesktopReleaseResolver(srv.now)
	return srv
}

// Routes assembles the router. Paths match the contracts/api/v1/openapi.yaml contract (/api/v1 prefix).
func (s *Server) Routes() http.Handler {
	// Rebuild declarations on every route assembly: the same Server may be assembled repeatedly (tests, multiple entrypoints).
	s.agentRules = map[string]agentRule{}
	router := chi.NewRouter()
	router.Use(s.withRequestContext)
	router.Use(s.securityHeaders)
	router.Use(s.logRequests)
	// Wrap compression outside panic recovery so panics become 500 error responses before
	// gzipWriter commits headers, while the access log still records encoded wire bytes.
	router.Use(s.compressJSON)
	router.Use(s.recoverPanic)

	router.Get("/healthz", s.handleHealth)
	router.Get("/readyz", s.handleReady)
	// One-click install bootstrap script: public alongside the login page and contains no secrets.
	router.Get("/install.sh", s.handleInstallScript)

	router.Route("/api/v1", func(api chi.Router) {
		api.Get("/meta", s.handleMeta)
		api.Get("/desktop/release", s.handleDesktopRelease)
		// SSH gateway connection metadata and the WebSocket transport. The handshake endpoint
		// authenticates its own bearer token before upgrading; the SSH layer authorizes targets.
		api.Get("/shell/gateway", s.handleShellGateway)
		api.Get("/shell/ssh", s.handleShellSSH)
		api.Get("/shell/web", s.handleShellWeb)
		// Bot remote browser/desktop stage WebSocket authenticated by a short-lived signed ticket.
		api.Get("/bot/stage/web", s.handleBotStageWeb)
		api.Get("/auth/login/providers", s.handleLoginProviders)
		api.With(s.idempotent("auth")).Post("/auth/register", s.handleRegister)
		api.With(s.idempotent("auth")).Post("/auth/login", s.handleLogin)
		// Email sign-in: request a one-time code, then exchange email+code through /auth/login.
		api.With(s.idempotent("auth")).Post("/auth/email/code", s.handleRequestEmailCode)
		api.With(s.idempotent("auth")).Post("/auth/password/forgot", s.handleForgotPassword)
		api.With(s.idempotent("auth")).Post("/auth/password/reset", s.handleResetPassword)
		// Invitation preview is public: the token itself is the credential and shows only workspace name and role.
		api.Get("/auth/invitations/preview", s.handlePreviewInvitation)
		// CLI browser pairing: a logged-in browser session creates the code, and the CLI exchanges it with a PKCE verifier
		// for a normal web session token; exchange requires no prior auth but is never cached (one-time secret).
		api.With(s.idempotent("auth")).Post("/auth/cli/sessions/exchange", s.handleExchangeCLISession)

		// Daemon bootstrap endpoints: authenticated by machine credentials or one-time onboarding instructions, not user sessions.
		// One-click install: manifest, artifacts and progress authenticate with a one-time onboarding token (same level as enroll, not a user session).
		api.Get("/install/manifest", s.handleInstallManifest)
		api.Get("/install/artifacts/{os}/{arch}", s.handleInstallArtifact)
		api.Post("/install/progress", s.handleInstallProgress)
		api.Post("/machines/enroll", s.handleMachineEnroll)
		api.Post("/machines/heartbeat", s.handleMachineHeartbeat)
		api.Post("/machines/metrics/write", s.handleMachineMetricsWrite)
		// Versioned artifact download for enrolled machines: machine-credential auth, no URL overrides.
		api.Get("/machines/artifacts/{os}/{arch}", s.handleMachineArtifact)
		// On-demand runtime skill probing: the control plane requests it, the Daemon claims and reports a snapshot instead of sending it with heartbeats.
		api.Post("/machines/skill-probe/claim", s.handleClaimSkillProbe)
		api.Post("/machines/skill-probe/report", s.handleReportSkillProbe)
		// Bot zero-token local change watchers: Daemon claims due command/file probes and reports SHA-256 digests and bounded diffs.
		api.Post("/machines/bot-watchers/claim", s.handleClaimBotWatcher)
		api.Post("/machines/bot-watchers/{watcher_id}/report", s.handleReportBotWatcher)
		// Bot on-demand remote stage relay: Daemon claims active viewer subscriptions, polls inputs, uploads compressed frames, and closes on idle.
		api.Post("/machines/bot-stage/claim", s.handleClaimBotStage)
		api.Get("/machines/bot-stage/{session_id}/commands", s.handleBotStageCommands)
		api.Post("/machines/bot-stage/{session_id}/frame", s.handleBotStageFrame)
		api.Post("/machines/bot-stage/{session_id}/close", s.handleBotStageClose)
		// Pooled remote virtual desktop command and file relay: authenticated by machine credentials.
		api.Post("/machines/vdesktop/commands/claim", s.handleClaimVDesktopCommand)
		api.Get("/machines/vdesktop/commands/{command_id}/payload", s.handleDownloadVDesktopPayload)
		api.Post("/machines/vdesktop/commands/{command_id}/payload", s.handleUploadVDesktopPayload)
		api.Post("/machines/vdesktop/commands/{command_id}/result", s.handlePostVDesktopResult)
		// Signed inbound Bot webhooks: authenticated by Standard Webhooks HMAC-SHA256 signature and replay protection, not user sessions.
		api.Post("/webhooks/bot/{path_token}", s.handleReceiveBotWebhook)
		// Inbound Feishu event and interactive card callbacks authenticated by path token and Feishu signature/verification token.
		api.Post("/integrations/feishu/events/{path_token}", s.handleFeishuEventCallback)
		// Run scheduling protocol: claim, lease renewal, start, input, result, reconcile and tool authorization.
		api.Post("/machines/runs/claim", s.handleClaimRun)
		api.Post("/machines/runs/{run_id}/lease", s.handleRenewRunLease)
		api.Post("/machines/runs/{run_id}/started", s.handleRunStarted)
		api.Post("/machines/runs/{run_id}/progress", s.handleRunProgress)
		api.Get("/machines/runs/{run_id}/inputs", s.handleRunInputs)
		api.Post("/machines/runs/{run_id}/inputs/{work_id}/consumed", s.handleConsumeRunInput)
		api.Post("/machines/runs/{run_id}/result", s.handleRunResult)
		api.Post("/machines/runs/{run_id}/reconcile", s.handleRunReconcile)
		api.Post("/machines/runs/{run_id}/tool-requests", s.handleRunToolRequest)
		// Control-plane queries and context attachments: executors use these to honor aborts and stage attachments locally.
		api.Get("/machines/runs/{run_id}/control", s.handleRunControl)
		api.Post("/machines/runs/{run_id}/logs", s.handleAppendRunLogs)
		api.Get("/machines/runs/{run_id}/attachments/{file_id}", s.handleRunAttachment)
		// Infrastructure execution protocol: target machines claim precheck, install, join and destroy steps and report stages and results.
		api.Post("/machines/infra-operations/claim", s.handleClaimInfraStep)
		api.Post("/machines/infra-operations/{step_id}/progress", s.handleInfraStepProgress)
		api.Post("/machines/infra-operations/{step_id}/result", s.handleInfraStepResult)
		api.Post("/machines/ingress-observations", s.handleIngressObservation)
		// App build execution protocol: builds run on user-connected machines and credentials appear only once in the claim response.
		api.Post("/machines/app-builds/claim", s.handleClaimAppBuild)
		api.Post("/machines/app-builds/{build_id}/progress", s.handleAppBuildProgress)
		api.Post("/machines/app-builds/{build_id}/result", s.handleAppBuildResult)
		// Interactive terminal protocol: claim a queued session, poll keys, post output, report exit.
		api.Post("/machines/shells/claim", s.handleClaimShell)
		api.Get("/machines/shells/{session_id}/input", s.handleShellInput)
		api.Post("/machines/shells/{session_id}/output", s.handleShellOutput)
		api.Post("/machines/shells/{session_id}/exit", s.handleShellExit)

		api.Group(func(protected chi.Router) {
			protected.Use(s.requireAuth)
			// Run credentials (Agents): judged in real time against the permissions declared at route registration; human-only actions are rejected outright.
			protected.Use(s.agentRouteGuard)
			// Delegated credential workspace binding, scope and write audit are decided here; interactive sessions pass through.
			protected.Use(s.credentialGuard)
			s.route(protected, http.MethodGet, "/auth/session", human(), s.handleSession)
			// Delegated credential management: interactive sessions only (credentials and their derivatives cannot manage them).
			s.route(protected.With(s.idempotent("auth")), http.MethodPost, "/automation-tokens", human(), s.handleCreateAutomationToken)
			s.route(protected, http.MethodGet, "/automation-tokens", human(), s.handleListAutomationTokens)
			s.route(protected, http.MethodDelete, "/automation-tokens/{token_id}", human(), s.handleRevokeAutomationToken)
			s.route(protected.With(s.idempotent("auth")), http.MethodPost, "/auth/cli/sessions", human(), s.handleCreateCLISession)
			s.route(protected.With(s.idempotent("user")), http.MethodDelete, "/auth/session", human(), s.handleLogout)
			s.route(protected, http.MethodGet, "/me", human(), s.handleMe)
			s.route(protected.With(s.idempotent("user")), http.MethodPatch, "/me", human(), s.handleUpdateMe)
			s.route(protected.With(s.idempotent("user")), http.MethodPost, "/auth/invitations/accept", human(), s.handleAcceptInvitation)
			// External account binding confirmation (interactive human session only).
			s.route(protected, http.MethodGet, "/integrations/bind/preview", human(), s.handlePreviewIntegrationBind)
			s.route(protected.With(s.idempotent("user")), http.MethodPost, "/integrations/bind/complete", human(), s.handleCompleteIntegrationBind)

			s.route(protected.With(s.idempotent("user")), http.MethodPost, "/workspaces", human(), s.handleCreateWorkspace)
			s.route(protected, http.MethodGet, "/workspaces", human(), s.handleListWorkspaces)

			// Register full paths for workspace-scoped endpoints directly: no same-prefix Route mount, so the root path is not shadowed.
			scoped := func(extra ...func(http.Handler) http.Handler) chi.Router {
				middlewares := append([]func(http.Handler) http.Handler{s.requireWorkspace}, extra...)
				return protected.With(middlewares...)
			}
			mutating := func() chi.Router { return scoped(s.idempotent("workspace")) }

			// Browser terminal ticket: an authorized short-lived credential for the WebSocket, which
			// cannot carry an Authorization header. The web console is an interactive human surface.
			s.route(scoped(), http.MethodPost, "/workspaces/{workspace_id}/shell/tickets", human(), s.handleCreateShellTicket)
			s.route(scoped(), http.MethodGet, "/workspaces/{workspace_id}", point(v1.PermWorkspaceSettings), s.handleGetWorkspace)
			s.route(mutating(), http.MethodPatch, "/workspaces/{workspace_id}", point(v1.PermWorkspaceSettings), s.handleUpdateWorkspace)
			s.route(mutating(), http.MethodDelete, "/workspaces/{workspace_id}", point(v1.PermWorkspaceDelete), s.handleDeleteWorkspace)
			s.route(scoped(), http.MethodGet, "/workspaces/{workspace_id}/deletion-impact", point(v1.PermWorkspaceDelete), s.handleDeletionImpact)
			// Deletion records must let the initiator review after workspace deletion: the handler verifies the initiator-of-record;
			// others are still checked as workspace members/permissions and get workspace_scope_mismatch.
			s.route(protected, http.MethodGet, "/workspaces/{workspace_id}/deletion", human(), s.handleGetDeletion)

			s.route(scoped(), http.MethodGet, "/workspaces/{workspace_id}/members", point(v1.PermMemberInvite), s.handleListMembers)
			s.route(mutating(), http.MethodPatch, "/workspaces/{workspace_id}/members/{user_id}", point(v1.PermMemberGrantApp), s.handleUpdateMember)
			s.route(mutating(), http.MethodPut, "/workspaces/{workspace_id}/members/{user_id}/role", human(), s.handleUpdateMemberRole)
			s.route(mutating(), http.MethodDelete, "/workspaces/{workspace_id}/members/{user_id}", point(v1.PermMemberRemove), s.handleRemoveMember)
			s.route(mutating(), http.MethodPost, "/workspaces/{workspace_id}/transfer-superadmin", human(), s.handleTransferSuperAdmin)

			// Workspace roles: built-in presets plus custom permission sets within the caller's own permissions.
			s.route(scoped(), http.MethodGet, "/workspaces/{workspace_id}/roles", point(v1.PermMemberRole), s.handleListRoles)
			s.route(mutating(), http.MethodPost, "/workspaces/{workspace_id}/roles", human(), s.handleCreateRole)
			s.route(mutating(), http.MethodPut, "/workspaces/{workspace_id}/roles/{role_id}", human(), s.handleUpdateRole)
			s.route(mutating(), http.MethodDelete, "/workspaces/{workspace_id}/roles/{role_id}", human(), s.handleDeleteRole)

			s.route(scoped(), http.MethodGet, "/workspaces/{workspace_id}/invitations", point(v1.PermMemberInvite), s.handleListInvitations)
			s.route(mutating(), http.MethodPost, "/workspaces/{workspace_id}/invitations", point(v1.PermMemberInvite), s.handleCreateInvitation)
			s.route(mutating(), http.MethodDelete, "/workspaces/{workspace_id}/invitations/{invitation_id}", point(v1.PermMemberInvite), s.handleRevokeInvitation)

			s.route(scoped(), http.MethodGet, "/workspaces/{workspace_id}/connections", point(v1.PermConnectionManage), s.handleListConnections)
			s.route(mutating(), http.MethodPost, "/workspaces/{workspace_id}/connections", point(v1.PermConnectionManage), s.handleCreateConnection)
			s.route(mutating(), http.MethodPatch, "/workspaces/{workspace_id}/connections/{connection_id}", point(v1.PermConnectionManage), s.handleUpdateConnection)
			s.route(mutating(), http.MethodDelete, "/workspaces/{workspace_id}/connections/{connection_id}", point(v1.PermConnectionManage), s.handleDeleteConnection)

			// File uploads are streamed, so the JSON-buffering idempotency middleware is not used; the handler verifies the idempotency key.
			s.route(scoped(), http.MethodPost, "/workspaces/{workspace_id}/files", point(v1.PermFileUpload), s.handleUploadFile)
			s.route(scoped(), http.MethodGet, "/workspaces/{workspace_id}/files/{file_id}", point(v1.PermFileDownload), s.handleGetFile)
			s.route(scoped(), http.MethodGet, "/workspaces/{workspace_id}/files/{file_id}/content", point(v1.PermFileDownload), s.handleDownloadFile)

			s.route(scoped(), http.MethodGet, "/workspaces/{workspace_id}/search", point(v1.PermTopicMessage), s.handleWorkspaceSearch)
			s.route(scoped(), http.MethodGet, "/workspaces/{workspace_id}/triage", human(), s.handleListTriage)
			s.route(mutating(), http.MethodPost, "/workspaces/{workspace_id}/triage/failures/dismiss", human(), s.handleDismissTriageFailure)

			s.route(scoped(), http.MethodGet, "/workspaces/{workspace_id}/repos", point(v1.PermRepoRead), s.handleListRepositories)

			s.route(scoped(), http.MethodGet, "/workspaces/{workspace_id}/fields", point(v1.PermFieldDefine), s.handleListFields)
			s.route(mutating(), http.MethodPost, "/workspaces/{workspace_id}/fields", point(v1.PermFieldDefine), s.handleCreateField)
			s.route(mutating(), http.MethodPatch, "/workspaces/{workspace_id}/fields/{field_id}", point(v1.PermFieldDefine), s.handleUpdateField)
			s.route(mutating(), http.MethodDelete, "/workspaces/{workspace_id}/fields/{field_id}", point(v1.PermFieldDefine), s.handleDeleteField)

			s.route(scoped(), http.MethodGet, "/workspaces/{workspace_id}/events", point(v1.PermEventRead), s.handleListEvents)
			s.route(scoped(), http.MethodGet, "/workspaces/{workspace_id}/events/stream", point(v1.PermEventRead), s.handleStreamEvents)
			s.route(scoped(), http.MethodGet, "/workspaces/{workspace_id}/audit-logs", point(v1.PermAuditRead), s.handleListAuditLogs)

			// Personal in-app notifications: every member manages only their own read state and preferences.
			s.route(scoped(), http.MethodGet, "/workspaces/{workspace_id}/notifications", human(), s.handleListNotifications)
			s.route(mutating(), http.MethodPost, "/workspaces/{workspace_id}/notifications/read", human(), s.handleMarkNotificationsRead)
			s.route(mutating(), http.MethodPost, "/workspaces/{workspace_id}/notifications/read-by-link", human(), s.handleMarkNotificationsReadByLink)
			s.route(scoped(), http.MethodGet, "/workspaces/{workspace_id}/notifications/stream", human(), s.handleStreamNotifications)
			s.route(scoped(), http.MethodGet, "/workspaces/{workspace_id}/notification-preferences", human(), s.handleGetNotificationPreferences)
			s.route(mutating(), http.MethodPut, "/workspaces/{workspace_id}/notification-preferences", human(), s.handleSaveNotificationPreferences)
			// Personal external push channels (such as Feishu push) and bound external accounts.
			s.route(scoped(), http.MethodGet, "/workspaces/{workspace_id}/external-identities", human(), s.handleListMyExternalIdentities)
			s.route(mutating(), http.MethodDelete, "/workspaces/{workspace_id}/external-identities/{identity_id}", human(), s.handleDeleteMyExternalIdentity)
			s.route(scoped(), http.MethodGet, "/workspaces/{workspace_id}/notification-channels/{provider}", human(), s.handleGetMyPushChannel)
			s.route(mutating(), http.MethodPut, "/workspaces/{workspace_id}/notification-channels/{provider}", human(), s.handleSaveMyPushChannel)
			s.route(mutating(), http.MethodDelete, "/workspaces/{workspace_id}/notification-channels/{provider}", human(), s.handleDeleteMyPushChannel)
			s.route(mutating(), http.MethodPost, "/workspaces/{workspace_id}/notification-channels/{provider}/test", human(), s.handleTestMyPushChannel)

			s.route(scoped(), http.MethodGet, "/workspaces/{workspace_id}/skills", point(v1.PermSkillManage), s.handleListSkills)
			s.route(scoped(), http.MethodGet, "/workspaces/{workspace_id}/skills/{skill_id}", point(v1.PermSkillManage), s.handleGetSkill)
			s.route(mutating(), http.MethodPost, "/workspaces/{workspace_id}/skills", point(v1.PermSkillManage), s.handleCreateSkill)
			s.route(mutating(), http.MethodPatch, "/workspaces/{workspace_id}/skills/{skill_id}", point(v1.PermSkillManage), s.handleUpdateSkill)
			s.route(mutating(), http.MethodDelete, "/workspaces/{workspace_id}/skills/{skill_id}", point(v1.PermSkillManage), s.handleDeleteSkill)
			s.route(mutating(), http.MethodPost, "/workspaces/{workspace_id}/skills/import", point(v1.PermSkillManage), s.handleImportSkill)
			s.route(mutating(), http.MethodPost, "/workspaces/{workspace_id}/skills/check-updates", point(v1.PermSkillManage), s.handleCheckSkillUpdates)
			s.route(mutating(), http.MethodPost, "/workspaces/{workspace_id}/skills/{skill_id}/check-update", point(v1.PermSkillManage), s.handleCheckSkillUpdate)
			s.route(mutating(), http.MethodPost, "/workspaces/{workspace_id}/skills/{skill_id}/update", point(v1.PermSkillManage), s.handleApplySkillUpdate)
			s.route(mutating(), http.MethodPut, "/workspaces/{workspace_id}/skills/{skill_id}/source", point(v1.PermSkillManage), s.handleLinkSkillSource)

			// Model endpoint for the official runtime: readable by members who configure Agents,
			// writable by workspace settings permission.
			s.route(scoped(), http.MethodGet, "/workspaces/{workspace_id}/model-service", point(v1.PermAgentManageAny), s.handleGetModelService)
			s.route(mutating(), http.MethodPut, "/workspaces/{workspace_id}/model-service", point(v1.PermWorkspaceSettings), s.handleSaveModelService)
			s.route(mutating(), http.MethodPost, "/workspaces/{workspace_id}/model-service/test", point(v1.PermWorkspaceSettings), s.handleTestModelService)
			// Official model usage and caps are workspace billing settings, not agent configuration.
			s.route(scoped(), http.MethodGet, "/workspaces/{workspace_id}/model-usage", point(v1.PermWorkspaceSettings), s.handleGetModelUsage)
			s.route(mutating(), http.MethodPut, "/workspaces/{workspace_id}/model-quota", point(v1.PermWorkspaceSettings), s.handleSaveModelQuota)
			s.route(scoped(), http.MethodGet, "/workspaces/{workspace_id}/agents", point(v1.PermAgentManageAny), s.handleListAgents)
			s.route(mutating(), http.MethodPost, "/workspaces/{workspace_id}/agents", noExternal(v1.PermAgentManageAny), s.handleCreateAgent)
			s.route(mutating(), http.MethodPost, "/workspaces/{workspace_id}/agents/{agent_id}/duplicate", noExternal(v1.PermAgentManageAny), s.handleDuplicateAgent)
			s.route(scoped(), http.MethodGet, "/workspaces/{workspace_id}/agents/{agent_id}", point(v1.PermAgentManageAny), s.handleGetAgent)
			s.route(mutating(), http.MethodPut, "/workspaces/{workspace_id}/agents/{agent_id}", noExternal(v1.PermAgentManageAny), s.handleUpdateAgent)
			s.route(mutating(), http.MethodPatch, "/workspaces/{workspace_id}/agents/{agent_id}", noExternal(v1.PermAgentManageAny), s.handleArchiveAgent)
			// Permission grants follow the caller: reads and writes target the caller's own grant (ADR-0010).
			s.route(scoped(), http.MethodGet, "/workspaces/{workspace_id}/agents/{agent_id}/permissions", human(), s.handleGetPermissionGrant)
			s.route(mutating(), http.MethodPut, "/workspaces/{workspace_id}/agents/{agent_id}/permissions", human(), s.handlePutPermissionGrant)
			s.route(scoped(), http.MethodGet, "/workspaces/{workspace_id}/agents/{agent_id}/versions", point(v1.PermAgentManageAny), s.handleListAgentVersions)
			s.route(mutating(), http.MethodPost, "/workspaces/{workspace_id}/agents/{agent_id}/versions/{version}/restore", human(), s.handleRestoreAgentVersion)
			// Always-on Bot mode layered onto existing agents.
			// Read/memory/todo/followup/wake routes use collab.topic.message so regular members' bots
			// can manage their own notes, todos, and followups; handlers restrict agent run tokens to self.
			// Config, watcher, and webhook mutations require workspace.agent.manage_any and block watcher/webhook provenance runs.
			s.route(scoped(), http.MethodGet, "/workspaces/{workspace_id}/agents/{agent_id}/bot", point(v1.PermTopicMessage), s.handleGetBot)
			s.route(mutating(), http.MethodPatch, "/workspaces/{workspace_id}/agents/{agent_id}/bot", noExternal(v1.PermAgentManageAny), s.handleUpdateBot)
			s.route(mutating(), http.MethodPost, "/workspaces/{workspace_id}/agents/{agent_id}/bot/enable", noExternal(v1.PermAgentManageAny), s.handleEnableBot)
			s.route(mutating(), http.MethodPost, "/workspaces/{workspace_id}/agents/{agent_id}/bot/disable", noExternal(v1.PermAgentManageAny), s.handleDisableBot)
			s.route(mutating(), http.MethodPost, "/workspaces/{workspace_id}/agents/{agent_id}/bot/pause", noExternal(v1.PermAgentManageAny), s.handlePauseBot)
			s.route(mutating(), http.MethodPost, "/workspaces/{workspace_id}/agents/{agent_id}/bot/resume", noExternal(v1.PermAgentManageAny), s.handleResumeBot)
			s.route(mutating(), http.MethodPost, "/workspaces/{workspace_id}/agents/{agent_id}/bot/wake", point(v1.PermTopicMessage), s.handleWakeBot)
			s.route(scoped(), http.MethodGet, "/workspaces/{workspace_id}/agents/{agent_id}/bot/memory", point(v1.PermTopicMessage), s.handleGetBotMemory)
			s.route(mutating(), http.MethodPut, "/workspaces/{workspace_id}/agents/{agent_id}/bot/memory", point(v1.PermTopicMessage), s.handleSetBotMemory)
			s.route(mutating(), http.MethodPost, "/workspaces/{workspace_id}/agents/{agent_id}/bot/memory/append", point(v1.PermTopicMessage), s.handleAppendBotMemory)
			s.route(mutating(), http.MethodDelete, "/workspaces/{workspace_id}/agents/{agent_id}/bot/memory", point(v1.PermTopicMessage), s.handleClearBotMemory)
			s.route(scoped(), http.MethodGet, "/workspaces/{workspace_id}/agents/{agent_id}/bot/memory/entries", point(v1.PermTopicMessage), s.handleListBotMemoryEntries)
			s.route(mutating(), http.MethodPost, "/workspaces/{workspace_id}/agents/{agent_id}/bot/memory/entries", point(v1.PermTopicMessage), s.handleCreateBotMemoryEntry)
			s.route(mutating(), http.MethodPatch, "/workspaces/{workspace_id}/agents/{agent_id}/bot/memory/entries/{entry_id}", point(v1.PermTopicMessage), s.handleUpdateBotMemoryEntry)
			s.route(mutating(), http.MethodDelete, "/workspaces/{workspace_id}/agents/{agent_id}/bot/memory/entries/{entry_id}", point(v1.PermTopicMessage), s.handleDeleteBotMemoryEntry)
			s.route(scoped(), http.MethodPost, "/workspaces/{workspace_id}/agents/{agent_id}/bot/memory/recall", point(v1.PermTopicMessage), s.handleRecallBotMemory)
			s.route(mutating(), http.MethodPost, "/workspaces/{workspace_id}/agents/{agent_id}/bot/memory/consolidate", point(v1.PermTopicMessage), s.handleConsolidateBotMemory)
			s.route(scoped(), http.MethodGet, "/workspaces/{workspace_id}/agents/{agent_id}/bot/todos", point(v1.PermTopicMessage), s.handleListBotTodos)
			s.route(mutating(), http.MethodPost, "/workspaces/{workspace_id}/agents/{agent_id}/bot/todos", point(v1.PermTopicMessage), s.handleCreateBotTodo)
			s.route(mutating(), http.MethodPatch, "/workspaces/{workspace_id}/agents/{agent_id}/bot/todos/{todo_id}", point(v1.PermTopicMessage), s.handleUpdateBotTodo)
			s.route(mutating(), http.MethodDelete, "/workspaces/{workspace_id}/agents/{agent_id}/bot/todos/{todo_id}", point(v1.PermTopicMessage), s.handleDeleteBotTodo)
			s.route(scoped(), http.MethodGet, "/workspaces/{workspace_id}/agents/{agent_id}/bot/followups", point(v1.PermTopicMessage), s.handleListBotFollowups)
			s.route(mutating(), http.MethodPost, "/workspaces/{workspace_id}/agents/{agent_id}/bot/followups", point(v1.PermTopicMessage), s.handleCreateBotFollowup)
			s.route(mutating(), http.MethodDelete, "/workspaces/{workspace_id}/agents/{agent_id}/bot/followups/{wakeup_id}", point(v1.PermTopicMessage), s.handleCancelBotFollowup)
			s.route(scoped(), http.MethodGet, "/workspaces/{workspace_id}/agents/{agent_id}/bot/wakeups", point(v1.PermTopicMessage), s.handleListBotWakeups)
			s.route(scoped(), http.MethodGet, "/workspaces/{workspace_id}/agents/{agent_id}/bot/archives", point(v1.PermTopicMessage), s.handleListBotArchives)
			s.route(scoped(), http.MethodGet, "/workspaces/{workspace_id}/agents/{agent_id}/bot/archives/{epoch}/messages", point(v1.PermTopicMessage), s.handleListBotArchiveMessages)
			s.route(scoped(), http.MethodGet, "/workspaces/{workspace_id}/agents/{agent_id}/bot/watchers", point(v1.PermTopicMessage), s.handleListBotWatchers)
			s.route(mutating(), http.MethodPost, "/workspaces/{workspace_id}/agents/{agent_id}/bot/watchers", noExternal(v1.PermAgentManageAny), s.handleCreateBotWatcher)
			s.route(mutating(), http.MethodPatch, "/workspaces/{workspace_id}/agents/{agent_id}/bot/watchers/{watcher_id}", noExternal(v1.PermAgentManageAny), s.handleUpdateBotWatcher)
			s.route(mutating(), http.MethodDelete, "/workspaces/{workspace_id}/agents/{agent_id}/bot/watchers/{watcher_id}", noExternal(v1.PermAgentManageAny), s.handleDeleteBotWatcher)
			s.route(mutating(), http.MethodPost, "/workspaces/{workspace_id}/agents/{agent_id}/bot/watchers/{watcher_id}/run", noExternal(v1.PermAgentManageAny), s.handleRunBotWatcher)
			s.route(scoped(), http.MethodGet, "/workspaces/{workspace_id}/agents/{agent_id}/bot/webhooks", point(v1.PermTopicMessage), s.handleListBotWebhooks)
			// One-time plaintext webhook secrets validate Idempotency-Key without caching bodies in idempotency_keys.
			s.route(scoped(s.idempotent("auth")), http.MethodPost, "/workspaces/{workspace_id}/agents/{agent_id}/bot/webhooks", noExternal(v1.PermAgentManageAny), s.handleCreateBotWebhook)
			s.route(mutating(), http.MethodPatch, "/workspaces/{workspace_id}/agents/{agent_id}/bot/webhooks/{webhook_id}", noExternal(v1.PermAgentManageAny), s.handleUpdateBotWebhook)
			s.route(mutating(), http.MethodDelete, "/workspaces/{workspace_id}/agents/{agent_id}/bot/webhooks/{webhook_id}", noExternal(v1.PermAgentManageAny), s.handleDeleteBotWebhook)
			s.route(scoped(s.idempotent("auth")), http.MethodPost, "/workspaces/{workspace_id}/agents/{agent_id}/bot/webhooks/{webhook_id}/rotate-secret", noExternal(v1.PermAgentManageAny), s.handleRotateBotWebhookSecret)
			s.route(mutating(), http.MethodPost, "/workspaces/{workspace_id}/agents/{agent_id}/bot/webhooks/{webhook_id}/test", noExternal(v1.PermAgentManageAny), s.handleTestBotWebhook)
			// Bot human takeover workflow: agents may request/list/cancel their own pending cards; taking control, releasing, completing, and skipping are strictly human-only.
			s.route(scoped(), http.MethodGet, "/workspaces/{workspace_id}/agents/{agent_id}/bot/takeovers", point(v1.PermTopicMessage), s.handleListBotTakeovers)
			s.route(mutating(), http.MethodPost, "/workspaces/{workspace_id}/agents/{agent_id}/bot/takeovers", point(v1.PermTopicMessage), s.handleRequestBotTakeover)
			s.route(mutating(), http.MethodPost, "/workspaces/{workspace_id}/agents/{agent_id}/bot/takeovers/{takeover_id}/start", human(), s.handleStartBotTakeover)
			s.route(mutating(), http.MethodPost, "/workspaces/{workspace_id}/agents/{agent_id}/bot/takeovers/{takeover_id}/release", human(), s.handleReleaseBotTakeover)
			s.route(mutating(), http.MethodPost, "/workspaces/{workspace_id}/agents/{agent_id}/bot/takeovers/{takeover_id}/complete", human(), s.handleCompleteBotTakeover)
			s.route(mutating(), http.MethodPost, "/workspaces/{workspace_id}/agents/{agent_id}/bot/takeovers/{takeover_id}/skip", human(), s.handleSkipBotTakeover)
			s.route(mutating(), http.MethodPost, "/workspaces/{workspace_id}/agents/{agent_id}/bot/takeovers/{takeover_id}/cancel", point(v1.PermTopicMessage), s.handleCancelBotTakeover)
			// Bot remote browser/desktop stage relay: interactive human surfaces only.
			s.route(scoped(), http.MethodGet, "/workspaces/{workspace_id}/agents/{agent_id}/bot/stage", human(), s.handleGetBotStage)
			s.route(scoped(), http.MethodPost, "/workspaces/{workspace_id}/agents/{agent_id}/bot/stage/tickets", human(), s.handleCreateBotStageTicket)
			s.route(scoped(), http.MethodPost, "/workspaces/{workspace_id}/agents/{agent_id}/bot/stage/screenshot", human(), s.handleBotStageScreenshot)
			// Bot dynamic virtual desktop pool operations: exec/copy require the Bot's own active run token.
			s.route(scoped(), http.MethodGet, "/workspaces/{workspace_id}/agents/{agent_id}/bot/virtual-desktop", point(v1.PermTopicMessage), s.handleGetBotVirtualDesktop)
			s.route(scoped(), http.MethodPost, "/workspaces/{workspace_id}/agents/{agent_id}/bot/virtual-desktop/acquire", point(v1.PermTopicMessage), s.handleAcquireBotVirtualDesktop)
			s.route(scoped(), http.MethodPost, "/workspaces/{workspace_id}/agents/{agent_id}/bot/virtual-desktop/exec", point(v1.PermTopicMessage), s.handleExecBotVirtualDesktop)
			s.route(scoped(), http.MethodPost, "/workspaces/{workspace_id}/agents/{agent_id}/bot/virtual-desktop/copy-in", point(v1.PermTopicMessage), s.handleCopyInBotVirtualDesktop)
			s.route(scoped(), http.MethodGet, "/workspaces/{workspace_id}/agents/{agent_id}/bot/virtual-desktop/copy-out", point(v1.PermTopicMessage), s.handleCopyOutBotVirtualDesktop)
			s.route(scoped(), http.MethodPost, "/workspaces/{workspace_id}/agents/{agent_id}/bot/virtual-desktop/stop", point(v1.PermTopicMessage), s.handleStopBotVirtualDesktop)
			s.route(scoped(), http.MethodPost, "/workspaces/{workspace_id}/agents/{agent_id}/bot/virtual-desktop/reset", point(v1.PermTopicMessage), s.handleResetBotVirtualDesktop)
			s.route(scoped(), http.MethodPost, "/workspaces/{workspace_id}/agents/{agent_id}/bot/virtual-desktop/release", point(v1.PermTopicMessage), s.handleReleaseBotVirtualDesktop)
			// Agent external integrations hub (Feishu bidirectional messaging and extensible future providers).
			s.route(scoped(), http.MethodGet, "/workspaces/{workspace_id}/integrations/catalog", point(v1.PermTopicMessage), s.handleIntegrationCatalog)
			s.route(scoped(), http.MethodGet, "/workspaces/{workspace_id}/agents/{agent_id}/integrations", point(v1.PermTopicMessage), s.handleListAgentIntegrations)
			s.route(mutating(), http.MethodPost, "/workspaces/{workspace_id}/agents/{agent_id}/integrations", noExternal(v1.PermAgentManageAny), s.handleCreateAgentIntegration)
			s.route(scoped(), http.MethodGet, "/workspaces/{workspace_id}/agents/{agent_id}/integrations/{integration_id}", point(v1.PermTopicMessage), s.handleGetAgentIntegration)
			s.route(mutating(), http.MethodPatch, "/workspaces/{workspace_id}/agents/{agent_id}/integrations/{integration_id}", noExternal(v1.PermAgentManageAny), s.handleUpdateAgentIntegration)
			s.route(mutating(), http.MethodDelete, "/workspaces/{workspace_id}/agents/{agent_id}/integrations/{integration_id}", noExternal(v1.PermAgentManageAny), s.handleDeleteAgentIntegration)
			s.route(mutating(), http.MethodPost, "/workspaces/{workspace_id}/agents/{agent_id}/integrations/{integration_id}/test", noExternal(v1.PermAgentManageAny), s.handleTestAgentIntegration)
			s.route(mutating(), http.MethodPost, "/workspaces/{workspace_id}/agents/{agent_id}/integrations/{integration_id}/reconnect", noExternal(v1.PermAgentManageAny), s.handleReconnectAgentIntegration)
			s.route(mutating(), http.MethodPost, "/workspaces/{workspace_id}/agents/{agent_id}/integrations/{integration_id}/send", point(v1.PermTopicMessage), s.handleSendAgentIntegrationMessage)
			s.route(scoped(), http.MethodGet, "/workspaces/{workspace_id}/agents/{agent_id}/integrations/{integration_id}/threads", point(v1.PermTopicMessage), s.handleListAgentIntegrationThreads)
			s.route(mutating(), http.MethodDelete, "/workspaces/{workspace_id}/agents/{agent_id}/integrations/{integration_id}/threads/{thread_id}", noExternal(v1.PermAgentManageAny), s.handleUnbindAgentIntegrationThread)
			s.route(scoped(), http.MethodPost, "/workspaces/{workspace_id}/agents/{agent_id}/integrations/feishu/qr/begin", human(), s.handleBeginFeishuQR)
			s.route(scoped(), http.MethodPost, "/workspaces/{workspace_id}/agents/{agent_id}/integrations/feishu/qr/poll", human(), s.handlePollFeishuQR)
			s.route(scoped(), http.MethodGet, "/workspaces/{workspace_id}/topics", point(v1.PermTopicMessage), s.handleListTopics)
			s.route(mutating(), http.MethodPost, "/workspaces/{workspace_id}/topics", point(v1.PermTopicCreate), s.handleCreateTopic)
			s.route(scoped(), http.MethodGet, "/workspaces/{workspace_id}/topics/{topic_id}", point(v1.PermTopicMessage), s.handleGetTopic)
			s.route(mutating(), http.MethodPatch, "/workspaces/{workspace_id}/topics/{topic_id}", point(v1.PermTopicManage), s.handleUpdateTopic)
			s.route(scoped(), http.MethodGet, "/workspaces/{workspace_id}/topics/{topic_id}/messages", point(v1.PermTopicMessage), s.handleListMessages)
			s.route(scoped(), http.MethodGet, "/workspaces/{workspace_id}/topics/{topic_id}/messages/{message_id}", point(v1.PermTopicMessage), s.handleGetMessage)
			s.route(scoped(), http.MethodGet, "/workspaces/{workspace_id}/topics/{topic_id}/attachments", point(v1.PermTopicMessage), s.handleListTopicAttachments)
			s.route(scoped(), http.MethodGet, "/workspaces/{workspace_id}/topics/{topic_id}/resources", point(v1.PermTopicMessage), s.handleListTopicResources)
			s.route(scoped(), http.MethodGet, "/workspaces/{workspace_id}/topics/{topic_id}/decisions", point(v1.PermTopicMessage), s.handleListTopicDecisions)
			s.route(mutating(), http.MethodPost, "/workspaces/{workspace_id}/topics/{topic_id}/decisions", point(v1.PermTopicMessage), s.handleCreateTopicDecision)
			s.route(scoped(), http.MethodGet, "/workspaces/{workspace_id}/topics/{topic_id}/decisions/{decision_id}", point(v1.PermTopicMessage), s.handleGetTopicDecision)
			s.route(mutating(), http.MethodPatch, "/workspaces/{workspace_id}/topics/{topic_id}/decisions/{decision_id}", point(v1.PermTopicMessage), s.handleUpdateTopicDecision)
			s.route(mutating(), http.MethodDelete, "/workspaces/{workspace_id}/topics/{topic_id}/decisions/{decision_id}", point(v1.PermTopicMessage), s.handleDeleteTopicDecision)
			s.route(mutating(), http.MethodPost, "/workspaces/{workspace_id}/topics/{topic_id}/messages", point(v1.PermTopicMessage), s.handlePostMessage)
			s.route(mutating(), http.MethodPost, "/workspaces/{workspace_id}/topics/{topic_id}/messages/{message_id}/withdraw", point(v1.PermTopicMessage), s.handleWithdrawMessage)
			s.route(mutating(), http.MethodPost, "/workspaces/{workspace_id}/topics/{topic_id}/messages/{message_id}/interactions/{block_id}/submit", point(v1.PermTopicMessage), s.handleSubmitMessageInteraction)
			s.route(mutating(), http.MethodPost, "/workspaces/{workspace_id}/topics/{topic_id}/handoffs", point(v1.PermTopicMessage), s.handleHandoff)
			s.route(mutating(), http.MethodPost, "/workspaces/{workspace_id}/topics/{topic_id}/rounds/{round_id}/end", point(v1.PermTopicMessage), s.handleEndRound)
			s.route(mutating(), http.MethodPost, "/workspaces/{workspace_id}/topics/{topic_id}/subtopics", point(v1.PermSubtopicCreate), s.handleCreateSubtopic)
			s.route(mutating(), http.MethodPost, "/workspaces/{workspace_id}/topics/{topic_id}/start", point(v1.PermTopicMessage), s.handleStartTopic)
			s.route(mutating(), http.MethodPost, "/workspaces/{workspace_id}/topics/{topic_id}/conclusions", point(v1.PermTopicManage), s.handlePostConclusion)
			s.route(scoped(), http.MethodGet, "/workspaces/{workspace_id}/topics/{topic_id}/work-items", point(v1.PermTopicMessage), s.handleListWorkItems)
			s.route(scoped(), http.MethodGet, "/workspaces/{workspace_id}/topics/{topic_id}/takeovers", point(v1.PermTopicMessage), s.handleListTopicTakeovers)
			// Topic live stage relay: interactive human preview and takeover scoped to one topic agent.
			s.route(scoped(), http.MethodGet, "/workspaces/{workspace_id}/topics/{topic_id}/stage", human(), s.handleGetTopicStage)
			s.route(scoped(), http.MethodPost, "/workspaces/{workspace_id}/topics/{topic_id}/stage/tickets", human(), s.handleCreateTopicStageTicket)
			s.route(scoped(), http.MethodPost, "/workspaces/{workspace_id}/topics/{topic_id}/stage/screenshot", human(), s.handleTopicStageScreenshot)

			s.route(scoped(), http.MethodGet, "/workspaces/{workspace_id}/work-groups", point(v1.PermWorkGroupManage), s.handleListWorkGroups)
			s.route(mutating(), http.MethodPost, "/workspaces/{workspace_id}/work-groups", point(v1.PermWorkGroupManage), s.handleCreateWorkGroup)
			s.route(mutating(), http.MethodPost, "/workspaces/{workspace_id}/work-groups/{group_id}/duplicate", point(v1.PermWorkGroupManage), s.handleDuplicateWorkGroup)
			s.route(scoped(), http.MethodGet, "/workspaces/{workspace_id}/work-groups/{group_id}", point(v1.PermWorkGroupManage), s.handleGetWorkGroup)
			s.route(mutating(), http.MethodPut, "/workspaces/{workspace_id}/work-groups/{group_id}", point(v1.PermWorkGroupManage), s.handleUpdateWorkGroup)
			s.route(mutating(), http.MethodPatch, "/workspaces/{workspace_id}/work-groups/{group_id}/archive", point(v1.PermWorkGroupManage), s.handleArchiveWorkGroup)
			s.route(mutating(), http.MethodDelete, "/workspaces/{workspace_id}/work-groups/{group_id}", point(v1.PermWorkGroupManage), s.handleDeleteWorkGroup)

			// Automation recipes: agent steps, natural-language branches, loops and schedules.
			// The same builder is used from the sidebar and from a work group; `work_group_id` scopes a recipe to the roster.
			s.route(scoped(), http.MethodGet, "/workspaces/{workspace_id}/automations", point(v1.PermAutomationManage), s.handleListWorkflows)
			s.route(mutating(), http.MethodPost, "/workspaces/{workspace_id}/automations", noExternal(v1.PermAutomationManage), s.handleCreateWorkflow)
			s.route(mutating(), http.MethodPost, "/workspaces/{workspace_id}/automations/{workflow_id}/duplicate", noExternal(v1.PermAutomationManage), s.handleDuplicateWorkflow)
			s.route(scoped(), http.MethodGet, "/workspaces/{workspace_id}/automations/{workflow_id}", point(v1.PermAutomationManage), s.handleGetWorkflow)
			s.route(mutating(), http.MethodPut, "/workspaces/{workspace_id}/automations/{workflow_id}", noExternal(v1.PermAutomationManage), s.handleUpdateWorkflow)
			s.route(mutating(), http.MethodPatch, "/workspaces/{workspace_id}/automations/{workflow_id}/archive", noExternal(v1.PermAutomationManage), s.handleArchiveWorkflow)
			s.route(mutating(), http.MethodDelete, "/workspaces/{workspace_id}/automations/{workflow_id}", noExternal(v1.PermAutomationManage), s.handleDeleteWorkflow)
			s.route(mutating(), http.MethodPost, "/workspaces/{workspace_id}/automations/{workflow_id}/runs", noExternal(v1.PermAutomationManage), s.handleRunWorkflow)
			s.route(scoped(), http.MethodGet, "/workspaces/{workspace_id}/automations/{workflow_id}/runs", point(v1.PermAutomationManage), s.handleListWorkflowRuns)
			s.route(scoped(), http.MethodGet, "/workspaces/{workspace_id}/automations/{workflow_id}/runs/{run_id}", point(v1.PermAutomationManage), s.handleGetWorkflowRun)
			s.route(scoped(), http.MethodPost, "/workspaces/{workspace_id}/automations/{workflow_id}/runs/{run_id}/shadow", noExternal(v1.PermAutomationManage), s.handleShadowRun)

			// Workspace-level public link candidates: picked directly in the project form and recorded automatically on save.
			s.route(scoped(), http.MethodGet, "/workspaces/{workspace_id}/links", point(v1.PermProjectRead), s.handleListWorkspaceLinks)
			s.route(scoped(), http.MethodGet, "/workspaces/{workspace_id}/projects", point(v1.PermProjectRead), s.handleListProjects)
			s.route(mutating(), http.MethodPost, "/workspaces/{workspace_id}/projects", point(v1.PermProjectManage), s.handleCreateProject)
			s.route(scoped(), http.MethodGet, "/workspaces/{workspace_id}/projects/{project_id}", point(v1.PermProjectRead), s.handleGetProject)
			s.route(mutating(), http.MethodPatch, "/workspaces/{workspace_id}/projects/{project_id}", point(v1.PermProjectManage), s.handleUpdateProject)
			s.route(mutating(), http.MethodPatch, "/workspaces/{workspace_id}/projects/{project_id}/archive", point(v1.PermProjectManage), s.handleArchiveProject)
			s.route(mutating(), http.MethodDelete, "/workspaces/{workspace_id}/projects/{project_id}", point(v1.PermProjectManage), s.handleDeleteProject)
			s.route(mutating(), http.MethodPut, "/workspaces/{workspace_id}/projects/{project_id}/apps/{app_id}", point(v1.PermProjectManage), s.handleLinkProjectApp)
			s.route(mutating(), http.MethodDelete, "/workspaces/{workspace_id}/projects/{project_id}/apps/{app_id}", point(v1.PermProjectManage), s.handleUnlinkProjectApp)
			s.route(scoped(), http.MethodGet, "/workspaces/{workspace_id}/runs/{run_id}", point(v1.PermTopicMessage), s.handleGetRun)
			s.route(scoped(), http.MethodGet, "/workspaces/{workspace_id}/topics/{topic_id}/runs", point(v1.PermTopicMessage), s.handleListTopicRuns)
			s.route(scoped(), http.MethodGet, "/workspaces/{workspace_id}/runs/{run_id}/operations", point(v1.PermTopicMessage), s.handleListRunOperations)
			s.route(scoped(), http.MethodGet, "/workspaces/{workspace_id}/runs/{run_id}/logs", point(v1.PermTopicMessage), s.handleRunLogs)
			s.route(scoped(), http.MethodGet, "/workspaces/{workspace_id}/runs/{run_id}/logs/stream", point(v1.PermTopicMessage), s.handleStreamRunLogs)
			s.route(mutating(), http.MethodPost, "/workspaces/{workspace_id}/runs/{run_id}/cancel", point(v1.PermTopicMessage), s.handleCancelRun)
			s.route(mutating(), http.MethodPost, "/workspaces/{workspace_id}/runs/{run_id}/retry", point(v1.PermTopicMessage), s.handleRetryRun)
			s.route(mutating(), http.MethodPost, "/workspaces/{workspace_id}/topics/{topic_id}/cancel", point(v1.PermTopicMessage), s.handleCancelTopic)
			s.route(mutating(), http.MethodPost, "/workspaces/{workspace_id}/operations/{operation_id}/decision", human(), s.handleDecideOperation)
			// Onboarding session state: no workspace_id in the path; the handler filters by the caller's workspace,
			// returns 404 outside it, and never reveals whether the session exists elsewhere.
			s.route(protected, http.MethodGet, "/install/sessions/{session_id}", human(), s.handleInstallSession)
			s.route(scoped(), http.MethodGet, "/workspaces/{workspace_id}/machines", point(v1.PermInfraRead), s.handleListMachines)
			s.route(mutating(), http.MethodPost, "/workspaces/{workspace_id}/machines/connect-tokens", point(v1.PermMachineConnect), s.handleCreateConnectToken)
			// Desktop local runtime: a member manages the runtime bundled with the app on their own computer.
			s.route(scoped(), http.MethodGet, "/workspaces/{workspace_id}/machines/local-runtime", point(v1.PermLocalRuntime), s.handleGetLocalRuntimeStatus)
			s.route(mutating(), http.MethodPost, "/workspaces/{workspace_id}/machines/local-runtime/connect-tokens", point(v1.PermLocalRuntime), s.handleCreateLocalRuntimeToken)
			s.route(mutating(), http.MethodDelete, "/workspaces/{workspace_id}/machines/local-runtime", point(v1.PermLocalRuntime), s.handleDisconnectLocalRuntime)
			// Daemon version rollout: writes desired versions in bulk, derives progress from machine rows, and cancel only withdraws inactive targets.
			s.route(scoped(), http.MethodGet, "/workspaces/{workspace_id}/machines/update-target", point(v1.PermInfraRead), s.handleGetMachineUpdateTarget)
			s.route(mutating(), http.MethodPost, "/workspaces/{workspace_id}/machines/updates", point(v1.PermMachineUpdate), s.handleRequestMachineUpdate)
			s.route(scoped(), http.MethodGet, "/workspaces/{workspace_id}/machines/updates/{operation_id}", point(v1.PermInfraRead), s.handleGetMachineUpdate)
			s.route(mutating(), http.MethodPost, "/workspaces/{workspace_id}/machines/updates/{operation_id}/cancel", point(v1.PermMachineUpdate), s.handleCancelMachineUpdate)
			s.route(mutating(), http.MethodDelete, "/workspaces/{workspace_id}/machines/{machine_id}", point(v1.PermMachineRevoke), s.handleRevokeMachine)
			s.route(mutating(), http.MethodPost, "/workspaces/{workspace_id}/machines/{machine_id}/restore", point(v1.PermMachineRevoke), s.handleRestoreMachine)
			s.route(mutating(), http.MethodPatch, "/workspaces/{workspace_id}/machines/{machine_id}", point(v1.PermMachineRename), s.handleRenameMachine)
			s.route(scoped(), http.MethodGet, "/workspaces/{workspace_id}/machines/{machine_id}/collector", point(v1.PermInfraRead), s.handleMachineCollector)
			s.route(mutating(), http.MethodPut, "/workspaces/{workspace_id}/machines/{machine_id}/collector", point(v1.PermMachineCollector), s.handleMachineCollector)
			s.route(scoped(), http.MethodGet, "/workspaces/{workspace_id}/machines/{machine_id}/virtual-desktop-pool", point(v1.PermInfraRead), s.handleGetMachineVirtualDesktopPool)
			s.route(mutating(), http.MethodPut, "/workspaces/{workspace_id}/machines/{machine_id}/virtual-desktop-pool", point(v1.PermMachineVirtualDesktop), s.handleSaveMachineVirtualDesktopPool)
			s.route(scoped(), http.MethodGet, "/workspaces/{workspace_id}/virtual-desktops", point(v1.PermInfraRead), s.handleListVirtualDesktops)
			s.route(mutating(), http.MethodPost, "/workspaces/{workspace_id}/virtual-desktops/{desktop_id}/stop", point(v1.PermMachineVirtualDesktop), s.handleStopVirtualDesktop)
			s.route(mutating(), http.MethodPost, "/workspaces/{workspace_id}/virtual-desktops/{desktop_id}/reset", point(v1.PermMachineVirtualDesktop), s.handleResetVirtualDesktop)
			s.route(mutating(), http.MethodPost, "/workspaces/{workspace_id}/virtual-desktops/{desktop_id}/upgrade", point(v1.PermMachineVirtualDesktop), s.handleUpgradeVirtualDesktop)
			s.route(mutating(), http.MethodDelete, "/workspaces/{workspace_id}/virtual-desktops/{desktop_id}", point(v1.PermMachineVirtualDesktop), s.handleReleaseVirtualDesktop)
			s.route(scoped(), http.MethodGet, "/workspaces/{workspace_id}/machines/{machine_id}/runtime-skills", point(v1.PermInfraRead), s.handleListRuntimeSkills)
			s.route(scoped(), http.MethodGet, "/workspaces/{workspace_id}/machines/{machine_id}/runtime-mcp-servers", point(v1.PermInfraRead), s.handleListRuntimeMCPServers)
			// Re-detect the tool catalog (model picker refresh): only marks the request, the result arrives with the next heartbeat.
			s.route(mutating(), http.MethodPost, "/workspaces/{workspace_id}/machines/{machine_id}/tool-probe", point(v1.PermInfraRead), s.handleRequestToolProbe)
			s.route(scoped(), http.MethodGet, "/workspaces/{workspace_id}/infra/support-matrix", point(v1.PermInfraRead), s.handleInfraSupportMatrix)
			s.route(scoped(), http.MethodGet, "/workspaces/{workspace_id}/clusters", point(v1.PermInfraRead), s.handleListClusters)
			s.route(mutating(), http.MethodPost, "/workspaces/{workspace_id}/clusters", point(v1.PermClusterCreate), s.handleCreateCluster)
			s.route(mutating(), http.MethodPost, "/workspaces/{workspace_id}/clusters/prechecks", point(v1.PermClusterCreate), s.handlePrecheckCluster)
			s.route(scoped(), http.MethodGet, "/workspaces/{workspace_id}/clusters/{cluster_id}", point(v1.PermInfraRead), s.handleGetCluster)
			s.route(mutating(), http.MethodPost, "/workspaces/{workspace_id}/clusters/{cluster_id}/reconcile", point(v1.PermClusterCreate), s.handleReconcileCluster)
			s.route(mutating(), http.MethodPost, "/workspaces/{workspace_id}/clusters/{cluster_id}/connectivity-checks", point(v1.PermClusterAdopt), s.handleReconnectCluster)
			s.route(mutating(), http.MethodPut, "/workspaces/{workspace_id}/clusters/{cluster_id}/credential", point(v1.PermClusterAdopt), s.handleRotateClusterCredential)
			s.route(mutating(), http.MethodPost, "/workspaces/{workspace_id}/clusters/{cluster_id}/detach", point(v1.PermClusterDetach), s.handleDetachCluster)
			s.route(mutating(), http.MethodPost, "/workspaces/{workspace_id}/clusters/{cluster_id}/destroy", point(v1.PermClusterDestroy), s.handleDestroyCluster)
			s.route(scoped(), http.MethodGet, "/workspaces/{workspace_id}/clusters/{cluster_id}/nodes", point(v1.PermInfraRead), s.handleListNodes)
			s.route(mutating(), http.MethodPost, "/workspaces/{workspace_id}/clusters/{cluster_id}/nodes", point(v1.PermNodeManage), s.handleJoinNode)
			s.route(mutating(), http.MethodPost, "/workspaces/{workspace_id}/clusters/{cluster_id}/nodes/{node_id}/drain", point(v1.PermNodeManage), s.handleDrainNode)
			s.route(mutating(), http.MethodPost, "/workspaces/{workspace_id}/clusters/{cluster_id}/nodes/{node_id}/remove", point(v1.PermNodeManage), s.handleRemoveNode)
			// Live Kubernetes workbench endpoints scoped to one cluster.
			s.route(scoped(), http.MethodGet, "/workspaces/{workspace_id}/clusters/{cluster_id}/k8s/summary", point(v1.PermInfraRead), s.handleGetKubeSummary)
			s.route(scoped(), http.MethodGet, "/workspaces/{workspace_id}/clusters/{cluster_id}/k8s/resources/{kind}", point(v1.PermInfraRead), s.handleListKubeResources)
			s.route(scoped(), http.MethodGet, "/workspaces/{workspace_id}/clusters/{cluster_id}/k8s/resource", point(v1.PermInfraRead), s.handleGetKubeResource)
			s.route(mutating(), http.MethodPut, "/workspaces/{workspace_id}/clusters/{cluster_id}/k8s/resource", point(v1.PermNodeManage), s.handleUpdateKubeResource)
			s.route(mutating(), http.MethodDelete, "/workspaces/{workspace_id}/clusters/{cluster_id}/k8s/resource", point(v1.PermNodeManage), s.handleDeleteKubeResource)
			s.route(mutating(), http.MethodPost, "/workspaces/{workspace_id}/clusters/{cluster_id}/k8s/apply", point(v1.PermNodeManage), s.handleApplyKubeYAML)
			s.route(mutating(), http.MethodPost, "/workspaces/{workspace_id}/clusters/{cluster_id}/k8s/workloads/scale", point(v1.PermNodeManage), s.handleScaleKubeWorkload)
			s.route(mutating(), http.MethodPost, "/workspaces/{workspace_id}/clusters/{cluster_id}/k8s/workloads/restart", point(v1.PermNodeManage), s.handleRestartKubeWorkload)
			s.route(mutating(), http.MethodPost, "/workspaces/{workspace_id}/clusters/{cluster_id}/k8s/nodes/cordon", point(v1.PermNodeManage), s.handleCordonKubeNode)
			s.route(mutating(), http.MethodPost, "/workspaces/{workspace_id}/clusters/{cluster_id}/k8s/namespaces", point(v1.PermNodeManage), s.handleCreateKubeNamespace)
			s.route(mutating(), http.MethodPost, "/workspaces/{workspace_id}/clusters/{cluster_id}/k8s/cronjobs/trigger", point(v1.PermNodeManage), s.handleTriggerKubeCronJob)
			s.route(scoped(), http.MethodGet, "/workspaces/{workspace_id}/clusters/{cluster_id}/k8s/pods/{namespace}/{pod}/logs", point(v1.PermNodeManage), s.handleKubePodLogs)
			s.route(scoped(), http.MethodGet, "/workspaces/{workspace_id}/infra-operations", point(v1.PermInfraRead), s.handleListOperations)
			s.route(scoped(), http.MethodGet, "/workspaces/{workspace_id}/infra-operations/{operation_id}", point(v1.PermInfraRead), s.handleGetOperation)
			s.route(mutating(), http.MethodPost, "/workspaces/{workspace_id}/infra-operations/{operation_id}/retry", point(v1.PermNodeManage), s.handleRetryOperation)
			s.route(mutating(), http.MethodPost, "/workspaces/{workspace_id}/infra-operations/{operation_id}/cancel", point(v1.PermNodeManage), s.handleCancelOperation)

			s.route(scoped(), http.MethodGet, "/workspaces/{workspace_id}/environments", point(v1.PermInfraRead), s.handleListEnvironments)
			s.route(mutating(), http.MethodPost, "/workspaces/{workspace_id}/environments", point(v1.PermEnvManage), s.handleCreateEnvironment)
			s.route(scoped(), http.MethodGet, "/workspaces/{workspace_id}/environments/{environment_id}", point(v1.PermInfraRead), s.handleGetEnvironment)
			s.route(mutating(), http.MethodPatch, "/workspaces/{workspace_id}/environments/{environment_id}", point(v1.PermEnvManage), s.handleUpdateEnvironment)
			s.route(mutating(), http.MethodDelete, "/workspaces/{workspace_id}/environments/{environment_id}", point(v1.PermEnvManage), s.handleDeleteEnvironment)
			s.route(mutating(), http.MethodPost, "/workspaces/{workspace_id}/environments/{environment_id}/clusters", point(v1.PermEnvManage), s.handleAddEnvironmentCluster)
			s.route(mutating(), http.MethodDelete, "/workspaces/{workspace_id}/environments/{environment_id}/clusters/{cluster_id}", point(v1.PermEnvManage), s.handleRemoveEnvironmentCluster)
			s.route(scoped(), http.MethodGet, "/workspaces/{workspace_id}/environments/{environment_id}/scopes", point(v1.PermInfraRead), s.handleListScopes)
			s.route(scoped(), http.MethodGet, "/workspaces/{workspace_id}/environments/{environment_id}/deployment-targets", point(v1.PermInfraRead), s.handleListDeploymentTargets)
			s.route(scoped(), http.MethodGet, "/workspaces/{workspace_id}/environments/{environment_id}/services", point(v1.PermInfraRead), s.handleListEnvironmentServices)

			s.route(scoped(), http.MethodGet, "/workspaces/{workspace_id}/apps/{app_id}/environments", point(v1.PermAppRead), s.handleListAppEnvironments)
			s.route(scoped(), http.MethodGet, "/workspaces/{workspace_id}/apps/{app_id}/environments/{environment_id}/scope", point(v1.PermAppRead), s.handleGetScope)
			s.route(mutating(), http.MethodPut, "/workspaces/{workspace_id}/apps/{app_id}/environments/{environment_id}/scope", point(v1.PermAppConfigSave), s.handleSaveScope)
			s.route(mutating(), http.MethodDelete, "/workspaces/{workspace_id}/apps/{app_id}/environments/{environment_id}/scope", point(v1.PermEnvManage), s.handleDeleteScope)

			s.route(scoped(), http.MethodGet, "/workspaces/{workspace_id}/ingresses", point(v1.PermInfraRead), s.handleListIngresses)
			s.route(mutating(), http.MethodPost, "/workspaces/{workspace_id}/ingresses", point(v1.PermIngressManage), s.handleCreateIngress)
			s.route(scoped(), http.MethodGet, "/workspaces/{workspace_id}/ingresses/{ingress_id}", point(v1.PermInfraRead), s.handleGetIngress)
			s.route(mutating(), http.MethodPatch, "/workspaces/{workspace_id}/ingresses/{ingress_id}", point(v1.PermIngressManage), s.handleUpdateIngress)
			s.route(mutating(), http.MethodDelete, "/workspaces/{workspace_id}/ingresses/{ingress_id}", point(v1.PermIngressManage), s.handleDeleteIngress)
			s.route(mutating(), http.MethodPost, "/workspaces/{workspace_id}/ingresses/{ingress_id}/verify", point(v1.PermIngressManage), s.handleVerifyIngress)
			s.route(mutating(), http.MethodPost, "/workspaces/{workspace_id}/ingresses/{ingress_id}/apply", point(v1.PermIngressManage), s.handleApplyIngress)

			s.route(scoped(), http.MethodGet, "/workspaces/{workspace_id}/dns-providers", point(v1.PermInfraRead), s.handleListDNSProviders)
			s.route(scoped(), http.MethodGet, "/workspaces/{workspace_id}/dns-credentials", point(v1.PermInfraRead), s.handleListDNSCredentials)
			s.route(mutating(), http.MethodPost, "/workspaces/{workspace_id}/dns-credentials", point(v1.PermCertManage), s.handleCreateDNSCredential)
			s.route(scoped(), http.MethodGet, "/workspaces/{workspace_id}/dns-credentials/{credential_id}", point(v1.PermInfraRead), s.handleGetDNSCredential)
			s.route(mutating(), http.MethodPatch, "/workspaces/{workspace_id}/dns-credentials/{credential_id}", point(v1.PermCertManage), s.handleUpdateDNSCredential)
			s.route(mutating(), http.MethodDelete, "/workspaces/{workspace_id}/dns-credentials/{credential_id}", point(v1.PermCertManage), s.handleDeleteDNSCredential)

			s.route(scoped(), http.MethodGet, "/workspaces/{workspace_id}/certificates", point(v1.PermInfraRead), s.handleListCertificates)
			s.route(mutating(), http.MethodPost, "/workspaces/{workspace_id}/certificates", point(v1.PermCertManage), s.handleImportCertificate)
			s.route(mutating(), http.MethodPost, "/workspaces/{workspace_id}/certificates/issue", point(v1.PermCertManage), s.handleIssueCertificate)
			s.route(scoped(), http.MethodGet, "/workspaces/{workspace_id}/certificates/{certificate_id}", point(v1.PermInfraRead), s.handleGetCertificate)
			s.route(mutating(), http.MethodPatch, "/workspaces/{workspace_id}/certificates/{certificate_id}", point(v1.PermCertManage), s.handleUpdateCertificate)
			s.route(mutating(), http.MethodPost, "/workspaces/{workspace_id}/certificates/{certificate_id}/renew", point(v1.PermCertManage), s.handleRenewCertificate)
			s.route(mutating(), http.MethodPost, "/workspaces/{workspace_id}/certificates/{certificate_id}/sync", point(v1.PermCertManage), s.handleSyncCertificate)
			s.route(mutating(), http.MethodDelete, "/workspaces/{workspace_id}/certificates/{certificate_id}", point(v1.PermCertManage), s.handleDeleteCertificate)

			s.route(scoped(), http.MethodGet, "/workspaces/{workspace_id}/apps", point(v1.PermAppRead), s.handleListApps)
			s.route(mutating(), http.MethodPost, "/workspaces/{workspace_id}/apps", point(v1.PermAppCreate), s.handleCreateApp)
			s.route(scoped(), http.MethodGet, "/workspaces/{workspace_id}/apps/{app_id}", point(v1.PermAppRead), s.handleGetApp)
			s.route(mutating(), http.MethodPatch, "/workspaces/{workspace_id}/apps/{app_id}", point(v1.PermAppConfigSave), s.handleUpdateApp)
			s.route(scoped(), http.MethodGet, "/workspaces/{workspace_id}/apps/{app_id}/versions", point(v1.PermAppRead), s.handleListAppVersions)
			s.route(scoped(), http.MethodGet, "/workspaces/{workspace_id}/apps/{app_id}/versions/{version_id}", point(v1.PermAppRead), s.handleGetAppVersion)
			s.route(mutating(), http.MethodPost, "/workspaces/{workspace_id}/apps/{app_id}/builds", point(v1.PermAppBuild), s.handleCreateAppBuild)
			s.route(scoped(), http.MethodGet, "/workspaces/{workspace_id}/apps/{app_id}/builds", point(v1.PermAppRead), s.handleListAppBuilds)
			s.route(scoped(), http.MethodGet, "/workspaces/{workspace_id}/apps/{app_id}/builds/{build_id}", point(v1.PermAppRead), s.handleGetAppBuild)
			s.route(mutating(), http.MethodPost, "/workspaces/{workspace_id}/apps/{app_id}/builds/{build_id}/retry", point(v1.PermAppBuild), s.handleRetryAppBuild)
			s.route(scoped(), http.MethodGet, "/workspaces/{workspace_id}/apps/{app_id}/environments/{environment_id}/config", point(v1.PermAppRead), s.handleGetAppConfig)
			s.route(mutating(), http.MethodPut, "/workspaces/{workspace_id}/apps/{app_id}/environments/{environment_id}/config", point(v1.PermAppConfigSave), s.handleSaveAppConfig)
			s.route(scoped(), http.MethodGet, "/workspaces/{workspace_id}/apps/{app_id}/environments/{environment_id}/config/versions", point(v1.PermAppRead), s.handleListAppConfigVersions)
			s.route(scoped(), http.MethodGet, "/workspaces/{workspace_id}/apps/{app_id}/environments/{environment_id}/config/versions/{config_version}", point(v1.PermAppRead), s.handleGetAppConfigVersion)
			s.route(scoped(), http.MethodGet, "/workspaces/{workspace_id}/apps/{app_id}/environments/{environment_id}/config/diff", point(v1.PermAppRead), s.handleDiffAppConfigVersions)
			s.route(scoped(), http.MethodGet, "/workspaces/{workspace_id}/apps/{app_id}/environments/{environment_id}/config/keys", point(v1.PermAppRead), s.handleListAppConfigKeys)
			s.route(scoped(), http.MethodGet, "/workspaces/{workspace_id}/apps/{app_id}/environments/{environment_id}/config/variables/{key}/history", point(v1.PermAppRead), s.handleVariableHistory)
			s.route(scoped(), http.MethodGet, "/workspaces/{workspace_id}/apps/{app_id}/environments/{environment_id}/config/secrets/{key}/history", point(v1.PermAppRead), s.handleSecretHistory)
			s.route(mutating(), http.MethodPost, "/workspaces/{workspace_id}/apps/{app_id}/environments/{environment_id}/config/sync", point(v1.PermAppConfigSave), s.handleSyncAppConfig)
			s.route(mutating(), http.MethodPost, "/workspaces/{workspace_id}/apps/{app_id}/environments/{environment_id}/config/save-and-restart", point(v1.PermAppRelease), s.handleSaveAndRestartAppConfig)
			s.route(scoped(), http.MethodGet, "/workspaces/{workspace_id}/apps/{app_id}/git/branches", point(v1.PermAppRead), s.handleListAppGitBranches)
			s.route(scoped(), http.MethodGet, "/workspaces/{workspace_id}/apps/{app_id}/git/commits", point(v1.PermAppRead), s.handleListAppGitCommits)
			s.route(scoped(), http.MethodGet, "/workspaces/{workspace_id}/apps/{app_id}/git/compare", point(v1.PermAppRead), s.handleCompareAppGitBranches)
			s.route(mutating(), http.MethodPost, "/workspaces/{workspace_id}/apps/{app_id}/deploys", point(v1.PermAppRelease), s.handleCreateAppDeploy)
			s.route(scoped(), http.MethodGet, "/workspaces/{workspace_id}/apps/{app_id}/deploys", point(v1.PermAppRead), s.handleListAppDeploys)
			s.route(scoped(), http.MethodGet, "/workspaces/{workspace_id}/apps/{app_id}/deploys/{deploy_id}", point(v1.PermAppRead), s.handleGetAppDeploy)
			s.route(mutating(), http.MethodPost, "/workspaces/{workspace_id}/apps/{app_id}/deploys/{deploy_id}/resolve", point(v1.PermAppRelease), s.handleResolveAppDeployConflict)
			s.route(mutating(), http.MethodPost, "/workspaces/{workspace_id}/apps/{app_id}/deploys/{deploy_id}/retry", point(v1.PermAppRelease), s.handleRetryAppDeploy)
			s.route(mutating(), http.MethodPost, "/workspaces/{workspace_id}/apps/{app_id}/deploys/{deploy_id}/cancel", point(v1.PermAppRelease), s.handleCancelAppDeploy)
			s.route(scoped(), http.MethodGet, "/workspaces/{workspace_id}/logs", point(v1.PermAppLogs), s.handleQueryWorkspaceLogs)
			s.route(scoped(), http.MethodGet, "/workspaces/{workspace_id}/apps/{app_id}/environments/{environment_id}/logs", point(v1.PermAppLogs), s.handleQueryAppEnvironmentLogs)
			s.route(scoped(), http.MethodGet, "/workspaces/{workspace_id}/build-target", point(v1.PermInfraRead), s.handleGetBuildTarget)
			s.route(mutating(), http.MethodPut, "/workspaces/{workspace_id}/build-target", point(v1.PermMachineConnect), s.handleSetBuildTarget)
			s.route(mutating(), http.MethodPost, "/workspaces/{workspace_id}/apps/{app_id}/releases", point(v1.PermAppRelease), s.handleCreateRelease)
			s.route(scoped(), http.MethodGet, "/workspaces/{workspace_id}/apps/{app_id}/releases", point(v1.PermAppRead), s.handleListReleases)
			s.route(scoped(), http.MethodGet, "/workspaces/{workspace_id}/apps/{app_id}/releases/{release_id}", point(v1.PermAppRead), s.handleGetRelease)
			s.route(mutating(), http.MethodPost, "/workspaces/{workspace_id}/apps/{app_id}/releases/{release_id}/retry-failed", point(v1.PermAppRetryFailed), s.handleRetryFailedTargets)
			s.route(mutating(), http.MethodPost, "/workspaces/{workspace_id}/apps/{app_id}/environments/{environment_id}/restart", point(v1.PermAppRestart), s.handleRestartAppInstances)
			s.route(mutating(), http.MethodPut, "/workspaces/{workspace_id}/apps/{app_id}/environments/{environment_id}/replicas", point(v1.PermAppScale), s.handleScaleAppReplicas)
			s.route(scoped(), http.MethodGet, "/workspaces/{workspace_id}/apps/{app_id}/environments/{environment_id}/changes", point(v1.PermAppRead), s.handleListAppChanges)
			s.route(scoped(), http.MethodGet, "/workspaces/{workspace_id}/apps/{app_id}/environments/{environment_id}/instances", point(v1.PermAppRead), s.handleAppInstances)
			s.route(scoped(), http.MethodGet, "/workspaces/{workspace_id}/apps/{app_id}/environments/{environment_id}/instances/{pod}/logs", point(v1.PermAppLogs), s.handleAppPodLogs)
			// Monitoring: Categraf plugin catalog, collection configs, workspace settings, and time-series queries.
			s.route(scoped(), http.MethodGet, "/workspaces/{workspace_id}/monitoring/overview", point(v1.PermInfraRead), s.handleMonitoringOverview)
			s.route(scoped(), http.MethodGet, "/workspaces/{workspace_id}/monitoring/plugins", point(v1.PermInfraRead), s.handleMonitoringPlugins)
			s.route(scoped(), http.MethodGet, "/workspaces/{workspace_id}/monitoring/settings", point(v1.PermInfraRead), s.handleMonitoringSettings)
			s.route(mutating(), http.MethodPut, "/workspaces/{workspace_id}/monitoring/settings", point(v1.PermMachineCollector), s.handleMonitoringSettings)
			s.route(scoped(), http.MethodGet, "/workspaces/{workspace_id}/monitoring/configs", point(v1.PermInfraRead), s.handleMonitoringConfigsList)
			s.route(mutating(), http.MethodPost, "/workspaces/{workspace_id}/monitoring/configs", point(v1.PermMachineCollector), s.handleMonitoringConfigCreate)
			s.route(scoped(), http.MethodPost, "/workspaces/{workspace_id}/monitoring/configs/validate", point(v1.PermInfraRead), s.handleMonitoringConfigValidate)
			s.route(scoped(), http.MethodGet, "/workspaces/{workspace_id}/monitoring/configs/{config_id}", point(v1.PermInfraRead), s.handleMonitoringConfigGet)
			s.route(mutating(), http.MethodPut, "/workspaces/{workspace_id}/monitoring/configs/{config_id}", point(v1.PermMachineCollector), s.handleMonitoringConfigUpdate)
			s.route(mutating(), http.MethodDelete, "/workspaces/{workspace_id}/monitoring/configs/{config_id}", point(v1.PermMachineCollector), s.handleMonitoringConfigDelete)
			s.route(scoped(), http.MethodGet, "/workspaces/{workspace_id}/monitoring/metrics", anyPoint(v1.PermInfraRead, v1.PermAppMetrics, v1.PermAppRead), s.handleMonitoringMetricsList)
			s.route(scoped(), http.MethodGet, "/workspaces/{workspace_id}/monitoring/labels", anyPoint(v1.PermInfraRead, v1.PermAppMetrics, v1.PermAppRead), s.handleMonitoringLabelsList)
			s.route(scoped(), http.MethodGet, "/workspaces/{workspace_id}/monitoring/query", anyPoint(v1.PermInfraRead, v1.PermAppMetrics, v1.PermAppRead), s.handleMonitoringQuery)
			s.route(scoped(), http.MethodGet, "/workspaces/{workspace_id}/monitoring/dashboards", point(v1.PermInfraRead), s.handleMonitoringDashboardsList)
			s.route(mutating(), http.MethodPost, "/workspaces/{workspace_id}/monitoring/dashboards", point(v1.PermMachineCollector), s.handleMonitoringDashboardCreate)
			s.route(scoped(), http.MethodGet, "/workspaces/{workspace_id}/monitoring/dashboards/{dashboard_id}", point(v1.PermInfraRead), s.handleMonitoringDashboardGet)
			s.route(mutating(), http.MethodPut, "/workspaces/{workspace_id}/monitoring/dashboards/{dashboard_id}", point(v1.PermMachineCollector), s.handleMonitoringDashboardUpdate)
			s.route(mutating(), http.MethodDelete, "/workspaces/{workspace_id}/monitoring/dashboards/{dashboard_id}", point(v1.PermMachineCollector), s.handleMonitoringDashboardDelete)
			// Alerting: rules, built-in presets, live preview, events lifecycle, metric drilldown, silences, subscriptions, and channels.
			s.route(scoped(), http.MethodGet, "/workspaces/{workspace_id}/alerting/summary", point(v1.PermInfraRead), s.handleAlertingSummary)
			s.route(scoped(), http.MethodGet, "/workspaces/{workspace_id}/alerting/presets", point(v1.PermInfraRead), s.handleAlertingPresets)
			s.route(scoped(), http.MethodGet, "/workspaces/{workspace_id}/alerting/rules", anyPoint(v1.PermInfraRead, v1.PermAppRead, v1.PermAppMetrics), s.handleAlertingRulesList)
			s.route(mutating(), http.MethodPost, "/workspaces/{workspace_id}/alerting/rules", point(v1.PermAlertManage), s.handleAlertingRuleCreate)
			s.route(scoped(), http.MethodPost, "/workspaces/{workspace_id}/alerting/rules/preview", point(v1.PermInfraRead), s.handleAlertingRulePreview)
			s.route(scoped(), http.MethodGet, "/workspaces/{workspace_id}/alerting/rules/{rule_id}", anyPoint(v1.PermInfraRead, v1.PermAppRead, v1.PermAppMetrics), s.handleAlertingRuleGet)
			s.route(mutating(), http.MethodPut, "/workspaces/{workspace_id}/alerting/rules/{rule_id}", point(v1.PermAlertManage), s.handleAlertingRuleUpdate)
			s.route(mutating(), http.MethodPost, "/workspaces/{workspace_id}/alerting/rules/{rule_id}/toggle", point(v1.PermAlertManage), s.handleAlertingRuleToggle)
			s.route(mutating(), http.MethodPost, "/workspaces/{workspace_id}/alerting/rules/{rule_id}/reset", point(v1.PermAlertManage), s.handleAlertingRuleReset)
			s.route(mutating(), http.MethodDelete, "/workspaces/{workspace_id}/alerting/rules/{rule_id}", point(v1.PermAlertManage), s.handleAlertingRuleDelete)
			s.route(scoped(), http.MethodGet, "/workspaces/{workspace_id}/alerting/events", anyPoint(v1.PermInfraRead, v1.PermAppRead, v1.PermAppMetrics), s.handleAlertingEventsList)
			s.route(scoped(), http.MethodGet, "/workspaces/{workspace_id}/alerting/events/{event_id}", anyPoint(v1.PermInfraRead, v1.PermAppRead, v1.PermAppMetrics), s.handleAlertingEventGet)
			s.route(scoped(), http.MethodGet, "/workspaces/{workspace_id}/alerting/events/{event_id}/metrics", anyPoint(v1.PermInfraRead, v1.PermAppMetrics, v1.PermAppRead), s.handleAlertingEventMetrics)
			s.route(mutating(), http.MethodPost, "/workspaces/{workspace_id}/alerting/events/{event_id}/ack", point(v1.PermAlertRespond), s.handleAlertingEventAction("ack"))
			s.route(mutating(), http.MethodPost, "/workspaces/{workspace_id}/alerting/events/{event_id}/unack", point(v1.PermAlertRespond), s.handleAlertingEventAction("unack"))
			s.route(mutating(), http.MethodPost, "/workspaces/{workspace_id}/alerting/events/{event_id}/resolve", point(v1.PermAlertRespond), s.handleAlertingEventAction("resolve"))
			s.route(mutating(), http.MethodPost, "/workspaces/{workspace_id}/alerting/events/{event_id}/close", point(v1.PermAlertRespond), s.handleAlertingEventAction("close"))
			s.route(mutating(), http.MethodPost, "/workspaces/{workspace_id}/alerting/events/{event_id}/comment", point(v1.PermAlertRespond), s.handleAlertingEventAction("comment"))
			s.route(scoped(), http.MethodGet, "/workspaces/{workspace_id}/alerting/silences", point(v1.PermInfraRead), s.handleAlertingSilencesList)
			s.route(mutating(), http.MethodPost, "/workspaces/{workspace_id}/alerting/silences", point(v1.PermAlertManage), s.handleAlertingSilenceCreate)
			s.route(mutating(), http.MethodDelete, "/workspaces/{workspace_id}/alerting/silences/{silence_id}", point(v1.PermAlertManage), s.handleAlertingSilenceDelete)
			s.route(scoped(), http.MethodGet, "/workspaces/{workspace_id}/alerting/subscriptions", point(v1.PermInfraRead), s.handleAlertingSubscriptionsList)
			s.route(mutating(), http.MethodPost, "/workspaces/{workspace_id}/alerting/subscriptions", point(v1.PermInfraRead), s.handleAlertingSubscriptionUpsert)
			s.route(mutating(), http.MethodPost, "/workspaces/{workspace_id}/alerting/subscriptions/batch", point(v1.PermInfraRead), s.handleAlertingSubscriptionBatch)
			s.route(mutating(), http.MethodDelete, "/workspaces/{workspace_id}/alerting/subscriptions/{subscription_id}", point(v1.PermInfraRead), s.handleAlertingSubscriptionDelete)
			s.route(scoped(), http.MethodGet, "/workspaces/{workspace_id}/alerting/channels", point(v1.PermInfraRead), s.handleAlertingChannelsList)
			s.route(mutating(), http.MethodPost, "/workspaces/{workspace_id}/alerting/channels", point(v1.PermAlertManage), s.handleAlertingChannelCreate)
			s.route(mutating(), http.MethodPut, "/workspaces/{workspace_id}/alerting/channels/{channel_id}", point(v1.PermAlertManage), s.handleAlertingChannelUpdate)
			s.route(mutating(), http.MethodDelete, "/workspaces/{workspace_id}/alerting/channels/{channel_id}", point(v1.PermAlertManage), s.handleAlertingChannelDelete)
			s.route(mutating(), http.MethodPost, "/workspaces/{workspace_id}/alerting/channels/{channel_id}/test", point(v1.PermAlertManage), s.handleAlertingChannelTest)
			// Autonomous ops: responsible-agent assignments, on-demand patrols, alert dispatch, incidents, and action audit logs.
			s.route(scoped(), http.MethodGet, "/workspaces/{workspace_id}/ops/overview", anyPoint(v1.PermInfraRead, v1.PermAppRead, v1.PermProjectRead), s.handleOpsOverview)
			s.route(scoped(), http.MethodGet, "/workspaces/{workspace_id}/ops/assignments", anyPoint(v1.PermInfraRead, v1.PermAppRead, v1.PermProjectRead), s.handleOpsAssignmentsList)
			s.route(mutating(), http.MethodPut, "/workspaces/{workspace_id}/ops/assignments", human(), s.handleOpsAssignmentUpsert)
			s.route(mutating(), http.MethodDelete, "/workspaces/{workspace_id}/ops/assignments/{object_kind}/{object_id}", human(), s.handleOpsAssignmentDelete)
			s.route(scoped(), http.MethodGet, "/workspaces/{workspace_id}/ops/objects/{object_kind}/{object_id}", anyPoint(v1.PermInfraRead, v1.PermAppRead, v1.PermProjectRead), s.handleOpsObjectDetail)
			s.route(mutating(), http.MethodPost, "/workspaces/{workspace_id}/ops/objects/{object_kind}/{object_id}/patrol", human(), s.handleOpsTriggerPatrol)
			s.route(mutating(), http.MethodPost, "/workspaces/{workspace_id}/ops/alerts/{event_id}/dispatch", human(), s.handleOpsDispatchAlert)
			s.route(scoped(), http.MethodGet, "/workspaces/{workspace_id}/ops/incidents", anyPoint(v1.PermInfraRead, v1.PermAppRead, v1.PermProjectRead), s.handleOpsIncidentsList)
			s.route(scoped(), http.MethodGet, "/workspaces/{workspace_id}/ops/incidents/{incident_id}", anyPoint(v1.PermInfraRead, v1.PermAppRead, v1.PermProjectRead), s.handleOpsIncidentGet)
			s.route(scoped(), http.MethodGet, "/workspaces/{workspace_id}/ops/actions", anyPoint(v1.PermInfraRead, v1.PermAppRead, v1.PermProjectRead), s.handleOpsActionsList)
			// Stats, regionalization and export loop: overview, time series, breakdowns, drill-down and CSV export.
			s.route(scoped(), http.MethodGet, "/workspaces/{workspace_id}/stats/overview", point(v1.PermStatsRead), s.handleStatsOverview)
			s.route(scoped(), http.MethodGet, "/workspaces/{workspace_id}/stats/timeseries", point(v1.PermStatsRead), s.handleStatsTimeSeries)
			s.route(scoped(), http.MethodGet, "/workspaces/{workspace_id}/stats/breakdown", point(v1.PermStatsRead), s.handleStatsBreakdown)
			s.route(scoped(), http.MethodGet, "/workspaces/{workspace_id}/stats/runs", point(v1.PermStatsRead), s.handleStatsRuns)
			s.route(scoped(), http.MethodGet, "/workspaces/{workspace_id}/stats/releases", point(v1.PermStatsRead), s.handleStatsReleases)
			s.route(scoped(), http.MethodGet, "/workspaces/{workspace_id}/stats/quotas", point(v1.PermStatsRead), s.handleStatsQuotas)
			s.route(scoped(), http.MethodGet, "/workspaces/{workspace_id}/stats/export", point(v1.PermStatsRead), s.handleStatsExport)
		})
	})

	// Same-origin hosting of web assets (release builds): when http.web_dir is set, non-API paths go to the SPA handler;
	// otherwise the server stays API-only. The API prefix always matches first, and unknown API paths still return JSON errors.
	if dir := strings.TrimSpace(s.Config.HTTP.WebDir); dir != "" {
		spa := newSPAHandler(dir)
		router.Get("/*", spa.ServeHTTP)
		router.Head("/*", spa.ServeHTTP)
	}

	router.NotFound(func(w http.ResponseWriter, r *http.Request) {
		s.fail(w, r, codeNotFound, nil)
	})
	router.MethodNotAllowed(func(w http.ResponseWriter, r *http.Request) {
		s.fail(w, r, codeInvalidArgument, map[string]any{"method": r.Method, "path": r.URL.Path})
	})
	return router
}

func operationID(r *http.Request) string {
	pattern := chi.RouteContext(r.Context()).RoutePattern()
	return r.Method + " " + pattern
}

func (s *Server) handleHealth(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{
		"status":  "ok",
		"product": "podgents",
	})
}

func (s *Server) handleReady(w http.ResponseWriter, r *http.Request) {
	if s.Ready != nil {
		if err := s.Ready(r.Context()); err != nil {
			writeJSON(w, http.StatusServiceUnavailable, map[string]any{
				"status": "not_ready",
				"reason": "dependency_unavailable",
			})
			return
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"status":         "ready",
		"uptime_seconds": int(time.Since(s.StartedAt).Seconds()),
	})
}
