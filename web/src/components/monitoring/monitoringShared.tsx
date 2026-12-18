import { useState, type FormEvent, type ReactNode } from "react";
import { Pencil, Trash2 } from "lucide-react";

import { ActionIcon, DeleteConfirmModal, SearchInput, SimpleSelect, SpinnerBox, useAbortableData } from "@/components/infra/uiKit";
import { EditorSheetHeader } from "@/components/shell/EditorSheetHeader";
import { Field, FieldLabel } from "@/components/ui/field";
import { StatusDot, Tag } from "@/components/ui/pill";
import { Sheet, SheetContent, SheetFooter } from "@/components/ui/sheet";
import { Switch } from "@/components/ui/switch";
import { useToast } from "@/components/ui/toast";
import type { ClientConfig } from "@/lib/api";
import { cn } from "@/lib/cn";
import { ApiFailure } from "@/lib/errors";
import { useI18n } from "@/lib/i18n";
import type { Locale, MessageKey } from "@/lib/messages";
import { deleteMonitoringConfig, updateMonitoringConfig, type MonitoringConfig, type PluginSchema } from "@/lib/monitoring";
import type { MonitoringRangePreset } from "@/lib/monitoringPanels";

export { DeleteConfirmModal, SearchInput, SimpleSelect, SpinnerBox, useAbortableData };
export interface TargetOption { id: string; name: string }
export interface TargetCatalog { machines: TargetOption[]; clusters: TargetOption[]; environments?: TargetOption[]; apps: TargetOption[] }
export const RANGE_PRESETS: readonly MonitoringRangePreset[] = ["15m", "1h", "6h", "24h", "7d"];

export const i18nOptions = (t: (key: MessageKey) => string, prefix: string, keys: readonly string[]) =>
  keys.map((k) => ({ value: k, label: t(`${prefix}.${k}` as MessageKey) }));

export const refreshSelectOptions = (t: (key: MessageKey) => string) =>
  (["0", "15", "30", "60"] as const).map((v) => ({ value: v, label: v === "0" ? t("monitoring.panel.refreshOff") : `${v}s` }));

export const getPluginLabel = (plugins: PluginSchema[], id: string, locale: Locale) => {
  const p = plugins.find((x) => x.id === id);
  return p ? (p.name[locale] ?? p.name.en ?? id) : id;
};

export function buildTargetNameMap(targets?: TargetCatalog) {
  const map = new Map<string, string>();
  if (targets) for (const [k, list] of [["machine", targets.machines], ["cluster", targets.clusters], ["environment", targets.environments ?? []], ["app", targets.apps]] as const) for (const item of list) map.set(`${k}:${item.id}`, item.name);
  return map;
}

export const SelectField = ({ label, required, ...props }: Parameters<typeof SimpleSelect>[0] & { label: string; required?: boolean }) => (
  <Field><FieldLabel htmlFor={props.id}>{label}{required ? <span className="ml-0.5 text-err">*</span> : null}</FieldLabel><SimpleSelect {...props} /></Field>
);

export const PillButtons = <T extends string | number>({ items, value, onChange, getLabel, className, activeClass, idleClass, itemClass }: {
  items: readonly T[]; value: T; onChange: (next: T) => void; getLabel: (item: T) => ReactNode; className?: string; activeClass: string; idleClass: string; itemClass?: string;
}) => (
  <div className={cn("flex flex-wrap gap-1", className)}>
    {items.map((item) => <button key={String(item)} type="button" onClick={() => onChange(item)} className={cn(itemClass, item === value ? activeClass : idleClass)}>{getLabel(item)}</button>)}
  </div>
);

export const MonitoringSheetShell = ({ open, parent, title, bodyClassName, footerClassName, footer, onClose, onSubmit, children }: {
  open: boolean; parent: string; title: string; bodyClassName?: string; footerClassName?: string; footer: ReactNode; onClose: () => void; onSubmit: (e: FormEvent) => void; children: ReactNode;
}) => (
  <Sheet open={open} onOpenChange={(next) => { if (!next) onClose(); }}>
    <SheetContent side="right" className="flex w-full flex-col gap-0 p-0 desk:w-[min(94vw,560px)]" aria-describedby={undefined}>
      <EditorSheetHeader parent={parent} title={title} />
      <form onSubmit={onSubmit} className="flex min-h-0 flex-1 flex-col">
        <div className={cn("flex min-h-0 flex-1 flex-col overflow-y-auto px-4 py-4 desk:px-5", bodyClassName)}>{children}</div>
        <SheetFooter className={cn("flex-row flex-wrap flex-none items-center gap-2 border-t border-line px-4 py-3 pb-[calc(0.75rem+var(--safe-bottom))] desk:px-5", footerClassName)}>{footer}</SheetFooter>
      </form>
    </SheetContent>
  </Sheet>
);

/** Shared state and CRUD actions for collector configuration lists. */
export function useCollectorActions(config: ClientConfig, ws: string, updateConfigs: (fn: (prev: MonitoringConfig[]) => MonitoringConfig[]) => void, setFailure: (err: ApiFailure | null) => void) {
  const { t } = useI18n();
  const { toast } = useToast();
  const [state, setState] = useState({ open: false, editing: null as MonitoringConfig | null, deleting: null as MonitoringConfig | null });
  const run = async (fn: () => Promise<void>) => { try { await fn(); } catch (err) { if (err instanceof ApiFailure) setFailure(err); } };
  return {
    sheetOpen: state.open, editing: state.editing, deleting: state.deleting,
    openEditor: (editing: MonitoringConfig | null = null) => setState((s) => ({ ...s, open: true, editing })),
    closeEditor: () => setState((s) => ({ ...s, open: false, editing: null })),
    setDeleting: (deleting: MonitoringConfig | null) => setState((s) => ({ ...s, deleting })),
    toggleEnabled: (item: MonitoringConfig, enabled: boolean) => run(async () => {
      const { id, name, scope_kind, scope_id, plugin, mode, interval_seconds, labels, form_values, raw_toml } = item;
      const updated = await updateMonitoringConfig(config, ws, id, { name, scope_kind, scope_id, plugin, mode, enabled, interval_seconds, labels, form_values, raw_toml });
      updateConfigs((prev) => prev.map((c) => (c.id === updated.id ? updated : c)));
      toast({ message: t("monitoring.configs.saved") });
    }),
    confirmDelete: () => state.deleting ? run(async () => {
      const id = state.deleting!.id;
      await deleteMonitoringConfig(config, ws, id);
      updateConfigs((prev) => prev.filter((c) => c.id !== id));
      setState((s) => ({ ...s, deleting: null }));
      toast({ message: t("monitoring.configs.deleted") });
    }) : Promise.resolve(),
  };
}

export function CollectorConfigRow({ item, pluginName, canEdit, extraTags, trailingMeta, className, onToggle, onEdit, onDelete }: {
  item: MonitoringConfig; pluginName: string; canEdit: boolean; extraTags?: ReactNode; trailingMeta?: ReactNode; className?: string; onToggle: (checked: boolean) => void; onEdit: () => void; onDelete: () => void;
}) {
  const { t } = useI18n();
  return (
    <div className={cn("flex flex-wrap items-center justify-between gap-3 border-b border-line-soft px-[18px] py-3 last:border-b-0 transition-colors hover:bg-surface-2/60", className)}>
      <div className="flex min-w-0 flex-wrap items-center gap-2"><StatusDot tone={item.enabled ? "ok" : "off"} /><span className="truncate text-body font-medium text-ink">{item.name}</span><Tag>{pluginName}</Tag>{extraTags}<Tag className="font-mono">{item.interval_seconds}s</Tag></div>
      {trailingMeta || canEdit ? (
        <div className="flex items-center gap-2">
          {trailingMeta}
          {canEdit ? <><Switch checked={item.enabled} onCheckedChange={onToggle} aria-label={item.name} /><ActionIcon size="icon" icon={Pencil} iconClass="ic" label={t("monitoring.configs.edit")} onClick={onEdit} /><ActionIcon size="icon" icon={Trash2} iconClass="ic" label={t("common.delete")} onClick={onDelete} /></> : null}
        </div>
      ) : null}
    </div>
  );
}
