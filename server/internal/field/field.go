// Package field implements workspace-scoped custom field definitions and value validation.
//
// Rules:
//   - Supports text, number, date and select; there is no mandatory workflow, and required only
//     enforces completeness when values are saved.
//   - Definition deletion is a soft delete: existing values and their definition snapshots are
//     retained, so history is not lost when a definition is removed.
//   - Value reads and writes are called by modules such as messages and apps within the same
//     transaction, so each module does not build its own validation rules.
package field

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/server/internal/audit"
	"github.com/podgents/podgents/server/internal/identity"
)

// RequestMeta carries request identifiers for auditing (shared with the identity module).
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
	now  func() time.Time
}

// New constructs the field service.
func New(pool *pgxpool.Pool) *Service {
	return &Service{pool: pool, now: func() time.Time { return time.Now().UTC() }}
}

// allowedKinds lists resource types that actively read and persist custom field values.
var allowedKinds = map[string]bool{
	"topic": true, "subtopic": true,
}

var allowedTypes = map[string]bool{"text": true, "number": true, "date": true, "select": true}

var keyPattern = regexp.MustCompile(`^[a-z][a-z0-9_]{0,63}$`)

// List returns the active definitions in a workspace.
func (s *Service) List(ctx context.Context, workspaceID string) ([]Definition, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT id, resource_kind, field_key, label, field_type, options, required, version, created_at, updated_at
		FROM field_definitions
		WHERE workspace_id = $1 AND deleted_at IS NULL
		ORDER BY resource_kind, created_at`, workspaceID)
	if err != nil {
		return nil, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	defer rows.Close()
	out := make([]Definition, 0)
	for rows.Next() {
		item, err := scanDefinition(rows)
		if err != nil {
			return nil, v1.NewAPIError(v1.ErrInternal, nil)
		}
		out = append(out, item)
	}
	if err := rows.Err(); err != nil {
		return nil, v1.NewAPIError(v1.ErrInternal, nil)
	}
	return out, nil
}

// Create creates a field definition.
func (s *Service) Create(ctx context.Context, workspaceID, actorID string, in Write, meta RequestMeta) (Definition, error) {
	if err := validateWrite(&in); err != nil {
		return Definition{}, err
	}
	optionsJSON, _ := json.Marshal(in.Options)
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return Definition{}, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	var item Definition
	var storedOptions []byte
	err = tx.QueryRow(ctx, `
		INSERT INTO field_definitions (workspace_id, resource_kind, field_key, label, field_type, options, required, created_by)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8)
		RETURNING id, resource_kind, field_key, label, field_type, options, required, version, created_at, updated_at`,
		workspaceID, in.ResourceKind, in.Key, strings.TrimSpace(in.Label), in.FieldType, optionsJSON, in.Required, actorID,
	).Scan(&item.ID, &item.ResourceKind, &item.Key, &item.Label, &item.FieldType, &storedOptions,
		&item.Required, &item.Version, &item.CreatedAt, &item.UpdatedAt)
	if err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "23505" {
			return Definition{}, v1.NewAPIError(v1.ErrConflict, map[string]any{"reason": "field_key_exists"})
		}
		return Definition{}, v1.NewAPIError(v1.ErrInternal, nil)
	}
	item.Options = decodeOptions(storedOptions)
	if err := audit.Write(ctx, tx, audit.Entry{
		WorkspaceID: workspaceID, ActorKind: "user", ActorID: actorID,
		Action: "workspace.field.create", TargetKind: "field", TargetID: item.ID,
		RequestID: meta.RequestID, TraceID: meta.TraceID,
		Details: map[string]any{"resource_kind": item.ResourceKind, "key": item.Key},
	}); err != nil {
		return Definition{}, v1.NewAPIError(v1.ErrInternal, nil)
	}
	if err := tx.Commit(ctx); err != nil {
		return Definition{}, v1.NewAPIError(v1.ErrInternal, nil)
	}
	return item, nil
}

// Update modifies a definition; it bumps the version and does not rewrite snapshots of existing values.
func (s *Service) Update(ctx context.Context, workspaceID, actorID, fieldID string, in Update, ifMatch *int, meta RequestMeta) (Definition, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return Definition{}, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	item, err := s.loadDefinition(ctx, tx, workspaceID, fieldID, true)
	if err != nil {
		return Definition{}, err
	}
	if ifMatch != nil && *ifMatch != item.Version {
		return Definition{}, v1.NewAPIError(v1.ErrPrecondition, map[string]any{
			"expected": item.Version, "actual": *ifMatch,
		})
	}
	if in.Label != nil {
		label := strings.TrimSpace(*in.Label)
		if label == "" || len([]rune(label)) > 80 {
			return Definition{}, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "label"})
		}
		item.Label = label
	}
	if in.FieldType != nil {
		if !allowedTypes[*in.FieldType] {
			return Definition{}, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "field_type"})
		}
		item.FieldType = *in.FieldType
	}
	if in.Options != nil {
		item.Options = normalizeOptions(*in.Options)
	}
	if in.Required != nil {
		item.Required = *in.Required
	}
	if err := validateOptions(item.FieldType, item.Options); err != nil {
		return Definition{}, err
	}
	optionsJSON, _ := json.Marshal(item.Options)
	var version int
	var updatedAt time.Time
	err = tx.QueryRow(ctx, `
		UPDATE field_definitions
		SET label = $3, field_type = $4, options = $5, required = $6, version = version + 1, updated_at = now()
		WHERE workspace_id = $1 AND id = $2 AND deleted_at IS NULL
		RETURNING version, updated_at`,
		workspaceID, fieldID, item.Label, item.FieldType, optionsJSON, item.Required,
	).Scan(&version, &updatedAt)
	if err != nil {
		return Definition{}, v1.NewAPIError(v1.ErrInternal, nil)
	}
	if err := audit.Write(ctx, tx, audit.Entry{
		WorkspaceID: workspaceID, ActorKind: "user", ActorID: actorID,
		Action: "workspace.field.update", TargetKind: "field", TargetID: fieldID,
		RequestID: meta.RequestID, TraceID: meta.TraceID,
		Details: map[string]any{"field_type": item.FieldType, "required": item.Required},
	}); err != nil {
		return Definition{}, v1.NewAPIError(v1.ErrInternal, nil)
	}
	if err := tx.Commit(ctx); err != nil {
		return Definition{}, v1.NewAPIError(v1.ErrInternal, nil)
	}
	item.Version = version
	item.UpdatedAt = updatedAt
	return item, nil
}

// Delete soft-deletes a definition; historical values and their snapshots are retained.
func (s *Service) Delete(ctx context.Context, workspaceID, actorID, fieldID string, meta RequestMeta) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	defer func() { _ = tx.Rollback(ctx) }()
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
	if err := tx.Commit(ctx); err != nil {
		return v1.NewAPIError(v1.ErrInternal, nil)
	}
	return nil
}

// SetValues validates and stores all custom field values of a resource in one transaction.
// Keys of values are field IDs; fields absent from the map are not written in this call.
func (s *Service) SetValues(ctx context.Context, tx pgx.Tx, workspaceID, resourceKind, resourceID, actorID string, values map[string]json.RawMessage) error {
	if !allowedKinds[resourceKind] {
		return v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "resource_kind"})
	}
	rows, err := tx.Query(ctx, `
		SELECT id, resource_kind, field_key, label, field_type, options, required, version, created_at, updated_at
		FROM field_definitions
		WHERE workspace_id = $1 AND resource_kind = $2 AND deleted_at IS NULL`, workspaceID, resourceKind)
	if err != nil {
		return v1.NewAPIError(v1.ErrInternal, nil)
	}
	definitions := map[string]Definition{}
	required := map[string]bool{}
	for rows.Next() {
		item, err := scanDefinition(rows)
		if err != nil {
			rows.Close()
			return v1.NewAPIError(v1.ErrInternal, nil)
		}
		definitions[item.ID] = item
		if item.Required {
			required[item.ID] = true
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return v1.NewAPIError(v1.ErrInternal, nil)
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
	for fieldID, raw := range values {
		definition := definitions[fieldID]
		snapshot, _ := json.Marshal(map[string]any{
			"id": definition.ID, "key": definition.Key, "label": definition.Label,
			"field_type": definition.FieldType, "options": definition.Options,
			"required": definition.Required, "version": definition.Version,
		})
		if _, err := tx.Exec(ctx, `
			INSERT INTO field_values (workspace_id, resource_kind, resource_id, field_id, definition_snapshot, value, updated_by)
			VALUES ($1,$2,$3,$4,$5,$6,$7)
			ON CONFLICT (workspace_id, resource_kind, resource_id, field_id) DO UPDATE
			SET definition_snapshot = EXCLUDED.definition_snapshot, value = EXCLUDED.value,
			    updated_by = EXCLUDED.updated_by, updated_at = now()`,
			workspaceID, resourceKind, resourceID, fieldID, snapshot, []byte(raw), actorID); err != nil {
			return v1.NewAPIError(v1.ErrInternal, nil)
		}
	}
	return nil
}

// Values returns a resource's field values, including snapshots of deleted definitions.
func (s *Service) Values(ctx context.Context, workspaceID, resourceKind, resourceID string) ([]Value, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT v.field_id, v.definition_snapshot, v.value, v.updated_at,
		       (d.id IS NULL) AS definition_removed
		FROM field_values v
		LEFT JOIN field_definitions d
		       ON d.workspace_id = v.workspace_id AND d.id = v.field_id AND d.deleted_at IS NULL
		WHERE v.workspace_id = $1 AND v.resource_kind = $2 AND v.resource_id = $3
		ORDER BY v.updated_at`, workspaceID, resourceKind, resourceID)
	if err != nil {
		return nil, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	defer rows.Close()
	out := make([]Value, 0)
	for rows.Next() {
		var fieldID string
		var snapshot, raw []byte
		var updatedAt time.Time
		var definitionRemoved bool
		if err := rows.Scan(&fieldID, &snapshot, &raw, &updatedAt, &definitionRemoved); err != nil {
			return nil, v1.NewAPIError(v1.ErrInternal, nil)
		}
		var meta struct {
			Key       string   `json:"key"`
			Label     string   `json:"label"`
			FieldType string   `json:"field_type"`
			Options   []string `json:"options"`
			Required  bool     `json:"required"`
		}
		if err := json.Unmarshal(snapshot, &meta); err != nil {
			return nil, v1.NewAPIError(v1.ErrInternal, nil)
		}
		out = append(out, Value{
			FieldID: fieldID, Key: meta.Key, Label: meta.Label, FieldType: meta.FieldType,
			Options: meta.Options, Required: meta.Required, Value: json.RawMessage(raw),
			DefinitionRemoved: definitionRemoved, UpdatedAt: updatedAt,
		})
	}
	if err := rows.Err(); err != nil {
		return nil, v1.NewAPIError(v1.ErrInternal, nil)
	}
	return out, nil
}

func (s *Service) loadDefinition(ctx context.Context, tx pgx.Tx, workspaceID, fieldID string, forUpdate bool) (Definition, error) {
	query := `
		SELECT id, resource_kind, field_key, label, field_type, options, required, version, created_at, updated_at
		FROM field_definitions
		WHERE workspace_id = $1 AND id = $2 AND deleted_at IS NULL`
	if forUpdate {
		query += " FOR UPDATE"
	}
	item, err := scanDefinition(tx.QueryRow(ctx, query, workspaceID, fieldID))
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return Definition{}, v1.NewAPIError(v1.ErrNotFound, nil)
		}
		return Definition{}, v1.NewAPIError(v1.ErrInternal, nil)
	}
	return item, nil
}

func scanDefinition(row interface{ Scan(dest ...any) error }) (Definition, error) {
	var item Definition
	var options []byte
	if err := row.Scan(&item.ID, &item.ResourceKind, &item.Key, &item.Label, &item.FieldType,
		&options, &item.Required, &item.Version, &item.CreatedAt, &item.UpdatedAt); err != nil {
		return Definition{}, err
	}
	item.Options = decodeOptions(options)
	return item, nil
}

func validateWrite(in *Write) error {
	if !allowedKinds[in.ResourceKind] {
		return v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "resource_kind"})
	}
	if !keyPattern.MatchString(in.Key) {
		return v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "key"})
	}
	if !allowedTypes[in.FieldType] {
		return v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "field_type"})
	}
	in.Label = strings.TrimSpace(in.Label)
	if in.Label == "" || len([]rune(in.Label)) > 80 {
		return v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "label"})
	}
	in.Options = normalizeOptions(in.Options)
	return validateOptions(in.FieldType, in.Options)
}

func validateOptions(fieldType string, options []string) error {
	if fieldType != "select" {
		if len(options) > 0 {
			return v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "options", "reason": "not_a_select_field"})
		}
		return nil
	}
	if len(options) == 0 {
		return v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "options", "reason": "select_requires_options"})
	}
	if len(options) > 100 {
		return v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "options"})
	}
	return nil
}

func normalizeOptions(options []string) []string {
	seen := map[string]bool{}
	out := make([]string, 0, len(options))
	for _, option := range options {
		option = strings.TrimSpace(option)
		if option == "" || len([]rune(option)) > 80 || seen[option] {
			continue
		}
		seen[option] = true
		out = append(out, option)
	}
	return out
}

// validateValue validates a single value against its definition and returns normalized JSON.
func validateValue(definition Definition, raw json.RawMessage) (json.RawMessage, error) {
	invalid := func(reason string) error {
		return v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{
			"field": definition.Key, "reason": reason,
		})
	}
	switch definition.FieldType {
	case "text":
		var value string
		if err := json.Unmarshal(raw, &value); err != nil {
			return nil, invalid("expected_string")
		}
		if len([]rune(value)) > 2000 {
			return nil, invalid("too_long")
		}
		return raw, nil
	case "number":
		trimmed := strings.TrimSpace(string(raw))
		// json.Number accepts quoted numeric strings, so require the raw token to be a numeric literal first.
		if trimmed == "" || (trimmed[0] != '-' && (trimmed[0] < '0' || trimmed[0] > '9')) {
			return nil, invalid("expected_number")
		}
		decoder := json.NewDecoder(strings.NewReader(trimmed))
		decoder.UseNumber()
		var number json.Number
		if err := decoder.Decode(&number); err != nil {
			return nil, invalid("expected_number")
		}
		if _, err := number.Float64(); err != nil {
			return nil, invalid("expected_number")
		}
		return raw, nil
	case "date":
		var value string
		if err := json.Unmarshal(raw, &value); err != nil {
			return nil, invalid("expected_date")
		}
		if _, err := time.Parse("2006-01-02", value); err != nil {
			return nil, invalid("expected_iso_date")
		}
		return raw, nil
	case "select":
		var value string
		if err := json.Unmarshal(raw, &value); err != nil {
			return nil, invalid("expected_option")
		}
		for _, option := range definition.Options {
			if option == value {
				return raw, nil
			}
		}
		return nil, invalid("option_not_allowed")
	default:
		return nil, fmt.Errorf("unsupported field type %q", definition.FieldType)
	}
}

func decodeOptions(raw []byte) []string {
	out := []string{}
	if len(raw) == 0 {
		return out
	}
	if err := json.Unmarshal(raw, &out); err != nil {
		return []string{}
	}
	return out
}
