package main

import (
	"encoding/json"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/podgents/podgents/cli/internal/cli"
	v1 "github.com/podgents/podgents/contracts/go/v1"
)

// Flag definition builders for concise declarative command specs.
func fStr(n, s string) cli.FlagDef         { return cli.FlagDef{Name: n, Kind: cli.FlagString, Summary: s} }
func fReq(n, s string) cli.FlagDef         { return cli.FlagDef{Name: n, Kind: cli.FlagString, Required: true, Summary: s} }
func fDef(n, d, s string) cli.FlagDef      { return cli.FlagDef{Name: n, Kind: cli.FlagString, Default: d, Summary: s} }
func fBool(n, s string) cli.FlagDef        { return cli.FlagDef{Name: n, Kind: cli.FlagBool, Summary: s} }
func fInt(n, s string) cli.FlagDef         { return cli.FlagDef{Name: n, Kind: cli.FlagInt, Summary: s} }
func fIntReq(n, s string) cli.FlagDef      { return cli.FlagDef{Name: n, Kind: cli.FlagInt, Required: true, Summary: s} }
func fIntDef(n, d, s string) cli.FlagDef   { return cli.FlagDef{Name: n, Kind: cli.FlagInt, Default: d, Summary: s} }
func fDur(n, s string) cli.FlagDef         { return cli.FlagDef{Name: n, Kind: cli.FlagDuration, Summary: s} }
func fDurDef(n, d, s string) cli.FlagDef   { return cli.FlagDef{Name: n, Kind: cli.FlagDuration, Default: d, Summary: s} }

// param fuses CLI flag metadata with its query/body wire binding into one declaration.
type param struct {
	flags      []cli.FlagDef
	repeatable []string
	query      *fieldSpec
	body       *fieldSpec
}

func pFlag(d cli.FlagDef) param { return param{flags: []cli.FlagDef{d}} }
func pRep(d cli.FlagDef) param  { return param{flags: []cli.FlagDef{d}, repeatable: []string{d.Name}} }
func qParam(d cli.FlagDef, f fieldSpec) param { return param{flags: []cli.FlagDef{d}, query: &f} }
func bParam(d cli.FlagDef, f fieldSpec) param { return param{flags: []cli.FlagDef{d}, body: &f} }

func qStr(f, k, s string) param     { return qParam(fStr(f, s), fieldSpec{flag: f, key: k, kind: fkStr}) }
func qStrRaw(f, k, s string) param  { return qParam(fStr(f, s), fieldSpec{flag: f, key: k, kind: fkStrRaw}) }
func qBool(f, k, s string) param    { return qParam(fBool(f, s), fieldSpec{flag: f, key: k, kind: fkBoolTrue}) }
func qIntPos(f, k, s string) param  { return qParam(fInt(f, s), fieldSpec{flag: f, key: k, kind: fkIntPos}) }
func qInt(f, k, s string, ch bool) param {
	return qParam(fInt(f, s), fieldSpec{flag: f, key: k, kind: fkInt, changed: ch})
}

func bStr(f, k, s string) param     { return bParam(fStr(f, s), fieldSpec{flag: f, key: k, kind: fkStr}) }
func bStrReq(f, k, s string) param  { return bParam(fReq(f, s), fieldSpec{flag: f, key: k, kind: fkStr, req: true}) }
func bStrDef(f, k, d, s string) param {
	return bParam(fDef(f, d, s), fieldSpec{flag: f, key: k, kind: fkStr, def: d})
}
func bStrCh(f, k, s string) param     { return bParam(fStr(f, s), fieldSpec{flag: f, key: k, kind: fkStr, changed: true}) }
func bStrRawCh(f, k, s string) param  { return bParam(fStr(f, s), fieldSpec{flag: f, key: k, kind: fkStrRaw, changed: true}) }
func bBool(f, k, s string) param      { return bParam(fBool(f, s), fieldSpec{flag: f, key: k, kind: fkBool}) }
func bBoolCh(f, k, s string) param    { return bParam(fBool(f, s), fieldSpec{flag: f, key: k, kind: fkBool, changed: true}) }
func bBoolTrue(f, k, s string) param  { return bParam(fBool(f, s), fieldSpec{flag: f, key: k, kind: fkBoolTrue}) }
func bBoolFalse(f, k, s string) param { return bParam(fBool(f, s), fieldSpec{flag: f, key: k, kind: fkBoolFalse}) }
func bBoolInv(f, k, s string) param   { return bParam(fBool(f, s), fieldSpec{flag: f, key: k, kind: fkBoolInvert}) }
func bIntCh(f, k, s string) param     { return bParam(fInt(f, s), fieldSpec{flag: f, key: k, kind: fkInt, changed: true}) }
func bIntPos(f, k, s string) param    { return bParam(fInt(f, s), fieldSpec{flag: f, key: k, kind: fkIntPos}) }
func bIntReq(f, k, s string) param    { return bParam(fIntReq(f, s), fieldSpec{flag: f, key: k, kind: fkInt, req: true}) }
func bCSV(f, k, s string, ch bool) param {
	return bParam(fStr(f, s), fieldSpec{flag: f, key: k, kind: fkCSV, changed: ch})
}
func bRFC3339(f, k, s string) param { return bParam(fStr(f, s), fieldSpec{flag: f, key: k, kind: fkRFC3339}) }
func bKV(f, k, s string) param {
	return param{flags: []cli.FlagDef{fStr(f, s)}, repeatable: []string{f}, body: &fieldSpec{flag: f, key: k, kind: fkKV}}
}
func bRepeat(f, k, s string, req, ch bool) param {
	d := fStr(f, s)
	d.Required = req
	return param{flags: []cli.FlagDef{d}, repeatable: []string{f}, body: &fieldSpec{flag: f, key: k, kind: fkRepeat, req: req, changed: ch}}
}
func bRepeatClear(f, cf, k, s, cs string) param {
	return param{flags: []cli.FlagDef{fStr(f, s), fBool(cf, cs)}, repeatable: []string{f}, body: &fieldSpec{flag: f, key: k, clearFlag: cf, kind: fkRepeat, changed: true}}
}
func bToggle(p, n, k, ps, ns string) param {
	return param{flags: []cli.FlagDef{fBool(p, ps), fBool(n, ns)}, body: &fieldSpec{flag: p, negFlag: n, key: k, kind: fkToggle}}
}
func bToggleReason(p, n, k, ps, ns, r string) param {
	return param{flags: []cli.FlagDef{fBool(p, ps), fBool(n, ns)}, body: &fieldSpec{flag: p, negFlag: n, key: k, kind: fkToggle, conflictReason: r}}
}
func bToggleReq(p, n, k, ps, ns string) param {
	return param{flags: []cli.FlagDef{fBool(p, ps), fBool(n, ns)}, body: &fieldSpec{flag: p, negFlag: n, key: k, kind: fkToggle, reqToggle: true}}
}
func bToggleVals(p, n, k, ps, ns string, tv, fv any, req bool, r string) param {
	return param{flags: []cli.FlagDef{fBool(p, ps), fBool(n, ns)}, body: &fieldSpec{flag: p, negFlag: n, key: k, kind: fkToggle, trueVal: tv, falseVal: fv, reqToggle: req, conflictReason: r}}
}
func bFileText(f, k, s, lbl string, req, ch bool) param {
	d := fStr(f, s)
	d.Required = req
	return bParam(d, fieldSpec{flag: f, key: k, kind: fkFileText, label: lbl, changed: ch})
}
func bInlineFile(f, ff, k, s, fs, lbl string, req, ch, trim bool) param {
	return param{flags: []cli.FlagDef{fStr(f, s), fStr(ff, fs)}, body: &fieldSpec{flag: f, fileFlag: ff, key: k, kind: fkInlineOrFile, label: lbl, req: req, changed: ch, trimText: trim}}
}
func bFileJSON(f, k, s, lbl string, req, ch bool) param {
	d := fStr(f, s)
	d.Required = req
	return bParam(d, fieldSpec{flag: f, key: k, kind: fkFileJSON, label: lbl, changed: ch})
}
func bFileStrMap(f, k, s, lbl string, ch bool) param {
	return bParam(fStr(f, s), fieldSpec{flag: f, key: k, kind: fkFileStrMap, label: lbl, changed: ch})
}

func applyParams(cmd *command, params []param) {
	for _, p := range params {
		cmd.Flags = append(cmd.Flags, p.flags...)
		cmd.Repeatable = append(cmd.Repeatable, p.repeatable...)
		if cmd.EP != nil {
			if p.query != nil {
				cmd.EP.query = append(cmd.EP.query, *p.query)
			}
			if p.body != nil {
				cmd.EP.body = append(cmd.EP.body, *p.body)
			}
		}
	}
}

func cmdGet(path, sum string, perm v1.PermissionPoint, epPath, argNames string, params ...param) command {
	args := strings.Fields(argNames)
	c := command{Path: strings.Fields(path), Args: len(args), Summary: sum, Perm: perm, Scope: "read", Output: "single",
		EP: &endpointSpec{method: http.MethodGet, path: epPath, argNames: args}}
	applyParams(&c, params)
	return c
}

func cmdList(path, sum string, perm v1.PermissionPoint, epPath string, env bool, cols, argNames string, params ...param) command {
	args := strings.Fields(argNames)
	c := command{Path: strings.Fields(path), Args: len(args), Summary: sum, Perm: perm, Scope: "read", Output: "list",
		EP: &endpointSpec{method: http.MethodGet, path: epPath, envelope: env, listCols: strings.Fields(cols), argNames: args}}
	applyParams(&c, params)
	return c
}

func cmdDel(path, sum string, perm v1.PermissionPoint, epPath, argNames string) command {
	args := strings.Fields(argNames)
	return command{Path: strings.Fields(path), Args: len(args), Summary: sum, Perm: perm, Scope: "destructive", Destructive: true, Output: "none",
		EP: &endpointSpec{method: http.MethodDelete, path: epPath, confirmYes: true, nilRecord: true, argNames: args}}
}

func cmdAct(path, sum string, perm v1.PermissionPoint, method, epPath, argNames string, params ...param) command {
	args := strings.Fields(argNames)
	c := command{Path: strings.Fields(path), Args: len(args), Summary: sum, Perm: perm, Scope: "write", Output: "single",
		EP: &endpointSpec{method: method, path: epPath, argNames: args}}
	applyParams(&c, params)
	return c
}

func cmdCustom(path, sum string, perm v1.PermissionPoint, scope, out string, args int, run func(*invocation) int, flags ...cli.FlagDef) command {
	return command{Path: strings.Fields(path), Args: args, Summary: sum, Perm: perm, Scope: scope, Output: out, Run: run, Flags: flags}
}

func (c command) noConfig() command                    { c.NoConfig = true; return c }
func (c command) repeatable(names string) command {
	c.Repeatable = append(c.Repeatable, strings.Fields(names)...)
	return c
}
func (c command) scope(s string) command               { c.Scope = s; return c }
func (c command) out(o string) command                 { c.Output = o; return c }
func (c command) destructive() command                 { c.Destructive = true; return c }
func (c command) confirmYes() command                  { c.Destructive = true; c.EP.confirmYes = true; return c }
func (c command) secret() command                      { c.SecretInput = true; return c }
func (c command) noWS() command                        { c.EP.noWS = true; return c }
func (c command) emptyBody() command                   { c.EP.emptyBody = true; return c }
func (c command) requireAny() command                  { c.EP.requireAny = true; return c }
func (c command) nilRecord() command                   { c.EP.nilRecord = true; return c }
func (c command) staticBody(m map[string]any) command  { c.EP.staticBody = m; return c }
func (c command) reqFlags(g ...string) command         { c.EP.reqFlags = append(c.EP.reqFlags, g...); return c }
func (c command) extraBody(fs ...fieldSpec) command    { c.EP.body = append(c.EP.body, fs...); return c }
func (c command) extraQuery(fs ...fieldSpec) command   { c.EP.query = append(c.EP.query, fs...); return c }
func (c command) singleShot(fb bool) command           { c.EP.listSingleShot = true; c.EP.listArrayFallback = fb; return c }
func (c command) before(fn func(*invocation) error) command { c.EP.before = fn; return c }
func (c command) buildBody(fn func(*invocation, string) (any, error)) command           { c.EP.buildBody = fn; return c }
func (c command) initBody(fn func(*invocation, string) (map[string]any, error)) command { c.EP.initBody = fn; return c }
func (c command) postBody(fn func(*invocation, string, map[string]any) error) command   { c.EP.postBody = fn; return c }
func (c command) buildQuery(fn func(*invocation) (url.Values, error)) command           { c.EP.buildQuery = fn; return c }
func (c command) timeout(fn func(*invocation) time.Duration) command          { c.EP.timeout = fn; return c }
func (c command) fileBody(flag, label string, raw bool, reason string) command {
	c.EP.fileBody, c.EP.fileLabel, c.EP.fileRaw, c.EP.fileErrReason = flag, label, raw, reason
	return c
}
func (c command) after(fn func(*invocation, string, json.RawMessage) (json.RawMessage, error)) command {
	c.EP.after = fn
	return c
}
func (c command) localFilter(fn func(*invocation) func(json.RawMessage) bool) command {
	c.EP.localFilter = fn
	return c
}
