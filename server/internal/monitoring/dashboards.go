package monitoring

import (
	"context"
	"encoding/json"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/server/internal/audit"
	"github.com/podgents/podgents/server/internal/sqlkit"
)

const maxDashboardPanels = 60

// DashboardFilters stores persisted dashboard-level target and label filters.
type DashboardFilters struct {
	ClusterIDs     []string            `json:"cluster_ids,omitempty"`
	EnvironmentIDs []string            `json:"environment_ids,omitempty"`
	MachineIDs     []string            `json:"machine_ids,omitempty"`
	AppIDs         []string            `json:"app_ids,omitempty"`
	Labels         map[string][]string `json:"labels,omitempty"`
}

// DashboardPanel describes a single visualization panel inside a monitoring dashboard.
type DashboardPanel struct {
	ID             string              `json:"id"`
	PresetID       string              `json:"preset_id,omitempty"`
	Title          string              `json:"title"`
	Viz            string              `json:"viz"`
	Metric         string              `json:"metric"`
	TargetKind     string              `json:"target_kind,omitempty"`
	TargetID       string              `json:"target_id,omitempty"`
	TargetIDs      []string            `json:"target_ids,omitempty"`
	Labels         map[string][]string `json:"labels,omitempty"`
	Plugin         string              `json:"plugin,omitempty"`
	Agg            string              `json:"agg,omitempty"`
	Range          string              `json:"range,omitempty"`
	Unit           string              `json:"unit,omitempty"`
	Decimals       *int                `json:"decimals,omitempty"`
	Min            *float64            `json:"min,omitempty"`
	Max            *float64            `json:"max,omitempty"`
	WarnThreshold  *float64            `json:"warn_threshold,omitempty"`
	CritThreshold  *float64            `json:"crit_threshold,omitempty"`
	Legend         *bool               `json:"legend,omitempty"`
	SeriesLimit    int                 `json:"series_limit,omitempty"`
	RefreshSeconds int                 `json:"refresh_seconds,omitempty"`
	ColorScheme    string              `json:"color_scheme,omitempty"`
	ColSpan        int                 `json:"col_span,omitempty"`
	RowSpan        int                 `json:"row_span,omitempty"`
}

// Dashboard represents a persisted workspace monitoring dashboard.
type Dashboard struct {
	ID             string           `json:"id"`
	WorkspaceID    string           `json:"workspace_id"`
	Name           string           `json:"name"`
	Description    string           `json:"description"`
	TimeRange      string           `json:"time_range"`
	RefreshSeconds int              `json:"refresh_seconds"`
	IsDefault      bool             `json:"is_default"`
	Filters        DashboardFilters `json:"filters,omitempty"`
	Panels         []DashboardPanel `json:"panels"`
	CreatedAt      time.Time        `json:"created_at"`
	UpdatedAt      time.Time        `json:"updated_at"`
}

// DashboardInput carries fields for creating or updating a monitoring dashboard.
type DashboardInput struct {
	Name           string           `json:"name"`
	Description    string           `json:"description,omitempty"`
	TimeRange      string           `json:"time_range,omitempty"`
	RefreshSeconds int              `json:"refresh_seconds,omitempty"`
	IsDefault      bool             `json:"is_default,omitempty"`
	Filters        DashboardFilters `json:"filters,omitempty"`
	Panels         []DashboardPanel `json:"panels"`
}

const dashboardColumns = `id::text, workspace_id::text, name, description, time_range, refresh_seconds,
		       is_default, filters, panels, created_at, updated_at`

// ListDashboards returns all monitoring dashboards in a workspace ordered with default first.
func (s *Service) ListDashboards(ctx context.Context, workspaceID string) ([]Dashboard, error) {
	out, err := sqlkit.QueryAll(ctx, s.pool, `
		SELECT `+dashboardColumns+`
		FROM monitoring_dashboards
		WHERE workspace_id = $1
		ORDER BY is_default DESC, updated_at DESC, created_at ASC`, scanDashboard, workspaceID)
	if err != nil {
		return nil, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	return out, nil
}

// GetDashboard returns a single monitoring dashboard by ID.
func (s *Service) GetDashboard(ctx context.Context, workspaceID, dashboardID string) (Dashboard, error) {
	if _, err := uuid.Parse(dashboardID); err != nil {
		return Dashboard{}, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "dashboard_id"})
	}
	item, err := sqlkit.QueryOne(ctx, s.pool, `
		SELECT `+dashboardColumns+`
		FROM monitoring_dashboards
		WHERE workspace_id = $1 AND id = $2`, scanDashboard, workspaceID, dashboardID)
	if sqlkit.IsNotFound(err) {
		return Dashboard{}, v1.NewAPIError(v1.ErrNotFound, nil)
	}
	if err != nil {
		return Dashboard{}, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	return item, nil
}

// CreateDashboard validates and persists a new monitoring dashboard.
func (s *Service) CreateDashboard(ctx context.Context, workspaceID, actorKind, actorID string, in DashboardInput, meta RequestMeta) (Dashboard, error) {
	norm, err := normalizeDashboardInput(in)
	if err != nil {
		return Dashboard{}, err
	}
	filtersJSON, _ := json.Marshal(norm.Filters)
	panelsJSON, _ := json.Marshal(norm.Panels)
	actorUUID := parseActorUUID(actorID)

	created, err := sqlkit.WithTxValue(ctx, s.pool, func(tx pgx.Tx) (Dashboard, error) {
		if norm.IsDefault {
			if _, err := tx.Exec(ctx, `UPDATE monitoring_dashboards SET is_default = false WHERE workspace_id = $1 AND is_default = true`, workspaceID); err != nil {
				return Dashboard{}, v1.NewAPIError(v1.ErrInternal, nil)
			}
		}
		item, err := sqlkit.QueryOne(ctx, tx, `
			INSERT INTO monitoring_dashboards
				(workspace_id, name, description, time_range, refresh_seconds, is_default, filters, panels, created_by, updated_by)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $9)
			RETURNING `+dashboardColumns,
			scanDashboard, workspaceID, norm.Name, norm.Description, norm.TimeRange, norm.RefreshSeconds, norm.IsDefault, filtersJSON, panelsJSON, actorUUID)
		if err != nil {
			return Dashboard{}, v1.NewAPIError(v1.ErrInternal, nil)
		}
		if err := audit.Write(ctx, tx, audit.Entry{
			WorkspaceID: workspaceID, ActorKind: actorKind, ActorID: actorID,
			Action: "monitoring.dashboard.create", TargetKind: "monitoring_dashboard", TargetID: item.ID,
			RequestID: meta.RequestID, TraceID: meta.TraceID,
			Details: map[string]any{"name": item.Name, "panels": len(item.Panels)},
		}); err != nil {
			return Dashboard{}, v1.NewAPIError(v1.ErrInternal, nil)
		}
		return item, nil
	})
	if err != nil {
		return Dashboard{}, mapTxError(err)
	}
	return created, nil
}

// UpdateDashboard validates and updates an existing monitoring dashboard.
func (s *Service) UpdateDashboard(ctx context.Context, workspaceID, dashboardID, actorKind, actorID string, in DashboardInput, meta RequestMeta) (Dashboard, error) {
	if _, err := uuid.Parse(dashboardID); err != nil {
		return Dashboard{}, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "dashboard_id"})
	}
	norm, err := normalizeDashboardInput(in)
	if err != nil {
		return Dashboard{}, err
	}
	filtersJSON, _ := json.Marshal(norm.Filters)
	panelsJSON, _ := json.Marshal(norm.Panels)
	actorUUID := parseActorUUID(actorID)

	updated, err := sqlkit.WithTxValue(ctx, s.pool, func(tx pgx.Tx) (Dashboard, error) {
		if norm.IsDefault {
			if _, err := tx.Exec(ctx, `UPDATE monitoring_dashboards SET is_default = false WHERE workspace_id = $1 AND id <> $2 AND is_default = true`, workspaceID, dashboardID); err != nil {
				return Dashboard{}, v1.NewAPIError(v1.ErrInternal, nil)
			}
		}
		item, err := sqlkit.QueryOne(ctx, tx, `
			UPDATE monitoring_dashboards
			SET name = $3, description = $4, time_range = $5, refresh_seconds = $6,
			    is_default = $7, filters = $8, panels = $9, updated_by = $10, updated_at = now()
			WHERE workspace_id = $1 AND id = $2
			RETURNING `+dashboardColumns,
			scanDashboard, workspaceID, dashboardID, norm.Name, norm.Description, norm.TimeRange, norm.RefreshSeconds, norm.IsDefault, filtersJSON, panelsJSON, actorUUID)
		if sqlkit.IsNotFound(err) {
			return Dashboard{}, v1.NewAPIError(v1.ErrNotFound, nil)
		}
		if err != nil {
			return Dashboard{}, v1.NewAPIError(v1.ErrInternal, nil)
		}
		if err := audit.Write(ctx, tx, audit.Entry{
			WorkspaceID: workspaceID, ActorKind: actorKind, ActorID: actorID,
			Action: "monitoring.dashboard.update", TargetKind: "monitoring_dashboard", TargetID: item.ID,
			RequestID: meta.RequestID, TraceID: meta.TraceID,
			Details: map[string]any{"name": item.Name, "panels": len(item.Panels)},
		}); err != nil {
			return Dashboard{}, v1.NewAPIError(v1.ErrInternal, nil)
		}
		return item, nil
	})
	if err != nil {
		return Dashboard{}, mapTxError(err)
	}
	return updated, nil
}

// DeleteDashboard removes a monitoring dashboard.
func (s *Service) DeleteDashboard(ctx context.Context, workspaceID, dashboardID, actorKind, actorID string, meta RequestMeta) error {
	if _, err := uuid.Parse(dashboardID); err != nil {
		return v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "dashboard_id"})
	}
	err := sqlkit.WithTx(ctx, s.pool, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, `DELETE FROM monitoring_dashboards WHERE workspace_id = $1 AND id = $2`, workspaceID, dashboardID)
		if err != nil {
			return v1.NewAPIError(v1.ErrInternal, nil)
		}
		if tag.RowsAffected() == 0 {
			return v1.NewAPIError(v1.ErrNotFound, nil)
		}
		if err := audit.Write(ctx, tx, audit.Entry{
			WorkspaceID: workspaceID, ActorKind: actorKind, ActorID: actorID,
			Action: "monitoring.dashboard.delete", TargetKind: "monitoring_dashboard", TargetID: dashboardID,
			RequestID: meta.RequestID, TraceID: meta.TraceID,
		}); err != nil {
			return v1.NewAPIError(v1.ErrInternal, nil)
		}
		return nil
	})
	return mapTxError(err)
}

func scanDashboard(row sqlkit.Scanner) (Dashboard, error) {
	var item Dashboard
	var rawFilters, rawPanels []byte
	if err := row.Scan(
		&item.ID, &item.WorkspaceID, &item.Name, &item.Description, &item.TimeRange,
		&item.RefreshSeconds, &item.IsDefault, &rawFilters, &rawPanels, &item.CreatedAt, &item.UpdatedAt,
	); err != nil {
		return Dashboard{}, err
	}
	if len(rawFilters) > 0 {
		_ = json.Unmarshal(rawFilters, &item.Filters)
	}
	item.Panels = make([]DashboardPanel, 0)
	if len(rawPanels) > 0 {
		_ = json.Unmarshal(rawPanels, &item.Panels)
	}
	item.CreatedAt = item.CreatedAt.UTC()
	item.UpdatedAt = item.UpdatedAt.UTC()
	return item, nil
}
