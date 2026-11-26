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
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/server/internal/audit"
	"github.com/podgents/podgents/server/internal/identity"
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
	// Reasoning and Vision are always serialized: an explicit false is how a user switches a
	// capability off, and omitting it would let a later discovery turn it back on.
	Reasoning     bool `json:"reasoning"`
	Vision        bool `json:"vision"`
	ContextWindow int  `json:"context_window,omitempty"`
	MaxTokens     int  `json:"max_tokens,omitempty"`
	// ThinkingLevels are the reasoning levels the endpoint declares. Empty means the endpoint
	// did not report them and the runtime falls back to the standard set.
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

// Resolved is the configuration handed to a run: the key is decrypted plaintext and must never
// be logged or returned in a response.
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
	now    func() time.Time
	client *http.Client
}

// New constructs the service. A nil vault rejects key writes instead of storing plaintext.
func New(pool *pgxpool.Pool, store *vault.Vault) *Service {
	return &Service{
		pool: pool, vault: store,
		now:    func() time.Time { return time.Now().UTC() },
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
	if errors.Is(err, pgx.ErrNoRows) {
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
//
// A missing configuration, cleared key or unavailable ciphertext fails explicitly: the run must
// not start with a silently different model endpoint.
func (s *Service) Resolve(ctx context.Context, workspaceID string) (Resolved, error) {
	var (
		resolved  Resolved
		modelsRaw []byte
		secretID  *string
		cipher    []byte
		clearedAt *time.Time
	)
	err := s.pool.QueryRow(ctx, `
		SELECT m.base_url, m.api, m.models, m.default_model, m.secret_id::text, s.ciphertext, s.cleared_at
		FROM workspace_model_services m
		LEFT JOIN secrets s ON s.id = m.secret_id
		WHERE m.workspace_id = $1`, workspaceID,
	).Scan(&resolved.BaseURL, &resolved.API, &modelsRaw, &resolved.DefaultModel, &secretID, &cipher, &clearedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return Resolved{}, v1.NewAPIError(v1.ErrConflict, map[string]any{"reason": "model_service_unconfigured"})
	}
	if err != nil {
		return Resolved{}, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	if secretID == nil || clearedAt != nil || len(cipher) == 0 {
		return Resolved{}, v1.NewAPIError(v1.ErrConflict, map[string]any{"reason": "model_service_key_unavailable"})
	}
	if s.vault == nil {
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

// Save validates and stores the configuration, writing a new secret version only when a key is
// provided.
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

	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return View{}, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	var currentSecret *string
	err = tx.QueryRow(ctx, `
		SELECT secret_id::text FROM workspace_model_services WHERE workspace_id = $1 FOR UPDATE`,
		workspaceID).Scan(&currentSecret)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return View{}, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	if key == "" && currentSecret == nil {
		return View{}, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "api_key", "reason": "required"})
	}

	secretID := currentSecret
	if key != "" {
		sealed, err := s.vault.Seal([]byte(key))
		if err != nil {
			return View{}, v1.NewAPIError(v1.ErrInternal, nil)
		}
		var id string
		if err := tx.QueryRow(ctx, `
			INSERT INTO secrets (workspace_id, purpose, key_hint, ciphertext, key_version, secret_version)
			VALUES ($1, 'model_service', $2, $3, $4, 1) RETURNING id`,
			workspaceID, baseURLHint(baseURL), sealed, s.vault.Version()).Scan(&id); err != nil {
			return View{}, v1.NewAPIError(v1.ErrInternal, nil)
		}
		secretID = &id
		if currentSecret != nil {
			if _, err := tx.Exec(ctx, `
				UPDATE secrets SET cleared_at = now(), updated_at = now()
				WHERE workspace_id = $1 AND id = $2 AND cleared_at IS NULL`, workspaceID, *currentSecret); err != nil {
				return View{}, v1.NewAPIError(v1.ErrInternal, nil)
			}
		}
	}

	modelsJSON, _ := json.Marshal(models)
	if _, err := tx.Exec(ctx, `
		INSERT INTO workspace_model_services (workspace_id, base_url, api, models, default_model, secret_id, updated_by)
		VALUES ($1, $2, $3, $4, $5, $6, $7)
		ON CONFLICT (workspace_id) DO UPDATE SET
			base_url = EXCLUDED.base_url, api = EXCLUDED.api, models = EXCLUDED.models,
			default_model = EXCLUDED.default_model, secret_id = EXCLUDED.secret_id,
			updated_by = EXCLUDED.updated_by, updated_at = now()`,
		workspaceID, baseURL, api, modelsJSON, defaultModel, secretID, actorID); err != nil {
		return View{}, v1.NewAPIError(v1.ErrInternal, nil)
	}
	if err := audit.Write(ctx, tx, audit.Entry{
		WorkspaceID: workspaceID, ActorKind: "user", ActorID: actorID,
		Action: "workspace.model_service.save", TargetKind: "workspace", TargetID: workspaceID,
		RequestID: meta.RequestID, TraceID: meta.TraceID,
		Details: map[string]any{"api": api, "models": len(models), "default_model": defaultModel, "key_changed": key != ""},
	}); err != nil {
		return View{}, v1.NewAPIError(v1.ErrInternal, nil)
	}
	if err := tx.Commit(ctx); err != nil {
		return View{}, v1.NewAPIError(v1.ErrInternal, nil)
	}
	return s.Get(ctx, workspaceID)
}

// Probe checks the endpoint with the given credential and returns the models it reports.
//
// One call serves both purposes: verifying the endpoint and filling the catalog, so an operator
// does not type model ids by hand. Only facts the provider states are used; anything it omits
// stays empty and remains editable.
func (s *Service) Probe(ctx context.Context, workspaceID string, in Write) ([]Model, error) {
	baseURL, api, err := endpoint(in)
	if err != nil {
		return nil, err
	}
	key, err := s.probeKey(ctx, workspaceID, in.APIKey)
	if err != nil {
		return nil, err
	}

	modelsPath := "/models"
	headers := map[string]string{"Authorization": "Bearer " + key}
	if api == APIAnthropicMessages {
		modelsPath = "/v1/models"
		headers = map[string]string{"x-api-key": key, "anthropic-version": "2023-06-01"}
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, strings.TrimRight(baseURL, "/")+modelsPath, nil)
	if err != nil {
		return nil, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "base_url"})
	}
	req.Header.Set("Accept", "application/json")
	for name, value := range headers {
		req.Header.Set(name, value)
	}
	resp, err := s.client.Do(req)
	if err != nil {
		return nil, v1.NewAPIError(v1.ErrUnavailable, map[string]any{
			"reason": "model_service_unreachable", "detail": shortError(err),
		})
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, v1.NewAPIError(v1.ErrConflict, map[string]any{
			"reason": "model_service_probe_failed", "status": resp.StatusCode, "detail": upstreamMessage(body),
		})
	}
	return parseProviderModels(body), nil
}

// probeKey uses the form value when present, otherwise the stored key: the endpoint may be
// re-tested without re-entering a write-only secret.
func (s *Service) probeKey(ctx context.Context, workspaceID, fromForm string) (string, error) {
	key := strings.TrimSpace(fromForm)
	if key != "" && !maskedSecret(key) {
		return key, nil
	}
	if workspaceID == "" {
		return "", v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "api_key", "reason": "required"})
	}
	resolved, err := s.Resolve(ctx, workspaceID)
	if err != nil || strings.TrimSpace(resolved.APIKey) == "" {
		return "", v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "api_key", "reason": "required"})
	}
	return resolved.APIKey, nil
}

// endpoint validates only what a model listing needs: the address and the protocol.
func endpoint(in Write) (string, string, error) {
	baseURL := strings.TrimSpace(in.BaseURL)
	parsed, err := url.Parse(baseURL)
	if err != nil || parsed.Host == "" || (parsed.Scheme != "http" && parsed.Scheme != "https") {
		return "", "", v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "base_url"})
	}
	api := strings.TrimSpace(in.API)
	if api == "" {
		api = APIOpenAICompletions
	}
	if !allowedAPIs[api] {
		return "", "", v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "api"})
	}
	return strings.TrimRight(baseURL, "/"), api, nil
}

// normalize validates and canonicalizes the configuration.
func normalize(in Write) (string, string, []Model, string, error) {
	baseURL := strings.TrimSpace(in.BaseURL)
	parsed, err := url.Parse(baseURL)
	if err != nil || parsed.Host == "" || (parsed.Scheme != "http" && parsed.Scheme != "https") {
		return "", "", nil, "", v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "base_url"})
	}
	api := strings.TrimSpace(in.API)
	if api == "" {
		api = APIOpenAICompletions
	}
	if !allowedAPIs[api] {
		return "", "", nil, "", v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "api"})
	}
	if len(in.Models) == 0 || len(in.Models) > MaxModels {
		return "", "", nil, "", v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "models"})
	}
	models := make([]Model, 0, len(in.Models))
	seen := map[string]bool{}
	for _, item := range in.Models {
		id := strings.TrimSpace(item.ID)
		if id == "" || utf8.RuneCountInString(id) > 120 {
			return "", "", nil, "", v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "models", "reason": "invalid_id"})
		}
		if seen[id] {
			return "", "", nil, "", v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "models", "reason": "duplicate_id"})
		}
		seen[id] = true
		model := Model{ID: id, Name: strings.TrimSpace(item.Name), Reasoning: item.Reasoning, Vision: item.Vision}
		if utf8.RuneCountInString(model.Name) > 80 {
			return "", "", nil, "", v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "models", "reason": "invalid_name"})
		}
		if item.ContextWindow < 0 || item.ContextWindow > 2_000_000 {
			return "", "", nil, "", v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "models", "reason": "invalid_context_window"})
		}
		if item.MaxTokens < 0 || item.MaxTokens > 1_000_000 {
			return "", "", nil, "", v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "models", "reason": "invalid_max_tokens"})
		}
		model.ContextWindow = item.ContextWindow
		model.MaxTokens = item.MaxTokens
		model.ThinkingLevels = normalizeThinkingLevels(item.ThinkingLevels)
		if len(model.ThinkingLevels) > 0 {
			model.Reasoning = true
		}
		models = append(models, model)
	}
	sort.SliceStable(models, func(i, j int) bool { return models[i].ID < models[j].ID })

	defaultModel := strings.TrimSpace(in.DefaultModel)
	if defaultModel == "" {
		defaultModel = models[0].ID
	}
	if !seen[defaultModel] {
		return "", "", nil, "", v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "default_model"})
	}
	return strings.TrimRight(baseURL, "/"), api, models, defaultModel, nil
}

// piThinkingLevels is the level order the bundled runtime accepts. Provider-declared levels are
// filtered to this set and kept in this order so the Agent picker and the runtime agree.
var piThinkingLevels = []string{"minimal", "low", "medium", "high", "xhigh", "max"}

func normalizeThinkingLevels(levels []string) []string {
	if len(levels) == 0 {
		return nil
	}
	declared := make(map[string]bool, len(levels))
	for _, level := range levels {
		declared[strings.ToLower(strings.TrimSpace(level))] = true
	}
	out := make([]string, 0, len(piThinkingLevels))
	for _, level := range piThinkingLevels {
		if declared[level] {
			out = append(out, level)
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

func decodeModels(raw []byte) []Model {
	if len(raw) == 0 {
		return []Model{}
	}
	var models []Model
	if err := json.Unmarshal(raw, &models); err != nil || models == nil {
		return []Model{}
	}
	return models
}

func maskedSecret(value string) bool {
	if utf8.RuneCountInString(value) < 4 {
		return false
	}
	for _, r := range value {
		switch r {
		case '•', '*', '·', '●':
		default:
			return false
		}
	}
	return true
}

func baseURLHint(baseURL string) string {
	hint := "model_service:" + baseURL
	if len(hint) > 120 {
		hint = hint[:120]
	}
	return hint
}

func shortError(err error) string {
	text := err.Error()
	if len(text) > 200 {
		text = text[:200]
	}
	return text
}

// upstreamMessage extracts a short human-readable message; the body is truncated so a large or
// binary response cannot reach the UI.
func upstreamMessage(body []byte) string {
	text := strings.TrimSpace(string(body))
	var payload struct {
		Error struct {
			Message string `json:"message"`
		} `json:"error"`
		Message string `json:"message"`
	}
	if json.Unmarshal(body, &payload) == nil {
		switch {
		case payload.Error.Message != "":
			text = payload.Error.Message
		case payload.Message != "":
			text = payload.Message
		}
	}
	text = strings.Join(strings.Fields(text), " ")
	if len(text) > 300 {
		text = text[:300]
	}
	if text == "" {
		text = fmt.Sprintf("upstream returned %d bytes without a message", len(body))
	}
	return text
}
