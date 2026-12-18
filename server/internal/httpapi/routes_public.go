package httpapi

import "github.com/go-chi/chi/v5"

// registerPublicAndDaemonRoutes mounts unauthenticated public endpoints and machine-authenticated daemon protocols.
func (s *Server) registerPublicAndDaemonRoutes(api chi.Router) {
	api.Get("/meta", s.handleMeta)
	api.Get("/desktop/release", s.handleDesktopRelease)
	// SSH gateway connection metadata and WebSocket transports authenticate their own bearer token or signed ticket.
	api.Get("/shell/gateway", s.handleShellGateway)
	api.Get("/shell/ssh", s.handleShellSSH)
	api.Get("/shell/web", s.handleShellWeb)
	api.Get("/bot/stage/web", s.handleBotStageWeb)
	api.Get("/auth/login/providers", s.handleLoginProviders)
	api.With(s.idempotent("auth")).Post("/auth/register", s.handleRegister)
	api.With(s.idempotent("auth")).Post("/auth/login", s.handleLogin)
	api.With(s.idempotent("auth")).Post("/auth/email/code", s.handleRequestEmailCode)
	api.With(s.idempotent("auth")).Post("/auth/password/forgot", s.handleForgotPassword)
	api.With(s.idempotent("auth")).Post("/auth/password/reset", s.handleResetPassword)
	api.Get("/auth/invitations/preview", s.handlePreviewInvitation)
	api.With(s.idempotent("auth")).Post("/auth/cli/sessions/exchange", s.handleExchangeCLISession)

	// Daemon bootstrap, onboarding, heartbeat, metrics, and runtime probe protocols.
	api.Get("/install/manifest", s.handleInstallManifest)
	api.Get("/install/artifacts/{os}/{arch}", s.handleInstallArtifact)
	api.Post("/install/progress", s.handleInstallProgress)
	api.Post("/machines/enroll", s.handleMachineEnroll)
	api.Post("/machines/heartbeat", s.handleMachineHeartbeat)
	api.Post("/machines/metrics/write", s.handleMachineMetricsWrite)
	api.Get("/machines/artifacts/{os}/{arch}", s.handleMachineArtifact)
	api.Post("/machines/skill-probe/claim", s.handleClaimSkillProbe)
	api.Post("/machines/skill-probe/report", s.handleReportSkillProbe)
	api.Post("/machines/bot-watchers/claim", s.handleClaimBotWatcher)
	api.Post("/machines/bot-watchers/{watcher_id}/report", s.handleReportBotWatcher)
	api.Post("/machines/bot-stage/claim", s.handleClaimBotStage)
	api.Get("/machines/bot-stage/{session_id}/commands", s.handleBotStageCommands)
	api.Post("/machines/bot-stage/{session_id}/frame", s.handleBotStageFrame)
	api.Post("/machines/bot-stage/{session_id}/close", s.handleBotStageClose)
	api.Post("/machines/vdesktop/commands/claim", s.handleClaimVDesktopCommand)
	api.Get("/machines/vdesktop/commands/{command_id}/payload", s.handleDownloadVDesktopPayload)
	api.Post("/machines/vdesktop/commands/{command_id}/payload", s.handleUploadVDesktopPayload)
	api.Post("/machines/vdesktop/commands/{command_id}/result", s.handlePostVDesktopResult)

	// Signed inbound webhooks and external integration callbacks.
	api.Post("/webhooks/bot/{path_token}", s.handleReceiveBotWebhook)
	api.Post("/integrations/feishu/events/{path_token}", s.handleFeishuEventCallback)

	// Run scheduling, infrastructure execution, app build, and interactive shell daemon protocols.
	api.Post("/machines/runs/claim", s.handleClaimRun)
	api.Post("/machines/runs/{run_id}/lease", s.handleRenewRunLease)
	api.Post("/machines/runs/{run_id}/started", s.handleRunStarted)
	api.Post("/machines/runs/{run_id}/progress", s.handleRunProgress)
	api.Get("/machines/runs/{run_id}/inputs", s.handleRunInputs)
	api.Post("/machines/runs/{run_id}/inputs/{work_id}/consumed", s.handleConsumeRunInput)
	api.Post("/machines/runs/{run_id}/result", s.handleRunResult)
	api.Post("/machines/runs/{run_id}/reconcile", s.handleRunReconcile)
	api.Post("/machines/runs/{run_id}/tool-requests", s.handleRunToolRequest)
	api.Get("/machines/runs/{run_id}/control", s.handleRunControl)
	api.Post("/machines/runs/{run_id}/logs", s.handleAppendRunLogs)
	api.Get("/machines/runs/{run_id}/attachments/{file_id}", s.handleRunAttachment)
	api.Post("/machines/infra-operations/claim", s.handleClaimInfraStep)
	api.Post("/machines/infra-operations/{step_id}/progress", s.handleInfraStepProgress)
	api.Post("/machines/infra-operations/{step_id}/result", s.handleInfraStepResult)
	api.Post("/machines/ingress-observations", s.handleIngressObservation)
	api.Post("/machines/app-builds/claim", s.handleClaimAppBuild)
	api.Post("/machines/app-builds/{build_id}/progress", s.handleAppBuildProgress)
	api.Post("/machines/app-builds/{build_id}/result", s.handleAppBuildResult)
	api.Post("/machines/shells/claim", s.handleClaimShell)
	api.Get("/machines/shells/{session_id}/input", s.handleShellInput)
	api.Post("/machines/shells/{session_id}/output", s.handleShellOutput)
	api.Post("/machines/shells/{session_id}/exit", s.handleShellExit)
}
