package topic

import (
	"context"
	"encoding/base64"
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
)

// UsageChecker validates that the originating user may use a private agent on every trigger.
type UsageChecker interface {
	CheckUsage(ctx context.Context, workspaceID, agentID, userID string, arrangedByOwner bool) (authz.Decision, error)
}

// GateCheckpoint atomically attaches a new interaction card to its run.
type GateCheckpoint func(context.Context, pgx.Tx, Message) error

// WorkflowEventSink starts automation recipes from collaboration events. The
// workflow service implements it; the topic service only knows this interface to
// avoid an import cycle.
type WorkflowEventSink interface {
	TopicEvent(ctx context.Context, workspaceID, topicID, event, eventKey string) error
	StartAutomation(ctx context.Context, workspaceID, topicID, workflowID, decisionID string) (string, error)
	ResolveGateTx(ctx context.Context, tx pgx.Tx, workspaceID string, msg Message, answer MessageInteraction) (afterCommit func(), err error)
}

// TextGenerator is the minimal interface for the control plane's helper model, implemented by llm.Client.
// When disabled it must return Enabled=false so the topic service skips upstream calls entirely.
type TextGenerator interface {
	Enabled() bool
	GenerateText(ctx context.Context, systemPrompt, userPrompt string) (string, error)
}

// Options holds service instance parameters.
type Options struct {
	Logger *slog.Logger
	Now    func() time.Time
	// Titles generates topic titles on creation; nil derives the title from the first message.
	Titles TextGenerator
	// TitleTimeout bounds a single title generation; <=0 uses the default.
	TitleTimeout time.Duration
}

type deps struct {
	pool  *pgxpool.Pool
	pub   *events.Publisher
	usage UsageChecker
	now   func() time.Time
	log   *slog.Logger
}

// Service is the sole entry point for topics, messages, turns, and trigger decisions.
type Service struct {
	deps
	fields         *field.Service
	groups         *GroupService
	projects       *ProjectService
	titles         TextGenerator
	titleTimeout   time.Duration
	workflowEvents WorkflowEventSink
}

// New builds the topic service. usage is the agent service; publisher may be nil (tests emit no events).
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
	return &Service{
		deps:         shared,
		fields:       field.New(pool),
		groups:       &GroupService{deps: shared},
		projects:     &ProjectService{deps: shared},
		titles:       opts.Titles,
		titleTimeout: opts.TitleTimeout,
	}
}

// SetWorkflowEvents wires event-triggered workflows after both services exist.
func (s *Service) SetWorkflowEvents(sink WorkflowEventSink) {
	s.workflowEvents = sink
}

// notifyWorkflowEvent is best-effort: a failing automation lookup must not fail
// the message or handoff that produced the event.
func (s *Service) notifyWorkflowEvent(ctx context.Context, workspaceID, topicID, event, eventKey string) {
	if s.workflowEvents == nil {
		return
	}
	if err := s.workflowEvents.TopicEvent(ctx, workspaceID, topicID, event, eventKey); err != nil {
		s.log.Warn("workflow_event_failed", "event", event, "topic_id", topicID, "error", err)
	}
}

// Groups returns the work group service, sharing the pool, event publisher, and clock with topics.
func (s *Service) Groups() *GroupService { return s.groups }

// Projects returns the project service.
func (s *Service) Projects() *ProjectService { return s.projects }

// SetClock fixes the clock for tests.
func (s *Service) SetClock(now func() time.Time) {
	s.now = now
	s.groups.now = now
	s.projects.now = now
}

type rowQuerier interface {
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}

// memberRole returns the user's effective workspace role; empty if not a member.
func memberRole(ctx context.Context, q rowQuerier, workspaceID, userID string) (string, error) {
	var role string
	err := q.QueryRow(ctx, `
		SELECT role FROM workspace_members
		WHERE workspace_id = $1 AND user_id = $2 AND removed_at IS NULL`,
		workspaceID, userID).Scan(&role)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", nil
	}
	if err != nil {
		return "", v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	return role, nil
}

// memberAccess returns the member's effective role, permissions and app grants.
func memberAccess(ctx context.Context, q rowQuerier, workspaceID, userID string) (string, []v1.PermissionPoint, []string, error) {
	var role, roleID string
	var appIDs []string
	var points []string
	err := q.QueryRow(ctx, `
		SELECT m.role, coalesce(m.role_id::text, ''), m.app_ids, coalesce(r.permission_points, '{}')
		FROM workspace_members m
		LEFT JOIN workspace_roles r ON r.id = m.role_id AND r.workspace_id = m.workspace_id
		WHERE m.workspace_id = $1 AND m.user_id = $2 AND m.removed_at IS NULL`,
		workspaceID, userID).Scan(&role, &roleID, &appIDs, &points)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", nil, nil, nil
	}
	if err != nil {
		return "", nil, nil, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	if appIDs == nil {
		appIDs = []string{}
	}
	return role, effectivePermissions(v1.UserRole(role), roleID, points), appIDs, nil
}

// effectivePermissions uses the built-in preset unless a custom role is assigned.
func effectivePermissions(role v1.UserRole, roleID string, custom []string) []v1.PermissionPoint {
	if roleID == "" {
		return v1.PresetPermissionPoints(role)
	}
	out := make([]v1.PermissionPoint, 0, len(custom))
	for _, point := range custom {
		out = append(out, v1.PermissionPoint(point))
	}
	return out
}

func requireMember(ctx context.Context, q rowQuerier, workspaceID, userID string) error {
	role, err := memberRole(ctx, q, workspaceID, userID)
	if err != nil {
		return err
	}
	if role == "" {
		return v1.NewAPIError(v1.ErrWorkspaceScope, nil)
	}
	return nil
}

// authorizeActor validates the write actor and returns the originating user.
// Users are judged by workspace role and permission point; an agent uses the originating
// user's grant for that agent plus that user's role and app grants (ADR-0010), and the
// user must still be a workspace member (SEC-01).
func (s *Service) authorizeActor(ctx context.Context, q rowQuerier, workspaceID string, actor Actor, point v1.PermissionPoint) (string, error) {
	if actor.Kind == "" {
		return "", invalid("actor", "missing_actor")
	}
	switch actor.Kind {
	case "user":
		if actor.ID == "" {
			return "", invalid("actor", "missing_actor")
		}
		role, permissions, _, err := memberAccess(ctx, q, workspaceID, actor.ID)
		if err != nil {
			return "", err
		}
		if role == "" {
			return "", v1.NewAPIError(v1.ErrWorkspaceScope, nil)
		}
		decision := authz.Decide(authz.Actor{
			Kind: authz.ActorUser, ID: actor.ID, WorkspaceID: workspaceID,
			Role: v1.UserRole(role), Permissions: permissions,
		}, authz.Request{WorkspaceID: workspaceID, Point: point}, s.now())
		if !decision.Allowed {
			code := decision.Code
			if code == "" {
				code = v1.ErrForbidden
			}
			return "", v1.NewAPIError(code, map[string]any{"reason": decision.Reason})
		}
		return actor.ID, nil
	case "agent":
		if actor.ID == "" || actor.UserID == "" {
			return "", invalid("actor", "missing_original_user")
		}
		if err := requireMember(ctx, q, workspaceID, actor.UserID); err != nil {
			return "", err
		}
		enabled, err := loadAgentEnabled(ctx, q, workspaceID, actor.ID)
		if err != nil {
			return "", err
		}
		if !enabled {
			return "", v1.NewAPIError(v1.ErrForbidden, map[string]any{"reason": "agent_disabled"})
		}
		role, permissions, appIDs, err := memberAccess(ctx, q, workspaceID, actor.UserID)
		if err != nil {
			return "", err
		}
		points, err := loadAgentGrant(ctx, q, workspaceID, actor.ID, actor.UserID)
		if err != nil {
			return "", err
		}
		decision := authz.Decide(authz.Actor{
			Kind: authz.ActorAgent, ID: actor.ID, WorkspaceID: workspaceID,
			Role: v1.UserRole(role), Permissions: permissions, AppIDs: appIDs,
			Capabilities: grantPoints(points),
		}, authz.Request{WorkspaceID: workspaceID, Point: point}, s.now())
		if !decision.Allowed {
			code := decision.Code
			if code == "" {
				code = v1.ErrForbidden
			}
			return "", v1.NewAPIError(code, map[string]any{"reason": decision.Reason})
		}
		return actor.UserID, nil
	default:
		return "", invalid("actor", "unknown_actor_kind")
	}
}

// loadAgentEnabled reads whether an agent is enabled; disabled agents accept no new writes.
func loadAgentEnabled(ctx context.Context, q rowQuerier, workspaceID, agentID string) (bool, error) {
	var enabled bool
	err := q.QueryRow(ctx, `
		SELECT enabled FROM agents
		WHERE workspace_id = $1 AND id = $2 AND deleted_at IS NULL`,
		workspaceID, agentID).Scan(&enabled)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, v1.NewAPIError(v1.ErrNotFound, nil)
	}
	if err != nil {
		return false, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	return enabled, nil
}

// loadAgentGrant reads the originating user's personal grant for this agent; no row means unauthorized.
func loadAgentGrant(ctx context.Context, q rowQuerier, workspaceID, agentID, userID string) ([]string, error) {
	var points []string
	err := q.QueryRow(ctx, `
		SELECT permission_points FROM agent_permission_grants
		WHERE workspace_id = $1 AND agent_id = $2 AND user_id = $3`,
		workspaceID, agentID, userID).Scan(&points)
	if errors.Is(err, pgx.ErrNoRows) {
		return []string{}, nil
	}
	if err != nil {
		return nil, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	if points == nil {
		points = []string{}
	}
	return points, nil
}

func grantPoints(points []string) []v1.PermissionPoint {
	out := make([]v1.PermissionPoint, 0, len(points))
	for _, point := range points {
		out = append(out, v1.PermissionPoint(point))
	}
	return out
}

// agentBrief holds agent metadata needed to validate participants.
type agentBrief struct {
	ID        string
	Name      string
	CreatedBy string
	Enabled   bool
	Deleted   bool
}

func loadAgentBrief(ctx context.Context, q rowQuerier, workspaceID, agentID string) (agentBrief, error) {
	var brief agentBrief
	err := q.QueryRow(ctx, `
		SELECT id::text, name, created_by::text, enabled, deleted_at IS NOT NULL
		FROM agents WHERE workspace_id = $1 AND id = $2`,
		workspaceID, agentID).Scan(&brief.ID, &brief.Name, &brief.CreatedBy, &brief.Enabled, &brief.Deleted)
	if errors.Is(err, pgx.ErrNoRows) {
		return agentBrief{}, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{
			"field": "agent_id", "reason": "agent_not_found", "agent_id": agentID,
		})
	}
	if err != nil {
		return agentBrief{}, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	return brief, nil
}

// canUse checks whether a user (the origin) may currently trigger the agent; returns false
// rather than fabricating work when unavailable.
func (d deps) canUse(ctx context.Context, workspaceID, agentID, userID string, arranged bool) (bool, error) {
	if d.usage == nil {
		return false, v1.NewAPIError(v1.ErrUnavailable, map[string]any{"reason": "agent_usage_unavailable"})
	}
	decision, err := d.usage.CheckUsage(ctx, workspaceID, agentID, userID, arranged)
	if err != nil {
		var apiErr v1.APIError
		if errors.As(err, &apiErr) && (apiErr.Code == v1.ErrNotFound || apiErr.Code == v1.ErrAgentUsageDenied) {
			return false, nil
		}
		return false, err
	}
	return decision.Allowed, nil
}

// authorizeVisible checks that the subject may view a topic: membership plus (public or participant).
// Invisible topics always return not_found so their existence is not leaked.
func (s *Service) authorizeVisible(ctx context.Context, q rowQuerier, topic topicRow, userID string) error {
	if err := requireMember(ctx, q, topic.WorkspaceID, userID); err != nil {
		return err
	}
	if topic.Visibility == "public" {
		return nil
	}
	ok, err := isParticipant(ctx, q, topic.WorkspaceID, topic.ID, "user", userID)
	if err != nil {
		return err
	}
	if !ok {
		return v1.NewAPIError(v1.ErrNotFound, nil)
	}
	return nil
}

// authorizeActorVisible checks topic visibility by actor type: a user must be a participant;
// an agent must be a participant (its originating user must still be a member).
// Invisible private topics return not_found.
func (s *Service) authorizeActorVisible(ctx context.Context, q rowQuerier, topic topicRow, actor Actor, actorUserID string) error {
	if actor.Kind != "agent" {
		return s.authorizeVisible(ctx, q, topic, actorUserID)
	}
	if err := requireMember(ctx, q, topic.WorkspaceID, actorUserID); err != nil {
		return err
	}
	if topic.Visibility == "public" {
		return nil
	}
	ok, err := isParticipant(ctx, q, topic.WorkspaceID, topic.ID, "agent", actor.ID)
	if err != nil {
		return err
	}
	if !ok {
		return v1.NewAPIError(v1.ErrNotFound, nil)
	}
	return nil
}

// requireAgentParticipant requires the agent itself to be a topic participant; users join
// automatically when speaking publicly.
func (s *Service) requireAgentParticipant(ctx context.Context, q rowQuerier, topic topicRow, actor Actor) error {
	if actor.Kind != "agent" {
		return nil
	}
	ok, err := isParticipant(ctx, q, topic.WorkspaceID, topic.ID, "agent", actor.ID)
	if err != nil {
		return err
	}
	if !ok {
		return v1.NewAPIError(v1.ErrForbidden, map[string]any{"reason": "agent_not_participant"})
	}
	return nil
}

// participantIsAgent returns the actor's identity key in the topic participant table.
func participantIsAgent(actor Actor, actorUserID string) (string, string) {
	if actor.Kind == "agent" {
		return "agent", actor.ID
	}
	return "user", actorUserID
}

func isParticipant(ctx context.Context, q rowQuerier, workspaceID, topicID, kind, id string) (bool, error) {
	var exists bool
	err := q.QueryRow(ctx, `
		SELECT EXISTS (
			SELECT 1 FROM topic_participants
			WHERE workspace_id = $1 AND topic_id = $2 AND participant_kind = $3
			  AND participant_id = $4 AND removed_at IS NULL)`,
		workspaceID, topicID, kind, id).Scan(&exists)
	if err != nil {
		return false, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	return exists, nil
}

// canManage reports whether the actor may change participants, visibility, mode, and owner.
// Participants and, when the owner is an agent, its creator may manage; admin status does not
// automatically grant private-topic access.
func (s *Service) canManage(ctx context.Context, q rowQuerier, topic topicRow, actor Actor) (bool, error) {
	if actor.Kind == "agent" {
		if actor.ID != topic.OwnerID {
			// An agent's creator may also manage; an ordinary agent can manage only topics it owns.
			row, err := loadAgentBrief(ctx, q, topic.WorkspaceID, actor.ID)
			if err != nil {
				return false, err
			}
			if row.CreatedBy != topic.OwnerID {
				return false, nil
			}
		}
		return isParticipant(ctx, q, topic.WorkspaceID, topic.ID, "agent", actor.ID)
	}
	ok, err := isParticipant(ctx, q, topic.WorkspaceID, topic.ID, "user", actor.ID)
	if err != nil || ok {
		return ok, err
	}
	if topic.OwnerKind == "agent" {
		brief, err := loadAgentBrief(ctx, q, topic.WorkspaceID, topic.OwnerID)
		if err != nil {
			return false, err
		}
		return brief.CreatedBy == actor.ID, nil
	}
	return false, nil
}

// audit records the operation source inside the business transaction; failure does not roll
// back the business but is logged.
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

// emit writes events after commit; event failure does not roll back committed business facts.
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
	payload, err := json.Marshal(value)
	if err != nil {
		return json.RawMessage(`{}`)
	}
	return payload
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

// Pagination cursor: pinned flag + created_at + id; unparseable cursors are rejected to avoid
// treating an offset as a cursor and skipping pages.
// Legacy two-part cursors (created_at|id) continue as unpinned and still page correctly.
func encodeCursor(pinned bool, createdAt time.Time, id string) string {
	flag := "u"
	if pinned {
		flag = "p"
	}
	return base64.RawURLEncoding.EncodeToString([]byte(flag + "|" + createdAt.UTC().Format(time.RFC3339Nano) + "|" + id))
}

func decodeCursor(cursor string) (bool, time.Time, string, error) {
	raw, err := base64.RawURLEncoding.DecodeString(cursor)
	if err != nil {
		return false, time.Time{}, "", invalid("cursor", "invalid_cursor")
	}
	parts := strings.SplitN(string(raw), "|", 3)
	if len(parts) < 2 {
		return false, time.Time{}, "", invalid("cursor", "invalid_cursor")
	}
	pinned := false
	if len(parts) == 3 {
		switch parts[0] {
		case "p":
			pinned = true
		case "u":
		default:
			return false, time.Time{}, "", invalid("cursor", "invalid_cursor")
		}
		parts = parts[1:]
	}
	createdAt, err := time.Parse(time.RFC3339Nano, parts[0])
	if err != nil {
		return false, time.Time{}, "", invalid("cursor", "invalid_cursor")
	}
	if _, err := uuid.Parse(parts[1]); err != nil {
		return false, time.Time{}, "", invalid("cursor", "invalid_cursor")
	}
	return pinned, createdAt, parts[1], nil
}

// hasControlChars rejects control characters such as newlines and tabs so multiline text
// does not leak into logs, events, and keys.
func hasControlChars(value string) bool {
	for _, r := range value {
		if r < 0x20 || r == 0x7f {
			return true
		}
	}
	return false
}
