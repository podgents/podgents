import { useCallback, useEffect, useRef, useState, type ComponentType, type DependencyList, type ReactNode } from "react";
import { Search } from "lucide-react";

import { MosaicSpinner } from "@/components/gent/MosaicSpinner";
import { Button, type ButtonProps } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { Modal } from "@/components/ui/modal";
import { Tag } from "@/components/ui/pill";
import { Select, SelectContent, SelectGroup, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select";
import { MIN_ACTION_MS, useMinimumVisible } from "@/hooks/useMinimumVisible";
import { cn } from "@/lib/cn";
import { ApiFailure } from "@/lib/errors";
import { useI18n } from "@/lib/i18n";

export type IconComp = ComponentType<{ className?: string; "aria-hidden"?: boolean | "true" | "false" }>;
export interface SelectOption { value: string; label: ReactNode }

const LEAD_CLS = { brand: "bg-sage-100 text-brand-500", err: "bg-err-bg text-err", warn: "bg-warn-bg text-warn", info: "bg-info-bg text-info", neutral: "bg-surface-3 text-ink-2" } as const;

export const toFailure = (err: unknown) => (err instanceof ApiFailure ? err : null);

export const ModalLead = ({ icon, tone = "brand" }: { icon: ReactNode; tone?: keyof typeof LEAD_CLS }) => (
  <span className={cn("grid h-9 w-9 place-items-center rounded-[10px]", LEAD_CLS[tone])}>{icon}</span>
);

export const EmptyBox = ({ title, hint, center = false }: { title: string; hint?: string; center?: boolean }) => (
  <div className={cn("rounded-lg border border-dashed border-line-2 bg-surface-2 px-4", center ? "py-6 text-center" : "py-4")}>
    <div className="text-mini font-medium text-ink">{title}</div>
    {hint ? <div className="mt-0.5 text-tiny text-ink-3">{hint}</div> : null}
  </div>
);

export const SpinnerBox = ({ size = 20, className = "py-12" }: { size?: number; className?: string }) => (
  <div className={cn("grid place-items-center", className)}><MosaicSpinner size={size} /></div>
);

export const MonoTag = ({ className, title, children }: { className?: string; title?: string; children: ReactNode }) => (
  <Tag className={cn("font-mono text-micro", className)} title={title}>{children}</Tag>
);

export const DetailField = ({ label, value, mono = false, valueClass, children }: {
  label: string; value?: string; mono?: boolean; valueClass?: string; children?: ReactNode;
}) => (
  <div className="min-w-0">
    <div className="text-micro text-ink-4">{label}</div>
    {children ?? <div className={cn("truncate text-mini text-ink-2", mono && "font-mono", valueClass)} title={value}>{value}</div>}
  </div>
);

export const IconBtn = ({ icon, label, title, size = "icon-xs", className, disabled, onClick }: {
  icon: ReactNode; label: string; title?: string; size?: ButtonProps["size"]; className?: string; disabled?: boolean; onClick: () => void;
}) => (
  <Button size={size} variant="ghost" className={className} aria-label={label} title={title ?? label} disabled={disabled} onClick={onClick}>{icon}</Button>
);

export const ActionIcon = ({ label, title, icon: Icon, onClick, disabled, spinning, size = "icon-xs", className, iconClass = "h-3.5 w-3.5" }: {
  label: string; title?: string; icon: IconComp; onClick: () => void; disabled?: boolean; spinning?: boolean;
  size?: ButtonProps["size"]; className?: string; iconClass?: string;
}) => (
  <IconBtn size={size} label={label} title={title} disabled={disabled} className={className} onClick={onClick}
    icon={spinning ? <MosaicSpinner size={12} /> : <Icon className={iconClass} aria-hidden="true" />} />
);

export const LabeledIconBtn = ({ icon: Icon, label, onClick, variant = "outline", disabled, spinning, className }: {
  icon: IconComp; label: string; onClick: () => void; variant?: "outline" | "ghost" | "primary";
  disabled?: boolean; spinning?: boolean; className?: string;
}) => (
  <Button size="sm" variant={variant} disabled={disabled} className={className} onClick={onClick}>
    {spinning ? <MosaicSpinner size={12} /> : <Icon className="ic h-3.5 w-3.5" aria-hidden="true" />}{label}
  </Button>
);

export function SimpleSelect({ id, value, onValueChange, options, placeholder, disabled, ariaLabel, className, align, prefix, mono }: {
  id?: string; value: string; onValueChange: (v: string) => void; options: readonly (SelectOption | string)[];
  placeholder?: string; disabled?: boolean; ariaLabel?: string; className?: string; align?: "start" | "center" | "end";
  prefix?: ReactNode; mono?: boolean;
}) {
  return (
    <Select value={value} onValueChange={onValueChange} disabled={disabled}>
      <SelectTrigger id={id} aria-label={ariaLabel} className={className}>
        {prefix ? <div className="flex items-center gap-1.5 truncate">{prefix}<SelectValue placeholder={placeholder} /></div> : <SelectValue placeholder={placeholder} />}
      </SelectTrigger>
      <SelectContent align={align}>
        <SelectGroup>
          {options.map((o) => {
            const val = typeof o === "string" ? o : o.value;
            return <SelectItem key={val} value={val}>{typeof o === "string" ? (mono ? <span className="font-mono">{o}</span> : o) : o.label}</SelectItem>;
          })}
        </SelectGroup>
      </SelectContent>
    </Select>
  );
}

export const SearchInput = ({ value, placeholder, onChange, className, inputClassName = "h-8 pl-8 text-mini" }: {
  value: string; placeholder: string; onChange: (v: string) => void; className?: string; inputClassName?: string;
}) => (
  <div className={cn("relative", className)}>
    <Search className="pointer-events-none absolute left-2.5 top-1/2 size-3.5 -translate-y-1/2 text-ink-4" aria-hidden="true" />
    <Input value={value} placeholder={placeholder} className={inputClassName} onChange={(e) => onChange(e.target.value)} />
  </div>
);

export function DeleteConfirmModal({ open, parent, title, detail, mono, disabled, onClose, onConfirm }: {
  open: boolean; parent: string; title: string; detail?: string; mono?: boolean; disabled?: boolean;
  onClose: () => void; onConfirm: () => void;
}) {
  const { t } = useI18n();
  return (
    <Modal open={open} onClose={onClose} parent={parent} title={title}
      footer={<><Button onClick={onClose}>{t("common.cancel")}</Button><Button variant="danger" disabled={disabled} onClick={onConfirm}>{t("common.delete")}</Button></>}>
      <div className={mono ? "font-mono text-tiny text-ink-3" : "text-small text-ink-3"}>{detail}</div>
    </Modal>
  );
}

/** Tracks busy state, minimum spinner visibility, and ApiFailure for an async mutation. */
export function useAsyncAction(minMs = MIN_ACTION_MS) {
  const [busy, setBusy] = useState(false);
  const busyVisible = useMinimumVisible(busy, minMs);
  const [failure, setFailure] = useState<ApiFailure | null>(null);
  const run = useCallback(async <T,>(fn: () => Promise<T>, onError?: ((err: unknown) => void) | ApiFailure): Promise<T | undefined> => {
    setBusy(true); setFailure(null);
    try { return await fn(); }
    catch (err) {
      setFailure(toFailure(err) ?? (onError instanceof ApiFailure ? onError : null));
      if (typeof onError === "function") onError(err);
      return undefined;
    } finally { setBusy(false); }
  }, []);
  return { busy, busyVisible, failure, setFailure, run };
}

/** Runs an abortable async side-effect loader whenever deps change and exposes manual reload. */
export function useAbortLoad(loader: (signal: AbortSignal) => Promise<void>, deps: DependencyList, enabled = true) {
  const [loading, setLoading] = useState(false);
  const [failure, setFailure] = useState<ApiFailure | null>(null);
  const ctrlRef = useRef<AbortController | null>(null);
  const reload = useCallback(async () => {
    ctrlRef.current?.abort();
    const ctrl = (ctrlRef.current = new AbortController());
    setLoading(true); setFailure(null);
    try { await loader(ctrl.signal); }
    catch (err) { if (!ctrl.signal.aborted) setFailure(toFailure(err)); }
    finally { if (!ctrl.signal.aborted) setLoading(false); }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, deps);
  useEffect(() => {
    if (!enabled) return;
    void reload();
    return () => ctrlRef.current?.abort();
  }, [reload, enabled]);
  return { loading, failure, setFailure, reload };
}

/** Abort-safe stateful async data loader with silent refresh and optional error swallowing. */
export function useAbortableData<T>(
  initial: T, loader: (signal: AbortSignal) => Promise<T>, enabled: boolean, depsKey: string,
  opts?: { resetWhenDisabled?: boolean; swallowError?: boolean },
) {
  const [data, setData] = useState<T>(initial);
  const [loading, setLoading] = useState(enabled);
  const [refreshing, setRefreshing] = useState(false);
  const [failure, setFailure] = useState<ApiFailure | null>(null);
  const fnRef = useRef(loader); fnRef.current = loader;
  const initRef = useRef(initial);
  const swallow = Boolean(opts?.swallowError), reset = Boolean(opts?.resetWhenDisabled);

  const run = useCallback(async (silent: boolean, signal?: AbortSignal) => {
    if (!enabled) return;
    if (silent) setRefreshing(true); else setLoading(true);
    setFailure(null);
    try { const next = await fnRef.current(signal ?? new AbortController().signal); if (!signal?.aborted) setData(next); }
    catch (err) { if (!signal?.aborted) { if (swallow) setData(initRef.current); else if (err instanceof ApiFailure) setFailure(err); } }
    finally { if (!signal?.aborted) { setLoading(false); setRefreshing(false); } }
  }, [enabled, swallow]);

  useEffect(() => {
    if (!enabled) { if (reset) setData(initRef.current); return; }
    const c = new AbortController(); void run(false, c.signal); return () => c.abort();
  }, [run, enabled, depsKey, reset]);

  const reload = useCallback((silent = true) => { void run(silent); }, [run]);
  const retry = useCallback(() => { void run(false); }, [run]);
  return { data, setData, loading, refreshing, failure, setFailure, reload, retry };
}
