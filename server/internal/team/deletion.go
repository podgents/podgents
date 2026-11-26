package team

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/server/internal/audit"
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

// SetBlobCleaner injects the file-content cleaner; when unset, deletion reaps only metadata and records that fact.
func (s *Service) SetBlobCleaner(cleaner BlobCleaner) { s.blobCleaner = cleaner }

// ImpactFor aggregates deletion impact and blockers across all registered resource modules.
func (s *Service) ImpactFor(ctx context.Context, workspaceID string) (Impact, error) {
	var name string
	err := s.pool.QueryRow(ctx,
		`SELECT name FROM workspaces WHERE id = $1 AND deleted_at IS NULL`, workspaceID).Scan(&name)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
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

	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return Deletion{}, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	deletion := Deletion{
		WorkspaceID: workspaceID,
		State:       "running",
		RequestedBy: actorID,
		RequestedAt: s.now(),
		Impact:      impact,
		Blockers:    []Blocker{},
		Results:     []ReapResult{},
	}
	impactJSON, _ := json.Marshal(normImpact(impact))
	blockersJSON, _ := json.Marshal([]Blocker{})
	resultsJSON, _ := json.Marshal([]ReapResult{})
	err = tx.QueryRow(ctx, `
		INSERT INTO workspace_deletions (workspace_id, state, requested_by, impact, blockers, results)
		VALUES ($1, 'running', $2, $3, $4, $5) RETURNING id`,
		workspaceID, actorID, impactJSON, blockersJSON, resultsJSON).Scan(&deletion.ID)
	if err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "23505" {
			return Deletion{}, v1.NewAPIError(v1.ErrOperationInFlight, nil)
		}
		return Deletion{}, v1.NewAPIError(v1.ErrInternal, nil)
	}
	if _, err := tx.Exec(ctx,
		`UPDATE workspaces SET deletion_state = 'deleting', updated_at = now() WHERE id = $1`, workspaceID); err != nil {
		return Deletion{}, v1.NewAPIError(v1.ErrInternal, nil)
	}

	for _, reaper := range s.reapers.Reapers() {
		result, err := reaper.Detach(ctx, tx, workspaceID)
		if err != nil {
			// Roll back everything: leave no half-deleted structures; record the failed module's result separately.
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
	resultsJSON, _ = json.Marshal(deletion.Results)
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
	if err := tx.Commit(ctx); err != nil {
		return Deletion{}, v1.NewAPIError(v1.ErrInternal, nil)
	}
	deletion.State = "succeeded"
	deletion.FinishedAt = &finished

	if s.blobCleaner != nil {
		count, err := s.blobCleaner.RemoveWorkspaceBlobs(ctx, workspaceID)
		result := ReapResult{Resource: "file_blobs", State: "detached", Affected: count}
		if err != nil {
			result.State = "failed"
			result.Detail = "文件内容清理失败，元数据已软删除；需人工清理残留目录"
		}
		s.appendResult(ctx, deletion.ID, result)
		deletion.Results = append(deletion.Results, result)
	}
	return deletion, nil
}

// LatestDeletion returns the most recent deletion process.
func (s *Service) LatestDeletion(ctx context.Context, workspaceID string) (Deletion, error) {
	var deletion Deletion
	var impactJSON, blockersJSON, resultsJSON []byte
	var finishedAt *time.Time
	err := s.pool.QueryRow(ctx, `
		SELECT id, workspace_id, state, requested_by, requested_at, finished_at, detail,
		       impact, blockers, results
		FROM workspace_deletions WHERE workspace_id = $1
		ORDER BY requested_at DESC LIMIT 1`, workspaceID,
	).Scan(&deletion.ID, &deletion.WorkspaceID, &deletion.State, &deletion.RequestedBy,
		&deletion.RequestedAt, &finishedAt, &deletion.Detail,
		&impactJSON, &blockersJSON, &resultsJSON)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return Deletion{}, v1.NewAPIError(v1.ErrNotFound, nil)
		}
		return Deletion{}, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	deletion.FinishedAt = finishedAt
	_ = json.Unmarshal(impactJSON, &deletion.Impact)
	_ = json.Unmarshal(blockersJSON, &deletion.Blockers)
	_ = json.Unmarshal(resultsJSON, &deletion.Results)
	if deletion.Blockers == nil {
		deletion.Blockers = []Blocker{}
	}
	if deletion.Results == nil {
		deletion.Results = []ReapResult{}
	}
	return deletion, nil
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
	impactJSON, _ := json.Marshal(normImpact(impact))
	blockersJSON, _ := json.Marshal(deletion.Blockers)
	resultsJSON, _ := json.Marshal(deletion.Results)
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

func (s *Service) appendResult(ctx context.Context, deletionID string, result ReapResult) {
	deletion, err := s.deletionByID(ctx, deletionID)
	if err != nil {
		return
	}
	deletion.Results = append(deletion.Results, result)
	resultsJSON, _ := json.Marshal(deletion.Results)
	detail := deletion.Detail
	if result.State == "failed" {
		detail = result.Detail
	}
	_, _ = s.pool.Exec(ctx, `
		UPDATE workspace_deletions SET results = $2, detail = $3, updated_at = now() WHERE id = $1`,
		deletionID, resultsJSON, detail)
}

func (s *Service) deletionByID(ctx context.Context, deletionID string) (Deletion, error) {
	var deletion Deletion
	var resultsJSON []byte
	err := s.pool.QueryRow(ctx,
		`SELECT id, workspace_id, state, requested_by, requested_at, detail, results
		 FROM workspace_deletions WHERE id = $1`, deletionID,
	).Scan(&deletion.ID, &deletion.WorkspaceID, &deletion.State, &deletion.RequestedBy,
		&deletion.RequestedAt, &deletion.Detail, &resultsJSON)
	if err != nil {
		return Deletion{}, err
	}
	_ = json.Unmarshal(resultsJSON, &deletion.Results)
	return deletion, nil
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
	// Keep only the error code or a stable identifier so raw SQL, connection strings, or secrets never reach external records.
	var apiErr v1.APIError
	if errors.As(err, &apiErr) {
		return string(apiErr.Code)
	}
	return fmt.Sprintf("resource_detach_error")
}
