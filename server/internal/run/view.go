package run

import (
	"context"
	"errors"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	v1 "github.com/podgents/podgents/contracts/go/v1"
)

// Get returns run detail: trigger source, agent, machine, tools, timing, input scope, tool calls, result, error and usage (EX-11).
// Private topics are treated as nonexistent for non-participants, so the existence of runs in them is not leaked.
func (s *Service) Get(ctx context.Context, workspaceID, runID, viewerID string) (Run, error) {
	run, err := s.loadRun(ctx, s.pool, workspaceID, runID, false)
	if err != nil {
		return Run{}, err
	}
	visible, err := s.topics.CanViewTopic(ctx, workspaceID, run.TopicID, viewerID)
	if err != nil {
		return Run{}, err
	}
	if !visible {
		return Run{}, notFound()
	}
	attempts, err := s.listAttempts(ctx, workspaceID, run.ID)
	if err != nil {
		return Run{}, err
	}
	inputs, err := s.listInputs(ctx, workspaceID, run.ID)
	if err != nil {
		return Run{}, err
	}
	run.Attempts = attempts
	run.Inputs = inputs
	return run, nil
}

// ListTopicRuns returns runs in a topic visible to the caller, newest first. Non-participants of a private topic get not found.
func (s *Service) ListTopicRuns(ctx context.Context, workspaceID, topicID, viewerID string, limit int, beforeID string) ([]Run, error) {
	visible, err := s.topics.CanViewTopic(ctx, workspaceID, topicID, viewerID)
	if err != nil {
		return nil, err
	}
	if !visible {
		return nil, notFound()
	}
	if limit <= 0 || limit > 100 {
		limit = 50
	}
	args := []any{workspaceID, topicID, limit}
	before := ""
	if beforeID != "" {
		if _, err := uuid.Parse(beforeID); err != nil {
			return nil, invalid("before_id", "invalid_uuid")
		}
		var exists bool
		if err := s.pool.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM runs
			WHERE workspace_id = $1 AND topic_id = $2 AND id = $3)`, workspaceID, topicID, beforeID).Scan(&exists); err != nil {
			return nil, unavailable()
		}
		if !exists {
			return nil, notFound()
		}
		before = ` AND (created_at, id) < (SELECT created_at, id FROM runs
			WHERE workspace_id = $1 AND topic_id = $2 AND id = $4)`
		args = append(args, beforeID)
	}
	rows, err := s.pool.Query(ctx, `
		SELECT `+runColumns+` FROM runs
		WHERE workspace_id = $1 AND topic_id = $2`+before+`
		ORDER BY created_at DESC, id DESC
		LIMIT $3`, args...)
	if err != nil {
		return nil, unavailable()
	}
	defer rows.Close()
	out := make([]Run, 0)
	for rows.Next() {
		item, err := scanRun(rows)
		if err != nil {
			return nil, unavailable()
		}
		out = append(out, item)
	}
	if err := rows.Err(); err != nil {
		return nil, unavailable()
	}
	// Load all attempts for all runs in one query to avoid per-run queries (N+1).
	runIDs := make([]string, 0, len(out))
	for index := range out {
		runIDs = append(runIDs, out[index].ID)
	}
	attemptsByRun, err := s.attemptsForRuns(ctx, workspaceID, runIDs)
	if err != nil {
		return nil, err
	}
	inputsByRun, err := s.inputsForRuns(ctx, workspaceID, runIDs)
	if err != nil {
		return nil, err
	}
	previews, err := s.resultPreviews(ctx, workspaceID, topicID, runIDs)
	if err != nil {
		return nil, err
	}
	for index := range out {
		if attempts := attemptsByRun[out[index].ID]; attempts != nil {
			out[index].Attempts = attempts
		}
		if inputs := inputsByRun[out[index].ID]; inputs != nil {
			out[index].Inputs = inputs
		}
		out[index].ResultPreview = previews[out[index].ID]
	}
	return out, nil
}

// Read final replies in bulk instead of requesting messages per run; workspace and topic must match.
func (s *Service) resultPreviews(ctx context.Context, workspaceID, topicID string, runIDs []string) (map[string]string, error) {
	out := make(map[string]string)
	if len(runIDs) == 0 {
		return out, nil
	}
	rows, err := s.pool.Query(ctx, `SELECT r.id::text,
		left(regexp_replace(m.body, '[[:space:]]+', ' ', 'g'), 240)
		FROM runs r JOIN topic_messages m ON m.id = r.result_message_id
			AND m.workspace_id = r.workspace_id AND m.topic_id = r.topic_id
		WHERE r.workspace_id = $1 AND r.topic_id = $2 AND r.id = ANY($3::uuid[])`, workspaceID, topicID, runIDs)
	if err != nil {
		return nil, unavailable()
	}
	defer rows.Close()
	for rows.Next() {
		var id, preview string
		if err := rows.Scan(&id, &preview); err != nil {
			return nil, unavailable()
		}
		out[id] = strings.TrimSpace(preview)
	}
	if rows.Err() != nil {
		return nil, unavailable()
	}
	return out, nil
}

// RunningAgentsByTopic reports which agents are executing in each topic; list rows use it for the running state.
// Queued and waiting runs are not running: only a claimed attempt counts.
func (s *Service) RunningAgentsByTopic(ctx context.Context, workspaceID string, topicIDs []string) (map[string][]string, error) {
	out := make(map[string][]string, len(topicIDs))
	if len(topicIDs) == 0 {
		return out, nil
	}
	rows, err := s.pool.Query(ctx, `
		SELECT DISTINCT topic_id::text, agent_id::text
		FROM runs
		WHERE workspace_id = $1 AND topic_id = ANY($2::uuid[]) AND state IN ('leased', 'running')
		ORDER BY topic_id, agent_id`, workspaceID, topicIDs)
	if err != nil {
		return nil, unavailable()
	}
	defer rows.Close()
	for rows.Next() {
		var topicID, agentID string
		if err := rows.Scan(&topicID, &agentID); err != nil {
			return nil, unavailable()
		}
		out[topicID] = append(out[topicID], agentID)
	}
	if rows.Err() != nil {
		return nil, unavailable()
	}
	return out, nil
}

func (s *Service) attemptsForRuns(ctx context.Context, workspaceID string, runIDs []string) (map[string][]Attempt, error) {
	out := map[string][]Attempt{}
	if len(runIDs) == 0 {
		return out, nil
	}
	rows, err := s.pool.Query(ctx, `SELECT `+attemptSummaryColumns+`
		FROM run_attempts WHERE workspace_id = $1 AND run_id = ANY($2::uuid[])
		ORDER BY run_id, attempt_no`, workspaceID, runIDs)
	if err != nil {
		return nil, unavailable()
	}
	defer rows.Close()
	for rows.Next() {
		item, err := scanAttemptSummary(rows)
		if err != nil {
			return nil, unavailable()
		}
		out[item.RunID] = append(out[item.RunID], item)
	}
	if err := rows.Err(); err != nil {
		return nil, unavailable()
	}
	return out, nil
}

func (s *Service) listAttempts(ctx context.Context, workspaceID, runID string) ([]Attempt, error) {
	rows, err := s.pool.Query(ctx, `SELECT `+attemptColumns+`
		FROM run_attempts WHERE workspace_id = $1 AND run_id = $2
		ORDER BY attempt_no`, workspaceID, runID)
	if err != nil {
		return nil, unavailable()
	}
	defer rows.Close()
	out := make([]Attempt, 0, 2)
	for rows.Next() {
		item, err := scanAttempt(rows)
		if err != nil {
			return nil, unavailable()
		}
		out = append(out, item)
	}
	if err := rows.Err(); err != nil {
		return nil, unavailable()
	}
	return out, nil
}

func (s *Service) inputsForRuns(ctx context.Context, workspaceID string, runIDs []string) (map[string][]RunInput, error) {
	out := map[string][]RunInput{}
	if len(runIDs) == 0 {
		return out, nil
	}
	rows, err := s.pool.Query(ctx, `SELECT `+inputColumns+`
		FROM run_inputs WHERE workspace_id = $1 AND run_id = ANY($2::uuid[])
		ORDER BY run_id, watermark, created_at`, workspaceID, runIDs)
	if err != nil {
		return nil, unavailable()
	}
	defer rows.Close()
	for rows.Next() {
		item, err := scanInput(rows)
		if err != nil {
			return nil, unavailable()
		}
		out[item.RunID] = append(out[item.RunID], item)
	}
	if err := rows.Err(); err != nil {
		return nil, unavailable()
	}
	return out, nil
}

func (s *Service) listInputs(ctx context.Context, workspaceID, runID string) ([]RunInput, error) {
	rows, err := s.pool.Query(ctx, `SELECT `+inputColumns+`
		FROM run_inputs WHERE workspace_id = $1 AND run_id = $2
		ORDER BY watermark, created_at`, workspaceID, runID)
	if err != nil {
		return nil, unavailable()
	}
	defer rows.Close()
	out := make([]RunInput, 0)
	for rows.Next() {
		item, err := scanInput(rows)
		if err != nil {
			return nil, unavailable()
		}
		out = append(out, item)
	}
	if err := rows.Err(); err != nil {
		return nil, unavailable()
	}
	return out, nil
}

// TopicForRun implements topic.RunTopicResolver, providing run-to-topic ownership for the one-time privilege approval.
// Returns ok=false when the run is not found or lies outside the workspace; ownership is never fabricated.
func (s *Service) TopicForRun(ctx context.Context, workspaceID, runID string) (string, bool, error) {
	if _, err := uuid.Parse(runID); err != nil {
		return "", false, nil
	}
	var topicID string
	err := s.pool.QueryRow(ctx, `
		SELECT topic_id FROM runs WHERE workspace_id = $1 AND id = $2`,
		workspaceID, runID).Scan(&topicID)
	if err != nil {
		if isNoRows(err) {
			return "", false, nil
		}
		return "", false, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	return topicID, true, nil
}

func isNoRows(err error) bool { return errors.Is(err, pgx.ErrNoRows) }
