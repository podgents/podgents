package infra

import (
	"context"
	"regexp"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/server/internal/audit"
	"github.com/podgents/podgents/server/internal/sqlkit"
)

// Environment is a workspace-level set of deployment resources shared by multiple projects and apps.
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

func scanEnvironment(sc sqlkit.Scanner) (Environment, error) {
	var item Environment
	if err := sc.Scan(&item.ID, &item.Name, &item.Description, &item.Version, &item.CreatedAt, &item.UpdatedAt); err != nil {
		return Environment{}, err
	}
	item.CreatedAt = item.CreatedAt.UTC()
	item.UpdatedAt = item.UpdatedAt.UTC()
	return item, nil
}

// ListEnvironments returns environments and cluster mappings in a workspace using batched queries.
func (s *Service) ListEnvironments(ctx context.Context, workspaceID string) ([]Environment, error) {
	out, err := sqlkit.QueryAll(ctx, s.pool, `
		SELECT id, name, description, version, created_at, updated_at
		FROM environments WHERE workspace_id = $1 ORDER BY created_at`,
		scanEnvironment, workspaceID)
	if err != nil {
		return nil, errUnavailable("")
	}
	if len(out) == 0 {
		return out, nil
	}
	envIDs := make([]string, len(out))
	for i := range out {
		envIDs[i] = out[i].ID
	}

	// Batch-load cluster mappings for all environments in one query.
	clustersByEnv, err := sqlkit.QueryGrouped(ctx, s.pool, `
		SELECT ec.environment_id::text, ec.cluster_id, c.name, c.state, ec.namespace, ec.state, ec.created_at
		FROM environment_clusters ec JOIN clusters c ON c.id = ec.cluster_id
		WHERE ec.workspace_id = $1 AND ec.environment_id = ANY($2::uuid[])
		ORDER BY ec.created_at`,
		func(sc sqlkit.Scanner) (string, EnvironmentCluster, error) {
			var envID string
			var item EnvironmentCluster
			if err := sc.Scan(&envID, &item.ClusterID, &item.ClusterName, &item.ClusterState, &item.Namespace, &item.State, &item.CreatedAt); err != nil {
				return "", EnvironmentCluster{}, err
			}
			item.CreatedAt = item.CreatedAt.UTC()
			return envID, item, nil
		}, workspaceID, envIDs)
	if err != nil {
		return nil, errUnavailable("")
	}

	// Batch-load app scope counts per environment in one GROUP BY query.
	scopeCounts, err := sqlkit.QueryMap(ctx, s.pool, `
		SELECT environment_id::text, count(*)::int
		FROM app_environment_scopes
		WHERE workspace_id = $1 AND environment_id = ANY($2::uuid[])
		GROUP BY environment_id`,
		func(sc sqlkit.Scanner) (string, int, error) {
			var envID string
			var count int
			err := sc.Scan(&envID, &count)
			return envID, count, err
		}, workspaceID, envIDs)
	if err != nil {
		scopeCounts = map[string]int{}
	}

	for index := range out {
		clusters := clustersByEnv[out[index].ID]
		if clusters == nil {
			clusters = []EnvironmentCluster{}
		}
		out[index].Clusters = clusters
		out[index].ClusterIDs = clusterIDsOf(clusters)
		if len(clusters) > 0 {
			out[index].Namespace = clusters[0].Namespace
		}
		out[index].AppScopeCount = scopeCounts[out[index].ID]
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
	item, err := sqlkit.QueryOneOrNotFound(ctx, q, errNotFound(), `
		SELECT id, name, description, version, created_at, updated_at
		FROM environments WHERE workspace_id = $1 AND id = $2`,
		scanEnvironment, workspaceID, environmentID)
	if err != nil {
		return Environment{}, mapTxError(err)
	}
	clusters, err := s.environmentClustersFrom(ctx, q, workspaceID, item.ID)
	if err != nil {
		return Environment{}, err
	}
	item.Clusters = clusters
	item.ClusterIDs = clusterIDsOf(clusters)
	if len(clusters) > 0 {
		item.Namespace = clusters[0].Namespace
	}
	if count, countErr := sqlkit.QueryScalar[int](ctx, q, `
		SELECT count(*) FROM app_environment_scopes WHERE workspace_id = $1 AND environment_id = $2`,
		workspaceID, item.ID); countErr == nil {
		item.AppScopeCount = count
	}
	return item, nil
}

func (s *Service) environmentClustersFrom(ctx context.Context, q querier, workspaceID, environmentID string) ([]EnvironmentCluster, error) {
	out, err := sqlkit.QueryAll(ctx, q, `
		SELECT ec.cluster_id, c.name, c.state, ec.namespace, ec.state, ec.created_at
		FROM environment_clusters ec JOIN clusters c ON c.id = ec.cluster_id
		WHERE ec.workspace_id = $1 AND ec.environment_id = $2
		ORDER BY ec.created_at`,
		func(sc sqlkit.Scanner) (EnvironmentCluster, error) {
			var item EnvironmentCluster
			if err := sc.Scan(&item.ClusterID, &item.ClusterName, &item.ClusterState, &item.Namespace, &item.State, &item.CreatedAt); err != nil {
				return EnvironmentCluster{}, err
			}
			item.CreatedAt = item.CreatedAt.UTC()
			return item, nil
		}, workspaceID, environmentID)
	if err != nil {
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
	if err := sqlkit.WithTx(ctx, s.pool, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `
			INSERT INTO environments (id, workspace_id, name, description, created_by, updated_at)
			VALUES ($1,$2,$3,$4,$5,$6)`,
			environmentID, workspaceID, name, strings.TrimSpace(in.Description), actorID, now); err != nil {
			if sqlkit.IsUniqueViolation(err) {
				return errConflict("environment_name_taken", map[string]any{"name": name})
			}
			return errUnavailable("")
		}

		// Batch-load cluster states to avoid N+1 validation queries.
		validClusterIDs := make([]string, 0, len(in.Clusters))
		for _, entry := range in.Clusters {
			if canon, ok := sqlkit.CanonicalUUID(entry.ClusterID); ok {
				validClusterIDs = append(validClusterIDs, canon)
			}
		}
		clusterStates := map[string]string{}
		if uniqueIDs := sqlkit.UniqueNonEmpty(validClusterIDs); len(uniqueIDs) > 0 {
			var err error
			clusterStates, err = sqlkit.QueryMap(ctx, tx, `
				SELECT id::text, state FROM clusters WHERE workspace_id = $1 AND id = ANY($2::uuid[])`,
				func(sc sqlkit.Scanner) (string, string, error) {
					var id, state string
					err := sc.Scan(&id, &state)
					return id, state, err
				}, workspaceID, uniqueIDs)
			if err != nil {
				return errUnavailable("")
			}
		}

		seen := map[string]bool{}
		for index, entry := range in.Clusters {
			canonID, ok := sqlkit.CanonicalUUID(entry.ClusterID)
			if !ok {
				return errInvalid("clusters["+itoa(index)+"].cluster_id", "invalid_uuid")
			}
			if seen[canonID] {
				return errInvalid("clusters", "duplicate_cluster")
			}
			seen[canonID] = true
			if err := checkClusterDeployableState(canonID, clusterStates); err != nil {
				return err
			}
			namespace := strings.TrimSpace(entry.Namespace)
			if namespace == "" {
				namespace = namespaceFor(environmentID, name)
			}
			if err := validateNamespace(namespace); err != nil {
				return err
			}
			if _, err := tx.Exec(ctx, `
				INSERT INTO environment_clusters (workspace_id, environment_id, cluster_id, namespace, updated_at)
				VALUES ($1,$2,$3,$4,$5)`, workspaceID, environmentID, entry.ClusterID, namespace, now); err != nil {
				if sqlkit.IsUniqueViolation(err) {
					return errConflict("environment_cluster_exists", map[string]any{"cluster_id": entry.ClusterID})
				}
				return errUnavailable("")
			}
		}
		if err := audit.Write(ctx, tx, audit.Entry{
			WorkspaceID: workspaceID, ActorKind: "user", ActorID: actorID,
			Action: "infra.environment.create", TargetKind: "environment", TargetID: environmentID,
			RequestID: meta.RequestID, TraceID: meta.TraceID,
			Details: map[string]any{"name": name, "clusters": in.Clusters},
		}); err != nil {
			return errUnavailable("")
		}
		return nil
	}); err != nil {
		return Environment{}, mapTxError(err)
	}
	if s.alertProvisioner != nil {
		_ = s.alertProvisioner(ctx, workspaceID, "environment", environmentID, name, actorID)
	}
	return s.GetEnvironment(ctx, workspaceID, environmentID)
}

func checkClusterDeployableState(clusterID string, states map[string]string) error {
	state, ok := states[clusterID]
	if !ok {
		return v1.NewAPIError(v1.ErrNotFound, map[string]any{"reason": "cluster_not_found", "cluster_id": clusterID})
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

// validateClusterForEnvironment allows only deployable clusters.
func (s *Service) validateClusterForEnvironment(ctx context.Context, db querier, workspaceID, clusterID string) error {
	state, err := sqlkit.QueryScalar[string](ctx, db, `
		SELECT state FROM clusters WHERE workspace_id = $1 AND id = $2`, workspaceID, clusterID)
	if err != nil {
		if sqlkit.IsNotFound(err) {
			return v1.NewAPIError(v1.ErrNotFound, map[string]any{"reason": "cluster_not_found", "cluster_id": clusterID})
		}
		return errUnavailable("")
	}
	return checkClusterDeployableState(clusterID, map[string]string{clusterID: state})
}

// UpdateEnvironment changes name and description; cluster mappings are managed via separate endpoints.
func (s *Service) UpdateEnvironment(ctx context.Context, workspaceID, environmentID, actorID string, in EnvironmentInput, meta RequestMeta) (Environment, error) {
	if !isUUID(environmentID) {
		return Environment{}, errInvalid("environment_id", "")
	}
	name := strings.TrimSpace(in.Name)
	if name == "" {
		return Environment{}, errInvalid("name", "required")
	}
	if len([]rune(name)) > 120 {
		return Environment{}, errInvalid("name", "too_long")
	}
	if err := sqlkit.WithTx(ctx, s.pool, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, `
			UPDATE environments SET name = $3, description = $4, updated_at = $5, version = version + 1
			WHERE workspace_id = $1 AND id = $2`,
			workspaceID, environmentID, name, strings.TrimSpace(in.Description), s.now())
		if err != nil {
			if sqlkit.IsUniqueViolation(err) {
				return errConflict("environment_name_taken", map[string]any{"name": name})
			}
			return errUnavailable("")
		}
		if tag.RowsAffected() == 0 {
			return errNotFound()
		}
		if err := audit.Write(ctx, tx, audit.Entry{
			WorkspaceID: workspaceID, ActorKind: "user", ActorID: actorID,
			Action: "infra.environment.update", TargetKind: "environment", TargetID: environmentID,
			RequestID: meta.RequestID, TraceID: meta.TraceID, Details: map[string]any{"name": name},
		}); err != nil {
			return errUnavailable("")
		}
		return nil
	}); err != nil {
		return Environment{}, mapTxError(err)
	}
	return s.GetEnvironment(ctx, workspaceID, environmentID)
}
