import type { AppBuild, BuildKind, BuildStage, BuildState, BuildStrategy } from "./appTypes";
import type {
  AppEnvChange,
  ChangeKind,
  Release,
  ReleaseIntent,
  ReleaseState,
  ReleaseTarget,
  TargetHealth,
  TargetIngress,
  TargetState,
} from "./releaseTypes";

/** Pure display mappings, status tones, digest formatting, and release phase derivations. */

type DeliveryTone = "ok" | "warn" | "err" | "info" | "run" | "neutral";

const BUILD_STAGE_ORDER: Record<BuildKind, BuildStage[]> = {
  build: ["queued", "preparing", "resolving", "building", "pushing", "succeeded"],
  image: ["queued", "preparing", "inspecting", "succeeded"],
};

export const BUILD_STRATEGY_KEY: Record<BuildStrategy, string> = {
  auto: "apps.buildTarget.strategyAuto",
  round_robin: "apps.buildTarget.strategyRoundRobin",
  preferred: "apps.buildTarget.strategyPreferred",
};

export const BUILD_STAGE_KEY: Record<BuildStage, string> = {
  queued: "apps.build.stage.queued",
  preparing: "apps.build.stage.preparing",
  resolving: "apps.build.stage.resolving",
  merging: "apps.deploy.stage.merging",
  conflict: "apps.deploy.state.conflict",
  building: "apps.build.stage.building",
  pushing: "apps.build.stage.pushing",
  inspecting: "apps.build.stage.inspecting",
  succeeded: "apps.build.stage.succeeded",
  failed: "apps.build.stage.failed",
};

export const BUILD_STATE_KEY: Record<BuildState, string> = {
  queued: "apps.build.state.queued",
  running: "apps.build.state.running",
  conflict: "apps.deploy.state.conflict",
  succeeded: "apps.build.state.succeeded",
  failed: "apps.build.state.failed",
  cancelled: "apps.build.state.cancelled",
  unknown: "apps.build.state.unknown",
};

export const RELEASE_STATE_KEY: Record<ReleaseState, string> = {
  created: "apps.release.state.created",
  deploying: "apps.release.state.deploying",
  succeeded: "apps.release.state.succeeded",
  partial: "apps.release.state.partial",
  failed: "apps.release.state.failed",
};

export const RELEASE_INTENT_KEY: Record<ReleaseIntent, string> = {
  deploy: "apps.release.intent.deploy",
  rollback: "apps.release.intent.rollback",
  retry_failed: "apps.release.intent.retryFailed",
};

export const TARGET_STATE_KEY: Record<TargetState, string> = {
  pending: "apps.target.state.pending",
  deploying: "apps.target.state.deploying",
  verifying: "apps.target.state.verifying",
  succeeded: "apps.target.state.succeeded",
  failed: "apps.target.state.failed",
  unknown: "apps.target.state.unknown",
  exited: "apps.target.state.exited",
};

export const HEALTH_KEY: Record<TargetHealth, string> = {
  unknown: "apps.health.unknown",
  ready: "apps.health.ready",
  not_ready: "apps.health.notReady",
};

export const INGRESS_KEY: Record<TargetIngress, string> = {
  unknown: "apps.ingress.unknown",
  ready: "apps.ingress.ready",
  not_ready: "apps.ingress.notReady",
  not_configured: "apps.ingress.notConfigured",
};

export const CHANGE_KIND_KEY: Record<ChangeKind, string> = {
  release: "apps.change.kind.release",
  rollback: "apps.change.kind.rollback",
  retry_failed: "apps.change.kind.retryFailed",
  restart: "apps.change.kind.restart",
  scale: "apps.change.kind.scale",
};

export function isBuildRunning(build?: AppBuild | null): boolean {
  return Boolean(build && (build.state === "queued" || build.state === "running"));
}

export function isReleaseRunning(state: ReleaseState): boolean {
  return state === "created" || state === "deploying";
}

export function buildTone(state: BuildState): DeliveryTone {
  switch (state) {
    case "succeeded":
      return "ok";
    case "failed":
      return "err";
    case "unknown":
      return "warn";
    case "cancelled":
      return "neutral";
    case "queued":
      return "info";
    case "running":
      return "run";
    default:
      return "neutral";
  }
}

export function releaseTone(state: ReleaseState): DeliveryTone {
  switch (state) {
    case "succeeded":
      return "ok";
    case "partial":
      return "warn";
    case "failed":
      return "err";
    case "deploying":
      return "run";
    default:
      return "info";
  }
}

export function changeTone(state: AppEnvChange["state"]): DeliveryTone {
  switch (state) {
    case "succeeded":
      return "ok";
    case "partial":
      return "warn";
    case "failed":
      return "err";
    default:
      return "run";
  }
}

export function healthTone(health: TargetHealth, stopped = false): DeliveryTone {
  if (stopped) return "neutral";
  if (health === "ready") return "ok";
  if (health === "not_ready") return "err";
  return "warn";
}

export function ingressToneState(ingress: TargetIngress): DeliveryTone {
  if (ingress === "ready") return "ok";
  if (ingress === "not_ready") return "err";
  if (ingress === "not_configured") return "neutral";
  return "warn";
}

function buildStageIndex(build: AppBuild): number {
  const order = BUILD_STAGE_ORDER[build.kind] ?? BUILD_STAGE_ORDER.build;
  const index = order.indexOf(build.stage);
  return index < 0 ? 0 : index;
}

export function buildStages(build: AppBuild): { stage: BuildStage; state: "done" | "active" | "pending" | "failed" }[] {
  const order = BUILD_STAGE_ORDER[build.kind] ?? BUILD_STAGE_ORDER.build;
  const errorIndex = build.error?.stage ? order.indexOf(build.error.stage as BuildStage) : -1;
  const index = build.state === "failed" && errorIndex >= 0 ? errorIndex : buildStageIndex(build);
  const failedAt = build.state === "failed" ? index : -1;
  return order.map((stage, position) => {
    if (build.state === "failed") {
      if (position < failedAt) return { stage, state: "done" as const };
      if (position === failedAt) return { stage, state: "failed" as const };
      return { stage, state: "pending" as const };
    }
    if (build.state === "succeeded") return { stage, state: "done" as const };
    if (position < index) return { stage, state: "done" as const };
    if (position === index) return { stage, state: build.state === "queued" ? ("pending" as const) : ("active" as const) };
    return { stage, state: "pending" as const };
  });
}

export function shortId(id?: string | null): string {
  if (!id) return "—";
  return id.replace(/^[a-z]+-/i, "").slice(0, 6);
}

export function shortDigest(digest?: string | null, head = 8, tail = 4): string {
  if (!digest) return "—";
  const value = digest.startsWith("sha256:") ? digest.slice(7) : digest;
  if (value.length <= head + tail + 1) return value;
  return `${value.slice(0, head)}…${value.slice(-tail)}`;
}

export function digestOf(ref?: string | null): string {
  if (!ref) return "—";
  const at = ref.indexOf("@");
  return shortDigest(at >= 0 ? ref.slice(at + 1) : ref);
}

export function targetReplicas(target: ReleaseTarget, release?: Release | null): number {
  if (typeof target.replicas === "number") return target.replicas;
  const match = release?.snapshot.targets?.find((item) => item.cluster_id === target.cluster_id);
  return match?.replicas ?? 0;
}

export function readyReplicas(target: ReleaseTarget): number {
  const value = target.evidence?.ready_replicas;
  return typeof value === "number" ? value : 0;
}

export function targetStopped(target: ReleaseTarget): boolean {
  return target.evidence?.stopped === true;
}

interface ReleasePhase {
  key: "prepare" | "deploy" | "health" | "ingress";
  state: "done" | "active" | "partial" | "pending" | "skipped";
  detailKey: string;
  detailParams: Record<string, number | string>;
}

/** Derives the four release progress phases (prepare, deploy, health, ingress) from server target state. */
export function releasePhases(release: Release): ReleasePhase[] {
  const targets = release.targets ?? [];
  const total = targets.length;
  const deployed = targets.filter((target) => target.state === "succeeded" || target.state === "exited").length;
  const failed = targets.filter((target) => target.state === "failed").length;
  const active = targets.filter((target) => target.state === "deploying" || target.state === "verifying").length;
  const ready = targets.filter((target) => target.health === "ready" && !targetStopped(target)).length;
  const stopped = targets.filter((target) => targetStopped(target)).length;
  const ingressTotal = targets.filter((target) => target.ingress !== "not_configured" && target.state !== "exited").length;
  const ingressReady = targets.filter((target) => target.ingress === "ready").length;
  const running = isReleaseRunning(release.state);
  const exitedCount = targets.filter((target) => target.state === "exited").length;

  const prepare: ReleasePhase = {
    key: "prepare",
    state: release.reasons.length > 0 ? "partial" : "done",
    detailKey: release.reasons.length > 0 ? "apps.release.phase.prepareBlocked" : "apps.release.phase.prepareDone",
    detailParams: {},
  };

  const deploy: ReleasePhase = {
    key: "deploy",
    state:
      total === 0
        ? "pending"
        : failed > 0
          ? "partial"
          : deployed === total
            ? "done"
            : running
              ? "active"
              : "partial",
    detailKey: "apps.release.phase.deployDetail",
    detailParams: { done: deployed - exitedCount, total: total - exitedCount },
  };
  if (active > 0 && deploy.state !== "partial") deploy.state = "active";

  const health: ReleasePhase = {
    key: "health",
    state:
      total === 0
        ? "pending"
        : ready === total || stopped + ready === total
          ? "done"
          : failed > 0 || release.state === "failed"
            ? "partial"
            : running && deployed < total
              ? "pending"
              : "partial",
    detailKey: stopped > 0 ? "apps.release.phase.healthStopped" : "apps.release.phase.healthDetail",
    detailParams: stopped > 0 ? { stopped, total } : { ready, total },
  };

  const ingress: ReleasePhase = {
    key: "ingress",
    state: ingressTotal === 0 ? "skipped" : ingressReady === ingressTotal ? "done" : running ? "pending" : "partial",
    detailKey: ingressTotal === 0 ? "apps.release.phase.ingressNone" : "apps.release.phase.ingressDetail",
    detailParams: { ready: ingressReady, total: ingressTotal },
  };

  return [prepare, deploy, health, ingress];
}
