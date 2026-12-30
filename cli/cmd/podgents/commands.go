package main

import (
	"fmt"
	"runtime"
	"strings"
	"sync"

	"github.com/podgents/podgents/cli/internal/cli"
	v1 "github.com/podgents/podgents/contracts/go/v1"
)

// command defines one CLI command in the compiled catalog and O(1) prefix router.
type command struct {
	Path            []string
	Summary         string
	Flags           []cli.FlagDef
	Run             func(*invocation) int
	Planned         bool
	Scope           string
	PermissionPoint string
	Perm            v1.PermissionPoint
	Destructive     bool
	SecretInput     bool
	Output          string // single | list | none | stream
	Stage           int
	Args            int
	Repeatable      []string
	NoConfig        bool
	EP              *endpointSpec
	schemaBox       *flagSchemaBox
}

type flagSchemaBox struct {
	once   sync.Once
	schema *cli.FlagSchema
}

func (c *command) newFlagSet() *cli.FlagSet {
	if c.schemaBox == nil {
		return cli.NewFlagSchema(cachedGlobalFlags, c.Flags, c.Repeatable).NewSet()
	}
	c.schemaBox.once.Do(func() { c.schemaBox.schema = cli.NewFlagSchema(cachedGlobalFlags, c.Flags, c.Repeatable) })
	return c.schemaBox.schema.NewSet()
}

type cmdNode struct {
	children map[string]*cmdNode
	cmd      *command
}

var (
	commandPoints = map[string]v1.PermissionPoint{}
	registryOnce  sync.Once
	registryTable []command
	registryRoot  *cmdNode
)

func init() { ensureRegistry() }

func ensureRegistry() {
	registryOnce.Do(func() {
		groups := [][]command{
			systemBuiltinCommands(), monitorCommands(), alertCommands(), integrationCommands(),
			opsAgentCommands(), statsCommands(), adminWorkspaceCommands(), adminAgentCommands(),
			projectCommands(), automationCommands(), botCommands(), botTriggerCommands(), collabCommands(),
			infraClusterCommands(), infraEnvCommands(), appCommands(),
		}
		total := 0
		for _, g := range groups {
			total += len(g)
		}
		registryTable = make([]command, 0, total)
		for _, g := range groups {
			registryTable = append(registryTable, g...)
		}
		registryRoot = &cmdNode{children: make(map[string]*cmdNode, 40)}
		boxes := make([]flagSchemaBox, len(registryTable))
		for i := range registryTable {
			cmd := &registryTable[i]
			cmd.schemaBox = &boxes[i]
			pathKey := strings.Join(cmd.Path, " ")
			if cmd.EP != nil && cmd.Run == nil {
				cmd.Run = compileEndpoint(pathKey, cmd.EP)
			}
			if cmd.Perm != "" {
				commandPoints[pathKey] = cmd.Perm
			}
			node := registryRoot
			for _, seg := range cmd.Path {
				if node.children == nil {
					node.children = make(map[string]*cmdNode, 4)
				}
				next := node.children[seg]
				if next == nil {
					next = &cmdNode{}
					node.children[seg] = next
				}
				node = next
			}
			node.cmd = cmd
		}
	})
}

func commandTable() []command {
	ensureRegistry()
	return registryTable
}

// lookupCommand resolves the longest matching command path in O(depth) time with zero allocations.
func lookupCommand(positionals []string) (*command, []string, error) {
	ensureRegistry()
	node := registryRoot
	var best *command
	bestLen := 0
	for i, part := range positionals {
		if node.children == nil {
			break
		}
		next := node.children[part]
		if next == nil {
			break
		}
		node = next
		if node.cmd != nil {
			best, bestLen = node.cmd, i+1
		}
	}
	if best == nil {
		return nil, nil, nil
	}
	if best.Planned {
		p := strings.Join(best.Path, " ")
		return best, nil, &cli.UsageError{Code: "cli.usage", Reason: "command_not_implemented",
			Details: map[string]any{"reason": "command_not_implemented", "command": p},
			Message: fmt.Sprintf("%q 尚未实现（planned），见 podgents help --output json", p)}
	}
	return best, positionals[bestLen:], nil
}

type catalogArg struct {
	Default  string `json:"default"`
	Name     string `json:"name"`
	Required bool   `json:"required"`
	Secret   bool   `json:"secret"`
	Summary  string `json:"summary"`
	Type     string `json:"type"`
}

type catalogCmd struct {
	Args            []catalogArg `json:"args"`
	Destructive     bool         `json:"destructive"`
	Output          string       `json:"output"`
	Path            string       `json:"path"`
	PermissionPoint string       `json:"permission_point"`
	Planned         bool         `json:"planned"`
	Scope           string       `json:"scope"`
	SecretInput     bool         `json:"secret_input"`
	Stage           int          `json:"stage"`
	Summary         string       `json:"summary"`
}

func buildCatalogCmd(spec command) catalogCmd {
	args := make([]catalogArg, len(spec.Flags))
	for i, def := range spec.Flags {
		args[i] = catalogArg{Default: def.Default, Name: "--" + def.Name, Required: def.Required, Secret: def.Secret, Summary: def.Summary, Type: flagTypeName(def.Kind)}
	}
	return catalogCmd{
		Args: args, Destructive: spec.Destructive, Output: spec.Output, Path: strings.Join(spec.Path, " "),
		PermissionPoint: catalogPoint(spec), Planned: spec.Planned, Scope: spec.Scope,
		SecretInput: spec.SecretInput, Stage: spec.Stage, Summary: spec.Summary,
	}
}

// catalogEntry returns a map representation of one command catalog entry for tests.
func catalogEntry(spec command) map[string]any {
	args := make([]map[string]any, len(spec.Flags))
	for i, def := range spec.Flags {
		args[i] = map[string]any{"name": "--" + def.Name, "type": flagTypeName(def.Kind), "required": def.Required, "default": def.Default, "summary": def.Summary, "secret": def.Secret}
	}
	return map[string]any{
		"path": strings.Join(spec.Path, " "), "summary": spec.Summary, "args": args, "permission_point": catalogPoint(spec),
		"scope": spec.Scope, "destructive": spec.Destructive, "secret_input": spec.SecretInput, "output": spec.Output, "planned": spec.Planned, "stage": spec.Stage,
	}
}

func catalogPoint(spec command) string {
	if spec.PermissionPoint != "" {
		return spec.PermissionPoint
	}
	if spec.Perm != "" {
		return string(spec.Perm)
	}
	return string(commandPoints[strings.Join(spec.Path, " ")])
}

func flagTypeName(kind cli.FlagKind) string {
	switch kind {
	case cli.FlagBool:
		return "bool"
	case cli.FlagInt:
		return "int"
	case cli.FlagDuration:
		return "duration"
	default:
		return "string"
	}
}

func printHelp(out *cli.Output, spec *command) {
	if out.Format == "json" {
		if spec != nil {
			out.JSON(struct {
				Command catalogCmd `json:"command"`
			}{buildCatalogCmd(*spec)})
			return
		}
		table := commandTable()
		entries := make([]catalogCmd, len(table))
		for i, item := range table {
			entries[i] = buildCatalogCmd(item)
		}
		out.JSON(struct {
			Commands []catalogCmd `json:"commands"`
		}{entries})
		return
	}
	if spec != nil {
		out.TextLine("podgents %s", strings.Join(spec.Path, " "))
		out.TextLine("  %s", spec.Summary)
		if spec.Planned {
			out.TextLine("  status: planned (not implemented; do not script against it yet)")
		}
		if len(spec.Flags) > 0 || len(cachedGlobalFlags) > 0 {
			out.TextLine("")
			out.TextLine("flags:")
			for _, def := range cachedGlobalFlags {
				printFlag(out, def)
			}
			for _, def := range spec.Flags {
				printFlag(out, def)
			}
		}
		return
	}
	out.TextLine("podgents %s (%s)", version, commit)
	out.TextLine("usage: podgents <command> [flags]")
	out.TextLine("")
	out.TextLine("commands (podgents help <command> for details):")
	printed := make(map[string]bool, len(commandTable()))
	for _, item := range commandTable() {
		path := "podgents " + strings.Join(item.Path, " ")
		if printed[path] {
			continue
		}
		printed[path] = true
		status := ""
		if item.Planned {
			status = "  [planned]"
		}
		out.TextLine("  %-34s %s%s", path, item.Summary, status)
	}
	out.TextLine("")
	out.TextLine("global flags:")
	for _, def := range cachedGlobalFlags {
		printFlag(out, def)
	}
	out.TextLine("")
	out.TextLine("exit codes: 0 ok · 1 local · 2 usage · 3 rejected · 4 conflict · 5 not found · 6 server · 7 truncated")
}

func printFlag(out *cli.Output, def cli.FlagDef) {
	suffix := " <value>"
	switch def.Kind {
	case cli.FlagBool:
		suffix = ""
	case cli.FlagInt:
		suffix = " <n>"
	case cli.FlagDuration:
		suffix = " <dur>"
	}
	defSuffix := ""
	if def.Default != "" && def.Kind != cli.FlagBool {
		defSuffix = " (default: " + def.Default + ")"
	}
	out.TextLine("  --%-18s %s%s", def.Name+suffix, def.Summary, defSuffix)
}

func runHelp(inv *invocation) int {
	var spec *command
	if len(inv.args) > 0 {
		found, _, err := lookupCommand(inv.args)
		if err != nil || found == nil {
			return inv.out.Error(&cli.UsageError{Code: "cli.usage", Reason: "unknown_command",
				Message: fmt.Sprintf("unknown command %q", strings.Join(inv.args, " "))})
		}
		spec = found
	}
	printHelp(inv.out, spec)
	return cli.ExitOK
}

func printVersion(inv *invocation) int {
	if inv.out.Format == "json" {
		inv.out.JSON(map[string]any{
			"product": "podgents", "version": version, "commit": commit, "go_version": runtime.Version(),
			"os": runtime.GOOS, "arch": runtime.GOARCH, "api_version": "v1", "schema_version": "v1",
		})
		return cli.ExitOK
	}
	inv.out.TextLine("podgents %s (%s)", version, commit)
	inv.out.TextLine("api v1 · schema v1 · %s/%s · %s", runtime.GOOS, runtime.GOARCH, runtime.Version())
	return cli.ExitOK
}
