package main

import (
	"encoding/json"
	"net/url"
	"strconv"
	"strings"
	"time"
)

type fieldKind uint8

const (
	fkStr fieldKind = iota
	fkStrRaw
	fkBool
	fkBoolTrue
	fkBoolFalse
	fkBoolInvert
	fkToggle
	fkInt
	fkIntPos
	fkCSV
	fkRepeat
	fkKV
	fkFileText
	fkInlineOrFile
	fkFileJSON
	fkFileStrMap
	fkSecret
	fkSecretOpt
	fkRFC3339
	fkArg
)

// fieldSpec declaratively maps CLI flag(s) onto a query parameter or JSON body key.
type fieldSpec struct {
	flag, key, negFlag, clearFlag, fileFlag, label, def, conflictReason string
	kind                                                                fieldKind
	req, changed, reqToggle, trimText                                   bool
	trueVal, falseVal                                                   any
	argIndex                                                            int
}

// endpointSpec declaratively defines a REST CRUD, list, or action CLI command.
type endpointSpec struct {
	method, path, fileBody, fileLabel, fileErrReason string
	noWS, confirmYes, emptyBody, fileRaw             bool
	requireAny, nilRecord, envelope                  bool
	listSingleShot, listArrayFallback                bool
	argNames, reqFlags, listCols                     []string
	query, body                                      []fieldSpec
	staticBody                                       map[string]any
	localFilter                                      func(*invocation) func(json.RawMessage) bool
	timeout                                          func(*invocation) time.Duration
	before                                           func(*invocation) error
	buildQuery                                       func(*invocation) (url.Values, error)
	buildBody                                        func(*invocation, string) (any, error)
	initBody                                         func(*invocation, string) (map[string]any, error)
	postBody                                         func(*invocation, string, map[string]any) error
	after                                            func(*invocation, string, json.RawMessage) (json.RawMessage, error)
}

func fieldKey(f fieldSpec) string {
	if f.key != "" {
		return f.key
	}
	return strings.ReplaceAll(f.flag, "-", "_")
}

// expandPath resolves {ws}, {0}..{N}, and {flag:name} placeholders in an endpoint path template.
func expandPath(inv *invocation, ws, tmpl string, argNames []string) (string, error) {
	if !strings.ContainsRune(tmpl, '{') {
		return tmpl, nil
	}
	var b strings.Builder
	b.Grow(len(tmpl) + 48)
	for i := 0; i < len(tmpl); {
		open := strings.IndexByte(tmpl[i:], '{')
		if open < 0 {
			b.WriteString(tmpl[i:])
			break
		}
		b.WriteString(tmpl[i : i+open])
		end := strings.IndexByte(tmpl[i+open:], '}')
		if end < 0 {
			b.WriteString(tmpl[i+open:])
			break
		}
		token := tmpl[i+open+1 : i+open+end]
		i += open + end + 1
		switch {
		case token == "ws":
			b.WriteString(url.PathEscape(ws))
		case strings.HasPrefix(token, "flag:"):
			flagName := token[5:]
			val, err := inv.requireFlag(flagName, "--"+flagName)
			if err != nil {
				return "", err
			}
			b.WriteString(url.PathEscape(val))
		default:
			idx, err := strconv.Atoi(token)
			if err != nil {
				b.WriteString("{" + token + "}")
				continue
			}
			name := "id"
			if idx < len(argNames) {
				name = argNames[idx]
			}
			val, err := inv.arg(idx, name)
			if err != nil {
				return "", err
			}
			b.WriteString(url.PathEscape(val))
		}
	}
	return b.String(), nil
}

// compileEndpoint converts an endpointSpec into a command handler function.
func compileEndpoint(cmdPath string, spec *endpointSpec) func(*invocation) int {
	return func(inv *invocation) int {
		var ws string
		var err error
		if spec.noWS {
			err = inv.requireEndpoint()
		} else {
			ws, err = inv.ws()
		}
		if err != nil {
			return inv.out.Error(err)
		}
		resolvedPath, err := expandPath(inv, ws, spec.path, spec.argNames)
		if err != nil {
			return inv.out.Error(err)
		}
		if spec.confirmYes {
			if err := inv.requireYes(cmdPath); err != nil {
				return inv.out.Error(err)
			}
		}
		if !(spec.fileBody != "" && inv.flags.Changed(spec.fileBody)) {
			for _, group := range spec.reqFlags {
				if err := checkRequiredFlagGroup(inv, group); err != nil {
					return inv.out.Error(err)
				}
			}
		}
		if spec.before != nil {
			if err := spec.before(inv); err != nil {
				return inv.out.Error(err)
			}
		}
		var query url.Values
		if spec.buildQuery != nil {
			query, err = spec.buildQuery(inv)
		} else if len(spec.query) > 0 {
			query, err = buildQueryFromSpecs(inv, spec.query)
		}
		if err != nil {
			return inv.out.Error(err)
		}
		if len(spec.listCols) > 0 {
			if spec.listSingleShot {
				return runSingleShotList(inv, resolvedPath, query, spec)
			}
			ls := listSpec{path: resolvedPath, envelope: spec.envelope, columns: spec.listCols}
			if spec.localFilter != nil {
				ls.localFilter = spec.localFilter(inv)
			}
			return inv.runList(ls, query)
		}
		var body any
		switch {
		case spec.buildBody != nil:
			body, err = spec.buildBody(inv, ws)
		case spec.fileBody != "" && (inv.flags.Changed(spec.fileBody) || len(spec.body) == 0):
			body, err = readFileBody(inv, spec)
		case spec.initBody != nil || spec.postBody != nil || len(spec.body) > 0 || len(spec.staticBody) > 0 || spec.emptyBody:
			var m map[string]any
			if spec.initBody != nil {
				m, err = spec.initBody(inv, ws)
			} else {
				m = make(map[string]any, len(spec.staticBody)+len(spec.body))
			}
			if err == nil {
				for k, v := range spec.staticBody {
					m[k] = v
				}
				err = inv.applyBodySpecs(m, spec.body...)
			}
			if err == nil && spec.postBody != nil {
				err = spec.postBody(inv, ws, m)
			}
			if err == nil && spec.requireAny && len(m) == 0 {
				err = usageErr("nothing_to_update", nil)
			}
			body = m
		}
		if err != nil {
			return inv.out.Error(err)
		}
		var raw json.RawMessage
		if spec.timeout != nil {
			raw, err = inv.callTimeout(spec.timeout(inv), spec.method, resolvedPath, query, body)
		} else {
			raw, _, err = inv.call(spec.method, resolvedPath, query, body)
		}
		if err != nil {
			return inv.out.Error(err)
		}
		if spec.after != nil {
			if raw, err = spec.after(inv, ws, raw); err != nil {
				return inv.out.Error(err)
			}
		}
		if spec.nilRecord {
			return inv.outputRecord(nil)
		}
		return inv.outputRecord(raw)
	}
}

func checkRequiredFlagGroup(inv *invocation, group string) error {
	parts := strings.Split(group, "/")
	for _, flag := range parts {
		if strings.TrimSpace(inv.flags.String(flag)) == "" {
			hint := make([]string, len(parts))
			for i, p := range parts {
				hint[i] = "--" + p
			}
			return missingFlagErr(strings.Join(hint, "/"))
		}
	}
	return nil
}
