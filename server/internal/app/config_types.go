package app

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/podgents/podgents/server/internal/infra"
)

const (
	maxEnvValue       = 4096
	maxCommandParts   = 64
	maxCommandLength  = 4096
	maxSecretValue    = 65536
	maxReplicas       = 10000
	maxCPU            = 1_000_000
	maxMemoryBytes    = int64(1) << 50
	secretPurposeName = "app.env_secret"
)

const (
	HealthCheckHTTP = "http"
	HealthCheckTCP  = "tcp"
	HealthCheckExec = "exec"
)

// Resources is the per-container resource spec; nil means reuse the previous version.
type Resources struct {
	CPURequestMillicores *int64 `json:"cpu_request_millicores,omitempty"`
	CPULimitMillicores   *int64 `json:"cpu_limit_millicores,omitempty"`
	MemoryRequestBytes   *int64 `json:"memory_request_bytes,omitempty"`
	MemoryLimitBytes     *int64 `json:"memory_limit_bytes,omitempty"`
}

// HealthCheck is the instance health check; zero value means unconfigured.
type HealthCheck struct {
	Type                string   `json:"type,omitempty"`
	Path                string   `json:"path,omitempty"`
	Port                int      `json:"port,omitempty"`
	Command             []string `json:"command,omitempty"`
	InitialDelaySeconds int      `json:"initial_delay_seconds,omitempty"`
	PeriodSeconds       int      `json:"period_seconds,omitempty"`
	TimeoutSeconds      int      `json:"timeout_seconds,omitempty"`
	FailureThreshold    int      `json:"failure_threshold,omitempty"`
}

// ResolveHealthCheckType returns the effective probe kind ("http", "tcp", "exec") or "" when unconfigured.
func ResolveHealthCheckType(in HealthCheck) string {
	kind := strings.ToLower(strings.TrimSpace(in.Type))
	if kind != "" {
		return kind
	}
	if strings.TrimSpace(in.Path) != "" {
		return HealthCheckHTTP
	}
	if len(in.Command) > 0 {
		return HealthCheckExec
	}
	if in.Port > 0 {
		return HealthCheckTCP
	}
	return ""
}

// EnvVarInput is a write intent for a non-sensitive variable: keep/set/clear.
type EnvVarInput struct {
	Key            string `json:"key"`
	ValueOperation string `json:"value_operation"`
	Value          string `json:"value"`
}

// SecretInput is a write intent for a sensitive value. Value is write-only; SecretRef references an existing secret.
type SecretInput struct {
	Key       string `json:"key"`
	Operation string `json:"operation"`
	Value     string `json:"value"`
	SecretRef string `json:"secret_ref"`
}

// SecretRef is a secret reference stored in a config version; no plaintext.
type SecretRef struct {
	Key           string `json:"key"`
	SecretID      string `json:"secret_id"`
	SecretVersion int    `json:"secret_version"`
}

// ConfigInput is the request to save app environment config.
type ConfigInput struct {
	Origin struct {
		ConfigVersion int `json:"config_version"`
	} `json:"origin"`
	AppVersionID     string             `json:"app_version_id"`
	ServicePort      *int               `json:"service_port"`
	Command          *[]string          `json:"command"`
	Args             *[]string          `json:"args"`
	PreDeployCommand *[]string          `json:"pre_deploy_command"`
	Resources        *Resources         `json:"resources"`
	Replicas         *int               `json:"replicas"`
	HealthCheck      *HealthCheck       `json:"health_check"`
	WorkloadKind     *string            `json:"workload_kind"`
	Ports            *[]ServicePort     `json:"ports"`
	Cluster          *ClusterTopology   `json:"cluster"`
	Volumes          *[]VolumeClaim     `json:"volumes"`
	Components       *[]ComponentConfig `json:"components"`
	ServiceLinks     *[]ServiceLink     `json:"service_links"`
	Env              []EnvVarInput      `json:"env"`
	Secrets          []SecretInput      `json:"secrets"`
	// ClusterIDs, when non-nil, saves the deploy scope; an empty array is rejected (at least one cluster required).
	ClusterIDs *[]string `json:"cluster_ids"`
	// ScopeMode is the scope intent: all resolves to all current clusters of the environment on save.
	ScopeMode string `json:"scope_mode"`
	// RestoreFromConfigVersion records that the editor was filled from an earlier version.
	RestoreFromConfigVersion int  `json:"restore_from_config_version"`
	DeployNow                bool `json:"deploy_now"`
}

// EffectiveConfig is the config version actually in effect for a target (written by the release module).
type EffectiveConfig struct {
	TargetID      string `json:"target_id"`
	ClusterID     string `json:"cluster_id"`
	ConfigVersion int    `json:"config_version"`
	AppVersionID  string `json:"app_version_id,omitempty"`
	ReleaseID     string `json:"release_id,omitempty"`
}

// DeployIntent is the "save and deploy" intent; the actual release is created by the release module.
type DeployIntent struct {
	Requested      bool      `json:"requested"`
	Status         string    `json:"status"`
	RequestedAt    time.Time `json:"requested_at"`
	RequestedBy    string    `json:"requested_by"`
	SnapshotDigest string    `json:"snapshot_digest"`
	AppVersionID   string    `json:"app_version_id"`
	ConfigVersion  int       `json:"config_version"`
	ClusterIDs     []string  `json:"cluster_ids"`
	SecretRefs     []string  `json:"secret_refs"`
}

// ConfigView is an app environment config version view; secrets expose only whether set and the version.
type ConfigView struct {
	ID                 string            `json:"id"`
	AppID              string            `json:"app_id"`
	EnvironmentID      string            `json:"environment_id"`
	ConfigVersion      int               `json:"config_version"`
	AppVersionID       string            `json:"app_version_id"`
	ImageDigest        string            `json:"image_digest"`
	ImageRef           string            `json:"image_ref"`
	ServicePort        int               `json:"service_port"`
	Command            []string          `json:"command"`
	Args               []string          `json:"args"`
	PreDeployCommand   []string          `json:"pre_deploy_command"`
	Resources          Resources         `json:"resources"`
	Replicas           int               `json:"replicas"`
	HealthCheck        HealthCheck       `json:"health_check"`
	WorkloadKind       string            `json:"workload_kind"`
	Ports              []ServicePort     `json:"ports"`
	Cluster            ClusterTopology   `json:"cluster"`
	Volumes            []VolumeClaim     `json:"volumes"`
	Components         []ComponentConfig `json:"components"`
	ServiceLinks       []ServiceLink     `json:"service_links"`
	Env                map[string]string `json:"env"`
	Secrets            []SecretRef       `json:"secrets"`
	UnavailableSecrets []string          `json:"unavailable_secret_keys"`
	ClusterIDs         []string          `json:"cluster_ids"`
	Scope              infra.ScopeView   `json:"scope"`
	Pending            bool              `json:"pending"`
	Effective          []EffectiveConfig `json:"effective"`
	DeployIntent       *DeployIntent     `json:"deploy_intent,omitempty"`
	ChangeSummary      ConfigChange      `json:"change_summary"`
	Origin             ConfigOrigin      `json:"origin"`
	SavedBy            string            `json:"saved_by"`
	SavedAt            time.Time         `json:"saved_at"`
}

// ConfigVersionSummary is a config history list item.
type ConfigVersionSummary struct {
	ConfigVersion int          `json:"config_version"`
	EnvironmentID string       `json:"environment_id"`
	AppVersionID  string       `json:"app_version_id"`
	DeployIntent  bool         `json:"deploy_intent"`
	ChangeSummary ConfigChange `json:"change_summary"`
	Origin        ConfigOrigin `json:"origin"`
	SavedBy       string       `json:"saved_by"`
	SavedAt       time.Time    `json:"saved_at"`
}

// SnapshotDigest computes a stable SHA-256 digest of a release snapshot.
func SnapshotDigest(appID, environmentID, appVersionID string, configVersion int, imageDigest string,
	secretRefs []SecretRef, clusterIDs []string) string {
	type payload struct {
		AppID         string   `json:"app_id"`
		EnvironmentID string   `json:"environment_id"`
		AppVersionID  string   `json:"app_version_id"`
		ConfigVersion int      `json:"config_version"`
		ImageDigest   string   `json:"image_digest"`
		SecretRefs    []string `json:"secret_refs"`
		ClusterIDs    []string `json:"cluster_ids"`
	}
	raw, _ := json.Marshal(payload{
		AppID: appID, EnvironmentID: environmentID, AppVersionID: appVersionID,
		ConfigVersion: configVersion, ImageDigest: imageDigest,
		SecretRefs: secretRefList(secretRefs), ClusterIDs: sortedCopy(clusterIDs),
	})
	sum := sha256.Sum256(raw)
	return "sha256:" + hex.EncodeToString(sum[:])
}

// AllSecretRefs combines primary and component secret references using scoped keys so snapshot digests
// and availability checks track component secret rotations without key collisions.
func AllSecretRefs(primary []SecretRef, components []ComponentConfig) []SecretRef {
	out := make([]SecretRef, 0, len(primary))
	out = append(out, primary...)
	for _, comp := range components {
		for _, ref := range comp.Secrets {
			out = append(out, SecretRef{
				Key:           comp.Name + "." + ref.Key,
				SecretID:      ref.SecretID,
				SecretVersion: ref.SecretVersion,
			})
		}
	}
	return out
}

func secretRefList(refs []SecretRef) []string {
	out := make([]string, 0, len(refs))
	for _, ref := range refs {
		out = append(out, ref.Key+"@"+strconv.Itoa(ref.SecretVersion))
	}
	sort.Strings(out)
	return out
}

func secretKeyList(refs []SecretRef) []string {
	out := make([]string, 0, len(refs))
	for _, ref := range refs {
		out = append(out, ref.Key)
	}
	sort.Strings(out)
	return out
}

// isPending reports whether a config version does not exactly match all active targets in the saved scope.
func isPending(configVersion int, clusterIDs []string, effective []EffectiveConfig) bool {
	if len(effective) == 0 {
		return true
	}
	byCluster := make(map[string]EffectiveConfig, len(effective))
	for _, item := range effective {
		byCluster[item.ClusterID] = item
	}
	if len(clusterIDs) == 0 {
		for _, item := range effective {
			if item.ConfigVersion != configVersion {
				return true
			}
		}
		return false
	}
	scopeSet := make(map[string]bool, len(clusterIDs))
	for _, clusterID := range clusterIDs {
		scopeSet[clusterID] = true
		item, ok := byCluster[clusterID]
		if !ok || item.ConfigVersion != configVersion {
			return true
		}
	}
	for _, item := range effective {
		if !scopeSet[item.ClusterID] {
			return true
		}
	}
	return false
}
