package modelcfg

import (
	"encoding/json"
	"sort"
	"strconv"
	"strings"
	"unicode/utf8"
)

// providerModel is the normalized view of one entry in a model listing.
//
// Providers disagree about names and only some report metadata: OpenAI-compatible gateways
// usually return ids only, OpenRouter adds context and capability fields, Google uses camelCase
// limits, and Anthropic returns display names. It is filled field by field from raw JSON so one
// unexpected type (a stringified number, a capability object) cannot drop the whole model.
type providerModel struct {
	ID               string
	Model            string
	Name             string
	DisplayName      string
	DisplayNameCamel string
	Type             string

	ContextLength       int
	ContextWindow       int
	MaxContextLength    int
	MaxInputTokens      int
	InputTokenLimit     int
	MaxOutputTokens     int
	MaxCompletionTokens int
	OutputTokenLimit    int
	OutputTokensLimit   int
	MaxTokens           int

	SupportedParameters        []string
	SupportedGenerationMethods []string
	InputModalities            []string
	Thinking                   bool
	ThinkingLevels             []string
	Vision                     bool

	// Capabilities are kept raw: some endpoints report a boolean, others an object with
	// supported/effort.
	Capabilities struct {
		Reasoning  json.RawMessage
		Thinking   json.RawMessage
		Vision     json.RawMessage
		Image      json.RawMessage
		ImageInput json.RawMessage
		Multimodal json.RawMessage
	}
	Limit       struct{ Context, Output int }
	TopProvider struct{ ContextLength, MaxCompletionTokens int }
}

// parseProviderModels normalizes a model listing into the workspace catalog.
//
// It keeps only what the provider states: ids always, display name, context window, output limit
// and reasoning support when present. Everything else stays empty for the operator to fill in.
func parseProviderModels(body []byte) []Model {
	items := decodeModelItems(body)
	out := make([]Model, 0, len(items))
	seen := make(map[string]bool, len(items))
	for _, item := range items {
		model := normalizeDetected(item)
		if model.ID == "" || seen[model.ID] {
			continue
		}
		seen[model.ID] = true
		out = append(out, model)
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	if len(out) > MaxModels {
		out = out[:MaxModels]
	}
	return out
}

// decodeModelItems accepts the three listing shapes: {"data": [...]}, {"models": [...]}, or a
// bare array. Items may be objects or plain strings.
func decodeModelItems(body []byte) []providerModel {
	var envelope struct {
		Data   []json.RawMessage `json:"data"`
		Models []json.RawMessage `json:"models"`
	}
	if err := json.Unmarshal(body, &envelope); err == nil {
		if len(envelope.Data) > 0 {
			return decodeItems(envelope.Data)
		}
		if len(envelope.Models) > 0 {
			return decodeItems(envelope.Models)
		}
	}
	var bare []json.RawMessage
	if err := json.Unmarshal(body, &bare); err == nil {
		return decodeItems(bare)
	}
	return nil
}

func decodeItems(raw []json.RawMessage) []providerModel {
	items := make([]providerModel, 0, len(raw))
	for _, entry := range raw {
		var text string
		if json.Unmarshal(entry, &text) == nil {
			items = append(items, providerModel{ID: text})
			continue
		}
		fields, ok := objectField(entry)
		if !ok {
			continue
		}
		items = append(items, decodeItem(fields))
	}
	return items
}

// decodeItem reads the known fields with permissive helpers; a field with an unexpected type is
// skipped instead of failing the entry.
func decodeItem(fields map[string]json.RawMessage) providerModel {
	item := providerModel{
		ID:                         textValue(fields["id"]),
		Model:                      textValue(fields["model"]),
		Name:                       textValue(fields["name"]),
		DisplayName:                textValue(fields["display_name"]),
		DisplayNameCamel:           textValue(fields["displayName"]),
		Type:                       textValue(fields["type"]),
		ContextLength:              intValue(fields["context_length"]),
		ContextWindow:              intValue(fields["context_window"]),
		MaxContextLength:           intValue(fields["max_context_length"]),
		MaxInputTokens:             intValue(fields["max_input_tokens"]),
		InputTokenLimit:            intValue(fields["inputTokenLimit"]),
		MaxOutputTokens:            intValue(fields["max_output_tokens"]),
		MaxCompletionTokens:        intValue(fields["max_completion_tokens"]),
		OutputTokenLimit:           intValue(fields["outputTokenLimit"]),
		OutputTokensLimit:          intValue(fields["output_token_limit"]),
		MaxTokens:                  intValue(fields["max_tokens"]),
		SupportedParameters:        stringList(fields["supported_parameters"]),
		SupportedGenerationMethods: stringList(fields["supportedGenerationMethods"]),
		InputModalities:            append(stringList(fields["input_modalities"]), stringList(fields["input"])...),
	}
	item.Thinking, item.ThinkingLevels = reasoningCapability(fields["thinking"])
	item.Vision, _ = reasoningCapability(fields["vision"])
	if architecture, ok := objectField(fields["architecture"]); ok {
		item.InputModalities = append(item.InputModalities, stringList(architecture["input_modalities"])...)
	}
	if modalities, ok := objectField(fields["modalities"]); ok {
		item.InputModalities = append(item.InputModalities, stringList(modalities["input"])...)
	}
	if capabilities, ok := objectField(fields["capabilities"]); ok {
		item.Capabilities.Reasoning = capabilities["reasoning"]
		item.Capabilities.Thinking = capabilities["thinking"]
		item.Capabilities.Vision = capabilities["vision"]
		item.Capabilities.Image = capabilities["image"]
		item.Capabilities.ImageInput = capabilities["image_input"]
		item.Capabilities.Multimodal = capabilities["multimodal"]
	}
	item.Limit.Context, item.Limit.Output = limitValues(fields["limit"])
	if provider, ok := objectField(fields["top_provider"]); ok {
		item.TopProvider.ContextLength = intValue(provider["context_length"])
		item.TopProvider.MaxCompletionTokens = intValue(provider["max_completion_tokens"])
	}
	return item
}

func normalizeDetected(item providerModel) Model {
	id := strings.TrimSpace(firstNonEmpty(item.ID, item.Model, item.Name))
	id = strings.TrimPrefix(id, "models/")
	// Google lists every served model, including embedders; those cannot drive an Agent.
	if len(item.SupportedGenerationMethods) > 0 && !containsFold(item.SupportedGenerationMethods, "generateContent") {
		return Model{}
	}
	if id == "" || utf8.RuneCountInString(id) > 120 || nonChatModel(id) || nonChatType(item.Type) {
		return Model{}
	}
	model := Model{ID: id}
	name := strings.TrimSpace(firstNonEmpty(item.DisplayNameCamel, item.DisplayName, item.Name))
	name = strings.TrimPrefix(name, "models/")
	if name != "" && name != id && utf8.RuneCountInString(name) <= 80 {
		model.Name = name
	}
	context := firstPositive(item.ContextLength, item.ContextWindow, item.MaxContextLength,
		item.MaxInputTokens, item.InputTokenLimit, item.Limit.Context, item.TopProvider.ContextLength)
	if context > 0 && context <= 2_000_000 {
		model.ContextWindow = context
	}
	maxOutput := firstPositive(item.MaxOutputTokens, item.MaxCompletionTokens, item.OutputTokenLimit,
		item.OutputTokensLimit, item.Limit.Output, item.TopProvider.MaxCompletionTokens, item.MaxTokens)
	if maxOutput > 0 && maxOutput <= 1_000_000 {
		model.MaxTokens = maxOutput
	}
	reasoning, levels := reasoningCapability(item.Capabilities.Reasoning)
	if thinking, thinkingLevels := reasoningCapability(item.Capabilities.Thinking); thinking {
		reasoning = true
		if len(levels) == 0 {
			levels = thinkingLevels
		}
	}
	if item.Thinking || containsReasoningParameter(item.SupportedParameters) {
		reasoning = true
	}
	if len(levels) == 0 {
		levels = item.ThinkingLevels
	}
	model.Reasoning = reasoning
	model.ThinkingLevels = normalizeThinkingLevels(levels)
	if len(model.ThinkingLevels) > 0 {
		model.Reasoning = true
	}
	model.Vision = detectsVision(item)
	return model
}

func detectsVision(item providerModel) bool {
	if item.Vision {
		return true
	}
	for _, raw := range []json.RawMessage{
		item.Capabilities.Vision,
		item.Capabilities.Image,
		item.Capabilities.ImageInput,
		item.Capabilities.Multimodal,
	} {
		if supported, _ := reasoningCapability(raw); supported {
			return true
		}
	}
	if containsFold(item.InputModalities, "image") || containsFold(item.InputModalities, "vision") {
		return true
	}
	return containsFold(item.SupportedParameters, "vision") || containsFold(item.SupportedParameters, "image")
}

// reasoningCapability reads a capability that may be a boolean or an object describing the
// supported effort levels. Effort may itself be a list or a single string.
func reasoningCapability(raw json.RawMessage) (bool, []string) {
	if len(raw) == 0 {
		return false, nil
	}
	var flag bool
	if json.Unmarshal(raw, &flag) == nil {
		return flag, nil
	}
	fields, ok := objectField(raw)
	if !ok {
		return false, nil
	}
	supported := false
	if value := fields["supported"]; len(value) > 0 {
		_ = json.Unmarshal(value, &supported)
	}
	return supported, stringList(fields["effort"])
}

// limitValues accepts {"context","output"}, a single number, or a numeric string for the context
// window: gateways are inconsistent and a wrong type must not drop the model.
func limitValues(raw json.RawMessage) (int, int) {
	if fields, ok := objectField(raw); ok {
		return intValue(fields["context"]), intValue(fields["output"])
	}
	return intValue(raw), 0
}

// textValue accepts a JSON string or number as text; other types are ignored.
func textValue(raw json.RawMessage) string {
	if len(raw) == 0 {
		return ""
	}
	var text string
	if json.Unmarshal(raw, &text) == nil {
		return text
	}
	var number json.Number
	if json.Unmarshal(raw, &number) == nil {
		return number.String()
	}
	return ""
}

// intValue accepts numbers and numeric strings; anything else counts as unreported.
func intValue(raw json.RawMessage) int {
	if len(raw) == 0 {
		return 0
	}
	var number json.Number
	if json.Unmarshal(raw, &number) == nil {
		if parsed, err := number.Int64(); err == nil {
			return int(parsed)
		}
		if parsed, err := number.Float64(); err == nil {
			return int(parsed)
		}
	}
	var text string
	if json.Unmarshal(raw, &text) == nil {
		trimmed := strings.TrimSpace(text)
		if parsed, err := strconv.ParseInt(trimmed, 10, 64); err == nil {
			return int(parsed)
		}
		if parsed, err := strconv.ParseFloat(trimmed, 64); err == nil {
			return int(parsed)
		}
	}
	return 0
}

// stringList accepts a list of strings or one comma-separated string.
func stringList(raw json.RawMessage) []string {
	if len(raw) == 0 {
		return nil
	}
	var values []string
	if json.Unmarshal(raw, &values) == nil {
		return values
	}
	var single string
	if json.Unmarshal(raw, &single) != nil {
		return nil
	}
	parts := strings.Split(single, ",")
	out := make([]string, 0, len(parts))
	for _, part := range parts {
		if trimmed := strings.TrimSpace(part); trimmed != "" {
			out = append(out, trimmed)
		}
	}
	return out
}

// objectField reads a JSON object; non-objects report ok=false instead of an error.
func objectField(raw json.RawMessage) (map[string]json.RawMessage, bool) {
	if len(raw) == 0 {
		return nil, false
	}
	var fields map[string]json.RawMessage
	if json.Unmarshal(raw, &fields) != nil {
		return nil, false
	}
	return fields, true
}

// nonChatType drops entries an endpoint labels as non-conversational (embeddings, images,
// speech). Unknown or missing types are kept: most listings do not label chat models at all.
func nonChatType(kind string) bool {
	switch strings.ToLower(strings.TrimSpace(kind)) {
	case "embedding", "embeddings", "image", "image-generation", "audio", "speech", "tts", "moderation", "rerank":
		return true
	}
	return false
}

// nonChatModel drops entries that are obviously not chat models, so an OpenAI catalog does not
// fill the picker with embedders and audio models. Chat-capable models are never filtered.
func nonChatModel(id string) bool {
	lower := strings.ToLower(id)
	for _, marker := range []string{"embedding", "whisper", "tts", "dall-e", "moderation", "rerank", "text-similarity", "text-search"} {
		if strings.Contains(lower, marker) {
			return true
		}
	}
	return false
}

// containsReasoningParameter reports providers that declare a reasoning/thinking parameter.
func containsReasoningParameter(parameters []string) bool {
	for _, parameter := range parameters {
		switch strings.ToLower(strings.TrimSpace(parameter)) {
		case "reasoning", "include_reasoning", "reasoning_effort", "thinking":
			return true
		}
	}
	return false
}

func containsFold(values []string, want string) bool {
	for _, value := range values {
		if strings.EqualFold(strings.TrimSpace(value), want) {
			return true
		}
	}
	return false
}

func firstNonEmpty(values ...string) string {
	for _, value := range values {
		if strings.TrimSpace(value) != "" {
			return value
		}
	}
	return ""
}

func firstPositive(values ...int) int {
	for _, value := range values {
		if value > 0 {
			return value
		}
	}
	return 0
}
