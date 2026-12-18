package executor

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/daemon/internal/toolchain"
	"github.com/podgents/podgents/daemon/internal/tools"
)

type reuseDecision struct {
	sessionReuse string
	dirReuse     string
	sessionID    string
}

// contextReuse verifies session and dir separately: either can be resumed or rebuilt.
func (e *Executor) contextReuse(record AttemptRecord, lease *v1.RunLease, dir string,
	dirExisted bool) (reuseDecision, string) {
	decision := reuseDecision{sessionReuse: "new", dirReuse: "new"}
	sessionRecord, hasSession := e.store.Session(record.WorkspaceID, record.TopicID, record.AgentID, record.Tool)
	if lease.ForceNewSession {
		if sessionRecord.SessionID != "" || lease.RotationReason != "" {
			decision.sessionReuse = "rebuilt"
		}
	} else {
		if sessionRecord.SessionID != "" {
			decision.sessionID = sessionRecord.SessionID
			decision.sessionReuse = "rebuilt"
		}
		if lease.SessionAvailable && lease.SessionRef != "" && sessionRecord.SessionID == lease.SessionRef {
			decision.sessionID = lease.SessionRef
			decision.sessionReuse = "resumed"
		}
	}
	if dirExisted {
		decision.dirReuse = "resumed"
	} else if sessionRecord.Dir != "" {
		decision.dirReuse = "recreated"
	}
	gaps := make([]string, 0, 2)
	if lease.ForceNewSession && lease.RotationReason != "" {
		gaps = append(gaps, "session_rotated:"+lease.RotationReason)
	} else if decision.sessionReuse != "resumed" && hasSession {
		gaps = append(gaps, "session_rebuilt")
	}
	if decision.dirReuse == "recreated" {
		gaps = append(gaps, "dir_recreated")
	}
	return decision, strings.Join(gaps, ",")
}

func (e *Executor) prepareDir(workspaceID string, lease *v1.RunLease) (string, bool, error) {
	if workspaceID == "" {
		return "", false, fmt.Errorf("cannot derive workspace id from dir_ref %q", lease.DirRef)
	}
	dir, err := e.layout.EnsureAgentDir(workspaceID, lease.TopicID, lease.AgentID)
	if err != nil {
		return "", false, err
	}
	workDir := ""
	if lease.Execution != nil {
		workDir = strings.Trim(strings.TrimSpace(lease.Execution.WorkDir), "/")
	}
	if workDir != "" {
		for _, segment := range strings.Split(workDir, "/") {
			if segment == ".." {
				return "", false, fmt.Errorf("work_dir must not contain '..'")
			}
		}
		dir = filepath.Join(dir, workDir)
	}
	// Whether the dir existed must be checked before creation: it decides resumed vs recreated.
	existed := false
	if info, statErr := os.Stat(dir); statErr == nil && info.IsDir() {
		existed = true
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", existed, err
	}
	return dir, existed, nil
}

// cleanStaleRunProfiles verifies ownership and removes leftover browser profile directories
// under <dir>/scratch before launch so an escaped child from a prior attempt cannot block startup.
func (e *Executor) cleanStaleRunProfiles(dir string) {
	if strings.TrimSpace(dir) == "" {
		return
	}
	for _, running := range e.store.RunningAttempts() {
		if filepath.Clean(running.Dir) == filepath.Clean(dir) &&
			running.PID > 0 &&
			processAlive(running.PID) &&
			canTerminateRecordedAttempt(running) {
			return
		}
	}
	dirReal, err := filepath.EvalSymlinks(dir)
	if err != nil {
		dirReal = filepath.Clean(dir)
	}
	scratchDir := filepath.Join(dirReal, "scratch")
	entries, err := os.ReadDir(scratchDir)
	if err != nil {
		return
	}
	for _, entry := range entries {
		if !isRunProfileDirName(entry.Name()) {
			continue
		}
		profileDir := filepath.Join(scratchDir, entry.Name())
		rawProfileDir := filepath.Join(filepath.Clean(dir), "scratch", entry.Name())
		e.cleanStaleProfileDir(dirReal, rawProfileDir, profileDir)
	}
}

func isRunProfileDirName(name string) bool {
	return name == "profile" || name == "chrome-profile" || strings.HasSuffix(name, "-profile")
}

func (e *Executor) cleanStaleProfileDir(dirReal, rawProfileDir, profileDir string) {
	info, err := os.Lstat(profileDir)
	if err != nil || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return
	}
	resolved, err := filepath.EvalSymlinks(profileDir)
	if err != nil || !strings.HasPrefix(resolved, dirReal+string(filepath.Separator)) {
		return
	}
	lockPath := filepath.Join(resolved, "SingletonLock")
	if target, err := os.Readlink(lockPath); err == nil {
		if pid, ok := parseSingletonLockPID(target); ok && pid > 1 && pid != os.Getpid() && processAlive(pid) {
			relProfile := filepath.Join("scratch", filepath.Base(resolved))
			if isProfileOwnedByProcess(pid, rawProfileDir, resolved, relProfile) {
				if token, hasToken := processStartToken(pid); hasToken {
					_ = terminateProcessWithToken(pid, token)
				}
			} else {
				e.logger().Warn("stale_profile_lock_unverified", "dir", resolved, "pid", pid)
			}
		}
	}
	if err := os.RemoveAll(resolved); err != nil {
		e.logger().Warn("stale_profile_cleanup_failed", "dir", resolved, "error", err.Error())
		return
	}
	e.logger().Info("stale_profile_cleaned", "dir", resolved)
}

func parseSingletonLockPID(target string) (int, bool) {
	index := strings.LastIndex(target, "-")
	if index < 0 || index+1 >= len(target) {
		return 0, false
	}
	pid, err := strconv.Atoi(strings.TrimSpace(target[index+1:]))
	if err != nil || pid <= 0 {
		return 0, false
	}
	return pid, true
}

func isProfileOwnedByProcess(pid int, rawProfileDir, resolvedProfileDir, relProfile string) bool {
	cmdline, ok := platformProcessCmdline(pid)
	if !ok {
		return false
	}
	for _, exact := range []string{rawProfileDir, resolvedProfileDir} {
		if exact != "" && strings.Contains(cmdline, exact) {
			return true
		}
	}
	if relProfile != "" &&
		(strings.Contains(cmdline, relProfile) ||
			(filepath.ToSlash(relProfile) != relProfile && strings.Contains(cmdline, filepath.ToSlash(relProfile)))) &&
		hasBrowserProfileContext(cmdline) {
		return true
	}
	return false
}

func hasBrowserProfileContext(cmdline string) bool {
	lower := strings.ToLower(cmdline)
	return strings.Contains(lower, "--user-data-dir") ||
		strings.Contains(lower, "chrome") ||
		strings.Contains(lower, "chromium")
}

// parseWorkspaceID extracts the workspace ID from the canonical dir ref
// (<workspace>/topics/<topic>/agents/<agent>).
func parseWorkspaceID(dirRef string) (string, bool) {
	parts := strings.Split(strings.TrimSpace(dirRef), "/")
	if len(parts) < 5 || parts[0] == "" || parts[1] != "topics" || parts[3] != "agents" {
		return "", false
	}
	return parts[0], true
}

// resolveLeaseMcp normalizes the lease's MCP bindings for the tool injection layer.
// Only streamable HTTP transport is accepted; other types fail explicitly instead of being dropped.
func resolveLeaseMcp(execution *v1.RunExecution) ([]toolchain.McpServer, error) {
	if execution == nil || len(execution.McpServers) == 0 {
		return nil, nil
	}
	bindings := make([]toolchain.McpBinding, 0, len(execution.McpServers))
	for _, item := range execution.McpServers {
		transport := ""
		if raw, ok := item.Config["transport"]; ok {
			if value, ok := raw.(string); ok {
				transport = value
			}
		}
		bindings = append(bindings, toolchain.McpBinding{
			ConnectionID: item.ConnectionID, Name: item.Name, Endpoint: item.Endpoint,
			Transport: transport, Secret: item.Secret,
		})
	}
	return toolchain.ResolveMcp(bindings)
}

// mcpDir returns the MCP config dir for file-based tools: explicit config first, else a sibling of the log dir.
func (e *Executor) mcpDir(logDir string) string {
	if e.opts.McpDir != "" {
		return e.opts.McpDir
	}
	return filepath.Join(filepath.Dir(logDir), "mcp")
}

// bundledBinary resolves the host-shipped executable for a local runtime run. The workspace model
// endpoint marks those runs; every other run keeps the tool the machine reports.
func (e *Executor) bundledBinary(lease *v1.RunLease) string {
	if lease == nil || lease.Execution == nil || lease.Execution.ModelService == nil {
		return ""
	}
	return e.opts.BundledTools[tools.Tool(lease.Tool)]
}

// cliDir returns the podgents CLI directory; empty when unresolved, so cwd is never put in PATH.
func (e *Executor) cliDir() string {
	if strings.TrimSpace(e.opts.CLIPath) == "" {
		return ""
	}
	return filepath.Dir(e.opts.CLIPath)
}

// ensureBuiltinSkillCLIs provisions missing agent-browser and agent-desktop binaries when bound in skills.
func (e *Executor) ensureBuiltinSkillCLIs(ctx context.Context, lease *v1.RunLease) (tools.BuiltinCLIEnv, error) {
	if lease == nil || lease.Execution == nil || len(lease.Execution.Skills) == 0 {
		return tools.BuiltinCLIEnv{}, nil
	}
	names := make([]string, 0, len(lease.Execution.Skills))
	for _, skill := range lease.Execution.Skills {
		names = append(names, skill.Name)
	}
	needed := tools.NeededBuiltinCLIs(names)
	if len(needed) == 0 {
		return tools.BuiltinCLIEnv{}, nil
	}
	dataDir := strings.TrimSpace(e.opts.DataDir)
	if dataDir == "" && strings.TrimSpace(e.opts.LogDir) != "" {
		dataDir = filepath.Dir(e.opts.LogDir)
	}
	return tools.EnsureBuiltinCLIs(ctx, tools.BuiltinCLIConfig{DataDir: dataDir}, needed)
}

// runCredentialEnv hands this run's platform credentials to the tool process.
//
// Agents use the same entry point as users: the podgents CLI reads PODGENTS_SERVER +
// PODGENTS_TOKEN, one credential per run instead of per command. Auth uses the initiator's
// personal grant for that agent. If either is missing nothing is injected: losing platform
// capabilities beats silently allowing calls without credentials. The token appears only in
// the child environment and is never written to logs, events or the ledger.
//
// PODGENTS_WORKSPACE carries the workspace this run belongs to: a run credential is scoped to one
// workspace and cannot read the interactive session endpoint, so the CLI needs it to resolve the
// workspace without a human-only call.
func (e *Executor) runCredentialEnv(lease *v1.RunLease, workspaceID string) []string {
	if lease == nil || lease.RunToken == "" {
		return nil
	}
	provider, ok := e.client.(interface{ APIBaseURL() string })
	if !ok {
		return nil
	}
	baseURL := strings.TrimRight(strings.TrimSpace(provider.APIBaseURL()), "/")
	if baseURL == "" {
		return nil
	}
	env := []string{"PODGENTS_SERVER=" + baseURL, "PODGENTS_TOKEN=" + lease.RunToken}
	if workspaceID != "" {
		env = append(env, "PODGENTS_WORKSPACE="+workspaceID)
	}
	return env
}
