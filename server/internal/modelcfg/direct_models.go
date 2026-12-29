package modelcfg

import (
	"context"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/server/internal/audit"
	"github.com/podgents/podgents/server/internal/sqlkit"
)

// MaxDirectModels caps the selectable direct-model presets per workspace.
const MaxDirectModels = 64

var (
	directModelIDPattern    = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:/-]{0,79}$`)
	directPresetIDPattern   = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,63}$`)
	allowedDirectRuntimeSet = map[string]bool{"machine": true, "official": true, "local": true}
	allowedDirectToolSet    = map[string]bool{
		"claude-code": true, "codex": true, "pi": true, "gemini": true, "qoder": true, "qoderclicn": true,
		"cursor": true, "codebuddy": true, "qwen": true, "kimi": true, "copilot": true, "opencode": true,
		"deveco": true, "codearts": true, "openclaw": true, "hermes": true, "reasonix": true, "kiro": true,
		"traecli": true, "grok": true, "antigravity": true, "qwenpaw": true, "mcode": true, "dsh": true,
		"dim": true, "zeroclaw": true, "cline": true, "kilo": true, "goose": true, "command-code": true,
		"mistral-vibe": true, "crush": true,
	}
)

// DirectModelPreset defines one selectable model entry for direct-model topics.
// Empty runtime fields inherit the workspace default configuration.
type DirectModelPreset struct {
	ID            string `json:"id"`
	Label         string `json:"label"`
	Model         string `json:"model"`
	RuntimeKind   string `json:"runtime_kind,omitempty"`
	MachineID     string `json:"machine_id,omitempty"`
	Tool          string `json:"tool,omitempty"`
	ThinkingLevel string `json:"thinking_level,omitempty"`
	FastMode      *bool  `json:"fast_mode,omitempty"`
}

// DirectModelConfig is the externally visible workspace direct-model configuration.
type DirectModelConfig struct {
	DefaultRuntimeKind   string              `json:"default_runtime_kind"`
	DefaultMachineID     string              `json:"default_machine_id"`
	DefaultTool          string              `json:"default_tool"`
	DefaultThinkingLevel string              `json:"default_thinking_level"`
	DefaultFastMode      bool                `json:"default_fast_mode"`
	DefaultModelID       string              `json:"default_model_id"`
	Models               []DirectModelPreset `json:"models"`
	UpdatedAt            *string             `json:"updated_at,omitempty"`
}

// DirectModelConfigWrite is the save payload for workspace direct-model settings.
type DirectModelConfigWrite struct {
	DefaultRuntimeKind   string              `json:"default_runtime_kind"`
	DefaultMachineID     string              `json:"default_machine_id"`
	DefaultTool          string              `json:"default_tool"`
	DefaultThinkingLevel string              `json:"default_thinking_level"`
	DefaultFastMode      bool                `json:"default_fast_mode"`
	DefaultModelID       string              `json:"default_model_id"`
	Models               []DirectModelPreset `json:"models"`
}

// DirectModelSelection specifies a preset and optional per-topic runtime overrides.
type DirectModelSelection struct {
	PresetID      string  `json:"preset_id,omitempty"`
	Label         string  `json:"label,omitempty"`
	RuntimeKind   string  `json:"runtime_kind,omitempty"`
	MachineID     string  `json:"machine_id,omitempty"`
	Tool          string  `json:"tool,omitempty"`
	Model         string  `json:"model,omitempty"`
	ThinkingLevel *string `json:"thinking_level,omitempty"`
	FastMode      *bool   `json:"fast_mode,omitempty"`
}

// ResolvedDirectModel is the effective execution configuration for a direct-model topic.
type ResolvedDirectModel struct {
	PresetID      string
	Label         string
	RuntimeKind   string
	MachineID     string
	Tool          string
	Model         string
	ThinkingLevel string
	FastMode      bool
}

// DirectModelInfo is the externally visible execution config attached to a direct-model topic.
type DirectModelInfo struct {
	AgentID       string `json:"agent_id"`
	PresetID      string `json:"preset_id,omitempty"`
	Label         string `json:"label"`
	RuntimeKind   string `json:"runtime_kind"`
	MachineID     string `json:"machine_id,omitempty"`
	Tool          string `json:"tool"`
	Model         string `json:"model"`
	ThinkingLevel string `json:"thinking_level,omitempty"`
	FastMode      bool   `json:"fast_mode,omitempty"`
}

// GetDirectModels returns the workspace direct-model configuration with an initialized model list.
func (s *Service) GetDirectModels(ctx context.Context, workspaceID string) (DirectModelConfig, error) {
	var (
		cfg       DirectModelConfig
		modelsRaw []byte
		updatedAt *time.Time
	)
	err := s.pool.QueryRow(ctx, `
		SELECT default_runtime_kind, coalesce(default_machine_id::text, ''), default_tool,
		       default_thinking_level, default_fast_mode, default_model_id, models, updated_at
		FROM workspace_direct_models
		WHERE workspace_id = $1`, workspaceID,
	).Scan(
		&cfg.DefaultRuntimeKind, &cfg.DefaultMachineID, &cfg.DefaultTool,
		&cfg.DefaultThinkingLevel, &cfg.DefaultFastMode, &cfg.DefaultModelID,
		&modelsRaw, &updatedAt,
	)
	if sqlkit.IsNotFound(err) {
		return DirectModelConfig{
			DefaultRuntimeKind: "machine",
			Models:             []DirectModelPreset{},
		}, nil
	}
	if err != nil {
		return DirectModelConfig{}, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	cfg.Models = decodeDirectModels(modelsRaw)
	if updatedAt != nil {
		formatted := updatedAt.UTC().Format(time.RFC3339)
		cfg.UpdatedAt = &formatted
	}
	return cfg, nil
}

// SaveDirectModels validates and stores workspace defaults and selectable models for direct chat.
func (s *Service) SaveDirectModels(ctx context.Context, workspaceID, actorID string,
	in DirectModelConfigWrite, meta RequestMeta) (DirectModelConfig, error) {

	normalized, err := normalizeDirectModelConfig(in)
	if err != nil {
		return DirectModelConfig{}, err
	}

	err = sqlkit.WithTx(ctx, s.pool, func(tx pgx.Tx) error {
		if err := validateDirectModelMachinesTx(ctx, tx, workspaceID, normalized); err != nil {
			return err
		}
		modelsJSON := sqlkit.MarshalJSONOr(normalized.Models, []byte("[]"))
		if _, err := tx.Exec(ctx, `
			INSERT INTO workspace_direct_models (
				workspace_id, default_runtime_kind, default_machine_id, default_tool,
				default_thinking_level, default_fast_mode, default_model_id, models, updated_by
			) VALUES ($1, $2, NULLIF($3, '')::uuid, $4, $5, $6, $7, $8, $9)
			ON CONFLICT (workspace_id) DO UPDATE SET
				default_runtime_kind = EXCLUDED.default_runtime_kind,
				default_machine_id = EXCLUDED.default_machine_id,
				default_tool = EXCLUDED.default_tool,
				default_thinking_level = EXCLUDED.default_thinking_level,
				default_fast_mode = EXCLUDED.default_fast_mode,
				default_model_id = EXCLUDED.default_model_id,
				models = EXCLUDED.models,
				updated_by = EXCLUDED.updated_by,
				updated_at = now()`,
			workspaceID, normalized.DefaultRuntimeKind, normalized.DefaultMachineID, normalized.DefaultTool,
			normalized.DefaultThinkingLevel, normalized.DefaultFastMode, normalized.DefaultModelID,
			modelsJSON, actorID); err != nil {
			return v1.NewAPIError(v1.ErrInternal, nil)
		}
		if err := audit.Write(ctx, tx, audit.Entry{
			WorkspaceID: workspaceID, ActorKind: "user", ActorID: actorID,
			Action: "workspace.direct_models.save", TargetKind: "workspace", TargetID: workspaceID,
			RequestID: meta.RequestID, TraceID: meta.TraceID,
			Details: map[string]any{
				"default_runtime_kind": normalized.DefaultRuntimeKind,
				"default_tool":         normalized.DefaultTool,
				"default_model_id":     normalized.DefaultModelID,
				"models":               len(normalized.Models),
			},
		}); err != nil {
			return v1.NewAPIError(v1.ErrInternal, nil)
		}
		return nil
	})
	if err != nil {
		if _, ok := err.(v1.APIError); ok {
			return DirectModelConfig{}, err
		}
		return DirectModelConfig{}, v1.NewAPIError(v1.ErrInternal, nil)
	}
	return s.GetDirectModels(ctx, workspaceID)
}

// ResolveDirectModel merges workspace defaults, an optional preset, and per-topic overrides.
func ResolveDirectModel(cfg DirectModelConfig, sel DirectModelSelection) (ResolvedDirectModel, error) {
	presetID := strings.TrimSpace(sel.PresetID)
	selRuntime := strings.TrimSpace(sel.RuntimeKind)
	selMachine := strings.TrimSpace(sel.MachineID)
	selTool := strings.TrimSpace(sel.Tool)
	selModel := strings.TrimSpace(sel.Model)
	selLabel := strings.TrimSpace(sel.Label)

	if presetID == "" && selModel == "" && selTool == "" && selRuntime == "" && selMachine == "" && cfg.DefaultModelID != "" {
		presetID = cfg.DefaultModelID
	}

	var preset *DirectModelPreset
	if presetID != "" {
		for i := range cfg.Models {
			if cfg.Models[i].ID == presetID {
				p := cfg.Models[i]
				preset = &p
				break
			}
		}
		if preset == nil {
			return ResolvedDirectModel{}, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{
				"field": "direct_model.preset_id", "reason": "preset_not_found",
			})
		}
	}

	defaultKind := strings.TrimSpace(cfg.DefaultRuntimeKind)
	if defaultKind == "" {
		defaultKind = "machine"
	}
	presetKind := defaultKind
	if preset != nil && preset.RuntimeKind != "" {
		presetKind = preset.RuntimeKind
	}
	runtimeKind := presetKind
	if selRuntime != "" {
		runtimeKind = selRuntime
	}
	if !allowedDirectRuntimeSet[runtimeKind] {
		return ResolvedDirectModel{}, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{
			"field": "direct_model.runtime_kind",
		})
	}

	var machineID string
	if runtimeKind != "official" {
		if selMachine != "" {
			machineID = selMachine
		} else if preset != nil && preset.MachineID != "" && presetKind == runtimeKind {
			machineID = preset.MachineID
		} else if defaultKind == runtimeKind {
			machineID = cfg.DefaultMachineID
		}
	}

	var tool string
	if runtimeKind == "official" || runtimeKind == "local" {
		if selTool != "" && selTool != "pi" {
			tool = selTool
		} else {
			tool = "pi"
		}
	} else {
		if selTool != "" {
			tool = selTool
		} else if preset != nil && preset.Tool != "" && presetKind == runtimeKind {
			tool = preset.Tool
		} else if defaultKind == runtimeKind {
			tool = cfg.DefaultTool
		}
	}

	model := selModel
	if model == "" && preset != nil {
		model = preset.Model
	}
	if model != "" && !directModelIDPattern.MatchString(model) {
		return ResolvedDirectModel{}, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{
			"field": "direct_model.model",
		})
	}

	thinking := cfg.DefaultThinkingLevel
	if preset != nil && preset.ThinkingLevel != "" {
		thinking = preset.ThinkingLevel
	}
	if sel.ThinkingLevel != nil {
		thinking = strings.TrimSpace(*sel.ThinkingLevel)
	}
	if utf8.RuneCountInString(thinking) > 32 || hasControlChar(thinking) {
		return ResolvedDirectModel{}, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{
			"field": "direct_model.thinking_level",
		})
	}

	fastMode := cfg.DefaultFastMode
	if preset != nil && preset.FastMode != nil {
		fastMode = *preset.FastMode
	}
	if sel.FastMode != nil {
		fastMode = *sel.FastMode
	}
	if runtimeKind == "official" || runtimeKind == "local" {
		fastMode = false
	}

	label := selLabel
	if label == "" {
		if preset != nil && (selModel == "" || selModel == preset.Model) && preset.Label != "" {
			label = preset.Label
		} else if model != "" {
			label = model
		} else if tool != "" {
			label = tool
		} else {
			label = "Model"
		}
	}
	if utf8.RuneCountInString(label) > 80 {
		return ResolvedDirectModel{}, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{
			"field": "direct_model.label",
		})
	}

	return ResolvedDirectModel{
		PresetID:      presetID,
		Label:         label,
		RuntimeKind:   runtimeKind,
		MachineID:     machineID,
		Tool:          tool,
		Model:         model,
		ThinkingLevel: thinking,
		FastMode:      fastMode,
	}, nil
}

func normalizeDirectModelConfig(in DirectModelConfigWrite) (DirectModelConfigWrite, error) {
	kind := strings.TrimSpace(in.DefaultRuntimeKind)
	if kind == "" {
		kind = "machine"
	}
	if !allowedDirectRuntimeSet[kind] {
		return DirectModelConfigWrite{}, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "default_runtime_kind"})
	}
	machineID := strings.TrimSpace(in.DefaultMachineID)
	if kind == "official" {
		machineID = ""
	} else if machineID != "" {
		if _, err := uuid.Parse(machineID); err != nil {
			return DirectModelConfigWrite{}, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "default_machine_id"})
		}
	}
	tool := strings.TrimSpace(in.DefaultTool)
	switch kind {
	case "official", "local":
		if tool != "" && tool != "pi" {
			return DirectModelConfigWrite{}, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "default_tool"})
		}
		tool = "pi"
	default:
		if tool != "" && !allowedDirectToolSet[tool] {
			return DirectModelConfigWrite{}, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "default_tool"})
		}
	}
	thinking := strings.TrimSpace(in.DefaultThinkingLevel)
	if utf8.RuneCountInString(thinking) > 32 || hasControlChar(thinking) {
		return DirectModelConfigWrite{}, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "default_thinking_level"})
	}
	fastMode := in.DefaultFastMode
	if kind == "official" || kind == "local" {
		fastMode = false
	}
	if len(in.Models) > MaxDirectModels {
		return DirectModelConfigWrite{}, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "models"})
	}

	seen := make(map[string]bool, len(in.Models))
	models := make([]DirectModelPreset, 0, len(in.Models))
	for _, raw := range in.Models {
		id := strings.TrimSpace(raw.ID)
		if id == "" {
			id = uuid.NewString()
		}
		if !directPresetIDPattern.MatchString(id) || seen[id] {
			return DirectModelConfigWrite{}, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "models", "reason": "invalid_id"})
		}
		seen[id] = true

		model := strings.TrimSpace(raw.Model)
		if model == "" || !directModelIDPattern.MatchString(model) {
			return DirectModelConfigWrite{}, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "models", "reason": "invalid_model"})
		}
		label := strings.TrimSpace(raw.Label)
		if label == "" {
			label = model
		}
		if utf8.RuneCountInString(label) > 80 {
			return DirectModelConfigWrite{}, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "models", "reason": "invalid_label"})
		}
		itemKind := strings.TrimSpace(raw.RuntimeKind)
		if itemKind != "" && !allowedDirectRuntimeSet[itemKind] {
			return DirectModelConfigWrite{}, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "models", "reason": "invalid_runtime_kind"})
		}
		effectiveKind := kind
		if itemKind != "" {
			effectiveKind = itemKind
		}

		itemMachine := strings.TrimSpace(raw.MachineID)
		if effectiveKind == "official" {
			itemMachine = ""
		} else if itemMachine != "" {
			if _, err := uuid.Parse(itemMachine); err != nil {
				return DirectModelConfigWrite{}, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "models", "reason": "invalid_machine_id"})
			}
		}

		itemTool := strings.TrimSpace(raw.Tool)
		if effectiveKind == "official" || effectiveKind == "local" {
			if itemTool != "" && itemTool != "pi" {
				return DirectModelConfigWrite{}, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "models", "reason": "invalid_tool"})
			}
			if itemKind != "" {
				itemTool = "pi"
			} else {
				itemTool = ""
			}
		} else if itemTool != "" && !allowedDirectToolSet[itemTool] {
			return DirectModelConfigWrite{}, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "models", "reason": "invalid_tool"})
		}

		itemThinking := strings.TrimSpace(raw.ThinkingLevel)
		if utf8.RuneCountInString(itemThinking) > 32 || hasControlChar(itemThinking) {
			return DirectModelConfigWrite{}, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "models", "reason": "invalid_thinking_level"})
		}
		var itemFast *bool
		if raw.FastMode != nil {
			v := *raw.FastMode
			if effectiveKind == "official" || effectiveKind == "local" {
				v = false
			}
			itemFast = &v
		}

		models = append(models, DirectModelPreset{
			ID:            id,
			Label:         label,
			Model:         model,
			RuntimeKind:   itemKind,
			MachineID:     itemMachine,
			Tool:          itemTool,
			ThinkingLevel: itemThinking,
			FastMode:      itemFast,
		})
	}

	defaultModelID := strings.TrimSpace(in.DefaultModelID)
	if len(models) == 0 {
		defaultModelID = ""
	} else if defaultModelID == "" {
		defaultModelID = models[0].ID
	} else if !seen[defaultModelID] {
		return DirectModelConfigWrite{}, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "default_model_id"})
	}

	return DirectModelConfigWrite{
		DefaultRuntimeKind:   kind,
		DefaultMachineID:     machineID,
		DefaultTool:          tool,
		DefaultThinkingLevel: thinking,
		DefaultFastMode:      fastMode,
		DefaultModelID:       defaultModelID,
		Models:               models,
	}, nil
}

func validateDirectModelMachinesTx(ctx context.Context, tx pgx.Tx, workspaceID string, cfg DirectModelConfigWrite) error {
	var ids []string
	if cfg.DefaultMachineID != "" {
		ids = append(ids, cfg.DefaultMachineID)
	}
	for _, item := range cfg.Models {
		if item.MachineID != "" {
			ids = append(ids, item.MachineID)
		}
	}
	unique := sqlkit.UniqueNonEmpty(ids)
	if len(unique) == 0 {
		return nil
	}
	type row struct {
		kind    string
		revoked bool
	}
	found, err := sqlkit.QueryMap(ctx, tx, `
		SELECT id::text, kind, revoked_at IS NOT NULL
		FROM machines
		WHERE workspace_id = $1 AND id = ANY($2::uuid[])`,
		func(sc sqlkit.Scanner) (string, row, error) {
			var id string
			var r row
			err := sc.Scan(&id, &r.kind, &r.revoked)
			return id, r, err
		}, workspaceID, unique)
	if err != nil {
		return v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	check := func(field, id, runtimeKind string) error {
		if id == "" {
			return nil
		}
		m, ok := found[id]
		if !ok || m.kind == "official" {
			return v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": field, "reason": "machine_not_registered"})
		}
		if m.revoked {
			return v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": field, "reason": "machine_revoked"})
		}
		if runtimeKind == "local" && m.kind != "desktop" {
			return v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": field, "reason": "local_runtime_device_mismatch"})
		}
		return nil
	}
	if err := check("default_machine_id", cfg.DefaultMachineID, cfg.DefaultRuntimeKind); err != nil {
		return err
	}
	for _, item := range cfg.Models {
		effKind := cfg.DefaultRuntimeKind
		if item.RuntimeKind != "" {
			effKind = item.RuntimeKind
		}
		if err := check("models", item.MachineID, effKind); err != nil {
			return err
		}
	}
	return nil
}

func decodeDirectModels(raw []byte) []DirectModelPreset {
	models := sqlkit.UnmarshalJSONOr[[]DirectModelPreset](raw, nil)
	if models == nil {
		return []DirectModelPreset{}
	}
	return models
}

func hasControlChar(value string) bool {
	for _, r := range value {
		if r < 0x20 || r == 0x7f {
			return true
		}
	}
	return false
}
