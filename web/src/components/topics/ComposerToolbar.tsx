import { Bold, Code, Code2, Italic, Link2, List, ListOrdered, Quote } from "lucide-react";

import { Button } from "@/components/ui/button";
import { useI18n } from "@/lib/i18n";
import type { RichTextAction } from "@/lib/richText";
import { cn } from "@/lib/cn";

const ACTIONS: Array<{ action: RichTextAction; icon: typeof Bold; label: string }> = [
  { action: "bold", icon: Bold, label: "richText.bold" },
  { action: "italic", icon: Italic, label: "richText.italic" },
  { action: "code", icon: Code, label: "richText.code" },
  { action: "codeBlock", icon: Code2, label: "richText.codeBlock" },
  { action: "bullet", icon: List, label: "richText.bullet" },
  { action: "ordered", icon: ListOrdered, label: "richText.ordered" },
  { action: "quote", icon: Quote, label: "richText.quote" },
  { action: "link", icon: Link2, label: "richText.link" },
];

/**
 * Composer formatting toolbar: writes Markdown markers over the body selection.
 * The input is a document (attachments are nodes), so this only emits actions; the composer applies them and restores the cursor.
 */
export function ComposerToolbar({ onAction, className }: { onAction: (action: RichTextAction) => void; className?: string }) {
  const { t } = useI18n();
  return (
    <div
      className={cn("strip-scroll flex max-w-full flex-nowrap items-center gap-0.5 overflow-x-auto desk:flex-wrap", className)}
      role="toolbar"
      aria-label={t("richText.format")}
    >
      {ACTIONS.map(({ action, icon: Icon, label }) => (
        <Button
          key={action}
          type="button"
          variant="ghost"
          size="icon"
          className="size-8 shrink-0 text-ink-3 hover:text-ink desk:size-7"
          aria-label={t(label as Parameters<typeof t>[0])}
          title={t(label as Parameters<typeof t>[0])}
          onClick={() => onAction(action)}
        >
          <Icon className="ic" aria-hidden="true" />
        </Button>
      ))}
    </div>
  );
}
