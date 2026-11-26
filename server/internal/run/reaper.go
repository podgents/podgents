// Package run closes out workspace deletion: in-flight runs block deletion, queued runs are explicitly closed at teardown.
package run

import (
	"context"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/podgents/podgents/server/internal/team"
)

// Reaper participates in workspace deletion. Runs do not destroy external
// resources themselves; executing runs must finish or be reconciled first,
// so no executor keeps advancing after deletion.
type Reaper struct{}

// Name implements team.Reaper.
func (Reaper) Name() string { return "runs" }

// Inventory implements team.Reaper: leased/running/waiting runs are blockers.
func (Reaper) Inventory(ctx context.Context, db *pgxpool.Pool, workspaceID string) (team.Inventory, error) {
	var inFlight int
	if err := db.QueryRow(ctx, `
		SELECT count(*) FROM runs
		WHERE workspace_id = $1 AND state IN ('leased', 'running', 'waiting')`,
		workspaceID).Scan(&inFlight); err != nil {
		return team.Inventory{}, err
	}
	inventory := team.Inventory{External: []team.ExternalResource{}, Blockers: []team.Blocker{}}
	if inFlight > 0 {
		inventory.Blockers = append(inventory.Blockers, team.Blocker{
			Reason: "in_flight_runs", Resource: "runs", Count: inFlight,
			Detail: "执行中的运行必须先完成或明确对账，避免删除空间后仍有执行端在推进",
		})
	}
	return inventory, nil
}

// Detach implements team.Reaper: closes queued runs and unconsumed inputs,
// and releases leases. In-flight runs are already blocked by Inventory, so
// these updates are a defensive teardown.
func (Reaper) Detach(ctx context.Context, tx pgx.Tx, workspaceID string) (team.ReapResult, error) {
	if _, err := tx.Exec(ctx, `
		UPDATE run_inputs SET state = 'requeued'
		WHERE workspace_id = $1 AND state = 'delivered'`, workspaceID); err != nil {
		return team.ReapResult{}, fmt.Errorf("requeue run inputs: %w", err)
	}
	if _, err := tx.Exec(ctx, `
		UPDATE run_attempts SET state = 'abandoned', lease_expires_at = NULL,
		       finished_at = coalesce(finished_at, now()), updated_at = now()
		WHERE workspace_id = $1 AND state IN ('leased', 'running')`, workspaceID); err != nil {
		return team.ReapResult{}, fmt.Errorf("abandon run attempts: %w", err)
	}
	tag, err := tx.Exec(ctx, `
		UPDATE runs SET state = 'failed', failure_stage = 'lease', retryable = false,
		       continue_key = 'workspace_deleted', current_attempt_id = NULL, updated_at = now()
		WHERE workspace_id = $1 AND state IN ('queued', 'leased', 'running', 'waiting')`, workspaceID)
	if err != nil {
		return team.ReapResult{}, fmt.Errorf("close runs: %w", err)
	}
	return team.ReapResult{
		Resource: "runs", State: "detached", Affected: int(tag.RowsAffected()),
		Detail: "排队与在途运行已明确关闭，未消费输入回到待处理；执行端本地进程不在平台侧销毁",
	}, nil
}
