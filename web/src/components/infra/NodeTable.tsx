import { useMemo, useState } from "react";
import { AlertTriangle, ArrowDownToLine, ArrowUpRight, Boxes, Trash2 } from "lucide-react";

import { ModuleCard, useModuleViewMode } from "@/components/shell/ModulePage";
import { Button } from "@/components/ui/button";
import { EmptyHint } from "@/components/ui/empty";
import { EntityLink } from "@/components/ui/entity-link";
import { Modal } from "@/components/ui/modal";
import { FormField } from "@/components/ui/form-field";
import { Checkbox } from "@/components/ui/checkbox";
import { Input } from "@/components/ui/input";
import { Pill, StatusDot, Tag } from "@/components/ui/pill";
import { useToast } from "@/components/ui/toast";
import { ApiFailure } from "@/lib/errors";
import { useI18n } from "@/lib/i18n";
import { drainNode, removeNode, type Cluster, type ClusterNode } from "@/lib/infra";
import type { Machine } from "@/lib/catalog";
import { useFormat } from "@/lib/useFormat";
import { useSession } from "@/lib/session";
import { cn } from "@/lib/cn";
import { clusterTone, formatBytes, formatMillicores, InfraError } from "./shared";

/**
 * Nodes grouped by cluster, as cards or one list per cluster: readiness and Daemon presence
 * stay separate facts; drain and remove show an impact preview first.
 */
export function NodeTable({
  nodes,
  clusters,
  machines = [],
  onChanged,
  showCluster = true,
  compact = false,
  observed = true,
}: {
  nodes: ClusterNode[];
  clusters: Cluster[];
  /** Resolves a node's machine_id back to a machine name: nodes belong to clusters, machines are the computers running the Daemon. */
  machines?: Machine[];
  onChanged: () => void;
  showCluster?: boolean;
  compact?: boolean;
  /** Whether the node observations are current: an unreachable or expired cluster has historical counts. */
  observed?: boolean;
}) {
  const { t } = useI18n();
  const format = useFormat();
  const view = useModuleViewMode();
  const session = useSession();
  const canManage = session.can("infra.node.manage");
  const { toast } = useToast();
  const [draining, setDraining] = useState<ClusterNode | null>(null);
  const [removing, setRemoving] = useState<ClusterNode | null>(null);
  const [ack, setAck] = useState(false);
  const [timeout, setTimeoutValue] = useState("30");
  const [busy, setBusy] = useState(false);
  const [failure, setFailure] = useState<ApiFailure | null>(null);
  const [removeFailure, setRemoveFailure] = useState<ApiFailure | null>(null);

  const clusterName = (id: string) => clusters.find((cluster) => cluster.id === id)?.name ?? id.slice(0, 8);
  const machineName = (id?: string | null) => (id ? machines.find((machine) => machine.id === id)?.name : undefined);

  const groups = useMemo(() => {
    if (!showCluster) return [{ cluster: null as Cluster | null, items: nodes }];
    const byCluster = new Map<string, ClusterNode[]>();
    for (const node of nodes) {
      byCluster.set(node.cluster_id, [...(byCluster.get(node.cluster_id) ?? []), node]);
    }
    const known = clusters
      .filter((cluster) => byCluster.has(cluster.id))
      .map((cluster) => ({ cluster: cluster as Cluster | null, items: byCluster.get(cluster.id) ?? [] }));
    const unknown = [...byCluster.entries()]
      .filter(([id]) => !clusters.some((cluster) => cluster.id === id))
      .map(([, items]) => ({ cluster: null as Cluster | null, items }));
    return [...known, ...unknown];
  }, [clusters, nodes, showCluster]);

  const openDrain = (node: ClusterNode) => {
    setDraining(node);
    setAck(false);
    setTimeoutValue("30");
    setFailure(null);
  };

  const submitDrain = async () => {
    if (!draining || busy || !ack) return;
    setBusy(true);
    setFailure(null);
    try {
      const operation = await drainNode(session.config, session.config.workspaceId ?? "", draining.cluster_id, draining.id, {
        acknowledge_workloads: true,
        timeout_seconds: Number(timeout) || 30,
      });
      setDraining(null);
      if (operation.state === "failed" || operation.state === "blocked") {
        toast({ message: t("infra.node.drainBlocked"), tone: "error" });
      } else {
        toast({ message: t("infra.node.drainStarted") });
      }
      onChanged();
    } catch (error) {
      setFailure(error instanceof ApiFailure ? error : null);
    } finally {
      setBusy(false);
    }
  };

  const submitRemove = async () => {
    if (!removing || busy) return;
    setBusy(true);
    setRemoveFailure(null);
    try {
      await removeNode(session.config, session.config.workspaceId ?? "", removing.cluster_id, removing.id);
      setRemoving(null);
      toast({ message: t("infra.node.removeStarted") });
      onChanged();
    } catch (error) {
      setRemoveFailure(error instanceof ApiFailure ? error : null);
    } finally {
      setBusy(false);
    }
  };

  const drainable = (node: ClusterNode) => node.state !== "removed" && node.state !== "draining" && node.state !== "drained";
  const removable = (node: ClusterNode) => node.state === "drained" || node.state === "drain_failed";

  if (nodes.length === 0) {
    return (
      <EmptyHint className="rounded-xl border border-dashed border-line-2 bg-surface-2 py-6" title={t("infra.node.empty")} />
    );
  }

  return (
    <>
      <div className="flex flex-col gap-6">
        {groups.map((group, index) => {
          const ready = group.items.filter((node) => node.ready && node.state !== "removed").length;
          const total = group.items.length;
          return (
            <section key={group.cluster?.id ?? `group-${index}`} className="flex flex-col gap-3">
              {group.cluster ? (
                <header className="flex flex-wrap items-center gap-x-2 gap-y-1 px-0.5">
                  <StatusDot
                    tone={
                      clusterTone(group.cluster.state) === "ok"
                        ? "ok"
                        : clusterTone(group.cluster.state) === "warn"
                          ? "warn"
                          : clusterTone(group.cluster.state) === "err"
                            ? "err"
                            : "off"
                    }
                  />
                  <h3 className="m-0 text-base font-semibold text-ink">{group.cluster.name}</h3>
                  <span className="text-tiny text-ink-3">
                    {ready}/{total} {t("infra.node.ready")}
                  </span>
                  <a
                    href={`#/infra/clusters/${group.cluster.id}`}
                    className="inline-flex items-center gap-1 rounded-xs text-tiny text-ink-3 transition-colors duration-150 hover:text-ink focus-visible:outline-none focus-visible:shadow-ring"
                  >
                    {t("infra.node.viewCluster")}
                    <ArrowUpRight className="h-3 w-3" aria-hidden="true" />
                  </a>
                  <span className="ml-auto font-mono text-micro text-ink-3">{group.cluster.kubernetes_version ?? "—"}</span>
                </header>
              ) : null}

              {(() => {
                const cards = group.items.map((node) => {
                  return (
                    <ModuleCard
                      key={node.id}
                      compact={compact}
                      media={
                        <span
                          className={cn(
                            "console-inset-tile grid size-11 flex-none place-items-center rounded-xl text-ink-2",
                            !node.ready && "border border-warn-line bg-warn-bg/40",
                          )}
                        >
                          <Boxes className="h-4 w-4" aria-hidden="true" />
                        </span>
                      }
                      title={node.name}
                      badges={
                        <>
                          {/* A stale observation cannot vouch for a node, so the dot stays neutral. */}
                          <StatusDot
                            tone={observed ? (node.ready ? "ok" : node.state === "not_ready" ? "warn" : "off") : "off"}
                          />
                          <Tag className="h-[18px] text-micro" title={node.role === "control_plane" ? t("infra.node.controlPlane") : t("infra.node.worker")}>
                            {node.role === "control_plane" ? t("infra.node.roleShort.controlPlane") : t("infra.node.roleShort.worker")}
                          </Tag>
                          {node.schedulable === false ? (
                            <StatusDot tone="warn" />
                          ) : null}
                        </>
                      }
                      subtitle={
                        node.machine_id ? (
                          <EntityLink
                            kind="machine"
                            id={node.machine_id}
                            name={machineName(node.machine_id) ?? t("infra.node.machineUnknown")}
                          />
                        ) : (
                          t("infra.node.notRegistered")
                        )
                      }
                      meta={
                        view === "list" ? (
                          <>
                            <span className="font-mono tabular-nums">
                              {node.pods !== undefined && node.pods !== null
                                ? `${node.pods} ${t("infra.node.pods")}`
                                : "—"}
                            </span>
                            <span className="text-ink-4">·</span>
                            <span className="font-mono tabular-nums">{formatMillicores(node.cpu_millicores)}</span>
                            <span className="text-ink-4">·</span>
                            <span className="font-mono tabular-nums">{formatBytes(node.memory_bytes)}</span>
                          </>
                        ) : undefined
                      }
                      footer={
                        <span className="min-w-0 flex-1 truncate text-micro text-ink-4">
                          {node.last_observed_at ? format.relative(node.last_observed_at) : "—"}
                        </span>
                      }
                      footerActions={
                        canManage ? (
                          <span className="flex flex-none items-center gap-1">
                            <Button
                              size="icon-xs"
                              variant="ghost"
                              className="console-icon-pill size-7 rounded-full"
                              aria-label={t("infra.node.drain")}
                              title={!drainable(node) ? t("infra.reason.node_not_drainable") : t("infra.node.drain")}
                              disabled={!drainable(node)}
                              onClick={() => openDrain(node)}
                            >
                              <ArrowDownToLine className="ic h-3.5 w-3.5" aria-hidden="true" />
                            </Button>
                            <Button
                              size="icon-xs"
                              variant="ghost"
                              className="console-icon-pill size-7 rounded-full"
                              aria-label={t("infra.node.remove")}
                              title={!removable(node) ? t("infra.reason.node_not_drained") : t("infra.node.remove")}
                              disabled={!removable(node)}
                              onClick={() => {
                                setRemoving(node);
                                setRemoveFailure(null);
                              }}
                            >
                              <Trash2 className="ic h-3.5 w-3.5" aria-hidden="true" />
                            </Button>
                          </span>
                        ) : undefined
                      }
                    >
                      {!compact && view !== "list" ? (
                        <div className="grid grid-cols-3 gap-1.5">
                          <div className="min-w-0 rounded-xl bg-surface/75 px-2.5 py-1.5">
                            <div className="text-[10px] leading-tight text-ink-4">{t("infra.node.pods")}</div>
                            <div className="truncate font-mono text-mini font-semibold text-ink">
                              {node.pods ?? "—"}
                            </div>
                          </div>
                          <div className="min-w-0 rounded-xl bg-surface/75 px-2.5 py-1.5">
                            <div className="text-[10px] leading-tight text-ink-4">{t("infra.node.cpu")}</div>
                            <div className="truncate font-mono text-mini font-semibold text-ink">
                              {formatMillicores(node.cpu_millicores)}
                            </div>
                          </div>
                          <div className="min-w-0 rounded-xl bg-surface/75 px-2.5 py-1.5">
                            <div className="text-[10px] leading-tight text-ink-4">{t("infra.node.memory")}</div>
                            <div className="truncate font-mono text-mini font-semibold text-ink">
                              {formatBytes(node.memory_bytes)}
                            </div>
                          </div>
                        </div>
                      ) : null}
                    </ModuleCard>
                  );
                });
                return view === "list" ? (
                  <div className="module-list overflow-hidden rounded-[20px]" data-module-list="">
                    {cards}
                  </div>
                ) : (
                  <div className="card-stagger grid gap-3 desk:grid-cols-2 xl:grid-cols-3" data-module-grid="">
                    {cards}
                  </div>
                );
              })()}
            </section>
          );
        })}
      </div>

      <Modal
        open={Boolean(draining)}
        onClose={() => setDraining(null)}
        parent={t("infra.title")}
        title={t("infra.node.drainTitle")}
        description={draining ? `${draining.name} · ${clusterName(draining.cluster_id)}` : undefined}
        lead={<span className="grid h-9 w-9 place-items-center rounded-[10px] bg-warn-bg text-warn"><AlertTriangle className="ic" /></span>}
        footer={
          <>
            <Button onClick={() => setDraining(null)}>{t("common.cancel")}</Button>
            <Button variant="primary" onClick={() => void submitDrain()} disabled={!ack || busy}>
              {t("infra.node.drainConfirm")}
            </Button>
          </>
        }
      >
        <div className="rounded-xl border border-warn-line bg-warn-bg px-3.5 py-3 text-mini text-ink-2">
          {draining?.pods == null
            ? t("infra.node.drainUnknown")
            : t("infra.node.drainBody", { count: draining.pods })}
        </div>
        <div className="grid gap-2.5 desk:grid-cols-[1fr_120px]">
          <div className="flex items-center gap-2 rounded-[10px] border border-line bg-surface-2 px-3 py-2 text-tiny text-ink-2">
            <Tag>{t("infra.node.impact")}</Tag>
            <span>{draining?.pods == null ? "—" : draining.pods} {t("infra.node.pods")}</span>
            <span className="text-ink-3">{draining?.schedulable ? t("infra.node.schedulable") : t("infra.node.unschedulable")}</span>
          </div>
          <FormField label={t("infra.node.drainTimeout")} htmlFor="drain-timeout">
            <Input id="drain-timeout" type="number" min={1} max={300} value={timeout} onChange={(event) => setTimeoutValue(event.target.value)} />
          </FormField>
        </div>
        <label htmlFor="drain-ack" className="flex cursor-pointer items-center gap-2 text-mini text-ink-2">
          <Checkbox id="drain-ack" checked={ack} onCheckedChange={(next) => setAck(next === true)} />
          <span>{t("infra.node.drainAck")}</span>
        </label>
        {failure ? <InfraError failure={failure} /> : null}
      </Modal>

      <Modal
        open={Boolean(removing)}
        onClose={() => setRemoving(null)}
        parent={t("infra.title")}
        title={t("infra.node.removeTitle")}
        description={removing ? `${removing.name} · ${clusterName(removing.cluster_id)}` : undefined}
        lead={<span className="grid h-9 w-9 place-items-center rounded-[10px] bg-surface-3 text-ink-2"><Trash2 className="ic" /></span>}
        footer={
          <>
            <Button onClick={() => setRemoving(null)}>{t("common.cancel")}</Button>
            <Button variant="danger" onClick={() => void submitRemove()} disabled={busy}>
              {t("infra.node.removeConfirm")}
            </Button>
          </>
        }
      >
        <div className="rounded-xl border border-line bg-surface-2 px-3.5 py-3 text-mini text-ink-2">{t("infra.node.removeBody")}</div>
        {removeFailure ? <InfraError failure={removeFailure} /> : null}
        <div className={cn("flex items-center gap-2 text-tiny", removing?.state === "drained" ? "text-ok" : "text-warn")}>
          <Pill tone={removing?.state === "drained" ? "ok" : "warn"} size="sm">
            {removing ? t(`infra.node.state.${removing.state}`) : t("infra.reason.node_not_drained")}
          </Pill>
        </div>
      </Modal>
    </>
  );
}
