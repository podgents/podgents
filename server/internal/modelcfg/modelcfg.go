// Package modelcfg stores the workspace model service used by the official runtime.
//
// Rules:
//   - The API key is write-only: it is stored as ciphertext in secrets and responses expose only
//     "configured". Plaintext is decrypted solely for run injection and for a probe request.
//   - The catalog is the single source of selectable models: an Agent on the official runtime may
//     only pick a model listed here, and the runtime writes the same list into the tool's own
//     model configuration.
//   - Probe requests never log or echo request headers, the key, or response bodies beyond a
//     truncated upstream message.
package modelcfg

import (
	"context"
	"net/http"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/server/internal/audit"
	"github.com/podgents/podgents/server/internal/identity"
	"github.com/podgents/podgents/server/internal/sqlkit"
	"github.com/podgents/podgents/server/internal/vault"
)

// RequestMeta carries request identifiers for auditing.
type RequestMeta = identity.RequestMeta

// API protocols the runtime can drive. They match the tool's own provider implementations.
const (
	APIOpenAICompletions = "openai-completions"
	APIOpenAIResponses   = "openai-responses"
	APIAnthropicMessages = "anthropic-messages"
)

var allowedAPIs = map[string]bool{
	APIOpenAICompletions: true,
	APIOpenAIResponses:   true,
	APIAnthropicMessages: true,
}

// MaxModels bounds the catalog so one workspace cannot bloat run payloads.
const MaxModels = 64

// Model is one selectable model and the facts the runtime needs to configure it.
type Model struct {
	ID   string `json:"id"`
	Name string `json:"name,omitempty"`
	// Reasoning and Vision are always serialized so an explicit false survives rediscovery.
	Reasoning      bool     `json:"reasoning"`
	Vision         bool     `json:"vision"`
	ContextWindow  int      `json:"context_window,omitempty"`
	MaxTokens      int      `json:"max_tokens,omitempty"`
	ThinkingLevels []string `json:"thinking_levels,omitempty"`
}

// View is the externally visible configuration; it never carries the key.
type View struct {
	BaseURL          string  `json:"base_url"`
	API              string  `json:"api"`
	Models           []Model `json:"models"`
	DefaultModel     string  `json:"default_model"`
	APIKeyConfigured bool    `json:"api_key_configured"`
	UpdatedAt        *string `json:"updated_at,omitempty"`
}

// Write is the save input. APIKey empty keeps the stored key; a masked value is rejected.
type Write struct {
	BaseURL      string  `json:"base_url"`
	API          string  `json:"api"`
	Models       []Model `json:"models"`
	DefaultModel string  `json:"default_model"`
	APIKey       string  `json:"api_key"`
}

// Resolved is the configuration handed to a run; the key is decrypted plaintext and must never be logged or returned.
type Resolved struct {
	BaseURL      string
	API          string
	APIKey       string
	DefaultModel string
	Models       []Model
}

// Service reads and writes the workspace model service.
type Service struct {
	pool   *pgxpool.Pool
	vault  *vault.Vault
	client *http.Client
}

// New constructs the service. A nil vault rejects key writes instead of storing plaintext.
func New(pool *pgxpool.Pool, store *vault.Vault) *Service {
	return &Service{
		pool:   pool,
		vault:  store,
		client: &http.Client{Timeout: 10 * time.Second},
	}
}

// Get returns the workspace configuration; models are always a list, never null.
func (s *Service) Get(ctx context.Context, workspaceID string) (View, error) {
	var (
		view      View
		modelsRaw []byte
		updatedAt *time.Time
		hasSecret bool
	)
	err := s.pool.QueryRow(ctx, `
		SELECT m.base_url, m.api, m.models, m.default_model, m.updated_at, s.id IS NOT NULL
		FROM workspace_model_services m
		LEFT JOIN secrets s ON s.id = m.secret_id AND s.cleared_at IS NULL
		WHERE m.workspace_id = $1`, workspaceID,
	).Scan(&view.BaseURL, &view.API, &modelsRaw, &view.DefaultModel, &updatedAt, &hasSecret)
	if sqlkit.IsNotFound(err) {
		return View{Models: []Model{}}, nil
	}
	if err != nil {
		return View{}, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	view.Models = decodeModels(modelsRaw)
	view.APIKeyConfigured = hasSecret
	if updatedAt != nil {
		formatted := updatedAt.UTC().Format(time.RFC3339)
		view.UpdatedAt = &formatted
	}
	return view, nil
}

// Resolve returns the configuration with the decrypted key for execution injection.
func (s *Service) Resolve(ctx context.Context, q sqlkit.Querier, workspaceID string) (Resolved, error) {
	var (
		resolved  Resolved
		modelsRaw []byte
		secretID  *string
		cipher    []byte
		clearedAt *time.Time
	)
	err := q.QueryRow(ctx, `
		SELECT m.base_url, m.api, m.models, m.default_model, m.secret_id::text, s.ciphertext, s.cleared_at
		FROM workspace_model_services m
		LEFT JOIN secrets s ON s.id = m.secret_id
		WHERE m.workspace_id = $1`, workspaceID,
	).Scan(&resolved.BaseURL, &resolved.API, &modelsRaw, &resolved.DefaultModel, &secretID, &cipher, &clearedAt)
	if sqlkit.IsNotFound(err) {
		return Resolved{}, v1.NewAPIError(v1.ErrConflict, map[string]any{"reason": "model_service_unconfigured"})
	}
	if err != nil {
		return Resolved{}, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	if secretID == nil || clearedAt != nil || len(cipher) == 0 || s.vault == nil {
		return Resolved{}, v1.NewAPIError(v1.ErrConflict, map[string]any{"reason": "model_service_key_unavailable"})
	}
	plaintext, err := s.vault.Open(cipher)
	if err != nil {
		return Resolved{}, v1.NewAPIError(v1.ErrConflict, map[string]any{"reason": "model_service_key_unavailable"})
	}
	resolved.APIKey = string(plaintext)
	resolved.Models = decodeModels(modelsRaw)
	if resolved.DefaultModel == "" && len(resolved.Models) > 0 {
		resolved.DefaultModel = resolved.Models[0].ID
	}
	return resolved, nil
}

// Save validates and stores the configuration, writing a new secret version only when a key is provided.
func (s *Service) Save(ctx context.Context, workspaceID, actorID string, in Write, meta RequestMeta) (View, error) {
	baseURL, api, models, defaultModel, err := normalize(in)
	if err != nil {
		return View{}, err
	}
	key := strings.TrimSpace(in.APIKey)
	if key != "" && maskedSecret(key) {
		return View{}, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "api_key", "reason": "masked_value"})
	}
	if s.vault == nil && key != "" {
		return View{}, v1.NewAPIError(v1.ErrUnavailable, map[string]any{"reason": "secret_key_not_configured"})
	}

	err = sqlkit.WithTx(ctx, s.pool, func(tx pgx.Tx) error {
		currentSecret, err := sqlkit.QueryScalar[*string](ctx, tx, `
			SELECT secret_id::text FROM workspace_model_services WHERE workspace_id = $1 FOR UPDATE`, workspaceID)
		if err != nil && !sqlkit.IsNotFound(err) {
			return v1.NewAPIError(v1.ErrUnavailable, nil)
		}
		if key == "" && currentSecret == nil {
			return v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "api_key", "reason": "required"})
		}

		secretID := currentSecret
		if key != "" {
			sealed, err := s.vault.Seal([]byte(key))
			if err != nil {
				return v1.NewAPIError(v1.ErrInternal, nil)
			}
			id, err := sqlkit.QueryScalar[string](ctx, tx, `
				INSERT INTO secrets (workspace_id, purpose, key_hint, ciphertext, key_version, secret_version)
				VALUES ($1, 'model_service', $2, $3, $4, 1) RETURNING id`,
				workspaceID, baseURLHint(baseURL), sealed, s.vault.Version())
			if err != nil {
				return v1.NewAPIError(v1.ErrInternal, nil)
			}
			secretID = &id
			if currentSecret != nil {
				if _, err := tx.Exec(ctx, `
					UPDATE secrets SET cleared_at = now(), updated_at = now()
					WHERE workspace_id = $1 AND id = $2 AND cleared_at IS NULL`, workspaceID, *currentSecret); err != nil {
					return v1.NewAPIError(v1.ErrInternal, nil)
				}
			}
		}

		modelsJSON := sqlkit.MarshalJSONOr(models, []byte("[]"))
		if _, err := tx.Exec(ctx, `
			INSERT INTO workspace_model_services (workspace_id, base_url, api, models, default_model, secret_id, updated_by)
			VALUES ($1, $2, $3, $4, $5, $6, $7)
			ON CONFLICT (workspace_id) DO UPDATE SET
				base_url = EXCLUDED.base_url, api = EXCLUDED.api, models = EXCLUDED.models,
				default_model = EXCLUDED.default_model, secret_id = EXCLUDED.secret_id,
				updated_by = EXCLUDED.updated_by, updated_at = now()`,
			workspaceID, baseURL, api, modelsJSON, defaultModel, secretID, actorID); err != nil {
			return v1.NewAPIError(v1.ErrInternal, nil)
		}
		if err := audit.Write(ctx, tx, audit.Entry{
			WorkspaceID: workspaceID, ActorKind: "user", ActorID: actorID,
			Action: "workspace.model_service.save", TargetKind: "workspace", TargetID: workspaceID,
			RequestID: meta.RequestID, TraceID: meta.TraceID,
			Details: map[string]any{"api": api, "models": len(models), "default_model": defaultModel, "key_changed": key != ""},
		}); err != nil {
			return v1.NewAPIError(v1.ErrInternal, nil)
		}
		return nil
	})
	if err != nil {
		if _, ok := err.(v1.APIError); ok {
			return View{}, err
		}
		return View{}, v1.NewAPIError(v1.ErrInternal, nil)
	}
	return s.Get(ctx, workspaceID)
}

func decodeModels(raw []byte) []Model {
	models := sqlkit.UnmarshalJSONOr[[]Model](raw, nil)
	if models == nil {
		return []Model{}
	}
	return models
}

func baseURLHint(baseURL string) string {
	hint := "model_service:" + baseURL
	if len(hint) > 120 {
		hint = hint[:120]
	}
	return hint
}
