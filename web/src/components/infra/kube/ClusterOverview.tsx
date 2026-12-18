import type { ReactNode } from "react";
import { AlertTriangle, ArrowRight, Boxes, CheckCircle2, Cpu, HardDrive, Lock, LockOpen, Plus, Server } from "lucide-react";

import { SectionCard } from "@/components/shell/ModulePage";
import { Button } from "@/components/ui/button";
import { StatusDot, Tag } from "@/components/ui/pill";
import type { Machine } from "@/lib/catalog";
import { cn } from "@/lib/cn";
import { useI18n } from "@/lib/i18n";
import { isNodeJoinSupported, type Cluster, type ClusterNode, type ClusterOperation } from "@/lib/infra";
import { formatKubeCpu, formatKubeMemory, mapEventKindToResource, type KubeClusterSummary, type KubeTopologyNode } from "@/lib/kube";
import { useFormat } from "@/lib/useFormat";
import { NodeTable } from "../NodeTable";
import { EmptyBox, SectionListCard } from "../primitives";
import { OperationRow, StatePill } from "../shared";
import { ActionIcon, Fact, MonoTag, podTone, SpinnerBox, StatusPill } from "./kubeShared";
import type { InspectorTarget } from "./ResourceInspectorSheet";

type Tone = "ok" | "warn" | "err" | "neutral";
const TONE: Record<string, Tone> = { reachable: "ok", supported: "ok", granted: "ok", unreachable: "err", unsupported: "err", denied: "err", expired: "err", stale: "warn", expiring: "warn" };
const CHIP_TONE = {
  err: "border-err-line bg-err-bg/60 text-err hover:bg-err-bg", warn: "border-warn-line bg-warn-bg/60 text-warn hover:bg-warn-bg",
  ok: "border-line bg-surface text-ink-2 hover:border-sage-300 hover:text-ink", off: "border-line-soft bg-surface-3/60 text-ink-3 hover:border-line-2",
} as const;

const pct = (u?: number | null, tot?: number) => (u != null && tot && tot > 0 ? Math.min(100, Math.round((u / tot) * 100)) : null);
const resLabel = (u: number | null | undefined, a: number | undefined, cap: number | undefined, fmt: (v?: number | null) => string) =>
  u != null && a ? `${fmt(u)} / ${fmt(a)}` : fmt(cap);
const cpuMemRows = (uCpu?: number | null, aCpu?: number, cCpu?: number, uMem?: number | null, aMem?: number, cMem?: number) => [
  ["CPU", Cpu, resLabel(uCpu, aCpu, cCpu, formatKubeCpu), pct(uCpu, aCpu)],
  ["MEM", HardDrive, resLabel(uMem, aMem, cMem, formatKubeMemory), pct(uMem, aMem)],
] as const;

const Bar = ({ percent, className }: { percent: number | null; className: string }) => (
  <div className={cn("overflow-hidden rounded-full bg-surface-3", className)}>
    {percent != null ? <div className={cn("h-full rounded-full transition-all", percent >= 85 ? "bg-err" : percent >= 70 ? "bg-warn" : "bg-brand-400")} style={{ width: `${percent}%` }} /> : null}
  </div>
);

const PulseCard = ({ label, badge, value, suffix, accent, suffixClass, onClick, children }: {
  label: string; badge: ReactNode; value: ReactNode; suffix?: string; accent?: string; suffixClass?: string; onClick: () => void; children: ReactNode;
}) => (
  <button type="button" onClick={onClick}
    className="group flex flex-col gap-2.5 rounded-xl border border-line bg-surface p-4 text-left transition-colors hover:border-line-2 focus-visible:outline-none focus-visible:shadow-ring">
    <div className="flex items-center justify-between gap-2"><span className="text-micro font-medium text-ink-3">{label}</span>{badge}</div>
    <div className="flex items-baseline gap-1.5 font-mono tabular-nums">
      <span className={cn("text-[24px] font-semibold leading-none text-ink", accent)}>{value}</span>
      {suffix ? <span className={cn("text-small text-ink-4", suffixClass)}>{suffix}</span> : null}
    </div>
    {children}
  </button>
);

interface Props {
  cluster: Cluster; clusters: Cluster[]; machines: Machine[]; nodes: ClusterNode[]; nodesCurrent: boolean;
  operations: ClusterOperation[]; environmentsOfCluster: { id: string; name: string }[];
  summary: KubeClusterSummary | null; loadingPlatform: boolean; loadingKube: boolean; closed: boolean;
  canManage: boolean; canJoinNode: boolean; namespaceFilter: string;
  onJoinNode: () => void; onInspect: (t: InspectorTarget) => void; onToggleCordon: (n: string, u: boolean) => void;
  onOpenOperation: (op: ClusterOperation) => void; onNavigateTab: (tab: "workloads" | "nodes" | "events" | "ops") => void; onReloadPlatform: () => void;
}

/** Live cluster control tower: telemetry cards, node-pod topology, facts, warnings, and operations. */
export function ClusterOverview(p: Props) {
  const { t } = useI18n(), format = useFormat();
  const { cluster, summary, closed } = p;
  const capabilities = Object.values(cluster.capabilities ?? {}), conn = cluster.connectivity, counts = summary?.counts;
  const readyNodes = counts?.nodes_ready ?? cluster.ready_node_count ?? 0, totalNodes = counts?.nodes_total ?? cluster.node_count ?? p.nodes.length;
  const podsTotal = counts?.pods_total ?? 0, podsRunning = counts?.pods_running ?? 0, warnCount = counts?.warning_events ?? 0;
  const podSegs = [[podsRunning, "bg-ok", "", true], [counts?.pods_pending ?? 0, "bg-warn", "text-warn", false], [counts?.pods_failed ?? 0, "bg-err", "text-err", false], [counts?.pods_succeeded ?? 0, "bg-ink-4", "", false]] as const;
  const clusterRows = cpuMemRows(summary?.metrics_available ? summary.usage?.cpu_millicores : null, summary?.allocatable.cpu_millicores, summary?.capacity.cpu_millicores, summary?.metrics_available ? summary.usage?.memory_bytes : null, summary?.allocatable.memory_bytes, summary?.capacity.memory_bytes);
  const topoNodes = summary?.nodes ?? [], hasLiveTopology = !closed && topoNodes.length > 0;
  const partialErrorKeys = Object.keys(summary?.partial_errors ?? {}).filter((k) => k !== "node_metrics");
  const credState = cluster.credential_state;
  const credLabel = t(credState === "expired" || credState === "expiring" ? `infra.cluster.credentialState.${credState}` : cluster.credential_configured ? "infra.cluster.credentialConfigured" : "infra.cluster.credentialMissing");

  const facts: [string, string | ReactNode, boolean?][] = [
    ["infra.cluster.api", cluster.api_server || "—", true],
    ["infra.cluster.distribution", cluster.distribution || "—", true],
    ["infra.cluster.ingressClass", cluster.ingress_class || "—", true],
    ...(cluster.ingress_mode ? [["infra.cluster.ingressMode", t(`infra.precheck.ingressMode.${cluster.ingress_mode}`)] as [string, string]] : []),
    ...(cluster.ingress_upstreams?.length ? [["infra.cluster.ingressUpstreams", cluster.ingress_upstreams.join(" · "), true] as [string, string, boolean]] : []),
    ["infra.cluster.credential", <div className="mt-1 flex flex-wrap items-center gap-1.5"><StatusPill tone={TONE[credState ?? ""] ?? (cluster.credential_configured ? "ok" : "warn")}>{credLabel}</StatusPill>{cluster.credential_expires_at ? <MonoTag>{t("infra.cluster.credentialExpiresAt", { time: format.relative(cluster.credential_expires_at) })}</MonoTag> : null}</div>],
    ["infra.cluster.support", cluster.support ? <StatusPill tone={TONE[cluster.support.state] ?? "warn"}>{t(`infra.cluster.support.${cluster.support.state}`)}</StatusPill> : <span className="text-mini text-ink-3">—</span>],
    ["infra.cluster.environments", p.environmentsOfCluster.length ? <div className="mt-1 flex flex-wrap gap-1">{p.environmentsOfCluster.map((env) => <a key={env.id} href={`#/infra/environments/${env.id}`}><Tag className="transition-colors hover:border-sage-300">{env.name}</Tag></a>)}</div> : <span className="text-mini text-ink-4">—</span>],
  ];

  return (
    <div className="flex flex-col gap-4">
      {partialErrorKeys.length > 0 ? (
        <div className="flex items-center gap-2 rounded-xl border border-warn-line bg-warn-bg/60 px-3.5 py-2 text-tiny text-ink-2">
          <AlertTriangle className="h-4 w-4 flex-none text-warn" aria-hidden="true" /><span>{t("infra.k8s.partialRbac", { resources: partialErrorKeys.join(", ") })}</span>
        </div>
      ) : null}

      {!closed ? (
        <div className="grid gap-3 sm:grid-cols-2 desk:grid-cols-4">
          <PulseCard label={t("infra.k8s.metric.nodes")} badge={<StatusDot tone={totalNodes === 0 ? "off" : readyNodes === totalNodes ? "ok" : "warn"} />} value={readyNodes} suffix={`/ ${totalNodes}`} onClick={() => p.onNavigateTab("nodes")}>
            <div className="flex flex-col gap-1.5 pt-0.5">
              {clusterRows.map(([k, Icon, label, percent]) => (
                <div key={k} className="flex items-center gap-1.5"><Icon className="h-3 w-3 text-ink-4" aria-hidden="true" /><Bar percent={percent} className="h-1.5 flex-1" /><span className="flex-none font-mono text-[11px] tabular-nums text-ink-3">{label}</span></div>
              ))}
            </div>
          </PulseCard>
          <PulseCard label={t("infra.k8s.metric.pods")} badge={<Boxes className="h-3.5 w-3.5 text-ink-4 transition-colors group-hover:text-ink-2" aria-hidden="true" />} value={p.loadingKube && !summary ? "—" : podsRunning} suffix={summary ? `/ ${podsTotal}` : undefined} onClick={() => p.onNavigateTab("workloads")}>
            <div className="flex flex-col gap-1.5 pt-0.5">
              <div className="flex h-2 w-full overflow-hidden rounded-full bg-surface-3">{podsTotal > 0 ? podSegs.map(([n, dot], i) => n > 0 ? <div key={i} className={dot} style={{ width: `${(n / podsTotal) * 100}%` }} /> : null) : null}</div>
              <div className="flex flex-wrap items-center gap-x-2.5 gap-y-0.5 font-mono text-[11px] tabular-nums text-ink-3">
                {podSegs.map(([n, dot, txt, always], i) => always || n > 0 ? <span key={i} className={cn("inline-flex items-center gap-1", txt)}><span className={cn("size-1.5 rounded-full", dot)} />{n}</span> : null)}
              </div>
            </div>
          </PulseCard>
          <PulseCard label={t("infra.k8s.metric.workloads")} badge={<Server className="h-3.5 w-3.5 text-ink-4 transition-colors group-hover:text-ink-2" aria-hidden="true" />} value={counts ? counts.deployments_total + counts.statefulsets_total + counts.daemonsets_total : "—"} suffix={counts ? `${counts.namespaces} ns` : undefined} suffixClass="text-micro" onClick={() => p.onNavigateTab("workloads")}>
            <div className="flex flex-wrap items-center gap-1.5 pt-0.5 font-mono text-[11px] tabular-nums">
              {([["Deploy", counts?.deployments_ready, counts?.deployments_total], ["STS", counts?.statefulsets_ready, counts?.statefulsets_total], ["DS", counts?.daemonsets_ready, counts?.daemonsets_total]] as const).map(([n, r, tot]) => (
                <Tag key={n} className="h-[20px] px-1.5 text-[11px]">{n} {counts ? `${r}/${tot}` : "—"}</Tag>
              ))}
            </div>
          </PulseCard>
          <PulseCard label={t("infra.k8s.metric.warnings")} badge={warnCount > 0 ? <AlertTriangle className="h-3.5 w-3.5 text-warn" aria-hidden="true" /> : <CheckCircle2 className="h-3.5 w-3.5 text-ok" aria-hidden="true" />} value={counts ? counts.warning_events : "—"} accent={warnCount > 0 ? "text-warn" : undefined} onClick={() => p.onNavigateTab("events")}>
            <div className="truncate pt-0.5 text-micro text-ink-3">{summary?.recent_warnings?.[0] ? `${summary.recent_warnings[0].reason} · ${summary.recent_warnings[0].involved_name}` : t("infra.k8s.noWarnings")}</div>
          </PulseCard>
        </div>
      ) : null}

      <SectionCard title={t("infra.node.title")} count={hasLiveTopology ? topoNodes.length : p.nodes.length} bodyClassName="p-4"
        action={p.canJoinNode && isNodeJoinSupported(cluster.distribution) ? <Button size="sm" onClick={p.onJoinNode} disabled={closed}><Plus className="ic" aria-hidden="true" />{t("infra.node.join")}</Button> : null}>
        {hasLiveTopology ? (
          <div className="grid gap-3 desk:grid-cols-2">
            {topoNodes.map((node) => <NodeTopologyCard key={node.name} node={node} namespaceFilter={p.namespaceFilter} canManage={p.canManage} onInspect={p.onInspect} onToggleCordon={p.onToggleCordon} />)}
          </div>
        ) : p.loadingPlatform ? <SpinnerBox size={20} className="py-8" /> : p.nodes.length === 0 ? (
          <EmptyBox title={t("infra.node.empty")} hint={t("infra.node.emptyHint")} center />
        ) : <NodeTable nodes={p.nodes} clusters={p.clusters} machines={p.machines} showCluster={false} observed={p.nodesCurrent} onChanged={p.onReloadPlatform} />}
      </SectionCard>

      <div className="grid gap-4 desk:grid-cols-2">
        <SectionCard title={t("infra.cluster.overview")} bodyClassName="flex flex-col gap-4 p-[18px]"
          action={<StatePill tone={TONE[conn?.state ?? ""] ?? "neutral"}>{t(`infra.cluster.connectivity.${conn?.state ?? "unknown"}`)}</StatePill>}>
          <div className="grid grid-cols-2 gap-x-4 gap-y-3">
            {facts.map(([k, val, mono]) => typeof val === "string" ? <Fact key={k} label={t(k)} value={val} mono={mono} /> : <Fact key={k} label={t(k)}>{val}</Fact>)}
          </div>
          {conn?.category ? (
            <div className="flex flex-wrap items-center gap-2 rounded-lg bg-surface-2 px-3 py-2 text-tiny text-ink-2">
              <span>{t(`infra.cluster.category.${conn.category}`)}</span>
              {conn.detail ? <span className="text-ink-3">· {conn.detail}</span> : null}
              {conn.checked_at ? <span className="ml-auto text-micro text-ink-4">{t("infra.cluster.checked", { time: format.relative(conn.checked_at) })}</span> : null}
            </div>
          ) : null}
          {capabilities.length > 0 ? (
            <div className="flex flex-wrap gap-1.5 border-t border-line-soft pt-3">
              {capabilities.map((cap) => <Tag key={cap.name} className="h-[22px] gap-1.5"><StatusDot tone={(TONE[cap.state] as "ok" | "err") ?? "warn"} /><span className="font-mono text-micro">{cap.name}</span></Tag>)}
            </div>
          ) : null}
        </SectionCard>

        <div className="flex flex-col gap-4">
          {!closed ? (
            <SectionListCard
              title={t("infra.k8s.recentWarnings")} count={warnCount} items={(summary?.recent_warnings ?? []).slice(0, 5)} emptyText={t("infra.k8s.noWarnings")}
              action={<Button size="sm" variant="ghost" onClick={() => p.onNavigateTab("events")}>{t("infra.k8s.viewAllEvents")}<ArrowRight className="ic h-3.5 w-3.5" aria-hidden="true" /></Button>}
              renderItem={(ev, idx) => {
                const k = mapEventKindToResource(ev.involved_kind);
                return (
                  <button key={`${ev.name}-${idx}`} type="button" disabled={!k}
                    onClick={() => k && p.onInspect({ kind: k, namespace: ev.involved_namespace || ev.namespace, name: ev.involved_name })}
                    className="flex w-full items-start gap-2.5 px-[18px] py-2.5 text-left text-mini transition-colors hover:bg-surface-2 disabled:cursor-default disabled:hover:bg-transparent">
                    <StatusPill tone="warn" className="mt-0.5 flex-none">{ev.reason}</StatusPill>
                    <div className="min-w-0 flex-1">
                      <div className="truncate font-mono text-tiny font-medium text-ink">{ev.involved_kind}/{ev.involved_name}</div>
                      <div className="line-clamp-1 text-tiny text-ink-3">{ev.message}</div>
                    </div>
                    <span className="flex-none font-mono text-micro text-ink-4">{ev.last_timestamp ? format.relative(ev.last_timestamp) : ""}</span>
                  </button>
                );
              }}
            />
          ) : null}
          <SectionListCard title={t("infra.cluster.operations")} count={p.operations.length} items={p.operations.slice(0, 5)}
            emptyText={t("infra.cluster.noOperations")} renderItem={(op) => <OperationRow key={op.id} op={op} onOpen={p.onOpenOperation} />} />
        </div>
      </div>
    </div>
  );
}

function NodeTopologyCard({ node, namespaceFilter, canManage, onInspect, onToggleCordon }: {
  node: KubeTopologyNode; namespaceFilter: string; canManage: boolean; onInspect: (t: InspectorTarget) => void; onToggleCordon: (n: string, u: boolean) => void;
}) {
  const { t } = useI18n();
  const visiblePods = namespaceFilter === "_all" ? node.pods : node.pods.filter((p) => p.namespace === namespaceFilter);
  const gauges = [
    ...cpuMemRows(node.usage_cpu_millicores, node.allocatable_cpu_millicores, node.capacity_cpu_millicores, node.usage_memory_bytes, node.allocatable_memory_bytes, node.capacity_memory_bytes).map(([l, , v, pc]) => [l, v, pc] as const),
    ["PODS", node.capacity_pods > 0 ? `${node.pod_count} / ${node.capacity_pods}` : String(node.pod_count), pct(node.pod_count, node.capacity_pods)] as const,
  ];

  return (
    <div className="flex flex-col gap-3 rounded-xl border border-line bg-surface-2/60 p-3.5 transition-colors hover:border-line-2">
      <div className="flex flex-wrap items-center gap-2">
        <StatusDot tone={node.ready ? "ok" : "err"} />
        <button type="button" onClick={() => onInspect({ kind: "nodes", name: node.name })} className="min-w-0 truncate font-mono text-small font-semibold text-ink hover:text-brand-600 focus-visible:outline-none focus-visible:shadow-ring">{node.name}</button>
        <Tag className="h-[18px] text-micro">{t(node.role === "control_plane" ? "infra.node.roleShort.controlPlane" : "infra.node.roleShort.worker")}</Tag>
        {!node.schedulable ? <StatusPill tone="warn">{t("infra.node.unschedulable")}</StatusPill> : null}
        {node.internal_ip ? <span className="ml-auto hidden font-mono text-micro text-ink-4 sm:inline">{node.internal_ip}</span> : null}
        {canManage ? <ActionIcon label={t(node.schedulable ? "infra.k8s.action.cordon" : "infra.k8s.action.uncordon")} icon={node.schedulable ? Lock : LockOpen} className={node.internal_ip ? "" : "ml-auto"} iconClass={node.schedulable ? "text-ink-3" : "text-warn"} onClick={() => onToggleCordon(node.name, node.schedulable)} /> : null}
      </div>
      <div className="grid grid-cols-1 gap-2 sm:grid-cols-3">
        {gauges.map(([label, value, percent]) => (
          <div key={label} className="flex min-w-0 flex-col gap-1 rounded-lg border border-line-soft bg-surface px-2.5 py-1.5">
            <div className="flex items-center justify-between gap-1 text-[10px] font-medium text-ink-4"><span>{label}</span>{percent != null ? <span className="font-mono tabular-nums text-ink-3">{percent}%</span> : null}</div>
            <div className="truncate font-mono text-[11px] font-medium tabular-nums text-ink" title={value}>{value}</div>
            <Bar percent={percent} className="h-1 w-full" />
          </div>
        ))}
      </div>
      {visiblePods.length > 0 ? (
        <div className="flex flex-wrap gap-1.5 border-t border-line-soft pt-2.5">
          {visiblePods.slice(0, 24).map((pod) => (
            <button key={`${pod.namespace}/${pod.name}`} type="button" title={`${pod.namespace}/${pod.name} · ${pod.waiting_reason || pod.phase}`}
              onClick={() => onInspect({ kind: "pods", namespace: pod.namespace, name: pod.name })}
              className={cn("inline-flex h-6 max-w-[172px] items-center gap-1.5 rounded-md border px-2 font-mono text-[11px] transition-colors", CHIP_TONE[podTone(pod)])}>
              <StatusDot tone={podTone(pod)} /><span className="truncate">{pod.name}</span>
            </button>
          ))}
          {visiblePods.length > 24 ? <span className="inline-flex h-6 items-center rounded-md bg-surface-3 px-2 font-mono text-[11px] text-ink-3">+{visiblePods.length - 24}</span> : null}
        </div>
      ) : null}
    </div>
  );
}
