// Package field implements workspace-scoped custom field definitions and value validation.
//
// Rules:
//   - Supports text, number, date and select; required only enforces completeness when values are saved.
//   - Definition deletion is a soft delete: existing values and their definition snapshots are retained.
//   - Value reads and writes run inside the caller's transaction so every resource shares one validator.
package field

import (
	"context"
	"encoding/json"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/server/internal/audit"
	"github.com/podgents/podgents/server/internal/identity"
	"github.com/podgents/podgents/server/internal/sqlkit"
)

// RequestMeta carries request identifiers for auditing.
type RequestMeta = identity.RequestMeta

// Definition is a custom field definition.
type Definition struct {
	ID           string    `json:"id"`
	ResourceKind string    `json:"resource_kind"`
	Key          string    `json:"key"`
	Label        string    `json:"label"`
	FieldType    string    `json:"field_type"`
	Options      []string  `json:"options"`
	Required     bool      `json:"required"`
	Version      int       `json:"version"`
	CreatedAt    time.Time `json:"created_at"`
	UpdatedAt    time.Time `json:"updated_at"`
}

// Write is the input for creating a definition.
type Write struct {
	ResourceKind string   `json:"resource_kind"`
	Key          string   `json:"key"`
	Label        string   `json:"label"`
	FieldType    string   `json:"field_type"`
	Options      []string `json:"options"`
	Required     bool     `json:"required"`
}

// Update is the input for modifying a definition.
type Update struct {
	Label     *string   `json:"label"`
	FieldType *string   `json:"field_type"`
	Options   *[]string `json:"options"`
	Required  *bool     `json:"required"`
}

// Value is a stored field value together with its definition snapshot.
type Value struct {
	FieldID           string          `json:"field_id"`
	Key               string          `json:"key"`
	Label             string          `json:"label"`
	FieldType         string          `json:"field_type"`
	Required          bool            `json:"required"`
	Options           []string        `json:"options"`
	Value             json.RawMessage `json:"value"`
	DefinitionRemoved bool            `json:"definition_removed"`
	UpdatedAt         time.Time       `json:"updated_at"`
}

// Service is the single entry point for field definitions and values.
type Service struct {
	pool *pgxpool.Pool
}

// New constructs the field service.
func New(pool *pgxpool.Pool) *Service {
	return &Service{pool: pool}
}

const definitionColumns = `id, resource_kind, field_key, label, field_type, options, required, version, created_at, updated_at`

// List returns the active definitions in a workspace.
func (s *Service) List(ctx context.Context, workspaceID string) ([]Definition, error) {
	items, err := sqlkit.QueryAll(ctx, s.pool, `
		SELECT `+definitionColumns+`
		FROM field_definitions
		WHERE workspace_id = $1 AND deleted_at IS NULL
		ORDER BY resource_kind, created_at`, scanDefinition, workspaceID)
	if err != nil {
		return nil, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	return items, nil
}

// Create creates a field definition.
func (s *Service) Create(ctx context.Context, workspaceID, actorID string, in Write, meta RequestMeta) (Definition, error) {
	if err := validateWrite(&in); err != nil {
		return Definition{}, err
	}
	optionsJSON := sqlkit.MarshalJSONOr(in.Options, []byte("[]"))

	item, err := sqlkit.WithTxValue(ctx, s.pool, func(tx pgx.Tx) (Definition, error) {
		created, err := sqlkit.QueryOne(ctx, tx, `
			INSERT INTO field_definitions (workspace_id, resource_kind, field_key, label, field_type, options, required, created_by)
			VALUES ($1,$2,$3,$4,$5,$6,$7,$8)
			RETURNING `+definitionColumns, scanDefinition,
			workspaceID, in.ResourceKind, in.Key, strings.TrimSpace(in.Label), in.FieldType, optionsJSON, in.Required, actorID)
		if err != nil {
			if sqlkit.IsUniqueViolation(err) {
				return Definition{}, v1.NewAPIError(v1.ErrConflict, map[string]any{"reason": "field_key_exists"})
			}
			return Definition{}, v1.NewAPIError(v1.ErrInternal, nil)
		}
		if err := audit.Write(ctx, tx, audit.Entry{
			WorkspaceID: workspaceID, ActorKind: "user", ActorID: actorID,
			Action: "workspace.field.create", TargetKind: "field", TargetID: created.ID,
			RequestID: meta.RequestID, TraceID: meta.TraceID,
			Details: map[string]any{"resource_kind": created.ResourceKind, "key": created.Key},
		}); err != nil {
			return Definition{}, v1.NewAPIError(v1.ErrInternal, nil)
		}
		return created, nil
	})
	return item, mapAPIError(err, v1.ErrInternal)
}

// Update modifies a definition, bumping its version without rewriting existing value snapshots.
func (s *Service) Update(ctx context.Context, workspaceID, actorID, fieldID string, in Update, ifMatch *int, meta RequestMeta) (Definition, error) {
	item, err := sqlkit.WithTxValue(ctx, s.pool, func(tx pgx.Tx) (Definition, error) {
		def, err := s.loadDefinition(ctx, tx, workspaceID, fieldID, true)
		if err != nil {
			return Definition{}, err
		}
		if ifMatch != nil && *ifMatch != def.Version {
			return Definition{}, v1.NewAPIError(v1.ErrPrecondition, map[string]any{"expected": def.Version, "actual": *ifMatch})
		}
		if in.Label != nil {
			label := strings.TrimSpace(*in.Label)
			if label == "" || len([]rune(label)) > 80 {
				return Definition{}, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "label"})
			}
			def.Label = label
		}
		if in.FieldType != nil {
			if !allowedTypes[*in.FieldType] {
				return Definition{}, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "field_type"})
			}
			def.FieldType = *in.FieldType
		}
		if in.Options != nil {
			def.Options = normalizeOptions(*in.Options)
		}
		if in.Required != nil {
			def.Required = *in.Required
		}
		if err := validateOptions(def.FieldType, def.Options); err != nil {
			return Definition{}, err
		}
		optionsJSON := sqlkit.MarshalJSONOr(def.Options, []byte("[]"))
		if err := tx.QueryRow(ctx, `
			UPDATE field_definitions
			SET label = $3, field_type = $4, options = $5, required = $6, version = version + 1, updated_at = now()
			WHERE workspace_id = $1 AND id = $2 AND deleted_at IS NULL
			RETURNING version, updated_at`,
			workspaceID, fieldID, def.Label, def.FieldType, optionsJSON, def.Required,
		).Scan(&def.Version, &def.UpdatedAt); err != nil {
			return Definition{}, v1.NewAPIError(v1.ErrInternal, nil)
		}
		if err := audit.Write(ctx, tx, audit.Entry{
			WorkspaceID: workspaceID, ActorKind: "user", ActorID: actorID,
			Action: "workspace.field.update", TargetKind: "field", TargetID: fieldID,
			RequestID: meta.RequestID, TraceID: meta.TraceID,
			Details: map[string]any{"field_type": def.FieldType, "required": def.Required},
		}); err != nil {
			return Definition{}, v1.NewAPIError(v1.ErrInternal, nil)
		}
		return def, nil
	})
	return item, mapAPIError(err, v1.ErrInternal)
}

// Delete soft-deletes a definition while preserving historical values and their snapshots.
func (s *Service) Delete(ctx context.Context, workspaceID, actorID, fieldID string, meta RequestMeta) error {
	err := sqlkit.WithTx(ctx, s.pool, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, `
			UPDATE field_definitions SET deleted_at = now(), version = version + 1, updated_at = now()
			WHERE workspace_id = $1 AND id = $2 AND deleted_at IS NULL`, workspaceID, fieldID)
		if err != nil {
			return v1.NewAPIError(v1.ErrInternal, nil)
		}
		if tag.RowsAffected() == 0 {
			return v1.NewAPIError(v1.ErrNotFound, nil)
		}
		if err := audit.Write(ctx, tx, audit.Entry{
			WorkspaceID: workspaceID, ActorKind: "user", ActorID: actorID,
			Action: "workspace.field.delete", TargetKind: "field", TargetID: fieldID,
			RequestID: meta.RequestID, TraceID: meta.TraceID,
		}); err != nil {
			return v1.NewAPIError(v1.ErrInternal, nil)
		}
		return nil
	})
	return mapAPIError(err, v1.ErrInternal)
}

func (s *Service) loadDefinition(ctx context.Context, tx pgx.Tx, workspaceID, fieldID string, forUpdate bool) (Definition, error) {
	query := `SELECT ` + definitionColumns + ` FROM field_definitions WHERE workspace_id = $1 AND id = $2 AND deleted_at IS NULL`
	if forUpdate {
		query += " FOR UPDATE"
	}
	item, err := sqlkit.QueryOneOrNotFound(ctx, tx, v1.NewAPIError(v1.ErrNotFound, nil), query, scanDefinition, workspaceID, fieldID)
	if err != nil {
		return Definition{}, mapAPIError(err, v1.ErrInternal)
	}
	return item, nil
}

func scanDefinition(row sqlkit.Scanner) (Definition, error) {
	var item Definition
	var options []byte
	if err := row.Scan(&item.ID, &item.ResourceKind, &item.Key, &item.Label, &item.FieldType,
		&options, &item.Required, &item.Version, &item.CreatedAt, &item.UpdatedAt); err != nil {
		return Definition{}, err
	}
	item.Options = decodeOptions(options)
	return item, nil
}

func mapAPIError(err error, fallback v1.ErrorCode) error {
	if err == nil {
		return nil
	}
	if _, ok := err.(v1.APIError); ok {
		return err
	}
	return v1.NewAPIError(fallback, nil)
}
