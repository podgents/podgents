package app

import "regexp"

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
