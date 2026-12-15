package infra

import (
	"context"
	"errors"
	"regexp"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/server/internal/audit"
)

// Environment is a workspace-level set of deployment resources shared by multiple projects and apps.
// Environments on the same cluster use separate namespaces and ingresses; namespaces are not a hard security boundary against cluster admins.
type Environment struct {
	ID            string               `json:"id"`
	Name          string               `json:"name"`
	Description   string               `json:"description"`
	Clusters      []EnvironmentCluster `json:"clusters"`
	ClusterIDs    []string             `json:"cluster_ids"`
	Namespace     string               `json:"namespace"`
	AppScopeCount int                  `json:"app_scope_count"`
	Version       int                  `json:"version"`
	CreatedAt     time.Time            `json:"created_at"`
	UpdatedAt     time.Time            `json:"updated_at"`
}

// EnvironmentCluster is an environment's isolation scope on one cluster.
type EnvironmentCluster struct {
	ClusterID    string    `json:"cluster_id"`
	ClusterName  string    `json:"cluster_name"`
	ClusterState string    `json:"cluster_state"`
	Namespace    string    `json:"namespace"`
	State        string    `json:"state"`
	CreatedAt    time.Time `json:"created_at"`
}

// EnvironmentClusterInput is a write item mapping an environment to a cluster.
type EnvironmentClusterInput struct {
	ClusterID string `json:"cluster_id"`
	Namespace string `json:"namespace"`
}

// EnvironmentInput is a create/update environment request.
type EnvironmentInput struct {
	Name        string                    `json:"name"`
	Description string                    `json:"description"`
	Clusters    []EnvironmentClusterInput `json:"clusters"`
}

var namespacePattern = regexp.MustCompile(`^[a-z0-9]([-a-z0-9]*[a-z0-9])?$`)

func validateNamespace(value string) error {
	if len(value) == 0 || len(value) > 63 {
		return errInvalid("namespace", "invalid_length")
	}
	if !namespacePattern.MatchString(value) {
		return errInvalid("namespace", "must_be_dns1123_label")
	}
	return nil
}

// ListEnvironments returns environments and cluster mappings in a workspace. Readable by any member.
func (s *Service) ListEnvironments(ctx context.Context, workspaceID string) ([]Environment, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT id, name, description, version, created_at, updated_at
		FROM environments WHERE workspace_id = $1 ORDER BY created_at`, workspaceID)
	if err != nil {
		return nil, errUnavailable("")
	}
	defer rows.Close()
	out := make([]Environment, 0)
	for rows.Next() {
		var item Environment
		if err := rows.Scan(&item.ID, &item.Name, &item.Description, &item.Version, &item.CreatedAt, &item.UpdatedAt); err != nil {
			return nil, errUnavailable("")
		}
		item.CreatedAt = item.CreatedAt.UTC()
		item.UpdatedAt = item.UpdatedAt.UTC()
		out = append(out, item)
	}
	if err := rows.Err(); err != nil {
		return nil, errUnavailable("")
	}
	rows.Close()
	for index := range out {
		clusters, err := s.environmentClustersFrom(ctx, s.pool, workspaceID, out[index].ID)
		if err != nil {
			return nil, err
		}
		out[index].Clusters = clusters
		out[index].ClusterIDs = clusterIDsOf(clusters)
		if len(clusters) > 0 {
			out[index].Namespace = clusters[0].Namespace
		}
		_ = s.pool.QueryRow(ctx, `
			SELECT count(*) FROM app_environment_scopes WHERE workspace_id = $1 AND environment_id = $2`,
			workspaceID, out[index].ID).Scan(&out[index].AppScopeCount)
	}
	return out, nil
}

// GetEnvironment returns a single environment.
func (s *Service) GetEnvironment(ctx context.Context, workspaceID, environmentID string) (Environment, error) {
	return s.getEnvironmentFrom(ctx, s.pool, workspaceID, environmentID)
}

func (s *Service) getEnvironmentFrom(ctx context.Context, q querier, workspaceID, environmentID string) (Environment, error) {
	if !isUUID(environmentID) {
		return Environment{}, errInvalid("environment_id", "")
	}
	var item Environment
	err := q.QueryRow(ctx, `
		SELECT id, name, description, version, created_at, updated_at
		FROM environments WHERE workspace_id = $1 AND id = $2`, workspaceID, environmentID,
	).Scan(&item.ID, &item.Name, &item.Description, &item.Version, &item.CreatedAt, &item.UpdatedAt)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return Environment{}, errNotFound()
		}
		return Environment{}, errUnavailable("")
	}
	item.CreatedAt = item.CreatedAt.UTC()
	item.UpdatedAt = item.UpdatedAt.UTC()
	clusters, err := s.environmentClustersFrom(ctx, q, workspaceID, item.ID)
	if err != nil {
		return Environment{}, err
	}
	item.Clusters = clusters
	item.ClusterIDs = clusterIDsOf(clusters)
	if len(clusters) > 0 {
		item.Namespace = clusters[0].Namespace
	}
	_ = q.QueryRow(ctx, `
		SELECT count(*) FROM app_environment_scopes WHERE workspace_id = $1 AND environment_id = $2`,
		workspaceID, item.ID).Scan(&item.AppScopeCount)
	return item, nil
}

func (s *Service) environmentClustersFrom(ctx context.Context, q querier, workspaceID, environmentID string) ([]EnvironmentCluster, error) {
	rows, err := q.Query(ctx, `
		SELECT ec.cluster_id, c.name, c.state, ec.namespace, ec.state, ec.created_at
		FROM environment_clusters ec JOIN clusters c ON c.id = ec.cluster_id
		WHERE ec.workspace_id = $1 AND ec.environment_id = $2
		ORDER BY ec.created_at`, workspaceID, environmentID)
	if err != nil {
		return nil, errUnavailable("")
	}
	defer rows.Close()
	out := make([]EnvironmentCluster, 0)
	for rows.Next() {
		var item EnvironmentCluster
		if err := rows.Scan(&item.ClusterID, &item.ClusterName, &item.ClusterState, &item.Namespace, &item.State, &item.CreatedAt); err != nil {
			return nil, errUnavailable("")
		}
		item.CreatedAt = item.CreatedAt.UTC()
		out = append(out, item)
	}
	if err := rows.Err(); err != nil {
		return nil, errUnavailable("")
	}
	return out, nil
}

func clusterIDsOf(clusters []EnvironmentCluster) []string {
	out := make([]string, 0, len(clusters))
	for _, item := range clusters {
		out = append(out, item.ClusterID)
	}
	return out
}

// CreateEnvironment creates an environment and its cluster mappings. Clusters must belong to the workspace and be deployable.
func (s *Service) CreateEnvironment(ctx context.Context, workspaceID, actorID string, in EnvironmentInput, meta RequestMeta) (Environment, error) {
	name := strings.TrimSpace(in.Name)
	if name == "" {
		return Environment{}, errInvalid("name", "required")
	}
	if len([]rune(name)) > 120 {
		return Environment{}, errInvalid("name", "too_long")
	}
	environmentID := s.newID()
	now := s.now()
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return Environment{}, errUnavailable("")
	}
	defer func() { _ = tx.Rollback(ctx) }()

	if _, err := tx.Exec(ctx, `
		INSERT INTO environments (id, workspace_id, name, description, created_by, updated_at)
		VALUES ($1,$2,$3,$4,$5,$6)`,
		environmentID, workspaceID, name, strings.TrimSpace(in.Description), actorID, now); err != nil {
		if isUniqueViolation(err) {
			return Environment{}, errConflict("environment_name_taken", map[string]any{"name": name})
		}
		return Environment{}, errUnavailable("")
	}
	seen := map[string]bool{}
	for index, entry := range in.Clusters {
		if !isUUID(entry.ClusterID) {
			return Environment{}, errInvalid("clusters["+itoa(index)+"].cluster_id", "invalid_uuid")
		}
		if seen[entry.ClusterID] {
			return Environment{}, errInvalid("clusters", "duplicate_cluster")
		}
		seen[entry.ClusterID] = true
		if err := s.validateClusterForEnvironment(ctx, tx, workspaceID, entry.ClusterID); err != nil {
			return Environment{}, err
		}
		namespace := strings.TrimSpace(entry.Namespace)
		if namespace == "" {
			namespace = namespaceFor(environmentID, name)
		}
		if err := validateNamespace(namespace); err != nil {
			return Environment{}, err
		}
		if _, err := tx.Exec(ctx, `
			INSERT INTO environment_clusters (workspace_id, environment_id, cluster_id, namespace, updated_at)
			VALUES ($1,$2,$3,$4,$5)`, workspaceID, environmentID, entry.ClusterID, namespace, now); err != nil {
			if isUniqueViolation(err) {
				return Environment{}, errConflict("environment_cluster_exists", map[string]any{"cluster_id": entry.ClusterID})
			}
			return Environment{}, errUnavailable("")
		}
	}
	if err := audit.Write(ctx, tx, audit.Entry{
		WorkspaceID: workspaceID, ActorKind: "user", ActorID: actorID,
		Action: "infra.environment.create", TargetKind: "environment", TargetID: environmentID,
		RequestID: meta.RequestID, TraceID: meta.TraceID,
		Details: map[string]any{"name": name, "clusters": in.Clusters},
	}); err != nil {
		return Environment{}, errUnavailable("")
	}
	if err := tx.Commit(ctx); err != nil {
		return Environment{}, errUnavailable("")
	}
	if s.alertProvisioner != nil {
		_ = s.alertProvisioner(ctx, workspaceID, "environment", environmentID, name, actorID)
	}
	return s.GetEnvironment(ctx, workspaceID, environmentID)
}

// validateClusterForEnvironment allows only deployable clusters; removing, destroying, or installing clusters cannot be an environment scope.
func (s *Service) validateClusterForEnvironment(ctx context.Context, db querier, workspaceID, clusterID string) error {
	var state string
	if err := db.QueryRow(ctx, `
		SELECT state FROM clusters WHERE workspace_id = $1 AND id = $2`, workspaceID, clusterID).Scan(&state); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return v1.NewAPIError(v1.ErrNotFound, map[string]any{"reason": "cluster_not_found", "cluster_id": clusterID})
		}
		return errUnavailable("")
	}
	switch v1.ClusterState(state) {
	case v1.ClusterReady, v1.ClusterDegraded:
		return nil
	}
	return v1.NewAPIError(v1.ErrPrecondition, map[string]any{
		"reason": "cluster_not_deployable", "cluster_id": clusterID, "state": state,
		"detail": "只有已纳管或已就绪的集群才能作为环境部署范围",
	})
}

// UpdateEnvironment changes name and description; cluster mappings are added/removed via separate endpoints to avoid implicit scope changes.
func (s *Service) UpdateEnvironment(ctx context.Context, workspaceID, environmentID, actorID string, in EnvironmentInput, meta RequestMeta) (Environment, error) {
	if !isUUID(environmentID) {
		return Environment{}, errInvalid("environment_id", "")
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return Environment{}, errUnavailable("")
	}
	defer func() { _ = tx.Rollback(ctx) }()
	name := strings.TrimSpace(in.Name)
	if name == "" {
		return Environment{}, errInvalid("name", "required")
	}
	if len([]rune(name)) > 120 {
		return Environment{}, errInvalid("name", "too_long")
	}
	tag, err := tx.Exec(ctx, `
		UPDATE environments SET name = $3, description = $4, updated_at = $5, version = version + 1
		WHERE workspace_id = $1 AND id = $2`,
		workspaceID, environmentID, name, strings.TrimSpace(in.Description), s.now())
	if err != nil {
		if isUniqueViolation(err) {
			return Environment{}, errConflict("environment_name_taken", map[string]any{"name": name})
		}
		return Environment{}, errUnavailable("")
	}
	if tag.RowsAffected() == 0 {
		return Environment{}, errNotFound()
	}
	if err := audit.Write(ctx, tx, audit.Entry{
		WorkspaceID: workspaceID, ActorKind: "user", ActorID: actorID,
		Action: "infra.environment.update", TargetKind: "environment", TargetID: environmentID,
		RequestID: meta.RequestID, TraceID: meta.TraceID, Details: map[string]any{"name": name},
	}); err != nil {
		return Environment{}, errUnavailable("")
	}
	if err := tx.Commit(ctx); err != nil {
		return Environment{}, errUnavailable("")
	}
	return s.GetEnvironment(ctx, workspaceID, environmentID)
}

// AddEnvironmentCluster adds a cluster to the environment scope. New clusters do not expand saved app scopes.
func (s *Service) AddEnvironmentCluster(ctx context.Context, workspaceID, environmentID, actorID string, in EnvironmentClusterInput, meta RequestMeta) (Environment, error) {
	if !isUUID(environmentID) || !isUUID(in.ClusterID) {
		return Environment{}, errInvalid("cluster_id", "")
	}
	environment, err := s.GetEnvironment(ctx, workspaceID, environmentID)
	if err != nil {
		return Environment{}, err
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return Environment{}, errUnavailable("")
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if err := s.validateClusterForEnvironment(ctx, tx, workspaceID, in.ClusterID); err != nil {
		return Environment{}, err
	}
	namespace := strings.TrimSpace(in.Namespace)
	if namespace == "" {
		namespace = namespaceFor(environment.ID, environment.Name)
	}
	if err := validateNamespace(namespace); err != nil {
		return Environment{}, err
	}
	if _, err := tx.Exec(ctx, `
		INSERT INTO environment_clusters (workspace_id, environment_id, cluster_id, namespace, updated_at)
		VALUES ($1,$2,$3,$4,$5)`, workspaceID, environmentID, in.ClusterID, namespace, s.now()); err != nil {
		if isUniqueViolation(err) {
			return Environment{}, errConflict("environment_cluster_exists", map[string]any{"cluster_id": in.ClusterID})
		}
		return Environment{}, errUnavailable("")
	}
	if err := s.appendScopeNote(ctx, tx, workspaceID, environmentID, "cluster_added", in.ClusterID); err != nil {
		return Environment{}, err
	}
	if err := audit.Write(ctx, tx, audit.Entry{
		WorkspaceID: workspaceID, ActorKind: "user", ActorID: actorID,
		Action: "infra.environment.cluster.add", TargetKind: "environment", TargetID: environmentID,
		RequestID: meta.RequestID, TraceID: meta.TraceID,
		Details: map[string]any{"cluster_id": in.ClusterID, "namespace": namespace},
	}); err != nil {
		return Environment{}, errUnavailable("")
	}
	if err := tx.Commit(ctx); err != nil {
		return Environment{}, errUnavailable("")
	}
	return s.GetEnvironment(ctx, workspaceID, environmentID)
}

// appendScopeNote records that adding a cluster does not expand existing app scopes, for audit.
func (s *Service) appendScopeNote(ctx context.Context, tx pgx.Tx, workspaceID, environmentID, action, clusterID string) error {
	details := marshalMap(map[string]any{"environment_id": environmentID, "cluster_id": clusterID, "action": action})
	_, err := tx.Exec(ctx, `
		INSERT INTO audit_log (workspace_id, actor_kind, actor_id, action, target_kind, target_id, details)
		VALUES ($1, 'system', 'infra', 'infra.environment.scope_note', 'environment', $2, $3)`,
		workspaceID, environmentID, details)
	if err != nil {
		return errUnavailable("")
	}
	return nil
}

func marshalMap(value map[string]any) []byte { return marshaled(value) }

// RemoveEnvironmentCluster removes the mapping between an environment and a cluster.
// Rejected while still referenced by app scopes, deployment targets, or cluster-scoped ingresses.
func (s *Service) RemoveEnvironmentCluster(ctx context.Context, workspaceID, environmentID, clusterID, actorID string, meta RequestMeta) (Environment, error) {
	if !isUUID(environmentID) || !isUUID(clusterID) {
		return Environment{}, errInvalid("cluster_id", "")
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return Environment{}, errUnavailable("")
	}
	defer func() { _ = tx.Rollback(ctx) }()
	var lockedID string
	if err := tx.QueryRow(ctx, `
		SELECT id FROM environments WHERE workspace_id = $1 AND id = $2 FOR UPDATE`,
		workspaceID, environmentID).Scan(&lockedID); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return Environment{}, errNotFound()
		}
		return Environment{}, errUnavailable("")
	}
	report, err := s.checkEnvironmentClusterDependenciesWith(ctx, tx, workspaceID, environmentID, clusterID)
	if err != nil {
		return Environment{}, err
	}
	if report.Blocked {
		return Environment{}, v1.NewAPIError(v1.ErrConflict, map[string]any{
			"reason": "dependencies_present", "checks": report.Checks,
		})
	}
	tag, err := tx.Exec(ctx, `
		DELETE FROM environment_clusters
		WHERE workspace_id = $1 AND environment_id = $2 AND cluster_id = $3`,
		workspaceID, environmentID, clusterID)
	if err != nil {
		return Environment{}, errUnavailable("")
	}
	if tag.RowsAffected() == 0 {
		return Environment{}, errNotFound()
	}
	if err := audit.Write(ctx, tx, audit.Entry{
		WorkspaceID: workspaceID, ActorKind: "user", ActorID: actorID,
		Action: "infra.environment.cluster.remove", TargetKind: "environment", TargetID: environmentID,
		RequestID: meta.RequestID, TraceID: meta.TraceID,
		Details: map[string]any{"cluster_id": clusterID, "detail": "只移除平台映射；集群上的真实命名空间与无关负载不被删除"},
	}); err != nil {
		return Environment{}, errUnavailable("")
	}
	if err := tx.Commit(ctx); err != nil {
		return Environment{}, errUnavailable("")
	}
	return s.GetEnvironment(ctx, workspaceID, environmentID)
}

// DeleteEnvironment deletes an environment once all active dependencies are cleared inside one transaction.
func (s *Service) DeleteEnvironment(ctx context.Context, workspaceID, environmentID, actorID string, meta RequestMeta) error {
	if !isUUID(environmentID) {
		return errInvalid("environment_id", "")
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return errUnavailable("")
	}
	defer func() { _ = tx.Rollback(ctx) }()
	var lockedID string
	if err := tx.QueryRow(ctx, `
		SELECT id FROM environments WHERE workspace_id = $1 AND id = $2 FOR UPDATE`,
		workspaceID, environmentID).Scan(&lockedID); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return errNotFound()
		}
		return errUnavailable("")
	}
	report, err := s.checkEnvironmentDependenciesWith(ctx, tx, workspaceID, environmentID)
	if err != nil {
		return err
	}
	if report.Blocked {
		return v1.NewAPIError(v1.ErrConflict, map[string]any{
			"reason": "dependencies_present", "checks": report.Checks,
		})
	}
	// Clean up non-FK agent assignments and detach historical operations before removing the environment record.
	if _, err := tx.Exec(ctx, `
		DELETE FROM object_agent_assignments
		WHERE workspace_id = $1 AND object_kind = 'environment' AND object_id = $2`,
		workspaceID, environmentID); err != nil {
		return errUnavailable("")
	}
	if _, err := tx.Exec(ctx, `
		UPDATE infra_operations SET environment_id = NULL
		WHERE workspace_id = $1 AND environment_id = $2`,
		workspaceID, environmentID); err != nil {
		return errUnavailable("")
	}
	// Explicitly clear historical environment-scoped records (all active dependencies were verified absent above).
	cleanupQueries := []string{
		`DELETE FROM app_deploys WHERE workspace_id = $1 AND environment_id = $2`,
		`DELETE FROM app_env_changes WHERE workspace_id = $1 AND environment_id = $2`,
		`DELETE FROM app_env_configs WHERE workspace_id = $1 AND environment_id = $2`,
		`DELETE FROM app_env_replica_baselines WHERE workspace_id = $1 AND environment_id = $2`,
		`DELETE FROM deployment_targets WHERE workspace_id = $1 AND environment_id = $2`,
		`DELETE FROM release_targets WHERE workspace_id = $1 AND environment_id = $2`,
		`UPDATE releases SET retry_of_release_id = NULL, rollback_of_release_id = NULL WHERE workspace_id = $1 AND environment_id = $2`,
		`DELETE FROM releases WHERE workspace_id = $1 AND environment_id = $2`,
	}
	for _, query := range cleanupQueries {
		if _, err := tx.Exec(ctx, query, workspaceID, environmentID); err != nil {
			return errUnavailable("")
		}
	}
	tag, err := tx.Exec(ctx, `DELETE FROM environments WHERE workspace_id = $1 AND id = $2`, workspaceID, environmentID)
	if err != nil {
		return errUnavailable("")
	}
	if tag.RowsAffected() == 0 {
		return errNotFound()
	}
	if err := audit.Write(ctx, tx, audit.Entry{
		WorkspaceID: workspaceID, ActorKind: "user", ActorID: actorID,
		Action: "infra.environment.delete", TargetKind: "environment", TargetID: environmentID,
		RequestID: meta.RequestID, TraceID: meta.TraceID,
		Details: map[string]any{"detail": "只删除平台侧环境记录；集群上的命名空间与负载不因此删除"},
	}); err != nil {
		return errUnavailable("")
	}
	return tx.Commit(ctx)
}

// --- App environment deployment scopes ---

// ScopeSnapshot is a scope snapshot adopted by a save or deployment.
type ScopeSnapshot struct {
	Mode       string    `json:"mode"`
	ClusterIDs []string  `json:"cluster_ids"`
	SavedAt    time.Time `json:"saved_at"`
	SavedBy    string    `json:"saved_by,omitempty"`
	Version    int       `json:"version"`
	ReleaseID  string    `json:"release_id,omitempty"`
}

// AppScope is an app's deployment scope in an environment: pending is saved but not applied, effective is what the latest deployment used.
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

// GetScopeTx reads the app environment scope inside the caller's transaction to avoid nested pool connections.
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
	var exists bool
	if err := tx.QueryRow(ctx, `
		SELECT EXISTS (SELECT 1 FROM apps WHERE workspace_id = $1 AND id = $2 AND deleted_at IS NULL)`,
		workspaceID, appID).Scan(&exists); err != nil {
		return errUnavailable("")
	}
	if !exists {
		return errNotFound()
	}
	return nil
}

func (s *Service) getScopeFrom(ctx context.Context, q querier, workspaceID, appID, environmentID string) (ScopeView, error) {
	var scope AppScope
	var clusterIDs []string
	var pending, effective []byte
	var updatedAt time.Time
	err := q.QueryRow(ctx, `
		SELECT id, app_id, environment_id, mode, cluster_ids, pending, effective, version, updated_at
		FROM app_environment_scopes
		WHERE workspace_id = $1 AND app_id = $2 AND environment_id = $3`,
		workspaceID, appID, environmentID).Scan(&scope.ID, &scope.AppID, &scope.EnvironmentID,
		&scope.Mode, &clusterIDs, &pending, &effective, &scope.Version, &updatedAt)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			// Return environment defaults when no scope was saved: all clusters, no pending changes.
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
	scope.ClusterIDs = append([]string{}, clusterIDs...)
	scope.Pending = decodeSnapshot(pending)
	scope.Effective = decodeSnapshot(effective)
	scope.UpdatedAt = updatedAt.UTC()
	return ScopeView{AppScope: scope, Deltas: scopeDeltas(scope)}, nil
}

// SaveScope saves an app environment scope. Saves only write pending and do not change the effective scope.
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
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return ScopeView{}, errUnavailable("")
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if _, err := s.saveScope(ctx, tx, workspaceID, appID, environmentID, actorID, in, meta); err != nil {
		return ScopeView{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return ScopeView{}, errUnavailable("")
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
	available := map[string]bool{}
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

	// Config and scope saves for one app environment share this transaction lock.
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
		if !errors.Is(err, pgx.ErrNoRows) {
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

// ApplyScope is called by the release module after a deploy/rollback adopts a scope: it promotes pending to effective.
func (s *Service) ApplyScope(ctx context.Context, workspaceID, appID, environmentID, releaseID string) (ScopeView, error) {
	now := s.now()
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return ScopeView{}, errUnavailable("")
	}
	defer func() { _ = tx.Rollback(ctx) }()
	var pending []byte
	var version int
	err = tx.QueryRow(ctx, `
		SELECT pending, version FROM app_environment_scopes
		WHERE workspace_id = $1 AND app_id = $2 AND environment_id = $3 FOR UPDATE`,
		workspaceID, appID, environmentID).Scan(&pending, &version)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return ScopeView{}, errNotFound()
		}
		return ScopeView{}, errUnavailable("")
	}
	if len(pending) == 0 || string(pending) == "null" {
		if err := tx.Rollback(ctx); err != nil && !errors.Is(err, pgx.ErrTxClosed) {
			return ScopeView{}, errUnavailable("")
		}
		return s.GetScope(ctx, workspaceID, appID, environmentID)
	}
	snapshot := decodeSnapshot(pending)
	if snapshot == nil {
		return ScopeView{}, errConflict("scope_snapshot_corrupted", nil)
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
		return ScopeView{}, errUnavailable("")
	}
	if err := tx.Commit(ctx); err != nil {
		return ScopeView{}, errUnavailable("")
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
	// No effective targets before the first deployment: all saved clusters count as additions.
	effective := []string{}
	if scope.Effective != nil {
		effective = scope.Effective.ClusterIDs
	}
	target := scope.ClusterIDs
	if scope.Pending != nil {
		target = scope.Pending.ClusterIDs
	}
	effectiveSet := map[string]bool{}
	for _, clusterID := range effective {
		effectiveSet[clusterID] = true
	}
	targetSet := map[string]bool{}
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

// DeleteScope retires an app's environment deployment scope once active workloads, routes, and in-flight releases are cleared.
func (s *Service) DeleteScope(ctx context.Context, workspaceID, appID, environmentID, actorID string, meta RequestMeta) error {
	if !isUUID(appID) {
		return errInvalid("app_id", "")
	}
	if !isUUID(environmentID) {
		return errInvalid("environment_id", "")
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return errUnavailable("")
	}
	defer func() { _ = tx.Rollback(ctx) }()

	var scopeID string
	if err := tx.QueryRow(ctx, `
		SELECT id FROM app_environment_scopes
		WHERE workspace_id = $1 AND app_id = $2 AND environment_id = $3 FOR UPDATE`,
		workspaceID, appID, environmentID).Scan(&scopeID); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return errNotFound()
		}
		return errUnavailable("")
	}

	report := newReport()
	var activeTargets int
	if err := tx.QueryRow(ctx, `
		SELECT count(*) FROM deployment_targets
		WHERE workspace_id = $1 AND app_id = $2 AND environment_id = $3 AND state <> 'exited'`,
		workspaceID, appID, environmentID).Scan(&activeTargets); err != nil {
		return errUnavailable("")
	}
	targetCheck := DependencyCheck{Name: "deployment_targets", State: "ok", Items: []Dependency{}}
	if activeTargets > 0 {
		targetCheck.State = "blocked"
		targetCheck.Detail = "应用在该环境仍有未退出的部署目标"
		targetCheck.Items = append(targetCheck.Items, Dependency{Kind: "deployment_target", ID: appID + ":" + environmentID, State: "active"})
	}
	report.add(targetCheck)

	var routeCount int
	if err := tx.QueryRow(ctx, `
		SELECT count(*) FROM ingress_routes
		WHERE workspace_id = $1 AND app_id = $2 AND environment_id = $3`,
		workspaceID, appID, environmentID).Scan(&routeCount); err != nil {
		return errUnavailable("")
	}
	routeCheck := DependencyCheck{Name: "ingress_routes", State: "ok", Items: []Dependency{}}
	if routeCount > 0 {
		routeCheck.State = "blocked"
		routeCheck.Detail = "应用在该环境仍绑定入口路由"
		routeCheck.Items = append(routeCheck.Items, Dependency{Kind: "ingress_route", ID: appID + ":" + environmentID, State: "bound"})
	}
	report.add(routeCheck)

	releaseDBCheck, err := s.environmentInFlightReleaseCheckWith(ctx, tx, workspaceID, environmentID, appID)
	if err != nil {
		return err
	}
	if releaseDBCheck.State == "blocked" {
		report.add(releaseDBCheck)
	} else {
		report.add(s.releaseCheck(ctx, InFlightRequest{WorkspaceID: workspaceID, AppID: appID, EnvironmentID: environmentID}))
	}

	if report.Blocked {
		return v1.NewAPIError(v1.ErrConflict, map[string]any{
			"reason": "dependencies_present", "checks": report.Checks,
			"detail": "请先退出该应用在当前环境的部署目标、删除入口路由并等待在途发布完成",
		})
	}
	if _, err := tx.Exec(ctx, `
		DELETE FROM app_environment_scopes
		WHERE workspace_id = $1 AND id = $2`, workspaceID, scopeID); err != nil {
		return errUnavailable("")
	}
	if err := audit.Write(ctx, tx, audit.Entry{
		WorkspaceID: workspaceID, ActorKind: "user", ActorID: actorID,
		Action: "infra.scope.delete", TargetKind: "app_environment", TargetID: appID + ":" + environmentID,
		RequestID: meta.RequestID, TraceID: meta.TraceID,
		Details: map[string]any{"app_id": appID, "environment_id": environmentID},
	}); err != nil {
		return errUnavailable("")
	}
	return tx.Commit(ctx)
}

// ListEnvironmentScopes returns all app scopes in an environment with target deltas.
// Queries scope rows directly so soft-deleted apps never cause the entire list to fail with 404.
func (s *Service) ListEnvironmentScopes(ctx context.Context, workspaceID, environmentID string) ([]ScopeView, error) {
	if !isUUID(environmentID) {
		return nil, errInvalid("environment_id", "")
	}
	if _, err := s.GetEnvironment(ctx, workspaceID, environmentID); err != nil {
		return nil, err
	}
	rows, err := s.pool.Query(ctx, `
		SELECT id, app_id::text, environment_id::text, mode, cluster_ids, pending, effective, version, updated_at
		FROM app_environment_scopes
		WHERE workspace_id = $1 AND environment_id = $2
		ORDER BY created_at`, workspaceID, environmentID)
	if err != nil {
		return nil, errUnavailable("")
	}
	defer rows.Close()
	out := make([]ScopeView, 0)
	for rows.Next() {
		var scope AppScope
		var clusterIDs []string
		var pending, effective []byte
		var updatedAt time.Time
		if err := rows.Scan(&scope.ID, &scope.AppID, &scope.EnvironmentID, &scope.Mode,
			&clusterIDs, &pending, &effective, &scope.Version, &updatedAt); err != nil {
			return nil, errUnavailable("")
		}
		scope.ClusterIDs = append([]string{}, clusterIDs...)
		scope.Pending = decodeSnapshot(pending)
		scope.Effective = decodeSnapshot(effective)
		scope.UpdatedAt = updatedAt.UTC()
		out = append(out, ScopeView{AppScope: scope, Deltas: scopeDeltas(scope)})
	}
	if err := rows.Err(); err != nil {
		return nil, errUnavailable("")
	}
	return out, nil
}

// DeploymentTarget is a target registered by the release module (app environment × cluster). Read for dependency checks;
// writes and state transitions belong to the release module.
type DeploymentTarget struct {
	ID            string         `json:"id"`
	AppID         string         `json:"app_id"`
	EnvironmentID string         `json:"environment_id"`
	ClusterID     string         `json:"cluster_id"`
	State         string         `json:"state"`
	Workload      map[string]any `json:"workload"`
	LastReleaseID *string        `json:"last_release_id,omitempty"`
	UpdatedAt     time.Time      `json:"updated_at"`
	ExitedAt      *time.Time     `json:"exited_at,omitempty"`
}

// ListDeploymentTargets returns deployment targets in an environment, for verifying effective scopes and exit results.
func (s *Service) ListDeploymentTargets(ctx context.Context, workspaceID, environmentID string) ([]DeploymentTarget, error) {
	if !isUUID(environmentID) {
		return nil, errInvalid("environment_id", "")
	}
	rows, err := s.pool.Query(ctx, `
		SELECT id, app_id, environment_id, cluster_id, state, workload, last_release_id, updated_at, exited_at
		FROM deployment_targets
		WHERE workspace_id = $1 AND environment_id = $2
		ORDER BY updated_at DESC`, workspaceID, environmentID)
	if err != nil {
		return nil, errUnavailable("")
	}
	defer rows.Close()
	out := make([]DeploymentTarget, 0)
	for rows.Next() {
		var item DeploymentTarget
		var workload []byte
		if err := rows.Scan(&item.ID, &item.AppID, &item.EnvironmentID, &item.ClusterID, &item.State,
			&workload, &item.LastReleaseID, &item.UpdatedAt, &item.ExitedAt); err != nil {
			return nil, errUnavailable("")
		}
		item.Workload = unmarshalMap(workload)
		item.UpdatedAt = item.UpdatedAt.UTC()
		item.ExitedAt = utcPointer(item.ExitedAt)
		out = append(out, item)
	}
	if err := rows.Err(); err != nil {
		return nil, errUnavailable("")
	}
	return out, nil
}
