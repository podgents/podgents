package topic

import (
	"context"
	"encoding/json"
	"errors"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/server/internal/routing"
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

// topicRow is a row of the topics table.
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
	t.pinned_at, t.archived_at, t.version, t.last_message_sequence`

func scanTopic(row pgx.Row) (topicRow, error) {
	var item topicRow
	var rulesRaw []byte
	err := row.Scan(
		&item.ID, &item.WorkspaceID, &item.ParentTopicID, &item.Kind, &item.Title, &item.Visibility, &item.Mode,
		&item.Status, &item.OwnerKind, &item.OwnerID, &item.ProjectID, &item.GroupID, &item.GroupName,
		&item.GroupPrompt, &item.GroupFirstHandlerID, &rulesRaw, &item.GroupRoster,
		&item.Background, &item.CreatorKind, &item.CreatorID, &item.StartedAt, &item.StartedBy,
		&item.Hidden, &item.CreatedBy, &item.CreatedAt, &item.UpdatedAt,
		&item.PinnedAt, &item.ArchivedAt, &item.Version,
		&item.LastMessageSequence,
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

// decodeRoutingRules reads the topic's creation-time routing snapshot.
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

func (s *Service) loadTopic(ctx context.Context, q rowQuerier, workspaceID, topicID string, forUpdate bool) (topicRow, error) {
	if _, err := uuid.Parse(topicID); err != nil {
		return topicRow{}, v1.NewAPIError(v1.ErrNotFound, nil)
	}
	query := `SELECT ` + topicColumns + `
		FROM topics t
		WHERE t.workspace_id = $1 AND t.id = $2 AND t.deleted_at IS NULL`
	if forUpdate {
		query += ` FOR UPDATE OF t`
	}
	item, err := scanTopic(q.QueryRow(ctx, query, workspaceID, topicID))
	if errors.Is(err, pgx.ErrNoRows) {
		return topicRow{}, v1.NewAPIError(v1.ErrNotFound, nil)
	}
	if err != nil {
		return topicRow{}, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	return item, nil
}

const participantColumns = `
	p.participant_kind, p.participant_id::text, p.role,
	coalesce(u.display_name, a.name, ''),
	coalesce(u.avatar, a.avatar, ''),
	coalesce(ab.enabled, false)`

const participantJoins = `
	FROM topic_participants p
	LEFT JOIN users u ON p.participant_kind = 'user' AND u.id = p.participant_id
	LEFT JOIN agents a ON p.participant_kind = 'agent' AND a.id = p.participant_id
	LEFT JOIN agent_bots ab
	  ON p.participant_kind = 'agent' AND ab.workspace_id = p.workspace_id
	 AND ab.agent_id = p.participant_id AND ab.enabled = true`

func (s *Service) participants(ctx context.Context, q interface {
	Query(context.Context, string, ...any) (pgx.Rows, error)
}, workspaceID, topicID string) ([]Participant, error) {
	rows, err := q.Query(ctx, `SELECT `+participantColumns+participantJoins+`
		WHERE p.workspace_id = $1 AND p.topic_id = $2 AND p.removed_at IS NULL
		ORDER BY (p.role = 'owner') DESC, p.added_at`, workspaceID, topicID)
	if err != nil {
		return nil, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	defer rows.Close()
	out := make([]Participant, 0)
	for rows.Next() {
		var item Participant
		if err := rows.Scan(&item.Kind, &item.ID, &item.Role, &item.Name, &item.Avatar, &item.IsBot); err != nil {
			return nil, v1.NewAPIError(v1.ErrInternal, nil)
		}
		out = append(out, item)
	}
	if err := rows.Err(); err != nil {
		return nil, v1.NewAPIError(v1.ErrInternal, nil)
	}
	return out, nil
}

// participantAgent is the agent metadata needed for trigger candidates.
type participantAgent struct {
	ID        string
	Name      string
	CreatedBy string
}

func (s *Service) activeAgentParticipants(ctx context.Context, q interface {
	Query(context.Context, string, ...any) (pgx.Rows, error)
}, workspaceID, topicID string) ([]participantAgent, error) {
	rows, err := q.Query(ctx, `
		SELECT a.id::text, a.name, a.created_by::text
		FROM topic_participants p
		JOIN agents a ON a.id = p.participant_id AND a.workspace_id = p.workspace_id
		WHERE p.workspace_id = $1 AND p.topic_id = $2
		  AND p.participant_kind = 'agent' AND p.removed_at IS NULL
		  AND a.deleted_at IS NULL
		ORDER BY p.added_at`, workspaceID, topicID)
	if err != nil {
		return nil, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	defer rows.Close()
	out := make([]participantAgent, 0)
	for rows.Next() {
		var item participantAgent
		if err := rows.Scan(&item.ID, &item.Name, &item.CreatedBy); err != nil {
			return nil, v1.NewAPIError(v1.ErrInternal, nil)
		}
		out = append(out, item)
	}
	if err := rows.Err(); err != nil {
		return nil, v1.NewAPIError(v1.ErrInternal, nil)
	}
	return out, nil
}

// normalizeParticipants validates and deduplicates participants: users must be workspace members;
// agents must exist, be enabled, and be usable by the actor (adding a private agent to a topic
// does not grant usage). The owner is always included.
func (s *Service) normalizeParticipants(ctx context.Context, tx pgx.Tx, workspaceID, actorUserID string,
	owner ParticipantInput, inputs []ParticipantInput, requireParticipants bool) ([]ParticipantInput, error) {
	if len(inputs) > maxParticipants {
		return nil, invalid("participants", "too_many_participants")
	}
	if owner.Kind == "" || owner.ID == "" {
		return nil, invalid("owner", "owner_required")
	}
	if len(inputs) == 0 && requireParticipants {
		return nil, invalid("participants", "participants_required")
	}
	ordered := make([]ParticipantInput, 0, len(inputs)+2)
	ordered = append(ordered, owner)
	if owner.Kind == "agent" {
		// When the owner is an agent, its creator is the effective manager: add them as a participant,
		// otherwise a private topic has no readers.
		brief, err := loadAgentBrief(ctx, tx, workspaceID, owner.ID)
		if err != nil {
			return nil, err
		}
		if role, err := memberRole(ctx, tx, workspaceID, brief.CreatedBy); err != nil {
			return nil, err
		} else if role != "" {
			ordered = append(ordered, ParticipantInput{Kind: "user", ID: brief.CreatedBy})
		}
	}
	ordered = append(ordered, inputs...)
	seen := map[string]bool{}
	out := make([]ParticipantInput, 0, len(ordered))
	for _, item := range ordered {
		kind := strings.TrimSpace(item.Kind)
		if !participantKinds[kind] {
			return nil, invalid("participants", "invalid_participant_kind")
		}
		if _, err := uuid.Parse(item.ID); err != nil {
			return nil, invalid("participants", "invalid_participant_id")
		}
		key := kind + ":" + item.ID
		if seen[key] {
			continue
		}
		seen[key] = true
		if kind == "user" {
			if err := requireMember(ctx, tx, workspaceID, item.ID); err != nil {
				return nil, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{
					"field": "participants", "reason": "user_not_member", "user_id": item.ID,
				})
			}
		} else {
			brief, err := loadAgentBrief(ctx, tx, workspaceID, item.ID)
			if err != nil {
				return nil, err
			}
			if brief.Deleted {
				return nil, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{
					"field": "participants", "reason": "agent_deleted", "agent_id": item.ID,
				})
			}
			if !brief.Enabled {
				return nil, v1.NewAPIError(v1.ErrConflict, map[string]any{
					"reason": "agent_disabled", "agent_id": item.ID,
				})
			}
			usable, err := s.canUse(ctx, workspaceID, item.ID, actorUserID, brief.CreatedBy == actorUserID)
			if err != nil {
				return nil, err
			}
			if !usable {
				return nil, v1.NewAPIError(v1.ErrAgentUsageDenied, map[string]any{"agent_id": item.ID})
			}
		}
		out = append(out, ParticipantInput{Kind: kind, ID: item.ID})
	}
	return out, nil
}

func participantRole(owner ParticipantInput, item ParticipantInput) string {
	if owner.Kind == item.Kind && owner.ID == item.ID {
		return "owner"
	}
	return "member"
}

// applyParticipants replaces participants with the desired set: adds/restores them, removes others,
// and cancels pending free responses for removed agents. Explicit and in-flight work is unaffected.
func (s *Service) applyParticipants(ctx context.Context, tx pgx.Tx, topic topicRow, actorUserID string,
	desired []ParticipantInput, owner ParticipantInput) error {
	current, err := s.participants(ctx, tx, topic.WorkspaceID, topic.ID)
	if err != nil {
		return err
	}
	wanted := map[string]bool{}
	for _, item := range desired {
		wanted[item.Kind+":"+item.ID] = true
	}
	for _, item := range current {
		if wanted[item.Kind+":"+item.ID] {
			continue
		}
		if _, err := tx.Exec(ctx, `
			UPDATE topic_participants SET removed_at = now()
			WHERE workspace_id = $1 AND topic_id = $2 AND participant_kind = $3
			  AND participant_id = $4 AND removed_at IS NULL`,
			topic.WorkspaceID, topic.ID, item.Kind, item.ID); err != nil {
			return v1.NewAPIError(v1.ErrInternal, nil)
		}
		if item.Kind == "agent" {
			// A removed participant receives no new triggers: cancel all unstarted work for this agent
			// (including explicit @mentions); claimed in-flight work completes normally and is not interrupted.
			if _, err := tx.Exec(ctx, `
				UPDATE topic_work_items SET state = 'cancelled', completed_at = now()
				WHERE workspace_id = $1 AND topic_id = $2 AND agent_id = $3 AND state = 'pending'`,
				topic.WorkspaceID, topic.ID, item.ID); err != nil {
				return v1.NewAPIError(v1.ErrInternal, nil)
			}
		}
	}
	for _, item := range desired {
		if _, err := tx.Exec(ctx, `
			INSERT INTO topic_participants (
				workspace_id, topic_id, participant_kind, participant_id, role, added_by, added_at, removed_at
			) VALUES ($1,$2,$3,$4,$5,$6,now(),NULL)
			ON CONFLICT (workspace_id, topic_id, participant_kind, participant_id) DO UPDATE
			SET role = EXCLUDED.role, removed_at = NULL`,
			topic.WorkspaceID, topic.ID, item.Kind, item.ID, participantRole(owner, item),
			actorUserID); err != nil {
			return v1.NewAPIError(v1.ErrInternal, nil)
		}
	}
	return nil
}

// addPublicParticipant adds a user to a public topic's participants after their first successful
// message; viewing alone does not add them.
func (s *Service) addPublicParticipant(ctx context.Context, tx pgx.Tx, topic topicRow, userID string) error {
	if topic.Visibility != "public" {
		return nil
	}
	_, err := tx.Exec(ctx, `
		INSERT INTO topic_participants (
			workspace_id, topic_id, participant_kind, participant_id, role, added_by, added_at, removed_at
		) VALUES ($1,$2,'user',$3,'member',$3,now(),NULL)
		ON CONFLICT (workspace_id, topic_id, participant_kind, participant_id) DO UPDATE
		SET removed_at = NULL`,
		topic.WorkspaceID, topic.ID, userID)
	if err != nil {
		return v1.NewAPIError(v1.ErrInternal, nil)
	}
	return nil
}

// loadGroupSnapshot copies the work group roster and rules; fails explicitly if the group is
// deleted or a member is unusable.
func (s *Service) loadGroupSnapshot(ctx context.Context, tx pgx.Tx, workspaceID, actorUserID, groupID string) (GroupSnapshot, error) {
	var snapshot GroupSnapshot
	var rulesRaw []byte
	var deleted bool
	err := tx.QueryRow(ctx, `
		SELECT id::text, name, group_prompt, coalesce(first_handler_agent_id::text, ''),
		       routing_rules, deleted_at IS NOT NULL
		FROM work_groups WHERE workspace_id = $1 AND id = $2`,
		workspaceID, groupID).Scan(&snapshot.GroupID, &snapshot.Name, &snapshot.Prompt,
		&snapshot.FirstHandlerAgentID, &rulesRaw, &deleted)
	if errors.Is(err, pgx.ErrNoRows) || (err == nil && deleted) {
		return GroupSnapshot{}, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{
			"field": "group_id", "reason": "group_unavailable",
		})
	}
	if err != nil {
		return GroupSnapshot{}, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	if len(rulesRaw) > 0 {
		if err := json.Unmarshal(rulesRaw, &snapshot.RoutingRules); err != nil {
			return GroupSnapshot{}, v1.NewAPIError(v1.ErrInternal, nil)
		}
	}
	rows, err := tx.Query(ctx, `
		SELECT gm.agent_id::text
		FROM work_group_members gm
		JOIN agents a ON a.id = gm.agent_id AND a.workspace_id = gm.workspace_id AND a.deleted_at IS NULL
		WHERE gm.workspace_id = $1 AND gm.group_id = $2
		ORDER BY gm.added_at`, workspaceID, groupID)
	if err != nil {
		return GroupSnapshot{}, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	defer rows.Close()
	snapshot.Roster = make([]string, 0)
	for rows.Next() {
		var agentID string
		if err := rows.Scan(&agentID); err != nil {
			return GroupSnapshot{}, v1.NewAPIError(v1.ErrInternal, nil)
		}
		snapshot.Roster = append(snapshot.Roster, agentID)
	}
	if err := rows.Err(); err != nil {
		return GroupSnapshot{}, v1.NewAPIError(v1.ErrInternal, nil)
	}
	if len(snapshot.Roster) == 0 {
		return GroupSnapshot{}, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{
			"field": "group_id", "reason": "group_has_no_agents",
		})
	}
	for _, agentID := range snapshot.Roster {
		brief, err := loadAgentBrief(ctx, tx, workspaceID, agentID)
		if err != nil {
			return GroupSnapshot{}, err
		}
		usable, err := s.canUse(ctx, workspaceID, agentID, actorUserID, brief.CreatedBy == actorUserID)
		if err != nil {
			return GroupSnapshot{}, err
		}
		if !usable {
			return GroupSnapshot{}, v1.NewAPIError(v1.ErrAgentUsageDenied, map[string]any{"agent_id": agentID})
		}
	}
	if snapshot.FirstHandlerAgentID != "" && !containsString(snapshot.Roster, snapshot.FirstHandlerAgentID) {
		return GroupSnapshot{}, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{
			"field": "group_id", "reason": "first_handler_not_in_roster",
		})
	}
	if len(snapshot.RoutingRules) == 0 {
		snapshot.RoutingRules = routing.Default(snapshot.Roster)
	} else {
		normalized, err := routing.Normalize(snapshot.RoutingRules, snapshot.Roster)
		if err != nil {
			return GroupSnapshot{}, routing.APIError(err)
		}
		snapshot.RoutingRules = normalized
	}
	return snapshot, nil
}

// CreateWithActor creates a topic and, in the same transaction, writes the first message and
// starts the first round and trigger decision.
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

	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return Topic{}, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	if in.ProjectID != "" {
		if _, err := s.authorizeActor(ctx, tx, workspaceID, actor, v1.PermProjectManage); err != nil {
			return Topic{}, err
		}
		if err := s.requireManageableProject(ctx, tx, workspaceID, in.ProjectID, actorUserID, false); err != nil {
			return Topic{}, err
		}
	}
	var snapshot *GroupSnapshot
	var groupID *string
	if in.GroupID != "" {
		loaded, err := s.loadGroupSnapshot(ctx, tx, workspaceID, actorUserID, in.GroupID)
		if err != nil {
			return Topic{}, err
		}
		snapshot = &loaded
		groupID = &loaded.GroupID
	}
	owner := ParticipantInput{Kind: actor.Kind, ID: actor.ID}
	if in.Owner != nil {
		owner = *in.Owner
	}
	participants := in.Participants
	if snapshot != nil {
		for _, agentID := range snapshot.Roster {
			participants = append(participants, ParticipantInput{Kind: "agent", ID: agentID})
		}
	}
	normalized, err := s.normalizeParticipants(ctx, tx, workspaceID, actorUserID, owner, participants, false)
	if err != nil {
		return Topic{}, err
	}

	groupName, groupPrompt, firstHandler, roster := "", "", "", []string{}
	var groupRules []byte
	if snapshot != nil {
		groupName, groupPrompt = snapshot.Name, snapshot.Prompt
		firstHandler, roster = snapshot.FirstHandlerAgentID, snapshot.Roster
		groupRules, err = json.Marshal(snapshot.RoutingRules)
		if err != nil {
			return Topic{}, v1.NewAPIError(v1.ErrInternal, nil)
		}
	}
	if len(groupRules) == 0 {
		groupRules = []byte("[]")
	}
	var topicID string
	err = tx.QueryRow(ctx, `
		INSERT INTO topics (
			workspace_id, title, visibility, mode, owner_kind, owner_id,
			project_id, group_id, group_name, group_prompt, group_first_handler_id,
			group_routing_rules, group_roster, created_by, hidden,
			started_at, started_by, creator_kind, creator_id
		) VALUES ($1,$2,$3,$4,$5,$6,
			NULLIF($7,'')::uuid, NULLIF($8,'')::uuid, $9, $10, NULLIF($11,'')::uuid,
			$12, $13::text[]::uuid[], $14, $15, now(), $14, $16, $17)
		RETURNING id::text`,
		workspaceID, in.Title, in.Visibility, in.Mode, owner.Kind, owner.ID,
		in.ProjectID, derefString(groupID), groupName, groupPrompt, firstHandler,
		groupRules, roster, actorUserID, in.Hidden, authorKind(actor), actor.ID).Scan(&topicID)
	if err != nil {
		return Topic{}, v1.NewAPIError(v1.ErrInternal, nil)
	}
	item, err := s.loadTopic(ctx, tx, workspaceID, topicID, true)
	if err != nil {
		return Topic{}, err
	}
	if err := s.applyParticipants(ctx, tx, item, actorUserID, normalized, owner); err != nil {
		return Topic{}, err
	}
	if len(in.Fields) > 0 {
		if err := s.fields.SetValues(ctx, tx, workspaceID, "topic", topicID, actorUserID, in.Fields); err != nil {
			return Topic{}, err
		}
	}
	if actor.Kind == "agent" {
		in.FirstMessage.Mentions, err = s.mergeBodyMentions(ctx, tx, item, in.FirstMessage.Body, in.FirstMessage.Mentions)
		if err != nil {
			return Topic{}, err
		}
	}
	if err := s.validateMentions(ctx, tx, item, in.FirstMessage.Mentions); err != nil {
		return Topic{}, err
	}
	result, err := s.startMessageTx(ctx, tx, &item, messageDraft{
		AuthorKind: authorKind(actor), AuthorID: authorID(actor), CausedBy: actorUserID,
		BodyFormat: in.FirstMessage.BodyFormat, Body: in.FirstMessage.Body, Blocks: in.FirstMessage.Blocks,
		Mentions: in.FirstMessage.Mentions, AttachmentIDs: in.FirstMessage.AttachmentIDs,
		BodyRefs:        in.FirstMessage.BodyRefs,
		Meta:            in.FirstMessage.Meta,
		ClientMessageID: in.FirstMessage.ClientMessageID, Trigger: in.FirstMessage.ParkGate == nil,
	})
	if err != nil {
		return Topic{}, err
	}
	if link := in.FirstMessage.LinkAutomation; link != nil {
		if err := s.linkAutomationMessageTx(ctx, tx, workspaceID, result.Message, link); err != nil {
			return Topic{}, err
		}
	}
	if park := in.FirstMessage.ParkGate; park != nil {
		if err := park(ctx, tx, result.Message); err != nil {
			return Topic{}, err
		}
	}
	s.audit(ctx, tx, workspaceID, actor, "topic.created", "topic", topicID, map[string]any{
		"visibility": item.Visibility, "mode": item.Mode, "project_id": item.ProjectID,
		"group_id": item.GroupID, "parent_topic_id": item.ParentTopicID,
	}, meta)
	if err := tx.Commit(ctx); err != nil {
		return Topic{}, v1.NewAPIError(v1.ErrInternal, nil)
	}
	s.emitMessageEvents(ctx, item, result, "", meta)
	s.emitSilenceIfNeeded(ctx, workspaceID, topicID)
	if !in.SuppressWorkflowEvents {
		s.notifyWorkflowEvent(ctx, workspaceID, topicID, "topic.created", "topic:"+topicID)
		s.notifyWorkflowEvent(ctx, workspaceID, topicID, "message.posted", "message:"+result.Message.ID)
	}
	return s.Get(ctx, workspaceID, topicID, actorUserID)
}

// ListOptions holds topic filter criteria.
type ListOptions struct {
	Query         string
	Kind          string
	Status        string
	Visibility    string
	Archived      *bool
	ProjectID     string
	ParticipantID string
	// Running keeps only topics with an agent executing right now; queued and waiting runs do not count.
	Running       bool
	ParentTopicID string
	// IncludeSubtopics allows global search to include subtopics alongside root topics.
	IncludeSubtopics bool
	Limit            int
	Cursor           string
}

// List returns topics visible to the caller: public topics or topics they participate in.
// Lists root topics by default.
func (s *Service) List(ctx context.Context, workspaceID, viewerID string, opts ListOptions) (TopicList, error) {
	if err := requireMember(ctx, s.pool, workspaceID, viewerID); err != nil {
		return TopicList{}, err
	}
	if opts.Limit <= 0 || opts.Limit > 200 {
		opts.Limit = 50
	}
	args := []any{workspaceID, viewerID}
	conditions := []string{
		`t.workspace_id = $1`,
		`t.deleted_at IS NULL`,
		`NOT t.hidden`,
		`(t.visibility = 'public' OR EXISTS (
			SELECT 1 FROM topic_participants me
			WHERE me.workspace_id = t.workspace_id AND me.topic_id = t.id
			  AND me.participant_kind = 'user' AND me.participant_id = $2 AND me.removed_at IS NULL))`,
	}
	switch strings.TrimSpace(opts.Kind) {
	case "", KindStandard:
		conditions = append(conditions, `t.kind = 'standard'`)
	case KindBotHome:
		conditions = append(conditions, `t.kind = 'bot_home'`)
	case "all":
	default:
		return TopicList{}, invalid("kind", "invalid_kind")
	}
	if opts.ParentTopicID != "" {
		if _, err := uuid.Parse(opts.ParentTopicID); err != nil {
			return TopicList{}, invalid("parent_topic_id", "invalid_uuid")
		}
		args = append(args, opts.ParentTopicID)
		conditions = append(conditions, `t.parent_topic_id = $`+strconv.Itoa(len(args)))
	} else if !opts.IncludeSubtopics {
		conditions = append(conditions, `t.parent_topic_id IS NULL`)
	}
	if tokens := strings.Fields(opts.Query); len(tokens) > 0 {
		for _, token := range tokens {
			args = append(args, "%"+token+"%")
			idx := strconv.Itoa(len(args))
			conditions = append(conditions, `(t.title ILIKE $`+idx+` OR t.id::text ILIKE $`+idx+`)`)
		}
	}
	if opts.Status != "" {
		if !statusValues[opts.Status] {
			return TopicList{}, invalid("status", "invalid_status")
		}
		args = append(args, opts.Status)
		conditions = append(conditions, `t.status = $`+strconv.Itoa(len(args)))
	}
	if opts.Visibility != "" {
		if !visibilityValues[opts.Visibility] {
			return TopicList{}, invalid("visibility", "invalid_visibility")
		}
		args = append(args, opts.Visibility)
		conditions = append(conditions, `t.visibility = $`+strconv.Itoa(len(args)))
	}
	if opts.Archived != nil {
		if *opts.Archived {
			conditions = append(conditions, `t.archived_at IS NOT NULL`)
		} else {
			conditions = append(conditions, `t.archived_at IS NULL`)
		}
	}
	if opts.ProjectID != "" {
		if _, err := uuid.Parse(opts.ProjectID); err != nil {
			return TopicList{}, invalid("project_id", "invalid_uuid")
		}
		args = append(args, opts.ProjectID)
		conditions = append(conditions, `t.project_id = $`+strconv.Itoa(len(args)))
	}
	if opts.ParticipantID != "" {
		if _, err := uuid.Parse(opts.ParticipantID); err != nil {
			return TopicList{}, invalid("participant_id", "invalid_uuid")
		}
		args = append(args, opts.ParticipantID)
		conditions = append(conditions, `EXISTS (
			SELECT 1 FROM topic_participants tp
			WHERE tp.workspace_id = t.workspace_id AND tp.topic_id = t.id
			  AND tp.participant_id = $`+strconv.Itoa(len(args))+` AND tp.removed_at IS NULL)`)
	}
	if opts.Running {
		// A claimed attempt is what the running badge shows; queued/waiting runs still count as pending work.
		conditions = append(conditions, `EXISTS (
			SELECT 1 FROM runs r
			WHERE r.workspace_id = t.workspace_id AND r.topic_id = t.id
			  AND r.state IN ('leased', 'running'))`)
	}
	if opts.Cursor != "" {
		pinned, createdAt, id, err := decodeCursor(opts.Cursor)
		if err != nil {
			return TopicList{}, err
		}
		// The sort key is (pinned, created_at, id); the cursor must carry the same keys so pagination does not skip rows.
		args = append(args, pinned, createdAt, id)
		conditions = append(conditions, `((t.pinned_at IS NOT NULL), t.created_at, t.id) < ($`+
			strconv.Itoa(len(args)-2)+`, $`+strconv.Itoa(len(args)-1)+`, $`+strconv.Itoa(len(args))+`)`)
	}
	args = append(args, opts.Limit+1)
	query := `SELECT ` + topicColumns + `,
		coalesce((
			SELECT json_agg(json_build_object(
				'kind', p.participant_kind, 'id', p.participant_id::text,
				'role', p.role, 'name', coalesce(u.display_name, a.name, ''),
				'avatar', coalesce(u.avatar, a.avatar, ''),
				'is_bot', coalesce(ab.enabled, false))
				ORDER BY (p.role = 'owner') DESC, p.added_at)
			FROM topic_participants p
			LEFT JOIN users u ON p.participant_kind = 'user' AND u.id = p.participant_id
			LEFT JOIN agents a ON p.participant_kind = 'agent' AND a.id = p.participant_id
			LEFT JOIN agent_bots ab
			  ON p.participant_kind = 'agent' AND ab.workspace_id = p.workspace_id
			 AND ab.agent_id = p.participant_id AND ab.enabled = true
			WHERE p.workspace_id = t.workspace_id AND p.topic_id = t.id AND p.removed_at IS NULL
		), '[]'::json)
		FROM topics t
		WHERE ` + strings.Join(conditions, ` AND `) + `
		ORDER BY (t.pinned_at IS NOT NULL) DESC, t.created_at DESC, t.id DESC
		LIMIT $` + strconv.Itoa(len(args))
	rows, err := s.pool.Query(ctx, query, args...)
	if err != nil {
		return TopicList{}, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	defer rows.Close()
	items := make([]Topic, 0)
	for rows.Next() {
		item, participantsJSON, err := scanTopicWithParticipants(rows)
		if err != nil {
			return TopicList{}, err
		}
		topic, err := s.renderTopic(ctx, item, participantsJSON)
		if err != nil {
			return TopicList{}, err
		}
		items = append(items, topic)
	}
	if err := rows.Err(); err != nil {
		return TopicList{}, v1.NewAPIError(v1.ErrInternal, nil)
	}
	result := TopicList{Items: items}
	if len(items) > opts.Limit {
		result.Items = items[:opts.Limit]
		result.HasMore = true
		last := result.Items[len(result.Items)-1]
		result.NextCursor = encodeCursor(last.PinnedAt != nil, last.CreatedAt, last.ID)
	}
	// Rows preview the newest message; a page costs one extra query, not one per row.
	ids := make([]string, 0, len(result.Items))
	for _, item := range result.Items {
		ids = append(ids, item.ID)
	}
	previews, err := s.lastMessages(ctx, workspaceID, ids)
	if err != nil {
		return TopicList{}, err
	}
	subtopicsByParent, err := s.visibleSubtopicsByParent(ctx, workspaceID, ids, viewerID)
	if err != nil {
		return TopicList{}, err
	}
	progressByParent, err := s.subtopicProgressByParent(ctx, workspaceID, ids)
	if err != nil {
		return TopicList{}, err
	}
	for index := range result.Items {
		topicID := result.Items[index].ID
		if preview, ok := previews[topicID]; ok {
			result.Items[index].LastMessage = &preview
		}
		if subs, ok := subtopicsByParent[topicID]; ok {
			result.Items[index].Subtopics = subs
		}
		if progress, ok := progressByParent[topicID]; ok {
			copyProgress := progress
			result.Items[index].SubtopicProgress = &copyProgress
		}
	}
	return result, nil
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
	topic.Fields, err = s.fields.Values(ctx, workspaceID, fieldKind(item), topicID)
	if err != nil {
		return Topic{}, err
	}
	round, err := s.currentRound(ctx, s.pool, workspaceID, topicID)
	if err != nil {
		return Topic{}, err
	}
	if round != nil {
		topic.Round = round
	}
	topic.PendingWork, err = s.pendingWorkCount(ctx, s.pool, workspaceID, topicID)
	if err != nil {
		return Topic{}, err
	}
	topic.Subtopics, err = s.visibleSubtopics(ctx, s.pool, item, viewerID)
	if err != nil {
		return Topic{}, err
	}
	topic.SubtopicProgress, err = s.subtopicProgress(ctx, s.pool, workspaceID, topicID)
	if err != nil {
		return Topic{}, err
	}
	return topic, nil
}

// Update modifies a topic: status, title, mode, visibility, owner, participants, project, and custom fields.
// Status and fields are everyday actions; participants, visibility, owner, and mode are management actions.
func (s *Service) Update(ctx context.Context, workspaceID, topicID string, actor Actor, in UpdateInput, meta RequestMeta) (Topic, error) {
	actorUserID, err := s.authorizeActor(ctx, s.pool, workspaceID, actor, v1.PermTopicManage)
	if err != nil {
		return Topic{}, err
	}
	if err := normalizeUpdateInput(&in); err != nil {
		return Topic{}, err
	}

	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return Topic{}, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	item, err := s.loadTopic(ctx, tx, workspaceID, topicID, true)
	if err != nil {
		return Topic{}, err
	}
	if err := s.authorizeActorVisible(ctx, tx, item, actor, actorUserID); err != nil {
		return Topic{}, err
	}
	manage, err := s.canManage(ctx, tx, item, actor)
	if err != nil {
		return Topic{}, err
	}
	if !manage {
		return Topic{}, v1.NewAPIError(v1.ErrForbidden, map[string]any{"reason": "not_participant"})
	}
	if in.IfMatch != nil && *in.IfMatch != item.Version {
		return Topic{}, v1.NewAPIError(v1.ErrPrecondition, map[string]any{
			"expected": *in.IfMatch, "actual": item.Version,
		})
	}

	owner := ParticipantInput{Kind: item.OwnerKind, ID: item.OwnerID}
	if in.Owner != nil {
		owner = *in.Owner
	}
	var desired []ParticipantInput
	if in.Participants != nil {
		normalized, err := s.normalizeParticipants(ctx, tx, workspaceID, actorUserID, owner, *in.Participants, true)
		if err != nil {
			return Topic{}, err
		}
		desired = normalized
	} else if in.Owner != nil {
		normalized, err := s.normalizeParticipants(ctx, tx, workspaceID, actorUserID, owner, nil, false)
		if err != nil {
			return Topic{}, err
		}
		current, err := s.participants(ctx, tx, workspaceID, topicID)
		if err != nil {
			return Topic{}, err
		}
		desired = make([]ParticipantInput, 0, len(current)+1)
		for _, participant := range current {
			desired = append(desired, ParticipantInput{Kind: participant.Kind, ID: participant.ID})
		}
		for _, participant := range normalized {
			found := false
			for _, existing := range desired {
				if existing.Kind == participant.Kind && existing.ID == participant.ID {
					found = true
					break
				}
			}
			if !found {
				desired = append(desired, participant)
			}
		}
	}

	visibilityChanged := false
	if in.Visibility != nil && *in.Visibility != item.Visibility {
		if err := s.updateVisibilityTree(ctx, tx, workspaceID, topicID, *in.Visibility); err != nil {
			return Topic{}, err
		}
		visibilityChanged = true
	}
	if in.ProjectID != nil && *in.ProjectID != item.ProjectID {
		if _, err := s.authorizeActor(ctx, tx, workspaceID, actor, v1.PermProjectManage); err != nil {
			return Topic{}, err
		}
		if *in.ProjectID != "" {
			if err := s.requireManageableProject(ctx, tx, workspaceID, *in.ProjectID, actorUserID, false); err != nil {
				return Topic{}, err
			}
		}
		if item.ProjectID != "" {
			if err := s.requireManageableProject(ctx, tx, workspaceID, item.ProjectID, actorUserID, true); err != nil {
				var apiErr v1.APIError
				if !(errors.As(err, &apiErr) && apiErr.Code == v1.ErrInvalidArgument) {
					return Topic{}, err
				}
			}
		}
		if _, err := tx.Exec(ctx, `
			UPDATE topics SET project_id = NULLIF($3,'')::uuid WHERE workspace_id = $1 AND id = $2`,
			workspaceID, topicID, *in.ProjectID); err != nil {
			return Topic{}, v1.NewAPIError(v1.ErrInternal, nil)
		}
	}
	if len(desired) > 0 {
		if err := s.applyParticipants(ctx, tx, item, actorUserID, desired, owner); err != nil {
			return Topic{}, err
		}
	}
	if in.Title != nil {
		if _, err := tx.Exec(ctx, `UPDATE topics SET title = $3 WHERE workspace_id = $1 AND id = $2`,
			workspaceID, topicID, *in.Title); err != nil {
			return Topic{}, v1.NewAPIError(v1.ErrInternal, nil)
		}
	}
	statusChanged := false
	if in.Status != nil {
		if _, err := tx.Exec(ctx, `UPDATE topics SET status = $3 WHERE workspace_id = $1 AND id = $2`,
			workspaceID, topicID, *in.Status); err != nil {
			return Topic{}, v1.NewAPIError(v1.ErrInternal, nil)
		}
		statusChanged = *in.Status != item.Status
	}
	if in.Mode != nil {
		if _, err := tx.Exec(ctx, `UPDATE topics SET mode = $3 WHERE workspace_id = $1 AND id = $2`,
			workspaceID, topicID, *in.Mode); err != nil {
			return Topic{}, v1.NewAPIError(v1.ErrInternal, nil)
		}
	}
	if in.Owner != nil {
		if _, err := tx.Exec(ctx, `UPDATE topics SET owner_kind = $3, owner_id = $4 WHERE workspace_id = $1 AND id = $2`,
			workspaceID, topicID, owner.Kind, owner.ID); err != nil {
			return Topic{}, v1.NewAPIError(v1.ErrInternal, nil)
		}
	}
	if in.Pinned != nil {
		// Pinning only records a timestamp; re-pinning does not refresh the order, unpinning clears it.
		var pinnedAt any
		if *in.Pinned {
			pinnedAt = s.now()
		}
		if _, err := tx.Exec(ctx, `
			UPDATE topics SET pinned_at = CASE WHEN $3::boolean THEN COALESCE(pinned_at, $4::timestamptz) END
			WHERE workspace_id = $1 AND id = $2`, workspaceID, topicID, *in.Pinned, pinnedAt); err != nil {
			return Topic{}, v1.NewAPIError(v1.ErrInternal, nil)
		}
	}
	if in.Archived != nil {
		var archivedAt any
		if *in.Archived {
			archivedAt = s.now()
		}
		if _, err := tx.Exec(ctx, `
			UPDATE topics SET archived_at = $3::timestamptz WHERE workspace_id = $1 AND id = $2`,
			workspaceID, topicID, archivedAt); err != nil {
			return Topic{}, v1.NewAPIError(v1.ErrInternal, nil)
		}
	}
	if len(in.Fields) > 0 {
		if err := s.fields.SetValues(ctx, tx, workspaceID, fieldKind(item), topicID, actorUserID, in.Fields); err != nil {
			return Topic{}, err
		}
	}
	if _, err := tx.Exec(ctx, `
		UPDATE topics SET version = version + 1, updated_at = now()
		WHERE workspace_id = $1 AND id = $2`, workspaceID, topicID); err != nil {
		return Topic{}, v1.NewAPIError(v1.ErrInternal, nil)
	}
	updatedVersion := item.Version + 1
	details := map[string]any{}
	if in.Status != nil {
		details["status"] = *in.Status
	}
	if in.Mode != nil {
		details["mode"] = *in.Mode
	}
	if visibilityChanged {
		details["visibility"] = *in.Visibility
	}
	if in.Owner != nil {
		details["owner_kind"] = owner.Kind
		details["owner_id"] = owner.ID
	}
	if in.Participants != nil {
		details["participants"] = len(desired)
	}
	if in.Pinned != nil {
		details["pinned"] = *in.Pinned
	}
	if in.Archived != nil {
		details["archived"] = *in.Archived
	}
	s.audit(ctx, tx, workspaceID, actor, "topic.updated", "topic", topicID, details, meta)
	if err := tx.Commit(ctx); err != nil {
		return Topic{}, v1.NewAPIError(v1.ErrInternal, nil)
	}
	if statusChanged {
		if err := s.NotifySubtopicStatus(ctx, workspaceID, topicID, *in.Status, updatedVersion); err != nil {
			s.log.Error("subtopic_status_notice_failed", "error", err,
				"workspace_id", workspaceID, "topic_id", topicID)
		}
	}
	s.emitSilenceIfNeeded(ctx, workspaceID, topicID)
	return s.Get(ctx, workspaceID, topicID, actorUserID)
}

// updateVisibilityTree updates visibility for the whole subtree in the same transaction.
// The caller holds the root row lock: concurrent subtopic creation locks the parent first,
// so no subtopic keeps the old visibility.
func (s *Service) updateVisibilityTree(ctx context.Context, tx pgx.Tx, workspaceID, topicID, visibility string) error {
	var affected int
	err := tx.QueryRow(ctx, `
		WITH RECURSIVE tree AS (
			SELECT id FROM topics
			WHERE workspace_id = $1 AND id = $2 AND deleted_at IS NULL
			UNION ALL
			SELECT child.id FROM topics child
			JOIN tree ON child.parent_topic_id = tree.id
			WHERE child.workspace_id = $1 AND child.deleted_at IS NULL
		)
		, updated AS (
			UPDATE topics SET visibility = $3,
			       version = version + CASE WHEN id = $2 THEN 0 ELSE 1 END,
			       updated_at = now()
			WHERE workspace_id = $1 AND id IN (SELECT id FROM tree)
			RETURNING id
		)
		SELECT count(*) FROM updated`, workspaceID, topicID, visibility).Scan(&affected)
	if err != nil {
		return v1.NewAPIError(v1.ErrInternal, nil)
	}
	if affected == 0 {
		return v1.NewAPIError(v1.ErrNotFound, nil)
	}
	return nil
}

// CreateSubtopic creates a subtopic: the creator must specify owner and participants;
// visibility and project are inherited from the parent.
func (s *Service) CreateSubtopic(ctx context.Context, workspaceID, parentID string, actor Actor, in SubtopicInput, meta RequestMeta) (Topic, error) {
	actorUserID, err := s.authorizeActor(ctx, s.pool, workspaceID, actor, v1.PermSubtopicCreate)
	if err != nil {
		return Topic{}, err
	}
	if err := normalizeSubtopicInput(&in); err != nil {
		return Topic{}, err
	}
	if in.Title == "" {
		in.Title = s.generateTopicTitle(ctx, strings.TrimSpace(in.Background+"\n"+in.FirstMessage.Body))
	}

	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return Topic{}, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	parent, err := s.loadTopic(ctx, tx, workspaceID, parentID, true)
	if err != nil {
		return Topic{}, err
	}
	if err := s.authorizeActorVisible(ctx, tx, parent, actor, actorUserID); err != nil {
		return Topic{}, err
	}
	if err := s.requireAgentParticipant(ctx, tx, parent, actor); err != nil {
		return Topic{}, err
	}
	normalized, err := s.normalizeParticipants(ctx, tx, workspaceID, actorUserID, in.Owner, in.Participants, true)
	if err != nil {
		return Topic{}, err
	}
	mode := parent.Mode
	if in.Mode != "" {
		mode = in.Mode
	}
	var topicID string
	err = tx.QueryRow(ctx, `
		INSERT INTO topics (
			workspace_id, parent_topic_id, title, visibility, mode, owner_kind, owner_id,
			project_id, background, created_by, creator_kind, creator_id
		) VALUES ($1,$2,$3,$4,$5,$6,$7,NULLIF($8,'')::uuid,$9,$10,$11,$12)
		RETURNING id::text`,
		workspaceID, parentID, in.Title, parent.Visibility, mode, in.Owner.Kind, in.Owner.ID,
		parent.ProjectID, in.Background, actorUserID, authorKind(actor), actor.ID).Scan(&topicID)
	if err != nil {
		return Topic{}, v1.NewAPIError(v1.ErrInternal, nil)
	}
	item, err := s.loadTopic(ctx, tx, workspaceID, topicID, true)
	if err != nil {
		return Topic{}, err
	}
	if err := s.applyParticipants(ctx, tx, item, actorUserID, normalized, in.Owner); err != nil {
		return Topic{}, err
	}
	if len(in.Fields) > 0 {
		if err := s.fields.SetValues(ctx, tx, workspaceID, "subtopic", topicID, actorUserID, in.Fields); err != nil {
			return Topic{}, err
		}
	}
	if actor.Kind == "agent" {
		in.FirstMessage.Mentions, err = s.mergeBodyMentions(ctx, tx, item, in.FirstMessage.Body, in.FirstMessage.Mentions)
		if err != nil {
			return Topic{}, err
		}
	}
	if err := s.validateMentions(ctx, tx, item, in.FirstMessage.Mentions); err != nil {
		return Topic{}, err
	}
	result, err := s.startMessageTx(ctx, tx, &item, messageDraft{
		AuthorKind: authorKind(actor), AuthorID: authorID(actor), CausedBy: actorUserID,
		BodyFormat: in.FirstMessage.BodyFormat, Body: in.FirstMessage.Body, Blocks: in.FirstMessage.Blocks,
		Mentions: in.FirstMessage.Mentions, AttachmentIDs: in.FirstMessage.AttachmentIDs,
		BodyRefs:        in.FirstMessage.BodyRefs,
		Meta:            in.FirstMessage.Meta,
		ClientMessageID: in.FirstMessage.ClientMessageID, Trigger: false, Draft: true,
	})
	if err != nil {
		return Topic{}, err
	}
	s.audit(ctx, tx, workspaceID, actor, "topic.subtopic_created", "topic", topicID, map[string]any{
		"parent_topic_id": parentID, "visibility": parent.Visibility, "mode": mode,
	}, meta)
	if err := tx.Commit(ctx); err != nil {
		return Topic{}, v1.NewAPIError(v1.ErrInternal, nil)
	}
	s.emitMessageEvents(ctx, item, result, "", meta)
	s.emitSilenceIfNeeded(ctx, workspaceID, topicID)
	return s.Get(ctx, workspaceID, topicID, actorUserID)
}

// PostConclusion posts a subtopic's explicit conclusion and current status to the parent;
// parent participants can read it under the parent's scope. The child text is not copied,
// only this conclusion is posted.
func (s *Service) PostConclusion(ctx context.Context, workspaceID, childID string, actor Actor, in ConclusionInput, meta RequestMeta) (Message, error) {
	actorUserID, err := s.authorizeActor(ctx, s.pool, workspaceID, actor, v1.PermTopicMessage)
	if err != nil {
		return Message{}, err
	}
	in.Body = strings.TrimSpace(in.Body)
	if in.Body == "" {
		return Message{}, invalid("body", "body_required")
	}
	if utf8.RuneCountInString(in.Body) > maxConclusion {
		return Message{}, invalid("body", "body_too_long")
	}

	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return Message{}, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	child, err := s.loadTopic(ctx, tx, workspaceID, childID, false)
	if err != nil {
		return Message{}, err
	}
	if err := s.authorizeActorVisible(ctx, tx, child, actor, actorUserID); err != nil {
		return Message{}, err
	}
	kind, participantID := participantIsAgent(actor, actorUserID)
	ok, err := isParticipant(ctx, tx, workspaceID, childID, kind, participantID)
	if err != nil {
		return Message{}, err
	}
	if !ok {
		return Message{}, v1.NewAPIError(v1.ErrForbidden, map[string]any{"reason": "not_participant"})
	}
	if child.ParentTopicID == "" {
		return Message{}, invalid("topic_id", "not_a_subtopic")
	}
	parent, err := s.loadTopic(ctx, tx, workspaceID, child.ParentTopicID, true)
	if err != nil {
		return Message{}, err
	}
	if err := s.authorizeActorVisible(ctx, tx, parent, actor, actorUserID); err != nil {
		return Message{}, v1.NewAPIError(v1.ErrForbidden, map[string]any{"reason": "parent_topic_not_visible"})
	}
	result, err := s.startMessageTx(ctx, tx, &parent, messageDraft{
		AuthorKind: "system", AuthorID: "system", CausedBy: actorUserID,
		BodyFormat: "markdown", Body: in.Body,
		Meta: map[string]any{
			"type": "conclusion", "child_topic_id": childID, "child_status": child.Status,
		},
		Trigger: false,
	})
	if err != nil {
		return Message{}, err
	}
	if _, err := tx.Exec(ctx, `
		INSERT INTO topic_conclusions (
			workspace_id, parent_topic_id, child_topic_id, body, child_status, message_id, created_by
		) VALUES ($1,$2,$3,$4,$5,$6,$7)`,
		workspaceID, parent.ID, childID, in.Body, child.Status, result.Message.ID, actorUserID); err != nil {
		return Message{}, v1.NewAPIError(v1.ErrInternal, nil)
	}
	s.audit(ctx, tx, workspaceID, actor, "topic.conclusion_posted", "topic", parent.ID, map[string]any{
		"child_topic_id": childID, "child_status": child.Status,
	}, meta)
	if err := tx.Commit(ctx); err != nil {
		return Message{}, v1.NewAPIError(v1.ErrInternal, nil)
	}
	s.emitMessageEvents(ctx, parent, result, "", meta)
	s.emitSilenceIfNeeded(ctx, workspaceID, parent.ID)
	return result.Message, nil
}

// CanViewTopic reports whether the user can currently view the topic; reused for run visibility
// and file downloads.
func (s *Service) CanViewTopic(ctx context.Context, workspaceID, topicID, userID string) (bool, error) {
	if userID == "" {
		return false, nil
	}
	item, err := s.loadTopic(ctx, s.pool, workspaceID, topicID, false)
	if err != nil {
		var apiErr v1.APIError
		if errors.As(err, &apiErr) && apiErr.Code == v1.ErrNotFound {
			return false, nil
		}
		return false, err
	}
	role, err := memberRole(ctx, s.pool, workspaceID, userID)
	if err != nil {
		return false, err
	}
	if role == "" {
		return false, nil
	}
	if item.Visibility == "public" {
		return true, nil
	}
	return isParticipant(ctx, s.pool, workspaceID, topicID, "user", userID)
}

// CanAccessFile reports whether the user can access a file: workspace files not referenced by any
// topic follow the file's own permissions; once referenced by a private topic, only members who can
// view that topic may download it, preventing leaks through generic file links.
func (s *Service) CanAccessFile(ctx context.Context, workspaceID, fileID, userID string) (bool, error) {
	role, err := memberRole(ctx, s.pool, workspaceID, userID)
	if err != nil {
		return false, err
	}
	if role == "" {
		return false, nil
	}
	var total, visible int
	err = s.pool.QueryRow(ctx, `
		SELECT count(*), count(*) FILTER (WHERE
			t.visibility = 'public' OR EXISTS (
				SELECT 1 FROM topic_participants p
				WHERE p.workspace_id = t.workspace_id AND p.topic_id = t.id
				  AND p.participant_kind = 'user' AND p.participant_id = $3 AND p.removed_at IS NULL))
		FROM topic_message_attachments a
		JOIN topic_messages m ON m.id = a.message_id AND m.workspace_id = a.workspace_id
		JOIN topics t ON t.id = m.topic_id AND t.workspace_id = m.workspace_id AND t.deleted_at IS NULL
		WHERE a.workspace_id = $1 AND a.file_id = $2 AND a.status = 'attached'`,
		workspaceID, fileID, userID).Scan(&total, &visible)
	if err != nil {
		return false, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	if total == 0 {
		return true, nil
	}
	return visible > 0, nil
}

// RunTopicResolver is implemented by persistent run data: run to topic ownership.
// When not wired up, run visibility is always false rather than approximating "initiator only".
type RunTopicResolver interface {
	TopicForRun(ctx context.Context, workspaceID, runID string) (topicID string, ok bool, err error)
}

// RunVisibility adapts topic visibility to single-run privilege approval (agent.RunVisibility).
type RunVisibility struct {
	service *Service
	runs    RunTopicResolver
}

// NewRunVisibility builds the run visibility adapter; runs must be backed by the real run table.
func (s *Service) NewRunVisibility(runs RunTopicResolver) *RunVisibility {
	return &RunVisibility{service: s, runs: runs}
}

// Visible implements agent.RunVisibility.
func (v *RunVisibility) Visible(ctx context.Context, workspaceID, runID, userID string) (bool, error) {
	if v == nil || v.service == nil || v.runs == nil {
		return false, nil
	}
	topicID, ok, err := v.runs.TopicForRun(ctx, workspaceID, runID)
	if err != nil {
		return false, err
	}
	if !ok || topicID == "" {
		return false, nil
	}
	return v.service.CanViewTopic(ctx, workspaceID, topicID, userID)
}

// requireManageableProject verifies the project exists, is active when allowArchived is false,
// and can be managed by actorUserID (project creator or workspace admin/superadmin).
func (s *Service) requireManageableProject(ctx context.Context, q rowQuerier, workspaceID, projectID, actorUserID string, allowArchived bool) error {
	if _, err := uuid.Parse(projectID); err != nil {
		return invalid("project_id", "invalid_uuid")
	}
	var createdBy, role string
	var archived bool
	err := q.QueryRow(ctx, `
		SELECT p.created_by::text, (p.archived_at IS NOT NULL), m.role
		FROM projects p
		JOIN workspace_members m ON m.workspace_id = p.workspace_id AND m.user_id = $3 AND m.removed_at IS NULL
		WHERE p.workspace_id = $1 AND p.id = $2 AND p.deleted_at IS NULL`,
		workspaceID, projectID, actorUserID).Scan(&createdBy, &archived, &role)
	if errors.Is(err, pgx.ErrNoRows) {
		return invalid("project_id", "project_not_found")
	}
	if err != nil {
		return v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	if !allowArchived && archived {
		return v1.NewAPIError(v1.ErrConflict, map[string]any{"reason": "project_archived", "project_id": projectID})
	}
	if createdBy != actorUserID && role != "admin" && role != "superadmin" {
		return v1.NewAPIError(v1.ErrForbidden, map[string]any{"reason": "not_project_manager", "project_id": projectID})
	}
	return nil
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

func normalizeCreateInput(in *CreateInput) error {
	in.Title = strings.TrimSpace(in.Title)
	if in.Title != "" && utf8.RuneCountInString(in.Title) > maxTitleRunes {
		return invalid("title", "title_too_long")
	}
	if !visibilityValues[in.Visibility] {
		return invalid("visibility", "invalid_visibility")
	}
	if !modeValues[in.Mode] {
		return invalid("mode", "invalid_mode")
	}
	if in.ProjectID != "" {
		if _, err := uuid.Parse(in.ProjectID); err != nil {
			return invalid("project_id", "invalid_uuid")
		}
	}
	if in.GroupID != "" {
		if _, err := uuid.Parse(in.GroupID); err != nil {
			return invalid("group_id", "invalid_uuid")
		}
	}
	return normalizeMessageInput(&in.FirstMessage)
}

func normalizeSubtopicInput(in *SubtopicInput) error {
	in.Title = strings.TrimSpace(in.Title)
	if in.Title != "" && utf8.RuneCountInString(in.Title) > maxTitleRunes {
		return invalid("title", "title_too_long")
	}
	if in.Mode != "" && !modeValues[in.Mode] {
		return invalid("mode", "invalid_mode")
	}
	if in.Owner.Kind == "" || in.Owner.ID == "" {
		return invalid("owner", "owner_required")
	}
	in.Background = strings.TrimSpace(in.Background)
	if utf8.RuneCountInString(in.Background) > maxBackground {
		return invalid("background", "background_too_long")
	}
	return normalizeMessageInput(&in.FirstMessage)
}

func normalizeMessageInput(in *MessageInput) error {
	in.BodyFormat = strings.TrimSpace(in.BodyFormat)
	if in.BodyFormat == "" {
		in.BodyFormat = "markdown"
	}
	if !bodyFormats[in.BodyFormat] {
		return invalid("body_format", "invalid_body_format")
	}
	in.Body = strings.TrimSpace(in.Body)
	if utf8.RuneCountInString(in.Body) > maxBodyRunes {
		return invalid("body", "body_too_long")
	}
	in.Mentions = dedupeStrings(in.Mentions)
	if len(in.Mentions) > maxMentions {
		return invalid("mentions", "too_many_mentions")
	}
	// Attachment references in the body are equivalent to explicit attachment_ids: merge them in
	// first, so the message carries file metadata and the frontend can render images or file chips in place.
	in.BodyRefs = bodyAttachmentRefs(in.Body)
	explicit := map[string]bool{}
	for _, id := range in.AttachmentIDs {
		explicit[id] = true
	}
	for _, id := range in.BodyRefs {
		if !explicit[id] {
			in.AttachmentIDs = append(in.AttachmentIDs, id)
		}
	}
	in.AttachmentIDs = dedupeStrings(in.AttachmentIDs)
	if len(in.AttachmentIDs) > maxAttachments {
		return invalid("attachment_ids", "too_many_attachments")
	}
	in.ClientMessageID = strings.TrimSpace(in.ClientMessageID)
	if len(in.ClientMessageID) > 128 || hasControlChars(in.ClientMessageID) {
		return invalid("client_message_id", "invalid_client_message_id")
	}
	in.DeliveryMode = strings.TrimSpace(in.DeliveryMode)
	switch in.DeliveryMode {
	case "", "queue", "interrupt":
	default:
		return invalid("delivery_mode", "invalid_delivery_mode")
	}
	normalizedBlocks, err := NormalizeBlocks(in.Blocks)
	if err != nil {
		return err
	}
	in.Blocks = normalizedBlocks
	if in.BodyFormat == "attachment_only" && len(in.AttachmentIDs) == 0 {
		return invalid("body_format", "attachments_required")
	}
	if in.Body == "" && len(in.AttachmentIDs) == 0 && len(in.Blocks) == 0 {
		return invalid("body", "body_required")
	}
	return nil
}

// attachmentScheme is the address prefix for referencing uploaded files in the body;
// an internal scheme like `mention:`.
const attachmentScheme = "attachment:"

// attachmentRefPattern matches body references to uploaded files: `![image](attachment:<file_id>)`
// or `[file](attachment:<file_id>)`. Like `mention:`, it is an internal scheme that accepts
// only file IDs, not executor paths or external links.
var attachmentRefPattern = regexp.MustCompile(attachmentScheme + `([0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12})`)

// bodyAttachmentRefs returns file IDs referenced in the body in order of appearance (lowercased, deduplicated).
func bodyAttachmentRefs(body string) []string {
	if body == "" {
		return nil
	}
	matches := attachmentRefPattern.FindAllStringSubmatch(body, -1)
	out := make([]string, 0, len(matches))
	seen := map[string]bool{}
	for _, match := range matches {
		id := strings.ToLower(match[1])
		if seen[id] {
			continue
		}
		seen[id] = true
		out = append(out, id)
	}
	return out
}

func normalizeUpdateInput(in *UpdateInput) error {
	if in.Title != nil {
		value := strings.TrimSpace(*in.Title)
		if value == "" {
			return invalid("title", "title_required")
		}
		if utf8.RuneCountInString(value) > maxTitleRunes {
			return invalid("title", "title_too_long")
		}
		in.Title = &value
	}
	if in.Status != nil && !statusValues[*in.Status] {
		return invalid("status", "invalid_status")
	}
	if in.Mode != nil && !modeValues[*in.Mode] {
		return invalid("mode", "invalid_mode")
	}
	if in.Visibility != nil && !visibilityValues[*in.Visibility] {
		return invalid("visibility", "invalid_visibility")
	}
	if in.Owner != nil {
		if !participantKinds[in.Owner.Kind] {
			return invalid("owner", "invalid_participant_kind")
		}
		if _, err := uuid.Parse(in.Owner.ID); err != nil {
			return invalid("owner", "invalid_participant_id")
		}
	}
	if in.ProjectID != nil && *in.ProjectID != "" {
		if _, err := uuid.Parse(*in.ProjectID); err != nil {
			return invalid("project_id", "invalid_uuid")
		}
	}
	return nil
}

func hasFieldValues(values map[string]json.RawMessage) bool {
	for _, value := range values {
		if len(value) > 0 {
			return true
		}
	}
	return false
}

func authorKind(actor Actor) string {
	if actor.Kind == "agent" {
		return "agent"
	}
	return "user"
}

func authorID(actor Actor) string {
	if actor.Kind == "agent" {
		return actor.ID
	}
	return actor.ID
}

func derefString(value *string) string {
	if value == nil {
		return ""
	}
	return *value
}

// renderTopicRow renders a database row as an API topic; group info comes from the creation-time
// snapshot, not the group's latest config.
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

func scanTopicWithParticipants(row pgx.Row) (topicRow, []Participant, error) {
	var item topicRow
	var raw, rulesRaw []byte
	err := row.Scan(
		&item.ID, &item.WorkspaceID, &item.ParentTopicID, &item.Kind, &item.Title, &item.Visibility, &item.Mode,
		&item.Status, &item.OwnerKind, &item.OwnerID, &item.ProjectID, &item.GroupID, &item.GroupName,
		&item.GroupPrompt, &item.GroupFirstHandlerID, &rulesRaw, &item.GroupRoster,
		&item.Background, &item.CreatorKind, &item.CreatorID, &item.StartedAt, &item.StartedBy,
		&item.Hidden, &item.CreatedBy, &item.CreatedAt, &item.UpdatedAt,
		&item.PinnedAt, &item.ArchivedAt, &item.Version,
		&item.LastMessageSequence, &raw,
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

func (s *Service) renderTopic(_ context.Context, item topicRow, participants []Participant) (Topic, error) {
	return s.renderTopicRow(item, participants), nil
}

// visibleSubtopics returns only subtopics visible to the caller; invisible ones are counted only
// in subtopic_progress.
func (s *Service) visibleSubtopics(ctx context.Context, q interface {
	Query(context.Context, string, ...any) (pgx.Rows, error)
}, parent topicRow, viewerID string) ([]SubtopicSummary, error) {
	rows, err := q.Query(ctx, `
		SELECT c.id::text, c.title, c.visibility, c.status, c.mode, c.owner_kind, c.owner_id::text,
		       coalesce(u.display_name, a.name, ''), coalesce(u.avatar, a.avatar, ''), c.started_at, c.created_at
		FROM topics c
		LEFT JOIN users u ON c.owner_kind = 'user' AND u.id = c.owner_id
		LEFT JOIN agents a ON c.owner_kind = 'agent' AND a.id = c.owner_id
		WHERE c.workspace_id = $1 AND c.parent_topic_id = $2 AND c.deleted_at IS NULL
		  AND NOT c.hidden
		  AND (c.visibility = 'public' OR EXISTS (
			SELECT 1 FROM topic_participants p
			WHERE p.workspace_id = c.workspace_id AND p.topic_id = c.id
			  AND p.participant_kind = 'user' AND p.participant_id = $3 AND p.removed_at IS NULL))
		ORDER BY c.created_at, c.id`, parent.WorkspaceID, parent.ID, viewerID)
	if err != nil {
		return nil, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	defer rows.Close()
	out := make([]SubtopicSummary, 0)
	for rows.Next() {
		var item SubtopicSummary
		if err := rows.Scan(&item.ID, &item.Title, &item.Visibility, &item.Status, &item.Mode,
			&item.Owner.Kind, &item.Owner.ID, &item.Owner.Name, &item.Owner.Avatar, &item.StartedAt, &item.CreatedAt); err != nil {
			return nil, v1.NewAPIError(v1.ErrInternal, nil)
		}
		item.CreatedAt = item.CreatedAt.UTC()
		out = append(out, item)
	}
	if err := rows.Err(); err != nil {
		return nil, v1.NewAPIError(v1.ErrInternal, nil)
	}
	return out, nil
}

func (s *Service) subtopicProgress(ctx context.Context, q rowQuerier, workspaceID, topicID string) (*SubtopicProgress, error) {
	var progress SubtopicProgress
	err := q.QueryRow(ctx, `
		SELECT count(*),
		       count(*) FILTER (WHERE status = 'todo'),
		       count(*) FILTER (WHERE status = 'in_progress'),
		       count(*) FILTER (WHERE status = 'awaiting_feedback'),
		       count(*) FILTER (WHERE status = 'done'),
		       count(*) FILTER (WHERE status = 'cancelled')
		FROM topics
		WHERE workspace_id = $1 AND parent_topic_id = $2 AND deleted_at IS NULL`,
		workspaceID, topicID).Scan(&progress.Total, &progress.Todo, &progress.InProgress,
		&progress.AwaitingFeedback, &progress.Done, &progress.Cancelled)
	if err != nil {
		return nil, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	if progress.Total == 0 {
		return nil, nil
	}
	return &progress, nil
}

// visibleSubtopicsByParent batch-loads visible subtopic summaries for a page of parent topics.
func (s *Service) visibleSubtopicsByParent(ctx context.Context, workspaceID string, parentIDs []string, viewerID string) (map[string][]SubtopicSummary, error) {
	out := make(map[string][]SubtopicSummary, len(parentIDs))
	if len(parentIDs) == 0 {
		return out, nil
	}
	rows, err := s.pool.Query(ctx, `
		SELECT c.parent_topic_id::text, c.id::text, c.title, c.visibility, c.status, c.mode,
		       c.owner_kind, c.owner_id::text,
		       coalesce(u.display_name, a.name, ''), coalesce(u.avatar, a.avatar, ''),
		       c.started_at, c.created_at
		FROM topics c
		LEFT JOIN users u ON c.owner_kind = 'user' AND u.id = c.owner_id
		LEFT JOIN agents a ON c.owner_kind = 'agent' AND a.id = c.owner_id
		WHERE c.workspace_id = $1 AND c.parent_topic_id = ANY($2::uuid[]) AND c.deleted_at IS NULL
		  AND NOT c.hidden
		  AND (c.visibility = 'public' OR EXISTS (
			SELECT 1 FROM topic_participants p
			WHERE p.workspace_id = c.workspace_id AND p.topic_id = c.id
			  AND p.participant_kind = 'user' AND p.participant_id = $3 AND p.removed_at IS NULL))
		ORDER BY c.parent_topic_id, c.created_at, c.id`, workspaceID, parentIDs, viewerID)
	if err != nil {
		return nil, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	defer rows.Close()
	for rows.Next() {
		var parentID string
		var item SubtopicSummary
		if err := rows.Scan(&parentID, &item.ID, &item.Title, &item.Visibility, &item.Status, &item.Mode,
			&item.Owner.Kind, &item.Owner.ID, &item.Owner.Name, &item.Owner.Avatar, &item.StartedAt, &item.CreatedAt); err != nil {
			return nil, v1.NewAPIError(v1.ErrInternal, nil)
		}
		item.CreatedAt = item.CreatedAt.UTC()
		out[parentID] = append(out[parentID], item)
	}
	if err := rows.Err(); err != nil {
		return nil, v1.NewAPIError(v1.ErrInternal, nil)
	}
	return out, nil
}

// subtopicProgressByParent batch-loads subtopic status counts for a page of parent topics.
func (s *Service) subtopicProgressByParent(ctx context.Context, workspaceID string, parentIDs []string) (map[string]SubtopicProgress, error) {
	out := make(map[string]SubtopicProgress, len(parentIDs))
	if len(parentIDs) == 0 {
		return out, nil
	}
	rows, err := s.pool.Query(ctx, `
		SELECT parent_topic_id::text,
		       count(*),
		       count(*) FILTER (WHERE status = 'todo'),
		       count(*) FILTER (WHERE status = 'in_progress'),
		       count(*) FILTER (WHERE status = 'awaiting_feedback'),
		       count(*) FILTER (WHERE status = 'done'),
		       count(*) FILTER (WHERE status = 'cancelled')
		FROM topics
		WHERE workspace_id = $1 AND parent_topic_id = ANY($2::uuid[]) AND deleted_at IS NULL
		GROUP BY parent_topic_id`, workspaceID, parentIDs)
	if err != nil {
		return nil, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	defer rows.Close()
	for rows.Next() {
		var parentID string
		var progress SubtopicProgress
		if err := rows.Scan(&parentID, &progress.Total, &progress.Todo, &progress.InProgress,
			&progress.AwaitingFeedback, &progress.Done, &progress.Cancelled); err != nil {
			return nil, v1.NewAPIError(v1.ErrInternal, nil)
		}
		if progress.Total > 0 {
			out[parentID] = progress
		}
	}
	if err := rows.Err(); err != nil {
		return nil, v1.NewAPIError(v1.ErrInternal, nil)
	}
	return out, nil
}
