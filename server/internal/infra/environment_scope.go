package infra

import (
	"context"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/server/internal/audit"
	"github.com/podgents/podgents/server/internal/sqlkit"
)

// ScopeSnapshot is a scope snapshot adopted by a save or deployment.
type ScopeSnapshot struct {
	Mode       string    `json:"mode"`
	ClusterIDs []string  `json:"cluster_ids"`
	SavedAt    time.Time `json:"saved_at"`
	SavedBy    string    `json:"saved_by,omitempty"`
	Version    int       `json:"version"`
	ReleaseID  string    `json:"release_id,omitempty"`
}

// AppScope is an app's deployment scope in an environment.
type AppScope struct {
	ID            string         `json:"id"`
	AppID         string         `json:"app_id"`
	EnvironmentID string         `json:"environment_id"`
	Mode          string         `json:"mode"`
	ClusterIDs    []string       `json:"cluster_ids"`
	Pending       *ScopeSnapshot `json:"pending,omitempty"`
	Effective     *ScopeSnapshot `json:"effective,omitempty"`
	Version       int            `json:"version"`
	UpdatedAt     time.Time      `json:"updated_at"`
}

// ScopeDeltas is the target cluster delta on deploy/rollback.
type ScopeDeltas struct {
	Add    []string `json:"add"`
	Exit   []string `json:"exit"`
	Detail string   `json:"detail,omitempty"`
}

// ScopeView is a scope read result: saved intent, pending, effective, and target deltas.
type ScopeView struct {
	AppScope
	Deltas ScopeDeltas `json:"deltas"`
}

// ScopeInput is a save-scope request. mode=all resolves to the environment's current clusters at save time.
type ScopeInput struct {
	Mode       string   `json:"mode"`
	ClusterIDs []string `json:"cluster_ids"`
}

func scanScopeView(sc sqlkit.Scanner) (ScopeView, error) {
	var scope AppScope
	var clusterIDs []string
	var pending, effective []byte
	var updatedAt time.Time
	if err := sc.Scan(&scope.ID, &scope.AppID, &scope.EnvironmentID, &scope.Mode,
		&clusterIDs, &pending, &effective, &scope.Version, &updatedAt); err != nil {
		return ScopeView{}, err
	}
	scope.ClusterIDs = append([]string{}, clusterIDs...)
	scope.Pending = decodeSnapshot(pending)
	scope.Effective = decodeSnapshot(effective)
	scope.UpdatedAt = updatedAt.UTC()
	return ScopeView{AppScope: scope, Deltas: scopeDeltas(scope)}, nil
}

func (s *Service) GetScope(ctx context.Context, workspaceID, appID, environmentID string) (ScopeView, error) {
	if !isUUID(appID) {
		return ScopeView{}, errInvalid("app_id", "")
	}
	if !isUUID(environmentID) {
		return ScopeView{}, errInvalid("environment_id", "")
	}
	if err := s.requireApp(ctx, workspaceID, appID); err != nil {
		return ScopeView{}, err
	}
	return s.getScopeFrom(ctx, s.pool, workspaceID, appID, environmentID)
}

// GetScopeTx reads the app environment scope inside the caller's transaction.
func (s *Service) GetScopeTx(ctx context.Context, tx pgx.Tx, workspaceID, appID, environmentID string) (ScopeView, error) {
	if !isUUID(appID) {
		return ScopeView{}, errInvalid("app_id", "")
	}
	if !isUUID(environmentID) {
		return ScopeView{}, errInvalid("environment_id", "")
	}
	if err := s.requireAppTx(ctx, tx, workspaceID, appID); err != nil {
		return ScopeView{}, err
	}
	return s.getScopeFrom(ctx, tx, workspaceID, appID, environmentID)
}

func (s *Service) requireAppTx(ctx context.Context, tx pgx.Tx, workspaceID, appID string) error {
	if s.apps == nil {
		return nil
	}
	exists, err := sqlkit.QueryScalar[bool](ctx, tx, `
		SELECT EXISTS (SELECT 1 FROM apps WHERE workspace_id = $1 AND id = $2 AND deleted_at IS NULL)`,
		workspaceID, appID)
	if err != nil {
		return errUnavailable("")
	}
	if !exists {
		return errNotFound()
	}
	return nil
}

func (s *Service) getScopeFrom(ctx context.Context, q querier, workspaceID, appID, environmentID string) (ScopeView, error) {
	view, err := sqlkit.QueryOne(ctx, q, `
		SELECT id, app_id, environment_id, mode, cluster_ids, pending, effective, version, updated_at
		FROM app_environment_scopes
		WHERE workspace_id = $1 AND app_id = $2 AND environment_id = $3`,
		scanScopeView, workspaceID, appID, environmentID)
	if err != nil {
		if sqlkit.IsNotFound(err) {
			environment, envErr := s.getEnvironmentFrom(ctx, q, workspaceID, environmentID)
			if envErr != nil {
				return ScopeView{}, envErr
			}
			return ScopeView{
				AppScope: AppScope{
					AppID: appID, EnvironmentID: environmentID, Mode: "all",
					ClusterIDs: environment.ClusterIDs, UpdatedAt: environment.UpdatedAt,
				},
				Deltas: ScopeDeltas{Add: []string{}, Exit: []string{}, Detail: "尚未保存范围；部署时按环境当前集群作为初始范围"},
			}, nil
		}
		return ScopeView{}, errUnavailable("")
	}
	return view, nil
}

// SaveScope saves an app environment scope into pending without altering the effective scope.
func (s *Service) SaveScope(ctx context.Context, workspaceID, appID, environmentID, actorID string, in ScopeInput, meta RequestMeta) (ScopeView, error) {
	if !isUUID(appID) {
		return ScopeView{}, errInvalid("app_id", "")
	}
	if !isUUID(environmentID) {
		return ScopeView{}, errInvalid("environment_id", "")
	}
	if err := s.requireApp(ctx, workspaceID, appID); err != nil {
		return ScopeView{}, err
	}
	if err := sqlkit.WithTx(ctx, s.pool, func(tx pgx.Tx) error {
		_, err := s.saveScope(ctx, tx, workspaceID, appID, environmentID, actorID, in, meta)
		return err
	}); err != nil {
		return ScopeView{}, mapTxError(err)
	}
	return s.GetScope(ctx, workspaceID, appID, environmentID)
}

// SaveScopeTx writes the pending scope inside the caller's transaction and returns the saved snapshot.
func (s *Service) SaveScopeTx(ctx context.Context, tx pgx.Tx, workspaceID, appID, environmentID, actorID string,
	in ScopeInput, meta RequestMeta) (ScopeView, error) {
	if !isUUID(appID) {
		return ScopeView{}, errInvalid("app_id", "")
	}
	if !isUUID(environmentID) {
		return ScopeView{}, errInvalid("environment_id", "")
	}
	if err := s.requireAppTx(ctx, tx, workspaceID, appID); err != nil {
		return ScopeView{}, err
	}
	return s.saveScope(ctx, tx, workspaceID, appID, environmentID, actorID, in, meta)
}

func (s *Service) saveScope(ctx context.Context, tx pgx.Tx, workspaceID, appID, environmentID, actorID string,
	in ScopeInput, meta RequestMeta) (ScopeView, error) {
	mode := strings.TrimSpace(in.Mode)
	if mode == "" {
		mode = "selected"
	}
	if mode != "all" && mode != "selected" {
		return ScopeView{}, errInvalid("mode", "must_be_all_or_selected")
	}
	environment, err := s.getEnvironmentFrom(ctx, tx, workspaceID, environmentID)
	if err != nil {
		return ScopeView{}, err
	}
	available := make(map[string]bool, len(environment.ClusterIDs))
	for _, clusterID := range environment.ClusterIDs {
		available[clusterID] = true
	}
	resolved := make([]string, 0)
	if mode == "all" {
		resolved = append(resolved, environment.ClusterIDs...)
	} else {
		if len(in.ClusterIDs) == 0 {
			return ScopeView{}, errInvalid("cluster_ids", "required_for_selected_mode")
		}
		seen := map[string]bool{}
		for index, clusterID := range in.ClusterIDs {
			if !isUUID(clusterID) {
				return ScopeView{}, errInvalid("cluster_ids["+itoa(index)+"]", "invalid_uuid")
			}
			if seen[clusterID] {
				return ScopeView{}, errInvalid("cluster_ids", "duplicate_cluster")
			}
			seen[clusterID] = true
			if !available[clusterID] {
				return ScopeView{}, v1.NewAPIError(v1.ErrPrecondition, map[string]any{
					"reason": "cluster_not_in_environment", "cluster_id": clusterID,
					"detail": "应用范围只能选择环境当前已映射的集群",
				})
			}
			resolved = append(resolved, clusterID)
		}
	}

	if _, err := tx.Exec(ctx, `
		SELECT pg_advisory_xact_lock(hashtextextended($1 || ':' || $2, 0))`,
		appID, environmentID); err != nil {
		return ScopeView{}, errUnavailable("")
	}
	now := s.now()
	var scopeID string
	var version int
	var effective []byte
	err = tx.QueryRow(ctx, `
		SELECT id, version, effective FROM app_environment_scopes
		WHERE workspace_id = $1 AND app_id = $2 AND environment_id = $3 FOR UPDATE`,
		workspaceID, appID, environmentID).Scan(&scopeID, &version, &effective)
	nextVersion := version + 1
	snapshot := ScopeSnapshot{Mode: mode, ClusterIDs: resolved, SavedAt: now, SavedBy: actorID, Version: nextVersion}
	pendingPayload := marshaled(snapshot)
	if err != nil {
		if !sqlkit.IsNotFound(err) {
			return ScopeView{}, errUnavailable("")
		}
		if _, err := tx.Exec(ctx, `
			INSERT INTO app_environment_scopes (
				workspace_id, app_id, environment_id, mode, cluster_ids, pending, updated_by, updated_at
			) VALUES ($1,$2,$3,$4,$5,$6,$7,$8)`,
			workspaceID, appID, environmentID, mode, resolved, pendingPayload, actorID, now); err != nil {
			return ScopeView{}, errUnavailable("")
		}
	} else {
		if _, err := tx.Exec(ctx, `
			UPDATE app_environment_scopes
			SET mode = $4, cluster_ids = $5, pending = $6, updated_by = $7, updated_at = $8,
			    version = version + 1
			WHERE workspace_id = $1 AND app_id = $2 AND environment_id = $3`,
			workspaceID, appID, environmentID, mode, resolved, pendingPayload, actorID, now); err != nil {
			return ScopeView{}, errUnavailable("")
		}
	}
	if err := audit.Write(ctx, tx, audit.Entry{
		WorkspaceID: workspaceID, ActorKind: "user", ActorID: actorID,
		Action: "infra.app_environment_scope.save", TargetKind: "app_environment_scope",
		TargetID: appID + ":" + environmentID, RequestID: meta.RequestID, TraceID: meta.TraceID,
		Details: map[string]any{"mode": mode, "cluster_ids": resolved, "detail": "保存只产生待生效范围，不改变已运行实例"},
	}); err != nil {
		return ScopeView{}, errUnavailable("")
	}
	return ScopeView{
		AppScope: AppScope{
			ID: scopeID, AppID: appID, EnvironmentID: environmentID, Mode: mode,
			ClusterIDs: resolved, Pending: &snapshot, Version: nextVersion, UpdatedAt: now,
		},
	}, nil
}

// ApplyScope promotes a pending scope snapshot to effective after a deploy/rollback adopts it.
func (s *Service) ApplyScope(ctx context.Context, workspaceID, appID, environmentID, releaseID string) (ScopeView, error) {
	now := s.now()
	if err := sqlkit.WithTx(ctx, s.pool, func(tx pgx.Tx) error {
		var pending []byte
		var version int
		err := tx.QueryRow(ctx, `
			SELECT pending, version FROM app_environment_scopes
			WHERE workspace_id = $1 AND app_id = $2 AND environment_id = $3 FOR UPDATE`,
			workspaceID, appID, environmentID).Scan(&pending, &version)
		if err != nil {
			if sqlkit.IsNotFound(err) {
				return errNotFound()
			}
			return errUnavailable("")
		}
		if len(pending) == 0 || string(pending) == "null" {
			return nil
		}
		snapshot := decodeSnapshot(pending)
		if snapshot == nil {
			return errConflict("scope_snapshot_corrupted", nil)
		}
		snapshot.SavedAt = now
		snapshot.ReleaseID = releaseID
		snapshot.Version = version
		payload := marshaled(snapshot)
		if _, err := tx.Exec(ctx, `
			UPDATE app_environment_scopes
			SET effective = $4, pending = NULL, effective_at = $5, effective_release_id = NULLIF($6,'')::uuid,
			    updated_at = $5, version = version + 1
			WHERE workspace_id = $1 AND app_id = $2 AND environment_id = $3`,
			workspaceID, appID, environmentID, payload, now, releaseID); err != nil {
			return errUnavailable("")
		}
		return nil
	}); err != nil {
		return ScopeView{}, mapTxError(err)
	}
	return s.GetScope(ctx, workspaceID, appID, environmentID)
}

func decodeSnapshot(payload []byte) *ScopeSnapshot {
	if len(payload) == 0 || string(payload) == "null" {
		return nil
	}
	value, ok := unmarshalAny(payload).(map[string]any)
	if !ok {
		return nil
	}
	snapshot := &ScopeSnapshot{}
	snapshot.Mode, _ = value["mode"].(string)
	if raw, ok := value["cluster_ids"].([]any); ok {
		for _, item := range raw {
			if clusterID, ok := item.(string); ok {
				snapshot.ClusterIDs = append(snapshot.ClusterIDs, clusterID)
			}
		}
	}
	if snapshot.ClusterIDs == nil {
		snapshot.ClusterIDs = []string{}
	}
	if raw, ok := value["saved_at"].(string); ok {
		if parsed, err := time.Parse(time.RFC3339Nano, raw); err == nil {
			snapshot.SavedAt = parsed.UTC()
		}
	}
	snapshot.SavedBy, _ = value["saved_by"].(string)
	if raw, ok := value["version"].(float64); ok {
		snapshot.Version = int(raw)
	}
	snapshot.ReleaseID, _ = value["release_id"].(string)
	return snapshot
}

func scopeDeltas(scope AppScope) ScopeDeltas {
	effective := []string{}
	if scope.Effective != nil {
		effective = scope.Effective.ClusterIDs
	}
	target := scope.ClusterIDs
	if scope.Pending != nil {
		target = scope.Pending.ClusterIDs
	}
	effectiveSet := make(map[string]bool, len(effective))
	for _, clusterID := range effective {
		effectiveSet[clusterID] = true
	}
	targetSet := make(map[string]bool, len(target))
	for _, clusterID := range target {
		targetSet[clusterID] = true
	}
	deltas := ScopeDeltas{Add: []string{}, Exit: []string{}}
	for _, clusterID := range target {
		if !effectiveSet[clusterID] {
			deltas.Add = append(deltas.Add, clusterID)
		}
	}
	for _, clusterID := range effective {
		if !targetSet[clusterID] {
			deltas.Exit = append(deltas.Exit, clusterID)
		}
	}
	if len(deltas.Add) == 0 && len(deltas.Exit) == 0 {
		deltas.Detail = "目标未变化"
	} else {
		deltas.Detail = "部署时只新增/收口对应集群上的本应用环境负载与入口后端"
	}
	return deltas
}
