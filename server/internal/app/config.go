package app

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/server/internal/audit"
	"github.com/podgents/podgents/server/internal/connection"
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

// Resources is the per-container resource spec; nil means reuse the previous version.
type Resources struct {
	CPURequestMillicores *int64 `json:"cpu_request_millicores,omitempty"`
	CPULimitMillicores   *int64 `json:"cpu_limit_millicores,omitempty"`
	MemoryRequestBytes   *int64 `json:"memory_request_bytes,omitempty"`
	MemoryLimitBytes     *int64 `json:"memory_limit_bytes,omitempty"`
}

const (
	HealthCheckHTTP = "http"
	HealthCheckTCP  = "tcp"
	HealthCheckExec = "exec"
)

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

// SecretInput is a write intent for a sensitive value. value is write-only; secret_ref references an existing secret.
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

// SaveConfig saves a new config version. Saving alone does not change runtime; deploy_now only records a deploy intent.
func (s *Service) SaveConfig(ctx context.Context, workspaceID, appID, environmentID, actorUserID string,
	in ConfigInput, meta RequestMeta) (ConfigView, error) {
	app, err := s.Get(ctx, workspaceID, appID)
	if err != nil {
		return ConfigView{}, err
	}
	if _, err := uuid.Parse(environmentID); err != nil {
		return ConfigView{}, errInvalid("environment_id", "invalid_uuid")
	}
	var environmentExists bool
	if err := s.pool.QueryRow(ctx, `
		SELECT EXISTS (SELECT 1 FROM environments WHERE workspace_id = $1 AND id = $2)`,
		workspaceID, environmentID).Scan(&environmentExists); err != nil {
		return ConfigView{}, errUnavailable("")
	}
	if !environmentExists {
		return ConfigView{}, errNotFound("environment_not_found")
	}

	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return ConfigView{}, errUnavailable("")
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if err := acquireConfigLock(ctx, tx, appID, environmentID); err != nil {
		return ConfigView{}, err
	}
	previous, err := s.latestConfigFrom(ctx, tx, workspaceID, appID, environmentID)
	if err != nil && !errors.Is(err, errConfigMissing) {
		return ConfigView{}, err
	}
	if errors.Is(err, errConfigMissing) {
		previous = nil
	}
	latestVersion := 0
	if previous != nil {
		latestVersion = previous.ConfigVersion
	}
	if in.Origin.ConfigVersion != latestVersion {
		return ConfigView{}, errPrecondition(latestVersion, in.Origin.ConfigVersion)
	}

	origin := ConfigOrigin{Kind: "save"}
	if in.RestoreFromConfigVersion > 0 {
		if in.RestoreFromConfigVersion > latestVersion || latestVersion == 0 {
			return ConfigView{}, errInvalid("restore_from_config_version", "unknown_version")
		}
		if _, err := s.loadConfigVersion(ctx, tx, workspaceID, appID, environmentID, in.RestoreFromConfigVersion); err != nil {
			return ConfigView{}, err
		}
		origin = ConfigOrigin{Kind: "restore", SourceConfigVersion: in.RestoreFromConfigVersion}
	}

	appVersionID := strings.TrimSpace(in.AppVersionID)
	if appVersionID == "" && previous != nil {
		appVersionID = previous.AppVersionID
	}
	var versionDigest, versionRef string
	if appVersionID != "" {
		err = tx.QueryRow(ctx, `
			SELECT image_digest, image_ref FROM app_versions
			WHERE workspace_id = $1 AND app_id = $2 AND id = $3`,
			workspaceID, appID, appVersionID).Scan(&versionDigest, &versionRef)
		if errors.Is(err, pgx.ErrNoRows) {
			return ConfigView{}, errInvalid("app_version_id", "app_version_not_found")
		}
		if err != nil {
			return ConfigView{}, errUnavailable("")
		}
	} else if in.DeployNow {
		return ConfigView{}, errInvalid("app_version_id", "required")
	}

	servicePort := app.ServicePort
	replicas := 1
	command := []string{}
	args := []string{}
	preDeployCommand := []string{}
	resources := Resources{}
	health := HealthCheck{}
	workloadKind := app.WorkloadKind
	if workloadKind == "" {
		workloadKind = WorkloadKindDeployment
	}
	ports := []ServicePort{}
	cluster := ClusterTopology{PodAntiAffinity: AntiAffinityNone, PodManagementPolicy: PodManagementOrderedReady}
	volumes := []VolumeClaim{}
	components := []ComponentConfig{}
	serviceLinks := []ServiceLink{}
	envValues := map[string]string{}
	secretRefs := []SecretRef{}
	clusterIDs := []string{}
	if previous != nil {
		servicePort = previous.ServicePort
		replicas = previous.Replicas
		command = previous.Command
		args = previous.Args
		preDeployCommand = previous.PreDeployCommand
		resources = previous.Resources
		health = previous.HealthCheck
		if previous.WorkloadKind != "" {
			workloadKind = previous.WorkloadKind
		}
		ports = append([]ServicePort{}, previous.Ports...)
		cluster = previous.Cluster
		volumes = append([]VolumeClaim{}, previous.Volumes...)
		components = append([]ComponentConfig{}, previous.Components...)
		serviceLinks = append([]ServiceLink{}, previous.ServiceLinks...)
		for key, value := range previous.Env {
			envValues[key] = value
		}
		secretRefs = previous.Secrets
		clusterIDs = previous.ClusterIDs
	}
	if in.ServicePort != nil {
		if err := validatePort(*in.ServicePort); err != nil {
			return ConfigView{}, err
		}
		servicePort = *in.ServicePort
	}
	if in.Replicas != nil {
		if *in.Replicas < 0 || *in.Replicas > maxReplicas {
			return ConfigView{}, errInvalid("replicas", "out_of_range")
		}
		replicas = *in.Replicas
	}
	if in.Command != nil {
		if command, err = validateCommand("command", *in.Command); err != nil {
			return ConfigView{}, err
		}
	}
	if in.Args != nil {
		if args, err = validateCommand("args", *in.Args); err != nil {
			return ConfigView{}, err
		}
	}
	if in.PreDeployCommand != nil {
		if preDeployCommand, err = validateCommand("pre_deploy_command", *in.PreDeployCommand); err != nil {
			return ConfigView{}, err
		}
	}
	if in.Resources != nil {
		if err := validateResources(*in.Resources); err != nil {
			return ConfigView{}, err
		}
		resources = *in.Resources
	}
	if in.HealthCheck != nil {
		normalized, err := normalizeHealthCheck("health_check", *in.HealthCheck)
		if err != nil {
			return ConfigView{}, err
		}
		health = normalized
	}
	if in.WorkloadKind != nil {
		workloadKind, err = normalizeWorkloadKind("workload_kind", *in.WorkloadKind)
		if err != nil {
			return ConfigView{}, err
		}
	}
	if in.Ports != nil {
		ports = *in.Ports
	}
	if ports, err = validateServicePorts("ports", ports); err != nil {
		return ConfigView{}, err
	}
	if in.Cluster != nil {
		cluster = *in.Cluster
	}
	if cluster, err = validateClusterTopology("cluster", workloadKind, cluster); err != nil {
		return ConfigView{}, err
	}
	if err := validateClusterRuntimeConstraints("cluster", cluster, resources, replicas); err != nil {
		return ConfigView{}, err
	}
	if in.Volumes != nil {
		volumes = *in.Volumes
	}
	if volumes, err = validateVolumes("volumes", workloadKind, volumes); err != nil {
		return ConfigView{}, err
	}
	if previous != nil {
		if err := validateVolumeChanges("volumes", previous.Volumes, volumes); err != nil {
			return ConfigView{}, err
		}
	}
	if in.Components != nil {
		components = *in.Components
	}
	if components, err = validateComponents(components); err != nil {
		return ConfigView{}, err
	}
	previousComponents := map[string]ComponentConfig{}
	if previous != nil {
		for _, item := range previous.Components {
			previousComponents[item.Name] = item
		}
		for _, item := range components {
			old, exists := previousComponents[item.Name]
			if !exists {
				continue
			}
			if err := validateVolumeChanges("components.volumes", old.Volumes, item.Volumes); err != nil {
				return ConfigView{}, err
			}
		}
	}
	if in.Components != nil {
		for idx := range components {
			comp := &components[idx]
			if err := validateConnectionTx(ctx, tx, workspaceID, "components.registry_connection_id",
				comp.RegistryConnectionID, "registry"); err != nil {
				return ConfigView{}, err
			}
			var prevPtr *ComponentConfig
			if old, exists := previousComponents[comp.Name]; exists {
				prevPtr = &old
			}
			resolvedSecrets, err := s.resolveComponentSecrets(ctx, tx, workspaceID, appID, environmentID, *comp, prevPtr)
			if err != nil {
				return ConfigView{}, err
			}
			comp.Secrets = resolvedSecrets
			comp.SecretOps = nil
		}
	}
	serviceName := app.ServiceName
	if serviceName == "" {
		serviceName = DeriveServiceName(app.Name, appID)
	}
	if err := s.serviceNameConflicts(ctx, tx, workspaceID, appID, environmentID,
		serviceName, workloadKind, cluster, components); err != nil {
		return ConfigView{}, err
	}
	if in.ServiceLinks != nil {
		serviceLinks = *in.ServiceLinks
	}
	if serviceLinks, err = s.validateServiceLinks(ctx, tx, workspaceID, appID, serviceLinks); err != nil {
		return ConfigView{}, err
	}
	for _, item := range in.Env {
		key := strings.TrimSpace(item.Key)
		if !envKeyPattern.MatchString(key) {
			return ConfigView{}, errInvalid("env.key", "invalid_key")
		}
		switch item.ValueOperation {
		case "keep":
			if _, ok := envValues[key]; !ok {
				return ConfigView{}, errInvalid("env", "keep_requires_existing")
			}
		case "set":
			if connection.IsMaskedSecret(item.Value) {
				return ConfigView{}, errInvalid("env.value", "masked_value")
			}
			if len(item.Value) > maxEnvValue {
				return ConfigView{}, errInvalid("env.value", "too_long")
			}
			envValues[key] = item.Value
		case "clear":
			delete(envValues, key)
		default:
			return ConfigView{}, errInvalid("env.value_operation", "must_be_keep_set_or_clear")
		}
	}

	secretRefs, err = s.applySecretOperations(ctx, tx, workspaceID, appID, environmentID,
		secretRefs, in.Secrets)
	if err != nil {
		return ConfigView{}, err
	}

	// Deploy scope: explicit input is written in the same transaction as the config version.
	if s.scopes == nil {
		return ConfigView{}, errUnavailable("scope_directory_unavailable")
	}
	if in.ClusterIDs != nil {
		scope, err := s.scopes.SaveScopeTx(ctx, tx, workspaceID, appID, environmentID, actorUserID,
			infra.ScopeInput{Mode: in.ScopeMode, ClusterIDs: *in.ClusterIDs}, meta)
		if err != nil {
			return ConfigView{}, err
		}
		if scope.Pending != nil {
			clusterIDs = append([]string{}, scope.Pending.ClusterIDs...)
		} else if len(scope.ClusterIDs) > 0 {
			clusterIDs = append([]string{}, scope.ClusterIDs...)
		}
	} else {
		scope, err := s.scopes.GetScopeTx(ctx, tx, workspaceID, appID, environmentID)
		if err != nil {
			return ConfigView{}, err
		}
		if scope.Pending != nil {
			clusterIDs = append([]string{}, scope.Pending.ClusterIDs...)
		} else if len(scope.ClusterIDs) > 0 {
			clusterIDs = append([]string{}, scope.ClusterIDs...)
		}
	}

	candidate := ConfigView{
		AppID: appID, EnvironmentID: environmentID,
		AppVersionID: appVersionID, ImageDigest: versionDigest, ImageRef: versionRef,
		ServicePort: servicePort, Command: command, Args: args, PreDeployCommand: preDeployCommand,
		Resources: resources, Replicas: replicas, HealthCheck: health,
		WorkloadKind: workloadKind, Ports: ports, Cluster: cluster, Volumes: volumes,
		Components: components, ServiceLinks: serviceLinks,
		Env: envValues, Secrets: secretRefs,
		ClusterIDs: clusterIDs,
	}
	summary, _ := DiffConfigs(previous, &candidate)
	candidate.ChangeSummary = summary
	candidate.Origin = origin

	var intent *DeployIntent
	if in.DeployNow {
		if len(clusterIDs) == 0 {
			return ConfigView{}, errInvalid("cluster_ids", "deploy_requires_target")
		}
		allSecrets := AllSecretRefs(secretRefs, components)
		intent = &DeployIntent{
			Requested: true, Status: "pending_release", RequestedAt: s.now(), RequestedBy: actorUserID,
			AppVersionID: appVersionID, ConfigVersion: latestVersion + 1,
			ClusterIDs: sortedCopy(clusterIDs), SecretRefs: secretRefList(allSecrets),
		}
		intent.SnapshotDigest = SnapshotDigest(appID, environmentID, appVersionID, latestVersion+1,
			versionDigest, allSecrets, clusterIDs)
	}

	configID, err := s.insertConfigVersionTx(ctx, tx, workspaceID, appID, environmentID, actorUserID,
		latestVersion+1, candidate, intent, meta)
	if err != nil {
		return ConfigView{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return ConfigView{}, errUnavailable("")
	}
	s.emit(ctx, v1.EventEnvelope{
		WorkspaceID: workspaceID,
		Type:        v1.EventAppConfigSaved,
		Subject:     v1.Subject{AppID: appID},
		Causality:   v1.Causality{TraceID: traceOr(meta.TraceID, meta.RequestID), CorrelationID: configID},
		Payload: mustPayload(v1.AppConfigSavedPayload{
			EnvironmentID: environmentID, ConfigVersion: int64(latestVersion + 1), AppVersionID: appVersionID,
			DeployIntent: in.DeployNow, Pending: true,
		}),
	})
	return s.GetConfig(ctx, workspaceID, appID, environmentID)
}

func acquireConfigLock(ctx context.Context, tx pgx.Tx, appID, environmentID string) error {
	if _, err := tx.Exec(ctx, `
		SELECT pg_advisory_xact_lock(hashtextextended($1 || ':' || $2, 0))`,
		appID, environmentID); err != nil {
		return errUnavailable("")
	}
	return nil
}

// insertConfigVersionTx writes one immutable config snapshot, its audit entry and the deploy intent.
func (s *Service) insertConfigVersionTx(ctx context.Context, tx pgx.Tx, workspaceID, appID, environmentID,
	actorUserID string, configVersion int, item ConfigView, intent *DeployIntent, meta RequestMeta) (string, error) {
	envJSON, err := json.Marshal(item.Env)
	if err != nil {
		return "", errInvalid("env", "invalid")
	}
	secretJSON, err := json.Marshal(item.Secrets)
	if err != nil {
		return "", errInvalid("secrets", "invalid")
	}
	resourcesJSON, err := json.Marshal(item.Resources)
	if err != nil {
		return "", errInvalid("resources", "invalid")
	}
	healthJSON, err := json.Marshal(item.HealthCheck)
	if err != nil {
		return "", errInvalid("health_check", "invalid")
	}
	summaryJSON, err := json.Marshal(item.ChangeSummary)
	if err != nil {
		return "", errInvalid("change_summary", "invalid")
	}
	originJSON, err := json.Marshal(item.Origin)
	if err != nil {
		return "", errInvalid("origin", "invalid")
	}
	var intentJSON []byte
	if intent != nil {
		if intentJSON, err = json.Marshal(intent); err != nil {
			return "", errInvalid("deploy_intent", "invalid")
		}
	}
	topologyJSON, err := json.Marshal(storedTopology{
		Ports:        item.Ports,
		Cluster:      item.Cluster,
		Volumes:      item.Volumes,
		Components:   item.Components,
		ServiceLinks: item.ServiceLinks,
	})
	if err != nil {
		return "", errInvalid("topology", "invalid")
	}
	workloadKind := item.WorkloadKind
	if workloadKind == "" {
		workloadKind = WorkloadKindDeployment
	}
	var configID string
	if err := tx.QueryRow(ctx, `
		INSERT INTO app_env_configs (workspace_id, app_id, environment_id, config_version, app_version_id,
		                             service_port, command, args, pre_deploy_command, resources, replicas, health_check,
		                             workload_kind, topology, env,
		                             secret_refs, cluster_ids, deploy_intent, change_summary, origin, saved_by)
		VALUES ($1,$2,$3,$4,NULLIF($5,'')::uuid,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17,$18,$19,$20,$21)
		RETURNING id::text`,
		workspaceID, appID, environmentID, configVersion, item.AppVersionID, item.ServicePort,
		item.Command, item.Args, item.PreDeployCommand, resourcesJSON, item.Replicas, healthJSON,
		workloadKind, topologyJSON, envJSON, secretJSON,
		item.ClusterIDs, intentJSON, summaryJSON, originJSON, actorUserID).Scan(&configID); err != nil {
		return "", errUnavailable("")
	}
	action := "app.config.saved"
	if item.Origin.Kind == "sync" {
		action = "app.config.synced"
	}
	if err := audit.Write(ctx, tx, audit.Entry{
		WorkspaceID: workspaceID, ActorKind: "user", ActorID: actorUserID,
		Action: action, TargetKind: "app_env_config", TargetID: configID,
		RequestID: meta.RequestID, TraceID: meta.TraceID,
		Details: map[string]any{
			"app_id": appID, "environment_id": environmentID, "config_version": configVersion,
			"app_version_id": item.AppVersionID, "deploy_now": intent != nil,
			"secret_keys": secretKeyList(item.Secrets), "cluster_ids": item.ClusterIDs,
			"origin": item.Origin,
		},
	}); err != nil {
		return "", errUnavailable("")
	}
	return configID, nil
}

func sortedCopy(values []string) []string {
	out := append([]string{}, values...)
	sort.Strings(out)
	return out
}

func secretRefList(refs []SecretRef) []string {
	out := make([]string, 0, len(refs))
	for _, ref := range refs {
		out = append(out, ref.Key+"@"+itoa(ref.SecretVersion))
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

func itoa(value int) string { return strconv.Itoa(value) }

func validateCommand(field string, values []string) ([]string, error) {
	if len(values) > maxCommandParts {
		return nil, errInvalid(field, "too_many_parts")
	}
	out := make([]string, 0, len(values))
	for _, value := range values {
		if len(value) > maxCommandLength || strings.ContainsRune(value, '\x00') {
			return nil, errInvalid(field, "invalid_value")
		}
		out = append(out, value)
	}
	return out, nil
}

func validateResources(in Resources) error {
	nonNegative := func(field string, value *int64, max int64) error {
		if value == nil {
			return nil
		}
		if *value < 0 || *value > max {
			return errInvalid(field, "out_of_range")
		}
		return nil
	}
	if err := nonNegative("resources.cpu_request_millicores", in.CPURequestMillicores, maxCPU); err != nil {
		return err
	}
	if err := nonNegative("resources.cpu_limit_millicores", in.CPULimitMillicores, maxCPU); err != nil {
		return err
	}
	if err := nonNegative("resources.memory_request_bytes", in.MemoryRequestBytes, maxMemoryBytes); err != nil {
		return err
	}
	if err := nonNegative("resources.memory_limit_bytes", in.MemoryLimitBytes, maxMemoryBytes); err != nil {
		return err
	}
	if in.CPURequestMillicores != nil && in.CPULimitMillicores != nil &&
		*in.CPURequestMillicores > *in.CPULimitMillicores {
		return errInvalid("resources", "request_exceeds_limit")
	}
	if in.MemoryRequestBytes != nil && in.MemoryLimitBytes != nil &&
		*in.MemoryRequestBytes > *in.MemoryLimitBytes {
		return errInvalid("resources", "request_exceeds_limit")
	}
	return nil
}

func validateHealthCheck(in HealthCheck) error {
	_, err := normalizeHealthCheck("health_check", in)
	return err
}

func normalizeHealthCheck(field string, in HealthCheck) (HealthCheck, error) {
	out := HealthCheck{
		Type:                strings.ToLower(strings.TrimSpace(in.Type)),
		Path:                strings.TrimSpace(in.Path),
		Port:                in.Port,
		InitialDelaySeconds: in.InitialDelaySeconds,
		PeriodSeconds:       in.PeriodSeconds,
		TimeoutSeconds:      in.TimeoutSeconds,
		FailureThreshold:    in.FailureThreshold,
	}
	if len(in.Command) > 0 {
		out.Command = append([]string{}, in.Command...)
	}
	for sub, value := range map[string]int{
		field + ".initial_delay_seconds": out.InitialDelaySeconds,
		field + ".period_seconds":        out.PeriodSeconds,
		field + ".timeout_seconds":       out.TimeoutSeconds,
		field + ".failure_threshold":     out.FailureThreshold,
	} {
		if value < 0 || value > 86400 {
			return HealthCheck{}, errInvalid(sub, "out_of_range")
		}
	}
	kind := ResolveHealthCheckType(out)
	switch kind {
	case "":
		return HealthCheck{
			InitialDelaySeconds: out.InitialDelaySeconds,
			PeriodSeconds:       out.PeriodSeconds,
			TimeoutSeconds:      out.TimeoutSeconds,
			FailureThreshold:    out.FailureThreshold,
		}, nil
	case HealthCheckHTTP:
		if out.Path == "" || !strings.HasPrefix(out.Path, "/") || len(out.Path) > 1024 || strings.ContainsAny(out.Path, " \t\r\n\x00") {
			return HealthCheck{}, errInvalid(field+".path", "must_start_with_slash")
		}
		if out.Port < 0 || out.Port > 65535 {
			return HealthCheck{}, errInvalid(field+".port", "out_of_range")
		}
		if len(out.Command) > 0 {
			return HealthCheck{}, errInvalid(field+".command", "unexpected_for_http_probe")
		}
		out.Type = HealthCheckHTTP
		out.Command = nil
		return out, nil
	case HealthCheckTCP:
		if out.Port < 0 || out.Port > 65535 {
			return HealthCheck{}, errInvalid(field+".port", "out_of_range")
		}
		if out.Path != "" {
			return HealthCheck{}, errInvalid(field+".path", "unexpected_for_tcp_probe")
		}
		if len(out.Command) > 0 {
			return HealthCheck{}, errInvalid(field+".command", "unexpected_for_tcp_probe")
		}
		out.Type = HealthCheckTCP
		out.Path = ""
		out.Command = nil
		return out, nil
	case HealthCheckExec:
		cmd, err := validateCommand(field+".command", out.Command)
		if err != nil {
			return HealthCheck{}, err
		}
		if len(cmd) == 0 || strings.TrimSpace(cmd[0]) == "" {
			return HealthCheck{}, errInvalid(field+".command", "required")
		}
		if out.Path != "" {
			return HealthCheck{}, errInvalid(field+".path", "unexpected_for_exec_probe")
		}
		if out.Port != 0 {
			return HealthCheck{}, errInvalid(field+".port", "unexpected_for_exec_probe")
		}
		out.Type = HealthCheckExec
		out.Path = ""
		out.Port = 0
		out.Command = cmd
		return out, nil
	default:
		return HealthCheck{}, errInvalid(field+".type", "must_be_http_tcp_or_exec")
	}
}

func (s *Service) resolveComponentSecrets(ctx context.Context, tx pgx.Tx, workspaceID, appID, environmentID string,
	comp ComponentConfig, previous *ComponentConfig) ([]SecretRef, error) {
	var refs []SecretRef
	if comp.Secrets == nil {
		if previous != nil {
			refs = append([]SecretRef{}, previous.Secrets...)
		}
	} else {
		seen := map[string]bool{}
		refs = make([]SecretRef, 0, len(comp.Secrets))
		for _, ref := range comp.Secrets {
			if seen[ref.Key] {
				return nil, errInvalid("components.secrets.key", "duplicate_key")
			}
			seen[ref.Key] = true
			resolved, err := s.resolveSecretRef(ctx, tx, workspaceID, appID, environmentID, ref.Key, ref.SecretID)
			if err != nil {
				return nil, err
			}
			if resolved.SecretVersion != ref.SecretVersion {
				return nil, v1.NewAPIError(v1.ErrSecretRefUnavailable, map[string]any{"key": comp.Name + "." + ref.Key})
			}
			refs = append(refs, resolved)
		}
		if previous != nil {
			opKeys := make(map[string]bool, len(comp.SecretOps))
			for _, op := range comp.SecretOps {
				opKeys[strings.TrimSpace(op.Key)] = true
			}
			// Preserve previous refs targeted by secret_ops so rotation increments version and clear revokes the DB row;
			// revoke any previously bound secret omitted from both secrets and secret_ops.
			for _, prevRef := range previous.Secrets {
				if seen[prevRef.Key] {
					continue
				}
				if opKeys[prevRef.Key] {
					refs = append(refs, prevRef)
					continue
				}
				if err := s.clearSecret(ctx, tx, workspaceID, appID, environmentID, prevRef.SecretID); err != nil {
					return nil, err
				}
			}
		}
	}
	if len(comp.SecretOps) > 0 {
		var err error
		refs, err = s.applySecretOperations(ctx, tx, workspaceID, appID, environmentID, refs, comp.SecretOps)
		if err != nil {
			return nil, err
		}
	}
	if refs == nil {
		refs = []SecretRef{}
	}
	sort.Slice(refs, func(i, j int) bool { return refs[i].Key < refs[j].Key })
	return refs, nil
}

// applySecretOperations applies keep/set/clear to the previous version's secret refs.
// set keeps the old ciphertext (historical versions and rollbacks can still reference it by version);
// clear revokes the removed ciphertext so historical versions referencing it fail explicitly at release/rollback instead of using the current value.
func (s *Service) applySecretOperations(ctx context.Context, tx pgx.Tx, workspaceID, appID, environmentID string,
	refs []SecretRef, operations []SecretInput) ([]SecretRef, error) {
	byKey := map[string]SecretRef{}
	order := make([]string, 0, len(refs))
	for _, ref := range refs {
		if _, exists := byKey[ref.Key]; !exists {
			order = append(order, ref.Key)
		}
		byKey[ref.Key] = ref
	}
	for _, item := range operations {
		key := strings.TrimSpace(item.Key)
		if !envKeyPattern.MatchString(key) {
			return nil, errInvalid("secrets.key", "invalid_key")
		}
		current, hasCurrent := byKey[key]
		switch item.Operation {
		case "keep":
			if !hasCurrent {
				return nil, errInvalid("secrets", "keep_requires_existing")
			}
			resolved, err := s.resolveSecretRef(ctx, tx, workspaceID, appID, environmentID, key, current.SecretID)
			if err != nil {
				return nil, err
			}
			if resolved.SecretVersion != current.SecretVersion {
				return nil, v1.NewAPIError(v1.ErrSecretRefUnavailable, map[string]any{"key": key})
			}
		case "set":
			value := item.Value
			secretRef := strings.TrimSpace(item.SecretRef)
			switch {
			case value != "" && secretRef != "":
				return nil, errInvalid("secrets", "value_and_secret_ref_conflict")
			case value != "":
				if connection.IsMaskedSecret(value) {
					return nil, errInvalid("secrets.value", "masked_value")
				}
				if len(value) > maxSecretValue {
					return nil, errInvalid("secrets.value", "too_long")
				}
				version := 1
				if hasCurrent {
					version = current.SecretVersion + 1
				}
				secretID, err := s.storeEnvSecret(ctx, tx, workspaceID, appID, environmentID, key, value, version)
				if err != nil {
					return nil, err
				}
				ref := SecretRef{Key: key, SecretID: secretID, SecretVersion: version}
				// Changing a value does not revoke the old ciphertext: historical config versions (and rollbacks) still reference the old value by version.
				// Only an explicit clear revokes the ciphertext of the removed version.
				if !hasCurrent {
					order = append(order, key)
				}
				byKey[key] = ref
			case secretRef != "":
				ref, err := s.resolveSecretRef(ctx, tx, workspaceID, appID, environmentID, key, secretRef)
				if err != nil {
					return nil, err
				}
				if !hasCurrent {
					order = append(order, key)
				}
				byKey[key] = ref
			default:
				return nil, errInvalid("secrets", "set_requires_value_or_secret_ref")
			}
		case "clear":
			if !hasCurrent {
				continue
			}
			if err := s.clearSecret(ctx, tx, workspaceID, appID, environmentID, current.SecretID); err != nil {
				return nil, err
			}
			delete(byKey, key)
			for index, existing := range order {
				if existing == key {
					order = append(order[:index], order[index+1:]...)
					break
				}
			}
		default:
			return nil, errInvalid("secrets.operation", "must_be_keep_set_or_clear")
		}
	}
	out := make([]SecretRef, 0, len(byKey))
	for _, key := range order {
		if ref, ok := byKey[key]; ok {
			out = append(out, ref)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Key < out[j].Key })
	return out, nil
}

func (s *Service) storeEnvSecret(ctx context.Context, tx pgx.Tx, workspaceID, appID, environmentID,
	key, value string, version int) (string, error) {
	if s.vault == nil {
		return "", errUnavailable("secret_key_not_configured")
	}
	sealed, err := s.vault.Seal([]byte(value))
	if err != nil {
		return "", errUnavailable("secret_encryption_failed")
	}
	var id string
	if err := tx.QueryRow(ctx, `
		INSERT INTO secrets (workspace_id, purpose, app_id, environment_id, key_hint, ciphertext, key_version, secret_version)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8) RETURNING id::text`,
		workspaceID, secretPurposeName, appID, environmentID, key, sealed, s.vault.Version(), version).Scan(&id); err != nil {
		return "", errUnavailable("")
	}
	return id, nil
}

func (s *Service) resolveSecretRef(ctx context.Context, tx pgx.Tx, workspaceID, appID, environmentID, key, secretRef string) (SecretRef, error) {
	if _, err := uuid.Parse(secretRef); err != nil {
		return SecretRef{}, errInvalid("secrets.secret_ref", "invalid_uuid")
	}
	var version int
	var cleared *time.Time
	err := tx.QueryRow(ctx, `
		SELECT secret_version, cleared_at FROM secrets
		WHERE workspace_id = $1 AND id = $2
		  AND purpose = $3 AND app_id = $4 AND environment_id = $5`,
		workspaceID, secretRef, secretPurposeName, appID, environmentID).Scan(&version, &cleared)
	if errors.Is(err, pgx.ErrNoRows) {
		return SecretRef{}, v1.NewAPIError(v1.ErrSecretRefUnavailable, map[string]any{"key": key})
	}
	if err != nil {
		return SecretRef{}, errUnavailable("")
	}
	if cleared != nil {
		return SecretRef{}, v1.NewAPIError(v1.ErrSecretRefUnavailable, map[string]any{"key": key})
	}
	return SecretRef{Key: key, SecretID: secretRef, SecretVersion: version}, nil
}

func (s *Service) clearSecret(ctx context.Context, tx pgx.Tx, workspaceID, appID, environmentID, secretID string) error {
	if secretID == "" {
		return nil
	}
	if _, err := tx.Exec(ctx, `
		UPDATE secrets SET cleared_at = coalesce(cleared_at, now()), updated_at = now()
		WHERE workspace_id = $1 AND id = $2
		  AND purpose = $3 AND app_id = $4 AND environment_id = $5`,
		workspaceID, secretID, secretPurposeName, appID, environmentID); err != nil {
		return errUnavailable("")
	}
	return nil
}

var errConfigMissing = errors.New("config not saved")

func (s *Service) latestConfig(ctx context.Context, workspaceID, appID, environmentID string) (*ConfigView, error) {
	return s.latestConfigFrom(ctx, s.pool, workspaceID, appID, environmentID)
}

func (s *Service) latestConfigFrom(ctx context.Context, q rowQuerier, workspaceID, appID, environmentID string) (*ConfigView, error) {
	var version int
	err := q.QueryRow(ctx, `
		SELECT config_version FROM app_env_configs
		WHERE workspace_id = $1 AND app_id = $2 AND environment_id = $3
		ORDER BY config_version DESC LIMIT 1`, workspaceID, appID, environmentID).Scan(&version)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, errConfigMissing
	}
	if err != nil {
		return nil, errUnavailable("")
	}
	return s.loadConfigVersion(ctx, q, workspaceID, appID, environmentID, version)
}

// GetConfig returns the latest config version and its effective state; not_found when never saved.
func (s *Service) GetConfig(ctx context.Context, workspaceID, appID, environmentID string) (ConfigView, error) {
	var version int
	err := s.pool.QueryRow(ctx, `
		SELECT config_version FROM app_env_configs
		WHERE workspace_id = $1 AND app_id = $2 AND environment_id = $3
		ORDER BY config_version DESC LIMIT 1`, workspaceID, appID, environmentID).Scan(&version)
	if errors.Is(err, pgx.ErrNoRows) {
		return ConfigView{}, errNotFound("config_not_saved")
	}
	if err != nil {
		return ConfigView{}, errUnavailable("")
	}
	return s.GetConfigVersion(ctx, workspaceID, appID, environmentID, version)
}

// GetConfigVersion returns the given config version; used for history comparison and rollback display.
func (s *Service) GetConfigVersion(ctx context.Context, workspaceID, appID, environmentID string, version int) (ConfigView, error) {
	item, err := s.loadConfigVersion(ctx, s.pool, workspaceID, appID, environmentID, version)
	if err != nil {
		return ConfigView{}, err
	}
	item.UnavailableSecrets = s.AllSecretRefsAvailable(ctx, workspaceID, appID, environmentID, item.Secrets, item.Components)
	scope, err := s.scopes.GetScope(ctx, workspaceID, appID, environmentID)
	if err != nil {
		return ConfigView{}, err
	}
	item.Scope = scope
	effective, err := s.effectiveConfigs(ctx, workspaceID, appID, environmentID)
	if err != nil {
		return ConfigView{}, err
	}
	item.Effective = effective
	item.Pending = isPending(item.ConfigVersion, item.ClusterIDs, effective)
	return *item, nil
}

func (s *Service) loadConfigVersion(ctx context.Context, q rowQuerier, workspaceID, appID, environmentID string, version int) (*ConfigView, error) {
	if version <= 0 {
		return nil, errInvalid("config_version", "must_be_positive")
	}
	var item ConfigView
	var envJSON, secretJSON, resourcesJSON, healthJSON, topologyJSON, intentJSON, summaryJSON, originJSON []byte
	var clusterIDs []string
	err := q.QueryRow(ctx, `
		SELECT c.id, c.app_id, c.environment_id, c.config_version, coalesce(c.app_version_id::text, ''),
		       coalesce(v.image_digest, ''), coalesce(v.image_ref, ''), c.service_port, c.command, c.args,
		       c.pre_deploy_command, c.resources,
		       c.replicas, c.health_check, c.workload_kind, c.topology, c.env, c.secret_refs, c.cluster_ids, c.deploy_intent,
		       c.change_summary, c.origin, c.saved_by, c.created_at
		FROM app_env_configs c LEFT JOIN app_versions v ON v.id = c.app_version_id
		WHERE c.workspace_id = $1 AND c.app_id = $2 AND c.environment_id = $3 AND c.config_version = $4`,
		workspaceID, appID, environmentID, version).Scan(&item.ID, &item.AppID, &item.EnvironmentID,
		&item.ConfigVersion, &item.AppVersionID, &item.ImageDigest, &item.ImageRef, &item.ServicePort,
		&item.Command, &item.Args, &item.PreDeployCommand, &resourcesJSON, &item.Replicas, &healthJSON,
		&item.WorkloadKind, &topologyJSON, &envJSON, &secretJSON,
		&clusterIDs, &intentJSON, &summaryJSON, &originJSON, &item.SavedBy, &item.SavedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, errNotFound("config_version_not_found")
	}
	if err != nil {
		return nil, errUnavailable("")
	}
	item.SavedAt = item.SavedAt.UTC()
	item.Command = nonNilStrings(item.Command)
	item.Args = nonNilStrings(item.Args)
	item.PreDeployCommand = nonNilStrings(item.PreDeployCommand)
	item.Env = map[string]string{}
	if len(envJSON) > 0 {
		if err := json.Unmarshal(envJSON, &item.Env); err != nil {
			return nil, errUnavailable("invalid_stored_env")
		}
	}
	item.Secrets = []SecretRef{}
	if len(secretJSON) > 0 {
		if err := json.Unmarshal(secretJSON, &item.Secrets); err != nil {
			return nil, errUnavailable("invalid_stored_secrets")
		}
	}
	item.Resources = Resources{}
	if len(resourcesJSON) > 0 {
		if err := json.Unmarshal(resourcesJSON, &item.Resources); err != nil {
			return nil, errUnavailable("invalid_stored_resources")
		}
	}
	item.HealthCheck = HealthCheck{}
	if len(healthJSON) > 0 {
		if err := json.Unmarshal(healthJSON, &item.HealthCheck); err != nil {
			return nil, errUnavailable("invalid_stored_health_check")
		}
	}
	if item.WorkloadKind == "" {
		item.WorkloadKind = WorkloadKindDeployment
	}
	var topo storedTopology
	if len(topologyJSON) > 0 {
		if err := json.Unmarshal(topologyJSON, &topo); err != nil {
			return nil, errUnavailable("invalid_stored_topology")
		}
	}
	item.Ports = nonNilPorts(topo.Ports)
	item.Cluster = normalizeStoredCluster(item.WorkloadKind, topo.Cluster)
	item.Volumes = nonNilVolumes(topo.Volumes)
	item.Components = nonNilComponents(topo.Components)
	item.ServiceLinks = nonNilServiceLinks(topo.ServiceLinks)
	item.ClusterIDs = nonNilStrings(clusterIDs)
	if len(intentJSON) > 0 {
		var intent DeployIntent
		if err := json.Unmarshal(intentJSON, &intent); err == nil {
			item.DeployIntent = &intent
		}
	}
	if len(summaryJSON) > 0 {
		if err := json.Unmarshal(summaryJSON, &item.ChangeSummary); err != nil {
			return nil, errUnavailable("invalid_stored_change_summary")
		}
	}
	if len(originJSON) > 0 {
		if err := json.Unmarshal(originJSON, &item.Origin); err != nil {
			return nil, errUnavailable("invalid_stored_origin")
		}
	}
	if item.Origin.Kind == "" {
		item.Origin.Kind = "save"
	}
	return &item, nil
}

func nonNilStrings(values []string) []string {
	if values == nil {
		return []string{}
	}
	return values
}

func (s *Service) effectiveConfigs(ctx context.Context, workspaceID, appID, environmentID string) ([]EffectiveConfig, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT id::text, cluster_id::text, coalesce(config_version, 0),
		       coalesce(app_version_id::text, ''), coalesce(last_release_id::text, '')
		FROM deployment_targets
		WHERE workspace_id = $1 AND app_id = $2 AND environment_id = $3 AND state <> 'exited'
		ORDER BY cluster_id`, workspaceID, appID, environmentID)
	if err != nil {
		return nil, errUnavailable("")
	}
	defer rows.Close()
	out := make([]EffectiveConfig, 0)
	for rows.Next() {
		var item EffectiveConfig
		if err := rows.Scan(&item.TargetID, &item.ClusterID, &item.ConfigVersion,
			&item.AppVersionID, &item.ReleaseID); err != nil {
			return nil, errUnavailable("")
		}
		out = append(out, item)
	}
	if err := rows.Err(); err != nil {
		return nil, errUnavailable("")
	}
	return out, nil
}

// isPending reports whether a config version does not exactly match all active targets in the saved scope.
// Missing targets, mismatched versions, and active targets outside the saved scope all count as pending.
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

// ListConfigVersions returns config history in descending order. before=0 starts from the latest version.
func (s *Service) ListConfigVersions(ctx context.Context, workspaceID, appID, environmentID string, before, limit int) ([]ConfigVersionSummary, error) {
	// Pagination window: callers may request offset+limit+1 to detect "more";
	// this only caps memory, no longer clamping the window back to the default 50.
	if limit <= 0 {
		limit = 50
	}
	if limit > listWindowMax {
		limit = listWindowMax
	}
	rows, err := s.pool.Query(ctx, `
		SELECT config_version, environment_id::text, coalesce(app_version_id::text, ''), deploy_intent IS NOT NULL,
		       change_summary, origin, saved_by, created_at
		FROM app_env_configs
		WHERE workspace_id = $1 AND app_id = $2 AND environment_id = $3
		  AND ($4 = 0 OR config_version < $4)
		ORDER BY config_version DESC LIMIT $5`, workspaceID, appID, environmentID, before, limit)
	if err != nil {
		return nil, errUnavailable("")
	}
	defer rows.Close()
	out := make([]ConfigVersionSummary, 0, limit)
	for rows.Next() {
		var item ConfigVersionSummary
		var summaryJSON, originJSON []byte
		if err := rows.Scan(&item.ConfigVersion, &item.EnvironmentID, &item.AppVersionID, &item.DeployIntent,
			&summaryJSON, &originJSON, &item.SavedBy, &item.SavedAt); err != nil {
			return nil, errUnavailable("")
		}
		item.SavedAt = item.SavedAt.UTC()
		if len(summaryJSON) > 0 {
			if err := json.Unmarshal(summaryJSON, &item.ChangeSummary); err != nil {
				return nil, errUnavailable("invalid_stored_change_summary")
			}
		}
		if len(originJSON) > 0 {
			if err := json.Unmarshal(originJSON, &item.Origin); err != nil {
				return nil, errUnavailable("invalid_stored_origin")
			}
		}
		if item.Origin.Kind == "" {
			item.Origin.Kind = "save"
		}
		out = append(out, item)
	}
	if err := rows.Err(); err != nil {
		return nil, errUnavailable("")
	}
	return out, nil
}

// SnapshotDigest is the stable digest of a release snapshot: same image, config version, secret refs and target scope yield the same value.
// Save-and-deploy and the actual release share this implementation; both digests must match byte for byte.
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
	refs := secretRefList(secretRefs)
	clusters := sortedCopy(clusterIDs)
	raw, _ := json.Marshal(payload{
		AppID: appID, EnvironmentID: environmentID, AppVersionID: appVersionID,
		ConfigVersion: configVersion, ImageDigest: imageDigest, SecretRefs: refs, ClusterIDs: clusters,
	})
	sum := sha256.Sum256(raw)
	return "sha256:" + hex.EncodeToString(sum[:])
}

// SecretValues returns plaintext for a set of historical secret refs owned by the given app and environment.
//
// It verifies purpose, workspace, app, environment, and (secret_id, secret_version): if a ref belongs to another
// resource, was revoked (clear), or its version no longer matches, it returns secret_ref_unavailable.
func (s *Service) SecretValues(ctx context.Context, workspaceID, appID, environmentID string, refs []SecretRef) (map[string]string, error) {
	return s.secretValuesFrom(ctx, s.pool, workspaceID, appID, environmentID, refs)
}

func (s *Service) secretValuesFrom(ctx context.Context, q rowQuerier, workspaceID, appID, environmentID string, refs []SecretRef) (map[string]string, error) {
	out := make(map[string]string, len(refs))
	if len(refs) == 0 {
		return out, nil
	}
	if s.vault == nil {
		return nil, errUnavailable("secret_key_not_configured")
	}
	for _, ref := range refs {
		var ciphertext []byte
		var version int
		var cleared *time.Time
		err := q.QueryRow(ctx, `
			SELECT ciphertext, secret_version, cleared_at FROM secrets
			WHERE workspace_id = $1 AND id = $2
			  AND purpose = $3 AND app_id = $4 AND environment_id = $5`,
			workspaceID, ref.SecretID, secretPurposeName, appID, environmentID).
			Scan(&ciphertext, &version, &cleared)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, v1.NewAPIError(v1.ErrSecretRefUnavailable, map[string]any{"key": ref.Key})
		}
		if err != nil {
			return nil, errUnavailable("")
		}
		if cleared != nil || version != ref.SecretVersion {
			return nil, v1.NewAPIError(v1.ErrSecretRefUnavailable, map[string]any{"key": ref.Key})
		}
		plaintext, err := s.vault.Open(ciphertext)
		if err != nil {
			return nil, v1.NewAPIError(v1.ErrSecretRefUnavailable, map[string]any{"key": ref.Key})
		}
		out[ref.Key] = string(plaintext)
	}
	return out, nil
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

// AllSecretRefsAvailable checks both primary and component secret references scoped to the app and environment.
func (s *Service) AllSecretRefsAvailable(ctx context.Context, workspaceID, appID, environmentID string, primary []SecretRef, components []ComponentConfig) []string {
	return s.secretRefsAvailable(ctx, s.pool, workspaceID, appID, environmentID, AllSecretRefs(primary, components))
}

// SecretRefsAvailable only checks whether a set of refs is currently readable (pre-validation), returning no plaintext.
func (s *Service) SecretRefsAvailable(ctx context.Context, workspaceID, appID, environmentID string, refs []SecretRef) []string {
	return s.secretRefsAvailable(ctx, s.pool, workspaceID, appID, environmentID, refs)
}

// SecretRefsAvailableTx reads the same check inside the caller's transaction.
func (s *Service) SecretRefsAvailableTx(ctx context.Context, tx pgx.Tx, workspaceID, appID, environmentID string, refs []SecretRef) []string {
	return s.secretRefsAvailable(ctx, tx, workspaceID, appID, environmentID, refs)
}

func (s *Service) secretRefsAvailable(ctx context.Context, q rowQuerier, workspaceID, appID, environmentID string, refs []SecretRef) []string {
	missing := make([]string, 0)
	for _, ref := range refs {
		var version int
		var cleared *time.Time
		err := q.QueryRow(ctx, `
			SELECT secret_version, cleared_at FROM secrets
			WHERE workspace_id = $1 AND id = $2
			  AND purpose = $3 AND app_id = $4 AND environment_id = $5`,
			workspaceID, ref.SecretID, secretPurposeName, appID, environmentID).
			Scan(&version, &cleared)
		if err != nil || cleared != nil || version != ref.SecretVersion {
			missing = append(missing, ref.Key)
		}
	}
	sort.Strings(missing)
	return missing
}

// MarkDeployIntentReleased marks a "save and deploy" intent as consumed by the actual release.
// It only updates the intent of the given config version; runtime is unchanged and deployment_targets is not written.
func (s *Service) MarkDeployIntentReleased(ctx context.Context, workspaceID, appID, environmentID string,
	configVersion int, releaseID string) error {
	var intentJSON []byte
	err := s.pool.QueryRow(ctx, `
		SELECT deploy_intent FROM app_env_configs
		WHERE workspace_id = $1 AND app_id = $2 AND environment_id = $3 AND config_version = $4`,
		workspaceID, appID, environmentID, configVersion).Scan(&intentJSON)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return errUnavailable("")
	}
	if len(intentJSON) == 0 || string(intentJSON) == "null" {
		return nil
	}
	var intent DeployIntent
	if err := json.Unmarshal(intentJSON, &intent); err != nil {
		return errUnavailable("deploy_intent_corrupted")
	}
	intent.Status = "released"
	if _, err := s.pool.Exec(ctx, `
		UPDATE app_env_configs
		SET deploy_intent = jsonb_set(jsonb_set(deploy_intent, '{status}', '"released"'),
		                              '{release_id}', to_jsonb($5::text))
		WHERE workspace_id = $1 AND app_id = $2 AND environment_id = $3 AND config_version = $4
		  AND deploy_intent IS NOT NULL`,
		workspaceID, appID, environmentID, configVersion, releaseID); err != nil {
		return errUnavailable("")
	}
	return nil
}
