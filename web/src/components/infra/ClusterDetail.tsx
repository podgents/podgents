import { useCallback, useEffect, useState } from "react";
import {
  Activity,
  AlertTriangle,
  ArrowRight,
  Boxes,
  FileCode2,
  FolderKanban,
  Globe,
  KeyRound,
  Layers,
  LayoutDashboard,
  MoreHorizontal,
  Radio,
  RefreshCw,
  Server,
  ShieldCheck,
  ShieldOff,
  SlidersHorizontal,
  Trash2,
} from "lucide-react";

import { EmbeddedAlertingSection } from "@/components/alerting/EmbeddedAlertingSection";
import { ObjectAlertControls } from "@/components/alerting/ObjectAlertControls";
import { ResponsibleAgentControl } from "@/components/ops/ResponsibleAgentControl";
import { EmbeddedMonitoringSection } from "@/components/monitoring/EmbeddedMonitoringSection";
import { MosaicSpinner } from "@/components/gent/MosaicSpinner";
import { BackLink, DetailHeader, SectionCard } from "@/components/shell/ModulePage";
import { PageScaffold } from "@/components/shell/AppShell";
import { TerminalSheet } from "@/components/terminal/TerminalSheet";
import { Button } from "@/components/ui/button";
import { FormField } from "@/components/ui/form-field";
import { Input } from "@/components/ui/input";
import { Menu, MenuItem, MenuSeparator } from "@/components/ui/menu";
import { Modal } from "@/components/ui/modal";
import { Select, SelectContent, SelectGroup, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select";
import { Tabs, TabsList, TabsTrigger } from "@/components/ui/tabs";
import { Tag } from "@/components/ui/pill";
import { useToast } from "@/components/ui/toast";
import { useOperationTracker } from "@/hooks/useInfra";
import { MIN_ACTION_MS, useMinimumVisible } from "@/hooks/useMinimumVisible";
import { useVisiblePolling } from "@/hooks/usePolling";
import { ApiFailure } from "@/lib/errors";
import { useI18n } from "@/lib/i18n";
import {
  cancelOperation,
  isOperationRetryable,
  listNodes,
  listOperations,
  nodeCountsCurrent,
  nodeObservationAt,
  OPERATION_LABEL_KEY,
  reconcileCluster,
  reconnectCluster,
  retryOperation,
  type Cluster,
  type ClusterNode,
  type ClusterOperation,
} from "@/lib/infra";
import {
  cordonKubeNode,
  createKubeNamespace,
  deleteKubeResource,
  getKubeSummary,
  type KubeClusterSummary,
  type KubeResourceKind,
} from "@/lib/kube";
import type { Machine } from "@/lib/catalog";
import { useFormat } from "@/lib/useFormat";
import { useSession } from "@/lib/session";
import { cn } from "@/lib/cn";
import {
  DetachClusterDialog,
  DestroyClusterDialog,
  JoinNodeDialog,
  RotateCredentialDialog,
} from "./ClusterActions";
import { clusterBadgeTone, InfraError, OperationProgress, operationTone, StatePill } from "./shared";
import { ApplyYamlModal } from "./kube/ApplyYamlModal";
import { ClusterOverview } from "./kube/ClusterOverview";
import { KubeResourceView, type ResourceSection } from "./kube/KubeResourceViews";
import { ResourceInspectorSheet, type InspectorTarget } from "./kube/ResourceInspectorSheet";
import { ScaleWorkloadDialog, type ScaleTarget } from "./kube/ScaleWorkloadDialog";

type WorkbenchTab = "overview" | ResourceSection | "ops";

/**
 * Visual Kubernetes cluster workbench: live cluster telemetry, node-pod topology,
 * workloads, network, config & storage, namespaces, events, YAML apply/edit, pod logs,
 * interactive pod shell, and platform lifecycle management.
 */
export function ClusterDetailPage({
  cluster,
  clusters,
  machines,
  environments,
  onBack,
  onChanged,
}: {
  cluster: Cluster;
  clusters: Cluster[];
  machines: Machine[];
  environments: { id: string; name: string }[];
  onBack: () => void;
  onChanged: () => void;
}) {
  const { t } = useI18n();
  const format = useFormat();
  const session = useSession();
  const { toast } = useToast();

  const [tab, setTab] = useState<WorkbenchTab>("overview");
  const [namespace, setNamespace] = useState<string>("_all");
  const [autoRefresh, setAutoRefresh] = useState(false);
  const [refreshTick, setRefreshTick] = useState(0);

  // Platform state
  const [nodes, setNodes] = useState<ClusterNode[]>([]);
  const [operations, setOperations] = useState<ClusterOperation[]>([]);
  const [loadingPlatform, setLoadingPlatform] = useState(true);
  const [failure, setFailure] = useState<ApiFailure | null>(null);

  // Live K8s summary state
  const [summary, setSummary] = useState<KubeClusterSummary | null>(null);
  const [loadingKube, setLoadingKube] = useState(false);

  // Cluster lifecycle dialogs
  const [checking, setChecking] = useState(false);
  const checkingVisible = useMinimumVisible(checking, MIN_ACTION_MS);
  const [actionFailure, setActionFailure] = useState<ApiFailure | null>(null);
  const [detaching, setDetaching] = useState(false);
  const [destroying, setDestroying] = useState(false);
  const [rotating, setRotating] = useState(false);
  const [joining, setJoining] = useState(false);
  const [reconcileOpen, setReconcileOpen] = useState(false);
  const [reconciling, setReconciling] = useState(false);
  const [activeOperation, setActiveOperation] = useState<ClusterOperation | null>(null);
  const [cancellingOp, setCancellingOp] = useState(false);

  // K8s workbench overlays
  const [applyOpen, setApplyOpen] = useState(false);
  const [inspector, setInspector] = useState<InspectorTarget | null>(null);
  const [scaleTarget, setScaleTarget] = useState<ScaleTarget | null>(null);
  const [deleteTarget, setDeleteTarget] = useState<{ kind: KubeResourceKind; namespace?: string; name: string } | null>(null);
  const [deleting, setDeleting] = useState(false);
  const [deleteFailure, setDeleteFailure] = useState<ApiFailure | null>(null);
  const [nsCreateOpen, setNsCreateOpen] = useState(false);
  const [nsName, setNsName] = useState("");
  const [nsCreating, setNsCreating] = useState(false);
  const [nsFailure, setNsFailure] = useState<ApiFailure | null>(null);
  const [terminalTarget, setTerminalTarget] = useState<{ target: string; label: string } | null>(null);

  const closed = cluster.state === "detached" || cluster.state === "destroyed";
  const environmentsOfCluster = environments.filter((env) => cluster.environment_ids?.includes(env.id));
  const nodesCurrent = nodeCountsCurrent(cluster);
  const nodesObservedAt = nodeObservationAt(cluster);

  const canAdopt = session.can("infra.cluster.adopt");
  const canNodeManage = session.can("infra.node.manage");
  const canPodExec = session.can("infra.cluster.pod_exec");
  const canDetach = session.can("infra.cluster.detach");
  const canDestroy = session.can("infra.cluster.destroy");
  const canReconcile = session.can("infra.cluster.create");
  const canManageIngress = session.can("infra.ingress.manage");
  const canRotateCredential = canAdopt || (cluster.origin === "created" && canReconcile);
  const canManage = canAdopt || canNodeManage || canDetach || canDestroy || canReconcile;
  const canOperateOn = (kind: ClusterOperation["kind"]) => {
    switch (kind) {
      case "cluster.create":
      case "cluster.precheck":
      case "cluster.reconcile":
        return canReconcile;
      case "cluster.destroy":
        return canDestroy;
      case "cluster.detach":
        return canDetach;
      case "cluster.adopt":
        return canAdopt;
      case "ingress.apply":
        return canManageIngress;
      case "node.join":
      case "node.drain":
      case "node.remove":
      default:
        return canNodeManage;
    }
  };

  const reloadPlatform = useCallback(
    async (signal?: AbortSignal) => {
      setLoadingPlatform(true);
      setFailure(null);
      try {
        const [nodeList, operationList] = await Promise.all([
          listNodes(session.config, session.config.workspaceId ?? "", cluster.id, signal),
          listOperations(session.config, session.config.workspaceId ?? "", cluster.id, signal),
        ]);
        if (signal?.aborted) return;
        setNodes(nodeList);
        setOperations(operationList);
      } catch (error) {
        if (signal?.aborted) return;
        setFailure(error instanceof ApiFailure ? error : null);
      } finally {
        if (!signal?.aborted) setLoadingPlatform(false);
      }
    },
    [cluster.id, session.config],
  );

  const reloadKube = useCallback(
    async (signal?: AbortSignal) => {
      if (closed || !cluster.credential_configured) {
        setSummary(null);
        return;
      }
      setLoadingKube(true);
      try {
        const next = await getKubeSummary(session.config, session.config.workspaceId ?? "", cluster.id, signal);
        if (signal?.aborted) return;
        setSummary(next);
      } catch {
        // Unreachable or unverified cluster falls back gracefully to platform state.
        if (!signal?.aborted) setSummary(null);
      } finally {
        if (!signal?.aborted) setLoadingKube(false);
      }
    },
    [closed, cluster.credential_configured, cluster.id, session.config],
  );

  const refreshAll = useCallback(() => {
    void reloadPlatform();
    void reloadKube();
    setRefreshTick((n) => n + 1);
  }, [reloadPlatform, reloadKube]);

  useEffect(() => {
    const controller = new AbortController();
    void reloadPlatform(controller.signal);
    void reloadKube(controller.signal);
    return () => controller.abort();
  }, [reloadPlatform, reloadKube]);

  useVisiblePolling(refreshAll, autoRefresh && !closed, 15_000);

  const operationTracker = useOperationTracker(session.config, activeOperation, () => {
    onChanged();
    refreshAll();
  });

  const recheck = async () => {
    setChecking(true);
    setActionFailure(null);
    try {
      await reconnectCluster(session.config, session.config.workspaceId ?? "", cluster.id);
      toast({ message: t("infra.cluster.reconnectDone") });
      onChanged();
      refreshAll();
    } catch (error) {
      setActionFailure(error instanceof ApiFailure ? error : null);
    } finally {
      setChecking(false);
    }
  };

  const reconcile = async () => {
    setReconciling(true);
    setActionFailure(null);
    try {
      const operation = await reconcileCluster(session.config, session.config.workspaceId ?? "", cluster.id);
      setReconcileOpen(false);
      setActiveOperation(operation);
      operationTracker.replace(operation);
      toast({ message: t("infra.cluster.reconcileStarted") });
      void reloadPlatform();
    } catch (error) {
      setActionFailure(error instanceof ApiFailure ? error : null);
    } finally {
      setReconciling(false);
    }
  };

  const retry = async (operation: ClusterOperation) => {
    try {
      const next = await retryOperation(session.config, session.config.workspaceId ?? "", operation.id);
      setActiveOperation(next);
      operationTracker.replace(next);
      onChanged();
      void reloadPlatform();
    } catch (error) {
      setActionFailure(error instanceof ApiFailure ? error : null);
    }
  };

  const cancelOp = async (operation: ClusterOperation) => {
    if (cancellingOp) return;
    setCancellingOp(true);
    try {
      const next = await cancelOperation(session.config, session.config.workspaceId ?? "", operation.id);
      setActiveOperation(next);
      operationTracker.replace(next);
      toast({ message: t("infra.op.cancelled") });
      onChanged();
      void reloadPlatform();
    } catch (error) {
      setActionFailure(error instanceof ApiFailure ? error : null);
    } finally {
      setCancellingOp(false);
    }
  };

  const openOperation = (operation: ClusterOperation) => {
    setActiveOperation(operation);
    operationTracker.replace(operation);
  };

  const handleToggleCordon = async (nodeName: string, unschedulable: boolean) => {
    setActionFailure(null);
    try {
      await cordonKubeNode(session.config, session.config.workspaceId ?? "", cluster.id, {
        node_name: nodeName,
        unschedulable,
      });
      toast({ message: unschedulable ? t("infra.k8s.cordonDone") : t("infra.k8s.uncordonDone") });
      refreshAll();
    } catch (error) {
      setActionFailure(error instanceof ApiFailure ? error : null);
    }
  };

  const confirmDelete = async () => {
    if (!deleteTarget || deleting) return;
    setDeleting(true);
    setDeleteFailure(null);
    try {
      await deleteKubeResource(session.config, session.config.workspaceId ?? "", cluster.id, deleteTarget);
      toast({ message: t("infra.k8s.deleteDone", { name: deleteTarget.name }) });
      if (inspector && inspector.kind === deleteTarget.kind && inspector.name === deleteTarget.name) {
        setInspector(null);
      }
      setDeleteTarget(null);
      refreshAll();
    } catch (error) {
      setDeleteFailure(error instanceof ApiFailure ? error : null);
    } finally {
      setDeleting(false);
    }
  };

  const submitCreateNamespace = async () => {
    if (nsCreating || !nsName.trim()) return;
    setNsCreating(true);
    setNsFailure(null);
    try {
      const created = await createKubeNamespace(session.config, session.config.workspaceId ?? "", cluster.id, {
        name: nsName.trim(),
      });
      toast({ message: t("infra.k8s.nsCreated", { name: created.name }) });
      setNsName("");
      setNsCreateOpen(false);
      refreshAll();
    } catch (error) {
      setNsFailure(error instanceof ApiFailure ? error : null);
    } finally {
      setNsCreating(false);
    }
  };

  const openPodTerminal = (ns: string, pod: string, container?: string) => {
    const suffix = container ? `:${container}` : "";
    setTerminalTarget({
      target: `pod/${cluster.id}/${ns}/${pod}${suffix}`,
      label: `${ns}/${pod}${suffix}`,
    });
  };

  const jumpToAlerts = () => {
    setTab("ops");
    window.setTimeout(() => {
      document.getElementById("object-alerting-section")?.scrollIntoView({ behavior: "smooth", block: "start" });
    }, 60);
  };

  const namespaces = summary?.namespaces ?? [];
  const showNamespaceSelector = !closed && tab !== "ops" && tab !== "nodes" && tab !== "namespaces";

  return (
    <>
      <PageScaffold
        wide
        header={
          <div className="flex flex-col gap-3">
            <div className="flex items-center justify-between gap-2">
              <BackLink label={t("infra.cluster.back")} onClick={onBack} />
              {!closed ? (
                <div className="flex items-center gap-1.5">
                  <Button
                    size="sm"
                    variant={autoRefresh ? "secondary" : "ghost"}
                    className="h-7 px-2.5 text-micro"
                    onClick={() => setAutoRefresh((v) => !v)}
                  >
                    <Radio className={cn("ic h-3 w-3", autoRefresh && "animate-pulse text-ok")} aria-hidden="true" />
                    {t("infra.k8s.autoRefresh")}
                  </Button>
                  <Button
                    size="icon-xs"
                    variant="ghost"
                    onClick={refreshAll}
                    aria-label={t("common.refresh")}
                    title={t("common.refresh")}
                  >
                    <RefreshCw className={cn("h-3.5 w-3.5", loadingKube && "animate-spin")} aria-hidden="true" />
                  </Button>
                </div>
              ) : null}
            </div>

            <DetailHeader
              wash={!closed}
              media={
                <span className="grid size-[52px] place-items-center rounded-[15px] border border-line bg-surface-2 text-ink-2">
                  <Server className="h-5 w-5" aria-hidden="true" />
                </span>
              }
              title={cluster.name}
              badges={
                <>
                  <StatePill
                    tone={clusterBadgeTone(cluster)}
                    live={cluster.state === "installing" || cluster.state === "destroying"}
                  >
                    {t(`infra.cluster.state.${cluster.state}`)}
                  </StatePill>
                  <Tag>{cluster.origin === "created" ? t("infra.cluster.origin.created") : t("infra.cluster.origin.adopted")}</Tag>
                  {cluster.distribution ? <Tag className="font-mono">{cluster.distribution}</Tag> : null}
                  {cluster.kubernetes_version ? <Tag className="font-mono">{cluster.kubernetes_version}</Tag> : null}
                </>
              }
              subtitle={cluster.api_server || t("infra.cluster.noApiServer")}
              meta={
                <>
                  <span>{t("infra.cluster.created", { time: format.relative(cluster.created_at) })}</span>
                  <span>
                    {nodesCurrent
                      ? t("infra.cluster.nodesReady", { ready: cluster.ready_node_count ?? 0, total: cluster.node_count ?? 0 })
                      : nodesObservedAt
                        ? t("infra.cluster.nodesObserved", { time: format.relative(nodesObservedAt) })
                        : t("infra.cluster.connectivity.unknown")}
                  </span>
                  <span>{t("infra.cluster.environmentCount", { count: environmentsOfCluster.length })}</span>
                </>
              }
              actions={
                !closed ? (
                  <>
                    {canNodeManage ? (
                      <Button size="sm" variant="primary" onClick={() => setApplyOpen(true)}>
                        <FileCode2 className="ic" aria-hidden="true" />
                        {t("infra.k8s.applyYaml")}
                      </Button>
                    ) : null}
                    <ResponsibleAgentControl
                      objectKind="cluster"
                      objectId={cluster.id}
                      objectName={cluster.name}
                      canManage={canNodeManage}
                    />
                    <ObjectAlertControls scopeKind="cluster" scopeId={cluster.id} onOpenAlerts={jumpToAlerts} />
                    {canManage ? (
                      <>
                        {canAdopt ? (
                          <Button size="sm" onClick={() => void recheck()} disabled={checkingVisible}>
                            {checkingVisible ? <MosaicSpinner size={12} /> : <RefreshCw className="ic" aria-hidden="true" />}
                            {t("infra.cluster.reconnect")}
                          </Button>
                        ) : null}
                        <Menu
                          align="end"
                          trigger={() => (
                            <Button size="icon" variant="ghost" aria-label={t("common.more")}>
                              <MoreHorizontal className="ic" aria-hidden="true" />
                            </Button>
                          )}
                        >
                          {({ close }) => (
                            <>
                              {canRotateCredential ? (
                                <MenuItem
                                  icon={<KeyRound className="ic h-4 w-4" aria-hidden="true" />}
                                  onSelect={() => {
                                    close();
                                    setRotating(true);
                                  }}
                                >
                                  {t("infra.cluster.rotate")}
                                </MenuItem>
                              ) : null}
                              {cluster.origin === "created" && canReconcile ? (
                                <MenuItem
                                  icon={<ShieldCheck className="ic h-4 w-4" aria-hidden="true" />}
                                  onSelect={() => {
                                    close();
                                    setReconcileOpen(true);
                                  }}
                                >
                                  {t("infra.cluster.reconcile")}
                                </MenuItem>
                              ) : null}
                              {canDetach ? (
                                <MenuItem
                                  icon={<ShieldOff className="ic h-4 w-4" aria-hidden="true" />}
                                  onSelect={() => {
                                    close();
                                    setDetaching(true);
                                  }}
                                >
                                  {t("infra.cluster.detach")}
                                </MenuItem>
                              ) : null}
                              {cluster.origin === "created" && canDestroy ? (
                                <>
                                  <MenuSeparator />
                                  <MenuItem
                                    icon={<Trash2 className="ic h-4 w-4" aria-hidden="true" />}
                                    onSelect={() => {
                                      close();
                                      setDestroying(true);
                                    }}
                                  >
                                    {t("infra.cluster.destroy")}
                                  </MenuItem>
                                </>
                              ) : null}
                            </>
                          )}
                        </Menu>
                      </>
                    ) : null}
                  </>
                ) : null
              }
            />

            {/* Workbench navigation bar + global namespace scope */}
            {!closed ? (
              <div className="flex flex-wrap items-center justify-between gap-2">
                <Tabs value={tab} onValueChange={(next) => setTab(next as WorkbenchTab)} className="min-w-0 max-w-full flex-1">
                  <TabsList>
                    <TabsTrigger value="overview">
                      <LayoutDashboard className="h-3.5 w-3.5" aria-hidden="true" />
                      {t("infra.k8s.tab.overview")}
                    </TabsTrigger>
                    <TabsTrigger value="workloads">
                      <Boxes className="h-3.5 w-3.5" aria-hidden="true" />
                      {t("infra.k8s.tab.workloads")}
                    </TabsTrigger>
                    <TabsTrigger value="network">
                      <Globe className="h-3.5 w-3.5" aria-hidden="true" />
                      {t("infra.k8s.tab.network")}
                    </TabsTrigger>
                    <TabsTrigger value="config">
                      <SlidersHorizontal className="h-3.5 w-3.5" aria-hidden="true" />
                      {t("infra.k8s.tab.config")}
                    </TabsTrigger>
                    <TabsTrigger value="nodes">
                      <Server className="h-3.5 w-3.5" aria-hidden="true" />
                      {t("infra.k8s.tab.nodes")}
                    </TabsTrigger>
                    <TabsTrigger value="namespaces">
                      <FolderKanban className="h-3.5 w-3.5" aria-hidden="true" />
                      {t("infra.k8s.tab.namespaces")}
                    </TabsTrigger>
                    <TabsTrigger value="events">
                      <AlertTriangle className="h-3.5 w-3.5" aria-hidden="true" />
                      {t("infra.k8s.tab.events")}
                      {(summary?.counts.warning_events ?? 0) > 0 ? (
                        <span className="ml-1 rounded-pill bg-warn px-1.5 font-mono text-[10px] font-semibold leading-4 text-white">
                          {summary?.counts.warning_events}
                        </span>
                      ) : null}
                    </TabsTrigger>
                    <TabsTrigger value="ops">
                      <Activity className="h-3.5 w-3.5" aria-hidden="true" />
                      {t("infra.k8s.tab.ops")}
                    </TabsTrigger>
                  </TabsList>
                </Tabs>

                {showNamespaceSelector ? (
                  <Select value={namespace} onValueChange={setNamespace}>
                    <SelectTrigger
                      aria-label={t("infra.k8s.namespace")}
                      className="h-8 w-full rounded-lg border-line bg-surface text-mini sm:w-[184px]"
                    >
                      <div className="flex items-center gap-1.5 truncate">
                        <Layers className="h-3.5 w-3.5 flex-none text-ink-4" aria-hidden="true" />
                        <SelectValue />
                      </div>
                    </SelectTrigger>
                    <SelectContent align="end">
                      <SelectGroup>
                        <SelectItem value="_all">{t("infra.k8s.allNamespaces")}</SelectItem>
                        {namespaces.map((ns) => (
                          <SelectItem key={ns} value={ns}>
                            <span className="font-mono">{ns}</span>
                          </SelectItem>
                        ))}
                      </SelectGroup>
                    </SelectContent>
                  </Select>
                ) : null}
              </div>
            ) : null}
          </div>
        }
      >
        {actionFailure ? <InfraError failure={actionFailure} className="mt-4" /> : null}
        {failure ? <InfraError failure={failure} onRetry={() => void reloadPlatform()} className="mt-4" /> : null}

        {cluster.last_error ? (
          <div className="mt-4 flex items-start gap-2 rounded-xl border border-err-line bg-err-bg px-3.5 py-2.5 text-mini text-ink-2">
            <AlertTriangle className="ic mt-0.5 text-err" aria-hidden="true" />
            <div className="min-w-0">
              <div className="font-medium text-ink">{t("infra.cluster.lastError")}</div>
              <div className="mt-0.5 font-mono text-tiny text-err">
                {cluster.last_error.code} {cluster.last_error.stage ? `· ${cluster.last_error.stage}` : ""}
              </div>
              {cluster.last_error.message ? (
                <div className="mt-0.5 text-tiny">{cluster.last_error.message}</div>
              ) : null}
            </div>
          </div>
        ) : null}

        <div className="mt-4 animate-rise motion-reduce:animate-none">
          {tab === "overview" || closed ? (
            <ClusterOverview
              cluster={cluster}
              clusters={clusters}
              machines={machines}
              nodes={nodes}
              nodesCurrent={nodesCurrent}
              operations={operations}
              environmentsOfCluster={environmentsOfCluster}
              summary={summary}
              loadingPlatform={loadingPlatform}
              loadingKube={loadingKube}
              closed={closed}
              canManage={canNodeManage}
              canJoinNode={canNodeManage}
              namespaceFilter={namespace}
              onJoinNode={() => setJoining(true)}
              onInspect={setInspector}
              onToggleCordon={(name, unschedulable) => void handleToggleCordon(name, unschedulable)}
              onOpenOperation={openOperation}
              onNavigateTab={(next) => setTab(next)}
              onReloadPlatform={() => {
                onChanged();
                void reloadPlatform();
              }}
            />
          ) : tab === "ops" ? (
            <div className="flex flex-col gap-4">
              <SectionCard title={t("infra.cluster.operations")} count={operations.length} bodyClassName="p-0">
                {operations.length === 0 ? (
                  <p className="m-0 px-[18px] py-6 text-small text-ink-4">{t("infra.cluster.noOperations")}</p>
                ) : (
                  <div className="divide-y divide-line-soft">
                    {operations.slice(0, 15).map((operation) => (
                      <button
                        key={operation.id}
                        type="button"
                        onClick={() => openOperation(operation)}
                        className="flex w-full items-center gap-2 px-[18px] py-3 text-left text-mini transition-colors hover:bg-surface-2 focus-visible:outline-none focus-visible:shadow-ring-inset"
                      >
                        <StatePill tone={operationTone(operation.state)} live={operation.state === "running"}>
                          {t(`infra.op.state.${operation.state}`)}
                        </StatePill>
                        <span className="font-mono text-tiny text-ink-3">{operation.id.slice(0, 8)}</span>
                        <span className="truncate text-ink-2">
                          {t(OPERATION_LABEL_KEY[operation.kind] ?? operation.kind)}
                        </span>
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
              <EmbeddedMonitoringSection
                scopeKind="cluster"
                scopeId={cluster.id}
                scopeName={cluster.name}
                className="flex flex-col gap-4"
              />
              <EmbeddedAlertingSection scopeKind="cluster" scopeId={cluster.id} scopeName={cluster.name} />
            </div>
          ) : (
            <KubeResourceView
              cluster={cluster}
              clusters={clusters}
              machines={machines}
              platformNodes={nodes}
              nodesCurrent={nodesCurrent}
              section={tab}
              namespace={namespace}
              refreshTick={refreshTick}
              canManage={canNodeManage}
              canJoinNode={canNodeManage}
              canReadLogs={canNodeManage}
              canPodExec={canPodExec}
              onInspect={setInspector}
              onOpenTerminal={openPodTerminal}
              onOpenScale={setScaleTarget}
              onRequestDelete={(target) => {
                setDeleteFailure(null);
                setDeleteTarget(target);
              }}
              onToggleCordon={(name, unschedulable) => void handleToggleCordon(name, unschedulable)}
              onCreateNamespace={() => {
                setNsFailure(null);
                setNsCreateOpen(true);
              }}
              onSelectNamespace={(ns) => {
                setNamespace(ns);
                setTab("workloads");
              }}
              onJoinNode={() => setJoining(true)}
              onChanged={() => {
                onChanged();
                refreshAll();
              }}
            />
          )}
        </div>
      </PageScaffold>

      {/* K8s Inspector Drawer */}
      <ResourceInspectorSheet
        clusterId={cluster.id}
        target={inspector}
        refreshTick={refreshTick}
        canManage={canNodeManage}
        canReadLogs={canNodeManage}
        canPodExec={canPodExec}
        onClose={() => setInspector(null)}
        onChanged={refreshAll}
        onOpenTerminal={openPodTerminal}
        onOpenScale={setScaleTarget}
        onRequestDelete={(target) => {
          setDeleteFailure(null);
          setDeleteTarget(target);
        }}
        onToggleCordon={(name, unschedulable) => void handleToggleCordon(name, unschedulable)}
      />

      {/* Pod Exec Terminal */}
      {terminalTarget ? (
        <TerminalSheet
          open={Boolean(terminalTarget)}
          onOpenChange={(open) => {
            if (!open) setTerminalTarget(null);
          }}
          target={terminalTarget.target}
          label={terminalTarget.label}
        />
      ) : null}

      {/* Apply YAML Modal */}
      <ApplyYamlModal
        clusterId={cluster.id}
        clusterName={cluster.name}
        namespaces={namespaces}
        defaultNamespace={namespace}
        open={applyOpen}
        onClose={() => setApplyOpen(false)}
        onApplied={refreshAll}
      />

      {/* Scale Workload Modal */}
      <ScaleWorkloadDialog
        clusterId={cluster.id}
        target={scaleTarget}
        onClose={() => setScaleTarget(null)}
        onScaled={refreshAll}
      />

      {/* Delete Resource Confirmation */}
      <Modal
        open={Boolean(deleteTarget)}
        onClose={() => {
          setDeleteFailure(null);
          setDeleteTarget(null);
        }}
        parent={cluster.name}
        title={deleteTarget ? t("infra.k8s.deleteTitle", { name: deleteTarget.name }) : ""}
        footer={
          <>
            <Button
              onClick={() => {
                setDeleteFailure(null);
                setDeleteTarget(null);
              }}
              disabled={deleting}
            >
              {t("common.cancel")}
            </Button>
            <Button variant="danger" onClick={() => void confirmDelete()} disabled={deleting}>
              {deleting ? <MosaicSpinner size={14} /> : null}
              {t("infra.k8s.action.delete")}
            </Button>
          </>
        }
      >
        {deleteTarget ? (
          <div className="rounded-xl border border-err-line bg-err-bg px-3.5 py-3 text-mini text-ink-2">
            {t("infra.k8s.deleteBody", {
              kind: t(`infra.k8s.kind.${deleteTarget.kind}`),
              name: deleteTarget.namespace ? `${deleteTarget.namespace}/${deleteTarget.name}` : deleteTarget.name,
            })}
          </div>
        ) : null}
        {deleteFailure ? <InfraError failure={deleteFailure} /> : null}
      </Modal>

      {/* Create Namespace Modal */}
      <Modal
        open={nsCreateOpen}
        onClose={() => {
          setNsFailure(null);
          setNsCreateOpen(false);
        }}
        parent={cluster.name}
        title={t("infra.k8s.nsCreateTitle")}
        footer={
          <>
            <Button
              onClick={() => {
                setNsFailure(null);
                setNsCreateOpen(false);
              }}
              disabled={nsCreating}
            >
              {t("common.cancel")}
            </Button>
            <Button variant="primary" onClick={() => void submitCreateNamespace()} disabled={nsCreating || !nsName.trim()}>
              {nsCreating ? <MosaicSpinner size={14} /> : null}
              {t("common.confirm")}
            </Button>
          </>
        }
      >
        <FormField label={t("infra.k8s.col.name")} htmlFor="new-k8s-namespace">
          <Input
            id="new-k8s-namespace"
            value={nsName}
            onChange={(event) => setNsName(event.target.value)}
            placeholder={t("infra.k8s.nsNamePlaceholder")}
            autoComplete="off"
            spellCheck={false}
          />
        </FormField>
        {nsFailure ? <InfraError failure={nsFailure} /> : null}
      </Modal>

      {/* Existing Cluster Lifecycle Modals */}
      <Modal
        open={reconcileOpen}
        onClose={() => setReconcileOpen(false)}
        parent={t("infra.title")}
        title={t("infra.cluster.reconcileTitle")}
        footer={
          <>
            <Button onClick={() => setReconcileOpen(false)} disabled={reconciling}>
              {t("common.cancel")}
            </Button>
            <Button variant="primary" onClick={() => void reconcile()} disabled={reconciling}>
              {reconciling ? t("common.saving") : t("infra.cluster.reconcile")}
            </Button>
          </>
        }
      >
        <div className="flex flex-col gap-3">
          <p className="m-0 text-small text-ink-2">{t("infra.cluster.reconcileBody")}</p>
          {actionFailure ? <InfraError failure={actionFailure} /> : null}
        </div>
      </Modal>

      <Modal
        open={Boolean(activeOperation)}
        onClose={() => setActiveOperation(null)}
        parent={t("infra.title")}
        title={activeOperation ? t(OPERATION_LABEL_KEY[activeOperation.kind] ?? activeOperation.kind) : t("infra.cluster.operations")}
        description={activeOperation?.id}
        size="wide"
        footer={<Button onClick={() => setActiveOperation(null)}>{t("common.close")}</Button>}
      >
        {activeOperation ? (() => {
          const displayedOp = operationTracker.operation ?? activeOperation;
          const allowed = canOperateOn(displayedOp.kind);
          return (
            <OperationProgress
              operation={displayedOp}
              onRetry={allowed && isOperationRetryable(displayedOp.kind) ? () => void retry(displayedOp) : undefined}
              onCancel={allowed ? () => void cancelOp(displayedOp) : undefined}
              cancelDisabled={cancellingOp}
            />
          );
        })() : null}
      </Modal>

      <DetachClusterDialog
        cluster={cluster}
        open={detaching}
        onClose={() => setDetaching(false)}
        onDone={() => {
          onChanged();
          refreshAll();
        }}
      />
      <DestroyClusterDialog
        cluster={cluster}
        nodes={nodes}
        open={destroying}
        onClose={() => setDestroying(false)}
        onDone={() => {
          onChanged();
          refreshAll();
        }}
      />
      <RotateCredentialDialog
        cluster={cluster}
        open={rotating}
        onClose={() => setRotating(false)}
        onDone={() => {
          onChanged();
          refreshAll();
        }}
      />
      <JoinNodeDialog
        cluster={cluster}
        machines={machines}
        existingNodeMachineIds={nodes.map((node) => node.machine_id ?? "").filter(Boolean)}
        open={joining}
        onClose={() => setJoining(false)}
        onDone={() => {
          onChanged();
          refreshAll();
        }}
      />
    </>
  );
}
