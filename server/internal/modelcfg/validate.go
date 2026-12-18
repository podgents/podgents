package modelcfg

import (
	"net/url"
	"sort"
	"strings"
	"unicode/utf8"

	v1 "github.com/podgents/podgents/contracts/go/v1"
)

// piThinkingLevels is the canonical reasoning level order accepted by the bundled runtime.
var piThinkingLevels = []string{"minimal", "low", "medium", "high", "xhigh", "max"}

// endpoint validates the base URL and protocol for listing or saving models.
func endpoint(in Write) (string, string, error) {
	baseURL := strings.TrimSpace(in.BaseURL)
	parsed, err := url.Parse(baseURL)
	if err != nil || parsed.Host == "" || (parsed.Scheme != "http" && parsed.Scheme != "https") {
		return "", "", v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "base_url"})
	}
	api := strings.TrimSpace(in.API)
	if api == "" {
		api = APIOpenAICompletions
	}
	if !allowedAPIs[api] {
		return "", "", v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "api"})
	}
	return strings.TrimRight(baseURL, "/"), api, nil
}

// normalize validates and canonicalizes a model service write payload.
func normalize(in Write) (string, string, []Model, string, error) {
	baseURL, api, err := endpoint(in)
	if err != nil {
		return "", "", nil, "", err
	}
	if len(in.Models) == 0 || len(in.Models) > MaxModels {
		return "", "", nil, "", v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "models"})
	}
	models := make([]Model, 0, len(in.Models))
	seen := make(map[string]bool, len(in.Models))
	for _, item := range in.Models {
		id := strings.TrimSpace(item.ID)
		if id == "" || utf8.RuneCountInString(id) > 120 {
			return "", "", nil, "", v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "models", "reason": "invalid_id"})
		}
		if seen[id] {
			return "", "", nil, "", v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "models", "reason": "duplicate_id"})
		}
		seen[id] = true
		model := Model{ID: id, Name: strings.TrimSpace(item.Name), Reasoning: item.Reasoning, Vision: item.Vision}
		if utf8.RuneCountInString(model.Name) > 80 {
			return "", "", nil, "", v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "models", "reason": "invalid_name"})
		}
		if item.ContextWindow < 0 || item.ContextWindow > 2_000_000 {
			return "", "", nil, "", v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "models", "reason": "invalid_context_window"})
		}
		if item.MaxTokens < 0 || item.MaxTokens > 1_000_000 {
			return "", "", nil, "", v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "models", "reason": "invalid_max_tokens"})
		}
		model.ContextWindow = item.ContextWindow
		model.MaxTokens = item.MaxTokens
		model.ThinkingLevels = normalizeThinkingLevels(item.ThinkingLevels)
		if len(model.ThinkingLevels) > 0 {
			model.Reasoning = true
		}
		models = append(models, model)
	}
	sort.SliceStable(models, func(i, j int) bool { return models[i].ID < models[j].ID })

	defaultModel := strings.TrimSpace(in.DefaultModel)
	if defaultModel == "" {
		defaultModel = models[0].ID
	}
	if !seen[defaultModel] {
		return "", "", nil, "", v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "default_model"})
	}
	return baseURL, api, models, defaultModel, nil
}

func normalizeThinkingLevels(levels []string) []string {
	if len(levels) == 0 {
		return nil
	}
	declared := make(map[string]bool, len(levels))
	for _, level := range levels {
		declared[strings.ToLower(strings.TrimSpace(level))] = true
	}
	out := make([]string, 0, len(piThinkingLevels))
	for _, level := range piThinkingLevels {
		if declared[level] {
			out = append(out, level)
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

func maskedSecret(value string) bool {
	if utf8.RuneCountInString(value) < 4 {
		return false
	}
	for _, r := range value {
		switch r {
		case '•', '*', '·', '●':
		default:
			return false
		}
	}
	return true
}
