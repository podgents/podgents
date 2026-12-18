package skill

import (
	"context"
	"strings"

	"github.com/google/uuid"

	v1 "github.com/podgents/podgents/contracts/go/v1"
)

type importOutcome struct {
	result  ImportResult
	skillID string
}

// ImportMany batch-imports runtime skills: fetch content in chunks, then apply the conflict policy per item.
func (s *Service) ImportMany(ctx context.Context, workspaceID, actorID, machineID string,
	in ImportRequest, paths []string, meta RequestMeta) (ImportBatch, error) {

	if _, err := uuid.Parse(strings.TrimSpace(machineID)); err != nil {
		return ImportBatch{}, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "machine_id"})
	}
	clean, err := normalizeImportPaths(paths)
	if err != nil {
		return ImportBatch{}, err
	}
	onConflict, err := normalizeOnConflict(in.OnConflict)
	if err != nil {
		return ImportBatch{}, err
	}

	out := ImportBatch{Items: make([]ImportBatchItem, 0, len(clean))}
	for start := 0; start < len(clean); start += maxImportContentBatch {
		end := start + maxImportContentBatch
		if end > len(clean) {
			end = len(clean)
		}
		chunk := clean[start:end]
		if s.probeSkills != nil {
			// Missing content does not fail the whole batch: report that item as unavailable and continue.
			_ = s.probeSkills(ctx, workspaceID, machineID, chunk)
		}
		records, loadErr := s.loadRuntimeSkillRecords(ctx, workspaceID, machineID)
		for _, skillPath := range chunk {
			item := ImportBatchItem{Path: skillPath}
			if loadErr != nil {
				item.Result = ImportResult{Status: ImportFailed, Reason: syncFailureReason(loadErr)}
				out.Items = append(out.Items, item)
				continue
			}
			fetched, err := resolveRuntimeRecord(machineID, skillPath, records)
			if err != nil {
				item.Result = ImportResult{Status: ImportFailed, Reason: syncFailureReason(err)}
				out.Items = append(out.Items, item)
				continue
			}
			name, description, content, verr := validateWrite(fetched.write)
			if verr != nil {
				item.Result = ImportResult{Status: ImportFailed, Reason: "skill_content_too_large"}
				out.Items = append(out.Items, item)
				continue
			}
			result, err := s.applyImport(ctx, workspaceID, actorID,
				Write{Name: name, Description: description, Content: content},
				SourceRuntime, fetched.origin, fetched.upstreamVersion, onConflict, meta)
			if err != nil {
				item.Result = ImportResult{Status: ImportFailed, Reason: syncFailureReason(err)}
				out.Items = append(out.Items, item)
				continue
			}
			item.Result = result
			item.Tool, _ = fetched.origin["tool"].(string)
			if result.Skill != nil {
				item.Name = result.Skill.Name
			} else {
				item.Name = fetched.write.Name
			}
			out.Items = append(out.Items, item)
		}
	}
	return out, nil
}

// normalizeImportPaths validates the path list of a batch import.
func normalizeImportPaths(paths []string) ([]string, error) {
	out := make([]string, 0, len(paths))
	seen := make(map[string]struct{}, len(paths))
	for _, raw := range paths {
		skillPath := strings.TrimSpace(raw)
		if skillPath == "" {
			continue
		}
		if len([]rune(skillPath)) > maxImportURLRunes {
			return nil, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "paths"})
		}
		if _, ok := seen[skillPath]; ok {
			continue
		}
		if len(out) >= maxImportBatchPaths {
			return nil, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "paths"})
		}
		seen[skillPath] = struct{}{}
		out = append(out, skillPath)
	}
	if len(out) == 0 {
		return nil, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "paths"})
	}
	return out, nil
}
