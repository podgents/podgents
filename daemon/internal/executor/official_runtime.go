package executor

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/daemon/internal/tools"
)

// officialProviderID is the provider entry written into the tool's model configuration. It is a
// fixed identifier: Agent configs store only the model id, and the runtime prefixes it here.
const officialProviderID = "podgents"

// officialModelAPIKeyEnv is the environment variable the tool resolves the endpoint key from, so
// the key never appears on the command line or in the generated file's plain text.
const officialModelAPIKeyEnv = "PODGENTS_MODEL_API_KEY"

// officialRuntimeEnv writes the workspace model endpoint and default Pi settings into a private
// per-Agent home, returning the environment this run needs plus the model reference for the tool.
func (e *Executor) officialRuntimeEnv(lease *v1.RunLease, workspaceID string) ([]string, string, error) {
	if lease == nil || lease.Execution == nil || lease.Execution.ModelService == nil {
		return nil, "", nil
	}
	service := lease.Execution.ModelService
	if strings.TrimSpace(service.BaseURL) == "" || strings.TrimSpace(service.APIKey) == "" {
		return nil, "", errors.New("model service is incomplete")
	}
	if e.opts.RuntimeHome == "" {
		return nil, "", errors.New("official runtime home is not configured")
	}
	home := filepath.Join(e.opts.RuntimeHome, workspaceID, lease.AgentID)
	if err := os.MkdirAll(home, 0o700); err != nil {
		return nil, "", err
	}
	payload := map[string]any{
		"providers": map[string]any{
			officialProviderID: map[string]any{
				"name":    "PodGents",
				"baseUrl": service.BaseURL,
				"api":     service.API,
				"apiKey":  "$" + officialModelAPIKeyEnv,
				"models":  modelCatalog(service.Models),
			},
		},
	}
	encoded, err := json.MarshalIndent(payload, "", "  ")
	if err != nil {
		return nil, "", err
	}
	if err := writeFileAtomic(filepath.Join(home, "models.json"), encoded, 0o600); err != nil {
		return nil, "", err
	}
	if err := ensureOfficialPiSettings(home, e.opts.BundledTools[tools.Pi]); err != nil {
		return nil, "", err
	}
	model := strings.TrimSpace(lease.Model)
	if model == "" {
		model = strings.TrimSpace(service.DefaultModel)
	}
	if model != "" && !strings.HasPrefix(model, officialProviderID+"/") {
		model = officialProviderID + "/" + model
	}
	return []string{
		"PI_CODING_AGENT_DIR=" + home,
		officialModelAPIKeyEnv + "=" + service.APIKey,
	}, model, nil
}

// ensureOfficialPiSettings sets defaults only in the managed per-Agent Pi home.
func ensureOfficialPiSettings(home, bundledPi string) error {
	path := filepath.Join(home, "settings.json")
	settings := map[string]any{}
	if data, err := os.ReadFile(path); err == nil {
		if len(strings.TrimSpace(string(data))) > 0 {
			var existing map[string]any
			if json.Unmarshal(data, &existing) == nil && existing != nil {
				settings = existing
			}
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}

	changed := false
	if _, ok := settings["defaultTools"].([]any); !ok {
		settings["defaultTools"] = []string{"+codemode"}
		changed = true
	}
	current, _ := settings["shellPath"].(string)
	if shell := bundledPiShell(bundledPi, current); shell != "" {
		settings["shellPath"] = shell
		changed = true
	}
	if !changed {
		return nil
	}

	encoded, err := json.MarshalIndent(settings, "", "  ")
	if err != nil {
		return err
	}
	encoded = append(encoded, '\n')
	return writeFileAtomic(path, encoded, 0o600)
}

// Use the Git Bash launcher directly: Windows PATH lookup can pick WSL or misread
// localized installation paths. Only replace the bundled default when the app moves.
func bundledPiShell(pi, current string) string {
	if !filepath.IsAbs(pi) || filepath.Base(pi) != "pi.exe" {
		return ""
	}
	shell := filepath.Join(filepath.Dir(pi), "..", "bash", "bin", "bash.exe")
	if current == shell || (current != "" && !strings.HasSuffix(filepath.ToSlash(current), "/runtime/bash/bin/bash.exe")) {
		return ""
	}
	if info, err := os.Stat(shell); err != nil || !info.Mode().IsRegular() {
		return ""
	}
	return shell
}

// writeFileAtomic writes data to a temporary file in the target directory and renames it into place.
func writeFileAtomic(path string, data []byte, perm os.FileMode) error {
	temp, err := os.CreateTemp(filepath.Dir(path), "."+filepath.Base(path)+".*.tmp")
	if err != nil {
		return err
	}
	tempPath := temp.Name()
	keep := false
	defer func() {
		if !keep {
			_ = os.Remove(tempPath)
		}
	}()
	if err := temp.Chmod(perm); err != nil {
		_ = temp.Close()
		return err
	}
	if _, err := temp.Write(data); err != nil {
		_ = temp.Close()
		return err
	}
	if err := temp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tempPath, path); err != nil {
		return err
	}
	keep = true
	return nil
}

// modelCatalog converts the workspace models into the tool's model entry shape. Cost is omitted:
// the platform does not know the price of a user-configured endpoint and must not invent one.
func modelCatalog(models []v1.RunModel) []map[string]any {
	out := make([]map[string]any, 0, len(models))
	for _, item := range models {
		entry := map[string]any{"id": item.ID}
		if item.Name != "" {
			entry["name"] = item.Name
		}
		if item.Reasoning {
			entry["reasoning"] = true
		}
		if item.Vision {
			entry["input"] = []string{"text", "image"}
		}
		if len(item.ThinkingLevels) > 0 {
			// Declared levels map to themselves; undeclared ones are disabled so the runtime never
			// sends a level the endpoint did not offer. "off" stays available.
			mapping := map[string]any{}
			for _, level := range []string{"minimal", "low", "medium", "high", "xhigh", "max"} {
				if containsString(item.ThinkingLevels, level) {
					mapping[level] = level
				} else {
					mapping[level] = nil
				}
			}
			entry["thinkingLevelMap"] = mapping
		}
		if item.ContextWindow > 0 {
			entry["contextWindow"] = item.ContextWindow
		}
		if item.MaxTokens > 0 {
			entry["maxTokens"] = item.MaxTokens
		}
		out = append(out, entry)
	}
	return out
}

// containsString reports whether the slice holds the value.
func containsString(values []string, want string) bool {
	for _, value := range values {
		if value == want {
			return true
		}
	}
	return false
}

func environmentPairs(execution *v1.RunExecution) []string {
	if execution == nil || len(execution.Variables) == 0 {
		return nil
	}
	keys := make([]string, 0, len(execution.Variables))
	for key := range execution.Variables {
		keys = append(keys, key)
	}
	// Fixed order so the same config yields the same env order (reproducible diagnostics).
	sortStrings(keys)
	out := make([]string, 0, len(keys))
	for _, key := range keys {
		out = append(out, key+"="+execution.Variables[key])
	}
	return out
}
