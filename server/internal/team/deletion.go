package team

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/server/internal/audit"
	"github.com/podgents/podgents/server/internal/sqlkit"
)

// BlobCleaner removes workspace file contents after the transaction commits; metadata is already soft-deleted by the core reaper.
type BlobCleaner interface {
	RemoveWorkspaceBlobs(ctx context.Context, workspaceID string) (int, error)
}

// Impact is the pre-deletion scope of affected resources.
type Impact struct {
	WorkspaceID  string             `json:"workspace_id"`
	Name         string             `json:"name"`
	Members      int                `json:"members"`
	Invitations  int                `json:"invitations"`
	Files        int                `json:"files"`
	Connections  int                `json:"connections"`
	Applications int                `json:"applications"`
	External     []ExternalResource `json:"external_resources"`
	Blockers     []Blocker          `json:"blockers"`
}

// Deletion is one workspace deletion process and the per-module reaping results.
type Deletion struct {
	ID          string       `json:"id"`
	WorkspaceID string       `json:"workspace_id"`
	State       string       `json:"state"`
	RequestedBy string       `json:"requested_by"`
	RequestedAt time.Time    `json:"requested_at"`
	FinishedAt  *time.Time   `json:"finished_at,omitempty"`
	Detail      string       `json:"detail,omitempty"`
	Impact      Impact       `json:"impact"`
	Blockers    []Blocker    `json:"blockers"`
	Results     []ReapResult `json:"results"`
}

// SetBlobCleaner injects the file-content cleaner; when unset, deletion reaps only metadata.
func (s *Service) SetBlobCleaner(cleaner BlobCleaner) { s.blobCleaner = cleaner }

// ImpactFor aggregates deletion impact and blockers across all registered resource modules.
func (s *Service) ImpactFor(ctx context.Context, workspaceID string) (Impact, error) {
	name, err := sqlkit.QueryScalar[string](ctx, s.pool,
		`SELECT name FROM workspaces WHERE id = $1 AND deleted_at IS NULL`, workspaceID)
	if err != nil {
		if sqlkit.IsNotFound(err) {
			return Impact{}, v1.NewAPIError(v1.ErrNotFound, nil)
		}
		return Impact{}, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	impact := Impact{
		WorkspaceID: workspaceID,
		Name:        name,
		External:    []ExternalResource{},
		Blockers:    []Blocker{},
	}
	for _, reaper := range s.reapers.Reapers() {
		inventory, err := reaper.Inventory(ctx, s.pool, workspaceID)
		if err != nil {
			return Impact{}, v1.NewAPIError(v1.ErrUnavailable, map[string]any{"reason": "inventory_failed", "resource": reaper.Name()})
		}
		impact.Members += inventory.Members
		impact.Invitations += inventory.Invitations
		impact.Files += inventory.Files
		impact.Connections += inventory.Connections
		impact.Applications += inventory.Applications
		impact.External = append(impact.External, inventory.External...)
		impact.Blockers = append(impact.Blockers, inventory.Blockers...)
	}
	return impact, nil
}

// RequestDeletion starts a workspace deletion. Reaping runs only when the impact scope has no blockers.
func (s *Service) RequestDeletion(ctx context.Context, workspaceID, actorID, confirmName string, meta RequestMeta) (Deletion, error) {
	impact, err := s.ImpactFor(ctx, workspaceID)
	if err != nil {
		return Deletion{}, err
	}
	if confirmName != impact.Name {
		return Deletion{}, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{
			"field": "confirm_name", "reason": "workspace_name_mismatch",
		})
	}
	if len(impact.Blockers) > 0 {
		deletion, err := s.recordDeletion(ctx, workspaceID, actorID, "blocked", impact, impact.Blockers, nil, "")
		if err != nil {
			return Deletion{}, err
		}
		return Deletion{}, v1.NewAPIError(v1.ErrDeleteBlocked, map[string]any{
			"deletion_id": deletion.ID,
			"blockers":    impact.Blockers,
		})
	}

	deletion, err := runTxValue(ctx, s, func(tx pgx.Tx) (Deletion, error) {
		deletion := Deletion{
			WorkspaceID: workspaceID,
			State:       "running",
			RequestedBy: actorID,
			RequestedAt: s.now(),
			Impact:      impact,
			Blockers:    []Blocker{},
			Results:     []ReapResult{},
		}
		impactJSON := sqlkit.MarshalJSONOr(normImpact(impact), []byte("{}"))
		id, err := sqlkit.QueryScalar[string](ctx, tx, `
			INSERT INTO workspace_deletions (workspace_id, state, requested_by, impact, blockers, results)
			VALUES ($1, 'running', $2, $3, '[]'::jsonb, '[]'::jsonb) RETURNING id`,
			workspaceID, actorID, impactJSON)
		if err != nil {
			if sqlkit.IsUniqueViolation(err) {
				return Deletion{}, v1.NewAPIError(v1.ErrOperationInFlight, nil)
			}
			return Deletion{}, v1.NewAPIError(v1.ErrInternal, nil)
		}
		deletion.ID = id
		if _, err := tx.Exec(ctx,
			`UPDATE workspaces SET deletion_state = 'deleting', updated_at = now() WHERE id = $1`, workspaceID); err != nil {
			return Deletion{}, v1.NewAPIError(v1.ErrInternal, nil)
		}

		for _, reaper := range s.reapers.Reapers() {
			result, err := reaper.Detach(ctx, tx, workspaceID)
			if err != nil {
				if writeErr := s.recordDeletionFailure(context.WithoutCancel(ctx), deletion.ID, err); writeErr != nil {
					return Deletion{}, v1.NewAPIError(v1.ErrInternal, map[string]any{"reason": "deletion_failed_and_not_recorded"})
				}
				return Deletion{}, v1.NewAPIError(v1.ErrInternal, map[string]any{
					"reason": "deletion_failed", "resource": reaper.Name(),
				})
			}
			deletion.Results = append(deletion.Results, result)
		}
		for _, pending := range s.reapers.Pending() {
			deletion.Results = append(deletion.Results, ReapResult{
				Resource: pending,
				State:    "skipped",
				Detail:   "该资源模块尚未注册收口器；由对应任务登记后由 T17 覆盖边界，当前不宣称已收口",
			})
		}
		resultsJSON := sqlkit.MarshalJSONOr(deletion.Results, []byte("[]"))
		finished := s.now()
		if _, err := tx.Exec(ctx, `
			UPDATE workspace_deletions
			SET state = 'succeeded', results = $2, finished_at = $3, updated_at = now()
			WHERE id = $1`, deletion.ID, resultsJSON, finished); err != nil {
			return Deletion{}, v1.NewAPIError(v1.ErrInternal, nil)
		}
		if err := audit.Write(ctx, tx, audit.Entry{
			WorkspaceID: workspaceID, ActorKind: "user", ActorID: actorID,
			Action: "workspace.delete", TargetKind: "workspace", TargetID: workspaceID,
			RequestID: meta.RequestID, TraceID: meta.TraceID,
			Details: map[string]any{"results": deletion.Results},
		}); err != nil {
			return Deletion{}, v1.NewAPIError(v1.ErrInternal, nil)
		}
		deletion.State = "succeeded"
		deletion.FinishedAt = &finished
		return deletion, nil
	})
	if err != nil {
		return Deletion{}, err
	}

	if s.blobCleaner != nil {
		count, err := s.blobCleaner.RemoveWorkspaceBlobs(ctx, workspaceID)
		result := ReapResult{Resource: "file_blobs", State: "detached", Affected: count}
		if err != nil {
			result.State = "failed"
			result.Detail = "文件内容清理失败，元数据已软删除；需人工清理残留目录"
		}
		deletion.Results = append(deletion.Results, result)
		s.updateDeletionResults(ctx, deletion.ID, deletion.Results, result)
	}
	return deletion, nil
}

// LatestDeletion returns the most recent deletion process.
func (s *Service) LatestDeletion(ctx context.Context, workspaceID string) (Deletion, error) {
	item, err := sqlkit.QueryOneOrNotFound(ctx, s.pool, v1.NewAPIError(v1.ErrNotFound, nil), `
		SELECT id, workspace_id, state, requested_by, requested_at, finished_at, detail,
		       impact, blockers, results
		FROM workspace_deletions WHERE workspace_id = $1
		ORDER BY requested_at DESC LIMIT 1`, func(row sqlkit.Scanner) (Deletion, error) {
		var deletion Deletion
		var impactJSON, blockersJSON, resultsJSON []byte
		if err := row.Scan(&deletion.ID, &deletion.WorkspaceID, &deletion.State, &deletion.RequestedBy,
			&deletion.RequestedAt, &deletion.FinishedAt, &deletion.Detail,
			&impactJSON, &blockersJSON, &resultsJSON); err != nil {
			return Deletion{}, err
		}
		deletion.Impact = sqlkit.UnmarshalJSONOr(impactJSON, Impact{})
		deletion.Blockers = sqlkit.UnmarshalJSONOr(blockersJSON, []Blocker{})
		deletion.Results = sqlkit.UnmarshalJSONOr(resultsJSON, []ReapResult{})
		if deletion.Blockers == nil {
			deletion.Blockers = []Blocker{}
		}
		if deletion.Results == nil {
			deletion.Results = []ReapResult{}
		}
		return deletion, nil
	}, workspaceID)
	if err != nil {
		return Deletion{}, dbOrAPI(err, v1.ErrUnavailable)
	}
	return item, nil
}

func (s *Service) recordDeletion(ctx context.Context, workspaceID, actorID, state string, impact Impact, blockers []Blocker, results []ReapResult, detail string) (Deletion, error) {
	deletion := Deletion{
		WorkspaceID: workspaceID,
		State:       state,
		RequestedBy: actorID,
		RequestedAt: s.now(),
		Impact:      impact,
		Blockers:    blockers,
		Results:     results,
		Detail:      detail,
	}
	if deletion.Blockers == nil {
		deletion.Blockers = []Blocker{}
	}
	if deletion.Results == nil {
		deletion.Results = []ReapResult{}
	}
	impactJSON := sqlkit.MarshalJSONOr(normImpact(impact), []byte("{}"))
	blockersJSON := sqlkit.MarshalJSONOr(deletion.Blockers, []byte("[]"))
	resultsJSON := sqlkit.MarshalJSONOr(deletion.Results, []byte("[]"))
	finished := s.now()
	err := s.pool.QueryRow(ctx, `
		INSERT INTO workspace_deletions
			(workspace_id, state, requested_by, impact, blockers, results, detail, finished_at, updated_at)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,now())
		RETURNING id, requested_at`,
		workspaceID, state, actorID, impactJSON, blockersJSON, resultsJSON, detail, finished,
	).Scan(&deletion.ID, &deletion.RequestedAt)
	if err != nil {
		return Deletion{}, v1.NewAPIError(v1.ErrInternal, nil)
	}
	deletion.FinishedAt = &finished
	return deletion, nil
}

func (s *Service) recordDeletionFailure(ctx context.Context, deletionID string, cause error) error {
	_, err := s.pool.Exec(ctx, `
		UPDATE workspace_deletions
		SET state = 'failed', detail = $2, finished_at = now(), updated_at = now()
		WHERE id = $1`, deletionID, "资源收口失败："+safeErrorDetail(cause))
	return err
}

func (s *Service) updateDeletionResults(ctx context.Context, deletionID string, results []ReapResult, added ReapResult) {
	resultsJSON := sqlkit.MarshalJSONOr(results, []byte("[]"))
	detail := ""
	if added.State == "failed" {
		detail = added.Detail
	}
	_, _ = s.pool.Exec(ctx, `
		UPDATE workspace_deletions
		SET results = $2, detail = CASE WHEN $3 <> '' THEN $3 ELSE detail END, updated_at = now()
		WHERE id = $1`, deletionID, resultsJSON, detail)
}

func normImpact(impact Impact) Impact {
	if impact.External == nil {
		impact.External = []ExternalResource{}
	}
	if impact.Blockers == nil {
		impact.Blockers = []Blocker{}
	}
	return impact
}

func safeErrorDetail(err error) string {
	if err == nil {
		return ""
	}
	var apiErr v1.APIError
	if errors.As(err, &apiErr) {
		return string(apiErr.Code)
	}
	return "resource_detach_error"
}
