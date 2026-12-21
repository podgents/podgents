package main

import (
	"encoding/json"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/podgents/podgents/cli/internal/cli"
)

func usageErr(reason string, details map[string]any) *cli.UsageError {
	return &cli.UsageError{Code: "cli.usage", Reason: reason, Details: details}
}
func missingFlagErr(flag string) *cli.UsageError {
	return usageErr("missing_flag", map[string]any{"flag": flag})
}
func conflictFlagsErr(a, b string) *cli.UsageError {
	return usageErr("conflicting_flags", map[string]any{"flag": "--" + a, "conflicts_with": "--" + b})
}

func copyMapKeys(dst, src map[string]any, keys ...string) {
	for _, k := range keys {
		if v, ok := src[k]; ok {
			dst[k] = v
		}
	}
}

func applySecretClearFlags(inv *invocation, body map[string]any) {
	if inv.flags.Changed("secrets-file") {
		body["secret_operation"] = "set"
	}
	if inv.flags.Changed("clear-secrets") {
		if keys := splitList(inv.flags.String("clear-secrets")); len(keys) > 0 {
			body["clear_secrets"] = keys
		}
	}
}

func readFileBody(inv *invocation, spec *endpointSpec) (any, error) {
	label := nonEmpty(spec.fileLabel, "JSON payload")
	if !spec.fileRaw && spec.fileErrReason == "" {
		return readJSONObjectFlag(inv, spec.fileBody, label)
	}
	rawIn, err := inv.readInput(spec.fileBody, label)
	if err != nil {
		return nil, err
	}
	if spec.fileRaw {
		var raw json.RawMessage
		if err := json.Unmarshal([]byte(rawIn), &raw); err != nil {
			return nil, usageErr(nonEmpty(spec.fileErrReason, "invalid_json"), map[string]any{"flag": "--" + spec.fileBody})
		}
		return raw, nil
	}
	var body map[string]any
	if err := json.Unmarshal([]byte(rawIn), &body); err != nil {
		return nil, usageErr("invalid_value", map[string]any{"flag": "--" + spec.fileBody, "reason": spec.fileErrReason})
	}
	return body, nil
}

func buildQueryFromSpecs(inv *invocation, specs []fieldSpec) (url.Values, error) {
	q := url.Values{}
	for _, f := range specs {
		k := fieldKey(f)
		switch f.kind {
		case fkStr:
			if v := strings.TrimSpace(inv.flags.String(f.flag)); v != "" {
				q.Set(k, v)
			}
		case fkStrRaw:
			if v := inv.flags.String(f.flag); v != "" {
				q.Set(k, v)
			}
		case fkBoolTrue:
			if inv.flags.Bool(f.flag) {
				q.Set(k, nonEmpty(f.def, "true"))
			}
		case fkBoolFalse:
			if inv.flags.Bool(f.flag) {
				q.Set(k, "false")
			}
		case fkIntPos:
			if v := inv.flags.Int(f.flag); v > 0 {
				q.Set(k, strconv.Itoa(v))
			}
		case fkInt:
			if !f.changed || inv.flags.Changed(f.flag) {
				q.Set(k, strconv.Itoa(inv.flags.Int(f.flag)))
			}
		}
	}
	return q, nil
}

func (inv *invocation) applyBodySpecs(body map[string]any, specs ...fieldSpec) error {
	for _, f := range specs {
		if err := applyBodyField(inv, body, f); err != nil {
			return err
		}
	}
	return nil
}

func applyBodyField(inv *invocation, body map[string]any, f fieldSpec) error {
	k := fieldKey(f)
	if f.changed && f.kind != fkInlineOrFile && f.kind != fkRepeat && f.kind != fkToggle && !inv.flags.Changed(f.flag) {
		return nil
	}
	switch f.kind {
	case fkStr:
		v := nonEmpty(strings.TrimSpace(inv.flags.String(f.flag)), f.def)
		if f.req && v == "" {
			return missingFlagErr("--" + f.flag)
		}
		if v != "" || f.changed || f.def != "" {
			body[k] = v
		}
	case fkStrRaw:
		body[k] = inv.flags.String(f.flag)
	case fkBool:
		body[k] = inv.flags.Bool(f.flag)
	case fkBoolTrue:
		if inv.flags.Bool(f.flag) {
			body[k] = true
		}
	case fkBoolFalse:
		if inv.flags.Bool(f.flag) {
			body[k] = false
		}
	case fkBoolInvert:
		body[k] = !inv.flags.Bool(f.flag)
	case fkToggle:
		pos, neg := inv.flags.Bool(f.flag), inv.flags.Bool(f.negFlag)
		if (f.reqToggle && pos == neg) || (pos && neg) {
			if f.conflictReason == "conflicting_flags" {
				return conflictFlagsErr(f.flag, f.negFlag)
			}
			return usageErr(nonEmpty(f.conflictReason, "flag_conflict"), map[string]any{"flags": []string{"--" + f.flag, "--" + f.negFlag}})
		}
		if pos {
			body[k] = pickDefault(f.trueVal, true)
		} else if neg {
			body[k] = pickDefault(f.falseVal, false)
		}
	case fkInt:
		if f.req && !inv.flags.Changed(f.flag) {
			return missingFlagErr("--" + f.flag)
		}
		body[k] = inv.flags.Int(f.flag)
	case fkIntPos:
		if v := inv.flags.Int(f.flag); v > 0 {
			body[k] = v
		}
	case fkCSV:
		body[k] = splitList(inv.flags.String(f.flag))
	case fkRepeat:
		if f.clearFlag != "" && inv.flags.Changed(f.flag) && inv.flags.Bool(f.clearFlag) {
			return conflictFlagsErr(f.flag, f.clearFlag)
		}
		if f.clearFlag != "" && inv.flags.Bool(f.clearFlag) {
			body[k] = []string{}
			return nil
		}
		vals := inv.flags.Strings(f.flag)
		if f.req && len(vals) == 0 {
			return missingFlagErr("--" + f.flag)
		}
		if len(vals) > 0 || (!f.changed && f.clearFlag == "") {
			body[k] = vals
		}
	case fkKV:
		if pairs, err := inv.keyValuePairs(f.flag); err != nil {
			return err
		} else if len(pairs) > 0 {
			body[k] = pairs
		}
	case fkFileText:
		txt, err := inv.readInput(f.flag, nonEmpty(f.label, k))
		if err != nil {
			return err
		}
		body[k] = txt
	case fkInlineOrFile:
		if f.changed && !inv.flags.Changed(f.flag) && !inv.flags.Changed(f.fileFlag) {
			return nil
		}
		txt, err := inv.readInlineOrFile(f.flag, f.fileFlag, nonEmpty(f.label, k), f.req)
		if err != nil {
			return err
		}
		if f.trimText {
			txt = strings.TrimSpace(txt)
		}
		if txt != "" || f.req || f.changed {
			body[k] = txt
		}
	case fkFileJSON:
		obj, err := readJSONObjectFlag(inv, f.flag, f.label)
		if err != nil {
			return err
		}
		body[k] = obj
	case fkFileStrMap:
		m, err := readJSONFlag[map[string]string](inv, f.flag, f.label)
		if err != nil {
			return err
		}
		body[k] = m
	case fkSecret, fkSecretOpt:
		lbl := nonEmpty(f.label, k)
		var val string
		var err error
		if f.kind == fkSecret {
			val, err = inv.readSecret(lbl, lbl)
		} else {
			val, err = inv.optionalSecret(lbl)
		}
		if err != nil {
			return err
		}
		if f.kind == fkSecret || val != "" {
			body[k] = val
		}
	case fkRFC3339:
		if raw := strings.TrimSpace(inv.flags.String(f.flag)); raw != "" {
			parsed, err := time.Parse(time.RFC3339, raw)
			if err != nil {
				return usageErr("invalid_value", map[string]any{"flag": "--" + f.flag, "reason": "invalid_rfc3339"})
			}
			body[k] = parsed.UTC().Format(time.RFC3339)
		}
	case fkArg:
		val, err := inv.arg(f.argIndex, f.label)
		if err != nil {
			return err
		}
		body[k] = val
	}
	return nil
}

func pickDefault(v, def any) any {
	if v != nil {
		return v
	}
	return def
}
func nonEmpty(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

func (inv *invocation) fieldValues(workspaceID, resourceKind string) (map[string]json.RawMessage, error) {
	pairs, err := inv.keyValuePairs("field")
	if err != nil || len(pairs) == 0 {
		return nil, err
	}
	definitions, loaded := map[string]string{}, false
	out := make(map[string]json.RawMessage, len(pairs))
	for key, value := range pairs {
		fieldID := key
		if !isUUID(key) {
			if !loaded {
				raw, _, err := inv.call(http.MethodGet, "/api/v1/workspaces/"+url.PathEscape(workspaceID)+"/fields", nil, nil)
				if err != nil {
					return nil, err
				}
				var items []struct {
					ID           string `json:"id"`
					ResourceKind string `json:"resource_kind"`
					Key          string `json:"key"`
				}
				if err := json.Unmarshal(raw, &items); err != nil {
					return nil, &cli.LocalError{Err: err}
				}
				for _, item := range items {
					if item.ResourceKind == resourceKind {
						definitions[item.Key] = item.ID
					}
				}
				loaded = true
			}
			var ok bool
			if fieldID, ok = definitions[key]; !ok {
				return nil, usageErr("unknown_field", map[string]any{"field": key, "resource_kind": resourceKind})
			}
		}
		if json.Valid([]byte(value)) {
			out[fieldID] = json.RawMessage(value)
		} else {
			encoded, _ := json.Marshal(value)
			out[fieldID] = json.RawMessage(encoded)
		}
	}
	return out, nil
}

func isUUID(v string) bool {
	if len(v) != 36 {
		return false
	}
	for i, c := range v {
		if i == 8 || i == 13 || i == 18 || i == 23 {
			if c != '-' {
				return false
			}
		} else if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f') || (c >= 'A' && c <= 'F')) {
			return false
		}
	}
	return true
}
