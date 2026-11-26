package agent

import (
	"context"
	"sort"
	"strings"
	"time"

	v1 "github.com/podgents/podgents/contracts/go/v1"
)

// ConfigVersion is one entry in the version history: who saved this config when,
// and what changed from the previous one.
//
// The version number still exists (runs record the effective version, restores
// name a target), but it is only an internal identifier: the UI describes an
// entry by time and change summary, not by "vN".
// The full config is not replayed here, and sensitive values never appear
// through this endpoint.
type ConfigVersion struct {
	Version      int       `json:"version"`
	CreatedBy    string    `json:"created_by"`
	CreatedAt    time.Time `json:"created_at"`
	Current      bool      `json:"current"`
	RestoredFrom *int      `json:"restored_from,omitempty"`
	Changes      []string  `json:"changes"`
}

// Change summary field keys: the client renders labels per language; the
// server only provides stable identifiers.
const (
	changeName          = "name"
	changeRuntimeKind   = "runtime_kind"
	changeVisibility    = "visibility"
	changeMachine       = "machine"
	changeTool          = "tool"
	changeModel         = "model"
	changeThinking      = "thinking"
	changeFastMode      = "fast_mode"
	changeLaunchArgs    = "launch_args"
	changeRuntimePool   = "runtime_pool"
	changeRolePrompt    = "role_prompt"
	changeWorkDir       = "work_dir"
	changeEnabled       = "enabled"
	changeSkills        = "skills"
	changeRuntimeSkills = "runtime_skills"
	changeMcp           = "mcp"
	changeVariables     = "variables"
)

// ListVersions returns an agent's config version history (newest first).
//
// Visibility matches agent detail: public, created by the viewer, or the caller
// manages all agents; the history includes creator and change summary and is
// not exposed to other regular members.
func (s *Service) ListVersions(ctx context.Context, workspaceID, agentID, viewerID string,
	managesAny bool) ([]ConfigVersion, error) {

	row, err := s.loadAgent(ctx, workspaceID, agentID)
	if err != nil {
		return nil, err
	}
	if row.Visibility != "public" && row.CreatedBy != viewerID && !managesAny {
		return nil, v1.NewAPIError(v1.ErrNotFound, nil)
	}

	rows, err := s.pool.Query(ctx, `
		SELECT `+configColumns+`, COALESCE(restored_from_version, 0)
		FROM agent_config_versions WHERE agent_id = $1 ORDER BY version ASC`, agentID)
	if err != nil {
		return nil, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	defer rows.Close()

	type snapshot struct {
		cfg      storedConfig
		restored int
	}
	var snapshots []snapshot
	for rows.Next() {
		var restoredFrom int
		cfg, err := scanConfig(rows, &restoredFrom)
		if err != nil {
			return nil, v1.NewAPIError(v1.ErrUnavailable, nil)
		}
		snapshots = append(snapshots, snapshot{cfg: cfg, restored: restoredFrom})
	}
	if err := rows.Err(); err != nil {
		return nil, v1.NewAPIError(v1.ErrUnavailable, nil)
	}

	out := make([]ConfigVersion, 0, len(snapshots))
	for index := len(snapshots) - 1; index >= 0; index-- {
		item := snapshots[index]
		entry := ConfigVersion{
			Version:   item.cfg.Version,
			CreatedBy: item.cfg.CreatedBy,
			CreatedAt: item.cfg.CreatedAt.UTC(),
			Current:   item.cfg.Version == row.ConfigVersion,
			Changes:   []string{},
		}
		if item.restored > 0 {
			source := item.restored
			entry.RestoredFrom = &source
		}
		// The initial version has no predecessor: the change summary stays
		// empty and the UI labels it as the initial config.
		if index > 0 {
			entry.Changes = configChanges(snapshots[index-1].cfg, item.cfg)
		}
		out = append(out, entry)
	}
	return out, nil
}

// RestoreResult is the result of restoring a historical config.
type RestoreResult struct {
	Agent
	// UnrestoredSecrets lists sensitive variable keys whose secret is no
	// longer available and is left empty.
	// The restore still completes, but users must re-enter these keys; it
	// cannot claim a full restore.
	UnrestoredSecrets []string `json:"unrestored_secrets"`
}

// RestoreVersion creates a new config version from a historical snapshot
// (append-only); in-flight runs are unaffected.
//
// Unlike rewriting history, restore deletes no versions: the new version
// records its source, so runs, audit, and version history stay consistent.
// Enabled state and avatar do not roll back with the snapshot: they are not
// part of "what this config changed", and restoring must not stop an agent
// in use.
func (s *Service) RestoreVersion(ctx context.Context, workspaceID, actorID, agentID string, version int,
	ifMatch *int, meta RequestMeta) (RestoreResult, error) {

	if version <= 0 {
		return RestoreResult{}, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "version"})
	}
	row, err := s.loadAgent(ctx, workspaceID, agentID)
	if err != nil {
		return RestoreResult{}, err
	}
	if version == row.ConfigVersion {
		return RestoreResult{}, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{
			"field": "version", "reason": "already_current",
		})
	}
	target, found, err := s.loadConfigVersion(ctx, agentID, version)
	if err != nil {
		return RestoreResult{}, err
	}
	if !found {
		return RestoreResult{}, v1.NewAPIError(v1.ErrNotFound, map[string]any{"field": "version"})
	}

	enabled := row.Enabled
	pool := target.effectivePool()
	write := Write{
		Name: target.Name, RuntimeKind: target.RuntimeKind, Visibility: target.Visibility, Tool: target.Tool,
		Model: target.Model, ThinkingLevel: target.ThinkingLevel, FastMode: target.FastMode,
		LaunchArgs: target.LaunchArgs, RuntimePool: &pool, RolePrompt: target.RolePrompt, WorkDir: target.WorkDir,
		RuntimeSkills: target.RuntimeSkills,
		Enabled:       &enabled, Avatar: row.Avatar, Description: row.Description,
	}
	if target.MachineID != nil {
		write.MachineID = *target.MachineID
	}
	for _, binding := range target.Skills {
		write.Skills = append(write.Skills, binding.ID)
		if binding.FollowLatest {
			write.FollowLatestSkills = append(write.FollowLatestSkills, binding.ID)
		}
	}
	for _, binding := range target.McpServers {
		write.McpServers = append(write.McpServers, binding.ConnectionID)
	}
	unrestored, err := s.restoredVariables(ctx, workspaceID, agentID, target.Variables, &write)
	if err != nil {
		return RestoreResult{}, err
	}

	restored, err := s.saveWith(ctx, workspaceID, actorID, agentID, write, ifMatch, meta,
		saveIntent{restoreFrom: &version})
	if err != nil {
		return RestoreResult{}, err
	}
	return RestoreResult{Agent: restored, UnrestoredSecrets: unrestored}, nil
}

// restoredVariables translates variables from the historical snapshot into
// this write.
//
// Secrets never use keep: keep would take the current value as the historical
// one and restore a different config.
// If the secret still exists, reference it; if cleared, leave it empty and
// report it to the caller.
func (s *Service) restoredVariables(ctx context.Context, workspaceID, agentID string,
	entries []variableEntry, write *Write) ([]string, error) {

	if len(entries) == 0 {
		return []string{}, nil
	}
	available, err := s.availableSecretRefs(ctx, workspaceID, agentID, entries)
	if err != nil {
		return nil, err
	}
	unrestored := make([]string, 0)
	for _, entry := range entries {
		item := VariableWrite{Key: entry.Key, Secret: entry.Secret}
		switch {
		case !entry.Secret && entry.HasValue:
			item.Operation = "set"
			item.Value = entry.Value
		case entry.Secret && entry.HasValue && entry.SecretID != "":
			secretVersion, ok := available[entry.SecretID]
			if !ok {
				// The secret was cleared by a later edit: keep the variable
				// key, the value must be re-entered.
				item.Operation = "clear"
				unrestored = append(unrestored, entry.Key)
			} else {
				item.Operation = "restore"
				item.secretRef = entry.SecretID
				item.refVersion = secretVersion
			}
		default:
			item.Operation = "clear"
		}
		write.Variables = append(write.Variables, item)
	}
	return unrestored, nil
}

// availableSecretRefs returns still-available secret references and their
// versions.
//
// Only secrets of this agent and variable count: cleared, replaced, or
// other-agent references cannot be revived by a restore.
func (s *Service) availableSecretRefs(ctx context.Context, workspaceID, agentID string,
	entries []variableEntry) (map[string]int, error) {

	keyBySecret := make(map[string]string, len(entries))
	ids := make([]string, 0, len(entries))
	for _, entry := range entries {
		if entry.Secret && entry.SecretID != "" {
			keyBySecret[entry.SecretID] = entry.Key
			ids = append(ids, entry.SecretID)
		}
	}
	if len(ids) == 0 {
		return map[string]int{}, nil
	}
	rows, err := s.pool.Query(ctx, `
		SELECT id, secret_version, key_hint FROM secrets
		WHERE workspace_id = $1 AND id = ANY($2::uuid[]) AND cleared_at IS NULL`,
		workspaceID, ids)
	if err != nil {
		return nil, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	defer rows.Close()
	out := make(map[string]int, len(ids))
	for rows.Next() {
		var id, hint string
		var version int
		if err := rows.Scan(&id, &version, &hint); err != nil {
			return nil, v1.NewAPIError(v1.ErrUnavailable, nil)
		}
		key, ok := keyBySecret[id]
		if !ok || hint != "agent:"+agentID+":"+key {
			continue
		}
		out[id] = version
	}
	if err := rows.Err(); err != nil {
		return nil, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	return out, nil
}

// configChanges compares two snapshots and returns the changed field keys.
//
// Only user-visible config is compared: skills by binding set (binding version
// advancing over time is not a change), secrets by reference (re-entering
// counts as a change), so internal counters are not reported as user-visible
// changes.
func configChanges(prev, next storedConfig) []string {
	changes := make([]string, 0, 6)
	add := func(key string, changed bool) {
		if changed {
			changes = append(changes, key)
		}
	}
	sameMachine := (prev.MachineID == nil) == (next.MachineID == nil) &&
		(prev.MachineID == nil || *prev.MachineID == *next.MachineID)
	add(changeName, prev.Name != next.Name)
	add(changeRuntimeKind, prev.RuntimeKind != next.RuntimeKind)
	add(changeVisibility, prev.Visibility != next.Visibility)
	add(changeMachine, !sameMachine)
	add(changeTool, prev.Tool != next.Tool)
	add(changeModel, prev.Model != next.Model)
	add(changeThinking, prev.ThinkingLevel != next.ThinkingLevel)
	add(changeFastMode, prev.FastMode != next.FastMode)
	add(changeLaunchArgs, !sameStrings(prev.LaunchArgs, next.LaunchArgs))
	add(changeRuntimePool, !sameRuntimePool(prev.RuntimePool, next.RuntimePool))
	add(changeRolePrompt, prev.RolePrompt != next.RolePrompt)
	add(changeWorkDir, prev.WorkDir != next.WorkDir)
	add(changeEnabled, prev.Enabled != next.Enabled)
	add(changeSkills, !sameStrings(skillIDs(prev), skillIDs(next)))
	add(changeRuntimeSkills, !sameStrings(runtimeSkillKeys(prev), runtimeSkillKeys(next)))
	add(changeMcp, !sameStrings(mcpIDs(prev), mcpIDs(next)))
	add(changeVariables, !sameStrings(variableKeys(prev), variableKeys(next)))
	return changes
}

func skillIDs(cfg storedConfig) []string {
	out := make([]string, 0, len(cfg.Skills))
	for _, binding := range cfg.Skills {
		suffix := ":pinned"
		if binding.FollowLatest {
			suffix = ":latest"
		}
		out = append(out, binding.ID+suffix)
	}
	return out
}

func mcpIDs(cfg storedConfig) []string {
	out := make([]string, 0, len(cfg.McpServers))
	for _, binding := range cfg.McpServers {
		out = append(out, binding.ConnectionID)
	}
	return out
}

func runtimeSkillKeys(cfg storedConfig) []string {
	out := make([]string, 0, len(cfg.RuntimeSkills))
	for _, item := range cfg.RuntimeSkills {
		state := "on"
		if !item.Enabled {
			state = "off"
		}
		out = append(out, item.Tool+":"+item.Path+":"+state)
	}
	return out
}

func variableKeys(cfg storedConfig) []string {
	out := make([]string, 0, len(cfg.Variables))
	for _, entry := range cfg.Variables {
		value := entry.Value
		if entry.Secret {
			// Secret values are neither echoed nor compared: only a new
			// reference counts as a change.
			value = entry.SecretID
		}
		out = append(out, strings.Join([]string{entry.Key, boolKey(entry.Secret), boolKey(entry.HasValue), value}, "\x00"))
	}
	return out
}

func boolKey(value bool) string {
	if value {
		return "1"
	}
	return "0"
}

// sameStrings compares as unordered sets: bindings and permissions in config
// are order-independent.
func sameStrings(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	left := append([]string(nil), a...)
	right := append([]string(nil), b...)
	sort.Strings(left)
	sort.Strings(right)
	for index := range left {
		if left[index] != right[index] {
			return false
		}
	}
	return true
}
