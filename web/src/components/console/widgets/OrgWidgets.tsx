import { ArchiveRestore, Boxes, Copy, Pencil, Plus } from "lucide-react";

import { AgentAvatarStack, AgentMark } from "@/components/agents/AgentMark";
import { EntityAvatar } from "@/components/avatars/EntityAvatar";
import { GroupMark, ProjectMark } from "@/components/avatars/EntityMarks";
import { useConsoleData } from "@/components/console/ConsoleDataContext";
import { ResponsibleAgentCardPill } from "@/components/ops/ResponsibleAgentControl";
import { ProjectAppMonogram } from "@/components/projects/ProjectAppMonogram";
import { TopicStatusIcon } from "@/components/projects/TopicStatusIcon";
import { ModuleCard } from "@/components/shell/ModulePage";
import { Button } from "@/components/ui/button";
import { EntityLink } from "@/components/ui/entity-link";
import { Pill, StatusDot } from "@/components/ui/pill";
import { canManageProject, type Project, type ProjectTopic, type WorkGroup } from "@/lib/catalog";
import type { WidgetSize } from "@/lib/console";
import type { App } from "@/lib/delivery";
import type { OpsAssignment } from "@/lib/ops";
import { cn } from "@/lib/cn";
import { useI18n } from "@/lib/i18n";
import { useOptionalSession } from "@/lib/session";
import { useFormat } from "@/lib/useFormat";

/**
 * Shared tactile new-topic trigger for a project card, row or widget.
 */
export function ProjectTopicTrigger({
  projectName,
  compact = false,
  onNewTopic,
}: {
  projectName: string;
  compact?: boolean;
  onNewTopic: () => void;
}) {
  const { t } = useI18n();
  return (
    <button
      type="button"
      className={cn(
        "console-action-pill pointer-events-auto relative z-20 inline-flex flex-none items-center justify-center gap-1 rounded-pill font-medium focus-visible:outline-none focus-visible:shadow-ring",
        compact ? "size-7" : "h-7 px-2.5 text-micro",
      )}
      aria-label={t("console.project.newTopic", { name: projectName })}
      title={t("console.project.newTopic", { name: projectName })}
      onClick={(event) => {
        event.stopPropagation();
        onNewTopic();
      }}
    >
      <Plus className="h-3.5 w-3.5" aria-hidden="true" />
      {compact ? null : <span>{t("console.action.newTopic")}</span>}
    </button>
  );
}

/**
 * Shared tactile new-topic trigger for a work-group card, row or widget.
 */
export function WorkGroupTopicTrigger({
  groupName,
  compact = false,
  onNewTopic,
}: {
  groupName: string;
  compact?: boolean;
  onNewTopic: () => void;
}) {
  const { t } = useI18n();
  return (
    <button
      type="button"
      className={cn(
        "console-action-pill pointer-events-auto relative z-20 inline-flex flex-none items-center justify-center gap-1 rounded-pill font-medium focus-visible:outline-none focus-visible:shadow-ring",
        compact ? "size-7" : "h-7 px-2.5 text-micro",
      )}
      aria-label={t("console.group.newTopic", { name: groupName })}
      title={t("console.group.newTopic", { name: groupName })}
      onClick={(event) => {
        event.stopPropagation();
        onNewTopic();
      }}
    >
      <Plus className="h-3.5 w-3.5" aria-hidden="true" />
      {compact ? null : <span>{t("console.action.newTopic")}</span>}
    </button>
  );
}

/**
 * Canonical unified Project card shared between the Console desktop (2x2, 3x2, 4x2)
 * and the Projects module list page (Card and List modes).
 */
export function ProjectCard({
  project,
  topics,
  appsById,
  responsibleAgent,
  canManage = false,
  restoring = false,
  embedded = false,
  wide = false,
  onEdit,
  onRestore,
  onNewTopic,
}: {
  project: Project;
  topics: ProjectTopic[];
  appsById: Map<string, App>;
  responsibleAgent?: OpsAssignment;
  canManage?: boolean;
  restoring?: boolean;
  embedded?: boolean;
  wide?: boolean;
  onEdit?: () => void;
  onRestore?: () => void;
  onNewTopic?: () => void;
}) {
  const { t } = useI18n();
  const format = useFormat();
  const isArchived = Boolean(project.archived_at);
  const latest = topics[0];
  const counts = project.task_counts;
  const activeTaskTotal = counts ? counts.total - counts.cancelled : 0;
  const visibleApps = project.apps
    .map((id) => appsById.get(id))
    .filter((app): app is App => Boolean(app));

  return (
    <ModuleCard
      href={`#/projects/${project.id}`}
      label={t("projects.openProject", { name: project.name })}
      overlay
      embedded={embedded}
      actions={
        !isArchived && canManage && onEdit ? (
          <Button
            size="icon-xs"
            variant="ghost"
            className="console-icon-pill size-7 rounded-full"
            aria-label={t("common.edit")}
            title={t("common.edit")}
            onClick={onEdit}
          >
            <Pencil className="h-3.5 w-3.5" aria-hidden="true" />
          </Button>
        ) : undefined
      }
      media={
        <EntityAvatar
          value={project.avatar}
          name={project.name}
          size={42}
          fallback={<ProjectMark id={project.id} size={42} />}
        />
      }
      title={project.name}
      badges={
        isArchived ? (
          <Pill tone="neutral" size="sm">
            {t("projects.status.archived")}
          </Pill>
        ) : (
          <>
            {project.status && project.status !== "active" ? (
              <Pill tone={project.status === "completed" ? "ok" : project.status === "paused" ? "warn" : "neutral"} size="sm">
                {t(`projects.status.${project.status}`)}
              </Pill>
            ) : null}
            {activeTaskTotal > 0 ? (
              <Pill tone={counts && counts.running > 0 ? "brand" : "neutral"} size="sm" className="font-mono">
                {counts && counts.running > 0 ? (
                  <span className="mr-1 inline-block size-1.5 animate-pulse rounded-full bg-terra" aria-hidden="true" />
                ) : null}
                {t("projects.tasks.progress", { done: counts?.done ?? 0, total: activeTaskTotal })}
              </Pill>
            ) : null}
          </>
        )
      }
      meta={
        project.lead_agent_id ? (
          <span className="inline-flex min-w-0 items-center gap-1.5 text-micro text-ink-3">
            <EntityAvatar
              value={project.lead_agent_avatar}
              name={project.lead_agent_name ?? "Lead"}
              size={18}
              fallback={<AgentMark agentId={project.lead_agent_id} name={project.lead_agent_name ?? "Lead"} size={18} />}
            />
            <span className="truncate">{project.lead_agent_name}</span>
          </span>
        ) : undefined
      }
      subtitle={project.description || undefined}
      footer={
        <>
          {responsibleAgent ? <ResponsibleAgentCardPill assignment={responsibleAgent} /> : null}
          {!isArchived && visibleApps.length > 0 ? (
            <div className="flex min-w-0 flex-1 items-center gap-1 overflow-hidden">
              {visibleApps.slice(0, wide ? 4 : 2).map((app) => (
                <a
                  key={app.id}
                  href={`#/apps/${app.id}`}
                  aria-label={app.name}
                  className="console-inset-tile console-inset-tile-interactive min-w-0 max-w-[120px] truncate rounded-pill px-2 py-0.5 text-micro text-ink-3 hover:text-ink focus-visible:outline-none focus-visible:shadow-ring"
                >
                  {app.name}
                </a>
              ))}
              {visibleApps.length > (wide ? 4 : 2) ? (
                <span className="flex-none font-mono text-micro text-ink-4">
                  +{visibleApps.length - (wide ? 4 : 2)}
                </span>
              ) : null}
            </div>
          ) : (
            <span className="min-w-0 flex-1 truncate text-micro text-ink-4">
              {format.relative(latest?.created_at ?? project.updated_at)}
            </span>
          )}
        </>
      }
      footerActions={
        isArchived ? (
          canManage && onRestore ? (
            <button
              type="button"
              onClick={onRestore}
              disabled={restoring}
              className="console-action-pill inline-flex h-7 flex-none items-center gap-1 rounded-pill px-2.5 text-micro font-medium focus-visible:outline-none focus-visible:shadow-ring disabled:opacity-60"
            >
              <ArchiveRestore className="h-3.5 w-3.5" aria-hidden="true" />
              {t("common.restore")}
            </button>
          ) : undefined
        ) : onNewTopic ? (
          <ProjectTopicTrigger projectName={project.name} onNewTopic={onNewTopic} />
        ) : undefined
      }
    >
      {topics.length > 0 ? (
        <div className="flex flex-col gap-1">
          {topics.slice(0, wide ? 3 : 2).map((topic) => (
            <a
              key={topic.id}
              href={`#/topics/${topic.id}`}
              aria-label={t("projects.openTopic", { title: topic.title })}
              className="console-inset-tile-interactive flex min-w-0 items-center gap-2 rounded-xl bg-surface/80 px-2.5 py-1.5 text-tiny text-ink-2 hover:bg-surface hover:text-ink focus-visible:outline-none focus-visible:shadow-ring"
            >
              <TopicStatusIcon status={topic.status} />
              <span className="min-w-0 flex-1 truncate">{topic.title}</span>
              <span className="flex-none text-micro text-ink-4">{format.relative(topic.created_at)}</span>
            </a>
          ))}
        </div>
      ) : (
        <span className="text-micro text-ink-4">{t("projects.noTopics")}</span>
      )}
    </ModuleCard>
  );
}

/**
 * Canonical unified WorkGroup card shared between the Console desktop (2x2, 3x2, 4x2)
 * and the WorkGroups module list page (Card and List modes).
 */
export function WorkGroupCard({
  group,
  updated,
  duplicating = false,
  restoring = false,
  canManage = false,
  copyable = true,
  embedded = false,
  onEdit,
  onRestore,
  onDuplicate,
  onNewTopic,
}: {
  group: WorkGroup;
  updated: string;
  duplicating?: boolean;
  restoring?: boolean;
  canManage?: boolean;
  copyable?: boolean;
  embedded?: boolean;
  onEdit?: () => void;
  onRestore?: () => void;
  onDuplicate?: () => void;
  onNewTopic: () => void;
}) {
  const { t } = useI18n();
  const archived = Boolean(group.archived_at);
  const first = group.members.find((member) => member.id === group.first_handler_agent_id);
  const unavailable = group.members.filter((member) => !member.available).length;
  // A roster with an unusable member cannot start a topic, so the card offers no trigger.
  const topicReady = unavailable === 0;
  const rules = group.routing_rules?.length ?? 0;

  return (
    <ModuleCard
      href={`#/groups/${group.id}`}
      label={group.name}
      overlay
      embedded={embedded}
      actions={
        archived || (!onEdit && !onDuplicate) ? undefined : (
          <>
            {canManage && onEdit ? (
              <Button
                size="icon-xs"
                variant="ghost"
                className="console-icon-pill size-7 rounded-full"
                aria-label={t("common.edit")}
                title={t("common.edit")}
                onClick={onEdit}
              >
                <Pencil className="h-3.5 w-3.5" aria-hidden="true" />
              </Button>
            ) : null}
            {onDuplicate ? (
              <Button
                size="icon-xs"
                variant="ghost"
                className="console-icon-pill size-7 rounded-full"
                aria-label={copyable ? t("common.duplicate") : t("groups.duplicate.unavailable")}
                title={copyable ? t("common.duplicate") : t("groups.duplicate.unavailable")}
                onClick={onDuplicate}
                disabled={duplicating || !copyable}
              >
                <Copy className="h-3.5 w-3.5" aria-hidden="true" />
              </Button>
            ) : null}
          </>
        )
      }
      media={<EntityAvatar value={group.avatar} name={group.name} size={42} fallback={<GroupMark size={42} />} />}
      title={group.name}
      badges={
        <>
          <Pill size="sm">{t("groups.count", { count: group.members.length })}</Pill>
          {archived ? (
            <Pill tone="neutral" size="sm">
              {t("groups.status.archived")}
            </Pill>
          ) : null}
        </>
      }
      subtitle={group.description || undefined}
      meta={
        <>
          <AgentAvatarStack agents={group.members.slice(0, 5)} size={24} interactive />
          {first ? (
            <EntityLink kind="agent" id={first.id} name={t("groups.card.first", { name: first.name })} className="text-ink-3" />
          ) : (
            <span className="min-w-0 truncate text-ink-3">
              {group.members.map((m) => m.name).slice(0, 3).join(" · ") || "—"}
            </span>
          )}
        </>
      }
      footer={
        <>
          <span className="min-w-0 truncate">{t("groups.card.rules", { count: rules })}</span>
          {!archived ? (
            <>
              <span className="text-ink-4">·</span>
              <span className="flex-none text-micro text-ink-4">{updated}</span>
            </>
          ) : null}
        </>
      }
      footerActions={
        archived ? (
          canManage && onRestore ? (
            <button
              type="button"
              onClick={onRestore}
              disabled={restoring}
              className="console-action-pill inline-flex h-7 flex-none items-center gap-1 rounded-pill px-2.5 text-micro font-medium focus-visible:outline-none focus-visible:shadow-ring disabled:opacity-60"
            >
              <ArchiveRestore className="h-3.5 w-3.5" aria-hidden="true" />
              {t("common.restore")}
            </button>
          ) : undefined
        ) : topicReady ? (
          <WorkGroupTopicTrigger groupName={group.name} onNewTopic={onNewTopic} />
        ) : undefined
      }
    >
      {unavailable > 0 ? (
        <div className="flex items-center gap-1.5 text-micro text-ink-2">
          <StatusDot tone="warn" />
          <span className="truncate">{t("groups.card.unavailable", { count: unavailable })}</span>
        </div>
      ) : null}
    </ModuleCard>
  );
}

/** Single-project desktop widget with inset topic rows, linked apps and tactile new-topic pill. */
export function ProjectWidget({ project, size }: { project: Project; size: WidgetSize }) {
  const { t } = useI18n();
  const session = useOptionalSession();
  const { topics, appsById, openNewTopic } = useConsoleData();
  const matchedTopics = topics.filter((topic) => !topic.archived_at && topic.project_id === project.id);
  const projectTopics = matchedTopics.length > 0 ? matchedTopics : (project.topics ?? []);
  const linkedApps = (project.apps ?? [])
    .map((id) => appsById.get(id))
    .filter((app): app is NonNullable<typeof app> => Boolean(app));
  const canStartTopic = Boolean(
    !project.archived_at && (!session || (canManageProject(session, project) && session.can("collab.topic.create"))),
  );

  const avatar = (px: number) => (
    <EntityAvatar
      value={project.avatar}
      name={project.name}
      size={px}
      fallback={<ProjectAppMonogram id={project.id} name={project.name} size={px} />}
    />
  );

  if (size === "1x1") {
    return (
      <div className="relative flex h-full flex-col justify-between p-3">
        <a
          href={`#/projects/${project.id}`}
          aria-label={t("console.project.open", { name: project.name })}
          className="absolute inset-0 z-0 rounded-[20px] focus-visible:outline-none focus-visible:shadow-ring"
        />
        <div className="pointer-events-none relative z-10 flex items-start justify-between">
          {avatar(38)}
        </div>
        <b className="pointer-events-none relative z-10 line-clamp-2 text-tiny font-semibold leading-snug text-ink">
          {project.name}
        </b>
      </div>
    );
  }

  if (size === "2x1") {
    return (
      <div className="relative flex h-full items-center gap-3 px-3.5 py-2.5">
        <a
          href={`#/projects/${project.id}`}
          aria-label={t("console.project.open", { name: project.name })}
          className="absolute inset-0 z-0 rounded-[20px] focus-visible:outline-none focus-visible:shadow-ring"
        />
        <span className="pointer-events-none relative z-10">{avatar(38)}</span>
        <div className="pointer-events-none relative z-10 min-w-0 flex-1">
          <b className="block truncate text-body font-semibold text-ink">{project.name}</b>
          <span className="mt-0.5 block truncate text-micro text-ink-4">
            {t("console.project.topicCount", { count: projectTopics.length })} ·{" "}
            {t("console.project.appCount", { count: linkedApps.length })}
          </span>
        </div>
        {canStartTopic ? (
          <ProjectTopicTrigger projectName={project.name} compact onNewTopic={() => openNewTopic({ projectId: project.id })} />
        ) : null}
      </div>
    );
  }

  return (
    <ProjectCard
      project={project}
      topics={projectTopics}
      appsById={appsById}
      embedded
      wide={size === "3x2" || size === "4x2"}
      onNewTopic={canStartTopic ? () => openNewTopic({ projectId: project.id }) : undefined}
    />
  );
}

/** Single work-group desktop widget with agent roster stack and tactile topic trigger. */
export function WorkGroupWidget({ group, size }: { group: WorkGroup; size: WidgetSize }) {
  const { t } = useI18n();
  const format = useFormat();
  const { runningTopicsByAgentId, openNewTopic } = useConsoleData();
  const roster = group.members.map((member) => ({
    id: member.id,
    name: member.name,
    running: (runningTopicsByAgentId.get(member.id)?.length ?? 0) > 0,
  }));
  // A roster with an unusable member cannot start a topic, so the card offers no trigger.
  const topicReady = group.members.every((member) => member.available);

  const avatar = (px: number) => (
    <EntityAvatar
      value={group.avatar}
      name={group.name}
      size={px}
      fallback={
        <span className="console-inset-tile grid h-full w-full place-items-center text-ink-2">
          <Boxes className="h-4 w-4" aria-hidden="true" />
        </span>
      }
    />
  );

  if (size === "1x1") {
    return (
      <div className="relative flex h-full flex-col justify-between p-3">
        <a
          href={`#/groups/${group.id}`}
          aria-label={t("console.group.open", { name: group.name })}
          className="absolute inset-0 z-0 rounded-[20px] focus-visible:outline-none focus-visible:shadow-ring"
        />
        <div className="pointer-events-none relative z-10 flex items-start justify-between">
          {avatar(38)}
        </div>
        <b className="pointer-events-none relative z-10 line-clamp-2 text-tiny font-semibold leading-snug text-ink">
          {group.name}
        </b>
      </div>
    );
  }

  if (size === "2x1") {
    return (
      <div className="relative flex h-full items-center gap-3 px-3.5 py-2.5">
        <a
          href={`#/groups/${group.id}`}
          aria-label={t("console.group.open", { name: group.name })}
          className="absolute inset-0 z-0 rounded-[20px] focus-visible:outline-none focus-visible:shadow-ring"
        />
        <span className="pointer-events-none relative z-10">{avatar(38)}</span>
        <div className="pointer-events-none relative z-10 min-w-0 flex-1">
          <b className="block truncate text-body font-semibold text-ink">{group.name}</b>
          <div className="mt-1 flex items-center gap-1.5">
            {roster.length > 0 ? <AgentAvatarStack agents={roster.slice(0, 4)} size={20} interactive /> : null}
          </div>
        </div>
        {topicReady ? (
          <WorkGroupTopicTrigger groupName={group.name} compact onNewTopic={() => openNewTopic({ groupId: group.id })} />
        ) : null}
      </div>
    );
  }

  return (
    <WorkGroupCard
      group={group}
      updated={format.relative(group.updated_at)}
      embedded
      onNewTopic={() => openNewTopic({ groupId: group.id })}
    />
  );
}
