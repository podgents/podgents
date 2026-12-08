// Package llm is an OpenAI-compatible Chat Completions client for the platform's internal helper capabilities.
//
// It serves only lightweight calls initiated by the control plane itself (currently title generation when creating a topic). It does not run agents and does not pass caller model credentials to any execution tool. When no API key or base URL is configured, the client stays disabled: callers must check Enabled before issuing any request and fall back to local rules when disabled.
//
// Once configured, text the caller passes explicitly is sent to the configured model service. Whether it is enabled and what is sent are decided by control-plane configuration and the call site; this package does not log request bodies and does not echo upstream response bodies in errors.
package llm

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"strings"
	"time"
)

const (
	// DefaultBaseURL is used only when an API key is configured but no base URL is.
	DefaultBaseURL = "https://api.openai.com/v1"
	// FallbackModel is the lightweight model used when no default model is configured, so requests always carry a model field.
	FallbackModel = "gpt-4.1-mini"
	// defaultTimeout limits the total lifetime of a single helper call.
	defaultTimeout = 6 * time.Second
	// maxResponseBytes caps response size so a misbehaving upstream cannot stall the control plane.
	maxResponseBytes = 1 << 20
	// maxEmbeddingDims bounds stored vector sizes against malformed upstream payloads.
	maxEmbeddingDims = 4096
)

// ErrNotConfigured means the instance has no model endpoint configured; callers should silently fall back to local rules.
var ErrNotConfigured = errors.New("llm: no API key or base URL configured")

// ErrEmbeddingNotConfigured means no embedding model is configured; callers should fall back to lexical retrieval.
var ErrEmbeddingNotConfigured = errors.New("llm: no embedding model configured")

// Config holds instance configuration for helper model calls. APIKey is injected only from environment variables, never written to YAML.
type Config struct {
	APIKey         string
	BaseURL        string
	DefaultModel   string
	EmbeddingModel string
	Timeout        time.Duration
	// HTTPClient is a test seam; when nil, a default client with Timeout is used.
	HTTPClient *http.Client
}

// Client is an OpenAI-compatible helper model client. The zero value is unusable; construct it with New.
type Client struct {
	apiKey         string
	baseURL        string
	model          string
	embeddingModel string
	timeout        time.Duration
	configured     bool
	http           *http.Client
}

// New builds a client. It returns a disabled client when neither API key nor base URL is configured.
func New(cfg Config) *Client {
	apiKey := strings.TrimSpace(cfg.APIKey)
	baseURL := strings.TrimSpace(cfg.BaseURL)
	configured := apiKey != "" || baseURL != ""
	if baseURL == "" && configured {
		baseURL = DefaultBaseURL
	}
	model := strings.TrimSpace(cfg.DefaultModel)
	if model == "" {
		model = FallbackModel
	}
	embeddingModel := strings.TrimSpace(cfg.EmbeddingModel)
	timeout := cfg.Timeout
	if timeout <= 0 {
		timeout = defaultTimeout
	}
	httpClient := cfg.HTTPClient
	if httpClient == nil {
		httpClient = &http.Client{Timeout: timeout}
	}
	return &Client{
		apiKey:         apiKey,
		baseURL:        strings.TrimRight(baseURL, "/"),
		model:          model,
		embeddingModel: embeddingModel,
		timeout:        timeout,
		configured:     configured,
		http:           httpClient,
	}
}

// Enabled reports whether the instance has a model endpoint configured.
func (c *Client) Enabled() bool {
	return c != nil && c.configured
}

// EmbeddingEnabled reports whether both an endpoint and an embedding model are configured.
func (c *Client) EmbeddingEnabled() bool {
	return c.Enabled() && c.embeddingModel != ""
}

// DefaultModel returns the model name in use, for startup logs to confirm configuration; it contains no secrets.
func (c *Client) DefaultModel() string {
	if c == nil {
		return ""
	}
	return c.model
}

// EmbeddingModel returns the configured embedding model name, or empty when disabled.
func (c *Client) EmbeddingModel() string {
	if c == nil {
		return ""
	}
	return c.embeddingModel
}

type chatMessage struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

type chatRequest struct {
	Model    string        `json:"model"`
	Messages []chatMessage `json:"messages"`
}

type chatResponse struct {
	Choices []struct {
		Message chatMessage `json:"message"`
	} `json:"choices"`
}

// GenerateText performs one synchronous Chat Completions call and returns the assistant text.
//
// Callers must have checked Enabled; when disabled this returns ErrNotConfigured and never builds an HTTP request. A non-2xx upstream status, an undecodable response, or empty choices all return errors, leaving fallback to the caller.
func (c *Client) GenerateText(ctx context.Context, systemPrompt, userPrompt string) (string, error) {
	if !c.Enabled() {
		return "", ErrNotConfigured
	}
	if strings.TrimSpace(userPrompt) == "" {
		return "", errors.New("llm: empty prompt")
	}
	messages := make([]chatMessage, 0, 2)
	if strings.TrimSpace(systemPrompt) != "" {
		messages = append(messages, chatMessage{Role: "system", Content: systemPrompt})
	}
	messages = append(messages, chatMessage{Role: "user", Content: userPrompt})
	payload, err := json.Marshal(chatRequest{
		Model:    c.model,
		Messages: messages,
	})
	if err != nil {
		return "", fmt.Errorf("llm: encode request: %w", err)
	}
	endpoint := c.baseURL + "/chat/completions"
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(payload))
	if err != nil {
		return "", fmt.Errorf("llm: build request: %w", err)
	}
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Accept", "application/json")
	if c.apiKey != "" {
		request.Header.Set("Authorization", "Bearer "+c.apiKey)
	}
	response, err := c.http.Do(request)
	if err != nil {
		return "", fmt.Errorf("llm: request failed: %w", err)
	}
	defer func() { _ = response.Body.Close() }()
	if response.StatusCode < http.StatusOK || response.StatusCode >= http.StatusMultipleChoices {
		// Keep the upstream body out of the error: it may echo the request text.
		return "", fmt.Errorf("llm: upstream returned %s", response.Status)
	}
	var decoded chatResponse
	if err := json.NewDecoder(io.LimitReader(response.Body, maxResponseBytes)).Decode(&decoded); err != nil {
		return "", fmt.Errorf("llm: decode response: %w", err)
	}
	if len(decoded.Choices) == 0 {
		return "", errors.New("llm: response has no choices")
	}
	content := strings.TrimSpace(decoded.Choices[0].Message.Content)
	if content == "" {
		return "", errors.New("llm: response has empty content")
	}
	return content, nil
}

type embeddingRequest struct {
	Model string `json:"model"`
	Input string `json:"input"`
}

type embeddingResponse struct {
	Data []struct {
		Embedding []float32 `json:"embedding"`
	} `json:"data"`
}

// Embed computes a normalized float32 embedding vector using the configured OpenAI-compatible
// /embeddings endpoint. Returns ErrEmbeddingNotConfigured when embeddings are disabled.
func (c *Client) Embed(ctx context.Context, text string) ([]float32, error) {
	if !c.EmbeddingEnabled() {
		return nil, ErrEmbeddingNotConfigured
	}
	trimmed := strings.TrimSpace(text)
	if trimmed == "" {
		return nil, errors.New("llm: empty embedding input")
	}
	payload, err := json.Marshal(embeddingRequest{
		Model: c.embeddingModel,
		Input: trimmed,
	})
	if err != nil {
		return nil, fmt.Errorf("llm: encode embedding request: %w", err)
	}
	endpoint := c.baseURL + "/embeddings"
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(payload))
	if err != nil {
		return nil, fmt.Errorf("llm: build embedding request: %w", err)
	}
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Accept", "application/json")
	if c.apiKey != "" {
		request.Header.Set("Authorization", "Bearer "+c.apiKey)
	}
	response, err := c.http.Do(request)
	if err != nil {
		return nil, fmt.Errorf("llm: embedding request failed: %w", err)
	}
	defer func() { _ = response.Body.Close() }()
	if response.StatusCode < http.StatusOK || response.StatusCode >= http.StatusMultipleChoices {
		return nil, fmt.Errorf("llm: embedding upstream returned %s", response.Status)
	}
	var decoded embeddingResponse
	if err := json.NewDecoder(io.LimitReader(response.Body, maxResponseBytes)).Decode(&decoded); err != nil {
		return nil, fmt.Errorf("llm: decode embedding response: %w", err)
	}
	if len(decoded.Data) == 0 || len(decoded.Data[0].Embedding) == 0 {
		return nil, errors.New("llm: embedding response has no vector")
	}
	vec := decoded.Data[0].Embedding
	if len(vec) > maxEmbeddingDims {
		return nil, fmt.Errorf("llm: embedding dimension %d exceeds limit %d", len(vec), maxEmbeddingDims)
	}
	var normSq float64
	for _, v := range vec {
		f := float64(v)
		if math.IsNaN(f) || math.IsInf(f, 0) {
			return nil, errors.New("llm: embedding contains non-finite value")
		}
		normSq += f * f
	}
	if normSq == 0 {
		return nil, errors.New("llm: embedding vector has zero magnitude")
	}
	invNorm := float32(1.0 / math.Sqrt(normSq))
	out := make([]float32, len(vec))
	for i, v := range vec {
		out[i] = v * invNorm
	}
	return out, nil
}

// EncodeEmbedding packs a float32 vector into little-endian bytes for compact PostgreSQL bytea storage.
func EncodeEmbedding(vec []float32) []byte {
	if len(vec) == 0 {
		return nil
	}
	buf := make([]byte, len(vec)*4)
	for i, v := range vec {
		binary.LittleEndian.PutUint32(buf[i*4:], math.Float32bits(v))
	}
	return buf
}

// DecodeEmbedding unpacks little-endian IEEE-754 float32 bytes back into a slice.
func DecodeEmbedding(raw []byte) []float32 {
	if len(raw) == 0 || len(raw)%4 != 0 {
		return nil
	}
	n := len(raw) / 4
	if n > maxEmbeddingDims {
		return nil
	}
	out := make([]float32, n)
	for i := 0; i < n; i++ {
		out[i] = math.Float32frombits(binary.LittleEndian.Uint32(raw[i*4:]))
	}
	return out
}

// CosineSimilarity computes cosine similarity between two equal-length float32 vectors in [-1, 1].
func CosineSimilarity(a, b []float32) float64 {
	if len(a) == 0 || len(a) != len(b) {
		return 0
	}
	var dot, normA, normB float64
	for i := range a {
		fa := float64(a[i])
		fb := float64(b[i])
		dot += fa * fb
		normA += fa * fa
		normB += fb * fb
	}
	if normA == 0 || normB == 0 {
		return 0
	}
	sim := dot / (math.Sqrt(normA) * math.Sqrt(normB))
	if sim > 1 {
		return 1
	}
	if sim < -1 {
		return -1
	}
	return sim
}
