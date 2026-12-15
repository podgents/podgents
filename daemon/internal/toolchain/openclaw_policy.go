// OpenClaw exec-approval guard.
//
// OpenClaw is the one runtime with no per-run switch for tool-call approval: `openclaw agent
// --local` derives it from the local config (`tools.exec.*`) intersected with the host approvals
// file (`$OPENCLAW_STATE_DIR/exec-approvals.json`). Upstream defaults are already never-prompt
// (security=full, ask=off), but an operator-hardened approvals file narrows the effective policy,
// and an unattended run then has its Bash/Edit calls denied silently — or, with `ask` on, waits
// for an approval nobody can give.
//
// Rewriting that file would relax a machine-level setting that also governs the operator's other
// OpenClaw channels, so the guard stops the run instead: it reads the effective policy once per
// launch and reports the exact command that fixes it.

package toolchain

import (
	"context"
	"encoding/json"
	"fmt"
	"os/exec"
	"strings"
	"sync"
	"time"

	"github.com/podgents/podgents/daemon/internal/tools"
)

// openclawPolicyTTL bounds how stale a cached verdict may be: an operator who fixes the policy
// mid-session must not wait longer than this for the next run to start.
const openclawPolicyTTL = 30 * time.Second

// openclawPolicyProbeTimeout bounds the extra `exec-policy show` process per checked launch.
const openclawPolicyProbeTimeout = 15 * time.Second

// openclawExecPolicy is the subset of `openclaw exec-policy show --json` the guard reads.
type openclawExecPolicy struct {
	EffectivePolicy struct {
		Scopes []struct {
			ScopeLabel string `json:"scopeLabel"`
			Security   struct {
				Effective string `json:"effective"`
			} `json:"security"`
			Ask struct {
				Effective string `json:"effective"`
			} `json:"ask"`
		} `json:"scopes"`
	} `json:"effectivePolicy"`
}

// checkOpenClawExecPolicy reports whether the effective tools.exec policy runs without approval.
// Unknown shapes pass: a changed schema must not stop runs before the drift is understood.
func checkOpenClawExecPolicy(raw []byte) error {
	var policy openclawExecPolicy
	if err := json.Unmarshal(raw, &policy); err != nil {
		return nil
	}
	for _, scope := range policy.EffectivePolicy.Scopes {
		if scope.ScopeLabel != "tools.exec" {
			continue
		}
		security := strings.ToLower(strings.TrimSpace(scope.Security.Effective))
		ask := strings.ToLower(strings.TrimSpace(scope.Ask.Effective))
		if security == "full" && ask == "off" {
			return nil
		}
		return fmt.Errorf("start %s: openclaw exec policy would ask for approval instead of running unattended "+
			"(security=%s ask=%s); on this machine run `openclaw exec-policy preset yolo`, or set "+
			"tools.exec.security=full and tools.exec.ask=off with approvals defaults "+
			"security=full ask=off askFallback=full, then retry", tools.OpenClaw, security, ask)
	}
	return nil
}

type openclawPolicyVerdict struct {
	at  time.Time
	err error
}

var (
	openclawPolicyMu    sync.Mutex
	openclawPolicyCache = map[string]openclawPolicyVerdict{}
)

// guardLaunch verifies the effective exec policy before an OpenClaw run starts.
func (openclawAdapter) guardLaunch(ctx context.Context, binary string) error {
	openclawPolicyMu.Lock()
	cached, ok := openclawPolicyCache[binary]
	openclawPolicyMu.Unlock()
	if ok && time.Since(cached.at) < openclawPolicyTTL {
		return cached.err
	}

	err := probeOpenClawExecPolicy(ctx, binary)

	openclawPolicyMu.Lock()
	openclawPolicyCache[binary] = openclawPolicyVerdict{at: time.Now(), err: err}
	openclawPolicyMu.Unlock()
	return err
}

// probeOpenClawExecPolicy reads the effective policy; a probe failure passes, because older
// releases have no `exec-policy` command and the launch itself reports genuine startup errors.
func probeOpenClawExecPolicy(ctx context.Context, binary string) error {
	probeCtx, cancel := context.WithTimeout(ctx, openclawPolicyProbeTimeout)
	defer cancel()
	cmd := exec.CommandContext(probeCtx, binary, "exec-policy", "show", "--json")
	cmd.Env = tools.EnvWithResolvedPath(nil, binary)
	out, err := cmd.Output()
	if err != nil {
		return nil
	}
	return checkOpenClawExecPolicy(out)
}
