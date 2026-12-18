package app

import (
	"reflect"
	"sort"
)

// ConfigChange is the compact change summary stored with a config version.
// It carries keys and field names only; values stay in the immutable snapshot.
type ConfigChange struct {
	Initial bool         `json:"initial,omitempty"`
	Runtime []string     `json:"runtime,omitempty"`
	Image   bool         `json:"image,omitempty"`
	Env     KeySetChange `json:"env"`
	Secrets KeySetChange `json:"secrets"`
	Scope   ScopeChange  `json:"scope"`
}

// KeySetChange describes variable or secret key changes between two versions.
type KeySetChange struct {
	Added   []string `json:"added,omitempty"`
	Changed []string `json:"changed,omitempty"`
	Removed []string `json:"removed,omitempty"`
}

// ScopeChange describes clusters entering or leaving the saved scope.
type ScopeChange struct {
	Added   []string `json:"added,omitempty"`
	Removed []string `json:"removed,omitempty"`
}

// ConfigOrigin records how a version was produced.
type ConfigOrigin struct {
	Kind                string `json:"kind"`
	SourceEnvironmentID string `json:"source_environment_id,omitempty"`
	SourceConfigVersion int    `json:"source_config_version,omitempty"`
}

// ConfigDiff is the readable diff returned for comparison and sync preview.
type ConfigDiff struct {
	Initial bool          `json:"initial,omitempty"`
	Runtime []FieldDiff   `json:"runtime,omitempty"`
	Image   *FieldDiff    `json:"image,omitempty"`
	Env     EnvKeyDiff    `json:"env"`
	Secrets SecretKeyDiff `json:"secrets"`
	Scope   ScopeChange   `json:"scope"`
}

// FieldDiff is one changed runtime or image field.
type FieldDiff struct {
	Field string `json:"field"`
	From  any    `json:"from,omitempty"`
	To    any    `json:"to,omitempty"`
}

// EnvKeyDiff lists regular variable changes with their values.
type EnvKeyDiff struct {
	Added   []EnvValue  `json:"added,omitempty"`
	Changed []EnvChange `json:"changed,omitempty"`
	Removed []EnvValue  `json:"removed,omitempty"`
}

// EnvValue is a variable key and value.
type EnvValue struct {
	Key   string `json:"key"`
	Value string `json:"value"`
}

// EnvChange is a variable value change.
type EnvChange struct {
	Key  string `json:"key"`
	From string `json:"from"`
	To   string `json:"to"`
}

// SecretKeyDiff lists secret reference changes without plaintext.
type SecretKeyDiff struct {
	Added       []SecretVersion `json:"added,omitempty"`
	Changed     []SecretChange  `json:"changed,omitempty"`
	Removed     []SecretVersion `json:"removed,omitempty"`
	Unavailable []string        `json:"unavailable,omitempty"`
}

// SecretVersion identifies one referenced secret version.
type SecretVersion struct {
	Key           string `json:"key"`
	SecretVersion int    `json:"secret_version"`
}

// SecretChange identifies a secret reference rotation.
type SecretChange struct {
	Key         string `json:"key"`
	FromVersion int    `json:"from_version"`
	ToVersion   int    `json:"to_version"`
}

// DiffConfigs compares two config snapshots. A nil previous snapshot marks the initial version.
func DiffConfigs(previous, next *ConfigView) (ConfigChange, ConfigDiff) {
	change := ConfigChange{Env: KeySetChange{}, Secrets: KeySetChange{}, Scope: ScopeChange{}}
	diff := ConfigDiff{Env: EnvKeyDiff{}, Secrets: SecretKeyDiff{}, Scope: ScopeChange{}}
	if next == nil {
		return change, diff
	}
	if previous == nil {
		change.Initial = true
		diff.Initial = true
		for _, key := range sortedMapKeys(next.Env) {
			change.Env.Added = append(change.Env.Added, key)
			diff.Env.Added = append(diff.Env.Added, EnvValue{Key: key, Value: next.Env[key]})
		}
		for _, ref := range sortedSecretRefs(next.Secrets) {
			change.Secrets.Added = append(change.Secrets.Added, ref.Key)
			diff.Secrets.Added = append(diff.Secrets.Added, SecretVersion{Key: ref.Key, SecretVersion: ref.SecretVersion})
		}
		for _, clusterID := range sortedCopy(next.ClusterIDs) {
			change.Scope.Added = append(change.Scope.Added, clusterID)
			diff.Scope.Added = append(diff.Scope.Added, clusterID)
		}
		return change, diff
	}

	if previous.AppVersionID != next.AppVersionID {
		change.Image = true
		diff.Image = &FieldDiff{
			Field: "app_version_id",
			From:  appVersionDiffValue(previous),
			To:    appVersionDiffValue(next),
		}
	}
	change.Runtime = diffRuntime(previous, next, &diff)

	previousEnv, nextEnv := previous.Env, next.Env
	if previousEnv == nil {
		previousEnv = map[string]string{}
	}
	if nextEnv == nil {
		nextEnv = map[string]string{}
	}
	for _, key := range sortedMapKeys(nextEnv) {
		value := nextEnv[key]
		old, existed := previousEnv[key]
		switch {
		case !existed:
			change.Env.Added = append(change.Env.Added, key)
			diff.Env.Added = append(diff.Env.Added, EnvValue{Key: key, Value: value})
		case old != value:
			change.Env.Changed = append(change.Env.Changed, key)
			diff.Env.Changed = append(diff.Env.Changed, EnvChange{Key: key, From: old, To: value})
		}
	}
	for _, key := range sortedMapKeys(previousEnv) {
		if _, exists := nextEnv[key]; !exists {
			change.Env.Removed = append(change.Env.Removed, key)
			diff.Env.Removed = append(diff.Env.Removed, EnvValue{Key: key, Value: previousEnv[key]})
		}
	}

	previousSecrets := secretRefMap(previous.Secrets)
	nextSecrets := secretRefMap(next.Secrets)
	for _, key := range sortedMapKeys(nextSecrets) {
		ref := nextSecrets[key]
		old, existed := previousSecrets[key]
		switch {
		case !existed:
			change.Secrets.Added = append(change.Secrets.Added, key)
			diff.Secrets.Added = append(diff.Secrets.Added, SecretVersion{Key: key, SecretVersion: ref.SecretVersion})
		case old.SecretID != ref.SecretID || old.SecretVersion != ref.SecretVersion:
			change.Secrets.Changed = append(change.Secrets.Changed, key)
			diff.Secrets.Changed = append(diff.Secrets.Changed, SecretChange{
				Key: key, FromVersion: old.SecretVersion, ToVersion: ref.SecretVersion,
			})
		}
	}
	for _, key := range sortedMapKeys(previousSecrets) {
		if _, exists := nextSecrets[key]; !exists {
			change.Secrets.Removed = append(change.Secrets.Removed, key)
			diff.Secrets.Removed = append(diff.Secrets.Removed, SecretVersion{
				Key: key, SecretVersion: previousSecrets[key].SecretVersion,
			})
		}
	}

	previousScope := stringSet(previous.ClusterIDs)
	nextScope := stringSet(next.ClusterIDs)
	for _, clusterID := range sortedCopy(next.ClusterIDs) {
		if !previousScope[clusterID] {
			change.Scope.Added = append(change.Scope.Added, clusterID)
			diff.Scope.Added = append(diff.Scope.Added, clusterID)
		}
	}
	for _, clusterID := range sortedCopy(previous.ClusterIDs) {
		if !nextScope[clusterID] {
			change.Scope.Removed = append(change.Scope.Removed, clusterID)
			diff.Scope.Removed = append(diff.Scope.Removed, clusterID)
		}
	}
	return change, diff
}

func diffRuntime(previous, next *ConfigView, diff *ConfigDiff) []string {
	fields := []struct {
		name     string
		from, to any
	}{
		{"service_port", previous.ServicePort, next.ServicePort},
		{"command", previous.Command, next.Command},
		{"args", previous.Args, next.Args},
		{"pre_deploy_command", previous.PreDeployCommand, next.PreDeployCommand},
		{"resources", previous.Resources, next.Resources},
		{"replicas", previous.Replicas, next.Replicas},
		{"health_check", previous.HealthCheck, next.HealthCheck},
		{"workload_kind", previous.WorkloadKind, next.WorkloadKind},
		{"ports", previous.Ports, next.Ports},
		{"cluster", previous.Cluster, next.Cluster},
		{"volumes", previous.Volumes, next.Volumes},
		{"components", previous.Components, next.Components},
		{"service_links", previous.ServiceLinks, next.ServiceLinks},
	}
	changed := make([]string, 0)
	for _, field := range fields {
		if reflect.DeepEqual(field.from, field.to) {
			continue
		}
		changed = append(changed, field.name)
		diff.Runtime = append(diff.Runtime, FieldDiff{Field: field.name, From: field.from, To: field.to})
	}
	return changed
}

func appVersionDiffValue(item *ConfigView) string {
	if item == nil {
		return ""
	}
	if item.ImageDigest != "" {
		return item.ImageDigest
	}
	return item.AppVersionID
}

func secretRefMap(refs []SecretRef) map[string]SecretRef {
	out := make(map[string]SecretRef, len(refs))
	for _, ref := range refs {
		out[ref.Key] = ref
	}
	return out
}

func sortedSecretRefs(refs []SecretRef) []SecretRef {
	out := append([]SecretRef{}, refs...)
	sort.Slice(out, func(i, j int) bool { return out[i].Key < out[j].Key })
	return out
}
