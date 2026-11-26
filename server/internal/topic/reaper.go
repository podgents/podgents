package topic

import (
	"context"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/podgents/podgents/server/internal/team"
)

// Reaper cleans up topic, subtopic, message link, work group and project data when a workspace is deleted.
// Real machines, clusters and applications are not destroyed here; in-flight work blocks deletion and must be settled first.
type Reaper struct{}

// Name implements team.Reaper.
func (Reaper) Name() string { return "topics" }

// Inventory implements team.Reaper: in-flight work items are blockers; queued work that has not started can be cancelled on deletion.
func (Reaper) Inventory(ctx context.Context, db *pgxpool.Pool, workspaceID string) (team.Inventory, error) {
	var inFlight int
	if err := db.QueryRow(ctx, `
		SELECT count(*) FROM topic_work_items
		WHERE workspace_id = $1 AND state = 'claimed'`, workspaceID).Scan(&inFlight); err != nil {
		return team.Inventory{}, err
	}
	inventory := team.Inventory{External: []team.ExternalResource{}, Blockers: []team.Blocker{}}
	if inFlight > 0 {
		inventory.Blockers = append(inventory.Blockers, team.Blocker{
			Reason: "in_flight_topic_work", Resource: "topics", Count: inFlight,
			Detail: "执行中的话题工作必须先完成或明确失败，避免删除空间后仍产生未收口的执行",
		})
	}
	return inventory, nil
}

// Detach implements team.Reaper: cancels queued work that has not started and soft-deletes topics, work groups and projects.
func (Reaper) Detach(ctx context.Context, tx pgx.Tx, workspaceID string) (team.ReapResult, error) {
	cancelled, err := tx.Exec(ctx, `
		UPDATE topic_work_items SET state = 'cancelled', completed_at = now()
		WHERE workspace_id = $1 AND state = 'pending'`, workspaceID)
	if err != nil {
		return team.ReapResult{}, fmt.Errorf("cancel pending topic work: %w", err)
	}
	topics, err := tx.Exec(ctx, `
		UPDATE topics SET deleted_at = now(), version = version + 1, updated_at = now()
		WHERE workspace_id = $1 AND deleted_at IS NULL`, workspaceID)
	if err != nil {
		return team.ReapResult{}, fmt.Errorf("detach topics: %w", err)
	}
	if _, err := tx.Exec(ctx, `
		UPDATE work_groups SET deleted_at = now(), version = version + 1, updated_at = now()
		WHERE workspace_id = $1 AND deleted_at IS NULL`, workspaceID); err != nil {
		return team.ReapResult{}, fmt.Errorf("detach work groups: %w", err)
	}
	if _, err := tx.Exec(ctx, `
		UPDATE projects SET deleted_at = now(), version = version + 1, updated_at = now()
		WHERE workspace_id = $1 AND deleted_at IS NULL`, workspaceID); err != nil {
		return team.ReapResult{}, fmt.Errorf("detach projects: %w", err)
	}
	return team.ReapResult{
		Resource: "topics", State: "detached",
		Affected: int(topics.RowsAffected() + cancelled.RowsAffected()),
		Detail:   "话题、子话题、工作群与项目已软删除；未启动的排队工作已取消",
	}, nil
}
