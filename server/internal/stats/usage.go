package stats

import "strconv"

// knownTools lists the execution tool codes allowed by the contract (tool enum in contracts/api/v1/openapi.yaml).
var knownTools = []string{"claude-code", "codex", "pi", "gemini", "qoder", "qoderclicn", "cursor", "codebuddy", "qwen", "kimi", "copilot", "opencode", "deveco", "codearts", "openclaw", "hermes", "reasonix", "kiro", "traecli", "grok", "antigravity", "qwenpaw", "mcode", "dsh", "dim", "zeroclaw", "cline", "kilo", "goose", "command-code", "mistral-vibe", "openhands"}

// marshalNumber emits a JSON number without redundant decimals, so 1284 does not become 1284.0.
func marshalNumber(value float64) ([]byte, error) {
	return []byte(strconv.FormatFloat(value, 'f', -1, 64)), nil
}

// normalizeUsage converts one record's usage into the stats view.
//
// Normalization matches the contract: input_tokens already includes cache (the daemon folds
// cache reads and cache creation into input); the two cache fields are display-only sub-items
// and are never added to the total.
func normalizeUsage(raw map[string]any) (UsageView, bool) {
	if raw == nil {
		return UsageView{Completeness: CompletenessMissing}, false
	}
	completeness, _ := raw["completeness"].(string)
	if completeness == "" {
		completeness = CompletenessMissing
	}
	if completeness == CompletenessMissing {
		return UsageView{Completeness: completeness}, false
	}
	view := UsageView{Completeness: completeness}
	view.InputIncludingCache = intPointer(raw["input_tokens"])
	view.Output = intPointer(raw["output_tokens"])
	view.CacheRead = intPointer(raw["cache_read_tokens"])
	view.CacheCreation = intPointer(raw["cache_creation_tokens"])
	return view, true
}

// intPointer accepts JSON numbers only; non-numeric or missing values return nil, never 0.
func intPointer(value any) *int64 {
	switch typed := value.(type) {
	case float64:
		converted := int64(typed)
		return &converted
	case int64:
		v := typed
		return &v
	case int:
		v := int64(typed)
		return &v
	}
	if raw, ok := value.(interface{ Int64() (int64, error) }); ok {
		if converted, err := raw.Int64(); err == nil {
			return &converted
		}
	}
	return nil
}

// tokensFromAggregates builds Tokens from aggregates: normalized input includes cache, cache is a sub-item only.
// Missing fields return null instead of 0; if some attempts report no usage, completeness drops to partial.
func tokensFromAggregates(attempts, usageSamples int, input, output, cacheRead, cacheCreation *float64,
	inputMissing, outputMissing int) Tokens {
	tokens := Tokens{
		InputIncludingCache: numberFromPointer(input),
		Output:              numberFromPointer(output),
		Total:               sumPointer(input, output),
		CacheRead:           numberFromPointer(cacheRead),
		CacheCreation:       numberFromPointer(cacheCreation),
		Attempts:            attempts,
		UsageSamples:        usageSamples,
	}
	switch {
	case attempts == 0:
		// No attempts means no usage: 0 is the real value.
		tokens.InputIncludingCache = NewNumber(0)
		tokens.Output = NewNumber(0)
		tokens.Total = NewNumber(0)
		tokens.CacheRead = NewNumber(0)
		tokens.CacheCreation = NewNumber(0)
		tokens.Completeness = CompletenessComplete
	case usageSamples == 0:
		tokens.Completeness = CompletenessMissing
		tokens.InputIncludingCache = MissingNumber(ReasonNoUsage)
		tokens.Output = MissingNumber(ReasonNoUsage)
		tokens.Total = MissingNumber(ReasonNoUsage)
		tokens.CacheRead = MissingNumber(ReasonNoUsage)
		tokens.CacheCreation = MissingNumber(ReasonNoUsage)
	default:
		if usageSamples < attempts || inputMissing > 0 || outputMissing > 0 {
			tokens.Completeness = CompletenessPartial
		} else {
			tokens.Completeness = CompletenessComplete
		}
	}
	if usageSamples > 0 && inputMissing > 0 {
		tokens.MissingFields = append(tokens.MissingFields, "input_tokens")
	}
	if usageSamples > 0 && outputMissing > 0 {
		tokens.MissingFields = append(tokens.MissingFields, "output_tokens")
	}
	return tokens
}

// growthRate computes growth versus the previous period; returns null when the previous period is 0.
func growthRate(current, previous int) NullableNumber {
	if previous <= 0 {
		return MissingNumber(ReasonNoSamples)
	}
	return NewNumber(float64(current-previous) / float64(previous) * 100)
}

// successRate computes the success rate: a zero denominator returns null, not 0%.
func successRate(numerator, denominator int) NullableNumber {
	if denominator <= 0 {
		return MissingNumber(ReasonZeroBase)
	}
	return NewNumber(float64(numerator) / float64(denominator) * 100)
}

// mergeCompleteness returns the worst value as the overall completeness.
func mergeCompleteness(values ...string) string {
	merged := CompletenessComplete
	for _, value := range values {
		switch value {
		case "":
			continue
		case CompletenessMissing:
			return CompletenessMissing
		case CompletenessPartial:
			merged = CompletenessPartial
		}
	}
	return merged
}

// IsKnownTool reports whether a tool code is a valid contract value (used to validate filter params).
func IsKnownTool(tool string) bool {
	if tool == "" {
		return true
	}
	for _, candidate := range knownTools {
		if string(candidate) == tool {
			return true
		}
	}
	return false
}
