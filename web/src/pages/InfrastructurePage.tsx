import { useState, type ReactNode } from "react";
import { FileKey, Layers, Plug, Plus, Server, Target } from "lucide-react";

import { BackLink, ModuleCreateCard, ModulePage } from "@/components/shell/ModulePage";
import { PageScaffold, usePageCrumb } from "@/components/shell/AppShell";
import { Button } from "@/components/ui/button";
import { Segmented } from "@/components/ui/segmented";
import { StatePanel } from "@/components/ui/state-panel";
import { useAgents, useMachines } from "@/hooks/useCatalog";
import { useApps } from "@/hooks/useDelivery";
import { useVisiblePolling } from "@/hooks/usePolling";
import {
  useAllNodes,
  useCertificates,
  useClusters,
  useEnvironmentIngresses,
  useEnvironmentScopes,
  useEnvironmentTargets,
  useEnvironments,
  useSupportMatrix,
} from "@/hooks/useInfra";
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
import { EnvironmentList } from "@/components/infra/EnvironmentList";
import { FleetStatus } from "@/components/infra/FleetStatus";
import { InfraError } from "@/components/infra/shared";
import { MachineDetailPage } from "@/components/infra/MachineDetail";
import { MachineTable } from "@/components/infra/MachineTable";
import { useUpdateTarget } from "@/components/infra/DaemonUpdate";

const TAB_ICONS: Record<InfraTab, typeof Server> = {
  machines: Server,
  clusters: Layers,
  environments: Target,
};

/** Newest timestamp first; records without one sort last. */
const newestFirst = (left?: string, right?: string) =>
  (Date.parse(right ?? "") || 0) - (Date.parse(left ?? "") || 0);

/**
 * Infrastructure as one collection surface: machines, clusters and environments share the module
 * toolbar and card grid; each record opens its own detail, and the environment rail keeps the
 * selected environment next to its clusters, scopes, ingress and certificates.
 */
export function InfrastructurePage({ tab, id }: { tab: InfraTab; id: string | null }) {
  const { t, locale } = useI18n();
  const session = useSession();
  const machinesState = useMachines(session.config);
  const agentsState = useAgents(session.config);
  const appsState = useApps(session.config, tab === "environments");
  const clustersState = useClusters(session.config);
  const environmentsState = useEnvironments(session.config);
  const certificatesState = useCertificates(session.config);
  const supportState = useSupportMatrix(session.config);
  const updateTarget = useUpdateTarget(session.config.workspaceId ?? null);
  const clusters = clustersState.data ?? [];
  const environments = environmentsState.data ?? [];
  const nodesState = useAllNodes(session.config, clusters);
  const [query, setQuery] = useState("");
  const [sortByTab, setSortByTab] = useState<Record<InfraTab, string>>({
    machines: "name",
    clusters: "name",
    environments: "name",
  });
  const [connectOpen, setConnectOpen] = useState(false);
  const [adoptOpen, setAdoptOpen] = useState(false);
  const [createOpen, setCreateOpen] = useState(false);
  const [createEnvironmentOpen, setCreateEnvironmentOpen] = useState(false);
  const [certsOpen, setCertsOpen] = useState(false);
  const [showRevokedMachines, setShowRevokedMachines] = useState(false);
  const [showArchivedClusters, setShowArchivedClusters] = useState(false);

  const machines = machinesState.data ?? [];
  const activeMachines = machines.filter(
    (machine) => !machine.registrations?.some((registration) => registration.state === "revoked"),
  );
  const agents = agentsState.data ?? [];
  const nodes = nodesState.data?.nodes ?? [];
  const activeNodes = nodes.filter((node) => node.state !== "removed");
  const activeClusters = clusters.filter((cluster) => cluster.state !== "detached" && cluster.state !== "destroyed");
  const onlineMachines = activeMachines.filter((machine) => machine.daemon_state === "online");
  const readyNodes = activeNodes.filter((node) => node.ready);
  const readyClusters = activeClusters.filter((cluster) => cluster.state === "ready").length;
  const unhealthyClusters = activeClusters.filter(
    (cluster) => cluster.state === "degraded" || cluster.state === "unreachable" || cluster.state === "failed",
  ).length;
  const attention =
    activeMachines.length - onlineMachines.length + (activeNodes.length - readyNodes.length) + unhealthyClusters;

  // Each action follows its own point: a role without it gets no entry instead of a disabled one.
  const canConnect = session.can("infra.machine.connect");
  const canAdopt = session.can("infra.cluster.adopt");
  const canCreateCluster = session.can("infra.cluster.create");
  const canManageEnv = session.can("infra.environment.manage");
  // Machine presence is external, so refresh every 10s while visible and stop when hidden.
  useVisiblePolling(machinesState.reload, tab === "machines", 10_000);

  const keyword = query.trim().toLowerCase();
  const searching = keyword.length > 0;
  const matchesName = (values: (string | undefined)[]) =>
    values.some((value) => (value ?? "").toLowerCase().includes(keyword));
  const machineRecords = showRevokedMachines ? machines : activeMachines;
  const shownMachines = machineRecords.filter(
    (machine) => !searching || matchesName([machine.name, machine.hostname, machine.os, machine.arch]),
  );
  const clusterRecords = showArchivedClusters ? clusters : activeClusters;
  const shownClusters = clusterRecords.filter(
    (cluster) =>
      !searching || matchesName([cluster.name, cluster.api_server, cluster.kubernetes_version, cluster.distribution]),
  );
  const shownEnvironments = environments.filter(
    (environment) =>
      !searching || matchesName([environment.name, environment.description, environment.namespace]),
  );

  const sort = sortByTab[tab];
  const byName = (left: string, right: string) => left.localeCompare(right, locale);
  const machineRank = (state: string) => (state === "offline" ? 0 : state === "online" ? 2 : 1);
  const readyRatio = (nodeCount?: number, readyCount?: number) =>
    nodeCount ? (readyCount ?? 0) / nodeCount : 0;
  const preparedMachines = [...shownMachines].sort((left, right) => {
    if (sort === "updated") return newestFirst(left.last_seen_at, right.last_seen_at);
    if (sort === "status")
      return machineRank(left.daemon_state) - machineRank(right.daemon_state) || byName(left.name, right.name);
    return byName(left.name, right.name);
  });
  const preparedClusters = [...shownClusters].sort((left, right) => {
    if (sort === "updated") return newestFirst(left.updated_at, right.updated_at);
    if (sort === "readiness")
      return (
        readyRatio(left.node_count, left.ready_node_count) - readyRatio(right.node_count, right.ready_node_count) ||
        byName(left.name, right.name)
      );
    return byName(left.name, right.name);
  });
  const preparedEnvironments = [...shownEnvironments].sort((left, right) => {
    if (sort === "updated") return newestFirst(left.updated_at, right.updated_at);
    if (sort === "scopes")
      return (right.app_scope_count ?? 0) - (left.app_scope_count ?? 0) || byName(left.name, right.name);
    return byName(left.name, right.name);
  });
  const sortOptions = (() => {
    const shared = [
      { value: "name", label: t("module.sort.name") },
      { value: "updated", label: t("module.sort.updated") },
    ];
    if (tab === "machines") return [...shared, { value: "status", label: t("module.sort.status") }];
    if (tab === "clusters") return [...shared, { value: "readiness", label: t("module.sort.readiness") }];
    if (tab === "environments") return [...shared, { value: "scopes", label: t("module.sort.scopes") }];
    return shared;
  })();
  const selectedEnvironment =
    tab === "environments" && id ? (environments.find((environment) => environment.id === id) ?? null) : null;
  const scopesState = useEnvironmentScopes(session.config, selectedEnvironment?.id ?? null);
  const ingressesState = useEnvironmentIngresses(session.config, selectedEnvironment?.id ?? null);
  const targetsState = useEnvironmentTargets(session.config, selectedEnvironment?.id ?? null);

  const selectedMachine = tab === "machines" && id ? (machines.find((machine) => machine.id === id) ?? null) : null;
  const selectedCluster = tab === "clusters" && id ? (clusters.find((cluster) => cluster.id === id) ?? null) : null;
  const crumb =
    tab === "machines"
      ? selectedMachine?.name
      : tab === "clusters"
        ? selectedCluster?.name
        : tab === "environments"
          ? selectedEnvironment?.name
          : null;
  usePageCrumb(crumb ? [crumb] : null);

  const counts: Record<InfraTab, number> = {
    machines: machineRecords.length,
    clusters: clusterRecords.length,
    environments: environments.length,
  };
  const totals: Record<InfraTab, number> = {
    machines: machineRecords.length,
    clusters: clusterRecords.length,
    environments: environments.length,
  };
  const visibleCounts: Record<InfraTab, number> = {
    machines: shownMachines.length,
    clusters: shownClusters.length,
    environments: shownEnvironments.length,
  };
  const loadingByTab: Record<InfraTab, boolean> = {
    machines: machinesState.loading,
    clusters: clustersState.loading,
    environments: environmentsState.loading,
  };

  const refreshAll = () => {
    machinesState.reload();
    clustersState.reload();
    environmentsState.reload();
    certificatesState.reload();
    supportState.reload();
    nodesState.reload();
    scopesState.reload();
    ingressesState.reload();
    targetsState.reload();
  };

  const refreshInfra = () => {
    clustersState.reload();
    environmentsState.reload();
    certificatesState.reload();
    nodesState.reload();
    scopesState.reload();
    ingressesState.reload();
    targetsState.reload();
  };

  const failure =
    tab === "machines"
      ? machinesState.failure ?? agentsState.failure ?? nodesState.failure
      : tab === "clusters"
          ? clustersState.failure
          : selectedEnvironment
            ? environmentsState.failure ??
              certificatesState.failure ??
              scopesState.failure ??
              ingressesState.failure ??
              targetsState.failure
            : environmentsState.failure;
  const failureView = failure ? <InfraError failure={failure} onRetry={refreshAll} /> : undefined;

  const tabOptions = (Object.keys(TAB_ICONS) as InfraTab[]).map((value) => {
    const Icon = TAB_ICONS[value];
    return {
      value,
      label: (
        <span className="inline-flex items-center gap-1.5">
          <Icon className="h-3.5 w-3.5" aria-hidden="true" />
          {t(`infra.tab.${value}`)}
          <span className="font-mono text-[10px] tabular-nums text-ink-4">{counts[value]}</span>
        </span>
      ),
    };
  });

  // Machine, node and cluster readiness fold into one toolbar icon; the panel opens on hover.
  const fleetStatus =
    activeMachines.length > 0 || activeClusters.length > 0 ? (
      <FleetStatus
        facts={{
          attention,
          machines: { ready: onlineMachines.length, total: activeMachines.length },
          nodes: { ready: readyNodes.length, total: activeNodes.length },
          clusters: { ready: readyClusters, total: activeClusters.length },
        }}
      />
    ) : null;

  const emptyByTab: Record<InfraTab, { title: string; body?: string; action?: ReactNode }> = {
    machines: {
      title: t("infra.machine.empty"),
      action: canConnect ? (
        <Button variant="primary" size="sm" onClick={() => setConnectOpen(true)}>
          <Plug className="ic" aria-hidden="true" />
          {t("infra.connect.title")}
        </Button>
      ) : undefined,
    },
    clusters: {
      title: t("infra.cluster.noClusters"),
      action:
        canAdopt || canCreateCluster ? (
          <>
            {canAdopt ? (
              <Button size="sm" onClick={() => setAdoptOpen(true)}>
                <Layers className="ic" aria-hidden="true" />
                {t("infra.cluster.adopt")}
              </Button>
            ) : null}
            {canCreateCluster ? (
              <Button size="sm" variant="primary" onClick={() => setCreateOpen(true)}>
                <Plus className="ic" aria-hidden="true" />
                {t("infra.cluster.create")}
              </Button>
            ) : null}
          </>
        ) : undefined,
    },
    environments: {
      title: t("infra.env.empty"),
      action: canManageEnv ? (
        <Button variant="primary" size="sm" onClick={() => setCreateEnvironmentOpen(true)}>
          <Plus className="ic" aria-hidden="true" />
          {t("infra.env.create")}
        </Button>
      ) : undefined,
    },
  };

  const createByTab: Record<InfraTab, ReactNode> = {
    machines:
      canConnect && !searching && !showRevokedMachines ? (
        <ModuleCreateCard
          title={t("infra.machine.newCard.title")}
          body={t("infra.machine.newCard.body")}
          action={t("infra.connect.title")}
          onClick={() => setConnectOpen(true)}
        />
      ) : null,
    clusters:
      canCreateCluster && !searching && !showArchivedClusters ? (
        <ModuleCreateCard
          title={t("infra.cluster.newCard.title")}
          body={t("infra.cluster.newCard.body")}
          action={t("infra.cluster.create")}
          onClick={() => setCreateOpen(true)}
        />
      ) : null,
    environments:
      canManageEnv && !searching ? (
        <ModuleCreateCard
          title={t("infra.env.newCard.title")}
          body={t("infra.env.newCard.body")}
          action={t("infra.env.create")}
          onClick={() => setCreateEnvironmentOpen(true)}
        />
      ) : null,
  };

  const filters = (
    <div className="flex flex-nowrap shrink-0 items-center gap-2 desk:flex-1 desk:flex-wrap">
      <div data-guide="infra-tabs" className="inline-flex">
        <Segmented<InfraTab>
          value={tab}
          onValueChange={(next) => navigate(`infra/${next}`)}
          label={t("infra.view.label")}
          options={tabOptions}
        />
      </div>
      {tab === "clusters" && (showArchivedClusters || clusters.length > activeClusters.length) ? (
        <button
          type="button"
          onClick={() => setShowArchivedClusters((value) => !value)}
          aria-pressed={showArchivedClusters}
          className={cn(
            "h-8 flex-none rounded-sm border px-2.5 text-tiny transition-colors duration-150",
            showArchivedClusters
              ? "border-brand bg-brand-solid text-on-brand"
              : "border-line bg-surface text-ink-2 hover:border-line-2 hover:text-ink",
          )}
        >
          {t("infra.cluster.showArchived")}
          <span className="ml-1 font-mono text-micro">{clusters.length - activeClusters.length}</span>
        </button>
      ) : null}
      {tab === "machines" && (showRevokedMachines || machines.length > activeMachines.length) ? (
        <button
          type="button"
          onClick={() => setShowRevokedMachines((value) => !value)}
          aria-pressed={showRevokedMachines}
          className={cn(
            "h-8 flex-none rounded-sm border px-2.5 text-tiny transition-colors duration-150",
            showRevokedMachines
              ? "border-brand bg-brand-solid text-on-brand"
              : "border-line bg-surface text-ink-2 hover:border-line-2 hover:text-ink",
          )}
        >
          {t("infra.machine.showRevoked")}
          <span className="ml-1 font-mono text-micro">{machines.length - activeMachines.length}</span>
        </button>
      ) : null}
      {fleetStatus ? <div className="flex-none desk:ml-auto">{fleetStatus}</div> : null}
    </div>
  );

  const actions =
    tab === "machines" && canConnect ? (
      <Button variant="primary" onClick={() => setConnectOpen(true)}>
        <Plug className="ic" aria-hidden="true" />
        {t("infra.connect.title")}
      </Button>
    ) : tab === "clusters" && (canAdopt || canCreateCluster) ? (
      <>
        {canAdopt ? (
          <Button onClick={() => setAdoptOpen(true)}>
            <Layers className="ic" aria-hidden="true" />
            {t("infra.cluster.adopt")}
          </Button>
        ) : null}
        {canCreateCluster ? (
          <Button variant="primary" onClick={() => setCreateOpen(true)}>
            <Plus className="ic" aria-hidden="true" />
            {t("infra.cluster.create")}
          </Button>
        ) : null}
      </>
    ) : tab === "environments" ? (
      <>
        <Button onClick={() => setCertsOpen(true)}>
          <FileKey className="ic" aria-hidden="true" />
          {t("infra.env.certificates")}
          <span className="font-mono text-micro text-ink-4">{(certificatesState.data ?? []).length}</span>
        </Button>
        {canManageEnv ? (
          <Button variant="primary" onClick={() => setCreateEnvironmentOpen(true)}>
            <Plus className="ic" aria-hidden="true" />
            {t("infra.env.create")}
          </Button>
        ) : null}
      </>
    ) : null;

  if (selectedMachine) {
    return (
      <MachineDetailPage
        machine={selectedMachine}
        agents={agents}
        nodes={nodes}
        clusters={clusters}
        updateTarget={updateTarget}
        onBack={() => navigate("infra/machines")}
        onChanged={refreshAll}
      />
    );
  }
  if (selectedCluster) {
    return (
      <ClusterDetailPage
        cluster={selectedCluster}
        clusters={clusters}
        machines={machines}
        environments={environments.map((environment) => ({ id: environment.id, name: environment.name }))}
        onBack={() => navigate("infra/clusters")}
        onChanged={refreshAll}
      />
    );
  }
  if (selectedEnvironment) {
    return (
      <EnvironmentDetailPage
        environment={selectedEnvironment}
        clusters={clusters}
        certificates={certificatesState.data ?? []}
        scopes={scopesState.data ?? []}
        ingresses={ingressesState.data ?? []}
        targets={targetsState.data ?? []}
        loading={
          environmentsState.loading || scopesState.loading || ingressesState.loading || targetsState.loading
        }
        failure={failure}
        onBack={() => navigate("infra/environments")}
        onRefresh={refreshAll}
        onOpenCertificatesChanged={refreshAll}
      />
    );
  }
  if ((tab === "machines" && id) || (tab === "clusters" && id) || (tab === "environments" && id)) {
    return (
      <PageScaffold
        wide
        header={
          <div className="mb-3">
            <BackLink label={t(`infra.${tab}.back`)} onClick={() => navigate(`infra/${tab}`)} />
          </div>
        }
      >
        {loadingByTab[tab] ? (
          <StatePanel kind="loading" title={t("common.loading")} />
        ) : failure ? (
          <InfraError failure={failure} onRetry={refreshAll} />
        ) : (
          <StatePanel kind="notFound" title={t("state.notFound.title")} body={t("state.notFound.body")} />
        )}
      </PageScaffold>
    );
  }

  return (
    <>
      <ModulePage
        search={{ value: query, onChange: setQuery, placeholder: t("infra.search") }}
        sort={{
          value: sort,
          onChange: (next) => setSortByTab((current) => ({ ...current, [tab]: next })),
          label: t("module.sort.label"),
          options: sortOptions,
        }}
        moduleKey={`infra-${tab}`}
        filters={filters}
        actions={actions}
        failure={failure}
        failureView={failureView}
        onRetry={refreshAll}
        loading={loadingByTab[tab]}
        total={totals[tab]}
        visible={visibleCounts[tab]}
        empty={{
          ...emptyByTab[tab],
          prop: tab === "machines" ? "plug" : tab === "clusters" ? "cloud" : "box",
          expression: tab === "machines" ? "happy" : "idle",
        }}
        noMatch={{
          title: t("infra.noMatch.title"),
          action: (
            <Button
              size="sm"
              onClick={() => {
                setQuery("");
                setShowRevokedMachines(false);
                setShowArchivedClusters(false);
              }}
            >
              {t("infra.noMatch.clear")}
            </Button>
          ),
        }}
        create={createByTab[tab]}
        resetKey={tab}
      >
        {tab === "machines" ? (
          <MachineTable
            machines={preparedMachines}
            agents={agents}
            nodes={nodes}
            updateTarget={updateTarget}
            onChanged={refreshAll}
          />
        ) : null}

        {tab === "clusters" ? (
          <ClusterList
            clusters={preparedClusters}
            environmentNames={new Map(environments.map((environment) => [environment.id, environment.name]))}
            onChanged={refreshInfra}
          />
        ) : null}

        {tab === "environments" ? (
          <EnvironmentList
            environments={preparedEnvironments}
            clusters={clusters}
            apps={appsState.data ?? []}
            onChanged={refreshInfra}
          />
        ) : null}
      </ModulePage>

      <ConnectMachineDialog
        open={connectOpen}
        onClose={() => setConnectOpen(false)}
        onConnected={() => {
          machinesState.reload();
          clustersState.reload();
        }}
      />

      <AdoptClusterDialog
        open={adoptOpen}
        onClose={() => setAdoptOpen(false)}
        onDone={() => {
          clustersState.reload();
          environmentsState.reload();
        }}
      />

      <CreateClusterDialog
        open={createOpen}
        onClose={() => setCreateOpen(false)}
        onStarted={() => {
          clustersState.reload();
          nodesState.reload();
        }}
        onDone={() => {
          clustersState.reload();
          nodesState.reload();
          environmentsState.reload();
          supportState.reload();
        }}
        onOpenCluster={(cluster) => {
          setCreateOpen(false);
          navigate(`infra/clusters/${cluster.id}`);
        }}
        machines={machines}
        support={supportState.data}
        supportFailure={supportState.failure}
      />

      <EnvironmentFormDialog
        open={createEnvironmentOpen}
        environment={null}
        clusters={clusters}
        onClose={() => setCreateEnvironmentOpen(false)}
        onDone={() => {
          environmentsState.reload();
        }}
      />

      <WorkspaceCertificatesDialog
        open={certsOpen}
        certificates={certificatesState.data ?? []}
        onClose={() => setCertsOpen(false)}
        onChanged={() => {
          certificatesState.reload();
          ingressesState.reload();
        }}
      />
    </>
  );
}
