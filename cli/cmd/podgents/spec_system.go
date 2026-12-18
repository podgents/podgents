package main

import (
	"net/http"

	"github.com/podgents/podgents/cli/internal/cli"
	v1 "github.com/podgents/podgents/contracts/go/v1"
)

func systemBuiltinCommands() []command {
	const mBase = "/api/v1/workspaces/{ws}/machines"
	return []command{
		cmdCustom("version", "print build, platform and contract versions", "", "", "single", 0, printVersion).noConfig(),
		cmdCustom("help", "list commands (human or --output json catalog)", "", "", "single", -1, runHelp).noConfig(),
		cmdCustom("desktop foreground request", "request user approval to switch to a foreground app and hold a temporary lease", "", "", "single", 0, runDesktopForegroundRequest,
			fStr("app", "target application name"), fStr("window-id", "target window identifier from agent-desktop list-windows"),
			fStr("title", "target window title"), fStr("reason", "concise summary of the foreground action"),
			fDurDef("wait-timeout", "2m", "how long to wait for user approval (5s-5m)"), fDurDef("ttl", "90s", "lease duration before automatic restore (10s-5m)")).noConfig(),
		cmdCustom("desktop foreground release", "release the active foreground lease and return focus to the user's previous app", "", "", "single", 0, runDesktopForegroundRelease,
			fStr("lease", "lease identifier returned by request (defaults to current run)"), fBool("no-restore", "release the lease without switching back to the previous window")).noConfig(),
		cmdCustom("desktop foreground status", "show the local desktop foreground approval state", "", "", "single", 0, runDesktopForegroundStatus).noConfig(),

		cmdCustom("login", "sign in (browser pairing by default, or --password)", "", "write", "single", 0, runLogin,
			fBool("web", "browser pairing login (default)"), fBool("password", "email + password login"),
			fBool("no-browser", "print the pairing URL instead of opening a browser"), fReq("email", "account email (with --password or --list-providers)"),
			fBool("list-providers", "show the sign-in methods this instance offers"), fBool("token-stdin", "read an existing session token from stdin"),
			fDurDef("pair-timeout", "5m", "browser pairing timeout")).secret(),
		cmdCustom("logout", "revoke the current server session (or only clear local state)", "", "destructive", "single", 0, runLogout,
			fBool("local-only", "only clear the local token; keep the server session")).destructive(),
		cmdCustom("whoami", "show the current identity and visible workspaces", "", "read", "single", 0, runWhoAmI),
		cmdCustom("register", "create an account and store the session", "", "write", "single", 0, runRegister,
			fReq("email", "account email"), fReq("name", "display name"), fStr("locale", "preferred locale (zh-CN or en)")).secret(),
		cmdCustom("password forgot", "request a password reset mail", "", "write", "single", 0, runPasswordForgot, fReq("email", "account email")),
		cmdCustom("password reset", "set a new password with a one-time reset token from stdin", "", "write", "single", 0, runPasswordReset,
			fBool("token-stdin", "read the reset token from stdin")).secret(),
		cmdCustom("invitation accept", "accept a workspace invitation using a token from stdin", "", "write", "single", 0, runInvitationAccept,
			fBool("token-stdin", "read the invitation token from stdin")).secret(),
		cmdCustom("preferences get", "show display name, locale and timezone", "", "read", "single", 0, runPreferencesGet),
		cmdCustom("preferences set", "update display name, locale or timezone", "", "write", "single", 0, runPreferencesSet,
			fStr("display-name", "display name (1-80 characters)"), fStr("locale", "preferred locale (zh-CN or en)"), fStr("timezone", "IANA timezone name")),

		cmdCustom("token create", "create a delegated credential for automation (secret shown once)", "", "write", "single", 0, runTokenCreate,
			fReq("label", "human label for this credential"), fReq("scopes", "comma list: read,write,secrets,destructive"),
			fDurDef("expires-in", "720h", "credential lifetime (1h-2160h)"), fStr("out-file", "write the token to this file with mode 0600")).secret(),
		cmdCustom("token list", "list your credentials (metadata only, never secrets)", "", "read", "list", 0, runTokenList),
		cmdCustom("token revoke", "revoke one of your credentials", "", "destructive", "single", 1, runTokenRevoke).destructive(),

		cmdCustom("config show", "show stored configuration (token masked)", "", "", "single", 0, runConfigShow),
		cmdCustom("workspace list", "list accessible workspaces", "", "read", "list", 0, runWorkspaceList),
		cmdCustom("machine list", "list machines in a workspace", v1.PermInfraRead, "read", "list", 0, runMachineList, fBool("include-revoked", "include machines that were unbound")),
		cmdCustom("machine connect-token", "create a one-time machine connect token", v1.PermMachineConnect, "write", "single", 0, runMachineConnectToken,
			fStr("out-file", "write the token to this file with mode 0600")).secret(),
		cmdCustom("machine revoke", "unbind a machine from the workspace", v1.PermMachineRevoke, "destructive", "single", 1, runMachineRevoke).destructive(),
		cmdAct("machine rename", "change a machine display name (hostname stays read-only)", v1.PermMachineRename, http.MethodPatch, mBase+"/{0}", "machine-id", bStrReq("name", "", "new display name")),
		cmdGet("machine collector get", "show machine collector settings and reported revision", v1.PermInfraRead, mBase+"/{0}/collector", "machine-id"),
		cmdAct("machine collector set", "publish collector settings to a machine", v1.PermMachineCollector, http.MethodPut, mBase+"/{0}/collector", "machine-id",
			pFlag(fReq("config-file", "collector JSON including revision (- for stdin)"))).fileBody("config-file", "collector settings", true, "invalid_collector_config"),
		cmdCustom("machine update", "push the daemon version to one, several or all machines", v1.PermMachineUpdate, "destructive", "single", -1, runMachineUpdate,
			fBool("all-machines", "target every active machine in the workspace"), fStr("version", "target daemon version (default: the release version)"),
			fBool("force", "also accept machines whose local policy is off")).destructive(),
		cmdGet("machine update status", "show the progress of one daemon update operation", v1.PermInfraRead, mBase+"/updates/{0}", "operation-id"),
		cmdAct("machine update cancel", "withdraw daemon update targets that have not started", v1.PermMachineUpdate, http.MethodPost, mBase+"/updates/{0}/cancel", "operation-id").
			scope("destructive").destructive().before(func(inv *invocation) error {
				if inv.flags.Bool("yes") {
					return nil
				}
				return &cli.UsageError{Code: "cli.confirmation_required", Reason: "confirmation_required",
					Details: map[string]any{"command": "machine update cancel", "flag": "--yes", "reason": "confirmation_required"}}
			}),
		cmdAct("machine restore", "restore a revoked machine back into the workspace", v1.PermMachineRevoke, http.MethodPost, mBase+"/{0}/restore", "machine-id"),
		cmdGet("machine update-target", "show the desired daemon rollout target version", v1.PermInfraRead, mBase+"/update-target", ""),
		cmdList("machine runtime-skills", "list runtime skills discovered on a machine", v1.PermInfraRead, mBase+"/{0}/runtime-skills", false, "tool name path source_url updated_at", "machine-id"),
		cmdList("machine runtime-mcp", "list runtime MCP servers discovered on a machine", v1.PermInfraRead, mBase+"/{0}/runtime-mcp-servers", false, "tool name transport source", "machine-id"),
		cmdAct("machine tool-probe", "request a fresh tool catalog probe on a machine", v1.PermInfraRead, http.MethodPost, mBase+"/{0}/tool-probe", "machine-id"),

		cmdCustom("ssh", "open a shell or run a command on a machine or cluster pod", "", "destructive", "stream", -1, runSSH,
			fStr("container", "container for a pod target"), fStr("command", "command to run instead of an interactive shell"),
			fBool("tty", "force a terminal for a command"), fBool("no-tty", "never request a terminal"), fDef("term", "xterm-256color", "terminal type sent to the remote shell")).destructive(),
	}
}

func statsCommands() []command {
	wf := func() []cli.FlagDef { return append(statsWindowFlags(), statsFilterFlags()...) }
	return []command{
		cmdCustom("stats overview", "show aggregated runs, tokens, releases and resources", v1.PermStatsRead, "read", "single", 0, runStatsOverview, wf()...),
		cmdCustom("stats timeseries", "read the time series for the selected window", v1.PermStatsRead, "read", "single", 0, runStatsTimeSeries, wf()...),
		cmdCustom("stats breakdown", "read the breakdown by dimension", v1.PermStatsRead, "read", "single", 0, runStatsBreakdown, wf()...),
		cmdCustom("stats runs", "read the raw run rows with cursor paging", v1.PermStatsRead, "read", "list", 0, runStatsRuns, wf()...),
		cmdCustom("stats releases", "read the raw release rows with cursor paging", v1.PermStatsRead, "read", "list", 0, runStatsReleases, wf()...),
		cmdGet("stats quotas", "show workspace quota usage and limits", v1.PermStatsRead, "/api/v1/workspaces/{ws}/stats/quotas", ""),
		cmdCustom("stats export", "export CSV with declared language and timezone", v1.PermStatsRead, "read", "single", 0, runStatsExport,
			append(wf(), fReq("dataset", "runs, releases, timeseries or breakdown"), fDef("format", "csv", "export format (csv)"), fDef("out", "-", "output path (- for stdout)"))...),
	}
}
