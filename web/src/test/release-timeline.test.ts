import { describe, expect, it } from "vitest";

import { buildReleaseTimeline } from "@/components/apps/timeline";
import type { AppDeploy, ReleaseSummary } from "@/lib/delivery";

function deploy(patch: Partial<AppDeploy>): AppDeploy {
  return {
    id: "deploy-1",
    app_id: "app-1",
    environment_id: "env-1",
    mode: "trunk",
    state: "succeeded",
    actor_id: "u1",
    actor_kind: "user",
    created_at: "2026-11-27T08:00:00Z",
    updated_at: "2026-11-27T08:01:00Z",
    ...patch,
  };
}

function release(patch: Partial<ReleaseSummary>): ReleaseSummary {
  return {
    id: "release-1",
    app_id: "app-1",
    environment_id: "env-1",
    state: "succeeded",
    intent: "deploy",
    app_version_id: "version-1",
    app_config_version: 1,
    actor: { kind: "user", id: "u1" },
    targets_total: 1,
    targets_ok: 1,
    targets_failed: 0,
    created_at: "2026-11-27T08:00:00Z",
    ...patch,
  };
}

describe("release history timeline", () => {
  it("adds releases that no deploy row tracks", () => {
    const rows = buildReleaseTimeline(
      [deploy({ id: "deploy-1", release_id: "release-1" })],
      [
        release({ id: "release-1" }),
        release({ id: "release-2", created_at: "2026-11-27T09:00:00Z" }),
      ],
    );

    expect(rows.map((row) => row.kind)).toEqual(["release", "deploy"]);
    const first = rows[0];
    if (!first) throw new Error("missing timeline row");
    if (first.kind === "release") expect(first.release.id).toBe("release-2");
  });

  it("does not show a release twice while its deploy is still running", () => {
    const rows = buildReleaseTimeline(
      [
        deploy({
          id: "deploy-running",
          state: "deploying",
          app_version_id: "version-2",
          created_at: "2026-11-27T10:00:00Z",
        }),
      ],
      [
        release({
          id: "release-running",
          app_version_id: "version-2",
          state: "deploying",
          created_at: "2026-11-27T10:00:05Z",
        }),
        release({
          id: "release-old",
          app_version_id: "version-2",
          created_at: "2026-11-27T08:00:00Z",
        }),
      ],
    );

    expect(rows.map((row) => row.key)).toEqual(["deploy:deploy-running", "release:release-old"]);
  });

  it("sorts both sources newest first", () => {
    const rows = buildReleaseTimeline(
      [
        deploy({ id: "deploy-old", created_at: "2026-11-27T07:00:00Z" }),
        deploy({ id: "deploy-new", created_at: "2026-11-27T10:00:00Z" }),
      ],
      [release({ id: "release-mid", created_at: "2026-11-27T08:00:00Z" })],
    );

    expect(rows.map((row) => row.key)).toEqual([
      "deploy:deploy-new",
      "release:release-mid",
      "deploy:deploy-old",
    ]);
  });
});
