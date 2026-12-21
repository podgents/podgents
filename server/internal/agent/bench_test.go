package agent

import (
	"fmt"
	"testing"
	"time"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/server/internal/machine"
	"github.com/podgents/podgents/server/internal/modelcfg"
)

func TestSameRuntimePoolStructural(t *testing.T) {
	base := RuntimePool{
		SchedulingMode: v1.SchedulePriority,
		Failover:       defaultFailoverPolicy(),
		Slots: []RuntimeSlot{{
			ID: "slot-1", Enabled: true, Priority: 1, Weight: 1,
			RuntimeKind: RuntimeKindMachine, MachineID: "m-1", Tool: "codex",
			Model: "gpt-5", LaunchArgs: []string{"--a", "--b"},
		}},
	}
	same := base
	same.Slots = []RuntimeSlot{base.Slots[0]}
	same.Slots[0].LaunchArgs = []string{"--a", "--b"}
	if !sameRuntimePool(base, same) {
		t.Fatal("identical pools must compare equal")
	}
	diffArg := same
	diffArg.Slots = []RuntimeSlot{base.Slots[0]}
	diffArg.Slots[0].LaunchArgs = []string{"--a", "--c"}
	if sameRuntimePool(base, diffArg) {
		t.Fatal("different launch args must not compare equal")
	}
	if !sameRuntimePool(RuntimePool{}, RuntimePool{}) {
		t.Fatal("empty pools must normalize and compare equal")
	}
}

func TestLocalMachinesByOwnerMatchesLocalMachineOf(t *testing.T) {
	machines := map[string]machineRef{
		"m-revoked": {State: "revoked", OwnerID: "u-1"},
		"m-off-a":   {State: "offline", OwnerID: "u-1"},
		"m-on-b":    {State: "online", OwnerID: "u-1"},
		"m-on-a":    {State: "online", OwnerID: "u-1"},
		"m-u2-off":  {State: "offline", OwnerID: "u-2"},
	}
	idx := localMachinesByOwner(machines)
	for _, userID := range []string{"u-1", "u-2", "u-missing"} {
		wantID, wantOK := localMachineOf(machines, userID)
		gotID, gotOK := resolveLocalMachineWithIndex(machines, idx, userID, "")
		if gotID != wantID || gotOK != wantOK {
			t.Fatalf("user %s: indexed=(%q,%v), want=(%q,%v)", userID, gotID, gotOK, wantID, wantOK)
		}
	}
}

func BenchmarkHydratePoolList(b *testing.B) {
	now := time.Date(2026, 12, 18, 8, 0, 0, 0, time.UTC)
	machines := make(map[string]machineRef, 64)
	for i := range 64 {
		state := "offline"
		if i%2 == 0 {
			state = "online"
		}
		machines[fmt.Sprintf("machine-%03d", i)] = machineRef{
			State:   state,
			OwnerID: fmt.Sprintf("user-%02d", i%16),
			BundledTools: []machine.Tool{{
				Tool: "pi", Installed: true, Version: "1.5.2",
				Capabilities: []machine.Capability{
					{Name: "skills", Status: "supported"},
					{Name: "mcp", Status: "supported"},
					{Name: "model_select", Status: "supported"},
				},
			}},
		}
	}
	ownerIdx := localMachinesByOwner(machines)
	service := modelcfg.View{
		API: modelcfg.APIOpenAICompletions, APIKeyConfigured: true, DefaultModel: "fast",
		Models: []modelcfg.Model{{ID: "fast"}, {ID: "reasoner", Reasoning: true}},
	}
	pool := RuntimePool{
		SchedulingMode: v1.SchedulePriority,
		Failover:       defaultFailoverPolicy(),
		Slots: []RuntimeSlot{
			{ID: "slot-1", Enabled: true, Priority: 1, Weight: 1, RuntimeKind: RuntimeKindLocal, Tool: "pi", Model: "reasoner"},
			{ID: "slot-2", Enabled: true, Priority: 2, Weight: 1, RuntimeKind: RuntimeKindMachine, MachineID: "machine-000", Tool: "pi", Model: "fast"},
		},
	}

	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		for i := range 16 {
			owner := fmt.Sprintf("user-%02d", i)
			_ = hydratePoolWithIndex("agent-1", owner, pool, machines, ownerIdx, nil, nil, service, now)
		}
	}
}

func BenchmarkSameRuntimePool(b *testing.B) {
	a := RuntimePool{
		SchedulingMode: v1.ScheduleWeighted,
		Failover:       defaultFailoverPolicy(),
		Slots: []RuntimeSlot{
			{ID: "slot-1", Enabled: true, Priority: 1, Weight: 2, RuntimeKind: RuntimeKindMachine, MachineID: "m-1", Tool: "codex", Model: "gpt-5", LaunchArgs: []string{"--max-turns", "12"}},
			{ID: "slot-2", Enabled: true, Priority: 2, Weight: 1, RuntimeKind: RuntimeKindOfficial, MachineID: "m-off", Tool: "pi", Model: "reasoner"},
		},
	}
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		if !sameRuntimePool(a, a) {
			b.Fatal("expected equal")
		}
	}
}

func BenchmarkRequireGrantable(b *testing.B) {
	rolePerms := v1.PresetPermissionPoints(v1.RoleAdmin)
	grant := grantablePoints(v1.PresetPermissionPoints(v1.RoleMember))
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		if err := requireGrantable(rolePerms, grant); err != nil {
			b.Fatal(err)
		}
	}
}
