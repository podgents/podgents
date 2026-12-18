package monitoring

import (
	"fmt"
	"strconv"
	"strings"
)

// SecretMask is the redaction placeholder returned by API reads for secret fields.
const SecretMask = "••••••••"

var sensitiveTOMLKeys = map[string]bool{
	"password":            true,
	"bearer_token_string": true,
	"token":               true,
	"secret":              true,
	"api_key":             true,
}

// SecretFieldKeys returns the set of secret-typed field keys declared by a plugin.
func SecretFieldKeys(plugin string) map[string]bool {
	out := map[string]bool{}
	schema, ok := PluginByID(plugin)
	if !ok {
		return out
	}
	for _, f := range schema.Fields {
		if f.Type == "secret" {
			out[f.Key] = true
		}
	}
	return out
}

// FormContainsSecrets reports whether any secret-typed field in formValues holds a non-empty value.
func FormContainsSecrets(plugin string, values map[string]any) bool {
	keys := SecretFieldKeys(plugin)
	for k := range keys {
		if raw, ok := values[k]; ok && raw != nil {
			if s := strings.TrimSpace(fmt.Sprint(raw)); s != "" {
				return true
			}
		}
	}
	return false
}

// MaskFormValues returns a copy of formValues with non-empty secret fields replaced by SecretMask.
func MaskFormValues(plugin string, values map[string]any) map[string]any {
	out := make(map[string]any, len(values))
	keys := SecretFieldKeys(plugin)
	for k, v := range values {
		if keys[k] && v != nil && strings.TrimSpace(fmt.Sprint(v)) != "" {
			out[k] = SecretMask
		} else {
			out[k] = v
		}
	}
	return out
}

func isSensitiveTOMLAssignment(secretKeys map[string]bool, key, val string) bool {
	if sensitiveTOMLKeys[strings.ToLower(key)] || secretKeys[key] {
		return true
	}
	return strings.EqualFold(key, "address") && (strings.Contains(val, "password=") || strings.Contains(val, "@"))
}

// TOMLContainsSecrets reports whether a raw Categraf TOML snippet contains secret keys or credential-bearing DSNs.
func TOMLContainsSecrets(plugin, raw string) bool {
	secretKeys := SecretFieldKeys(plugin)
	for _, line := range strings.Split(raw, "\n") {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") {
			continue
		}
		key, val, ok := strings.Cut(trimmed, "=")
		if !ok {
			continue
		}
		k := strings.TrimSpace(strings.Trim(key, `"'`))
		v := strings.TrimSpace(strings.Trim(val, `"'`))
		if v == "" {
			continue
		}
		if isSensitiveTOMLAssignment(secretKeys, k, v) {
			return true
		}
	}
	return false
}

func unquoteTOMLValue(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if uq, err := strconv.Unquote(trimmed); err == nil {
		return uq
	}
	return strings.TrimSpace(strings.Trim(trimmed, `"'`))
}

func lineContainsSecretMask(line string) bool {
	if strings.Contains(line, SecretMask) {
		return true
	}
	_, val, ok := strings.Cut(line, "=")
	return ok && strings.Contains(unquoteTOMLValue(val), SecretMask)
}

// RedactTOML replaces sensitive TOML values with SecretMask so API reads never echo credentials.
func RedactTOML(plugin, raw string) string {
	secretKeys := SecretFieldKeys(plugin)
	lines := strings.Split(raw, "\n")
	for i, line := range lines {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") {
			continue
		}
		key, val, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		k := strings.TrimSpace(strings.Trim(key, `"'`))
		v := unquoteTOMLValue(val)
		if v == "" {
			continue
		}
		if isSensitiveTOMLAssignment(secretKeys, k, v) {
			lines[i] = strings.TrimRight(key, " \t") + " = " + strconv.QuoteToGraphic(SecretMask)
		}
	}
	return strings.Join(lines, "\n")
}

// RestoreMaskedTOMLSecrets substitutes masked secret lines in incoming raw TOML with their
// corresponding plaintext assignments from existingPlain.
func RestoreMaskedTOMLSecrets(plugin, incoming, existingPlain string) (string, error) {
	lines := strings.Split(incoming, "\n")
	hasMask := false
	for _, line := range lines {
		if lineContainsSecretMask(line) {
			hasMask = true
			break
		}
	}
	if !hasMask {
		return incoming, nil
	}
	secretKeys := SecretFieldKeys(plugin)
	origByKey := map[string][]string{}
	for _, line := range strings.Split(existingPlain, "\n") {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") {
			continue
		}
		key, val, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		k := strings.TrimSpace(strings.Trim(key, `"'`))
		v := unquoteTOMLValue(val)
		if v == "" {
			continue
		}
		if isSensitiveTOMLAssignment(secretKeys, k, v) {
			lk := strings.ToLower(k)
			origByKey[lk] = append(origByKey[lk], strings.TrimSpace(val))
		}
	}

	for i, line := range lines {
		if !lineContainsSecretMask(line) {
			continue
		}
		key, val, ok := strings.Cut(line, "=")
		if !ok {
			return "", fmt.Errorf("unresolved masked secret placeholder")
		}
		k := strings.TrimSpace(strings.Trim(key, `"'`))
		v := unquoteTOMLValue(val)
		lk := strings.ToLower(k)
		if v != SecretMask || len(origByKey[lk]) == 0 {
			return "", fmt.Errorf("unresolved masked secret placeholder for key %q", k)
		}
		origVal := origByKey[lk][0]
		origByKey[lk] = origByKey[lk][1:]
		lines[i] = strings.TrimRight(key, " \t") + " = " + origVal
	}
	return strings.Join(lines, "\n"), nil
}

// ContainsUnresolvedSecretMask reports whether a config input still contains the redaction placeholder.
func ContainsUnresolvedSecretMask(plugin, mode string, formValues map[string]any, effectiveTOML string) bool {
	if mode == "form" {
		for k := range SecretFieldKeys(plugin) {
			if raw, ok := formValues[k]; ok && raw != nil && strings.Contains(fmt.Sprint(raw), SecretMask) {
				return true
			}
		}
	}
	for _, line := range strings.Split(effectiveTOML, "\n") {
		if lineContainsSecretMask(line) {
			return true
		}
	}
	return false
}
