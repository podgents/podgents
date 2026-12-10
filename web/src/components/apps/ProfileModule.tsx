import { useEffect, useMemo, useState, type FormEvent } from "react";
import { Container, GitBranch, RotateCcw, Save } from "lucide-react";

import { ErrorNotice } from "@/components/ErrorNotice";
import { AppMark, trunkBranchOf } from "@/components/apps/shared";
import { AvatarPicker } from "@/components/avatars/AvatarPicker";
import { memberName } from "@/components/settings/shared";
import { MosaicSpinner } from "@/components/gent/MosaicSpinner";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardHeader, CardTitle } from "@/components/ui/card";
import { Checkbox } from "@/components/ui/checkbox";
import { FormField } from "@/components/ui/form-field";
import { Input } from "@/components/ui/input";
import { Segmented } from "@/components/ui/segmented";
import { Select, SelectContent, SelectGroup, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select";
import { Textarea } from "@/components/ui/textarea";
import { useToast } from "@/components/ui/toast";
import { useProjects } from "@/hooks/useCatalog";
import { useDeliveryConnections } from "@/hooks/useDelivery";
import { useMembers } from "@/hooks/useMembers";
import { canManageProject } from "@/lib/catalog";
import { updateApp, type App, type AppSource, type WorkloadKind } from "@/lib/delivery";
import { ApiFailure } from "@/lib/errors";
import { useI18n } from "@/lib/i18n";
import { useSession } from "@/lib/session";

const NONE = "__none__";

interface ProfileDraft {
  name: string;
  description: string;
  ownerId: string;
  avatar: string;
  projectIds: string[];
  servicePort: string;
  serviceName: string;
  workloadKind: WorkloadKind;
  source: AppSource;
  gitConnectionId: string;
  repository: string;
  trunkBranch: string;
  dockerfilePath: string;
  contextDir: string;
  buildCommand: string;
  registryConnectionId: string;
  imageRepository: string;
  imageConnectionId: string;
  imageReference: string;
  platform: string;
}

function draftFromApp(app: App): ProfileDraft {
  return {
    name: app.name,
    description: app.description ?? "",
    ownerId: app.owner_id,
    avatar: app.avatar ?? "",
    projectIds: [...(app.project_ids ?? [])],
    servicePort: String(app.service_port || 8080),
    serviceName: app.service_name ?? "",
    workloadKind: app.workload_kind ?? "deployment",
    source: app.source,
    gitConnectionId: app.git?.connection_id ?? app.source_connection_id ?? "",
    repository: app.git?.repository ?? "",
    trunkBranch: trunkBranchOf(app) || "main",
    dockerfilePath: app.git?.dockerfile_path ?? "Dockerfile",
    contextDir: app.git?.context_dir ?? ".",
    buildCommand: app.git?.build_command ?? "",
    registryConnectionId: app.git?.registry_connection_id ?? "",
    imageRepository: app.git?.image_repository ?? "",
    imageConnectionId: app.image?.connection_id ?? app.source_connection_id ?? "",
    imageReference: app.image?.reference ?? "",
    platform: app.image?.platform ?? "",
  };
}

/** Application profile module shared across all environments. */
export function ProfileModule({
  app,
  canEdit,
  onSaved,
}: {
  app: App;
  canEdit: boolean;
  onSaved: () => void;
}) {
  const { t } = useI18n();
  const session = useSession();
  const { toast } = useToast();
  const { members } = useMembers(session.config);
  const projectsState = useProjects(session.config);
  const archivedProjectsState = useProjects(session.config, true);
  const connectionsState = useDeliveryConnections(session.config);

  const initial = useMemo(() => draftFromApp(app), [app]);
  const [draft, setDraft] = useState<ProfileDraft>(initial);
  const [saving, setSaving] = useState(false);
  const [failure, setFailure] = useState<ApiFailure | null>(null);

  useEffect(() => {
    setDraft(initial);
    setFailure(null);
  }, [initial]);

  const dirty = JSON.stringify(draft) !== JSON.stringify(initial);
  const gitConnections = (connectionsState.data ?? []).filter((c) => c.kind === "git");
  const registryConnections = (connectionsState.data ?? []).filter((c) => c.kind === "registry");
  const projects = useMemo(() => {
    const active = projectsState.data ?? [];
    const activeIds = new Set(active.map((p) => p.id));
    const linked = new Set([...(app.project_ids ?? []), ...draft.projectIds]);
    const archivedLinked = (archivedProjectsState.data ?? []).filter(
      (p) => !activeIds.has(p.id) && linked.has(p.id),
    );
    return [...active, ...archivedLinked];
  }, [projectsState.data, archivedProjectsState.data, app.project_ids, draft.projectIds]);

  const patch = (updates: Partial<ProfileDraft>) => setDraft((cur) => ({ ...cur, ...updates }));

  const save = async (event?: FormEvent) => {
    event?.preventDefault();
    if (!canEdit || !dirty || saving) return;
    setSaving(true);
    setFailure(null);
    try {
      await updateApp(
        session.config,
        session.config.workspaceId ?? "",
        app.id,
        {
          name: draft.name.trim(),
          description: draft.description.trim(),
          owner_id: draft.ownerId,
          avatar: draft.avatar,
          project_ids: draft.projectIds,
          service_port: Number(draft.servicePort) || 8080,
          service_name: draft.serviceName.trim(),
          workload_kind: draft.workloadKind,
          source: draft.source,
          trunk_branch: draft.source === "git" ? draft.trunkBranch.trim() || "main" : "",
          git:
            draft.source === "git"
              ? {
                  connection_id: draft.gitConnectionId || undefined,
                  repository: draft.repository.trim(),
                  branch: draft.trunkBranch.trim() || "main",
                  dockerfile_path: draft.dockerfilePath.trim() || "Dockerfile",
                  context_dir: draft.contextDir.trim() || ".",
                  build_command: draft.buildCommand.trim() || undefined,
                  registry_connection_id: draft.registryConnectionId || undefined,
                  image_repository: draft.imageRepository.trim(),
                }
              : undefined,
          image:
            draft.source === "image"
              ? {
                  connection_id: draft.imageConnectionId || undefined,
                  reference: draft.imageReference.trim(),
                  platform: draft.platform.trim() || undefined,
                }
              : undefined,
        },
        app.version,
      );
      toast({ message: t("apps.profile.saved") });
      onSaved();
    } catch (error) {
      setFailure(error instanceof ApiFailure ? error : null);
    } finally {
      setSaving(false);
    }
  };

  return (
    <form onSubmit={save} className="flex flex-col gap-4 animate-rise">
      <div className="grid gap-4 lg:grid-cols-2">
        <Card>
          <CardHeader>
            <CardTitle>{t("apps.profile.basic")}</CardTitle>
          </CardHeader>
          <CardContent className="flex flex-col gap-4">
            <div className="flex items-start gap-4">
              <AvatarPicker
                value={draft.avatar}
                name={draft.name || app.name}
                disabled={!canEdit}
                fallback={<AppMark size={48} />}
                onChange={(avatar) => patch({ avatar })}
              />
              <FormField label={t("apps.form.name")} htmlFor="profile-name" className="min-w-0 flex-1">
                <Input
                  id="profile-name"
                  value={draft.name}
                  disabled={!canEdit}
                  onChange={(e) => patch({ name: e.target.value })}
                />
              </FormField>
            </div>

            <FormField label={t("apps.form.description")} htmlFor="profile-desc">
              <Textarea
                id="profile-desc"
                rows={3}
                value={draft.description}
                disabled={!canEdit}
                onChange={(e) => patch({ description: e.target.value })}
              />
            </FormField>

            <div className="grid gap-3 sm:grid-cols-2">
              <FormField label={t("apps.form.owner")} htmlFor="profile-owner">
                <Select value={draft.ownerId} disabled={!canEdit} onValueChange={(ownerId) => patch({ ownerId })}>
                  <SelectTrigger id="profile-owner">
                    <SelectValue />
                  </SelectTrigger>
                  <SelectContent>
                    <SelectGroup>
                      {members.map((member) => (
                        <SelectItem key={member.user_id} value={member.user_id}>
                          {memberName(member)}
                        </SelectItem>
                      ))}
                    </SelectGroup>
                  </SelectContent>
                </Select>
              </FormField>

              <FormField label={t("apps.form.port")} htmlFor="profile-port">
                <Input
                  id="profile-port"
                  type="number"
                  min={1}
                  max={65535}
                  value={draft.servicePort}
                  disabled={!canEdit}
                  onChange={(e) => patch({ servicePort: e.target.value })}
                />
              </FormField>

              <FormField label={t("apps.form.serviceName")} htmlFor="profile-svc-name">
                <Input
                  id="profile-svc-name"
                  value={draft.serviceName}
                  disabled={!canEdit}
                  placeholder={t("apps.form.serviceNamePlaceholder")}
                  spellCheck={false}
                  className="font-mono text-mini"
                  onChange={(e) => patch({ serviceName: e.target.value })}
                />
              </FormField>

              <FormField label={t("apps.form.workloadKind")} htmlFor="profile-workload-kind">
                <Select
                  value={draft.workloadKind}
                  disabled={!canEdit}
                  onValueChange={(v) => patch({ workloadKind: v as WorkloadKind })}
                >
                  <SelectTrigger id="profile-workload-kind">
                    <SelectValue />
                  </SelectTrigger>
                  <SelectContent>
                    <SelectGroup>
                      <SelectItem value="deployment">{t("apps.workload.deployment")}</SelectItem>
                      <SelectItem value="statefulset">{t("apps.workload.statefulset")}</SelectItem>
                    </SelectGroup>
                  </SelectContent>
                </Select>
              </FormField>
            </div>

            {projects.length > 0 ? (
              <div className="flex flex-col gap-1.5">
                <span className="text-mini font-medium text-ink-2">{t("apps.form.projects")}</span>
                <div className="flex flex-wrap gap-2">
                  {projects
                    .filter((project) => draft.projectIds.includes(project.id) || (!project.archived_at && canManageProject(session, project)))
                    .map((project) => {
                      const checked = draft.projectIds.includes(project.id);
                      const projectDisabled = !canEdit || Boolean(project.archived_at) || !canManageProject(session, project);
                      return (
                        <label
                          key={project.id}
                          className="inline-flex cursor-pointer items-center gap-1.5 rounded-sm border border-line bg-surface px-2.5 py-1 text-mini text-ink-2 transition-colors hover:border-line-2"
                        >
                          <Checkbox
                            checked={checked}
                            disabled={projectDisabled}
                            onCheckedChange={() =>
                              patch({
                                projectIds: checked
                                  ? draft.projectIds.filter((id) => id !== project.id)
                                  : [...draft.projectIds, project.id],
                              })
                            }
                          />
                          <span>{project.name}</span>
                          {project.archived_at ? (
                            <span className="text-micro text-ink-4">({t("projects.status.archived")})</span>
                          ) : null}
                        </label>
                      );
                    })}
                </div>
              </div>
            ) : null}
          </CardContent>
        </Card>

        <Card>
          <CardHeader className="flex-row items-center justify-between gap-2">
            <CardTitle>{t("apps.profile.delivery")}</CardTitle>
            <Segmented<AppSource>
              value={draft.source}
              onValueChange={(source) => (canEdit ? patch({ source }) : undefined)}
              size="sm"
              label={t("apps.profile.delivery")}
              options={[
                {
                  value: "git",
                  label: (
                    <span className="inline-flex items-center gap-1.5">
                      <GitBranch className="h-3.5 w-3.5" aria-hidden="true" />
                      Git
                    </span>
                  ),
                },
                {
                  value: "image",
                  label: (
                    <span className="inline-flex items-center gap-1.5">
                      <Container className="h-3.5 w-3.5" aria-hidden="true" />
                      {t("apps.filter.image")}
                    </span>
                  ),
                },
              ]}
            />
          </CardHeader>
          <CardContent className="flex flex-col gap-3">
            {draft.source === "git" ? (
              <div className="grid gap-3 sm:grid-cols-2">
                <FormField label={t("apps.form.repository")} htmlFor="profile-repo" className="sm:col-span-2">
                  <Input
                    id="profile-repo"
                    value={draft.repository}
                    disabled={!canEdit}
                    spellCheck={false}
                    onChange={(e) => patch({ repository: e.target.value })}
                  />
                </FormField>

                <FormField label={t("apps.profile.trunkBranch")} htmlFor="profile-trunk">
                  <Input
                    id="profile-trunk"
                    value={draft.trunkBranch}
                    disabled={!canEdit}
                    spellCheck={false}
                    onChange={(e) => patch({ trunkBranch: e.target.value })}
                  />
                </FormField>

                <FormField label={t("apps.form.connection")} htmlFor="profile-git-conn">
                  <Select
                    value={draft.gitConnectionId || NONE}
                    disabled={!canEdit}
                    onValueChange={(v) => patch({ gitConnectionId: v === NONE ? "" : v })}
                  >
                    <SelectTrigger id="profile-git-conn">
                      <SelectValue />
                    </SelectTrigger>
                    <SelectContent>
                      <SelectGroup>
                        <SelectItem value={NONE}>—</SelectItem>
                        {gitConnections.map((c) => (
                          <SelectItem key={c.id} value={c.id}>
                            {c.name}
                          </SelectItem>
                        ))}
                      </SelectGroup>
                    </SelectContent>
                  </Select>
                </FormField>

                <FormField label="Dockerfile" htmlFor="profile-dockerfile">
                  <Input
                    id="profile-dockerfile"
                    value={draft.dockerfilePath}
                    disabled={!canEdit}
                    spellCheck={false}
                    onChange={(e) => patch({ dockerfilePath: e.target.value })}
                  />
                </FormField>

                <FormField label={t("apps.form.context")} htmlFor="profile-context">
                  <Input
                    id="profile-context"
                    value={draft.contextDir}
                    disabled={!canEdit}
                    spellCheck={false}
                    onChange={(e) => patch({ contextDir: e.target.value })}
                  />
                </FormField>

                <FormField label={t("apps.form.imageRepository")} htmlFor="profile-img-repo">
                  <Input
                    id="profile-img-repo"
                    value={draft.imageRepository}
                    disabled={!canEdit}
                    spellCheck={false}
                    onChange={(e) => patch({ imageRepository: e.target.value })}
                  />
                </FormField>

                <FormField label={t("apps.form.registry")} htmlFor="profile-reg-conn">
                  <Select
                    value={draft.registryConnectionId || NONE}
                    disabled={!canEdit}
                    onValueChange={(v) => patch({ registryConnectionId: v === NONE ? "" : v })}
                  >
                    <SelectTrigger id="profile-reg-conn">
                      <SelectValue />
                    </SelectTrigger>
                    <SelectContent>
                      <SelectGroup>
                        <SelectItem value={NONE}>—</SelectItem>
                        {registryConnections.map((c) => (
                          <SelectItem key={c.id} value={c.id}>
                            {c.name}
                          </SelectItem>
                        ))}
                      </SelectGroup>
                    </SelectContent>
                  </Select>
                </FormField>

                <FormField label={t("apps.form.buildCommand")} htmlFor="profile-build-cmd" className="sm:col-span-2">
                  <Input
                    id="profile-build-cmd"
                    value={draft.buildCommand}
                    disabled={!canEdit}
                    spellCheck={false}
                    onChange={(e) => patch({ buildCommand: e.target.value })}
                  />
                </FormField>
              </div>
            ) : (
              <div className="grid gap-3 sm:grid-cols-2">
                <FormField label={t("apps.form.imageReference")} htmlFor="profile-img-ref" className="sm:col-span-2">
                  <Input
                    id="profile-img-ref"
                    value={draft.imageReference}
                    disabled={!canEdit}
                    spellCheck={false}
                    onChange={(e) => patch({ imageReference: e.target.value })}
                  />
                </FormField>

                <FormField label={t("apps.form.registry")} htmlFor="profile-img-conn">
                  <Select
                    value={draft.imageConnectionId || NONE}
                    disabled={!canEdit}
                    onValueChange={(v) => patch({ imageConnectionId: v === NONE ? "" : v })}
                  >
                    <SelectTrigger id="profile-img-conn">
                      <SelectValue />
                    </SelectTrigger>
                    <SelectContent>
                      <SelectGroup>
                        <SelectItem value={NONE}>—</SelectItem>
                        {registryConnections.map((c) => (
                          <SelectItem key={c.id} value={c.id}>
                            {c.name}
                          </SelectItem>
                        ))}
                      </SelectGroup>
                    </SelectContent>
                  </Select>
                </FormField>

                <FormField label={t("apps.form.platform")} htmlFor="profile-platform">
                  <Input
                    id="profile-platform"
                    value={draft.platform}
                    disabled={!canEdit}
                    spellCheck={false}
                    placeholder="linux/amd64"
                    onChange={(e) => patch({ platform: e.target.value })}
                  />
                </FormField>
              </div>
            )}
          </CardContent>
        </Card>
      </div>

      {failure ? <ErrorNotice failure={failure} /> : null}

      {canEdit && dirty ? (
        <div className="sticky bottom-4 z-10 flex flex-wrap items-center justify-end gap-2 rounded-xl border border-line bg-surface/95 px-4 py-3 shadow-sm backdrop-blur animate-rise">
          <Button type="button" variant="ghost" size="sm" onClick={() => setDraft(initial)} disabled={saving}>
            <RotateCcw className="ic h-3.5 w-3.5" aria-hidden="true" />
            {t("common.cancel")}
          </Button>
          <Button type="submit" variant="primary" size="sm" disabled={saving}>
            {saving ? <MosaicSpinner size={14} /> : <Save className="ic h-3.5 w-3.5" aria-hidden="true" />}
            {t("common.save")}
          </Button>
        </div>
      ) : null}
    </form>
  );
}
