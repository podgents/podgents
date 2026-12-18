import type { AppEnvironmentScope } from "../infra";
import type { MessageKey } from "../messages";
import type { AppEnvConfig } from "./configTypes";
import type { InstanceReport, ResourceSample } from "./releaseTypes";

/** Scope drift, replica previews, instance resource aggregation, and log failure classifiers. */

interface ScopeDelta {
  add: string[];
  exit: string[];
}

export function scopeDelta(scope?: AppEnvironmentScope | null): ScopeDelta {
  if (!scope?.deltas) return { add: [], exit: [] };
  return { add: scope.deltas.add ?? [], exit: scope.deltas.exit ?? [] };
}

interface EffectiveDrift {
  cluster_id: string;
  configVersion: number;
  releaseId?: string;
  inSync: boolean;
}

export function effectiveDrift(config: AppEnvConfig | null, clusterIds: string[]): EffectiveDrift[] {
  const effective = config?.effective ?? [];
  return clusterIds.map((clusterId) => {
    const match = effective.find((item) => item.cluster_id === clusterId);
    if (!match) return { cluster_id: clusterId, configVersion: 0, inSync: false };
    return {
      cluster_id: clusterId,
      configVersion: match.config_version,
      releaseId: match.release_id,
      inSync: config ? match.config_version === config.config_version : false,
    };
  });
}

export function replicaPreview(clusters: { id: string; name: string; current: number }[], next: number) {
  const rows = clusters.map((cluster) => ({ ...cluster, next, delta: next - cluster.current }));
  const currentTotal = rows.reduce((total, row) => total + row.current, 0);
  return { rows, currentTotal, nextTotal: rows.length * next };
}

export interface UsageSample {
  at: string;
  cpuMillicores: number | null;
  memoryBytes: number | null;
  cpuMissing: number;
  memoryMissing: number;
  partial: boolean;
}

export function hasSample(metrics: ResourceSample | undefined, column: "cpu" | "memory"): boolean {
  if (!metrics || metrics.stale) return false;
  return column === "cpu" ? metrics.cpu_millicores !== undefined : metrics.memory_bytes !== undefined;
}

export function sampleReport(report: InstanceReport | null): UsageSample | null {
  if (!report) return null;
  let cpu = 0;
  let memory = 0;
  let cpuPresent = 0;
  let memoryPresent = 0;
  let cpuMissing = 0;
  let memoryMissing = 0;
  const unreadable = report.clusters.some((cluster) => Boolean(cluster.error));
  for (const cluster of report.clusters) {
    for (const pod of cluster.pods) {
      if (hasSample(pod.metrics, "cpu")) {
        cpu += pod.metrics?.cpu_millicores ?? 0;
        cpuPresent += 1;
      } else {
        cpuMissing += 1;
      }
      if (hasSample(pod.metrics, "memory")) {
        memory += pod.metrics?.memory_bytes ?? 0;
        memoryPresent += 1;
      } else {
        memoryMissing += 1;
      }
    }
  }
  const partial = unreadable || cpuMissing > 0 || memoryMissing > 0 || report.completeness !== "complete";
  return {
    at: report.observed_at,
    cpuMillicores: cpuPresent > 0 ? cpu : null,
    memoryBytes: memoryPresent > 0 ? memory : null,
    cpuMissing,
    memoryMissing,
    partial,
  };
}

/** Maps a log read or stream failure reason to its localized message key. */
export function logReasonKey(reason: string | null | undefined): MessageKey {
  switch (reason) {
    case "log_stream_timeout":
      return "apps.ops.logError.reason.log_stream_timeout";
    case "log_stream_canceled":
      return "apps.ops.logError.reason.log_stream_canceled";
    case "log_stream_truncated":
      return "apps.ops.logError.reason.log_stream_truncated";
    case "log_stream_broken":
      return "apps.ops.logError.reason.log_stream_broken";
    case "log_forbidden":
      return "apps.ops.logError.reason.log_forbidden";
    case "log_unavailable":
      return "apps.ops.logError.reason.log_unavailable";
    case "cluster_unreachable":
      return "apps.ops.logError.reason.cluster_unreachable";
    case "pod_or_container_not_found":
    case "not_found":
      return "apps.ops.logError.reason.not_found";
    case "forbidden":
    case "permission_denied":
      return "apps.ops.logError.reason.log_forbidden";
    case "unauthorized":
      return "apps.ops.logError.reason.unauthorized";
    case "streaming_unsupported":
      return "apps.ops.logError.reason.streaming_unsupported";
    case "stream_reconnect_exhausted":
      return "apps.ops.logError.reason.stream_reconnect_exhausted";
    case "stream_error":
    case "network":
    case "TypeError":
      return "apps.ops.logError.reason.network";
    default:
      return "apps.ops.logError.reason.unknown";
  }
}

type LogFailureTone = "err" | "warn" | "neutral";

export function logFailureTone(reason: string | null | undefined): LogFailureTone {
  switch (reason) {
    case "log_stream_canceled":
      return "neutral";
    case "log_stream_truncated":
      return "warn";
    default:
      return "err";
  }
}

export function logRetryable(reason: string | null | undefined, serverRetryable?: boolean | null): boolean {
  if (typeof serverRetryable === "boolean") return serverRetryable;
  switch (reason) {
    case "log_stream_canceled":
    case "log_forbidden":
    case "forbidden":
    case "permission_denied":
    case "unauthorized":
    case "pod_or_container_not_found":
    case "not_found":
    case "streaming_unsupported":
      return false;
    default:
      return true;
  }
}

export function logLevel(text: string): "info" | "warn" | "error" {
  if (/(^|\s|\b)(ERROR|ERR|FATAL|panic)\b/i.test(text)) return "error";
  if (/(^|\s|\b)(WARN|WARNING)\b/i.test(text)) return "warn";
  return "info";
}
