import { useCallback, useEffect, useState, type ReactNode } from "react";
import { Boxes, Check, HardDrive, Layers, Network, Pin, Target, Unlink } from "lucide-react";

import { AgentAvatarStack, AgentMark } from "@/components/agents/AgentMark";
import { AppMark, targetToneOf } from "@/components/apps/shared";
import { WorkflowMark } from "@/components/automations/AutomationMark";
import { EntityAvatar } from "@/components/avatars/EntityAvatar";
import { GroupMark, ProjectMark } from "@/components/avatars/EntityMarks";
import { RuntimeLogo } from "@/components/brand/RuntimeLogo";
import { AgentCard } from "@/components/console/widgets/AgentWidget";
import { AppCard } from "@/components/console/widgets/AppWidget";
import { AutomationCard } from "@/components/console/widgets/AutomationWidget";
import {
  ClusterCard,
  EnvironmentCard,
  MachineCard,
  clusterTone,
  environmentTone,
  machineTone,
} from "@/components/console/widgets/InfraWidgets";
import { ProjectCard, WorkGroupCard } from "@/components/console/widgets/OrgWidgets";
import { OwnerMark, RunningMarks, runningAgentsOf } from "@/components/console/widgets/topicWidgetMarks";
import { TopicStatusIcon } from "@/components/projects/TopicStatusIcon";
import { StatusDot } from "@/components/ui/pill";
import { useToast } from "@/components/ui/toast";
import type { ClientConfig } from "@/lib/api";
import type { Agent, Machine, Project, WorkGroup } from "@/lib/catalog";
import { cn } from "@/lib/cn";
import type { Topic } from "@/lib/conversation";
import type { App } from "@/lib/delivery";
import { useI18n } from "@/lib/i18n";
import type { Cluster, Environment } from "@/lib/infra";
import {
  pinWidgetToConsole,
  type CardGridBlock,
  type EntityCardBlock,
  type EntityCardKind,
  type EntityCardSnapshot,
} from "@/lib/richBlocks";
import { navigate } from "@/lib/router";
import { useSession } from "@/lib/session";
import { useFormat } from "@/lib/useFormat";
import type { Workflow } from "@/lib/workflows";
import {
  fetchAppEnvironmentIndex,
  fetchEntityCollection,
  fetchTopicById,
  invalidateEntityCollection,
  type AppEnvStateIndex,
} from "./entityLoader";

interface LoadedEntity {
  kind: EntityCardKind;
  record: unknown | null;
  related: {
    apps: App[];
    clusters: Cluster[];
    environments: Environment[];
    appEnvIndex: AppEnvStateIndex | null;
    machines: Machine[];
    agents: Agent[];
    groups: WorkGroup[];
  };
}

function useEntityRecord(
  config: ClientConfig | undefined,
  kind: EntityCardKind,
  targetId: string,
  includeAppEnvIndex: boolean,
) {
  const [reloadTick, setReloadTick] = useState(0);
  const [state, setState] = useState<{ loading: boolean; loaded: LoadedEntity | null }>({
    loading: Boolean(config?.workspaceId && config?.token),
    loaded: null,
  });

  const reload = useCallback(() => {
    invalidateEntityCollection(config, kind, targetId);
    setReloadTick((n) => n + 1);
  }, [config, kind, targetId]);

  useEffect(() => {
    if (!config?.workspaceId || !config?.token || !targetId) {
      setState({ loading: false, loaded: null });
      return;
    }
    let alive = true;
    setState((prev) => ({ ...prev, loading: true }));

    const run = async () => {
      if (kind === "topic") {
        const topic = await fetchTopicById(config, targetId);
        if (!alive) return;
        setState({
          loading: false,
          loaded: {
            kind,
            record: topic,
            related: {
              apps: [],
              clusters: [],
              environments: [],
              appEnvIndex: null,
              machines: [],
              agents: [],
              groups: [],
            },
          },
        });
        return;
      }

      const [primary, extraA, extraB] = await Promise.all([
        fetchEntityCollection(config, kind),
        kind === "app" || kind === "cluster"
          ? fetchEntityCollection(config, "environment")
          : kind === "environment"
            ? fetchEntityCollection(config, "cluster")
            : kind === "agent"
              ? fetchEntityCollection(config, "machine")
              : kind === "machine"
                ? fetchEntityCollection(config, "agent")
                : kind === "project"
                  ? fetchEntityCollection(config, "app")
                  : kind === "automation"
                    ? fetchEntityCollection(config, "group")
                    : Promise.resolve([]),
        kind === "environment" ? fetchEntityCollection(config, "app") : Promise.resolve([]),
      ]);

      const environments = kind === "app" || kind === "cluster" ? (extraA as Environment[]) : [];
      const appEnvIndex =
        kind === "app" && includeAppEnvIndex
          ? await fetchAppEnvironmentIndex(config, environments)
          : null;

      if (!alive) return;
      const found = primary.find((item) => (item as { id?: string }).id === targetId) ?? null;
      setState({
        loading: false,
        loaded: {
          kind,
          record: found,
          related: {
            apps: kind === "project" ? (extraA as App[]) : kind === "environment" ? (extraB as App[]) : [],
            clusters: kind === "environment" ? (extraA as Cluster[]) : [],
            environments,
            appEnvIndex,
            machines: kind === "agent" ? (extraA as Machine[]) : [],
            agents: kind === "machine" ? (extraA as Agent[]) : [],
            groups: kind === "automation" ? (extraA as WorkGroup[]) : [],
          },
        },
      });
    };

    void run();
    return () => {
      alive = false;
    };
  }, [config?.baseUrl, config?.workspaceId, config?.token, kind, targetId, includeAppEnvIndex, reloadTick]);

  return { ...state, reload };
}

/** Single console entity card embedded inside a topic message. */
export function EntityCardBlockView({
  block,
  config,
  compactLayout = false,
}: {
  block: EntityCardBlock;
  config?: ClientConfig;
  compactLayout?: boolean;
}) {
  const effectiveSize = compactLayout ? "compact" : (block.size ?? "standard");
  return (
    <EmbeddedEntityCard
      kind={block.kind}
      targetId={block.target_id}
      size={effectiveSize}
      snapshot={block.snapshot}
      config={config}
    />
  );
}

/** Multi-card grid container replacing oversized console collection tables inside topic streams. */
export function CardGridBlockView({
  block,
  config,
  compactLayout = false,
}: {
  block: CardGridBlock;
  config?: ClientConfig;
  compactLayout?: boolean;
}) {
  const cols = compactLayout ? 1 : block.columns === 3 ? 3 : 2;
  return (
    <div className="flex flex-col gap-2">
      {block.title ? <div className="text-tiny font-semibold text-ink-2">{block.title}</div> : null}
      <div
        className={cn(
          "grid gap-2",
          cols === 1 ? "grid-cols-1" : cols === 3 ? "grid-cols-1 sm:grid-cols-3" : "grid-cols-1 sm:grid-cols-2",
        )}
      >
        {block.items.map((item, idx) => (
          <EmbeddedEntityCard
            key={`${item.kind}:${item.target_id}:${idx}`}
            kind={item.kind}
            targetId={item.target_id}
            size="compact"
            snapshot={item.snapshot}
            config={config}
          />
        ))}
      </div>
    </div>
  );
}

function EmbeddedEntityCard({
  kind,
  targetId,
  size,
  snapshot,
  config,
}: {
  kind: EntityCardKind;
  targetId: string;
  size: "compact" | "standard";
  snapshot?: EntityCardSnapshot;
  config?: ClientConfig;
}) {
  const { t } = useI18n();
  const session = useSession();
  const format = useFormat();
  const { toast } = useToast();
  const [pinned, setPinned] = useState(false);
  const { loading, loaded, reload } = useEntityRecord(config, kind, targetId, size === "standard");

  const handlePin = () => {
    const ws = config?.workspaceId ?? session.config.workspaceId ?? "";
    const uid = session.user?.id ?? "";
    if (!ws || !uid) return;
    const ok = pinWidgetToConsole(
      ws,
      uid,
      {
        kind,
        targetId,
        size: size === "compact" ? "2x1" : kind === "topic" ? "2x2" : "3x2",
      },
      t("console.zone.customDefault"),
    );
    if (ok) {
      setPinned(true);
      toast({ message: t("chat.blocks.pinned") });
    }
  };

  const canPin = Boolean((config?.workspaceId ?? session.config.workspaceId) && session.user?.id);

  if (loading && !loaded?.record) {
    return (
      <div
        className={cn(
          "console-widget-card relative overflow-hidden rounded-[18px] p-3",
          size === "compact" ? "h-[68px]" : "h-[144px]",
        )}
        aria-busy="true"
      >
        <div className="flex items-center gap-3">
          <div className="size-9 flex-none animate-pulse-soft rounded-xl bg-surface-3" />
          <div className="flex flex-1 flex-col gap-1.5">
            <div className="h-3.5 w-32 animate-pulse-soft rounded-sm bg-surface-3" />
            <div className="h-3 w-48 animate-pulse-soft rounded-sm bg-surface-3" />
          </div>
        </div>
      </div>
    );
  }

  const record = loaded?.record;
  if (!record) {
    return <FallbackEntityCard kind={kind} targetId={targetId} snapshot={snapshot} />;
  }

  let content: ReactNode = null;
  if (size === "compact") {
    content = renderCompactEntity(kind, record, loaded.related, t, format);
  } else {
    content = renderStandardEntity(kind, record, loaded.related, session, t, format, reload);
  }

  return (
    <div
      data-rich-block="entity_card"
      data-entity-kind={kind}
      className={cn(
        "console-widget-card group/rcard relative min-w-0 overflow-hidden rounded-[18px]",
        size === "compact" ? "min-h-[64px]" : "max-w-[540px]",
      )}
    >
      {content}
      {canPin ? (
        <button
          type="button"
          onClick={(event) => {
            event.stopPropagation();
            handlePin();
          }}
          aria-label={pinned ? t("chat.blocks.pinned") : t("chat.blocks.pin")}
          title={pinned ? t("chat.blocks.pinned") : t("chat.blocks.pin")}
          className={cn(
            "console-dock-glass absolute right-2 top-2 z-30 grid size-6 place-items-center rounded-full backdrop-blur-md transition-opacity duration-150 focus-visible:outline-none focus-visible:shadow-ring",
            pinned
              ? "opacity-100 text-brand-500"
              : "opacity-0 text-ink-4 hover:text-brand-500 focus-visible:opacity-100 group-hover/rcard:opacity-100 [@media(hover:none)]:opacity-90",
          )}
        >
          {pinned ? <Check className="h-3 w-3" aria-hidden="true" /> : <Pin className="h-3 w-3" aria-hidden="true" />}
        </button>
      ) : null}
    </div>
  );
}

function renderCompactEntity(
  kind: EntityCardKind,
  record: unknown,
  related: LoadedEntity["related"],
  t: ReturnType<typeof useI18n>["t"],
  format: ReturnType<typeof useFormat>,
): ReactNode {
  switch (kind) {
    case "app": {
      const app = record as App;
      const branch = app.source === "git" ? app.git?.branch ?? app.git?.commit : app.image?.platform;
      return (
        <div className="relative flex items-center gap-3 px-3.5 py-2.5">
          <a href={`#/apps/${app.id}`} className="absolute inset-0 z-0 rounded-[18px]" aria-label={app.name} />
          <EntityAvatar
            value={app.avatar}
            name={app.name}
            size={36}
            fallback={<AppMark size={36} />}
            className="pointer-events-none relative z-10"
          />
          <div className="pointer-events-none relative z-10 min-w-0 flex-1 pr-6">
            <b className="block truncate text-body font-semibold text-ink">{app.name}</b>
            <span className="mt-0.5 block truncate text-micro text-ink-3">
              {app.description || branch || t("console.apps.noEnv")}
            </span>
          </div>
        </div>
      );
    }
    case "agent": {
      const agent = record as Agent;
      const machine = related.machines.find((m) => m.id === agent.machine_id);
      const tone = !agent.enabled ? "off" : agent.runtime?.blockers?.length ? "warn" : "ok";
      return (
        <div className="relative flex items-center gap-3 px-3.5 py-2.5">
          <a href={`#/agents/${agent.id}`} className="absolute inset-0 z-0 rounded-[18px]" aria-label={agent.name} />
          <EntityAvatar
            value={agent.avatar}
            name={agent.name}
            size={36}
            fallback={<AgentMark agentId={agent.id} name={agent.name} size={36} />}
            className="pointer-events-none relative z-10"
          />
          <div className="pointer-events-none relative z-10 min-w-0 flex-1 pr-6">
            <div className="flex items-center gap-1.5">
              <b className="min-w-0 truncate text-body font-semibold text-ink">{agent.name}</b>
              <StatusDot tone={tone} />
            </div>
            <div className="mt-0.5 flex items-center gap-1 text-micro text-ink-3">
              <RuntimeLogo tool={agent.tool} className="h-3 w-3 flex-none" />
              <span className="truncate">{agent.model || machine?.name || agent.tool}</span>
            </div>
          </div>
        </div>
      );
    }
    case "topic": {
      const topic = record as Topic;
      const running = runningAgentsOf(topic, t("nav.agents"));
      return (
        <div className="relative flex flex-col justify-between gap-1.5 px-3.5 py-2.5">
          <a href={`#/topics/${topic.id}`} className="absolute inset-0 z-0 rounded-[18px]" aria-label={topic.title} />
          <div className="pointer-events-none relative z-10 flex items-center gap-2 pr-6">
            <TopicStatusIcon status={topic.status} />
            <b className="min-w-0 flex-1 truncate text-body font-semibold text-ink">{topic.title}</b>
          </div>
          <div className="pointer-events-none relative z-10 flex items-center gap-2">
            <span className="min-w-0 flex-1 truncate text-micro text-ink-3">
              {topic.last_message?.excerpt?.trim() || format.relative(topic.updated_at)}
            </span>
            {running.length > 0 ? <RunningMarks agents={running} compact /> : <OwnerMark owner={topic.owner} compact />}
          </div>
        </div>
      );
    }
    case "automation": {
      const wf = record as Workflow;
      return (
        <div className="relative flex items-center gap-3 px-3.5 py-2.5">
          <a href={`#/automations/${wf.id}`} className="absolute inset-0 z-0 rounded-[18px]" aria-label={wf.name} />
          <WorkflowMark icon={wf.icon} color={wf.color} size={36} className="pointer-events-none relative z-10" />
          <div className="pointer-events-none relative z-10 min-w-0 flex-1 pr-6">
            <div className="flex items-center gap-1.5">
              <b className="min-w-0 truncate text-body font-semibold text-ink">{wf.name}</b>
              <StatusDot tone={wf.enabled ? "ok" : "off"} />
            </div>
            <span className="mt-0.5 block truncate text-micro text-ink-3">
              {wf.next_run_at ? `${format.time(wf.next_run_at)} · ${format.relative(wf.next_run_at)}` : wf.description || t("console.automations.manual")}
            </span>
          </div>
        </div>
      );
    }
    case "machine": {
      const machine = record as Machine;
      const tone = machineTone(machine);
      return (
        <div className="relative flex items-center gap-3 px-3.5 py-2.5">
          <a href={`#/infra/machines/${machine.id}`} className="absolute inset-0 z-0 rounded-[18px]" aria-label={machine.name} />
          <span className="console-inset-tile pointer-events-none relative z-10 grid size-9 flex-none place-items-center rounded-xl text-ink-2">
            <HardDrive className="h-4 w-4" aria-hidden="true" />
          </span>
          <div className="pointer-events-none relative z-10 min-w-0 flex-1 pr-6">
            <div className="flex items-center gap-1.5">
              <b className="min-w-0 truncate text-body font-semibold text-ink">{machine.name}</b>
              <StatusDot tone={tone} />
            </div>
            <span className="mt-0.5 block truncate font-mono text-micro text-ink-4">
              {machine.os}/{machine.arch}
              {machine.daemon_version ? ` · v${machine.daemon_version}` : ""}
            </span>
          </div>
        </div>
      );
    }
    case "cluster": {
      const cluster = record as Cluster;
      const tone = clusterTone(cluster);
      const ready = cluster.ready_node_count ?? 0;
      const total = cluster.node_count ?? 0;
      return (
        <div className="relative flex items-center gap-3 px-3.5 py-2.5">
          <a href={`#/infra/clusters/${cluster.id}`} className="absolute inset-0 z-0 rounded-[18px]" aria-label={cluster.name} />
          <span className="console-inset-tile pointer-events-none relative z-10 grid size-9 flex-none place-items-center rounded-xl text-ink-2">
            <Network className="h-4 w-4" aria-hidden="true" />
          </span>
          <div className="pointer-events-none relative z-10 min-w-0 flex-1 pr-6">
            <div className="flex items-center gap-1.5">
              <b className="min-w-0 truncate text-body font-semibold text-ink">{cluster.name}</b>
              <StatusDot tone={tone} />
            </div>
            <span className="mt-0.5 block truncate font-mono text-micro text-ink-3">
              {total > 0 ? `${ready}/${total}` : cluster.state}
              {cluster.kubernetes_version ? ` · ${cluster.kubernetes_version}` : ""}
            </span>
          </div>
        </div>
      );
    }
    case "environment": {
      const env = record as Environment;
      const clustersById = new Map(related.clusters.map((c) => [c.id, c]));
      const tone = environmentTone(env, clustersById);
      return (
        <div className="relative flex items-center gap-3 px-3.5 py-2.5">
          <a href={`#/infra/environments/${env.id}`} className="absolute inset-0 z-0 rounded-[18px]" aria-label={env.name} />
          <span className="console-inset-tile pointer-events-none relative z-10 grid size-9 flex-none place-items-center rounded-xl text-ink-2">
            <Target className="h-4 w-4" aria-hidden="true" />
          </span>
          <div className="pointer-events-none relative z-10 min-w-0 flex-1 pr-6">
            <div className="flex items-center gap-1.5">
              <b className="min-w-0 truncate text-body font-semibold text-ink">{env.name}</b>
              <StatusDot tone={tone} />
            </div>
            <span className="mt-0.5 block truncate font-mono text-micro text-ink-4">
              {env.namespace || t("console.infra.clusterCount", { count: env.cluster_ids.length })}
            </span>
          </div>
        </div>
      );
    }
    case "project": {
      const project = record as Project;
      return (
        <div className="relative flex items-center gap-3 px-3.5 py-2.5">
          <a href={`#/projects/${project.id}`} className="absolute inset-0 z-0 rounded-[18px]" aria-label={project.name} />
          <EntityAvatar
            value={project.avatar}
            name={project.name}
            size={36}
            fallback={<ProjectMark id={project.id} size={36} />}
            className="pointer-events-none relative z-10"
          />
          <div className="pointer-events-none relative z-10 min-w-0 flex-1 pr-6">
            <b className="block truncate text-body font-semibold text-ink">{project.name}</b>
            <span className="mt-0.5 block truncate text-micro text-ink-4">
              {project.description || t("console.project.appCount", { count: project.apps?.length ?? 0 })}
            </span>
          </div>
        </div>
      );
    }
    case "group": {
      const group = record as WorkGroup;
      return (
        <div className="relative flex items-center gap-3 px-3.5 py-2.5">
          <a href={`#/groups/${group.id}`} className="absolute inset-0 z-0 rounded-[18px]" aria-label={group.name} />
          <EntityAvatar
            value={group.avatar}
            name={group.name}
            size={36}
            fallback={<GroupMark size={36} />}
            className="pointer-events-none relative z-10"
          />
          <div className="pointer-events-none relative z-10 min-w-0 flex-1 pr-6">
            <b className="block truncate text-body font-semibold text-ink">{group.name}</b>
            <div className="mt-1 flex items-center gap-1.5">
              {group.members.length > 0 ? (
                <AgentAvatarStack agents={group.members.slice(0, 4)} size={18} />
              ) : (
                <span className="text-micro text-ink-4">{t("groups.count", { count: 0 })}</span>
              )}
            </div>
          </div>
        </div>
      );
    }
  }
}

function renderStandardEntity(
  kind: EntityCardKind,
  record: unknown,
  related: LoadedEntity["related"],
  session: ReturnType<typeof useSession>,
  t: ReturnType<typeof useI18n>["t"],
  format: ReturnType<typeof useFormat>,
  onReload: () => void,
): ReactNode {
  switch (kind) {
    case "app": {
      const app = record as App;
      const canManage = app.owner_id === session.user?.id || session.can("app.config.save");
      const envKnown = related.appEnvIndex !== null || related.environments.length === 0;
      const perEnv = related.appEnvIndex?.get(app.id);
      const envRows = envKnown
        ? related.environments
            .filter((environment) => perEnv?.has(environment.id))
            .map((environment) => ({
              environment,
              tone: targetToneOf(perEnv?.get(environment.id) ?? []),
            }))
        : [];
      return (
        <AppCard
          app={app}
          envKnown={envKnown}
          envFailed={!envKnown}
          envRows={envRows}
          environments={related.environments}
          canManage={canManage}
          embedded
          onDeploy={() => navigate(`apps/${app.id}/deploy`)}
        />
      );
    }
    case "agent": {
      const agent = record as Agent;
      const machine = related.machines.find((m) => m.id === agent.machine_id);
      return (
        <AgentCard
          agent={agent}
          machineName={machine?.name}
          machineState={machine?.daemon_state}
          embedded
          onStartTopic={() => navigate(`agents/${agent.id}`)}
        />
      );
    }
    case "topic": {
      const topic = record as Topic;
      const running = runningAgentsOf(topic, t("nav.agents"));
      return (
        <div className="relative flex flex-col gap-2.5 p-3.5">
          <a href={`#/topics/${topic.id}`} className="absolute inset-0 z-0 rounded-[18px]" aria-label={topic.title} />
          <div className="pointer-events-none relative z-10 flex items-center gap-2 pr-6">
            <TopicStatusIcon status={topic.status} />
            <b className="min-w-0 flex-1 truncate text-body font-semibold text-ink">{topic.title}</b>
            <span className="rounded-pill bg-surface-3 px-2 py-0.5 text-micro text-ink-3">
              {t(`topic.status.${topic.status}`)}
            </span>
          </div>
          {topic.last_message?.excerpt ? (
            <p className="console-inset-tile pointer-events-none relative z-10 m-0 line-clamp-2 rounded-xl px-2.5 py-2 text-tiny text-ink-2">
              {topic.last_message.excerpt}
            </p>
          ) : null}
          <div className="pointer-events-none relative z-10 flex items-center justify-between text-micro text-ink-4">
            <div className="flex items-center gap-2">
              {running.length > 0 ? <RunningMarks agents={running} compact /> : <OwnerMark owner={topic.owner} compact />}
              <span>{t(`topic.mode.${topic.mode}`)}</span>
            </div>
            <time dateTime={topic.updated_at}>{format.relative(topic.updated_at)}</time>
          </div>
        </div>
      );
    }
    case "automation": {
      const wf = record as Workflow;
      const groupName = wf.work_group_name || related.groups.find((g) => g.id === wf.work_group_id)?.name;
      const canManage = session.can("collab.automation.manage") || wf.created_by === session.user?.id;
      return <AutomationCard workflow={wf} groupName={groupName} canManage={canManage} embedded onReload={onReload} />;
    }
    case "machine": {
      const machine = record as Machine;
      const boundAgents = related.agents.filter((a) => a.machine_id === machine.id);
      return (
        <MachineCard
          machine={machine}
          boundAgents={boundAgents}
          embedded
          onOpenTool={() => navigate(`infra/machines/${machine.id}`)}
        />
      );
    }
    case "cluster": {
      const cluster = record as Cluster;
      const envNames = new Map(related.environments.map((e) => [e.id, e.name]));
      return <ClusterCard cluster={cluster} environmentNames={envNames} embedded />;
    }
    case "environment": {
      const env = record as Environment;
      const canDeploy = session.can("app.release.deploy") || session.can("app.config.save");
      return (
        <EnvironmentCard
          environment={env}
          clusters={related.clusters}
          apps={related.apps}
          canDeploy={canDeploy}
          embedded
          onDeploy={(app) => navigate(`apps/${app.id}/deploy`)}
        />
      );
    }
    case "project": {
      const project = record as Project;
      const appsById = new Map(related.apps.map((a) => [a.id, a]));
      return (
        <ProjectCard
          project={project}
          topics={project.topics ?? []}
          appsById={appsById}
          embedded
          onNewTopic={() => navigate(`projects/${project.id}`)}
        />
      );
    }
    case "group": {
      const group = record as WorkGroup;
      return (
        <WorkGroupCard
          group={group}
          updated={format.relative(group.updated_at)}
          embedded
          onNewTopic={() => navigate(`groups/${group.id}`)}
        />
      );
    }
  }
}

function FallbackEntityCard({
  kind,
  targetId,
  snapshot,
}: {
  kind: EntityCardKind;
  targetId: string;
  snapshot?: EntityCardSnapshot;
}) {
  const { t } = useI18n();
  const title = snapshot?.title || `${kind}:${targetId.slice(0, 8)}`;
  return (
    <div className="console-widget-card flex items-center gap-3 rounded-[18px] px-3.5 py-2.5 text-ink-3">
      <span className="console-inset-tile grid size-9 flex-none place-items-center rounded-xl text-ink-4">
        {snapshot?.title ? <Boxes className="h-4 w-4" aria-hidden="true" /> : <Unlink className="h-4 w-4" aria-hidden="true" />}
      </span>
      <div className="min-w-0 flex-1">
        <div className="flex items-center gap-2">
          <b className="truncate text-body font-semibold text-ink-2">{title}</b>
          {snapshot?.status ? (
            <span className="rounded-pill bg-surface-3 px-2 py-0.5 font-mono text-micro text-ink-3">{snapshot.status}</span>
          ) : null}
        </div>
        <div className="truncate text-micro text-ink-4">
          {snapshot?.subtitle || snapshot?.meta || t("chat.blocks.unavailable")}
        </div>
      </div>
      <Layers className="h-3.5 w-3.5 flex-none text-ink-4/70" aria-hidden="true" />
    </div>
  );
}
