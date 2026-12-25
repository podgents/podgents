package tools

import (
	"context"
	"encoding/json"
	"os"
	"regexp"
	"strings"
	"time"
)

// ModelOption is an optional model reported by the tool itself, along with its configurable options.
//
// Data must come from the tool: report it when readable; otherwise leave it empty and let the UI fall back to free-form input.
// The platform does not ship a preset model list and does not treat "unreadable" as "unsupported".
type ModelOption struct {
	// ID is the value passed directly to the tool's --model (alias or full model identifier).
	ID string `json:"id"`
	// Label is the display name from the tool; the UI shows ID when empty.
	Label string `json:"label,omitempty"`
	// ThinkingLevels are the thinking levels the model supports; empty means no configurable thinking levels.
	ThinkingLevels []string `json:"thinking_levels,omitempty"`
	// DefaultThinkingLevel is the default thinking level from the tool (may be empty).
	DefaultThinkingLevel string `json:"default_thinking_level,omitempty"`
	// A non-empty FastTier means the model supports fast mode; the value is the tool-side tier ID
	// (e.g. Codex's priority). Empty means the model has no faster tier.
	FastTier string `json:"fast_tier,omitempty"`
}

// maxCatalogModels caps the number of reported models so an oversized catalog does not bloat the heartbeat.
const maxCatalogModels = 200

// discoverModels reads the tool's own model catalog. Returns nil on failure without blocking detection.
//
// Each tool must be read through a mechanism it actually provides:
//   - Codex: `codex debug models` outputs the raw model catalog (with thinking levels and tiers);
//   - Pi: per-model thinkingLevelMap from the RPC `get_available_models` (falls back to the `pi --list-models` table);
//   - Gemini: the `--list-models` list of model IDs and display names (falls back to ACP `session/new`);
//   - Antigravity: `agy models` lists available model IDs and display names;
//   - Claude Code: model aliases and `--effort` levels documented in `--help`;
//   - ACP runtimes: `initialize` + `session/new` returns `models.availableModels`.
func (d *Detector) discoverModels(ctx context.Context, tool Tool, path, help string) []ModelOption {
	var models []ModelOption
	switch tool {
	case Codex:
		output, err := d.runWithTimeout(ctx, path, "debug", "models")
		if err != nil && strings.TrimSpace(output) == "" {
			return nil
		}
		models = parseCodexModelCatalog(output)
	case Pi:
		models = d.discoverPiModels(ctx, path)
	case Gemini:
		output, err := d.runWithTimeout(ctx, path, "--list-models")
		if err == nil || strings.TrimSpace(output) != "" {
			models = parseGeminiModelList(output)
		}
		if len(models) == 0 {
			if descriptor, ok := Describe(tool); ok {
				models = d.discoverACPModels(ctx, path, descriptor.LaunchArgs)
			}
		}
	case Antigravity:
		output, err := d.runWithTimeout(ctx, path, "models")
		if err != nil && strings.TrimSpace(output) == "" {
			return nil
		}
		models = parseAntigravityModelList(output)
	case ClaudeCode, CodeBuddy:
		models = parseClaudeModelCatalog(help)
	case Qoder, QoderCN:
		output, err := d.runWithTimeout(ctx, path, "--list-models")
		if err == nil || strings.TrimSpace(output) != "" {
			models = parseQoderModelList(output)
		}
		if len(models) == 0 {
			models = d.discoverACPModels(ctx, path, []string{"--yolo", "--acp"})
		}
	case Cursor:
		output, err := d.runWithTimeout(ctx, path, "--list-models")
		if err == nil || strings.TrimSpace(output) != "" {
			models = parseCursorModelList(output)
		}
	case OpenCode, DevEco, CodeArts:
		output, err := d.runWithTimeout(ctx, path, "models")
		if err == nil || strings.TrimSpace(output) != "" {
			models = parseOpenCodeModelList(output)
		}
	case Copilot:
		models = d.discoverACPModels(ctx, path, []string{"--acp"})
	case OpenClaw:
		output, err := d.runWithTimeout(ctx, path, "agents", "list", "--json")
		if err == nil || strings.TrimSpace(output) != "" {
			models = parseOpenClawModelList(output)
		}
	case DSH:
		output, err := d.runWithTimeout(ctx, path, "--profile", "podgents", "--list-models")
		if err == nil || strings.TrimSpace(output) != "" {
			models = parseDSHModelList(output)
		}
		if len(models) == 0 {
			output, err = d.runWithTimeout(ctx, path, "--profile", "podgents", "--probe")
			if err == nil || strings.TrimSpace(output) != "" {
				models = parseDSHModelList(output)
			}
		}
	case QwenPaw, MiniMaxCode, ZeroClaw, MistralVibe:
		// These ACP runtimes do not support isolated per-session model switching.
		return nil
	case CommandCode:
		if descriptor, ok := Describe(tool); ok && len(descriptor.LaunchArgs) > 0 {
			models = d.discoverACPModels(ctx, path, descriptor.LaunchArgs)
		}
		if len(models) == 0 {
			output, err := d.runWithTimeout(ctx, path, "--no-auto-update", "--list-models")
			if err == nil || strings.TrimSpace(output) != "" {
				models = parseCommandCodeModelList(output)
			}
		}
	case Crush:
		if descriptor, ok := Describe(tool); ok && len(descriptor.LaunchArgs) > 0 {
			models = d.discoverACPModelsWithOptions(ctx, path, descriptor.LaunchArgs, true)
		}
	default:
		if descriptor, ok := Describe(tool); ok && descriptor.Protocol == ProtocolACP && len(descriptor.LaunchArgs) > 0 {
			models = d.discoverACPModels(ctx, path, descriptor.LaunchArgs)
		}
	}
	if len(models) > maxCatalogModels {
		models = models[:maxCatalogModels]
	}
	return models
}

// parseCodexModelCatalog parses the JSON output of `codex debug models`.
func parseCodexModelCatalog(output string) []ModelOption {
	var catalog struct {
		Models []struct {
			Slug                     string `json:"slug"`
			DisplayName              string `json:"display_name"`
			DefaultReasoningLevel    string `json:"default_reasoning_level"`
			SupportedReasoningLevels []struct {
				Effort string `json:"effort"`
			} `json:"supported_reasoning_levels"`
			ServiceTiers []struct {
				ID   string `json:"id"`
				Name string `json:"name"`
			} `json:"service_tiers"`
			Visibility string `json:"visibility"`
		} `json:"models"`
	}
	if err := json.Unmarshal([]byte(strings.TrimSpace(output)), &catalog); err != nil {
		return nil
	}
	models := make([]ModelOption, 0, len(catalog.Models))
	for _, item := range catalog.Models {
		id := strings.TrimSpace(item.Slug)
		if id == "" {
			continue
		}
		if item.Visibility != "" && item.Visibility != "list" {
			continue
		}
		option := ModelOption{ID: id, Label: strings.TrimSpace(item.DisplayName)}
		if option.Label == id {
			option.Label = ""
		}
		for _, level := range item.SupportedReasoningLevels {
			if effort := strings.TrimSpace(level.Effort); effort != "" {
				option.ThinkingLevels = append(option.ThinkingLevels, effort)
			}
		}
		option.DefaultThinkingLevel = strings.TrimSpace(item.DefaultReasoningLevel)
		if !containsString(option.ThinkingLevels, option.DefaultThinkingLevel) {
			option.DefaultThinkingLevel = ""
		}
		// Codex fast mode is the model's own service tier (Fast = priority).
		for _, tier := range item.ServiceTiers {
			name := strings.ToLower(strings.TrimSpace(tier.Name))
			if id := strings.TrimSpace(tier.ID); id != "" && name == "fast" {
				option.FastTier = id
				break
			}
		}
		models = append(models, option)
	}
	return models
}

// parsePiModelList parses the `pi --list-models` table, extracting only model IDs.
//
// The table's thinking column is only yes/no and does not show which levels each model supports; using it to fill in
// a "global level list" would offer options the model cannot do (selecting max actually runs as high). Levels come only from
// piRPCModels reading the tool's own thinkingLevelMap; if unreadable, nothing is reported.
func parsePiModelList(output string) []ModelOption {
	lines := strings.Split(output, "\n")
	models := make([]ModelOption, 0, len(lines))
	for index, line := range lines {
		fields := strings.Fields(line)
		if index == 0 || len(fields) < 3 {
			continue
		}
		provider, model := fields[0], fields[1]
		if provider == "provider" && model == "model" {
			continue
		}
		models = append(models, ModelOption{ID: provider + "/" + model})
	}
	return models
}

// geminiModelLine matches one line of the `gemini --list-models` list, e.g. "gemini-2.5-pro (Gemini 2.5 Pro)".
var geminiModelLine = regexp.MustCompile(`^([a-z0-9][a-z0-9._-]*)\s+\((.+)\)$`)

// parseGeminiModelList reads model IDs and display names from `gemini --list-models`.
// The list advertises no thinking levels, so none are reported and the UI shows no level selector.
func parseGeminiModelList(output string) []ModelOption {
	models := make([]ModelOption, 0, 8)
	seen := map[string]bool{}
	for _, line := range strings.Split(output, "\n") {
		match := geminiModelLine.FindStringSubmatch(strings.TrimSpace(line))
		if match == nil || seen[match[1]] {
			continue
		}
		seen[match[1]] = true
		option := ModelOption{ID: match[1], Label: strings.TrimSpace(match[2])}
		if option.Label == option.ID {
			option.Label = ""
		}
		models = append(models, option)
	}
	return models
}

// antigravityModelLine matches one row of `agy models`:
//   - non-TTY pipe: "gemini-4-neon-high\tGemini 4 Neon (High)"
//   - TTY table:    "gemini-4-neon-high              Gemini 4 Neon (High)"
var (
	antigravityModelLine = regexp.MustCompile(`^([a-z0-9][a-z0-9._:/-]*)(?:\t+|\s{2,})(.+)$`)
	ansiEscapePattern    = regexp.MustCompile(`\x1b\[[0-9;?]*[A-Za-z]`)
)

// parseAntigravityModelList extracts model IDs and display labels from `agy models`.
// The CLI prints a carriage-return spinner in TTY mode and tab-separated rows in non-TTY pipes,
// so each line strips ANSI sequences and keeps only the text after its final `\r`. Thinking tiers
// are encoded directly in each model ID (e.g. `-high`, `-low`), so ThinkingLevels stays empty.
func parseAntigravityModelList(output string) []ModelOption {
	models := make([]ModelOption, 0, 16)
	seen := map[string]bool{}
	for _, rawLine := range strings.Split(output, "\n") {
		if idx := strings.LastIndex(rawLine, "\r"); idx >= 0 {
			rawLine = rawLine[idx+1:]
		}
		line := strings.TrimSpace(ansiEscapePattern.ReplaceAllString(rawLine, ""))
		if line == "" {
			continue
		}
		match := antigravityModelLine.FindStringSubmatch(line)
		if match == nil || seen[match[1]] {
			continue
		}
		seen[match[1]] = true
		option := ModelOption{ID: match[1], Label: strings.TrimSpace(match[2])}
		if option.Label == option.ID {
			option.Label = ""
		}
		models = append(models, option)
	}
	return models
}

const acpDiscoveryTimeout = 6 * time.Second

// discoverACPModels probes an ACP v1 runtime via `initialize` + `session/new` to read
// `result.models.availableModels`. Returns nil if the tool does not report models or times out.
func (d *Detector) discoverACPModels(ctx context.Context, path string, launchArgs []string) []ModelOption {
	return d.discoverACPModelsWithOptions(ctx, path, launchArgs, false)
}

func (d *Detector) discoverACPModelsWithOptions(ctx context.Context, path string, launchArgs []string, scopeThinkingToCurrent bool) []ModelOption {
	if d.RunRPC == nil || len(launchArgs) == 0 {
		return nil
	}
	timeout := min(d.probeTimeout(), acpDiscoveryTimeout)
	probeCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	cwd := os.TempDir()
	initReq := `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":1,"clientInfo":{"name":"podgents-daemon","version":"1"},"clientCapabilities":{}}}`
	sessionParams, _ := json.Marshal(map[string]any{"cwd": cwd, "mcpServers": []any{}})
	sessionReq := `{"jsonrpc":"2.0","id":2,"method":"session/new","params":` + string(sessionParams) + `}`
	output, err := d.RunRPC(probeCtx, path, launchArgs, []string{initReq, sessionReq}, []string{"1", "2"})
	if err != nil && strings.TrimSpace(output) == "" {
		return nil
	}
	return parseACPModelCatalogWithOptions(output, scopeThinkingToCurrent)
}

// acpConfigSelectChoice accepts both flat ACP select options and nested option groups.
type acpConfigSelectChoice struct {
	Value   string `json:"value"`
	ID      string `json:"id"`
	Name    string `json:"name"`
	Label   string `json:"label"`
	Options []struct {
		Value string `json:"value"`
		ID    string `json:"id"`
		Name  string `json:"name"`
		Label string `json:"label"`
	} `json:"options"`
}

func flattenACPConfigChoices(choices []acpConfigSelectChoice) []acpConfigSelectChoice {
	out := make([]acpConfigSelectChoice, 0, len(choices))
	for _, choice := range choices {
		if len(choice.Options) > 0 {
			for _, nested := range choice.Options {
				out = append(out, acpConfigSelectChoice{
					Value: nested.Value,
					ID:    nested.ID,
					Name:  nested.Name,
					Label: nested.Label,
				})
			}
			continue
		}
		out = append(out, choice)
	}
	return out
}

func isACPModelConfigOption(id, category string) bool {
	return strings.EqualFold(strings.TrimSpace(category), "model") || strings.EqualFold(strings.TrimSpace(id), "model")
}

func isACPThinkingConfigOption(id, category string) bool {
	cat := strings.ToLower(strings.TrimSpace(category))
	if cat == "thought_level" || cat == "effort" || cat == "thinking" {
		return true
	}
	lowerID := strings.ToLower(strings.TrimSpace(id))
	return lowerID == "effort" || lowerID == "thinking" || lowerID == "thought_level" || lowerID == "thinking_effort" || lowerID == "reasoning_effort"
}

func parseACPModelCatalog(output string) []ModelOption {
	return parseACPModelCatalogWithOptions(output, false)
}

func parseACPModelCatalogWithOptions(output string, scopeThinkingToCurrent bool) []ModelOption {
	models := make([]ModelOption, 0, 8)
	seen := map[string]bool{}
	var thinkingLevels []string
	defaultThinking := ""
	currentModelID := ""
	addModel := func(rawID, rawName, rawLabel string) {
		id := strings.TrimSpace(rawID)
		if id == "" || seen[id] {
			return
		}
		seen[id] = true
		label := strings.TrimSpace(rawName)
		if label == "" {
			label = strings.TrimSpace(rawLabel)
		}
		if label == id {
			label = ""
		}
		models = append(models, ModelOption{ID: id, Label: label})
	}
	for _, line := range strings.Split(output, "\n") {
		line = strings.TrimSpace(line)
		if !strings.HasPrefix(line, "{") {
			continue
		}
		var frame struct {
			ID     json.RawMessage `json:"id"`
			Result struct {
				Models struct {
					AvailableModels []struct {
						ModelID string `json:"modelId"`
						ID      string `json:"id"`
						Name    string `json:"name"`
						Label   string `json:"label"`
					} `json:"availableModels"`
				} `json:"models"`
				ConfigOptions []struct {
					ID           string                  `json:"id"`
					Category     string                  `json:"category"`
					CurrentValue string                  `json:"currentValue"`
					Options      []acpConfigSelectChoice `json:"options"`
				} `json:"configOptions"`
			} `json:"result"`
		}
		if err := json.Unmarshal([]byte(line), &frame); err != nil {
			continue
		}
		if normalizeRPCID(frame.ID) != "2" {
			continue
		}
		for _, item := range frame.Result.Models.AvailableModels {
			id := strings.TrimSpace(item.ModelID)
			if id == "" {
				id = strings.TrimSpace(item.ID)
			}
			addModel(id, item.Name, item.Label)
		}
		for _, opt := range frame.Result.ConfigOptions {
			choices := flattenACPConfigChoices(opt.Options)
			switch {
			case isACPModelConfigOption(opt.ID, opt.Category):
				if cur := strings.TrimSpace(opt.CurrentValue); cur != "" && currentModelID == "" {
					currentModelID = cur
				}
				for _, choice := range choices {
					id := strings.TrimSpace(choice.Value)
					if id == "" {
						id = strings.TrimSpace(choice.ID)
					}
					addModel(id, choice.Name, choice.Label)
				}
			case isACPThinkingConfigOption(opt.ID, opt.Category):
				for _, choice := range choices {
					val := strings.TrimSpace(choice.Value)
					if val == "" {
						val = strings.TrimSpace(choice.ID)
					}
					if strings.EqualFold(val, "default") {
						continue
					}
					if val != "" && !containsString(thinkingLevels, val) {
						thinkingLevels = append(thinkingLevels, val)
					}
				}
				if def := strings.TrimSpace(opt.CurrentValue); def != "" && !strings.EqualFold(def, "default") && defaultThinking == "" {
					defaultThinking = def
				}
			}
		}
	}
	if len(thinkingLevels) > 0 {
		for i := range models {
			if scopeThinkingToCurrent && models[i].ID != currentModelID {
				continue
			}
			if len(models[i].ThinkingLevels) == 0 {
				models[i].ThinkingLevels = append([]string{}, thinkingLevels...)
			}
			if models[i].DefaultThinkingLevel == "" && containsString(models[i].ThinkingLevels, defaultThinking) {
				models[i].DefaultThinkingLevel = defaultThinking
			}
		}
	}
	return models
}

// piThinkingLevelOrder is pi's own thinking level order, matching the values accepted by `pi --thinking`.
var piThinkingLevelOrder = []string{"off", "minimal", "low", "medium", "high", "xhigh", "max"}

// pi model catalog handshake: request ID and response command.
const (
	piRPCModelRequest  = "podgents-models"
	piRPCModelCommand  = "get_available_models"
	piRPCDiscoveryTime = 8 * time.Second
)

// discoverPiModels reads pi's model catalog.
//
// RPC is preferred: get_available_models returns each model's thinkingLevelMap, the tool's own
// authoritative source for "which level this model can reach". Older pi without RPC falls back to table parsing,
// which only skips guessing levels and does not affect model availability.
func (d *Detector) discoverPiModels(ctx context.Context, path string) []ModelOption {
	if models, ok := d.piRPCModels(ctx, path); ok {
		return models
	}
	output, err := d.runWithTimeout(ctx, path, "--list-models")
	if err != nil && strings.TrimSpace(output) == "" {
		return nil
	}
	return parsePiModelList(output)
}

// piRPCModels reads per-model capabilities via the RPC catalog; ok=false means no usable response was received.
func (d *Detector) piRPCModels(ctx context.Context, path string) ([]ModelOption, bool) {
	if d.RunRPC == nil {
		return nil, false
	}
	timeout := min(d.probeTimeout(), piRPCDiscoveryTime)
	probeCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	request := `{"id":"` + piRPCModelRequest + `","type":"` + piRPCModelCommand + `"}`
	output, err := d.RunRPC(probeCtx, path, []string{"--mode", "rpc"}, []string{request}, []string{piRPCModelRequest})
	if err != nil && strings.TrimSpace(output) == "" {
		return nil, false
	}
	return parsePiRPCModelCatalog(output)
}

// piRPCModel is a single model in the get_available_models response.
//
// thinkingLevelMap maps pi levels to provider values: null means the level is disabled,
// and a missing key means the default (off through high are available by default).
type piRPCModel struct {
	ID               string             `json:"id"`
	Provider         string             `json:"provider"`
	Reasoning        bool               `json:"reasoning"`
	ThinkingLevelMap map[string]*string `json:"thinkingLevelMap"`
}

// parsePiRPCModelCatalog parses the RPC response; ok=false means the output had no usable catalog.
func parsePiRPCModelCatalog(output string) ([]ModelOption, bool) {
	models := make([]ModelOption, 0, 32)
	seen := map[string]bool{}
	found := false
	for _, line := range strings.Split(output, "\n") {
		line = strings.TrimSpace(line)
		if !strings.HasPrefix(line, "{") {
			continue
		}
		var frame struct {
			Type    string `json:"type"`
			Command string `json:"command"`
			Success bool   `json:"success"`
			Data    struct {
				Models []piRPCModel `json:"models"`
			} `json:"data"`
		}
		if err := json.Unmarshal([]byte(line), &frame); err != nil {
			continue
		}
		if frame.Type != "response" || frame.Command != piRPCModelCommand || !frame.Success {
			continue
		}
		found = true
		for _, model := range frame.Data.Models {
			id := piModelID(model)
			if id == "" || seen[id] {
				continue
			}
			seen[id] = true
			models = append(models, ModelOption{ID: id, ThinkingLevels: piThinkingLevelsFor(model)})
		}
	}
	if !found {
		return nil, false
	}
	return models, true
}

// piModelID joins the RPC provider and id into an identifier accepted by `--model`.
func piModelID(model piRPCModel) string {
	id := strings.TrimSpace(model.ID)
	if id == "" {
		return ""
	}
	provider := strings.TrimSpace(model.Provider)
	if provider == "" || strings.HasPrefix(id, provider+"/") {
		return id
	}
	return provider + "/" + id
}

// piThinkingLevelsFor derives available levels following pi's own getSupportedThinkingLevels rules:
// off through high are available unless mapped to null; xhigh/max require an explicit non-null mapping.
// Models without reasoning report no levels, so the UI shows no selector.
func piThinkingLevelsFor(model piRPCModel) []string {
	if !model.Reasoning {
		return nil
	}
	levels := make([]string, 0, len(piThinkingLevelOrder))
	for _, level := range piThinkingLevelOrder {
		mapped, present := model.ThinkingLevelMap[level]
		if present && mapped == nil {
			continue
		}
		if (level == "xhigh" || level == "max") && !present {
			continue
		}
		levels = append(levels, level)
	}
	return levels
}

// claudeEffortPattern matches the level list in the `--effort` help, e.g. "(low, medium, high, xhigh, max)".
var claudeEffortPattern = regexp.MustCompile(`--effort\s*<[^>]+>\s*(?:[^\n(]*)\n?\s*\(([a-z][a-z, ]*)\)`)

// claudeAliasPattern matches single-quoted model aliases and full names in the `--model` help.
var claudeAliasPattern = regexp.MustCompile(`'([a-z][a-z0-9]*(?:[.-][a-z0-9]+)*)'`)

// parseClaudeModelCatalog reads model aliases and thinking levels from `claude --help`.
//
// Claude Code has no model list subcommand; it lists available aliases and full names only in the `--model` help,
// and thinking levels in the `--effort` help. Only these explicitly documented values are reported.
func parseClaudeModelCatalog(help string) []ModelOption {
	levels := parseClaudeEffortLevels(help)
	aliases := parseClaudeModelAliases(help)
	models := make([]ModelOption, 0, len(aliases))
	for _, alias := range aliases {
		models = append(models, ModelOption{ID: alias, ThinkingLevels: append([]string(nil), levels...)})
	}
	return models
}

func parseClaudeEffortLevels(help string) []string {
	match := claudeEffortPattern.FindStringSubmatch(help)
	if match == nil {
		return nil
	}
	levels := make([]string, 0, 6)
	for _, part := range strings.Split(match[1], ",") {
		if level := strings.TrimSpace(part); level != "" {
			levels = append(levels, level)
		}
	}
	return levels
}

func parseClaudeModelAliases(help string) []string {
	index := strings.Index(help, "--model")
	if index < 0 {
		return nil
	}
	block := help[index:]
	if next := strings.Index(block[1:], "\n  -"); next >= 0 {
		block = block[:next+1]
	}
	seen := map[string]bool{}
	aliases := make([]string, 0, 4)
	for _, match := range claudeAliasPattern.FindAllStringSubmatch(block, -1) {
		value := match[1]
		// Filter out ordinary words from the help text (e.g. "model"), keeping only values that look like model IDs.
		if seen[value] || !looksLikeModelID(value) {
			continue
		}
		seen[value] = true
		aliases = append(aliases, value)
	}
	return aliases
}

// looksLikeModelID reports whether a value looks like a model ID: long enough and not an ordinary help word.
func looksLikeModelID(value string) bool {
	if len(value) < 3 || len(value) > 80 {
		return false
	}
	switch value {
	case "model", "the", "and", "for", "use", "with", "session", "current":
		return false
	}
	return true
}

func containsString(values []string, value string) bool {
	if value == "" {
		return false
	}
	for _, candidate := range values {
		if candidate == value {
			return true
		}
	}
	return false
}

var (
	// cursorModelDashLine matches `cursor-agent --list-models` lines like "gpt-5 - GPT-5" or "sonnet-4 (Claude 4 Sonnet)".
	cursorModelDashLine = regexp.MustCompile(`^([a-zA-Z0-9][a-zA-Z0-9._:/-]*)\s+-\s+(.+)$`)
	// openCodeModelLine matches `opencode models` lines like "openai/gpt-5" or "anthropic/claude-sonnet-4".
	openCodeModelLine = regexp.MustCompile(`^([a-zA-Z0-9][a-zA-Z0-9._-]*/[a-zA-Z0-9][a-zA-Z0-9._:/-]*)$`)
)

func parseCursorModelList(output string) []ModelOption {
	models := make([]ModelOption, 0, 16)
	seen := map[string]bool{}
	for _, rawLine := range strings.Split(output, "\n") {
		if idx := strings.LastIndex(rawLine, "\r"); idx >= 0 {
			rawLine = rawLine[idx+1:]
		}
		line := strings.TrimSpace(ansiEscapePattern.ReplaceAllString(rawLine, ""))
		if line == "" || strings.HasPrefix(strings.ToLower(line), "loading") ||
			strings.HasPrefix(strings.ToLower(line), "available") ||
			strings.HasPrefix(strings.ToLower(line), "no models") ||
			strings.HasPrefix(strings.ToLower(line), "error") {
			continue
		}
		var id, label string
		if m := cursorModelDashLine.FindStringSubmatch(line); m != nil {
			id, label = m[1], strings.TrimSpace(m[2])
		} else if m := geminiModelLine.FindStringSubmatch(line); m != nil {
			id, label = m[1], strings.TrimSpace(m[2])
		} else if m := antigravityModelLine.FindStringSubmatch(line); m != nil {
			id, label = m[1], strings.TrimSpace(m[2])
		} else if !strings.ContainsAny(line, " \t") && looksLikeModelID(line) {
			id = line
		}
		if id == "" || seen[id] {
			continue
		}
		seen[id] = true
		if label == id {
			label = ""
		}
		models = append(models, ModelOption{ID: id, Label: label})
	}
	return models
}

func parseQoderModelList(output string) []ModelOption {
	lower := strings.ToLower(output)
	if strings.Contains(lower, "not logged in") || strings.Contains(lower, "login`") {
		return nil
	}
	return parseCursorModelList(output)
}

func parseOpenCodeModelList(output string) []ModelOption {
	models := make([]ModelOption, 0, 16)
	seen := map[string]bool{}
	for _, rawLine := range strings.Split(output, "\n") {
		line := strings.TrimSpace(ansiEscapePattern.ReplaceAllString(rawLine, ""))
		if line == "" {
			continue
		}
		match := openCodeModelLine.FindStringSubmatch(line)
		if match == nil || seen[match[1]] {
			continue
		}
		seen[match[1]] = true
		models = append(models, ModelOption{ID: match[1]})
	}
	return models
}

func parseOpenClawModelList(output string) []ModelOption {
	trimmed := strings.TrimSpace(output)
	if trimmed == "" {
		return nil
	}
	// Find JSON array or object start in case there are log lines before JSON.
	if idx := strings.IndexAny(trimmed, "[{"); idx > 0 {
		trimmed = trimmed[idx:]
	}
	type agentEntry struct {
		ID    string `json:"id"`
		Name  string `json:"name"`
		Model string `json:"model"`
	}
	var list []agentEntry
	if err := json.Unmarshal([]byte(trimmed), &list); err != nil {
		var wrapper struct {
			Agents []agentEntry `json:"agents"`
		}
		if err := json.Unmarshal([]byte(trimmed), &wrapper); err != nil {
			return nil
		}
		list = wrapper.Agents
	}
	models := make([]ModelOption, 0, len(list))
	seen := map[string]bool{}
	for _, item := range list {
		id := strings.TrimSpace(item.ID)
		if id == "" || seen[id] {
			continue
		}
		seen[id] = true
		label := strings.TrimSpace(item.Name)
		if model := strings.TrimSpace(item.Model); model != "" {
			if label != "" && label != id {
				label = label + " (" + model + ")"
			} else {
				label = model
			}
		}
		if label == id {
			label = ""
		}
		models = append(models, ModelOption{ID: id, Label: label})
	}
	return models
}

func parseDSHModelList(output string) []ModelOption {
	type dshModelItem struct {
		ID                   string   `json:"id"`
		Provider             string   `json:"provider"`
		Label                string   `json:"label"`
		DisplayName          string   `json:"display_name"`
		ThinkingLevels       []string `json:"thinking_levels"`
		DefaultThinkingLevel string   `json:"default_thinking_level"`
		Thinking             *struct {
			SupportedLevels []string `json:"supported_levels"`
			DefaultLevel    string   `json:"default_level"`
		} `json:"thinking"`
	}
	var items []dshModelItem
	for _, line := range strings.Split(strings.TrimSpace(output), "\n") {
		line = strings.TrimSpace(line)
		if !strings.HasPrefix(line, "{") {
			continue
		}
		var frame struct {
			Models []dshModelItem `json:"models"`
		}
		if err := json.Unmarshal([]byte(line), &frame); err == nil && len(frame.Models) > 0 {
			items = append(items, frame.Models...)
		}
	}
	if len(items) == 0 {
		var probe struct {
			Models []dshModelItem `json:"models"`
		}
		if err := json.Unmarshal([]byte(strings.TrimSpace(output)), &probe); err != nil {
			return nil
		}
		items = probe.Models
	}
	models := make([]ModelOption, 0, len(items))
	seen := map[string]bool{}
	for _, item := range items {
		id := strings.TrimSpace(item.ID)
		if id == "" {
			continue
		}
		if provider := strings.TrimSpace(item.Provider); provider != "" && !strings.HasPrefix(id, provider+"/") {
			id = provider + "/" + id
		}
		if seen[id] {
			continue
		}
		seen[id] = true
		label := strings.TrimSpace(item.Label)
		if label == "" {
			label = strings.TrimSpace(item.DisplayName)
		}
		if label == id {
			label = ""
		}
		levels := item.ThinkingLevels
		defLevel := strings.TrimSpace(item.DefaultThinkingLevel)
		if item.Thinking != nil {
			if len(levels) == 0 {
				levels = item.Thinking.SupportedLevels
			}
			if defLevel == "" {
				defLevel = strings.TrimSpace(item.Thinking.DefaultLevel)
			}
		}
		models = append(models, ModelOption{
			ID:                   id,
			Label:                label,
			ThinkingLevels:       levels,
			DefaultThinkingLevel: defLevel,
		})
	}
	return models
}

// commandCodeModelLine matches one catalog row of `command-code --list-models`,
// e.g. "deepseek/deepseek-v4-pro                hybrid-attention long-context reasoning".
var commandCodeModelLine = regexp.MustCompile(`^([a-zA-Z0-9][a-zA-Z0-9._:/-]*)\s{2,}(.+)$`)

// parseCommandCodeModelList extracts model IDs from `command-code --list-models`.
// The CLI prints a two-column catalog followed by usage hints and headless-only decision models;
// parsing stops at the footer so instructions and non-chat models are never treated as options.
func parseCommandCodeModelList(output string) []ModelOption {
	models := make([]ModelOption, 0, 32)
	seen := map[string]bool{}
	for _, rawLine := range strings.Split(output, "\n") {
		if idx := strings.LastIndex(rawLine, "\r"); idx >= 0 {
			rawLine = rawLine[idx+1:]
		}
		line := strings.TrimSpace(ansiEscapePattern.ReplaceAllString(rawLine, ""))
		if line == "" {
			continue
		}
		lower := strings.ToLower(line)
		if strings.HasPrefix(lower, "pass the full id") ||
			strings.HasPrefix(lower, "docs:") ||
			strings.HasPrefix(lower, "decision models") {
			break
		}
		if strings.HasPrefix(lower, "available models") {
			continue
		}
		match := commandCodeModelLine.FindStringSubmatch(line)
		if match == nil {
			continue
		}
		id := strings.TrimSpace(match[1])
		if id == "" || strings.HasSuffix(id, ":") || seen[id] || !looksLikeModelID(id) {
			continue
		}
		seen[id] = true
		models = append(models, ModelOption{ID: id})
	}
	return models
}
