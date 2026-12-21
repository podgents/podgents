package run

import (
	"testing"
	"time"

	"github.com/google/uuid"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/server/internal/agent"
	"github.com/podgents/podgents/server/internal/machine"
)

func TestChoosePoolSlotModesAndFailover(t *testing.T) {
	now := time.Date(2026, 11, 20, 8, 0, 0, 0, time.UTC)
	slots := []agent.RuntimeSlot{
		{ID: "s1", Enabled: true, Priority: 1, Weight: 1, MachineID: "m1", Tool: "claude-code"},
		{ID: "s2", Enabled: true, Priority: 2, Weight: 3, MachineID: "m2", Tool: "codex"},
		{ID: "s3", Enabled: true, Priority: 3, Weight: 1, MachineID: "m3", Tool: "gemini"},
	}
	baseCandidates := func() []slotCandidate {
		return []slotCandidate{
			{Index: 0, Slot: slots[0], MachineID: "m1", MachineOnline: true, MachineCapacity: 4, MachineActive: 2, ToolReady: true, QuotaRemainingPct: 30},
			{Index: 1, Slot: slots[1], MachineID: "m2", MachineOnline: true, MachineCapacity: 4, MachineActive: 1, ToolReady: true, QuotaRemainingPct: 85},
			{Index: 2, Slot: slots[2], MachineID: "m3", MachineOnline: true, MachineCapacity: 4, MachineActive: 0, ToolReady: true, QuotaRemainingPct: 60},
		}
	}

	// Priority picks s1.
	chosen, ok := choosePoolSlot(agent.RuntimePool{SchedulingMode: v1.SchedulePriority, Slots: slots}, 0, baseCandidates(), nil, "", now)
	if !ok || chosen.Slot.ID != "s1" {
		t.Fatalf("priority expected s1, got %+v ok=%v", chosen.Slot.ID, ok)
	}

	// Round robin cycles across eligible slots.
	for i, want := range []string{"s1", "s2", "s3", "s1"} {
		chosen, ok = choosePoolSlot(agent.RuntimePool{SchedulingMode: v1.ScheduleRoundRobin, Slots: slots}, i, baseCandidates(), nil, "", now)
		if !ok || chosen.Slot.ID != want {
			t.Fatalf("rr[%d] expected %s, got %s", i, want, chosen.Slot.ID)
		}
	}

	// Weighted distributes proportional to weight (1:3:1 -> s1, s2, s2, s2, s3).
	var weightedPicks []string
	for i := 0; i < 5; i++ {
		chosen, _ = choosePoolSlot(agent.RuntimePool{SchedulingMode: v1.ScheduleWeighted, Slots: slots}, i, baseCandidates(), nil, "", now)
		weightedPicks = append(weightedPicks, chosen.Slot.ID)
	}
	if got := weightedPicks; got[0] != "s1" || got[1] != "s2" || got[2] != "s2" || got[3] != "s2" || got[4] != "s3" {
		t.Fatalf("unexpected weighted distribution: %v", weightedPicks)
	}

	// Least loaded picks m3 (0/4 active).
	chosen, ok = choosePoolSlot(agent.RuntimePool{SchedulingMode: v1.ScheduleLeastLoaded, Slots: slots}, 0, baseCandidates(), nil, "", now)
	if !ok || chosen.Slot.ID != "s3" {
		t.Fatalf("least_loaded expected s3, got %s", chosen.Slot.ID)
	}

	// Quota aware picks s2 (85% remaining).
	chosen, ok = choosePoolSlot(agent.RuntimePool{SchedulingMode: v1.ScheduleQuotaAware, Slots: slots}, 0, baseCandidates(), nil, "", now)
	if !ok || chosen.Slot.ID != "s2" {
		t.Fatalf("quota_aware expected s2, got %s", chosen.Slot.ID)
	}

	// Cross-tool failover skips excluded s1 and picks s2.
	chosen, ok = choosePoolSlot(agent.RuntimePool{
		SchedulingMode: v1.SchedulePriority,
		Failover:       agent.FailoverPolicy{Enabled: true, AllowCrossTool: true},
		Slots:          slots,
	}, 0, baseCandidates(), map[string]bool{"s1": true}, "claude-code", now)
	if !ok || chosen.Slot.ID != "s2" {
		t.Fatalf("cross-tool failover expected s2, got %s ok=%v", chosen.Slot.ID, ok)
	}

	// Same-tool failover rejects different tools when AllowCrossTool is false.
	_, ok = choosePoolSlot(agent.RuntimePool{
		SchedulingMode: v1.SchedulePriority,
		Failover:       agent.FailoverPolicy{Enabled: true, AllowCrossTool: false},
		Slots:          slots,
	}, 0, baseCandidates(), map[string]bool{"s1": true}, "claude-code", now)
	if ok {
		t.Fatal("expected no slot when AllowCrossTool=false and other slots have different tools")
	}

	// A spent quota never removes a slot: the tool itself reports the failure.
	cands := baseCandidates()
	cands[0].QuotaRemainingPct = 0
	future := now.Add(5 * time.Minute)
	cands[1].CooldownUntil = &future
	chosen, ok = choosePoolSlot(agent.RuntimePool{SchedulingMode: v1.SchedulePriority, Slots: slots}, 0, cands, nil, "", now)
	if !ok || chosen.Slot.ID != "s1" {
		t.Fatalf("expected s1 with no quota left, got %s ok=%v", chosen.Slot.ID, ok)
	}

	// quota_aware ranks a spent quota last without dropping it.
	cands = baseCandidates()
	cands[2].QuotaRemainingPct = 0
	chosen, ok = choosePoolSlot(agent.RuntimePool{SchedulingMode: v1.ScheduleQuotaAware, Slots: slots}, 0, cands, nil, "", now)
	if !ok || chosen.Slot.ID != "s2" {
		t.Fatalf("quota_aware expected s2 over a slot with no quota left, got %s ok=%v", chosen.Slot.ID, ok)
	}
}

func TestCopySlotIDsNeverReturnsNil(t *testing.T) {
	for _, input := range [][]string{nil, {}} {
		got := copySlotIDs(input)
		if got == nil {
			t.Fatalf("copySlotIDs(%#v) returned nil; want non-nil empty slice", input)
		}
		if len(got) != 0 {
			t.Fatalf("copySlotIDs(%#v) len = %d; want 0", input, len(got))
		}
	}
	src := []string{"slot-a", "slot-b"}
	got := copySlotIDs(src)
	got[0] = "changed"
	if src[0] != "slot-a" {
		t.Fatalf("copySlotIDs aliased input slice: src=%v got=%v", src, got)
	}
}

func TestSingleSlotTransientRetryNotBlockedByCooldown(t *testing.T) {
	f := newRetryFixture(t, "podgents_single_slot_retry_it")
	now := time.Now().UTC()
	if _, err := f.pool.Exec(f.ctx, `
		UPDATE machines SET daemon_state = 'online', last_seen_at = $2, capacity = 2,
		       tools = '[{"tool":"pi","installed":true,"version_supported":true}]'::jsonb
		WHERE id = $1`, f.machineID, now); err != nil {
		t.Fatal(err)
	}
	poolJSON := `{"scheduling_mode":"priority","failover":{"enabled":true,"allow_cross_tool":true,"max_attempts":3,"cooldown_seconds":300},"slots":[{"id":"primary","enabled":true,"priority":1,"weight":1,"runtime_kind":"machine","machine_id":"` + f.machineID + `","tool":"pi","model":"","thinking_level":"","fast_mode":false,"launch_args":[]}]}`
	if _, err := f.pool.Exec(f.ctx, `
		UPDATE agents SET machine_id = $2, runtime_pool = $3::jsonb WHERE id = $1`,
		f.agentID, f.machineID, poolJSON); err != nil {
		t.Fatal(err)
	}
	var workID, runID, attemptID string
	if err := f.pool.QueryRow(f.ctx, `
		INSERT INTO topic_work_items
			(workspace_id, topic_id, round_id, agent_id, source_event_key, triggers,
			 input_watermark, origin_user_id, state, claimed_at)
		VALUES ($1,$2,$3,$4,$5,'{mention}',1,$6,'claimed',$7)
		RETURNING id::text`,
		f.workspace, f.topicID, f.roundID, f.agentID, "msg:"+uuid.NewString(), f.userID, now).Scan(&workID); err != nil {
		t.Fatal(err)
	}
	if err := f.pool.QueryRow(f.ctx, `
		INSERT INTO runs
			(workspace_id, topic_id, round_id, agent_id, machine_id, target_slot_id, work_item_id,
			 correlation_id, trigger, input_watermark, origin_user_id, config_version, state, attempt_count)
		VALUES ($1,$2,$3,$4,$5,'primary',$6,$7,'free',1,$8,1,'running',1)
		RETURNING id::text`,
		f.workspace, f.topicID, f.roundID, f.agentID, f.machineID, workID, uuid.NewString(), f.userID).Scan(&runID); err != nil {
		t.Fatal(err)
	}
	if err := f.pool.QueryRow(f.ctx, `
		INSERT INTO run_attempts
			(workspace_id, run_id, attempt_no, state, daemon_instance, machine_id, slot_id, tool,
			 model, config_version, prefix_hash, session_ref, dir_ref, lease_expires_at, started_at)
		VALUES ($1,$2,1,'running','d-1',$3,'primary','pi','',1,'h','s','d',$4,$5)
		RETURNING id::text`,
		f.workspace, runID, f.machineID, now.Add(time.Minute), now).Scan(&attemptID); err != nil {
		t.Fatal(err)
	}
	if _, err := f.pool.Exec(f.ctx, `UPDATE runs SET current_attempt_id = $2 WHERE id = $1`, runID, attemptID); err != nil {
		t.Fatal(err)
	}

	cred := machine.Credential{WorkspaceID: f.workspace, MachineID: f.machineID, OS: "darwin", Capacity: 2}
	resp, err := f.runs.ReportResult(f.ctx, cred, runID, v1.RunResultRequest{
		AttemptID:      attemptID,
		DaemonInstance: "d-1",
		State:          v1.AttemptResultFailed,
		Failure: &v1.RunFailure{
			Stage:     "tool",
			Reason:    "tool_timeout",
			Retryable: true,
		},
	}, RequestMeta{RequestID: "req-1"})
	if err != nil {
		t.Fatalf("ReportResult failed: %v", err)
	}
	if resp.State != string(v1.RunQueued) {
		t.Fatalf("State = %s, want queued", resp.State)
	}

	var targetSlot string
	var savedAttempted []string
	var stateCount int
	if err := f.pool.QueryRow(f.ctx, `SELECT coalesce(target_slot_id, ''), attempted_slot_ids FROM runs WHERE id = $1`, runID).Scan(&targetSlot, &savedAttempted); err != nil {
		t.Fatal(err)
	}
	if targetSlot != "" {
		t.Fatalf("expected target_slot_id cleared on retry, got %q", targetSlot)
	}
	if err := f.pool.QueryRow(f.ctx, `SELECT count(*) FROM agent_runtime_slot_states WHERE agent_id = $1 AND cooldown_until > $2`, f.agentID, now).Scan(&stateCount); err != nil {
		t.Fatal(err)
	}
	if stateCount != 0 {
		t.Fatalf("expected no active 300s cooldown on single-slot retry, got %d", stateCount)
	}

	tx, err := f.pool.Begin(f.ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback(f.ctx)
	slotID, ok, err := f.runs.selectSlotForMachineTx(f.ctx, tx, cred, nil, f.agentID, savedAttempted, targetSlot, 2, 0, now.Add(6*time.Second))
	if err != nil {
		t.Fatalf("selectSlotForMachineTx error: %v", err)
	}
	if !ok || slotID != "primary" {
		t.Fatalf("expected immediate retry selection of primary slot after backoff, got ok=%v slot=%q", ok, slotID)
	}
}

func TestLocalRuntimeReadinessUsesTheBundledPi(t *testing.T) {
	local := agent.RuntimeSlot{ID: "local", RuntimeKind: agent.RuntimeKindLocal, Tool: "pi"}
	bundled := machine.Tool{Tool: "pi", Installed: true}

	// The machine catalog only lists what the user installed; the local runtime still has its Pi.
	snap := machineSnapshot{
		Tools:        []machine.Tool{{Tool: "pi", Installed: false}},
		BundledTools: []machine.Tool{bundled},
	}
	if !isSlotToolReady(local, snap) {
		t.Fatal("local runtime must be ready with the bundled Pi")
	}

	// A Daemon that predates the separate catalog reports the app's Pi as a machine tool.
	snap = machineSnapshot{Tools: []machine.Tool{bundled}}
	if !isSlotToolReady(local, snap) {
		t.Fatal("local runtime must stay ready on a Daemon without a bundled catalog")
	}

	// The bundled Pi has no account; its readiness never depends on login state.
	anonymous := false
	snap = machineSnapshot{BundledTools: []machine.Tool{{Tool: "pi", Installed: true, Authenticated: &anonymous}}}
	if !isSlotToolReady(local, snap) {
		t.Fatal("the bundled Pi must not require a login")
	}

	// A machine slot still reads the machine catalog only.
	machineSlot := agent.RuntimeSlot{ID: "m1", RuntimeKind: agent.RuntimeKindMachine, Tool: "pi"}
	if isSlotToolReady(machineSlot, machineSnapshot{BundledTools: []machine.Tool{bundled}}) {
		t.Fatal("a machine slot must not fall back to the bundled catalog")
	}
}

func TestExhaustedToolQuotaKeepsSlotsRunnable(t *testing.T) {
	f := newRetryFixture(t, "podgents_quota_not_blocking_it")
	now := time.Now().UTC()
	if _, err := f.pool.Exec(f.ctx, `
		UPDATE machines SET daemon_state = 'online', last_seen_at = $2, capacity = 2,
		       tools = '[{"tool":"pi","installed":true,"version_supported":true}]'::jsonb
		WHERE id = $1`, f.machineID, now); err != nil {
		t.Fatal(err)
	}
	poolJSON := `{"scheduling_mode":"priority","failover":{"enabled":true,"allow_cross_tool":true,"max_attempts":3,"cooldown_seconds":300},"slots":[{"id":"primary","enabled":true,"priority":1,"weight":1,"runtime_kind":"machine","machine_id":"` + f.machineID + `","tool":"pi","model":"","thinking_level":"","fast_mode":false,"launch_args":[]}]}`
	if _, err := f.pool.Exec(f.ctx, `
		UPDATE agents SET machine_id = $2, runtime_pool = $3::jsonb WHERE id = $1`,
		f.agentID, f.machineID, poolJSON); err != nil {
		t.Fatal(err)
	}
	if _, err := f.pool.Exec(f.ctx, `
		INSERT INTO machine_tool_quotas (workspace_id, machine_id, tool, status, windows)
		VALUES ($1, $2, 'pi', 'exhausted',
		        '[{"key":"weekly","label":"7d","used_percent":100,"remaining_percent":0}]'::jsonb)`,
		f.workspace, f.machineID); err != nil {
		t.Fatal(err)
	}

	cred := machine.Credential{WorkspaceID: f.workspace, MachineID: f.machineID, OS: "darwin", Capacity: 2}
	tx, err := f.pool.Begin(f.ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback(f.ctx)

	// Pool scheduling must still offer the slot.
	slotID, ok, err := f.runs.selectSlotForMachineTx(f.ctx, tx, cred, nil, f.agentID, nil, "", 2, 0, now)
	if err != nil {
		t.Fatalf("selectSlotForMachineTx error: %v", err)
	}
	if !ok || slotID != "primary" {
		t.Fatalf("expected primary slot with an exhausted quota, got ok=%v slot=%q", ok, slotID)
	}

	// An explicit target slot must stay selectable too.
	slotID, ok, err = f.runs.selectSlotForMachineTx(f.ctx, tx, cred, nil, f.agentID, nil, "primary", 2, 0, now)
	if err != nil {
		t.Fatalf("selectSlotForMachineTx error: %v", err)
	}
	if !ok || slotID != "primary" {
		t.Fatalf("expected targeted primary slot with an exhausted quota, got ok=%v slot=%q", ok, slotID)
	}
}

func TestMultiDeviceLocalSlotSelection(t *testing.T) {
	machines := map[string]machineSnapshot{
		"mac": {
			ID: "mac", Kind: "desktop", OwnerID: "u1", Online: true, Capacity: 1,
			BundledTools: []machine.Tool{{Tool: "pi", Installed: true}},
		},
		"win": {
			ID: "win", Kind: "desktop", OwnerID: "u1", Online: true, Capacity: 1,
			BundledTools: []machine.Tool{{Tool: "pi", Installed: true}},
		},
	}
	pool := agent.RuntimePool{
		SchedulingMode: v1.SchedulePriority,
		Failover:       agent.FailoverPolicy{Enabled: true, MaxAttempts: 2},
		Slots: []agent.RuntimeSlot{{
			ID: "primary", Enabled: true, Priority: 1, Weight: 1,
			RuntimeKind: agent.RuntimeKindLocal, MachineID: "mac", Tool: "pi",
		}},
	}

	candidates := resolveSlotCandidates(pool, "u1", machines, map[string]*time.Time{}, "win", 1, 0)
	chosen, ok := choosePoolSlot(pool, 0, candidates, map[string]bool{}, "", time.Now())
	if !ok || chosen.MachineID != "mac" {
		t.Fatalf("chosen = %+v (ok=%v), want bound mac device", chosen, ok)
	}
	if chosen.MachineID == "win" {
		t.Fatal("a slot pinned to mac must not select windows")
	}
}
