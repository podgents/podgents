import { useEffect, useState, type FormEvent } from "react";
import { Container, GitBranch } from "lucide-react";

import { ErrorNotice } from "@/components/ErrorNotice";
import { MosaicSpinner } from "@/components/gent/MosaicSpinner";
import { Button } from "@/components/ui/button";
import { Checkbox } from "@/components/ui/checkbox";
import { FormField } from "@/components/ui/form-field";
import { Input } from "@/components/ui/input";
import { Segmented } from "@/components/ui/segmented";
import { Select, SelectContent, SelectGroup, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select";
import { Sheet, SheetContent, SheetFooter, SheetHeader, SheetTitle } from "@/components/ui/sheet";
import { Textarea } from "@/components/ui/textarea";
import { useToast } from "@/components/ui/toast";
import { useProjects } from "@/hooks/useCatalog";
import { useDeliveryConnections } from "@/hooks/useDelivery";
import { useMembers } from "@/hooks/useMembers";
import { memberName } from "@/components/settings/shared";
import { canManageProject } from "@/lib/catalog";
import { createApp, type App, type AppSource, type WorkloadKind } from "@/lib/delivery";
import { ApiFailure } from "@/lib/errors";
import { useI18n } from "@/lib/i18n";
import { useSession } from "@/lib/session";

const NONE = "__none__";

/** Side sheet for creating a new application with either Git or Image delivery source. */
export function AppCreateSheet({
  open,
  initialSource = "git",
  onClose,
  onSaved,
}: {
  open: boolean;
  initialSource?: AppSource;
  onClose: () => void;
  onSaved: (app: App) => void;
}) {
  const { t } = useI18n();
  const session = useSession();
  const { toast } = useToast();
  const { members } = useMembers(session.config);
  const projectsState = useProjects(session.config);
  const connectionsState = useDeliveryConnections(session.config);

  const [name, setName] = useState("");
  const [description, setDescription] = useState("");
  const [ownerId, setOwnerId] = useState("");
  const [projectIds, setProjectIds] = useState<string[]>([]);
  const [source, setSource] = useState<AppSource>(initialSource);
  const [servicePort, setServicePort] = useState("8080");
  const [serviceName, setServiceName] = useState("");
  const [workloadKind, setWorkloadKind] = useState<WorkloadKind>("deployment");

  // Git fields
  const [gitConnectionId, setGitConnectionId] = useState("");
  const [repository, setRepository] = useState("");
  const [trunkBranch, setTrunkBranch] = useState("main");
  const [dockerfilePath, setDockerfilePath] = useState("Dockerfile");
  const [contextDir, setContextDir] = useState(".");
  const [registryConnectionId, setRegistryConnectionId] = useState("");
  const [imageRepository, setImageRepository] = useState("");

  // Image fields
  const [imageConnectionId, setImageConnectionId] = useState("");
  const [imageReference, setImageReference] = useState("");
  const [platform, setPlatform] = useState("");

  const [saving, setSaving] = useState(false);
  const [failure, setFailure] = useState<ApiFailure | null>(null);

  useEffect(() => {
    if (!open) return;
    setName("");
    setDescription("");
    setOwnerId(session.user?.id ?? "");
    setProjectIds([]);
    setSource(initialSource);
    setServicePort("8080");
    setServiceName("");
    setWorkloadKind("deployment");
    setGitConnectionId("");
    setRepository("");
    setTrunkBranch("main");
    setDockerfilePath("Dockerfile");
    setContextDir(".");
    setRegistryConnectionId("");
    setImageRepository("");
    setImageConnectionId("");
    setImageReference("");
    setPlatform("");
    setFailure(null);
  }, [open, initialSource, session.user?.id]);

  const gitConnections = (connectionsState.data ?? []).filter((c) => c.kind === "git");
  const registryConnections = (connectionsState.data ?? []).filter((c) => c.kind === "registry");
  const projects = (projectsState.data ?? []).filter((project) => canManageProject(session, project));

  const valid =
    Boolean(name.trim()) &&
    (source === "git"
      ? Boolean(repository.trim()) && Boolean(trunkBranch.trim()) && Boolean(imageRepository.trim())
      : Boolean(imageReference.trim()));

  const submit = async (event?: FormEvent) => {
    event?.preventDefault();
    if (!valid || saving) return;
    setSaving(true);
    setFailure(null);
    try {
      const created = await createApp(session.config, session.config.workspaceId ?? "", {
        name: name.trim(),
        description: description.trim(),
        owner_id: ownerId || undefined,
        project_ids: projectIds,
        source,
        trunk_branch: source === "git" ? trunkBranch.trim() || "main" : undefined,
        service_port: Number(servicePort) || 8080,
        service_name: serviceName.trim() || undefined,
        workload_kind: workloadKind,
        git:
          source === "git"
            ? {
                connection_id: gitConnectionId || undefined,
                repository: repository.trim(),
                branch: trunkBranch.trim() || "main",
                dockerfile_path: dockerfilePath.trim() || "Dockerfile",
                context_dir: contextDir.trim() || ".",
                registry_connection_id: registryConnectionId || undefined,
                image_repository: imageRepository.trim(),
              }
            : undefined,
        image:
          source === "image"
            ? {
                connection_id: imageConnectionId || undefined,
                reference: imageReference.trim(),
                platform: platform.trim() || undefined,
              }
            : undefined,
      });
      toast({ message: t("apps.form.created") });
      onSaved(created);
      onClose();
    } catch (error) {
      setFailure(error instanceof ApiFailure ? error : null);
    } finally {
      setSaving(false);
    }
  };

  return (
    <Sheet open={open} onOpenChange={(next) => (!next ? onClose() : undefined)}>
      <SheetContent className="flex w-full flex-col gap-0 p-0 desk:w-[min(96vw,540px)]">
        <SheetHeader className="border-b border-line px-4 pb-3.5 pt-[calc(1rem+var(--safe-top))] desk:px-5 desk:py-4">
          <SheetTitle>{t("apps.new")}</SheetTitle>
        </SheetHeader>

        <form onSubmit={submit} className="flex flex-1 flex-col gap-4 overflow-y-auto px-4 py-4 pb-[calc(1rem+var(--safe-bottom))] desk:px-5">
          <div className="grid gap-3 sm:grid-cols-2">
            <FormField label={t("apps.form.name")} htmlFor="app-new-name" className="sm:col-span-2">
              <Input
                id="app-new-name"
                value={name}
                onChange={(e) => setName(e.target.value)}
                placeholder="checkout-api"
                autoFocus
              />
            </FormField>

            <FormField label={t("apps.form.description")} htmlFor="app-new-desc" className="sm:col-span-2">
              <Textarea
                id="app-new-desc"
                rows={2}
                value={description}
                onChange={(e) => setDescription(e.target.value)}
              />
            </FormField>

            <FormField label={t("apps.form.owner")} htmlFor="app-new-owner">
              <Select value={ownerId} onValueChange={setOwnerId}>
                <SelectTrigger id="app-new-owner">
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

            <FormField label={t("apps.form.port")} htmlFor="app-new-port">
              <Input
                id="app-new-port"
                type="number"
                min={1}
                max={65535}
                value={servicePort}
                onChange={(e) => setServicePort(e.target.value)}
              />
            </FormField>

            <FormField label={t("apps.form.serviceName")} htmlFor="app-new-svc">
              <Input
                id="app-new-svc"
                value={serviceName}
                onChange={(e) => setServiceName(e.target.value)}
                placeholder={t("apps.form.serviceNamePlaceholder")}
                spellCheck={false}
                className="font-mono text-mini"
              />
            </FormField>

            <FormField label={t("apps.form.workloadKind")} htmlFor="app-new-kind">
              <Select value={workloadKind} onValueChange={(v) => setWorkloadKind(v as WorkloadKind)}>
                <SelectTrigger id="app-new-kind">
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
                {projects.map((project) => {
                  const checked = projectIds.includes(project.id);
                  return (
                    <label
                      key={project.id}
                      className="inline-flex cursor-pointer items-center gap-1.5 rounded-sm border border-line bg-surface px-2.5 py-1 text-mini text-ink-2"
                    >
                      <Checkbox
                        checked={checked}
                        onCheckedChange={() =>
                          setProjectIds((cur) =>
                            cur.includes(project.id) ? cur.filter((id) => id !== project.id) : [...cur, project.id],
                          )
                        }
                      />
                      <span>{project.name}</span>
                    </label>
                  );
                })}
              </div>
            </div>
          ) : null}

          <div className="flex flex-col gap-3 border-t border-line pt-4">
            <Segmented<AppSource>
              value={source}
              onValueChange={setSource}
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

            {source === "git" ? (
              <div className="grid gap-3 sm:grid-cols-2">
                <FormField label={t("apps.form.repository")} htmlFor="app-new-repo" className="sm:col-span-2">
                  <Input
                    id="app-new-repo"
                    value={repository}
                    onChange={(e) => setRepository(e.target.value)}
                    placeholder="https://github.com/org/repo.git"
                    spellCheck={false}
                  />
                </FormField>

                <FormField label={t("apps.profile.trunkBranch")} htmlFor="app-new-trunk">
                  <Input
                    id="app-new-trunk"
                    value={trunkBranch}
                    onChange={(e) => setTrunkBranch(e.target.value)}
                    placeholder="main"
                    spellCheck={false}
                  />
                </FormField>

                <FormField label={t("apps.form.connection")} htmlFor="app-new-git-conn">
                  <Select value={gitConnectionId || NONE} onValueChange={(v) => setGitConnectionId(v === NONE ? "" : v)}>
                    <SelectTrigger id="app-new-git-conn">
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

                <FormField label="Dockerfile" htmlFor="app-new-dockerfile">
                  <Input
                    id="app-new-dockerfile"
                    value={dockerfilePath}
                    onChange={(e) => setDockerfilePath(e.target.value)}
                    spellCheck={false}
                  />
                </FormField>

                <FormField label={t("apps.form.context")} htmlFor="app-new-ctx">
                  <Input
                    id="app-new-ctx"
                    value={contextDir}
                    onChange={(e) => setContextDir(e.target.value)}
                    spellCheck={false}
                  />
                </FormField>

                <FormField label={t("apps.form.imageRepository")} htmlFor="app-new-img-repo">
                  <Input
                    id="app-new-img-repo"
                    value={imageRepository}
                    onChange={(e) => setImageRepository(e.target.value)}
                    placeholder="ghcr.io/org/app"
                    spellCheck={false}
                  />
                </FormField>

                <FormField label={t("apps.form.registry")} htmlFor="app-new-reg-conn">
                  <Select
                    value={registryConnectionId || NONE}
                    onValueChange={(v) => setRegistryConnectionId(v === NONE ? "" : v)}
                  >
                    <SelectTrigger id="app-new-reg-conn">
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
              </div>
            ) : (
              <div className="grid gap-3 sm:grid-cols-2">
                <FormField label={t("apps.form.imageReference")} htmlFor="app-new-img-ref" className="sm:col-span-2">
                  <Input
                    id="app-new-img-ref"
                    value={imageReference}
                    onChange={(e) => setImageReference(e.target.value)}
                    placeholder="ghcr.io/org/app:latest"
                    spellCheck={false}
                  />
                </FormField>

                <FormField label={t("apps.form.registry")} htmlFor="app-new-img-conn">
                  <Select
                    value={imageConnectionId || NONE}
                    onValueChange={(v) => setImageConnectionId(v === NONE ? "" : v)}
                  >
                    <SelectTrigger id="app-new-img-conn">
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

                <FormField label={t("apps.form.platform")} htmlFor="app-new-platform">
                  <Input
                    id="app-new-platform"
                    value={platform}
                    onChange={(e) => setPlatform(e.target.value)}
                    placeholder="linux/amd64"
                    spellCheck={false}
                  />
                </FormField>
              </div>
            )}
          </div>

          {failure ? <ErrorNotice failure={failure} /> : null}
        </form>

        <SheetFooter className="border-t border-line px-5 py-3">
          <Button variant="ghost" onClick={onClose}>
            {t("common.cancel")}
          </Button>
          <Button variant="primary" disabled={!valid || saving} onClick={() => void submit()}>
            {saving ? <MosaicSpinner size={14} /> : null}
            {t("common.create")}
          </Button>
        </SheetFooter>
      </SheetContent>
    </Sheet>
  );
}
