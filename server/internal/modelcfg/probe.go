package modelcfg

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"

	v1 "github.com/podgents/podgents/contracts/go/v1"
)

// Probe checks the endpoint with the given credential and returns the models it reports.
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

// probeKey uses the form value when present, otherwise falls back to the stored key.
func (s *Service) probeKey(ctx context.Context, workspaceID, fromForm string) (string, error) {
	key := strings.TrimSpace(fromForm)
	if key != "" && !maskedSecret(key) {
		return key, nil
	}
	if workspaceID == "" {
		return "", v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "api_key", "reason": "required"})
	}
	resolved, err := s.Resolve(ctx, s.pool, workspaceID)
	if err != nil || strings.TrimSpace(resolved.APIKey) == "" {
		return "", v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "api_key", "reason": "required"})
	}
	return resolved.APIKey, nil
}

func shortError(err error) string {
	text := err.Error()
	if len(text) > 200 {
		text = text[:200]
	}
	return text
}

// upstreamMessage extracts a short human-readable error message from a bounded upstream body.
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
