package workflow

import (
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/server/internal/sqlkit"
	"github.com/podgents/podgents/server/internal/topic"
)

// runAgentStep posts a message into the recipe's topic and waits for the run scheduler
// to execute it. Group steps target the first handler, a fixed member, or routing rules.
func (ex *execution) runAgentStep(step Step, recordID string) (string, error) {
	workID, err := ex.ensureTopic(step, recordID)
	if err != nil {
		return "", err
	}
	if workID != "" {
		return ex.waitForWorkItem(workID)
	}

	prompt := ex.renderInstruction(step.Instruction)
	mode := step.Target
	if ex.workflow.WorkGroupID == "" {
		mode = TargetFixed
	}
	if ex.workflow.WorkGroupID != "" && mode == "" {
		mode = TargetFirst
	}
	switch mode {
	case TargetRule:
		return ex.handoffStep(step, prompt, recordID)
	case TargetFirst:
		target, err := ex.firstTarget()
		if err != nil {
			return "", err
		}
		return ex.postAndWait(prompt, target, recordID)
	case TargetFixed:
		if step.AgentID == "" {
			return "", fmt.Errorf("workflow: agent step has no agent")
		}
		return ex.postAndWait(prompt, step.AgentID, recordID)
	default:
		return "", fmt.Errorf("workflow: unknown agent target %q", mode)
	}
}

// postAndWait queues a work item on the topic (silently for bot routines with silent_on_no_reply)
// and waits for its causal run chain to settle.
func (ex *execution) postAndWait(prompt, target, recordID string) (string, error) {
	var workID string
	link := ex.linkDispatch(recordID, &workID)
	if ex.workflow.TargetTopicID != "" && ex.workflow.BotAgentID != "" && target == ex.workflow.BotAgentID && ex.workflow.SilentOnNoReply {
		if _, err := ex.enqueueSilentRoutine(target, prompt, ex.dispatchKey(recordID), link); err != nil {
			return "", err
		}
	} else {
		if _, err := ex.service.topics.PostMessage(ex.ctx, ex.workflow.WorkspaceID, ex.topicID, topic.UserActor(ex.actorID),
			ex.stepMessage(prompt, target, recordID, link), topic.RequestMeta{}); err != nil {
			return "", err
		}
		if ex.workflow.BotAgentID != "" && target == ex.workflow.BotAgentID {
			ex.recordBotRoutineWakeup(target, prompt, workID)
		}
	}
	output, err := ex.waitForWorkItem(workID)
	if err != nil {
		return "", err
	}
	ex.lastAgent = target
	return output, nil
}

func (ex *execution) effectiveSlotID(target string) string {
	slotID := strings.TrimSpace(ex.workflow.SlotID)
	if slotID == "" && ex.workflow.BotAgentID != "" && target == ex.workflow.BotAgentID && ex.service.botHook != nil {
		slotID = ex.service.botHook.ResolveRoutineSlot(ex.ctx, ex.workflow.WorkspaceID, target, slotID)
	}
	return slotID
}

func (ex *execution) messageMeta(target, recordID string) map[string]any {
	meta := map[string]any{"automation_run_id": ex.run.ID}
	if recordID != "" {
		meta["automation_step_id"] = recordID
	}
	if slotID := ex.effectiveSlotID(target); slotID != "" {
		meta["slot_id"] = slotID
	}
	return meta
}

func (ex *execution) enqueueSilentRoutine(agentID, prompt, sourceKey string, link topic.AutomationLink) (topic.WorkItem, error) {
	if ex.service.botHook != nil {
		return ex.service.botHook.EnqueueSilentRoutineWork(ex.ctx, ex.workflow.WorkspaceID, ex.topicID,
			agentID, ex.actorID, sourceKey, ex.workflow.ID, prompt, ex.workflow.SlotID, link)
	}
	return sqlkit.WithTxValue(ex.ctx, ex.service.pool, func(tx pgx.Tx) (topic.WorkItem, error) {
		work, err := ex.service.topics.EnqueueSilentWorkTx(ex.ctx, tx, ex.workflow.WorkspaceID, ex.topicID,
			agentID, ex.actorID, sourceKey, []string{topic.TriggerAutomation})
		if err != nil {
			return topic.WorkItem{}, err
		}
		if err := link(tx, ex.topicID, work.ID, ""); err != nil {
			return topic.WorkItem{}, err
		}
		effectiveSlot := strings.TrimSpace(ex.workflow.SlotID)
		if effectiveSlot == "" {
			if slot, err := sqlkit.QueryScalar[string](ex.ctx, tx, `
				SELECT wake_slot_id FROM agent_bots WHERE workspace_id = $1 AND agent_id = $2`,
				ex.workflow.WorkspaceID, agentID); err == nil {
				effectiveSlot = strings.TrimSpace(slot)
			}
		}
		if _, err := tx.Exec(ex.ctx, `
			INSERT INTO agent_bot_wakeups (
				workspace_id, agent_id, source, source_id, created_by_kind, created_by_id,
				origin_user_id, prompt, slot_id, scheduled_at, status, work_item_id, created_at
			) VALUES ($1,$2,'routine',$3,'system','workflow',NULLIF($4,'')::uuid,$5,$6,$7,'queued',$8,$7)
			ON CONFLICT (workspace_id, work_item_id) WHERE work_item_id IS NOT NULL DO NOTHING`,
			ex.workflow.WorkspaceID, agentID, ex.workflow.ID, strings.TrimSpace(ex.actorID),
			strings.TrimSpace(prompt), effectiveSlot, ex.service.now().UTC(), work.ID); err != nil {
			return topic.WorkItem{}, v1.NewAPIError(v1.ErrInternal, nil)
		}
		return work, nil
	})
}

func (ex *execution) recordBotRoutineWakeup(agentID, prompt, workItemID string) {
	if ex.service.botHook != nil {
		if err := ex.service.botHook.RecordRoutineWakeup(ex.ctx, ex.workflow.WorkspaceID, agentID,
			ex.actorID, ex.workflow.ID, prompt, ex.workflow.SlotID, workItemID); err != nil {
			ex.service.logger().Warn("workflow_bot_wakeup_record_failed",
				"workflow_id", ex.workflow.ID, "agent_id", agentID, "error", err)
		}
		return
	}
	_, _ = ex.service.pool.Exec(ex.ctx, `
		INSERT INTO agent_bot_wakeups (
			workspace_id, agent_id, source, source_id, created_by_kind, created_by_id,
			origin_user_id, prompt, slot_id, scheduled_at, status, work_item_id, created_at
		) VALUES ($1,$2,'routine',$3,'system','workflow',NULLIF($4,'')::uuid,$5,$6,$7,'queued',NULLIF($8,'')::uuid,$7)
		ON CONFLICT (workspace_id, work_item_id) WHERE work_item_id IS NOT NULL DO NOTHING`,
		ex.workflow.WorkspaceID, agentID, ex.workflow.ID, strings.TrimSpace(ex.actorID),
		strings.TrimSpace(prompt), strings.TrimSpace(ex.workflow.SlotID), ex.service.now().UTC(), workItemID)
}

func (ex *execution) ensureTopic(step Step, recordID string) (string, error) {
	if ex.topicID != "" {
		return "", nil
	}
	if ex.workflow.TargetTopicID != "" {
		alive, err := sqlkit.QueryScalar[bool](ex.ctx, ex.service.pool, `
			SELECT EXISTS (
				SELECT 1 FROM topics WHERE workspace_id = $1 AND id = $2 AND deleted_at IS NULL
			)`, ex.workflow.WorkspaceID, ex.workflow.TargetTopicID)
		if err != nil {
			return "", unavailable()
		}
		if !alive {
			return "", fmt.Errorf("workflow: target topic unavailable")
		}
		ex.topicID = ex.workflow.TargetTopicID
		return "", nil
	}
	owner := ex.actorID
	if owner == "" {
		return "", fmt.Errorf("workflow: creator missing")
	}
	if ex.workflow.WorkGroupID != "" && step.Target == TargetRule {
		return "", fmt.Errorf("workflow: rule target needs a previous agent")
	}
	target := step.AgentID
	if ex.workflow.WorkGroupID != "" {
		first, roster, err := ex.loadGroupRoster()
		if err != nil {
			return "", err
		}
		if len(roster) == 0 {
			return "", fmt.Errorf("workflow: work group has no agents")
		}
		target = first
		if target == "" {
			target = roster[0]
		}
		if step.Target == TargetFixed && step.AgentID != "" {
			target = step.AgentID
		}
	}
	if target == "" {
		return "", fmt.Errorf("workflow: agent step has no agent")
	}
	input := ex.runTopicInput()
	var workID string
	input.FirstMessage = ex.stepMessage(ex.renderInstruction(step.Instruction), target, recordID, ex.linkDispatch(recordID, &workID))
	created, err := ex.service.topics.CreateWithActor(ex.ctx, ex.workflow.WorkspaceID,
		topic.UserActor(owner), input, topic.RequestMeta{})
	if err != nil {
		return "", err
	}
	ex.topicID = created.ID
	ex.lastAgent = target
	return workID, nil
}

func (ex *execution) runTopicInput() topic.CreateInput {
	input := topic.CreateInput{
		Title:                  truncateRunes("自动化 · "+ex.workflow.Name, 80),
		Visibility:             "private",
		Mode:                   "directed",
		Owner:                  &topic.ParticipantInput{Kind: "user", ID: ex.actorID},
		SuppressWorkflowEvents: true,
		Hidden:                 ex.workflow.HideTopic,
	}
	if ex.workflow.WorkGroupID != "" {
		input.GroupID = ex.workflow.WorkGroupID
	} else {
		for _, agentID := range recipeAgentIDs(ex.workflow.Steps) {
			input.Participants = append(input.Participants, topic.ParticipantInput{Kind: "agent", ID: agentID})
		}
	}
	return input
}

func recipeAgentIDs(steps []Step) []string {
	seen := map[string]bool{}
	order := make([]string, 0)
	var walk func([]Step)
	walk = func(items []Step) {
		for _, step := range items {
			if step.Kind == StepAgent && step.AgentID != "" && !seen[step.AgentID] {
				seen[step.AgentID] = true
				order = append(order, step.AgentID)
			}
			walk(step.TrueSteps)
			walk(step.FalseSteps)
			walk(step.Body)
		}
	}
	walk(steps)
	return order
}

func (ex *execution) loadGroupRoster() (string, []string, error) {
	var first string
	var roster []string
	err := ex.service.pool.QueryRow(ex.ctx, `
		SELECT coalesce(g.first_handler_agent_id::text, ''),
		       coalesce(array_agg(gm.agent_id::text ORDER BY gm.added_at)
		                FILTER (WHERE gm.agent_id IS NOT NULL), '{}')
		FROM work_groups g
		LEFT JOIN work_group_members gm
		  ON gm.workspace_id = g.workspace_id AND gm.group_id = g.id
		WHERE g.workspace_id = $1 AND g.id = $2 AND g.deleted_at IS NULL
		GROUP BY g.id, g.first_handler_agent_id`,
		ex.workflow.WorkspaceID, ex.workflow.WorkGroupID).Scan(&first, &roster)
	if sqlkit.IsNotFound(err) {
		return "", nil, fmt.Errorf("workflow: work group not found")
	}
	if err != nil {
		return "", nil, unavailable()
	}
	known := make(map[string]bool, len(roster))
	for _, id := range roster {
		known[id] = true
	}
	if !known[first] {
		first = ""
	}
	return first, roster, nil
}

func (ex *execution) stepMessage(body, target, recordID string, link topic.AutomationLink) topic.MessageInput {
	return topic.MessageInput{
		BodyFormat: "markdown", Body: body, Mentions: []string{target},
		ClientMessageID: ex.dispatchKey(recordID),
		Meta:            ex.messageMeta(target, recordID),
		LinkAutomation:  link,
	}
}

func handoffNote(rendered string) string {
	if utf8.RuneCountInString(rendered) <= maxHandoffNote {
		return rendered
	}
	return truncateRunes(rendered, maxHandoffNote-1)
}

// handoffStep evaluates the group's routing rules and waits for the resulting
// work item, including any further handoffs in the same chain.
func (ex *execution) handoffStep(step Step, note, recordID string) (string, error) {
	if ex.workflow.WorkGroupID == "" {
		return "", fmt.Errorf("workflow: handoff requires a work group")
	}
	if ex.topicID == "" {
		return "", fmt.Errorf("workflow: handoff needs a previous agent")
	}
	if ex.lastAgent == "" {
		return "", fmt.Errorf("workflow: no previous agent to hand off from")
	}
	sourceRun, _ := ex.lastRunForAgent()
	result, err := ex.service.topics.Handoff(ex.ctx, ex.workflow.WorkspaceID,
		topic.UserActor(ex.actorID), topic.HandoffInput{
			TopicID: ex.topicID, FromAgentID: ex.lastAgent, ToAgentID: step.AgentID,
			Outcome: step.Outcome, Note: handoffNote(note), SourceRunID: sourceRun,
			AutomationRunID: ex.run.ID,
			DedupeKey:       ex.dispatchKey(recordID),
			LinkAutomation:  ex.linkDispatch(recordID, nil),
		}, topic.RequestMeta{})
	if err != nil {
		return "", err
	}
	if result.WorkItem == nil {
		return "", nil
	}
	target := ""
	if len(result.Decision.TargetAgentIDs) == 1 {
		target = result.Decision.TargetAgentIDs[0]
	}
	output, err := ex.waitForWorkItem(result.WorkItem.ID)
	if err != nil {
		return "", err
	}
	if target != "" {
		ex.lastAgent = target
	}
	return output, nil
}

// lastRunForAgent links a workflow handoff to the run that produced the work.
func (ex *execution) lastRunForAgent() (string, error) {
	runID, err := sqlkit.QueryScalar[string](ex.ctx, ex.service.pool, `
		SELECT id::text FROM runs
		WHERE workspace_id = $1 AND topic_id = $2 AND agent_id = $3
		ORDER BY created_at DESC LIMIT 1`,
		ex.workflow.WorkspaceID, ex.topicID, ex.lastAgent)
	if sqlkit.IsNotFound(err) {
		return "", nil
	}
	if err != nil {
		return "", unavailable()
	}
	return runID, nil
}

func (ex *execution) firstTarget() (string, error) {
	first, roster, err := ex.loadGroupRoster()
	if err != nil {
		return "", err
	}
	if first != "" {
		return first, nil
	}
	if len(roster) == 0 {
		return "", fmt.Errorf("workflow: work group has no agents")
	}
	return roster[0], nil
}
