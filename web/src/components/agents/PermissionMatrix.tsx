import { useMemo, useState } from "react";
import { ChevronRight, Search, X } from "lucide-react";

import { Button } from "@/components/ui/button";
import { EmptyHint } from "@/components/ui/empty";
import { Checkbox } from "@/components/ui/checkbox";
import { Input } from "@/components/ui/input";
import { Pill } from "@/components/ui/pill";
import { useI18n } from "@/lib/i18n";
import { cn } from "@/lib/cn";
import {
  PERMISSION_CATEGORIES,
  PERMISSION_ITEMS,
  PERMISSION_TOTAL,
  permissionsByCategory,
  selectionState,
  toggleCategory,
  type PermissionCategoryKey,
  type PermissionItem,
} from "@/lib/permissions";


export interface PermissionMatrixProps {
  selected: string[];
  onChange: (next: string[]) => void;
  disabledPoints?: ReadonlySet<string>;
  /** Categories expanded by default on open. */
  defaultOpen?: string[];
  /** Read-only: can view and expand, but not change the selection. */
  readOnly?: boolean;
}

/**
 * Permission matrix: whole-category toggle, indeterminate state, per-item selection and bulk clear.
 *
 * Expanding/collapsing only affects presentation, not selection; the tri-state and counts are always
 * derived from the same selected set, so category, item and bulk-clear results stay consistent and
 * the save request reads only this set.
 */
export function PermissionMatrix({ selected, onChange, disabledPoints, defaultOpen, readOnly }: PermissionMatrixProps) {
  const { t } = useI18n();
  const [query, setQuery] = useState("");
  const [open, setOpen] = useState<Set<string>>(() => new Set(defaultOpen ?? ["app_delivery", "app_ops"]));

  const selectedSet = useMemo(() => new Set(selected), [selected]);
  const keyword = query.trim().toLowerCase();

  const matches = useMemo(() => {
    const result = new Map<string, PermissionItem[]>();
    for (const category of PERMISSION_CATEGORIES) {
      const items = permissionsByCategory(category.key).filter((item) => {
        if (!keyword) return true;
        const text = `${t(item.labelKey)} ${t(item.descriptionKey)} ${item.point}`.toLowerCase();
        return text.includes(keyword);
      });
      if (items.length > 0) result.set(category.key, items);
    }
    return result;
  }, [keyword, t]);

  const enabledCount = PERMISSION_ITEMS.filter((item) => !disabledPoints?.has(item.point)).length;
  const selectedEnabled = PERMISSION_ITEMS.filter(
    (item) => selectedSet.has(item.point) && !disabledPoints?.has(item.point),
  ).length;

  const toggleItem = (item: PermissionItem) => {
    if (readOnly || disabledPoints?.has(item.point)) return;
    const next = new Set(selectedSet);
    if (next.has(item.point)) next.delete(item.point);
    else next.add(item.point);
    onChange([...next]);
  };

  const toggleAll = (categoryKey: PermissionCategoryKey) => {
    if (readOnly) return;
    const points = permissionsByCategory(categoryKey)
      .filter((item) => !disabledPoints?.has(item.point))
      .map((item) => item.point);
    const current = selectionState(selectedSet, points);
    onChange([...toggleCategory(selectedSet, points, current !== true)]);
  };

  const toggleOpen = (categoryKey: string) => {
    setOpen((current) => {
      const next = new Set(current);
      if (next.has(categoryKey)) next.delete(categoryKey);
      else next.add(categoryKey);
      return next;
    });
  };

  return (
    <div className="flex flex-col gap-3">
      <div className="flex flex-wrap items-center gap-2.5">
        <div className="relative w-full min-w-0 flex-1 sm:min-w-[200px] desk:max-w-[280px]">
          <Search className="ic pointer-events-none absolute left-2.5 top-1/2 -translate-y-1/2 text-ink-3" aria-hidden="true" />
          <Input
            value={query}
            onChange={(event) => setQuery(event.target.value)}
            placeholder={t("agent.perm.search")}
            aria-label={t("agent.perm.search")}
            className="h-9 bg-surface pl-8 pr-8"
          />
          {query ? (
            <button
              type="button"
              onClick={() => setQuery("")}
              aria-label={t("common.clear")}
              className="absolute right-1.5 top-1/2 grid h-6 w-6 -translate-y-1/2 place-items-center rounded-xs text-ink-3 hover:bg-surface-3 hover:text-ink"
            >
              <X className="ic h-3.5 w-3.5" />
            </button>
          ) : null}
        </div>
        <span className="text-mini text-ink-3" aria-live="polite">
          {t("agent.perm.summary", { selected: selectedEnabled, total: enabledCount || PERMISSION_TOTAL })}
        </span>
        <div className="ml-auto flex flex-wrap items-center gap-2">
          <Button
            size="sm"
            variant="ghost"
            onClick={() => setOpen(new Set(PERMISSION_CATEGORIES.map((category) => category.key)))}
          >
            {t("agent.perm.expandAll")}
          </Button>
          <Button
            size="sm"
            disabled={readOnly || selectedSet.size === 0}
            onClick={() => onChange([])}
          >
            <X className="ic" aria-hidden="true" />
            {t("agent.perm.clear")}
          </Button>
        </div>
      </div>

      <div className="flex flex-col gap-2.5">
        {PERMISSION_CATEGORIES.map((category) => {
          const items = matches.get(category.key);
          if (!items) return null;
          const Icon = category.icon;
          const points = permissionsByCategory(category.key)
            .filter((item) => !disabledPoints?.has(item.point))
            .map((item) => item.point);
          const state = selectionState(selectedSet, points);
          const count = points.filter((point) => selectedSet.has(point)).length;
          const expanded = keyword ? true : open.has(category.key);

          return (
            <div key={category.key} className="overflow-hidden rounded-[10px] border border-line bg-surface">
              <div className="flex items-center gap-3 px-4 py-3">
                <Checkbox
                  checked={state === "mixed" ? "indeterminate" : state}
                  aria-label={t("agent.perm.toggleCategory", { name: t(category.labelKey) })}
                  onCheckedChange={() => toggleAll(category.key)}
                  disabled={readOnly || points.length === 0}
                />
                <span className="grid h-8 w-8 flex-none place-items-center rounded-[10px] bg-sage-100 text-brand-500">
                  <Icon className="ic" aria-hidden="true" />
                </span>
                <button
                  type="button"
                  onClick={() => toggleOpen(category.key)}
                  aria-expanded={expanded}
                  className="min-w-0 flex-1 text-left focus-visible:outline-none focus-visible:shadow-ring"
                >
                  <b className="block text-base font-semibold text-ink">{t(category.labelKey)}</b>
                  <small className="block text-small text-ink-3">{t(category.descriptionKey)}</small>
                </button>
                <button
                  type="button"
                  onClick={() => toggleOpen(category.key)}
                  aria-label={t(expanded ? "common.collapse" : "common.expand")}
                  className="flex items-center gap-2 rounded-xs px-1 py-0.5 text-small text-ink-3 hover:text-ink focus-visible:outline-none focus-visible:shadow-ring"
                >
                  <span className="mono [font-family:var(--mono)]">
                    {count} / {points.length}
                  </span>
                  <ChevronRight
                    className={cn("ic transition-transform duration-250 ease-ease", expanded && "rotate-90")}
                    aria-hidden="true"
                  />
                </button>
              </div>

              {expanded ? (
                <div className="grid animate-rise grid-cols-1 gap-x-4 gap-y-0.5 px-3 pb-3.5 desk:grid-cols-2 desk:px-4 desk:pl-[60px]">
                  {items.map((item) => {
                    const checked = selectedSet.has(item.point);
                    const disabled = disabledPoints?.has(item.point) ?? false;
                    return (
                      <label
                        key={item.point}
                        title={disabled ? t("agent.perm.unsupported") : undefined}
                        className={cn(
                          "flex items-start gap-2.5 rounded-[9px] px-2 py-[7px] text-left text-body transition-colors duration-150",
                          "focus-within:shadow-ring",
                          disabled ? "cursor-not-allowed opacity-55" : readOnly ? "cursor-default" : "cursor-pointer hover:bg-surface-2",
                        )}
                      >
                        <Checkbox
                          className="mt-0.5"
                          checked={checked}
                          onCheckedChange={() => toggleItem(item)}
                          disabled={disabled || readOnly}
                        />
                        <span className="min-w-0 flex-1">
                          <span className="block text-body text-ink">{t(item.labelKey)}</span>
                          <small className="block text-tiny text-ink-3">{t(item.descriptionKey)}</small>
                        </span>
                        {item.risky ? (
                          <Pill tone="err" size="sm" className="mt-0.5 flex-none">
                            {t("agent.perm.risk")}
                          </Pill>
                        ) : null}
                      </label>
                    );
                  })}
                </div>
              ) : null}
            </div>
          );
        })}
        {matches.size === 0 ? (
          <EmptyHint className="rounded-[10px] border border-dashed border-line-2 py-8" title={t("agent.perm.noMatch", { query })} />
        ) : null}
      </div>
    </div>
  );
}
