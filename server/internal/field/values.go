package field

import (
	"context"
	"encoding/json"
	"time"

	"github.com/jackc/pgx/v5"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/server/internal/sqlkit"
)

// SetValues validates and stores all custom field values of a resource in one transaction.
func (s *Service) SetValues(ctx context.Context, tx pgx.Tx, workspaceID, resourceKind, resourceID, actorID string, values map[string]json.RawMessage) error {
	if !allowedKinds[resourceKind] {
		return v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "resource_kind"})
	}
	defList, err := sqlkit.QueryAll(ctx, tx, `
		SELECT `+definitionColumns+`
		FROM field_definitions
		WHERE workspace_id = $1 AND resource_kind = $2 AND deleted_at IS NULL`,
		scanDefinition, workspaceID, resourceKind)
	if err != nil {
		return v1.NewAPIError(v1.ErrInternal, nil)
	}

	definitions := make(map[string]Definition, len(defList))
	required := make(map[string]bool)
	for _, item := range defList {
		definitions[item.ID] = item
		if item.Required {
			required[item.ID] = true
		}
	}
	for fieldID, raw := range values {
		definition, ok := definitions[fieldID]
		if !ok {
			return v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": fieldID, "reason": "unknown_or_deleted_field"})
		}
		if _, err := validateValue(definition, raw); err != nil {
			return err
		}
	}
	for fieldID := range required {
		if _, ok := values[fieldID]; !ok {
			return v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{
				"field": definitions[fieldID].Key, "reason": "required",
			})
		}
	}

	batch := &pgx.Batch{}
	for fieldID, raw := range values {
		definition := definitions[fieldID]
		snapshot := sqlkit.MarshalJSONOr(map[string]any{
			"id": definition.ID, "key": definition.Key, "label": definition.Label,
			"field_type": definition.FieldType, "options": definition.Options,
			"required": definition.Required, "version": definition.Version,
		}, []byte("{}"))
		batch.Queue(`
			INSERT INTO field_values (workspace_id, resource_kind, resource_id, field_id, definition_snapshot, value, updated_by)
			VALUES ($1,$2,$3,$4,$5,$6,$7)
			ON CONFLICT (workspace_id, resource_kind, resource_id, field_id) DO UPDATE
			SET definition_snapshot = EXCLUDED.definition_snapshot, value = EXCLUDED.value,
			    updated_by = EXCLUDED.updated_by, updated_at = now()`,
			workspaceID, resourceKind, resourceID, fieldID, snapshot, []byte(raw), actorID)
	}
	if err := sqlkit.ExecBatch(ctx, tx, batch); err != nil {
		return v1.NewAPIError(v1.ErrInternal, nil)
	}
	return nil
}

// Values returns a resource's field values, including snapshots of deleted definitions.
func (s *Service) Values(ctx context.Context, workspaceID, resourceKind, resourceID string) ([]Value, error) {
	items, err := sqlkit.QueryAll(ctx, s.pool, `
		SELECT v.field_id, v.definition_snapshot, v.value, v.updated_at,
		       (d.id IS NULL) AS definition_removed
		FROM field_values v
		LEFT JOIN field_definitions d
		       ON d.workspace_id = v.workspace_id AND d.id = v.field_id AND d.deleted_at IS NULL
		WHERE v.workspace_id = $1 AND v.resource_kind = $2 AND v.resource_id = $3
		ORDER BY v.updated_at`, scanValue, workspaceID, resourceKind, resourceID)
	if err != nil {
		return nil, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	return items, nil
}

func scanValue(row sqlkit.Scanner) (Value, error) {
	var fieldID string
	var snapshot, raw []byte
	var updatedAt time.Time
	var definitionRemoved bool
	if err := row.Scan(&fieldID, &snapshot, &raw, &updatedAt, &definitionRemoved); err != nil {
		return Value{}, err
	}
	var meta struct {
		Key       string   `json:"key"`
		Label     string   `json:"label"`
		FieldType string   `json:"field_type"`
		Options   []string `json:"options"`
		Required  bool     `json:"required"`
	}
	if err := json.Unmarshal(snapshot, &meta); err != nil {
		return Value{}, err
	}
	return Value{
		FieldID: fieldID, Key: meta.Key, Label: meta.Label, FieldType: meta.FieldType,
		Options: meta.Options, Required: meta.Required, Value: json.RawMessage(raw),
		DefinitionRemoved: definitionRemoved, UpdatedAt: updatedAt,
	}, nil
}
