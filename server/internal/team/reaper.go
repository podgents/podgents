package team

import (
	"context"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// ExternalResource is an external resource attached to a workspace. Deleting a workspace only detaches it, never destroys it.
type ExternalResource struct {
	Kind   string `json:"kind"`
	ID     string `json:"id"`
	Name   string `json:"name"`
	Action string `json:"action"`
}

// Blocker explains why a workspace cannot be deleted right now.
type Blocker struct {
	Reason   string `json:"reason"`
	Resource string `json:"resource"`
	Detail   string `json:"detail"`
	Count    int    `json:"count"`
}

// Inventory is the pre-deletion inventory of a single resource module.
type Inventory struct {
	Members      int
	Invitations  int
	Files        int
	Connections  int
	Applications int
	External     []ExternalResource
	Blockers     []Blocker
}

// ReapResult is the reaping result for a single resource module. Failure does not mean destroyed.
type ReapResult struct {
	Resource string `json:"resource"`
	State    string `json:"state"`
	Detail   string `json:"detail,omitempty"`
	Affected int    `json:"affected"`
}

// Reaper is the only interface resource modules use to hook into workspace deletion.
// Modules must implement and register it so deletion covers their resources;
// unregistered modules are explicitly marked as skipped in the results.
type Reaper interface {
	Name() string
	Inventory(ctx context.Context, db *pgxpool.Pool, workspaceID string) (Inventory, error)
	// Detach removes platform-side bindings within the same transaction. Implementations must not destroy real machines, clusters, or third-party resources.
	Detach(ctx context.Context, tx pgx.Tx, workspaceID string) (ReapResult, error)
}

// Registry is the registry of reaper modules.
type Registry struct {
	reapers []Reaper
	pending []string
}

// NewRegistry builds a registry; the caller registers the core reapers.
func NewRegistry(reapers ...Reaper) *Registry {
	return &Registry{reapers: append([]Reaper(nil), reapers...)}
}

// Register adds a resource module reaper.
func (r *Registry) Register(reaper Reaper) {
	if reaper == nil {
		return
	}
	r.reapers = append(r.reapers, reaper)
}

// MarkPending declares resource modules that are not implemented yet; deletion results mark them as skipped.
func (r *Registry) MarkPending(names ...string) {
	r.pending = append(r.pending, names...)
}

// Reapers returns the registered modules.
func (r *Registry) Reapers() []Reaper {
	return append([]Reaper(nil), r.reapers...)
}

// Pending returns the names of unregistered modules.
func (r *Registry) Pending() []string {
	return append([]string(nil), r.pending...)
}

// CoreReaper reaps the platform data owned by this task: members, invitations, file metadata, connection and secret references,
// field definitions, and the workspace itself. Data for other modules is handled by their own Reapers.
type CoreReaper struct{}

// Name implements Reaper.
func (CoreReaper) Name() string { return "core" }

// Inventory implements Reaper.
func (CoreReaper) Inventory(ctx context.Context, db *pgxpool.Pool, workspaceID string) (Inventory, error) {
	var inventory Inventory
	var inFlight int
	err := db.QueryRow(ctx, `
		SELECT
			(SELECT count(*) FROM workspace_members WHERE workspace_id = $1 AND removed_at IS NULL),
			(SELECT count(*) FROM workspace_invitations
			  WHERE workspace_id = $1 AND accepted_at IS NULL AND revoked_at IS NULL AND expires_at > now()),
			(SELECT count(*) FROM files WHERE workspace_id = $1 AND deleted_at IS NULL),
			(SELECT count(*) FROM connections WHERE workspace_id = $1 AND deleted_at IS NULL),
			(SELECT count(*) FROM operation_journal
			  WHERE workspace_id = $1 AND state IN ('requested', 'approved', 'unknown'))`,
		workspaceID,
	).Scan(&inventory.Members, &inventory.Invitations, &inventory.Files, &inventory.Connections, &inFlight)
	if err != nil {
		return Inventory{}, err
	}
	if inFlight > 0 {
		inventory.Blockers = append(inventory.Blockers, Blocker{
			Reason:   "in_flight_operations",
			Resource: "operations",
			Count:    inFlight,
			Detail:   "在途提权或外部操作必须先完成并记录结果，避免删除后留下不可收口的副作用",
		})
	}
	return inventory, nil
}

// Detach implements Reaper: it removes platform-side bindings and marks the workspace deleted. External resources are not destroyed here.
func (CoreReaper) Detach(ctx context.Context, tx pgx.Tx, workspaceID string) (ReapResult, error) {
	members, err := tx.Exec(ctx, `
		UPDATE workspace_members SET removed_at = now(), version = version + 1, updated_at = now()
		WHERE workspace_id = $1 AND removed_at IS NULL`, workspaceID)
	if err != nil {
		return ReapResult{}, fmt.Errorf("detach members: %w", err)
	}
	if _, err := tx.Exec(ctx, `
		UPDATE workspace_invitations SET revoked_at = now()
		WHERE workspace_id = $1 AND accepted_at IS NULL AND revoked_at IS NULL`, workspaceID); err != nil {
		return ReapResult{}, fmt.Errorf("revoke invitations: %w", err)
	}
	files, err := tx.Exec(ctx, `
		UPDATE files SET deleted_at = now() WHERE workspace_id = $1 AND deleted_at IS NULL`, workspaceID)
	if err != nil {
		return ReapResult{}, fmt.Errorf("detach files: %w", err)
	}
	if _, err := tx.Exec(ctx, `
		UPDATE connections SET deleted_at = now() WHERE workspace_id = $1 AND deleted_at IS NULL`, workspaceID); err != nil {
		return ReapResult{}, fmt.Errorf("detach connections: %w", err)
	}
	if _, err := tx.Exec(ctx, `
		UPDATE secrets SET cleared_at = now() WHERE workspace_id = $1 AND cleared_at IS NULL`, workspaceID); err != nil {
		return ReapResult{}, fmt.Errorf("clear secrets: %w", err)
	}
	if _, err := tx.Exec(ctx, `
		UPDATE field_definitions SET deleted_at = now() WHERE workspace_id = $1 AND deleted_at IS NULL`, workspaceID); err != nil {
		return ReapResult{}, fmt.Errorf("detach field definitions: %w", err)
	}
	if _, err := tx.Exec(ctx, `
		UPDATE workspaces SET deleted_at = now(), deletion_state = 'deleted', version = version + 1, updated_at = now()
		WHERE id = $1`, workspaceID); err != nil {
		return ReapResult{}, fmt.Errorf("mark workspace deleted: %w", err)
	}
	return ReapResult{
		Resource: "core",
		State:    "detached",
		Affected: int(members.RowsAffected() + files.RowsAffected()),
		Detail:   "成员、邀请、文件元数据、连接与秘密引用、字段定义已收口",
	}, nil
}
