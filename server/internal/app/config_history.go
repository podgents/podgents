package app

import (
	"context"
	"encoding/json"
	"time"

	"github.com/podgents/podgents/server/internal/sqlkit"
)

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

type configPayloadRow struct {
	version int
	payload []byte
	savedBy string
	savedAt time.Time
}

func scanConfigPayloadRow(row sqlkit.Scanner) (configPayloadRow, error) {
	var r configPayloadRow
	err := row.Scan(&r.version, &r.payload, &r.savedBy, &r.savedAt)
	return r, err
}

// VariableHistory returns the timeline of one regular variable across config versions.
func (s *Service) VariableHistory(ctx context.Context, workspaceID, appID, environmentID, key string) ([]VariableRevision, error) {
	if !envKeyPattern.MatchString(key) {
		return nil, errInvalid("key", "invalid_key")
	}
	rows, err := sqlkit.QueryAll(ctx, s.pool, `
		SELECT config_version, env, saved_by, created_at
		FROM (
			SELECT config_version, env, saved_by, created_at
			FROM app_env_configs
			WHERE workspace_id = $1 AND app_id = $2 AND environment_id = $3
			ORDER BY config_version DESC LIMIT $4
		) recent
		ORDER BY config_version ASC`, scanConfigPayloadRow, workspaceID, appID, environmentID, listWindowMax)
	if err != nil {
		return nil, errUnavailable("")
	}
	out := make([]VariableRevision, 0)
	previous, existed := "", false
	for _, r := range rows {
		values := map[string]string{}
		if len(r.payload) > 0 && json.Unmarshal(r.payload, &values) != nil {
			return nil, errUnavailable("invalid_stored_env")
		}
		value, present := values[key]
		switch {
		case present && (!existed || value != previous):
			out = append(out, VariableRevision{ConfigVersion: r.version, Operation: "set", Value: value,
				SavedBy: r.savedBy, SavedAt: r.savedAt.UTC()})
		case !present && existed:
			out = append(out, VariableRevision{ConfigVersion: r.version, Operation: "clear",
				SavedBy: r.savedBy, SavedAt: r.savedAt.UTC()})
		}
		previous, existed = value, present
	}
	return out, nil
}

// SecretHistory returns the timeline of one secret reference across config versions.
func (s *Service) SecretHistory(ctx context.Context, workspaceID, appID, environmentID, key string) ([]SecretRevision, error) {
	if !envKeyPattern.MatchString(key) {
		return nil, errInvalid("key", "invalid_key")
	}
	rows, err := sqlkit.QueryAll(ctx, s.pool, `
		SELECT config_version, secret_refs, saved_by, created_at
		FROM (
			SELECT config_version, secret_refs, saved_by, created_at
			FROM app_env_configs
			WHERE workspace_id = $1 AND app_id = $2 AND environment_id = $3
			ORDER BY config_version DESC LIMIT $4
		) recent
		ORDER BY config_version ASC`, scanConfigPayloadRow, workspaceID, appID, environmentID, listWindowMax)
	if err != nil {
		return nil, errUnavailable("")
	}
	out := make([]SecretRevision, 0)
	var previous *SecretRef
	for _, r := range rows {
		refs := []SecretRef{}
		if len(r.payload) > 0 && json.Unmarshal(r.payload, &refs) != nil {
			return nil, errUnavailable("invalid_stored_secrets")
		}
		var current *SecretRef
		for index := range refs {
			if refs[index].Key == key {
				current = &refs[index]
				break
			}
		}
		switch {
		case current != nil && previous == nil:
			out = append(out, SecretRevision{ConfigVersion: r.version, Operation: "set",
				SecretVersion: current.SecretVersion, SavedBy: r.savedBy, SavedAt: r.savedAt.UTC()})
		case current != nil && (current.SecretID != previous.SecretID || current.SecretVersion != previous.SecretVersion):
			out = append(out, SecretRevision{ConfigVersion: r.version, Operation: "rotate",
				SecretVersion: current.SecretVersion, SavedBy: r.savedBy, SavedAt: r.savedAt.UTC()})
		case current == nil && previous != nil:
			out = append(out, SecretRevision{ConfigVersion: r.version, Operation: "clear",
				SavedBy: r.savedBy, SavedAt: r.savedAt.UTC()})
		}
		previous = current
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
	variables, err := sqlkit.QueryScalars[string](ctx, s.pool, `
		SELECT DISTINCT key FROM (
			SELECT jsonb_object_keys(env) AS key
			FROM app_env_configs
			WHERE workspace_id = $1 AND app_id = $2 AND environment_id = $3
		) keys
		ORDER BY key`, workspaceID, appID, environmentID)
	if err != nil {
		return ConfigKeys{}, errUnavailable("")
	}
	secrets, err := sqlkit.QueryScalars[string](ctx, s.pool, `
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
	return ConfigKeys{
		EnvironmentID: environmentID,
		Variables:     nonNilSlice(variables),
		Secrets:       nonNilSlice(secrets),
	}, nil
}
