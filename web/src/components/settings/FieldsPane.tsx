import { useEffect, useState, type FormEvent } from "react";
import { List, MoreHorizontal, Plus } from "lucide-react";

import { ErrorNotice } from "@/components/ErrorNotice";
import { ConfirmDialog } from "@/components/settings/shared";
import { Button } from "@/components/ui/button";
import { Card, CardHeader, CardTitle } from "@/components/ui/card";
import { Modal } from "@/components/ui/modal";
import { FormField } from "@/components/ui/form-field";
import { Input } from "@/components/ui/input";
import { Select, SelectContent, SelectGroup, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select";
import { Menu, MenuItem, MenuLabel, MenuSeparator } from "@/components/ui/menu";
import { Pill } from "@/components/ui/pill";
import { StatePanel } from "@/components/ui/state-panel";
import { Switch } from "@/components/ui/switch";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table";
import { useToast } from "@/components/ui/toast";
import { MosaicSpinner } from "@/components/gent/MosaicSpinner";
import { MIN_ACTION_MS, useMinimumVisible } from "@/hooks/useMinimumVisible";
import { createField, deleteField, listFields, updateField, type ClientConfig } from "@/lib/api";
import { ApiFailure } from "@/lib/errors";
import { useI18n } from "@/lib/i18n";
import { useSession } from "@/lib/session";
import type { FieldDefinition, FieldResourceKind, FieldType } from "@/lib/identity";

const RESOURCES: FieldResourceKind[] = ["topic", "subtopic", "app", "machine", "project"];
const TYPES: FieldType[] = ["text", "number", "date", "select"];

function useFields(config: ClientConfig) {
  const [items, setItems] = useState<FieldDefinition[]>([]);
  const [loading, setLoading] = useState(true);
  const [failure, setFailure] = useState<ApiFailure | null>(null);
  const [tick, setTick] = useState(0);

  useEffect(() => {
    if (!config.workspaceId || !config.token) {
      setLoading(false);
      return;
    }
    const controller = new AbortController();
    setLoading(true);
    setFailure(null);
    listFields(config, config.workspaceId, controller.signal)
      .then((result) => {
        if (controller.signal.aborted) return;
        setItems(result);
        setLoading(false);
      })
      .catch((error: unknown) => {
        if (controller.signal.aborted) return;
        setFailure(
          error instanceof ApiFailure
            ? error
            : new ApiFailure({
                code: "unavailable",
                message_key: "error.unavailable",
                retryable: true,
                schema_version: "v1",
                details: {},
              }),
        );
        setLoading(false);
      });
    return () => controller.abort();
  }, [config.workspaceId, config.token, config.baseUrl, tick]);

  // Minimum skeleton display time: avoids a flash on fast requests.
  const loadingVisible = useMinimumVisible(loading);
  return { items, loading: loadingVisible, failure, reload: () => setTick((value) => value + 1) };
}

/**
 * Custom fields: text, number, date, and select types.
 * Deleting a definition is a soft delete; historical values keep a snapshot of
 * the definition. This pane only manages the definitions themselves.
 */
export function FieldsPane() {
  const { t } = useI18n();
  const session = useSession();
  const { toast } = useToast();
  const { items, loading, failure, reload } = useFields(session.config);
  const canManage = session.can("workspace.field.define");
  const [editing, setEditing] = useState<FieldDefinition | "new" | null>(null);
  const [deleting, setDeleting] = useState<FieldDefinition | null>(null);
  const [busy, setBusy] = useState(false);
  const [actionFailure, setActionFailure] = useState<ApiFailure | null>(null);

  return (
    <>
      <Card className="overflow-hidden">
        <CardHeader>
          <CardTitle>{t("settings.fields.title")}</CardTitle>
          <div className="ml-auto">
            {canManage ? (
              <Button size="sm" variant="primary" onClick={() => setEditing("new")}>
                <Plus className="ic" aria-hidden="true" />
                {t("settings.fields.add")}
              </Button>
            ) : null}
          </div>
        </CardHeader>

        {actionFailure ? (
          <div className="px-4 pt-3">
            <ErrorNotice failure={actionFailure} onRetry={reload} />
          </div>
        ) : null}

        {failure ? (
          <div className="p-4">
            <ErrorNotice failure={failure} onRetry={reload} />
          </div>
        ) : loading ? (
          <StatePanel kind="loading" title={t("common.loading")} />
        ) : items.length === 0 ? (
          <StatePanel
            kind="empty"
            title={t("settings.fields.empty")}
            prop="bubble"
            size="sm"
            className="py-6"
            action={
              canManage ? (
                <Button size="sm" variant="primary" onClick={() => setEditing("new")}>
                  <Plus className="ic" aria-hidden="true" />
                  {t("settings.fields.add")}
                </Button>
              ) : undefined
            }
          />
        ) : (
          <Table>
            <TableHeader>
              <TableRow>
                <TableHead>{t("settings.fields.col.field")}</TableHead>
                <TableHead>{t("settings.fields.col.resource")}</TableHead>
                <TableHead>{t("settings.fields.col.type")}</TableHead>
                <TableHead>{t("settings.fields.col.required")}</TableHead>
                {canManage ? (
                  <TableHead className="w-12 text-right">
                    <span className="sr-only">{t("common.more")}</span>
                  </TableHead>
                ) : null}
              </TableRow>
            </TableHeader>
            <TableBody>
              {items.map((field) => (
                <TableRow key={field.id}>
                  <TableCell>
                    <div className="flex items-center gap-2.5">
                      <span className="grid h-7 w-7 flex-none place-items-center rounded-[9px] bg-sage-100 text-brand-500">
                        <List className="ic h-3.5 w-3.5" aria-hidden="true" />
                      </span>
                      <div className="min-w-0">
                        <b className="block truncate text-body font-semibold text-ink">{field.label}</b>
                        <span className="font-mono text-micro text-ink-4">{field.key}</span>
                      </div>
                    </div>
                  </TableCell>
                  <TableCell className="text-small text-ink-2">{t(`settings.fields.resource.${field.resource_kind}`)}</TableCell>
                  <TableCell>
                    <div className="flex flex-wrap items-center gap-1.5">
                      <Pill tone="outline">{t(`settings.fields.type.${field.field_type}`)}</Pill>
                      {field.field_type === "select" && field.options?.length ? (
                        <span className="truncate text-micro text-ink-4" title={field.options.join(", ")}>
                          {field.options.join(" · ")}
                        </span>
                      ) : null}
                    </div>
                  </TableCell>
                  <TableCell className="text-small text-ink-3">{field.required ? t("common.yes") : t("common.no")}</TableCell>
                  {canManage ? (
                  <TableCell className="text-right">
                    <Menu
                      align="end"
                      className="inline-block"
                      panelClassName="w-[168px]"
                      trigger={({ open }) => (
                        <Button size="icon" variant="ghost" aria-label={t("common.more")} aria-expanded={open}>
                          <MoreHorizontal className="ic" aria-hidden="true" />
                        </Button>
                      )}
                    >
                      {({ close }) => (
                        <>
                          <MenuLabel>{field.label}</MenuLabel>
                          <MenuItem
                            onSelect={() => {
                              close();
                              setEditing(field);
                            }}
                          >
                            {t("common.edit")}
                          </MenuItem>
                          <MenuSeparator />
                          <MenuItem
                            onSelect={() => {
                              close();
                              setDeleting(field);
                            }}
                          >
                            {t("common.delete")}
                          </MenuItem>
                        </>
                      )}
                    </Menu>
                  </TableCell>
                  ) : null}
                </TableRow>
              ))}
            </TableBody>
          </Table>
        )}
      </Card>

      <FieldDialog
        open={editing !== null}
        field={editing === "new" ? null : editing}
        onClose={() => setEditing(null)}
        onSaved={() => {
          setEditing(null);
          reload();
        }}
      />

      <ConfirmDialog
        open={Boolean(deleting)}
        onClose={() => setDeleting(null)}
        title={t("settings.fields.deleteTitle", { label: deleting?.label ?? "" })}
        body={t("settings.fields.deleteBody")}
        confirmLabel={t("common.delete")}
        danger
        busy={busy}
        failure={actionFailure}
        onConfirm={async () => {
          if (!deleting) return;
          setBusy(true);
          setActionFailure(null);
          try {
            await deleteField(session.config, session.workspace?.id ?? "", deleting.id);
            toast({ message: t("settings.fields.deleted", { label: deleting.label }) });
            setDeleting(null);
            reload();
          } catch (error) {
            setActionFailure(error instanceof ApiFailure ? error : null);
          } finally {
            setBusy(false);
          }
        }}
      />
    </>
  );
}

function FieldDialog({
  open,
  field,
  onClose,
  onSaved,
}: {
  open: boolean;
  field: FieldDefinition | null;
  onClose: () => void;
  onSaved: () => void;
}) {
  const { t } = useI18n();
  const session = useSession();
  const { toast } = useToast();
  const [resource, setResource] = useState<FieldResourceKind>("topic");
  const [key, setKey] = useState("");
  const [label, setLabel] = useState("");
  const [type, setType] = useState<FieldType>("text");
  const [options, setOptions] = useState("");
  const [required, setRequired] = useState(false);
  const [busy, setBusy] = useState(false);
  // Minimum spinner display time for saving.
  const busyVisible = useMinimumVisible(busy, MIN_ACTION_MS);
  const [failure, setFailure] = useState<ApiFailure | null>(null);
  const [invalid, setInvalid] = useState<string | null>(null);

  useEffect(() => {
    if (!open) return;
    setResource(field?.resource_kind ?? "topic");
    setKey(field?.key ?? "");
    setLabel(field?.label ?? "");
    setType(field?.field_type ?? "text");
    setOptions((field?.options ?? []).join(", "));
    setRequired(Boolean(field?.required));
    setFailure(null);
    setInvalid(null);
  }, [open, field]);

  async function submit(event: FormEvent) {
    event.preventDefault();
    if (busy) return;
    if (!label.trim()) {
      setInvalid(t("newWorkspace.nameRequired"));
      return;
    }
    if (!field && !/^[a-z][a-z0-9_]{0,63}$/.test(key.trim())) {
      setInvalid(t("settings.fields.keyHint"));
      return;
    }
    const parsedOptions = type === "select"
      ? options.split(",").map((item) => item.trim()).filter(Boolean)
      : [];
    if (type === "select" && parsedOptions.length === 0) {
      setInvalid(t("settings.fields.optionsHint"));
      return;
    }
    setInvalid(null);
    setFailure(null);
    setBusy(true);
    try {
      if (field) {
        await updateField(
          session.config,
          session.workspace?.id ?? "",
          field.id,
          { label: label.trim(), field_type: type, options: parsedOptions, required },
          field.version,
        );
      } else {
        await createField(session.config, session.workspace?.id ?? "", {
          resource_kind: resource,
          key: key.trim(),
          label: label.trim(),
          field_type: type,
          options: parsedOptions,
          required,
        });
      }
      toast({ message: t("settings.fields.saved", { label: label.trim() }) });
      onSaved();
    } catch (error) {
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
      title={field ? t("settings.fields.edit") : t("settings.fields.add")}
      footer={
        <>
          <Button onClick={onClose}>{t("common.cancel")}</Button>
          <Button type="submit" form="field-form" variant="primary" disabled={busyVisible}>
            {busyVisible ? <MosaicSpinner size={14} /> : null}
            {t("common.save")}
          </Button>
        </>
      }
    >
      <form id="field-form" onSubmit={submit} className="flex flex-col gap-3.5">
        <div className="grid gap-3.5 desk:grid-cols-2">
          <FormField label={t("settings.fields.resourceKind")} htmlFor="field-resource">
            <Select value={resource} disabled={Boolean(field)} onValueChange={(next) => setResource(next as FieldResourceKind)}>
              <SelectTrigger id="field-resource">
                <SelectValue />
              </SelectTrigger>
              <SelectContent>
                <SelectGroup>
                  {RESOURCES.map((item) => (
                    <SelectItem key={item} value={item}>
                      {t(`settings.fields.resource.${item}`)}
                    </SelectItem>
                  ))}
                </SelectGroup>
              </SelectContent>
            </Select>
          </FormField>
          <FormField label={t("settings.fields.key")} htmlFor="field-key" hint={field ? undefined : t("settings.fields.keyHint")}>
            <Input
              id="field-key"
              value={key}
              readOnly={Boolean(field)}
              maxLength={64}
              onChange={(event) => setKey(event.target.value)}
            />
          </FormField>
        </div>
        <FormField label={t("settings.fields.label")} htmlFor="field-label">
          <Input id="field-label" value={label} maxLength={80} onChange={(event) => setLabel(event.target.value)} />
        </FormField>
        <div className="grid gap-3.5 desk:grid-cols-2">
          <FormField label={t("settings.fields.type")} htmlFor="field-type">
            <Select value={type} onValueChange={(next) => setType(next as FieldType)}>
              <SelectTrigger id="field-type">
                <SelectValue />
              </SelectTrigger>
              <SelectContent>
                <SelectGroup>
                  {TYPES.map((item) => (
                    <SelectItem key={item} value={item}>
                      {t(`settings.fields.type.${item}`)}
                    </SelectItem>
                  ))}
                </SelectGroup>
              </SelectContent>
            </Select>
          </FormField>
          <div className="flex items-end pb-2">
            <label className="flex items-center gap-2.5 text-body text-ink-2">
              <Switch checked={required} onCheckedChange={setRequired} aria-label={t("settings.fields.required")} />
              {t("settings.fields.required")}
            </label>
          </div>
        </div>
        {type === "select" ? (
          <FormField label={t("settings.fields.options")} htmlFor="field-options" hint={t("settings.fields.optionsHint")}>
            <Input id="field-options" value={options} onChange={(event) => setOptions(event.target.value)} />
          </FormField>
        ) : null}
        {invalid ? <p className="m-0 text-small text-err">{invalid}</p> : null}
        {failure ? <ErrorNotice failure={failure} /> : null}
      </form>
    </Modal>
  );
}
