package monitoring

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/server/internal/audit"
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

// ListDashboards returns all monitoring dashboards in a workspace ordered with default first.
func (s *Service) ListDashboards(ctx context.Context, workspaceID string) ([]Dashboard, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT id::text, workspace_id::text, name, description, time_range, refresh_seconds,
		       is_default, filters, panels, created_at, updated_at
		FROM monitoring_dashboards
		WHERE workspace_id = $1
		ORDER BY is_default DESC, updated_at DESC, created_at ASC`, workspaceID)
	if err != nil {
		return nil, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	defer rows.Close()

	out := make([]Dashboard, 0)
	for rows.Next() {
		item, scanErr := scanDashboard(rows)
		if scanErr != nil {
			return nil, v1.NewAPIError(v1.ErrInternal, nil)
		}
		out = append(out, item)
	}
	return out, rows.Err()
}

// GetDashboard returns a single monitoring dashboard by ID.
func (s *Service) GetDashboard(ctx context.Context, workspaceID, dashboardID string) (Dashboard, error) {
	if _, err := uuid.Parse(dashboardID); err != nil {
		return Dashboard{}, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "dashboard_id"})
	}
	row := s.pool.QueryRow(ctx, `
		SELECT id::text, workspace_id::text, name, description, time_range, refresh_seconds,
		       is_default, filters, panels, created_at, updated_at
		FROM monitoring_dashboards
		WHERE workspace_id = $1 AND id = $2`, workspaceID, dashboardID)
	item, err := scanDashboard(row)
	if errors.Is(err, pgx.ErrNoRows) {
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
	var actorUUID any
	if _, parseErr := uuid.Parse(actorID); parseErr == nil {
		actorUUID = actorID
	}

	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return Dashboard{}, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	if norm.IsDefault {
		if _, err := tx.Exec(ctx, `UPDATE monitoring_dashboards SET is_default = false WHERE workspace_id = $1 AND is_default = true`, workspaceID); err != nil {
			return Dashboard{}, v1.NewAPIError(v1.ErrInternal, nil)
		}
	}

	row := tx.QueryRow(ctx, `
		INSERT INTO monitoring_dashboards
			(workspace_id, name, description, time_range, refresh_seconds, is_default, filters, panels, created_by, updated_by)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $9)
		RETURNING id::text, workspace_id::text, name, description, time_range, refresh_seconds,
		          is_default, filters, panels, created_at, updated_at`,
		workspaceID, norm.Name, norm.Description, norm.TimeRange, norm.RefreshSeconds, norm.IsDefault, filtersJSON, panelsJSON, actorUUID)
	created, err := scanDashboard(row)
	if err != nil {
		return Dashboard{}, v1.NewAPIError(v1.ErrInternal, nil)
	}
	if err := audit.Write(ctx, tx, audit.Entry{
		WorkspaceID: workspaceID, ActorKind: actorKind, ActorID: actorID,
		Action: "monitoring.dashboard.create", TargetKind: "monitoring_dashboard", TargetID: created.ID,
		RequestID: meta.RequestID, TraceID: meta.TraceID,
		Details: map[string]any{"name": created.Name, "panels": len(created.Panels)},
	}); err != nil {
		return Dashboard{}, v1.NewAPIError(v1.ErrInternal, nil)
	}
	if err := tx.Commit(ctx); err != nil {
		return Dashboard{}, v1.NewAPIError(v1.ErrInternal, nil)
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
	var actorUUID any
	if _, parseErr := uuid.Parse(actorID); parseErr == nil {
		actorUUID = actorID
	}

	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return Dashboard{}, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	if norm.IsDefault {
		if _, err := tx.Exec(ctx, `UPDATE monitoring_dashboards SET is_default = false WHERE workspace_id = $1 AND id <> $2 AND is_default = true`, workspaceID, dashboardID); err != nil {
			return Dashboard{}, v1.NewAPIError(v1.ErrInternal, nil)
		}
	}

	row := tx.QueryRow(ctx, `
		UPDATE monitoring_dashboards
		SET name = $3, description = $4, time_range = $5, refresh_seconds = $6,
		    is_default = $7, filters = $8, panels = $9, updated_by = $10, updated_at = now()
		WHERE workspace_id = $1 AND id = $2
		RETURNING id::text, workspace_id::text, name, description, time_range, refresh_seconds,
		          is_default, filters, panels, created_at, updated_at`,
		workspaceID, dashboardID, norm.Name, norm.Description, norm.TimeRange, norm.RefreshSeconds, norm.IsDefault, filtersJSON, panelsJSON, actorUUID)
	updated, err := scanDashboard(row)
	if errors.Is(err, pgx.ErrNoRows) {
		return Dashboard{}, v1.NewAPIError(v1.ErrNotFound, nil)
	}
	if err != nil {
		return Dashboard{}, v1.NewAPIError(v1.ErrInternal, nil)
	}
	if err := audit.Write(ctx, tx, audit.Entry{
		WorkspaceID: workspaceID, ActorKind: actorKind, ActorID: actorID,
		Action: "monitoring.dashboard.update", TargetKind: "monitoring_dashboard", TargetID: updated.ID,
		RequestID: meta.RequestID, TraceID: meta.TraceID,
		Details: map[string]any{"name": updated.Name, "panels": len(updated.Panels)},
	}); err != nil {
		return Dashboard{}, v1.NewAPIError(v1.ErrInternal, nil)
	}
	if err := tx.Commit(ctx); err != nil {
		return Dashboard{}, v1.NewAPIError(v1.ErrInternal, nil)
	}
	return updated, nil
}

// DeleteDashboard removes a monitoring dashboard.
func (s *Service) DeleteDashboard(ctx context.Context, workspaceID, dashboardID, actorKind, actorID string, meta RequestMeta) error {
	if _, err := uuid.Parse(dashboardID); err != nil {
		return v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "dashboard_id"})
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	defer func() { _ = tx.Rollback(ctx) }()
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
	if err := tx.Commit(ctx); err != nil {
		return v1.NewAPIError(v1.ErrInternal, nil)
	}
	return nil
}

func normalizeDashboardInput(in DashboardInput) (DashboardInput, error) {
	name := strings.TrimSpace(in.Name)
	if name == "" || utf8.RuneCountInString(name) > 120 {
		return DashboardInput{}, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "name"})
	}
	desc := truncateRunes(strings.TrimSpace(in.Description), 500)
	timeRange := normalizeDashboardRange(in.TimeRange, false)
	refresh := in.RefreshSeconds
	if refresh < 0 || refresh > 3600 {
		return DashboardInput{}, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "refresh_seconds"})
	}
	panels, err := normalizeDashboardPanels(in.Panels)
	if err != nil {
		return DashboardInput{}, err
	}
	return DashboardInput{
		Name:           name,
		Description:    desc,
		TimeRange:      timeRange,
		RefreshSeconds: refresh,
		IsDefault:      in.IsDefault,
		Filters:        normalizeDashboardFilters(in.Filters),
		Panels:         panels,
	}, nil
}

func normalizeDashboardFilters(in DashboardFilters) DashboardFilters {
	return DashboardFilters{
		ClusterIDs:     mergeUniqueStrings("", in.ClusterIDs, 100),
		EnvironmentIDs: mergeUniqueStrings("", in.EnvironmentIDs, 100),
		MachineIDs:     mergeUniqueStrings("", in.MachineIDs, 100),
		AppIDs:         mergeUniqueStrings("", in.AppIDs, 100),
		Labels:         normalizePanelLabels(in.Labels),
	}
}

func normalizePanelLabels(raw map[string][]string) map[string][]string {
	if len(raw) == 0 {
		return nil
	}
	keys := make([]string, 0, len(raw))
	for k := range raw {
		trimmed := strings.TrimSpace(k)
		if trimmed != "" {
			keys = append(keys, trimmed)
		}
	}
	if len(keys) == 0 {
		return nil
	}
	sort.Strings(keys)
	out := make(map[string][]string, len(keys))
	for _, key := range keys {
		if utf8.RuneCountInString(key) > 128 {
			continue
		}
		cleaned := mergeUniqueStrings("", raw[key], 50)
		if len(cleaned) > 0 {
			out[key] = cleaned
			if len(out) >= 20 {
				break
			}
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

func normalizeDashboardPanels(panels []DashboardPanel) ([]DashboardPanel, error) {
	if len(panels) > maxDashboardPanels {
		return nil, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "panels", "reason": "too_many_panels"})
	}
	out := make([]DashboardPanel, 0, len(panels))
	seen := make(map[string]bool, len(panels))
	for i, p := range panels {
		id := strings.TrimSpace(p.ID)
		if id == "" || seen[id] {
			id = fmt.Sprintf("panel_%d_%s", i+1, uuid.NewString()[:8])
		}
		seen[id] = true

		title := strings.TrimSpace(p.Title)
		if title == "" {
			title = strings.TrimSpace(p.Metric)
		}
		if title == "" || utf8.RuneCountInString(title) > 120 {
			return nil, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": fmt.Sprintf("panels[%d].title", i)})
		}

		metric := strings.TrimSpace(p.Metric)
		if metric == "" || utf8.RuneCountInString(metric) > 160 {
			return nil, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": fmt.Sprintf("panels[%d].metric", i)})
		}

		viz := normalizePanelViz(p.Viz)
		agg := normalizeAggregation(p.Agg)
		targetKind := normalizePanelTargetKind(p.TargetKind)
		rng := normalizeDashboardRange(p.Range, true)
		unit := normalizePanelUnit(p.Unit)
		color := normalizePanelColor(p.ColorScheme)

		colSpan := p.ColSpan
		if colSpan < 2 {
			colSpan = 6
		} else if colSpan > 12 {
			colSpan = 12
		}
		rowSpan := p.RowSpan
		if rowSpan < 1 {
			rowSpan = 2
		} else if rowSpan > 4 {
			rowSpan = 4
		}

		seriesLimit := p.SeriesLimit
		if seriesLimit < 0 {
			seriesLimit = 0
		} else if seriesLimit > 50 {
			seriesLimit = 50
		}
		refreshSecs := p.RefreshSeconds
		if refreshSecs < 0 {
			refreshSecs = 0
		} else if refreshSecs > 3600 {
			refreshSecs = 3600
		}

		targetIDs := mergeUniqueStrings(p.TargetID, p.TargetIDs, 100)
		targetID := ""
		if len(targetIDs) == 1 {
			targetID = targetIDs[0]
		}
		var normalizedTargetIDs []string
		if len(targetIDs) > 0 {
			normalizedTargetIDs = targetIDs
		}

		out = append(out, DashboardPanel{
			ID:             id,
			PresetID:       strings.TrimSpace(p.PresetID),
			Title:          title,
			Viz:            viz,
			Metric:         metric,
			TargetKind:     targetKind,
			TargetID:       targetID,
			TargetIDs:      normalizedTargetIDs,
			Labels:         normalizePanelLabels(p.Labels),
			Plugin:         strings.TrimSpace(p.Plugin),
			Agg:            agg,
			Range:          rng,
			Unit:           unit,
			Decimals:       p.Decimals,
			Min:            p.Min,
			Max:            p.Max,
			WarnThreshold:  p.WarnThreshold,
			CritThreshold:  p.CritThreshold,
			Legend:         p.Legend,
			SeriesLimit:    seriesLimit,
			RefreshSeconds: refreshSecs,
			ColorScheme:    color,
			ColSpan:        colSpan,
			RowSpan:        rowSpan,
		})
	}
	return out, nil
}

func normalizePanelViz(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "line", "area", "bar", "stat", "gauge", "table":
		return strings.ToLower(strings.TrimSpace(raw))
	default:
		return "line"
	}
}

func normalizePanelTargetKind(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "machine", "cluster", "environment", "app", "system", "container", "custom":
		return strings.ToLower(strings.TrimSpace(raw))
	default:
		return "all"
	}
}

func normalizeDashboardRange(raw string, allowInherit bool) string {
	switch strings.TrimSpace(raw) {
	case "15m", "1h", "6h", "24h", "7d":
		return strings.TrimSpace(raw)
	case "inherit":
		if allowInherit {
			return "inherit"
		}
		return "1h"
	default:
		if allowInherit {
			return "inherit"
		}
		return "1h"
	}
}

func normalizePanelUnit(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "auto", "percent", "bytes", "millicores", "seconds", "ms", "rps", "number":
		return strings.ToLower(strings.TrimSpace(raw))
	default:
		return "auto"
	}
}

func normalizePanelColor(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "default", "emerald", "sky", "amber", "terra", "plum":
		return strings.ToLower(strings.TrimSpace(raw))
	default:
		return "default"
	}
}

func scanDashboard(row configScanner) (Dashboard, error) {
	var item Dashboard
	var rawFilters []byte
	var rawPanels []byte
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
