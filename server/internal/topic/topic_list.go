package topic

import (
	"context"
	"encoding/json"
	"strings"

	"github.com/google/uuid"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/server/internal/sqlkit"
)

// ListOptions holds topic filter criteria.
type ListOptions struct {
	Query            string
	Kind             string
	Status           string
	Visibility       string
	Archived         *bool
	ProjectID        string
	ParticipantID    string
	Running          bool
	ParentTopicID    string
	IncludeSubtopics bool
	Limit            int
	Cursor           string
}

// List returns topics visible to viewerID (public or participant), paging by (pinned, created_at, id).
func (s *Service) List(ctx context.Context, workspaceID, viewerID string, opts ListOptions) (TopicList, error) {
	if err := requireMember(ctx, s.pool, workspaceID, viewerID); err != nil {
		return TopicList{}, err
	}
	opts.Limit = sqlkit.ClampLimit(opts.Limit, 50, 200)

	w := sqlkit.NewWhere().
		AndEq("t.workspace_id", workspaceID).
		And("t.deleted_at IS NULL").
		And("NOT t.hidden").
		And(`(t.visibility = 'public' OR EXISTS (
			SELECT 1 FROM topic_participants me
			WHERE me.workspace_id = t.workspace_id AND me.topic_id = t.id
			  AND me.participant_kind = 'user' AND me.participant_id = ? AND me.removed_at IS NULL))`, viewerID)

	switch strings.TrimSpace(opts.Kind) {
	case "", KindStandard:
		w.And("t.kind = 'standard'")
	case KindBotHome:
		w.And("t.kind = 'bot_home'")
	case KindProjectLead:
		w.And("t.kind = 'project_lead'")
	case KindProjectTask:
		w.And("t.kind = 'project_task'")
	case "all":
	default:
		return TopicList{}, invalid("kind", "invalid_kind")
	}
	if opts.ParentTopicID != "" {
		if _, err := uuid.Parse(opts.ParentTopicID); err != nil {
			return TopicList{}, invalid("parent_topic_id", "invalid_uuid")
		}
		w.AndEq("t.parent_topic_id", opts.ParentTopicID)
	} else if !opts.IncludeSubtopics {
		w.And("t.parent_topic_id IS NULL")
	}
	for _, token := range strings.Fields(opts.Query) {
		arg := w.AddArg("%" + token + "%")
		w.And("(t.title ILIKE " + arg + " OR t.id::text ILIKE " + arg + ")")
	}
	if opts.Status != "" {
		if !statusValues[opts.Status] {
			return TopicList{}, invalid("status", "invalid_status")
		}
		w.AndEq("t.status", opts.Status)
	}
	if opts.Visibility != "" {
		if !visibilityValues[opts.Visibility] {
			return TopicList{}, invalid("visibility", "invalid_visibility")
		}
		w.AndEq("t.visibility", opts.Visibility)
	}
	if opts.Archived != nil {
		if *opts.Archived {
			w.And("t.archived_at IS NOT NULL")
		} else {
			w.And("t.archived_at IS NULL")
		}
	}
	if opts.ProjectID != "" {
		if _, err := uuid.Parse(opts.ProjectID); err != nil {
			return TopicList{}, invalid("project_id", "invalid_uuid")
		}
		w.AndEq("t.project_id", opts.ProjectID)
	}
	if opts.ParticipantID != "" {
		if _, err := uuid.Parse(opts.ParticipantID); err != nil {
			return TopicList{}, invalid("participant_id", "invalid_uuid")
		}
		w.And(`EXISTS (
			SELECT 1 FROM topic_participants tp
			WHERE tp.workspace_id = t.workspace_id AND tp.topic_id = t.id
			  AND tp.participant_id = ? AND tp.removed_at IS NULL)`, opts.ParticipantID)
	}
	if opts.Running {
		w.And(`EXISTS (
			SELECT 1 FROM runs r
			WHERE r.workspace_id = t.workspace_id AND r.topic_id = t.id
			  AND r.state IN ('leased', 'running'))`)
	}
	if opts.Cursor != "" {
		pinned, createdAt, id, err := decodeCursor(opts.Cursor)
		if err != nil {
			return TopicList{}, err
		}
		w.And("((t.pinned_at IS NOT NULL), t.created_at, t.id) < (?, ?, ?)", pinned, createdAt, id)
	}
	limitArg := w.AddArg(opts.Limit + 1)
	query := `SELECT ` + topicColumns + `,
		coalesce((
			SELECT json_agg(json_build_object(
				'kind', p.participant_kind, 'id', p.participant_id::text,
				'role', p.role, 'name', coalesce(u.display_name, a.name, ''),
				'avatar', coalesce(u.avatar, a.avatar, ''),
				'is_bot', coalesce(ab.enabled, false),
				'is_direct_model', coalesce(a.kind = 'direct_model', false))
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
		` + w.Clause() + `
		ORDER BY (t.pinned_at IS NOT NULL) DESC, t.created_at DESC, t.id DESC
		LIMIT ` + limitArg

	type listEntry struct {
		row   topicRow
		topic Topic
	}
	entries, err := sqlkit.QueryAllCap(ctx, s.pool, opts.Limit+1, query,
		func(sc sqlkit.Scanner) (listEntry, error) {
			row, participants, err := scanTopicWithParticipants(sc)
			if err != nil {
				return listEntry{}, err
			}
			return listEntry{row: row, topic: s.renderTopicRow(row, participants)}, nil
		}, w.Args()...)
	if err != nil {
		return TopicList{}, mapDBErr(err, v1.ErrUnavailable)
	}

	pageEntries, hasMore := sqlkit.TrimPage(entries, opts.Limit)
	page := make([]Topic, len(pageEntries))
	pageRows := make([]topicRow, len(pageEntries))
	for i, entry := range pageEntries {
		page[i] = entry.topic
		pageRows[i] = entry.row
	}
	if err := s.hydrateDirectModels(ctx, workspaceID, pageRows, page); err != nil {
		return TopicList{}, err
	}
	result := TopicList{Items: page, HasMore: hasMore}
	if hasMore {
		last := page[len(page)-1]
		result.NextCursor = encodeCursor(last.PinnedAt != nil, last.CreatedAt, last.ID)
	}
	ids := make([]string, len(result.Items))
	for i, item := range result.Items {
		ids[i] = item.ID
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
	for i := range result.Items {
		topicID := result.Items[i].ID
		if preview, ok := previews[topicID]; ok {
			result.Items[i].LastMessage = &preview
		}
		if subs, ok := subtopicsByParent[topicID]; ok {
			result.Items[i].Subtopics = subs
		}
		if progress, ok := progressByParent[topicID]; ok {
			copyProgress := progress
			result.Items[i].SubtopicProgress = &copyProgress
		}
	}
	return result, nil
}

// visibleSubtopicsByParent batch-loads visible subtopic summaries for parent topics.
func (s *Service) visibleSubtopicsByParent(ctx context.Context, workspaceID string, parentIDs []string, viewerID string) (map[string][]SubtopicSummary, error) {
	if len(parentIDs) == 0 {
		return map[string][]SubtopicSummary{}, nil
	}
	out, err := sqlkit.QueryGrouped(ctx, s.pool, `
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
		ORDER BY c.parent_topic_id, c.created_at, c.id`,
		func(sc sqlkit.Scanner) (string, SubtopicSummary, error) {
			var parentID string
			var item SubtopicSummary
			if err := sc.Scan(&parentID, &item.ID, &item.Title, &item.Visibility, &item.Status, &item.Mode,
				&item.Owner.Kind, &item.Owner.ID, &item.Owner.Name, &item.Owner.Avatar, &item.StartedAt, &item.CreatedAt); err != nil {
				return "", SubtopicSummary{}, err
			}
			item.CreatedAt = item.CreatedAt.UTC()
			return parentID, item, nil
		}, workspaceID, parentIDs, viewerID)
	if err != nil {
		return nil, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	return out, nil
}

// subtopicProgressByParent batch-loads subtopic status counts for parent topics.
func (s *Service) subtopicProgressByParent(ctx context.Context, workspaceID string, parentIDs []string) (map[string]SubtopicProgress, error) {
	if len(parentIDs) == 0 {
		return map[string]SubtopicProgress{}, nil
	}
	out, err := sqlkit.QueryMap(ctx, s.pool, `
		SELECT parent_topic_id::text,
		       count(*),
		       count(*) FILTER (WHERE status = 'todo'),
		       count(*) FILTER (WHERE status = 'in_progress'),
		       count(*) FILTER (WHERE status = 'awaiting_feedback'),
		       count(*) FILTER (WHERE status = 'done'),
		       count(*) FILTER (WHERE status = 'cancelled')
		FROM topics
		WHERE workspace_id = $1 AND parent_topic_id = ANY($2::uuid[]) AND deleted_at IS NULL
		GROUP BY parent_topic_id`,
		func(sc sqlkit.Scanner) (string, SubtopicProgress, error) {
			var parentID string
			var progress SubtopicProgress
			err := sc.Scan(&parentID, &progress.Total, &progress.Todo, &progress.InProgress,
				&progress.AwaitingFeedback, &progress.Done, &progress.Cancelled)
			return parentID, progress, err
		}, workspaceID, parentIDs)
	if err != nil {
		return nil, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	for id, progress := range out {
		if progress.Total == 0 {
			delete(out, id)
		}
	}
	return out, nil
}

// lastMessages batch-loads the newest message preview for each topic ID.
func (s *Service) lastMessages(ctx context.Context, workspaceID string, topicIDs []string) (map[string]LastMessage, error) {
	if len(topicIDs) == 0 {
		return map[string]LastMessage{}, nil
	}
	out, err := sqlkit.QueryMap(ctx, s.pool, `
		SELECT DISTINCT ON (m.topic_id)
		       m.topic_id::text, m.author_kind, m.author_id,
		       coalesce(u.display_name, a.name, ''), m.body_format,
		       left(regexp_replace(m.body, '[[:space:]]+', ' ', 'g'), 200),
		       m.blocks,
		       (SELECT count(*) FROM topic_message_attachments f
		         WHERE f.workspace_id = m.workspace_id AND f.message_id = m.id AND f.status = 'attached'),
		       m.sequence, m.created_at
		FROM topic_messages m
		LEFT JOIN users u ON m.author_kind = 'user' AND u.id::text = m.author_id
		LEFT JOIN agents a ON m.author_kind = 'agent' AND a.id::text = m.author_id
		WHERE m.workspace_id = $1 AND m.topic_id = ANY($2::uuid[]) AND m.withdrawn_at IS NULL
		ORDER BY m.topic_id, m.sequence DESC`,
		func(sc sqlkit.Scanner) (string, LastMessage, error) {
			var topicID string
			var item LastMessage
			var rawBlocks []byte
			if err := sc.Scan(&topicID, &item.Kind, &item.AuthorID, &item.AuthorName, &item.BodyFormat,
				&item.Excerpt, &rawBlocks, &item.Attachments, &item.Sequence, &item.CreatedAt); err != nil {
				return "", LastMessage{}, err
			}
			if strings.TrimSpace(item.Excerpt) == "" && len(rawBlocks) > 0 {
				var blocks []MessageBlock
				if json.Unmarshal(rawBlocks, &blocks) == nil && len(blocks) > 0 {
					item.Excerpt = SummarizeBlocksExcerpt(blocks)
				}
			}
			item.CreatedAt = item.CreatedAt.UTC()
			return topicID, item, nil
		}, workspaceID, topicIDs)
	if err != nil {
		return nil, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	return out, nil
}
