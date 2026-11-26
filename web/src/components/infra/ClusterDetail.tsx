import { useCallback, useEffect, useState } from "react";
import {
  AlertTriangle,
  ArrowRight,
  KeyRound,
  MoreHorizontal,
  Plus,
  RefreshCw,
  Server,
  ShieldCheck,
  ShieldOff,
  Trash2,
} from "lucide-react";

import { EmbeddedAlertingSection } from "@/components/alerting/EmbeddedAlertingSection";
import { ObjectAlertControls } from "@/components/alerting/ObjectAlertControls";
import { ResponsibleAgentControl } from "@/components/ops/ResponsibleAgentControl";
import { EmbeddedMonitoringSection } from "@/components/monitoring/EmbeddedMonitoringSection";
import { MosaicSpinner } from "@/components/gent/MosaicSpinner";
import { BackLink, DetailHeader, SectionCard } from "@/components/shell/ModulePage";
import { PageScaffold } from "@/components/shell/AppShell";
import { Button } from "@/components/ui/button";
import { Menu, MenuItem, MenuSeparator } from "@/components/ui/menu";
import { Modal } from "@/components/ui/modal";
import { Pill, StatusDot, Tag } from "@/components/ui/pill";
import { useToast } from "@/components/ui/toast";
import { useOperationTracker } from "@/hooks/useInfra";
import { MIN_ACTION_MS, useMinimumVisible } from "@/hooks/useMinimumVisible";
import { ApiFailure } from "@/lib/errors";
import { useI18n } from "@/lib/i18n";
import {
  isNodeJoinSupported,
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
import type { Machine } from "@/lib/catalog";
import { useFormat } from "@/lib/useFormat";
import { useSession } from "@/lib/session";
import {
  DetachClusterDialog,
  DestroyClusterDialog,
  JoinNodeDialog,
  RotateCredentialDialog,
} from "./ClusterActions";
import { NodeTable } from "./NodeTable";
import { clusterBadgeTone, InfraError, OperationProgress, operationTone, StatePill } from "./shared";

/**
 * Cluster detail: connectivity, support, capability checks, nodes and operation history.
 * Detach and destroy stay separate destructive actions; only self-created clusters can be destroyed.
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
  const { t, locale } = useI18n();
  const format = useFormat();
  const session = useSession();
  const { toast } = useToast();
  const [nodes, setNodes] = useState<ClusterNode[]>([]);
  const [operations, setOperations] = useState<ClusterOperation[]>([]);
  const [loading, setLoading] = useState(true);
  const [failure, setFailure] = useState<ApiFailure | null>(null);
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

  const reload = useCallback(
    async (signal?: AbortSignal) => {
      setLoading(true);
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
        if (!signal?.aborted) setLoading(false);
      }
    },
    [cluster.id, session.config],
  );

  const operationTracker = useOperationTracker(session.config, activeOperation, () => {
    onChanged();
    void reload();
  });

  useEffect(() => {
    const controller = new AbortController();
    void reload(controller.signal);
    return () => controller.abort();
  }, [reload]);

  const closed = cluster.state === "detached" || cluster.state === "destroyed";
  const environmentsOfCluster = environments.filter((environment) => cluster.environment_ids?.includes(environment.id));
  const capabilities = Object.values(cluster.capabilities ?? {});
  const connectivity = cluster.connectivity;
  const nodesCurrent = nodeCountsCurrent(cluster);
  const nodesObservedAt = nodeObservationAt(cluster);
  const canAdopt = session.can("infra.cluster.adopt");
  const canJoinNode = session.can("infra.node.manage");
  const canDetach = session.can("infra.cluster.detach");
  const canDestroy = session.can("infra.cluster.destroy");
  const canReconcile = session.can("infra.cluster.create");
  const canManage = canAdopt || canJoinNode || canDetach || canDestroy || canReconcile;

  const recheck = async () => {
    setChecking(true);
    setActionFailure(null);
    try {
      await reconnectCluster(session.config, session.config.workspaceId ?? "", cluster.id);
      toast({ message: t("infra.cluster.reconnectDone") });
      onChanged();
      await reload();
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
      await reload();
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
      await reload();
    } catch (error) {
      setActionFailure(error instanceof ApiFailure ? error : null);
    }
  };

  const openOperation = (operation: ClusterOperation) => {
    setActiveOperation(operation);
    operationTracker.replace(operation);
  };

  const scrollToAlerts = () => {
    document.getElementById("object-alerting-section")?.scrollIntoView({ behavior: "smooth", block: "start" });
  };

  return (
    <>
      <PageScaffold
        wide
        header={
          <>
            <div className="mb-3">
              <BackLink label={t("infra.cluster.back")} onClick={onBack} />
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
                    <ResponsibleAgentControl
                      objectKind="cluster"
                      objectId={cluster.id}
                      objectName={cluster.name}
                      canManage={canJoinNode}
                    />
                    <ObjectAlertControls scopeKind="cluster" scopeId={cluster.id} onOpenAlerts={scrollToAlerts} />
                    {canManage ? (
                      <>
                        {canAdopt ? (
                          <>
                            <Button size="sm" onClick={() => void recheck()} disabled={checkingVisible}>
                              {checkingVisible ? <MosaicSpinner size={12} /> : <RefreshCw className="ic" aria-hidden="true" />}
                              {t("infra.cluster.reconnect")}
                            </Button>
                            <Button size="sm" onClick={() => setRotating(true)}>
                              <KeyRound className="ic" aria-hidden="true" />
                              {t("infra.cluster.rotate")}
                            </Button>
                          </>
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
          </>
        }
      >
        {actionFailure ? <InfraError failure={actionFailure} className="mt-4" /> : null}
        {failure ? <InfraError failure={failure} onRetry={() => void reload()} className="mt-4" /> : null}

        {cluster.last_error ? (
          <div className="mt-4 flex items-start gap-2 rounded-xl border border-err-line bg-err-bg px-3.5 py-2.5 text-mini text-ink-2">
            <AlertTriangle className="ic mt-0.5 text-err" aria-hidden="true" />
            <div className="min-w-0">
              <div className="font-medium text-ink">{t("infra.cluster.lastError")}</div>
              <div className="mt-0.5 font-mono text-tiny text-err">
                {cluster.last_error.code} {cluster.last_error.stage ? `· ${cluster.last_error.stage}` : ""}
              </div>
              {cluster.last_error.message && locale === "zh-CN" ? (
                <div className="mt-0.5 text-tiny">{cluster.last_error.message}</div>
              ) : null}
            </div>
          </div>
        ) : null}

        <div data-section-grid="" className="mt-4 grid gap-4 desk:auto-rows-[360px] desk:grid-cols-2">
          <SectionCard
            scroll
            title={t("infra.cluster.overview")}
            bodyClassName="grid grid-cols-2 content-start gap-x-4 gap-y-3 p-[18px]"
          >
            <DetailField label={t("infra.cluster.api")} value={cluster.api_server || "—"} mono />
            <DetailField label={t("infra.cluster.distribution")} value={cluster.distribution || "—"} mono />
            <DetailField label={t("infra.cluster.ingressClass")} value={cluster.ingress_class || "—"} mono />
            <div className="min-w-0">
              <div className="text-micro text-ink-4">{t("infra.cluster.credential")}</div>
              <Pill tone={cluster.credential_configured ? "ok" : "warn"} size="sm">
                {cluster.credential_configured ? t("infra.cluster.credentialConfigured") : t("infra.cluster.credentialMissing")}
              </Pill>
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
            <div className="col-span-2 min-w-0">
              <div className="text-micro text-ink-4">{t("infra.cluster.environments")}</div>
              {environmentsOfCluster.length > 0 ? (
                <div className="mt-1 flex flex-wrap gap-1.5">
                  {environmentsOfCluster.map((environment) => (
                    <a key={environment.id} href={`#/infra/environments/${environment.id}`}>
                      <Tag className="transition-colors duration-150 hover:border-sage-300">{environment.name}</Tag>
                    </a>
                  ))}
                </div>
              ) : (
                <span className="text-mini text-ink-4">{t("infra.cluster.noEnvironments")}</span>
              )}
            </div>
            {cluster.support?.detail && locale === "zh-CN" ? (
              <p className="col-span-2 m-0 text-tiny text-ink-3">{cluster.support.detail}</p>
            ) : null}
          </SectionCard>

          <div className="flex min-h-0 flex-col gap-4">
            <SectionCard
              scroll
              title={t("infra.cluster.connectivity")}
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
              bodyClassName="flex flex-col gap-2 p-[18px]"
            >
              {connectivity?.category ? (
                <div className="text-mini text-ink-2">{t(`infra.cluster.category.${connectivity.category}`)}</div>
              ) : null}
              {connectivity?.detail && locale === "zh-CN" ? (
                <div className="text-tiny text-ink-3">{connectivity.detail}</div>
              ) : null}
              <div className="text-micro text-ink-4">
                {connectivity?.checked_at
                  ? t("infra.cluster.checked", { time: format.relative(connectivity.checked_at) })
                  : t("infra.cluster.connectivity.unknown")}
              </div>
            </SectionCard>

            <SectionCard
              scroll
              className="min-h-0 flex-1"
              title={t("infra.cluster.capabilities")}
              count={capabilities.length}
              bodyClassName="flex flex-wrap content-start gap-1.5 p-[18px]"
            >
              {capabilities.length === 0 ? (
                <span className="text-tiny text-ink-3">—</span>
              ) : (
                capabilities.map((capability) => (
                  <Tag key={capability.name} className="h-[22px] gap-1.5">
                    <StatusDot tone={capability.state === "granted" ? "ok" : capability.state === "denied" ? "err" : "warn"} />
                    <span className="font-mono text-micro">{capability.name}</span>
                    <span className="text-micro text-ink-3">{t(`infra.cluster.capability.${capability.state}`)}</span>
                  </Tag>
                ))
              )}
            </SectionCard>
          </div>

          <SectionCard
            scroll
            title={t("infra.node.title")}
            count={nodes.length}
            className="desk:col-span-2"
            bodyClassName="p-4"
            action={
              canJoinNode && isNodeJoinSupported(cluster.distribution) ? (
                <Button size="sm" onClick={() => setJoining(true)} disabled={closed}>
                  <Plus className="ic" aria-hidden="true" />
                  {t("infra.node.join")}
                </Button>
              ) : null
            }
          >
            {loading ? (
              <div className="flex items-center justify-center py-8">
                <MosaicSpinner size={20} />
              </div>
            ) : failure ? (
              <p className="m-0 px-[18px] py-6 text-small text-ink-4">—</p>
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
                onChanged={() => {
                  onChanged();
                  void reload();
                }}
              />
            )}
          </SectionCard>

          <SectionCard
            scroll
            title={t("infra.cluster.operations")}
            count={operations.length}
            className="desk:col-span-2"
            bodyClassName="p-0"
          >
            {loading ? (
              <div className="flex items-center justify-center py-8">
                <MosaicSpinner size={20} />
              </div>
            ) : failure ? (
              <p className="m-0 px-[18px] py-6 text-small text-ink-4">—</p>
            ) : operations.length === 0 ? (
              <p className="m-0 px-[18px] py-6 text-small text-ink-4">{t("infra.cluster.noOperations")}</p>
            ) : (
              <div className="flex flex-col">
                {operations.slice(0, 8).map((operation) => (
                  <button
                    key={operation.id}
                    type="button"
                    onClick={() => openOperation(operation)}
                    className="flex w-full items-center gap-2 border-b border-line-soft px-[18px] py-3 text-left text-mini transition-colors duration-150 last:border-b-0 hover:bg-surface-2 focus-visible:outline-none focus-visible:shadow-ring-inset"
                  >
                    <StatePill tone={operationTone(operation.state)} live={operation.state === "running"}>
                      {t(`infra.op.state.${operation.state}`)}
                    </StatePill>
                    <span className="font-mono text-tiny text-ink-3">{operation.id.slice(0, 8)}</span>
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

        {!closed ? (
          <>
            <EmbeddedMonitoringSection
              scopeKind="cluster"
              scopeId={cluster.id}
              scopeName={cluster.name}
              className="mt-4 flex flex-col gap-4"
            />
            <EmbeddedAlertingSection
              scopeKind="cluster"
              scopeId={cluster.id}
              scopeName={cluster.name}
              className="mt-4"
            />
          </>
        ) : null}
      </PageScaffold>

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
        <div className="flex flex-col gap-3 px-5 py-4">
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
        {activeOperation ? (
          <OperationProgress
            operation={operationTracker.operation ?? activeOperation}
            onRetry={() => void retry(operationTracker.operation ?? activeOperation)}
          />
        ) : null}
      </Modal>

      <DetachClusterDialog
        cluster={cluster}
        open={detaching}
        onClose={() => setDetaching(false)}
        onDone={() => {
          onChanged();
          void reload();
        }}
      />
      <DestroyClusterDialog
        cluster={cluster}
        nodes={nodes}
        open={destroying}
        onClose={() => setDestroying(false)}
        onDone={() => {
          onChanged();
          void reload();
        }}
      />
      <RotateCredentialDialog
        cluster={cluster}
        open={rotating}
        onClose={() => setRotating(false)}
        onDone={() => {
          onChanged();
          void reload();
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
          void reload();
        }}
      />
    </>
  );
}

function DetailField({ label, value, mono = false }: { label: string; value: string; mono?: boolean }) {
  return (
    <div className="min-w-0">
      <div className="text-micro text-ink-4">{label}</div>
      <div className={mono ? "truncate font-mono text-mini text-ink-2" : "truncate text-mini text-ink-2"}>{value}</div>
    </div>
  );
}
