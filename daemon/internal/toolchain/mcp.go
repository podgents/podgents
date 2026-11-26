// MCP injection: turn connections issued by the lease into MCP configs that tools can actually use (AG-08, EX-03).
//
// Boundaries (SEC-02):
//   - Connection secrets go only into the tool subprocess environment; config files contain only `${ENV}` placeholders or variable names.
//   - Secrets never enter argv, logs, events or the ledger; diagnostics keep only connection name and status code.
//   - Each run gets its own config, keyed by this run's runID or working directory, and cleaned up on exit (including cancel, timeout, startup failure).
package toolchain

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/podgents/podgents/daemon/internal/tools"
)

// Stable failure reasons for MCP injection. The execution layer maps these to run failure
// reason codes so a failed call surfaces at startup instead of becoming an ordinary success reply.
var (
	ErrMcpTransportUnsupported = errors.New("mcp_transport_unsupported")
	ErrMcpEndpointInvalid      = errors.New("mcp_endpoint_invalid")
	ErrMcpUnreachable          = errors.New("mcp_unreachable")
	ErrMcpUnauthorized         = errors.New("mcp_unauthorized")
	ErrMcpUnavailable          = errors.New("mcp_unavailable")
	ErrMcpConfigConflict       = errors.New("mcp_config_conflict")
)

const (
	// McpProbeTimeout bounds one MCP initialize per connection before the tool process starts.
	// It checks whether this config works now, independent of the tool startup timeout (ToolTimeout):
	// a cold endpoint slower than this is reported as retryable mcp_unavailable, not swallowed as success.
	McpProbeTimeout = 3 * time.Second
	// mcpTokenEnvPrefix/Suffix form the secret env var name: PODGENTS_MCP_<n>_TOKEN.
	mcpTokenEnvPrefix  = "PODGENTS_MCP_"
	mcpTokenEnvSuffix  = "_TOKEN"
	mcpProtocolVersion = "2025-06-18"
	maxMcpSlugLength   = 20
)

// McpBinding is one MCP binding issued by the control plane (not normalized).
type McpBinding struct {
	ConnectionID string
	Name         string
	Endpoint     string
	Transport    string
	// Secret only appears in this run's subprocess environment; never serialized or logged.
	Secret string `json:"-"`
}

// McpServer is a normalized injection entry: stable name and a dedicated secret env var.
type McpServer struct {
	Name     string
	Endpoint string
	// An empty TokenEnv means the connection needs no auth.
	TokenEnv string
	Secret   string `json:"-"`
}

// String keeps accidental log output limited to the name and env var name.
func (s McpServer) String() string {
	return fmt.Sprintf("McpServer{name=%s endpoint=%s token_env=%s}", s.Name, s.Endpoint, s.TokenEnv)
}

// ResolveMcp normalizes the bindings: validates transport/endpoint, assigns stable names and secret env vars.
//
// Names must be valid for all three tools (Pi accepts only letters/digits/_/-) and carry a connection ID suffix
// so they cannot overwrite an operator-configured server of the same name. Numbering after sorting by
// connection_id keeps the same config reproducible across retries, resumes and diagnostics (no map iteration order).
func ResolveMcp(bindings []McpBinding) ([]McpServer, error) {
	if len(bindings) == 0 {
		return nil, nil
	}
	sorted := make([]McpBinding, len(bindings))
	copy(sorted, bindings)
	sort.Slice(sorted, func(i, j int) bool {
		if sorted[i].ConnectionID != sorted[j].ConnectionID {
			return sorted[i].ConnectionID < sorted[j].ConnectionID
		}
		return sorted[i].Name < sorted[j].Name
	})

	servers := make([]McpServer, 0, len(sorted))
	seen := make(map[string]bool, len(sorted))
	for index, binding := range sorted {
		if err := validateMcpTransport(binding.Transport); err != nil {
			return nil, err
		}
		endpoint, err := normalizeMcpEndpoint(binding.Endpoint)
		if err != nil {
			return nil, err
		}
		name := mcpServerName(binding)
		if seen[name] {
			name = name + "_" + strconv.Itoa(index+1)
		}
		seen[name] = true
		server := McpServer{Name: name, Endpoint: endpoint}
		if strings.TrimSpace(binding.Secret) != "" {
			server.TokenEnv = fmt.Sprintf("%s%d%s", mcpTokenEnvPrefix, index+1, mcpTokenEnvSuffix)
			server.Secret = binding.Secret
		}
		servers = append(servers, server)
	}
	return servers, nil
}

// validateMcpTransport accepts only streamable HTTP from the product contract; legacy sse/stdio fail
// explicitly rather than silently degrading into "injection looks successful".
func validateMcpTransport(transport string) error {
	switch strings.ToLower(strings.TrimSpace(transport)) {
	case "", "http", "streamable-http", "streamable_http":
		return nil
	default:
		return fmt.Errorf("%w: %s", ErrMcpTransportUnsupported, strings.TrimSpace(transport))
	}
}

func normalizeMcpEndpoint(endpoint string) (string, error) {
	parsed, err := url.Parse(strings.TrimSpace(endpoint))
	if err != nil || parsed.Host == "" || (parsed.Scheme != "http" && parsed.Scheme != "https") {
		return "", fmt.Errorf("%w: %s", ErrMcpEndpointInvalid, redactEndpoint(endpoint))
	}
	return parsed.String(), nil
}

// redactEndpoint exposes only scheme and host so a possible query string never reaches failure reasons.
func redactEndpoint(endpoint string) string {
	parsed, err := url.Parse(strings.TrimSpace(endpoint))
	if err != nil || parsed.Scheme == "" {
		return "<invalid>"
	}
	return parsed.Scheme + "://" + parsed.Host
}

// mcpServerName builds the tool-side server name: podgents_<slug>_<first 8 chars of connection ID>.
// The prefix avoids overwriting an operator-configured server of the same name; the suffix keeps
// same-named connections from affecting each other.
func mcpServerName(binding McpBinding) string {
	slug := slugifyMcpName(binding.Name)
	if slug == "" {
		slug = "mcp"
	}
	if len(slug) > maxMcpSlugLength {
		slug = strings.Trim(slug[:maxMcpSlugLength], "_")
	}
	suffix := strings.ReplaceAll(strings.ToLower(strings.TrimSpace(binding.ConnectionID)), "-", "")
	if len(suffix) > 8 {
		suffix = suffix[:8]
	}
	if suffix == "" {
		suffix = "conn"
	}
	return "podgents_" + slug + "_" + suffix
}

func slugifyMcpName(name string) string {
	var builder strings.Builder
	lastUnderscore := false
	for _, r := range strings.ToLower(strings.TrimSpace(name)) {
		switch {
		case (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9'):
			builder.WriteRune(r)
			lastUnderscore = false
		default:
			if !lastUnderscore {
				builder.WriteRune('_')
				lastUnderscore = true
			}
		}
	}
	return strings.Trim(builder.String(), "_")
}

// ProbeMcp performs a real MCP initialize for each connection before the tool process starts:
// unreachable, auth failure and protocol mismatch surface here as stable reasons instead of
// letting the run "succeed as usual".
func ProbeMcp(ctx context.Context, servers []McpServer, timeout time.Duration) error {
	if timeout <= 0 {
		timeout = McpProbeTimeout
	}
	client := &http.Client{Timeout: timeout}
	for _, server := range servers {
		if err := probeMcpServer(ctx, client, server); err != nil {
			return err
		}
	}
	return nil
}

func probeMcpServer(ctx context.Context, client *http.Client, server McpServer) error {
	payload, err := json.Marshal(map[string]any{
		"jsonrpc": "2.0", "id": "podgents-probe", "method": "initialize",
		"params": map[string]any{
			"protocolVersion": mcpProtocolVersion,
			"capabilities":    map[string]any{},
			"clientInfo":      map[string]any{"name": "podgents-daemon", "version": "probe"},
		},
	})
	if err != nil {
		return fmt.Errorf("%w: %s", ErrMcpUnavailable, server.Name)
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, server.Endpoint, bytes.NewReader(payload))
	if err != nil {
		return fmt.Errorf("%w: %s", ErrMcpEndpointInvalid, server.Name)
	}
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Accept", "application/json, text/event-stream")
	// The auth header is built only here and never written into any error text.
	if server.TokenEnv != "" && server.Secret != "" {
		request.Header.Set("Authorization", "Bearer "+server.Secret)
	}
	response, err := client.Do(request)
	if err != nil {
		return fmt.Errorf("%w: %s: %s", ErrMcpUnreachable, server.Name, redactTransportError(err))
	}
	defer func() { _ = response.Body.Close() }()
	body, _ := io.ReadAll(io.LimitReader(response.Body, 64*1024))
	switch {
	case response.StatusCode == http.StatusUnauthorized || response.StatusCode == http.StatusForbidden:
		return fmt.Errorf("%w: %s: status %d", ErrMcpUnauthorized, server.Name, response.StatusCode)
	case response.StatusCode < 200 || response.StatusCode >= 300:
		return fmt.Errorf("%w: %s: status %d", ErrMcpUnavailable, server.Name, response.StatusCode)
	}
	if !isMcpInitializeResponse(response.Header.Get("Content-Type"), body) {
		return fmt.Errorf("%w: %s: response is not an MCP initialize result", ErrMcpUnavailable, server.Name)
	}
	return nil
}

// redactTransportError strips the full URL (possibly with query string) from *url.Error, leaving only the error text.
func redactTransportError(err error) string {
	var urlErr *url.Error
	if errors.As(err, &urlErr) {
		return urlErr.Err.Error()
	}
	return err.Error()
}

// isMcpInitializeResponse accepts a JSON response or a JSON-RPC result/error object inside SSE frames.
func isMcpInitializeResponse(contentType string, body []byte) bool {
	candidates := make([][]byte, 0, 2)
	if strings.Contains(strings.ToLower(contentType), "text/event-stream") {
		for _, line := range strings.Split(string(body), "\n") {
			if after, ok := strings.CutPrefix(strings.TrimSpace(line), "data:"); ok {
				candidates = append(candidates, []byte(strings.TrimSpace(after)))
			}
		}
	} else {
		candidates = append(candidates, body)
	}
	for _, candidate := range candidates {
		var envelope struct {
			Result json.RawMessage `json:"result"`
			Error  json.RawMessage `json:"error"`
		}
		if err := json.Unmarshal(candidate, &envelope); err != nil {
			continue
		}
		if len(envelope.Result) > 0 || len(envelope.Error) > 0 {
			return true
		}
	}
	return false
}

// mcpPlan is one run's injection artifacts: config, env vars and cleanup.
type mcpPlan struct {
	servers []McpServer
	env     []string
	// file is the config path for file-based tools (Claude/Pi), used by adapters to build args.
	file    string
	cleanup func()
}

// prepareMcp prepares MCP injection for this run: secrets go to the environment, config files are placed per tool.
func prepareMcp(tool tools.Tool, req Request, runID string) (*mcpPlan, error) {
	plan := &mcpPlan{servers: req.Mcp}
	if len(plan.servers) == 0 {
		// With no bindings, write no files and add no args (a binding-free run behaves as before).
		plan.cleanup = func() {}
		return plan, nil
	}
	for _, server := range plan.servers {
		if server.TokenEnv == "" || server.Secret == "" {
			continue
		}
		plan.env = append(plan.env, server.TokenEnv+"="+server.Secret)
	}
	switch tool {
	case tools.ClaudeCode, tools.CodeBuddy, tools.Qoder, tools.QoderCN, tools.Qwen, tools.Copilot:
		path, cleanup, err := writeClaudeMcpConfig(req.McpDir, runID, plan.servers)
		if err != nil {
			return nil, err
		}
		plan.file, plan.cleanup = path, cleanup
	case tools.Pi:
		path, cleanup, err := mergePiMcpConfig(req.Dir, plan.servers)
		if err != nil {
			return nil, err
		}
		plan.file, plan.cleanup = path, cleanup
	case tools.Cursor:
		path, cleanup, err := mergeCursorMcpConfig(req.Dir, plan.servers)
		if err != nil {
			return nil, err
		}
		plan.file, plan.cleanup = path, cleanup
	case tools.OpenCode, tools.CodeArts:
		envEntry, err := buildOpenCodeMcpEnv(plan.servers)
		if err != nil {
			return nil, err
		}
		if envEntry != "" {
			plan.env = append(plan.env, envEntry)
		}
	}
	if plan.cleanup == nil {
		plan.cleanup = func() {}
	}
	return plan, nil
}

// writeClaudeMcpConfig writes this run's private Claude config (dir 0700, file 0600).
// It contains only placeholders, no secrets, and is removed when the run ends.
func writeClaudeMcpConfig(dir, runID string, servers []McpServer) (string, func(), error) {
	if strings.TrimSpace(dir) == "" {
		return "", nil, fmt.Errorf("%w: daemon mcp directory is not configured", ErrMcpUnavailable)
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", nil, fmt.Errorf("%w: create mcp directory: %s", ErrMcpUnavailable, err)
	}
	payload := map[string]any{"mcpServers": map[string]any{}}
	entries := payload["mcpServers"].(map[string]any)
	for _, server := range servers {
		entries[server.Name] = map[string]any{
			"type":    "http",
			"url":     server.Endpoint,
			"headers": bearerHeaders(server),
		}
	}
	data, err := json.MarshalIndent(payload, "", "  ")
	if err != nil {
		return "", nil, fmt.Errorf("%w: encode mcp config", ErrMcpUnavailable)
	}
	path := filepath.Join(dir, "claude-"+runID+".json")
	if err := writeFileAtomic(path, data, 0o600); err != nil {
		return "", nil, fmt.Errorf("%w: write mcp config: %s", ErrMcpUnavailable, err)
	}
	cleanup := func() { _ = os.Remove(path) }
	return path, cleanup, nil
}

// mergePiMcpConfig merges this run's connections into the project-level .pi/mcp.json in the working directory.
//
// Pi only reads project- and user-level files, and changing the config root also loses models and login,
// so injection must happen in the project. An existing file is merged first and restored byte-for-byte
// afterwards, never overwriting user content. Writes use a temp file + rename so a crash cannot leave
// a half-written file that breaks the next parse.
func mergePiMcpConfig(workDir string, servers []McpServer) (string, func(), error) {
	if strings.TrimSpace(workDir) == "" {
		return "", nil, fmt.Errorf("%w: working directory is required for pi mcp config", ErrMcpConfigConflict)
	}
	piDir := filepath.Join(workDir, ".pi")
	path := filepath.Join(piDir, "mcp.json")

	original, err := os.ReadFile(path)
	existed := err == nil
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return "", nil, fmt.Errorf("%w: read %s: %s", ErrMcpConfigConflict, path, err)
	}
	payload := map[string]any{}
	if existed {
		if err := json.Unmarshal(original, &payload); err != nil {
			return "", nil, fmt.Errorf("%w: %s is not valid JSON", ErrMcpConfigConflict, path)
		}
	}
	entries, ok := payload["mcpServers"].(map[string]any)
	if !ok {
		entries = map[string]any{}
	}
	for _, server := range servers {
		entry := map[string]any{"url": server.Endpoint, "type": "http", "exposure": "direct"}
		if headers := bearerHeaders(server); len(headers) > 0 {
			entry["headers"] = headers
		}
		entries[server.Name] = entry
	}
	payload["mcpServers"] = entries
	data, err := json.MarshalIndent(payload, "", "  ")
	if err != nil {
		return "", nil, fmt.Errorf("%w: encode pi mcp config", ErrMcpConfigConflict)
	}

	_, statErr := os.Stat(piDir)
	piDirExisted := statErr == nil
	if err := os.MkdirAll(piDir, 0o700); err != nil {
		return "", nil, fmt.Errorf("%w: create %s: %s", ErrMcpConfigConflict, piDir, err)
	}
	if err := writeFileAtomic(path, data, 0o600); err != nil {
		return "", nil, fmt.Errorf("%w: write %s: %s", ErrMcpConfigConflict, path, err)
	}
	cleanup := func() {
		if existed {
			_ = writeFileAtomic(path, original, 0o600)
			return
		}
		_ = os.Remove(path)
		if !piDirExisted {
			_ = os.Remove(piDir)
		}
	}
	return path, cleanup, nil
}

// mergeCursorMcpConfig merges this run's connections into the project-level .cursor/mcp.json in the working directory
// using ${ENV} placeholders, and restores or removes the file on cleanup.
func mergeCursorMcpConfig(workDir string, servers []McpServer) (string, func(), error) {
	if strings.TrimSpace(workDir) == "" {
		return "", nil, fmt.Errorf("%w: working directory is required for cursor mcp config", ErrMcpConfigConflict)
	}
	cursorDir := filepath.Join(workDir, ".cursor")
	path := filepath.Join(cursorDir, "mcp.json")

	original, err := os.ReadFile(path)
	existed := err == nil
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return "", nil, fmt.Errorf("%w: read %s: %s", ErrMcpConfigConflict, path, err)
	}
	payload := map[string]any{}
	if existed {
		if err := json.Unmarshal(original, &payload); err != nil {
			return "", nil, fmt.Errorf("%w: %s is not valid JSON", ErrMcpConfigConflict, path)
		}
	}
	entries, ok := payload["mcpServers"].(map[string]any)
	if !ok {
		entries = map[string]any{}
	}
	for _, server := range servers {
		entry := map[string]any{"url": server.Endpoint}
		if headers := bearerHeaders(server); len(headers) > 0 {
			entry["headers"] = headers
		}
		entries[server.Name] = entry
	}
	payload["mcpServers"] = entries
	data, err := json.MarshalIndent(payload, "", "  ")
	if err != nil {
		return "", nil, fmt.Errorf("%w: encode cursor mcp config", ErrMcpConfigConflict)
	}

	_, statErr := os.Stat(cursorDir)
	cursorDirExisted := statErr == nil
	if err := os.MkdirAll(cursorDir, 0o700); err != nil {
		return "", nil, fmt.Errorf("%w: create %s: %s", ErrMcpConfigConflict, cursorDir, err)
	}
	if err := writeFileAtomic(path, data, 0o600); err != nil {
		return "", nil, fmt.Errorf("%w: write %s: %s", ErrMcpConfigConflict, path, err)
	}
	cleanup := func() {
		if existed {
			_ = writeFileAtomic(path, original, 0o600)
			return
		}
		_ = os.Remove(path)
		if !cursorDirExisted {
			_ = os.Remove(cursorDir)
		}
	}
	return path, cleanup, nil
}

// buildOpenCodeMcpEnv builds the OPENCODE_CONFIG_CONTENT environment variable for OpenCode and CodeArts.
// No files are written to disk; the configuration lives only in the subprocess environment.
func buildOpenCodeMcpEnv(servers []McpServer) (string, error) {
	if len(servers) == 0 {
		return "", nil
	}
	mcpMap := make(map[string]any, len(servers))
	for _, server := range servers {
		entry := map[string]any{
			"type":    "remote",
			"url":     server.Endpoint,
			"enabled": true,
		}
		if server.Secret != "" {
			entry["headers"] = map[string]string{
				"Authorization": "Bearer " + server.Secret,
			}
		}
		mcpMap[server.Name] = entry
	}
	data, err := json.Marshal(map[string]any{"mcp": mcpMap})
	if err != nil {
		return "", fmt.Errorf("%w: encode opencode mcp config", ErrMcpUnavailable)
	}
	return "OPENCODE_CONFIG_CONTENT=" + string(data), nil
}

// bearerHeaders adds Authorization only for connections that need auth, with an env var placeholder as the value.
func bearerHeaders(server McpServer) map[string]any {
	if server.TokenEnv == "" {
		return map[string]any{}
	}
	return map[string]any{"Authorization": "Bearer ${" + server.TokenEnv + "}"}
}

// writeFileAtomic writes via a temp file in the same directory + rename so a crash cannot leave a half-written file.
func writeFileAtomic(path string, data []byte, perm os.FileMode) error {
	dir := filepath.Dir(path)
	temp, err := os.CreateTemp(dir, ".podgents-mcp-*")
	if err != nil {
		return err
	}
	tempPath := temp.Name()
	cleanup := func() { _ = os.Remove(tempPath) }
	if err := temp.Chmod(perm); err != nil {
		_ = temp.Close()
		cleanup()
		return err
	}
	if _, err := temp.Write(data); err != nil {
		_ = temp.Close()
		cleanup()
		return err
	}
	if err := temp.Sync(); err != nil {
		_ = temp.Close()
		cleanup()
		return err
	}
	if err := temp.Close(); err != nil {
		cleanup()
		return err
	}
	if err := os.Rename(tempPath, path); err != nil {
		cleanup()
		return err
	}
	return nil
}

// tomlString renders a TOML string (Codex parses -c overrides as TOML). Literal strings are preferred because cmd.exe cannot carry
// double quotes through a batch shim unchanged, while URLs, variable names and Windows paths need
// no escape handling in that form. Values containing a single quote or a line break fall back to
// a basic string.
func tomlString(value string) string {
	if !strings.ContainsAny(value, "'\r\n") {
		return "'" + value + "'"
	}
	replacer := strings.NewReplacer(`\`, `\\`, `"`, `\"`, "\r", `\r`, "\n", `\n`)
	return `"` + replacer.Replace(value) + `"`
}

// SweepMcpConfigDir removes injection config files left by an abnormally terminated process (kill/crash).
//
// It only deletes filenames this layer writes (claude-* and .podgents-mcp-*); those files hold only
// placeholders, no secrets, and removal is idempotent. Normal exit and cancellation are handled by
// Run.cleanup; this only covers the case where the process had no chance to clean up.
func SweepMcpConfigDir(dir string) (int, error) {
	if strings.TrimSpace(dir) == "" {
		return 0, nil
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return 0, nil
		}
		return 0, err
	}
	removed := 0
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		name := entry.Name()
		if !strings.HasPrefix(name, "claude-") && !strings.HasPrefix(name, ".podgents-mcp-") {
			continue
		}
		if err := os.Remove(filepath.Join(dir, name)); err == nil {
			removed++
		}
	}
	return removed, nil
}
