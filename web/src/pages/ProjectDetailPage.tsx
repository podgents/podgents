import { useMemo, useState } from "react";
import { Archive, ArchiveRestore, ArrowUpRight, Link2, Pencil } from "lucide-react";

import { targetToneOf, worstTone, type AppHealthTone } from "@/components/apps/shared";
import { EntityAvatar } from "@/components/avatars/EntityAvatar";
import { ProjectMark } from "@/components/avatars/EntityMarks";
import { UserAvatar } from "@/components/avatars/UserAvatar";
import { EmptyState } from "@/components/EmptyState";
import { ErrorNotice } from "@/components/ErrorNotice";
import { ProjectAppMonogram } from "@/components/projects/ProjectAppMonogram";
import { ProjectEditorSheet } from "@/components/projects/ProjectEditorSheet";
import { linkHost, linkPath } from "@/components/projects/projectLinks";
import { TopicStatusIcon } from "@/components/projects/TopicStatusIcon";
import { memberName } from "@/components/settings/shared";
import { BackLink, DetailHeader, DetailSplit, SectionCard } from "@/components/shell/ModulePage";
import { ResponsibleAgentControl } from "@/components/ops/ResponsibleAgentControl";
import { PagePad, PageScaffold, usePageCrumb } from "@/components/shell/AppShell";
import { NewTopicButton } from "@/components/shell/NewTopicButton";
import { Button } from "@/components/ui/button";
import { EmptyHint } from "@/components/ui/empty";
import { EntityLink } from "@/components/ui/entity-link";
import { Pill, StatusDot } from "@/components/ui/pill";
import { Segmented } from "@/components/ui/segmented";
import { StatePanel } from "@/components/ui/state-panel";
import { Timeline, TimelineIndicator, TimelineItem, TimelineSeparator } from "@/components/ui/timeline";
import { useToast } from "@/components/ui/toast";
import { useAppEnvironmentIndex, useApps } from "@/hooks/useDelivery";
import { useEnvironments } from "@/hooks/useInfra";
import { useMembers } from "@/hooks/useMembers";
import { useProjectDetails } from "@/hooks/useProjectDetails";
import { useFormat } from "@/lib/useFormat";
import { useI18n } from "@/lib/i18n";
import { navigate } from "@/lib/router";
import { useSession } from "@/lib/session";
import { canManageProject, setProjectArchived, type TopicStatus } from "@/lib/catalog";
import type { App } from "@/lib/delivery";
import { ApiFailure } from "@/lib/errors";

type TopicFilter = "all" | "open" | "closed";

const isOpenTopic = (status: TopicStatus) => status !== "done" && status !== "cancelled";

/**
 * Project detail.
 *
 * One page shows what the project gathers: its topics, the apps it references and its public
 * links. Every change (identity, links, app references, delete) happens in the editor sheet,
 * so the page itself stays read-only; links to apps are references and never copy app config.
 */
export function ProjectDetailPage({ projectId }: { projectId: string }) {
  const { t } = useI18n();
  const session = useSession();
  const format = useFormat();
  const { project, allProjects, loading, failure, reload } = useProjectDetails(session.config, projectId);
  const { members } = useMembers(session.config);
  const appsState = useApps(session.config);
  const environmentsState = useEnvironments(session.config);
  const environments = environmentsState.data ?? [];
  const envIndex = useAppEnvironmentIndex(session.config, environments);
  const [editing, setEditing] = useState(false);
  const [archiving, setArchiving] = useState(false);
  const { toast } = useToast();
  // The status filter belongs to the project it was picked in; switching projects starts from all topics.
  const [topicFilterFor, setTopicFilterFor] = useState<{ projectId: string; value: TopicFilter } | null>(null);

  usePageCrumb(project ? [project.name] : null);

  const creator = members.find((member) => member.user_id === project?.created_by);
  const creatorLabel = creator ? memberName(creator) : project?.created_by.slice(0, 8) ?? "";
  const canManage = Boolean(project && canManageProject(session, project));
  const canCreateTopic = canManage && session.can("collab.topic.create");

  const appsById = useMemo(
    () => new Map((appsState.data ?? []).map((app) => [app.id, app])),
    [appsState.data],
  );
  const linkedApps = useMemo(
    () => (project?.apps ?? []).map((appId) => appsById.get(appId)).filter((app): app is App => Boolean(app)),
    [project?.apps, appsById],
  );
  const envKnown = Boolean(envIndex.data) || environments.length === 0;
  const appEnvRows = useMemo(() => {
    const map = new Map<string, { id: string; name: string; tone: AppHealthTone }[]>();
    for (const app of linkedApps) {
      const perEnv = envIndex.data?.byApp.get(app.id);
      const rows = environments
        .filter((env) => perEnv?.has(env.id))
        .map((env) => ({
          id: env.id,
          name: env.name,
          tone: targetToneOf(perEnv?.get(env.id)?.states ?? []),
        }));
      map.set(app.id, rows);
    }
    return map;
  }, [linkedApps, environments, envIndex.data]);

  const appOwners = useMemo(() => {
    const owners = new Map<string, Array<{ id: string; name: string }>>();
    for (const item of allProjects) {
      for (const appId of item.apps) {
        owners.set(appId, [...(owners.get(appId) ?? []), { id: item.id, name: item.name }]);
      }
    }
    return owners;
  }, [allProjects]);

  const back = () => navigate("projects");

  /** Archive keeps the linked apps and topics; a restore brings the same project back. */
  const toggleArchived = async () => {
    if (!project || !canManage || archiving) return;
    setArchiving(true);
    try {
      const saved = await setProjectArchived(
        session.config,
        session.config.workspaceId ?? "",
        project.id,
        !project.archived_at,
      );
      toast({
        message: t(saved.archived_at ? "projects.archive.done" : "projects.restore.done", { name: saved.name }),
      });
      reload();
    } catch (error) {
      const failure = error instanceof ApiFailure ? error : null;
      toast({ message: failure ? t(failure.messageKey) : t("error.internal_error"), tone: "error" });
    } finally {
      setArchiving(false);
    }
  };

  if (loading && !project) {
    return (
      <PagePad wide>
        <StatePanel kind="loading" title={t("common.loading")} />
      </PagePad>
    );
  }

  if (failure && !project) {
    return (
      <PagePad wide>
        {failure.code === "not_found" ? (
          <StatePanel
            kind="notFound"
            title={t("projects.notFound.title")}
            body={t("projects.notFound.body")}
            action={
              <Button size="sm" variant="primary" onClick={back}>
                {t("projects.back")}
              </Button>
            }
          />
        ) : (
          <ErrorNotice failure={failure} onRetry={reload} />
        )}
      </PagePad>
    );
  }

  if (!project) return null;

  const topics = [...(project.topics ?? [])].sort((a, b) => (a.created_at < b.created_at ? 1 : -1));
  const links = project.links ?? [];
  const openTopics = topics.filter((topic) => isOpenTopic(topic.status));
  const topicFilter = topicFilterFor?.projectId === project.id ? topicFilterFor.value : "all";
  const filteredTopics =
    topicFilter === "all" ? topics : topics.filter((topic) => isOpenTopic(topic.status) === (topicFilter === "open"));

  return (
    <>
      <PageScaffold
        wide
        fill
        header={
          <>
            <div className="mb-3">
              <BackLink label={t("projects.back")} onClick={back} />
            </div>
            <DetailHeader
              wash
              media={
                <EntityAvatar
                  value={project.avatar}
                  name={project.name}
                  size={60}
                  fallback={<ProjectMark id={project.id} size={60} />}
                />
              }
              title={project.name}
              badges={
                project.archived_at ? (
                  <Pill tone="neutral" size="sm">
                    {t("projects.status.archived")}
                  </Pill>
                ) : undefined
              }
              subtitle={project.description || undefined}
              meta={
                <>
                  <span className="inline-flex items-center gap-1.5">
                    <UserAvatar name={creatorLabel} avatar={creator?.avatar} color={creator?.avatar_color} size={20} />
                    {t("projects.createdBy", { name: creatorLabel })}
                  </span>
                  <span>{t("projects.updated", { time: format.relative(project.updated_at) })}</span>
                </>
              }
              actions={
                <>
                  {project.archived_at ? null : (
                    <>
                      <ResponsibleAgentControl
                        objectKind="project"
                        objectId={project.id}
                        objectName={project.name}
                        canManage={canManage}
                      />
                      {canCreateTopic ? <NewTopicButton projectId={project.id} /> : null}
                    </>
                  )}
                  {canManage ? (
                    project.archived_at ? (
                      <Button onClick={() => void toggleArchived()} disabled={archiving}>
                        <ArchiveRestore className="ic" aria-hidden="true" />
                        {t("common.restore")}
                      </Button>
                    ) : (
                      <>
                        <Button onClick={() => setEditing(true)}>
                          <Pencil className="ic" aria-hidden="true" />
                          {t("common.edit")}
                        </Button>
                        <Button
                          size="icon"
                          variant="ghost"
                          aria-label={t("common.archive")}
                          title={t("common.archive")}
                          onClick={() => void toggleArchived()}
                          disabled={archiving}
                        >
                          <Archive className="ic" aria-hidden="true" />
                        </Button>
                      </>
                    )
                  ) : null}
                </>
              }
            />
          </>
        }
      >
        {failure ? <ErrorNotice failure={failure} onRetry={reload} className="mt-3" /> : null}

        <DetailSplit
          columns="desk:grid-cols-[minmax(0,1.6fr)_minmax(0,1fr)]"
          main={
            <SectionCard
              title={t("projects.topics")}
              count={topics.length}
              action={
                topics.length >= 5 ? (
                  <Segmented<TopicFilter>
                    size="sm"
                    value={topicFilter}
                    onValueChange={(value) => setTopicFilterFor({ projectId: project.id, value })}
                    label={t("projects.topicFilter.label")}
                    options={[
                      {
                        value: "all",
                        label: (
                          <span className="inline-flex items-center gap-1">
                            {t("projects.topicFilter.all")}
                            <span className="tabular-nums text-ink-4">{topics.length}</span>
                          </span>
                        ),
                      },
                      {
                        value: "open",
                        label: (
                          <span className="inline-flex items-center gap-1">
                            {t("projects.topicFilter.open")}
                            <span className="tabular-nums text-ink-4">{openTopics.length}</span>
                          </span>
                        ),
                      },
                      {
                        value: "closed",
                        label: (
                          <span className="inline-flex items-center gap-1">
                            {t("projects.topicFilter.closed")}
                            <span className="tabular-nums text-ink-4">{topics.length - openTopics.length}</span>
                          </span>
                        ),
                      },
                    ]}
                  />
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
                <EmptyHint className="py-10" title={t("projects.topicFilter.empty")} />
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
                          <ArrowUpRight
                            className="ic h-3.5 w-3.5 flex-none text-ink-4 opacity-0 transition-opacity duration-150 group-hover:opacity-100"
                            aria-hidden="true"
                          />
                        </a>
                      </TimelineItem>
                    ))}
                  </Timeline>
                </div>
              )}
            </SectionCard>
          }
          rail={
            <>
              <SectionCard title={t("projects.apps")} count={linkedApps.length} bodyClassName="px-3 pb-3 pt-1">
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
                          <a
                            href={`#/apps/${app.id}`}
                            aria-label={app.name}
                            className="absolute inset-0 z-0 rounded-lg focus-visible:outline-none focus-visible:shadow-ring"
                          />
                          <div className="pointer-events-none relative z-10 flex items-center gap-2.5">
                            <ProjectAppMonogram id={app.id} name={app.name} size={30} />
                            <div className="min-w-0 flex-1">
                              <div className="flex items-center gap-1.5">
                                <span className="truncate text-mini font-medium text-ink">{app.name}</span>
                                {envKnown && envRows.length > 0 ? <StatusDot tone={overallTone} /> : null}
                              </div>
                              {others.length > 0 ? (
                                <span className="pointer-events-auto flex items-center gap-1 truncate text-[10.5px] text-ink-4">
                                  <EntityLink
                                    kind="project"
                                    id={others[0]!.id}
                                    name={t("projects.alsoIn", { name: others[0]!.name })}
                                    className="text-ink-4"
                                  />
                                  {others.length > 1 ? <span>+{others.length - 1}</span> : null}
                                </span>
                              ) : null}
                            </div>
                            <ArrowUpRight
                              className="ic h-3.5 w-3.5 flex-none text-ink-4 opacity-0 transition-opacity duration-150 group-hover:opacity-100"
                              aria-hidden="true"
                            />
                          </div>
                          {envRows.length > 0 ? (
                            <div className="relative z-20 flex flex-wrap gap-1.5 pl-[40px]">
                              {envRows.map((env) => (
                                <a
                                  key={env.id}
                                  href={`#/apps/${app.id}/${env.id}/deploy`}
                                  className="inline-flex items-center gap-1.5 rounded-pill border border-line-soft bg-surface px-2 py-0.5 text-micro text-ink-2 transition-colors hover:border-sage-300 hover:text-ink focus-visible:outline-none focus-visible:shadow-ring"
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
                        className="group flex min-w-0 items-center gap-2.5 rounded-md px-3 py-2 transition-colors duration-150 hover:bg-surface-2 focus-visible:outline-none focus-visible:shadow-ring"
                      >
                        <Link2 className="ic h-3.5 w-3.5 flex-none text-ink-4" aria-hidden="true" />
                        <span className="min-w-0 flex-1 truncate font-mono text-[11.5px] text-ink-2">
                          {linkHost(link)}
                          {linkPath(link)}
                        </span>
                        <ArrowUpRight
                          className="ic h-3.5 w-3.5 flex-none text-ink-4 opacity-0 transition-opacity duration-150 group-hover:opacity-100"
                          aria-hidden="true"
                        />
                      </a>
                    ))}
                  </div>
                </SectionCard>
              ) : null}
            </>
          }
        />
      </PageScaffold>

      <ProjectEditorSheet
        open={editing}
        project={project}
        onClose={() => setEditing(false)}
        onSaved={() => {
          setEditing(false);
          reload();
        }}
        onDeleted={() => {
          setEditing(false);
          navigate("projects");
        }}
      />
    </>
  );
}
