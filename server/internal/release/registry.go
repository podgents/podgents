package release

import (
	"context"
	"encoding/json"
	"errors"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/podgents/podgents/server/internal/app"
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

// ListEnvironmentServices returns the environment-scoped native service directory derived from active deployment targets and configs.
func (s *Service) ListEnvironmentServices(ctx context.Context, workspaceID, environmentID string) (EnvironmentServiceRegistry, error) {
	if !isUUID(environmentID) {
		return EnvironmentServiceRegistry{}, errInvalid("environment_id", "")
	}
	environment, err := s.infra.GetEnvironment(ctx, workspaceID, environmentID)
	if err != nil {
		return EnvironmentServiceRegistry{}, err
	}
	clusterNames := map[string]string{}
	clusterNamespaces := map[string]string{}
	for _, item := range environment.Clusters {
		clusterNames[item.ClusterID] = item.ClusterName
		clusterNamespaces[item.ClusterID] = item.Namespace
	}

	rows, err := s.pool.Query(ctx, `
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
		ORDER BY a.name, dt.cluster_id`, workspaceID, environmentID)
	if err != nil {
		return EnvironmentServiceRegistry{}, errUnavailable("")
	}
	defer rows.Close()

	type appGroup struct {
		appID        string
		appName      string
		serviceName  string
		workloadKind string
		servicePort  int
		replicas     int
		topology     storedEnvTopology
		clusters     []EnvironmentServiceCluster
		updatedAt    time.Time
	}
	groups := map[string]*appGroup{}
	order := make([]string, 0)

	for rows.Next() {
		var appID, appName, serviceName, appKind, clusterID, targetState, cfgKind string
		var appPort, cfgPort, cfgReplicas int
		var workloadRaw, topoRaw []byte
		var updatedAt time.Time
		if err := rows.Scan(&appID, &appName, &serviceName, &appKind, &appPort,
			&clusterID, &targetState, &workloadRaw, &updatedAt,
			&cfgPort, &cfgReplicas, &cfgKind, &topoRaw); err != nil {
			return EnvironmentServiceRegistry{}, errUnavailable("")
		}
		if serviceName == "" {
			serviceName = app.DeriveServiceName(appName, appID)
		}
		if cfgKind == "" {
			cfgKind = appKind
		}
		if cfgKind == "" {
			cfgKind = app.WorkloadKindDeployment
		}
		var topo storedEnvTopology
		if len(topoRaw) > 0 {
			_ = json.Unmarshal(topoRaw, &topo)
		}
		targetReplicas := cfgReplicas
		var workloadMap map[string]any
		if len(workloadRaw) > 0 {
			_ = json.Unmarshal(workloadRaw, &workloadMap)
			if r, ok := workloadMap["replicas"]; ok {
				if parsed := intFromMap(map[string]any{"v": r}, "v"); parsed >= 0 {
					targetReplicas = parsed
				}
			}
		}
		ns := clusterNamespaces[clusterID]
		if ns == "" && workloadMap != nil {
			ns, _ = workloadMap["namespace"].(string)
		}
		grp, ok := groups[appID]
		if !ok {
			grp = &appGroup{
				appID: appID, appName: appName, serviceName: serviceName,
				workloadKind: cfgKind, servicePort: cfgPort, replicas: targetReplicas,
				topology: topo, updatedAt: updatedAt.UTC(),
			}
			groups[appID] = grp
			order = append(order, appID)
		}
		if updatedAt.UTC().After(grp.updatedAt) {
			grp.updatedAt = updatedAt.UTC()
		}
		grp.clusters = append(grp.clusters, EnvironmentServiceCluster{
			ClusterID:   clusterID,
			ClusterName: clusterNames[clusterID],
			Namespace:   ns,
			State:       targetState,
			Replicas:    targetReplicas,
		})
	}
	if err := rows.Err(); err != nil {
		return EnvironmentServiceRegistry{}, errUnavailable("")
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
				compClusters = append(compClusters, EnvironmentServiceCluster{
					ClusterID:   c.ClusterID,
					ClusterName: c.ClusterName,
					Namespace:   c.Namespace,
					State:       c.State,
					Replicas:    comp.Replicas,
				})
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
		proto := item.Protocol
		if proto == "" {
			proto = "TCP"
		}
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
		AppID:         appID,
		AppName:       appName,
		ComponentName: componentName,
		ServiceName:   serviceName,
		ShortDNS:      serviceName,
		DNSName:       dnsName,
		HeadlessDNS:   headlessDNS,
		WorkloadKind:  workloadKind,
		Namespace:     namespace,
		Ports:         ports,
		State:         summarizeServiceState(clusters),
		Clusters:      clusters,
		UpdatedAt:     updatedAt,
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
	readyCount := 0
	stoppedCount := 0
	pendingCount := 0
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

// resolveServiceLinkEnv resolves environment-scoped service discovery variables for declared service links.
func (s *Service) resolveServiceLinkEnv(ctx context.Context, workspaceID, environmentID, namespace string,
	links []app.ServiceLink) map[string]string {
	out := map[string]string{}
	if len(links) == 0 {
		return out
	}
	for _, link := range links {
		var appName, serviceName, workloadKind string
		var servicePort int
		err := s.pool.QueryRow(ctx, `
			SELECT name, service_name, workload_kind, service_port
			FROM apps WHERE workspace_id = $1 AND id = $2 AND deleted_at IS NULL`,
			workspaceID, link.AppID).Scan(&appName, &serviceName, &workloadKind, &servicePort)
		if err != nil {
			continue
		}
		if serviceName == "" {
			serviceName = app.DeriveServiceName(appName, link.AppID)
		}

		var cfgPort int
		var cfgKind string
		var topoRaw []byte
		// Read the linked app's effective deployed config version in this environment rather than an undeployed draft.
		err = s.pool.QueryRow(ctx, `
			SELECT c.service_port, c.workload_kind, c.topology
			FROM deployment_targets dt
			JOIN app_env_configs c
			  ON c.workspace_id = dt.workspace_id
			 AND c.app_id = dt.app_id
			 AND c.environment_id = dt.environment_id
			 AND c.config_version = dt.config_version
			WHERE dt.workspace_id = $1 AND dt.app_id = $2 AND dt.environment_id = $3
			  AND dt.state <> 'exited' AND dt.config_version IS NOT NULL
			ORDER BY dt.updated_at DESC LIMIT 1`,
			workspaceID, link.AppID, environmentID).Scan(&cfgPort, &cfgKind, &topoRaw)
		var topo storedEnvTopology
		if err == nil {
			if cfgPort > 0 {
				servicePort = cfgPort
			}
			if cfgKind != "" {
				workloadKind = cfgKind
			}
			if len(topoRaw) > 0 {
				_ = json.Unmarshal(topoRaw, &topo)
			}
		} else if !errors.Is(err, pgx.ErrNoRows) {
			continue
		}

		targetSvc := serviceName
		targetPort := servicePort
		headless := topo.Cluster.HeadlessService || workloadKind == app.WorkloadKindStatefulSet
		if link.ComponentName != "" {
			targetSvc = componentServiceName(serviceName, link.ComponentName)
			for _, comp := range topo.Components {
				if comp.Name == link.ComponentName {
					if comp.ServicePort > 0 {
						targetPort = comp.ServicePort
					}
					headless = comp.Cluster.HeadlessService || comp.WorkloadKind == app.WorkloadKindStatefulSet
					break
				}
			}
		}
		prefix := sanitizeEnvPrefix(targetSvc)
		if link.Alias != "" {
			prefix = sanitizeEnvPrefix(link.Alias)
		}
		if prefix == "" {
			continue
		}
		base := "PODGENTS_SERVICE_" + prefix
		out[base+"_HOST"] = targetSvc
		if namespace != "" {
			out[base+"_FQDN"] = targetSvc + "." + namespace + ".svc.cluster.local"
		}
		out[base+"_PORT"] = strconv.Itoa(targetPort)
		out[base+"_URL"] = "http://" + targetSvc + ":" + strconv.Itoa(targetPort)
		if headless {
			out[base+"_HEADLESS_HOST"] = headlessServiceName(targetSvc, targetSvc)
		}
	}
	return out
}

func sanitizeEnvPrefix(raw string) string {
	var b strings.Builder
	lastUnderscore := false
	for _, r := range strings.ToUpper(strings.TrimSpace(raw)) {
		switch {
		case (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9'):
			b.WriteRune(r)
			lastUnderscore = false
		case !lastUnderscore && b.Len() > 0:
			b.WriteByte('_')
			lastUnderscore = true
		}
	}
	return strings.Trim(b.String(), "_")
}
