import { describe, expect, it } from "vitest";

import { nodeCountsCurrent, type Cluster } from "@/lib/infra";

const cluster = (overrides: Partial<Cluster>): Cluster => ({
  id: "c1",
  name: "e2e-k3s",
  origin: "created",
  state: "ready",
  node_count: 3,
  ready_node_count: 3,
  version: 1,
  created_at: "2026-11-01T00:00:00Z",
  updated_at: "2026-11-01T00:00:00Z",
  ...overrides,
});

describe("nodeCountsCurrent", () => {
  it("treats counts from a current observation as current", () => {
    expect(nodeCountsCurrent(cluster({ connectivity: { state: "reachable" } }))).toBe(true);
  });

  it("does not treat an unreachable or expired cluster's counts as current", () => {
    expect(nodeCountsCurrent(cluster({ state: "unreachable", connectivity: { state: "unreachable" } }))).toBe(false);
    expect(nodeCountsCurrent(cluster({ connectivity: { state: "stale" } }))).toBe(false);
    expect(nodeCountsCurrent(cluster({ connectivity: { state: "unknown" } }))).toBe(false);
  });

  it("does not treat counts as current when the last answer carried a cluster fault", () => {
    // A 5xx answer proves the API is reachable but does not list nodes, so the counts stay historical.
    expect(
      nodeCountsCurrent(cluster({ state: "degraded", connectivity: { state: "reachable", category: "cluster_fault" } })),
    ).toBe(false);
  });

  it("keeps counts current while the control plane reports an unknown health but still listed nodes", () => {
    expect(
      nodeCountsCurrent(cluster({ state: "degraded", connectivity: { state: "reachable", category: "health_unknown" } })),
    ).toBe(true);
  });
});
