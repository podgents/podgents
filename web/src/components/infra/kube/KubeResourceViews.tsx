import { useCallback, useEffect, useMemo, useState } from "react";
import {
  FileCode2,
  Filter,
  Lock,
  LockOpen,
  Play,
  Plus,
  RefreshCw,
  RotateCw,
  ScrollText,
  Search,
  SlidersHorizontal,
  TerminalSquare,
  Trash2,
} from "lucide-react";

import { MosaicSpinner } from "@/components/gent/MosaicSpinner";
import { Button } from "@/components/ui/button";
import { Card } from "@/components/ui/card";
import { Input } from "@/components/ui/input";
import { Pill, StatusDot, Tag } from "@/components/ui/pill";
import { Segmented } from "@/components/ui/segmented";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table";
import { useToast } from "@/components/ui/toast";
import { ApiFailure } from "@/lib/errors";
import { useI18n } from "@/lib/i18n";
import {
  isNodeJoinSupported,
  type Cluster,
  type ClusterNode,
} from "@/lib/infra";
import {
  formatKubeCpu,
  formatKubeMemory,
  listKubeResources,
  mapEventKindToResource,
  restartKubeWorkload,
  triggerKubeCronJob,
  type KubeConfigMapItem,
  type KubeCronJobItem,
  type KubeDaemonSetItem,
  type KubeDeploymentItem,
  type KubeEventItem,
  type KubeIngressItem,
  type KubeJobItem,
  type KubeNamespaceItem,
  type KubeNodeItem,
  type KubePVCItem,
  type KubePodItem,
  type KubeResourceKind,
  type KubeSecretItem,
  type KubeServiceItem,
  type KubeStatefulSetItem,
} from "@/lib/kube";
import type { Machine } from "@/lib/catalog";
import { useSession } from "@/lib/session";
import { useFormat } from "@/lib/useFormat";
import { cn } from "@/lib/cn";
import { NodeTable } from "../NodeTable";
import { InfraError } from "../shared";
import type { InspectorTarget } from "./ResourceInspectorSheet";
import type { ScaleTarget } from "./ScaleWorkloadDialog";

export type ResourceSection = "workloads" | "network" | "config" | "nodes" | "namespaces" | "events";

const SECTION_KINDS: Record<ResourceSection, [KubeResourceKind, ...KubeResourceKind[]]> = {
  workloads: ["pods", "deployments", "statefulsets", "daemonsets", "jobs", "cronjobs"],
  network: ["services", "ingresses"],
  config: ["configmaps", "secrets", "pvcs"],
  nodes: ["nodes"],
  namespaces: ["namespaces"],
  events: ["events"],
};

const PROTECTED_NS = new Set(["default", "kube-system", "kube-public", "kube-node-lease"]);

/**
 * Interactive Kubernetes resource browser for Workloads, Network, Config & Storage,
 * Live Nodes, Namespaces, and Cluster Events.
 */
export function KubeResourceView({
  cluster,
  clusters,
  machines,
  platformNodes,
  nodesCurrent,
  section,
  namespace,
  refreshTick,
  canManage,
  canJoinNode,
  canReadLogs,
  canPodExec,
  onInspect,
  onOpenTerminal,
  onOpenScale,
  onRequestDelete,
  onToggleCordon,
  onCreateNamespace,
  onSelectNamespace,
  onJoinNode,
  onChanged,
}: {
  cluster: Cluster;
  clusters: Cluster[];
  machines: Machine[];
  platformNodes: ClusterNode[];
  nodesCurrent: boolean;
  section: ResourceSection;
  namespace: string;
  refreshTick: number;
  canManage: boolean;
  canJoinNode: boolean;
  canReadLogs: boolean;
  canPodExec: boolean;
  onInspect: (target: InspectorTarget) => void;
  onOpenTerminal: (namespace: string, pod: string, container?: string) => void;
  onOpenScale: (target: ScaleTarget) => void;
  onRequestDelete: (target: { kind: KubeResourceKind; namespace?: string; name: string }) => void;
  onToggleCordon: (nodeName: string, unschedulable: boolean) => void;
  onCreateNamespace: () => void;
  onSelectNamespace: (ns: string) => void;
  onJoinNode: () => void;
  onChanged: () => void;
}) {
  const { t } = useI18n();
  const format = useFormat();
  const session = useSession();
  const { toast } = useToast();

  const kinds = SECTION_KINDS[section];
  const [kind, setKind] = useState<KubeResourceKind>(kinds[0]);
  const [search, setSearch] = useState("");
  const [eventType, setEventType] = useState<"all" | "Warning" | "Normal">("all");
  const [loaded, setLoaded] = useState<{ kind: KubeResourceKind; items: Record<string, unknown>[] }>({
    kind: kinds[0],
    items: [],
  });
  const [loading, setLoading] = useState(true);
  const [failure, setFailure] = useState<ApiFailure | null>(null);
  const [busyKey, setBusyKey] = useState<string | null>(null);

  useEffect(() => {
    setKind(SECTION_KINDS[section][0]);
    setSearch("");
  }, [section]);

  const load = useCallback(
    async (signal?: AbortSignal) => {
      setLoading(true);
      setFailure(null);
      try {
        const res = await listKubeResources(
          session.config,
          session.config.workspaceId ?? "",
          cluster.id,
          kind,
          { namespace, signal },
        );
        if (signal?.aborted) return;
        setLoaded({ kind, items: res.items ?? [] });
      } catch (error) {
        if (signal?.aborted) return;
        setFailure(error instanceof ApiFailure ? error : null);
        setLoaded({ kind, items: [] });
      } finally {
        if (!signal?.aborted) setLoading(false);
      }
    },
    [cluster.id, kind, namespace, session.config],
  );

  useEffect(() => {
    const controller = new AbortController();
    void load(controller.signal);
    return () => controller.abort();
  }, [load, refreshTick]);

  const items = loaded.kind === kind ? loaded.items : [];
  const isKindLoading = loading || loaded.kind !== kind;

  const keyword = search.trim().toLowerCase();
  const filtered = useMemo(() => {
    return items.filter((item) => {
      if (kind === "events" && eventType !== "all" && String(item.type ?? "") !== eventType) {
        return false;
      }
      if (!keyword) return true;
      const haystack = [
        item.name,
        item.namespace,
        item.node,
        item.pod_ip,
        item.cluster_ip,
        item.reason,
        item.message,
        item.involved_name,
        item.internal_ip,
        ...(Array.isArray(item.hosts) ? (item.hosts as string[]) : []),
        ...(Array.isArray(item.images) ? (item.images as string[]) : []),
      ]
        .filter(Boolean)
        .join(" ")
        .toLowerCase();
      return haystack.includes(keyword);
    });
  }, [items, kind, eventType, keyword]);

  const handleRestart = async (targetKind: "deployments" | "statefulsets" | "daemonsets", ns: string, name: string) => {
    const key = `restart:${ns}/${name}`;
    setBusyKey(key);
    try {
      await restartKubeWorkload(session.config, session.config.workspaceId ?? "", cluster.id, {
        kind: targetKind,
        namespace: ns,
        name,
      });
      toast({ message: t("infra.k8s.restartDone") });
      void load();
      onChanged();
    } catch (error) {
      setFailure(error instanceof ApiFailure ? error : null);
    } finally {
      setBusyKey(null);
    }
  };

  const handleTriggerCronJob = async (ns: string, name: string) => {
    const key = `trigger:${ns}/${name}`;
    setBusyKey(key);
    try {
      const created = await triggerKubeCronJob(session.config, session.config.workspaceId ?? "", cluster.id, {
        namespace: ns,
        name,
      });
      toast({ message: t("infra.k8s.triggerDone", { job: created.name }) });
      void load();
      onChanged();
    } catch (error) {
      setFailure(error instanceof ApiFailure ? error : null);
    } finally {
      setBusyKey(null);
    }
  };

  return (
    <div className="flex flex-col gap-3">
      {/* Toolbar */}
      <div className="flex flex-wrap items-center gap-2">
        {kinds.length > 1 ? (
          <Segmented<KubeResourceKind>
            value={kind}
            onValueChange={setKind}
            size="sm"
            label={section}
            options={kinds.map((k) => ({
              value: k,
              label: t(`infra.k8s.kind.${k}`),
            }))}
          />
        ) : null}

        {kind === "events" ? (
          <Segmented<"all" | "Warning" | "Normal">
            value={eventType}
            onValueChange={setEventType}
            size="sm"
            label={t("infra.k8s.kind.events")}
            options={[
              { value: "all", label: t("infra.k8s.events.all") },
              { value: "Warning", label: t("infra.k8s.events.warning") },
              { value: "Normal", label: t("infra.k8s.events.normal") },
            ]}
          />
        ) : null}

        <div className="relative min-w-[200px] flex-1 sm:max-w-[320px]">
          <Search className="pointer-events-none absolute left-2.5 top-2 h-4 w-4 text-ink-4" aria-hidden="true" />
          <Input
            value={search}
            onChange={(event) => setSearch(event.target.value)}
            placeholder={t("infra.k8s.search")}
            className="h-8 pl-8 text-mini"
          />
        </div>

        <div className="ml-auto flex items-center gap-2">
          <span className="font-mono text-micro tabular-nums text-ink-4">{filtered.length}</span>
          <Button
            size="icon-sm"
            variant="ghost"
            onClick={() => void load()}
            disabled={loading}
            aria-label={t("common.refresh")}
          >
            <RefreshCw className={cn("h-3.5 w-3.5", loading && "animate-spin")} aria-hidden="true" />
          </Button>
          {kind === "namespaces" && canManage ? (
            <Button size="sm" variant="primary" onClick={onCreateNamespace}>
              <Plus className="ic h-3.5 w-3.5" aria-hidden="true" />
              {t("infra.k8s.action.createNamespace")}
            </Button>
          ) : null}
          {kind === "nodes" && canJoinNode && isNodeJoinSupported(cluster.distribution) ? (
            <Button size="sm" variant="primary" onClick={onJoinNode}>
              <Plus className="ic h-3.5 w-3.5" aria-hidden="true" />
              {t("infra.node.join")}
            </Button>
          ) : null}
        </div>
      </div>

      {failure ? <InfraError failure={failure} onRetry={() => void load()} /> : null}

      <Card className="overflow-hidden">
        {isKindLoading && items.length === 0 ? (
          <div className="flex items-center justify-center py-12">
            <MosaicSpinner size={22} />
          </div>
        ) : filtered.length === 0 ? (
          <div className="px-4 py-10 text-center text-small text-ink-4">
            {t("infra.k8s.empty", { kind: t(`infra.k8s.kind.${kind}`) })}
          </div>
        ) : (
          <div className="overflow-x-auto">
            {kind === "pods" ? (
              <PodsTable
                items={filtered as unknown as KubePodItem[]}
                showNamespace={namespace === "_all"}
                canManage={canManage}
                canReadLogs={canReadLogs}
                canPodExec={canPodExec}
                onInspect={onInspect}
                onOpenTerminal={onOpenTerminal}
                onDelete={(ns, name) => onRequestDelete({ kind: "pods", namespace: ns, name })}
                formatRelative={(iso) => format.relative(iso)}
              />
            ) : kind === "deployments" ? (
              <DeploymentsTable
                items={filtered as unknown as KubeDeploymentItem[]}
                showNamespace={namespace === "_all"}
                canManage={canManage}
                busyKey={busyKey}
                onInspect={onInspect}
                onScale={(item) =>
                  onOpenScale({
                    kind: "deployments",
                    namespace: item.namespace,
                    name: item.name,
                    currentReplicas: item.desired_replicas,
                  })
                }
                onRestart={(ns, name) => void handleRestart("deployments", ns, name)}
                onDelete={(ns, name) => onRequestDelete({ kind: "deployments", namespace: ns, name })}
                formatRelative={(iso) => format.relative(iso)}
              />
            ) : kind === "statefulsets" ? (
              <StatefulSetsTable
                items={filtered as unknown as KubeStatefulSetItem[]}
                showNamespace={namespace === "_all"}
                canManage={canManage}
                busyKey={busyKey}
                onInspect={onInspect}
                onScale={(item) =>
                  onOpenScale({
                    kind: "statefulsets",
                    namespace: item.namespace,
                    name: item.name,
                    currentReplicas: item.desired_replicas,
                  })
                }
                onRestart={(ns, name) => void handleRestart("statefulsets", ns, name)}
                onDelete={(ns, name) => onRequestDelete({ kind: "statefulsets", namespace: ns, name })}
                formatRelative={(iso) => format.relative(iso)}
              />
            ) : kind === "daemonsets" ? (
              <DaemonSetsTable
                items={filtered as unknown as KubeDaemonSetItem[]}
                showNamespace={namespace === "_all"}
                canManage={canManage}
                busyKey={busyKey}
                onInspect={onInspect}
                onRestart={(ns, name) => void handleRestart("daemonsets", ns, name)}
                onDelete={(ns, name) => onRequestDelete({ kind: "daemonsets", namespace: ns, name })}
                formatRelative={(iso) => format.relative(iso)}
              />
            ) : kind === "jobs" ? (
              <JobsTable
                items={filtered as unknown as KubeJobItem[]}
                showNamespace={namespace === "_all"}
                canManage={canManage}
                onInspect={onInspect}
                onDelete={(ns, name) => onRequestDelete({ kind: "jobs", namespace: ns, name })}
                formatRelative={(iso) => format.relative(iso)}
              />
            ) : kind === "cronjobs" ? (
              <CronJobsTable
                items={filtered as unknown as KubeCronJobItem[]}
                showNamespace={namespace === "_all"}
                canManage={canManage}
                busyKey={busyKey}
                onInspect={onInspect}
                onTrigger={(ns, name) => void handleTriggerCronJob(ns, name)}
                onDelete={(ns, name) => onRequestDelete({ kind: "cronjobs", namespace: ns, name })}
                formatRelative={(iso) => format.relative(iso)}
              />
            ) : kind === "services" ? (
              <ServicesTable
                items={filtered as unknown as KubeServiceItem[]}
                showNamespace={namespace === "_all"}
                canManage={canManage}
                onInspect={onInspect}
                onDelete={(ns, name) => onRequestDelete({ kind: "services", namespace: ns, name })}
                formatRelative={(iso) => format.relative(iso)}
              />
            ) : kind === "ingresses" ? (
              <IngressesTable
                items={filtered as unknown as KubeIngressItem[]}
                showNamespace={namespace === "_all"}
                canManage={canManage}
                onInspect={onInspect}
                onDelete={(ns, name) => onRequestDelete({ kind: "ingresses", namespace: ns, name })}
                formatRelative={(iso) => format.relative(iso)}
              />
            ) : kind === "configmaps" ? (
              <ConfigMapsTable
                items={filtered as unknown as KubeConfigMapItem[]}
                showNamespace={namespace === "_all"}
                canManage={canManage}
                onInspect={onInspect}
                onDelete={(ns, name) => onRequestDelete({ kind: "configmaps", namespace: ns, name })}
                formatRelative={(iso) => format.relative(iso)}
              />
            ) : kind === "secrets" ? (
              <SecretsTable
                items={filtered as unknown as KubeSecretItem[]}
                showNamespace={namespace === "_all"}
                canManage={canManage}
                onInspect={onInspect}
                onDelete={(ns, name) => onRequestDelete({ kind: "secrets", namespace: ns, name })}
                formatRelative={(iso) => format.relative(iso)}
              />
            ) : kind === "pvcs" ? (
              <PVCsTable
                items={filtered as unknown as KubePVCItem[]}
                showNamespace={namespace === "_all"}
                canManage={canManage}
                onInspect={onInspect}
                onDelete={(ns, name) => onRequestDelete({ kind: "pvcs", namespace: ns, name })}
                formatRelative={(iso) => format.relative(iso)}
              />
            ) : kind === "nodes" ? (
              <LiveNodesTable
                items={filtered as unknown as KubeNodeItem[]}
                canManage={canManage}
                onInspect={onInspect}
                onToggleCordon={onToggleCordon}
                formatRelative={(iso) => format.relative(iso)}
              />
            ) : kind === "namespaces" ? (
              <NamespacesTable
                items={filtered as unknown as KubeNamespaceItem[]}
                canManage={canManage}
                onInspect={onInspect}
                onSelectNamespace={onSelectNamespace}
                onDelete={(name) => onRequestDelete({ kind: "namespaces", name })}
                formatRelative={(iso) => format.relative(iso)}
              />
            ) : (
              <EventsTable
                items={filtered as unknown as KubeEventItem[]}
                showNamespace={namespace === "_all"}
                onInspect={onInspect}
                formatRelative={(iso) => format.relative(iso)}
              />
            )}
          </div>
        )}
      </Card>

      {/* Platform node lifecycle (Drain / Remove / Machine link) below live nodes table */}
      {section === "nodes" && platformNodes.length > 0 ? (
        <div className="pt-2">
          <NodeTable
            nodes={platformNodes}
            clusters={clusters}
            machines={machines}
            showCluster={false}
            observed={nodesCurrent}
            onChanged={onChanged}
          />
        </div>
      ) : null}
    </div>
  );
}

function PodsTable({
  items,
  showNamespace,
  canManage,
  canReadLogs,
  canPodExec,
  onInspect,
  onOpenTerminal,
  onDelete,
  formatRelative,
}: {
  items: KubePodItem[];
  showNamespace: boolean;
  canManage: boolean;
  canReadLogs: boolean;
  canPodExec: boolean;
  onInspect: (target: InspectorTarget) => void;
  onOpenTerminal: (namespace: string, pod: string, container?: string) => void;
  onDelete: (namespace: string, name: string) => void;
  formatRelative: (iso: string) => string;
}) {
  const { t } = useI18n();
  return (
    <Table>
      <TableHeader>
        <TableRow>
          <TableHead>{t("infra.k8s.col.name")}</TableHead>
          <TableHead className="w-[140px]">{t("infra.k8s.col.status")}</TableHead>
          <TableHead className="w-[68px]">{t("infra.k8s.col.ready")}</TableHead>
          <TableHead className="w-[72px]">{t("infra.k8s.col.restarts")}</TableHead>
          <TableHead className="w-[150px]">{t("infra.k8s.col.resources")}</TableHead>
          <TableHead className="w-[140px]">{t("infra.k8s.col.node")}</TableHead>
          <TableHead className="w-[96px]">{t("infra.k8s.col.age")}</TableHead>
          <TableHead className="w-[152px] text-right" />
        </TableRow>
      </TableHeader>
      <TableBody>
        {items.map((pod) => {
          const statusLabel = pod.deleting ? "Terminating" : pod.waiting_reason || pod.phase;
          const isNormalWaiting =
            pod.waiting_reason === "ContainerCreating" || pod.waiting_reason === "PodInitializing";
          const tone: "ok" | "warn" | "err" | "off" = pod.deleting
            ? "warn"
            : pod.phase === "Running" && pod.ready && !pod.waiting_reason
              ? "ok"
              : pod.phase === "Succeeded"
                ? "off"
                : pod.phase === "Failed" || (Boolean(pod.waiting_reason) && !isNormalWaiting)
                  ? "err"
                  : "warn";
          return (
            <TableRow
              key={`${pod.namespace}/${pod.name}`}
              className="cursor-pointer transition-colors hover:bg-surface-2/70"
              onClick={() => onInspect({ kind: "pods", namespace: pod.namespace, name: pod.name })}
            >
              <TableCell>
                <div className="flex flex-col gap-0.5">
                  <span className="font-mono text-small font-medium text-ink">{pod.name}</span>
                  <div className="flex items-center gap-1.5 text-micro text-ink-4">
                    {showNamespace ? <span className="font-mono">{pod.namespace}</span> : null}
                    {pod.pod_ip ? <span className="font-mono">{pod.pod_ip}</span> : null}
                  </div>
                </div>
              </TableCell>
              <TableCell>
                <span className="inline-flex items-center gap-1.5 text-mini text-ink-2">
                  <StatusDot tone={tone} />
                  <span className={cn(tone === "err" && "text-err font-medium")}>{statusLabel}</span>
                </span>
              </TableCell>
              <TableCell className="font-mono text-mini tabular-nums text-ink-2">
                {pod.ready_containers}/{pod.total_containers}
              </TableCell>
              <TableCell>
                <span className={cn("font-mono text-mini tabular-nums", pod.restarts > 0 ? "font-semibold text-warn" : "text-ink-3")}>
                  {pod.restarts}
                </span>
              </TableCell>
              <TableCell className="font-mono text-micro tabular-nums text-ink-3">
                {pod.cpu_millicores != null || pod.memory_bytes != null
                  ? `${formatKubeCpu(pod.cpu_millicores)} · ${formatKubeMemory(pod.memory_bytes)}`
                  : "—"}
              </TableCell>
              <TableCell className="max-w-[140px] truncate font-mono text-micro text-ink-3" title={pod.node}>
                {pod.node || "—"}
              </TableCell>
              <TableCell className="text-micro text-ink-3">
                {pod.created_at ? formatRelative(pod.created_at) : "—"}
              </TableCell>
              <TableCell className="text-right" onClick={(e) => e.stopPropagation()}>
                <div className="inline-flex items-center justify-end gap-0.5">
                  {canReadLogs ? (
                    <Button
                      size="icon-xs"
                      variant="ghost"
                      title={t("infra.k8s.action.logs")}
                      aria-label={t("infra.k8s.action.logs")}
                      onClick={() => onInspect({ kind: "pods", namespace: pod.namespace, name: pod.name, initialTab: "logs" })}
                    >
                      <ScrollText className="h-3.5 w-3.5" aria-hidden="true" />
                    </Button>
                  ) : null}
                  {canPodExec ? (
                    <Button
                      size="icon-xs"
                      variant="ghost"
                      title={t("infra.k8s.action.exec")}
                      aria-label={t("infra.k8s.action.exec")}
                      onClick={() => onOpenTerminal(pod.namespace, pod.name, pod.containers?.[0]?.name)}
                    >
                      <TerminalSquare className="h-3.5 w-3.5" aria-hidden="true" />
                    </Button>
                  ) : null}
                  <Button
                    size="icon-xs"
                    variant="ghost"
                    title="YAML"
                    aria-label="YAML"
                    onClick={() => onInspect({ kind: "pods", namespace: pod.namespace, name: pod.name, initialTab: "yaml" })}
                  >
                    <FileCode2 className="h-3.5 w-3.5" aria-hidden="true" />
                  </Button>
                  {canManage ? (
                    <Button
                      size="icon-xs"
                      variant="ghost"
                      className="text-ink-3 hover:text-err"
                      title={t("infra.k8s.action.delete")}
                      aria-label={t("infra.k8s.action.delete")}
                      onClick={() => onDelete(pod.namespace, pod.name)}
                    >
                      <Trash2 className="h-3.5 w-3.5" aria-hidden="true" />
                    </Button>
                  ) : null}
                </div>
              </TableCell>
            </TableRow>
          );
        })}
      </TableBody>
    </Table>
  );
}

function DeploymentsTable({
  items,
  showNamespace,
  canManage,
  busyKey,
  onInspect,
  onScale,
  onRestart,
  onDelete,
  formatRelative,
}: {
  items: KubeDeploymentItem[];
  showNamespace: boolean;
  canManage: boolean;
  busyKey: string | null;
  onInspect: (target: InspectorTarget) => void;
  onScale: (item: KubeDeploymentItem) => void;
  onRestart: (ns: string, name: string) => void;
  onDelete: (ns: string, name: string) => void;
  formatRelative: (iso: string) => string;
}) {
  const { t } = useI18n();
  return (
    <Table>
      <TableHeader>
        <TableRow>
          <TableHead>{t("infra.k8s.col.name")}</TableHead>
          <TableHead className="w-[110px]">{t("infra.k8s.col.ready")}</TableHead>
          <TableHead>{t("infra.k8s.col.images")}</TableHead>
          <TableHead className="w-[100px]">{t("infra.k8s.col.age")}</TableHead>
          <TableHead className="w-[148px] text-right" />
        </TableRow>
      </TableHeader>
      <TableBody>
        {items.map((item) => {
          const healthy = item.desired_replicas === 0 || item.ready_replicas >= item.desired_replicas;
          const restarting = busyKey === `restart:${item.namespace}/${item.name}`;
          return (
            <TableRow
              key={`${item.namespace}/${item.name}`}
              className="cursor-pointer transition-colors hover:bg-surface-2/70"
              onClick={() => onInspect({ kind: "deployments", namespace: item.namespace, name: item.name })}
            >
              <TableCell>
                <div className="flex flex-col gap-0.5">
                  <span className="font-mono text-small font-medium text-ink">{item.name}</span>
                  {showNamespace ? <span className="font-mono text-micro text-ink-4">{item.namespace}</span> : null}
                </div>
              </TableCell>
              <TableCell>
                <span className="inline-flex items-center gap-1.5 font-mono text-mini tabular-nums">
                  <StatusDot tone={item.desired_replicas === 0 ? "off" : healthy ? "ok" : "warn"} />
                  {item.ready_replicas}/{item.desired_replicas}
                </span>
              </TableCell>
              <TableCell className="max-w-[320px] truncate font-mono text-micro text-ink-3" title={item.images.join(", ")}>
                {item.images.join(", ") || "—"}
              </TableCell>
              <TableCell className="text-micro text-ink-3">
                {item.created_at ? formatRelative(item.created_at) : "—"}
              </TableCell>
              <TableCell className="text-right" onClick={(e) => e.stopPropagation()}>
                <div className="inline-flex items-center justify-end gap-0.5">
                  {canManage ? (
                    <>
                      <Button
                        size="icon-xs"
                        variant="ghost"
                        title={t("infra.k8s.action.scale")}
                        aria-label={t("infra.k8s.action.scale")}
                        onClick={() => onScale(item)}
                      >
                        <SlidersHorizontal className="h-3.5 w-3.5" aria-hidden="true" />
                      </Button>
                      <Button
                        size="icon-xs"
                        variant="ghost"
                        disabled={restarting}
                        title={t("infra.k8s.action.restart")}
                        aria-label={t("infra.k8s.action.restart")}
                        onClick={() => onRestart(item.namespace, item.name)}
                      >
                        {restarting ? <MosaicSpinner size={12} /> : <RotateCw className="h-3.5 w-3.5" aria-hidden="true" />}
                      </Button>
                    </>
                  ) : null}
                  <Button
                    size="icon-xs"
                    variant="ghost"
                    title="YAML"
                    aria-label="YAML"
                    onClick={() => onInspect({ kind: "deployments", namespace: item.namespace, name: item.name, initialTab: "yaml" })}
                  >
                    <FileCode2 className="h-3.5 w-3.5" aria-hidden="true" />
                  </Button>
                  {canManage ? (
                    <Button
                      size="icon-xs"
                      variant="ghost"
                      className="text-ink-3 hover:text-err"
                      title={t("infra.k8s.action.delete")}
                      aria-label={t("infra.k8s.action.delete")}
                      onClick={() => onDelete(item.namespace, item.name)}
                    >
                      <Trash2 className="h-3.5 w-3.5" aria-hidden="true" />
                    </Button>
                  ) : null}
                </div>
              </TableCell>
            </TableRow>
          );
        })}
      </TableBody>
    </Table>
  );
}

function StatefulSetsTable({
  items,
  showNamespace,
  canManage,
  busyKey,
  onInspect,
  onScale,
  onRestart,
  onDelete,
  formatRelative,
}: {
  items: KubeStatefulSetItem[];
  showNamespace: boolean;
  canManage: boolean;
  busyKey: string | null;
  onInspect: (target: InspectorTarget) => void;
  onScale: (item: KubeStatefulSetItem) => void;
  onRestart: (ns: string, name: string) => void;
  onDelete: (ns: string, name: string) => void;
  formatRelative: (iso: string) => string;
}) {
  const { t } = useI18n();
  return (
    <Table>
      <TableHeader>
        <TableRow>
          <TableHead>{t("infra.k8s.col.name")}</TableHead>
          <TableHead className="w-[110px]">{t("infra.k8s.col.ready")}</TableHead>
          <TableHead>{t("infra.k8s.col.images")}</TableHead>
          <TableHead className="w-[100px]">{t("infra.k8s.col.age")}</TableHead>
          <TableHead className="w-[148px] text-right" />
        </TableRow>
      </TableHeader>
      <TableBody>
        {items.map((item) => {
          const healthy = item.desired_replicas === 0 || item.ready_replicas >= item.desired_replicas;
          const restarting = busyKey === `restart:${item.namespace}/${item.name}`;
          return (
            <TableRow
              key={`${item.namespace}/${item.name}`}
              className="cursor-pointer transition-colors hover:bg-surface-2/70"
              onClick={() => onInspect({ kind: "statefulsets", namespace: item.namespace, name: item.name })}
            >
              <TableCell>
                <div className="flex flex-col gap-0.5">
                  <span className="font-mono text-small font-medium text-ink">{item.name}</span>
                  {showNamespace ? <span className="font-mono text-micro text-ink-4">{item.namespace}</span> : null}
                </div>
              </TableCell>
              <TableCell>
                <span className="inline-flex items-center gap-1.5 font-mono text-mini tabular-nums">
                  <StatusDot tone={item.desired_replicas === 0 ? "off" : healthy ? "ok" : "warn"} />
                  {item.ready_replicas}/{item.desired_replicas}
                </span>
              </TableCell>
              <TableCell className="max-w-[320px] truncate font-mono text-micro text-ink-3">
                {item.images.join(", ") || "—"}
              </TableCell>
              <TableCell className="text-micro text-ink-3">
                {item.created_at ? formatRelative(item.created_at) : "—"}
              </TableCell>
              <TableCell className="text-right" onClick={(e) => e.stopPropagation()}>
                <div className="inline-flex items-center justify-end gap-0.5">
                  {canManage ? (
                    <>
                      <Button size="icon-xs" variant="ghost" title={t("infra.k8s.action.scale")} onClick={() => onScale(item)}>
                        <SlidersHorizontal className="h-3.5 w-3.5" aria-hidden="true" />
                      </Button>
                      <Button size="icon-xs" variant="ghost" disabled={restarting} title={t("infra.k8s.action.restart")} onClick={() => onRestart(item.namespace, item.name)}>
                        {restarting ? <MosaicSpinner size={12} /> : <RotateCw className="h-3.5 w-3.5" aria-hidden="true" />}
                      </Button>
                    </>
                  ) : null}
                  <Button size="icon-xs" variant="ghost" title="YAML" onClick={() => onInspect({ kind: "statefulsets", namespace: item.namespace, name: item.name, initialTab: "yaml" })}>
                    <FileCode2 className="h-3.5 w-3.5" aria-hidden="true" />
                  </Button>
                  {canManage ? (
                    <Button size="icon-xs" variant="ghost" className="text-ink-3 hover:text-err" title={t("infra.k8s.action.delete")} onClick={() => onDelete(item.namespace, item.name)}>
                      <Trash2 className="h-3.5 w-3.5" aria-hidden="true" />
                    </Button>
                  ) : null}
                </div>
              </TableCell>
            </TableRow>
          );
        })}
      </TableBody>
    </Table>
  );
}

function DaemonSetsTable({
  items,
  showNamespace,
  canManage,
  busyKey,
  onInspect,
  onRestart,
  onDelete,
  formatRelative,
}: {
  items: KubeDaemonSetItem[];
  showNamespace: boolean;
  canManage: boolean;
  busyKey: string | null;
  onInspect: (target: InspectorTarget) => void;
  onRestart: (ns: string, name: string) => void;
  onDelete: (ns: string, name: string) => void;
  formatRelative: (iso: string) => string;
}) {
  const { t } = useI18n();
  return (
    <Table>
      <TableHeader>
        <TableRow>
          <TableHead>{t("infra.k8s.col.name")}</TableHead>
          <TableHead className="w-[110px]">{t("infra.k8s.col.ready")}</TableHead>
          <TableHead>{t("infra.k8s.col.images")}</TableHead>
          <TableHead className="w-[100px]">{t("infra.k8s.col.age")}</TableHead>
          <TableHead className="w-[116px] text-right" />
        </TableRow>
      </TableHeader>
      <TableBody>
        {items.map((item) => {
          const restarting = busyKey === `restart:${item.namespace}/${item.name}`;
          return (
            <TableRow
              key={`${item.namespace}/${item.name}`}
              className="cursor-pointer transition-colors hover:bg-surface-2/70"
              onClick={() => onInspect({ kind: "daemonsets", namespace: item.namespace, name: item.name })}
            >
              <TableCell>
                <div className="flex flex-col gap-0.5">
                  <span className="font-mono text-small font-medium text-ink">{item.name}</span>
                  {showNamespace ? <span className="font-mono text-micro text-ink-4">{item.namespace}</span> : null}
                </div>
              </TableCell>
              <TableCell>
                <span className="inline-flex items-center gap-1.5 font-mono text-mini tabular-nums">
                  <StatusDot tone={item.ready >= item.desired ? "ok" : "warn"} />
                  {item.ready}/{item.desired}
                </span>
              </TableCell>
              <TableCell className="max-w-[320px] truncate font-mono text-micro text-ink-3">
                {item.images.join(", ") || "—"}
              </TableCell>
              <TableCell className="text-micro text-ink-3">
                {item.created_at ? formatRelative(item.created_at) : "—"}
              </TableCell>
              <TableCell className="text-right" onClick={(e) => e.stopPropagation()}>
                <div className="inline-flex items-center justify-end gap-0.5">
                  {canManage ? (
                    <Button size="icon-xs" variant="ghost" disabled={restarting} title={t("infra.k8s.action.restart")} onClick={() => onRestart(item.namespace, item.name)}>
                      {restarting ? <MosaicSpinner size={12} /> : <RotateCw className="h-3.5 w-3.5" aria-hidden="true" />}
                    </Button>
                  ) : null}
                  <Button size="icon-xs" variant="ghost" title="YAML" onClick={() => onInspect({ kind: "daemonsets", namespace: item.namespace, name: item.name, initialTab: "yaml" })}>
                    <FileCode2 className="h-3.5 w-3.5" aria-hidden="true" />
                  </Button>
                  {canManage ? (
                    <Button size="icon-xs" variant="ghost" className="text-ink-3 hover:text-err" title={t("infra.k8s.action.delete")} onClick={() => onDelete(item.namespace, item.name)}>
                      <Trash2 className="h-3.5 w-3.5" aria-hidden="true" />
                    </Button>
                  ) : null}
                </div>
              </TableCell>
            </TableRow>
          );
        })}
      </TableBody>
    </Table>
  );
}

function JobsTable({
  items,
  showNamespace,
  canManage,
  onInspect,
  onDelete,
  formatRelative,
}: {
  items: KubeJobItem[];
  showNamespace: boolean;
  canManage: boolean;
  onInspect: (target: InspectorTarget) => void;
  onDelete: (ns: string, name: string) => void;
  formatRelative: (iso: string) => string;
}) {
  const { t } = useI18n();
  return (
    <Table>
      <TableHeader>
        <TableRow>
          <TableHead>{t("infra.k8s.col.name")}</TableHead>
          <TableHead className="w-[110px]">{t("infra.k8s.col.status")}</TableHead>
          <TableHead className="w-[110px]">{t("infra.k8s.col.completions")}</TableHead>
          <TableHead className="w-[100px]">{t("infra.k8s.col.age")}</TableHead>
          <TableHead className="w-[84px] text-right" />
        </TableRow>
      </TableHeader>
      <TableBody>
        {items.map((item) => (
          <TableRow
            key={`${item.namespace}/${item.name}`}
            className="cursor-pointer transition-colors hover:bg-surface-2/70"
            onClick={() => onInspect({ kind: "jobs", namespace: item.namespace, name: item.name })}
          >
            <TableCell>
              <div className="flex flex-col gap-0.5">
                <span className="font-mono text-small font-medium text-ink">{item.name}</span>
                {showNamespace ? <span className="font-mono text-micro text-ink-4">{item.namespace}</span> : null}
              </div>
            </TableCell>
            <TableCell>
              <Pill tone={item.status === "Complete" ? "ok" : item.status === "Failed" ? "err" : "warn"} size="sm">
                {item.status}
              </Pill>
            </TableCell>
            <TableCell className="font-mono text-mini tabular-nums text-ink-2">
              {item.succeeded}/{item.completions}
            </TableCell>
            <TableCell className="text-micro text-ink-3">
              {item.created_at ? formatRelative(item.created_at) : "—"}
            </TableCell>
            <TableCell className="text-right" onClick={(e) => e.stopPropagation()}>
              <div className="inline-flex items-center justify-end gap-0.5">
                <Button size="icon-xs" variant="ghost" title="YAML" onClick={() => onInspect({ kind: "jobs", namespace: item.namespace, name: item.name, initialTab: "yaml" })}>
                  <FileCode2 className="h-3.5 w-3.5" aria-hidden="true" />
                </Button>
                {canManage ? (
                  <Button size="icon-xs" variant="ghost" className="text-ink-3 hover:text-err" title={t("infra.k8s.action.delete")} onClick={() => onDelete(item.namespace, item.name)}>
                    <Trash2 className="h-3.5 w-3.5" aria-hidden="true" />
                  </Button>
                ) : null}
              </div>
            </TableCell>
          </TableRow>
        ))}
      </TableBody>
    </Table>
  );
}

function CronJobsTable({
  items,
  showNamespace,
  canManage,
  busyKey,
  onInspect,
  onTrigger,
  onDelete,
  formatRelative,
}: {
  items: KubeCronJobItem[];
  showNamespace: boolean;
  canManage: boolean;
  busyKey: string | null;
  onInspect: (target: InspectorTarget) => void;
  onTrigger: (ns: string, name: string) => void;
  onDelete: (ns: string, name: string) => void;
  formatRelative: (iso: string) => string;
}) {
  const { t } = useI18n();
  return (
    <Table>
      <TableHeader>
        <TableRow>
          <TableHead>{t("infra.k8s.col.name")}</TableHead>
          <TableHead className="w-[150px]">{t("infra.k8s.col.schedule")}</TableHead>
          <TableHead className="w-[100px]">{t("infra.k8s.col.status")}</TableHead>
          <TableHead className="w-[120px]">{t("infra.k8s.col.lastSchedule")}</TableHead>
          <TableHead className="w-[116px] text-right" />
        </TableRow>
      </TableHeader>
      <TableBody>
        {items.map((item) => {
          const triggering = busyKey === `trigger:${item.namespace}/${item.name}`;
          return (
            <TableRow
              key={`${item.namespace}/${item.name}`}
              className="cursor-pointer transition-colors hover:bg-surface-2/70"
              onClick={() => onInspect({ kind: "cronjobs", namespace: item.namespace, name: item.name })}
            >
              <TableCell>
                <div className="flex flex-col gap-0.5">
                  <span className="font-mono text-small font-medium text-ink">{item.name}</span>
                  {showNamespace ? <span className="font-mono text-micro text-ink-4">{item.namespace}</span> : null}
                </div>
              </TableCell>
              <TableCell className="font-mono text-mini text-ink-2">{item.schedule}</TableCell>
              <TableCell>
                <Pill tone={item.suspend ? "neutral" : "ok"} size="sm">
                  {item.suspend ? t("infra.k8s.status.suspended") : t("infra.k8s.status.active")}
                </Pill>
              </TableCell>
              <TableCell className="text-micro text-ink-3">
                {item.last_schedule_time ? formatRelative(item.last_schedule_time) : "—"}
              </TableCell>
              <TableCell className="text-right" onClick={(e) => e.stopPropagation()}>
                <div className="inline-flex items-center justify-end gap-0.5">
                  {canManage ? (
                    <Button size="icon-xs" variant="ghost" disabled={triggering} title={t("infra.k8s.action.trigger")} onClick={() => onTrigger(item.namespace, item.name)}>
                      {triggering ? <MosaicSpinner size={12} /> : <Play className="h-3.5 w-3.5" aria-hidden="true" />}
                    </Button>
                  ) : null}
                  <Button size="icon-xs" variant="ghost" title="YAML" onClick={() => onInspect({ kind: "cronjobs", namespace: item.namespace, name: item.name, initialTab: "yaml" })}>
                    <FileCode2 className="h-3.5 w-3.5" aria-hidden="true" />
                  </Button>
                  {canManage ? (
                    <Button size="icon-xs" variant="ghost" className="text-ink-3 hover:text-err" title={t("infra.k8s.action.delete")} onClick={() => onDelete(item.namespace, item.name)}>
                      <Trash2 className="h-3.5 w-3.5" aria-hidden="true" />
                    </Button>
                  ) : null}
                </div>
              </TableCell>
            </TableRow>
          );
        })}
      </TableBody>
    </Table>
  );
}

function ServicesTable({
  items,
  showNamespace,
  canManage,
  onInspect,
  onDelete,
  formatRelative,
}: {
  items: KubeServiceItem[];
  showNamespace: boolean;
  canManage: boolean;
  onInspect: (target: InspectorTarget) => void;
  onDelete: (ns: string, name: string) => void;
  formatRelative: (iso: string) => string;
}) {
  const { t } = useI18n();
  return (
    <Table>
      <TableHeader>
        <TableRow>
          <TableHead>{t("infra.k8s.col.name")}</TableHead>
          <TableHead className="w-[120px]">{t("infra.k8s.col.type")}</TableHead>
          <TableHead className="w-[140px]">{t("infra.k8s.col.ip")}</TableHead>
          <TableHead>{t("infra.k8s.col.ports")}</TableHead>
          <TableHead className="w-[100px]">{t("infra.k8s.col.age")}</TableHead>
          <TableHead className="w-[84px] text-right" />
        </TableRow>
      </TableHeader>
      <TableBody>
        {items.map((item) => (
          <TableRow
            key={`${item.namespace}/${item.name}`}
            className="cursor-pointer transition-colors hover:bg-surface-2/70"
            onClick={() => onInspect({ kind: "services", namespace: item.namespace, name: item.name })}
          >
            <TableCell>
              <div className="flex flex-col gap-0.5">
                <span className="font-mono text-small font-medium text-ink">{item.name}</span>
                {showNamespace ? <span className="font-mono text-micro text-ink-4">{item.namespace}</span> : null}
              </div>
            </TableCell>
            <TableCell>
              <Tag className="font-mono text-micro">{item.type}</Tag>
            </TableCell>
            <TableCell className="font-mono text-micro text-ink-2">{item.cluster_ip || "—"}</TableCell>
            <TableCell>
              <div className="flex flex-wrap gap-1">
                {item.ports.length > 0
                  ? item.ports.map((p) => (
                      <Tag key={p} className="font-mono text-micro">
                        {p}
                      </Tag>
                    ))
                  : "—"}
              </div>
            </TableCell>
            <TableCell className="text-micro text-ink-3">
              {item.created_at ? formatRelative(item.created_at) : "—"}
            </TableCell>
            <TableCell className="text-right" onClick={(e) => e.stopPropagation()}>
              <div className="inline-flex items-center justify-end gap-0.5">
                <Button size="icon-xs" variant="ghost" title="YAML" onClick={() => onInspect({ kind: "services", namespace: item.namespace, name: item.name, initialTab: "yaml" })}>
                  <FileCode2 className="h-3.5 w-3.5" aria-hidden="true" />
                </Button>
                {canManage ? (
                  <Button size="icon-xs" variant="ghost" className="text-ink-3 hover:text-err" title={t("infra.k8s.action.delete")} onClick={() => onDelete(item.namespace, item.name)}>
                    <Trash2 className="h-3.5 w-3.5" aria-hidden="true" />
                  </Button>
                ) : null}
              </div>
            </TableCell>
          </TableRow>
        ))}
      </TableBody>
    </Table>
  );
}

function IngressesTable({
  items,
  showNamespace,
  canManage,
  onInspect,
  onDelete,
  formatRelative,
}: {
  items: KubeIngressItem[];
  showNamespace: boolean;
  canManage: boolean;
  onInspect: (target: InspectorTarget) => void;
  onDelete: (ns: string, name: string) => void;
  formatRelative: (iso: string) => string;
}) {
  const { t } = useI18n();
  return (
    <Table>
      <TableHeader>
        <TableRow>
          <TableHead>{t("infra.k8s.col.name")}</TableHead>
          <TableHead>{t("infra.k8s.col.hosts")}</TableHead>
          <TableHead className="w-[120px]">Class</TableHead>
          <TableHead className="w-[100px]">{t("infra.k8s.col.age")}</TableHead>
          <TableHead className="w-[84px] text-right" />
        </TableRow>
      </TableHeader>
      <TableBody>
        {items.map((item) => (
          <TableRow
            key={`${item.namespace}/${item.name}`}
            className="cursor-pointer transition-colors hover:bg-surface-2/70"
            onClick={() => onInspect({ kind: "ingresses", namespace: item.namespace, name: item.name })}
          >
            <TableCell>
              <div className="flex flex-col gap-0.5">
                <div className="flex items-center gap-1.5">
                  <span className="font-mono text-small font-medium text-ink">{item.name}</span>
                  {item.tls ? <Pill tone="ok" size="sm">TLS</Pill> : null}
                </div>
                {showNamespace ? <span className="font-mono text-micro text-ink-4">{item.namespace}</span> : null}
              </div>
            </TableCell>
            <TableCell className="max-w-[360px] truncate font-mono text-micro text-ink-2" title={item.backends.join("\n")}>
              {item.backends.length > 0 ? item.backends[0] : item.hosts.join(", ") || "—"}
              {item.backends.length > 1 ? <span className="ml-1 text-ink-4">+{item.backends.length - 1}</span> : null}
            </TableCell>
            <TableCell className="font-mono text-micro text-ink-3">{item.ingress_class || "—"}</TableCell>
            <TableCell className="text-micro text-ink-3">
              {item.created_at ? formatRelative(item.created_at) : "—"}
            </TableCell>
            <TableCell className="text-right" onClick={(e) => e.stopPropagation()}>
              <div className="inline-flex items-center justify-end gap-0.5">
                <Button size="icon-xs" variant="ghost" title="YAML" onClick={() => onInspect({ kind: "ingresses", namespace: item.namespace, name: item.name, initialTab: "yaml" })}>
                  <FileCode2 className="h-3.5 w-3.5" aria-hidden="true" />
                </Button>
                {canManage ? (
                  <Button size="icon-xs" variant="ghost" className="text-ink-3 hover:text-err" title={t("infra.k8s.action.delete")} onClick={() => onDelete(item.namespace, item.name)}>
                    <Trash2 className="h-3.5 w-3.5" aria-hidden="true" />
                  </Button>
                ) : null}
              </div>
            </TableCell>
          </TableRow>
        ))}
      </TableBody>
    </Table>
  );
}

function ConfigMapsTable({
  items,
  showNamespace,
  canManage,
  onInspect,
  onDelete,
  formatRelative,
}: {
  items: KubeConfigMapItem[];
  showNamespace: boolean;
  canManage: boolean;
  onInspect: (target: InspectorTarget) => void;
  onDelete: (ns: string, name: string) => void;
  formatRelative: (iso: string) => string;
}) {
  const { t } = useI18n();
  return (
    <Table>
      <TableHeader>
        <TableRow>
          <TableHead>{t("infra.k8s.col.name")}</TableHead>
          <TableHead>{t("infra.k8s.col.keys")}</TableHead>
          <TableHead className="w-[100px]">{t("infra.k8s.col.age")}</TableHead>
          <TableHead className="w-[84px] text-right" />
        </TableRow>
      </TableHeader>
      <TableBody>
        {items.map((item) => (
          <TableRow
            key={`${item.namespace}/${item.name}`}
            className="cursor-pointer transition-colors hover:bg-surface-2/70"
            onClick={() => onInspect({ kind: "configmaps", namespace: item.namespace, name: item.name })}
          >
            <TableCell>
              <div className="flex flex-col gap-0.5">
                <span className="font-mono text-small font-medium text-ink">{item.name}</span>
                {showNamespace ? <span className="font-mono text-micro text-ink-4">{item.namespace}</span> : null}
              </div>
            </TableCell>
            <TableCell>
              <div className="flex flex-wrap items-center gap-1">
                {item.keys.slice(0, 4).map((k) => (
                  <Tag key={k} className="font-mono text-micro">{k}</Tag>
                ))}
                {item.keys.length > 4 ? <span className="font-mono text-micro text-ink-4">+{item.keys.length - 4}</span> : null}
              </div>
            </TableCell>
            <TableCell className="text-micro text-ink-3">
              {item.created_at ? formatRelative(item.created_at) : "—"}
            </TableCell>
            <TableCell className="text-right" onClick={(e) => e.stopPropagation()}>
              <div className="inline-flex items-center justify-end gap-0.5">
                <Button size="icon-xs" variant="ghost" title="YAML" onClick={() => onInspect({ kind: "configmaps", namespace: item.namespace, name: item.name, initialTab: "yaml" })}>
                  <FileCode2 className="h-3.5 w-3.5" aria-hidden="true" />
                </Button>
                {canManage ? (
                  <Button size="icon-xs" variant="ghost" className="text-ink-3 hover:text-err" title={t("infra.k8s.action.delete")} onClick={() => onDelete(item.namespace, item.name)}>
                    <Trash2 className="h-3.5 w-3.5" aria-hidden="true" />
                  </Button>
                ) : null}
              </div>
            </TableCell>
          </TableRow>
        ))}
      </TableBody>
    </Table>
  );
}

function SecretsTable({
  items,
  showNamespace,
  canManage,
  onInspect,
  onDelete,
  formatRelative,
}: {
  items: KubeSecretItem[];
  showNamespace: boolean;
  canManage: boolean;
  onInspect: (target: InspectorTarget) => void;
  onDelete: (ns: string, name: string) => void;
  formatRelative: (iso: string) => string;
}) {
  const { t } = useI18n();
  return (
    <Table>
      <TableHeader>
        <TableRow>
          <TableHead>{t("infra.k8s.col.name")}</TableHead>
          <TableHead className="w-[180px]">{t("infra.k8s.col.type")}</TableHead>
          <TableHead>{t("infra.k8s.col.keys")}</TableHead>
          <TableHead className="w-[100px]">{t("infra.k8s.col.age")}</TableHead>
          <TableHead className="w-[84px] text-right" />
        </TableRow>
      </TableHeader>
      <TableBody>
        {items.map((item) => (
          <TableRow
            key={`${item.namespace}/${item.name}`}
            className="cursor-pointer transition-colors hover:bg-surface-2/70"
            onClick={() => onInspect({ kind: "secrets", namespace: item.namespace, name: item.name })}
          >
            <TableCell>
              <div className="flex flex-col gap-0.5">
                <span className="font-mono text-small font-medium text-ink">{item.name}</span>
                {showNamespace ? <span className="font-mono text-micro text-ink-4">{item.namespace}</span> : null}
              </div>
            </TableCell>
            <TableCell className="font-mono text-micro text-ink-3">{item.secret_type}</TableCell>
            <TableCell>
              <div className="flex flex-wrap items-center gap-1">
                {item.keys.slice(0, 4).map((k) => (
                  <Tag key={k} className="font-mono text-micro">{k}</Tag>
                ))}
                {item.keys.length > 4 ? <span className="font-mono text-micro text-ink-4">+{item.keys.length - 4}</span> : null}
              </div>
            </TableCell>
            <TableCell className="text-micro text-ink-3">
              {item.created_at ? formatRelative(item.created_at) : "—"}
            </TableCell>
            <TableCell className="text-right" onClick={(e) => e.stopPropagation()}>
              <div className="inline-flex items-center justify-end gap-0.5">
                <Button size="icon-xs" variant="ghost" title="YAML" onClick={() => onInspect({ kind: "secrets", namespace: item.namespace, name: item.name, initialTab: "yaml" })}>
                  <FileCode2 className="h-3.5 w-3.5" aria-hidden="true" />
                </Button>
                {canManage ? (
                  <Button size="icon-xs" variant="ghost" className="text-ink-3 hover:text-err" title={t("infra.k8s.action.delete")} onClick={() => onDelete(item.namespace, item.name)}>
                    <Trash2 className="h-3.5 w-3.5" aria-hidden="true" />
                  </Button>
                ) : null}
              </div>
            </TableCell>
          </TableRow>
        ))}
      </TableBody>
    </Table>
  );
}

function PVCsTable({
  items,
  showNamespace,
  canManage,
  onInspect,
  onDelete,
  formatRelative,
}: {
  items: KubePVCItem[];
  showNamespace: boolean;
  canManage: boolean;
  onInspect: (target: InspectorTarget) => void;
  onDelete: (ns: string, name: string) => void;
  formatRelative: (iso: string) => string;
}) {
  const { t } = useI18n();
  return (
    <Table>
      <TableHeader>
        <TableRow>
          <TableHead>{t("infra.k8s.col.name")}</TableHead>
          <TableHead className="w-[100px]">{t("infra.k8s.col.status")}</TableHead>
          <TableHead className="w-[100px]">{t("infra.k8s.col.capacity")}</TableHead>
          <TableHead className="w-[160px]">{t("infra.k8s.col.storageClass")}</TableHead>
          <TableHead className="w-[100px]">{t("infra.k8s.col.age")}</TableHead>
          <TableHead className="w-[84px] text-right" />
        </TableRow>
      </TableHeader>
      <TableBody>
        {items.map((item) => (
          <TableRow
            key={`${item.namespace}/${item.name}`}
            className="cursor-pointer transition-colors hover:bg-surface-2/70"
            onClick={() => onInspect({ kind: "pvcs", namespace: item.namespace, name: item.name })}
          >
            <TableCell>
              <div className="flex flex-col gap-0.5">
                <span className="font-mono text-small font-medium text-ink">{item.name}</span>
                {showNamespace ? <span className="font-mono text-micro text-ink-4">{item.namespace}</span> : null}
              </div>
            </TableCell>
            <TableCell>
              <Pill tone={item.status === "Bound" ? "ok" : "warn"} size="sm">{item.status}</Pill>
            </TableCell>
            <TableCell className="font-mono text-mini text-ink-2">{item.capacity || "—"}</TableCell>
            <TableCell className="font-mono text-micro text-ink-3">{item.storage_class || "—"}</TableCell>
            <TableCell className="text-micro text-ink-3">
              {item.created_at ? formatRelative(item.created_at) : "—"}
            </TableCell>
            <TableCell className="text-right" onClick={(e) => e.stopPropagation()}>
              <div className="inline-flex items-center justify-end gap-0.5">
                <Button size="icon-xs" variant="ghost" title="YAML" onClick={() => onInspect({ kind: "pvcs", namespace: item.namespace, name: item.name, initialTab: "yaml" })}>
                  <FileCode2 className="h-3.5 w-3.5" aria-hidden="true" />
                </Button>
                {canManage ? (
                  <Button size="icon-xs" variant="ghost" className="text-ink-3 hover:text-err" title={t("infra.k8s.action.delete")} onClick={() => onDelete(item.namespace, item.name)}>
                    <Trash2 className="h-3.5 w-3.5" aria-hidden="true" />
                  </Button>
                ) : null}
              </div>
            </TableCell>
          </TableRow>
        ))}
      </TableBody>
    </Table>
  );
}

function LiveNodesTable({
  items,
  canManage,
  onInspect,
  onToggleCordon,
  formatRelative,
}: {
  items: KubeNodeItem[];
  canManage: boolean;
  onInspect: (target: InspectorTarget) => void;
  onToggleCordon: (nodeName: string, unschedulable: boolean) => void;
  formatRelative: (iso: string) => string;
}) {
  const { t } = useI18n();
  return (
    <Table>
      <TableHeader>
        <TableRow>
          <TableHead>{t("infra.k8s.col.name")}</TableHead>
          <TableHead className="w-[140px]">{t("infra.k8s.col.status")}</TableHead>
          <TableHead className="w-[180px]">{t("infra.k8s.col.resources")}</TableHead>
          <TableHead className="w-[130px]">Kubelet</TableHead>
          <TableHead className="w-[100px]">{t("infra.k8s.col.age")}</TableHead>
          <TableHead className="w-[116px] text-right" />
        </TableRow>
      </TableHeader>
      <TableBody>
        {items.map((node) => (
          <TableRow
            key={node.name}
            className="cursor-pointer transition-colors hover:bg-surface-2/70"
            onClick={() => onInspect({ kind: "nodes", name: node.name })}
          >
            <TableCell>
              <div className="flex flex-col gap-0.5">
                <div className="flex items-center gap-1.5">
                  <span className="font-mono text-small font-medium text-ink">{node.name}</span>
                  <Tag className="h-[18px] text-micro">
                    {node.role === "control_plane" ? t("infra.node.roleShort.controlPlane") : t("infra.node.roleShort.worker")}
                  </Tag>
                </div>
                <span className="font-mono text-micro text-ink-4">
                  {[node.internal_ip, node.os_image].filter(Boolean).join(" · ") || "—"}
                </span>
              </div>
            </TableCell>
            <TableCell>
              <div className="flex flex-wrap items-center gap-1.5">
                <StatusDot tone={node.ready ? "ok" : "err"} />
                <span className="text-mini text-ink-2">{node.ready ? t("infra.node.ready") : t("infra.node.notReady")}</span>
                {!node.schedulable ? <Pill tone="warn" size="sm">{t("infra.node.unschedulable")}</Pill> : null}
              </div>
            </TableCell>
            <TableCell className="font-mono text-micro tabular-nums text-ink-2">
              {node.usage_cpu_millicores != null
                ? `${formatKubeCpu(node.usage_cpu_millicores)}/${formatKubeCpu(node.allocatable_cpu_millicores)} · ${formatKubeMemory(node.usage_memory_bytes)}/${formatKubeMemory(node.allocatable_memory_bytes)}`
                : `${formatKubeCpu(node.capacity_cpu_millicores)} · ${formatKubeMemory(node.capacity_memory_bytes)}`}
            </TableCell>
            <TableCell className="font-mono text-micro text-ink-3">{node.kubelet_version || "—"}</TableCell>
            <TableCell className="text-micro text-ink-3">
              {node.created_at ? formatRelative(node.created_at) : "—"}
            </TableCell>
            <TableCell className="text-right" onClick={(e) => e.stopPropagation()}>
              <div className="inline-flex items-center justify-end gap-0.5">
                {canManage ? (
                  <Button
                    size="icon-xs"
                    variant="ghost"
                    title={node.schedulable ? t("infra.k8s.action.cordon") : t("infra.k8s.action.uncordon")}
                    aria-label={node.schedulable ? t("infra.k8s.action.cordon") : t("infra.k8s.action.uncordon")}
                    onClick={() => onToggleCordon(node.name, node.schedulable)}
                  >
                    {node.schedulable ? <Lock className="h-3.5 w-3.5" aria-hidden="true" /> : <LockOpen className="h-3.5 w-3.5 text-warn" aria-hidden="true" />}
                  </Button>
                ) : null}
                <Button size="icon-xs" variant="ghost" title="YAML" onClick={() => onInspect({ kind: "nodes", name: node.name, initialTab: "yaml" })}>
                  <FileCode2 className="h-3.5 w-3.5" aria-hidden="true" />
                </Button>
              </div>
            </TableCell>
          </TableRow>
        ))}
      </TableBody>
    </Table>
  );
}

function NamespacesTable({
  items,
  canManage,
  onInspect,
  onSelectNamespace,
  onDelete,
  formatRelative,
}: {
  items: KubeNamespaceItem[];
  canManage: boolean;
  onInspect: (target: InspectorTarget) => void;
  onSelectNamespace: (ns: string) => void;
  onDelete: (name: string) => void;
  formatRelative: (iso: string) => string;
}) {
  const { t } = useI18n();
  return (
    <Table>
      <TableHeader>
        <TableRow>
          <TableHead>{t("infra.k8s.col.name")}</TableHead>
          <TableHead className="w-[110px]">{t("infra.k8s.col.status")}</TableHead>
          <TableHead>{t("infra.k8s.col.labels")}</TableHead>
          <TableHead className="w-[100px]">{t("infra.k8s.col.age")}</TableHead>
          <TableHead className="w-[132px] text-right" />
        </TableRow>
      </TableHeader>
      <TableBody>
        {items.map((item) => {
          const isProtected = PROTECTED_NS.has(item.name);
          const labelEntries = Object.entries(item.labels ?? {});
          return (
            <TableRow
              key={item.name}
              className="cursor-pointer transition-colors hover:bg-surface-2/70"
              onClick={() => onInspect({ kind: "namespaces", name: item.name })}
            >
              <TableCell className="font-mono text-small font-medium text-ink">{item.name}</TableCell>
              <TableCell>
                <Pill tone={item.status === "Active" ? "ok" : "warn"} size="sm">{item.status}</Pill>
              </TableCell>
              <TableCell>
                <div className="flex flex-wrap gap-1">
                  {labelEntries.slice(0, 3).map(([k, v]) => (
                    <Tag key={k} className="font-mono text-micro">{k}={v}</Tag>
                  ))}
                  {labelEntries.length > 3 ? <span className="font-mono text-micro text-ink-4">+{labelEntries.length - 3}</span> : null}
                </div>
              </TableCell>
              <TableCell className="text-micro text-ink-3">
                {item.created_at ? formatRelative(item.created_at) : "—"}
              </TableCell>
              <TableCell className="text-right" onClick={(e) => e.stopPropagation()}>
                <div className="inline-flex items-center justify-end gap-0.5">
                  <Button
                    size="icon-xs"
                    variant="ghost"
                    title={t("infra.k8s.action.filterNamespace")}
                    aria-label={t("infra.k8s.action.filterNamespace")}
                    onClick={() => onSelectNamespace(item.name)}
                  >
                    <Filter className="h-3.5 w-3.5" aria-hidden="true" />
                  </Button>
                  <Button size="icon-xs" variant="ghost" title="YAML" onClick={() => onInspect({ kind: "namespaces", name: item.name, initialTab: "yaml" })}>
                    <FileCode2 className="h-3.5 w-3.5" aria-hidden="true" />
                  </Button>
                  {canManage && !isProtected ? (
                    <Button size="icon-xs" variant="ghost" className="text-ink-3 hover:text-err" title={t("infra.k8s.action.delete")} onClick={() => onDelete(item.name)}>
                      <Trash2 className="h-3.5 w-3.5" aria-hidden="true" />
                    </Button>
                  ) : null}
                </div>
              </TableCell>
            </TableRow>
          );
        })}
      </TableBody>
    </Table>
  );
}

function EventsTable({
  items,
  showNamespace,
  onInspect,
  formatRelative,
}: {
  items: KubeEventItem[];
  showNamespace: boolean;
  onInspect: (target: InspectorTarget) => void;
  formatRelative: (iso: string) => string;
}) {
  const { t } = useI18n();
  return (
    <Table>
      <TableHeader>
        <TableRow>
          <TableHead className="w-[140px]">{t("infra.k8s.col.reason")}</TableHead>
          <TableHead className="w-[220px]">{t("infra.k8s.col.object")}</TableHead>
          <TableHead>{t("infra.k8s.col.message")}</TableHead>
          <TableHead className="w-[64px]">{t("infra.k8s.col.count")}</TableHead>
          <TableHead className="w-[100px]">{t("infra.k8s.col.lastSeen")}</TableHead>
        </TableRow>
      </TableHeader>
      <TableBody>
        {items.map((ev, idx) => {
          const targetKind = mapEventKindToResource(ev.involved_kind);
          return (
            <TableRow
              key={`${ev.namespace}/${ev.name}-${idx}`}
              className={cn(targetKind && "cursor-pointer transition-colors hover:bg-surface-2/70")}
              onClick={() => {
                if (!targetKind) return;
                onInspect({
                  kind: targetKind,
                  namespace: ev.involved_namespace || ev.namespace,
                  name: ev.involved_name,
                });
              }}
            >
              <TableCell>
                <Pill tone={ev.type === "Warning" ? "warn" : "neutral"} size="sm">
                  {ev.reason || ev.type}
                </Pill>
              </TableCell>
              <TableCell>
                <div className="flex flex-col gap-0.5">
                  <span className="font-mono text-mini font-medium text-ink">
                    {ev.involved_kind}/{ev.involved_name}
                  </span>
                  {showNamespace ? <span className="font-mono text-micro text-ink-4">{ev.involved_namespace || ev.namespace}</span> : null}
                </div>
              </TableCell>
              <TableCell className="max-w-[440px] text-mini text-ink-2">{ev.message}</TableCell>
              <TableCell className="font-mono text-mini tabular-nums text-ink-3">{ev.count}</TableCell>
              <TableCell className="text-micro text-ink-3">
                {ev.last_timestamp ? formatRelative(ev.last_timestamp) : "—"}
              </TableCell>
            </TableRow>
          );
        })}
      </TableBody>
    </Table>
  );
}
