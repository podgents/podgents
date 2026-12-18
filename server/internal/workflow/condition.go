package workflow

import (
	"fmt"
	"strings"
)

// evaluate asks the helper model for a yes/no decision. When disabled or unavailable,
// a local rule set handles quoted substring, empty, and success/failure phrases.
func (ex *execution) evaluate(condition string) (bool, error) {
	if strings.HasPrefix(condition, "gate.") {
		return ex.gate.matches(condition)
	}
	contextText := ex.contextText()
	if ex.service.llm != nil && ex.service.llm.Enabled() {
		answer, err := ex.service.llm.GenerateText(ex.ctx,
			"You decide a natural-language condition for an automation engine. Answer with exactly one word: YES or NO. Use only the supplied context.",
			"Condition:\n"+condition+"\n\nContext:\n"+truncateRunes(contextText, 12000))
		if err == nil {
			if value, ok := parseDecision(answer); ok {
				return value, nil
			}
		} else {
			if interrupt := ex.ctxInterruption(); interrupt != nil {
				return false, interrupt
			}
			ex.service.logger().Warn("workflow_condition_model_failed", "error", err)
		}
	}
	if value, ok := localDecision(condition, contextText); ok {
		return value, nil
	}
	return false, fmt.Errorf("workflow: condition needs a helper model")
}

func parseDecision(answer string) (bool, bool) {
	value := strings.ToLower(strings.TrimSpace(answer))
	value = strings.Trim(value, "。.!！\"'`")
	switch {
	case value == "yes" || value == "true" || value == "是" || strings.HasPrefix(value, "yes,") ||
		strings.HasPrefix(value, "yes.") || strings.HasPrefix(value, "是的"):
		return true, true
	case value == "no" || value == "false" || value == "否" || value == "不是" ||
		strings.HasPrefix(value, "no,") || strings.HasPrefix(value, "no.") || strings.HasPrefix(value, "不是"):
		return false, true
	}
	return false, false
}

func localDecision(condition, contextText string) (bool, bool) {
	value, ok, _ := explainLocalDecision(condition, contextText)
	return value, ok
}

type decisionEvidence struct {
	match   string
	noMatch bool
}

func explainLocalDecision(condition, contextText string) (value, decided bool, evidence decisionEvidence) {
	text := strings.ToLower(condition)
	quoted := quotedFragments(condition)
	negative := containsAny(text, "不包含", "不含", "没有包含", "没有提到", "does not contain", "not contain", "doesn't contain", "not include", "without")
	positive := containsAny(text, "包含", "含有", "提到", "出现", "contains", "includes", "mentions")
	if len(quoted) > 0 && (positive || negative) {
		lowerContext := strings.ToLower(contextText)
		for _, fragment := range quoted {
			if strings.Contains(lowerContext, strings.ToLower(fragment)) {
				return !negative, true, decisionEvidence{match: fragment}
			}
		}
		return negative, true, decisionEvidence{noMatch: true}
	}
	if containsAny(text, "不为空", "有内容", "not empty", "non-empty") {
		return strings.TrimSpace(contextText) != "", true, decisionEvidence{}
	}
	if containsAny(text, "为空", "没有内容", "empty", "blank") {
		return strings.TrimSpace(contextText) == "", true, decisionEvidence{}
	}
	success := containsAny(text, "成功", "succeeded", "successful")
	if success || containsAny(text, "失败", "failed", "error") {
		lowerContext := strings.ToLower(contextText)
		for _, fragment := range []string{"失败", "failed", "error"} {
			if strings.Contains(lowerContext, fragment) {
				return !success, true, decisionEvidence{match: fragment}
			}
		}
		return success && strings.TrimSpace(contextText) != "", true, decisionEvidence{}
	}
	return false, false, decisionEvidence{}
}

func quotedFragments(value string) []string {
	pairs := [][2]string{{"「", "」"}, {"“", "”"}, {"\"", "\""}, {"'", "'"}, {"`", "`"}}
	out := make([]string, 0)
	for _, pair := range pairs {
		rest := value
		for {
			start := strings.Index(rest, pair[0])
			if start < 0 {
				break
			}
			rest = rest[start+len(pair[0]):]
			end := strings.Index(rest, pair[1])
			if end < 0 {
				break
			}
			fragment := strings.TrimSpace(rest[:end])
			if fragment != "" {
				out = append(out, fragment)
			}
			rest = rest[end+len(pair[1]):]
		}
	}
	return out
}

func containsAny(value string, needles ...string) bool {
	for _, needle := range needles {
		if strings.Contains(value, needle) {
			return true
		}
	}
	return false
}
