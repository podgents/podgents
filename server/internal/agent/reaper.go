// Package agent reaps workspace deletions: agents and skills only unbind from the platform; external resources are not destroyed.
package agent

import (
	"context"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/podgents/podgents/server/internal/team"
)

// Reaper reaps agent configs, skill directories, and agent variable ciphertext.
type Reaper struct{}

// Name implements team.Reaper.
func (Reaper) Name() string { return "agents" }

// Inventory implements team.Reaper: in-flight privilege escalations are counted by the core reaper; agents do not block deletion.
func (Reaper) Inventory(context.Context, *pgxpool.Pool, string) (team.Inventory, error) {
	return team.Inventory{}, nil
}

// Detach implements team.Reaper: soft-deletes configs and skills, clears variable ciphertext, and leaves real machines and third-party connections untouched.
func (Reaper) Detach(ctx context.Context, tx pgx.Tx, workspaceID string) (team.ReapResult, error) {
	agents, err := tx.Exec(ctx, `
		UPDATE agents SET deleted_at = now(), updated_at = now()
		WHERE workspace_id = $1 AND deleted_at IS NULL`, workspaceID)
	if err != nil {
		return team.ReapResult{}, err
	}
	skills, err := tx.Exec(ctx, `
		UPDATE skills SET deleted_at = now(), updated_at = now()
		WHERE workspace_id = $1 AND deleted_at IS NULL`, workspaceID)
	if err != nil {
		return team.ReapResult{}, err
	}
	if _, err := tx.Exec(ctx, `
		UPDATE secrets SET cleared_at = now(), updated_at = now()
		WHERE workspace_id = $1 AND purpose = 'agent_variable' AND cleared_at IS NULL`, workspaceID); err != nil {
		return team.ReapResult{}, err
	}
	return team.ReapResult{
		Resource: "agents",
		State:    "detached",
		Affected: int(agents.RowsAffected() + skills.RowsAffected()),
		Detail:   "Agent 配置版本、技能目录与变量密文已收口；历史版本保留",
	}, nil
}
