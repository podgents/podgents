package infra

import (
	"context"

	"github.com/podgents/podgents/server/internal/sqlkit"
)

// Dependency is an item that blocks detaching/destroying or removing a mapping.
type Dependency struct {
	Kind   string `json:"kind"`
	ID     string `json:"id"`
	Name   string `json:"name"`
	State  string `json:"state"`
	Detail string `json:"detail,omitempty"`
}

// DependencyCheck is the verification result for one dependency category.
// state=ok means verified with no dependencies; blocked means dependencies exist; unavailable means verification failed.
type DependencyCheck struct {
	Name   string       `json:"name"`
	State  string       `json:"state"`
	Detail string       `json:"detail,omitempty"`
	Items  []Dependency `json:"items"`
}

// DependencyReport aggregates all dependency checks.
type DependencyReport struct {
	Checks     []DependencyCheck `json:"checks"`
	Blocked    bool              `json:"blocked"`
	Incomplete bool              `json:"incomplete"`
}

// InFlightRequest is the condition for the release module to check queued/in-flight operations.
type InFlightRequest struct {
	WorkspaceID   string
	ClusterIDs    []string
	AppID         string
	EnvironmentID string
}

// DeployTargets verifies queued/in-flight releases referencing the requested clusters or environment.
type DeployTargets interface {
	InFlight(ctx context.Context, req InFlightRequest) (items []Dependency, ok bool, err error)
}

func newReport() DependencyReport {
	return DependencyReport{Checks: []DependencyCheck{}}
}

func (r *DependencyReport) add(check DependencyCheck) {
	if check.Items == nil {
		check.Items = []Dependency{}
	}
	if check.State == "blocked" {
		r.Blocked = true
	}
	if check.State == "unavailable" {
		r.Incomplete = true
	}
	r.Checks = append(r.Checks, check)
}

// checkClusterDependencies checks dependencies before detach/destroy: environment mappings, live deployment targets, ingress, in-flight operations, and releases.
func (s *Service) checkClusterDependencies(ctx context.Context, workspaceID, clusterID, ignoreOperationID string) (DependencyReport, error) {
	report := newReport()

	envItems, err := sqlkit.QueryAll(ctx, s.pool, `
		SELECT e.id, e.name, ec.namespace
		FROM environment_clusters ec JOIN environments e ON e.id = ec.environment_id
		WHERE ec.workspace_id = $1 AND ec.cluster_id = $2 AND ec.state = 'active'
		ORDER BY e.created_at`,
		func(sc sqlkit.Scanner) (Dependency, error) {
			var id, name, namespace string
			if err := sc.Scan(&id, &name, &namespace); err != nil {
				return Dependency{}, err
			}
			return Dependency{
				Kind: "environment", ID: id, Name: name, State: "active",
				Detail: "环境仍映射到该集群（命名空间 " + namespace + "）",
			}, nil
		}, workspaceID, clusterID)
	if err != nil {
		return report, errUnavailable("")
	}
	environments := DependencyCheck{Name: "environments", State: "ok", Items: envItems}
	if len(environments.Items) > 0 {
		environments.State = "blocked"
		environments.Detail = "移除集群映射后才能解除或销毁集群"
	}
	report.add(environments)

	targets, err := s.targetCheck(ctx, workspaceID, clusterID)
	if err != nil {
		return report, err
	}
	report.add(targets)

	routes, err := s.ingressCheck(ctx, workspaceID, clusterID)
	if err != nil {
		return report, err
	}
	report.add(routes)

	operations, err := s.operationCheck(ctx, workspaceID, clusterID, ignoreOperationID, "")
	if err != nil {
		return report, err
	}
	report.add(operations)

	report.add(s.releaseCheck(ctx, InFlightRequest{WorkspaceID: workspaceID, ClusterIDs: []string{clusterID}}))
	return report, nil
}

func (s *Service) checkEnvironmentDependenciesWith(ctx context.Context, db querier, workspaceID, environmentID string) (DependencyReport, error) {
	report := newReport()

	scopes, err := s.scopeCheckWith(ctx, db, workspaceID, environmentID, "")
	if err != nil {
		return report, err
	}
	report.add(scopes)

	targets, err := s.environmentTargetCheckWith(ctx, db, workspaceID, environmentID)
	if err != nil {
		return report, err
	}
	report.add(targets)

	routes, err := s.environmentRouteCheckWith(ctx, db, workspaceID, environmentID)
	if err != nil {
		return report, err
	}
	report.add(routes)

	operations, err := s.operationCheckWith(ctx, db, workspaceID, "", "", environmentID)
	if err != nil {
		return report, err
	}
	report.add(operations)

	inFlightReleases, err := s.environmentInFlightReleaseCheckWith(ctx, db, workspaceID, environmentID, "")
	if err != nil {
		return report, err
	}
	if inFlightReleases.State == "blocked" {
		report.add(inFlightReleases)
	} else {
		report.add(s.releaseCheck(ctx, InFlightRequest{WorkspaceID: workspaceID, EnvironmentID: environmentID}))
	}
	return report, nil
}

func (s *Service) checkEnvironmentClusterDependenciesWith(ctx context.Context, db querier, workspaceID, environmentID, clusterID string) (DependencyReport, error) {
	report := newReport()

	scopes, err := s.scopeCheckWith(ctx, db, workspaceID, environmentID, clusterID)
	if err != nil {
		return report, err
	}
	report.add(scopes)

	targets, err := s.targetCheckForEnvironmentWith(ctx, db, workspaceID, environmentID, clusterID)
	if err != nil {
		return report, err
	}
	report.add(targets)

	routes, err := s.environmentClusterRouteCheckWith(ctx, db, workspaceID, environmentID, clusterID)
	if err != nil {
		return report, err
	}
	report.add(routes)

	operations, err := s.operationCheckWith(ctx, db, workspaceID, clusterID, "", environmentID)
	if err != nil {
		return report, err
	}
	report.add(operations)

	report.add(s.releaseCheck(ctx, InFlightRequest{
		WorkspaceID: workspaceID, ClusterIDs: []string{clusterID}, EnvironmentID: environmentID,
	}))
	return report, nil
}
