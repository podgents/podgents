package cli

import (
	"fmt"
	"strconv"
	"strings"
	"time"
)

// FlagKind is the flag type. Command definitions declare it explicitly, and the
// parser uses it to decide whether to consume the next argument, rather than
// treating every `-`-prefixed argument as a value flag and swallowing the next
// positional.
type FlagKind int

const (
	FlagString FlagKind = iota
	FlagBool
	FlagInt
	FlagDuration
)

// FlagDef describes a command flag. Required only affects help output and docs,
// not parsing: the command still validates required flags before any network
// request (error code cli.usage).
type FlagDef struct {
	Name     string
	Kind     FlagKind
	Default  string
	Summary  string
	Required bool
	// Secret marks a flag that carries a secret (path/source only, never
	// plaintext). Used for help and validation.
	Secret bool
}

// FlagSet holds the result of one parse. Values are read by name; unset
// booleans are false and strings take their default.
type FlagSet struct {
	defs        map[string]FlagDef
	order       []string
	values      map[string]string
	multi       map[string][]string
	bools       map[string]bool
	changed     map[string]bool
	repeatable  map[string]bool
	positionals []string
	help        bool
}

// HelpRequested reports whether the user asked for help (`-h`/`--help`).
func (f *FlagSet) HelpRequested() bool { return f.help }

// Positionals returns the non-flag arguments (everything after the command path).
func (f *FlagSet) Positionals() []string { return f.positionals }

// Args returns the positionals after the first n.
func (f *FlagSet) Args(n int) []string {
	if len(f.positionals) <= n {
		return nil
	}
	return f.positionals[n:]
}

// NewFlagSet builds a parser from the command's flag definitions.
func NewFlagSet(defs ...FlagDef) *FlagSet {
	set := &FlagSet{
		defs: map[string]FlagDef{}, values: map[string]string{}, multi: map[string][]string{},
		bools:      map[string]bool{},
		changed:    map[string]bool{},
		repeatable: map[string]bool{},
	}
	for _, def := range defs {
		set.defs[def.Name] = def
		set.order = append(set.order, def.Name)
	}
	return set
}

// Defs returns the flag definitions in declaration order for help output.
func (f *FlagSet) Defs() []FlagDef {
	out := make([]FlagDef, 0, len(f.order))
	for _, name := range f.order {
		out = append(out, f.defs[name])
	}
	return out
}

// String reads a string flag.
func (f *FlagSet) String(name string) string { return f.values[name] }

// Strings returns all values of a repeatable flag in command-line order.
// Single-value flags also use this, so commands can handle `--x a --x b`
// uniformly.
func (f *FlagSet) Strings(name string) []string {
	if values, ok := f.multi[name]; ok && len(values) > 0 {
		return values
	}
	if value, ok := f.values[name]; ok && value != "" {
		return []string{value}
	}
	return nil
}

// Repeatable marks a string flag as repeatable and keeps all its values.
func (f *FlagSet) Repeatable(name string) {
	f.repeatable[name] = true
}

// Bool reads a boolean flag.
func (f *FlagSet) Bool(name string) bool { return f.bools[name] }

// Int reads an integer flag (validated during Parse).
func (f *FlagSet) Int(name string) int {
	value, _ := strconv.Atoi(f.values[name])
	return value
}

// Duration reads a duration flag (validated during Parse).
func (f *FlagSet) Duration(name string) time.Duration {
	value, _ := time.ParseDuration(f.values[name])
	return value
}

// SetInt overrides an integer flag; used when a command converts page sizes
// internally (e.g. the --latest window).
func (f *FlagSet) SetInt(name string, value int) {
	f.values[name] = strconv.Itoa(value)
	f.changed[name] = true
}

// Changed reports whether the flag appeared on the command line, distinguishing
// "not provided" from "explicitly empty".
func (f *FlagSet) Changed(name string) bool { return f.changed[name] }

// Parse parses the arguments. Boolean flags may appear anywhere and never
// consume the next argument; a value flag takes the next argument only when it
// is not a known flag, otherwise it reports a missing value.
func (f *FlagSet) Parse(args []string) error {
	for index := 0; index < len(args); index++ {
		arg := args[index]
		switch {
		case arg == "--":
			f.positionals = append(f.positionals, args[index+1:]...)
			return nil
		case arg == "-h" || arg == "--help":
			f.help = true
			continue
		case strings.HasPrefix(arg, "--"):
		default:
			f.positionals = append(f.positionals, arg)
			continue
		}
		name, inline, hasInline := strings.Cut(strings.TrimPrefix(arg, "--"), "=")
		def, known := f.defs[name]
		if !known {
			return usageError("cli.usage", "unknown_flag", map[string]any{"flag": "--" + name})
		}
		f.changed[name] = true
		if def.Kind == FlagBool {
			if !hasInline {
				f.bools[name] = true
				continue
			}
			parsed, err := strconv.ParseBool(inline)
			if err != nil {
				return usageError("cli.usage", "invalid_flag_value", map[string]any{"flag": "--" + name})
			}
			f.bools[name] = parsed
			continue
		}
		value := inline
		if !hasInline {
			if index+1 >= len(args) || f.isKnownFlag(args[index+1]) {
				return usageError("cli.usage", "missing_flag_value", map[string]any{"flag": "--" + name})
			}
			value = args[index+1]
			index++
		}
		switch def.Kind {
		case FlagInt:
			if _, err := strconv.Atoi(value); err != nil {
				return usageError("cli.usage", "invalid_flag_value", map[string]any{"flag": "--" + name})
			}
		case FlagDuration:
			if _, err := time.ParseDuration(value); err != nil {
				return usageError("cli.usage", "invalid_flag_value", map[string]any{"flag": "--" + name})
			}
		}
		f.values[name] = value
		if f.repeatable[name] {
			f.multi[name] = append(f.multi[name], value)
		}
	}
	// Fill in defaults for flags not explicitly provided.
	for name, def := range f.defs {
		if f.changed[name] {
			continue
		}
		switch def.Kind {
		case FlagBool:
			f.bools[name] = def.Default == "true"
		case FlagString:
			f.values[name] = def.Default
		case FlagInt, FlagDuration:
			f.values[name] = def.Default
		}
	}
	return nil
}

// isKnownFlag reports whether the next argument is a known flag of this
// command, so `--other` is not taken as the previous flag's value (a real
// missing-value error is easier to diagnose than silently swallowing an
// argument).
func (f *FlagSet) isKnownFlag(arg string) bool {
	if arg == "--" {
		return true
	}
	if !strings.HasPrefix(arg, "--") {
		return false
	}
	name, _, _ := strings.Cut(strings.TrimPrefix(arg, "--"), "=")
	_, known := f.defs[name]
	return known
}

// UsageError is a usage error: a stable code (cli.*) plus details, used for
// JSON output and exit code 2.
type UsageError struct {
	Code    string
	Reason  string
	Details map[string]any
	Message string
}

func (e *UsageError) Error() string {
	if e.Message != "" {
		return e.Message
	}
	return fmt.Sprintf("%s: %s", e.Code, e.Reason)
}

func usageError(code, reason string, details map[string]any) *UsageError {
	if details == nil {
		details = map[string]any{}
	}
	if reason != "" {
		details["reason"] = reason
	}
	return &UsageError{Code: code, Reason: reason, Details: details}
}
