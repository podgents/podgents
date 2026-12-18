// Package repository maintains the workspace-level repository catalog.
//
// The repository does not host source code: it only records that a workspace has a
// given repository and which machines hold reusable bare mirror caches for it.
// Real caches are maintained locally by the Daemon; heartbeats report only summaries.
package repository

import (
	"context"
	"encoding/json"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/server/internal/sqlkit"
)

// Report is a repository cache summary reported by a Daemon.
type Report struct {
	URL           string     `json:"url"`
	Name          string     `json:"name"`
	DefaultBranch string     `json:"default_branch,omitempty"`
	WorktreeCount int        `json:"worktree_count"`
	LastUsedAt    *time.Time `json:"last_used_at,omitempty"`
}

// Cache is the cache state of a repository on one machine.
type Cache struct {
	MachineID     string     `json:"machine_id"`
	MachineName   string     `json:"machine_name"`
	WorktreeCount int        `json:"worktree_count"`
	LastUsedAt    *time.Time `json:"last_used_at,omitempty"`
}

// Repository is a record in the workspace repository catalog.
type Repository struct {
	ID            string     `json:"id"`
	URL           string     `json:"url"`
	Name          string     `json:"name"`
	DefaultBranch string     `json:"default_branch,omitempty"`
	WorktreeCount int        `json:"worktree_count"`
	LastUsedAt    *time.Time `json:"last_used_at,omitempty"`
	Caches        []Cache    `json:"caches"`
	CreatedAt     time.Time  `json:"created_at"`
	UpdatedAt     time.Time  `json:"updated_at"`
	CacheCount    int        `json:"cache_count"`
	MachineCount  int        `json:"machine_count"`
}

// Service is the entry point for reading the catalog and reporting caches.
type Service struct {
	pool *pgxpool.Pool
}

// New constructs a repository catalog service.
func New(pool *pgxpool.Pool) *Service { return &Service{pool: pool} }

const upsertRepoCacheSQL = `
	WITH repo AS (
		INSERT INTO workspace_repos (workspace_id, url, name, default_branch, updated_at)
		VALUES ($1, $2, $3, $4, $5)
		ON CONFLICT (workspace_id, url) DO UPDATE
		SET name = EXCLUDED.name, default_branch = EXCLUDED.default_branch, updated_at = EXCLUDED.updated_at
		RETURNING id
	)
	INSERT INTO workspace_repo_caches
		(workspace_id, repo_id, machine_id, worktree_count, last_used_at, reported_at)
	SELECT $1, repo.id, $6, $7, $8, $5 FROM repo
	ON CONFLICT (repo_id, machine_id) DO UPDATE
	SET worktree_count = EXCLUDED.worktree_count,
	    last_used_at = EXCLUDED.last_used_at,
	    reported_at = EXCLUDED.reported_at`

const deleteOrphanReposSQL = `
	DELETE FROM workspace_repos r
	WHERE r.workspace_id = $1
	  AND NOT EXISTS (SELECT 1 FROM workspace_repo_caches c WHERE c.repo_id = r.id)`

// ReportCaches replaces a machine's cache records with its full summary and
// removes caches that no longer exist along with empty repositories.
//
// A nil reports means no summary is available; an empty slice explicitly reports no caches.
func (s *Service) ReportCaches(ctx context.Context, tx pgx.Tx, workspaceID, machineID string,
	reports []Report, now time.Time) error {
	if reports == nil {
		return nil
	}
	urls := make([]string, 0, len(reports))
	batch := &pgx.Batch{}
	for _, report := range reports {
		url := strings.TrimSpace(report.URL)
		if url == "" {
			continue
		}
		urls = append(urls, url)
		batch.Queue(upsertRepoCacheSQL,
			workspaceID, url, report.Name, report.DefaultBranch, now,
			machineID, report.WorktreeCount, report.LastUsedAt)
	}
	// Delete only caches this machine did not report; other machines' caches remain untouched.
	batch.Queue(`
		DELETE FROM workspace_repo_caches c
		USING workspace_repos r
		WHERE c.repo_id = r.id
		  AND c.workspace_id = $1
		  AND c.machine_id = $2
		  AND NOT (r.url = ANY(CAST($3 AS text[])))`,
		workspaceID, machineID, urls)
	batch.Queue(deleteOrphanReposSQL, workspaceID)

	if err := sqlkit.ExecBatch(ctx, tx, batch); err != nil {
		return v1.NewAPIError(v1.ErrInternal, nil)
	}
	return nil
}

// RemoveMachine deletes cache records for an unbound machine and removes repositories left without caches.
func (s *Service) RemoveMachine(ctx context.Context, tx pgx.Tx, workspaceID, machineID string) error {
	batch := &pgx.Batch{}
	batch.Queue(`DELETE FROM workspace_repo_caches WHERE workspace_id = $1 AND machine_id = $2`, workspaceID, machineID)
	batch.Queue(deleteOrphanReposSQL, workspaceID)
	if err := sqlkit.ExecBatch(ctx, tx, batch); err != nil {
		return v1.NewAPIError(v1.ErrInternal, nil)
	}
	return nil
}

// List returns repositories in the workspace that are still cached by at least one online machine.
func (s *Service) List(ctx context.Context, workspaceID string) ([]Repository, error) {
	items, err := sqlkit.QueryAllCap(ctx, s.pool, 16, `
		SELECT r.id, r.url, r.name, r.default_branch, r.created_at, r.updated_at,
		       COALESCE(SUM(c.worktree_count), 0)::int AS worktree_count,
		       MAX(c.last_used_at) AS last_used_at,
		       COALESCE(
		           json_agg(json_build_object(
		               'machine_id', m.id,
		               'machine_name', m.name,
		               'worktree_count', c.worktree_count,
		               'last_used_at', c.last_used_at
		           ) ORDER BY m.name, m.id) FILTER (WHERE m.id IS NOT NULL),
		           '[]'::json
		       ) AS caches
		FROM workspace_repos r
		JOIN workspace_repo_caches c ON c.repo_id = r.id AND c.workspace_id = r.workspace_id
		JOIN machines m ON m.id = c.machine_id AND m.workspace_id = r.workspace_id AND m.revoked_at IS NULL
		WHERE r.workspace_id = $1
		GROUP BY r.id
		ORDER BY MAX(c.last_used_at) DESC NULLS LAST, r.created_at DESC`,
		scanRepository, workspaceID)
	if err != nil {
		return nil, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	return items, nil
}

func scanRepository(sc sqlkit.Scanner) (Repository, error) {
	var item Repository
	var cachesJSON []byte
	if err := sc.Scan(&item.ID, &item.URL, &item.Name, &item.DefaultBranch,
		&item.CreatedAt, &item.UpdatedAt, &item.WorktreeCount, &item.LastUsedAt, &cachesJSON); err != nil {
		return Repository{}, err
	}
	if err := json.Unmarshal(cachesJSON, &item.Caches); err != nil {
		return Repository{}, err
	}
	if item.Caches == nil {
		item.Caches = []Cache{}
	}
	item.MachineCount = len(item.Caches)
	return item, nil
}
