import { useState } from "react";
import { ArrowUpRight, GitBranch, Link2 } from "lucide-react";

import { AgentMark } from "@/components/agents/AgentMark";
import { worstTone, type AppHealthTone } from "@/components/apps/shared";
import { EntityAvatar } from "@/components/avatars/EntityAvatar";
import { EmptyState } from "@/components/EmptyState";
import { ResponsibleAgentControl } from "@/components/ops/ResponsibleAgentControl";
import { ProjectAppMonogram } from "@/components/projects/ProjectAppMonogram";
import { linkHost, linkPath } from "@/components/projects/projectLinks";
import { TopicStatusIcon } from "@/components/projects/TopicStatusIcon";
import { DetailSplit, SectionCard } from "@/components/shell/ModulePage";
import { NewTopicButton } from "@/components/shell/NewTopicButton";
import { Markdown } from "@/components/topics/Markdown";
import { EmptyHint } from "@/components/ui/empty";
import { EntityLink } from "@/components/ui/entity-link";
import { Pill, StatusDot } from "@/components/ui/pill";
import { Segmented } from "@/components/ui/segmented";
import { Timeline, TimelineIndicator, TimelineItem, TimelineSeparator } from "@/components/ui/timeline";
import type { Project, TopicStatus } from "@/lib/catalog";
import type { App } from "@/lib/delivery";
import { useFormat } from "@/lib/useFormat";
import { useI18n } from "@/lib/i18n";

type TopicFilter = "all" | "open" | "closed";
const isOpenTopic = (status: TopicStatus) => status !== "done" && status !== "cancelled";

export interface ProjectOverviewTabProps {
  project: Project;
  linkedApps: App[];
  appOwners: Map<string, Array<{ id: string; name: string }>>;
  appEnvRows: Map<string, { id: string; name: string; tone: AppHealthTone }[]>;
  envKnown: boolean;
  canManage: boolean;
  canCreateTopic: boolean;
  /** Show project summary metadata inside overview when the compact workbench header omits it. */
  showSummary?: boolean;
}

/**
 * Project overview displaying brief, team roster, standard topics, repositories, linked apps, and links.
 */
export function ProjectOverviewTab({
  project,
  linkedApps,
  appOwners,
  appEnvRows,
  envKnown,
  canManage,
  canCreateTopic,
  showSummary = false,
}: ProjectOverviewTabProps) {
  const { t } = useI18n();
  const format = useFormat();
  const [topicFilter, setTopicFilter] = useState<TopicFilter>("all");

  const topics = [...(project.topics ?? [])].sort((a, b) => (a.created_at < b.created_at ? 1 : -1));
  const filteredTopics =
    topicFilter === "all" ? topics : topics.filter((topic) => isOpenTopic(topic.status) === (topicFilter === "open"));
  const repos = project.repositories ?? [];
  const members = project.members ?? [];
  const links = project.links ?? [];

  return (
    <div className="project-overview-split flex min-h-0 flex-1 flex-col">
    <DetailSplit
      columns="desk:grid-cols-[minmax(0,1.6fr)_minmax(0,1fr)]"
      main={
        <div className="flex flex-col gap-4">
          {showSummary && (project.description || project.dispatch_mode) ? (
            <SectionCard
              title={project.name}
              action={
                <div className="flex items-center gap-1.5">
                  {project.dispatch_mode ? (
                    <Pill tone="neutral" size="sm">{t(`projects.dispatch.${project.dispatch_mode}`)}</Pill>
                  ) : null}
                  <span className="text-micro text-ink-4">{t("projects.updated", { time: format.relative(project.updated_at) })}</span>
                </div>
              }
              bodyClassName="px-4 pb-3.5 pt-1"
            >
              {project.description ? <p className="m-0 text-small leading-relaxed text-ink-2">{project.description}</p> : null}
            </SectionCard>
          ) : null}

          {project.brief ? (
            <SectionCard title={t("projects.field.brief")} bodyClassName="px-4 pb-4 pt-1">
              <div className="prose-body text-small text-ink">
                <Markdown source={project.brief} variant="doc" />
              </div>
            </SectionCard>
          ) : null}

          <SectionCard
            title={t("projects.topics")}
            count={topics.length}
            action={
              topics.length >= 5 ? (
                <Segmented<TopicFilter>
                  size="sm"
                  value={topicFilter}
                  onValueChange={setTopicFilter}
                  label={t("projects.topicFilter.label")}
                  options={[
                    { value: "all", label: t("projects.topicFilter.all") },
                    { value: "open", label: t("projects.topicFilter.open") },
                    { value: "closed", label: t("projects.topicFilter.closed") },
                  ]}
                />
              ) : !project.archived_at && canCreateTopic ? (
                <NewTopicButton projectId={project.id} className="h-7 px-2.5 text-mini" />
              ) : null
            }
          >
            {topics.length === 0 ? (
              <EmptyState
                title={t("projects.noTopics")}
                prop="box"
                expression="idle"
                size="sm"
                action={
                  !project.archived_at && canCreateTopic ? (
                    <NewTopicButton projectId={project.id} className="h-7 px-2.5 text-mini" />
                  ) : undefined
                }
              />
            ) : filteredTopics.length === 0 ? (
              <EmptyHint className="py-8" title={t("projects.topicFilter.empty")} />
            ) : (
              <div className="px-2 pb-2 pt-0.5">
                <Timeline defaultValue={0}>
                  {filteredTopics.map((topic, index) => (
                    <TimelineItem
                      key={topic.id}
                      step={index + 1}
                      className="group-data-[orientation=vertical]/timeline:ms-0 group-data-[orientation=vertical]/timeline:pb-0"
                    >
                      <TimelineSeparator className="pointer-events-none z-0 group-data-[orientation=vertical]/timeline:left-6 group-data-[orientation=vertical]/timeline:top-1/2 group-data-[orientation=vertical]/timeline:h-[calc(100%-1.75rem)] group-data-[orientation=vertical]/timeline:translate-y-3.5" />
                      <a
                        href={`#/topics/${topic.id}`}
                        aria-label={t("projects.openTopic", { title: topic.title })}
                        className="group relative flex items-center gap-3 rounded-lg py-2.5 pl-12 pr-3 transition-colors duration-150 hover:bg-surface-2 focus-visible:outline-none focus-visible:shadow-ring"
                      >
                        <TimelineIndicator className="pointer-events-none z-10 flex size-6 items-center justify-center border border-line-soft bg-surface transition-colors duration-150 group-hover:border-sage-300 group-data-[orientation=vertical]/timeline:left-6 group-data-[orientation=vertical]/timeline:top-1/2 group-data-[orientation=vertical]/timeline:-translate-y-1/2">
                          <TopicStatusIcon status={topic.status} />
                        </TimelineIndicator>
                        <span className="min-w-0 flex-1">
                          <span className="block truncate text-body font-medium text-ink">{topic.title}</span>
                          <span className="mt-0.5 block text-micro text-ink-4">{t(`topic.status.${topic.status}`)}</span>
                        </span>
                        <span className="flex-none text-micro tabular-nums text-ink-4">
                          {format.relative(topic.created_at)}
                        </span>
                        <ArrowUpRight className="ic h-3.5 w-3.5 flex-none text-ink-4 opacity-0 transition-opacity duration-150 group-hover:opacity-100" aria-hidden="true" />
                      </a>
                    </TimelineItem>
                  ))}
                </Timeline>
              </div>
            )}
          </SectionCard>
        </div>
      }
      rail={
        <>
          {repos.length > 0 ? (
            <SectionCard title={t("projects.field.repositories")} count={repos.length} bodyClassName="px-3 pb-3 pt-1">
              <div className="flex flex-col gap-1.5">
                {repos.map((repo) => (
                  <div
                    key={repo.url}
                    className="flex min-w-0 items-center gap-2 rounded-lg border border-line-soft bg-surface-2 px-3 py-2"
                  >
                    <GitBranch className="h-3.5 w-3.5 flex-none text-ink-4" aria-hidden="true" />
                    <span className="min-w-0 flex-1 truncate font-mono text-[11.5px] text-ink" title={repo.url}>
                      {repo.name || repo.url}
                    </span>
                    {repo.default_branch ? (
                      <span className="flex-none rounded-pill border border-line-soft bg-surface px-2 py-0.5 font-mono text-micro text-ink-3">
                        {repo.default_branch}
                      </span>
                    ) : null}
                  </div>
                ))}
              </div>
            </SectionCard>
          ) : null}

          {project.lead_agent_id || members.length > 0 ? (
            <SectionCard
              title={t("projects.field.team")}
              count={(project.lead_agent_id ? 1 : 0) + members.length}
              bodyClassName="px-3 pb-3 pt-1"
            >
              <div className="flex flex-col gap-1.5">
                {project.lead_agent_id ? (
                  <a
                    href={`#/agents/${project.lead_agent_id}`}
                    className="flex min-w-0 items-center gap-2.5 rounded-lg border border-brand/30 bg-sage-50/70 px-3 py-2 transition-colors hover:border-brand"
                  >
                    <EntityAvatar
                      value={project.lead_agent_avatar}
                      name={project.lead_agent_name ?? "Lead"}
                      size={24}
                      fallback={<AgentMark agentId={project.lead_agent_id} name={project.lead_agent_name ?? "Lead"} size={24} />}
                    />
                    <span className="min-w-0 flex-1 truncate text-mini font-medium text-ink">
                      {project.lead_agent_name}
                    </span>
                    <Pill size="sm" tone="brand">Lead</Pill>
                  </a>
                ) : null}
                {members.map((member) => (
                  <a
                    key={member.agent_id}
                    href={`#/agents/${member.agent_id}`}
                    className="flex min-w-0 items-center gap-2.5 rounded-lg border border-line-soft bg-surface-2 px-3 py-2 transition-colors hover:border-sage-300"
                  >
                    <EntityAvatar
                      value={member.avatar}
                      name={member.name ?? ""}
                      size={24}
                      fallback={<AgentMark agentId={member.agent_id} name={member.name ?? ""} size={24} />}
                    />
                    <span className="min-w-0 flex-1 truncate text-mini font-medium text-ink">{member.name}</span>
                    <Pill size="sm" tone="neutral">{t(`projects.field.role.${member.role}`)}</Pill>
                  </a>
                ))}
              </div>
            </SectionCard>
          ) : null}

          <SectionCard
            title={t("projects.apps")}
            count={linkedApps.length}
            action={
              !project.archived_at ? (
                <ResponsibleAgentControl objectKind="project" objectId={project.id} objectName={project.name} canManage={canManage} />
              ) : undefined
            }
            bodyClassName="px-3 pb-3 pt-1"
          >
            {linkedApps.length === 0 ? (
              <p className="m-0 px-1 py-3 text-small text-ink-4">{t("projects.noApps")}</p>
            ) : (
              <div className="flex flex-col gap-1.5">
                {linkedApps.map((app) => {
                  const others = (appOwners.get(app.id) ?? []).filter((item) => item.id !== project.id);
                  const envRows = appEnvRows.get(app.id) ?? [];
                  const overallTone: AppHealthTone = envKnown ? worstTone(envRows.map((row) => row.tone)) : "off";
                  return (
                    <div
                      key={app.id}
                      className="group relative flex flex-col gap-2 rounded-lg border border-line-soft bg-surface-2 p-2.5 transition-colors duration-150 hover:border-sage-300 hover:bg-surface"
                    >
                      <a href={`#/apps/${app.id}`} aria-label={app.name} className="absolute inset-0 z-0 rounded-lg focus-visible:outline-none focus-visible:shadow-ring" />
                      <div className="pointer-events-none relative z-10 flex items-center gap-2.5">
                        <ProjectAppMonogram id={app.id} name={app.name} size={30} />
                        <div className="min-w-0 flex-1">
                          <div className="flex items-center gap-1.5">
                            <span className="truncate text-mini font-medium text-ink">{app.name}</span>
                            {envKnown && envRows.length > 0 ? <StatusDot tone={overallTone} /> : null}
                          </div>
                          {others.length > 0 ? (
                            <span className="pointer-events-auto flex items-center gap-1 truncate text-[10.5px] text-ink-4">
                              <EntityLink kind="project" id={others[0]!.id} name={t("projects.alsoIn", { name: others[0]!.name })} className="text-ink-4" />
                              {others.length > 1 ? <span>+{others.length - 1}</span> : null}
                            </span>
                          ) : null}
                        </div>
                        <ArrowUpRight className="ic h-3.5 w-3.5 flex-none text-ink-4 opacity-0 transition-opacity duration-150 group-hover:opacity-100" aria-hidden="true" />
                      </div>
                      {envRows.length > 0 ? (
                        <div className="relative z-20 flex flex-wrap gap-1.5 pl-[40px]">
                          {envRows.map((env) => (
                            <a
                              key={env.id}
                              href={`#/apps/${app.id}/${env.id}/deploy`}
                              className="inline-flex items-center gap-1.5 rounded-pill border border-line-soft bg-surface px-2 py-0.5 text-micro text-ink-2 transition-colors hover:border-sage-300 hover:text-ink"
                            >
                              <StatusDot tone={env.tone} />
                              <span className="max-w-[110px] truncate">{env.name}</span>
                            </a>
                          ))}
                        </div>
                      ) : null}
                    </div>
                  );
                })}
              </div>
            )}
          </SectionCard>

          {links.length > 0 ? (
            <SectionCard title={t("projects.linksSection")} count={links.length}>
              <div className="flex flex-col gap-0.5 px-2 pb-2 pt-1">
                {links.map((link) => (
                  <a
                    key={link}
                    href={link}
                    target="_blank"
                    rel="noreferrer noopener"
                    title={link}
                    className="group flex min-w-0 items-center gap-2.5 rounded-md px-3 py-2 transition-colors duration-150 hover:bg-surface-2"
                  >
                    <Link2 className="ic h-3.5 w-3.5 flex-none text-ink-4" aria-hidden="true" />
                    <span className="min-w-0 flex-1 truncate font-mono text-[11.5px] text-ink-2">
                      {linkHost(link)}
                      {linkPath(link)}
                    </span>
                    <ArrowUpRight className="ic h-3.5 w-3.5 flex-none text-ink-4 opacity-0 transition-opacity duration-150 group-hover:opacity-100" aria-hidden="true" />
                  </a>
                ))}
              </div>
            </SectionCard>
          ) : null}
        </>
      }
    />
    </div>
  );
}
