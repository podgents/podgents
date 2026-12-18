package app

import (
	"sort"
	"strings"

	"github.com/podgents/podgents/server/internal/infra"
)

var configSyncSections = map[string]bool{
	"runtime": true,
	"env":     true,
	"secrets": true,
	"image":   true,
}

func sortedSections(values map[string]bool) []string {
	out := make([]string, 0, len(values))
	for _, value := range []string{"runtime", "env", "secrets", "image"} {
		if values[value] {
			out = append(out, value)
		}
	}
	return out
}

func normalizeSyncSections(values []string) (map[string]bool, error) {
	if len(values) == 0 {
		values = []string{"runtime", "env"}
	}
	out := map[string]bool{}
	for _, value := range values {
		value = strings.TrimSpace(value)
		if !configSyncSections[value] {
			return nil, errInvalid("sections", "unknown_section")
		}
		out[value] = true
	}
	if len(out) == 0 {
		return nil, errInvalid("sections", "required")
	}
	return out, nil
}

// partitionSyncedSecretRefs splits candidate secret refs by their owning environment so availability
// checks validate only refs actually copied into the target candidate.
func partitionSyncedSecretRefs(source, candidate ConfigView, syncSecrets bool) (fromSource, fromTarget []SecretRef) {
	if !syncSecrets {
		return nil, AllSecretRefs(candidate.Secrets, candidate.Components)
	}
	fromSource = append(fromSource, candidate.Secrets...)
	sourceComps := make(map[string]bool, len(source.Components))
	for _, comp := range source.Components {
		sourceComps[comp.Name] = true
	}
	for _, comp := range candidate.Components {
		for _, ref := range comp.Secrets {
			scoped := SecretRef{
				Key:           comp.Name + "." + ref.Key,
				SecretID:      ref.SecretID,
				SecretVersion: ref.SecretVersion,
			}
			if sourceComps[comp.Name] {
				fromSource = append(fromSource, scoped)
			} else {
				fromTarget = append(fromTarget, scoped)
			}
		}
	}
	return fromSource, fromTarget
}

func mergeSortedKeys(groups ...[]string) []string {
	seen := map[string]bool{}
	out := make([]string, 0)
	for _, group := range groups {
		for _, key := range group {
			if !seen[key] {
				seen[key] = true
				out = append(out, key)
			}
		}
	}
	sort.Strings(out)
	return out
}

func buildSyncCandidate(app App, source ConfigView, previous *ConfigView, scopeClusterIDs []string,
	sections map[string]bool) (ConfigView, error) {
	candidate := ConfigView{
		AppID: app.ID, EnvironmentID: source.EnvironmentID,
		ServicePort: app.ServicePort, Replicas: 1, Command: []string{}, Args: []string{},
		WorkloadKind: firstNonEmptyStr(app.WorkloadKind, WorkloadKindDeployment),
		Ports:        []ServicePort{}, Cluster: normalizeStoredCluster(app.WorkloadKind, ClusterTopology{}),
		Volumes: []VolumeClaim{}, Components: []ComponentConfig{}, ServiceLinks: []ServiceLink{},
		Env: map[string]string{}, Secrets: []SecretRef{}, ClusterIDs: append([]string{}, scopeClusterIDs...),
	}
	if previous != nil {
		candidate = *previous
		candidate.ID = ""
		candidate.Env = cloneStringMap(previous.Env)
		candidate.Secrets = append([]SecretRef{}, previous.Secrets...)
		candidate.Ports = append([]ServicePort{}, previous.Ports...)
		candidate.Volumes = append([]VolumeClaim{}, previous.Volumes...)
		candidate.Components = append([]ComponentConfig{}, previous.Components...)
		candidate.ServiceLinks = append([]ServiceLink{}, previous.ServiceLinks...)
		candidate.ClusterIDs = append([]string{}, scopeClusterIDs...)
		candidate.DeployIntent = nil
		candidate.Effective = nil
		candidate.Pending = false
	}
	if sections["runtime"] {
		candidate.ServicePort = source.ServicePort
		candidate.Command = append([]string{}, source.Command...)
		candidate.Args = append([]string{}, source.Args...)
		candidate.PreDeployCommand = append([]string{}, source.PreDeployCommand...)
		candidate.Resources = source.Resources
		candidate.Replicas = source.Replicas
		candidate.HealthCheck = source.HealthCheck
		candidate.WorkloadKind = source.WorkloadKind
		candidate.Ports = append([]ServicePort{}, source.Ports...)
		candidate.Cluster = source.Cluster
		candidate.Volumes = append([]VolumeClaim{}, source.Volumes...)
		prevCompSecrets := map[string][]SecretRef{}
		if previous != nil {
			for _, comp := range previous.Components {
				prevCompSecrets[comp.Name] = append([]SecretRef{}, comp.Secrets...)
			}
		}
		syncedComps := make([]ComponentConfig, 0, len(source.Components))
		for _, comp := range source.Components {
			copied := comp
			copied.Secrets = append([]SecretRef{}, prevCompSecrets[comp.Name]...)
			syncedComps = append(syncedComps, copied)
		}
		candidate.Components = syncedComps
		candidate.ServiceLinks = append([]ServiceLink{}, source.ServiceLinks...)
	}
	if sections["env"] {
		candidate.Env = cloneStringMap(source.Env)
	}
	if sections["secrets"] {
		candidate.Secrets = append([]SecretRef{}, source.Secrets...)
		sourceSecrets := make(map[string][]SecretRef, len(source.Components))
		for _, comp := range source.Components {
			sourceSecrets[comp.Name] = comp.Secrets
		}
		syncedComps := make([]ComponentConfig, len(candidate.Components))
		for i, comp := range candidate.Components {
			copied := comp
			if refs, ok := sourceSecrets[comp.Name]; ok {
				copied.Secrets = append([]SecretRef{}, refs...)
			}
			syncedComps[i] = copied
		}
		candidate.Components = syncedComps
	}
	if sections["image"] || candidate.AppVersionID == "" {
		candidate.AppVersionID = source.AppVersionID
		candidate.ImageDigest = source.ImageDigest
		candidate.ImageRef = source.ImageRef
	}
	return candidate, nil
}

func syncWarnings(environment infra.Environment, previous *ConfigView, source ConfigView,
	sections map[string]bool, releaseInFlight bool) []ConfigSyncIssue {
	out := make([]ConfigSyncIssue, 0)
	if len(environment.ClusterIDs) == 0 {
		out = append(out, ConfigSyncIssue{Code: "target_no_clusters"})
	}
	if previous != nil && previous.Pending {
		out = append(out, ConfigSyncIssue{Code: "target_config_pending"})
	}
	if releaseInFlight {
		out = append(out, ConfigSyncIssue{Code: "target_release_in_flight"})
	}
	if !sections["secrets"] && (len(source.Secrets) > 0 || hasComponentSecrets(source.Components)) {
		out = append(out, ConfigSyncIssue{Code: "secrets_kept_target"})
	}
	if !sections["image"] && previous != nil && previous.AppVersionID != source.AppVersionID {
		out = append(out, ConfigSyncIssue{Code: "image_kept_target"})
	}
	return out
}

func scopeClusterIDs(scope infra.ScopeView) []string {
	if scope.Pending != nil {
		return append([]string{}, scope.Pending.ClusterIDs...)
	}
	if len(scope.ClusterIDs) > 0 {
		return append([]string{}, scope.ClusterIDs...)
	}
	return []string{}
}

func configChangeEmpty(change ConfigChange) bool {
	return !change.Initial && !change.Image && len(change.Runtime) == 0 &&
		len(change.Env.Added) == 0 && len(change.Env.Changed) == 0 && len(change.Env.Removed) == 0 &&
		len(change.Secrets.Added) == 0 && len(change.Secrets.Changed) == 0 && len(change.Secrets.Removed) == 0 &&
		len(change.Scope.Added) == 0 && len(change.Scope.Removed) == 0
}

func hasComponentSecrets(components []ComponentConfig) bool {
	for _, comp := range components {
		if len(comp.Secrets) > 0 {
			return true
		}
	}
	return false
}
