import { useEffect, useMemo, useRef, useState, type ReactNode } from "react";
import { Activity, Boxes, FileKey, HardDrive, Layers, Plug, Plus, Server, Target } from "lucide-react";

import { DeployDialog } from "@/components/apps/DeployDialog";
import { EnvironmentCard } from "@/components/console/widgets/InfraWidgets";
import { BackLink, ModuleCreateCard, ModulePage } from "@/components/shell/ModulePage";
import { PageScaffold, usePageCrumb } from "@/components/shell/AppShell";
import { Button } from "@/components/ui/button";
import { StatusDot } from "@/components/ui/pill";
import { Popover, PopoverContent, PopoverTrigger } from "@/components/ui/popover";
import { Segmented } from "@/components/ui/segmented";
import { StatePanel } from "@/components/ui/state-panel";
import { useAgents, useMachines } from "@/hooks/useCatalog";
import { useApps } from "@/hooks/useDelivery";
import { useVisiblePolling } from "@/hooks/usePolling";
import {
  useAllNodes, useCertificates, useClusters, useEnvironmentIngresses,
  useEnvironmentScopes, useEnvironmentTargets, useEnvironments, useSupportMatrix,
} from "@/hooks/useInfra";
import type { App } from "@/lib/delivery";
import type { Environment } from "@/lib/infra";
import { useI18n } from "@/lib/i18n";
import { navigate, type InfraTab } from "@/lib/router";
import { useSession } from "@/lib/session";
import { cn } from "@/lib/cn";
import { AdoptClusterDialog, CreateClusterDialog } from "@/components/infra/ClusterDialogs";
import { ClusterDetailPage } from "@/components/infra/ClusterDetail";
import { ClusterList } from "@/components/infra/ClusterList";
import { ConnectMachineDialog } from "@/components/infra/ConnectMachineDialog";
import { EnvironmentFormDialog, WorkspaceCertificatesDialog } from "@/components/infra/EnvironmentDialogs";
import { EnvironmentDetailPage } from "@/components/infra/EnvironmentDetail";
import { InfraError } from "@/components/infra/shared";
import { MachineDetailPage } from "@/components/infra/MachineDetail";
import { MachineTable } from "@/components/infra/MachineTable";
import { useUpdateTarget } from "@/components/infra/DaemonUpdate";

type DialogKind = null | "connect" | "adopt" | "createCluster" | "createEnv" | "certs";
const TAB_META: Record<InfraTab, { Icon: typeof Server; sortKey: string; prop: "plug" | "cloud" | "box"; expr: "happy" | "idle" }> = {
  machines: { Icon: Server, sortKey: "status", prop: "plug", expr: "happy" },
  clusters: { Icon: Layers, sortKey: "readiness", prop: "cloud", expr: "idle" },
  environments: { Icon: Target, sortKey: "scopes", prop: "box", expr: "idle" },
};
const FLEET_ROWS = [{ key: "machines", to: "infra/machines", Icon: HardDrive }, { key: "nodes", to: "infra/clusters", Icon: Boxes }, { key: "clusters", to: "infra/clusters", Icon: Layers }] as const;
const newestFirst = (l?: string, r?: string) => (Date.parse(r ?? "") || 0) - (Date.parse(l ?? "") || 0);
const machineRank = (s: string) => (s === "offline" ? 0 : s === "online" ? 2 : 1);

function FleetStatusPopover({ facts }: { facts: { attention: number; machines: { ready: number; total: number }; nodes: { ready: number; total: number }; clusters: { ready: number; total: number } } }) {
  const { t } = useI18n();
  const [open, setOpen] = useState(false);
  const timer = useRef<number | undefined>(undefined);
  const show = () => { window.clearTimeout(timer.current); setOpen(true); };
  const hide = () => { timer.current = window.setTimeout(() => setOpen(false), 120); };
  useEffect(() => () => window.clearTimeout(timer.current), []);
  const degraded = facts.attention > 0;

  return (
    <Popover open={open} onOpenChange={setOpen}>
      <PopoverTrigger asChild>
        <button type="button" aria-label={t("infra.overview.status")} title={t("infra.overview.status")} onMouseEnter={show} onMouseLeave={hide} onClick={() => { window.clearTimeout(timer.current); setOpen((v) => !v); }} className={cn("grid size-[30px] flex-none place-items-center rounded-sm border border-line bg-surface transition-colors duration-150 hover:border-line-2 hover:bg-surface-2 focus-visible:outline-none focus-visible:shadow-ring", degraded ? "text-warn" : "text-ink-3 hover:text-ink")}>
          <Activity className="h-4 w-4" aria-hidden="true" />
        </button>
      </PopoverTrigger>
      <PopoverContent align="end" sideOffset={6} className="w-[196px] p-1.5" onMouseEnter={show} onMouseLeave={hide} onOpenAutoFocus={(e) => e.preventDefault()}>
        {degraded ? <div className="flex items-center gap-1.5 rounded-lg bg-warn-bg px-2 py-1.5 text-mini font-semibold text-warn"><StatusDot tone="warn" /><span>{t("infra.overview.attention", { count: facts.attention })}</span></div> : null}
        <div className={cn("flex flex-col", degraded && "mt-1")}>
          {FLEET_ROWS.map(({ key, to, Icon }) => {
            const { ready, total } = facts[key], behind = ready < total;
            return (
              <button key={key} type="button" onClick={() => { setOpen(false); navigate(to); }} className="flex h-8 items-center gap-2 rounded-lg px-2 text-mini text-ink-2 transition-colors duration-150 hover:bg-surface-2 hover:text-ink focus-visible:outline-none focus-visible:shadow-ring">
                <Icon className={cn("h-3.5 w-3.5 flex-none", behind ? "text-warn" : "text-ink-4")} aria-hidden="true" />
                <span className="min-w-0 flex-1 truncate text-left">{t(`infra.tab.${key}`)}</span>
                <span className={cn("flex-none font-mono text-tiny tabular-nums", behind ? "font-semibold text-warn" : "text-ink-3")}>{ready}/{total}</span>
              </button>
            );
          })}
        </div>
      </PopoverContent>
    </Popover>
  );
}

/** Unified infrastructure surface for machines, clusters, and environments. */
export function InfrastructurePage({ tab, id }: { tab: InfraTab; id: string | null }) {
  const { t, locale } = useI18n();
  const session = useSession();
  const machinesState = useMachines(session.config), agentsState = useAgents(session.config);
  const appsState = useApps(session.config, tab === "environments");
  const clustersState = useClusters(session.config), envsState = useEnvironments(session.config);
  const certsState = useCertificates(session.config), supportState = useSupportMatrix(session.config);
  const updateTarget = useUpdateTarget(session.config.workspaceId ?? null);

  const machines = machinesState.data ?? [], agents = agentsState.data ?? [], clusters = clustersState.data ?? [], environments = envsState.data ?? [];
  const nodesState = useAllNodes(session.config, clusters), nodes = nodesState.data?.nodes ?? [];

  const [query, setQuery] = useState("");
  const [sortByTab, setSortByTab] = useState<Record<InfraTab, string>>({ machines: "name", clusters: "name", environments: "name" });
  const [dialog, setDialog] = useState<DialogKind>(null);
  const [editingEnv, setEditingEnv] = useState<Environment | null>(null);
  const [deployTarget, setDeployTarget] = useState<{ app: App; environment: Environment } | null>(null);
  const [showRevoked, setShowRevoked] = useState(false);
  const [showArchived, setShowArchived] = useState(false);

  const canConnect = session.can("infra.machine.connect"), canAdopt = session.can("infra.cluster.adopt");
  const canCreateCluster = session.can("infra.cluster.create"), canManageEnv = session.can("infra.environment.manage");
  const canDeploy = session.can("app.release.deploy") || session.can("app.config.save");
  useVisiblePolling(machinesState.reload, tab === "machines", 10_000);

  const activeMachines = useMemo(() => machines.filter((m) => !m.registrations?.some((r) => r.state === "revoked")), [machines]);
  const activeNodes = useMemo(() => nodes.filter((n) => n.state !== "removed"), [nodes]);
  const activeClusters = useMemo(() => clusters.filter((c) => c.state !== "detached" && c.state !== "destroyed"), [clusters]);
  const onlineMachines = activeMachines.filter((m) => m.daemon_state === "online").length;
  const readyNodes = activeNodes.filter((n) => n.ready).length;
  const readyClusters = activeClusters.filter((c) => c.state === "ready").length;
  const attention = activeMachines.length - onlineMachines + (activeNodes.length - readyNodes) + activeClusters.filter((c) => c.state === "degraded" || c.state === "unreachable" || c.state === "failed").length;

  const kw = query.trim().toLowerCase(), sort = sortByTab[tab];
  const match = (vals: (string | undefined)[]) => !kw || vals.some((v) => (v ?? "").toLowerCase().includes(kw));
  const byName = (a: string, b: string) => a.localeCompare(b, locale);
  const machineRecords = showRevoked ? machines : activeMachines, clusterRecords = showArchived ? clusters : activeClusters;

  const preparedMachines = useMemo(() => machineRecords.filter((m) => match([m.name, m.hostname, m.os, m.arch])).sort((a, b) => sort === "updated" ? newestFirst(a.last_seen_at, b.last_seen_at) : sort === "status" ? machineRank(a.daemon_state) - machineRank(b.daemon_state) || byName(a.name, b.name) : byName(a.name, b.name)), [machineRecords, kw, sort, locale]);
  const preparedClusters = useMemo(() => clusterRecords.filter((c) => match([c.name, c.api_server, c.kubernetes_version, c.distribution])).sort((a, b) => sort === "updated" ? newestFirst(a.updated_at, b.updated_at) : sort === "readiness" ? ((a.node_count ? (a.ready_node_count ?? 0) / a.node_count : 0) - (b.node_count ? (b.ready_node_count ?? 0) / b.node_count : 0)) || byName(a.name, b.name) : byName(a.name, b.name)), [clusterRecords, kw, sort, locale]);
  const preparedEnvs = useMemo(() => environments.filter((e) => match([e.name, e.description, e.namespace])).sort((a, b) => sort === "updated" ? newestFirst(a.updated_at, b.updated_at) : sort === "scopes" ? (b.app_scope_count ?? 0) - (a.app_scope_count ?? 0) || byName(a.name, b.name) : byName(a.name, b.name)), [environments, kw, sort, locale]);

  const selectedMachine = tab === "machines" && id ? (machines.find((m) => m.id === id) ?? null) : null;
  const selectedCluster = tab === "clusters" && id ? (clusters.find((c) => c.id === id) ?? null) : null;
  const selectedEnv = tab === "environments" && id ? (environments.find((e) => e.id === id) ?? null) : null;
  const scopesState = useEnvironmentScopes(session.config, selectedEnv?.id ?? null);
  const ingressesState = useEnvironmentIngresses(session.config, selectedEnv?.id ?? null);
  const targetsState = useEnvironmentTargets(session.config, selectedEnv?.id ?? null);

  const crumb = selectedMachine?.name ?? selectedCluster?.name ?? selectedEnv?.name ?? null;
  usePageCrumb(crumb ? [crumb] : null);

  const refreshInfra = () => [clustersState, envsState, certsState, nodesState, scopesState, ingressesState, targetsState].forEach((s) => s.reload());
  const refreshAll = () => { machinesState.reload(); supportState.reload(); refreshInfra(); };
  const failure = tab === "machines" ? machinesState.failure ?? agentsState.failure ?? nodesState.failure
    : tab === "clusters" ? clustersState.failure
      : selectedEnv ? envsState.failure ?? certsState.failure ?? scopesState.failure ?? ingressesState.failure ?? targetsState.failure : envsState.failure;

  const loadingByTab: Record<InfraTab, boolean> = { machines: machinesState.loading, clusters: clustersState.loading, environments: envsState.loading };
  const totals: Record<InfraTab, number> = { machines: machineRecords.length, clusters: clusterRecords.length, environments: environments.length };
  const visible: Record<InfraTab, number> = { machines: preparedMachines.length, clusters: preparedClusters.length, environments: preparedEnvs.length };
  const envNames = useMemo(() => new Map(environments.map((e) => [e.id, e.name])), [environments]);
  const clusterNames = useMemo(() => new Map(clusters.map((c) => [c.id, c.name])), [clusters]);

  if (selectedMachine) return <MachineDetailPage machine={selectedMachine} agents={agents} nodes={nodes} clusters={clusters} updateTarget={updateTarget} onBack={() => navigate("infra/machines")} onChanged={refreshAll} />;
  if (selectedCluster) return <ClusterDetailPage cluster={selectedCluster} clusters={clusters} machines={machines} environments={environments.map((e) => ({ id: e.id, name: e.name }))} onBack={() => navigate("infra/clusters")} onChanged={refreshAll} />;
  if (selectedEnv) return <EnvironmentDetailPage environment={selectedEnv} clusters={clusters} certificates={certsState.data ?? []} scopes={scopesState.data ?? []} ingresses={ingressesState.data ?? []} targets={targetsState.data ?? []} loading={envsState.loading || scopesState.loading || ingressesState.loading || targetsState.loading} failure={failure} onBack={() => navigate("infra/environments")} onRefresh={refreshAll} onOpenCertificatesChanged={refreshAll} />;
  if (id) {
    return (
      <PageScaffold wide header={<div className="mb-3"><BackLink label={t(`infra.${tab}.back`)} onClick={() => navigate(`infra/${tab}`)} /></div>}>
        {loadingByTab[tab] ? <StatePanel kind="loading" title={t("common.loading")} /> : failure ? <InfraError failure={failure} onRetry={refreshAll} /> : <StatePanel kind="notFound" title={t("state.notFound.title")} body={t("state.notFound.body")} />}
      </PageScaffold>
    );
  }

  const toggleBtn = (active: boolean, onToggle: () => void, label: string, count: number) => (
    <button type="button" onClick={onToggle} aria-pressed={active} className={cn("h-8 flex-none rounded-sm border px-2.5 text-tiny transition-colors duration-150", active ? "border-brand bg-brand-solid text-on-brand" : "border-line bg-surface text-ink-2 hover:border-line-2 hover:text-ink")}>
      {label}<span className="ml-1 font-mono text-micro">{count}</span>
    </button>
  );

  const tabBtns = (size?: "sm"): Record<InfraTab, ReactNode> => ({
    machines: canConnect ? <Button variant="primary" size={size} onClick={() => setDialog("connect")}><Plug className="ic" aria-hidden="true" />{t("infra.connect.title")}</Button> : null,
    clusters: canAdopt || canCreateCluster ? <>{canAdopt ? <Button size={size} onClick={() => setDialog("adopt")}><Layers className="ic" aria-hidden="true" />{t("infra.cluster.adopt")}</Button> : null}{canCreateCluster ? <Button size={size} variant="primary" onClick={() => setDialog("createCluster")}><Plus className="ic" aria-hidden="true" />{t("infra.cluster.create")}</Button> : null}</> : null,
    environments: canManageEnv ? <Button variant="primary" size={size} onClick={() => setDialog("createEnv")}><Plus className="ic" aria-hidden="true" />{t("infra.env.create")}</Button> : null,
  });

  const emptyTitles: Record<InfraTab, string> = { machines: t("infra.machine.empty"), clusters: t("infra.cluster.noClusters"), environments: t("infra.env.empty") };
  const createCard = !kw && (
    (tab === "machines" && canConnect && !showRevoked && <ModuleCreateCard title={t("infra.machine.newCard.title")} body={t("infra.machine.newCard.body")} action={t("infra.connect.title")} onClick={() => setDialog("connect")} />) ||
    (tab === "clusters" && canCreateCluster && !showArchived && <ModuleCreateCard title={t("infra.cluster.newCard.title")} body={t("infra.cluster.newCard.body")} action={t("infra.cluster.create")} onClick={() => setDialog("createCluster")} />) ||
    (tab === "environments" && canManageEnv && <ModuleCreateCard title={t("infra.env.newCard.title")} body={t("infra.env.newCard.body")} action={t("infra.env.create")} onClick={() => setDialog("createEnv")} />) || null
  );

  const actions = tab === "environments" ? (
    <><Button onClick={() => setDialog("certs")}><FileKey className="ic" aria-hidden="true" />{t("infra.env.certificates")}<span className="font-mono text-micro text-ink-4">{(certsState.data ?? []).length}</span></Button>{tabBtns().environments}</>
  ) : tabBtns()[tab];

  return (
    <>
      <ModulePage
        search={{ value: query, onChange: setQuery, placeholder: t("infra.search") }}
        sort={{ value: sort, onChange: (n) => setSortByTab((c) => ({ ...c, [tab]: n })), label: t("module.sort.label"), options: [{ value: "name", label: t("module.sort.name") }, { value: "updated", label: t("module.sort.updated") }, { value: TAB_META[tab].sortKey, label: t(`module.sort.${TAB_META[tab].sortKey}`) }] }}
        moduleKey={`infra-${tab}`}
        filters={
          <div className="flex flex-nowrap shrink-0 items-center gap-2 desk:flex-1 desk:flex-wrap">
            <div data-guide="infra-tabs" className="inline-flex">
              <Segmented<InfraTab> value={tab} onValueChange={(n) => navigate(`infra/${n}`)} label={t("infra.view.label")} options={(Object.keys(TAB_META) as InfraTab[]).map((v) => { const Icon = TAB_META[v].Icon; return { value: v, label: <span className="inline-flex items-center gap-1.5"><Icon className="h-3.5 w-3.5" aria-hidden="true" />{t(`infra.tab.${v}`)}<span className="font-mono text-[10px] tabular-nums text-ink-4">{totals[v]}</span></span> }; })} />
            </div>
            {tab === "clusters" && (showArchived || clusters.length > activeClusters.length) ? toggleBtn(showArchived, () => setShowArchived((v) => !v), t("infra.cluster.showArchived"), clusters.length - activeClusters.length) : null}
            {tab === "machines" && (showRevoked || machines.length > activeMachines.length) ? toggleBtn(showRevoked, () => setShowRevoked((v) => !v), t("infra.machine.showRevoked"), machines.length - activeMachines.length) : null}
            {activeMachines.length > 0 || activeClusters.length > 0 ? <div className="flex-none desk:ml-auto"><FleetStatusPopover facts={{ attention, machines: { ready: onlineMachines, total: activeMachines.length }, nodes: { ready: readyNodes, total: activeNodes.length }, clusters: { ready: readyClusters, total: activeClusters.length } }} /></div> : null}
          </div>
        }
        actions={actions} failure={failure} failureView={failure ? <InfraError failure={failure} onRetry={refreshAll} /> : undefined}
        onRetry={refreshAll} loading={loadingByTab[tab]} total={totals[tab]} visible={visible[tab]}
        empty={{ title: emptyTitles[tab], action: tabBtns("sm")[tab] ?? undefined, prop: TAB_META[tab].prop, expression: TAB_META[tab].expr }}
        noMatch={{ title: t("infra.noMatch.title"), action: <Button size="sm" onClick={() => { setQuery(""); setShowRevoked(false); setShowArchived(false); }}>{t("infra.noMatch.clear")}</Button> }}
        create={createCard} resetKey={tab}
      >
        {tab === "machines" ? <MachineTable machines={preparedMachines} agents={agents} nodes={nodes} updateTarget={updateTarget} onChanged={refreshAll} /> : null}
        {tab === "clusters" ? <ClusterList clusters={preparedClusters} environmentNames={envNames} onChanged={refreshInfra} /> : null}
        {tab === "environments" ? preparedEnvs.map((env) => <EnvironmentCard key={env.id} environment={env} clusters={clusters} apps={appsState.data ?? []} canManageEnv={canManageEnv} canDeploy={canDeploy} onEdit={() => setEditingEnv(env)} onDeploy={(app) => setDeployTarget({ app, environment: env })} />) : null}
      </ModulePage>

      <ConnectMachineDialog open={dialog === "connect"} onClose={() => setDialog(null)} onConnected={() => { machinesState.reload(); clustersState.reload(); }} />
      <AdoptClusterDialog open={dialog === "adopt"} onClose={() => setDialog(null)} onDone={() => { clustersState.reload(); envsState.reload(); }} />
      <CreateClusterDialog open={dialog === "createCluster"} onClose={() => setDialog(null)} onStarted={() => { clustersState.reload(); nodesState.reload(); }} onDone={() => { clustersState.reload(); nodesState.reload(); envsState.reload(); supportState.reload(); }} onOpenCluster={(c) => { setDialog(null); navigate(`infra/clusters/${c.id}`); }} machines={machines} support={supportState.data} supportFailure={supportState.failure} />
      <EnvironmentFormDialog open={dialog === "createEnv" || Boolean(editingEnv)} environment={editingEnv} clusters={clusters} onClose={() => { setDialog(null); setEditingEnv(null); }} onDone={() => { setEditingEnv(null); refreshInfra(); }} />
      <WorkspaceCertificatesDialog open={dialog === "certs"} certificates={certsState.data ?? []} onClose={() => setDialog(null)} onChanged={() => { certsState.reload(); ingressesState.reload(); }} />
      {deployTarget ? <DeployDialog open app={deployTarget.app} environment={deployTarget.environment} clusterNames={clusterNames} onClose={() => setDeployTarget(null)} onCreated={() => { setDeployTarget(null); refreshInfra(); }} /> : null}
    </>
  );
}
