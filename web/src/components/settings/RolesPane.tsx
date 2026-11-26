import { useEffect, useMemo, useState } from "react";
import { Lock, Pencil, Plus, ShieldCheck, Trash2 } from "lucide-react";

import { ErrorNotice } from "@/components/ErrorNotice";
import { ConfirmDialog } from "@/components/settings/shared";
import { Button } from "@/components/ui/button";
import { Card, CardHeader, CardTitle } from "@/components/ui/card";
import { Checkbox } from "@/components/ui/checkbox";
import { FormField } from "@/components/ui/form-field";
import { Input } from "@/components/ui/input";
import { Modal } from "@/components/ui/modal";
import { Pill, Tag } from "@/components/ui/pill";
import { StatePanel } from "@/components/ui/state-panel";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table";
import { Textarea } from "@/components/ui/textarea";
import { useToast } from "@/components/ui/toast";
import { useRoles } from "@/hooks/useRoles";
import { createRole, deleteRole, updateRole, type RoleWrite } from "@/lib/api";
import { ApiFailure } from "@/lib/errors";
import type { WorkspaceRole } from "@/lib/identity";
import { useI18n } from "@/lib/i18n";
import {
  PERMISSION_CATEGORIES,
  PERMISSION_ITEMS,
  customRoleAllowed,
  permissionsByCategory,
  presetPermissionPoints,
  selectionState,
  toggleCategory,
} from "@/lib/permissions";
import { useSession } from "@/lib/session";

/**
 * Role catalog: built-in presets are read-only, custom roles are permission sets
 * that can be assigned to members. Editing a role changes its holders on their next request.
 */
export function RolesPane() {
  const { t } = useI18n();
  const session = useSession();
  const { toast } = useToast();
  const { roles, loading, failure, reload } = useRoles(session.config);
  const [editing, setEditing] = useState<WorkspaceRole | "new" | null>(null);
  const [deleting, setDeleting] = useState<WorkspaceRole | null>(null);
  const [busy, setBusy] = useState(false);
  const [actionFailure, setActionFailure] = useState<ApiFailure | null>(null);

  const customCount = roles.filter((role) => !role.builtin).length;

  async function save(input: RoleWrite, ifMatch?: number) {
    setBusy(true);
    setActionFailure(null);
    try {
      if (editing === "new") {
        const created = await createRole(session.config, session.workspace?.id ?? "", input);
        toast({ message: t("settings.roles.created", { name: created.name }) });
      } else if (editing) {
        const updated = await updateRole(session.config, session.workspace?.id ?? "", editing.id, input, ifMatch);
        toast({ message: t("settings.roles.updated", { name: updated.name }) });
      }
      setEditing(null);
      reload();
    } catch (error) {
      setActionFailure(error instanceof ApiFailure ? error : null);
    } finally {
      setBusy(false);
    }
  }

  async function remove() {
    if (!deleting) return;
    setBusy(true);
    setActionFailure(null);
    try {
      await deleteRole(session.config, session.workspace?.id ?? "", deleting.id);
      toast({ message: t("settings.roles.deleted", { name: deleting.name }) });
      setDeleting(null);
      reload();
    } catch (error) {
      setActionFailure(error instanceof ApiFailure ? error : null);
    } finally {
      setBusy(false);
    }
  }

  return (
    <>
      <Card className="overflow-hidden">
        <CardHeader>
          <CardTitle>{t("settings.roles.title")}</CardTitle>
          <span className="min-w-0 truncate text-mini text-ink-3">
            {t("settings.roles.count", { count: customCount })}
          </span>
          <div className="ml-auto flex flex-none items-center gap-2">
            <Button
              size="sm"
              variant="primary"
              onClick={() => {
                setActionFailure(null);
                setEditing("new");
              }}
            >
              <Plus className="ic" aria-hidden="true" />
              {t("settings.roles.new")}
            </Button>
          </div>
        </CardHeader>

        {actionFailure && !editing && !deleting ? (
          <div className="px-4 pt-3">
            <ErrorNotice failure={actionFailure} />
          </div>
        ) : null}

        {failure ? (
          <div className="p-4">
            <ErrorNotice failure={failure} onRetry={reload} />
          </div>
        ) : loading ? (
          <StatePanel kind="loading" title={t("common.loading")} />
        ) : (
          <Table>
            <TableHeader>
              <TableRow>
                <TableHead>{t("settings.members.col.role")}</TableHead>
                <TableHead>{t("settings.roles.col.members")}</TableHead>
                <TableHead>{t("settings.roles.col.permissions")}</TableHead>
                <TableHead className="w-24 text-right">
                  <span className="sr-only">{t("settings.members.actions")}</span>
                </TableHead>
              </TableRow>
            </TableHeader>
            <TableBody>
              {roles.map((role) => (
                <TableRow key={role.id}>
                  <TableCell>
                    <div className="flex min-w-0 flex-col gap-0.5">
                      <span className="flex min-w-0 items-center gap-2">
                        <Pill tone={role.builtin ? (role.id === "superadmin" ? "run" : role.id === "admin" ? "brand" : "neutral") : "brand"}>
                          {role.builtin ? t(`role.${role.id}`) : role.name}
                        </Pill>
                        {role.builtin ? <Tag>{t("settings.roles.builtin")}</Tag> : null}
                      </span>
                      {role.description ? <span className="truncate text-mini text-ink-3">{role.description}</span> : null}
                    </div>
                  </TableCell>
                  <TableCell className="text-small text-ink-2">{role.member_count}</TableCell>
                  <TableCell className="text-small text-ink-2">{role.permission_points.length}</TableCell>
                  <TableCell className="text-right">
                    {role.builtin || !role.permission_points.every((point) => session.can(point)) ? (
                      <Button
                        size="sm"
                        variant="ghost"
                        onClick={() => {
                          setActionFailure(null);
                          setEditing(role);
                        }}
                      >
                        {t("settings.roles.view")}
                      </Button>
                    ) : (
                      <div className="flex justify-end gap-1">
                        <Button
                          size="sm"
                          variant="ghost"
                          onClick={() => {
                            setActionFailure(null);
                            setEditing(role);
                          }}
                        >
                          <Pencil className="ic" aria-hidden="true" />
                          {t("common.edit")}
                        </Button>
                        <Button
                          size="icon"
                          variant="ghost"
                          aria-label={t("settings.roles.delete")}
                          onClick={() => {
                            setActionFailure(null);
                            setDeleting(role);
                          }}
                          disabled={role.member_count > 0}
                          title={role.member_count > 0 ? t("settings.roles.inUse") : undefined}
                        >
                          <Trash2 className="ic" aria-hidden="true" />
                        </Button>
                      </div>
                    )}
                  </TableCell>
                </TableRow>
              ))}
            </TableBody>
          </Table>
        )}
      </Card>

      <RoleEditorDialog
        open={editing !== null}
        role={editing === "new" ? null : editing}
        busy={busy}
        failure={actionFailure}
        onClose={() => {
          setEditing(null);
          setActionFailure(null);
        }}
        onSave={save}
      />

      <ConfirmDialog
        open={Boolean(deleting)}
        onClose={() => {
          setDeleting(null);
          setActionFailure(null);
        }}
        title={t("settings.roles.deleteTitle", { name: deleting?.name ?? "" })}
        body={t("settings.roles.deleteBody")}
        confirmLabel={t("settings.roles.delete")}
        danger
        busy={busy}
        failure={actionFailure}
        onConfirm={() => void remove()}
      />
    </>
  );
}

function RoleEditorDialog({
  open,
  role,
  busy,
  failure,
  onClose,
  onSave,
}: {
  open: boolean;
  role: WorkspaceRole | null;
  busy: boolean;
  failure: ApiFailure | null;
  onClose: () => void;
  onSave: (input: RoleWrite, ifMatch?: number) => Promise<void>;
}) {
  const { t } = useI18n();
  const session = useSession();
  const [name, setName] = useState("");
  const [description, setDescription] = useState("");
  const [selected, setSelected] = useState<Set<string>>(new Set());
  const readOnly = Boolean(
    role && (role.builtin || !role.permission_points.every((point) => session.can(point))),
  );
  const creating = !role;

  useEffect(() => {
    if (!open) return;
    setName(role?.name ?? "");
    setDescription(role?.description ?? "");
    setSelected(new Set(role ? role.permission_points : presetPermissionPoints("member")));
  }, [open, role]);

  const visiblePoints = useMemo(
    () => (readOnly ? PERMISSION_ITEMS : PERMISSION_ITEMS.filter((item) => customRoleAllowed(item.point))),
    [readOnly],
  );

  async function submit() {
    if (!name.trim() || readOnly || busy) return;
    await onSave(
      {
        name: name.trim(),
        description: description.trim(),
        permission_points: [...selected],
      },
      role?.version,
    );
  }

  return (
    <Modal
      open={open}
      onClose={onClose}
      parent={t("nav.settings")}
      title={readOnly ? t("settings.roles.viewTitle") : creating ? t("settings.roles.newTitle") : t("settings.roles.editTitle")}
      description={
        readOnly
          ? role?.builtin
            ? t(`role.${role.id}`)
            : role?.name
          : t("settings.roles.permissionHint")
      }
      footer={
        <>
          <Button onClick={onClose} disabled={busy}>
            {readOnly ? t("common.close") : t("common.cancel")}
          </Button>
          {readOnly ? null : (
            <Button variant="primary" onClick={() => void submit()} disabled={busy || !name.trim()}>
              {busy ? t("common.saving") : t("common.save")}
            </Button>
          )}
        </>
      }
    >
      <div className="flex flex-col gap-4 px-5 py-4">
        {readOnly ? null : (
          <>
            <FormField label={t("settings.roles.name")} htmlFor="role-name">
              <Input
                id="role-name"
                value={name}
                maxLength={40}
                onChange={(event) => setName(event.target.value)}
                placeholder={t("settings.roles.namePlaceholder")}
              />
            </FormField>
            <FormField label={t("settings.roles.description")} htmlFor="role-description" hint={t("common.optional")}>
              <Textarea
                id="role-description"
                value={description}
                maxLength={200}
                rows={2}
                onChange={(event) => setDescription(event.target.value)}
              />
            </FormField>
          </>
        )}

        {readOnly ? null : (
          <div className="flex flex-wrap items-center gap-2">
            <span className="text-mini text-ink-3">{t("settings.roles.startFrom")}</span>
            <Button size="sm" variant="ghost" onClick={() => setSelected(new Set(presetPermissionPoints("member")))}>
              {t("role.member")}
            </Button>
            <Button size="sm" variant="ghost" onClick={() => setSelected(new Set(presetPermissionPoints("admin")))}>
              {t("role.admin")}
            </Button>
            <Button size="sm" variant="ghost" onClick={() => setSelected(new Set())}>
              {t("settings.roles.clear")}
            </Button>
          </div>
        )}

        <div className="flex flex-col gap-3">
          {PERMISSION_CATEGORIES.map((category) => {
            const points = permissionsByCategory(category.key).filter((item) =>
              visiblePoints.some((visible) => visible.point === item.point),
            );
            if (points.length === 0) return null;
            const actionable = points.filter((item) => readOnly || session.can(item.point));
            const state = selectionState(selected, actionable.map((point) => point.point));
            const Icon = category.icon;
            const allDisabled = actionable.length === 0;
            return (
              <section key={category.key} className="rounded-[10px] border border-line bg-surface">
                <header className="flex items-center gap-2.5 border-b border-line-soft px-3 py-2">
                  <Checkbox
                    checked={state === "mixed" ? "indeterminate" : state}
                    disabled={readOnly || allDisabled}
                    aria-label={t(category.labelKey)}
                    onCheckedChange={() =>
                      setSelected((current) =>
                        toggleCategory(current, actionable.map((point) => point.point), state !== true),
                      )
                    }
                  />
                  <Icon className="ic text-ink-3" aria-hidden="true" />
                  <span className="text-small font-semibold text-ink">{t(category.labelKey)}</span>
                  <span className="ml-auto text-micro tabular-nums text-ink-4">
                    {points.filter((point) => selected.has(point.point)).length}/{points.length}
                  </span>
                </header>
                <div className="grid gap-x-4 gap-y-1 px-3 py-2 desk:grid-cols-2">
                  {points.map((item) => {
                    const disabled = readOnly || !session.can(item.point);
                    return (
                      <label
                        key={item.point}
                        title={t(item.descriptionKey)}
                        className={`flex items-center gap-2 rounded-sm px-1 py-1 text-small ${
                          disabled ? "text-ink-4" : "cursor-pointer text-ink-2 hover:bg-surface-2"
                        }`}
                      >
                        <Checkbox
                          checked={selected.has(item.point)}
                          disabled={disabled}
                          onCheckedChange={() =>
                            setSelected((current) => {
                              const next = new Set(current);
                              if (next.has(item.point)) next.delete(item.point);
                              else next.add(item.point);
                              return next;
                            })
                          }
                        />
                        <span className="min-w-0 truncate">{t(item.labelKey)}</span>
                        {item.appScoped ? <Lock className="ml-auto ic h-3 w-3 flex-none text-ink-4" aria-hidden="true" /> : null}
                      </label>
                    );
                  })}
                </div>
              </section>
            );
          })}
        </div>

        {readOnly ? null : (
          <p className="m-0 flex items-start gap-1.5 text-mini text-ink-3">
            <ShieldCheck className="ic mt-0.5 h-3.5 w-3.5 flex-none text-ink-4" aria-hidden="true" />
            {t("settings.roles.appScopedHint")}
          </p>
        )}
        {failure ? <ErrorNotice failure={failure} /> : null}
      </div>
    </Modal>
  );
}
