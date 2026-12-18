package topic

import (
	"context"
	"encoding/json"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/server/internal/sqlkit"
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
	w := sqlkit.NewWhere().AndEq("d.workspace_id", workspaceID).AndEq("d.topic_id", topicID).AndEqNonEmpty("d.status", status)
	query := `SELECT ` + decisionSelectColumns + decisionSelectJoins + ` ` + w.Clause() +
		` ORDER BY d.decided_at DESC, d.created_at DESC, d.id DESC`
	items, err := sqlkit.QueryAll(ctx, s.pool, query, scanDecision, w.Args()...)
	if err != nil {
		return nil, mapDBErr(err, v1.ErrUnavailable)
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

	return withTxValue(ctx, s.deps, func(tx pgx.Tx) (Decision, error) {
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
			sourceTopicID, sourceMessageID *string
			sourceSequence                 *int64
			sourceInfo                     *sourceMessageInfo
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
		decisionID, err := sqlkit.QueryScalar[string](ctx, tx, `
			INSERT INTO topic_decisions (
				workspace_id, topic_id, title, rationale, status,
				decided_by_kind, decided_by_id, decided_at,
				source_topic_id, source_message_id, source_sequence, source_excerpt,
				references_json, created_by_kind, created_by_id, created_at, updated_at
			) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$16)
			RETURNING id::text`,
			workspaceID, topicID, title, rationale, status,
			decidedByKind, decidedByID, decidedAt,
			sourceTopicID, sourceMessageID, sourceSequence, excerpt,
			refsJSON, createdByKind, createdByID, now)
		if err != nil {
			return Decision{}, v1.NewAPIError(v1.ErrInternal, nil)
		}

		details := map[string]any{"topic_id": topicID, "status": status}
		if sourceMessageID != nil {
			details["source_message_id"] = *sourceMessageID
		}
		s.audit(ctx, tx, workspaceID, actor, "topic.decision.created", "topic_decision", decisionID, details, meta)
		return s.loadDecision(ctx, tx, workspaceID, topicID, decisionID)
	})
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

	return withTxValue(ctx, s.deps, func(tx pgx.Tx) (Decision, error) {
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
		fields, err := s.resolveDecisionUpdate(ctx, tx, workspaceID, topicID, actor, actorUserID, current, in)
		if err != nil {
			return Decision{}, err
		}
		refsJSON, err := json.Marshal(fields.refs)
		if err != nil {
			return Decision{}, v1.NewAPIError(v1.ErrInternal, nil)
		}
		tag, err := tx.Exec(ctx, `
			UPDATE topic_decisions
			SET title = $4, rationale = $5, status = $6,
			    decided_by_kind = $7, decided_by_id = $8, decided_at = $9,
			    source_topic_id = $10, source_message_id = $11, source_sequence = $12,
			    source_excerpt = $13, references_json = $14, updated_at = $15
			WHERE workspace_id = $1 AND topic_id = $2 AND id = $3`,
			workspaceID, topicID, decisionID,
			fields.title, fields.rationale, fields.status,
			fields.decidedByKind, fields.decidedByID, fields.decidedAt,
			fields.sourceTopicID, fields.sourceMessageID, fields.sourceSequence,
			fields.excerpt, refsJSON, s.now().UTC())
		if err != nil {
			return Decision{}, v1.NewAPIError(v1.ErrInternal, nil)
		}
		if tag.RowsAffected() == 0 {
			return Decision{}, v1.NewAPIError(v1.ErrNotFound, nil)
		}
		s.audit(ctx, tx, workspaceID, actor, "topic.decision.updated", "topic_decision", decisionID,
			map[string]any{"topic_id": topicID, "status": fields.status}, meta)
		updated, err := s.loadDecision(ctx, tx, workspaceID, topicID, decisionID)
		if err != nil {
			return Decision{}, err
		}
		items := []Decision{updated}
		if err := s.redactRestrictedSources(ctx, tx, workspaceID, topicID, actor, actorUserID, items); err != nil {
			return Decision{}, err
		}
		return items[0], nil
	})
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
	return s.withTx(ctx, func(tx pgx.Tx) error {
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
		return nil
	})
}
