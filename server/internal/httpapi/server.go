// Package httpapi is the control-plane HTTP entrypoint.
//
// It owns request IDs and tracing, authentication and workspace boundary checks,
// unified authorization, idempotency keys, error responses, metadata, static web serving,
// event streams, and domain route assembly (see routes_*.go).
package httpapi

import (
	"context"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/go-chi/chi/v5"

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

// Server aggregates control-plane dependencies. Nil domain services cause their endpoints to fail honestly with unavailable.
type Server struct {
	Config    config.Config
	Journal   events.Journal
	Hub       *events.Hub
	Resolver  auth.Resolver
	Logger    *slog.Logger
	StartedAt time.Time
	Version   string
	Ready     func(ctx context.Context) error

	Identity       *identity.Service
	Team           *team.Service
	Connections    *connection.Service
	Files          *file.Service
	Fields         *field.Service
	Machines       *machine.Service
	Installs       *install.Service
	Agents         *agent.Service
	Bots           *bot.Service
	Integrations   *integration.Service
	BotStage       *botstage.Service
	VDesktopPool   *vdesktoppool.Service
	stageWeb       *botStageWebHub
	Skills         *skill.Service
	Idempotency    *idempotency.Service
	Mailer         mail.Sender
	Shell          *shell.Service
	SSHHostKey     string
	SSHFingerprint string
	SSHGateway     *sshgw.Server
	shellWeb       *shellWebHub
	Topics         *topic.Service
	Runs           *run.Service
	Infra          *infra.Service
	App            *app.Service
	Release        *release.Service
	LogStore       logstore.Store
	Monitoring     *monitoring.Service
	Alerting       *alerting.Service
	Ops            *ops.Service
	Audit          *audit.Service
	Stats          *stats.Service
	Workflows      *workflow.Service
	ModelServices  *modelcfg.Service
	ModelQuotas    *modelquota.Service
	Notifications  *notification.Service
	Repositories   *repository.Service

	FileVisibility          FileVisibility
	TopicVisibility         TopicVisibility
	EventVisibilityCacheTTL time.Duration
	ObserveModeCheck        func(ctx context.Context, workspaceID, runID, topicID string) (bool, error)
	Now                     func() time.Time

	streams     context.Context
	stopStreams context.CancelFunc

	agentRules          map[string]agentRule
	desktopReleasesOnce sync.Once
	desktopReleases     *desktopReleaseResolver

	metaOnce   sync.Once
	metaBody   []byte
	metaLenStr string
	metaETag   string
}

// New constructs the server with default hubs and stage relay.
func New(cfg config.Config, journal events.Journal, hub *events.Hub, resolver auth.Resolver, logger *slog.Logger) *Server {
	if hub == nil {
		hub = events.NewHub()
	}
	if logger == nil {
		logger = slog.Default()
	}
	streams, stopStreams := context.WithCancel(context.Background())
	srv := &Server{
		streams:     streams,
		stopStreams: stopStreams,
		Config:      cfg,
		Journal:     journal,
		Hub:         hub,
		Resolver:    resolver,
		Logger:      logger,
		StartedAt:   time.Now().UTC(),
		shellWeb:    newShellWebHub(),
		stageWeb:    newBotStageWebHub(),
	}
	srv.BotStage = botstage.New(botstage.Options{
		Now:               srv.now,
		Logger:            logger,
		OnControlReleased: srv.onStageControlReleased,
	})
	srv.desktopReleases = newDesktopReleaseResolver(srv.now)
	return srv
}

// Routes assembles the router matching contracts/api/v1/openapi.yaml (/api/v1 prefix).
func (s *Server) Routes() http.Handler {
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
	router.Get("/install.sh", s.handleInstallScript)

	router.Route("/api/v1", func(api chi.Router) {
		s.registerPublicAndDaemonRoutes(api)
		api.Group(func(protected chi.Router) {
			protected.Use(s.requireAuth)
			protected.Use(s.agentRouteGuard)
			protected.Use(s.credentialGuard)
			ws := wsRoutes{s: s, protected: protected}
			s.registerAccountAndWorkspaceRoutes(protected, ws)
			s.registerCollabRoutes(ws)
			s.registerInfraRoutes(ws)
			s.registerDeliveryAndOpsRoutes(ws)
		})
	})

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
	writeJSON(w, http.StatusOK, map[string]any{"status": "ok", "product": "podgents"})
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
