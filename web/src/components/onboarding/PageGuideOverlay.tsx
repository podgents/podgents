import { useEffect, useId, useLayoutEffect, useRef, useState } from "react";
import { createPortal } from "react-dom";
import { ArrowLeft, ArrowRight, Check, X } from "lucide-react";

import { Gent } from "@/components/gent/Gent";
import { AGENT_TINT, type GentWho } from "@/components/gent/geometry";
import { Button } from "@/components/ui/button";
import { cn } from "@/lib/cn";
import { useI18n } from "@/lib/i18n";
import type { GuidePlacement } from "@/lib/onboarding";
import { findVisibleGuideTarget, useOptionalOnboarding } from "@/providers/onboarding";
import { useReducedMotion } from "@/providers/preferences";

interface SpotlightRect {
  top: number;
  left: number;
  width: number;
  height: number;
}

const SPOTLIGHT_PAD = 6;
const CARD_GAP = 14;
const VIEWPORT_MARGIN = 12;

/** Returns true when the target covers most of the viewport, so a centered overview card reads better than a tight cutout. */
function isFullAreaRect(rect: SpotlightRect, vw: number, vh: number): boolean {
  if (vw <= 0 || vh <= 0) return false;
  return (rect.width * rect.height) / (vw * vh) > 0.55;
}

function clamp(value: number, min: number, max: number): number {
  return Math.max(min, Math.min(max, value));
}

function computeCardPosition(
  rect: SpotlightRect | null,
  cardWidth: number,
  cardHeight: number,
  vw: number,
  vh: number,
  preferred: GuidePlacement = "auto",
): { top: number; left: number; centered: boolean } {
  if (!rect || isFullAreaRect(rect, vw, vh)) {
    return {
      top: clamp(Math.round((vh - cardHeight) / 2), VIEWPORT_MARGIN, Math.max(VIEWPORT_MARGIN, vh - cardHeight - VIEWPORT_MARGIN)),
      left: clamp(Math.round((vw - cardWidth) / 2), VIEWPORT_MARGIN, Math.max(VIEWPORT_MARGIN, vw - cardWidth - VIEWPORT_MARGIN)),
      centered: true,
    };
  }

  const padded = {
    top: rect.top - SPOTLIGHT_PAD,
    left: rect.left - SPOTLIGHT_PAD,
    right: rect.left + rect.width + SPOTLIGHT_PAD,
    bottom: rect.top + rect.height + SPOTLIGHT_PAD,
    centerX: rect.left + rect.width / 2,
    centerY: rect.top + rect.height / 2,
  };

  const space = {
    bottom: vh - padded.bottom - VIEWPORT_MARGIN,
    top: padded.top - VIEWPORT_MARGIN,
    right: vw - padded.right - VIEWPORT_MARGIN,
    left: padded.left - VIEWPORT_MARGIN,
  };

  const order: Exclude<GuidePlacement, "auto">[] =
    preferred === "auto"
      ? ["bottom", "top", "right", "left"]
      : [preferred, ...(["bottom", "top", "right", "left"] as const).filter((side) => side !== preferred)];

  const fits = (side: Exclude<GuidePlacement, "auto">): boolean => {
    if (side === "bottom") return space.bottom >= cardHeight + CARD_GAP;
    if (side === "top") return space.top >= cardHeight + CARD_GAP;
    if (side === "right") return space.right >= cardWidth + CARD_GAP;
    return space.left >= cardWidth + CARD_GAP;
  };

  const fallback: Exclude<GuidePlacement, "auto"> = order[0] ?? "bottom";
  const chosen = order.find(fits) ?? order.reduce((best, side) => (space[side] > space[best] ? side : best), fallback);

  let top = 0;
  let left = 0;
  if (chosen === "bottom") {
    top = padded.bottom + CARD_GAP;
    left = padded.centerX - cardWidth / 2;
  } else if (chosen === "top") {
    top = padded.top - cardHeight - CARD_GAP;
    left = padded.centerX - cardWidth / 2;
  } else if (chosen === "right") {
    top = padded.centerY - cardHeight / 2;
    left = padded.right + CARD_GAP;
  } else {
    top = padded.centerY - cardHeight / 2;
    left = padded.left - cardWidth - CARD_GAP;
  }

  const minLeft = vw >= 761 && rect.left >= 68 ? 76 : VIEWPORT_MARGIN;
  return {
    top: clamp(Math.round(top), VIEWPORT_MARGIN, Math.max(VIEWPORT_MARGIN, vh - cardHeight - VIEWPORT_MARGIN)),
    left: clamp(Math.round(left), minLeft, Math.max(minLeft, vw - cardWidth - VIEWPORT_MARGIN)),
    centered: false,
  };
}

/**
 * Interactive spotlight walkthrough overlay for the active page guide.
 * Highlights the target DOM element with a rounded cutout mask and positions a concise coachmark card beside it.
 */
export function PageGuideOverlay() {
  const onboarding = useOptionalOnboarding();
  const { t } = useI18n();
  const reducedMotion = useReducedMotion();
  const maskId = useId().replace(/:/g, "");
  const titleId = useId();
  const cardRef = useRef<HTMLDivElement | null>(null);

  const active = onboarding?.activeGuide ?? null;
  const step = active ? active.steps[active.stepIndex] ?? null : null;

  const [targetRect, setTargetRect] = useState<SpotlightRect | null>(null);
  const [viewport, setViewport] = useState(() => ({
    width: typeof window === "undefined" ? 1280 : window.innerWidth,
    height: typeof window === "undefined" ? 800 : window.innerHeight,
  }));
  const [cardSize, setCardSize] = useState({ width: 340, height: 180 });

  // Track the target element geometry across resize, scroll, and DOM mutations.
  useEffect(() => {
    if (!step) {
      setTargetRect(null);
      return;
    }

    const measure = () => {
      setViewport({ width: window.innerWidth, height: window.innerHeight });
      const el = findVisibleGuideTarget(step.target);
      if (!el) {
        setTargetRect(null);
        return;
      }
      const rect = el.getBoundingClientRect();
      setTargetRect({ top: rect.top, left: rect.left, width: rect.width, height: rect.height });
    };

    const initialEl = findVisibleGuideTarget(step.target);
    if (initialEl && typeof initialEl.scrollIntoView === "function") {
      const rect = initialEl.getBoundingClientRect();
      const outOfView = rect.top < 0 || rect.bottom > window.innerHeight || rect.left < 0 || rect.right > window.innerWidth;
      if (outOfView) {
        initialEl.scrollIntoView({
          block: "nearest",
          inline: "nearest",
          behavior: reducedMotion ? "auto" : "smooth",
        });
      }
    }

    measure();
    const raf = window.requestAnimationFrame(measure);
    window.addEventListener("resize", measure);
    window.addEventListener("scroll", measure, true);

    let observer: ResizeObserver | null = null;
    if (initialEl && typeof ResizeObserver !== "undefined") {
      observer = new ResizeObserver(measure);
      observer.observe(initialEl);
    }

    return () => {
      window.cancelAnimationFrame(raf);
      window.removeEventListener("resize", measure);
      window.removeEventListener("scroll", measure, true);
      observer?.disconnect();
    };
  }, [step, reducedMotion]);

  useLayoutEffect(() => {
    const node = cardRef.current;
    if (!node) return;
    const rect = node.getBoundingClientRect();
    if (rect.width > 0 && rect.height > 0) {
      setCardSize((current) =>
        Math.abs(current.width - rect.width) < 1 && Math.abs(current.height - rect.height) < 1
          ? current
          : { width: rect.width, height: rect.height },
      );
    }
  }, [step, active?.stepIndex, viewport.width]);

  // Focus the coachmark card when opening or changing steps unless another dialog is active.
  useEffect(() => {
    if (!active) return;
    if (document.querySelector('[role="dialog"]:not([data-guide-overlay="true"])')) return;
    cardRef.current?.focus({ preventScroll: true });
  }, [active?.pageId, active?.stepIndex]);

  // Keyboard navigation while a guide is active, yielding to text inputs and other dialogs.
  useEffect(() => {
    if (!active || !onboarding) return;
    const isEditable = (node: EventTarget | null): boolean => {
      if (!(node instanceof HTMLElement)) return false;
      if (node.isContentEditable) return true;
      const tag = node.tagName;
      if (tag === "INPUT" || tag === "TEXTAREA" || tag === "SELECT") return true;
      return Boolean(node.closest('[contenteditable="true"], .cm-editor'));
    };
    const onKeyDown = (event: KeyboardEvent) => {
      if (event.defaultPrevented || event.metaKey || event.ctrlKey || event.altKey) return;
      if (isEditable(event.target) || isEditable(document.activeElement)) return;
      if (document.querySelector('[role="dialog"]:not([data-guide-overlay="true"])')) return;
      if (event.key === "Escape") {
        event.preventDefault();
        onboarding.dismissGuide();
      } else if (event.key === "ArrowRight") {
        event.preventDefault();
        onboarding.nextStep();
      } else if (event.key === "ArrowLeft") {
        event.preventDefault();
        onboarding.prevStep();
      }
    };
    window.addEventListener("keydown", onKeyDown);
    return () => window.removeEventListener("keydown", onKeyDown);
  }, [active, onboarding]);

  if (!active || !step || !onboarding || typeof document === "undefined") return null;

  const isFirst = active.stepIndex === 0;
  const isLast = active.stepIndex === active.steps.length - 1;
  const who: GentWho = step.who ?? "gent";
  const showCutout = Boolean(targetRect && !isFullAreaRect(targetRect, viewport.width, viewport.height));

  const cardWidth = Math.min(344, Math.max(260, viewport.width - VIEWPORT_MARGIN * 2));
  const pos = computeCardPosition(targetRect, cardWidth, cardSize.height, viewport.width, viewport.height, step.placement);

  const cutout = showCutout && targetRect
    ? {
        x: Math.max(4, targetRect.left - SPOTLIGHT_PAD),
        y: Math.max(4, targetRect.top - SPOTLIGHT_PAD),
        width: Math.min(viewport.width - 8, targetRect.width + SPOTLIGHT_PAD * 2),
        height: Math.min(viewport.height - 8, targetRect.height + SPOTLIGHT_PAD * 2),
      }
    : null;

  return createPortal(
    <div
      className="fixed inset-0 z-[80]"
      data-guide-overlay="true"
      data-guide-page={active.pageId}
      data-guide-step={step.id}
    >
      {/* Dimmed backdrop with a rounded spotlight cutout around the active target */}
      {cutout ? (
        <svg
          aria-hidden="true"
          className="pointer-events-auto fixed inset-0 h-full w-full touch-none"
          width={viewport.width}
          height={viewport.height}
        >
          <defs>
            <mask id={`guide-mask-${maskId}`}>
              <rect x="0" y="0" width={viewport.width} height={viewport.height} fill="white" />
              <rect
                x={cutout.x}
                y={cutout.y}
                width={cutout.width}
                height={cutout.height}
                rx={12}
                ry={12}
                fill="black"
              />
            </mask>
          </defs>
          <rect
            x="0"
            y="0"
            width={viewport.width}
            height={viewport.height}
            fill="rgba(11, 32, 27, 0.42)"
            mask={`url(#guide-mask-${maskId})`}
          />
        </svg>
      ) : (
        <div
          aria-hidden="true"
          className="pointer-events-auto fixed inset-0 touch-none bg-[#0b201b]/35 backdrop-blur-[1.5px] transition-opacity duration-200"
        />
      )}

      {/* Animated highlight ring around the spotlighted element */}
      {cutout ? (
        <div
          aria-hidden="true"
          className="pointer-events-none fixed rounded-[12px] border-2 border-brand-500/85 shadow-[0_0_0_4px_rgba(43,106,87,0.2)] transition-all duration-200 ease-ease motion-reduce:transition-none"
          style={{
            top: cutout.y,
            left: cutout.x,
            width: cutout.width,
            height: cutout.height,
          }}
        />
      ) : null}

      {/* Floating coachmark card */}
      <div
        ref={cardRef}
        role="dialog"
        data-guide-overlay="true"
        tabIndex={-1}
        aria-modal="false"
        aria-labelledby={titleId}
        style={{
          top: pos.top,
          left: pos.left,
          width: cardWidth,
        }}
        className={cn(
          "pointer-events-auto fixed max-h-[calc(100dvh-24px-var(--safe-top)-var(--safe-bottom))] overflow-y-auto rounded-[16px] border border-line bg-surface p-4 shadow-lg focus:outline-none",
          "transition-[top,left] duration-200 ease-ease motion-reduce:transition-none",
          "animate-rise",
        )}
      >
        <div className="flex items-start gap-2.5">
          <span
            className="grid size-8 flex-none place-items-center rounded-[10px] border border-line-soft"
            style={{ background: AGENT_TINT[who] }}
          >
            <Gent who={who} expression={isLast ? "happy" : "wink"} className="h-6 w-6" />
          </span>
          <div className="min-w-0 flex-1 pt-0.5">
            <h2 id={titleId} className="m-0 text-body-lg font-semibold leading-snug text-ink">
              {t(step.titleKey)}
            </h2>
          </div>
          <Button
            type="button"
            size="icon-sm"
            variant="ghost"
            aria-label={t("guide.action.close")}
            onClick={onboarding.dismissGuide}
            className="-mr-1 -mt-1 flex-none text-ink-4 hover:text-ink"
          >
            <X className="h-3.5 w-3.5" aria-hidden="true" />
          </Button>
        </div>

        <p className="m-0 mt-2.5 pl-0 text-small leading-[1.6] text-ink-2 sm:pl-[42px]">
          {t(step.bodyKey)}
        </p>

        <div className="mt-4 flex flex-wrap items-center justify-between gap-2 pl-0 sm:pl-[42px]">
          <div
            role="img"
            className="flex items-center gap-1.5"
            aria-label={t("guide.progress", { current: active.stepIndex + 1, total: active.steps.length })}
          >
            {active.steps.map((item, idx) => (
              <span
                key={item.id}
                aria-hidden="true"
                className={cn(
                  "h-1.5 rounded-full transition-all duration-200",
                  idx === active.stepIndex ? "w-4 bg-brand-500" : idx < active.stepIndex ? "w-1.5 bg-sage-300" : "w-1.5 bg-line-2",
                )}
              />
            ))}
          </div>

          <div className="flex items-center gap-1.5">
            {isFirst ? (
              !isLast ? (
                <Button type="button" size="sm" variant="ghost" onClick={onboarding.dismissGuide}>
                  {t("guide.action.skip")}
                </Button>
              ) : null
            ) : (
              <Button type="button" size="sm" variant="ghost" onClick={onboarding.prevStep}>
                <ArrowLeft className="h-3.5 w-3.5" aria-hidden="true" />
                {t("guide.action.prev")}
              </Button>
            )}

            <Button
              type="button"
              size="sm"
              variant="primary"
              onClick={isLast ? onboarding.completeGuide : onboarding.nextStep}
            >
              {isLast ? (
                <>
                  <Check className="h-3.5 w-3.5" aria-hidden="true" />
                  {t("guide.action.done")}
                </>
              ) : (
                <>
                  {t("guide.action.next")}
                  <ArrowRight className="h-3.5 w-3.5" aria-hidden="true" />
                </>
              )}
            </Button>
          </div>
        </div>
      </div>
    </div>,
    document.body,
  );
}
