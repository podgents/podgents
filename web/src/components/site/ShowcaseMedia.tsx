import { useEffect } from "react";
import { Maximize2, X } from "lucide-react";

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

/** Framed 16:10 real product screenshot with subtle click-to-inspect zoom. */
export function ShowcaseFrame({
  view,
  alt,
  priority = false,
  onInspect,
  className,
}: {
  view: ShowcaseViewId;
  alt: string;
  priority?: boolean;
  onInspect?: (view: ShowcaseViewId, alt: string) => void;
  className?: string;
}) {
  const src = useShowcaseSrc(view);
  const { locale } = useI18n();
  const zh = locale === "zh-CN";

  return (
    <div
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
          className="block h-full w-full object-cover object-top transition-transform duration-500 ease-ease"
        />
        {onInspect ? (
          <button
            type="button"
            onClick={() => onInspect(view, alt)}
            aria-label={zh ? `放大查看：${alt}` : `Inspect full size: ${alt}`}
            className="absolute bottom-3 right-3 inline-flex items-center gap-1.5 rounded-pill border border-line bg-surface px-3 py-1.5 text-micro font-medium text-ink shadow-md opacity-0 transition-opacity duration-200 hover:border-brand-400 focus-visible:opacity-100 focus-visible:outline-none focus-visible:shadow-ring group-hover:opacity-100"
          >
            <Maximize2 className="size-3.5 text-ink-2" aria-hidden="true" />
            <span>{zh ? "查看大图" : "Inspect"}</span>
          </button>
        ) : null}
      </div>
    </div>
  );
}

/** Lightweight full-viewport lightbox for inspecting real PodGents captures at full resolution. */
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

  useEffect(() => {
    if (!item) return;
    const onKeyDown = (event: KeyboardEvent) => {
      if (event.key === "Escape") onClose();
    };
    window.addEventListener("keydown", onKeyDown);
    return () => window.removeEventListener("keydown", onKeyDown);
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
      className="fixed inset-0 z-50 flex items-center justify-center bg-brand-950 p-4 backdrop-blur-sm desk:p-10"
      style={{ backgroundColor: "rgba(9, 17, 14, 0.86)" }}
    >
      <div
        onClick={(event) => event.stopPropagation()}
        className="relative flex max-h-[92vh] w-full max-w-[1440px] flex-col gap-3"
      >
        <div className="flex items-center justify-between gap-4 text-on-brand">
          <span className="truncate text-small font-medium text-code-fg">{item.alt}</span>
          <button
            type="button"
            onClick={onClose}
            aria-label={zh ? "关闭预览" : "Close preview"}
            className="inline-flex size-8 shrink-0 items-center justify-center rounded-pill border border-code-line bg-code-head text-code-fg transition-colors hover:border-jade hover:text-on-brand focus-visible:outline-none focus-visible:shadow-ring"
          >
            <X className="size-4" aria-hidden="true" />
          </button>
        </div>
        <div className="overflow-hidden rounded-2xl border border-code-line bg-code-bg shadow-2xl">
          <img
            src={src}
            alt={item.alt}
            width={1440}
            height={900}
            className="block max-h-[82vh] w-full object-contain"
          />
        </div>
      </div>
    </div>
  );
}
