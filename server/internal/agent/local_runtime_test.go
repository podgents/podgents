package agent

import (
	"testing"
	"time"

	"github.com/podgents/podgents/server/internal/machine"
	"github.com/podgents/podgents/server/internal/modelcfg"
)

// A local-runtime Agent runs on its creator's computer: the device is resolved from the owner, and
// a missing or offline device must be explained instead of silently using another machine.
func TestLocalMachineOfPicksTheOwnersActiveDevice(t *testing.T) {
	machines := map[string]machineRef{
		"old":    {State: "revoked", OwnerID: "user-1"},
		"laptop": {State: "online", OwnerID: "user-1"},
		"other":  {State: "online", OwnerID: "user-2"},
	}

	id, ok := localMachineOf(machines, "user-1")
	if !ok || id != "laptop" {
		t.Fatalf("local machine = %q (%v), want the owner's active device", id, ok)
	}
	if _, ok := localMachineOf(machines, "user-3"); ok {
		t.Fatal("a user without a device must not resolve to someone else's machine")
	}

	// Explicit machine binding picks that device and refuses revoked or foreign devices.
	machines["windows"] = machineRef{State: "online", OwnerID: "user-1"}
	if got, ok := resolveLocalMachine(machines, "user-1", "windows"); !ok || got != "windows" {
		t.Fatalf("resolveLocalMachine = %q (%v), want explicit windows device", got, ok)
	}
	if _, ok := resolveLocalMachine(machines, "user-1", "old"); ok {
		t.Fatal("revoked device must not resolve even when another device is online")
	}
	if _, ok := resolveLocalMachine(machines, "user-1", "other"); ok {
		t.Fatal("foreign device must not resolve for another owner")
	}
}

func TestLocalRuntimeSummaryExplainsMissingDevice(t *testing.T) {
	summary, model := localRuntimeSummary("", false, "fast", map[string]machineRef{}, configuredService())

	if !model.Configured {
		t.Fatal("the model service is configured; the summary must say so")
	}
	if summary.MachineState != "missing" {
		t.Fatalf("machine state = %q, want missing", summary.MachineState)
	}
	if len(summary.Blockers) == 0 || summary.Blockers[0].Reason != "local_runtime_unavailable" {
		t.Fatalf("blockers = %+v, want local_runtime_unavailable", summary.Blockers)
	}
}

func TestLocalRuntimeSummaryExplainsADeviceThatNeverReported(t *testing.T) {
	machines := map[string]machineRef{
		"laptop": {State: "unknown", OwnerID: "user-1"},
	}
	summary, _ := localRuntimeSummary("laptop", true, "fast", machines, configuredService())

	if len(summary.Blockers) == 0 || summary.Blockers[0].Reason != "local_runtime_offline" {
		t.Fatalf("blockers = %+v, want local_runtime_offline first", summary.Blockers)
	}
	for _, blocker := range summary.Blockers {
		if blocker.Field == "tool" {
			t.Fatalf("blockers = %+v, an offline device must not report a tool verdict", summary.Blockers)
		}
	}
}

func TestLocalRuntimeSummaryKeepsToolStateOnAnOnlineDevice(t *testing.T) {
	machines := map[string]machineRef{
		"laptop": {
			State: "online",
			Tools: []machine.Tool{{Tool: "pi", Installed: false, Reason: "not_installed"}},
		},
	}
	summary, _ := localRuntimeSummary("laptop", true, "fast", machines, configuredService())

	if len(summary.Blockers) == 0 || summary.Blockers[0].Reason != "tool_not_installed" {
		t.Fatalf("blockers = %+v, want the reported tool state", summary.Blockers)
	}
}

func TestLocalRuntimeSummaryReportsAnOfflineDevice(t *testing.T) {
	machines := map[string]machineRef{
		"laptop": {
			State: "offline",
			Tools: []machine.Tool{{
				Tool: "pi", Installed: true, Version: "1.5.2",
				Capabilities: []machine.Capability{{Name: "skills", Status: "supported"}},
			}},
		},
	}
	summary, _ := localRuntimeSummary("laptop", true, "fast", machines, configuredService())

	reasons := map[string]bool{}
	for _, blocker := range summary.Blockers {
		reasons[blocker.Reason] = true
	}
	if !reasons["local_runtime_offline"] {
		t.Fatalf("blockers = %+v, want local_runtime_offline", summary.Blockers)
	}
	if summary.Tool == nil || summary.Tool.Version != "1.5.2" {
		t.Fatalf("tool = %+v, want the reported bundled Pi", summary.Tool)
	}
}

func TestModelServiceSummaryFlagsAModelOutsideTheService(t *testing.T) {
	service := modelcfg.View{
		API: modelcfg.APIOpenAICompletions, APIKeyConfigured: true,
		Models: []modelcfg.Model{{ID: "fast"}},
	}
	_, blockers := modelServiceSummary(service, "missing")
	if len(blockers) != 1 || blockers[0].Reason != "model_unavailable" {
		t.Fatalf("blockers = %+v, want model_unavailable", blockers)
	}
}

func TestMachineOnlineStateUsesLastHeartbeat(t *testing.T) {
	now := time.Date(2026, 11, 17, 10, 0, 0, 0, time.UTC)
	recent := now.Add(-30 * time.Second)
	stale := now.Add(-5 * time.Minute)
	if got := machineOnlineState(nil, now, 90*time.Second); got != "unknown" {
		t.Fatalf("never seen = %q, want unknown", got)
	}
	if got := machineOnlineState(&recent, now, 90*time.Second); got != "online" {
		t.Fatalf("recent heartbeat = %q, want online", got)
	}
	if got := machineOnlineState(&stale, now, 90*time.Second); got != "offline" {
		t.Fatalf("stale heartbeat = %q, want offline", got)
	}
}

// The local runtime runs the Pi shipped with the desktop app: its own report wins over the
// machine catalog, which lists only the clients the user installed.
func TestBundledRuntimeToolsPreferTheAppCatalog(t *testing.T) {
	entry := machineRef{
		Tools:        []machine.Tool{{Tool: "pi", Installed: true, Version: "0.9.0"}},
		BundledTools: []machine.Tool{{Tool: "pi", Installed: true, Version: "1.5.2"}},
	}
	tools := bundledRuntimeTools(entry)
	if len(tools) != 1 || tools[0].Version != "1.5.2" {
		t.Fatalf("tools = %+v, want the bundled Pi", tools)
	}
}

func TestLocalRuntimeSummaryUsesTheBundledPi(t *testing.T) {
	machines := map[string]machineRef{
		"laptop": {
			State:        "online",
			Tools:        []machine.Tool{{Tool: "pi", Installed: false, Reason: "not_installed"}},
			BundledTools: []machine.Tool{{Tool: "pi", Installed: true, Version: "1.5.2"}},
		},
	}
	summary, _ := localRuntimeSummary("laptop", true, "fast", machines, configuredService())

	if summary.Tool == nil || summary.Tool.Version != "1.5.2" {
		t.Fatalf("tool = %+v, want the bundled Pi", summary.Tool)
	}
	for _, blocker := range summary.Blockers {
		if blocker.Field == "tool" {
			t.Fatalf("blockers = %+v, a user without Pi still has the bundled runtime", summary.Blockers)
		}
	}
}

func TestLegacyDesktopPiOnlyWhenTheBundledCatalogIsMissing(t *testing.T) {
	if !legacyDesktopPi("desktop", false, "pi") {
		t.Fatal("a desktop Daemon without a bundled catalog must keep the workspace model endpoint")
	}
	if legacyDesktopPi("desktop", true, "pi") {
		t.Fatal("a Daemon with a bundled catalog keeps Pi on the machine catalog")
	}
	if legacyDesktopPi("user", false, "pi") {
		t.Fatal("only the desktop app ships a Pi")
	}
}
