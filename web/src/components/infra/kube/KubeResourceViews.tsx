import { useCallback, useEffect, useMemo, useState } from "react";
import { Plus, RefreshCw, Search } from "lucide-react";

import { MosaicSpinner } from "@/components/gent/MosaicSpinner";
import { Button } from "@/components/ui/button";
import { Card } from "@/components/ui/card";
import { Input } from "@/components/ui/input";
import { Segmented } from "@/components/ui/segmented";
import { useToast } from "@/components/ui/toast";
import type { Machine } from "@/lib/catalog";
import { cn } from "@/lib/cn";
import { ApiFailure } from "@/lib/errors";
import { useI18n } from "@/lib/i18n";
import { isNodeJoinSupported, type Cluster, type ClusterNode } from "@/lib/infra";
import {
  listKubeResources,
  restartKubeWorkload,
  triggerKubeCronJob,
  type KubeDeploymentItem,
  type KubeResourceKind,
  type KubeStatefulSetItem,
} from "@/lib/kube";
import { useSession } from "@/lib/session";
import { useFormat } from "@/lib/useFormat";
import { NodeTable } from "../NodeTable";
import { InfraError } from "../shared";
import { KubeResourceTableSwitch } from "./KubeResourceTableSwitch";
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
  const showNamespace = namespace === "_all";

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

  const formatRelative = useCallback((iso: string) => format.relative(iso), [format]);

  const handleRestart = useCallback(
    async (targetKind: "deployments" | "statefulsets" | "daemonsets", ns: string, name: string) => {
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
    },
    [cluster.id, load, onChanged, session.config, t, toast],
  );

  const handleTriggerCronJob = useCallback(
    async (ns: string, name: string) => {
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
    },
    [cluster.id, load, onChanged, session.config, t, toast],
  );

  const handleDeleteNamespaced = useCallback(
    (ns: string, name: string) => onRequestDelete({ kind, namespace: ns, name }),
    [kind, onRequestDelete],
  );

  const handleDeleteNamespace = useCallback(
    (name: string) => onRequestDelete({ kind: "namespaces", name }),
    [onRequestDelete],
  );

  const handleScaleDeployment = useCallback(
    (item: KubeDeploymentItem | KubeStatefulSetItem) =>
      onOpenScale({ kind: "deployments", namespace: item.namespace, name: item.name, currentReplicas: item.desired_replicas }),
    [onOpenScale],
  );

  const handleScaleStatefulSet = useCallback(
    (item: KubeDeploymentItem | KubeStatefulSetItem) =>
      onOpenScale({ kind: "statefulsets", namespace: item.namespace, name: item.name, currentReplicas: item.desired_replicas }),
    [onOpenScale],
  );

  const handleRestartDeployment = useCallback((ns: string, name: string) => void handleRestart("deployments", ns, name), [handleRestart]);
  const handleRestartStatefulSet = useCallback((ns: string, name: string) => void handleRestart("statefulsets", ns, name), [handleRestart]);
  const handleRestartDaemonSet = useCallback((ns: string, name: string) => void handleRestart("daemonsets", ns, name), [handleRestart]);
  const handleTrigger = useCallback((ns: string, name: string) => void handleTriggerCronJob(ns, name), [handleTriggerCronJob]);

  const kindOptions = useMemo(
    () => kinds.map((k) => ({ value: k, label: t(`infra.k8s.kind.${k}`) })),
    [kinds, t],
  );

  return (
    <div className="flex flex-col gap-3">
      <div className="flex flex-wrap items-center gap-2">
        {kinds.length > 1 ? (
          <Segmented<KubeResourceKind>
            value={kind}
            onValueChange={setKind}
            size="sm"
            label={section}
            options={kindOptions}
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
            <KubeResourceTableSwitch
              kind={kind}
              items={filtered}
              showNamespace={showNamespace}
              canManage={canManage}
              canReadLogs={canReadLogs}
              canPodExec={canPodExec}
              busyKey={busyKey}
              onInspect={onInspect}
              onOpenTerminal={onOpenTerminal}
              onScaleDeployment={handleScaleDeployment}
              onScaleStatefulSet={handleScaleStatefulSet}
              onRestartDeployment={handleRestartDeployment}
              onRestartStatefulSet={handleRestartStatefulSet}
              onRestartDaemonSet={handleRestartDaemonSet}
              onTriggerCronJob={handleTrigger}
              onDeleteNamespaced={handleDeleteNamespaced}
              onDeleteNamespace={handleDeleteNamespace}
              onToggleCordon={onToggleCordon}
              onSelectNamespace={onSelectNamespace}
              formatRelative={formatRelative}
            />
          </div>
        )}
      </Card>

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
