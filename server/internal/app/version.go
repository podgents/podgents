package app

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/podgents/podgents/server/internal/sqlkit"
	"github.com/podgents/podgents/server/internal/team"
)

// Version is an application version view, produced only by a successful build or image resolution.
type Version struct {
	ID            string     `json:"id"`
	AppID         string     `json:"app_id"`
	Source        string     `json:"source"`
	CommitSHA     string     `json:"commit_sha,omitempty"`
	CommitMessage string     `json:"commit_message,omitempty"`
	CommitAuthor  string     `json:"commit_author,omitempty"`
	CommitAt      *time.Time `json:"commit_at,omitempty"`
	ImageDigest   string     `json:"image_digest"`
	ImageRef      string     `json:"image_ref"`
	Architecture  string     `json:"architecture,omitempty"`
	OS            string     `json:"os,omitempty"`
	BuildID       string     `json:"build_id,omitempty"`
	CreatedBy     string     `json:"created_by"`
	CreatedAt     time.Time  `json:"created_at"`
}

const versionSelectCols = `
	id, app_id, source, coalesce(commit_sha, ''), coalesce(commit_message, ''),
	coalesce(commit_author, ''), commit_at, image_digest, image_ref,
	architecture, os, coalesce(build_id::text, ''), created_by, created_at`

// ListVersions returns the application version history in descending order.
func (s *Service) ListVersions(ctx context.Context, workspaceID, appID string, limit int) ([]Version, error) {
	limit = sqlkit.ClampLimit(limit, 50, listWindowMax)
	out, err := sqlkit.QueryAllCap(ctx, s.pool, limit, `
		SELECT `+versionSelectCols+`
		FROM app_versions
		WHERE workspace_id = $1 AND app_id = $2
		ORDER BY created_at DESC LIMIT $3`, scanVersion, workspaceID, appID, limit)
	if err != nil {
		return nil, errUnavailable("")
	}
	return out, nil
}

// GetVersion returns a single application version.
func (s *Service) GetVersion(ctx context.Context, workspaceID, appID, versionID string) (Version, error) {
	item, err := sqlkit.QueryOneOrNotFound(ctx, s.pool, errNotFound(""), `
		SELECT `+versionSelectCols+`
		FROM app_versions
		WHERE workspace_id = $1 AND app_id = $2 AND id = $3`,
		scanVersion, workspaceID, appID, versionID)
	if err != nil {
		if sqlkit.IsNotFound(err) {
			return Version{}, errNotFound("")
		}
		return Version{}, err
	}
	return item, nil
}

func scanVersion(row sqlkit.Scanner) (Version, error) {
	var item Version
	if err := row.Scan(&item.ID, &item.AppID, &item.Source, &item.CommitSHA, &item.CommitMessage,
		&item.CommitAuthor, &item.CommitAt, &item.ImageDigest,
		&item.ImageRef, &item.Architecture, &item.OS, &item.BuildID, &item.CreatedBy,
		&item.CreatedAt); err != nil {
		if sqlkit.IsNotFound(err) {
			return Version{}, err
		}
		return Version{}, errUnavailable("")
	}
	item.CreatedAt = item.CreatedAt.UTC()
	item.CommitAt = utcPtr(item.CommitAt)
	return item, nil
}

// Reaper plugs application data into the workspace deletion flow.
//
// Applications own no external resources to destroy: builds run on user machines,
// and registries and clusters are detached by their own modules. The flow only
// cancels in-flight builds, soft-deletes applications, and revokes app environment secret references.
type Reaper struct{}

// Name implements team.Reaper.
func (Reaper) Name() string { return "applications" }

// Inventory counts applications and in-flight builds.
func (Reaper) Inventory(ctx context.Context, db *pgxpool.Pool, workspaceID string) (team.Inventory, error) {
	appsCount, err := sqlkit.QueryScalar[int](ctx, db, `
		SELECT count(*) FROM apps WHERE workspace_id = $1 AND deleted_at IS NULL`, workspaceID)
	if err != nil {
		return team.Inventory{}, err
	}
	inFlight, err := sqlkit.QueryScalar[int](ctx, db, `
		SELECT count(*) FROM app_builds
		WHERE workspace_id = $1 AND state IN ('queued', 'running')`, workspaceID)
	if err != nil {
		return team.Inventory{}, err
	}
	inventory := team.Inventory{Applications: appsCount}
	if inFlight > 0 {
		inventory.Blockers = append(inventory.Blockers, team.Blocker{
			Reason: "app_builds_in_flight", Resource: "applications", Count: inFlight,
			Detail: "应用构建仍在排队或在途，必须先完成或取消，避免删除后留下不可收口的执行",
		})
	}
	return inventory, nil
}

// Detach cancels in-flight builds, soft-deletes applications, and revokes app environment secrets in a transaction.
func (Reaper) Detach(ctx context.Context, tx pgx.Tx, workspaceID string) (team.ReapResult, error) {
	now := time.Now().UTC()
	if _, err := tx.Exec(ctx, `
		UPDATE app_builds
		SET state = 'cancelled', stage = 'cancelled', lease_expires_at = NULL,
		    finished_at = $2, updated_at = $2, version = version + 1,
		    error = jsonb_build_object('code','workspace_deleted','message','空间删除时取消构建')
		WHERE workspace_id = $1 AND state IN ('queued', 'running')`, workspaceID, now); err != nil {
		return team.ReapResult{}, err
	}
	if _, err := tx.Exec(ctx, `
		UPDATE secrets SET cleared_at = coalesce(cleared_at, $2), updated_at = $2
		WHERE workspace_id = $1 AND purpose = $3 AND cleared_at IS NULL`,
		workspaceID, now, secretPurposeName); err != nil {
		return team.ReapResult{}, err
	}
	tag, err := tx.Exec(ctx, `
		UPDATE apps SET deleted_at = $2, updated_at = $2, version = version + 1
		WHERE workspace_id = $1 AND deleted_at IS NULL`, workspaceID, now)
	if err != nil {
		return team.ReapResult{}, err
	}
	return team.ReapResult{
		Resource: "applications",
		State:    "detached",
		Affected: int(tag.RowsAffected()),
		Detail:   "已取消在途构建、软删除应用并撤销应用环境秘密引用；用户机器、镜像仓库与集群未被销毁",
	}, nil
}
