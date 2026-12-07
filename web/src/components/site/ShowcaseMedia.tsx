import { useEffect, useRef } from "react";
import { ExternalLink, Maximize2, X } from "lucide-react";

import { cn } from "@/lib/cn";
import { useI18n } from "@/lib/i18n";
import { usePreferences } from "@/providers/preferences";

export type ShowcaseViewId =
  | "console"
  | "topics-cards"
  | "topics-split"
  | "delivery"
  | "autoops"
  | "workgroup"
  | "agents";

/** Builds the locale- and theme-matched path for a real PodGents product capture. */
export function useShowcaseSrc(view: ShowcaseViewId): string {
  const { locale } = useI18n();
  const { resolvedTheme } = usePreferences();
  const lang = locale === "zh-CN" ? "zh" : "en";
  const theme = resolvedTheme === "dark" ? "dark" : "light";
  return `/showcase/${view}-${lang}-${theme}.webp`;
}

/** Framed 16:10 real product screenshot with desktop hover and touch-visible full-size inspect control. */
export function ShowcaseFrame({
  view,
  alt,
  priority = false,
  onInspect,
  panelId,
  className,
}: {
  view: ShowcaseViewId;
  alt: string;
  priority?: boolean;
  onInspect?: (view: ShowcaseViewId, alt: string) => void;
  panelId?: string;
  className?: string;
}) {
  const src = useShowcaseSrc(view);
  const { locale } = useI18n();
  const zh = locale === "zh-CN";

  return (
    <div
      id={panelId}
      role={panelId ? "tabpanel" : undefined}
      className={cn(
        "group relative overflow-hidden rounded-2xl border border-line bg-surface shadow-lg",
        className,
      )}
    >
      <div className="relative aspect-[16/10] w-full overflow-hidden bg-surface-2">
        <img
          src={src}
          alt={alt}
          width={1440}
          height={900}
          loading={priority ? "eager" : "lazy"}
          decoding={priority ? "sync" : "async"}
          onClick={onInspect ? () => onInspect(view, alt) : undefined}
          className={cn(
            "block h-full w-full object-cover object-top transition-transform duration-500 ease-ease",
            onInspect && "cursor-zoom-in",
          )}
        />
        {onInspect ? (
          <button
            type="button"
            onClick={() => onInspect(view, alt)}
            aria-label={zh ? `放大查看：${alt}` : `Inspect full size: ${alt}`}
            className="absolute bottom-3 right-3 inline-flex items-center gap-1.5 rounded-pill border border-line bg-surface px-3 py-1.5 text-micro font-medium text-ink shadow-md opacity-0 transition-opacity duration-200 hover:border-brand-400 focus-visible:opacity-100 focus-visible:outline-none focus-visible:shadow-ring group-hover:opacity-100 [@media(hover:none)]:opacity-100"
          >
            <Maximize2 className="size-3.5 text-ink-2" aria-hidden="true" />
            <span>{zh ? "查看大图" : "Inspect"}</span>
          </button>
        ) : null}
      </div>
    </div>
  );
}

/** Accessible full-viewport lightbox with focus trap, scroll lock, and mobile pan-to-read support. */
export function ShowcaseLightbox({
  item,
  onClose,
}: {
  item: { view: ShowcaseViewId; alt: string } | null;
  onClose: () => void;
}) {
  const { locale } = useI18n();
  const { resolvedTheme } = usePreferences();
  const zh = locale === "zh-CN";
  const closeRef = useRef<HTMLButtonElement | null>(null);
  const openOrigRef = useRef<HTMLAnchorElement | null>(null);

  useEffect(() => {
    if (!item) return;
    const previousFocus = document.activeElement instanceof HTMLElement ? document.activeElement : null;
    const scroller = document.querySelector<HTMLElement>("[data-site-scroller]");
    const prevBodyOverflow = document.body.style.overflow;
    const prevScrollerOverflow = scroller?.style.overflow ?? "";
    document.body.style.overflow = "hidden";
    if (scroller) scroller.style.overflow = "hidden";
    closeRef.current?.focus();

    const onKeyDown = (event: KeyboardEvent) => {
      if (event.key === "Escape") {
        event.preventDefault();
        onClose();
        return;
      }
      if (event.key === "Tab") {
        const focusables = [openOrigRef.current, closeRef.current].filter(
          (el): el is HTMLAnchorElement | HTMLButtonElement => Boolean(el),
        );
        if (focusables.length === 0) return;
        const first = focusables[0];
        const last = focusables[focusables.length - 1];
        if (!first || !last) return;
        if (event.shiftKey && document.activeElement === first) {
          event.preventDefault();
          last.focus();
        } else if (!event.shiftKey && document.activeElement === last) {
          event.preventDefault();
          first.focus();
        }
      }
    };

    window.addEventListener("keydown", onKeyDown);
    return () => {
      window.removeEventListener("keydown", onKeyDown);
      document.body.style.overflow = prevBodyOverflow;
      if (scroller) scroller.style.overflow = prevScrollerOverflow;
      previousFocus?.focus();
    };
  }, [item, onClose]);

  if (!item) return null;

  const lang = locale === "zh-CN" ? "zh" : "en";
  const theme = resolvedTheme === "dark" ? "dark" : "light";
  const src = `/showcase/${item.view}-${lang}-${theme}.webp`;

  return (
    <div
      role="dialog"
      aria-modal="true"
      aria-label={item.alt}
      onClick={onClose}
      className="fixed inset-0 z-50 flex touch-none overscroll-contain items-center justify-center p-3 backdrop-blur-sm desk:p-10"
      style={{ backgroundColor: "rgba(9, 17, 14, 0.88)" }}
    >
      <div
        onClick={(event) => event.stopPropagation()}
        className="relative flex max-h-[92vh] w-full max-w-[1440px] flex-col gap-3"
      >
        <div className="flex items-center justify-between gap-3 text-on-brand">
          <span className="truncate text-small font-medium text-code-fg">{item.alt}</span>
          <div className="flex shrink-0 items-center gap-2">
            <a
              ref={openOrigRef}
              href={src}
              target="_blank"
              rel="noopener noreferrer"
              className="inline-flex h-8 items-center gap-1.5 rounded-pill border border-code-line bg-code-head px-3 text-micro font-medium text-code-fg transition-colors hover:border-jade hover:text-on-brand focus-visible:outline-none focus-visible:shadow-ring"
            >
              <ExternalLink className="size-3.5" aria-hidden="true" />
              <span>{zh ? "原图" : "Original"}</span>
            </a>
            <button
              ref={closeRef}
              type="button"
              onClick={onClose}
              aria-label={zh ? "关闭预览" : "Close preview"}
              className="inline-flex size-8 shrink-0 items-center justify-center rounded-pill border border-code-line bg-code-head text-code-fg transition-colors hover:border-jade hover:text-on-brand focus-visible:outline-none focus-visible:shadow-ring"
            >
              <X className="size-4" aria-hidden="true" />
            </button>
          </div>
        </div>
        <div className="overflow-auto rounded-2xl border border-code-line bg-code-bg shadow-2xl">
          <img
            src={src}
            alt={item.alt}
            width={1440}
            height={900}
            className="block h-auto min-w-[960px] desk:max-h-[82vh] desk:min-w-0 desk:w-full desk:object-contain"
          />
        </div>
      </div>
    </div>
  );
}
