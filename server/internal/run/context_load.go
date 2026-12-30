package run

import (
	"context"
	"encoding/json"
	"strings"

	"github.com/podgents/podgents/server/internal/routing"
	"github.com/podgents/podgents/server/internal/sqlkit"
)

type topicPromptRow struct {
	Kind              string
	Title             string
	Visibility        string
	Mode              string
	Status            string
	ProjectID         string
	ProjectContext    string
	Background        string
	GroupName         string
	GroupPrompt       string
	GroupRoutingRules []routing.Rule
}

// promptParticipant is one member in the prompt so the agent knows who can be @ mentioned.
type promptParticipant struct {
	Kind          string
	ID            string
	Name          string
	Role          string
	Description   string
	IsBot         bool
	IsDirectModel bool
}

// promptRepository is one workspace repository registered from a daemon cache report.
type promptRepository struct {
	Name          string
	URL           string
	DefaultBranch string
}

// promptRepositoryList is the catalog slice shown in the prompt along with total usable entries.
type promptRepositoryList struct {
	Items []promptRepository
	Total int
}

const maxPromptRepositories = 8

func (s *Service) loadTopicPromptRow(ctx context.Context, q sqlkit.Querier, workspaceID, topicID string) (topicPromptRow, error) {
	var row topicPromptRow
	var rulesRaw []byte
	err := q.QueryRow(ctx, `
		SELECT kind, title, visibility, mode, status, coalesce(project_id::text, ''),
		       background, group_name, group_prompt, group_routing_rules
		FROM topics WHERE workspace_id = $1 AND id = $2 AND deleted_at IS NULL`,
		workspaceID, topicID,
	).Scan(&row.Kind, &row.Title, &row.Visibility, &row.Mode, &row.Status, &row.ProjectID,
		&row.Background, &row.GroupName, &row.GroupPrompt, &rulesRaw)
	if err != nil {
		return topicPromptRow{}, unavailable()
	}
	if len(rulesRaw) > 0 {
		if err := json.Unmarshal(rulesRaw, &row.GroupRoutingRules); err != nil {
			return topicPromptRow{}, unavailable()
		}
	}
	if row.GroupRoutingRules == nil {
		row.GroupRoutingRules = []routing.Rule{}
	}
	return row, nil
}

// loadPromptParticipants loads the topic's current members, excluding removed ones.
func (s *Service) loadPromptParticipants(ctx context.Context, q sqlkit.Querier, workspaceID, topicID string) ([]promptParticipant, error) {
	out, err := sqlkit.QueryAllCap(ctx, q, 8, `
		SELECT p.participant_kind, p.participant_id::text, p.role, coalesce(u.display_name, a.name, ''),
		       coalesce(a.description, ''), coalesce(ab.enabled, false), coalesce(a.kind = 'direct_model', false)
		FROM topic_participants p
		LEFT JOIN users u ON p.participant_kind = 'user' AND u.id = p.participant_id
		LEFT JOIN agents a ON p.participant_kind = 'agent' AND a.id = p.participant_id
		LEFT JOIN agent_bots ab
		  ON p.participant_kind = 'agent' AND ab.workspace_id = p.workspace_id
		 AND ab.agent_id = p.participant_id AND ab.enabled = true
		WHERE p.workspace_id = $1 AND p.topic_id = $2 AND p.removed_at IS NULL
		ORDER BY (p.role = 'owner') DESC, p.added_at`,
		func(sc sqlkit.Scanner) (promptParticipant, error) {
			var item promptParticipant
			err := sc.Scan(&item.Kind, &item.ID, &item.Role, &item.Name, &item.Description, &item.IsBot, &item.IsDirectModel)
			return item, err
		}, workspaceID, topicID)
	if err != nil {
		return nil, unavailable()
	}
	return out, nil
}

// loadPromptRepositories lists remote workspace repositories reported by daemons in deterministic order.
func (s *Service) loadPromptRepositories(ctx context.Context, q sqlkit.Querier, workspaceID string) (promptRepositoryList, error) {
	rows, err := q.Query(ctx, `
		SELECT name, url, default_branch FROM workspace_repos
		WHERE workspace_id = $1
		ORDER BY name, url`, workspaceID)
	if err != nil {
		return promptRepositoryList{}, unavailable()
	}
	defer rows.Close()
	out := promptRepositoryList{Items: make([]promptRepository, 0, 4)}
	for rows.Next() {
		var item promptRepository
		if err := rows.Scan(&item.Name, &item.URL, &item.DefaultBranch); err != nil {
			return promptRepositoryList{}, unavailable()
		}
		if !remoteRepositoryURL(item.URL) {
			continue
		}
		out.Total++
		if len(out.Items) < maxPromptRepositories {
			out.Items = append(out.Items, item)
		}
	}
	if err := rows.Err(); err != nil {
		return promptRepositoryList{}, unavailable()
	}
	return out, nil
}

// remoteRepositoryURL reports whether a catalog entry can be cloned from any machine.
func remoteRepositoryURL(value string) bool {
	value = strings.TrimSpace(value)
	if value == "" {
		return false
	}
	for _, prefix := range []string{"/", "./", "../", "~/", "file:", `\\`} {
		if strings.HasPrefix(value, prefix) {
			return false
		}
	}
	if len(value) > 2 && value[1] == ':' && (value[2] == '\\' || value[2] == '/') {
		return false
	}
	return true
}

const quotedIDExpr = `CASE WHEN m.meta->>'reply_to_message_id' ~* '^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$' THEN (m.meta->>'reply_to_message_id')::uuid END`

func (s *Service) loadPromptMessages(ctx context.Context, q sqlkit.Querier, workspaceID, topicID string, maxSequence int64) ([]promptSource, error) {
	out, err := sqlkit.QueryAllCap(ctx, q, 64, `
		SELECT m.id, m.sequence, m.author_kind, m.author_id, m.body, m.blocks, m.created_at,
		       coalesce(qm.sequence, 0)
		FROM topic_messages m
		LEFT JOIN topic_messages qm
		  ON qm.workspace_id = m.workspace_id
		 AND qm.topic_id = m.topic_id
		 AND qm.id = `+quotedIDExpr+`
		 AND qm.withdrawn_at IS NULL
		WHERE m.workspace_id = $1 AND m.topic_id = $2 AND m.sequence <= $3 AND m.withdrawn_at IS NULL
		ORDER BY m.sequence DESC
		LIMIT 500`,
		func(sc sqlkit.Scanner) (promptSource, error) {
			var item promptSource
			if err := sc.Scan(&item.MessageID, &item.Sequence, &item.AuthorKind, &item.AuthorID,
				&item.Body, &item.BlocksRaw, &item.CreatedAt, &item.ReplyToSequence); err != nil {
				return promptSource{}, err
			}
			item.CreatedAt = item.CreatedAt.UTC()
			return item, nil
		}, workspaceID, topicID, maxSequence)
	if err != nil {
		return nil, unavailable()
	}
	return out, nil
}

func (s *Service) loadPendingInputMessages(ctx context.Context, q sqlkit.Querier, workspaceID, topicID string, messageIDs []string) ([]string, []string, error) {
	if len(messageIDs) == 0 {
		return nil, nil, nil
	}
	type inputRow struct {
		ID              string
		Format          string
		Body            string
		BlocksRaw       []byte
		ReplyToSequence int64
	}
	rows, err := sqlkit.QueryAllCap(ctx, q, len(messageIDs), `
		SELECT m.id, m.body_format, m.body, m.blocks, coalesce(qm.sequence, 0)
		FROM topic_messages m
		LEFT JOIN topic_messages qm
		  ON qm.workspace_id = m.workspace_id
		 AND qm.topic_id = m.topic_id
		 AND qm.id = `+quotedIDExpr+`
		 AND qm.withdrawn_at IS NULL
		WHERE m.workspace_id = $1 AND m.topic_id = $2 AND m.id = ANY($3::uuid[]) AND m.withdrawn_at IS NULL`,
		func(sc sqlkit.Scanner) (inputRow, error) {
			var r inputRow
			err := sc.Scan(&r.ID, &r.Format, &r.Body, &r.BlocksRaw, &r.ReplyToSequence)
			return r, err
		}, workspaceID, topicID, messageIDs)
	if err != nil {
		return nil, nil, unavailable()
	}
	bodies := make([]string, 0, len(rows))
	rawTexts := make([]string, 0, len(rows))
	for _, r := range rows {
		bodies = append(bodies, formatPendingInputWithReply(r.ID, r.Format, r.Body, r.BlocksRaw, r.ReplyToSequence))
		if raw := strings.TrimSpace(pendingInputContent(r.Body, r.BlocksRaw)); raw != "" {
			rawTexts = append(rawTexts, raw)
		}
	}
	return bodies, rawTexts, nil
}

func (s *Service) loadAttachments(ctx context.Context, q sqlkit.Querier, workspaceID string, messageIDs []string) (map[string][]attachmentRef, error) {
	if len(messageIDs) == 0 {
		return map[string][]attachmentRef{}, nil
	}
	out, err := sqlkit.QueryGrouped(ctx, q, `
		SELECT a.message_id, f.id, f.name, f.content_type, f.size_bytes, coalesce(m.sequence, 0),
		       f.deleted_at IS NULL
		FROM topic_message_attachments a
		JOIN files f ON f.id = a.file_id AND f.workspace_id = a.workspace_id
		LEFT JOIN topic_messages m ON m.id = a.message_id AND m.workspace_id = a.workspace_id
		WHERE a.workspace_id = $1 AND a.message_id = ANY($2::uuid[]) AND a.status = 'attached'
		ORDER BY m.sequence, f.name`,
		func(sc sqlkit.Scanner) (string, attachmentRef, error) {
			var ref attachmentRef
			err := sc.Scan(&ref.MessageID, &ref.FileID, &ref.Name, &ref.MimeType, &ref.SizeBytes,
				&ref.Sequence, &ref.Available)
			return ref.MessageID, ref, err
		}, workspaceID, messageIDs)
	if err != nil {
		return nil, unavailable()
	}
	return out, nil
}

// pendingInputs returns inputs delivered to this run but not yet consumed, in watermark order.
func (s *Service) pendingInputs(ctx context.Context, q sqlkit.Querier, workspaceID, runID string) ([]RunInput, error) {
	out, err := sqlkit.QueryAll(ctx, q, `
		SELECT `+inputColumns+` FROM run_inputs
		WHERE workspace_id = $1 AND run_id = $2 AND state = 'delivered'
		ORDER BY watermark, created_at`, scanInput, workspaceID, runID)
	if err != nil {
		return nil, unavailable()
	}
	return out, nil
}

// firstRunOnTopic excludes the run just inserted by this claim.
func (s *Service) firstRunOnTopic(ctx context.Context, q sqlkit.Querier, workspaceID, topicID, runID string) (bool, error) {
	first, err := sqlkit.QueryScalar[bool](ctx, q, `
		SELECT NOT EXISTS (
			SELECT 1 FROM runs WHERE workspace_id = $1 AND topic_id = $2 AND id <> $3
		)`, workspaceID, topicID, runID)
	if err != nil {
		return false, unavailable()
	}
	return first, nil
}
