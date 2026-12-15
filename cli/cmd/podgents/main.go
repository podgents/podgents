// Command podgents is the PodGents CLI entry point.
//
// Implemented: version, help catalog, login/logout/identity, register/recover/reset/invite,
// personal preferences, delegated credential (token) management, workspace list, machine
// registration, daemon forwarding, stats queries and exports.
// Other domain commands are marked planned in the help catalog (not executable) and are
// implemented by later work; the help list does not overstate coverage.
//
// Cross-cutting contracts:
//   - `--output json` writes a single document only; error documents match the APIError shape,
//     and human diagnostics go only to stderr.
//   - Exit codes are stable: 0 success / 1 local / 2 usage / 3 denied / 4 conflict / 5 not found / 6 failure / 7 truncated.
//   - Secrets only via stdin/file/env or a no-echo TTY prompt; never argv.
//   - Config is 0600, written atomically, rejects symlinks, and never writes to a shared temp dir without HOME.
package main

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"github.com/podgents/podgents/cli/internal/cli"
	"github.com/podgents/podgents/daemon/daemoncli"
)

var (
	version = "dev"
	commit  = "unknown"
)

// exitOK is the alias used by tests and helpers: exit codes are defined only in the cli package.
const exitOK = cli.ExitOK

// invocation holds one command call's context: output, input, environment, config, and parse results.
// Commands do not read os.Stdout/os.Getenv directly, so tests can inject them.
type invocation struct {
	out        *cli.Output
	stdin      io.Reader
	stdout     io.Writer
	stderr     io.Writer
	env        func(string) string
	messages   *cli.Messages
	cfg        cli.Config
	configPath string
	configErr  error
	endpoint   cli.Endpoint
	flags      *cli.FlagSet
	args       []string
	// ifMatch overrides the If-Match version when a command already holds the version it read,
	// so a merge cannot overwrite a concurrent edit.
	ifMatch int
}

func main() {
	// When the platform places this binary on the agent PATH as `git`, run only the
	// repository cache shim and skip CLI argument parsing; other invocations are unaffected.
	if daemoncli.IsGitShimInvocation(os.Args[0]) {
		os.Exit(daemoncli.RunGitShim(os.Args[1:]))
	}
	if daemoncli.IsDesktopShimInvocation(os.Args[0]) {
		os.Exit(daemoncli.RunDesktopShim(os.Args[1:]))
	}
	if daemoncli.IsBrowserShimInvocation(os.Args[0]) {
		os.Exit(daemoncli.RunBrowserShim(os.Args[1:]))
	}
	if daemoncli.IsVDesktopShimInvocation(os.Args[0]) {
		os.Exit(daemoncli.RunVDesktopShim(os.Args[1:]))
	}
	os.Exit(run(os.Args[1:]))
}

// run is the test-friendly entry point: output goes to os.Stdout/os.Stderr so existing tests can capture it.
func run(args []string) int {
	return runWithIO(args, os.Stdin, os.Stdout, os.Stderr, os.Getenv)
}

// globalFlags defines flags shared by all commands. A command may declare a flag with
// the same name to override the default, but the type must match (enforced by catalog tests).
func globalFlags() []cli.FlagDef {
	return []cli.FlagDef{
		{Name: "lang", Kind: cli.FlagString, Summary: "human message language: zh-CN or en"},
		{Name: "output", Kind: cli.FlagString, Default: "table", Summary: "output format: table or json"},
		{Name: "config", Kind: cli.FlagString, Summary: "CLI config path (default: XDG config dir)"},
		{Name: "server", Kind: cli.FlagString, Summary: "control plane base url (overrides config and PODGENTS_SERVER)"},
		{Name: "workspace", Kind: cli.FlagString, Summary: "workspace id (default: the only visible workspace)"},
		{Name: "timeout", Kind: cli.FlagDuration, Default: "30s", Summary: "single request timeout"},
		{Name: "yes", Kind: cli.FlagBool, Summary: "confirm destructive operations (local confirmation only)"},
		{Name: "all", Kind: cli.FlagBool, Summary: "read every page until exhausted or --max-items"},
		{Name: "limit", Kind: cli.FlagInt, Summary: "page size"},
		{Name: "cursor", Kind: cli.FlagString, Summary: "pagination cursor"},
		{Name: "max-items", Kind: cli.FlagInt, Default: "5000", Summary: "safety limit for --all"},
		{Name: "fail-on-truncated", Kind: cli.FlagBool, Summary: "exit 7 when the result is truncated"},
		{Name: "secret-stdin", Kind: cli.FlagBool, Summary: "read the secret from stdin"},
		{Name: "secret-file", Kind: cli.FlagString, Summary: "read the secret from a 0600 regular file"},
		{Name: "secret-env", Kind: cli.FlagString, Summary: "read the secret from an environment variable"},
		{Name: "if-version", Kind: cli.FlagInt, Summary: "optimistic concurrency version (mapped to If-Match)"},
		{Name: "idempotency-key", Kind: cli.FlagString, Summary: "fixed idempotency key for cross-process retries"},
		{Name: "operation-id", Kind: cli.FlagString, Summary: "retry an operation with an approved elevation id"},
	}
}

// globalValueFlags lists global flags that take a value: command lookup skips their
// values. Unknown flags are treated as valueless and rejected by strict parsing.
var globalValueFlags = map[string]bool{
	"lang": true, "output": true, "config": true, "server": true, "workspace": true,
	"timeout": true, "limit": true, "cursor": true, "max-items": true,
	"secret-file": true, "secret-env": true, "if-version": true, "idempotency-key": true,
	"operation-id": true,
}

// locate finds the command path before strict parsing: it strips global flags and
// their values, and the remaining leading positionals are longest-matched against commands.
// Boolean flags do not consume the next argument.
func locate(args []string) []string {
	positionals := make([]string, 0, len(args))
	for index := 0; index < len(args); index++ {
		arg := args[index]
		if arg == "--" {
			return append(positionals, args[index+1:]...)
		}
		if !strings.HasPrefix(arg, "--") && !strings.HasPrefix(arg, "-") {
			positionals = append(positionals, arg)
			continue
		}
		if arg == "-h" || arg == "--help" {
			continue
		}
		name, _, hasInline := strings.Cut(strings.TrimPrefix(arg, "--"), "=")
		if globalValueFlags[name] && !hasInline {
			if index+1 < len(args) && !strings.HasPrefix(args[index+1], "--") {
				index++
			}
		}
	}
	return positionals
}

func runWithIO(args []string, stdin io.Reader, stdout, stderr io.Writer, env func(string) string) int {
	// `podgents daemon …` is handled directly by the daemon implementation, which has its own argument syntax (including boolean flags).
	if len(args) > 0 && args[0] == "daemon" {
		if err := daemoncli.Run(args[1:], version, commit); err != nil {
			fmt.Fprintln(stderr, "podgents daemon:", err)
			return cli.ExitLocal
		}
		return cli.ExitOK
	}

	positionals := locate(args)
	spec, _, lookupErr := lookupCommand(positionals)

	// Build the output writer first so usage errors also emit a stable structure for --output json.
	format := valueFromArgs(args, "output", "table")
	lang := valueFromArgs(args, "lang", "")
	messages := cli.NewMessages(cli.ResolveLanguage(lang, env))
	out := cli.NewOutput(format, messages, stdout, stderr)

	if lookupErr != nil {
		return out.Error(lookupErr)
	}
	if spec == nil || spec.Run == nil {
		if len(positionals) == 0 {
			printHelp(out, nil)
			return cli.ExitOK
		}
		return out.Error(&cli.UsageError{Code: "cli.usage", Reason: "unknown_command",
			Message: fmt.Sprintf("unknown command %q", strings.Join(positionals, " "))})
	}

	flags := cli.NewFlagSet(append(globalFlags(), spec.Flags...)...)
	for _, name := range spec.Repeatable {
		flags.Repeatable(name)
	}
	if err := flags.Parse(args); err != nil {
		return out.Error(err)
	}
	if flags.HelpRequested() {
		printHelp(out, spec)
		return cli.ExitOK
	}
	// Re-derive positionals from the parse result: flag values are consumed as values,
	// so they never count as arguments, and anything beyond the declared arity is a
	// usage error instead of being silently ignored.
	positionals = flags.Positionals()
	if len(positionals) >= len(spec.Path) {
		positionals = positionals[len(spec.Path):]
	}
	if spec.Args >= 0 && len(positionals) > spec.Args {
		return out.Error(&cli.UsageError{Code: "cli.usage", Reason: "unexpected_argument",
			Details: map[string]any{"reason": "unexpected_argument", "argument": positionals[spec.Args]}})
	}
	format = flags.String("output")
	if format != "table" && format != "json" {
		return out.Error(&cli.UsageError{Code: "cli.usage", Reason: "invalid_output_format",
			Message: "--output must be table or json"})
	}
	out.Format = format
	messages = cli.NewMessages(cli.ResolveLanguage(flags.String("lang"), env))
	out.Messages = messages

	// Not every command needs config (help/version explicitly do not). Path resolution
	// failures are recorded and reported only by commands that read or write config, so
	// `podgents help` no longer fails when HOME is missing.
	configPath, configErr := resolveConfigPath(flags.String("config"), env)
	cfg := cli.Config{}
	if configErr == nil {
		cfg, configErr = cli.LoadConfig(configPath)
	}
	inv := &invocation{
		out: out, stdin: stdin, stdout: stdout, stderr: stderr, env: env,
		messages: messages, cfg: cfg, configPath: configPath, configErr: configErr,
		endpoint: cli.ResolveEndpoint(flags.String("server"), cfg, env),
		flags:    flags,
		args:     positionals,
	}
	return spec.Run(inv)
}

// resolveConfigPath resolves the config path; an explicit `--config` does not require HOME.
func resolveConfigPath(explicit string, env func(string) string) (string, error) {
	if strings.TrimSpace(explicit) != "" {
		return explicit, nil
	}
	return cli.ConfigPath(env)
}

// valueFromArgs reads a global flag value before strict parsing (only for output/language, which errors also need).
func valueFromArgs(args []string, name, fallback string) string {
	value := fallback
	for index := 0; index < len(args); index++ {
		arg := args[index]
		if !strings.HasPrefix(arg, "--") {
			continue
		}
		key, inline, hasInline := strings.Cut(strings.TrimPrefix(arg, "--"), "=")
		if key != name {
			continue
		}
		if hasInline {
			return inline
		}
		if index+1 < len(args) && !strings.HasPrefix(args[index+1], "--") {
			return args[index+1]
		}
	}
	return value
}

func printVersion(inv *invocation) int {
	payload := map[string]any{
		"product":        "podgents",
		"version":        version,
		"commit":         commit,
		"go_version":     goVersion(),
		"os":             osName(),
		"arch":           osArch(),
		"api_version":    "v1",
		"schema_version": "v1",
	}
	if inv.out.Format == "json" {
		inv.out.JSON(payload)
		return cli.ExitOK
	}
	inv.out.TextLine("podgents %s (%s)", version, commit)
	inv.out.TextLine("api v1 · schema v1 · %s/%s · %s", osName(), osArch(), goVersion())
	return cli.ExitOK
}

// requireEndpoint verifies the control plane and credential are configured; missing config is a usage error (exit 2) and no request is sent.
func (inv *invocation) requireEndpoint() error {
	if inv.endpoint.URL == "" || inv.endpoint.Token == "" {
		return &cli.UsageError{Code: "cli.config", Reason: "not_configured",
			Message: inv.messages.Msg("cli.config.missing")}
	}
	return nil
}

// timeout returns the per-request timeout (--timeout, default 30s).
func (inv *invocation) timeout() time.Duration {
	if inv.flags == nil {
		return 30 * time.Second
	}
	if value := inv.flags.Duration("timeout"); value > 0 {
		return value
	}
	return 30 * time.Second
}

// secretSources reads the secret channel flags.
func (inv *invocation) secretSources() cli.SecretSources {
	return cli.SecretSources{
		Stdin: inv.flags.Bool("secret-stdin"),
		File:  inv.flags.String("secret-file"),
		Env:   inv.flags.String("secret-env"),
	}
}

// readSecret reads a secret from its channel; with no channel it prompts without echo on a TTY, otherwise exits 2.
func (inv *invocation) readSecret(label, prompt string) (string, error) {
	sources := inv.secretSources()
	if sources.Count() == 0 {
		if file, ok := inv.stdin.(*os.File); ok && isTerminal(file) {
			return promptSecret(prompt)
		}
		return "", &cli.SecretError{Usage: &cli.UsageError{Code: "cli.usage",
			Reason:  "secret_channel_required",
			Details: map[string]any{"field": label, "reason": "secret_channel_required"}}}
	}
	return cli.ReadSecret(sources, label, inv.stdin, inv.env)
}

// prompt reads one line of input on a TTY (non-secret values such as email).
func (inv *invocation) prompt(label string) (string, error) {
	if file, ok := inv.stdin.(*os.File); ok && isTerminal(file) {
		// Prompt goes to stderr: in JSON mode stdout allows only a single document.
		fmt.Fprintf(inv.stderr, "%s: ", label)
	}
	reader := bufio.NewReader(inv.stdin)
	line, err := reader.ReadString('\n')
	if err != nil && !errors.Is(err, io.EOF) {
		return "", &cli.LocalError{Err: err}
	}
	value := strings.TrimSpace(line)
	if value == "" {
		return "", &cli.UsageError{Code: "cli.usage", Reason: "missing_input",
			Details: map[string]any{"field": label, "reason": "missing_input"}}
	}
	return value, nil
}

// requireConfig verifies a usable config location (fails clearly when HOME is missing and --config is not given).
func (inv *invocation) requireConfig() error {
	if inv.configErr != nil {
		return inv.configErr
	}
	if strings.TrimSpace(inv.configPath) == "" {
		return &cli.ConfigPathError{Reason: "config path is empty"}
	}
	return nil
}

// saveSession writes the control plane URL and session token to the 0600 config.
func (inv *invocation) saveSession(server, token string) error {
	if err := inv.requireConfig(); err != nil {
		return err
	}
	inv.cfg.ControlPlaneURL = server
	inv.cfg.Token = token
	if inv.cfg.Language == "" {
		inv.cfg.Language = inv.messages.Language()
	}
	return cli.SaveConfig(inv.configPath, inv.cfg)
}

// Helpers for "unknown command" and help output.

func lookupCommand(positionals []string) (*command, []string, error) {
	table := commandTable()
	best := (*command)(nil)
	bestLen := 0
	for index := range table {
		candidate := &table[index]
		if len(candidate.Path) > len(positionals) {
			continue
		}
		matched := true
		for offset, part := range candidate.Path {
			if positionals[offset] != part {
				matched = false
				break
			}
		}
		if matched && len(candidate.Path) > bestLen {
			best = candidate
			bestLen = len(candidate.Path)
		}
	}
	if best == nil {
		return nil, nil, nil
	}
	if best.Planned {
		return best, nil, &cli.UsageError{Code: "cli.usage", Reason: "command_not_implemented",
			Details: map[string]any{"reason": "command_not_implemented", "command": strings.Join(best.Path, " ")},
			Message: fmt.Sprintf("%q 尚未实现（planned），见 podgents help --output json", strings.Join(best.Path, " "))}
	}
	return best, positionals[bestLen:], nil
}
