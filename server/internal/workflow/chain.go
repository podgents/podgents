package workflow

import (
	"context"
	"fmt"
	"slices"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/podgents/podgents/server/internal/sqlkit"
)

const (
	contextSeparator = "\n\n---\n\n"
	contextLimit     = 12000
)

// waitForWorkItem waits for one work item and every handoff it caused to settle.
func (ex *execution) waitForWorkItem(workID string) (string, error) {
	for {
		pending, active, runs, err := ex.service.chainState(ex.ctx, ex.workflow.WorkspaceID, workID)
		if err != nil {
			if interrupt := ex.ctxInterruption(); interrupt != nil {
				return "", interrupt
			}
			return "", err
		}
		if pending == 0 && active == 0 {
			if runs == 0 {
				return "", fmt.Errorf("workflow: no agent was triggered")
			}
			return ex.service.collectRuns(ex.ctx, ex.workflow.WorkspaceID, workID)
		}
		select {
		case <-ex.ctx.Done():
			return "", ex.ctxInterruption()
		case <-time.After(ex.service.opts.PollInterval):
		}
	}
}

// chainRunsCTE resolves every work item in a step's causal handoff chain and every
// run that executed them, either directly via runs.work_item_id or via consumed run_inputs.
const chainRunsCTE = `
	WITH RECURSIVE chain AS (
		SELECT id FROM topic_work_items WHERE workspace_id = $1 AND id = $2
		UNION
		SELECT w.id
		FROM chain c
		LEFT JOIN runs r
		  ON r.workspace_id = $1 AND r.work_item_id = c.id
		LEFT JOIN run_inputs ri
		  ON ri.workspace_id = $1 AND ri.work_item_id = c.id AND ri.state = 'consumed'
		JOIN topic_handoffs h
		  ON h.workspace_id = $1
		 AND (h.source_run_id = r.id OR h.source_run_id = ri.run_id)
		JOIN topic_work_items w
		  ON w.workspace_id = h.workspace_id AND w.trigger_handoff_id = h.id
		 AND (h.source_run_id = r.id OR (h.source_run_id = ri.run_id AND w.input_watermark > ri.watermark))
	),
	chain_runs AS (
		SELECT r.id
		FROM runs r
		JOIN chain c ON c.id = r.work_item_id
		WHERE r.workspace_id = $1
		UNION
		SELECT ri.run_id AS id
		FROM run_inputs ri
		JOIN chain c ON c.id = ri.work_item_id
		WHERE ri.workspace_id = $1 AND ri.state = 'consumed'
	)`

// chainState counts the work items and runs a step is still waiting on across its handoff chain.
func (s *Service) chainState(ctx context.Context, workspaceID, workID string) (int, int, int, error) {
	var pending, active, runs int
	err := s.pool.QueryRow(ctx, chainRunsCTE+`
		SELECT
			(SELECT count(*) FROM topic_work_items
			  WHERE workspace_id = $1 AND id IN (SELECT id FROM chain) AND state IN ('pending', 'claimed')),
			(SELECT count(*) FROM runs
			  WHERE workspace_id = $1 AND id IN (SELECT id FROM chain_runs)
			    AND state IN ('queued', 'leased', 'running', 'waiting')),
			(SELECT count(*) FROM runs
			  WHERE workspace_id = $1 AND id IN (SELECT id FROM chain_runs))`,
		workspaceID, workID).Scan(&pending, &active, &runs)
	if err != nil {
		return 0, 0, 0, unavailable()
	}
	return pending, active, runs, nil
}

// collectRuns renders the outcome of a settled chain as the step's output.
func (s *Service) collectRuns(ctx context.Context, workspaceID, workID string) (string, error) {
	type result struct {
		state, reason, detail, outcome, agent, body string
	}
	results, err := sqlkit.QueryAll(ctx, s.pool, chainRunsCTE+`
		SELECT r.state, coalesce(r.failure_reason, ''), coalesce(r.failure_detail, ''),
		       coalesce(r.result_outcome, ''), coalesce(a.name, ''),
		       coalesce(m.body, '')
		FROM runs r
		JOIN chain_runs cr ON cr.id = r.id
		LEFT JOIN agents a ON a.id = r.agent_id AND a.workspace_id = r.workspace_id
		LEFT JOIN topic_messages m ON m.id = r.result_message_id
		  AND m.workspace_id = r.workspace_id AND m.topic_id = r.topic_id
		WHERE r.workspace_id = $1
		ORDER BY r.created_at`, func(r sqlkit.Scanner) (result, error) {
		var item result
		err := r.Scan(&item.state, &item.reason, &item.detail, &item.outcome, &item.agent, &item.body)
		return item, err
	}, workspaceID, workID)
	if err != nil {
		return "", unavailable()
	}
	sort.SliceStable(results, func(i, j int) bool { return results[i].agent < results[j].agent })
	parts := make([]string, 0, len(results))
	multiple := len(results) > 1
	for _, item := range results {
		switch item.state {
		case "failed":
			reason := item.reason
			if reason == "" {
				reason = "agent_run_failed"
			}
			return "", fmt.Errorf("workflow: %s", reason)
		case "unknown":
			return "", fmt.Errorf("workflow: agent_run_unknown")
		case "cancelled":
			return "", fmt.Errorf("workflow: agent_run_cancelled")
		case "succeeded":
			body := strings.TrimSpace(item.body)
			if body == "" || item.outcome == "no_reply" {
				continue
			}
			if multiple && item.agent != "" {
				body = item.agent + ":\n" + body
			}
			parts = append(parts, body)
		}
	}
	return strings.Join(parts, "\n\n"), nil
}

func (ex *execution) renderInstruction(instruction string) string {
	previous := ex.last
	rendered := strings.ReplaceAll(instruction, "{{previous}}", previous)
	rendered = strings.ReplaceAll(rendered, "{{workflow}}", ex.workflow.Name)
	if previous != "" && !strings.Contains(instruction, "{{previous}}") {
		rendered += "\n\n上一步的结果：\n" + truncateRunes(previous, 6000)
	}
	return rendered
}

func (ex *execution) contextText() string {
	if ex.gate != nil {
		return strings.Join(recentOutputs(ex.outputs), contextSeparator)
	}
	return truncateRunes(strings.Join(ex.outputs, contextSeparator), contextLimit)
}

func recentOutputs(outputs []string) []string {
	var recent []string
	remaining := contextLimit
	for i := len(outputs) - 1; i >= 0 && remaining > 0; i-- {
		output := truncateRunes(outputs[i], remaining)
		recent = append(recent, output)
		remaining -= utf8.RuneCountInString(output) + len(contextSeparator)
	}
	slices.Reverse(recent)
	return recent
}
