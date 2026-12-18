package infra

import (
	"context"
	"encoding/json"
	"time"

	"github.com/podgents/podgents/server/internal/sqlkit"
)

// Cluster is the externally visible cluster. Credentials and join tokens report only whether they are configured.
type Cluster struct {
	ID                   string                     `json:"id"`
	Name                 string                     `json:"name"`
	Origin               string                     `json:"origin"`
	State                string                     `json:"state"`
	APIServer            string                     `json:"api_server"`
	CACertPEM            string                     `json:"ca_cert_pem,omitempty"`
	CredentialConfigured bool                       `json:"credential_configured"`
	JoinTokenConfigured  bool                       `json:"join_token_configured"`
	KubernetesVersion    string                     `json:"kubernetes_version"`
	Distribution         string                     `json:"distribution"`
	IngressClass         string                     `json:"ingress_class,omitempty"`
	IngressMode          string                     `json:"ingress_mode,omitempty"`
	IngressHTTPPort      *int                       `json:"ingress_http_port,omitempty"`
	IngressHTTPSPort     *int                       `json:"ingress_https_port,omitempty"`
	IngressUpstreams     []string                   `json:"ingress_upstreams,omitempty"`
	CredentialExpiresAt  *time.Time                 `json:"credential_expires_at,omitempty"`
	CredentialState      string                     `json:"credential_state,omitempty"`
	Support              ClusterSupport             `json:"support"`
	Capabilities         map[string]CapabilityCheck `json:"capabilities"`
	Connectivity         Connectivity               `json:"connectivity"`
	LastError            *Failure                   `json:"last_error,omitempty"`
	EnvironmentIDs       []string                   `json:"environment_ids"`
	NodeCount            int                        `json:"node_count"`
	ReadyNodeCount       int                        `json:"ready_node_count"`
	NodesObservedAt      *time.Time                 `json:"nodes_observed_at,omitempty"`
	MachineCount         int                        `json:"machine_count"`
	Nodes                []Node                     `json:"nodes,omitempty"`
	Version              int                        `json:"version"`
	CreatedAt            time.Time                  `json:"created_at"`
	UpdatedAt            time.Time                  `json:"updated_at"`
	DetachedAt           *time.Time                 `json:"detached_at,omitempty"`
	DestroyedAt          *time.Time                 `json:"destroyed_at,omitempty"`
}

// ClusterSupport is the verdict of the cluster version against the current release support matrix.
type ClusterSupport struct {
	State  string `json:"state"`
	Detail string `json:"detail,omitempty"`
}

// Node is a cluster node. ready comes from cluster API observations, machine_daemon_state from machine heartbeats.
type Node struct {
	ID                 string         `json:"id"`
	ClusterID          string         `json:"cluster_id"`
	Name               string         `json:"name"`
	Role               string         `json:"role"`
	State              string         `json:"state"`
	MachineID          *string        `json:"machine_id,omitempty"`
	MachineDaemonState string         `json:"machine_daemon_state"`
	Ready              bool           `json:"ready"`
	Schedulable        bool           `json:"schedulable"`
	KubeletVersion     string         `json:"kubelet_version,omitempty"`
	CPUMillicores      *int           `json:"cpu_millicores,omitempty"`
	MemoryBytes        *int64         `json:"memory_bytes,omitempty"`
	Pods               *int           `json:"pods,omitempty"`
	LastObservedAt     *time.Time     `json:"last_observed_at,omitempty"`
	Observation        map[string]any `json:"observation,omitempty"`
	Version            int            `json:"version"`
	CreatedAt          time.Time      `json:"created_at"`
	UpdatedAt          time.Time      `json:"updated_at"`
	JoinedAt           *time.Time     `json:"joined_at,omitempty"`
	DrainedAt          *time.Time     `json:"drained_at,omitempty"`
	RemovedAt          *time.Time     `json:"removed_at,omitempty"`
}

// AdoptInput is a request to adopt an existing cluster. Credential is write-only.
type AdoptInput struct {
	Name         string `json:"name"`
	APIServer    string `json:"api_server"`
	CACertPEM    string `json:"ca_cert_pem"`
	Credential   string `json:"credential"`
	IngressClass string `json:"ingress_class"`
}

// PrecheckMachine is a machine participating in a self-built cluster.
type PrecheckMachine struct {
	MachineID string `json:"machine_id"`
	Role      string `json:"role"`
}

// PrecheckInput is the precheck request for creating a cluster.
type PrecheckInput struct {
	Machines          []PrecheckMachine `json:"machines"`
	Distribution      string            `json:"distribution"`
	KubernetesVersion string            `json:"kubernetes_version"`
	PodCIDR           string            `json:"pod_cidr"`
	ServiceCIDR       string            `json:"service_cidr"`
	IngressClass      string            `json:"ingress_class"`
	IngressMode       string            `json:"ingress_mode"`
	IngressHTTPPort   int               `json:"ingress_http_port"`
	IngressHTTPSPort  int               `json:"ingress_https_port"`
	Mirror            string            `json:"mirror"`
}

// CreateClusterInput creates a cluster from a passed precheck.
type CreateClusterInput struct {
	Name       string `json:"name"`
	PrecheckID string `json:"precheck_id"`
	APIServer  string `json:"api_server"`
}

// PrecheckResult snapshots the precheck operation and support matrix.
type PrecheckResult struct {
	Operation Operation         `json:"operation"`
	Support   SupportMatrix     `json:"support"`
	Machines  []PrecheckMachine `json:"machines"`
	Plan      map[string]any    `json:"plan"`
}

// AdoptionResult is the outcome of an adoption attempt.
type AdoptionResult struct {
	Cluster   Cluster   `json:"cluster"`
	Operation Operation `json:"operation"`
}

const clusterSelectBase = `
	SELECT c.id, c.name, c.origin, c.state, c.api_server, coalesce(c.ca_cert_pem, ''),
	       c.kubernetes_version, c.distribution, c.ingress_class,
	       c.ingress_mode, c.ingress_http_port, c.ingress_https_port, c.ingress_upstreams,
	       c.credential_expires_at,
	       c.capabilities, c.connectivity, c.last_error,
	       (s.id IS NOT NULL) AS credential_configured,
	       (j.id IS NOT NULL) AS join_token_configured,
	       c.created_at, c.updated_at, c.detached_at, c.destroyed_at, c.version,
	       (SELECT max(n.last_observed_at) FROM cluster_nodes n
	         WHERE n.cluster_id = c.id AND n.state <> 'removed') AS nodes_observed_at,
	       coalesce((SELECT count(*) FROM cluster_nodes n WHERE n.cluster_id = c.id AND n.state <> 'removed'), 0) AS node_count,
	       coalesce((SELECT count(*) FROM cluster_nodes n WHERE n.cluster_id = c.id AND n.state <> 'removed' AND n.ready), 0) AS ready_node_count,
	       coalesce((SELECT count(*) FROM cluster_nodes n WHERE n.cluster_id = c.id AND n.machine_id IS NOT NULL AND n.state <> 'removed'), 0) AS machine_count
	FROM clusters c
	LEFT JOIN secrets s ON s.id = c.credential_secret_id AND s.cleared_at IS NULL
	LEFT JOIN secrets j ON j.id = c.join_token_secret_id AND j.cleared_at IS NULL`

// ListClusters returns the workspace's clusters, including detached and destroyed history.
func (s *Service) ListClusters(ctx context.Context, workspaceID string) ([]Cluster, error) {
	out, err := sqlkit.QueryAll(ctx, s.pool, clusterSelectBase+`
		WHERE c.workspace_id = $1
		ORDER BY c.created_at DESC`, s.scanCluster, workspaceID)
	if err != nil {
		return nil, mapTxError(err)
	}
	environmentIDs, err := s.clusterEnvironmentMap(ctx, workspaceID)
	if err != nil {
		return nil, err
	}
	for index := range out {
		if ids, ok := environmentIDs[out[index].ID]; ok {
			out[index].EnvironmentIDs = ids
		}
	}
	return out, nil
}

// clusterEnvironmentMap returns cluster_id -> environment ID list.
func (s *Service) clusterEnvironmentMap(ctx context.Context, workspaceID string) (map[string][]string, error) {
	out, err := sqlkit.QueryGrouped(ctx, s.pool, `
		SELECT ec.cluster_id, e.id
		FROM environment_clusters ec JOIN environments e ON e.id = ec.environment_id
		WHERE ec.workspace_id = $1 AND ec.state = 'active'
		ORDER BY e.created_at`,
		func(sc sqlkit.Scanner) (string, string, error) {
			var clusterID, environmentID string
			err := sc.Scan(&clusterID, &environmentID)
			return clusterID, environmentID, err
		}, workspaceID)
	if err != nil {
		return nil, errUnavailable("")
	}
	return out, nil
}

// GetCluster returns cluster details, including nodes.
func (s *Service) GetCluster(ctx context.Context, workspaceID, clusterID string) (Cluster, error) {
	if !isUUID(clusterID) {
		return Cluster{}, errInvalid("cluster_id", "")
	}
	cluster, err := sqlkit.QueryOneOrNotFound(ctx, s.pool, errNotFound(), clusterSelectBase+`
		WHERE c.workspace_id = $1 AND c.id = $2`, s.scanCluster, workspaceID, clusterID)
	if err != nil {
		return Cluster{}, mapTxError(err)
	}
	cluster.EnvironmentIDs, _ = s.clusterEnvironmentIDs(ctx, workspaceID, cluster.ID)
	nodes, err := s.ListNodes(ctx, workspaceID, clusterID)
	if err != nil {
		return Cluster{}, err
	}
	cluster.Nodes = nodes
	return cluster, nil
}

func (s *Service) scanCluster(row sqlkit.Scanner) (Cluster, error) {
	var cluster Cluster
	var capabilities, connectivity, failure, upstreams []byte
	var detachedAt, destroyedAt, nodesObservedAt, credExpiresAt *time.Time
	if err := row.Scan(&cluster.ID, &cluster.Name, &cluster.Origin, &cluster.State, &cluster.APIServer,
		&cluster.CACertPEM, &cluster.KubernetesVersion, &cluster.Distribution, &cluster.IngressClass,
		&cluster.IngressMode, &cluster.IngressHTTPPort, &cluster.IngressHTTPSPort, &upstreams,
		&credExpiresAt,
		&capabilities, &connectivity, &failure, &cluster.CredentialConfigured, &cluster.JoinTokenConfigured,
		&cluster.CreatedAt, &cluster.UpdatedAt, &detachedAt, &destroyedAt, &cluster.Version,
		&nodesObservedAt, &cluster.NodeCount, &cluster.ReadyNodeCount, &cluster.MachineCount); err != nil {
		return Cluster{}, err
	}
	if len(upstreams) > 0 && string(upstreams) != "null" {
		_ = json.Unmarshal(upstreams, &cluster.IngressUpstreams)
	}
	cluster.CredentialExpiresAt = utcPointer(credExpiresAt)
	cluster.CredentialState = deriveCredentialState(cluster.CredentialConfigured, cluster.CredentialExpiresAt, s.now())
	cluster.Capabilities = map[string]CapabilityCheck{}
	if value, ok := unmarshalAny(capabilities).(map[string]any); ok {
		for name, raw := range value {
			entry, _ := raw.(map[string]any)
			check := CapabilityCheck{Name: name}
			if state, ok := entry["state"].(string); ok {
				check.State = state
			}
			if detail, ok := entry["detail"].(string); ok {
				check.Detail = detail
			}
			if required, ok := entry["required"].(bool); ok {
				check.Required = required
			}
			cluster.Capabilities[name] = check
		}
	}
	cluster.Connectivity = s.staleConnectivity(decodeConnectivity(connectivity))
	if len(failure) > 0 && string(failure) != "null" {
		var value Failure
		if err := unmarshalFailure(failure, &value); err == nil {
			cluster.LastError = &value
		}
	}
	cluster.CreatedAt = cluster.CreatedAt.UTC()
	cluster.UpdatedAt = cluster.UpdatedAt.UTC()
	cluster.DetachedAt = utcPointer(detachedAt)
	cluster.DestroyedAt = utcPointer(destroyedAt)
	cluster.NodesObservedAt = utcPointer(nodesObservedAt)
	cluster.EnvironmentIDs = []string{}
	cluster.Support = ClusterSupport{State: "unknown"}
	if cluster.KubernetesVersion != "" {
		minor := parseMinor(cluster.KubernetesVersion)
		if minor >= s.opts.KubernetesMinMinor && minor <= s.opts.KubernetesMaxMinor {
			cluster.Support = ClusterSupport{State: "supported", Detail: "在支持范围内"}
		} else {
			cluster.Support = ClusterSupport{State: "unsupported", Detail: "超出支持范围"}
		}
	}
	return cluster, nil
}

func decodeConnectivity(payload []byte) Connectivity {
	connectivity := Connectivity{State: "unknown"}
	if len(payload) == 0 {
		return connectivity
	}
	value, ok := unmarshalAny(payload).(map[string]any)
	if !ok {
		return connectivity
	}
	if state, ok := value["state"].(string); ok && state != "" {
		connectivity.State = state
	}
	connectivity.Category, _ = value["category"].(string)
	connectivity.Detail, _ = value["detail"].(string)
	if status, ok := value["http_status"].(float64); ok {
		connectivity.HTTPStatus = int(status)
	}
	if checkedAt, ok := value["checked_at"].(string); ok {
		if parsed, err := time.Parse(time.RFC3339Nano, checkedAt); err == nil {
			utc := parsed.UTC()
			connectivity.CheckedAt = &utc
		}
	}
	return connectivity
}

func (s *Service) clusterEnvironmentIDs(ctx context.Context, workspaceID, clusterID string) ([]string, error) {
	return sqlkit.QueryScalars[string](ctx, s.pool, `
		SELECT e.id FROM environment_clusters ec JOIN environments e ON e.id = ec.environment_id
		WHERE ec.workspace_id = $1 AND ec.cluster_id = $2 AND ec.state = 'active'
		ORDER BY e.created_at`, workspaceID, clusterID)
}
