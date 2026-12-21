package app

import (
	"context"
	"sort"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/server/internal/connection"
	"github.com/podgents/podgents/server/internal/sqlkit"
)

type secretMetaRow struct {
	version int
	cleared *time.Time
}

func (s *Service) resolveComponentSecrets(ctx context.Context, tx pgx.Tx, workspaceID, appID, environmentID string,
	comp ComponentConfig, previous *ComponentConfig) ([]SecretRef, error) {
	var refs []SecretRef
	if comp.Secrets == nil {
		if previous != nil {
			refs = append([]SecretRef{}, previous.Secrets...)
		}
	} else {
		seen := make(map[string]bool, len(comp.Secrets))
		secretIDs := make([]string, 0, len(comp.Secrets))
		for _, ref := range comp.Secrets {
			if seen[ref.Key] {
				return nil, errInvalid("components.secrets.key", "duplicate_key")
			}
			if _, err := uuid.Parse(ref.SecretID); err != nil {
				return nil, errInvalid("secrets.secret_ref", "invalid_uuid")
			}
			seen[ref.Key] = true
			secretIDs = append(secretIDs, ref.SecretID)
		}
		metaByID, err := s.loadSecretMetaBatch(ctx, tx, workspaceID, appID, environmentID, secretIDs)
		if err != nil {
			return nil, errUnavailable("")
		}
		refs = make([]SecretRef, 0, len(comp.Secrets))
		for _, ref := range comp.Secrets {
			meta, ok := metaByID[ref.SecretID]
			if !ok || meta.cleared != nil {
				return nil, v1.NewAPIError(v1.ErrSecretRefUnavailable, map[string]any{"key": ref.Key})
			}
			if meta.version != ref.SecretVersion {
				return nil, v1.NewAPIError(v1.ErrSecretRefUnavailable, map[string]any{"key": comp.Name + "." + ref.Key})
			}
			refs = append(refs, SecretRef{Key: ref.Key, SecretID: ref.SecretID, SecretVersion: meta.version})
		}
		if previous != nil {
			opKeys := make(map[string]bool, len(comp.SecretOps))
			for _, op := range comp.SecretOps {
				opKeys[strings.TrimSpace(op.Key)] = true
			}
			var toClear []string
			for _, prevRef := range previous.Secrets {
				if seen[prevRef.Key] {
					continue
				}
				if opKeys[prevRef.Key] {
					refs = append(refs, prevRef)
					continue
				}
				if prevRef.SecretID != "" {
					toClear = append(toClear, prevRef.SecretID)
				}
			}
			if err := s.clearSecretsBatch(ctx, tx, workspaceID, appID, environmentID, toClear); err != nil {
				return nil, err
			}
		}
	}
	if len(comp.SecretOps) > 0 {
		var err error
		if refs, err = s.applySecretOperations(ctx, tx, workspaceID, appID, environmentID, refs, comp.SecretOps); err != nil {
			return nil, err
		}
	}
	refs = nonNilSlice(refs)
	sort.Slice(refs, func(i, j int) bool { return refs[i].Key < refs[j].Key })
	return refs, nil
}

// applySecretOperations applies keep/set/clear to the previous version's secret refs.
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
			value, secretRef := item.Value, strings.TrimSpace(item.SecretRef)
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
				if !hasCurrent {
					order = append(order, key)
				}
				byKey[key] = SecretRef{Key: key, SecretID: secretID, SecretVersion: version}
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
	id, err := sqlkit.QueryScalar[string](ctx, tx, `
		INSERT INTO secrets (workspace_id, purpose, app_id, environment_id, key_hint, ciphertext, key_version, secret_version)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8) RETURNING id::text`,
		workspaceID, secretPurposeName, appID, environmentID, key, sealed, s.vault.Version(), version)
	if err != nil {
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
	if sqlkit.IsNotFound(err) {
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
	return s.clearSecretsBatch(ctx, tx, workspaceID, appID, environmentID, []string{secretID})
}

func (s *Service) clearSecretsBatch(ctx context.Context, tx pgx.Tx, workspaceID, appID, environmentID string, secretIDs []string) error {
	ids := sqlkit.UniqueNonEmpty(secretIDs)
	if len(ids) == 0 {
		return nil
	}
	if _, err := tx.Exec(ctx, `
		UPDATE secrets SET cleared_at = coalesce(cleared_at, now()), updated_at = now()
		WHERE workspace_id = $1 AND id = ANY($2::uuid[])
		  AND purpose = $3 AND app_id = $4 AND environment_id = $5`,
		workspaceID, ids, secretPurposeName, appID, environmentID); err != nil {
		return errUnavailable("")
	}
	return nil
}

func (s *Service) loadSecretMetaBatch(ctx context.Context, q sqlkit.Querier, workspaceID, appID, environmentID string, secretIDs []string) (map[string]secretMetaRow, error) {
	ids := sqlkit.UniqueNonEmpty(secretIDs)
	if len(ids) == 0 {
		return map[string]secretMetaRow{}, nil
	}
	return sqlkit.QueryMap(ctx, q, `
		SELECT id::text, secret_version, cleared_at FROM secrets
		WHERE workspace_id = $1 AND id = ANY($2::uuid[])
		  AND purpose = $3 AND app_id = $4 AND environment_id = $5`,
		func(row sqlkit.Scanner) (string, secretMetaRow, error) {
			var id string
			var meta secretMetaRow
			err := row.Scan(&id, &meta.version, &meta.cleared)
			return id, meta, err
		}, workspaceID, ids, secretPurposeName, appID, environmentID)
}

// SecretValues returns plaintext for a set of historical secret refs owned by the given app and environment.
func (s *Service) SecretValues(ctx context.Context, workspaceID, appID, environmentID string, refs []SecretRef) (map[string]string, error) {
	return s.secretValuesFrom(ctx, s.pool, workspaceID, appID, environmentID, refs)
}

func (s *Service) secretValuesFrom(ctx context.Context, q sqlkit.Querier, workspaceID, appID, environmentID string, refs []SecretRef) (map[string]string, error) {
	out := make(map[string]string, len(refs))
	if len(refs) == 0 {
		return out, nil
	}
	if s.vault == nil {
		return nil, errUnavailable("secret_key_not_configured")
	}
	validIDs := make([]string, 0, len(refs))
	for _, ref := range refs {
		if _, err := uuid.Parse(ref.SecretID); err == nil {
			validIDs = append(validIDs, ref.SecretID)
		}
	}
	type secretRow struct {
		ciphertext []byte
		version    int
		cleared    *time.Time
	}
	rowsByID := map[string]secretRow{}
	if ids := sqlkit.UniqueNonEmpty(validIDs); len(ids) > 0 {
		var err error
		rowsByID, err = sqlkit.QueryMap(ctx, q, `
			SELECT id::text, ciphertext, secret_version, cleared_at FROM secrets
			WHERE workspace_id = $1 AND id = ANY($2::uuid[])
			  AND purpose = $3 AND app_id = $4 AND environment_id = $5`,
			func(row sqlkit.Scanner) (string, secretRow, error) {
				var id string
				var item secretRow
				err := row.Scan(&id, &item.ciphertext, &item.version, &item.cleared)
				return id, item, err
			}, workspaceID, ids, secretPurposeName, appID, environmentID)
		if err != nil {
			return nil, errUnavailable("")
		}
	}
	for _, ref := range refs {
		row, ok := rowsByID[ref.SecretID]
		if !ok || row.cleared != nil || row.version != ref.SecretVersion {
			return nil, v1.NewAPIError(v1.ErrSecretRefUnavailable, map[string]any{"key": ref.Key})
		}
		plaintext, err := s.vault.Open(row.ciphertext)
		if err != nil {
			return nil, v1.NewAPIError(v1.ErrSecretRefUnavailable, map[string]any{"key": ref.Key})
		}
		out[ref.Key] = string(plaintext)
	}
	return out, nil
}

// AllSecretRefsAvailable checks both primary and component secret references scoped to the app and environment.
func (s *Service) AllSecretRefsAvailable(ctx context.Context, workspaceID, appID, environmentID string, primary []SecretRef, components []ComponentConfig) []string {
	return s.secretRefsAvailable(ctx, s.pool, workspaceID, appID, environmentID, AllSecretRefs(primary, components))
}

// SecretRefsAvailable checks whether a set of refs is currently readable without returning plaintext.
func (s *Service) SecretRefsAvailable(ctx context.Context, workspaceID, appID, environmentID string, refs []SecretRef) []string {
	return s.secretRefsAvailable(ctx, s.pool, workspaceID, appID, environmentID, refs)
}

// SecretRefsAvailableTx checks secret readability inside the caller's transaction.
func (s *Service) SecretRefsAvailableTx(ctx context.Context, tx pgx.Tx, workspaceID, appID, environmentID string, refs []SecretRef) []string {
	return s.secretRefsAvailable(ctx, tx, workspaceID, appID, environmentID, refs)
}

func (s *Service) secretRefsAvailable(ctx context.Context, q sqlkit.Querier, workspaceID, appID, environmentID string, refs []SecretRef) []string {
	missing := make([]string, 0)
	if len(refs) == 0 {
		return missing
	}
	validIDs := make([]string, 0, len(refs))
	for _, ref := range refs {
		if _, err := uuid.Parse(ref.SecretID); err == nil {
			validIDs = append(validIDs, ref.SecretID)
		}
	}
	metaByID, err := s.loadSecretMetaBatch(ctx, q, workspaceID, appID, environmentID, validIDs)
	if err != nil {
		for _, ref := range refs {
			missing = append(missing, ref.Key)
		}
		sort.Strings(missing)
		return missing
	}
	for _, ref := range refs {
		meta, ok := metaByID[ref.SecretID]
		if !ok || meta.cleared != nil || meta.version != ref.SecretVersion {
			missing = append(missing, ref.Key)
		}
	}
	sort.Strings(missing)
	return missing
}
