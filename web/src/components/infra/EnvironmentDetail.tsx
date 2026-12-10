import { useMemo, useState } from "react";
import { Copy, Globe, Pencil, Plus, ShieldCheck, Target, Trash2 } from "lucide-react";

import { EmbeddedAlertingSection } from "@/components/alerting/EmbeddedAlertingSection";
import { ObjectAlertControls } from "@/components/alerting/ObjectAlertControls";
import { ResponsibleAgentControl } from "@/components/ops/ResponsibleAgentControl";
import { MosaicSpinner } from "@/components/gent/MosaicSpinner";
import { BackLink, DetailHeader, SectionCard } from "@/components/shell/ModulePage";
import { PageScaffold } from "@/components/shell/AppShell";
import { Button } from "@/components/ui/button";
import { EntityLink } from "@/components/ui/entity-link";
import { Modal } from "@/components/ui/modal";
import { Pill, StatusDot, Tag } from "@/components/ui/pill";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table";
import { useToast } from "@/components/ui/toast";
import { useApps, useEnvironmentServices } from "@/hooks/useDelivery";
import { ApiFailure } from "@/lib/errors";
import { useI18n } from "@/lib/i18n";
import {
  deleteAppEnvironmentScope,
  deleteEnvironment,
  removeEnvironmentCluster,
  type AppEnvironmentScope,
  type Certificate,
  type Cluster,
  type DependencyCheck,
  type DeploymentTarget,
  type Environment,
  type IngressRoute,
} from "@/lib/infra";
import { useFormat } from "@/lib/useFormat";
import { useSession } from "@/lib/session";
import { AddEnvironmentClusterDialog, CertificateDialog, DeleteCertificateDialog, EnvironmentFormDialog } from "./EnvironmentDialogs";
import { IngressCard } from "./IngressCard";
import { IngressDialog } from "./IngressDialog";
import { clusterTone, environmentHealth, InfraError, StatePill } from "./shared";

function checksFrom(failure: ApiFailure): DependencyCheck[] | undefined {
  return Array.isArray(failure.details.checks) ? (failure.details.checks as DependencyCheck[]) : undefined;
}

/**
 * Environment detail: the clusters, app scopes, ingress routes and certificates of one
 * deployable scope. Editing and destructive actions stay in dialogs; the page stays readable.
 */
export function EnvironmentDetailPage({
  environment,
  clusters,
  certificates,
  scopes,
  ingresses,
  targets,
  loading,
  failure,
  onBack,
  onRefresh,
  onOpenCertificatesChanged,
}: {
  environment: Environment;
  clusters: Cluster[];
  certificates: Certificate[];
  scopes: AppEnvironmentScope[];
  ingresses: IngressRoute[];
  targets: DeploymentTarget[];
  loading: boolean;
  failure: ApiFailure | null;
  onBack: () => void;
  onRefresh: () => void;
  onOpenCertificatesChanged: () => void;
}) {
  const { t } = useI18n();
  const format = useFormat();
  const session = useSession();
  const canManage = session.can("infra.environment.manage");
  const canManageIngress = session.can("infra.ingress.manage");
  const canManageCert = session.can("infra.cert.manage");
  const { toast } = useToast();
  const [editing, setEditing] = useState(false);
  const [addingCluster, setAddingCluster] = useState(false);
  const [removingCluster, setRemovingCluster] = useState<string | null>(null);
  const [removingBusy, setRemovingBusy] = useState(false);
  const [removeFailure, setRemoveFailure] = useState<ApiFailure | null>(null);
  const [deleting, setDeleting] = useState(false);
  const [deletingBusy, setDeletingBusy] = useState(false);
  const [deleteFailure, setDeleteFailure] = useState<ApiFailure | null>(null);
  const [retiringScope, setRetiringScope] = useState<AppEnvironmentScope | null>(null);
  const [retiringBusy, setRetiringBusy] = useState(false);
  const [retireFailure, setRetireFailure] = useState<ApiFailure | null>(null);
  const [certDialog, setCertDialog] = useState(false);
  const [certToDelete, setCertToDelete] = useState<Certificate | null>(null);
  const [ingressFor, setIngressFor] = useState<{ appId?: string; route: IngressRoute | null } | null>(null);

  const envScopes = useMemo(
    () => scopes.filter((scope) => scope.environment_id === environment.id),
    [scopes, environment.id],
  );
  const appsState = useApps(session.config);
  const appNames = useMemo(() => new Map((appsState.data ?? []).map((app) => [app.id, app.name])), [appsState.data]);
  const appName = (id: string) => appNames.get(id) ?? id.slice(0, 8);
  const ingressApps = useMemo(() => {
    const scopedIds = new Set(envScopes.map((scope) => scope.app_id));
    const list = (appsState.data ?? []).map((app) => ({ id: app.id, name: app.name }));
    list.sort((left, right) => {
      const leftScoped = scopedIds.has(left.id) ? 0 : 1;
      const rightScoped = scopedIds.has(right.id) ? 0 : 1;
      return leftScoped - rightScoped || left.name.localeCompare(right.name);
    });
    return list;
  }, [appsState.data, envScopes]);
  const envIngresses = useMemo(
    () => ingresses.filter((route) => route.environment_id === environment.id),
    [ingresses, environment.id],
  );
  const envTargets = useMemo(
    () => targets.filter((target) => target.environment_id === environment.id),
    [targets, environment.id],
  );
  const registryState = useEnvironmentServices(session.config, environment.id);
  const envServices = registryState.data?.services ?? [];

  const clusterName = (id: string) => clusters.find((cluster) => cluster.id === id)?.name ?? id.slice(0, 8);
  const scopeCount = environment.app_scope_count ?? envScopes.length;
  const health = environmentHealth(environment, clusters);

  const removeMapping = async () => {
    if (!removingCluster || removingBusy) return;
    setRemovingBusy(true);
    setRemoveFailure(null);
    try {
      await removeEnvironmentCluster(session.config, session.config.workspaceId ?? "", environment.id, removingCluster);
      toast({ message: t("infra.env.removeClusterDone") });
      setRemovingCluster(null);
      onRefresh();
    } catch (error) {
      setRemoveFailure(error instanceof ApiFailure ? error : null);
    } finally {
      setRemovingBusy(false);
    }
  };

  const removeEnvironment = async () => {
    if (deletingBusy) return;
    setDeletingBusy(true);
    setDeleteFailure(null);
    try {
      await deleteEnvironment(session.config, session.config.workspaceId ?? "", environment.id);
      toast({ message: t("infra.env.deleteDone") });
      setDeleting(false);
      onBack();
      onRefresh();
    } catch (error) {
      setDeleteFailure(error instanceof ApiFailure ? error : null);
    } finally {
      setDeletingBusy(false);
    }
  };

  const retireScope = async () => {
    if (!retiringScope || retiringBusy) return;
    setRetiringBusy(true);
    setRetireFailure(null);
    try {
      await deleteAppEnvironmentScope(session.config, session.config.workspaceId ?? "", retiringScope.app_id, environment.id);
      toast({ message: t("infra.env.retireScopeDone") });
      setRetiringScope(null);
      onRefresh();
    } catch (error) {
      setRetireFailure(error instanceof ApiFailure ? error : null);
    } finally {
      setRetiringBusy(false);
    }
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
              <BackLink label={t("infra.env.back")} onClick={onBack} />
            </div>
            <DetailHeader
              wash
              media={
                <span className="grid size-[52px] place-items-center rounded-[15px] border border-line bg-surface-2 text-ink-2">
                  <Target className="h-5 w-5" aria-hidden="true" />
                </span>
              }
              title={environment.name}
              badges={<Pill tone="outline" size="sm">{t("infra.env.clusterCount", { count: environment.cluster_ids.length })}</Pill>}
              subtitle={environment.description || environment.namespace}
              meta={
                <>
                  {environment.namespace ? (
                    <span className="font-mono text-tiny text-ink-3">{environment.namespace}</span>
                  ) : null}
                  <span>{t("infra.env.scopeCount", { count: scopeCount })}</span>
                  <span className="inline-flex items-center gap-1.5">
                    <StatusDot tone={health.tone} />
                    {t(health.labelKey)}
                  </span>
                  {loading ? (
                    <span className="inline-flex items-center gap-1.5 text-tiny text-ink-3">
                      <MosaicSpinner size={12} />
                      {t("common.loading")}
                    </span>
                  ) : null}
                </>
              }
              actions={
                <>
                  <ResponsibleAgentControl
                    objectKind="environment"
                    objectId={environment.id}
                    objectName={environment.name}
                    canManage={canManage}
                  />
                  <ObjectAlertControls scopeKind="environment" scopeId={environment.id} onOpenAlerts={scrollToAlerts} />
                  {canManage ? (
                    <>
                      <Button size="sm" onClick={() => setEditing(true)}>
                        <Pencil className="ic" aria-hidden="true" />
                        {t("infra.env.edit")}
                      </Button>
                      <Button
                        size="sm"
                        variant="ghost"
                        className="text-err"
                        onClick={() => {
                          setDeleting(true);
                          setDeleteFailure(null);
                        }}
                      >
                        <Trash2 className="ic" aria-hidden="true" />
                        {t("infra.env.delete")}
                      </Button>
                    </>
                  ) : null}
                </>
              }
            />
          </>
        }
      >
        {failure ? <InfraError failure={failure} onRetry={onRefresh} className="mt-4" /> : null}

        <div className="mt-4 flex flex-col gap-4">
          <SectionCard
            title={t("infra.env.clusters")}
            count={environment.clusters.length}
            action={
              canManage ? (
                <Button size="sm" onClick={() => setAddingCluster(true)}>
                  <Plus className="ic" aria-hidden="true" />
                  {t("infra.env.addCluster")}
                </Button>
              ) : null
            }
            bodyClassName="p-4"
          >
            {environment.clusters.length === 0 ? (
              <div className="rounded-lg border border-dashed border-line-2 bg-surface-2 px-4 py-4">
                <div className="text-mini font-medium text-ink">{t("infra.env.noClusters")}</div>
                <div className="mt-0.5 text-tiny text-ink-3">{t("infra.env.noClustersHint")}</div>
              </div>
            ) : (
              <div className="flex flex-col gap-2">
                {environment.clusters.map((mapping) => {
                  const cluster = clusters.find((item) => item.id === mapping.cluster_id);
                  const tone = cluster ? clusterTone(cluster.state) : "neutral";
                  return (
                    <div
                      key={mapping.cluster_id}
                      className="group flex flex-wrap items-center gap-x-3 gap-y-1.5 rounded-lg border border-line bg-surface px-3.5 py-2.5 transition-colors duration-150 hover:border-sage-300"
                    >
                      <StatusDot tone={tone === "ok" ? "ok" : tone === "err" ? "err" : tone === "warn" ? "warn" : "off"} />
                      <a
                        href={`#/infra/clusters/${mapping.cluster_id}`}
                        className="min-w-0 rounded-xs text-left text-body font-semibold text-ink underline-offset-2 transition-colors duration-150 hover:text-brand hover:underline focus-visible:outline-none focus-visible:shadow-ring"
                      >
                        {cluster?.name ?? mapping.cluster_name ?? mapping.cluster_id.slice(0, 8)}
                      </a>
                      <span className="font-mono text-micro text-ink-3">{mapping.namespace || environment.namespace || "—"}</span>
                      <StatePill tone={mapping.state === "active" ? "ok" : "neutral"}>
                        {t(`infra.env.clusterState.${mapping.state}`)}
                      </StatePill>
                      <span className="flex-1" />
                      {cluster?.kubernetes_version ? (
                        <Tag className="h-[20px] font-mono text-micro">{cluster.kubernetes_version}</Tag>
                      ) : null}
                      {canManage ? (
                        <Button
                          size="icon-xs"
                          variant="ghost"
                          className="opacity-100 transition-opacity duration-150 desk:opacity-0 desk:group-hover:opacity-100 desk:group-focus-within:opacity-100"
                          aria-label={t("infra.env.removeCluster")}
                          onClick={() => {
                            setRemovingCluster(mapping.cluster_id);
                            setRemoveFailure(null);
                          }}
                        >
                          <Trash2 className="ic h-3.5 w-3.5" aria-hidden="true" />
                        </Button>
                      ) : null}
                    </div>
                  );
                })}
              </div>
            )}
          </SectionCard>

          <SectionCard title={t("infra.env.appScopes")} count={envScopes.length} bodyClassName="p-4">
              {failure ? (
                <p className="m-0 text-small text-ink-4">—</p>
              ) : envScopes.length === 0 ? (
                <div className="rounded-lg border border-dashed border-line-2 bg-surface-2 px-4 py-4">
                  <div className="text-mini font-medium text-ink">{t("infra.env.scopesEmpty")}</div>
                  <div className="mt-0.5 text-tiny text-ink-3">{t("infra.env.scopesEmptyHint")}</div>
                </div>
              ) : (
                <div className="grid gap-2 desk:grid-cols-2">
                  {envScopes.map((scope) => (
                    <div key={`${scope.app_id}-${scope.environment_id}`} className="flex min-w-0 flex-col gap-2 rounded-lg border border-line bg-surface p-3">
                      <div className="flex flex-wrap items-center gap-1.5">
                        <EntityLink
                          kind="app"
                          id={scope.app_id}
                          name={appName(scope.app_id)}
                          routeOptions={{ environment: environment.id }}
                          className="truncate text-mini font-semibold text-ink"
                        />
                        <Pill tone="outline" size="sm">{t(`infra.env.scopeMode.${scope.mode}`)}</Pill>
                        {scope.pending ? <Pill tone="info" size="sm">{t("infra.env.scopePending")}</Pill> : null}
                        {canManageIngress || canManage ? (
                          <div className="ml-auto flex items-center gap-1">
                            {canManageIngress ? (
                              <Button size="sm" variant="ghost" onClick={() => setIngressFor({ appId: scope.app_id, route: null })}>
                                <Globe className="ic h-3.5 w-3.5" aria-hidden="true" />
                                {t("infra.env.addIngress")}
                              </Button>
                            ) : null}
                            {canManage ? (
                              <Button
                                size="icon-xs"
                                variant="ghost"
                                className="text-ink-3 hover:text-err"
                                aria-label={t("infra.env.retireScope")}
                                title={t("infra.env.retireScope")}
                                onClick={() => {
                                  setRetiringScope(scope);
                                  setRetireFailure(null);
                                }}
                              >
                                <Trash2 className="ic h-3.5 w-3.5" aria-hidden="true" />
                              </Button>
                            ) : null}
                          </div>
                        ) : null}
                      </div>

                      <div className="flex flex-wrap items-center gap-1.5">
                        <span className="flex-none text-micro text-ink-3">{t("infra.env.scopeEffective")}</span>
                        {scope.effective ? (
                          scope.effective.cluster_ids.map((id) => (
                            <EntityLink key={id} kind="cluster" id={id} name={clusterName(id)} variant="chip" className="font-mono" />
                          ))
                        ) : (
                          <span className="text-micro text-ink-4">{t("infra.env.scopeNotDeployed")}</span>
                        )}
                        {scope.pending ? (
                          <>
                            <span className="ml-2 flex-none text-micro text-ink-3">{t("infra.env.scopePending")}</span>
                            {scope.pending.cluster_ids.map((id) => (
                              <EntityLink key={id} kind="cluster" id={id} name={clusterName(id)} variant="chip" className="border-info-line font-mono" />
                            ))}
                          </>
                        ) : null}
                      </div>

                      <div className="flex flex-wrap items-center gap-2 text-micro">
                        {scope.deltas.add.length > 0 ? <span className="text-ok">{t("infra.env.scopeDeltaAdd", { clusters: scope.deltas.add.map(clusterName).join(", ") })}</span> : null}
                        {scope.deltas.exit.length > 0 ? <span className="text-warn">{t("infra.env.scopeDeltaExit", { clusters: scope.deltas.exit.map(clusterName).join(", ") })}</span> : null}
                        {scope.deltas.add.length === 0 && scope.deltas.exit.length === 0 ? <span className="text-ink-4">{t("infra.env.scopeNoDelta")}</span> : null}
                        {scope.updated_at ? <span className="ml-auto text-ink-4">{format.relative(scope.updated_at)}</span> : null}
                      </div>
                    </div>
                  ))}
                </div>
              )}
              {envTargets.length > 0 ? (
                <div className="mt-3 flex flex-wrap items-center gap-1.5 text-micro text-ink-3">
                  <span>{t("infra.env.targets")}</span>
                  {envTargets.map((target) => (
                    <span
                      key={target.id}
                      className="inline-flex h-[22px] items-center gap-1.5 rounded-md border border-line bg-surface-2 px-2 font-mono text-micro"
                    >
                      <EntityLink
                        kind="app"
                        id={target.app_id}
                        name={appName(target.app_id)}
                        routeOptions={{ environment: environment.id }}
                        className="text-ink"
                      />
                      <span className="text-ink-4">·</span>
                      <EntityLink kind="cluster" id={target.cluster_id} name={clusterName(target.cluster_id)} className="text-ink-2" />
                      <span className="text-ink-3">{target.state}</span>
                    </span>
                  ))}
                </div>
              ) : null}
          </SectionCard>

          <SectionCard
            title={t("apps.registry.title")}
            count={envServices.length}
            action={
              <Pill tone="ok" size="sm">
                <ShieldCheck className="h-3 w-3" aria-hidden="true" />
                {t("apps.registry.isolated")}
              </Pill>
            }
            bodyClassName={envServices.length > 0 ? "p-0" : "p-4"}
          >
            {envServices.length === 0 ? (
              <p className="m-0 text-small text-ink-3">{t("apps.registry.empty")}</p>
            ) : (
              <Table>
                <TableHeader>
                  <TableRow>
                    <TableHead className="pl-5">{t("apps.registry.service")}</TableHead>
                    <TableHead>{t("apps.form.workloadKind")}</TableHead>
                    <TableHead>{t("apps.registry.ports")}</TableHead>
                    <TableHead className="pr-5">{t("apps.registry.fqdn")}</TableHead>
                  </TableRow>
                </TableHeader>
                <TableBody>
                  {envServices.map((svc) => (
                    <TableRow key={`${svc.app_id}:${svc.component_name ?? ""}:${svc.service_name}`}>
                      <TableCell className="pl-5">
                        <div className="flex items-center gap-2">
                          <span title={t(`apps.registry.state.${svc.state}`)}>
                            <StatusDot tone={svc.state === "ready" ? "ok" : svc.state === "stopped" ? "off" : "warn"} />
                          </span>
                          <EntityLink
                            kind="app"
                            id={svc.app_id}
                            name={svc.service_name}
                            routeOptions={{ environment: environment.id }}
                            className="font-mono text-mini font-medium text-ink"
                          />
                          <button
                            type="button"
                            className="inline-grid size-5 place-items-center rounded-xs text-ink-4 hover:bg-surface-3 hover:text-ink"
                            aria-label={t("common.copy")}
                            title={`${svc.short_dns}:${svc.ports[0]?.port ?? ""}`}
                            onClick={() => {
                              const address = `${svc.short_dns}:${svc.ports[0]?.port ?? ""}`;
                              void navigator.clipboard?.writeText(address);
                              toast({ message: address });
                            }}
                          >
                            <Copy className="h-3 w-3" aria-hidden="true" />
                          </button>
                        </div>
                      </TableCell>
                      <TableCell>
                        <Tag className="font-mono">{svc.workload_kind}</Tag>
                      </TableCell>
                      <TableCell className="font-mono text-mini text-ink-2">
                        {svc.ports.map((p) => `${p.port}/${p.protocol}`).join(", ")}
                      </TableCell>
                      <TableCell className="pr-5 font-mono text-micro text-ink-3">
                        <div className="flex flex-col gap-0.5">
                          <span>{svc.dns_name}</span>
                          {svc.headless_dns ? <span className="text-ink-4">{svc.headless_dns}</span> : null}
                        </div>
                      </TableCell>
                    </TableRow>
                  ))}
                </TableBody>
              </Table>
            )}
          </SectionCard>

          <SectionCard
            title={t("infra.env.certificates")}
              count={certificates.length}
              action={
                canManageCert ? (
                  <Button size="sm" onClick={() => setCertDialog(true)}>
                    <Plus className="ic" aria-hidden="true" />
                    {t("infra.env.importCert")}
                  </Button>
                ) : null
              }
              bodyClassName="p-4"
            >
              {failure ? (
                <p className="m-0 text-small text-ink-4">—</p>
              ) : certificates.length === 0 ? (
                <div className="rounded-lg border border-dashed border-line-2 bg-surface-2 px-4 py-4">
                  <div className="text-mini font-medium text-ink">{t("infra.env.certificatesEmpty")}</div>
                  <div className="mt-0.5 text-tiny text-ink-3">{t("infra.env.certificatesEmptyHint")}</div>
                </div>
              ) : (
                <div className="grid gap-2 desk:grid-cols-2">
                  {certificates.map((certificate) => (
                    <div key={certificate.id} className="flex flex-wrap items-center gap-2 rounded-lg border border-line bg-surface px-3 py-2.5">
                      <StatePill tone={certificate.state === "valid" ? "ok" : certificate.state === "expiring" ? "warn" : "err"}>
                        {t(`infra.env.certState.${certificate.state}`)}
                      </StatePill>
                      <div className="min-w-0 flex-1">
                        <div className="truncate text-mini font-medium text-ink">{certificate.name}</div>
                        <div className="truncate font-mono text-micro text-ink-3">{certificate.domains.join(", ")}</div>
                      </div>
                      <div className="text-right text-micro text-ink-3">
                        <div>{t("infra.env.certExpires", { time: format.date(certificate.not_after) })}</div>
                        <div>{t("infra.env.certBound", { count: certificate.bound_route_count ?? 0 })}</div>
                      </div>
                      {canManageCert ? (
                        <Button size="icon" variant="ghost" aria-label={t("infra.env.deleteCert")} onClick={() => setCertToDelete(certificate)}>
                          <Trash2 className="ic h-4 w-4" aria-hidden="true" />
                        </Button>
                      ) : null}
                    </div>
                  ))}
                </div>
              )}
          </SectionCard>

          <SectionCard
            title={t("infra.env.ingress")}
            count={envIngresses.length}
            icon={<Globe className="h-3.5 w-3.5 text-ink-3" aria-hidden="true" />}
            action={
              canManageIngress && ingressApps.length > 0 ? (
                <Button size="sm" onClick={() => setIngressFor({ route: null })}>
                  <Plus className="ic" aria-hidden="true" />
                  {t("infra.env.addIngress")}
                </Button>
              ) : null
            }
            bodyClassName="p-4"
          >
            {failure ? (
              <p className="m-0 text-small text-ink-4">—</p>
            ) : envIngresses.length === 0 ? (
              <div className="rounded-lg border border-dashed border-line-2 bg-surface-2 px-4 py-4">
                <div className="text-mini font-medium text-ink">{t("infra.env.ingressEmpty")}</div>
                <div className="mt-0.5 text-tiny text-ink-3">
                  {envScopes.length === 0 ? t("infra.ingress.appScopeRequired") : t("infra.env.ingressEmptyHint")}
                </div>
              </div>
            ) : (
              <div className="grid gap-2.5 xl:grid-cols-2">
                {envIngresses.map((route) => (
                  <IngressCard
                    key={route.id}
                    route={route}
                    environment={environment}
                    certificates={certificates}
                    onChanged={onRefresh}
                    onEdit={(current) => setIngressFor({ appId: current.app_id, route: current })}
                  />
                ))}
              </div>
            )}
          </SectionCard>

          <EmbeddedAlertingSection
            scopeKind="environment"
            scopeId={environment.id}
            scopeName={environment.name}
          />
        </div>
      </PageScaffold>

      <EnvironmentFormDialog
        open={editing}
        environment={environment}
        clusters={clusters}
        onClose={() => setEditing(false)}
        onDone={onRefresh}
      />
      <AddEnvironmentClusterDialog
        open={addingCluster}
        environment={environment}
        clusters={clusters}
        onClose={() => setAddingCluster(false)}
        onDone={onRefresh}
      />

      <Modal
        open={Boolean(removingCluster)}
        onClose={() => {
          if (!removingBusy) setRemovingCluster(null);
        }}
        parent={t("infra.title")}
        title={t("infra.env.removeCluster")}
        description={removingCluster ? clusterName(removingCluster) : undefined}
        footer={
          <>
            <Button onClick={() => setRemovingCluster(null)} disabled={removingBusy}>{t("common.cancel")}</Button>
            <Button variant="danger" onClick={() => void removeMapping()} disabled={removingBusy}>
              {removingBusy ? <MosaicSpinner size={14} /> : null}
              {t("infra.env.removeCluster")}
            </Button>
          </>
        }
      >
        <div className="rounded-lg border border-line bg-surface-2 px-3.5 py-3 text-mini text-ink-2">{t("infra.env.removeClusterBody")}</div>
        {removeFailure ? <InfraError failure={removeFailure} checks={checksFrom(removeFailure)} /> : null}
      </Modal>

      <Modal
        open={deleting}
        onClose={() => {
          if (!deletingBusy) setDeleting(false);
        }}
        parent={t("infra.title")}
        title={t("infra.env.deleteTitle")}
        description={environment.name}
        footer={
          <>
            <Button onClick={() => setDeleting(false)} disabled={deletingBusy}>{t("common.cancel")}</Button>
            <Button variant="danger" onClick={() => void removeEnvironment()} disabled={deletingBusy}>
              {deletingBusy ? <MosaicSpinner size={14} /> : null}
              {t("infra.env.delete")}
            </Button>
          </>
        }
      >
        <div className="rounded-lg border border-line bg-surface-2 px-3.5 py-3 text-mini text-ink-2">{t("infra.env.deleteBody")}</div>
        {deleteFailure ? <InfraError failure={deleteFailure} checks={checksFrom(deleteFailure)} /> : null}
      </Modal>

      <Modal
        open={Boolean(retiringScope)}
        onClose={() => {
          if (!retiringBusy) setRetiringScope(null);
        }}
        parent={t("infra.title")}
        title={t("infra.env.retireScopeTitle")}
        description={retiringScope ? `${appName(retiringScope.app_id)} · ${environment.name}` : undefined}
        footer={
          <>
            <Button onClick={() => setRetiringScope(null)} disabled={retiringBusy}>{t("common.cancel")}</Button>
            <Button variant="danger" onClick={() => void retireScope()} disabled={retiringBusy}>
              {retiringBusy ? <MosaicSpinner size={14} /> : null}
              {t("infra.env.retireScope")}
            </Button>
          </>
        }
      >
        <div className="rounded-lg border border-line bg-surface-2 px-3.5 py-3 text-mini text-ink-2">{t("infra.env.retireScopeBody")}</div>
        {retireFailure ? <InfraError failure={retireFailure} checks={checksFrom(retireFailure)} /> : null}
      </Modal>

      <CertificateDialog open={certDialog} onClose={() => setCertDialog(false)} onDone={onOpenCertificatesChanged} />
      <DeleteCertificateDialog
        certificate={certToDelete}
        open={Boolean(certToDelete)}
        onClose={() => setCertToDelete(null)}
        onDone={onOpenCertificatesChanged}
      />
      {ingressFor ? (
        <IngressDialog
          open={Boolean(ingressFor)}
          environment={environment}
          appId={ingressFor.appId}
          appName={ingressFor.appId ? appName(ingressFor.appId) : undefined}
          apps={ingressApps}
          route={ingressFor.route}
          certificates={certificates}
          onClose={() => setIngressFor(null)}
          onDone={onRefresh}
        />
      ) : null}
    </>
  );
}
