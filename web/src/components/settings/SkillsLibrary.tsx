import { useEffect, useMemo, useState } from "react";
import { ArrowUpCircle, Download, Link2, Pencil, Plus, RefreshCw, Trash2 } from "lucide-react";

import { activeMachines } from "@/components/agents/runtime";
import { EmptyState } from "@/components/EmptyState";
import { ErrorNotice } from "@/components/ErrorNotice";
import { ConfirmDialog } from "@/components/settings/shared";
import { SkillDialog } from "@/components/skills/SkillDialog";
import { Button } from "@/components/ui/button";
import { Card, CardHeader, CardTitle } from "@/components/ui/card";
import { FormField } from "@/components/ui/form-field";
import { Input } from "@/components/ui/input";
import { Modal } from "@/components/ui/modal";
import { Pill, Tag } from "@/components/ui/pill";
import { Select, SelectContent, SelectGroup, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select";
import { Checkbox } from "@/components/ui/checkbox";
import { Switch } from "@/components/ui/switch";
import { StatePanel } from "@/components/ui/state-panel";
import { useToast } from "@/components/ui/toast";
import { useMachines, useRuntimeSkills, useSkills } from "@/hooks/useCatalog";
import {
  applySkillUpdate,
  checkSkillUpdate,
  checkSkillUpdates,
  deleteSkill,
  importRuntimeSkills,
  importSkill,
  linkSkillSource,
  updateSkill,
  type ImportOnConflict,
  type Machine,
  type Skill,
  type SkillSource,
} from "@/lib/catalog";
import { ApiFailure } from "@/lib/errors";
import { useFormat } from "@/lib/useFormat";
import { useI18n, type Translate } from "@/lib/i18n";
import { useSession } from "@/lib/session";
import { cn } from "@/lib/cn";

const CONFLICTS: ImportOnConflict[] = ["fail", "overwrite", "rename", "skip"];
const SOURCE_TONE: Record<SkillSource, "neutral" | "info" | "brand"> = {
  manual: "neutral",
  repo: "info",
  runtime: "brand",
  builtin: "brand",
};

/**
 * Workspace-level skills library.
 *
 * Manages workspace skills: created manually, or imported from a repo or a machine's runtime skills.
 * Import only copies content and records the source; versioning, binding and deletion behave the same
 * as manually created skills. Skills with the same name are not overwritten by default.
 */
export function SkillsLibrary() {
  const session = useSession();
  const { t } = useI18n();
  const format = useFormat();
  const { toast } = useToast();
  const skillsState = useSkills(session.config);
  const machinesState = useMachines(session.config);
  const canManage = session.can("workspace.skill.manage");
  const [editing, setEditing] = useState<Skill | "new" | null>(null);
  const [linking, setLinking] = useState<Skill | null>(null);
  const [importMode, setImportMode] = useState<"repo" | "runtime" | null>(null);
  const [deleting, setDeleting] = useState<Skill | null>(null);
  const [toggling, setToggling] = useState<string | null>(null);
  const [checkingAll, setCheckingAll] = useState(false);
  const [checkingId, setCheckingId] = useState<string | null>(null);
  const [updatingId, setUpdatingId] = useState<string | null>(null);
  const skills = skillsState.data ?? [];

  // The switch only changes the sync policy for catalog-sourced content and creates no new version; on failure, keep the original state and surface the reason.
  const toggleAutoUpdate = async (skill: Skill, next: boolean) => {
    if (!session.config.workspaceId) return;
    setToggling(skill.id);
    try {
      await updateSkill(session.config, session.config.workspaceId, skill.id, { auto_update: next }, skill.version);
      skillsState.reload();
    } catch (error) {
      toast({
        message: error instanceof ApiFailure ? t(error.messageKey) : t("error.unavailable"),
        tone: "error",
      });
    } finally {
      setToggling(null);
    }
  };

  const checkAllUpdates = async () => {
    if (!session.config.workspaceId) return;
    setCheckingAll(true);
    try {
      const updated = await checkSkillUpdates(session.config, session.config.workspaceId);
      const count = updated.filter((item) => item.update_available).length;
      skillsState.reload();
      toast({
        message: count > 0 ? t("settings.skills.checkedFound", { count }) : t("settings.skills.checkedNone"),
      });
    } catch (error) {
      toast({
        message: error instanceof ApiFailure ? t(error.messageKey) : t("error.unavailable"),
        tone: "error",
      });
    } finally {
      setCheckingAll(false);
    }
  };

  const checkOneUpdate = async (skill: Skill) => {
    if (!session.config.workspaceId) return;
    setCheckingId(skill.id);
    try {
      const checked = await checkSkillUpdate(session.config, session.config.workspaceId, skill.id);
      skillsState.reload();
      if (checked.last_check_error) {
        toast({ message: syncFailureLabel(t, checked.last_check_error), tone: "error" });
      } else if (checked.update_available) {
        toast({ message: t("settings.skills.checkedFound", { count: 1 }) });
      } else {
        toast({ message: t("settings.skills.upToDate", { name: skill.name }) });
      }
    } catch (error) {
      toast({
        message: error instanceof ApiFailure ? t(error.messageKey) : t("error.unavailable"),
        tone: "error",
      });
    } finally {
      setCheckingId(null);
    }
  };

  const applyOneUpdate = async (skill: Skill) => {
    if (!session.config.workspaceId) return;
    setUpdatingId(skill.id);
    try {
      const updated = await applySkillUpdate(session.config, session.config.workspaceId, skill.id, skill.version);
      skillsState.reload();
      toast({
        message: t("settings.skills.updated", { name: updated.name }),
      });
    } catch (error) {
      toast({
        message: error instanceof ApiFailure ? t(error.messageKey) : t("error.unavailable"),
        tone: "error",
      });
    } finally {
      setUpdatingId(null);
    }
  };

  return (
    <div className="flex flex-col gap-4">
      <Card>
        <CardHeader>
          <CardTitle>{t("settings.skills.title")}</CardTitle>
          {canManage ? (
            <div className="ml-auto flex flex-wrap items-center gap-2">
              {skills.length > 0 ? (
                <Button size="sm" disabled={checkingAll} onClick={() => void checkAllUpdates()}>
                  <RefreshCw className={cn("ic", checkingAll && "animate-spin")} aria-hidden="true" />
                  {t("settings.skills.checkUpdates")}
                </Button>
              ) : null}
              <Button size="sm" onClick={() => setImportMode("repo")}>
                <Download className="ic" aria-hidden="true" />
                {t("settings.skills.importRepo")}
              </Button>
              <Button size="sm" onClick={() => setImportMode("runtime")}>
                <Download className="ic" aria-hidden="true" />
                {t("settings.skills.importRuntime")}
              </Button>
              <Button size="sm" variant="primary" onClick={() => setEditing("new")}>
                <Plus className="ic" aria-hidden="true" />
                {t("settings.skills.create")}
              </Button>
            </div>
          ) : null}
        </CardHeader>

        {skillsState.failure ? (
          <div className="p-4">
            <ErrorNotice failure={skillsState.failure} onRetry={skillsState.reload} />
          </div>
        ) : skillsState.loading ? (
          <StatePanel kind="loading" title={t("common.loading")} />
        ) : skills.length === 0 ? (
          <EmptyState
            title={t("settings.skills.empty")}
            prop="tile"
            expression="idle"
            size="sm"
            className="py-8"
            action={
              canManage ? (
                <Button size="sm" variant="primary" onClick={() => setEditing("new")}>
                  <Plus className="ic" aria-hidden="true" />
                  {t("settings.skills.create")}
                </Button>
              ) : undefined
            }
          />
        ) : (
          <ul className="m-0 flex list-none flex-col p-0">
            {skills.map((skill) => {
              const hasSource = skill.is_builtin || skill.source !== "manual" || Boolean(skill.origin?.url);
              const failReason = skill.last_sync_status === "failed" ? skill.last_sync_error : skill.last_check_error;
              const failLabel =
                skill.last_sync_status === "failed"
                  ? t("settings.skills.syncFailed")
                  : skill.last_check_error
                    ? t("settings.skills.checkFailed")
                    : null;
              return (
                <li key={skill.id} className="border-t border-line-soft first:border-t-0">
                  <div className="flex flex-col gap-2.5 px-4 py-3 desk:flex-row desk:items-center desk:gap-3">
                    <span className="min-w-0 flex-1">
                      <span className="flex flex-wrap items-center gap-1.5">
                        <b className="min-w-0 truncate text-body font-semibold text-ink">{skill.name}</b>
                        {skill.upstream_version ? (
                          <Tag className="font-mono">{skill.upstream_version}</Tag>
                        ) : null}
                        {skill.update_available ? (
                          <Pill tone="info" size="sm">
                            {t("settings.skills.updateAvailable")}
                          </Pill>
                        ) : null}
                      </span>
                      {skill.description ? (
                        <span className="block truncate text-tiny text-ink-3">{skill.description}</span>
                      ) : null}
                    </span>
                    <div className="flex flex-wrap items-center gap-2 desk:flex-none">
                      {canManage && skill.update_available ? (
                        <Button
                          size="sm"
                          variant="primary"
                          disabled={updatingId === skill.id}
                          onClick={() => void applyOneUpdate(skill)}
                        >
                          <ArrowUpCircle className="ic" aria-hidden="true" />
                          {t("settings.skills.updateNow")}
                        </Button>
                      ) : null}
                      {canManage && !skill.is_builtin && skill.source !== "manual" && skill.source !== "builtin" ? (
                        <span
                          className="flex shrink-0 items-center gap-2 text-tiny text-ink-3"
                          title={
                            skill.auto_update
                              ? skill.last_synced_at
                                ? t("settings.skills.lastSynced", { time: format.relative(skill.last_synced_at) })
                                : t("settings.skills.awaitingSync")
                              : undefined
                          }
                        >
                          <Switch
                            checked={skill.auto_update}
                            disabled={toggling === skill.id}
                            aria-label={t("settings.skills.autoUpdate")}
                            onCheckedChange={(next) => void toggleAutoUpdate(skill, next)}
                          />
                          <span>{t("settings.skills.autoUpdate")}</span>
                        </span>
                      ) : null}
                      {failLabel ? (
                        <Pill tone="warn" size="sm" title={syncFailureLabel(t, failReason)}>
                          {failLabel}
                        </Pill>
                      ) : null}
                      <Pill tone={SOURCE_TONE[skill.source] ?? "neutral"} size="sm" title={skill.origin?.url}>
                        {t(`settings.skills.source.${skill.source}`)}
                      </Pill>
                      {canManage ? (
                        <div className="ml-auto flex items-center gap-0.5 desk:ml-0">
                          {hasSource ? (
                            <Button
                              size="icon"
                              variant="ghost"
                              aria-label={t("settings.skills.checkOne")}
                              title={t("settings.skills.checkOne")}
                              disabled={checkingId === skill.id}
                              onClick={() => void checkOneUpdate(skill)}
                            >
                              <RefreshCw className={cn("ic", checkingId === skill.id && "animate-spin")} aria-hidden="true" />
                            </Button>
                          ) : null}
                          {!skill.is_builtin ? (
                            <Button
                              size="icon"
                              variant="ghost"
                              aria-label={t("settings.skills.linkSource")}
                              title={skill.origin?.url ?? t("settings.skills.linkSource")}
                              onClick={() => setLinking(skill)}
                            >
                              <Link2 className="ic" aria-hidden="true" />
                            </Button>
                          ) : null}
                          <Button
                            size="icon"
                            variant="ghost"
                            aria-label={t("common.edit")}
                            title={t("common.edit")}
                            onClick={() => setEditing(skill)}
                          >
                            <Pencil className="ic" aria-hidden="true" />
                          </Button>
                          {!skill.is_builtin ? (
                            <Button
                              size="icon"
                              variant="ghost"
                              aria-label={t("common.delete")}
                              title={t("common.delete")}
                              onClick={() => setDeleting(skill)}
                            >
                              <Trash2 className="ic" aria-hidden="true" />
                            </Button>
                          ) : null}
                        </div>
                      ) : null}
                    </div>
                  </div>
                </li>
              );
            })}
          </ul>
        )}
      </Card>

      {editing ? (
        <SkillDialog
          config={session.config}
          skill={editing === "new" ? null : editing}
          onClose={() => setEditing(null)}
          onSaved={(saved) => {
            const created = editing === "new";
            setEditing(null);
            skillsState.reload();
            toast({
              message: t(created ? "agent.skills.created" : "agent.skills.saved", { version: saved.version }),
            });
          }}
          onDelete={(skill) => {
            setEditing(null);
            setDeleting(skill);
          }}
        />
      ) : null}

      {linking ? (
        <LinkSourceDialog
          skill={linking}
          onClose={() => setLinking(null)}
          onDone={() => {
            setLinking(null);
            skillsState.reload();
            toast({ message: t("settings.skills.sourceSaved") });
          }}
        />
      ) : null}

      {importMode === "repo" ? (
        <ImportRepoDialog
          open
          onClose={() => setImportMode(null)}
          onDone={(message) => {
            setImportMode(null);
            skillsState.reload();
            toast({ message });
          }}
        />
      ) : null}

      {importMode === "runtime" ? (
        <ImportRuntimeDialog
          open
        machines={activeMachines(machinesState.data)}
        machinesFailure={machinesState.failure}
        onReloadMachines={machinesState.reload}
        onClose={() => setImportMode(null)}
          onDone={(message) => {
            setImportMode(null);
            skillsState.reload();
            toast({ message });
          }}
        />
      ) : null}

      <ConfirmDialog
        open={Boolean(deleting)}
        onClose={() => setDeleting(null)}
        title={t("agent.skills.deleteTitle")}
        body={t("agent.skills.deleteBody", { name: deleting?.name ?? "" })}
        confirmLabel={t("common.delete")}
        danger
        onConfirm={async () => {
          if (!deleting) return;
          try {
            await deleteSkill(session.config, session.config.workspaceId ?? "", deleting.id, deleting.version);
            setDeleting(null);
            skillsState.reload();
            toast({ message: t("agent.skills.deleted"), tone: "default" });
          } catch (error) {
            toast({
              message: error instanceof ApiFailure ? t(error.messageKey) : t("error.unavailable"),
              tone: "error",
            });
          }
        }}
      />
    </div>
  );
}

/** Sync failures show only the cause, never the raw upstream error. */
function syncFailureLabel(t: Translate, code?: string): string {
  const known: Record<string, string> = {
    repo_fetch_failed: "settings.skills.sync.repoFetchFailed",
    runtime_skill_content_unavailable: "settings.skills.sync.runtimeUnavailable",
    runtime_skill_not_found: "settings.skills.sync.runtimeMissing",
    machine_not_found: "settings.skills.sync.machineMissing",
    url_unsupported: "settings.skills.sync.urlUnsupported",
    url_host_unsupported: "settings.skills.sync.urlUnsupported",
    skill_too_large: "settings.skills.sync.tooLarge",
    skill_content_empty: "settings.skills.sync.empty",
  };
  const key = code ? known[code] : undefined;
  return key ? t(key) : t("settings.skills.sync.failed");
}

/** Conflict policy for same-name skills; defaults to not overwriting. */
function ConflictSelect({ value, onChange }: { value: ImportOnConflict; onChange: (next: ImportOnConflict) => void }) {
  const { t } = useI18n();
  return (
    <Select value={value} onValueChange={(next) => onChange(next as ImportOnConflict)}>
      <SelectTrigger id="skill-conflict">
        <SelectValue />
      </SelectTrigger>
      <SelectContent>
        <SelectGroup>
          {CONFLICTS.map((item) => (
            <SelectItem key={item} value={item}>
              {t(`settings.skills.conflict.${item}`)}
            </SelectItem>
          ))}
        </SelectGroup>
      </SelectContent>
    </Select>
  );
}

function ImportRepoDialog({
  open,
  onClose,
  onDone,
}: {
  open: boolean;
  onClose: () => void;
  onDone: (message: string) => void;
}) {
  const session = useSession();
  const { t } = useI18n();
  const [url, setUrl] = useState("");
  const [allowCustom, setAllowCustom] = useState(false);
  const [onConflict, setOnConflict] = useState<ImportOnConflict>("fail");
  const [busy, setBusy] = useState(false);
  const [failure, setFailure] = useState<ApiFailure | null>(null);
  const [notice, setNotice] = useState<string | null>(null);

  if (!open) return null;

  const submit = async () => {
    if (!session.config.workspaceId) return;
    setBusy(true);
    setFailure(null);
    setNotice(null);
    try {
      const result = await importSkill(session.config, session.config.workspaceId, {
        source: "repo",
        url: url.trim(),
        allow_custom: allowCustom || undefined,
        on_conflict: onConflict,
      });
      if (result.status === "created" || result.status === "updated") {
        onDone(
          result.status === "created"
            ? t("settings.skills.imported", { name: result.skill?.name ?? "" })
            : t("settings.skills.updated", { name: result.skill?.name ?? "" }),
        );
        return;
      }
      setNotice(
        result.status === "skipped"
          ? t("settings.skills.skippedNotice", { name: result.existing_skill_name ?? "" })
          : t("settings.skills.conflictNotice", { name: result.existing_skill_name ?? "" }),
      );
    } catch (error_) {
      setFailure(error_ instanceof ApiFailure ? error_ : null);
    } finally {
      setBusy(false);
    }
  };

  return (
    <Modal
      open
      onClose={onClose}
      parent={t("nav.settings")}
      title={t("settings.skills.importRepoTitle")}
      footer={
        <>
          <Button onClick={onClose} disabled={busy}>
            {t("common.cancel")}
          </Button>
          <Button variant="primary" onClick={() => void submit()} disabled={busy || !url.trim()}>
            {t("settings.skills.importAction")}
          </Button>
        </>
      }
    >
      <div className="flex flex-col gap-3.5">
        <FormField label={t("settings.skills.url")} htmlFor="skill-import-url">
          <Input
            id="skill-import-url"
            value={url}
            maxLength={1024}
            placeholder={t("settings.skills.urlPlaceholder")}
            onChange={(event) => setUrl(event.target.value)}
          />
        </FormField>
        <label className="flex cursor-pointer items-center gap-2 text-small text-ink-2">
          <Checkbox checked={allowCustom} onCheckedChange={(next) => setAllowCustom(Boolean(next))} />
          <span>{t("settings.skills.allowCustomSource")}</span>
        </label>
        <FormField label={t("settings.skills.onConflict")} htmlFor="skill-conflict">
          <ConflictSelect value={onConflict} onChange={setOnConflict} />
        </FormField>
        {notice ? <p className="m-0 text-small text-warn">{notice}</p> : null}
        {failure ? <ErrorNotice failure={failure} /> : null}
      </div>
    </Modal>
  );
}

function LinkSourceDialog({
  skill,
  onClose,
  onDone,
}: {
  skill: Skill;
  onClose: () => void;
  onDone: () => void;
}) {
  const session = useSession();
  const { t } = useI18n();
  const [url, setUrl] = useState(skill.origin?.url ?? "");
  const [allowCustom, setAllowCustom] = useState(Boolean(skill.origin?.custom));
  const [busy, setBusy] = useState(false);
  const [failure, setFailure] = useState<ApiFailure | null>(null);

  const save = async (nextUrl: string) => {
    if (!session.config.workspaceId) return;
    setBusy(true);
    setFailure(null);
    try {
      await linkSkillSource(
        session.config,
        session.config.workspaceId,
        skill.id,
        { url: nextUrl.trim(), allow_custom: allowCustom || undefined },
        skill.version,
      );
      onDone();
    } catch (error_) {
      setFailure(error_ instanceof ApiFailure ? error_ : null);
    } finally {
      setBusy(false);
    }
  };

  return (
    <Modal
      open
      onClose={onClose}
      parent={skill.name}
      title={t("settings.skills.linkSourceTitle")}
      footer={
        <>
          {skill.origin?.url ? (
            <Button variant="danger" className="mr-auto" disabled={busy} onClick={() => void save("")}>
              {t("settings.skills.clearSource")}
            </Button>
          ) : null}
          <Button onClick={onClose} disabled={busy}>
            {t("common.cancel")}
          </Button>
          <Button variant="primary" disabled={busy || !url.trim()} onClick={() => void save(url)}>
            {t("common.save")}
          </Button>
        </>
      }
    >
      <div className="flex flex-col gap-3.5">
        <FormField label={t("settings.skills.url")} htmlFor="skill-link-url">
          <Input
            id="skill-link-url"
            value={url}
            maxLength={1024}
            placeholder={t("settings.skills.urlPlaceholder")}
            onChange={(event) => setUrl(event.target.value)}
          />
        </FormField>
        <label className="flex cursor-pointer items-center gap-2 text-small text-ink-2">
          <Checkbox checked={allowCustom} onCheckedChange={(next) => setAllowCustom(Boolean(next))} />
          <span>{t("settings.skills.allowCustomSource")}</span>
        </label>
        {failure ? <ErrorNotice failure={failure} /> : null}
      </div>
    </Modal>
  );
}

function ImportRuntimeDialog({
  open,
  machines,
  machinesFailure,
  onReloadMachines,
  onClose,
  onDone,
}: {
  open: boolean;
  machines: Machine[];
  machinesFailure: ApiFailure | null;
  onReloadMachines: () => void;
  onClose: () => void;
  onDone: (message: string) => void;
}) {
  const session = useSession();
  const { t } = useI18n();
  const [machineId, setMachineId] = useState("");
  const runtimeState = useRuntimeSkills(session.config, machineId);
  const [selected, setSelected] = useState<string[]>([]);
  const [onConflict, setOnConflict] = useState<ImportOnConflict>("fail");
  const [busy, setBusy] = useState(false);
  const [failure, setFailure] = useState<ApiFailure | null>(null);
  const [notice, setNotice] = useState<string | null>(null);

  // Preselect when there is only one machine: most workspaces have one, saving a click.
  useEffect(() => {
    if (!machineId && machines.length === 1) {
      setMachineId(machines[0]!.id);
    }
  }, [machineId, machines]);

  // The shared Agent Skills library is reported once per installed tool; import each path once.
  const skills = useMemo(() => {
    const seen = new Set<string>();
    return (runtimeState.data ?? []).filter((skill) => {
      if (seen.has(skill.path)) return false;
      seen.add(skill.path);
      return true;
    });
  }, [runtimeState.data]);

  if (!open) return null;

  const toggle = (path: string) => {
    setSelected((current) =>
      current.includes(path) ? current.filter((item) => item !== path) : [...current, path],
    );
  };

  const submit = async () => {
    if (!session.config.workspaceId || !machineId || selected.length === 0) return;
    setBusy(true);
    setFailure(null);
    setNotice(null);
    try {
      // Submit multiple items at once: the server fetches contents from the machine in batches instead of pulling all skill contents at once.
      const result = await importRuntimeSkills(session.config, session.config.workspaceId, {
        source: "runtime",
        machine_id: machineId,
        paths: selected,
        on_conflict: onConflict,
      });
      const items = result.items ?? [];
      const created = items.filter((item) => item.result.status === "created").length;
      const updated = items.filter((item) => item.result.status === "updated").length;
      const skipped = items.filter(
        (item) => item.result.status === "skipped" || item.result.status === "conflict",
      ).length;
      const failed = items.filter((item) => item.result.status === "failed").length;
      onDone(
        t("settings.skills.batchDone", {
          created,
          updated,
          skipped,
          failed,
        }),
      );
    } catch (error_) {
      setFailure(error_ instanceof ApiFailure ? error_ : null);
    } finally {
      setBusy(false);
    }
  };

  return (
    <Modal
      open
      onClose={onClose}
      parent={t("nav.settings")}
      title={t("settings.skills.importRuntimeTitle")}
      description={t("settings.skills.importRuntimeHint")}
      footer={
        <>
          <Button onClick={onClose} disabled={busy}>
            {t("common.cancel")}
          </Button>
          <Button variant="primary" onClick={() => void submit()} disabled={busy || selected.length === 0}>
            {t("settings.skills.importSelected", { count: selected.length })}
          </Button>
        </>
      }
    >
      <div className="flex flex-col gap-3.5">
        <FormField label={t("settings.skills.machine")} htmlFor="skill-import-machine">
          <Select
            value={machineId}
            onValueChange={(next) => {
              setMachineId(next);
              setSelected([]);
            }}
          >
            <SelectTrigger id="skill-import-machine">
              <SelectValue placeholder={t("settings.skills.machinePlaceholder")} />
            </SelectTrigger>
            <SelectContent>
              <SelectGroup>
                {machines.map((machine) => (
                  <SelectItem key={machine.id} value={machine.id}>
                    {machine.name}
                  </SelectItem>
                ))}
              </SelectGroup>
            </SelectContent>
          </Select>
        </FormField>

        {machinesFailure ? <ErrorNotice failure={machinesFailure} onRetry={onReloadMachines} /> : null}

        {machineId ? (
          runtimeState.failure ? (
            <ErrorNotice failure={runtimeState.failure} onRetry={runtimeState.reload} />
          ) : runtimeState.loading ? (
            <StatePanel kind="loading" title={t("common.loading")} />
          ) : skills.length === 0 ? (
            <div className="flex items-center gap-3">
              <p className="m-0 flex-1 text-small text-ink-3">{t("settings.skills.runtimeEmpty")}</p>
              <Button size="sm" variant="ghost" onClick={() => runtimeState.reload()}>
                {t("settings.skills.runtimeReprobe")}
              </Button>
            </div>
          ) : (
            <div className="flex flex-col gap-1.5">
              <div className="flex items-center justify-between">
                <span className="text-mini font-semibold text-ink-2">{t("settings.skills.runtimePick")}</span>
                <Button
                  size="sm"
                  variant="ghost"
                  onClick={() => setSelected(selected.length === skills.length ? [] : skills.map((item) => item.path))}
                >
                  {selected.length === skills.length
                    ? t("settings.skills.clearSelection")
                    : t("settings.skills.selectAll")}
                </Button>
              </div>
              <ul className="m-0 flex max-h-[320px] list-none flex-col overflow-y-auto rounded-sm border border-line-soft p-0">
                {skills.map((skill) => (
                  <li key={`${skill.tool}:${skill.path}`} className="border-b border-line-soft last:border-b-0">
                    <label
                      className={cn(
                        "flex w-full cursor-pointer items-center gap-3 px-3.5 py-2.5 text-left transition-colors duration-150",
                        selected.includes(skill.path) ? "bg-sage-50" : "hover:bg-surface-2",
                      )}
                    >
                      <Checkbox
                        checked={selected.includes(skill.path)}
                        onCheckedChange={() => toggle(skill.path)}
                        aria-label={skill.name}
                      />
                      <span className="min-w-0 flex-1">
                        <b className="block truncate text-body font-semibold text-ink">{skill.name}</b>
                        <span className="block truncate text-tiny text-ink-3">{skill.path}</span>
                      </span>
                      <Tag className="font-mono">{skill.tool}</Tag>
                    </label>
                  </li>
                ))}
              </ul>
            </div>
          )
        ) : null}

        <FormField label={t("settings.skills.onConflict")} htmlFor="skill-conflict">
          <ConflictSelect value={onConflict} onChange={setOnConflict} />
        </FormField>
        {notice ? <p className="m-0 text-small text-warn">{notice}</p> : null}
        {failure ? <ErrorNotice failure={failure} /> : null}
      </div>
    </Modal>
  );
}
