package app

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"regexp"
	"strconv"
	"strings"

	"github.com/google/uuid"

	v1 "github.com/podgents/podgents/contracts/go/v1"
)

const (
	WorkloadKindDeployment  = "deployment"
	WorkloadKindStatefulSet = "statefulset"

	AntiAffinityNone      = "none"
	AntiAffinityPreferred = "preferred"
	AntiAffinityRequired  = "required"

	PodManagementOrderedReady = "OrderedReady"
	PodManagementParallel     = "Parallel"

	maxTopologyPorts      = 20
	maxTopologyVolumes    = 16
	maxTopologyComponents = 20
	maxServiceLinks       = 50
)

var (
	dnsLabelRe     = regexp.MustCompile(`^[a-z0-9]([-a-z0-9]*[a-z0-9])?$`)
	storageSizeRe  = regexp.MustCompile(`^[1-9][0-9]*(Ki|Mi|Gi|Ti|Pi|k|M|G|T|P)?$`)
	serviceAliasRe = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]{0,63}$`)
)

// ServicePort describes one exposed container/service port.
type ServicePort struct {
	Name       string `json:"name"`
	Port       int    `json:"port"`
	TargetPort int    `json:"target_port,omitempty"`
	Protocol   string `json:"protocol,omitempty"`
}

// AutoscalingConfig defines horizontal pod autoscaling thresholds for Deployment workloads.
type AutoscalingConfig struct {
	Enabled              bool `json:"enabled"`
	MinReplicas          int  `json:"min_replicas,omitempty"`
	MaxReplicas          int  `json:"max_replicas,omitempty"`
	TargetCPUUtilization int  `json:"target_cpu_utilization,omitempty"`
}

// ClusterTopology configures replica placement, peer discovery, disruption budgets, and autoscaling.
type ClusterTopology struct {
	PodAntiAffinity     string             `json:"pod_anti_affinity,omitempty"`
	HeadlessService     bool               `json:"headless_service,omitempty"`
	PodManagementPolicy string             `json:"pod_management_policy,omitempty"`
	MinAvailable        string             `json:"min_available,omitempty"`
	Autoscaling         *AutoscalingConfig `json:"autoscaling,omitempty"`
}

// VolumeClaim defines a persistent volume claim template for StatefulSet workloads.
type VolumeClaim struct {
	Name         string `json:"name"`
	MountPath    string `json:"mount_path"`
	Size         string `json:"size"`
	StorageClass string `json:"storage_class,omitempty"`
	AccessMode   string `json:"access_mode,omitempty"`
}

// ComponentConfig defines one service component inside a multi-component application.
type ComponentConfig struct {
	Name                 string            `json:"name"`
	WorkloadKind         string            `json:"workload_kind"`
	ImageRef             string            `json:"image_ref,omitempty"`
	RegistryConnectionID string            `json:"registry_connection_id,omitempty"`
	ServicePort          int               `json:"service_port"`
	Ports                []ServicePort     `json:"ports,omitempty"`
	Replicas             int               `json:"replicas"`
	Command              []string          `json:"command,omitempty"`
	Args                 []string          `json:"args,omitempty"`
	Resources            Resources         `json:"resources,omitempty"`
	HealthCheck          HealthCheck       `json:"health_check,omitempty"`
	Env                  map[string]string `json:"env,omitempty"`
	Secrets              []SecretRef       `json:"secrets,omitempty"`
	// SecretOps carries write-only secret operations on save and is cleared before persistence.
	SecretOps []SecretInput   `json:"secret_ops,omitempty"`
	Cluster   ClusterTopology `json:"cluster,omitempty"`
	Volumes   []VolumeClaim   `json:"volumes,omitempty"`
}

// ServiceLink declares a dependency on another application in the same environment.
type ServiceLink struct {
	AppID         string `json:"app_id"`
	ComponentName string `json:"component_name,omitempty"`
	Alias         string `json:"alias,omitempty"`
}

type storedTopology struct {
	Ports        []ServicePort     `json:"ports,omitempty"`
	Cluster      ClusterTopology   `json:"cluster,omitempty"`
	Volumes      []VolumeClaim     `json:"volumes,omitempty"`
	Components   []ComponentConfig `json:"components,omitempty"`
	ServiceLinks []ServiceLink     `json:"service_links,omitempty"`
}

// DeriveServiceName produces a valid DNS-1123 service label from an application name, falling back to app-<shortID>.
func DeriveServiceName(name, appID string) string {
	var b strings.Builder
	lastDash := false
	for _, r := range strings.ToLower(strings.TrimSpace(name)) {
		switch {
		case (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9'):
			b.WriteRune(r)
			lastDash = false
		case !lastDash && b.Len() > 0:
			b.WriteByte('-')
			lastDash = true
		}
		if b.Len() >= 63 {
			break
		}
	}
	slug := strings.Trim(b.String(), "-")
	if strings.HasPrefix(slug, "podgents-") {
		slug = strings.TrimPrefix(slug, "podgents-")
		slug = strings.Trim(slug, "-")
	}
	if slug == "" || !dnsLabelRe.MatchString(slug) {
		trimmed := strings.ReplaceAll(appID, "-", "")
		if len(trimmed) > 8 {
			trimmed = trimmed[:8]
		}
		if trimmed == "" {
			return "app-service"
		}
		return "app-" + strings.ToLower(trimmed)
	}
	return slug
}

var storageSuffixes = map[string]int64{
	"Ki": 1 << 10, "Mi": 1 << 20, "Gi": 1 << 30, "Ti": 1 << 40, "Pi": 1 << 50,
	"k": 1e3, "M": 1e6, "G": 1e9, "T": 1e12, "P": 1e15,
}

// ParseStorageBytes reads a storage quantity such as 10Gi or 500M into bytes.
func ParseStorageBytes(raw string) (int64, bool) {
	value := strings.TrimSpace(raw)
	multiplier := int64(1)
	for suffix, factor := range storageSuffixes {
		if strings.HasSuffix(value, suffix) {
			multiplier = factor
			value = strings.TrimSuffix(value, suffix)
			break
		}
	}
	number, err := strconv.ParseInt(value, 10, 64)
	if err != nil || number <= 0 {
		return 0, false
	}
	return number * multiplier, true
}

// validateVolumeChanges rejects claim fields that cannot change under an existing StatefulSet
// volume: storage class and access mode are fixed at creation, and volumes never shrink.
func validateVolumeChanges(field string, previous, next []VolumeClaim) error {
	if len(previous) == 0 {
		return nil
	}
	before := map[string]VolumeClaim{}
	for _, item := range previous {
		before[item.Name] = item
	}
	for _, item := range next {
		old, exists := before[item.Name]
		if !exists {
			continue
		}
		if old.StorageClass != item.StorageClass {
			return errInvalid(field+".storage_class", "immutable")
		}
		if old.AccessMode != item.AccessMode {
			return errInvalid(field+".access_mode", "immutable")
		}
		oldBytes, oldOK := ParseStorageBytes(old.Size)
		newBytes, newOK := ParseStorageBytes(item.Size)
		if oldOK && newOK && newBytes < oldBytes {
			return errInvalid(field+".size", "shrink_not_allowed")
		}
	}
	return nil
}

// validateServiceNameChange re-checks service name ownership in every environment this app
// already has a configuration for, so renaming cannot steal another app's published names.
func (s *Service) validateServiceNameChange(ctx context.Context, q rowQuerier, workspaceID, appID, serviceName string) error {
	rows, err := q.Query(ctx, `
		SELECT environment_id::text, coalesce(workload_kind, 'deployment'), coalesce(topology, '{}'::jsonb)
		FROM app_env_configs c
		WHERE c.workspace_id = $1 AND c.app_id = $2
		  AND c.config_version = (
			SELECT max(d.config_version) FROM app_env_configs d
			WHERE d.workspace_id = c.workspace_id AND d.app_id = c.app_id
			  AND d.environment_id = c.environment_id
		  )`, workspaceID, appID)
	if err != nil {
		return errUnavailable("")
	}
	defer rows.Close()
	type envTopology struct {
		environmentID string
		workloadKind  string
		topology      storedTopology
	}
	environments := make([]envTopology, 0)
	for rows.Next() {
		var environmentID, workloadKind string
		var topologyRaw []byte
		if err := rows.Scan(&environmentID, &workloadKind, &topologyRaw); err != nil {
			return errUnavailable("")
		}
		var topo storedTopology
		if len(topologyRaw) > 0 {
			if err := json.Unmarshal(topologyRaw, &topo); err != nil {
				continue
			}
		}
		environments = append(environments, envTopology{environmentID, workloadKind, topo})
	}
	if err := rows.Err(); err != nil {
		return errUnavailable("")
	}
	for _, item := range environments {
		if err := s.serviceNameConflicts(ctx, q, workspaceID, appID, item.environmentID, serviceName,
			item.workloadKind, item.topology.Cluster, item.topology.Components); err != nil {
			return err
		}
	}
	return nil
}

// ComponentServiceName returns the service name of one component under the app service name.
func ComponentServiceName(baseServiceName, componentName string) string {
	if componentName == "" {
		return baseServiceName
	}
	if baseServiceName == "" {
		return FitDNSLabel(componentName)
	}
	return FitDNSLabel(baseServiceName + "-" + componentName)
}

// HeadlessServiceName returns the peer-discovery service name of a workload.
func HeadlessServiceName(serviceName, workloadName string) string {
	base := serviceName
	if base == "" {
		base = workloadName
	}
	return FitDNSLabel(base + "-headless")
}

// FitDNSLabel truncates a name to one DNS label while keeping a stable hash suffix, so two
// different names never collapse into the same object name.
func FitDNSLabel(value string) string {
	if len(value) <= 63 {
		return value
	}
	sum := sha256.Sum256([]byte(value))
	suffix := "-" + hex.EncodeToString(sum[:3])
	trimmed := strings.TrimRight(value[:63-len(suffix)], "-")
	return trimmed + suffix
}

func workloadUsesHeadless(kind string, cluster ClusterTopology) bool {
	return kind == WorkloadKindStatefulSet || cluster.HeadlessService
}

// serviceNameConflicts rejects names this configuration would occupy that another app in the
// same environment already publishes, or that appear twice inside this app.
func (s *Service) serviceNameConflicts(ctx context.Context, q rowQuerier, workspaceID, appID, environmentID,
	serviceName, workloadKind string, cluster ClusterTopology, components []ComponentConfig) error {
	own := map[string]string{}
	claim := func(name, owner string) error {
		if name == "" {
			return nil
		}
		if previous, exists := own[name]; exists && previous != owner {
			return v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{
				"field": "service_name", "reason": "service_name_conflict", "service_name": name,
			})
		}
		own[name] = owner
		return nil
	}
	if err := claim(serviceName, "app"); err != nil {
		return err
	}
	if workloadUsesHeadless(workloadKind, cluster) {
		if err := claim(HeadlessServiceName(serviceName, ""), "app_headless"); err != nil {
			return err
		}
	}
	for _, comp := range components {
		compName := ComponentServiceName(serviceName, comp.Name)
		if err := claim(compName, "component:"+comp.Name); err != nil {
			return err
		}
		if workloadUsesHeadless(comp.WorkloadKind, comp.Cluster) {
			if err := claim(HeadlessServiceName(compName, ""), "component_headless:"+comp.Name); err != nil {
				return err
			}
		}
	}

	rows, err := q.Query(ctx, `
		SELECT a.id::text, a.name, a.service_name,
		       coalesce(cfg.workload_kind, a.workload_kind, 'deployment'), coalesce(cfg.topology, '{}'::jsonb)
		FROM apps a
		LEFT JOIN LATERAL (
			SELECT workload_kind, topology FROM app_env_configs c
			WHERE c.workspace_id = a.workspace_id AND c.app_id = a.id AND c.environment_id = $2
			ORDER BY c.config_version DESC LIMIT 1
		) cfg ON true
		WHERE a.workspace_id = $1 AND a.id <> $3 AND a.deleted_at IS NULL
		  AND EXISTS (
			SELECT 1 FROM app_env_configs e
			WHERE e.workspace_id = a.workspace_id AND e.app_id = a.id AND e.environment_id = $2
		  )`,
		workspaceID, environmentID, appID)
	if err != nil {
		return errUnavailable("")
	}
	defer rows.Close()
	for rows.Next() {
		var otherID, otherName, otherService, otherKind string
		var topologyRaw []byte
		if err := rows.Scan(&otherID, &otherName, &otherService, &otherKind, &topologyRaw); err != nil {
			return errUnavailable("")
		}
		if otherService == "" {
			otherService = DeriveServiceName(otherName, otherID)
		}
		if otherKind == "" {
			otherKind = WorkloadKindDeployment
		}
		var topo storedTopology
		if len(topologyRaw) > 0 {
			if err := json.Unmarshal(topologyRaw, &topo); err != nil {
				continue
			}
		}
		other := []string{otherService}
		if workloadUsesHeadless(otherKind, topo.Cluster) {
			other = append(other, HeadlessServiceName(otherService, ""))
		}
		for _, comp := range topo.Components {
			compName := ComponentServiceName(otherService, comp.Name)
			other = append(other, compName)
			if workloadUsesHeadless(comp.WorkloadKind, comp.Cluster) {
				other = append(other, HeadlessServiceName(compName, ""))
			}
		}
		for _, name := range other {
			if _, exists := own[name]; exists {
				return v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{
					"field": "service_name", "reason": "service_name_conflict", "service_name": name,
				})
			}
		}
	}
	if err := rows.Err(); err != nil {
		return errUnavailable("")
	}
	return nil
}

func normalizeServiceName(field, raw string) (string, error) {
	value := strings.ToLower(strings.TrimSpace(raw))
	if value == "" {
		return "", nil
	}
	if len(value) > 63 || !dnsLabelRe.MatchString(value) {
		return "", errInvalid(field, "must_be_dns1123_label")
	}
	if strings.HasPrefix(value, "podgents-") {
		return "", errInvalid(field, "reserved_prefix")
	}
	return value, nil
}

func normalizeWorkloadKind(field, raw string) (string, error) {
	value := strings.ToLower(strings.TrimSpace(raw))
	if value == "" {
		return WorkloadKindDeployment, nil
	}
	if value != WorkloadKindDeployment && value != WorkloadKindStatefulSet {
		return "", errInvalid(field, "must_be_deployment_or_statefulset")
	}
	return value, nil
}

func validateServicePorts(field string, ports []ServicePort) ([]ServicePort, error) {
	if len(ports) > maxTopologyPorts {
		return nil, errInvalid(field, "too_many_ports")
	}
	out := make([]ServicePort, 0, len(ports))
	seenNames := map[string]bool{}
	seenPorts := map[string]bool{}
	for _, item := range ports {
		name := strings.ToLower(strings.TrimSpace(item.Name))
		if name == "" || len(name) > 63 || !dnsLabelRe.MatchString(name) {
			return nil, errInvalid(field+".name", "must_be_dns1123_label")
		}
		if name == "http" {
			return nil, errInvalid(field+".name", "reserved_port_name")
		}
		if seenNames[name] {
			return nil, errInvalid(field+".name", "duplicate_port_name")
		}
		seenNames[name] = true
		if item.Port < 1 || item.Port > 65535 {
			return nil, errInvalid(field+".port", "out_of_range")
		}
		targetPort := item.TargetPort
		if targetPort != 0 && (targetPort < 1 || targetPort > 65535) {
			return nil, errInvalid(field+".target_port", "out_of_range")
		}
		protocol := strings.ToUpper(strings.TrimSpace(item.Protocol))
		if protocol == "" {
			protocol = "TCP"
		}
		if protocol != "TCP" && protocol != "UDP" {
			return nil, errInvalid(field+".protocol", "must_be_tcp_or_udp")
		}
		key := fmt.Sprintf("%s:%d", protocol, item.Port)
		if seenPorts[key] {
			return nil, errInvalid(field+".port", "duplicate_port")
		}
		seenPorts[key] = true
		out = append(out, ServicePort{
			Name:       name,
			Port:       item.Port,
			TargetPort: targetPort,
			Protocol:   protocol,
		})
	}
	return out, nil
}

func validateClusterTopology(field, workloadKind string, in ClusterTopology) (ClusterTopology, error) {
	out := ClusterTopology{
		PodAntiAffinity:     strings.ToLower(strings.TrimSpace(in.PodAntiAffinity)),
		HeadlessService:     in.HeadlessService,
		PodManagementPolicy: strings.TrimSpace(in.PodManagementPolicy),
		MinAvailable:        strings.TrimSpace(in.MinAvailable),
	}
	if out.PodAntiAffinity == "" {
		out.PodAntiAffinity = AntiAffinityNone
	}
	switch out.PodAntiAffinity {
	case AntiAffinityNone, AntiAffinityPreferred, AntiAffinityRequired:
	default:
		return ClusterTopology{}, errInvalid(field+".pod_anti_affinity", "invalid_anti_affinity")
	}
	if workloadKind == WorkloadKindStatefulSet {
		out.HeadlessService = true
	}
	if out.PodManagementPolicy == "" {
		out.PodManagementPolicy = PodManagementOrderedReady
	}
	if out.PodManagementPolicy != PodManagementOrderedReady && out.PodManagementPolicy != PodManagementParallel {
		return ClusterTopology{}, errInvalid(field+".pod_management_policy", "invalid_pod_management_policy")
	}
	if out.MinAvailable != "" {
		if strings.HasSuffix(out.MinAvailable, "%") {
			pct, err := strconv.Atoi(strings.TrimSuffix(out.MinAvailable, "%"))
			if err != nil || pct < 1 || pct >= 100 {
				return ClusterTopology{}, errInvalid(field+".min_available", "invalid_percentage")
			}
		} else {
			n, err := strconv.Atoi(out.MinAvailable)
			if err != nil || n < 1 || n > maxReplicas {
				return ClusterTopology{}, errInvalid(field+".min_available", "invalid_count")
			}
		}
	}
	if in.Autoscaling != nil && in.Autoscaling.Enabled {
		if workloadKind == WorkloadKindStatefulSet {
			return ClusterTopology{}, errInvalid(field+".autoscaling", "unsupported_for_statefulset")
		}
		minR := in.Autoscaling.MinReplicas
		maxR := in.Autoscaling.MaxReplicas
		cpu := in.Autoscaling.TargetCPUUtilization
		if minR < 1 || minR > maxReplicas {
			return ClusterTopology{}, errInvalid(field+".autoscaling.min_replicas", "out_of_range")
		}
		if maxR < minR || maxR > maxReplicas {
			return ClusterTopology{}, errInvalid(field+".autoscaling.max_replicas", "out_of_range")
		}
		if cpu == 0 {
			cpu = 80
		}
		if cpu < 1 || cpu > 100 {
			return ClusterTopology{}, errInvalid(field+".autoscaling.target_cpu_utilization", "out_of_range")
		}
		out.Autoscaling = &AutoscalingConfig{
			Enabled:              true,
			MinReplicas:          minR,
			MaxReplicas:          maxR,
			TargetCPUUtilization: cpu,
		}
	}
	return out, nil
}

// validateClusterRuntimeConstraints ensures HPA has a CPU request to measure against and
// integer PDB min_available cannot deadlock evictions on multi-replica workloads.
func validateClusterRuntimeConstraints(field string, cluster ClusterTopology, resources Resources, replicas int) error {
	if cluster.Autoscaling != nil && cluster.Autoscaling.Enabled {
		if resources.CPURequestMillicores == nil || *resources.CPURequestMillicores <= 0 {
			return errInvalid(field+".autoscaling", "cpu_request_required")
		}
	}
	if cluster.MinAvailable != "" && !strings.HasSuffix(cluster.MinAvailable, "%") && replicas > 1 {
		if n, err := strconv.Atoi(cluster.MinAvailable); err == nil && n >= replicas {
			return errInvalid(field+".min_available", "must_be_less_than_replicas")
		}
	}
	return nil
}

func validateVolumes(field, workloadKind string, volumes []VolumeClaim) ([]VolumeClaim, error) {
	if len(volumes) == 0 {
		return []VolumeClaim{}, nil
	}
	if workloadKind != WorkloadKindStatefulSet {
		return nil, errInvalid(field, "volumes_require_statefulset")
	}
	if len(volumes) > maxTopologyVolumes {
		return nil, errInvalid(field, "too_many_volumes")
	}
	out := make([]VolumeClaim, 0, len(volumes))
	seenNames := map[string]bool{}
	seenPaths := map[string]bool{}
	for _, item := range volumes {
		name := strings.ToLower(strings.TrimSpace(item.Name))
		if name == "" || len(name) > 63 || !dnsLabelRe.MatchString(name) {
			return nil, errInvalid(field+".name", "must_be_dns1123_label")
		}
		if seenNames[name] {
			return nil, errInvalid(field+".name", "duplicate_volume_name")
		}
		seenNames[name] = true

		mountPath := strings.TrimSpace(item.MountPath)
		if mountPath == "" || !strings.HasPrefix(mountPath, "/") || strings.Contains(mountPath, "..") || strings.ContainsRune(mountPath, '\x00') {
			return nil, errInvalid(field+".mount_path", "invalid_mount_path")
		}
		if seenPaths[mountPath] {
			return nil, errInvalid(field+".mount_path", "duplicate_mount_path")
		}
		seenPaths[mountPath] = true

		size := strings.TrimSpace(item.Size)
		if !storageSizeRe.MatchString(size) {
			return nil, errInvalid(field+".size", "invalid_storage_size")
		}
		accessMode := strings.TrimSpace(item.AccessMode)
		if accessMode == "" {
			accessMode = "ReadWriteOnce"
		}
		switch accessMode {
		case "ReadWriteOnce", "ReadWriteMany", "ReadOnlyMany":
		default:
			return nil, errInvalid(field+".access_mode", "invalid_access_mode")
		}
		out = append(out, VolumeClaim{
			Name:         name,
			MountPath:    mountPath,
			Size:         size,
			StorageClass: strings.TrimSpace(item.StorageClass),
			AccessMode:   accessMode,
		})
	}
	return out, nil
}

func validateComponents(components []ComponentConfig) ([]ComponentConfig, error) {
	if len(components) == 0 {
		return []ComponentConfig{}, nil
	}
	if len(components) > maxTopologyComponents {
		return nil, errInvalid("components", "too_many_components")
	}
	out := make([]ComponentConfig, 0, len(components))
	seen := map[string]bool{}
	for _, item := range components {
		name := strings.ToLower(strings.TrimSpace(item.Name))
		if name == "" || len(name) > 32 || !dnsLabelRe.MatchString(name) {
			return nil, errInvalid("components.name", "must_be_dns1123_label")
		}
		if seen[name] {
			return nil, errInvalid("components.name", "duplicate_component_name")
		}
		seen[name] = true

		kind, err := normalizeWorkloadKind("components.workload_kind", item.WorkloadKind)
		if err != nil {
			return nil, err
		}
		imageRef := strings.TrimSpace(item.ImageRef)
		if imageRef != "" && !validImageReference(imageRef) {
			return nil, errInvalid("components.image_ref", "invalid_image_reference")
		}
		registryConnID := strings.TrimSpace(item.RegistryConnectionID)
		if registryConnID != "" {
			if _, err := uuid.Parse(registryConnID); err != nil {
				return nil, errInvalid("components.registry_connection_id", "invalid_uuid")
			}
		}
		port := item.ServicePort
		if port == 0 {
			port = 8080
		}
		if port < 1 || port > 65535 {
			return nil, errInvalid("components.service_port", "out_of_range")
		}
		if item.Replicas < 0 || item.Replicas > maxReplicas {
			return nil, errInvalid("components.replicas", "out_of_range")
		}
		ports, err := validateServicePorts("components.ports", item.Ports)
		if err != nil {
			return nil, err
		}
		cmd, err := validateCommand("components.command", item.Command)
		if err != nil {
			return nil, err
		}
		args, err := validateCommand("components.args", item.Args)
		if err != nil {
			return nil, err
		}
		if err := validateResources(item.Resources); err != nil {
			return nil, err
		}
		healthCheck, err := normalizeHealthCheck("components.health_check", item.HealthCheck)
		if err != nil {
			return nil, err
		}
		envOut := map[string]string{}
		for k, v := range item.Env {
			key := strings.TrimSpace(k)
			if !envKeyPattern.MatchString(key) {
				return nil, errInvalid("components.env.key", "invalid_key")
			}
			if len(v) > maxEnvValue {
				return nil, errInvalid("components.env.value", "too_long")
			}
			envOut[key] = v
		}
		var secretsIn []SecretRef
		if item.Secrets != nil {
			secretsIn = make([]SecretRef, 0, len(item.Secrets))
			for _, ref := range item.Secrets {
				key := strings.TrimSpace(ref.Key)
				if !envKeyPattern.MatchString(key) {
					return nil, errInvalid("components.secrets.key", "invalid_key")
				}
				ref.Key = key
				ref.SecretID = strings.TrimSpace(ref.SecretID)
				secretsIn = append(secretsIn, ref)
			}
		}
		cluster, err := validateClusterTopology("components.cluster", kind, item.Cluster)
		if err != nil {
			return nil, err
		}
		if err := validateClusterRuntimeConstraints("components.cluster", cluster, item.Resources, item.Replicas); err != nil {
			return nil, err
		}
		volumes, err := validateVolumes("components.volumes", kind, item.Volumes)
		if err != nil {
			return nil, err
		}
		out = append(out, ComponentConfig{
			Name:                 name,
			WorkloadKind:         kind,
			ImageRef:             imageRef,
			RegistryConnectionID: registryConnID,
			ServicePort:          port,
			Ports:                ports,
			Replicas:             item.Replicas,
			Command:              cmd,
			Args:                 args,
			Resources:            item.Resources,
			HealthCheck:          healthCheck,
			Env:                  envOut,
			Secrets:              secretsIn,
			SecretOps:            item.SecretOps,
			Cluster:              cluster,
			Volumes:              volumes,
		})
	}
	return out, nil
}

func (s *Service) validateServiceLinks(ctx context.Context, q rowQuerier, workspaceID, appID string,
	links []ServiceLink) ([]ServiceLink, error) {
	if len(links) == 0 {
		return []ServiceLink{}, nil
	}
	if len(links) > maxServiceLinks {
		return nil, errInvalid("service_links", "too_many_links")
	}
	out := make([]ServiceLink, 0, len(links))
	seen := map[string]bool{}
	for _, item := range links {
		targetID := strings.TrimSpace(item.AppID)
		if _, err := uuid.Parse(targetID); err != nil {
			return nil, errInvalid("service_links.app_id", "invalid_uuid")
		}
		if targetID == appID {
			return nil, errInvalid("service_links.app_id", "cannot_link_self")
		}
		comp := strings.ToLower(strings.TrimSpace(item.ComponentName))
		if comp != "" && (len(comp) > 32 || !dnsLabelRe.MatchString(comp)) {
			return nil, errInvalid("service_links.component_name", "must_be_dns1123_label")
		}
		alias := strings.TrimSpace(item.Alias)
		if alias != "" && !serviceAliasRe.MatchString(alias) {
			return nil, errInvalid("service_links.alias", "invalid_alias")
		}
		key := targetID + ":" + comp
		if seen[key] {
			return nil, errInvalid("service_links", "duplicate_link")
		}
		seen[key] = true

		var exists bool
		if err := q.QueryRow(ctx, `
			SELECT EXISTS (SELECT 1 FROM apps WHERE workspace_id = $1 AND id = $2 AND deleted_at IS NULL)`,
			workspaceID, targetID).Scan(&exists); err != nil {
			return nil, errUnavailable("")
		}
		if !exists {
			return nil, errInvalid("service_links.app_id", "app_not_found")
		}
		out = append(out, ServiceLink{
			AppID:         targetID,
			ComponentName: comp,
			Alias:         alias,
		})
	}
	return out, nil
}

func nonNilPorts(values []ServicePort) []ServicePort {
	if values == nil {
		return []ServicePort{}
	}
	return values
}

func nonNilVolumes(values []VolumeClaim) []VolumeClaim {
	if values == nil {
		return []VolumeClaim{}
	}
	return values
}

func nonNilComponents(values []ComponentConfig) []ComponentConfig {
	if values == nil {
		return []ComponentConfig{}
	}
	out := make([]ComponentConfig, 0, len(values))
	for _, item := range values {
		item.Command = nonNilStrings(item.Command)
		item.Args = nonNilStrings(item.Args)
		item.Ports = nonNilPorts(item.Ports)
		item.Volumes = nonNilVolumes(item.Volumes)
		if item.Env == nil {
			item.Env = map[string]string{}
		}
		if item.Secrets == nil {
			item.Secrets = []SecretRef{}
		}
		item.SecretOps = nil
		item.Cluster = normalizeStoredCluster(item.WorkloadKind, item.Cluster)
		out = append(out, item)
	}
	return out
}

func nonNilServiceLinks(values []ServiceLink) []ServiceLink {
	if values == nil {
		return []ServiceLink{}
	}
	return values
}

func normalizeStoredCluster(workloadKind string, cluster ClusterTopology) ClusterTopology {
	if cluster.PodAntiAffinity == "" {
		cluster.PodAntiAffinity = AntiAffinityNone
	}
	if cluster.PodManagementPolicy == "" {
		cluster.PodManagementPolicy = PodManagementOrderedReady
	}
	if workloadKind == WorkloadKindStatefulSet {
		cluster.HeadlessService = true
	}
	return cluster
}
