package release

import (
	"context"
	"encoding/json"
	"sort"
	"time"

	"github.com/podgents/podgents/server/internal/app"
	"github.com/podgents/podgents/server/internal/sqlkit"
)

// EnvironmentServicePort describes an exposed port of a registered service in an environment.
type EnvironmentServicePort struct {
	Name       string `json:"name"`
	Port       int    `json:"port"`
	TargetPort int    `json:"target_port,omitempty"`
	Protocol   string `json:"protocol"`
}

// EnvironmentServiceCluster reports one cluster's deployment status for a registered service.
type EnvironmentServiceCluster struct {
	ClusterID   string `json:"cluster_id"`
	ClusterName string `json:"cluster_name"`
	Namespace   string `json:"namespace"`
	State       string `json:"state"`
	Replicas    int    `json:"replicas"`
}

// EnvironmentService is one discoverable service entry in an environment's native service registry.
type EnvironmentService struct {
	AppID         string                      `json:"app_id"`
	AppName       string                      `json:"app_name"`
	ComponentName string                      `json:"component_name,omitempty"`
	ServiceName   string                      `json:"service_name"`
	ShortDNS      string                      `json:"short_dns"`
	DNSName       string                      `json:"dns_name"`
	HeadlessDNS   string                      `json:"headless_dns,omitempty"`
	WorkloadKind  string                      `json:"workload_kind"`
	Namespace     string                      `json:"namespace"`
	Ports         []EnvironmentServicePort    `json:"ports"`
	State         string                      `json:"state"`
	Clusters      []EnvironmentServiceCluster `json:"clusters"`
	UpdatedAt     time.Time                   `json:"updated_at"`
}

// EnvironmentServiceRegistry lists all services registered in one environment along with its isolation mode.
type EnvironmentServiceRegistry struct {
	EnvironmentID   string               `json:"environment_id"`
	EnvironmentName string               `json:"environment_name"`
	IsolationPolicy string               `json:"isolation_policy"`
	Services        []EnvironmentService `json:"services"`
}

type storedEnvTopology struct {
	Ports      []app.ServicePort     `json:"ports"`
	Cluster    app.ClusterTopology   `json:"cluster"`
	Components []app.ComponentConfig `json:"components"`
}

type envServiceRow struct {
	appID, appName, serviceName, appKind, clusterID, targetState, cfgKind string
	appPort, cfgPort, cfgReplicas                                         int
	workloadRaw, topoRaw                                                  []byte
	updatedAt                                                             time.Time
}

// ListEnvironmentServices returns the environment-scoped native service directory from active targets and configs.
func (s *Service) ListEnvironmentServices(ctx context.Context, workspaceID, environmentID string) (EnvironmentServiceRegistry, error) {
	if !isUUID(environmentID) {
		return EnvironmentServiceRegistry{}, errInvalid("environment_id", "")
	}
	environment, err := s.infra.GetEnvironment(ctx, workspaceID, environmentID)
	if err != nil {
		return EnvironmentServiceRegistry{}, err
	}
	clusterNames := make(map[string]string, len(environment.Clusters))
	clusterNamespaces := make(map[string]string, len(environment.Clusters))
	for _, item := range environment.Clusters {
		clusterNames[item.ClusterID] = item.ClusterName
		clusterNamespaces[item.ClusterID] = item.Namespace
	}

	rawRows, err := sqlkit.QueryAll(ctx, s.pool, `
		SELECT a.id::text, a.name, a.service_name, a.workload_kind, a.service_port,
		       dt.cluster_id::text, dt.state, dt.workload, dt.updated_at,
		       coalesce(cfg.service_port, a.service_port),
		       coalesce(cfg.replicas, 1),
		       coalesce(cfg.workload_kind, a.workload_kind),
		       coalesce(cfg.topology, '{}'::jsonb)
		FROM deployment_targets dt
		JOIN apps a ON a.workspace_id = dt.workspace_id AND a.id = dt.app_id AND a.deleted_at IS NULL
		LEFT JOIN LATERAL (
			SELECT service_port, replicas, workload_kind, topology
			FROM app_env_configs c
			WHERE c.workspace_id = dt.workspace_id
			  AND c.app_id = dt.app_id
			  AND c.environment_id = dt.environment_id
			  AND (dt.config_version IS NULL OR c.config_version = dt.config_version)
			ORDER BY c.config_version DESC
			LIMIT 1
		) cfg ON true
		WHERE dt.workspace_id = $1 AND dt.environment_id = $2 AND dt.state <> 'exited'
		ORDER BY a.name, dt.cluster_id`,
		func(row sqlkit.Scanner) (envServiceRow, error) {
			var r envServiceRow
			err := row.Scan(&r.appID, &r.appName, &r.serviceName, &r.appKind, &r.appPort,
				&r.clusterID, &r.targetState, &r.workloadRaw, &r.updatedAt,
				&r.cfgPort, &r.cfgReplicas, &r.cfgKind, &r.topoRaw)
			return r, err
		}, workspaceID, environmentID)
	if err != nil {
		return EnvironmentServiceRegistry{}, errUnavailable("")
	}

	type appGroup struct {
		appID, appName, serviceName, workloadKind string
		servicePort, replicas                     int
		topology                                  storedEnvTopology
		clusters                                  []EnvironmentServiceCluster
		updatedAt                                 time.Time
	}
	groups := map[string]*appGroup{}
	order := make([]string, 0)

	for _, r := range rawRows {
		serviceName := firstNonEmpty(r.serviceName, app.DeriveServiceName(r.appName, r.appID))
		cfgKind := firstNonEmpty(r.cfgKind, r.appKind, app.WorkloadKindDeployment)
		topo := sqlkit.UnmarshalJSONOr(r.topoRaw, storedEnvTopology{})
		targetReplicas := r.cfgReplicas
		var workloadMap map[string]any
		if len(r.workloadRaw) > 0 {
			_ = json.Unmarshal(r.workloadRaw, &workloadMap)
			if _, ok := workloadMap["replicas"]; ok {
				if parsed := intFromMap(workloadMap, "replicas"); parsed >= 0 {
					targetReplicas = parsed
				}
			}
		}
		ns := clusterNamespaces[r.clusterID]
		if ns == "" && workloadMap != nil {
			ns, _ = workloadMap["namespace"].(string)
		}
		grp, ok := groups[r.appID]
		if !ok {
			grp = &appGroup{
				appID: r.appID, appName: r.appName, serviceName: serviceName,
				workloadKind: cfgKind, servicePort: r.cfgPort, replicas: targetReplicas,
				topology: topo, updatedAt: r.updatedAt.UTC(),
			}
			groups[r.appID] = grp
			order = append(order, r.appID)
		}
		if r.updatedAt.UTC().After(grp.updatedAt) {
			grp.updatedAt = r.updatedAt.UTC()
		}
		grp.clusters = append(grp.clusters, EnvironmentServiceCluster{
			ClusterID: r.clusterID, ClusterName: clusterNames[r.clusterID],
			Namespace: ns, State: r.targetState, Replicas: targetReplicas,
		})
	}

	services := make([]EnvironmentService, 0, len(order))
	for _, appID := range order {
		grp := groups[appID]
		ns := firstClusterNamespace(grp.clusters, environment.Namespace)
		headless := grp.topology.Cluster.HeadlessService || grp.workloadKind == app.WorkloadKindStatefulSet
		services = append(services, buildRegisteredService(
			grp.appID, grp.appName, "", grp.serviceName, grp.workloadKind, ns,
			grp.servicePort, grp.topology.Ports, headless, grp.clusters, grp.updatedAt,
		))
		for _, comp := range grp.topology.Components {
			compSvcName := componentServiceName(grp.serviceName, comp.Name)
			compHeadless := comp.Cluster.HeadlessService || comp.WorkloadKind == app.WorkloadKindStatefulSet
			compClusters := make([]EnvironmentServiceCluster, 0, len(grp.clusters))
			for _, c := range grp.clusters {
				c.Replicas = comp.Replicas
				compClusters = append(compClusters, c)
			}
			services = append(services, buildRegisteredService(
				grp.appID, grp.appName, comp.Name, compSvcName, comp.WorkloadKind, ns,
				comp.ServicePort, comp.Ports, compHeadless, compClusters, grp.updatedAt,
			))
		}
	}

	sort.Slice(services, func(i, j int) bool {
		if services[i].ServiceName != services[j].ServiceName {
			return services[i].ServiceName < services[j].ServiceName
		}
		return services[i].AppID < services[j].AppID
	})

	return EnvironmentServiceRegistry{
		EnvironmentID:   environment.ID,
		EnvironmentName: environment.Name,
		IsolationPolicy: "namespace_network_policy",
		Services:        services,
	}, nil
}

func buildRegisteredService(appID, appName, componentName, serviceName, workloadKind, namespace string,
	primaryPort int, extraPorts []app.ServicePort, headless bool,
	clusters []EnvironmentServiceCluster, updatedAt time.Time) EnvironmentService {
	ports := make([]EnvironmentServicePort, 0, 1+len(extraPorts))
	ports = append(ports, EnvironmentServicePort{
		Name: "http", Port: primaryPort, TargetPort: primaryPort, Protocol: "TCP",
	})
	for _, item := range extraPorts {
		if item.Port == primaryPort && (item.Protocol == "" || item.Protocol == "TCP") {
			continue
		}
		proto := firstNonEmpty(item.Protocol, "TCP")
		targetPort := item.TargetPort
		if targetPort == 0 {
			targetPort = item.Port
		}
		ports = append(ports, EnvironmentServicePort{
			Name: item.Name, Port: item.Port, TargetPort: targetPort, Protocol: proto,
		})
	}
	dnsName := serviceName
	if namespace != "" {
		dnsName = serviceName + "." + namespace + ".svc.cluster.local"
	}
	headlessDNS := ""
	if headless {
		hName := headlessServiceName(serviceName, serviceName)
		if namespace != "" {
			headlessDNS = hName + "." + namespace + ".svc.cluster.local"
		} else {
			headlessDNS = hName
		}
	}
	return EnvironmentService{
		AppID: appID, AppName: appName, ComponentName: componentName, ServiceName: serviceName,
		ShortDNS: serviceName, DNSName: dnsName, HeadlessDNS: headlessDNS, WorkloadKind: workloadKind,
		Namespace: namespace, Ports: ports, State: summarizeServiceState(clusters),
		Clusters: clusters, UpdatedAt: updatedAt,
	}
}

func firstClusterNamespace(clusters []EnvironmentServiceCluster, fallback string) string {
	for _, c := range clusters {
		if c.Namespace != "" {
			return c.Namespace
		}
	}
	return fallback
}

func summarizeServiceState(clusters []EnvironmentServiceCluster) string {
	if len(clusters) == 0 {
		return "pending"
	}
	readyCount, stoppedCount, pendingCount := 0, 0, 0
	for _, item := range clusters {
		if item.Replicas == 0 {
			stoppedCount++
			continue
		}
		switch item.State {
		case "succeeded":
			readyCount++
		case "pending", "deploying", "verifying":
			pendingCount++
		}
	}
	if stoppedCount == len(clusters) {
		return "stopped"
	}
	if readyCount == len(clusters) {
		return "ready"
	}
	if pendingCount == len(clusters) {
		return "pending"
	}
	return "degraded"
}
