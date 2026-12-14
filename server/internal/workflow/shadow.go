package workflow

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"strings"
	"unicode/utf8"
)

// Limit expanded paths as well as the definition: loops can nest.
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

// ShadowRun reads a single scoped sample. The interpreter below has no service,
// topic, model or database handles; even a new branch cannot dispatch work.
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

// A stored iteration alone is ambiguous in nested loops. Reconstruct the full
// loop address from the pinned tree before looking up any candidate output.
type shadowKey struct {
	id, kind string
	loops    [maxStepDepth]string
	rounds   [maxStepDepth]int
}

type shadowSample struct {
	step    ShadowStep
	output  string
	context [32]byte
}

type shadowWalk struct {
	historical   bool
	remaining    []RunStep
	samples      map[shadowKey]shadowSample
	path         []ShadowStep
	context      string
	sources      []shadowSource
	outputs      []string
	outputSteps  []int
	gate         *GateResult
	groupChanged bool
}

// Half-open rune range of one output, excluding separators and the truncation marker.
type shadowSource struct{ start, end, step int }

var (
	errMissingSample   = errors.New("missing_sample")
	errUnknownDecision = errors.New("unknown_condition")
	errShadowLimit     = errors.New("shadow_limit")
)

func compareShadow(run Run, pinned runDefinition, current Workflow) (ShadowResult, error) {
	before := shadowWalk{historical: true, remaining: run.Steps, samples: make(map[shadowKey]shadowSample)}
	err := before.walk(pinned.Steps, shadowKey{}, 0)
	if err == errShadowLimit {
		return ShadowResult{}, conflict("shadow_limit")
	}
	if err != nil || len(before.remaining) != 0 {
		return ShadowResult{}, conflict("shadow_sample_unavailable")
	}
	after := shadowWalk{samples: before.samples, path: []ShadowStep{}, groupChanged: pinned.WorkGroupID != current.WorkGroupID}
	err = after.walk(current.Steps, shadowKey{}, 0)
	result := ShadowResult{RunID: run.ID, DefinitionVersion: run.DefinitionVersion, CurrentVersion: current.Version, Before: before.path, After: after.path}
	if err != nil {
		result.Stopped = err.Error()
	}
	// Positions are one-based so the UI can link to a step directly. Don't
	// interpret the unvisited tail of a stopped replay as a deleted branch.
	for i, next := range after.path {
		if i >= len(before.path) || next.key != before.path[i].key ||
			(next.Decision != nil && before.path[i].Decision != nil && *next.Decision != *before.path[i].Decision) {
			result.FirstDivergence = i + 1
		}
		if result.FirstChange == 0 && (next.Changed || result.FirstDivergence != 0) {
			result.FirstChange = i + 1
		}
		if result.FirstDivergence != 0 {
			break
		}
	}
	if err == nil && result.FirstDivergence == 0 && len(after.path) < len(before.path) {
		result.FirstDivergence = len(after.path) + 1
		if result.FirstChange == 0 {
			result.FirstChange = result.FirstDivergence
		}
	}
	return result, nil
}

func (w *shadowWalk) walk(steps []Step, address shadowKey, depth int) error {
	for _, step := range steps {
		var rec RunStep
		if w.historical {
			if len(w.remaining) == 0 {
				return errMissingSample
			}
			rec, w.remaining = w.remaining[0], w.remaining[1:]
			iteration := 0
			if depth > 0 {
				iteration = address.rounds[depth-1]
			}
			if rec.StepID != step.ID || rec.Kind != step.Kind || rec.Iteration != iteration || rec.Status != StatusSucceeded {
				return errMissingSample
			}
		}
		address.id, address.kind = step.ID, step.Kind
		if step.Kind == StepLoop {
			if err := w.loop(step, rec, address, depth); err != nil {
				return err
			}
			continue
		}
		if step.Kind == StepCondition && w.historical {
			switch rec.Output {
			case "true", "false", "true / break", "false / break":
			default:
				return errMissingSample
			}
		}
		decision, err := w.visit(step, address, depth, rec.Output, strings.HasPrefix(rec.Output, "true"))
		if err != nil {
			return err
		}
		switch step.Kind {
		case StepCondition:
			branch := step.FalseSteps
			if decision {
				branch = step.TrueSteps
			}
			if err := w.walk(branch, address, depth); err != nil {
				return err
			}
		case StepBreak:
			return errBreak
		}
	}
	return nil
}

// A loop stores one summary, not a record for each guard evaluation. Include
// the last false guard unless the loop broke or exhausted its iteration cap.
func (w *shadowWalk) loop(step Step, rec RunStep, address shadowKey, depth int) error {
	if depth >= maxStepDepth {
		return errShadowLimit
	}
	limit := step.MaxIterations
	if limit <= 0 {
		limit = defaultLoopRepeats
	}
	rounds, ok := parseLoopExecutedRounds(rec.Output)
	if w.historical && (!ok || rounds > limit) {
		return errMissingSample
	}
	address.loops[depth] = step.ID
	for round := 1; round <= limit; round++ {
		address.rounds[depth] = round
		keep, err := w.visit(step, address, depth+1, "", round <= rounds)
		if err != nil || !keep {
			return err
		}
		if err := w.walk(step.Body, address, depth+1); err != nil {
			if err == errBreak {
				return nil
			}
			return err
		}
	}
	return nil
}

func (w *shadowWalk) visit(step Step, key shadowKey, depth int, output string, recorded bool) (bool, error) {
	if len(w.path) >= maxShadowSteps || len(step.ID) > 256 {
		return false, errShadowLimit
	}
	row := ShadowStep{key: key, StepID: step.ID, Kind: step.Kind, Rounds: key.rounds[:depth], Source: "recorded"}
	old, found := w.samples[key]
	var stop error
	var digest [32]byte
	decision := recorded
	switch step.Kind {
	case StepHumanGate:
		// A recorded response is evidence only for the exact same card.
		row.Input, _ = step.Gate["title"].(string)
		card, err := json.Marshal(step.Gate)
		if err != nil {
			return false, errMissingSample
		}
		digest = sha256.Sum256(card)
		if !w.historical {
			row.Changed = found && (w.groupChanged || digest != old.context)
			if !found || row.Changed {
				stop = errMissingSample
				break
			}
			output, row.Source = old.output, "sample"
		}
		var answer GateResult
		if json.Unmarshal([]byte(output), &answer) != nil || answer.Decision == "" {
			return false, errMissingSample
		}
		w.gate = &answer
		w.addOutput(output)
	case StepAgent, StepHandoff:
		row.Input, row.Target, row.AgentID, row.Outcome = step.Instruction, step.Target, step.AgentID, step.Outcome
		if step.Kind == StepHandoff {
			row.Input = step.Note
		}
		if !w.historical {
			row.Changed = found && (w.groupChanged || row.Input != old.step.Input || row.Target != old.step.Target || row.AgentID != old.step.AgentID || row.Outcome != old.step.Outcome)
			if !found {
				stop = errMissingSample
			} else {
				output = old.output
				row.Source = "sample"
			}
		}
		row.Excerpt = truncateRunes(output, 140)
		w.addOutput(output)
	case StepLoop, StepCondition:
		row.Input, row.MaxIterations = step.Condition, step.MaxIterations
		digest = sha256.Sum256([]byte(w.context))
		local, known, evidence := explainLocalDecision(step.Condition, w.context)
		gatePredicate := strings.HasPrefix(step.Condition, "gate.")
		if gatePredicate {
			match, err := w.gate.matches(step.Condition)
			local, known, evidence = match, err == nil, decisionEvidence{}
		}
		if !w.historical {
			row.Changed = found && (row.Input != old.step.Input || row.MaxIterations != old.step.MaxIterations)
			switch {
			case step.Kind == StepLoop && step.Condition == "":
				decision, row.Source = true, "fixed"
			case !gatePredicate && found && row.Input == old.step.Input && digest == old.context:
				decision = *old.step.Decision
			case known:
				decision, row.Source = local, "local"
			default:
				stop = errUnknownDecision
			}
		}
		if stop == nil {
			row.Decision = &decision
		}
		if stop == nil && known && local == decision {
			row.NoMatch = evidence.noMatch
			w.evidence(&row, evidence.match)
		}
	case StepBreak:
		row.Source = "fixed"
	default:
		return false, errMissingSample
	}
	if w.historical {
		w.samples[key] = shadowSample{step: row, output: output, context: digest}
	}
	if stop != nil {
		row.Source = "unknown"
	}
	w.path = append(w.path, row)
	return decision, stop
}

// Match the live context window and keep evidence linked to the original step.
func (w *shadowWalk) addOutput(output string) {
	if output == "" {
		return
	}
	w.outputs = append(w.outputs, output)
	w.outputSteps = append(w.outputSteps, len(w.path)+1)
	if w.gate == nil {
		w.appendSource(output, len(w.path)+1)
		return
	}
	recent := recentOutputs(w.outputs)
	w.context = strings.Join(recent, contextSeparator)
	w.sources = w.sources[:0]
	offset, start := len(w.outputs)-len(recent), 0
	for i, part := range recent {
		end := start + utf8.RuneCountInString(part)
		w.sources = append(w.sources, shadowSource{start: start, end: end, step: w.outputSteps[offset+i]})
		start = end + len(contextSeparator)
	}
}

func (w *shadowWalk) appendSource(output string, position int) {
	if utf8.RuneCountInString(w.context) > contextLimit {
		return
	}
	if w.context != "" {
		w.context += contextSeparator
	}
	start := utf8.RuneCountInString(w.context)
	if start < contextLimit {
		w.sources = append(w.sources, shadowSource{start: start, end: min(start+utf8.RuneCountInString(output), contextLimit), step: position})
	}
	w.context = truncateRunes(w.context+output, contextLimit)
}

// Locate the matching fragment in the same bounded, case-insensitive context
// the rule saw. Rune offsets preserve the original casing and UTF-8 text.
func (w *shadowWalk) evidence(row *ShadowStep, match string) {
	if match == "" {
		return
	}
	lower := strings.ToLower(w.context)
	pos := strings.Index(lower, strings.ToLower(match))
	if pos < 0 {
		return
	}
	start := utf8.RuneCountInString(lower[:pos])
	end := start + utf8.RuneCountInString(match)
	for _, source := range w.sources {
		if source.start <= start && end <= source.end {
			row.EvidenceStep = source.step
			break
		}
	}
	text := []rune(w.context)
	row.Match = string(text[start:end])
	row.Excerpt = string(text[max(0, start-42):min(len(text), end+42)])
}
