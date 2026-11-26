// Package routing evaluates a work group's ordered collaboration rules.
//
// A rule maps a declared handoff outcome, a natural-language condition, or the
// default case to one action: hand work to a fixed agent, let the current agent
// choose within a set, or end the chain. The same rules are used by live topic
// handoffs and by workflow steps.
package routing

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/google/uuid"

	v1 "github.com/podgents/podgents/contracts/go/v1"
)

const (
	WhenOutcome = "outcome"
	WhenJudge   = "judge"
	WhenAlways  = "always"

	ActionHandoff    = "handoff"
	ActionChoose     = "choose"
	ActionEnd        = "end"
	ActionAutomation = "automation"

	DecidedByAgent = "agent"
	DecidedByModel = "model"
	DecidedByRule  = "rule"

	maxRules          = 32
	maxOutcomeRunes   = 40
	maxConditionRunes = 2000
)

// Rule is one ordered entry in a group's collaboration rules.
type Rule struct {
	ID   string `json:"id"`
	When When   `json:"when"`
	Then Then   `json:"then"`
}

// When selects the cases a rule applies to.
type When struct {
	Kind      string `json:"kind"`
	Value     string `json:"value,omitempty"`
	Condition string `json:"condition,omitempty"`
}

// Then is the action taken when a rule matches. AgentIDs is the fixed target for
// handoff and the allowed set for choose; an empty set in choose means the roster.
type Then struct {
	Action       string   `json:"action"`
	AgentIDs     []string `json:"agent_ids"`
	AutomationID string   `json:"automation_id,omitempty"`
}

// Input is one routing request.
type Input struct {
	Outcome      string
	Note         string
	ToAgentID    string
	Roster       []string
	JudgeContext string
}

// Judge decides a natural-language condition. It is called only for judge rules.
type Judge func(ctx context.Context, condition, contextText string) (bool, error)

// Decision is the recorded result of evaluating the rules.
type Decision struct {
	RuleID       string
	Outcome      string
	Action       string
	AgentIDs     []string
	AutomationID string
	DecidedBy    string
	Condition    string
	InputText    string
	InputDigest  string
}

// Error describes a rule validation failure.
type Error struct {
	Field   string
	Reason  string
	AgentID string
}

func (e *Error) Error() string {
	if e.AgentID != "" {
		return fmt.Sprintf("routing: %s (%s, agent %s)", e.Reason, e.Field, e.AgentID)
	}
	return fmt.Sprintf("routing: %s (%s)", e.Reason, e.Field)
}

// NoRouteError reports that no rule matched the request.
type NoRouteError struct {
	Outcomes []string
}

func (e *NoRouteError) Error() string {
	return "routing: no route"
}

var (
	ErrUndetermined     = errors.New("routing: condition undetermined")
	ErrTargetRequired   = errors.New("routing: target required")
	ErrTargetNotAllowed = errors.New("routing: target not allowed")
)

// Default returns the open handoff rule used by groups without explicit rules:
// the current agent chooses any roster member.
func Default(roster []string) []Rule {
	return []Rule{{
		ID:   uuid.NewString(),
		When: When{Kind: WhenAlways},
		Then: Then{Action: ActionChoose, AgentIDs: []string{}},
	}}
}

// Normalize validates and canonicalizes rules against the current roster.
func Normalize(rules []Rule, roster []string) ([]Rule, error) {
	if len(rules) == 0 {
		return Default(roster), nil
	}
	if len(rules) > maxRules {
		return nil, &Error{Field: "routing_rules", Reason: "too_many_rules"}
	}
	knownAgent := make(map[string]bool, len(roster))
	for _, agentID := range roster {
		knownAgent[agentID] = true
	}
	seenID := make(map[string]bool, len(rules))
	seenOutcome := make(map[string]bool, len(rules))
	alwaysAt := -1
	for index := range rules {
		rule := &rules[index]
		rule.ID = strings.TrimSpace(rule.ID)
		if rule.ID == "" {
			rule.ID = uuid.NewString()
		}
		if seenID[rule.ID] {
			return nil, &Error{Field: "routing_rules", Reason: "duplicate_rule_id"}
		}
		seenID[rule.ID] = true
		rule.When.Kind = strings.TrimSpace(rule.When.Kind)
		rule.When.Value = strings.TrimSpace(rule.When.Value)
		rule.When.Condition = strings.TrimSpace(rule.When.Condition)
		switch rule.When.Kind {
		case WhenOutcome:
			if rule.When.Value == "" {
				return nil, &Error{Field: "routing_rules", Reason: "outcome_required"}
			}
			if len([]rune(rule.When.Value)) > maxOutcomeRunes {
				return nil, &Error{Field: "routing_rules", Reason: "outcome_too_long"}
			}
			key := strings.ToLower(rule.When.Value)
			if seenOutcome[key] {
				return nil, &Error{Field: "routing_rules", Reason: "duplicate_outcome"}
			}
			seenOutcome[key] = true
			rule.When.Condition = ""
		case WhenJudge:
			if rule.When.Condition == "" {
				return nil, &Error{Field: "routing_rules", Reason: "condition_required"}
			}
			if len([]rune(rule.When.Condition)) > maxConditionRunes {
				return nil, &Error{Field: "routing_rules", Reason: "condition_too_long"}
			}
			rule.When.Value = ""
		case WhenAlways:
			if alwaysAt >= 0 {
				return nil, &Error{Field: "routing_rules", Reason: "multiple_defaults"}
			}
			alwaysAt = index
			rule.When.Value = ""
			rule.When.Condition = ""
		default:
			return nil, &Error{Field: "routing_rules", Reason: "unknown_when"}
		}
		rule.Then.Action = strings.TrimSpace(rule.Then.Action)
		rule.Then.AutomationID = strings.TrimSpace(rule.Then.AutomationID)
		rule.Then.AgentIDs = uniqueStrings(rule.Then.AgentIDs)
		switch rule.Then.Action {
		case ActionHandoff:
			if len(rule.Then.AgentIDs) != 1 {
				return nil, &Error{Field: "routing_rules", Reason: "handoff_needs_one_target"}
			}
			if !knownAgent[rule.Then.AgentIDs[0]] {
				return nil, &Error{Field: "routing_rules", Reason: "handoff_target_not_in_roster", AgentID: rule.Then.AgentIDs[0]}
			}
		case ActionChoose:
			for _, agentID := range rule.Then.AgentIDs {
				if !knownAgent[agentID] {
					return nil, &Error{Field: "routing_rules", Reason: "choose_target_not_in_roster", AgentID: agentID}
				}
			}
		case ActionEnd:
			rule.Then.AgentIDs = []string{}
			rule.Then.AutomationID = ""
		case ActionAutomation:
			rule.Then.AgentIDs = []string{}
			if rule.Then.AutomationID == "" {
				return nil, &Error{Field: "routing_rules", Reason: "automation_required"}
			}
			if _, err := uuid.Parse(rule.Then.AutomationID); err != nil {
				return nil, &Error{Field: "routing_rules", Reason: "invalid_automation_id"}
			}
		default:
			return nil, &Error{Field: "routing_rules", Reason: "unknown_action"}
		}
		if rule.Then.Action != ActionAutomation {
			rule.Then.AutomationID = ""
		}
	}
	if alwaysAt >= 0 && alwaysAt != len(rules)-1 {
		return nil, &Error{Field: "routing_rules", Reason: "default_not_last"}
	}
	return rules, nil
}

// Outcomes lists the declared outcome labels in rule order.
func Outcomes(rules []Rule) []string {
	seen := map[string]bool{}
	out := make([]string, 0)
	for _, rule := range rules {
		if rule.When.Kind != WhenOutcome || rule.When.Value == "" || seen[strings.ToLower(rule.When.Value)] {
			continue
		}
		seen[strings.ToLower(rule.When.Value)] = true
		out = append(out, rule.When.Value)
	}
	return out
}

// Decide evaluates rules in order. A declared outcome matches outcome rules and
// then the default; without an outcome, judge rules run before the default.
func Decide(ctx context.Context, rules []Rule, in Input, judge Judge) (Decision, error) {
	rule, decidedBy, err := match(ctx, rules, in, judge)
	if err != nil {
		return Decision{}, err
	}
	decision := Decision{
		RuleID: rule.ID, Outcome: strings.TrimSpace(in.Outcome), Action: rule.Then.Action,
		AutomationID: rule.Then.AutomationID, DecidedBy: decidedBy, Condition: rule.When.Condition,
	}
	switch rule.Then.Action {
	case ActionHandoff:
		target := rule.Then.AgentIDs[0]
		if in.ToAgentID != "" && in.ToAgentID != target {
			return Decision{}, ErrTargetNotAllowed
		}
		decision.AgentIDs = []string{target}
	case ActionChoose:
		allowed := rule.Then.AgentIDs
		if len(allowed) == 0 {
			allowed = in.Roster
		}
		if in.ToAgentID == "" {
			return Decision{}, ErrTargetRequired
		}
		if !contains(allowed, in.ToAgentID) {
			return Decision{}, ErrTargetNotAllowed
		}
		decision.AgentIDs = []string{in.ToAgentID}
	case ActionEnd:
		if in.ToAgentID != "" {
			return Decision{}, ErrTargetNotAllowed
		}
		decision.AgentIDs = []string{}
	case ActionAutomation:
		if in.ToAgentID != "" {
			return Decision{}, ErrTargetNotAllowed
		}
		decision.AgentIDs = []string{}
	}
	payload, _ := json.Marshal(struct {
		Outcome   string `json:"outcome"`
		Note      string `json:"note"`
		ToAgentID string `json:"to_agent_id"`
		Context   string `json:"context"`
	}{decision.Outcome, in.Note, in.ToAgentID, in.JudgeContext})
	decision.InputText = string(payload)
	sum := sha256.Sum256(payload)
	decision.InputDigest = hex.EncodeToString(sum[:])
	return decision, nil
}

func match(ctx context.Context, rules []Rule, in Input, judge Judge) (Rule, string, error) {
	declared := strings.TrimSpace(in.Outcome) != ""
	for _, rule := range rules {
		switch rule.When.Kind {
		case WhenOutcome:
			if declared && strings.EqualFold(rule.When.Value, in.Outcome) {
				return rule, DecidedByAgent, nil
			}
		case WhenJudge:
			if declared {
				continue
			}
			if judge == nil {
				return Rule{}, "", ErrUndetermined
			}
			matched, err := judge(ctx, rule.When.Condition, in.JudgeContext)
			if err != nil {
				return Rule{}, "", fmt.Errorf("%w: %v", ErrUndetermined, err)
			}
			if matched {
				return rule, DecidedByModel, nil
			}
		case WhenAlways:
			return rule, DecidedByRule, nil
		}
	}
	return Rule{}, "", &NoRouteError{Outcomes: Outcomes(rules)}
}

// APIError maps validation and routing failures to the public error contract.
func APIError(err error) error {
	var ruleErr *Error
	if errors.As(err, &ruleErr) {
		details := map[string]any{"field": ruleErr.Field, "reason": ruleErr.Reason}
		if ruleErr.AgentID != "" {
			details["agent_id"] = ruleErr.AgentID
		}
		return v1.NewAPIError(v1.ErrInvalidArgument, details)
	}
	var noRoute *NoRouteError
	if errors.As(err, &noRoute) {
		return v1.NewAPIError(v1.ErrConflict, map[string]any{
			"reason": "no_route", "allowed_outcomes": noRoute.Outcomes,
		})
	}
	switch {
	case errors.Is(err, ErrUndetermined):
		return v1.NewAPIError(v1.ErrConflict, map[string]any{"reason": "routing_undetermined"})
	case errors.Is(err, ErrTargetRequired):
		return v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "to_agent_id", "reason": "target_required"})
	case errors.Is(err, ErrTargetNotAllowed):
		return v1.NewAPIError(v1.ErrForbidden, map[string]any{"reason": "handoff_target_not_allowed"})
	default:
		return err
	}
}

func uniqueStrings(values []string) []string {
	seen := make(map[string]bool, len(values))
	out := make([]string, 0, len(values))
	for _, value := range values {
		value = strings.TrimSpace(value)
		if value == "" || seen[value] {
			continue
		}
		seen[value] = true
		out = append(out, value)
	}
	return out
}

func contains(values []string, target string) bool {
	for _, value := range values {
		if value == target {
			return true
		}
	}
	return false
}
