import { useMemo, useState, type ReactNode } from "react";
import { Cloud, Copy, Globe, Pencil, Plus, ShieldCheck, Target, Trash2 } from "lucide-react";

import { EmbeddedAlertingSection } from "@/components/alerting/EmbeddedAlertingSection";
import { copyTextToClipboard } from "@/lib/clipboard";
import { MosaicSpinner } from "@/components/gent/MosaicSpinner";
import { SectionCard } from "@/components/shell/ModulePage";
import { Button } from "@/components/ui/button";
import { EntityLink } from "@/components/ui/entity-link";
import { Pill, StatusDot, Tag } from "@/components/ui/pill";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table";
import { useToast } from "@/components/ui/toast";
import { useApps, useEnvironmentServices } from "@/hooks/useDelivery";
import { useVisiblePolling } from "@/hooks/usePolling";
import { ApiFailure } from "@/lib/errors";
import { useI18n } from "@/lib/i18n";
import {
  deleteAppEnvironmentScope, deleteEnvironment, removeEnvironmentCluster,
  type AppEnvironmentScope, type Certificate, type Cluster, type DeploymentTarget, type Environment, type IngressRoute,
} from "@/lib/infra";
import { useFormat } from "@/lib/useFormat";
import { useSession } from "@/lib/session";
import {
  AddEnvironmentClusterDialog, CertificateDialog, CertificateRowCard, DeleteCertificateDialog,
  DnsCredentialsDialog, EnvironmentFormDialog, hasInFlightCertificate,
} from "./EnvironmentDialogs";
import { IngressCard } from "./IngressCard";
import { IngressDialog } from "./IngressDialog";
import { ActionIcon, ConfirmActionModal, EmptyBox, InfraDetailShell, useAsyncAction } from "./primitives";
import { clusterTone, environmentHealth, InfraError, StatePill } from "./shared";

type ConfirmKind = { type: "removeCluster"; clusterId: string } | { type: "deleteEnv" } | { type: "retireScope"; scope: AppEnvironmentScope };

const GridSection = ({ title, count, icon, action, failure, emptyTitle, emptyHint, empty, gridClass = "grid gap-2 desk:grid-cols-2", children, extra }: {
  title: string; count: number; icon?: ReactNode; action?: ReactNode; failure?: ApiFailure | null;
  emptyTitle: string; emptyHint: string; empty: boolean; gridClass?: string; children: ReactNode; extra?: ReactNode;
}) => (
  <SectionCard title={title} count={count} icon={icon} action={action} bodyClassName="p-4">
    {failure ? <p className="m-0 text-small text-ink-4">—</p> : empty ? <EmptyBox title={emptyTitle} hint={emptyHint} /> : <div className={gridClass}>{children}</div>}
    {extra}
  </SectionCard>
);

/** Environment detail view showing clusters, app scopes, service registry, certificates, and ingress routes. */
export function EnvironmentDetailPage({
  environment, clusters, certificates, scopes, ingresses, targets, loading, failure, onBack, onRefresh, onOpenCertificatesChanged,
}: {
  environment: Environment; clusters: Cluster[]; certificates: Certificate[]; scopes: AppEnvironmentScope[];
  ingresses: IngressRoute[]; targets: DeploymentTarget[]; loading: boolean; failure: ApiFailure | null;
  onBack: () => void; onRefresh: () => void; onOpenCertificatesChanged: () => void;
}) {
  const { t } = useI18n();
  const format = useFormat();
  const session = useSession();
  const { toast } = useToast();
  const canManage = session.can("infra.environment.manage"), canManageIngress = session.can("infra.ingress.manage"), canManageCert = session.can("infra.cert.manage");

  const [modal, setModal] = useState<null | "edit" | "addCluster" | "cert" | "dns">(null);
  const [confirm, setConfirm] = useState<ConfirmKind | null>(null);
  const [certToDelete, setCertToDelete] = useState<Certificate | null>(null);
  const [ingressFor, setIngressFor] = useState<{ appId?: string; route: IngressRoute | null } | null>(null);
  const confirmAct = useAsyncAction();
  useVisiblePolling(onOpenCertificatesChanged, hasInFlightCertificate(certificates), 3_000);

  const envScopes = useMemo(() => scopes.filter((s) => s.environment_id === environment.id), [scopes, environment.id]);
  const appsState = useApps(session.config);
  const appNames = useMemo(() => new Map((appsState.data ?? []).map((a) => [a.id, a.name])), [appsState.data]);
  const clusterMap = useMemo(() => new Map(clusters.map((c) => [c.id, c])), [clusters]);
  const appName = (id: string) => appNames.get(id) ?? id.slice(0, 8);
  const clusterName = (id: string) => clusterMap.get(id)?.name ?? id.slice(0, 8);

  const ingressApps = useMemo(() => {
    const scoped = new Set(envScopes.map((s) => s.app_id));
    return (appsState.data ?? []).map((a) => ({ id: a.id, name: a.name })).sort((a, b) => (scoped.has(a.id) ? 0 : 1) - (scoped.has(b.id) ? 0 : 1) || a.name.localeCompare(b.name));
  }, [appsState.data, envScopes]);

  const envIngresses = useMemo(() => ingresses.filter((r) => r.environment_id === environment.id), [ingresses, environment.id]);
  const envTargets = useMemo(() => targets.filter((x) => x.environment_id === environment.id), [targets, environment.id]);
  const envServices = useEnvironmentServices(session.config, environment.id).data?.services ?? [];
  const health = environmentHealth(environment, clusters);

  const openConfirm = (next: ConfirmKind) => { confirmAct.setFailure(null); setConfirm(next); };
  const runConfirm = () => confirm && !confirmAct.busy && void confirmAct.run(async () => {
    const ws = session.config.workspaceId ?? "";
    if (confirm.type === "removeCluster") { await removeEnvironmentCluster(session.config, ws, environment.id, confirm.clusterId); toast({ message: t("infra.env.removeClusterDone") }); }
    else if (confirm.type === "deleteEnv") { await deleteEnvironment(session.config, ws, environment.id); toast({ message: t("infra.env.deleteDone") }); setConfirm(null); onBack(); onRefresh(); return; }
    else { await deleteAppEnvironmentScope(session.config, ws, confirm.scope.app_id, environment.id); toast({ message: t("infra.env.retireScopeDone") }); }
    setConfirm(null); onRefresh();
  });

  const confirmSpec = !confirm ? null : confirm.type === "removeCluster"
    ? { title: t("infra.env.removeCluster"), description: clusterName(confirm.clusterId), body: t("infra.env.removeClusterBody"), label: t("infra.env.removeCluster") }
    : confirm.type === "deleteEnv"
      ? { title: t("infra.env.deleteTitle"), description: environment.name, body: t("infra.env.deleteBody"), label: t("infra.env.delete") }
      : { title: t("infra.env.retireScopeTitle"), description: `${appName(confirm.scope.app_id)} · ${environment.name}`, body: t("infra.env.retireScopeBody"), label: t("infra.env.retireScope") };

  return (
    <>
      <InfraDetailShell
        backLabel={t("infra.env.back")} onBack={onBack}
        media={<span className="grid size-[52px] place-items-center rounded-[15px] border border-line bg-surface-2 text-ink-2"><Target className="h-5 w-5" aria-hidden="true" /></span>}
        title={environment.name} badges={<Pill tone="outline" size="sm">{t("infra.env.clusterCount", { count: environment.cluster_ids.length })}</Pill>}
        subtitle={environment.description || environment.namespace}
        scopeKind="environment" scopeId={environment.id} scopeName={environment.name} canManageOwner={canManage}
        meta={<>
          {environment.namespace ? <span className="font-mono text-tiny text-ink-3">{environment.namespace}</span> : null}
          <span>{t("infra.env.scopeCount", { count: environment.app_scope_count ?? envScopes.length })}</span>
          <span className="inline-flex items-center gap-1.5"><StatusDot tone={health.tone} />{t(health.labelKey)}</span>
          {loading ? <span className="inline-flex items-center gap-1.5 text-tiny text-ink-3"><MosaicSpinner size={12} />{t("common.loading")}</span> : null}
        </>}
        actions={canManage ? <>
          <Button size="sm" onClick={() => setModal("edit")}><Pencil className="ic" aria-hidden="true" />{t("infra.env.edit")}</Button>
          <Button size="sm" variant="ghost" className="text-err" onClick={() => openConfirm({ type: "deleteEnv" })}><Trash2 className="ic" aria-hidden="true" />{t("infra.env.delete")}</Button>
        </> : null}
      >
        {failure ? <InfraError failure={failure} onRetry={onRefresh} className="mt-4" /> : null}
        <div className="mt-4 flex flex-col gap-4">
          <GridSection title={t("infra.env.clusters")} count={environment.clusters.length} gridClass="flex flex-col gap-2" empty={environment.clusters.length === 0} emptyTitle={t("infra.env.noClusters")} emptyHint={t("infra.env.noClustersHint")} action={canManage ? <Button size="sm" onClick={() => setModal("addCluster")}><Plus className="ic" aria-hidden="true" />{t("infra.env.addCluster")}</Button> : null}>
            {environment.clusters.map((m) => {
              const c = clusterMap.get(m.cluster_id), tone = c ? clusterTone(c.state) : "neutral";
              return (
                <div key={m.cluster_id} className="group flex flex-wrap items-center gap-x-3 gap-y-1.5 rounded-lg border border-line bg-surface px-3.5 py-2.5 transition-colors duration-150 hover:border-sage-300">
                  <StatusDot tone={tone === "ok" || tone === "err" || tone === "warn" ? tone : "off"} />
                  <a href={`#/infra/clusters/${m.cluster_id}`} className="min-w-0 rounded-xs text-left text-body font-semibold text-ink underline-offset-2 hover:text-brand hover:underline focus-visible:outline-none focus-visible:shadow-ring">{c?.name ?? m.cluster_name ?? m.cluster_id.slice(0, 8)}</a>
                  <span className="font-mono text-micro text-ink-3">{m.namespace || environment.namespace || "—"}</span>
                  <StatePill tone={m.state === "active" ? "ok" : "neutral"}>{t(`infra.env.clusterState.${m.state}`)}</StatePill>
                  <span className="flex-1" />
                  {c?.kubernetes_version ? <Tag className="h-[20px] font-mono text-micro">{c.kubernetes_version}</Tag> : null}
                  {canManage ? <ActionIcon icon={Trash2} label={t("infra.env.removeCluster")} className="opacity-100 transition-opacity duration-150 desk:opacity-0 desk:group-hover:opacity-100 desk:group-focus-within:opacity-100" onClick={() => openConfirm({ type: "removeCluster", clusterId: m.cluster_id })} /> : null}
                </div>
              );
            })}
          </GridSection>

          <GridSection title={t("infra.env.appScopes")} count={envScopes.length} failure={failure} empty={envScopes.length === 0} emptyTitle={t("infra.env.scopesEmpty")} emptyHint={t("infra.env.scopesEmptyHint")} extra={envTargets.length > 0 ? (
            <div className="mt-3 flex flex-wrap items-center gap-1.5 text-micro text-ink-3">
              <span>{t("infra.env.targets")}</span>
              {envTargets.map((tgt) => (
                <span key={tgt.id} className="inline-flex h-[22px] items-center gap-1.5 rounded-md border border-line bg-surface-2 px-2 font-mono text-micro">
                  <EntityLink kind="app" id={tgt.app_id} name={appName(tgt.app_id)} routeOptions={{ environment: environment.id }} className="text-ink" />
                  <span className="text-ink-4">·</span>
                  <EntityLink kind="cluster" id={tgt.cluster_id} name={clusterName(tgt.cluster_id)} className="text-ink-2" />
                  <span className="text-ink-3">{tgt.state}</span>
                </span>
              ))}
            </div>
          ) : null}>
            {envScopes.map((scope) => (
              <div key={`${scope.app_id}-${scope.environment_id}`} className="flex min-w-0 flex-col gap-2 rounded-lg border border-line bg-surface p-3">
                <div className="flex flex-wrap items-center gap-1.5">
                  <EntityLink kind="app" id={scope.app_id} name={appName(scope.app_id)} routeOptions={{ environment: environment.id }} className="truncate text-mini font-semibold text-ink" />
                  <Pill tone="outline" size="sm">{t(`infra.env.scopeMode.${scope.mode}`)}</Pill>
                  {scope.pending ? <Pill tone="info" size="sm">{t("infra.env.scopePending")}</Pill> : null}
                  {canManageIngress || canManage ? (
                    <div className="ml-auto flex items-center gap-1">
                      {canManageIngress ? <Button size="sm" variant="ghost" onClick={() => setIngressFor({ appId: scope.app_id, route: null })}><Globe className="ic h-3.5 w-3.5" aria-hidden="true" />{t("infra.env.addIngress")}</Button> : null}
                      {canManage ? <ActionIcon icon={Trash2} label={t("infra.env.retireScope")} className="text-ink-3 hover:text-err" onClick={() => openConfirm({ type: "retireScope", scope })} /> : null}
                    </div>
                  ) : null}
                </div>
                <div className="flex flex-wrap items-center gap-1.5">
                  <span className="flex-none text-micro text-ink-3">{t("infra.env.scopeEffective")}</span>
                  {scope.effective ? scope.effective.cluster_ids.map((id) => <EntityLink key={id} kind="cluster" id={id} name={clusterName(id)} variant="chip" className="font-mono" />) : <span className="text-micro text-ink-4">{t("infra.env.scopeNotDeployed")}</span>}
                  {scope.pending ? <><span className="ml-2 flex-none text-micro text-ink-3">{t("infra.env.scopePending")}</span>{scope.pending.cluster_ids.map((id) => <EntityLink key={id} kind="cluster" id={id} name={clusterName(id)} variant="chip" className="border-info-line font-mono" />)}</> : null}
                </div>
                <div className="flex flex-wrap items-center gap-2 text-micro">
                  {scope.deltas.add.length > 0 ? <span className="text-ok">{t("infra.env.scopeDeltaAdd", { clusters: scope.deltas.add.map(clusterName).join(", ") })}</span> : null}
                  {scope.deltas.exit.length > 0 ? <span className="text-warn">{t("infra.env.scopeDeltaExit", { clusters: scope.deltas.exit.map(clusterName).join(", ") })}</span> : null}
                  {scope.deltas.add.length === 0 && scope.deltas.exit.length === 0 ? <span className="text-ink-4">{t("infra.env.scopeNoDelta")}</span> : null}
                  {scope.updated_at ? <span className="ml-auto text-ink-4">{format.relative(scope.updated_at)}</span> : null}
                </div>
              </div>
            ))}
          </GridSection>

          <SectionCard title={t("apps.registry.title")} count={envServices.length} action={<Pill tone="ok" size="sm"><ShieldCheck className="h-3 w-3" aria-hidden="true" />{t("apps.registry.isolated")}</Pill>} bodyClassName={envServices.length > 0 ? "p-0" : "p-4"}>
            {envServices.length === 0 ? <p className="m-0 text-small text-ink-3">{t("apps.registry.empty")}</p> : (
              <Table>
                <TableHeader><TableRow><TableHead className="pl-5">{t("apps.registry.service")}</TableHead><TableHead>{t("apps.form.workloadKind")}</TableHead><TableHead>{t("apps.registry.ports")}</TableHead><TableHead className="pr-5">{t("apps.registry.fqdn")}</TableHead></TableRow></TableHeader>
                <TableBody>
                  {envServices.map((svc) => (
                    <TableRow key={`${svc.app_id}:${svc.component_name ?? ""}:${svc.service_name}`}>
                      <TableCell className="pl-5">
                        <div className="flex items-center gap-2">
                          <span title={t(`apps.registry.state.${svc.state}`)}><StatusDot tone={svc.state === "ready" ? "ok" : svc.state === "stopped" ? "off" : "warn"} /></span>
                          <EntityLink kind="app" id={svc.app_id} name={svc.service_name} routeOptions={{ environment: environment.id }} className="font-mono text-mini font-medium text-ink" />
                          <button type="button" className="inline-grid size-5 place-items-center rounded-xs text-ink-4 hover:bg-surface-3 hover:text-ink" aria-label={t("common.copy")} title={`${svc.short_dns}:${svc.ports[0]?.port ?? ""}`} onClick={() => { const a = `${svc.short_dns}:${svc.ports[0]?.port ?? ""}`; void copyTextToClipboard(a).then((ok) => toast(ok ? { message: a } : { message: t("common.copyFailed"), tone: "error" })); }}><Copy className="h-3 w-3" aria-hidden="true" /></button>
                        </div>
                      </TableCell>
                      <TableCell><Tag className="font-mono">{svc.workload_kind}</Tag></TableCell>
                      <TableCell className="font-mono text-mini text-ink-2">{svc.ports.map((p) => `${p.port}/${p.protocol}`).join(", ")}</TableCell>
                      <TableCell className="pr-5 font-mono text-micro text-ink-3"><div className="flex flex-col gap-0.5"><span>{svc.dns_name}</span>{svc.headless_dns ? <span className="text-ink-4">{svc.headless_dns}</span> : null}</div></TableCell>
                    </TableRow>
                  ))}
                </TableBody>
              </Table>
            )}
          </SectionCard>

          <GridSection title={t("infra.env.certificates")} count={certificates.length} failure={failure} empty={certificates.length === 0} emptyTitle={t("infra.env.certificatesEmpty")} emptyHint={t("infra.env.certificatesEmptyHint")} action={canManageCert ? <div className="flex items-center gap-1.5"><Button size="sm" onClick={() => setModal("dns")}><Cloud className="ic" aria-hidden="true" />{t("infra.env.dnsCredentials")}</Button><Button size="sm" onClick={() => setModal("cert")}><Plus className="ic" aria-hidden="true" />{t("infra.env.addCert")}</Button></div> : null}>
            {certificates.map((c) => <CertificateRowCard key={c.id} certificate={c} canManage={canManageCert} onChanged={onOpenCertificatesChanged} onDelete={setCertToDelete} />)}
          </GridSection>

          <GridSection title={t("infra.env.ingress")} count={envIngresses.length} icon={<Globe className="h-3.5 w-3.5 text-ink-3" aria-hidden="true" />} gridClass="grid gap-2.5 xl:grid-cols-2" failure={failure} empty={envIngresses.length === 0} emptyTitle={t("infra.env.ingressEmpty")} emptyHint={t(envScopes.length === 0 ? "infra.ingress.appScopeRequired" : "infra.env.ingressEmptyHint")} action={canManageIngress && ingressApps.length > 0 ? <Button size="sm" onClick={() => setIngressFor({ route: null })}><Plus className="ic" aria-hidden="true" />{t("infra.env.addIngress")}</Button> : null}>
            {envIngresses.map((route) => <IngressCard key={route.id} route={route} environment={environment} certificates={certificates} onChanged={onRefresh} onEdit={(cur) => setIngressFor({ appId: cur.app_id, route: cur })} />)}
          </GridSection>

          <EmbeddedAlertingSection scopeKind="environment" scopeId={environment.id} scopeName={environment.name} />
        </div>
      </InfraDetailShell>

      <EnvironmentFormDialog open={modal === "edit"} environment={environment} clusters={clusters} onClose={() => setModal(null)} onDone={onRefresh} />
      <AddEnvironmentClusterDialog open={modal === "addCluster"} environment={environment} clusters={clusters} onClose={() => setModal(null)} onDone={onRefresh} />
      {confirmSpec ? <ConfirmActionModal open onClose={() => setConfirm(null)} title={confirmSpec.title} description={confirmSpec.description} body={confirmSpec.body} confirmLabel={confirmSpec.label} busy={confirmAct.busy} failure={confirmAct.failure} onConfirm={runConfirm} /> : null}
      <CertificateDialog open={modal === "cert"} onClose={() => setModal(null)} onDone={onOpenCertificatesChanged} />
      <DnsCredentialsDialog open={modal === "dns"} onClose={() => setModal(null)} />
      <DeleteCertificateDialog certificate={certToDelete} open={Boolean(certToDelete)} onClose={() => setCertToDelete(null)} onDone={onOpenCertificatesChanged} />
      {ingressFor ? <IngressDialog open environment={environment} appId={ingressFor.appId} appName={ingressFor.appId ? appName(ingressFor.appId) : undefined} apps={ingressApps} route={ingressFor.route} certificates={certificates} onClose={() => setIngressFor(null)} onDone={onRefresh} /> : null}
    </>
  );
}
