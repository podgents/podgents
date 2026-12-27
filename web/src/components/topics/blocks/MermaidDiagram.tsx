import { useEffect, useId, useRef, useState } from "react";
import * as DialogPrimitive from "@radix-ui/react-dialog";
import { Check, Code2, Copy, Maximize2, Workflow, X } from "lucide-react";

import { useOptionalToast } from "@/components/ui/toast";
import { copyTextToClipboard } from "@/lib/clipboard";
import { cn } from "@/lib/cn";
import { useI18nOptional } from "@/lib/i18n";
import { CodeBlock } from "../CodeBlock";
import type { MermaidTheme, RenderMermaidOptions } from "./mermaid";

type RenderFn = (source: string, options: RenderMermaidOptions) => string | null;

let cachedRenderer: RenderFn | null = null;
let rendererPromise: Promise<RenderFn> | undefined;

function loadRenderer(): Promise<RenderFn> {
  if (cachedRenderer) return Promise.resolve(cachedRenderer);
  rendererPromise ??= import("./mermaid")
    .then((mod) => {
      cachedRenderer = mod.renderMermaidSvg;
      return mod.renderMermaidSvg;
    })
    .catch((err) => {
      rendererPromise = undefined;
      throw err;
    });
  return rendererPromise;
}

/**
 * Native SVG Mermaid diagram renderer for ```mermaid fenced blocks.
 * Lazy-loads the lightweight renderer chunk on first diagram, syncs theme live,
 * and falls back cleanly to a source CodeBlock if the syntax cannot be parsed.
 */
export function MermaidDiagram({ source }: { source: string }) {
  const i18n = useI18nOptional();
  const t = (key: Parameters<NonNullable<typeof i18n>["t"]>[0], fallback: string) => (i18n ? i18n.t(key) : fallback);
  const rawId = useId();
  const renderId = `mmd_${rawId.replace(/[^a-zA-Z0-9_-]/g, "")}`;
  const [theme, setTheme] = useState<MermaidTheme>(() =>
    typeof document !== "undefined" && document.documentElement.getAttribute("data-theme") === "dark" ? "dark" : "light",
  );
  const [renderer, setRenderer] = useState<RenderFn | null>(() => cachedRenderer);
  const [loadFailed, setLoadFailed] = useState(false);
  const [showSource, setShowSource] = useState(false);
  const [expanded, setExpanded] = useState(false);
  const [copied, setCopied] = useState(false);
  const toastCtx = useOptionalToast();
  const openerRef = useRef<HTMLElement | null>(null);
  const closeBtnRef = useRef<HTMLButtonElement | null>(null);

  // Sync diagram palette live when the user toggles light/dark theme.
  useEffect(() => {
    if (typeof document === "undefined" || typeof MutationObserver === "undefined") return;
    const root = document.documentElement;
    const sync = () => setTheme(root.getAttribute("data-theme") === "dark" ? "dark" : "light");
    sync();
    const observer = new MutationObserver(sync);
    observer.observe(root, { attributes: true, attributeFilter: ["data-theme"] });
    return () => observer.disconnect();
  }, []);

  useEffect(() => {
    if (renderer || loadFailed) return;
    let alive = true;
    void loadRenderer()
      .then((fn) => {
        if (alive) setRenderer(() => fn);
      })
      .catch(() => {
        if (alive) setLoadFailed(true);
      });
    return () => {
      alive = false;
    };
  }, [renderer, loadFailed]);

  // Fallback for synthetic Escape events dispatched directly on window.
  useEffect(() => {
    if (!expanded) return;
    const onKey = (event: KeyboardEvent) => {
      if (event.key !== "Escape" || event.defaultPrevented) return;
      event.preventDefault();
      event.stopPropagation();
      setExpanded(false);
    };
    window.addEventListener("keydown", onKey);
    return () => window.removeEventListener("keydown", onKey);
  }, [expanded]);

  const safeRender = (idSuffix: string): string | null | undefined => {
    if (!renderer) return undefined;
    try {
      return renderer(source, { theme, id: `${renderId}_${theme}${idSuffix}` });
    } catch {
      return null;
    }
  };

  const svg = safeRender("");
  if (loadFailed || (renderer && svg === null)) {
    return <CodeBlock language="mermaid" lines={source.split("\n")} />;
  }
  const modalSvg = expanded && svg ? safeRender("_modal") ?? svg : null;

  const copySource = async () => {
    const ok = await copyTextToClipboard(source);
    if (!ok) {
      toastCtx?.toast({ message: i18n?.t("common.copyFailed") ?? "Copy failed; please copy manually", tone: "error" });
      return;
    }
    setCopied(true);
    window.setTimeout(() => setCopied(false), 1400);
  };

  return (
    <>
      <div data-rich-block="mermaid" className="console-widget-card my-2 overflow-hidden rounded-[18px]">
        <div className="flex items-center gap-1.5 border-b border-line-soft bg-surface-2 px-3 py-1.5">
          <Workflow className="h-3.5 w-3.5 text-brand-500" aria-hidden="true" />
          <span className="font-mono text-micro font-medium text-ink-3">mermaid</span>
          <div className="ml-auto flex items-center gap-1">
            <button
              type="button"
              onClick={() => setShowSource((v) => !v)}
              className={cn(
                "inline-flex h-6 items-center gap-1 rounded-pill px-2 text-micro transition-colors",
                showSource ? "bg-brand-solid text-on-brand" : "text-ink-3 hover:bg-surface-3 hover:text-ink",
              )}
            >
              <Code2 className="h-3 w-3" aria-hidden="true" />
              {showSource ? t("chat.blocks.diagram", "Diagram") : t("chat.blocks.source", "Source")}
            </button>
            <button
              type="button"
              aria-label={copied ? t("common.copied", "Copied") : t("common.copy", "Copy")}
              onClick={() => void copySource()}
              className="grid size-6 place-items-center rounded-md text-ink-4 hover:bg-surface-3 hover:text-ink"
            >
              {copied ? <Check className="h-3 w-3 text-ok" aria-hidden="true" /> : <Copy className="h-3 w-3" aria-hidden="true" />}
            </button>
            {svg && !showSource ? (
              <button
                type="button"
                aria-label={t("chat.blocks.expand", "Expand")}
                onClick={(event) => {
                  openerRef.current = event.currentTarget;
                  setExpanded(true);
                }}
                className="grid size-6 place-items-center rounded-md text-ink-4 hover:bg-surface-3 hover:text-ink"
              >
                <Maximize2 className="h-3 w-3" aria-hidden="true" />
              </button>
            ) : null}
          </div>
        </div>

        {showSource ? (
          <div className="p-2">
            <CodeBlock language="mermaid" lines={source.split("\n")} />
          </div>
        ) : svg ? (
          <div
            className="overflow-x-auto bg-surface px-4 py-4 [&_svg]:mx-auto [&_svg]:max-h-[420px] [&_svg]:max-w-full"
            // Native renderer escapes all user labels and emits static SVG geometry only.
            dangerouslySetInnerHTML={{ __html: svg }}
          />
        ) : (
          <div className="grid h-[120px] place-items-center text-tiny text-ink-4">{t("common.loading", "Loading…")}</div>
        )}
      </div>

      <DialogPrimitive.Root
        open={expanded && Boolean(modalSvg)}
        onOpenChange={(next) => {
          if (!next) setExpanded(false);
        }}
      >
        <DialogPrimitive.Portal>
          <DialogPrimitive.Overlay
            className="fixed inset-0 z-[60] bg-black/60 backdrop-blur-sm"
            onClick={() => setExpanded(false)}
          />
          <DialogPrimitive.Content
            aria-label="mermaid"
            aria-describedby={undefined}
            onOpenAutoFocus={(event) => {
              event.preventDefault();
              closeBtnRef.current?.focus();
            }}
            onCloseAutoFocus={(event) => {
              event.preventDefault();
              openerRef.current?.focus();
            }}
            onEscapeKeyDown={(event) => {
              event.stopPropagation();
            }}
            onClick={(event) => {
              if (event.target === event.currentTarget) setExpanded(false);
            }}
            className="fixed inset-0 z-[60] flex items-center justify-center p-6 outline-none"
          >
            <DialogPrimitive.Title className="sr-only">mermaid</DialogPrimitive.Title>
            <div
              className="relative max-h-[90dvh] max-w-[92vw] overflow-auto rounded-2xl border border-line bg-surface p-6 shadow-2xl"
              onClick={(e) => e.stopPropagation()}
            >
              <button
                ref={closeBtnRef}
                type="button"
                aria-label={t("common.close", "Close")}
                onClick={() => setExpanded(false)}
                className="absolute right-3 top-3 grid size-8 place-items-center rounded-full bg-surface-2 text-ink-2 hover:bg-surface-3 hover:text-ink"
              >
                <X className="h-4 w-4" aria-hidden="true" />
              </button>
              <div className="pt-4 [&_svg]:max-w-none" dangerouslySetInnerHTML={{ __html: modalSvg ?? "" }} />
            </div>
          </DialogPrimitive.Content>
        </DialogPrimitive.Portal>
      </DialogPrimitive.Root>
    </>
  );
}
