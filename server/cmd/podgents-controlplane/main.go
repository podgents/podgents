// Command podgents-controlplane is the entry point for the PodGents control plane
// (identical for hosted and self-hosted deployments).
//
// Subcommands:
//
//	podgents-controlplane serve             start the HTTP server (default)
//	podgents-controlplane migrate up|down|status  apply/roll back/inspect database migrations
//	podgents-controlplane config-check      validate config only, do not start the server
//	podgents-controlplane version           print build and contract versions
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"time"
	_ "time/tzdata"

	"github.com/podgents/podgents/server/internal/agent"
	"github.com/podgents/podgents/server/internal/alerting"
	"github.com/podgents/podgents/server/internal/app"
	"github.com/podgents/podgents/server/internal/audit"
	"github.com/podgents/podgents/server/internal/auth"
	"github.com/podgents/podgents/server/internal/bot"
	"github.com/podgents/podgents/server/internal/config"
	"github.com/podgents/podgents/server/internal/connection"
	"github.com/podgents/podgents/server/internal/events"
	"github.com/podgents/podgents/server/internal/field"
	"github.com/podgents/podgents/server/internal/file"
	"github.com/podgents/podgents/server/internal/httpapi"
	"github.com/podgents/podgents/server/internal/idempotency"
	"github.com/podgents/podgents/server/internal/identity"
	"github.com/podgents/podgents/server/internal/infra"
	"github.com/podgents/podgents/server/internal/install"
	"github.com/podgents/podgents/server/internal/integration"
	"github.com/podgents/podgents/server/internal/llm"
	"github.com/podgents/podgents/server/internal/logstore"
	"github.com/podgents/podgents/server/internal/machine"
	"github.com/podgents/podgents/server/internal/mail"
	"github.com/podgents/podgents/server/internal/modelcfg"
	"github.com/podgents/podgents/server/internal/modelquota"
	"github.com/podgents/podgents/server/internal/monitoring"
	"github.com/podgents/podgents/server/internal/notification"
	"github.com/podgents/podgents/server/internal/officialruntime"
	"github.com/podgents/podgents/server/internal/ops"
	"github.com/podgents/podgents/server/internal/release"
	"github.com/podgents/podgents/server/internal/repository"
	runsvc "github.com/podgents/podgents/server/internal/run"
	"github.com/podgents/podgents/server/internal/shell"
	"github.com/podgents/podgents/server/internal/skill"
	"github.com/podgents/podgents/server/internal/sqlkit"
	"github.com/podgents/podgents/server/internal/sshgw"
	"github.com/podgents/podgents/server/internal/stats"
	"github.com/podgents/podgents/server/internal/store"
	"github.com/podgents/podgents/server/internal/team"
	"github.com/podgents/podgents/server/internal/topic"
	"github.com/podgents/podgents/server/internal/vault"
	"github.com/podgents/podgents/server/internal/vdesktoppool"
	"github.com/podgents/podgents/server/internal/workflow"
)

// version and commit are injected at build time: -ldflags "-X main.version=... -X main.commit=...".
var (
	version = "dev"
	commit  = "unknown"
)

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "podgents-controlplane:", err)
		os.Exit(1)
	}
}

func run(args []string) error {
	command := "serve"
	if len(args) > 0 && !strings.HasPrefix(args[0], "-") {
		command = args[0]
		args = args[1:]
	}
	flags := flag.NewFlagSet(command, flag.ContinueOnError)
	configPath := flags.String("config", defaultConfigPath(), "path to control-plane config YAML")
	if err := flags.Parse(args); err != nil {
		return err
	}

	if command == "version" {
		writeJSON(os.Stdout, map[string]any{
			"product":        "podgents-controlplane",
			"version":        version,
			"commit":         commit,
			"go_version":     runtime.Version(),
			"api_version":    "v1",
			"schema_version": "v1",
		})
		return nil
	}

	cfg, err := config.Load(*configPath)
	if err != nil {
		return err
	}
	logger := newLogger(cfg)

	switch command {
	case "config-check":
		writeJSON(os.Stdout, map[string]any{"ok": true, "config": cfg.Redacted()})
		return nil
	case "migrate":
		return runMigrate(cfg, logger, flags.Args())
	case "serve":
		return runServe(cfg, logger)
	default:
		return fmt.Errorf("unknown command %q (expected serve, migrate, config-check or version)", command)
	}
}

func defaultConfigPath() string {
	if value, ok := os.LookupEnv("PODGENTS_CONFIG"); ok && value != "" {
		return value
	}
	return ""
}

func newLogger(cfg config.Config) *slog.Logger {
	level := slog.LevelInfo
	if parsed, err := parseLevel(cfg.Log.Level); err == nil {
		level = parsed
	}
	handler := slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{Level: level})
	return slog.New(handler)
}

func parseLevel(value string) (slog.Level, error) {
	switch strings.ToLower(value) {
	case "debug":
		return slog.LevelDebug, nil
	case "info", "":
		return slog.LevelInfo, nil
	case "warn":
		return slog.LevelWarn, nil
	case "error":
		return slog.LevelError, nil
	}
	return slog.LevelInfo, fmt.Errorf("unknown log level %q", value)
}

func runMigrate(cfg config.Config, logger *slog.Logger, args []string) error {
	if len(args) == 0 {
		return errors.New("migrate requires an action: up, down or status")
	}
	if !cfg.RequiresDatabase() {
		return errors.New("migrate requires database.url (PODGENTS_DATABASE_URL)")
	}
	ctx, cancel := signalContext()
	defer cancel()
	store, err := store.Open(ctx, cfg.Database)
	if err != nil {
		return err
	}
	defer store.Close()

	switch args[0] {
	case "up":
		applied, err := store.MigrateUp(ctx)
		if err != nil {
			return err
		}
		logger.Info("migrate_up", "applied", applied)
		writeJSON(os.Stdout, map[string]any{"applied": applied})
	case "down":
		rolledBack, err := store.MigrateDown(ctx)
		if err != nil {
			return err
		}
		logger.Info("migrate_down", "version", rolledBack)
		writeJSON(os.Stdout, map[string]any{"rolled_back": rolledBack})
	case "status":
		status, err := store.Status(ctx)
		if err != nil {
			return err
		}
		writeJSON(os.Stdout, map[string]any{"migrations": status})
	default:
		return fmt.Errorf("unknown migrate action %q", args[0])
	}
	return nil
}

func runServe(cfg config.Config, logger *slog.Logger) error {
	// Keep this process's environment out of reach of same-account tool processes before any
	// execution starts.
	if err := restrictProcessDump(); err != nil {
		logger.Warn("restrict_process_dump_failed", "error", err.Error())
	}
	if !cfg.RequiresDatabase() {
		return errors.New("serve requires database.url (PODGENTS_DATABASE_URL); migrations and event journal are PostgreSQL-backed")
	}
	ctx, cancel := signalContext()
	defer cancel()
	// Anything older than this process belongs to a previous run: recovery finalizes those rows and
	// leaves deploys started here alone.
	startedAt := time.Now().UTC()

	store, err := store.Open(ctx, cfg.Database)
	if err != nil {
		return err
	}
	defer store.Close()

	if cfg.Database.AutoMigrate {
		if _, err := store.MigrateUp(ctx); err != nil {
			return fmt.Errorf("auto migrate: %w", err)
		}
		logger.Warn("auto_migrate_enabled")
	}

	hub := events.NewHub()
	services, err := buildServices(cfg, store, hub, logger)
	if err != nil {
		return err
	}
	defer services.installs.Close()
	resolver := auth.Chain{services.identity, auth.NewStaticResolver(devTokenEntries(cfg))}
	server := httpapi.New(cfg, store, hub, resolver, logger)
	server.Version = version
	server.Identity = services.identity
	server.Team = services.team
	server.Connections = services.connections
	server.Files = services.files
	server.Fields = services.fields
	server.Machines = services.machines
	server.Installs = services.installs
	server.Agents = services.agents
	server.Bots = services.bots
	server.Integrations = services.integrations
	server.VDesktopPool = vdesktoppool.New(store.Pool(), vdesktoppool.Options{
		Logger:       logger,
		DefaultImage: cfg.EffectiveVirtualDesktopMeta().RecommendedImage,
		HasActiveViewers: func(workspaceID, agentID, sessionName string) bool {
			if server.BotStage == nil {
				return false
			}
			return server.BotStage.Status(workspaceID, agentID, sessionName).ViewerCount > 0
		},
	})
	server.Skills = services.skills
	server.Idempotency = services.idempotency
	server.Mailer = services.mailer
	server.Topics = services.topics
	server.Runs = services.runs
	server.Infra = services.infra
	server.App = services.apps
	server.Release = services.releases
	server.LogStore = services.logStore
	server.Monitoring = services.monitoring
	server.Alerting = services.alerting
	server.Ops = services.ops
	server.Audit = audit.NewService(store.Pool())
	server.Repositories = services.repository
	server.Stats = services.stats
	server.Workflows = services.workflows
	server.Shell = services.shells
	server.ModelServices = services.modelcfg
	server.ModelQuotas = services.modelquotas
	server.Notifications = services.notifications
	server.FileVisibility = services.topics
	// The SSH terminal transport is available over the normal HTTPS/WebSocket endpoint; the host
	// key is derived from the instance secret so clients pin one stable identity.
	hostKey, err := sshgw.HostKey(cfg.Secrets.EncryptionKey)
	if err != nil {
		return err
	}
	server.SSHHostKey = hostKey.Authorized
	server.SSHFingerprint = hostKey.Fingerprint
	gateway := sshgw.New(services.shells, server, hostKey.Signer, sshgw.Options{Logger: logger})
	server.SSHGateway = gateway
	server.Ready = func(ctx context.Context) error {
		pingCtx, pingCancel := context.WithTimeout(ctx, 2*time.Second)
		defer pingCancel()
		return store.Ping(pingCtx)
	}

	// Lease reaper: a dropped connection is not retried immediately; unstarted runs are
	// redelivered, started runs only wait for reconciliation (docs/ARCHITECTURE.md#5-state-machines).
	reaperCtx, stopReaper := context.WithCancel(ctx)
	defer stopReaper()
	go services.runs.RunReaperLoop(reaperCtx, cfg.Limits.RunHeartbeatTimeout/3)

	// Skill auto-update: refreshes only imported skills with the toggle enabled; a new
	// version is created only when content changes.
	go services.skills.AutoUpdateLoop(ctx, cfg.Limits.SkillAutoUpdateInterval)

	// Terminal sessions: close sessions past their hard cap or abandoned by their Daemon.
	go services.shells.StartReaper(ctx, 30*time.Second)

	// Machine presence: persist stale heartbeats as offline and notify the owner once per transition.
	go services.machines.WatchConnectivity(ctx, 30*time.Second)

	// Infra operation lease reaper: expire stale step leases so offline machines do not strand operations in running.
	go services.infra.StartOperationReaper(ctx, 30*time.Second)

	// Ingress verifier: keep active ingress DNS, gateway, and connectivity observations fresh.
	go services.infra.StartIngressVerifier(ctx, 90*time.Second)

	// Certificate renewer: automatically renews due ACME certificates and retries pending gateway TLS Secret syncs.
	go services.infra.StartCertificateRenewer(ctx, 10*time.Minute)

	// Automation schedules: scan due recipes and execute them through the normal run queue.
	go services.workflows.StartScheduler(ctx, 15*time.Second)

	// Bot scheduler: scan due delayed followups and optional periodic heartbeats.
	go services.bots.StartScheduler(ctx, bot.DefaultSchedulerInterval)

	// Feishu long-connection manager: maintains persistent WebSocket tunnels for enabled Feishu agent integrations.
	go services.integrations.StartFeishuManager(ctx)

	// Bot remote stage relay: close stale/expired viewer streams and release idle controller locks.
	go server.BotStage.StartReaper(ctx, 10*time.Second)

	// Virtual desktop pool reaper: evict expired relay commands and release idle pooled desktops.
	go server.VDesktopPool.StartReaper(ctx, 30*time.Second)

	// Unified log collector: streams active instance logs into PostgreSQL daily partitions and prunes expired partitions.
	go services.logCollector.Run(ctx)

	// Monitoring collector: gathers default cluster/container metrics and maintains PostgreSQL metric partitions.
	go services.monitoringCollector.Run(ctx)

	// Alerting engine: syncs built-in alert rules, evaluates due rules, and dispatches alert notifications.
	go services.alertingEngine.Run(ctx)

	// Ops incident reaper: closes abandoned or timed-out autonomous ops incidents.
	go services.ops.StartReaper(ctx, time.Minute)

	go services.releases.RunHealthObserver(ctx)

	// Interrupted release recovery: verifies or finalizes releases left deploying when the control plane
	// restarts, then closes the deploys whose release they finalized so no row stays open.
	go func() {
		services.releases.RecoverInFlight(ctx)
		services.apps.RecoverInterruptedDeploys(ctx, startedAt)
	}()

	// Build lease reaper: expires abandoned running builds across all workspaces even when their machine stays offline.
	services.apps.StartBuildLeaseReaper(ctx, 30*time.Second)

	// Official runtime: the platform-provided Pi host registers as a machine per workspace and
	// executes through the normal claim/lease path.
	go func() {
		if err := services.official.Run(ctx); err != nil {
			logger.Error("official_runtime_failed", "error", err.Error())
		}
	}()
	if !cfg.OfficialRuntime.Enabled {
		logger.Info("official_runtime_disabled")
	} else if cfg.InstanceMode == config.ModeHosted {
		// The host's tool processes share the control plane's account, so a hosted instance may
		// carry only one trust boundary until per-run isolation exists.
		logger.Warn("official_runtime_shares_host_account",
			"detail", "official runtime tools run under the control-plane account; keep one hosted instance to one trust boundary")
	}

	httpServer := &http.Server{
		Addr:              cfg.HTTP.Addr,
		Handler:           server.Routes(),
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       cfg.HTTP.ReadTimeout,
		WriteTimeout:      cfg.HTTP.WriteTimeout,
		IdleTimeout:       cfg.HTTP.IdleTimeout,
	}

	errCh := make(chan error, 1)
	go func() {
		logger.Info("controlplane_listening", "addr", cfg.HTTP.Addr, "instance_mode", cfg.InstanceMode,
			"environment", cfg.Environment, "version", version)
		if err := httpServer.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			errCh <- err
		}
	}()

	select {
	case err := <-errCh:
		return err
	case <-ctx.Done():
	}

	server.CloseEventStreams()

	// Close terminal WebSockets before HTTP shutdown so remote shells stop immediately instead of
	// waiting for the session reaper to notice a missing gateway reader.
	gateway.CloseConnections()
	server.CloseShellWebTerminals()
	server.CloseBotStageStreams()

	shutdownCtx, shutdownCancel := context.WithTimeout(context.Background(), cfg.HTTP.ShutdownTimeout)
	defer shutdownCancel()
	// Release active workflow leases so a replacement control plane resumes them immediately.
	wfShutdownCtx, wfShutdownCancel := context.WithTimeout(shutdownCtx, 3*time.Second)
	workflowsStopped := make(chan struct{})
	go func() {
		defer close(workflowsStopped)
		defer wfShutdownCancel()
		services.workflows.Shutdown(wfShutdownCtx)
	}()
	shutdownErr := httpServer.Shutdown(shutdownCtx)
	<-workflowsStopped
	if services.publisher != nil {
		pubCtx, pubCancel := context.WithTimeout(context.Background(), 3*time.Second)
		if err := services.publisher.Close(pubCtx); err != nil {
			logger.Warn("event_publisher_close_failed", "error", err.Error())
		}
		pubCancel()
	}
	if shutdownErr != nil {
		return fmt.Errorf("shutdown: %w", shutdownErr)
	}
	logger.Info("controlplane_stopped")
	return nil
}

// services bundles the identity, workspace and security capabilities.
type services struct {
	identity            *identity.Service
	team                *team.Service
	connections         *connection.Service
	files               *file.Service
	fields              *field.Service
	machines            *machine.Service
	installs            *install.Service
	agents              *agent.Service
	bots                *bot.Service
	integrations        *integration.Service
	skills              *skill.Service
	idempotency         *idempotency.Service
	mailer              mail.Sender
	topics              *topic.Service
	runs                *runsvc.Service
	infra               *infra.Service
	apps                *app.Service
	releases            *release.Service
	logStore            logstore.Store
	logCollector        *logstore.Collector
	monitoring          *monitoring.Service
	monitoringCollector *monitoring.Collector
	alerting            *alerting.Service
	alertingEngine      *alerting.Engine
	ops                 *ops.Service
	repository          *repository.Service
	stats               *stats.Service
	workflows           *workflow.Service
	shells              *shell.Service
	modelcfg            *modelcfg.Service
	modelquotas         *modelquota.Service
	notifications       *notification.Service
	publisher           *events.Publisher
	official            *officialruntime.Host
}

// buildServices constructs the business services. Startup is refused when the secret
// encryption key is missing or invalid instead of falling back to plaintext or an
// ephemeral key.
func buildServices(cfg config.Config, store *store.Store, hub *events.Hub, logger *slog.Logger) (services, error) {
	secretVault, err := vault.New(cfg.Secrets.EncryptionKey, cfg.Secrets.KeyVersion)
	if err != nil {
		return services{}, fmt.Errorf("secret encryption key: %w", err)
	}
	fileService, err := file.New(store.Pool(), cfg.Storage.FilesDir, cfg.Limits.MaxUploadBytes)
	if err != nil {
		return services{}, fmt.Errorf("file storage: %w", err)
	}
	skillService := skill.New(store.Pool())
	modelService := modelcfg.New(store.Pool(), secretVault)
	modelQuotaService := modelquota.New(store.Pool())
	notificationService := notification.New(store.Pool(), logger)
	// All modules publish through one publisher so notifications are derived from committed events
	// without each module having to know about delivery.
	publisher := &events.Publisher{Journal: store, Hub: hub, Observers: []events.Observer{notificationService}}
	agentService := agent.New(store.Pool(), secretVault, skillService,
		publisher,
		agent.Options{
			ElevationTTL: cfg.Agent.ElevationTTL,
			OfflineAfter: cfg.Machine.OfflineAfter,
			Logger:       logger,
		})
	titleGenerator := llm.New(llm.Config{
		APIKey:         cfg.LLM.APIKey,
		BaseURL:        cfg.LLM.BaseURL,
		DefaultModel:   cfg.LLM.DefaultModel,
		EmbeddingModel: cfg.LLM.EmbeddingModel,
		Timeout:        cfg.LLM.Timeout,
	})
	if titleGenerator.Enabled() {
		logger.Info("llm_title_generation_enabled", "model", titleGenerator.DefaultModel(), "embedding_model", titleGenerator.EmbeddingModel())
	}
	topicService := topic.New(store.Pool(), agentService, publisher,
		topic.Options{Logger: logger, Titles: titleGenerator, TitleTimeout: cfg.LLM.Timeout})
	publisher.Observers = append(publisher.Observers, topic.NewSubtopicNotifier(topicService, logger))
	publisher.Observers = append(publisher.Observers, topic.NewRunNoticeObserver(topicService, logger))
	runService := runsvc.New(store.Pool(), topicService, agentService,
		publisher,
		runsvc.Options{
			Logger:               logger,
			RetryMaxAttempts:     cfg.Limits.RunRetryMaxAttempts,
			HeartbeatTimeout:     cfg.Limits.RunHeartbeatTimeout,
			ReconcileTimeout:     cfg.Limits.RunReconcileTimeout,
			ResultSubmitWindow:   cfg.Limits.ResultSubmitWindow,
			AutomationWorkExpiry: cfg.Limits.AutomationWorkExpiry,
			ContextBudgetTokens:  cfg.Limits.RunContextBudgetTokens,
			MinDaemonVersion:     cfg.Support.MinDaemonVersion,
			Quota:                modelQuotaService,
			LLM:                  titleGenerator,
		})
	workflowService := workflow.New(store.Pool(), topicService, titleGenerator, workflow.Options{
		Logger:     logger,
		RunTimeout: cfg.Limits.AutomationRunTimeout,
	})
	botService := bot.New(store.Pool(), agentService, topicService, publisher, notificationService, bot.Options{
		Logger:    logger,
		Vault:     secretVault,
		PublicURL: cfg.HTTP.PublicURL,
		LLM:       titleGenerator,
	})
	integrationService := integration.New(store.Pool(), agentService, topicService, runService, fileService, publisher, integration.Options{
		Logger:    logger,
		Vault:     secretVault,
		PublicURL: cfg.HTTP.PublicURL,
	})
	agentService.SetBotSummaryLoader(botService)
	agentService.SetIntegrationSummaryLoader(integrationService)
	notificationService.SetPushHook(integrationService.DeliverUserNotification)
	workflowService.SetBotHook(botService)
	runService.SetBotMemoryRecaller(botMemoryRecallerAdapter{bots: botService})
	publisher.Observers = append(publisher.Observers, botService, integrationService)
	topicService.SetWorkflowEvents(workflowService)
	// Run visibility follows run → topic ownership in the runs table: elevation approvals
	// only see topics the caller can see.
	agentService.SetRunVisibility(topicService.NewRunVisibility(runService))
	agentService.SetModelService(modelService)
	topicService.SetDirectModels(modelService, agentService)
	officialHost := officialruntime.New(store.Pool(), officialruntime.Options{
		Enabled:         cfg.OfficialRuntime.Enabled,
		Binary:          cfg.OfficialRuntime.DaemonBinary,
		DataDir:         cfg.EffectiveOfficialDataDir(),
		ControlPlaneURL: cfg.EffectiveOfficialControlPlaneURL(),
		Capacity:        cfg.OfficialRuntime.Capacity,
		Logger:          logger,
	})
	agentService.SetOfficialRuntime(officialHost)

	infraService := infra.New(store.Pool(), secretVault, infra.Options{})
	// One-click install distribution: pinned version manifest, controlled artifact downloads
	// and session state share the same config.
	// The service is still constructed when config is incomplete, but the endpoint that
	// generates connect commands fails closed and never emits an unusable command.
	installService := install.New(store.Pool(), install.Options{
		PublicURL:           cfg.HTTP.PublicURL,
		Environment:         string(cfg.Environment),
		Version:             cfg.Artifacts.Version,
		ControlplaneVersion: cfg.Artifacts.ControlplaneVersion,
		WebVersion:          cfg.Artifacts.WebVersion,
		DesktopVersion:      cfg.Artifacts.DesktopVersion,
		MinDaemonVersion:    cfg.Artifacts.MinDaemonVersion,
		Targets:             cfg.Artifacts.Targets,
		LocalDir:            cfg.Artifacts.LocalDir,
		BaseURL:             cfg.Artifacts.BaseURL,
		CacheDir:            cfg.EffectiveArtifactsCacheDir(),
		GitHubRepo:          cfg.Artifacts.GitHubRepo,
		GitHubTokenEnv:      cfg.Artifacts.GitHubTokenEnv,
		OfflineAfter:        cfg.Machine.OfflineAfter,
		Logger:              logger,
		Getenv:              os.Getenv,
	})
	// The update channel's artifact reference shares the pinned version and artifact source
	// with install distribution; when unconfigured, no updates are pushed and the page shows
	// "artifact source not configured" rather than handing machines a version they cannot download.
	var updateArtifacts machine.UpdateArtifacts
	if installService.Configured() {
		updateArtifacts = updateArtifactSource{installs: installService, publicURL: cfg.HTTP.PublicURL}
	}
	repositoryService := repository.New(store.Pool())
	machineService := machine.New(store.Pool(), machine.Options{
		Installer:            installService,
		UpdateArtifacts:      updateArtifacts,
		TargetVersion:        cfg.Artifacts.Version,
		MinDaemonVersion:     cfg.Support.MinDaemonVersion,
		ConnectTokenTTL:      cfg.Machine.ConnectTokenTTL,
		HeartbeatInterval:    cfg.Machine.HeartbeatInterval,
		OfflineAfter:         cfg.Machine.OfflineAfter,
		CredentialTTL:        cfg.Machine.CredentialTTL,
		DefaultVDesktopImage: cfg.EffectiveVirtualDesktopMeta().RecommendedImage,
		Repositories:         repositoryService,
	})
	machineService.SetNotifier(notificationService)

	// Runtime skill probing on demand: when skill import reads metadata, ask the machine
	// for one snapshot first.
	skillService.SetRuntimeSkillProbe(func(ctx context.Context, workspaceID, machineID string, paths []string) error {
		if len(paths) == 0 {
			_, _, err := machineService.ProbeRuntimeSkills(ctx, workspaceID, machineID)
			return err
		}
		return machineService.ProbeSkillContents(ctx, workspaceID, machineID, paths)
	})
	// Terminal sessions: machine shells and pod terminals. Pod terminal credentials are
	// requested from the cluster when the control plane starts the terminal and stay out of
	// session rows.
	shellService := shell.New(store.Pool(), shell.Options{
		Logger:       logger,
		OfflineAfter: cfg.Machine.OfflineAfter,
		SessionTTL:   cfg.SSH.SessionTTL,
		ExecCredential: func(ctx context.Context, workspaceID, clusterID string) (shell.ExecCredential, error) {
			credential, err := infraService.PodExecCredential(ctx, workspaceID, clusterID)
			if err != nil {
				return shell.ExecCredential{}, err
			}
			return shell.ExecCredential{
				APIServer: credential.APIServer, CAPEM: credential.CAPEM, Token: credential.Token,
			}, nil
		},
	})
	// App module: build execution targets are user-connected machines; deploy scope reuses
	// the same source of truth.
	appService := app.New(store.Pool(), secretVault, publisher,
		machineService, infraService, app.Options{Logger: logger})
	// App directory injection: linking a project to an app must confirm the app exists and
	// the caller is authorized.
	topicService.Projects().SetAppDirectory(appService)
	// app_id references are validated at the service boundary instead of adding a hard
	// foreign key that would block upgrades.
	infraService.SetAppValidator(appService)
	// Release module: rolling updates on user clusters with evidence read-back; also provides
	// in-flight release verification.
	releaseService := release.New(store.Pool(), publisher,
		appService, infraService, release.Options{
			Logger:              logger,
			HealthWindow:        cfg.Deploy.HealthWindow,
			PostNotice:          topicService.PostSystemNoticeOnce,
			RolloutTimeout:      cfg.Deploy.RolloutTimeout,
			RolloutPollInterval: cfg.Deploy.PollInterval,
			MaxLogLines:         cfg.Deploy.MaxLogLines,
			LogFollowHeartbeat:  cfg.Deploy.LogFollowHeartbeat,
			MetricsSampleTTL:    cfg.Limits.MetricsSampleInterval * 4,
			IngressNamespaces:   cfg.Deploy.IngressNamespaces,
		})
	logStore := logstore.NewPGStore(store.Pool(), logger)
	logCollector := logstore.NewCollector(store.Pool(), logStore, infraService, logger)
	monitoringStore := monitoring.NewPGStore(store.Pool(), logger)
	monitoringService := monitoring.New(store.Pool(), monitoringStore, secretVault, logger)
	monitoringCollector := monitoring.NewCollector(store.Pool(), monitoringService, infraService, logger)
	mailer := mail.New(cfg.Auth.Mail)
	alertingService := alerting.New(store.Pool(), monitoringStore, notificationService, secretVault, logger)
	alertingService.SetPublicURL(cfg.HTTP.PublicURL)
	alertingService.SetMailer(mailer)
	alertingEngine := alerting.NewEngine(alertingService, logger)
	opsService := ops.New(store.Pool(), topicService, agentService, notificationService, logger)
	publisher.Observers = append(publisher.Observers, opsService)
	alertingService.SetAlertHooks(
		func(ctx context.Context, ev alerting.Event, rule alerting.Rule) {
			opsService.HandleAlertFiring(ctx, ops.AlertSnapshot{
				WorkspaceID:  ev.WorkspaceID,
				EventID:      ev.ID,
				RuleID:       ev.RuleID,
				RuleName:     ev.RuleName,
				ScopeKind:    ev.ScopeKind,
				ScopeID:      ev.ScopeID,
				TargetName:   ev.TargetName,
				Severity:     ev.Severity,
				MetricName:   ev.MetricName,
				TriggerExpr:  ev.TriggerExpr,
				TriggerValue: ev.TriggerValue,
				Threshold:    ev.Threshold,
				Operator:     ev.Operator,
				Summary:      ev.Annotations["summary"],
				Labels:       ev.Labels,
			})
		},
		func(ctx context.Context, ev alerting.Event, rule alerting.Rule) {
			opsService.HandleAlertResolved(ctx, ops.AlertSnapshot{
				WorkspaceID: ev.WorkspaceID,
				EventID:     ev.ID,
				RuleID:      ev.RuleID,
				RuleName:    ev.RuleName,
				ScopeKind:   ev.ScopeKind,
				ScopeID:     ev.ScopeID,
				TargetName:  ev.TargetName,
				Severity:    ev.Severity,
			})
		},
	)
	machineService.SetCollectorResolver(monitoringService.EffectiveMachineCollector)
	machineService.SetAlertProvisioner(alertingService.ProvisionTarget)
	infraService.SetAlertProvisioner(alertingService.ProvisionTarget)
	appService.SetAlertProvisioner(alertingService.ProvisionTarget)
	appService.SetLogStore(logStore)
	appService.SetDeployReleaseFunc(releaseService.DeployFromAppDeploy)
	infraService.SetDeployTargets(releaseService)
	reapers := team.NewRegistry(team.CoreReaper{}, machine.Reaper{}, agent.Reaper{}, topic.Reaper{},
		runsvc.Reaper{}, infra.Reaper{}, app.Reaper{})
	teamService := team.New(store.Pool(), cfg.Auth.InvitationTTL, reapers)
	teamService.SetBlobCleaner(fileService)

	return services{
		identity:            identity.New(store.Pool(), cfg.Auth, cfg.I18N.Locales, cfg.I18N.DefaultLocale),
		team:                teamService,
		connections:         connection.New(store.Pool(), secretVault),
		files:               fileService,
		fields:              field.New(store.Pool()),
		agents:              agentService,
		bots:                botService,
		integrations:        integrationService,
		skills:              skillService,
		machines:            machineService,
		idempotency:         idempotency.New(store.Pool(), 24*time.Hour),
		mailer:              mailer,
		topics:              topicService,
		runs:                runService,
		infra:               infraService,
		apps:                appService,
		releases:            releaseService,
		logStore:            logStore,
		logCollector:        logCollector,
		monitoring:          monitoringService,
		monitoringCollector: monitoringCollector,
		alerting:            alertingService,
		alertingEngine:      alertingEngine,
		ops:                 opsService,
		repository:          repositoryService,
		installs:            installService,
		workflows:           workflowService,
		shells:              shellService,
		modelcfg:            modelService,
		modelquotas:         modelQuotaService,
		notifications:       notificationService,
		publisher:           publisher,
		official:            officialHost,
		stats: stats.New(store.Pool(), stats.Options{
			// Online detection uses the same threshold as the machine module; instance
			// evidence older than 4 sampling periods is marked stale.
			OfflineAfter:       cfg.Machine.OfflineAfter,
			InstanceStaleAfter: cfg.Limits.MetricsSampleInterval * 4,
			// CPU/memory sampled on demand through the same metrics read path as instance
			// observation; samples older than 4 sampling periods expire.
			ResourceSampleTTL: cfg.Limits.MetricsSampleInterval * 4,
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
		}),
	}, nil
}

func devTokenEntries(cfg config.Config) []auth.TokenEntry {
	entries := make([]auth.TokenEntry, 0, len(cfg.DevTokens))
	for index, token := range cfg.DevTokens {
		entries = append(entries, auth.TokenEntry{
			Token:       token.Token,
			UserID:      token.UserID,
			DisplayName: "dev-user-" + strconv.Itoa(index+1),
			WorkspaceID: token.WorkspaceID,
			Role:        token.Role,
			AppIDs:      token.AppIDs,
		})
	}
	return entries
}

func signalContext() (context.Context, context.CancelFunc) {
	return signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
}

func writeJSON(out *os.File, value any) {
	encoder := json.NewEncoder(out)
	encoder.SetIndent("", "  ")
	_ = encoder.Encode(value)
}

// updateArtifactSource turns the pinned-version artifacts from install distribution into
// the references the update channel needs.
//
// The URL is generated by the control plane (fixed path + machine platform); the daemon
// does not accept arbitrary URL overrides, so a server configured with an arbitrary address
// cannot turn the daemon into a downloader for arbitrary binaries.
type updateArtifactSource struct {
	installs  *install.Service
	publicURL string
}

func (u updateArtifactSource) ArtifactRef(ctx context.Context, osName, arch string) (machine.ArtifactRef, error) {
	target, err := u.installs.Target(ctx, osName, arch)
	if err != nil {
		return machine.ArtifactRef{}, err
	}
	return machine.ArtifactRef{
		Version: target.Version,
		SHA256:  target.SHA256,
		Size:    target.Size,
		URL:     strings.TrimRight(u.publicURL, "/") + "/api/v1/machines/artifacts/" + osName + "/" + arch,
	}, nil
}

// botMemoryRecallerAdapter adapts bot.Service associative memory recall to run.BotMemoryRecaller.
type botMemoryRecallerAdapter struct {
	bots *bot.Service
}

func (a botMemoryRecallerAdapter) RecallForPrompt(ctx context.Context, q sqlkit.Querier, workspaceID, agentID, cue string, limit int) ([]runsvc.BotRecalledMemory, error) {
	items, err := a.bots.RecallForPrompt(ctx, q, workspaceID, agentID, cue, limit)
	if err != nil {
		return nil, err
	}
	out := make([]runsvc.BotRecalledMemory, 0, len(items))
	for _, item := range items {
		out = append(out, runsvc.BotRecalledMemory{
			ID:         item.Entry.ID,
			Kind:       item.Entry.Kind,
			Summary:    item.Entry.Summary,
			Content:    item.Entry.Content,
			Tags:       item.Entry.Tags,
			Importance: item.Entry.Importance,
			Pinned:     item.Entry.Pinned,
			Provenance: item.Entry.Provenance,
			Score:      item.Score,
			UpdatedAt:  item.Entry.UpdatedAt,
		})
	}
	return out, nil
}

func (a botMemoryRecallerAdapter) DistillEnabled() bool {
	return a.bots != nil && a.bots.DistillEnabled()
}

func (a botMemoryRecallerAdapter) DistillArchiveTranscript(ctx context.Context, workspaceID, agentID, topicID string, startSeq, endSeq int64, transcript string) {
	if a.bots == nil {
		return
	}
	a.bots.DistillArchiveTranscript(ctx, workspaceID, agentID, topicID, startSeq, endSeq, transcript)
}
