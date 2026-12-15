import { afterEach, describe, expect, it, vi } from "vitest";

import { ForegroundGate, type ForegroundStageState } from "../src/foreground-gate";
import type { DesktopWindowTarget } from "../src/stage-capture";

const activeGates: ForegroundGate[] = [];

afterEach(async () => {
  while (activeGates.length > 0) {
    await activeGates.pop()!.dispose();
  }
});

function createGate(options?: {
  initialRequireApproval?: boolean;
  focused?: DesktopWindowTarget | null;
  fallback?: DesktopWindowTarget | null;
}) {
  let focusedWindow: DesktopWindowTarget | null = options?.focused ?? {
    appName: "Visual Studio Code",
    windowId: "w-101",
    windowTitle: "main.ts",
  };
  const focusCalls: DesktopWindowTarget[] = [];
  const states: Array<ForegroundStageState | null> = [];
  const gate = new ForegroundGate({
    initialRequireApproval: options?.initialRequireApproval ?? true,
    captureFocusedWindow: vi.fn(async () => focusedWindow),
    focusWindow: vi.fn(async (target) => {
      focusCalls.push(target);
      focusedWindow = target;
      return true;
    }),
    resolveFallbackTarget: () => options?.fallback ?? null,
    onStateChange: (next) => states.push(next),
    pendingPollMs: 0,
    noticeDurationMs: 0,
  });
  activeGates.push(gate);
  return {
    gate,
    focusCalls,
    states,
    setFocused: (next: DesktopWindowTarget | null) => {
      focusedWindow = next;
    },
  };
}

describe("ForegroundGate", () => {
  it("requests approval, switches to target app, and restores the previous window on release", async () => {
    const { gate, focusCalls } = createGate();

    const pendingPromise = gate.acquire({
      app: "Notes",
      windowId: "w-202",
      reason: "Export report",
      ownerId: "run-1",
    });

    await vi.waitFor(() => {
      const st = gate.stageState();
      expect(st?.kind).toBe("pending");
      if (st?.kind === "pending") expect(st.previousApp).toBe("Visual Studio Code");
    });
    expect(focusCalls).toHaveLength(0);

    const pending = gate.stageState();
    expect(pending?.kind).toBe("pending");
    await expect(gate.approve(pending?.kind === "pending" ? pending.id : undefined)).resolves.toBe(true);

    const acquired = await pendingPromise;
    expect(acquired).toMatchObject({
      ok: true,
      status: "approved",
      target_app: "Notes",
      previous_app: "Visual Studio Code",
      focused: true,
    });
    expect(focusCalls).toEqual([{ appName: "Notes", windowId: "w-202" }]);

    const released = await gate.release({
      leaseId: acquired.ok ? acquired.lease_id : undefined,
    });
    expect(released).toEqual({
      ok: true,
      status: "released",
      restored: true,
      previous_app: "Visual Studio Code",
    });
    expect(focusCalls).toHaveLength(2);
    expect(focusCalls[1]).toMatchObject({ appName: "Visual Studio Code", windowId: "w-101" });
    expect(gate.stageState()).toMatchObject({
      kind: "notice",
      outcome: "restored",
      previousApp: "Visual Studio Code",
    });
  });

  it("denies pending requests without changing focus", async () => {
    const { gate, focusCalls } = createGate();
    const pendingPromise = gate.acquire({ app: "Slack", ownerId: "run-2" });

    await vi.waitFor(() => expect(gate.stageState()?.kind).toBe("pending"));
    expect(gate.deny()).toBe(true);

    const result = await pendingPromise;
    expect(result).toMatchObject({
      ok: false,
      status: "denied",
      code: "FOREGROUND_DENIED",
    });
    expect(focusCalls).toHaveLength(0);
    expect(gate.stageState()).toMatchObject({ kind: "notice", outcome: "denied" });
  });

  it("revokes an active lease and restores focus immediately when reclaimed by the user", async () => {
    const { gate, focusCalls } = createGate();
    const promise = gate.acquire({ app: "Notes", ownerId: "run-3" });
    await vi.waitFor(() => expect(gate.stageState()?.kind).toBe("pending"));
    await gate.approve();
    const acquired = await promise;
    expect(acquired.ok).toBe(true);
    const leaseId = acquired.ok ? acquired.lease_id : "";

    expect(gate.check({ leaseId, app: "Notes" }).active).toBe(true);
    await expect(gate.reclaim()).resolves.toBe(true);

    expect(gate.check({ leaseId })).toEqual({ ok: false, active: false, revoked: true });
    expect(gate.check({ ownerId: "run-3" })).toEqual({ ok: false, active: false, revoked: true });
    expect(focusCalls.at(-1)).toMatchObject({ appName: "Visual Studio Code", windowId: "w-101" });
    expect(gate.stageState()).toMatchObject({ kind: "notice", outcome: "reclaimed" });

    // Explicit release clears owner-level revocation while keeping the reclaimed lease ID revoked.
    await gate.release({ ownerId: "run-3" });
    expect(gate.check({ ownerId: "run-3" })).toEqual({ ok: true, active: false, revoked: false });
    expect(gate.check({ leaseId })).toEqual({ ok: false, active: false, revoked: true });
  });

  it("clears owner revocation after explicit re-approval and prompts even when auto-approval is off", async () => {
    const { gate } = createGate({ initialRequireApproval: false });
    const first = await gate.acquire({ app: "Notes", ownerId: "run-reapprove" });
    expect(first.ok).toBe(true);
    const oldLeaseId = first.ok ? first.lease_id : "";

    await gate.reclaim();
    expect(gate.check({ ownerId: "run-reapprove" })).toEqual({ ok: false, active: false, revoked: true });

    const secondPromise = gate.acquire({ app: "Notes", ownerId: "run-reapprove" });
    await vi.waitFor(() => expect(gate.stageState()?.kind).toBe("pending"));
    await gate.approve();
    const second = await secondPromise;
    expect(second.ok).toBe(true);

    expect(gate.check({ ownerId: "run-reapprove", app: "Notes" })).toMatchObject({
      ok: true,
      active: true,
      revoked: false,
      lease_id: second.ok ? second.lease_id : "",
    });
    expect(gate.check({ leaseId: oldLeaseId })).toEqual({ ok: false, active: false, revoked: true });
  });

  it("treats normal lease TTL expiration as inactive rather than revoked", async () => {
    vi.useFakeTimers();
    try {
      const { gate, focusCalls } = createGate({ initialRequireApproval: false });
      const acquired = await gate.acquire({ app: "Notes", ownerId: "run-ttl", ttlMs: 10_000 });
      expect(acquired.ok).toBe(true);
      const leaseId = acquired.ok ? acquired.lease_id : "";

      await vi.advanceTimersByTimeAsync(10_000);

      expect(gate.check({ leaseId })).toEqual({ ok: true, active: false, revoked: false });
      expect(gate.check({ ownerId: "run-ttl" })).toEqual({ ok: true, active: false, revoked: false });
      expect(focusCalls.at(-1)).toMatchObject({ appName: "Visual Studio Code", windowId: "w-101" });
      expect(gate.stageState()).toMatchObject({ kind: "notice", outcome: "restored" });
    } finally {
      vi.useRealTimers();
    }
  });

  it("cancels both current pending and subsequent queued requests for the same owner on release", async () => {
    const { gate } = createGate();
    const first = gate.acquire({ app: "Notes", ownerId: "run-q" });
    const second = gate.acquire({ app: "Finder", ownerId: "run-q" });
    const other = gate.acquire({ app: "Calendar", ownerId: "run-other" });

    await vi.waitFor(() => expect(gate.stageState()?.kind).toBe("pending"));

    await gate.release({ ownerId: "run-q" });

    await expect(first).resolves.toMatchObject({ ok: false, status: "cancelled", code: "FOREGROUND_CANCELLED" });
    await expect(second).resolves.toMatchObject({ ok: false, status: "cancelled", code: "FOREGROUND_CANCELLED" });
    expect(gate.stageState()).toMatchObject({ kind: "pending", appName: "Calendar" });

    gate.deny();
    await expect(other).resolves.toMatchObject({ ok: false, status: "denied" });
  });

  it("reuses the active lease for the same owner and app, and preserves original previous window across app switches", async () => {
    const { gate, focusCalls } = createGate();
    const firstP = gate.acquire({ app: "Notes", ownerId: "run-4" });
    await vi.waitFor(() => expect(gate.stageState()?.kind).toBe("pending"));
    await gate.approve();
    const first = await firstP;
    expect(first.ok).toBe(true);

    const reused = await gate.acquire({ app: "notes", ownerId: "run-4" });
    expect(reused).toMatchObject({
      ok: true,
      reused: true,
      lease_id: first.ok ? first.lease_id : "",
    });
    expect(focusCalls).toHaveLength(1);

    const secondP = gate.acquire({ app: "Finder", ownerId: "run-4" });
    await vi.waitFor(() => {
      const st = gate.stageState();
      expect(st?.kind).toBe("pending");
      if (st?.kind === "pending") expect(st.appName).toBe("Finder");
    });
    await gate.approve();
    const second = await secondP;
    expect(second).toMatchObject({
      ok: true,
      target_app: "Finder",
      previous_app: "Visual Studio Code",
    });

    await gate.release({ ownerId: "run-4" });
    expect(focusCalls.at(-1)).toMatchObject({ appName: "Visual Studio Code", windowId: "w-101" });
  });

  it("switches immediately when approval is disabled while still restoring focus on release", async () => {
    const { gate, focusCalls } = createGate({ initialRequireApproval: false });
    const acquired = await gate.acquire({ app: "Notes", ownerId: "run-5" });
    expect(acquired).toMatchObject({
      ok: true,
      target_app: "Notes",
      previous_app: "Visual Studio Code",
    });
    expect(focusCalls).toHaveLength(1);

    await gate.release({ ownerId: "run-5" });
    expect(focusCalls.at(-1)).toMatchObject({ appName: "Visual Studio Code", windowId: "w-101" });
  });

  it("cancels pending requests on abort and protects HTTP endpoints with a bearer token", async () => {
    const { gate } = createGate({ fallback: { appName: "Calendar", windowId: "w-77" } });
    const creds = await gate.start();

    const unauth = await fetch(`${creds.url}/v1/foreground/status`);
    expect(unauth.status).toBe(401);

    const abortController = new AbortController();
    const abortedPromise = gate.acquire({ command: "mouse-click", ownerId: "run-6" }, abortController.signal);
    await vi.waitFor(() => {
      const st = gate.stageState();
      expect(st?.kind).toBe("pending");
      if (st?.kind === "pending") expect(st.appName).toBe("Calendar");
    });
    abortController.abort();
    await expect(abortedPromise).resolves.toMatchObject({ ok: false, code: "FOREGROUND_CANCELLED" });
    expect(gate.stageState()).toBeNull();

    const acqFetch = fetch(`${creds.url}/v1/foreground/acquire`, {
      method: "POST",
      headers: {
        Authorization: `Bearer ${creds.token}`,
        "Content-Type": "application/json",
      },
      body: JSON.stringify({ app: "Notes", owner_id: "http-run" }),
    });
    await vi.waitFor(() => expect(gate.stageState()?.kind).toBe("pending"));
    await gate.approve();
    const acqRes = await acqFetch;
    expect(acqRes.status).toBe(200);
    const acqBody = (await acqRes.json()) as { ok: boolean; lease_id: string };
    expect(acqBody.ok).toBe(true);

    const relRes = await fetch(`${creds.url}/v1/foreground/release`, {
      method: "POST",
      headers: {
        Authorization: `Bearer ${creds.token}`,
        "Content-Type": "application/json",
      },
      body: JSON.stringify({ lease_id: acqBody.lease_id }),
    });
    expect(relRes.status).toBe(200);
    expect(await relRes.json()).toMatchObject({ ok: true, status: "released", restored: true });
  });

  it("rejects lease reuse across mismatched windows/apps and updates live command telemetry", async () => {
    const { gate, states } = createGate({ initialRequireApproval: true });

    const acquirePromise = gate.acquire({
      app: "Notes",
      windowId: "w-100",
      ownerId: "run-42",
      agentId: "agent-42",
      agentName: "OpsBot",
      topicId: "topic-42",
      command: "focus-window",
    });

    expect(gate.stageState()).toMatchObject({
      kind: "pending",
      appName: "Notes",
      agentId: "agent-42",
      topicId: "topic-42",
    });
    await gate.approve();
    const acq = await acquirePromise;
    expect(acq.ok).toBe(true);

    // Different window ID must not silently reuse the active lease.
    const diffWindow = gate.check({ ownerId: "run-42", app: "Notes", windowId: "w-200", heartbeat: true });
    expect(diffWindow.active).toBe(false);

    // Different app must not silently reuse the active lease.
    const diffApp = gate.check({ ownerId: "run-42", app: "Slack", heartbeat: true });
    expect(diffApp.active).toBe(false);

    // Matching target reuses the lease and updates live command telemetry.
    const sameTarget = gate.check({
      ownerId: "run-42",
      app: "Notes",
      windowId: "w-100",
      command: "type",
      reason: "Enter summary",
      heartbeat: true,
    });
    expect(sameTarget.active).toBe(true);
    expect(gate.stageState()).toMatchObject({
      kind: "active",
      appName: "Notes",
      agentId: "agent-42",
      command: "type",
      reason: "Enter summary",
    });
    expect(states.at(-1)).toMatchObject({ kind: "active", command: "type" });
  });
});
