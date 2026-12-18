package cli

import (
	"fmt"
	"strconv"
	"strings"
	"time"
)

type FlagKind int

const (
	FlagString FlagKind = iota
	FlagBool
	FlagInt
	FlagDuration
)

// FlagDef describes one command flag for parsing and help generation.
type FlagDef struct {
	Name, Default, Summary string
	Kind                   FlagKind
	Required, Secret       bool
}

// FlagSchema holds an immutable, pre-indexed set of flag definitions shared across invocations.
type FlagSchema struct {
	defs       []FlagDef
	index      map[string]int
	repeatable []bool
}

// NewFlagSchema compiles base and command-specific flag definitions into a reusable schema.
func NewFlagSchema(base, extra []FlagDef, repeatable []string) *FlagSchema {
	total := len(base) + len(extra)
	schema := &FlagSchema{defs: make([]FlagDef, 0, total), index: make(map[string]int, total)}
	add := func(list []FlagDef) {
		for _, def := range list {
			if idx, exists := schema.index[def.Name]; exists {
				schema.defs[idx] = def
			} else {
				schema.index[def.Name] = len(schema.defs)
				schema.defs = append(schema.defs, def)
			}
		}
	}
	add(base)
	add(extra)
	if len(repeatable) > 0 {
		schema.repeatable = make([]bool, len(schema.defs))
		for _, name := range repeatable {
			if idx, ok := schema.index[name]; ok {
				schema.repeatable[idx] = true
			}
		}
	}
	return schema
}

func (s *FlagSchema) NewSet() *FlagSet { return &FlagSet{schema: s, slots: make([]flagSlot, len(s.defs))} }

type flagSlot struct {
	val           string
	multi         []string
	bval, changed bool
}

// FlagSet holds parsed flag values and positional arguments for one command invocation.
type FlagSet struct {
	schema      *FlagSchema
	slots       []flagSlot
	extraRepeat map[int]bool
	positionals []string
	help        bool
}

func NewFlagSet(defs ...FlagDef) *FlagSet  { return NewFlagSchema(defs, nil, nil).NewSet() }
func (f *FlagSet) HelpRequested() bool     { return f.help }
func (f *FlagSet) Positionals() []string   { return f.positionals }
func (f *FlagSet) Int(name string) int     { v, _ := strconv.Atoi(f.String(name)); return v }
func (f *FlagSet) Duration(name string) time.Duration { v, _ := time.ParseDuration(f.String(name)); return v }

func (f *FlagSet) Args(n int) []string {
	if len(f.positionals) <= n {
		return nil
	}
	return f.positionals[n:]
}

func (f *FlagSet) Defs() []FlagDef {
	out := make([]FlagDef, len(f.schema.defs))
	copy(out, f.schema.defs)
	return out
}

func (f *FlagSet) String(name string) string {
	if idx, ok := f.schema.index[name]; ok {
		return f.slots[idx].val
	}
	return ""
}

func (f *FlagSet) Strings(name string) []string {
	idx, ok := f.schema.index[name]
	if !ok {
		return nil
	}
	slot := &f.slots[idx]
	if len(slot.multi) > 0 {
		return slot.multi
	}
	if slot.val != "" {
		return []string{slot.val}
	}
	return nil
}

func (f *FlagSet) Repeatable(name string) {
	if idx, ok := f.schema.index[name]; ok {
		if f.extraRepeat == nil {
			f.extraRepeat = make(map[int]bool, 4)
		}
		f.extraRepeat[idx] = true
	}
}

func (f *FlagSet) isRepeatable(idx int) bool {
	return (idx < len(f.schema.repeatable) && f.schema.repeatable[idx]) || f.extraRepeat[idx]
}

func (f *FlagSet) Bool(name string) bool {
	if idx, ok := f.schema.index[name]; ok {
		return f.slots[idx].bval
	}
	return false
}

func (f *FlagSet) SetInt(name string, value int) {
	if idx, ok := f.schema.index[name]; ok {
		f.slots[idx].val, f.slots[idx].changed = strconv.Itoa(value), true
	}
}

func (f *FlagSet) Changed(name string) bool {
	if idx, ok := f.schema.index[name]; ok {
		return f.slots[idx].changed
	}
	return false
}

// Parse parses command-line arguments against the registered flag definitions.
func (f *FlagSet) Parse(args []string) error {
	for i := 0; i < len(args); i++ {
		arg := args[i]
		switch {
		case arg == "--":
			f.positionals = append(f.positionals, args[i+1:]...)
			return nil
		case arg == "-h" || arg == "--help":
			f.help = true
			continue
		case strings.HasPrefix(arg, "--"):
		default:
			f.positionals = append(f.positionals, arg)
			continue
		}
		name, inline, hasInline := strings.Cut(arg[2:], "=")
		idx, known := f.schema.index[name]
		if !known {
			return usageError("cli.usage", "unknown_flag", map[string]any{"flag": "--" + name})
		}
		def, slot := f.schema.defs[idx], &f.slots[idx]
		slot.changed = true
		if def.Kind == FlagBool {
			if !hasInline {
				slot.bval = true
				continue
			}
			parsed, err := strconv.ParseBool(inline)
			if err != nil {
				return usageError("cli.usage", "invalid_flag_value", map[string]any{"flag": "--" + name})
			}
			slot.bval = parsed
			continue
		}
		value := inline
		if !hasInline {
			if i+1 >= len(args) || f.isKnownFlag(args[i+1]) {
				return usageError("cli.usage", "missing_flag_value", map[string]any{"flag": "--" + name})
			}
			i++
			value = args[i]
		}
		if (def.Kind == FlagInt && invalidInt(value)) || (def.Kind == FlagDuration && invalidDur(value)) {
			return usageError("cli.usage", "invalid_flag_value", map[string]any{"flag": "--" + name})
		}
		slot.val = value
		if f.isRepeatable(idx) {
			slot.multi = append(slot.multi, value)
		}
	}
	for idx, def := range f.schema.defs {
		if f.slots[idx].changed || def.Default == "" {
			continue
		}
		if def.Kind == FlagBool {
			f.slots[idx].bval = def.Default == "true"
		} else {
			f.slots[idx].val = def.Default
		}
	}
	return nil
}

func invalidInt(s string) bool { _, err := strconv.Atoi(s); return err != nil }
func invalidDur(s string) bool { _, err := time.ParseDuration(s); return err != nil }

func (f *FlagSet) isKnownFlag(arg string) bool {
	if arg == "--" {
		return true
	}
	if !strings.HasPrefix(arg, "--") {
		return false
	}
	name, _, _ := strings.Cut(arg[2:], "=")
	_, known := f.schema.index[name]
	return known
}

// UsageError represents a local CLI usage or validation failure (exit code 2).
type UsageError struct {
	Code, Reason, Message string
	Details               map[string]any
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
