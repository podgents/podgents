import { useCallback, useState } from "react";
import {
  Activity, AlertTriangle, Boxes, FileCode2, FolderKanban, Globe, KeyRound,
  Layers, LayoutDashboard, MoreHorizontal, Radio, RefreshCw, Server, ShieldCheck, ShieldOff, SlidersHorizontal, Trash2,
} from "lucide-react";

import { EmbeddedAlertingSection } from "@/components/alerting/EmbeddedAlertingSection";
import { EmbeddedMonitoringSection } from "@/components/monitoring/EmbeddedMonitoringSection";
import { MosaicSpinner } from "@/components/gent/MosaicSpinner";
import { TerminalSheet } from "@/components/terminal/TerminalSheet";
import { Button } from "@/components/ui/button";
import { Menu, MenuItem, MenuSeparator } from "@/components/ui/menu";
import { Modal } from "@/components/ui/modal";
import { Tabs, TabsList, TabsTrigger } from "@/components/ui/tabs";
import { Tag } from "@/components/ui/pill";
import { useToast } from "@/components/ui/toast";
import { useVisiblePolling } from "@/hooks/usePolling";
import { ApiFailure } from "@/lib/errors";
import { useI18n } from "@/lib/i18n";
import {
  isOperationRetryable, listNodes, listOperations, nodeCountsCurrent, nodeObservationAt,
  OPERATION_LABEL_KEY, reconcileCluster, reconnectCluster,
  type Cluster, type ClusterNode, type ClusterOperation,
} from "@/lib/infra";
import { cordonKubeNode, createKubeNamespace, deleteKubeResource, getKubeSummary, type KubeClusterSummary, type KubeResourceKind } from "@/lib/kube";
import type { Machine } from "@/lib/catalog";
import { useFormat } from "@/lib/useFormat";
import { useSession } from "@/lib/session";
import { cn } from "@/lib/cn";
import { DetachClusterDialog, DestroyClusterDialog, JoinNodeDialog, RotateCredentialDialog } from "./ClusterActions";
import { ConfirmActionModal, FieldFormModal, IconBtn, InfraDetailShell, InfraSelect, RenderField, scrollToAlerts, SectionListCard, useAbortLoad, useAsyncAction, useOperationRunner } from "./primitives";
import { clusterBadgeTone, InfraError, OperationProgress, OperationRow, StatePill } from "./shared";
import { ApplyYamlModal } from "./kube/ApplyYamlModal";
import { ClusterOverview } from "./kube/ClusterOverview";
import { KubeResourceView, type ResourceSection } from "./kube/KubeResourceViews";
import { ResourceInspectorSheet, type InspectorTarget } from "./kube/ResourceInspectorSheet";
import { ScaleWorkloadDialog, type ScaleTarget } from "./kube/ScaleWorkloadDialog";

type WorkbenchTab = "overview" | ResourceSection | "ops";
type LifecycleDialog = null | "detach" | "destroy" | "rotate" | "join" | "reconcile";

const TABS: [WorkbenchTab, typeof LayoutDashboard][] = [
  ["overview", LayoutDashboard], ["workloads", Boxes], ["network", Globe], ["config", SlidersHorizontal],
  ["nodes", Server], ["namespaces", FolderKanban], ["events", AlertTriangle], ["ops", Activity],
];

/** Visual Kubernetes cluster workbench covering telemetry, resources, YAML apply, pod shell, and lifecycle ops. */
export function ClusterDetailPage({ cluster, clusters, machines, environments, onBack, onChanged }: {
  cluster: Cluster; clusters: Cluster[]; machines: Machine[];
  environments: { id: string; name: string }[]; onBack: () => void; onChanged: () => void;
}) {
  const { t } = useI18n(), format = useFormat(), session = useSession(), { toast } = useToast();
  const ws = session.config.workspaceId ?? "";

  const [tab, setTab] = useState<WorkbenchTab>("overview");
  const [namespace, setNamespace] = useState("_all");
  const [autoRefresh, setAutoRefresh] = useState(false);
  const [refreshTick, setRefreshTick] = useState(0);
  const [nodes, setNodes] = useState<ClusterNode[]>([]);
  const [operations, setOperations] = useState<ClusterOperation[]>([]);
  const [summary, setSummary] = useState<KubeClusterSummary | null>(null);
  const [dialog, setDialog] = useState<LifecycleDialog>(null);
  const [activeOp, setActiveOp] = useState<ClusterOperation | null>(null);
  const [applyOpen, setApplyOpen] = useState(false);
  const [inspector, setInspector] = useState<InspectorTarget | null>(null);
  const [scaleTarget, setScaleTarget] = useState<ScaleTarget | null>(null);
  const [deleteTarget, setDeleteTarget] = useState<{ kind: KubeResourceKind; namespace?: string; name: string } | null>(null);
  const [nsCreateOpen, setNsCreateOpen] = useState(false);
  const [nsName, setNsName] = useState("");
  const [terminalTarget, setTerminalTarget] = useState<{ target: string; label: string } | null>(null);
  const [actionFailure, setActionFailure] = useState<ApiFailure | null>(null);

  const recheckAct = useAsyncAction(), reconcileAct = useAsyncAction(), deleteAct = useAsyncAction(), nsAct = useAsyncAction();
  const closed = cluster.state === "detached" || cluster.state === "destroyed";
  const envsOfCluster = environments.filter((e) => cluster.environment_ids?.includes(e.id));
  const nodesCurrent = nodeCountsCurrent(cluster), nodesObservedAt = nodeObservationAt(cluster);

  const canAdopt = session.can("infra.cluster.adopt"), canNodeManage = session.can("infra.node.manage"), canPodExec = session.can("infra.cluster.pod_exec");
  const canDetach = session.can("infra.cluster.detach"), canDestroy = session.can("infra.cluster.destroy"), canReconcile = session.can("infra.cluster.create");
  const canManageIngress = session.can("infra.ingress.manage"), canRotate = canAdopt || (cluster.origin === "created" && canReconcile);
  const canManage = canAdopt || canNodeManage || canDetach || canDestroy || canReconcile;

  const canOperateOn = (k: ClusterOperation["kind"]) =>
    k === "cluster.create" || k === "cluster.precheck" || k === "cluster.reconcile" ? canReconcile
      : k === "cluster.destroy" ? canDestroy : k === "cluster.detach" ? canDetach : k === "cluster.adopt" ? canAdopt : k === "ingress.apply" ? canManageIngress : canNodeManage;

  const { loading: loadingPlatform, failure, reload: reloadPlatform } = useAbortLoad(async (signal) => {
    const [nl, ol] = await Promise.all([listNodes(session.config, ws, cluster.id, signal), listOperations(session.config, ws, cluster.id, signal)]);
    if (!signal.aborted) { setNodes(nl); setOperations(ol); }
  }, [cluster.id, session.config.baseUrl, session.config.token, ws]);

  const { loading: loadingKube, reload: reloadKube } = useAbortLoad(async (signal) => {
    if (closed || !cluster.credential_configured) { setSummary(null); return; }
    try { const next = await getKubeSummary(session.config, ws, cluster.id, signal); if (!signal.aborted) setSummary(next); }
    catch { if (!signal.aborted) setSummary(null); }
  }, [closed, cluster.credential_configured, cluster.id, session.config.baseUrl, session.config.token, ws]);

  const refreshAll = useCallback(() => { void reloadPlatform(); void reloadKube(); setRefreshTick((n) => n + 1); }, [reloadPlatform, reloadKube]);
  const onSync = useCallback(() => { onChanged(); refreshAll(); }, [onChanged, refreshAll]);
  useVisiblePolling(refreshAll, autoRefresh && !closed, 15_000);

  const opRunner = useOperationRunner(activeOp, onSync);
  const openOperation = (op: ClusterOperation) => { setActiveOp(op); opRunner.replace(op); };

  const handleToggleCordon = useCallback(async (nodeName: string, unschedulable: boolean) => {
    setActionFailure(null);
    try { await cordonKubeNode(session.config, ws, cluster.id, { node_name: nodeName, unschedulable }); toast({ message: t(unschedulable ? "infra.k8s.cordonDone" : "infra.k8s.uncordonDone") }); refreshAll(); }
    catch (e) { setActionFailure(e instanceof ApiFailure ? e : null); }
  }, [cluster.id, refreshAll, session.config, t, toast, ws]);

  const openPodTerminal = useCallback((ns: string, pod: string, container?: string) => {
    const s = container ? `:${container}` : "";
    setTerminalTarget({ target: `pod/${cluster.id}/${ns}/${pod}${s}`, label: `${ns}/${pod}${s}` });
  }, [cluster.id]);

  const requestDelete = useCallback((target: { kind: KubeResourceKind; namespace?: string; name: string }) => { deleteAct.setFailure(null); setDeleteTarget(target); }, [deleteAct]);
  const namespaces = summary?.namespaces ?? [], displayedOp = opRunner.current;

  return (
    <>
      <InfraDetailShell
        backLabel={t("infra.cluster.back")} onBack={onBack} wash={!closed}
        media={<span className="grid size-[52px] place-items-center rounded-[15px] border border-line bg-surface-2 text-ink-2"><Server className="h-5 w-5" aria-hidden="true" /></span>}
        title={cluster.name} subtitle={cluster.api_server || t("infra.cluster.noApiServer")}
        scopeKind="cluster" scopeId={cluster.id} scopeName={cluster.name} showControls={!closed} canManageOwner={canNodeManage}
        onOpenAlerts={() => { setTab("ops"); window.setTimeout(scrollToAlerts, 60); }}
        topRight={!closed ? (
          <div className="flex items-center gap-1.5">
            <Button size="sm" variant={autoRefresh ? "secondary" : "ghost"} className="h-7 px-2.5 text-micro" onClick={() => setAutoRefresh((v) => !v)}>
              <Radio className={cn("ic h-3 w-3", autoRefresh && "animate-pulse text-ok")} aria-hidden="true" />{t("infra.k8s.autoRefresh")}
            </Button>
            <IconBtn icon={<RefreshCw className={cn("h-3.5 w-3.5", loadingKube && "animate-spin")} aria-hidden="true" />} label={t("common.refresh")} onClick={refreshAll} />
          </div>
        ) : null}
        badges={<>
          <StatePill tone={clusterBadgeTone(cluster)} live={cluster.state === "installing" || cluster.state === "destroying"}>{t(`infra.cluster.state.${cluster.state}`)}</StatePill>
          <Tag>{t(cluster.origin === "created" ? "infra.cluster.origin.created" : "infra.cluster.origin.adopted")}</Tag>
          {cluster.distribution ? <Tag className="font-mono">{cluster.distribution}</Tag> : null}
          {cluster.kubernetes_version ? <Tag className="font-mono">{cluster.kubernetes_version}</Tag> : null}
        </>}
        meta={<>
          <span>{t("infra.cluster.created", { time: format.relative(cluster.created_at) })}</span>
          <span>{nodesCurrent ? t("infra.cluster.nodesReady", { ready: cluster.ready_node_count ?? 0, total: cluster.node_count ?? 0 }) : nodesObservedAt ? t("infra.cluster.nodesObserved", { time: format.relative(nodesObservedAt) }) : t("infra.cluster.connectivity.unknown")}</span>
          <span>{t("infra.cluster.environmentCount", { count: envsOfCluster.length })}</span>
        </>}
        actions={!closed ? (
          <>
            {canNodeManage ? <Button size="sm" variant="primary" onClick={() => setApplyOpen(true)}><FileCode2 className="ic" aria-hidden="true" />{t("infra.k8s.applyYaml")}</Button> : null}
            {canManage && canAdopt ? (
              <Button size="sm" disabled={recheckAct.busyVisible} onClick={() => { setActionFailure(null); void recheckAct.run(async () => { await reconnectCluster(session.config, ws, cluster.id); toast({ message: t("infra.cluster.reconnectDone") }); onSync(); }, (e) => setActionFailure(e instanceof ApiFailure ? e : null)); }}>
                {recheckAct.busyVisible ? <MosaicSpinner size={12} /> : <RefreshCw className="ic" aria-hidden="true" />}{t("infra.cluster.reconnect")}
              </Button>
            ) : null}
            {canManage ? (
              <Menu align="end" trigger={() => <Button size="icon" variant="ghost" aria-label={t("common.more")}><MoreHorizontal className="ic" aria-hidden="true" /></Button>}>
                {({ close }) => <>
                  {canRotate ? <MenuItem icon={<KeyRound className="ic h-4 w-4" aria-hidden="true" />} onSelect={() => { close(); setDialog("rotate"); }}>{t("infra.cluster.rotate")}</MenuItem> : null}
                  {cluster.origin === "created" && canReconcile ? <MenuItem icon={<ShieldCheck className="ic h-4 w-4" aria-hidden="true" />} onSelect={() => { close(); setDialog("reconcile"); }}>{t("infra.cluster.reconcile")}</MenuItem> : null}
                  {canDetach ? <MenuItem icon={<ShieldOff className="ic h-4 w-4" aria-hidden="true" />} onSelect={() => { close(); setDialog("detach"); }}>{t("infra.cluster.detach")}</MenuItem> : null}
                  {cluster.origin === "created" && canDestroy ? <><MenuSeparator /><MenuItem icon={<Trash2 className="ic h-4 w-4" aria-hidden="true" />} onSelect={() => { close(); setDialog("destroy"); }}>{t("infra.cluster.destroy")}</MenuItem></> : null}
                </>}
              </Menu>
            ) : null}
          </>
        ) : null}
        headerExtra={!closed ? (
          <div className="flex flex-wrap items-center justify-between gap-2">
            <Tabs value={tab} onValueChange={(v) => setTab(v as WorkbenchTab)} className="min-w-0 max-w-full flex-1">
              <TabsList>
                {TABS.map(([tabId, Icon]) => (
                  <TabsTrigger key={tabId} value={tabId}>
                    <Icon className="h-3.5 w-3.5" aria-hidden="true" />{t(`infra.k8s.tab.${tabId}`)}
                    {tabId === "events" && (summary?.counts.warning_events ?? 0) > 0 ? <span className="ml-1 rounded-pill bg-warn px-1.5 font-mono text-[10px] font-semibold leading-4 text-white">{summary?.counts.warning_events}</span> : null}
                  </TabsTrigger>
                ))}
              </TabsList>
            </Tabs>
            {tab !== "ops" && tab !== "nodes" && tab !== "namespaces" ? (
              <InfraSelect value={namespace} onValueChange={setNamespace} ariaLabel={t("infra.k8s.namespace")} align="end" className="h-8 w-full rounded-lg border-line bg-surface text-mini sm:w-[184px]" prefix={<Layers className="h-3.5 w-3.5 flex-none text-ink-4" aria-hidden="true" />} options={[{ value: "_all", label: t("infra.k8s.allNamespaces") }, ...namespaces.map((ns) => ({ value: ns, label: <span className="font-mono">{ns}</span> }))]} />
            ) : null}
          </div>
        ) : null}
      >
        {actionFailure ? <InfraError failure={actionFailure} className="mt-4" /> : null}
        {failure ? <InfraError failure={failure} onRetry={() => void reloadPlatform()} className="mt-4" /> : null}
        {cluster.last_error ? (
          <div className="mt-4 flex items-start gap-2 rounded-xl border border-err-line bg-err-bg px-3.5 py-2.5 text-mini text-ink-2">
            <AlertTriangle className="ic mt-0.5 text-err" aria-hidden="true" />
            <div className="min-w-0">
              <div className="font-medium text-ink">{t("infra.cluster.lastError")}</div>
              <div className="mt-0.5 font-mono text-tiny text-err">{cluster.last_error.code} {cluster.last_error.stage ? `· ${cluster.last_error.stage}` : ""}</div>
              {cluster.last_error.message ? <div className="mt-0.5 text-tiny">{cluster.last_error.message}</div> : null}
            </div>
          </div>
        ) : null}

        <div className="mt-4 animate-rise motion-reduce:animate-none">
          {tab === "overview" || closed ? (
            <ClusterOverview cluster={cluster} clusters={clusters} machines={machines} nodes={nodes} nodesCurrent={nodesCurrent} operations={operations} environmentsOfCluster={envsOfCluster} summary={summary} loadingPlatform={loadingPlatform} loadingKube={loadingKube} closed={closed} canManage={canNodeManage} canJoinNode={canNodeManage} namespaceFilter={namespace} onJoinNode={() => setDialog("join")} onInspect={setInspector} onToggleCordon={(n, u) => void handleToggleCordon(n, u)} onOpenOperation={openOperation} onNavigateTab={setTab} onReloadPlatform={() => { onChanged(); void reloadPlatform(); }} />
          ) : tab === "ops" ? (
            <div className="flex flex-col gap-4">
              <SectionListCard title={t("infra.cluster.operations")} items={operations.slice(0, 15)} emptyText={t("infra.cluster.noOperations")} renderItem={(op) => <OperationRow key={op.id} op={op} showId py="py-3" onOpen={openOperation} />} />
              <EmbeddedMonitoringSection scopeKind="cluster" scopeId={cluster.id} scopeName={cluster.name} className="flex flex-col gap-4" />
              <EmbeddedAlertingSection scopeKind="cluster" scopeId={cluster.id} scopeName={cluster.name} />
            </div>
          ) : (
            <KubeResourceView cluster={cluster} clusters={clusters} machines={machines} platformNodes={nodes} nodesCurrent={nodesCurrent} section={tab} namespace={namespace} refreshTick={refreshTick} canManage={canNodeManage} canJoinNode={canNodeManage} canReadLogs={canNodeManage} canPodExec={canPodExec} onInspect={setInspector} onOpenTerminal={openPodTerminal} onOpenScale={setScaleTarget} onRequestDelete={requestDelete} onToggleCordon={(n, u) => void handleToggleCordon(n, u)} onCreateNamespace={() => { nsAct.setFailure(null); setNsCreateOpen(true); }} onSelectNamespace={(ns) => { setNamespace(ns); setTab("workloads"); }} onJoinNode={() => setDialog("join")} onChanged={onSync} />
          )}
        </div>
      </InfraDetailShell>

      <ResourceInspectorSheet clusterId={cluster.id} target={inspector} refreshTick={refreshTick} canManage={canNodeManage} canReadLogs={canNodeManage} canPodExec={canPodExec} onClose={() => setInspector(null)} onChanged={refreshAll} onOpenTerminal={openPodTerminal} onOpenScale={setScaleTarget} onRequestDelete={requestDelete} onToggleCordon={(n, u) => void handleToggleCordon(n, u)} />
      {terminalTarget ? <TerminalSheet open onOpenChange={(o) => !o && setTerminalTarget(null)} target={terminalTarget.target} label={terminalTarget.label} /> : null}
      <ApplyYamlModal clusterId={cluster.id} clusterName={cluster.name} namespaces={namespaces} defaultNamespace={namespace} open={applyOpen} onClose={() => setApplyOpen(false)} onApplied={refreshAll} />
      <ScaleWorkloadDialog clusterId={cluster.id} target={scaleTarget} onClose={() => setScaleTarget(null)} onScaled={refreshAll} />

      <ConfirmActionModal
        open={Boolean(deleteTarget)} onClose={() => { deleteAct.setFailure(null); setDeleteTarget(null); }} parent={cluster.name}
        title={deleteTarget ? t("infra.k8s.deleteTitle", { name: deleteTarget.name }) : ""}
        body={deleteTarget ? t("infra.k8s.deleteBody", { kind: t(`infra.k8s.kind.${deleteTarget.kind}`), name: deleteTarget.namespace ? `${deleteTarget.namespace}/${deleteTarget.name}` : deleteTarget.name }) : undefined}
        bodyTone="err" confirmLabel={t("infra.k8s.action.delete")} busy={deleteAct.busy} failure={deleteAct.failure}
        onConfirm={() => deleteTarget && !deleteAct.busy && void deleteAct.run(async () => { await deleteKubeResource(session.config, ws, cluster.id, deleteTarget); toast({ message: t("infra.k8s.deleteDone", { name: deleteTarget.name }) }); if (inspector?.kind === deleteTarget.kind && inspector.name === deleteTarget.name) setInspector(null); setDeleteTarget(null); refreshAll(); })}
      />
      <FieldFormModal
        open={nsCreateOpen} onClose={() => { nsAct.setFailure(null); setNsCreateOpen(false); }} parent={cluster.name} title={t("infra.k8s.nsCreateTitle")}
        submitLabel={t("common.confirm")} submitDisabled={!nsName.trim()} busy={nsAct.busy} failure={nsAct.failure}
        onSubmit={() => !nsAct.busy && nsName.trim() && void nsAct.run(async () => { const c = await createKubeNamespace(session.config, ws, cluster.id, { name: nsName.trim() }); toast({ message: t("infra.k8s.nsCreated", { name: c.name }) }); setNsName(""); setNsCreateOpen(false); refreshAll(); })}
      >
        <RenderField field={{ kind: "input", id: "new-k8s-namespace", label: t("infra.k8s.col.name"), value: nsName, onChange: setNsName, placeholder: t("infra.k8s.nsNamePlaceholder"), spellCheck: false }} />
      </FieldFormModal>
      <ConfirmActionModal
        open={dialog === "reconcile"} onClose={() => setDialog(null)} title={t("infra.cluster.reconcileTitle")} body={t("infra.cluster.reconcileBody")}
        confirmLabel={t(reconcileAct.busy ? "common.saving" : "infra.cluster.reconcile")} confirmVariant="primary" busy={reconcileAct.busy} failure={actionFailure}
        onConfirm={() => { setActionFailure(null); void reconcileAct.run(async () => { const op = await reconcileCluster(session.config, ws, cluster.id); setDialog(null); openOperation(op); toast({ message: t("infra.cluster.reconcileStarted") }); void reloadPlatform(); }, (e) => setActionFailure(e instanceof ApiFailure ? e : null)); }}
      />
      <Modal open={Boolean(displayedOp)} onClose={() => setActiveOp(null)} parent={t("infra.title")} title={displayedOp ? t(OPERATION_LABEL_KEY[displayedOp.kind] ?? displayedOp.kind) : t("infra.cluster.operations")} description={displayedOp?.id} size="wide" footer={<Button onClick={() => setActiveOp(null)}>{t("common.close")}</Button>}>
        {displayedOp ? <OperationProgress operation={displayedOp} onRetry={canOperateOn(displayedOp.kind) && isOperationRetryable(displayedOp.kind) ? () => void opRunner.exec("retry", (n) => { setActiveOp(n); onChanged(); void reloadPlatform(); }, setActionFailure) : undefined} onCancel={canOperateOn(displayedOp.kind) ? () => void opRunner.exec("cancel", (n) => { setActiveOp(n); toast({ message: t("infra.op.cancelled") }); onChanged(); void reloadPlatform(); }, setActionFailure) : undefined} cancelDisabled={opRunner.cancelling} /> : null}
      </Modal>
      <DetachClusterDialog cluster={cluster} open={dialog === "detach"} onClose={() => setDialog(null)} onDone={onSync} />
      <DestroyClusterDialog cluster={cluster} nodes={nodes} open={dialog === "destroy"} onClose={() => setDialog(null)} onDone={onSync} />
      <RotateCredentialDialog cluster={cluster} open={dialog === "rotate"} onClose={() => setDialog(null)} onDone={onSync} />
      <JoinNodeDialog cluster={cluster} machines={machines} existingNodeMachineIds={nodes.map((n) => n.machine_id ?? "").filter(Boolean)} open={dialog === "join"} onClose={() => setDialog(null)} onDone={onSync} />
    </>
  );
}
