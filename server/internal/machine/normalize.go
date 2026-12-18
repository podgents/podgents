package machine

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"fmt"
	"strings"
	"time"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/server/internal/repository"
)

const (
	maxRuntimeSkills     = 1000
	maxRuntimeSkillName  = 80
	maxRuntimeSkillDesc  = 500
	maxRuntimeSkillPath  = 512
	maxRuntimeSkillBytes = 20000

	maxMachineNameLength = 120
	maxHostnameLength    = 255
	maxDeviceIDLength    = 64
)

// normalizeRuntimeSkills validates and normalizes a probe skill batch, rejecting invalid entries as a whole.
func normalizeRuntimeSkills(items []RuntimeSkill) ([]RuntimeSkill, error) {
	if len(items) > maxRuntimeSkills {
		return nil, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "runtime_skills"})
	}
	seen := make(map[string]bool, len(items))
	out := make([]RuntimeSkill, 0, len(items))
	for _, item := range items {
		tool := strings.TrimSpace(item.Tool)
		if !knownTools[tool] {
			return nil, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "runtime_skills.tool"})
		}
		name := strings.TrimSpace(item.Name)
		if name == "" || len([]rune(name)) > maxRuntimeSkillName {
			return nil, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "runtime_skills.name"})
		}
		description := strings.TrimSpace(item.Description)
		if len([]rune(description)) > maxRuntimeSkillDesc {
			return nil, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "runtime_skills.description"})
		}
		skillPath := strings.TrimSpace(item.Path)
		if skillPath == "" || len([]rune(skillPath)) > maxRuntimeSkillPath {
			return nil, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "runtime_skills.path"})
		}
		hash := strings.TrimSpace(item.Hash)
		if hash == "" || len(hash) > 64 {
			return nil, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "runtime_skills.hash"})
		}
		if len([]rune(item.Content)) > maxRuntimeSkillBytes {
			return nil, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "runtime_skills.content"})
		}
		sourceURL := strings.TrimSpace(item.SourceURL)
		if len([]rune(sourceURL)) > 1024 {
			return nil, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "runtime_skills.source_url"})
		}
		key := tool + "\u0000" + skillPath
		if seen[key] {
			return nil, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "runtime_skills"})
		}
		seen[key] = true
		out = append(out, RuntimeSkill{
			Tool: tool, Name: name, Description: description, Path: skillPath,
			Hash: hash, SourceURL: sourceURL, Content: item.Content,
		})
	}
	return out, nil
}

// mergeRuntimeSkills merges a full probe snapshot with the previous cache, preserving unchanged content and timestamps.
func mergeRuntimeSkills(previous []RuntimeSkill, incoming []RuntimeSkill, now time.Time) []RuntimeSkill {
	byKey := make(map[string]RuntimeSkill, len(previous))
	for _, item := range previous {
		byKey[item.Tool+"\u0000"+item.Path] = item
	}
	out := make([]RuntimeSkill, 0, len(incoming))
	for _, item := range incoming {
		old, seen := byKey[item.Tool+"\u0000"+item.Path]
		if seen && strings.TrimSpace(item.Content) == "" {
			if item.Hash == "" {
				item.Hash = old.Hash
			}
			if item.Hash == old.Hash {
				item.Content = old.Content
			}
		}
		item.UpdatedAt = now.UTC()
		if seen && old.Hash == item.Hash && old.Name == item.Name &&
			old.Description == item.Description && old.Content == item.Content &&
			old.SourceURL == item.SourceURL {
			item.UpdatedAt = old.UpdatedAt
		}
		out = append(out, item)
	}
	return out
}

// normalizeRepositories validates Daemon-reported repository cache summaries while preserving nil vs empty slice semantics.
func normalizeRepositories(items []repository.Report) ([]repository.Report, error) {
	if items == nil {
		return nil, nil
	}
	if len(items) > 200 {
		return nil, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "repositories"})
	}
	out := make([]repository.Report, 0, len(items))
	seen := make(map[string]bool, len(items))
	for _, item := range items {
		url := strings.TrimSpace(item.URL)
		name := strings.TrimSpace(item.Name)
		branch := strings.TrimSpace(item.DefaultBranch)
		if url == "" || len(url) > 2048 || name == "" || len([]rune(name)) > 120 ||
			len([]rune(branch)) > 200 || item.WorktreeCount < 0 || item.WorktreeCount > 10000 {
			return nil, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "repositories"})
		}
		if seen[url] {
			continue
		}
		seen[url] = true
		out = append(out, repository.Report{
			URL: url, Name: name, DefaultBranch: branch,
			WorktreeCount: item.WorktreeCount, LastUsedAt: item.LastUsedAt,
		})
	}
	return out, nil
}

func normalizeName(value string) (string, error) {
	name := strings.TrimSpace(value)
	if name == "" {
		name = "machine"
	}
	if len([]rune(name)) > maxMachineNameLength {
		return "", v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "name", "reason": "too_long"})
	}
	return name, nil
}

// normalizeMachineName validates user-supplied rename values and rejects empty names.
func normalizeMachineName(value string) (string, error) {
	name := strings.TrimSpace(value)
	if name == "" {
		return "", v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "name", "reason": "required"})
	}
	if len([]rune(name)) > maxMachineNameLength {
		return "", v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "name", "reason": "too_long"})
	}
	return name, nil
}

func truncateRunes(value string, limit int) string {
	runes := []rune(value)
	if len(runes) <= limit {
		return value
	}
	return string(runes[:limit])
}

func normalizePlatform(value, fallback string) (string, error) {
	trimmed := strings.TrimSpace(value)
	if trimmed == "" {
		return fallback, nil
	}
	if len(trimmed) > 40 {
		return "", v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "platform", "reason": "too_long"})
	}
	return trimmed, nil
}

func normalizeVersion(value string) (string, error) {
	trimmed := strings.TrimSpace(value)
	if len(trimmed) > 120 {
		return "", v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "daemon_version", "reason": "too_long"})
	}
	return trimmed, nil
}

// normalizeDeviceID validates an opaque hardware identity token reported by a Daemon.
func normalizeDeviceID(value string) (string, error) {
	trimmed := strings.ToLower(strings.TrimSpace(value))
	if trimmed == "" {
		return "", nil
	}
	if len(trimmed) > maxDeviceIDLength {
		return "", v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "device_id", "reason": "too_long"})
	}
	for _, r := range trimmed {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '-' || r == '_' {
			continue
		}
		return "", v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "device_id", "reason": "malformed"})
	}
	return trimmed, nil
}

// normalizeTools validates the Daemon-reported tool matrix and rejects tools or capability names outside the contract.
func normalizeTools(in []Tool) ([]Tool, error) {
	if len(in) > len(knownTools) {
		return nil, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "tools", "reason": "too_many"})
	}
	out := make([]Tool, 0, len(in))
	for _, tool := range in {
		if !knownTools[tool.Tool] {
			return nil, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "tools", "reason": "unknown_tool"})
		}
		if len(tool.Version) > 120 || len(tool.Reason) > 200 {
			return nil, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "tools", "reason": "field_too_long"})
		}
		capabilities := make([]Capability, 0, len(tool.Capabilities))
		for _, capability := range tool.Capabilities {
			if !knownCapabilities[capability.Name] {
				return nil, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{
					"field": "tools.capabilities", "reason": "unknown_capability",
				})
			}
			if capability.Status == "unverified" {
				// Map legacy unverified capability statuses from older Daemons to unsupported.
				capability.Status = "unsupported"
			}
			if !knownCapabilityStatuses[capability.Status] {
				return nil, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{
					"field": "tools.capabilities", "reason": "unknown_status",
				})
			}
			if len(capability.Note) > 500 {
				return nil, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{
					"field": "tools.capabilities", "reason": "note_too_long",
				})
			}
			capabilities = append(capabilities, capability)
		}
		models, err := normalizeModels(tool.Models)
		if err != nil {
			return nil, err
		}
		out = append(out, Tool{
			Tool:             tool.Tool,
			Installed:        tool.Installed,
			Version:          tool.Version,
			Authenticated:    tool.Authenticated,
			VersionSupported: tool.VersionSupported,
			Reason:           tool.Reason,
			Capabilities:     capabilities,
			Models:           models,
		})
	}
	return out, nil
}

// normalizeModels validates catalog size and value lengths for tool-reported model lists.
func normalizeModels(in []ModelOption) ([]ModelOption, error) {
	const (
		maxModels      = 200
		maxLevels      = 16
		maxIDLength    = 120
		maxLabelLength = 120
	)
	if len(in) > maxModels {
		return nil, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "tools.models", "reason": "too_many"})
	}
	out := make([]ModelOption, 0, len(in))
	seen := make(map[string]struct{}, len(in))
	for _, model := range in {
		id := strings.TrimSpace(model.ID)
		if id == "" || len(id) > maxIDLength {
			return nil, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{
				"field": "tools.models", "reason": "invalid_model_id",
			})
		}
		if _, exists := seen[id]; exists {
			return nil, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{
				"field": "tools.models", "reason": "duplicate_model_id",
			})
		}
		seen[id] = struct{}{}
		if len(model.Label) > maxLabelLength {
			return nil, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{
				"field": "tools.models", "reason": "label_too_long",
			})
		}
		if len(model.ThinkingLevels) > maxLevels {
			return nil, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{
				"field": "tools.models", "reason": "too_many_thinking_levels",
			})
		}
		levels := make([]string, 0, len(model.ThinkingLevels))
		for _, level := range model.ThinkingLevels {
			trimmed := strings.TrimSpace(level)
			if trimmed == "" || len(trimmed) > 40 {
				return nil, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{
					"field": "tools.models", "reason": "invalid_thinking_level",
				})
			}
			levels = append(levels, trimmed)
		}
		if model.FastTier != "" && len(model.FastTier) > 40 {
			return nil, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{
				"field": "tools.models", "reason": "invalid_fast_tier",
			})
		}
		out = append(out, ModelOption{
			ID: id, Label: strings.TrimSpace(model.Label), ThinkingLevels: levels,
			DefaultThinkingLevel: strings.TrimSpace(model.DefaultThinkingLevel),
			FastTier:             strings.TrimSpace(model.FastTier),
		})
	}
	return out, nil
}

func normalizeStoredCapabilityStatuses(tools []Tool) {
	for i := range tools {
		for j := range tools[i].Capabilities {
			if tools[i].Capabilities[j].Status == "unverified" {
				tools[i].Capabilities[j].Status = "unsupported"
			}
		}
	}
}

func hashToken(token string) []byte {
	sum := sha256.Sum256([]byte(token))
	return sum[:]
}

// randomToken generates a 32-byte random token (base64url, no padding).
func randomToken() string {
	buffer := make([]byte, 32)
	if _, err := rand.Read(buffer); err != nil {
		panic(fmt.Sprintf("machine: crypto/rand unavailable: %v", err))
	}
	return base64.RawURLEncoding.EncodeToString(buffer)
}
