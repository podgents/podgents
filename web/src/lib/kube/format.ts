import type { KubeResourceKind } from "./types";

const EVENT_KIND_TO_RESOURCE = new Map<string, KubeResourceKind>([
  ["pod", "pods"],
  ["deployment", "deployments"],
  ["statefulset", "statefulsets"],
  ["daemonset", "daemonsets"],
  ["job", "jobs"],
  ["cronjob", "cronjobs"],
  ["service", "services"],
  ["ingress", "ingresses"],
  ["configmap", "configmaps"],
  ["secret", "secrets"],
  ["persistentvolumeclaim", "pvcs"],
  ["node", "nodes"],
  ["namespace", "namespaces"],
]);

/** Maps a Kubernetes Event involvedObject.kind string to a navigable resource kind. */
export function mapEventKindToResource(kind: string): KubeResourceKind | null {
  return EVENT_KIND_TO_RESOURCE.get(kind.toLowerCase()) ?? null;
}

/** Formats CPU millicores compactly as cores or millicores. */
export function formatKubeCpu(millicores?: number | null): string {
  if (millicores == null || Number.isNaN(millicores)) return "—";
  if (millicores >= 1000) {
    const cores = millicores / 1000;
    return `${Number.isInteger(cores) ? cores : cores.toFixed(1)}C`;
  }
  return `${Math.round(millicores)}m`;
}

/** Formats memory byte counts into KiB, MiB, or GiB. */
export function formatKubeMemory(bytes?: number | null): string {
  if (bytes == null || Number.isNaN(bytes) || bytes <= 0) return "—";
  const gib = bytes / (1024 * 1024 * 1024);
  if (gib >= 1) return `${gib >= 10 ? gib.toFixed(1) : gib.toFixed(2)} GiB`;
  const mib = bytes / (1024 * 1024);
  if (mib >= 1) return `${Math.round(mib)} MiB`;
  return `${Math.round(bytes / 1024)} KiB`;
}
