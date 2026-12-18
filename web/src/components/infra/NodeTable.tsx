import { useMemo, useState } from "react";
import { AlertTriangle, ArrowDownToLine, ArrowUpRight, Boxes, Trash2 } from "lucide-react";

import { ModuleCard, useModuleViewMode } from "@/components/shell/ModulePage";
import { Checkbox } from "@/components/ui/checkbox";
import { EmptyHint } from "@/components/ui/empty";
import { EntityLink } from "@/components/ui/entity-link";
import { Pill, StatusDot, Tag } from "@/components/ui/pill";
import { useToast } from "@/components/ui/toast";
import { useI18n } from "@/lib/i18n";
import { drainNode, removeNode, type Cluster, type ClusterNode } from "@/lib/infra";
import type { Machine } from "@/lib/catalog";
import { useFormat } from "@/lib/useFormat";
import { useSession } from "@/lib/session";
import { cn } from "@/lib/cn";
import { ActionIcon, ConfirmActionModal, ModalLead, RenderField, useAsyncAction } from "./primitives";
import { clusterTone, formatBytes, formatMillicores } from "./shared";

/** Displays cluster nodes grouped by cluster with card/list views and drain/remove dialogs. */
export function NodeTable({ nodes, clusters, machines = [], onChanged, showCluster = true, compact = false, observed = true }: {
  nodes: ClusterNode[]; clusters: Cluster[]; machines?: Machine[]; onChanged: () => void;
  showCluster?: boolean; compact?: boolean; observed?: boolean;
}) {
  const { t } = useI18n();
  const format = useFormat();
  const view = useModuleViewMode();
  const session = useSession();
  const { toast } = useToast();
  const canManage = session.can("infra.node.manage");

  const [draining, setDraining] = useState<ClusterNode | null>(null);
  const [removing, setRemoving] = useState<ClusterNode | null>(null);
  const [ack, setAck] = useState(false);
  const [timeout, setTimeoutValue] = useState("30");
  const drainAct = useAsyncAction(), removeAct = useAsyncAction();

  const clusterMap = useMemo(() => new Map(clusters.map((c) => [c.id, c])), [clusters]);
  const machineMap = useMemo(() => new Map(machines.map((m) => [m.id, m.name])), [machines]);
  const clusterName = (id: string) => clusterMap.get(id)?.name ?? id.slice(0, 8);

  const groups = useMemo(() => {
    if (!showCluster) return [{ cluster: null as Cluster | null, items: nodes }];
    const byCluster = new Map<string, ClusterNode[]>();
    for (const n of nodes) { const l = byCluster.get(n.cluster_id); if (l) l.push(n); else byCluster.set(n.cluster_id, [n]); }
    return [
      ...clusters.filter((c) => byCluster.has(c.id)).map((c) => ({ cluster: c as Cluster | null, items: byCluster.get(c.id)! })),
      ...[...byCluster.entries()].filter(([id]) => !clusterMap.has(id)).map(([, items]) => ({ cluster: null as Cluster | null, items })),
    ];
  }, [clusters, clusterMap, nodes, showCluster]);

  if (nodes.length === 0) return <EmptyHint className="rounded-xl border border-dashed border-line-2 bg-surface-2 py-6" title={t("infra.node.empty")} />;

  return (
    <>
      <div className="flex flex-col gap-6">
        {groups.map((group, idx) => {
          const ready = group.items.filter((n) => n.ready && n.state !== "removed").length;
          const cTone = group.cluster ? clusterTone(group.cluster.state) : "neutral";
          const cards = group.items.map((node) => {
            const canDrain = node.state !== "removed" && node.state !== "draining" && node.state !== "drained";
            const canRemove = node.state === "drained" || node.state === "drain_failed";
            return (
              <ModuleCard
                key={node.id} compact={compact}
                media={<span className={cn("console-inset-tile grid size-11 flex-none place-items-center rounded-xl text-ink-2", !node.ready && "border border-warn-line bg-warn-bg/40")}><Boxes className="h-4 w-4" aria-hidden="true" /></span>}
                title={node.name}
                badges={<>
                  <StatusDot tone={observed ? (node.ready ? "ok" : node.state === "not_ready" ? "warn" : "off") : "off"} />
                  <Tag className="h-[18px] text-micro" title={t(node.role === "control_plane" ? "infra.node.controlPlane" : "infra.node.worker")}>{t(node.role === "control_plane" ? "infra.node.roleShort.controlPlane" : "infra.node.roleShort.worker")}</Tag>
                  {node.schedulable === false ? <StatusDot tone="warn" /> : null}
                </>}
                subtitle={node.machine_id ? <EntityLink kind="machine" id={node.machine_id} name={machineMap.get(node.machine_id) ?? t("infra.node.machineUnknown")} /> : t("infra.node.notRegistered")}
                meta={view === "list" ? <><span className="font-mono tabular-nums">{node.pods != null ? `${node.pods} ${t("infra.node.pods")}` : "—"}</span><span className="text-ink-4">·</span><span className="font-mono tabular-nums">{formatMillicores(node.cpu_millicores)}</span><span className="text-ink-4">·</span><span className="font-mono tabular-nums">{formatBytes(node.memory_bytes)}</span></> : undefined}
                footer={<span className="min-w-0 flex-1 truncate text-micro text-ink-4">{node.last_observed_at ? format.relative(node.last_observed_at) : "—"}</span>}
                footerActions={canManage ? (
                  <span className="flex flex-none items-center gap-1">
                    <ActionIcon icon={ArrowDownToLine} className="console-icon-pill size-7 rounded-full" label={t("infra.node.drain")} title={t(canDrain ? "infra.node.drain" : "infra.reason.node_not_drainable")} disabled={!canDrain} onClick={() => { setDraining(node); setAck(false); setTimeoutValue("30"); drainAct.setFailure(null); }} />
                    <ActionIcon icon={Trash2} className="console-icon-pill size-7 rounded-full" label={t("infra.node.remove")} title={t(canRemove ? "infra.node.remove" : "infra.reason.node_not_drained")} disabled={!canRemove} onClick={() => { setRemoving(node); removeAct.setFailure(null); }} />
                  </span>
                ) : undefined}
              >
                {!compact && view !== "list" ? (
                  <div className="grid grid-cols-3 gap-1.5">
                    {([[t("infra.node.pods"), node.pods ?? "—"], [t("infra.node.cpu"), formatMillicores(node.cpu_millicores)], [t("infra.node.memory"), formatBytes(node.memory_bytes)]] as const).map(([lbl, val]) => (
                      <div key={lbl} className="min-w-0 rounded-xl bg-surface/75 px-2.5 py-1.5">
                        <div className="text-[10px] leading-tight text-ink-4">{lbl}</div>
                        <div className="truncate font-mono text-mini font-semibold text-ink">{val}</div>
                      </div>
                    ))}
                  </div>
                ) : null}
              </ModuleCard>
            );
          });

          return (
            <section key={group.cluster?.id ?? `group-${idx}`} className="flex flex-col gap-3">
              {group.cluster ? (
                <header className="flex flex-wrap items-center gap-x-2 gap-y-1 px-0.5">
                  <StatusDot tone={cTone === "ok" || cTone === "warn" || cTone === "err" ? cTone : "off"} />
                  <h3 className="m-0 text-base font-semibold text-ink">{group.cluster.name}</h3>
                  <span className="text-tiny text-ink-3">{ready}/{group.items.length} {t("infra.node.ready")}</span>
                  <a href={`#/infra/clusters/${group.cluster.id}`} className="inline-flex items-center gap-1 rounded-xs text-tiny text-ink-3 transition-colors duration-150 hover:text-ink focus-visible:outline-none focus-visible:shadow-ring">{t("infra.node.viewCluster")}<ArrowUpRight className="h-3 w-3" aria-hidden="true" /></a>
                  <span className="ml-auto font-mono text-micro text-ink-3">{group.cluster.kubernetes_version ?? "—"}</span>
                </header>
              ) : null}
              {view === "list" ? <div className="module-list overflow-hidden rounded-[20px]" data-module-list="">{cards}</div> : <div className="card-stagger grid gap-3 desk:grid-cols-2 xl:grid-cols-3" data-module-grid="">{cards}</div>}
            </section>
          );
        })}
      </div>

      <ConfirmActionModal
        open={Boolean(draining)} onClose={() => setDraining(null)} title={t("infra.node.drainTitle")}
        description={draining ? `${draining.name} · ${clusterName(draining.cluster_id)}` : undefined}
        lead={<ModalLead icon={<AlertTriangle className="ic" />} tone="warn" />}
        body={draining?.pods == null ? t("infra.node.drainUnknown") : t("infra.node.drainBody", { count: draining.pods })}
        bodyTone="warn" confirmLabel={t("infra.node.drainConfirm")} confirmVariant="primary"
        busy={drainAct.busy} disabled={!ack} failure={drainAct.failure}
        onConfirm={() => draining && !drainAct.busy && ack && void drainAct.run(async () => {
          const op = await drainNode(session.config, session.config.workspaceId ?? "", draining.cluster_id, draining.id, { acknowledge_workloads: true, timeout_seconds: Number(timeout) || 30 });
          setDraining(null);
          toast(op.state === "failed" || op.state === "blocked" ? { message: t("infra.node.drainBlocked"), tone: "error" } : { message: t("infra.node.drainStarted") });
          onChanged();
        })}
      >
        <div className="grid gap-2.5 desk:grid-cols-[1fr_120px]">
          <div className="flex items-center gap-2 rounded-[10px] border border-line bg-surface-2 px-3 py-2 text-tiny text-ink-2">
            <Tag>{t("infra.node.impact")}</Tag><span>{draining?.pods == null ? "—" : draining.pods} {t("infra.node.pods")}</span>
            <span className="text-ink-3">{t(draining?.schedulable ? "infra.node.schedulable" : "infra.node.unschedulable")}</span>
          </div>
          <RenderField field={{ kind: "input", id: "drain-timeout", type: "number", min: 1, max: 300, label: t("infra.node.drainTimeout"), value: timeout, onChange: setTimeoutValue }} />
        </div>
        <label htmlFor="drain-ack" className="flex cursor-pointer items-center gap-2 text-mini text-ink-2">
          <Checkbox id="drain-ack" checked={ack} onCheckedChange={(v) => setAck(v === true)} /><span>{t("infra.node.drainAck")}</span>
        </label>
      </ConfirmActionModal>

      <ConfirmActionModal
        open={Boolean(removing)} onClose={() => setRemoving(null)} title={t("infra.node.removeTitle")}
        description={removing ? `${removing.name} · ${clusterName(removing.cluster_id)}` : undefined}
        lead={<ModalLead icon={<Trash2 className="ic" />} tone="neutral" />} body={t("infra.node.removeBody")}
        confirmLabel={t("infra.node.removeConfirm")} busy={removeAct.busy} failure={removeAct.failure}
        onConfirm={() => removing && !removeAct.busy && void removeAct.run(async () => {
          await removeNode(session.config, session.config.workspaceId ?? "", removing.cluster_id, removing.id);
          setRemoving(null); toast({ message: t("infra.node.removeStarted") }); onChanged();
        })}
      >
        <div className={cn("flex items-center gap-2 text-tiny", removing?.state === "drained" ? "text-ok" : "text-warn")}>
          <Pill tone={removing?.state === "drained" ? "ok" : "warn"} size="sm">{removing ? t(`infra.node.state.${removing.state}`) : t("infra.reason.node_not_drained")}</Pill>
        </div>
      </ConfirmActionModal>
    </>
  );
}
