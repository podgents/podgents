import {
  AlertTriangle,
  ArrowRight,
  Boxes,
  CheckCircle2,
  Cpu,
  HardDrive,
  Lock,
  LockOpen,
  Plus,
  Server,
} from "lucide-react";

import { MosaicSpinner } from "@/components/gent/MosaicSpinner";
import { SectionCard } from "@/components/shell/ModulePage";
import { Button } from "@/components/ui/button";
import { Pill, StatusDot, Tag } from "@/components/ui/pill";
import { useI18n } from "@/lib/i18n";
import {
  isNodeJoinSupported,
  OPERATION_LABEL_KEY,
  type Cluster,
  type ClusterNode,
  type ClusterOperation,
} from "@/lib/infra";
import {
  formatKubeCpu,
  formatKubeMemory,
  mapEventKindToResource,
  type KubeClusterSummary,
  type KubeTopologyNode,
  type KubeTopologyPod,
} from "@/lib/kube";
import type { Machine } from "@/lib/catalog";
import { useFormat } from "@/lib/useFormat";
import { cn } from "@/lib/cn";
import { NodeTable } from "../NodeTable";
import { operationTone, StatePill } from "../shared";
import type { InspectorTarget } from "./ResourceInspectorSheet";

/**
 * Live cluster control tower: telemetry pulse cards, interactive Node-Pod topology map,
 * cluster facts & capabilities, recent warnings, and platform operation history.
 */
export function ClusterOverview({
  cluster,
  clusters,
  machines,
  nodes,
  nodesCurrent,
  operations,
  environmentsOfCluster,
  summary,
  loadingPlatform,
  loadingKube,
  closed,
  canManage,
  canJoinNode,
  namespaceFilter,
  onJoinNode,
  onInspect,
  onToggleCordon,
  onOpenOperation,
  onNavigateTab,
  onReloadPlatform,
}: {
  cluster: Cluster;
  clusters: Cluster[];
  machines: Machine[];
  nodes: ClusterNode[];
  nodesCurrent: boolean;
  operations: ClusterOperation[];
  environmentsOfCluster: { id: string; name: string }[];
  summary: KubeClusterSummary | null;
  loadingPlatform: boolean;
  loadingKube: boolean;
  closed: boolean;
  canManage: boolean;
  canJoinNode: boolean;
  namespaceFilter: string;
  onJoinNode: () => void;
  onInspect: (target: InspectorTarget) => void;
  onToggleCordon: (nodeName: string, unschedulable: boolean) => void;
  onOpenOperation: (operation: ClusterOperation) => void;
  onNavigateTab: (tab: "workloads" | "nodes" | "events" | "ops") => void;
  onReloadPlatform: () => void;
}) {
  const { t, locale } = useI18n();
  const format = useFormat();
  const capabilities = Object.values(cluster.capabilities ?? {});
  const connectivity = cluster.connectivity;

  const counts = summary?.counts;
  const readyNodes = counts ? counts.nodes_ready : (cluster.ready_node_count ?? 0);
  const totalNodes = counts ? counts.nodes_total : (cluster.node_count ?? nodes.length);
  const podsTotal = counts?.pods_total ?? 0;
  const podsRunning = counts?.pods_running ?? 0;
  const podsPending = counts?.pods_pending ?? 0;
  const podsFailed = counts?.pods_failed ?? 0;
  const podsSucceeded = counts?.pods_succeeded ?? 0;

  const cpuPct =
    summary?.metrics_available && summary.usage && summary.allocatable.cpu_millicores > 0
      ? Math.min(100, Math.round((summary.usage.cpu_millicores / summary.allocatable.cpu_millicores) * 100))
      : null;
  const memPct =
    summary?.metrics_available && summary.usage && summary.allocatable.memory_bytes > 0
      ? Math.min(100, Math.round((summary.usage.memory_bytes / summary.allocatable.memory_bytes) * 100))
      : null;

  const topoNodes = summary?.nodes ?? [];
  const hasLiveTopology = !closed && topoNodes.length > 0;

  const partialErrorKeys = Object.keys(summary?.partial_errors ?? {}).filter((k) => k !== "node_metrics");

  return (
    <div className="flex flex-col gap-4">
      {partialErrorKeys.length > 0 ? (
        <div className="flex items-center gap-2 rounded-xl border border-warn-line bg-warn-bg/60 px-3.5 py-2 text-tiny text-ink-2">
          <AlertTriangle className="h-4 w-4 flex-none text-warn" aria-hidden="true" />
          <span>{t("infra.k8s.partialRbac", { resources: partialErrorKeys.join(", ") })}</span>
        </div>
      ) : null}

      {/* 4-column live telemetry pulse */}
      {!closed ? (
        <div className="grid gap-3 sm:grid-cols-2 desk:grid-cols-4">
          {/* Nodes & Capacity */}
          <button
            type="button"
            onClick={() => onNavigateTab("nodes")}
            className="group flex flex-col gap-2.5 rounded-xl border border-line bg-surface p-4 text-left transition-colors hover:border-line-2 focus-visible:outline-none focus-visible:shadow-ring"
          >
            <div className="flex items-center justify-between gap-2">
              <span className="text-micro font-medium text-ink-3">{t("infra.k8s.metric.nodes")}</span>
              <StatusDot tone={totalNodes === 0 ? "off" : readyNodes === totalNodes ? "ok" : "warn"} />
            </div>
            <div className="flex items-baseline gap-1.5 font-mono tabular-nums">
              <span className="text-[24px] font-semibold leading-none text-ink">{readyNodes}</span>
              <span className="text-small text-ink-4">/ {totalNodes}</span>
            </div>
            <div className="flex flex-col gap-1.5 pt-0.5">
              <MiniBar
                icon={<Cpu className="h-3 w-3 text-ink-4" aria-hidden="true" />}
                label={
                  cpuPct !== null && summary?.usage
                    ? `${formatKubeCpu(summary.usage.cpu_millicores)} / ${formatKubeCpu(summary.allocatable.cpu_millicores)}`
                    : formatKubeCpu(summary?.capacity.cpu_millicores)
                }
                percent={cpuPct}
              />
              <MiniBar
                icon={<HardDrive className="h-3 w-3 text-ink-4" aria-hidden="true" />}
                label={
                  memPct !== null && summary?.usage
                    ? `${formatKubeMemory(summary.usage.memory_bytes)} / ${formatKubeMemory(summary.allocatable.memory_bytes)}`
                    : formatKubeMemory(summary?.capacity.memory_bytes)
                }
                percent={memPct}
              />
            </div>
          </button>

          {/* Pods distribution */}
          <button
            type="button"
            onClick={() => onNavigateTab("workloads")}
            className="group flex flex-col gap-2.5 rounded-xl border border-line bg-surface p-4 text-left transition-colors hover:border-line-2 focus-visible:outline-none focus-visible:shadow-ring"
          >
            <div className="flex items-center justify-between gap-2">
              <span className="text-micro font-medium text-ink-3">{t("infra.k8s.metric.pods")}</span>
              <Boxes className="h-3.5 w-3.5 text-ink-4 transition-colors group-hover:text-ink-2" aria-hidden="true" />
            </div>
            <div className="flex items-baseline gap-1.5 font-mono tabular-nums">
              <span className="text-[24px] font-semibold leading-none text-ink">
                {loadingKube && !summary ? "—" : podsRunning}
              </span>
              {summary ? <span className="text-small text-ink-4">/ {podsTotal}</span> : null}
            </div>
            <div className="flex flex-col gap-1.5 pt-0.5">
              <div className="flex h-2 w-full overflow-hidden rounded-full bg-surface-3">
                {podsTotal > 0 ? (
                  <>
                    {podsRunning > 0 ? (
                      <div className="bg-ok" style={{ width: `${(podsRunning / podsTotal) * 100}%` }} />
                    ) : null}
                    {podsPending > 0 ? (
                      <div className="bg-warn" style={{ width: `${(podsPending / podsTotal) * 100}%` }} />
                    ) : null}
                    {podsFailed > 0 ? (
                      <div className="bg-err" style={{ width: `${(podsFailed / podsTotal) * 100}%` }} />
                    ) : null}
                    {podsSucceeded > 0 ? (
                      <div className="bg-ink-4" style={{ width: `${(podsSucceeded / podsTotal) * 100}%` }} />
                    ) : null}
                  </>
                ) : null}
              </div>
              <div className="flex flex-wrap items-center gap-x-2.5 gap-y-0.5 font-mono text-[11px] tabular-nums text-ink-3">
                <span className="inline-flex items-center gap-1">
                  <span className="size-1.5 rounded-full bg-ok" />
                  {podsRunning}
                </span>
                {podsPending > 0 ? (
                  <span className="inline-flex items-center gap-1 text-warn">
                    <span className="size-1.5 rounded-full bg-warn" />
                    {podsPending}
                  </span>
                ) : null}
                {podsFailed > 0 ? (
                  <span className="inline-flex items-center gap-1 text-err">
                    <span className="size-1.5 rounded-full bg-err" />
                    {podsFailed}
                  </span>
                ) : null}
                {podsSucceeded > 0 ? (
                  <span className="inline-flex items-center gap-1">
                    <span className="size-1.5 rounded-full bg-ink-4" />
                    {podsSucceeded}
                  </span>
                ) : null}
              </div>
            </div>
          </button>

          {/* Workloads */}
          <button
            type="button"
            onClick={() => onNavigateTab("workloads")}
            className="group flex flex-col gap-2.5 rounded-xl border border-line bg-surface p-4 text-left transition-colors hover:border-line-2 focus-visible:outline-none focus-visible:shadow-ring"
          >
            <div className="flex items-center justify-between gap-2">
              <span className="text-micro font-medium text-ink-3">{t("infra.k8s.metric.workloads")}</span>
              <Server className="h-3.5 w-3.5 text-ink-4 transition-colors group-hover:text-ink-2" aria-hidden="true" />
            </div>
            <div className="flex items-baseline gap-1.5 font-mono tabular-nums">
              <span className="text-[24px] font-semibold leading-none text-ink">
                {counts ? counts.deployments_total + counts.statefulsets_total + counts.daemonsets_total : "—"}
              </span>
              {counts ? (
                <span className="text-micro text-ink-4">
                  {counts.namespaces} ns
                </span>
              ) : null}
            </div>
            <div className="flex flex-wrap items-center gap-1.5 pt-0.5 font-mono text-[11px] tabular-nums">
              <Tag className="h-[20px] px-1.5 text-[11px]">
                Deploy {counts ? `${counts.deployments_ready}/${counts.deployments_total}` : "—"}
              </Tag>
              <Tag className="h-[20px] px-1.5 text-[11px]">
                STS {counts ? `${counts.statefulsets_ready}/${counts.statefulsets_total}` : "—"}
              </Tag>
              <Tag className="h-[20px] px-1.5 text-[11px]">
                DS {counts ? `${counts.daemonsets_ready}/${counts.daemonsets_total}` : "—"}
              </Tag>
            </div>
          </button>

          {/* Warning events */}
          <button
            type="button"
            onClick={() => onNavigateTab("events")}
            className="group flex flex-col gap-2.5 rounded-xl border border-line bg-surface p-4 text-left transition-colors hover:border-line-2 focus-visible:outline-none focus-visible:shadow-ring"
          >
            <div className="flex items-center justify-between gap-2">
              <span className="text-micro font-medium text-ink-3">{t("infra.k8s.metric.warnings")}</span>
              {(counts?.warning_events ?? 0) > 0 ? (
                <AlertTriangle className="h-3.5 w-3.5 text-warn" aria-hidden="true" />
              ) : (
                <CheckCircle2 className="h-3.5 w-3.5 text-ok" aria-hidden="true" />
              )}
            </div>
            <div className="flex items-baseline gap-1.5 font-mono tabular-nums">
              <span
                className={cn(
                  "text-[24px] font-semibold leading-none",
                  (counts?.warning_events ?? 0) > 0 ? "text-warn" : "text-ink",
                )}
              >
                {counts ? counts.warning_events : "—"}
              </span>
            </div>
            <div className="truncate text-micro text-ink-3 pt-0.5">
              {summary?.recent_warnings?.[0]
                ? `${summary.recent_warnings[0].reason} · ${summary.recent_warnings[0].involved_name}`
                : t("infra.k8s.noWarnings")}
            </div>
          </button>
        </div>
      ) : null}

      {/* Visual Node-Pod Topology (falls back to platform NodeTable when offline/unverified) */}
      <SectionCard
        title={t("infra.node.title")}
        count={hasLiveTopology ? topoNodes.length : nodes.length}
        bodyClassName="p-4"
        action={
          canJoinNode && isNodeJoinSupported(cluster.distribution) ? (
            <Button size="sm" onClick={onJoinNode} disabled={closed}>
              <Plus className="ic" aria-hidden="true" />
              {t("infra.node.join")}
            </Button>
          ) : null
        }
      >
        {hasLiveTopology ? (
          <div className="grid gap-3 desk:grid-cols-2">
            {topoNodes.map((node) => (
              <NodeTopologyCard
                key={node.name}
                node={node}
                namespaceFilter={namespaceFilter}
                canManage={canManage}
                onInspect={onInspect}
                onToggleCordon={onToggleCordon}
              />
            ))}
          </div>
        ) : loadingPlatform ? (
          <div className="flex items-center justify-center py-8">
            <MosaicSpinner size={20} />
          </div>
        ) : nodes.length === 0 ? (
          <div className="rounded-xl border border-dashed border-line-2 bg-surface-2 px-3.5 py-6 text-center">
            <div className="text-mini font-medium text-ink">{t("infra.node.empty")}</div>
            <div className="mt-0.5 text-tiny text-ink-3">{t("infra.node.emptyHint")}</div>
          </div>
        ) : (
          <NodeTable
            nodes={nodes}
            clusters={clusters}
            machines={machines}
            showCluster={false}
            observed={nodesCurrent}
            onChanged={onReloadPlatform}
          />
        )}
      </SectionCard>

      {/* Bottom 2-column grid: Cluster Facts & Capabilities | Recent Warnings & Operations */}
      <div className="grid gap-4 desk:grid-cols-2">
        <SectionCard
          title={t("infra.cluster.overview")}
          action={
            <StatePill
              tone={
                connectivity?.state === "reachable"
                  ? "ok"
                  : connectivity?.state === "unreachable"
                    ? "err"
                    : connectivity?.state === "stale"
                      ? "warn"
                      : "neutral"
              }
            >
              {t(`infra.cluster.connectivity.${connectivity?.state ?? "unknown"}`)}
            </StatePill>
          }
          bodyClassName="flex flex-col gap-4 p-[18px]"
        >
          <div className="grid grid-cols-2 gap-x-4 gap-y-3">
            <DetailField label={t("infra.cluster.api")} value={cluster.api_server || "—"} mono />
            <DetailField label={t("infra.cluster.distribution")} value={cluster.distribution || "—"} mono />
            <DetailField label={t("infra.cluster.ingressClass")} value={cluster.ingress_class || "—"} mono />
            {cluster.ingress_mode ? (
              <DetailField label={t("infra.cluster.ingressMode")} value={t(`infra.precheck.ingressMode.${cluster.ingress_mode}`)} />
            ) : null}
            {cluster.ingress_upstreams && cluster.ingress_upstreams.length > 0 ? (
              <DetailField label={t("infra.cluster.ingressUpstreams")} value={cluster.ingress_upstreams.join(" · ")} mono />
            ) : null}
            <div className="min-w-0">
              <div className="text-micro text-ink-4">{t("infra.cluster.credential")}</div>
              <div className="mt-1 flex flex-wrap items-center gap-1.5">
                <Pill
                  tone={
                    cluster.credential_state === "expired"
                      ? "err"
                      : cluster.credential_state === "expiring"
                        ? "warn"
                        : cluster.credential_configured
                          ? "ok"
                          : "warn"
                  }
                  size="sm"
                >
                  {cluster.credential_state === "expired"
                    ? t("infra.cluster.credentialState.expired")
                    : cluster.credential_state === "expiring"
                      ? t("infra.cluster.credentialState.expiring")
                      : cluster.credential_configured
                        ? t("infra.cluster.credentialConfigured")
                        : t("infra.cluster.credentialMissing")}
                </Pill>
                {cluster.credential_expires_at ? (
                  <Tag className="font-mono text-micro">
                    {t("infra.cluster.credentialExpiresAt", { time: format.relative(cluster.credential_expires_at) })}
                  </Tag>
                ) : null}
              </div>
            </div>
            <div className="min-w-0">
              <div className="text-micro text-ink-4">{t("infra.cluster.support")}</div>
              {cluster.support ? (
                <Pill
                  tone={cluster.support.state === "supported" ? "ok" : cluster.support.state === "unsupported" ? "err" : "warn"}
                  size="sm"
                >
                  {t(`infra.cluster.support.${cluster.support.state}`)}
                </Pill>
              ) : (
                <span className="text-mini text-ink-3">—</span>
              )}
            </div>
            <div className="min-w-0">
              <div className="text-micro text-ink-4">{t("infra.cluster.environments")}</div>
              {environmentsOfCluster.length > 0 ? (
                <div className="mt-1 flex flex-wrap gap-1">
                  {environmentsOfCluster.map((env) => (
                    <a key={env.id} href={`#/infra/environments/${env.id}`}>
                      <Tag className="transition-colors hover:border-sage-300">{env.name}</Tag>
                    </a>
                  ))}
                </div>
              ) : (
                <span className="text-mini text-ink-4">—</span>
              )}
            </div>
          </div>

          {connectivity?.category ? (
            <div className="flex flex-wrap items-center gap-2 rounded-lg bg-surface-2 px-3 py-2 text-tiny text-ink-2">
              <span>{t(`infra.cluster.category.${connectivity.category}`)}</span>
              {connectivity.detail && locale === "zh-CN" ? (
                <span className="text-ink-3">· {connectivity.detail}</span>
              ) : null}
              {connectivity.checked_at ? (
                <span className="ml-auto text-micro text-ink-4">
                  {t("infra.cluster.checked", { time: format.relative(connectivity.checked_at) })}
                </span>
              ) : null}
            </div>
          ) : null}

          {capabilities.length > 0 ? (
            <div className="flex flex-wrap gap-1.5 border-t border-line-soft pt-3">
              {capabilities.map((cap) => (
                <Tag key={cap.name} className="h-[22px] gap-1.5">
                  <StatusDot tone={cap.state === "granted" ? "ok" : cap.state === "denied" ? "err" : "warn"} />
                  <span className="font-mono text-micro">{cap.name}</span>
                </Tag>
              ))}
            </div>
          ) : null}
        </SectionCard>

        <div className="flex flex-col gap-4">
          {/* Recent Warning Events */}
          {!closed ? (
            <SectionCard
              title={t("infra.k8s.recentWarnings")}
              count={summary?.counts.warning_events ?? 0}
              action={
                <Button size="sm" variant="ghost" onClick={() => onNavigateTab("events")}>
                  {t("infra.k8s.viewAllEvents")}
                  <ArrowRight className="ic h-3.5 w-3.5" aria-hidden="true" />
                </Button>
              }
              bodyClassName="p-0"
            >
              {!summary || summary.recent_warnings.length === 0 ? (
                <p className="m-0 px-[18px] py-5 text-small text-ink-4">{t("infra.k8s.noWarnings")}</p>
              ) : (
                <div className="divide-y divide-line-soft">
                  {summary.recent_warnings.slice(0, 5).map((ev, idx) => {
                    const targetKind = mapEventKindToResource(ev.involved_kind);
                    return (
                      <button
                        key={`${ev.name}-${idx}`}
                        type="button"
                        disabled={!targetKind}
                        onClick={() => {
                          if (!targetKind) return;
                          onInspect({
                            kind: targetKind,
                            namespace: ev.involved_namespace || ev.namespace,
                            name: ev.involved_name,
                          });
                        }}
                        className="flex w-full items-start gap-2.5 px-[18px] py-2.5 text-left text-mini transition-colors hover:bg-surface-2 disabled:cursor-default disabled:hover:bg-transparent"
                      >
                        <Pill tone="warn" size="sm" className="mt-0.5 flex-none">
                          {ev.reason}
                        </Pill>
                        <div className="min-w-0 flex-1">
                          <div className="truncate font-mono text-tiny font-medium text-ink">
                            {ev.involved_kind}/{ev.involved_name}
                          </div>
                          <div className="line-clamp-1 text-tiny text-ink-3">{ev.message}</div>
                        </div>
                        <span className="flex-none font-mono text-micro text-ink-4">
                          {ev.last_timestamp ? format.relative(ev.last_timestamp) : ""}
                        </span>
                      </button>
                    );
                  })}
                </div>
              )}
            </SectionCard>
          ) : null}

          {/* Recent Platform Operations */}
          <SectionCard
            title={t("infra.cluster.operations")}
            count={operations.length}
            bodyClassName="p-0"
          >
            {operations.length === 0 ? (
              <p className="m-0 px-[18px] py-5 text-small text-ink-4">{t("infra.cluster.noOperations")}</p>
            ) : (
              <div className="divide-y divide-line-soft">
                {operations.slice(0, 5).map((operation) => (
                  <button
                    key={operation.id}
                    type="button"
                    onClick={() => onOpenOperation(operation)}
                    className="flex w-full items-center gap-2 px-[18px] py-2.5 text-left text-mini transition-colors hover:bg-surface-2 focus-visible:outline-none focus-visible:shadow-ring-inset"
                  >
                    <StatePill tone={operationTone(operation.state)} live={operation.state === "running"}>
                      {t(`infra.op.state.${operation.state}`)}
                    </StatePill>
                    <span className="truncate text-ink-2">{t(OPERATION_LABEL_KEY[operation.kind] ?? operation.kind)}</span>
                    <span className="ml-auto font-mono text-micro text-ink-4">{operation.progress}%</span>
                    {operation.created_at ? (
                      <span className="text-micro text-ink-4">{format.relative(operation.created_at)}</span>
                    ) : null}
                    <ArrowRight className="ic h-3.5 w-3.5 text-ink-4" aria-hidden="true" />
                  </button>
                ))}
              </div>
            )}
          </SectionCard>
        </div>
      </div>
    </div>
  );
}

/** Interactive visual topology card for one Kubernetes node and its scheduled pods. */
function NodeTopologyCard({
  node,
  namespaceFilter,
  canManage,
  onInspect,
  onToggleCordon,
}: {
  node: KubeTopologyNode;
  namespaceFilter: string;
  canManage: boolean;
  onInspect: (target: InspectorTarget) => void;
  onToggleCordon: (nodeName: string, unschedulable: boolean) => void;
}) {
  const { t } = useI18n();
  const visiblePods =
    namespaceFilter === "_all"
      ? node.pods
      : node.pods.filter((p) => p.namespace === namespaceFilter);

  const cpuPct =
    node.usage_cpu_millicores != null && node.allocatable_cpu_millicores > 0
      ? Math.min(100, Math.round((node.usage_cpu_millicores / node.allocatable_cpu_millicores) * 100))
      : null;
  const memPct =
    node.usage_memory_bytes != null && node.allocatable_memory_bytes > 0
      ? Math.min(100, Math.round((node.usage_memory_bytes / node.allocatable_memory_bytes) * 100))
      : null;
  const podPct =
    node.capacity_pods > 0 ? Math.min(100, Math.round((node.pod_count / node.capacity_pods) * 100)) : null;

  return (
    <div className="flex flex-col gap-3 rounded-xl border border-line bg-surface-2/60 p-3.5 transition-colors hover:border-line-2">
      {/* Node header */}
      <div className="flex flex-wrap items-center gap-2">
        <StatusDot tone={node.ready ? "ok" : "err"} />
        <button
          type="button"
          onClick={() => onInspect({ kind: "nodes", name: node.name })}
          className="min-w-0 truncate font-mono text-small font-semibold text-ink hover:text-brand-600 focus-visible:outline-none focus-visible:shadow-ring"
        >
          {node.name}
        </button>
        <Tag className="h-[18px] text-micro">
          {node.role === "control_plane" ? t("infra.node.roleShort.controlPlane") : t("infra.node.roleShort.worker")}
        </Tag>
        {!node.schedulable ? (
          <Pill tone="warn" size="sm">
            {t("infra.node.unschedulable")}
          </Pill>
        ) : null}
        {node.internal_ip ? (
          <span className="ml-auto hidden font-mono text-micro text-ink-4 sm:inline">{node.internal_ip}</span>
        ) : null}
        {canManage ? (
          <Button
            size="icon-xs"
            variant="ghost"
            className={node.internal_ip ? "" : "ml-auto"}
            title={node.schedulable ? t("infra.k8s.action.cordon") : t("infra.k8s.action.uncordon")}
            aria-label={node.schedulable ? t("infra.k8s.action.cordon") : t("infra.k8s.action.uncordon")}
            onClick={() => onToggleCordon(node.name, node.schedulable)}
          >
            {node.schedulable ? (
              <Lock className="h-3.5 w-3.5 text-ink-3" aria-hidden="true" />
            ) : (
              <LockOpen className="h-3.5 w-3.5 text-warn" aria-hidden="true" />
            )}
          </Button>
        ) : null}
      </div>

      {/* Resource bars */}
      <div className="grid grid-cols-1 gap-2 sm:grid-cols-3">
        <GaugePill
          label="CPU"
          value={
            node.usage_cpu_millicores != null
              ? `${formatKubeCpu(node.usage_cpu_millicores)} / ${formatKubeCpu(node.allocatable_cpu_millicores)}`
              : formatKubeCpu(node.capacity_cpu_millicores)
          }
          percent={cpuPct}
        />
        <GaugePill
          label="MEM"
          value={
            node.usage_memory_bytes != null
              ? `${formatKubeMemory(node.usage_memory_bytes)} / ${formatKubeMemory(node.allocatable_memory_bytes)}`
              : formatKubeMemory(node.capacity_memory_bytes)
          }
          percent={memPct}
        />
        <GaugePill
          label="PODS"
          value={node.capacity_pods > 0 ? `${node.pod_count} / ${node.capacity_pods}` : String(node.pod_count)}
          percent={podPct}
        />
      </div>

      {/* Interactive pod matrix */}
      {visiblePods.length > 0 ? (
        <div className="flex flex-wrap gap-1.5 border-t border-line-soft pt-2.5">
          {visiblePods.slice(0, 24).map((pod) => (
            <PodChip key={`${pod.namespace}/${pod.name}`} pod={pod} onInspect={onInspect} />
          ))}
          {visiblePods.length > 24 ? (
            <span className="inline-flex h-6 items-center rounded-md bg-surface-3 px-2 font-mono text-[11px] text-ink-3">
              +{visiblePods.length - 24}
            </span>
          ) : null}
        </div>
      ) : null}
    </div>
  );
}

function PodChip({ pod, onInspect }: { pod: KubeTopologyPod; onInspect: (target: InspectorTarget) => void }) {
  const tone = podTone(pod);
  return (
    <button
      type="button"
      title={`${pod.namespace}/${pod.name} · ${pod.waiting_reason || pod.phase}`}
      onClick={() => onInspect({ kind: "pods", namespace: pod.namespace, name: pod.name })}
      className={cn(
        "inline-flex h-6 max-w-[172px] items-center gap-1.5 rounded-md border px-2 font-mono text-[11px] transition-colors",
        tone === "err"
          ? "border-err-line bg-err-bg/60 text-err hover:bg-err-bg"
          : tone === "warn"
            ? "border-warn-line bg-warn-bg/60 text-warn hover:bg-warn-bg"
            : tone === "ok"
              ? "border-line bg-surface text-ink-2 hover:border-sage-300 hover:text-ink"
              : "border-line-soft bg-surface-3/60 text-ink-3 hover:border-line-2",
      )}
    >
      <StatusDot tone={tone} />
      <span className="truncate">{pod.name}</span>
    </button>
  );
}

function podTone(pod: KubeTopologyPod): "ok" | "warn" | "err" | "off" {
  if (pod.phase === "Failed" || (pod.waiting_reason && pod.waiting_reason !== "ContainerCreating" && pod.waiting_reason !== "PodInitializing")) {
    return "err";
  }
  if (pod.phase === "Running" && pod.ready) return "ok";
  if (pod.phase === "Succeeded") return "off";
  return "warn";
}

function MiniBar({ icon, label, percent }: { icon: React.ReactNode; label: string; percent: number | null }) {
  return (
    <div className="flex items-center gap-1.5">
      {icon}
      {percent != null ? (
        <div className="h-1.5 flex-1 overflow-hidden rounded-full bg-surface-3">
          <div
            className={cn(
              "h-full rounded-full transition-all",
              percent >= 85 ? "bg-err" : percent >= 70 ? "bg-warn" : "bg-brand-400",
            )}
            style={{ width: `${percent}%` }}
          />
        </div>
      ) : (
        <div className="h-1.5 flex-1 rounded-full bg-surface-3" />
      )}
      <span className="flex-none font-mono text-[11px] tabular-nums text-ink-3">{label}</span>
    </div>
  );
}

function GaugePill({ label, value, percent }: { label: string; value: string; percent: number | null }) {
  return (
    <div className="flex min-w-0 flex-col gap-1 rounded-lg border border-line-soft bg-surface px-2.5 py-1.5">
      <div className="flex items-center justify-between gap-1 text-[10px] font-medium text-ink-4">
        <span>{label}</span>
        {percent != null ? <span className="font-mono tabular-nums text-ink-3">{percent}%</span> : null}
      </div>
      <div className="truncate font-mono text-[11px] font-medium tabular-nums text-ink" title={value}>
        {value}
      </div>
      <div className="h-1 w-full overflow-hidden rounded-full bg-surface-3">
        {percent != null ? (
          <div
            className={cn(
              "h-full rounded-full",
              percent >= 85 ? "bg-err" : percent >= 70 ? "bg-warn" : "bg-brand-400",
            )}
            style={{ width: `${percent}%` }}
          />
        ) : null}
      </div>
    </div>
  );
}

function DetailField({ label, value, mono = false }: { label: string; value: string; mono?: boolean }) {
  return (
    <div className="min-w-0">
      <div className="text-micro text-ink-4">{label}</div>
      <div className={cn("truncate text-mini text-ink-2", mono && "font-mono")} title={value}>
        {value}
      </div>
    </div>
  );
}
