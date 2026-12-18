import { memo } from "react";
import { X } from "lucide-react";

import { BotPanel, type BotPanelProps } from "@/components/bot/BotPanel";
import { Button } from "@/components/ui/button";
import { Sheet, SheetContent, SheetDescription, SheetHeader, SheetTitle } from "@/components/ui/sheet";
import { cn } from "@/lib/cn";
import { useI18n } from "@/lib/i18n";

/** Renders the inline side-by-side desktop inspector and compact drawer full-bleed inspector overlay. */
export const BotWorkbenchInspectorInline = memo(function BotWorkbenchInspectorInline({
  isDrawer,
  compactPanel,
  panelVisible,
  drawerOpen,
  onCloseDrawer,
  panelProps,
}: {
  isDrawer: boolean;
  compactPanel: boolean;
  panelVisible: boolean;
  drawerOpen: boolean;
  onCloseDrawer: () => void;
  panelProps: BotPanelProps;
}) {
  const { t } = useI18n();
  return (
    <>
      {!compactPanel ? (
        <aside
          aria-label={t("bot.workbench.tabs")}
          aria-hidden={!panelVisible || undefined}
          className={cn(
            "min-h-0 flex-none overflow-hidden transition-[width,opacity] duration-250 ease-ease",
            panelVisible
              ? isDrawer
                ? "w-[356px] border-l border-line-soft opacity-100"
                : "w-[368px] border-l border-line-soft opacity-100"
              : "pointer-events-none w-0 opacity-0",
          )}
        >
          {panelVisible ? (
            <BotPanel {...panelProps} className={isDrawer ? "w-[356px]" : "w-[368px]"} />
          ) : null}
        </aside>
      ) : null}

      {isDrawer && compactPanel && drawerOpen ? (
        <div
          role="region"
          aria-label={t("bot.workbench.tabs")}
          className="absolute inset-0 z-20 flex flex-col bg-surface animate-fade"
        >
          <BotPanel {...panelProps} insetClose />
          <Button
            size="icon-sm"
            variant="ghost"
            aria-label={t("common.close")}
            onClick={onCloseDrawer}
            className="absolute right-2.5 top-[calc(0.625rem+var(--safe-top))] z-30 text-ink-3 hover:bg-surface-3 hover:text-ink"
          >
            <X className="ic" aria-hidden="true" />
          </Button>
        </div>
      ) : null}
    </>
  );
});

/** Renders the slide-over Sheet inspector used on narrow full-page viewports. */
export const BotWorkbenchInspectorSheet = memo(function BotWorkbenchInspectorSheet({
  isDrawer,
  compactPanel,
  drawerOpen,
  onDrawerOpenChange,
  agentName,
  panelProps,
}: {
  isDrawer: boolean;
  compactPanel: boolean;
  drawerOpen: boolean;
  onDrawerOpenChange: (open: boolean) => void;
  agentName: string;
  panelProps: BotPanelProps;
}) {
  const { t } = useI18n();
  if (isDrawer || !compactPanel) return null;
  return (
    <Sheet open={drawerOpen} onOpenChange={onDrawerOpenChange}>
      <SheetContent side="right" className="w-[min(94vw,400px)] gap-0 border-l border-line p-0">
        <SheetHeader className="sr-only">
          <SheetTitle>{t("bot.workbench.tabs")}</SheetTitle>
          <SheetDescription>{agentName}</SheetDescription>
        </SheetHeader>
        <div className="flex h-full min-h-0 flex-col">
          <BotPanel {...panelProps} insetClose />
        </div>
      </SheetContent>
    </Sheet>
  );
});
