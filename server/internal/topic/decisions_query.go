package topic

import (
	"context"
	"encoding/json"
	"strings"
	"time"

	"github.com/google/uuid"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/server/internal/sqlkit"
)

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

type decisionUpdateFields struct {
	title, rationale, status   string
	decidedByKind, decidedByID string
	decidedAt                  time.Time
	sourceTopicID              *string
	sourceMessageID            *string
	sourceSequence             *int64
	excerpt                    string
	refs                       []DecisionReference
}

func (s *Service) resolveDecisionUpdate(ctx context.Context, q sqlkit.Querier, workspaceID, topicID string,
	actor Actor, actorUserID string, current Decision, in UpdateDecisionInput) (decisionUpdateFields, error) {
	f := decisionUpdateFields{
		title:         current.Title,
		rationale:     current.Rationale,
		status:        current.Status,
		decidedByKind: current.DecidedBy.Kind,
		decidedByID:   current.DecidedBy.ID,
		decidedAt:     current.DecidedAt,
		excerpt:       current.SourceExcerpt,
		refs:          current.References,
	}
	var err error
	if in.Title != nil {
		if f.title, err = validateDecisionTitle(*in.Title); err != nil {
			return f, err
		}
	}
	if in.Rationale != nil {
		if f.rationale, err = validateDecisionRationale(*in.Rationale); err != nil {
			return f, err
		}
	}
	if in.Status != nil {
		f.status = strings.TrimSpace(*in.Status)
		if !decisionStatusValues[f.status] {
			return f, invalid("status", "invalid_status")
		}
	}
	if in.DecidedBy != nil {
		if f.decidedByKind, f.decidedByID, err = s.validateDecisionActor(ctx, q, workspaceID, *in.DecidedBy); err != nil {
			return f, err
		}
	}
	if in.DecidedAt != nil {
		f.decidedAt = in.DecidedAt.UTC()
	}
	if current.SourceTopicID != "" {
		v := current.SourceTopicID
		f.sourceTopicID = &v
	}
	if current.SourceMessageID != "" {
		v := current.SourceMessageID
		f.sourceMessageID = &v
	}
	if current.SourceSequence != nil {
		v := *current.SourceSequence
		f.sourceSequence = &v
	}
	if in.SourceMessageID != nil {
		trimmed := strings.TrimSpace(*in.SourceMessageID)
		if trimmed == "" {
			f.sourceTopicID, f.sourceMessageID, f.sourceSequence, f.excerpt = nil, nil, nil, ""
		} else {
			resolved, err := s.resolveDecisionSource(ctx, q, workspaceID, topicID, trimmed, actor, actorUserID)
			if err != nil {
				return f, err
			}
			f.sourceTopicID = &resolved.TopicID
			f.sourceMessageID = &resolved.MessageID
			seq := resolved.Sequence
			f.sourceSequence = &seq
			if trimmed != current.SourceMessageID {
				// Always derive excerpt from the newly bound message so stale or cross-visibility text cannot carry over.
				f.excerpt = deriveDecisionExcerpt(resolved.Body)
			} else if in.SourceExcerpt != nil {
				if f.excerpt, err = validateDecisionExcerpt(*in.SourceExcerpt); err != nil {
					return f, err
				}
				if f.excerpt == "" {
					f.excerpt = deriveDecisionExcerpt(resolved.Body)
				}
			}
		}
	}
	if in.References != nil {
		if f.refs, err = normalizeDecisionReferences(*in.References); err != nil {
			return f, err
		}
	}
	return f, nil
}

func (s *Service) loadDecision(ctx context.Context, q sqlkit.Querier, workspaceID, topicID, decisionID string) (Decision, error) {
	item, err := sqlkit.QueryOneOrNotFound(ctx, q, v1.NewAPIError(v1.ErrNotFound, nil),
		`SELECT `+decisionSelectColumns+decisionSelectJoins+` WHERE d.workspace_id = $1 AND d.topic_id = $2 AND d.id = $3`,
		scanDecision, workspaceID, topicID, decisionID)
	if err != nil {
		return Decision{}, mapDBErr(err, v1.ErrInternal)
	}
	return item, nil
}

func (s *Service) visibleDecision(ctx context.Context, q sqlkit.Querier, workspaceID, topicID, decisionID string, actor Actor, actorUserID string) (Decision, error) {
	item, err := s.loadDecision(ctx, q, workspaceID, topicID, decisionID)
	if err != nil {
		return Decision{}, err
	}
	items := []Decision{item}
	if err := s.redactRestrictedSources(ctx, q, workspaceID, topicID, actor, actorUserID, items); err != nil {
		return Decision{}, err
	}
	return items[0], nil
}

func scanDecision(row sqlkit.Scanner) (Decision, error) {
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
		if sqlkit.IsNotFound(err) {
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
func (s *Service) resolveDecisionSource(ctx context.Context, q sqlkit.Querier, workspaceID, topicID, messageID string, actor Actor, actorUserID string) (sourceMessageInfo, error) {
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
	if sqlkit.IsNotFound(err) {
		return sourceMessageInfo{}, invalid("source_message_id", "source_message_not_found")
	}
	if err != nil {
		return sourceMessageInfo{}, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	sourceTopic, err := s.loadTopic(ctx, q, workspaceID, info.TopicID, false)
	if err != nil || (sourceTopic.ID != topicID && sourceTopic.ParentTopicID != topicID) {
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

// redactRestrictedSources clears provenance details for withdrawn/deleted messages and batch-checks
// visibility of any cross-topic subtopic references.
func (s *Service) redactRestrictedSources(ctx context.Context, q sqlkit.Querier, workspaceID, topicID string, actor Actor, actorUserID string, items []Decision) error {
	var otherTopicIDs []string
	for i := range items {
		if items[i].sourceUnavailable {
			clearDecisionSource(&items[i], false)
			continue
		}
		if src := items[i].SourceTopicID; src != "" && src != topicID {
			otherTopicIDs = append(otherTopicIDs, src)
		}
	}
	uniqueOthers := sqlkit.UniqueNonEmpty(otherTopicIDs)
	if len(uniqueOthers) == 0 {
		return nil
	}
	kind, participantID := participantIsAgent(actor, actorUserID)
	visibleIDs, err := sqlkit.QueryScalars[string](ctx, q, `
		SELECT t.id::text FROM topics t
		WHERE t.workspace_id = $1 AND t.id = ANY($2::uuid[]) AND t.deleted_at IS NULL
		  AND (t.visibility = 'public' OR EXISTS (
		      SELECT 1 FROM topic_participants p
		      WHERE p.workspace_id = t.workspace_id AND p.topic_id = t.id
		        AND p.participant_kind = $3 AND p.participant_id = $4 AND p.removed_at IS NULL))`,
		workspaceID, uniqueOthers, kind, participantID)
	if err != nil {
		return v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	visible := make(map[string]bool, len(visibleIDs))
	for _, id := range visibleIDs {
		visible[id] = true
	}
	for i := range items {
		src := items[i].SourceTopicID
		if src != "" && src != topicID && !visible[src] {
			clearDecisionSource(&items[i], true)
		}
	}
	return nil
}

func clearDecisionSource(item *Decision, restricted bool) {
	item.SourceTopicID = ""
	item.SourceTopicTitle = ""
	item.SourceMessageID = ""
	item.SourceSequence = nil
	item.SourceKind = ""
	item.SourceExcerpt = ""
	item.SourceRestricted = restricted
}
