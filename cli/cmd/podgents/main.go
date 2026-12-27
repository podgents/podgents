// Command podgents is the PodGents CLI entry point.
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

const exitOK = cli.ExitOK

type invocation struct {
	out          *cli.Output
	stdin        io.Reader
	stdout       io.Writer
	stderr       io.Writer
	env          func(string) string
	messages     *cli.Messages
	cfg          cli.Config
	configPath   string
	configErr    error
	endpoint     cli.Endpoint
	flags        *cli.FlagSet
	args         []string
	ifMatch      int
	cachedClient *cli.Client
}

func main() {
	for _, shim := range []struct {
		match func(string) bool
		run   func([]string) int
	}{
		{daemoncli.IsGitShimInvocation, daemoncli.RunGitShim},
		{daemoncli.IsDesktopShimInvocation, daemoncli.RunDesktopShim},
		{daemoncli.IsBrowserShimInvocation, daemoncli.RunBrowserShim},
		{daemoncli.IsVDesktopShimInvocation, daemoncli.RunVDesktopShim},
	} {
		if shim.match(os.Args[0]) {
			os.Exit(shim.run(os.Args[1:]))
		}
	}
	os.Exit(run(os.Args[1:]))
}

func run(args []string) int { return runWithIO(args, os.Stdin, os.Stdout, os.Stderr, os.Getenv) }

var cachedGlobalFlags = []cli.FlagDef{
	fStr("lang", "human message language: zh-CN or en"),
	fDef("output", "table", "output format: table or json"),
	fStr("config", "CLI config path (default: XDG config dir)"),
	fStr("server", "control plane base url (overrides config and PODGENTS_SERVER)"),
	fStr("workspace", "workspace id (default: the only visible workspace)"),
	fDurDef("timeout", "30s", "single request timeout"),
	fBool("yes", "confirm destructive operations (local confirmation only)"),
	fBool("all", "read every page until exhausted or --max-items"),
	fInt("limit", "page size"),
	fStr("cursor", "pagination cursor"),
	fIntDef("max-items", "5000", "safety limit for --all"),
	fBool("fail-on-truncated", "exit 7 when the result is truncated"),
	fBool("secret-stdin", "read the secret from stdin"),
	fStr("secret-file", "read the secret from a 0600 regular file"),
	fStr("secret-env", "read the secret from an environment variable"),
	fInt("if-version", "optimistic concurrency version (mapped to If-Match)"),
	fStr("idempotency-key", "fixed idempotency key for cross-process retries"),
	fStr("operation-id", "retry an operation with an approved elevation id"),
}

func globalFlags() []cli.FlagDef { return cachedGlobalFlags }

var globalValueFlags = map[string]bool{
	"lang": true, "output": true, "config": true, "server": true, "workspace": true,
	"timeout": true, "limit": true, "cursor": true, "max-items": true,
	"secret-file": true, "secret-env": true, "if-version": true, "idempotency-key": true, "operation-id": true,
}

func locate(args []string) []string {
	positionals := make([]string, 0, 4)
	for i := 0; i < len(args); i++ {
		arg := args[i]
		if arg == "--" {
			return append(positionals, args[i+1:]...)
		}
		if !strings.HasPrefix(arg, "-") {
			positionals = append(positionals, arg)
			continue
		}
		if arg == "-h" || arg == "--help" {
			continue
		}
		name, _, hasInline := strings.Cut(strings.TrimPrefix(arg, "--"), "=")
		if globalValueFlags[name] && !hasInline && i+1 < len(args) && !strings.HasPrefix(args[i+1], "--") {
			i++
		}
	}
	return positionals
}

func runWithIO(args []string, stdin io.Reader, stdout, stderr io.Writer, env func(string) string) int {
	if len(args) > 0 && args[0] == "daemon" {
		if err := daemoncli.Run(args[1:], version, commit); err != nil {
			fmt.Fprintln(stderr, "podgents daemon:", err)
			return cli.ExitLocal
		}
		return cli.ExitOK
	}
	positionals := locate(args)
	spec, _, lookupErr := lookupCommand(positionals)
	format := valueFromArgs(args, "output", "table")
	messages := cli.NewMessages(cli.ResolveLanguage(valueFromArgs(args, "lang", ""), env))
	out := cli.NewOutput(format, messages, stdout, stderr)
	if lookupErr != nil {
		return out.Error(lookupErr)
	}
	if spec == nil || spec.Run == nil {
		if len(positionals) == 0 {
			printHelp(out, nil)
			return cli.ExitOK
		}
		return out.Error(&cli.UsageError{Code: "cli.usage", Reason: "unknown_command", Message: fmt.Sprintf("unknown command %q", strings.Join(positionals, " "))})
	}
	flags := spec.newFlagSet()
	if err := flags.Parse(args); err != nil {
		return out.Error(err)
	}
	if flags.HelpRequested() {
		printHelp(out, spec)
		return cli.ExitOK
	}
	positionals = flags.Positionals()
	if len(positionals) >= len(spec.Path) {
		positionals = positionals[len(spec.Path):]
	}
	if spec.Args >= 0 && len(positionals) > spec.Args {
		return out.Error(usageErr("unexpected_argument", map[string]any{"reason": "unexpected_argument", "argument": positionals[spec.Args]}))
	}
	if format = flags.String("output"); format != "table" && format != "json" {
		return out.Error(&cli.UsageError{Code: "cli.usage", Reason: "invalid_output_format", Message: "--output must be table or json"})
	}
	out.Format = format
	if resolvedLang := cli.ResolveLanguage(flags.String("lang"), env); resolvedLang != messages.Language() {
		messages = cli.NewMessages(resolvedLang)
		out.Messages = messages
	}
	inv := &invocation{out: out, stdin: stdin, stdout: stdout, stderr: stderr, env: env, messages: messages, flags: flags, args: positionals}
	if !spec.NoConfig {
		if explicit := strings.TrimSpace(flags.String("config")); explicit != "" {
			inv.configPath = explicit
		} else {
			inv.configPath, inv.configErr = cli.ConfigPath(env)
		}
		if inv.configErr == nil {
			inv.cfg, inv.configErr = cli.LoadConfig(inv.configPath)
		}
		inv.endpoint = cli.ResolveEndpoint(flags.String("server"), inv.cfg, env)
	}
	return spec.Run(inv)
}

func valueFromArgs(args []string, name, fallback string) string {
	for i := 0; i < len(args); i++ {
		if !strings.HasPrefix(args[i], "--") {
			continue
		}
		key, inline, hasInline := strings.Cut(args[i][2:], "=")
		if key != name {
			continue
		}
		if hasInline {
			return inline
		}
		if i+1 < len(args) && !strings.HasPrefix(args[i+1], "--") {
			return args[i+1]
		}
	}
	return fallback
}

func (inv *invocation) requireEndpoint() error {
	if inv.endpoint.URL == "" || inv.endpoint.Token == "" {
		if inv.configErr != nil {
			return inv.configErr
		}
		return &cli.UsageError{Code: "cli.config", Reason: "not_configured", Message: inv.messages.Msg("cli.config.missing")}
	}
	return nil
}

func (inv *invocation) timeout() time.Duration {
	if inv.flags != nil {
		if value := inv.flags.Duration("timeout"); value > 0 {
			return value
		}
	}
	return 30 * time.Second
}

func (inv *invocation) secretSources() cli.SecretSources {
	return cli.SecretSources{Stdin: inv.flags.Bool("secret-stdin"), File: inv.flags.String("secret-file"), Env: inv.flags.String("secret-env")}
}

func (inv *invocation) readSecret(label, prompt string) (string, error) {
	sources := inv.secretSources()
	if sources.Count() == 0 {
		if file, ok := inv.stdin.(*os.File); ok && isTerminal(file) {
			return promptSecret(prompt)
		}
		return "", &cli.SecretError{Usage: usageErr("secret_channel_required", map[string]any{"field": label, "reason": "secret_channel_required"})}
	}
	return cli.ReadSecret(sources, label, inv.stdin, inv.env)
}

func (inv *invocation) prompt(label string) (string, error) {
	if file, ok := inv.stdin.(*os.File); ok && isTerminal(file) {
		fmt.Fprintf(inv.stderr, "%s: ", label)
	}
	line, err := bufio.NewReader(inv.stdin).ReadString('\n')
	if err != nil && !errors.Is(err, io.EOF) {
		return "", &cli.LocalError{Err: err}
	}
	if value := strings.TrimSpace(line); value != "" {
		return value, nil
	}
	return "", usageErr("missing_input", map[string]any{"field": label, "reason": "missing_input"})
}

func (inv *invocation) requireConfig() error {
	if inv.configErr != nil {
		return inv.configErr
	}
	if strings.TrimSpace(inv.configPath) == "" {
		return &cli.ConfigPathError{Reason: "config path is empty"}
	}
	return nil
}

func (inv *invocation) saveSession(server, token string) error {
	if err := inv.requireConfig(); err != nil {
		return err
	}
	inv.cfg.ControlPlaneURL, inv.cfg.Token = server, token
	if inv.cfg.Language == "" {
		inv.cfg.Language = inv.messages.Language()
	}
	return cli.SaveConfig(inv.configPath, inv.cfg)
}
