package modelcfg

import (
	"strconv"
	"testing"
)

func equalStrings(left, right []string) bool {
	if len(left) != len(right) {
		return false
	}
	for index := range left {
		if left[index] != right[index] {
			return false
		}
	}
	return true
}

// Providers describe model metadata in different shapes; discovery fills what is stated and
// leaves the rest empty so the operator can complete it.
func TestParseProviderModelsOpenAICompatible(t *testing.T) {
	body := []byte(`{
		"data": [
			{"id": "gpt-5", "object": "model"},
			{"id": "openai/gpt-5", "name": "GPT-5", "context_length": 400000, "max_completion_tokens": 128000, "supported_parameters": ["reasoning", "tools"]},
			{"id": "text-embedding-3-large", "object": "model"}
		]
	}`)
	models := parseProviderModels(body)
	if len(models) != 2 {
		t.Fatalf("models = %+v, want the two chat models", models)
	}
	// Sorted by id so repeated discovery produces the same catalog.
	if models[0].ID != "gpt-5" || models[1].ID != "openai/gpt-5" {
		t.Fatalf("order = %q, %q", models[0].ID, models[1].ID)
	}
	first, second := models[0], models[1]
	if first.ContextWindow != 0 || first.Reasoning {
		t.Fatalf("unreported metadata must stay empty: %+v", first)
	}
	if second.Name != "GPT-5" || second.ContextWindow != 400000 || second.MaxTokens != 128000 || !second.Reasoning {
		t.Fatalf("reported metadata = %+v", second)
	}
}

// Gateways may report capabilities as an object and limits under "limit"; a strict boolean field
// would fail the whole item and silently return an empty catalog.
func TestParseProviderModelsCapabilityObjects(t *testing.T) {
	body := []byte(`{
		"object": "list",
		"data": [
			{
				"id": "deepseek-v4.1-flash",
				"object": "model",
				"type": "chat",
				"name": "DeepSeek V4.1 Flash 1017",
				"limit": {"context": 1000000, "output": 384000},
				"capabilities": {"tools": {"supported": true}, "reasoning": {"supported": true, "effort": ["low", "high", "max"]}}
			},
			{"id": "embed-model", "type": "embedding"},
			{"id": "plain-bool", "capabilities": {"reasoning": true}}
		]
	}`)
	models := parseProviderModels(body)
	if len(models) != 2 {
		t.Fatalf("models = %+v, want the two chat models", models)
	}
	first := models[0]
	if first.ID != "deepseek-v4.1-flash" || first.Name != "DeepSeek V4.1 Flash 1017" {
		t.Fatalf("id/name = %q/%q", first.ID, first.Name)
	}
	if first.ContextWindow != 1000000 || first.MaxTokens != 384000 {
		t.Fatalf("limits = %d/%d", first.ContextWindow, first.MaxTokens)
	}
	if !first.Reasoning {
		t.Fatal("reasoning support must be read from the capability object")
	}
	if want := []string{"low", "high", "max"}; !equalStrings(first.ThinkingLevels, want) {
		t.Fatalf("levels = %v, want %v", first.ThinkingLevels, want)
	}
	if !models[1].Reasoning || models[1].ThinkingLevels != nil {
		t.Fatalf("boolean capability = %+v", models[1])
	}
}

func TestParseProviderModelsVision(t *testing.T) {
	body := []byte(`{
		"data": [
			{"id": "deepseek-v4.1-flash", "architecture": {"input_modalities": ["text", "image"]}},
			{"id": "magpie-vision", "modalities": {"input": ["text", "image"]}},
			{"id": "cap-vision", "capabilities": {"vision": {"supported": true}}},
			{"id": "text-only", "architecture": {"input_modalities": ["text"]}}
		]
	}`)
	models := parseProviderModels(body)
	byID := map[string]Model{}
	for _, model := range models {
		byID[model.ID] = model
	}
	for _, id := range []string{"deepseek-v4.1-flash", "magpie-vision", "cap-vision"} {
		if !byID[id].Vision {
			t.Fatalf("%s vision = false, want true", id)
		}
	}
	if byID["text-only"].Vision {
		t.Fatalf("text-only vision = true, want false")
	}
}

func TestParseProviderModelsDropsUnknownLevels(t *testing.T) {
	body := []byte(`{"data": [{"id": "m", "capabilities": {"reasoning": {"supported": true, "effort": ["high", "bogus", "low"]}}}]}`)
	models := parseProviderModels(body)
	if len(models) != 1 || !equalStrings(models[0].ThinkingLevels, []string{"low", "high"}) {
		t.Fatalf("levels = %+v, want pi levels in pi order", models)
	}
}

// One unexpected type must not drop a model: numbers may arrive as strings, limits as a single
// number, and capabilities as an object or a boolean.
func TestParseProviderModelsToleratesTypes(t *testing.T) {
	body := []byte(`{
		"data": [
			{"id": "a", "limit": 200000, "context_length": "300000", "thinking": {"supported": true, "effort": "max"}},
			{"id": "b", "limit": "65536", "max_tokens": "8192", "capabilities": {"reasoning": true}},
			{"id": 123, "name": "Numeric ID"},
			{"id": "c", "limit": {"context": "1000", "output": 500}, "capabilities": {"reasoning": {"supported": true, "effort": ["low"]}}}
		]
	}`)
	models := parseProviderModels(body)
	if len(models) != 4 {
		t.Fatalf("models = %+v, want every entry kept", models)
	}
	byID := map[string]Model{}
	for _, model := range models {
		byID[model.ID] = model
	}
	if a := byID["a"]; a.ContextWindow != 300000 || !a.Reasoning || !equalStrings(a.ThinkingLevels, []string{"max"}) {
		t.Fatalf("a = %+v", a)
	}
	if b := byID["b"]; b.ContextWindow != 65536 || b.MaxTokens != 8192 || !b.Reasoning {
		t.Fatalf("b = %+v", b)
	}
	if numeric := byID["123"]; numeric.Name != "Numeric ID" {
		t.Fatalf("numeric id = %+v", numeric)
	}
	if c := byID["c"]; c.ContextWindow != 1000 || c.MaxTokens != 500 || !equalStrings(c.ThinkingLevels, []string{"low"}) {
		t.Fatalf("c = %+v", c)
	}
}

func TestParseProviderModelsGoogle(t *testing.T) {
	body := []byte(`{
		"models": [
			{"name": "models/gemini-2.5-pro", "displayName": "Gemini 2.5 Pro", "inputTokenLimit": 1048576, "outputTokenLimit": 65536, "thinking": true, "supportedGenerationMethods": ["generateContent"]},
			{"name": "models/text-embedding-004", "displayName": "Embedding", "supportedGenerationMethods": ["embedContent"]}
		]
	}`)
	models := parseProviderModels(body)
	if len(models) != 1 {
		t.Fatalf("models = %+v, want only the chat model", models)
	}
	model := models[0]
	if model.ID != "gemini-2.5-pro" || model.Name != "Gemini 2.5 Pro" {
		t.Fatalf("id/name = %q/%q", model.ID, model.Name)
	}
	if model.ContextWindow != 1048576 || model.MaxTokens != 65536 || !model.Reasoning {
		t.Fatalf("metadata = %+v", model)
	}
}

func TestParseProviderModelsAnthropic(t *testing.T) {
	body := []byte(`{"data": [{"id": "claude-sonnet-4-5", "display_name": "Claude Sonnet 4.5", "type": "model"}]}`)
	models := parseProviderModels(body)
	if len(models) != 1 || models[0].ID != "claude-sonnet-4-5" || models[0].Name != "Claude Sonnet 4.5" {
		t.Fatalf("models = %+v", models)
	}
	if models[0].ContextWindow != 0 {
		t.Fatalf("context must stay empty when the provider does not report it: %+v", models[0])
	}
}

func TestParseProviderModelsBareList(t *testing.T) {
	models := parseProviderModels([]byte(`["a-model", "b-model"]`))
	if len(models) != 2 || models[0].ID != "a-model" || models[1].ID != "b-model" {
		t.Fatalf("models = %+v", models)
	}
}

// The catalog is bounded: an endpoint with hundreds of models must not overflow the stored
// configuration.
func TestParseProviderModelsIsBounded(t *testing.T) {
	items := make([]byte, 0, MaxModels*40)
	items = append(items, '[')
	for index := 0; index < MaxModels+10; index++ {
		if index > 0 {
			items = append(items, ',')
		}
		items = append(items, []byte(`{"id":"model-`+strconv.Itoa(index)+`"}`)...)
	}
	items = append(items, ']')
	if models := parseProviderModels(items); len(models) != MaxModels {
		t.Fatalf("len = %d, want %d", len(models), MaxModels)
	}
}
