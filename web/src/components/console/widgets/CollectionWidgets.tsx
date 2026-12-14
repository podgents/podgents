import { useState, type DragEvent } from "react";
import { Bot, HardDrive, Layers, MessageSquare, MessageSquarePlus, Network, Package, Play, Plus, RefreshCw, Server, Sparkles } from "lucide-react";

import { AgentMark } from "@/components/agents/AgentMark";
import { AppMark, targetToneOf, worstTone, type AppHealthTone } from "@/components/apps/shared";
import { WorkflowMark } from "@/components/automations/AutomationMark";
import { EntityAvatar } from "@/components/avatars/EntityAvatar";
import { RuntimeLogo } from "@/components/brand/RuntimeLogo";
import { useConsoleData } from "@/components/console/ConsoleDataContext";
import { AppDeployTrigger } from "@/components/console/widgets/AppWidget";
import { clusterTone, environmentTone, machineTone, type InfraTone } from "@/components/console/widgets/InfraWidgets";
import {
  InlineTopicReply,
  OwnerMark,
  RunningMarks,
  TOPIC_STATUSES,
  TopicStatusTrigger,
  UnreadDot,
  runningAgentsOf,
} from "@/components/console/widgets/TopicWidget";
import { TopicStatusIcon } from "@/components/projects/TopicStatusIcon";
import { MosaicSpinner } from "@/components/gent/MosaicSpinner";
import { StatusDot } from "@/components/ui/pill";
import { Switch } from "@/components/ui/switch";
import { useToast } from "@/components/ui/toast";
import { useBelow } from "@/hooks/use-mobile";
import { agentUsable } from "@/lib/catalog";
import { cn } from "@/lib/cn";
import type { WidgetOptions, WidgetSize } from "@/lib/console";
import { updateTopic, type Topic, type TopicStatus } from "@/lib/conversation";
import { ApiFailure } from "@/lib/errors";
import { useI18n } from "@/lib/i18n";
import { nodeCountsCurrent, reconnectCluster, type Cluster } from "@/lib/infra";
import { useSession } from "@/lib/session";
import { useFormat } from "@/lib/useFormat";
import { runWorkflow, updateWorkflow, type Workflow } from "@/lib/workflows";
import { useUnread } from "@/providers/unread";

const TONE_PRIORITY: Record<AppHealthTone, number> = { err: 4, run: 3, warn: 2, ok: 1, off: 0 };

/** Large selectable Topics collection widget (list or 5-column borderless tonal board). */
export function TopicsCollectionWidget({
  size,
  options,
  onPatchOptions,
}: {
  size: WidgetSize;
  options?: WidgetOptions;
  onPatchOptions: (patch: Partial<WidgetOptions>) => void;
}) {
  const { t } = useI18n();
  const session = useSession();
  const format = useFormat();
  const { toast } = useToast();
  const unread = useUnread();
  const narrow = useBelow(760);
  const { topics, topicsState, refreshThreads, openNewTopic } = useConsoleData();
  const [overrides, setOverrides] = useState<Record<string, TopicStatus>>({});
  const [busyId, setBusyId] = useState<string | null>(null);
  const [drag, setDrag] = useState<{ id: string; status: TopicStatus } | null>(null);
  const [dropTarget, setDropTarget] = useState<TopicStatus | null>(null);

  const filter = options?.filter ?? "all";
  const view = options?.view ?? (size === "6x4" ? "board" : "list");
  const showBoard = view === "board" && size === "6x4" && !narrow;
  const userId = session.user?.id ?? "";

  const effectiveStatus = (topic: Topic): TopicStatus => overrides[topic.id] ?? topic.status;
  const isMine = (topic: Topic) =>
    topic.created_by === userId ||
    topic.owner.id === userId ||
    topic.participants.some((participant) => participant.kind === "user" && participant.id === userId);

  const filtered = topics
    .filter((topic) => !topic.archived_at)
    .filter((topic) => {
      if (filter === "mine") return isMine(topic);
      if (filter === "public") return topic.visibility === "public" && !isMine(topic);
      if (filter === "unread") return unread.isUnread(topic.id, topic.watermark);
      return true;
    })
    .sort((left, right) => {
      const pinned = Number(Boolean(right.pinned_at)) - Number(Boolean(left.pinned_at));
      if (pinned !== 0) return pinned;
      return Date.parse(right.updated_at) - Date.parse(left.updated_at);
    });

  const changeStatus = async (topic: Topic, status: TopicStatus) => {
    if (busyId || effectiveStatus(topic) === status) return;
    setBusyId(topic.id);
    setOverrides((current) => ({ ...current, [topic.id]: status }));
    try {
      await updateTopic(session.config, topic.id, { status });
      topicsState.reload();
    } catch (error) {
      setOverrides((current) => {
        const next = { ...current };
        delete next[topic.id];
        return next;
      });
      const failure = error instanceof ApiFailure ? error : null;
      toast({ message: failure ? t(failure.messageKey) || failure.code : t("console.topics.statusFailed"), tone: "error" });
    } finally {
      setBusyId(null);
    }
  };

  const onSent = () => {
    topicsState.reload();
    refreshThreads();
  };

  const dropOn = (event: DragEvent<HTMLElement>, status: TopicStatus) => {
    event.preventDefault();
    const id = event.dataTransfer.getData("text/plain") || drag?.id;
    setDropTarget(null);
    setDrag(null);
    if (!id) return;
    const topic = topics.find((item) => item.id === id);
    if (topic) void changeStatus(topic, status);
  };

  return (
    <div className="flex h-full min-h-0 flex-col p-3.5">
      <header className="flex flex-none flex-wrap items-center gap-x-2 gap-y-1.5 pb-2.5 pr-8 desk:pr-12">
        <MessageSquare className="h-3.5 w-3.5 flex-none text-brand-500" aria-hidden="true" />
        <a href="#/topics" className="truncate text-body font-semibold text-ink hover:text-brand-500">
          {t("console.module.topics")}
        </a>
        <span className="console-inset-tile rounded-pill px-1.5 py-0.5 font-mono text-[10px] tabular-nums text-ink-4">
          {filtered.length}
        </span>
        <div className="ml-auto flex max-w-full items-center gap-1">
          <div className="console-inset-tile strip-scroll flex max-w-full items-center gap-0.5 overflow-x-auto rounded-pill p-0.5">
            {(["all", "mine", "unread"] as const).map((item) => (
              <button
                key={item}
                type="button"
                onClick={() => onPatchOptions({ filter: item })}
                className={cn(
                  "h-5 rounded-pill px-2 text-[11px] font-medium transition-colors duration-150",
                  filter === item ? "bg-brand-solid text-on-brand" : "text-ink-3 hover:text-ink",
                )}
              >
                {t(`console.filter.${item}`)}
              </button>
            ))}
          </div>
          <button
            type="button"
            aria-label={t("topics.new")}
            title={t("topics.new")}
            onClick={() => openNewTopic()}
            className="console-action-pill grid size-6 place-items-center rounded-full focus-visible:outline-none focus-visible:shadow-ring"
          >
            <Plus className="h-3.5 w-3.5" aria-hidden="true" />
          </button>
        </div>
      </header>

      <div className={cn("min-h-0 flex-1", showBoard ? "overflow-hidden" : "console-board-scroll overflow-y-auto")}>
        {filtered.length === 0 ? (
          <div className="grid h-full place-items-center text-tiny text-ink-4">{t("console.topics.empty")}</div>
        ) : showBoard ? (
          <div className="grid h-full grid-cols-5 gap-2">
            {TOPIC_STATUSES.map((entry) => {
              const laneTopics = filtered.filter((topic) => effectiveStatus(topic) === entry.status);
              const dropping = drag !== null && dropTarget === entry.status && drag.status !== entry.status;
              return (
                <section
                  key={entry.status}
                  className={cn(
                    "console-topic-lane flex h-full min-h-0 min-w-0 flex-col overflow-hidden rounded-2xl p-2",
                    dropping && "ring-2 ring-brand-400",
                  )}
                  onDragOver={(event) => {
                    event.preventDefault();
                    event.dataTransfer.dropEffect = "move";
                    setDropTarget(entry.status);
                  }}
                  onDragLeave={(event) => {
                    if (event.currentTarget.contains(event.relatedTarget as Node | null)) return;
                    setDropTarget((current) => (current === entry.status ? null : current));
                  }}
                  onDrop={(event) => dropOn(event, entry.status)}
                >
                  <div className="flex flex-none items-center gap-1.5 px-1 pb-2">
                    <TopicStatusIcon status={entry.status} />
                    <span className="min-w-0 flex-1 truncate text-micro font-semibold text-ink-2">
                      {t(`topic.status.${entry.status}`)}
                    </span>
                    <span className="font-mono text-[10px] tabular-nums text-ink-4">{laneTopics.length}</span>
                  </div>
                  <div className="console-board-scroll flex min-h-0 flex-1 flex-col gap-1.5 overflow-y-auto">
                    {laneTopics.map((topic) => {
                      const running = runningAgentsOf(topic, t("nav.agents"));
                      return (
                        <article
                          key={topic.id}
                          draggable
                          onDragStart={(event) => {
                            event.dataTransfer.effectAllowed = "move";
                            event.dataTransfer.setData("text/plain", topic.id);
                            setDrag({ id: topic.id, status: entry.status });
                          }}
                          onDragEnd={() => setDrag(null)}
                          className="console-inset-tile console-inset-tile-interactive group/row relative flex min-w-0 flex-col gap-1.5 rounded-xl p-2.5"
                        >
                          <a href={`#/topics/${topic.id}`} className="absolute inset-0 z-0 rounded-xl" aria-label={topic.title} />
                          <div className="pointer-events-none relative z-10 flex items-center gap-1">
                            {unread.isUnread(topic.id, topic.watermark) ? <UnreadDot /> : null}
                            <b className="line-clamp-2 min-w-0 flex-1 text-tiny font-semibold leading-snug text-ink">
                              {topic.title}
                            </b>
                          </div>
                          {topic.last_message?.excerpt ? (
                            <p className="pointer-events-none relative z-10 m-0 truncate text-micro text-ink-3">
                              {topic.last_message.excerpt}
                            </p>
                          ) : null}
                          <div className="pointer-events-none relative z-10 flex items-center gap-1 pt-0.5 text-micro">
                            <OwnerMark owner={topic.owner} compact />
                            {running.length > 0 ? <RunningMarks agents={running} compact /> : null}
                            <time className="ml-auto text-[10px] text-ink-4">{format.relative(topic.updated_at)}</time>
                          </div>
                        </article>
                      );
                    })}
                  </div>
                </section>
              );
            })}
          </div>
        ) : (
          <div className="flex flex-col gap-1.5">
            {filtered.slice(0, 12).map((topic) => {
              const status = effectiveStatus(topic);
              const running = runningAgentsOf(topic, t("nav.agents"));
              return (
                <article
                  key={topic.id}
                  className="console-inset-tile console-inset-tile-interactive group/row relative flex min-w-0 flex-col gap-1 rounded-2xl px-3 py-2"
                >
                  <a href={`#/topics/${topic.id}`} className="absolute inset-0 z-0 rounded-2xl" aria-label={topic.title} />
                  <div className="pointer-events-none relative z-10 flex items-center gap-2">
                    <div className="pointer-events-auto relative z-20 flex-none">
                      <TopicStatusTrigger
                        topic={topic}
                        status={status}
                        disabled={Boolean(busyId)}
                        onChangeStatus={(next) => void changeStatus(topic, next)}
                      />
                    </div>
                    {unread.isUnread(topic.id, topic.watermark) ? <UnreadDot /> : null}
                    <b className="min-w-0 flex-1 truncate text-small font-semibold text-ink">{topic.title}</b>
                    {running.length > 0 ? <RunningMarks agents={running} compact /> : <OwnerMark owner={topic.owner} compact />}
                    <time className="flex-none text-micro text-ink-4">{format.relative(topic.updated_at)}</time>
                  </div>
                  <div className="pointer-events-none relative z-10 flex items-center gap-2 pl-8">
                    <span className="min-w-0 flex-1 truncate text-micro text-ink-3">
                      {topic.last_message?.excerpt?.trim() || t("console.topics.noMessage")}
                    </span>
                  </div>
                  <div className="pointer-events-none relative z-20 max-h-0 overflow-hidden pl-8 opacity-0 transition-[max-height,opacity] duration-200 focus-within:pointer-events-auto focus-within:max-h-8 focus-within:opacity-100 group-hover/row:pointer-events-auto group-hover/row:max-h-8 group-hover/row:opacity-100 [@media(hover:none)]:pointer-events-auto [@media(hover:none)]:max-h-8 [@media(hover:none)]:opacity-100">
                    <InlineTopicReply topic={topic} onSent={onSent} />
                  </div>
                </article>
              );
            })}
          </div>
        )}
      </div>
    </div>
  );
}

/** Large selectable Apps collection widget with inline deploy triggers. */
export function AppsCollectionWidget({
  options,
  onPatchOptions,
}: {
  options?: WidgetOptions;
  onPatchOptions: (patch: Partial<WidgetOptions>) => void;
}) {
  const { t } = useI18n();
  const session = useSession();
  const { apps, environments, envIndex, openDeploy } = useConsoleData();
  const filter = options?.filter ?? "all";
  const envKnown = Boolean(envIndex.data) || environments.length === 0;

  const rowsOf = (appId: string) => {
    const perEnv = envIndex.data?.byApp.get(appId);
    return environments
      .filter((environment) => perEnv?.has(environment.id))
      .map((environment) => ({
        environment,
        tone: targetToneOf(perEnv?.get(environment.id)?.states ?? []),
      }));
  };

  const toneOf = (appId: string): AppHealthTone | null =>
    envKnown ? worstTone(rowsOf(appId).map((row) => row.tone)) : null;

  const filtered = apps
    .filter((app) => {
      const tone = toneOf(app.id);
      if (filter === "attention") return tone === "err" || tone === "warn";
      if (filter === "healthy") return tone === "ok";
      return true;
    })
    .sort((left, right) => {
      const leftTone = toneOf(left.id);
      const rightTone = toneOf(right.id);
      const byTone = (rightTone ? TONE_PRIORITY[rightTone] : -1) - (leftTone ? TONE_PRIORITY[leftTone] : -1);
      return byTone !== 0 ? byTone : Date.parse(right.updated_at) - Date.parse(left.updated_at);
    });

  return (
    <div className="flex h-full min-h-0 flex-col p-3.5">
      <header className="flex flex-none flex-wrap items-center gap-x-2 gap-y-1.5 pb-2.5 pr-8 desk:pr-12">
        <Package className="h-3.5 w-3.5 flex-none text-brand-500" aria-hidden="true" />
        <a href="#/apps" className="truncate text-body font-semibold text-ink hover:text-brand-500">
          {t("console.module.apps")}
        </a>
        <span className="console-inset-tile rounded-pill px-1.5 py-0.5 font-mono text-[10px] tabular-nums text-ink-4">
          {filtered.length}
        </span>
        <div className="console-inset-tile strip-scroll ml-auto flex max-w-full items-center gap-0.5 overflow-x-auto rounded-pill p-0.5">
          {(["all", "attention", "healthy"] as const).map((item) => (
            <button
              key={item}
              type="button"
              onClick={() => onPatchOptions({ filter: item })}
              className={cn(
                "h-5 rounded-pill px-2 text-[11px] font-medium transition-colors duration-150",
                filter === item ? "bg-brand-solid text-on-brand" : "text-ink-3 hover:text-ink",
              )}
            >
              {t(`console.filter.${item}`)}
            </button>
          ))}
        </div>
      </header>

      <div className="console-board-scroll flex min-h-0 flex-1 flex-col gap-1.5 overflow-y-auto">
        {filtered.length === 0 ? (
          <div className="grid h-full place-items-center text-tiny text-ink-4">{t("console.apps.empty")}</div>
        ) : (
          filtered.map((app) => {
            const envRows = rowsOf(app.id);
            const tone = toneOf(app.id);
            const canManage = app.owner_id === session.user?.id || session.can("app.config.save");
            return (
              <div
                key={app.id}
                className="console-inset-tile console-inset-tile-interactive relative flex min-w-0 items-center gap-2.5 rounded-2xl px-3 py-2"
              >
                <a href={`#/apps/${app.id}`} className="absolute inset-0 z-0 rounded-2xl" aria-label={app.name} />
                <EntityAvatar value={app.avatar} name={app.name} size={30} fallback={<AppMark size={30} />} className="pointer-events-none relative z-10" />
                <div className="pointer-events-none relative z-10 min-w-0 flex-1">
                  <div className="flex items-center gap-1.5">
                    <b className="min-w-0 truncate text-small font-semibold text-ink">{app.name}</b>
                    {tone ? <StatusDot tone={tone === "off" ? "off" : tone} /> : null}
                  </div>
                  <div className="truncate text-micro text-ink-4">
                    {envRows.length > 0 ? envRows.map((row) => row.environment.name).join(" · ") : t("console.apps.noEnv")}
                  </div>
                </div>
                <div className="pointer-events-auto relative z-20 flex-none">
                  <AppDeployTrigger
                    app={app}
                    canManage={canManage}
                    environments={environments}
                    envRows={envRows}
                    compact
                    onDeploy={(environment) => openDeploy(app, environment)}
                  />
                </div>
              </div>
            );
          })
        )}
      </div>
    </div>
  );
}

/** Large selectable Automations collection widget with inline toggle and run buttons. */
export function AutomationsCollectionWidget({
  options,
  onPatchOptions,
}: {
  options?: WidgetOptions;
  onPatchOptions: (patch: Partial<WidgetOptions>) => void;
}) {
  const { t } = useI18n();
  const session = useSession();
  const format = useFormat();
  const { toast } = useToast();
  const { workflows, workflowsState } = useConsoleData();
  const [busyId, setBusyId] = useState<string | null>(null);
  const filter = options?.filter ?? "all";

  const filtered = workflows
    .filter((workflow) => !workflow.archived_at)
    .filter((workflow) => {
      if (filter === "enabled") return workflow.enabled;
      if (filter === "scheduled") return workflow.trigger.kind === "schedule";
      return true;
    });

  const run = async (workflow: Workflow) => {
    if (busyId) return;
    setBusyId(workflow.id);
    try {
      await runWorkflow(session.config, session.config.workspaceId ?? "", workflow.id);
      toast({ message: t("console.automations.queued") });
      workflowsState.reload();
    } catch (error) {
      const failure = error instanceof ApiFailure ? error : null;
      toast({ message: failure ? t(failure.messageKey) || failure.code : t("console.automations.runFailed"), tone: "error" });
    } finally {
      setBusyId(null);
    }
  };

  const toggle = async (workflow: Workflow, enabled: boolean) => {
    if (busyId) return;
    setBusyId(workflow.id);
    try {
      await updateWorkflow(
        session.config,
        session.config.workspaceId ?? "",
        workflow.id,
        {
          work_group_id: workflow.work_group_id ?? "",
          name: workflow.name,
          description: workflow.description,
          icon: workflow.icon,
          color: workflow.color,
          enabled,
          trigger: workflow.trigger,
          steps: workflow.steps,
        },
        workflow.version,
      );
      workflowsState.reload();
    } catch (error) {
      const failure = error instanceof ApiFailure ? error : null;
      toast({ message: failure ? t(failure.messageKey) || failure.code : t("console.automations.toggleFailed"), tone: "error" });
    } finally {
      setBusyId(null);
    }
  };

  return (
    <div className="flex h-full min-h-0 flex-col p-3.5">
      <header className="flex flex-none flex-wrap items-center gap-x-2 gap-y-1.5 pb-2.5 pr-8 desk:pr-12">
        <Sparkles className="h-3.5 w-3.5 flex-none text-brand-500" aria-hidden="true" />
        <a href="#/automations" className="truncate text-body font-semibold text-ink hover:text-brand-500">
          {t("console.module.automations")}
        </a>
        <span className="console-inset-tile rounded-pill px-1.5 py-0.5 font-mono text-[10px] tabular-nums text-ink-4">
          {filtered.length}
        </span>
        <div className="console-inset-tile strip-scroll ml-auto flex max-w-full items-center gap-0.5 overflow-x-auto rounded-pill p-0.5">
          {(["all", "enabled", "scheduled"] as const).map((item) => (
            <button
              key={item}
              type="button"
              onClick={() => onPatchOptions({ filter: item })}
              className={cn(
                "h-5 rounded-pill px-2 text-[11px] font-medium transition-colors duration-150",
                filter === item ? "bg-brand-solid text-on-brand" : "text-ink-3 hover:text-ink",
              )}
            >
              {t(`console.filter.${item}`)}
            </button>
          ))}
        </div>
      </header>

      <div className="console-board-scroll flex min-h-0 flex-1 flex-col gap-1.5 overflow-y-auto">
        {filtered.length === 0 ? (
          <div className="grid h-full place-items-center text-tiny text-ink-4">{t("console.automations.empty")}</div>
        ) : (
          filtered.map((workflow) => {
            const canRun = session.can("collab.automation.manage") || workflow.created_by === session.user?.id;
            return (
              <div
                key={workflow.id}
                className="console-inset-tile console-inset-tile-interactive relative flex min-w-0 items-center gap-2.5 rounded-2xl px-3 py-2"
              >
                <a href={`#/automations/${workflow.id}`} className="absolute inset-0 z-0 rounded-2xl" aria-label={workflow.name} />
                <WorkflowMark icon={workflow.icon} color={workflow.color} size={30} className="pointer-events-none relative z-10" />
                <div className="pointer-events-none relative z-10 min-w-0 flex-1">
                  <b className="block truncate text-small font-semibold text-ink">{workflow.name}</b>
                  <span className="block truncate text-micro text-ink-4">
                    {workflow.next_run_at ? `${format.time(workflow.next_run_at)} · ${format.relative(workflow.next_run_at)}` : t("console.automations.manual")}
                  </span>
                </div>
                {canRun ? (
                  <div className="pointer-events-auto relative z-20 flex flex-none items-center gap-1.5">
                    <Switch
                      checked={workflow.enabled}
                      disabled={Boolean(busyId)}
                      aria-label={t("console.automations.toggle", {
                        name: workflow.name,
                        state: t(workflow.enabled ? "console.automations.disable" : "console.automations.enable"),
                      })}
                      onCheckedChange={(checked) => void toggle(workflow, checked)}
                    />
                    <button
                      type="button"
                      aria-label={t("console.automations.run")}
                      title={t("console.automations.run")}
                      disabled={Boolean(busyId)}
                      onClick={() => void run(workflow)}
                      className="console-action-pill grid size-7 place-items-center rounded-full focus-visible:outline-none focus-visible:shadow-ring"
                    >
                      {busyId === workflow.id ? <MosaicSpinner size={12} /> : <Play className="h-3 w-3 fill-current" aria-hidden="true" />}
                    </button>
                  </div>
                ) : null}
              </div>
            );
          })
        )}
      </div>
    </div>
  );
}

/** Large selectable Infrastructure collection widget covering machines, clusters and environments. */
export function InfraCollectionWidget({
  options,
  onPatchOptions,
}: {
  options?: WidgetOptions;
  onPatchOptions: (patch: Partial<WidgetOptions>) => void;
}) {
  const { t } = useI18n();
  const session = useSession();
  const { toast } = useToast();
  const { machines, clusters, environments, clustersById, clustersState, environmentsState } = useConsoleData();
  const [reconnecting, setReconnecting] = useState<string | null>(null);
  const filter = options?.filter ?? "all";

  const activeMachines = machines.filter((machine) => !machine.registrations?.some((r) => r.state === "revoked"));
  const activeClusters = clusters.filter((cluster) => cluster.state !== "detached" && cluster.state !== "destroyed");

  const reconnect = async (cluster: Cluster) => {
    if (reconnecting) return;
    setReconnecting(cluster.id);
    try {
      await reconnectCluster(session.config, session.config.workspaceId ?? "", cluster.id);
      toast({ message: t("console.infra.reconnected", { name: cluster.name }) });
      clustersState.reload();
      environmentsState.reload();
    } catch (error) {
      const failure = error instanceof ApiFailure ? error : null;
      toast({ message: failure ? t(failure.messageKey) || failure.code : t("console.infra.reconnectFailed"), tone: "error" });
    } finally {
      setReconnecting(null);
    }
  };

  type Row = {
    key: string;
    kind: "machines" | "clusters" | "environments";
    href: string;
    name: string;
    detail: string;
    tone: InfraTone;
    cluster?: Cluster;
  };

  const rows: Row[] = [
    ...activeMachines.map((machine) => ({
      key: `m:${machine.id}`,
      kind: "machines" as const,
      href: `#/infra/machines/${machine.id}`,
      name: machine.name,
      detail: `${machine.os}/${machine.arch}${machine.daemon_version ? ` · v${machine.daemon_version}` : ""}`,
      tone: machineTone(machine),
    })),
    ...activeClusters.map((cluster) => ({
      key: `c:${cluster.id}`,
      kind: "clusters" as const,
      href: `#/infra/clusters/${cluster.id}`,
      name: cluster.name,
      detail: [
        nodeCountsCurrent(cluster)
          ? t("console.infra.nodesReady", { ready: cluster.ready_node_count ?? 0, total: cluster.node_count ?? 0 })
          : "—",
        cluster.kubernetes_version,
      ]
        .filter(Boolean)
        .join(" · "),
      tone: clusterTone(cluster),
      cluster,
    })),
    ...environments.map((environment) => ({
      key: `e:${environment.id}`,
      kind: "environments" as const,
      href: `#/infra/environments/${environment.id}`,
      name: environment.name,
      detail: t("console.infra.clusterCount", { count: environment.cluster_ids.length }),
      tone: environmentTone(environment, clustersById),
    })),
  ].filter((row) => filter === "all" || row.kind === filter);

  return (
    <div className="flex h-full min-h-0 flex-col p-3.5">
      <header className="flex flex-none flex-wrap items-center gap-x-2 gap-y-1.5 pb-2.5 pr-8 desk:pr-12">
        <Server className="h-3.5 w-3.5 flex-none text-brand-500" aria-hidden="true" />
        <a href="#/infra" className="truncate text-body font-semibold text-ink hover:text-brand-500">
          {t("console.module.infra")}
        </a>
        <span className="console-inset-tile rounded-pill px-1.5 py-0.5 font-mono text-[10px] tabular-nums text-ink-4">
          {rows.length}
        </span>
        <div className="console-inset-tile strip-scroll ml-auto flex max-w-full items-center gap-0.5 overflow-x-auto rounded-pill p-0.5">
          {(["all", "machines", "clusters", "environments"] as const).map((item) => (
            <button
              key={item}
              type="button"
              onClick={() => onPatchOptions({ filter: item })}
              className={cn(
                "h-5 rounded-pill px-2 text-[11px] font-medium transition-colors duration-150",
                filter === item ? "bg-brand-solid text-on-brand" : "text-ink-3 hover:text-ink",
              )}
            >
              {t(`console.filter.${item}`)}
            </button>
          ))}
        </div>
      </header>

      <div className="console-board-scroll flex min-h-0 flex-1 flex-col gap-1.5 overflow-y-auto">
        {rows.length === 0 ? (
          <div className="grid h-full place-items-center text-tiny text-ink-4">{t("console.infra.empty")}</div>
        ) : (
          rows.map((row) => (
            <div
              key={row.key}
              className="console-inset-tile console-inset-tile-interactive relative flex min-w-0 items-center gap-2.5 rounded-2xl px-2.5 py-2"
            >
              <a href={row.href} className="absolute inset-0 z-0 rounded-2xl" aria-label={row.name} />
              <span className="pointer-events-none relative z-10 grid size-7 flex-none place-items-center rounded-lg bg-surface text-ink-2">
                {row.kind === "machines" ? (
                  <HardDrive className="h-3.5 w-3.5" />
                ) : row.kind === "clusters" ? (
                  <Network className="h-3.5 w-3.5" />
                ) : (
                  <Layers className="h-3.5 w-3.5" />
                )}
              </span>
              <span className="pointer-events-none relative z-10 min-w-0 flex-1">
                <b className="block truncate text-tiny font-semibold text-ink">{row.name}</b>
                <span className="block truncate font-mono text-micro text-ink-4">{row.detail}</span>
              </span>
              <StatusDot tone={row.tone} className="pointer-events-none relative z-10" />
              {row.cluster && session.can("infra.cluster.adopt") && (row.tone === "warn" || row.tone === "err") ? (
                <button
                  type="button"
                  className="console-action-pill pointer-events-auto relative z-20 grid size-7 flex-none place-items-center rounded-full focus-visible:outline-none focus-visible:shadow-ring"
                  aria-label={t("console.infra.reconnect", { name: row.cluster.name })}
                  disabled={Boolean(reconnecting)}
                  onClick={() => row.cluster && void reconnect(row.cluster)}
                >
                  <RefreshCw className={cn("h-3.5 w-3.5", reconnecting === row.cluster.id && "animate-spin")} aria-hidden="true" />
                </button>
              ) : null}
            </div>
          ))
        )}
      </div>
    </div>
  );
}

/** Large selectable Agents collection widget with live running indicators and quick chat launch. */
export function AgentsCollectionWidget() {
  const { t } = useI18n();
  const { agents, runningTopicsByAgentId, openNewTopic } = useConsoleData();
  const activeAgents = agents.filter((agent) => !agent.archived_at);

  return (
    <div className="flex h-full min-h-0 flex-col p-3.5">
      <header className="flex flex-none items-center gap-2 pb-2.5 pr-12">
        <Bot className="h-3.5 w-3.5 flex-none text-brand-500" aria-hidden="true" />
        <a href="#/agents" className="truncate text-body font-semibold text-ink hover:text-brand-500">
          {t("nav.agents")}
        </a>
        <span className="console-inset-tile rounded-pill px-1.5 py-0.5 font-mono text-[10px] tabular-nums text-ink-4">
          {activeAgents.length}
        </span>
      </header>

      <div className="console-board-scroll grid min-h-0 flex-1 grid-cols-1 content-start gap-2 overflow-y-auto desk:grid-cols-2">
        {activeAgents.length === 0 ? (
          <div className="col-span-2 grid h-full place-items-center text-tiny text-ink-4">{t("console.agent.empty")}</div>
        ) : (
          activeAgents.map((agent) => {
            const running = (runningTopicsByAgentId.get(agent.id)?.length ?? 0) > 0;
            const canStartTopic = agentUsable(agent);
            return (
              <div
                key={agent.id}
                className="console-inset-tile console-inset-tile-interactive relative flex min-w-0 items-center gap-2 rounded-2xl p-2.5"
              >
                <a href={`#/agents/${agent.id}`} className="absolute inset-0 z-0 rounded-2xl" aria-label={agent.name} />
                <EntityAvatar
                  value={agent.avatar}
                  name={agent.name}
                  size={30}
                  fallback={<AgentMark agentId={agent.id} name={agent.name} size={30} expression={running ? "working" : "idle"} />}
                  className="pointer-events-none relative z-10"
                />
                <div className="pointer-events-none relative z-10 min-w-0 flex-1">
                  <div className="flex items-center gap-1">
                    <b className="min-w-0 truncate text-tiny font-semibold text-ink">{agent.name}</b>
                    <StatusDot tone={running ? "run" : agent.enabled ? "ok" : "off"} />
                  </div>
                  <div className="flex items-center gap-1 text-micro text-ink-4">
                    <RuntimeLogo tool={agent.tool} className="h-3 w-3 flex-none" />
                    <span className="truncate">{agent.model || agent.tool}</span>
                  </div>
                </div>
                {canStartTopic ? (
                  <button
                    type="button"
                    className="console-action-pill pointer-events-auto relative z-20 grid size-7 flex-none place-items-center rounded-full focus-visible:outline-none focus-visible:shadow-ring"
                    aria-label={t("console.agent.startTopic", { name: agent.name })}
                    onClick={() => openNewTopic({ agentId: agent.id })}
                  >
                    <MessageSquarePlus className="h-3.5 w-3.5" aria-hidden="true" />
                  </button>
                ) : null}
              </div>
            );
          })
        )}
      </div>
    </div>
  );
}
