package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"

	"github.com/podgents/podgents/cli/internal/cli"
)

// Shared HTTP invocation, confirmation, polling, and file/input reading helpers.

func (inv *invocation) client() *cli.Client {
	if inv.cachedClient == nil {
		client := cli.NewClient(inv.endpoint.URL, inv.endpoint.Token)
		if inv.flags != nil {
			client.OperationID = strings.TrimSpace(inv.flags.String("operation-id"))
		}
		inv.cachedClient = client
	}
	return inv.cachedClient
}

func (inv *invocation) requestKey() string {
	if inv.flags != nil {
		if key := strings.TrimSpace(inv.flags.String("idempotency-key")); key != "" {
			return key
		}
	}
	return cli.NewIdempotencyKey()
}

func (inv *invocation) call(method, path string, query url.Values, body any) (json.RawMessage, cli.Response, error) {
	ctx, cancel := context.WithTimeout(context.Background(), inv.timeout())
	defer cancel()
	return inv.callWith(ctx, method, path, query, body)
}

func (inv *invocation) callTimeout(timeout time.Duration, method, path string, query url.Values, body any) (json.RawMessage, error) {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	raw, _, err := inv.callWith(ctx, method, path, query, body)
	return raw, err
}

func (inv *invocation) callWith(ctx context.Context, method, path string, query url.Values, body any) (json.RawMessage, cli.Response, error) {
	req := cli.Request{Method: method, Path: path, Query: query, Body: body, IfMatch: inv.ifMatch}
	if method != http.MethodGet {
		req.IdempotencyKey = inv.requestKey()
	}
	if inv.flags != nil {
		if v := inv.flags.Int("if-version"); v != 0 {
			req.IfMatch = v
		}
	}
	var raw json.RawMessage
	resp, err := inv.client().Do(ctx, req, &raw)
	return raw, resp, err
}

func (inv *invocation) record(method, path string, query url.Values, body any) int {
	raw, _, err := inv.call(method, path, query, body)
	if err != nil {
		return inv.out.Error(err)
	}
	return inv.outputRecord(raw)
}

func (inv *invocation) releaseTimeout() time.Duration {
	if inv.flags != nil && inv.flags.Changed("timeout") {
		return inv.timeout()
	}
	return 5 * time.Minute
}

func (inv *invocation) ws() (string, error) {
	if err := inv.requireEndpoint(); err != nil {
		return "", err
	}
	return inv.resolveWorkspace()
}

func (inv *invocation) arg(index int, name string) (string, error) {
	if index < len(inv.args) {
		if value := strings.TrimSpace(inv.args[index]); value != "" {
			return value, nil
		}
	}
	return "", usageErr("missing_argument", map[string]any{"argument": name})
}

func (inv *invocation) requireFlag(name, hint string) (string, error) {
	if value := strings.TrimSpace(inv.flags.String(name)); value != "" {
		return value, nil
	}
	return "", missingFlagErr(hint)
}

func (inv *invocation) requireYes(cmd string) error {
	if inv.flags.Bool("yes") {
		return nil
	}
	return &cli.UsageError{Code: "cli.confirmation_required", Reason: "confirmation_required", Details: map[string]any{"command": cmd, "flag": "--yes"}}
}

func (inv *invocation) requireNameConfirm(cmd, expected string) error {
	provided := strings.TrimSpace(inv.flags.String("confirm-name"))
	if provided == "" {
		return &cli.UsageError{Code: "cli.confirmation_required", Reason: "confirmation_required", Details: map[string]any{"command": cmd, "flag": "--confirm-name"}}
	}
	if provided != expected {
		return usageErr("confirm_name_mismatch", map[string]any{"command": cmd, "flag": "--confirm-name"})
	}
	return nil
}

func (inv *invocation) readInput(flagName, label string) (string, error) {
	path := strings.TrimSpace(inv.flags.String(flagName))
	if path == "" {
		return "", usageErr("missing_flag", map[string]any{"flag": "--" + flagName, "field": label})
	}
	if path == "-" {
		data, err := io.ReadAll(inv.stdin)
		if err != nil {
			return "", &cli.LocalError{Err: err}
		}
		return string(data), nil
	}
	data, err := readLocalFile(path)
	return string(data), err
}

func (inv *invocation) readInlineOrFile(textFlag, fileFlag, label string, required bool) (string, error) {
	hasText, hasFile := inv.flags.Changed(textFlag), inv.flags.Changed(fileFlag)
	if hasText && hasFile {
		return "", conflictFlagsErr(textFlag, fileFlag)
	}
	if hasFile {
		return inv.readInput(fileFlag, label)
	}
	if hasText {
		return inv.flags.String(textFlag), nil
	}
	if required {
		return "", usageErr("missing_flag", map[string]any{"flag": "--" + textFlag + "/--" + fileFlag, "field": label})
	}
	return "", nil
}

func (inv *invocation) optionalSecret(label string) (string, error) {
	if inv.secretSources().Count() == 0 {
		return "", nil
	}
	return inv.readSecret(label, label)
}

func (inv *invocation) keyValuePairs(flagName string) (map[string]string, error) {
	values := inv.flags.Strings(flagName)
	if len(values) == 0 {
		return nil, nil
	}
	out := make(map[string]string, len(values))
	for _, pair := range values {
		key, value, ok := strings.Cut(pair, "=")
		if key = strings.TrimSpace(key); !ok || key == "" {
			return nil, usageErr("invalid_value", map[string]any{"flag": "--" + flagName, "reason": "expected_key_value"})
		}
		out[key] = value
	}
	return out, nil
}

func (inv *invocation) currentRecord(path string) (map[string]any, error) {
	raw, _, err := inv.call(http.MethodGet, path, nil, nil)
	if err != nil {
		return nil, err
	}
	var record map[string]any
	if err := json.Unmarshal(raw, &record); err != nil {
		return nil, &cli.LocalError{Err: err}
	}
	return record, nil
}

func (inv *invocation) awaitPoll(path string, check func(json.RawMessage) (bool, string, error), timeoutFmt string) (json.RawMessage, error) {
	deadline := time.Now().Add(inv.timeout() * 20)
	for {
		raw, _, err := inv.call(http.MethodGet, path, nil, nil)
		if err != nil {
			return nil, err
		}
		done, state, err := check(raw)
		if err != nil {
			return nil, &cli.LocalError{Err: err}
		}
		if done {
			return raw, nil
		}
		if time.Now().After(deadline) {
			return raw, &cli.LocalError{Err: fmt.Errorf(timeoutFmt, state)}
		}
		time.Sleep(2 * time.Second)
	}
}

func stringSlice(record map[string]any, key, itemKey string) []string {
	values, _ := record[key].([]any)
	out := make([]string, 0, len(values))
	for _, value := range values {
		switch typed := value.(type) {
		case string:
			out = append(out, typed)
		case map[string]any:
			if id, ok := typed[itemKey].(string); ok {
				out = append(out, id)
			}
		}
	}
	return out
}

func splitList(raw string) []string {
	raw = strings.TrimSpace(raw)
	if raw == "" || strings.EqualFold(raw, "none") {
		return []string{}
	}
	parts := strings.Split(raw, ",")
	out := make([]string, 0, len(parts))
	for _, part := range parts {
		if trimmed := strings.TrimSpace(part); trimmed != "" {
			out = append(out, trimmed)
		}
	}
	return out
}

func readLocalFile(path string) ([]byte, error) {
	file, err := os.Open(path)
	if err != nil {
		return nil, &cli.LocalError{Err: err}
	}
	defer func() { _ = file.Close() }()
	data, err := io.ReadAll(io.LimitReader(file, 8<<20))
	if err != nil {
		return nil, &cli.LocalError{Err: err}
	}
	return data, nil
}

func readJSONFlag[T any](inv *invocation, flagName, label string, errReason ...string) (T, error) {
	var out T
	rawIn, err := inv.readInput(flagName, label)
	if err != nil {
		return out, err
	}
	if err := json.Unmarshal([]byte(rawIn), &out); err != nil {
		if len(errReason) > 0 && errReason[0] != "" {
			return out, usageErr("invalid_value", map[string]any{"flag": "--" + flagName, "reason": errReason[0]})
		}
		return out, usageErr("invalid_json", map[string]any{"flag": "--" + flagName})
	}
	return out, nil
}

func readJSONObjectFlag(inv *invocation, flagName, label string) (map[string]any, error) {
	body, err := readJSONFlag[map[string]any](inv, flagName, label)
	if err == nil && body == nil {
		body = map[string]any{}
	}
	return body, err
}
