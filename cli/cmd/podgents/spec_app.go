package main

import (
	"encoding/json"
	"net/http"
	"net/url"
	"strings"

	v1 "github.com/podgents/podgents/contracts/go/v1"
)

func appCommands() []command {
	const wsBase = "/api/v1/workspaces/{ws}"
	const appBase = wsBase + "/apps/{flag:app}"
	const appEnv = appBase + "/environments/{flag:env}"
	pApp, pEnv := pFlag(fReq("app", "application id")), pFlag(fReq("env", "environment id"))
	return []command{
		cmdList("app list", "list applications (--q filters locally)", v1.PermAppRead, wsBase+"/apps", false,
			"id name source service_port owner_id updated_at", "", pFlag(fStr("q", "local filter: name contains"))).
			localFilter(func(inv *invocation) func(json.RawMessage) bool {
				needle := strings.ToLower(strings.TrimSpace(inv.flags.String("q")))
				if needle == "" {
					return nil
				}
				return func(item json.RawMessage) bool {
					var r struct{ Name string `json:"name"` }
					return json.Unmarshal(item, &r) == nil && strings.Contains(strings.ToLower(r.Name), needle)
				}
			}),
		cmdGet("app get", "show one application", v1.PermAppRead, wsBase+"/apps/{0}", "app-id"),
		cmdAct("app create", "create an application (git source or existing image)", v1.PermAppCreate, http.MethodPost, wsBase+"/apps", "",
			pFlag(fReq("name", "application name")), pFlag(fReq("source", "git or image")), pFlag(fStr("description", "description")),
			pFlag(fStr("owner", "owner user id")), pFlag(fInt("port", "service port")), pFlag(fStr("service-name", "in-cluster DNS name (auto-derived when empty)")),
			pFlag(fStr("workload", "deployment or statefulset")), pFlag(fStr("project", "comma list of project ids")), pFlag(fStr("avatar", "avatar value")),
			pFlag(fStr("repository", "git clone url")), pFlag(fStr("dockerfile", "dockerfile path in the repository")), pFlag(fStr("context-dir", "build context directory")),
			pFlag(fStr("image-repository", "target image repository")), pFlag(fStr("branch", "git branch")), pFlag(fStr("trunk-branch", "default trunk branch for git apps")),
			pFlag(fStr("commit", "git commit sha")), pFlag(fStr("connection", "git connection id")), pFlag(fStr("build-command", "build command override")),
			pFlag(fStr("build-arg", "repeatable KEY=VALUE build arg")), pFlag(fStr("registry-connection", "registry connection id")), pFlag(fStr("image-tag", "image tag")),
			pFlag(fStr("image-ref", "existing image reference")), pFlag(fStr("platform", "image platform")), pFlag(fStr("image-connection", "registry connection id for the image"))).
			reqFlags("name/source").buildBody(buildAppCreateBody),
		cmdAct("app update", "update application metadata", v1.PermAppConfigSave, http.MethodPatch, wsBase+"/apps/{0}", "app-id",
			bStrCh("name", "", "application name"), bStrCh("description", "", "description"), bStrCh("owner", "owner_id", "owner user id"),
			bIntCh("port", "service_port", "service port"), bStrCh("service-name", "", "in-cluster DNS name (empty re-derives from the app name)"),
			bStrCh("workload", "workload_kind", "deployment or statefulset"), bStrCh("trunk-branch", "", "default trunk branch for git apps"),
			bCSV("project", "project_ids", "comma list of project ids (none clears)", true), bStrCh("avatar", "", "avatar value (empty clears)")).requireAny(),

		cmdList("app git branches", "list git branches of the app repository", v1.PermAppRead, appBase+"/git/branches", false, "name sha is_trunk", "", pApp),
		cmdGet("app git commits", "list recent git commits on a branch", v1.PermAppRead, appBase+"/git/commits", "",
			pApp, qStr("branch", "", "branch name (default: trunk branch)"), qInt("limit", "", "max commits to return (1-50, default 20)", true)),
		cmdGet("app git compare", "compare two git refs in the app repository", v1.PermAppRead, appBase+"/git/compare", "",
			pApp, qStr("base", "", "base branch or sha (default: trunk branch)"),
			qParam(fReq("head", "head branch or sha to compare"), fieldSpec{flag: "head"})).reqFlags("head"),

		cmdList("app deploy list", "list unified deploys of the app", v1.PermAppRead, appBase+"/deploys", false,
			"id environment_id mode state ref commit_message created_at", "", pApp, qStr("env", "environment_id", "filter by environment id")),
		cmdGet("app deploy get", "show one unified deploy and any merge conflict details", v1.PermAppRead, appBase+"/deploys/{0}", "deploy-id", pApp),
		cmdAct("app deploy create", "build and deploy an app in one step (trunk, ref, integration, or image)", v1.PermAppRelease, http.MethodPost, appBase+"/deploys", "",
			pApp, bParam(fReq("env", "environment id"), fieldSpec{flag: "env", key: "environment_id"}),
			bParam(fReq("mode", "trunk, ref, integration or image"), fieldSpec{flag: "mode"}),
			bStr("ref", "", "branch or tag name (ref mode)"), bStr("commit", "", "commit sha (ref mode)"),
			bRepeat("merge-branch", "merge_branches", "repeatable branch to merge into trunk (integration mode)", false, true),
			bStr("image-tag", "", "image tag (image mode)")).scope("destructive").destructive().reqFlags("env", "mode"),
		cmdAct("app deploy resolve", "submit resolved files for a paused integration deploy and resume", v1.PermAppRelease, http.MethodPost, appBase+"/deploys/{0}/resolve", "deploy-id",
			pApp, bParam(fReq("branch", "conflicting branch name"), fieldSpec{flag: "branch"}),
			pFlag(fReq("file", "JSON file mapping file paths to resolved contents (- for stdin)"))).
			scope("destructive").destructive().reqFlags("branch").postBody(func(inv *invocation, _ string, body map[string]any) error {
				files, err := readJSONFlag[map[string]string](inv, "file", "resolutions", "invalid_json")
				if err != nil {
					return err
				}
				body["files"] = files
				return nil
			}),
		cmdAct("app deploy retry", "retry a failed or cancelled deploy", v1.PermAppRelease, http.MethodPost, appBase+"/deploys/{0}/retry", "deploy-id", pApp).scope("destructive").destructive().emptyBody(),
		cmdAct("app deploy cancel", "cancel an in-progress or conflicted deploy", v1.PermAppRelease, http.MethodPost, appBase+"/deploys/{0}/cancel", "deploy-id", pApp).emptyBody(),

		cmdGet("build-target get", "show the machines used for builds and how they are scheduled", v1.PermInfraRead, wsBase+"/build-target", ""),
		cmdAct("build-target set", "set the machines used for builds and the scheduling strategy (admin, empty clears)", v1.PermMachineConnect, http.MethodPut, wsBase+"/build-target", "",
			pRep(fStr("machine", "repeatable machine id; none clears the target")), pFlag(fStr("strategy", "auto, round-robin or preferred"))).
			buildBody(func(inv *invocation, _ string) (any, error) {
				ids := inv.flags.Strings("machine")
				if ids == nil {
					ids = []string{}
				}
				body := map[string]any{"machine_ids": ids}
				if s := strings.TrimSpace(inv.flags.String("strategy")); s != "" {
					body["strategy"] = strings.ReplaceAll(s, "-", "_")
				}
				return body, nil
			}),

		cmdList("app version list", "list immutable app versions", v1.PermAppRead, appBase+"/versions", false, "id source image_digest commit_sha build_id created_at", "", pApp),
		cmdGet("app version get", "show one app version", v1.PermAppRead, appBase+"/versions/{0}", "version-id", pApp),
		cmdAct("app build create", "queue a build for the app", v1.PermAppBuild, http.MethodPost, appBase+"/builds", "",
			pApp, bStrCh("branch", "", "git branch"), bStrCh("commit", "", "git commit sha"), bKV("build-arg", "build_args", "repeatable KEY=VALUE build arg"),
			bStrCh("image-ref", "", "image reference (image source)"), bStrCh("platform", "", "image platform (image source)"),
			pFlag(fStr("origin-run", "explicit origin run id to link (ART-03)"))).postBody(func(inv *invocation, _ string, body map[string]any) error {
				if inv.flags.Changed("origin-run") {
					origin := strings.TrimSpace(inv.flags.String("origin-run"))
					if origin == "" {
						return usageErr("invalid_value", map[string]any{"flag": "--origin-run"})
					}
					body["origin_run_id"] = origin
				}
				return nil
			}),
		cmdList("app build list", "list builds of the app", v1.PermAppBuild, appBase+"/builds", false,
			"id kind state stage commit_sha origin_run_id created_at", "", pApp, qStr("origin-run", "origin_run_id", "only builds explicitly linked to this run (ART-03)")),
		cmdGet("app build get", "show one build with a log window", v1.PermAppBuild, appBase+"/builds/{0}", "build-id",
			pApp, qInt("log-limit", "", "log lines per window (default 200, max 1000)", true), qInt("log-before-seq", "", "read logs before this sequence", true)),
		cmdAct("app build retry", "retry a build with the same parameter snapshot", v1.PermAppBuild, http.MethodPost, appBase+"/builds/{0}/retry", "build-id", pApp),
		cmdCustom("app build logs", "read build logs forward with explicit truncation", v1.PermAppBuild, "read", "single", 1, runAppBuildLogs,
			fReq("app", "application id"), fInt("before-seq", "read logs before this sequence")),

		cmdGet("app config get", "show the saved config of an app in an environment", v1.PermAppRead, appEnv+"/config", "", pApp, pEnv),
		cmdAct("app config save", "save config as a new pending version (requires origin.config_version: 0 or current version)", v1.PermAppConfigSave, http.MethodPut, appEnv+"/config", "",
			pApp, pEnv, pFlag(fReq("file", "config JSON file (- for stdin)"))).scope("secrets").secret().fileBody("file", "config", false, "invalid_json"),
		cmdAct("app config save-and-restart", "save config (with origin.config_version) and immediately roll out with the active app version", v1.PermAppRelease, http.MethodPost, appEnv+"/config/save-and-restart", "",
			pApp, pEnv, pFlag(fReq("file", "config JSON file (- for stdin)"))).scope("destructive").destructive().secret().fileBody("file", "config", false, "invalid_json"),
		cmdList("app config versions", "list config versions of an app in an environment", v1.PermAppRead, appEnv+"/config/versions", false, "config_version app_version_id deploy_intent saved_by saved_at", "", pApp, pEnv),
		cmdGet("app config version", "show one config version", v1.PermAppRead, appEnv+"/config/versions/{flag:version}", "", pApp, pEnv, pFlag(fIntReq("version", "config version"))),
		cmdList("app environments", "list environments configured for an app", v1.PermAppRead, appBase+"/environments", false, "environment_id name config_version last_release_state", "", pApp),
		cmdGet("app config diff", "diff two config versions of an app in an environment", v1.PermAppRead, appEnv+"/config/diff", "",
			pApp, pEnv, qParam(fIntReq("from", "source config version"), fieldSpec{flag: "from", kind: fkInt}),
			qParam(fIntReq("to", "target config version"), fieldSpec{flag: "to", kind: fkInt})).
			before(func(inv *invocation) error {
				if !inv.flags.Changed("from") || !inv.flags.Changed("to") {
					return missingFlagErr("--from/--to")
				}
				return nil
			}),
		cmdGet("app config keys", "list variable and secret keys of an app in an environment", v1.PermAppRead, appEnv+"/config/keys", "", pApp, pEnv),
		cmdAct("app config sync", "sync config sections from another environment", v1.PermAppConfigSave, http.MethodPost, appEnv+"/config/sync", "",
			pApp, pEnv, pFlag(fStr("file", "sync payload JSON file (- for stdin)")), bStr("source-env", "source_environment_id", "source environment id"),
			bIntCh("source-version", "source_config_version", "source config version"), bIntCh("expected-target-version", "expected_target_config_version", "expected target config version"),
			bCSV("sections", "", "comma list of config sections to sync", true), bBoolTrue("dry-run", "", "preview sync changes without saving")).
			scope("secrets").secret().fileBody("file", "config sync JSON", false, "").reqFlags("source-env"),

		cmdAct("app release create", "deploy a version/config to an environment", v1.PermAppRelease, http.MethodPost, appBase+"/releases", "",
			pApp, bParam(fReq("env", "environment id"), fieldSpec{flag: "env", key: "environment_id"}),
			bStr("version", "app_version_id", "app version id (default: latest)"), bIntCh("config-version", "app_config_version", "config version (default: latest)"),
			bStr("replica-choice", "", "config or baseline when replicas differ"), bBoolTrue("acknowledge-scope-change", "", "confirm a smaller scope")).
			scope("destructive").confirmYes().reqFlags("env").timeout((*invocation).releaseTimeout).staticBody(map[string]any{"intent": "deploy"}),
		cmdAct("app release rollback", "roll back to a previous release", v1.PermAppRollback, http.MethodPost, appBase+"/releases", "",
			pApp, bParam(fReq("env", "environment id"), fieldSpec{flag: "env", key: "environment_id"}),
			bParam(fReq("release", "release id to roll back to"), fieldSpec{flag: "release", key: "rollback_of_release_id"}),
			bStr("replica-choice", "", "config or baseline when replicas differ"), bBoolTrue("acknowledge-scope-change", "", "confirm a smaller scope")).
			scope("destructive").destructive().reqFlags("env", "release").timeout((*invocation).releaseTimeout).staticBody(map[string]any{"intent": "rollback"}),
		cmdList("app release list", "list releases of the app", v1.PermAppRead, appBase+"/releases", false,
			"id environment_id state intent app_version_id config_version targets_total targets_ok created_at", "", pApp, qStr("env", "environment_id", "filter by environment id")),
		cmdGet("app release get", "show one release with per-target progress", v1.PermAppRead, appBase+"/releases/{0}", "release-id", pApp),
		cmdAct("app release retry-failed", "retry the failed targets of a release", v1.PermAppRetryFailed, http.MethodPost, appBase+"/releases/{0}/retry-failed", "release-id", pApp).
			timeout((*invocation).releaseTimeout),
		cmdAct("app restart", "restart app instances", v1.PermAppRestart, http.MethodPost, appEnv+"/restart", "",
			pApp, pEnv, bRepeat("cluster", "cluster_ids", "repeatable cluster id (default: all targets)", false, false)).scope("destructive").confirmYes(),
		cmdAct("app scale", "set replicas per selected cluster (0 scales down)", v1.PermAppScale, http.MethodPut, appEnv+"/replicas", "",
			pApp, pEnv, bIntReq("replicas", "", "replicas per selected cluster"), bRepeat("cluster", "cluster_ids", "repeatable cluster id", false, false)).scope("destructive").confirmYes(),
		cmdList("app changes", "list release/restart/scale changes", v1.PermAppRead, appEnv+"/changes", false, "id kind state actor_kind actor_id target started_at", "", pApp, pEnv),
		cmdGet("app instances", "show instance state and resource samples", v1.PermAppRead, appEnv+"/instances", "",
			pApp, pEnv, qStr("cluster", "cluster_id", "filter by cluster id"), qStr("state", "", "ready, not_ready or unknown"), qStr("q", "", "filter by pod name")),
		cmdCustom("app logs", "query or follow application logs (PG log store, or direct pod stream with --pod)", v1.PermAppLogs, "read", "stream", 0, runAppLogs,
			fReq("app", "application id"), fReq("env", "environment id"),
			fStr("pod", "pod name (streams directly from pod when set without PG filters)"), fStr("instance", "filter unified logs by instance/pod name"),
			fStr("level", "filter unified logs by level (error, warn, info, debug)"), fStr("from", "RFC3339 start timestamp for unified log query"),
			fStr("to", "RFC3339 end timestamp for unified log query"), fInt("limit", "max log entries to return (1-1000)"),
			fStr("cluster", "cluster id (direct pod mode)"), fStr("container", "container name"), fInt("tail", "lines to read (direct pod mode)"),
			fStr("since", "RFC3339 lower bound for the log window"), fStr("keyword", "only lines containing this text"), fBool("follow", "stream new lines as NDJSON")),
	}
}

func buildAppCreateBody(inv *invocation, _ string) (any, error) {
	source := strings.TrimSpace(inv.flags.String("source"))
	body := map[string]any{
		"name": strings.TrimSpace(inv.flags.String("name")), "description": strings.TrimSpace(inv.flags.String("description")),
		"owner_id": strings.TrimSpace(inv.flags.String("owner")), "source": source,
		"service_port": inv.flags.Int("port"), "project_ids": splitList(inv.flags.String("project")), "avatar": strings.TrimSpace(inv.flags.String("avatar")),
	}
	_ = inv.applyBodySpecs(body, fieldSpec{flag: "service-name"}, fieldSpec{flag: "workload", key: "workload_kind"})
	switch source {
	case "git":
		_ = inv.applyBodySpecs(body, fieldSpec{flag: "trunk-branch"})
		git := map[string]any{
			"repository": strings.TrimSpace(inv.flags.String("repository")), "branch": strings.TrimSpace(inv.flags.String("branch")),
			"commit": strings.TrimSpace(inv.flags.String("commit")), "dockerfile_path": strings.TrimSpace(inv.flags.String("dockerfile")),
			"context_dir": strings.TrimSpace(inv.flags.String("context-dir")), "build_command": strings.TrimSpace(inv.flags.String("build-command")),
			"image_repository": strings.TrimSpace(inv.flags.String("image-repository")), "image_tag": strings.TrimSpace(inv.flags.String("image-tag")),
			"connection_id": strings.TrimSpace(inv.flags.String("connection")), "registry_connection_id": strings.TrimSpace(inv.flags.String("registry-connection")),
		}
		if len(inv.flags.Strings("build-arg")) > 0 {
			pairs, err := inv.keyValuePairs("build-arg")
			if err != nil {
				return nil, err
			}
			git["build_args"] = pairs
		}
		body["git"] = git
	case "image":
		body["image"] = map[string]any{
			"reference": strings.TrimSpace(inv.flags.String("image-ref")), "platform": strings.TrimSpace(inv.flags.String("platform")),
			"connection_id": strings.TrimSpace(inv.flags.String("image-connection")),
		}
	default:
		return nil, usageErr("invalid_value", map[string]any{"flag": "--source", "allowed": []string{"git", "image"}})
	}
	return body, nil
}

func runAppLogs(inv *invocation) int {
	ws, err := inv.ws()
	if err != nil {
		return inv.out.Error(err)
	}
	appID, err := inv.requireFlag("app", "--app")
	if err != nil {
		return inv.out.Error(err)
	}
	envID, err := inv.requireFlag("env", "--env")
	if err != nil {
		return inv.out.Error(err)
	}
	pod := strings.TrimSpace(inv.flags.String("pod"))
	base := "/api/v1/workspaces/" + url.PathEscape(ws) + "/apps/" + url.PathEscape(appID) + "/environments/" + url.PathEscape(envID)
	logPath := base + "/logs"
	var q url.Values
	if pod == "" || inv.anyChanged([]string{"instance", "level", "from", "to", "limit"}) {
		q, _ = buildQueryFromSpecs(inv, []fieldSpec{
			{flag: "container"}, {flag: "level"}, {flag: "keyword", key: "q"}, {flag: "to"}, {flag: "limit", kind: fkInt, changed: true},
		})
		if v := nonEmpty(strings.TrimSpace(inv.flags.String("instance")), pod); v != "" {
			q.Set("instance", v)
		}
		if v := nonEmpty(strings.TrimSpace(inv.flags.String("from")), strings.TrimSpace(inv.flags.String("since"))); v != "" {
			q.Set("from", v)
		}
	} else {
		q, _ = buildQueryFromSpecs(inv, []fieldSpec{
			{flag: "cluster", key: "cluster_id"}, {flag: "container"}, {flag: "keyword"}, {flag: "since"}, {flag: "tail", kind: fkInt, changed: true},
		})
		q.Set("pod", pod)
		logPath = base + "/instances/" + url.PathEscape(pod) + "/logs"
	}
	if !inv.flags.Bool("follow") {
		return inv.record(http.MethodGet, logPath, q, nil)
	}
	q.Set("follow", "true")
	return inv.followLogStream(logPath, q)
}
