package toolchain

import (
	"bufio"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"

	"github.com/podgents/podgents/daemon/internal/tools"
)

func acpToolInput(update acpUpdate) map[string]any {
	if len(update.RawInput) > 0 {
		return update.RawInput
	}
	return update.Args
}

func acpToolName(update acpUpdate, fallback string) string {
	if strings.TrimSpace(update.Name) != "" {
		return truncate(update.Name, 120)
	}
	if strings.TrimSpace(update.Title) != "" {
		return truncate(update.Title, 120)
	}
	if strings.TrimSpace(update.Kind) != "" {
		return update.Kind
	}
	if strings.TrimSpace(fallback) != "" {
		return fallback
	}
	return "tool"
}

func parseACPUsagePayload(raw json.RawMessage) (Usage, bool) {
	trimmed := strings.TrimSpace(string(raw))
	if trimmed == "" || trimmed == "null" {
		return Usage{Completeness: CompletenessMissing}, false
	}
	var fields struct {
		InputTokens       *int64 `json:"inputTokens"`
		OutputTokens      *int64 `json:"outputTokens"`
		CachedReadTokens  *int64 `json:"cachedReadTokens"`
		CachedWriteTokens *int64 `json:"cachedWriteTokens"`
		TotalTokens       *int64 `json:"totalTokens"`
		InputSnake        *int64 `json:"input_tokens"`
		OutputSnake       *int64 `json:"output_tokens"`
		CacheReadSnake    *int64 `json:"cache_read_input_tokens"`
		CacheWriteSnake   *int64 `json:"cache_creation_input_tokens"`
		TotalSnake        *int64 `json:"total_tokens"`
	}
	if err := json.Unmarshal(raw, &fields); err != nil {
		return Usage{Completeness: CompletenessMissing}, false
	}
	inTok := fields.InputTokens
	if inTok == nil {
		inTok = fields.InputSnake
	}
	outTok := fields.OutputTokens
	if outTok == nil {
		outTok = fields.OutputSnake
	}
	cacheRead := fields.CachedReadTokens
	if cacheRead == nil {
		cacheRead = fields.CacheReadSnake
	}
	cacheWrite := fields.CachedWriteTokens
	if cacheWrite == nil {
		cacheWrite = fields.CacheWriteSnake
	}
	totalTok := fields.TotalTokens
	if totalTok == nil {
		totalTok = fields.TotalSnake
	}
	if inTok == nil && outTok == nil && cacheRead == nil && cacheWrite == nil {
		return Usage{Completeness: CompletenessMissing}, false
	}
	usage := Usage{Completeness: CompletenessPartial}
	if inTok != nil {
		usage.InputTokens = *inTok
		usage.Completeness = CompletenessComplete
	}
	if outTok != nil {
		usage.OutputTokens = *outTok
	}
	var cacheSum int64
	if cacheRead != nil {
		usage.CacheReadInputTokens = *cacheRead
		cacheSum += *cacheRead
	}
	if cacheWrite != nil {
		usage.CacheWriteInputTokens = *cacheWrite
		cacheSum += *cacheWrite
	}
	// When totalTokens already equals inputTokens + outputTokens (and inputTokens covers cached
	// tokens), inputTokens already includes cache reads/writes; otherwise fold cache into input.
	inputIncludesCache := totalTok != nil && inTok != nil && outTok != nil &&
		*totalTok == *inTok+*outTok && *inTok >= cacheSum
	if !inputIncludesCache {
		usage.InputTokens += cacheSum
	}
	usage.TotalTokens = usage.InputTokens + usage.OutputTokens
	return usage, true
}

func extractACPPromptResultUsage(result json.RawMessage) (Usage, bool) {
	trimmed := strings.TrimSpace(string(result))
	if trimmed == "" || trimmed == "null" {
		return Usage{Completeness: CompletenessMissing}, false
	}
	var payload struct {
		Usage json.RawMessage `json:"usage"`
		Meta  struct {
			Usage json.RawMessage `json:"usage"`
		} `json:"_meta"`
	}
	if err := json.Unmarshal(result, &payload); err != nil {
		return Usage{Completeness: CompletenessMissing}, false
	}
	if u, ok := parseACPUsagePayload(payload.Usage); ok {
		return u, true
	}
	if u, ok := parseACPUsagePayload(payload.Meta.Usage); ok {
		return u, true
	}
	return Usage{Completeness: CompletenessMissing}, false
}

// readKimiSessionWireUsage scans Kimi CLI's wire.jsonl for the given session and sums
// StatusUpdate.payload.token_usage records from the latest TurnBegin to the end of the file.
// Kimi's ACP transport does not emit usage_update notifications over stdout, recording
// per-step token usage in its session wire log instead.
func readKimiSessionWireUsage(sessionID string) (Usage, bool) {
	sessionID = strings.TrimSpace(sessionID)
	if sessionID == "" {
		return Usage{Completeness: CompletenessMissing}, false
	}
	roots := make([]string, 0, 4)
	for _, envKey := range []string{"KIMI_SHARE_DIR", "KIMI_CODE_HOME"} {
		if dir := strings.TrimSpace(os.Getenv(envKey)); dir != "" {
			roots = append(roots, filepath.Join(dir, "sessions"))
		}
	}
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		roots = append(roots,
			filepath.Join(home, ".kimi", "sessions"),
			filepath.Join(home, ".kimi-code", "sessions"),
		)
	}
	for _, root := range roots {
		matches, _ := filepath.Glob(filepath.Join(root, "*", sessionID, "wire.jsonl"))
		matches = append(matches, filepath.Join(root, sessionID, "wire.jsonl"))
		for _, path := range matches {
			if usage, ok := parseKimiWireLogUsage(path); ok {
				return usage, true
			}
		}
	}
	return Usage{Completeness: CompletenessMissing}, false
}

func parseKimiWireLogUsage(path string) (Usage, bool) {
	file, err := os.Open(path)
	if err != nil {
		return Usage{Completeness: CompletenessMissing}, false
	}
	defer func() { _ = file.Close() }()
	scanner := bufio.NewScanner(file)
	scanner.Buffer(make([]byte, 64*1024), 4*1024*1024)

	var inOther, outTok, cacheRead, cacheWrite int64
	var initIn, initCacheRead, lastCtx int64
	hasTurnUsage := false
	hasInit := false
	seenMessages := map[string]bool{}
	for scanner.Scan() {
		var record struct {
			Message struct {
				Type    string `json:"type"`
				Payload struct {
					MessageID  string `json:"message_id"`
					TokenUsage *struct {
						InputOther         int64 `json:"input_other"`
						Output             int64 `json:"output"`
						InputCacheRead     int64 `json:"input_cache_read"`
						InputCacheCreation int64 `json:"input_cache_creation"`
					} `json:"token_usage"`
				} `json:"payload"`
			} `json:"message"`
		}
		if err := json.Unmarshal(scanner.Bytes(), &record); err != nil {
			continue
		}
		switch record.Message.Type {
		case "TurnBegin":
			inOther, outTok, cacheRead, cacheWrite = 0, 0, 0, 0
			initIn, initCacheRead, lastCtx = 0, 0, 0
			hasTurnUsage = false
			hasInit = false
			seenMessages = map[string]bool{}
		case "StatusUpdate":
			tu := record.Message.Payload.TokenUsage
			if tu == nil {
				continue
			}
			if msgID := strings.TrimSpace(record.Message.Payload.MessageID); msgID != "" {
				if seenMessages[msgID] {
					continue
				}
				seenMessages[msgID] = true
			}
			stepIn := tu.InputOther + tu.InputCacheRead + tu.InputCacheCreation
			if stepIn > 0 {
				if !hasInit {
					hasInit = true
					initIn = stepIn
					initCacheRead = tu.InputCacheRead
				}
				lastCtx = stepIn
			}
			inOther += tu.InputOther
			outTok += tu.Output
			cacheRead += tu.InputCacheRead
			cacheWrite += tu.InputCacheCreation
			hasTurnUsage = true
		}
	}
	if !hasTurnUsage {
		return Usage{Completeness: CompletenessMissing}, false
	}
	usage := Usage{
		InputTokens:            inOther + cacheRead + cacheWrite,
		OutputTokens:           outTok,
		CacheReadInputTokens:   cacheRead,
		CacheWriteInputTokens:  cacheWrite,
		ContextTokens:          lastCtx,
		InitialInputTokens:     initIn,
		InitialCacheReadTokens: initCacheRead,
		HasInitialSample:       hasInit,
		Completeness:           CompletenessComplete,
	}
	usage.TotalTokens = usage.InputTokens + usage.OutputTokens
	return usage, true
}

// acpMcpServers maps platform MCP connections to ACP session/new parameters.
//
// In ACP v1, headers is an array of {name, value} objects (always non-null).
// ZeroClaw and Cline do not wire mcpServers injection over ACP and receive an empty slice.
func acpMcpServers(tool tools.Tool, servers []McpServer) []map[string]any {
	if tool == tools.ZeroClaw || tool == tools.Cline || len(servers) == 0 {
		return []map[string]any{}
	}
	out := make([]map[string]any, 0, len(servers))
	for _, server := range servers {
		headers := make([]map[string]string, 0, 1)
		if server.Secret != "" {
			headers = append(headers, map[string]string{
				"name":  "Authorization",
				"value": "Bearer " + server.Secret,
			})
		}
		entry := map[string]any{
			"name":    server.Name,
			"type":    "http",
			"url":     server.Endpoint,
			"headers": headers,
		}
		out = append(out, entry)
	}
	return out
}
