package topic

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5"

	v1 "github.com/podgents/podgents/contracts/go/v1"
)

// maxWorkspaceLinks caps the candidates returned: the list is only used for picking during entry and is not paginated.
const maxWorkspaceLinks = 200

// WorkspaceLink is a workspace-level public link candidate.
//
// Links saved by a project are recorded into the workspace list automatically, so other projects can pick them later;
// the list is not project content, and deleting a project does not affect recorded candidates.
type WorkspaceLink struct {
	URL       string    `json:"url"`
	CreatedAt time.Time `json:"created_at"`
}

// ListLinks returns the public links recorded in the workspace, most recently saved first.
func (s *ProjectService) ListLinks(ctx context.Context, workspaceID, actorUserID string) ([]WorkspaceLink, error) {
	if err := requireMember(ctx, s.pool, workspaceID, actorUserID); err != nil {
		return nil, err
	}
	rows, err := s.pool.Query(ctx, `
		SELECT url, created_at FROM workspace_links
		WHERE workspace_id = $1
		ORDER BY created_at DESC, url
		LIMIT $2`, workspaceID, maxWorkspaceLinks)
	if err != nil {
		return nil, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	defer rows.Close()
	items := make([]WorkspaceLink, 0, 8)
	for rows.Next() {
		var item WorkspaceLink
		if err := rows.Scan(&item.URL, &item.CreatedAt); err != nil {
			return nil, v1.NewAPIError(v1.ErrInternal, nil)
		}
		item.CreatedAt = item.CreatedAt.UTC()
		items = append(items, item)
	}
	if err := rows.Err(); err != nil {
		return nil, v1.NewAPIError(v1.ErrInternal, nil)
	}
	return items, nil
}

// rememberLinks records a project's newly saved links into the workspace list, ignoring existing URLs so repeated saves do not fail.
func rememberLinks(ctx context.Context, tx pgx.Tx, workspaceID, actorUserID string, links []string) error {
	for _, link := range links {
		if _, err := tx.Exec(ctx, `
			INSERT INTO workspace_links (workspace_id, url, created_by)
			VALUES ($1, $2, $3)
			ON CONFLICT (workspace_id, url) DO NOTHING`,
			workspaceID, link, actorUserID); err != nil {
			return v1.NewAPIError(v1.ErrInternal, nil)
		}
	}
	return nil
}
