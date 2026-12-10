package audit

import (
	"context"
	"encoding/json"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	v1 "github.com/podgents/podgents/contracts/go/v1"
)

const (
	defaultListLimit = 50
	maxListLimit     = 200
)

// Record represents a persisted audit log entry returned by read queries.
type Record struct {
	ID          int64           `json:"id"`
	WorkspaceID string          `json:"workspace_id,omitempty"`
	ActorKind   string          `json:"actor_kind"`
	ActorID     string          `json:"actor_id"`
	ActorName   string          `json:"actor_name,omitempty"`
	Action      string          `json:"action"`
	TargetKind  string          `json:"target_kind"`
	TargetID    string          `json:"target_id"`
	TargetName  string          `json:"target_name,omitempty"`
	RequestID   string          `json:"request_id,omitempty"`
	TraceID     string          `json:"trace_id,omitempty"`
	Details     json.RawMessage `json:"details"`
	CreatedAt   time.Time       `json:"created_at"`
}

// Query specifies workspace-scoped filters and cursor pagination for audit log reads.
type Query struct {
	WorkspaceID  string
	From         *time.Time
	To           *time.Time
	ActorKind    string
	ActorID      string
	Action       string
	ActionPrefix string
	TargetKind   string
	TargetID     string
	Search       string
	BeforeID     int64
	Limit        int
}

// Page holds one cursor-paginated slice of audit records ordered newest first.
type Page struct {
	Items        []Record `json:"items"`
	HasMore      bool     `json:"has_more"`
	NextBeforeID int64    `json:"next_before_id,omitempty"`
}

// Service provides read-only queries over the workspace audit log.
type Service struct {
	pool *pgxpool.Pool
}

// NewService constructs a read-only audit log query service.
func NewService(pool *pgxpool.Pool) *Service {
	return &Service{pool: pool}
}

// List queries workspace-scoped audit entries newest first with optional filters and keyset pagination.
func (s *Service) List(ctx context.Context, q Query) (Page, error) {
	if s == nil || s.pool == nil {
		return Page{}, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	if _, err := uuid.Parse(q.WorkspaceID); err != nil {
		return Page{}, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "workspace_id"})
	}
	if q.From != nil && q.To != nil && q.From.After(*q.To) {
		return Page{}, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "from", "reason": "from_after_to"})
	}
	limit := q.Limit
	if limit <= 0 {
		limit = defaultListLimit
	}
	if limit > maxListLimit {
		limit = maxListLimit
	}

	args := []any{q.WorkspaceID}
	conditions := []string{"workspace_id = $1"}
	addArg := func(value any) string {
		args = append(args, value)
		return "$" + strconv.Itoa(len(args))
	}

	if q.From != nil {
		conditions = append(conditions, "created_at >= "+addArg(q.From.UTC()))
	}
	if q.To != nil {
		conditions = append(conditions, "created_at <= "+addArg(q.To.UTC()))
	}
	if v := strings.TrimSpace(q.ActorKind); v != "" {
		conditions = append(conditions, "actor_kind = "+addArg(v))
	}
	if v := strings.TrimSpace(q.ActorID); v != "" {
		conditions = append(conditions, "actor_id = "+addArg(v))
	}
	if v := strings.TrimSpace(q.Action); v != "" {
		conditions = append(conditions, "action = "+addArg(v))
	}
	if v := strings.TrimSpace(q.ActionPrefix); v != "" {
		escaped := escapeLike(v) + "%"
		conditions = append(conditions, "action LIKE "+addArg(escaped)+` ESCAPE '\'`)
	}
	if v := strings.TrimSpace(q.TargetKind); v != "" {
		conditions = append(conditions, "target_kind = "+addArg(v))
	}
	if v := strings.TrimSpace(q.TargetID); v != "" {
		conditions = append(conditions, "target_id = "+addArg(v))
	}
	if tokens := strings.Fields(q.Search); len(tokens) > 0 {
		for _, token := range tokens {
			pattern := "%" + escapeLike(token) + "%"
			ref := addArg(pattern)
			conditions = append(conditions,
				"(action ILIKE "+ref+` ESCAPE '\' OR actor_id ILIKE `+ref+` ESCAPE '\' OR target_kind ILIKE `+ref+
					` ESCAPE '\' OR target_id ILIKE `+ref+` ESCAPE '\' OR request_id ILIKE `+ref+
					` ESCAPE '\' OR trace_id ILIKE `+ref+` ESCAPE '\' OR details::text ILIKE `+ref+` ESCAPE '\')`)
		}
	}
	if q.BeforeID > 0 {
		conditions = append(conditions, "id < "+addArg(q.BeforeID))
	}

	limitRef := addArg(limit + 1)
	sql := `
		SELECT id, coalesce(workspace_id::text, ''), actor_kind, actor_id, action,
		       target_kind, target_id, request_id, trace_id, details, created_at
		FROM audit_log
		WHERE ` + strings.Join(conditions, " AND ") + `
		ORDER BY id DESC
		LIMIT ` + limitRef

	rows, err := s.pool.Query(ctx, sql, args...)
	if err != nil {
		return Page{}, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	defer rows.Close()

	items := make([]Record, 0, limit)
	for rows.Next() {
		var rec Record
		var details []byte
		if err := rows.Scan(
			&rec.ID, &rec.WorkspaceID, &rec.ActorKind, &rec.ActorID, &rec.Action,
			&rec.TargetKind, &rec.TargetID, &rec.RequestID, &rec.TraceID, &details, &rec.CreatedAt,
		); err != nil {
			return Page{}, v1.NewAPIError(v1.ErrInternal, nil)
		}
		rec.CreatedAt = rec.CreatedAt.UTC()
		if len(details) == 0 {
			rec.Details = json.RawMessage(`{}`)
		} else {
			rec.Details = json.RawMessage(details)
		}
		items = append(items, rec)
	}
	if err := rows.Err(); err != nil {
		return Page{}, v1.NewAPIError(v1.ErrInternal, nil)
	}

	page := Page{Items: items}
	if len(items) > limit {
		page.Items = items[:limit]
		page.HasMore = true
		page.NextBeforeID = page.Items[len(page.Items)-1].ID
	}
	s.populateActorNames(ctx, q.WorkspaceID, page.Items)
	s.populateTargetNames(ctx, q.WorkspaceID, page.Items)
	return page, nil
}

func escapeLike(raw string) string {
	replacer := strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`)
	return replacer.Replace(raw)
}

// populateActorNames resolves human-readable display names for user, agent, and machine actors in batch.
func (s *Service) populateActorNames(ctx context.Context, workspaceID string, items []Record) {
	if len(items) == 0 {
		return
	}
	userSet, agentSet, machineSet := map[string]bool{}, map[string]bool{}, map[string]bool{}
	for _, rec := range items {
		if _, err := uuid.Parse(rec.ActorID); err != nil {
			continue
		}
		switch rec.ActorKind {
		case "user":
			userSet[rec.ActorID] = true
		case "agent":
			agentSet[rec.ActorID] = true
		case "machine":
			machineSet[rec.ActorID] = true
		}
	}

	userNames := s.lookupNames(ctx, `SELECT id::text, display_name FROM users WHERE id = ANY($1::uuid[])`, setKeys(userSet))
	agentNames := s.lookupWorkspaceNames(ctx, `SELECT id::text, name FROM agents WHERE workspace_id = $1 AND id = ANY($2::uuid[])`, workspaceID, setKeys(agentSet))
	machineNames := s.lookupWorkspaceNames(ctx, `SELECT id::text, name FROM machines WHERE workspace_id = $1 AND id = ANY($2::uuid[])`, workspaceID, setKeys(machineSet))

	for i := range items {
		switch items[i].ActorKind {
		case "user":
			items[i].ActorName = userNames[items[i].ActorID]
		case "agent":
			items[i].ActorName = agentNames[items[i].ActorID]
		case "machine":
			items[i].ActorName = machineNames[items[i].ActorID]
		}
	}
}

// populateTargetNames resolves human-readable labels for common workspace target kinds in batch.
func (s *Service) populateTargetNames(ctx context.Context, workspaceID string, items []Record) {
	if len(items) == 0 {
		return
	}
	byKind := map[string]map[string]bool{}
	for _, rec := range items {
		if rec.TargetKind == "" {
			continue
		}
		if _, err := uuid.Parse(rec.TargetID); err != nil {
			continue
		}
		set := byKind[rec.TargetKind]
		if set == nil {
			set = map[string]bool{}
			byKind[rec.TargetKind] = set
		}
		set[rec.TargetID] = true
	}

	resolved := map[string]map[string]string{}
	resolveWorkspace := func(kind, query string) {
		if ids := setKeys(byKind[kind]); len(ids) > 0 {
			resolved[kind] = s.lookupWorkspaceNames(ctx, query, workspaceID, ids)
		}
	}
	resolveGlobal := func(kind, query string) {
		if ids := setKeys(byKind[kind]); len(ids) > 0 {
			resolved[kind] = s.lookupNames(ctx, query, ids)
		}
	}

	resolveWorkspace("project", `SELECT id::text, name FROM projects WHERE workspace_id = $1 AND id = ANY($2::uuid[])`)
	resolveWorkspace("app", `SELECT id::text, name FROM apps WHERE workspace_id = $1 AND id = ANY($2::uuid[])`)
	resolveWorkspace("topic", `SELECT id::text, title FROM topics WHERE workspace_id = $1 AND id = ANY($2::uuid[])`)
	resolveWorkspace("agent", `SELECT id::text, name FROM agents WHERE workspace_id = $1 AND id = ANY($2::uuid[])`)
	resolveWorkspace("machine", `SELECT id::text, name FROM machines WHERE workspace_id = $1 AND id = ANY($2::uuid[])`)
	resolveWorkspace("cluster", `SELECT id::text, name FROM clusters WHERE workspace_id = $1 AND id = ANY($2::uuid[])`)
	resolveWorkspace("environment", `SELECT id::text, name FROM environments WHERE workspace_id = $1 AND id = ANY($2::uuid[])`)
	resolveWorkspace("role", `SELECT id::text, name FROM workspace_roles WHERE workspace_id = $1 AND id = ANY($2::uuid[])`)
	resolveWorkspace("field", `SELECT id::text, coalesce(nullif(label, ''), field_key) FROM field_definitions WHERE workspace_id = $1 AND id = ANY($2::uuid[])`)
	resolveWorkspace("work_group", `SELECT id::text, name FROM work_groups WHERE workspace_id = $1 AND id = ANY($2::uuid[])`)
	resolveWorkspace("connection", `SELECT id::text, name FROM connections WHERE workspace_id = $1 AND id = ANY($2::uuid[])`)
	resolveWorkspace("automation", `SELECT id::text, name FROM automations WHERE workspace_id = $1 AND id = ANY($2::uuid[])`)
	resolveGlobal("workspace", `SELECT id::text, name FROM workspaces WHERE id = ANY($1::uuid[])`)
	resolveGlobal("member", `SELECT id::text, display_name FROM users WHERE id = ANY($1::uuid[])`)
	resolveGlobal("user", `SELECT id::text, display_name FROM users WHERE id = ANY($1::uuid[])`)

	for i := range items {
		if names := resolved[items[i].TargetKind]; names != nil {
			items[i].TargetName = names[items[i].TargetID]
		}
	}
}

func setKeys(m map[string]bool) []string {
	if len(m) == 0 {
		return nil
	}
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	return out
}

func (s *Service) lookupNames(ctx context.Context, query string, ids []string) map[string]string {
	out := map[string]string{}
	if len(ids) == 0 {
		return out
	}
	rows, err := s.pool.Query(ctx, query, ids)
	if err != nil {
		return out
	}
	defer rows.Close()
	for rows.Next() {
		var id, name string
		if rows.Scan(&id, &name) == nil {
			out[id] = name
		}
	}
	return out
}

func (s *Service) lookupWorkspaceNames(ctx context.Context, query, workspaceID string, ids []string) map[string]string {
	out := map[string]string{}
	if len(ids) == 0 {
		return out
	}
	rows, err := s.pool.Query(ctx, query, workspaceID, ids)
	if err != nil {
		return out
	}
	defer rows.Close()
	for rows.Next() {
		var id, name string
		if rows.Scan(&id, &name) == nil {
			out[id] = name
		}
	}
	return out
}
