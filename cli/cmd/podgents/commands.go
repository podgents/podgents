package main

import (
	"fmt"
	"runtime"
	"strings"

	"github.com/podgents/podgents/cli/internal/cli"
)

// command defines one CLI command. The help catalog is generated from this
// table so docs and implementation stay in sync; only implemented commands
// set planned=false rather than over-claiming coverage.
type command struct {
	Path            []string
	Summary         string
	Flags           []cli.FlagDef
	Run             func(*invocation) int
	Planned         bool
	Scope           string
	PermissionPoint string
	Destructive     bool
	SecretInput     bool
	Output          string // single | list | none | stream
	Stage           int

	// Args is the maximum number of positional arguments the command accepts; extra
	// ones are a usage error instead of being silently ignored. -1 means no limit.
	Args int
	// Repeatable lists string flags that may repeat; the parser keeps every value, not just the last.
	Repeatable []string
}

// commandTable returns the command catalog. It is a function rather than a
// package-level variable to avoid an initialization cycle between the table
// and the help command.
func commandTable() []command {
	return []command{
		// --- built-in ---
		{Path: []string{"version"}, Summary: "print build, platform and contract versions",
			Run: printVersion, Output: "single"},
		{Path: []string{"help"}, Args: -1, Summary: "list commands (human or --output json catalog)",
			Run: runHelp, Output: "single"},

		// --- local desktop foreground access ---
		{Path: []string{"desktop", "foreground", "request"},
			Summary: "request user approval to switch to a foreground app and hold a temporary lease",
			Flags: []cli.FlagDef{
				{Name: "app", Kind: cli.FlagString, Summary: "target application name"},
				{Name: "window-id", Kind: cli.FlagString, Summary: "target window identifier from agent-desktop list-windows"},
				{Name: "title", Kind: cli.FlagString, Summary: "target window title"},
				{Name: "reason", Kind: cli.FlagString, Summary: "concise summary of the foreground action"},
				{Name: "wait-timeout", Kind: cli.FlagDuration, Default: "2m", Summary: "how long to wait for user approval (5s-5m)"},
				{Name: "ttl", Kind: cli.FlagDuration, Default: "90s", Summary: "lease duration before automatic restore (10s-5m)"},
			},
			Run: runDesktopForegroundRequest, Output: "single"},
		{Path: []string{"desktop", "foreground", "release"},
			Summary: "release the active foreground lease and return focus to the user's previous app",
			Flags: []cli.FlagDef{
				{Name: "lease", Kind: cli.FlagString, Summary: "lease identifier returned by request (defaults to current run)"},
				{Name: "no-restore", Kind: cli.FlagBool, Summary: "release the lease without switching back to the previous window"},
			},
			Run: runDesktopForegroundRelease, Output: "single"},
		{Path: []string{"desktop", "foreground", "status"},
			Summary: "show the local desktop foreground approval state",
			Run:     runDesktopForegroundStatus, Output: "single"},

		// --- auth and profile ---
		{Path: []string{"login"}, Summary: "sign in (browser pairing by default, or --password)",
			Flags: []cli.FlagDef{
				{Name: "web", Kind: cli.FlagBool, Summary: "browser pairing login (default)"},
				{Name: "password", Kind: cli.FlagBool, Summary: "email + password login"},
				{Name: "no-browser", Kind: cli.FlagBool, Summary: "print the pairing URL instead of opening a browser"},
				{Name: "email", Kind: cli.FlagString, Required: true, Summary: "account email (with --password or --list-providers)"},
				{Name: "list-providers", Kind: cli.FlagBool, Summary: "show the sign-in methods this instance offers"},
				{Name: "token-stdin", Kind: cli.FlagBool, Summary: "read an existing session token from stdin"},
				{Name: "pair-timeout", Kind: cli.FlagDuration, Default: "5m", Summary: "browser pairing timeout"},
			},
			Run: runLogin, Scope: "write", SecretInput: true, Output: "single"},
		{Path: []string{"logout"}, Summary: "revoke the current server session (or only clear local state)",
			Flags: []cli.FlagDef{
				{Name: "local-only", Kind: cli.FlagBool, Summary: "only clear the local token; keep the server session"},
			},
			Run: runLogout, Scope: "destructive", Destructive: true, Output: "single"},
		{Path: []string{"whoami"}, Summary: "show the current identity and visible workspaces",
			Run: runWhoAmI, Scope: "read", Output: "single"},
		{Path: []string{"register"}, Summary: "create an account and store the session",
			Flags: []cli.FlagDef{
				{Name: "email", Kind: cli.FlagString, Required: true, Summary: "account email"},
				{Name: "name", Kind: cli.FlagString, Required: true, Summary: "display name"},
				{Name: "locale", Kind: cli.FlagString, Summary: "preferred locale (zh-CN or en)"},
			},
			Run: runRegister, Scope: "write", SecretInput: true, Output: "single"},
		{Path: []string{"password", "forgot"}, Summary: "request a password reset mail",
			Flags: []cli.FlagDef{{Name: "email", Kind: cli.FlagString, Required: true, Summary: "account email"}},
			Run:   runPasswordForgot, Scope: "write", Output: "single"},
		{Path: []string{"password", "reset"}, Summary: "set a new password with a one-time reset token from stdin",
			Flags: []cli.FlagDef{
				{Name: "token-stdin", Kind: cli.FlagBool, Summary: "read the reset token from stdin"},
			},
			Run: runPasswordReset, Scope: "write", SecretInput: true, Output: "single"},
		{Path: []string{"invitation", "accept"}, Summary: "accept a workspace invitation using a token from stdin",
			Flags: []cli.FlagDef{
				{Name: "token-stdin", Kind: cli.FlagBool, Summary: "read the invitation token from stdin"},
			},
			Run: runInvitationAccept, Scope: "write", SecretInput: true, Output: "single"},
		{Path: []string{"preferences", "get"}, Summary: "show display name, locale and timezone",
			Run: runPreferencesGet, Scope: "read", Output: "single"},
		{Path: []string{"preferences", "set"}, Summary: "update display name, locale or timezone",
			Flags: []cli.FlagDef{
				{Name: "display-name", Kind: cli.FlagString, Summary: "display name (1-80 characters)"},
				{Name: "locale", Kind: cli.FlagString, Summary: "preferred locale (zh-CN or en)"},
				{Name: "timezone", Kind: cli.FlagString, Summary: "IANA timezone name"},
			},
			Run: runPreferencesSet, Scope: "write", Output: "single"},

		// --- delegated credentials ---
		{Path: []string{"token", "create"}, Summary: "create a delegated credential for automation (secret shown once)",
			Flags: []cli.FlagDef{
				{Name: "label", Kind: cli.FlagString, Required: true, Summary: "human label for this credential"},
				{Name: "scopes", Kind: cli.FlagString, Required: true, Summary: "comma list: read,write,secrets,destructive"},
				{Name: "expires-in", Kind: cli.FlagDuration, Default: "720h", Summary: "credential lifetime (1h-2160h)"},
				{Name: "out-file", Kind: cli.FlagString, Summary: "write the token to this file with mode 0600"},
			},
			Run: runTokenCreate, Scope: "write", SecretInput: true, Output: "single"},
		{Path: []string{"token", "list"}, Summary: "list your credentials (metadata only, never secrets)",
			Run: runTokenList, Scope: "read", Output: "list"},
		{Path: []string{"token", "revoke"}, Args: 1, Summary: "revoke one of your credentials",
			Run: runTokenRevoke, Scope: "destructive", Destructive: true, Output: "single"},

		// --- config, workspaces and machines ---
		{Path: []string{"config", "show"}, Summary: "show stored configuration (token masked)",
			Run: runConfigShow, Output: "single"},
		{Path: []string{"workspace", "list"}, Summary: "list accessible workspaces",
			Run: runWorkspaceList, Scope: "read", Output: "list"},
		{Path: []string{"machine", "list"}, Summary: "list machines in a workspace",
			Flags: []cli.FlagDef{
				{Name: "include-revoked", Kind: cli.FlagBool, Summary: "include machines that were unbound"},
			},
			Run: runMachineList, Scope: "read", Output: "list"},
		{Path: []string{"machine", "connect-token"}, Summary: "create a one-time machine connect token",
			Flags: []cli.FlagDef{
				{Name: "out-file", Kind: cli.FlagString, Summary: "write the token to this file with mode 0600"},
			},
			Run: runMachineConnectToken, Scope: "write", SecretInput: true, Output: "single"},
		{Path: []string{"machine", "revoke"}, Args: 1, Summary: "unbind a machine from the workspace",
			Run: runMachineRevoke, Scope: "destructive", Destructive: true, Output: "single"},
		{Path: []string{"machine", "rename"}, Args: 1, Summary: "change a machine display name (hostname stays read-only)",
			Flags: []cli.FlagDef{{Name: "name", Kind: cli.FlagString, Required: true, Summary: "new display name"}},
			Run:   runMachineRename, Scope: "write", Output: "single"},
		{Path: []string{"machine", "collector", "get"}, Args: 1, Summary: "show machine collector settings and reported revision", Run: runMachineCollectorGet, Scope: "read", Output: "single"},
		{Path: []string{"machine", "collector", "set"}, Args: 1, Summary: "publish collector settings to a machine",
			Flags: []cli.FlagDef{{Name: "config-file", Kind: cli.FlagString, Required: true, Summary: "collector JSON including revision (- for stdin)"}},
			Run:   runMachineCollectorSet, Scope: "write", Output: "single"},
		{Path: []string{"machine", "update"}, Args: -1, Summary: "push the daemon version to one, several or all machines",
			Flags: []cli.FlagDef{
				{Name: "all-machines", Kind: cli.FlagBool, Summary: "target every active machine in the workspace"},
				{Name: "version", Kind: cli.FlagString, Summary: "target daemon version (default: the release version)"},
				{Name: "force", Kind: cli.FlagBool, Summary: "also accept machines whose local policy is off"},
			},
			Run: runMachineUpdate, Scope: "destructive", Destructive: true, Output: "single"},
		{Path: []string{"machine", "update", "status"}, Args: 1, Summary: "show the progress of one daemon update operation",
			Run: runMachineUpdateStatus, Scope: "read", Output: "single"},
		{Path: []string{"machine", "update", "cancel"}, Args: 1, Summary: "withdraw daemon update targets that have not started",
			Run: runMachineUpdateCancel, Scope: "destructive", Destructive: true, Output: "single"},
		{Path: []string{"machine", "restore"}, Args: 1, Summary: "restore a revoked machine back into the workspace",
			Run: runMachineRestore, Scope: "write", Output: "single"},
		{Path: []string{"machine", "update-target"}, Summary: "show the desired daemon rollout target version",
			Run: runMachineUpdateTarget, Scope: "read", Output: "single"},
		{Path: []string{"machine", "runtime-skills"}, Args: 1, Summary: "list runtime skills discovered on a machine",
			Run: runMachineRuntimeSkills, Scope: "read", Output: "list"},

		{Path: []string{"machine", "runtime-mcp"}, Args: 1, Summary: "list runtime MCP servers discovered on a machine",
			Run: runMachineRuntimeMCP, Scope: "read", Output: "list"},
		{Path: []string{"machine", "tool-probe"}, Args: 1, Summary: "request a fresh tool catalog probe on a machine",
			Run: runMachineToolProbe, Scope: "write", Output: "single"},
		{Path: []string{"ssh"}, Args: -1, Summary: "open a shell or run a command on a machine or cluster pod",
			Flags: []cli.FlagDef{
				{Name: "container", Kind: cli.FlagString, Summary: "container for a pod target"},
				{Name: "command", Kind: cli.FlagString, Summary: "command to run instead of an interactive shell"},
				{Name: "tty", Kind: cli.FlagBool, Summary: "force a terminal for a command"},
				{Name: "no-tty", Kind: cli.FlagBool, Summary: "never request a terminal"},
				{Name: "term", Kind: cli.FlagString, Default: "xterm-256color", Summary: "terminal type sent to the remote shell"},
			},
			Run: runSSH, Scope: "destructive", Destructive: true, Output: "stream"},

		// --- monitoring ---
		{Path: []string{"monitor", "overview"}, Summary: "show workspace monitoring overview",
			Run: runMonitorOverview, Scope: "read", Output: "single"},
		{Path: []string{"monitor", "plugins"}, Summary: "list supported monitoring collection sources",
			Run: runMonitorPlugins, Scope: "read", Output: "single"},
		{Path: []string{"monitor", "settings", "get"}, Summary: "show workspace monitoring retention and interval settings",
			Run: runMonitorSettingsGet, Scope: "read", Output: "single"},
		{Path: []string{"monitor", "settings", "set"}, Summary: "update workspace monitoring retention and interval settings",
			Flags: []cli.FlagDef{{Name: "config-file", Kind: cli.FlagString, Required: true, Summary: "settings JSON file (- for stdin)"}},
			Run:   runMonitorSettingsSet, Scope: "write", Output: "single"},
		{Path: []string{"monitor", "config", "list"}, Summary: "list monitoring collection rules",
			Flags: []cli.FlagDef{
				{Name: "scope-kind", Kind: cli.FlagString, Summary: "filter by scope: workspace, machine, cluster or app"},
				{Name: "scope-id", Kind: cli.FlagString, Summary: "filter by target ID"},
				{Name: "plugin", Kind: cli.FlagString, Summary: "filter by source type"},
			},
			Run: runMonitorConfigList, Scope: "read", Output: "list"},
		{Path: []string{"monitor", "config", "get"}, Args: 1, Summary: "show one monitoring collection rule",
			Run: runMonitorConfigGet, Scope: "read", Output: "single"},
		{Path: []string{"monitor", "config", "create"}, Summary: "create a monitoring collection rule",
			Flags: monitorConfigFlags(),
			Run:   runMonitorConfigCreate, Scope: "write", Output: "single"},
		{Path: []string{"monitor", "config", "update"}, Args: 1, Summary: "update an existing monitoring collection rule",
			Flags: monitorConfigFlags(),
			Run:   runMonitorConfigUpdate, Scope: "write", Output: "single"},
		{Path: []string{"monitor", "config", "delete"}, Args: 1, Summary: "delete a monitoring collection rule",
			Run: runMonitorConfigDelete, Scope: "destructive", Destructive: true, Output: "single"},
		{Path: []string{"monitor", "config", "validate"}, Summary: "validate a monitoring collection rule",
			Flags: monitorConfigFlags(),
			Run:   runMonitorConfigValidate, Scope: "read", Output: "single"},
		{Path: []string{"monitor", "metrics"}, Summary: "list collected metric names and latest values",
			Flags: []cli.FlagDef{
				{Name: "target-kind", Kind: cli.FlagString, Summary: "filter by target kind: machine, cluster, app or container"},
				{Name: "target-id", Kind: cli.FlagString, Summary: "filter by target ID"},
				{Name: "query", Kind: cli.FlagString, Summary: "search substring in metric name or plugin"},
			},
			Run: runMonitorMetrics, Scope: "read", Output: "list"},
		{Path: []string{"monitor", "query"}, Summary: "query bucketed time-series metric points",
			Flags: []cli.FlagDef{
				{Name: "metric", Kind: cli.FlagString, Required: true, Summary: "metric name to query"},
				{Name: "target-kind", Kind: cli.FlagString, Summary: "filter by target kind"},
				{Name: "target-id", Kind: cli.FlagString, Summary: "filter by target ID"},
				{Name: "from", Kind: cli.FlagString, Summary: "range start (RFC3339 or unix timestamp)"},
				{Name: "to", Kind: cli.FlagString, Summary: "range end (RFC3339 or unix timestamp)"},
				{Name: "step", Kind: cli.FlagInt, Summary: "bucket step in seconds"},
				{Name: "agg", Kind: cli.FlagString, Default: "avg", Summary: "aggregation: avg, max, min, sum or last"},
			},
			Run: runMonitorQuery, Scope: "read", Output: "single"},
		{Path: []string{"monitor", "labels"}, Summary: "list observed monitoring label keys and values",
			Flags: []cli.FlagDef{
				{Name: "metric", Kind: cli.FlagString, Summary: "filter by metric name"},
				{Name: "target-kind", Kind: cli.FlagString, Summary: "filter by target kind"},
				{Name: "target-id", Kind: cli.FlagString, Summary: "filter by target ID"},
			},
			Run: runMonitorLabels, Scope: "read", Output: "single"},
		{Path: []string{"monitor", "dashboard", "list"}, Summary: "list monitoring dashboards",
			Run: runMonitorDashboardList, Scope: "read", Output: "list"},
		{Path: []string{"monitor", "dashboard", "get"}, Args: 1, Summary: "show one monitoring dashboard",
			Run: runMonitorDashboardGet, Scope: "read", Output: "single"},
		{Path: []string{"monitor", "dashboard", "create"}, Summary: "create a monitoring dashboard from a JSON file",
			Flags: []cli.FlagDef{
				{Name: "file", Kind: cli.FlagString, Required: true, Summary: "dashboard JSON file (- for stdin)"},
			},
			Run: runMonitorDashboardCreate, Scope: "write", Output: "single"},
		{Path: []string{"monitor", "dashboard", "update"}, Args: 1, Summary: "update a monitoring dashboard from a JSON file",
			Flags: []cli.FlagDef{
				{Name: "file", Kind: cli.FlagString, Required: true, Summary: "dashboard JSON file (- for stdin)"},
			},
			Run: runMonitorDashboardUpdate, Scope: "write", Output: "single"},
		{Path: []string{"monitor", "dashboard", "delete"}, Args: 1, Summary: "delete a monitoring dashboard",
			Run: runMonitorDashboardDelete, Scope: "destructive", Destructive: true, Output: "none"},

		// --- alerting ---
		{Path: []string{"alert", "summary"}, Summary: "show live alert counts and rule summary",
			Run: runAlertSummary, Scope: "read", Output: "single"},
		{Path: []string{"alert", "preset", "list"}, Summary: "list built-in alert rule presets",
			Run: runAlertPresetList, Scope: "read", Output: "list"},
		{Path: []string{"alert", "rule", "list"}, Summary: "list alert rules",
			Flags: []cli.FlagDef{
				{Name: "scope-kind", Kind: cli.FlagString, Summary: "filter by scope: machine, cluster, environment, app or system"},
				{Name: "scope-id", Kind: cli.FlagString, Summary: "filter by target object id"},
				{Name: "builtin", Kind: cli.FlagString, Summary: "filter by source: builtin or custom"},
				{Name: "severity", Kind: cli.FlagString, Summary: "filter by severity: critical, warning or info"},
				{Name: "enabled", Kind: cli.FlagString, Summary: "filter by enabled state: true or false"},
				{Name: "q", Kind: cli.FlagString, Summary: "search substring in rule name or metric"},
			},
			Run: runAlertRuleList, Scope: "read", Output: "list"},
		{Path: []string{"alert", "rule", "get"}, Args: 1, Summary: "show one alert rule",
			Run: runAlertRuleGet, Scope: "read", Output: "single"},
		{Path: []string{"alert", "rule", "create"}, Summary: "create a custom alert rule",
			Flags:      alertRuleFlags(),
			Repeatable: []string{"matcher", "label", "annotation"},
			Run:        runAlertRuleCreate, Scope: "write", Output: "single"},
		{Path: []string{"alert", "rule", "update"}, Args: 1, Summary: "update an existing alert rule",
			Flags:      alertRuleFlags(),
			Repeatable: []string{"matcher", "label", "annotation"},
			Run:        runAlertRuleUpdate, Scope: "write", Output: "single"},
		{Path: []string{"alert", "rule", "toggle"}, Args: 1, Summary: "enable or disable an alert rule",
			Flags: []cli.FlagDef{
				{Name: "enable", Kind: cli.FlagBool, Summary: "enable the alert rule"},
				{Name: "disable", Kind: cli.FlagBool, Summary: "disable the alert rule"},
			},
			Run: runAlertRuleToggle, Scope: "write", Output: "single"},
		{Path: []string{"alert", "rule", "reset"}, Args: 1, Summary: "reset a built-in alert rule to catalog defaults",
			Run: runAlertRuleReset, Scope: "write", Output: "single"},
		{Path: []string{"alert", "rule", "delete"}, Args: 1, Summary: "delete a custom alert rule",
			Run: runAlertRuleDelete, Scope: "destructive", Destructive: true, Output: "none"},
		{Path: []string{"alert", "rule", "preview"}, Summary: "preview live alert rule evaluation against recent metrics",
			Flags:      alertRuleFlags(),
			Repeatable: []string{"matcher", "label", "annotation"},
			Run:        runAlertRulePreview, Scope: "read", Output: "single"},
		{Path: []string{"alert", "event", "list"}, Summary: "list alert events",
			Flags: []cli.FlagDef{
				{Name: "status", Kind: cli.FlagString, Summary: "active, history, all, firing, acknowledged, resolved or closed"},
				{Name: "severity", Kind: cli.FlagString, Summary: "critical, warning or info"},
				{Name: "scope-kind", Kind: cli.FlagString, Summary: "machine, cluster, environment, app or system"},
				{Name: "scope-id", Kind: cli.FlagString, Summary: "filter by target object id"},
				{Name: "rule", Kind: cli.FlagString, Summary: "filter by alert rule id"},
				{Name: "q", Kind: cli.FlagString, Summary: "search substring in rule or target name"},
				{Name: "limit", Kind: cli.FlagInt, Summary: "max events to return"},
			},
			Run: runAlertEventList, Scope: "read", Output: "list"},
		{Path: []string{"alert", "event", "get"}, Args: 1, Summary: "show one alert event with timeline and deliveries",
			Run: runAlertEventGet, Scope: "read", Output: "single"},
		{Path: []string{"alert", "event", "metrics"}, Args: 1, Summary: "show metric drilldown series around an alert event",
			Flags: []cli.FlagDef{
				{Name: "pad-minutes", Kind: cli.FlagInt, Summary: "minutes before and after the event window (default 30)"},
			},
			Run: runAlertEventMetrics, Scope: "read", Output: "single"},
		{Path: []string{"alert", "event", "ack"}, Args: 1, Summary: "acknowledge a firing alert event",
			Flags: []cli.FlagDef{{Name: "note", Kind: cli.FlagString, Summary: "optional acknowledgement note"}},
			Run:   runAlertEventAction("ack", false), Scope: "write", Output: "single"},
		{Path: []string{"alert", "event", "unack"}, Args: 1, Summary: "return an acknowledged alert event to firing",
			Flags: []cli.FlagDef{{Name: "note", Kind: cli.FlagString, Summary: "optional note"}},
			Run:   runAlertEventAction("unack", false), Scope: "write", Output: "single"},
		{Path: []string{"alert", "event", "resolve"}, Args: 1, Summary: "manually resolve an alert event",
			Flags: []cli.FlagDef{{Name: "note", Kind: cli.FlagString, Summary: "optional resolution note"}},
			Run:   runAlertEventAction("resolve", false), Scope: "write", Output: "single"},
		{Path: []string{"alert", "event", "close"}, Args: 1, Summary: "close an alert event",
			Flags: []cli.FlagDef{{Name: "note", Kind: cli.FlagString, Summary: "optional close note"}},
			Run:   runAlertEventAction("close", false), Scope: "write", Output: "single"},
		{Path: []string{"alert", "event", "comment"}, Args: 1, Summary: "post a timeline comment on an alert event",
			Flags: []cli.FlagDef{{Name: "note", Kind: cli.FlagString, Required: true, Summary: "comment text"}},
			Run:   runAlertEventAction("comment", true), Scope: "write", Output: "single"},
		{Path: []string{"alert", "silence", "list"}, Summary: "list alert silences",
			Flags: []cli.FlagDef{{Name: "active", Kind: cli.FlagBool, Summary: "only show currently active silences"}},
			Run:   runAlertSilenceList, Scope: "read", Output: "list"},
		{Path: []string{"alert", "silence", "create"}, Summary: "create a temporary alert silence",
			Flags: []cli.FlagDef{
				{Name: "file", Kind: cli.FlagString, Summary: "JSON payload file (- for stdin); overrides individual flags"},
				{Name: "name", Kind: cli.FlagString, Summary: "silence display name"},
				{Name: "comment", Kind: cli.FlagString, Summary: "reason for silencing"},
				{Name: "scope-kind", Kind: cli.FlagString, Summary: "machine, cluster, environment, app or system"},
				{Name: "scope-id", Kind: cli.FlagString, Summary: "target object id"},
				{Name: "rule", Kind: cli.FlagString, Summary: "alert rule id"},
				{Name: "event", Kind: cli.FlagString, Summary: "alert event id to silence"},
				{Name: "severity", Kind: cli.FlagString, Summary: "critical, warning or info"},
				{Name: "matcher", Kind: cli.FlagString, Summary: "repeatable label matcher"},
				{Name: "duration-minutes", Kind: cli.FlagInt, Summary: "duration in minutes (default 60)"},
				{Name: "starts-at", Kind: cli.FlagString, Summary: "start timestamp (RFC3339)"},
				{Name: "ends-at", Kind: cli.FlagString, Summary: "end timestamp (RFC3339)"},
			},
			Repeatable: []string{"matcher"},
			Run:        runAlertSilenceCreate, Scope: "write", Output: "single"},
		{Path: []string{"alert", "silence", "delete"}, Args: 1, Summary: "expire an alert silence immediately",
			Run: runAlertSilenceDelete, Scope: "destructive", Destructive: true, Output: "none"},
		{Path: []string{"alert", "subscription", "list"}, Summary: "list your alert subscriptions",
			Run: runAlertSubscriptionList, Scope: "read", Output: "list"},
		{Path: []string{"alert", "subscription", "save"}, Summary: "create or update an alert subscription",
			Flags: []cli.FlagDef{
				{Name: "file", Kind: cli.FlagString, Summary: "JSON payload file (- for stdin)"},
				{Name: "target-type", Kind: cli.FlagString, Summary: "rule, object or scope"},
				{Name: "scope-kind", Kind: cli.FlagString, Summary: "machine, cluster, environment, app or system"},
				{Name: "scope-id", Kind: cli.FlagString, Summary: "target object id (for target-type=object)"},
				{Name: "rule", Kind: cli.FlagString, Summary: "alert rule id (for target-type=rule)"},
				{Name: "severities", Kind: cli.FlagString, Summary: "comma list: critical,warning,info"},
				{Name: "channels", Kind: cli.FlagString, Summary: "comma list of alert channel ids"},
				{Name: "enable", Kind: cli.FlagBool, Summary: "enable the subscription"},
				{Name: "disable", Kind: cli.FlagBool, Summary: "disable the subscription"},
			},
			Run: runAlertSubscriptionSave, Scope: "write", Output: "single"},
		{Path: []string{"alert", "subscription", "batch"}, Summary: "batch subscribe or unsubscribe alerts from a JSON file",
			Flags: []cli.FlagDef{{Name: "file", Kind: cli.FlagString, Required: true, Summary: "batch payload JSON file (- for stdin)"}},
			Run:   runAlertSubscriptionBatch, Scope: "write", Output: "single"},
		{Path: []string{"alert", "subscription", "delete"}, Args: 1, Summary: "delete an alert subscription",
			Run: runAlertSubscriptionDelete, Scope: "destructive", Destructive: true, Output: "none"},
		{Path: []string{"alert", "channel", "list"}, Summary: "list alert notification channels and provider catalog",
			Run: runAlertChannelList, Scope: "read", Output: "single"},
		{Path: []string{"alert", "channel", "update"}, Args: 1, Summary: "update an alert notification channel",
			Flags: []cli.FlagDef{
				{Name: "file", Kind: cli.FlagString, Summary: "JSON payload file (- for stdin)"},
				{Name: "name", Kind: cli.FlagString, Summary: "channel display name"},
				{Name: "config-file", Kind: cli.FlagString, Summary: "channel config JSON file (- for stdin)"},
				{Name: "enable", Kind: cli.FlagBool, Summary: "enable the channel"},
				{Name: "disable", Kind: cli.FlagBool, Summary: "disable the channel"},
			},
			Run: runAlertChannelUpdate, Scope: "write", Output: "single"},

		// --- autonomous ops ---
		{Path: []string{"ops", "overview"}, Summary: "show autonomous ops overview and on-duty agents",
			Run: runOpsOverview, Scope: "read", Output: "single"},
		{Path: []string{"ops", "assignment", "list"}, Summary: "list responsible-agent assignments",
			Flags: []cli.FlagDef{
				{Name: "object-kind", Kind: cli.FlagString, Summary: "filter by object kind: machine, cluster, environment, app or project"},
				{Name: "object-id", Kind: cli.FlagString, Summary: "filter by object id"},
				{Name: "agent", Kind: cli.FlagString, Summary: "filter by agent id"},
			},
			Run: runOpsAssignmentList, Scope: "read", Output: "list"},
		{Path: []string{"ops", "assignment", "set"}, Summary: "assign or update a responsible agent for an object (interactive session only)",
			Flags: []cli.FlagDef{
				{Name: "file", Kind: cli.FlagString, Summary: "JSON payload file (- for stdin)"},
				{Name: "object-kind", Kind: cli.FlagString, Summary: "machine, cluster, environment, app or project"},
				{Name: "object-id", Kind: cli.FlagString, Summary: "target object id"},
				{Name: "agent", Kind: cli.FlagString, Summary: "responsible agent id"},
				{Name: "autonomy", Kind: cli.FlagString, Summary: "auto or observe"},
				{Name: "severities", Kind: cli.FlagString, Summary: "comma list: critical,warning,info"},
				{Name: "cooldown", Kind: cli.FlagInt, Summary: "cooldown seconds between autonomous incidents"},
				{Name: "notify", Kind: cli.FlagBool, Summary: "notify on autonomous actions"},
				{Name: "no-notify", Kind: cli.FlagBool, Summary: "do not notify on standalone autonomous actions"},
				{Name: "note", Kind: cli.FlagString, Summary: "runbook or guardrail note"},
			},
			Run: runOpsAssignmentSet, Scope: "write", Output: "single"},
		{Path: []string{"ops", "assignment", "delete"}, Args: 2, Summary: "remove a responsible-agent assignment (interactive session only)",
			Run: runOpsAssignmentDelete, Scope: "destructive", Destructive: true, Output: "none"},
		{Path: []string{"ops", "object", "get"}, Args: 2, Summary: "show effective responsible agent, incidents and actions for an object",
			Run: runOpsObjectGet, Scope: "read", Output: "single"},
		{Path: []string{"ops", "patrol"}, Args: 2, Summary: "trigger an on-demand patrol on an object (interactive session only)",
			Flags: []cli.FlagDef{{Name: "note", Kind: cli.FlagString, Summary: "focus note for the patrol"}},
			Run:   runOpsPatrol, Scope: "write", Output: "single"},
		{Path: []string{"ops", "dispatch"}, Args: 1, Summary: "dispatch an alert event to its responsible agent (interactive session only)",
			Run: runOpsDispatch, Scope: "write", Output: "single"},
		{Path: []string{"ops", "incident", "list"}, Summary: "list autonomous ops incidents",
			Flags: []cli.FlagDef{
				{Name: "object-kind", Kind: cli.FlagString, Summary: "filter by object kind"},
				{Name: "object-id", Kind: cli.FlagString, Summary: "filter by object id"},
				{Name: "agent", Kind: cli.FlagString, Summary: "filter by agent id"},
				{Name: "event", Kind: cli.FlagString, Summary: "filter by alert event id"},
				{Name: "state", Kind: cli.FlagString, Summary: "filter by incident state"},
				{Name: "limit", Kind: cli.FlagInt, Summary: "max incidents to return"},
			},
			Run: runOpsIncidentList, Scope: "read", Output: "list"},
		{Path: []string{"ops", "incident", "get"}, Args: 1, Summary: "show one autonomous ops incident with recorded actions",
			Run: runOpsIncidentGet, Scope: "read", Output: "single"},
		{Path: []string{"ops", "action", "list"}, Summary: "list audited autonomous agent platform actions",
			Flags: []cli.FlagDef{
				{Name: "agent", Kind: cli.FlagString, Summary: "filter by agent id"},
				{Name: "object-kind", Kind: cli.FlagString, Summary: "filter by object kind"},
				{Name: "object-id", Kind: cli.FlagString, Summary: "filter by object id"},
				{Name: "incident", Kind: cli.FlagString, Summary: "filter by incident id"},
				{Name: "auth-mode", Kind: cli.FlagString, Summary: "pregranted or elevated"},
				{Name: "outcome", Kind: cli.FlagString, Summary: "succeeded, failed, denied or awaiting_approval"},
				{Name: "limit", Kind: cli.FlagInt, Summary: "max actions to return"},
			},
			Run: runOpsActionList, Scope: "read", Output: "list"},

		// --- stats (existing commands) ---
		{Path: []string{"stats", "overview"}, Summary: "show aggregated runs, tokens, releases and resources",
			Flags: append(statsWindowFlags(), statsFilterFlags()...),
			Run:   runStatsOverview, Scope: "read", Output: "single"},
		{Path: []string{"stats", "timeseries"}, Summary: "read the time series for the selected window",
			Flags: append(statsWindowFlags(), statsFilterFlags()...),
			Run:   runStatsTimeSeries, Scope: "read", Output: "single"},
		{Path: []string{"stats", "breakdown"}, Summary: "read the breakdown by dimension",
			Flags: append(statsWindowFlags(), statsFilterFlags()...),
			Run:   runStatsBreakdown, Scope: "read", Output: "single"},
		{Path: []string{"stats", "runs"}, Summary: "read the raw run rows with cursor paging",
			Flags: append(statsWindowFlags(), statsFilterFlags()...),
			Run:   runStatsRuns, Scope: "read", Output: "list"},
		{Path: []string{"stats", "releases"}, Summary: "read the raw release rows with cursor paging",
			Flags: append(statsWindowFlags(), statsFilterFlags()...),
			Run:   runStatsReleases, Scope: "read", Output: "list"},
		{Path: []string{"stats", "quotas"}, Summary: "show workspace quota usage and limits",
			Run: runStatsQuotas, Scope: "read", Output: "single"},
		{Path: []string{"stats", "export"}, Summary: "export CSV with declared language and timezone",
			Flags: append(append(statsWindowFlags(), statsFilterFlags()...),
				cli.FlagDef{Name: "dataset", Kind: cli.FlagString, Required: true, Summary: "runs, releases, timeseries or breakdown"},
				cli.FlagDef{Name: "format", Kind: cli.FlagString, Default: "csv", Summary: "export format (csv)"},
				cli.FlagDef{Name: "out", Kind: cli.FlagString, Default: "-", Summary: "output path (- for stdout)"},
			),
			Run: runStatsExport, Scope: "read", Output: "single"},

		// --- workspaces, members and invitations ---
		{Path: []string{"workspace", "get"}, Summary: "show one workspace",
			Run: runWorkspaceGet, Scope: "read", Output: "single"},
		{Path: []string{"workspace", "create"}, Summary: "create a workspace (creator becomes superadmin)",
			Flags: []cli.FlagDef{{Name: "name", Kind: cli.FlagString, Required: true, Summary: "workspace name"}},
			Run:   runWorkspaceCreate, Scope: "write", Output: "single"},
		{Path: []string{"workspace", "update"}, Summary: "update workspace name or settings",
			Flags: []cli.FlagDef{
				{Name: "name", Kind: cli.FlagString, Summary: "new workspace name"},
				{Name: "log-retention-days", Kind: cli.FlagInt, Summary: "unified log retention days (1-90, default 7)"},
			},
			Run: runWorkspaceUpdate, Scope: "write", Output: "single"},
		{Path: []string{"workspace", "deletion-impact"}, Summary: "summarize what deleting the workspace affects",
			Run: runWorkspaceDeletionImpact, Scope: "read", Output: "single"},
		{Path: []string{"workspace", "delete"}, Summary: "request workspace deletion (name confirmation required)",
			Flags: []cli.FlagDef{{Name: "confirm-name", Kind: cli.FlagString, Required: true, Summary: "must equal the workspace name"}},
			Run:   runWorkspaceDelete, Scope: "destructive", Destructive: true, Output: "single"},
		{Path: []string{"workspace", "deletion"}, Summary: "show the latest deletion record",
			Run: runWorkspaceDeletion, Scope: "read", Output: "single"},
		{Path: []string{"workspace", "leave"}, Summary: "leave the workspace (removes your own membership)",
			Run: runWorkspaceLeave, Scope: "destructive", Destructive: true, Output: "single"},
		{Path: []string{"workspace", "links"}, Summary: "list public links saved in the workspace",
			Run: runWorkspaceLinks, Scope: "read", Output: "list"},
		{Path: []string{"repo", "list"}, Summary: "list workspace repositories and cache summaries",
			Run: runRepoList, Scope: "read", Output: "list"},
		{Path: []string{"member", "list"}, Summary: "list workspace members",
			Run: runMemberList, Scope: "read", Output: "list"},
		{Path: []string{"member", "update"}, Args: 1, Summary: "change a member's app authorizations",
			Flags: []cli.FlagDef{
				{Name: "apps", Kind: cli.FlagString, Required: true, Summary: "comma list of app ids, or none to clear"},
			},
			Run: runMemberUpdate, Scope: "write", Output: "single"},
		{Path: []string{"member", "role"}, Args: 1, Summary: "change a member's built-in or custom role",
			Flags: []cli.FlagDef{
				{Name: "role", Kind: cli.FlagString, Required: true, Summary: "member or admin"},
				{Name: "role-id", Kind: cli.FlagString, Summary: "custom role id; omit for a built-in role"},
			},
			Run: runMemberRole, Scope: "write", Output: "single"},
		{Path: []string{"member", "remove"}, Args: 1, Summary: "remove a member from the workspace",
			Run: runMemberRemove, Scope: "destructive", Destructive: true, Output: "none"},
		{Path: []string{"member", "transfer-superadmin"}, Args: 1, Summary: "transfer the superadmin role",
			Run: runMemberTransferSuperAdmin, Scope: "destructive", Destructive: true, Output: "single"},
		{Path: []string{"invitation", "list"}, Summary: "list pending invitations",
			Run: runInvitationList, Scope: "read", Output: "list"},
		{Path: []string{"invitation", "create"}, Summary: "invite someone (accept token shown once)",
			Flags: []cli.FlagDef{
				{Name: "email", Kind: cli.FlagString, Required: true, Summary: "invitee email"},
				{Name: "role", Kind: cli.FlagString, Required: true, Summary: "member or admin"},
				{Name: "role-id", Kind: cli.FlagString, Summary: "custom role id; omit for a built-in role"},
				{Name: "out-file", Kind: cli.FlagString, Summary: "write the accept token to this file with mode 0600"},
			},
			Run: runInvitationCreate, Scope: "write", SecretInput: true, Output: "single"},
		{Path: []string{"role", "list"}, Summary: "list built-in and custom roles",
			Run: runRoleList, Scope: "read", Output: "list"},
		{Path: []string{"role", "create"}, Summary: "create a custom role from permission points",
			Flags: []cli.FlagDef{
				{Name: "name", Kind: cli.FlagString, Required: true, Summary: "role name"},
				{Name: "description", Kind: cli.FlagString, Summary: "role description"},
				{Name: "points", Kind: cli.FlagString, Required: true, Summary: "comma list of permission points"},
			},
			Run: runRoleCreate, Scope: "write", Output: "single"},
		{Path: []string{"role", "update"}, Args: 1, Summary: "replace a custom role",
			Flags: []cli.FlagDef{
				{Name: "name", Kind: cli.FlagString, Required: true, Summary: "role name"},
				{Name: "description", Kind: cli.FlagString, Summary: "role description"},
				{Name: "points", Kind: cli.FlagString, Required: true, Summary: "comma list of permission points"},
			},
			Run: runRoleUpdate, Scope: "write", Output: "single"},
		{Path: []string{"role", "delete"}, Args: 1, Summary: "delete an unused custom role",
			Run: runRoleDelete, Scope: "destructive", Destructive: true, Output: "none"},
		{Path: []string{"invitation", "revoke"}, Args: 1, Summary: "revoke a pending invitation",
			Run: runInvitationRevoke, Scope: "destructive", Destructive: true, Output: "none"},

		// --- connections, fields and skills ---
		{Path: []string{"connection", "list"}, Summary: "list public connections (metadata only)",
			Run: runConnectionList, Scope: "read", Output: "list"},
		{Path: []string{"connection", "get"}, Args: 1, Summary: "show one connection (secret never returned)",
			Run: runConnectionGet, Scope: "read", Output: "single"},
		{Path: []string{"connection", "create"}, Summary: "create a connection (secret is write-only)",
			Flags: []cli.FlagDef{
				{Name: "type", Kind: cli.FlagString, Required: true, Summary: "git, registry, mcp or smtp"},
				{Name: "name", Kind: cli.FlagString, Required: true, Summary: "connection name"},
				{Name: "endpoint", Kind: cli.FlagString, Summary: "endpoint url"},
				{Name: "option", Kind: cli.FlagString, Summary: "repeatable key=value connection config"},
			},
			Repeatable: []string{"option"}, Run: runConnectionCreate, Scope: "secrets", SecretInput: true, Output: "single"},
		{Path: []string{"connection", "update"}, Args: 1, Summary: "update a connection or its secret",
			Flags: []cli.FlagDef{
				{Name: "name", Kind: cli.FlagString, Summary: "connection name"},
				{Name: "endpoint", Kind: cli.FlagString, Summary: "endpoint url"},
				{Name: "option", Kind: cli.FlagString, Summary: "repeatable key=value connection config"},
				{Name: "clear-secret", Kind: cli.FlagBool, Summary: "remove the stored secret"},
			},
			Repeatable: []string{"option"}, Run: runConnectionUpdate, Scope: "secrets", SecretInput: true, Output: "single"},
		{Path: []string{"connection", "delete"}, Args: 1, Summary: "delete a connection and its secret version",
			Run: runConnectionDelete, Scope: "destructive", Destructive: true, Output: "none"},
		{Path: []string{"field", "list"}, Summary: "list extension field definitions",
			Run: runFieldList, Scope: "read", Output: "list"},
		{Path: []string{"field", "create"}, Summary: "define an extension field",
			Flags: []cli.FlagDef{
				{Name: "key", Kind: cli.FlagString, Required: true, Summary: "field key (a-z0-9_)"},
				{Name: "label", Kind: cli.FlagString, Required: true, Summary: "display label"},
				{Name: "type", Kind: cli.FlagString, Required: true, Summary: "text, number, date or select"},
				{Name: "resource-kind", Kind: cli.FlagString, Default: "topic", Summary: "topic, subtopic, app, machine or project"},
				{Name: "required", Kind: cli.FlagBool, Summary: "value is required for the resource"},
				{Name: "options", Kind: cli.FlagString, Summary: "comma list of select options"},
			},
			Run: runFieldCreate, Scope: "write", Output: "single"},
		{Path: []string{"field", "update"}, Args: 1, Summary: "update an extension field definition",
			Flags: []cli.FlagDef{
				{Name: "label", Kind: cli.FlagString, Summary: "display label"},
				{Name: "type", Kind: cli.FlagString, Summary: "text, number, date or select"},
				{Name: "required", Kind: cli.FlagBool, Summary: "value is required for the resource"},
				{Name: "options", Kind: cli.FlagString, Summary: "comma list of select options"},
			},
			Run: runFieldUpdate, Scope: "write", Output: "single"},
		{Path: []string{"field", "delete"}, Args: 1, Summary: "remove an extension field definition",
			Run: runFieldDelete, Scope: "destructive", Destructive: true, Output: "none"},
		{Path: []string{"skill", "list"}, Summary: "list skills",
			Run: runSkillList, Scope: "read", Output: "list"},
		{Path: []string{"skill", "get"}, Args: 1, Summary: "show one skill with its current content",
			Run: runSkillGet, Scope: "read", Output: "single"},
		{Path: []string{"skill", "import"}, Summary: "import a skill from a repository or a machine runtime",
			Flags: []cli.FlagDef{
				{Name: "source", Kind: cli.FlagString, Required: true, Summary: "repo or runtime"},
				{Name: "url", Kind: cli.FlagString, Summary: "GitHub file, directory or raw URL (source=repo)"},
				{Name: "machine", Kind: cli.FlagString, Summary: "machine id (source=runtime)"},
				{Name: "path", Kind: cli.FlagString, Summary: "runtime skill path (source=runtime)"},
				{Name: "on-conflict", Kind: cli.FlagString, Summary: "fail (default), overwrite, rename or skip"},
			},
			Run: runSkillImport, Scope: "write", Output: "single"},
		{Path: []string{"skill", "create"}, Summary: "create a skill from a content file",
			Flags: []cli.FlagDef{
				{Name: "name", Kind: cli.FlagString, Required: true, Summary: "skill name"},
				{Name: "description", Kind: cli.FlagString, Summary: "short description"},
				{Name: "content-file", Kind: cli.FlagString, Required: true, Summary: "file with the skill content (- for stdin)"},
			},
			Run: runSkillCreate, Scope: "write", Output: "single"},
		{Path: []string{"skill", "update"}, Args: 1, Summary: "update a skill (any change creates a new version)",
			Flags: []cli.FlagDef{
				{Name: "name", Kind: cli.FlagString, Summary: "skill name"},
				{Name: "description", Kind: cli.FlagString, Summary: "short description"},
				{Name: "content-file", Kind: cli.FlagString, Summary: "file with the new content (- for stdin)"},
			},
			Run: runSkillUpdate, Scope: "write", Output: "single"},
		{Path: []string{"skill", "delete"}, Args: 1, Summary: "delete a skill",
			Run: runSkillDelete, Scope: "destructive", Destructive: true, Output: "none"},
		{Path: []string{"skill", "check-updates"}, Summary: "check all source-backed skills for upstream updates",
			Run: runSkillCheckUpdates, Scope: "write", Output: "single"},
		{Path: []string{"skill", "check-update"}, Args: 1, Summary: "check one skill against its upstream source for updates",
			Run: runSkillCheckUpdate, Scope: "write", Output: "single"},
		{Path: []string{"skill", "apply-update"}, Args: 1, Summary: "pull the latest upstream content for a skill",
			Run: runSkillApplyUpdate, Scope: "write", Output: "single"},
		{Path: []string{"skill", "link-source"}, Args: 1, Summary: "link or clear the upstream source URL of a skill",
			Flags: []cli.FlagDef{
				{Name: "url", Kind: cli.FlagString, Summary: "upstream repository or raw skill URL (empty clears)"},
				{Name: "allow-custom", Kind: cli.FlagBool, Summary: "allow replacing locally customized content"},
			},
			Run: runSkillLinkSource, Scope: "write", Output: "single"},
		{Path: []string{"model-service", "get"}, Summary: "show the workspace official runtime model service",
			Run: runModelServiceGet, Scope: "read", Output: "single"},
		{Path: []string{"model-service", "set"}, Summary: "configure the workspace official runtime model service",
			Flags: []cli.FlagDef{
				{Name: "file", Kind: cli.FlagString, Required: true, Summary: "model service JSON file (- for stdin)"},
			},
			Run: runModelServiceSet, Scope: "secrets", SecretInput: true, Output: "single"},
		{Path: []string{"model-service", "test"}, Summary: "probe the workspace model service endpoint",
			Flags: []cli.FlagDef{
				{Name: "file", Kind: cli.FlagString, Required: true, Summary: "model service JSON file (- for stdin)"},
			},
			Run: runModelServiceTest, Scope: "secrets", SecretInput: true, Output: "single"},
		{Path: []string{"model-quota", "get"}, Summary: "show official model rolling usage and quota policy",
			Run: runModelQuotaGet, Scope: "read", Output: "single"},
		{Path: []string{"model-quota", "set"}, Summary: "update the official model quota policy",
			Flags: []cli.FlagDef{
				{Name: "file", Kind: cli.FlagString, Required: true, Summary: "model quota JSON file (- for stdin)"},
			},
			Run: runModelQuotaSet, Scope: "write", Output: "single"},

		// --- agents ---
		{Path: []string{"agent", "list"}, Summary: "list visible agents (--visibility/--q filter locally)",
			Flags: []cli.FlagDef{
				{Name: "visibility", Kind: cli.FlagString, Summary: "local filter: public or private"},
				{Name: "q", Kind: cli.FlagString, Summary: "local filter: name contains"},
				{Name: "archived", Kind: cli.FlagBool, Summary: "list archived agents instead of agents in use"},
			},
			Run: runAgentList, Scope: "read", Output: "list"},
		{Path: []string{"agent", "get"}, Args: 1, Summary: "show one agent configuration",
			Run: runAgentGet, Scope: "read", Output: "single"},
		{Path: []string{"agent", "create"}, Summary: "create your agent",
			Flags: []cli.FlagDef{
				{Name: "name", Kind: cli.FlagString, Required: true, Summary: "agent name"},
				{Name: "machine", Kind: cli.FlagString, Required: true, Summary: "machine id that runs this agent"},
				{Name: "tool", Kind: cli.FlagString, Required: true, Summary: "claude-code, codex or pi"},
				{Name: "visibility", Kind: cli.FlagString, Required: true, Summary: "private or public"},
				{Name: "model", Kind: cli.FlagString, Summary: "model id reported by the machine's tool (requires tool capability)"},
				{Name: "thinking-level", Kind: cli.FlagString, Summary: "thinking level supported by the selected model"},
				{Name: "fast-mode", Kind: cli.FlagBool, Summary: "use the model's faster tier when the tool reports one"},
				{Name: "launch-arg", Kind: cli.FlagString, Summary: "repeatable extra CLI argument appended to the tool command"},
				{Name: "role-prompt-file", Kind: cli.FlagString, Summary: "file with the role prompt (- for stdin)"},
				{Name: "work-dir", Kind: cli.FlagString, Summary: "workspace-relative working directory"},
				{Name: "skills", Kind: cli.FlagString, Summary: "comma list of skill ids"},
				{Name: "mcp", Kind: cli.FlagString, Summary: "comma list of MCP connection ids"},
				{Name: "var", Kind: cli.FlagString, Summary: "repeatable KEY=value|@file|-|keep|clear (non-secret)"},
				{Name: "secret-var", Kind: cli.FlagString, Summary: "repeatable KEY=@file|- (write-only secret variable)"},
				{Name: "enable", Kind: cli.FlagBool, Summary: "enable the agent after saving"},
			},
			Repeatable: []string{"launch-arg", "var", "secret-var"}, Run: runAgentCreate,
			Scope: "secrets", SecretInput: true, Output: "single"},
		{Path: []string{"agent", "update"}, Args: 1, Summary: "update an agent configuration (unset fields keep current values)",
			Flags: []cli.FlagDef{
				{Name: "name", Kind: cli.FlagString, Summary: "agent name"},
				{Name: "model", Kind: cli.FlagString, Summary: "model id reported by the machine's tool"},
				{Name: "thinking-level", Kind: cli.FlagString, Summary: "thinking level supported by the selected model"},
				{Name: "fast-mode", Kind: cli.FlagBool, Summary: "use the model's faster tier when the tool reports one"},
				{Name: "launch-arg", Kind: cli.FlagString, Summary: "repeatable extra CLI argument appended to the tool command"},
				{Name: "role-prompt-file", Kind: cli.FlagString, Summary: "file with the role prompt (- for stdin)"},
				{Name: "work-dir", Kind: cli.FlagString, Summary: "workspace-relative working directory"},
				{Name: "skills", Kind: cli.FlagString, Summary: "comma list of skill ids"},
				{Name: "mcp", Kind: cli.FlagString, Summary: "comma list of MCP connection ids"},
				{Name: "var", Kind: cli.FlagString, Summary: "repeatable KEY=value|@file|-|keep|clear (non-secret)"},
				{Name: "secret-var", Kind: cli.FlagString, Summary: "repeatable KEY=@file|- (write-only secret variable)"},
				{Name: "enable", Kind: cli.FlagBool, Summary: "enable the agent"},
				{Name: "disable", Kind: cli.FlagBool, Summary: "disable the agent"},
			},
			Repeatable: []string{"launch-arg", "var", "secret-var"}, Run: runAgentUpdate,
			Scope: "secrets", SecretInput: true, Output: "single"},
		{Path: []string{"agent", "archive"}, Args: 1, Summary: "archive an agent, or restore it with --restore",
			Flags: []cli.FlagDef{
				{Name: "restore", Kind: cli.FlagBool, Summary: "restore an archived agent instead of archiving"},
			},
			Run: runAgentArchive, Scope: "write", Output: "single"},
		{Path: []string{"agent", "permissions"}, Args: 1, Summary: "show or replace your own permission grant on an agent",
			Flags: []cli.FlagDef{
				{Name: "permissions", Kind: cli.FlagString, Summary: "comma list of permission points; omit to read"},
			},
			Run: runAgentPermissions, Scope: "write", Output: "single"},
		{Path: []string{"agent", "versions"}, Args: 1, Summary: "show an agent's config version history",
			Run: runAgentVersions, Scope: "read", Output: "list"},
		{Path: []string{"agent", "duplicate"}, Args: 1, Summary: "duplicate an agent configuration",
			Run: runAgentDuplicate, Scope: "write", Output: "single"},

		// --- work groups and projects ---
		{Path: []string{"work-group", "list"}, Summary: "list work groups",
			Flags: []cli.FlagDef{
				{Name: "archived", Kind: cli.FlagBool, Summary: "list archived work groups instead of groups in use"},
			},
			Run: runWorkGroupList, Scope: "read", Output: "list"},
		{Path: []string{"work-group", "get"}, Args: 1, Summary: "show one work group",
			Run: runWorkGroupGet, Scope: "read", Output: "single"},
		{Path: []string{"work-group", "create"}, Summary: "create a work group",
			Flags: workGroupFlags(true), Run: runWorkGroupCreate, Scope: "write", Output: "single"},
		{Path: []string{"work-group", "update"}, Args: 1, Summary: "replace a work group configuration",
			Flags: workGroupFlags(false), Run: runWorkGroupUpdate, Scope: "write", Output: "single"},
		{Path: []string{"work-group", "delete"}, Args: 1, Summary: "delete a work group",
			Run: runWorkGroupDelete, Scope: "destructive", Destructive: true, Output: "none"},
		{Path: []string{"work-group", "archive"}, Args: 1, Summary: "archive a work group, or restore it with --restore",
			Flags: []cli.FlagDef{
				{Name: "restore", Kind: cli.FlagBool, Summary: "restore an archived work group instead of archiving"},
			},
			Run: runWorkGroupArchive, Scope: "write", Output: "single"},
		{Path: []string{"work-group", "duplicate"}, Args: 1, Summary: "duplicate a work group",
			Run: runWorkGroupDuplicate, Scope: "write", Output: "single"},
		{Path: []string{"project", "list"}, Summary: "list projects",
			Flags: []cli.FlagDef{
				{Name: "archived", Kind: cli.FlagBool, Summary: "list archived projects instead of projects in use"},
			},
			Run: runProjectList, Scope: "read", Output: "list"},
		{Path: []string{"project", "get"}, Args: 1, Summary: "show one project with linked apps and topics",
			Run: runProjectGet, Scope: "read", Output: "single"},
		{Path: []string{"project", "create"}, Summary: "create a project",
			Flags: projectFlags(true), Run: runProjectCreate, Scope: "write", Output: "single"},
		{Path: []string{"project", "update"}, Args: 1, Summary: "update a project",
			Flags: projectFlags(true), Run: runProjectUpdate, Scope: "write", Output: "single"},
		{Path: []string{"project", "delete"}, Args: 1, Summary: "delete a project association",
			Run: runProjectDelete, Scope: "destructive", Destructive: true, Output: "none"},
		{Path: []string{"project", "archive"}, Args: 1, Summary: "archive a project, or restore it with --restore",
			Flags: []cli.FlagDef{
				{Name: "restore", Kind: cli.FlagBool, Summary: "restore an archived project instead of archiving"},
			},
			Run: runProjectArchive, Scope: "write", Output: "single"},
		{Path: []string{"project", "link-app"}, Args: 2, Summary: "link an application to a project",
			Run: runProjectLinkApp, Scope: "write", Output: "single"},
		{Path: []string{"project", "unlink-app"}, Args: 2, Summary: "unlink an application from a project",
			Run: runProjectUnlinkApp, Scope: "destructive", Destructive: true, Output: "single"},

		// --- automations ---
		{Path: []string{"automation", "list"}, Summary: "list automation recipes",
			Flags: []cli.FlagDef{
				{Name: "group", Kind: cli.FlagString, Summary: "only recipes bound to this work group"},
				{Name: "bot", Kind: cli.FlagString, Summary: "only recipes bound to this bot agent id"},
				{Name: "archived", Kind: cli.FlagBool, Summary: "list archived recipes instead of recipes in use"},
			},
			Run: runAutomationList, Scope: "read", Output: "list"},
		{Path: []string{"automation", "get"}, Args: 1, Summary: "show one automation recipe",
			Run: runAutomationGet, Scope: "read", Output: "single"},
		{Path: []string{"automation", "create"}, Summary: "create an automation recipe",
			Flags: automationFlags(), Run: runAutomationCreate, Scope: "write", Output: "single"},
		{Path: []string{"automation", "update"}, Args: 1, Summary: "update an automation recipe (unset fields keep current values)",
			Flags: automationFlags(), Run: runAutomationUpdate, Scope: "write", Output: "single"},
		{Path: []string{"automation", "delete"}, Args: 1, Summary: "delete an automation recipe",
			Run: runAutomationDelete, Scope: "destructive", Destructive: true, Output: "none"},
		{Path: []string{"automation", "archive"}, Args: 1, Summary: "archive an automation recipe, or restore it with --restore",
			Flags: []cli.FlagDef{
				{Name: "restore", Kind: cli.FlagBool, Summary: "restore an archived recipe instead of archiving"},
			},
			Run: runAutomationArchive, Scope: "write", Output: "single"},
		{Path: []string{"automation", "run"}, Args: 1, Summary: "run an automation recipe once",
			Run: runAutomationRun, Scope: "write", Output: "single"},
		{Path: []string{"automation", "runs"}, Args: 1, Summary: "list recent runs of an automation recipe",
			Run: runAutomationRuns, Scope: "read", Output: "list"},
		{Path: []string{"automation", "duplicate"}, Args: 1, Summary: "duplicate an automation recipe",
			Run: runAutomationDuplicate, Scope: "write", Output: "single"},
		{Path: []string{"automation", "run-get"}, Args: 2, Summary: "show one automation recipe run",
			Run: runAutomationRunGet, Scope: "read", Output: "single"},

		// --- bots ---
		{Path: []string{"bot", "get"}, Args: 1, Summary: "show bot configuration and derived status for an agent",
			Run: runBotGet, Scope: "read", Output: "single"},
		{Path: []string{"bot", "enable"}, Args: 1, Summary: "enable always-on bot mode for an agent",
			Flags: botConfigFlags(),
			Run:   runBotEnable, Scope: "write", Output: "single"},
		{Path: []string{"bot", "update"}, Args: 1, Summary: "update bot configuration for an agent",
			Flags: botConfigFlags(),
			Run:   runBotUpdate, Scope: "write", Output: "single"},
		{Path: []string{"bot", "disable"}, Args: 1, Summary: "disable bot mode while preserving home topic, memory and todos",
			Run: runBotDisable, Scope: "write", Output: "single"},
		{Path: []string{"bot", "pause"}, Args: 1, Summary: "pause autonomous bot wakeups",
			Run: runBotPause, Scope: "write", Output: "single"},
		{Path: []string{"bot", "resume"}, Args: 1, Summary: "resume autonomous bot wakeups",
			Run: runBotResume, Scope: "write", Output: "single"},
		{Path: []string{"bot", "wake"}, Args: 1, Summary: "trigger an immediate manual wakeup in the bot home topic",
			Flags: []cli.FlagDef{
				{Name: "prompt", Kind: cli.FlagString, Summary: "inline wake instruction"},
				{Name: "prompt-file", Kind: cli.FlagString, Summary: "file containing wake instruction (- for stdin)"},
				{Name: "slot", Kind: cli.FlagString, Summary: "optional runtime pool slot id override"},
			},
			Run: runBotWake, Scope: "write", Output: "single"},
		{Path: []string{"bot", "wakeups"}, Args: 1, Summary: "list recent bot wakeup records",
			Flags: []cli.FlagDef{
				{Name: "source", Kind: cli.FlagString, Summary: "followup, routine, heartbeat, alert, manual_wake, watcher, webhook, takeover or all"},
				{Name: "status", Kind: cli.FlagString, Summary: "filter by wakeup status"},
			},
			Run: runBotWakeups, Scope: "read", Output: "list"},
		{Path: []string{"bot", "memory", "get"}, Args: 1, Summary: "read the bot persistent MEMORY.md document",
			Run: runBotMemoryGet, Scope: "read", Output: "single"},
		{Path: []string{"bot", "memory", "set"}, Args: 1, Summary: "replace the bot persistent MEMORY.md document",
			Flags: []cli.FlagDef{
				{Name: "content", Kind: cli.FlagString, Summary: "inline Markdown content"},
				{Name: "file", Kind: cli.FlagString, Summary: "file containing Markdown content (- for stdin)"},
			},
			Run: runBotMemorySet, Scope: "write", Output: "single"},
		{Path: []string{"bot", "memory", "append"}, Args: 1, Summary: "append text to the bot persistent MEMORY.md document",
			Flags: []cli.FlagDef{
				{Name: "content", Kind: cli.FlagString, Summary: "inline Markdown text to append"},
				{Name: "file", Kind: cli.FlagString, Summary: "file containing Markdown text to append (- for stdin)"},
			},
			Run: runBotMemoryAppend, Scope: "write", Output: "single"},
		{Path: []string{"bot", "memory", "clear"}, Args: 1, Summary: "clear the bot persistent MEMORY.md document",
			Run: runBotMemoryClear, Scope: "destructive", Destructive: true, Output: "single"},
		{Path: []string{"bot", "memory", "list"}, Args: 1, Summary: "list structured long-term memory entries for a bot",
			Flags: []cli.FlagDef{
				{Name: "kind", Kind: cli.FlagString, Summary: "semantic, episodic, procedural or all"},
				{Name: "status", Kind: cli.FlagString, Summary: "active (default), archived, superseded or all"},
				{Name: "tag", Kind: cli.FlagString, Summary: "filter by tag"},
				{Name: "pinned", Kind: cli.FlagBool, Summary: "show pinned entries only"},
				{Name: "query", Kind: cli.FlagString, Summary: "substring filter across summary and content"},
			},
			Run: runBotMemoryList, Scope: "read", Output: "list"},
		{Path: []string{"bot", "memory", "remember"}, Args: 1, Summary: "store an atomic long-term memory entry for a bot",
			Flags: []cli.FlagDef{
				{Name: "kind", Kind: cli.FlagString, Summary: "semantic (default), episodic, or procedural"},
				{Name: "summary", Kind: cli.FlagString, Required: true, Summary: "concise summary of the memory"},
				{Name: "content", Kind: cli.FlagString, Summary: "detailed memory content"},
				{Name: "content-file", Kind: cli.FlagString, Summary: "file containing memory content (- for stdin)"},
				{Name: "importance", Kind: cli.FlagInt, Summary: "importance rating from 1 to 5 (default 3)"},
				{Name: "tag", Kind: cli.FlagString, Summary: "repeatable tag"},
				{Name: "pin", Kind: cli.FlagBool, Summary: "pin memory so it never decays"},
				{Name: "supersedes", Kind: cli.FlagString, Summary: "existing entry id superseded by this memory"},
			},
			Repeatable: []string{"tag"},
			Run:        runBotMemoryRemember, Scope: "write", Output: "single"},
		{Path: []string{"bot", "memory", "recall"}, Args: 1, Summary: "recall relevant long-term memories using hybrid search, decay, and MMR",
			Flags: []cli.FlagDef{
				{Name: "query", Kind: cli.FlagString, Summary: "natural language recall cue"},
				{Name: "kind", Kind: cli.FlagString, Summary: "semantic, episodic, procedural or all"},
				{Name: "tag", Kind: cli.FlagString, Summary: "repeatable tag filter"},
				{Name: "limit", Kind: cli.FlagInt, Summary: "maximum memories to return (default 8)"},
				{Name: "include-archived", Kind: cli.FlagBool, Summary: "include archived faded memories"},
				{Name: "no-reinforce", Kind: cli.FlagBool, Summary: "do not reinforce recall count or timestamp"},
			},
			Repeatable: []string{"tag"},
			Run:        runBotMemoryRecall, Scope: "read", Output: "single"},
		{Path: []string{"bot", "memory", "update"}, Args: 2, Summary: "update a bot long-term memory entry",
			Flags: []cli.FlagDef{
				{Name: "kind", Kind: cli.FlagString, Summary: "semantic, episodic, or procedural"},
				{Name: "summary", Kind: cli.FlagString, Summary: "updated concise summary"},
				{Name: "content", Kind: cli.FlagString, Summary: "updated detailed content"},
				{Name: "content-file", Kind: cli.FlagString, Summary: "file containing updated content (- for stdin)"},
				{Name: "importance", Kind: cli.FlagInt, Summary: "updated importance rating (1-5)"},
				{Name: "tag", Kind: cli.FlagString, Summary: "replace tags (repeatable)"},
				{Name: "clear-tags", Kind: cli.FlagBool, Summary: "clear all tags"},
				{Name: "pin", Kind: cli.FlagBool, Summary: "pin memory against decay"},
				{Name: "unpin", Kind: cli.FlagBool, Summary: "unpin memory"},
				{Name: "archive", Kind: cli.FlagBool, Summary: "archive memory"},
				{Name: "restore", Kind: cli.FlagBool, Summary: "restore archived memory to active"},
			},
			Repeatable: []string{"tag"},
			Run:        runBotMemoryUpdate, Scope: "write", Output: "single"},
		{Path: []string{"bot", "memory", "forget"}, Args: 2, Summary: "permanently delete a bot long-term memory entry",
			Run: runBotMemoryForget, Scope: "destructive", Destructive: true, Output: "none"},
		{Path: []string{"bot", "memory", "consolidate"}, Args: 1, Summary: "archive faded memories, deduplicate overlaps, and optionally distill episodes",
			Flags: []cli.FlagDef{
				{Name: "distill", Kind: cli.FlagBool, Summary: "distill older episodic entries when helper LLM is configured"},
			},
			Run: runBotMemoryConsolidate, Scope: "write", Output: "single"},
		{Path: []string{"bot", "archive", "list"}, Args: 1, Summary: "list archived bot session summaries",
			Run: runBotArchiveList, Scope: "read", Output: "list"},
		{Path: []string{"bot", "archive", "search"}, Args: 1, Summary: "search archived bot session summaries by keyword",
			Flags: []cli.FlagDef{
				{Name: "query", Kind: cli.FlagString, Required: true, Summary: "keyword query"},
			},
			Run: runBotArchiveSearch, Scope: "read", Output: "list"},
		{Path: []string{"bot", "archive", "messages"}, Args: 1, Summary: "read original messages covered by one archived bot session epoch",
			Flags: []cli.FlagDef{
				{Name: "epoch", Kind: cli.FlagInt, Required: true, Summary: "archived session epoch number"},
				{Name: "tool", Kind: cli.FlagString, Summary: "optional execution tool name when epochs overlap across tools"},
				{Name: "after-sequence", Kind: cli.FlagInt, Summary: "return messages after this sequence within the archive"},
				{Name: "query", Kind: cli.FlagString, Summary: "filter messages containing this text"},
			},
			Run: runBotArchiveMessages, Scope: "read", Output: "list"},
		{Path: []string{"bot", "todo", "list"}, Args: 1, Summary: "list open-work todos for a bot",
			Flags: []cli.FlagDef{
				{Name: "status", Kind: cli.FlagString, Summary: "open, done, cancelled or all"},
			},
			Run: runBotTodoList, Scope: "read", Output: "list"},
		{Path: []string{"bot", "todo", "add"}, Args: 1, Summary: "add an open-work todo for a bot",
			Flags: []cli.FlagDef{
				{Name: "title", Kind: cli.FlagString, Required: true, Summary: "short todo title"},
				{Name: "note", Kind: cli.FlagString, Summary: "optional details"},
				{Name: "due-at", Kind: cli.FlagString, Summary: "optional RFC3339 due time"},
				{Name: "follow-up-at", Kind: cli.FlagString, Summary: "optional RFC3339 follow-up time"},
			},
			Run: runBotTodoAdd, Scope: "write", Output: "single"},
		{Path: []string{"bot", "todo", "done"}, Args: 2, Summary: "mark a bot open-work todo as done",
			Run: runBotTodoDone, Scope: "write", Output: "single"},
		{Path: []string{"bot", "todo", "remove"}, Args: 2, Summary: "remove a bot open-work todo",
			Run: runBotTodoRemove, Scope: "destructive", Destructive: true, Output: "none"},
		{Path: []string{"bot", "followup", "list"}, Args: 1, Summary: "list delayed followup wakeups for a bot",
			Flags: []cli.FlagDef{
				{Name: "status", Kind: cli.FlagString, Summary: "scheduled (default), all, or any wakeup status"},
			},
			Run: runBotFollowupList, Scope: "read", Output: "list"},
		{Path: []string{"bot", "followup", "add"}, Args: 1, Summary: "schedule a delayed one-time followup wakeup for a bot",
			Flags: []cli.FlagDef{
				{Name: "prompt", Kind: cli.FlagString, Summary: "inline wakeup instruction"},
				{Name: "prompt-file", Kind: cli.FlagString, Summary: "file containing wakeup instruction (- for stdin)"},
				{Name: "in", Kind: cli.FlagDuration, Summary: "delay from now (e.g. 20m, 2h)"},
				{Name: "at", Kind: cli.FlagString, Summary: "exact RFC3339 scheduled time"},
				{Name: "todo", Kind: cli.FlagString, Summary: "optional open-work todo id to link"},
				{Name: "slot", Kind: cli.FlagString, Summary: "optional runtime pool slot id override"},
			},
			Run: runBotFollowupAdd, Scope: "write", Output: "single"},
		{Path: []string{"bot", "followup", "cancel"}, Args: 2, Summary: "cancel a scheduled followup wakeup",
			Run: runBotFollowupCancel, Scope: "write", Output: "single"},
		{Path: []string{"bot", "watcher", "list"}, Args: 1, Summary: "list zero-token change watchers for a bot",
			Run: runBotWatcherList, Scope: "read", Output: "list"},
		{Path: []string{"bot", "watcher", "create"}, Args: 1, Summary: "create a zero-token change watcher for a bot",
			Flags: []cli.FlagDef{
				{Name: "name", Kind: cli.FlagString, Required: true, Summary: "short watcher name"},
				{Name: "kind", Kind: cli.FlagString, Required: true, Summary: "http, command or file"},
				{Name: "target", Kind: cli.FlagString, Required: true, Summary: "URL, shell command, or local file path"},
				{Name: "interval", Kind: cli.FlagInt, Summary: "check interval in minutes (5-1440, default 15)"},
				{Name: "prompt", Kind: cli.FlagString, Summary: "inline instruction when a change triggers a wakeup"},
				{Name: "prompt-file", Kind: cli.FlagString, Summary: "file containing instruction (- for stdin)"},
				{Name: "slot", Kind: cli.FlagString, Summary: "optional runtime pool slot id"},
				{Name: "method", Kind: cli.FlagString, Summary: "HTTP method (GET or HEAD)"},
				{Name: "header", Kind: cli.FlagString, Summary: "repeatable HTTP header (Key: Value)"},
				{Name: "cwd", Kind: cli.FlagString, Summary: "working directory for command watcher"},
				{Name: "probe-timeout", Kind: cli.FlagInt, Summary: "probe timeout in seconds"},
				{Name: "keyword", Kind: cli.FlagString, Summary: "repeatable case-insensitive keyword filter"},
				{Name: "field", Kind: cli.FlagString, Summary: "repeatable JSON field filter (path=value or path~=value)"},
				{Name: "disabled", Kind: cli.FlagBool, Summary: "create watcher in disabled state"},
			},
			Repeatable: []string{"header", "keyword", "field"},
			Run:        runBotWatcherCreate, Scope: "write", Output: "single"},
		{Path: []string{"bot", "watcher", "update"}, Args: 2, Summary: "update a bot change watcher",
			Flags: []cli.FlagDef{
				{Name: "name", Kind: cli.FlagString, Summary: "new watcher name"},
				{Name: "target", Kind: cli.FlagString, Summary: "new URL, command, or file path"},
				{Name: "interval", Kind: cli.FlagInt, Summary: "new check interval in minutes (5-1440)"},
				{Name: "prompt", Kind: cli.FlagString, Summary: "inline instruction"},
				{Name: "prompt-file", Kind: cli.FlagString, Summary: "file containing instruction (- for stdin)"},
				{Name: "slot", Kind: cli.FlagString, Summary: "runtime pool slot id (empty clears)"},
				{Name: "method", Kind: cli.FlagString, Summary: "HTTP method (GET or HEAD)"},
				{Name: "header", Kind: cli.FlagString, Summary: "repeatable HTTP header (Key: Value)"},
				{Name: "cwd", Kind: cli.FlagString, Summary: "working directory for command watcher"},
				{Name: "probe-timeout", Kind: cli.FlagInt, Summary: "probe timeout in seconds"},
				{Name: "keyword", Kind: cli.FlagString, Summary: "repeatable keyword filter (replaces list)"},
				{Name: "clear-keywords", Kind: cli.FlagBool, Summary: "clear all keyword filters"},
				{Name: "field", Kind: cli.FlagString, Summary: "repeatable JSON field filter (path=value or path~=value)"},
				{Name: "clear-fields", Kind: cli.FlagBool, Summary: "clear all JSON field filters"},
				{Name: "enable", Kind: cli.FlagBool, Summary: "enable the watcher"},
				{Name: "disable", Kind: cli.FlagBool, Summary: "disable the watcher"},
			},
			Repeatable: []string{"header", "keyword", "field"},
			Run:        runBotWatcherUpdate, Scope: "write", Output: "single"},
		{Path: []string{"bot", "watcher", "delete"}, Args: 2, Summary: "delete a bot change watcher",
			Run: runBotWatcherDelete, Scope: "destructive", Destructive: true, Output: "none"},
		{Path: []string{"bot", "watcher", "run"}, Args: 2, Summary: "run a bot change watcher check immediately",
			Run: runBotWatcherRun, Scope: "write", Output: "single"},
		{Path: []string{"bot", "webhook", "list"}, Args: 1, Summary: "list signed inbound webhooks for a bot",
			Run: runBotWebhookList, Scope: "read", Output: "list"},
		{Path: []string{"bot", "webhook", "create"}, Args: 1, Summary: "create a signed inbound webhook (returns whsec_ secret once)",
			Flags: []cli.FlagDef{
				{Name: "name", Kind: cli.FlagString, Required: true, Summary: "short webhook name"},
				{Name: "event", Kind: cli.FlagString, Summary: "repeatable allowed event type"},
				{Name: "keyword", Kind: cli.FlagString, Summary: "repeatable case-insensitive keyword filter"},
				{Name: "field", Kind: cli.FlagString, Summary: "repeatable JSON field filter (path=value or path~=value)"},
				{Name: "prompt", Kind: cli.FlagString, Summary: "inline instruction when a delivery triggers a wakeup"},
				{Name: "prompt-file", Kind: cli.FlagString, Summary: "file containing instruction (- for stdin)"},
				{Name: "slot", Kind: cli.FlagString, Summary: "optional runtime pool slot id"},
				{Name: "disabled", Kind: cli.FlagBool, Summary: "create webhook in disabled state"},
			},
			Repeatable: []string{"event", "keyword", "field"},
			Run:        runBotWebhookCreate, Scope: "secrets", Output: "single"},
		{Path: []string{"bot", "webhook", "update"}, Args: 2, Summary: "update a bot inbound webhook",
			Flags: []cli.FlagDef{
				{Name: "name", Kind: cli.FlagString, Summary: "new webhook name"},
				{Name: "event", Kind: cli.FlagString, Summary: "repeatable allowed event type (replaces list)"},
				{Name: "clear-events", Kind: cli.FlagBool, Summary: "clear event type whitelist"},
				{Name: "keyword", Kind: cli.FlagString, Summary: "repeatable keyword filter (replaces list)"},
				{Name: "clear-keywords", Kind: cli.FlagBool, Summary: "clear all keyword filters"},
				{Name: "field", Kind: cli.FlagString, Summary: "repeatable JSON field filter (path=value or path~=value)"},
				{Name: "clear-fields", Kind: cli.FlagBool, Summary: "clear all JSON field filters"},
				{Name: "prompt", Kind: cli.FlagString, Summary: "inline instruction"},
				{Name: "prompt-file", Kind: cli.FlagString, Summary: "file containing instruction (- for stdin)"},
				{Name: "slot", Kind: cli.FlagString, Summary: "runtime pool slot id (empty clears)"},
				{Name: "enable", Kind: cli.FlagBool, Summary: "enable the webhook"},
				{Name: "disable", Kind: cli.FlagBool, Summary: "disable the webhook"},
			},
			Repeatable: []string{"event", "keyword", "field"},
			Run:        runBotWebhookUpdate, Scope: "write", Output: "single"},
		{Path: []string{"bot", "webhook", "rotate-secret"}, Args: 2, Summary: "rotate a bot webhook signing secret (returns new whsec_ once)",
			Run: runBotWebhookRotateSecret, Scope: "secrets", Destructive: true, Output: "single"},
		{Path: []string{"bot", "webhook", "test"}, Args: 2, Summary: "send a signed synthetic test event to a bot webhook",
			Flags: []cli.FlagDef{
				{Name: "event", Kind: cli.FlagString, Summary: "optional event type override"},
				{Name: "payload", Kind: cli.FlagString, Summary: "optional inline JSON payload"},
				{Name: "payload-file", Kind: cli.FlagString, Summary: "optional file containing JSON payload (- for stdin)"},
			},
			Run: runBotWebhookTest, Scope: "write", Output: "single"},
		{Path: []string{"bot", "webhook", "delete"}, Args: 2, Summary: "delete a bot inbound webhook and clear its secret",
			Run: runBotWebhookDelete, Scope: "destructive", Destructive: true, Output: "none"},
		{Path: []string{"bot", "takeover", "list"}, Args: 1, Summary: "list human takeover requests for a bot",
			Flags: []cli.FlagDef{
				{Name: "agent", Kind: cli.FlagString, Summary: "target bot agent id (defaults to self in agent runs)"},
				{Name: "status", Kind: cli.FlagString, Summary: "active, pending, in_control, completed, skipped, expired, cancelled or all"},
			},
			Run: runBotTakeoverList, Scope: "read", Output: "list"},
		{Path: []string{"bot", "takeover", "request"}, Args: 1, Summary: "request non-blocking human takeover in the bot home topic",
			Flags: []cli.FlagDef{
				{Name: "agent", Kind: cli.FlagString, Summary: "target bot agent id (defaults to self in agent runs)"},
				{Name: "reason", Kind: cli.FlagString, Required: true, Summary: "clear summary of what the human needs to complete"},
				{Name: "url", Kind: cli.FlagString, Summary: "optional target http/https URL requiring human action"},
				{Name: "session", Kind: cli.FlagString, Summary: "optional agent-browser session name (defaults to the bot session)"},
				{Name: "expires-in", Kind: cli.FlagDuration, Summary: "optional expiry duration (1m-168h, default 24h)"},
			},
			Run: runBotTakeoverRequest, Scope: "write", Output: "single"},
		{Path: []string{"bot", "takeover", "start"}, Args: 2, Summary: "acquire exclusive human control for a pending bot takeover",
			Run: runBotTakeoverStart, Scope: "write", Output: "single"},
		{Path: []string{"bot", "takeover", "release"}, Args: 2, Summary: "release exclusive human control back to pending",
			Run: runBotTakeoverRelease, Scope: "write", Output: "single"},
		{Path: []string{"bot", "takeover", "complete"}, Args: 2, Summary: "mark a bot takeover completed and queue resume wakeup",
			Flags: []cli.FlagDef{
				{Name: "note", Kind: cli.FlagString, Summary: "optional note passed back to the bot"},
			},
			Run: runBotTakeoverComplete, Scope: "write", Output: "single"},
		{Path: []string{"bot", "takeover", "skip"}, Args: 2, Summary: "skip a bot takeover and queue resume wakeup",
			Flags: []cli.FlagDef{
				{Name: "note", Kind: cli.FlagString, Summary: "optional explanation passed back to the bot"},
			},
			Run: runBotTakeoverSkip, Scope: "write", Output: "single"},
		{Path: []string{"bot", "takeover", "cancel"}, Args: 2, Summary: "cancel a pending bot takeover without resuming",
			Flags: []cli.FlagDef{
				{Name: "agent", Kind: cli.FlagString, Summary: "target bot agent id when omitting positional agent"},
				{Name: "note", Kind: cli.FlagString, Summary: "optional cancellation note"},
			},
			Run: runBotTakeoverCancel, Scope: "write", Output: "single"},

		// --- topics, messages, subtopics, conclusions and work items ---
		{Path: []string{"topic", "list"}, Summary: "list visible topics",
			Flags: []cli.FlagDef{
				{Name: "q", Kind: cli.FlagString, Summary: "search text"},
				{Name: "kind", Kind: cli.FlagString, Summary: "standard (default), bot_home or all"},
				{Name: "status", Kind: cli.FlagString, Summary: "todo, in_progress, awaiting_feedback, done or cancelled"},
				{Name: "project", Kind: cli.FlagString, Summary: "project id"},
				{Name: "participant", Kind: cli.FlagString, Summary: "participant id"},
				{Name: "parent", Kind: cli.FlagString, Summary: "parent topic id (list subtopics)"},
			},
			Run: runTopicList, Scope: "read", Output: "list"},
		{Path: []string{"topic", "get"}, Args: 1, Summary: "show one topic",
			Run: runTopicGet, Scope: "read", Output: "single"},
		{Path: []string{"topic", "create"}, Summary: "create a topic with its first message",
			Flags: []cli.FlagDef{
				{Name: "title", Kind: cli.FlagString, Summary: "topic title (generated from the first message when omitted)"},
				{Name: "body-file", Kind: cli.FlagString, Required: true, Summary: "file with the first message body (- for stdin)"},
				{Name: "body-format", Kind: cli.FlagString, Summary: "markdown, code or attachment_only (default markdown)"},
				{Name: "visibility", Kind: cli.FlagString, Required: true, Summary: "public or private"},
				{Name: "mode", Kind: cli.FlagString, Required: true, Summary: "directed or free"},
				{Name: "owner", Kind: cli.FlagString, Summary: "user:<id> or agent:<id>"},
				{Name: "participant", Kind: cli.FlagString, Summary: "repeatable user:<id> or agent:<id>"},
				{Name: "mention", Kind: cli.FlagString, Summary: "repeatable mention (user id or agent id)"},
				{Name: "project", Kind: cli.FlagString, Summary: "project id"},
				{Name: "group", Kind: cli.FlagString, Summary: "work group id"},
				{Name: "field", Kind: cli.FlagString, Summary: "repeatable key=value extension field"},
			},
			Repeatable: []string{"participant", "field", "mention"},
			Run:        runTopicCreate, Scope: "write", Output: "single"},
		{Path: []string{"topic", "update"}, Args: 1, Summary: "update topic status, people, visibility or fields",
			Flags: []cli.FlagDef{
				{Name: "title", Kind: cli.FlagString, Summary: "topic title"},
				{Name: "status", Kind: cli.FlagString, Summary: "todo, in_progress, awaiting_feedback, done or cancelled"},
				{Name: "mode", Kind: cli.FlagString, Summary: "directed or free"},
				{Name: "visibility", Kind: cli.FlagString, Summary: "public or private"},
				{Name: "owner", Kind: cli.FlagString, Summary: "user:<id> or agent:<id>"},
				{Name: "participant", Kind: cli.FlagString, Summary: "repeatable participant; replaces the full list"},
				{Name: "project", Kind: cli.FlagString, Summary: "project id, or none to clear"},
				{Name: "field", Kind: cli.FlagString, Summary: "repeatable key=value extension field"},
			},
			Repeatable: []string{"participant", "field"},
			Run:        runTopicUpdate, Scope: "write", Output: "single"},
		{Path: []string{"topic", "message", "list"}, Args: 1, Summary: "read topic messages (--latest for the newest window)",
			Flags: []cli.FlagDef{
				{Name: "after-sequence", Kind: cli.FlagInt, Summary: "return messages after this sequence"},
				{Name: "to-sequence", Kind: cli.FlagInt, Summary: "return messages up to and including this sequence"},
				{Name: "query", Kind: cli.FlagString, Summary: "filter messages containing this text"},
				{Name: "latest", Kind: cli.FlagInt, Summary: "return the newest N messages using the topic watermark"},
			},
			Run: runMessageList, Scope: "read", Output: "list"},
		{Path: []string{"topic", "attachments"}, Args: 1, Summary: "list attachments of a topic",
			Run: runTopicAttachments, Scope: "read", Output: "list"},
		{Path: []string{"topic", "resources"}, Args: 1, Summary: "list workspace resources referenced in a topic",
			Run: runTopicResources, Scope: "read", Output: "single"},
		{Path: []string{"topic", "handoff"}, Args: 1, Summary: "hand off work using the work group routing rules",
			Flags: []cli.FlagDef{
				{Name: "from", Kind: cli.FlagString, Summary: "source agent id (defaults to the run's agent)"},
				{Name: "to", Kind: cli.FlagString, Summary: "target agent id; only for a choose rule"},
				{Name: "outcome", Kind: cli.FlagString, Summary: "declared handoff outcome"},
				{Name: "note", Kind: cli.FlagString, Summary: "handoff note"},
				{Name: "note-file", Kind: cli.FlagString, Summary: "file with the handoff note (- for stdin)"},
				{Name: "source-run", Kind: cli.FlagString, Summary: "run that produced the work (defaults to the current run)"},
				{Name: "dedupe-key", Kind: cli.FlagString, Summary: "idempotency key for retries"},
			},
			Run: runTopicHandoff, Scope: "write", Output: "single"},
		{Path: []string{"topic", "message", "post"}, Args: 1, Summary: "post a message (optionally with attachments)",
			Flags: []cli.FlagDef{
				{Name: "body-file", Kind: cli.FlagString, Required: true, Summary: "file with the message body (- for stdin)"},
				{Name: "body-format", Kind: cli.FlagString, Summary: "markdown, code or attachment_only (default markdown)"},
				{Name: "mention", Kind: cli.FlagString, Summary: "repeatable mention (user id or agent id)"},
				{Name: "attach", Kind: cli.FlagString, Summary: "repeatable local file to upload and attach"},
				{Name: "client-message-id", Kind: cli.FlagString, Summary: "client idempotency id for cross-key retries"},
			},
			Repeatable: []string{"mention", "attach"},
			Run:        runMessagePost, Scope: "write", Output: "single"},
		{Path: []string{"topic", "round", "end"}, Args: 1, Summary: "end the current round of automatic replies",
			Flags: []cli.FlagDef{{Name: "round", Kind: cli.FlagString, Summary: "round id (default: the open round)"}},
			Run:   runRoundEnd, Scope: "write", Output: "single"},
		{Path: []string{"topic", "cancel"}, Args: 1, Summary: "request cancellation of all current work in a topic",
			Run: runTopicCancel, Scope: "write", Destructive: true, Output: "single"},
		{Path: []string{"topic", "subtopic", "create"}, Args: 1, Summary: "create a subtopic under a topic",
			Flags: []cli.FlagDef{
				{Name: "title", Kind: cli.FlagString, Summary: "subtopic title (generated from the first message when omitted)"},
				{Name: "body-file", Kind: cli.FlagString, Required: true, Summary: "file with the first message body (- for stdin)"},
				{Name: "body-format", Kind: cli.FlagString, Summary: "markdown, code or attachment_only"},
				{Name: "mode", Kind: cli.FlagString, Summary: "directed or free"},
				{Name: "owner", Kind: cli.FlagString, Required: true, Summary: "user:<id> or agent:<id>"},
				{Name: "participant", Kind: cli.FlagString, Summary: "repeatable participant"},
				{Name: "mention", Kind: cli.FlagString, Summary: "repeatable mention (user id or agent id)"},
				{Name: "background-file", Kind: cli.FlagString, Summary: "file with background text (- for stdin)"},
				{Name: "field", Kind: cli.FlagString, Summary: "repeatable key=value extension field"},
			},
			Repeatable: []string{"participant", "field", "mention"},
			Run:        runSubtopicCreate, Scope: "write", Output: "single"},
		{Path: []string{"topic", "start"}, Args: 1, Summary: "start a dormant subtopic",
			Run: runSubtopicStart, Scope: "write", Output: "single"},
		{Path: []string{"topic", "conclusion", "post"}, Args: 1, Summary: "post a subtopic conclusion to the parent topic",
			Flags: []cli.FlagDef{
				{Name: "body-file", Kind: cli.FlagString, Required: true, Summary: "file with the conclusion body (- for stdin)"},
			},
			Run: runConclusionPost, Scope: "write", Output: "single"},
		{Path: []string{"topic", "work-item", "list"}, Args: 1, Summary: "list trigger work items of a topic",
			Run: runWorkItemList, Scope: "read", Output: "list"},
		{Path: []string{"topic", "run", "list"}, Args: 1, Summary: "list runs of a topic (newest first)",
			Run: runTopicRunList, Scope: "read", Output: "list"},

		// --- runs and approvals ---
		{Path: []string{"run", "get"}, Args: 1, Summary: "show one run with attempts and usage",
			Run: runRunGet, Scope: "read", Output: "single"},
		{Path: []string{"run", "operations"}, Args: 1, Summary: "list elevation requests of a run",
			Run: runRunOperations, Scope: "read", Output: "list"},
		{Path: []string{"run", "logs"}, Args: 1, Summary: "read a run's runtime log page",
			Flags: []cli.FlagDef{
				{Name: "after", Kind: cli.FlagInt, Summary: "return chunks after this chunk id"},
				{Name: "tail", Kind: cli.FlagBool, Summary: "return the newest chunks instead of the first page"},
			},
			Run: runRunLogs, Scope: "read", Output: "single"},
		{Path: []string{"run", "cancel"}, Args: 1, Summary: "request cancellation of a run",
			Run: runRunCancel, Scope: "write", Destructive: true, Output: "single"},
		{Path: []string{"run", "retry"}, Args: 1, Summary: "queue a failed or unverified run again",
			Run: runRunRetry, Scope: "write", Output: "single"},
		{Path: []string{"operation", "decide"}, Args: 1, Summary: "approve or reject an elevation request (interactive session only)",
			Flags: []cli.FlagDef{
				{Name: "approve", Kind: cli.FlagBool, Summary: "approve this request"},
				{Name: "reject", Kind: cli.FlagBool, Summary: "reject this request"},
				{Name: "digest", Kind: cli.FlagString, Required: true, Summary: "params digest read from run operations"},
				{Name: "note", Kind: cli.FlagString, Summary: "decision note"},
			},
			Run: runOperationDecide, Scope: "destructive", Destructive: true, Output: "single"},

		// --- files ---
		{Path: []string{"file", "upload"}, Summary: "upload a file (server deduplicates by sha256)",
			Flags: []cli.FlagDef{
				{Name: "file", Kind: cli.FlagString, Required: true, Summary: "local file path"},
				{Name: "name", Kind: cli.FlagString, Summary: "display name (default: file name)"},
				{Name: "content-type", Kind: cli.FlagString, Summary: "content type override"},
			},
			Run: runFileUpload, Scope: "write", Output: "single"},
		{Path: []string{"file", "get"}, Args: 1, Summary: "show file metadata",
			Run: runFileGet, Scope: "read", Output: "single"},
		{Path: []string{"file", "download"}, Args: 1, Summary: "download a file and verify its checksum",
			Flags: []cli.FlagDef{
				{Name: "out", Kind: cli.FlagString, Required: true, Summary: "destination path (- for raw stdout)"},
				{Name: "overwrite", Kind: cli.FlagBool, Summary: "overwrite an existing file"},
			},
			Run: runFileDownload, Scope: "read", Output: "single"},

		// --- events ---
		{Path: []string{"event", "list"}, Summary: "read events from a sequence",
			Flags: []cli.FlagDef{{Name: "after", Kind: cli.FlagInt, Summary: "return events after this sequence"}},
			Run:   runEventList, Scope: "read", Output: "list"},
		{Path: []string{"event", "watch"}, Summary: "follow events as NDJSON with cursor recovery",
			Flags: []cli.FlagDef{
				{Name: "after", Kind: cli.FlagInt, Summary: "resume after this sequence"},
				{Name: "reconnect", Kind: cli.FlagInt, Default: "5", Summary: "max reconnect attempts"},
			},
			Run: runEventWatch, Scope: "read", Output: "stream"},

		// --- Stage 6: infrastructure ---
		{Path: []string{"infra", "support-matrix"}, Summary: "show the real support matrix",
			Run: runInfraSupportMatrix, Scope: "read", Output: "single"},
		{Path: []string{"cluster", "list"}, Summary: "list clusters (including detached and destroyed)",
			Run: runClusterList, Scope: "read", Output: "list"},
		{Path: []string{"cluster", "get"}, Args: 1, Summary: "show one cluster",
			Run: runClusterGet, Scope: "read", Output: "single"},
		{Path: []string{"cluster", "adopt"}, Summary: "adopt an existing cluster (CA and credential are read from files/stdin)",
			Flags: []cli.FlagDef{
				{Name: "name", Kind: cli.FlagString, Required: true, Summary: "cluster name"},
				{Name: "api-server", Kind: cli.FlagString, Required: true, Summary: "control plane url"},
				{Name: "ca-file", Kind: cli.FlagString, Summary: "cluster CA certificate (PEM) file"},
				{Name: "ca-stdin", Kind: cli.FlagBool, Summary: "read the cluster CA certificate from stdin"},
				{Name: "ingress-class", Kind: cli.FlagString, Summary: "ingress class (default: nginx)"},
			},
			Run: runClusterAdopt, Scope: "secrets", SecretInput: true, Output: "single"},
		{Path: []string{"cluster", "create"}, Summary: "create a cluster from a passed precheck",
			Flags: []cli.FlagDef{
				{Name: "name", Kind: cli.FlagString, Required: true, Summary: "cluster name"},
				{Name: "precheck", Kind: cli.FlagString, Required: true, Summary: "precheck operation id"},
				{Name: "api-server", Kind: cli.FlagString, Summary: "address the control plane should use"},
			},
			Run: runClusterCreate, Scope: "write", Output: "single"},
		{Path: []string{"cluster", "precheck"}, Summary: "precheck machines before creating a cluster",
			Flags: []cli.FlagDef{
				{Name: "machine", Kind: cli.FlagString, Summary: "repeatable machine id[:role]"},
				{Name: "distribution", Kind: cli.FlagString, Summary: "cluster distribution (k3s or rke2)"},
				{Name: "kubernetes-version", Kind: cli.FlagString, Summary: "target kubernetes version"},
				{Name: "pod-cidr", Kind: cli.FlagString, Summary: "pod CIDR"},
				{Name: "service-cidr", Kind: cli.FlagString, Summary: "service CIDR"},
				{Name: "ingress-class", Kind: cli.FlagString, Summary: "ingress class"},
				{Name: "ingress-mode", Kind: cli.FlagString, Summary: "ingress exposure: exclusive (80/443), shared (NodePort) or external"},
				{Name: "ingress-http-port", Kind: cli.FlagInt, Summary: "HTTP NodePort for shared ingress mode (default 30080)"},
				{Name: "ingress-https-port", Kind: cli.FlagInt, Summary: "HTTPS NodePort for shared ingress mode (default 30443)"},
				{Name: "mirror", Kind: cli.FlagString, Summary: "install script mirror (cn)"},
			},
			Repeatable: []string{"machine"}, Run: runClusterPrecheck, Scope: "write", Output: "single"},
		{Path: []string{"cluster", "reconcile"}, Args: 1, Summary: "re-apply platform capabilities on a created cluster",
			Flags: []cli.FlagDef{{Name: "wait", Kind: cli.FlagBool, Summary: "poll the operation until it finishes"}},
			Run:   runClusterReconcile, Scope: "write", Output: "single"},
		{Path: []string{"cluster", "reconnect"}, Args: 1, Summary: "re-authenticate and refresh connectivity",
			Run: runClusterReconnect, Scope: "write", Output: "single"},
		{Path: []string{"cluster", "rotate-credential"}, Args: 1, Summary: "verify then atomically replace the cluster credential",
			Flags: []cli.FlagDef{
				{Name: "ca-file", Kind: cli.FlagString, Summary: "new cluster CA certificate (PEM) file"},
				{Name: "ca-stdin", Kind: cli.FlagBool, Summary: "read the new CA certificate from stdin"},
			},
			Run: runClusterRotateCredential, Scope: "secrets", SecretInput: true, Output: "single"},
		{Path: []string{"cluster", "detach"}, Args: 1, Summary: "detach a cluster without destroying it",
			Run: runClusterDetach, Scope: "destructive", Destructive: true, Output: "single"},
		{Path: []string{"cluster", "destroy"}, Args: 1, Summary: "destroy a created cluster (name + downtime confirmation)",
			Flags: []cli.FlagDef{
				{Name: "confirm-name", Kind: cli.FlagString, Required: true, Summary: "must equal the cluster name"},
				{Name: "acknowledge-downtime", Kind: cli.FlagBool, Summary: "confirm the downtime impact"},
				{Name: "node", Kind: cli.FlagString, Summary: "repeatable target node id"},
			},
			Repeatable: []string{"node"}, Run: runClusterDestroy,
			Scope: "destructive", Destructive: true, Output: "single"},
		{Path: []string{"cluster", "node", "list"}, Args: 1, Summary: "list cluster nodes",
			Run: runClusterNodeList, Scope: "read", Output: "list"},
		{Path: []string{"cluster", "node", "join"}, Args: 1, Summary: "join a machine to the cluster",
			Flags: []cli.FlagDef{
				{Name: "machine", Kind: cli.FlagString, Required: true, Summary: "machine id"},
				{Name: "role", Kind: cli.FlagString, Required: true, Summary: "control_plane or worker"},
			},
			Run: runClusterNodeJoin, Scope: "secrets", SecretInput: true, Output: "single"},
		{Path: []string{"cluster", "node", "drain"}, Args: 2, Summary: "drain a node (workload impact acknowledged)",
			Flags: []cli.FlagDef{
				{Name: "acknowledge-workloads", Kind: cli.FlagBool, Summary: "confirm the workload impact"},
				{Name: "timeout", Kind: cli.FlagDuration, Summary: "drain timeout (default 5m)"},
			},
			Run: runClusterNodeDrain, Scope: "destructive", Destructive: true, Output: "single"},
		{Path: []string{"cluster", "node", "remove"}, Args: 2, Summary: "remove a drained node from the cluster",
			Run: runClusterNodeRemove, Scope: "destructive", Destructive: true, Output: "single"},
		{Path: []string{"cluster", "k8s", "summary"}, Args: 1, Summary: "show Kubernetes workbench summary for a cluster",
			Run: runClusterK8sSummary, Scope: "read", Output: "single"},
		{Path: []string{"cluster", "k8s", "list"}, Args: 1, Summary: "list Kubernetes resources in a cluster",
			Flags: []cli.FlagDef{
				{Name: "kind", Kind: cli.FlagString, Required: true, Summary: "resource kind (e.g. pods, deployments, services, nodes)"},
				{Name: "namespace", Kind: cli.FlagString, Summary: "filter by namespace"},
				{Name: "label-selector", Kind: cli.FlagString, Summary: "Kubernetes label selector"},
				{Name: "field-selector", Kind: cli.FlagString, Summary: "Kubernetes field selector"},
			},
			Run: runClusterK8sList, Scope: "read", Output: "list"},
		{Path: []string{"cluster", "k8s", "get"}, Args: 1, Summary: "show one Kubernetes resource manifest",
			Flags: []cli.FlagDef{
				{Name: "kind", Kind: cli.FlagString, Required: true, Summary: "resource kind"},
				{Name: "namespace", Kind: cli.FlagString, Summary: "resource namespace"},
				{Name: "name", Kind: cli.FlagString, Required: true, Summary: "resource name"},
			},
			Run: runClusterK8sGet, Scope: "read", Output: "single"},
		{Path: []string{"cluster", "k8s", "update"}, Args: 1, Summary: "update one Kubernetes resource from YAML",
			Flags: []cli.FlagDef{
				{Name: "kind", Kind: cli.FlagString, Required: true, Summary: "resource kind"},
				{Name: "namespace", Kind: cli.FlagString, Summary: "resource namespace"},
				{Name: "name", Kind: cli.FlagString, Required: true, Summary: "resource name"},
				{Name: "yaml-file", Kind: cli.FlagString, Required: true, Summary: "YAML file (- for stdin)"},
			},
			Run: runClusterK8sUpdate, Scope: "secrets", SecretInput: true, Output: "single"},
		{Path: []string{"cluster", "k8s", "delete"}, Args: 1, Summary: "delete one Kubernetes resource",
			Flags: []cli.FlagDef{
				{Name: "kind", Kind: cli.FlagString, Required: true, Summary: "resource kind"},
				{Name: "namespace", Kind: cli.FlagString, Summary: "resource namespace"},
				{Name: "name", Kind: cli.FlagString, Required: true, Summary: "resource name"},
			},
			Run: runClusterK8sDelete, Scope: "destructive", Destructive: true, Output: "none"},
		{Path: []string{"cluster", "k8s", "apply"}, Args: 1, Summary: "apply one or more Kubernetes YAML manifests",
			Flags: []cli.FlagDef{
				{Name: "yaml-file", Kind: cli.FlagString, Required: true, Summary: "YAML manifests file (- for stdin)"},
				{Name: "namespace", Kind: cli.FlagString, Summary: "default namespace"},
			},
			Run: runClusterK8sApply, Scope: "destructive", Destructive: true, SecretInput: true, Output: "single"},
		{Path: []string{"cluster", "k8s", "scale"}, Args: 1, Summary: "scale a Kubernetes Deployment or StatefulSet",
			Flags: []cli.FlagDef{
				{Name: "kind", Kind: cli.FlagString, Required: true, Summary: "Deployment or StatefulSet"},
				{Name: "namespace", Kind: cli.FlagString, Required: true, Summary: "workload namespace"},
				{Name: "name", Kind: cli.FlagString, Required: true, Summary: "workload name"},
				{Name: "replicas", Kind: cli.FlagInt, Required: true, Summary: "target replica count"},
			},
			Run: runClusterK8sScale, Scope: "destructive", Destructive: true, Output: "single"},
		{Path: []string{"cluster", "k8s", "restart"}, Args: 1, Summary: "trigger a rolling restart on a Kubernetes workload",
			Flags: []cli.FlagDef{
				{Name: "kind", Kind: cli.FlagString, Required: true, Summary: "Deployment, StatefulSet or DaemonSet"},
				{Name: "namespace", Kind: cli.FlagString, Required: true, Summary: "workload namespace"},
				{Name: "name", Kind: cli.FlagString, Required: true, Summary: "workload name"},
			},
			Run: runClusterK8sRestart, Scope: "destructive", Destructive: true, Output: "single"},
		{Path: []string{"cluster", "k8s", "cordon"}, Args: 1, Summary: "cordon or uncordon a Kubernetes node",
			Flags: []cli.FlagDef{
				{Name: "node", Kind: cli.FlagString, Required: true, Summary: "Kubernetes node name"},
				{Name: "unschedulable", Kind: cli.FlagBool, Summary: "mark node unschedulable (cordon)"},
				{Name: "schedulable", Kind: cli.FlagBool, Summary: "mark node schedulable (uncordon)"},
			},
			Run: runClusterK8sCordon, Scope: "destructive", Destructive: true, Output: "single"},
		{Path: []string{"cluster", "k8s", "create-namespace"}, Args: 1, Summary: "create a Kubernetes namespace",
			Flags: []cli.FlagDef{
				{Name: "name", Kind: cli.FlagString, Required: true, Summary: "namespace name"},
				{Name: "label", Kind: cli.FlagString, Summary: "repeatable key=value namespace label"},
			},
			Repeatable: []string{"label"},
			Run:        runClusterK8sCreateNamespace, Scope: "write", Output: "single"},
		{Path: []string{"cluster", "k8s", "trigger-cronjob"}, Args: 1, Summary: "manually trigger a Kubernetes CronJob",
			Flags: []cli.FlagDef{
				{Name: "namespace", Kind: cli.FlagString, Required: true, Summary: "CronJob namespace"},
				{Name: "name", Kind: cli.FlagString, Required: true, Summary: "CronJob name"},
			},
			Run: runClusterK8sTriggerCronJob, Scope: "write", Output: "single"},
		{Path: []string{"cluster", "k8s", "pod-logs"}, Args: 1, Summary: "read or follow Kubernetes pod logs",
			Flags: []cli.FlagDef{
				{Name: "namespace", Kind: cli.FlagString, Required: true, Summary: "pod namespace"},
				{Name: "pod", Kind: cli.FlagString, Required: true, Summary: "pod name"},
				{Name: "container", Kind: cli.FlagString, Summary: "container name"},
				{Name: "tail", Kind: cli.FlagInt, Summary: "lines to tail (default 200)"},
				{Name: "previous", Kind: cli.FlagBool, Summary: "read previous terminated container logs"},
				{Name: "no-timestamps", Kind: cli.FlagBool, Summary: "omit log timestamps"},
				{Name: "follow", Kind: cli.FlagBool, Summary: "stream live log lines"},
			},
			Run: runClusterK8sPodLogs, Scope: "read", Output: "stream"},
		{Path: []string{"infra-operation", "list"}, Summary: "list infrastructure operations",
			Flags: []cli.FlagDef{{Name: "cluster", Kind: cli.FlagString, Summary: "filter by cluster id"}},
			Run:   runInfraOperationList, Scope: "read", Output: "list"},
		{Path: []string{"infra-operation", "get"}, Args: 1, Summary: "show one infrastructure operation",
			Run: runInfraOperationGet, Scope: "read", Output: "single"},
		{Path: []string{"infra-operation", "retry"}, Args: 1, Summary: "retry a failed infrastructure operation",
			Run: runInfraOperationRetry, Scope: "write", Output: "single"},

		// --- Stage 6: environments, scopes and targets ---
		{Path: []string{"environment", "list"}, Summary: "list environments",
			Run: runEnvironmentList, Scope: "read", Output: "list"},
		{Path: []string{"environment", "get"}, Args: 1, Summary: "show one environment with cluster mappings",
			Run: runEnvironmentGet, Scope: "read", Output: "single"},
		{Path: []string{"environment", "create"}, Summary: "create an environment",
			Flags: []cli.FlagDef{
				{Name: "name", Kind: cli.FlagString, Required: true, Summary: "environment name"},
				{Name: "description", Kind: cli.FlagString, Summary: "description"},
				{Name: "cluster", Kind: cli.FlagString, Summary: "repeatable cluster id[:namespace]"},
			},
			Repeatable: []string{"cluster"}, Run: runEnvironmentCreate, Scope: "write", Output: "single"},
		{Path: []string{"environment", "update"}, Args: 1, Summary: "update name, description or cluster mappings",
			Flags: []cli.FlagDef{
				{Name: "name", Kind: cli.FlagString, Summary: "environment name"},
				{Name: "description", Kind: cli.FlagString, Summary: "description"},
				{Name: "cluster", Kind: cli.FlagString, Summary: "repeatable cluster id[:namespace]; replaces the mapping"},
			},
			Repeatable: []string{"cluster"}, Run: runEnvironmentUpdate, Scope: "write", Output: "single"},
		{Path: []string{"environment", "delete"}, Args: 1, Summary: "delete an environment",
			Run: runEnvironmentDelete, Scope: "destructive", Destructive: true, Output: "none"},
		{Path: []string{"environment", "add-cluster"}, Args: 1, Summary: "map a cluster into the environment",
			Flags: []cli.FlagDef{
				{Name: "cluster", Kind: cli.FlagString, Required: true, Summary: "cluster id"},
				{Name: "namespace", Kind: cli.FlagString, Summary: "namespace in that cluster"},
			},
			Run: runEnvironmentAddCluster, Scope: "write", Output: "single"},
		{Path: []string{"environment", "remove-cluster"}, Args: 1, Summary: "remove a cluster mapping",
			Flags: []cli.FlagDef{{Name: "cluster", Kind: cli.FlagString, Required: true, Summary: "cluster id"}},
			Run:   runEnvironmentRemoveCluster, Scope: "destructive", Destructive: true, Output: "single"},
		{Path: []string{"environment", "scopes"}, Args: 1, Summary: "show every application scope in the environment",
			Run: runEnvironmentScopes, Scope: "read", Output: "list"},
		{Path: []string{"environment", "targets"}, Args: 1, Summary: "show deployment targets of the environment",
			Run: runEnvironmentTargets, Scope: "read", Output: "list"},
		{Path: []string{"app", "scope", "get"}, Summary: "show the deployment scope of an app in an environment",
			Flags: appEnvFlags(), Run: runAppScopeGet, Scope: "read", Output: "single"},
		{Path: []string{"app", "scope", "save"}, Summary: "save the deployment scope (pending until release)",
			Flags: append(appEnvFlags(),
				cli.FlagDef{Name: "all-clusters", Kind: cli.FlagBool, Summary: "use every cluster in the environment"},
				cli.FlagDef{Name: "cluster", Kind: cli.FlagString, Summary: "repeatable cluster id in the scope"},
			),
			Repeatable: []string{"cluster"}, Run: runAppScopeSave, Scope: "write", Output: "single"},

		// --- Stage 6: ingress and certificates ---
		{Path: []string{"ingress", "list"}, Summary: "list ingress routes",
			Flags: []cli.FlagDef{
				{Name: "app", Kind: cli.FlagString, Summary: "filter by app id"},
				{Name: "env", Kind: cli.FlagString, Summary: "filter by environment id"},
			},
			Run: runIngressList, Scope: "read", Output: "list"},
		{Path: []string{"ingress", "get"}, Args: 1, Summary: "show one ingress route",
			Run: runIngressGet, Scope: "read", Output: "single"},
		{Path: []string{"ingress", "create"}, Summary: "create an ingress route",
			Flags: ingressFlags(true), Run: runIngressCreate, Scope: "write", Output: "single"},
		{Path: []string{"ingress", "update"}, Args: 1, Summary: "update an ingress route",
			Flags: ingressFlags(false), Run: runIngressUpdate, Scope: "write", Output: "single"},
		{Path: []string{"ingress", "delete"}, Args: 1, Summary: "delete an ingress route",
			Run: runIngressDelete, Scope: "destructive", Destructive: true, Output: "none"},
		{Path: []string{"ingress", "verify"}, Args: 1, Summary: "verify the route through the gateway",
			Run: runIngressVerify, Scope: "write", Output: "single"},
		{Path: []string{"ingress", "apply"}, Args: 1, Summary: "apply the route to the cluster gateway",
			Run: runIngressApply, Scope: "write", Output: "single"},
		{Path: []string{"certificate", "list"}, Summary: "list certificates (metadata only)",
			Run: runCertificateList, Scope: "read", Output: "list"},
		{Path: []string{"certificate", "get"}, Args: 1, Summary: "show one certificate (metadata only)",
			Run: runCertificateGet, Scope: "read", Output: "single"},
		{Path: []string{"certificate", "import"}, Summary: "import a certificate chain (private key is write-only)",
			Flags: []cli.FlagDef{
				{Name: "name", Kind: cli.FlagString, Required: true, Summary: "certificate name"},
				{Name: "cert-file", Kind: cli.FlagString, Required: true, Summary: "certificate chain file (- for stdin)"},
			},
			Run: runCertificateImport, Scope: "secrets", SecretInput: true, Output: "single"},
		{Path: []string{"certificate", "delete"}, Args: 1, Summary: "delete a certificate",
			Run: runCertificateDelete, Scope: "destructive", Destructive: true, Output: "none"},

		// --- Stage 6: apps, versions, builds and config ---
		{Path: []string{"app", "list"}, Summary: "list applications (--q filters locally)",
			Flags: []cli.FlagDef{{Name: "q", Kind: cli.FlagString, Summary: "local filter: name contains"}},
			Run:   runAppList, Scope: "read", Output: "list"},
		{Path: []string{"app", "get"}, Args: 1, Summary: "show one application",
			Run: runAppGet, Scope: "read", Output: "single"},
		{Path: []string{"app", "create"}, Summary: "create an application (git source or existing image)",
			Flags: appCreateFlags(), Run: runAppCreate, Scope: "write", Output: "single"},
		{Path: []string{"app", "update"}, Args: 1, Summary: "update application metadata",
			Flags: []cli.FlagDef{
				{Name: "name", Kind: cli.FlagString, Summary: "application name"},
				{Name: "description", Kind: cli.FlagString, Summary: "description"},
				{Name: "owner", Kind: cli.FlagString, Summary: "owner user id"},
				{Name: "port", Kind: cli.FlagInt, Summary: "service port"},
				{Name: "service-name", Kind: cli.FlagString, Summary: "in-cluster DNS name (empty re-derives from the app name)"},
				{Name: "workload", Kind: cli.FlagString, Summary: "deployment or statefulset"},
				{Name: "trunk-branch", Kind: cli.FlagString, Summary: "default trunk branch for git apps"},
				{Name: "project", Kind: cli.FlagString, Summary: "comma list of project ids (none clears)"},
				{Name: "avatar", Kind: cli.FlagString, Summary: "avatar value (empty clears)"},
			},
			Run: runAppUpdate, Scope: "write", Output: "single"},
		{Path: []string{"app", "git", "branches"}, Summary: "list git branches of the app repository",
			Flags: appOnlyFlags(), Run: runAppGitBranches, Scope: "read", Output: "list"},
		{Path: []string{"app", "git", "commits"}, Summary: "list recent git commits on a branch",
			Flags: append(appOnlyFlags(),
				cli.FlagDef{Name: "branch", Kind: cli.FlagString, Summary: "branch name (default: trunk branch)"},
				cli.FlagDef{Name: "limit", Kind: cli.FlagInt, Summary: "max commits to return (1-50, default 20)"},
			),
			Run: runAppGitCommits, Scope: "read", Output: "single"},
		{Path: []string{"app", "git", "compare"}, Summary: "compare two git refs in the app repository",
			Flags: append(appOnlyFlags(),
				cli.FlagDef{Name: "base", Kind: cli.FlagString, Summary: "base branch or sha (default: trunk branch)"},
				cli.FlagDef{Name: "head", Kind: cli.FlagString, Required: true, Summary: "head branch or sha to compare"},
			),
			Run: runAppGitCompare, Scope: "read", Output: "single"},
		{Path: []string{"app", "deploy", "list"}, Summary: "list unified deploys of the app",
			Flags: []cli.FlagDef{
				{Name: "app", Kind: cli.FlagString, Required: true, Summary: "application id"},
				{Name: "env", Kind: cli.FlagString, Summary: "filter by environment id"},
			},
			Run: runAppDeployList, Scope: "read", Output: "list"},
		{Path: []string{"app", "deploy", "get"}, Args: 1, Summary: "show one unified deploy and any merge conflict details",
			Flags: appOnlyFlags(), Run: runAppDeployGet, Scope: "read", Output: "single"},
		{Path: []string{"app", "deploy", "create"}, Summary: "build and deploy an app in one step (trunk, ref, integration, or image)",
			Flags: append(appEnvFlags(),
				cli.FlagDef{Name: "mode", Kind: cli.FlagString, Required: true, Summary: "trunk, ref, integration or image"},
				cli.FlagDef{Name: "ref", Kind: cli.FlagString, Summary: "branch or tag name (ref mode)"},
				cli.FlagDef{Name: "commit", Kind: cli.FlagString, Summary: "commit sha (ref mode)"},
				cli.FlagDef{Name: "merge-branch", Kind: cli.FlagString, Summary: "repeatable branch to merge into trunk (integration mode)"},
				cli.FlagDef{Name: "image-tag", Kind: cli.FlagString, Summary: "image tag (image mode)"},
			),
			Repeatable: []string{"merge-branch"}, Run: runAppDeployCreate,
			Scope: "destructive", Destructive: true, Output: "single"},
		{Path: []string{"app", "deploy", "resolve"}, Args: 1, Summary: "submit resolved files for a paused integration deploy and resume",
			Flags: append(appOnlyFlags(),
				cli.FlagDef{Name: "branch", Kind: cli.FlagString, Required: true, Summary: "conflicting branch name"},
				cli.FlagDef{Name: "file", Kind: cli.FlagString, Required: true, Summary: "JSON file mapping file paths to resolved contents (- for stdin)"},
			),
			Run: runAppDeployResolve, Scope: "destructive", Destructive: true, Output: "single"},
		{Path: []string{"app", "deploy", "retry"}, Args: 1, Summary: "retry a failed or cancelled deploy",
			Flags: appOnlyFlags(), Run: runAppDeployRetry, Scope: "destructive", Destructive: true, Output: "single"},
		{Path: []string{"app", "deploy", "cancel"}, Args: 1, Summary: "cancel an in-progress or conflicted deploy",
			Flags: appOnlyFlags(), Run: runAppDeployCancel, Scope: "write", Output: "single"},
		{Path: []string{"build-target", "get"}, Summary: "show the machines used for builds and how they are scheduled",
			Run: runBuildTargetGet, Scope: "read", Output: "single"},
		{Path: []string{"build-target", "set"}, Summary: "set the machines used for builds and the scheduling strategy (admin, empty clears)",
			Flags: []cli.FlagDef{
				{Name: "machine", Kind: cli.FlagString, Summary: "repeatable machine id; none clears the target"},
				{Name: "strategy", Kind: cli.FlagString, Summary: "auto, round-robin or preferred"},
			},
			Repeatable: []string{"machine"},
			Run:        runBuildTargetSet, Scope: "write", Output: "single"},
		{Path: []string{"app", "version", "list"}, Summary: "list immutable app versions",
			Flags: appOnlyFlags(), Run: runAppVersionList, Scope: "read", Output: "list"},
		{Path: []string{"app", "version", "get"}, Args: 1, Summary: "show one app version",
			Flags: appOnlyFlags(), Run: runAppVersionGet, Scope: "read", Output: "single"},
		{Path: []string{"app", "build", "create"}, Summary: "queue a build for the app",
			Flags: append(appOnlyFlags(),
				cli.FlagDef{Name: "branch", Kind: cli.FlagString, Summary: "git branch"},
				cli.FlagDef{Name: "commit", Kind: cli.FlagString, Summary: "git commit sha"},
				cli.FlagDef{Name: "build-arg", Kind: cli.FlagString, Summary: "repeatable KEY=VALUE build arg"},
				cli.FlagDef{Name: "image-ref", Kind: cli.FlagString, Summary: "image reference (image source)"},
				cli.FlagDef{Name: "platform", Kind: cli.FlagString, Summary: "image platform (image source)"},
				cli.FlagDef{Name: "origin-run", Kind: cli.FlagString, Summary: "explicit origin run id to link (ART-03)"},
			),
			Repeatable: []string{"build-arg"}, Run: runAppBuildCreate, Scope: "write", Output: "single"},
		{Path: []string{"app", "build", "list"}, Summary: "list builds of the app",
			Flags: append(appOnlyFlags(),
				cli.FlagDef{Name: "origin-run", Kind: cli.FlagString, Summary: "only builds explicitly linked to this run (ART-03)"},
			), Run: runAppBuildList, Scope: "read", Output: "list"},
		{Path: []string{"app", "build", "get"}, Args: 1, Summary: "show one build with a log window",
			Flags: append(appOnlyFlags(),
				cli.FlagDef{Name: "log-limit", Kind: cli.FlagInt, Summary: "log lines per window (default 200, max 1000)"},
				cli.FlagDef{Name: "log-before-seq", Kind: cli.FlagInt, Summary: "read logs before this sequence"},
			),
			Run: runAppBuildGet, Scope: "read", Output: "single"},
		{Path: []string{"app", "build", "retry"}, Args: 1, Summary: "retry a build with the same parameter snapshot",
			Flags: appOnlyFlags(), Run: runAppBuildRetry, Scope: "write", Output: "single"},
		{Path: []string{"app", "build", "logs"}, Args: 1, Summary: "read build logs forward with explicit truncation",
			Flags: append(appOnlyFlags(),
				cli.FlagDef{Name: "before-seq", Kind: cli.FlagInt, Summary: "read logs before this sequence"},
			),
			Run: runAppBuildLogs, Scope: "read", Output: "single"},
		{Path: []string{"app", "config", "get"}, Summary: "show the saved config of an app in an environment",
			Flags: appEnvFlags(), Run: runAppConfigGet, Scope: "read", Output: "single"},
		{Path: []string{"app", "config", "save"}, Summary: "save config as a new pending version (requires origin.config_version: 0 or current version)",
			Flags: append(appEnvFlags(),
				cli.FlagDef{Name: "file", Kind: cli.FlagString, Required: true, Summary: "config JSON file (- for stdin)"},
			),
			Run: runAppConfigSave, Scope: "secrets", SecretInput: true, Output: "single"},
		{Path: []string{"app", "config", "save-and-restart"}, Summary: "save config (with origin.config_version) and immediately roll out with the active app version",
			Flags: append(appEnvFlags(),
				cli.FlagDef{Name: "file", Kind: cli.FlagString, Required: true, Summary: "config JSON file (- for stdin)"},
			),
			Run: runAppConfigSaveAndRestart, Scope: "destructive", Destructive: true, SecretInput: true, Output: "single"},
		{Path: []string{"app", "config", "versions"}, Summary: "list config versions of an app in an environment",
			Flags: appEnvFlags(), Run: runAppConfigVersions, Scope: "read", Output: "list"},
		{Path: []string{"app", "config", "version"}, Summary: "show one config version",
			Flags: append(appEnvFlags(),
				cli.FlagDef{Name: "version", Kind: cli.FlagInt, Required: true, Summary: "config version"},
			),
			Run: runAppConfigVersion, Scope: "read", Output: "single"},
		{Path: []string{"app", "environments"}, Summary: "list environments configured for an app",
			Flags: appOnlyFlags(), Run: runAppEnvironments, Scope: "read", Output: "list"},
		{Path: []string{"app", "config", "diff"}, Summary: "diff two config versions of an app in an environment",
			Flags: append(appEnvFlags(),
				cli.FlagDef{Name: "from", Kind: cli.FlagInt, Required: true, Summary: "source config version"},
				cli.FlagDef{Name: "to", Kind: cli.FlagInt, Required: true, Summary: "target config version"},
			),
			Run: runAppConfigDiff, Scope: "read", Output: "single"},
		{Path: []string{"app", "config", "keys"}, Summary: "list variable and secret keys of an app in an environment",
			Flags: appEnvFlags(), Run: runAppConfigKeys, Scope: "read", Output: "single"},
		{Path: []string{"app", "config", "sync"}, Summary: "sync config sections from another environment",
			Flags: append(appEnvFlags(),
				cli.FlagDef{Name: "file", Kind: cli.FlagString, Summary: "sync payload JSON file (- for stdin)"},
				cli.FlagDef{Name: "source-env", Kind: cli.FlagString, Summary: "source environment id"},
				cli.FlagDef{Name: "source-version", Kind: cli.FlagInt, Summary: "source config version"},
				cli.FlagDef{Name: "expected-target-version", Kind: cli.FlagInt, Summary: "expected target config version"},
				cli.FlagDef{Name: "sections", Kind: cli.FlagString, Summary: "comma list of config sections to sync"},
				cli.FlagDef{Name: "dry-run", Kind: cli.FlagBool, Summary: "preview sync changes without saving"},
			),
			Run: runAppConfigSync, Scope: "secrets", SecretInput: true, Output: "single"},

		// --- Stage 6: releases, rollbacks and operations ---
		{Path: []string{"app", "release", "create"}, Summary: "deploy a version/config to an environment",
			Flags: append(appEnvFlags(),
				cli.FlagDef{Name: "version", Kind: cli.FlagString, Summary: "app version id (default: latest)"},
				cli.FlagDef{Name: "config-version", Kind: cli.FlagInt, Summary: "config version (default: latest)"},
				cli.FlagDef{Name: "replica-choice", Kind: cli.FlagString, Summary: "config or baseline when replicas differ"},
				cli.FlagDef{Name: "acknowledge-scope-change", Kind: cli.FlagBool, Summary: "confirm a smaller scope"},
			),
			Run: runReleaseCreate, Scope: "destructive", Destructive: true, Output: "single"},
		{Path: []string{"app", "release", "rollback"}, Summary: "roll back to a previous release",
			Flags: append(appEnvFlags(),
				cli.FlagDef{Name: "release", Kind: cli.FlagString, Required: true, Summary: "release id to roll back to"},
				cli.FlagDef{Name: "replica-choice", Kind: cli.FlagString, Summary: "config or baseline when replicas differ"},
				cli.FlagDef{Name: "acknowledge-scope-change", Kind: cli.FlagBool, Summary: "confirm a smaller scope"},
			),
			Run: runReleaseRollback, Scope: "destructive", Destructive: true, Output: "single"},
		{Path: []string{"app", "release", "list"}, Summary: "list releases of the app",
			Flags: []cli.FlagDef{
				{Name: "app", Kind: cli.FlagString, Required: true, Summary: "application id"},
				{Name: "env", Kind: cli.FlagString, Summary: "filter by environment id"},
			},
			Run: runReleaseList, Scope: "read", Output: "list"},
		{Path: []string{"app", "release", "get"}, Args: 1, Summary: "show one release with per-target progress",
			Flags: appOnlyFlags(), Run: runReleaseGet, Scope: "read", Output: "single"},
		{Path: []string{"app", "release", "retry-failed"}, Args: 1, Summary: "retry the failed targets of a release",
			Flags: appOnlyFlags(), Run: runReleaseRetryFailed, Scope: "write", Output: "single"},
		{Path: []string{"app", "restart"}, Summary: "restart app instances",
			Flags: append(appEnvFlags(),
				cli.FlagDef{Name: "cluster", Kind: cli.FlagString, Summary: "repeatable cluster id (default: all targets)"},
			),
			Repeatable: []string{"cluster"}, Run: runAppRestart,
			Scope: "destructive", Destructive: true, Output: "single"},
		{Path: []string{"app", "scale"}, Summary: "set replicas per selected cluster (0 scales down)",
			Flags: append(appEnvFlags(),
				cli.FlagDef{Name: "replicas", Kind: cli.FlagInt, Required: true, Summary: "replicas per selected cluster"},
				cli.FlagDef{Name: "cluster", Kind: cli.FlagString, Summary: "repeatable cluster id"},
			),
			Repeatable: []string{"cluster"}, Run: runAppScale,
			Scope: "destructive", Destructive: true, Output: "single"},
		{Path: []string{"app", "changes"}, Summary: "list release/restart/scale changes",
			Flags: appEnvFlags(), Run: runAppChanges, Scope: "read", Output: "list"},
		{Path: []string{"app", "instances"}, Summary: "show instance state and resource samples",
			Flags: append(appEnvFlags(),
				cli.FlagDef{Name: "cluster", Kind: cli.FlagString, Summary: "filter by cluster id"},
				cli.FlagDef{Name: "state", Kind: cli.FlagString, Summary: "ready, not_ready or unknown"},
				cli.FlagDef{Name: "q", Kind: cli.FlagString, Summary: "filter by pod name"},
			),
			Run: runAppInstances, Scope: "read", Output: "single"},
		{Path: []string{"app", "logs"}, Summary: "query or follow application logs (PG log store, or direct pod stream with --pod)",
			Flags: append(appEnvFlags(),
				cli.FlagDef{Name: "pod", Kind: cli.FlagString, Summary: "pod name (streams directly from pod when set without PG filters)"},
				cli.FlagDef{Name: "instance", Kind: cli.FlagString, Summary: "filter unified logs by instance/pod name"},
				cli.FlagDef{Name: "level", Kind: cli.FlagString, Summary: "filter unified logs by level (error, warn, info, debug)"},
				cli.FlagDef{Name: "from", Kind: cli.FlagString, Summary: "RFC3339 start timestamp for unified log query"},
				cli.FlagDef{Name: "to", Kind: cli.FlagString, Summary: "RFC3339 end timestamp for unified log query"},
				cli.FlagDef{Name: "limit", Kind: cli.FlagInt, Summary: "max log entries to return (1-1000)"},
				cli.FlagDef{Name: "cluster", Kind: cli.FlagString, Summary: "cluster id (direct pod mode)"},
				cli.FlagDef{Name: "container", Kind: cli.FlagString, Summary: "container name"},
				cli.FlagDef{Name: "tail", Kind: cli.FlagInt, Summary: "lines to read (direct pod mode)"},
				cli.FlagDef{Name: "since", Kind: cli.FlagString, Summary: "RFC3339 lower bound for the log window"},
				cli.FlagDef{Name: "keyword", Kind: cli.FlagString, Summary: "only lines containing this text"},
				cli.FlagDef{Name: "follow", Kind: cli.FlagBool, Summary: "stream new lines as NDJSON"},
			),
			Run: runAppLogs, Scope: "read", Output: "stream"},
	}
}

// appOnlyFlags returns flags that locate an app by id.
func appOnlyFlags() []cli.FlagDef {
	return []cli.FlagDef{{Name: "app", Kind: cli.FlagString, Required: true, Summary: "application id"}}
}

// appEnvFlags returns flags that locate an app in an environment.
func appEnvFlags() []cli.FlagDef {
	return []cli.FlagDef{
		{Name: "app", Kind: cli.FlagString, Required: true, Summary: "application id"},
		{Name: "env", Kind: cli.FlagString, Required: true, Summary: "environment id"},
	}
}

// ingressFlags returns ingress write flags; create requires app, environment and host.
func ingressFlags(create bool) []cli.FlagDef {
	return []cli.FlagDef{
		{Name: "app", Kind: cli.FlagString, Required: create, Summary: "application id"},
		{Name: "env", Kind: cli.FlagString, Required: create, Summary: "environment id"},
		{Name: "host", Kind: cli.FlagString, Required: create, Summary: "host name"},
		{Name: "path", Kind: cli.FlagString, Summary: "path (default /)"},
		{Name: "path-type", Kind: cli.FlagString, Summary: "prefix or exact"},
		{Name: "service-port", Kind: cli.FlagInt, Summary: "service port"},
		{Name: "priority", Kind: cli.FlagInt, Summary: "route priority"},
		{Name: "tls", Kind: cli.FlagBool, Summary: "terminate TLS"},
		{Name: "certificate", Kind: cli.FlagString, Summary: "certificate id"},
		{Name: "backend-service", Kind: cli.FlagString, Summary: "backend service name"},
		{Name: "backend-port", Kind: cli.FlagInt, Summary: "backend service port"},
	}
}

// appCreateFlags returns app creation flags (git or image source).
func appCreateFlags() []cli.FlagDef {
	return []cli.FlagDef{
		{Name: "name", Kind: cli.FlagString, Required: true, Summary: "application name"},
		{Name: "source", Kind: cli.FlagString, Required: true, Summary: "git or image"},
		{Name: "description", Kind: cli.FlagString, Summary: "description"},
		{Name: "owner", Kind: cli.FlagString, Summary: "owner user id"},
		{Name: "port", Kind: cli.FlagInt, Summary: "service port"},
		{Name: "service-name", Kind: cli.FlagString, Summary: "in-cluster DNS name (auto-derived when empty)"},
		{Name: "workload", Kind: cli.FlagString, Summary: "deployment or statefulset"},
		{Name: "project", Kind: cli.FlagString, Summary: "comma list of project ids"},
		{Name: "avatar", Kind: cli.FlagString, Summary: "avatar value"},
		{Name: "repository", Kind: cli.FlagString, Summary: "git clone url"},
		{Name: "dockerfile", Kind: cli.FlagString, Summary: "dockerfile path in the repository"},
		{Name: "context-dir", Kind: cli.FlagString, Summary: "build context directory"},
		{Name: "image-repository", Kind: cli.FlagString, Summary: "target image repository"},
		{Name: "branch", Kind: cli.FlagString, Summary: "git branch"},
		{Name: "trunk-branch", Kind: cli.FlagString, Summary: "default trunk branch for git apps"},
		{Name: "commit", Kind: cli.FlagString, Summary: "git commit sha"},
		{Name: "connection", Kind: cli.FlagString, Summary: "git connection id"},
		{Name: "build-command", Kind: cli.FlagString, Summary: "build command override"},
		{Name: "build-arg", Kind: cli.FlagString, Summary: "repeatable KEY=VALUE build arg"},
		{Name: "registry-connection", Kind: cli.FlagString, Summary: "registry connection id"},
		{Name: "image-tag", Kind: cli.FlagString, Summary: "image tag"},
		{Name: "image-ref", Kind: cli.FlagString, Summary: "existing image reference"},
		{Name: "platform", Kind: cli.FlagString, Summary: "image platform"},
		{Name: "image-connection", Kind: cli.FlagString, Summary: "registry connection id for the image"},
	}
}

// workGroupFlags returns work group write flags; create requires --name, update may change a subset.
func workGroupFlags(requireName bool) []cli.FlagDef {
	return []cli.FlagDef{
		{Name: "name", Kind: cli.FlagString, Required: requireName, Summary: "work group name"},
		{Name: "description", Kind: cli.FlagString, Summary: "description"},
		{Name: "group-prompt-file", Kind: cli.FlagString, Summary: "file with the group prompt (- for stdin)"},
		{Name: "members", Kind: cli.FlagString, Summary: "comma list of agent ids on the roster"},
		{Name: "first-handler", Kind: cli.FlagString, Summary: "agent id that handles the first message"},
		{Name: "rules-file", Kind: cli.FlagString, Summary: "JSON file with the ordered routing rules (- for stdin)"},
		{Name: "avatar", Kind: cli.FlagString, Summary: "avatar value (empty clears)"},
	}
}

// automationFlags returns automation recipe flags. `--file` carries the whole recipe; the other
// flags change single fields and leave the rest of the recipe as it is.
func automationFlags() []cli.FlagDef {
	return []cli.FlagDef{
		{Name: "file", Kind: cli.FlagString, Summary: "recipe JSON file (- for stdin), replaces the whole recipe"},
		{Name: "name", Kind: cli.FlagString, Summary: "recipe name"},
		{Name: "description", Kind: cli.FlagString, Summary: "description"},
		{Name: "icon", Kind: cli.FlagString, Summary: "tile icon"},
		{Name: "color", Kind: cli.FlagString, Summary: "tile color"},
		{Name: "group", Kind: cli.FlagString, Summary: "bound work group id (empty clears)"},
		{Name: "bot", Kind: cli.FlagString, Summary: "bound bot agent id (empty clears; defaults target topic to bot home)"},
		{Name: "target-topic", Kind: cli.FlagString, Summary: "existing topic id to reuse instead of creating a new run topic"},
		{Name: "slot", Kind: cli.FlagString, Summary: "runtime pool slot id override for agent steps"},
		{Name: "silent-on-no-reply", Kind: cli.FlagBool, Summary: "keep NO_REPLY bot routine runs silent without posting a prompt message"},
		{Name: "no-silent-on-no-reply", Kind: cli.FlagBool, Summary: "disable silent_on_no_reply for this recipe"},
		{Name: "steps-file", Kind: cli.FlagString, Summary: "JSON file with the step tree (- for stdin)"},
		{Name: "trigger", Kind: cli.FlagString, Summary: "manual, schedule or event"},
		{Name: "cron", Kind: cli.FlagString, Summary: "cron expression of a schedule trigger"},
		{Name: "at", Kind: cli.FlagString, Summary: "one-off RFC3339 time of a schedule trigger"},
		{Name: "interval-minutes", Kind: cli.FlagInt, Summary: "repeat interval in minutes of a schedule trigger"},
		{Name: "timezone", Kind: cli.FlagString, Summary: "schedule timezone"},
		{Name: "event", Kind: cli.FlagString, Summary: "topic.created, message.posted or handoff.created"},
		{Name: "enable", Kind: cli.FlagBool, Summary: "enable the recipe"},
		{Name: "disable", Kind: cli.FlagBool, Summary: "pause the recipe"},
		{Name: "hide-topic", Kind: cli.FlagBool, Summary: "keep run topics out of the topic list"},
		{Name: "show-topic", Kind: cli.FlagBool, Summary: "list run topics"},
	}
}

// projectFlags returns project write flags.
func projectFlags(requireName bool) []cli.FlagDef {
	return []cli.FlagDef{
		{Name: "name", Kind: cli.FlagString, Required: requireName, Summary: "project name"},
		{Name: "description", Kind: cli.FlagString, Summary: "project description"},
		{Name: "avatar", Kind: cli.FlagString, Summary: "avatar value (empty clears)"},
	}
}

// printHelp prints help: a command list for humans, or a machine-readable catalog with --output json.
func printHelp(out *cli.Output, spec *command) {
	if out.Format == "json" {
		if spec != nil {
			out.JSON(map[string]any{"command": catalogEntry(*spec)})
			return
		}
		table := commandTable()
		entries := make([]map[string]any, 0, len(table))
		for _, item := range table {
			entries = append(entries, catalogEntry(item))
		}
		out.JSON(map[string]any{"commands": entries})
		return
	}
	if spec != nil {
		path := "podgents " + strings.Join(spec.Path, " ")
		out.TextLine("%s", path)
		out.TextLine("  %s", spec.Summary)
		if spec.Planned {
			out.TextLine("  status: planned (not implemented; do not script against it yet)")
		}
		if len(spec.Flags) > 0 || len(globalFlags()) > 0 {
			out.TextLine("")
			out.TextLine("flags:")
			for _, def := range append(globalFlags(), spec.Flags...) {
				printFlag(out, def)
			}
		}
		return
	}
	out.TextLine("podgents %s (%s)", version, commit)
	out.TextLine("usage: podgents <command> [flags]")
	out.TextLine("")
	out.TextLine("commands (podgents help <command> for details):")
	printed := map[string]bool{}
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
	for _, def := range globalFlags() {
		printFlag(out, def)
	}
	out.TextLine("")
	out.TextLine("exit codes: 0 ok · 1 local · 2 usage · 3 rejected · 4 conflict · 5 not found · 6 server · 7 truncated")
}

func printFlag(out *cli.Output, def cli.FlagDef) {
	suffix := ""
	switch def.Kind {
	case cli.FlagBool:
		suffix = ""
	case cli.FlagInt:
		suffix = " <n>"
	case cli.FlagDuration:
		suffix = " <dur>"
	default:
		suffix = " <value>"
	}
	out.TextLine("  --%-18s %s%s", def.Name+suffix, def.Summary, defaultSuffix(def))
}

func defaultSuffix(def cli.FlagDef) string {
	if def.Default == "" || def.Kind == cli.FlagBool {
		return ""
	}
	return " (default: " + def.Default + ")"
}

// catalogEntry converts a command definition into a machine-readable catalog
// entry using the contract fields: path/summary/args/permission_point/scope/
// destructive/secret_input/output/planned.
func catalogEntry(spec command) map[string]any {
	args := make([]map[string]any, 0, len(spec.Flags))
	for _, def := range spec.Flags {
		args = append(args, map[string]any{
			"name": "--" + def.Name, "type": flagTypeName(def.Kind),
			"required": def.Required,
			"default":  def.Default, "summary": def.Summary,
			"secret": def.Secret,
		})
	}
	return map[string]any{
		"path":             strings.Join(spec.Path, " "),
		"summary":          spec.Summary,
		"args":             args,
		"permission_point": catalogPoint(spec),
		"scope":            spec.Scope,
		"destructive":      spec.Destructive,
		"secret_input":     spec.SecretInput,
		"output":           spec.Output,
		"planned":          spec.Planned,
		"stage":            spec.Stage,
	}
}

// catalogPoint returns the permission point for a command: an explicit
// declaration wins; otherwise it looks up the command-to-point mapping. An
// empty string means the command has no grantable permission point (login,
// preferences, version).
func catalogPoint(spec command) string {
	if spec.PermissionPoint != "" {
		return spec.PermissionPoint
	}
	return string(pointForCommand(spec.Path))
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

func goVersion() string { return runtime.Version() }
func osName() string    { return runtime.GOOS }
func osArch() string    { return runtime.GOARCH }
