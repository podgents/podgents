package workflow

import (
	"context"
	"encoding/json"
	"strings"
)

// Limit expanded paths as well as the definition because loops can nest.
const maxShadowSteps = 512

type ShadowRequest struct {
	// Omit the draft to compare the pinned run with the saved recipe.
	Draft *ShadowDraft `json:"draft,omitempty"`
}

type ShadowDraft struct {
	WorkGroupID string `json:"work_group_id"`
	Steps       []Step `json:"steps"`
}

type ShadowResult struct {
	RunID             string       `json:"run_id"`
	DefinitionVersion int          `json:"definition_version"`
	CurrentVersion    int          `json:"current_version"`
	Before            []ShadowStep `json:"before"`
	After             []ShadowStep `json:"after"`
	FirstChange       int          `json:"first_change,omitempty"`
	FirstDivergence   int          `json:"first_divergence,omitempty"`
	Stopped           string       `json:"stopped,omitempty"`
}

type ShadowStep struct {
	StepID        string `json:"step_id"`
	Kind          string `json:"kind"`
	Rounds        []int  `json:"rounds,omitempty"`
	Input         string `json:"input,omitempty"`
	Target        string `json:"target,omitempty"`
	AgentID       string `json:"agent_id,omitempty"`
	Outcome       string `json:"outcome,omitempty"`
	MaxIterations int    `json:"max_iterations,omitempty"`
	Decision      *bool  `json:"decision,omitempty"`
	Source        string `json:"source"`
	Excerpt       string `json:"excerpt,omitempty"`
	Match         string `json:"match,omitempty"`
	EvidenceStep  int    `json:"evidence_step,omitempty"`
	NoMatch       bool   `json:"no_match,omitempty"`
	Changed       bool   `json:"changed,omitempty"`
	key           shadowKey
}

// ShadowRun replays a succeeded run against the current recipe or an unsaved draft
// without touching services, topics, models, or the database during interpretation.
func (s *Service) ShadowRun(ctx context.Context, workspaceID, workflowID, runID, userID string, in ShadowRequest) (ShadowResult, error) {
	current, err := s.Get(ctx, workspaceID, workflowID, userID)
	if err != nil {
		return ShadowResult{}, err
	}
	manage, err := s.canManage(ctx, workspaceID, workflowID, userID)
	if err != nil {
		return ShadowResult{}, err
	}
	if !manage {
		return ShadowResult{}, forbidden("not_workflow_manager")
	}
	limit := maxShadowSteps + 1
	run, err := s.getRun(ctx, workspaceID, workflowID, runID, userID, &limit)
	if err != nil {
		return ShadowResult{}, err
	}
	if run.Status != StatusSucceeded || len(run.Steps) == 0 {
		return ShadowResult{}, conflict("shadow_sample_unavailable")
	}
	if len(run.Steps) > maxShadowSteps {
		return ShadowResult{}, conflict("shadow_limit")
	}
	var pinned runDefinition
	if json.Unmarshal(run.Definition, &pinned) != nil || len(pinned.Steps) == 0 {
		return ShadowResult{}, conflict("shadow_sample_unavailable")
	}
	if in.Draft != nil {
		if in.Draft.Steps == nil {
			return ShadowResult{}, invalid("steps", "steps_required")
		}
		current.Steps = in.Draft.Steps
		current.WorkGroupID = strings.TrimSpace(in.Draft.WorkGroupID)
		fillBotStepAgents(current.Steps, current.BotAgentID)
		if err := normalizeRecipe(current.Steps, current.WorkGroupID != ""); err != nil {
			return ShadowResult{}, err
		}
	}
	return compareShadow(run, pinned, current)
}
