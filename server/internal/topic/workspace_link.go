package topic

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/server/internal/sqlkit"
)

const maxWorkspaceLinks = 200

// WorkspaceLink is a workspace-level public link candidate saved from projects.
type WorkspaceLink struct {
	URL       string    `json:"url"`
	CreatedAt time.Time `json:"created_at"`
}

// ListLinks returns the public links recorded in the workspace, most recently saved first.
func (s *ProjectService) ListLinks(ctx context.Context, workspaceID, actorUserID string) ([]WorkspaceLink, error) {
	if err := requireMember(ctx, s.pool, workspaceID, actorUserID); err != nil {
		return nil, err
	}
	items, err := sqlkit.QueryAllCap(ctx, s.pool, 8, `
		SELECT url, created_at FROM workspace_links
		WHERE workspace_id = $1
		ORDER BY created_at DESC, url
		LIMIT $2`,
		func(s sqlkit.Scanner) (WorkspaceLink, error) {
			var item WorkspaceLink
			err := s.Scan(&item.URL, &item.CreatedAt)
			item.CreatedAt = item.CreatedAt.UTC()
			return item, err
		}, workspaceID, maxWorkspaceLinks)
	if err != nil {
		return nil, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	return items, nil
}

// rememberLinks batch-records a project's newly saved links into the workspace list.
func rememberLinks(ctx context.Context, tx pgx.Tx, workspaceID, actorUserID string, links []string) error {
	if len(links) == 0 {
		return nil
	}
	if _, err := tx.Exec(ctx, `
		INSERT INTO workspace_links (workspace_id, url, created_by)
		SELECT $1, unnest($2::text[]), $3
		ON CONFLICT (workspace_id, url) DO NOTHING`,
		workspaceID, links, actorUserID); err != nil {
		return v1.NewAPIError(v1.ErrInternal, nil)
	}
	return nil
}
