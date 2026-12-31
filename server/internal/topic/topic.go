package topic

import (
	"context"
	"encoding/json"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/server/internal/modelcfg"
	"github.com/podgents/podgents/server/internal/routing"
	"github.com/podgents/podgents/server/internal/sqlkit"
)

const (
	maxTitleRunes   = 200
	maxBodyRunes    = 200000
	maxBackground   = 20000
	maxConclusion   = 20000
	maxParticipants = 200
	maxMentions     = 100
	maxAttachments  = 50
)

type topicRow struct {
	ID                  string
	WorkspaceID         string
	ParentTopicID       string
	Kind                string
	Title               string
	Visibility          string
	Mode                string
	Status              string
	OwnerKind           string
	OwnerID             string
	ProjectID           string
	GroupID             string
	GroupName           string
	GroupPrompt         string
	GroupFirstHandlerID string
	GroupRoutingRules   []routing.Rule
	GroupRoster         []string
	DirectModelAgentID  string
	DirectModelPresetID string
	Background          string
	CreatorKind         string
	CreatorID           string
	StartedAt           *time.Time
	StartedBy           string
	Hidden              bool
	CreatedBy           string
	CreatedAt           time.Time
	UpdatedAt           time.Time
	PinnedAt            *time.Time
	ArchivedAt          *time.Time
	Version             int
	LastMessageSequence int64
}

const topicColumns = `
	t.id::text, t.workspace_id::text, coalesce(t.parent_topic_id::text, ''), t.kind,
	t.title, t.visibility, t.mode, t.status,
	t.owner_kind, t.owner_id::text, coalesce(t.project_id::text, ''),
	coalesce(t.group_id::text, ''), t.group_name, t.group_prompt,
	coalesce(t.group_first_handler_id::text, ''),
	t.group_routing_rules,
	coalesce(t.group_roster::text[], '{}'::text[]),
	t.background, t.creator_kind, t.creator_id::text, t.started_at,
	coalesce(t.started_by::text, ''), t.hidden, t.created_by::text, t.created_at, t.updated_at,
	t.pinned_at, t.archived_at, t.version, t.last_message_sequence,
	coalesce(t.direct_model_agent_id::text, ''), t.direct_model_preset_id`

func scanTopic(row sqlkit.Scanner) (topicRow, error) {
	var item topicRow
	var rulesRaw []byte
	err := row.Scan(
		&item.ID, &item.WorkspaceID, &item.ParentTopicID, &item.Kind, &item.Title, &item.Visibility, &item.Mode,
		&item.Status, &item.OwnerKind, &item.OwnerID, &item.ProjectID, &item.GroupID, &item.GroupName,
		&item.GroupPrompt, &item.GroupFirstHandlerID, &rulesRaw, &item.GroupRoster,
		&item.Background, &item.CreatorKind, &item.CreatorID, &item.StartedAt, &item.StartedBy,
		&item.Hidden, &item.CreatedBy, &item.CreatedAt, &item.UpdatedAt,
		&item.PinnedAt, &item.ArchivedAt, &item.Version,
		&item.LastMessageSequence, &item.DirectModelAgentID, &item.DirectModelPresetID,
	)
	if err != nil {
		return topicRow{}, err
	}
	if err := decodeRoutingRules(rulesRaw, &item); err != nil {
		return topicRow{}, err
	}
	item.CreatedAt = item.CreatedAt.UTC()
	item.UpdatedAt = item.UpdatedAt.UTC()
	return item, nil
}

func scanTopicWithParticipants(row sqlkit.Scanner) (topicRow, []Participant, error) {
	var item topicRow
	var raw, rulesRaw []byte
	err := row.Scan(
		&item.ID, &item.WorkspaceID, &item.ParentTopicID, &item.Kind, &item.Title, &item.Visibility, &item.Mode,
		&item.Status, &item.OwnerKind, &item.OwnerID, &item.ProjectID, &item.GroupID, &item.GroupName,
		&item.GroupPrompt, &item.GroupFirstHandlerID, &rulesRaw, &item.GroupRoster,
		&item.Background, &item.CreatorKind, &item.CreatorID, &item.StartedAt, &item.StartedBy,
		&item.Hidden, &item.CreatedBy, &item.CreatedAt, &item.UpdatedAt,
		&item.PinnedAt, &item.ArchivedAt, &item.Version,
		&item.LastMessageSequence, &item.DirectModelAgentID, &item.DirectModelPresetID, &raw,
	)
	if err != nil {
		return topicRow{}, nil, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	if err := decodeRoutingRules(rulesRaw, &item); err != nil {
		return topicRow{}, nil, err
	}
	item.CreatedAt = item.CreatedAt.UTC()
	item.UpdatedAt = item.UpdatedAt.UTC()
	participants := make([]Participant, 0)
	if len(raw) > 0 {
		if err := json.Unmarshal(raw, &participants); err != nil {
			return topicRow{}, nil, v1.NewAPIError(v1.ErrInternal, nil)
		}
	}
	return item, participants, nil
}

func decodeRoutingRules(raw []byte, item *topicRow) error {
	if len(raw) == 0 {
		item.GroupRoutingRules = []routing.Rule{}
		return nil
	}
	if err := json.Unmarshal(raw, &item.GroupRoutingRules); err != nil {
		return v1.NewAPIError(v1.ErrInternal, nil)
	}
	if item.GroupRoutingRules == nil {
		item.GroupRoutingRules = []routing.Rule{}
	}
	return nil
}

func (s *Service) loadTopic(ctx context.Context, q sqlkit.Querier, workspaceID, topicID string, forUpdate bool) (topicRow, error) {
	if _, err := uuid.Parse(topicID); err != nil {
		return topicRow{}, v1.NewAPIError(v1.ErrNotFound, nil)
	}
	query := `SELECT ` + topicColumns + ` FROM topics t WHERE t.workspace_id = $1 AND t.id = $2 AND t.deleted_at IS NULL`
	if forUpdate {
		query += ` FOR UPDATE OF t`
	}
	item, err := sqlkit.QueryOneOrNotFound(ctx, q, v1.NewAPIError(v1.ErrNotFound, nil), query, scanTopic, workspaceID, topicID)
	if err != nil {
		return topicRow{}, mapDBErr(err, v1.ErrUnavailable)
	}
	return item, nil
}

// CreateWithActor creates a topic and persists its first message, initial round, and trigger work atomically.
func (s *Service) CreateWithActor(ctx context.Context, workspaceID string, actor Actor, in CreateInput, meta RequestMeta) (Topic, error) {
	actorUserID, err := s.authorizeActor(ctx, s.pool, workspaceID, actor, v1.PermTopicCreate)
	if err != nil {
		return Topic{}, err
	}
	if err := normalizeCreateInput(&in); err != nil {
		return Topic{}, err
	}
	if in.Title == "" {
		in.Title = s.generateTopicTitle(ctx, in.FirstMessage.Body)
	}
	if len(in.Fields) > 0 && !hasFieldValues(in.Fields) {
		return Topic{}, invalid("fields", "empty_field_values")
	}

	var resolvedDirectModel *modelcfg.ResolvedDirectModel
	if in.DirectModel != nil {
		if in.GroupID != "" {
			return Topic{}, invalid("direct_model", "conflicts_with_group")
		}
		resolved, err := s.resolveDirectModel(ctx, workspaceID, *in.DirectModel)
		if err != nil {
			return Topic{}, err
		}
		if err := s.directModels.PrepareDirectModel(ctx, workspaceID, resolved); err != nil {
			return Topic{}, err
		}
		resolvedDirectModel = &resolved
	}

	type txOut struct {
		item   topicRow
		result messageResult
	}
	committed, err := withTxValue(ctx, s.deps, func(tx pgx.Tx) (txOut, error) {
		if in.ProjectID != "" {
			if _, err := s.authorizeActor(ctx, tx, workspaceID, actor, v1.PermProjectManage); err != nil {
				return txOut{}, err
			}
			if err := s.requireManageableProject(ctx, tx, workspaceID, in.ProjectID, actorUserID, false); err != nil {
				return txOut{}, err
			}
		}
		var snapshot *GroupSnapshot
		var groupID *string
		if in.GroupID != "" {
			loaded, err := s.loadGroupSnapshot(ctx, tx, workspaceID, actorUserID, in.GroupID)
			if err != nil {
				return txOut{}, err
			}
			snapshot = &loaded
			groupID = &loaded.GroupID
		}
		owner := ParticipantInput{Kind: actor.Kind, ID: actor.ID}
		if in.Owner != nil {
			owner = *in.Owner
		}
		participants := append([]ParticipantInput{}, in.Participants...)
		if snapshot != nil {
			for _, agentID := range snapshot.Roster {
				participants = append(participants, ParticipantInput{Kind: "agent", ID: agentID})
			}
		}
		var directModelAgentID, directModelPresetID string
		if resolvedDirectModel != nil {
			dmInfo, err := s.directModels.CreateDirectModelTx(ctx, tx, workspaceID, actorUserID, in.Visibility, *resolvedDirectModel)
			if err != nil {
				return txOut{}, err
			}
			directModelAgentID = dmInfo.AgentID
			directModelPresetID = resolvedDirectModel.PresetID
			participants = append(participants, ParticipantInput{Kind: "agent", ID: directModelAgentID})
		}
		normalized, err := s.normalizeParticipants(ctx, tx, workspaceID, actorUserID, owner, participants, false, directModelAgentID)
		if err != nil {
			return txOut{}, err
		}

		groupName, groupPrompt, firstHandler, roster := "", "", "", []string{}
		groupRules := []byte("[]")
		if snapshot != nil {
			groupName, groupPrompt = snapshot.Name, snapshot.Prompt
			firstHandler, roster = snapshot.FirstHandlerAgentID, snapshot.Roster
			groupRules, err = json.Marshal(snapshot.RoutingRules)
			if err != nil {
				return txOut{}, v1.NewAPIError(v1.ErrInternal, nil)
			}
		}
		topicID, err := sqlkit.QueryScalar[string](ctx, tx, `
			INSERT INTO topics (
				workspace_id, title, visibility, mode, owner_kind, owner_id,
				project_id, group_id, group_name, group_prompt, group_first_handler_id,
				group_routing_rules, group_roster, direct_model_agent_id, direct_model_preset_id,
				created_by, hidden, started_at, started_by, creator_kind, creator_id
			) VALUES ($1,$2,$3,$4,$5,$6,
				NULLIF($7,'')::uuid, NULLIF($8,'')::uuid, $9, $10, NULLIF($11,'')::uuid,
				$12, $13::text[]::uuid[], NULLIF($14,'')::uuid, $15,
				$16, $17, now(), $16, $18, $19)
			RETURNING id::text`,
			workspaceID, in.Title, in.Visibility, in.Mode, owner.Kind, owner.ID,
			in.ProjectID, derefString(groupID), groupName, groupPrompt, firstHandler,
			groupRules, roster, directModelAgentID, directModelPresetID,
			actorUserID, in.Hidden, authorKind(actor), actor.ID)
		if err != nil {
			return txOut{}, v1.NewAPIError(v1.ErrInternal, nil)
		}
		item, err := s.loadTopic(ctx, tx, workspaceID, topicID, true)
		if err != nil {
			return txOut{}, err
		}
		if err := s.applyParticipants(ctx, tx, item, actorUserID, normalized, owner); err != nil {
			return txOut{}, err
		}
		if len(in.Fields) > 0 {
			if err := s.fields.SetValues(ctx, tx, workspaceID, "topic", topicID, actorUserID, in.Fields); err != nil {
				return txOut{}, err
			}
		}
		if actor.Kind == "agent" {
			in.FirstMessage.Mentions, err = s.mergeBodyMentions(ctx, tx, item, in.FirstMessage.Body, in.FirstMessage.Mentions)
			if err != nil {
				return txOut{}, err
			}
		}
		if err := s.validateMentions(ctx, tx, item, in.FirstMessage.Mentions); err != nil {
			return txOut{}, err
		}
		result, err := s.startMessageTx(ctx, tx, &item, messageDraft{
			AuthorKind: authorKind(actor), AuthorID: actor.ID, CausedBy: actorUserID,
			BodyFormat: in.FirstMessage.BodyFormat, Body: in.FirstMessage.Body, Blocks: in.FirstMessage.Blocks,
			Mentions: in.FirstMessage.Mentions, AttachmentIDs: in.FirstMessage.AttachmentIDs,
			BodyRefs: in.FirstMessage.BodyRefs, Meta: in.FirstMessage.Meta,
			ClientMessageID: in.FirstMessage.ClientMessageID, Trigger: in.FirstMessage.ParkGate == nil,
		})
		if err != nil {
			return txOut{}, err
		}
		if link := in.FirstMessage.LinkAutomation; link != nil {
			if err := s.linkAutomationMessageTx(ctx, tx, workspaceID, result.Message, link); err != nil {
				return txOut{}, err
			}
		}
		if park := in.FirstMessage.ParkGate; park != nil {
			if err := park(ctx, tx, result.Message); err != nil {
				return txOut{}, err
			}
		}
		s.audit(ctx, tx, workspaceID, actor, "topic.created", "topic", topicID, map[string]any{
			"visibility": item.Visibility, "mode": item.Mode, "project_id": item.ProjectID,
			"group_id": item.GroupID, "parent_topic_id": item.ParentTopicID,
		}, meta)
		return txOut{item: item, result: result}, nil
	})
	if err != nil {
		return Topic{}, err
	}
	s.emitMessageEvents(ctx, committed.item, committed.result, "", meta)
	s.emitSilenceIfNeeded(ctx, workspaceID, committed.item.ID)
	if committed.item.Kind == KindStandard && !committed.item.Hidden && committed.item.ProjectID != "" && s.projects != nil {
		scopedTopicID := ""
		if committed.item.Visibility == "private" {
			scopedTopicID = committed.item.ID
		}
		s.projects.emitProjectTopicChanged(ctx, workspaceID, actor, committed.item.ProjectID, scopedTopicID, meta)
	}
	if !in.SuppressWorkflowEvents {
		s.notifyWorkflowEvent(ctx, workspaceID, committed.item.ID, "topic.created", "topic:"+committed.item.ID)
		s.notifyWorkflowEvent(ctx, workspaceID, committed.item.ID, "message.posted", "message:"+committed.result.Message.ID)
	}
	return s.Get(ctx, workspaceID, committed.item.ID, actorUserID)
}

// Get returns topic details; invisible topics are treated as not_found.
func (s *Service) Get(ctx context.Context, workspaceID, topicID, viewerID string) (Topic, error) {
	item, err := s.loadTopic(ctx, s.pool, workspaceID, topicID, false)
	if err != nil {
		return Topic{}, err
	}
	if err := s.authorizeVisible(ctx, s.pool, item, viewerID); err != nil {
		return Topic{}, err
	}
	participants, err := s.participants(ctx, s.pool, workspaceID, topicID)
	if err != nil {
		return Topic{}, err
	}
	topic := s.renderTopicRow(item, participants)
	if err := s.hydrateDirectModel(ctx, s.pool, workspaceID, item, &topic); err != nil {
		return Topic{}, err
	}
	topic.Fields, err = s.fields.Values(ctx, workspaceID, fieldKind(item), topicID)
	if err != nil {
		return Topic{}, err
	}
	if round, err := s.currentRound(ctx, s.pool, workspaceID, topicID); err != nil {
		return Topic{}, err
	} else if round != nil {
		topic.Round = round
	}
	topic.PendingWork, err = s.pendingWorkCount(ctx, s.pool, workspaceID, topicID)
	if err != nil {
		return Topic{}, err
	}
	subsByParent, err := s.visibleSubtopicsByParent(ctx, workspaceID, []string{topicID}, viewerID)
	if err != nil {
		return Topic{}, err
	}
	if subs := subsByParent[topicID]; subs != nil {
		topic.Subtopics = subs
	}
	progressByParent, err := s.subtopicProgressByParent(ctx, workspaceID, []string{topicID})
	if err != nil {
		return Topic{}, err
	}
	if progress, ok := progressByParent[topicID]; ok {
		topic.SubtopicProgress = &progress
	}
	return topic, nil
}

// renderTopicRow builds the API representation of a topic row using its creation-time group snapshot.
func (s *Service) renderTopicRow(item topicRow, participants []Participant) Topic {
	owner := Owner{Kind: item.OwnerKind, ID: item.OwnerID}
	creator := Owner{Kind: item.CreatorKind, ID: item.CreatorID}
	for _, participant := range participants {
		if participant.Kind == item.OwnerKind && participant.ID == item.OwnerID {
			owner.Name = participant.Name
			owner.Avatar = participant.Avatar
		}
		if participant.Kind == item.CreatorKind && participant.ID == item.CreatorID {
			creator.Name = participant.Name
			creator.Avatar = participant.Avatar
		}
	}
	if participants == nil {
		participants = []Participant{}
	}
	topic := Topic{
		ID: item.ID, WorkspaceID: item.WorkspaceID, ParentTopicID: item.ParentTopicID,
		Kind: item.Kind, Title: item.Title, Visibility: item.Visibility, Mode: item.Mode, Status: item.Status,
		Owner: owner, Participants: participants, ProjectID: item.ProjectID,
		Background: item.Background, Subtopics: []SubtopicSummary{},
		Creator: creator, StartedAt: item.StartedAt, StartedBy: item.StartedBy,
		Watermark: item.LastMessageSequence, CreatedBy: item.CreatedBy,
		CreatedAt: item.CreatedAt, UpdatedAt: item.UpdatedAt,
		PinnedAt: item.PinnedAt, ArchivedAt: item.ArchivedAt, Version: item.Version,
	}
	if item.GroupID != "" {
		topic.Group = &GroupSnapshot{
			GroupID: item.GroupID, Name: item.GroupName, Prompt: item.GroupPrompt,
			FirstHandlerAgentID: item.GroupFirstHandlerID,
			RoutingRules:        item.GroupRoutingRules, Roster: item.GroupRoster,
		}
	}
	return topic
}

func fieldKind(topic topicRow) string {
	if topic.ParentTopicID != "" {
		return "subtopic"
	}
	return "topic"
}

func visibleTo(topic topicRow) string {
	if topic.Visibility == "private" {
		return "participants"
	}
	return "workspace"
}

func authorKind(actor Actor) string {
	if actor.Kind == "agent" {
		return "agent"
	}
	return "user"
}

func derefString(value *string) string {
	if value == nil {
		return ""
	}
	return *value
}
