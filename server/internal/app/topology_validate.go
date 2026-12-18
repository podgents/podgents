package app

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/google/uuid"
)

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

// validateVolumeChanges rejects claim fields that cannot change under an existing StatefulSet
// volume: storage class and access mode are fixed at creation, and volumes never shrink.
func validateVolumeChanges(field string, previous, next []VolumeClaim) error {
	if len(previous) == 0 {
		return nil
	}
	before := make(map[string]VolumeClaim, len(previous))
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
		out = append(out, ServicePort{Name: name, Port: item.Port, TargetPort: targetPort, Protocol: protocol})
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
		minR, maxR, cpu := in.Autoscaling.MinReplicas, in.Autoscaling.MaxReplicas, in.Autoscaling.TargetCPUUtilization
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
			Enabled: true, MinReplicas: minR, MaxReplicas: maxR, TargetCPUUtilization: cpu,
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
	seenNames, seenPaths := map[string]bool{}, map[string]bool{}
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
			Name: name, MountPath: mountPath, Size: size,
			StorageClass: strings.TrimSpace(item.StorageClass), AccessMode: accessMode,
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
			Name: name, WorkloadKind: kind, ImageRef: imageRef, RegistryConnectionID: registryConnID,
			ServicePort: port, Ports: ports, Replicas: item.Replicas, Command: cmd, Args: args,
			Resources: item.Resources, HealthCheck: healthCheck, Env: envOut,
			Secrets: secretsIn, SecretOps: item.SecretOps, Cluster: cluster, Volumes: volumes,
		})
	}
	return out, nil
}

func nonNilComponents(values []ComponentConfig) []ComponentConfig {
	if values == nil {
		return []ComponentConfig{}
	}
	out := make([]ComponentConfig, 0, len(values))
	for _, item := range values {
		item.Command = nonNilSlice(item.Command)
		item.Args = nonNilSlice(item.Args)
		item.Ports = nonNilSlice(item.Ports)
		item.Volumes = nonNilSlice(item.Volumes)
		if item.Env == nil {
			item.Env = map[string]string{}
		}
		item.Secrets = nonNilSlice(item.Secrets)
		item.SecretOps = nil
		item.Cluster = normalizeStoredCluster(item.WorkloadKind, item.Cluster)
		out = append(out, item)
	}
	return out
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
