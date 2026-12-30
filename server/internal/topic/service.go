package topic

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/contracts/go/v1/authz"
	"github.com/podgents/podgents/server/internal/audit"
	"github.com/podgents/podgents/server/internal/events"
	"github.com/podgents/podgents/server/internal/field"
	"github.com/podgents/podgents/server/internal/sqlkit"
)

// UsageChecker validates that the originating user may use a private agent on every trigger.
type UsageChecker interface {
	CheckUsageWith(ctx context.Context, q sqlkit.Querier, workspaceID, agentID, userID string, arrangedByOwner bool) (authz.Decision, error)
}

// GateCheckpoint atomically attaches a new interaction card to its run.
type GateCheckpoint func(context.Context, pgx.Tx, Message) error

// WorkflowEventSink starts automation recipes from collaboration events without an import cycle.
type WorkflowEventSink interface {
	TopicEvent(ctx context.Context, workspaceID, topicID, event, eventKey string) error
	StartAutomation(ctx context.Context, workspaceID, topicID, workflowID, decisionID string) (string, error)
	ResolveGateTx(ctx context.Context, tx pgx.Tx, workspaceID string, msg Message, answer MessageInteraction) (afterCommit func(), err error)
}

// TextGenerator is the minimal interface for the control plane's helper model.
type TextGenerator interface {
	Enabled() bool
	GenerateText(ctx context.Context, systemPrompt, userPrompt string) (string, error)
}

// Options holds service instance parameters.
type Options struct {
	Logger       *slog.Logger
	Now          func() time.Time
	Titles       TextGenerator
	TitleTimeout time.Duration
}

type deps struct {
	pool  *pgxpool.Pool
	pub   *events.Publisher
	usage UsageChecker
	now   func() time.Time
	log   *slog.Logger
}

// Service is the entry point for topics, messages, rounds, and trigger decisions.
type Service struct {
	deps
	fields             *field.Service
	groups             *GroupService
	projects           *ProjectService
	titles             TextGenerator
	titleTimeout       time.Duration
	workflowEvents     WorkflowEventSink
	directModelCatalog DirectModelCatalog
	directModels       DirectModelManager
}

// New builds the topic service.
func New(pool *pgxpool.Pool, usage UsageChecker, publisher *events.Publisher, opts Options) *Service {
	if opts.Now == nil {
		opts.Now = func() time.Time { return time.Now().UTC() }
	}
	if opts.Logger == nil {
		opts.Logger = slog.Default()
	}
	if opts.TitleTimeout <= 0 {
		opts.TitleTimeout = 6 * time.Second
	}
	shared := deps{pool: pool, pub: publisher, usage: usage, now: opts.Now, log: opts.Logger}
	svc := &Service{
		deps:         shared,
		fields:       field.New(pool),
		groups:       &GroupService{deps: shared},
		projects:     &ProjectService{deps: shared},
		titles:       opts.Titles,
		titleTimeout: opts.TitleTimeout,
	}
	svc.projects.topics = svc
	return svc
}

// SetWorkflowEvents wires event-triggered workflows after both services exist.
func (s *Service) SetWorkflowEvents(sink WorkflowEventSink) {
	s.workflowEvents = sink
}

// notifyWorkflowEvent delivers collaboration events on a best-effort basis.
func (s *Service) notifyWorkflowEvent(ctx context.Context, workspaceID, topicID, event, eventKey string) {
	if s.workflowEvents == nil {
		return
	}
	if err := s.workflowEvents.TopicEvent(ctx, workspaceID, topicID, event, eventKey); err != nil {
		s.log.Warn("workflow_event_failed", "event", event, "topic_id", topicID, "error", err)
	}
}

// Groups returns the work group service sharing pool, publisher, and clock with topics.
func (s *Service) Groups() *GroupService { return s.groups }

// Projects returns the project service.
func (s *Service) Projects() *ProjectService { return s.projects }

// SetClock fixes the clock for tests.
func (s *Service) SetClock(now func() time.Time) {
	s.now = now
	s.groups.now = now
	s.projects.now = now
}

// mapDBErr returns err unchanged if it is already an APIError; otherwise wraps it with code.
func mapDBErr(err error, code v1.ErrorCode) error {
	if err == nil {
		return nil
	}
	var apiErr v1.APIError
	if errors.As(err, &apiErr) {
		return err
	}
	return v1.NewAPIError(code, nil)
}

func (d deps) withTx(ctx context.Context, fn func(tx pgx.Tx) error) error {
	ran := false
	err := sqlkit.WithTx(ctx, d.pool, func(tx pgx.Tx) error {
		ran = true
		return fn(tx)
	})
	if ran {
		return mapDBErr(err, v1.ErrInternal)
	}
	return mapDBErr(err, v1.ErrUnavailable)
}

func withTxValue[T any](ctx context.Context, d deps, fn func(tx pgx.Tx) (T, error)) (T, error) {
	ran := false
	val, err := sqlkit.WithTxValue(ctx, d.pool, func(tx pgx.Tx) (T, error) {
		ran = true
		return fn(tx)
	})
	if ran {
		return val, mapDBErr(err, v1.ErrInternal)
	}
	return val, mapDBErr(err, v1.ErrUnavailable)
}

// audit records the operation source inside the business transaction; failures are logged only.
func (d deps) audit(ctx context.Context, tx pgx.Tx, workspaceID string, actor Actor, action, targetKind, targetID string,
	details map[string]any, meta RequestMeta) {
	entry := audit.Entry{
		WorkspaceID: workspaceID, ActorKind: actor.Kind, ActorID: actor.ID,
		Action: action, TargetKind: targetKind, TargetID: targetID,
		RequestID: meta.RequestID, TraceID: meta.TraceID, Details: details,
	}
	if err := audit.Write(ctx, tx, entry); err != nil {
		d.log.Error("topic_audit_failed", "error", err, "workspace_id", workspaceID, "action", action)
	}
}

// emit writes events after commit; event failure never rolls back committed facts.
func (d deps) emit(ctx context.Context, envelope v1.EventEnvelope) {
	if d.pub == nil {
		return
	}
	envelope.EventID = uuid.NewString()
	envelope.SchemaVersion = v1.SchemaVersion
	envelope.OccurredAt = d.now().UTC()
	if envelope.Source.Kind == "" || envelope.Source.ID == "" {
		envelope.Source = v1.EventSource{Kind: v1.SourceKindSystem, ID: "controlplane"}
	}
	if envelope.Causality.TraceID == "" {
		envelope.Causality.TraceID = uuid.NewString()
	}
	if _, err := d.pub.Append(ctx, envelope); err != nil {
		d.log.Error("topic_event_failed", "error", err,
			"workspace_id", envelope.WorkspaceID, "type", string(envelope.Type))
	}
}

func mustPayload(value any) json.RawMessage {
	return sqlkit.MarshalJSONOr(value, []byte(`{}`))
}

func sourceFor(actor Actor) v1.EventSource {
	if actor.Kind == "agent" {
		return v1.EventSource{Kind: v1.SourceKindAgent, ID: actor.ID}
	}
	if actor.Kind == "user" {
		return v1.EventSource{Kind: v1.SourceKindUser, ID: actor.ID}
	}
	return v1.EventSource{Kind: v1.SourceKindSystem, ID: "controlplane"}
}

func traceOr(values ...string) string {
	for _, value := range values {
		if strings.TrimSpace(value) != "" {
			return value
		}
	}
	return uuid.NewString()
}

func encodeCursor(pinned bool, createdAt time.Time, id string) string {
	return sqlkit.EncodePinnedTimeIDCursor(pinned, createdAt, id)
}

func decodeCursor(cursor string) (bool, time.Time, string, error) {
	pinned, createdAt, id, err := sqlkit.DecodePinnedTimeIDCursor(cursor)
	if err != nil {
		return false, time.Time{}, "", invalid("cursor", "invalid_cursor")
	}
	if _, err := uuid.Parse(id); err != nil {
		return false, time.Time{}, "", invalid("cursor", "invalid_cursor")
	}
	return pinned, createdAt, id, nil
}

// hasControlChars reports whether value contains ASCII control characters.
func hasControlChars(value string) bool {
	for _, r := range value {
		if r < 0x20 || r == 0x7f {
			return true
		}
	}
	return false
}
