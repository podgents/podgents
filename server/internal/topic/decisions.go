package topic

import (
	"context"
	"encoding/json"
	"errors"
	"net/url"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	v1 "github.com/podgents/podgents/contracts/go/v1"
)

const (
	// DecisionStatusActive marks a decision currently in effect.
	DecisionStatusActive = "active"
	// DecisionStatusSuperseded marks a decision replaced by a newer one.
	DecisionStatusSuperseded = "superseded"
	// DecisionStatusReverted marks a decision that was rolled back.
	DecisionStatusReverted = "reverted"

	// DecisionSourceKindMessage marks provenance pointing to a regular topic message.
	DecisionSourceKindMessage = "message"
	// DecisionSourceKindConclusion marks provenance pointing to a subtopic conclusion posted into the topic.
	DecisionSourceKindConclusion = "conclusion"

	maxDecisionTitle          = 200
	maxDecisionRationale      = 4000
	maxDecisionExcerpt        = 500
	autoDecisionExcerpt       = 240
	maxDecisionReferences     = 10
	maxDecisionReferenceURL   = 2000
	maxDecisionReferenceTitle = 200
)

var (
	decisionStatusValues = map[string]bool{
		DecisionStatusActive:     true,
		DecisionStatusSuperseded: true,
		DecisionStatusReverted:   true,
	}
	decisionReferenceKinds = map[string]bool{
		"pull_request": true,
		"issue":        true,
		"commit":       true,
		"link":         true,
	}
	decisionPRPathPattern     = regexp.MustCompile(`(?i)/(?:pull|pulls|merge_requests|pull-requests)/\d+`)
	decisionIssuePathPattern  = regexp.MustCompile(`(?i)/issues/\d+`)
	decisionCommitPathPattern = regexp.MustCompile(`(?i)/commits?/[0-9a-f]{7,40}`)
)

// DecisionActor identifies the user or agent who made or recorded a decision.
type DecisionActor struct {
	Kind   string `json:"kind"`
	ID     string `json:"id"`
	Name   string `json:"name,omitempty"`
	Avatar string `json:"avatar,omitempty"`
}

// DecisionReference links a decision to a pull request, issue, commit, or external resource.
type DecisionReference struct {
	URL   string `json:"url"`
	Title string `json:"title,omitempty"`
	Kind  string `json:"kind,omitempty"`
}

// Decision is one recorded entry in a topic's decision ledger, optionally bound to its source message.
type Decision struct {
	ID                string              `json:"id"`
	WorkspaceID       string              `json:"workspace_id"`
	TopicID           string              `json:"topic_id"`
	Title             string              `json:"title"`
	Rationale         string              `json:"rationale,omitempty"`
	Status            string              `json:"status"`
	DecidedBy         DecisionActor       `json:"decided_by"`
	DecidedAt         time.Time           `json:"decided_at"`
	SourceTopicID     string              `json:"source_topic_id,omitempty"`
	SourceTopicTitle  string              `json:"source_topic_title,omitempty"`
	SourceMessageID   string              `json:"source_message_id,omitempty"`
	SourceSequence    *int64              `json:"source_sequence,omitempty"`
	SourceKind        string              `json:"source_kind,omitempty"`
	SourceExcerpt     string              `json:"source_excerpt,omitempty"`
	SourceRestricted  bool                `json:"source_restricted,omitempty"`
	References        []DecisionReference `json:"references"`
	CreatedBy         DecisionActor       `json:"created_by"`
	CreatedAt         time.Time           `json:"created_at"`
	UpdatedAt         time.Time           `json:"updated_at"`
	sourceUnavailable bool
}

// ListDecisionsOptions filters topic decision queries.
type ListDecisionsOptions struct {
	Status string
}

// CreateDecisionInput records a new decision entry in a topic.
type CreateDecisionInput struct {
	Title           string              `json:"title"`
	Rationale       string              `json:"rationale,omitempty"`
	Status          string              `json:"status,omitempty"`
	DecidedBy       *ParticipantInput   `json:"decided_by,omitempty"`
	DecidedAt       *time.Time          `json:"decided_at,omitempty"`
	SourceMessageID string              `json:"source_message_id,omitempty"`
	SourceExcerpt   string              `json:"source_excerpt,omitempty"`
	References      []DecisionReference `json:"references,omitempty"`
}

// UpdateDecisionInput updates fields of an existing decision entry.
type UpdateDecisionInput struct {
	Title           *string              `json:"title,omitempty"`
	Rationale       *string              `json:"rationale,omitempty"`
	Status          *string              `json:"status,omitempty"`
	DecidedBy       *ParticipantInput    `json:"decided_by,omitempty"`
	DecidedAt       *time.Time           `json:"decided_at,omitempty"`
	SourceMessageID *string              `json:"source_message_id,omitempty"`
	SourceExcerpt   *string              `json:"source_excerpt,omitempty"`
	References      *[]DecisionReference `json:"references,omitempty"`
}

type sourceMessageInfo struct {
	TopicID    string
	MessageID  string
	Sequence   int64
	AuthorKind string
	AuthorID   string
	CausedBy   string
	Body       string
	MetaType   string
	CreatedAt  time.Time
}

const decisionSelectColumns = `
	d.id::text, d.workspace_id::text, d.topic_id::text,
	d.title, d.rationale, d.status,
	d.decided_by_kind, d.decided_by_id::text,
	coalesce(du.display_name, da.name, ''),
	coalesce(du.avatar, da.avatar, ''),
	d.decided_at,
	coalesce(d.source_topic_id::text, ''),
	coalesce(st.title, ''),
	coalesce(d.source_message_id::text, ''),
	d.source_sequence,
	coalesce(sm.meta->>'type', ''),
	((d.source_message_id IS NOT NULL OR d.source_sequence IS NOT NULL)
	  AND (sm.id IS NULL OR sm.withdrawn_at IS NOT NULL)),
	d.source_excerpt,
	d.references_json,
	d.created_by_kind, d.created_by_id::text,
	coalesce(cu.display_name, ca.name, ''),
	coalesce(cu.avatar, ca.avatar, ''),
	d.created_at, d.updated_at`

const decisionSelectJoins = `
	FROM topic_decisions d
	LEFT JOIN users du ON d.decided_by_kind = 'user' AND du.id = d.decided_by_id
	LEFT JOIN agents da ON d.decided_by_kind = 'agent' AND da.id = d.decided_by_id
	LEFT JOIN users cu ON d.created_by_kind = 'user' AND cu.id = d.created_by_id
	LEFT JOIN agents ca ON d.created_by_kind = 'agent' AND ca.id = d.created_by_id
	LEFT JOIN topics st ON st.id = d.source_topic_id AND st.workspace_id = d.workspace_id AND st.deleted_at IS NULL
	LEFT JOIN topic_messages sm ON sm.id = d.source_message_id AND sm.workspace_id = d.workspace_id`

// ListDecisions returns all recorded decisions for a topic, newest first.
// Provenance pointing to a private subtopic that the caller cannot view is redacted.
func (s *Service) ListDecisions(ctx context.Context, workspaceID, topicID string, actor Actor, opts ListDecisionsOptions) ([]Decision, error) {
	actorUserID, err := decisionViewerUserID(actor)
	if err != nil {
		return nil, err
	}
	status := strings.TrimSpace(opts.Status)
	if status != "" && !decisionStatusValues[status] {
		return nil, invalid("status", "invalid_status")
	}
	topic, err := s.loadTopic(ctx, s.pool, workspaceID, topicID, false)
	if err != nil {
		return nil, err
	}
	if err := s.authorizeActorVisible(ctx, s.pool, topic, actor, actorUserID); err != nil {
		return nil, err
	}

	query := `SELECT ` + decisionSelectColumns + decisionSelectJoins + `
		WHERE d.workspace_id = $1 AND d.topic_id = $2`
	args := []any{workspaceID, topicID}
	if status != "" {
		query += ` AND d.status = $3`
		args = append(args, status)
	}
	query += ` ORDER BY d.decided_at DESC, d.created_at DESC, d.id DESC`

	rows, err := s.pool.Query(ctx, query, args...)
	if err != nil {
		return nil, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	defer rows.Close()

	items := make([]Decision, 0)
	for rows.Next() {
		item, err := scanDecision(rows)
		if err != nil {
			return nil, err
		}
		items = append(items, item)
	}
	if err := rows.Err(); err != nil {
		return nil, v1.NewAPIError(v1.ErrInternal, nil)
	}
	if err := s.redactRestrictedSources(ctx, s.pool, workspaceID, topicID, actor, actorUserID, items); err != nil {
		return nil, err
	}
	return items, nil
}

// GetDecision returns a single decision entry in a topic.
func (s *Service) GetDecision(ctx context.Context, workspaceID, topicID, decisionID string, actor Actor) (Decision, error) {
	actorUserID, err := decisionViewerUserID(actor)
	if err != nil {
		return Decision{}, err
	}
	if _, err := uuid.Parse(decisionID); err != nil {
		return Decision{}, v1.NewAPIError(v1.ErrNotFound, nil)
	}
	topic, err := s.loadTopic(ctx, s.pool, workspaceID, topicID, false)
	if err != nil {
		return Decision{}, err
	}
	if err := s.authorizeActorVisible(ctx, s.pool, topic, actor, actorUserID); err != nil {
		return Decision{}, err
	}
	item, err := s.loadDecision(ctx, s.pool, workspaceID, topicID, decisionID)
	if err != nil {
		return Decision{}, err
	}
	items := []Decision{item}
	if err := s.redactRestrictedSources(ctx, s.pool, workspaceID, topicID, actor, actorUserID, items); err != nil {
		return Decision{}, err
	}
	return items[0], nil
}

// CreateDecision records a new structured decision in a topic with optional message provenance and links.
func (s *Service) CreateDecision(ctx context.Context, workspaceID, topicID string, actor Actor, in CreateDecisionInput, meta RequestMeta) (Decision, error) {
	actorUserID, err := s.authorizeActor(ctx, s.pool, workspaceID, actor, v1.PermTopicMessage)
	if err != nil {
		return Decision{}, err
	}
	title, err := validateDecisionTitle(in.Title)
	if err != nil {
		return Decision{}, err
	}
	rationale, err := validateDecisionRationale(in.Rationale)
	if err != nil {
		return Decision{}, err
	}
	status := strings.TrimSpace(in.Status)
	if status == "" {
		status = DecisionStatusActive
	}
	if !decisionStatusValues[status] {
		return Decision{}, invalid("status", "invalid_status")
	}
	excerpt, err := validateDecisionExcerpt(in.SourceExcerpt)
	if err != nil {
		return Decision{}, err
	}
	refs, err := normalizeDecisionReferences(in.References)
	if err != nil {
		return Decision{}, err
	}

	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return Decision{}, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	topic, err := s.loadTopic(ctx, tx, workspaceID, topicID, false)
	if err != nil {
		return Decision{}, err
	}
	if err := s.authorizeActorVisible(ctx, tx, topic, actor, actorUserID); err != nil {
		return Decision{}, err
	}
	if err := s.requireAgentParticipant(ctx, tx, topic, actor); err != nil {
		return Decision{}, err
	}

	var (
		sourceTopicID   *string
		sourceMessageID *string
		sourceSequence  *int64
		sourceInfo      *sourceMessageInfo
	)
	if trimmedSourceID := strings.TrimSpace(in.SourceMessageID); trimmedSourceID != "" {
		resolved, err := s.resolveDecisionSource(ctx, tx, workspaceID, topicID, trimmedSourceID, actor, actorUserID)
		if err != nil {
			return Decision{}, err
		}
		sourceInfo = &resolved
		sourceTopicID = &resolved.TopicID
		sourceMessageID = &resolved.MessageID
		seq := resolved.Sequence
		sourceSequence = &seq
		if excerpt == "" {
			excerpt = deriveDecisionExcerpt(resolved.Body)
		}
	}

	createdByKind, createdByID := participantIsAgent(actor, actorUserID)
	decidedByKind, decidedByID := createdByKind, createdByID
	if in.DecidedBy != nil {
		decidedByKind, decidedByID, err = s.validateDecisionActor(ctx, tx, workspaceID, *in.DecidedBy)
		if err != nil {
			return Decision{}, err
		}
	} else if sourceInfo != nil {
		if k, id, ok := defaultDeciderFromSource(*sourceInfo); ok {
			decidedByKind, decidedByID = k, id
		}
	}

	now := s.now().UTC()
	decidedAt := now
	if in.DecidedAt != nil {
		decidedAt = in.DecidedAt.UTC()
	} else if sourceInfo != nil {
		decidedAt = sourceInfo.CreatedAt.UTC()
	}

	refsJSON, err := json.Marshal(refs)
	if err != nil {
		return Decision{}, v1.NewAPIError(v1.ErrInternal, nil)
	}

	var decisionID string
	err = tx.QueryRow(ctx, `
		INSERT INTO topic_decisions (
			workspace_id, topic_id, title, rationale, status,
			decided_by_kind, decided_by_id, decided_at,
			source_topic_id, source_message_id, source_sequence, source_excerpt,
			references_json, created_by_kind, created_by_id, created_at, updated_at
		) VALUES (
			$1, $2, $3, $4, $5,
			$6, $7, $8,
			$9, $10, $11, $12,
			$13, $14, $15, $16, $16
		)
		RETURNING id::text`,
		workspaceID, topicID, title, rationale, status,
		decidedByKind, decidedByID, decidedAt,
		sourceTopicID, sourceMessageID, sourceSequence, excerpt,
		refsJSON, createdByKind, createdByID, now,
	).Scan(&decisionID)
	if err != nil {
		return Decision{}, v1.NewAPIError(v1.ErrInternal, nil)
	}

	details := map[string]any{"topic_id": topicID, "status": status}
	if sourceMessageID != nil {
		details["source_message_id"] = *sourceMessageID
	}
	s.audit(ctx, tx, workspaceID, actor, "topic.decision.created", "topic_decision", decisionID, details, meta)

	item, err := s.loadDecision(ctx, tx, workspaceID, topicID, decisionID)
	if err != nil {
		return Decision{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return Decision{}, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	return item, nil
}

// UpdateDecision updates an existing decision entry in a topic.
func (s *Service) UpdateDecision(ctx context.Context, workspaceID, topicID, decisionID string, actor Actor, in UpdateDecisionInput, meta RequestMeta) (Decision, error) {
	actorUserID, err := s.authorizeActor(ctx, s.pool, workspaceID, actor, v1.PermTopicMessage)
	if err != nil {
		return Decision{}, err
	}
	if _, err := uuid.Parse(decisionID); err != nil {
		return Decision{}, v1.NewAPIError(v1.ErrNotFound, nil)
	}

	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return Decision{}, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	topic, err := s.loadTopic(ctx, tx, workspaceID, topicID, false)
	if err != nil {
		return Decision{}, err
	}
	if err := s.authorizeActorVisible(ctx, tx, topic, actor, actorUserID); err != nil {
		return Decision{}, err
	}
	if err := s.requireAgentParticipant(ctx, tx, topic, actor); err != nil {
		return Decision{}, err
	}

	current, err := s.loadDecision(ctx, tx, workspaceID, topicID, decisionID)
	if err != nil {
		return Decision{}, err
	}

	title := current.Title
	if in.Title != nil {
		title, err = validateDecisionTitle(*in.Title)
		if err != nil {
			return Decision{}, err
		}
	}
	rationale := current.Rationale
	if in.Rationale != nil {
		rationale, err = validateDecisionRationale(*in.Rationale)
		if err != nil {
			return Decision{}, err
		}
	}
	status := current.Status
	if in.Status != nil {
		status = strings.TrimSpace(*in.Status)
		if !decisionStatusValues[status] {
			return Decision{}, invalid("status", "invalid_status")
		}
	}
	decidedByKind := current.DecidedBy.Kind
	decidedByID := current.DecidedBy.ID
	if in.DecidedBy != nil {
		decidedByKind, decidedByID, err = s.validateDecisionActor(ctx, tx, workspaceID, *in.DecidedBy)
		if err != nil {
			return Decision{}, err
		}
	}
	decidedAt := current.DecidedAt
	if in.DecidedAt != nil {
		decidedAt = in.DecidedAt.UTC()
	}

	var (
		sourceTopicID   *string
		sourceMessageID *string
		sourceSequence  *int64
	)
	if current.SourceTopicID != "" {
		v := current.SourceTopicID
		sourceTopicID = &v
	}
	if current.SourceMessageID != "" {
		v := current.SourceMessageID
		sourceMessageID = &v
	}
	if current.SourceSequence != nil {
		v := *current.SourceSequence
		sourceSequence = &v
	}
	excerpt := current.SourceExcerpt
	if in.SourceMessageID != nil {
		trimmed := strings.TrimSpace(*in.SourceMessageID)
		if trimmed == "" {
			sourceTopicID = nil
			sourceMessageID = nil
			sourceSequence = nil
			excerpt = ""
		} else {
			resolved, err := s.resolveDecisionSource(ctx, tx, workspaceID, topicID, trimmed, actor, actorUserID)
			if err != nil {
				return Decision{}, err
			}
			rebinding := trimmed != current.SourceMessageID
			sourceTopicID = &resolved.TopicID
			sourceMessageID = &resolved.MessageID
			seq := resolved.Sequence
			sourceSequence = &seq
			if in.SourceExcerpt != nil {
				excerpt, err = validateDecisionExcerpt(*in.SourceExcerpt)
				if err != nil {
					return Decision{}, err
				}
				if rebinding && excerpt == "" {
					excerpt = deriveDecisionExcerpt(resolved.Body)
				}
			} else if rebinding {
				// Discard any previous excerpt when rebinding to prevent cross-visibility text carryover.
				excerpt = deriveDecisionExcerpt(resolved.Body)
			}
		}
	} else if in.SourceExcerpt != nil {
		if sourceMessageID == nil {
			excerpt = ""
		} else {
			excerpt, err = validateDecisionExcerpt(*in.SourceExcerpt)
			if err != nil {
				return Decision{}, err
			}
		}
	}

	refs := current.References
	if in.References != nil {
		refs, err = normalizeDecisionReferences(*in.References)
		if err != nil {
			return Decision{}, err
		}
	}
	refsJSON, err := json.Marshal(refs)
	if err != nil {
		return Decision{}, v1.NewAPIError(v1.ErrInternal, nil)
	}

	now := s.now().UTC()
	tag, err := tx.Exec(ctx, `
		UPDATE topic_decisions
		SET title = $4,
		    rationale = $5,
		    status = $6,
		    decided_by_kind = $7,
		    decided_by_id = $8,
		    decided_at = $9,
		    source_topic_id = $10,
		    source_message_id = $11,
		    source_sequence = $12,
		    source_excerpt = $13,
		    references_json = $14,
		    updated_at = $15
		WHERE workspace_id = $1 AND topic_id = $2 AND id = $3`,
		workspaceID, topicID, decisionID,
		title, rationale, status,
		decidedByKind, decidedByID, decidedAt,
		sourceTopicID, sourceMessageID, sourceSequence, excerpt,
		refsJSON, now,
	)
	if err != nil {
		return Decision{}, v1.NewAPIError(v1.ErrInternal, nil)
	}
	if tag.RowsAffected() == 0 {
		return Decision{}, v1.NewAPIError(v1.ErrNotFound, nil)
	}

	s.audit(ctx, tx, workspaceID, actor, "topic.decision.updated", "topic_decision", decisionID,
		map[string]any{"topic_id": topicID, "status": status}, meta)

	updated, err := s.loadDecision(ctx, tx, workspaceID, topicID, decisionID)
	if err != nil {
		return Decision{}, err
	}
	items := []Decision{updated}
	if err := s.redactRestrictedSources(ctx, tx, workspaceID, topicID, actor, actorUserID, items); err != nil {
		return Decision{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return Decision{}, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	return items[0], nil
}

// DeleteDecision deletes a recorded decision from a topic.
func (s *Service) DeleteDecision(ctx context.Context, workspaceID, topicID, decisionID string, actor Actor, meta RequestMeta) error {
	actorUserID, err := s.authorizeActor(ctx, s.pool, workspaceID, actor, v1.PermTopicMessage)
	if err != nil {
		return err
	}
	if _, err := uuid.Parse(decisionID); err != nil {
		return v1.NewAPIError(v1.ErrNotFound, nil)
	}

	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	topic, err := s.loadTopic(ctx, tx, workspaceID, topicID, false)
	if err != nil {
		return err
	}
	if err := s.authorizeActorVisible(ctx, tx, topic, actor, actorUserID); err != nil {
		return err
	}
	if err := s.requireAgentParticipant(ctx, tx, topic, actor); err != nil {
		return err
	}

	tag, err := tx.Exec(ctx, `
		DELETE FROM topic_decisions
		WHERE workspace_id = $1 AND topic_id = $2 AND id = $3`,
		workspaceID, topicID, decisionID)
	if err != nil {
		return v1.NewAPIError(v1.ErrInternal, nil)
	}
	if tag.RowsAffected() == 0 {
		return v1.NewAPIError(v1.ErrNotFound, nil)
	}

	s.audit(ctx, tx, workspaceID, actor, "topic.decision.deleted", "topic_decision", decisionID,
		map[string]any{"topic_id": topicID}, meta)

	if err := tx.Commit(ctx); err != nil {
		return v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	return nil
}

func (s *Service) loadDecision(ctx context.Context, q rowQuerier, workspaceID, topicID, decisionID string) (Decision, error) {
	item, err := scanDecision(q.QueryRow(ctx, `SELECT `+decisionSelectColumns+decisionSelectJoins+`
		WHERE d.workspace_id = $1 AND d.topic_id = $2 AND d.id = $3`,
		workspaceID, topicID, decisionID))
	if errors.Is(err, pgx.ErrNoRows) {
		return Decision{}, v1.NewAPIError(v1.ErrNotFound, nil)
	}
	if err != nil {
		return Decision{}, err
	}
	return item, nil
}

func scanDecision(row pgx.Row) (Decision, error) {
	var (
		item       Decision
		sourceType string
		refsRaw    []byte
	)
	err := row.Scan(
		&item.ID, &item.WorkspaceID, &item.TopicID,
		&item.Title, &item.Rationale, &item.Status,
		&item.DecidedBy.Kind, &item.DecidedBy.ID, &item.DecidedBy.Name, &item.DecidedBy.Avatar,
		&item.DecidedAt,
		&item.SourceTopicID, &item.SourceTopicTitle, &item.SourceMessageID, &item.SourceSequence, &sourceType, &item.sourceUnavailable, &item.SourceExcerpt,
		&refsRaw,
		&item.CreatedBy.Kind, &item.CreatedBy.ID, &item.CreatedBy.Name, &item.CreatedBy.Avatar,
		&item.CreatedAt, &item.UpdatedAt,
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return Decision{}, err
		}
		return Decision{}, v1.NewAPIError(v1.ErrInternal, nil)
	}
	item.DecidedAt = item.DecidedAt.UTC()
	item.CreatedAt = item.CreatedAt.UTC()
	item.UpdatedAt = item.UpdatedAt.UTC()
	if item.SourceMessageID != "" || item.SourceSequence != nil {
		if sourceType == "conclusion" {
			item.SourceKind = DecisionSourceKindConclusion
		} else {
			item.SourceKind = DecisionSourceKindMessage
		}
	}
	if item.SourceTopicID == item.TopicID {
		// Same topic: omit redundant source topic title so only cross-topic provenance names its subtopic.
		item.SourceTopicTitle = ""
	}
	item.References = []DecisionReference{}
	if len(refsRaw) > 0 {
		if err := json.Unmarshal(refsRaw, &item.References); err != nil {
			return Decision{}, v1.NewAPIError(v1.ErrInternal, nil)
		}
		if item.References == nil {
			item.References = []DecisionReference{}
		}
	}
	return item, nil
}

// resolveDecisionSource verifies that a referenced message exists, belongs to this topic or one of
// its direct subtopics, is visible to the actor, and has not been withdrawn.
func (s *Service) resolveDecisionSource(ctx context.Context, q rowQuerier, workspaceID, topicID, messageID string, actor Actor, actorUserID string) (sourceMessageInfo, error) {
	if _, err := uuid.Parse(messageID); err != nil {
		return sourceMessageInfo{}, invalid("source_message_id", "source_message_not_found")
	}
	var (
		info        sourceMessageInfo
		withdrawnAt *time.Time
	)
	err := q.QueryRow(ctx, `
		SELECT m.topic_id::text, m.id::text, m.sequence, m.author_kind, m.author_id,
		       coalesce(m.caused_by::text, ''), m.body, coalesce(m.meta->>'type', ''),
		       m.withdrawn_at, m.created_at
		FROM topic_messages m
		JOIN topics t ON t.id = m.topic_id AND t.workspace_id = m.workspace_id AND t.deleted_at IS NULL
		WHERE m.workspace_id = $1 AND m.id = $2`,
		workspaceID, messageID,
	).Scan(
		&info.TopicID, &info.MessageID, &info.Sequence, &info.AuthorKind, &info.AuthorID,
		&info.CausedBy, &info.Body, &info.MetaType,
		&withdrawnAt, &info.CreatedAt,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return sourceMessageInfo{}, invalid("source_message_id", "source_message_not_found")
	}
	if err != nil {
		return sourceMessageInfo{}, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	sourceTopic, err := s.loadTopic(ctx, q, workspaceID, info.TopicID, false)
	if err != nil {
		return sourceMessageInfo{}, invalid("source_message_id", "source_message_not_found")
	}
	if sourceTopic.ID != topicID && sourceTopic.ParentTopicID != topicID {
		return sourceMessageInfo{}, invalid("source_message_id", "source_message_not_found")
	}
	if err := s.authorizeActorVisible(ctx, q, sourceTopic, actor, actorUserID); err != nil {
		return sourceMessageInfo{}, invalid("source_message_id", "source_message_not_found")
	}
	if withdrawnAt != nil {
		return sourceMessageInfo{}, invalid("source_message_id", "message_withdrawn")
	}
	info.CreatedAt = info.CreatedAt.UTC()
	return info, nil
}

// redactRestrictedSources hides provenance details when the source message was withdrawn or deleted,
// or when a decision cites a subtopic the viewer cannot access.
func (s *Service) redactRestrictedSources(ctx context.Context, q rowQuerier, workspaceID, topicID string, actor Actor, actorUserID string, items []Decision) error {
	visibleCache := map[string]bool{topicID: true}
	for i := range items {
		if items[i].sourceUnavailable {
			items[i].SourceTopicID = ""
			items[i].SourceTopicTitle = ""
			items[i].SourceMessageID = ""
			items[i].SourceSequence = nil
			items[i].SourceKind = ""
			items[i].SourceExcerpt = ""
			items[i].SourceRestricted = false
			continue
		}
		srcTopicID := items[i].SourceTopicID
		if srcTopicID == "" || srcTopicID == topicID {
			continue
		}
		visible, cached := visibleCache[srcTopicID]
		if !cached {
			sub, err := s.loadTopic(ctx, q, workspaceID, srcTopicID, false)
			if err != nil {
				var apiErr v1.APIError
				if errors.As(err, &apiErr) && apiErr.Code == v1.ErrNotFound {
					visible = false
				} else {
					return err
				}
			} else if err := s.authorizeActorVisible(ctx, q, sub, actor, actorUserID); err != nil {
				var apiErr v1.APIError
				if errors.As(err, &apiErr) && (apiErr.Code == v1.ErrNotFound || apiErr.Code == v1.ErrForbidden) {
					visible = false
				} else {
					return err
				}
			} else {
				visible = true
			}
			visibleCache[srcTopicID] = visible
		}
		if !visible {
			items[i].SourceTopicID = ""
			items[i].SourceTopicTitle = ""
			items[i].SourceMessageID = ""
			items[i].SourceSequence = nil
			items[i].SourceKind = ""
			items[i].SourceExcerpt = ""
			items[i].SourceRestricted = true
		}
	}
	return nil
}

func decisionViewerUserID(actor Actor) (string, error) {
	if actor.Kind == "agent" {
		if actor.ID == "" || actor.UserID == "" {
			return "", invalid("actor", "missing_original_user")
		}
		return actor.UserID, nil
	}
	if actor.Kind == "user" && actor.ID != "" {
		return actor.ID, nil
	}
	return "", invalid("actor", "missing_actor")
}

func (s *Service) validateDecisionActor(ctx context.Context, q rowQuerier, workspaceID string, in ParticipantInput) (string, string, error) {
	kind := strings.TrimSpace(in.Kind)
	id := strings.TrimSpace(in.ID)
	if !participantKinds[kind] {
		return "", "", invalid("decided_by", "invalid_actor_kind")
	}
	if _, err := uuid.Parse(id); err != nil {
		return "", "", invalid("decided_by", "invalid_actor_id")
	}
	switch kind {
	case "user":
		role, err := memberRole(ctx, q, workspaceID, id)
		if err != nil {
			return "", "", err
		}
		if role == "" {
			return "", "", invalid("decided_by", "member_not_found")
		}
	case "agent":
		brief, err := loadAgentBrief(ctx, q, workspaceID, id)
		if err != nil {
			return "", "", invalid("decided_by", "agent_not_found")
		}
		if brief.Deleted {
			return "", "", invalid("decided_by", "agent_not_found")
		}
	}
	return kind, id, nil
}

func defaultDeciderFromSource(info sourceMessageInfo) (string, string, bool) {
	if (info.AuthorKind == "user" || info.AuthorKind == "agent") && info.AuthorID != "" {
		if _, err := uuid.Parse(info.AuthorID); err == nil {
			return info.AuthorKind, info.AuthorID, true
		}
	}
	if info.CausedBy != "" {
		if _, err := uuid.Parse(info.CausedBy); err == nil {
			return "user", info.CausedBy, true
		}
	}
	return "", "", false
}

func validateDecisionTitle(raw string) (string, error) {
	title := strings.TrimSpace(raw)
	if title == "" {
		return "", invalid("title", "title_required")
	}
	if hasControlChars(title) {
		return "", invalid("title", "invalid_control_chars")
	}
	if utf8.RuneCountInString(title) > maxDecisionTitle {
		return "", invalid("title", "title_too_long")
	}
	return title, nil
}

func validateDecisionRationale(raw string) (string, error) {
	rationale := strings.TrimSpace(raw)
	if utf8.RuneCountInString(rationale) > maxDecisionRationale {
		return "", invalid("rationale", "rationale_too_long")
	}
	return rationale, nil
}

func validateDecisionExcerpt(raw string) (string, error) {
	excerpt := strings.TrimSpace(raw)
	if utf8.RuneCountInString(excerpt) > maxDecisionExcerpt {
		return "", invalid("source_excerpt", "excerpt_too_long")
	}
	return excerpt, nil
}

func normalizeDecisionReferences(in []DecisionReference) ([]DecisionReference, error) {
	if len(in) == 0 {
		return []DecisionReference{}, nil
	}
	if len(in) > maxDecisionReferences {
		return nil, invalid("references", "too_many_references")
	}
	out := make([]DecisionReference, 0, len(in))
	seen := make(map[string]struct{}, len(in))
	for _, ref := range in {
		rawURL := strings.TrimSpace(ref.URL)
		if rawURL == "" {
			return nil, invalid("references", "reference_url_required")
		}
		if len(rawURL) > maxDecisionReferenceURL || hasControlChars(rawURL) {
			return nil, invalid("references", "invalid_reference_url")
		}
		parsed, err := url.Parse(rawURL)
		if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Host == "" {
			return nil, invalid("references", "invalid_reference_url")
		}
		if _, dup := seen[rawURL]; dup {
			continue
		}
		seen[rawURL] = struct{}{}

		title := strings.TrimSpace(ref.Title)
		if hasControlChars(title) || utf8.RuneCountInString(title) > maxDecisionReferenceTitle {
			return nil, invalid("references", "invalid_reference_title")
		}
		kind := strings.TrimSpace(ref.Kind)
		if kind == "" {
			kind = classifyDecisionReferenceKind(parsed.Path)
		} else if !decisionReferenceKinds[kind] {
			return nil, invalid("references", "invalid_reference_kind")
		}
		out = append(out, DecisionReference{
			URL:   rawURL,
			Title: title,
			Kind:  kind,
		})
	}
	return out, nil
}

func classifyDecisionReferenceKind(path string) string {
	switch {
	case decisionPRPathPattern.MatchString(path):
		return "pull_request"
	case decisionIssuePathPattern.MatchString(path):
		return "issue"
	case decisionCommitPathPattern.MatchString(path):
		return "commit"
	default:
		return "link"
	}
}

func deriveDecisionExcerpt(body string) string {
	collapsed := strings.Join(strings.Fields(body), " ")
	if collapsed == "" {
		return ""
	}
	runes := []rune(collapsed)
	if len(runes) <= autoDecisionExcerpt {
		return collapsed
	}
	return strings.TrimSpace(string(runes[:autoDecisionExcerpt-1])) + "…"
}
