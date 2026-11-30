import type { AppDeploy, ReleaseSummary } from "@/lib/delivery";

/** One row in the deploy history: a unified deploy attempt or a release without a deploy record. */
export type TimelineEntry =
  | { kind: "deploy"; key: string; at: string; deploy: AppDeploy }
  | { kind: "release"; key: string; at: string; release: ReleaseSummary };

/** Merges deploy attempts with releases that were created outside the unified deploy flow. */
export function buildReleaseTimeline(deploys: AppDeploy[], releases: ReleaseSummary[]): TimelineEntry[] {
  const trackedReleases = new Set(
    deploys.map((deploy) => deploy.release_id).filter((id): id is string => Boolean(id)),
  );
  // A deploy links its release only after the rollout finishes. Hide that release while the
  // same deploy is still running so one deploy never appears as two rows.
  const runningDeploys = new Map<string, string>();
  for (const deploy of deploys) {
    if (!deploy.app_version_id) continue;
    if (deploy.state !== "building" && deploy.state !== "deploying") continue;
    const key = `${deploy.environment_id}:${deploy.app_version_id}`;
    const startedAt = runningDeploys.get(key);
    if (!startedAt || deploy.created_at > startedAt) runningDeploys.set(key, deploy.created_at);
  }
  const entries: TimelineEntry[] = [
    ...deploys.map((deploy) => ({
      kind: "deploy" as const,
      key: `deploy:${deploy.id}`,
      at: deploy.created_at,
      deploy,
    })),
    ...releases
      .filter((release) => {
        if (trackedReleases.has(release.id)) return false;
        const startedAt = runningDeploys.get(`${release.environment_id}:${release.app_version_id}`);
        return !startedAt || release.created_at < startedAt;
      })
      .map((release) => ({
        kind: "release" as const,
        key: `release:${release.id}`,
        at: release.created_at,
        release,
      })),
  ];
  return entries.sort((a, b) => b.at.localeCompare(a.at) || b.key.localeCompare(a.key));
}
