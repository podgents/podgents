package agent

import (
	"context"
	"strings"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/server/internal/sqlkit"
)

func (s *Service) normalizeSkills(ctx context.Context, workspaceID string, ids, followLatestIDs []string) ([]skillBinding, error) {
	unique := sqlkit.UniqueNonEmpty(ids)
	if len(unique) == 0 {
		return []skillBinding{}, nil
	}
	followSet := make(map[string]bool, len(followLatestIDs))
	for _, id := range followLatestIDs {
		followSet[strings.TrimSpace(id)] = true
	}
	refs, err := s.skills.Refs(ctx, workspaceID, unique)
	if err != nil {
		return nil, err
	}
	out := make([]skillBinding, 0, len(unique))
	for _, id := range unique {
		if _, err := uuid.Parse(id); err != nil {
			return nil, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{
				"field": "skills", "reason": "skill_unavailable", "skill_id": id,
			})
		}
		ref, ok := refs[id]
		if !ok {
			return nil, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{
				"field": "skills", "reason": "skill_unavailable", "skill_id": id,
			})
		}
		if ref.Deleted {
			return nil, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{
				"field": "skills", "reason": "skill_deleted", "skill_id": id,
			})
		}
		out = append(out, skillBinding{ID: ref.ID, Version: ref.Version, FollowLatest: followSet[ref.ID]})
	}
	return out, nil
}

func (s *Service) normalizeMcpServers(ctx context.Context, q sqlkit.Querier, workspaceID string, ids []string) ([]mcpBinding, error) {
	unique := sqlkit.UniqueNonEmpty(ids)
	if len(unique) == 0 {
		return []mcpBinding{}, nil
	}
	type connState struct {
		kind    string
		deleted bool
	}
	found, err := sqlkit.QueryMap(ctx, q, `
		SELECT id, kind, deleted_at IS NOT NULL FROM connections
		WHERE workspace_id = $1 AND id = ANY($2::uuid[])`,
		func(sc sqlkit.Scanner) (string, connState, error) {
			var id string
			var st connState
			err := sc.Scan(&id, &st.kind, &st.deleted)
			return id, st, err
		}, workspaceID, unique)
	if err != nil {
		return nil, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	out := make([]mcpBinding, 0, len(unique))
	for _, id := range unique {
		if _, err := uuid.Parse(id); err != nil {
			return nil, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{
				"field": "mcp_servers", "reason": "connection_unavailable", "connection_id": id,
			})
		}
		st, ok := found[id]
		if !ok {
			return nil, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{
				"field": "mcp_servers", "reason": "connection_unavailable", "connection_id": id,
			})
		}
		if st.deleted {
			return nil, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{
				"field": "mcp_servers", "reason": "connection_deleted", "connection_id": id,
			})
		}
		if st.kind != "mcp" {
			return nil, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{
				"field": "mcp_servers", "reason": "connection_kind_mismatch", "connection_id": id,
			})
		}
		out = append(out, mcpBinding{ConnectionID: id})
	}
	return out, nil
}

// normalizeVariables handles keep/set/clear/restore and seals sensitive values in secrets.
func (s *Service) normalizeVariables(ctx context.Context, tx pgx.Tx, workspaceID, agentID string,
	in []VariableWrite, previous []variableEntry) ([]variableEntry, error) {

	if len(in) > maxVariables {
		return nil, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "variables", "reason": "too_many"})
	}
	prevByKey := make(map[string]variableEntry, len(previous))
	for _, entry := range previous {
		prevByKey[entry.Key] = entry
	}
	seen := make(map[string]struct{}, len(in))
	out := make([]variableEntry, 0, len(in))
	for _, item := range in {
		key := strings.TrimSpace(item.Key)
		if !variableKeyPattern.MatchString(key) {
			return nil, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{
				"field": "variables", "reason": "invalid_key", "key": key,
			})
		}
		if _, ok := seen[key]; ok {
			return nil, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{
				"field": "variables", "reason": "duplicate_key", "key": key,
			})
		}
		seen[key] = struct{}{}
		operation := strings.TrimSpace(item.Operation)
		if operation == "" {
			if strings.TrimSpace(item.Value) != "" {
				operation = "set"
			} else {
				operation = "keep"
			}
		}
		if operation != "keep" && operation != "set" && operation != "clear" && operation != "restore" {
			return nil, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{
				"field": "variables", "reason": "invalid_operation", "key": key,
			})
		}
		entry := variableEntry{Key: key, Secret: item.Secret}
		if operation == "restore" {
			if !item.Secret || item.secretRef == "" {
				return nil, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{
					"field": "variables", "reason": "previous_value_required", "key": key,
				})
			}
			entry.SecretID = item.secretRef
			entry.Version = item.refVersion
			entry.HasValue = true
			out = append(out, entry)
			continue
		}
		prev, hadPrev := prevByKey[key]
		switch operation {
		case "keep":
			if !hadPrev || !prev.HasValue || prev.Secret != item.Secret {
				return nil, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{
					"field": "variables", "reason": "previous_value_required", "key": key,
				})
			}
			entry.Value = prev.Value
			entry.SecretID = prev.SecretID
			entry.Version = prev.Version
			entry.HasValue = prev.HasValue
		case "clear":
			entry.HasValue = false
			if hadPrev && prev.Secret && prev.SecretID != "" {
				entry.Version = prev.Version + 1
			}
		case "set":
			value := item.Value
			if strings.TrimSpace(value) == "" {
				return nil, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{
					"field": "variables", "reason": "value_required", "key": key,
				})
			}
			if utf8.RuneCountInString(value) > maxVariableValue {
				return nil, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{
					"field": "variables", "reason": "value_too_long", "key": key,
				})
			}
			if item.Secret {
				if s.vault == nil {
					return nil, v1.NewAPIError(v1.ErrUnavailable, map[string]any{"reason": "secret_key_not_configured"})
				}
				if isMaskedValue(value) {
					return nil, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{
						"field": "variables", "reason": "masked_value", "key": key,
					})
				}
				version := 1
				if hadPrev && prev.Secret {
					version = prev.Version + 1
				}
				secretID, err := s.storeVariableSecret(ctx, tx, workspaceID, agentID, key, value, version)
				if err != nil {
					return nil, err
				}
				entry.SecretID = secretID
				entry.Version = version
				entry.HasValue = true
			} else {
				entry.Value = value
				entry.HasValue = true
			}
		}
		out = append(out, entry)
	}
	return out, nil
}
