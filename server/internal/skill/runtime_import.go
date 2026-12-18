package skill

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/google/uuid"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/server/internal/sqlkit"
)

// runtimeSkillRecord matches the shape written to runtime_skills by machine heartbeats.
type runtimeSkillRecord struct {
	Tool        string    `json:"tool"`
	Name        string    `json:"name"`
	Description string    `json:"description"`
	Path        string    `json:"path"`
	Hash        string    `json:"hash"`
	SourceURL   string    `json:"source_url,omitempty"`
	Content     string    `json:"content"`
	UpdatedAt   time.Time `json:"updated_at"`
}

// importFromRuntime reads runtime skill content from a machine.
//
// Snapshots are produced by on-demand probing and may contain metadata only; when content is
// missing, ask the control plane to probe once and read again. A failed probe still rejects the
// import as "content unavailable" rather than pretending it succeeded.
func (s *Service) importFromRuntime(ctx context.Context, workspaceID, machineID, skillPath string) (importContent, error) {
	content, err := s.readRuntimeSkill(ctx, workspaceID, machineID, skillPath)
	if err == nil || s.probeSkills == nil || !isRuntimeContentMissing(err) {
		return content, err
	}
	if probeErr := s.probeSkills(ctx, workspaceID, machineID, []string{skillPath}); probeErr != nil {
		return importContent{}, err
	}
	return s.readRuntimeSkill(ctx, workspaceID, machineID, skillPath)
}

// isRuntimeContentMissing reports whether the error means the skill was found but the snapshot has no content.
func isRuntimeContentMissing(err error) bool {
	var apiErr v1.APIError
	if !errors.As(err, &apiErr) {
		return false
	}
	reason, _ := apiErr.Details["reason"].(string)
	return reason == "runtime_skill_content_unavailable"
}

func (s *Service) readRuntimeSkill(ctx context.Context, workspaceID, machineID, skillPath string) (importContent, error) {
	if _, err := uuid.Parse(strings.TrimSpace(machineID)); err != nil {
		return importContent{}, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "machine_id"})
	}
	skillPath = strings.TrimSpace(skillPath)
	if skillPath == "" || len([]rune(skillPath)) > maxImportURLRunes {
		return importContent{}, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "path"})
	}
	records, err := s.loadRuntimeSkillRecords(ctx, workspaceID, machineID)
	if err != nil {
		return importContent{}, err
	}
	return resolveRuntimeRecord(machineID, skillPath, records)
}

func (s *Service) loadRuntimeSkillRecords(ctx context.Context, workspaceID, machineID string) ([]runtimeSkillRecord, error) {
	raw, err := sqlkit.QueryScalar[[]byte](ctx, s.pool, `
		SELECT runtime_skills FROM machines
		WHERE workspace_id = $1 AND id = $2 AND revoked_at IS NULL`, workspaceID, machineID)
	if err != nil {
		if sqlkit.IsNotFound(err) {
			return nil, v1.NewAPIError(v1.ErrNotFound, map[string]any{"reason": "machine_not_found"})
		}
		return nil, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	var records []runtimeSkillRecord
	if len(raw) > 0 {
		if err := json.Unmarshal(raw, &records); err != nil {
			return nil, v1.NewAPIError(v1.ErrInternal, map[string]any{"reason": "invalid_stored_runtime_skills"})
		}
	}
	return records, nil
}

func resolveRuntimeRecord(machineID, skillPath string, records []runtimeSkillRecord) (importContent, error) {
	for _, record := range records {
		if record.Path != skillPath {
			continue
		}
		if strings.TrimSpace(record.Content) == "" {
			return importContent{}, v1.NewAPIError(v1.ErrConflict, map[string]any{
				"reason": "runtime_skill_content_unavailable",
			})
		}
		origin := map[string]any{
			"kind": SourceRuntime, "machine_id": machineID, "tool": record.Tool, "path": record.Path,
		}
		if srcURL := strings.TrimSpace(record.SourceURL); srcURL != "" {
			if spec, err := resolveSourceTarget(srcURL, true); err == nil {
				applyRuntimeSourceOrigin(origin, spec, SourceRuntime)
			}
		}
		_, _, version, _ := parseSkillFileDetailed([]byte(record.Content), record.Name)
		return importContent{
			write:           Write{Name: record.Name, Description: record.Description, Content: record.Content},
			origin:          origin,
			upstreamVersion: version,
		}, nil
	}
	return importContent{}, v1.NewAPIError(v1.ErrNotFound, map[string]any{"reason": "runtime_skill_not_found"})
}

// applyRuntimeSourceOrigin writes upstream source tracking fields onto a runtime skill's origin map.
func applyRuntimeSourceOrigin(origin map[string]any, spec resolvedSource, detectedFrom string) {
	origin["url"] = spec.origin["url"]
	origin["provider"] = spec.provider
	origin["detected_from"] = detectedFrom
	if spec.custom {
		origin["custom"] = true
	} else {
		delete(origin, "custom")
	}
	if ref, ok := spec.origin["ref"]; ok {
		origin["ref"] = ref
	} else {
		delete(origin, "ref")
	}
	if pkg, ok := spec.origin["package"]; ok {
		origin["package"] = pkg
	} else {
		delete(origin, "package")
	}
}
