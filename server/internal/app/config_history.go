package app

import (
	"context"
	"encoding/json"
	"reflect"
	"sort"
	"time"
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
		for _, key := range sortedKeys(next.Env) {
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

	previousEnv := previous.Env
	if previousEnv == nil {
		previousEnv = map[string]string{}
	}
	nextEnv := next.Env
	if nextEnv == nil {
		nextEnv = map[string]string{}
	}
	for _, key := range sortedKeys(nextEnv) {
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
	for _, key := range sortedKeys(previousEnv) {
		if _, exists := nextEnv[key]; !exists {
			change.Env.Removed = append(change.Env.Removed, key)
			diff.Env.Removed = append(diff.Env.Removed, EnvValue{Key: key, Value: previousEnv[key]})
		}
	}

	previousSecrets := secretRefMap(previous.Secrets)
	nextSecrets := secretRefMap(next.Secrets)
	for _, key := range sortedSecretRefKeys(nextSecrets) {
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
	for _, key := range sortedSecretRefKeys(previousSecrets) {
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
		name string
		from any
		to   any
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

func sortedSecretRefKeys(refs map[string]SecretRef) []string {
	keys := make([]string, 0, len(refs))
	for key := range refs {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return keys
}

func sortedKeys(values map[string]string) []string {
	keys := make([]string, 0, len(values))
	for key := range values {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return keys
}

func stringSet(values []string) map[string]bool {
	out := make(map[string]bool, len(values))
	for _, value := range values {
		out[value] = true
	}
	return out
}

// ConfigComparison is a comparison between two config versions.
type ConfigComparison struct {
	From    int        `json:"from"`
	To      int        `json:"to"`
	Changes ConfigDiff `json:"changes"`
}

// DiffConfigVersions compares two immutable config versions. from=0 compares against an empty config.
func (s *Service) DiffConfigVersions(ctx context.Context, workspaceID, appID, environmentID string, from, to int) (ConfigComparison, error) {
	if to <= 0 {
		return ConfigComparison{}, errInvalid("to", "must_be_positive")
	}
	next, err := s.loadConfigVersion(ctx, s.pool, workspaceID, appID, environmentID, to)
	if err != nil {
		return ConfigComparison{}, err
	}
	var previous *ConfigView
	if from > 0 {
		previous, err = s.loadConfigVersion(ctx, s.pool, workspaceID, appID, environmentID, from)
		if err != nil {
			return ConfigComparison{}, err
		}
	}
	_, diff := DiffConfigs(previous, next)
	diff.Secrets.Unavailable = s.AllSecretRefsAvailable(ctx, workspaceID, appID, environmentID, next.Secrets, next.Components)
	return ConfigComparison{From: from, To: to, Changes: diff}, nil
}

// VariableRevision is one change to a regular environment variable.
type VariableRevision struct {
	ConfigVersion int       `json:"config_version"`
	Operation     string    `json:"operation"`
	Value         string    `json:"value,omitempty"`
	SavedBy       string    `json:"saved_by"`
	SavedAt       time.Time `json:"saved_at"`
}

// SecretRevision is one change to a secret reference; it never carries plaintext.
type SecretRevision struct {
	ConfigVersion int       `json:"config_version"`
	Operation     string    `json:"operation"`
	SecretVersion int       `json:"secret_version,omitempty"`
	SavedBy       string    `json:"saved_by"`
	SavedAt       time.Time `json:"saved_at"`
}

// VariableHistory returns the timeline of one regular variable across config versions.
func (s *Service) VariableHistory(ctx context.Context, workspaceID, appID, environmentID, key string) ([]VariableRevision, error) {
	if !envKeyPattern.MatchString(key) {
		return nil, errInvalid("key", "invalid_key")
	}
	rows, err := s.pool.Query(ctx, `
		SELECT config_version, env, saved_by, created_at
		FROM (
			SELECT config_version, env, saved_by, created_at
			FROM app_env_configs
			WHERE workspace_id = $1 AND app_id = $2 AND environment_id = $3
			ORDER BY config_version DESC LIMIT $4
		) recent
		ORDER BY config_version ASC`,
		workspaceID, appID, environmentID, listWindowMax)
	if err != nil {
		return nil, errUnavailable("")
	}
	defer rows.Close()
	out := make([]VariableRevision, 0)
	previous, existed := "", false
	for rows.Next() {
		var version int
		var envJSON []byte
		var savedBy string
		var savedAt time.Time
		if err := rows.Scan(&version, &envJSON, &savedBy, &savedAt); err != nil {
			return nil, errUnavailable("")
		}
		values := map[string]string{}
		if len(envJSON) > 0 {
			if err := json.Unmarshal(envJSON, &values); err != nil {
				return nil, errUnavailable("invalid_stored_env")
			}
		}
		value, present := values[key]
		switch {
		case present && (!existed || value != previous):
			out = append(out, VariableRevision{ConfigVersion: version, Operation: "set", Value: value,
				SavedBy: savedBy, SavedAt: savedAt.UTC()})
		case !present && existed:
			out = append(out, VariableRevision{ConfigVersion: version, Operation: "clear",
				SavedBy: savedBy, SavedAt: savedAt.UTC()})
		}
		previous, existed = value, present
	}
	if err := rows.Err(); err != nil {
		return nil, errUnavailable("")
	}
	return out, nil
}

// SecretHistory returns the timeline of one secret reference across config versions.
func (s *Service) SecretHistory(ctx context.Context, workspaceID, appID, environmentID, key string) ([]SecretRevision, error) {
	if !envKeyPattern.MatchString(key) {
		return nil, errInvalid("key", "invalid_key")
	}
	rows, err := s.pool.Query(ctx, `
		SELECT config_version, secret_refs, saved_by, created_at
		FROM (
			SELECT config_version, secret_refs, saved_by, created_at
			FROM app_env_configs
			WHERE workspace_id = $1 AND app_id = $2 AND environment_id = $3
			ORDER BY config_version DESC LIMIT $4
		) recent
		ORDER BY config_version ASC`,
		workspaceID, appID, environmentID, listWindowMax)
	if err != nil {
		return nil, errUnavailable("")
	}
	defer rows.Close()
	out := make([]SecretRevision, 0)
	var previous *SecretRef
	for rows.Next() {
		var version int
		var refsJSON []byte
		var savedBy string
		var savedAt time.Time
		if err := rows.Scan(&version, &refsJSON, &savedBy, &savedAt); err != nil {
			return nil, errUnavailable("")
		}
		refs := []SecretRef{}
		if len(refsJSON) > 0 {
			if err := json.Unmarshal(refsJSON, &refs); err != nil {
				return nil, errUnavailable("invalid_stored_secrets")
			}
		}
		current := (*SecretRef)(nil)
		for index := range refs {
			if refs[index].Key == key {
				current = &refs[index]
				break
			}
		}
		switch {
		case current != nil && previous == nil:
			out = append(out, SecretRevision{ConfigVersion: version, Operation: "set",
				SecretVersion: current.SecretVersion, SavedBy: savedBy, SavedAt: savedAt.UTC()})
		case current != nil && (current.SecretID != previous.SecretID || current.SecretVersion != previous.SecretVersion):
			out = append(out, SecretRevision{ConfigVersion: version, Operation: "rotate",
				SecretVersion: current.SecretVersion, SavedBy: savedBy, SavedAt: savedAt.UTC()})
		case current == nil && previous != nil:
			out = append(out, SecretRevision{ConfigVersion: version, Operation: "clear",
				SavedBy: savedBy, SavedAt: savedAt.UTC()})
		}
		previous = current
	}
	if err := rows.Err(); err != nil {
		return nil, errUnavailable("")
	}
	return out, nil
}

// ConfigKeys lists every variable and secret key that appeared in any saved version.
type ConfigKeys struct {
	EnvironmentID string   `json:"environment_id"`
	Variables     []string `json:"variables"`
	Secrets       []string `json:"secrets"`
}

// ListConfigKeys returns keys across all versions so removed keys remain inspectable.
func (s *Service) ListConfigKeys(ctx context.Context, workspaceID, appID, environmentID string) (ConfigKeys, error) {
	if _, err := s.Get(ctx, workspaceID, appID); err != nil {
		return ConfigKeys{}, err
	}
	item := ConfigKeys{EnvironmentID: environmentID}
	rows, err := s.pool.Query(ctx, `
		SELECT DISTINCT key FROM (
			SELECT jsonb_object_keys(env) AS key
			FROM app_env_configs
			WHERE workspace_id = $1 AND app_id = $2 AND environment_id = $3
		) keys
		ORDER BY key`, workspaceID, appID, environmentID)
	if err != nil {
		return ConfigKeys{}, errUnavailable("")
	}
	for rows.Next() {
		var key string
		if err := rows.Scan(&key); err != nil {
			rows.Close()
			return ConfigKeys{}, errUnavailable("")
		}
		item.Variables = append(item.Variables, key)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return ConfigKeys{}, errUnavailable("")
	}
	rows.Close()

	secretRows, err := s.pool.Query(ctx, `
		SELECT DISTINCT ref->>'key'
		FROM app_env_configs c
		CROSS JOIN LATERAL jsonb_array_elements(
			CASE WHEN jsonb_typeof(c.secret_refs) = 'array' THEN c.secret_refs ELSE '[]'::jsonb END
		) ref
		WHERE c.workspace_id = $1 AND c.app_id = $2 AND c.environment_id = $3
		  AND coalesce(ref->>'key', '') <> ''
		ORDER BY 1`, workspaceID, appID, environmentID)
	if err != nil {
		return ConfigKeys{}, errUnavailable("")
	}
	defer secretRows.Close()
	for secretRows.Next() {
		var key string
		if err := secretRows.Scan(&key); err != nil {
			return ConfigKeys{}, errUnavailable("")
		}
		item.Secrets = append(item.Secrets, key)
	}
	if err := secretRows.Err(); err != nil {
		return ConfigKeys{}, errUnavailable("")
	}
	if item.Variables == nil {
		item.Variables = []string{}
	}
	if item.Secrets == nil {
		item.Secrets = []string{}
	}
	return item, nil
}
