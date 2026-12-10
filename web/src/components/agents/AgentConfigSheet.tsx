import { useEffect, useRef, type ReactNode } from "react";
import { Bot, Brain, History, Plug, ShieldCheck, SlidersHorizontal, Sparkles, Wrench } from "lucide-react";

import { Sheet, SheetContent } from "@/components/ui/sheet";
import { EditorSheetHeader } from "@/components/shell/EditorSheetHeader";
import { useI18n } from "@/lib/i18n";
import type { Agent } from "@/lib/catalog";
import { cn } from "@/lib/cn";

export type ConfigSection = "basic" | "bot" | "integrations" | "prompt" | "skills" | "extensions" | "permissions" | "versions";

const SECTIONS: { key: ConfigSection; labelKey: string; icon: ReactNode }[] = [
  { key: "basic", labelKey: "agent.studio.section.basic", icon: <SlidersHorizontal className="ic" aria-hidden="true" /> },
  { key: "bot", labelKey: "agent.studio.section.bot", icon: <Bot className="ic" aria-hidden="true" /> },
  { key: "integrations", labelKey: "agent.studio.section.integrations", icon: <Plug className="ic" aria-hidden="true" /> },
  { key: "prompt", labelKey: "agent.studio.section.prompt", icon: <Brain className="ic" aria-hidden="true" /> },
  { key: "skills", labelKey: "agent.studio.section.skills", icon: <Sparkles className="ic" aria-hidden="true" /> },
  { key: "extensions", labelKey: "agent.studio.section.extensions", icon: <Wrench className="ic" aria-hidden="true" /> },
  { key: "permissions", labelKey: "agent.studio.section.permissions", icon: <ShieldCheck className="ic" aria-hidden="true" /> },
  { key: "versions", labelKey: "agent.studio.section.versions", icon: <History className="ic" aria-hidden="true" /> },
];

/**
 * Settings drawer.
 *
 * The agent stays visible behind the drawer: each part of its makeup opens straight to its
 * own section instead of stacking a second page of tabs. The draft and save bar belong to
 * the page, so unsaved changes survive switching sections and closing the drawer.
 */
export function AgentConfigSheet({
  agent,
  open,
  section,
  onOpenChange,
  onSectionChange,
  dirtySections,
  headerAction,
  footer,
  children,
}: {
  agent: Agent;
  open: boolean;
  section: ConfigSection;
  onOpenChange: (open: boolean) => void;
  onSectionChange: (section: ConfigSection) => void;
  /** Optional map of sections currently holding unsaved edits. */
  dirtySections?: Partial<Record<ConfigSection, boolean>>;
  /** Optional compact action controls rendered in the drawer header. */
  headerAction?: ReactNode;
  footer?: ReactNode;
  children: ReactNode;
}) {
  const { t } = useI18n();
  const bodyRef = useRef<HTMLDivElement | null>(null);

  // Each section starts at its top: the drawer keeps one scroll container, so switching sections must reset it.
  useEffect(() => {
    bodyRef.current?.scrollTo({ top: 0 });
  }, [section, open]);

  return (
    <Sheet open={open} onOpenChange={onOpenChange}>
      <SheetContent side="right" className="w-full gap-0 p-0 desk:w-[min(96vw,860px)]">
        <EditorSheetHeader parent={t("nav.agents")} title={agent.name} action={headerAction} />

        <div className="flex min-h-0 flex-1 flex-col desk:flex-row">
          <nav
            aria-label={t("agent.tabs.label")}
            className="strip-scroll flex flex-none gap-1 overflow-x-auto border-b border-line p-2 desk:w-[180px] desk:flex-col desk:border-b-0 desk:border-r desk:py-3"
          >
            {SECTIONS.map((entry) => {
              const active = entry.key === section;
              return (
                <button
                  key={entry.key}
                  type="button"
                  aria-current={active ? "true" : undefined}
                  onClick={() => onSectionChange(entry.key)}
                  className={cn(
                    "inline-flex flex-none items-center gap-2 rounded-[8px] px-2.5 py-2 text-mini font-medium transition-colors duration-150 desk:w-full",
                    "focus-visible:outline-none focus-visible:shadow-ring",
                    active ? "bg-surface-3 text-ink" : "text-ink-3 hover:bg-surface-2 hover:text-ink",
                  )}
                >
                  <span className={cn("text-ink-4", active && "text-terra")}>{entry.icon}</span>
                  <span>{t(entry.labelKey)}</span>
                  {dirtySections?.[entry.key] ? (
                    <span className="ml-auto size-1.5 rounded-full bg-terra" aria-hidden="true" />
                  ) : null}
                </button>
              );
            })}
          </nav>

          <div ref={bodyRef} className="min-h-0 flex-1 overflow-y-auto overscroll-contain">
            <div className="p-3.5 pb-[calc(1rem+var(--safe-bottom))] desk:p-5" data-config-section={section}>
              {children}
            </div>
          </div>
        </div>

        {footer ? <div className="flex-none border-t border-line bg-surface px-4 py-3 desk:px-5">{footer}</div> : null}
      </SheetContent>
    </Sheet>
  );
}
