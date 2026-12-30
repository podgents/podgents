import { useMemo, useState } from "react";
import { Plus } from "lucide-react";

import { ProjectCard } from "@/components/console/widgets/OrgWidgets";
import { ProjectEditorSheet } from "@/components/projects/ProjectEditorSheet";
import { ModuleCreateCard, ModulePage } from "@/components/shell/ModulePage";
import { NewTopicEntry } from "@/components/shell/NewTopicButton";
import { Button } from "@/components/ui/button";
import { useToast } from "@/components/ui/toast";
import { Segmented } from "@/components/ui/segmented";
import { useApps } from "@/hooks/useDelivery";
import { useProjects } from "@/hooks/useCatalog";
import { useWorkspaceOpsAssignments } from "@/hooks/useOps";
import { canManageProject, setProjectArchived, type Project } from "@/lib/catalog";
import { ApiFailure } from "@/lib/errors";
import { cn } from "@/lib/cn";
import { useFormat } from "@/lib/useFormat";
import { useI18n } from "@/lib/i18n";
import { navigate } from "@/lib/router";
import { useSession } from "@/lib/session";

type Filter = "all" | "mine" | "lead";
type Sort = "updated" | "name" | "topics" | "created";

const byUpdated = (left: Project, right: Project) => Date.parse(right.updated_at) - Date.parse(left.updated_at);

/**
 * Project list.
 *
 * Each card shows the project's visible topics and authorized linked apps straight from the
 * list payload without per-project detail fetches.
 */
export function ProjectsPage() {
  const { t } = useI18n();
  const session = useSession();
  const format = useFormat();
  const projectsState = useProjects(session.config);
  const archivedState = useProjects(session.config, true);
  const appsState = useApps(session.config);
  const opsAssignments = useWorkspaceOpsAssignments(session.config);
  const [creating, setCreating] = useState(false);
  const [editingProject, setEditingProject] = useState<Project | null>(null);
  const [topicProjectId, setTopicProjectId] = useState<string | null>(null);
  const [query, setQuery] = useState("");
  const [filter, setFilter] = useState<Filter>("all");
  const [sort, setSort] = useState<Sort>("updated");
  const [showArchived, setShowArchived] = useState(false);
  const [restoring, setRestoring] = useState<string | null>(null);
  const { toast } = useToast();

  const archived = archivedState.data ?? [];
  const projects = (showArchived ? archivedState.data : projectsState.data) ?? [];
  const myId = session.user?.id;
  const mine = useMemo(() => projects.filter((project) => project.created_by === myId).length, [projects, myId]);
  const leadCount = useMemo(() => projects.filter((project) => Boolean(project.lead_agent_id)).length, [projects]);
  const visible = useMemo(() => {
    const keyword = query.trim().toLowerCase();
    return projects
      .filter((project) =>
        filter === "mine"
          ? project.created_by === myId
          : filter === "lead"
            ? Boolean(project.lead_agent_id)
            : true,
      )
      .filter((project) =>
        keyword
          ? [project.name, project.description ?? "", ...project.links].some((value) =>
              value.toLowerCase().includes(keyword),
            )
          : true,
      )
      .sort((left, right) => {
        if (sort === "name") return left.name.localeCompare(right.name, format.locale);
        if (sort === "topics")
          return (right.topics?.length ?? 0) - (left.topics?.length ?? 0) || byUpdated(left, right);
        if (sort === "created") return Date.parse(right.created_at) - Date.parse(left.created_at);
        return byUpdated(left, right);
      });
  }, [projects, query, filter, myId, sort, format.locale]);

  const apps = useMemo(() => new Map((appsState.data ?? []).map((app) => [app.id, app])), [appsState.data]);

  const canCreate = session.can("collab.project.manage");
  const canCreateTopic = session.can("collab.topic.create");
  const canManage = (project: Project) => canManageProject(session, project);

  /** Restoring from the archived card keeps the user where they are; both views reload behind it. */
  const restore = async (project: Project) => {
    setRestoring(project.id);
    try {
      await setProjectArchived(session.config, session.config.workspaceId ?? "", project.id, false);
      toast({ message: t("projects.restore.done", { name: project.name }) });
      projectsState.reload();
      archivedState.reload();
    } catch (error) {
      const failure = error instanceof ApiFailure ? error : null;
      toast({ message: failure ? t(failure.messageKey) : t("error.internal_error"), tone: "error" });
    } finally {
      setRestoring(null);
    }
  };

  const open = () => setCreating(true);
  const state = showArchived ? archivedState : projectsState;

  return (
    <>
      <ModulePage
        search={{ value: query, onChange: setQuery, placeholder: t("projects.search") }}
        sort={{
          value: sort,
          onChange: (next) => setSort(next as Sort),
          label: t("module.sort.label"),
          options: [
            { value: "updated", label: t("module.sort.updated") },
            { value: "name", label: t("module.sort.name") },
            { value: "topics", label: t("module.sort.topics") },
            { value: "created", label: t("module.sort.created") },
          ],
        }}
        moduleKey="projects"
        filters={
          <>
            {showArchived ? null : (
              <Segmented<Filter>
                value={filter}
                onValueChange={setFilter}
                label={t("projects.filter.label")}
                options={[
                  { value: "all", label: t("projects.filter.all", { count: projects.length }) },
                  { value: "mine", label: t("projects.filter.mine", { count: mine }) },
                  ...(leadCount > 0 ? [{ value: "lead" as const, label: t("projects.filter.lead", { count: leadCount }) }] : []),
                ]}
              />
            )}
            {showArchived || archived.length > 0 ? (
              <button
                type="button"
                onClick={() => {
                  setShowArchived((value) => !value);
                  setFilter("all");
                  setQuery("");
                }}
                aria-pressed={showArchived}
                className={cn(
                  "h-8 flex-none rounded-sm border px-2.5 text-tiny transition-colors duration-150",
                  showArchived
                    ? "border-brand bg-brand-solid text-on-brand"
                    : "border-line bg-surface text-ink-2 hover:border-line-2 hover:text-ink",
                )}
              >
                {t("projects.filter.archived")}
                <span className="ml-1 font-mono text-micro">{archived.length}</span>
              </button>
            ) : null}
          </>
        }
        actions={
          canCreate ? (
            <Button variant="primary" onClick={open}>
              <Plus className="ic" aria-hidden="true" />
              {t("projects.new")}
            </Button>
          ) : undefined
        }
        failure={state.failure}
        onRetry={() => {
          projectsState.reload();
          archivedState.reload();
        }}
        loading={state.loading}
        total={projects.length}
        visible={visible.length}
        empty={
          showArchived
            ? {
                title: t("projects.archivedEmpty.title"),
                prop: "box",
                expression: "idle",
                action: (
                  <Button size="sm" onClick={() => setShowArchived(false)}>
                    {t("projects.archivedEmpty.back")}
                  </Button>
                ),
              }
            : {
                title: t("projects.empty.title"),
                prop: "box",
                expression: "idle",
                action: canCreate ? (
                  <Button variant="primary" size="sm" onClick={open}>
                    <Plus className="ic" aria-hidden="true" />
                    {t("projects.new")}
                  </Button>
                ) : undefined,
              }
        }
        noMatch={{
          title: t("projects.noMatch.title"),
          action: (
            <Button
              size="sm"
              onClick={() => {
                setFilter("all");
                setQuery("");
              }}
            >
              {t("projects.noMatch.clear")}
            </Button>
          ),
        }}
        create={
          canCreate && !showArchived && filter === "all" && !query ? (
            <ModuleCreateCard
              title={t("projects.newCard.title")}
              body={t("projects.newCard.body")}
              action={t("projects.new")}
              onClick={open}
            />
          ) : undefined
        }
      >
        {visible.map((project) => {
          const topics = [...(project.topics ?? [])].sort((a, b) => (a.created_at < b.created_at ? 1 : -1));
          const manageable = canManage(project);
          return (
            <ProjectCard
              key={project.id}
              project={project}
              topics={topics}
              appsById={apps}
              responsibleAgent={opsAssignments.forObject("project", project.id)}
              canManage={manageable}
              restoring={restoring === project.id}
              onEdit={manageable ? () => setEditingProject(project) : undefined}
              onRestore={manageable ? () => void restore(project) : undefined}
              onNewTopic={manageable && canCreateTopic ? () => setTopicProjectId(project.id) : undefined}
            />
          );
        })}
      </ModulePage>

      <ProjectEditorSheet
        open={creating || Boolean(editingProject)}
        project={editingProject}
        onClose={() => {
          setCreating(false);
          setEditingProject(null);
        }}
        onSaved={(saved) => {
          const wasEditing = Boolean(editingProject);
          setCreating(false);
          setEditingProject(null);
          projectsState.reload();
          if (!wasEditing) {
            navigate(`projects/${saved.id}`);
          }
        }}
        onDeleted={() => {
          setEditingProject(null);
          projectsState.reload();
          archivedState.reload();
        }}
      />

      {topicProjectId ? (
        <NewTopicEntry projectId={topicProjectId} onClose={() => setTopicProjectId(null)} />
      ) : null}
    </>
  );
}
