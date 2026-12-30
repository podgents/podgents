import { useEffect, useMemo, useState } from "react";
import { Check, Plus, Search, Send, Trash2 } from "lucide-react";

import { AgentFillBack, AgentFillEntry } from "@/components/agents/AgentPicker";
import { AvatarPicker } from "@/components/avatars/AvatarPicker";
import { ProjectMark } from "@/components/avatars/EntityMarks";
import { AgentDelegationStage, useAgentDelegation } from "@/components/create/delegation";
import { ErrorNotice } from "@/components/ErrorNotice";
import { ProjectAppMonogram } from "@/components/projects/ProjectAppMonogram";
import { ProjectEditorLeadSection } from "@/components/projects/ProjectEditorLeadSection";
import { ProjectLinkInput } from "@/components/projects/ProjectLinkInput";
import { MAX_PROJECT_LINKS, normalizeProjectLinkRows } from "@/components/projects/projectLinks";
import { ConfirmDialog } from "@/components/settings/shared";
import { MosaicSpinner } from "@/components/gent/MosaicSpinner";
import { Button } from "@/components/ui/button";
import { FormField } from "@/components/ui/form-field";
import { FormHero, HeroInput } from "@/components/ui/form-hero";
import { FormSection } from "@/components/ui/form-section";
import { Input } from "@/components/ui/input";
import { EmptyHint } from "@/components/ui/empty";
import { RichTextInput } from "@/components/ui/rich-text-input";
import { Sheet, SheetContent } from "@/components/ui/sheet";
import { EditorSheetHeader } from "@/components/shell/EditorSheetHeader";
import { useToast } from "@/components/ui/toast";
import { MIN_ACTION_MS, useMinimumVisible } from "@/hooks/useMinimumVisible";
import { useApps } from "@/hooks/useDelivery";
import { useAgents, useWorkspaceLinks } from "@/hooks/useCatalog";
import { useRepositories } from "@/hooks/useRepositories";
import {
  createProject,
  deleteProject,
  updateProject,
  type Project,
  type ProjectDispatchMode,
  type ProjectMemberInput,
  type ProjectRepository,
  type ProjectStatus,
} from "@/lib/catalog";
import { ApiFailure } from "@/lib/errors";
import { useI18n } from "@/lib/i18n";
import { useSession } from "@/lib/session";
import { cn } from "@/lib/cn";

/**
 * Create and edit a project in a side sheet.
 *
 * Identity, Lead Agent orchestration settings, brief, repositories, public links, and
 * linked apps sit on one surface and submit once.
 */
export function ProjectEditorSheet({
  open,
  project,
  onClose,
  onSaved,
  onDeleted,
}: {
  open: boolean;
  project: Project | null;
  onClose: () => void;
  onSaved: (project: Project) => void;
  onDeleted?: () => void;
}) {
  const { t } = useI18n();
  const session = useSession();
  const { toast } = useToast();
  const workspaceId = session.config.workspaceId ?? "";
  const appsState = useApps(session.config);
  const agentsState = useAgents(session.config, open);
  const reposState = useRepositories(session.config);
  const workspaceLinks = useWorkspaceLinks(session.config, open);

  const [name, setName] = useState(project?.name ?? "");
  const [projectKey, setProjectKey] = useState(project?.key ?? "");
  const [status, setStatus] = useState<ProjectStatus>(project?.status ?? "active");
  const [description, setDescription] = useState(project?.description ?? "");
  const [leadAgentId, setLeadAgentId] = useState(project?.lead_agent_id ?? "");
  const [dispatchMode, setDispatchMode] = useState<ProjectDispatchMode>(
    project?.dispatch_mode ?? "review_before_dispatch",
  );
  const [maxParallel, setMaxParallel] = useState(project?.max_parallel_tasks ?? 3);
  const [members, setMembers] = useState<ProjectMemberInput[]>(
    (project?.members ?? []).map((m) => ({ agent_id: m.agent_id, role: m.role })),
  );
  const [brief, setBrief] = useState(project?.brief ?? "");
  const [repositories, setRepositories] = useState<ProjectRepository[]>(project?.repositories ?? []);
  const [avatar, setAvatar] = useState(project?.avatar ?? "");
  const [links, setLinks] = useState<string[]>(project?.links ?? []);
  const [apps, setApps] = useState<string[]>(project?.apps ?? []);
  const [appQuery, setAppQuery] = useState("");
  const [linkError, setLinkError] = useState<string | null>(null);
  const [busy, setBusy] = useState(false);
  const [failure, setFailure] = useState<ApiFailure | null>(null);
  const [confirmClose, setConfirmClose] = useState(false);
  const [confirmDelete, setConfirmDelete] = useState(false);
  const [deleting, setDeleting] = useState(false);
  const [deleteFailure, setDeleteFailure] = useState<ApiFailure | null>(null);
  const busyVisible = useMinimumVisible(busy, MIN_ACTION_MS);
  const deleteVisible = useMinimumVisible(deleting, MIN_ACTION_MS);
  const delegation = useAgentDelegation();

  useEffect(() => {
    if (!open) return;
    setName(project?.name ?? "");
    setProjectKey(project?.key ?? "");
    setStatus(project?.status ?? "active");
    setDescription(project?.description ?? "");
    setLeadAgentId(project?.lead_agent_id ?? "");
    setDispatchMode(project?.dispatch_mode ?? "review_before_dispatch");
    setMaxParallel(project?.max_parallel_tasks ?? 3);
    setMembers((project?.members ?? []).map((m) => ({ agent_id: m.agent_id, role: m.role })));
    setBrief(project?.brief ?? "");
    setRepositories(project?.repositories ?? []);
    setAvatar(project?.avatar ?? "");
    setLinks(project?.links ?? []);
    setApps(project?.apps ?? []);
    setAppQuery("");
    setLinkError(null);
    setFailure(null);
    setConfirmClose(false);
    setConfirmDelete(false);
    setDeleteFailure(null);
    delegation.reset();
  }, [open, project]);

  const initialLinks = project?.links ?? [];
  const linksDirty = links.length !== initialLinks.length || links.some((value, index) => value !== initialLinks[index]);
  const initialApps = project?.apps ?? [];
  const appsDirty = apps.length !== initialApps.length || apps.some((appId) => !initialApps.includes(appId));
  const initialMembers = (project?.members ?? []).map((m) => `${m.agent_id}:${m.role}`).join(",");
  const membersDirty = members.map((m) => `${m.agent_id}:${m.role ?? "worker"}`).join(",") !== initialMembers;
  const initialRepos = JSON.stringify(project?.repositories ?? []);
  const reposDirty = JSON.stringify(repositories) !== initialRepos;
  const dirty =
    name !== (project?.name ?? "") ||
    projectKey !== (project?.key ?? "") ||
    status !== (project?.status ?? "active") ||
    description !== (project?.description ?? "") ||
    leadAgentId !== (project?.lead_agent_id ?? "") ||
    dispatchMode !== (project?.dispatch_mode ?? "review_before_dispatch") ||
    maxParallel !== (project?.max_parallel_tasks ?? 3) ||
    brief !== (project?.brief ?? "") ||
    avatar !== (project?.avatar ?? "") ||
    linksDirty ||
    appsDirty ||
    membersDirty ||
    reposDirty;

  const usedLinks = new Set(links.filter(Boolean));
  const linkOptions = (workspaceLinks.data ?? []).map((item) => item.url).filter((url) => !usedLinks.has(url));
  const visibleAppIds = useMemo(() => new Set((appsState.data ?? []).map((app) => app.id)), [appsState.data]);
  const visibleAppCount = useMemo(
    () => (appsState.data ? apps.filter((id) => visibleAppIds.has(id)).length : apps.length),
    [apps, appsState.data, visibleAppIds],
  );
  const appOptions = useMemo(() => {
    const keyword = appQuery.trim().toLowerCase();
    const items = appsState.data ?? [];
    return keyword ? items.filter((app) => app.name.toLowerCase().includes(keyword)) : items;
  }, [appsState.data, appQuery]);

  const close = () => (dirty ? setConfirmClose(true) : onClose());

  const save = async () => {
    if (busy) return;
    const trimmed = name.trim();
    if (!trimmed) return;
    const normalized = normalizeProjectLinkRows(links);
    if (!normalized.ok) {
      setLinkError(
        normalized.reason === "too_many" ? t("projects.linkTooMany", { count: MAX_PROJECT_LINKS }) : t("projects.linkInvalid"),
      );
      return;
    }

    setBusy(true);
    setFailure(null);
    const cleanedMembers = members.filter((m) => m.agent_id !== leadAgentId);
    try {
      const payload = {
        name: trimmed,
        key: projectKey.trim(),
        status,
        description: description.trim(),
        lead_agent_id: leadAgentId,
        dispatch_mode: dispatchMode,
        max_parallel_tasks: maxParallel,
        brief: brief.trim(),
        repositories,
        members: cleanedMembers,
        avatar,
        links: normalized.links,
      };
      if (!project) {
        const created = await createProject(session.config, workspaceId, {
          ...payload,
          ...(apps.length > 0 ? { apps } : {}),
        });
        toast({ message: t("projects.created") });
        onSaved(created);
        return;
      }

      const saved = await updateProject(
        session.config,
        workspaceId,
        project.id,
        {
          ...payload,
          ...(appsDirty ? { apps } : {}),
        },
        project.version,
      );
      toast({ message: t("projects.saved") });
      onSaved(saved);
    } catch (error) {
      setFailure(error instanceof ApiFailure ? error : null);
    } finally {
      setBusy(false);
    }
  };

  const remove = async () => {
    if (!project) return;
    setDeleting(true);
    setDeleteFailure(null);
    try {
      await deleteProject(session.config, workspaceId, project.id);
      toast({ message: t("projects.deleted") });
      setConfirmDelete(false);
      onDeleted?.();
    } catch (error) {
      setDeleteFailure(error instanceof ApiFailure ? error : null);
    } finally {
      setDeleting(false);
    }
  };

  return (
    <>
      <Sheet open={open} onOpenChange={(next) => { if (!next) close(); }}>
        <SheetContent side="right" aria-describedby={undefined} className="w-full gap-0 p-0 desk:w-[min(96vw,780px)]">
          <EditorSheetHeader
            parent={t("nav.projects")}
            title={t(project ? "projects.edit.title" : "projects.new.title")}
            action={
              delegation.stage === "manual" ? (
                <AgentFillEntry onClick={delegation.openPicker} disabled={busy} label={project ? t("create.agentEditEntry") : undefined} />
              ) : (
                <AgentFillBack onClick={delegation.backToManual} disabled={delegation.busy} />
              )
            }
          />

          <div className="min-h-0 flex-1 overflow-y-auto overscroll-contain">
            <div className="sheet-form flex flex-col gap-6 px-5 py-5">
              {delegation.stage !== "manual" ? (
                <AgentDelegationStage state={delegation} />
              ) : (
                <>
                  <FormHero>
                    <div className="flex items-center gap-3">
                      <AvatarPicker
                        value={avatar}
                        name={name.trim()}
                        size="lg"
                        fallback={<ProjectMark id={project?.id ?? name} size={44} />}
                        onChange={setAvatar}
                      />
                      <FormField label={t("projects.field.name")} htmlFor="project-name" labelHidden required className="flex-1 gap-1">
                        <HeroInput
                          id="project-name"
                          aria-label={t("projects.field.name")}
                          value={name}
                          maxLength={80}
                          placeholder={t("projects.field.namePlaceholder")}
                          onChange={(event) => setName(event.target.value)}
                        />
                      </FormField>
                    </div>
                  </FormHero>

                  <ProjectEditorLeadSection
                    projectKey={projectKey}
                    onProjectKeyChange={setProjectKey}
                    status={status}
                    onStatusChange={setStatus}
                    leadAgentId={leadAgentId}
                    onLeadAgentIdChange={setLeadAgentId}
                    dispatchMode={dispatchMode}
                    onDispatchModeChange={setDispatchMode}
                    maxParallel={maxParallel}
                    onMaxParallelChange={setMaxParallel}
                    members={members}
                    onMembersChange={setMembers}
                    brief={brief}
                    onBriefChange={setBrief}
                    repositories={repositories}
                    onRepositoriesChange={setRepositories}
                    agents={agentsState.data ?? []}
                    workspaceRepos={reposState.data ?? []}
                  />

                  <FormSection title={t("projects.field.description")}>
                    <RichTextInput
                      id="project-description"
                      rows={3}
                      maxLength={2000}
                      value={description}
                      onChange={setDescription}
                      placeholder={t("projects.field.descriptionPlaceholder")}
                    />
                  </FormSection>

                  <FormSection
                    title={t("projects.field.links")}
                    count={links.length || undefined}
                    action={
                      links.length < MAX_PROJECT_LINKS ? (
                        <Button size="sm" variant="ghost" onClick={() => { setLinkError(null); setLinks((r) => [...r, ""]); }}>
                          <Plus className="ic" aria-hidden="true" />
                          {t("projects.addLink")}
                        </Button>
                      ) : null
                    }
                  >
                    {links.length === 0 ? (
                      <p className="m-0 rounded-[10px] border border-dashed border-line-2 px-3.5 py-3 text-small text-ink-3">
                        {t("projects.linksEmpty")}
                      </p>
                    ) : (
                      <div className="flex flex-col gap-2">
                        {links.map((value, index) => (
                          <ProjectLinkInput
                            key={index}
                            value={value}
                            options={linkOptions}
                            label={`${t("projects.field.links")} ${index + 1}`}
                            placeholder={t("projects.field.linkPlaceholder")}
                            onChange={(next) => { setLinkError(null); setLinks((rows) => rows.map((row, pos) => (pos === index ? next : row))); }}
                            onRemove={() => { setLinkError(null); setLinks((rows) => rows.filter((_, pos) => pos !== index)); }}
                          />
                        ))}
                      </div>
                    )}
                    {linkError ? <p className="m-0 text-tiny text-err">{linkError}</p> : null}
                  </FormSection>

                  <FormSection
                    title={t("projects.apps")}
                    count={visibleAppCount}
                    action={
                      <div className="relative w-full sm:w-[220px]">
                        <Search className="ic pointer-events-none absolute left-2.5 top-1/2 -translate-y-1/2 text-ink-3" aria-hidden="true" />
                        <Input
                          value={appQuery}
                          onChange={(event) => setAppQuery(event.target.value)}
                          placeholder={t("apps.search")}
                          aria-label={t("apps.search")}
                          className="h-8 pl-8 text-mini"
                        />
                      </div>
                    }
                  >
                    {appsState.loading && !appsState.data ? (
                      <p className="m-0 px-1 py-3 text-small text-ink-3">{t("common.loading")}</p>
                    ) : appsState.failure ? (
                      <p className="m-0 px-1 py-3 text-small text-ink-3">{t("error.unavailable")}</p>
                    ) : appsState.data?.length === 0 ? (
                      <EmptyHint className="rounded-[10px] border border-dashed border-line-2 py-4" title={t("projects.noLinkableApps")} />
                    ) : appOptions.length === 0 ? (
                      <EmptyHint className="py-3" title={t("projects.appSearchEmpty")} />
                    ) : (
                      <div role="group" aria-label={t("projects.apps")} className="sheet-pair grid gap-2 desk:max-h-[220px] desk:overflow-y-auto desk:pr-0.5">
                        {appOptions.map((app) => {
                          const included = apps.includes(app.id);
                          return (
                            <button
                              key={app.id}
                              type="button"
                              aria-pressed={included}
                              onClick={() => setApps((cur) => (cur.includes(app.id) ? cur.filter((x) => x !== app.id) : [...cur, app.id]))}
                              className={cn(
                                "group flex min-w-0 items-center gap-2.5 rounded-[10px] border px-2.5 py-2 text-left transition-[border-color,background-color] duration-200 focus-visible:outline-none focus-visible:shadow-ring",
                                included ? "border-brand bg-sage-100/70" : "border-line bg-surface hover:border-sage-300 hover:bg-surface-2",
                              )}
                            >
                              <ProjectAppMonogram id={app.id} name={app.name} size={26} />
                              <b className="min-w-0 flex-1 truncate text-body font-medium text-ink">{app.name}</b>
                              <span
                                aria-hidden="true"
                                className={cn(
                                  "grid size-[18px] flex-none place-items-center rounded-full border transition-colors duration-150",
                                  included ? "border-brand-solid bg-brand-solid text-on-brand" : "border-line-2 text-transparent group-hover:border-sage-300",
                                )}
                              >
                                <Check className="h-3 w-3" />
                              </span>
                            </button>
                          );
                        })}
                      </div>
                    )}
                  </FormSection>

                  {failure ? <ErrorNotice failure={failure} /> : null}
                </>
              )}
            </div>
          </div>

          <div className="flex flex-none flex-wrap items-center gap-2 border-t border-line bg-surface px-4 py-3 pb-[calc(0.75rem+var(--safe-bottom))] desk:px-5">
            {project ? (
              <Button variant="ghost" size="sm" className="text-err hover:bg-err-bg" onClick={() => setConfirmDelete(true)} disabled={busy || delegation.stage !== "manual"}>
                <Trash2 className="ic" aria-hidden="true" />
                {t("common.delete")}
              </Button>
            ) : null}
            <div className="ml-auto flex items-center gap-2">
              <Button onClick={close} disabled={busyVisible}>{t("common.cancel")}</Button>
              {delegation.stage === "brief" ? (
                <Button
                  variant="primary"
                  disabled={!delegation.ready || delegation.busy}
                  onClick={() =>
                    void delegation
                      .submit({
                        kind: "project",
                        editing: Boolean(project),
                        title: name.trim() ? `${t("projects.new.title")}：${name.trim()}` : t("projects.new.title"),
                        fields: [
                          { label: t("projects.field.name"), value: name },
                          { label: t("projects.field.description"), value: description.slice(0, 200) },
                        ],
                      })
                      .then(onClose)
                  }
                >
                  <Send className="ic" aria-hidden="true" />
                  {t("create.submit")}
                </Button>
              ) : delegation.stage === "pick" ? null : (
                <Button variant="primary" onClick={() => void save()} disabled={!name.trim() || busy}>
                  {busyVisible ? <MosaicSpinner size={14} /> : null}
                  {t("common.save")}
                </Button>
              )}
            </div>
          </div>
        </SheetContent>
      </Sheet>

      <ConfirmDialog
        open={confirmClose}
        onClose={() => setConfirmClose(false)}
        parent={t("nav.projects")}
        title={t("agent.leave.title")}
        body={t("projects.leave.body")}
        confirmLabel={t("agent.leave.discard")}
        danger
        onConfirm={() => { setConfirmClose(false); onClose(); }}
      />

      <ConfirmDialog
        open={confirmDelete}
        onClose={() => { setConfirmDelete(false); setDeleteFailure(null); }}
        parent={project?.name}
        title={t("projects.delete.title")}
        body={t("projects.delete.body", { name: project?.name ?? "" })}
        confirmLabel={t("common.delete")}
        danger
        busy={deleteVisible}
        failure={deleteFailure}
        onConfirm={() => void remove()}
      />
    </>
  );
}
