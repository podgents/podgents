package infra

import (
	"context"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"errors"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/server/internal/audit"
)

// Cluster is the externally visible cluster. Credentials and join tokens report only whether they are configured; plaintext is never returned.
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
	IngressClass         string                     `json:"ingress_class,omitempty"` // IngressClass used for ingress; empty means the cluster default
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
	// NodesObservedAt is when the cluster API last reported these nodes; older values are history,
	// not the cluster's current readiness.
	NodesObservedAt *time.Time `json:"nodes_observed_at,omitempty"`
	MachineCount    int        `json:"machine_count"`
	Nodes           []Node     `json:"nodes,omitempty"`
	Version         int        `json:"version"`
	CreatedAt       time.Time  `json:"created_at"`
	UpdatedAt       time.Time  `json:"updated_at"`
	DetachedAt      *time.Time `json:"detached_at,omitempty"`
	DestroyedAt     *time.Time `json:"destroyed_at,omitempty"`
}

// ClusterSupport is the verdict of the cluster version against the current release support matrix.
type ClusterSupport struct {
	State  string `json:"state"`
	Detail string `json:"detail,omitempty"`
}

// Node is a cluster node. ready comes from cluster API observations, machine_daemon_state from machine heartbeats; the two are independent.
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
// IngressClass is optional: when empty, ingress omits the class and the cluster's default controller takes over.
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
//
// APIServer is the optional address the control plane uses to reach the cluster API: host, host:port, or https://host[:port].
// When omitted, the installer reports all non-loopback IPv4 addresses as candidates and the control plane picks one after authenticating each.
// On multi-NIC or cloud hosts the first address may be unreachable from the control plane; specifying it avoids an unusable cluster after install.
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

// AdoptionResult is the outcome of an adoption attempt; records and the failed stage are kept even on failure so it can be retried.
type AdoptionResult struct {
	Cluster   Cluster   `json:"cluster"`
	Operation Operation `json:"operation"`
}

const clusterColumns = `
	c.id, c.name, c.origin, c.state, c.api_server, coalesce(c.ca_cert_pem, ''),
	c.kubernetes_version, c.distribution, c.ingress_class,
	c.ingress_mode, c.ingress_http_port, c.ingress_https_port, c.ingress_upstreams,
	c.credential_expires_at,
	c.capabilities, c.connectivity, c.last_error,
	(s.id IS NOT NULL) AS credential_configured,
	(j.id IS NOT NULL) AS join_token_configured,
	c.created_at, c.updated_at, c.detached_at, c.destroyed_at, c.version,
	(SELECT max(n.last_observed_at) FROM cluster_nodes n
	  WHERE n.cluster_id = c.id AND n.state <> 'removed') AS nodes_observed_at`

// ListClusters returns the workspace's clusters, including detached and destroyed history. Any member may read.
func (s *Service) ListClusters(ctx context.Context, workspaceID string) ([]Cluster, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT `+clusterColumns+`,
		       coalesce((SELECT count(*) FROM cluster_nodes n WHERE n.cluster_id = c.id AND n.state <> 'removed'), 0) AS node_count,
		       coalesce((SELECT count(*) FROM cluster_nodes n WHERE n.cluster_id = c.id AND n.state <> 'removed' AND n.ready), 0) AS ready_node_count,
		       coalesce((SELECT count(*) FROM cluster_nodes n WHERE n.cluster_id = c.id AND n.machine_id IS NOT NULL AND n.state <> 'removed'), 0) AS machine_count
		FROM clusters c
		LEFT JOIN secrets s ON s.id = c.credential_secret_id AND s.cleared_at IS NULL
		LEFT JOIN secrets j ON j.id = c.join_token_secret_id AND j.cleared_at IS NULL
		WHERE c.workspace_id = $1
		ORDER BY c.created_at DESC`, workspaceID)
	if err != nil {
		return nil, errUnavailable("")
	}
	defer rows.Close()
	out := make([]Cluster, 0)
	for rows.Next() {
		cluster, err := s.scanCluster(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, cluster)
	}
	if err := rows.Err(); err != nil {
		return nil, errUnavailable("")
	}
	// Fetch all cluster environment mappings in one query instead of per cluster.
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

// clusterEnvironmentMap returns cluster_id → environment ID list.
func (s *Service) clusterEnvironmentMap(ctx context.Context, workspaceID string) (map[string][]string, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT ec.cluster_id, e.id
		FROM environment_clusters ec JOIN environments e ON e.id = ec.environment_id
		WHERE ec.workspace_id = $1 AND ec.state = 'active'
		ORDER BY e.created_at`, workspaceID)
	if err != nil {
		return nil, errUnavailable("")
	}
	defer rows.Close()
	out := map[string][]string{}
	for rows.Next() {
		var clusterID, environmentID string
		if err := rows.Scan(&clusterID, &environmentID); err != nil {
			return nil, errUnavailable("")
		}
		out[clusterID] = append(out[clusterID], environmentID)
	}
	if err := rows.Err(); err != nil {
		return nil, errUnavailable("")
	}
	return out, nil
}

// GetCluster returns cluster details, including nodes.
func (s *Service) GetCluster(ctx context.Context, workspaceID, clusterID string) (Cluster, error) {
	if !isUUID(clusterID) {
		return Cluster{}, errInvalid("cluster_id", "")
	}
	row := s.pool.QueryRow(ctx, `
		SELECT `+clusterColumns+`,
		       coalesce((SELECT count(*) FROM cluster_nodes n WHERE n.cluster_id = c.id AND n.state <> 'removed'), 0) AS node_count,
		       coalesce((SELECT count(*) FROM cluster_nodes n WHERE n.cluster_id = c.id AND n.state <> 'removed' AND n.ready), 0) AS ready_node_count,
		       coalesce((SELECT count(*) FROM cluster_nodes n WHERE n.cluster_id = c.id AND n.machine_id IS NOT NULL AND n.state <> 'removed'), 0) AS machine_count
		FROM clusters c
		LEFT JOIN secrets s ON s.id = c.credential_secret_id AND s.cleared_at IS NULL
		LEFT JOIN secrets j ON j.id = c.join_token_secret_id AND j.cleared_at IS NULL
		WHERE c.workspace_id = $1 AND c.id = $2`, workspaceID, clusterID)
	cluster, err := s.scanCluster(row)
	if err != nil {
		return Cluster{}, err
	}
	cluster.EnvironmentIDs, _ = s.clusterEnvironmentIDs(ctx, workspaceID, cluster.ID)
	nodes, err := s.ListNodes(ctx, workspaceID, clusterID)
	if err != nil {
		return Cluster{}, err
	}
	cluster.Nodes = nodes
	return cluster, nil
}

type rowScanner interface {
	Scan(dest ...any) error
}

func (s *Service) scanCluster(row rowScanner) (Cluster, error) {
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
		if errors.Is(err, pgx.ErrNoRows) {
			return Cluster{}, errNotFound()
		}
		return Cluster{}, errUnavailable("")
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
	rows, err := s.pool.Query(ctx, `
		SELECT e.id FROM environment_clusters ec JOIN environments e ON e.id = ec.environment_id
		WHERE ec.workspace_id = $1 AND ec.cluster_id = $2 AND ec.state = 'active'
		ORDER BY e.created_at`, workspaceID, clusterID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]string, 0)
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out = append(out, id)
	}
	return out, rows.Err()
}

// validateAPIServer validates the cluster endpoint: must be https; plaintext http is allowed only for loopback (local dev and tests).
func (s *Service) validateAPIServer(raw string) (string, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", errInvalid("api_server", "required")
	}
	parsed, err := url.Parse(trimmed)
	if err != nil || parsed.Host == "" {
		return "", errInvalid("api_server", "invalid_url")
	}
	if parsed.User != nil {
		return "", errInvalid("api_server", "must_not_embed_credentials")
	}
	switch parsed.Scheme {
	case "https":
	case "http":
		host := parsed.Hostname()
		if host != "127.0.0.1" && host != "::1" && host != "localhost" {
			return "", errInvalid("api_server", "plaintext_not_allowed")
		}
	default:
		return "", errInvalid("api_server", "scheme_not_supported")
	}
	return strings.TrimRight(trimmed, "/"), nil
}

// AdoptCluster adopts an existing cluster: stores the credential encrypted, then verifies connectivity, identity, version, and capabilities.
//
// Adoption does not reinstall nodes or overwrite existing workloads: it only runs read-only checks, keeping records and the failed stage on failure.
func (s *Service) AdoptCluster(ctx context.Context, workspaceID, actorID string, in AdoptInput, meta RequestMeta) (AdoptionResult, error) {
	name, err := normalizeClusterName(in.Name)
	if err != nil {
		return AdoptionResult{}, err
	}
	apiServer, err := s.validateAPIServer(in.APIServer)
	if err != nil {
		return AdoptionResult{}, err
	}
	credential := strings.TrimSpace(in.Credential)
	if credential == "" {
		return AdoptionResult{}, errInvalid("credential", "required")
	}
	if len(credential) > 8192 {
		return AdoptionResult{}, errInvalid("credential", "too_long")
	}
	caPEM := strings.TrimSpace(in.CACertPEM)
	if len(caPEM) > 1<<20 {
		return AdoptionResult{}, errInvalid("ca_cert_pem", "too_long")
	}
	ingressClass := strings.TrimSpace(in.IngressClass)
	if ingressClass != "" && (len(ingressClass) > 63 || !dnsLabelPattern.MatchString(ingressClass)) {
		return AdoptionResult{}, errInvalid("ingress_class", "must_be_dns1123_label")
	}
	if s.vault == nil {
		return AdoptionResult{}, errSecretUnavailable()
	}

	now := s.now()
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return AdoptionResult{}, errUnavailable("")
	}
	defer func() { _ = tx.Rollback(ctx) }()

	secretID, err := s.storeSecretTx(ctx, tx, workspaceID, "infra.cluster_credential", name, credential)
	if err != nil {
		return AdoptionResult{}, err
	}
	credExpiresAt := parseJWTCredentialExpiry(credential)
	var clusterID string
	err = tx.QueryRow(ctx, `
		INSERT INTO clusters (workspace_id, name, origin, state, api_server, ca_cert_pem,
		                      credential_secret_id, credential_expires_at, ingress_class, created_by, updated_at)
		VALUES ($1,$2,'adopted','pending',$3,NULLIF($4,''),$5,$6,$7,$8,$9)
		RETURNING id`,
		workspaceID, name, apiServer, caPEM, secretID, credExpiresAt, ingressClass, actorID, now).Scan(&clusterID)
	if err != nil {
		if isUniqueViolation(err) {
			return AdoptionResult{}, errConflict("cluster_name_taken", map[string]any{"name": name})
		}
		return AdoptionResult{}, errUnavailable("")
	}
	steps := []stepSpec{
		{Name: "connect"},
		{Name: "identity"},
		{Name: "version"},
		{Name: "capabilities"},
		{Name: "nodes"},
	}
	operationID, err := s.createOperation(ctx, tx, workspaceID, actorID, operationSpec{
		Kind:      "cluster.adopt",
		State:     v1.InfraOpRunning,
		ClusterID: clusterID,
		Target:    map[string]any{"api_server": apiServer, "origin": "adopted", "note": "只读核验；不重装节点，不覆盖已有工作负载"},
		Steps:     steps,
	}, meta)
	if err != nil {
		return AdoptionResult{}, errUnavailable("")
	}
	if err := tx.Commit(ctx); err != nil {
		return AdoptionResult{}, errUnavailable("")
	}
	if s.alertProvisioner != nil {
		_ = s.alertProvisioner(ctx, workspaceID, "cluster", clusterID, name, actorID)
	}

	s.recordAdoption(ctx, workspaceID, clusterID, actorID, operationID, apiServer, caPEM, credential)

	cluster, err := s.GetCluster(ctx, workspaceID, clusterID)
	if err != nil {
		return AdoptionResult{}, err
	}
	operation, err := s.GetOperation(ctx, workspaceID, operationID)
	if err != nil {
		return AdoptionResult{}, err
	}
	return AdoptionResult{Cluster: cluster, Operation: operation}, nil
}

// recordAdoption runs read-only checks and writes the results to the cluster, operation steps, and logs.
func (s *Service) recordAdoption(ctx context.Context, workspaceID, clusterID, actorID, operationID, apiServer, caPEM, credential string) {
	probeCtx, cancel := context.WithTimeout(ctx, s.opts.VerifyTimeout*2)
	defer cancel()
	result := s.probe.probe(probeCtx, probeInput{
		APIServer: apiServer,
		CACertPEM: caPEM,
		Token:     credential,
		MinMinor:  s.opts.KubernetesMinMinor,
		MaxMinor:  s.opts.KubernetesMaxMinor,
	}, s.now())

	now := s.now()
	state := v1.ClusterReady
	switch {
	case result.Failure != nil:
		switch result.Failure.Category {
		case "connect_failed":
			state = v1.ClusterUnreachable
		default:
			state = v1.ClusterFailed
		}
	case result.Connectivity.Category == "cluster_fault" || result.Degraded:
		state = v1.ClusterDegraded
	}

	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return
	}
	defer func() { _ = tx.Rollback(ctx) }()

	// Step results follow the failed stage: steps before it succeed, it fails, and later steps are skipped.
	stageOrder := []string{"connect", "identity", "version", "capabilities", "nodes"}
	failedStage := ""
	if result.Failure != nil {
		failedStage = result.Failure.Stage
	}
	for index, name := range stageOrder {
		stepState := "succeeded"
		switch {
		case failedStage == "":
			stepState = "succeeded"
		case name == failedStage:
			stepState = "failed"
		case index > indexOf(stageOrder, failedStage):
			stepState = "skipped"
		default:
			stepState = "succeeded"
		}
		detail := adoptionStepDetail(name, result)
		stepResult := map[string]any{}
		if name == "nodes" {
			stepResult["nodes"] = result.Nodes
		}
		if name == "version" {
			stepResult["version"] = result.Version
			stepResult["distribution"] = result.Distribution
		}
		if name == "capabilities" {
			stepResult["capabilities"] = result.Capabilities
		}
		var failurePayload []byte
		if stepState == "failed" && result.Failure != nil {
			failurePayload = marshaled(*result.Failure)
			if result.Failure.Category == "connect_failed" {
				failurePayload = marshaled(Failure{Stage: name, Code: "connect_failed", Message: result.Failure.Message, Category: "connect_failed", At: now})
			}
		}
		if _, err := tx.Exec(ctx, `
			UPDATE infra_operation_steps
			SET state = $3, result = $4, error = $5, finished_at = $6, updated_at = $6
			WHERE operation_id = $1 AND name = $2`,
			operationID, name, stepState, marshaled(stepResult), nullableJSON(failurePayload), now); err != nil {
			return
		}
		level := "info"
		if stepState == "failed" {
			level = "error"
		}
		if err := s.appendLogTx(ctx, tx, operationID, level, name, detail, map[string]any{"state": stepState}); err != nil {
			return
		}
	}
	if result.Failure != nil {
		if _, err := tx.Exec(ctx, `UPDATE infra_operations SET error = $2 WHERE id = $1`,
			operationID, marshaled(*result.Failure)); err != nil {
			return
		}
	}
	if _, err := tx.Exec(ctx, `
		UPDATE clusters SET kubernetes_version = $2, distribution = $3, capabilities = $4,
		       connectivity = $5, last_error = $6, updated_at = $7, version = version + 1
		WHERE workspace_id = $1 AND id = $8`,
		workspaceID, result.Version, result.Distribution, marshaled(result.Capabilities),
		marshaled(connectivityPayload(result.Connectivity)), nullableJSON(failurePayloadOf(result.Failure)),
		now, clusterID); err != nil {
		return
	}
	if _, err := s.refreshOperation(ctx, tx, operationID); err != nil {
		return
	}
	// Set cluster state from the probe result; clusters being detached or destroyed are not overwritten.
	if _, err := tx.Exec(ctx, `
		UPDATE clusters SET state = $2, updated_at = $3, version = version + 1
		WHERE workspace_id = $1 AND id = $4 AND state IN ('pending', 'failed', 'ready', 'degraded', 'unreachable')`,
		workspaceID, string(state), now, clusterID); err != nil {
		return
	}
	if err := s.upsertObservedNodes(ctx, tx, workspaceID, clusterID, result.Nodes, now); err != nil {
		return
	}
	if err := s.appendLogTx(ctx, tx, operationID, map[bool]string{true: "error", false: "info"}[result.Failure != nil],
		"summary", adoptionSummary(state, result), map[string]any{"state": string(state)}); err != nil {
		return
	}
	if err := audit.Write(ctx, tx, audit.Entry{
		WorkspaceID: workspaceID, ActorKind: "user", ActorID: actorID,
		Action: "infra.cluster.adopt", TargetKind: "cluster", TargetID: clusterID,
		Details: map[string]any{"state": string(state), "category": connectivityCategory(result)},
	}); err != nil {
		return
	}
	_ = tx.Commit(ctx)
}

func adoptionStepDetail(name string, result probeResult) string {
	switch name {
	case "connect":
		if result.Connectivity.State == "reachable" {
			return "集群 API 连接成功"
		}
		return "集群 API 连接失败：" + result.Connectivity.Detail
	case "identity":
		if result.Failure != nil && result.Failure.Category == "auth_failed" {
			return "集群身份校验失败"
		}
		return "集群身份校验通过"
	case "version":
		if result.Version == "" {
			return "未能读取集群版本"
		}
		return "集群版本 " + result.Version + "（" + result.Distribution + "）"
	case "capabilities":
		missing := 0
		for _, check := range result.Capabilities {
			if check.Required && check.State != "granted" {
				missing++
			}
		}
		if missing > 0 {
			return "缺少或无法确认必需能力"
		}
		return "必需能力检查通过"
	case "nodes":
		ready := 0
		for _, node := range result.Nodes {
			if node.Ready {
				ready++
			}
		}
		return "已观测节点：就绪 " + itoa(ready) + "/" + itoa(len(result.Nodes))
	}
	return ""
}

func adoptionSummary(state v1.ClusterState, result probeResult) string {
	switch state {
	case v1.ClusterUnreachable:
		return "纳管失败：无法连接集群 API，已保留记录可重试"
	case v1.ClusterFailed:
		if result.Failure != nil && result.Failure.Category == "auth_failed" {
			return "纳管失败：集群身份校验未通过，已保留记录可重试"
		}
		if result.Failure != nil {
			return "纳管失败：" + result.Failure.Message
		}
		return "纳管失败"
	case v1.ClusterDegraded:
		return "已纳管，但集群存在故障：" + result.Connectivity.Detail
	default:
		return "纳管完成"
	}
}

func connectivityCategory(result probeResult) string {
	if result.Failure != nil {
		return result.Failure.Category
	}
	return result.Connectivity.Category
}

func connectivityPayload(connectivity Connectivity) map[string]any {
	payload := map[string]any{"state": connectivity.State}
	if connectivity.Category != "" {
		payload["category"] = connectivity.Category
	}
	if connectivity.Detail != "" {
		payload["detail"] = connectivity.Detail
	}
	if connectivity.HTTPStatus != 0 {
		payload["http_status"] = connectivity.HTTPStatus
	}
	if connectivity.CheckedAt != nil {
		payload["checked_at"] = connectivity.CheckedAt.Format(time.RFC3339Nano)
	}
	return payload
}

func failurePayloadOf(failure *Failure) []byte {
	if failure == nil {
		return nil
	}
	return marshaled(failure)
}

func indexOf(values []string, target string) int {
	for index, value := range values {
		if value == target {
			return index
		}
	}
	return len(values)
}

func itoa(value int) string { return strconv.Itoa(value) }

// upsertObservedNodes updates nodes from cluster observations and reconciles nodes that disappeared from the cluster API.
func (s *Service) upsertObservedNodes(ctx context.Context, tx pgx.Tx, workspaceID, clusterID string, nodes []NodeObservation, now time.Time) error {
	observedNames := make([]string, 0, len(nodes))
	for _, node := range nodes {
		name := strings.TrimSpace(node.Name)
		if name == "" {
			continue
		}
		observedNames = append(observedNames, name)
		if _, err := tx.Exec(ctx, `
			INSERT INTO cluster_nodes (
				workspace_id, cluster_id, name, role, state, ready, schedulable,
				kubelet_version, cpu_millicores, memory_bytes, pods, last_observed_at, observation, updated_at
			) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$12)
			ON CONFLICT (cluster_id, name) DO UPDATE SET
				role = EXCLUDED.role,
				ready = EXCLUDED.ready,
				schedulable = EXCLUDED.schedulable,
				kubelet_version = EXCLUDED.kubelet_version,
				cpu_millicores = EXCLUDED.cpu_millicores,
				memory_bytes = EXCLUDED.memory_bytes,
				pods = COALESCE(EXCLUDED.pods, cluster_nodes.pods),
				last_observed_at = EXCLUDED.last_observed_at,
				observation = EXCLUDED.observation,
				state = CASE
					WHEN cluster_nodes.state IN ('draining', 'drained', 'drain_failed', 'removing', 'removed')
					THEN cluster_nodes.state
					WHEN EXCLUDED.ready THEN 'ready'
					ELSE 'not_ready'
				END,
				updated_at = EXCLUDED.updated_at,
				version = cluster_nodes.version + 1`,
			workspaceID, clusterID, name, node.Role,
			map[bool]string{true: "ready", false: "not_ready"}[node.Ready],
			node.Ready, node.Schedulable, node.KubeletVersion, node.CPUMillicores, node.MemoryBytes, node.PodCount,
			now, marshaled(map[string]any{"source": "cluster_api", "role": node.Role})); err != nil {
			return errUnavailable("")
		}
	}
	if len(observedNames) > 0 {
		// Reconcile previously observed nodes that are no longer reported by the Kubernetes API.
		if _, err := tx.Exec(ctx, `
			UPDATE cluster_nodes
			SET state = 'removed', ready = false, machine_id = NULL,
			    removed_at = coalesce(removed_at, $3), updated_at = $3, version = version + 1
			WHERE workspace_id = $1 AND cluster_id = $2
			  AND state NOT IN ('joining', 'removing', 'removed')
			  AND last_observed_at IS NOT NULL
			  AND NOT (name = ANY($4))`,
			workspaceID, clusterID, now, observedNames); err != nil {
			return errUnavailable("")
		}
	}
	return nil
}

// ReconnectCluster re-verifies connectivity, identity, and capabilities, and refreshes node observations.
func (s *Service) ReconnectCluster(ctx context.Context, workspaceID, clusterID, actorID string, meta RequestMeta) (Cluster, error) {
	cluster, err := s.GetCluster(ctx, workspaceID, clusterID)
	if err != nil {
		return Cluster{}, err
	}
	if cluster.State == string(v1.ClusterDetached) || cluster.State == string(v1.ClusterDestroyed) {
		return Cluster{}, errConflict("cluster_not_active", map[string]any{"state": cluster.State})
	}
	credential, err := s.openSecret(ctx, workspaceID, s.credentialSecretID(ctx, workspaceID, clusterID))
	if err != nil {
		return Cluster{}, err
	}
	probeCtx, cancel := context.WithTimeout(ctx, s.opts.VerifyTimeout*2)
	defer cancel()
	result := s.probe.probe(probeCtx, probeInput{
		APIServer: cluster.APIServer, CACertPEM: cluster.CACertPEM, Token: credential,
		MinMinor: s.opts.KubernetesMinMinor, MaxMinor: s.opts.KubernetesMaxMinor,
		Created: cluster.Origin == "created",
	}, s.now())
	now := s.now()
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return Cluster{}, errUnavailable("")
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if _, err := tx.Exec(ctx, `
		UPDATE clusters SET kubernetes_version = $2, distribution = $3, capabilities = $4,
		       connectivity = $5, last_error = $6, updated_at = $7, version = version + 1
		WHERE workspace_id = $1 AND id = $8`,
		workspaceID, result.Version, result.Distribution, marshaled(result.Capabilities),
		marshaled(connectivityPayload(result.Connectivity)), nullableJSON(failurePayloadOf(result.Failure)),
		now, clusterID); err != nil {
		return Cluster{}, errUnavailable("")
	}
	next := v1.ClusterReady
	switch {
	case result.Failure != nil && result.Failure.Category == "connect_failed":
		next = v1.ClusterUnreachable
	case result.Failure != nil:
		next = v1.ClusterFailed
	case result.Degraded || result.Connectivity.Category == "cluster_fault":
		next = v1.ClusterDegraded
	}
	if _, err := tx.Exec(ctx, `
		UPDATE clusters SET state = $2, updated_at = $3, version = version + 1
		WHERE workspace_id = $1 AND id = $4 AND state IN ('pending', 'ready', 'degraded', 'unreachable', 'failed')`,
		workspaceID, string(next), now, clusterID); err != nil {
		return Cluster{}, errUnavailable("")
	}
	if result.Failure == nil {
		if err := s.upsertObservedNodes(ctx, tx, workspaceID, clusterID, result.Nodes, now); err != nil {
			return Cluster{}, err
		}
	}
	if err := audit.Write(ctx, tx, audit.Entry{
		WorkspaceID: workspaceID, ActorKind: "user", ActorID: actorID,
		Action: "infra.cluster.connectivity_check", TargetKind: "cluster", TargetID: clusterID,
		RequestID: meta.RequestID, TraceID: meta.TraceID,
		Details: map[string]any{"state": string(next), "category": connectivityCategory(result)},
	}); err != nil {
		return Cluster{}, errUnavailable("")
	}
	if err := tx.Commit(ctx); err != nil {
		return Cluster{}, errUnavailable("")
	}
	return s.GetCluster(ctx, workspaceID, clusterID)
}

func (s *Service) credentialSecretID(ctx context.Context, workspaceID, clusterID string) string {
	var secretID string
	_ = s.pool.QueryRow(ctx, `
		SELECT coalesce(credential_secret_id::text, '') FROM clusters
		WHERE workspace_id = $1 AND id = $2`, workspaceID, clusterID).Scan(&secretID)
	return secretID
}

// RotateCredentialInput is an explicit credential/trust material update.
// An empty CACertPEM rotates only the token; a non-empty one also submits a new cluster CA (to restore auth after a cluster reinstall).
type RotateCredentialInput struct {
	Credential string
	CACertPEM  string
}

// RotateClusterCredential explicitly updates a cluster's credential and optional CA, verifying authentication before writing.
//
// Network probing runs outside the database transaction so row locks are never held across remote API calls.
func (s *Service) RotateClusterCredential(ctx context.Context, workspaceID, clusterID, actorID string,
	in RotateCredentialInput, meta RequestMeta) (Cluster, error) {
	credential := strings.TrimSpace(in.Credential)
	if credential == "" {
		return Cluster{}, errInvalid("credential", "required")
	}
	if !isUUID(clusterID) {
		return Cluster{}, errInvalid("cluster_id", "")
	}
	caPEM, err := normalizeClusterCACert(in.CACertPEM)
	if err != nil {
		return Cluster{}, err
	}
	var origin, currentCA, apiServer string
	if err := s.pool.QueryRow(ctx, `
		SELECT origin, coalesce(ca_cert_pem, ''), api_server
		FROM clusters
		WHERE workspace_id = $1 AND id = $2 AND detached_at IS NULL AND destroyed_at IS NULL`,
		workspaceID, clusterID).Scan(&origin, &currentCA, &apiServer); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return Cluster{}, errNotFound()
		}
		return Cluster{}, errUnavailable("")
	}
	nextCA := currentCA
	if caPEM != "" {
		nextCA = caPEM
	}
	// Authentication checks run outside any DB transaction using the new credential in memory only.
	probeCtx, cancel := context.WithTimeout(ctx, s.opts.VerifyTimeout*2)
	defer cancel()
	result := s.probe.probe(probeCtx, probeInput{
		APIServer: apiServer, CACertPEM: nextCA, Token: credential,
		MinMinor: s.opts.KubernetesMinMinor, MaxMinor: s.opts.KubernetesMaxMinor,
		Created: origin == "created",
	}, s.now())
	if result.Failure != nil {
		details := map[string]any{
			"reason": "credential_not_verified", "probe_code": result.Failure.Code,
			"probe_category": result.Failure.Category,
			"detail":         "新凭据/CA 未通过认证核验，旧凭据与集群关联保持不变：" + result.Failure.Message,
			"ca_updated":     false,
		}
		if spec, ok := v1.Spec(v1.ErrorCode(result.Failure.Code)); ok {
			details["probe_retryable"] = spec.Retryable
		}
		return Cluster{}, v1.NewAPIError(v1.ErrPrecondition, details)
	}

	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return Cluster{}, errUnavailable("")
	}
	defer func() { _ = tx.Rollback(ctx) }()
	var currentSecret string
	if err := tx.QueryRow(ctx, `
		SELECT coalesce(credential_secret_id::text, '')
		FROM clusters
		WHERE workspace_id = $1 AND id = $2 AND detached_at IS NULL AND destroyed_at IS NULL FOR UPDATE`,
		workspaceID, clusterID).Scan(&currentSecret); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return Cluster{}, errNotFound()
		}
		return Cluster{}, errUnavailable("")
	}
	now := s.now()
	secretID, err := s.storeSecretTx(ctx, tx, workspaceID, "infra.cluster_credential", clusterID, credential)
	if err != nil {
		return Cluster{}, err
	}
	if currentSecret != "" {
		if _, err := tx.Exec(ctx, `UPDATE secrets SET cleared_at = $2 WHERE workspace_id = $1 AND id = $3`,
			workspaceID, now, currentSecret); err != nil {
			return Cluster{}, errUnavailable("")
		}
	}
	credExpiresAt := parseJWTCredentialExpiry(credential)
	if _, err := tx.Exec(ctx, `
		UPDATE clusters SET credential_secret_id = $3, credential_expires_at = $4, ca_cert_pem = $5,
		       kubernetes_version = $6, distribution = $7, capabilities = $8,
		       connectivity = $9, last_error = NULL, updated_at = $10, version = version + 1
		WHERE workspace_id = $1 AND id = $2`,
		workspaceID, clusterID, secretID, credExpiresAt, nextCA, result.Version, result.Distribution,
		marshaled(result.Capabilities), marshaled(connectivityPayload(result.Connectivity)), now); err != nil {
		return Cluster{}, errUnavailable("")
	}
	next := v1.ClusterReady
	switch {
	case result.Degraded || result.Connectivity.Category == "cluster_fault":
		next = v1.ClusterDegraded
	}
	if _, err := tx.Exec(ctx, `
		UPDATE clusters SET state = $2, updated_at = $3, version = version + 1
		WHERE workspace_id = $1 AND id = $4 AND state IN ('pending', 'ready', 'degraded', 'unreachable', 'failed')`,
		workspaceID, string(next), now, clusterID); err != nil {
		return Cluster{}, errUnavailable("")
	}
	if err := s.upsertObservedNodes(ctx, tx, workspaceID, clusterID, result.Nodes, now); err != nil {
		return Cluster{}, err
	}
	details := map[string]any{"ca_updated": caPEM != "", "origin": origin}
	if caPEM != "" {
		details["ca_sha256"] = sha256Hex([]byte(caPEM))
	}
	if err := audit.Write(ctx, tx, audit.Entry{
		WorkspaceID: workspaceID, ActorKind: "user", ActorID: actorID,
		Action: "infra.cluster.credential_rotate", TargetKind: "cluster", TargetID: clusterID,
		RequestID: meta.RequestID, TraceID: meta.TraceID, Details: details,
	}); err != nil {
		return Cluster{}, errUnavailable("")
	}
	if err := tx.Commit(ctx); err != nil {
		return Cluster{}, errUnavailable("")
	}
	return s.GetCluster(ctx, workspaceID, clusterID)
}

// normalizeClusterCACert validates one or more PEM-encoded X.509 CA certificates.
// Empty means no CA update; any trailing garbage or non-certificate PEM block is rejected.
func normalizeClusterCACert(value string) (string, error) {
	trimmed := strings.TrimSpace(value)
	if trimmed == "" {
		return "", nil
	}
	rest := []byte(trimmed)
	count := 0
	for {
		var block *pem.Block
		block, rest = pem.Decode(rest)
		if block == nil {
			break
		}
		if block.Type != "CERTIFICATE" {
			return "", errInvalid("ca_cert_pem", "invalid_pem")
		}
		if _, err := x509.ParseCertificate(block.Bytes); err != nil {
			return "", errInvalid("ca_cert_pem", "invalid_certificate")
		}
		count++
	}
	if count == 0 || strings.TrimSpace(string(rest)) != "" {
		return "", errInvalid("ca_cert_pem", "invalid_pem")
	}
	return trimmed, nil
}

func sha256Hex(payload []byte) string {
	sum := sha256.Sum256(payload)
	return hex.EncodeToString(sum[:])
}

func normalizeClusterName(value string) (string, error) {
	name := strings.TrimSpace(value)
	if name == "" {
		return "", errInvalid("name", "required")
	}
	if len([]rune(name)) > 120 {
		return "", errInvalid("name", "too_long")
	}
	return name, nil
}

func isUniqueViolation(err error) bool {
	var state interface{ SQLState() string }
	if errors.As(err, &state) {
		return state.SQLState() == "23505"
	}
	return false
}

// parseJWTCredentialExpiry extracts the exp claim from a JWT service account token without verifying signatures.
func parseJWTCredentialExpiry(token string) *time.Time {
	parts := strings.Split(strings.TrimSpace(token), ".")
	if len(parts) != 3 {
		return nil
	}
	payload, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return nil
	}
	var claims struct {
		Exp int64 `json:"exp"`
	}
	if err := json.Unmarshal(payload, &claims); err != nil || claims.Exp <= 0 {
		return nil
	}
	exp := time.Unix(claims.Exp, 0).UTC()
	return &exp
}

func deriveCredentialState(configured bool, expiresAt *time.Time, now time.Time) string {
	if !configured {
		return "missing"
	}
	if expiresAt == nil {
		return "unknown"
	}
	if !expiresAt.After(now) {
		return "expired"
	}
	if expiresAt.Sub(now) <= 30*24*time.Hour {
		return "expiring"
	}
	return "valid"
}
