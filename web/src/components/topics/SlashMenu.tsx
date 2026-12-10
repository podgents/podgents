import { useEffect, useMemo, useRef, type KeyboardEvent } from "react";
import { CornerDownRight, FileText, GitBranch, Image as ImageIcon, Plug, Sparkles, Upload } from "lucide-react";

import { MosaicSpinner } from "@/components/gent/MosaicSpinner";
import { PopoverContent } from "@/components/ui/popover";
import { cn } from "@/lib/cn";
import { useI18n } from "@/lib/i18n";
import {
  SLASH_CATEGORY_ORDER,
  filterSlashItems,
  type SlashCategory,
  type SlashItem,
  type SlashTab,
} from "@/lib/slashMenu";

/** Max items shown per category in the unfiltered "All" overview so Skills, MCP, and Files stay visible at once. */
const OVERVIEW_CATEGORY_LIMIT = 3;

export interface VisibleSlashGroup {
  category: SlashCategory;
  items: SlashItem[];
  totalCount: number;
}

export interface VisibleSlashLayout {
  groups: VisibleSlashGroup[];
  flatItems: SlashItem[];
  availableCategories: SlashCategory[];
}

/**
 * Computes the visible groups and flat keyboard-navigable option list for the slash menu.
 */
export function buildVisibleSlashLayout(
  allItems: readonly SlashItem[],
  query: string,
  tab: SlashTab,
): VisibleSlashLayout {
  const categorySet = new Set<SlashCategory>();
  for (const item of allItems) categorySet.add(item.category);
  const availableCategories = SLASH_CATEGORY_ORDER.filter((cat) => categorySet.has(cat));

  const filtered = filterSlashItems(allItems, query, tab);
  const grouped = new Map<SlashCategory, SlashItem[]>();
  for (const item of filtered) {
    const list = grouped.get(item.category);
    if (list) list.push(item);
    else grouped.set(item.category, [item]);
  }

  const shouldCap = tab === "all" && query.trim().length === 0 && grouped.size > 1;
  const groups: VisibleSlashGroup[] = [];
  const flatItems: SlashItem[] = [];

  // When searching, order sections by their highest-ranked match so the best hit is always first.
  const orderedCategories =
    query.trim().length > 0
      ? [...grouped.keys()]
      : SLASH_CATEGORY_ORDER.filter((category) => grouped.has(category));

  for (const category of orderedCategories) {
    const list = grouped.get(category);
    if (!list || list.length === 0) continue;
    const shown = shouldCap ? list.slice(0, OVERVIEW_CATEGORY_LIMIT) : list;
    groups.push({ category, items: shown, totalCount: list.length });
    flatItems.push(...shown);
  }

  return { groups, flatItems, availableCategories };
}

/**
 * Handles ArrowUp / ArrowDown / Enter / Tab / Escape navigation while the slash menu is open.
 * Returns true if the event was consumed.
 */
export function handleSlashKeyDown(
  event: KeyboardEvent<HTMLElement>,
  {
    open,
    items,
    activeIndex,
    setActiveIndex,
    onSelect,
    onClose,
  }: {
    open: boolean;
    items: readonly SlashItem[];
    activeIndex: number;
    setActiveIndex: (updater: (index: number) => number) => void;
    onSelect: (item: SlashItem) => void;
    onClose: () => void;
  },
): boolean {
  if (!open) return false;
  if (event.nativeEvent.isComposing) return false;
  if (event.key === "Escape") {
    event.preventDefault();
    event.stopPropagation();
    onClose();
    return true;
  }
  if (items.length === 0) return false;
  if (event.key === "ArrowDown") {
    event.preventDefault();
    event.stopPropagation();
    setActiveIndex((index) => (index + 1) % items.length);
    return true;
  }
  if (event.key === "ArrowUp") {
    event.preventDefault();
    event.stopPropagation();
    setActiveIndex((index) => (index - 1 + items.length) % items.length);
    return true;
  }
  if ((event.key === "Enter" || event.key === "Tab") && !event.shiftKey) {
    event.preventDefault();
    event.stopPropagation();
    const item = items[activeIndex] ?? items[0];
    if (item) onSelect(item);
    return true;
  }
  return false;
}

function SlashItemIcon({ kind }: { kind: SlashItem["iconKind"] }) {
  switch (kind) {
    case "skill":
      return (
        <span className="grid size-6 flex-none place-items-center rounded-md bg-sage-100 text-brand-500">
          <Sparkles className="size-3.5" aria-hidden="true" />
        </span>
      );
    case "mcp":
      return (
        <span className="grid size-6 flex-none place-items-center rounded-md bg-surface-3 text-ink-2">
          <Plug className="size-3.5" aria-hidden="true" />
        </span>
      );
    case "upload":
      return (
        <span className="grid size-6 flex-none place-items-center rounded-md bg-surface-3 text-ink-2">
          <Upload className="size-3.5" aria-hidden="true" />
        </span>
      );
    case "image":
      return (
        <span className="grid size-6 flex-none place-items-center rounded-md bg-surface-3 text-ink-2">
          <ImageIcon className="size-3.5" aria-hidden="true" />
        </span>
      );
    case "file":
      return (
        <span className="grid size-6 flex-none place-items-center rounded-md bg-surface-3 text-ink-2">
          <FileText className="size-3.5" aria-hidden="true" />
        </span>
      );
    case "repo":
      return (
        <span className="grid size-6 flex-none place-items-center rounded-md bg-surface-3 text-ink-2">
          <GitBranch className="size-3.5" aria-hidden="true" />
        </span>
      );
    case "subtopic":
      return (
        <span className="grid size-6 flex-none place-items-center rounded-md bg-surface-3 text-ink-2">
          <CornerDownRight className="size-3.5" aria-hidden="true" />
        </span>
      );
  }
}

export interface SlashMenuContentProps {
  layout: VisibleSlashLayout;
  tab: SlashTab;
  onTabChange: (tab: SlashTab) => void;
  activeIndex: number;
  onActiveIndexChange: (index: number) => void;
  onSelect: (item: SlashItem) => void;
  loading?: boolean;
  side?: "top" | "bottom";
}

/**
 * Floating `/` resource picker popover content for Skills, MCP servers, Files, Repositories, and Actions.
 */
export function SlashMenuContent({
  layout,
  tab,
  onTabChange,
  activeIndex,
  onActiveIndexChange,
  onSelect,
  loading = false,
  side = "top",
}: SlashMenuContentProps) {
  const { t } = useI18n();
  const optionRefs = useRef<Array<HTMLButtonElement | null>>([]);

  useEffect(() => {
    optionRefs.current[activeIndex]?.scrollIntoView?.({ block: "nearest" });
  }, [activeIndex, layout.flatItems.length]);

  const indexById = useMemo(() => {
    const map = new Map<string, number>();
    layout.flatItems.forEach((item, index) => map.set(item.id, index));
    return map;
  }, [layout.flatItems]);

  const categoryLabel = (category: SlashCategory) => t(`chat.slash.category.${category}`);

  const showTabs = layout.availableCategories.length > 1;
  const showSectionHeaders = tab === "all" && layout.groups.length > 1;

  return (
    <PopoverContent
      side={side}
      align="start"
      sideOffset={8}
      className="w-[min(360px,calc(100vw-24px))] p-1.5"
      onOpenAutoFocus={(event) => event.preventDefault()}
      aria-label={t("chat.slash")}
    >
      {showTabs ? (
        <div
          className="mb-1 flex items-center gap-0.5 overflow-x-auto border-b border-line-soft pb-1.5"
          role="tablist"
          aria-label={t("chat.slash")}
        >
          {(["all", ...layout.availableCategories] as SlashTab[]).map((entry) => {
            const selected = tab === entry;
            return (
              <button
                key={entry}
                type="button"
                role="tab"
                aria-selected={selected}
                onMouseDown={(event) => {
                  event.preventDefault();
                  onTabChange(entry);
                }}
                onPointerDown={(event) => {
                  if (event.pointerType === "mouse") return;
                  event.preventDefault();
                  onTabChange(entry);
                }}
                className={cn(
                  "flex-none rounded-md px-2 py-1 text-tiny font-medium transition-colors duration-150",
                  selected ? "bg-surface-3 text-ink" : "text-ink-3 hover:bg-surface-3/60 hover:text-ink",
                )}
              >
                {entry === "all" ? t("chat.slash.all") : categoryLabel(entry)}
              </button>
            );
          })}
          {loading ? (
            <span className="ms-auto flex-none pe-1 text-ink-4" aria-label={t("common.loading")}>
              <MosaicSpinner size={11} />
            </span>
          ) : null}
        </div>
      ) : loading ? (
        <div className="mb-1 flex items-center justify-end px-2 py-0.5 text-ink-4" aria-label={t("common.loading")}>
          <MosaicSpinner size={11} />
        </div>
      ) : null}

      <div
        role="listbox"
        aria-label={t("chat.slash")}
        className={cn(
          "overflow-y-auto overscroll-contain",
          side === "bottom" ? "max-h-[min(240px,32dvh)]" : "max-h-[min(360px,48dvh)]",
        )}
      >
        {layout.flatItems.length === 0 ? (
          <div className="px-2 py-3 text-center text-mini text-ink-3">{t("chat.slash.empty")}</div>
        ) : (
          layout.groups.map((group, groupIndex) => {
            const hiddenCount = group.totalCount - group.items.length;
            return (
              <div key={group.category} className={cn(groupIndex > 0 && showSectionHeaders && "mt-1.5")}>
                {showSectionHeaders ? (
                  <div className="flex items-center justify-between px-2 py-1 text-micro font-medium text-ink-4">
                    <span>{categoryLabel(group.category)}</span>
                    {hiddenCount > 0 ? (
                      <button
                        type="button"
                        onMouseDown={(event) => {
                          event.preventDefault();
                          onTabChange(group.category);
                        }}
                        onPointerDown={(event) => {
                          if (event.pointerType === "mouse") return;
                          event.preventDefault();
                          onTabChange(group.category);
                        }}
                        className="rounded px-1 text-micro font-medium text-ink-3 transition-colors hover:bg-surface-3 hover:text-ink"
                      >
                        +{hiddenCount}
                      </button>
                    ) : null}
                  </div>
                ) : null}

                {group.items.map((item) => {
                  const index = indexById.get(item.id) ?? 0;
                  const active = index === activeIndex;
                  return (
                    <button
                      key={item.id}
                      ref={(node) => {
                        optionRefs.current[index] = node;
                      }}
                      type="button"
                      role="option"
                      aria-selected={active}
                      className={cn(
                        "flex min-h-10 w-full items-center gap-2.5 rounded-[9px] px-2 py-1.5 text-left text-body transition-colors duration-100 desk:min-h-0",
                        active ? "bg-surface-3 text-ink" : "text-ink-2 hover:bg-surface-3/70 hover:text-ink",
                      )}
                      onMouseEnter={() => onActiveIndexChange(index)}
                      onMouseDown={(event) => {
                        event.preventDefault();
                        onSelect(item);
                      }}
                      onPointerDown={(event) => {
                        if (event.pointerType === "mouse") return;
                        event.preventDefault();
                        onSelect(item);
                      }}
                    >
                      <SlashItemIcon kind={item.iconKind} />
                      <div className="min-w-0 flex-1">
                        <div className="truncate font-medium">{item.label}</div>
                        {item.detail ? (
                          <div className="truncate text-tiny text-ink-3">{item.detail}</div>
                        ) : null}
                      </div>
                    </button>
                  );
                })}
              </div>
            );
          })
        )}
      </div>
    </PopoverContent>
  );
}
