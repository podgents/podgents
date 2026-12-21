import { memo, useCallback, useEffect, useMemo, useState, type ReactNode } from "react";
import { FileCode2, Filter, Lock, LockOpen, Play, Plus, RefreshCw, RotateCw, ScrollText, SlidersHorizontal, TerminalSquare, Trash2 } from "lucide-react";

import { Card } from "@/components/ui/card";
import { Tag } from "@/components/ui/pill";
import { Segmented } from "@/components/ui/segmented";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table";
import { useToast } from "@/components/ui/toast";
import type { Machine } from "@/lib/catalog";
import { cn } from "@/lib/cn";
import { useI18n } from "@/lib/i18n";
import { isNodeJoinSupported, type Cluster, type ClusterNode } from "@/lib/infra";
import { formatKubeCpu, formatKubeMemory, listKubeResources, mapEventKindToResource, restartKubeWorkload, triggerKubeCronJob, type KubeResourceKind } from "@/lib/kube";
import type * as K from "@/lib/kube";
import { useSession } from "@/lib/session";
import { useFormat } from "@/lib/useFormat";
import { NodeTable } from "../NodeTable";
import { InfraError } from "../shared";
import { ActionIcon, DotLabel, IconBtn, KeyTags, MonoTag, podTone, PROTECTED_NS, SearchInput, SpinnerBox, StatusPill, toFailure, useAbortLoad } from "./kubeShared";
import type { InspectorTarget } from "./ResourceInspectorSheet";
import type { ScaleTarget } from "./ScaleWorkloadDialog";

export type ResourceSection = "workloads" | "network" | "config" | "nodes" | "namespaces" | "events";

const SECTION_KINDS: Record<ResourceSection, [KubeResourceKind, ...KubeResourceKind[]]> = {
  workloads: ["pods", "deployments", "statefulsets", "daemonsets", "jobs", "cronjobs"],
  network: ["services", "ingresses"], config: ["configmaps", "secrets", "pvcs"],
  nodes: ["nodes"], namespaces: ["namespaces"], events: ["events"],
};
const SEARCH_FIELDS = ["name", "namespace", "node", "pod_ip", "cluster_ip", "reason", "message", "involved_name", "internal_ip"] as const;

type RowItem = Record<string, unknown>;
type PillTone = "ok" | "warn" | "err" | "neutral";
interface Props {
  cluster: Cluster; clusters: Cluster[]; machines: Machine[]; platformNodes: ClusterNode[]; nodesCurrent: boolean;
  section: ResourceSection; namespace: string; refreshTick: number;
  canManage: boolean; canJoinNode: boolean; canReadLogs: boolean; canPodExec: boolean;
  onInspect: (t: InspectorTarget) => void; onOpenTerminal: (ns: string, pod: string, c?: string) => void;
  onOpenScale: (t: ScaleTarget) => void; onRequestDelete: (t: { kind: KubeResourceKind; namespace?: string; name: string }) => void;
  onToggleCordon: (n: string, u: boolean) => void; onCreateNamespace: () => void;
  onSelectNamespace: (ns: string) => void; onJoinNode: () => void; onChanged: () => void;
}
type Actions = Pick<Props, "canManage" | "canReadLogs" | "canPodExec" | "onInspect" | "onOpenTerminal" | "onOpenScale" | "onRequestDelete" | "onToggleCordon" | "onSelectNamespace"> & {
  showNs: boolean; fmtAge: (iso: string) => string;
  onWorkloadOp: (op: "deployments" | "statefulsets" | "daemonsets" | "cronjobs", ns: string, name: string) => void;
};
interface RowCtx extends Actions { kind: KubeResourceKind; busy: boolean; t: (k: string) => string; }
interface Col<T = RowItem> { label: string; lit?: boolean; head?: string; cell?: string; title?: (i: T) => string | undefined; render: (i: T, ctx: RowCtx) => ReactNode; }
interface Spec<T = RowItem> {
  key?: (i: T, idx: number) => string; inspectTarget?: (i: T) => InspectorTarget | null; busyKey?: (i: T) => string;
  actionsWidth?: string | false; canDelete?: (i: T, ctx: RowCtx) => boolean; leading?: (i: T, ctx: RowCtx) => ReactNode; cols: Col<T>[];
}

const Stack = ({ name, sub, badge, cls = "text-small" }: { name: string; sub?: ReactNode; badge?: ReactNode; cls?: string }) => (
  <div className="flex flex-col gap-0.5">
    <div className={badge ? "flex items-center gap-1.5" : undefined}><span className={cn("font-mono font-medium text-ink", cls)}>{name}</span>{badge}</div>{sub}
  </div>
);
const subMono = (v?: string) => (v ? <span className="font-mono text-micro text-ink-4">{v}</span> : null);
const MONO = "font-mono text-micro text-ink-3", NUM = "font-mono text-mini tabular-nums text-ink-2";
const c = <T,>(k: string, render: (i: T, ctx: RowCtx) => ReactNode, head?: string, cell?: string, title?: (i: T) => string | undefined, lit?: boolean): Col<T> =>
  ({ label: lit ? k : `infra.k8s.col.${k}`, lit, render, head, cell, title });
const field = <T extends Record<string, any>>(k: string, f: keyof T, head?: string, cell = MONO, lit?: boolean) => c<T>(k, (i) => String(i[f] || "—"), head, cell, undefined, lit);
const pill = <T,>(k: string, text: (i: T, ctx: RowCtx) => string, tone: (i: T) => PillTone, head: string) => c<T>(k, (i, ctx) => <StatusPill tone={tone(i)}>{text(i, ctx)}</StatusPill>, head);
const dateCol = (k = "age", f = "created_at", head = "w-[100px]"): Col<any> => c(k, (i, ctx) => (i[f] ? ctx.fmtAge(String(i[f])) : "—"), head, "text-micro text-ink-3");
const nameCol: Col<any> = c("name", (i, ctx) => <Stack name={i.name} sub={ctx.showNs ? subMono(i.namespace) : null} />);
const spec = <T,>(s: Spec<T>): Spec<any> => s;
const stdSpec = <T,>(cols: Col<T>[], extra?: Omit<Spec<T>, "cols">) => spec<T>({ ...extra, cols: [nameCol, ...cols, dateCol()] });

const workloadSpec = (kind: "deployments" | "statefulsets" | "daemonsets") => stdSpec<any>([
  c("ready", (i) => {
    const [r, d] = kind === "daemonsets" ? [i.ready, i.desired] : [i.ready_replicas, i.desired_replicas];
    return <DotLabel tone={kind !== "daemonsets" && d === 0 ? "off" : r >= d ? "ok" : "warn"} text={`${r}/${d}`} className="font-mono tabular-nums" />;
  }, "w-[110px]"),
  c("images", (i) => i.images.join(", ") || "—", undefined, `max-w-[320px] truncate ${MONO}`, (i) => (kind === "daemonsets" ? undefined : i.images.join(", "))),
], {
  busyKey: (i) => `${kind}:${i.namespace}/${i.name}`, actionsWidth: kind === "daemonsets" ? "w-[116px]" : "w-[148px]",
  leading: (i, ctx) => ctx.canManage ? <>
    {kind !== "daemonsets" ? <ActionIcon label={ctx.t("infra.k8s.action.scale")} icon={SlidersHorizontal} onClick={() => ctx.onOpenScale({ kind, namespace: i.namespace, name: i.name, currentReplicas: i.desired_replicas })} /> : null}
    <ActionIcon label={ctx.t("infra.k8s.action.restart")} icon={RotateCw} disabled={ctx.busy} spinning={ctx.busy} onClick={() => ctx.onWorkloadOp(kind, i.namespace, i.name)} />
  </> : null,
});

// Declarative schema registry covering all 14 Kubernetes resource kinds.
const TABLE_SPECS: Record<KubeResourceKind, Spec<any>> = {
  pods: spec<K.KubePodItem>({
    actionsWidth: "w-[152px]",
    cols: [
      c("name", (p, ctx) => <Stack name={p.name} sub={<div className="flex items-center gap-1.5 text-micro text-ink-4">{ctx.showNs ? <span className="font-mono">{p.namespace}</span> : null}{p.pod_ip ? <span className="font-mono">{p.pod_ip}</span> : null}</div>} />),
      c("status", (p) => { const tone = podTone(p); return <DotLabel tone={tone} text={p.deleting ? "Terminating" : p.waiting_reason || p.phase} textClass={cn(tone === "err" && "font-medium text-err")} />; }, "w-[140px]"),
      c("ready", (p) => `${p.ready_containers}/${p.total_containers}`, "w-[68px]", NUM),
      c("restarts", (p) => <span className={cn("font-mono text-mini tabular-nums", p.restarts > 0 ? "font-semibold text-warn" : "text-ink-3")}>{p.restarts}</span>, "w-[72px]"),
      c("resources", (p) => (p.cpu_millicores != null || p.memory_bytes != null ? `${formatKubeCpu(p.cpu_millicores)} · ${formatKubeMemory(p.memory_bytes)}` : "—"), "w-[150px]", `${MONO} tabular-nums`),
      c("node", (p) => p.node || "—", "w-[140px]", `max-w-[140px] truncate ${MONO}`, (p) => p.node),
      dateCol("age", "created_at", "w-[96px]"),
    ],
    leading: (p, ctx) => <>
      {ctx.canReadLogs ? <ActionIcon label={ctx.t("infra.k8s.action.logs")} icon={ScrollText} onClick={() => ctx.onInspect({ kind: "pods", namespace: p.namespace, name: p.name, initialTab: "logs" })} /> : null}
      {ctx.canPodExec ? <ActionIcon label={ctx.t("infra.k8s.action.exec")} icon={TerminalSquare} onClick={() => ctx.onOpenTerminal(p.namespace, p.name, p.containers?.[0]?.name)} /> : null}
    </>,
  }),
  deployments: workloadSpec("deployments"), statefulsets: workloadSpec("statefulsets"), daemonsets: workloadSpec("daemonsets"),
  jobs: stdSpec<K.KubeJobItem>([pill("status", (i) => i.status, (i) => (i.status === "Complete" ? "ok" : i.status === "Failed" ? "err" : "warn"), "w-[110px]"), c("completions", (i) => `${i.succeeded}/${i.completions}`, "w-[110px]", NUM)]),
  cronjobs: spec<K.KubeCronJobItem>({
    busyKey: (i) => `cronjobs:${i.namespace}/${i.name}`, actionsWidth: "w-[116px]",
    cols: [
      nameCol, field("schedule", "schedule", "w-[150px]", "font-mono text-mini text-ink-2"),
      pill("status", (i, ctx) => ctx.t(i.suspend ? "infra.k8s.status.suspended" : "infra.k8s.status.active"), (i) => (i.suspend ? "neutral" : "ok"), "w-[100px]"),
      dateCol("lastSchedule", "last_schedule_time", "w-[120px]"),
    ],
    leading: (i, ctx) => ctx.canManage ? <ActionIcon label={ctx.t("infra.k8s.action.trigger")} icon={Play} disabled={ctx.busy} spinning={ctx.busy} onClick={() => ctx.onWorkloadOp("cronjobs", i.namespace, i.name)} /> : null,
  }),
  services: stdSpec<K.KubeServiceItem>([
    c("type", (i) => <MonoTag>{i.type}</MonoTag>, "w-[120px]"), field("ip", "cluster_ip", "w-[140px]", "font-mono text-micro text-ink-2"),
    c("ports", (i) => <div className="flex flex-wrap gap-1">{i.ports.length ? i.ports.map((p) => <MonoTag key={p}>{p}</MonoTag>) : "—"}</div>),
  ]),
  ingresses: spec<K.KubeIngressItem>({
    cols: [
      c("name", (i, ctx) => <Stack name={i.name} sub={ctx.showNs ? subMono(i.namespace) : null} badge={i.tls ? <StatusPill tone="ok">TLS</StatusPill> : undefined} />),
      c("hosts", (i) => <>{i.backends[0] || i.hosts.join(", ") || "—"}{i.backends.length > 1 ? <span className="ml-1 text-ink-4">+{i.backends.length - 1}</span> : null}</>, undefined, "max-w-[360px] truncate font-mono text-micro text-ink-2", (i) => i.backends.join("\n")),
      field("Class", "ingress_class", "w-[120px]", MONO, true), dateCol(),
    ],
  }),
  configmaps: stdSpec<K.KubeConfigMapItem>([c("keys", (i) => <KeyTags items={i.keys} max={4} />)]),
  secrets: stdSpec<K.KubeSecretItem>([field("type", "secret_type", "w-[180px]"), c("keys", (i) => <KeyTags items={i.keys} max={4} />)]),
  pvcs: stdSpec<K.KubePVCItem>([pill("status", (i) => i.status, (i) => (i.status === "Bound" ? "ok" : "warn"), "w-[100px]"), field("capacity", "capacity", "w-[100px]", "font-mono text-mini text-ink-2"), field("storageClass", "storage_class", "w-[160px]")]),
  nodes: spec<K.KubeNodeItem>({
    key: (n) => n.name, actionsWidth: "w-[116px]", canDelete: () => false,
    cols: [
      c("name", (n, ctx) => <Stack name={n.name} badge={<Tag className="h-[18px] text-micro">{ctx.t(n.role === "control_plane" ? "infra.node.roleShort.controlPlane" : "infra.node.roleShort.worker")}</Tag>} sub={subMono([n.internal_ip, n.os_image].filter(Boolean).join(" · ") || "—")} />),
      c("status", (n, ctx) => <DotLabel tone={n.ready ? "ok" : "err"} text={ctx.t(n.ready ? "infra.node.ready" : "infra.node.notReady")} extra={!n.schedulable ? <StatusPill tone="warn">{ctx.t("infra.node.unschedulable")}</StatusPill> : null} />, "w-[140px]"),
      c("resources", (n) => (n.usage_cpu_millicores != null ? `${formatKubeCpu(n.usage_cpu_millicores)}/${formatKubeCpu(n.allocatable_cpu_millicores)} · ${formatKubeMemory(n.usage_memory_bytes)}/${formatKubeMemory(n.allocatable_memory_bytes)}` : `${formatKubeCpu(n.capacity_cpu_millicores)} · ${formatKubeMemory(n.capacity_memory_bytes)}`), "w-[180px]", "font-mono text-micro tabular-nums text-ink-2"),
      field("Kubelet", "kubelet_version", "w-[130px]", MONO, true), dateCol(),
    ],
    leading: (n, ctx) => ctx.canManage ? <ActionIcon label={ctx.t(n.schedulable ? "infra.k8s.action.cordon" : "infra.k8s.action.uncordon")} icon={n.schedulable ? Lock : LockOpen} iconClass={n.schedulable ? undefined : "text-warn"} onClick={() => ctx.onToggleCordon(n.name, n.schedulable)} /> : null,
  }),
  namespaces: spec<K.KubeNamespaceItem>({
    key: (i) => i.name, actionsWidth: "w-[132px]", canDelete: (i, ctx) => ctx.canManage && !PROTECTED_NS.has(i.name),
    cols: [field("name", "name", undefined, "font-mono text-small font-medium text-ink"), pill("status", (i) => i.status, (i) => (i.status === "Active" ? "ok" : "warn"), "w-[110px]"), c("labels", (i) => <KeyTags items={Object.entries(i.labels ?? {}).map(([k, v]) => `${k}=${v}`)} max={3} />), dateCol()],
    leading: (i, ctx) => <ActionIcon label={ctx.t("infra.k8s.action.filterNamespace")} icon={Filter} onClick={() => ctx.onSelectNamespace(i.name)} />,
  }),
  events: spec<K.KubeEventItem>({
    key: (ev, idx) => `${ev.namespace}/${ev.name}-${idx}`, actionsWidth: false,
    inspectTarget: (ev) => { const k = mapEventKindToResource(ev.involved_kind); return k ? { kind: k, namespace: ev.involved_namespace || ev.namespace, name: ev.involved_name } : null; },
    cols: [
      pill("reason", (ev) => ev.reason || ev.type, (ev) => (ev.type === "Warning" ? "warn" : "neutral"), "w-[140px]"),
      c("object", (ev, ctx) => <Stack name={`${ev.involved_kind}/${ev.involved_name}`} cls="text-mini" sub={ctx.showNs ? subMono(ev.involved_namespace || ev.namespace) : null} />, "w-[220px]"),
      c("message", (ev) => ev.message, undefined, "max-w-[440px] text-mini text-ink-2"),
      c("count", (ev) => ev.count, "w-[64px]", "font-mono text-mini tabular-nums text-ink-3"),
      dateCol("lastSeen", "last_timestamp"),
    ],
  }),
};

const KubeResourceRow = memo(function KubeResourceRow({ kind, spec: s, item, busy, actions }: { kind: KubeResourceKind; spec: Spec; item: RowItem; busy: boolean; actions: Actions }) {
  const { t } = useI18n();
  const ctx: RowCtx = useMemo(() => ({ ...actions, kind, busy, t }), [actions, kind, busy, t]);
  const target = s.inspectTarget ? s.inspectTarget(item) : { kind, namespace: typeof item.namespace === "string" ? item.namespace : undefined, name: String(item.name ?? "") };
  const canDelete = s.canDelete ? s.canDelete(item, ctx) : actions.canManage;

  return (
    <TableRow className={cn(target && "cursor-pointer transition-colors hover:bg-surface-2/70")} onClick={() => target && actions.onInspect(target)}>
      {s.cols.map((col) => <TableCell key={col.label} className={col.cell} title={col.title?.(item)}>{col.render(item, ctx)}</TableCell>)}
      {s.actionsWidth !== false ? (
        <TableCell className="text-right" onClick={(e) => e.stopPropagation()}>
          <div className="inline-flex items-center justify-end gap-0.5">
            {s.leading?.(item, ctx)}
            <ActionIcon label="YAML" icon={FileCode2} onClick={() => target && actions.onInspect({ ...target, initialTab: "yaml" })} />
            {canDelete && target ? <ActionIcon label={t("infra.k8s.action.delete")} icon={Trash2} className="text-ink-3 hover:text-err" onClick={() => actions.onRequestDelete({ kind, namespace: target.namespace, name: target.name })} /> : null}
          </div>
        </TableCell>
      ) : null}
    </TableRow>
  );
});

/** Interactive Kubernetes resource browser for Workloads, Network, Config, Nodes, Namespaces, and Events. */
export function KubeResourceView(p: Props) {
  const { canManage, canReadLogs, canPodExec, onInspect, onOpenTerminal, onOpenScale, onRequestDelete, onToggleCordon, onSelectNamespace, onChanged } = p;
  const { t } = useI18n(), format = useFormat(), session = useSession(), { toast } = useToast();
  const kinds = SECTION_KINDS[p.section];
  const [kind, setKind] = useState<KubeResourceKind>(kinds[0]), [eventType, setEventType] = useState<"all" | "Warning" | "Normal">("all");
  const [search, setSearch] = useState(""), [busyKey, setBusyKey] = useState<string | null>(null);
  const [loaded, setLoaded] = useState<{ kind: KubeResourceKind; items: RowItem[] }>({ kind: kinds[0], items: [] });

  useEffect(() => { setKind(SECTION_KINDS[p.section][0]); setSearch(""); }, [p.section]);

  const { loading, failure, setFailure, reload } = useAbortLoad(async (signal) => {
    try {
      const res = await listKubeResources(session.config, session.config.workspaceId ?? "", p.cluster.id, kind, { namespace: p.namespace, signal });
      if (!signal.aborted) setLoaded({ kind, items: res.items ?? [] });
    } catch (err) { if (!signal.aborted) setLoaded({ kind, items: [] }); throw err; }
  }, [p.cluster.id, kind, p.namespace, p.refreshTick, session.config.baseUrl, session.config.token, session.config.workspaceId]);

  const items = loaded.kind === kind ? loaded.items : [], keyword = search.trim().toLowerCase();
  const filtered = useMemo(() => items.filter((item) => {
    if (kind === "events" && eventType !== "all" && String(item.type ?? "") !== eventType) return false;
    return !keyword || [...SEARCH_FIELDS.map((f) => item[f]), ...(Array.isArray(item.hosts) ? item.hosts : []), ...(Array.isArray(item.images) ? item.images : [])].filter(Boolean).join(" ").toLowerCase().includes(keyword);
  }), [items, kind, eventType, keyword]);

  const onWorkloadOp = useCallback(async (op: "deployments" | "statefulsets" | "daemonsets" | "cronjobs", ns: string, name: string) => {
    setBusyKey(`${op}:${ns}/${name}`);
    try {
      const ws = session.config.workspaceId ?? "";
      const msg = op === "cronjobs"
        ? t("infra.k8s.triggerDone", { job: (await triggerKubeCronJob(session.config, ws, p.cluster.id, { namespace: ns, name })).name })
        : (await restartKubeWorkload(session.config, ws, p.cluster.id, { kind: op, namespace: ns, name }), t("infra.k8s.restartDone"));
      toast({ message: msg }); void reload(); onChanged();
    } catch (err) { setFailure(toFailure(err)); }
    finally { setBusyKey(null); }
  }, [p.cluster.id, onChanged, reload, session.config, setFailure, t, toast]);

  const fmtAge = useCallback((iso: string) => format.relative(iso), [format]);
  const actions = useMemo<Actions>(() => ({
    showNs: p.namespace === "_all", canManage, canReadLogs, canPodExec, onInspect, onOpenTerminal, onOpenScale, onWorkloadOp, onRequestDelete, onToggleCordon, onSelectNamespace, fmtAge,
  }), [p.namespace, canManage, canReadLogs, canPodExec, onInspect, onOpenTerminal, onOpenScale, onWorkloadOp, onRequestDelete, onToggleCordon, onSelectNamespace, fmtAge]);

  const s = TABLE_SPECS[kind], actionsWidth = s.actionsWidth === undefined ? "w-[84px]" : s.actionsWidth;

  return (
    <div className="flex flex-col gap-3">
      <div className="flex flex-wrap items-center gap-2">
        {kinds.length > 1 ? <Segmented<KubeResourceKind> value={kind} onValueChange={setKind} size="sm" label={p.section} options={kinds.map((k) => ({ value: k, label: t(`infra.k8s.kind.${k}`) }))} /> : null}
        {kind === "events" ? <Segmented<"all" | "Warning" | "Normal"> value={eventType} onValueChange={setEventType} size="sm" label={t("infra.k8s.kind.events")} options={[{ value: "all", label: t("infra.k8s.events.all") }, { value: "Warning", label: t("infra.k8s.events.warning") }, { value: "Normal", label: t("infra.k8s.events.normal") }]} /> : null}
        <SearchInput value={search} onChange={setSearch} placeholder={t("infra.k8s.search")} className="min-w-[200px] flex-1 sm:max-w-[320px]" />
        <div className="ml-auto flex items-center gap-2">
          <span className="font-mono text-micro tabular-nums text-ink-4">{filtered.length}</span>
          <ActionIcon size="icon-sm" label={t("common.refresh")} icon={RefreshCw} disabled={loading} iconClass={loading ? "animate-spin" : undefined} onClick={() => void reload()} />
          {kind === "namespaces" && canManage ? <IconBtn variant="primary" icon={Plus} label={t("infra.k8s.action.createNamespace")} onClick={p.onCreateNamespace} /> : null}
          {kind === "nodes" && p.canJoinNode && isNodeJoinSupported(p.cluster.distribution) ? <IconBtn variant="primary" icon={Plus} label={t("infra.node.join")} onClick={p.onJoinNode} /> : null}
        </div>
      </div>
      {failure ? <InfraError failure={failure} onRetry={() => void reload()} /> : null}
      <Card className="overflow-hidden">
        {(loading || loaded.kind !== kind) && items.length === 0 ? <SpinnerBox size={22} /> : filtered.length === 0 ? (
          <div className="px-4 py-10 text-center text-small text-ink-4">{t("infra.k8s.empty", { kind: t(`infra.k8s.kind.${kind}`) })}</div>
        ) : (
          <div className="overflow-x-auto">
            <Table>
              <TableHeader><TableRow>
                {s.cols.map((col) => <TableHead key={col.label} className={col.head}>{col.lit ? col.label : t(col.label)}</TableHead>)}
                {actionsWidth ? <TableHead className={cn(actionsWidth, "text-right")} /> : null}
              </TableRow></TableHeader>
              <TableBody>
                {filtered.map((item, idx) => (
                  <KubeResourceRow key={s.key ? s.key(item, idx) : `${String(item.namespace ?? "")}/${String(item.name ?? "")}`}
                    kind={kind} spec={s} item={item} busy={Boolean(busyKey && s.busyKey?.(item) === busyKey)} actions={actions} />
                ))}
              </TableBody>
            </Table>
          </div>
        )}
      </Card>
      {p.section === "nodes" && p.platformNodes.length > 0 ? (
        <div className="pt-2"><NodeTable nodes={p.platformNodes} clusters={p.clusters} machines={p.machines} showCluster={false} observed={p.nodesCurrent} onChanged={onChanged} /></div>
      ) : null}
    </div>
  );
}
