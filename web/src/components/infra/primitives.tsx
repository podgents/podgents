import { useCallback, useState, type ReactNode } from "react";
import { Send } from "lucide-react";

import { AgentDelegationStage, type useAgentDelegation } from "@/components/create/delegation";
import { AgentFillBack, AgentFillEntry } from "@/components/agents/AgentPicker";
import { ObjectAlertControls } from "@/components/alerting/ObjectAlertControls";
import { ResponsibleAgentControl } from "@/components/ops/ResponsibleAgentControl";
import { MosaicSpinner } from "@/components/gent/MosaicSpinner";
import { PageScaffold } from "@/components/shell/AppShell";
import { BackLink, DetailHeader, SectionCard } from "@/components/shell/ModulePage";
import { Button } from "@/components/ui/button";
import { Checkbox } from "@/components/ui/checkbox";
import { FormField } from "@/components/ui/form-field";
import { Input } from "@/components/ui/input";
import { Modal } from "@/components/ui/modal";
import { RichTextInput } from "@/components/ui/rich-text-input";
import { Switch } from "@/components/ui/switch";
import { useOperationTracker } from "@/hooks/useInfra";
import { ApiFailure } from "@/lib/errors";
import { useI18n } from "@/lib/i18n";
import { cancelOperation, retryOperation, type ClusterOperation, type DependencyCheck } from "@/lib/infra";
import { useSession } from "@/lib/session";
import { cn } from "@/lib/cn";
import { InfraError } from "./shared";
import { SimpleSelect, type SelectOption } from "./uiKit";

export {
  ActionIcon, DetailField, EmptyBox, IconBtn, LabeledIconBtn, ModalLead, MonoTag,
  SearchInput, SimpleSelect as InfraSelect, SpinnerBox, toFailure, useAbortLoad, useAsyncAction,
  type IconComp, type SelectOption,
} from "./uiKit";

export const checksFrom = (f: ApiFailure): DependencyCheck[] | undefined =>
  Array.isArray(f.details.checks) ? (f.details.checks as DependencyCheck[]) : undefined;
export const scrollToAlerts = () =>
  document.getElementById("object-alerting-section")?.scrollIntoView({ behavior: "smooth", block: "start" });

/** Tracks a ClusterOperation with unified retry and cancel handlers. */
export function useOperationRunner(operation: ClusterOperation | null, onSettled?: (op: ClusterOperation) => void) {
  const session = useSession();
  const [cancelling, setCancelling] = useState(false);
  const tracker = useOperationTracker(session.config, operation, onSettled);
  const current = tracker.operation ?? operation;
  const exec = useCallback(async (kind: "retry" | "cancel", onUpdate?: (op: ClusterOperation) => void, onError?: (f: ApiFailure | null) => void) => {
    if (!current || (kind === "cancel" && cancelling)) return undefined;
    if (kind === "cancel") setCancelling(true);
    try {
      const ws = session.config.workspaceId ?? "";
      const next = kind === "retry" ? await retryOperation(session.config, ws, current.id) : await cancelOperation(session.config, ws, current.id);
      tracker.replace(next); onUpdate?.(next); return next;
    } catch (err) { onError?.(err instanceof ApiFailure ? err : null); return undefined; }
    finally { if (kind === "cancel") setCancelling(false); }
  }, [cancelling, current, session.config, tracker]);
  return { current, cancelling, replace: tracker.replace, exec };
}

/** Shared detail page shell with back link, header, responsible-agent and alert controls. */
export function InfraDetailShell({
  backLabel, onBack, topRight, headerExtra, wash = true, media, title, badges, subtitle, meta,
  actions, footer, scopeKind, scopeId, scopeName, showControls = true, canManageOwner = false, onOpenAlerts, children,
}: {
  backLabel: string; onBack: () => void; topRight?: ReactNode; headerExtra?: ReactNode; wash?: boolean;
  media: ReactNode; title: string; badges?: ReactNode; subtitle?: string; meta?: ReactNode; actions?: ReactNode; footer?: ReactNode;
  scopeKind: "cluster" | "environment" | "machine"; scopeId: string; scopeName: string;
  showControls?: boolean; canManageOwner?: boolean; onOpenAlerts?: () => void; children: ReactNode;
}) {
  return (
    <PageScaffold wide header={
      <div className="flex flex-col gap-3">
        <div className="flex items-center justify-between gap-2"><BackLink label={backLabel} onClick={onBack} />{topRight}</div>
        <DetailHeader
          wash={wash} media={media} title={title} badges={badges} subtitle={subtitle} meta={meta} footer={footer}
          actions={showControls || actions ? (
            <>
              {showControls ? <>
                <ResponsibleAgentControl objectKind={scopeKind} objectId={scopeId} objectName={scopeName} canManage={canManageOwner} />
                <ObjectAlertControls scopeKind={scopeKind} scopeId={scopeId} onOpenAlerts={onOpenAlerts ?? scrollToAlerts} />
              </> : null}
              {actions}
            </>
          ) : null}
        />
        {headerExtra}
      </div>
    }>
      {children}
    </PageScaffold>
  );
}

export interface FieldFormModalProps {
  open: boolean; onClose: () => void; parent?: string; title: string; description?: string; size?: "default" | "wide";
  lead?: ReactNode; cancelLabel?: string; submitLabel: string; submitVariant?: "primary" | "danger"; submitDisabled?: boolean;
  busy?: boolean; lockCloseOnBusy?: boolean; onSubmit: () => void; failure?: ApiFailure | null; onRetry?: () => void;
  delegation?: ReturnType<typeof useAgentDelegation>; delegationLabel?: string; onDelegateSubmit?: () => void; children?: ReactNode;
}

/** Unified modal for confirmation and form workflows with optional agent delegation. */
export function FieldFormModal({
  open, onClose, parent, title, description, size, lead, cancelLabel, submitLabel, submitVariant = "primary",
  submitDisabled, busy = false, lockCloseOnBusy = false, onSubmit, failure, onRetry,
  delegation, delegationLabel, onDelegateSubmit, children,
}: FieldFormModalProps) {
  const { t } = useI18n();
  const isManual = !delegation || delegation.stage === "manual";
  return (
    <Modal
      open={open} onClose={() => !(lockCloseOnBusy && busy) && onClose()} parent={parent ?? t("infra.title")}
      title={title} description={description} size={size} lead={lead}
      headerAction={delegation ? (isManual ? <AgentFillEntry onClick={delegation.openPicker} disabled={busy} label={delegationLabel} /> : <AgentFillBack onClick={delegation.backToManual} disabled={delegation.busy} />) : undefined}
      footer={
        <>
          <Button onClick={onClose} disabled={lockCloseOnBusy && busy}>{cancelLabel ?? t("common.cancel")}</Button>
          {delegation?.stage === "brief" ? (
            <Button variant="primary" disabled={!delegation.ready || delegation.busy} onClick={onDelegateSubmit}><Send className="ic" aria-hidden="true" />{t("create.submit")}</Button>
          ) : delegation?.stage === "pick" ? null : (
            <Button variant={submitVariant} onClick={onSubmit} disabled={busy || submitDisabled}>{busy ? <MosaicSpinner size={14} /> : null}{submitLabel}</Button>
          )}
        </>
      }
    >
      {delegation && !isManual ? <AgentDelegationStage state={delegation} /> : children}
      {failure ? <InfraError failure={failure} checks={checksFrom(failure)} onRetry={onRetry} /> : null}
    </Modal>
  );
}

/** Confirmation dialog specialization built on FieldFormModal. */
export function ConfirmActionModal({
  body, bodyTone = "neutral", confirmLabel, confirmVariant = "danger", disabled, onConfirm, children, ...rest
}: Omit<FieldFormModalProps, "submitLabel" | "submitVariant" | "submitDisabled" | "onSubmit"> & {
  body?: ReactNode; bodyTone?: "neutral" | "err" | "warn"; confirmLabel: string; confirmVariant?: "danger" | "primary";
  disabled?: boolean; onConfirm: () => void;
}) {
  const boxCls = bodyTone === "err" ? "border-err-line bg-err-bg" : bodyTone === "warn" ? "border-warn-line bg-warn-bg" : "border-line bg-surface-2";
  return (
    <FieldFormModal {...rest} submitLabel={confirmLabel} submitVariant={confirmVariant} submitDisabled={disabled} lockCloseOnBusy onSubmit={onConfirm}>
      {body ? <div className={cn("rounded-xl border px-3.5 py-3 text-mini text-ink-2", boxCls)}>{body}</div> : null}
      {children}
    </FieldFormModal>
  );
}

export interface FieldSpec {
  kind: "input" | "textarea" | "select" | "switch"; id: string; label: string; hint?: string; required?: boolean;
  value?: string; checked?: boolean; onChange?: (v: string) => void; onCheckedChange?: (v: boolean) => void;
  options?: SelectOption[]; text?: string; type?: string; placeholder?: string; min?: number; max?: number;
  rows?: number; plain?: boolean; mono?: boolean; autoFocus?: boolean; readOnly?: boolean; disabled?: boolean;
  inputMode?: "numeric" | "text"; spellCheck?: boolean; autoComplete?: string;
}

export function RenderField({ field: f }: { field: FieldSpec }) {
  const control = f.kind === "textarea"
    ? <RichTextInput id={f.id} rows={f.rows ?? 3} plain={f.plain} spellCheck={f.spellCheck} value={f.value ?? ""} onChange={(v) => f.onChange?.(v)} placeholder={f.placeholder} />
    : f.kind === "select"
      ? <SimpleSelect id={f.id} value={f.value ?? ""} onValueChange={(v) => f.onChange?.(v)} options={f.options ?? []} placeholder={f.placeholder} />
      : f.kind === "switch"
        ? <div className="flex h-9 items-center gap-2 rounded-sm border border-line bg-surface px-3"><Switch id={f.id} checked={Boolean(f.checked)} onCheckedChange={(v) => f.onCheckedChange?.(v)} aria-label={f.label} /><span className="text-mini text-ink-2">{f.text}</span></div>
        : <Input id={f.id} type={f.type} value={f.value ?? ""} onChange={(e) => f.onChange?.(e.target.value)} placeholder={f.placeholder} min={f.min} max={f.max} readOnly={f.readOnly} disabled={f.disabled} inputMode={f.inputMode} autoFocus={f.autoFocus} data-autofocus={f.autoFocus ? "" : undefined} autoComplete={f.autoComplete ?? (f.type === "password" ? "new-password" : "off")} spellCheck={f.spellCheck ?? (f.type === "password" || f.mono ? false : undefined)} className={f.mono ? "font-mono text-mini" : undefined} />;
  return <FormField label={f.label} htmlFor={f.id} hint={f.hint} required={f.required}>{control}</FormField>;
}

export const FieldGrid = ({ fields, cols = 2, className }: { fields: (FieldSpec | null | false)[]; cols?: 1 | 2; className?: string }) => (
  <div className={cn("grid gap-3", cols === 2 && "desk:grid-cols-2", className)}>
    {fields.filter(Boolean).map((f) => <RenderField key={(f as FieldSpec).id} field={f as FieldSpec} />)}
  </div>
);

export function ChecklistBox<T extends { id: string }>({ items, selected, onChange, emptyText, renderRow }: {
  items: T[]; selected: string[]; onChange: (next: string[]) => void; emptyText?: string; renderRow: (item: T) => ReactNode;
}) {
  return (
    <div className="flex max-h-48 flex-col overflow-auto rounded-xl border border-line">
      {items.length === 0 ? <div className="px-3 py-2 text-tiny text-ink-3">{emptyText}</div> : items.map((item) => (
        <label key={item.id} className="flex items-center gap-2 border-b border-line-soft px-3 py-2 text-mini last:border-b-0 hover:bg-surface-2">
          <Checkbox checked={selected.includes(item.id)} onCheckedChange={(v) => onChange(v === true ? [...selected, item.id] : selected.filter((id) => id !== item.id))} />
          {renderRow(item)}
        </label>
      ))}
    </div>
  );
}

export function SectionListCard<T>({ title, count, action, items, emptyText, scroll = false, renderItem }: {
  title: string; count?: number; action?: ReactNode; items: T[]; emptyText: string; scroll?: boolean; renderItem: (item: T, idx: number) => ReactNode;
}) {
  return (
    <SectionCard scroll={scroll} title={title} count={count ?? items.length} action={action} bodyClassName="p-0" className="overflow-hidden">
      {items.length === 0 ? <p className="m-0 px-[18px] py-6 text-small text-ink-4">{emptyText}</p> : <div className="divide-y divide-line-soft">{items.map(renderItem)}</div>}
    </SectionCard>
  );
}
