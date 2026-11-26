import { useEffect, useState, type FormEvent } from "react";
import { AlertTriangle, Save, Trash2 } from "lucide-react";

import { ErrorNotice } from "@/components/ErrorNotice";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardHeader, CardTitle } from "@/components/ui/card";
import { Modal } from "@/components/ui/modal";
import { FormField } from "@/components/ui/form-field";
import { Input } from "@/components/ui/input";
import { Pill } from "@/components/ui/pill";
import { StatePanel } from "@/components/ui/state-panel";
import { useToast } from "@/components/ui/toast";
import { MosaicSpinner } from "@/components/gent/MosaicSpinner";
import { MIN_ACTION_MS, useMinimumVisible } from "@/hooks/useMinimumVisible";
import { deleteWorkspace, deletionImpact, getWorkspace, updateWorkspace } from "@/lib/api";
import { ApiFailure } from "@/lib/errors";
import { useI18n } from "@/lib/i18n";
import { navigate } from "@/lib/router";
import { useSession } from "@/lib/session";
import { useFormat } from "@/lib/useFormat";
import type { DeletionImpact, Workspace } from "@/lib/identity";

/**
 * Workspace settings (WS-05): rename, deletion impact, and confirmation.
 *
 * - Rename uses `PATCH /workspaces/{id}` with the current version in `If-Match`;
 *   on a stale version keep the input and report the conflict.
 * - Delete reads `deletion-impact` first; when blocked, show only the blockers
 *   and perform no destructive action.
 * - Delete removes only platform data; external machines and clusters are just
 *   unbound, with results listed per module.
 */
export function WorkspacePane() {
  const { t } = useI18n();
  const session = useSession();
  const format = useFormat();
  const { toast } = useToast();
  const workspaceId = session.workspace?.id ?? "";

  const [workspace, setWorkspace] = useState<Workspace | null>(null);
  const [loading, setLoading] = useState(true);
  const [failure, setFailure] = useState<ApiFailure | null>(null);
  const [name, setName] = useState("");
  const [logRetentionDays, setLogRetentionDays] = useState("7");
  const [saving, setSaving] = useState(false);
  const [saveFailure, setSaveFailure] = useState<ApiFailure | null>(null);
  const [saveDone, setSaveDone] = useState(false);
  const [savingLogs, setSavingLogs] = useState(false);
  const [logsFailure, setLogsFailure] = useState<ApiFailure | null>(null);
  const [logsDone, setLogsDone] = useState(false);
  const [deleteOpen, setDeleteOpen] = useState(false);
  // Minimum display time for the skeleton and button spinner.
  const loadingVisible = useMinimumVisible(loading);
  const savingVisible = useMinimumVisible(saving, MIN_ACTION_MS);
  const savingLogsVisible = useMinimumVisible(savingLogs, MIN_ACTION_MS);

  const readRetentionDays = (ws: Workspace | null): number => {
    const raw = ws?.settings?.log_retention_days;
    const parsed = typeof raw === "number" ? raw : Number(raw);
    if (Number.isInteger(parsed) && parsed >= 1 && parsed <= 90) return parsed;
    return 7;
  };

  useEffect(() => {
    if (!workspaceId || !session.config.token) return;
    const controller = new AbortController();
    setLoading(true);
    setFailure(null);
    getWorkspace(session.config, workspaceId, controller.signal)
      .then((result) => {
        if (controller.signal.aborted) return;
        setWorkspace(result);
        setName(result.name);
        setLogRetentionDays(String(readRetentionDays(result)));
        setLoading(false);
      })
      .catch((error: unknown) => {
        if (controller.signal.aborted) return;
        setFailure(error instanceof ApiFailure ? error : null);
        setLoading(false);
      });
    return () => controller.abort();
  }, [workspaceId, session.config.token, session.config.baseUrl]);

  async function runSave() {
    if (!workspace || saving) return;
    const next = name.trim();
    if (!next) return;
    setSaving(true);
    setSaveFailure(null);
    setSaveDone(false);
    try {
      const updated = await updateWorkspace(session.config, workspace.id, { name: next }, workspace.version);
      setWorkspace(updated);
      setName(updated.name);
      setSaveDone(true);
      toast({ message: t("settings.workspace.saved") });
      await session.refresh();
    } catch (error) {
      setSaveFailure(error instanceof ApiFailure ? error : null);
    } finally {
      setSaving(false);
    }
  }

  async function runSaveLogRetention() {
    if (!workspace || savingLogs) return;
    const parsed = Number(logRetentionDays);
    if (!Number.isInteger(parsed) || parsed < 1 || parsed > 90) return;
    setSavingLogs(true);
    setLogsFailure(null);
    setLogsDone(false);
    try {
      const nextSettings = { ...(workspace.settings ?? {}), log_retention_days: parsed };
      const updated = await updateWorkspace(session.config, workspace.id, { settings: nextSettings }, workspace.version);
      setWorkspace(updated);
      setLogRetentionDays(String(readRetentionDays(updated)));
      setLogsDone(true);
      toast({ message: t("settings.logs.saved") });
      await session.refresh();
    } catch (error) {
      setLogsFailure(error instanceof ApiFailure ? error : null);
    } finally {
      setSavingLogs(false);
    }
  }

  function save(event: FormEvent) {
    event.preventDefault();
    void runSave();
  }

  if (loadingVisible) return <Card><StatePanel kind="loading" title={t("common.loading")} /></Card>;
  if (failure || !workspace) {
    return (
      <Card>
        <CardContent>
          {failure ? <ErrorNotice failure={failure} /> : <StatePanel kind="unavailable" title={t("state.error.title")} />}
        </CardContent>
      </Card>
    );
  }

  return (
    <>
      <Card>
        <CardHeader>
          <CardTitle>{t("settings.workspace.name")}</CardTitle>
          <span className="ml-auto text-mini text-ink-3">
            {t("settings.workspace.meta", {
              count: workspace.member_count ?? 0,
              date: workspace.created_at ? format.date(workspace.created_at) : "—",
            })}
          </span>
        </CardHeader>
        <CardContent className="flex flex-col gap-3.5">
          <form onSubmit={save} className="flex flex-col gap-3.5 desk:flex-row desk:items-end">
            <FormField
              label={t("settings.workspace.name")}
              htmlFor="workspace-name"
              hint={t("settings.workspace.nameHint")}
              className="flex-1"
            >
              <Input
                id="workspace-name"
                value={name}
                maxLength={80}
                onChange={(event) => {
                  setName(event.target.value);
                  setSaveDone(false);
                }}
              />
            </FormField>
            <Button type="submit" variant="primary" disabled={savingVisible || !name.trim() || name.trim() === workspace.name}>
              {savingVisible ? <MosaicSpinner size={14} /> : <Save className="ic" aria-hidden="true" />}
              {t("settings.workspace.rename")}
            </Button>
          </form>
          {saveFailure ? <ErrorNotice failure={saveFailure} onRetry={() => void runSave()} /> : null}
          {saveDone ? <p className="m-0 text-small text-ok">{t("settings.workspace.saved")}</p> : null}
          <div className="flex flex-wrap items-center gap-2 text-small text-ink-3">
            <span>{workspace.id}</span>
          </div>
        </CardContent>
      </Card>

      <Card>
        <CardHeader>
          <CardTitle>{t("settings.logs.title")}</CardTitle>
        </CardHeader>
        <CardContent className="flex flex-col gap-3">
          <form
            onSubmit={(event) => {
              event.preventDefault();
              void runSaveLogRetention();
            }}
            className="flex flex-col gap-3 desk:flex-row desk:items-end"
          >
            <FormField
              label={t("settings.logs.retentionDays")}
              htmlFor="workspace-log-retention"
              hint={t("settings.logs.retentionHint")}
              className="max-w-[260px] flex-1"
            >
              <Input
                id="workspace-log-retention"
                type="number"
                min={1}
                max={90}
                value={logRetentionDays}
                onChange={(event) => {
                  setLogRetentionDays(event.target.value);
                  setLogsDone(false);
                }}
              />
            </FormField>
            <Button
              type="submit"
              variant="primary"
              disabled={
                savingLogsVisible ||
                !Number.isInteger(Number(logRetentionDays)) ||
                Number(logRetentionDays) < 1 ||
                Number(logRetentionDays) > 90 ||
                Number(logRetentionDays) === readRetentionDays(workspace)
              }
            >
              {savingLogsVisible ? <MosaicSpinner size={14} /> : <Save className="ic" aria-hidden="true" />}
              {t("common.save")}
            </Button>
          </form>
          {logsFailure ? <ErrorNotice failure={logsFailure} onRetry={() => void runSaveLogRetention()} /> : null}
          {logsDone ? <p className="m-0 text-small text-ok">{t("settings.logs.saved")}</p> : null}
        </CardContent>
      </Card>

      <Card className="border-err-line">
        <CardHeader>
          <CardTitle className="text-err">{t("settings.workspace.danger")}</CardTitle>
        </CardHeader>
        <CardContent className="flex flex-col gap-3">
          <p className="m-0 text-body leading-relaxed text-ink-3">{t("settings.workspace.dangerBody")}</p>
          <div>
            <Button variant="danger" onClick={() => setDeleteOpen(true)}>
              <Trash2 className="ic" aria-hidden="true" />
              {t("settings.workspace.delete")}
            </Button>
          </div>
        </CardContent>
      </Card>

      <DeleteWorkspaceDialog
        open={deleteOpen}
        workspace={workspace}
        onClose={() => setDeleteOpen(false)}
        onDeleted={() => {
          setDeleteOpen(false);
          session.forgetWorkspace(workspace.id);
          navigate(session.workspaces.length > 1 ? "topics" : "new-workspace");
        }}
      />
    </>
  );
}

function DeleteWorkspaceDialog({
  open,
  workspace,
  onClose,
  onDeleted,
}: {
  open: boolean;
  workspace: Workspace;
  onClose: () => void;
  onDeleted: () => void;
}) {
  const { t } = useI18n();
  const session = useSession();
  const { toast } = useToast();
  const [impact, setImpact] = useState<DeletionImpact | null>(null);
  const [loading, setLoading] = useState(false);
  const [loadFailure, setLoadFailure] = useState<ApiFailure | null>(null);
  const [confirmName, setConfirmName] = useState("");
  const [busy, setBusy] = useState(false);
  const [failure, setFailure] = useState<ApiFailure | null>(null);
  const [blocked, setBlocked] = useState(false);
  // Minimum display time for the skeleton and delete-button spinner.
  const loadingVisible = useMinimumVisible(loading);
  const busyVisible = useMinimumVisible(busy, MIN_ACTION_MS);

  useEffect(() => {
    if (!open) return;
    const controller = new AbortController();
    setLoading(true);
    setImpact(null);
    setLoadFailure(null);
    setConfirmName("");
    setBlocked(false);
    deletionImpact(session.config, workspace.id, controller.signal)
      .then((result) => {
        if (controller.signal.aborted) return;
        setImpact(result);
        setLoading(false);
      })
      .catch((error: unknown) => {
        if (controller.signal.aborted) return;
        setLoadFailure(error instanceof ApiFailure ? error : null);
        setLoading(false);
      });
    return () => controller.abort();
  }, [open, workspace.id, session.config]);

  const blockers = impact?.blockers ?? [];
  const confirmed = confirmName === workspace.name;

  async function submit(event: FormEvent) {
    event.preventDefault();
    if (!confirmed || busy) return;
    setBusy(true);
    setFailure(null);
    try {
      await deleteWorkspace(session.config, workspace.id, confirmName);
      toast({ message: t("settings.workspace.deleted") });
      onDeleted();
    } catch (error) {
      if (error instanceof ApiFailure && error.code === "workspace_delete_blocked") {
        setBlocked(true);
      }
      setFailure(error instanceof ApiFailure ? error : null);
    } finally {
      setBusy(false);
    }
  }

  return (
    <Modal
      open={open}
      onClose={onClose}
      parent={t("nav.settings")}
      title={t("settings.workspace.deleteTitle", { name: workspace.name })}
      footer={
        <>
          <Button onClick={onClose}>{t("common.cancel")}</Button>
          <Button
            type="submit"
            form="delete-workspace-form"
            variant="accent"
            disabled={!confirmed || busyVisible || blockers.length > 0}
          >
            {busyVisible ? <MosaicSpinner size={14} /> : <Trash2 className="ic" aria-hidden="true" />}
            {busyVisible ? t("settings.workspace.deleting") : t("settings.workspace.deleteSubmit")}
          </Button>
        </>
      }
    >
      <form id="delete-workspace-form" onSubmit={submit} className="flex flex-col gap-3.5">
        <p className="m-0 text-small text-ink-3">{t("settings.workspace.deleteBody")}</p>
        {loadingVisible ? (
          <StatePanel kind="loading" title={t("common.loading")} />
        ) : loadFailure ? (
          <ErrorNotice failure={loadFailure} />
        ) : impact ? (
          <>
            <div>
              <b className="mb-2 block text-small font-semibold text-ink">{t("settings.workspace.impact")}</b>
              <div className="flex flex-wrap gap-1.5">
                <Pill tone="outline">{t("settings.workspace.impact.members", { count: impact.members })}</Pill>
                <Pill tone="outline">{t("settings.workspace.impact.invitations", { count: impact.invitations ?? 0 })}</Pill>
                <Pill tone="outline">{t("settings.workspace.impact.files", { count: impact.files ?? 0 })}</Pill>
                <Pill tone="outline">{t("settings.workspace.impact.connections", { count: impact.connections ?? 0 })}</Pill>
                <Pill tone="outline">{t("settings.workspace.impact.applications", { count: impact.applications ?? 0 })}</Pill>
              </div>
            </div>

            {blockers.length > 0 ? (
              <div className="rounded-lg border border-warn-line bg-warn-bg px-3 py-2.5">
                <b className="mb-1 flex items-center gap-1.5 text-small font-semibold text-warn">
                  <AlertTriangle className="ic h-3.5 w-3.5" aria-hidden="true" />
                  {t("settings.workspace.blockers")}
                </b>
                <ul className="m-0 list-disc pl-5 text-small text-ink-2">
                  {blockers.map((blocker, index) => (
                    <li key={`${blocker.reason}-${index}`}>
                      {t(`settings.workspace.blocker.${blocker.reason}`, { count: blocker.count })}
                      {blocker.resource ? ` · ${blocker.resource}` : ""}
                    </li>
                  ))}
                </ul>
              </div>
            ) : null}

            <FormField
              label={t("settings.workspace.confirmName")}
              htmlFor="delete-confirm-name"
              hint={t("settings.workspace.confirmNameHint")}
              error={confirmName && !confirmed ? t("settings.workspace.confirmMismatch") : undefined}
            >
              <Input
                id="delete-confirm-name"
                value={confirmName}
                onChange={(event) => setConfirmName(event.target.value)}
                aria-invalid={confirmName.length > 0 && !confirmed}
              />
            </FormField>
          </>
        ) : null}

        {blocked ? <p className="m-0 text-small text-warn">{t("settings.workspace.deleteBlocked")}</p> : null}
        {failure ? <ErrorNotice failure={failure} /> : null}
      </form>
    </Modal>
  );
}
