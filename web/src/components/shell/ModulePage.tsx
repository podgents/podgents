import { ArrowLeft, ArrowUpDown, ChevronRight, LayoutGrid, List, Plus, Search } from "lucide-react";
import {
  createContext,
  useCallback,
  useContext,
  useEffect,
  useState,
  type ComponentPropsWithoutRef,
  type ReactNode,
} from "react";

import { ErrorNotice } from "@/components/ErrorNotice";
import { PageScaffold, PageToolbar } from "@/components/shell/PageScaffold";
import { Input } from "@/components/ui/input";
import { LoadingPanel, StatePanel } from "@/components/ui/state-panel";
import { Card } from "@/components/ui/card";
import { Segmented } from "@/components/ui/segmented";
import { Select, SelectContent, SelectGroup, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select";
import type { GentExpression, GentProp } from "@/components/gent/geometry";
import { GentFigure } from "@/components/gent/GentFigure";
import { useI18n } from "@/lib/i18n";
import type { ApiFailure } from "@/lib/errors";
import { cn } from "@/lib/cn";

export interface ModuleSearchProps {
  value: string;
  onChange: (value: string) => void;
  placeholder: string;
  label?: string;
  className?: string;
}

/** Search box of a module: same icon, height and padding everywhere. */
export function ModuleSearch({ value, onChange, placeholder, label, className }: ModuleSearchProps) {
  return (
    <div className={cn("relative w-full", className)}>
      <Search
        className="ic pointer-events-none absolute left-2.5 top-1/2 -translate-y-1/2 text-ink-3"
        aria-hidden="true"
      />
      <Input
        value={value}
        onChange={(event) => onChange(event.target.value)}
        placeholder={placeholder}
        aria-label={label ?? placeholder}
        className="pl-8"
      />
    </div>
  );
}

export type ModuleView = "cards" | "list";

const VIEW_STORAGE_PREFIX = "podgents.module.view";

const ModuleViewContext = createContext<ModuleView>("cards");

/** Cards and rows share the same record fields, so a module can switch layout without re-reading data. */
export function useModuleViewMode(): ModuleView {
  return useContext(ModuleViewContext);
}

/** Each module remembers its own layout; a missing or blocked storage falls back to cards. */
function useStoredView(moduleKey: string | undefined) {
  const storageKey = moduleKey ? `${VIEW_STORAGE_PREFIX}.${moduleKey}` : null;
  const read = useCallback((): ModuleView => {
    if (!storageKey) return "cards";
    try {
      return window.localStorage.getItem(storageKey) === "list" ? "list" : "cards";
    } catch {
      return "cards";
    }
  }, [storageKey]);
  const [view, setView] = useState<ModuleView>(read);

  useEffect(() => setView(read()), [read]);

  const change = (next: ModuleView) => {
    setView(next);
    if (!storageKey) return;
    try {
      window.localStorage.setItem(storageKey, next);
    } catch {
      /* this session only */
    }
  };

  return [view, change] as const;
}

export interface ModuleSortOption {
  value: string;
  label: string;
}

export interface ModuleSortProps {
  value: string;
  options: ModuleSortOption[];
  onChange: (value: string) => void;
  label: string;
  className?: string;
}

/** Sort picker for a module list: the trigger names the current order, the panel lists every order. */
export function ModuleSort({ value, options, onChange, label, className }: ModuleSortProps) {
  return (
    <Select value={value} onValueChange={onChange}>
      <SelectTrigger
        aria-label={label}
        className={cn("h-[30px] w-auto min-w-[116px] max-w-[168px] gap-1.5 px-2 text-mini", className)}
      >
        <span className="inline-flex min-w-0 items-center gap-1.5">
          <ArrowUpDown className="ic h-3.5 w-3.5 flex-none text-ink-3" aria-hidden="true" />
          <SelectValue />
        </span>
      </SelectTrigger>
      <SelectContent>
        <SelectGroup>
          {options.map((option) => (
            <SelectItem key={option.value} value={option.value}>
              {option.label}
            </SelectItem>
          ))}
        </SelectGroup>
      </SelectContent>
    </Select>
  );
}

function ModuleViewToggle({ value, onChange }: { value: ModuleView; onChange: (value: ModuleView) => void }) {
  const { t } = useI18n();
  const cards = t("module.view.cards");
  const list = t("module.view.list");
  return (
    <Segmented<ModuleView>
      value={value}
      onValueChange={onChange}
      size="sm"
      label={t("module.view.label")}
      options={[
        {
          value: "cards",
          label: (
            <span className="inline-flex items-center" title={cards}>
              <LayoutGrid className="ic h-3.5 w-3.5" aria-hidden="true" />
              <span className="sr-only">{cards}</span>
            </span>
          ),
        },
        {
          value: "list",
          label: (
            <span className="inline-flex items-center" title={list}>
              <List className="ic h-3.5 w-3.5" aria-hidden="true" />
              <span className="sr-only">{list}</span>
            </span>
          ),
        },
      ]}
    />
  );
}

export interface ModuleEmptyProps {
  title: string;
  body?: string;
  prop?: GentProp | "";
  expression?: GentExpression;
  action?: ReactNode;
}

export interface ModulePageProps {
  search?: ModuleSearchProps;
  filters?: ReactNode;
  actions?: ReactNode;
  failure?: ApiFailure | null;
  onRetry?: () => void;
  /** Module-specific failure card; falls back to the generic notice. */
  failureView?: ReactNode;
  loading: boolean;
  /** Records in the workspace, before search and filters. */
  total: number;
  /** Records left after search and filters. */
  visible: number;
  empty: ModuleEmptyProps;
  noMatch?: { title: string; body?: string; action?: ReactNode };
  /** Dashed "new" cell rendered as the last card of the grid. */
  create?: ReactNode;
  /** Enables the card/list switch and remembers the choice under this key. */
  moduleKey?: string;
  /** Sort picker rendered after the module's filters. */
  sort?: ModuleSortProps;
  /** Scrolls the content back to the top when the view changes (tabs). */
  resetKey?: string;
  /** Follows the collection: paging sentinels or a quiet end-of-list indicator. */
  more?: ReactNode;
  children: ReactNode;
}

export interface ModuleStatesProps {
  failure?: ApiFailure | null;
  onRetry?: () => void;
  failureView?: ReactNode;
  loading: boolean;
  total: number;
  visible: number;
  empty: ModuleEmptyProps;
  noMatch?: { title: string; body?: string; action?: ReactNode };
}

/**
 * Loading, empty, no-match and error views of a module, with the same frame and illustrations
 * everywhere. Returns `null` when there is something to show, so a page can render its own layout.
 */
export function ModuleStates({ failure, onRetry, failureView, loading, total, visible, empty, noMatch }: ModuleStatesProps) {
  const { t } = useI18n();

  return (
    <>
      {failure ? (failureView ?? <ErrorNotice failure={failure} onRetry={onRetry} className="mb-4" />) : null}
      {loading && total === 0 ? (
        <LoadingPanel label={t("common.loading")} className="min-h-[360px]" />
      ) : total === 0 ? (
        // A failed read is not an empty workspace: the notice above already says what happened.
        failure ? null : (
          <Card>
            <StatePanel
              kind="empty"
              title={empty.title}
              body={empty.body}
              prop={empty.prop}
              expression={empty.expression}
              action={empty.action}
            />
          </Card>
        )
      ) : visible === 0 && noMatch ? (
        <Card>
          <StatePanel kind="empty" prop="magnifier" title={noMatch.title} body={noMatch.body} action={noMatch.action} />
        </Card>
      ) : null}
    </>
  );
}

/**
 * Module page skeleton shared by every collection: the same toolbar, state view, card grid and
 * closing "new" cell as the agent list. Modules only differ in their filters and cards.
 */
export function ModulePage({
  search,
  filters,
  actions,
  failure,
  onRetry,
  failureView,
  loading,
  total,
  visible,
  empty,
  noMatch,
  create,
  moduleKey,
  sort,
  resetKey,
  more,
  children,
}: ModulePageProps) {
  const [view, setView] = useStoredView(moduleKey);
  // Data on screen outlives a failed refresh: the notice sits above the cards instead of replacing them.
  const showGrid = total > 0 && !(visible === 0 && noMatch);
  const modes =
    moduleKey ? (
      <div className="flex flex-none items-center gap-2 desk:ml-auto">
        {sort ? <ModuleSort {...sort} /> : null}
        <ModuleViewToggle value={view} onChange={setView} />
      </div>
    ) : null;
  const toolbarFilters = modes || filters ? (
    <>
      {filters}
      {modes}
    </>
  ) : undefined;

  return (
    <ModuleViewContext.Provider value={moduleKey ? view : "cards"}>
      <PageScaffold
        wide
        resetKey={resetKey}
        header={
          <PageToolbar
            search={search ? <ModuleSearch {...search} /> : undefined}
            filters={toolbarFilters}
            actions={actions}
          />
        }
      >
        {showGrid ? (
          <div className="flex flex-col gap-4">
            {failure ? (failureView ?? <ErrorNotice failure={failure} onRetry={onRetry} />) : null}
            {view === "list" ? (
              <div
                key="list"
                className="module-list card-stagger overflow-hidden rounded-[20px]"
                data-module-list=""
              >
                {children}
                {create}
              </div>
            ) : (
              // The card hover lift and focus ring need room above the scroll edge, or the first row is clipped.
              <div
                key="cards"
                className="card-stagger grid gap-4 pt-2 desk:grid-cols-2 xl:grid-cols-3"
                data-module-grid=""
              >
                {children}
                {create}
              </div>
            )}
            {more}
          </div>
        ) : (
          <ModuleStates
            failure={failure}
            onRetry={onRetry}
            failureView={failureView}
            loading={loading}
            total={total}
            visible={visible}
            empty={empty}
            noMatch={noMatch}
          />
        )}
      </PageScaffold>
    </ModuleViewContext.Provider>
  );
}

export interface ModuleCardProps {
  href?: string;
  /** Accessible name for the link; visible text stays inside the card. */
  label?: string;
  /** The card opens as a whole but also holds its own links: the overlay link sits under them. */
  overlay?: boolean;
  /** Secondary controls in the card's top-right corner; the card link stays a sibling, not its parent. */
  actions?: ReactNode;
  /** Primary tactile controls in the card's bottom-right corner and trailing right in list mode. */
  footerActions?: ReactNode;
  /** Narrow variant for side rails (group list): smaller mark and tighter padding. */
  compact?: boolean;
  /** Render inside an existing Console WidgetShell without adding a duplicate outer card frame or switching to list mode. */
  embedded?: boolean;
  media: ReactNode;
  title: string;
  badges?: ReactNode;
  subtitle?: ReactNode;
  /** Facts row inside the inset tray: tool, machine, visibility — one line of chips. */
  meta?: ReactNode;
  children?: ReactNode;
  footer?: ReactNode;
  /** Optional class override for the middle console inset tray. */
  insetClassName?: string;
  className?: string;
}

/**
 * Record card shared by every module and the Console desktop widget card:
 * matte surface, identity header with floating top-right utility controls, an inset telemetry tray,
 * and a bottom tactile action bar with inline daily actions.
 */
export function ModuleCard({
  href,
  label,
  overlay,
  actions,
  footerActions,
  compact,
  embedded = false,
  media,
  title,
  badges,
  subtitle,
  meta,
  children,
  footer,
  insetClassName,
  className,
}: ModuleCardProps) {
  const view = useModuleViewMode();
  if (!embedded && view === "list") {
    return (
      <ModuleRow
        href={href}
        label={label}
        overlay={overlay}
        actions={actions}
        footerActions={footerActions}
        media={media}
        title={title}
        badges={badges}
        subtitle={subtitle}
        meta={meta}
        footer={footer}
        className={className}
      >
        {children}
      </ModuleRow>
    );
  }

  const hasInset = Boolean(meta || children);
  const hasBottom = footer !== undefined || Boolean(footerActions);
  // Any card that owns controls opens through a background anchor so the controls stay clickable.
  const anchored = Boolean(href) && (Boolean(overlay) || Boolean(actions) || Boolean(footerActions));

  const body = (
    <div className={cn("flex h-full min-h-0 min-w-0 flex-1 flex-col", compact ? "gap-2.5" : "gap-3", anchored && "module-card-overlay-body")}>
      <div className={cn("flex items-start", compact ? "gap-2.5" : "gap-3")}>
        <span className="flex-none transition-transform duration-200 ease-out group-hover/card:scale-[1.03]">{media}</span>
        <div className={cn("min-w-0 flex-1", (actions || embedded) && "pr-14")}>
          <div className="flex flex-wrap items-center gap-1.5">
            <h3 className={cn("m-0 min-w-0 truncate font-semibold tracking-[-0.01em] text-ink", compact ? "text-body" : "text-body-lg")}>
              {title}
            </h3>
            {badges}
          </div>
          {subtitle ? <p className="m-0 mt-0.5 min-w-0 truncate text-micro text-ink-3">{subtitle}</p> : null}
        </div>
      </div>

      {hasInset ? (
        <div
          className={cn(
            "console-inset-tile flex flex-1 flex-col justify-center gap-2 rounded-2xl p-2.5",
            insetClassName,
          )}
        >
          {meta ? <div className="flex flex-wrap items-center gap-x-2 gap-y-1.5 text-micro text-ink-2">{meta}</div> : null}
          {children}
        </div>
      ) : null}

      {hasBottom ? (
        <div className="mt-auto flex min-h-[28px] flex-wrap items-center justify-between gap-2 text-micro text-ink-3">
          <div className="flex min-w-0 flex-1 items-center gap-2">{footer}</div>
          {footerActions ? (
            <div className="pointer-events-auto relative z-30 ml-auto flex flex-none flex-wrap items-center gap-1.5">
              {footerActions}
            </div>
          ) : null}
        </div>
      ) : null}
    </div>
  );

  const classes = cn(
    embedded
      ? "group/card group relative flex h-full min-w-0 flex-col overflow-hidden rounded-[20px] p-3.5 text-left"
      : cn(
          "console-widget-card module-card group/card group relative flex h-full min-w-0 flex-col overflow-hidden text-left",
          compact ? "rounded-2xl px-3.5 py-3" : "rounded-[20px] p-4",
        ),
    "focus-visible:outline-none focus-visible:shadow-ring",
    className,
  );

  const topActionsClass = cn(
    "pointer-events-auto absolute top-3.5 z-30 flex items-center gap-1",
    embedded ? "right-3.5 transition-opacity duration-150 group-hover/widget:opacity-0" : "right-3.5",
  );

  if (!href) {
    return (
      <article className={classes} aria-label={label}>
        {actions ? <div className={topActionsClass}>{actions}</div> : null}
        {body}
      </article>
    );
  }
  if (anchored) {
    const Wrapper = embedded ? "div" : "article";
    return (
      <Wrapper className={classes}>
        <a
          href={href}
          aria-label={label}
          className="absolute inset-0 z-10 rounded-[20px] focus-visible:outline-none focus-visible:shadow-ring"
        />
        {actions ? <div className={topActionsClass}>{actions}</div> : null}
        {body}
      </Wrapper>
    );
  }
  return (
    <a href={href} aria-label={label} className={classes}>
      {body}
    </a>
  );
}

/**
 * One record in list mode: Console-styled row with identity on the left, inset telemetry pills
 * in the middle, and tactile quick actions anchored on the right.
 */
function ModuleRow({
  href,
  label,
  overlay,
  actions,
  footerActions,
  media,
  title,
  badges,
  subtitle,
  meta,
  children,
  footer,
  className,
}: Omit<ModuleCardProps, "compact" | "insetClassName" | "embedded">) {
  const hasControls = Boolean(actions || footerActions);

  const body = (
    <>
      <span className="module-row-media flex-none">{media}</span>
      <div className="min-w-0 flex-1">
        <div className="flex min-w-0 flex-wrap items-center gap-1.5">
          <h3 className="m-0 min-w-0 truncate text-body font-semibold text-ink">{title}</h3>
          {badges}
        </div>
        {subtitle ? <p className="m-0 mt-0.5 min-w-0 truncate text-micro text-ink-3">{subtitle}</p> : null}
      </div>
      {meta ? (
        <div className="console-inset-tile hidden min-w-0 max-w-[360px] flex-none items-center gap-x-2 gap-y-1 overflow-hidden whitespace-nowrap rounded-xl px-2.5 py-1.5 text-micro text-ink-2 desk:flex">
          {meta}
        </div>
      ) : null}
      {children ? (
        <div className="hidden min-w-0 max-w-[260px] flex-none items-center gap-1.5 overflow-hidden lg:flex">
          {children}
        </div>
      ) : null}
      {footer ? (
        <div className="module-row-footer hidden min-w-0 max-w-[240px] flex-none items-center justify-end gap-2 text-micro text-ink-3 desk:flex">
          {footer}
        </div>
      ) : null}
      {!hasControls && href ? (
        <ChevronRight className="ic h-3.5 w-3.5 flex-none text-ink-4 transition-transform duration-150 group-hover/row:translate-x-0.5" aria-hidden="true" />
      ) : null}
    </>
  );

  const classes = cn(
    "module-row group/row group relative flex min-w-0 items-center gap-3.5 px-4 py-3 text-left focus-visible:outline-none focus-visible:shadow-ring",
    className,
  );

  if (!href) {
    return (
      <div className={classes} data-module-row="" aria-label={label}>
        {body}
        {hasControls ? (
          <div className="pointer-events-auto relative z-30 ml-auto flex flex-none items-center gap-1.5 pl-2">
            {footerActions}
            {actions}
          </div>
        ) : null}
      </div>
    );
  }
  if (hasControls && !overlay) {
    return (
      <div className={cn("module-row group/row group relative flex min-w-0 items-center", className)} data-module-row="">
        <a
          href={href}
          aria-label={label}
          className="flex min-w-0 flex-1 items-center gap-3.5 px-4 py-3 text-left focus-visible:outline-none focus-visible:shadow-ring"
        >
          {body}
        </a>
        <div className="pointer-events-auto relative z-30 flex flex-none items-center gap-1.5 pr-4 pl-2">
          {footerActions}
          {actions}
        </div>
      </div>
    );
  }
  if (overlay) {
    return (
      <div className={classes} data-module-row="">
        <a
          href={href}
          aria-label={label}
          className="absolute inset-0 z-10 focus-visible:outline-none focus-visible:shadow-ring"
        />
        <div className="module-card-overlay-body flex min-w-0 flex-1 items-center gap-3.5">
          {body}
        </div>
        {hasControls ? (
          <div className="pointer-events-auto relative z-30 ml-auto flex flex-none items-center gap-1.5 pl-2">
            {footerActions}
            {actions}
          </div>
        ) : null}
      </div>
    );
  }
  return (
    <a href={href} aria-label={label} className={classes} data-module-row="">
      {body}
    </a>
  );
}

/**
 * Dashed cell that closes a module grid, shaped like the Console widget card:
 * floating ghost figure, one line of copy and a tactile action pill. List mode turns it into a closing row.
 */
export function ModuleCreateCard({
  title,
  body,
  action,
  onClick,
}: {
  title: string;
  body?: string;
  action: string;
  onClick: () => void;
}) {
  const view = useModuleViewMode();
  if (view === "list") {
    return (
      <button
        type="button"
        onClick={onClick}
        className="group flex w-full min-w-0 items-center gap-3.5 px-4 py-3 text-left transition-colors duration-150 hover:bg-surface-2 focus-visible:outline-none focus-visible:shadow-ring active:bg-surface-3"
        data-module-create=""
      >
        <span className="grid size-10 flex-none place-items-center rounded-xl border border-dashed border-line-2 bg-surface-2 text-ink-3 transition-all duration-200 group-hover:scale-105 group-hover:border-sage-300 group-hover:text-ink-2">
          <Plus className="ic h-4 w-4" aria-hidden="true" />
        </span>
        <span className="min-w-0 flex-1">
          <b className="block truncate text-body font-semibold text-ink">{title}</b>
          {body ? <span className="block truncate text-micro text-ink-3">{body}</span> : null}
        </span>
        <span className="console-action-pill inline-flex h-7 flex-none items-center gap-1 rounded-pill px-2.5 text-micro font-medium">
          <Plus className="h-3.5 w-3.5" aria-hidden="true" />
          {action}
        </span>
      </button>
    );
  }
  return (
    <button
      type="button"
      onClick={onClick}
      className="module-create group flex min-h-[210px] flex-col items-center justify-center gap-2 rounded-[20px] border-[1.5px] border-dashed border-line-2 bg-surface-2/70 p-4 text-center text-ink-3 focus-visible:outline-none focus-visible:shadow-ring"
    >
      <span className="transition-transform duration-300 ease-out group-hover:-translate-y-1 group-hover:scale-[1.04]">
        <GentFigure who="ghost" expression="happy" pose="wave" width={80} />
      </span>
      <b className="text-body-lg font-semibold text-ink">{title}</b>
      {body ? <span className="max-w-[240px] text-micro text-ink-3">{body}</span> : null}
      <span className="console-action-pill mt-1 inline-flex h-7 items-center gap-1 rounded-pill px-3 text-micro font-medium">
        <Plus className="h-3.5 w-3.5" aria-hidden="true" />
        {action}
      </span>
    </button>
  );
}

/** Back link above a detail header, so every detail page starts the same way. */
export function BackLink({ label, onClick }: { label: string; onClick: () => void }) {
  return (
    <button
      type="button"
      onClick={onClick}
      className="inline-flex items-center gap-1.5 rounded-xs text-small text-ink-3 transition-colors duration-150 hover:text-ink focus-visible:outline-none focus-visible:shadow-ring"
    >
      <ArrowLeft className="ic h-3.5 w-3.5" aria-hidden="true" />
      {label}
    </button>
  );
}

export interface DetailHeaderProps {
  media: ReactNode;
  title: string;
  badges?: ReactNode;
  subtitle?: ReactNode;
  meta?: ReactNode;
  actions?: ReactNode;
  /** Strip under the identity row: live facts, environment rail or notes. */
  footer?: ReactNode;
  /** Tab strip, kept on its own row so the identity row never wraps into it. */
  tabs?: ReactNode;
  /** Soft sage wash behind the identity row, used where the subject is the focus of the page. */
  wash?: boolean;
}

/**
 * Detail header shared by agent, project, app and group pages.
 *
 * The identity row keeps the same size, spacing and action placement on every module; a footer
 * strip carries whatever the module needs next (tabs, environments, vitals) without a second card.
 */
export function DetailHeader({ media, title, badges, subtitle, meta, actions, footer, tabs, wash }: DetailHeaderProps) {
  return (
    <section className="relative overflow-hidden rounded-xl border border-line bg-surface">
      {wash ? <div className="hero-wash pointer-events-none absolute inset-0" aria-hidden="true" /> : null}
      <div className="relative flex flex-wrap items-center gap-3.5 p-4 desk:gap-4 desk:p-5">
        <div className="flex flex-none items-center gap-3.5 desk:gap-4">{media}</div>
        <div className="min-w-0 flex-1">
          <div className="flex flex-wrap items-center gap-x-2.5 gap-y-2">
            <h1 className="m-0 max-w-full break-words text-heading-sm font-bold tracking-[-0.01em] text-ink desk:truncate desk:text-heading">{title}</h1>
            {badges}
          </div>
          {subtitle ? <div className="mt-1 line-clamp-2 max-w-[720px] text-body text-ink-2">{subtitle}</div> : null}
          {meta ? <div className="mt-2 flex flex-wrap items-center gap-x-3 gap-y-1.5 text-mini text-ink-3">{meta}</div> : null}
        </div>
        {actions ? (
          <div className="flex w-full flex-none flex-wrap items-center justify-end gap-1.5 gap-y-1.5 self-start desk:w-auto desk:self-center">
            {actions}
          </div>
        ) : null}
      </div>
      {footer ? (
        <div className="relative flex flex-wrap items-center gap-x-4 gap-y-2 border-t border-line-soft px-4 py-2.5 desk:px-5">{footer}</div>
      ) : null}
      {tabs ? <div className="relative border-t border-line-soft px-3 py-1.5">{tabs}</div> : null}
    </section>
  );
}

export interface SectionCardProps extends Omit<ComponentPropsWithoutRef<"div">, "title"> {
  title: string;
  /** Record count next to the title; omitted when the number adds nothing. */
  count?: number;
  action?: ReactNode;
  /** Header icon, kept small and tinted. */
  icon?: ReactNode;
  children: ReactNode;
  bodyClassName?: string;
  /** Keeps the card at its grid row height and scrolls the body inside it. */
  scroll?: boolean;
}

export interface DetailSplitProps {
  /** Primary content: the list or flow the page is about. */
  main: ReactNode;
  /** Side rail: facts and short lists next to the main column. */
  rail: ReactNode;
  /** Desktop grid template for the two columns. */
  columns?: string;
  mainClassName?: string;
  railClassName?: string;
}

/**
 * Detail body that fills the height below the header: each column scrolls on its own, so a long
 * list never stretches the page and the rail never ends halfway down it.
 */
export function DetailSplit({
  main,
  rail,
  columns = "desk:grid-cols-[minmax(0,1fr)_320px]",
  mainClassName,
  railClassName,
}: DetailSplitProps) {
  return (
    <div className={cn("mt-4 flex min-w-0 flex-col gap-4 desk:mt-0 desk:grid desk:min-h-0 desk:flex-1", columns)}>
      <div
        data-detail-column="main"
        className={cn(
          "flex min-w-0 flex-col gap-4 desk:min-h-0 desk:overflow-y-auto desk:overscroll-contain desk:pr-1 desk:[&>*]:shrink-0",
          mainClassName,
        )}
      >
        {main}
      </div>
      <div
        data-detail-column="rail"
        className={cn(
          "flex min-w-0 flex-col gap-4 desk:min-h-0 desk:overflow-y-auto desk:overscroll-contain desk:pr-1 desk:[&>*]:shrink-0",
          railClassName,
        )}
      >
        {rail}
      </div>
    </div>
  );
}

/** Section card of a detail page: one header row with title, count and the section's own action. */
export function SectionCard({
  title,
  count,
  action,
  icon,
  children,
  className,
  bodyClassName,
  scroll = false,
  ...rest
}: SectionCardProps) {
  return (
    <Card className={cn("flex min-w-0 flex-col overflow-hidden rounded-xl", className)} {...rest}>
      <div className="flex flex-none flex-wrap items-center gap-x-2 gap-y-2 border-b border-line-soft px-4 py-3 desk:px-[18px]">
        {icon}
        <h2 className="m-0 min-w-0 truncate text-base-lg font-semibold text-ink">{title}</h2>
        {typeof count === "number" ? <span className="text-mini tabular-nums text-ink-4">{count}</span> : null}
        {action ? <div className="ml-auto flex max-w-full flex-wrap items-center gap-1.5">{action}</div> : null}
      </div>
      <div
        data-section-body=""
        className={cn("min-w-0 flex-1", scroll && "min-h-0 overflow-y-auto overscroll-contain", bodyClassName)}
      >
        {children}
      </div>
    </Card>
  );
}
