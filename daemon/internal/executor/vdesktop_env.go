package executor

import (
	"os"
	"path/filepath"
	"strings"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/daemon/desktopgate"
	"github.com/podgents/podgents/daemon/internal/vdesktop"
)

func (e *Executor) resolveVirtualDesktopMode(lease *v1.RunLease) (string, *v1.RunVirtualDesktop) {
	var vd *v1.RunVirtualDesktop
	if lease != nil && lease.Execution != nil {
		vd = lease.Execution.VirtualDesktop
	}
	if vd != nil {
		switch vd.Mode {
		case v1.VirtualDesktopModeRemote:
			return v1.VirtualDesktopModeRemote, vd
		case v1.VirtualDesktopModeLocal:
			if e.isVirtualDesktopEnabled() {
				return v1.VirtualDesktopModeLocal, vd
			}
			return v1.VirtualDesktopModeNone, nil
		case v1.VirtualDesktopModeAuto:
			if e.isVirtualDesktopEnabled() {
				return v1.VirtualDesktopModeLocal, vd
			}
			if vd.PoolReady || strings.TrimSpace(vd.DesktopID) != "" {
				return v1.VirtualDesktopModeRemote, vd
			}
			return v1.VirtualDesktopModeNone, nil
		case v1.VirtualDesktopModeNone:
			return v1.VirtualDesktopModeNone, nil
		}
	}
	if e.isVirtualDesktopEnabled() {
		return v1.VirtualDesktopModeLocal, nil
	}
	return v1.VirtualDesktopModeNone, nil
}

// skillsForRun appends the built-in virtual-desktop skill only while enabled on this host.
func (e *Executor) skillsForRun(bound []v1.RunSkill) []v1.RunSkill {
	if !e.isVirtualDesktopEnabled() {
		return bound
	}
	return e.skillsForRunMode(bound, v1.VirtualDesktopModeLocal)
}

func (e *Executor) skillsForRunMode(bound []v1.RunSkill, mode string) []v1.RunSkill {
	if mode != v1.VirtualDesktopModeLocal && mode != v1.VirtualDesktopModeRemote {
		return bound
	}
	for _, s := range bound {
		if strings.EqualFold(strings.TrimSpace(s.Name), "virtual-desktop") {
			return bound
		}
	}
	out := make([]v1.RunSkill, 0, len(bound)+1)
	out = append(out, bound...)
	if mode == v1.VirtualDesktopModeRemote {
		out = append(out, vdesktop.RemoteRunSkill())
	} else {
		out = append(out, vdesktop.RunSkill())
	}
	return out
}

// virtualDesktopEnv exposes local virtual desktop coordinates strictly when enabled.
func (e *Executor) virtualDesktopEnv(runDir string) []string {
	if !e.isVirtualDesktopEnabled() {
		return nil
	}
	return e.virtualDesktopEnvForMode(runDir, "", v1.VirtualDesktopModeLocal, nil)
}

func (e *Executor) virtualDesktopEnvForMode(runDir, agentID, mode string, meta *v1.RunVirtualDesktop) []string {
	if mode == v1.VirtualDesktopModeRemote {
		targetAgent := strings.TrimSpace(agentID)
		if meta != nil && strings.TrimSpace(meta.AgentID) != "" {
			targetAgent = strings.TrimSpace(meta.AgentID)
		}
		if targetAgent == "" {
			return nil
		}
		env := []string{
			"PODGENTS_VIRTUAL_DESKTOP=1",
			"PODGENTS_VIRTUAL_DESKTOP_MODE=remote",
			"PODGENTS_VIRTUAL_DESKTOP_AGENT_ID=" + targetAgent,
		}
		if meta != nil && strings.TrimSpace(meta.DesktopID) != "" {
			env = append(env, "PODGENTS_VIRTUAL_DESKTOP_ID="+strings.TrimSpace(meta.DesktopID))
		}
		return env
	}
	if mode != v1.VirtualDesktopModeLocal || strings.TrimSpace(e.opts.DataDir) == "" {
		return nil
	}
	env := []string{
		"PODGENTS_VIRTUAL_DESKTOP=1",
		"PODGENTS_VIRTUAL_DESKTOP_MODE=local",
		"PODGENTS_VIRTUAL_DESKTOP_DATA_DIR=" + e.opts.DataDir,
		"PODGENTS_VIRTUAL_DESKTOP_STATE=" + vdesktop.StatePath(e.opts.DataDir),
	}
	if strings.TrimSpace(e.opts.ConfigPath) != "" {
		env = append(env, "PODGENTS_VIRTUAL_DESKTOP_CONFIG="+e.opts.ConfigPath)
	}
	if strings.TrimSpace(runDir) != "" {
		env = append(env, "PODGENTS_VIRTUAL_DESKTOP_WORKSPACE="+runDir)
	}
	return env
}

// shimDirForRun returns the PATH shim directory, falling back to <dataDir>/bin when
// virtual desktop was enabled after daemon startup without any initial shims.
func (e *Executor) shimDirForRun() string {
	if e.isVirtualDesktopEnabled() {
		return e.shimDirForRunMode(v1.VirtualDesktopModeLocal)
	}
	return e.shimDirForRunMode(v1.VirtualDesktopModeNone)
}

func (e *Executor) shimDirForRunMode(mode string) string {
	targetDir := e.opts.ShimDir
	if targetDir == "" && (mode == v1.VirtualDesktopModeLocal || mode == v1.VirtualDesktopModeRemote) && strings.TrimSpace(e.opts.DataDir) != "" {
		targetDir = filepath.Join(e.opts.DataDir, "bin")
	}
	if mode == v1.VirtualDesktopModeRemote && targetDir != "" && strings.TrimSpace(e.opts.CLIPath) != "" {
		_, _ = vdesktop.EnsureShim(targetDir, e.opts.CLIPath)
	}
	return targetDir
}

func (e *Executor) isVirtualDesktopEnabled() bool {
	if e.opts.VirtualDesktopEnabled != nil {
		return e.opts.VirtualDesktopEnabled()
	}
	if strings.TrimSpace(e.opts.DataDir) == "" {
		return false
	}
	st, ok := vdesktop.ReadState(e.opts.DataDir)
	return ok && st.Enabled
}

// repositoryEnv passes the workspace repo cache locations to the agent tool process.
// The shim reads only these; the control plane never receives local absolute paths.
func (e *Executor) repositoryEnv(workspaceID string) []string {
	if workspaceID == "" || e.opts.ShimDir == "" || e.opts.RealGit == "" {
		return nil
	}
	root := filepath.Join(e.layout.Root, workspaceID, "repos")
	return []string{
		"PODGENTS_REPO_ROOT=" + root,
		"PODGENTS_REAL_GIT=" + e.opts.RealGit,
	}
}

// foregroundEnv scopes local foreground approval leases to this run so unreleased leases restore
// user focus automatically when the run finishes or is cancelled.
func (e *Executor) foregroundEnv(lease *v1.RunLease) []string {
	if strings.TrimSpace(os.Getenv(desktopgate.EnvURL)) == "" || strings.TrimSpace(os.Getenv(desktopgate.EnvToken)) == "" {
		return nil
	}
	var env []string
	if lease != nil && strings.TrimSpace(lease.RunID) != "" {
		env = append(env, desktopgate.EnvOwner+"="+lease.RunID)
	}
	if lease != nil && strings.TrimSpace(lease.AgentID) != "" {
		env = append(env, desktopgate.EnvAgentID+"="+strings.TrimSpace(lease.AgentID))
	}
	if lease != nil && strings.TrimSpace(lease.AgentName) != "" {
		env = append(env, desktopgate.EnvAgentName+"="+strings.TrimSpace(lease.AgentName))
	}
	if lease != nil && strings.TrimSpace(lease.TopicID) != "" {
		env = append(env, desktopgate.EnvTopicID+"="+strings.TrimSpace(lease.TopicID))
	}
	if lease != nil && strings.TrimSpace(lease.TopicTitle) != "" {
		env = append(env, desktopgate.EnvTopicTitle+"="+strings.TrimSpace(lease.TopicTitle))
	}
	if strings.TrimSpace(e.opts.RealAgentDesktop) != "" {
		env = append(env, desktopgate.EnvRealBin+"="+e.opts.RealAgentDesktop)
	}
	if strings.TrimSpace(e.opts.RealAgentBrowser) != "" {
		env = append(env, desktopgate.EnvRealBrowserBin+"="+e.opts.RealAgentBrowser)
	}
	return env
}
